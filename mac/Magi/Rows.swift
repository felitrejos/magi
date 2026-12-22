import AppKit
import SwiftUI

struct SessionList: View {
    let store: Store
    let rows: [Row]
    let place: Place
    let machine: Machine?
    let devices: [String: Device]
    let showsAgent: Bool
    let now: Date
    let frames: Frames
    let carry: Carry
    let proxy: ScrollViewProxy
    @Binding var highlight: String?
    @Binding var order: [String]?
    let open: (Route) -> Void
    let show: (Module) -> Void
    @GestureState private var held = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.accessibilityShowBorders) private var showBorders

    private var scope: String? {
        place.machine
    }

    var body: some View {
        Rows(ids: rows.map(\.id), place: place, frozen: carry.row != nil || store.moving, highlight: $highlight, order: $order) {
            if let scope, let machine {
                Monitor(name: scope, machine: machine, now: now, open: show)
                    .padding(8)
                    .padding(.bottom, 6)
                    .transition(.opacity)
                if !rows.isEmpty {
                    section("Sessions")
                        .transition(.opacity)
                }
            }
            ForEach(rows) { row in
                let transfer = store.transfer(row.id)
                let focused = CardButton.focused(highlight, on: row.id)
                VStack(spacing: 0) {
                    SessionRow(row: row, device: devices[row.machine], showsAgent: showsAgent, highlighted: transfer == nil && focused, usage: scope != nil, now: now, movable: store.movable(row), targets: { store.targets(row) }, open: open) { store.move(row, to: $0) }
                        .opacity(carry.lifts(row) ? 0.4 : 1)
                        .animation(Carry.fade, value: carry.lifts(row))
                        .gesture(lifting(row), isEnabled: store.movable(row))
                    if let transfer {
                        MoveCard(transfer: transfer, highlight: highlight) { store.press($0, on: row.id) }
                            .transition(.opacity)
                    }
                }
                .background {
                    if transfer != nil {
                        let shape = ConcentricRectangle(corners: .concentric(minimum: 8), isUniform: true)
                        shape
                            .fill(focused ? AnyShapeStyle(.quaternary) : AnyShapeStyle(.quinary))
                            .overlay {
                                if contrast == .increased || showBorders {
                                    shape.stroke(.separator)
                                }
                            }
                    }
                }
                .animation(reduceMotion ? nil : .snappy(duration: 0.35), value: transfer?.stage)
                .onChange(of: transfer?.stage) { _, stage in
                    switch stage {
                    case .checking, .confirm:
                        withAnimation(reduceMotion ? nil : .snappy(duration: 0.35)) {
                            proxy.scrollTo(row.id)
                        }
                    default:
                        break
                    }
                }
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { frames.byID[row.id] = $0 }
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(Carry.space)) } action: { frames.rows[row.id] = $0 }
                .onDisappear {
                    frames.byID[row.id] = nil
                    frames.rows[row.id] = nil
                    if carry.row?.id == row.id {
                        carry.cancel()
                    }
                }
                .id(row.id)
                .transition(.blurReplace)
                .highlights(row.id, in: $highlight)
            }
        }
        .onChange(of: held) {
            if !held {
                carry.cancel()
            }
        }
        .onDisappear(perform: carry.cancel)
    }

    private func lifting(_ row: Row) -> some Gesture {
        DragGesture(minimumDistance: 3, coordinateSpace: .named(Carry.space))
            .updating($held) { _, held, _ in held = true }
            .onChanged { value in
                if carry.row == nil, let frame = frames.rows[row.id] {
                    carry.lift(row, grip: Grip(grab: CGPoint(x: value.startLocation.x - frame.minX, y: value.startLocation.y - frame.minY), size: frame.size, pill: CarriedRow.pill(for: row)), home: frame.origin, reduced: reduceMotion)
                }
                guard carry.row?.id == row.id else { return }
                carry.follow(to: value.location, spots: spots(for: row))
            }
            .onEnded { _ in
                guard carry.row?.id == row.id else { return }
                carry.release { store.move($0, to: $1) }
            }
    }

    private func spots(for row: Row) -> [Spot] {
        frames.tiles.map { Spot(name: $0.key, frame: $0.value, accepts: store.refusal(row, to: $0.key) == nil) }
    }
}

final class Frames {
    var byID: [String: CGRect] = [:]
    var rows: [String: CGRect] = [:]
    var tiles: [String: CGRect] = [:]
}

struct Rows<Content: View>: View {
    let ids: [String]
    let place: Place
    var frozen = false
    @Binding var highlight: String?
    @Binding var order: [String]?
    @ViewBuilder let content: Content
    @State private var hovering = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                content
            }
            .padding(.horizontal, 8)
            .padding(.bottom, 8)
            .transaction(value: ids) { [reduceMotion] in $0.animation = $0.animation ?? (reduceMotion ? nil : .snappy(duration: 0.35)) }
            .transaction(value: highlight) { $0.animation = $0.animation ?? .easeOut(duration: 0.15) }
        }
        .scrollIndicators(.never)
        .scrollBounceBehavior(.basedOnSize)
        .scrollEdgeEffectStyle(.hard, for: .bottom)
        .onHover { hovering = $0 }
        .task(id: hovering || highlight != nil || frozen ? place : nil) {
            guard !hovering, highlight == nil, !frozen else { return order = ids }
            guard (try? await Task.sleep(for: .seconds(1))) != nil else { return }
            order = nil
        }
    }
}

