import AppKit
import Metal
import QuartzCore
import SwiftUI

extension NSWindow {
    func fade(to alpha: CGFloat, over duration: TimeInterval, then finish: (@MainActor @Sendable () -> Void)? = nil) {
        NSAnimationContext.animate(.easeInOut(duration: duration)) {
            animator().alphaValue = alpha
        } completion: {
            finish?()
        }
    }
}

class CoverWindow: NSWindow {
    init(_ screen: NSScreen, level: NSWindow.Level) {
        super.init(contentRect: screen.frame, styleMask: .borderless, backing: .buffered, defer: false)
        self.level = level
        isReleasedWhenClosed = false
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        ignoresMouseEvents = false
        isExcludedFromWindowsMenu = true
        animationBehavior = .none
        collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary, .ignoresCycle, .transient]
    }

    override func constrainFrameRect(_ frame: NSRect, to screen: NSScreen?) -> NSRect {
        frame
    }
}

final class VeilWindow: CoverWindow {
    private let blur = BackdropBlur.layer()
    private let shade = CALayer()
    private var clicked: (() -> Void)?

    init(_ screen: NSScreen) {
        super.init(screen, level: NSWindow.Level(NSWindow.Level.mainMenu.rawValue - 2))
        setAccessibilityElement(false)
        let content = NSView(frame: NSRect(origin: .zero, size: screen.frame.size))
        content.wantsLayer = true
        shade.backgroundColor = CGColor(srgbRed: 0.01, green: 0.015, blue: 0.035, alpha: 0.66)
        blur?.filters = BackdropBlur.filter("gaussianBlur", radius: 5).map { [$0] }
        for layer in [blur, shade].compactMap(\.self) {
            layer.frame = content.bounds
            content.layer?.addSublayer(layer)
        }
        contentView = content
    }

    override func mouseDown(with event: NSEvent) {
        clicked?()
    }

    func lift(whenClicked: @escaping () -> Void) {
        clicked = whenClicked
        CATransaction.begin()
        CATransaction.setAnimationDuration(1)
        blur?.opacity = 0
        shade.opacity = 0.15
        CATransaction.commit()
    }
}

final class StageWindow: CoverWindow {
    override var canBecomeKey: Bool { true }

    init(_ screen: NSScreen, content: some View, queue: any MTLCommandQueue, draw: @escaping StageView.Draw) {
        super.init(screen, level: NSWindow.Level(NSWindow.Level.statusBar.rawValue + 1))
        title = "Welcome to magi"
        let area = NSRect(origin: .zero, size: screen.frame.size)
        let host = NSHostingView(rootView: content), view = NSView(frame: area)
        host.frame = area
        host.safeAreaRegions = []
        host.sizingOptions = []
        view.addSubview(host)
        view.addSubview(StageView(frame: area, queue: queue, draw: draw))
        contentView = view
    }
}

final class StageView: NSView, @preconcurrency CAMetalDisplayLinkDelegate {
    typealias Draw = (TimeInterval, any MTLTexture, any MTLCommandBuffer) -> Bool

    private static let mostPixels = 6_000_000.0

    private let queue: any MTLCommandQueue
    private let draw: Draw
    private let metalLayer = CAMetalLayer()
    private var link: CAMetalDisplayLink?

    init(frame: NSRect, queue: any MTLCommandQueue, draw: @escaping Draw) {
        self.queue = queue
        self.draw = draw
        super.init(frame: frame)
        wantsLayer = true
        layerContentsRedrawPolicy = .never
        metalLayer.device = queue.device
        metalLayer.pixelFormat = StageRenderer.format
        metalLayer.colorspace = CGColorSpace(name: CGColorSpace.sRGB)
        metalLayer.isOpaque = false
    }

    required init?(coder: NSCoder) {
        nil
    }

    override func makeBackingLayer() -> CALayer {
        metalLayer
    }

    override func hitTest(_ point: NSPoint) -> NSView? {
        nil
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        link?.invalidate()
        link = nil
        guard let window else { return }
        let wanted = window.backingScaleFactor, most = (Self.mostPixels / (bounds.width * bounds.height)).squareRoot(), scale = min(wanted, most)
        metalLayer.contentsScale = scale
        metalLayer.drawableSize = CGSize(width: (bounds.width * scale).rounded(), height: (bounds.height * scale).rounded())
        let link = CAMetalDisplayLink(metalLayer: metalLayer)
        link.delegate = self
        link.preferredFrameLatency = 1
        link.preferredFrameRateRange = CAFrameRateRange(minimum: 60, maximum: 120, preferred: 120)
        link.add(to: .main, forMode: .common)
        self.link = link
    }

    func metalDisplayLink(_ link: CAMetalDisplayLink, needsUpdate update: CAMetalDisplayLink.Update) {
        guard let commands = queue.makeCommandBuffer() else { return }
        guard draw(update.targetPresentationTimestamp, update.drawable.texture, commands) else { return }
        commands.present(update.drawable)
        commands.commit()
    }
}
