package macos

import (
	"strings"
	"testing"
)

func TestStatusItemEmbeddedAndWired(t *testing.T) {
	statusSource, err := Sources.ReadFile("GofastrMacStatusItem.swift")
	if err != nil {
		t.Fatalf("read GofastrMacStatusItem.swift: %v", err)
	}
	statusText := string(statusSource)
	for _, want := range []string{
		"protocol MacStatusBarHost",
		"NSStatusItem.variableLength",
		"removeStatusItem",
		"setAccessibilityLabel",
		"button.toolTip",
		"macStatusItemActions",
	} {
		if !strings.Contains(statusText, want) {
			t.Fatalf("GofastrMacStatusItem.swift missing %q", want)
		}
	}

	macSource, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatalf("read GofastrMac.swift: %v", err)
	}
	macText := string(macSource)
	for _, want := range []string{
		"statusBarHost: MacStatusBarHost = MacSystemStatusBarHost()",
		"statusItem.install(appName: title)",
		"statusItem.uninstall()",
		"window.performClose(nil)",
	} {
		if !strings.Contains(macText, want) {
			t.Fatalf("GofastrMac.swift missing %q", want)
		}
	}
}

// Executable AppKit checks for the macOS menu-bar status item using an
// injected MacStatusBarHost so tests never touch the live macOS menu bar.
const statusItemChecks = `
final class FakeStatusItemHandle: MacStatusItemHandle {
    var menu: NSMenu?
    var title: String?
    var toolTip: String?
    var accessibilityLabel: String?
    var removed = false

    func configure(title: String, toolTip: String, accessibilityLabel: String) {
        self.title = title
        self.toolTip = toolTip
        self.accessibilityLabel = accessibilityLabel
    }
}

final class FakeStatusBarHost: MacStatusBarHost {
    var created: [FakeStatusItemHandle] = []
    var removed: [FakeStatusItemHandle] = []
    var activateCount = 0

    var activeItem: FakeStatusItemHandle? { created.last { !$0.removed } }

    func makeStatusItem() -> MacStatusItemHandle {
        let handle = FakeStatusItemHandle()
        created.append(handle)
        return handle
    }

    func removeStatusItem(_ item: MacStatusItemHandle) {
        expect(Thread.isMainThread, "status item removal runs on the main thread")
        guard let fake = item as? FakeStatusItemHandle else { return }
        fake.removed = true
        removed.append(fake)
    }

    func activateApp() {
        activateCount += 1
    }
}

func statusMenuTitles(_ menu: NSMenu) -> [String] {
    menu.items.map { $0.isSeparatorItem ? "---" : $0.title }
}

func statusMenuItem(_ menu: NSMenu, title: String) -> NSMenuItem? {
    menu.items.first { !$0.isSeparatorItem && $0.title == title }
}

func invokeStatusMenuItem(_ item: NSMenuItem) {
    if let action = item.action {
        _ = NSApp.sendAction(action, to: item.target, from: item)
    }
}

func clickAlertButton(_ title: String, in sheet: NSWindow) {
    guard let root = sheet.contentView,
          let button = mediaViews(NSButton.self, in: root).first(where: { $0.title == title }) else {
        expect(false, "alert button '\(title)' was not found")
        return
    }
    button.performClick(nil)
}

func alertShows(_ text: String, in sheet: NSWindow?) -> Bool {
    guard let root = sheet?.contentView else { return false }
    return mediaViews(NSTextField.self, in: root).contains { $0.stringValue == text }
}

func checkStatusItemProjection() throws {
    expect(macValidStatusLabel("Notes") == "Notes", "plain app name is valid")
    expect(macValidStatusLabel("  Notes  ") == "Notes", "surrounding whitespace is trimmed")
    expect(macValidStatusLabel("   ") == nil, "blank label is rejected")
    expect(macValidStatusLabel("Bad\u{0}Name") == nil, "NUL character is rejected")
    expect(macValidStatusLabel("Line\nBreak") == nil, "control characters are rejected")

    let screen = try decodeReply(#"{"version":1,"screen":{"route":"/notes","title":"Notes","actions":[{"id":"archive","label":"Archive"},{"id":"off","label":"Disabled Action","disabled":true},{"id":"blank","label":"   "},{"id":"ctrl","label":"Bad\nLabel"},{"id":"","label":"No ID"},{"id":"save","label":"Save","primary":true},{"id":"archive","label":"Duplicate Archive"}]}}"#).screen!
    let projected = macStatusItemActions(for: screen)
    expect(projected == [
        MacStatusItemAction(id: "save", label: "Save", primary: true, disabled: false),
        MacStatusItemAction(id: "archive", label: "Archive", primary: false, disabled: false),
        MacStatusItemAction(id: "off", label: "Disabled Action", primary: false, disabled: true),
    ], "primary comes first, order is preserved, invalid/duplicate entries are skipped, disabled is preserved")

    // Exceeding the cap keeps primary actions and caps cleanly at 32.
    var manyActions: [[String: Any]] = (1...38).map { ["id": "a\($0)", "label": "Action \($0)"] }
    manyActions.append(["id": "primary-late", "label": "Primary Action", "primary": true])
    let cappedData = try JSONSerialization.data(withJSONObject: [
        "version": 1,
        "screen": ["route": "/many", "title": "Many", "actions": manyActions],
    ])
    let cappedScreen = try decodeReply(String(decoding: cappedData, as: UTF8.self)).screen!
    let capped = macStatusItemActions(for: cappedScreen)
    expect(capped.count == macStatusItemMaxActions, "screen actions are capped cleanly at \(macStatusItemMaxActions)")
    expect(capped.first?.id == "primary-late" && capped.last?.id == "a31", "primary action survives capping and order is preserved")

    // Explicit notificationAreaMenu entries are validated against screen.actions.
    let customScreen = try decodeReply(#"{"version":1,"screen":{"route":"/note","title":"Note","actions":[{"id":"save","label":"Done","primary":true},{"id":"off","label":"Disabled","disabled":true}],"notificationAreaMenu":[{"actionId":"save","label":"Save note"},{"actionId":"undeclared","label":"Ghost"},{"actionId":"save","label":"Duplicate Save"},{"actionId":"off","label":"Disabled entry"}]}}"#).screen!
    let custom = macStatusItemActions(for: customScreen)
    expect(custom == [
        MacStatusItemAction(id: "save", label: "Save note", primary: true, disabled: false),
        MacStatusItemAction(id: "off", label: "Disabled entry", primary: false, disabled: true),
    ], "notificationAreaMenu validates against declared actions and preserves disabled")

    // Deterministic miniaturized window and active-sheet activation checks.
    final class TrackedWindow: NSWindow {
        var miniaturizedState = false
        var deminiaturizeCalls = 0
        var orderFrontCalls = 0
        var makeKeyCalls = 0

        override var isMiniaturized: Bool { miniaturizedState }

        override func deminiaturize(_ sender: Any?) {
            deminiaturizeCalls += 1
            miniaturizedState = false
        }

        override func orderFront(_ sender: Any?) {
            orderFrontCalls += 1
        }

        override func makeKeyAndOrderFront(_ sender: Any?) {
            makeKeyCalls += 1
        }
    }

    let activateHost = FakeStatusBarHost()
    let mainWin = TrackedWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 150),
                                styleMask: [.titled, .closable, .miniaturizable],
                                backing: .buffered, defer: false)
    let sheetWin = TrackedWindow(contentRect: NSRect(x: 0, y: 0, width: 160, height: 120),
                                 styleMask: [.titled], backing: .buffered, defer: false)
    mainWin.miniaturizedState = true
    macActivateStatusWindow(main: mainWin, front: mainWin, host: activateHost)
    expect(mainWin.deminiaturizeCalls == 1 && !mainWin.isMiniaturized &&
           mainWin.makeKeyCalls == 1 && mainWin.orderFrontCalls == 0 && activateHost.activateCount == 1,
           "Show deminiaturizes a miniaturized window, activates the app, and makes it key")

    mainWin.miniaturizedState = true
    macActivateStatusWindow(main: mainWin, front: sheetWin, host: activateHost)
    expect(mainWin.deminiaturizeCalls == 2 && mainWin.orderFrontCalls == 1 && mainWin.makeKeyCalls == 1 &&
           sheetWin.makeKeyCalls == 1 && activateHost.activateCount == 2,
           "Show restores main window and focuses the active sheet when a sheet is open")
}

func checkStatusItemLifecycle(in dir: URL) throws {
    let invalidHost = FakeStatusBarHost()
    let blankController = MacStatusItemController(host: invalidHost)
    blankController.install(appName: "   ")
    blankController.install(appName: "Bad\u{0}Title")
    expect(invalidHost.created.isEmpty, "blank or control-character app names do not install a status item")

    // The host can wait on a worker running stop without servicing AppKit.
    let stopHost = FakeStatusBarHost()
    let log = FileWireLog()
    let simpleBackend = GofastrMacBackend(start: { _ in }, stop: { log.record(["kind": "stop"]) }, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch input["kind"] as? String {
        case "hello": return try reply(["connection": "c1"])
        case "open":
            return try reply(["instance": "i1", "screen": [
                "route": "/", "title": "Home", "actions": [["id": "run", "label": "Run"]],
                "form": ["fields": [
                    ["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle"],
                    ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "disabled": true],
                ]],
            ]])
        default: return try reply([:])
        }
    })
    // Public convenience initializer uses the default system status-bar host.
    let publicInitRenderer = GofastrMacRenderer(backend: simpleBackend)
    _ = publicInitRenderer
    let stopRenderer = GofastrMacRenderer(backend: simpleBackend, filePanel: MacFilePanel(),
                                          statusBarHost: stopHost, terminateApp: {})
    stopRenderer.start(directory: dir.path, title: "  GoFastr Notes  ")
    let stopWindow = NSApp.windows.first { $0.delegate === stopRenderer }!
    awaitUI("status item created and initial screen opened") {
        stopHost.activeItem != nil && stopWindow.title == "Home"
    }
    let handle = stopHost.activeItem!
    expect(handle.title == "GoFastr Notes" && handle.toolTip == "GoFastr Notes" &&
           handle.accessibilityLabel == "GoFastr Notes",
           "status item sets plain title, tooltip and accessibility label")
    expect(handle.menu?.autoenablesItems == false, "status item menu manages enabled state explicitly")
    let heldShow = statusMenuItem(handle.menu!, title: "Show GoFastr Notes")!
    let heldAction = statusMenuItem(handle.menu!, title: "Run")!
    let heldClose = statusMenuItem(handle.menu!, title: "Close GoFastr Notes")!
    expect(heldShow.isEnabled && heldAction.isEnabled && heldClose.isEnabled, "menu is ready before stop")
    let stopped = DispatchSemaphore(value: 0)
    DispatchQueue.global().async {
        stopRenderer.stop()
        stopped.signal()
    }
    expect(stopped.wait(timeout: .now() + 3) == .success, "worker stop returns while the main thread waits")
    expect(log.matching("stop").count == 1, "worker stop shuts down the backend before returning")
    expect(!handle.removed && handle.menu != nil, "AppKit cleanup waits for the main thread")
    let activatesBefore = stopHost.activateCount
    invokeStatusMenuItem(heldShow)
    invokeStatusMenuItem(heldAction)
    invokeStatusMenuItem(heldClose)
    expect(stopHost.activateCount == activatesBefore && stopWindow.isVisible,
           "held Show, screen action and Close are refused before queued cleanup")
    awaitUI("worker stop removes the status item on the main thread") { handle.removed && handle.menu == nil }
    expect(log.matching("action").isEmpty, "held action does not reach the backend after stop")
    stopRenderer.stop()
    expect(stopHost.removed.count == 1, "repeated stop removes the status item only once")
    stopWindow.orderOut(nil)

    // Deinit removes the status item cleanly even if stop() was not called.
    let deinitHost = FakeStatusBarHost()
    do {
        var controller: MacStatusItemController? = MacStatusItemController(host: deinitHost)
        controller?.install(appName: "Ephemeral")
        expect(deinitHost.created.count == 1 && deinitHost.removed.isEmpty, "controller installed item")
        controller = nil
    }
    expect(deinitHost.removed.count == 1 && deinitHost.created[0].removed, "deinit removes status item cleanly")

    // Closing a clean window removes the status item in windowWillClose.
    let closeHost = FakeStatusBarHost()
    var terminated = 0
    let closeRenderer = GofastrMacRenderer(backend: simpleBackend, filePanel: MacFilePanel(),
                                           statusBarHost: closeHost, terminateApp: { terminated += 1 })
    closeRenderer.start(directory: dir.path, title: "Clean App")
    let closeWindow = NSApp.windows.first { $0.delegate === closeRenderer }!
    awaitUI("clean app ready") { closeHost.activeItem != nil && closeWindow.title == "Home" }
    let closeMenu = closeHost.activeItem!.menu!
    let closeItem = statusMenuItem(closeMenu, title: "Close Clean App")!
    expect(closeItem.isEnabled, "close item is enabled on clean screen")
    invokeStatusMenuItem(closeItem)
    awaitUI("clean close removes status item and terminates") {
        closeHost.removed.count == 1 && terminated == 1 && !closeWindow.isVisible
    }
    expect(log.matching("leave").isEmpty, "untouched empty toggles do not make Close check for a draft")
    closeRenderer.stop()
}

func checkStatusItemMenuSyncAndGating(in dir: URL) throws {
    let log = FileWireLog()
    let releaseSlow = DispatchSemaphore(value: 0)
    let host = FakeStatusBarHost()
    var actionsByRequest: [String: String] = [:]
    var slowReleased = false
    func json(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object), as: UTF8.self)
    }
    let rootScreen: [String: Any] = [
        "route": "/notes",
        "title": "Notes",
        "tabs": [
            ["id": "notes", "label": "Notes", "route": "/notes", "icon": "notes"],
            ["id": "settings", "label": "Settings", "route": "/settings", "icon": "settings"],
        ],
        "activeTab": "notes",
        "actions": [
            ["id": "archive", "label": "Archive"],
            ["id": "new", "label": "New Note", "primary": true],
            ["id": "off", "label": "Disabled Action", "disabled": true],
            ["id": "blank", "label": "   "],
            ["id": "ctrl", "label": "Bad\nTitle"],
        ],
        "list": [
            "rows": [
                ["id": "1", "title": "First Note", "destination": "/notes/1"],
                ["id": "2", "title": "Second Note", "destination": "/notes/2"],
            ],
        ],
    ]
    let note1Screen: [String: Any] = [
        "route": "/notes/1",
        "title": "First Note",
        "actions": [
            ["id": "export", "label": "Export"],
            ["id": "save", "label": "Save Note", "primary": true],
            ["id": "sheet", "label": "Open Sheet"],
            ["id": "confirm", "label": "Ask Confirm"],
            ["id": "slow", "label": "Slow Action"],
        ],
        "form": [
            "style": "document",
            "fields": [
                ["key": "title", "label": "Title", "value": "Initial Title", "kind": "text", "style": "title"],
                ["key": "body", "label": "Body", "value": "Initial Body", "kind": "multiline"],
                ["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle", "style": "detail"],
                ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "style": "detail", "disabled": true],
            ],
        ],
    ]
    let note2Screen: [String: Any] = [
        "route": "/notes/2",
        "title": "Second Note",
        "actions": [
            ["id": "other", "label": "Other Action", "primary": true],
            ["id": "slow", "label": "Slow Action"],
        ],
        "text": "Second note text",
    ]
    let sheetScreen: [String: Any] = [
        "route": "/sheet",
        "title": "Sheet Screen",
        "actions": [["id": "done", "label": "Done", "primary": true]],
        "text": "Sheet content",
    ]
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/notes" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            try json(fields.merging(["version": 1]) { first, _ in first })
        }
        switch kind {
        case "hello":
            return try reply(["connection": "status-sync"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/notes": return try reply(["instance": "list-1", "screen": rootScreen])
            case "/notes/1": return try reply(["instance": "detail-1", "screen": note1Screen])
            case "/notes/2": return try reply(["instance": "detail-2", "screen": note2Screen])
            case "/sheet": return try reply(["instance": "sheet-1", "screen": sheetScreen])
            default: expect(false, "unexpected route \(route)"); return try reply()
            }
        case "action":
            let action = input["action"] as! String
            actionsByRequest[request] = action
            return try reply()
        case "complete":
            guard let action = actionsByRequest[request] else {
                return try reply(["response": ["version": 1, "announcement": "Answered"]])
            }
            switch action {
            case "save":
                return try reply(["response": ["version": 1, "announcement": "Saved"]])
            case "sheet":
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            case "confirm":
                return try reply([
                    "presentationId": "p-confirm",
                    "response": [
                        "version": 1,
                        "presentation": [
                            "id": "confirm",
                            "kind": "confirmation",
                            "title": "Confirm Action?",
                            "choices": [
                                ["id": "ok", "label": "Proceed"],
                                ["id": "cancel", "label": "Cancel", "role": "cancel"],
                            ],
                            "dismissible": true,
                        ],
                    ],
                ])
            case "slow":
                expect(releaseSlow.wait(timeout: .now() + 5) == .success, "release slow action")
                slowReleased = true
                return try reply(["response": ["version": 1, "announcement": "Slow done"]])
            default:
                return try reply(["response": ["version": 1, "announcement": "Ran \(action)"]])
            }
        case "respond":
            return try reply()
        default:
            return try reply()
        }
    })

    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(),
                                      statusBarHost: host, terminateApp: {})
    renderer.start(directory: dir.path, title: "Notes")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if !slowReleased { releaseSlow.signal() }
        if let sheet = window.attachedSheet { window.endSheet(sheet) }
        window.orderOut(nil)
        renderer.stop()
    }
    let split = window.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    let detailPane = split.splitViewItems[2].viewController as! MacPaneController

    let menu = host.activeItem!.menu!
    awaitUI("root menu synced") {
        statusMenuTitles(menu) == ["Show Notes", "---", "New Note", "Archive", "Disabled Action", "---", "Close Notes"]
    }
    expect(statusMenuItem(menu, title: "New Note")!.isEnabled, "primary action is enabled")
    expect(statusMenuItem(menu, title: "Archive")!.isEnabled, "secondary action is enabled")
    expect(statusMenuItem(menu, title: "Disabled Action")!.isEnabled == false, "disabled action is disabled")

    // Invoking a disabled action directly is refused without activating the window.
    let disabledItem = statusMenuItem(menu, title: "Disabled Action")!
    let activates0 = host.activateCount
    invokeStatusMenuItem(disabledItem)
    expect(host.activateCount == activates0 && log.matching("action").isEmpty,
           "disabled action is refused cleanly")

    // Navigating to detail switches status-item actions to the active front (detail) pane.
    let table = mediaViews(MacTableView.self, in: contentPane.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail menu synced") {
        statusMenuTitles(menu) == [
            "Show Notes", "---", "Save Note", "Export", "Open Sheet", "Ask Confirm", "Slow Action", "---", "Close Notes",
        ]
    }

    // Draft preservation + hidden window restore on eligible screen action.
    let titleField = mediaViews(NSTextField.self, in: detailPane.view).first { $0.identifier?.rawValue == "title" }!
    let bodyView = mediaViews(MacTextView.self, in: detailPane.view).first!
    let toggles = mediaViews(NSSwitch.self, in: detailPane.view)
    let pinned = toggles.first { $0.identifier?.rawValue == "pinned" }!
    let locked = toggles.first { $0.identifier?.rawValue == "locked" }!
    expect(pinned.state == .off && pinned.isEnabled && locked.state == .off && !locked.isEnabled,
           "empty toggles display off")
    // Update control values directly (without firing change notifications) to verify
    // live form control reads happen before activation/dispatch.
    titleField.stringValue = "Edited Title Before Save"
    bodyView.string = "Edited Body Line 1\nLine 2"
    window.orderOut(nil)
    expect(!window.isVisible, "window is hidden before Show/action")

    // Show restores hidden window without losing unsaved edits.
    let activatesBeforeShow = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
    expect(host.activateCount == activatesBeforeShow + 1 && window.isVisible,
           "Show activates app and restores hidden window")
    expect(titleField.stringValue == "Edited Title Before Save" && bodyView.string == "Edited Body Line 1\nLine 2",
           "Show preserves live unsaved edits")

    // Also test miniaturized window restoration when AppKit permits miniaturize.
    window.miniaturize(nil)
    if window.isMiniaturized {
        invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
        expect(!window.isMiniaturized && window.isVisible, "Show deminiaturizes miniaturized window")
    }

    // Hide again and trigger Save Note from status-item menu -> restores window and submits live edits.
    window.orderOut(nil)
    let activatesBeforeSave = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    awaitUI("status-item Save Note dispatches with live form values and settles") {
        log.matching("action").count == 1 && statusMenuItem(menu, title: "Slow Action")?.isEnabled == true
    }
    expect(host.activateCount == activatesBeforeSave + 1 && window.isVisible,
           "eligible screen action restores and activates the window")
    let savedValues = log.matching("action").first?["values"] as? [String: String]
    expect(savedValues?["title"] == "Edited Title Before Save" &&
           savedValues?["body"] == "Edited Body Line 1\nLine 2",
           "status-item action reads current form control values before dispatch")
    expect(savedValues?["pinned"] == "" && savedValues?["locked"] == "",
           "status-item action preserves the wire values of untouched enabled and disabled toggles")

    // Busy gating: trigger Slow Action and verify menu items disable & refuse clicks while busy.
    pinned.state = .on
    expect(NSApp.sendAction(pinned.action!, to: pinned.target, from: pinned), "toggle reports an actual edit")
    let saveItemBeforeBusy = statusMenuItem(menu, title: "Save Note")!
    let actionsBeforeSlow = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Slow Action")!)
    awaitUI("menu disables screen actions and Close while busy") {
        log.matching("action").count == actionsBeforeSlow + 1 &&
            statusMenuItem(menu, title: "Save Note")?.isEnabled == false &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == false &&
            statusMenuItem(menu, title: "Show Notes")?.isEnabled == true
    }
    let slowValues = log.matching("action").last?["values"] as? [String: String]
    expect(slowValues?["pinned"] == "true" && slowValues?["locked"] == "",
           "status-item action sends an edited toggle and preserves the disabled toggle")
    let actionsBeforeBusyClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    invokeStatusMenuItem(saveItemBeforeBusy)
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Notes")!)
    expect(log.matching("action").count == actionsBeforeBusyClick,
           "screen actions and Close are refused while busy")
    releaseSlow.signal()
    awaitUI("menu re-enables after busy clears") {
        statusMenuItem(menu, title: "Save Note")?.isEnabled == true &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == true
    }

    // Sheet gating & Show focuses active sheet.
    invokeStatusMenuItem(statusMenuItem(menu, title: "Open Sheet")!)
    awaitUI("sheet opens and disables screen actions") {
        window.attachedSheet != nil &&
            statusMenuItem(menu, title: "Save Note")?.isEnabled == false &&
            statusMenuItem(menu, title: "Show Notes")?.isEnabled == true
    }
    let activeSheet = window.attachedSheet!
    let actionsBeforeSheetClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    expect(log.matching("action").count == actionsBeforeSheetClick,
           "screen actions are refused while a sheet is open")
    let activatesBeforeSheetShow = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
    expect(host.activateCount == activatesBeforeSheetShow + 1 && activeSheet.isVisible && window.attachedSheet === activeSheet,
           "Show activates the app and keeps the active sheet frontmost")
    let sheetController = activeSheet.contentViewController as! MacSheetController
    sheetController.onCancel?()
    awaitUI("sheet closes and re-enables screen actions") {
        window.attachedSheet == nil && statusMenuItem(menu, title: "Save Note")?.isEnabled == true
    }

    // Modal alert presentation gating.
    invokeStatusMenuItem(statusMenuItem(menu, title: "Ask Confirm")!)
    awaitUI("modal alert opens and disables screen actions and Close") {
        window.attachedSheet != nil &&
            statusMenuItem(menu, title: "Save Note")?.isEnabled == false &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == false &&
            statusMenuItem(menu, title: "Show Notes")?.isEnabled == true
    }
    let actionsBeforeAlertClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Notes")!)
    expect(log.matching("action").count == actionsBeforeAlertClick,
           "screen actions and Close are refused while modal alert is open")
    clickAlertButton("Cancel", in: window.attachedSheet!)
    awaitUI("modal alert dismisses and re-enables menu") {
        window.attachedSheet == nil &&
            statusMenuItem(menu, title: "Save Note")?.isEnabled == true &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == true
    }
}

func checkStatusItemDynamicReplaceAndStale(in dir: URL) throws {
    let log = FileWireLog()
    let releaseBusy = DispatchSemaphore(value: 0)
    let host = FakeStatusBarHost()
    var actionsByRequest: [String: String] = [:]
    var busyCount = 0
    func json(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object), as: UTF8.self)
    }
    let listScreen: [String: Any] = [
        "route": "/items",
        "title": "Items",
        "actions": [["id": "new", "label": "New Item", "primary": true]],
        "list": [
            "rows": [
                ["id": "1", "title": "Item One", "destination": "/items/1"],
                ["id": "2", "title": "Item Two", "destination": "/items/2"],
            ],
        ],
    ]
    let item1Screen: [String: Any] = [
        "route": "/items/1",
        "title": "Item One",
        "actions": [
            ["id": "replace", "label": "Refresh Actions"],
            ["id": "act1", "label": "Run Item One", "primary": true],
        ],
        "text": "Item one body",
    ]
    let item1Updated: [String: Any] = [
        "route": "/items/1",
        "title": "Item One",
        "actions": [
            ["id": "act1-new", "label": "Updated Action", "primary": true],
            ["id": "secondary", "label": "Secondary Action"],
        ],
        "text": "Item one updated",
    ]
    let item2Screen: [String: Any] = [
        "route": "/items/2",
        "title": "Item Two",
        "actions": [
            ["id": "act2", "label": "Run Item Two", "primary": true],
            ["id": "pulse", "label": "Pulse Busy"],
        ],
        "text": "Item two body",
    ]
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/items" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            try json(fields.merging(["version": 1]) { first, _ in first })
        }
        switch kind {
        case "hello": return try reply(["connection": "stale"])
        case "open":
            switch input["route"] as! String {
            case "/items": return try reply(["instance": "i-list", "screen": listScreen])
            case "/items/1": return try reply(["instance": "i-1", "screen": item1Screen])
            case "/items/2": return try reply(["instance": "i-2", "screen": item2Screen])
            default: expect(false, "unexpected route"); return try reply()
            }
        case "action":
            actionsByRequest[request] = input["action"] as? String
            return try reply()
        case "complete":
            switch actionsByRequest[request] {
            case "replace":
                return try reply(["response": ["version": 1, "screen": item1Updated]])
            case "pulse":
                busyCount += 1
                expect(releaseBusy.wait(timeout: .now() + 5) == .success, "release pulse")
                return try reply(["response": ["version": 1, "announcement": "Pulsed"]])
            default:
                return try reply(["response": ["version": 1, "announcement": "OK"]])
            }
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(),
                                      statusBarHost: host, terminateApp: {})
    renderer.start(directory: dir.path, title: "Items")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if busyCount == 0 { releaseBusy.signal() }
        window.orderOut(nil)
        renderer.stop()
    }
    let split = window.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    let menu = host.activeItem!.menu!

    awaitUI("items list ready") { statusMenuTitles(menu) == ["Show Items", "---", "New Item", "---", "Close Items"] }
    let table = mediaViews(MacTableView.self, in: contentPane.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("item 1 menu synced") {
        statusMenuTitles(menu) == ["Show Items", "---", "Run Item One", "Refresh Actions", "---", "Close Items"]
    }

    // Dynamic action updates on screen replacement.
    invokeStatusMenuItem(statusMenuItem(menu, title: "Refresh Actions")!)
    awaitUI("replaced detail screen updates status-item menu and settles") {
        statusMenuTitles(menu) == ["Show Items", "---", "Updated Action", "Secondary Action", "---", "Close Items"] &&
            statusMenuItem(menu, title: "Updated Action")?.isEnabled == true
    }

    // Stale action rejection when screen changes while menu is open.
    menu.delegate?.menuNeedsUpdate?(menu)
    menu.delegate?.menuWillOpen?(menu)
    let staleItem = statusMenuItem(menu, title: "Updated Action")!
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("navigated to item 2 while menu was open") {
        log.matching("open").contains { $0["route"] as? String == "/items/2" }
    }
    menu.delegate?.menuDidClose?(menu)
    let actionsBeforeStale = log.matching("action").count
    let activatesBeforeStale = host.activateCount
    invokeStatusMenuItem(staleItem)
    expect(log.matching("action").count == actionsBeforeStale && host.activateCount == activatesBeforeStale,
           "stale screen action from open menu is refused without activating window")

    // Deferred post-close rebuild updates menu to item 2.
    awaitUI("menu rebuilds to item 2 after close") {
        statusMenuTitles(menu) == ["Show Items", "---", "Run Item Two", "Pulse Busy", "---", "Close Items"]
    }

    // Transient busy while menu is open still invalidates that open snapshot even after busy ends.
    menu.delegate?.menuNeedsUpdate?(menu)
    menu.delegate?.menuWillOpen?(menu)
    let itemBeforeTransientBusy = statusMenuItem(menu, title: "Run Item Two")!
    // Trigger Pulse Busy via toolbar while menu is open, wait for it to enter busy, then release.
    let toolbarPulse = window.toolbar!.items.first { $0.label == "More" } as! NSMenuToolbarItem
    let pulseMoreItem = toolbarPulse.menu.items.first { $0.title == "Pulse Busy" }!
    expect(NSApp.sendAction(pulseMoreItem.action!, to: pulseMoreItem.target, from: pulseMoreItem),
           "trigger pulse action")
    awaitUI("pulse entered complete") { busyCount == 1 }
    releaseBusy.signal()
    awaitUI("pulse settled while menu remained open") {
        log.matching("close").contains { $0["instance"] as? String == "i-2" }
    }
    menu.delegate?.menuDidClose?(menu)
    let actionsBeforeTransientClick = log.matching("action").count
    invokeStatusMenuItem(itemBeforeTransientBusy)
    expect(log.matching("action").count == actionsBeforeTransientClick,
           "transient busy/reload while menu was open rejects click from stale open snapshot")
}

func checkStatusItemCloseGuardsDrafts(in dir: URL) throws {
    let log = FileWireLog()
    let host = FakeStatusBarHost()
    var terminated = 0
    var leaveChoices: [String] = []
    func json(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object), as: UTF8.self)
    }
    let formScreen: [String: Any] = [
        "route": "/draft",
        "title": "Draft Editor",
        "actions": [
            ["id": "save", "label": "Save Draft", "primary": true],
            ["id": "sheet", "label": "Open Draft Sheet"],
        ],
        "form": [
            "fields": [
                ["key": "title", "label": "Title", "value": "", "kind": "text"],
                ["key": "body", "label": "Body", "value": "", "kind": "multiline"],
                ["key": "secret", "label": "Secret", "value": "", "kind": "secure-text"],
                ["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle"],
                ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "disabled": true],
            ],
            "draft": [
                "key": "draft-main",
                "title": "Keep your draft?",
                "message": "Your changes have not been saved.",
                "keepDraft": "Keep Draft",
                "keepEditing": "Keep Editing",
                "discard": "Discard Changes",
            ],
        ],
    ]
    let sheetFormScreen: [String: Any] = [
        "route": "/sheet-draft",
        "title": "Sheet Draft",
        "actions": [["id": "save", "label": "Done", "primary": true]],
        "form": [
            "fields": [
                ["key": "name", "label": "Name", "value": "", "kind": "text"],
            ],
            "draft": [
                "key": "draft-sheet",
                "title": "Keep sheet draft?",
                "message": "Sheet edits are unsaved.",
                "keepDraft": "Keep Draft",
                "keepEditing": "Keep Editing",
                "discard": "Discard Changes",
            ],
        ],
    ]
    func editorPayload(values: [String: String], canLeave: Bool) -> [String: Any] {
        [
            "baseline": [:],
            "values": values,
            "dirty": !canLeave,
            "pending": false,
            "unknown": false,
            "restored": false,
            "draftStored": true,
            "canLeave": canLeave,
        ]
    }
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/draft" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            try json(fields.merging(["version": 1]) { first, _ in first })
        }
        switch kind {
        case "hello": return try reply(["connection": "draft-close", "recoverableCloseDiscard": true])
        case "open":
            let route = input["route"] as! String
            if route == "/sheet-draft" {
                return try reply(["instance": "sheet-draft", "screen": sheetFormScreen,
                                  "editor": editorPayload(values: ["name": ""], canLeave: true)])
            }
            return try reply(["instance": "main-draft", "screen": formScreen,
                              "editor": editorPayload(values: ["title": "", "body": ""], canLeave: true)])
        case "leave":
            let values = input["values"] as? [String: String] ?? [:]
            if let choice = input["choice"] as? String {
                leaveChoices.append(choice)
                return try reply(["editor": editorPayload(values: values, canLeave: true)])
            }
            return try reply(["editor": editorPayload(values: values, canLeave: false)])
        case "action":
            return try reply()
        case "complete":
            return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet-draft"]]])
        default:
            return try reply()
        }
    })

    // 1. Main window dirty form: Close routes through leave prompt; Keep Editing keeps draft; Discard closes.
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(),
                                      statusBarHost: host, terminateApp: { terminated += 1 })
    renderer.start(directory: dir.path, title: "Drafts")
    let window = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = window.attachedSheet { window.endSheet(sheet) }
        window.orderOut(nil)
        renderer.stop()
    }
    let menu = host.activeItem!.menu!
    awaitUI("draft editor mounted") { statusMenuItem(menu, title: "Save Draft") != nil }

    let titleField = mediaViews(NSTextField.self, in: window.contentView!).first { $0.identifier?.rawValue == "title" }!
    let bodyView = mediaViews(MacTextView.self, in: window.contentView!).first!
    // Change the active field editor and multiline view without sending notifications.
    expect(window.makeFirstResponder(titleField), "title accepts the field editor")
    titleField.currentEditor()!.string = "Important Unsaved Title"
    bodyView.string = "Do not silently discard"
    let secret = mediaViews(MacSecureTextField.self, in: window.contentView!).first!
    secret.stringValue = "not-for-drafts"

    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("Close opens unsaved-draft leave prompt") {
        window.attachedSheet != nil &&
            statusMenuItem(menu, title: "Save Draft")?.isEnabled == false &&
            statusMenuItem(menu, title: "Close Drafts")?.isEnabled == false
    }
    expect(terminated == 0 && host.removed.isEmpty, "unsaved draft is not silently discarded on Close")
    let leaveValues = log.matching("leave").first?["values"] as? [String: String]
    expect(leaveValues?["secret"] == nil, "status-item Close never writes secure text to a draft")
    expect(leaveValues == ["title": "Important Unsaved Title", "body": "Do not silently discard", "pinned": "", "locked": ""],
           "status-item Close sends live text and preserves the wire values of untouched enabled and disabled toggles")

    // Clicking Keep Editing cancels close and keeps draft and status item intact.
    clickAlertButton("Keep Editing", in: window.attachedSheet!)
    awaitUI("Keep Editing dismisses prompt and keeps window open") {
        window.attachedSheet == nil && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == true
    }
    expect(terminated == 0 && host.removed.isEmpty && window.isVisible &&
           (titleField.currentEditor()?.string ?? titleField.stringValue) == "Important Unsaved Title" &&
           bodyView.string == "Do not silently discard",
           "Keep Editing preserves draft, window and status item")

    // 2. Open a sheet with its own dirty draft and verify Close routes through sheet leave prompt too.
    invokeStatusMenuItem(statusMenuItem(menu, title: "Open Draft Sheet")!)
    awaitUI("draft sheet opens") { window.attachedSheet != nil }
    let sheet = window.attachedSheet!
    let nameField = mediaViews(NSTextField.self, in: sheet.contentView!).first { $0.identifier?.rawValue == "name" }!
    nameField.stringValue = "Errands"

    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("Close opens sheet leave prompt") {
        sheet.attachedSheet != nil && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == false
    }
    clickAlertButton("Keep Editing", in: sheet.attachedSheet!)
    awaitUI("Keep Editing keeps sheet and its draft open") {
        sheet.attachedSheet == nil && window.attachedSheet === sheet &&
            statusMenuItem(menu, title: "Close Drafts")?.isEnabled == true
    }
    expect(nameField.stringValue == "Errands" && terminated == 0 && host.removed.isEmpty,
           "Keep Editing on sheet preserves sheet draft, window and status item")

    // Confirming Discard on both sheet and main window completes close and removes status item.
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("sheet leave prompt reopens") { alertShows("Keep sheet draft?", in: sheet.attachedSheet) }
    clickAlertButton("Discard Changes", in: sheet.attachedSheet!)
    awaitUI("main form leave prompt opens after sheet discard") {
        alertShows("Keep your draft?", in: sheet.attachedSheet ?? window.attachedSheet)
    }
    let secondAlertOwner = sheet.attachedSheet ?? window.attachedSheet!
    clickAlertButton("Discard Changes", in: secondAlertOwner)
    awaitUI("confirmed close shuts window, removes status item and terminates") {
        terminated == 1 && host.removed.count == 1 && !window.isVisible
    }
    expect(leaveChoices == ["discard-on-close", "discard-on-close"], "both sheet and main drafts were explicitly confirmed before closing")
}

`
