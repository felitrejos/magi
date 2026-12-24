import SwiftUI

struct Figure {
    static let side = 42

    let coverage: [UInt8]

    static let all = [String: Figure](uniqueKeysWithValues: ["macbook", "desktopcomputer", "server.rack"].map { ($0, Figure(symbol: $0)) })

    var cells: [Int] {
        coverage.indices.filter { coverage[$0] > 40 }
    }

    private init(symbol: String) {
        let grid = Self.side, fine = 8, width = grid * fine
        var pixels = [UInt8](repeating: 0, count: width * width)
        pixels.withUnsafeMutableBytes { bytes in
            guard let context = CGContext(data: bytes.baseAddress, width: width, height: width, bitsPerComponent: 8, bytesPerRow: width, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue) else { return }
            context.translateBy(x: 0, y: Double(width))
            context.scaleBy(x: Double(width) / 200, y: -Double(width) / 200)
            Self.draw(symbol) { rect, radius, brightness in
                context.setFillColor(gray: brightness, alpha: 1)
                context.addPath(CGPath(roundedRect: rect, cornerWidth: radius, cornerHeight: radius, transform: nil))
                context.fillPath()
            }
        }
        coverage = (0..<grid * grid).map { cell in
            let row = cell / grid * fine, column = cell % grid * fine
            let sum = (row..<row + fine).reduce(0) { sum, y in
                pixels[(y * width + column)..<(y * width + column + fine)].reduce(sum) { $0 + Int($1) }
            }
            return UInt8(sum / (fine * fine))
        }
    }

    private static func draw(_ symbol: String, _ fill: (CGRect, CGFloat, CGFloat) -> Void) {
        switch symbol {
        case "server.rack":
            for top in [34.0, 80, 126] {
                fill(CGRect(x: 30, y: top, width: 140, height: 38), 7, 0.82)
                fill(CGRect(x: 43, y: top + 14, width: 52, height: 10), 3, 0)
                fill(CGRect(x: 138, y: top + 12, width: 14, height: 14), 7, 0)
            }
        case "macbook":
            fill(CGRect(x: 34, y: 42, width: 132, height: 88), 9, 1)
            fill(CGRect(x: 44, y: 52, width: 112, height: 68), 3, 0.45)
            fill(CGRect(x: 87, y: 48, width: 26, height: 10), 3, 0)
            fill(CGRect(x: 14, y: 134, width: 172, height: 13), 6, 1)
        default:
            fill(CGRect(x: 18, y: 34, width: 164, height: 104), 9, 1)
            fill(CGRect(x: 28, y: 44, width: 144, height: 84), 3, 0.45)
            fill(CGRect(x: 86, y: 138, width: 28, height: 22), 0, 0.8)
            fill(CGRect(x: 62, y: 158, width: 76, height: 9.5), 4, 1)
        }
    }
}

struct FigureView: View {
    let symbol: String

    var body: some View {
        Canvas { context, size in
            let figure = Figure.all[symbol]!, pitch = size.width / Double(Figure.side)
            let color = Color(red: 0.1, green: 0.72, blue: 1)
            for cell in figure.cells {
                let origin = CGPoint(x: Double(cell % Figure.side) * pitch, y: Double(cell / Figure.side) * pitch)
                let brightness = Double(figure.coverage[cell]) / 255
                context.fill(Path(CGRect(origin: origin, size: CGSize(width: pitch * 0.86, height: pitch * 0.86))), with: .color(color.opacity(brightness)))
            }
        }
        .accessibilityHidden(true)
    }
}
