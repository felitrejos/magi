import Foundation

struct Moves: Decodable {
    let moves: [MoveEntry]
}

struct MoveEntry: Decodable {
    let request: String
    let session: String
    let from: String
    let to: String
    let stage: Stage
    let finished: Bool

    private enum Key: String, CodingKey {
        case request, session, from, to, state, step, list, digest, error, finished
    }

    init(from decoder: any Decoder) throws {
        let entry = try decoder.container(keyedBy: Key.self)
        request = try entry.decode(String.self, forKey: .request)
        session = try entry.decode(String.self, forKey: .session)
        from = try entry.decode(String.self, forKey: .from)
        to = try entry.decode(String.self, forKey: .to)
        finished = entry.contains(.finished)
        stage = switch try entry.decode(String.self, forKey: .state) {
        case "checking": .checking
        case "confirm": try .confirm(entry.decode(Copy.self, forKey: .list), digest: entry.decode(String.self, forKey: .digest), changed: entry.contains(.error))
        case "waiting": .waiting
        case "queued": .queued
        case "moving": try .moving(entry.decodeIfPresent(String.self, forKey: .step))
        case "moved": .moved
        case "cancelled": .cancelled
        case "failed": try .failed(entry.decode(String.self, forKey: .error))
        case "interrupted": try .interrupted(entry.decode(String.self, forKey: .error))
        case let state: throw DecodingError.dataCorruptedError(forKey: .state, in: entry, debugDescription: "magi's watcher reports no move state \(state)")
        }
    }
}

struct Copy: Decodable, Equatable {
    let git: Bool
    let branch: String?
    let changed: Int?
    let files: Int?
    let untracked: [String]?
    let leftOut: [String]?
    let size: Int64
    let secrets: [String]?
    let lfs: Int?

    var lines: [String] {
        var lines: [String] = []
        if git {
            let changed = changed ?? 0
            lines.append("\(branch.map { "Branch \($0)" } ?? "The current commit (no branch)"), its commits and \(changed) changed file\(changed == 1 ? "" : "s")")
            untracked.map { lines.append("Files Git doesn't track yet: \(names($0))") }
            if size > 0 {
                lines.append("Changed and new files, up to \(size.formatted(.byteCount(style: .file)))")
            }
            leftOut.map { lines.append("Left out by magi's exclude setting: \(names($0))") }
        } else {
            let files = files ?? 0
            lines.append("The folder, \(files) file\(files == 1 ? "" : "s") (\(size.formatted(.byteCount(style: .file))))")
        }
        secrets.map { lines.append("Secret files that go across: \(names($0))") }
        lfs.map { lines.append("\($0) file\($0 == 1 ? "" : "s") through Git LFS") }
        return lines + ["The conversation and its project memory"]
    }

    private func names(_ items: [String]) -> String {
        (items.count > 5 ? items.prefix(5) + ["\(items.count - 5) more"] : items).formatted(.list(type: .and))
    }
}

enum Stage: Equatable {
    case checking
    case confirm(Copy, digest: String, changed: Bool)
    case waiting
    case queued
    case moving(String?)
    case moved
    case cancelled
    case failed(String)
    case interrupted(String)

    var inFlight: Bool {
        switch self {
        case .checking, .confirm, .waiting, .queued, .moving: true
        case .moved, .cancelled, .failed, .interrupted: false
        }
    }

    var beforeStop: Bool {
        [.checking, .waiting, .queued].contains(self)
    }

    var isConfirm: Bool {
        if case .confirm = self { return true }
        return false
    }

    static func words(for step: String) -> String? {
        switch step {
        case "inspect", "confirm", "recheck": "checking"
        case "stop": "stopping the session"
        case "sync": "copying files"
        case "transcript": "copying the conversation"
        case "launch", "panes", "start", "ports": "starting it there"
        default: nil
        }
    }
}

struct Transfer {
    let row: Row
    let request: Request
    var stage = Stage.checking
    var heard = false
    var cancelling = false

    var withdrawing: Bool {
        cancelling && stage.beforeStop
    }

    var to: String {
        request.to
    }

    var buttons: [CardButton] {
        switch stage {
        case _ where withdrawing: []
        case _ where stage.beforeStop: [.cancel]
        case .confirm: [.cancel, .move]
        case .failed, .interrupted: [.ok]
        default: []
        }
    }

    var announcement: String? {
        switch stage {
        case .confirm(_, _, false): "Check what goes to \(to) before \(row.session.title) moves"
        case .confirm(_, _, true): "The list for \(to) changed. Check it again before \(row.session.title) moves"
        case .moved: "\(row.session.title) moved to \(to)"
        case .failed: "\(row.session.title) didn't move to \(to)"
        case .interrupted: "Moving \(row.session.title) to \(to) was interrupted. magi will finish it or put it back"
        default: nil
        }
    }
}

enum CardButton: String {
    case cancel, ok, move

    var title: String {
        switch self {
        case .cancel: "Cancel"
        case .ok: "OK"
        case .move: "Move"
        }
    }

    func id(on session: String) -> String {
        "\(session) \(rawValue)"
    }

    static func focused(_ highlight: String?, on session: String) -> Bool {
        highlight.map { $0 == session || $0.hasPrefix("\(session) ") } ?? false
    }
}

struct Request: Encodable {
    enum Kind: String, Encodable {
        case preview, move
    }

    let v = 1
    var id = UUID().uuidString.lowercased()
    let kind: Kind
    let session: String
    let from: String
    let to: String
    let pid = getpid()
    let created = Date.now
    let digest: String?
}

struct Target: Identifiable {
    let name: String
    let refusal: Refusal?

    var id: String {
        name
    }
}

enum Refusal: Equatable {
    case alreadyHere, claudeApp, notCLI, waiting, notThisMac
    case olderMagi(String)
    case notAnswering(String)

    var reason: String {
        switch self {
        case .alreadyHere: "Already here"
        case .claudeApp: "Runs in the Claude app"
        case let .olderMagi(machine): "\(machine) runs an older magi; update it first"
        case .notCLI: "Only sessions started with the claude command move for now"
        case .waiting: "Waiting on your answer"
        case .notThisMac: "Move it to this Mac first"
        case let .notAnswering(machine): "\(machine) isn't answering"
        }
    }

    var caption: String {
        switch self {
        case .alreadyHere: "already here"
        case .claudeApp: "in the Claude app"
        case .olderMagi: "update magi there"
        case .notCLI: "can't move yet"
        case .waiting: "waiting on you"
        case .notThisMac: "this Mac first"
        case .notAnswering: "not answering"
        }
    }
}

extension Row {
    func refusal(to target: String, here: String?, answering: Set<String>) -> Refusal? {
        if target == machine { return .alreadyHere }
        if session.hostSession != nil || session.entrypoint == "claude-desktop" { return .claudeApp }
        guard let entrypoint = session.entrypoint else { return .olderMagi(machine) }
        if entrypoint != "cli" { return .notCLI }
        if session.state == "waiting" { return .waiting }
        if here != machine, here != target { return .notThisMac }
        if let silent = [machine, target].first(where: { !answering.contains($0) }) { return .notAnswering(silent) }
        return nil
    }
}
