import UIKit
import Contacts
import ContactsUI
import UserNotifications
import AVFoundation
import SafariServices

public final class GofastrServiceRunner: NSObject, CNContactPickerDelegate, SFSafariViewControllerDelegate {
    private var contactsRequest: MobileContactsRequest?
    private weak var presenter: UIViewController?
    private let openRoute: (String) -> Bool
    private let nativeServices: Bool
    private let admittedAction: Bool
    private let composerImagePasteToken: Int?
    private let allowAudioRouteSelection: Bool
    private let isForegroundActive: () -> Bool
    private let passkeysConfiguration: MobilePasskeysConfiguration
    private let keepAwakeController: MobileKeepAwakeController?
    private let orientationController: MobileScreenOrientationController?
    private let statusBarController: MobileStatusBarController?
    private let brightnessController: MobileWindowBrightnessController?
    private let bluetoothLEController: MobileBluetoothLEController?
    private let mediaControlsController: MobileMediaControlsController?
    private let audioRoutePickerPresenterFactory: ((UIViewController?) -> MobileAudioRoutePickerPresenter)?
    private let nfcProviderFactory: (() -> MobileNFCProvider)?
    private let queue: DispatchQueue
    private let notifications: MobileNotificationCoordinator
    private lazy var clipboardAdapter = MobileClipboardAdapter(
        pasteboard: GofastrSystemPasteboard(),
        isForeground: { [weak self] in self?.clipboardForegroundActive ?? false }
    )
    private var imagePasteProgress: Progress?
    private var settlement = MobileServiceSettlement()
    private var completion: ((String) -> Void)?
    private var controller: UIViewController?
    private var directory: URL?
    private var dismissing = false
    private var scheduling = false
    private var scheduleCancellation: MobileNotificationScheduleCancellation?
    private let calendar = GofastrCalendar()
    private var calendarActive = false
    private var imageScanner: MobileImageScanner?
    private let secureStorage = GofastrSecureStorage()
    private var secureStorageActive = false
    private let location = GofastrLocation(isForeground: { UIApplication.shared.applicationState != .background })
    private var locationActive = false
    private var activeBluetoothLEToken: UUID?
    private var activeBluetoothLEController: MobileBluetoothLEController?
    private var durableServiceActive = false
    private var extensionActive: MobileServiceExtensionFactory.Type?
    private var authentication: MobileAuthentication?
    private var passkeysController: MobilePasskeysController?
    private var nfcController: MobileNFCController?
    private var audioRouteCoordinator: MobileAudioRouteCoordinator?
    private var networkSnapshot: GofastrNetworkSnapshot?
    private var printController: MobilePrintController?
    private lazy var dismissalDelegate = MobileServiceDismissalDelegate { [weak self] presented in
        guard let self, self.controller === presented else { return }
        self.cancel()
    }

    public convenience init(presenter: UIViewController, openRoute: @escaping (String) -> Bool) {
        self.init(presenter: presenter, openRoute: openRoute, nativeServices: false, admittedAction: false)
    }

    init(presenter: UIViewController, openRoute: @escaping (String) -> Bool, nativeServices: Bool, admittedAction: Bool = false,
         isForegroundActive: @escaping () -> Bool = { UIApplication.shared.applicationState == .active },
         allowAudioRouteSelection: Bool? = nil,
         passkeysConfiguration: MobilePasskeysConfiguration = .disabled,
         keepAwakeController: MobileKeepAwakeController? = nil,
         orientationController: MobileScreenOrientationController? = nil,
         statusBarController: MobileStatusBarController? = nil,
         brightnessController: MobileWindowBrightnessController? = nil,
         bluetoothLEController: MobileBluetoothLEController? = nil,
         mediaControlsController: MobileMediaControlsController? = nil,
         composerImagePasteToken: Int? = nil,
         audioRoutePickerPresenterFactory: ((UIViewController?) -> MobileAudioRoutePickerPresenter)? = nil,
         nfcProviderFactory: (() -> MobileNFCProvider)? = nil,
         queue: DispatchQueue? = nil,
         clipboardAdapter: MobileClipboardAdapter? = nil,
         notificationCoordinator: MobileNotificationCoordinator = .shared) {
        self.presenter = presenter
        self.openRoute = openRoute
        self.nativeServices = nativeServices
        self.admittedAction = admittedAction
        self.composerImagePasteToken = composerImagePasteToken
        self.allowAudioRouteSelection = allowAudioRouteSelection ?? nativeServices
        self.passkeysConfiguration = passkeysConfiguration
        self.keepAwakeController = keepAwakeController
        self.orientationController = orientationController
        self.statusBarController = statusBarController
        self.brightnessController = brightnessController
        self.bluetoothLEController = bluetoothLEController
        self.mediaControlsController = mediaControlsController
        self.audioRoutePickerPresenterFactory = audioRoutePickerPresenterFactory
        self.nfcProviderFactory = nfcProviderFactory
        self.queue = queue ?? DispatchQueue(label: "gofastr.native.services", qos: .userInitiated)
        self.notifications = notificationCoordinator
        self.isForegroundActive = isForegroundActive
        super.init()
        if let clipboardAdapter { self.clipboardAdapter = clipboardAdapter }
        MobileNotificationRouter.shared.install(openRoute)
    }

    static var microphoneRecordingAvailable: Bool {
        let purpose = Bundle.main.object(forInfoDictionaryKey: "NSMicrophoneUsageDescription") as? String
        return purpose?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
    }

    static func nativeCapabilities() -> [String: String] {
        nativeCapabilities(passkeys: .disabled)
    }

    static func nativeCapabilities(passkeys: MobilePasskeysConfiguration) -> [String: String] {
        let widgetsEnabled = Bundle.main.object(forInfoDictionaryKey: "GofastrWidgets") as? Bool == true
        return capabilities().merging([
            "repeating-notifications/v1": "available",
            "notification-actions/v1": "available",
            "widget-actions/v1": widgetsEnabled ? "available" : "unavailable",
            "quick-actions/v1": "available",
            "spotlight/v1": "available",
            "open-url/v1": "available",
            "app-settings/v1": "available",
            "keep-awake/v1": keepAwakeOperations.isEmpty ? "unavailable" : "available",
            "screen-orientation/v1": screenOrientationOperations.isEmpty ? "unavailable" : "available",
            "status-bar/v1": statusBarOperations.isEmpty ? "unavailable" : "available",
            "window-brightness/v1": windowBrightnessOperations.isEmpty ? "unavailable" : "available",
            "bluetooth-le/v1": bluetoothLEOperations.isEmpty ? "unavailable" : "available",
            "media-controls/v1": "available",
            "system-handoff/v1": handoffOperations.isEmpty ? "unavailable" : "available",
            "ar/v1": "available",
            "audio/v1": "available",
            "store-review/v1": "available",
            "passkeys/v1": passkeys.isAvailable ? "available" : "unavailable",
            "nfc/v1": nfcOperations.isEmpty ? "unavailable" : "available",
            "print/v1": GofastrPrint.isPrintingAvailable ? "available" : "unavailable",
            "background-jobs/v1": GofastrNamedBackgroundJobs.enabled ? "available" : "unavailable"
        ]) { _, native in native }
            .merging(speechCapabilities.facts) { _, native in native }
    }

    static var keepAwakeOperations: [String] {
        MobileKeepAwakeEnvironment.advertisedOperations
    }

    static var screenOrientationOperations: [String] {
        MobileScreenOrientationEnvironment.advertisedOperations
    }

    static var statusBarOperations: [String] {
        MobileStatusBarEnvironment.advertisedOperations
    }

    static var windowBrightnessOperations: [String] {
        MobileWindowBrightnessEnvironment.advertisedOperations
    }

