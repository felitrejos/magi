import AppKit
import Combine
import Sparkle

@MainActor
final class Updater: NSObject, Updates, SPUUserDriver {
    private static let downloadShare = 0.9

    let status = UpdateStatus(step: .updating(cancel: nil))
    private let show: (_ focused: Bool) -> Void
    private let close: () -> Void
    private lazy var updater = SPUUpdater(hostBundle: .main, applicationBundle: .main, userDriver: self, delegate: nil)
    private var expected: UInt64 = 0
    private var received: UInt64 = 0
    private var quitAgain: (() -> Void)?
    private var canCheckChanges: AnyCancellable?

    init(show: @escaping (_ focused: Bool) -> Void, close: @escaping () -> Void) {
        self.show = show
        self.close = close
        super.init()
        canCheckChanges = updater.publisher(for: \.canCheckForUpdates).sink { [status] in status.canCheck = $0 }
    }

    var canCheck: Bool {
        status.canCheck
    }

    var checksAutomatically: Bool {
        get { updater.automaticallyChecksForUpdates }
        set { updater.automaticallyChecksForUpdates = newValue }
    }

    func start() {
        do {
            try updater.start()
        } catch {
            showUpdaterError(error) {}
        }
    }

    func check() {
        updater.checkForUpdates()
    }

    private func show(_ step: UpdateStep, focused: Bool = false) {
        status.step = step
        show(focused)
    }

    func show(_ request: SPUUpdatePermissionRequest, reply: @escaping (SUUpdatePermissionResponse) -> Void) {
        reply(SUUpdatePermissionResponse(automaticUpdateChecks: true, sendSystemProfile: false))
    }

    func showUserInitiatedUpdateCheck(cancellation: @escaping () -> Void) {
        show(.checking(cancel: cancellation), focused: true)
    }

    func showUpdateFound(with appcastItem: SUAppcastItem, state: SPUUserUpdateState, reply: @escaping (SPUUserUpdateChoice) -> Void) {
        status.progress = state.stage == .notDownloaded ? 0 : Self.downloadShare
        show(.found(version: appcastItem.displayVersionString, notes: ReleaseNotes.items(in: appcastItem.itemDescription ?? "")) { [weak self] accepted in
            if accepted {
                self?.show(.updating(cancel: nil))
            }
            reply(accepted ? .install : .dismiss)
        }, focused: state.userInitiated)
    }

    func showUpdateReleaseNotes(with downloadData: SPUDownloadData) {}

    func showUpdateReleaseNotesFailedToDownloadWithError(_ error: any Error) {}

    func showUpdateNotFoundWithError(_ error: any Error, acknowledgement: @escaping () -> Void) {
        let error = error as NSError
        let reason = (error.userInfo[SPUNoUpdateFoundReasonKey] as? NSNumber).flatMap { SPUNoUpdateFoundReason(rawValue: $0.int32Value) }
        switch reason {
        case .onLatestVersion, .onNewerThanLatestVersion:
            tell("magi is up to date", "You have \(appVersion), the newest version.", acknowledgement)
        default:
            tell(error.localizedDescription, error.localizedRecoverySuggestion ?? "", acknowledgement)
        }
    }

    func showUpdaterError(_ error: any Error, acknowledgement: @escaping () -> Void) {
        tell("magi couldn\u{2019}t update", error.localizedDescription, acknowledgement)
    }

    private func tell(_ title: String, _ detail: String, _ acknowledgement: @escaping () -> Void) {
        show(.message(title: title, detail: detail) { [weak self] in
            self?.close()
            acknowledgement()
        }, focused: true)
    }

    func showDownloadInitiated(cancellation: @escaping () -> Void) {
        expected = 0
        received = 0
        show(.updating(cancel: cancellation))
    }

    func showDownloadDidReceiveExpectedContentLength(_ expectedContentLength: UInt64) {
        expected = expectedContentLength
    }

    func showDownloadDidReceiveData(ofLength length: UInt64) {
        received += length
        status.progress = Self.downloadShare * Double(received) / Double(max(expected, received))
    }

    func showDownloadDidStartExtractingUpdate() {
        show(.updating(cancel: nil))
    }

    func showExtractionReceivedProgress(_ progress: Double) {
        status.progress = Self.downloadShare + (1 - Self.downloadShare) * progress
    }

    func showReady(toInstallAndRelaunch reply: @escaping (SPUUserUpdateChoice) -> Void) {
        reply(.install)
    }

    func showInstallingUpdate(withApplicationTerminated applicationTerminated: Bool, retryTerminatingApplication: @escaping () -> Void) {
        quitAgain = retryTerminatingApplication
    }

    func showUpdateInstalledAndRelaunched(_ relaunched: Bool, acknowledgement: @escaping () -> Void) {
        acknowledgement()
    }

    func showUpdateInFocus() {
        if let quitAgain {
            quitAgain()
        } else {
            show(true)
        }
    }

    func dismissUpdateInstallation() {
        close()
        quitAgain = nil
    }
}
