import Sprue
import SwiftUI

struct Welcome: View {
    static let bannerHeight = 170.0
    static let figureSide = 26.0

    let store: Store
    let onboarding: Onboarding
    let openSettings: () -> Void
    @State private var chosen: Set<String> = []
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var title: String {
        switch onboarding.page {
        case .connect: isConnected ? "Your machines" : "Connect your machines"
        case .sessions: "All your sessions in one place"
        case .moving: "Move a session to another machine"
        case .machine: "See how your machines are doing"
        case .login: "Open magi at login?"
        }
    }

    private var detail: String {
        switch onboarding.page {
        case .connect where isConnected: "magi is set up on all of these."
        case .connect where names.isEmpty: "magi works with machines you reach over SSH.\nYour coding agent connects them."
        case .connect: "magi found these on this Mac.\nPick the ones you want to use it with."
        case .sessions: "They\u{2019}re in your menu bar, under magi.\nA raised hand means a session needs you."
        case .moving: "Drag it onto a machine, and it carries on there\nwith your uncommitted changes."
        case .machine: "Click a machine for its CPU, memory, disk and network,\nand what's using them."
        case .login: "Notifications, sounds and what the panel shows\nare in Settings."
        }
    }

    private var names: [String] {
        let known = store.machines.keys.filter { $0 != store.here }.sorted() + store.hosts.map(\.label)
        return (known + onboarding.found).reduce(into: []) { names, name in
            if !names.contains(where: { $0.caseInsensitiveCompare(name) == .orderedSame }) {
                names.append(name)
            }
        }
    }

    private var isConnected: Bool {
        !names.isEmpty && names.allSatisfy(isSetUp)
    }

    private var picked: [String] {
        names.filter { chosen.contains($0) && !isSetUp($0) }
    }

    private var shortened: [String] {
        picked.count > 3 ? picked.prefix(2) + ["\(picked.count - 2) more"] : picked
    }

    private func prompt(naming machines: [String]) -> String {
        let request = machines.isEmpty ? store.here == nil ? "Set up magi on this Mac." : "Set up magi with my homelab." : "Set up magi with \(machines.formatted(.list(type: .and)))."
        return store.machines.isEmpty ? request + " Its plugin is at github.com/felitrejos/magi" : request
    }