    static var bluetoothLEOperations: [String] {
        MobileBluetoothLEEnvironment.advertisedOperations
    }

    static var nfcOperations: [String] {
        MobileNFCEnvironment.advertisedOperations
    }

    static var handoffOperations: [String] {
        MobileSystemHandoffRequest.operations(canOpen: UIApplication.shared.canOpenURL)
    }

    private static var speechCapabilities: MobileSpeechCapabilities {
        MobileSpeechCapabilities(
            microphonePurpose: Bundle.main.object(forInfoDictionaryKey: "NSMicrophoneUsageDescription") as? String,
            recognitionPurpose: Bundle.main.object(forInfoDictionaryKey: "NSSpeechRecognitionUsageDescription") as? String
        )
    }

    public static func capabilities() -> [String: String] {
        let iap: String
        if #available(iOS 15.0, *) { iap = "available" } else { iap = "unavailable" }
        return ["browser/v1": "available", "contacts/v1": "available", "notifications/v1": "available", "sharing/v1": "available", "clipboard/v1": "available",
                "network/v1": "available", "deviceinfo/v1": "available",
                "iap/v1": iap,
                "scanner/v1": MobileScannerController.operations.isEmpty ? "unavailable" : "available",
                "calendar/v1": GofastrCalendar.enabled ? "available" : "unavailable",
                "push/v1": GofastrPush.enabled ? "available" : "unavailable",
                "secure-storage/v1": GofastrSecureStorage.enabled ? "available" : "unavailable",
                "location/v1": GofastrLocation.enabled ? "available" : "unavailable",
                "incoming-shares/v1": Bundle.main.object(forInfoDictionaryKey: "GofastrReceiveShares") as? Bool == true ? "available" : "unavailable",
                "widgets/v1": Bundle.main.object(forInfoDictionaryKey: "GofastrWidgets") as? Bool == true ? "available" : "unavailable",
                "sign-in-with-apple/v1": MobileAuthentication.appleEnabled ? "available" : "unavailable",
                "oauth-web-login/v1": "available",
                "background-refresh/v1": GofastrBackgroundRefresh.enabled ? "available" : "unavailable",
                "audio/v1": microphoneRecordingAvailable ? "available" : "unavailable"]
    }

