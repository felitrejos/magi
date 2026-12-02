import AppKit
import SwiftUI

struct Spot: Equatable {
    let name: String
    let frame: CGRect
    let accepts: Bool
}

struct Pose: Equatable {
    let origin: CGPoint
    let angle: Double
    let scale: Double
}

struct Grip {
    let grab: CGPoint
    let size: CGSize

    var anchor: UnitPoint {
        UnitPoint(x: grab.x / size.width, y: grab.y / size.height)
    }

    func pose(at pointer: CGPoint, velocity: Double, spots: [Spot], reduced: Bool) -> Pose {
        let follow = CGPoint(x: pointer.x - grab.x, y: pointer.y - grab.y)
        guard !reduced else { return Pose(origin: follow, angle: 0, scale: 1) }
        let nearness = Grip.nearness(of: pointer, to: spots)
        let angle = Grip.tilt(velocity: velocity, nearness: nearness)
        guard let spot = Grip.spot(at: pointer, in: spots), spot.accepts else { return Pose(origin: follow, angle: angle, scale: 1.03) }
        let scale = 1.03 - 0.23 * nearness
        let centred = origin(centring: CGPoint(x: spot.frame.midX, y: spot.frame.midY), scale: scale)
        return Pose(origin: CGPoint(x: follow.x + (centred.x - follow.x) * 0.35, y: follow.y + (centred.y - follow.y) * 0.35), angle: angle, scale: scale)
    }

    func landing(on spot: Spot) -> Pose {
        Pose(origin: origin(centring: CGPoint(x: spot.frame.midX, y: spot.frame.midY), scale: 0.35), angle: 0, scale: 0.35)
    }

    func origin(centring point: CGPoint, scale: Double) -> CGPoint {
        CGPoint(x: point.x - grab.x - scale * (size.width / 2 - grab.x), y: point.y - grab.y - scale * (size.height / 2 - grab.y))
    }

    static func nearness(of point: CGPoint, to spots: [Spot]) -> Double {
        spots.map { spot in
            let dx = max(spot.frame.minX - point.x, 0, point.x - spot.frame.maxX)
            let dy = max(spot.frame.minY - point.y, 0, point.y - spot.frame.maxY)
            return max(0, 1 - hypot(dx, dy) / 110) * (spot.accepts ? 1 : 0.5)
        }.max() ?? 0
    }

    static func tilt(velocity: Double, nearness: Double) -> Double {
        -3 * (1 - nearness) + min(max(-velocity * 0.005, -8), 8) * nearness
    }

    static func spot(at point: CGPoint, in spots: [Spot]) -> Spot? {
        spots.first { $0.frame.insetBy(dx: -3, dy: -3).contains(point) }
    }
}

enum Motion {
    case lifting, carrying, landing, returning

    var travel: Animation? {
        switch self {
        case .lifting, .carrying: nil
        case .landing: Carry.land
        case .returning: Carry.back
        }
    }

    var turn: Animation {
        switch self {
        case .lifting: Carry.pickup
        case .carrying: Carry.swing
        case .landing: Carry.land
        case .returning: Carry.back
        }
    }

    var growth: Animation {
        switch self {
        case .lifting, .carrying: Carry.pickup
        case .landing: Carry.land
        case .returning: Carry.back
        }
    }
}

@MainActor
@Observable
final class Carry {
    nonisolated static let space = "carry"
    nonisolated static let pickup = Animation.spring(response: 0.27, dampingFraction: 0.65)
    nonisolated static let swing = Animation.spring(response: 0.6, dampingFraction: 0.5)
    nonisolated static let land = Animation.spring(response: 0.44, dampingFraction: 0.71)
    nonisolated static let back = Animation.spring(response: 0.35, dampingFraction: 0.85)
    nonisolated static let fade = Animation.easeOut(duration: 0.2)
    nonisolated static let highlight = Animation.timingCurve(0.15, 1, 0.3, 1, duration: 0.35)
    nonisolated static let bounce = Spring(response: 0.3, dampingRatio: 0.5)
    nonisolated static let bounceVelocity = 1.92

