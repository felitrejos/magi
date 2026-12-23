import Foundation
import SwiftUI
import Testing

func fixture(_ path: String) throws -> Data {
    try Data(contentsOf: URL(filePath: #filePath).deletingLastPathComponent().appending(path: "Fixtures/\(path)"))
}

struct LiveTests {
    @Test func readsEveryOptionalKeyOfALiveFile() throws {
        let laptop = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/laptop.json"))
        let box = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/box.json"))
        let (waiting, ghostty) = (laptop.sessions[0], laptop.sessions[1])
        #expect(laptop.heard?.timeIntervalSince1970 == 1795193133.936688 && box.critical == 105)
        #expect(waiting.waitingOn == "permission" && waiting.since?.timeIntervalSince1970 == 1795193063)
        #expect(laptop.pressure == .warning && laptop.swap?.usedMB == 1536 && laptop.bootedAt?.timeIntervalSince1970 == 1794989525)
        #expect(laptop.battery?.percent == 64 && laptop.battery?.onBattery == true)
        #expect(laptop.history?.last.map { [$0.cpu, $0.thermal, $0.rx, $0.tx] } == [31, 1, 2_400_000, 310_000] && ghostty.cpuHistory?.map(\.cpu) == [4, 6])
        #expect(waiting.hostSession == "local_7cbf1d10" && waiting.app == "com.anthropic.claudefordesktop" && laptop.sessions.map(\.refusal) == ["it isn't a terminal claude session", nil])
        #expect(ghostty.tty == "/dev/ttys007" && ghostty.app == "com.mitchellh.ghostty")
        #expect(box.sessions[0].rex == RexBlock(block: "block:01a2") && box.sessions[0].remoteControl?.absoluteString == "https://claude.ai/code/session_01AbCdEfGhIjKlMnOpQrStUv")
        #expect(box.sessions[1].rex == RexBlock(block: "block:01c3") && laptop.agents == ["claude", "codex"])
        #expect(box.sessions.map(\.product) == ["Claude Code", "Codex"] && box.sessions.map(\.showsUsage) == [true, false] && box.sessions[0].cpu == 1)
        #expect(box.sessions.map(\.agent) == [.claude, .codex])
    }

    @Test func showsWhichAgentRunsASessionOnlyOnceMachinesRunMoreThanOne() throws {
        let box = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/box.json"))
        let homelab = try fixture("live/homelab.json")
        let claudeOnly = try JSONDecoder.magi.decode(Machine.self, from: homelab)
        let codexThere = try JSONDecoder.magi.decode(Machine.self, from: Data(String(decoding: homelab, as: UTF8.self).replacing(#""harness":"claude""#, with: #""harness":"codex""#).utf8))
        #expect(![claudeOnly].runSeveralAgents && [claudeOnly, box].runSeveralAgents && [codexThere].runSeveralAgents)
    }

    @Test func tintsADeviceIconOnlyWhenAnotherMachineSharesIt() throws {
        let machines = try ["laptop", "box", "homelab"].reduce(into: [String: Machine]()) { $0[$1] = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/\($1).json")) }
        #expect(machines.devices == ["laptop": Device(symbol: "macbook", shade: nil), "box": Device(symbol: "server.rack", shade: 0), "homelab": Device(symbol: "server.rack", shade: 1)])
        #expect(machines.filter { $0.key != "box" }.devices["homelab"] == Device(symbol: "server.rack", shade: nil))
    }

    @Test func readsWhatAnOlderWatcherWrites() throws {
        for machine in ["laptop", "box", "homelab"] {
            _ = try JSONDecoder.magi.decode(Machine.self, from: fixture("released/live/\(machine).json"))
        }
        _ = try JSONDecoder.magi.decode(Moves.self, from: fixture("released/moves.json"))
        _ = try JSONDecoder.magi.decode(RexHosts.self, from: fixture("released/machines.json"))
        let older = try JSONDecoder.magi.decode(Session.self, from: Data(#"{"id":"a","title":"api","folder":"/srv/api","state":"idle","cpu":3,"memoryMB":120}"#.utf8))
        #expect(older.agent == .claude && older.showsUsage && older.state == .idle)
    }

    @Test func readsAStateThisAppDoesntKnowAndSaysItAsIs() throws {
        let newer = try JSONDecoder.magi.decode(Session.self, from: Data(#"{"id":"a","title":"api","folder":"/srv/api","state":"compacting","cpu":3,"memoryMB":120}"#.utf8))
        #expect(newer.state == .other("compacting"))
    }

    @Test func stopsAnsweringWhenQuietForFortySecondsOrSaysSo() throws {
        let laptop = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/laptop.json"))
        let box = try JSONDecoder.magi.decode(Machine.self, from: fixture("live/box.json"))
        let heard = try #require(laptop.heard)
        #expect(laptop.answers(at: heard.addingTimeInterval(40)))
        #expect(!laptop.answers(at: heard.addingTimeInterval(40.001)))
        #expect(!box.answers(at: try #require(box.heard)))
    }

    @Test func measuresEachModuleWithDataAndColorsItByItsThresholds() {
        func machine(_ readings: [(cpu: Int?, temp: Double?, thermal: Int?)] = [], critical: Double? = nil, disk: Int = 100, pressure: Pressure? = nil) -> Machine {
            let history = readings.enumerated().map { Reading(at: Double($0.offset * 30), cpu: $0.element.cpu, temp: $0.element.temp, thermal: $0.element.thermal, rx: nil, tx: nil) }
            return Machine(answering: true, heard: nil, ssh: nil, agents: nil, cores: 10, load: 1, memory: Space(usedMB: 1, totalMB: 2), disk: Space(usedMB: disk, totalMB: 1000), sessions: [], pressure: pressure, swap: nil, bootedAt: nil, battery: nil, critical: critical, history: history, top: nil, memoryParts: nil, volumes: nil, interfaces: nil, sensors: nil)
        }
        func health(_ machine: Machine, _ module: Module) -> Health? {
            machine.measures([module]).first?.health
        }
        #expect(machine().measures([.cpu, .temperature, .network]).isEmpty)
        #expect(machine().measures([.memory, .disk]).map(\.module) == [.memory, .disk])
        #expect([[74, 95], [75, 95], [90, 91], [95]].map { health(machine($0.map { ($0, nil, nil) }), .cpu) } == [.fine, .warning, .critical, .critical])
        #expect([79.9, 80, 90].map { health(machine([(nil, $0, nil)]), .temperature) } == [.fine, .warning, .critical])
        #expect([74.9, 75, 85].map { health(machine([(nil, $0, nil)], critical: 95), .temperature) } == [.fine, .warning, .critical])
        #expect([0, 1, 2, 4].map { health(machine([(nil, nil, $0)]), .temperature) } == [.fine, .warning, .critical, .critical])
        #expect(machine([(nil, nil, 4)]).measures([.temperature]).first?.value == "Critical")
        #expect([899, 900, 950].map { health(machine(disk: $0), .disk) } == [.fine, .warning, .critical])
        #expect([Pressure.normal, .warning, .critical].map { health(machine(pressure: $0), .memory) } == [.fine, .warning, .critical])
        let strained = machine([(nil, 85, nil)], disk: 960, pressure: .critical)
        #expect(strained.alert([.temperature, .disk, .memory])?.alert == "Disk full")
        #expect(strained.alert([.memory, .disk])?.alert == "Out of memory")
    }

    @Test func plotsOneReadingAsAFlatLineOverAtLeastAMinuteAndAtMostTheLastHour() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let one = Plot([Point(at: now, value: 5)], now: now)
        #expect(one.start == now - 60 && one.end == now && one.points.map(\.at) == [now - 60, now] && one.points.map(\.value) == [5, 5])
        let short = Plot([Point(at: now - 20, value: 1), Point(at: now - 10, value: 2)], now: now)
        #expect(short.start == now - 60 && short.end == now && short.points.map(\.value) == [1, 2])
        let stale = Plot([Point(at: now - 4000, value: 1), Point(at: now - 3600, value: 2), Point(at: now - 900, value: 3)], now: now)
        #expect(stale.start == now - 3600 && stale.end == now && stale.points.map(\.value) == [2, 3])
    }

    @Test func tracesStayWithinTheReadingsAndCloseAtTheFloor() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let points = [3.0, 9, 9, 2, 7].enumerated().map { Point(at: now - Double(4 - $0.offset) * 30, value: $0.element) }
        let rect = CGRect(x: 0, y: 0, width: 120, height: 10)
        func bounds(_ part: Trace.Part) -> CGRect {
            Trace(points: points, start: now - 120, end: now, domain: 0...10, part: part).path(in: rect).boundingRect
        }
        let line = bounds(.line)
        #expect(abs(line.minY - 1) < 0.001 && abs(line.maxY - 8) < 0.001 && line.minX == 0 && line.maxX == 120)
        #expect(abs(bounds(.area(floor: 0)).maxY - 10) < 0.001)
        #expect(Trace(points: [], start: now - 120, end: now, domain: 0...10, part: .line).path(in: rect).isEmpty)
    }

    @Test func drawsReadingsThatArriveInTheSameSecond() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let plot = Plot([Point(at: now - 60, value: 3), Point(at: now - 30, value: 5), Point(at: now, value: 8), Point(at: now, value: 2)], now: now)
        var finite = true
        Trace(points: plot.points, start: plot.start, end: plot.end, domain: 0...10, part: .line).path(in: CGRect(x: 0, y: 0, width: 120, height: 10)).forEach { element in
            let points: [CGPoint] = switch element {
            case let .move(to: p), let .line(to: p): [p]
            case let .quadCurve(to: p, control: c): [p, c]
            case let .curve(to: p, control1: c1, control2: c2): [p, c1, c2]
            case .closeSubpath: []
            }
            finite = finite && points.allSatisfy { $0.x.isFinite && $0.y.isFinite }
        }
        #expect(finite)
    }

    @Test func putsWaitingFirstLongestWaitingFirstThenBusyThenIdleAndKeepsAFrozenOrder() {
        func row(_ machine: String, _ id: String, _ state: String, _ since: TimeInterval) -> Row {
            Row(machine: machine, remote: nil, session: session(id, state: state, since: since))
        }
        let rows = [row("a", "idle", "idle", 1), row("a", "busy-a", "busy", 2), row("a", "late", "waiting", 9), row("b", "early", "waiting", 3), row("b", "busy-b", "busy", 1)]
        let urgent = Row.urgent(rows)
        #expect(urgent.map(\.id) == ["early", "late", "busy-a", "busy-b", "idle"])
        let frozen = ["idle", "early", "gone"]
        #expect(urgent.ordered(keeping: frozen).map(\.id) == ["idle", "early", "late", "busy-a", "busy-b"])
    }
}

func session(_ id: String = "a", folder: String = "/", state: String = "idle", harness: String = "claude", product: String = "Claude Code", since: TimeInterval = 0, hostSession: String? = nil, refusal: String? = nil, rex: RexBlock? = nil, app: String? = nil, tty: String? = nil, remoteControl: URL? = nil) -> Session {
    Session(harness: harness, product: product, id: id, title: id, folder: folder, state: .init(state), waitingOn: nil, since: Date(timeIntervalSince1970: since), measured: true, cpu: 0, memoryMB: 0, cpuHistory: nil, remoteControl: remoteControl, hostSession: hostSession, refusal: refusal, rex: rex, app: app, tty: tty)
}
