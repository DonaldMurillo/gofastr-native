import AppKit

/// Wire entry for `Screen.NotificationAreaMenu`.
struct MacMenuEntry: Decodable, Equatable {
    let actionId: String
    let label: String
}

/// Maximum number of screen actions shown in the status-item menu, matching
/// `nativeui`'s menu entry cap.
let macStatusItemMaxActions = 32

/// Validates a plain-text status-item title or menu label. Rejects blank text
/// and control characters.
func macValidStatusLabel(_ value: String) -> String? {
    let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty,
          !value.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
        return nil
    }
    return trimmed
}

/// Validates a screen action identifier for status-item dispatch.
func macValidStatusActionID(_ value: String) -> String? {
    let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, trimmed == value,
          !value.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
        return nil
    }
    return value
}

/// One projected screen action shown in the status-item menu.
struct MacStatusItemAction: Equatable {
    let id: String
    let label: String
    let primary: Bool
    let disabled: Bool
}

/// Projects the active screen's actions for the menu-bar item. When Go declares
/// `notificationAreaMenu`, those entries are validated against `screen.actions`
/// in their declared order. Otherwise `screen.actions` are projected with
/// primary actions first, preserving relative order, skipping blank or invalid
/// labels, deduplicating IDs, and capping at `macStatusItemMaxActions`.
func macStatusItemActions(for screen: MacScreen) -> [MacStatusItemAction] {
    var declaredByID: [String: MacAction] = [:]
    var orderedDeclared: [MacAction] = []
    for action in screen.actions ?? [] {
        guard let id = macValidStatusActionID(action.id), declaredByID[id] == nil else { continue }
        declaredByID[id] = action
        orderedDeclared.append(action)
    }

    if let custom = screen.notificationAreaMenu, !custom.isEmpty {
        var result: [MacStatusItemAction] = []
        var seen: Set<String> = []
        for entry in custom {
            guard result.count < macStatusItemMaxActions,
                  let id = macValidStatusActionID(entry.actionId),
                  let label = macValidStatusLabel(entry.label),
                  let action = declaredByID[id],
                  seen.insert(id).inserted else { continue }
            result.append(MacStatusItemAction(
                id: id,
                label: label,
                primary: action.primary == true,
                disabled: action.disabled == true
            ))
        }
        return result
    }

    var primaries: [MacStatusItemAction] = []
    var others: [MacStatusItemAction] = []
    for action in orderedDeclared {
        guard let label = macValidStatusLabel(action.label) else { continue }
        let projected = MacStatusItemAction(
            id: action.id,
            label: label,
            primary: action.primary == true,
            disabled: action.disabled == true
        )
        if projected.primary {
            primaries.append(projected)
        } else {
            others.append(projected)
        }
    }
    return Array((primaries + others).prefix(macStatusItemMaxActions))
}

// MARK: - Status bar host seam

/// Handle for one installed status-bar item.
protocol MacStatusItemHandle: AnyObject {
    var menu: NSMenu? { get set }
    func configure(title: String, toolTip: String, accessibilityLabel: String)
}

/// System status-bar integration seam so automated tests can exercise the
/// lifecycle and menu without touching the live macOS menu bar.
protocol MacStatusBarHost: AnyObject {
    func makeStatusItem() -> MacStatusItemHandle
    func removeStatusItem(_ item: MacStatusItemHandle)
    func activateApp()
}

final class MacSystemStatusItemHandle: MacStatusItemHandle {
    let statusItem: NSStatusItem

    init(statusItem: NSStatusItem) {
        self.statusItem = statusItem
    }

    var menu: NSMenu? {
        get { statusItem.menu }
        set { statusItem.menu = newValue }
    }

    func configure(title: String, toolTip: String, accessibilityLabel: String) {
        guard let button = statusItem.button else { return }
        button.title = title
        button.toolTip = toolTip
        button.setAccessibilityLabel(accessibilityLabel)
    }
}

final class MacSystemStatusBarHost: MacStatusBarHost {
    private let statusBar: NSStatusBar

    init(statusBar: NSStatusBar = .system) {
        self.statusBar = statusBar
    }

