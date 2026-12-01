import AppKit
import SwiftUI

struct MoveCard: View {
    let transfer: Transfer
    let confirm: () -> Void
    let cancel: () -> Void

    private var to: String {
        transfer.to
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            switch transfer.stage {
            case _ where transfer.withdrawing:
                status("Cancelling\u{2026}", turning: true)
            case .checking:
                status("Checking what goes across\u{2026}", turning: true)
            case let .confirm(list, _, changed):
                if changed {
                    Label {
                        Text("What goes changed since you said yes.")
                    } icon: {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .foregroundStyle(.orange)
                    }
                    .font(.subheadline)
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text("What goes to \(to)")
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
                status("Moves once the move before it is done")
            case let .moving(step):
                status("Moving to \(to)\u{2026}", step: step, turning: true)
            case let .failed(error), let .interrupted(error):
                Text(sentence(error))
                    .font(.subheadline)
            case .moved, .cancelled:
                EmptyView()
            }
            buttons
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.leading, 40)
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

    @ViewBuilder private var buttons: some View {
        switch transfer.stage {
        case _ where transfer.withdrawing:
            EmptyView()
        case .checking, .waiting, .queued:
            HStack {
                Spacer()
                Button("Cancel", action: cancel)
            }
        case .confirm:
            HStack {
                Spacer()
                Button("Cancel", action: cancel)
                Button("Move", action: confirm)
                    .buttonStyle(.borderedProminent)
            }
        case .failed, .interrupted:
            HStack {
                Spacer()
                Button("OK", action: cancel)
            }
        case .moving, .moved, .cancelled:
            EmptyView()
        }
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
