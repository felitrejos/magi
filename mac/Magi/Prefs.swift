import AppKit
import SwiftUI
import UserNotifications

enum Chime {
    static let name = "Glass"
    static let volume = 0.5
    static let names = ((try? FileManager.default.contentsOfDirectory(atPath: "/System/Library/Sounds")) ?? []).map { ($0 as NSString).deletingPathExtension }.sorted()

    @MainActor static func play() {
        let sound = UserDefaults.standard.string(forKey: "sound").flatMap { NSSound(named: $0) }
        sound?.volume = Float(UserDefaults.standard.double(forKey: "volume"))
        sound?.play()
    }
}

enum Defaults {
    static let modules = "monitorModules"
    static let welcomed = "threwBoomerang"

    static func register() {
        UserDefaults.standard.register(defaults: ["notifies": true, "sound": Chime.name, "volume": Chime.volume, modules: Modules.defaults.rawValue])
    }
}

@MainActor
@Observable
final class Permission {
    private(set) var status = UNAuthorizationStatus.notDetermined

    @discardableResult
    func request() async -> Bool {
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert])) == true
        await refresh()
        return granted
    }

    func refresh() async {
        status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
    }
}
