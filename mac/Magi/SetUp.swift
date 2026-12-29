import Sprue
import SwiftUI

struct SetUp: View {
    var body: some View {
        VStack(spacing: 16) {
            AppIcon(side: 56)
            VStack(spacing: 4) {
                Text("Set up magi")
                    .font(.title3.weight(.semibold))
                    .accessibilityAddTraits(.isHeader)
                Text("Paste this into your coding agent.\nYour machines and sessions will show up here.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            CopyPrompt(prompt: "set up magi with my homelab")
                .keyboardShortcut(.defaultAction)
        }
        .padding(PanelView.inset)
        .padding(.top, 8)
        .frame(maxWidth: .infinity)
    }
}

struct CopyPrompt: View {
    let prompt: String
    var shown: String?

    @State private var copied = false

    var body: some View {
        HStack(spacing: 8) {
            Text(shown ?? prompt)
                .font(.callout)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button(copied ? "Copied" : "Copy", systemImage: copied ? "checkmark" : "document.on.document") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(prompt, forType: .string)
                copied = true
            }
            .contentTransition(.symbolEffect(.replace))
            .buttonStyle(.glass)
            .buttonBorderShape(.capsule)
        }
        .frame(minHeight: 28)
        .padding(.leading, 12)
        .padding([.vertical, .trailing], 8)
        .background(.quinary, in: ConcentricRectangle(corners: .concentric(minimum: 12), isUniform: true))
        .onChange(of: prompt) { copied = false }
        .task(id: copied) {
            guard copied, (try? await Task.sleep(for: .seconds(2))) != nil else { return }
            copied = false
        }
    }
}
