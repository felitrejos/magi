import simd

struct Whoosh {
    let duration: Double
    var isCaught = false
    let motion: @Sendable (Double) -> Attitude

    func wave() -> Wave {
        let count = Int((duration + 0.35) * Wave.rate), end = Int(duration * Wave.rate)
        var wave = Wave(seconds: duration + 0.35), (low, band, phase) = (0.0, 0.0, 0.0)
        var (loudness, pan, pitch, turning) = (0.0, 0.0, 0.0, 0.0)
        for index in 0..<count {
            let time = Double(index) / Wave.rate
            if index.isMultiple(of: 64), index < end {
                let now = motion(time), next = motion(time + 0.002)
                let offset = now.place - Camera.eye, distance = simd_length(offset)
                loudness = 0.8 * eased(time / 0.12) / (1 + pow(distance / 3.5, 1.4))
                pan = min(max(offset.x / distance, -0.8), 0.8)
                pitch = min(420 + 22 * simd_length(next.place - now.place) / 0.002, 2400)
                turning = abs(next.angle - now.angle) / 0.002
            }
            let since = max(Double(index - end) / Wave.rate, 0)
            phase += 2 * turning / Wave.rate
            let bend = 2 * sin(.pi * pitch / Wave.rate)
            low += bend * band
            band += bend * (Double.random(in: -1...1) - low - 0.7 * band)
            let beat = pow(0.5 + 0.5 * sin(phase), 2)
            var value = band * loudness * (0.35 + 0.65 * beat) * exp(-since * 60)
            if isCaught, since > 0 {
                value += 0.32 * sin(2 * .pi * (150 * since + 2.2 * (1 - exp(-since * 45)))) * exp(-since * 26) * min(since / 0.002, 1)
            }
            wave.samples[index] = SIMD2(Float(value * (1 - max(pan, 0))), Float(value * (1 + min(pan, 0))))
        }
        return wave
    }
}
