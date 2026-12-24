import ServiceManagement
import SwiftUI

enum Pane: String, CaseIterable, Identifiable {
    case general, machines, notifications, monitor, about

    var id: Self { self }

    var title: String {
        switch self {
        case .general: "General"
        case .machines: "Machines"
        case .notifications: "Notifications"
        case .monitor: "Monitor"
        case .about: "About"
        }
    }

    var tile: SymbolTile {
        switch self {
        case .general: SymbolTile(symbol: "gearshape.fill", colors: SymbolTile.stone)
        case .machines: SymbolTile(symbol: "desktopcomputer", colors: [Color(red: 0.40, green: 0.71, blue: 1), Color(red: 0.15, green: 0.49, blue: 0.96)])
        case .notifications: SymbolTile(symbol: "bell.badge.fill", colors: [Color(red: 0.98, green: 0.69, blue: 0.42), Color(red: 0.93, green: 0.51, blue: 0.24)])
        case .monitor: SymbolTile(symbol: "chart.bar.fill", colors: [Color(red: 0.42, green: 0.85, blue: 0.76), Color(red: 0.20, green: 0.66, blue: 0.58)])
        case .about: SymbolTile(symbol: "info.circle.fill", colors: SymbolTile.stone)
        }
    }
}

struct SettingsView: View {
    static let size = CGSize(width: 620, height: 640)
    private static let top: CGFloat = 53

    let store: Store
    let permission: Permission
    let updates: any Updates
    let showWelcome: () -> Void
    @AppStorage("pane") private var pane = Pane.general
    @Environment(\.appearsActive) private var isActive
    @FocusState private var isSidebarFocused: Bool
    @State private var tabbedToSidebar = false

    var body: some View {
        HStack(spacing: 0) {
            sidebar
                .padding(.top, Self.top)
                .frame(width: 224)
                .frame(maxHeight: .infinity, alignment: .top)
            SettingsColor.divider
                .frame(width: 1)
            page
        }
        .navigationTitle(pane.title)
    }

    private var sidebar: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Pane.allCases) { pane in
                if pane == .about {
                    Text("magi")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(.secondary)
                        .opacity(isActive ? 1 : 0.5)
                        .padding(.leading, 20)
                        .frame(height: 42)
                }
                item(pane)
            }
        }
        .focusable()
        .focused($isSidebarFocused)
        .onChange(of: isSidebarFocused) {
            tabbedToSidebar = isSidebarFocused && NSApp.currentEvent?.type == .keyDown
        }
        .focusEffectDisabled()
        .onMoveCommand { direction in
            let step = direction == .down ? 1 : direction == .up ? -1 : 0
            let next = Pane.allCases.firstIndex(of: pane)! + step
            guard Pane.allCases.indices.contains(next) else { return }
            pane = Pane.allCases[next]
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Settings sections")
    }

    private func item(_ pane: Pane) -> some View {
        let isSelected = pane == self.pane
        let shape = RoundedRectangle(cornerRadius: 11)
        return Button {
            self.pane = pane
        } label: {
            HStack(spacing: 6) {
                pane.tile
                Text(pane.title)
                    .font(.system(size: 13, weight: isSelected ? .semibold : .regular))
                    .opacity(isActive ? 1 : 0.5)
                Spacer(minLength: 0)
            }
            .padding(.leading, 8)
            .frame(height: 38)
            .background(isSelected ? SettingsColor.selection : .clear, in: shape)
            .overlay {
                if isSelected, tabbedToSidebar {
                    shape.strokeBorder(Color(nsColor: .keyboardFocusIndicatorColor), lineWidth: 2)
                }
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .focusable(false)
        .padding(.horizontal, 12)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private var page: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                switch pane {
                case .general: General(showWelcome: showWelcome)
                case .machines: Machines(store: store)
                case .notifications: Notifications(permission: permission)
                case .monitor: MonitorPane(store: store)
                case .about: About(updates: updates)
                }
            }
            .buttonStyle(.glass)
            .buttonBorderShape(.capsule)
            .font(rowFont)
            .padding(.horizontal, 16)
            .padding(.top, Self.top)
            .padding(.bottom, 20)
        }
        .id(pane)
        .mask {
            VStack(spacing: 0) {
                Color.clear
                    .frame(height: 32)
                LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom)
                    .frame(height: Self.top - 32)
                Color.black
            }
        }
        .overlay(alignment: .topLeading) {
            HStack(spacing: 6) {
                pane.tile
                Text(pane.title)
                    .font(.system(size: 15, weight: .semibold))
                    .opacity(isActive ? 1 : 0.5)
            }
            .padding(.leading, 16)
            .padding(.top, 14)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
        }
    }
}