    public func perform(requestJSON: String, completion: @escaping (String) -> Void) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.perform(requestJSON: requestJSON, completion: completion) }
            return
        }
        guard !dismissing, let token = settlement.begin() else {
            completion(MobileServiceResult(status: "failed", message: "Another device service is active.").json)
            return
        }
        self.completion = completion
        guard requestJSON.utf8.count <= MobileServiceBounds.maximumJSON else {
            finish(token, MobileServiceResult(status: "failed", message: MobileServiceFailure.tooLarge.localizedDescription))
            return
        }
        MobileNotificationRouter.shared.flush()
        let allowNativeServices = nativeServices
        let allowPasskeys = passkeysConfiguration.isAvailable
        queue.async {
            let decoded = Result { () throws -> MobileServiceRequest in
                let request = try JSONDecoder().decode(MobileServiceRequest.self, from: Data(requestJSON.utf8))
                if !allowNativeServices, request.passkey != nil || request.audioRoute != nil || request.appSettings != nil || request.quickActions != nil || request.spotlight != nil || request.keepAwake != nil || request.orientation != nil || request.statusBar != nil || request.brightness != nil || request.backgroundJob != nil || request.bluetoothLE != nil || request.nfc != nil || request.mediaControls != nil {
                    throw MobileServiceFailure.unsupported
                }
                if request.passkey != nil, !allowPasskeys {
                    throw MobileServiceFailure.unsupported
                }
                if !allowNativeServices, request.clipboard?.requiresForegroundAdmission == true {
                    throw MobileServiceFailure.unsupported
                }
                if !allowNativeServices, let notification = request.notification,
                   !(notification.actions ?? []).isEmpty || notification.badgeCount != nil || notification.attachment != nil || !(notification.repeat ?? "").isEmpty {
                    throw MobileServiceFailure.unsupported
                }
                try request.validate()
                return request
            }
            DispatchQueue.main.async {
                guard self.settlement.active == token else { return }
                switch decoded {
                case .failure(let error):
                    let status = (error as? MobileServiceFailure) == .unsupported ? "unsupported" : "failed"
                    self.finish(token, MobileServiceResult(status: status, message: error.localizedDescription))
                case .success(let request): self.execute(request, token: token)
                }
            }
        }
    }

    public func cancel() {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.cancel() }; return }
        guard let token = settlement.active else { return }
        if let ar = controller as? MobileARPlacementController { ar.cancel(); return }
        if let printController { printController.cancel(); return }
        if let imageScanner { imageScanner.cancel(); return }
        if let scanner = (controller as? UINavigationController)?.viewControllers.first as? MobileScannerController { scanner.cancel(); return }
        if let speech = (controller as? UINavigationController)?.viewControllers.first as? MobileSpeechController { speech.cancel(); return }
        if calendarActive { calendar.cancel(); return }
        if secureStorageActive { secureStorage.cancel(); return }
        if locationActive { location.cancel(); return }
        if let bleToken = activeBluetoothLEToken, let bleController = activeBluetoothLEController {
            activeBluetoothLEToken = nil
            activeBluetoothLEController = nil
            if bleController.cancel(token: bleToken) { return }
        }
        if let authentication { authentication.cancel(); return }
        if let passkeysController { passkeysController.cancel(); return }
        if let nfcController { nfcController.cancel(); return }
        if let audioRouteCoordinator { audioRouteCoordinator.cancel(); return }
        if durableServiceActive { return }
        if let extensionActive { extensionActive.cancel(); return }
        if let scheduleCancellation {
            scheduleCancellation.cancel()
            if scheduling { return }
        }
        finish(token, MobileServiceResult(status: "cancelled", message: "Device service cancelled."))
    }

    func suspendAR(preservePermissionPrompt: Bool) {
        if let ar = controller as? MobileARPlacementController {
            ar.suspend(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            cancel()
        }
    }

    func suspendBluetoothLE(preservePermissionPrompt: Bool) {
        if let bleController = activeBluetoothLEController, activeBluetoothLEToken != nil {
            bleController.suspend(preservePermissionPrompt: preservePermissionPrompt)
        } else if !preservePermissionPrompt {
            cancel()
        }
    }

    private func execute(_ request: MobileServiceRequest, token: UUID) {
        if !nativeServices, request.speech != nil || request.openURL != nil || request.ar != nil || request.handoff != nil || request.print != nil || request.storeReview != nil || request.passkey != nil || request.audioRoute != nil || request.keepAwake != nil || request.orientation != nil || request.statusBar != nil || request.brightness != nil || request.bluetoothLE != nil || request.nfc != nil || request.mediaControls != nil {
            finish(token, MobileServiceResult(status: "unsupported", message: "This device service requires the native iOS renderer."))
            return
        }
        if !nativeServices, let notification = request.notification,
           !(notification.actions ?? []).isEmpty || notification.badgeCount != nil || notification.attachment != nil || !(notification.repeat ?? "").isEmpty {
            finish(token, MobileServiceResult(status: "unsupported", message: "This device service requires the native iOS renderer."))
            return
        }
        if let keepAwake = request.keepAwake {
            guard let presenter,
                  let controller = keepAwakeController ?? (presenter as? NativeScreenController)?.keepAwakeController else {
                finish(token, MobileServiceResult(status: "cancelled", message: "The screen left the foreground."))
                return
            }
            let owner: AnyHashable = (presenter as? NativeScreenController).map { AnyHashable($0.keepAwakeOwner) } ?? AnyHashable(ObjectIdentifier(presenter))
            let canApply = canPresent && presenter.viewIfLoaded?.window != nil && presenter.presentedViewController == nil
            finish(token, controller.perform(keepAwake, owner: owner, canApply: canApply, supportsKeepAwake: MobileKeepAwakeEnvironment.supportsKeepAwake))
            return
        }
        if let orientation = request.orientation {
            guard let presenter,
                  let controller = orientationController ?? (presenter as? NativeScreenController)?.orientationController else {
                finish(token, MobileServiceResult(status: "cancelled", message: "The screen left the foreground."))
                return
            }
            let owner: AnyHashable = (presenter as? NativeScreenController).map { AnyHashable($0.keepAwakeOwner) } ?? AnyHashable(ObjectIdentifier(presenter))
            let window = presenter.viewIfLoaded?.window
            let canApply = canPresent && window != nil && presenter.presentedViewController == nil
            let declared = MobileScreenOrientationEnvironment.declaredMask()
            let result = controller.perform(
                orientation,
                owner: owner,
                canApply: canApply,
                supportsGeometryUpdate: MobileScreenOrientationEnvironment.supportsGeometryUpdate,
                isFullScreenScene: MobileScreenOrientationEnvironment.isFullScreenScene(window: window, presenter: presenter),
                declared: declared,
                applyMask: { [weak window] mask, onRejected in
                    MobileScreenOrientationEnvironment.applyMask(mask, in: window, onRejected: onRejected)
                },
                refreshAfterRollback: { [weak window] in
                    MobileScreenOrientationEnvironment.refreshSupportedOrientations(in: window)
                }
            )
            finish(token, result)
            return
        }
        if let statusBar = request.statusBar {
            guard let presenter,
                  let controller = statusBarController ?? (presenter as? NativeScreenController)?.statusBarController else {
                finish(token, MobileServiceResult(status: "cancelled", message: "The screen left the foreground."))
                return
            }
            let owner: AnyHashable = (presenter as? NativeScreenController).map { AnyHashable($0.keepAwakeOwner) } ?? AnyHashable(ObjectIdentifier(presenter))
            let window = presenter.viewIfLoaded?.window
            let canApply = canPresent && window != nil && presenter.presentedViewController == nil
            let result = controller.perform(
                statusBar,
                owner: owner,
                canApply: canApply,
                viewControllerBased: MobileStatusBarEnvironment.isViewControllerBased,
                supportsStatusBar: MobileStatusBarEnvironment.supportsStatusBar,
                controlsStatusBarAppearance: MobileStatusBarEnvironment.controlsStatusBarAppearance(for: presenter),
                applyAppearance: { [weak presenter, weak window] in
                    MobileStatusBarEnvironment.refreshStatusBarAppearance(from: presenter, in: window)
                }
            )
            finish(token, result)
            return
        }
        if let brightness = request.brightness {
            guard let presenter,
                  let controller = brightnessController ?? (presenter as? NativeScreenController)?.brightnessController else {
                finish(token, MobileServiceResult(status: "cancelled", message: "The screen left the foreground."))
                return
            }
            let owner: AnyHashable = (presenter as? NativeScreenController).map { AnyHashable($0.keepAwakeOwner) } ?? AnyHashable(ObjectIdentifier(presenter))
            let window = presenter.viewIfLoaded?.window
            let canApply = canPresent && window != nil && presenter.presentedViewController == nil
            let result = controller.perform(
                brightness,
                owner: owner,
                canApply: canApply,
                supportsDisplayBrightness: MobileWindowBrightnessEnvironment.supportsDisplayBrightness,
                isFullScreenScene: MobileWindowBrightnessEnvironment.isFullScreenScene(window: window, presenter: presenter),
                hasScreen: MobileWindowBrightnessEnvironment.screen(for: window) != nil,
                readBrightness: { MobileWindowBrightnessEnvironment.readBrightness(for: window) },
                writeBrightness: { MobileWindowBrightnessEnvironment.writeBrightness($0, for: window) }
            )
            finish(token, result)
            return
        }
        if let bluetoothLE = request.bluetoothLE {
            guard let presenter,
                  let controller = bluetoothLEController ?? (presenter as? NativeScreenController)?.bluetoothLEController else {
                finish(token, MobileBluetoothLEController.cancelled())
                return
            }
            let owner: AnyHashable = (presenter as? NativeScreenController).map { AnyHashable($0.keepAwakeOwner) } ?? AnyHashable(ObjectIdentifier(presenter))
            let canApply = canPresent && presenter.viewIfLoaded?.window != nil && presenter.presentedViewController == nil
            let foregroundCheck: () -> Bool = { [weak presenter] in
                guard let presenter, presenter.viewIfLoaded?.window != nil,
                      presenter.presentedViewController == nil,
                      UIApplication.shared.applicationState == .active else { return false }
                if let scene = presenter.viewIfLoaded?.window?.windowScene,
                   scene.activationState != .foregroundActive { return false }
                if let screen = presenter as? NativeScreenController {
                    return screen.isBluetoothLEForegroundOwner
                }
                return true
            }
            activeBluetoothLEController = controller
            activeBluetoothLEToken = controller.perform(
                bluetoothLE,
                owner: owner,
                canApply: canApply,
                isForeground: foregroundCheck
            ) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.activeBluetoothLEToken = nil
                self.activeBluetoothLEController = nil
                self.finish(token, result)
            }
            if activeBluetoothLEToken == nil {
                activeBluetoothLEController = nil
            }
            return
        }
        if let mediaControls = request.mediaControls {
            guard let presenter,
                  let controller = mediaControlsController ?? (presenter as? NativeScreenController)?.mediaControlsController else {
                finish(token, MobileServiceResult(status: "cancelled", message: "The screen left the foreground."))
                return
            }
            let canApply = canPresent && presenter.viewIfLoaded?.window != nil && presenter.presentedViewController == nil
            let result = controller.perform(
                mediaControls,
                canApply: canApply,
                supportsBackgroundAudio: MobileMediaControlsEnvironment.supportsBackgroundAudio
            )
            finish(token, result)
            return
        }
        if let speech = request.speech, speech.isStatus {
            let status = GofastrSpeechProvider().status(speech, configuration: Self.speechCapabilities)
            finish(token, MobileServiceResult(status: "completed", speechCapabilities: status))
            return
        }
        if let storeReview = request.storeReview {
            if nativeServices && canPresent { releasePresentingScreenOverrides() }
            MobileStoreReviewCoordinator.perform(
                storeReview,
                nativeServices: nativeServices,
                admittedAction: admittedAction,
                isForegroundActive: isForegroundActive(),
                provider: GofastrStoreReviewProvider(presenter: presenter)
            ) { [weak self] result in
                self?.finish(token, result)
            }
            return
        }
        if let passkey = request.passkey {
            performPasskeys(passkey, token: token)
            return
        }
        if let nfc = request.nfc {
            performNFC(nfc, token: token)
            return
        }
        if let audioRoute = request.audioRoute {
            performAudioRoute(audioRoute, token: token)
            return
        }
        if let ar = request.ar { performAR(ar, token: token); return }
        if let printRequest = request.print { performPrint(printRequest, token: token); return }
        if request.network != nil {
            let snapshot = GofastrNetworkSnapshot()
            networkSnapshot = snapshot
            snapshot.start { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.networkSnapshot = nil
                self.finish(token, result)
            }
            return
        }
        if let deviceInfo = request.deviceInfo {
            finish(token, MobileServiceResult(status: "completed", deviceInfo: GofastrDeviceSnapshot.read(deviceInfo)))
            return
        }
        if let locationRequest = request.location {
            locationActive = true
            location.perform(locationRequest) { [weak self] result in
                self?.locationActive = false
                self?.finish(token, result)
            }
            return
        }
        if let request = request.calendar {
            calendarActive = true
            calendar.perform(request, presentEditor: { [weak self] editor in
                guard let self, self.settlement.active == token,
                      let presenter = self.presenter, presenter.viewIfLoaded?.window != nil,
                      presenter.presentedViewController == nil else { return false }
                self.controller = editor
                presenter.present(editor, animated: true)
                editor.presentationController?.delegate = self.dismissalDelegate
                return true
            }) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.calendarActive = false
                self.finish(token, result)
            }
            return
        }
        if let push = request.push {
            guard Self.capabilities()["push/v1"] == "available" else { finish(token, MobileServiceResult(status: "unsupported")); return }
            durableServiceActive = true
            GofastrPush.perform(push) { [weak self] result in
                self?.durableServiceActive = false
                self?.finish(token, result)
            }
            return
        }
        if let iap = request.iap {
            guard #available(iOS 15.0, *) else {
                finish(token, MobileServiceResult(status: "unsupported", message: "In-app purchases require iOS 15 or later."))
                return
            }
            if iap.operation == .purchase || iap.operation == .sync {
                releasePresentingScreenOverrides()
            }
            durableServiceActive = true
            Task { @MainActor in
                let result = await GofastrStoreKit.shared.perform(iap, presenter: self.presenter)
                self.durableServiceActive = false
                self.finish(token, result)
            }
            return
        }
        if let secure = request.secureStorage {
            secureStorageActive = true
            secureStorage.perform(secure) { [weak self] result in
                self?.secureStorageActive = false
                self?.finish(token, result)
            }
            return
        }
        if let incoming = request.incomingShare {
            guard Self.capabilities()["incoming-shares/v1"] == "available" else { finish(token, MobileServiceResult(status: "unsupported")); return }
            durableServiceActive = true
            MobileIncomingShares(groupIdentifier: Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? "").perform(incoming) { [weak self] result in self?.finishDictionary(token, result) }
            return
        }
        if let widget = request.widget {
            guard Self.capabilities()["widgets/v1"] == "available" else { finish(token, MobileServiceResult(status: "unsupported")); return }
            if !(widget.snapshot?.actions ?? []).isEmpty, !nativeServices {
                finish(token, MobileServiceResult(status: "unsupported", message: "Interactive widget actions require the native iOS renderer."))
                return
            }
            durableServiceActive = true
            MobileWidgetStore(appGroup: Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? "").perform(widget) { [weak self] result in self?.finishDictionary(token, result) }
            return
        }
        if let quickActions = request.quickActions {
            guard nativeServices else { finish(token, MobileServiceResult(status: "unsupported", message: "Quick actions require the native iOS renderer.")); return }
            durableServiceActive = true
            MobileQuickActionsStore.perform(quickActions) { [weak self] result in self?.finishDictionary(token, result) }
            return
        }
        if let spotlight = request.spotlight {
            guard nativeServices else { finish(token, MobileServiceResult(status: "unsupported", message: "Spotlight indexing requires the native iOS renderer.")); return }
            #if canImport(CoreSpotlight) && os(iOS)
            durableServiceActive = true
            MobileSpotlightStore(appGroup: Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? "").perform(spotlight) { [weak self] result in self?.finishDictionary(token, result) }
            #else
            finish(token, MobileServiceResult(status: "unsupported"))
            #endif
            return
        }
        if let refresh = request.refresh {
            durableServiceActive = true
            GofastrBackgroundRefresh.perform(refresh) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.durableServiceActive = false
                self.finish(token, result)
            }
            return
        }
        if let backgroundJob = request.backgroundJob {
            guard nativeServices else {
                finish(token, MobileServiceResult(status: "unsupported", message: "Named background jobs require the native iOS renderer."))
                return
            }
            durableServiceActive = true
            GofastrNamedBackgroundJobs.perform(backgroundJob) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.durableServiceActive = false
                self.finish(token, result)
            }
            return
        }
        if let operation = request.`extension` {
            let available = presenter.flatMap { $0.viewIfLoaded?.window != nil && $0.presentedViewController == nil ? $0 : nil }
            extensionActive = MobileServiceExtensions.factory(for: operation.name)
            let context = MobileServiceExtensionContext(admittedAction: admittedAction, isForegroundActive: isForegroundActive)
            MobileServiceExtensions.perform(operation, presenter: available, context: context) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.extensionActive = nil
                self.finish(token, result)
            }
            return
        }
        if let notification = request.notification { performNotification(notification, token: token); return }
        if let clipboard = request.clipboard {
            if request.id == MobileComposerImagePaste.id, clipboard.operation == "read-files" {
                guard nativeServices, canPresent, clipboardForegroundActive,
                      let screen = presenter as? NativeScreenController,
                      let paste = screen.takeComposerImagePaste(token: composerImagePasteToken) else {
                    finish(token, MobileServiceResult(status: "cancelled"))
                    return
                }
                imagePasteProgress = paste.load { [weak self, weak screen] result in
                    guard let self, self.settlement.active == token else { return }
                    // A permission prompt can briefly deactivate the scene. Backgrounding cancels the clipboard task.
                    let active = self.clipboardForegroundActive && screen?.canAcceptComposerImagePaste == true
                    self.finish(token, active ? result : MobileServiceResult(status: "cancelled"))
                }
                return
            }
            performClipboard(clipboard, token: token)
            return
        }
        if request.openURL != nil || request.handoff != nil || request.appSettings != nil {
            // UIKit owns the handoff once submitted. Wait for its result.
            durableServiceActive = true
            let open: (URL, @escaping (Bool) -> Void) -> Void = { url, completed in
                UIApplication.shared.open(url, options: [:], completionHandler: completed)
            }
            let settle: (MobileServiceResult) -> Void = { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.durableServiceActive = false
                self.finish(token, result)
            }
            request.appSettings?.perform(canPresent: canPresent, open: { callback in
                guard let target = URL(string: UIApplication.openSettingsURLString) else {
                    callback(false)
                    return
                }
                open(target, callback)
            }, completion: settle)
            request.openURL?.perform(open: open, completion: settle)
            request.handoff?.perform(open: open, completion: settle)
            return
        }
        guard let presenter, let window = presenter.viewIfLoaded?.window, presenter.presentedViewController == nil else {
            finish(token, MobileServiceResult(status: "failed", message: "The service has no available foreground presenter."))
            return
        }
        if let contacts = request.contacts { performContacts(contacts, token: token, presenter: presenter) }
        else if let share = request.share { performShare(share, token: token, presenter: presenter) }
        else if let browser = request.browser { performBrowser(browser, presenter: presenter) }
        else if let audio = request.audio { performAudio(audio, token: token, presenter: presenter) }
        else if let speech = request.speech {
            guard speech.operation == .speak || Self.speechCapabilities.recognitionConfigured else {
                finish(token, MobileServiceResult(status: "unsupported", message: "Dictation requires microphone and speech recognition purpose text."))
                return
            }
            guard MobileSpeechController.isActive(window.windowScene) else {
                finish(token, MobileServiceResult(status: "cancelled", message: "Speech needs an active foreground window."))
                return
            }
            let activity = MobileSpeechController(speech, scene: window.windowScene) { [weak self] result in self?.finish(token, result) }
            let navigation = UINavigationController(rootViewController: activity)
            navigation.modalPresentationStyle = .formSheet
            navigation.isModalInPresentation = true
            controller = navigation
            presenter.present(navigation, animated: true)
            navigation.presentationController?.delegate = dismissalDelegate
        }
        else if let scan = request.scan {
            guard canPresent else {
                finish(token, MobileServiceResult(status: "cancelled", message: Self.scanRequiresAction))
                return
            }
            guard UIApplication.shared.applicationState != .background, window.windowScene?.activationState != .background else {
                finish(token, MobileServiceResult(status: "cancelled"))
                return
            }
            guard let mode = scan.selectedMode(in: MobileScannerController.operations) else {
                finish(token, MobileServiceResult(status: "unsupported", message: "The requested scan mode is unavailable."))
                return
            }
            if mode == .image {
                let scanner = MobileImageScanner(request: scan) { [weak self] result in
                    guard let self, self.settlement.active == token else { return }
                    self.imageScanner = nil
                    self.finish(token, result)
                }
                let picker = scanner.makePicker()
                imageScanner = scanner
                controller = picker
                presenter.present(picker, animated: true)
                picker.presentationController?.delegate = dismissalDelegate
            } else {
                let scanner = MobileScannerController(request: scan) { [weak self] result in self?.finish(token, result) }
                let navigation = UINavigationController(rootViewController: scanner)
                navigation.isModalInPresentation = true
                controller = navigation
                presenter.present(navigation, animated: true)
                navigation.presentationController?.delegate = dismissalDelegate
            }
        }
        else if let signIn = request.authentication {
            releasePresentingScreenOverrides()
            let task = MobileAuthentication(anchor: window) { [weak self] result in
                guard let self, self.settlement.active == token else { return }
                self.authentication = nil
                self.finish(token, result)
            }
            authentication = task
            task.start(signIn)
        }
    }

    static let scanRequiresAction = "Barcode scanning requires a user action."
    static let arRequiresAction = "AR placement requires a user action."

    /// Scan and AR placement UI opens only for the action that produced the
    /// request (not a continuation or deferred reply) while its screen is
    /// still in the foreground. Same meaning as MobileServiceExtensionContext.canPresent.
    private var canPresent: Bool { admittedAction && isForegroundActive() }

    private func releasePresentingScreenOverrides() {
        guard let presenter else { return }
        if let screen = presenter as? NativeScreenController {
            screen.releaseScreenOverrides()
            return
        }
        let owner = AnyHashable(ObjectIdentifier(presenter))
        let window = presenter.viewIfLoaded?.window
        keepAwakeController?.release(owner: owner)
        if let orientationController {
            orientationController.release(owner: owner, declared: MobileScreenOrientationEnvironment.declaredMask()) { [weak window] mask, onRejected in
                MobileScreenOrientationEnvironment.applyMask(mask, in: window, onRejected: onRejected)
            }
        }
        if let statusBarController {
            statusBarController.release(owner: owner) { [weak presenter, weak window] in
                MobileStatusBarEnvironment.refreshStatusBarAppearance(from: presenter, in: window)
            }
        }
        if let brightnessController {
            brightnessController.release(
                owner: owner,
                readBrightness: { MobileWindowBrightnessEnvironment.readBrightness(for: window) },
                writeBrightness: { MobileWindowBrightnessEnvironment.writeBrightness($0, for: window) }
            )
        }
    }

    private var clipboardForegroundActive: Bool {
        guard let presenter, let window = presenter.viewIfLoaded?.window,
              presenter.presentedViewController == nil else { return false }
        if let scene = window.windowScene {
            return scene.activationState == .foregroundActive
        }
        return UIApplication.shared.applicationState == .active
    }

    private func performClipboard(_ clipboard: MobileClipboardRequest, token: UUID) {
        clipboardAdapter.perform(
            clipboard,
            admittedAction: admittedAction,
            allowImage: nativeServices,
            allowFiles: nativeServices,
            isActive: { [weak self] in self?.settlement.active == token },
            offMain: { [queue] work in queue.async(execute: work) },
            onMain: { work in DispatchQueue.main.async(execute: work) }
        ) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.finish(token, result)
        }
    }

    private func performBrowser(_ request: MobileBrowserRequest, presenter: UIViewController) {
        precondition(Thread.isMainThread)
        guard let url = URL(string: request.url) else { return }
        let configuration = SFSafariViewController.Configuration()
        configuration.entersReaderIfAvailable = request.readerMode ?? false
        let browser = SFSafariViewController(url: url, configuration: configuration)
        browser.dismissButtonStyle = request.dismissLabel == "close" ? .close : request.dismissLabel == "cancel" ? .cancel : .done
        browser.delegate = self
        browser.view.accessibilityIdentifier = "gofastr.browser"
        controller = browser
        presenter.present(browser, animated: true)
    }

    public func safariViewControllerDidFinish(_ controller: SFSafariViewController) {
        precondition(Thread.isMainThread)
        guard self.controller === controller, let token = settlement.active else { return }
        finish(token, MobileServiceResult(status: "completed"))
    }

    private func finishDictionary(_ token: UUID, _ value: [String: Any]) {
        guard settlement.active == token else { return }
        durableServiceActive = false
        guard let data = try? JSONSerialization.data(withJSONObject: value),
              let result = try? JSONDecoder().decode(MobileServiceResult.self, from: data) else {
            finish(token, MobileServiceResult(status: "failed")); return
        }
        finish(token, result)
    }

    private func performContacts(_ request: MobileContactsRequest, token: UUID, presenter: UIViewController) {
        contactsRequest = request
        let picker = CNContactPickerViewController()
        let keys = ["phone": CNContactPhoneNumbersKey, "email": CNContactEmailAddressesKey, "postal": CNContactPostalAddressesKey, "organization": CNContactOrganizationNameKey]
        picker.displayedPropertyKeys = (request.fields ?? []).compactMap { keys[$0] }
        picker.delegate = self
        controller = picker
        presenter.present(picker, animated: true)
        picker.presentationController?.delegate = dismissalDelegate
    }

    public override func responds(to selector: Selector!) -> Bool {
        if selector == NSSelectorFromString("contactPicker:didSelectContacts:") {
            return contactsRequest?.multiple == true
        }
        if selector == NSSelectorFromString("contactPicker:didSelectContact:") { return contactsRequest?.multiple != true }
        return super.responds(to: selector)
    }

    public func contactPickerDidCancel(_ picker: CNContactPickerViewController) {
        guard controller === picker else { return }
        cancel()
    }
    public func contactPicker(_ picker: CNContactPickerViewController, didSelect contact: CNContact) { selectedContacts([contact], picker: picker) }
    public func contactPicker(_ picker: CNContactPickerViewController, didSelect contacts: [CNContact]) { selectedContacts(contacts, picker: picker) }

    private func selectedContacts(_ contacts: [CNContact], picker: CNContactPickerViewController) {
        guard controller === picker, let request = contactsRequest, let token = settlement.active else { return }
        let fields = Set(request.fields ?? [])
        func bounded(_ value: String, maximum: Int = 512, multiline: Bool = false) -> String {
            var result = ""
            for scalar in value.unicodeScalars {
                if CharacterSet.controlCharacters.contains(scalar) && !(multiline && (scalar == "\n" || scalar == "\t")) { continue }
                guard result.utf8.count + scalar.utf8.count <= maximum else { break }
                result.unicodeScalars.append(scalar)
            }
            return result
        }
        let selection = MobileContactSelection(contacts: contacts.prefix(request.multiple ? 50 : 1).map { contact in
            var value = MobileContact(id: bounded(contact.identifier), givenName: bounded(contact.givenName), familyName: bounded(contact.familyName))
            if fields.contains("organization"), contact.isKeyAvailable(CNContactOrganizationNameKey) { value.organization = bounded(contact.organizationName) }
            if fields.contains("phone"), contact.isKeyAvailable(CNContactPhoneNumbersKey) {
                value.phones = contact.phoneNumbers.prefix(20).map { MobileContactLabeled(label: bounded(CNLabeledValue<NSString>.localizedString(forLabel: $0.label ?? "")), value: bounded($0.value.stringValue)) }
            }
            if fields.contains("email"), contact.isKeyAvailable(CNContactEmailAddressesKey) {
                value.emails = contact.emailAddresses.prefix(20).map { MobileContactLabeled(label: bounded(CNLabeledValue<NSString>.localizedString(forLabel: $0.label ?? "")), value: bounded($0.value as String)) }
            }
            if fields.contains("postal"), contact.isKeyAvailable(CNContactPostalAddressesKey) {
                value.postal = contact.postalAddresses.prefix(20).map { bounded(CNPostalAddressFormatter.string(from: $0.value, style: .mailingAddress), maximum: 2048, multiline: true) }
            }
            return value
        })
        do {
            try request.accept(selection)
            finish(token, MobileServiceResult(status: "completed", contacts: selection))
        } catch {
            finish(token, MobileServiceResult(status: "failed", message: "The contact selection is invalid."))
        }
    }

    private func performShare(_ request: MobileShareRequest, token: UUID, presenter: UIViewController) {
        queue.async {
            let prepared = Result { try request.prepare() }
            DispatchQueue.main.async {
                guard self.settlement.active == token else {
                    if case .success(let result) = prepared { self.remove(result.0) }
                    return
                }
                switch prepared {
                case .failure(let error): self.finish(token, MobileServiceResult(status: "failed", message: error.localizedDescription))
                case .success(let result):
                    self.directory = result.0
                    var items: [Any] = []
                    if let text = request.text, !text.isEmpty { items.append(text) }
                    items.append(contentsOf: result.1)
                    let sheet = UIActivityViewController(activityItems: items, applicationActivities: nil)
                    sheet.title = request.title
                    sheet.popoverPresentationController?.sourceView = presenter.view
                    sheet.popoverPresentationController?.sourceRect = CGRect(x: presenter.view.bounds.midX, y: presenter.view.bounds.midY, width: 1, height: 1)
                    sheet.completionWithItemsHandler = { [weak self = self] _, completed, _, error in
                        DispatchQueue.main.async {
                            self?.finish(token, MobileServiceResult(status: error != nil ? "failed" : completed ? "completed" : "cancelled", message: error?.localizedDescription))
                        }
                    }
                    self.controller = sheet
                    presenter.present(sheet, animated: true)
                    sheet.presentationController?.delegate = self.dismissalDelegate
                }
            }
        }
    }

    private func performAudio(_ request: MobileAudioRequest, token: UUID, presenter: UIViewController) {
        guard Self.microphoneRecordingAvailable else {
            finish(token, MobileServiceResult(status: "unsupported", message: "Microphone purpose text is missing."))
            return
        }
        let audio = MobileAudioRecorderController(request: request, queue: queue) { [weak self] result in
            self?.finish(token, result)
        }
        let navigation = UINavigationController(rootViewController: audio)
        navigation.isModalInPresentation = true
        controller = navigation
        presenter.present(navigation, animated: true)
        navigation.presentationController?.delegate = dismissalDelegate
    }

    private func performAudioRoute(_ request: MobileAudioRouteSelectionRequest, token: UUID) {
        if nativeServices && allowAudioRouteSelection && canPresent { releasePresentingScreenOverrides() }
        let coordinator = MobileAudioRouteCoordinator()
        audioRouteCoordinator = coordinator
        let routePresenter = audioRoutePickerPresenterFactory?(presenter) ?? GofastrAudioRoutePickerPresenter(
            presenter: presenter,
            isForegroundActive: { [weak self] in self?.isForegroundActive() ?? false }
        )
        coordinator.perform(
            request,
            nativeServices: nativeServices,
            allowRouteSelection: allowAudioRouteSelection,
            admittedAction: admittedAction,
            isForegroundActive: isForegroundActive(),
            presenter: routePresenter
        ) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.audioRouteCoordinator = nil
            self.finish(token, result)
        }
    }

    private func performAR(_ request: MobileARRequest, token: UUID) {
        let capabilities = MobileARWorld.capabilities
        if request.operation == .check {
            finish(token, MobileServiceResult(status: "completed", ar: MobileARResult(availability: capabilities.availability)))
            return
        }
        guard canPresent else {
            finish(token, MobileServiceResult(status: "cancelled", message: Self.arRequiresAction))
            return
        }
        if let unavailable = capabilities.placementUnavailable {
            finish(token, MobileServiceResult(status: "unsupported", message: unavailable))
            return
        }
        guard let presenter, let window = presenter.viewIfLoaded?.window,
              presenter.presentedViewController == nil else {
            finish(token, MobileServiceResult(status: "cancelled", message: "The AR screen is no longer visible."))
            return
        }
        let placement = MobileARPlacementController(window: window) { [weak self] result in
            self?.finish(token, result)
        }
        controller = placement
        presenter.present(placement, animated: true)
    }

    private func performPasskeys(_ request: MobilePasskeyRequest, token: UUID) {
        if nativeServices && canPresent && passkeysConfiguration.isAvailable { releasePresentingScreenOverrides() }
        let passkeysSession = MobilePasskeysController(
            configuration: passkeysConfiguration,
            presenter: UIKitPasskeysPresenter(presenter: presenter),
            isForegroundActive: { [weak self] in
                guard let self else { return false }
                return self.isForegroundActive()
            }
        )
        passkeysController = passkeysSession
        passkeysSession.perform(request, nativeServices: nativeServices, admittedAction: admittedAction) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.passkeysController = nil
            self.finish(token, result)
        }
    }

    private func performNFC(_ request: MobileNFCRequest, token: UUID) {
        let provider = nfcProviderFactory?() ?? GofastrCoreNFCProvider()
        let foregroundVisible = isForegroundActive() && presenter?.viewIfLoaded?.window != nil && presenter?.presentedViewController == nil
        let controller = MobileNFCController(provider: provider)
        nfcController = controller
        controller.perform(
            request,
            nativeServices: nativeServices,
            admittedAction: admittedAction,
            isForegroundActive: foregroundVisible,
            onWillPresent: { [weak self] in
                self?.releasePresentingScreenOverrides()
            }
        ) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.nfcController = nil
            self.finish(token, result)
        }
    }

    private func performPrint(_ request: MobilePrintRequest, token: UUID) {
        if nativeServices && canPresent && GofastrPrint.isPrintingAvailable { releasePresentingScreenOverrides() }
        let anchor = presenter?.viewIfLoaded
        let printSession = MobilePrintController(
            presenter: UIKitPrintPresenter(anchorView: anchor),
            isForegroundActive: { [weak self] in
                guard let presenter = self?.presenter,
                      let window = presenter.viewIfLoaded?.window,
                      presenter.presentedViewController == nil else { return false }
                return window.windowScene?.activationState == .foregroundActive ||
                    (window.windowScene == nil && UIApplication.shared.applicationState == .active)
            }
        )
        printController = printSession
        printSession.perform(request) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.printController = nil
            self.finish(token, result)
        }
    }

    private func finish(_ token: UUID, _ result: MobileServiceResult) {
        precondition(Thread.isMainThread)
        guard settlement.finish(token) else { return }
        imagePasteProgress?.cancel()
        imagePasteProgress = nil
        networkSnapshot?.cancel()
        networkSnapshot = nil
        printController = nil
        passkeysController = nil
        nfcController = nil
        audioRouteCoordinator = nil
        scheduling = false
        scheduleCancellation = nil
        let completion = self.completion
        self.completion = nil
        let presented = controller
        controller = nil
        let recording = (presented as? UINavigationController)?.viewControllers.first as? MobileAudioRecorderController
        recording?.shutdown()
        let temporary = directory
        directory = nil
        dismissing = true
        MobileForegroundDismissal.dismiss(presented) {
            self.queue.async {
                if let temporary { try? FileManager.default.removeItem(at: temporary) }
                let encoded = result.json
                DispatchQueue.main.async {
                    self.dismissing = false
                    completion?(encoded)
                }
            }
        }
    }

    private func remove(_ directory: URL) {
        queue.async { try? FileManager.default.removeItem(at: directory) }
    }

    private func performNotification(_ request: MobileNotificationRequest, token: UUID) {
        if request.operation == "cancel" {
            notifications.cancel(request.identifier) { [weak self] in
                guard let self, self.settlement.active == token else { return }
                self.finish(token, MobileServiceResult(status: "completed", identifier: request.identifier))
            }
            return
        }
        if request.operation == "status" {
            notifications.status(request.identifier) { [weak self] status, scheduled in
                guard let self, self.settlement.active == token else { return }
                self.finish(token, MobileServiceResult(status: "completed", message: scheduled ? "scheduled" : "not scheduled",
                                                       permission: Self.permission(status), identifier: request.identifier))
            }
            return
        }
        let cancellation = MobileNotificationScheduleCancellation()
        scheduleCancellation = cancellation
        notifications.schedule(
            request,
            requestBadgeAuthorization: nativeServices,
            beginCommit: { [weak self] in
                guard let self, self.settlement.active == token else { return }
                self.scheduling = true
            },
            cancellation: cancellation
        ) { [weak self] result in
            guard let self, self.settlement.active == token else { return }
            self.finish(token, result)
        }
    }

    private static func permission(_ status: UNAuthorizationStatus) -> String {
        switch status {
        case .authorized, .provisional, .ephemeral: return "granted"
        case .denied: return "denied"
        case .notDetermined: return "prompt"
        @unknown default: return "unsupported"
        }
    }

    deinit {
        scheduleCancellation?.cancel()
        if let directory { queue.async { try? FileManager.default.removeItem(at: directory) } }
        let presented = controller
        let authentication = authentication
        let activePasskeys = passkeysController
        let activeAudioRoute = audioRouteCoordinator
        let activePrint = printController
        let recording = (presented as? UINavigationController)?.viewControllers.first as? MobileAudioRecorderController
        if Thread.isMainThread {
            (presented as? MobileARPlacementController)?.cancel()
            activePrint?.cancel()
            ((presented as? UINavigationController)?.viewControllers.first as? MobileScannerController)?.cancel()
            authentication?.cancel()
            activePasskeys?.cancel()
            activeAudioRoute?.cancel()
            recording?.shutdown()
            MobileForegroundDismissal.dismiss(presented) {}
        } else {
            DispatchQueue.main.async {
                (presented as? MobileARPlacementController)?.cancel()
                activePrint?.cancel()
                ((presented as? UINavigationController)?.viewControllers.first as? MobileScannerController)?.cancel()
                authentication?.cancel()
                activePasskeys?.cancel()
                activeAudioRoute?.cancel()
                recording?.shutdown()
                MobileForegroundDismissal.dismiss(presented) {}
            }
        }
    }
}

