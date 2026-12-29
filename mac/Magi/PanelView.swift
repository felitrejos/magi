import Sprue
import SwiftUI

struct PanelView: View {
    static let radius: CGFloat = 24
    static let gap: CGFloat = 8
    static let inset: CGFloat = 16
    static let width: CGFloat = 360
    static let margin: CGFloat = 48
    private static let settle = Animation.smooth(duration: 0.4)
    private static let columns = 3
    private static let headerGap: CGFloat = 12
    private static let headerHeight = inset + DeviceIcon.side + headerGap

    static func height(on screen: NSScreen) -> CGFloat {
        min(620, screen.visibleFrame.height * 0.7)
    }

    static func frame(under item: NSRect, on screen: NSScreen) -> NSRect {
        let height = height(on: screen), x = min(item.minX, screen.visibleFrame.maxX - width - gap) - margin
        return NSRect(x: x, y: item.minY - gap - height - margin, width: width + 2 * margin, height: height + 2 * margin)
    }

    let store: Store
    let height: CGFloat
    let input: PanelInput
    let close: () -> Void
    @State private var place = Place()
    @State private var lastDetail = Place()
    @State private var highlight: String?
    @State private var order: [Place: [String]] = [:]
    @State private var shown = false
    @State private var carry = Carry()
    @State private var swipe = Swipe(width: PanelView.width, settle: PanelView.settle)
    @State private var frames = Frames()
    @FocusState private var focused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var names: [String] {
        store.machines.keys.sorted()
    }

    private var scope: String? {
        place.machine
    }

    private var page: Page {
        scope == nil ? .list : .machine
    }

    private var rows: [Row] {
        store.rows.filter { scope == nil || $0.machine == scope }.ordered(keeping: order[place])
    }

    private var rowDevices: [String: Device] {
        scope == nil && names.count > 1 ? store.machines.devices : [:]
    }

    private var stripHeight: CGFloat {
        CGFloat((names.count + Self.columns - 1) / Self.columns) * (Tile.height + Self.gap)
    }

    private var showsAgents: Bool {
        store.showsAgents
    }

    private func detail(at place: Place) -> Detail? {
        guard let name = place.machine, let module = place.module else { return nil }
        return store.machines[name]?.detail(module, on: name)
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
        guard let row = rows.first(where: { $0.id == highlight }), store.movable(row), let frame = frames.global[page]?[row.id] else { return false }
        MoveMenu.show(store.targets(row), below: frame) { store.move(row, to: $0) }
        return true
    }

    private var status: String {
        scope ?? store.status
    }

