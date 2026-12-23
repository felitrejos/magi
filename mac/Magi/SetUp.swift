import SwiftUI

struct SetUp: View {
    static let prompt = "set up magi with my homelab"

    @State private var copied = false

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
            HStack(spacing: 8) {
                Text(Self.prompt)
                    .font(.callout)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(copied ? "Copied" : "Copy", systemImage: copied ? "checkmark" : "document.on.document") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(Self.prompt, forType: .string)
                    copied = true
                }
                .contentTransition(.symbolEffect(.replace))
                .buttonStyle(.glass)
                .buttonBorderShape(.capsule)
                .keyboardShortcut(.defaultAction)
            }
            .frame(height: 28)
            .padding(.leading, 12)
            .padding([.vertical, .trailing], 8)
            .background(.quinary, in: ConcentricRectangle(corners: .concentric(minimum: 12), isUniform: true))
        }
        .padding(PanelView.inset)
        .padding(.top, 8)
        .frame(maxWidth: .infinity)
        .task(id: copied) {
            guard copied, (try? await Task.sleep(for: .seconds(2))) != nil else { return }
            copied = false
        }
    }
}
