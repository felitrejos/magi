import AppKit
import SwiftUI

struct MoveCard: View {
    let transfer: Transfer
    let highlight: String?
    let press: (CardButton) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Group {
                switch transfer.stage {
                case _ where transfer.withdrawing:
                    status("Cancelling\u{2026}", turning: true)
                case .checking:
                    status("Checking what will be copied\u{2026}", turning: true)
                case let .confirm(list, _, changed):
                    if changed {
                        warning("This list changed since you said yes.")
                    }
                    VStack(alignment: .leading, spacing: 2) {
                        Text("What goes to \(transfer.to)")
                            .font(.footnote.weight(.semibold))
                            .foregroundStyle(.secondary)
                            .accessibilityAddTraits(.isHeader)
                        ForEach(list.lines, id: \.self) { line in
                            Text(line)
                                .font(.subheadline)
                        }
                    }
                case .waiting:
                    status("Moves when this turn ends")
                case .queued:
                    status("Moves when the earlier move finishes")
                case let .moving(step):
                    status("Moving to \(transfer.to)\u{2026}", step: step.flatMap(Stage.words(for:)), turning: true)
                case let .failed(error), let .interrupted(error):
                    warning(sentence(error))
                case .moved, .cancelled:
                    EmptyView()
                }
            }
            .transition(.swap)
            if !transfer.buttons.isEmpty {
                HStack(spacing: 8) {
                    Spacer()
                    ForEach(transfer.buttons, id: \.self, content: button)
                }
                .controlSize(.small)
                .buttonBorderShape(.capsule)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.leading, 8 + StateSymbol.side + RowLabel.spacing)
        .padding([.trailing, .bottom], 8)
        .accessibilityElement(children: .contain)
    }

    private func status(_ text: String, step: String? = nil, turning: Bool = false) -> some View {
        HStack(spacing: 6) {
            if turning {
                Spinner()
                    .frame(width: 13, height: 13)
                    .accessibilityHidden(true)
            }
            Text(text)
            if let step {
                Text(step)
                    .foregroundStyle(.tertiary)
                    .contentTransition(.opacity)
            }
        }
        .font(.subheadline)
        .foregroundStyle(.secondary)
        .accessibilityElement(children: .combine)
    }

    private func warning(_ text: String) -> some View {
        Label {
            Text(text)
        } icon: {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
        }
        .font(.subheadline)
    }

    @ViewBuilder private func button(_ button: CardButton) -> some View {
        let id = button.id(on: transfer.request.session)
        Group {
            if button == .move {
                Button(button.title) { press(button) }
                    .buttonStyle(.glassProminent)
            } else {
                Button(button.title) { press(button) }
                    .buttonStyle(.glass)
            }
        }
        .background {
            if highlight == id {
                Capsule()
                    .stroke(Color(nsColor: .keyboardFocusIndicatorColor), lineWidth: 3)
                    .padding(-3)
            }
        }
        .reveals(id)
        .transition(.swap)
    }

    private func sentence(_ error: String) -> String {
        let capitalized = error.hasPrefix("magi") ? error : error.prefix(1).uppercased() + error.dropFirst()
        return capitalized.hasSuffix(".") ? capitalized : capitalized + "."
    }
}

@MainActor enum MoveMenu {
    static func show(_ targets: [Target], below frame: CGRect, move: @escaping (String) -> Void) {
        guard let view = NSApp.keyWindow?.contentView else { return }
        let menu = NSMenu()
        menu.autoenablesItems = false
        menu.addItem(.sectionHeader(title: "Move to"))
        for target in targets {
            let action = MenuAction { move(target.name) }
            let item = NSMenuItem(title: target.name, action: #selector(MenuAction.run), keyEquivalent: "")
            item.target = action
            item.representedObject = action
            item.subtitle = target.refusal?.reason
            item.isEnabled = target.refusal == nil
            menu.addItem(item)
        }
        menu.popUp(positioning: nil, at: CGPoint(x: frame.minX + 40, y: frame.maxY), in: view)
    }
}

final class MenuAction: NSObject {
    let action: () -> Void

    init(_ action: @escaping () -> Void) {
        self.action = action
    }

    @objc func run() {
        action()
    }
}

struct Guide {
    let show: (String?) -> Void
    let carry: Carry
    let frames: Frames
}

@MainActor final class PanelInput {
    var move: (() -> Bool)?
    var scroll: ((NSEvent) -> [NSEvent])?
    var guide: Guide?

    func release() {
        move = nil
        scroll = nil
        guide = nil
    }
}
