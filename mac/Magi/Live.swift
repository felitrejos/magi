import Foundation

struct Machine: Decodable {
    static let quietAfter: TimeInterval = 40

    let answering: Bool
    let heard: Date?
    let ssh: String?
    let agents: [String]?
    let cores: Int
    let load: Double
    let memory: Space
    let disk: Space
    let sessions: [Session]
    let pressure: Pressure?
    let swap: Space?
    let bootedAt: Date?
    let battery: Battery?
    let critical: Double?
    let history: [Reading]?
    let top: Top?
    let memoryParts: [MemoryPart]?
    let volumes: [Volume]?
    let interfaces: [Interface]?
    let sensors: [Sensor]?

    var remote: String? {
        ssh?.isEmpty == false ? ssh : nil
    }

    func answers(at now: Date) -> Bool {
        guard answering, let heard else { return false }
        return now.timeIntervalSince(heard) <= Machine.quietAfter
    }
}

struct RexHosts: Decodable {
    let machines: [RexHost]
}

struct RexHost: Decodable, Equatable {
    let label: String
    let reachable: Bool
    let setUp: Bool
    let rex: String?
}

struct Space: Decodable {
    let usedMB: Int
    let totalMB: Int

    var fraction: Double {
        Double(usedMB) / Double(totalMB)
    }
}

enum Pressure: String, Decodable {
    case normal, warning, critical
}

struct Battery: Decodable {
    let percent: Int
    let onBattery: Bool
}

struct Session: Decodable {
    let harness: String?
    let product: String?
    let id: String
    let title: String
    let folder: String
    let state: Status
    let waitingOn: String?
    let since: Date?
    let measured: Bool?
    let cpu: Int
    let memoryMB: Int
    let cpuHistory: [CPUReading]?
    let remoteControl: URL?
    let hostSession: String?
    let refusal: String?
    let rex: RexBlock?
    let app: String?
    let tty: String?

    var folderName: String {
        URL(filePath: folder).lastPathComponent
    }

    var agent: Agent? {
        Agent(rawValue: harness ?? "claude")
    }

    var agentName: String? {
        product ?? agent?.name
    }

    var showsUsage: Bool {
        measured != false
    }
}

extension Session {
    enum Status: Equatable, Decodable {
        case busy, waiting, idle
        case other(String)

        init(_ state: String) {
            self = switch state {
            case "busy": .busy
            case "waiting": .waiting
            case "idle": .idle
            default: .other(state)
            }
        }

        init(from decoder: any Decoder) throws {
            try self.init(decoder.singleValueContainer().decode(String.self))
        }
    }
}

struct RexBlock: Decodable, Equatable {
    let block: String
}

struct Reading: Decodable {
    let at: TimeInterval
    let cpu: Int?
    let temp: Double?
    let thermal: Int?
    let rx: Int?
    let tx: Int?
}

struct CPUReading: Decodable {
    let at: TimeInterval
    let cpu: Int
}

struct Top: Decodable {
    let cpu: [Busy]?
    let memory: [Resident]?
}

struct Busy: Decodable {
    let pid: Int
    let name: String
    let cpu: Int
    let session: String?
}

struct Resident: Decodable {
    let pid: Int
    let name: String
    let memoryMB: Int
    let session: String?
}

struct MemoryPart: Decodable {
    let kind: String
    let mb: Int
}

struct Volume: Decodable {
    let name: String
    let mount: String
    let usedMB: Int
    let totalMB: Int
}

struct Interface: Decodable {
    let name: String
    let rx: Int
    let tx: Int
}

struct Sensor: Decodable {
    let name: String
    let temp: Double
    let critical: Double?
}

struct Row: Identifiable {
    let machine: String
    let remote: String?
    let session: Session

    var id: String {
        session.id
    }

    private var rank: Int {
        switch session.state {
        case .waiting: 0
        case .busy: 1
        case .idle, .other: 2
        }
    }

    static func urgent(_ rows: [Row]) -> [Row] {
        rows.sorted {
            guard $0.rank == $1.rank else { return $0.rank < $1.rank }
            guard $0.rank == 0 else { return ($0.session.title, $0.id) < ($1.session.title, $1.id) }
            return ($0.session.since ?? .distantFuture, $0.id) < ($1.session.since ?? .distantFuture, $1.id)
        }
    }
}

extension Array where Element: Identifiable {
    var unique: [Element] {
        var seen = Set<Element.ID>()
        return filter { seen.insert($0.id).inserted }
    }

    func ordered(keeping order: [Element.ID]?) -> [Element] {
        guard let order else { return self }
        let byID = Dictionary(uniqueKeysWithValues: map { ($0.id, $0) })
        let kept = Set(order)
        return order.compactMap { byID[$0] } + filter { !kept.contains($0.id) }
    }
}

extension JSONDecoder {
    static let magi = {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .iso8601
        return decoder
    }()
}

extension JSONEncoder {
    static let magi = {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        return encoder
    }()
}

enum Agent: String {
    case claude, codex

    var name: String {
        switch self {
        case .claude: "Claude Code"
        case .codex: "Codex"
        }
    }

    var app: String {
        switch self {
        case .claude: BundleID.claude
        case .codex: BundleID.chatGPT
        }
    }

    func continuing(_ session: String) -> URL? {
        var components = URLComponents()
        switch self {
        case .claude:
            components.scheme = "claude"
            components.host = "code"
            components.path = "/continue"
            components.queryItems = [URLQueryItem(name: "session", value: session)]
        case .codex:
            components.scheme = "codex"
            components.host = "threads"
            components.path = "/" + session
        }
        return components.url
    }
}

extension Collection<Machine> {
    var runSeveralAgents: Bool {
        Set(flatMap { ($0.agents ?? []) + $0.sessions.map { $0.harness ?? "claude" } }).count > 1
    }
}
