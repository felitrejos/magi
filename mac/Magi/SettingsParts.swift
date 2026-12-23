import SwiftUI

extension NSColor {
    static let switchOff = NSColor(light: NSColor(white: 0, alpha: 0.12), dark: .clear)

    convenience init(light: NSColor, dark: NSColor) {
        self.init(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light }
    }
}

enum SettingsColor {
    static let window = Color(nsColor: NSColor(light: NSColor(srgbRed: 0.62, green: 0.68, blue: 0.78, alpha: 0.3), dark: NSColor(white: 0, alpha: 0.35)))
    static let card = Color(nsColor: NSColor(light: NSColor(white: 1, alpha: 0.6), dark: NSColor(white: 1, alpha: 0.05)))
    static let border = shade(light: 0.08, dark: 0.08)
    static let separator = shade(light: 0.08, dark: 0.1)
    static let separatorHeight: CGFloat = 1
    static let divider = shade(light: 0.1, dark: 0.1)
    static let selection = shade(light: 0.06, dark: 0.075)

    private static func shade(light: Double, dark: Double) -> Color {
        Color(nsColor: NSColor(light: NSColor(white: 0, alpha: light), dark: NSColor(white: 1, alpha: dark)))
    }
}

let rowFont = Font.system(size: 13)
let subtitleFont = Font.system(size: 11)
let bannerPageWidth: CGFloat = 440

struct SymbolTile: View {
    nonisolated static let stone = [Color(red: 0.64, green: 0.62, blue: 0.60), Color(red: 0.47, green: 0.45, blue: 0.43)]

    let symbol: String
    let colors: [Color]
    @Environment(\.appearsActive) private var isActive

    private let shape = RoundedRectangle(cornerRadius: 6)

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(.white)
            .frame(width: 22, height: 22)
            .background(LinearGradient(colors: colors, startPoint: .top, endPoint: .bottom), in: shape)
            .overlay(shape.strokeBorder(.white.opacity(0.15), lineWidth: 0.5))
            .saturation(isActive ? 1 : 0)
            .opacity(isActive ? 1 : 0.6)
            .accessibilityHidden(true)
    }
}

struct SettingCard<Content: View>: View {
    @ViewBuilder let content: Content

    private let shape = RoundedRectangle(cornerRadius: 12)

    var body: some View {
        Group(subviews: content) { subviews in
            VStack(spacing: 0) {
                ForEach(subviews) { subview in
                    if subview.id != subviews.first?.id {
                        SettingsColor.separator
                            .frame(height: SettingsColor.separatorHeight)
                    }
                    subview
                }
            }
        }
        .background(SettingsColor.card, in: shape)
        .overlay(shape.strokeBorder(SettingsColor.border))
    }
}

struct SettingSection<Content: View>: View {
    let title: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(.secondary)
                .padding(.leading, 10)
                .accessibilityAddTraits(.isHeader)
            content
        }
    }
}

struct SettingRow<Trailing: View>: View {
    let title: String
    var help: String?
    var tile: SymbolTile?
    @ViewBuilder let trailing: Trailing
    @Environment(\.isEnabled) private var isEnabled

    var body: some View {
        HStack(spacing: 8) {
            tile
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(rowFont)
                    .foregroundStyle(isEnabled ? .primary : .secondary)
                if let help {
                    Text(help)
                        .font(subtitleFont)
                        .foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 16)
            trailing
        }
        .padding(.horizontal, 12)
        .padding(.vertical, help == nil ? 0 : 9)
        .frame(minHeight: 41)
        .accessibilityElement(children: .contain)
    }
}

struct SettingValue: View {
    let text: String

    var body: some View {
        Text(text)
            .font(rowFont)
            .monospacedDigit()
            .foregroundStyle(.secondary)
            .fixedSize()
    }
}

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

struct BannerPage<Banner: View, Content: View>: View {
    let title: String
    let detail: String
    @ViewBuilder let banner: Banner
    @ViewBuilder let content: Content

    var body: some View {
        VStack(spacing: 0) {
            ZStack { banner }
                .frame(maxWidth: .infinity)
                .frame(height: 200)
                .background { Backdrop() }
                .clipped()
                .environment(\.colorScheme, .dark)
            VStack(spacing: 16) {
                VStack(spacing: 4) {
                    Text(title)
                        .font(.system(size: 22, weight: .bold))
                        .accessibilityAddTraits(.isHeader)
                    Text(detail)
                        .font(rowFont)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
                content
            }
            .buttonBorderShape(.capsule)
            .padding(20)
        }
        .frame(maxHeight: .infinity, alignment: .top)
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
