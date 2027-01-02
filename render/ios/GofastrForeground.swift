import UIKit

struct MobilePopoverAnchor {
    #if canImport(UIKit)
    weak var view: UIView?
    weak var barButtonItem: UIBarButtonItem?

    static let none = MobilePopoverAnchor()

    static func view(_ view: UIView?) -> MobilePopoverAnchor {
        MobilePopoverAnchor(view: view, barButtonItem: nil)
    }

    static func barButtonItem(_ item: UIBarButtonItem?) -> MobilePopoverAnchor {
        MobilePopoverAnchor(view: nil, barButtonItem: item)
    }

    func apply(to popover: UIPopoverPresentationController, fallback source: UIViewController) {
        if let view, view.window != nil, view.isDescendant(of: source.view) {
            popover.barButtonItem = nil
            popover.sourceView = view
            popover.sourceRect = view.bounds
            return
        }
        if let barButtonItem, Self.controllerOwnsBarButtonItem(source, barButtonItem) {
            popover.barButtonItem = barButtonItem
            return
        }
        popover.barButtonItem = nil
        popover.sourceView = source.view
        let y = max(source.view.safeAreaInsets.top, source.view.bounds.maxY - source.view.safeAreaInsets.bottom - 1)
        popover.sourceRect = CGRect(x: source.view.bounds.midX, y: y, width: 1, height: 1)
    }

    private static func controllerOwnsBarButtonItem(_ source: UIViewController, _ item: UIBarButtonItem) -> Bool {
        if source.navigationItem.rightBarButtonItems?.contains(where: { $0 === item }) == true { return true }
        if source.navigationItem.leftBarButtonItems?.contains(where: { $0 === item }) == true { return true }
        return false
    }
    #else
    static let none = MobilePopoverAnchor()
    #endif
}

protocol MobileForegroundTask: AnyObject {
    var identifier: String { get }
    func show()
    func finish(restoreFocus: Bool, completion: @escaping () -> Void)
}

protocol MobileStreamForegroundTask: MobileForegroundTask {
    func isStreamOwned(by controller: UIViewController) -> Bool
    func suspendForBackground()
    func cancelStream()
}

final class MobileForegroundCoordinator {
    private var active: MobileForegroundTask?
    private weak var owner: UIViewController?
    private var focus: MobileForegroundFocus?
    var onModalPresentation: ((UIViewController) -> Void)?
    private(set) var clipboardGeneration = 0
    private let fileExtensionQueue = DispatchQueue(label: "gofastr.native.file-extensions", qos: .userInitiated)

    private static let defaultServiceWireQueue = DispatchQueue(label: "gofastr.native.service-wire", qos: .userInitiated)
    private let serviceWireQueue: DispatchQueue
    private let serviceRunnerQueue: DispatchQueue?
    private let clipboardAdapter: MobileClipboardAdapter?
    #if canImport(UIKit)
    var mediaPickerPresenter: MobileMediaPickerPresenting?
    var mediaVideoMetadataProber: ((URL) -> MobileMediaVideoMetadata?)?
    var folderPickerPresenter: MobileFolderPickerPresenting?
    var folderScopeAccess: MobileFileAccess.SecurityScopeAccess?
    #endif

    init(serviceWireQueue: DispatchQueue? = nil, serviceRunnerQueue: DispatchQueue? = nil,
         clipboardAdapter: MobileClipboardAdapter? = nil) {
        self.serviceWireQueue = serviceWireQueue ?? Self.defaultServiceWireQueue
        self.serviceRunnerQueue = serviceRunnerQueue
        self.clipboardAdapter = clipboardAdapter
    }

    var isActive: Bool { active != nil }
    var activeServiceID: String? { (active as? MobileServiceTask)?.identifier }

    func cancel() {
        guard let active else { return }
        finish(active.identifier, restoreFocus: false) {}
    }

    func cancel(ownedBy source: UIViewController) {
        guard owner === source else { return }
        if let task = active as? MobileFileTask, task.retireOwnerDuringPublication() {
            // The worker retains its status callback through publication.
            active = nil
            owner = nil
            focus = nil
            return
        }
        cancel()
    }

    func suspendAR(preservePermissionPrompt: Bool) {
        (active as? MobileServiceTask)?.suspendAR(preservePermissionPrompt: preservePermissionPrompt)
    }

    func suspendPrint() {
        (active as? MobileServiceTask)?.suspendPrint()
    }

    func cancelPrint(for source: UIViewController) {
        (active as? MobileServiceTask)?.cancelPrint(for: source)
    }

    func suspendPasskeys() {
        (active as? MobileServiceTask)?.suspendPasskeys()
    }

    func cancelPasskeys(for source: UIViewController) {
        (active as? MobileServiceTask)?.cancelPasskeys(for: source)
    }

