import Testing

struct SettingsTests {
    @Test func describesEachMachineByItsRexVersionAndHowToSetItUp() {
        #expect(RexHost(label: "homelab", reachable: true, setUp: true, rex: "0.1.0-preview.27").subtitle == "Rex 0.1.0-preview.27")
        #expect(RexHost(label: "box", reachable: false, setUp: true, rex: nil).subtitle == nil)
        #expect(RexHost(label: "studio", reachable: true, setUp: false, rex: "0.1.0").subtitle == "Rex 0.1.0 \u{00B7} Ask Claude Code or Codex to \u{201C}set\u{00A0}up\u{00A0}magi\u{00A0}with\u{00A0}studio\u{201D}.")
        #expect(RexHost(label: "studio", reachable: false, setUp: false, rex: nil).subtitle == "Ask Claude Code or Codex to \u{201C}set\u{00A0}up\u{00A0}magi\u{00A0}with\u{00A0}studio\u{201D}.")
    }
}
