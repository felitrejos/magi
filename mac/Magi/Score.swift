import AVFAudio
import QuartzCore

@MainActor
final class Score {
    enum Cue: CaseIterable {
        case first, second, third, home, landed, turned

        static let built = [first, second, third]
        static let buildTime = 0.75
    }

    private let volume: Float
    private var isOver = false
    private var cues: [Cue: AVAudioPlayer] = [:]
    private var others: [AVAudioPlayer] = []

    init?() {
        guard UserDefaults.standard.object(forKey: "playsSound") as? Bool ?? !UserDefaults.standard.bool(forKey: Defaults.welcomed) else { return nil }
        volume = UserDefaults.standard.float(forKey: "volume")
    }

    func begin(with entrance: Whoosh, after delay: Double) {
        let start = CACurrentMediaTime() + delay
        Task {
            await play(entrance, at: start)
            if let music = await Self.player(volume: 0, of: { .pad() }), !isOver {
                music.numberOfLoops = -1
                music.play()
                music.setVolume(volume, fadeDuration: 3)
                others.append(music)
            }
            for cue in Cue.allCases {
                cues[cue] = await Self.player(volume: volume) { cue.wave() }
            }
        }
    }

    func play(_ whoosh: Whoosh) {
        Task { await play(whoosh, at: 0) }
    }

    private func play(_ whoosh: Whoosh, at start: Double) async {
        guard let player = await Self.player(volume: volume, of: whoosh.wave), !isOver else { return }
        player.play(atTime: player.deviceCurrentTime + max(start - CACurrentMediaTime(), 0))
        others.append(player)
    }

    func play(_ cue: Cue, after delay: Double = 0, pan: Double = 0) {
        guard let player = cues[cue] else { return }
        player.pan = Float(pan)
        player.currentTime = 0
        player.play(atTime: player.deviceCurrentTime + delay)
    }

    func end() {
        isOver = true
        let players = (others + cues.values).filter(\.isPlaying)
        for player in players {
            if player.currentTime > 0 {
                player.setVolume(0, fadeDuration: 1.2)
            } else {
                player.stop()
            }
        }
        Task {
            try? await Task.sleep(for: .seconds(1.3))
            players.forEach { $0.stop() }
        }
    }

    @concurrent private static func player(volume: Float, of wave: @Sendable () -> Wave) async -> sending AVAudioPlayer? {
        let player = try? AVAudioPlayer(data: wave().file)
        player?.volume = volume
        player?.prepareToPlay()
        return player
    }
}

private extension Score.Cue {
    nonisolated func wave() -> Wave {
        var wave = Wave(seconds: 4)
        switch self {
        case .first, .second, .third:
            wave.sparkle(for: Score.Cue.buildTime)
            wave.ring(self == .first ? 440 : self == .second ? 587.33 : 739.99, at: Score.Cue.buildTime)
        case .home:
            for (index, note) in [146.83, 293.66, 440, 587.33, 739.99, 880].enumerated() {
                wave.ring(note, at: 0.02 + 0.035 * Double(index), loudness: 0.09)
            }
        case .landed:
            wave.ring(880, loudness: 0.12)
            wave.ring(1174.66, at: 0.09, loudness: 0.14)
        case .turned:
            wave.ring(587.33, loudness: 0.09)
        }
        wave.echo(0.5)
        wave.close(over: 0.5)
        return wave
    }
}
