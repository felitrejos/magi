import Sprue
import SwiftUI

struct NoticeBody: View {
    nonisolated static let size = CGSize(width: 344, height: 75)

    let waiting: Waiting

    var body: some View {
        HStack(spacing: 13) {
            AppIcon(side: 32)
            VStack(alignment: .leading, spacing: 1) {
                Text(waiting.title)
                    .fontWeight(.semibold)
                Text(waiting.subtitle)
                    .fontWeight(.semibold)
                Text(waiting.body)
            }
            .font(.system(size: 13))
            .lineLimit(1)
            Spacer(minLength: 0)
            if let icon = waiting.host?.bundle.flatMap(Apps.icon) {
                Image(nsImage: icon)
                    .resizable()
                    .frame(width: 38, height: 38)
                    .frame(width: 32, height: 32)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 13)
        .frame(width: Self.size.width, height: Self.size.height)
        .accessibilityElement(children: .combine)
    }
}

struct Notice: View {
    let waiting: Waiting
    @Environment(\.displayScale) private var scale
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var isShown = true
    @State private var isHovered = false
    @State private var dust: (dust: Dust, start: Date)?

    private let shape = RoundedRectangle(cornerRadius: 22)

    var body: some View {
        ZStack {
            if isShown {
                NoticeBody(waiting: waiting)
                    .glassEffect(.regular, in: shape)
                    .overlay(alignment: .topLeading) {
                        if isHovered {
                            Button("Dismiss", systemImage: "xmark", action: dismiss)
                                .labelStyle(.iconOnly)
                                .buttonStyle(.plain)
                                .font(.system(size: 10, weight: .bold))
                                .foregroundStyle(.secondary)
                                .frame(width: 24, height: 24)
                                .contentShape(.circle)
                                .glassEffect(.regular.interactive(), in: .circle)
                                .offset(x: -6, y: -6)
                                .transition(.opacity)
                        }
                    }
                    .onHover { isOver in
                        withAnimation(.easeOut(duration: 0.15)) { isHovered = isOver }
                    }
                    .accessibilityAction(named: "Dismiss", dismiss)
                    .transition(reduceMotion ? .opacity : .asymmetric(insertion: .offset(x: 380).combined(with: .opacity), removal: .opacity.animation(.easeOut(duration: 0.12))))
            }
            if let (dust, start) = dust {
                TimelineView(.animation) { timeline in
                    Canvas { context, size in
                        context.translateBy(x: (size.width - NoticeBody.size.width) / 2, y: (size.height - NoticeBody.size.height) / 2)
                        dust.draw(in: &context, at: timeline.date.timeIntervalSince(start))
                    }
                }
                .allowsHitTesting(false)
                .accessibilityHidden(true)
            }
        }
        .frame(maxWidth: .infinity)
        .frame(height: 121)
    }

    private func dismiss() {
        isHovered = false
        if !reduceMotion {
            dust = Dust(of: NoticeBody(waiting: waiting).background(Color(white: 0.16, opacity: 0.85), in: shape).environment(\.colorScheme, .dark), scale: scale).map { ($0, .now) }
        }
        withAnimation { isShown = false }
        Task {
            try? await Task.sleep(for: .seconds(Dust.length))
            dust = nil
            try? await Task.sleep(for: .seconds(0.15))
            withAnimation(reduceMotion ? .easeOut(duration: 0.3) : .spring(duration: 0.6, bounce: 0.18)) { isShown = true }
        }
    }
}

struct Dust {
    private struct Grain {
        let home: CGPoint
        let color: Color.Resolved
        let release: Double
        let life: Double
        let drift: CGVector
        let sway: Double
    }

    private static let cell: CGFloat = 2.5
    private static let sweep = 0.5
    static let length = 1.45

    private let picture: Image
    private let grains: [Grain]

    @MainActor init?(of view: some View, scale: CGFloat) {
        let renderer = ImageRenderer(content: view)
        renderer.scale = scale
        guard let image = renderer.cgImage else { return nil }
        picture = Image(decorative: image, scale: scale)
        let columns = Int(NoticeBody.size.width / Self.cell)
        let rows = Int(NoticeBody.size.height / Self.cell)
        var pixels = [UInt8](repeating: 0, count: columns * rows * 4)
        pixels.withUnsafeMutableBytes { bytes in
            let context = CGContext(data: bytes.baseAddress, width: columns, height: rows, bitsPerComponent: 8, bytesPerRow: columns * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
            context.interpolationQuality = .medium
            context.draw(image, in: CGRect(x: 0, y: 0, width: columns, height: rows))
        }
        grains = (0..<columns * rows).compactMap { index in
            let alpha = Float(pixels[index * 4 + 3]) / 255
            guard alpha > 0.05 else { return nil }
            let column = Double(index % columns)
            let row = Double(index / columns)
            let glow = Float.random(in: 0.15...0.5)
            let light = (0..<3).map { Float(pixels[index * 4 + $0]) / 255 / alpha * (1 - glow) + glow }
            return Grain(
                home: CGPoint(x: (column + 0.5) * Self.cell, y: (row + 0.5) * Self.cell),
                color: Color.Resolved(red: light[0], green: light[1], blue: light[2]),
                release: Self.sweep * (column / Double(columns) * 0.86 + row / Double(rows) * 0.06 + .random(in: 0...0.08)),
                life: .random(in: 0.45...0.95),
                drift: CGVector(dx: .random(in: 14...60), dy: .random(in: -42 ... -8)),
                sway: .random(in: 0...2 * .pi)
            )
        }
    }

    func draw(in context: inout GraphicsContext, at time: Double) {
        var kept = Path()
        for grain in grains where time < grain.release {
            kept.addRect(CGRect(x: grain.home.x - Self.cell / 2, y: grain.home.y - Self.cell / 2, width: Self.cell, height: Self.cell))
        }
        context.drawLayer { layer in
            layer.clip(to: kept)
            layer.draw(picture, in: CGRect(origin: .zero, size: NoticeBody.size))
        }
        for grain in grains where time >= grain.release && time < grain.release + grain.life {
            let age = (time - grain.release) / grain.life
            let ease = age * age * (3 - 2 * age) * 0.6 + age * 0.4
            let side = Self.cell * (1 - 0.65 * age)
            let x = grain.home.x + grain.drift.dx * ease
            let y = grain.home.y + grain.drift.dy * ease + sin(grain.sway + age * 5) * 5 * age
            var color = grain.color
            color.opacity = Float((1 - age) * (1 - age) * 0.9)
            context.fill(Path(ellipseIn: CGRect(x: x - side / 2, y: y - side / 2, width: side, height: side)), with: .color(Color(color)))
        }
    }
}
