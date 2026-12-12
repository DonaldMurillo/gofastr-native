import AppKit

// MARK: - Wire types

struct MacMenuGroup: Decodable, Equatable {
    let label: String
    let entries: [MacMenuEntry]
}

struct MacMenuEntry: Decodable, Equatable {
    let actionId: String
    let label: String
}

// MARK: - Shortcuts

/// A screen action keyboard shortcut mapped from nativeui's desktop chord
/// ("Ctrl+S" or "Ctrl+Shift+S") to a macOS Command key equivalent.
struct MacShortcut: Equatable, Hashable {
    /// Single uppercase ASCII letter ("A"..."Z").
    let letter: String
    let shift: Bool

    /// Lowercase key equivalent for AppKit NSMenuItem matching.
    var keyEquivalent: String { letter.lowercased() }

    /// AppKit modifier mask: Command, plus Shift when declared.
    var modifierMask: NSEvent.ModifierFlags {
        shift ? [.command, .shift] : [.command]
    }

    /// Canonical nativeui wire representation.
    var wire: String {
        shift ? "Ctrl+Shift+\(letter)" : "Ctrl+\(letter)"
    }

    /// Letters reserved by nativeui for keyboard editing and control input.
    /// Includes A, C, H, M, V, X, Z (Select All, Copy, Hide, Minimize,
    /// Paste, Cut, Undo/Redo on macOS).
    static let reservedLetters: Set<String> = ["A", "C", "H", "I", "J", "M", "V", "X", "Y", "Z"]

    /// Standard macOS App and Window chords that screen actions must not claim.
    static func isReservedOnMac(letter: String, shift: Bool) -> Bool {
        if reservedLetters.contains(letter) { return true }
        if letter == "Q" { return true }
        if letter == "W" && !shift { return true }
        return false
    }

    /// Parses a nativeui shortcut string ("Ctrl+S" or "Ctrl+Shift+S").
    /// Returns nil for unsupported chords or reserved macOS/editing bindings.
    static func parse(_ raw: String?) -> MacShortcut? {
        guard var rest = raw, rest.hasPrefix("Ctrl+") else { return nil }
        rest.removeFirst("Ctrl+".count)
        let shift: Bool
        if rest.hasPrefix("Shift+") {
            shift = true
            rest.removeFirst("Shift+".count)
        } else {
            shift = false
        }
        guard rest.utf8.count == 1, let byte = rest.utf8.first, byte >= 65, byte <= 90 else { return nil }
        guard !isReservedOnMac(letter: rest, shift: shift) else { return nil }
        return MacShortcut(letter: rest, shift: shift)
    }

    /// Extracts a non-reserved Command or Command+Shift ASCII letter chord
    /// from an AppKit key-down event.
    static func from(event: NSEvent) -> MacShortcut? {
        guard event.type == .keyDown else { return nil }
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        let shift: Bool
        if mods == [.command] {
            shift = false
        } else if mods == [.command, .shift] {
            shift = true
        } else {
            return nil
        }
        guard let chars = event.charactersIgnoringModifiers, chars.utf8.count == 1,
              let rawByte = chars.utf8.first else { return nil }
        let upperByte: UInt8
        if rawByte >= 97 && rawByte <= 122 {
            upperByte = rawByte - 32
        } else if rawByte >= 65 && rawByte <= 90 {
            upperByte = rawByte
        } else {
            return nil
        }
        let letter = String(UnicodeScalar(upperByte))
        guard !isReservedOnMac(letter: letter, shift: shift) else { return nil }
        return MacShortcut(letter: letter, shift: shift)
    }
}

/// Reports whether a key-down event is a standard macOS text-editing shortcut
/// (Cmd+C, Cmd+V, Cmd+X, Cmd+A, Cmd+Z, Cmd+Shift+Z) that must stay routed to
/// the standard Edit menu and first responder.
func macIsStandardTextEditingEvent(_ event: NSEvent) -> Bool {
    guard event.type == .keyDown,
          let chars = event.charactersIgnoringModifiers?.lowercased(),
          chars.utf8.count == 1 else { return false }
    let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
    if mods == [.command] {
        return ["a", "c", "v", "x", "z"].contains(chars)
    }
    if mods == [.command, .shift] {
        return chars == "z"
    }
    return false
}

