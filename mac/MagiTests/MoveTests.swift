import Foundation
import Testing

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct MoveTests {
    let home = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    let blog = "d3bd1577-d46f-4993-9dc0-58bb9f12635e"
    let list = Copy(git: true, branch: "drafts", changed: 3, files: nil, untracked: ["notes/idea.md"], leftOut: ["build/out.o"], size: 48211, secrets: [".env"], lfs: 2)
    let digest = "3f9a0c6e1d2b4a58e7c1f0d93b6a2e4c5d8f7a1b0c9e2d3f4a5b6c7d8e9f0a1b"

    var requests: URL {
        home.appending(path: "requests")
    }

    @Test func readsEveryStateTheWatcherReports() throws {
        let moves = try JSONDecoder.magi.decode(Moves.self, from: fixture("moves.json")).moves
        #expect(moves.map(\.request) == ["5b1c7e2a-9d4f-4a61-8c3e-2f7a9b0d1e64", "7a9c1e3b-5d7f-4b2a-9c4e-6f8a0b2d4c6e", "2d4f6a8c-0e1b-4c3d-8e5f-7a9b1c3d5e7f", "8e2d4f6a-1b3c-4d5e-9f7a-0b1c2d3e4f5a", "9b1d3f5a-7c9e-4b2d-a4f6-8b0c2e4f6a8c", "0c3a5e7b-2d4f-4b6a-8c1e-3f5a7b9d0e2c", "6f8b0d2e-4a6c-4e1b-9d3f-5a7c9e1b3d5f"])
        #expect(moves.map(\.stage) == [.confirm(list, digest: digest, changed: false), .waiting, .queued, .moving("sync"), .interrupted("magi's watcher restarted during the move; magi settles it on its own"), .moved, .failed("the request is too old")])
        let changed = try JSONDecoder.magi.decode(MoveEntry.self, from: Data(#"{"request":"r","session":"s","from":"a","to":"b","state":"confirm","list":{"git":false,"files":4,"size":10},"digest":"\#(digest)","error":"what goes changed since the user's yes"}"#.utf8))
        #expect(changed.stage == .confirm(Copy(git: false, branch: nil, changed: nil, files: 4, untracked: nil, leftOut: nil, size: 10, secrets: nil, lfs: nil), digest: digest, changed: true))
        #expect(throws: DecodingError.self) { try JSONDecoder.magi.decode(MoveEntry.self, from: Data(#"{"request":"r","state":"teleported"}"#.utf8)) }
    }

    @Test func listsWhatGoesAcrossAsTheWatcherDescribesIt() {
        #expect(list.lines == ["Branch drafts, its commits and 3 changed files", "Files git doesn't track yet: notes/idea.md", "Changed and new files, up to 48 kB", "Left out by exclude in magi's config: build/out.o", "Secret files, by name only: .env", "2 files through Git LFS", "The conversation and its project memory"])
        let detached = Copy(git: true, branch: nil, changed: 1, files: nil, untracked: ["a", "b", "c", "d", "e", "f", "g"], leftOut: nil, size: 0, secrets: nil, lfs: nil)
        #expect(detached.lines == ["The detached HEAD, its commits and 1 changed file", "Files git doesn't track yet: a, b, c, d, e, and 2 more", "The conversation and its project memory"])
        let folder = Copy(git: false, branch: nil, changed: nil, files: 1, untracked: nil, leftOut: nil, size: 10, secrets: ["key.pem"], lfs: nil)
        #expect(folder.lines == ["The folder, 1 file (10 bytes)", "Secret files, by name only: key.pem", "The conversation and its project memory"])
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
        #expect(row().refusal(to: "homelab", here: "laptop", answering: ["laptop"]) == .notAnswering)
        #expect(row().refusal(to: "homelab", here: "laptop", answering: ["homelab"]) == .notAnswering)
        #expect(row(state: "waiting").refusal(to: "homelab", here: "laptop", answering: all) == .waiting)
        #expect(row(entrypoint: "claude-desktop", hostSession: "local_1").refusal(to: "homelab", here: "laptop", answering: all) == .claudeApp)
        #expect(row(entrypoint: "sdk-cli").refusal(to: "homelab", here: "laptop", answering: all) == .remoteControl)
        #expect(row(entrypoint: nil).refusal(to: "homelab", here: "laptop", answering: all) == .olderMagi)
        #expect(row(state: "waiting", entrypoint: nil).refusal(to: "laptop", here: "laptop", answering: all) == .alreadyHere)
    }

    @Test func writesAPreviewRequestTheWatcherAccepts() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        let started = Date.now.addingTimeInterval(-1)
        #expect(try store.targets(row(store)).map { [$0.name, $0.refusal?.reason] } == [["homelab", nil]])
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
        try publish(live(sessions: [blogSession]), as: "homelab", in: home)
        await until { store.rows.contains { $0.id == blog && $0.machine == "homelab" } }
        #expect(store.rows.count { $0.id == blog } == 1)
        await until { store.announcements.isEmpty }
        try publish(live(ssh: "homelab", sessions: []), as: "homelab", in: home)
        await until { store.machines["homelab"]?.sessions.isEmpty == true }
        #expect(!store.rows.contains { $0.id == blog })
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
        #expect(store.announcements == [blog: "What goes to homelab changed; check it again before Blog drafts moves"])
    }

    @Test func waitsForTheWatcherToHonourACancelledMove() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (preview, _) = try only()
        try report([entry(preview, "confirm", list: true)])
        await until { store.transfer(blog)?.stage == .confirm(list, digest: digest, changed: false) }
        store.confirm(blog)
        try FileManager.default.removeItem(at: requests.appending(path: "\(preview).json"))
        let (move, _) = try only()
        try report([entry(move, "waiting")])
        await until { store.transfer(blog)?.stage == .waiting }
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
        await until { store.transfer(blog)?.stage == .failed("magi's watcher didn't answer, so nothing moved") }
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "checking")])
        await until { store.transfer(blog)?.request.id == id }
        try await Task.sleep(for: .milliseconds(500))
        #expect(store.transfer(blog)?.stage == .checking)
    }

    @Test func showsTheTargetsCopyWhileBothMachinesListTheSession() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        try publish(live(ssh: "homelab", sessions: [blogSession.merging(["state": "idle"]) { $1 }]), as: "homelab", in: home)
        await until { store.machines["homelab"]?.sessions.count == 1 }
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["homelab"])
        store.move(try #require(store.rows.first { $0.id == blog }), to: "laptop")
        #expect(store.rows.filter { $0.id == blog }.map(\.machine) == ["laptop"])
    }

    @Test func reportsAFailureUntilItIsDismissed() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "failed", error: "Blog drafts on laptop is waiting on you")])
        await until { store.transfer(blog)?.stage == .failed("Blog drafts on laptop is waiting on you") }
        #expect(store.announcements == [blog: "Blog drafts didn't move to homelab"])
        try report([])
        try await Task.sleep(for: .milliseconds(200))
        #expect(store.transfer(blog)?.stage == .failed("Blog drafts on laptop is waiting on you"))
        store.cancel(blog)
        #expect(store.transfer(blog)?.stage == nil && store.announcements.isEmpty)
    }

    @Test func reportsAnInterruptedMoveAsMagiSettlingIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try report([entry(id, "interrupted", error: "magi's watcher restarted during the move; magi settles it on its own")])
        await until { store.transfer(blog)?.stage == .interrupted("magi's watcher restarted during the move; magi settles it on its own") }
        #expect(store.announcements == [blog: "Moving Blog drafts to homelab was interrupted; magi settles it"])
    }

    @Test func cancelsARequestWhetherOrNotTheWatcherTookIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = try await twoMachines()
        store.move(try row(store), to: "homelab")
        store.cancel(blog)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.path).isEmpty)
        #expect(store.transfer(blog)?.stage == nil)
        store.move(try row(store), to: "homelab")
        let (id, _) = try only()
        try FileManager.default.createDirectory(at: requests.appending(path: "taken"), withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        try FileManager.default.moveItem(at: requests.appending(path: "\(id).json"), to: requests.appending(path: "taken/\(id).json"))
        try report([entry(id, "waiting")])
        await until { store.transfer(blog)?.stage == .waiting }
        store.cancel(blog)
        #expect(try FileManager.default.contentsOfDirectory(atPath: requests.appending(path: "taken").path).isEmpty)
        #expect(store.transfer(blog)?.stage == nil)
    }

    @Test func announcesEachOutcomeOnce() {
        let moved = Glance(waiting: [:], answering: [], hasMachines: true, moves: ["a": "Blog drafts moved to homelab"])
        let failed = Glance(waiting: [:], answering: [], hasMachines: true, moves: ["a": "Blog drafts didn't move to homelab", "b": "Infra moved to laptop"])
        #expect(moved.settled(after: nil).isEmpty)
        #expect(moved.settled(after: Glance(waiting: [:], answering: [], hasMachines: true, moves: [:])) == ["Blog drafts moved to homelab"])
        #expect(moved.settled(after: moved).isEmpty)
        #expect(failed.settled(after: moved) == ["Blog drafts didn't move to homelab", "Infra moved to laptop"])
    }

    private var blogSession: [String: Any] {
        ["id": blog, "title": "Blog drafts", "folder": "/Users/sam/code/blog", "state": "busy", "entrypoint": "cli", "tmux": "%3", "cpu": 5, "memoryMB": 533]
    }

    private func live(ssh: String = "", sessions: [[String: Any]]) throws -> Data {
        try JSONSerialization.data(withJSONObject: ["answering": true, "heard": Date.now.formatted(.iso8601), "ssh": ssh, "cores": 8, "load": 1, "memory": ["usedMB": 1, "totalMB": 2], "disk": ["usedMB": 1, "totalMB": 2], "sessions": sessions])
    }

    private func twoMachines(patience: Duration = .seconds(130)) async throws -> Store {
        let store = Store(home: home, patience: patience)
        try publish(live(sessions: [blogSession]), as: "laptop", in: home)
        try publish(live(ssh: "homelab", sessions: []), as: "homelab", in: home)
        await until { store.machines.count == 2 }
        return store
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

    private func entry(_ request: String, _ state: String, step: String? = nil, list: Bool = false, error: String? = nil) -> [String: Any] {
        var entry: [String: Any] = ["request": request, "session": blog, "title": "Blog drafts", "from": "laptop", "to": "homelab", "state": state]
        entry["step"] = step
        entry["error"] = error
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