    func suspendAudioRoute() {
        (active as? MobileServiceTask)?.suspendAudioRoute()
    }

    func cancelAudioRoute(for source: UIViewController) {
        (active as? MobileServiceTask)?.cancelAudioRoute(for: source)
    }

    func suspendBluetoothLE(preservePermissionPrompt: Bool) {
        (active as? MobileServiceTask)?.suspendBluetoothLE(preservePermissionPrompt: preservePermissionPrompt)
    }

    func cancelBluetoothLE(for source: UIViewController) {
        (active as? MobileServiceTask)?.cancelBluetoothLE(for: source)
    }

    func suspendNFC() {
        (active as? MobileServiceTask)?.suspendNFC()
    }

    func cancelNFC(for source: UIViewController) {
        (active as? MobileServiceTask)?.cancelNFC(for: source)
    }

    func backgroundClipboard() {
        clipboardGeneration += 1
        cancelClipboardImage()
    }

    @discardableResult
    func cancelClipboardImage(from source: UIViewController? = nil) -> Bool {
        guard let task = active as? MobileServiceTask, task.cancelClipboardImage(from: source) else { return false }
        if source != nil { finish(task.identifier, restoreFocus: false) {} }
        return true
    }

    func suspendFileStreams() {
        (active as? MobileStreamForegroundTask)?.suspendForBackground()
    }

    func cancelFileStream(ownedBy source: UIViewController) {
        guard let task = active as? MobileStreamForegroundTask, task.isStreamOwned(by: source) else { return }
        task.cancelStream()
    }

    private func fileScratchDirectory() -> String {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-file-streams", isDirectory: true)
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        return directory.path
    }

    /// Prepares presentation of a foreground task: refuses while another task
    /// is active, for an empty identifier, or over a presented controller, and
    /// returns the retained focus to build the task with.
    private func begin(_ identifier: String, source: UIViewController) -> MobileForegroundFocus? {
        guard active == nil, !identifier.isEmpty, source.presentedViewController == nil else { return nil }
        return self.focus ?? MobileForegroundFocus(source)
    }

    @discardableResult
    private func present(_ task: MobileForegroundTask, from source: UIViewController, focus: MobileForegroundFocus, releasesScreenOverrides: Bool = false) -> Bool {
        if releasesScreenOverrides { onModalPresentation?(source) }
        self.focus = focus
        owner = source
        active = task
        task.show()
        return true
    }

    @discardableResult
    func show(_ model: MobilePresentation, identifier: String, from source: UIViewController,
              anchor: MobilePopoverAnchor = .none,
              respond: @escaping (String, [String]) -> Void) -> Bool {
        guard ["alert", "confirmation", "menu", "dialog", "sheet"].contains(model.kind),
              let focus = begin(identifier, source: source) else { return false }
        #if canImport(UIKit)
        let task = MobilePresentationTask(model, identifier: identifier, source: source, focus: focus, anchor: anchor, respond: respond)
        #else
        _ = anchor
        let task = MobilePresentationTask(model, identifier: identifier, source: source, focus: focus, respond: respond)
        #endif
        return present(task, from: source, focus: focus, releasesScreenOverrides: true)
    }

    @discardableResult
    func show(_ model: MobileFiles, identifier: String, from source: UIViewController,
              fileStreams: GofastrIOSFileStreams? = nil,
              respond: @escaping (MobileFileResult) -> Void) -> Bool {
        show(model, identifier: identifier, from: source, fileStreams: fileStreams,
             bookmarkStore: nil, bookmarksSupported: false) { result, rollback in
            rollback?.cancelBeforeSend()
            respond(result)
        }
    }

