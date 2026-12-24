import Metal
import MetalPerformanceShaders
import QuartzCore
import simd

struct StageFrame {
    struct Machine {
        var center: CGPoint
        var half: Double
        var place: Vector
        var figure: Int
        var asleep: Double
        var since: Double
        var opacity: Double
    }

    var time = 0.0
    var motion: (Double) -> Attitude? = { _ in nil }
    var opacity = 0.0
    var tint = SIMD3<Float>(repeating: 1)
    var tinted = 0.0
    var shadow = 0.0
    var machines: [Machine] = []
    var dots: [Dot] = []
}

final class StageRenderer {
    static let format = MTLPixelFormat.bgra8Unorm
    private static let radius = 0.35

    private struct Scene {
        var eye = SIMD4<Float>(), right = SIMD4<Float>(1, 0, 0, 0), up = SIMD4<Float>(), ahead = SIMD4<Float>()
        var size = SIMD2<Float>()
        var focal: Float = 0, scale: Float = 0, time: Float = 0, opacity: Float = 0, tinted: Float = 0, shadow: Float = 0
        var bounds = SIMD4<Float>(), shadowBounds = SIMD4<Float>(), tint = SIMD4<Float>()
        var samples: Int32 = 0, glows: Int32 = 0
    }

    private struct Board {
        var center: SIMD2<Float>
        var half: Float, asleep: Float, since: Float, opacity: Float
        var slice: UInt32
    }

    let queue: any MTLCommandQueue
    private let dots, boards, ink, boomerang, shadow: any MTLRenderPipelineState
    private let shape, figures, landings: any MTLTexture
    private let shrink: MPSImageBilinearScale
    private let blurs: [MPSImageGaussianBlur]
    private var inks: [any MTLTexture] = []