private final class GofastrSystemPasteboard: MobilePasteboard {
    func hasType(_ type: String) -> Bool {
        UIPasteboard.general.types.contains(type)
    }

    func data(forPasteboardType type: String) -> Data? {
        UIPasteboard.general.data(forPasteboardType: type)
    }

    func setData(_ data: Data, forPasteboardType type: String) {
        UIPasteboard.general.items = [[type: data]]
    }

    func setString(_ text: String) {
        if text.isEmpty {
            UIPasteboard.general.items = []
        } else {
            UIPasteboard.general.string = text
        }
    }

    var itemCount: Int {
        UIPasteboard.general.numberOfItems
    }

    func itemTypes(at index: Int) -> [String] {
        guard index >= 0, index < UIPasteboard.general.numberOfItems,
              let sets = UIPasteboard.general.types(forItemSet: IndexSet(integer: index)),
              let types = sets.first else {
            return []
        }
        return types
    }

    func itemSuggestedNames() -> [String?] {
        UIPasteboard.general.itemProviders.map(\.suggestedName)
    }

    func data(forPasteboardType type: String, at index: Int) -> Data? {
        guard index >= 0, index < UIPasteboard.general.numberOfItems,
              let values = UIPasteboard.general.data(forPasteboardType: type, inItemSet: IndexSet(integer: index)) else {
            return nil
        }
        return values.first
    }

