import CoreGraphics
import Foundation
import simd

func eased(_ value: Double) -> Double {
    let clamped = min(max(value, 0), 1)
    return clamped * clamped * (3 - 2 * clamped)
}

func glided(_ value: Double) -> Double {
    1 - pow(1 - min(max(value, 0), 1), 3.2)
}

func sprung(_ offset: Vector, _ velocity: Vector, stiffness: Double, after time: Double) -> Vector {
    (offset + (velocity + offset * stiffness) * time) * exp(-stiffness * time)
}

struct Camera {
    static let eye = Vector(0, -4.2, 1.6)
    static let ahead = Vector(0, cos(0.06), sin(0.06))
    static let up = Vector(0, -sin(0.06), cos(0.06))
    static let tangent = tan(24 * Double.pi / 180)
    private static let widest = 1512.0 / 982

    let size: CGSize

    var focal: Double {
        min(size.height, size.width / Self.widest) / 2 / Self.tangent
    }

    func project(_ place: Vector) -> (point: CGPoint, depth: Double, scale: Double) {
        let offset = place - Self.eye, depth = simd_dot(offset, Self.ahead), scale = focal / depth
        return (CGPoint(x: size.width / 2 + offset.x * scale, y: size.height / 2 - simd_dot(offset, Self.up) * scale), depth, scale)
    }

    func place(at point: CGPoint, depth: Double) -> Vector {
        let reach = depth / focal
        return Self.eye + Self.ahead * depth + Vector(1, 0, 0) * ((point.x - size.width / 2) * reach) - Self.up * ((point.y - size.height / 2) * reach)
    }
}

struct Journey {
    enum Side {
        case left, right
    }

    static let hand = Vector(0, -1.2, 1.52)
    static let entrance = 1.35
    static let formation = 0.9
    static let departure = 1.07

    private static let restAxis = simd_normalize(Vector(-0.2, -1, 0.3))
    private static let rest = Attitude(place: hand, axis: restAxis, side: across(Vector(1, 0, 0), restAxis), angle: 0)

    private enum Leg {
        case arriving
        case resting(Catch)
        case held(Grip)
        case flying(Release)
        case settling(Catch, caught: Double, banner: Vector)
        case leaving(from: Attitude, to: Vector)
    }

    let flight: Flight
    private var legs: [(start: Double, leg: Leg)]

    init(flight: Flight, start: Double) {
        self.flight = flight
        legs = [(start, .arriving), (start + Self.entrance, .resting(Catch(flight.attitude(at:), at: flight.duration, spin: flight.endSpin)))]
    }

    func attitude(at time: Double) -> Attitude? {
        guard let (start, leg) = legs.last(where: { $0.start <= time }) else { return nil }
        let elapsed = time - start
        switch leg {
        case .arriving:
            return flight.attitude(at: flight.duration - Self.entrance + elapsed)
        case .resting(let hold):
            return Self.swaying(hold.attitude(after: elapsed), at: time, by: eased((elapsed - 0.5) / 0.8))
        case .held(let grip):
            return grip.attitude(at: time)
        case .flying(let release):
            return release.attitude(after: elapsed)
        case .settling(let hold, let caught, let banner):
            var card = Self.rest
            card.place = banner
            return Self.swaying(hold.attitude(after: time - caught).blended(with: card, by: glided(elapsed / Self.formation)), at: time, by: eased((time - caught - 0.5) / 0.8))
        case .leaving(let card, let target):
            return Self.leaving(from: card, to: target, after: elapsed)
        }
    }

    mutating func drag(to target: Vector, at time: Double) {
        guard let now = attitude(at: time) else { return }
        if case (let start, .held(var grip))? = legs.last {
            grip.follow(target, until: time)
            legs[legs.count - 1] = (start, .held(grip))
        } else {
            legs.append((time, .held(Grip(now, at: time))))
        }
    }

    mutating func letGo(at time: Double) {
        guard case (_, .held(let grip))? = legs.last else { return }
        legs.append((time, .resting(Catch(grip.attitude(at:), at: time, spin: 0))))
    }

    mutating func launch(_ side: Side, vigor: Double, at time: Double) -> Release? {
        guard let from = attitude(at: time), let before = attitude(at: time - 0.004) else { return nil }
        let release = Release(from: from, velocity: (from.place - before.place) / 0.004, flight: flight, side: side, vigor: vigor)
        legs.append((time, .flying(release)))
        legs.append((time + flight.duration, .resting(Catch(release.attitude(after:), at: flight.duration, spin: release.endSpin))))
        return release
    }

    mutating func settle(on banner: Vector, at time: Double) {
        guard case (let caught, .resting(let hold))? = legs.last else { return }
        legs.append((time, .settling(hold, caught: caught, banner: banner)))
    }

    mutating func leave(for target: Vector, at time: Double) {
        guard case (_, .settling)? = legs.last, let from = attitude(at: time) else { return }
        legs.append((time, .leaving(from: from, to: target)))
    }

    private static func swaying(_ attitude: Attitude, at time: Double, by amount: Double) -> Attitude {
        var swayed = attitude
        swayed.place.z += 0.014 * sin(time * 1.7) * amount
        swayed.axis = simd_normalize(swayed.axis + Vector(0.05 * sin(time * 1.1), 0, 0.04 * sin(time * 1.43 + 1)) * amount)
        swayed.side = across(swayed.side, swayed.axis)
        return swayed
    }

