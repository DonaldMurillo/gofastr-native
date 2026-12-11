import AppKit

/// Validates a renderer-side secondary window target route against nativeui's
/// literal-route contract (leading slash, no query/fragment/params/control chars).
func macValidWindowRoute(_ route: String) -> Bool {
    guard !route.isEmpty, route.hasPrefix("/"), route.utf8.count <= 256 else { return false }
    for scalar in route.unicodeScalars {
        if scalar.properties.isWhitespace || CharacterSet.controlCharacters.contains(scalar) {
            return false
        }
        switch scalar {
        case "?", "#", "\\", "{", "}":
            return false
        default:
            break
        }
    }
    return true
}

enum MacWindowRole: Equatable {
    case primary
    case secondary
}

/// Internal hooks that keep production behavior on AppKit sheets and app
/// lifecycle while allowing deterministic multi-window testing.
struct MacWindowHooks {
    var makeFilePanel: () -> MacFilePanel = { MacFilePanel() }
    var makeShare: () -> MacShare = { MacShare() }
    var services: MacDesktopServices = MacDesktopServices()
    var isForeground: (NSWindow) -> Bool = { NSApp.isActive && $0.isKeyWindow }
    var askLeave: ((NSWindow, MacLeavePrompt, Bool, @escaping (String) -> Void) -> Void)? = nil
    var presentError: ((NSWindow?, String) -> Void)? = nil
    var terminate: () -> Void = { NSApp.terminate(nil) }
    var replyTerminate: (Bool) -> Void = { NSApp.reply(toApplicationShouldTerminate: $0) }
    var maxSecondaryWindows: Int = MacWindowCoordinator.defaultMaxSecondaryWindows
}

/// Coordinates secondary windows owned by a primary GofastrMacRenderer.
/// Each secondary window runs its own independent nativeui connection,
/// navigation stack, draft editing state, sheets, and dialog ownership.
final class MacWindowCoordinator {
    static let defaultMaxSecondaryWindows = 8

    struct Entry {
        let initialRoute: String
        let renderer: GofastrMacRenderer
    }

    private weak var primary: GofastrMacRenderer?
    private let backend: GofastrMacBackend
    private let hooks: MacWindowHooks
    let maxSecondaryWindows: Int
    private(set) var secondaries: [Entry] = []
    private var closingAll = false
    private let pendingDisconnects = DispatchGroup()

    init(primary: GofastrMacRenderer, backend: GofastrMacBackend, hooks: MacWindowHooks) {
        self.primary = primary
        self.backend = backend
        self.hooks = hooks
        self.maxSecondaryWindows = max(1, hooks.maxSecondaryWindows)
    }

    var hasBusyOrBlockedSecondary: Bool {
        secondaries.contains { $0.renderer.blocksAppClose }
    }

    var hasAnyDirtySecondary: Bool {
        secondaries.contains { $0.renderer.hasUnsavedEdits }
    }

    var isClosingAll: Bool { closingAll }