    func makeStatusItem() -> MacStatusItemHandle {
        MacSystemStatusItemHandle(statusItem: statusBar.statusItem(withLength: NSStatusItem.variableLength))
    }

    func removeStatusItem(_ item: MacStatusItemHandle) {
        guard let handle = item as? MacSystemStatusItemHandle else { return }
        handle.statusItem.menu = nil
        statusBar.removeStatusItem(handle.statusItem)
    }

    func activateApp() {
        if NSApp.isHidden { NSApp.unhide(nil) }
        NSApp.activate(ignoringOtherApps: true)
    }
}

/// Restores the main window if miniaturized or hidden, activates the app, and
/// brings the frontmost window (or active sheet/modal window) forward without
/// discarding focus or drafts.
func macActivateStatusWindow(main mainWindow: NSWindow, front frontWindow: NSWindow, host: MacStatusBarHost) {
    if mainWindow.isMiniaturized { mainWindow.deminiaturize(nil) }
    if frontWindow !== mainWindow { mainWindow.orderFront(nil) }
    host.activateApp()
    frontWindow.makeKeyAndOrderFront(nil)
}

// MARK: - Status item state and controller

/// Identifies the active front pane in the main window that supplied screen actions.
struct MacStatusItemPane: Equatable {
    let column: MacColumn
    let instance: String
    let route: String
}

/// Snapshot of renderer eligibility used to build and validate the status-item menu.
struct MacStatusItemState: Equatable {
    let windowAvailable: Bool
    let canDispatchScreenActions: Bool
    let canClose: Bool
    let activePane: MacStatusItemPane?
    let actions: [MacStatusItemAction]

    static let unavailable = MacStatusItemState(
        windowAvailable: false,
        canDispatchScreenActions: false,
        canClose: false,
        activePane: nil,
        actions: []
    )
}

final class MacStatusItemActionToken: NSObject {
    let itemGeneration: UInt64
    let menuToken: UInt64
    let pane: MacStatusItemPane
    let actionID: String

    init(itemGeneration: UInt64, menuToken: UInt64, pane: MacStatusItemPane, actionID: String) {
        self.itemGeneration = itemGeneration
        self.menuToken = menuToken
        self.pane = pane
        self.actionID = actionID
    }
}

final class MacStatusItemCommandToken: NSObject {
    let itemGeneration: UInt64
    let menuToken: UInt64

    init(itemGeneration: UInt64, menuToken: UInt64) {
        self.itemGeneration = itemGeneration
        self.menuToken = menuToken
    }
}

private final class MacStatusItemSnapshot {
    let menuToken: UInt64
    let state: MacStatusItemState
    var actionStale = false
    var closeStale = false

    init(menuToken: UInt64, state: MacStatusItemState) {
        self.menuToken = menuToken
        self.state = state
    }

    func matchesForAction(_ live: MacStatusItemState) -> Bool {
        !actionStale && live.canDispatchScreenActions && state.canDispatchScreenActions &&
            live.activePane == state.activePane && live.actions == state.actions
    }

    func matchesForClose(_ live: MacStatusItemState) -> Bool {
        !closeStale && live.canClose && state.canClose
    }
}

/// Owns one menu-bar `NSStatusItem` and keeps its menu synchronized with the
/// renderer's front pane, modal/busy gating, and stale-click protection.
final class MacStatusItemController: NSObject, NSMenuDelegate {
    static let showItemID = NSUserInterfaceItemIdentifier("gofastr.status.show")
    static let closeItemID = NSUserInterfaceItemIdentifier("gofastr.status.close")
    static let actionItemPrefix = "gofastr.status.action."

    let host: MacStatusBarHost
    var currentState: () -> MacStatusItemState = { .unavailable }
    var onShow: (() -> Void)?
    var onAction: ((MacStatusItemActionToken) -> Void)?
    var onClose: (() -> Void)?

    private(set) var item: MacStatusItemHandle?
    private(set) var appName: String?
    private(set) var generation: UInt64 = 0
    private var menuToken: UInt64 = 0
    private let menu = NSMenu()
    private var currentSnapshot: MacStatusItemSnapshot?
    private var openSnapshot: MacStatusItemSnapshot?
    private var isMenuOpen = false
    private var needsRebuildAfterClose = false

