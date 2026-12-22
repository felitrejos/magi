import AppKit
import SwiftUI

@MainActor
@Observable
final class Swipe {
    nonisolated static let settle = Animation.smooth(duration: 0.4)

    private enum Stage {
        case passing, deciding, following, coasting
    }

    private(set) var progress: Double?
    @ObservationIgnored private let tap: () -> Void
    @ObservationIgnored private var stage = Stage.passing
    @ObservationIgnored private var travel = CGSize.zero
    @ObservationIgnored private var held: [NSEvent] = []

    init(tap: @escaping () -> Void = Trackpad.tap) {
        self.tap = tap
    }

    func follow(_ event: NSEvent, canGoBack: Bool, goBack: () -> Void) -> [NSEvent] {
        if event.phase == .mayBegin || event.phase == .began, stage != .deciding {
            stage = canGoBack ? .deciding : .passing
            travel = .zero
        }
        let ends = event.phase == .ended || event.phase == .cancelled
        switch stage {
        case .passing:
            return [event]
        case .coasting:
            return event.momentumPhase.isEmpty ? [event] : []
        case .deciding:
            held.append(event)
            travel.width += rightward(event)
            travel.height += event.scrollingDeltaY
            guard ends || abs(travel.width) + abs(travel.height) >= 4 else { return [] }
            defer { held = [] }
            guard !ends, travel.width > abs(travel.height) else {
                stage = .passing
                return held
            }
            stage = .following
            move()
        case .following where ends:
            stage = .coasting
            withAnimation(Swipe.settle) {
                if event.phase == .ended, canGoBack, let progress, progress >= 0.5 {
                    goBack()
                }
                progress = nil
            }
        case .following:
            travel.width += rightward(event)
            move()
        }
        return []
    }

    private func rightward(_ event: NSEvent) -> CGFloat {
        event.isDirectionInvertedFromDevice ? event.scrollingDeltaX : -event.scrollingDeltaX
    }

    private func move() {
        travel.width = min(max(travel.width, 0), PanelView.width)
        let next = travel.width / PanelView.width
        if (next >= 0.5) != ((progress ?? 0) >= 0.5) {
            tap()
        }
        progress = next
    }
}
