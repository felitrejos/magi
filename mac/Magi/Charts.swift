import SwiftUI

extension View {
    @ViewBuilder func spoken(name: String, measure: Measure, now: Date) -> some View {
        let element = accessibilityElement(children: .ignore)
            .accessibilityLabel(measure.title)
            .accessibilityValue(measure.spoken)
        if case let .spark(points, domain, unit) = measure.visual {
            element.accessibilityChartDescriptor(SparkDescriptor(title: "\(measure.title) on \(name), last hour", unit: unit, points: points, domain: domain, now: now))
        } else {
            element
        }
    }
}

struct Plot {
    let points: [Point]
    let start: Date
    let end: Date

    static let window: TimeInterval = 60 * 60

    init(_ points: [Point], now: Date) {
        end = max(now, points.last?.at ?? now)
        let start = end.addingTimeInterval(-min(Plot.window, max(60, end.timeIntervalSince(points.first?.at ?? end))))
        self.start = start
        self.points = points.count == 1 ? [start, end].map { Point(at: $0, value: points[0].value) } : points.filter { $0.at >= start }.unique
    }
}

struct Spark: View {
    let points: [Point]
    let domain: ClosedRange<Double>
    let color: Color
    let now: Date
    @Environment(\.colorSchemeContrast) private var contrast

    var body: some View {
        let plot = Plot(points, now: now)
        let values = plot.points.map(\.value) + [domain.lowerBound]
        let height = { (value: Double) in UnitPoint(x: 0.5, y: (domain.upperBound - value) / (domain.upperBound - domain.lowerBound)) }
        ZStack {
            Trace(points: plot.points, start: plot.start, end: plot.end, domain: domain, part: .area(floor: domain.lowerBound))
                .fill(LinearGradient(colors: [color.opacity(0.28), color.opacity(0.04)], startPoint: height(values.max()!), endPoint: height(values.min()!)))
            Trace(points: plot.points, start: plot.start, end: plot.end, domain: domain, part: .line)
                .stroke(color, style: StrokeStyle(lineWidth: contrast == .increased ? 2 : 1.25, lineCap: .round, lineJoin: .round))
            Trace(points: plot.points, start: plot.start, end: plot.end, domain: domain, part: .end(area: 14))
                .fill(color)
        }
    }
}

struct Traffic: View {
    let down: [Point]
    let up: [Point]
    let now: Date

    var body: some View {
        let received = Plot(down, now: now)
        let sent = Plot(up, now: now)
        let top = max(1, (down + up).map(\.value).max() ?? 1)
        ZStack {
            Trace(points: received.points, start: received.start, end: received.end, domain: -top...top, part: .area(floor: 0))
                .fill(Color.blue.opacity(0.55))
            Trace(points: sent.points.map { Point(at: $0.at, value: -$0.value) }, start: received.start, end: received.end, domain: -top...top, part: .area(floor: 0))
                .fill(Color.purple.opacity(0.55))
            Trace(points: [received.start, received.end].map { Point(at: $0, value: 0) }, start: received.start, end: received.end, domain: -top...top, part: .line)
                .stroke(.separator, lineWidth: 0.5)
        }
    }
}

struct Trace: Shape {
    enum Part {
        case line
        case area(floor: Double)
        case end(area: CGFloat)
    }

    let points: [Point]
    let start: Date
    let end: Date
    let domain: ClosedRange<Double>
    let part: Part

    func path(in rect: CGRect) -> Path {
        let height = { (value: Double) in rect.maxY - rect.height * (value - domain.lowerBound) / (domain.upperBound - domain.lowerBound) }
        let spots = points.map { CGPoint(x: rect.minX + rect.width * $0.at.timeIntervalSince(start) / end.timeIntervalSince(start), y: height($0.value)) }
        var path = Path()
        guard let first = spots.first, let last = spots.last else { return path }
        switch part {
        case let .end(area):
            let radius = (area / .pi).squareRoot()
            path.addEllipse(in: CGRect(x: last.x - radius, y: last.y - radius, width: radius * 2, height: radius * 2))
        case .line:
            path.addMonotoneCurve(through: spots)
        case let .area(floor):
            path.addMonotoneCurve(through: spots)
            path.addLine(to: CGPoint(x: last.x, y: height(floor)))
            path.addLine(to: CGPoint(x: first.x, y: height(floor)))
            path.closeSubpath()
        }
        return path
    }
}

extension Path {
    mutating func addMonotoneCurve(through spots: [CGPoint]) {
        move(to: spots[0])
        guard spots.count > 2 else {
            spots.dropFirst().forEach { addLine(to: $0) }
            return
        }
        let slopes = zip(spots, spots.dropFirst()).map { ($1.y - $0.y) / ($1.x - $0.x) }
        let widths = zip(spots, spots.dropFirst()).map { $1.x - $0.x }
        var tangents = spots.indices.dropFirst().dropLast().map { index in
            let (before, after) = (slopes[index - 1], slopes[index])
            let blend = (before * widths[index] + after * widths[index - 1]) / (widths[index - 1] + widths[index])
            return before * after > 0 ? CGFloat(signOf: before, magnitudeOf: min(2 * abs(before), 2 * abs(after), abs(blend))) : 0
        }
        tangents.insert((3 * slopes[0] - tangents[0]) / 2, at: 0)
        tangents.append((3 * slopes[slopes.count - 1] - tangents[tangents.count - 1]) / 2)
        for index in spots.indices.dropLast() {
            let (from, to) = (spots[index], spots[index + 1])
            let third = (to.x - from.x) / 3
            addCurve(to: to, control1: CGPoint(x: from.x + third, y: from.y + third * tangents[index]), control2: CGPoint(x: to.x - third, y: to.y - third * tangents[index + 1]))
        }
    }
}

struct Level: View {
    let fraction: Double
    let tint: Color
    var minimum: CGFloat = 6

    var body: some View {
        Capsule()
            .fill(.quaternary)
            .frame(height: 6)
            .overlay(alignment: .leading) {
                GeometryReader { proxy in
                    Capsule()
                        .fill(tint)
                        .frame(width: max(minimum, proxy.size.width * min(1, fraction)))
                }
            }
    }
}

struct Steps: View {
    let level: Int
    let tint: Color

    var body: some View {
        HStack(spacing: 3) {
            ForEach(0..<4, id: \.self) { step in
                Capsule()
                    .fill(step <= level ? AnyShapeStyle(tint) : AnyShapeStyle(.quaternary))
                    .frame(height: 6)
            }
        }
    }
}

struct SparkDescriptor: AXChartDescriptorRepresentable {
    let title: String
    let unit: String
    let points: [Point]
    let domain: ClosedRange<Double>
    let now: Date

    func makeChartDescriptor() -> AXChartDescriptor {
        let plot = Plot(points, now: now)
        let values = plot.points.map(\.value)
        let minutes = AXNumericDataAxisDescriptor(title: "Minutes ago", range: -Plot.window / 60...0, gridlinePositions: []) { "\(Int(-$0)) minutes ago" }
        let value = AXNumericDataAxisDescriptor(title: unit, range: domain, gridlinePositions: []) { "\(Int($0.rounded())) \(unit)" }
        return AXChartDescriptor(
            title: title,
            summary: "Between \(Int(values.min() ?? 0)) and \(Int(values.max() ?? 0)) \(unit)",
            xAxis: minutes,
            yAxis: value,
            additionalAxes: [],
            series: [AXDataSeriesDescriptor(name: title, isContinuous: true, dataPoints: plot.points.map { AXDataPoint(x: $0.at.timeIntervalSince(plot.end) / 60, y: $0.value) })]
        )
    }
}
