import AppKit
import IOKit.ps
import simd
import Sprue
import SwiftUI

@MainActor
@Observable
final class Onboarding: NSObject {
    enum Step {
        case arriving, ready, flying, card, leaving, settled
    }

    enum Page: Int, CaseIterable {
        case connect, sessions, moving, machine, login

        var size: CGSize {
            let height: CGFloat = switch self {
            case .connect: 600
            case .login: 268
            case .sessions, .moving, .machine: 208
            }
            return CGSize(width: 440, height: height)
        }

        var scene: Sample.Scene? {
            switch self {
            case .sessions: .sessions
            case .moving: .moving
            case .machine: .machine
            case .connect, .login: nil
            }
        }
    }

    private static let beginning = 0.8
    private static let handDepth = simd_dot(Journey.hand - Camera.eye, Camera.ahead)

    let found = SSHConfig.machines()
    let mac = hasBattery ? "macbook" : "desktopcomputer"
    private(set) var step = Step.settled
    private(set) var page = Page.connect
    private(set) var awake: Set<String> = []
    private(set) var camera = Camera(size: CGSize(width: 1, height: 1))
    private(set) var perches: [Perch] = []

    @ObservationIgnored var seats: [String: CGPoint] = [:]
    @ObservationIgnored private weak var card: NSWindow?
    @ObservationIgnored private var icon: MenuBarSpot?
    @ObservationIgnored private var veil: VeilWindow?
    @ObservationIgnored private var stage: StageWindow?
    @ObservationIgnored private var tour: (panel: FreePanel, sample: Sample)?
    @ObservationIgnored private var renderer: StageRenderer?
    @ObservationIgnored private var journey: Journey?
    @ObservationIgnored private var score: Score?
    @ObservationIgnored private var beganAt = 0.0
    @ObservationIgnored private var pointer: CGPoint?
    @ObservationIgnored private var grabbed = CGSize.zero
    @ObservationIgnored private var dots: [Dot] = []
    @ObservationIgnored private var landings: [Double?] = []
    @ObservationIgnored private var caught: Double?
    @ObservationIgnored private var formed: Double?
    @ObservationIgnored private var left: Double?

    var isStaged: Bool {
        step != .settled
    }

    var usesMenuBar: Bool {
        isStaged || tour != nil && NSApp.isActive
    }

    private var screen: NSScreen? {
        icon?.screen
    }

    private var now: Double {
        CACurrentMediaTime() - beganAt
    }

    private static var hasBattery: Bool {
        let sources = IOPSCopyPowerSourcesInfo().takeRetainedValue()
        return (IOPSCopyPowerSourcesList(sources).takeRetainedValue() as Array).contains {
            let source = IOPSGetPowerSourceDescription(sources, $0).takeUnretainedValue() as? [String: Any]
            return source?[kIOPSTypeKey] as? String == kIOPSInternalBatteryType
        }
    }

    func prepare(_ card: NSWindow, icon: MenuBarSpot) {
        (self.card, self.icon) = (card, icon)
        centerCard()
    }

    private func centerCard() {
        guard let card, let screen else { return }
        card.setFrameOrigin(NSPoint(x: screen.frame.midX - card.frame.width / 2, y: screen.frame.midY - card.frame.height / 2))
    }

