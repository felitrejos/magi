import Foundation
import simd

struct Wave {
    static let rate = 44100.0

    var samples: [SIMD2<Float>]

    init(seconds: Double) {
        samples = Array(repeating: .zero, count: Int(seconds * Self.rate))
    }

    static func pad() -> Wave {
        let length = 16.0
        var wave = Wave(seconds: length)
        for (chord, notes) in [[73.42, 110, 146.83, 185, 329.63], [98, 146.83, 196, 246.94, 369.99]].enumerated() {
            for (place, note) in notes.enumerated() {
                for harmonic in 1...3 {
                    let loudness = 0.03 / Double(harmonic * harmonic) / (1 + Double(place) * 0.25)
                    for (drift, sides) in [(-3.0, SIMD2<Double>(1, 0.25)), (0, SIMD2(0.7, 0.7)), (3, SIMD2(0.25, 1))] {
                        let cycles = (note * Double(harmonic) * length).rounded() + drift
                        var tone = Turner(cycles: cycles, over: wave.samples.count, from: Double(place) + drift)
                        var swell = Turner(cycles: Double(1 + place % 3), over: wave.samples.count, from: 1.9 * Double(place))
                        var turn = Turner(cycles: 1, over: wave.samples.count, from: Double(chord) * .pi)
                        for index in wave.samples.indices {
                            let value = tone.next() * (0.75 + 0.25 * swell.next()) * (0.5 + 0.5 * turn.next()) * loudness
                            wave.samples[index] += SIMD2<Float>(sides * value)
                        }
                    }
                }
            }
        }
        return wave
    }

    mutating func ring(_ note: Double, at start: Double = 0, loudness: Double = 0.2) {
        for (multiple, share, fade) in [(1.0, 1.0, 2.6), (2.0, 0.32, 4.2), (3.01, 0.12, 7.5), (5.4, 0.05, 16)] {
            for index in Int(start * Self.rate)..<samples.count {
                let time = Double(index) / Self.rate - start
                samples[index] += SIMD2(repeating: Float(sin(2 * .pi * note * multiple * time) * exp(-fade * time) * min(max(time, 0) / 0.004, 1) * loudness * share))
            }
        }
    }

    mutating func sparkle(for duration: Double) {
        for _ in 0..<34 {
            let start = duration * Double.random(in: 0...1).squareRoot(), side = Double.random(in: 0.15...0.85), loudness = Double.random(in: 0.012...0.035)
            let note = [1174.66, 1318.51, 1479.98, 1760, 1975.53, 2349.32].randomElement()!, first = Int(start * Self.rate)
            for index in first..<min(first + Int(0.16 * Self.rate), samples.count) {
                let time = Double(index - first) / Self.rate, value = sin(2 * .pi * note * time) * exp(-38 * time) * min(time / 0.002, 1) * loudness
                samples[index] += SIMD2<Float>(SIMD2(1 - side, side) * value)
            }
        }
    }

    mutating func echo(_ amount: Float) {
        var wet = [SIMD2<Float>](repeating: .zero, count: samples.count)
        for (left, right) in [(1687, 1733), (1993, 1949), (2269, 2311), (2647, 2593)] {
            var (behind, soft) = ([SIMD2<Float>](repeating: .zero, count: samples.count), SIMD2<Float>.zero)
            for index in samples.indices {
                let past = SIMD2(index < left ? 0 : behind[index - left].x, index < right ? 0 : behind[index - right].y)
                soft += (past - soft) * 0.45
                behind[index] = samples[index] + soft * 0.83
                wet[index] += past * 0.25
            }
        }
        for index in samples.indices {
            samples[index] += wet[index] * amount
        }
    }

    mutating func close(over duration: Double) {
        let count = Int(duration * Self.rate)
        for step in 0..<count {
            samples[samples.count - 1 - step] *= Float(step) / Float(count)
        }
    }

    var file: Data {
        var file = Data()
        func add(_ name: String) { file.append(contentsOf: name.utf8) }
        func add(_ value: some FixedWidthInteger) { withUnsafeBytes(of: value.littleEndian) { file.append(contentsOf: $0) } }
        let sound = samples.flatMap { [Int16(tanh($0.x) * 32000), Int16(tanh($0.y) * 32000)] }
        add("RIFF")
        add(UInt32(36 + sound.count * 2))
        add("WAVEfmt ")
        add(UInt32(16))
        add(UInt16(1))
        add(UInt16(2))
        add(UInt32(Self.rate))
        add(UInt32(Self.rate * 4))
        add(UInt16(4))
        add(UInt16(16))
        add("data")
        add(UInt32(sound.count * 2))
        return file + sound.withUnsafeBytes { Data($0) }
    }
}

private struct Turner {
    private var point: SIMD2<Double>
    private let turn: SIMD2<Double>

    init(cycles: Double, over count: Int, from phase: Double) {
        let step = 2 * .pi * cycles / Double(count)
        point = SIMD2(cos(phase), sin(phase))
        turn = SIMD2(cos(step), sin(step))
    }

    mutating func next() -> Double {
        defer { point = SIMD2(point.x * turn.x - point.y * turn.y, point.x * turn.y + point.y * turn.x) }
        return point.x
    }
}
