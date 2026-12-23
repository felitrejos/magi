import SwiftUI

extension EnvironmentValues {
    @Entry var swiped = 0.0
}

enum Depth {
    case machine, detail
}

struct Pages<Machine: View, Detail: View>: View, Animatable {
    var swiped: Double
    let reduced: Bool
    @ViewBuilder let machine: Machine
    @ViewBuilder let detail: Detail

    nonisolated var animatableData: Double {
        get { swiped }
        set { swiped = newValue }
    }

    var body: some View {
        Between(swiped: swiped) {
            if swiped > 0 {
                machine
                    .modifier(Slide(swiped: swiped, depth: .machine, reduced: reduced))
                    .transition(.identity)
            }
            if swiped < 1 {
                detail
                    .modifier(Slide(swiped: swiped, depth: .detail, reduced: reduced))
                    .transition(.identity)
            }
        }
    }
}

struct Between: Layout {
    let swiped: Double

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) -> CGSize {
        guard subviews.count == 2 else { return subviews.first?.sizeThatFits(proposal) ?? .zero }
        let (machine, detail) = (ideal(subviews[0], proposal), ideal(subviews[1], proposal))
        let height = detail.height + (machine.height - detail.height) * swiped
        return CGSize(width: max(machine.width, detail.width), height: min(height, proposal.height ?? .infinity))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) {
        for subview in subviews {
            subview.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
        }
    }

    private func ideal(_ subview: LayoutSubview, _ proposal: ProposedViewSize) -> CGSize {
        subview.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
    }
}

extension AnyTransition {
    @MainActor static let swap = asymmetric(insertion: .opacity.animation(.easeOut(duration: 0.2).delay(0.08)), removal: .opacity.animation(.easeOut(duration: 0.1)))

    @MainActor static func turn(reduced: Bool) -> AnyTransition {
        AnyTransition(Turn(reduced: reduced).animation(.smooth(duration: 0.28)))
    }
}

struct Turn: Transition {
    static let properties = TransitionProperties(hasMotion: false)

    let reduced: Bool

    func body(content: Content, phase: TransitionPhase) -> some View {
        Group {
            if reduced {
                OpacityTransition().apply(content: content, phase: phase)
            } else {
                BlurReplaceTransition(configuration: .downUp).apply(content: content, phase: phase)
            }
        }
        .allowsHitTesting(phase != .didDisappear)
        .accessibilityHidden(phase == .didDisappear)
    }
}

enum Page: LayoutValueKey {
    case list, machine

    static let defaultValue = Page.list
}

struct Front: Layout {
    let page: Page

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) -> CGSize {
        subviews.last { $0[Page.self] == page }?.sizeThatFits(proposal) ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) {
        for subview in subviews {
            subview.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
        }
    }
}

struct Slide: ViewModifier {
    static let parallax = 0.73

    let swiped: Double
    let depth: Depth
    let reduced: Bool

    func body(content: Content) -> some View {
        let offset = depth == .machine ? (swiped - 1) * Slide.parallax : swiped
        let opacity = switch depth {
        case .machine: reduced ? swiped : min(1, swiped * 1.15)
        case .detail: reduced ? 1 - swiped : 1
        }
        content
            .environment(\.swiped, !reduced ? swiped : depth == .machine ? 1 : 0)
            .offset(x: reduced ? 0 : PanelView.width * offset)
            .opacity(opacity)
            .mask(alignment: .leading) { Veil(swiped: reduced || depth == .detail ? 1 : swiped) }
    }
}

struct Pinned: ViewModifier {
    let depth: Depth
    @Environment(\.swiped) private var swiped

    func body(content: Content) -> some View {
        content.offset(x: PanelView.width * (depth == .machine ? (1 - swiped) * Slide.parallax : -0.15 * swiped))
    }
}

struct Veil: View {
    let swiped: Double

    var body: some View {
        let edge = max(0, swiped * PanelView.width - 8 * (1 - swiped))
        let clearing = min(max((swiped - 0.62) / 0.3, 0), 1)
        let fade = min(80, edge) * (1 - clearing * clearing * (3 - 2 * clearing))
        HStack(spacing: 0) {
            Color.black
                .frame(width: edge - fade)
            LinearGradient(colors: [.black, .clear], startPoint: .leading, endPoint: .trailing)
                .frame(width: fade)
            Spacer(minLength: 0)
        }
        .frame(width: PanelView.width)
    }
}
