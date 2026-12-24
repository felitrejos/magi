import simd

typealias Vector = SIMD3<Double>

struct Attitude {
    var place: Vector
    var axis: Vector
    var side: Vector
    var angle: Double

    var facing: Vector {
        side * cos(angle) + simd_cross(axis, side) * sin(angle)
    }

    var mirrored: Attitude {
        let flip = Vector(-1, 1, 1)
        return Attitude(place: place * flip, axis: axis * flip, side: side * flip, angle: -angle)
    }

    func point(_ local: SIMD2<Double>) -> Vector {
        let facing = facing
        return place + facing * local.x + simd_cross(axis, facing) * local.y
    }

    func blended(with other: Attitude, by amount: Double) -> Attitude {
        let axis = simd_normalize(simd_mix(axis, other.axis, Vector(repeating: amount)))
        return Attitude(
            place: simd_mix(place, other.place, Vector(repeating: amount)),
            axis: axis,
            side: across(simd_mix(side, other.side, Vector(repeating: amount)), axis),
            angle: angle + (other.angle - angle) * amount
        )
    }
}

func across(_ vector: Vector, _ axis: Vector) -> Vector {
    simd_normalize(vector - axis * simd_dot(vector, axis))
}

struct Flight {
    static let simulated = Flight()

    private static let rate = 960.0
    private static let height = 1.6
    private static let speed = 15.926019344846264
    private static let bank = 0.21931423974677294
    private static let climb = -0.14937942363910794
    private static let heading = 1.4452397736435316

    let path: [Attitude]
    let startSpin = 84.92139803890733
    let endSpin: Double

    var duration: Double {
        Double(path.count - 1) / Self.rate
    }

    private init() {
        let forward = Vector(sin(Self.heading), cos(Self.heading), 0)
        let right = Vector(cos(Self.heading), -sin(Self.heading), 0)
        let way = forward * cos(Self.climb) + Vector(0, 0, sin(Self.climb))
        let axis = simd_normalize(-right * cos(Self.bank) + simd_cross(right, way) * sin(Self.bank))
        var body = Body(place: Vector(0, 0, Self.height), velocity: way * Self.speed, axis: axis, spin: startSpin, angle: 0)
        var bodies = [body]
        while Double(bodies.count) < 2.8 * Self.rate {
            body.advance(by: 1 / Self.rate)
            bodies.append(body)
        }
        let thrower = Vector(0, 0, 1.5)
        let farthest = bodies.indices.max { simd_length(bodies[$0].place - thrower) < simd_length(bodies[$1].place - thrower) } ?? 0
        let home = bodies[farthest...].indices.min { simd_length(bodies[$0].place - thrower) < simd_length(bodies[$1].place - thrower) } ?? 0
        var side = Vector(1, 0, 0)
        path = bodies[...home].map { body in
            side = across(side, body.axis)
            return Attitude(place: body.place, axis: body.axis, side: side, angle: body.angle)
        }
        endSpin = bodies[home].spin
    }

    func attitude(at time: Double) -> Attitude {
        let position = min(max(time * Self.rate, 0), Double(path.count - 1))
        let index = min(Int(position), path.count - 2)
        return path[index].blended(with: path[index + 1], by: position - Double(index))
    }

    func nearest(to place: Vector) -> Double {
        let index = path.indices.min { simd_length(path[$0].place - place) < simd_length(path[$1].place - place) } ?? 0
        return Double(index) / Self.rate
    }
}

private struct Body {
    private static let mass = 0.07320197438771132
    private static let span = 0.3146997838859302
    private static let chord = 0.045
    private static let arms = 2.0
    private static let inertia = 0.27525804474496585 * mass * span * span
    private static let liftAtRest = 0.5972004955196358
    private static let liftPerAngle = 3.8029573083433
    private static let drag = 0.01238899104815491
    private static let dragPerLift = 0.04624911031551319
    private static let inflowLag = 1.7922807524228346
    private static let air = 1.2
    private static let gravity = Vector(0, 0, -9.81)

    var place: Vector
    var velocity: Vector
    var axis: Vector
    var spin: Double
    var angle: Double

    mutating func advance(by step: Double) {
        let (force, torque) = loads()
        velocity += (force / Self.mass + Self.gravity) * step
        place += velocity * step
        let braking = simd_dot(torque, axis)
        axis = simd_normalize(axis + (torque - axis * braking) / (Self.inertia * spin) * step)
        spin += braking / Self.inertia * step
        angle += spin * step
    }

    private func loads() -> (force: Vector, torque: Vector) {
        let rounds = 12, parts = 4, width = Self.span / Double(parts), disc = Double.pi * Self.span * Self.span
        let through = simd_dot(velocity, axis), flat = velocity - axis * through
        let front = simd_normalize(flat), left = simd_cross(axis, front)
        var force = Vector.zero, torque = Vector.zero, inflow = 0.0
        for pass in 0..<3 {
            force = .zero
            torque = .zero
            for round in 0..<rounds {
                let turn = 2 * Double.pi * (Double(round) + 0.5) / Double(rounds)
                let arm = front * cos(turn) + left * sin(turn), ahead = simd_cross(axis, arm)
                for part in 0..<parts {
                    let radius = (Double(part) + 0.5) * width
                    let wind = spin * radius + simd_dot(flat, ahead)
                    let down = through + inflow * (1 - Self.inflowLag * radius / Self.span * cos(turn))
                    let attack = min(max(atan2(-down, max(abs(wind), 1e-3)), -0.35), 0.35)
                    let pressure = 0.5 * Self.air * Self.chord * width * (wind * wind + down * down) * Self.arms / Double(rounds)
                    let lift = wind > 0 ? Self.liftAtRest + Self.liftPerAngle * attack : 0.15 * Self.liftAtRest + 0.6 * Self.liftPerAngle * attack
                    let resistance = (Self.drag + Self.dragPerLift * lift * lift) * (wind > 0 ? 1 : -1)
                    let push = (axis * lift - ahead * resistance) * pressure
                    force += push
                    torque += simd_cross(arm * radius, push)
                }
            }
            if pass < 2 {
                inflow = 0.5 * inflow + 0.5 * simd_dot(force, axis) / (2 * Self.air * disc * max(3, simd_length(velocity)))
            }
        }
        return (force, torque)
    }
}
