import SwiftUI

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
