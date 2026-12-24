import SwiftUI

struct Tile: View {
    static let radius: CGFloat = 18
    static let height: CGFloat = 48
    private static let shape = RoundedRectangle(cornerRadius: radius)
    private static let symbol: CGFloat = 14
    private static let spacing: CGFloat = 4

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
        HStack(spacing: Self.spacing) {
            Image(systemName: device.symbol)
                .font(.system(size: 10))
                .foregroundStyle(device.tint)
                .frame(width: Self.symbol)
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
                .padding(.leading, Self.symbol + Self.spacing)
        } else if answers {
            if let caption {
                HStack(spacing: Self.spacing) {
                    Circle()
                        .fill(caption.health.color)
                        .frame(width: 6, height: 6)
                        .frame(width: Self.symbol)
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
            .padding(.leading, Self.symbol + Self.spacing)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            heading
            summary
        }
        .opacity(refusal == nil ? answers ? 1 : 0.6 : contrast == .increased ? 0.6 : 0.4)
        .lineLimit(1)
        .padding(.horizontal, 12)
        .frame(height: Self.height)
        .background { outline }
        .glassEffect(.regular.tint(tint), in: Tile.shape)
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

    private var tint: Color? {
        if targeted { return .accentColor.opacity(0.4) }
        if selected { return .primary.opacity(0.14) }
        return hovered ? .primary.opacity(0.07) : nil
    }

    @ViewBuilder private var outline: some View {
        if contrast == .increased || showBorders {
            Tile.shape.stroke(targeted ? AnyShapeStyle(.tint) : AnyShapeStyle(.separator), lineWidth: targeted ? 2 : 1)
        }
    }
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

    var color: Color? {
        shade.map { [.purple, .indigo, .teal, .brown][$0 % 4] }
    }

    var tint: AnyShapeStyle {
        color.map(AnyShapeStyle.init) ?? AnyShapeStyle(.secondary)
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