    /// Opens route in a new secondary window, or activates the existing window
    /// already opened for route. Enforces the bounded secondary-window cap.
    func openSecondary(route: String, requestedBy requester: GofastrMacRenderer,
                       ready: @escaping (Result<GofastrMacRenderer, Error>) -> Void) {
        guard let primary, !closingAll, !primary.isClosingOrClosed else {
            return ready(.failure(MacFailure(message: "The app is closing.")))
        }
        guard primary.secondaryWindowsEnabled else {
            return ready(.failure(MacFailure(message: "Secondary windows are unavailable in this app.")))
        }
        guard macValidWindowRoute(route) else {
            return ready(.failure(MacFailure(message: "That window route is invalid.")))
        }
        if let existing = secondaries.first(where: { $0.initialRoute == route }) {
            if existing.renderer.isStarted {
                existing.renderer.activateWindow()
            }
            return ready(.success(existing.renderer))
        }
        guard secondaries.count < maxSecondaryWindows else {
            return ready(.failure(MacFailure(message: "Close an open secondary window first.")))
        }
        let secondary = GofastrMacRenderer(
            role: .secondary,
            coordinator: self,
            backend: backend,
            filePanel: hooks.makeFilePanel(),
            services: hooks.services,
            share: hooks.makeShare(),
            hooks: hooks
        )
        secondaries.append(Entry(initialRoute: route, renderer: secondary))
        secondary.startSecondary(
            directory: primary.dataDirectoryPath,
            route: route,
            title: primary.appTitle,
            anchorWindow: requester.hostWindow ?? primary.hostWindow
        ) { [weak self, weak primary, weak secondary] result in
            guard let self, let secondary else {
                return ready(.failure(MacFailure(message: "The window closed before opening.")))
            }
            switch result {
            case .success:
                guard let primary, !self.closingAll, !primary.isClosingOrClosed,
                      self.secondaries.contains(where: { $0.renderer === secondary }) else {
                    secondary.forceCloseAndDisconnect(sync: true)
                    self.secondaryDidClose(secondary)
                    return ready(.failure(MacFailure(message: "The app is closing.")))
                }
                secondary.presentReadyWindow()
                ready(.success(secondary))
            case .failure(let error):
                secondary.forceCloseAndDisconnect(sync: true)
                self.secondaryDidClose(secondary)
                ready(.failure(error))
            }
        }
    }

    /// Prompts and closes every open secondary window (each through its own
    /// unsaved-draft guard) before checking the primary window's edits.
    /// Cancelling on any window stops the close and leaves remaining windows open.
    func requestPrimaryClose(proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        guard let primary, !closingAll, !primary.blocksAppClose, !hasBusyOrBlockedSecondary else {
            return cancelled()
        }
        closingAll = true
        closeNextSecondary(proceed: proceed, cancelled: cancelled)
    }

    private func closeNextSecondary(proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        guard let primary else {
            closingAll = false
            return cancelled()
        }
        guard let entry = secondaries.last(where: { $0.renderer.hasUnsavedEdits }) else {
            primary.checkLeaveBeforeClose(proceed: { [weak self] in
                guard let self else { return }
                self.closeAllSecondariesImmediately()
                self.closingAll = false
                proceed()
            }, cancelled: { [weak self] in
                self?.closingAll = false
                cancelled()
            })
            return
        }
        let renderer = entry.renderer
        renderer.activateWindow()
        renderer.checkLeaveBeforeClose(proceed: { [weak self] in
            renderer.closeAfterLeaveApproved()
            self?.closeNextSecondary(proceed: proceed, cancelled: cancelled)
        }, cancelled: { [weak self] in
            self?.closingAll = false
            cancelled()
        })
    }

    func secondaryDidClose(_ renderer: GofastrMacRenderer) {
        secondaries.removeAll { $0.renderer === renderer }
    }

    /// Immediately closes and disconnects every open secondary window without
    /// prompting. Used during programmatic primary close or app termination.
    func closeAllSecondariesImmediately() {
        let open = secondaries
        secondaries.removeAll()
        for entry in open {
            entry.renderer.forceCloseAndDisconnect(sync: !entry.renderer.isBusy)
        }
    }

    /// Finds the renderer owning the current key window (or a sheet or panel
    /// attached to it) for app-wide menu commands such as Go -> Back.
    func activeRenderer(for keyWindow: NSWindow?) -> GofastrMacRenderer? {
        if let keyWindow, let match = secondaries.first(where: { $0.renderer.ownsWindow(keyWindow) }) {
            return match.renderer
        }
        return primary
    }

    func trackPendingDisconnect(on queue: DispatchQueue, work: @escaping () -> Void) {
        pendingDisconnects.enter()
        queue.async { [pendingDisconnects] in
            defer { pendingDisconnects.leave() }
            work()
        }
    }

    func waitForPendingDisconnects() {
        pendingDisconnects.wait()
    }
}