    private static func leaving(from card: Attitude, to target: Vector, after elapsed: Double) -> Attitude {
        let part = min(max((elapsed - 0.12) / (departure - 0.12), 0), 1)
        let dip = part < 0.22 ? sin(part / 0.22 * .pi) : 0
        let way = 1 - pow(1 - pow(max(0, (part - 0.1) / 0.9), 1.75), 1.35)
        let arc = Vector(1.32 * (target.x < card.place.x ? -1 : 1), 0, 0.6) * sin(way * .pi)
        let axis = simd_normalize(simd_mix(card.axis, simd_normalize(Camera.eye - target), Vector(repeating: eased(part * 1.2))))
        return Attitude(
            place: simd_mix(card.place, target, Vector(repeating: way)) + arc + Vector(0, -0.05, -0.1) * dip,
            axis: axis,
            side: across(card.side, axis),
            angle: card.angle + (14 * .pi - card.angle) * way
        )
    }

    private struct Catch {
        private let place: Vector
        private let velocity: Vector
        private let axis: Vector
        private let angle: Double
        private let spin: Double

        init(_ motion: (Double) -> Attitude, at time: Double, spin: Double) {
            let end = motion(time), side = across(rest.side, end.axis)
            place = end.place
            velocity = (end.place - motion(time - 0.004).place) / 0.004 * 0.8
            axis = end.axis
            self.spin = spin
            let turned = end.angle(from: side)
            angle = turned - 2 * .pi * ((turned + spin / Self.stopping) / (2 * .pi)).rounded()
        }

        private static let stopping = 6.5

        func attitude(after time: Double) -> Attitude {
            let axis = simd_normalize(rest.axis + (axis - rest.axis) * ((1 + 7 * time) * exp(-7 * time)))
            return Attitude(
                place: hand + sprung(place - hand, velocity, stiffness: 8.5, after: time),
                axis: axis,
                side: across(rest.side, axis),
                angle: (angle + (spin + angle * Self.stopping) * time) * exp(-Self.stopping * time)
            )
        }
    }

    private struct Grip {
        private var place: Vector
        private var velocity = Vector.zero
        private var axis: Vector
        private var angle: Double
        private var updated: Double

        init(_ attitude: Attitude, at time: Double) {
            place = attitude.place
            axis = attitude.axis
            angle = attitude.angle(from: across(rest.side, attitude.axis))
            updated = time
        }

        mutating func follow(_ target: Vector, until now: Double) {
            let time = now - updated
            updated = now
            let stiffness = 34.0, offset = place - target
            place = target + sprung(offset, velocity, stiffness: stiffness, after: time)
            velocity = (velocity - (velocity + offset * stiffness) * stiffness * time) * exp(-stiffness * time)
            let lean = simd_clamp(velocity * 0.09, Vector(repeating: -0.45), Vector(repeating: 0.45)), catchUp = 1 - exp(-14 * time)
            axis = simd_normalize(axis + (rest.axis + Vector(-lean.x, 0, -lean.z) - axis) * catchUp)
            angle += (-lean.x * 0.9 - angle) * catchUp
        }

        func attitude(at time: Double) -> Attitude {
            Attitude(place: place + velocity * (time - updated), axis: axis, side: across(rest.side, axis), angle: angle)
        }
    }

    struct Release {
        private static let windup = 0.05

        private let from: Attitude
        private let velocity: Vector
        private let flight: Flight
        private let side: Side
        private let vigor: Double
        private let start: Attitude
        private let angle: Double

        var endSpin: Double {
            flight.endSpin * vigor * (side == .left ? -1 : 1)
        }

        fileprivate init(from: Attitude, velocity: Vector, flight: Flight, side: Side, vigor: Double) {
            self.from = from
            self.flight = flight
            self.side = side
            self.vigor = vigor
            start = Self.pose(of: flight, side, at: 0)
            self.velocity = velocity - (Self.pose(of: flight, side, at: 0.004).place - start.place) / 0.004
            angle = from.angle(from: across(start.side, from.axis))
        }

        private static func pose(of flight: Flight, _ side: Side, at time: Double) -> Attitude {
            let attitude = flight.attitude(at: time)
            return side == .left ? attitude.mirrored : attitude
        }

        func attitude(after time: Double) -> Attitude {
            let pose = Self.pose(of: flight, side, at: time), stiffness = 9.0
            let axis = simd_normalize(pose.axis + (from.axis - start.axis) * ((1 + stiffness * time) * exp(-stiffness * time)))
            let lost = flight.startSpin * Self.windup * (1 - exp(-time / Self.windup)) * (side == .left ? -1 : 1)
            return Attitude(
                place: pose.place + sprung(from.place - start.place, velocity, stiffness: stiffness, after: time),
                axis: axis,
                side: across(pose.side, axis),
                angle: angle + (pose.angle - lost) * vigor
            )
        }
    }
}

private extension Attitude {
    func angle(from reference: Vector) -> Double {
        atan2(simd_dot(simd_cross(reference, facing), axis), simd_dot(reference, facing))
    }
}