    func setItems(_ items: [[String: Data]]) {
        UIPasteboard.general.setItems(items.map { $0 as [String: Any] }, options: [:])
    }
}

private final class MobileServiceDismissalDelegate: NSObject, UIAdaptivePresentationControllerDelegate {
    private let didDismiss: (UIViewController) -> Void
    init(didDismiss: @escaping (UIViewController) -> Void) { self.didDismiss = didDismiss }
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        didDismiss(presentationController.presentedViewController)
    }
}

public enum GofastrPush {
    private static var token = ""
    private static var active: UUID?
    private static var completion: ((MobileServiceResult) -> Void)?
    private static let inboxQueue = DispatchQueue(label: "gofastr.native.push-inbox", qos: .userInitiated)
    private static let inbox = MobilePushInbox(directory: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("gofastr-push", isDirectory: true))

    static var enabled: Bool { Bundle.main.object(forInfoDictionaryKey: "GofastrPush") as? Bool == true }

    public static func prepare() {
        MobileNotificationRouter.shared.installDelegate()
    }

    /// Call from scene connection with its notification response, if any.
    public static func handleSceneNotificationResponse(_ response: UNNotificationResponse) {
        guard enabled, response.actionIdentifier == UNNotificationDefaultActionIdentifier,
              response.notification.request.trigger is UNPushNotificationTrigger else { return }
        MobileNotificationRouter.shared.handleDefaultTap(response.notification) { _ in }
    }

