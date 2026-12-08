import AppKit
import SwiftUI

struct PanelView: View {
    static let radius: CGFloat = 16
    static let width: CGFloat = 360
    static let margin: CGFloat = 48
    static let outline: CGFloat = 1

    let store: Store
    let height: CGFloat
    let moveKey: MoveKey
    let close: () -> Void
    @State private var place = Place()
    @State private var highlight: String?
    @State private var order: [String]?
    @State private var shown = false
    @State private var carry = Carry()
    @State private var frames = Frames()
    @FocusState private var focused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var names: [String] {
        store.machines.keys.sorted()
    }

    private var scope: String? {
        place.machine
    }

    private var rows: [Row] {
        store.rows.filter { scope == nil || $0.machine == scope }.ordered(keeping: order)
    }

    private var rowDevices: [String: Device] {
        scope == nil && names.count > 1 ? store.machines.devices : [:]
    }

    private var showsAgents: Bool {
        store.showsAgents
    }

    private var inset: CGFloat {
        names.count == 1 ? 158 : 0
    }

    private var detail: Detail? {
        guard let scope, let module = place.module else { return nil }
        return store.machines[scope]?.detail(module, on: scope)
    }

    private func choices(_ entries: [Entry]) -> [(id: String, act: (() -> Void)?)] {
        guard !entries.isEmpty else {
            return rows.flatMap { row in
                guard let transfer = store.transfer(row.id) else { return [(row.id, row.route.map { route in { open(route) } })] }
                let moves: (() -> Void)? = transfer.stage.isConfirm ? { store.confirm(row.id) } : nil
                return [(row.id, moves)] + transfer.buttons.map { button in
                    (button.id(on: row.id), {
                        store.press(button, on: row.id)
                        highlight = row.id
                    })
                }
            }
        }
        return entries.compactMap { entry in entry.row?.route.map { route in (entry.id, { open(route) }) } }
    }

    private var carded: Row? {
        rows.first { CardButton.focused(highlight, on: $0.id) }
    }

    private func escape() {
        guard carry.row == nil else { return carry.abandon() }
        guard let row = carded, store.transfer(row.id)?.buttons.isEmpty == false else { return back() }
        store.cancel(row.id)
        highlight = row.id
    }

    private func showMoves() -> Bool {
        guard let row = rows.first(where: { $0.id == highlight }), store.movable(row), let frame = frames.byID[row.id] else { return false }
        MoveMenu.show(store.targets(row), below: frame) { store.move(row, to: $0) }
        return true
    }

    private var status: String {
        if let scope { return scope }
        if store.machines.isEmpty { return "magi isn't set up here" }
        let waiting = store.rows.count { $0.session.state == "waiting" }
        if waiting > 0 { return "\(waiting) waiting on you" }
        if store.answering.isEmpty { return "No machine is answering" }
        let busy = store.rows.count { $0.session.state == "busy" }
        return busy > 0 ? "\(busy) working" : "All quiet"
    }

