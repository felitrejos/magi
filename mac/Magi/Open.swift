import AppKit
import os

enum BundleID {
    static let claude = "com.anthropic.claudefordesktop"
    static let chatGPT = "com.openai.codex"
    static let rex = "com.superlogical.rex"
    static let ghostty = "com.mitchellh.ghostty"
    static let terminal = "com.apple.Terminal"
}

enum Host: Equatable {
    case browser
    case app(String)

    var bundle: String? {
        guard case let .app(bundle) = self else { return nil }
        return bundle
    }

    @MainActor var name: String {
        bundle.map(Apps.name) ?? "Browser"
    }

    var symbol: String {
        self == .browser ? "globe" : "terminal"
    }

    @MainActor func iconFile() throws -> URL {
        let side = 256.0
        let image = Apps.draw(side: Int(side)) {
            if let icon = bundle.flatMap(Apps.icon) {
                icon.draw(in: NSRect(x: 0, y: 0, width: side, height: side))
            } else {
                let glyph = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)!.withSymbolConfiguration(.init(pointSize: side / 2, weight: .medium).applying(.init(paletteColors: [.systemGray])))!
                glyph.draw(in: NSRect(x: (side - glyph.size.width) / 2, y: (side - glyph.size.height) / 2, width: glyph.size.width, height: glyph.size.height))
            }
        }
        let file = FileManager.default.temporaryDirectory.appending(path: "magi-\(UUID().uuidString).png")
        try NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])!.write(to: file)
        return file
    }
}

indirect enum Route: Equatable {
    case link(URL, app: String)
    case remoteControl(URL)
    case rex(label: String?, block: String, otherwise: Route?)
    case app(String, tty: String?)
}

extension Route {
    @MainActor var host: Host {
        switch self {
        case let .link(_, app): .app(app)
        case .remoteControl: Apps.url(BundleID.claude) == nil ? .browser : .app(BundleID.claude)
        case .rex: .app(BundleID.rex)
        case let .app(bundle, _): .app(bundle)
        }
    }
}

extension Row {
    @MainActor var route: Route? {
        route { Apps.url($0) != nil }
    }

    func route(isInstalled: (String) -> Bool) -> Route? {
        if remote == nil, let hostSession = session.hostSession, let agent = session.agent, let url = Script.continuing(hostSession, in: agent) {
            return .link(url, app: agent.app)
        }
        let otherwise = outsideRex(isInstalled: isInstalled)
        if let rex = session.rex, rex.block.hasPrefix("block:"), isInstalled(BundleID.rex) {
            return .rex(label: remote == nil ? nil : machine, block: rex.block, otherwise: otherwise)
        }
        return otherwise
    }

    private func outsideRex(isInstalled: (String) -> Bool) -> Route? {
        if remote == nil, let app = session.app, app != BundleID.claude {
            return .app(app, tty: session.tty)
        }
        if let link = session.remoteControl {
            return .remoteControl(link)
        }
        if remote == nil, session.agent == .codex, isInstalled(BundleID.chatGPT), let url = Script.continuing(session.id, in: .codex) {
            return .link(url, app: BundleID.chatGPT)
        }
        return nil
    }
}

enum Script {
    static func continuing(_ session: String, in agent: Agent) -> URL? {
        var components = URLComponents()
        if agent == .codex {
            components.scheme = "codex"
            components.host = "threads"
            components.path = "/" + session
            return components.url
        }
        components.scheme = "claude"
        components.host = "code"
        components.path = "/continue"
        components.queryItems = [URLQueryItem(name: "session", value: session)]
        return components.url
    }

    static func inClaude(_ url: URL) -> URL? {
        var components = URLComponents(url: url, resolvingAgainstBaseURL: false)
        components?.scheme = "claude"
        return components?.url
    }

    static func focus(tty: String, in app: String) -> [String]? {
        switch app {
        case BundleID.ghostty: tell(app, ["focus (first terminal whose tty is \(scripted(tty)))"])
        case BundleID.terminal: tell(app, [
                "repeat with w in windows",
                "repeat with t in tabs of w",
                "if tty of t is \(scripted(tty)) then",
                "set selected of t to true",
                "set index of w to 1",
                "return",
                "end if",
                "end repeat",
                "end repeat",
            ])
        default: nil
        }
    }