    init?(queue: any MTLCommandQueue, library: any MTLLibrary, outline: Data, symbols: [String]) {
        func pipeline(_ name: String, adds: Bool = false) -> (any MTLRenderPipelineState)? {
            let descriptor = MTLRenderPipelineDescriptor()
            descriptor.vertexFunction = library.makeFunction(name: "\(name)Vertex")
            descriptor.fragmentFunction = library.makeFunction(name: "\(name)Fragment")
            let color = descriptor.colorAttachments[0]!
            color.pixelFormat = adds ? .rgba16Float : Self.format
            color.isBlendingEnabled = true
            color.sourceRGBBlendFactor = .one
            color.sourceAlphaBlendFactor = .one
            color.destinationRGBBlendFactor = adds ? .one : .oneMinusSourceAlpha
            color.destinationAlphaBlendFactor = adds ? .one : .oneMinusSourceAlpha
            return try? queue.device.makeRenderPipelineState(descriptor: descriptor)
        }
        func texture(_ format: MTLPixelFormat, side: Int, slices: Int = 0, mips: Bool = false) -> (any MTLTexture)? {
            let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: format, width: side, height: side, mipmapped: mips)
            if slices > 0 {
                descriptor.textureType = .type2DArray
                descriptor.arrayLength = slices
            }
            return queue.device.makeTexture(descriptor: descriptor)
        }
        guard let dots = pipeline("dot", adds: true), let boards = pipeline("board"), let ink = pipeline("ink"), let boomerang = pipeline("boomerang"), let shadow = pipeline("shadow"),
              let shape = texture(.rg16Float, side: 256),
              let figures = texture(.r8Unorm, side: Figure.side, slices: symbols.count, mips: true),
              let landings = texture(.r32Float, side: Figure.side, slices: symbols.count),
              let commands = queue.makeCommandBuffer(), let mipmaps = commands.makeBlitCommandEncoder()
        else { return nil }
        (self.queue, self.dots, self.boards, self.ink, self.boomerang, self.shadow) = (queue, dots, boards, ink, boomerang, shadow)
        (self.shape, self.figures, self.landings) = (shape, figures, landings)
        shrink = MPSImageBilinearScale(device: queue.device)
        blurs = [2, 10].map { MPSImageGaussianBlur(device: queue.device, sigma: $0) }
        outline.withUnsafeBytes { shape.replace(region: MTLRegionMake2D(0, 0, 256, 256), mipmapLevel: 0, withBytes: $0.baseAddress!, bytesPerRow: 256 * 4) }
        for (index, symbol) in symbols.enumerated() {
            figures.replace(region: MTLRegionMake2D(0, 0, Figure.side, Figure.side), mipmapLevel: 0, slice: index, withBytes: Figure.all[symbol]!.coverage, bytesPerRow: Figure.side, bytesPerImage: 0)
            land([Float](repeating: .infinity, count: Figure.side * Figure.side), on: index)
        }
        mipmaps.generateMipmaps(for: figures)
        mipmaps.endEncoding()
        commands.commit()
    }

    func land(_ times: [Float], on machine: Int) {
        landings.replace(region: MTLRegionMake2D(0, 0, Figure.side, Figure.side), mipmapLevel: 0, slice: machine, withBytes: times, bytesPerRow: Figure.side * 4, bytesPerImage: 0)
    }

    func encode(_ frame: StageFrame, camera: Camera, into target: any MTLTexture, commands: any MTLCommandBuffer) {
        let scale = Double(target.width) / camera.size.width
        let poses = poses(for: frame, camera: camera, scale: scale)
        var scene = scene(for: frame, poses: poses, camera: camera, scale: scale)
        let marks = frame.dots.compactMap { $0.mark(at: frame.time, in: camera) }
        if !marks.isEmpty {
            fitInks(to: target)
            draw(into: inks[0], commands) { encoder in
                encoder.setVertexBuffer(buffer(marks), offset: 0, index: 0)
                encoder.setVertexBytes(&scene, length: MemoryLayout<Scene>.stride, index: 1)
                fill(encoder, dots, count: marks.count)
            }
            shrink.encode(commandBuffer: commands, sourceTexture: inks[0], destinationTexture: inks[1])
            for (blur, ink) in zip(blurs, inks[2...]) {
                blur.encode(commandBuffer: commands, sourceTexture: inks[1], destinationTexture: ink)
            }
        }
        draw(into: target, commands) { encoder in
            encoder.setVertexBytes(&scene, length: MemoryLayout<Scene>.stride, index: 1)
            encoder.setFragmentBytes(&scene, length: MemoryLayout<Scene>.stride, index: 1)
            if scene.shadow > 0 {
                encoder.setFragmentTexture(shape, index: 0)
                fill(encoder, shadow)
            }
            if !frame.machines.isEmpty {
                let list = buffer(frame.machines.map { Board(center: SIMD2(Float($0.center.x), Float($0.center.y)), half: Float($0.half), asleep: Float($0.asleep), since: Float($0.since), opacity: Float($0.opacity), slice: UInt32($0.figure)) })
                encoder.setVertexBuffer(list, offset: 0, index: 0)
                encoder.setFragmentBuffer(list, offset: 0, index: 0)
                encoder.setFragmentTexture(figures, index: 0)
                encoder.setFragmentTexture(landings, index: 1)
                fill(encoder, boards, count: frame.machines.count)
            }
            if !marks.isEmpty {
                for (index, ink) in [inks[0], inks[2], inks[3]].enumerated() {
                    encoder.setFragmentTexture(ink, index: index)
                }
                fill(encoder, ink)
            }
            if !poses.isEmpty, scene.opacity > 0 {
                let glows = frame.machines.map { SIMD4<Float>(SIMD3<Float>($0.place), $0.since > 0 ? Float(0.6 + 2.6 * exp(-$0.since * 5)) : 0) } + [.zero]
                encoder.setFragmentBuffer(buffer(poses.flatMap(\.self)), offset: 0, index: 0)
                encoder.setFragmentBytes(glows, length: glows.count * MemoryLayout<SIMD4<Float>>.stride, index: 2)
                encoder.setFragmentTexture(shape, index: 0)
                fill(encoder, boomerang)
            }
        }
    }

    private func poses(for frame: StageFrame, camera: Camera, scale: Double) -> [[SIMD4<Float>]] {
        let shutter = 0.01
        guard let from = frame.motion(frame.time - shutter / 2) ?? frame.motion(frame.time), let to = frame.motion(frame.time + shutter / 2) else { return [] }
        let start = camera.project(from.place), end = camera.project(to.place)
        let swept = abs(to.angle - from.angle) * Self.radius * end.scale + hypot(end.point.x - start.point.x, end.point.y - start.point.y)
        let count = min(max(Int(swept * scale / 5), 4), 20)
        return (0..<count).map { index in
            let attitude = frame.motion(frame.time + (Double(index) / Double(count) - 0.5) * shutter) ?? from
            let x = attitude.facing, axis = attitude.axis
            return [SIMD4(SIMD3<Float>(attitude.place), 0), SIMD4(SIMD3<Float>(x), 0), SIMD4(SIMD3<Float>(simd_cross(axis, x)), 0), SIMD4(SIMD3<Float>(axis), 0)]
        }
    }

    private func scene(for frame: StageFrame, poses: [[SIMD4<Float>]], camera: Camera, scale: Double) -> Scene {
        var scene = Scene()
        scene.eye = SIMD4(SIMD3<Float>(Camera.eye), 0)
        scene.up = SIMD4(SIMD3<Float>(Camera.up), 0)
        scene.ahead = SIMD4(SIMD3<Float>(Camera.ahead), 0)
        scene.size = SIMD2(Float(camera.size.width), Float(camera.size.height))
        scene.focal = Float(camera.focal)
        scene.scale = Float(scale)
        scene.time = Float(frame.time)
        scene.opacity = Float(frame.opacity)
        scene.tint = SIMD4(frame.tint, 1)
        scene.tinted = Float(frame.tinted)
        scene.samples = Int32(poses.count)
        scene.glows = Int32(frame.machines.count)
        let places = poses.map { camera.project(Vector(SIMD3($0[0].x, $0[0].y, $0[0].z))) }
        guard let last = places.last else { return scene }
        let covered = places.reduce(CGRect.null) { $0.union(CGRect(center: $1.point, reach: $1.scale * Self.radius + 2)) }
        scene.bounds = covered.corners
        scene.shadow = Float(frame.shadow)
        scene.shadowBounds = CGRect(center: CGPoint(x: last.point.x + 10, y: last.point.y + 20), reach: last.scale * 0.42).corners
        return scene
    }

    private func fitInks(to target: any MTLTexture) {
        guard inks.first?.width != target.width || inks.first?.height != target.height else { return }
        inks = [1, 4, 4, 4].compactMap { part in
            let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba16Float, width: target.width / part, height: target.height / part, mipmapped: false)
            descriptor.usage = [.renderTarget, .shaderRead, .shaderWrite]
            descriptor.storageMode = .private
            return queue.device.makeTexture(descriptor: descriptor)
        }
    }

    private func buffer<Element: BitwiseCopyable>(_ list: [Element]) -> (any MTLBuffer)? {
        list.withUnsafeBytes { queue.device.makeBuffer(bytes: $0.baseAddress!, length: $0.count) }
    }

    private func draw(into texture: any MTLTexture, _ commands: any MTLCommandBuffer, _ body: (any MTLRenderCommandEncoder) -> Void) {
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = texture
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = MTLClearColor()
        guard let encoder = commands.makeRenderCommandEncoder(descriptor: pass) else { return }
        body(encoder)
        encoder.endEncoding()
    }

    private func fill(_ encoder: any MTLRenderCommandEncoder, _ pipeline: any MTLRenderPipelineState, count: Int = 1) {
        encoder.setRenderPipelineState(pipeline)
        encoder.drawPrimitives(type: .triangleStrip, vertexStart: 0, vertexCount: 4, instanceCount: count)
    }
}

private extension CGRect {
    init(center: CGPoint, reach: Double) {
        self.init(x: center.x - reach, y: center.y - reach, width: 2 * reach, height: 2 * reach)
    }

    var corners: SIMD4<Float> {
        SIMD4(Float(minX), Float(minY), Float(maxX), Float(maxY))
    }
}
