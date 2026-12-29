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

    @Test func makesRoomForADraggedModuleAndMovesItThere() {
        var modules = Modules([.cpu, .memory, .disk])
        var reorder = Reorder(module: .cpu, order: modules.enabled)
        reorder.drag(by: Reorder.step * 0.4)
        #expect(reorder.to == 0 && reorder.offset(of: .memory) == 0)
        reorder.drag(by: Reorder.step * 0.6)
        #expect(reorder.to == 1 && reorder.offset(of: .memory) == -Reorder.step && reorder.offset(of: .disk) == 0)
        reorder.drag(by: 1000)
        #expect(reorder.to == 2 && reorder.offset(of: .cpu) == Reorder.step * 2)
        modules.move(.cpu, to: reorder.to)
        #expect(modules.enabled == [.memory, .disk, .cpu])

        reorder = Reorder(module: .cpu, order: modules.enabled)
        reorder.drag(by: -Reorder.step * 0.9)
        #expect(reorder.offset(of: .memory) == 0 && reorder.offset(of: .disk) == Reorder.step)
        reorder.settle()
        #expect(reorder.offset(of: .cpu) == -Reorder.step)
        modules.move(.cpu, to: reorder.to)
        #expect(modules.enabled == [.memory, .cpu, .disk])
    }
}