    var body: some View {
        let detail = detail
        let entries = detail?.entries.ordered(keeping: order) ?? []
        ScrollViewReader { proxy in
            Cap(height: height) {
                TimelineView(.everyMinute) { context in
                    VStack(spacing: 0) {
                        Pages {
                            if let scope, let detail {
                                DetailPage(name: scope, detail: detail, entries: entries, place: place, inset: inset, highlight: $highlight, order: $order, open: open, back: back)
                                    .transition(Push(edge: .trailing, reduced: reduceMotion))
                            } else {
                                VStack(spacing: 0) {
                                    header(now: context.date)
                                    if store.machines.isEmpty {
                                        Text("Ask Claude Code or Codex:\n\(said("set up magi with my homelab"))\nYour machines and sessions will show up here.")
                                            .font(.callout)
                                            .foregroundStyle(.secondary)
                                            .padding([.horizontal, .bottom], 16)
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                    } else if !rows.isEmpty || scope != nil {
                                        SessionList(store: store, rows: rows, place: place, machine: scope.flatMap { store.machines[$0] }, devices: rowDevices, showsAgent: showsAgents, now: context.date, frames: frames, carry: carry, proxy: proxy, highlight: $highlight, order: $order, open: open) { place.module = $0 }
                                    }
                                }
                                .transition(Push(edge: .leading, reduced: reduceMotion))
                            }
                        }
                        .clipShape(ConcentricRectangle())
                        .overlay(alignment: .topTrailing) {
                            if names.count == 1, let name = names.first, let machine = store.machines[name] {
                                tile(name, machine, now: context.date)
                                    .frame(width: 150)
                                    .padding(.trailing, 16)
                                    .padding(.top, scope == nil ? 0 : 4)
                            }
                        }
                        if names.count > 1 {
                            strip(now: context.date)
                        }
                    }
                    .coordinateSpace(.named(Carry.space))
                    .background {
                        CarryWindow(carry: carry, label: carry.row.map { RowLabel(row: $0, device: rowDevices[$0.machine], showsAgent: showsAgents, usage: scope != nil, now: context.date) })
                    }
                }
                .frame(width: PanelView.width)
                .scaleEffect(shown || reduceMotion ? 1 : 0.96, anchor: .top)
                .blur(radius: shown || reduceMotion ? 0 : 6)
                .opacity(shown ? 1 : 0)
                .containerShape(.rect(cornerRadius: PanelView.radius))
                .glassEffect(.regular, in: .rect(cornerRadius: PanelView.radius))
                .shadow(color: .black.opacity(0.18), radius: 12, y: 6)
                .mask(TopFade())
            }
            .frame(maxHeight: .infinity, alignment: .top)
            .animation(reduceMotion ? .easeOut(duration: 0.2) : .smooth(duration: 0.4), value: place.module == nil)
            .animation(reduceMotion ? nil : .smooth(duration: 0.4), value: place)
            .onChange(of: place) { highlight = nil }
            .onChange(of: detail == nil) { place = place.settled(in: store.machines) }
            .focusable()
            .focusEffectDisabled()
            .focused($focused)
            .onDisappear { moveKey.show = { false } }
            .onAppear {
                moveKey.show = showMoves
                focused = true
                withAnimation(reduceMotion ? .easeOut(duration: 0.15) : .spring(duration: 0.3, bounce: 0.15)) {
                    shown = true
                }
            }
            .onMoveCommand { move($0, choices(entries), proxy) }
            .onKeyPress(.return) {
                guard let act = choices(entries).first(where: { $0.id == highlight })?.act else { return .ignored }
                act()
                return .handled
            }
            .onExitCommand(perform: escape)
        }
    }

    private func header(now: Date) -> some View {
        Heading(inset: inset) {
            Text(status)
                .contentTransition(.opacity)
                .transaction(value: status) { $0.animation = $0.animation ?? .snappy(duration: 0.35) }
        } caption: {
            if let scope, let machine = store.machines[scope] {
                ScopeCaption(machine: machine, answers: store.answering.contains(scope), now: now)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, scope == nil ? 0 : 4)
    }

    private func back() {
        guard let back = place.back else { return close() }
        place = back
    }

    private func strip(now: Date) -> some View {
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 6), count: min(names.count, 3)), spacing: 6) {
            ForEach(names, id: \.self) { name in
                if let machine = store.machines[name] {
                    tile(name, machine, now: now)
                }
            }
        }
        .padding(8)
    }

    private func tile(_ name: String, _ machine: Machine, now: Date) -> some View {
        Button {
            withAnimation(reduceMotion ? nil : .smooth(duration: 0.4)) {
                place.show(scope == name ? nil : name, in: store.machines)
            }
        } label: {
            Tile(name: name, machine: machine, device: store.machines.device(of: name, machine), answers: store.answering.contains(name), selected: scope == name, refusal: carry.row.flatMap { store.refusal($0, to: name) }, targeted: carry.over == name, landings: carry.landings[name, default: 0], now: now)
        }
        .buttonStyle(Press())
        .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(Carry.space)) } action: { frames.tiles[name] = $0 }
        .onDisappear { frames.tiles[name] = nil }
    }

    private func open(_ route: Route) {
        Opener.open(route)
        close()
    }

    private func move(_ direction: MoveCommandDirection, _ choices: [(id: String, act: (() -> Void)?)], _ proxy: ScrollViewProxy) {
        if direction == .left || direction == .right {
            let index = scope.flatMap(names.firstIndex(of:))
            let next = direction == .right ? (index ?? -1) + 1 : (index ?? names.count) - 1
            place.show(names.indices.contains(next) ? names[next] : nil, in: store.machines)
            return
        }
        let ids = choices.map(\.id)
        let current = highlight.flatMap(ids.firstIndex(of:))
        let next = if direction == .down { (current ?? -1) + 1 } else { (current ?? ids.count) - 1 }
        if ids.indices.contains(next) {
            highlight = ids[next]
            proxy.scrollTo(ids[next])
        }
    }
}

