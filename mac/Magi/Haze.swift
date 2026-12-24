import AppKit
import SwiftUI

struct Haze: NSViewRepresentable {
    func makeNSView(context: Context) -> HazeAnchor {
        HazeAnchor()
    }

    func updateNSView(_ anchor: HazeAnchor, context: Context) {}
}

final class HazeAnchor: NSView {
    private let float = FloatPanel()
    private let haze = HazeView()

    override func hitTest(_ point: NSPoint) -> NSView? {
        nil
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard let window else { return float.detach() }
        float.alphaValue = window.alphaValue
        float.contentView = haze
        float.setFrame(window.frame.insetBy(dx: PanelView.margin - HazeView.reach, dy: PanelView.margin - HazeView.reach), display: false)
        float.attach(to: window, ordered: .below)
    }

    override func layout() {
        super.layout()
        haze.size = bounds.size
    }
}

final class HazeView: NSView {
    static let reach: CGFloat = 170
    private static let bleed: CGFloat = 60
    private static let step: CGFloat = 4

    private let blur = BackdropBlur.layer()
    private let shade = CALayer()

    var size = CGSize.zero {
        didSet {
            if size != oldValue {
                needsLayout = true
            }
        }
    }

    override var isFlipped: Bool { true }

    override init(frame: NSRect) {
        super.init(frame: frame)
        wantsLayer = true
        shade.shadowOpacity = 0.098
        shade.shadowRadius = 50
        shade.shadowOffset = .zero
        for sublayer in [blur, shade].compactMap(\.self) {
            layer?.addSublayer(sublayer)
        }
    }

    required init?(coder: NSCoder) {
        nil
    }

    override func layout() {
        super.layout()
        let area = CGRect(origin: CGPoint(x: Self.reach, y: Self.reach), size: size)
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        shade.shadowPath = CGPath(rect: area.insetBy(dx: -45, dy: -45), transform: nil)
        blur?.frame = area.insetBy(dx: -Self.bleed, dy: -Self.bleed)
        blur?.filters = BackdropBlur.filter("variableBlur", radius: 1.25, mask: mask()).map { [$0] }
        CATransaction.commit()
    }

    private func mask() -> CGImage? {
        let across = Self.ramp(length: size.width, before: 6, after: 6)
        let down = Self.ramp(length: size.height, before: -40, after: 6)
        var pixels = [UInt8](repeating: 0, count: across.count * down.count * 4)
        for (y, row) in down.enumerated() {
            for (x, column) in across.enumerated() {
                pixels[(y * across.count + x) * 4 + 3] = UInt8((row * column * 255).rounded())
            }
        }
        guard let data = CGDataProvider(data: Data(pixels) as CFData) else { return nil }
        return CGImage(width: across.count, height: down.count, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: across.count * 4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo(alpha: .premultipliedLast), provider: data, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }

    private static func ramp(length: CGFloat, before: CGFloat, after: CGFloat) -> [Double] {
        let softness = 18 * 2.0.squareRoot()
        return stride(from: step / 2 - bleed, to: length + bleed, by: step).map {
            max(0, erf(($0 + before) / softness) - erf(($0 - length - after) / softness)) / 2
        }
    }
}

@MainActor
enum BackdropBlur {
    static func layer() -> CALayer? {
        let layer = (NSClassFromString("CABackdropLayer") as? CALayer.Type)?.init()
        layer?.setValue(true, forKey: "windowServerAware")
        return layer
    }

    static func filter(_ name: String, radius: Double, mask: CGImage? = nil) -> NSObject? {
        let make = NSSelectorFromString("filterWithType:")
        guard let type = NSClassFromString("CAFilter") as? NSObject.Type, type.responds(to: make),
              let filter = type.perform(make, with: name)?.takeUnretainedValue() as? NSObject
        else { return nil }
        filter.setValue(radius, forKey: "inputRadius")
        filter.setValue(true, forKey: "inputNormalizeEdges")
        if let mask {
            filter.setValue(mask, forKey: "inputMaskImage")
        }
        return filter
    }
}
