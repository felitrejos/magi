import Foundation
import SwiftUI
import Testing

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct CarryTests {
    let grip = Grip(grab: CGPoint(x: 40, y: 22), size: CGSize(width: 344, height: 44))
    let homelab = Spot(name: "homelab", frame: CGRect(x: 8, y: 300, width: 110, height: 44), accepts: true)
    let box = Spot(name: "box", frame: CGRect(x: 124, y: 300, width: 110, height: 44), accepts: false)
    let row = Row(machine: "laptop", remote: nil, session: session("blog"))

    @Test func growsNearerAsThePointerApproachesATile() {
        #expect(Grip.nearness(of: CGPoint(x: 60, y: 320), to: [homelab]) == 1)
        #expect(Grip.nearness(of: CGPoint(x: 60, y: 245), to: [homelab]) == 0.5)
        #expect(Grip.nearness(of: CGPoint(x: 60, y: 190), to: [homelab]) == 0)
        #expect(Grip.nearness(of: CGPoint(x: 60, y: 100), to: [homelab]) == 0)
        #expect(Grip.nearness(of: CGPoint(x: 180, y: 320), to: [box]) == 0.5)
        #expect(Grip.nearness(of: CGPoint(x: 121, y: 320), to: [homelab, box]) == 1 - 3.0 / 110)
    }

    @Test func tiltsLeftAtRestAndLeansAgainstTheMotionNearATile() {
        #expect(Grip.tilt(velocity: 0, nearness: 0) == -3)
        #expect(Grip.tilt(velocity: 1200, nearness: 0) == -3)
        #expect(Grip.tilt(velocity: 0, nearness: 1) == 0)
        #expect(Grip.tilt(velocity: 1000, nearness: 1) == -5)
        #expect(Grip.tilt(velocity: -1000, nearness: 1) == 5)
        #expect(Grip.tilt(velocity: 4000, nearness: 1) == -8)
        #expect(Grip.tilt(velocity: -4000, nearness: 1) == 8)
        #expect(Grip.tilt(velocity: 1000, nearness: 0.5) == -4)
    }

    @Test func targetsOnlyTheTileUnderThePointer() {
        let spots = [homelab, box]
        #expect(Grip.spot(at: CGPoint(x: 60, y: 320), in: spots) == homelab)
        #expect(Grip.spot(at: CGPoint(x: 120, y: 320), in: spots) == homelab)
        #expect(Grip.spot(at: CGPoint(x: 122, y: 320), in: spots) == box)
        #expect(Grip.spot(at: CGPoint(x: 60, y: 296), in: spots) == nil)
        #expect(Grip.spot(at: CGPoint(x: 300, y: 320), in: spots) == nil)
    }

    @Test func followsThePointerAtTheGrabPointAwayFromTiles() {
        let pose = grip.pose(at: CGPoint(x: 140, y: 80), velocity: 900, spots: [homelab, box], reduced: false)
        #expect(pose == Pose(origin: CGPoint(x: 100, y: 58), angle: -3, scale: 1.03))
        #expect(grip.anchor == UnitPoint(x: 40.0 / 344, y: 0.5))
    }

    @Test func pullsAThirdOfTheWayToAnAcceptingTileAndShrinks() {
        let pointer = CGPoint(x: 100, y: 320)
        let pose = grip.pose(at: pointer, velocity: -600, spots: [homelab, box], reduced: false)
        let centred = grip.origin(centring: CGPoint(x: 63, y: 322), scale: 0.8)
        #expect(pose.scale == 1.03 - 0.23)
        #expect(pose.angle == 3)
        #expect(abs(pose.origin.x - (60 + (centred.x - 60) * 0.35)) < 0.0001)
        #expect(abs(pose.origin.y - (298 + (centred.y - 298) * 0.35)) < 0.0001)
        let refused = grip.pose(at: CGPoint(x: 180, y: 320), velocity: 0, spots: [homelab, box], reduced: false)
        #expect(refused == Pose(origin: CGPoint(x: 140, y: 298), angle: -1.5, scale: 1.03))
    }

    @Test func centresTheShrunkCopyOnTheTileItLandsOn() {
        let landing = grip.landing(on: homelab)
        #expect(landing.angle == 0)
        #expect(landing.scale == 0.35)
        let centre = CGPoint(x: landing.origin.x + grip.grab.x + 0.35 * (grip.size.width / 2 - grip.grab.x), y: landing.origin.y + grip.grab.y + 0.35 * (grip.size.height / 2 - grip.grab.y))
        #expect(abs(centre.x - homelab.frame.midX) < 0.0001)
        #expect(abs(centre.y - homelab.frame.midY) < 0.0001)
    }

    @Test func onlyFollowsWithReduceMotion() {
        let pose = grip.pose(at: CGPoint(x: 100, y: 320), velocity: 2000, spots: [homelab, box], reduced: true)
        #expect(pose == Pose(origin: CGPoint(x: 60, y: 298), angle: 0, scale: 1))
    }

    @Test func dropsOnAnAcceptingTileAndOpensTheMove() {
        let carry = carried(to: CGPoint(x: 60, y: 320))
        #expect(carry.over == "homelab")
        var moved: [String] = []
        carry.release { moved.append("\($0.id) to \($1)") }
        #expect(moved == ["blog to homelab"])
        #expect(carry.row == nil)
        #expect(carry.over == nil)
        #expect(carry.landings == ["homelab": 1])
    }

    @Test func cancelsAnywhereElseAndOverARefusingTile() {
        for pointer in [CGPoint(x: 180, y: 320), CGPoint(x: 60, y: 120)] {
            let carry = carried(to: pointer)
            #expect(carry.over == nil)
            #expect(carry.lifts(row))
            var moved = 0
            carry.release { _, _ in moved += 1 }
            #expect(moved == 0)
            #expect(carry.row == nil)
            #expect(!carry.lifts(row))
            #expect(carry.landings.isEmpty)
        }
    }

    @Test func dropsWithoutABounceWithReduceMotion() {
        let carry = carried(to: CGPoint(x: 60, y: 320), reduced: true)
        var moved = 0
        carry.release { _, _ in moved += 1 }
        #expect(moved == 1)
        #expect(carry.landings.isEmpty)
    }

    @Test func endsAGestureOnlyOnce() {
        let carry = carried(to: CGPoint(x: 60, y: 320))
        var moved = 0
        carry.release { _, _ in moved += 1 }
        carry.cancel()
        carry.release { _, _ in moved += 1 }
        #expect(moved == 1)
        let cancelled = carried(to: CGPoint(x: 60, y: 320))
        cancelled.cancel()
        cancelled.release { _, _ in moved += 1 }
        #expect(moved == 1)
        #expect(cancelled.row == nil)
    }

    @Test func liftsOneRowAtATime() {
        let carry = carried(to: CGPoint(x: 60, y: 120))
        carry.lift(Row(machine: "laptop", remote: nil, session: session("notes")), grip: grip, home: .zero, reduced: false)
        #expect(carry.row?.id == "blog")
        carry.cancel()
    }

    @Test func escapeSendsTheRowBackAndHoldsUntilTheGestureEnds() {
        let carry = carried(to: CGPoint(x: 60, y: 320))
        var moved = 0
        carry.abandon()
        carry.release { _, _ in moved += 1 }
        #expect(moved == 0)
        #expect(carry.row == nil)
        carry.lift(row, grip: grip, home: .zero, reduced: false)
        #expect(carry.row == nil)
        carry.cancel()
        carry.lift(row, grip: grip, home: .zero, reduced: false)
        #expect(carry.row?.id == "blog")
        carry.cancel()
    }

    @Test func bouncesTheTileItLandsOnToFivePercent() {
        let peak = stride(from: 0.0, through: 0.3, by: 0.001).map { Carry.bounce.value(target: 0.0, initialVelocity: Carry.bounceVelocity, time: $0) }.max() ?? 0
        #expect(abs(peak - 0.05) < 0.001)
    }

    @Test func costsLittleToFollowThePointer() {
        let carry = carried(to: CGPoint(x: 60, y: 120))
        let spots = [homelab, box]
        let clock = ContinuousClock()
        let frames = 12_000
        let spent = clock.measure {
            for frame in 0..<frames {
                let x = 60 + 50 * sin(Double(frame) / 30)
                carry.follow(to: CGPoint(x: x, y: 200 + Double(frame % 150)), velocity: 600 * cos(Double(frame) / 30), spots: spots)
            }
        }
        let each = spent / frames
        print("Carry.follow: \(each) a frame over \(frames) frames")
        #expect(each < .microseconds(50))
        carry.cancel()
    }

    private func carried(to pointer: CGPoint, reduced: Bool = false) -> Carry {
        let carry = Carry()
        carry.lift(row, grip: grip, home: CGPoint(x: 8, y: 60), reduced: reduced)
        carry.raise()
        carry.follow(to: pointer, velocity: 0, spots: [homelab, box])
        return carry
    }
}
