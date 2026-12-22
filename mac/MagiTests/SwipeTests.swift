import AppKit
import Testing

@MainActor
struct SwipeTests {
    @Test(arguments: [true, false]) func followsTheFingersAndGoesBackPastHalfway(natural: Bool) {
        let hand = Hand(natural: natural)
        hand.scroll(.began, x: 10)
        hand.scroll(.changed, x: 80)
        #expect(hand.swipe.progress == 0.25 && hand.taps == 0)
        hand.scroll(.changed, x: 108)
        #expect(hand.swipe.progress == 0.55 && hand.taps == 1)
        hand.scroll(.ended)
        #expect(hand.swipe.progress == nil && hand.backs == 1 && hand.passed.isEmpty)
    }

    @Test func tapsEachTimeItCrossesHalfway() {
        let hand = Hand()
        hand.scroll(.began, x: 200)
        hand.scroll(.changed, x: -100)
        #expect(hand.swipe.progress == 100.0 / 360 && hand.taps == 2)
    }

    @Test(arguments: [(100, NSEvent.Phase.ended, true), (300, .cancelled, true), (300, .ended, false)])
    func staysWhenLetGoEarlyCancelledOrAlreadyBack(x: Int, end: NSEvent.Phase, canGoBack: Bool) {
        let hand = Hand()
        hand.scroll(.began, x: x)
        hand.canGoBack = canGoBack
        hand.scroll(end)
        #expect(hand.swipe.progress == nil && hand.backs == 0)
    }

    @Test func stopsAtBothEdges() {
        let hand = Hand()
        hand.scroll(.began, x: 900)
        #expect(hand.swipe.progress == 1)
        hand.scroll(.changed, x: -2000)
        #expect(hand.swipe.progress == 0)
        hand.scroll(.changed, x: 36)
        #expect(hand.swipe.progress == 0.1)
    }

    @Test func handsAScrollBackWholeOnceItIsntASwipe() {
        for (x, y) in [(2, 9), (-9, 0), (6, -9)] {
            let hand = Hand()
            hand.scroll(.mayBegin)
            hand.scroll(.began, x: 1, y: 1)
            #expect(hand.passed.isEmpty)
            hand.scroll(.changed, x: x, y: y)
            #expect(hand.passed == [.mayBegin, .began, .changed])
            hand.scroll(.changed, x: 300)
            hand.scroll(.ended)
            #expect(hand.passed == [.mayBegin, .began, .changed, .changed, .ended])
            #expect(hand.swipe.progress == nil && hand.backs == 0)
        }
    }

    @Test func handsBackATouchThatNeverMoves() {
        let hand = Hand()
        hand.scroll(.mayBegin)
        hand.scroll(.cancelled)
        #expect(hand.passed == [.mayBegin, .cancelled])
    }

    @Test func swallowsTheCoastAfterASwipeButNotAMouseWheel() {
        let hand = Hand()
        hand.scroll(.began, x: 300)
        hand.scroll(.ended)
        hand.scroll([], x: 40, coasting: true)
        #expect(hand.passed.isEmpty)
        hand.scroll([], y: 40)
        #expect(hand.passed == [[]])
    }

    @Test func leavesEveryScrollAloneWhereThereIsNothingToGoBackTo() {
        let hand = Hand()
        hand.canGoBack = false
        hand.scroll(.began, x: 300)
        hand.scroll(.ended)
        #expect(hand.passed == [.began, .ended] && hand.swipe.progress == nil && hand.backs == 0)
    }
}

@MainActor
private final class Hand {
    private static let inverted = CGEventField(rawValue: 137)!
    var canGoBack = true
    private let natural: Bool
    private(set) var taps = 0
    private(set) var backs = 0
    private(set) var passed: [NSEvent.Phase] = []
    private(set) lazy var swipe = Swipe { [unowned self] in taps += 1 }

    init(natural: Bool = true) {
        self.natural = natural
    }

    func scroll(_ phase: NSEvent.Phase, x: Int = 0, y: Int = 0, coasting: Bool = false) {
        let event = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 2, wheel1: Int32(y), wheel2: Int32(natural ? x : -x), wheel3: 0)!
        let phases: [NSEvent.Phase.RawValue: Int64] = [NSEvent.Phase.began.rawValue: 1, NSEvent.Phase.changed.rawValue: 2, NSEvent.Phase.ended.rawValue: 4, NSEvent.Phase.cancelled.rawValue: 8, NSEvent.Phase.mayBegin.rawValue: 128]
        event.setIntegerValueField(.scrollWheelEventScrollPhase, value: phases[phase.rawValue] ?? 0)
        event.setIntegerValueField(Hand.inverted, value: natural ? 1 : 0)
        event.setIntegerValueField(.scrollWheelEventMomentumPhase, value: coasting ? 2 : 0)
        passed += swipe.follow(NSEvent(cgEvent: event)!, canGoBack: canGoBack) { backs += 1 }.map(\.phase)
    }
}