    var body: some View {
        let detail = detail(at: place)
        let entries = detail?.entries.ordered(keeping: order[place]) ?? []
        ScrollViewReader { proxy in
            Cap(height: height) {
                TimelineView(.everyMinute) { context in
                    VStack(spacing: PanelView.gap) {
                        pages(detail, entries, now: context.date, proxy: proxy)
                            .clipShape(ConcentricRectangle())
                            .containerShape(.rect(cornerRadius: PanelView.radius))
                            .glassEffect(.regular, in: .rect(cornerRadius: PanelView.radius))
                        if !names.isEmpty {
                            strip(now: context.date)
                        }
                    }
                    .coordinateSpace(.named(Carry.space))
                    .background {
                        Haze()
                        Color.black.opacity(0.01)
                        CarryWindow(carry: carry, label: carry.row.map { RowLabel(row: $0, device: rowDevices[$0.machine], showsAgent: showsAgents, usage: scope != nil, now: context.date) })
                    }
                }
                .frame(width: PanelView.width)
                .scaleEffect(shown || reduceMotion ? 1 : 0.96, anchor: .top)
                .blur(radius: shown || reduceMotion ? 0 : 6)
                .opacity(shown ? 1 : 0)
            }
            .frame(maxHeight: .infinity, alignment: .top)
            .animation(reduceMotion ? .easeOut(duration: 0.2) : Self.settle, value: place.module == nil)
            .animation(reduceMotion ? nil : Self.settle, value: place)
            .animation(reduceMotion ? nil : .snappy(duration: 0.35), value: rows.map { store.transfer($0.id)?.stage })
            .animation(reduceMotion ? nil : .snappy(duration: 0.35), value: rows.map { store.transfer($0.id)?.withdrawing })
            .onChange(of: place) {
                highlight = nil
                order = [:]
                if place.module != nil {
                    lastDetail = place
                }
            }
            .onChange(of: detail == nil) { place = place.settled(in: store.machines) }
            .focusable()
            .focusEffectDisabled()
            .focused($focused)
            .onDisappear(perform: input.release)
            .onAppear {
                input.move = showMoves
                input.guide = Guide(show: { place.show($0, in: store.machines) }, carry: carry, frames: frames)
                input.scroll = { swipe.follow($0, canGoBack: place.module != nil, goBack: back) }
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

    private func pages(_ detail: Detail?, _ entries: [Entry], now: Date, proxy: ScrollViewProxy) -> some View {
        Pages(swiped: detail == nil ? 1 : swipe.progress ?? 0, reduced: reduceMotion) {
            Front(page: page) {
                overview(now: now, proxy: proxy, covered: detail != nil)
                    .id(page)
                    .layoutValue(key: Page.self, value: page)
                    .transition(.turn(reduced: reduceMotion))
            }
        } detail: {
            let place = detail == nil ? lastDetail : place
            if let name = place.machine, let content = detail ?? self.detail(at: place) {
                DetailPage(name: name, detail: content, entries: detail == nil ? content.entries : entries, place: place, highlight: detail == nil ? .constant(nil) : $highlight, order: detail == nil ? .constant(nil) : $order[place], open: open)
                    .allowsHitTesting(detail != nil)
                    .accessibilityHidden(detail == nil)
            }
        }
        .overlay(alignment: .topLeading) {
            if let scope, let machine = store.machines[scope] {
                DeviceIcon(name: scope, device: store.machines.device(of: scope, machine), goesBack: detail != nil, back: back)
                    .padding([.leading, .top], PanelView.inset)
                    .transition(.turn(reduced: reduceMotion))
            }
        }
    }

    private func overview(now: Date, proxy: ScrollViewProxy, covered: Bool) -> some View {
        VStack(spacing: 0) {
            if store.machines.isEmpty {
                SetUp()
            } else {
                header(now: now)
                if !rows.isEmpty || scope != nil {
                    SessionList(store: store, room: height - stripHeight - Self.headerHeight, rows: rows, place: place, page: page, machine: scope.flatMap { store.machines[$0] }, devices: rowDevices, showsAgent: showsAgents, now: now, frames: frames, carry: carry, proxy: proxy, highlight: covered ? .constant(nil) : $highlight, order: covered ? .constant(nil) : $order[place], open: open) { place.module = $0 }
                }
            }
        }
        .allowsHitTesting(!covered)
        .accessibilityHidden(covered)
    }

    private func header(now: Date) -> some View {
        Heading(indent: scope == nil ? 0 : DeviceIcon.side + 10) {
            Text(status)
                .contentTransition(.opacity)
                .transaction(value: status) { $0.animation = $0.animation ?? .snappy(duration: 0.35) }
        } caption: {
            if let scope, let machine = store.machines[scope] {
                ScopeCaption(machine: machine, answers: store.answering.contains(scope), now: now)
            }
        }
        .padding(.top, scope == nil ? 5 : PanelView.inset)
        .padding(.bottom, scope == nil ? 5 : Self.headerGap)
        .padding(.horizontal, PanelView.inset)
        .modifier(Pinned(depth: .machine))
    }

    private func back() {
        guard let back = place.back else { return close() }
        place = back
    }

    private func strip(now: Date) -> some View {
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: PanelView.gap), count: min(names.count, Self.columns)), spacing: PanelView.gap) {
            ForEach(names, id: \.self) { name in
                if let machine = store.machines[name] {
                    tile(name, machine, now: now)
                }
            }
        }
    }

    private func tile(_ name: String, _ machine: Machine, now: Date) -> some View {
        Button {
            withAnimation(reduceMotion ? nil : Self.settle) {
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
            proxy.scrollTo(Reveal(id: ids[next]))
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
    let indent: CGFloat
    @ViewBuilder let title: Title
    @ViewBuilder let caption: Caption

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            title
                .font(.title3.weight(.semibold))
                .lineLimit(1)
                .truncationMode(.middle)
                .accessibilityAddTraits(.isHeader)
            caption
                .font(.subheadline)
                .monospacedDigit()
                .foregroundStyle(.secondary)
        }
        .padding(.leading, indent)
        .frame(maxWidth: .infinity, minHeight: DeviceIcon.side, alignment: .leading)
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

struct Press: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed && !reduceMotion ? 0.97 : 1)
            .opacity(configuration.isPressed && reduceMotion ? 0.7 : 1)
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .spring(duration: 0.2, bounce: 0.3), value: configuration.isPressed)
    }
}

extension Store {
    var status: String {
        if machines.isEmpty { return "magi isn't set up here" }
        let waiting = rows.count(where: \.waiting)
        if waiting > 0 { return "\(waiting) waiting on you" }
        if answering.isEmpty { return "No machine is answering" }
        let busy = rows.count { $0.session.state == .busy }
        return busy > 0 ? "\(busy) working" : "All quiet"
    }
}

func said(_ prompt: String) -> String {
    "\u{201C}\(prompt.replacing(" ", with: "\u{00A0}"))\u{201D}"
}

func span(_ seconds: TimeInterval) -> String {
    Duration.seconds(max(seconds, 60)).formatted(.units(allowed: [.days, .hours, .minutes], width: .narrow, maximumUnitCount: 1))
}
