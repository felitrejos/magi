import AppKit
import SystemConfiguration
import os

enum BundleID {
    static let claude = "com.anthropic.claudefordesktop"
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

enum Route: Equatable {
    case link(URL)
    case remoteControl(URL)
    case rex(label: String?, session: String, block: String)
    case app(String, tty: String?)
}

extension Route {
    @MainActor var host: Host {
        switch self {
        case .link: .app(BundleID.claude)
        case .remoteControl: Apps.url(BundleID.claude) == nil ? .browser : .app(BundleID.claude)
        case .rex: .app(BundleID.rex)
        case let .app(bundle, _): .app(bundle)
        }
    }
}

extension Row {
    @MainActor var route: Route? {
        route(rexInstalled: Apps.url(BundleID.rex) != nil)
    }

    func route(rexInstalled: Bool) -> Route? {
        if remote == nil, let hostSession = session.hostSession, let url = Script.continuing(hostSession) {
            return .link(url)
        }
        if rexInstalled, let rex = session.rex, rex.session.hasPrefix("session:"), rex.block.hasPrefix("block:") {
            return .rex(label: remote == nil ? nil : machine, session: rex.session, block: rex.block)
        }
        if remote == nil, let app = session.app, app != BundleID.claude {
            return .app(app, tty: session.tty)
        }
        return session.remoteControl.map(Route.remoteControl)
    }
}

enum Script {
    static func continuing(_ session: String) -> URL? {
        var components = URLComponents()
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
        case BundleID.ghostty: ghosttyFocus(tty: tty)
        case BundleID.terminal: terminalFocus(tty: tty)
        default: nil
        }
    }

    static func ghosttyFocus(tty: String) -> [String] {
        tell(BundleID.ghostty, ["focus (first terminal whose tty is \(scripted(tty)))"])
    }

    static func terminalFocus(tty: String) -> [String] {
        tell(BundleID.terminal, [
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
    }

    private static func tell(_ app: String, _ lines: [String]) -> [String] {
        (["tell application id \(scripted(app))"] + lines + ["end tell"]).flatMap { ["-e", $0] }
    }

    static func showInRex(label: String?, app: String, session: String, block: String, seconds: Int) throws -> [String] {
        let args = try JSONSerialization.data(withJSONObject: ["app": app, "session": session, "block": block, "seconds": seconds], options: .sortedKeys)
        return (label.map { ["-S", $0] } ?? []) + ["do", "-", "--args", String(decoding: args, as: UTF8.self)]
    }

    static let rexRefused: Int32 = 5

    static let showInRexLua = """
        local a = rex.args
        local deadline = os.time() + a.seconds
        local function must(v, err)
          if v ~= nil then
            return v
          end
          error(err, 0)
        end
        local function show()
          local client
          for _, c in ipairs(must(rex.call("client.list", { kinds = { "app" } })).clients) do
            if c.info.label == a.app and c.connection_state == "connected" then
              client = c.client_id
            end
          end
          if client == nil then
            return "no Rex app named " .. a.app .. " is connected"
          end
          local _, err = rex.call("client.perform", { client_id = client, action = "session.select", args = { session_id = a.session } })
          return err
        end
        local err = show()
        while err do
          if err:find("code=refused", 1, true) then
            io.stderr:write(err, "\\n")
            rex.stop(\(rexRefused))
          end
          if os.time() >= deadline then
            error(err, 0)
          end
          rex.sleep(0.25)
          err = show()
        end
        must(rex.call("session.attach", { session_id = a.session }))
        must(rex.call("session.focus_block", { session_id = a.session, block_id = a.block }))
        """
}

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
                guard (error as? Failure)?.refused == true else { return NSSound.beep() }
                let alert = NSAlert()
                alert.messageText = "Turn on Remote Control in Rex"
                alert.informativeText = "magi needs it to show sessions in Rex. It's in Rex's Settings, under General."
                NSApp.activate()
                alert.runModal()
            }
        }
    }

    private static func perform(_ route: Route, until deadline: ContinuousClock.Instant) async throws {
        switch route {
        case let .link(url):
            try await NSWorkspace.shared.open(url, configuration: .init())
        case let .remoteControl(url):
            guard let url = route.host == .app(BundleID.claude) ? Script.inClaude(url) : url else { throw Failure.notFound("a claude link for \(url)") }
            try await NSWorkspace.shared.open(url, configuration: .init())
        case let .rex(label, session, block):
            let rex = try await rex(until: deadline)
            guard let name = SCDynamicStoreCopyComputerName(nil, nil) as String? else { throw Failure.notFound("this Mac's name") }
            try await NSWorkspace.shared.openApplication(at: try required(BundleID.rex), configuration: .init())
            let seconds = Int(((deadline - .now) / .seconds(1)).rounded(.up))
            try await run(rex, Script.showInRex(label: label, app: name, session: session, block: block, seconds: seconds), input: Data(Script.showInRexLua.utf8), until: deadline)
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

        var refused: Bool {
            guard case let .exited(_, status, _) = self else { return false }
            return status == Script.rexRefused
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