    init(host: MacStatusBarHost = MacSystemStatusBarHost()) {
        self.host = host
        super.init()
        menu.autoenablesItems = false
    }

    deinit {
        if let handle = item {
            item = nil
            if Thread.isMainThread {
                menu.delegate = nil
                menu.removeAllItems()
                handle.menu = nil
                host.removeStatusItem(handle)
            } else {
                let host = self.host
                DispatchQueue.main.async {
                    handle.menu = nil
                    host.removeStatusItem(handle)
                }
            }
        }
    }

    func install(appName rawName: String) {
        uninstall()
        guard let validName = macValidStatusLabel(rawName) else { return }
        generation &+= 1
        appName = validName
        let handle = host.makeStatusItem()
        handle.configure(title: validName, toolTip: validName, accessibilityLabel: validName)
        menu.delegate = self
        handle.menu = menu
        item = handle
        rebuildMenu(with: currentState())
    }

    func uninstall() {
        guard let handle = item else { return }
        item = nil
        generation &+= 1
        openSnapshot = nil
        currentSnapshot = nil
        isMenuOpen = false
        needsRebuildAfterClose = false
        menu.delegate = nil
        menu.removeAllItems()
        handle.menu = nil
        host.removeStatusItem(handle)
    }

    /// Synchronizes the status-item menu with the renderer's current state.
    /// While the menu is open, state changes mark the open snapshot stale
    /// instead of mutating items mid-track, then rebuild once it closes.
    func sync() {
        guard item != nil else { return }
        let state = currentState()
        if isMenuOpen {
            if let open = openSnapshot {
                if !open.matchesForAction(state) { open.actionStale = true }
                if !open.matchesForClose(state) { open.closeStale = true }
            }
            needsRebuildAfterClose = true
            return
        }
        if currentSnapshot?.state == state { return }
        if let previous = currentSnapshot,
           previous.state.activePane == state.activePane,
           previous.state.actions == state.actions {
            updateMenuEligibility(with: state)
            return
        }
        rebuildMenu(with: state)
    }

    private func updateMenuEligibility(with state: MacStatusItemState) {
        guard item != nil else { return }
        menuToken &+= 1
        currentSnapshot = MacStatusItemSnapshot(menuToken: menuToken, state: state)
        let commandToken = MacStatusItemCommandToken(itemGeneration: generation, menuToken: menuToken)
        var actionIndex = 0
        for entry in menu.items {
            if entry.isSeparatorItem { continue }
            if entry.identifier == Self.showItemID {
                entry.isEnabled = state.windowAvailable
                entry.representedObject = commandToken
            } else if entry.identifier == Self.closeItemID {
                entry.isEnabled = state.canClose
                entry.representedObject = commandToken
            } else if let pane = state.activePane, actionIndex < state.actions.count {
                let action = state.actions[actionIndex]
                actionIndex += 1
                entry.isEnabled = state.canDispatchScreenActions && !action.disabled
                entry.representedObject = MacStatusItemActionToken(
                    itemGeneration: generation,
                    menuToken: menuToken,
                    pane: pane,
                    actionID: action.id
                )
            }
        }
    }

    /// Re-checks whether a previously admitted action token is still valid
    /// against the current registration generation and live renderer state.
    func isActionStillEligible(_ token: MacStatusItemActionToken) -> Bool {
        guard item != nil, token.itemGeneration == generation else { return false }
        let live = currentState()
        guard live.canDispatchScreenActions, live.activePane == token.pane else { return false }
        return live.actions.contains { $0.id == token.actionID && !$0.disabled }
    }

