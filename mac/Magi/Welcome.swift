import SwiftUI

struct Welcome: View {
    static let id = "welcome"

    let store: Store
    @State private var step = 0
    @AppStorage("welcomed") private var welcomed = false
    @Environment(\.dismiss) private var dismiss

    private var status: String {
        if store.machines.isEmpty { return "Ask Claude Code or Codex to \(said("set up magi with my homelab"))." }
        if store.answering.isEmpty { return "No machine is answering. Ask Claude Code or Codex to \(said("check magi on this Mac"))." }
        return "magi is set up here."
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                SymbolTile(symbol: step == 0 ? "checkmark.seal.fill" : "power", colors: [Color(white: 0.45), Color(white: 0.25)], size: 36)
                VStack(alignment: .leading, spacing: 2) {
                    Text(step == 0 ? "Is magi set up here?" : "Open magi at login?")
                        .font(.title3.weight(.semibold))
                    Text("You can skip it and run it again from Settings.")
                        .font(subtitleFont)
                        .foregroundStyle(.secondary)
                }
            }
            SettingCard {
                if step == 0 {
                    SettingRow(title: "Machines answering", subtitle: status) {
                        if !store.machines.isEmpty {
                            Text("\(store.answering.count) of \(store.machines.count)")
                                .font(rowFont)
                                .monospacedDigit()
                        }
                    }
                } else {
                    LoginItem()
                }
            }
            HStack {
                Text("Step \(step + 1) of 2")
                    .font(subtitleFont)
                    .monospacedDigit()
                    .foregroundStyle(.secondary)
                Spacer()
                Button(step == 1 ? "Done" : store.answering.isEmpty ? "Skip" : "Continue") {
                    if step == 0 {
                        step = 1
                    } else {
                        dismiss()
                    }
                }
                .keyboardShortcut(.defaultAction)
            }
        }
        .padding(20)
        .frame(width: 420)
        .fixedSize(horizontal: false, vertical: true)
        .windowResizeAnchor(.top)
        .containerBackground(SettingsColor.content, for: .window)
        .onDisappear {
            welcomed = true
        }
    }
}
