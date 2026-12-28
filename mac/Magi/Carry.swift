import AppKit
import Sprue
import SwiftUI

struct Spot: Equatable {
    let name: String
    let frame: CGRect
    let accepts: Bool
}

struct Grip {
    static let zero = Grip(grab: .zero, size: .zero, pill: .zero)

    let grab: CGPoint
    let size: CGSize
    let pill: CGSize

    var inset: CGPoint {
        CGPoint(x: grab.x * (1 - pill.width / size.width), y: grab.y * (1 - pill.height / size.height))
    }

    func origin(at pointer: CGPoint) -> CGPoint {
        CGPoint(x: pointer.x - grab.x, y: pointer.y - grab.y)
    }

    func landing(on spot: Spot) -> CGPoint {
        CGPoint(x: spot.frame.midX - pill.width / 2 - inset.x, y: spot.frame.midY - pill.height / 2 - inset.y)
    }

    static func spot(at point: CGPoint, in spots: [Spot]) -> Spot? {
        spots.first { $0.frame.insetBy(dx: -3, dy: -3).contains(point) }
    }
}

@MainActor
@Observable
final class Carry {
    enum Stage {
        case resting, lifted, landed, returned
    }

    nonisolated static let space = "carry"
    nonisolated static let pickup = Animation.spring(response: 0.27, dampingFraction: 0.8)
    nonisolated static let land = Spring(response: 0.36, dampingRatio: 0.8)
    nonisolated static let back = Spring(response: 0.35, dampingRatio: 0.85)
    nonisolated static let fade = Animation.easeOut(duration: 0.2)
    nonisolated static let highlight = Animation.timingCurve(0.15, 1, 0.3, 1, duration: 0.35)
    nonisolated static let bounce = Spring(response: 0.3, dampingRatio: 0.5)
    nonisolated static let bounceVelocity = 1.92

    private(set) var row: Row?
    private(set) var stage = Stage.resting
    private(set) var shown = false
    private(set) var over: String?
    private(set) var landings: [String: Int] = [:]
    @ObservationIgnored var travel: (CGPoint, Spring?) -> Void = { _, _ in }
    @ObservationIgnored private(set) var grip = Grip.zero
    @ObservationIgnored private(set) var home = CGPoint.zero
    @ObservationIgnored private var page: Page?
    @ObservationIgnored var isGuided = false
    @ObservationIgnored private let tap: () -> Void
    @ObservationIgnored private var reduced = false
    @ObservationIgnored private var holding = false
    @ObservationIgnored private var dropped = false
    @ObservationIgnored private var refused = false
    @ObservationIgnored private var landing: Spot?

    init(tap: @escaping () -> Void = Trackpad.tap) {
        self.tap = tap
    }

    var scale: Double {
        switch stage {
        case .resting, .returned: 1
        case .lifted: over == nil || reduced ? 1 : 0.92
        case .landed: 0.4
        }
    }

    func lifts(_ row: Row) -> Bool {
        (stage == .lifted || stage == .landed) && self.row?.id == row.id
    }

    func lift(_ row: Row, on page: Page, grip: Grip, home: CGPoint, reduced: Bool) {
        guard self.row == nil, !dropped else { return }
        self.row = row
        self.page = page
        self.grip = grip
        self.home = home
        self.reduced = reduced
        shown = !reduced
        holding = true
        if !isGuided {
            NSCursor.closedHand.push()
        }
    }

    func raise() {
        guard holding, stage == .resting else { return }
        withAnimation(reduced ? nil : Carry.pickup) {
            stage = .lifted
        }
        shown = true
    }

    func follow(to pointer: CGPoint, spots: [Spot]) {
        guard holding else { return }
        travel(grip.origin(at: pointer), nil)
        let spot = Grip.spot(at: pointer, in: spots)
        landing = spot.flatMap { $0.accepts ? $0 : nil }
        if over != landing?.name {
            over = landing?.name
            if over != nil, !isGuided {
                tap()
            }
        }
        if refused != (spot?.accepts == false) {
            refused.toggle()
            (refused ? NSCursor.operationNotAllowed : NSCursor.closedHand).set()
        }
    }

    func release(move: @escaping (Row, String) -> Void) {
        guard let row, letGo() else { return }
        guard let landing else { return back() }
        guard !reduced else { return vanish { move(row, landing.name) } }
        travel(grip.landing(on: landing), Carry.land)
        withAnimation(.spring(Carry.land)) {
            stage = .landed
        } completion: { [self] in
            finish()
            landings[landing.name, default: 0] += 1
            move(row, landing.name)
        }
    }

    func abandon() {
        guard letGo() else { return }
        dropped = true
        back()
    }

    func cancel(on page: Page) {
        guard page == self.page else { return }
        dropped = false
        guard row != nil, letGo() else { return }
        finish()
    }

    private func back() {
        guard !reduced else { return vanish {} }
        travel(home, Carry.back)
        withAnimation(.spring(Carry.back)) {
            stage = .returned
        } completion: { [self] in
            finish()
        }
    }

    private func vanish(then: @escaping () -> Void) {
        withAnimation(Carry.fade) {
            shown = false
        } completion: { [self] in
            finish()
            then()
        }
    }

    private func letGo() -> Bool {
        guard holding else { return false }
        holding = false
        if !isGuided {
            NSCursor.pop()
        }
        return true
    }

    private func finish() {
        row = nil
        over = nil
        stage = .resting
        shown = false
        refused = false
        landing = nil
    }
}