struct General: View {
    let showWelcome: () -> Void

    var body: some View {
        SettingCard {
            LoginItem()
            SettingRow(title: "Welcome") {
                Button("Show\u{2026}", action: showWelcome)
                    .accessibilityLabel("Show Welcome")
            }
        }
        SettingSection(title: "Menu Bar Icon") {
            MenuBarIcon()
        }
    }
}

struct LoginItem: View {
    @State private var status = SMAppService.mainApp.status
    @State private var failure: String?

    var body: some View {
        SettingRow(title: "Open at login", help: failure ?? (status == .requiresApproval ? "macOS needs your approval in Login Items." : nil)) {
            if status == .requiresApproval {
                Button("Open Login Items") {
                    SMAppService.openSystemSettingsLoginItems()
                }
            } else {
                SettingSwitch(title: "Open at login", isOn: Binding(get: { status == .enabled }, set: { on in
                    do {
                        try on ? SMAppService.mainApp.register() : SMAppService.mainApp.unregister()
                        failure = nil
                    } catch {
                        failure = error.localizedDescription
                    }
                    status = SMAppService.mainApp.status
                }))
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            status = SMAppService.mainApp.status
        }
    }
}

struct MenuBarIcon: View {
    @AppStorage("dot") private var dot = false

    var body: some View {
        SettingCard {
            HStack(spacing: 11) {
                option("Plain", colored: false)
                option("Colored", colored: true)
            }
            .padding(.horizontal, 11.5)
            .padding(.top, 12)
            .padding(.bottom, 10)
        }
    }