struct Pages: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) -> CGSize {
        subviews.filter { !$0[Leaving.self] }.map { $0.sizeThatFits(proposal) }.reduce(.zero) { CGSize(width: max($0.width, $1.width), height: max($0.height, $1.height)) }
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) {
        for subview in subviews {
            subview.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
        }
    }
}

struct Leaving: LayoutValueKey {
    static let defaultValue = false
}

struct Push: Transition {
    let edge: Edge
    let reduced: Bool

    func body(content: Content, phase: TransitionPhase) -> some View {
        content
            .offset(x: reduced || phase.isIdentity ? 0 : edge == .leading ? -PanelView.width : PanelView.width)
            .opacity(reduced && !phase.isIdentity ? 0 : 1)
            .layoutValue(key: Leaving.self, value: phase == .didDisappear)
    }
}

struct SessionRow: View {
    let row: Row
    let device: Device?
    let showsAgent: Bool
    let highlighted: Bool
    let usage: Bool
    let now: Date
    let movable: Bool
    let targets: () -> [Target]
    let open: (Route) -> Void
    let move: (String) -> Void

    var body: some View {
        RowLabel(row: row, device: device, showsAgent: showsAgent, usage: usage, now: now)
            .choice(row.route, highlighted: highlighted, height: 44, label: accessibility, open: open)
            .accessibilityActions {
                if movable {
                    ForEach(targets().filter { $0.refusal == nil }) { target in
                        Button("Move to \(target.name)") { move(target.name) }
                    }
                }
            }
            .contextMenu {
                if movable {
                    Menu("Move to") {
                        ForEach(targets()) { target in
                            Button {
                                move(target.name)
                            } label: {
                                Text(target.name)
                                if let refusal = target.refusal {
                                    Text(refusal.reason)
                                }
                            }
                            .disabled(target.refusal != nil)
                        }
                    }
                }
            }
    }

    private var accessibility: String {
        let state: String? = switch row.session.state {
        case .waiting: "waiting on you"
        case .busy: "working"
        case .idle: "idle"
        case let .other(state): state.isEmpty ? nil : state
        }
        let detail = if usage, row.session.showsUsage {
            "CPU \(row.session.cpu)%, memory \(amount(megabytes: row.session.memoryMB))"
        } else {
            row.elapsed(now: now).map { "for \($0)" }
        }
        return [row.session.title, showsAgent ? row.session.product : nil, state, "\(row.session.folderName) on \(row.machine)", detail].compactMap(\.self).joined(separator: ", ")
    }
}

struct RowLabel: View {
    static let spacing: CGFloat = 10

    let row: Row
    let device: Device?
    let showsAgent: Bool
    let usage: Bool
    let now: Date
    var compact = false

    private var agent: Agent? {
        showsAgent ? row.session.agent : nil
    }

    private var place: some View {
        HStack(alignment: .firstTextBaseline, spacing: 4) {
            if device != nil || agent != nil {
                HStack(alignment: .firstTextBaseline, spacing: 2) {
                    if let device {
                        Image(systemName: device.symbol)
                            .imageScale(.small)
                            .foregroundStyle(device.tint)
                            .frame(width: 15)
                    }
                    if let agent {
                        Image(agent.mark)
                    }
                }
                Text("\u{00B7}")
            }
            Text(row.session.folderName)
        }
        .font(.subheadline)
        .foregroundStyle(.secondary)
    }

    var body: some View {
        let elapsed = row.elapsed(now: now)
        return HStack(spacing: Self.spacing) {
            StateSymbol(state: row.session.state)
            VStack(alignment: .leading, spacing: 1) {
                Text(row.session.title)
                    .font(.body.weight(row.waiting ? .semibold : .regular))
                    .truncationMode(.tail)
                if !compact {
                    place
                }
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .frame(maxWidth: .infinity, alignment: .leading)
            if !compact {
                HStack(spacing: 6) {
                    if usage, row.session.showsUsage {
                        Usage(cpu: row.session.cpu, memoryMB: row.session.memoryMB, history: row.session.cpuHistory, now: now)
                    } else {
                        Text(elapsed ?? "now")
                            .contentTransition(.opacity)
                            .animation(.easeOut(duration: 0.2), value: elapsed)
                            .font(.subheadline)
                            .monospacedDigit()
                            .foregroundStyle(.secondary)
                    }
                    ZStack {
                        if let route = row.route {
                            HostIcon(host: route.host)
                        }
                    }
                    .frame(width: HostIcon.side)
                }
                .transition(.opacity)
            }
        }
    }
}

extension Agent {
    var mark: ImageResource {
        switch self {
        case .claude: .agentClaude
        case .codex: .agentOpenai
        case .agy: .agentAntigravity
        }
    }
}

extension Row {
    var waiting: Bool {
        session.state == .waiting
    }