    static func record(_ message: MobilePushMessage?, completion: @escaping () -> Void) {
        guard let message else { completion(); return }
        inboxQueue.async {
            do { try inbox.append(message) }
            catch { NSLog("Could not save a push inbox entry.") }
            DispatchQueue.main.async { completion() }
        }
    }

    public static func didRegister(deviceToken: Data) {
        DispatchQueue.main.async {
            guard !deviceToken.isEmpty, deviceToken.count <= 256 else {
                settle(MobileServiceResult(status: "failed", message: "Invalid APNs token."))
                return
            }
            token = deviceToken.map { String(format: "%02x", $0) }.joined()
            guard let generation = active else { return }
            observe { state in
                guard active == generation else { return }
                settle(MobileServiceResult(status: "completed", push: state))
            }
        }
    }

    public static func didFailToRegister(error: Error) {
        DispatchQueue.main.async {
            token = ""
            settle(MobileServiceResult(status: "failed", message: "APNs registration failed."))
        }
    }

    static func perform(_ request: MobilePushRequest, completion: @escaping (MobileServiceResult) -> Void) {
        precondition(Thread.isMainThread)
        if request.operation == "next" || request.operation == "acknowledge" {
            inboxQueue.async {
                do {
                    let message = try inbox.perform(request)
                    observe(includeToken: false) { state in
                        var state = state
                        state.message = message
                        completion(MobileServiceResult(status: "completed", push: state))
                    }
                } catch {
                    DispatchQueue.main.async {
                        completion(MobileServiceResult(status: "failed", message: "The push inbox could not be accessed."))
                    }
                }
            }
            return
        }
        guard active == nil else { completion(MobileServiceResult(status: "failed", message: "APNs registration is active.")); return }
        if request.operation == "unregister" {
            UIApplication.shared.unregisterForRemoteNotifications()
            token = ""
        }
        guard request.operation == "register" else {
            observe { completion(MobileServiceResult(status: "completed", push: $0)) }
            return
        }
        let generation = UUID()
        active = generation
        self.completion = completion
        DispatchQueue.main.asyncAfter(deadline: .now() + 45) {
            guard active == generation else { return }
            settle(MobileServiceResult(status: "failed", message: "APNs registration timed out."))
        }
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) { allowed, error in
            DispatchQueue.main.async {
                guard active == generation else { return }
                if error != nil { settle(MobileServiceResult(status: "failed", message: "Notification authorization failed.")); return }
                guard allowed else { settle(MobileServiceResult(status: "denied")); return }
                UIApplication.shared.registerForRemoteNotifications()
            }
        }
    }

    private static func settle(_ result: MobileServiceResult) {
        let callback = completion
        completion = nil
        active = nil
        callback?(result)
    }

    private static func observe(includeToken: Bool = true, _ completion: @escaping (MobilePushState) -> Void) {
        UNUserNotificationCenter.current().getNotificationSettings { settings in
            let profile = Bundle.main.url(forResource: "embedded", withExtension: "mobileprovision")
            let environment = profile.flatMap { try? Data(contentsOf: $0, options: .mappedIfSafe) }.flatMap { MobilePushState.environment(profile: $0) }
            DispatchQueue.main.async {
                let permission: String
                switch settings.authorizationStatus {
                case .notDetermined: permission = "notDetermined"
                case .denied: permission = "denied"
                case .authorized: permission = "authorized"
                case .provisional: permission = "provisional"
                case .ephemeral: permission = "ephemeral"
                @unknown default: permission = "notDetermined"
                }
                let registered = UIApplication.shared.isRegisteredForRemoteNotifications
                completion(MobilePushState(permission: permission, registered: registered, token: includeToken && registered && !token.isEmpty ? token : nil, environment: environment))
            }
        }
    }
}

