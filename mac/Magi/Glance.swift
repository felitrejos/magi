import Foundation
import UserNotifications

struct Glance: Equatable {
    let waiting: [String: Waiting]
    let answering: Set<String>
    let hasMachines: Bool
    let moves: [String: String]

    var symbol: String {
        waiting.isEmpty ? answering.isEmpty ? "boomerang.slash" : "boomerang" : "boomerang.badge"
    }

    var label: String {
        if !waiting.isEmpty { return "magi, \(waiting.count) waiting on you" }
        if !hasMachines { return "magi, not set up" }
        return answering.isEmpty ? "magi, no machine is answering" : "magi"
    }

    func started(after shown: Glance?) -> [String: Waiting] {
        guard let shown else { return [:] }
        return waiting.filter { shown.waiting[$0.key] == nil }
    }

    func asking(after shown: Glance?) -> [String] {
        waiting.filter { id, now in now.on != nil && shown?.waiting[id].map { $0.on != now.on } ?? false }.map(\.key)
    }

    func stopped(after shown: Glance?) -> [String] {
        shown?.waiting.keys.filter { waiting[$0] == nil } ?? []
    }

    func moveAnnouncements(after shown: Glance?) -> [String] {
        guard let shown else { return [] }
        return moves.filter { shown.moves[$0.key] != $0.value }.values.sorted()
    }

    func stale(_ delivered: [String]) -> [String] {
        delivered.filter { waiting[$0] == nil }
    }
}

extension Glance {
    @MainActor init(store: Store) {
        let several = store.showsAgents
        self.init(waiting: Dictionary(uniqueKeysWithValues: store.rows.filter(\.waiting).map { ($0.id, Waiting(row: $0, among: several)) }), answering: store.answering, hasMachines: !store.machines.isEmpty, moves: store.announcements)
    }
}

struct Waiting: Equatable {
    let title: String
    let machine: String
    let folder: String
    let agent: String?
    let on: String?
    let host: Host?

    var announcement: String {
        "\(title) on \(machine) is waiting on you"
    }

    var subtitle: String {
        [machine, folder, agent].compactMap(\.self).joined(separator: " \u{00B7} ")
    }

    var body: String {
        on ?? "Waiting on you."
    }

    @MainActor func content() throws -> UNNotificationContent {
        let content = UNMutableNotificationContent()
        content.title = title
        content.subtitle = subtitle
        content.body = body
        if let host {
            content.attachments = [try UNNotificationAttachment(identifier: host.name, url: host.iconFile())]
        }
        return content
    }
}

extension Waiting {
    @MainActor init(row: Row, among several: Bool) {
        let route = row.route
        let inItsApp = row.session.agent.map { route?.host == .app($0.app) } ?? false
        self.init(title: row.session.title, machine: row.machine, folder: row.session.folderName, agent: several && !inItsApp ? row.session.product : nil, on: row.session.waitingOn, host: route?.host)
    }
}