    private func rebuildMenu(with state: MacStatusItemState) {
        menu.removeAllItems()
        guard item != nil, let appName else { return }
        menuToken &+= 1
        let snapshot = MacStatusItemSnapshot(menuToken: menuToken, state: state)
        currentSnapshot = snapshot

        let commandToken = MacStatusItemCommandToken(itemGeneration: generation, menuToken: menuToken)

        let showItem = NSMenuItem(title: "Show \(appName)", action: #selector(runShow(_:)), keyEquivalent: "")
        showItem.identifier = Self.showItemID
        showItem.target = self
        showItem.isEnabled = state.windowAvailable
        showItem.representedObject = commandToken
        menu.addItem(showItem)

        if let pane = state.activePane, !state.actions.isEmpty {
            menu.addItem(.separator())
            for action in state.actions {
                let entry = NSMenuItem(title: action.label, action: #selector(runScreenAction(_:)), keyEquivalent: "")
                entry.identifier = NSUserInterfaceItemIdentifier(Self.actionItemPrefix + action.id)
                entry.target = self
                entry.isEnabled = state.canDispatchScreenActions && !action.disabled
                entry.representedObject = MacStatusItemActionToken(
                    itemGeneration: generation,
                    menuToken: menuToken,
                    pane: pane,
                    actionID: action.id
                )
                menu.addItem(entry)
            }
            menu.addItem(.separator())
        }

        let closeItem = NSMenuItem(title: "Close \(appName)", action: #selector(runClose(_:)), keyEquivalent: "")
        closeItem.identifier = Self.closeItemID
        closeItem.target = self
        closeItem.isEnabled = state.canClose
        closeItem.representedObject = commandToken
        menu.addItem(closeItem)
    }

    // MARK: NSMenuDelegate

    func menuNeedsUpdate(_ menu: NSMenu) {
        guard item != nil else {
            menu.removeAllItems()
            return
        }
        openSnapshot = nil
        needsRebuildAfterClose = false
        rebuildMenu(with: currentState())
    }

    func menuWillOpen(_ menu: NSMenu) {
        guard item != nil else { return }
        isMenuOpen = true
        needsRebuildAfterClose = false
        openSnapshot = currentSnapshot
    }

    func menuDidClose(_ menu: NSMenu) {
        isMenuOpen = false
        let closedToken = openSnapshot?.menuToken
        // AppKit sends menuDidClose right before dispatching the chosen item's
        // action. Defer clearing openSnapshot and rebuilding until the next
        // turn so the chosen item still validates against the snapshot it came from.
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if self.openSnapshot?.menuToken == closedToken { self.openSnapshot = nil }
            if !self.isMenuOpen, self.needsRebuildAfterClose {
                self.needsRebuildAfterClose = false
                self.sync()
            }
        }
    }

    // MARK: Validation & dispatch

    private func validateActionToken(_ token: MacStatusItemActionToken) -> Bool {
        guard item != nil, token.itemGeneration == generation else { return false }
        if let open = openSnapshot, open.menuToken == token.menuToken {
            guard !open.actionStale else { return false }
        } else {
            guard let current = currentSnapshot, current.menuToken == token.menuToken, !current.actionStale else {
                return false
            }
        }
        return isActionStillEligible(token)
    }

    private func validateCloseToken(_ token: MacStatusItemCommandToken) -> Bool {
        guard item != nil, token.itemGeneration == generation else { return false }
        if let open = openSnapshot, open.menuToken == token.menuToken {
            guard !open.closeStale else { return false }
        } else {
            guard let current = currentSnapshot, current.menuToken == token.menuToken, !current.closeStale else {
                return false
            }
        }
        return currentState().canClose
    }

    @objc private func runShow(_ sender: NSMenuItem) {
        guard item != nil,
              let token = sender.representedObject as? MacStatusItemCommandToken,
              token.itemGeneration == generation,
              currentState().windowAvailable else { return }
        openSnapshot = nil
        onShow?()
    }

    @objc private func runScreenAction(_ sender: NSMenuItem) {
        guard let token = sender.representedObject as? MacStatusItemActionToken,
              validateActionToken(token) else { return }
        openSnapshot = nil
        onAction?(token)
    }

    @objc private func runClose(_ sender: NSMenuItem) {
        guard let token = sender.representedObject as? MacStatusItemCommandToken,
              validateCloseToken(token) else { return }
        openSnapshot = nil
        onClose?()
    }
}