    private func option(_ title: String, colored: Bool) -> some View {
        let isSelected = dot == colored
        return Button {
            dot = colored
        } label: {
            VStack(spacing: 8) {
                MenuBarSample(colored: colored)
                    .frame(maxWidth: .infinity)
                    .frame(height: 78)
                    .onBackdrop(cornerRadius: 14)
                    .overlay(RoundedRectangle(cornerRadius: 19).strokeBorder(isSelected ? Color.accentColor : .clear, lineWidth: 2.5).padding(-5))
                Text(title)
                    .font(.system(size: 13, weight: isSelected ? .semibold : .regular))
                    .foregroundStyle(isSelected ? .primary : .secondary)
            }
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title) menu bar icon")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}

struct MenuBarSample: View {
    let colored: Bool

    var body: some View {
        HStack(spacing: 13) {
            Image(systemName: "wifi")
            Image(.boomerangBadge)
                .symbolRenderingMode(.palette)
                .foregroundStyle(.white, colored ? .orange : .white)
                .font(.system(size: 18))
            Image(systemName: "battery.75percent")
        }
        .font(.system(size: 14))
        .foregroundStyle(.white)
        .padding(.horizontal, 14)
        .frame(height: 34)
        .glassEffect(.regular, in: .capsule)
        .accessibilityHidden(true)
    }
}

extension RexHost {
    var state: String {
        reachable ? setUp ? "Reachable" : "Not set up" : "Unreachable"
    }

    var help: String? {
        setUp ? nil : "Ask your coding agent to \(said("set up magi with \(label)"))."
    }
}

struct Machines: View {
    let store: Store

    private var summary: String {
        let count = store.answering.count
        return count == 0 ? store.status : count == 1 ? "1 machine answering" : "\(count) machines answering"
    }

    var body: some View {
        HStack(spacing: 13) {
            AppIcon(side: 32)
            VStack(alignment: .leading, spacing: 1) {
                Text(summary)
                    .fontWeight(.semibold)
                if !store.answering.isEmpty {
                    Text(store.status)
                }
            }
            Spacer(minLength: 0)
        }
        .lineLimit(1)
        .padding(.horizontal, 13)
        .frame(height: 58)
        .glassEffect(.regular, in: .capsule)
        .padding(.horizontal, 27)
        .frame(height: 121)
        .onBackdrop(cornerRadius: 20)
        .accessibilityElement(children: .combine)
        if store.here != nil || !store.hosts.isEmpty {
            SettingCard {
                if let here = store.here {
                    SettingRow(title: here, tile: tile(here)) {
                        SettingValue(text: "This Mac")
                    }
                    .accessibilityElement(children: .combine)
                }
                ForEach(store.hosts, id: \.label) { host in
                    SettingRow(title: host.label, help: host.help, tile: tile(host.label)) {
                        SettingValue(text: host.state)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private func tile(_ name: String) -> SymbolTile {
        SymbolTile(symbol: store.machines[name]?.deviceSymbol ?? "server.rack", colors: SymbolTile.stone)
    }
}

struct Notifications: View {
    let permission: Permission
    @AppStorage("notifies") private var notifies = true
    @AppStorage("playsSound") private var playsSound = false
    @AppStorage("sound") private var sound = Chime.name
    @AppStorage("volume") private var volume = Chime.volume

    var body: some View {
        Notice(waiting: Waiting(title: "fix-login", machine: "homelab", folder: "magi", agent: nil, on: "Run the migration on staging?", host: .app(BundleID.rex)))
            .onBackdrop(cornerRadius: 20)
        SettingCard {
            SettingRow(title: "Notify when a session waits", help: permission.status == .denied ? "Notifications for magi are off in System Settings." : nil) {
                if permission.status == .denied {
                    Button("Open Notification Settings") {
                        NSWorkspace.shared.open(URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=\(Bundle.main.bundleIdentifier!)")!)
                    }
                } else {
                    SettingSwitch(title: "Notify when a session waits", isOn: $notifies)
                }
            }
        }
        .onChange(of: notifies) {
            if notifies {
                Task { await permission.request() }
            }
        }
        SettingSection(title: "Sound") {
            SettingCard {
                SettingRow(title: "Play a sound") {
                    SettingSwitch(title: "Play a sound", isOn: $playsSound)
                }
                SettingRow(title: "Sound") {
                    Dropdown(title: "Sound", options: Chime.names, choice: $sound)
                        .onChange(of: sound) {
                            Chime.play()
                        }
                }
                .disabled(!playsSound)
                SettingRow(title: "Volume") {
                    HStack(spacing: 10) {
                        Slider(value: $volume, in: 0...1) { editing in
                            if !editing {
                                Chime.play()
                            }
                        }
                        .controlSize(.small)
                        .frame(width: 150)
                        .accessibilityLabel("Volume")
                        SettingValue(text: volume.formatted(.percent.precision(.fractionLength(0))))
                            .frame(minWidth: 34, alignment: .trailing)
                            .accessibilityHidden(true)
                    }
                }
                .disabled(!playsSound)
            }
        }
    }
}

struct MonitorPane: View {
    let store: Store
    @AppStorage(Defaults.modules) private var modules = Modules.defaults
    @State private var picked: String?
    @State private var reorder: Reorder?
    @GestureState private var held = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var names: [String] {
        store.machines.keys.sorted()
    }

    private var name: String? {
        picked.flatMap { store.machines[$0] == nil ? nil : $0 } ?? names.first(where: store.answering.contains) ?? names.first
    }

    private var rows: [Module] {
        (reorder?.order ?? modules.enabled) + Module.allCases.filter { !modules.enabled.contains($0) }
    }

    var body: some View {
        Group {
            if let name, let machine = store.machines[name] {
                Monitor(name: name, machine: machine, now: .now, open: nil)
                    .containerShape(.rect)
                    .padding(12)
                    .glassEffect(.regular, in: .rect(cornerRadius: 18))
                    .padding(12)
                    .onBackdrop(cornerRadius: 20)
                SettingCard {
                    SettingRow(title: "Preview") {
                        Dropdown(title: "Preview", symbol: machine.deviceSymbol, options: names, choice: Binding(get: { name }, set: { picked = $0 }))
                    }
                }
            }
            SettingSection(title: "Shown for Every Machine") {
                SettingCard {
                    ForEach(rows) { module in
                        row(module)
                    }
                }
                .coordinateSpace(.named(Reorder.space))
            }
        }
        .animation(slide, value: modules)
        .onChange(of: held) {
            guard !held, reorder?.isLifted == true else { return }
            reorder?.drag(by: 0)
            settle()
        }
    }

    @ViewBuilder private func row(_ module: Module) -> some View {
        let index = modules.enabled.firstIndex(of: module)
        let moves = reorder?.module == module
        let row = ModuleRow(module: module, on: Binding(get: { modules.enabled.contains(module) }, set: { enable(module, $0) }), draggable: index != nil, lifted: moves && reorder?.isLifted == true)
        if let index {
            row
                .offset(y: reorder?.offset(of: module) ?? 0)
                .transaction(value: reorder?.to) { [slide] in
                    if !moves, !$0.disablesAnimations {
                        $0.animation = slide
                    }
                }
                .zIndex(moves ? 1 : 0)
                .gesture(dragging(module))
                .accessibilityActions {
                    if index > 0 {
                        Button("Move up") { move(module, to: index - 1) }
                    }
                    if index < modules.enabled.count - 1 {
                        Button("Move down") { move(module, to: index + 1) }
                    }
                }
        } else {
            row
        }
    }

    private var slide: Animation? {
        reduceMotion ? nil : .snappy(duration: 0.3)
    }

    private func dragging(_ module: Module) -> some Gesture {
        DragGesture(minimumDistance: 3, coordinateSpace: .named(Reorder.space))
            .updating($held) { _, held, _ in held = true }
            .onChanged { value in
                if reorder == nil {
                    withAnimation(reduceMotion ? nil : Carry.pickup) {
                        reorder = Reorder(module: module, order: modules.enabled)
                    }
                }
                guard var moved = reorder, moved.module == module, moved.isLifted else { return }
                moved.drag(by: value.translation.height)
                if moved.to != reorder?.to {
                    Trackpad.tap()
                }
                reorder = moved
            }
            .onEnded { _ in
                guard reorder?.module == module, reorder?.isLifted == true else { return }
                settle()
            }
    }

    private func settle() {
        guard var settled = reorder else { return }
        settled.settle()
        withAnimation(slide) {
            reorder = settled
            modules.move(settled.module, to: settled.to)
        } completion: {
            var transaction = Transaction()
            transaction.disablesAnimations = true
            withTransaction(transaction) {
                reorder = nil
            }
        }
    }

    private func move(_ module: Module, to index: Int) {
        reorder = nil
        modules.move(module, to: index)
    }

    private func enable(_ module: Module, _ on: Bool) {
        reorder = nil
        if on {
            modules.enabled.append(module)
        } else {
            modules.enabled.removeAll { $0 == module }
        }
    }
}

struct Reorder {
    static let space = "reorder"
    static let step = ModuleRow.height + SettingsColor.separatorHeight

    let module: Module
    let order: [Module]
    private(set) var travel: CGFloat = 0
    private(set) var isLifted = true

    private var from: Int {
        order.firstIndex(of: module)!
    }

    var to: Int {
        from + Int((travel / Self.step).rounded())
    }

    func offset(of other: Module) -> CGFloat {
        guard other != module else { return travel }
        let index = order.firstIndex(of: other)!
        if from < index, index <= to { return -Self.step }
        if to <= index, index < from { return Self.step }
        return 0
    }

    mutating func drag(by distance: CGFloat) {
        travel = min(max(distance, -CGFloat(from) * Self.step), CGFloat(order.count - 1 - from) * Self.step)
    }

    mutating func settle() {
        travel = CGFloat(to - from) * Self.step
        isLifted = false
    }
}

struct ModuleRow: View {
    nonisolated static let height: CGFloat = 41

    let module: Module
    @Binding var on: Bool
    let draggable: Bool
    let lifted: Bool

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "line.3.horizontal")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.tertiary)
                .opacity(draggable ? 1 : 0)
                .pointerStyle(lifted ? .grabActive : draggable ? .grabIdle : nil)
                .accessibilityHidden(true)
            SymbolTile(symbol: module.symbol, colors: module.colors)
            Text(module.title)
                .font(rowFont)
            Spacer(minLength: 16)
            SettingSwitch(title: module.title, isOn: $on)
        }
        .padding(.horizontal, 12)
        .frame(height: Self.height)
        .background {
            if lifted {
                Color.clear
                    .glassEffect(.regular, in: .rect(cornerRadius: 12))
                    .padding(.horizontal, -4)
                    .transition(.opacity)
            }
        }
        .contentShape(.rect)
        .pointerStyle(lifted ? .grabActive : nil)
        .accessibilityElement(children: .contain)
    }
}

struct AppIcon: View {
    let side: CGFloat

    var body: some View {
        Image(nsImage: NSApp.applicationIconImage)
            .resizable()
            .frame(width: side * 39 / 32, height: side * 39 / 32)
            .frame(width: side, height: side)
            .accessibilityHidden(true)
    }
}

struct About: View {
    let updates: any Updates
    @Environment(\.openURL) private var openURL

    var body: some View {
        VStack(spacing: 10) {
            AppIcon(side: 92)
            Text("magi")
                .font(.system(size: 22, weight: .bold))
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 4)
        .padding(.bottom, 8)
        SettingCard {
            SettingRow(title: "Version") {
                SettingValue(text: appVersion)
                    .textSelection(.enabled)
            }
            .accessibilityElement(children: .combine)
            SettingRow(title: "What's new") {
                Button("Show \u{2197}") {
                    openURL(URL(string: "https://github.com/felitrejos/magi/blob/main/CHANGELOG.md")!)
                }
                .accessibilityLabel("Show what's new")
            }
        }
        SettingCard {
            SettingRow(title: "Updates") {
                Button("Check now", action: updates.check)
                    .disabled(!updates.canCheck)
                    .accessibilityLabel("Check for updates now")
            }
            SettingRow(title: "Check automatically") {
                SettingSwitch(title: "Check for updates automatically", isOn: Binding(get: { updates.checksAutomatically }, set: { updates.checksAutomatically = $0 }))
            }
        }
    }
}