/// Reports whether the window's current first responder is a text input
/// actively composing uncommitted IME marked text.
func macIsComposingText(in window: NSWindow?) -> Bool {
    guard let responder = window?.firstResponder else { return false }
    if let client = responder as? NSTextInputClient, client.hasMarkedText() {
        return true
    }
    if let field = responder as? NSTextField,
       let editor = field.currentEditor() as? NSTextInputClient,
       editor.hasMarkedText() {
        return true
    }
    return false
}

/// Reports whether an AppKit responder belongs to a view subtree.
func macResponder(_ responder: NSResponder?, isInside container: NSView) -> Bool {
    guard let view = responder as? NSView else { return false }
    return view.isDescendant(of: container)
}

/// Maps uniquely bound, non-reserved screen action shortcuts to their action IDs.
func macScreenShortcutActions(_ actions: [MacAction]?, blocked: Set<MacShortcut> = []) -> [MacShortcut: String] {
    var result: [MacShortcut: String] = [:]
    var duplicates: Set<MacShortcut> = []
    for action in actions ?? [] where action.disabled != true {
        guard let shortcut = MacShortcut.parse(action.shortcut), !blocked.contains(shortcut) else { continue }
        if result[shortcut] != nil || duplicates.contains(shortcut) {
            result.removeValue(forKey: shortcut)
            duplicates.insert(shortcut)
            continue
        }
        result[shortcut] = action.id
    }
    return result
}

/// Maps action IDs to their active shortcuts for menu key-equivalent display.
func macActionShortcutsByID(_ actions: [MacAction]?, blocked: Set<MacShortcut> = []) -> [String: MacShortcut] {
    var byID: [String: MacShortcut] = [:]
    for (shortcut, actionId) in macScreenShortcutActions(actions, blocked: blocked) {
        byID[actionId] = shortcut
    }
    return byID
}

/// Resolves a key-down event against a screen's declared actions, respecting
/// standard text-editing shortcuts, active IME composition, and blocked chords.
func macResolveShortcutAction(event: NSEvent, actions: [MacAction]?, in window: NSWindow?,
                              blocked: Set<MacShortcut> = []) -> String? {
    guard !macIsStandardTextEditingEvent(event), !macIsComposingText(in: window),
          let shortcut = MacShortcut.from(event: event) else { return nil }
    return macScreenShortcutActions(actions, blocked: blocked)[shortcut]
}

// MARK: - Menu validation

private func macValidMenuLabel(_ label: String) -> Bool {
    guard !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
    return !label.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) }
}

/// Defensively filters screen app-menu groups against the screen's declared
/// actions, matching nativeui's label, uniqueness, and size rules.
func macValidatedAppMenu(_ groups: [MacMenuGroup]?, actions: [MacAction]?) -> [MacMenuGroup] {
    guard let groups, !groups.isEmpty else { return [] }
    let declared = Set((actions ?? []).filter { $0.disabled != true }.map(\.id))
    var seenGroups: Set<String> = []
    var seenActions: Set<String> = []
    var validated: [MacMenuGroup] = []
    for group in groups.prefix(16) {
        let trimmed = group.label.trimmingCharacters(in: .whitespacesAndNewlines)
        guard macValidMenuLabel(group.label), seenGroups.insert(trimmed).inserted else { continue }
        var validEntries: [MacMenuEntry] = []
        for entry in group.entries.prefix(32) {
            guard macValidMenuLabel(entry.label), declared.contains(entry.actionId),
                  seenActions.insert(entry.actionId).inserted else { continue }
            validEntries.append(entry)
        }
        if !validEntries.isEmpty {
            validated.append(MacMenuGroup(label: group.label, entries: validEntries))
        }
    }
    return validated
}

/// Collects Command / Command+Shift ASCII letter chords already claimed by
/// non-managed items in the main menu bar so screen actions do not hijack them.
func macStandardMenuChords(in menu: NSMenu?, excluding managed: Set<ObjectIdentifier>) -> Set<MacShortcut> {
    guard let menu else { return [] }
    var chords: Set<MacShortcut> = []
    func collect(_ current: NSMenu) {
        for item in current.items {
            if managed.contains(ObjectIdentifier(item)) { continue }
            if let sub = item.submenu {
                collect(sub)
            }
            let key = item.keyEquivalent
            guard key.utf8.count == 1, let rawByte = key.utf8.first else { continue }
            let upperByte: UInt8
            if rawByte >= 97 && rawByte <= 122 {
                upperByte = rawByte - 32
            } else if rawByte >= 65 && rawByte <= 90 {
                upperByte = rawByte
            } else {
                continue
            }
            let mods = item.keyEquivalentModifierMask.intersection([.command, .shift, .option, .control])
            if mods == [.command] {
                chords.insert(MacShortcut(letter: String(UnicodeScalar(upperByte)), shift: false))
            } else if mods == [.command, .shift] {
                chords.insert(MacShortcut(letter: String(UnicodeScalar(upperByte)), shift: true))
            }
        }
    }
    collect(menu)
    return chords
}