    func play() -> Bool {
        guard let screen, let queue = MTLCreateSystemDefaultDevice()?.makeCommandQueue(), let library = queue.device.makeDefaultLibrary(),
              let url = Bundle.main.url(forResource: "boomerang", withExtension: "sdf"), let outline = try? Data(contentsOf: url),
              let renderer = StageRenderer(queue: queue, library: library, outline: outline, symbols: Sample.stations.map(\.symbol))
        else { return false }
        let flight = Flight.simulated
        self.renderer = renderer
        camera = Camera(size: screen.frame.size)
        perches = Perch.row(along: flight)
        landings = perches.map { _ in nil }
        journey = Journey(flight: flight, start: Self.beginning)
        dots = Dot.shed(by: { flight.attitude(at: flight.duration - Journey.entrance + $0 - Self.beginning) }, during: Self.beginning...(Self.beginning + Journey.entrance))
        beganAt = CACurrentMediaTime()
        step = .arriving
        icon?.hide()
        let veil = VeilWindow(screen), stage = StageWindow(screen, content: StageOverlay(onboarding: self), queue: queue) { [weak self] in self?.draw(at: $0, into: $1, commands: $2) ?? false }
        (self.veil, self.stage) = (veil, stage)
        veil.alphaValue = 0
        veil.orderFrontRegardless()
        stage.makeKeyAndOrderFront(nil)
        veil.fade(to: 1, over: 1.2)
        score = Score()
        score?.begin(with: Whoosh(duration: Journey.entrance) { flight.attitude(at: flight.duration - Journey.entrance + $0) }, after: Self.beginning)
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(settle), name: NSApplication.didResignActiveNotification, object: nil)
        center.addObserver(self, selector: #selector(screensChanged), name: NSApplication.didChangeScreenParametersNotification, object: nil)
        NSWorkspace.shared.notificationCenter.addObserver(self, selector: #selector(settle), name: NSWorkspace.screensDidSleepNotification, object: nil)
        return true
    }

    func grab(at point: CGPoint) {
        guard step == .ready else { return }
        if pointer == nil {
            let hand = camera.project(Journey.hand).point
            grabbed = CGSize(width: hand.x - point.x, height: hand.y - point.y)
            Trackpad.tap()
        }
        pointer = point
    }

    func letGo(moving velocity: CGSize, after distance: CGSize) {
        guard step == .ready, pointer != nil else { return }
        pointer = nil
        let speed = hypot(velocity.width, velocity.height)
        if speed > 350 {
            launch(velocity.width < 0 ? .left : .right, vigor: min(max(0.9 + speed / 12000, 0.94), 1.14))
        } else if hypot(distance.width, distance.height) < 6 {
            launch(.right)
        } else {
            journey?.letGo(at: now)
        }
    }

    func launch(_ side: Journey.Side, vigor: Double = 1) {
        guard step == .ready, var journey else { return }
        let start = now
        guard let release = journey.launch(side, vigor: vigor, at: start) else { return }
        self.journey = journey
        let flight = journey.flight, motion = { release.attitude(after: $0 - start) }
        dots += Dot.shed(by: motion, during: start...(start + flight.duration))
        for (index, station) in Sample.stations.enumerated() {
            let perch = perches[index], passing = start + flight.nearest(to: side == .left ? perch.path * Vector(-1, 1, 1) : perch.path)
            let built = Dot.build(Figure.all[station.symbol]!, at: perch, by: motion, launched: start, passing: passing)
            dots += built.dots
            renderer?.land(built.landings, on: index)
            landings[index] = built.landings.min().map(Double.init)
        }
        caught = start + flight.duration
        step = .flying
        Trackpad.tap()
        score?.play(Whoosh(duration: flight.duration, isCaught: true, motion: release.attitude(after:)))
        let arrivals = zip(landings, perches).compactMap { landing, perch in landing.map { (delay: $0 - start, pan: camera.project(perch.center).point.x / camera.size.width * 2 - 1) } }
        for (cue, arrival) in zip(Score.Cue.built, arrivals.sorted { $0.delay < $1.delay }) {
            score?.play(cue, after: arrival.delay, pan: arrival.pan)
        }
        score?.play(.home, after: flight.duration)
    }

    func next() {
        guard let page = Page(rawValue: page.rawValue + 1) else {
            card?.close()
            return
        }
        if step == .card, let card, let icon, let screen {
            journey?.leave(for: camera.place(at: icon.center(on: screen), depth: 47), at: now)
            let start = now
            left = start
            step = .leaving
            veil?.lift { [weak self] in self?.settle() }
            if let journey {
                score?.play(Whoosh(duration: Journey.departure) { journey.attitude(at: start + $0)! })
            }
            score?.play(.landed, after: Journey.departure)
            card.fade(to: 0, over: 0.28)
        } else if step == .settled, self.page == .connect, let card {
            card.fade(to: 0, over: 0.2) { [weak self] in self?.show(page) }
        } else if step == .settled {
            score?.play(.turned)
            show(page)
        }
    }

    @objc private func screensChanged() {
        if screen?.frame != veil?.frame {
            settle()
        }
    }

    @objc func settle() {
        guard veil != nil else { return }
        let wasLeaving = step == .leaving
        leaveStage(bouncing: false)
        leaveVeil()
        guard let card else { return }
        card.level = .normal
        card.isMovable = true
        guard page == .connect, !wasLeaving else { return show(wasLeaving ? .sessions : page) }
        centerCard()
        card.makeKeyAndOrderFront(nil)
        card.fade(to: 1, over: 0.3)
    }

    func close() {
        card = nil
        leaveStage(bouncing: false)
        leaveVeil()
        guard let (panel, sample) = tour else { return }
        tour = nil
        sample.stop()
        panel.fade(to: 0, over: 0.2) {
            panel.orderOut(nil)
            panel.contentView = nil
        }
    }

    private func leaveStage(bouncing: Bool) {
        guard isStaged else { return }
        step = .settled
        icon?.show(bouncing: bouncing)
        let stage = stage
        (self.stage, renderer, journey) = (nil, nil, nil)
        dots = []
        stage?.ignoresMouseEvents = true
        stage?.fade(to: 0, over: 0.3) {
            stage?.contentView = nil
            stage?.close()
        }
    }

    private func leaveVeil() {
        NotificationCenter.default.removeObserver(self)
        NSWorkspace.shared.notificationCenter.removeObserver(self)
        score?.end()
        let veil = veil
        (self.veil, score) = (nil, nil)
        veil?.ignoresMouseEvents = true
        veil?.fade(to: 0, over: 0.5) { veil?.close() }
    }

    private func show(_ page: Page) {
        self.page = page
        guard let card, let screen, let icon else { return }
        let (panel, sample) = tour ?? openTour(on: screen)
        panel.setFrame(PanelView.frame(under: icon.frame(on: screen), on: screen), display: true)
        panel.level = card.level
        panel.orderFront(nil)
        if let scene = page.scene {
            sample.play(scene)
        }
        let slab = panel.frame.insetBy(dx: PanelView.margin, dy: PanelView.margin), size = page.size
        let place = NSRect(x: max(slab.minX - 20 - size.width, screen.visibleFrame.minX + 20), y: slab.maxY - size.height, width: size.width, height: size.height)
        card.setFrame(place, display: true)
        card.makeKeyAndOrderFront(nil)
        card.fade(to: 1, over: 0.35)
    }

    private func openTour(on screen: NSScreen) -> (panel: FreePanel, sample: Sample) {
        let sample = Sample(), panel = TourPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        let host = NSHostingView(rootView: PanelView(store: sample.store, height: PanelView.height(on: screen), input: sample.input) {}.padding(PanelView.margin))
        host.sizingOptions = []
        panel.isReleasedWhenClosed = false
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.hasShadow = false
        panel.hidesOnDeactivate = true
        panel.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        panel.contentView = host
        tour = (panel, sample)
        return (panel, sample)
    }

    private func form() {
        guard let card, let veil, let stage else { return }
        formed = now
        step = .card
        dots = []
        journey?.settle(on: camera.place(at: inStage(CGPoint(x: card.frame.width / 2, y: Welcome.bannerHeight / 2)), depth: 4.2), at: now)
        stage.ignoresMouseEvents = true
        card.level = NSWindow.Level(veil.level.rawValue + 1)
        card.makeKeyAndOrderFront(nil)
        card.fade(to: 1, over: 0.45)
    }

    private func inStage(_ point: CGPoint) -> CGPoint {
        guard let card, let stage else { return point }
        return CGPoint(x: card.frame.minX - stage.frame.minX + point.x, y: stage.frame.maxY - card.frame.maxY + point.y)
    }

    private func advance(to time: Double) {
        switch step {
        case .arriving where time > Self.beginning + Journey.entrance + 0.55:
            step = .ready
        case .ready:
            guard let pointer else { return }
            let target = camera.place(at: CGPoint(x: pointer.x + grabbed.width, y: pointer.y + grabbed.height), depth: Self.handDepth)
            journey?.drag(to: target, at: time)
        case .flying:
            for (station, landing) in zip(Sample.stations, landings) where time > (landing ?? .infinity) + Score.Cue.buildTime && !awake.contains(station.name) {
                awake.insert(station.name)
            }
            guard let caught, time > caught else { return }
            if let card, !card.isVisible {
                Trackpad.tap()
                card.alphaValue = 0
                card.isMovable = false
                card.orderFront(nil)
            }
            if time > caught + 0.75 {
                form()
            }
        case .leaving where time > (left ?? 0) + Journey.departure + 0.05:
            leaveStage(bouncing: true)
            show(.sessions)
        default:
            break
        }
    }

    private func draw(at moment: Double, into target: any MTLTexture, commands: any MTLCommandBuffer) -> Bool {
        let time = moment - beganAt
        advance(to: time)
        guard let journey, let renderer else { return false }
        var frame = StageFrame()
        frame.time = time
        frame.motion = journey.attitude(at:)
        frame.opacity = eased((time - Self.beginning) / 0.2)
        frame.dots = dots
        if let formed {
            frame.shadow = 0.5 * eased((time - formed - 0.3) / 0.5)
        }
        if let left {
            let flown = time - left
            frame.opacity = 1 - eased((flown - Journey.departure + 0.05) / 0.08)
            frame.shadow *= 1 - eased(flown / 0.2)
            frame.tinted = eased((flown - 0.55) / 0.4)
            frame.tint = icon?.tint ?? .one
        }
        frame.machines = machines(at: time)
        renderer.encode(frame, camera: camera, into: target, commands: commands)
        return true
    }

    private func machines(at time: Double) -> [StageFrame.Machine] {
        let shown = 1 - eased((time - (left ?? .infinity)) / 0.2)
        guard shown > 0 else { return [] }
        return zip(Sample.stations, perches).enumerated().map { index, pair in
            let (station, perch) = pair, field = camera.project(perch.center), half = Perch.half * field.scale
            var machine = StageFrame.Machine(
                center: field.point, half: half, place: perch.center, figure: index,
                asleep: eased((time - 1.3 - 0.12 * Double(index)) / 0.9),
                since: landings[index].map { time - $0 } ?? -1,
                opacity: shown
            )
            guard let formed else { return machine }
            guard let seat = seats[station.symbol].map(inStage) else {
                machine.opacity = 1 - eased((time - formed) / 0.35)
                return machine
            }
            let way = glided((time - formed - 0.05 - 0.05 * Double(index)) / 0.85)
            machine.center = CGPoint(x: field.point.x + (seat.x - field.point.x) * way, y: field.point.y + (seat.y - field.point.y) * way)
            machine.half = half * pow(Welcome.figureSide / 2 / half, way)
            return machine
        }
    }
}

private final class TourPanel: FreePanel {
    @objc func _hasActiveAppearance() -> Bool { true }

    override func sendEvent(_ event: NSEvent) {}
}

@MainActor
struct MenuBarSpot {
    let button: NSStatusBarButton
    let image: NSImageView

    var tint: SIMD3<Float> {
        button.effectiveAppearance.bestMatch(from: [.aqua, .darkAqua, .vibrantLight, .vibrantDark]).map { [.darkAqua, .vibrantDark].contains($0) } == true ? .one : .zero
    }

    func hide() {
        image.alphaValue = 0
    }

    func show(bouncing: Bool) {
        image.alphaValue = 1
        if bouncing {
            image.addSymbolEffect(.bounce)
        }
    }

    var screen: NSScreen? {
        button.window?.screen ?? .main
    }

    func frame(on screen: NSScreen) -> NSRect {
        if let frame = button.window?.frame, screen.frame.contains(frame) { return frame }
        let edge = screen.visibleFrame
        return NSRect(x: edge.maxX - 24, y: edge.maxY, width: 24, height: screen.frame.maxY - edge.maxY)
    }

    func center(on screen: NSScreen) -> CGPoint {
        let frame = frame(on: screen)
        return CGPoint(x: frame.midX - screen.frame.minX, y: screen.frame.maxY - frame.midY)
    }
}