struct Place: Hashable {
    var machine: String?
    var module: Module?

    mutating func show(_ name: String?, in machines: [String: Machine]) {
        machine = name
        self = settled(in: machines)
    }

    func settled(in machines: [String: Machine]) -> Place {
        guard let module, let machine, machines[machine]?.hasDetail(module) == true else { return Place(machine: machine) }
        return self
    }

    var back: Place? {
        if module != nil { return Place(machine: machine) }
        return machine == nil ? nil : Place()
    }
}

struct Heading<Title: View, Caption: View>: View {
    let inset: CGFloat
    @ViewBuilder let title: Title
    @ViewBuilder let caption: Caption

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            title
                .font(.title3.weight(.semibold))
            caption
                .font(.subheadline)
                .monospacedDigit()
                .foregroundStyle(.secondary)
        }
        .padding(.trailing, inset)
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
    }
}

struct Cap: Layout {
    let height: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) -> CGSize {
        let ideal = subviews[0].sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return ideal.height > height ? subviews[0].sizeThatFits(ProposedViewSize(width: proposal.width, height: height)) : ideal
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) {
        subviews[0].place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
}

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
                    carry.lift(row, grip: Grip(grab: CGPoint(x: value.startLocation.x - frame.minX, y: value.startLocation.y - frame.minY), size: frame.size), home: frame.origin, reduced: reduceMotion)
                }
                guard carry.row?.id == row.id else { return }
                carry.follow(to: value.location, velocity: value.velocity.width, spots: spots(for: row))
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
        let state = switch row.session.state {
        case "waiting": "waiting on you"
        case "busy": "working"
        default: row.session.state
        }
        let detail = if usage, row.session.showsUsage {
            "CPU \(row.session.cpu)%, memory \(amount(megabytes: row.session.memoryMB))"
        } else {
            row.elapsed(now: now).map { "for \($0)" }
        }
        return [row.session.title, showsAgent ? row.session.agentName : nil, state, "\(row.session.folderName) on \(row.machine)", detail].compactMap(\.self).joined(separator: ", ")
    }
}

struct RowLabel: View {
    let row: Row
    let device: Device?
    let showsAgent: Bool
    let usage: Bool
    let now: Date

    private static let widest = [59 * 60, 23 * 3600, 99 * 86_400].map { span(TimeInterval($0)) }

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
        let route = row.route
        let elapsed = row.elapsed(now: now)
        return HStack(alignment: .firstTextBaseline, spacing: 10) {
            StateSymbol(state: row.session.state)
            VStack(alignment: .leading, spacing: 1) {
                Text(row.session.title)
                    .font(.body.weight(row.waiting ? .semibold : .regular))
                    .truncationMode(.tail)
                place
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: 6) {
                if let route {
                    HostIcon(host: route.host)
                }
                if usage, row.session.showsUsage {
                    Usage(cpu: row.session.cpu, memoryMB: row.session.memoryMB, history: row.session.cpuHistory, now: now)
                } else {
                    ZStack(alignment: .trailing) {
                        ForEach(Self.widest, id: \.self) { Text($0).hidden() }
                        Text(elapsed ?? "now")
                            .contentTransition(.opacity)
                            .animation(.easeOut(duration: 0.2), value: elapsed)
                    }
                    .font(.subheadline)
                    .monospacedDigit()
                    .foregroundStyle(.secondary)
                    .frame(minWidth: usage ? Usage.width : nil, alignment: .trailing)
                }
            }
        }
    }
}