/// Builds the standard macOS App, Edit and Window menu bar matching the
/// generated AppKit host template.
func macMakeStandardMainMenu(appName: String) -> NSMenu {
    let main = NSMenu()
    func submenu(_ title: String, _ items: [NSMenuItem]) {
        let menu = NSMenu(title: title)
        items.forEach(menu.addItem)
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        item.submenu = menu
        main.addItem(item)
    }
    func item(_ title: String, _ action: Selector, _ key: String, _ modifiers: NSEvent.ModifierFlags = .command) -> NSMenuItem {
        let entry = NSMenuItem(title: title, action: action, keyEquivalent: key)
        entry.keyEquivalentModifierMask = modifiers
        return entry
    }
    submenu(appName, [
        item("About \(appName)", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), ""),
        .separator(),
        item("Hide \(appName)", #selector(NSApplication.hide(_:)), "h"),
        item("Hide Others", #selector(NSApplication.hideOtherApplications(_:)), "h", [.command, .option]),
        item("Show All", #selector(NSApplication.unhideAllApplications(_:)), ""),
        .separator(),
        item("Quit \(appName)", #selector(NSApplication.terminate(_:)), "q"),
    ])
    submenu("Edit", [
        item("Undo", Selector(("undo:")), "z"),
        item("Redo", Selector(("redo:")), "z", [.command, .shift]),
        .separator(),
        item("Cut", #selector(NSText.cut(_:)), "x"),
        item("Copy", #selector(NSText.copy(_:)), "c"),
        item("Paste", #selector(NSText.paste(_:)), "v"),
        item("Select All", #selector(NSText.selectAll(_:)), "a"),
    ])
    submenu("Window", [
        item("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"),
        item("Zoom", #selector(NSWindow.performZoom(_:)), ""),
        item("Close", #selector(NSWindow.performClose(_:)), "w"),
    ])
    return main
}

// MARK: - Host window

/// An AppKit window that gives the active pane or sheet first opportunity to
/// handle declared screen action Command shortcuts before menu-bar fallback.
final class MacHostWindow: NSWindow {
    var onKeyEquivalent: ((MacHostWindow, NSEvent) -> Bool)?

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if event.type == .keyDown, onKeyEquivalent?(self, event) == true {
            return true
        }
        return super.performKeyEquivalent(with: event)
    }
}

// MARK: - App menu synchronization

struct MacAppMenuBinding: Equatable {
    let instance: String
    let route: String
    let column: MacColumn
    let groups: [MacMenuGroup]
    let shortcuts: [String: MacShortcut]
}

private final class MacMenuActionToken: NSObject {
    let generation: UInt64
    let instance: String
    let route: String
    let column: MacColumn
    let actionId: String

    init(generation: UInt64, instance: String, route: String, column: MacColumn, actionId: String) {
        self.generation = generation
        self.instance = instance
        self.route = route
        self.column = column
        self.actionId = actionId
    }
}

/// Keeps the displayed key equivalents while routing keyboard invocation
/// through the host. AppKit handles explicit selection through the item target.
private final class MacScreenMenu: NSMenu {
    var onKeyEquivalent: ((NSMenu, NSEvent) -> Bool)?

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        onKeyEquivalent?(self, event) == true
    }
}

/// Synchronizes Go-declared top-level Screen.AppMenu groups into NSApp.mainMenu
/// (or an injected test menu bar) alongside the standard App, Edit, Go and
/// Window menus without leaking targets or dispatching stale actions.
final class MacAppMenuController: NSObject, NSMenuDelegate {
    private let menuBarProvider: () -> NSMenu?
    private let isAvailable: () -> Bool
    private let canDispatch: () -> Bool
    private let onKeyEquivalent: (NSEvent) -> Bool
    private let onAction: (MacColumn, String, String, String) -> Void

    private var managedItems: [NSMenuItem] = []
    private var managedIDs: Set<ObjectIdentifier> = []
    private var currentBinding: MacAppMenuBinding?
    private var currentAvailable = false
    private var currentEnabled = false
    private var generation: UInt64 = 0
    private var openMenus: Set<ObjectIdentifier> = []
    private var pendingSync: (binding: MacAppMenuBinding?, available: Bool, enabled: Bool)?

    init(menuBar: @escaping () -> NSMenu?,
         isAvailable: @escaping () -> Bool,
         canDispatch: @escaping () -> Bool,
         onKeyEquivalent: @escaping (NSEvent) -> Bool,
         onAction: @escaping (MacColumn, String, String, String) -> Void) {
        self.menuBarProvider = menuBar
        self.isAvailable = isAvailable
        self.canDispatch = canDispatch
        self.onKeyEquivalent = onKeyEquivalent
        self.onAction = onAction
        super.init()
    }

    /// Standard menu chords owned by non-managed items in the active menu bar.
    var standardChords: Set<MacShortcut> {
        macStandardMenuChords(in: menuBarProvider(), excluding: managedIDs)
    }

    /// Reconciles the managed menu groups and enabled state with the active screen.
    func sync(binding: MacAppMenuBinding?, available: Bool, enabled: Bool) {
        let effective = (binding?.groups.isEmpty == false) ? binding : nil
        let effectiveEnabled = available && enabled
        if effective == currentBinding && available == currentAvailable && effectiveEnabled == currentEnabled && pendingSync == nil {
            return
        }
        if !openMenus.isEmpty && effective != currentBinding {
            // Do not mutate a submenu while AppKit is tracking it. Cancel
            // tracking, disable stale entries immediately, and rebuild on close.
            pendingSync = (effective, available, effectiveEnabled)
            applyState(available: false, enabled: false)
            for item in managedItems {
                if let sub = item.submenu, openMenus.contains(ObjectIdentifier(sub)) {
                    sub.cancelTracking()
                }
            }
            return
        }
        pendingSync = nil
        if effective != currentBinding {
            rebuild(binding: effective, available: available, enabled: effectiveEnabled)
        } else {
            applyState(available: available, enabled: effectiveEnabled)
        }
    }

    /// Removes all managed menu items and invalidates any previously issued tokens.
    func clear() {
        pendingSync = nil
        generation &+= 1
        detachManagedItems()
        currentBinding = nil
        currentAvailable = false
        currentEnabled = false
        openMenus.removeAll()
    }

    private func rebuild(binding: MacAppMenuBinding?, available: Bool, enabled: Bool) {
        generation &+= 1
        detachManagedItems()
        currentBinding = binding
        currentAvailable = false
        currentEnabled = false
        guard let binding, !binding.groups.isEmpty, let main = menuBarProvider() else { return }

        let built: [(group: MacMenuGroup, item: NSMenuItem)] = binding.groups.map { group in
            let submenu = MacScreenMenu(title: group.label)
            submenu.autoenablesItems = false
            submenu.delegate = self
            submenu.onKeyEquivalent = { [weak self] menu, event in
                self?.performKeyEquivalent(in: menu, event: event) == true
            }
            for entry in group.entries {
                let shortcut = binding.shortcuts[entry.actionId]
                let entryItem = NSMenuItem(
                    title: entry.label,
                    action: #selector(runMenuEntry(_:)),
                    keyEquivalent: shortcut?.keyEquivalent ?? ""
                )
                entryItem.keyEquivalentModifierMask = shortcut?.modifierMask ?? []
                entryItem.target = self
                entryItem.representedObject = MacMenuActionToken(
                    generation: generation,
                    instance: binding.instance,
                    route: binding.route,
                    column: binding.column,
                    actionId: entry.actionId
                )
                entryItem.isEnabled = enabled
                submenu.addItem(entryItem)
            }
            let topItem = NSMenuItem(title: group.label, action: nil, keyEquivalent: "")
            topItem.submenu = submenu
            topItem.isEnabled = available
            return (group, topItem)
        }

        insertManagedItems(built, into: main)
        currentAvailable = available
        currentEnabled = enabled
    }

    /// Inserts managed screen menu groups alongside standard App, Edit, Go and
    /// Window menus while preserving the exact relative order Go declared.
    private func insertManagedItems(_ built: [(group: MacMenuGroup, item: NSMenuItem)], into main: NSMenu) {
        var remaining = built

        // Place a leading "File" group right after the App menu (before Edit).
        if let first = remaining.first,
           first.group.label.trimmingCharacters(in: .whitespacesAndNewlines) == "File" {
            let index = standardIndex(in: main, title: "Edit") ?? min(1, main.items.count)
            main.insertItem(first.item, at: index)
            register(first.item)
            remaining.removeFirst()
        }

        // Place a trailing "Help" group at the end of the menu bar (after Window).
        var trailingHelp: NSMenuItem?
        if let last = remaining.last,
           last.group.label.trimmingCharacters(in: .whitespacesAndNewlines) == "Help" {
            trailingHelp = last.item
            remaining.removeLast()
        }

        // Place all other groups in exact Go order after Edit and before Go/Window.
        if !remaining.isEmpty {
            let anchor: Int
            if let goIndex = standardIndex(in: main, title: "Go") {
                anchor = goIndex
            } else if let windowIndex = standardIndex(in: main, title: "Window") {
                anchor = windowIndex
            } else if let editIndex = standardIndex(in: main, title: "Edit") {
                anchor = editIndex + 1
            } else {
                anchor = main.items.count
            }
            for (offset, pair) in remaining.enumerated() {
                main.insertItem(pair.item, at: anchor + offset)
                register(pair.item)
            }
        }

        if let helpItem = trailingHelp {
            main.addItem(helpItem)
            register(helpItem)
        }
    }

    private func standardIndex(in main: NSMenu, title: String) -> Int? {
        main.items.firstIndex { !managedIDs.contains(ObjectIdentifier($0)) && $0.title == title }
    }

    private func register(_ item: NSMenuItem) {
        managedItems.append(item)
        managedIDs.insert(ObjectIdentifier(item))
    }

    private func detachManagedItems() {
        for topItem in managedItems {
            if let submenu = topItem.submenu {
                (submenu as? MacScreenMenu)?.onKeyEquivalent = nil
                submenu.delegate = nil
                for entry in submenu.items {
                    entry.target = nil
                    entry.action = nil
                    entry.representedObject = nil
                    entry.isEnabled = false
                }
                submenu.removeAllItems()
            }
            topItem.submenu = nil
            topItem.isEnabled = false
            topItem.menu?.removeItem(topItem)
        }
        managedItems.removeAll()
        managedIDs.removeAll()
    }

    private func applyState(available: Bool, enabled: Bool) {
        currentAvailable = available
        currentEnabled = available && enabled
        for topItem in managedItems {
            topItem.isEnabled = available
            for entry in topItem.submenu?.items ?? [] {
                entry.isEnabled = currentEnabled
            }
        }
    }

    private func performKeyEquivalent(in menu: NSMenu, event: NSEvent) -> Bool {
        menuNeedsUpdate(menu)
        guard currentEnabled, let shortcut = MacShortcut.from(event: event),
              menu.items.contains(where: {
                  $0.keyEquivalent == shortcut.keyEquivalent && $0.keyEquivalentModifierMask == shortcut.modifierMask
              }) else { return false }
        return onKeyEquivalent(event)
    }

    // MARK: NSMenuDelegate

    func menuNeedsUpdate(_ menu: NSMenu) {
        let available = pendingSync == nil && isAvailable()
        let enabled = available && canDispatch()
        applyState(available: available, enabled: enabled)
    }

    func menuWillOpen(_ menu: NSMenu) {
        openMenus.insert(ObjectIdentifier(menu))
        let available = pendingSync == nil && isAvailable()
        let enabled = available && canDispatch()
        applyState(available: available, enabled: enabled)
    }

    func menuDidClose(_ menu: NSMenu) {
        openMenus.remove(ObjectIdentifier(menu))
        if openMenus.isEmpty, let pending = pendingSync {
            pendingSync = nil
            sync(binding: pending.binding, available: pending.available, enabled: pending.enabled)
        }
    }

    @objc private func runMenuEntry(_ sender: NSMenuItem) {
        guard let token = sender.representedObject as? MacMenuActionToken,
              token.generation == generation,
              let binding = currentBinding,
              binding.instance == token.instance,
              binding.route == token.route,
              binding.column == token.column,
              pendingSync == nil,
              sender.isEnabled,
              currentEnabled,
              canDispatch() else { return }
        onAction(token.column, token.actionId, token.instance, token.route)
    }
}
