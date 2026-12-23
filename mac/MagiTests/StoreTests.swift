import Foundation
import Observation
import Testing

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct StoreTests {
    let home = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)

    @Test func showsALiveFileChangeWithinASecond() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        try publish(fixture("live/laptop.json"), as: "laptop", in: home)
        await until { store.machines["laptop"]?.cores == 10 }
        let start = ContinuousClock.now
        try publish(fixture("live/box.json"), as: "laptop", in: home)
        await until { store.machines["laptop"]?.cores == 12 }
        let latency = ContinuousClock.now - start
        print("A live file change reached the store in \(latency.formatted(.units(allowed: [.milliseconds], fractionalPart: .show(length: 2))))")
        #expect(latency < .seconds(1))
    }

    @Test func keepsTheFirstOfEachSessionAMachineRepeats() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        var live = try #require(JSONSerialization.jsonObject(with: fixture("live/laptop.json")) as? [String: Any])
        let sessions = try #require(live["sessions"] as? [[String: Any]])
        live["sessions"] = [sessions[0], sessions[0].merging(["title": "again"]) { $1 }]
        try publish(JSONSerialization.data(withJSONObject: live), as: "laptop", in: home)
        await until { store.machines["laptop"] != nil }
        #expect(store.rows.map(\.session.title) == ["Shop checkout fix"])
        #expect(Glance(store: store).waiting.count == 1)
    }

    @Test func keepsWhatItLastReadOfAMachineWhoseLiveFileCantBeRead() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        try publish(fixture("live/laptop.json"), as: "laptop", in: home)
        await until { store.machines["laptop"] != nil }
        try publish(Data(#"{"name":"#.utf8), as: "laptop", in: home)
        try publish(fixture("live/box.json"), as: "box", in: home)
        await until { store.machines["box"] != nil }
        #expect(store.machines["laptop"]?.cores == 10)
    }

    @Test func followsMagisFoldersWhileTheyAreGoneAndOnceTheyAreMadeAgain() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        try publish(fixture("live/laptop.json"), as: "laptop", in: home)
        await until { store.machines["laptop"] != nil }
        try FileManager.default.removeItem(at: home.appending(path: "live"))
        try await Task.sleep(for: .milliseconds(200))
        try fixture("machines.json").write(to: home.appending(path: "machines.json"), options: .atomic)
        await until { !store.hosts.isEmpty }
        try FileManager.default.removeItem(at: home)
        try await Task.sleep(for: .milliseconds(200))
        try FileManager.default.createDirectory(at: home.appending(path: "live"), withIntermediateDirectories: true)
        try publish(fixture("live/box.json"), as: "box", in: home)
        try Data(#"{"machines":[{"label":"studio","reachable":false,"setUp":true}]}"#.utf8).write(to: home.appending(path: "machines.json"), options: .atomic)
        await until { store.machines["box"] != nil && store.hosts == [RexHost(label: "studio", reachable: false, setUp: true, rex: nil)] }
    }

    @Test func stopsAnsweringAtTheDeadline() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        let written = Date.now.addingTimeInterval(-39.5)
        let live = String(decoding: try fixture("live/laptop.json"), as: UTF8.self).replacing("2026-11-20T17:45:33.936688+01:00", with: written.formatted(Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
        try publish(Data(live.utf8), as: "laptop", in: home)
        await until { store.answering.contains("laptop") }
        let heard = try #require(store.machines["laptop"]?.heard)
        await until { !store.answering.contains("laptop") }
        #expect(Date.now.timeIntervalSince(heard) >= Machine.quietAfter)
    }

    @Test func listsTheMachinesFileAsTheWatcherRewritesItAndNoneWithoutIt() async throws {
        defer { try? FileManager.default.removeItem(at: home) }
        let store = Store(home: home)
        #expect(store.hosts.isEmpty)
        let file = home.appending(path: "machines.json")
        try fixture("machines.json").write(to: file, options: .atomic)
        await until { store.hosts == [RexHost(label: "homelab", reachable: true, setUp: true, rex: "0.1.0-preview.27"), RexHost(label: "box", reachable: false, setUp: true, rex: nil), RexHost(label: "studio", reachable: true, setUp: false, rex: "0.1.0-preview.27")] }
        try Data(#"{"machines":[{"label":"studio","reachable":false,"setUp":true}]}"#.utf8).write(to: file, options: .atomic)
        await until { store.hosts == [RexHost(label: "studio", reachable: false, setUp: true, rex: nil)] }
        try FileManager.default.removeItem(at: file)
        await until { store.hosts.isEmpty }
    }
}

func publish(_ data: Data, as name: String, in home: URL) throws {
    let live = home.appending(path: "live")
    let temp = live.appending(path: "\(name).json.1")
    try data.write(to: temp)
    #expect(rename(temp.path, live.appending(path: "\(name).json").path) == 0)
}

@MainActor func until(_ condition: @escaping @MainActor () -> Bool) async {
    for await met in Observations(condition) where met {
        return
    }
}