    private static func tell(_ app: String, _ lines: [String]) -> [String] {
        (["tell application id \(scripted(app))"] + lines + ["end tell"]).flatMap { ["-e", $0] }
    }

    static func rexShow(session: String, tries: Int) -> [String] {
        let found = "first session whose id ends with \(scripted("/" + session))"
        return tell(BundleID.rex, [
            "repeat \(tries) times",
            "if exists (\(found)) then",
            "show (\(found))",
            "return",
            "end if",
            "delay 0.25",
            "end repeat",
            "error \(scripted("Rex doesn't list the session " + session))",
        ])
    }

    static func focusInRex(label: String?, block: String) throws -> [String] {
        let args = try JSONSerialization.data(withJSONObject: ["block": block], options: .sortedKeys)
        return ["--autostart=false"] + (label.map { ["-S", $0] } ?? []) + ["do", "-", "--args", String(decoding: args, as: UTF8.self)]
    }

    static let focusInRexLua = try! String(contentsOf: Bundle(for: Resources.self).url(forResource: "focus", withExtension: "lua")!, encoding: .utf8)
}

private final class Resources {}

func scripted(_ text: String) -> String {
    "\"" + text.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
}

@MainActor
enum Opener {
    private static let log = Logger(subsystem: "io.github.felitrejos.magi", category: "open")
    private static var rexPath: Task<String, any Error>?

    static func open(_ route: Route) {
        Task {
            do {
                try await perform(route, until: .now + .seconds(10))
            } catch {
                log.error("Opening \(String(describing: route), privacy: .public) failed: \(String(describing: error), privacy: .public)")
                guard let refused = error as? Refused else { return NSSound.beep() }
                let alert = NSAlert()
                alert.messageText = "Allow magi to control \(refused.host.name)"
                alert.informativeText = "magi needs it to show the session there. It's in System Settings, under Privacy & Security, then Automation."
                NSApp.activate()
                alert.runModal()
            }
        }
    }

    struct Refused: Error {
        let host: Host
    }

    private static func perform(_ route: Route, until deadline: ContinuousClock.Instant) async throws {
        do {
            try await steps(route, until: deadline)
        } catch let failure as Failure where failure.deniedAutomation {
            throw Refused(host: route.host)
        }
    }

    private static func steps(_ route: Route, until deadline: ContinuousClock.Instant) async throws {
        switch route {
        case let .link(url, _):
            try await NSWorkspace.shared.open(url, configuration: .init())
        case let .remoteControl(url):
            guard let url = route.host == .app(BundleID.claude) ? Script.inClaude(url) : url else { throw Failure.notFound("a claude link for \(url)") }
            try await NSWorkspace.shared.open(url, configuration: .init())
        case let .rex(label, block, otherwise):
            let rex = try await rex(until: deadline)
            let focused: Data
            do {
                focused = try await run(rex, Script.focusInRex(label: label, block: block), input: Data(Script.focusInRexLua.utf8), until: deadline)
            } catch let failure as Failure where failure.gone {
                guard let otherwise else { throw failure }
                return try await perform(otherwise, until: deadline)
            }
            let session = try JSONDecoder().decode(String.self, from: focused)
            try await NSWorkspace.shared.openApplication(at: try required(BundleID.rex), configuration: .init())
            let tries = Int(((deadline - .now - .seconds(1)) / .milliseconds(250)).rounded(.down))
            try await run("/usr/bin/osascript", Script.rexShow(session: session, tries: max(tries, 1)), until: deadline)
        case let .app(bundle, tty):
            if let tty, let focus = Script.focus(tty: tty, in: bundle) {
                try await run("/usr/bin/osascript", focus, until: deadline)
            }
            try await NSWorkspace.shared.openApplication(at: try required(bundle), configuration: .init())
        }
    }

    private static func rex(until deadline: ContinuousClock.Instant) async throws -> String {
        let lookup = rexPath ?? Task {
            guard let path = String(decoding: try await run(loginShell, ["-l", "-c", "command -v rex"], until: deadline), as: UTF8.self).split(separator: "\n").last else { throw Failure.notFound("rex") }
            return String(path)
        }
        rexPath = lookup
        do {
            return try await lookup.value
        } catch {
            rexPath = nil
            throw error
        }
    }

    private static var loginShell: String {
        String(cString: getpwuid(getuid()).pointee.pw_shell)
    }

    private static func required(_ bundle: String) throws -> URL {
        guard let url = Apps.url(bundle) else { throw Failure.notFound(bundle) }
        return url
    }