public enum GofastrNotifications {
    /// Call from scene connection with its notification response, if any.
    public static func handleSceneNotificationResponse(_ response: UNNotificationResponse) {
        guard !(response.notification.request.trigger is UNPushNotificationTrigger) else { return }
        MobileNotificationRouter.shared.handleLocalSceneResponse(response)
    }
}

final class MobileNotificationRouter: NSObject, UNUserNotificationCenterDelegate {
    static let shared = MobileNotificationRouter()
    static let prefix = MobileNotificationBounds.prefix
    static let routeKey = MobileNotificationBounds.routeKey
    private weak var previous: UNUserNotificationCenterDelegate?
    private var openRoute: ((String) -> Bool)?
    private var deliverReply: ((MobileNotificationReply) -> Bool)?
    private let routes = MobileNotificationRouteQueue()
    private let replies = MobileNotificationReplyQueue()
    private let coordinator: MobileNotificationCoordinator
    private var observer: NSObjectProtocol?

    init(coordinator: MobileNotificationCoordinator = .shared) {
        self.coordinator = coordinator
        super.init()
    }

    func install(_ openRoute: @escaping (String) -> Bool) {
        precondition(Thread.isMainThread)
        self.openRoute = openRoute
        installDelegate()
        flush()
    }

    func installReplyHandler(_ deliverReply: @escaping (MobileNotificationReply) -> Bool) {
        precondition(Thread.isMainThread)
        self.deliverReply = deliverReply
        installDelegate()
        flushReplies()
    }

