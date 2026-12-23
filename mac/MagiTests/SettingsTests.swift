import AppKit
import SwiftUI
import Testing

@MainActor
struct SettingsTests {
    @Test func saysWhetherEachMachineIsReadyAndHowToSetItUp() {
        #expect(RexHost(label: "homelab", reachable: true, setUp: true).state == "Reachable")
        #expect(RexHost(label: "homelab", reachable: true, setUp: true).help == nil)
        #expect(RexHost(label: "box", reachable: false, setUp: true).state == "Unreachable")
        let studio = RexHost(label: "studio", reachable: true, setUp: false)
        #expect(studio.state == "Not set up" && studio.help == "Ask your coding agent to \u{201C}set\u{00A0}up\u{00A0}magi\u{00A0}with\u{00A0}studio\u{201D}.")
        #expect(RexHost(label: "studio", reachable: false, setUp: false).state == "Unreachable")
    }

    @Test func listsAReleasesNotesOneByOne() {
        #expect(ReleaseNotes.items(in: "magi looks new.\n\nChanges:\n\n- The panel is glass, and\n  floats.\n- Swipe back.\n") == ["The panel is glass, and floats.", "Swipe back."])
    }

    @Test func movesAModuleToTheOneItIsDroppedOn() {
        var modules = Modules([.cpu, .memory, .disk])
        modules.move(.cpu, to: .disk)
        #expect(modules.enabled == [.memory, .disk, .cpu])
        modules.move(.cpu, to: .memory)
        #expect(modules.enabled == [.cpu, .memory, .disk])
        modules.move(.network, to: .cpu)
        #expect(modules.enabled == [.cpu, .memory, .disk])
    }

    @Test func flipsTheSwitchByClickSpaceAndVoiceOverButNotByAShortDrag() throws {
        let view = GlassSwitch()
        let counter = Counter()
        view.target = counter
        view.action = #selector(Counter.count)

        func mouse(_ type: NSEvent.EventType, _ x: CGFloat) throws -> NSEvent {
            try #require(NSEvent.mouseEvent(with: type, location: NSPoint(x: x, y: 10), modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
        }

        view.mouseDown(with: try mouse(.leftMouseDown, 10))
        view.mouseUp(with: try mouse(.leftMouseUp, 10))
        #expect(view.state == .on && counter.total == 1)

        for repeats in [false, true] {
            view.keyDown(with: try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0, context: nil, characters: " ", charactersIgnoringModifiers: " ", isARepeat: repeats, keyCode: 49)))
        }
        #expect(view.state == .off && counter.total == 2)

        view.mouseDown(with: try mouse(.leftMouseDown, 10))
        view.mouseDragged(with: try mouse(.leftMouseDragged, 14))
        view.mouseUp(with: try mouse(.leftMouseUp, 14))
        #expect(view.state == .off && counter.total == 2)

        view.mouseDown(with: try mouse(.leftMouseDown, 10))
        view.mouseDragged(with: try mouse(.leftMouseDragged, 30))
        view.mouseUp(with: try mouse(.leftMouseUp, 30))
        #expect(view.state == .on && counter.total == 3)

        #expect(view.accessibilityPerformPress() && view.state == .off && counter.total == 4)
        view.isEnabled = false
        #expect(!view.accessibilityPerformPress() && view.state == .off && counter.total == 4)
    }

    @Test func putsTheSwitchBackWhenTheChangeIsRefused() {
        let view = GlassSwitch()
        let refusing = SettingSwitch.Coordinator(isOn: Binding(get: { false }, set: { _ in }))
        view.target = refusing
        view.action = #selector(SettingSwitch.Coordinator.flipped)
        view.performClick(nil)
        #expect(view.state == .off)
    }
}

private final class Counter: NSObject {
    var total = 0

    @objc func count() {
        total += 1
    }
}
