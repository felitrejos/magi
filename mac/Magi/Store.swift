import Foundation
import Observation

@MainActor
@Observable
final class Store {
    private(set) var machines: [String: Machine] = [:]
    private(set) var rows: [Row] = []
    private(set) var answering: Set<String> = []
    private var transfers: [String: Transfer] = [:]

    @ObservationIgnored private let live: URL
    @ObservationIgnored private let requests: URL
    @ObservationIgnored private let moves: URL
    @ObservationIgnored private let watch: any DispatchSourceFileSystemObject
    @ObservationIgnored private let reports: any DispatchSourceFileSystemObject
    @ObservationIgnored private let deadline = DispatchSource.makeTimerSource(queue: .main)
    @ObservationIgnored private var modified: [String: Date] = [:]
    @ObservationIgnored private var reported: Date?
    @ObservationIgnored private let patience: Duration

    init(home: URL, patience: Duration = .seconds(130)) {
        self.patience = patience
        live = home.appending(path: "live")
        requests = home.appending(path: "requests")
        moves = home.appending(path: "moves.json")
        try? FileManager.default.createDirectory(at: live, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        watch = DispatchSource.makeFileSystemObjectSource(fileDescriptor: open(live.path, O_EVTONLY), eventMask: [.write, .extend], queue: .main)
        reports = DispatchSource.makeFileSystemObjectSource(fileDescriptor: open(home.path, O_EVTONLY), eventMask: .write, queue: .main)
        watch.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.read() } }
        watch.activate()
        reports.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.follow() } }
        reports.activate()
        deadline.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.evaluate() } }
        deadline.activate()
        read()
        follow()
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
        machines.keys.sorted().filter { $0 != row.machine }.map { Target(name: $0, refusal: row.refusal(to: $0, here: here, answering: answering)) }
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

    func cancel(_ session: String) {
        guard let transfer = transfers[session] else { return }
        withdraw(transfer.request)
        if transfer.heard, transfer.request.kind == .move, [.checking, .waiting, .queued].contains(transfer.stage) {
            transfers[session]?.cancelling = true
        } else {
            transfers[session] = nil
            arrange()
        }
    }

    private func send(_ request: Request, moving row: Row) {
        var transfer = Transfer(row: row, request: request)
        do {
            try write(request)
            Task { [weak self, patience] in
                try? await Task.sleep(for: patience)
                self?.expire(request)
            }
        } catch {
            transfer.stage = .failed(error.localizedDescription)
        }
        transfers[row.id] = transfer
        arrange()
    }

    private func expire(_ request: Request) {
        guard let transfer = transfers[request.session], transfer.request.id == request.id, !transfer.heard else { return }
        withdraw(request)
        if transfer.cancelling {
            transfers[request.session] = nil
        } else {
            transfers[request.session]?.stage = .failed("magi's watcher didn't answer, so nothing moved")
        }
        arrange()
    }

    private func withdraw(_ request: Request) {
        unlink(requests.appending(path: "\(request.id).json").path)
        unlink(requests.appending(path: "taken/\(request.id).json").path)
    }

    private func write(_ request: Request) throws {
        try FileManager.default.createDirectory(at: requests, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        let temp = requests.appending(path: "\(request.id).tmp")
        try JSONEncoder.magi.encode(request).write(to: temp, options: .withoutOverwriting)
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: temp.path)
        try FileManager.default.moveItem(at: temp, to: requests.appending(path: "\(request.id).json"))
    }

    private func read() {
        guard let files = try? FileManager.default.contentsOfDirectory(at: live, includingPropertiesForKeys: [.contentModificationDateKey]) else { return }
        let dated = files.filter { $0.pathExtension == "json" }.reduce(into: [String: (URL, Date)]()) { dated, file in
            dated[file.deletingPathExtension().lastPathComponent] = (file, (try? file.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast)
        }
        guard dated.mapValues(\.1) != modified else { return }
        machines = dated.reduce(into: [:]) { machines, entry in
            let (name, (file, date)) = entry
            machines[name] = modified[name] == date ? self.machines[name] : try? JSONDecoder.magi.decode(Machine.self, from: Data(contentsOf: file))
        }
        modified = dated.mapValues(\.1)
        for (session, transfer) in transfers where transfer.stage == .moved && machines[transfer.to]?.sessions.contains(where: { $0.id == session }) == true {
            transfers[session] = nil
        }
        arrange()
        evaluate()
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
                if entry.stage == .cancelled {
                    transfers[session] = nil
                } else if entry.stage != transfer.stage {
                    transfers[session]?.stage = entry.stage
                }
            } else if transfer.stage == .moved {
                transfers[session] = nil
            }
        }
        arrange()
    }

    private func arrange() {
        let listed = machines.sorted { $0.key < $1.key }.flatMap { name, machine in machine.sessions.map { Row(machine: name, remote: machine.remote, session: $0) } }
        let chosen = Dictionary(grouping: listed, by: \.id).map { id, copies in
            transfers[id].flatMap { transfer in copies.first { $0.machine == transfer.to } } ?? copies[0]
        }
        let pinned = transfers.values.map(\.row).filter { row in !listed.contains { $0.id == row.id } }
        rows = Row.urgent(chosen + pinned)
    }

    private func evaluate() {
        let now = Date()
        let heard = machines.filter { $0.value.answers(at: now) }
        answering = Set(heard.keys)
        let next: DispatchWallTime? = heard.values.compactMap(\.heard).min().map { .now() + $0.addingTimeInterval(Machine.quietAfter).timeIntervalSince(now) }
        deadline.schedule(wallDeadline: next ?? .distantFuture)
    }
}
