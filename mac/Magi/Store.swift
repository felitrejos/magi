import Foundation
import Observation
import os

@MainActor
@Observable
final class Store {
    static let silence = "magi didn't answer, so nothing moved"
    private static let log = Logger(subsystem: "io.github.felitrejos.magi", category: "store")

    private(set) var machines: [String: Machine] = [:]
    private(set) var rows: [Row] = []
    private(set) var answering: Set<String> = []
    private(set) var hosts: [RexHost] = []
    private var transfers: [String: Transfer] = [:]

    @ObservationIgnored private let home: URL
    @ObservationIgnored private let live: URL
    @ObservationIgnored private let requests: URL
    @ObservationIgnored private let moves: URL
    @ObservationIgnored private let hostsFile: URL
    @ObservationIgnored private var watches: [URL: any DispatchSourceFileSystemObject] = [:]
    @ObservationIgnored private var unreadable: Set<String> = []
    @ObservationIgnored private let deadline = DispatchSource.makeTimerSource(queue: .main)
    @ObservationIgnored private var modified: [String: Date] = [:]
    @ObservationIgnored private var reported: Date?
    @ObservationIgnored private var dismissed: Set<String> = []
    @ObservationIgnored private let patience: Duration

    var showsAgents: Bool {
        machines.values.runSeveralAgents
    }

