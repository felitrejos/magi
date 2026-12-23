import AppKit
import SwiftUI

struct SettingSwitch: NSViewRepresentable {
    let title: String
    @Binding var isOn: Bool

    final class Coordinator: NSObject {
        var isOn: Binding<Bool>

        init(isOn: Binding<Bool>) {
            self.isOn = isOn
        }

        @MainActor @objc func flipped(_ sender: GlassSwitch) {
            isOn.wrappedValue = sender.state == .on
            sender.state = isOn.wrappedValue ? .on : .off
        }
    }

    func makeCoordinator() -> Coordinator {
        Coordinator(isOn: $isOn)
    }

    func makeNSView(context: Context) -> GlassSwitch {
        let view = GlassSwitch()
        view.target = context.coordinator
        view.action = #selector(Coordinator.flipped)
        view.setAccessibilityLabel(title)
        return view
    }

    func updateNSView(_ view: GlassSwitch, context: Context) {
        context.coordinator.isOn = $isOn
        view.isEnabled = context.environment.isEnabled
        let state: NSControl.StateValue = isOn ? .on : .off
        if view.state != state {
            view.state = state
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: GlassSwitch, context: Context) -> CGSize? {
        nsView.intrinsicContentSize
    }
}

final class GlassSwitch: NSButton {
    private static let size = NSSize(width: 44, height: 20)
    private static let gap: CGFloat = 2
    private static let knob = NSSize(width: 26, height: 16)

    private let track = NSGlassEffectView()
    private let knob = NSView()
    private var press: (pointer: CGFloat, knob: CGFloat, moved: Bool)?

    override var state: NSControl.StateValue {
        didSet { settle() }
    }

    override var isEnabled: Bool {
        didSet { alphaValue = isEnabled ? 1 : 0.5 }
    }

    init() {
        super.init(frame: NSRect(origin: .zero, size: Self.size))
        title = ""
        isBordered = false
        setButtonType(.pushOnPushOff)
        setAccessibilityRole(.checkBox)
        setAccessibilitySubrole(.switch)
        track.frame = bounds
        track.cornerRadius = Self.size.height / 2
        knob.wantsLayer = true
        knob.layer?.backgroundColor = .white
        knob.layer?.cornerRadius = Self.knob.height / 2
        knob.frame = NSRect(origin: NSPoint(x: Self.gap, y: Self.gap), size: Self.knob)
        addSubview(track)
        addSubview(knob)
        settle()
    }

    required init?(coder: NSCoder) { nil }

    override var intrinsicContentSize: NSSize { Self.size }

    override var alignmentRectInsets: NSEdgeInsets { NSEdgeInsetsZero }

    override func hitTest(_ point: NSPoint) -> NSView? {
        super.hitTest(point) == nil ? nil : self
    }

    override func draw(_ dirtyRect: NSRect) {}

    override var focusRingMaskBounds: NSRect { bounds }

    override func drawFocusRingMask() {
        NSBezierPath(roundedRect: bounds, xRadius: Self.size.height / 2, yRadius: Self.size.height / 2).fill()
    }

    override func performClick(_ sender: Any?) {
        guard isEnabled else { return }
        state = state == .on ? .off : .on
        NSAccessibility.post(element: self, notification: .valueChanged)
        sendAction(action, to: target)
    }

    override func accessibilityValue() -> Any? { state.rawValue }

    override func accessibilityPerformPress() -> Bool {
        performClick(nil)
        return isEnabled
    }

    override func keyDown(with event: NSEvent) {
        guard event.charactersIgnoringModifiers == " " else { return super.keyDown(with: event) }
        if !event.isARepeat {
            performClick(nil)
        }
    }

    override func mouseDown(with event: NSEvent) {
        guard isEnabled else { return }
        press = (convert(event.locationInWindow, from: nil).x, knob.frame.minX, false)
    }

    override func mouseDragged(with event: NSEvent) {
        guard let press else { return }
        let distance = convert(event.locationInWindow, from: nil).x - press.pointer
        self.press?.moved = press.moved || abs(distance) > 2
        knob.frame.origin.x = min(max(press.knob + distance, Self.gap), Self.end)
        tint(on: knobIsPastTheMiddle)
    }

    override func mouseUp(with event: NSEvent) {
        guard let press else { return }
        self.press = nil
        if press.moved, knobIsPastTheMiddle == (state == .on) {
            settle()
        } else {
            performClick(nil)
        }
    }

    private static var end: CGFloat { size.width - gap - knob.width }

    private var knobIsPastTheMiddle: Bool { knob.frame.midX > bounds.midX }

    private func settle() {
        let place = NSPoint(x: state == .on ? Self.end : Self.gap, y: Self.gap)
        tint(on: state == .on)
        guard window?.isVisible == true, !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion else {
            knob.setFrameOrigin(place)
            return
        }
        NSAnimationContext.runAnimationGroup {
            $0.duration = 0.2
            $0.timingFunction = CAMediaTimingFunction(name: .easeOut)
            knob.animator().setFrameOrigin(place)
        }
    }

    private func tint(on: Bool) {
        track.tintColor = on ? .controlAccentColor : .switchOff
    }
}
