import AppKit
import Testing

struct GlanceTests {
    let id = "laptop/07f37932-4bda-4e5a-a489-719326b0f477"
    let question = Waiting(title: "Shop checkout fix", machine: "laptop", folder: "shop", agent: nil, on: "Allow Bash to run npm test?", host: .browser)

    @MainActor @Test func notifiesOncePerChangeToWaitingAndWithdrawsItWhenTheWaitEnds() throws {
        let launch = glance([id: question])
        #expect(launch.started(after: nil).isEmpty && launch.asking(after: nil).isEmpty)
        #expect(launch.stale([id, "box/ee27a88a"]) == ["box/ee27a88a"])

        let idle = glance([:])
        #expect(idle.started(after: launch).isEmpty && idle.stopped(after: launch) == [id])

        let waiting = glance([id: question])
        let started = waiting.started(after: idle)
        #expect(Array(started.keys) == [id] && waiting.stopped(after: idle).isEmpty)
        let content = try #require(started[id]).content()
        #expect([content.title, content.subtitle, content.body] == ["Shop checkout fix", "laptop \u{00B7} shop", "Allow Bash to run npm test?"])
        #expect(content.attachments.map(\.identifier) == ["Browser"] && content.attachments.map(\.type) == ["public.png"])
        try FileManager.default.removeItem(at: #require(content.attachments.first).url)

        let still = glance([id: question])
        #expect(still.started(after: waiting).isEmpty && still.asking(after: waiting).isEmpty && still.stopped(after: waiting).isEmpty)

        let asked = glance([id: Waiting(title: question.title, machine: question.machine, folder: question.folder, agent: nil, on: "Allow Edit of package.json?", host: nil)])
        #expect(asked.started(after: still).isEmpty && asked.asking(after: still) == [id] && asked.stopped(after: still).isEmpty)
        #expect(try asked.waiting[id]?.content().attachments.isEmpty == true)

        let gone = glance([:])
        #expect(gone.started(after: asked).isEmpty && gone.asking(after: asked).isEmpty && gone.stopped(after: asked) == [id])
    }

    @MainActor @Test func namesTheAgentOnlyAmongSeveralAndOutsideItsOwnApp() throws {
        let thread = "019b0c1e-58f2-7c31-9a54-7d4e2b6f0a11"
        let remote = Row(machine: "lab", remote: "sam@lab", session: session(thread, folder: "/home/sam/shop", state: "waiting", harness: "codex", product: "Codex"))
        let inChatGPT = Row(machine: "laptop", remote: nil, session: session(thread, state: "waiting", harness: "codex", product: "Codex", hostSession: thread))
        #expect(try Waiting(row: remote, among: true).content().subtitle == "lab \u{00B7} shop \u{00B7} Codex")
        #expect(Waiting(row: remote, among: false).agent == nil && Waiting(row: inChatGPT, among: true).agent == nil)
    }

    @Test func menuBarIconFollowsTheStateAndTheBoomerangStaysPutWhenTheDotAppears() throws {
        let symbols = [glance([:]), glance([id: question]), glance([:], answering: [])].map(\.symbol)
        #expect(symbols == ["boomerang", "boomerang.badge", "boomerang.slash"])
        let images = try symbols.map { try #require(NSImage(symbolName: $0, bundle: #bundle, variableValue: 0)?.withSymbolConfiguration(.init(pointSize: 14.5, weight: .regular, scale: .large))) }
        #expect(images[0].alignmentRect == images[1].alignmentRect)
    }

    private func glance(_ waiting: [String: Waiting], answering: Set<String> = ["laptop"]) -> Glance {
        Glance(waiting: waiting, answering: answering, hasMachines: true, moves: [:])
    }
}
