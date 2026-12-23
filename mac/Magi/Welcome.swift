import SwiftUI

struct Welcome: View {
    static let size = CGSize(width: 440, height: 430)

    let store: Store
    let done: () -> Void
    @State private var step = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var status: String {
        if store.machines.isEmpty { return "Ask your coding agent to \(said("set up magi with my homelab"))." }
        if store.answering.isEmpty { return "No machine is answering. Ask your coding agent to \(said("check magi on this Mac"))." }
        return "magi is set up here."
    }

    var body: some View {
        VStack(spacing: 0) {
            ZStack {
                if step == 0 {
                    AppIcon(side: 92)
                        .transition(.blurReplace)
                } else {
                    MenuBarSample(colored: true)
                        .scaleEffect(1.4)
                        .transition(.blurReplace)
                }
            }
            .frame(maxWidth: .infinity)
            .frame(height: 200)
            .background { Backdrop() }
            .clipped()
            .environment(\.colorScheme, .dark)
            VStack(spacing: 16) {
                VStack(spacing: 4) {
                    Text(step == 0 ? "Welcome to magi" : "Open magi at login?")
                        .font(.system(size: 22, weight: .bold))
                        .accessibilityAddTraits(.isHeader)
                    Text(step == 0 ? "Your coding sessions on every machine, in the menu bar." : "It stays in the menu bar and says when a session needs you.")
                        .font(rowFont)
                        .foregroundStyle(.secondary)
                }
                SettingCard {
                    if step == 0 {
                        SettingRow(title: "Machines answering", help: status) {
                            if !store.machines.isEmpty {
                                SettingValue(text: "\(store.answering.count) of \(store.machines.count)")
                            }
                        }
                        .accessibilityElement(children: .combine)
                    } else {
                        LoginItem()
                            .buttonStyle(.glass)
                    }
                }
                Spacer(minLength: 0)
                HStack {
                    SettingValue(text: "Step \(step + 1) of 2")
                    Spacer()
                    Button(step == 1 ? "Done" : store.answering.isEmpty ? "Skip" : "Continue") {
                        if step == 0 {
                            withAnimation(reduceMotion ? nil : .smooth(duration: 0.35)) { step = 1 }
                        } else {
                            done()
                        }
                    }
                    .buttonStyle(.glassProminent)
                    .controlSize(.large)
                    .keyboardShortcut(.defaultAction)
                }
            }
            .buttonBorderShape(.capsule)
            .padding(20)
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .navigationTitle("Welcome to magi")
    }
}