    private(set) var row: Row?
    private(set) var grip = Grip(grab: .zero, size: .zero)
    private(set) var motion = Motion.lifting
    private(set) var origin = CGPoint.zero
    private(set) var angle = 0.0
    private(set) var scale = 1.0
    private(set) var raised = false
    private(set) var shown = false
    private(set) var over: String?
    private(set) var landings: [String: Int] = [:]
    @ObservationIgnored private var home = CGPoint.zero
    @ObservationIgnored private var reduced = false
    @ObservationIgnored private var holding = false
    @ObservationIgnored private var dropped = false
    @ObservationIgnored private var refused = false
    @ObservationIgnored private var pointer = CGPoint.zero
    @ObservationIgnored private var spots: [Spot] = []
    @ObservationIgnored private var settle: Task<Void, Never>?

    func lifts(_ row: Row) -> Bool {
        raised && self.row?.id == row.id
    }

    func lift(_ row: Row, grip: Grip, home: CGPoint, reduced: Bool) {
        guard self.row == nil, !dropped else { return }
        self.row = row
        self.grip = grip
        self.home = home
        self.reduced = reduced
        motion = .lifting
        origin = home
        angle = 0
        scale = 1
        shown = !reduced
        holding = true
        pointer = CGPoint(x: home.x + grip.grab.x, y: home.y + grip.grab.y)
        NSCursor.closedHand.push()
    }

    func raise() {
        guard holding, !raised else { return }
        raised = true
        shown = true
        place(grip.pose(at: pointer, velocity: 0, spots: spots, reduced: reduced))
    }

    func follow(to pointer: CGPoint, velocity: Double, spots: [Spot]) {
        guard holding else { return }
        self.pointer = pointer
        self.spots = spots
        let spot = Grip.spot(at: pointer, in: spots)
        let target = spot.flatMap { $0.accepts ? $0.name : nil }
        if over != target {
            over = target
        }
        if refused != (spot?.accepts == false) {
            refused.toggle()
            (refused ? NSCursor.operationNotAllowed : NSCursor.closedHand).set()
        }
        let pose = grip.pose(at: pointer, velocity: velocity, spots: spots, reduced: reduced)
        guard raised else { return origin = pose.origin }
        if motion != .carrying {
            motion = .carrying
        }
        place(pose)
        settle?.cancel()
        guard velocity != 0, !reduced else { return }
        settle = Task { [weak self] in
            guard (try? await Task.sleep(for: .milliseconds(80))) != nil, let self else { return }
            follow(to: pointer, velocity: 0, spots: spots)
        }
    }

    func release(move: @escaping (Row, String) -> Void) {
        guard let row, letGo() else { return }
        let landing = Grip.spot(at: pointer, in: spots).flatMap { $0.accepts ? $0 : nil }
        if reduced {
            withAnimation(Carry.fade) {
                shown = false
            } completion: { [self] in
                finish()
                landing.map { move(row, $0.name) }
            }
        } else if let landing {
            withAnimation(Carry.land) {
                motion = .landing
                place(grip.landing(on: landing))
            } completion: { [self] in
                finish()
                landings[landing.name, default: 0] += 1
                move(row, landing.name)
            }
        } else {
            back()
        }
    }

    func abandon() {
        guard letGo() else { return }
        dropped = true
        if reduced {
            withAnimation(Carry.fade) {
                shown = false
            } completion: { [self] in
                finish()
            }
        } else {
            back()
        }
    }

    func cancel() {
        dropped = false
        guard row != nil, letGo() else { return }
        finish()
    }

    private func back() {
        withAnimation(Carry.back) {
            motion = .returning
            raised = false
            place(Pose(origin: home, angle: 0, scale: 1))
        } completion: { [self] in
            finish()
        }
    }

    private func letGo() -> Bool {
        guard holding else { return false }
        holding = false
        settle?.cancel()
        NSCursor.pop()
        return true
    }

    private func place(_ pose: Pose) {
        origin = pose.origin
        if angle != pose.angle {
            angle = pose.angle
        }
        if scale != pose.scale {
            scale = pose.scale
        }
    }

    private func finish() {
        row = nil
        over = nil
        raised = false
        shown = false
        refused = false
        spots = []
    }
}