    @discardableResult
    func show(_ model: MobileFiles, identifier: String, from source: UIViewController,
              fileStreams: GofastrIOSFileStreams? = nil,
              bookmarkStore: MobileBookmarkStore?,
              bookmarksSupported: Bool,
              mediaPickSupported: Bool = false,
              folderImportSupported: Bool = false,
              respond: @escaping (MobileFileResult, MobileBookmarkRollbackGuard?) -> Void) -> Bool {
        guard let focus = begin(identifier, source: source) else { return false }
        if let mediaPick = model.mediaPick {
            #if canImport(UIKit)
            guard mediaPickSupported, let fileStreams else {
                respond(MobileFileResult(status: .unsupported), nil)
                return true
            }
            return present(MobileMediaPickTask(mediaPick, identifier: identifier, source: source, focus: focus,
                                               fileStreams: fileStreams, scratchDirectory: fileScratchDirectory(),
                                               presenter: mediaPickerPresenter,
                                               videoMetadataProber: mediaVideoMetadataProber,
                                               respond: { result in respond(result, nil) }), from: source, focus: focus, releasesScreenOverrides: true)
            #else
            _ = mediaPick
            _ = mediaPickSupported
            respond(MobileFileResult(status: .unsupported), nil)
            return true
            #endif
        }
        if let folderPick = model.folderPick {
            #if canImport(UIKit)
            guard folderImportSupported, let fileStreams else {
                respond(MobileFileResult(status: .unsupported), nil)
                return true
            }
            return present(MobileFolderImportTask(folderPick, identifier: identifier, source: source, focus: focus,
                                                  fileStreams: fileStreams, scratchDirectory: fileScratchDirectory(),
                                                  presenter: folderPickerPresenter,
                                                  scopeAccess: folderScopeAccess ?? MobileFileAccess.defaultSecurityScopeAccess,
                                                  respond: { result in respond(result, nil) }), from: source, focus: focus, releasesScreenOverrides: true)
            #else
            _ = folderPick
            _ = folderImportSupported
            respond(MobileFileResult(status: .unsupported), nil)
            return true
            #endif
        }
        if let operation = model.operation {
            guard model.isValid, let adapter = MobileFileExtensions.make(operation, identifier: identifier, source: source, focus: focus, queue: fileExtensionQueue, respond: { result in
                respond(result, nil)
            }) else {
                respond(MobileFileResult(status: .unsupported), nil)
                return true
            }
            return present(adapter, from: source, focus: focus, releasesScreenOverrides: true)
        }
        let presentsPicker = model.reopenBookmark == nil && model.listBookmarks == nil && model.forgetBookmark == nil
        return present(MobileFileTask(model, identifier: identifier, source: source, focus: focus,
                                      fileStreams: fileStreams, bookmarkStore: bookmarkStore,
                                      bookmarksSupported: bookmarksSupported,
                                      scratchDirectory: fileScratchDirectory(),
                                      respondWithRollback: respond), from: source, focus: focus, releasesScreenOverrides: presentsPicker)
    }

    func reject(_ identifier: String, message: String) {
        guard let task = active as? MobilePresentationTask, task.identifier == identifier else { return }
        task.reject(message)
    }

    @discardableResult
    func show(_ model: MobileServiceRequest, identifier: String, from source: UIViewController,
              admittedAction: Bool = false,
              isForegroundActive: @escaping () -> Bool = { UIApplication.shared.applicationState == .active },
              allowAudioRouteSelection: Bool = true,
              passkeysConfiguration: MobilePasskeysConfiguration = .disabled,
              composerImagePasteToken: Int? = nil,
              openRoute: @escaping (String) -> Bool, respond: @escaping (MobileServiceResult) -> Void) -> Bool {
        guard let focus = begin(identifier, source: source) else { return false }
        let runner = GofastrServiceRunner(presenter: source, openRoute: openRoute, nativeServices: true,
                                          admittedAction: admittedAction, isForegroundActive: isForegroundActive,
                                          allowAudioRouteSelection: allowAudioRouteSelection,
                                          passkeysConfiguration: passkeysConfiguration,
                                          composerImagePasteToken: composerImagePasteToken,
                                          queue: serviceRunnerQueue, clipboardAdapter: clipboardAdapter)
        return present(MobileServiceTask(model, identifier: identifier, source: source, focus: focus,
                                         queue: serviceWireQueue, runner: runner, respond: respond), from: source, focus: focus)
    }

    func finish(_ identifier: String, restoreFocus: Bool = true, preserveFocus: Bool = false, completion: @escaping () -> Void) {
        guard let task = active, task.identifier == identifier else { completion(); return }
        task.finish(restoreFocus: restoreFocus) { [weak self] in
            if self?.active === task {
                self?.active = nil
                self?.owner = nil
            }
            if !preserveFocus { self?.focus = nil }
            completion()
        }
    }
}

final class MobileServiceTask: MobileForegroundTask {
    private let queue: DispatchQueue
    let identifier: String
    private let model: MobileServiceRequest
    private weak var source: UIViewController?
    private let focus: MobileForegroundFocus
    private let runner: GofastrServiceRunner
    private let respond: (MobileServiceResult) -> Void
    private var started = false
    private var reported = false

    init(_ model: MobileServiceRequest, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         queue: DispatchQueue, runner: GofastrServiceRunner, respond: @escaping (MobileServiceResult) -> Void) {
        self.model = model
        self.identifier = identifier
        self.source = source
        self.focus = focus
        self.respond = respond
        self.queue = queue
        self.runner = runner
    }

