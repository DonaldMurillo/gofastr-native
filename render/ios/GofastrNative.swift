import CryptoKit
import UIKit

public struct GofastrNativeBackend {
    let start: (String) throws -> Void
    let stop: () throws -> Void
    let root: () -> String
    let render: (String, String) throws -> String
    let dispatch: (String, String, String) throws -> String
    let command: ((String) throws -> String)?
    let fileStreams: GofastrIOSFileStreams?
    let passkeys: MobilePasskeysConfiguration

    public init(
        start: @escaping (String) throws -> Void,
        stop: @escaping () throws -> Void,
        root: @escaping () -> String,
        render: @escaping (String, String) throws -> String,
        dispatch: @escaping (String, String, String) throws -> String,
        command: ((String) throws -> String)? = nil,
        fileStreams: GofastrIOSFileStreams? = nil,
        passkeys: MobilePasskeysConfiguration = .disabled
    ) {
        self.start = start
        self.stop = stop
        self.root = root
        self.render = render
        self.dispatch = dispatch
        self.command = command
        self.fileStreams = fileStreams
        self.passkeys = passkeys
    }
}

struct MobileDraft: Decodable {
    var key: String
    let changed: String
    let restored: String
    let backLabel: String
    let title: String
    let message: String
    let keepEditing: String
    let keepDraft: String
    let discard: String
}

struct MobileForm: Decodable {
    let fields: [MobileField]
    let status: String?
    var draft: MobileDraft?
    let style: String?
    let detailsTitle: String?
    let componentsFirst: Bool?
}

struct MobileComposerDictation: Decodable, Equatable {
    let policy: String?
    let language: String?
}

struct MobileComposerImagePasteAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
}

struct MobileComposerMenuItem: Decodable, Equatable {
    let id: String
    let label: String
    let icon: String?
    let action: String?
    let values: [String: String]?
    let activateTrigger: String?
    let disabled: Bool?
}

struct MobileComposerAction: Decodable, Equatable {
    let id: String
    let label: String
    let icon: String?
    let disabled: Bool?
    let dictate: MobileComposerDictation?
    let activateTrigger: String?
    let menu: [MobileComposerMenuItem]?
}

struct MobileComposerInsert: Decodable, Equatable {
    let text: String
    let tokenLabel: String?
    let tint: String?
}

struct MobileComposerEdit: Decodable, Equatable {
    let id: String
    let content: [MobileComposerInsert]?
}

struct MobileComposerTriggerItem: Decodable, Equatable {
    let id: String
    let label: String
    let subtitle: String?
    let badge: String?
    let icon: String?
    let tint: String?
    let keywords: String?
    let insertText: String?
    let tokenLabel: String?
    let action: String?
    let values: [String: String]?
}

struct MobileComposerTrigger: Decodable, Equatable {
    let prefix: String
    let label: String?
    let presentation: String?
    let action: String?
    let queryAction: String?
    let items: [MobileComposerTriggerItem]?

    var resolvedPresentation: String {
        guard let presentation, !presentation.isEmpty else { return "popover" }
        return presentation
    }
}

struct MobileComposer: Decodable {
    let action: String
    let draftKey: String?
    let initialText: String?
    let persistDraft: Bool?
    let valueKey: String?
    let placeholder: String?
    let sendLabel: String?
    let disabled: Bool?
    let autoScroll: Bool?
    let maxLength: Int?
    let multiline: Bool?
    let imagePaste: MobileComposerImagePasteAction?
    let leadingActions: [MobileComposerAction]?
    let trailingActions: [MobileComposerAction]?
    let header: MobileViewNode?
    let triggers: [MobileComposerTrigger]?
    let edit: MobileComposerEdit?
    let allowEmpty: Bool?

    var enabledImagePaste: MobileComposerImagePasteAction? {
        guard multiline == true, disabled != true, edit == nil, let imagePaste,
              !imagePaste.action.isEmpty, imagePaste.action != action else { return nil }
        return imagePaste
    }

    /// Go defaults MaxLength to 2000 and caps it at 8192 code points.
    var resolvedMaxLength: Int {
        guard let maxLength, maxLength > 0 else { return 2000 }
        return min(maxLength, 8192)
    }

    var usesCardLayout: Bool {
        multiline == true || header != nil || !(leadingActions ?? []).isEmpty || !(trailingActions ?? []).isEmpty
    }
}

extension NSAttributedString.Key {
    static let composerTokenInsertText = NSAttributedString.Key("dev.gofastr.composerTokenInsertText")
    static let composerTokenID = NSAttributedString.Key("dev.gofastr.composerTokenID")
}

/// Pure trigger detection and item filtering for MobileComposerBar.
enum MobileComposerTriggerEngine {
    struct Match: Equatable {
        let trigger: MobileComposerTrigger
        let query: String
        let replaceRange: NSRange
    }

    private static func isWhitespace(_ unit: unichar) -> Bool {
        unit == 0x20 || unit == 0x09 || unit == 0x0A || unit == 0x0D
    }

    private static func intersectsToken(_ attributed: NSAttributedString?, range: NSRange) -> Bool {
        guard let attributed, range.location != NSNotFound, NSMaxRange(range) <= attributed.length else { return false }
        var hit = false
        attributed.enumerateAttribute(.composerTokenInsertText, in: range, options: []) { value, _, stop in
            if value != nil {
                hit = true
                stop.pointee = true
            }
        }
        return hit
    }

    static func detect(
        in text: NSString,
        attributedText: NSAttributedString? = nil,
        cursorLocation: Int,
        triggers: [MobileComposerTrigger]
    ) -> Match? {
        guard !triggers.isEmpty else { return nil }
        let cursor = max(0, min(cursorLocation, text.length))
        // Find start of current line before cursor.
        var lineStart = cursor
        while lineStart > 0 {
            let ch = text.character(at: lineStart - 1)
            if ch == 0x0A || ch == 0x0D { break }
            lineStart -= 1
        }
        // Find start of current whitespace-delimited token before cursor.
        var wordStart = cursor
        while wordStart > lineStart {
            if isWhitespace(text.character(at: wordStart - 1)) { break }
            wordStart -= 1
        }

        var best: Match?
        for trigger in triggers {
            let prefixNS = trigger.prefix as NSString
            let prefixLen = prefixNS.length
            guard prefixLen > 0 else { continue }

            let candidate: Match?
            if trigger.prefix == "[[" {
                // Allow spaces inside [[... until ]] or newline.
                let searchRange = NSRange(location: lineStart, length: cursor - lineStart)
                let found = text.range(of: "[[", options: .backwards, range: searchRange)
                if found.location != NSNotFound {
                    let prefixStart = found.location
                    let afterPrefix = prefixStart + prefixLen
                    let queryRange = NSRange(location: afterPrefix, length: cursor - afterPrefix)
                    let closed = text.range(of: "]]", options: [], range: queryRange)
                    let boundaryOK = prefixStart == lineStart || isWhitespace(text.character(at: prefixStart - 1))
                    if closed.location == NSNotFound && boundaryOK {
                        let replaceRange = NSRange(location: prefixStart, length: cursor - prefixStart)
                        if !intersectsToken(attributedText, range: replaceRange) {
                            let query = text.substring(with: queryRange)
                            candidate = Match(trigger: trigger, query: query, replaceRange: replaceRange)
                        } else {
                            candidate = nil
                        }
                    } else {
                        candidate = nil
                    }
                } else {
                    candidate = nil
                }
            } else {
                if wordStart + prefixLen <= cursor {
                    let prefixRange = NSRange(location: wordStart, length: prefixLen)
                    if text.substring(with: prefixRange) == trigger.prefix {
                        let replaceRange = NSRange(location: wordStart, length: cursor - wordStart)
                        if !intersectsToken(attributedText, range: replaceRange) {
                            let query = text.substring(with: NSRange(location: wordStart + prefixLen, length: cursor - wordStart - prefixLen))
                            candidate = Match(trigger: trigger, query: query, replaceRange: replaceRange)
                        } else {
                            candidate = nil
                        }
                    } else {
                        candidate = nil
                    }
                } else {
                    candidate = nil
                }
            }

            if let candidate {
                if let currentBest = best {
                    if candidate.replaceRange.location > currentBest.replaceRange.location ||
                       (candidate.replaceRange.location == currentBest.replaceRange.location &&
                        candidate.trigger.prefix.count > currentBest.trigger.prefix.count) {
                        best = candidate
                    }
                } else {
                    best = candidate
                }
            }
        }
        return best
    }

    static func filter(items: [MobileComposerTriggerItem], query: String) -> [MobileComposerTriggerItem] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return items }
        var prefixMatches: [MobileComposerTriggerItem] = []
        var otherMatches: [MobileComposerTriggerItem] = []
        for item in items {
            let labelLower = item.label.lowercased()
            if labelLower.hasPrefix(q) {
                prefixMatches.append(item)
                continue
            }
            if labelLower.contains(q) ||
               (item.subtitle?.lowercased().contains(q) == true) ||
               (item.badge?.lowercased().contains(q) == true) ||
               (item.keywords?.lowercased().contains(q) == true) {
                otherMatches.append(item)
            }
        }
        return prefixMatches + otherMatches
    }
}

/// Pure scroll-pinning math for keeping the bottom of a chat/transcript
/// scrollable container pinned above the composer bar and soft keyboard.
enum MobileComposerScrollPolicy {
    static let breathingRoom: CGFloat = 8

    static func isNearBottom(
        contentOffsetY: CGFloat,
        contentHeight: CGFloat,
        viewportHeight: CGFloat,
        topInset: CGFloat,
        bottomInset: CGFloat,
        threshold: CGFloat = 64
    ) -> Bool {
        let pinned = pinnedContentOffsetY(
            contentHeight: contentHeight,
            viewportHeight: viewportHeight,
            topInset: topInset,
            bottomInset: bottomInset
        )
        return (pinned - contentOffsetY) <= threshold
    }

    static func bottomInset(
        composerHeight: CGFloat,
        keyboardOverlap: CGFloat,
        safeAreaBottom: CGFloat
    ) -> CGFloat {
        let keyboardExtra = max(0, keyboardOverlap - safeAreaBottom)
        let composer = max(0, composerHeight)
        let total = composer + keyboardExtra
        return total > 0 ? total + breathingRoom : 0
    }

    static func pinnedContentOffsetY(
        contentHeight: CGFloat,
        viewportHeight: CGFloat,
        topInset: CGFloat,
        bottomInset: CGFloat
    ) -> CGFloat {
        let minY = -topInset
        return max(minY, contentHeight - viewportHeight + bottomInset)
    }

    /// Computes the target contentOffset.y when a scroll view's viewport height
    /// changes from `oldViewportHeight` to `newViewportHeight`.
    /// Returns a non-nil pinned offset ONLY when the viewport shrank AND the
    /// scroll view was already near the bottom at `oldViewportHeight`.
    static func pinnedOffsetOnViewportResize(
        oldViewportHeight: CGFloat,
        newViewportHeight: CGFloat,
        contentHeight: CGFloat,
        contentOffsetY: CGFloat,
        topInset: CGFloat,
        bottomInset: CGFloat,
        threshold: CGFloat = 64
    ) -> CGFloat? {
        guard oldViewportHeight > 0, newViewportHeight > 0, newViewportHeight < oldViewportHeight - 0.5 else {
            return nil
        }
        guard isNearBottom(
            contentOffsetY: contentOffsetY,
            contentHeight: contentHeight,
            viewportHeight: oldViewportHeight,
            topInset: topInset,
            bottomInset: bottomInset,
            threshold: threshold
        ) else {
            return nil
        }
        return pinnedContentOffsetY(
            contentHeight: contentHeight,
            viewportHeight: newViewportHeight,
            topInset: topInset,
            bottomInset: bottomInset
        )
    }
}

/// Decides which revealed screens re-read after navigation. Only committing
/// actions (declared `commit` actions and composer sends) mark other screens
/// stale when they pop, dismiss or replace a screen. A non-committing dismissal
/// leaves revealed screens as they are. Inline actions without navigation
/// keep marking screens stale as before.
enum MobileRevealRefresh {
    static func navigationMarksMutation(_ kind: String, committing: Bool) -> Bool {
        committing && (kind == "pop" || kind == "dismiss" || kind == "replace")
    }

    /// Plain text/component screens re-read their whole screen with
    /// render-screen only when a mutation happened since they rendered.
    /// File previews keep their own media refresh so PDF previews resume.
    static func refreshesComponents(_ screen: MobileScreen, hasComponentViews: Bool, renderedRevision: Int, currentRevision: Int) -> Bool {
        hasComponentViews && renderedRevision != currentRevision && screen.form == nil && screen.list == nil &&
            screen.table == nil && screen.view == nil && screen.richText == nil && screen.filePreview == nil
    }
}

struct MobileScreen: Decodable {
    var route: String
    var title: String
    var prompt: String?
    let largeTitle: Bool?
    var values: [String: String]?
    var actions: [MobileAction]?
    var list: MobileList?
    var table: MobileTable?
    var form: MobileForm?
    var text: String?
    var progress: MobileProgress?
    var richText: [MobileTextSpan]?
    var view: MobileViewNode?
    var theme: MobileScreenTheme?
    var filePreview: MobileFilePreview?
    var video: MobileVideoPlayer?
    var images: [MobileImage]?
    var attachments: [MobileAttachment]?
    var composer: MobileComposer?
    var components: [MobileComponent]?
    var tabs: [MobileTab]?
    let activeTab: String?
    let requires: [MobileRequirement]?
    let live: MobileLive?
    let protection: MobileScreenProtection?
    var scrollTo: MobileScrollTo?
    var loadEarlier: MobileLoadEarlier?
    var liveActivity: MobileLiveActivity?
    var localization: MobileScreenLocalization?
}

struct MobileScreenProtection: Decodable {
    let lockRoute: String
}

struct MobileNavigation: Decodable {
    let kind: String
    let route: String?
}

struct MobileResponse: Decodable {
    let version: Int
    let screen: MobileScreen?
    let navigation: MobileNavigation?
    let share: String?
    let haptic: String?
    let announcement: String?
    let clearDraft: Bool?
    let saved: MobileSaved?
    let composerInsert: MobileComposerInsert?
    let presentation: MobilePresentation?
    let files: MobileFiles?
    let service: MobileServiceRequest?
}

struct MobileSaved: Decodable {
    let route: String
    let values: [String: String]
    let draftKey: String?
}

struct MobileEditor: Decodable {
    let baseline: [String: String]
    let values: [String: String]
    let dirty: Bool
    let pending: Bool
    let unknown: Bool
    let restored: Bool
    let draftStored: Bool
    let canLeave: Bool
    let canNavigate: Bool
    let fields: [String: String]?
    let message: String?
}

struct MobileFailure: Decodable, LocalizedError {
    let code: String
    let message: String
    let fields: [String: String]?

    var errorDescription: String? { message }
    // Only these codes leave the result in doubt. "internal" is a known failure:
    // Go sends "unknown" when a save may have happened.
    var outcomeUnknown: Bool { code == "unknown" || code == "pending" }
}

struct MobileContract: Decodable {
    let capabilities: [String: String]
    var operations: [String: [String]]? = nil
}

struct MobileReply: Decodable {
    let version: Int
    let connection: String?
    let contract: MobileContract?
    let instance: String?
    let revision: Int?
    let screen: MobileScreen?
    let response: MobileResponse?
    let editor: MobileEditor?
    let error: MobileFailure?
    var committed: Bool? = nil
    let effectIds: [String: String]?
    let presentationId: String?
    let fileId: String?
    let serviceId: String?
    let dataVersion: String?
    let changed: Bool?
    var viewPatch: MobileViewPatch? = nil
    var viewRevision: Int? = nil
    var components: [MobileComponent]? = nil
    var componentsUpdated: Bool? = nil
    let appEvents: Bool?
    let draftNumbers: Bool?
    var retainingOpen: Bool? = nil
    var mediaControlEvents: Bool? = nil
    var mediaControlsUpdates: Bool? = nil
    var motionWatch: MobileMotionWatch? = nil

    var acceptsSecureSubmission: Bool {
        // A response confirms admission even when the commit outcome is unknown.
        committed == true || (response != nil && (error == nil || error?.code == "unknown"))
    }

    func acceptedCapabilities(_ negotiation: MobileHelloNegotiation) -> [String: String]? {
        guard error == nil, let connection, !connection.isEmpty else { return nil }
        return contract?.capabilities ?? negotiation.capabilities
    }
}
extension MobileResponse {
    static func routeScreen(from encoded: String, capabilities: [String: String]?) -> MobileScreen? {
        guard let response = try? JSONDecoder().decode(Self.self, from: Data(encoded.utf8)),
              response.version == 1, let screen = response.screen, response.navigation == nil,
              response.presentation == nil, response.files == nil, response.service == nil, response.share == nil else { return nil }
        if let capabilities, !(screen.requires ?? []).allSatisfy({ $0.isSupported(by: capabilities) }) { return nil }
        return screen
    }

    /// Reports whether `encoded` is a valid version-1 response whose work
    /// completed headlessly without requesting unhandled UI or device effects.
    static func acceptsBackgroundDispatch(_ encoded: String) -> Bool {
        guard let response = try? JSONDecoder().decode(Self.self, from: Data(encoded.utf8)),
              response.version == 1 else { return false }
        return response.service == nil && response.presentation == nil && response.files == nil
            && response.share == nil && response.navigation == nil && response.composerInsert == nil
    }

    /// The failure reported when a versioned-only foreground task reaches a
    /// backend without the mobile command protocol.
    func unsupportedFailure(legacy: Bool) -> MobileFailure? {
        if presentation != nil && legacy {
            return MobileFailure(code: "unsupported", message: "This backend does not support presentation/v1. A versioned mobile command backend is required.", fields: nil)
        }
        if files != nil && legacy {
            return MobileFailure(code: "unsupported", message: "This backend does not support files/v1. A versioned mobile command backend is required.", fields: nil)
        }
        if service != nil && legacy {
            return MobileFailure(code: "unsupported", message: "Device services require a versioned mobile command backend.", fields: nil)
        }
        return nil
    }
}

struct MobilePendingRoute {
    private let route: String
    private let requirements: [MobileRequirement]

    init(route: String, screen: MobileScreen) {
        self.route = route
        requirements = screen.requires ?? []
    }

    func routeIfSupported(by negotiatedCapabilities: [String: String]?) -> String? {
        guard let negotiatedCapabilities, requirements.allSatisfy({ $0.isSupported(by: negotiatedCapabilities) }) else { return nil }
        return route
    }
}

extension MobileHelloNegotiation {
    func connect(send: @escaping ([String: Any], @escaping (Result<MobileReply, Error>) -> Void) -> Void,
                 completion: @escaping (Self, Result<MobileReply, Error>) -> Void) {
        send(["kind": "hello", "hello": helloPayload()]) { result in
            let next: Self?
            switch result {
            case .failure(let error): next = retry(transportError: error.localizedDescription)
            case .success(let reply): next = retry(protocolError: reply.error?.message)
            }
            if let next { next.connect(send: send, completion: completion) }
            else { completion(self, result) }
        }
    }
}

final class MobileHost {
    let queue = DispatchQueue(label: "gofastr.native.commands", qos: .userInitiated)
    let backend: GofastrNativeBackend
    let foreground: MobileForegroundCoordinator
    let bookmarkStore: MobileBookmarkStore
    weak var hostWindow: UIWindow?
    let keepAwake = MobileKeepAwakeController(
        readIdleTimerDisabled: { UIApplication.shared.isIdleTimerDisabled },
        writeIdleTimerDisabled: { UIApplication.shared.isIdleTimerDisabled = $0 }
    )
    let orientation = MobileScreenOrientationController()
    let statusBar = MobileStatusBarController()
    let brightness = MobileWindowBrightnessController()
    let bluetoothLE = MobileBluetoothLEController()
    let mediaControls = MobileMediaControlsController(backend: MobileSystemMediaControlsBackend())
    private var mediaControlsRelay: MobileMediaControlsEventRelay?
    var navigationChanged: (() -> Void)?

    func stopMediaControls() {
        mediaControlsRelay?.close()
        mediaControlsRelay = nil
        mediaControls.dispose()
    }

    func releaseAllScreenOverrides(in window: UIWindow?) {
        keepAwake.releaseAll()
        releaseAllOrientation(in: window)
        releaseAllStatusBar(in: window)
        releaseAllBrightness(in: window)
    }

    func effectiveSupportedInterfaceOrientations() -> UIInterfaceOrientationMask {
        orientation.effectiveMask(declared: MobileScreenOrientationEnvironment.declaredMask()).uiInterfaceOrientationMask
    }

    func releaseOrientation(owner: AnyHashable, in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        let declared = MobileScreenOrientationEnvironment.declaredMask()
        orientation.release(owner: owner, declared: declared) { [weak targetWindow] mask, onRejected in
            MobileScreenOrientationEnvironment.applyMask(mask, in: targetWindow, onRejected: onRejected)
        }
    }

    func releaseAllOrientation(in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        let declared = MobileScreenOrientationEnvironment.declaredMask()
        orientation.releaseAll(declared: declared) { [weak targetWindow] mask, onRejected in
            MobileScreenOrientationEnvironment.applyMask(mask, in: targetWindow, onRejected: onRejected)
        }
    }

    func recheckOrientationFullScreen(in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        let declared = MobileScreenOrientationEnvironment.declaredMask()
        orientation.recheckFullScreenEligibility(
            isFullScreenScene: MobileScreenOrientationEnvironment.isFullScreenScene(window: targetWindow),
            declared: declared
        ) { [weak targetWindow] mask, onRejected in
            MobileScreenOrientationEnvironment.applyMask(mask, in: targetWindow, onRejected: onRejected)
        }
    }

    func preferredStatusBarStyle(for owner: AnyHashable) -> UIStatusBarStyle {
        statusBar.effectiveStyle(for: owner).uiStatusBarStyle
    }

    func releaseStatusBar(owner: AnyHashable, from controller: UIViewController?, in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        statusBar.release(owner: owner) { [weak controller, weak targetWindow] in
            MobileStatusBarEnvironment.refreshStatusBarAppearance(from: controller, in: targetWindow)
        }
    }

    func releaseAllStatusBar(in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        statusBar.releaseAll { [weak targetWindow] in
            MobileStatusBarEnvironment.refreshStatusBarAppearance(from: nil, in: targetWindow)
        }
    }

    func releaseBrightness(owner: AnyHashable, in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        brightness.release(
            owner: owner,
            readBrightness: { MobileWindowBrightnessEnvironment.readBrightness(for: targetWindow) },
            writeBrightness: { MobileWindowBrightnessEnvironment.writeBrightness($0, for: targetWindow) }
        )
    }

    func releaseAllBrightness(in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        brightness.releaseAll(
            readBrightness: { MobileWindowBrightnessEnvironment.readBrightness(for: targetWindow) },
            writeBrightness: { MobileWindowBrightnessEnvironment.writeBrightness($0, for: targetWindow) }
        )
    }

    func recheckBrightnessFullScreen(in window: UIWindow?) {
        let targetWindow = window ?? hostWindow
        brightness.recheckFullScreenEligibility(
            isFullScreenScene: MobileWindowBrightnessEnvironment.isFullScreenScene(window: targetWindow),
            readBrightness: { MobileWindowBrightnessEnvironment.readBrightness(for: targetWindow) },
            writeBrightness: { MobileWindowBrightnessEnvironment.writeBrightness($0, for: targetWindow) }
        )
    }
    var resetTabs: (() -> Bool)?
    var openServiceRoute: ((String) -> Bool)?
    var mutationRevision = 0
    private var tabMetadataCounter = 0
    private(set) var filePresentationGeneration = 0

    func nextTabMetadataGeneration() -> Int {
        tabMetadataCounter += 1
        return tabMetadataCounter
    }
    var active = true {
        didSet {
            if !active { filePresentationGeneration += 1 }
        }
    }
    var foregroundGeneration = 0
    var interruptedServiceID: String?
    var privacyShielded = false

    private let commandSequencer = MobileCommandSequencer()
    private let workers: OperationQueue = {
        let workers = OperationQueue()
        workers.maxConcurrentOperationCount = 4
        workers.qualityOfService = .userInitiated
        return workers
    }()
    private var connection = ""
    private var connected = false
    var isConnected: Bool { connected }
    /// The window's latest viewport and the last one Go was sent.
    var viewport: MobileViewport?
    var reportedViewport: MobileViewport?
    private(set) var routeCapabilities: [String: String]?
    private(set) var bookmarksEnabled = false
    private(set) var folderImportEnabled = false
    private(set) var mediaPickEnabled = false
    private(set) var supportsDraftNumbers = false
    private(set) var supportsRetainingOpen = false
    private var appEvents = false
    private var acceptsNotificationReplies = false
    private var extensionEventSink: UUID?
    private(set) var supportsAudioRouteSelection = false
    let motionProvider: MobileMotionProvider
    private var motionRelay: MobileMotionEventRelay?
    private var lifecycleReady = false
    private var motionVisible = false
    private var visibilityEpoch: UInt64 = 0
    private let watchWorkers: OperationQueue = {
        let queue = OperationQueue()
        queue.maxConcurrentOperationCount = 1
        queue.qualityOfService = .utility
        return queue
    }()

    var supportsBookmarks: Bool { bookmarksEnabled && backend.fileStreams != nil }
    var supportsFolderImport: Bool { folderImportEnabled && backend.fileStreams != nil }
    var supportsMediaPick: Bool { mediaPickEnabled && backend.fileStreams != nil }

    let appDataDirectory: URL
    var makeVideoBackend: (() -> MobileVideoPlayerBackend)? = nil

    init(_ backend: GofastrNativeBackend, foreground: MobileForegroundCoordinator = MobileForegroundCoordinator(),
         bookmarkStore: MobileBookmarkStore = MobileBookmarkStore(),
         appDataDirectory: URL = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
             .appendingPathComponent("app", isDirectory: true),
         motionProvider: MobileMotionProvider = MobileMotionEnvironment.makeDefaultProvider()) {
        self.backend = backend
        self.foreground = foreground
        self.bookmarkStore = bookmarkStore
        self.appDataDirectory = appDataDirectory
        self.motionProvider = motionProvider
        self.foreground.onModalPresentation = { [weak self] source in
            guard self != nil, let screen = source as? NativeScreenController else { return }
            screen.releaseScreenOverrides()
            screen.suspendVideoForModal()
        }
    }

    deinit {
        motionRelay?.close()
    }

    static func failure(_ error: NSError?) -> Error {
        error ?? NSError(domain: "GoFastrMobile", code: 1, userInfo: [NSLocalizedDescriptionKey: "Couldn’t finish. Please try again."])
    }

    // A system authentication, permission prompt or CoreNFC scan sheet may briefly
    // deactivate the scene. Only its successful result can restore navigation after
    // that interruption.
    func authenticatedReturn(_ identifier: String, service: MobileServiceRequest, result: MobileServiceResult, origin: Int) -> Bool {
        guard interruptedServiceID == identifier, foregroundGeneration == origin + 1, result.status == "completed" else { return false }
        if service.authentication != nil { return result.authentication != nil }
        if service.passkey != nil { return result.passkey != nil }
        if service.bluetoothLE != nil { return result.bluetoothLE != nil }
        if service.nfc != nil { return result.nfc != nil }
        guard let storage = service.secureStorage, storage.protection == "biometric", let outcome = result.secureStorage else { return false }
        return storage.operation == "authenticate" || storage.operation == "put" || (storage.operation == "get" && outcome.found)
    }

    /// Closes a screen instance that a failed or abandoned navigation opened.
    func closeStale(_ result: Result<MobileReply, Error>, keeping source: String? = nil) {
        if case .success(let reply) = result, let instance = reply.instance, instance != source {
            command(["kind": "close", "instance": instance]) { _ in }
        }
    }

    func call(_ command: @escaping () throws -> String, completion: @escaping (Result<MobileResponse, Error>) -> Void) {
        queue.async {
            let result = Result { () throws -> MobileResponse in
                let encoded = try command()
                let response = try JSONDecoder().decode(MobileResponse.self, from: Data(encoded.utf8))
                guard response.version == 1 else { throw Self.failure(nil) }
                if let unsupported = response.unsupportedFailure(legacy: self.backend.command == nil) {
                    throw unsupported
                }
                return response
            }
            DispatchQueue.main.async { completion(result) }
        }
    }

    func render(_ route: String, values: [String: String], completion: @escaping (Result<MobileResponse, Error>) -> Void) {
        call({
            let payload = String(decoding: try JSONEncoder().encode(values), as: UTF8.self)
            return try self.backend.render(route, payload)
        }, completion: completion)
    }

    func dispatch(_ route: String, action: String, values: [String: String], completion: @escaping (Result<MobileResponse, Error>) -> Void) {
        call({
            let payload = String(decoding: try JSONEncoder().encode(values), as: UTF8.self)
            return try self.backend.dispatch(route, action, payload)
        }, completion: completion)
    }

    @discardableResult
    func command(_ fields: [String: Any], afterPrivacyLock: Bool = false,
                 completion: @escaping (Result<MobileReply, Error>) -> Void) -> Operation? {
        var payload = fields
        payload["version"] = 1
        payload["connection"] = connection
        if MobileViewport.attach(viewport, to: &payload, negotiated: routeCapabilities) { reportedViewport = viewport }
        let outgoing = payload
        let operation = BlockOperation()
        operation.addExecutionBlock { [weak operation] in
            guard operation?.isCancelled == false else { return }
            let result = Result { () throws -> MobileReply in
                let encoded = String(decoding: try JSONSerialization.data(withJSONObject: outgoing), as: UTF8.self)
                guard let command = self.backend.command else { throw Self.failure(nil) }
                let response = try command(encoded)
                let reply = try JSONDecoder().decode(MobileReply.self, from: Data(response.utf8))
                guard reply.version == 1 else { throw Self.failure(nil) }
                return reply
            }
            DispatchQueue.main.async { completion(result) }
        }
        commandSequencer.prepare(operation, kind: fields["kind"] as? String ?? "", instance: fields["instance"] as? String,
                                 afterPrivacyLock: afterPrivacyLock)
        (fields["kind"] as? String == "watch" ? watchWorkers : workers).addOperation(operation)
        return operation
    }

    private var advertisedCapabilities: [String: String] {
        [
            "navigation/v1": "available", "editor/v1": "available", "drafts/v1": "available",
            "number-field/v1": "available", "secure-text-field/v1": "available", "slider/v1": "available", "progress/v1": "available",
            "share/v1": "available", "haptics/v1": "available", "sheets/v1": "available", "announcement/v1": "available",
            "presentation/v1": "available", "files/v1": "available", "pdf-preview/v1": "available", "live/v1": "available", "privacy/v1": "available",
            "sectioned-list/v1": "available", "list-reorder/v1": "available",
            "lifecycle/v1": "available", "table/v1": "available", "grid/v1": "available", "rich-text/v1": "available", "view/v1": "available", "view-patch/v1": "available",
            "viewport/v1": "available", "video/v1": "available",
            "motion/v1": motionProvider.availableOperations().isEmpty ? "unavailable" : "available",
            "photos/v1": backend.fileStreams != nil ? "available" : "unavailable"
        ].merging(GofastrServiceRunner.nativeCapabilities()) { _, service in service }
            .merging(["passkeys/v1": backend.passkeys.isAvailable ? "available" : "unavailable"]) { _, service in service }
            .merging(GofastrServiceRunner.bluetoothLEOperations.contains("connect") ? ["bluetooth-le-gatt/v1": "available"] : [:]) { _, service in service }
            .merging(MobileFileExtensions.capabilities()) { current, service in current == "available" ? current : service }
            .merging(MobileComponentExtensions.capabilities()) { _, service in service }
            .merging(MobileServiceExtensions.capabilities()) { _, service in service }
    }

    func supports(_ capability: String) -> Bool {
        guard let routeCapabilities else { return backend.command == nil }
        return routeCapabilities[capability] == "available"
    }

    func routeScreen(_ route: String, duringStartup: Bool = false) -> MobileScreen? {
        let capabilities = routeCapabilities
        guard capabilities != nil || duringStartup else { return nil }
        return queue.sync {
            guard let encoded = try? backend.render(route, "{}") else { return nil }
            return MobileResponse.routeScreen(from: encoded, capabilities: capabilities)
        }
    }

    func connect(completion: @escaping (Result<MobileReply, Error>) -> Void) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.connect(completion: completion) }
            return
        }
        if #available(iOS 15.0, *) { Task { @MainActor in GofastrStoreKit.shared.start() } }
        let capabilities = advertisedCapabilities
        var operations = MobileComponentExtensions.operations()
        operations["navigation/v1"] = ["deferred-open", "replace", "reset-tabs"]
        operations["drafts/v1"] = ["composer"]
        operations["clipboard/v1"] = ["write", "read-image", "write-image", "read-files", "write-files"]
        if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }
        if backend.fileStreams != nil { operations["photos/v1"] = ["pick-media"] }
        if backend.fileStreams != nil, let extensionPhotos = MobileFileExtensions.capabilities()["photos/v1"],
           extensionPhotos == "available" || extensionPhotos == "fallback" {
            operations["photos/v1"]?.insert("library", at: 0)
        }
        operations["network/v1"] = ["status"]
        operations["notifications/v1"] = ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"]
        operations["deviceinfo/v1"] = ["info", "battery"]
        operations["text-to-speech/v1"] = ["speak"]
        if capabilities["speech-recognition/v1"] == "available" { operations["speech-recognition/v1"] = ["recognize"] }
        if capabilities["scanner/v1"] == "available" { operations["scanner/v1"] = MobileScannerController.operations.map(\.rawValue) }
        if capabilities["calendar/v1"] == "available" { operations["calendar/v1"] = MobileCalendarRequest.operations(enabled: true) }
        if capabilities["print/v1"] == "available" { operations["print/v1"] = ["pdf"] }
        if capabilities["passkeys/v1"] == "available" { operations["passkeys/v1"] = ["create", "sign-in"] }
        operations["ar/v1"] = ["check"]
        if MobileARWorld.capabilities.placementUnavailable == nil { operations["ar/v1"]?.append("place") }
        operations["audio/v1"] = ["select-route"]
        if GofastrServiceRunner.microphoneRecordingAvailable { operations["audio/v1"]?.insert("record", at: 0) }
        operations["store-review/v1"] = ["request"]
        operations["app-settings/v1"] = ["open-app"]
        if capabilities["keep-awake/v1"] == "available" {
            operations["keep-awake/v1"] = ["set"].filter { GofastrServiceRunner.keepAwakeOperations.contains($0) }
        }
        if capabilities["screen-orientation/v1"] == "available" {
            operations["screen-orientation/v1"] = ["portrait", "landscape", "reset"].filter { GofastrServiceRunner.screenOrientationOperations.contains($0) }
        }
        if capabilities["status-bar/v1"] == "available" {
            operations["status-bar/v1"] = ["light-icons", "dark-icons", "reset"].filter { GofastrServiceRunner.statusBarOperations.contains($0) }
        }
        if capabilities["window-brightness/v1"] == "available" {
            operations["window-brightness/v1"] = ["set", "reset"].filter { GofastrServiceRunner.windowBrightnessOperations.contains($0) }
        }
        if capabilities["bluetooth-le/v1"] == "available" {
            operations["bluetooth-le/v1"] = ["scan", "connect", "disconnect", "read", "write", "read-notifications"].filter { GofastrServiceRunner.bluetoothLEOperations.contains($0) }
        }
        if capabilities["nfc/v1"] == "available" {
            operations["nfc/v1"] = ["read-ndef", "write-ndef"].filter { GofastrServiceRunner.nfcOperations.contains($0) }
        }
        operations["video/v1"] = ["play-local", "play-stream", "seek"]
        if capabilities["media-controls/v1"] == "available" {
            operations["media-controls/v1"] = ["publish", "clear", "observe-controls"]
        }
        let availableMotion = motionProvider.availableOperations()
        if capabilities["motion/v1"] == "available" {
            operations["motion/v1"] = ["accelerometer", "gyroscope", "compass"].filter { availableMotion.contains($0) }
            if availableMotion.contains(MobileMotionConstants.barometer) { operations["motion/v1"]?.append(MobileMotionConstants.barometer) }
            if availableMotion.contains(MobileMotionConstants.steps) { operations["motion/v1"]?.append(MobileMotionConstants.steps) }
            if operations["motion/v1"]?.isEmpty == true { operations.removeValue(forKey: "motion/v1") }
        }
        if capabilities["system-handoff/v1"] == "available" { operations["system-handoff/v1"] = GofastrServiceRunner.handoffOperations }
        if viewport == nil { viewport = MobileViewport.current(in: nil) }
        let negotiation = MobileHelloNegotiation(capabilities: capabilities, operations: operations)
        connect(negotiation, completion: completion)
    }

    func connect(_ negotiation: MobileHelloNegotiation, completion: @escaping (Result<MobileReply, Error>) -> Void) {
        negotiation.connect(send: { self.command($0, completion: $1) }) { negotiation, result in
            if case .success(let reply) = result, let capabilities = reply.acceptedCapabilities(negotiation) {
                self.motionRelay?.close()
                self.motionRelay = nil
                self.lifecycleReady = false
                self.visibilityEpoch &+= 1
                self.connection = reply.connection ?? ""
                self.connected = true
                self.appEvents = reply.appEvents == true
                if self.appEvents {
                    if let previous = self.extensionEventSink { MobileExtensionHost.uninstallEventSink(previous) }
                    self.extensionEventSink = MobileExtensionHost.installEventSink { [weak host = self] name, payload in
                        host?.sendExtensionEvent(name: name, payload: payload) ?? false
                    }
                }
                let acceptedOps = reply.contract?.operations ?? [:]
                self.mediaControlsRelay?.close()
                self.mediaControlsRelay = nil
                let canObserveMediaControls = self.appEvents && reply.mediaControlEvents == true &&
                    (acceptedOps["media-controls/v1"]?.contains("observe-controls") ?? false)
                let allowMediaUpdates = canObserveMediaControls && reply.mediaControlsUpdates == true
                self.mediaControls.setUpdatesEnabled(allowMediaUpdates)
                if canObserveMediaControls, let command = self.backend.command {
                    let relay = MobileMediaControlsEventRelay(
                        connection: self.connection,
                        controller: self.mediaControls,
                        allowUpdates: allowMediaUpdates,
                        supportsBackgroundAudio: { MobileMediaControlsEnvironment.supportsBackgroundAudio },
                        sendCommand: command
                    )
                    self.mediaControlsRelay = relay
                    relay.start()
                }
                self.acceptsNotificationReplies = self.appEvents && (acceptedOps["notifications/v1"]?.contains("inline-reply") ?? false)
                let acceptedMotion = self.appEvents ? Set(acceptedOps[MobileMotionConstants.capability] ?? []) : []
                if !acceptedMotion.isEmpty, let backendCommand = self.backend.command {
                    self.motionRelay = MobileMotionEventRelay(
                        connection: self.connection,
                        enabledOperations: acceptedMotion,
                        provider: self.motionProvider,
                        sendInterest: { payload in
                            guard let encoded = try? JSONSerialization.data(withJSONObject: payload),
                                  let response = try? backendCommand(String(decoding: encoded, as: UTF8.self)),
                                  let decoded = try? JSONDecoder().decode(MobileReply.self, from: Data(response.utf8)),
                                  decoded.version == 1,
                                  decoded.error == nil else { return nil }
                            return decoded.motionWatch
                        },
                        sendSample: { payload in
                            guard let encoded = try? JSONSerialization.data(withJSONObject: payload) else { return }
                            _ = try? backendCommand(String(decoding: encoded, as: UTF8.self))
                        }
                    )
                }
                self.bookmarksEnabled = MobileBookmarkStore.contractSupportsBookmarks(
                    capabilities: reply.contract?.capabilities,
                    operations: reply.contract?.operations,
                    advertised: negotiation.operations["files/v1"]?.contains("bookmarks") == true
                )
                self.folderImportEnabled = MobileFolderImport.contractSupportsFolderImport(
                    capabilities: reply.contract?.capabilities,
                    operations: reply.contract?.operations,
                    advertised: negotiation.operations["files/v1"]?.contains("folder-import") == true
                )
                self.supportsAudioRouteSelection = capabilities["audio/v1"] == "available" &&
                    (acceptedOps["audio/v1"]?.contains("select-route") ?? false)
                self.mediaPickEnabled = MobileMediaPickerPolicy.contractSupportsMediaPick(
                    capabilities: reply.contract?.capabilities,
                    operations: reply.contract?.operations,
                    advertised: negotiation.operations["photos/v1"]?.contains("pick-media") == true &&
                        negotiation.operations["files/v1"]?.contains("stream") == true
                )
                self.routeCapabilities = capabilities
                self.supportsDraftNumbers = reply.draftNumbers == true
                self.supportsRetainingOpen = reply.retainingOpen == true
            }
            completion(result)
        }
    }

    // Enqueue in UIKit's notification order, independent of the screen workers.
    func publishVisibility(_ visible: Bool) {
        visibilityEpoch &+= 1
        let epoch = visibilityEpoch
        lifecycleReady = false
        if !visible {
            motionRelay?.stop()
            sendAppEvent(["kind": "lifecycle", "lifecycle": "background"])
            return
        }
        sendAppEvent(["kind": "lifecycle", "lifecycle": "foreground"]) { [weak self] reply in
            DispatchQueue.main.async {
                guard let self, self.connected, self.appEvents, self.visibilityEpoch == epoch,
                      let reply, reply.error == nil else { return }
                self.lifecycleReady = true
                self.syncMotionRelay()
            }
        }
    }

    func setMotionActive(_ visible: Bool, preservePermissionPrompt: Bool = false) {
        motionVisible = visible
        syncMotionRelay(preservePermissionPrompt: preservePermissionPrompt)
    }

    func stopMotion() {
        motionVisible = false
        motionRelay?.stop()
    }

    private func syncMotionRelay(preservePermissionPrompt: Bool = false) {
        if connected && appEvents && lifecycleReady && motionVisible && active && !privacyShielded {
            motionRelay?.foreground()
        } else {
            motionRelay?.suspend(preservePermissionPrompt: preservePermissionPrompt, invalidateLeases: false)
        }
    }

    func sendNotificationReply(_ reply: MobileNotificationReply) -> Bool {
        guard connected else { return false }
        if acceptsNotificationReplies {
            sendAppEvent(["kind": "notification-reply", "notificationReply": reply.wire])
        }
        return true
    }

    /// Sends a compiled extension's event to Go. Main thread.
    func sendExtensionEvent(name: String, payload: String) -> Bool {
        guard connected, appEvents, MobileExtensionHost.validEvent(extensionName: name, payload: payload) else { return false }
        sendAppEvent(["kind": "extension-event", "extensionEvent": ["name": name, "payload": payload]])
        return true
    }

    func closeAppEvents() {
        stopMediaControls()
        visibilityEpoch &+= 1
        lifecycleReady = false
        motionVisible = false
        motionRelay?.close()
        motionRelay = nil
        sendAppEvent(["kind": "events-close"])
        if let token = extensionEventSink {
            MobileExtensionHost.uninstallEventSink(token)
            extensionEventSink = nil
        }
        connected = false
        appEvents = false
        acceptsNotificationReplies = false
        supportsAudioRouteSelection = false
        supportsRetainingOpen = false
    }

    private func sendAppEvent(_ event: [String: Any], completion: ((MobileReply?) -> Void)? = nil) {
        guard appEvents, let command = backend.command else { return }
        let outgoing = event.merging(["version": 1, "connection": connection]) { _, value in value }
        queue.async {
            guard let encoded = try? JSONSerialization.data(withJSONObject: outgoing) else {
                completion?(nil)
                return
            }
            let response = try? command(String(decoding: encoded, as: UTF8.self))
            guard let completion else { return }
            let reply = response.flatMap { try? JSONDecoder().decode(MobileReply.self, from: Data($0.utf8)) }
            completion(reply)
        }
    }

    func open(_ route: String, values: [String: String] = [:], from source: String? = nil, replacing: Bool = false,
              composerSource: String? = nil, completion: @escaping (Result<MobileReply, Error>) -> Void) {
        var fields: [String: Any] = ["kind": "open", "route": route, "values": values]
        if let composerSource { fields["composerSource"] = composerSource }
        if let source, replacing || supportsRetainingOpen {
            fields[replacing ? "instance" : "retaining"] = source
        }
        command(fields, completion: completion)
    }
}

private struct MobileLaunchTheme: Codable {
    let appearance: String?
    let backgroundHex: String?
    let accentHex: String?

    init?(theme: MobileScreenTheme?) {
        guard let theme else { return nil }
        appearance = theme.appearance
        backgroundHex = theme.background?.solidHex
        accentHex = theme.accentHex
        if (appearance ?? "").isEmpty && (backgroundHex ?? "").isEmpty && (accentHex ?? "").isEmpty {
            return nil
        }
    }

    var screenTheme: MobileScreenTheme {
        MobileScreenTheme(
            appearance: appearance,
            background: backgroundHex.map { MobileViewFill(solidHex: $0, gradient: nil) },
            accentHex: accentHex,
            fullBleed: nil,
            sheetStyle: nil
        )
    }
}

private final class MobileLaunchViewController: UIViewController {
    private let titleLabel = UILabel()
    private let spinner = UIActivityIndicatorView(style: .medium)

    init(theme: MobileScreenTheme?) {
        super.init(nibName: nil, bundle: nil)
        let name = (Bundle.main.object(forInfoDictionaryKey: "CFBundleDisplayName") as? String)
            ?? (Bundle.main.object(forInfoDictionaryKey: "CFBundleName") as? String)
            ?? ""
        titleLabel.text = name
        titleLabel.font = UIFont.systemFont(ofSize: 22, weight: .bold)
        titleLabel.textAlignment = .center
        titleLabel.numberOfLines = 2
        titleLabel.isHidden = name.isEmpty
        titleLabel.accessibilityTraits = .header

        spinner.hidesWhenStopped = true
        spinner.accessibilityLabel = "Loading"

        let stack = UIStackView(arrangedSubviews: [titleLabel, spinner])
        stack.axis = .vertical
        stack.alignment = .center
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false

        view.accessibilityIdentifier = "native.launch"
        view.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerXAnchor.constraint(equalTo: view.centerXAnchor),
            stack.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            stack.leadingAnchor.constraint(greaterThanOrEqualTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 24),
            stack.trailingAnchor.constraint(lessThanOrEqualTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -24)
        ])
        apply(theme: theme)
        spinner.startAnimating()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func apply(theme: MobileScreenTheme?, window: UIWindow? = nil) {
        let chrome = MobileFormChrome(theme: theme)
        view.backgroundColor = chrome.canvas ?? .systemBackground
        titleLabel.textColor = chrome.textColor
        spinner.color = chrome.accentColor ?? chrome.secondaryTextColor
        MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: self)
        MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: navigationController)
        if let window {
            MobileFormChrome.applyWindowInterfaceStyle(chrome.interfaceStyle, to: window)
            if let accent = chrome.accentColor {
                window.tintColor = accent
            }
        }
    }

    func stopLoading() {
        spinner.stopAnimating()
    }
}

public final class GofastrNativeRenderer {
    private let host: MobileHost
    // Strong: the window outlives a scene that iOS disconnects and later
    // reconnects, so the Go backend starts once per process.
    private var window: UIWindow?
    private var restoringTabs: MobileTabController?
    private var startQueued = false
    // Written and read only on host.queue, after the queued start.
    private final class StartOutcome { var error: Error?; var stopped = false }
    private let startOutcome = StartOutcome()
    private var starting = true
    private var stopped = false
    private var pendingStartupRoute: MobilePendingRoute?
    private var lifecycleObservers: [NSObjectProtocol] = []
    private var checkpointBatches: [UUID: MobileCheckpointBatch] = [:]
    private var backgroundTask: UIBackgroundTaskIdentifier = .invalid
    private var privacyCover: UIView?
    private var privacyLockPending = false

    public convenience init(backend: GofastrNativeBackend) {
        self.init(host: MobileHost(backend))
    }

    init(host: MobileHost) {
        self.host = host
        host.resetTabs = { [weak self] in self?.resetTabs() ?? false }
        host.openServiceRoute = { [weak self] route in
            guard let self, let url = URL(string: route) else { return false }
            return self.openURL(url)
        }
        MobileNotificationRouter.shared.install { [weak self] route in self?.host.openServiceRoute?(route) ?? false }
        MobileNotificationRouter.shared.installReplyHandler { [weak self] reply in self?.host.sendNotificationReply(reply) ?? false }
    }

    /// Creates the app's window in `scene` and starts the Go backend. When
    /// iOS reconnects a scene it disconnected, the existing window moves to
    /// the new scene with its screens. Apps built with the iOS 27 SDK must
    /// call this from a `UIWindowSceneDelegate`.
    public func makeWindow(scene: UIWindowScene) -> UIWindow {
        if let window {
            window.windowScene = scene
            window.makeKeyAndVisible()
            return window
        }
        return makeWindow(MobileNativeWindow(windowScene: scene))
    }

    /// Creates a window for an app without the scene lifecycle. iOS stops
    /// such an app at launch when it is built with the iOS 27 SDK.
    public func makeWindow() -> UIWindow {
        makeWindow(MobileNativeWindow(frame: UIScreen.main.bounds))
    }

    private func launchThemeKey() -> String {
        "gofastr.native.launch-theme.v1." + host.backend.root()
    }

    private func loadLaunchTheme() -> MobileScreenTheme? {
        guard let data = UserDefaults.standard.data(forKey: launchThemeKey()), data.count <= 4096,
              let cached = try? JSONDecoder().decode(MobileLaunchTheme.self, from: data) else { return nil }
        return cached.screenTheme
    }

    private func saveLaunchTheme(_ theme: MobileScreenTheme?) {
        guard let cached = MobileLaunchTheme(theme: theme),
              let data = try? JSONEncoder().encode(cached), data.count <= 4096 else {
            UserDefaults.standard.removeObject(forKey: launchThemeKey())
            return
        }
        UserDefaults.standard.set(data, forKey: launchThemeKey())
    }

    private func installRootController(_ controller: UIViewController, in window: UIWindow) {
        if !UIAccessibility.isReduceMotionEnabled && window.windowScene != nil {
            UIView.transition(with: window, duration: 0.16, options: [.transitionCrossDissolve, .allowAnimatedContent]) {
                window.rootViewController = controller
            }
        } else {
            window.rootViewController = controller
        }
    }

    private func resetTabs() -> Bool {
        guard !stopped, !starting, let window, let tabs = window.rootViewController as? MobileTabController else { return false }
        starting = true
        pendingStartupRoute = nil
        host.keepAwake.releaseAll()
        host.releaseAllOrientation(in: window)
        host.releaseAllStatusBar(in: window)
        host.releaseAllBrightness(in: window)
        let launch = MobileLaunchViewController(theme: nil)
        let navigation = MobileNavigationController(rootViewController: launch)
        navigation.setNavigationBarHidden(true, animated: false)
        // No cross-dissolve here: it would snapshot the previous account.
        UIView.performWithoutAnimation {
            var presented = tabs.presentedViewController
            while let controller = presented {
                (controller as? UINavigationController)?.viewControllers.forEach { ($0 as? NativeScreenController)?.closeSession() }
                presented = controller.presentedViewController
            }
            tabs.dismiss(animated: false)
            tabs.purge()
            window.rootViewController = navigation
        }
        openRoot(in: window, navigation: navigation, launch: launch, restoreHistory: false) { [weak self] error in
            self?.starting = false
            self?.pendingStartupRoute = nil
            launch.stopLoading()
            launch.showFailure(error)
        }
        return true
    }

    private func openRoot(in window: UIWindow, navigation: UINavigationController, launch: MobileLaunchViewController,
                          restoreHistory: Bool, failStartup: @escaping (Error) -> Void) {
        let host = self.host
        host.open(host.backend.root()) { result in
            guard !self.stopped, window.rootViewController === navigation else {
                host.closeStale(result)
                launch.stopLoading()
                return
            }
            guard case .success(let reply) = result, reply.error == nil, let model = reply.screen else { failStartup(MobileHost.failure(nil)); return }
            self.saveLaunchTheme(model.theme)
            launch.apply(theme: model.theme, window: window)
            if model.tabs?.isEmpty == false {
                let tabs = MobileTabController(screen: model, host: host, reply: reply, restoreHistory: restoreHistory)
                self.restoringTabs = tabs
                tabs.ready = { [weak self = self, weak window = window, weak tabs = tabs] in
                    guard let self, let window, let tabs else { return }
                    guard !self.stopped, self.restoringTabs === tabs else {
                        tabs.cancel()
                        return
                    }
                    self.restoringTabs = nil
                    if self.host.privacyShielded || self.privacyLockPending || UIApplication.shared.applicationState == .background {
                        tabs.retireProtectedScreens()
                    }
                    if !self.host.active {
                        tabs.allRetainedScreens.forEach { $0.suspendReads() }
                    }
                    launch.stopLoading()
                    self.installRootController(tabs, in: window)
                    self.finishStartup()
                }
                tabs.restore()
            } else {
                launch.stopLoading()
                navigation.setNavigationBarHidden(false, animated: false)
                let controller = NativeScreenController(model, host: host, reply: reply)
                if !self.host.active { controller.suspendReads() }
                navigation.setViewControllers([controller], animated: false)
                self.finishStartup()
            }
        }
    }

    private func makeWindow(_ window: UIWindow) -> UIWindow {
        window.tintColor = MobileAppearance.accent
        self.window = window
        host.hostWindow = window
        let launch = MobileLaunchViewController(theme: loadLaunchTheme())
        let navigation = MobileNavigationController(rootViewController: launch)
        navigation.navigationBar.prefersLargeTitles = true
        navigation.setNavigationBarHidden(true, animated: false)
        launch.apply(theme: loadLaunchTheme(), window: window)
        window.rootViewController = navigation
        window.makeKeyAndVisible()
        MobileNotificationRouter.shared.flush()
        start()
        let host = self.host
        let outcome = startOutcome
        let failStartup: (Error) -> Void = { [weak self] error in
            self?.starting = false
            self?.pendingStartupRoute = nil
            launch.stopLoading()
            launch.showFailure(error)
        }
        host.call({
            if let error = outcome.error { throw error }
            return try host.backend.render(host.backend.root(), "{}")
        }) { result in
            guard !self.stopped else { launch.stopLoading(); return }
            switch result {
            case .success(let response):
                guard let screen = response.screen else { failStartup(MobileHost.failure(nil)); return }
                self.saveLaunchTheme(screen.theme)
                launch.apply(theme: screen.theme, window: window)
                if host.backend.command == nil {
                    launch.stopLoading()
                    navigation.setNavigationBarHidden(false, animated: false)
                    navigation.setViewControllers([NativeScreenController(screen, host: host)], animated: false)
                } else {
                    host.connect { result in
                        guard !self.stopped else { launch.stopLoading(); host.closeAppEvents(); return }
                        guard case .success(let hello) = result, hello.error == nil else { failStartup(MobileHost.failure(nil)); return }
                        MobileNotificationRouter.shared.flushReplies()
                        host.setMotionActive(self.isMotionSceneActive && host.active && !host.privacyShielded)
                        host.publishVisibility(UIApplication.shared.applicationState != .background)
                        self.openRoot(in: window, navigation: navigation, launch: launch, restoreHistory: true, failStartup: failStartup)
                    }
                }
            case .failure(let error):
                failStartup(error)
            }
        }
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompts: true)
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend()
            MobileComponentExtensions.leftSinceAction = true
            self?.host.mediaControls.handleDidEnterBackground()
            self?.host.publishVisibility(false)
            self?.lockProtectedScreens()
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIApplication.willEnterForegroundNotification, object: nil, queue: .main) { [weak self] _ in
            self?.host.mediaControls.handleWillEnterForeground()
            self?.host.publishVisibility(true)
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
            self?.host.mediaControls.handleWillEnterForeground()
            self?.resume()
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIApplication.willTerminateNotification, object: nil, queue: .main) { [weak self] _ in
            if let self {
                self.host.releaseAllBrightness(in: self.window)
                self.host.bluetoothLE.dispose()
                self.host.stopMediaControls()
                self.host.stopMotion()
            }
            self?.checkpoint()
        })
        #if !targetEnvironment(macCatalyst)
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScreen.brightnessDidChangeNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self else { return }
            let activeScreen = MobileWindowBrightnessEnvironment.screen(for: self.window)
            if let changed = notification.object as? UIScreen {
                guard activeScreen == nil || changed === activeScreen else { return }
                self.host.brightness.externalBrightnessChanged(current: Double(changed.brightness))
            } else {
                self.host.brightness.externalBrightnessChanged(current: activeScreen.map { Double($0.brightness) })
            }
        })
        #endif
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.didActivateNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            self.host.mediaControls.handleWillEnterForeground()
            if !self.stopped && !self.privacyLockPending && self.host.active && !self.host.privacyShielded {
                self.host.setMotionActive(true)
                self.retainedScreens.forEach { $0.resumeVideoForActiveScene() }
            }
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.willDeactivateNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            self.host.releaseAllScreenOverrides(in: self.window)
            self.host.foreground.suspendBluetoothLE(preservePermissionPrompt: true)
            self.host.bluetoothLE.suspend(preservePermissionPrompt: true)
            self.retainedScreens.forEach { $0.suspendVideoForScene() }
            self.host.setMotionActive(false, preservePermissionPrompt: true)
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.didActivateNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            guard !self.stopped, !self.privacyLockPending, self.host.active, !self.host.privacyShielded else { return }
            self.host.bluetoothLE.resume()
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            self.host.releaseAllScreenOverrides(in: self.window)
            self.host.foreground.suspendBluetoothLE(preservePermissionPrompt: false)
            self.host.bluetoothLE.suspend(preservePermissionPrompt: false)
            self.host.foreground.suspendNFC()
            self.retainedScreens.forEach { $0.suspendVideoForScene() }
            self.host.mediaControls.handleDidEnterBackground()
            self.host.setMotionActive(false, preservePermissionPrompt: false)
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.willEnterForegroundNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            self.host.mediaControls.handleWillEnterForeground()
        })
        lifecycleObservers.append(NotificationCenter.default.addObserver(forName: UIScene.didDisconnectNotification, object: nil, queue: .main) { [weak self] notification in
            guard let self, let scene = self.window?.windowScene, (notification.object as? UIScene) === scene else { return }
            self.host.releaseAllScreenOverrides(in: self.window)
            self.host.foreground.suspendBluetoothLE(preservePermissionPrompt: false)
            self.host.bluetoothLE.suspend(preservePermissionPrompt: false)
            self.host.foreground.suspendNFC()
            self.retainedScreens.forEach { $0.disposeVideoForScene() }
            self.host.mediaControls.handleSceneDidDisconnect()
            self.host.stopMotion()
        })
        return window
    }

    @discardableResult
    public func openURL(_ url: URL) -> Bool {
        guard let route = MobileLocalRoute.normalize(url) else { return false }
        return openLocalRoute(route)
    }

    @discardableResult
    public func openUniversalLink(_ activity: NSUserActivity, allowedHosts: [String]) -> Bool {
        MobileUniversalLink.open(activity, allowedHosts: allowedHosts, route: openLocalRoute)
    }

    // An AppIntent can run after application launch but before scene connection
    // or activation. Reuse the cold-link slot and its negotiated capability check.
    func openAppIntentRoute(_ route: String) -> Bool {
        guard Thread.isMainThread, let route = MobileLocalRoute.validate(route), !stopped, startQueued,
              host.backend.command != nil, pendingStartupRoute == nil else { return false }
        if !starting && host.active && !privacyLockPending && UIApplication.shared.applicationState == .active {
            return openLocalRoute(route)
        }
        guard let target = host.routeScreen(route, duringStartup: starting) else { return false }
        pendingStartupRoute = MobilePendingRoute(route: route, screen: target)
        return true
    }

    @discardableResult
    public func openQuickAction(_ shortcutItem: UIApplicationShortcutItem) -> Bool {
        guard let route = MobileQuickActionsStore.route(for: shortcutItem) else { return false }
        return openAppIntentRoute(route)
    }

    @discardableResult
    public func openSpotlightActivity(_ userActivity: NSUserActivity) -> Bool {
        #if canImport(CoreSpotlight) && os(iOS)
        let group = Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? ""
        guard let route = MobileSpotlightStore.route(for: userActivity, appGroup: group) else { return false }
        return openAppIntentRoute(route)
        #else
        return false
        #endif
    }

    private struct MobileIntentResolution: Decodable {
        let mode: String
        let route: String
        let action: String?
        let values: [String: String]?
        let dialog: String?
    }

    func openResolvedAppIntent(_ resolvedJSON: String) -> String? {
        guard let resolved = try? JSONDecoder().decode(MobileIntentResolution.self, from: Data(resolvedJSON.utf8)),
              openAppIntentRoute(resolved.route) else { return nil }
        return resolved.dialog ?? ""
    }

    @MainActor
    func performResolvedBackgroundAppIntent(_ resolvedJSON: String) async -> String? {
        guard let resolved = try? JSONDecoder().decode(MobileIntentResolution.self, from: Data(resolvedJSON.utf8)),
              let action = resolved.action, !action.isEmpty else { return nil }
        let ok = await withCheckedContinuation { continuation in
            runBackgroundAppIntent(route: resolved.route, action: action, values: resolved.values ?? [:]) { succeeded in
                continuation.resume(returning: succeeded)
            }
        }
        return ok ? (resolved.dialog ?? "") : nil
    }

    /// Runs a declared background App Intent action headlessly against the Go
    /// backend once started, serialized on the host's startup/legacy queue.
    func runBackgroundAppIntent(route: String, action: String, values: [String: String], completion: @escaping (Bool) -> Void) {
        guard Thread.isMainThread else {
            DispatchQueue.main.async { self.runBackgroundAppIntent(route: route, action: action, values: values, completion: completion) }
            return
        }
        guard let route = MobileLocalRoute.validate(route), !action.isEmpty, !stopped else {
            completion(false)
            return
        }
        let encodedValues: String
        do {
            let data = try JSONEncoder().encode(values)
            encodedValues = String(decoding: data, as: UTF8.self)
        } catch {
            completion(false)
            return
        }
        start()
        let host = self.host
        let outcome = startOutcome
        host.queue.async { [weak self] in
            let ok: Bool
            if self == nil || outcome.error != nil || outcome.stopped {
                ok = false
            } else {
                do {
                    let encoded = try host.backend.dispatch(route, action, encodedValues)
                    ok = MobileResponse.acceptsBackgroundDispatch(encoded)
                } catch {
                    ok = false
                }
            }
            DispatchQueue.main.async { completion(ok) }
        }
    }

    private func openLocalRoute(_ route: String) -> Bool {
        guard Thread.isMainThread else { return DispatchQueue.main.sync { self.openLocalRoute(route) } }
        guard !stopped, window != nil, host.backend.command != nil, pendingStartupRoute == nil else { return false }
        let inactive = !host.active || privacyLockPending || UIApplication.shared.applicationState != .active
        if !starting && !inactive {
            if let tabs = window?.rootViewController as? MobileTabController {
                guard tabs.canOpenRoute else { return false }
            } else if let navigation = window?.rootViewController as? UINavigationController {
                guard navigation.presentedViewController == nil, let screen = navigation.topViewController as? NativeScreenController,
                      !screen.navigationBlocked, screen.presentedViewController == nil else { return false }
            } else { return false }
        }
        guard let target = host.routeScreen(route, duringStartup: starting) else { return false }
        if starting || inactive { pendingStartupRoute = MobilePendingRoute(route: route, screen: target) }
        else { openRoute(route, draftKey: target.form?.draft?.key) }
        return true
    }

    public func checkpoint() {
        checkpoint { _ in }
    }

    public func checkpoint(completion: @escaping (Bool) -> Void) {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.checkpoint(completion: completion) }; return }
        guard !stopped else { completion(false); return }
        (window?.rootViewController as? MobileTabController)?.persist()
        let controllers = retainedScreens.filter { $0.isViewLoaded }
        guard !controllers.isEmpty else { completion(true); return }
        let identifier = UUID()
        let batch = MobileCheckpointBatch(count: controllers.count) { [weak self] stored in
            if let self {
                self.checkpointBatches.removeValue(forKey: identifier)
                if self.checkpointBatches.isEmpty { self.endBackgroundTask() }
            }
            completion(stored)
        }
        checkpointBatches[identifier] = batch
        if backgroundTask == .invalid {
            backgroundTask = UIApplication.shared.beginBackgroundTask(withName: "GoFastr draft checkpoint") { [weak self] in
                guard Thread.isMainThread else { DispatchQueue.main.async { self?.expireCheckpoints() }; return }
                self?.expireCheckpoints()
            }
        }
        controllers.forEach { $0.checkpointForBackground(completion: batch.complete) }
        if backgroundTask == .invalid { batch.expire() }
    }

    public func suspend() {
        suspend(preservePermissionPrompts: false)
    }

    private func suspend(preservePermissionPrompts: Bool) {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.suspend(preservePermissionPrompts: preservePermissionPrompts) }; return }
        guard !stopped else { return }
        if retainedScreens.contains(where: { $0.protectionReturnRoute != nil }), privacyCover == nil, let window {
            let cover = UIView(frame: window.bounds)
            cover.autoresizingMask = [.flexibleWidth, .flexibleHeight]
            cover.backgroundColor = .systemBackground
            window.addSubview(cover)
            privacyCover = cover
            host.privacyShielded = true
        }
        host.interruptedServiceID = preservePermissionPrompts ? host.foreground.activeServiceID : nil
        host.active = false
        host.foregroundGeneration += 1
        host.keepAwake.releaseAll()
        host.releaseAllOrientation(in: window)
        host.releaseAllStatusBar(in: window)
        host.releaseAllBrightness(in: window)
        host.setMotionActive(false, preservePermissionPrompt: preservePermissionPrompts)
        host.foreground.suspendAR(preservePermissionPrompt: preservePermissionPrompts)
        host.foreground.suspendBluetoothLE(preservePermissionPrompt: preservePermissionPrompts)
        host.bluetoothLE.suspend(preservePermissionPrompt: preservePermissionPrompts)
        retainedScreens.forEach { $0.remaskSecureFields() }
        if !preservePermissionPrompts { host.foreground.suspendPrint() }
        if !preservePermissionPrompts { host.foreground.backgroundClipboard() }
        if !preservePermissionPrompts { host.foreground.suspendFileStreams() }
        if !preservePermissionPrompts { host.foreground.suspendPasskeys() }
        if !preservePermissionPrompts { host.foreground.suspendAudioRoute() }
        if !preservePermissionPrompts { host.foreground.suspendNFC() }
        retainedScreens.forEach { $0.suspendReads(preservePermissionPrompts: preservePermissionPrompts) }
        checkpoint()
    }

    private var isMotionSceneActive: Bool {
        if let scene = window?.windowScene {
            return scene.activationState == .foregroundActive
        }
        return UIApplication.shared.applicationState == .active
    }

    public func resume() {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.resume() }; return }
        guard !stopped, !privacyLockPending, UIApplication.shared.applicationState == .active else { return }
        privacyCover?.removeFromSuperview()
        privacyCover = nil
        host.privacyShielded = false
        host.active = true
        host.bluetoothLE.resume()
        host.setMotionActive(isMotionSceneActive)
        retainedScreens.forEach { $0.resumeVisibleReads() }
        if !starting { deliverPendingStartupRoute() }
        MobileNotificationRouter.shared.flush()
    }

    private func lockProtectedScreens() {
        guard !privacyLockPending, retainedScreens.contains(where: { $0.protectionReturnRoute != nil }) else { return }
        privacyLockPending = true
        host.privacyShielded = true
        host.setMotionActive(false, preservePermissionPrompt: false)
        if let tabs = (window?.rootViewController as? MobileTabController) ?? restoringTabs {
            tabs.retireProtectedScreens()
        } else if let navigation = window?.rootViewController as? UINavigationController {
            let retained = navigation.viewControllers.filter { controller in
                guard let screen = controller as? NativeScreenController, screen.protectionReturnRoute != nil else { return true }
                screen.retireProtectedScreen()
                return false
            }
            navigation.setViewControllers(retained, animated: false)
        }
        host.command(["kind": "lock"]) { [weak self] result in
            guard let self else { return }
            guard case .success(let reply) = result, reply.error == nil else {
                if let cover = self.privacyCover {
                    let message = UILabel(frame: cover.bounds.insetBy(dx: 24, dy: 24))
                    message.autoresizingMask = [.flexibleWidth, .flexibleHeight]
                    message.numberOfLines = 0
                    message.textAlignment = .center
                    message.text = "Protected notes are locked. Restart Notes to continue."
                    cover.addSubview(message)
                }
                return
            }
            self.privacyLockPending = false
            self.resume()
        }
    }

    private var retainedScreens: [NativeScreenController] {
        if let tabs = window?.rootViewController as? MobileTabController { return tabs.retainedScreens }
        if let tabs = restoringTabs { return tabs.allRetainedScreens }
        return (window?.rootViewController as? UINavigationController)?.viewControllers.compactMap { $0 as? NativeScreenController } ?? []
    }

    private func endBackgroundTask() {
        let task = backgroundTask
        backgroundTask = .invalid
        if task != .invalid { UIApplication.shared.endBackgroundTask(task) }
    }

    private func expireCheckpoints() {
        let batches = Array(checkpointBatches.values)
        checkpointBatches.removeAll()
        endBackgroundTask()
        batches.forEach { $0.expire() }
    }

    private func finishStartup() {
        starting = false
        deliverPendingStartupRoute()
    }

    private func deliverPendingStartupRoute() {
        guard !stopped, !starting, host.active, !privacyLockPending,
              UIApplication.shared.applicationState == .active,
              pendingStartupRoute != nil else { return }
        let pending = pendingStartupRoute
        pendingStartupRoute = nil
        if let route = pending?.routeIfSupported(by: host.routeCapabilities) {
            _ = openLocalRoute(route)
        }
    }

    private func openRoute(_ route: String, draftKey: String?) {
        guard !stopped else { return }
        if let tabs = window?.rootViewController as? MobileTabController { tabs.open(route, draftKey: draftKey); return }
        guard let navigation = window?.rootViewController as? UINavigationController, let source = navigation.topViewController as? NativeScreenController else { return }
        source.prepareForNavigation { [weak self] safe in
            guard let self, safe else { return }
            if let target = navigation.viewControllers.first(where: {
                guard let screen = $0 as? NativeScreenController else { return false }
                return screen.route == route || (draftKey != nil && screen.draftKey == draftKey)
            }) {
                guard let index = navigation.viewControllers.firstIndex(of: target),
                      navigation.viewControllers.dropFirst(index + 1).allSatisfy({ ($0 as? NativeScreenController)?.navigationBlocked != true }) else { return }
                navigation.viewControllers.dropFirst(index + 1).forEach { ($0 as? NativeScreenController)?.closeSession() }
                navigation.popToViewController(target, animated: true)
                return
            }
            source.setNavigationInFlight(true)
            self.host.open(route) { result in
                source.setNavigationInFlight(false)
                guard source.navigationStillSafe else {
                    self.host.closeStale(result)
                    return
                }
                guard case .success(let reply) = result, reply.error == nil, let model = reply.screen else { source.showFailure(MobileHost.failure(nil)); return }
                navigation.pushViewController(NativeScreenController(model, host: self.host, reply: reply), animated: true)
            }
        }
    }

    /// Queues the Go backend's start, once per process, on the serial startup
    /// queue. Call it from `application(_:didFinishLaunchingWithOptions:)`: a
    /// launch in the background (a refresh task) connects no scene, so
    /// `makeWindow(scene:)` may never run. `makeWindow` and `afterStart` call
    /// it too. Must be called on the main thread.
    public func start() {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.start() }; return }
        guard !startQueued else { return }
        startQueued = true
        let backend = host.backend
        let outcome = startOutcome
        let directory = host.appDataDirectory.path
        // For C libraries that read TZ. Go does not use it on iOS:
        // internal/localzone sets time.Local when the process loads.
        setenv("TZ", TimeZone.current.identifier, 0)
        host.queue.async {
            do { try backend.start(directory) } catch { outcome.error = error }
        }
    }

    /// Runs `work` on the startup queue once the backend start has returned,
    /// queuing that start first if nothing has. `work` must move long tasks
    /// off the startup queue.
    public func afterStart(_ work: @escaping () -> Void) {
        start()
        host.queue.async(execute: work)
    }

    public func stop() {
        guard Thread.isMainThread else { DispatchQueue.main.async { self.stop() }; return }
        stopped = true
        host.active = false
        host.foregroundGeneration += 1
        host.keepAwake.releaseAll()
        host.releaseAllOrientation(in: window)
        host.releaseAllStatusBar(in: window)
        host.releaseAllBrightness(in: window)
        host.bluetoothLE.dispose()
        host.stopMediaControls()
        retainedScreens.forEach { $0.suspendReads() }
        if let tabs = restoringTabs {
            restoringTabs = nil
            tabs.cancel()
        }
        expireCheckpoints()
        host.foreground.cancel()
        pendingStartupRoute = nil
        lifecycleObservers.forEach(NotificationCenter.default.removeObserver)
        lifecycleObservers.removeAll()
        host.closeAppEvents()
        host.queue.async {
            self.startOutcome.stopped = true
            try? self.host.backend.stop()
        }
    }

    deinit {
        lifecycleObservers.forEach(NotificationCenter.default.removeObserver)
        let host = self.host
        let window = self.window
        if Thread.isMainThread {
            host.releaseAllBrightness(in: window)
            host.bluetoothLE.dispose()
            host.stopMediaControls()
            host.stopMotion()
        } else {
            DispatchQueue.main.async {
                host.releaseAllBrightness(in: window)
                host.bluetoothLE.dispose()
                host.stopMediaControls()
                host.stopMotion()
            }
        }
        let task = backgroundTask
        if task != .invalid {
            if Thread.isMainThread { UIApplication.shared.endBackgroundTask(task) }
            else { DispatchQueue.main.async { UIApplication.shared.endBackgroundTask(task) } }
        }
    }
}

final class NativeScreenController: UIViewController, UITableViewDataSource, UITableViewDelegate, UISearchResultsUpdating, UITextFieldDelegate, UITextViewDelegate {
    private var screen: MobileScreen {
        // A new ScrollTo is applied after a layout pass, which a refresh that changes nothing else does not cause.
        didSet { if isViewLoaded, hasNewScrollTarget { view.setNeedsLayout() } }
    }
    private var listHasMovableRows: Bool
    private let host: MobileHost
    private(set) var tabMetadataGeneration = 0
    private var table: UITableView?
    private var collectionGrid: MobileCollectionGridView?
    private var sortableTable: MobileSortableTableView?
    private var tableState: MobileTableState
    private var tableNeedsRefresh = false
    private var richTextView: MobileRichTextView?
    private var search: UISearchController?
    private var pendingSearch: DispatchWorkItem?
    private var revision = 0
    private var appeared = false
    private var busy = false
    private var busyIndicator: UIActivityIndicatorView?
    private var busyGeneration = 0
    private lazy var leaveButton = UIBarButtonItem(title: nil, style: .plain, target: self, action: #selector(close))
    private var inputs: [String: UIView] = [:]
    private var baseline: [String: String] = [:]
    private var secureStore = MobileSecureFieldStore()
    private var instance: String?
    private var viewRevision = 0
    private var editor: MobileEditor?
    private var bufferRevision = 0
    private var pendingCheckpoint: DispatchWorkItem?
    private var checkpointFence = MobileCheckpointFence()
    private var checkpointDeferral = MobileCheckpointDeferral()
    private var observedEffects = Set<String>()
    private var observedServices = Set<String>()
    private let status = UILabel()
    private var contentScroll: UIScrollView?
    private var composerBar: MobileComposerBar?
    private lazy var composerDraft = MobileComposerDraft { [weak self] text, revision, done in
        guard let self, !self.ownerClosed, !self.privacyRevoked, let instance = self.instance else { done(false); return }
        self.host.command(["kind": "composer-draft", "revision": revision, "instance": instance,
                           "values": ["text": text]]) { [weak self] result in
            guard case .success(let reply) = result, reply.error == nil, reply.revision == revision else {
                done(false)
                if let self, self.liveVisible, !self.ownerClosed {
                    let message = "The composer draft could not be stored or cleared."
                    self.showAnnouncementToast(message)
                    self.announceFailure(message)
                }
                return
            }
            done(true)
        }
    }
    private var composerRefreshRefused = false
    private var composerTriggerTray: MobileComposerTriggerTray?
    private weak var activeTriggerSheet: MobileComposerTriggerSheetController?
    private var keyboardObservers: [NSObjectProtocol] = []
    private var currentKeyboardOverlap: CGFloat = 0
    private var baseScrollBottomInset: CGFloat?
    private weak var trackedScrollView: UIScrollView?
    private weak var lastObservedComposerScroll: UIScrollView?
    private var lastComposerScrollHeight: CGFloat = 0
    private var lastComposerScrollBottomInset: CGFloat = 0
    private var didInitialAutoScroll = false
    private var composerAutoScrollPending = false
    private var composerReturnsToBottom = false
    /// An AutoScroll screen stays at its newest content from opening until the reader scrolls.
    private var composerFollowsBottom = true
    /// A smooth scroll waits for the next run loop, so layout must not jump there first.
    private var composerSmoothScrollPending = false
    private var composerFollowed: ComposerFollowedLayout?

    private struct ComposerFollowedLayout {
        weak var scroll: UIScrollView?
        var contentHeight: CGFloat
        var viewportHeight: CGFloat
        var topInset: CGFloat
        var bottomInset: CGFloat
        var offsetY: CGFloat

        init(_ scroll: UIScrollView) {
            self.scroll = scroll
            contentHeight = scroll.contentSize.height
            viewportHeight = scroll.bounds.height
            topInset = scroll.adjustedContentInset.top
            bottomInset = scroll.adjustedContentInset.bottom
            offsetY = scroll.contentOffset.y
        }

        func sameSizes(as other: Self) -> Bool {
            scroll === other.scroll && contentHeight == other.contentHeight && viewportHeight == other.viewportHeight
                && topInset == other.topInset && bottomInset == other.bottomInset
        }
    }
    private var progressView: MobileProgressView?
    private var textLabel: UILabel?
    private var imageGallery: MobileImageGallery?
    private var attachmentList: MobileAttachmentList?
    private var filePreviewHeader: UIStackView?
    private var filePreviewText: UIStackView?
    private var pdfPreview: MobilePDFPreviewControl?
    private var videoPlayerView: MobileVideoPlayerView?
    private var videoContainer: UIView?
    var videoPlayer: MobileVideoPlayerView? { videoPlayerView }
    private var mediaRefreshGeneration = MobileReadGeneration()
    private var componentViews: MobileComponentViews?
    private var viewTreeHost: MobileViewTreeHost?
    private var announcementToast: UIView?
    private var announcementToastLabel: UILabel?
    private var announcementToastBottom: NSLayoutConstraint?
    private var announcementToastHideWork: DispatchWorkItem?
    private var fieldErrors: [String: UILabel] = [:]
    /// The topmost view of each field, for scrolling to it with its error.
    private var fieldTops: [String: UIView] = [:]
    /// Speaks why an action was refused. Checks replace it to read the text.
    var announceFailure: (String) -> Void = { UIAccessibility.post(notification: .announcement, argument: $0) }
    private var groupedCards: [MobileGroupedCardView] = []
    private static let groupedControlKinds: Set<String> = ["select", "combobox", "toggle", "date", "time"]
    private var detailsGroup: MobileDisclosureGroup?
    private var renderedChromeActions: [MobileAction]?
    private var renderedChromeSelectionMode: Bool?
    private var renderedChromeReorderMode: Bool?
    private var renderedChromeLocalization: MobileScreenLocalization?
    var loc: MobileScreenLocalization { screen.localization ?? MobileScreenLocalization() }
    private var currentFormChrome: MobileFormChrome { MobileFormChrome(theme: screen.theme, localization: screen.localization) }
    private var listQuery: [String: String] = [:]
    private var selection: MobileListSelectionState
    private var selectionMode = false
    private var reorderMode = false
    private var needsReorderControlRefresh = false
    private var pendingFocusRowID: String?
    private var listHeaderLabel: UILabel?
    private var listLoading = false
    private var viewLoading = false {
        didSet {
            guard oldValue, !viewLoading else { return }
            // The reply is applied in this turn; release overlays after it.
            DispatchQueue.main.async { [weak self] in
                guard let self, !self.viewLoading else { return }
                self.viewTreeHost?.holdsOverlays = false
            }
        }
    }
    /// A view read was dropped by disappearing or suspending before its
    /// reply arrived, so the next appearance reads the view again.
    private var viewNeedsRefresh = false
    private var loadingFooterRevision: Int?
    private var listNeedsRefresh = false
    private var liveVisible = false
    private var pendingViewport: DispatchWorkItem?
    private var watchPaused = false
    private var awaitingDismissal = false
    private var watchGeneration = MobileReadGeneration()
    private var componentRefreshGeneration = MobileReadGeneration()
    private var liveReadRecovery = MobileReadRecovery()
    private var watchOperation: Operation?
    private var liveVersion: String?
    private var readMessage: String?
    private var readFailed = false
    private var filterHeader: UIStackView?
    private var loadMore: UIButton?
    private struct QueuedViewAction {
        let action: String
        let extraValues: [String: String]
        var sentInput: MobileViewTreeHost.DispatchedTextInput? = nil
        var popoverAnchor: MobilePopoverAnchor = .none
    }
    private static let maxQueuedViewActions = 128
    private var queuedViewActions: [QueuedViewAction] = []
    private var actionValues: [String: String] = [:]
    // Parameters can include a password or message. Keep only keyed fingerprints
    // for comparing targets, including row IDs and the composer edit marker.
    private lazy var parameterKey = SymmetricKey(size: .bits256)
    private struct SubmissionTarget: Hashable {
        let action: String
        let parameters: [String: Data]
    }
    private struct InputRevision: Equatable {
        let fields: Int
        let secure: Int
        let composer: Int

        func matches(_ other: Self, for target: SubmissionTarget) -> Bool {
            fields == other.fields && secure == other.secure &&
                (target.parameters["_gfw_composer_edit"] == nil || composer == other.composer)
        }
    }
    private var inputRevision: InputRevision {
        InputRevision(fields: bufferRevision, secure: secureStore.editRevision, composer: composerBar?.editRevision ?? 0)
    }
    private struct Submission {
        let target: SubmissionTarget
        let revision: InputRevision
        let source: String?
        var foregroundGeneration: Int
        let committing: Bool
        let imagePasteToken: Int?
        let popoverAnchor: MobilePopoverAnchor
        var confirmed = false
    }
    private var submission: Submission?
    private var savedActions: [SubmissionTarget: InputRevision] = [:]
    private var operationUnconfirmed = false
    private var renderedMutationRevision: Int
    private var navigationPermit = -1
    private var privacyRevoked = false
    private var ownerClosed = false
    let protectionReturnRoute: String?
    var skipRefreshOnAppear = false
    var route: String { screen.route }
    var instanceID: String? { instance }
    var draftKey: String? { screen.form?.draft?.key }
    var navigationBlocked: Bool { privacyRevoked || !host.active || busy || operationUnconfirmed || host.foreground.isActive || editor?.pending == true || editor?.unknown == true }
    var hasUncertainEditor: Bool { operationUnconfirmed || editor?.pending == true || editor?.unknown == true }
    var navigationStillSafe: Bool { !navigationBlocked && navigationPermit == bufferRevision }
    var hasDirtyForm: Bool { dirty }
    private var dirty: Bool { screen.form != nil && fieldValues != baseline }
    private var reorderGuard: MobileListReorderGuard {
        MobileListReorderGuard(
            navigationBlocked: navigationBlocked,
            listLoading: listLoading,
            modalActive: presentedViewController != nil,
            capabilityNegotiated: host.supports("list-reorder/v1")
        )
    }
    private var offersReorder: Bool { listHasMovableRows && host.supports("list-reorder/v1") }
    private var canReorderList: Bool { listHasMovableRows && reorderGuard.allowsInteraction }

    init(_ screen: MobileScreen, host: MobileHost, reply: MobileReply? = nil) {
        self.screen = screen
        listHasMovableRows = screen.list?.hasMovableRows == true
        self.host = host
        tabMetadataGeneration = (screen.tabs?.isEmpty == false) ? host.nextTabMetadataGeneration() : 0
        protectionReturnRoute = screen.protection?.lockRoute
        instance = reply?.instance
        viewRevision = reply?.viewRevision ?? 0
        editor = reply?.editor
        bufferRevision = reply?.revision ?? 0
        selection = MobileListSelectionState(screen.list?.selection)
        selectionMode = !selection.selected.isEmpty
        tableState = MobileTableState(screen.table)
        listQuery = screen.values ?? [:]
        renderedMutationRevision = host.mutationRevision
        liveVersion = reply?.dataVersion ?? screen.live?.version
        super.init(nibName: nil, bundle: nil)
        title = screen.title
        navigationItem.prompt = screen.prompt
        navigationItem.largeTitleDisplayMode = screen.largeTitle == true ? .always : .never
        secureStore.register(fields: screen.form?.fields ?? [])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override var preferredStatusBarStyle: UIStatusBarStyle {
        host.preferredStatusBarStyle(for: keepAwakeOwner)
    }

    override var supportedInterfaceOrientations: UIInterfaceOrientationMask {
        host.effectiveSupportedInterfaceOrientations()
    }

    let keepAwakeOwner = UUID()
    var keepAwakeController: MobileKeepAwakeController { host.keepAwake }
    var orientationController: MobileScreenOrientationController { host.orientation }
    var statusBarController: MobileStatusBarController { host.statusBar }
    var brightnessController: MobileWindowBrightnessController { host.brightness }
    var bluetoothLEController: MobileBluetoothLEController { host.bluetoothLE }

    var isBluetoothLEForegroundOwner: Bool {
        host.active && !host.privacyShielded && liveVisible && !ownerClosed && !privacyRevoked
            && (navigationController == nil || navigationController?.topViewController === self)
    }
    var mediaControlsController: MobileMediaControlsController { host.mediaControls }

    private var isSceneForegroundActive: Bool {
        guard let scene = viewIfLoaded?.window?.windowScene else { return true }
        return scene.activationState == .foregroundActive
    }

    func releaseScreenOverrides() {
        host.keepAwake.release(owner: keepAwakeOwner)
        host.releaseOrientation(owner: keepAwakeOwner, in: viewIfLoaded?.window)
        host.releaseStatusBar(owner: keepAwakeOwner, from: self, in: viewIfLoaded?.window)
        host.releaseBrightness(owner: keepAwakeOwner, in: viewIfLoaded?.window)
    }

    func suspendVideoForModal() {
        if videoPlayerView?.isPresentingFullScreen != true {
            videoPlayerView?.pause()
        }
    }

    func suspendVideoForScene() {
        videoPlayerView?.suspend()
    }

    func disposeVideoForScene() {
        videoPlayerView?.dispose()
        videoPlayerView = nil
        videoContainer = nil
    }

    func resumeVideoForActiveScene() {
        guard !privacyRevoked, isViewLoaded, host.active else { return }
        if videoPlayerView?.isPresentingFullScreen == true {
            videoPlayerView?.resume()
            return
        }
        guard liveVisible, view.window != nil, navigationController == nil || navigationController?.topViewController === self else { return }
        videoPlayerView?.resume()
    }

    override func present(_ viewControllerToPresent: UIViewController, animated flag: Bool, completion: (() -> Void)? = nil) {
        releaseScreenOverrides()
        if videoPlayerView?.shouldPreservePlayback(forPresenting: viewControllerToPresent) != true {
            videoPlayerView?.pause()
        }
        super.present(viewControllerToPresent, animated: flag, completion: completion)
    }

    deinit {
        let host = self.host
        let owner = keepAwakeOwner
        let video = videoPlayerView
        if Thread.isMainThread {
            video?.dispose()
            host.keepAwake.release(owner: owner)
            host.releaseOrientation(owner: owner, in: nil)
            host.releaseStatusBar(owner: owner, from: nil, in: nil)
            host.releaseBrightness(owner: owner, in: nil)
            host.bluetoothLE.ownerLost(owner)
        } else {
            DispatchQueue.main.async {
                video?.dispose()
                host.keepAwake.release(owner: owner)
                host.releaseOrientation(owner: owner, in: nil)
                host.releaseStatusBar(owner: owner, from: nil, in: nil)
                host.releaseBrightness(owner: owner, in: nil)
                host.bluetoothLE.ownerLost(owner)
            }
        }
        announcementToastHideWork?.cancel()
        for observer in keyboardObservers {
            NotificationCenter.default.removeObserver(observer)
        }
        keyboardObservers.removeAll()
        secureStore.clearAll()
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.tintColor = MobileAppearance.accent
        view.backgroundColor = (screen.list == nil && screen.table == nil) ? .systemBackground : .systemGroupedBackground
        applyTheme(allowSharedChrome: false)
        applyChrome()
        if let viewNode = screen.view { buildViewTree(viewNode) }
        else if let list = screen.list { buildListContent(list) }
        else if let tableModel = screen.table { buildTable(tableModel) }
        else if let form = screen.form { buildForm(form) }
        else if let preview = screen.filePreview { buildFilePreview(preview) }
        else if let richText = screen.richText, !richText.isEmpty { buildRichText(richText) }
        else if let content = screen.text { buildText(content) }
        else if screen.components?.isEmpty == false || screen.progress != nil || screen.video != nil { buildText("") }
    }

    override func viewWillAppear(_ animated: Bool) {
        if host.active, screen.view != nil {
            viewTreeHost?.holdsOverlays = appeared && viewNeedsRefresh
            viewTreeHost?.activate(screen.view, components: screen.components ?? [])
            syncContentScrollView()
        }
        super.viewWillAppear(animated)
        applyTheme(allowSharedChrome: true)
        applyBackButtonTitle()
        syncTabBadges()
        liveReadRecovery.reset()
        progressView?.update(screen.progress, animated: false)
        if host.active {
            componentViews?.activate(screen.components ?? [])
            returnComposerToBottomIfNeeded()
            if appeared && screen.view != nil && (readFailed || viewNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshViewTree() }
            else if appeared && screen.list != nil && (!skipRefreshOnAppear || listNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refresh() }
            else if appeared && screen.table != nil && (tableNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshTable() }
            else if appeared && screen.richText != nil && renderedMutationRevision != host.mutationRevision { refreshRichText() }
            else if appeared && MobileRevealRefresh.refreshesComponents(screen, hasComponentViews: componentViews != nil, renderedRevision: renderedMutationRevision, currentRevision: host.mutationRevision) { refreshComponents() }
            else if appeared { refreshImages() }
            if !viewLoading { viewTreeHost?.holdsOverlays = false }
        }
        if screen.theme?.fullBleed == true {
            navigationController?.setNavigationBarHidden(true, animated: animated)
        }
        skipRefreshOnAppear = false
        appeared = true
        updateBack()
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        applyTheme(allowSharedChrome: true)
        liveVisible = true
        if host.active { videoPlayerView?.resume() }
        syncLiveActivity()
        yieldAutoScrollToScrollTarget()
        if !didInitialAutoScroll, screen.composer?.autoScroll == true {
            didInitialAutoScroll = true
            scrollContentToBottom(animated: false)
        }
        updateBack()
        startWatch()
        if screen.list == nil && screen.progress != nil && readFailed { refreshProgress() }
        else { startProgressWatch() }
        MobileNotificationRouter.shared.flush()
        host.navigationChanged?()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        if host.orientation.isOwned(by: keepAwakeOwner), let window = viewIfLoaded?.window {
            host.recheckOrientationFullScreen(in: window)
        }
        if host.brightness.isOwned(by: keepAwakeOwner), let window = viewIfLoaded?.window {
            host.recheckBrightnessFullScreen(in: window)
        }
        sizeListHeader()
        sizeListFooter()
        attachComposerScrollObserverIfNeeded()
        if let scroll = activeScrollView {
            syncComposerScrollViewportIfNeeded(scroll)
        }
        yieldAutoScrollToScrollTarget()
        if !didInitialAutoScroll, screen.composer?.autoScroll == true,
           let scroll = activeScrollView, scroll.bounds.height > 0 {
            // The content is laid out after this pass. Without it the first scroll waits for viewDidAppear.
            scroll.layoutIfNeeded()
            if !didInitialAutoScroll, scroll.contentSize.height > 0 {
                didInitialAutoScroll = true
                pinComposerScroll(scroll, animated: false)
            }
        }
        settleReadingPlace()
        observeViewport()
    }

    // MARK: - Opening at an item and loading earlier content

    private var appliedScrollKey = ""
    private var firedEarlierPage = ""
    private var earlierRetryAt: CFTimeInterval = 0
    private var earlierObservation: NSKeyValueObservation?
    private weak var earlierObserved: UIScrollView?

    private var scrollTargetKey: String {
        MobileDragBoard.scrollKey(id: screen.scrollTo?.id, position: screen.scrollTo?.position,
                                  highlight: screen.scrollTo?.highlight, token: screen.scrollTo?.token)
    }

    /// True when ScrollTo holds a value this screen has not scrolled to yet.
    private var hasNewScrollTarget: Bool {
        let key = scrollTargetKey
        return !key.isEmpty && key != appliedScrollKey
    }

    /// A screen that names an item to open at does not also open at its newest content.
    private func yieldAutoScrollToScrollTarget() {
        guard hasNewScrollTarget else { return }
        didInitialAutoScroll = true
        composerAutoScrollPending = false
        composerFollowsBottom = false
    }

    /// After a layout pass: honor a new ScrollTo and ask for an earlier page
    /// when the reader is near the top. The same ScrollTo on a refresh, and an
    /// ID that is not on the screen, move nothing.
    private func settleReadingPlace() {
        viewTreeHost?.keepsPlaceAtTop = screen.loadEarlier != nil
        guard let scroll = activeScrollView, scroll.bounds.height > 0, view.window != nil else { return }
        let key = scrollTargetKey
        if key != appliedScrollKey {
            appliedScrollKey = key
            if let target = screen.scrollTo, !key.isEmpty {
                composerFollowsBottom = false
                revealScrollTarget(target)
            }
        }
        watchEarlier(scroll)
        checkLoadEarlier()
    }

    private func revealScrollTarget(_ target: MobileScrollTo) {
        if let table, let location = screen.list?.location(ofRowID: target.id) {
            table.layoutIfNeeded()
            let indexPath = IndexPath(row: location.row, section: location.section)
            table.scrollToRow(at: indexPath, at: target.position == "center" ? .middle : .top, animated: false)
            if target.highlight == true {
                table.layoutIfNeeded()
                if let cell = table.cellForRow(at: indexPath) {
                    MobileViewTreeHost.flashHighlight(cell.contentView, tint: view.tintColor, reduceMotion: UIAccessibility.isReduceMotionEnabled)
                }
            }
            return
        }
        viewTreeHost?.reveal(nodeID: target.id, position: target.position, highlight: target.highlight == true, tint: view.tintColor)
    }

    private func watchEarlier(_ scroll: UIScrollView) {
        guard screen.loadEarlier != nil else {
            earlierObservation = nil
            earlierObserved = nil
            return
        }
        guard earlierObserved !== scroll else { return }
        earlierObserved = scroll
        earlierObservation = scroll.observe(\.contentOffset, options: [.new]) { [weak self] _, _ in
            self?.checkLoadEarlier()
        }
    }

    /// Runs LoadEarlier once for each page while the reader is near the top;
    /// a refused run may try again after a pause.
    private func checkLoadEarlier() {
        guard let hook = screen.loadEarlier, let page = hook.page, !page.isEmpty, !hook.action.isEmpty,
              liveVisible, view.window != nil, let scroll = activeScrollView, scroll.bounds.height > 0 else { return }
        let now = CACurrentMediaTime()
        if page == firedEarlierPage, earlierRetryAt == 0 || now < earlierRetryAt { return }
        guard scroll.contentOffset.y + scroll.adjustedContentInset.top <= CGFloat(MobileDragBoard.earlierThreshold),
              !busy, !navigationBlocked, !listLoading, presentedViewController == nil else { return }
        firedEarlierPage = page
        earlierRetryAt = 0
        var values = hook.values ?? [:]
        values["earlierPage"] = page
        perform(hook.action, extraValues: values) { [weak self] accepted in
            if !accepted { self?.earlierRetryAt = CACurrentMediaTime() + 2 }
        }
    }

    override func viewWillTransition(to size: CGSize, with coordinator: UIViewControllerTransitionCoordinator) {
        super.viewWillTransition(to: size, with: coordinator)
        coordinator.animate(alongsideTransition: nil) { [weak self] _ in
            guard let self else { return }
            self.observeViewport()
            if self.host.orientation.isOwned(by: self.keepAwakeOwner), let window = self.viewIfLoaded?.window {
                self.host.recheckOrientationFullScreen(in: window)
            }
            if self.host.brightness.isOwned(by: self.keepAwakeOwner), let window = self.viewIfLoaded?.window {
                self.host.recheckBrightnessFullScreen(in: window)
            }
        }
    }

    /// Schedules a viewport report when the window's rounded size changed.
    /// Layout passes at the same size do nothing.
    private func observeViewport() {
        guard liveVisible, let next = MobileViewport.current(in: view), host.observeViewport(next) else { return }
        pendingViewport?.cancel()
        let work = DispatchWorkItem { [weak self] in self?.sendViewport() }
        pendingViewport = work
        DispatchQueue.main.asyncAfter(deadline: .now() + MobileViewport.settleDelay, execute: work)
    }

    /// A view screen reads its patch for the new size in place; any other
    /// screen tells Go the size for its next render.
    private func sendViewport() {
        pendingViewport = nil
        guard liveVisible else { return }
        if screen.view != nil, instance != nil, host.supports("view-patch/v1"), refreshViewTree(viewportChange: true) { return }
        host.reportViewport()
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        composerDraft.flush()
        hideAnnouncementToast(animated: false)
        discardQueuedViewActions()
        if busy, let navigation = navigationController, navigation.topViewController !== self {
            navigation.navigationBar.isUserInteractionEnabled = true
        }
        liveVisible = false
        if let coordinator = transitionCoordinator, coordinator.isInteractive {
            coordinator.animate(alongsideTransition: nil) { [weak self] context in
                if !context.isCancelled {
                    self?.releaseScreenOverrides()
                }
            }
        } else {
            releaseScreenOverrides()
        }
        remaskSecureFields()
        if isBeingRemovedFromHierarchy {
            clearSecureFields()
        }
        cancelWatch()
        componentRefreshGeneration.cancel()
        composerAutoScrollPending = false
        composerBar?.stopDictationIfActive()
        attachmentList?.stop()
        mediaRefreshGeneration.cancel()
        pdfPreview?.suspend()
        // A swipe back can still be cancelled here; closeSession() disposes the player.
        if isBeingRemovedFromHierarchy || videoPlayerView?.isPresentingFullScreen != true {
            videoPlayerView?.suspend()
        }
        componentViews?.dispose()
        if viewTreeHost != nil, screen.composer?.autoScroll == true, let scroll = activeScrollView {
            composerReturnsToBottom = isScrollNearBottom(scroll)
            if !composerReturnsToBottom { composerFollowsBottom = false }
        }
        viewTreeHost?.dispose()
        if screen.theme?.fullBleed == true {
            navigationController?.setNavigationBarHidden(false, animated: animated)
        }
        if isBeingRemovedFromHierarchy {
            host.foreground.cancelPrint(for: self)
            host.foreground.cancelPasskeys(for: self)
            host.foreground.cancelAudioRoute(for: self)
            host.foreground.cancelNFC(for: self)
            host.foreground.cancelBluetoothLE(for: self)
            host.bluetoothLE.ownerLost(keepAwakeOwner)
        } else if let coordinator = transitionCoordinator, coordinator.isInteractive {
            coordinator.animate(alongsideTransition: nil) { [weak self] context in
                guard let self, !context.isCancelled else { return }
                self.host.foreground.cancelBluetoothLE(for: self)
                self.host.bluetoothLE.ownerLost(self.keepAwakeOwner)
            }
        } else {
            host.foreground.cancelBluetoothLE(for: self)
            host.bluetoothLE.ownerLost(keepAwakeOwner)
        }
        pendingSearch?.cancel()
        pendingCheckpoint?.cancel()
        revision += 1
        listLoading = false
        if viewLoading { viewNeedsRefresh = true }
        viewLoading = false
        pendingFocusRowID = nil
        loadMore?.isUserInteractionEnabled = !busy
        table?.refreshControl?.endRefreshing()
        collectionGrid?.endRefreshing()
    }

    private var isBeingRemovedFromHierarchy: Bool {
        let removedFromParent = navigationController.map { !$0.viewControllers.contains(self) } ?? isMovingFromParent
        return removedFromParent || navigationController?.isBeingDismissed == true || isBeingDismissed
    }

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        releaseScreenOverrides()
        if isBeingRemovedFromHierarchy {
            closeSession()
        }
    }

    private func syncLiveActivity() {
        #if canImport(ActivityKit) && os(iOS) && !targetEnvironment(macCatalyst)
        guard #available(iOS 16.2, *), liveVisible, viewIfLoaded?.window != nil,
              navigationController == nil || navigationController?.topViewController === self else { return }
        let model = screen.liveActivity
        Task { await MobileLiveActivityCoordinator.shared.sync(model) }
        #endif
    }

    private func applyBackButtonTitle() {
        let ownBack = screen.localization?.strings?["back"]
        if navigationItem.backButtonTitle != ownBack {
            navigationItem.backButtonTitle = ownBack
        }
        guard let stack = navigationController?.viewControllers,
              let idx = stack.firstIndex(of: self), idx > 0 else { return }
        let previous = stack[idx - 1]
        let desired = ownBack ?? (previous as? NativeScreenController)?.screen.localization?.strings?["back"]
        if previous.navigationItem.backButtonTitle != desired {
            previous.navigationItem.backButtonTitle = desired
        }
    }

    private func replaceScreen(_ model: MobileScreen) {
        screen = model
        if model.tabs?.isEmpty == false {
            tabMetadataGeneration = host.nextTabMetadataGeneration()
        }
    }

    private func adoptFreshTabs(from model: MobileScreen) {
        guard let tabs = model.tabs, !tabs.isEmpty else { return }
        screen.tabs = tabs
        tabMetadataGeneration = host.nextTabMetadataGeneration()
        syncTabBadges()
    }

    private var owningTabController: MobileTabController? {
        if let tabController = tabBarController as? MobileTabController {
            guard tabController.selectedViewController === navigationController,
                  navigationController?.topViewController === self else { return nil }
            return tabController
        }
        guard presentedViewController == nil,
              navigationController == nil || (navigationController?.topViewController === self && navigationController?.presentedViewController == nil) else { return nil }
        var presenter = (navigationController ?? self).presentingViewController
        while let current = presenter {
            if let tabController = current as? MobileTabController {
                return tabController
            }
            if let tabController = current.tabBarController as? MobileTabController {
                return tabController
            }
            presenter = current.presentingViewController
        }
        return nil
    }

    private func syncTabBadges() {
        guard let tabs = screen.tabs, !tabs.isEmpty, tabMetadataGeneration > 0,
              let tabController = owningTabController else { return }
        tabController.syncTabs(tabs, generation: tabMetadataGeneration)
    }

    private func applyChrome() {
        syncLiveActivity()
        syncTabBadges()
        if title != screen.title { title = screen.title }
        if navigationItem.prompt != screen.prompt { navigationItem.prompt = screen.prompt }
        applyBackButtonTitle()
        let semantic: UISemanticContentAttribute
        switch screen.localization?.resolvedDirection {
        case "rtl": semantic = .forceRightToLeft
        case "ltr": semantic = .forceLeftToRight
        default: semantic = .unspecified
        }
        if view.semanticContentAttribute != semantic { view.semanticContentAttribute = semantic }
        let titleMode: UINavigationItem.LargeTitleDisplayMode = screen.largeTitle == true ? .always : .never
        if navigationItem.largeTitleDisplayMode != titleMode { navigationItem.largeTitleDisplayMode = titleMode }
        let selectionState: Bool? = screen.list?.selection != nil ? selectionMode : nil
        let reorderState: Bool? = offersReorder ? reorderMode : nil
        let actions = screen.actions ?? []
        let localizationChanged = renderedChromeLocalization != screen.localization
        if renderedChromeActions == actions && renderedChromeSelectionMode == selectionState
            && renderedChromeReorderMode == reorderState && !localizationChanged {
            return
        }
        renderedChromeActions = actions
        renderedChromeSelectionMode = selectionState
        renderedChromeReorderMode = reorderState
        renderedChromeLocalization = screen.localization
        if localizationChanged {
            if !inputs.isEmpty { applyFormChromeToInputs() }
            detailsGroup?.applyLocalization(loc)
            sortableTable?.applyLocalization(loc)
            viewTreeHost?.applyTheme(screen.theme, localization: screen.localization)
            activeTriggerSheet?.applyTheme(screen.theme, localization: screen.localization)
        }
        let plan = MobileToolbarPlan(actions)
        func symbol(_ action: MobileAction) -> UIImage? {
            let symbols = [
                "add": "plus",
                "compose": "square.and.pencil", "info": "info.circle", "share": "square.and.arrow.up",
                "file": "doc.text", "photo": "photo", "audio": "waveform", "notes": "note.text",
                "settings": "gearshape", "refresh": "arrow.clockwise", "device": "iphone", "build": "shippingbox"
            ]
            return action.icon.flatMap { symbols[$0] }.flatMap { UIImage(systemName: $0) }
        }
        func item(_ action: MobileAction) -> UIBarButtonItem {
            let image = symbol(action)
            weak var button: UIBarButtonItem?
            let item = UIBarButtonItem(title: image == nil ? action.label : nil,
                image: image,
                primaryAction: UIAction { [weak self] _ in
                    self?.perform(action.id, popoverAnchor: .barButtonItem(button))
                })
            button = item
            item.style = action.primary == true ? .done : .plain
            item.accessibilityLabel = action.label
            item.accessibilityIdentifier = "native.action.\(action.id)"
            return item
        }
        var trailing: [UIBarButtonItem] = []
        if let primary = plan.primary { trailing.append(item(primary)) }
        if !plan.overflow.isEmpty {
            weak var moreItem: UIBarButtonItem?
            let actions = plan.overflow.map { action in
                UIAction(title: action.label, image: symbol(action), identifier: UIAction.Identifier("native.action.\(action.id)")) { [weak self] _ in
                    self?.perform(action.id, popoverAnchor: .barButtonItem(moreItem))
                }
            }
            let more = UIBarButtonItem(image: UIImage(systemName: "ellipsis"), menu: UIMenu(children: actions))
            moreItem = more
            more.accessibilityLabel = loc.text("more_actions", fallback: "More actions")
            more.accessibilityIdentifier = "native.action.more"
            trailing.append(more)
        }
        navigationItem.leftItemsSupplementBackButton = selectionState != nil || reorderState != nil
        var leading = plan.leading.map(item)
        let doneLabel = loc.text("done", fallback: "Done")
        if screen.list?.selection != nil {
            let select = UIBarButtonItem(title: selectionMode ? doneLabel : loc.text("select", fallback: "Select"), primaryAction: UIAction { [weak self] _ in
                guard let self, !self.navigationBlocked else { return }
                self.selectionMode.toggle()
                self.applyChrome()
                self.showList()
            })
            select.accessibilityIdentifier = "native.selection-mode"
            leading.append(select)
        }
        if reorderState != nil {
            let reorder = UIBarButtonItem(title: reorderMode ? doneLabel : loc.text("reorder", fallback: "Reorder"), primaryAction: UIAction { [weak self] _ in
                guard let self, !self.navigationBlocked, !self.listLoading else { return }
                self.setReorderMode(!self.reorderMode, animated: true)
            })
            reorder.accessibilityIdentifier = "native.reorder-mode"
            leading.append(reorder)
        }
        navigationItem.leftBarButtonItems = leading
        navigationItem.rightBarButtonItems = trailing
    }

    private func buildListContent(_ list: MobileList) {
        if let grid = list.grid { buildGrid(list, grid: grid) }
        else { buildList(list) }
    }

    private func buildList(_ list: MobileList) {
        let table = UITableView(frame: .zero, style: .insetGrouped)
        table.backgroundColor = .systemGroupedBackground
        table.translatesAutoresizingMaskIntoConstraints = false
        table.dataSource = self
        table.delegate = self
        table.rowHeight = UITableView.automaticDimension
        table.estimatedRowHeight = 84
        table.sectionHeaderHeight = UITableView.automaticDimension
        table.estimatedSectionHeaderHeight = 36
        table.keyboardDismissMode = .onDrag
        table.allowsSelectionDuringEditing = false
        table.register(UITableViewCell.self, forCellReuseIdentifier: "row")
        table.register(UITableViewHeaderFooterView.self, forHeaderFooterViewReuseIdentifier: "section-header")
        view.addSubview(table)
        let bottomAnchor = attachComposerBar(defaultBottom: view.bottomAnchor)
        NSLayoutConstraint.activate([table.topAnchor.constraint(equalTo: view.topAnchor), table.bottomAnchor.constraint(equalTo: bottomAnchor), table.leadingAnchor.constraint(equalTo: view.leadingAnchor), table.trailingAnchor.constraint(equalTo: view.trailingAnchor)])
        self.table = table
        let header = UIStackView()
        header.axis = .vertical
        header.spacing = 10
        header.isLayoutMarginsRelativeArrangement = true
        header.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 12, leading: 20, bottom: 12, trailing: 20)
        addProgress(to: header)
        let listHeader = UILabel()
        listHeader.font = .preferredFont(forTextStyle: .subheadline)
        listHeader.adjustsFontForContentSizeCategory = true
        listHeader.textColor = .secondaryLabel
        listHeader.numberOfLines = 0
        listHeader.accessibilityIdentifier = "native.list-header"
        listHeader.isHidden = true
        header.addArrangedSubview(listHeader)
        listHeaderLabel = listHeader
        addComponents(to: header)
        addVideo(to: header)
        if let filters = list.filters, !filters.isEmpty {
            let disclosure = MobileDisclosureGroup("Filters", identifier: "native.filters")
            disclosure.layoutChanged = { [weak self] in self?.sizeListHeader() }
            for field in filters { addField(field, to: disclosure.content, filter: true) }
            header.addArrangedSubview(disclosure)
            configureStatus()
            header.addArrangedSubview(status)
        } else {
            configureStatus()
        }
        filterHeader = header
        table.tableHeaderView = header
        if list.refreshable == true {
            table.refreshControl = UIRefreshControl()
            table.refreshControl?.addTarget(self, action: #selector(refresh), for: .valueChanged)
        }
        if let key = list.searchKey {
            let search = UISearchController(searchResultsController: nil)
            search.obscuresBackgroundDuringPresentation = false
            search.searchBar.placeholder = list.searchPlaceholder
            search.searchBar.text = listQuery[key]
            search.searchBar.accessibilityIdentifier = "native.search"
            search.searchResultsUpdater = self
            navigationItem.searchController = search
            navigationItem.hidesSearchBarWhenScrolling = false
            definesPresentationContext = true
            self.search = search
        }
        showList()
    }

    private func buildGrid(_ list: MobileList, grid: MobileGridLayout) {
        let gridView = MobileCollectionGridView(columns: grid.columns)
        gridView.translatesAutoresizingMaskIntoConstraints = false
        gridView.onSelectTile = { [weak self] identifier in
            guard let self, !self.navigationBlocked, !self.listLoading,
                  let current = self.screen.list,
                  let row = MobileGridState.tile(id: identifier, in: current.rows),
                  let destination = MobileGridState.activationDestination(for: row, busy: self.busy, loading: self.listLoading) else { return }
            self.openDestination(destination) { [weak self] in
                guard let self, let latest = self.screen.list,
                      let latestRow = MobileGridState.tile(id: identifier, in: latest.rows) else { return false }
                return latestRow.disabled != true && latestRow.destination == destination
            }
        }
        gridView.onToggleSelection = { [weak self] identifier in
            self?.toggleSelection(identifier)
        }
        gridView.onRefresh = { [weak self] in
            self?.refresh()
        }
        view.addSubview(gridView)
        let bottomAnchor = attachComposerBar(defaultBottom: view.bottomAnchor)
        NSLayoutConstraint.activate([
            gridView.topAnchor.constraint(equalTo: view.topAnchor),
            gridView.bottomAnchor.constraint(equalTo: bottomAnchor),
            gridView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            gridView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
        ])
        collectionGrid = gridView
        let header = UIStackView()
        header.axis = .vertical
        header.spacing = 10
        header.isLayoutMarginsRelativeArrangement = true
        header.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 12, leading: 20, bottom: 12, trailing: 20)
        addComponents(to: header)
        addVideo(to: header)
        if let filters = list.filters, !filters.isEmpty {
            let disclosure = MobileDisclosureGroup("Filters", identifier: "native.filters")
            disclosure.layoutChanged = { [weak self] in self?.sizeListHeader() }
            for field in filters { addField(field, to: disclosure.content, filter: true) }
            header.addArrangedSubview(disclosure)
            configureStatus()
            header.addArrangedSubview(status)
        } else {
            configureStatus()
        }
        filterHeader = header
        gridView.setRefreshable(list.refreshable == true)
        if let key = list.searchKey {
            let search = UISearchController(searchResultsController: nil)
            search.obscuresBackgroundDuringPresentation = false
            search.searchBar.placeholder = list.searchPlaceholder
            search.searchBar.text = listQuery[key]
            search.searchBar.accessibilityIdentifier = "native.search"
            search.searchResultsUpdater = self
            navigationItem.searchController = search
            navigationItem.hidesSearchBarWhenScrolling = false
            definesPresentationContext = true
            self.search = search
        }
        showList()
    }

    private func buildTable(_ tableModel: MobileTable) {
        configureStatus()
        let footer = UIStackView(arrangedSubviews: [status])
        footer.axis = .vertical
        footer.isLayoutMarginsRelativeArrangement = true
        footer.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 8, leading: 20, bottom: 16, trailing: 20)
        let tableView = MobileSortableTableView(table: tableModel, state: tableState, footerView: footer)
        tableView.applyLocalization(loc)
        tableView.translatesAutoresizingMaskIntoConstraints = false
        tableView.onSort = { [weak self] columnID in
            guard let self, !self.navigationBlocked, !self.listLoading, let current = self.screen.table else { return }
            guard self.tableState.toggleSort(columnID: columnID, in: current, busy: self.busy) else { return }
            self.bufferRevision += 1
            self.sortableTable?.update(table: current, state: self.tableState, busy: self.busy)
            if let column = current.columns.first(where: { $0.id == columnID }) {
                let display = self.tableState.headerDisplay(for: column)
                UIAccessibility.post(notification: .announcement, argument: display.accessibilityLabel)
            }
        }
        tableView.onToggleSelection = { [weak self] rowID in
            guard let self, !self.navigationBlocked, !self.listLoading, let current = self.screen.table else { return }
            guard self.tableState.toggleRowSelection(id: rowID, in: current, busy: self.busy) else { return }
            self.bufferRevision += 1
            self.sortableTable?.update(table: current, state: self.tableState, busy: self.busy)
        }
        tableView.onActivateRow = { [weak self] rowID in
            guard let self, !self.navigationBlocked, !self.listLoading, let current = self.screen.table,
                  let destination = self.tableState.activationDestination(forRowID: rowID, in: current, busy: self.busy) else { return }
            if current.selection != nil, self.tableState.selectRow(id: rowID, in: current, busy: self.busy) {
                self.bufferRevision += 1
                self.sortableTable?.update(table: current, state: self.tableState, busy: self.busy)
            }
            self.openDestination(destination) { [weak self] in
                guard let self, let latest = self.screen.table else { return false }
                return self.tableState.activationDestination(forRowID: rowID, in: latest, busy: false) == destination
            }
        }
        let container = UIStackView(arrangedSubviews: [makePaddedVideoContainer(), tableView])
        container.axis = .vertical
        container.spacing = 0
        container.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(container)
        let bottomAnchor = attachComposerBar(defaultBottom: view.bottomAnchor)
        NSLayoutConstraint.activate([
            container.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            container.bottomAnchor.constraint(equalTo: bottomAnchor),
            container.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            container.trailingAnchor.constraint(equalTo: view.trailingAnchor),
        ])
        sortableTable = tableView
    }

    @discardableResult
    func openReadOnlyRefresh<T>(keeping content: KeyPath<MobileScreen, T?>, values: [String: String] = [:],
                                completion: @escaping (Result<MobileReply, Error>) -> Void) -> Bool {
        guard let source = instance else { return false }
        let current = revision
        host.open(screen.route, values: values, composerSource: screen.composer?.persistDraft == true ? source : nil) { [weak self, host] result in
            guard let self, current == self.revision, self.instance == source else {
                host.closeStale(result, keeping: source)
                return
            }
            if case .success(let reply) = result {
                if reply.error != nil || reply.screen?[keyPath: content] == nil {
                    host.closeStale(result, keeping: source)
                } else if !self.acceptsComposer(reply.screen?.composer) {
                    host.closeStale(result, keeping: source)
                    self.listLoading = false
                    self.viewLoading = false
                    self.loadMore?.isUserInteractionEnabled = !self.busy
                    return
                }
            }
            completion(result)
        }
        return true
    }

    private func refreshTable() {
        guard host.active, UIApplication.shared.applicationState == .active else { tableNeedsRefresh = true; return }
        guard !busy, !host.foreground.isActive, screen.table != nil else { return }
        revision += 1
        let current = revision
        listLoading = true
        tableNeedsRefresh = true
        let anchor = sortableTable?.scrollAnchor()
        if openReadOnlyRefresh(keeping: \.table, completion: { [weak self] result in
            guard let self else { return }
            self.listLoading = false
            if case .success(let reply) = result, let error = reply.error {
                self.status.text = error.message
                self.sortableTable?.sizeFooter()
                return
            }
            guard case .success(let reply) = result, reply.error == nil, let model = reply.screen, let freshTable = model.table else {
                self.status.text = "The table could not be refreshed. Retry this read; no action was repeated."
                self.sortableTable?.sizeFooter()
                return
            }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.send("close") { _ in }
            self.instance = reply.instance
            self.replaceScreen(model)
            self.tableNeedsRefresh = false
            self.renderedMutationRevision = self.host.mutationRevision
            self.tableState.reconcile(with: freshTable)
            self.applyChrome()
            self.syncComposer(model.composer)
            self.updateScreenVideo(model.video)
            self.sortableTable?.update(table: freshTable, state: self.tableState, busy: self.busy)
            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
            else if let anchor { self.sortableTable?.restoreScroll(anchor) }
        }) { return }
        host.render(screen.route, values: [:]) { [weak self] result in
            guard let self, current == self.revision else { return }
            self.listLoading = false
            switch result {
            case .success(let response):
                guard let model = response.screen, let freshTable = model.table else {
                    self.status.text = "The table could not be loaded."
                    self.sortableTable?.sizeFooter()
                    return
                }
                guard self.acceptsComposer(model.composer) else { return }
                let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                self.replaceScreen(model)
                self.tableNeedsRefresh = false
                self.renderedMutationRevision = self.host.mutationRevision
                self.tableState.reconcile(with: freshTable)
                self.applyChrome()
                self.syncComposer(model.composer)
                self.updateScreenVideo(model.video)
                self.sortableTable?.update(table: freshTable, state: self.tableState, busy: self.busy)
                if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
                else if let anchor { self.sortableTable?.restoreScroll(anchor) }
            case .failure(let error):
                self.status.text = error.localizedDescription
                self.sortableTable?.sizeFooter()
            }
        }
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyFormChromeToInputs()
        composerBar?.applyTheme(screen.theme)
        composerTriggerTray?.applyTheme(screen.theme)
        activeTriggerSheet?.applyTheme(screen.theme, localization: screen.localization)
        MobileStatusBarEnvironment.refreshStatusBarAppearance(from: self, in: viewIfLoaded?.window)
    }

    private var isModalPresentation: Bool {
        presentingViewController != nil || navigationController?.presentingViewController != nil
    }

    private var isActiveSharedChromeOwner: Bool {
        guard presentedViewController == nil else { return false }
        if let nav = navigationController, nav.topViewController !== self {
            return false
        }
        if let tab = tabBarController, let selected = tab.selectedViewController,
           selected !== self, selected !== navigationController {
            return false
        }
        return true
    }

    func applyTheme(allowSharedChrome: Bool = true) {
        let theme = screen.theme
        let chrome = currentFormChrome
        overrideUserInterfaceStyle = chrome.interfaceStyle

        let accent = chrome.accentColor ?? MobileAppearance.accent
        view.tintColor = accent

        if allowSharedChrome && isActiveSharedChromeOwner {
            let modal = isModalPresentation
            if let nav = navigationController {
                MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: nav)
                nav.navigationBar.tintColor = accent
            }
            if !modal {
                if let tab = tabBarController {
                    MobileFormChrome.applyContainerInterfaceStyle(chrome.interfaceStyle, to: tab)
                    tab.tabBar.tintColor = accent
                }
                if let window = view.window {
                    MobileFormChrome.applyWindowInterfaceStyle(chrome.interfaceStyle, to: window)
                    window.tintColor = accent
                }
            }
            MobileStatusBarEnvironment.refreshStatusBarAppearance(from: self, in: viewIfLoaded?.window)
        }

        if let hex = theme?.background?.solidHex, !hex.isEmpty {
            view.backgroundColor = MobileViewTreeHost.color(hex: hex)
        } else {
            view.backgroundColor = (screen.list == nil && screen.table == nil) ? .systemBackground : .systemGroupedBackground
        }
        viewTreeHost?.applyTheme(theme, localization: screen.localization)
        applyFormChromeToInputs()
        detailsGroup?.applyLocalization(loc)
        sortableTable?.applyLocalization(loc)
        composerBar?.applyTheme(theme)
        composerTriggerTray?.applyTheme(theme)
        activeTriggerSheet?.applyTheme(theme, localization: screen.localization)
    }

    private func applyFormChromeToInputs() {
        let chrome = currentFormChrome
        for card in groupedCards {
            card.applyChrome(chrome)
        }
        let isDocumentForm = screen.form?.style == "document"
        for field in fields {
            guard let input = inputs[field.key] else { continue }
            let documentField = isDocumentForm && field.style != "detail"
            if let typed = input as? MobileTypedControl {
                typed.applyChrome(chrome)
            } else if let number = input as? MobileNumberTextField {
                number.applyChrome(chrome, documentField: documentField)
            } else if let secure = input as? MobileSecureTextControl {
                secure.applyChrome(chrome)
            } else if let slider = input as? MobileSliderControl {
                slider.applyChrome(chrome)
            } else if let multiline = input as? MobileMultilineTextView {
                multiline.applyChrome(chrome, documentField: documentField)
            } else if let textField = input as? UITextField {
                MobileFormChrome.applyToTextField(
                    textField,
                    placeholder: field.placeholder,
                    chrome: chrome,
                    documentField: documentField,
                    traits: traitCollection
                )
            }
        }
    }

    private func buildViewTree(_ rootNode: MobileViewNode) {
        let hostView = MobileViewTreeHost()
        hostView.translatesAutoresizingMaskIntoConstraints = false
        hostView.onAction = { [weak self] action, values in
            self?.performViewAction(action, extraValues: values)
        }
        hostView.onDestination = { [weak self] destination in
            self?.openDestination(destination)
        }
        hostView.onComponentEvent = { [weak self, weak hostView] event in
            guard let self, let hostView, self.liveVisible, self.view.window != nil,
                  hostView.containsComponentEvent(event) else { return }
            if let action = event.action {
                self.performViewAction(action)
                return
            }
            guard let destination = event.destination else { return }
            self.openDestination(destination) { [weak self, weak hostView] in
                self?.liveVisible == true && hostView?.containsComponentEvent(event) == true
            }
        }
        let container = UIStackView(arrangedSubviews: [makePaddedVideoContainer(), hostView])
        container.axis = .vertical
        container.spacing = 0
        container.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(container)
        // The guide's top is the safe area's bottom while the keyboard is away.
        let defaultBottom = screen.theme?.fullBleed == true ? view.bottomAnchor : view.keyboardLayoutGuide.topAnchor
        let bottomAnchor = attachComposerBar(defaultBottom: defaultBottom)
        if screen.theme?.fullBleed == true {
            NSLayoutConstraint.activate([
                container.topAnchor.constraint(equalTo: view.topAnchor),
                container.leadingAnchor.constraint(equalTo: view.leadingAnchor),
                container.trailingAnchor.constraint(equalTo: view.trailingAnchor),
                container.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
        } else {
            NSLayoutConstraint.activate([
                container.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
                container.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor),
                container.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor),
                container.bottomAnchor.constraint(equalTo: bottomAnchor),
            ])
        }
        hostView.applyTheme(screen.theme, localization: screen.localization)
        hostView.reconcile(rootNode, components: screen.components ?? [])
        viewTreeHost = hostView
        syncContentScrollView()
        attachComposerScrollObserverIfNeeded()
    }

    private func syncContentScrollView() {
        guard screen.theme?.fullBleed != true else {
            setContentScrollView(nil, for: .top)
            return
        }
        setContentScrollView(viewTreeHost?.primaryVerticalScrollView, for: .top)
    }

    private func showAnnouncementToast(_ raw: String) {
        let message = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !message.isEmpty, isViewLoaded else { return }
        let toast: UIView
        let label: UILabel
        if let existing = announcementToast, let existingLabel = announcementToastLabel {
            toast = existing
            label = existingLabel
        } else {
            let box = UIView()
            box.translatesAutoresizingMaskIntoConstraints = false
            box.isUserInteractionEnabled = false
            box.isAccessibilityElement = false
            box.accessibilityElementsHidden = true
            box.accessibilityIdentifier = "native.announcement-toast"
            box.layer.cornerRadius = 18
            box.layer.cornerCurve = .continuous
            box.layer.borderWidth = 1
            box.layer.shadowColor = UIColor.black.cgColor
            box.layer.shadowOpacity = 0.24
            box.layer.shadowRadius = 12
            box.layer.shadowOffset = CGSize(width: 0, height: 4)
            box.alpha = 0

            let lbl = UILabel()
            lbl.translatesAutoresizingMaskIntoConstraints = false
            lbl.font = .preferredFont(forTextStyle: .subheadline)
            lbl.adjustsFontForContentSizeCategory = true
            lbl.numberOfLines = 0
            lbl.textAlignment = .center
            box.addSubview(lbl)
            NSLayoutConstraint.activate([
                lbl.topAnchor.constraint(equalTo: box.topAnchor, constant: 10),
                lbl.bottomAnchor.constraint(equalTo: box.bottomAnchor, constant: -10),
                lbl.leadingAnchor.constraint(equalTo: box.leadingAnchor, constant: 16),
                lbl.trailingAnchor.constraint(equalTo: box.trailingAnchor, constant: -16),
            ])
            view.addSubview(box)
            NSLayoutConstraint.activate([
                box.centerXAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerXAnchor),
                box.leadingAnchor.constraint(greaterThanOrEqualTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 20),
                box.trailingAnchor.constraint(lessThanOrEqualTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -20),
                box.topAnchor.constraint(greaterThanOrEqualTo: view.safeAreaLayoutGuide.topAnchor, constant: 12),
            ])
            announcementToast = box
            announcementToastLabel = lbl
            toast = box
            label = lbl
        }
        let forcedDark = screen.theme?.appearance == "dark"
        toast.backgroundColor = UIColor { traits in
            (forcedDark || traits.userInterfaceStyle == .dark)
                ? UIColor(red: 0.14, green: 0.15, blue: 0.22, alpha: 0.96)
                : UIColor(red: 0.10, green: 0.11, blue: 0.16, alpha: 0.94)
        }
        toast.layer.borderColor = UIColor.white.withAlphaComponent(0.14).cgColor
        label.textColor = .white
        label.text = message

        let anchor: NSLayoutYAxisAnchor
        if let tray = composerTriggerTray, !tray.isHidden, tray.superview != nil {
            anchor = tray.topAnchor
        } else if let bar = composerBar, !bar.isHidden, bar.superview != nil {
            anchor = bar.topAnchor
        } else {
            anchor = view.keyboardLayoutGuide.topAnchor
        }
        announcementToastBottom?.isActive = false
        let bottom = toast.bottomAnchor.constraint(equalTo: anchor, constant: -14)
        bottom.isActive = true
        announcementToastBottom = bottom

        view.bringSubviewToFront(toast)
        announcementToastHideWork?.cancel()
        if UIAccessibility.isReduceMotionEnabled {
            toast.transform = .identity
            toast.alpha = 1
        } else {
            if toast.alpha < 0.05 { toast.transform = CGAffineTransform(translationX: 0, y: 10) }
            UIView.animate(withDuration: 0.20, delay: 0, options: [.curveEaseOut, .beginFromCurrentState]) {
                toast.transform = .identity
                toast.alpha = 1
            }
        }
        let work = DispatchWorkItem { [weak self] in
            self?.hideAnnouncementToast(animated: true)
        }
        announcementToastHideWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 2.2, execute: work)
    }

    private func hideAnnouncementToast(animated: Bool) {
        announcementToastHideWork?.cancel()
        announcementToastHideWork = nil
        guard let toast = announcementToast else { return }
        if !animated || UIAccessibility.isReduceMotionEnabled {
            toast.alpha = 0
            toast.transform = .identity
            return
        }
        UIView.animate(withDuration: 0.18, delay: 0, options: [.curveEaseIn, .beginFromCurrentState]) {
            toast.alpha = 0
            toast.transform = CGAffineTransform(translationX: 0, y: 6)
        }
    }

    @discardableResult
    private func refreshViewTree(viewportChange: Bool = false, reopen: Bool = false) -> Bool {
        guard host.active, UIApplication.shared.applicationState == .active, !privacyRevoked, !busy,
              !hasUncertainEditor, !host.foreground.isActive, screen.view != nil else { return false }
        var kind = "refresh-view"
        var extra: [String: Any] = [:]
        if viewportChange {
            guard instance != nil, host.supports("view-patch/v1"), let viewport = host.takeViewportReport() else { return false }
            kind = "viewport"
            extra["viewport"] = viewport.wire
        }
        cancelWatch()
        readFailed = false
        viewNeedsRefresh = false
        revision += 1
        let current = revision
        let query = values
        viewLoading = true
        // A read that follows a refused watch keeps the recovery limit, so a
        // screen refused again stops instead of reading in a loop.
        if !reopen { liveReadRecovery.reset() }
        // Go keeps refusing to watch an instance once it retires it, and a patch
        // reads that same instance. Only a new one can be watched again.
        if !reopen, instance != nil, host.supports("view-patch/v1") {
            let sourceInstance = instance
            let baseRevision = viewRevision
            extra["viewRevision"] = baseRevision
            send(kind, extra: extra) { [weak self] result in
                guard let self, current == self.revision, self.instance == sourceInstance,
                      self.viewRevision == baseRevision else { return }
                switch result {
                case .success(let reply) where reply.error == nil:
                    if reply.changed == false, reply.viewRevision == baseRevision {
                        self.viewLoading = false
                        // Go kept its order: a node shown early in a dropped place goes back.
                        self.viewTreeHost?.actionRejected()
                        if let dv = reply.dataVersion { self.liveVersion = dv }
                        self.renderedMutationRevision = self.host.mutationRevision
                        self.startWatch()
                        return
                    }
                    if let patch = reply.viewPatch, patch.baseRevision == baseRevision,
                       let nextRevision = reply.viewRevision, nextRevision > baseRevision,
                       let viewHost = self.viewTreeHost {
                        let nextComps = (reply.componentsUpdated == true) ? (reply.components ?? []) : nil
                        let wasPending = self.composerAutoScrollPending
                        let hadInitial = self.didInitialAutoScroll
                        let shouldAutoScroll = self.shouldAutoScrollOnRefresh(self.screen.composer)
                        if viewHost.applyPatch(patch, components: nextComps) {
                            self.viewRevision = nextRevision
                            self.viewLoading = false
                            if let dv = reply.dataVersion { self.liveVersion = dv }
                            self.renderedMutationRevision = self.host.mutationRevision
                            self.syncContentScrollView()
                            self.attachComposerScrollObserverIfNeeded()
                            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
                            self.startWatch()
                            return
                        }
                        self.composerAutoScrollPending = wasPending
                        self.didInitialAutoScroll = hadInitial
                    }
                    if let model = reply.screen, let rootNode = model.view {
                        guard self.acceptsComposer(model.composer) else { self.viewLoading = false; return }
                        let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                        self.viewRevision = reply.viewRevision ?? 0
                        self.viewLoading = false
                        self.liveVersion = reply.dataVersion ?? model.live?.version
                        self.replaceScreen(model)
                        self.renderedMutationRevision = self.host.mutationRevision
                        self.applyTheme(allowSharedChrome: self.liveVisible && self.view.window != nil)
                        self.applyChrome()
                        self.syncComposer(model.composer)
                        self.updateScreenVideo(model.video)
                        self.viewTreeHost?.reconcile(rootNode, components: model.components ?? [])
                        self.syncContentScrollView()
                        self.attachComposerScrollObserverIfNeeded()
                        if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
                        self.startWatch()
                        return
                    }
                case .success(let reply) where reply.error?.code == "pending":
                    self.viewLoading = false
                    self.startWatch()
                    return
                case .success(let reply) where reply.error?.code == "conflict" && self.composerBar != nil:
                    self.viewLoading = false
                    self.refuseComposerRefresh(reply.error?.message)
                    return
                default:
                    break
                }
                self.refreshViewTreeFull(current: current, query: query)
            }
            return true
        }
        refreshViewTreeFull(current: current, query: query)
        return true
    }

    private func refreshViewTreeFull(current: Int, query: [String: String]) {
        if openReadOnlyRefresh(keeping: \.view, values: query, completion: { [weak self] result in
            guard let self else { return }
            self.viewLoading = false
            if case .success(let reply) = result, let error = reply.error {
                self.liveContentReadFailed(error.message)
                return
            }
            guard case .success(let reply) = result, let replacement = reply.instance,
                  let model = reply.screen, let rootNode = model.view else {
                self.liveContentReadFailed("The view could not be refreshed.")
                return
            }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.cancelWatch()
            self.send("close") { _ in }
            self.instance = replacement
            self.viewRevision = reply.viewRevision ?? 0
            self.liveVersion = reply.dataVersion ?? model.live?.version
            self.replaceScreen(model)
            self.renderedMutationRevision = self.host.mutationRevision
            self.applyTheme(allowSharedChrome: self.liveVisible && self.view.window != nil)
            self.applyChrome()
            self.syncComposer(model.composer)
            self.updateScreenVideo(model.video)
            self.viewTreeHost?.reconcile(rootNode, components: model.components ?? [])
            self.syncContentScrollView()
            self.attachComposerScrollObserverIfNeeded()
            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
            self.startWatch()
        }) { return }
        host.render(screen.route, values: query) { [weak self] result in
            guard let self, current == self.revision else { return }
            self.viewLoading = false
            if case .success(let response) = result, let model = response.screen, let rootNode = model.view {
                guard self.acceptsComposer(model.composer) else { return }
                let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                self.viewRevision = 0
                self.replaceScreen(model)
                self.renderedMutationRevision = self.host.mutationRevision
                self.applyTheme(allowSharedChrome: self.liveVisible && self.view.window != nil)
                self.applyChrome()
                self.syncComposer(model.composer)
                self.updateScreenVideo(model.video)
                self.viewTreeHost?.reconcile(rootNode, components: model.components ?? [])
                self.syncContentScrollView()
                self.attachComposerScrollObserverIfNeeded()
                if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
            }
        }
    }

    private func buildRichText(_ spans: [MobileTextSpan]) {
        let stack = contentStack()
        addImages(to: stack)
        let richView = MobileRichTextView(spans: spans)
        richTextView = richView
        configureStatus()
        stack.addArrangedSubview(richView)
        stack.addArrangedSubview(status)
    }

    private func refreshRichText() {
        guard host.active, UIApplication.shared.applicationState == .active, !busy, !host.foreground.isActive, screen.richText != nil else { return }
        revision += 1
        let current = revision
        if openReadOnlyRefresh(keeping: \.richText, completion: { [weak self] result in
            guard let self else { return }
            guard case .success(let reply) = result, reply.error == nil, let model = reply.screen, let spans = model.richText else {
                return
            }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.send("close") { _ in }
            self.instance = reply.instance
            self.replaceScreen(model)
            self.renderedMutationRevision = self.host.mutationRevision
            self.applyChrome()
            self.syncComposer(model.composer)
            self.richTextView?.update(spans: spans)
            self.updateScreenVideo(model.video)
            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
        }) { return }
        host.render(screen.route, values: [:]) { [weak self] result in
            guard let self, current == self.revision else { return }
            if case .success(let response) = result, let model = response.screen, let spans = model.richText {
                guard self.acceptsComposer(model.composer) else { return }
                let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                self.replaceScreen(model)
                self.renderedMutationRevision = self.host.mutationRevision
                self.applyChrome()
                self.syncComposer(model.composer)
                self.richTextView?.update(spans: spans)
                self.updateScreenVideo(model.video)
                if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
            }
        }
    }

    private func showList() {
        componentViews?.reconcile(screen.components ?? [])
        updateScreenVideo(screen.video)
        if let list = screen.list, list.isSectioned, !list.isEmpty, let text = list.header, !text.isEmpty {
            listHeaderLabel?.text = text
            listHeaderLabel?.isHidden = false
        } else {
            listHeaderLabel?.text = nil
            listHeaderLabel?.isHidden = true
        }
        if reorderMode && !offersReorder {
            reorderMode = false
            table?.setEditing(false, animated: false)
        }
        showListFooter(loadingRevision: listLoading && loadingFooterRevision == revision ? revision : nil)
        needsReorderControlRefresh = false
        guard let table else { return }
        table.reloadData()
        sizeListHeader()
    }

    private func restoreReorderControlsIfNeeded() {
        guard needsReorderControlRefresh, reorderMode, canReorderList else { return }
        needsReorderControlRefresh = false
        table?.reloadData()
    }

    private func showListFooter(loadingRevision: Int? = nil) {
        loadingFooterRevision = loadingRevision
        let showsLoading = loadingRevision != nil
        let footer = UIStackView()
        footer.axis = .vertical
        footer.spacing = 8
        footer.isLayoutMarginsRelativeArrangement = true
        footer.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 8, leading: 20, bottom: 16, trailing: 20)
        let activity = UIStackView()
        activity.axis = readFailed || traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
        activity.alignment = .center
        activity.spacing = 12
        if let message = showsLoading ? loc.text("loading", fallback: "Loading…") : readMessage {
            let label = UILabel()
            label.text = message
            label.numberOfLines = 0
            label.font = .preferredFont(forTextStyle: .footnote)
            label.adjustsFontForContentSizeCategory = true
            label.textColor = readFailed ? .systemRed : .secondaryLabel
            label.accessibilityIdentifier = "native.list.status"
            activity.addArrangedSubview(label)
        }
        if showsLoading || (screen.live != nil && !watchPaused && !readFailed) {
            let cancel = UIButton(type: .system)
            cancel.setTitle(showsLoading ? loc.text("cancel_loading", fallback: "Cancel loading") : loc.text("pause", fallback: "Pause"), for: .normal)
            cancel.accessibilityLabel = showsLoading ? loc.text("cancel_loading", fallback: "Cancel loading") : loc.text("pause_live_updates", fallback: "Pause live updates")
            cancel.titleLabel?.font = .preferredFont(forTextStyle: .footnote)
            cancel.titleLabel?.adjustsFontForContentSizeCategory = true
            cancel.setContentHuggingPriority(.required, for: .horizontal)
            cancel.accessibilityIdentifier = "native.list.cancel"
            cancel.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
            cancel.addAction(UIAction { [weak self] _ in
                guard let self else { return }
                if let loadingRevision {
                    guard self.listLoading, self.revision == loadingRevision else { return }
                } else {
                    guard !self.listLoading, self.screen.live != nil, !self.watchPaused, !self.readFailed else { return }
                }
                self.cancelListRead()
            }, for: .touchUpInside)
            activity.addArrangedSubview(cancel)
        } else if readFailed || watchPaused {
            let retry = UIButton(type: .system)
            retry.setTitle(loc.text("retry", fallback: "Retry"), for: .normal)
            retry.accessibilityIdentifier = "native.list.retry"
            retry.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
            retry.addAction(UIAction { [weak self] _ in self?.refresh() }, for: .touchUpInside)
            activity.addArrangedSubview(retry)
        }
        if !activity.arrangedSubviews.isEmpty { footer.addArrangedSubview(activity) }
        if let paging = screen.list?.paging, let next = paging.next, !next.isEmpty {
            let button = loadMore ?? UIButton(type: .system)
            button.setTitle(paging.label?.isEmpty == false ? paging.label : loc.text("load_more", fallback: "Load more"), for: .normal)
            button.titleLabel?.font = .preferredFont(forTextStyle: .body)
            button.titleLabel?.adjustsFontForContentSizeCategory = true
            button.titleLabel?.numberOfLines = 0
            button.accessibilityIdentifier = "native.load-more"
            if loadMore == nil {
                button.addTarget(self, action: #selector(nextPage), for: .touchUpInside)
                button.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
            }
            button.isUserInteractionEnabled = !busy && !listLoading
            loadMore = button
            footer.addArrangedSubview(button)
        }
        if let gridView = collectionGrid, let list = screen.list {
            gridView.update(
                list: list,
                selected: selection.selected,
                selectionMode: selectionMode,
                headerView: filterHeader,
                footerView: footer.arrangedSubviews.isEmpty ? nil : footer,
                busy: busy
            )
            return
        }
        table?.backgroundView = nil
        table?.tableFooterView = footer.arrangedSubviews.isEmpty ? nil : footer
        sizeListFooter()
    }

    private func sizeListFooter() {
        guard let table, let footer = table.tableFooterView, table.bounds.width > 0 else { return }
        let size = footer.systemLayoutSizeFitting(CGSize(width: table.bounds.width, height: 0), withHorizontalFittingPriority: .required, verticalFittingPriority: .fittingSizeLevel)
        if footer.frame.width != table.bounds.width || abs(footer.frame.height - size.height) > 0.5 {
            footer.frame = CGRect(x: 0, y: 0, width: table.bounds.width, height: size.height)
            table.tableFooterView = footer
        }
    }

    private func sizeListHeader() {
        if let collectionGrid {
            collectionGrid.invalidateSupplementaryLayout()
            return
        }
        guard let table, let header = filterHeader, table.bounds.width > 0 else { return }
        guard header.arrangedSubviews.contains(where: { !$0.isHidden }) else {
            if table.tableHeaderView === header { table.tableHeaderView = nil }
            return
        }
        let size = header.systemLayoutSizeFitting(CGSize(width: table.bounds.width, height: 0), withHorizontalFittingPriority: .required, verticalFittingPriority: .fittingSizeLevel)
        if table.tableHeaderView !== header || header.frame.width != table.bounds.width || abs(header.frame.height - size.height) > 0.5 {
            header.frame = CGRect(x: 0, y: 0, width: table.bounds.width, height: size.height)
            table.tableHeaderView = header
        }
    }

    @objc private func nextPage() {
        guard !navigationBlocked, !listLoading, let paging = screen.list?.paging, let next = paging.next, !next.isEmpty else { return }
        listQuery[paging.key] = next
        refresh()
    }

    private func queryChanged() {
        guard !busy, !host.foreground.isActive else { return }
        if let paging = screen.list?.paging { listQuery[paging.key] = "" }
        resetListSelection()
        listNeedsRefresh = true
        bufferRevision += 1
        updateSearchResults(for: search ?? UISearchController(searchResultsController: nil))
    }

    private func resetListSelection() {
        guard !selection.selected.isEmpty else { return }
        selection.reset()
        showList()
    }

    @objc private func refresh() {
        liveReadRecovery.reset()
        reloadLiveContent()
    }

    private func reloadLiveContent(reopen: Bool = false) {
        if screen.list != nil { reloadList() }
        else { refreshViewTree(reopen: reopen) }
    }

    private func reloadList() {
        guard host.active, UIApplication.shared.applicationState == .active else { listNeedsRefresh = true; return }
        guard !busy, !host.foreground.isActive else { table?.refreshControl?.endRefreshing(); collectionGrid?.endRefreshing(); return }
        cancelWatch()
        watchPaused = false
        readFailed = false
        pendingSearch?.cancel()
        pendingSearch = nil
        revision += 1
        let current = revision
        listLoading = true
        listNeedsRefresh = true
        loadMore?.isUserInteractionEnabled = false
        let anchor = listScrollAnchor()
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(150)) { [weak self] in
            guard let self, self.revision == current, self.listLoading else { return }
            self.showListFooter(loadingRevision: current)
            self.restoreListScroll(anchor)
        }
        let queryValues = screen.list?.queryValues(values) ?? [:]
        if openReadOnlyRefresh(keeping: \.list, values: queryValues, completion: { [weak self] result in
            guard let self else { return }
            self.listLoading = false
            self.loadMore?.isUserInteractionEnabled = !self.busy
            self.table?.refreshControl?.endRefreshing()
            self.collectionGrid?.endRefreshing()
            if case .success(let reply) = result, let error = reply.error { self.listReadFailed(error.message); return }
            guard case .success(let reply) = result, let model = reply.screen, let list = model.list else {
                self.listReadFailed("The list could not be refreshed. Retry this read; no action was repeated."); return
            }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.send("close") { _ in }
            self.instance = reply.instance
            self.liveVersion = reply.dataVersion ?? model.live?.version
            self.applyRefreshedList(model, list: list, values: queryValues, message: model.live == nil ? nil : "Live updates")
            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
            else { self.restoreListScroll(anchor) }
            self.startWatch()
        }) { return }
        host.render(screen.route, values: queryValues) { [weak self] result in
            guard let self, current == self.revision else { return }
            self.listLoading = false
            self.loadMore?.isUserInteractionEnabled = !self.busy
            self.table?.refreshControl?.endRefreshing()
            self.collectionGrid?.endRefreshing()
            switch result {
            case .success(let response):
                guard let model = response.screen, let list = model.list else { self.listReadFailed("The list could not be loaded."); return }
                guard self.acceptsComposer(model.composer) else { return }
                let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                self.liveVersion = model.live?.version
                self.applyRefreshedList(model, list: list, values: queryValues)
                if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
                else { self.restoreListScroll(anchor) }
                self.restorePendingFocusRow()
            case .failure(let error): self.listReadFailed(error.localizedDescription)
            }
        }
    }

    func applyRefreshedList(_ model: MobileScreen, list: MobileList, values: [String: String], message: String? = nil) {
        guard acceptsComposer(model.composer) else { return }
        let layoutChanged = (collectionGrid != nil) != (list.grid != nil)
        let selectionBindingChanged = screen.list?.selection?.key != list.selection?.key
        let filtersChanged = screen.list?.filters != list.filters
        let contentChanged = screen.list != list || screen.components != model.components || screen.progress != model.progress || screen.video != model.video || pendingFocusRowID != nil
        let localizationChanged = screen.localization != model.localization
        let footerChanged = loadingFooterRevision != nil || (screen.live != nil) != (model.live != nil) || readMessage != message || localizationChanged
        readMessage = message
        replaceScreen(model)
        listNeedsRefresh = false
        renderedMutationRevision = host.mutationRevision
        listQuery = list.refreshedValues(values, authoritative: model.values)
        if selectionBindingChanged {
            selection = MobileListSelectionState(list.selection)
        }
        listHasMovableRows = list.hasMovableRows
        selection.reconcile(list.orderedRows)
        progressView?.update(model.progress, animated: true)
        if selectionBindingChanged {
            selectionMode = !selection.selected.isEmpty
        }
        applyChrome()
        syncComposer(model.composer)
        if layoutChanged {
            search?.searchResultsUpdater = nil
            navigationItem.searchController = nil
            search = nil
            componentViews?.dispose()
            componentViews = nil
            videoPlayerView?.dispose()
            videoPlayerView = nil
            videoContainer = nil
            status.removeFromSuperview()
            inputs.removeAll()
            fieldErrors.removeAll()
            fieldTops.removeAll()
            loadMore = nil
            filterHeader = nil
            table?.removeFromSuperview()
            table = nil
            collectionGrid?.removeFromSuperview()
            collectionGrid = nil
            buildListContent(list)
        } else if contentChanged {
            showList()
        } else {
            if footerChanged { showListFooter() }
            restoreReorderControlsIfNeeded()
        }
        if layoutChanged || filtersChanged { configureInputs(modelChanged: true) }
    }

    private func listReadFailed(_ message: String) {
        listLoading = false
        readFailed = true
        readMessage = message
        table?.refreshControl?.endRefreshing()
        collectionGrid?.endRefreshing()
        let anchor = listScrollAnchor()
        showList()
        restoreListScroll(anchor)
        UIAccessibility.post(notification: .announcement, argument: message)
    }

    private func liveContentReadFailed(_ message: String) {
        if screen.list != nil {
            listReadFailed(message)
        } else {
            readFailed = true
            UIAccessibility.post(notification: .announcement, argument: message)
        }
    }

    private func cancelListRead() {
        guard screen.list != nil, !busy, !host.foreground.isActive else { return }
        pendingSearch?.cancel()
        pendingSearch = nil
        revision += 1
        listLoading = false
        watchPaused = true
        cancelWatch()
        readFailed = false
        readMessage = "Read cancelled. Existing items and selection are unchanged."
        table?.refreshControl?.endRefreshing()
        collectionGrid?.endRefreshing()
        let anchor = listScrollAnchor()
        showList()
        restoreListScroll(anchor)
    }

    private func cancelWatch() {
        watchGeneration.cancel()
        guard let operation = watchOperation else { return }
        watchOperation = nil
        operation.cancel()
        if operation.isExecuting, let instance {
            host.command(["kind": "checkpoint", "instance": instance, "revision": bufferRevision,
                          "values": screen.list?.queryValues(values) ?? [:]]) { _ in }
        }
    }

    /// Live reads wait while something is presented. UIKit does not report every
    /// dismissal, such as that of a sheet an extension opened or of the undo alert.
    private func watchAfterPresentation() {
        guard !awaitingDismissal else { return }
        awaitingDismissal = true
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(400)) { [weak self] in
            guard let self else { return }
            self.awaitingDismissal = false
            self.startWatch()
            self.startProgressWatch()
        }
    }

    private func startWatch() {
        guard liveVisible, host.active, UIApplication.shared.applicationState == .active, !watchPaused, !readFailed,
              !busy, !listLoading, !viewLoading, !hasUncertainEditor, !host.foreground.isActive,
              screen.form == nil, (screen.list != nil || screen.view != nil), screen.live != nil,
              let instance, let version = liveVersion, !version.isEmpty, watchOperation == nil else { return }
        guard presentedViewController == nil else { watchAfterPresentation(); return }
        let token = watchGeneration.begin()
        let currentRevision = revision
        let query = screen.list?.queryValues(values) ?? [:]
        watchOperation = host.command(["kind": "watch", "instance": instance, "revision": bufferRevision,
                                       "values": query, "dataVersion": version]) { [weak self] result in
            guard let self, self.watchGeneration.accepts(token), self.instance == instance,
                  self.liveVisible, self.revision == currentRevision else { return }
            self.watchOperation = nil
            switch result {
            case .failure:
                if self.screen.list != nil {
                    self.listReadFailed("Live updates are unavailable. Retry to refresh the current query.")
                } else {
                    DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(400)) { [weak self] in
                        guard let self, self.watchGeneration.accepts(token) else { return }
                        self.startWatch()
                    }
                }
            case .success(let reply):
                if let error = reply.error {
                    if self.liveReadRecovery.recover(error.code) {
                        self.reloadLiveContent(reopen: true)
                        return
                    }
                    if self.liveReadRecovery.retry(error.code) {
                        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(150)) { [weak self] in
                            guard let self, self.watchGeneration.accepts(token) else { return }
                            self.startWatch()
                        }
                        return
                    }
                    let message = self.screen.list != nil && (error.code == "stale" || error.code == "expired")
                        ? "This list changed. Retry to load current items." : error.message
                    self.liveContentReadFailed(message)
                    return
                }
                self.liveReadRecovery.reset()
                if reply.changed == true { self.refresh() }
                else {
                    self.liveVersion = reply.dataVersion ?? version
                    DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(150)) { [weak self] in
                        guard let self, self.watchGeneration.accepts(token) else { return }
                        self.startWatch()
                    }
                }
            }
        }
    }

    private func listScrollAnchor() -> (String?, CGFloat, CGPoint) {
        if let collectionGrid { return collectionGrid.scrollAnchor() }
        guard let table else { return (nil, 0, .zero) }
        let index = table.indexPathsForVisibleRows?.first
        let identifier = index.flatMap { listRow(at: $0)?.id }
        let offset = index.map { table.contentOffset.y - table.rectForRow(at: $0).minY } ?? 0
        return (identifier, offset, table.contentOffset)
    }

    private func restoreListScroll(_ anchor: (String?, CGFloat, CGPoint)) {
        if let collectionGrid { collectionGrid.restoreScroll(anchor); return }
        guard let table else { return }
        table.layoutIfNeeded()
        var position = anchor.2
        if let identifier = anchor.0, let location = screen.list?.location(ofRowID: identifier) {
            position.y = table.rectForRow(at: IndexPath(row: location.row, section: location.section)).minY + anchor.1
        }
        position.y = max(-table.adjustedContentInset.top, min(position.y, max(-table.adjustedContentInset.top, table.contentSize.height - table.bounds.height + table.adjustedContentInset.bottom)))
        table.setContentOffset(position, animated: false)
    }

    private func restorePendingFocusRow() {
        guard let focusID = pendingFocusRowID else { return }
        pendingFocusRowID = nil
        guard let table, let location = screen.list?.location(ofRowID: focusID) else { return }
        let indexPath = IndexPath(row: location.row, section: location.section)
        table.scrollToRow(at: indexPath, at: .none, animated: false)
        table.layoutIfNeeded()
        if let cell = table.cellForRow(at: indexPath) {
            let target: Any = cell.isAccessibilityElement ? cell : cell.contentView
            UIAccessibility.post(notification: .layoutChanged, argument: target)
        }
    }

    func updateSearchResults(for searchController: UISearchController) {
        cancelWatch()
        if let key = screen.list?.searchKey, searchController === search {
            let query = searchController.searchBar.text ?? ""
            if (listQuery[key] ?? "") != query {
                listQuery[key] = query
                if let paging = screen.list?.paging { listQuery[paging.key] = "" }
                resetListSelection()
                listNeedsRefresh = true
                bufferRevision += 1
            }
        }
        pendingSearch?.cancel()
        revision += 1
        let task = DispatchWorkItem { [weak self] in self?.refresh() }
        pendingSearch = task
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(180), execute: task)
    }

    func numberOfSections(in tableView: UITableView) -> Int {
        screen.list?.displaySectionCount ?? 0
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        screen.list?.numberOfRows(inSection: section) ?? 0
    }

    private func listRow(at indexPath: IndexPath) -> MobileRow? {
        screen.list?.row(section: indexPath.section, row: indexPath.row)
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        if screen.list?.isEmpty == true {
            let cell = UITableViewCell(style: .default, reuseIdentifier: nil)
            var content = cell.defaultContentConfiguration()
            content.text = screen.list?.empty
            content.textProperties.font = .preferredFont(forTextStyle: .body)
            content.textProperties.color = .secondaryLabel
            content.textProperties.numberOfLines = 0
            content.textProperties.alignment = .center
            cell.contentConfiguration = content
            cell.selectionStyle = .none
            cell.accessibilityIdentifier = "native.list-empty"
            return cell
        }
        let cell = tableView.dequeueReusableCell(withIdentifier: "row", for: indexPath)
        guard let row = listRow(at: indexPath) else { return cell }
        if reorderMode && (listLoading || busy) { needsReorderControlRefresh = true }
        var content = cell.defaultContentConfiguration()
        content.text = row.title
        content.secondaryText = row.subtitle
        if let metadata = row.metadata, !metadata.isEmpty {
            let detail = NSMutableAttributedString(string: metadata, attributes: [.font: UIFont.preferredFont(forTextStyle: .caption1), .foregroundColor: MobileAppearance.accent])
            if let subtitle = row.subtitle, !subtitle.isEmpty {
                detail.append(NSAttributedString(string: "\n" + subtitle, attributes: [.font: UIFont.preferredFont(forTextStyle: .subheadline), .foregroundColor: UIColor.secondaryLabel]))
            }
            content.secondaryAttributedText = detail
        }
        if let icon = row.icon {
            content.image = UIImage(systemName: MobileAppearance.fileSymbol(icon))
            content.imageProperties.tintColor = MobileAppearance.accent
            content.imageProperties.preferredSymbolConfiguration = UIImage.SymbolConfiguration(pointSize: 23, weight: .regular)
            content.imageToTextPadding = 16
        }
        content.textProperties.font = .preferredFont(forTextStyle: .headline)
        content.textProperties.numberOfLines = 0
        content.secondaryTextProperties.numberOfLines = row.metadata?.isEmpty == false ? 3 : 2
        content.secondaryTextProperties.color = .secondaryLabel
        content.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 16, leading: 16, bottom: 16, trailing: 12)
        cell.backgroundColor = .secondarySystemGroupedBackground
        cell.contentConfiguration = content
        cell.accessoryType = row.destination.isEmpty ? .none : .disclosureIndicator
        cell.accessoryView = nil
        cell.editingAccessoryType = .none
        cell.editingAccessoryView = nil
        cell.accessibilityCustomActions = nil
        cell.contentView.accessibilityCustomActions = nil
        let disabled = row.disabled == true
        cell.isUserInteractionEnabled = !disabled
        cell.contentView.alpha = disabled ? 0.45 : 1
        if disabled {
            cell.accessibilityTraits.insert(.notEnabled)
        } else {
            cell.accessibilityTraits.remove(.notEnabled)
        }
        let reorderMoves = offersReorder ? (screen.list?.availableMoves(at: indexPath.row, section: indexPath.section) ?? []) : []
        let accessories = UIStackView()
        accessories.spacing = 8
        if selectionMode, screen.list?.selection != nil {
            let select = UIButton(type: .system)
            select.setImage(UIImage(systemName: selection.selected.contains(row.id) ? "checkmark.circle.fill" : "circle"), for: .normal)
            select.accessibilityLabel = "Select \(row.title)"
            select.accessibilityValue = selection.selected.contains(row.id) ? "Selected" : "Not selected"
            select.accessibilityIdentifier = "native.select.\(row.id)"
            select.isEnabled = !disabled
            select.addAction(UIAction { [weak self] _ in self?.toggleSelection(row.id) }, for: .touchUpInside)
            select.widthAnchor.constraint(equalToConstant: 44).isActive = true
            accessories.addArrangedSubview(select)
            cell.accessoryType = .none
        }
        if !row.actions.isEmpty || !reorderMoves.isEmpty {
            let actions = UIButton(type: .system)
            actions.setImage(UIImage(systemName: "ellipsis.circle"), for: .normal)
            actions.accessibilityLabel = "Actions for \(row.title)"
            actions.accessibilityIdentifier = "native.row-actions.\(row.id)"
            actions.isEnabled = !disabled
            actions.addAction(UIAction { [weak self, weak actions] _ in self?.showRowActions(row.id, anchor: actions) }, for: .touchUpInside)
            actions.widthAnchor.constraint(equalToConstant: 44).isActive = true
            accessories.addArrangedSubview(actions)
        }
        let customActions: [UIAccessibilityCustomAction]? = reorderMoves.isEmpty ? nil : reorderMoves.map { move in
            UIAccessibilityCustomAction(name: move.label) { [weak self] _ in
                self?.performReorder(move) ?? false
            }
        }
        if !accessories.arrangedSubviews.isEmpty {
            accessories.frame = CGRect(x: 0, y: 0, width: CGFloat(accessories.arrangedSubviews.count * 44 + max(0, accessories.arrangedSubviews.count - 1) * 8), height: 44)
            cell.accessoryView = accessories
            cell.isAccessibilityElement = false
            cell.contentView.isAccessibilityElement = true
            cell.contentView.accessibilityLabel = [row.title, row.subtitle].compactMap { $0 }.joined(separator: ", ")
            cell.contentView.accessibilityCustomActions = customActions
            if disabled {
                cell.contentView.accessibilityTraits.insert(.notEnabled)
            } else {
                cell.contentView.accessibilityTraits.remove(.notEnabled)
            }
        } else {
            cell.isAccessibilityElement = true
            cell.contentView.isAccessibilityElement = false
            cell.accessibilityCustomActions = customActions
        }
        cell.accessibilityIdentifier = "native.row.\(row.id)"
        return cell
    }

    func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        guard let list = screen.list else { return nil }
        if list.isSectioned && !list.isEmpty { return nil }
        return section == 0 ? list.header : nil
    }

    func tableView(_ tableView: UITableView, viewForHeaderInSection section: Int) -> UIView? {
        guard let group = screen.list?.visibleSection(at: section),
              let title = group.header, !title.isEmpty else { return nil }
        let header = tableView.dequeueReusableHeaderFooterView(withIdentifier: "section-header")
            ?? UITableViewHeaderFooterView(reuseIdentifier: "section-header")
        var config = UIListContentConfiguration.groupedHeader()
        config.text = title
        config.textProperties.transform = .none
        config.textProperties.font = .preferredFont(forTextStyle: .subheadline)
        config.textProperties.adjustsFontForContentSizeCategory = true
        config.textProperties.color = .secondaryLabel
        config.textProperties.numberOfLines = 0
        header.contentConfiguration = config
        header.isAccessibilityElement = true
        header.accessibilityTraits.insert(.header)
        header.accessibilityLabel = title
        header.accessibilityIdentifier = "native.section.\(group.id)"
        return header
    }

    func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? {
        guard let list = screen.list else { return nil }
        return section == list.displaySectionCount - 1 ? list.footer : nil
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        guard !navigationBlocked, !listLoading, !reorderMode, let row = listRow(at: indexPath), row.disabled != true else { return }
        tableView.deselectRow(at: indexPath, animated: true)
        if selectionMode { toggleSelection(row.id); return }
        guard !row.destination.isEmpty else { return }
        openDestination(row.destination)
    }

    func tableView(_ tableView: UITableView, canEditRowAt indexPath: IndexPath) -> Bool {
        guard !navigationBlocked, !listLoading, let list = screen.list else { return false }
        if reorderMode {
            return canReorderList && list.canMoveRow(at: indexPath.row, section: indexPath.section)
        }
        guard !selectionMode, let row = listRow(at: indexPath), row.disabled != true else { return false }
        return !row.actions.isEmpty
    }

    func tableView(_ tableView: UITableView, editingStyleForRowAt indexPath: IndexPath) -> UITableViewCell.EditingStyle {
        .none
    }

    func tableView(_ tableView: UITableView, shouldIndentWhileEditingRowAt indexPath: IndexPath) -> Bool {
        false
    }

    func tableView(_ tableView: UITableView, canMoveRowAt indexPath: IndexPath) -> Bool {
        guard reorderMode, canReorderList, let list = screen.list else { return false }
        return list.canMoveRow(at: indexPath.row, section: indexPath.section)
    }

    func tableView(_ tableView: UITableView, targetIndexPathForMoveFromRowAt sourceIndexPath: IndexPath, toProposedIndexPath proposedDestinationIndexPath: IndexPath) -> IndexPath {
        guard reorderMode, canReorderList, let list = screen.list else { return sourceIndexPath }
        let target = list.targetRowForDrag(
            from: sourceIndexPath.row, sourceSection: sourceIndexPath.section,
            toProposedRow: proposedDestinationIndexPath.row, proposedSection: proposedDestinationIndexPath.section
        )
        return IndexPath(row: target.row, section: target.section)
    }

    func tableView(_ tableView: UITableView, moveRowAt sourceIndexPath: IndexPath, to destinationIndexPath: IndexPath) {
        guard reorderMode,
              let move = reorderGuard.validateDrag(
                screen.list,
                from: sourceIndexPath.row, sourceSection: sourceIndexPath.section,
                to: destinationIndexPath.row, destinationSection: destinationIndexPath.section
              ) else {
            let anchor = listScrollAnchor()
            showList()
            restoreListScroll(anchor)
            return
        }
        if !performReorder(move) {
            let anchor = listScrollAnchor()
            showList()
            restoreListScroll(anchor)
        }
    }

    func setReorderMode(_ enabled: Bool, animated: Bool) {
        let active = enabled && offersReorder
        guard reorderMode != active || table?.isEditing != active else { return }
        reorderMode = active
        table?.allowsSelectionDuringEditing = false
        table?.setEditing(active, animated: animated)
        applyChrome()
        showList()
    }

    @discardableResult
    private func performReorder(_ move: MobileListReorderMove) -> Bool {
        guard reorderGuard.allowsInteraction else { return false }
        guard let verified = reorderGuard.validateMove(screen.list, rowID: move.rowID, offset: move.direction.offset),
              verified == move else {
            if screen.list != nil {
                let anchor = listScrollAnchor()
                showList()
                restoreListScroll(anchor)
            }
            return false
        }
        pendingFocusRowID = verified.rowID
        perform(verified.action, extraValues: verified.extraValues)
        return true
    }

    private func toggleSelection(_ identifier: String) {
        guard !navigationBlocked, !listLoading, let list = screen.list, let row = list.row(id: identifier), let definition = list.selection else { return }
        if !selection.toggle(row, maximum: definition.maximum ?? 0) {
            UIAccessibility.post(notification: .announcement, argument: "The selection limit has been reached.")
            return
        }
        bufferRevision += 1
        showList()
    }

    private func showRowActions(_ identifier: String, anchor: UIView?) {
        guard !navigationBlocked, !listLoading, presentedViewController == nil, let list = screen.list, let row = list.row(id: identifier), row.disabled != true else { return }
        let moves = canReorderList ? list.availableMoves(forRowID: row.id) : []
        guard !row.actions.isEmpty || !moves.isEmpty else { return }
        let actions = MobileRowActionsController(row: row, moves: moves)
        actions.invoke = { [weak self, weak anchor] action in self?.performRowAction(identifier, action: action, anchor: anchor) }
        actions.invokeMove = { [weak self] move in _ = self?.performReorder(move) }
        let menu = UINavigationController(rootViewController: actions)
        menu.modalPresentationStyle = .popover
        menu.popoverPresentationController?.sourceView = anchor ?? view
        menu.popoverPresentationController?.sourceRect = anchor?.bounds ?? .zero
        present(menu, animated: true)
    }

    private func performRowAction(_ identifier: String, action: String, anchor: UIView? = nil) {
        guard !navigationBlocked, !listLoading, let row = screen.list?.row(id: identifier), row.disabled != true,
              row.actions.contains(where: { $0.id == action }) else { return }
        perform(action, extraValues: ["row": identifier], popoverAnchor: .view(anchor))
    }

    private func swipeActions(_ indexPath: IndexPath, leading: Bool) -> UISwipeActionsConfiguration? {
        guard !navigationBlocked, !listLoading, !selectionMode, !reorderMode, let row = listRow(at: indexPath), row.disabled != true else { return nil }
        let declared = (leading ? row.leadingActions : row.trailingActions) ?? []
        guard !declared.isEmpty else { return nil }
        let actions = declared.map { action in
            UIContextualAction(style: action.role == "destructive" ? .destructive : .normal, title: action.label) { [weak self] _, _, finish in
                guard let self, !self.navigationBlocked, !self.listLoading,
                      let current = self.screen.list?.row(id: row.id), current.disabled != true,
                      current.actions.contains(where: { $0.id == action.id && $0.role == action.role && $0.fullSwipe == action.fullSwipe }) else { finish(false); return }
                let anchor = self.table?.cellForRow(at: indexPath)
                finish(true)
                self.performRowAction(row.id, action: action.id, anchor: anchor)
            }
        }
        let configuration = UISwipeActionsConfiguration(actions: actions)
        configuration.performsFirstActionWithFullSwipe = declared.first?.allowsFullSwipe == true
        return configuration
    }

    func tableView(_ tableView: UITableView, leadingSwipeActionsConfigurationForRowAt indexPath: IndexPath) -> UISwipeActionsConfiguration? { swipeActions(indexPath, leading: true) }
    func tableView(_ tableView: UITableView, trailingSwipeActionsConfigurationForRowAt indexPath: IndexPath) -> UISwipeActionsConfiguration? { swipeActions(indexPath, leading: false) }

    private func openDestination(_ destination: String, stillValid: @escaping () -> Bool = { true }) {
        guard !navigationBlocked, stillValid() else { return }
        guard editor?.pending != true, editor?.unknown != true else {
            status.text = "Finish the pending or unconfirmed save before opening an attachment. Your text is still here."
            return
        }
        if dirty && instance != nil {
            pendingCheckpoint?.cancel()
            let current = bufferRevision
            setBusy(true)
            checkpointEditor { [weak self] stored in
                guard let self else { return }
                self.setBusy(false)
                guard stored, current == self.bufferRevision, !self.navigationBlocked, stillValid() else {
                    self.status.text = "Save your changes before opening this attachment; the draft could not be safely preserved."
                    return
                }
                self.pushDestination(destination, stillValid: stillValid)
            }
            return
        }
        pushDestination(destination, stillValid: stillValid)
    }

    func prepareForNavigation(_ completion: @escaping (Bool) -> Void) {
        loadViewIfNeeded()
        guard !navigationBlocked, presentedViewController == nil else { completion(false); return }
        guard dirty else { navigationPermit = bufferRevision; completion(true); return }
        if protectionReturnRoute != nil {
            discardProtectedChanges { [weak self] safe in
                if safe { self?.navigationPermit = self?.bufferRevision ?? -1 }
                completion(safe)
            }
            return
        }
        guard instance != nil else {
            navigationPermit = bufferRevision
            completion(screen.form?.draft != nil)
            return
        }
        pendingCheckpoint?.cancel()
        let current = bufferRevision
        setBusy(true)
        checkpointEditor { [weak self] stored in
            guard let self else { completion(false); return }
            self.setBusy(false)
            guard stored, self.bufferRevision == current, !self.navigationBlocked else {
                self.status.text = "Save your changes before leaving; the draft could not be safely preserved."
                completion(false)
                return
            }
            self.navigationPermit = current
            completion(true)
        }
    }

    func closeSession() {
        guard !privacyRevoked, !ownerClosed else { return }
        composerDraft.flush()
        ownerClosed = true
        releaseScreenOverrides()
        host.foreground.cancelFileStream(ownedBy: self)
        clearSecureFields()
        mediaRefreshGeneration.cancel()
        pdfPreview?.update(nil)
        videoPlayerView?.dispose()
        videoPlayerView = nil
        videoContainer = nil
        host.foreground.cancelPrint(for: self)
        host.foreground.cancelPasskeys(for: self)
        host.foreground.cancelAudioRoute(for: self)
        host.foreground.cancelBluetoothLE(for: self)
        host.bluetoothLE.ownerLost(keepAwakeOwner)
        host.foreground.cancelNFC(for: self)
        componentViews?.dispose()
        let cancelledClipboard = host.foreground.cancelClipboardImage(from: self)
        guard !hasUncertainEditor, !busy || cancelledClipboard else { return }
        closeInstance()
    }

    private func closeInstance() {
        discardQueuedViewActions()
        cancelWatch()
        attachmentList?.stop()
        pendingCheckpoint?.cancel()
        pendingSearch?.cancel()
        send("close") { _ in }
        instance = nil
    }

    func retireProtectedScreen() {
        guard protectionReturnRoute != nil, !privacyRevoked else { return }
        privacyRevoked = true
        releaseScreenOverrides()
        host.bluetoothLE.ownerLost(keepAwakeOwner)
        discardQueuedViewActions()
        clearSecureFields()
        host.foreground.cancel(ownedBy: self)
        suspendReads()
        pendingCheckpoint?.cancel()
        pendingCheckpoint = nil
        instance = nil
        editor = nil
        baseline.removeAll()
        actionValues.removeAll()
        savedActions.removeAll()
        listQuery.removeAll()
        reorderMode = false
        pendingFocusRowID = nil
        for input in inputs.values {
            (input as? UITextField)?.text = ""
            (input as? UITextView)?.text = ""
            (input as? MobileSecureTextControl)?.clearSecret()
        }
        inputs.removeAll()
        screen.title = "Locked"
        screen.prompt = nil
        screen.values = nil
        screen.form = nil
        screen.list = nil
        screen.table = nil
        screen.richText = nil
        tableState = MobileTableState(nil)
        sortableTable = nil
        collectionGrid = nil
        richTextView = nil
        listHasMovableRows = false
        screen.text = "Protected content locked."
        screen.progress = nil
        screen.filePreview = nil
        pdfPreview?.update(nil)
        screen.video = nil
        videoPlayerView?.dispose()
        videoPlayerView = nil
        videoContainer = nil
        screen.images = nil
        screen.attachments = nil
        screen.composer = nil
        screen.components = nil
        screen.actions = nil
        composerBar?.clearText()
        composerBar?.dispose()
        composerBar = nil
        composerTriggerTray?.removeFromSuperview()
        composerTriggerTray = nil
        activeTriggerSheet?.dismiss(animated: false)
        activeTriggerSheet = nil
        composerAutoScrollPending = false
        if isViewLoaded { view.subviews.forEach { $0.removeFromSuperview() } }
        finishCheckpointDeferral(discarded: true)
    }

    func setNavigationInFlight(_ value: Bool) { setBusy(value) }

    func remaskSecureFields() {
        secureStore.remaskAll()
        for input in inputs.values {
            (input as? MobileSecureTextControl)?.remask()
        }
    }

    func clearSecureFields() {
        secureStore.clearAll()
        for input in inputs.values {
            (input as? MobileSecureTextControl)?.clearSecret()
        }
    }

    private func clearAcceptedSecureFields(_ snapshot: [String: MobileSecureFieldStore.Entry]) {
        let cleared = secureStore.clearAccepted(snapshot)
        for key in cleared {
            (inputs[key] as? MobileSecureTextControl)?.clearSecret()
        }
    }

    func suspendReads(preservePermissionPrompts: Bool = false) {
        discardQueuedViewActions()
        guard isViewLoaded else { return }
        composerDraft.flush()
        remaskSecureFields()
        cancelWatch()
        componentRefreshGeneration.cancel()
        composerAutoScrollPending = false
        if !preservePermissionPrompts {
            composerBar?.stopDictationIfActive()
            composerBar?.cancelImagePaste()
        }
        attachmentList?.stop()
        mediaRefreshGeneration.cancel()
        pdfPreview?.suspend()
        videoPlayerView?.suspend()
        if preservePermissionPrompts { componentViews?.suspendForPermissionPrompts() }
        else { componentViews?.dispose() }
        pendingSearch?.cancel()
        pendingSearch = nil
        revision += 1
        if listLoading { listNeedsRefresh = true }
        listLoading = false
        if viewLoading { viewNeedsRefresh = true }
        viewLoading = false
        table?.refreshControl?.endRefreshing()
        collectionGrid?.endRefreshing()
    }

    func resumeVisibleReads() {
        guard !privacyRevoked, isViewLoaded else { return }
        if videoPlayerView?.isPresentingFullScreen == true, host.active {
            videoPlayerView?.resume()
        }
        guard liveVisible, view.window != nil, navigationController?.topViewController === self else { return }
        updateBack()
        progressView?.update(screen.progress, animated: false)
        videoPlayerView?.resume()
        componentViews?.activate(screen.components ?? [])
        viewTreeHost?.activate(screen.view, components: screen.components ?? [])
        returnComposerToBottomIfNeeded()
        liveReadRecovery.reset()
        if screen.view != nil && (readFailed || viewNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshViewTree() }
        else if screen.list != nil && !watchPaused && (listNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refresh() }
        else if screen.table != nil && (tableNeedsRefresh || renderedMutationRevision != host.mutationRevision) { refreshTable() }
        else if screen.richText != nil && renderedMutationRevision != host.mutationRevision { refreshRichText() }
        else if screen.list == nil && screen.progress != nil && readFailed { refreshProgress() }
        else if MobileRevealRefresh.refreshesComponents(screen, hasComponentViews: componentViews != nil, renderedRevision: renderedMutationRevision, currentRevision: host.mutationRevision) {
            refreshComponents()
            startWatch()
            startProgressWatch()
        }
        else {
            refreshImages()
            startWatch()
            startProgressWatch()
        }
    }

    func checkpointForBackground(completion: @escaping (Bool) -> Void) {
        guard isViewLoaded else { completion(true); return }
        composerDraft.flush { [weak self] stored in
            guard let self, self.screen.form != nil else { completion(stored); return }
            self.checkpointEditor { completion(stored && $0) }
        }
    }

    private func checkpointEditor(completion: @escaping (Bool) -> Void) {
        guard !privacyRevoked else { completion(false); return }
        pendingCheckpoint?.cancel()
        pendingCheckpoint = nil
        guard !checkpointDeferral.hold(completion) else { return }
        if let instance {
            let ticket = checkpointFence.begin(revision: bufferRevision)
            send("checkpoint") { [weak self] result in
                guard let self, self.instance == instance, case .success(let reply) = result, reply.error == nil,
                      self.checkpointFence.accepts(ticket, revision: self.bufferRevision, replyRevision: reply.revision),
                      let editor = reply.editor else { completion(false); return }
                self.editor = editor
                if !self.busy && self.dirty, let draft = self.screen.form?.draft {
                    self.status.text = editor.draftStored ? draft.changed : "Draft recovery is unavailable. Save before leaving."
                }
                self.updateBack()
                completion(!self.hasUncertainEditor && (!editor.dirty || editor.draftStored))
            }
        } else {
            if let draft = screen.form?.draft, dirty { UserDefaults.standard.set(fieldValues, forKey: draft.key) }
            completion(!dirty)
        }
    }

    private func finishCheckpointDeferral(discarded: Bool = false) {
        let callbacks = checkpointDeferral.finish()
        guard !callbacks.isEmpty else { return }
        if discarded { callbacks.forEach { $0(false) } }
        else { checkpointEditor { stored in callbacks.forEach { $0(stored) } } }
    }

    private func pushDestination(_ destination: String, stillValid: @escaping () -> Bool = { true }) {
        guard stillValid() else { return }
        let current = bufferRevision
        setBusy(true)
        if instance != nil {
            host.open(destination) { [weak self] result in
                guard let self else { return }
                self.setBusy(false)
                guard current == self.bufferRevision, !self.hasUncertainEditor, stillValid() else {
                    self.host.closeStale(result)
                    return
                }
                switch result {
                case .success(let reply):
                    guard reply.error == nil, let model = reply.screen else { self.showFailure(MobileHost.failure(nil)); return }
                    self.navigationController?.pushViewController(NativeScreenController(model, host: self.host, reply: reply), animated: true)
                case .failure(let error): self.showFailure(error)
                }
            }
            return
        }
        host.render(destination, values: [:]) { [weak self] result in
            guard let self else { return }
            self.setBusy(false)
            guard current == self.bufferRevision, !self.hasUncertainEditor, stillValid() else { return }
            switch result {
            case .success(let response):
                guard let model = response.screen else { self.showFailure(MobileHost.failure(nil)); return }
                UISelectionFeedbackGenerator().selectionChanged()
                self.navigationController?.pushViewController(NativeScreenController(model, host: self.host), animated: true)
            case .failure(let error): self.showFailure(error)
            }
        }
    }

    private func buildForm(_ form: MobileForm) {
        let stack = contentStack()
        addProgress(to: stack)
        secureStore.register(fields: form.fields)
        groupedCards.removeAll()
        let document = form.style == "document"
        let componentsFirst = form.componentsFirst == true
        let chrome = currentFormChrome
        if componentsFirst {
            addComponents(to: stack)
        }
        let primaryFields = form.fields.filter { !document || $0.style != "detail" }
        var index = 0
        while index < primaryFields.count {
            let field = primaryFields[index]
            if !document && Self.groupedControlKinds.contains(field.kind) {
                let card = MobileGroupedCardView()
                card.applyChrome(chrome)
                while index < primaryFields.count && Self.groupedControlKinds.contains(primaryFields[index].kind) {
                    let groupedField = primaryFields[index]
                    if !groupedField.isSecureText { baseline[groupedField.key] = groupedField.value }
                    addGroupedField(groupedField, to: card, chrome: chrome)
                    index += 1
                }
                groupedCards.append(card)
                stack.addArrangedSubview(card)
            } else {
                if !field.isSecureText { baseline[field.key] = field.value }
                addField(field, to: stack)
                index += 1
            }
        }
        addImages(to: stack, includeComponents: !componentsFirst)
        let details = form.fields.filter { $0.style == "detail" }
        if document && !details.isEmpty {
            let group = MobileDisclosureGroup(form.detailsTitle ?? "Details", identifier: "native.document.details")
            group.applyLocalization(loc)
            for field in details {
                if !field.isSecureText { baseline[field.key] = field.value }
                addField(field, to: group.content)
            }
            detailsGroup = group
            stack.addArrangedSubview(group)
        }
        configureStatus()
        status.text = form.status
        stack.addArrangedSubview(status)
        if let editor {
            baseline = secureStore.stripSecure(from: editor.baseline)
            for (key, value) in editor.values {
                setFieldValue(value, key: key)
            }
            if editor.restored { status.text = form.draft?.restored }
            if editor.unknown { status.text = "A previous save may have succeeded. Keep this draft and inspect saved items before trying again." }
        } else if let draft = form.draft, let restored = UserDefaults.standard.dictionary(forKey: draft.key) as? [String: String] {
            for (key, value) in restored {
                setFieldValue(value, key: key)
            }
            status.text = draft.restored
        }
        showFieldErrors(editor?.fields ?? [:])
        updateBack()
    }

    private var fields: [MobileField] { screen.form?.fields ?? screen.list?.filters ?? [] }

    private func addGroupedField(_ field: MobileField, to card: MobileGroupedCardView, chrome: MobileFormChrome) {
        let typed = MobileTypedControl(field, groupedRow: true)
        typed.applyChrome(chrome)
        typed.changed = { [weak self] in self?.changed() }
        typed.onPresent = { [weak self] vc in self?.present(vc, animated: true) }
        inputs[field.key] = typed

        let rowView: UIView
        if field.kind == "select" || field.kind == "combobox" {
            rowView = typed
        } else {
            let label = UILabel()
            let reqSuffix = chrome.localization.text("required_suffix", fallback: " (required)")
            label.text = field.label + (field.required == true ? reqSuffix : "")
            label.font = .preferredFont(forTextStyle: .subheadline)
            label.adjustsFontForContentSizeCategory = true
            label.textColor = chrome.textColor
            label.numberOfLines = 0
            label.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
            label.setContentCompressionResistancePriority(.required, for: .vertical)
            label.setContentHuggingPriority(.defaultLow, for: .horizontal)
            typed.setContentHuggingPriority(.required, for: .horizontal)

            let row = UIStackView(arrangedSubviews: [label, typed])
            row.axis = traitCollection.preferredContentSizeCategory.isAccessibilityCategory ? .vertical : .horizontal
            row.alignment = row.axis == .vertical ? .fill : .center
            row.spacing = 12
            row.isLayoutMarginsRelativeArrangement = true
            row.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 14)
            row.heightAnchor.constraint(greaterThanOrEqualToConstant: 48).isActive = true
            rowView = row
        }

        let error = MobileInsetErrorLabel()
        error.font = .preferredFont(forTextStyle: .footnote)
        error.adjustsFontForContentSizeCategory = true
        error.textColor = .systemRed
        error.numberOfLines = 0
        error.isHidden = true
        error.accessibilityIdentifier = "native.field.\(field.key).error"
        fieldErrors[field.key] = error
        fieldTops[field.key] = rowView
        card.addRow(rowView, errorLabel: error)
    }

    private func addField(_ field: MobileField, to stack: UIStackView, filter: Bool = false) {
        let documentField = screen.form?.style == "document" && field.style != "detail"
        let compact = filter || field.style == "detail"
        let chrome = currentFormChrome
        let reqSuffix = chrome.localization.text("required_suffix", fallback: " (required)")
        let accessibilityTitle = field.label + (field.required == true ? reqSuffix : "")
        let label = UILabel()
        label.text = compact ? accessibilityTitle : accessibilityTitle.localizedUppercase
        label.accessibilityLabel = accessibilityTitle
        let captionBase = UIFont.preferredFont(forTextStyle: .caption1).fontDescriptor
        label.font = UIFont(descriptor: captionBase.withSymbolicTraits(.traitBold) ?? captionBase, size: 0)
        label.adjustsFontForContentSizeCategory = true
        label.textColor = .secondaryLabel
        label.numberOfLines = 0
        label.setContentHuggingPriority(.required, for: .vertical)
        if compact { label.font = .preferredFont(forTextStyle: .body); label.textColor = .label }
        if !documentField && !compact {
            stack.addArrangedSubview(label)
            stack.setCustomSpacing(6, after: label)
        }
        let input: UIView
        if ["toggle", "select", "combobox", "date", "time"].contains(field.kind) {
            let typed = MobileTypedControl(field)
            typed.applyChrome(chrome)
            typed.changed = { [weak self] in
                if filter { self?.queryChanged() } else { self?.changed() }
            }
            typed.onPresent = { [weak self] vc in self?.present(vc, animated: true) }
            input = typed
        } else if field.kind == "number" {
            let number = MobileNumberTextField(field, documentTitle: documentField)
            if protectionReturnRoute != nil { number.textContentType = nil }
            number.applyChrome(chrome, documentField: documentField)
            number.delegate = self
            number.addTarget(self, action: filter ? #selector(filterChanged) : #selector(changed), for: .editingChanged)
            input = number
        } else if field.isSecureText {
            let secure = MobileSecureTextControl(field)
            secure.applyChrome(chrome)
            secure.setDelegate(self)
            secure.changed = { [weak self] text in
                self?.secureChanged(field.key, value: text)
            }
            secure.maskChanged = { [weak self] masked in
                guard let self else { return }
                if self.secureStore.isMasked(for: field.key) != masked {
                    _ = self.secureStore.toggleMask(for: field.key)
                }
            }
            input = secure
        } else if field.kind == "slider" {
            let slider = MobileSliderControl(field)
            slider.applyChrome(chrome)
            slider.changed = { [weak self] in
                if filter { self?.queryChanged() } else { self?.changed() }
            }
            input = slider
        } else if field.kind == "multiline" {
            let text = MobileMultilineTextView(placeholder: field.placeholder, documentField: documentField)
            if protectionReturnRoute != nil { text.autocorrectionType = .no; text.spellCheckingType = .no }
            text.text = field.value
            text.font = .preferredFont(forTextStyle: field.style == "title" ? .title1 : .body)
            text.adjustsFontForContentSizeCategory = true
            text.applyChrome(chrome, documentField: documentField)
            text.isScrollEnabled = false
            text.isEditable = field.disabled != true
            text.delegate = self
            text.setContentHuggingPriority(.defaultLow, for: .vertical)
            text.heightAnchor.constraint(greaterThanOrEqualToConstant: documentField ? 160 : 100).isActive = true
            input = text
        } else {
            let text = UITextField()
            if protectionReturnRoute != nil { text.autocorrectionType = .no; text.spellCheckingType = .no; text.textContentType = nil }
            text.text = field.value
            text.placeholder = field.placeholder
            text.font = .preferredFont(forTextStyle: field.style == "title" ? .title1 : .body)
            if documentField && field.style == "title" {
                text.font = UIFont(descriptor: UIFont.preferredFont(forTextStyle: .title1).fontDescriptor.withSymbolicTraits(.traitBold) ?? UIFont.preferredFont(forTextStyle: .title1).fontDescriptor, size: 0)
            }
            text.adjustsFontForContentSizeCategory = true
            text.returnKeyType = .next
            text.isEnabled = field.disabled != true
            MobileFormChrome.applyToTextField(
                text,
                placeholder: field.placeholder,
                chrome: chrome,
                documentField: documentField,
                traits: traitCollection
            )
            text.delegate = self
            text.addTarget(self, action: filter ? #selector(filterChanged) : #selector(changed), for: .editingChanged)
            text.setContentHuggingPriority(.required, for: .vertical)
            input = text
        }
        if !(input is MobileTypedControl) && !(input is MobileSecureTextControl) && !(input is MobileSliderControl) {
            input.accessibilityLabel = accessibilityTitle
            input.accessibilityIdentifier = "native.field.\(field.key)"
        }
        input.heightAnchor.constraint(greaterThanOrEqualToConstant: 44).isActive = true
        inputs[field.key] = input
        if compact {
            let row = UIStackView(arrangedSubviews: [label, input])
            row.axis = .horizontal
            row.alignment = .center
            row.spacing = 12
            label.setContentCompressionResistancePriority(.defaultHigh, for: .horizontal)
            input.setContentHuggingPriority(.required, for: .horizontal)
            if traitCollection.preferredContentSizeCategory.isAccessibilityCategory { row.axis = .vertical; row.alignment = .fill }
            stack.addArrangedSubview(row)
            fieldTops[field.key] = row
        } else {
            stack.addArrangedSubview(input)
            fieldTops[field.key] = label.superview == nil ? input : label
        }
        let error = UILabel()
        error.font = .preferredFont(forTextStyle: .footnote)
        error.adjustsFontForContentSizeCategory = true
        error.textColor = .systemRed
        error.numberOfLines = 0
        error.isHidden = true
        error.accessibilityIdentifier = "native.field.\(field.key).error"
        fieldErrors[field.key] = error
        stack.addArrangedSubview(error)
        if filter, let value = listQuery[field.key] { setFieldValue(value, key: field.key) }
    }

    @objc private func filterChanged() { queryChanged() }

    private func secureChanged(_ key: String, value: String) {
        showFieldErrors([:])
        secureStore.setValue(value, for: key)
    }

    private func configureInputs(modelChanged: Bool = false) {
        let modalOrBusy = busy || host.foreground.isActive || presentedViewController != nil
        for field in fields {
            if !modelChanged {
                if let slider = inputs[field.key] as? MobileSliderControl {
                    slider.isUserInteractionEnabled = !modalOrBusy
                    continue
                }
                if instance != nil && screen.form != nil { continue }
                if let typed = inputs[field.key] as? MobileTypedControl {
                    typed.setInteractionEnabled(!busy)
                    continue
                }
            }
            let enabled = field.disabled != true && (!busy || (instance != nil && screen.form != nil))
            if let number = inputs[field.key] as? MobileNumberTextField {
                number.configure(field, enabled: enabled)
            } else if let secure = inputs[field.key] as? MobileSecureTextControl {
                secure.configure(field, enabled: enabled)
            } else if let slider = inputs[field.key] as? MobileSliderControl {
                slider.configure(field, enabled: field.disabled != true && !modalOrBusy)
            } else {
                (inputs[field.key] as? UITextField)?.isEnabled = enabled
                (inputs[field.key] as? UITextView)?.isEditable = enabled
                (inputs[field.key] as? MobileTypedControl)?.configure(field, enabled: enabled)
            }
            if field.disabled == true && !field.isSecureText { setFieldValue(field.value, key: field.key) }
        }
    }

    private func setFieldValue(_ value: String, key: String) {
        let definition = fields.first { $0.key == key }
        guard definition?.isSecureText != true else { return }
        let effective = (definition?.disabled == true || definition?.readOnly == true) ? definition?.value ?? value : value
        if let text = inputs[key] as? UITextField, text.text != effective, text.markedTextRange == nil { text.text = effective }
        if let text = inputs[key] as? UITextView, text.text != effective, text.markedTextRange == nil { text.text = effective }
        if let typed = inputs[key] as? MobileTypedControl, typed.value != effective { typed.value = effective }
        if let slider = inputs[key] as? MobileSliderControl, slider.value != effective { slider.value = effective }
    }

    private func showFieldErrors(_ errors: [String: String]) {
        if fields.contains(where: { $0.style == "detail" && errors[$0.key]?.isEmpty == false }) { detailsGroup?.setExpanded(true) }
        for (key, label) in fieldErrors {
            label.text = errors[key]
            label.isHidden = errors[key]?.isEmpty != false
        }
        sizeListHeader()
    }

    /// False for a field in a collapsed group, such as a list's filters.
    private func showsFieldError(_ key: String) -> Bool {
        var next: UIView? = fieldErrors[key]
        guard next != nil else { return false }
        while let current = next, current !== view {
            if current.isHidden { return false }
            next = current.superview
        }
        return next != nil
    }

    /// Shows the first field with an error, or else the message at the form's
    /// end. The form's scroll view ends at the keyboard, so its bounds are the
    /// part people can see. The keyboard stays up and keeps its field.
    private func revealFormFailure() {
        guard let scroll = contentScroll else { return }
        let key = fields.first { showsFieldError($0.key) }?.key ?? ""
        let error: UIView = fieldErrors[key] ?? status
        let top = fieldTops[key] ?? error
        guard error.isDescendant(of: scroll) else { return }
        view.layoutIfNeeded()
        var target = top.convert(top.bounds, to: scroll).union(error.convert(error.bounds, to: scroll)).insetBy(dx: 0, dy: -12)
        let visible = scroll.bounds.inset(by: scroll.adjustedContentInset).height
        if target.height > visible {
            // A field taller than the space keeps its error in view.
            target = CGRect(x: target.minX, y: target.maxY - visible, width: target.width, height: visible)
        }
        UIView.animate(withDuration: UIAccessibility.isReduceMotionEnabled ? 0 : 0.25) {
            scroll.scrollRectToVisible(target, animated: false)
        }
    }

    private func buildFilePreview(_ preview: MobileFilePreview) {
        let stack = contentStack()
        addProgress(to: stack)
        let header = UIStackView()
        stack.addArrangedSubview(header)
        filePreviewHeader = header
        addImages(to: stack)
        let pdf = MobilePDFPreviewControl()
        stack.addArrangedSubview(pdf)
        pdfPreview = pdf
        let text = UIStackView()
        stack.addArrangedSubview(text)
        filePreviewText = text
        updateFilePreview(preview)
        configureStatus()
        stack.addArrangedSubview(status)
    }

    private func buildText(_ content: String) {
        let stack = contentStack()
        addProgress(to: stack)
        addImages(to: stack)
        let text = UILabel()
        text.numberOfLines = 0
        text.font = .preferredFont(forTextStyle: .body)
        text.adjustsFontForContentSizeCategory = true
        text.text = content
        text.isHidden = content.isEmpty
        textLabel = text
        configureStatus()
        stack.addArrangedSubview(text)
        stack.addArrangedSubview(status)
    }

    private func addProgress(to stack: UIStackView) {
        let progress = MobileProgressView()
        progress.update(screen.progress, animated: false)
        stack.addArrangedSubview(progress)
        progressView = progress
    }

    private func refreshProgress() {
        guard !privacyRevoked, !busy, !host.foreground.isActive, screen.progress != nil else { return }
        let current = revision
        if screen.form == nil, let currentInstance = instance {
            guard !listLoading else { return }
            listLoading = true
            cancelWatch()
            host.open(screen.route, composerSource: screen.composer?.persistDraft == true ? currentInstance : nil) { [weak self, host] result in
                guard let self, current == self.revision, self.instance == currentInstance else {
                    host.closeStale(result, keeping: currentInstance)
                    return
                }
                self.listLoading = false
                guard case .success(let reply) = result, reply.error == nil, let model = reply.screen,
                      let replacement = reply.instance else {
                    host.closeStale(result, keeping: currentInstance)
                    self.readFailed = true
                    self.status.text = "Progress could not be refreshed."
                    return
                }
                guard self.acceptsComposer(model.composer) else {
                    host.closeStale(result, keeping: currentInstance)
                    return
                }
                let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
                if self.readFailed { self.status.text = nil }
                self.readFailed = false
                self.send("close") { _ in }
                self.instance = replacement
                self.replaceScreen(model)
                self.liveVersion = reply.dataVersion ?? model.live?.version
                self.renderedMutationRevision = self.host.mutationRevision
                self.progressView?.update(model.progress, animated: true)
                self.updateScreenVideo(model.video)
                if let textLabel = self.textLabel {
                    let text = model.text ?? ""
                    textLabel.text = text
                    textLabel.isHidden = text.isEmpty
                }
                self.imageGallery?.update(model.images ?? [])
                self.attachmentList?.update(model.attachments ?? [])
                self.componentViews?.reconcile(model.components ?? [])
                self.syncComposer(model.composer)
                self.applyChrome()
                if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
                self.startProgressWatch()
            }
            return
        }
        host.render(screen.route, values: [:]) { [weak self] result in
            guard let self, current == self.revision else { return }
            guard case .success(let response) = result, let model = response.screen else { return }
            guard self.acceptsComposer(model.composer) else { return }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.screen.progress = model.progress
            self.progressView?.update(model.progress, animated: true)
            self.screen.video = model.video
            self.updateScreenVideo(model.video)
            self.screen.images = model.images
            self.imageGallery?.update(model.images ?? [])
            self.screen.attachments = model.attachments
            self.attachmentList?.update(model.attachments ?? [])
            self.screen.components = model.components
            self.componentViews?.reconcile(model.components ?? [])
            self.screen.liveActivity = model.liveActivity
            self.syncLiveActivity()
            self.adoptFreshTabs(from: model)
            self.syncComposer(model.composer)
            if shouldAutoScroll { self.scrollContentToBottom(animated: true) }
        }
    }

    func startProgressWatch(applicationActive: Bool = UIApplication.shared.applicationState == .active) {
        guard liveVisible, host.active, applicationActive, !watchPaused, !readFailed,
              !busy, !listLoading, !hasUncertainEditor, !host.foreground.isActive,
              screen.form == nil, screen.list == nil, screen.progress != nil, screen.live != nil,
              let instance, let version = liveVersion, !version.isEmpty, watchOperation == nil else { return }
        guard presentedViewController == nil else { watchAfterPresentation(); return }
        let token = watchGeneration.begin()
        let currentRevision = revision
        watchOperation = host.command(["kind": "watch", "instance": instance, "revision": bufferRevision,
                                       "values": [String: String](), "dataVersion": version]) { [weak self] result in
            guard let self, self.watchGeneration.accepts(token), self.instance == instance,
                  self.liveVisible, self.revision == currentRevision else { return }
            self.watchOperation = nil
            switch result {
            case .failure:
                return
            case .success(let reply):
                if let error = reply.error {
                    if self.liveReadRecovery.recover(error.code) {
                        self.refreshProgress()
                        return
                    }
                    if self.liveReadRecovery.retry(error.code) {
                        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(150)) { [weak self] in
                            guard let self, self.watchGeneration.accepts(token) else { return }
                            self.startProgressWatch()
                        }
                    }
                    return
                }
                self.liveReadRecovery.reset()
                if reply.changed == true { self.refreshProgress() }
                else {
                    self.liveVersion = reply.dataVersion ?? version
                    DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(150)) { [weak self] in
                        guard let self, self.watchGeneration.accepts(token) else { return }
                        self.startProgressWatch()
                    }
                }
            }
        }
    }

    private func contentStack() -> UIStackView {
        let scroll = UIScrollView()
        scroll.translatesAutoresizingMaskIntoConstraints = false
        scroll.alwaysBounceVertical = true
        scroll.keyboardDismissMode = .interactive
        view.addSubview(scroll)
        let stack = UIStackView()
        stack.axis = .vertical
        stack.spacing = 20
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)
        let bottomAnchor = attachComposerBar(defaultBottom: view.keyboardLayoutGuide.topAnchor)
        NSLayoutConstraint.activate([
            scroll.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            scroll.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor),
            scroll.bottomAnchor.constraint(equalTo: bottomAnchor),
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 16),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -20),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 20),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -20),
            stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -40)
        ])
        contentScroll = scroll
        return stack
    }

    private var activeScrollView: UIScrollView? {
        contentScroll ?? viewTreeHost?.primaryVerticalScrollView ?? table ?? collectionGrid?.collectionView ?? sortableTable?.tableView
    }

    private func isScrollNearBottom(_ scroll: UIScrollView, threshold: CGFloat = 64) -> Bool {
        MobileComposerScrollPolicy.isNearBottom(
            contentOffsetY: scroll.contentOffset.y,
            contentHeight: scroll.contentSize.height,
            viewportHeight: scroll.bounds.height,
            topInset: scroll.adjustedContentInset.top,
            bottomInset: scroll.adjustedContentInset.bottom,
            threshold: threshold
        )
    }

    /// Pins a chat that was at its newest message when another screen covered it.
    private func returnComposerToBottomIfNeeded() {
        guard composerReturnsToBottom else { return }
        composerReturnsToBottom = false
        attachComposerScrollObserverIfNeeded()
        scrollContentToBottom(animated: false)
    }

    private func shouldAutoScrollOnRefresh(_ composer: MobileComposer?) -> Bool {
        guard composer?.autoScroll == true else {
            composerAutoScrollPending = false
            return false
        }
        if hasNewScrollTarget {
            yieldAutoScrollToScrollTarget()
            return false
        }
        if composerAutoScrollPending {
            composerAutoScrollPending = false
            didInitialAutoScroll = true
            return true
        }
        if !didInitialAutoScroll {
            didInitialAutoScroll = true
            return true
        }
        guard let scroll = activeScrollView else { return false }
        let userScrolling = scroll.isTracking || scroll.isDragging || scroll.isDecelerating
        return !userScrolling && isScrollNearBottom(scroll)
    }

    // A refresh may open a new runtime instance. Check the retained bar even
    // when hidden, before adopting the new model or closing its predecessor.
    private func acceptsComposer(_ composer: MobileComposer?) -> Bool {
        let original = composerBar?.draftKey ?? screen.composer?.draftKey ?? ""
        let persisted = screen.composer?.persistDraft == true
        guard original == (composer?.draftKey ?? ""), persisted == (composer?.persistDraft == true) else {
            refuseComposerRefresh()
            return false
        }
        return true
    }

    private func refuseComposerRefresh(_ reason: String? = nil) {
        let message = reason ?? "The message destination changed. Reopen this screen before sending."
        composerRefreshRefused = true
        composerBar?.setBusy(true)
        composerBar?.cancelImagePaste()
        composerBar?.stopDictationIfActive()
        composerBar?.dismissActiveTrigger()
        hideComposerTriggerUI()
        readFailed = true
        status.text = message
        sortableTable?.sizeFooter()
        if screen.list != nil { listReadFailed(message); return }
        if screen.view != nil {
            navigationItem.prompt = message
            if screen.theme?.fullBleed == true, host.active, viewIfLoaded?.window != nil, presentedViewController == nil {
                showFailure(MobileFailure(code: "conflict", message: message, fields: nil))
                return
            }
        }
        announceFailure(message)
    }

    private func syncComposer(_ composer: MobileComposer?) {
        composerRefreshRefused = false
        screen.composer = composer
        guard let bar = composerBar else { return }
        if let composer {
            bar.isHidden = false
            bar.update(composer)
            bar.setBusy(busy)
            attachComposerScrollObserverIfNeeded()
        } else {
            bar.isHidden = true
            bar.endEditing(true)
            bar.setUnavailable()
            hideComposerTriggerUI()
        }
        if let scroll = activeScrollView {
            applyComposerScrollInsets(to: scroll, keyboardOverlap: currentKeyboardOverlap)
            if !bar.isHidden {
                lastObservedComposerScroll = scroll
                if scroll.bounds.height > 0 {
                    lastComposerScrollHeight = scroll.bounds.height
                }
                lastComposerScrollBottomInset = scroll.adjustedContentInset.bottom
            }
        }
    }

    private func attachComposerScrollObserverIfNeeded() {
        guard composerBar != nil, let scroll = activeScrollView as? MobileScrollView else { return }
        scroll.onBoundsHeightChange = { [weak self, weak scroll] oldHeight, _ in
            guard let self, let scroll, self.activeScrollView === scroll else { return }
            self.syncComposerScrollViewportIfNeeded(scroll, previousHeight: oldHeight)
        }
        scroll.onLayout = { [weak self, weak scroll] in
            guard let self, let scroll, self.activeScrollView === scroll else { return }
            self.followComposerBottom(scroll)
        }
    }

    /// Keeps an opening screen at its newest content while the content gets its
    /// size. It ends when the reader scrolls: by a drag, or by a move up that no
    /// size change explains, such as VoiceOver or a tap on the status bar.
    private func followComposerBottom(_ scroll: UIScrollView) {
        guard composerFollowsBottom, screen.composer?.autoScroll == true,
              scroll.bounds.height > 0, scroll.contentSize.height > 0 else { return }
        if scroll.isDragging || scroll.isDecelerating {
            composerFollowsBottom = false
            return
        }
        guard !scroll.isTracking else { return }
        let current = ComposerFollowedLayout(scroll)
        if let last = composerFollowed, last.scroll === scroll, last.topInset == current.topInset,
           current.offsetY < last.offsetY - 0.5, !isScrollNearBottom(scroll, threshold: 1) {
            composerFollowsBottom = false
            return
        }
        if let last = composerFollowed, last.sameSizes(as: current) {
            composerFollowed = current
            return
        }
        guard !composerSmoothScrollPending || composerIsFillingIn(scroll) else { return }
        didInitialAutoScroll = true
        pinComposerScroll(scroll, animated: false)
    }

    private func syncComposerScrollViewportIfNeeded(
        _ scroll: UIScrollView,
        previousHeight: CGFloat? = nil,
        allowPin: Bool = true
    ) {
        guard let bar = composerBar, !bar.isHidden else { return }
        let sameScroll = lastObservedComposerScroll === scroll
        let oldHeight: CGFloat
        let oldBottomInset: CGFloat
        if sameScroll && lastComposerScrollHeight > 0 {
            oldHeight = lastComposerScrollHeight
            oldBottomInset = lastComposerScrollBottomInset
        } else {
            oldHeight = previousHeight ?? 0
            oldBottomInset = scroll.adjustedContentInset.bottom
        }

        let currentHeight = scroll.bounds.height
        lastObservedComposerScroll = scroll
        if currentHeight > 0 {
            lastComposerScrollHeight = currentHeight
        }

        applyComposerScrollInsets(to: scroll, keyboardOverlap: currentKeyboardOverlap)
        let newBottomInset = scroll.adjustedContentInset.bottom
        lastComposerScrollBottomInset = newBottomInset

        let insetDelta = newBottomInset - oldBottomInset
        let hasHeightTransition = currentHeight > 0 && oldHeight > 0
        let hasInsetTransition = abs(insetDelta) >= 0.5 && (sameScroll || previousHeight != nil || abs(insetDelta) > MobileComposerScrollPolicy.breathingRoom + 0.5)
        guard hasHeightTransition || hasInsetTransition else { return }
        let userScrolling = scroll.isTracking || scroll.isDragging || scroll.isDecelerating
        guard !userScrolling else { return }

        let topInset = scroll.adjustedContentInset.top
        let contentHeight = scroll.contentSize.height

        if allowPin {
            let targetY: CGFloat?
            if hasHeightTransition && abs(insetDelta) < 0.5 {
                targetY = MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(
                    oldViewportHeight: oldHeight,
                    newViewportHeight: currentHeight,
                    contentHeight: contentHeight,
                    contentOffsetY: scroll.contentOffset.y,
                    topInset: topInset,
                    bottomInset: newBottomInset
                )
            } else {
                let baselineHeight = oldHeight > 0 ? oldHeight : currentHeight
                let oldVisible = baselineHeight - oldBottomInset
                let newVisible = currentHeight - newBottomInset
                if newVisible < oldVisible - 0.5,
                   MobileComposerScrollPolicy.isNearBottom(
                       contentOffsetY: scroll.contentOffset.y,
                       contentHeight: contentHeight,
                       viewportHeight: baselineHeight,
                       topInset: topInset,
                       bottomInset: oldBottomInset
                   ) {
                    targetY = MobileComposerScrollPolicy.pinnedContentOffsetY(
                        contentHeight: contentHeight,
                        viewportHeight: currentHeight,
                        topInset: topInset,
                        bottomInset: newBottomInset
                    )
                } else {
                    targetY = nil
                }
            }
            if let targetY {
                scroll.contentOffset = CGPoint(x: scroll.contentOffset.x, y: targetY)
                return
            }
        }

        let maxY = MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: contentHeight,
            viewportHeight: currentHeight,
            topInset: topInset,
            bottomInset: newBottomInset
        )
        if scroll.contentOffset.y > maxY + 0.5 {
            scroll.contentOffset = CGPoint(x: scroll.contentOffset.x, y: maxY)
        }
    }

    private func observeComposerKeyboardIfNeeded() {
        guard keyboardObservers.isEmpty else { return }
        let center = NotificationCenter.default
        let changeObserver = center.addObserver(
            forName: UIResponder.keyboardWillChangeFrameNotification,
            object: nil,
            queue: .main
        ) { [weak self] notification in
            self?.handleKeyboardNotification(notification, hiding: false)
        }
        let hideObserver = center.addObserver(
            forName: UIResponder.keyboardWillHideNotification,
            object: nil,
            queue: .main
        ) { [weak self] notification in
            self?.handleKeyboardNotification(notification, hiding: true)
        }
        keyboardObservers = [changeObserver, hideObserver]
    }

    private func applyComposerScrollInsets(to scroll: UIScrollView, keyboardOverlap: CGFloat) {
        if trackedScrollView !== scroll {
            trackedScrollView = scroll
            baseScrollBottomInset = scroll.contentInset.bottom
        }
        let base = baseScrollBottomInset ?? 0
        guard let bar = composerBar, !bar.isHidden else {
            scroll.contentInset.bottom = base
            scroll.verticalScrollIndicatorInsets.bottom = base
            return
        }
        let scrollFrameInView = scroll.convert(scroll.bounds, to: view)
        let composerOverlap: CGFloat
        let uncompensatedKeyboard: CGFloat
        if view.window != nil && bar.frame.maxY > 0 {
            if scrollFrameInView.maxY <= bar.frame.minY + 1 {
                composerOverlap = 0
                uncompensatedKeyboard = 0
            } else {
                composerOverlap = max(0, scrollFrameInView.maxY - bar.frame.minY)
                let keyboardTopInView = view.bounds.maxY - keyboardOverlap
                uncompensatedKeyboard = max(0, bar.frame.maxY - keyboardTopInView)
            }
        } else {
            composerOverlap = 0
            uncompensatedKeyboard = keyboardOverlap
        }
        let policyInset = MobileComposerScrollPolicy.bottomInset(
            composerHeight: composerOverlap,
            keyboardOverlap: uncompensatedKeyboard,
            safeAreaBottom: uncompensatedKeyboard > 0 ? view.safeAreaInsets.bottom : 0
        )
        let extra = max(policyInset, MobileComposerScrollPolicy.breathingRoom)
        let targetBottom = base + extra
        scroll.contentInset.bottom = targetBottom
        scroll.verticalScrollIndicatorInsets.bottom = targetBottom
    }

    func handleKeyboardNotification(_ notification: Notification, hiding: Bool) {
        guard let bar = composerBar, !bar.isHidden, let scroll = activeScrollView else { return }
        if trackedScrollView !== scroll {
            trackedScrollView = scroll
            baseScrollBottomInset = scroll.contentInset.bottom
        }
        let info = notification.userInfo ?? [:]
        let duration = (info[UIResponder.keyboardAnimationDurationUserInfoKey] as? NSNumber)?.doubleValue ?? 0.25
        let curveRaw = (info[UIResponder.keyboardAnimationCurveUserInfoKey] as? NSNumber)?.uintValue ?? 7
        let keyboardOverlap: CGFloat
        if hiding {
            keyboardOverlap = 0
        } else if let endFrame = (info[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue {
            let localEnd = view.window != nil ? view.convert(endFrame, from: nil) : endFrame
            keyboardOverlap = max(0, view.bounds.maxY - localEnd.minY)
        } else {
            keyboardOverlap = 0
        }
        currentKeyboardOverlap = keyboardOverlap
        let heightBeforeLayout = scroll.bounds.height > 0 ? scroll.bounds.height : nil
        let apply = {
            self.view.layoutIfNeeded()
            scroll.layoutIfNeeded()
            self.syncComposerScrollViewportIfNeeded(
                scroll,
                previousHeight: heightBeforeLayout,
                allowPin: !hiding
            )
        }
        if duration > 0 {
            let options = UIView.AnimationOptions(rawValue: curveRaw << 16).union(.beginFromCurrentState)
            UIView.animate(withDuration: duration, delay: 0, options: options, animations: apply)
        } else {
            apply()
        }
    }

    func handleComposerHeightChange() {
        guard let bar = composerBar, !bar.isHidden, let scroll = activeScrollView else { return }
        let heightBeforeLayout = scroll.bounds.height > 0 ? scroll.bounds.height : nil
        view.layoutIfNeeded()
        scroll.layoutIfNeeded()
        syncComposerScrollViewportIfNeeded(
            scroll,
            previousHeight: heightBeforeLayout,
            allowPin: true
        )
    }

    private func attachComposerBar(defaultBottom: NSLayoutYAxisAnchor) -> NSLayoutYAxisAnchor {
        guard let composer = screen.composer else { return defaultBottom }
        observeComposerKeyboardIfNeeded()
        if let existing = composerBar, existing.superview === view {
            existing.isHidden = false
            existing.update(composer)
            existing.setBusy(busy)
            return existing.topAnchor
        }
        let bar = MobileComposerBar(composer, protected: protectionReturnRoute != nil)
        bar.applyTheme(screen.theme)
        bar.translatesAutoresizingMaskIntoConstraints = false
        bar.onSend = { [weak self, weak bar] text in
            guard let self, self.composerBar === bar else { return }
            self.sendComposerText(text)
        }
        bar.onAction = { [weak self, weak bar] actionID in
            self?.perform(actionID, popoverAnchor: .view(bar?.takeActionAnchorView() ?? bar))
        }
        bar.onMenuAction = { [weak self, weak bar] actionID, values in
            self?.performViewAction(actionID, extraValues: values, popoverAnchor: .view(bar?.takeActionAnchorView() ?? bar))
        }
        bar.onImagePaste = { [weak self, weak bar] action, values in
            guard let self, let bar, self.composerBar === bar, self.canAcceptComposerImagePaste,
                  let pasteToken = bar.pendingPasteToken else {
                bar?.cancelImagePaste()
                return
            }
            self.perform(action, extraValues: values, composerImagePasteToken: pasteToken) { [weak bar] accepted in
                if !accepted { bar?.cancelImagePaste(token: pasteToken) }
            }
        }
        bar.onDictationStatus = { [weak self] message in
            guard let self, !message.isEmpty else { return }
            if self.screen.form == nil { self.status.text = message }
            if self.status.superview == nil { self.showAnnouncementToast(message) }
            UIAccessibility.post(notification: .announcement, argument: message)
        }
        bar.onHeaderAction = { [weak self] actionID, values in
            self?.performViewAction(actionID, extraValues: values)
        }
        bar.onHeaderDestination = { [weak self] destination in
            self?.openDestination(destination)
        }
        bar.onTriggerAction = { [weak self] actionID, values in
            self?.performViewAction(actionID, extraValues: values)
        }
        bar.onTriggerQuery = { [weak self] actionID, values in
            self?.performComposerTriggerQuery(actionID, extraValues: values)
        }
        bar.onTriggerPopoverUpdate = { [weak self] match, items in
            self?.updateComposerTriggerPopover(match: match, items: items)
        }
        bar.onTriggerSheetRequest = { [weak self] match, items in
            self?.presentComposerTriggerSheet(match: match, items: items)
        }
        bar.onTriggerSheetUpdate = { [weak self] triggers in
            guard let self, let sheet = self.activeTriggerSheet else { return }
            guard let trigger = triggers.first(where: { $0.prefix == sheet.triggerPrefix && $0.resolvedPresentation == "sheet" }) else {
                self.hideComposerTriggerUI()
                return
            }
            sheet.update(trigger: trigger, items: trigger.items ?? [])
        }
        if composer.persistDraft == true {
            bar.onDraftChange = { [weak self] text in self?.composerDraft.changed(text) }
            bar.onDraftLeave = { [weak self] in self?.composerDraft.flush() }
        }
        bar.onHeightChange = { [weak self] in
            self?.handleComposerHeightChange()
        }
        bar.setBusy(busy)
        view.addSubview(bar)
        NSLayoutConstraint.activate([
            bar.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            bar.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            bar.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor)
        ])
        composerBar = bar
        return bar.topAnchor
    }

    var canAcceptComposerImagePaste: Bool {
        host.active && !host.privacyShielded && !ownerClosed && !privacyRevoked && !hasUncertainEditor && !composerRefreshRefused
            && liveVisible && composerBar?.window != nil && instance != nil
            && (navigationController == nil || navigationController?.topViewController === self)
    }

    func takeComposerImagePaste(token: Int? = nil) -> MobileComposerImagePaste? {
        guard let token, canAcceptComposerImagePaste else { return nil }
        return composerBar?.takeImagePaste(token: token)
    }

    private func hideComposerTriggerUI() {
        composerTriggerTray?.isHidden = true
        if let sheet = activeTriggerSheet {
            activeTriggerSheet = nil
            sheet.dismiss(animated: false)
        }
    }

    private func performComposerTriggerQuery(_ action: String, extraValues: [String: String]) {
        guard !navigationBlocked, !listLoading, !composerRefreshRefused else { return }
        if let presented = presentedViewController, presented !== activeTriggerSheet { return }
        perform(action, extraValues: extraValues, allowDuringTriggerSheet: true)
    }

    private func updateComposerTriggerPopover(match: MobileComposerTriggerEngine.Match?, items: [MobileComposerTriggerItem]) {
        guard let bar = composerBar, !bar.isHidden, let match, !items.isEmpty else {
            composerTriggerTray?.isHidden = true
            return
        }
        let tray: MobileComposerTriggerTray
        if let existing = composerTriggerTray, existing.superview === view {
            tray = existing
        } else {
            tray = MobileComposerTriggerTray()
            tray.translatesAutoresizingMaskIntoConstraints = false
            tray.onSelect = { [weak self] item in
                self?.composerBar?.selectTriggerItem(item)
            }
            view.addSubview(tray)
            NSLayoutConstraint.activate([
                tray.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 12),
                tray.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -12),
                tray.bottomAnchor.constraint(equalTo: bar.topAnchor, constant: -6)
            ])
            composerTriggerTray = tray
        }
        tray.applyTheme(screen.theme)
        tray.update(trigger: match.trigger, items: items)
        tray.isHidden = false
        view.bringSubviewToFront(tray)
    }

    private func presentComposerTriggerSheet(match: MobileComposerTriggerEngine.Match, items: [MobileComposerTriggerItem]) {
        composerTriggerTray?.isHidden = true
        if let existing = activeTriggerSheet {
            existing.update(trigger: match.trigger, items: match.trigger.items ?? [])
            return
        }
        guard presentedViewController == nil else { return }
        let sheet = MobileComposerTriggerSheetController(
            trigger: match.trigger,
            initialQuery: match.query,
            theme: screen.theme,
            localization: screen.localization
        )
        sheet.onQueryChange = { [weak self] query in
            self?.composerBar?.dispatchTriggerQuery(trigger: match.trigger, query: query)
        }
        sheet.onSelect = { [weak self] item in
            guard let self else { return }
            let finishSelect = {
                self.activeTriggerSheet = nil
                self.composerBar?.selectTriggerItem(item, explicitMatch: match)
            }
            if sheet.presentingViewController != nil {
                sheet.dismiss(animated: true, completion: finishSelect)
            } else {
                finishSelect()
            }
        }
        sheet.onCancel = { [weak self] in
            self?.activeTriggerSheet = nil
            self?.composerBar?.dismissActiveTrigger()
        }
        activeTriggerSheet = sheet
        sheet.modalPresentationStyle = .pageSheet
        if #available(iOS 15.0, *), let detents = sheet.sheetPresentationController {
            detents.detents = [.medium(), .large()]
            detents.prefersGrabberVisible = true
        }
        if view.window != nil {
            present(sheet, animated: true)
        }
    }

    private func sendComposerText(_ text: String) {
        guard !navigationBlocked, !busy, !composerRefreshRefused, let composer = screen.composer, composer.disabled != true,
              let bar = composerBar, !bar.isHidden, bar.draftKey == (composer.draftKey ?? "") else { return }
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty || composer.allowEmpty == true else { return }
        let sentEdit = bar.editID
        let sentRevision = bar.editRevision
        let valueKey = composer.valueKey?.isEmpty == false ? composer.valueKey! : "body"
        composerDraft.flush()
        bar.setSending(true)
        perform(composer.action, extraValues: [valueKey: trimmed, "_gfw_composer_edit": sentEdit ?? ""]) { [weak self, weak bar] succeeded in
            guard let self, let bar, self.composerBar === bar else { return }
            bar.setSending(false)
            if succeeded, bar.editRevision == sentRevision {
                bar.finishSend(of: sentEdit)
                if sentEdit == nil, composer.persistDraft == true {
                    self.composerDraft.changed("")
                    self.composerDraft.flush()
                }
                if sentEdit == nil, self.screen.composer?.autoScroll == true {
                    self.composerAutoScrollPending = true
                }
            }
        }
    }

    private func scrollContentToBottom(animated: Bool) {
        guard let scroll = activeScrollView else { return }
        if animated { composerSmoothScrollPending = true }
        DispatchQueue.main.async { [weak self, weak scroll] in
            guard let self else { return }
            guard let scroll else {
                self.composerSmoothScrollPending = false
                return
            }
            self.view.layoutIfNeeded()
            scroll.layoutIfNeeded()
            self.pinComposerScroll(scroll, animated: animated)
            self.composerSmoothScrollPending = false
        }
    }

    private func pinComposerScroll(_ scroll: UIScrollView, animated: Bool) {
        applyComposerScrollInsets(to: scroll, keyboardOverlap: currentKeyboardOverlap)
        lastObservedComposerScroll = scroll
        if scroll.bounds.height > 0 {
            lastComposerScrollHeight = scroll.bounds.height
        }
        lastComposerScrollBottomInset = scroll.adjustedContentInset.bottom
        let smooth = animated && !composerIsFillingIn(scroll)
        scroll.setContentOffset(CGPoint(x: 0, y: composerBottomOffset(scroll)), animated: smooth)
        composerFollowed = ComposerFollowedLayout(scroll)
    }

    private func composerBottomOffset(_ scroll: UIScrollView) -> CGFloat {
        MobileComposerScrollPolicy.pinnedContentOffsetY(
            contentHeight: scroll.contentSize.height,
            viewportHeight: scroll.bounds.height,
            topInset: scroll.adjustedContentInset.top,
            bottomInset: scroll.adjustedContentInset.bottom
        )
    }

    /// Whether the content is still arriving on an opening screen: before the
    /// push ends, or more than half a page at once, as when it replaces a loading
    /// state. A smooth scroll would run past it.
    private func composerIsFillingIn(_ scroll: UIScrollView) -> Bool {
        guard composerFollowsBottom else { return false }
        if !liveVisible || composerBottomOffset(scroll) - scroll.contentOffset.y > scroll.bounds.height { return true }
        guard let last = composerFollowed, last.scroll === scroll else { return false }
        return scroll.contentSize.height - last.contentHeight > scroll.bounds.height / 2
    }

    private func addImages(to stack: UIStackView, includeComponents: Bool = true) {
        if includeComponents {
            addComponents(to: stack)
        }
        addVideo(to: stack)
        let gallery = MobileImageGallery()
        gallery.compact = screen.form?.style == "document"
        gallery.open = { [weak self] destination in self?.openDestination(destination) }
        gallery.update(screen.images ?? [])
        stack.addArrangedSubview(gallery)
        imageGallery = gallery
        let attachments = MobileAttachmentList()
        attachments.open = { [weak self] destination in self?.openDestination(destination) }
        attachments.update(screen.attachments ?? [])
        stack.addArrangedSubview(attachments)
        attachmentList = attachments
    }

    private func makeVideoPlayerView() -> MobileVideoPlayerView {
        let playerView = MobileVideoPlayerView(
            appDataDirectory: host.appDataDirectory,
            playbackBackend: host.makeVideoBackend?()
        )
        playerView.attach(to: self)
        playerView.setForegroundPlayCheck { [weak self, weak playerView] in
            guard let self, let playerView else { return false }
            guard self.host.active else { return false }
            if let scene = self.viewIfLoaded?.window?.windowScene, scene.activationState == .background {
                return false
            }
            if playerView.isPresentingFullScreen {
                return playerView.playerViewController.viewIfLoaded?.window != nil || self.viewIfLoaded?.window != nil
            }
            return self.liveVisible && self.viewIfLoaded?.window != nil && self.presentedViewController == nil
        }
        playerView.setVisibilityCheck { [weak self] in
            guard let self else { return false }
            if let scene = self.viewIfLoaded?.window?.windowScene, scene.activationState == .background {
                return false
            }
            return self.host.active && self.liveVisible && self.viewIfLoaded?.window != nil &&
                (self.navigationController == nil || self.navigationController?.topViewController === self)
        }
        playerView.update(screen.video)
        videoPlayerView = playerView
        if host.active, liveVisible, viewIfLoaded?.window != nil,
           navigationController == nil || navigationController?.topViewController === self {
            playerView.resume()
        }
        return playerView
    }

    private func makePaddedVideoContainer() -> UIView {
        let wrapper = UIStackView(arrangedSubviews: [makeVideoPlayerView()])
        wrapper.axis = .vertical
        wrapper.isLayoutMarginsRelativeArrangement = true
        wrapper.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 12, leading: 20, bottom: 12, trailing: 20)
        wrapper.isHidden = screen.video == nil
        videoContainer = wrapper
        return wrapper
    }

    private func addVideo(to stack: UIStackView) {
        stack.addArrangedSubview(makeVideoPlayerView())
    }

    private func updateScreenVideo(_ model: MobileVideoPlayer?) {
        videoPlayerView?.update(model)
        videoContainer?.isHidden = model == nil
    }

    private func addComponents(to stack: UIStackView) {
        let components = MobileComponentViews(compact: screen.form?.style == "document")
        components.open = { [weak self, weak components] event in
            guard let self, let components, self.liveVisible, self.view.window != nil,
                  components.contains(event) else { return }
            if let action = event.action {
                self.perform(action)
                return
            }
            guard let destination = event.destination else { return }
            self.openDestination(destination) { [weak self, weak components] in
                self?.liveVisible == true && components?.contains(event) == true
            }
        }
        components.reconcile(screen.components ?? [])
        stack.addArrangedSubview(components)
        componentViews = components
    }

    private func refreshComponents() {
        guard host.active, componentViews != nil, !busy, !hasUncertainEditor, !privacyRevoked else { return }
        let ticket = componentRefreshGeneration.begin()
        let origin = instance
        let route = screen.route
        let targetRevision = host.mutationRevision
        let applyModel: (MobileScreen?, String?) -> Void = { [weak self] model, version in
            guard let self, self.componentRefreshGeneration.accepts(ticket), self.instance == origin, self.screen.route == route else { return }
            guard let model, model.route == route, model.form == nil else { return }
            guard self.acceptsComposer(model.composer) else { return }
            if let version { self.liveVersion = version }
            let shouldAutoScroll = self.shouldAutoScrollOnRefresh(model.composer)
            self.renderedMutationRevision = targetRevision
            self.screen.title = model.title
            self.screen.prompt = model.prompt
            self.screen.actions = model.actions
            self.screen.text = model.text
            if let textLabel = self.textLabel {
                let text = model.text ?? ""
                textLabel.text = text
                textLabel.isHidden = text.isEmpty
            }
            self.screen.progress = model.progress
            self.progressView?.update(model.progress, animated: true)
            self.screen.video = model.video
            self.updateScreenVideo(model.video)
            self.screen.images = model.images
            self.imageGallery?.update(model.images ?? [])
            self.screen.attachments = model.attachments
            self.attachmentList?.update(model.attachments ?? [])
            self.syncComposer(model.composer)
            self.screen.components = model.components
            self.componentViews?.reconcile(model.components ?? [])
            self.screen.liveActivity = model.liveActivity
            self.adoptFreshTabs(from: model)
            self.applyChrome()
            if shouldAutoScroll {
                self.scrollContentToBottom(animated: true)
            }
        }
        let renderLegacy = { [weak self] in
            guard let self, self.componentRefreshGeneration.accepts(ticket), self.instance == origin, self.screen.route == route else { return }
            self.host.render(route, values: self.values) { result in
                guard case .success(let response) = result else { return }
                applyModel(response.screen, nil)
            }
        }
        if let origin {
            host.command(["kind": "render-screen", "instance": origin, "revision": bufferRevision, "values": values]) { [weak self] result in
                switch result {
                case .success(let reply) where reply.error == nil:
                    applyModel(reply.screen, reply.dataVersion)
                case .success(let reply) where reply.error?.code == "invalid_request" &&
                        reply.error?.message == "Unknown mobile command.":
                    renderLegacy()
                case .success(let reply) where reply.error?.code == "conflict":
                    guard let self, self.componentRefreshGeneration.accepts(ticket), self.instance == origin,
                          self.screen.route == route, self.composerBar != nil else { return }
                    self.refuseComposerRefresh(reply.error?.message)
                default:
                    break
                }
            }
        } else {
            renderLegacy()
        }
    }

    private func updateFilePreview(_ preview: MobileFilePreview?) {
        filePreviewHeader?.replaceArrangedSubviews(preview.map { [MobileFilePreviewHeader($0)] } ?? [])
        filePreviewHeader?.isHidden = preview == nil
        pdfPreview?.update(preview)
        let text = preview.flatMap { $0.text?.isEmpty == false ? MobileFilePreviewText($0) : nil }
        filePreviewText?.replaceArrangedSubviews(text.map { [$0] } ?? [])
        filePreviewText?.isHidden = text == nil
    }

    private func refreshImages() {
        guard host.active, imageGallery != nil || videoPlayerView != nil else { return }
        let ticket = mediaRefreshGeneration.begin()
        let origin = instance
        let route = screen.route
        pdfPreview?.suspend()
        func isCurrent(_ controller: NativeScreenController) -> Bool {
            controller.mediaRefreshGeneration.accepts(ticket) && controller.instance == origin &&
                controller.screen.route == route
        }
        let receive: (MobileScreen?) -> Void = { [weak self] model in
            guard let self, isCurrent(self) else { return }
            guard let model, model.route == route else {
                self.pdfPreview?.update(nil)
                self.pdfPreview?.resume()
                self.status.text = "Attachments could not be refreshed. Your text is still here."
                return
            }
            self.screen.progress = model.progress
            self.progressView?.update(model.progress, animated: true)
            self.screen.video = model.video
            self.updateScreenVideo(model.video)
            self.screen.images = model.images
            self.imageGallery?.update(model.images ?? [])
            self.screen.attachments = model.attachments
            self.attachmentList?.update(model.attachments ?? [])
            self.screen.components = model.components
            self.componentViews?.reconcile(model.components ?? [])
            self.screen.filePreview = model.filePreview
            self.updateFilePreview(model.filePreview)
            self.screen.liveActivity = model.liveActivity
            self.syncLiveActivity()
            self.adoptFreshTabs(from: model)
            self.pdfPreview?.resume()
            self.sizeListHeader()
        }
        let renderLegacy = { [weak self] in
            guard let self, isCurrent(self) else { return }
            self.host.render(route, values: self.values) { receive((try? $0.get())?.screen) }
        }
        if let origin {
            // Older runtimes check the editor revision before rejecting unknown commands.
            host.command(["kind": "render-media", "instance": origin, "revision": bufferRevision]) { [weak self] result in
                switch result {
                case .success(let reply) where reply.error == nil:
                    receive(reply.screen)
                case .success(let reply) where reply.error?.code == "conflict":
                    receive(nil)
                    if let self, isCurrent(self), self.composerBar != nil {
                        self.refuseComposerRefresh(reply.error?.message)
                    }
                case .success(let reply) where reply.error?.code == "invalid_request" &&
                        reply.error?.message == "Unknown mobile command.":
                    renderLegacy()
                default:
                    receive(nil)
                }
            }
        } else {
            renderLegacy()
        }
    }

    private func configureStatus() {
        status.font = .preferredFont(forTextStyle: .footnote)
        status.adjustsFontForContentSizeCategory = true
        status.numberOfLines = 0
        status.textColor = .secondaryLabel
        status.accessibilityIdentifier = "native.status"
        status.setContentHuggingPriority(.required, for: .vertical)
        status.setContentCompressionResistancePriority(.required, for: .vertical)
    }

    private var fieldValues: [String: String] {
        var result: [String: String] = [:]
        for field in fields where !field.isSecureText {
            let input = inputs[field.key]
            if field.disabled == true { result[field.key] = field.value }
            else if field.readOnly == true { result[field.key] = field.value }
            else if let typed = input as? MobileTypedControl { result[field.key] = typed.value }
            else if let slider = input as? MobileSliderControl { result[field.key] = slider.value }
            else if let text = input as? UITextField { result[field.key] = text.text ?? "" }
            else { result[field.key] = (input as? UITextView)?.text ?? field.value }
        }
        return result
    }

    private var values: [String: String] {
        var values = screen.list == nil ? secureStore.stripSecure(from: screen.values ?? [:]) : listQuery
        for (key, value) in fieldValues { values[key] = value }
        if let key = screen.list?.searchKey { values[key] = search?.searchBar.text ?? "" }
        if let definition = screen.list?.selection { values[definition.key] = selection.wire }
        if let definition = screen.table?.selection { values[definition.key] = tableState.wire }
        values.merge(actionValues) { _, new in new }
        return secureStore.stripSecure(from: values)
    }

    private typealias NumberSubmission = [String: (raw: String, canonical: String)]

    private func formSubmission(locale: Locale = .current) -> (values: [String: String], numbers: NumberSubmission) {
        var submitted = values
        var numbers: NumberSubmission = [:]
        for field in fields where field.disabled != true && field.readOnly != true && actionValues[field.key] == nil {
            guard let number = inputs[field.key] as? MobileNumberTextField, let raw = submitted[field.key] else { continue }
            let canonical = number.wireValue(locale: locale)
            if raw != canonical {
                numbers[field.key] = (raw, canonical)
                submitted[field.key] = canonical
            }
        }
        return (submitted, numbers)
    }

    func textField(_ textField: UITextField, shouldChangeCharactersIn range: NSRange, replacementString string: String) -> Bool {
        if let number = textField as? MobileNumberTextField, number.isReadOnly { return false }
        if let secure = textField as? MobileSecureInputField, secure.isReadOnly { return false }
        return true
    }

    func textFieldDidBeginEditing(_ textField: UITextField) {
        updatePlainTextFieldFocus(textField, focused: true)
    }

    func textFieldDidEndEditing(_ textField: UITextField) {
        updatePlainTextFieldFocus(textField, focused: false)
    }

    private func updatePlainTextFieldFocus(_ textField: UITextField, focused: Bool) {
        if textField is MobileNumberTextField || textField is MobileSecureInputField { return }
        guard let field = fields.first(where: { inputs[$0.key] === textField }) else { return }
        let documentField = screen.form?.style == "document" && field.style != "detail"
        let chrome = MobileFormChrome(theme: screen.theme)
        MobileFormChrome.applyFocusBorder(to: textField, focused: focused, chrome: chrome, documentField: documentField, traits: traitCollection)
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        guard let index = fields.firstIndex(where: { inputs[$0.key] === textField || (inputs[$0.key] as? MobileSecureTextControl)?.owns(textField) == true }) else { return false }
        if let next = fields.dropFirst(index + 1).first(where: { $0.disabled != true && inputs[$0.key]?.canBecomeFirstResponder == true }) { inputs[next.key]?.becomeFirstResponder() }
        else { textField.resignFirstResponder() }
        return false
    }

    func textViewDidChange(_ textView: UITextView) {
        (textView as? MobileMultilineTextView)?.updatePlaceholderVisibility()
        if screen.list != nil { queryChanged() } else { changed() }
        view.layoutIfNeeded()
        if let scroll = contentScroll, let selection = textView.selectedTextRange {
            let caret = textView.convert(textView.caretRect(for: selection.end), to: scroll)
            scroll.scrollRectToVisible(caret.insetBy(dx: 0, dy: -24), animated: false)
        }
    }

    @objc private func changed() {
        showFieldErrors([:])
        bufferRevision += 1
        if instance != nil {
            if screen.form?.draft != nil {
                status.text = dirty ? loc.text("unsaved_checkpointing", fallback: "Unsaved changes · checkpointing draft…") : screen.form?.status
            } else if !dirty {
                status.text = screen.form?.status
            }
            pendingCheckpoint?.cancel()
            let task = DispatchWorkItem { [weak self] in
                guard let self else { return }
                self.checkpointEditor { _ in }
            }
            pendingCheckpoint = task
            DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(250), execute: task)
            updateBack()
            return
        }
        if let draft = screen.form?.draft {
            if dirty {
                UserDefaults.standard.set(fieldValues, forKey: draft.key)
                status.text = draft.changed
            } else {
                UserDefaults.standard.removeObject(forKey: draft.key)
                status.text = screen.form?.status
            }
        }
        updateBack()
    }

    private func updateBack() {
        let requiresHiddenBack = hasUncertainEditor || (host.foreground.isActive && presentedViewController != nil)
        let protectedForm = protectionReturnRoute != nil && screen.form != nil
        let draft = screen.form?.draft
        let needsConfirmation = (protectedForm || draft != nil) && dirty
        let hideBack = needsConfirmation || requiresHiddenBack
        if navigationItem.hidesBackButton != hideBack { navigationItem.hidesBackButton = hideBack }
        if needsConfirmation || (requiresHiddenBack && draft != nil && !protectedForm) {
            let label = protectedForm ? "Back" : draft?.backLabel
            if leaveButton.title != label { leaveButton.title = label }
            let canLeave = !navigationBlocked
            if leaveButton.isEnabled != canLeave { leaveButton.isEnabled = canLeave }
            if navigationItem.leftBarButtonItem !== leaveButton { navigationItem.leftBarButtonItem = leaveButton }
        } else if (protectedForm || draft != nil) && navigationItem.leftBarButtonItem === leaveButton {
            navigationItem.leftBarButtonItem = nil
        }
        guard let navigation = navigationController, navigation.topViewController === self else { return }
        let lockBar = busy || host.foreground.isActive
        if navigation.navigationBar.isUserInteractionEnabled == lockBar {
            navigation.navigationBar.isUserInteractionEnabled = !lockBar
        }
        let preventPop = hideBack || lockBar
        navigation.interactivePopGestureRecognizer?.isEnabled = !preventPop
        #if compiler(>=6.2)
        if #available(iOS 26.0, macCatalyst 26.0, *) {
            navigation.interactiveContentPopGestureRecognizer?.isEnabled = !preventPop
        }
        #endif
        navigation.isModalInPresentation = preventPop
    }

    @objc private func close() {
        if protectionReturnRoute != nil {
            guard !navigationBlocked else { return }
            discardProtectedChanges { [weak self] safe in if safe { self?.dismissOrPopOnLeave() } }
            return
        }
        guard !navigationBlocked, let draft = screen.form?.draft else { return }
        let alert = UIAlertController(title: draft.title, message: draft.message, preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: draft.keepEditing, style: .cancel))
        alert.addAction(UIAlertAction(title: draft.keepDraft, style: .default) { [weak self] _ in self?.leave("keep") })
        alert.addAction(UIAlertAction(title: draft.discard, style: .destructive) { [weak self] _ in
            self?.leave("discard")
        })
        present(alert, animated: true)
    }

    private func discardProtectedChanges(_ completion: @escaping (Bool) -> Void) {
        let alert = UIAlertController(title: "Discard unsaved protected text?", message: "Protected drafts stay in memory and clear when Notes goes to the background.", preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: "Keep editing", style: .cancel) { _ in completion(false) })
        alert.addAction(UIAlertAction(title: "Discard changes", style: .destructive) { [weak self] _ in
            guard let self else { completion(false); return }
            self.send("leave", extra: ["choice": "discard"]) { result in
                guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor, editor.canLeave else { completion(false); return }
                self.editor = editor
                self.baseline = self.secureStore.stripSecure(from: editor.baseline)
                self.clearSecureFields()
                for (key, value) in editor.values { self.setFieldValue(value, key: key) }
                completion(true)
            }
        })
        present(alert, animated: true)
    }

    private func updateBusyIndicator(_ value: Bool) {
        guard value != busy else { return }
        busyGeneration += 1
        guard value else {
            busyIndicator?.removeFromSuperview()
            busyIndicator = nil
            return
        }
        let generation = busyGeneration
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.18) { [weak self] in
            guard let self, self.busy, self.busyGeneration == generation, !self.ownerClosed,
                  !self.privacyRevoked, self.host.active, self.viewIfLoaded?.window != nil,
                  self.presentedViewController == nil, !self.host.foreground.isActive else { return }
            let indicator = UIActivityIndicatorView(style: .medium)
            indicator.accessibilityIdentifier = "native.action.progress"
            indicator.accessibilityLabel = self.loc.text("working", fallback: "Working")
            indicator.isUserInteractionEnabled = false
            indicator.backgroundColor = .secondarySystemBackground
            indicator.layer.cornerRadius = 17
            indicator.translatesAutoresizingMaskIntoConstraints = false
            self.view.addSubview(indicator)
            NSLayoutConstraint.activate([
                indicator.centerXAnchor.constraint(equalTo: self.view.safeAreaLayoutGuide.centerXAnchor),
                indicator.topAnchor.constraint(equalTo: self.view.safeAreaLayoutGuide.topAnchor, constant: 6),
                indicator.widthAnchor.constraint(equalToConstant: 34),
                indicator.heightAnchor.constraint(equalToConstant: 34)
            ])
            self.busyIndicator = indicator
            indicator.startAnimating()
        }
    }

    private func setBusy(_ value: Bool) {
        updateBusyIndicator(value)
        busy = value
        configureInputs()
        table?.isUserInteractionEnabled = !value
        collectionGrid?.setBusy(value)
        sortableTable?.setBusy(value)
        if !composerRefreshRefused { composerBar?.setBusy(value) }
        search?.searchBar.isUserInteractionEnabled = !value
        loadMore?.isUserInteractionEnabled = !value && !listLoading
        updateBack()
        if !value {
            restoreReorderControlsIfNeeded()
            DispatchQueue.main.async { [weak self] in
                self?.startWatch()
                self?.startProgressWatch()
            }
        }
    }

    private func performViewAction(_ action: String, extraValues: [String: String] = [:], popoverAnchor: MobilePopoverAnchor? = nil) {
        let sentInput = viewTreeHost?.takeDispatchedTextInput() ?? composerBar?.takeDispatchedHeaderTextInput()
        let anchor = popoverAnchor ?? .view(viewTreeHost?.takeActionAnchorView() ?? composerBar?.takeActionAnchorView())
        if busy && screen.view != nil && screen.form == nil && !privacyRevoked && host.active &&
           !operationUnconfirmed && !host.foreground.isActive && presentedViewController == nil &&
           !listLoading && editor?.pending != true && editor?.unknown != true {
            if queuedViewActions.count < Self.maxQueuedViewActions {
                queuedViewActions.append(QueuedViewAction(action: action, extraValues: extraValues))
                queuedViewActions[queuedViewActions.count - 1].sentInput = sentInput
                queuedViewActions[queuedViewActions.count - 1].popoverAnchor = anchor
                sentInput?.markQueued()
            } else {
                sentInput?.reject()
                viewTreeHost?.actionRejected()
            }
            return
        }
        let next = QueuedViewAction(action: action, extraValues: extraValues, sentInput: sentInput, popoverAnchor: anchor)
        performQueued(next)
    }

    /// Runs a view action. One that cannot start or fails puts a dropped node back.
    private func performQueued(_ next: QueuedViewAction) {
        let input = next.sentInput
        perform(next.action, extraValues: next.extraValues, popoverAnchor: next.popoverAnchor) { [weak self] accepted in
            if !accepted { self?.viewTreeHost?.actionRejected() }
            if accepted {
                input?.accept()
            } else {
                input?.reject()
                self?.discardQueuedViewActions()
            }
        }
    }

    /// Forgets waiting view actions. Go never saw them, so a node dropped by one goes back.
    private func discardQueuedViewActions() {
        guard !queuedViewActions.isEmpty else { return }
        let dropped = queuedViewActions
        queuedViewActions.removeAll()
        for item in dropped { item.sentInput?.reject() }
        viewTreeHost?.actionRejected()
    }

    private func mountedComponentGroups() -> [MobileComponentViews] {
        var groups: [MobileComponentViews] = []
        if let components = componentViews, components.hasMountedComponents {
            groups.append(components)
        }
        if let slotted = viewTreeHost?.mountedComponentHosts {
            groups.append(contentsOf: slotted)
        }
        return groups
    }

    func perform(_ action: String, extraValues: [String: String] = [:], numberLocale: Locale = .current, allowDuringTriggerSheet: Bool = false, composerImagePasteToken: Int? = nil, popoverAnchor: MobilePopoverAnchor = .none, componentsFlushed: Bool = false, completion: ((Bool) -> Void)? = nil) {
        let modalBlocking = presentedViewController != nil && !(allowDuringTriggerSheet && presentedViewController === activeTriggerSheet)
        guard !navigationBlocked, !listLoading, !modalBlocking else { completion?(false); return }
        if composerRefreshRefused, screen.composer?.action == action { completion?(false); return }
        let commits = screen.actions?.first(where: { $0.id == action })?.commit == true || (screen.composer?.action == action && screen.composer?.disabled != true)
        if !componentsFlushed, commits {
            let groups = mountedComponentGroups()
            if !groups.isEmpty {
                let originInstance = instance
                let originGeneration = host.foregroundGeneration
                view.endEditing(true)
                setBusy(true)
                MobileComponentViews.flushAll(groups) { [weak self] ok in
                    guard let self else { completion?(false); return }
                    self.setBusy(false)
                    guard ok, !self.privacyRevoked, self.instance == originInstance,
                          self.host.foregroundGeneration == originGeneration,
                          !self.navigationBlocked, !self.listLoading else {
                        if !ok {
                            self.announceFailure("Could not save changes before continuing.")
                        }
                        completion?(false)
                        return
                    }
                    self.perform(action, extraValues: extraValues, numberLocale: numberLocale,
                                 allowDuringTriggerSheet: allowDuringTriggerSheet,
                                 composerImagePasteToken: composerImagePasteToken,
                                 popoverAnchor: popoverAnchor,
                                 componentsFlushed: true, completion: completion)
                }
                return
            }
        }
        let target = SubmissionTarget(action: action, parameters: extraValues.mapValues {
            Data(HMAC<SHA256>.authenticationCode(for: Data($0.utf8), using: parameterKey))
        })
        let current = inputRevision
        savedActions = savedActions.filter { $0.value.matches(current, for: $0.key) }
        if savedActions[target] != nil {
            let message = "This action was already saved."
            status.text = message
            announceFailure(message)
            completion?(false)
            return
        }
        MobileComponentExtensions.leftSinceAction = UIApplication.shared.applicationState == .background
        MobileComponentExtensions.lastActionID = ""
        cancelWatch()
        componentRefreshGeneration.cancel()
        composerAutoScrollPending = false
        viewLoading = false
        actionValues = extraValues
        pendingSearch?.cancel()
        revision += 1
        let actionGeneration = host.foregroundGeneration
        submission = Submission(target: target, revision: current, source: instance,
                                foregroundGeneration: actionGeneration, committing: commits,
                                imagePasteToken: composerImagePasteToken,
                                popoverAnchor: popoverAnchor)
        setBusy(true)
        let (submitted, numbers) = formSubmission(locale: numberLocale)
        let settlementNumbers = host.supportsDraftNumbers || commits ? numbers : [:]
        let secureSnapshot = secureStore.snapshotForAction()
        let submissionValues = secureStore.actionValues(merging: submitted, snapshot: secureSnapshot)
        if instance != nil {
            pendingCheckpoint?.cancel()
            let request = UUID().uuidString
            MobileComponentExtensions.lastActionID = request
            let fileGeneration = host.filePresentationGeneration
            let clipboardGeneration = host.foreground.clipboardGeneration
            send("action", extra: ["requestId": request, "action": action, "values": submissionValues], numbers: numbers) { [weak self] result in
                guard let self else { completion?(false); return }
                guard case .success(let reply) = result else {
                    self.complete(request, clipboardGeneration: clipboardGeneration, actionGeneration: actionGeneration,
                                  completion: completion, secureSnapshot: secureSnapshot, numbers: settlementNumbers, fileGeneration: fileGeneration)
                    return
                }
                if let error = reply.error, reply.response == nil {
                    self.editor = reply.editor ?? self.editor
                    self.setBusy(false)
                    self.actionValues = [:]
                    self.report(error, editor: reply.editor)
                    if !numbers.isEmpty { self.checkpointEditor { _ in } }
                    completion?(false)
                    return
                }
                if reply.acceptsSecureSubmission {
                    self.clearAcceptedSecureFields(secureSnapshot)
                }
                self.complete(request, clipboardGeneration: clipboardGeneration, actionGeneration: actionGeneration,
                              completion: completion, numbers: reply.editor?.pending == true ? numbers : settlementNumbers, fileGeneration: fileGeneration)
            }
            return
        }
        var legacyValues = submissionValues
        if let draftKey = screen.composer?.draftKey, !draftKey.isEmpty {
            legacyValues["_gfw_composer_draft"] = draftKey
        }
        host.dispatch(screen.route, action: action, values: legacyValues) { [weak self] result in
            guard let self else { completion?(false); return }
            self.setBusy(false)
            self.actionValues = [:]
            switch result {
            case .success(let response):
                completion?(true)
                self.clearAcceptedSecureFields(secureSnapshot)
                self.apply(response, actionGeneration: actionGeneration)
                if response.navigation == nil && response.presentation == nil && response.files == nil && response.service == nil {
                    self.host.mutationRevision += 1
                    if response.share == nil, response.screen == nil,
                       !self.queuedViewActions.isEmpty, self.screen.view != nil, self.screen.form == nil,
                       !self.navigationBlocked, !self.listLoading, self.presentedViewController == nil {
                        let next = self.queuedViewActions.removeFirst()
                        self.performQueued(next)
                        return
                    }
                    self.discardQueuedViewActions()
                    if self.screen.view != nil { self.refreshViewTree() }
                    else if self.screen.list != nil { self.refresh() }
                    else if self.screen.table != nil { self.refreshTable() }
                    else if self.screen.richText != nil { self.refreshRichText() }
                    else if self.screen.progress != nil { self.refreshProgress() }
                    else if self.componentViews != nil && self.screen.form == nil && self.screen.filePreview == nil { self.refreshComponents() }
                    else if self.screen.filePreview != nil || self.screen.video != nil { self.refreshImages() }
                } else {
                    self.discardQueuedViewActions()
                }
            case .failure(let error):
                completion?(false)
                self.discardQueuedViewActions()
                self.pendingFocusRowID = nil
                if self.screen.list != nil {
                    let anchor = self.listScrollAnchor()
                    self.showList()
                    self.restoreListScroll(anchor)
                }
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                self.showFailure(error)
            }
        }
    }

    private func send(_ kind: String, extra: [String: Any] = [:], numbers: NumberSubmission = [:],
                      exportInstance: String? = nil,
                      onRawReply: ((Result<MobileReply, Error>) -> Void)? = nil,
                      completion: @escaping (Result<MobileReply, Error>) -> Void) {
        // A published export can settle by instance ID after its editor is revoked.
        let settlementInstance = (kind == "file-result" || kind == "complete") ? exportInstance : nil
        guard let target = privacyRevoked ? settlementInstance : instance else { return }
        if kind != "checkpoint" { checkpointFence.invalidate() }
        var fields: [String: Any] = ["kind": kind, "instance": target, "revision": privacyRevoked ? 0 : bufferRevision]
        let statusOnly = privacyRevoked || (kind == "file-result" && settlementInstance != nil && protectionReturnRoute != nil)
        fields.merge(extra) { _, new in new }
        if statusOnly {
            fields.removeValue(forKey: "values")
        } else if fields["values"] == nil {
            fields["values"] = values
        }
        if !statusOnly && host.supportsDraftNumbers && !numbers.isEmpty {
            fields["draftNumbers"] = numbers.mapValues { $0.raw }
        }
        host.command(fields, afterPrivacyLock: privacyRevoked) { [weak self] result in
            onRawReply?(result)
            guard settlementInstance != nil || self?.privacyRevoked == false else { return }
            completion(result)
        }
    }

    private func dismissOrPopOnLeave() {
        if let nav = navigationController {
            if nav.viewControllers.first === self, nav.presentingViewController != nil {
                nav.dismiss(animated: true)
            } else {
                nav.popViewController(animated: true)
            }
        } else if presentingViewController != nil {
            dismiss(animated: true)
        }
    }

    private func leave(_ choice: String) {
        guard !navigationBlocked else { return }
        guard instance != nil else {
            clearSecureFields()
            if choice == "discard", let draft = screen.form?.draft { UserDefaults.standard.removeObject(forKey: draft.key) }
            dismissOrPopOnLeave()
            return
        }
        bufferRevision += 1
        let current = bufferRevision
        setBusy(true)
        checkpointDeferral.begin()
        send("leave", extra: ["choice": choice]) { [weak self] result in
            guard let self else { return }
            self.setBusy(false)
            guard case .success(let reply) = result, reply.error == nil, reply.revision == current,
                  current == self.bufferRevision, !self.navigationBlocked,
                  let editor = reply.editor, !editor.pending, !editor.unknown, editor.canLeave else {
                self.status.text = "The draft is not safe to leave yet. Wait for the save or checkpoint to finish."
                self.finishCheckpointDeferral()
                return
            }
            self.editor = editor
            self.clearSecureFields()
            self.finishCheckpointDeferral(discarded: true)
            self.dismissOrPopOnLeave()
        }
    }

    private func respond(_ presentationID: String, choice: String, selected: [String]) {
        guard let actionGeneration = submission?.foregroundGeneration else { return }
        pendingCheckpoint?.cancel()
        let request = UUID().uuidString
        let clipboardGeneration = host.foreground.clipboardGeneration
        let fileGeneration = host.filePresentationGeneration
        setBusy(true)
        let (submitted, numbers) = formSubmission()
        send("respond", extra: ["requestId": request, "presentationId": presentationID, "choice": choice, "selected": selected, "values": submitted], numbers: numbers) { [weak self] result in
            guard let self else { return }
            if case .success(let reply) = result, let error = reply.error, reply.response == nil {
                self.editor = reply.editor ?? self.editor
                if error.code == "validation" || error.code == "stale" {
                    self.host.foreground.reject(presentationID, message: self.failureMessage(error, editor: reply.editor))
                } else if error.code == "unknown" || error.code == "internal" || error.code == "pending" {
                    self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: presentationID, actionGeneration: actionGeneration,
                                  numbers: self.host.supportsDraftNumbers ? numbers : [:], fileGeneration: fileGeneration)
                } else {
                    self.finishForeground(presentationID) {
                        self.setBusy(false)
                        self.report(error, editor: reply.editor)
                    }
                }
                return
            }
            self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: presentationID, actionGeneration: actionGeneration,
                          numbers: self.host.supportsDraftNumbers ? numbers : [:], fileGeneration: fileGeneration)
        }
    }

    private func fileResult(_ identifier: String, result: MobileFileResult, streamed: Bool,
                            rejection: MobileFailure? = nil, exportInstance: String? = nil,
                            bookmarkRollback: MobileBookmarkRollbackGuard? = nil) {
        guard let actionGeneration = submission?.foregroundGeneration else {
            bookmarkRollback?.cancelBeforeSend()
            return
        }
        var result = result
        var activeRollback: MobileBookmarkRollbackGuard?
        if let bookmarkRollback {
            if privacyRevoked || ownerClosed || instance == nil {
                bookmarkRollback.cancelBeforeSend()
                return
            }
            if bookmarkRollback.beginSend() {
                activeRollback = bookmarkRollback
            } else {
                result = MobileFileResult(status: .cancelled)
            }
        }
        pendingCheckpoint?.cancel()
        let request = UUID().uuidString
        let clipboardGeneration = host.foreground.clipboardGeneration
        let fileGeneration = host.filePresentationGeneration
        if !privacyRevoked { setBusy(true) }
        let submitted: [String: String]
        let numbers: NumberSubmission
        if privacyRevoked {
            submitted = [:]
            numbers = [:]
        } else {
            (submitted, numbers) = formSubmission()
        }
        send("file-result", extra: ["requestId": request, "fileId": identifier, "fileResult": result.wire, "values": submitted],
             numbers: numbers, exportInstance: exportInstance,
             onRawReply: { rawReply in
            guard let activeRollback else { return }
            if case .success(let reply) = rawReply {
                if reply.error == nil {
                    activeRollback.commit()
                } else if reply.response == nil && reply.error?.code != "pending" {
                    activeRollback.rollbackAfterRejection()
                }
            }
        }) { reply in
            // A definite rejection can leave the task pending. Settle it with a new
            // cancellation, without repeating the completion or its continuation.
            if !self.privacyRevoked, streamed, result.status == .completed, case .success(let response) = reply,
               response.response == nil, let error = response.error,
               error.code == "validation" || error.code == "stale" {
                self.fileResult(identifier, result: MobileFileResult(status: .cancelled), streamed: true, rejection: error,
                                exportInstance: exportInstance)
                return
            }
            self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier, actionGeneration: actionGeneration,
                          numbers: self.host.supportsDraftNumbers ? numbers : [:], fileRejection: rejection,
                          fileGeneration: fileGeneration, exportInstance: exportInstance)
        }
    }

    private func serviceResult(_ identifier: String, result: MobileServiceResult, clipboardGeneration: Int?, commits: Bool) {
        guard let actionGeneration = submission?.foregroundGeneration else { return }
        pendingCheckpoint?.cancel()
        let request = UUID().uuidString
        let serviceRevision = result.status == "completed" ? bufferRevision : nil
        let fileGeneration = host.filePresentationGeneration
        setBusy(true)
        let (submitted, numbers) = formSubmission()
        send("service-result", extra: ["requestId": request, "serviceId": identifier, "serviceResult": result.wire, "values": submitted], numbers: numbers) { [weak self] _ in
            guard let self else { return }
            self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier, actionGeneration: actionGeneration,
                          serviceRevision: serviceRevision,
                          numbers: self.host.supportsDraftNumbers || commits ? numbers : [:], fileGeneration: fileGeneration)
        }
    }

    private func finishForeground(_ identifier: String?, restoreFocus: Bool = true, preserveFocus: Bool = false, completion: @escaping () -> Void) {
        guard let identifier else { completion(); return }
        host.foreground.finish(identifier, restoreFocus: restoreFocus, preserveFocus: preserveFocus, completion: completion)
    }

    /// The message, then each field error it does not repeat, in form order. A
    /// field goes by its label, never its key. `besideFields` leaves out errors
    /// that are visible at their field.
    private func failureMessage(_ error: MobileFailure, editor: MobileEditor?, besideFields: Bool = false) -> String {
        let errors = editor?.fields ?? error.fields ?? [:]
        let labels = Dictionary(fields.map { ($0.key, $0.label) }, uniquingKeysWith: { first, _ in first })
        var lines = error.message.isEmpty ? [] : [error.message]
        for key in fields.map(\.key) + errors.keys.filter({ labels[$0] == nil }).sorted() {
            guard let text = errors[key], !text.isEmpty, text != error.message, !(besideFields && showsFieldError(key)) else { continue }
            let label = labels[key] ?? ""
            let line = label.isEmpty ? text : "\(label): \(text)"
            if !lines.contains(line) { lines.append(line) }
        }
        return lines.joined(separator: "\n")
    }

    private func report(_ error: MobileFailure, editor: MobileEditor? = nil, afterCommit: Bool = false) {
        discardQueuedViewActions()
        // A node dropped at a new place goes back when its action is refused or fails.
        if !afterCommit { viewTreeHost?.actionRejected() }
        pendingFocusRowID = nil
        if error.outcomeUnknown { operationUnconfirmed = true }
        let prefix = afterCommit ? "Action saved. " : ""
        let message = prefix + failureMessage(error, editor: editor)
        showFieldErrors(editor?.fields ?? error.fields ?? [:])
        status.text = prefix + failureMessage(error, editor: editor, besideFields: true)
        if screen.list != nil {
            let anchor = listScrollAnchor()
            showList()
            restoreListScroll(anchor)
        }
        updateBack()
        if screen.form != nil || presentedViewController != nil {
            // VoiceOver reads an alert by itself.
            announceFailure(message)
        }
        if screen.form != nil {
            revealFormFailure()
        } else {
            showFailure(NSError(domain: "GoFastrMobile", code: 1, userInfo: [NSLocalizedDescriptionKey: message, "code": error.code, "fields": error.fields ?? [:]]))
        }
    }

    private func complete(_ request: String, clipboardGeneration: Int?, foregroundID: String? = nil, actionGeneration: Int,
                          serviceRevision: Int? = nil, completion: ((Bool) -> Void)? = nil,
                          secureSnapshot: [String: MobileSecureFieldStore.Entry]? = nil,
                          numbers: NumberSubmission = [:], remainingReads: Int = 1,
                          fileRejection: MobileFailure? = nil, fileGeneration: Int, exportInstance: String? = nil) {
        guard instance != nil || exportInstance != nil else { completion?(false); return }
        if !privacyRevoked { checkpointDeferral.begin() }
        var current = privacyRevoked ? [:] : values
        // Give Go both representations when the control still matches the submission.
        // A later edit remains raw so Go can retain the newer draft.
        let unchangedNumbers = numbers.filter { current[$0.key] == $0.value.raw }
        for (key, number) in unchangedNumbers {
            current[key] = number.canonical
        }
        send("complete", extra: ["requestId": request, "values": current], numbers: unchangedNumbers, exportInstance: exportInstance) { result in
            if self.privacyRevoked {
                self.finishForeground(foregroundID, restoreFocus: false) {}
                completion?(false)
                return
            }
            if self.ownerClosed {
                self.finishClosedForeground(foregroundID)
                completion?(false)
                return
            }
            guard case .success(let reply) = result else {
                self.finishCompletedForeground(foregroundID) {
                    self.setBusy(false)
                    self.actionValues = [:]
                    self.report(MobileFailure(code: "unknown", message: "The operation outcome is unconfirmed. It was not retried. Keep this draft and inspect saved items.", fields: nil))
                    completion?(false)
                }
                return
            }
            if reply.committed == true { self.submission?.confirmed = true }
            if reply.error?.code == "stale" || (reply.error == nil && reply.revision != self.bufferRevision) {
                guard remainingReads > 0 else {
                    self.finishCompletedForeground(foregroundID) {
                        self.setBusy(false)
                        self.actionValues = [:]
                        self.report(MobileFailure(code: "unknown", message: "The operation outcome could not be confirmed for this buffer. It was not retried. Keep this draft and inspect saved items.", fields: nil))
                        completion?(false)
                    }
                    return
                }
                self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: foregroundID, actionGeneration: actionGeneration,
                              serviceRevision: serviceRevision, completion: completion, secureSnapshot: secureSnapshot,
                              numbers: numbers, remainingReads: remainingReads - 1,
                              fileRejection: fileRejection, fileGeneration: fileGeneration, exportInstance: exportInstance)
                return
            }
            if let secureSnapshot, reply.acceptsSecureSubmission {
                self.clearAcceptedSecureFields(secureSnapshot)
            }
            self.editor = reply.editor
            if reply.error == nil { self.operationUnconfirmed = reply.editor?.unknown == true || reply.editor?.pending == true }
            let chained = reply.error == nil && (reply.response?.presentation != nil || reply.response?.files != nil || reply.response?.service != nil)
            let restoreFocus = !chained && reply.response?.navigation == nil && reply.response?.share == nil
            self.finishCompletedForeground(foregroundID, restoreFocus: restoreFocus, preserveFocus: chained) {
                self.setBusy(false)
                if !chained { self.actionValues = [:] }
                if reply.error == nil || reply.committed == true, let saved = reply.response?.saved {
                    self.screen.route = saved.route
                    if let key = saved.draftKey { self.screen.form?.draft?.key = key }
                }
                if let error = reply.error ?? fileRejection {
                    if let submitted = self.submission, submitted.confirmed {
                        self.submission = nil
                        self.rememberSavedSubmission(submitted)
                        if let editor = reply.editor { self.baseline = self.secureStore.stripSecure(from: editor.baseline) }
                        self.host.navigationChanged?()
                        self.report(error, editor: reply.editor, afterCommit: true)
                        completion?(true)
                        return
                    }
                    self.report(error, editor: reply.editor)
                    if !numbers.isEmpty { self.checkpointEditor { _ in } }
                    completion?(false)
                    return
                }
                guard let response = reply.response else { completion?(false); return }
                completion?(true)
                if let editor = reply.editor {
                    self.baseline = self.secureStore.stripSecure(from: editor.baseline)
                    if !chained && reply.revision == self.bufferRevision && !editor.pending && !editor.unknown
                        && (!editor.dirty || serviceRevision == self.bufferRevision) {
                        for (key, value) in editor.values {
                            self.setFieldValue(value, key: key)
                        }
                    }
                    self.status.text = editor.dirty ? self.screen.form?.draft?.changed : response.announcement
                }
                self.updateBack()
                self.host.navigationChanged?()
                DispatchQueue.main.async { MobileNotificationRouter.shared.flush() }
                let admittedAction = foregroundID == nil
                    && actionGeneration == self.host.foregroundGeneration
                    && self.host.active
                    && !self.host.privacyShielded
                    && !self.hasUncertainEditor
                    && self.liveVisible
                    && !self.privacyRevoked
                    && self.viewIfLoaded?.window != nil
                    && (self.navigationController == nil || self.navigationController?.topViewController === self)
                self.apply(response, request: request, effectIDs: reply.effectIds ?? [:], presentationID: reply.presentationId,
                           fileID: reply.fileId, serviceID: reply.serviceId, clipboardGeneration: clipboardGeneration, fileGeneration: fileGeneration,
                           admittedAction: admittedAction, actionGeneration: actionGeneration)
                if response.navigation == nil && response.presentation == nil && response.files == nil && response.service == nil {
                    self.host.mutationRevision += 1
                    if response.share == nil, response.screen == nil,
                       !self.queuedViewActions.isEmpty, self.screen.view != nil, self.screen.form == nil,
                       !self.navigationBlocked, !self.listLoading, self.presentedViewController == nil {
                        let next = self.queuedViewActions.removeFirst()
                        self.performQueued(next)
                        return
                    }
                    self.discardQueuedViewActions()
                    if self.screen.view != nil { self.refreshViewTree() }
                    else if self.screen.list != nil { self.refresh() }
                    else if self.screen.table != nil { self.refreshTable() }
                    else if self.screen.richText != nil { self.refreshRichText() }
                    else if self.screen.progress != nil { self.refreshProgress() }
                    else if self.componentViews != nil && self.screen.form == nil && self.screen.filePreview == nil { self.refreshComponents() }
                    else if self.screen.filePreview != nil || self.screen.video != nil { self.refreshImages() }
                } else {
                    self.discardQueuedViewActions()
                }
            }
        }
    }

    private func finishCompletedForeground(_ identifier: String?, restoreFocus: Bool = true, preserveFocus: Bool = false,
                                           completion: @escaping () -> Void) {
        finishForeground(identifier, restoreFocus: restoreFocus, preserveFocus: preserveFocus) {
            if self.ownerClosed {
                self.finishClosedForeground(nil)
                return
            }
            defer { self.finishCheckpointDeferral(discarded: self.privacyRevoked) }
            if !self.privacyRevoked { completion() }
        }
    }

    private func finishClosedForeground(_ identifier: String?) {
        // Complete may already have admitted a chained task on the Go instance.
        closeInstance()
        finishForeground(identifier, restoreFocus: false) {
            self.finishCheckpointDeferral(discarded: true)
        }
    }

    private func receipt(_ name: String, request: String, ids: [String: String], outcome: String, source: String? = nil) {
        guard !privacyRevoked, let target = source ?? instance, let identifier = ids[name], observedEffects.insert(identifier).inserted else { return }
        let capabilities = ["share": "share/v1", "haptic": "haptics/v1", "navigation": "navigation/v1", "announcement": "announcement/v1"]
        guard let capability = capabilities[name] else { return }
        // An effect receipt neither submits the current buffer nor invalidates a pending checkpoint.
        host.command(["kind": "ack", "instance": target, "requestId": request,
                      "receipt": ["id": identifier, "capability": capability, "status": outcome]]) { _ in }
    }

    private func rememberSavedSubmission(_ submitted: Submission) {
        guard instance == submitted.source, !ownerClosed, !privacyRevoked,
              submitted.revision.matches(inputRevision, for: submitted.target) else { return }
        savedActions[submitted.target] = submitted.revision
    }

    private func apply(_ response: MobileResponse, request: String = "", effectIDs: [String: String] = [:], presentationID: String? = nil,
                       fileID: String? = nil, serviceID: String? = nil, clipboardGeneration: Int? = nil, fileGeneration: Int? = nil,
                       admittedAction: Bool = false, actionGeneration: Int? = nil) {
        if let unsupported = response.unsupportedFailure(legacy: instance == nil || host.backend.command == nil) {
            report(unsupported)
            return
        }
        if [response.files != nil, response.presentation != nil, response.service != nil].filter({ $0 }).count > 1 {
            report(MobileFailure(code: "protocol", message: "Only one foreground task may be presented at a time.", fields: nil))
            return
        }
        if instance == nil, response.clearDraft == true, let draft = screen.form?.draft,
           submission == nil || submission?.revision == inputRevision {
            UserDefaults.standard.removeObject(forKey: draft.key)
            baseline = fieldValues
            updateBack()
        }
        if response.haptic == "success" { UINotificationFeedbackGenerator().notificationOccurred(.success) }
        if response.haptic == "selection" { UISelectionFeedbackGenerator().selectionChanged() }
        if response.haptic != nil { receipt("haptic", request: request, ids: effectIDs, outcome: "completed") }
        if let announcement = response.announcement {
            if screen.form == nil { status.text = announcement }
            if status.superview == nil { showAnnouncementToast(announcement) }
            UIAccessibility.post(notification: .announcement, argument: announcement)
            receipt("announcement", request: request, ids: effectIDs, outcome: "completed")
        }
        if let insert = response.composerInsert {
            composerBar?.insertFromResult(insert)
        }
        if response.saved != nil { submission?.confirmed = true }
        if let presentation = response.presentation {
            guard let presentationID, !presentationID.isEmpty else {
                report(MobileFailure(code: "protocol", message: "The presentation instance identity is missing. No response was sent.", fields: nil))
                return
            }
            setBusy(true)
            let anchor = submission?.popoverAnchor ?? .none
            if !host.foreground.show(presentation, identifier: presentationID, from: self, anchor: anchor, respond: { [weak self] choice, selected in
                self?.respond(presentationID, choice: choice, selected: selected)
            }) {
                setBusy(false)
                report(MobileFailure(code: "unsupported", message: "This presentation cannot be shown while another transient is active, or its kind is unsupported.", fields: nil))
            }
            return
        }
        if let files = response.files {
            guard let fileID, !fileID.isEmpty else {
                report(MobileFailure(code: "protocol", message: "The file task instance identity is missing. No result was sent.", fields: nil))
                return
            }
            if files.isBookmark && !host.supportsBookmarks {
                fileResult(fileID, result: MobileFileResult(status: .unsupported), streamed: false)
                return
            }
            if files.isFolderPick && !host.supportsFolderImport {
                fileResult(fileID, result: MobileFileResult(status: .unsupported), streamed: false)
                return
            }
            if files.isMediaPick && !host.supportsMediaPick {
                fileResult(fileID, result: MobileFileResult(status: .unsupported), streamed: false)
                return
            }
            if files.isFolderPick && !admittedAction {
                fileResult(fileID, result: MobileFileResult(status: .cancelled), streamed: true)
                return
            }
            if files.isStream || files.isBookmark, !host.active || fileGeneration != host.filePresentationGeneration || viewIfLoaded?.window == nil {
                fileResult(fileID, result: MobileFileResult(status: .cancelled), streamed: true)
                return
            }
            setBusy(true)
            let exportInstance = files.streamExport == nil ? nil : instance
            if !host.foreground.show(files, identifier: fileID, from: self, fileStreams: host.backend.fileStreams,
                                     bookmarkStore: host.bookmarkStore, bookmarksSupported: host.supportsBookmarks,
                                     mediaPickSupported: host.supportsMediaPick,
                                     folderImportSupported: host.supportsFolderImport,
                                     respond: { [weak self] result, rollback in
                guard let self else {
                    rollback?.cancelBeforeSend()
                    return
                }
                self.fileResult(fileID, result: result, streamed: files.isStream || files.isBookmark,
                                exportInstance: exportInstance, bookmarkRollback: rollback)
            }) {
                fileResult(fileID, result: MobileFileResult(status: .failed), streamed: files.isStream)
            }
            return
        }
        if let service = response.service {
            let pasteToken = submission?.imagePasteToken
            guard let serviceID, !serviceID.isEmpty, !host.foreground.isActive else {
                if let pasteToken { composerBar?.cancelImagePaste(token: pasteToken) }
                report(MobileFailure(code: "protocol", message: "This service is no longer active. It was not repeated.", fields: nil))
                return
            }
            guard observedServices.insert(serviceID).inserted else { return }
            let isImagePaste = service.id == MobileComposerImagePaste.id && service.clipboard?.operation == "read-files"
            if !isImagePaste, let pasteToken { composerBar?.cancelImagePaste(token: pasteToken) }
            if service.clipboard?.requiresForegroundAdmission == true,
               (!host.active || ownerClosed || host.foreground.clipboardGeneration != clipboardGeneration) {
                if isImagePaste { composerBar?.cancelImagePaste(token: pasteToken) }
                serviceResult(serviceID, result: MobileServiceResult(status: "cancelled"), clipboardGeneration: clipboardGeneration, commits: service.commit == true)
                return
            }
            cancelWatch()
            setBusy(true)
            let admittedClipboard = service.clipboard?.requiresForegroundAdmission == true && clipboardGeneration != nil
            if !host.foreground.show(service, identifier: serviceID, from: self, admittedAction: admittedAction || admittedClipboard, isForegroundActive: { [weak self] in
                guard let self, let actionGeneration else { return false }
                return self.host.active
                    && !self.host.privacyShielded
                    && !self.hasUncertainEditor
                    && self.host.foregroundGeneration == actionGeneration
                    && self.liveVisible
                    && !self.privacyRevoked
                    && self.viewIfLoaded?.window != nil
                    && (self.navigationController == nil || self.navigationController?.topViewController === self)
                    && UIApplication.shared.applicationState == .active
                    && self.isSceneForegroundActive
            }, allowAudioRouteSelection: host.supportsAudioRouteSelection, passkeysConfiguration: host.backend.passkeys,
               composerImagePasteToken: isImagePaste ? pasteToken : nil, openRoute: { [weak host] route in
                host?.openServiceRoute?(route) ?? false
            }, respond: { [weak self] result in
                guard let self else { return }
                if let actionGeneration, self.host.authenticatedReturn(serviceID, service: service, result: result, origin: actionGeneration) {
                    self.submission?.foregroundGeneration = self.host.foregroundGeneration
                }
                self.serviceResult(serviceID, result: result, clipboardGeneration: clipboardGeneration, commits: service.commit == true)
            }) {
                serviceResult(serviceID, result: MobileServiceResult(status: "failed", message: "Another foreground task is active."), clipboardGeneration: clipboardGeneration, commits: service.commit == true)
            }
            return
        }
        if let pasteToken = submission?.imagePasteToken {
            composerBar?.cancelImagePaste(token: pasteToken)
        }
        if let share = response.share {
            let sheet = UIActivityViewController(activityItems: [share], applicationActivities: nil)
            if let popover = sheet.popoverPresentationController {
                (submission?.popoverAnchor ?? .none).apply(to: popover, fallback: self)
            }
            sheet.completionWithItemsHandler = { [weak self] _, completed, _, error in
                self?.receipt("share", request: request, ids: effectIDs, outcome: error != nil ? "failed" : completed ? "completed" : "cancelled")
            }
            present(sheet, animated: true)
        }
        guard let navigation = response.navigation else { return }
        let submitted = submission
        let committed = submitted?.confirmed == true || submitted?.committing == true
        submission = nil
        if MobileRevealRefresh.navigationMarksMutation(navigation.kind, committing: committed) { host.mutationRevision += 1 }
        if instance != nil {
            switch navigation.kind {
            case "reset-tabs":
                guard !ownerClosed, !privacyRevoked, let source = instance else { return }
                let reset = host.resetTabs?() == true
                receipt("navigation", request: request, ids: effectIDs, outcome: reset ? "completed" : "failed", source: source)
                if !reset { showFailure(MobileHost.failure(nil)) }
            case "push", "sheet", "replace":
                guard let route = navigation.route, let submitted, let source = submitted.source else { return }
                let original = submitted.revision
                func settle(_ controller: NativeScreenController, _ outcome: String) {
                    controller.receipt("navigation", request: request, ids: effectIDs, outcome: outcome, source: source)
                }
                func interrupted(_ controller: NativeScreenController) {
                    guard controller.instance == source, !controller.ownerClosed, !controller.privacyRevoked else { return }
                    let edited = original != controller.inputRevision
                    let losesInput = navigation.kind == "replace" && controller.hasRemainingLocalInput
                    if committed { controller.rememberSavedSubmission(submitted) }
                    if edited {
                        controller.status.text = committed
                            ? controller.loc.text("saved_edits_remain", fallback: "Saved. Your newer edits are still here.")
                            : controller.loc.text("latest_edits_remain", fallback: "Your latest edits are still here.")
                    } else if losesInput {
                        controller.status.text = committed
                            ? controller.loc.text("saved_unsent_remain", fallback: "Saved. Your unsent text is still here.")
                            : controller.loc.text("unsent_remain", fallback: "Your unsent text is still here.")
                    } else if committed {
                        controller.status.text = controller.loc.text("saved_go_back", fallback: "Saved. Go back to see your changes.")
                    }
                }
                guard source == instance, let generation = actionGeneration, generation == host.foregroundGeneration, host.active,
                      !host.privacyShielded, original == inputRevision,
                      !(navigation.kind == "replace" && hasRemainingLocalInput) else {
                    interrupted(self)
                    settle(self, "cancelled")
                    return
                }
                setBusy(true)
                host.open(route, from: source, replacing: navigation.kind == "replace") { [weak self, host] result in
                    guard let self else { host.closeStale(result, keeping: source); return }
                    self.discardQueuedViewActions()
                    self.setBusy(false)
                    guard original == self.inputRevision, !self.hasUncertainEditor,
                          !(navigation.kind == "replace" && self.hasRemainingLocalInput),
                          self.instance == source, !self.ownerClosed, !self.privacyRevoked, !host.privacyShielded,
                          host.active, host.foregroundGeneration == generation,
                          self.navigationController?.topViewController === self || (navigation.kind == "sheet" && self.navigationController == nil) else {
                        host.closeStale(result, keeping: source)
                        interrupted(self)
                        settle(self, "cancelled")
                        if self.ownerClosed { self.closeInstance() }
                        return
                    }
                    func failed(_ error: Error) {
                        interrupted(self)
                        settle(self, "failed")
                        if committed {
                            self.showSavedDestinationFailure(error)
                        } else {
                            self.showFailure(error)
                        }
                    }
                    let reply: MobileReply
                    switch result {
                    case .failure(let error): failed(error); return
                    case .success(let value): reply = value
                    }
                    guard reply.error == nil, let model = reply.screen, let destination = reply.instance,
                          !destination.isEmpty, destination != source else {
                        host.closeStale(result, keeping: source)
                        failed(NSError(domain: "GoFastrMobile", code: 1, userInfo: [NSLocalizedDescriptionKey: reply.error?.message ?? "The destination could not be opened."]))
                        return
                    }
                    let controller = NativeScreenController(model, host: self.host, reply: reply)
                    // The action may have changed this screen, such as closing the menu it came from.
                    if self.screen.view != nil { self.viewNeedsRefresh = true }
                    if navigation.kind == "replace" {
                        self.replaceTop(with: controller)
                        settle(self, "completed")
                        self.closeSession()
                    } else if navigation.kind == "push" {
                        self.navigationController?.pushViewController(controller, animated: true)
                        self.navigationController?.transitionCoordinator?.animate(alongsideTransition: nil) { context in
                            if context.isCancelled { interrupted(self) }
                            settle(self, context.isCancelled ? "cancelled" : "completed")
                        }
                    } else {
                        self.releaseScreenOverrides()
                        let sheet = MobileNavigationController(rootViewController: controller)
                        sheet.sheetPresentationController?.detents = [.medium(), .large()]
                        sheet.sheetPresentationController?.prefersGrabberVisible = true
                        self.present(sheet, animated: true) { settle(self, "completed") }
                    }
                }
            case "pop":
                navigationController?.popViewController(animated: true)
                navigationController?.transitionCoordinator?.animate(alongsideTransition: nil) { context in
                    self.receipt("navigation", request: request, ids: effectIDs, outcome: context.isCancelled ? "cancelled" : "completed")
                }
            case "dismiss":
                dismiss(animated: true) { self.receipt("navigation", request: request, ids: effectIDs, outcome: "completed") }
            default: showFailure(MobileHost.failure(nil))
            }
            return
        }
        switch navigation.kind {
        case "replace", "push", "sheet":
            guard let model = response.screen else { return }
            let edited = submitted != nil && submitted?.revision != inputRevision
            let losesFormInput = dirty && (screen.form?.draft != nil || !committed || edited)
            let losesInput = navigation.kind == "replace" && (losesFormInput || hasRemainingNonFormInput)
            let isTop = navigationController == nil || navigationController?.topViewController === self
            let canNavigate = !ownerClosed && !privacyRevoked && !hasUncertainEditor
                && host.active && !host.privacyShielded
                && (actionGeneration == nil || actionGeneration == host.foregroundGeneration)
                && isTop && !edited && !losesInput
            guard canNavigate else {
                if let submitted, committed { rememberSavedSubmission(submitted) }
                if edited {
                    status.text = committed
                        ? loc.text("saved_edits_remain", fallback: "Saved. Your newer edits are still here.")
                        : loc.text("latest_edits_remain", fallback: "Your latest edits are still here.")
                } else if losesInput {
                    status.text = committed
                        ? loc.text("saved_unsent_remain", fallback: "Saved. Your unsent text is still here.")
                        : loc.text("unsent_remain", fallback: "Your unsent text is still here.")
                } else if committed {
                    status.text = loc.text("saved_go_back", fallback: "Saved. Go back to see your changes.")
                }
                return
            }
            let destination = NativeScreenController(model, host: host)
            if navigation.kind == "replace" {
                replaceTop(with: destination)
                closeSession()
            } else if navigation.kind == "push" {
                navigationController?.pushViewController(destination, animated: true)
            } else {
                releaseScreenOverrides()
                let sheet = MobileNavigationController(rootViewController: destination)
                sheet.sheetPresentationController?.detents = [.medium(), .large()]
                sheet.sheetPresentationController?.prefersGrabberVisible = true
                present(sheet, animated: true)
            }
        case "pop":
            navigationController?.popViewController(animated: true)
        case "dismiss":
            dismiss(animated: true)
        default: showFailure(MobileHost.failure(nil))
        }
    }

    private var hasRemainingNonFormInput: Bool {
        editor?.dirty == true
            || fields.contains(where: { $0.isSecureText && !secureStore.value(for: $0.key).isEmpty })
            || composerBar?.hasUnsentInput == true
            || viewTreeHost?.hasUnsentInput == true
    }

    private var hasRemainingLocalInput: Bool {
        dirty || hasRemainingNonFormInput
    }

    private func replaceTop(with controller: NativeScreenController) {
        guard let navigation = navigationController, navigation.topViewController === self else {
            controller.closeSession()
            return
        }
        navigation.setViewControllers(Array(navigation.viewControllers.dropLast()) + [controller], animated: true)
    }

    private func showSavedDestinationFailure(_ error: Error) {
        let alert = UIAlertController(
            title: loc.text("saved_could_not_open", fallback: "Saved, but couldn’t open"),
            message: error.localizedDescription,
            preferredStyle: .alert
        )
        alert.addAction(UIAlertAction(title: loc.text("ok", fallback: "OK"), style: .default) { [weak self] _ in
            self?.leaveSavedSourceIfClean()
        })
        present(alert, animated: true)
    }

    func leaveSavedSourceIfClean() {
        guard let navigation = navigationController, navigation.topViewController === self,
              !ownerClosed, !navigationBlocked, !hasRemainingLocalInput else { return }
        if navigation.viewControllers.count > 1 {
            navigation.popViewController(animated: true)
        } else if navigation.presentingViewController != nil {
            navigation.dismiss(animated: true)
        }
    }
}

extension UIViewController {
    func showFailure(_ error: Error) {
        let loc = (self as? NativeScreenController)?.loc ?? MobileScreenLocalization()
        let alert = UIAlertController(
            title: loc.text("could_not_finish", fallback: "Couldn’t finish"),
            message: error.localizedDescription,
            preferredStyle: .alert
        )
        alert.addAction(UIAlertAction(title: loc.text("ok", fallback: "OK"), style: .default))
        present(alert, animated: true)
    }
}

final class ComposerTextView: UITextView, UITextPasteDelegate {
    var onCommandReturn: (() -> Void)?
    var hasPasteImage: () -> Bool = { UIPasteboard.general.hasImages }
    var onImagePaste: ((NSItemProvider) -> Void)? {
        didSet {
            guard (oldValue == nil) != (onImagePaste == nil) else { return }
            if onImagePaste == nil {
                pasteDelegate = nil
                pasteConfiguration = nil
            } else {
                let types = UIPasteConfiguration(forAccepting: NSString.self)
                types.addAcceptableTypeIdentifiers([MobileComposerImagePaste.imageType])
                pasteConfiguration = types
                pasteDelegate = self
            }
        }
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(paste(_:)), onImagePaste != nil, isEditable, isUserInteractionEnabled,
           !isHidden, hasPasteImage() {
            return true
        }
        return super.canPerformAction(action, withSender: sender)
    }

    func textPasteConfigurationSupporting(_ control: UITextPasteConfigurationSupporting, transform item: UITextPasteItem) {
        let provider = item.itemProvider
        guard let onImagePaste, provider.hasItemConformingToTypeIdentifier(MobileComposerImagePaste.imageType) else {
            item.setDefaultResult()
            return
        }
        item.setNoResult()
        onImagePaste(provider)
    }

    override var keyCommands: [UIKeyCommand]? {
        let send = UIKeyCommand(input: "\r", modifierFlags: .command, action: #selector(handleCommandReturn))
        send.wantsPriorityOverSystemBehavior = true
        return [send]
    }

    @objc private func handleCommandReturn() {
        onCommandReturn?()
    }
}

final class MobileComposerBar: UIView, UITextFieldDelegate, UITextViewDelegate {
    let draftKey: String
    var onSend: ((String) -> Void)?
    var onFocus: (() -> Void)?
    var onAction: ((String) -> Void)?
    var onMenuAction: ((String, [String: String]) -> Void)?
    var onImagePaste: ((String, [String: String]) -> Void)?
    var onDictationStatus: ((String) -> Void)?
    var dictationProviderFactory: (() -> MobileSpeechProviding)?
    var dictationIsActiveOverride: (() -> Bool)?
    var onHeaderAction: ((String, [String: String]) -> Void)?
    var onHeaderDestination: ((String) -> Void)?
    var onTriggerAction: ((String, [String: String]) -> Void)?
    var onTriggerQuery: ((String, [String: String]) -> Void)?
    var onTriggerPopoverUpdate: ((MobileComposerTriggerEngine.Match?, [MobileComposerTriggerItem]) -> Void)?
    var onTriggerSheetRequest: ((MobileComposerTriggerEngine.Match, [MobileComposerTriggerItem]) -> Void)?
    var onTriggerSheetUpdate: (([MobileComposerTrigger]) -> Void)?
    var onDraftChange: ((String) -> Void)?
    var onDraftLeave: (() -> Void)?
    var onHeightChange: (() -> Void)?

    private let hairline = UIView()
    private let pill = UIView()
    private let cardStack = UIStackView()
    private let headerHost = MobileViewTreeHost()
    private weak var actionAnchorView: UIView?
    private let singleLineRow = UIStackView()
    private let textField = UITextField()
    private let textViewContainer = UIView()
    private let textView = ComposerTextView()
    private let placeholderLabel = UILabel()
    private var textViewHeightConstraint: NSLayoutConstraint!
    private let accessoryRow = UIStackView()
    private let leadingActionsStack = UIStackView()
    private let trailingActionsStack = UIStackView()
    private let sendSlot = UIView()
    private let sendButton = UIButton(type: .system)
    private let spinner = UIActivityIndicatorView(style: .medium)
    private var sending = false
    private var isDisabled = false
    private var isBusy = false
    private var maxLength = 2000
    private var isMultiline = false
    private var usesCardLayout = false
    private var currentTheme: MobileScreenTheme?
    private var currentPlaceholder: String?
    private var currentHeader: MobileViewNode?
    private var leadingActions: [MobileComposerAction] = []
    private var trailingActions: [MobileComposerAction] = []
    private var imagePaste: MobileComposerImagePasteAction?
    private var pendingPaste: MobileComposerImagePaste?
    private weak var loadingPaste: MobileComposerImagePaste?
    private var imagePasteGeneration = 0
    private var triggers: [MobileComposerTrigger] = []
    private var actionButtons: [(action: MobileComposerAction, button: UIButton)] = []
    private var lastReportedTextViewHeight: CGFloat = 36
    private(set) var activeTriggerMatch: MobileComposerTriggerEngine.Match?
    private var dismissedTriggerKey: String?
    private var lastActionTriggerKey: String?
    private var queryDebounceWorkItem: DispatchWorkItem?
    private var lastDispatchedQueryKey: String?
    private var updatingAttributedText = false
    private(set) var editRevision = 0
    private var allowsEmpty = false
    private(set) var editID: String?
    private var endedEditID: String?
    private var draftAside: NSAttributedString?
    var hasUnsentInput: Bool {
        sending || editID != nil || currentRawNSString().length > 0 || isDictating ||
            pendingPaste != nil || loadingPaste != nil || headerHost.hasUnsentInput
    }
    private var inlineDictation: MobileInlineDictation?
    private var dictatingActionID: String?
    private var dictationRange: NSRange?
    private var dictationNeedsLeadingSpace = false

    init(_ model: MobileComposer, protected: Bool = false) {
        draftKey = model.draftKey ?? ""
        super.init(frame: .zero)
        backgroundColor = .systemBackground
        setContentHuggingPriority(.required, for: .vertical)
        setContentCompressionResistancePriority(.required, for: .vertical)

        hairline.translatesAutoresizingMaskIntoConstraints = false
        hairline.backgroundColor = .separator
        addSubview(hairline)

        pill.translatesAutoresizingMaskIntoConstraints = false
        pill.backgroundColor = .secondarySystemBackground
        pill.layer.cornerRadius = 22
        pill.layer.cornerCurve = .continuous
        pill.layer.borderWidth = MobileFormChrome.borderWidth
        pill.layer.borderColor = UIColor.separator.resolvedColor(with: traitCollection).cgColor
        addSubview(pill)

        headerHost.translatesAutoresizingMaskIntoConstraints = false
        headerHost.accessibilityIdentifier = "native.composer.header"
        headerHost.isHidden = true
        headerHost.setContentHuggingPriority(.required, for: .vertical)
        headerHost.setContentCompressionResistancePriority(.required, for: .vertical)
        headerHost.onAction = { [weak self] action, values in
            guard let self else { return }
            guard !self.sending, !self.isBusy, !self.isDisabled, let onHeaderAction = self.onHeaderAction else {
                self.headerHost.takeDispatchedTextInput()?.reject()
                return
            }
            onHeaderAction(action, values)
        }
        headerHost.onDestination = { [weak self] destination in
            guard let self, !self.sending, !self.isBusy, !self.isDisabled else { return }
            self.onHeaderDestination?(destination)
        }

        textField.translatesAutoresizingMaskIntoConstraints = false
        textField.font = .preferredFont(forTextStyle: .body)
        textField.adjustsFontForContentSizeCategory = true
        textField.textColor = .label
        textField.returnKeyType = .send
        textField.enablesReturnKeyAutomatically = true
        textField.autocapitalizationType = .sentences
        textField.delegate = self
        textField.addTarget(self, action: #selector(textDidChange), for: .editingChanged)

        textViewContainer.translatesAutoresizingMaskIntoConstraints = false

        textView.translatesAutoresizingMaskIntoConstraints = false
        textView.font = .preferredFont(forTextStyle: .body)
        textView.adjustsFontForContentSizeCategory = true
        textView.textColor = .label
        textView.backgroundColor = .clear
        textView.returnKeyType = .default
        textView.enablesReturnKeyAutomatically = false
        textView.autocapitalizationType = .sentences
        textView.isScrollEnabled = false
        textView.textContainerInset = UIEdgeInsets(top: 6, left: 2, bottom: 4, right: 2)
        textView.textContainer.lineFragmentPadding = 0
        textView.delegate = self
        textView.onCommandReturn = { [weak self] in
            self?.submitCurrentText()
        }

        placeholderLabel.translatesAutoresizingMaskIntoConstraints = false
        placeholderLabel.font = .preferredFont(forTextStyle: .body)
        placeholderLabel.adjustsFontForContentSizeCategory = true
        placeholderLabel.textColor = .placeholderText
        placeholderLabel.numberOfLines = 1
        placeholderLabel.lineBreakMode = .byTruncatingTail
        placeholderLabel.isUserInteractionEnabled = false
        placeholderLabel.isAccessibilityElement = false

        if protected {
            textField.autocorrectionType = .no
            textField.spellCheckingType = .no
            textField.textContentType = nil
            textView.autocorrectionType = .no
            textView.spellCheckingType = .no
            textView.textContentType = nil
            if #available(iOS 17.0, *) {
                textField.inlinePredictionType = .no
                textView.inlinePredictionType = .no
            }
        } else {
            textField.autocorrectionType = .yes
            textView.autocorrectionType = .yes
        }

        textViewContainer.addSubview(textView)
        textViewContainer.addSubview(placeholderLabel)
        textViewHeightConstraint = textView.heightAnchor.constraint(equalToConstant: 36)
        textViewHeightConstraint.priority = .defaultHigh

        sendButton.translatesAutoresizingMaskIntoConstraints = false
        sendButton.accessibilityIdentifier = "native.composer.send"
        sendButton.setContentHuggingPriority(.required, for: .horizontal)
        sendButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        sendButton.layer.cornerRadius = 17
        sendButton.layer.cornerCurve = .continuous
        let sendSymbolConfig = UIImage.SymbolConfiguration(pointSize: 15, weight: .bold)
        sendButton.setImage(UIImage(systemName: "arrow.up", withConfiguration: sendSymbolConfig), for: .normal)
        sendButton.addAction(UIAction { [weak self] _ in
            self?.submitCurrentText()
        }, for: .touchUpInside)

        spinner.translatesAutoresizingMaskIntoConstraints = false
        spinner.hidesWhenStopped = true

        sendSlot.translatesAutoresizingMaskIntoConstraints = false
        sendSlot.setContentHuggingPriority(.required, for: .horizontal)
        sendSlot.setContentCompressionResistancePriority(.required, for: .horizontal)
        sendSlot.addSubview(sendButton)
        sendSlot.addSubview(spinner)

        singleLineRow.translatesAutoresizingMaskIntoConstraints = false
        singleLineRow.axis = .horizontal
        singleLineRow.alignment = .center
        singleLineRow.spacing = 8
        singleLineRow.addArrangedSubview(textField)
        singleLineRow.addArrangedSubview(sendSlot)

        leadingActionsStack.translatesAutoresizingMaskIntoConstraints = false
        leadingActionsStack.axis = .horizontal
        leadingActionsStack.alignment = .center
        leadingActionsStack.spacing = 6

        trailingActionsStack.translatesAutoresizingMaskIntoConstraints = false
        trailingActionsStack.axis = .horizontal
        trailingActionsStack.alignment = .center
        trailingActionsStack.spacing = 6

        let spacer = UIView()
        spacer.translatesAutoresizingMaskIntoConstraints = false
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)
        spacer.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        accessoryRow.translatesAutoresizingMaskIntoConstraints = false
        accessoryRow.axis = .horizontal
        accessoryRow.alignment = .center
        accessoryRow.spacing = 6
        accessoryRow.addArrangedSubview(leadingActionsStack)
        accessoryRow.addArrangedSubview(spacer)
        accessoryRow.addArrangedSubview(trailingActionsStack)

        cardStack.translatesAutoresizingMaskIntoConstraints = false
        cardStack.axis = .vertical
        cardStack.alignment = .fill
        cardStack.spacing = 6
        cardStack.addArrangedSubview(headerHost)
        cardStack.addArrangedSubview(singleLineRow)
        cardStack.addArrangedSubview(textViewContainer)
        cardStack.addArrangedSubview(accessoryRow)

        pill.addSubview(cardStack)

        NSLayoutConstraint.activate([
            hairline.topAnchor.constraint(equalTo: topAnchor),
            hairline.leadingAnchor.constraint(equalTo: leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: trailingAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.5),

            pill.topAnchor.constraint(equalTo: topAnchor, constant: 8),
            pill.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            pill.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12),
            pill.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -8),

            cardStack.topAnchor.constraint(equalTo: pill.topAnchor, constant: 8),
            cardStack.bottomAnchor.constraint(equalTo: pill.bottomAnchor, constant: -8),
            cardStack.leadingAnchor.constraint(equalTo: pill.leadingAnchor, constant: 12),
            cardStack.trailingAnchor.constraint(equalTo: pill.trailingAnchor, constant: -8),

            textField.heightAnchor.constraint(greaterThanOrEqualToConstant: 34),

            textView.topAnchor.constraint(equalTo: textViewContainer.topAnchor),
            textView.bottomAnchor.constraint(equalTo: textViewContainer.bottomAnchor),
            textView.leadingAnchor.constraint(equalTo: textViewContainer.leadingAnchor),
            textView.trailingAnchor.constraint(equalTo: textViewContainer.trailingAnchor),
            textViewHeightConstraint,

            placeholderLabel.topAnchor.constraint(equalTo: textView.topAnchor, constant: 6),
            placeholderLabel.leadingAnchor.constraint(equalTo: textView.leadingAnchor, constant: 2),
            placeholderLabel.trailingAnchor.constraint(lessThanOrEqualTo: textView.trailingAnchor, constant: -2),

            sendSlot.widthAnchor.constraint(equalToConstant: 34),
            sendSlot.heightAnchor.constraint(equalToConstant: 34),
            sendButton.topAnchor.constraint(equalTo: sendSlot.topAnchor),
            sendButton.bottomAnchor.constraint(equalTo: sendSlot.bottomAnchor),
            sendButton.leadingAnchor.constraint(equalTo: sendSlot.leadingAnchor),
            sendButton.trailingAnchor.constraint(equalTo: sendSlot.trailingAnchor),

            spinner.centerXAnchor.constraint(equalTo: sendSlot.centerXAnchor),
            spinner.centerYAnchor.constraint(equalTo: sendSlot.centerYAnchor)
        ])

        update(model, mounting: true)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func dispose() {
        cancelImagePaste()
        imagePaste = nil
        textView.onImagePaste = nil
        stopDictationIfActive()
        queryDebounceWorkItem?.cancel()
        queryDebounceWorkItem = nil
        activeTriggerMatch = nil
        headerHost.dispose()
    }

    static func symbolName(for icon: String?) -> String? {
        guard let icon, !icon.isEmpty else { return nil }
        switch icon {
        case "add", "plus": return "plus"
        case "compose": return "square.and.pencil"
        case "file": return "paperclip"
        case "photo": return "photo"
        case "audio", "mic": return "mic"
        case "info": return "info.circle"
        case "share": return "square.and.arrow.up"
        case "notes": return "note.text"
        case "settings": return "gearshape"
        case "refresh": return "arrow.clockwise"
        case "device": return "iphone"
        case "build": return "shippingbox"
        default: return nil
        }
    }

    static func serializeAttributedText(_ attributed: NSAttributedString) -> String {
        var out = ""
        let full = NSRange(location: 0, length: attributed.length)
        attributed.enumerateAttributes(in: full, options: []) { attrs, range, _ in
            if let wire = attrs[.composerTokenInsertText] as? String {
                out += wire
            } else {
                out += (attributed.string as NSString).substring(with: range)
            }
        }
        return out
    }

    private var defaultTypingAttributes: [NSAttributedString.Key: Any] {
        let chrome = MobileFormChrome(theme: currentTheme)
        return [
            .font: UIFont.preferredFont(forTextStyle: .body),
            .foregroundColor: chrome.textColor
        ]
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        let chrome = MobileFormChrome(theme: currentTheme)
        pill.layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
        if isMultiline {
            updateTextViewHeight(notify: false)
        }
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyTheme(currentTheme)
    }

    override func tintColorDidChange() {
        super.tintColorDidChange()
        updateSendButtonState()
    }

    func applyTheme(_ theme: MobileScreenTheme?) {
        currentTheme = theme
        let chrome = MobileFormChrome(theme: theme)
        if let hex = theme?.background?.solidHex, !hex.isEmpty {
            backgroundColor = MobileViewTreeHost.color(hex: hex)
        } else {
            backgroundColor = .systemBackground
        }
        hairline.backgroundColor = chrome.border
        pill.backgroundColor = chrome.surface
        pill.layer.borderWidth = MobileFormChrome.borderWidth
        pill.layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
        headerHost.applyTheme(theme)
        textField.textColor = chrome.textColor
        textField.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        MobileFormChrome.setPlaceholder(textField, text: currentPlaceholder, color: chrome.placeholderColor)
        textView.textColor = chrome.textColor
        textView.typingAttributes = defaultTypingAttributes
        textView.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        recolorPlainTextRuns(in: textView, color: chrome.textColor)
        placeholderLabel.textColor = chrome.placeholderColor
        tintColor = chrome.accentColor
        textField.tintColor = chrome.accentColor
        textView.tintColor = chrome.accentColor
        updateAccessoryButtonAppearance()
        updateSendButtonState()
    }

    private func recolorPlainTextRuns(in tv: UITextView, color: UIColor) {
        guard let attr = tv.attributedText, attr.length > 0 else { return }
        let selected = tv.selectedRange
        let mutable = NSMutableAttributedString(attributedString: attr)
        let full = NSRange(location: 0, length: mutable.length)
        mutable.enumerateAttributes(in: full, options: []) { attrs, range, _ in
            if attrs[.composerTokenInsertText] == nil {
                mutable.addAttribute(.foregroundColor, value: color, range: range)
            }
        }
        updatingAttributedText = true
        tv.attributedText = mutable
        tv.selectedRange = selected
        tv.typingAttributes = defaultTypingAttributes
        updatingAttributedText = false
    }

    func update(_ model: MobileComposer, mounting: Bool = false) {
        guard draftKey == (model.draftKey ?? "") else { setUnavailable(); return }
        let previousLayout = usesCardLayout
        let previousMultiline = isMultiline
        isDisabled = model.disabled == true
        maxLength = model.resolvedMaxLength
        currentPlaceholder = model.placeholder
        isMultiline = model.multiline == true
        usesCardLayout = model.usesCardLayout
        triggers = model.triggers ?? []

        let chrome = MobileFormChrome(theme: currentTheme)
        MobileFormChrome.setPlaceholder(textField, text: model.placeholder, color: chrome.placeholderColor)
        placeholderLabel.text = model.placeholder
        let a11yLabel = model.placeholder?.isEmpty == false ? model.placeholder! : "Message"
        textField.accessibilityLabel = a11yLabel
        textView.accessibilityLabel = a11yLabel
        textField.isEnabled = !isDisabled
        textView.isEditable = !isDisabled
        textView.isSelectable = !isDisabled
        if isDisabled {
            textView.accessibilityTraits.insert(.notEnabled)
        } else {
            textView.accessibilityTraits.remove(.notEnabled)
        }

        // Transfer text (preserving tokens) if layout mode switched between single-line and multiline.
        if previousMultiline != isMultiline {
            if isMultiline {
                if (textView.text ?? "").isEmpty, let existing = textField.attributedText, existing.length > 0 {
                    textView.attributedText = existing
                    textField.attributedText = NSAttributedString(string: "")
                }
            } else {
                if (textField.text ?? "").isEmpty, let existing = textView.attributedText, existing.length > 0 {
                    let wire = Self.serializeAttributedText(existing).replacingOccurrences(of: "\n", with: " ")
                    textField.attributedText = NSAttributedString(string: wire, attributes: defaultTypingAttributes)
                    textView.attributedText = NSAttributedString(string: "", attributes: defaultTypingAttributes)
                }
            }
        }

        textField.accessibilityIdentifier = isMultiline ? nil : "native.composer.input"
        textView.accessibilityIdentifier = isMultiline ? "native.composer.input" : nil

        singleLineRow.isHidden = isMultiline
        textViewContainer.isHidden = !isMultiline
        accessoryRow.isHidden = !usesCardLayout

        // Reconcile optional composer header view tree without touching draft text.
        var headerChanged = false
        if model.header != currentHeader {
            currentHeader = model.header
            headerChanged = true
            if let header = model.header {
                headerHost.isHidden = false
                headerHost.applyTheme(currentTheme)
                headerHost.reconcile(header, components: [])
            } else {
                headerHost.reconcile(nil, components: [])
                headerHost.isHidden = true
            }
        }
        updateHeaderInteractivity()
        allowsEmpty = model.allowEmpty == true
        if mounting, isMultiline, let seed = model.initialText, !seed.isEmpty {
            setBuffer(NSAttributedString(string: seed, attributes: defaultTypingAttributes))
        }
        syncEdit(model.edit)

        // Place sendSlot in singleLineRow (classic pill) or trailingActionsStack (card layout).
        if usesCardLayout {
            if sendSlot.superview === singleLineRow {
                singleLineRow.removeArrangedSubview(sendSlot)
                sendSlot.removeFromSuperview()
            }
        } else {
            if sendSlot.superview !== singleLineRow {
                trailingActionsStack.removeArrangedSubview(sendSlot)
                sendSlot.removeFromSuperview()
                singleLineRow.addArrangedSubview(sendSlot)
            }
        }

        let enabledPaste = model.enabledImagePaste
        if imagePaste != enabledPaste {
            cancelImagePaste()
            imagePaste = enabledPaste
            textView.onImagePaste = enabledPaste == nil ? nil : { [weak self] provider in
                self?.requestImagePaste(provider)
            }
        }
        let newLeading = model.leadingActions ?? []
        let newTrailing = model.trailingActions ?? []
        if newLeading != leadingActions || newTrailing != trailingActions || previousLayout != usesCardLayout {
            leadingActions = newLeading
            trailingActions = newTrailing
            rebuildAccessoryButtons()
        } else if usesCardLayout && sendSlot.superview !== trailingActionsStack {
            trailingActionsStack.addArrangedSubview(sendSlot)
        }

        let label = model.sendLabel?.isEmpty == false ? model.sendLabel! : "Send"
        sendButton.accessibilityLabel = label
        placeholderLabel.isHidden = !(textView.text ?? "").isEmpty
        updateAccessoryButtonAppearance()
        updateSendButtonState()
        // A presented sheet owns its search text independently of the composer.
        onTriggerSheetUpdate?(isDisabled ? [] : triggers)
        evaluateTriggers(allowSideEffects: false)
        if isMultiline {
            updateTextViewHeight(notify: previousLayout != usesCardLayout || previousMultiline != isMultiline || headerChanged)
            if headerChanged {
                invalidateIntrinsicContentSize()
                onHeightChange?()
            }
        } else if previousLayout != usesCardLayout || previousMultiline != isMultiline || headerChanged {
            invalidateIntrinsicContentSize()
            onHeightChange?()
        }
    }

    func takeDispatchedHeaderTextInput() -> MobileViewTreeHost.DispatchedTextInput? {
        headerHost.takeDispatchedTextInput()
    }

    func takeActionAnchorView() -> UIView? {
        if let view = headerHost.takeActionAnchorView() { return view }
        defer { actionAnchorView = nil }
        return actionAnchorView
    }

    private func updateHeaderInteractivity() {
        let enabled = !isDisabled && !sending && !isBusy
        headerHost.isUserInteractionEnabled = enabled
        headerHost.alpha = isDisabled ? 0.5 : 1.0
    }

    private func requestImagePaste(_ provider: NSItemProvider) {
        guard let imagePaste, let onImagePaste, !isHidden, !isDisabled,
              !sending, !isBusy, editID == nil else { return }
        stopDictationIfActive()
        cancelImagePaste()
        let generation = imagePasteGeneration
        pendingPaste = MobileComposerImagePaste(provider: provider) { [weak self] in
            guard let self else { return false }
            return self.imagePasteGeneration == generation && self.imagePaste == imagePaste
                && !self.isDisabled && !self.sending && !self.isHidden && self.editID == nil
        }
        onImagePaste(imagePaste.action, imagePaste.values ?? [:])
    }

    var pendingPasteToken: Int? {
        pendingPaste == nil ? nil : imagePasteGeneration
    }

    func takeImagePaste(token: Int? = nil) -> MobileComposerImagePaste? {
        if let token, imagePasteGeneration != token { return nil }
        guard let pendingPaste else { return nil }
        loadingPaste = pendingPaste
        self.pendingPaste = nil
        return pendingPaste
    }

    func cancelImagePaste(token: Int? = nil) {
        if let token, token != imagePasteGeneration { return }
        imagePasteGeneration += 1
        loadingPaste?.cancel()
        loadingPaste = nil
        pendingPaste?.cancel()
        pendingPaste = nil
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window == nil { cancelImagePaste() }
    }

    private func rebuildAccessoryButtons() {
        for sub in leadingActionsStack.arrangedSubviews {
            leadingActionsStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        for sub in trailingActionsStack.arrangedSubviews {
            trailingActionsStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        actionButtons.removeAll()

        let makeButton: (MobileComposerAction) -> UIButton = { [weak self] action in
            let button = UIButton(type: .system)
            button.translatesAutoresizingMaskIntoConstraints = false
            button.accessibilityLabel = action.label
            button.accessibilityIdentifier = "native.composer.action.\(action.id)"
            button.layer.cornerRadius = 17
            button.layer.cornerCurve = .continuous
            button.setContentHuggingPriority(.required, for: .horizontal)
            button.setContentCompressionResistancePriority(.required, for: .horizontal)
            if let sym = Self.symbolName(for: action.icon),
               let image = UIImage(systemName: sym, withConfiguration: UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)) {
                button.setImage(image, for: .normal)
                NSLayoutConstraint.activate([
                    button.widthAnchor.constraint(equalToConstant: 34),
                    button.heightAnchor.constraint(equalToConstant: 34)
                ])
            } else {
                button.setTitle(action.label, for: .normal)
                button.titleLabel?.font = .preferredFont(forTextStyle: .subheadline)
                button.titleLabel?.adjustsFontForContentSizeCategory = true
                var config = UIButton.Configuration.plain()
                config.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 10, bottom: 6, trailing: 10)
                button.configuration = config
                NSLayoutConstraint.activate([
                    button.heightAnchor.constraint(greaterThanOrEqualToConstant: 34)
                ])
            }
            if let menuItems = action.menu, !menuItems.isEmpty {
                let uiActions: [UIAction] = menuItems.map { item in
                    let itemImage = Self.symbolName(for: item.icon).flatMap {
                        UIImage(systemName: $0, withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .medium))
                    }
                    let attrs: UIMenuElement.Attributes = item.disabled == true ? .disabled : []
                    return UIAction(title: item.label, image: itemImage, attributes: attrs) { [weak self, weak button] _ in
                        guard let self, !self.sending, !self.isBusy, !self.isDisabled, action.disabled != true, item.disabled != true else { return }
                        if let prefix = item.activateTrigger, !prefix.isEmpty {
                            self.activateTrigger(prefix: prefix)
                        } else if let actionID = item.action, !actionID.isEmpty {
                            self.stopDictationIfActive()
                            self.actionAnchorView = button
                            self.onMenuAction?(actionID, item.values ?? [:])
                        }
                    }
                }
                button.menu = UIMenu(children: uiActions)
                button.showsMenuAsPrimaryAction = true
            } else if let prefix = action.activateTrigger, !prefix.isEmpty {
                button.addAction(UIAction { [weak self] _ in
                    guard let self, !self.sending, !self.isBusy, !self.isDisabled, action.disabled != true else { return }
                    self.activateTrigger(prefix: prefix)
                }, for: .touchUpInside)
            } else if let dictate = action.dictate {
                button.addAction(UIAction { [weak self] _ in
                    guard let self, !self.sending, !self.isDisabled, action.disabled != true else { return }
                    self.toggleDictation(actionID: action.id, config: dictate)
                }, for: .touchUpInside)
            } else {
                button.addAction(UIAction { [weak self, weak button] _ in
                    guard let self, !self.sending, !self.isBusy, !self.isDisabled, action.disabled != true else { return }
                    self.stopDictationIfActive()
                    self.actionAnchorView = button
                    self.onAction?(action.id)
                }, for: .touchUpInside)
            }
            return button
        }

        for action in leadingActions {
            let button = makeButton(action)
            leadingActionsStack.addArrangedSubview(button)
            actionButtons.append((action, button))
        }
        for action in trailingActions {
            let button = makeButton(action)
            trailingActionsStack.addArrangedSubview(button)
            actionButtons.append((action, button))
        }
        if usesCardLayout {
            trailingActionsStack.addArrangedSubview(sendSlot)
        }
    }

    private func updateAccessoryButtonAppearance() {
        let chrome = MobileFormChrome(theme: currentTheme)
        for entry in actionButtons {
            let isDictating = inlineDictation != nil && dictatingActionID == entry.action.id
            let enabled: Bool
            if isDictating {
                enabled = !sending && !isDisabled
            } else {
                enabled = entry.action.disabled != true && !sending && !isBusy && !isDisabled
            }
            entry.button.isEnabled = enabled
            if isDictating {
                let stopCfg = UIImage.SymbolConfiguration(pointSize: 18, weight: .semibold)
                entry.button.setImage(UIImage(systemName: "stop.circle.fill", withConfiguration: stopCfg), for: .normal)
                entry.button.tintColor = .systemRed
                entry.button.backgroundColor = UIColor.systemRed.withAlphaComponent(0.16)
                entry.button.accessibilityLabel = "Stop \(entry.action.label)"
                entry.button.alpha = 1.0
            } else {
                if entry.action.dictate != nil,
                   let sym = Self.symbolName(for: entry.action.icon),
                   let img = UIImage(systemName: sym, withConfiguration: UIImage.SymbolConfiguration(pointSize: 16, weight: .semibold)) {
                    entry.button.setImage(img, for: .normal)
                }
                entry.button.backgroundColor = .clear
                entry.button.accessibilityLabel = entry.action.label
                entry.button.tintColor = enabled ? chrome.secondaryTextColor : .tertiaryLabel
                entry.button.alpha = enabled ? 1.0 : 0.45
            }
        }
    }

    func setSending(_ sending: Bool) {
        self.sending = sending
        updateHeaderInteractivity()
        updateAccessoryButtonAppearance()
        updateSendButtonState()
    }

    func setBusy(_ busy: Bool) {
        self.isBusy = busy
        updateHeaderInteractivity()
        updateAccessoryButtonAppearance()
        updateSendButtonState()
    }

    func setUnavailable() {
        cancelImagePaste()
        imagePaste = nil
        textView.onImagePaste = nil
        stopDictationIfActive()
        isDisabled = true
        sending = false
        textField.isEnabled = false
        textView.isEditable = false
        textView.isSelectable = false
        textView.accessibilityTraits.insert(.notEnabled)
        dismissActiveTrigger()
        updateHeaderInteractivity()
        updateAccessoryButtonAppearance()
        updateSendButtonState()
    }

    func clearText() {
        stopDictationIfActive()
        updatingAttributedText = true
        textField.attributedText = NSAttributedString(string: "", attributes: defaultTypingAttributes)
        textField.text = ""
        textView.attributedText = NSAttributedString(string: "", attributes: defaultTypingAttributes)
        textView.typingAttributes = defaultTypingAttributes
        updatingAttributedText = false
        placeholderLabel.isHidden = false
        activeTriggerMatch = nil
        dismissedTriggerKey = nil
        lastActionTriggerKey = nil
        lastDispatchedQueryKey = nil
        queryDebounceWorkItem?.cancel()
        queryDebounceWorkItem = nil
        onTriggerPopoverUpdate?(nil, [])
        updateSendButtonState()
        if isMultiline {
            updateTextViewHeight(notify: true)
        }
    }

    // MARK: - Editing existing text

    private func syncEdit(_ edit: MobileComposerEdit?) {
        guard let edit else {
            endedEditID = nil
            if editID != nil { restoreDraft() }
            return
        }
        guard edit.id != editID, edit.id != endedEditID else { return }
        endedEditID = nil
        if editID == nil {
            draftAside = (isMultiline ? textView.attributedText : textField.attributedText) ?? NSAttributedString()
        }
        editID = edit.id
        let content = NSMutableAttributedString()
        for part in edit.content ?? [] {
            let label = part.tokenLabel?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if label.isEmpty {
                let text = isMultiline ? part.text : part.text.replacingOccurrences(of: "\n", with: " ")
                content.append(NSAttributedString(string: text, attributes: defaultTypingAttributes))
            } else {
                content.append(tokenAttributedString(label: label, wireText: part.text, tintHex: part.tint))
            }
        }
        setBuffer(content)
        DispatchQueue.main.async { [weak self] in
            guard let self, self.window != nil, self.editID == edit.id, !self.isDisabled else { return }
            if self.isMultiline {
                self.textView.becomeFirstResponder()
            } else {
                self.textField.becomeFirstResponder()
            }
        }
    }

    private func restoreDraft() {
        editID = nil
        let draft = draftAside ?? NSAttributedString()
        draftAside = nil
        setBuffer(draft)
        recolorPlainTextRuns(in: textView, color: MobileFormChrome(theme: currentTheme).textColor)
    }

    private func setBuffer(_ text: NSAttributedString) {
        clearText()
        updatingAttributedText = true
        if isMultiline {
            textView.attributedText = text
            textView.selectedRange = NSRange(location: text.length, length: 0)
            textView.typingAttributes = defaultTypingAttributes
        } else {
            textField.attributedText = text
        }
        updatingAttributedText = false
        placeholderLabel.isHidden = text.length > 0
        updateSendButtonState()
        if isMultiline {
            updateTextViewHeight(notify: true)
        }
    }

    /// Ends the send that began while `sentEdit` was being edited. The app's
    /// next screen can arrive before or after this.
    func finishSend(of sentEdit: String?) {
        guard let sentEdit else {
            if editID == nil { clearText() } else { draftAside = nil }
            return
        }
        guard editID == sentEdit else { return }
        endedEditID = sentEdit
        restoreDraft()
    }

    var currentSerializedText: String {
        if isMultiline {
            return Self.serializeAttributedText(textView.attributedText ?? NSAttributedString())
        }
        if let attr = textField.attributedText, attr.length > 0 {
            return Self.serializeAttributedText(attr)
        }
        return textField.text ?? ""
    }

    // MARK: - Inline Dictation, Trigger Activation & Result Insertion

    var isDictating: Bool { inlineDictation != nil }

    func stopDictationIfActive() {
        guard let active = inlineDictation else { return }
        inlineDictation = nil
        dictatingActionID = nil
        dictationRange = nil
        dictationNeedsLeadingSpace = false
        active.cancel()
        updateAccessoryButtonAppearance()
    }

    private func currentRawNSString() -> NSString {
        if isMultiline {
            return (textView.text ?? "") as NSString
        }
        return (textField.text ?? "") as NSString
    }

    private func needsLeadingSpace(at location: Int, in raw: NSString) -> Bool {
        guard location > 0, location <= raw.length else { return false }
        let prev = raw.character(at: location - 1)
        return prev != 0x20 && prev != 0x09 && prev != 0x0A && prev != 0x0D
    }

    private func needsTrailingSpace(at location: Int, in raw: NSString) -> Bool {
        guard location >= 0, location < raw.length else { return true }
        let next = raw.character(at: location)
        return next != 0x20 && next != 0x09 && next != 0x0A && next != 0x0D
    }

    func toggleDictation(actionID: String, config: MobileComposerDictation) {
        if let active = inlineDictation {
            if dictatingActionID == actionID {
                if active.phase == .listening {
                    active.endInput()
                } else {
                    stopDictationIfActive()
                }
                return
            }
            stopDictationIfActive()
        }
        guard !isDisabled, !sending, !isBusy else { return }
        if dictationProviderFactory == nil && !MobileInlineDictation.isRecognitionConfigured {
            onDictationStatus?("Dictation requires microphone and speech recognition purpose text.")
            return
        }
        let policy = config.policy.flatMap { MobileSpeechRequest.Policy(rawValue: $0) } ?? .preferOnDevice
        let request = MobileSpeechRequest(operation: .recognize, text: nil, language: config.language, policy: policy)
        dismissActiveTrigger()
        let raw = currentRawNSString()
        let cursor = currentCursorLocation()
        dictationRange = NSRange(location: cursor, length: 0)
        dictationNeedsLeadingSpace = needsLeadingSpace(at: cursor, in: raw)
        dictatingActionID = actionID
        let provider = dictationProviderFactory?() ?? GofastrSpeechProvider()
        let controller = MobileInlineDictation(
            request,
            anchorView: self,
            provider: provider,
            isActive: dictationIsActiveOverride,
            onPhase: { [weak self] _ in
                self?.updateAccessoryButtonAppearance()
            },
            onPartial: { [weak self] partial in
                self?.applyDictationText(partial)
            },
            onComplete: { [weak self] result in
                guard let self else { return }
                let hadStreamed = (self.dictationRange?.length ?? 0) > 0
                if result.status == "completed", let transcript = result.transcript, !transcript.isEmpty {
                    self.applyDictationText(transcript)
                } else if result.status != "completed", !hadStreamed, let msg = result.message, !msg.isEmpty {
                    self.onDictationStatus?(msg)
                }
                self.inlineDictation = nil
                self.dictatingActionID = nil
                self.dictationRange = nil
                self.dictationNeedsLeadingSpace = false
                self.updateAccessoryButtonAppearance()
            }
        )
        inlineDictation = controller
        updateAccessoryButtonAppearance()
        controller.begin()
    }

    private func applyDictationText(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let raw = currentRawNSString()
        let currentRange: NSRange
        if let existing = dictationRange, existing.location != NSNotFound, NSMaxRange(existing) <= raw.length {
            currentRange = existing
        } else {
            let cursor = currentCursorLocation()
            dictationNeedsLeadingSpace = needsLeadingSpace(at: cursor, in: raw)
            currentRange = NSRange(location: cursor, length: 0)
        }
        let formatted = (dictationNeedsLeadingSpace ? " " : "") + trimmed
        let replacement = NSAttributedString(string: formatted, attributes: defaultTypingAttributes)
        if replaceBufferRange(currentRange, with: replacement) {
            dictationRange = NSRange(location: currentRange.location, length: (formatted as NSString).length)
        }
    }

    func activateTrigger(prefix: String) {
        guard !isDisabled, !sending, triggers.contains(where: { $0.prefix == prefix }) else { return }
        stopDictationIfActive()
        dismissedTriggerKey = nil
        if isMultiline {
            textView.becomeFirstResponder()
        } else {
            textField.becomeFirstResponder()
        }
        if activeTriggerMatch?.trigger.prefix == prefix {
            evaluateTriggers(allowSideEffects: true)
            return
        }
        let raw = currentRawNSString()
        let cursor = currentCursorLocation()
        let lead = needsLeadingSpace(at: cursor, in: raw) ? " " : ""
        let replacement = NSAttributedString(string: lead + prefix, attributes: defaultTypingAttributes)
        replaceBufferRange(NSRange(location: cursor, length: 0), with: replacement)
        evaluateTriggers(allowSideEffects: true)
    }

    func insertFromResult(_ insert: MobileComposerInsert) {
        guard !isDisabled, !sending else { return }
        stopDictationIfActive()
        dismissActiveTrigger()
        let text = insert.text
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        let raw = currentRawNSString()
        let cursor = currentCursorLocation()
        let lead = needsLeadingSpace(at: cursor, in: raw)
        let trail = needsTrailingSpace(at: cursor, in: raw)
        let replacement = NSMutableAttributedString()
        if lead {
            replacement.append(NSAttributedString(string: " ", attributes: defaultTypingAttributes))
        }
        let tokenLabel = insert.tokenLabel?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !tokenLabel.isEmpty {
            let wire = text.hasSuffix(" ") ? String(text.dropLast()) : text
            replacement.append(tokenAttributedString(label: tokenLabel, wireText: wire, tintHex: insert.tint))
            if trail {
                replacement.append(NSAttributedString(string: " ", attributes: defaultTypingAttributes))
            }
        } else {
            replacement.append(NSAttributedString(string: text, attributes: defaultTypingAttributes))
        }
        replaceBufferRange(NSRange(location: cursor, length: 0), with: replacement)
    }

    // MARK: - Triggers & Inline Tokens

    func dismissActiveTrigger() {
        if let match = activeTriggerMatch {
            dismissedTriggerKey = "\(match.trigger.prefix)@\(match.replaceRange.location)"
        }
        activeTriggerMatch = nil
        queryDebounceWorkItem?.cancel()
        queryDebounceWorkItem = nil
        onTriggerPopoverUpdate?(nil, [])
    }

    func dispatchTriggerQuery(trigger: MobileComposerTrigger, query: String) {
        guard !isDisabled, !sending, let queryAction = trigger.queryAction, !queryAction.isEmpty else { return }
        let key = "\(trigger.prefix)\u{0}\(query)"
        guard key != lastDispatchedQueryKey else { return }
        queryDebounceWorkItem?.cancel()
        let work = DispatchWorkItem { [weak self] in
            guard let self, !self.isDisabled, !self.sending else { return }
            self.lastDispatchedQueryKey = key
            self.onTriggerQuery?(queryAction, ["trigger": trigger.prefix, "query": query])
        }
        queryDebounceWorkItem = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.18, execute: work)
    }

    private func currentCursorLocation() -> Int {
        if isMultiline {
            let loc = textView.selectedRange.location
            let len = (textView.text as NSString?)?.length ?? 0
            return loc == NSNotFound ? len : min(loc, len)
        }
        let len = (textField.text as NSString?)?.length ?? 0
        if let sel = textField.selectedTextRange {
            let off = textField.offset(from: textField.beginningOfDocument, to: sel.start)
            return max(0, min(off, len))
        }
        return len
    }

    private func evaluateTriggers(allowSideEffects: Bool) {
        guard !isDisabled, !sending, !triggers.isEmpty else {
            activeTriggerMatch = nil
            onTriggerPopoverUpdate?(nil, [])
            return
        }
        if isMultiline && textView.markedTextRange != nil { return }
        if !isMultiline && textField.markedTextRange != nil { return }

        let attr: NSAttributedString
        let rawNS: NSString
        if isMultiline {
            attr = textView.attributedText ?? NSAttributedString()
            rawNS = attr.string as NSString
        } else {
            attr = textField.attributedText ?? NSAttributedString(string: textField.text ?? "")
            rawNS = attr.string as NSString
        }
        let cursor = currentCursorLocation()
        guard let match = MobileComposerTriggerEngine.detect(in: rawNS, attributedText: attr, cursorLocation: cursor, triggers: triggers) else {
            activeTriggerMatch = nil
            dismissedTriggerKey = nil
            lastActionTriggerKey = nil
            lastDispatchedQueryKey = nil
            queryDebounceWorkItem?.cancel()
            queryDebounceWorkItem = nil
            onTriggerPopoverUpdate?(nil, [])
            return
        }

        let spanKey = "\(match.trigger.prefix)@\(match.replaceRange.location)"
        if dismissedTriggerKey == spanKey {
            activeTriggerMatch = nil
            onTriggerPopoverUpdate?(nil, [])
            return
        }
        activeTriggerMatch = match

        switch match.trigger.resolvedPresentation {
        case "action":
            onTriggerPopoverUpdate?(nil, [])
            guard allowSideEffects, !isBusy, lastActionTriggerKey != spanKey,
                  let actionID = match.trigger.action, !actionID.isEmpty else { return }
            lastActionTriggerKey = spanKey
            replaceBufferRange(match.replaceRange, with: NSAttributedString())
            activeTriggerMatch = nil
            onTriggerAction?(actionID, ["trigger": match.trigger.prefix])
        case "sheet":
            onTriggerPopoverUpdate?(nil, [])
            if allowSideEffects {
                let filtered = MobileComposerTriggerEngine.filter(items: match.trigger.items ?? [], query: match.query)
                onTriggerSheetRequest?(match, filtered)
                dispatchTriggerQuery(trigger: match.trigger, query: match.query)
            }
        default: // "popover"
            let filtered = MobileComposerTriggerEngine.filter(items: match.trigger.items ?? [], query: match.query)
            onTriggerPopoverUpdate?(match, filtered)
            if allowSideEffects {
                dispatchTriggerQuery(trigger: match.trigger, query: match.query)
            }
        }
    }

    private func tokenAttributedString(label: String, wireText: String, tintHex: String?) -> NSAttributedString {
        let chrome = MobileFormChrome(theme: currentTheme)
        let accent: UIColor
        if let tintHex, !tintHex.isEmpty {
            accent = MobileViewTreeHost.color(hex: tintHex)
        } else {
            accent = chrome.accentColor ?? tintColor ?? .systemBlue
        }
        let baseFont = UIFont.preferredFont(forTextStyle: .body)
        let boldFont = UIFont.systemFont(ofSize: baseFont.pointSize, weight: .semibold)
        let attrs: [NSAttributedString.Key: Any] = [
            .font: boldFont,
            .foregroundColor: accent,
            .backgroundColor: accent.withAlphaComponent(0.18),
            .composerTokenInsertText: wireText,
            .composerTokenID: UUID().uuidString
        ]
        return NSAttributedString(string: "\u{2009}\(label)\u{2009}", attributes: attrs)
    }

    @discardableResult
    private func replaceBufferRange(_ range: NSRange, with replacement: NSAttributedString) -> Bool {
        if isMultiline {
            let current = textView.attributedText ?? NSAttributedString()
            guard range.location != NSNotFound, NSMaxRange(range) <= current.length else { return false }
            let preview = NSMutableAttributedString(attributedString: current)
            preview.replaceCharacters(in: range, with: replacement)
            guard allowsTextChange(from: current, to: preview) else { return false }
            editRevision += 1
            let newCursor = range.location + replacement.length
            updatingAttributedText = true
            textView.attributedText = preview
            textView.selectedRange = NSRange(location: newCursor, length: 0)
            textView.typingAttributes = defaultTypingAttributes
            updatingAttributedText = false
            placeholderLabel.isHidden = preview.length > 0
            updateSendButtonState()
            updateTextViewHeight(notify: true)
            draftChanged()
            return true
        } else {
            let current = textField.attributedText ?? NSAttributedString(string: textField.text ?? "", attributes: defaultTypingAttributes)
            guard range.location != NSNotFound, NSMaxRange(range) <= current.length else { return false }
            let preview = NSMutableAttributedString(attributedString: current)
            preview.replaceCharacters(in: range, with: replacement)
            guard allowsTextChange(from: current, to: preview) else { return false }
            editRevision += 1
            let newCursor = range.location + replacement.length
            updatingAttributedText = true
            textField.attributedText = preview
            if let pos = textField.position(from: textField.beginningOfDocument, offset: newCursor) {
                textField.selectedTextRange = textField.textRange(from: pos, to: pos)
            }
            updatingAttributedText = false
            updateSendButtonState()
            return true
        }
    }

    private func allowsTextChange(from current: NSAttributedString, to next: NSAttributedString) -> Bool {
        let length = Self.serializeAttributedText(next).unicodeScalars.count
        return length <= maxLength || length < Self.serializeAttributedText(current).unicodeScalars.count
    }

    func selectTriggerItem(_ item: MobileComposerTriggerItem, explicitMatch: MobileComposerTriggerEngine.Match? = nil) {
        guard !isDisabled, !sending, let match = explicitMatch ?? activeTriggerMatch else { return }
        queryDebounceWorkItem?.cancel()
        queryDebounceWorkItem = nil
        activeTriggerMatch = nil
        dismissedTriggerKey = nil
        lastDispatchedQueryKey = nil
        onTriggerPopoverUpdate?(nil, [])

        let currentNS: NSString = isMultiline ? ((textView.text ?? "") as NSString) : ((textField.text ?? "") as NSString)
        let afterIndex = NSMaxRange(match.replaceRange)
        let nextIsWhitespace: Bool
        if afterIndex < currentNS.length {
            let ch = currentNS.character(at: afterIndex)
            nextIsWhitespace = (ch == 0x20 || ch == 0x09 || ch == 0x0A || ch == 0x0D)
        } else {
            nextIsWhitespace = false
        }

        let insertText = item.insertText ?? ""
        let tokenLabel = item.tokenLabel ?? ""

        if !insertText.isEmpty {
            let replacement = NSMutableAttributedString()
            if !tokenLabel.isEmpty {
                let endsWithSpace = insertText.hasSuffix(" ")
                let wire = endsWithSpace ? String(insertText.dropLast()) : insertText
                replacement.append(tokenAttributedString(label: tokenLabel, wireText: wire, tintHex: item.tint))
                if endsWithSpace || (!insertText.hasSuffix("\n") && !nextIsWhitespace) {
                    replacement.append(NSAttributedString(string: " ", attributes: defaultTypingAttributes))
                }
            } else {
                replacement.append(NSAttributedString(string: insertText, attributes: defaultTypingAttributes))
            }
            replaceBufferRange(match.replaceRange, with: replacement)
        } else {
            // Action-only item: remove the trigger query cleanly from the buffer.
            replaceBufferRange(match.replaceRange, with: NSAttributedString())
        }

        if let actionID = item.action, !actionID.isEmpty, !isBusy {
            var payload = item.values ?? [:]
            payload["trigger"] = match.trigger.prefix
            payload["itemId"] = item.id
            onTriggerAction?(actionID, payload)
        }
    }

    private func expandedTokenRange(for range: NSRange, in attributed: NSAttributedString) -> NSRange? {
        guard attributed.length > 0, range.location != NSNotFound, NSMaxRange(range) <= attributed.length else { return nil }
        var union: NSRange?
        let checkRange: NSRange
        if range.length > 0 {
            checkRange = range
        } else if range.location < attributed.length {
            // Typing directly inside a token expands only if strictly inside (not at boundaries).
            var eff = NSRange(location: 0, length: 0)
            if attributed.attribute(.composerTokenInsertText, at: range.location, effectiveRange: &eff) != nil,
               range.location > eff.location && range.location < NSMaxRange(eff) {
                return eff
            }
            return nil
        } else {
            return nil
        }
        var idx = checkRange.location
        let end = NSMaxRange(checkRange)
        while idx < end {
            var eff = NSRange(location: 0, length: 0)
            let val = attributed.attribute(.composerTokenInsertText, at: idx, effectiveRange: &eff)
            if val != nil {
                union = union.map { NSUnionRange($0, eff) } ?? eff
            }
            idx = max(idx + 1, NSMaxRange(eff))
        }
        return union
    }

    @objc private func textDidChange() {
        guard !updatingAttributedText else { return }
        editRevision += 1
        stopDictationIfActive()
        updateSendButtonState()
        evaluateTriggers(allowSideEffects: true)
    }

    private func updateTextViewHeight(notify: Bool) {
        let lineHeight = textView.font?.lineHeight ?? 22
        let verticalInset = textView.textContainerInset.top + textView.textContainerInset.bottom
        let minHeight: CGFloat = max(34, ceil(lineHeight) + verticalInset)
        let maxHeight: CGFloat = ceil(lineHeight * 5) + verticalInset
        let width = textView.bounds.width > 20 ? textView.bounds.width : max(200, bounds.width - 44)
        let fitting = textView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude)).height
        let clamped = min(maxHeight, max(minHeight, ceil(fitting)))
        let needsScroll = fitting > maxHeight + 1
        if textView.isScrollEnabled != needsScroll {
            textView.isScrollEnabled = needsScroll
        }
        if abs(textViewHeightConstraint.constant - clamped) > 0.5 {
            textViewHeightConstraint.constant = clamped
            invalidateIntrinsicContentSize()
            if notify && abs(lastReportedTextViewHeight - clamped) > 0.5 {
                lastReportedTextViewHeight = clamped
                onHeightChange?()
            } else {
                lastReportedTextViewHeight = clamped
            }
        }
    }

    private func updateSendButtonState() {
        let text = currentSerializedText.trimmingCharacters(in: .whitespacesAndNewlines)
        let enabled = (!text.isEmpty || allowsEmpty) && text.unicodeScalars.count <= maxLength && !sending && !isBusy && !isDisabled
        let chrome = MobileFormChrome(theme: currentTheme)
        sendButton.isEnabled = enabled
        sendButton.alpha = sending ? 0 : 1
        if enabled {
            let accent = tintColor ?? .systemBlue
            sendButton.backgroundColor = accent
            sendButton.tintColor = MobileFormChrome.isDarkColor(accent, appearance: nil) ? .white : .black
        } else {
            sendButton.backgroundColor = chrome.border.withAlphaComponent(0.35)
            sendButton.tintColor = .tertiaryLabel
        }
        if sending {
            spinner.startAnimating()
        } else {
            spinner.stopAnimating()
        }
    }

    private func submitCurrentText() {
        guard !sending, !isBusy, !isDisabled else { return }
        stopDictationIfActive()
        if isMultiline && textView.markedTextRange != nil { return }
        let trimmed = currentSerializedText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty || allowsEmpty, trimmed.unicodeScalars.count <= maxLength else { return }
        dismissActiveTrigger()
        onSend?(trimmed)
    }

    func textField(_ textField: UITextField, shouldChangeCharactersIn range: NSRange, replacementString string: String) -> Bool {
        guard !sending && !isDisabled else { return false }
        let attr = textField.attributedText ?? NSAttributedString(string: textField.text ?? "", attributes: defaultTypingAttributes)
        guard range.location != NSNotFound, NSMaxRange(range) <= attr.length else { return false }
        if let tokenRange = expandedTokenRange(for: range, in: attr) {
            let target = NSUnionRange(range, tokenRange)
            let replacement = NSAttributedString(string: string, attributes: defaultTypingAttributes)
            if replaceBufferRange(target, with: replacement) {
                evaluateTriggers(allowSideEffects: true)
            }
            return false
        }
        let preview = NSMutableAttributedString(attributedString: attr)
        preview.replaceCharacters(in: range, with: NSAttributedString(string: string, attributes: defaultTypingAttributes))
        return allowsTextChange(from: attr, to: preview)
    }

    func textFieldDidBeginEditing(_ textField: UITextField) {
        onFocus?()
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        submitCurrentText()
        return false
    }

    // MARK: - UITextViewDelegate (multiline composer)

    func textViewDidBeginEditing(_ textView: UITextView) {
        onFocus?()
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        guard !sending && !isDisabled else { return false }
        if textView.markedTextRange != nil { return true }
        let attr = textView.attributedText ?? NSAttributedString()
        guard range.location != NSNotFound, NSMaxRange(range) <= attr.length else { return false }
        // Atomic deletion/replacement when editing touches an inline token.
        if let tokenRange = expandedTokenRange(for: range, in: attr) {
            let target = NSUnionRange(range, tokenRange)
            let replacement = NSAttributedString(string: text, attributes: defaultTypingAttributes)
            if replaceBufferRange(target, with: replacement) {
                evaluateTriggers(allowSideEffects: true)
            }
            return false
        }
        // Reset typing attributes so typing adjacent to a token stays plain text.
        textView.typingAttributes = defaultTypingAttributes
        // Return inserts a newline in multiline mode; never submits.
        let preview = NSMutableAttributedString(attributedString: attr)
        preview.replaceCharacters(in: range, with: NSAttributedString(string: text, attributes: defaultTypingAttributes))
        return allowsTextChange(from: attr, to: preview)
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        guard !updatingAttributedText else { return }
        let attr = textView.attributedText ?? NSAttributedString()
        let sel = textView.selectedRange
        if sel.length == 0, sel.location != NSNotFound, sel.location < attr.length {
            var eff = NSRange(location: 0, length: 0)
            if attr.attribute(.composerTokenInsertText, at: sel.location, effectiveRange: &eff) != nil,
               sel.location > eff.location && sel.location < NSMaxRange(eff) {
                let mid = eff.location + eff.length / 2
                let snapped = sel.location <= mid ? eff.location : NSMaxRange(eff)
                updatingAttributedText = true
                textView.selectedRange = NSRange(location: snapped, length: 0)
                updatingAttributedText = false
            }
        }
        textView.typingAttributes = defaultTypingAttributes
        evaluateTriggers(allowSideEffects: false)
    }

    private func draftChanged() {
        guard editID == nil, textView.markedTextRange == nil else { return }
        onDraftChange?(currentSerializedText)
    }

    func textViewDidEndEditing(_ textView: UITextView) {
        onDraftLeave?()
    }

    func textViewDidChange(_ textView: UITextView) {
        guard !updatingAttributedText else { return }
        draftChanged()
        editRevision += 1
        stopDictationIfActive()
        // An IME can commit text past the limit. Keep it editable and disable Send until it fits.
        textView.typingAttributes = defaultTypingAttributes
        placeholderLabel.isHidden = !(textView.text ?? "").isEmpty
        updateSendButtonState()
        updateTextViewHeight(notify: true)
        evaluateTriggers(allowSideEffects: true)
    }
}

/// Floating suggestion popover shown directly above MobileComposerBar for
/// popover-presented composer triggers.
final class MobileComposerTriggerTray: UIView, UITableViewDataSource, UITableViewDelegate {
    var onSelect: ((MobileComposerTriggerItem) -> Void)?

    private let headerLabel = UILabel()
    private let divider = UIView()
    private let tableView = UITableView(frame: .zero, style: .plain)
    private var heightConstraint: NSLayoutConstraint!
    private var currentTheme: MobileScreenTheme?
    private var items: [MobileComposerTriggerItem] = []

    override init(frame: CGRect) {
        super.init(frame: frame)
        accessibilityIdentifier = "native.composer.trigger.popover"
        layer.cornerRadius = 16
        layer.cornerCurve = .continuous
        layer.borderWidth = MobileFormChrome.borderWidth
        layer.shadowColor = UIColor.black.cgColor
        layer.shadowOpacity = 0.16
        layer.shadowRadius = 12
        layer.shadowOffset = CGSize(width: 0, height: -2)
        clipsToBounds = false

        let container = UIView()
        container.translatesAutoresizingMaskIntoConstraints = false
        container.layer.cornerRadius = 16
        container.layer.cornerCurve = .continuous
        container.clipsToBounds = true
        addSubview(container)

        headerLabel.translatesAutoresizingMaskIntoConstraints = false
        headerLabel.font = .preferredFont(forTextStyle: .caption1)
        headerLabel.adjustsFontForContentSizeCategory = true
        headerLabel.isHidden = true

        divider.translatesAutoresizingMaskIntoConstraints = false
        divider.isHidden = true

        tableView.translatesAutoresizingMaskIntoConstraints = false
        tableView.backgroundColor = .clear
        tableView.separatorInset = UIEdgeInsets(top: 0, left: 12, bottom: 0, right: 12)
        tableView.rowHeight = UITableView.automaticDimension
        tableView.estimatedRowHeight = 46
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(MobileComposerTriggerItemCell.self, forCellReuseIdentifier: MobileComposerTriggerItemCell.reuseID)

        let stack = UIStackView(arrangedSubviews: [headerLabel, divider, tableView])
        stack.translatesAutoresizingMaskIntoConstraints = false
        stack.axis = .vertical
        stack.alignment = .fill
        stack.spacing = 0
        container.addSubview(stack)

        heightConstraint = tableView.heightAnchor.constraint(equalToConstant: 46)
        heightConstraint.priority = .defaultHigh

        NSLayoutConstraint.activate([
            container.topAnchor.constraint(equalTo: topAnchor),
            container.bottomAnchor.constraint(equalTo: bottomAnchor),
            container.leadingAnchor.constraint(equalTo: leadingAnchor),
            container.trailingAnchor.constraint(equalTo: trailingAnchor),

            stack.topAnchor.constraint(equalTo: container.topAnchor),
            stack.bottomAnchor.constraint(equalTo: container.bottomAnchor),
            stack.leadingAnchor.constraint(equalTo: container.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: container.trailingAnchor),

            divider.heightAnchor.constraint(equalToConstant: 0.5),
            heightConstraint
        ])
        applyTheme(nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func applyTheme(_ theme: MobileScreenTheme?) {
        currentTheme = theme
        let chrome = MobileFormChrome(theme: theme)
        overrideUserInterfaceStyle = chrome.interfaceStyle
        backgroundColor = chrome.surface
        layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
        headerLabel.textColor = chrome.secondaryTextColor
        divider.backgroundColor = chrome.divider
        tableView.separatorColor = chrome.divider
        tableView.reloadData()
    }

    func update(trigger: MobileComposerTrigger, items: [MobileComposerTriggerItem]) {
        self.items = items
        if let label = trigger.label, !label.isEmpty {
            headerLabel.text = "  \(label)"
            headerLabel.isHidden = false
            divider.isHidden = false
        } else {
            headerLabel.isHidden = true
            divider.isHidden = true
        }
        let estimated = min(220, max(46, CGFloat(items.count) * 48))
        heightConstraint.constant = estimated
        tableView.reloadData()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        guard traitCollection.hasDifferentColorAppearance(comparedTo: previousTraitCollection) else { return }
        applyTheme(currentTheme)
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { items.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: MobileComposerTriggerItemCell.reuseID, for: indexPath) as! MobileComposerTriggerItemCell
        cell.configure(items[indexPath.row], theme: currentTheme)
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        guard indexPath.row < items.count else { return }
        onSelect?(items[indexPath.row])
    }
}

final class MobileComposerTriggerItemCell: UITableViewCell {
    static let reuseID = "MobileComposerTriggerItemCell"

    private let iconView = UIImageView()
    private let titleLabel = UILabel()
    private let subtitleLabel = UILabel()
    private let badgeLabel = UILabel()
    private let badgePill = UIView()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        contentView.backgroundColor = .clear

        iconView.translatesAutoresizingMaskIntoConstraints = false
        iconView.contentMode = .scaleAspectFit
        iconView.setContentHuggingPriority(.required, for: .horizontal)

        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        titleLabel.font = .preferredFont(forTextStyle: .subheadline)
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.numberOfLines = 1

        subtitleLabel.translatesAutoresizingMaskIntoConstraints = false
        subtitleLabel.font = .preferredFont(forTextStyle: .caption1)
        subtitleLabel.adjustsFontForContentSizeCategory = true
        subtitleLabel.numberOfLines = 1

        let textStack = UIStackView(arrangedSubviews: [titleLabel, subtitleLabel])
        textStack.translatesAutoresizingMaskIntoConstraints = false
        textStack.axis = .vertical
        textStack.spacing = 1

        badgePill.translatesAutoresizingMaskIntoConstraints = false
        badgePill.layer.cornerRadius = 8
        badgePill.layer.cornerCurve = .continuous
        badgePill.setContentHuggingPriority(.required, for: .horizontal)
        badgePill.setContentCompressionResistancePriority(.required, for: .horizontal)

        badgeLabel.translatesAutoresizingMaskIntoConstraints = false
        badgeLabel.font = .preferredFont(forTextStyle: .caption2)
        badgeLabel.adjustsFontForContentSizeCategory = true
        badgeLabel.setContentHuggingPriority(.required, for: .horizontal)
        badgeLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        badgePill.addSubview(badgeLabel)

        let row = UIStackView(arrangedSubviews: [iconView, textStack, badgePill])
        row.translatesAutoresizingMaskIntoConstraints = false
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 10
        contentView.addSubview(row)

        NSLayoutConstraint.activate([
            iconView.widthAnchor.constraint(equalToConstant: 20),
            iconView.heightAnchor.constraint(equalToConstant: 20),
            badgeLabel.topAnchor.constraint(equalTo: badgePill.topAnchor, constant: 2),
            badgeLabel.bottomAnchor.constraint(equalTo: badgePill.bottomAnchor, constant: -2),
            badgeLabel.leadingAnchor.constraint(equalTo: badgePill.leadingAnchor, constant: 7),
            badgeLabel.trailingAnchor.constraint(equalTo: badgePill.trailingAnchor, constant: -7),
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 8),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -8),
            row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 12),
            row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -12)
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(_ item: MobileComposerTriggerItem, theme: MobileScreenTheme?) {
        let chrome = MobileFormChrome(theme: theme)
        accessibilityIdentifier = "native.composer.trigger.item.\(item.id)"
        accessibilityLabel = item.label
        let tintColor: UIColor
        if let hex = item.tint, !hex.isEmpty {
            tintColor = MobileViewTreeHost.color(hex: hex)
        } else {
            tintColor = chrome.accentColor ?? .systemBlue
        }
        if let sym = MobileComposerBar.symbolName(for: item.icon),
           let img = UIImage(systemName: sym, withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .medium)) {
            iconView.image = img
            iconView.tintColor = tintColor
            iconView.isHidden = false
        } else {
            iconView.image = nil
            iconView.isHidden = true
        }
        titleLabel.text = item.label
        titleLabel.textColor = chrome.textColor
        if let sub = item.subtitle, !sub.isEmpty {
            subtitleLabel.text = sub
            subtitleLabel.textColor = chrome.secondaryTextColor
            subtitleLabel.isHidden = false
        } else {
            subtitleLabel.text = nil
            subtitleLabel.isHidden = true
        }
        if let badge = item.badge, !badge.isEmpty {
            badgeLabel.text = badge
            badgeLabel.textColor = tintColor
            badgePill.backgroundColor = tintColor.withAlphaComponent(0.16)
            badgePill.isHidden = false
        } else {
            badgeLabel.text = nil
            badgePill.isHidden = true
        }
    }
}

/// Searchable modal sheet picker for composer triggers with presentation == "sheet".
final class MobileComposerTriggerSheetController: UIViewController, UITableViewDataSource, UITableViewDelegate {
    var onSelect: ((MobileComposerTriggerItem) -> Void)?
    var onCancel: (() -> Void)?
    var onQueryChange: ((String) -> Void)?

    let triggerPrefix: String
    private var trigger: MobileComposerTrigger
    private var allItems: [MobileComposerTriggerItem]
    private var filteredItems: [MobileComposerTriggerItem]
    private var currentTheme: MobileScreenTheme?
    private var currentLocalization: MobileScreenLocalization?
    private let titleLabel = UILabel()
    private let cancelButton = UIButton(type: .system)
    private let searchField = UITextField()
    private let tableView = UITableView(frame: .zero, style: .plain)

    init(trigger: MobileComposerTrigger, initialQuery: String, theme: MobileScreenTheme?, localization: MobileScreenLocalization? = nil) {
        self.trigger = trigger
        self.triggerPrefix = trigger.prefix
        self.allItems = trigger.items ?? []
        self.filteredItems = MobileComposerTriggerEngine.filter(items: self.allItems, query: initialQuery)
        self.currentTheme = theme
        self.currentLocalization = localization
        super.init(nibName: nil, bundle: nil)
        searchField.text = initialQuery
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.accessibilityIdentifier = "native.composer.trigger.sheet"

        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        titleLabel.font = .preferredFont(forTextStyle: .headline)
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.text = (trigger.label?.isEmpty == false) ? trigger.label : trigger.prefix

        cancelButton.translatesAutoresizingMaskIntoConstraints = false
        cancelButton.setTitle((currentLocalization ?? MobileScreenLocalization()).text("cancel", fallback: "Cancel"), for: .normal)
        cancelButton.accessibilityIdentifier = "native.composer.trigger.sheet.cancel"
        cancelButton.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            if self.presentingViewController != nil {
                self.dismiss(animated: true) { self.onCancel?() }
            } else {
                self.onCancel?()
            }
        }, for: .touchUpInside)

        let topBar = UIStackView(arrangedSubviews: [titleLabel, cancelButton])
        topBar.translatesAutoresizingMaskIntoConstraints = false
        topBar.axis = .horizontal
        topBar.alignment = .center
        topBar.distribution = .equalSpacing

        searchField.translatesAutoresizingMaskIntoConstraints = false
        searchField.accessibilityIdentifier = "native.composer.trigger.sheet.search"
        searchField.font = .preferredFont(forTextStyle: .body)
        searchField.adjustsFontForContentSizeCategory = true
        searchField.borderStyle = .none
        searchField.layer.cornerRadius = 10
        searchField.layer.cornerCurve = .continuous
        searchField.layer.borderWidth = MobileFormChrome.borderWidth
        let pad = UIView(frame: CGRect(x: 0, y: 0, width: 10, height: 36))
        searchField.leftView = pad
        searchField.leftViewMode = .always
        searchField.clearButtonMode = .whileEditing
        searchField.addTarget(self, action: #selector(searchChanged), for: .editingChanged)

        tableView.translatesAutoresizingMaskIntoConstraints = false
        tableView.backgroundColor = .clear
        tableView.rowHeight = UITableView.automaticDimension
        tableView.estimatedRowHeight = 52
        tableView.dataSource = self
        tableView.delegate = self
        tableView.register(MobileComposerTriggerItemCell.self, forCellReuseIdentifier: MobileComposerTriggerItemCell.reuseID)

        view.addSubview(topBar)
        view.addSubview(searchField)
        view.addSubview(tableView)

        NSLayoutConstraint.activate([
            topBar.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 14),
            topBar.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 16),
            topBar.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -16),

            searchField.topAnchor.constraint(equalTo: topBar.bottomAnchor, constant: 12),
            searchField.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 16),
            searchField.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -16),
            searchField.heightAnchor.constraint(equalToConstant: 38),

            tableView.topAnchor.constraint(equalTo: searchField.bottomAnchor, constant: 8),
            tableView.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            tableView.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            tableView.bottomAnchor.constraint(equalTo: view.bottomAnchor)
        ])

        applyTheme(currentTheme, localization: currentLocalization)
    }

    func applyTheme(_ theme: MobileScreenTheme?) {
        applyTheme(theme, localization: currentLocalization)
    }

    func applyTheme(_ theme: MobileScreenTheme?, localization: MobileScreenLocalization?) {
        currentTheme = theme
        currentLocalization = localization
        let chrome = MobileFormChrome(theme: theme, localization: currentLocalization)
        overrideUserInterfaceStyle = chrome.interfaceStyle
        if let canvas = chrome.canvas {
            view.backgroundColor = canvas
        } else {
            view.backgroundColor = .systemBackground
        }
        titleLabel.textColor = chrome.textColor
        cancelButton.setTitle(chrome.localization.text("cancel", fallback: "Cancel"), for: .normal)
        cancelButton.tintColor = chrome.accentColor ?? .systemBlue
        searchField.backgroundColor = chrome.surface
        searchField.textColor = chrome.textColor
        searchField.tintColor = chrome.accentColor
        searchField.layer.borderColor = chrome.border.resolvedColor(with: traitCollection).cgColor
        searchField.keyboardAppearance = MobileFormChrome.resolvedKeyboardAppearance(chrome, traits: traitCollection)
        MobileFormChrome.setPlaceholder(searchField, text: chrome.localization.text("search", fallback: "Search…"), color: chrome.placeholderColor)
        tableView.separatorColor = chrome.divider
        tableView.reloadData()
    }

    func update(trigger: MobileComposerTrigger, items: [MobileComposerTriggerItem]) {
        self.trigger = trigger
        self.allItems = items
        filteredItems = MobileComposerTriggerEngine.filter(items: allItems, query: searchField.text ?? "")
        if isViewLoaded {
            tableView.reloadData()
        }
    }

    @objc private func searchChanged() {
        let q = searchField.text ?? ""
        filteredItems = MobileComposerTriggerEngine.filter(items: allItems, query: q)
        tableView.reloadData()
        onQueryChange?(q)
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { filteredItems.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: MobileComposerTriggerItemCell.reuseID, for: indexPath) as! MobileComposerTriggerItemCell
        cell.configure(filteredItems[indexPath.row], theme: currentTheme)
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        guard indexPath.row < filteredItems.count else { return }
        onSelect?(filteredItems[indexPath.row])
    }
}
