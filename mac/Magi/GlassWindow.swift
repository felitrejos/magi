import AppKit
import SwiftUI

final class GlassWindow: NSWindow {
    @objc func _cornerRadius() -> CGFloat { 24 }

    init(size: CGSize, content: some View) {
        let area = NSRect(origin: .zero, size: size)
        super.init(contentRect: area, styleMask: [.titled, .closable, .miniaturizable, .fullSizeContentView], backing: .buffered, defer: true)
        isReleasedWhenClosed = false
        titlebarAppearsTransparent = true
        titleVisibility = .hidden
        toolbar = NSToolbar()
        toolbarStyle = .unified
        tabbingMode = .disallowed
        collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        let backdrop = NSVisualEffectView(frame: area)
        backdrop.material = .menu
        backdrop.blendingMode = .behindWindow
        backdrop.state = .followsWindowActiveState
        let host = NSHostingView(rootView: content.background(SettingsColor.window))
        host.frame = area
        host.safeAreaRegions = []
        host.sizingOptions = []
        host.sceneBridgingOptions = .title
        let layers = NSView(frame: area)
        layers.addSubview(backdrop)
        layers.addSubview(host)
        contentView = layers
        center()
    }
}