    func show() {
        queue.async {
            let encoded = Result { String(decoding: try JSONEncoder().encode(self.model), as: UTF8.self) }
            DispatchQueue.main.async {
                guard !self.reported else { return }
                switch encoded {
                case .failure(let error):
                    self.reported = true
                    self.respond(MobileServiceResult(status: "failed", message: error.localizedDescription))
                case .success(let json):
                    self.started = true
                    self.runner.perform(requestJSON: json) { [weak self = self, queue = self.queue] json in
                        guard self?.reported == false else { return }
                        queue.async {
                            let result = (try? JSONDecoder().decode(MobileServiceResult.self, from: Data(json.utf8))) ?? MobileServiceResult(status: "failed", message: "The device returned an invalid service result.")
                            DispatchQueue.main.async {
                                guard let self, !self.reported else { return }
                                self.reported = true
                                self.respond(result)
                            }
                        }
                    }
                }
            }
        }
    }

    func suspendAR(preservePermissionPrompt: Bool) {
        guard model.ar?.operation == .place, !reported else { return }
        if started {
            runner.suspendAR(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled"))
        }
    }

    func suspendPrint() {
        guard model.print != nil, !reported else { return }
        if started {
            runner.cancel()
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled", message: "Printing cancelled."))
        }
    }

    func cancelPrint(for controller: UIViewController) {
        guard model.print != nil, source === controller, !reported else { return }
        suspendPrint()
    }

    func suspendPasskeys() {
        guard model.passkey != nil, !reported else { return }
        if started {
            runner.cancel()
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled", message: "Passkey request cancelled."))
        }
    }

    func cancelPasskeys(for controller: UIViewController) {
        guard model.passkey != nil, source === controller, !reported else { return }
        suspendPasskeys()
    }

    func suspendAudioRoute() {
        guard model.audioRoute != nil, !reported else { return }
        if started {
            runner.cancel()
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled", message: "Audio route selection cancelled."))
        }
    }

    func cancelAudioRoute(for controller: UIViewController) {
        guard model.audioRoute != nil, source === controller, !reported else { return }
        suspendAudioRoute()
    }

    func suspendBluetoothLE(preservePermissionPrompt: Bool) {
        guard model.bluetoothLE != nil, !reported else { return }
        if started {
            runner.suspendBluetoothLE(preservePermissionPrompt: preservePermissionPrompt)
        } else if !preservePermissionPrompt {
            reported = true
            respond(MobileServiceResult(status: "cancelled", message: "Bluetooth operation cancelled."))
        }
    }

    func cancelBluetoothLE(for controller: UIViewController) {
        guard model.bluetoothLE != nil, source === controller, !reported else { return }
        suspendBluetoothLE(preservePermissionPrompt: false)
    }

    func suspendNFC() {
        guard let nfc = model.nfc, !reported else { return }
        if started {
            runner.cancel()
        } else {
            reported = true
            let message = nfc.isWrite ? "NFC tag write cancelled." : "NFC tag read cancelled."
            respond(MobileServiceResult(status: "cancelled", message: message))
        }
    }

    func cancelNFC(for controller: UIViewController) {
        guard model.nfc != nil, source === controller, !reported else { return }
        suspendNFC()
    }

    func cancelClipboardImage(from source: UIViewController?) -> Bool {
        guard !reported, source == nil || self.source === source,
              model.clipboard?.requiresForegroundAdmission == true else { return false }
        reported = true
        runner.cancel()
        // A removed screen releases its Go service when the session closes.
        if source == nil { respond(MobileServiceResult(status: "cancelled")) }
        return true
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) {
        reported = true
        runner.cancel()
        if restoreFocus { focus.restore(source) }
        completion()
    }
}

final class MobileForegroundFocus {
    private weak var input: UIView?
    private let element: Any?

    init(_ source: UIViewController) {
        input = Self.firstResponder(in: source.view)
        element = UIAccessibility.focusedElement(using: .notificationVoiceOver)
    }

    func restore(_ source: UIViewController?) {
        guard source?.viewIfLoaded?.window != nil else { return }
        input?.becomeFirstResponder()
        UIAccessibility.post(notification: .screenChanged, argument: element ?? source?.view)
    }

    private static func firstResponder(in view: UIView) -> UIView? {
        if view.isFirstResponder { return view }
        for child in view.subviews {
            if let input = firstResponder(in: child) { return input }
        }
        return nil
    }
}

enum MobileForegroundDismissal {
    static func dismiss(_ controller: UIViewController?, completion: @escaping () -> Void) {
        guard let controller else { completion(); return }
        if (controller.isBeingDismissed || controller.isBeingPresented), let transition = controller.transitionCoordinator {
            if transition.animate(alongsideTransition: nil, completion: { _ in
                DispatchQueue.main.async { dismiss(controller, completion: completion) }
            }) { return }
        }
        if controller.presentingViewController != nil { controller.dismiss(animated: true, completion: completion) }
        else { completion() }
    }
}