    func elapsed(now: Date) -> String? {
        guard let since = session.since, now.timeIntervalSince(since) >= 60 else { return nil }
        return span(now.timeIntervalSince(since))
    }
}

extension View {
    func highlights(_ id: String, in highlight: Binding<String?>, when selectable: Bool = true) -> some View {
        onHover { inside in
            if inside, selectable {
                highlight.wrappedValue = id
            } else if highlight.wrappedValue == id {
                highlight.wrappedValue = nil
            }
        }
    }

    func choice(_ route: Route?, highlighted: Bool, height: CGFloat, label: String, value: String = "", open: @escaping (Route) -> Void) -> some View {
        padding(.horizontal, 8)
            .padding(.vertical, 6)
            .frame(minHeight: height)
            .background {
                if highlighted {
                    ConcentricRectangle(corners: .concentric(minimum: 8), isUniform: true)
                        .fill(.quaternary)
                }
            }
            .contentShape(.rect)
            .onTapGesture {
                route.map(open)
            }
            .help(route.map { "Open in \($0.host.name)" } ?? "")
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(label)
            .accessibilityValue(value)
            .accessibilityAddTraits(route == nil ? [] : .isButton)
            .accessibilityActions {
                if let route {
                    Button("Open in \(route.host.name)") { open(route) }
                }
            }
    }
}

struct HostIcon: View {
    static let side: CGFloat = 16

    let host: Host

    var body: some View {
        icon
            .frame(width: Self.side, height: Self.side)
            .accessibilityHidden(true)
    }

    @ViewBuilder private var icon: some View {
        if let bundle = host.bundle, let image = Apps.badge(bundle) {
            Image(decorative: image, scale: 2)
                .resizable()
                .interpolation(.high)
        } else {
            Image(systemName: host.symbol)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.secondary)
        }
    }
}

struct StateSymbol: View {
    static let side: CGFloat = 22

    let state: Session.Status
    @State private var arrivals = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorSchemeContrast) private var contrast

    private var symbol: String {
        switch state {
        case .waiting: "hand.raised.fill"
        case .busy: "progress.indicator"
        case .idle, .other: "circle"
        }
    }

    private var color: Color? {
        switch state {
        case .waiting: .orange
        case .busy: .blue
        case .idle, .other: nil
        }
    }

    private var spins: Bool {
        state == .busy && !reduceMotion
    }

    var body: some View {
        Image(systemName: symbol)
            .symbolRenderingMode(.hierarchical)
            .foregroundStyle(color.map(AnyShapeStyle.init) ?? AnyShapeStyle(.tertiary))
            .font(.system(size: 11, weight: .semibold))
            .contentTransition(reduceMotion ? .opacity : .symbolEffect(.replace.magic(fallback: .downUp.byLayer)))
            .symbolEffect(.bounce.up.byLayer, options: .nonRepeating, value: arrivals)
            .opacity(spins ? 0 : 1)
            .overlay {
                if spins {
                    Spinner()
                        .frame(width: 13, height: 13)
                        .transition(.opacity)
                }
            }
            .frame(width: Self.side, height: Self.side)
            .background((color ?? .clear).opacity(contrast == .increased ? 0.32 : 0.18), in: .circle)
            .overlay {
                if contrast == .increased, let color {
                    Circle().strokeBorder(color)
                }
            }
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .smooth(duration: 0.3), value: state)
            .onChange(of: state) {
                if state == .waiting, !reduceMotion {
                    arrivals += 1
                }
            }
            .accessibilityHidden(true)
    }
}

struct Spinner: NSViewRepresentable {
    func makeNSView(context: Context) -> SpinnerView {
        SpinnerView()
    }

    func updateNSView(_ view: SpinnerView, context: Context) {}
}

final class SpinnerView: NSView {
    private let spokes = CAReplicatorLayer()
    private let spoke = CALayer()

    init() {
        super.init(frame: .zero)
        wantsLayer = true
        spokes.instanceCount = 8
        spokes.instanceTransform = CATransform3DMakeRotation(-.pi / 4, 0, 0, 1)
        spokes.instanceDelay = 0.1
        spoke.cornerRadius = 0.8
        let fade = CABasicAnimation(keyPath: "opacity")
        fade.fromValue = 1
        fade.toValue = 0.25
        fade.duration = 0.8
        fade.repeatCount = .infinity
        spoke.add(fade, forKey: "fade")
        spokes.addSublayer(spoke)
        layer?.addSublayer(spokes)
    }

    required init?(coder: NSCoder) {
        nil
    }

    override func layout() {
        super.layout()
        spokes.frame = bounds
        spoke.frame = CGRect(x: bounds.midX - 0.8, y: bounds.maxY - 4.2, width: 1.6, height: 4.2)
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        effectiveAppearance.performAsCurrentDrawingAppearance {
            spoke.backgroundColor = NSColor.systemBlue.cgColor
        }
    }
}
