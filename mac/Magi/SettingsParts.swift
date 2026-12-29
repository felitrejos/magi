import SwiftUI

let rowFont = Font.system(size: 13)
let subtitleFont = Font.system(size: 11)

struct Dropdown: View {
    let title: String
    var symbol: String?
    let options: [String]
    @Binding var choice: String

    var body: some View {
        Menu {
            Picker(title, selection: $choice) {
                ForEach(options, id: \.self) { option in
                    Text(option).tag(option)
                }
            }
            .pickerStyle(.inline)
        } label: {
            HStack(spacing: 8) {
                if let symbol {
                    Image(systemName: symbol)
                        .font(.system(size: 12))
                }
                Text(choice)
                    .font(rowFont)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 8.5, weight: .bold))
            }
            .padding(.horizontal, 14)
            .frame(height: 24)
            .glassEffect(.regular, in: .capsule)
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel(title)
        .accessibilityValue(choice)
    }
}

struct Backdrop: View {
    private static let wallpaper = CGImageSourceCreateWithURL(URL(filePath: "/System/Library/ExtensionKit/Extensions/NeptuneOneWallpaper.appex/Contents/Resources/TahoeDark.heic") as CFURL, nil)
        .flatMap { CGImageSourceCreateThumbnailAtIndex($0, 0, [kCGImageSourceCreateThumbnailFromImageIfAbsent: true, kCGImageSourceThumbnailMaxPixelSize: 1512] as CFDictionary) }

    var body: some View {
        Color(red: 0.05, green: 0.07, blue: 0.3)
            .overlay {
                if let wallpaper = Self.wallpaper {
                    Image(decorative: wallpaper, scale: 2)
                        .resizable()
                        .scaledToFill()
                }
            }
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }
}

extension View {
    func onBackdrop(cornerRadius: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius)
        return background { Backdrop() }
        .clipShape(shape)
        .overlay(shape.strokeBorder(.white.opacity(0.09)))
        .environment(\.colorScheme, .dark)
    }
}
