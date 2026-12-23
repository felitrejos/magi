import SwiftUI

let appVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as! String

@MainActor
protocol Updates: AnyObject {
    var checksAutomatically: Bool { get set }
    var canCheck: Bool { get }
    func check()
}

enum UpdateStep {
    case checking(cancel: () -> Void)
    case found(version: String, notes: [String], reply: (Bool) -> Void)
    case updating(cancel: (() -> Void)?)
    case message(title: String, detail: String, done: () -> Void)

    var size: CGSize {
        let height: CGFloat = if case .found = self { 500 } else { 364 }
        return CGSize(width: bannerPageWidth, height: height)
    }
}

enum ReleaseNotes {
    static func items(in markdown: String) -> [String] {
        markdown.split(separator: "\n").reduce(into: []) { items, line in
            if line.hasPrefix("- ") {
                items.append(String(line.dropFirst(2)))
            } else if line.hasPrefix("  "), let last = items.indices.last {
                items[last] += " " + line.trimmingCharacters(in: .whitespaces)
            }
        }
    }
}

@MainActor
@Observable
final class UpdateStatus {
    var step: UpdateStep
    var progress = 0.0
    var canCheck = false

    init(step: UpdateStep) {
        self.step = step
    }
}

struct UpdateView: View {
    let status: UpdateStatus
    @Environment(\.openURL) private var openURL

    var body: some View {
        BannerPage(title: title, detail: detail) {
            if case .updating = status.step {
                AppIcon(side: 76)
                    .background { ring }
            } else {
                AppIcon(side: 92)
            }
        } content: {
            if case .found(_, let notes, _) = status.step {
                SettingCard {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 7) {
                            ForEach(notes, id: \.self) { note in
                                HStack(alignment: .firstTextBaseline, spacing: 8) {
                                    Text("\u{2022}")
                                        .foregroundStyle(.secondary)
                                        .accessibilityHidden(true)
                                    Text(LocalizedStringKey(note))
                                }
                            }
                        }
                        .font(rowFont)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                    }
                }
            } else {
                Spacer(minLength: 0)
            }
            HStack {
                buttons
            }
            .buttonStyle(.glass)
            .controlSize(.large)
        }
        .navigationTitle("Software Update")
    }

    private var title: String {
        switch status.step {
        case .checking: "Checking for updates"
        case .found(let new, _, _): "magi \(new)"
        case .updating: "Updating magi"
        case .message(let title, _, _): title
        }
    }

    private var detail: String {
        switch status.step {
        case .checking, .found: "You have \(appVersion)."
        case .updating: "It reopens when it\u{2019}s done."
        case .message(_, let detail, _): detail
        }
    }

    private var ring: some View {
        ZStack {
            Circle()
                .stroke(.white.opacity(0.2), lineWidth: 4)
            Circle()
                .trim(from: 0, to: status.progress)
                .stroke(.white, style: StrokeStyle(lineWidth: 4, lineCap: .round))
                .rotationEffect(.degrees(-90))
        }
        .frame(width: 138, height: 138)
        .accessibilityHidden(true)
    }

    @ViewBuilder private var buttons: some View {
        switch status.step {
        case .checking(let cancel):
            ProgressView()
                .controlSize(.small)
            Spacer()
            Button("Cancel", action: cancel)
                .keyboardShortcut(.cancelAction)
        case .found(let new, _, let reply):
            Button("What\u{2019}s new \u{2197}") {
                openURL(URL(string: "https://github.com/felitrejos/magi/blob/v\(new)/CHANGELOG.md")!)
            }
            Spacer()
            Button("Later") { reply(false) }
                .keyboardShortcut(.cancelAction)
            Button("Update") { reply(true) }
                .buttonStyle(.glassProminent)
                .keyboardShortcut(.defaultAction)
        case .updating(let cancel):
            SettingValue(text: status.progress.formatted(.percent.precision(.fractionLength(0))))
                .accessibilityLabel("Update progress")
                .accessibilityValue(status.progress.formatted(.percent.precision(.fractionLength(0))))
            Spacer()
            Button("Cancel") { cancel?() }
                .disabled(cancel == nil)
                .keyboardShortcut(.cancelAction)
        case .message(_, _, let done):
            Spacer()
            Button("OK", action: done)
                .buttonStyle(.glassProminent)
                .keyboardShortcut(.defaultAction)
        }
    }
}
