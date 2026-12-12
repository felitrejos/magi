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

    @Test func targetsOnlyTheTileUnderThePointer() {
        let spots = [homelab, box]
        #expect(Grip.spot(at: CGPoint(x: 60, y: 320), in: spots) == homelab)
        #expect(Grip.spot(at: CGPoint(x: 120, y: 320), in: spots) == homelab)
        #expect(Grip.spot(at: CGPoint(x: 122, y: 320), in: spots) == box)
        #expect(Grip.spot(at: CGPoint(x: 60, y: 296), in: spots) == nil)
        #expect(Grip.spot(at: CGPoint(x: 300, y: 320), in: spots) == nil)
    }

    @Test func onlyFollowsWithReduceMotion() {
        let pose = grip.pose(at: CGPoint(x: 100, y: 320), velocity: 2000, spots: [homelab, box], reduced: true)
        #expect(pose == Pose(origin: CGPoint(x: 60, y: 298), angle: 0, scale: 1))
    }

    @Test(arguments: [false, true]) func dropsOnAnAcceptingTileAndOpensTheMove(reduced: Bool) {
        let carry = carried(to: CGPoint(x: 60, y: 320), reduced: reduced)
        #expect(carry.over == "homelab")
        var moved: [String] = []
        carry.release { moved.append("\($0.id) to \($1)") }
        #expect(moved == ["blog to homelab"])
        #expect(carry.row == nil)
        #expect(carry.over == nil)
        #expect(carry.landings == (reduced ? [:] : ["homelab": 1]))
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

    private func carried(to pointer: CGPoint, reduced: Bool = false) -> Carry {
        let carry = Carry()
        carry.lift(row, grip: grip, home: CGPoint(x: 8, y: 60), reduced: reduced)
        carry.raise()
        carry.follow(to: pointer, velocity: 0, spots: [homelab, box])
        return carry
    }
}