extension Agent {
    var mark: ImageResource {
        switch self {
        case .claude: .agentClaude
        case .codex: .agentOpenai
        }
    }
}

extension Row {
    var waiting: Bool {
        session.state == "waiting"
    }

    func elapsed(now: Date) -> String? {
        guard let since = session.since, now.timeIntervalSince(since) >= 60 else { return nil }
        return span(now.timeIntervalSince(since))
    }
}

@MainActor func section(_ title: String, scale: String? = nil) -> some View {
    HStack(alignment: .firstTextBaseline) {
        Text(title)
            .font(.footnote.weight(.semibold))
            .accessibilityAddTraits(.isHeader)
        Spacer(minLength: 8)
        if let scale {
            Text(scale)
                .font(.footnote)
        }
    }
    .foregroundStyle(.secondary)
    .padding(.horizontal, 8)
    .padding(.bottom, 2)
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
    let host: Host

    var body: some View {
        icon
            .frame(width: 16, height: 16)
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
    let state: String
    @State private var arrivals = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.colorSchemeContrast) private var contrast

    private var symbol: String {
        switch state {
        case "waiting": "hand.raised.fill"
        case "busy": "progress.indicator"
        default: "circle"
        }
    }

    private var color: Color? {
        switch state {
        case "waiting": .orange
        case "busy": .blue
        default: nil
        }
    }

    private var spins: Bool {
        state == "busy" && !reduceMotion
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
            .frame(width: 22, height: 22)
            .background((color ?? .clear).opacity(contrast == .increased ? 0.32 : 0.18), in: .circle)
            .overlay {
                if contrast == .increased, let color {
                    Circle().strokeBorder(color)
                }
            }
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .smooth(duration: 0.3), value: state)
            .onChange(of: state) {
                if state == "waiting", !reduceMotion {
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

struct Press: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed && !reduceMotion ? 0.97 : 1)
            .opacity(configuration.isPressed && reduceMotion ? 0.7 : 1)
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .spring(duration: 0.2, bounce: 0.3), value: configuration.isPressed)
    }
}

