import AppKit

@MainActor
final class Sample {
    struct Work {
        let id: String
        let agent: Agent
        let title: String
        let folder: String
        let minutes: Int
        var state: Session.Status
    }

    struct Station {
        let name: String
        let symbol: String
        let work: [Work]
    }

    enum Scene {
        case sessions, moving, machine
    }

    nonisolated static let stations = [
        Station(name: "laptop", symbol: "macbook", work: [Work(id: "notes", agent: .claude, title: "Write the release notes", folder: "website", minutes: 3, state: .busy)]),
        Station(name: "studio", symbol: "desktopcomputer", work: [Work(id: "pricing", agent: .agy, title: "Redesign the pricing page", folder: "website", minutes: 1, state: .waiting)]),
        Station(name: "homelab", symbol: "server.rack", work: [
            Work(id: "login", agent: .claude, title: "Fix the flaky login test", folder: "shop", minutes: 12, state: .busy),
            Work(id: "search", agent: .codex, title: "Speed up the search page", folder: "shop", minutes: 26, state: .busy),
        ]),
    ]

    private static let traveller = "notes"

    private(set) lazy var store = Store(home: home)
    let input = PanelInput()
    private let home = FileManager.default.temporaryDirectory.appending(path: "magi-sample-\(UUID().uuidString)")
    private var work: [String: [Work]]
    private var show: Task<Void, Never>?

    init() {
        work = Dictionary(uniqueKeysWithValues: Self.stations.map { ($0.name, $0.work) })
        try? FileManager.default.createDirectory(at: home.appending(path: "live"), withIntermediateDirectories: true)
        publish()
    }

    func play(_ scene: Scene) {
        show?.cancel()
        store.cancel(Self.traveller)
        input.guide?.show(scene == .machine ? "homelab" : nil)
        show = Task { [weak self] in
            while let self, !Task.isCancelled {
                switch scene {
                case .sessions: await answer()
                case .moving: await move()
                case .machine: await measure()
                }
            }
        }
    }

    func stop() {
        show?.cancel()
        try? FileManager.default.removeItem(at: home)
    }

    private func pause(_ seconds: Double) async {
        try? await Task.sleep(for: .seconds(seconds))
    }

    private func measure() async {
        await pause(2)
        publish()
    }

    private func answer() async {
        for state in [Session.Status.waiting, .busy] {
            await pause(2.4)
            guard !Task.isCancelled else { return }
            work["homelab"]?[0].state = state
            publish()
        }
    }

    private func move() async {
        await pause(1.2)
        guard !Task.isCancelled, let row = store.rows.first(where: { $0.id == Self.traveller }) else { return }
        let target = row.machine == "homelab" ? "laptop" : "homelab"
        await drag(row, to: target)
        await pause(0.8)
        report("confirm", ["list": ["git": true, "branch": "release-notes", "changed": 3, "size": 18432], "digest": "sample"])
        await pause(2.6)
        guard !Task.isCancelled else { return }
        store.confirm(row.id)
        for step in ["sync", "transcript", "launch"] {
            report("moving", ["step": step])
            await pause(0.9)
        }
        guard !Task.isCancelled, let moved = work[row.machine]?.first(where: { $0.id == row.id }) else { return }
        report("moved", ["finished": "now"])
        work[row.machine]?.removeAll { $0.id == row.id }
        work[target]?.append(moved)
        publish()
        await pause(2.4)
    }

    private func drag(_ row: Row, to target: String) async {
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion, let guide = input.guide, let frame = guide.frames.rows[.list]?[row.id], let tile = guide.frames.tiles[target] else {
            return store.move(row, to: target)
        }
        let carry = guide.carry, grab = CGPoint(x: 90, y: frame.height / 2), spot = Spot(name: target, frame: tile, accepts: true)
        carry.isGuided = true
        carry.lift(row, on: .list, grip: Grip(grab: grab, size: frame.size, pill: CarriedRow.pill(for: row)), home: frame.origin, reduced: false)
        await pause(0.35)
        let start = CACurrentMediaTime(), from = CGPoint(x: frame.minX + grab.x, y: frame.minY + grab.y)
        while !Task.isCancelled {
            let way = glided((CACurrentMediaTime() - start) / 0.9)
            carry.follow(to: CGPoint(x: from.x + (tile.midX - from.x) * way, y: from.y + (tile.midY - from.y) * way), spots: [spot])
            guard way < 1 else { break }
            await pause(1 / 120)
        }
        guard !Task.isCancelled else { return carry.cancel(on: .list) }
        await pause(0.25)
        carry.release { [store, show] in
            if show?.isCancelled == false {
                store.move($0, to: $1)
            }
        }
    }

    private func report(_ state: String, _ details: [String: Any]) {
        guard !Task.isCancelled, let request = store.transfer(Self.traveller)?.request else { return }
        let entry = ["request": request.id, "session": request.session, "from": request.from, "to": request.to, "state": state].merging(details) { $1 }
        write(["moves": [entry]], to: "moves.json")
    }

    private func publish() {
        let now = Date.now.timeIntervalSince1970
        for (index, station) in Self.stations.enumerated() {
            func load(_ time: Double) -> Int {
                Int(24 + 9 * Double(index) + 11 * sin(time / 41 + Double(index)) + 6 * sin(time / 13))
            }
            let sessions = (work[station.name] ?? []).map { work in
                [
                    "harness": work.agent.rawValue, "id": work.id, "title": work.title, "folder": "/code/\(work.folder)", "state": work.state.name,
                    "since": Date(timeIntervalSince1970: now - 60 * Double(work.minutes)).ISO8601Format(), "cpu": 6, "memoryMB": 410,
                    "cpuHistory": stride(from: now - 600, through: now, by: 30).map { ["at": $0, "cpu": load($0) / 6] },
                ] as [String: Any]
            }
            var machine: [String: Any] = [
                "answering": true, "heard": "2100-01-01T00:00:00Z", "agents": ["claude", "codex", "agy"], "cores": 10 + 4 * index, "load": Double(load(now)) / 10,
                "memory": ["usedMB": 14200 + 2600 * index, "totalMB": 32768], "disk": ["usedMB": 281_000, "totalMB": 994_000],
                "bootedAt": Date(timeIntervalSince1970: now - 780_000).ISO8601Format(),
                "history": stride(from: now - 900, through: now, by: 15).map { ["at": $0, "cpu": load($0), "rx": 9000 * load($0), "tx": 2100 * load($0 + 60)] },
                "sessions": sessions,
            ]
            if station.symbol == "macbook" {
                machine["battery"] = ["percent": 82, "onBattery": true]
            } else if station.symbol == "server.rack" {
                machine["ssh"] = station.name
            }
            write(machine, to: "live/\(station.name).json")
        }
    }

    private func write(_ object: [String: Any], to path: String) {
        try? JSONSerialization.data(withJSONObject: object).write(to: home.appending(path: path), options: .atomic)
    }
}

private extension Session.Status {
    var name: String {
        switch self {
        case .busy: "busy"
        case .waiting: "waiting"
        case .idle: "idle"
        case .other(let name): name
        }
    }
}
