import Foundation

struct Moves: Decodable {
    let moves: [MoveEntry]
}

struct MoveEntry: Decodable {
    let request: String
    let stage: Stage

    private enum Key: String, CodingKey {
        case request, state, step, list, digest, error
    }

    init(from decoder: any Decoder) throws {
        let entry = try decoder.container(keyedBy: Key.self)
        request = try entry.decode(String.self, forKey: .request)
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
            lines.append("\(branch.map { "Branch \($0)" } ?? "The detached HEAD"), its commits and \(changed) changed file\(changed == 1 ? "" : "s")")
            untracked.map { lines.append("Files git doesn't track yet: \(names($0))") }
            if size > 0 {
                lines.append("Changed and new files, up to \(size.formatted(.byteCount(style: .file)))")
            }
            leftOut.map { lines.append("Left out by exclude in magi's config: \(names($0))") }
        } else {
            let files = files ?? 0
            lines.append("The folder, \(files) file\(files == 1 ? "" : "s") (\(size.formatted(.byteCount(style: .file))))")
        }
        secrets.map { lines.append("Secret files, by name only: \(names($0))") }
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
}

struct Transfer {
    let row: Row
    let request: Request
    var stage = Stage.checking
    var heard = false
    var cancelling = false

    var withdrawing: Bool {
        cancelling && [.checking, .waiting, .queued].contains(stage)
    }

    var to: String {
        request.to
    }

    var announcement: String? {
        switch stage {
        case .confirm(_, _, false): "Check what goes to \(to) before \(row.session.title) moves"
        case .confirm(_, _, true): "What goes to \(to) changed; check it again before \(row.session.title) moves"
        case .moved: "\(row.session.title) moved to \(to)"
        case .failed: "\(row.session.title) didn't move to \(to)"
        case .interrupted: "Moving \(row.session.title) to \(to) was interrupted; magi settles it"
        default: nil
        }
    }
}

struct Request: Encodable {
    enum Kind: String, Encodable {
        case preview, move
    }

    let v = 1
    let id = UUID().uuidString.lowercased()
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

enum Refusal {
    case alreadyHere, claudeApp, olderMagi, remoteControl, waiting, notThisMac, notAnswering

    var reason: String {
        switch self {
        case .alreadyHere: "Already here"
        case .claudeApp: "Runs in the Claude app"
        case .olderMagi: "Update magi"
        case .remoteControl: "Runs under Remote Control"
        case .waiting: "Waiting on you"
        case .notThisMac: "Move it to this Mac first"
        case .notAnswering: "Not answering"
        }
    }

    var caption: String {
        switch self {
        case .claudeApp: "In the Claude app"
        case .remoteControl: "In Remote Control"
        case .notThisMac: "Move it here first"
        case .alreadyHere, .olderMagi, .waiting, .notAnswering: reason
        }
    }
}

extension Row {
    func refusal(to target: String, here: String?, answering: Set<String>) -> Refusal? {
        if target == machine { return .alreadyHere }
        if session.hostSession != nil { return .claudeApp }
        guard let entrypoint = session.entrypoint else { return .olderMagi }
        if entrypoint != "cli" { return .remoteControl }
        if session.state == "waiting" { return .waiting }
        if here != machine, here != target { return .notThisMac }
        if !answering.isSuperset(of: [machine, target]) { return .notAnswering }
        return nil
    }
}