    var body: some View {
        VStack(spacing: 0) {
            if onboarding.page == .connect {
                AppIcon(side: 92)
                    .opacity(onboarding.isStaged ? 0 : 1)
                    .frame(height: Self.bannerHeight)
            }
            VStack(spacing: 5) {
                Text(title)
                    .font(.system(size: 22, weight: .bold))
                    .accessibilityAddTraits(.isHeader)
                Text(detail)
                    .font(rowFont)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .id(onboarding.page)
            .transition(.blurReplace)
            if onboarding.page == .connect {
                connect
                    .padding(.top, 18)
            } else if onboarding.page == .login {
                SettingCard {
                    LoginItem()
                }
                .padding(.top, 16)
            }
            Spacer(minLength: 0)
            controls
        }
        .buttonBorderShape(.capsule)
        .padding(.top, onboarding.page == .connect ? 0 : 48)
        .padding([.horizontal, .bottom], 20)
        .animation(reduceMotion ? nil : .smooth(duration: 0.35), value: onboarding.page)
        .navigationTitle("Welcome to magi")
    }

    private var controls: some View {
        HStack {
            SettingValue(text: "\(onboarding.page.rawValue + 1) of \(Onboarding.Page.allCases.count)")
            Spacer()
            if onboarding.page == .login {
                Button("Open Settings") {
                    openSettings()
                    onboarding.next()
                }
                .buttonStyle(.glass)
            }
            Button(onboarding.page == .login ? "Done" : "Continue", action: onboarding.next)
                .buttonStyle(.glassProminent)
                .keyboardShortcut(.defaultAction)
        }
        .controlSize(.large)
    }

    private var connect: some View {
        VStack(spacing: 12) {
            ScrollView {
                SettingCard {
                    row("This Mac", symbol: onboarding.mac, isSeat: true) {
                        if store.here != nil {
                            SettingValue(text: "Set up")
                        }
                    }
                    ForEach(names, id: \.self, content: machine)
                }
            }
            .scrollBounceBehavior(.basedOnSize)
            .scrollIndicators(.never)
            .fadesWhenMoreIsBelow()
            .frame(maxHeight: 209)
            .fixedSize(horizontal: false, vertical: true)
            if store.here == nil || names.isEmpty || !picked.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Paste this into your coding agent. It asks before setting up a machine.")
                        .font(subtitleFont)
                        .foregroundStyle(.secondary)
                        .padding(.leading, 12)
                    CopyPrompt(prompt: prompt(naming: picked), shown: prompt(naming: shortened))
                }
            }
        }
    }

    private func isSetUp(_ name: String) -> Bool {
        store.machines[name] != nil || store.hosts.contains { $0.label == name && $0.setUp }
    }

    @ViewBuilder private func machine(_ name: String) -> some View {
        let isSeat = name == names.first, isChosen = chosen.contains(name)
        if isSetUp(name) {
            row(name, symbol: "server.rack", isSeat: isSeat) { SettingValue(text: "Set up") }
        } else {
            Button {
                chosen.formSymmetricDifference([name])
            } label: {
                row(name, symbol: "server.rack", isSeat: isSeat) {
                    Image(systemName: isChosen ? "checkmark.circle.fill" : "circle")
                        .font(.system(size: 18))
                        .foregroundStyle(isChosen ? AnyShapeStyle(.tint) : AnyShapeStyle(.tertiary))
                        .contentTransition(.symbolEffect(.replace))
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(name)
            .accessibilityAddTraits(isChosen ? .isSelected : [])
        }
    }

    private func row(_ name: String, symbol: String, isSeat: Bool, @ViewBuilder trailing: () -> some View) -> some View {
        HStack(spacing: 0) {
            FigureView(symbol: symbol)
                .opacity(isSeat && onboarding.isStaged ? 0 : 1)
                .frame(width: Self.figureSide, height: Self.figureSide)
                .onGeometryChange(for: CGPoint.self) { proxy in
                    let frame = proxy.frame(in: .global)
                    return CGPoint(x: frame.midX, y: frame.midY)
                } action: { center in
                    if isSeat {
                        onboarding.seats[symbol] = center
                    }
                }
                .padding(.leading, 10)
            SettingRow(title: name, trailing: trailing)
        }
    }
}

struct StageOverlay: View {
    let onboarding: Onboarding

    private var hand: CGPoint {
        onboarding.camera.project(Journey.hand).point
    }

    var body: some View {
        ZStack {
            ForEach(Array(zip(Sample.stations, onboarding.perches)), id: \.0.name) { station, perch in
                sessions(of: station, above: perch)
            }
            if onboarding.step == .ready {
                boomerang
                hint
                    .transition(.blurReplace)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .animation(.smooth(duration: 0.45), value: onboarding.step)
        .animation(.smooth(duration: 0.45), value: onboarding.awake)
        .environment(\.colorScheme, .dark)
    }

    private var boomerang: some View {
        Color.clear
            .frame(width: 230, height: 190)
            .background {
                Button("Throw") { onboarding.launch(.right) }
                    .keyboardShortcut(.space, modifiers: [])
                    .opacity(0)
                    .accessibilityHidden(true)
            }
            .contentShape(.rect)
            .gesture(
                DragGesture(minimumDistance: 0, coordinateSpace: .global)
                    .onChanged { onboarding.grab(at: $0.location) }
                    .onEnded { onboarding.letGo(moving: $0.velocity, after: $0.translation) }
            )
            .pointerStyle(.grabIdle)
            .accessibilityElement()
            .accessibilityLabel("Throw the boomerang")
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { onboarding.launch(.right) }
            .position(hand)
    }

    private var hint: some View {
        VStack(spacing: 8) {
            Text("Throw it.")
                .font(.system(size: 34, weight: .semibold))
            Text("It comes back.")
                .font(.system(size: 17))
                .foregroundStyle(.secondary)
        }
        .foregroundStyle(.white)
        .allowsHitTesting(false)
        .position(x: hand.x, y: onboarding.camera.size.height * 0.79)
    }

    private func sessions(of station: Sample.Station, above perch: Perch) -> some View {
        let middle = onboarding.camera.project(perch.center)
        return VStack(spacing: 8) {
            if onboarding.step == .flying, onboarding.awake.contains(station.name) {
                ForEach(station.work, id: \.id) { work in
                    SessionPill(work: work)
                        .transition(.blurReplace.combined(with: .offset(y: 8)))
                }
            }
        }
        .frame(width: 280, height: 90, alignment: .bottom)
        .position(x: middle.point.x, y: middle.point.y - 0.78 * Perch.half * middle.scale - 57)
        .allowsHitTesting(false)
    }
}

private struct SessionPill: View {
    let work: Sample.Work

    var body: some View {
        HStack(spacing: 8) {
            Image(work.agent.mark)
                .font(.system(size: 14))
            Text(work.title)
                .font(.system(size: 13, weight: .medium))
                .lineLimit(1)
            StateSymbol(state: work.state)
        }
        .padding(.leading, 12)
        .padding(.trailing, 6)
        .frame(height: 34)
        .glassEffect(.regular, in: .capsule)
        .frame(maxWidth: 250)
    }
}