struct CarriedRow: View {
    private static let padding: CGFloat = 10

    let carry: Carry
    let label: RowLabel
    @Environment(\.colorSchemeContrast) private var contrast

    static func pill(for row: Row) -> CGSize {
        let font = NSFont.systemFont(ofSize: NSFont.preferredFont(forTextStyle: .body).pointSize, weight: row.waiting ? .semibold : .regular)
        let text = (row.session.title as NSString).size(withAttributes: [.font: font]).width
        return CGSize(width: min(StateSymbol.side + RowLabel.spacing + ceil(text) + 2 * padding + 4, 180), height: 34)
    }

    var body: some View {
        let grip = carry.grip
        let lifted = carry.stage != .resting
        let size = lifted ? grip.pill : grip.size
        let inset = lifted ? grip.inset : .zero
        let shape = RoundedRectangle(cornerRadius: lifted ? grip.pill.height / 2 : 8)
        var label = label
        label.compact = lifted
        return label
            .padding(.horizontal, lifted ? Self.padding : 8)
            .frame(width: size.width, height: size.height)
            .overlay {
                if contrast == .increased {
                    shape.stroke(.separator)
                }
            }
            .glassEffect(.regular, in: shape)
            .scaleEffect(carry.scale)
            .animation(Carry.pickup, value: carry.over)
            .padding(.leading, inset.x)
            .padding(.top, inset.y)
            .frame(width: grip.size.width, height: grip.size.height, alignment: .topLeading)
            .opacity(carry.stage == .landed || carry.stage == .returned ? 0 : 1)
            .animation(Carry.fade) { $0.opacity(carry.shown ? 1 : 0) }
            .accessibilityHidden(true)
            .onAppear(perform: carry.raise)
    }
}

struct CarryWindow: NSViewRepresentable {
    let carry: Carry
    let label: RowLabel?

    func makeNSView(context: Context) -> CarryAnchor {
        let anchor = CarryAnchor()
        carry.travel = { [weak anchor] in anchor?.travel(to: $0, spring: $1) }
        return anchor
    }

    func updateNSView(_ anchor: CarryAnchor, context: Context) {
        guard let label else { return anchor.putAway() }
        anchor.show(CarriedRow(carry: carry, label: label), size: carry.grip.size, at: carry.home)
    }

    static func dismantleNSView(_ anchor: CarryAnchor, coordinator: ()) {
        anchor.putAway()
    }
}

class FreePanel: NSPanel {
    override func constrainFrameRect(_ frame: NSRect, to screen: NSScreen?) -> NSRect {
        frame
    }
}

final class FloatPanel: FreePanel {
    init() {
        super.init(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        isOpaque = false
        backgroundColor = .clear
        hasShadow = false
        ignoresMouseEvents = true
        isReleasedWhenClosed = false
    }

    func attach(to window: NSWindow, ordered place: OrderingMode) {
        appearance = window.appearance
        level = window.level
        collectionBehavior = window.collectionBehavior
        window.addChildWindow(self, ordered: place)
    }

    func detach() {
        parent?.removeChildWindow(self)
        orderOut(nil)
        contentView = nil
    }
}

final class CarryAnchor: NSView {
    private static let bleed: CGFloat = 32

    private let float = FloatPanel()
    private var host: NSHostingView<CarriedRow>?
    private var origin: CGPoint?
    private var flight: (link: CADisplayLink, from: CGPoint, to: CGPoint, spring: Spring, began: CFTimeInterval)?

    override var isFlipped: Bool { true }

    override func hitTest(_ point: NSPoint) -> NSView? {
        nil
    }

    func show(_ row: CarriedRow, size: CGSize, at home: CGPoint) {
        guard let window else { return }
        if let host {
            host.rootView = row
            return
        }
        let host = NSHostingView(rootView: row)
        host.sizingOptions = []
        host.frame = CGRect(x: 0, y: 0, width: size.width + 2 * Self.bleed, height: size.height + 2 * Self.bleed)
        self.host = host
        let container = NSView(frame: host.frame)
        container.addSubview(host)
        float.alphaValue = 1
        float.setContentSize(host.frame.size)
        float.contentView = container
        place(at: origin ?? home)
        float.attach(to: window, ordered: .above)
    }

    func putAway() {
        land()
        origin = nil
        host = nil
        float.detach()
    }

    func travel(to target: CGPoint, spring: Spring?) {
        land()
        guard let spring, let origin else { return place(at: target) }
        let link = displayLink(target: self, selector: #selector(fly))
        flight = (link, origin, target, spring, CACurrentMediaTime())
        link.add(to: .main, forMode: .common)
    }

    @objc private func fly(_ link: CADisplayLink) {
        guard let flight else { return }
        let progress = flight.spring.value(target: 1.0, time: link.targetTimestamp - flight.began)
        place(at: CGPoint(x: flight.from.x + (flight.to.x - flight.from.x) * progress, y: flight.from.y + (flight.to.y - flight.from.y) * progress))
    }

    private func land() {
        flight?.link.invalidate()
        flight = nil
    }

    private func place(at origin: CGPoint) {
        self.origin = origin
        guard let window else { return }
        let corner = window.convertPoint(toScreen: convert(CGPoint(x: origin.x - Self.bleed, y: origin.y - Self.bleed), to: nil))
        float.setFrameTopLeftPoint(corner)
    }
}