    func installDelegate() {
        precondition(Thread.isMainThread)
        let center = UNUserNotificationCenter.current()
        if center.delegate !== self { previous = center.delegate; center.delegate = self }
        if observer == nil {
            observer = NotificationCenter.default.addObserver(forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
                self?.flushReplies()
                self?.flush()
            }
        }
        flushReplies()
        flush()
    }

    func flush() {
        routes.flush(openRoute)
    }

    func flushReplies() {
        replies.flush(deliverReply)
    }

    func handleLocalSceneResponse(_ response: UNNotificationResponse) {
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            handleDefaultTap(response.notification) { _ in }
            return
        }
        handleLocalActionResponse(response) { _ in }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        let forward = {
            if let previous = self.previous, previous.responds(to: #selector(self.userNotificationCenter(_:didReceive:withCompletionHandler:))) {
                previous.userNotificationCenter?(center, didReceive: response, withCompletionHandler: completionHandler)
            } else { completionHandler() }
        }
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            handleDefaultTap(response.notification) { handled in
                if handled { completionHandler() } else { forward() }
            }
            return
        }
        guard !(response.notification.request.trigger is UNPushNotificationTrigger) else { forward(); return }
        handleLocalActionResponse(response) { handled in
            if handled { completionHandler() } else { forward() }
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        let observation = observe(notification, callback: .foreground)
        GofastrPush.record(observation.inboxMessage) {
            if observation.presentsInForeground {
                let request = notification.request
                if !(request.trigger is UNPushNotificationTrigger), request.identifier.hasPrefix(Self.prefix), request.content.badge != nil {
                    completionHandler([.banner, .sound, .badge])
                } else {
                    completionHandler([.banner, .sound])
                }
            } else if let previous = self.previous, previous.responds(to: #selector(self.userNotificationCenter(_:willPresent:withCompletionHandler:))) {
                previous.userNotificationCenter?(center, willPresent: notification, withCompletionHandler: completionHandler)
            } else { completionHandler([]) }
        }
    }

    func handleLocalActionResponse(_ response: UNNotificationResponse, completion: @escaping (Bool) -> Void) {
        let request = response.notification.request
        let userText = (response as? UNTextInputNotificationResponse)?.userText
        coordinator.handleLocalResponse(
            remote: request.trigger is UNPushNotificationTrigger,
            requestIdentifier: request.identifier,
            deliveryDate: response.notification.date,
            actionIdentifier: response.actionIdentifier,
            userText: userText,
            userInfo: request.content.userInfo
        ) { outcome in
            switch outcome {
            case .unhandled:
                completion(false)
            case .defaultTap:
                self.handleDefaultTap(response.notification, completion: completion)
            case .staleOrDuplicate, .rejectedAfterClaim:
                completion(true)
            case .handledAction(let route):
                self.routes.enqueue(route)
                self.flush()
                completion(true)
            case .handledReply(let reply):
                self.replies.enqueue(reply)
                self.flushReplies()
                self.routes.enqueue(reply.route)
                self.flush()
                completion(true)
            }
        }
    }

    func handleDefaultTap(_ notification: UNNotification, completion: @escaping (Bool) -> Void) {
        let observation = observe(notification, callback: .defaultTap)
        GofastrPush.record(observation.inboxMessage) {
            guard let route = observation.tapRoute else { completion(false); return }
            let tapID = observation.inboxMessage?.identifier ?? MobileNotificationReplyStore.claimKey(
                requestIdentifier: notification.request.identifier,
                deliveryDate: notification.date,
                token: notification.request.content.userInfo[MobileNotificationBounds.tokenKey] as? String ?? "",
                actionID: UNNotificationDefaultActionIdentifier
            )
            DispatchQueue.main.async {
                self.routes.enqueue(route, remoteIdentifier: tapID)
                self.flush()
                completion(true)
            }
        }
    }

    private func observe(_ notification: UNNotification, callback: MobileNotificationObservation.Callback) -> MobileNotificationObservation {
        let request = notification.request
        return MobileNotificationObservation(callback, remote: request.trigger is UNPushNotificationTrigger, pushEnabled: GofastrPush.enabled,
            requestIdentifier: request.identifier, date: notification.date, title: request.content.title,
            body: request.content.body, userInfo: request.content.userInfo)
    }
}