struct Tile: View {
    let name: String
    let machine: Machine
    let device: Device
    let answers: Bool
    let selected: Bool
    let refusal: Refusal?
    let targeted: Bool
    let landings: Int
    let now: Date
    @State private var hovered = false
    @Environment(\.colorSchemeContrast) private var contrast
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityShowBorders) private var showBorders
    @AppStorage(Defaults.modules) private var modules = Modules.defaults

    private var caption: (text: String, health: Health)? {
        if let alert = machine.alert(modules.enabled), let word = alert.alert {
            return (word, alert.health)
        }
        return machine.measures(modules.enabled).first.map { ($0.headline, $0.health) }
    }

    private var heading: some View {
        HStack(spacing: 4) {
            Image(systemName: device.symbol)
                .font(.system(size: 10))
                .foregroundStyle(device.tint)
            Text(name)
                .font(.subheadline.weight(.semibold))
                .truncationMode(.middle)
            if let battery = machine.battery, battery.onBattery {
                Image(systemName: "battery.\(battery.percent / 25 * 25)percent")
                    .font(.system(size: 9))
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 2)
            Image(systemName: "chevron.right")
                .font(.system(size: 9, weight: .semibold))
                .foregroundStyle(selected || hovered ? HierarchicalShapeStyle.secondary : .tertiary)
                .rotationEffect(.degrees(selected ? -90 : 0))
        }
    }

    @ViewBuilder private var summary: some View {
        if let refusal {
            Text(refusal.caption)
                .font(.footnote)
                .foregroundStyle(.secondary)
        } else if answers {
            if let caption {
                HStack(spacing: 5) {
                    Circle()
                        .fill(caption.health.color)
                        .frame(width: 6, height: 6)
                    Text(caption.text)
                        .font(.footnote)
                        .monospacedDigit()
                        .foregroundStyle(caption.health == .fine ? AnyShapeStyle(.secondary) : AnyShapeStyle(caption.health.color))
                        .contentTransition(.opacity)
                }
                .animation(.easeOut(duration: 0.2), value: caption.text)
            }
        } else {
            ViewThatFits {
                Text(machine.quiet(now: now))
                Text("not answering")
            }
            .font(.footnote)
            .foregroundStyle(.secondary)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            heading
            summary
        }
        .opacity(refusal == nil ? 1 : contrast == .increased ? 0.6 : 0.4)
        .lineLimit(1)
        .padding(.horizontal, 8)
        .frame(height: 44)
        .background { plate }
        .opacity(answers || refusal != nil ? 1 : 0.6)
        .scaleEffect(targeted && !reduceMotion ? 1.04 : 1)
        .animation(.easeOut(duration: 0.15), value: hovered)
        .animation(Carry.highlight, value: targeted)
        .animation(.easeOut(duration: 0.15), value: refusal)
        .keyframeAnimator(initialValue: 1.0, trigger: landings) { content, scale in
            content.scaleEffect(scale)
        } keyframes: { _ in
            SpringKeyframe(1.0, spring: Carry.bounce, startVelocity: Carry.bounceVelocity)
        }
        .contentShape(.rect)
        .onHover { hovered = $0 }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(label)
        .accessibilityHint(selected ? "Shows all sessions" : "Shows details")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var label: String {
        [name, refusal?.reason ?? (answers ? caption?.text : machine.quiet(now: now))].compactMap(\.self).joined(separator: ", ")
    }

    private var plate: some View {
        let shape = ConcentricRectangle(corners: .concentric(minimum: 8), isUniform: true)
        return shape
            .fill(selected || hovered ? AnyShapeStyle(.tertiary) : AnyShapeStyle(.quaternary))
            .overlay {
                if selected || contrast == .increased || showBorders {
                    shape.stroke(.separator)
                }
            }
            .overlay {
                shape
                    .fill(.tint.opacity(contrast == .increased ? 0.28 : 0.16))
                    .overlay {
                        shape.stroke(.tint, lineWidth: 2)
                            .padding(1)
                    }
                    .shadow(color: .accentColor.opacity(0.28), radius: 9, y: 3)
                    .opacity(targeted ? 1 : 0)
            }
    }
}

func said(_ prompt: String) -> String {
    "\u{201C}\(prompt.replacing(" ", with: "\u{00A0}"))\u{201D}"
}

func span(_ seconds: TimeInterval) -> String {
    Duration.seconds(max(seconds, 60)).formatted(.units(allowed: [.days, .hours, .minutes], width: .narrow, maximumUnitCount: 1))
}

extension Machine {
    func quiet(now: Date) -> String {
        guard let heard else { return "not answering" }
        return "not answering for \(span(now.timeIntervalSince(heard)))"
    }

    var deviceSymbol: String {
        if battery != nil { return "macbook" }
        return remote == nil ? "desktopcomputer" : "server.rack"
    }
}

struct Device: Equatable {
    let symbol: String
    let shade: Int?

    var tint: AnyShapeStyle {
        guard let shade else { return AnyShapeStyle(.secondary) }
        return AnyShapeStyle([Color.purple, .indigo, .teal, .brown][shade % 4])
    }
}

extension [String: Machine] {
    var devices: [String: Device] {
        [String: Device](uniqueKeysWithValues: map { ($0.key, device(of: $0.key, $0.value)) })
    }

    func device(of name: String, _ machine: Machine) -> Device {
        let peers = filter { $0.value.deviceSymbol == machine.deviceSymbol }.keys.sorted()
        return Device(symbol: machine.deviceSymbol, shade: peers.count > 1 ? peers.firstIndex(of: name) : nil)
    }
}

struct TopFade: View {
    var body: some View {
        ZStack {
            VStack(spacing: 0) {
                LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom)
                    .frame(height: PanelView.margin)
                Color.black
            }
            .padding([.horizontal, .bottom], -PanelView.margin)
            RoundedRectangle(cornerRadius: PanelView.radius + PanelView.outline)
                .padding(-PanelView.outline)
        }
    }
}