    init(home: URL, patience: Duration = .seconds(130)) {
        self.patience = patience
        self.home = home
        live = home.appending(path: "live")
        requests = home.appending(path: "requests")
        moves = home.appending(path: "moves.json")
        hostsFile = home.appending(path: "machines.json")
        try? FileManager.default.createDirectory(at: live, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        deadline.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.evaluate() } }
        deadline.activate()
        watch(live) { [weak self] in self?.read() }
        watch(home) { [weak self] in
            self?.follow()
            self?.listHosts()
        }
    }

    private func watch(_ folder: URL, then changed: @escaping @MainActor () -> Void) {
        let descriptor = open(folder.path, O_EVTONLY)
        guard descriptor >= 0 else {
            Task { [weak self] in
                try? await Task.sleep(for: .seconds(1))
                self?.watch(folder, then: changed)
            }
            return
        }
        let source = DispatchSource.makeFileSystemObjectSource(fileDescriptor: descriptor, eventMask: [.write, .extend, .delete, .rename], queue: .main)
        source.setEventHandler { [weak self, weak source] in MainActor.assumeIsolated {
            guard let self, let source else { return }
            if source.data.isDisjoint(with: [.delete, .rename]) {
                changed()
            } else {
                source.cancel()
                self.watch(folder, then: changed)
            }
        } }
        source.setCancelHandler { close(descriptor) }
        source.activate()
        watches[folder] = source
        changed()
    }

    var here: String? {
        machines.first { $0.value.remote == nil }?.key
    }

    var moving: Bool {
        transfers.values.contains { $0.stage.inFlight }
    }

    var announcements: [String: String] {
        transfers.compactMapValues(\.announcement)
    }

    func targets(_ row: Row) -> [Target] {
        machines.keys.sorted().filter { $0 != row.machine }.map { Target(name: $0, refusal: refusal(row, to: $0)) }
    }

    func refusal(_ row: Row, to machine: String) -> Refusal? {
        row.refusal(to: machine, here: here, answering: answering, agents: machines.compactMapValues(\.agents))
    }

    func movable(_ row: Row) -> Bool {
        transfer(row.id) == nil && machines.count > 1
    }

    func transfer(_ session: String) -> Transfer? {
        transfers[session].flatMap { $0.stage == .moved ? nil : $0 }
    }

    func move(_ row: Row, to machine: String) {
        send(Request(kind: .preview, session: row.session.id, from: row.machine, to: machine, digest: nil), moving: row)
    }

    func confirm(_ session: String) {
        guard let transfer = transfers[session], case let .confirm(_, digest, _) = transfer.stage else { return }
        send(Request(kind: .move, session: session, from: transfer.row.machine, to: transfer.to, digest: digest), moving: transfer.row)
    }

    func press(_ button: CardButton, on session: String) {
        if button == .move {
            confirm(session)
        } else {
            cancel(session)
        }
    }

    func cancel(_ session: String) {
        guard let transfer = transfers[session] else { return }
        withdraw(transfer.request)
        dismissed.insert(transfer.request.id)
        if transfer.heard, transfer.request.kind == .move, transfer.stage.beforeStop {
            transfers[session]?.cancelling = true
            expire(transfer.request, when: \.withdrawing)
        } else {
            transfers[session] = nil
            arrange()
        }
    }

    private func send(_ request: Request, moving row: Row) {
        var transfer = Transfer(row: row, request: request)
        do {
            try write(request)
            expire(request) { !$0.heard }
        } catch {
            transfer.stage = .failed(error.localizedDescription)
        }
        transfers[row.id] = transfer
        arrange()
    }

    private func expire(_ request: Request, when stuck: @escaping (Transfer) -> Bool) {
        Task { [weak self, patience] in
            try? await Task.sleep(for: patience)
            guard let self, let transfer = transfers[request.session], transfer.request.id == request.id, stuck(transfer) else { return }
            fail(request.session)
        }
    }

    private func fail(_ session: String) {
        guard let transfer = transfers[session] else { return }
        withdraw(transfer.request)
        transfers[session]?.stage = .failed(Store.silence)
        transfers[session]?.cancelling = false
        arrange()
    }

    private func withdraw(_ request: Request) {
        unlink(requests.appending(path: "\(request.id).json").path)
        unlink(requests.appending(path: "taken/\(request.id).json").path)
    }

    private func write(_ request: Request) throws {
        try FileManager.default.createDirectory(at: requests, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let temp = requests.appending(path: "\(request.id).tmp")
        let file = open(temp.path, O_CREAT | O_EXCL | O_WRONLY, 0o600)
        guard file >= 0 else { throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno)) }
        do {
            let handle = FileHandle(fileDescriptor: file, closeOnDealloc: true)
            try handle.write(contentsOf: JSONEncoder.magi.encode(request))
            try handle.close()
            try FileManager.default.moveItem(at: temp, to: requests.appending(path: "\(request.id).json"))
        } catch {
            unlink(temp.path)
            throw error
        }
    }

    private func read() {
        guard let files = try? FileManager.default.contentsOfDirectory(at: live, includingPropertiesForKeys: [.contentModificationDateKey]) else { return }
        let dated = files.filter { $0.pathExtension == "json" }.reduce(into: [String: (URL, Date)]()) { dated, file in
            dated[file.deletingPathExtension().lastPathComponent] = (file, (try? file.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast)
        }
        guard dated.mapValues(\.1) != modified else { return }
        machines = dated.reduce(into: [:]) { machines, entry in
            let (name, (file, date)) = entry
            machines[name] = modified[name] == date ? self.machines[name] : decode(file, of: name) ?? self.machines[name]
        }
        modified = dated.mapValues(\.1)
        for (session, transfer) in transfers where transfer.stage == .moved && lists(transfer.to, session) && !lists(transfer.row.machine, session) {
            transfers[session] = nil
        }
        arrange()
        evaluate()
    }

    private func decode(_ file: URL, of machine: String) -> Machine? {
        do {
            let read = try JSONDecoder.magi.decode(Machine.self, from: Data(contentsOf: file))
            unreadable.remove(machine)
            return read
        } catch {
            if unreadable.insert(machine).inserted {
                Store.log.error("The live file of \(machine, privacy: .public) can't be read, so the panel keeps what it last read: \(error, privacy: .private)")
            }
            return nil
        }
    }

    private func lists(_ machine: String, _ session: String) -> Bool {
        machines[machine]?.sessions.contains { $0.id == session } == true
    }

    private func follow() {
        let date = (try? FileManager.default.attributesOfItem(atPath: moves.path))?[.modificationDate] as? Date
        guard date != reported else { return }
        let entries: [MoveEntry]
        if let data = try? Data(contentsOf: moves) {
            guard let read = try? JSONDecoder.magi.decode(Moves.self, from: data) else { return }
            entries = read.moves
        } else {
            entries = []
        }
        reported = date
        for (session, transfer) in transfers {
            if let entry = entries.first(where: { $0.request == transfer.request.id }) {
                if !transfer.heard {
                    transfers[session]?.heard = true
                }
                if entry.stage == .cancelled || transfer.cancelling && entry.stage.isConfirm {
                    transfers[session] = nil
                } else if entry.stage != transfer.stage {
                    transfers[session]?.stage = entry.stage
                }
            } else if transfer.stage == .moved {
                transfers[session] = nil
            }
        }
        for entry in entries where !entry.finished && transfers[entry.session] == nil && !dismissed.contains(entry.request) {
            guard let session = rows.first(where: { $0.id == entry.session })?.session else { continue }
            transfers[entry.session] = Transfer(row: Row(machine: entry.from, remote: machines[entry.from]?.remote, session: session), request: Request(id: entry.request, kind: .move, session: entry.session, from: entry.from, to: entry.to, digest: nil), stage: entry.stage, heard: true)
        }
        arrange()
    }

    private func listHosts() {
        hosts = (try? JSONDecoder.magi.decode(RexHosts.self, from: Data(contentsOf: hostsFile)))?.machines ?? []
    }

    private func arrange() {
        let listed = machines.sorted { $0.key < $1.key }.flatMap { name, machine in machine.sessions.map { Row(machine: name, remote: machine.remote, session: $0) } }
        let chosen = Dictionary(grouping: listed, by: \.id).map { id, copies in
            transfers[id].flatMap { transfer in copies.first { $0.machine == transfer.to } } ?? copies.dropFirst().reduce(copies[0]) { newest, copy in
                (copy.session.since ?? .distantPast) > (newest.session.since ?? .distantPast) ? copy : newest
            }
        }
        let pinned = transfers.values.map(\.row).filter { row in !listed.contains { $0.id == row.id } }
        rows = Row.urgent(chosen + pinned)
    }

    private func evaluate() {
        let now = Date()
        let heard = machines.filter { $0.value.answers(at: now) }
        answering = Set(heard.keys)
        if let here, !answering.contains(here) {
            for (session, transfer) in transfers where transfer.heard && transfer.stage.beforeStop {
                fail(session)
            }
        }
        let next: DispatchWallTime? = heard.values.compactMap(\.heard).min().map { .now() + $0.addingTimeInterval(Machine.quietAfter).timeIntervalSince(now) }
        deadline.schedule(wallDeadline: next ?? .distantFuture)
    }
}