    @discardableResult
    nonisolated static func run(_ tool: String, _ arguments: [String], input: Data = Data(), until deadline: ContinuousClock.Instant) async throws -> Data {
        try await withCheckedThrowingContinuation { continuation in
            let pending = OSAllocatedUnfairLock<CheckedContinuation<Data, any Error>?>(initialState: continuation)
            let finish = { @Sendable (result: Result<Data, any Error>) -> Void in
                pending.withLock { $0.take() }?.resume(with: result)
            }
            let command = [tool] + arguments
            let process = Process()
            process.executableURL = URL(filePath: tool)
            process.arguments = arguments
            let given = Pipe()
            let output = Pipe()
            let errors = Pipe()
            process.standardInput = given
            process.standardOutput = output
            process.standardError = errors
            let ended = DispatchGroup()
            ended.enter()
            process.terminationHandler = { _ in ended.leave() }
            do {
                try given.fileHandleForWriting.write(contentsOf: input)
                try given.fileHandleForWriting.close()
                try process.run()
            } catch {
                process.terminationHandler = nil
                ended.leave()
                return finish(.failure(error))
            }
            let collect = { @Sendable (pipe: Pipe) -> (data: @Sendable () -> Data, stop: @Sendable () -> Void) in
                let state = OSAllocatedUnfairLock(initialState: (data: Data(), open: true))
                let stop = { @Sendable in
                    guard state.withLock({ state in defer { state.open = false }; return state.open }) else { return }
                    pipe.fileHandleForReading.readabilityHandler = nil
                    ended.leave()
                }
                ended.enter()
                pipe.fileHandleForReading.readabilityHandler = { handle in
                    let chunk = handle.availableData
                    guard chunk.isEmpty else { return state.withLock { $0.data.append(chunk) } }
                    stop()
                }
                return ({ state.withLock(\.data) }, stop)
            }
            let out = collect(output)
            let said = collect(errors)
            DispatchQueue.global().asyncAfter(deadline: .now() + (deadline - .now) / .seconds(1)) {
                if process.isRunning {
                    process.terminate()
                }
                finish(.failure(Failure.timedOut(command: command)))
                out.stop()
                said.stop()
            }
            ended.notify(queue: .global()) {
                guard process.terminationStatus != 0 else { return finish(.success(out.data())) }
                finish(.failure(Failure.exited(command: command, status: process.terminationStatus, stderr: String(decoding: said.data(), as: UTF8.self))))
            }
        }
    }

    enum Failure: Error, Equatable {
        case notFound(String)
        case exited(command: [String], status: Int32, stderr: String)
        case timedOut(command: [String])

        var gone: Bool {
            guard case let .exited(_, status, _) = self else { return false }
            return status == 3 || status == 4
        }

        var deniedAutomation: Bool {
            guard case let .exited(_, _, stderr) = self else { return false }
            return stderr.contains("(-1743)")
        }
    }
}

@MainActor
enum Apps {
    private static var urls: [String: URL?] = [:]
    private static var icons: [String: NSImage] = [:]
    private static var badges: [String: CGImage] = [:]

    static func url(_ bundle: String) -> URL? {
        if let url = urls[bundle] { return url }
        let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: bundle)
        urls[bundle] = .some(url)
        return url
    }

    static func name(_ bundle: String) -> String {
        url(bundle).map { $0.deletingPathExtension().lastPathComponent } ?? bundle
    }

    static func icon(_ bundle: String) -> NSImage? {
        if let icon = icons[bundle] { return icon }
        let icon = url(bundle).map { NSWorkspace.shared.icon(forFile: $0.path) }
        icons[bundle] = icon
        return icon
    }

    static func badge(_ bundle: String) -> CGImage? {
        if let badge = badges[bundle] { return badge }
        guard let icon = icon(bundle) else { return nil }
        let badge = draw(side: 32) { icon.draw(in: CGRect(x: 0, y: 0, width: 32, height: 32)) }
        badges[bundle] = badge
        return badge
    }

    static func draw(side: Int, _ body: () -> Void) -> CGImage {
        let context = CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: false)
        body()
        NSGraphicsContext.restoreGraphicsState()
        return context.makeImage()!
    }

    static func forgetStale() {
        urls = urls.filter { $0.value != nil }
        badges = [:]
    }
}
