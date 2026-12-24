import CoreGraphics
import simd

struct Perch {
    static let half = 1.55

    let center: Vector
    let path: Vector

    static func row(along flight: Flight) -> [Perch] {
        [1.7, 1.22, 0.74].map { time in
            let path = simd_mix(flight.attitude(at: time).place, flight.attitude(at: 2.44 - time).mirrored.place, Vector(repeating: 0.5))
            let far = Camera.eye + (path - Camera.eye) * 1.1
            return Perch(center: far + Vector(0, 0, 0.92), path: path)
        }
    }

    func place(of cell: Int) -> Vector {
        let column = (Double(cell % Figure.side) + 0.5) / Double(Figure.side) * 2 - 1, row = (Double(cell / Figure.side) + 0.5) / Double(Figure.side) * 2 - 1
        return center + Vector(1, 0, 0) * (column * Self.half) - Camera.up * (row * Self.half)
    }
}

struct Dot {
    private static let drag = 6.0
    private static let tips = [SIMD2(-0.3, 0.0094), SIMD2(0.188, -0.235)]

    struct Mark {
        var center: SIMD2<Float>
        var along: SIMD2<Float>
        var half: Float
        var brightness: Float
    }

    private let born: Double
    private let dies: Double
    private let place: Vector
    private let velocity: Vector
    private let size: Double
    private let goal: (place: Vector, wait: Double, pull: Double, cell: Double)?

    static func shed(by motion: (Double) -> Attitude, during span: ClosedRange<Double>) -> [Dot] {
        var dice = Dice()
        return (0..<Int((span.upperBound - span.lowerBound) * 1500)).map { _ in
            let born = Double.random(in: span, using: &dice)
            let life = 0.45 + 0.9 * Double.random(in: 0...1, using: &dice) * Double.random(in: 0...1, using: &dice)
            return Dot(from: motion, born: born, dies: born + life, spread: 0.45, size: .random(in: 0.22...0.56, using: &dice), goal: nil, dice: &dice)
        }
    }

    static func build(_ figure: Figure, at perch: Perch, by motion: (Double) -> Attitude, launched: Double, passing: Double) -> (dots: [Dot], landings: [Float]) {
        var dice = Dice()
        var landings = [Float](repeating: .infinity, count: figure.coverage.count)
        let cells = figure.cells
            .map { ($0, simd_length(perch.place(of: $0) - perch.path) / Perch.half + .random(in: 0...0.35, using: &dice)) }
            .sorted { $0.1 < $1.1 }
        let lead = min(0.72, passing - launched - 0.03)
        let dots = cells.enumerated().map { rank, cell in
            let born = passing - lead + (lead + 0.04) * Double(rank) / Double(cells.count) + .random(in: 0...0.05, using: &dice)
            let wait = Double.random(in: 0.1...0.26, using: &dice), pull = Double.random(in: 8.5...11, using: &dice), lands = born + wait + 5.2 / pull
            landings[cell.0] = Float(lands)
            return Dot(from: motion, born: born, dies: lands, spread: 0.55, size: .random(in: 0.6...1.1, using: &dice), goal: (perch.place(of: cell.0), wait, pull, Perch.half / Double(Figure.side)), dice: &dice)
        }
        return (dots, landings)
    }

    private init(from motion: (Double) -> Attitude, born: Double, dies: Double, spread: Double, size: Double, goal: (Vector, Double, Double, Double)?, dice: inout Dice) {
        let tip = Self.tips[Int.random(in: 0...1, using: &dice)] * Double.random(in: 0.45...1, using: &dice)
        let start = motion(born).point(tip), velocity = (motion(born + 0.001).point(tip) - start) * 1000
        let kept = 0.06 + 0.2 * Double.random(in: 0...1, using: &dice) * Double.random(in: 0...1, using: &dice)
        self.born = born
        self.dies = dies
        self.size = size
        self.goal = goal
        place = start
        self.velocity = velocity * kept + Vector(.random(in: -spread...spread, using: &dice), .random(in: -spread...spread, using: &dice), .random(in: -spread...spread, using: &dice))
    }

    private func place(after age: Double) -> Vector {
        let loose = min(age, goal?.wait ?? age)
        let drifted = place + velocity * ((1 - exp(-Self.drag * loose)) / Self.drag) + Vector(0, 0, -0.5) * loose * loose
        guard let goal, age > goal.wait else { return drifted }
        return goal.place + sprung(drifted - goal.place, velocity * exp(-Self.drag * loose) + Vector(0, 0, -1) * loose, stiffness: goal.pull, after: age - goal.wait)
    }

    func mark(at time: Double, in camera: Camera) -> Mark? {
        guard time > born, time < dies else { return nil }
        let age = time - born, life = age / (dies - born), settled = goal == nil ? 0 : eased((life - 0.45) / 0.55)
        let now = camera.project(place(after: age)), before = camera.project(place(after: max(age - 0.009, 0)))
        guard now.depth > 0.4 else { return nil }
        let whole = (goal?.cell ?? Perch.half / Double(Figure.side)) * 0.84 * now.scale
        let half = max(0.6, min(whole * size * 0.55, 1.65 * size + 0.55) * (1 - settled) + whole * settled)
        let moved = SIMD2(now.point.x - before.point.x, now.point.y - before.point.y), distance = simd_length(moved)
        let isStill = settled > 0.9 || distance < 0.25
        let long = isStill ? half : half + min(distance * 0.5, half * 3.5)
        let brightness = goal == nil ? 0.75 * (1 - life) : 0.55 + 0.5 * exp(-age * 6) + 0.6 * eased((life - 0.8) / 0.2)
        return Mark(
            center: SIMD2(Float(now.point.x), Float(now.point.y)),
            along: SIMD2<Float>(isStill ? SIMD2(long, 0) : moved / distance * long),
            half: Float(half),
            brightness: Float(brightness * eased(age / 0.03) * pow(half / long, 0.45))
        )
    }
}

private struct Dice: RandomNumberGenerator {
    private var state: UInt64 = 7

    mutating func next() -> UInt64 {
        state &+= 0x9E37_79B9_7F4A_7C15
        var mixed = (state ^ (state >> 30)) &* 0xBF58_476D_1CE4_E5B9
        mixed = (mixed ^ (mixed >> 27)) &* 0x94D0_49BB_1331_11EB
        return mixed ^ (mixed >> 31)
    }
}