struct CarriedRow: View {
    let carry: Carry
    let label: RowLabel
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        let grip = carry.grip
        let shape = RoundedRectangle(cornerRadius: 8)
        label
            .padding(.horizontal, 8)
            .padding(.vertical, 6)
            .frame(width: grip.size.width, height: grip.size.height)
            .background(Color(nsColor: .windowBackgroundColor), in: shape)
            .overlay {
                if contrast == .increased {
                    shape.stroke(.separator)
                }
            }
            .animation(carry.motion.growth) { content in
                content
                    .shadow(color: .black.opacity(carry.raised ? 0.28 : 0), radius: carry.raised ? 12 : 0, y: carry.raised ? 8 : 0)
                    .scaleEffect(carry.scale, anchor: grip.anchor)
            }
            .animation(carry.motion.turn) { $0.rotationEffect(.degrees(carry.angle), anchor: grip.anchor) }
            .animation(carry.motion.travel) { $0.offset(x: carry.origin.x, y: carry.origin.y) }
            .animation(Carry.fade) { $0.opacity(carry.shown ? 1 : 0) }
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onAppear(perform: carry.raise)
    }
}

struct Fade: View {
    let axis: Axis
    let margin: CGFloat

    var body: some View {
        let stack = axis == .horizontal ? AnyLayout(HStackLayout(spacing: 0)) : AnyLayout(VStackLayout(spacing: 0))
        let (start, end): (UnitPoint, UnitPoint) = axis == .horizontal ? (.leading, .trailing) : (.top, .bottom)
        stack {
            LinearGradient(colors: [.clear, .black], startPoint: start, endPoint: end)
                .frame(width: axis == .horizontal ? margin : nil, height: axis == .vertical ? margin : nil)
            Color.black
            LinearGradient(colors: [.black, .clear], startPoint: start, endPoint: end)
                .frame(width: axis == .horizontal ? margin : nil, height: axis == .vertical ? margin : nil)
        }
    }
}

struct CarryWindow: NSViewRepresentable {
    let carry: Carry
    let label: RowLabel?

    func makeNSView(context: Context) -> CarryAnchor {
        CarryAnchor()
    }

    func updateNSView(_ anchor: CarryAnchor, context: Context) {
        let margin = PanelView.margin
        anchor.show(label.map { label in
            AnyView(CarriedRow(carry: carry, label: label)
                .offset(x: margin)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .mask { Fade(axis: .horizontal, margin: margin) }
                .mask { Fade(axis: .vertical, margin: margin) })
        })
    }

    static func dismantleNSView(_ anchor: CarryAnchor, coordinator: ()) {
        anchor.show(nil)
    }
}

final class CarryAnchor: NSView {
    private let float: NSPanel = {
        let float = NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        float.isOpaque = false
        float.backgroundColor = .clear
        float.hasShadow = false
        float.ignoresMouseEvents = true
        float.isReleasedWhenClosed = false
        return float
    }()

    override func hitTest(_ point: NSPoint) -> NSView? {
        nil
    }

    override func setFrameSize(_ size: NSSize) {
        super.setFrameSize(size)
        place()
    }

    override func setFrameOrigin(_ origin: NSPoint) {
        super.setFrameOrigin(origin)
        place()
    }

    func show(_ content: AnyView?) {
        guard let content, let window else {
            float.parent?.removeChildWindow(float)
            float.orderOut(nil)
            float.contentView = nil
            return
        }
        if let host = float.contentView as? NSHostingView<AnyView> {
            host.rootView = content
            return
        }
        let host = NSHostingView(rootView: content)
        host.sizingOptions = []
        float.contentView = host
        float.appearance = window.appearance
        float.level = window.level
        float.collectionBehavior = window.collectionBehavior
        float.alphaValue = 1
        place()
        window.addChildWindow(float, ordered: .above)
    }

    private func place() {
        guard let window, float.contentView != nil else { return }
        let frame = window.convertToScreen(convert(bounds, to: nil))
        let margin = PanelView.margin
        float.setFrame(NSRect(x: frame.minX - margin, y: frame.minY - margin, width: frame.width + 2 * margin, height: frame.height + margin), display: true)
    }
}
