import Foundation
import Testing

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct MoveTests {
    let home = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    let blog = "d3bd1577-d46f-4993-9dc0-58bb9f12635e"
    let notes = "4a7c9e1b-3d5f-4a2c-8e6b-0d2f4a6c8e1b"
    let list = Copy(git: true, branch: "drafts", changed: 3, files: nil, untracked: ["notes/idea.md"], leftOut: ["build/out.o"], size: 48211, secrets: [".env"], lfs: 2)
    let digest = "3f9a0c6e1d2b4a58e7c1f0d93b6a2e4c5d8f7a1b0c9e2d3f4a5b6c7d8e9f0a1b"
    let silence = "magi didn't answer, so nothing moved"

    var requests: URL {
        home.appending(path: "requests")
    }

    @Test func readsEveryStateTheWatcherReports() throws {
        let moves = try JSONDecoder.magi.decode(Moves.self, from: fixture("moves.json")).moves
        #expect(moves.map(\.request) == ["1d3f5a7c-9e1b-4d3f-8a5c-7e9b1d3f5a7c", "3e5a7c9b-1d3f-4e5a-9c7b-1d3f5a7c9e1b", "5b1c7e2a-9d4f-4a61-8c3e-2f7a9b0d1e64", "7a9c1e3b-5d7f-4b2a-9c4e-6f8a0b2d4c6e", "2d4f6a8c-0e1b-4c3d-8e5f-7a9b1c3d5e7f", "8e2d4f6a-1b3c-4d5e-9f7a-0b1c2d3e4f5a", "9b1d3f5a-7c9e-4b2d-a4f6-8b0c2e4f6a8c", "0c3a5e7b-2d4f-4b6a-8c1e-3f5a7b9d0e2c", "6f8b0d2e-4a6c-4e1b-9d3f-5a7c9e1b3d5f"])
        #expect(moves.map(\.stage) == [.checking, .cancelled, .confirm(list, digest: digest, changed: false), .waiting, .queued, .moving("sync"), .interrupted("magi's watcher restarted during the move; magi settles it on its own"), .moved, .failed("the request is too old")])
        #expect(moves.map(\.finished) == [false, true, true, false, false, false, false, true, true])
        #expect([moves[0].session, moves[0].from, moves[0].to] == [blog, "laptop", "homelab"] && moves[8].session.isEmpty)
        let changed = try JSONDecoder.magi.decode(MoveEntry.self, from: Data(#"{"request":"r","session":"s","from":"a","to":"b","state":"confirm","list":{"git":false,"files":4,"size":10},"digest":"\#(digest)","error":"what goes changed since the user's yes"}"#.utf8))
        #expect(changed.stage == .confirm(Copy(git: false, branch: nil, changed: nil, files: 4, untracked: nil, leftOut: nil, size: 10, secrets: nil, lfs: nil), digest: digest, changed: true))
        #expect(throws: DecodingError.self) { try JSONDecoder.magi.decode(MoveEntry.self, from: Data(#"{"request":"r","session":"s","from":"a","to":"b","state":"teleported"}"#.utf8)) }
    }

    @Test func listsWhatGoesAcrossAsTheWatcherDescribesIt() {
        #expect(list.lines == ["Branch drafts, its commits and 3 changed files", "Files Git doesn't track yet: notes/idea.md", "Changed and new files, up to 48 kB", "Left out by magi's exclude setting: build/out.o", "Secret files that go across: .env", "2 files through Git LFS", "The conversation and its project memory"])
        let detached = Copy(git: true, branch: nil, changed: 1, files: nil, untracked: ["a", "b", "c", "d", "e", "f", "g"], leftOut: nil, size: 0, secrets: nil, lfs: nil)
        #expect(detached.lines == ["The current commit (no branch), its commits and 1 changed file", "Files Git doesn't track yet: a, b, c, d, e, and 2 more", "The conversation and its project memory"])
        let folder = Copy(git: false, branch: nil, changed: nil, files: 1, untracked: nil, leftOut: nil, size: 10, secrets: ["key.pem"], lfs: nil)
        #expect(folder.lines == ["The folder, 1 file (10 bytes)", "Secret files that go across: key.pem", "The conversation and its project memory"])
    }

    @Test func namesEachStepOfAMoveInWords() {
        let steps = ["inspect", "confirm", "stop", "recheck", "sync", "transcript", "launch", "panes", "start", "ports", "unknown"]
        #expect(steps.map(Stage.words(for:)) == ["checking", "checking", "stopping the session", "checking", "copying files", "copying the conversation", "starting it there", "starting it there", "starting it there", "starting it there", nil])
    }

    @Test func readsHowEachSessionWasStarted() throws {
        let laptop = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/laptop.json"))
        let homelab = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/homelab.json"))
        #expect(laptop.sessions.map(\.entrypoint) == ["claude-desktop", "cli"])
        #expect(homelab.sessions.map(\.entrypoint) == [nil])
    }

    @Test func refusesEveryMoveTheWatcherWouldRefuse() {
        func row(_ machine: String = "laptop", state: String = "idle", entrypoint: String? = "cli", hostSession: String? = nil) -> Row {
            Row(machine: machine, remote: nil, session: session("s", state: state, hostSession: hostSession, entrypoint: entrypoint))
        }
        let all: Set = ["laptop", "homelab", "box"]
        #expect(row().refusal(to: "homelab", here: "laptop", answering: all) == nil)
        #expect(row("homelab").refusal(to: "laptop", here: "laptop", answering: all) == nil)
        #expect(row(state: "busy").refusal(to: "homelab", here: "laptop", answering: all) == nil)
        #expect(row().refusal(to: "laptop", here: "laptop", answering: all) == .alreadyHere)
        #expect(row("homelab").refusal(to: "box", here: "laptop", answering: all) == .notThisMac)
        #expect(row().refusal(to: "homelab", here: nil, answering: all) == .notThisMac)
        #expect(row().refusal(to: "homelab", here: "laptop", answering: ["laptop"]) == .notAnswering("homelab"))
        #expect(row().refusal(to: "homelab", here: "laptop", answering: ["homelab"]) == .notAnswering("laptop"))
        #expect(row(state: "waiting").refusal(to: "homelab", here: "laptop", answering: all) == .waiting)
        #expect(row(entrypoint: "claude-desktop", hostSession: "local_1").refusal(to: "homelab", here: "laptop", answering: all) == .claudeApp)
        #expect(row(entrypoint: "claude-desktop").refusal(to: "homelab", here: "laptop", answering: all) == .claudeApp)
        #expect(row(entrypoint: "sdk-cli").refusal(to: "homelab", here: "laptop", answering: all) == .notCLI)
        #expect(row(entrypoint: "claude-vscode").refusal(to: "homelab", here: "laptop", answering: all) == .notCLI)
        #expect(row(entrypoint: nil).refusal(to: "homelab", here: "laptop", answering: all) == .olderMagi("laptop"))
        #expect(row(state: "waiting", entrypoint: nil).refusal(to: "laptop", here: "laptop", answering: all) == .alreadyHere)
    }

    @Test func offersEveryOtherMachineWithTheReasonItRefuses() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        try publish(live(ssh: "box", answering: false, sessions: []), as: "box", in: home)
        await until { store.machines.count == 3 }
        let targets = try store.targets(row(store))
        #expect(Dictionary(uniqueKeysWithValues: targets.map { ($0.name, $0.refusal) }) == ["homelab": nil, "box": .notAnswering("box")])
    }

    @Test func writesAPreviewRequestTheWatcherAccepts() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        let started = Date.now.addingTimeInterval(-1)
        store.move(try row(store), to: "homelab")
        let (id, request) = try only()
        #expect(try mode(requests) == 0o700 && mode(requests.appending(path: "\(id).json")) == 0o600)
        #expect(try FileManager.default.attributesOfItem(atPath: requests.appending(path: "\(id).json").path)[.type] as? FileAttributeType == .typeRegular)
        #expect(id.wholeMatch(of: /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/) != nil)
        #expect(Set(request.keys) == ["v", "id", "kind", "session", "from", "to", "pid", "created"])
        #expect(request["v"] as? Int == 1 && request["id"] as? String == id && request["kind"] as? String == "preview")
        #expect(request["session"] as? String == blog && request["from"] as? String == "laptop" && request["to"] as? String == "homelab")
        #expect(request["pid"] as? Int32 == getpid())
        let created = try Date(#require(request["created"] as? String), strategy: .iso8601)
        #expect(created >= started && created <= .now)
        #expect(try Data(contentsOf: requests.appending(path: "\(id).json")).count <= 4096)
        #expect(store.transfer(blog)?.stage == .checking)
    }

    @Test func failsInlineWhenARequestCantBeWritten() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        try FileManager.default.createDirectory(at: requests, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o500])
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: requests.path) }
        store.move(try row(store), to: "homelab")
        #expect(store.transfer(blog)?.buttons == [.ok] && store.transfer(blog)?.stage.inFlight == false)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
    }

    @Test func followsAMoveFromItsPreviewToItsNewMachine() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (preview, _) = try only()
        try report([entry(preview, "checking")])
        try report([entry(preview, "confirm", list: true)])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: false) }
        store.confirm(blog)
        try FileManager.default.removeItem(at: requests.appending(path: "\(preview).json"))
        let (move, request) = try only()
        #expect(move != preview && request["kind"] as? String == "move" && request["digest"] as? String == digest)
        #expect(Set(request.keys) == ["v", "id", "kind", "session", "from", "to", "pid", "created", "digest"])
        #expect(store.transfer(blog)?.stage == .checking)
        try report([entry(preview, "confirm", list: true), entry(move, "confirm", list: true, error: "what goes changed since the user's yes")])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: true) }
        for (state, stage) in [("waiting", Stage.waiting), ("queued", .queued), ("moving", .moving("sync"))] {
            try report([entry(move, state, step: "sync")])
            await until { store.transfer(blog)?.stage == stage }
        }
        try publish(live(sessions: []), as: "laptop", in: home)
        await until { store.machines["laptop"]?.sessions.isEmpty == true }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["laptop"])
        try report([entry(move, "moved")])
        await until { store.transfer(blog)?.stage == nil }
        #expect(store.announcements == [blog: "Blog drafts moved to homelab"])
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["laptop"])
        try publish(live(ssh: "homelab", sessions: [blogSession]), as: "homelab", in: home)
        await until { store.announcements.isEmpty }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
        try publish(live(ssh: "homelab", sessions: []), as: "homelab", in: home)
        await until { store.machines["homelab"]?.sessions.isEmpty == true }
        #expect(!store.rows.contains { $0.id == blog })
    }

    @Test func keepsAMovedSessionOnItsNewMachineWhileTheOldOneStillListsIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        let move = try await moved(store)
        try publish(live(ssh: "homelab", sessions: [blogSession.merging(["since": Date.now.addingTimeInterval(-3600).formatted(.iso8601)]) { $1 }]), as: "homelab", in: home)
        await until { store.machines["homelab"]?.sessions.count == 1 }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"] && store.announcements.count == 1)
        try publish(live(sessions: []), as: "laptop", in: home)
        await until { store.announcements.isEmpty }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
        try report([entry(move, "moved")])
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
    }

    @Test func clearsAMovedTransferOnceItsEntryIsGone() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        _ = try await moved(store)
        try report([])
        await until { store.announcements.isEmpty }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["laptop"])
    }

    @Test func prefersTheNewestCopyUnlessAMoveSaysOtherwise() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        try publish(live(sessions: [blogSession.merging(["since": Date.now.addingTimeInterval(-60).formatted(.iso8601)]) { $1 }]), as: "laptop", in: home)
        try publish(live(ssh: "homelab", sessions: [blogSession.merging(["since": Date.now.addingTimeInterval(-3600).formatted(.iso8601)]) { $1 }]), as: "homelab", in: home)
        await until { store.machines["homelab"]?.sessions.count == 1 && store.machines["laptop"]?.sessions.first?.since != nil }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["laptop"])
        store.move(try row(store), to: "homelab")
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
    }

    @Test func followsTwoMovesAtOnceAndIgnoresOtherRequests() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines(sessions: [blogSession, notesSession])
        store.move(try row(store), to: "homelab")
        let (first, _) = try only()
        try FileManager.default.removeItem(at: requests.appending(path: "\(first).json"))
        store.move(try #require(store.rows.first { $0.id == notes }), to: "homelab")
        let (second, _) = try only()
        let other = entry(UUID().uuidString.lowercased(), "waiting").merging(["session": "1a1a1a1a-1111-2222-3333-444444444444"]) { $1 }
        try report([entry(first, "failed", error: "the session started a turn"), entry(second, "checking", session: notes), other])
        await until { store.transfer(blog)?.stage == .failed("the session started a turn") }
        #expect(store.transfer(notes)?.stage == .checking && store.transfer("1a1a1a1a-1111-2222-3333-444444444444") == nil)
        try report([entry(second, "waiting", session: notes)])
        await until { store.transfer(notes)?.stage == .waiting }
        #expect(store.transfer(blog)?.stage == .failed("the session started a turn"))
        store.cancel(blog)
        #expect(store.transfer(blog) == nil && store.transfer(notes)?.stage == .waiting)
    }

    @Test func picksUpAnUnfinishedMoveAfterARelaunch() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let move = UUID().uuidString.lowercased()
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        try report([entry(move, "waiting"), entry(UUID().uuidString.lowercased(), "confirm", list: true, session: notes)])
        let store = try await twoMachines(sessions: [blogSession, notesSession])
        await until { store.transfer(blog)?.stage == .waiting }
        #expect(store.transfer(blog)?.heard == true && store.transfer(blog)?.request.id == move && store.transfer(notes) == nil)
        store.cancel(blog)
        #expect(store.transfer(blog)?.cancelling == true)
        try report([entry(move, "cancelled")])
        await until { store.transfer(blog) == nil }
        try report([entry(move, "waiting"), entry(UUID().uuidString.lowercased(), "queued", session: notes)])
        await until { store.transfer(notes)?.stage == .queued }
        #expect(store.transfer(blog) == nil)
    }

    @Test func announcesTheListOnceItIsReady() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "confirm", list: true)])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: false) }
        #expect(store.announcements == [blog: "Check what goes to homelab before Blog drafts moves"])
        try report([entry(id, "confirm", list: true, error: "what goes changed since the user's yes")])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: true) }
        #expect(store.announcements == [blog: "The list for homelab changed. Check it again before Blog drafts moves"])
    }

    @Test func waitsForTheWatcherToHonourACancelledMove() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        let move = try await waiting(store)
        store.cancel(blog)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
        #expect(store.transfer(blog)?.cancelling == true && store.moving)
        try report([entry(move, "moving", step: "stop")])
        await until { store.transfer(blog)?.stage == .moving("stop") }
        #expect(store.transfer(blog)?.cancelling == true)
        try report([entry(move, "cancelled")])
        await until { store.transfer(blog) == nil }
        #expect(!store.moving)
    }

    @Test func givesUpCancellingWhenTheWatcherNeverConfirms() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines(patience: .milliseconds(400))
        _ = try await waiting(store)
        store.cancel(blog)
        #expect(store.transfer(blog)?.withdrawing == true)
        await until { store.transfer(blog)?.stage == .failed(silence) }
        #expect(store.transfer(blog)?.cancelling == false && !store.moving)
    }

    @Test func failsAMoveWhenThisMacsWatcherStopsAnswering() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        _ = try await waiting(store)
        try publish(live(answering: false, sessions: [blogSession]), as: "laptop", in: home)
        await until { store.transfer(blog)?.stage == .failed(silence) }
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
    }

    @Test func keepsAMoveThatAlreadyStoppedTheSessionWhenThisMacGoesQuiet() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        let move = try await waiting(store)
        try report([entry(move, "moving", step: "sync")])
        await until { store.transfer(blog)?.stage == .moving("sync") }
        try publish(live(answering: false, sessions: []), as: "laptop", in: home)
        await until { store.answering == ["homelab"] }
        #expect(store.transfer(blog)?.stage == .moving("sync"))
    }

    @Test func pinsAnAdoptedMoveToTheMachineItLeaves() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        let move = UUID().uuidString.lowercased()
        try report([entry(move, "moving", step: "start")])
        let store = try await twoMachines(homelab: [blogSession.merging(["since": Date.now.formatted(.iso8601)]) { $1 }])
        await until { store.transfer(blog)?.stage == .moving("start") }
        #expect(store.transfer(blog)?.row.machine == "laptop")
        try report([entry(move, "moved")])
        try publish(live(sessions: []), as: "laptop", in: home)
        await until { store.announcements.isEmpty && store.machines["laptop"]?.sessions.isEmpty == true }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
    }

    @Test func dropsAMoveTheWatcherHasNotTakenAtOnce() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (preview, _) = try only()
        try report([entry(preview, "confirm", list: true)])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: false) }
        store.confirm(blog)
        store.cancel(blog)
        #expect(store.transfer(blog) == nil && !store.moving)
    }

    @Test func failsARequestTheWatcherNeverAnswers() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines(patience: .milliseconds(300))
        store.move(try row(store), to: "homelab")
        await until { store.transfer(blog)?.stage == .failed(silence) }
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "checking")])
        await until { store.transfer(blog)?.heard == true }
        try await Task.sleep(for: .milliseconds(500))
        #expect(store.transfer(blog)?.stage == .checking)
    }

    @Test func reportsAnInterruptedMoveAsMagiSettlingIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "interrupted", error: "magi's watcher restarted during the move; magi settles it on its own")])
        await until { store.transfer(blog)?.stage == .interrupted("magi's watcher restarted during the move; magi settles it on its own") }
        #expect(store.announcements == [blog: "Moving Blog drafts to homelab was interrupted. magi will finish it or put it back"])
    }

    @Test func cancelsAPreviewWhetherOrNotTheWatcherTookIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        store.cancel(blog)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty && store.transfer(blog) == nil)
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try FileManager.default.createDirectory(at: requests.appending(path: "taken"), withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        try FileManager.default.moveItem(at: requests.appending(path: "\(id).json"), to: requests.appending(path: "taken/\(id).json"))
        try report([entry(id, "checking")])
        await until { store.transfer(blog)?.heard == true }
        store.cancel(blog)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.appending(path: "taken").path).isEmpty && store.transfer(blog) == nil)
    }

    @Test func announcesEachOutcomeOnce() {
        let moved = Glance(waiting: [:], answering: [], hasMachines: true, moves: ["a": "Blog drafts moved to homelab"])
        let failed = Glance(waiting: [:], answering: [], hasMachines: true, moves: ["a": "Blog drafts didn't move to homelab", "b": "Infra moved to laptop"])
        #expect(moved.moveAnnouncements(after: nil).isEmpty)
        #expect(moved.moveAnnouncements(after: Glance(waiting: [:], answering: [], hasMachines: true, moves: [:])) == ["Blog drafts moved to homelab"])
        #expect(moved.moveAnnouncements(after: moved).isEmpty)
        #expect(failed.moveAnnouncements(after: moved) == ["Blog drafts didn't move to homelab", "Infra moved to laptop"])
    }

    private var blogSession: [String: Any] {
        ["id": blog, "title": "Blog drafts", "folder": "/Users/sam/code/blog", "state": "busy", "entrypoint": "cli", "tmux": "%3", "cpu": 5, "memoryMB": 533]
    }

    private var notesSession: [String: Any] {
        ["id": notes, "title": "Notes", "folder": "/Users/sam/notes", "state": "idle", "entrypoint": "cli", "cpu": 0, "memoryMB": 120]
    }

    private func live(ssh: String = "", answering: Bool = true, sessions: [[String: Any]]) throws -> Data {
        try JSONSerialization.data(withJSONObject: ["answering": answering, "heard": Date.now.formatted(.iso8601), "ssh": ssh, "cores": 8, "load": 1, "memory": ["usedMB": 1, "totalMB": 2], "disk": ["usedMB": 1, "totalMB": 2], "sessions": sessions])
    }

    private func twoMachines(sessions: [[String: Any]]? = nil, homelab: [[String: Any]] = [], patience: Duration = .seconds(130)) async throws -> Store {
        try FileManager.default.createDirectory(at: home.appending(path: "live"), withIntermediateDirectories: true)
        try publish(live(sessions: sessions ?? [blogSession]), as: "laptop", in: home)
        try publish(live(ssh: "homelab", sessions: homelab), as: "homelab", in: home)
        let store = Store(home: home, patience: patience)
        await until { store.machines.count == 2 }
        return store
    }

    private func waiting(_ store: Store) async throws -> String {
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try FileManager.default.removeItem(at: requests.appending(path: "\(id).json"))
        try report([entry(id, "confirm", list: true)])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: false) }
        store.confirm(blog)
        let (move, _) = try only()
        try report([entry(move, "waiting")])
        await until { store.transfer(blog)?.stage == .waiting }
        return move
    }

    private func moved(_ store: Store) async throws -> String {
        let move = try await waiting(store)
        try report([entry(move, "moved")])
        await until { store.announcements == [blog: "Blog drafts moved to homelab"] }
        return move
    }

    private func row(_ store: Store) throws -> Row {
        try #require(store.rows.first { $0.id == blog })
    }

    private func only() throws -> (String, [String: Any]) {
        let names = try FileManager.default.contentsOfDirectory(atPath: requests.path).filter { $0 != "taken" }
        try #require(names.count == 1, "\(names)")
        let id = String(try #require(names[0].wholeMatch(of: /(.+)\.json/)).1)
        let object = try JSONSerialization.jsonObject(with: Data(contentsOf: requests.appending(path: names[0])))
        return (id, try #require(object as? [String: Any]))
    }

    private func mode(_ url: URL) throws -> Int {
        try #require(FileManager.default.attributesOfItem(atPath: url.path)[.posixPermissions] as? Int)
    }

    private func entry(_ request: String, _ state: String, step: String? = nil, list: Bool = false, error: String? = nil, session: String? = nil) -> [String: Any] {
        var entry: [String: Any] = ["request": request, "session": session ?? blog, "title": "Blog drafts", "from": "laptop", "to": "homelab", "state": state]
        entry["step"] = step
        entry["error"] = error
        if ["confirm", "moved", "failed", "cancelled"].contains(state) {
            entry["finished"] = Date.now.formatted(.iso8601)
        }
        if list {
            entry["list"] = ["git": true, "branch": "drafts", "changed": 3, "untracked": ["notes/idea.md"], "leftOut": ["build/out.o"], "size": 48211, "secrets": [".env"], "lfs": 2]
            entry["digest"] = digest
        }
        return entry
    }

    private func report(_ entries: [[String: Any]]) throws {
        let temp = home.appending(path: "moves.json.1")
        try JSONSerialization.data(withJSONObject: ["moves": entries]).write(to: temp)
        #expect(rename(temp.path, home.appending(path: "moves.json").path) == 0)
    }
}
