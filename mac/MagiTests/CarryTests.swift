import Foundation
import SwiftUI
import Testing

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct CarryTests {
    let grip = Grip(grab: CGPoint(x: 40, y: 22), size: CGSize(width: 344, height: 44), pill: CGSize(width: 160, height: 34))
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

    @Test(arguments: [CGPoint(x: 100, y: 200), CGPoint(x: -300, y: 900)])
    func staysUnderThePointerWhereItWasGrabbed(pointer: CGPoint) {
        let pill = pill(at: grip.origin(at: pointer))
        #expect(abs((pointer.x - pill.minX) / pill.width - 40.0 / 344) < 0.001)
        #expect(abs((pointer.y - pill.minY) / pill.height - 22.0 / 44) < 0.001)
    }

    @Test(arguments: [(false, 0.92), (true, 1.0)]) func tucksInOverATileUnlessMotionIsReduced(reduced: Bool, scale: Double) {
        #expect(carried(to: CGPoint(x: 60, y: 320), reduced: reduced).scale == scale)
        #expect(carried(to: CGPoint(x: 60, y: 120), reduced: reduced).scale == 1)
    }

    @Test func itsWindowGoesAsHighAsThePointer() throws {
        let screen = try #require(NSScreen.main)
        let panel = FreePanel(contentRect: NSRect(x: 0, y: 0, width: 100, height: 80), styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        panel.alphaValue = 0
        panel.orderFrontRegardless()
        defer { panel.orderOut(nil) }
        panel.setFrameTopLeftPoint(NSPoint(x: screen.frame.minX, y: screen.frame.maxY + 30))
        #expect(panel.frame.maxY == screen.frame.maxY + 30)
    }

    @Test func fitsTheBolderTitleOfAWaitingSession() {
        let waiting = Row(machine: "laptop", remote: nil, session: session("Shop checkout fix", state: "waiting"))
        let title = ("Shop checkout fix" as NSString).size(withAttributes: [.font: NSFont.systemFont(ofSize: NSFont.preferredFont(forTextStyle: .body).pointSize, weight: .semibold)]).width
        #expect(CarriedRow.pill(for: waiting).width >= StateSymbol.side + RowLabel.spacing + title + 20)
    }

    @Test func landsCentredOnTheTile() {
        let landed = pill(at: grip.landing(on: homelab))
        #expect(landed.midX == homelab.frame.midX)
        #expect(landed.midY == homelab.frame.midY)
    }

    @Test func tapsOnceEachTimeItReachesATileThatTakesIt() {
        var taps = 0
        let carry = carried(to: CGPoint(x: 60, y: 120)) { taps += 1 }
        #expect(taps == 0)
        for pointer in [CGPoint(x: 60, y: 320), CGPoint(x: 62, y: 321), CGPoint(x: 180, y: 320), CGPoint(x: 60, y: 320)] {
            carry.follow(to: pointer, spots: [homelab, box])
        }
        #expect(taps == 2)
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
        carry.lift(row, on: .list, grip: grip, home: .zero, reduced: false)
        #expect(carry.row == nil)
        carry.cancel(on: .list)
        carry.lift(row, on: .list, grip: grip, home: .zero, reduced: false)
        carry.cancel(on: .machine)
        #expect(carry.row?.id == "blog")
        carry.cancel(on: .list)
        #expect(carry.row == nil)
    }

    private func pill(at origin: CGPoint) -> CGRect {
        CGRect(origin: CGPoint(x: origin.x + grip.inset.x, y: origin.y + grip.inset.y), size: grip.pill)
    }

    private func carried(to pointer: CGPoint, reduced: Bool = false, tap: @escaping () -> Void = {}) -> Carry {
        let carry = Carry(tap: tap)
        carry.lift(row, on: .list, grip: grip, home: CGPoint(x: 8, y: 60), reduced: reduced)
        carry.raise()
        carry.follow(to: pointer, spots: [homelab, box])
        return carry
    }
}
