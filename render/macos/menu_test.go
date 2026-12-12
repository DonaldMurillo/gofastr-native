package macos

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAppMenuAndShortcutWireContract(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor",
				Text:  "Body",
				Actions: []nativeui.Action{
					{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"},
					{ID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E"},
				},
				AppMenu: []nativeui.MenuGroup{
					{Label: "File", Entries: []nativeui.MenuEntry{
						{ActionID: "save", Label: "Save note"},
						{ActionID: "export", Label: "Export"},
					}},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"save": noop, "export": noop},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := app.RenderJSON(context.Background(), "/", "{}")
	if err != nil {
		t.Fatal(err)
	}
	// Pin exact case-sensitive JSON wire keys read by Swift Decodable (encoding/json
	// struct unmarshaling matches field names case-insensitively).
	for _, want := range []string{
		`"appMenu":[`,
		`"entries":[`,
		`"actionId":"save"`,
		`"actionId":"export"`,
		`"shortcut":"Ctrl+S"`,
		`"shortcut":"Ctrl+Shift+E"`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("RenderJSON missing exact wire key %s in %s", want, raw)
		}
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(raw), &rawMap); err != nil {
		t.Fatal(err)
	}
	screenMap, ok := rawMap["screen"].(map[string]any)
	if !ok {
		t.Fatalf("missing exact screen object in %s", raw)
	}
	groupsRaw, ok := screenMap["appMenu"].([]any)
	if !ok || len(groupsRaw) != 1 {
		t.Fatalf("missing exact appMenu array in %s", raw)
	}
	groupMap, ok := groupsRaw[0].(map[string]any)
	if !ok || groupMap["label"] != "File" {
		t.Fatalf("unexpected exact appMenu group in %s", raw)
	}
	entriesRaw, ok := groupMap["entries"].([]any)
	if !ok || len(entriesRaw) != 2 {
		t.Fatalf("missing exact entries array in %s", raw)
	}
	entry0, _ := entriesRaw[0].(map[string]any)
	entry1, _ := entriesRaw[1].(map[string]any)
	if entry0["actionId"] != "save" || entry0["label"] != "Save note" || entry1["actionId"] != "export" || entry1["label"] != "Export" {
		t.Fatalf("unexpected exact appMenu entries in %s", raw)
	}
	actionsRaw, ok := screenMap["actions"].([]any)
	if !ok || len(actionsRaw) != 2 {
		t.Fatalf("missing exact actions array in %s", raw)
	}
	action0, _ := actionsRaw[0].(map[string]any)
	action1, _ := actionsRaw[1].(map[string]any)
	if action0["id"] != "save" || action0["shortcut"] != "Ctrl+S" || action1["id"] != "export" || action1["shortcut"] != "Ctrl+Shift+E" {
		t.Fatalf("unexpected exact actions in %s", raw)
	}
	var wire struct {
		Screen struct {
			Actions []struct {
				ID       string `json:"id"`
				Shortcut string `json:"shortcut"`
			} `json:"actions"`
			AppMenu []struct {
				Label   string `json:"label"`
				Entries []struct {
					ActionID string `json:"actionId"`
					Label    string `json:"label"`
				} `json:"entries"`
			} `json:"appMenu"`
		} `json:"screen"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Screen.Actions) != 2 || wire.Screen.Actions[0].Shortcut != "Ctrl+S" || wire.Screen.Actions[1].Shortcut != "Ctrl+Shift+E" {
		t.Fatalf("unexpected wire actions: %+v", wire.Screen.Actions)
	}
	if len(wire.Screen.AppMenu) != 1 || wire.Screen.AppMenu[0].Label != "File" ||
		len(wire.Screen.AppMenu[0].Entries) != 2 || wire.Screen.AppMenu[0].Entries[0].ActionID != "save" ||
		wire.Screen.AppMenu[0].Entries[1].ActionID != "export" {
		t.Fatalf("unexpected wire appMenu: %+v", wire.Screen.AppMenu)
	}
}

// Exercises AppKit NSMenu synchronization, Command/Command+Shift key
// equivalents, Edit shortcut preservation, IME composition suppression,
// split-view/sheet ownership, modal/busy blocking, and cleanup.
const menuChecks = `
func makeKeyEvent(_ chars: String, modifiers: NSEvent.ModifierFlags, windowNumber: Int, isRepeat: Bool = false) -> NSEvent {
    NSEvent.keyEvent(
        with: .keyDown,
        location: .zero,
        modifierFlags: modifiers,
        timestamp: 0,
        windowNumber: windowNumber,
        context: nil,
        characters: chars,
        charactersIgnoringModifiers: chars,
        isARepeat: isRepeat,
        keyCode: 0
    )!
}

func checkMenuLogic() throws {
    // Shortcut parsing and macOS reservation rules.
    let cmdS = MacShortcut.parse("Ctrl+S")
    expect(cmdS == MacShortcut(letter: "S", shift: false), "Ctrl+S parses to Cmd+S")
    expect(cmdS?.keyEquivalent == "s" && cmdS?.modifierMask == [.command], "Cmd+S keyEquivalent and mask")
    let cmdShiftE = MacShortcut.parse("Ctrl+Shift+E")
    expect(cmdShiftE == MacShortcut(letter: "E", shift: true), "Ctrl+Shift+E parses to Cmd+Shift+E")
    expect(cmdShiftE?.keyEquivalent == "e" && cmdShiftE?.modifierMask == [.command, .shift], "Cmd+Shift+E keyEquivalent and mask")
    expect(MacShortcut.parse("Ctrl+Shift+W") == MacShortcut(letter: "W", shift: true), "Cmd+Shift+W is allowed")
    for invalid in ["", "S", "Ctrl+s", "Ctrl+ S", "Cmd+S", "Ctrl+Alt+S", "Ctrl+1",
                    "Ctrl+A", "Ctrl+C", "Ctrl+H", "Ctrl+I", "Ctrl+J", "Ctrl+M",
                    "Ctrl+V", "Ctrl+X", "Ctrl+Y", "Ctrl+Z", "Ctrl+Shift+Z",
                    "Ctrl+Q", "Ctrl+Shift+Q", "Ctrl+W"] {
        expect(MacShortcut.parse(invalid) == nil, "reject unsupported or reserved shortcut " + invalid)
    }

    // Standard editing shortcut detection.
    for letter in ["a", "c", "v", "x", "z"] {
        expect(macIsStandardTextEditingEvent(makeKeyEvent(letter, modifiers: [.command], windowNumber: 0)),
               "detect standard edit Cmd+" + letter)
    }
    expect(macIsStandardTextEditingEvent(makeKeyEvent("z", modifiers: [.command, .shift], windowNumber: 0)),
           "detect standard Redo Cmd+Shift+Z")
    expect(!macIsStandardTextEditingEvent(makeKeyEvent("s", modifiers: [.command], windowNumber: 0)),
           "Cmd+S is not a standard edit shortcut")

    // Event parsing ignores non-Command modifiers and extra Option/Control.
    expect(MacShortcut.from(event: makeKeyEvent("s", modifiers: [.control], windowNumber: 0)) == nil, "Control+S is ignored on macOS")
    expect(MacShortcut.from(event: makeKeyEvent("s", modifiers: [.command, .option], windowNumber: 0)) == nil, "Cmd+Option+S is ignored")
    expect(MacShortcut.from(event: makeKeyEvent("S", modifiers: [.command, .shift], windowNumber: 0)) == MacShortcut(letter: "S", shift: true),
           "Cmd+Shift+S parses from event")

    // Defensive menu validation: order, undeclared/duplicate filtering, control characters.
    let actions = [
        MacAction(id: "save", label: "Done", icon: nil, primary: true, shortcut: "Ctrl+S"),
        MacAction(id: "export", label: "Export", icon: nil, primary: nil, shortcut: "Ctrl+Shift+E"),
        MacAction(id: "dup1", label: "Dup1", icon: nil, primary: nil, shortcut: "Ctrl+D"),
        MacAction(id: "dup2", label: "Dup2", icon: nil, primary: nil, shortcut: "Ctrl+D"),
    ]
    let shortcutMap = macScreenShortcutActions(actions)
    expect(shortcutMap[MacShortcut(letter: "S", shift: false)] == "save", "unique Cmd+S binds save")
    expect(shortcutMap[MacShortcut(letter: "E", shift: true)] == "export", "unique Cmd+Shift+E binds export")
    expect(shortcutMap[MacShortcut(letter: "D", shift: false)] == nil, "duplicate shortcuts on one screen are dropped")

    let rawGroups = [
        MacMenuGroup(label: "File", entries: [
            MacMenuEntry(actionId: "save", label: "Save note"),
            MacMenuEntry(actionId: "missing", label: "Ghost"),
            MacMenuEntry(actionId: "save", label: "Duplicate Save"),
            MacMenuEntry(actionId: "export", label: "Bad\nLabel"),
            MacMenuEntry(actionId: "export", label: "Export note"),
        ]),
        MacMenuGroup(label: " File ", entries: [MacMenuEntry(actionId: "dup1", label: "Dup group")]),
        MacMenuGroup(label: "Empty", entries: [MacMenuEntry(actionId: "missing", label: "Nothing")]),
        MacMenuGroup(label: "Tools", entries: [MacMenuEntry(actionId: "dup1", label: "Tool 1")]),
    ]
    let validGroups = macValidatedAppMenu(rawGroups, actions: actions)
    expect(validGroups.map(\.label) == ["File", "Tools"], "valid groups keep order and drop duplicates/empty")
    expect(validGroups[0].entries.map(\.actionId) == ["save", "export"], "valid entries filter undeclared, duplicate, and control labels")

    // Menu bar insertion ordering alongside standard App, Edit, Go, Window menus.
    let bar = macMakeStandardMainMenu(appName: "Notes")
    let goMenu = NSMenu(title: "Go")
    let goItem = NSMenuItem(title: "Go", action: nil, keyEquivalent: "")
    goItem.submenu = goMenu
    bar.insertItem(goItem, at: 2)
    var dispatched: [(MacColumn, String)] = []
    var allow = true
    let controller = MacAppMenuController(
        menuBar: { bar },
        isAvailable: { allow },
        canDispatch: { allow },
        onKeyEquivalent: { _ in false },
        onAction: { col, id, _, _ in dispatched.append((col, id)) }
    )
    expect(controller.standardChords.contains(MacShortcut(letter: "Q", shift: false)), "standard chords include Cmd+Q")
    expect(controller.standardChords.contains(MacShortcut(letter: "C", shift: false)), "standard chords include Cmd+C")
    expect(controller.standardChords.contains(MacShortcut(letter: "W", shift: false)), "standard chords include Cmd+W")

    let binding1 = MacAppMenuBinding(
        instance: "i1", route: "/edit", column: .detail,
        groups: [
            MacMenuGroup(label: "File", entries: [MacMenuEntry(actionId: "save", label: "Save note")]),
            MacMenuGroup(label: "View", entries: [MacMenuEntry(actionId: "export", label: "Export")]),
            MacMenuGroup(label: "Help", entries: [MacMenuEntry(actionId: "dup1", label: "Tips")]),
        ],
        shortcuts: ["save": MacShortcut(letter: "S", shift: false), "export": MacShortcut(letter: "E", shift: true)]
    )
    controller.sync(binding: binding1, available: true, enabled: true)
    expect(bar.items.map(\.title) == ["Notes", "File", "Edit", "View", "Go", "Window", "Help"],
           "File precedes Edit, middle groups precede Go, Help follows Window")

    // Exact Go order is preserved when File is not first.
    let binding2 = MacAppMenuBinding(
        instance: "i2", route: "/custom", column: .content,
        groups: [
            MacMenuGroup(label: "Rows", entries: [MacMenuEntry(actionId: "save", label: "Count")]),
            MacMenuGroup(label: "File", entries: [MacMenuEntry(actionId: "export", label: "Export")]),
        ],
        shortcuts: [:]
    )
    controller.sync(binding: binding2, available: true, enabled: true)
    expect(bar.items.map(\.title) == ["Notes", "Edit", "Rows", "File", "Go", "Window"],
           "relative Go group order is preserved")

    // Deferred rebuild while a submenu is tracking.
    let rowsSub = bar.item(withTitle: "Rows")!.submenu!
    // Also verify a retained stale menu item token cannot dispatch even if sent directly.
    let staleCopy = NSMenuItem(title: "Stale", action: rowsSub.items[0].action, keyEquivalent: "")
    staleCopy.target = rowsSub.items[0].target
    staleCopy.representedObject = rowsSub.items[0].representedObject
    staleCopy.isEnabled = true

    controller.menuWillOpen(rowsSub)
    controller.sync(binding: binding1, available: true, enabled: true)
    expect(rowsSub.items[0].isEnabled == false, "open stale menu disables immediately on screen change")
    rowsSub.performActionForItem(at: 0)
    expect(dispatched.isEmpty, "stale open menu cannot dispatch while rebuild is pending")
    controller.menuDidClose(rowsSub)
    expect(bar.items.map(\.title) == ["Notes", "File", "Edit", "View", "Go", "Window", "Help"],
           "deferred rebuild completes when submenu closes")
    expect(rowsSub.items.isEmpty && rowsSub.delegate == nil, "retired submenu is emptied after deferred rebuild")
    if let target = staleCopy.target, let action = staleCopy.action {
        _ = NSApp.sendAction(action, to: target, from: staleCopy)
    }
    expect(dispatched.isEmpty, "retained stale token cannot dispatch after rebuild")

    controller.clear()
    expect(bar.items.map(\.title) == ["Notes", "Edit", "Go", "Window"],
           "clear removes all managed menus and preserves standard menus")
}

func checkMenuWiring(in dir: URL) throws {
    let log = FileWireLog()
    let releaseBusy = DispatchSemaphore(value: 0)
    var holdComplete = false
    var actionKinds: [String: String] = [:]
    var actionInstances: [String: String] = [:]
    var actionPayloads: [[String: Any]] = []
    let payloadLock = NSLock()
    var openCount = 0

    func recordAction(_ input: [String: Any]) {
        payloadLock.lock()
        defer { payloadLock.unlock() }
        actionPayloads.append(input)
    }
    func recordedActions() -> [[String: Any]] {
        payloadLock.lock()
        defer { payloadLock.unlock() }
        return actionPayloads
    }

    let tabs: [[String: Any]] = [
        ["id": "notes", "label": "Notes", "route": "/", "icon": "notes"],
        ["id": "plain", "label": "Plain", "route": "/plain", "icon": "settings"],
    ]
    let listScreen: [String: Any] = [
        "route": "/",
        "title": "Notes",
        "tabs": tabs,
        "activeTab": "notes",
        "actions": [
            ["id": "new", "label": "New", "icon": "compose", "shortcut": "Ctrl+N"],
            ["id": "count", "label": "Count", "shortcut": "Ctrl+E"],
            ["id": "sheet", "label": "Open Sheet", "shortcut": "Ctrl+Shift+S"],
            ["id": "confirm", "label": "Ask", "shortcut": "Ctrl+K"],
        ],
        "appMenu": [
            ["label": "File", "entries": [
                ["actionId": "new", "label": "New note"],
                ["actionId": "sheet", "label": "Open sheet"],
            ]],
            ["label": "Rows", "entries": [
                ["actionId": "count", "label": "Count selected"],
            ]],
        ],
        "list": [
            "selection": ["key": "selected", "selected": ["a", "b"], "maximum": 3],
            "rows": [
                ["id": "a", "title": "First note", "destination": "/notes/a"],
                ["id": "b", "title": "Second note", "destination": "/notes/b"],
            ],
        ],
    ]
    let editorScreen: [String: Any] = [
        "route": "/notes/a",
        "title": "First note",
        "actions": [
            ["id": "save", "label": "Done", "primary": true, "commit": true, "shortcut": "Ctrl+S"],
            ["id": "export", "label": "Export", "shortcut": "Ctrl+E"],
            ["id": "info", "label": "Info", "shortcut": "Ctrl+R"],
            ["id": "slow", "label": "Slow", "shortcut": "Ctrl+B"],
            ["id": "confirm", "label": "Confirm", "shortcut": "Ctrl+K"],
        ],
        "appMenu": [
            ["label": "File", "entries": [
                ["actionId": "save", "label": "Save note"],
                ["actionId": "export", "label": "Export note"],
            ]],
            ["label": "Help", "entries": [
                ["actionId": "confirm", "label": "Ask confirmation"],
            ]],
        ],
        "form": [
            "style": "document",
            "fields": [
                ["key": "title", "label": "Title", "value": "First note", "kind": "text", "style": "title", "required": true],
                ["key": "body", "label": "Note", "value": "Initial body", "kind": "multiline"],
            ],
            "draft": [
                "key": "draft-a",
                "changed": "Unsaved changes",
                "title": "Keep your draft?",
                "message": "Not saved yet.",
                "keepEditing": "Keep Editing",
                "keepDraft": "Keep Draft",
                "discard": "Discard Changes",
            ],
        ],
    ]
    let infoDetailScreen: [String: Any] = [
        "route": "/notes/a/info",
        "title": "Note Info",
        "text": "Read-only detail screen",
        "actions": [
            ["id": "replace", "label": "Replace", "shortcut": "Ctrl+R"],
        ],
        "appMenu": [
            ["label": "Info", "entries": [
                ["actionId": "replace", "label": "Replace info"],
            ]],
        ],
    ]
    let replacedDetailScreen: [String: Any] = [
        "route": "/notes/a/info",
        "title": "Read Only",
        "text": "Replaced detail text",
        "actions": [
            ["id": "export", "label": "Export Again", "shortcut": "Ctrl+P"],
        ],
        "appMenu": [
            ["label": "Document", "entries": [
                ["actionId": "export", "label": "Export replaced"],
            ]],
        ],
    ]
    let plainScreen: [String: Any] = [
        "route": "/plain",
        "title": "Plain",
        "tabs": tabs,
        "activeTab": "plain",
        "text": "No menu here",
    ]
    let sheetScreen: [String: Any] = [
        "route": "/sheet",
        "title": "Quick Sheet",
        "actions": [
            ["id": "apply", "label": "Apply", "primary": true, "shortcut": "Ctrl+S"],
        ],
        "form": [
            "fields": [
                ["key": "label", "label": "Label", "value": "", "kind": "text"],
            ],
        ],
    ]

    func jsonString(_ obj: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: obj), as: UTF8.self)
    }

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            try jsonString(fields.merging(["version": 1]) { first, _ in first })
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "menu-conn"])
        case "open":
            openCount += 1
            let route = input["route"] as! String
            let instance = "inst-\(openCount)-\(route)"
            let screen: [String: Any]
            switch route {
            case "/": screen = listScreen
            case "/notes/a": screen = editorScreen
            case "/notes/a/info": screen = infoDetailScreen
            case "/plain": screen = plainScreen
            case "/sheet": screen = sheetScreen
            default:
                expect(false, "unexpected open route: " + route)
                screen = plainScreen
            }
            return try reply(["instance": instance, "screen": screen])
        case "checkpoint":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["revision": input["revision"] ?? 0, "editor": [
                "baseline": ["title": "First note", "body": "Initial body"],
                "values": values, "dirty": true, "pending": false, "unknown": false,
                "restored": false, "draftStored": true, "canLeave": false,
            ]])
        case "leave":
            let values = input["values"] as? [String: String] ?? [:]
            let choice = input["choice"] as? String ?? ""
            let canLeave = !choice.isEmpty
            return try reply(["revision": input["revision"] ?? 0, "editor": [
                "baseline": ["title": "First note", "body": "Initial body"],
                "values": values, "dirty": !canLeave, "pending": false, "unknown": false,
                "restored": false, "draftStored": true, "canLeave": canLeave,
            ]])
        case "action":
            let action = input["action"] as! String
            actionKinds[request] = action
            actionInstances[request] = input["instance"] as? String ?? ""
            recordAction(input)
            return try reply(["response": ["version": 1]])
        case "respond":
            actionKinds[request] = "responded"
            return try reply(["response": ["version": 1]])
        case "complete":
            let kind = actionKinds[request] ?? ""
            if kind == "slow" && holdComplete {
                expect(releaseBusy.wait(timeout: .now() + 5) == .success, "release slow action")
            }
            switch kind {
            case "new":
                return try reply(["response": ["version": 1, "navigation": ["kind": "push", "route": "/notes/a"]]])
            case "info":
                return try reply(["response": ["version": 1, "navigation": ["kind": "push", "route": "/notes/a/info"]]])
            case "sheet":
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            case "apply":
                return try reply(["response": ["version": 1, "navigation": ["kind": "dismiss"]]])
            case "confirm":
                return try reply([
                    "presentationId": "p-confirm",
                    "response": ["version": 1, "presentation": [
                        "id": "confirm", "kind": "confirmation", "title": "Proceed?",
                        "choices": [["id": "ok", "label": "OK"], ["id": "cancel", "label": "Cancel", "role": "cancel"]],
                        "dismissible": true,
                    ]],
                ])
            case "replace":
                return try reply(["response": ["version": 1, "screen": replacedDetailScreen]])
            case "save":
                let values = input["values"] as? [String: String] ?? [:]
                return try reply([
                    "editor": [
                        "baseline": values, "values": values, "dirty": false, "pending": false,
                        "unknown": false, "restored": false, "draftStored": false, "canLeave": true,
                    ],
                    "response": ["version": 1, "announcement": "Saved"],
                ])
            default:
                return try reply(["response": ["version": 1]])
            }
        default:
            return try reply()
        }
    })

    let mainMenu = macMakeStandardMainMenu(appName: "MenuFixture")
    let previousMenu = NSApp.mainMenu
    NSApp.mainMenu = mainMenu
    defer { NSApp.mainMenu = previousMenu }

    var foreground = true
    var terminated = 0
    let renderer = GofastrMacRenderer(
        backend: backend,
        filePanel: MacFilePanel(),
        statusBarHost: FakeStatusBarHost(),
        isForeground: { _ in foreground },
        terminateApp: { terminated += 1 }
    )
    renderer.start(directory: dir.path, title: "MenuFixture")
    let host = NSApp.windows.first { $0.delegate === renderer } as! MacHostWindow
    defer {
        releaseBusy.signal()
        host.orderOut(nil)
        renderer.stop()
    }

    func menuTitles() -> [String] { mainMenu.items.map(\.title) }
    func submenu(_ title: String) -> NSMenu? { mainMenu.item(withTitle: title)?.submenu }

    // 1. Root list mounts its AppMenu groups alongside standard App/Edit/Go/Window menus.
    awaitUI("list app menu mounts") { menuTitles() == ["MenuFixture", "File", "Edit", "Rows", "Go", "Window"] }
    let listFile = submenu("File")!
    let listRows = submenu("Rows")!
    expect(listFile.items.map(\.title) == ["New note", "Open sheet"], "File entries preserve order and titles")
    expect(listFile.items[0].keyEquivalent == "n" && listFile.items[0].keyEquivalentModifierMask == [.command], "Cmd+N on New note")
    expect(listFile.items[1].keyEquivalent == "s" && listFile.items[1].keyEquivalentModifierMask == [.command, .shift], "Cmd+Shift+S on Open sheet")
    expect(listRows.items.map(\.title) == ["Count selected"], "Rows entry title")
    expect(listRows.items[0].keyEquivalent == "e" && listRows.items[0].keyEquivalentModifierMask == [.command], "Cmd+E on Count selected")
    expect(mainMenu.item(withTitle: "File")!.isEnabled && listFile.items.allSatisfy(\.isEnabled), "list menu items start enabled")

    // Standard Edit menu shortcuts are intact.
    let editMenu = submenu("Edit")!
    expect(editMenu.items.first { $0.title == "Copy" }?.keyEquivalent == "c", "standard Edit Copy preserved")
    expect(editMenu.items.first { $0.title == "Paste" }?.keyEquivalent == "v", "standard Edit Paste preserved")
    expect(editMenu.items.first { $0.title == "Cut" }?.keyEquivalent == "x", "standard Edit Cut preserved")
    expect(editMenu.items.first { $0.title == "Select All" }?.keyEquivalent == "a", "standard Edit Select All preserved")
    expect(editMenu.items.first { $0.title == "Undo" }?.keyEquivalent == "z", "standard Edit Undo preserved")

    // 2. Triggering list menu item carries the list's current multi-selection.
    listRows.performActionForItem(at: 0)
    awaitUI("list menu action completes") { recordedActions().count == 1 && log.matching("complete").count == 1 }
    let countValues = recordedActions()[0]["values"] as? [String: String]
    expect(recordedActions()[0]["action"] as? String == "count" && countValues?["selected"] == #"["a","b"]"#,
           "list menu action submits current selected row IDs")

    // 3. Triggering list shortcut (Cmd+Shift+S) opens a sheet, disables main menu, and sheet owns Cmd+S.
    awaitUI("list reloads after count action") {
        mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items.first?.isEnabled == true
    }
    let contentTable = mediaViews(MacTableView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(contentTable), "focus the list before opening a sheet by shortcut")
    expect(host.performKeyEquivalent(with: makeKeyEvent("s", modifiers: [.command, .shift], windowNumber: host.windowNumber)),
           "Cmd+Shift+S triggers Open Sheet")
    awaitUI("sheet attaches") { host.attachedSheet != nil }
    let sheetWin = host.attachedSheet as! MacHostWindow
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "main window app menu is disabled while sheet is open")
    let actionsBeforeSheetBlock = recordedActions().count
    submenu("Rows")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)),
           "covered main window shortcut is blocked under sheet")
    _ = mainMenu.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber))
    expect(!submenu("Rows")!.items[0].isEnabled, "main menu item remains disabled under sheet")
    expect(recordedActions().count == actionsBeforeSheetBlock, "no main-window action runs under sheet")

    // Edit text in the sheet form and fire Cmd+S on the sheet window.
    let sheetField = mediaViews(NSTextField.self, in: sheetWin.contentView!).first { $0.isEditable }!
    expect(sheetWin.makeFirstResponder(sheetField), "focus sheet text field")
    sheetField.stringValue = "Urgent"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: sheetField)
    expect(sheetWin.performKeyEquivalent(with: makeKeyEvent("s", modifiers: [.command], windowNumber: sheetWin.windowNumber)),
           "Cmd+S on sheet dispatches sheet action")
    awaitUI("sheet dismisses after Cmd+S") { host.attachedSheet == nil }
    let sheetAction = recordedActions().last!
    expect(sheetAction["action"] as? String == "apply" &&
           (sheetAction["values"] as? [String: String])?["label"] == "Urgent",
           "sheet Cmd+S submits live sheet form values")
    awaitUI("main menu re-enables after sheet closes") {
        mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items.first?.isEnabled == true
    }

    // 4. Open detail form via File -> New note; verify old list menu is retired cleanly.
    let staleListRowsMenu = submenu("Rows")!
    let staleListRowsItem = staleListRowsMenu.items[0]
    submenu("File")!.performActionForItem(at: 0)
    awaitUI("detail editor opens and updates app menu") {
        menuTitles() == ["MenuFixture", "File", "Edit", "Go", "Window", "Help"] &&
        submenu("File")?.items.map(\.title) == ["Save note", "Export note"]
    }
    expect(staleListRowsItem.target == nil && staleListRowsItem.action == nil && !staleListRowsItem.isEnabled,
           "retired menu items clear target, action, and enabled state")
    expect(staleListRowsMenu.items.isEmpty && staleListRowsMenu.delegate == nil, "retired submenu empties items and clears delegate")

    let editorFile = submenu("File")!
    let editorSaveItem = editorFile.items[0]
    expect(editorSaveItem.keyEquivalent == "s" && editorSaveItem.keyEquivalentModifierMask == [.command], "Save note shows Cmd+S")
    expect(editorFile.items[1].keyEquivalent == "e" && editorFile.items[1].keyEquivalentModifierMask == [.command], "Export note shows Cmd+E")

    // 5. Editing form fields keeps the menu item instance intact and submits live draft values.
    let titleField = mediaViews(NSTextField.self, in: host.contentView!).first { $0.isEditable }!
    let bodyView = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(titleField), "focus detail title")
    titleField.stringValue = "Updated Title"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: titleField)
    expect(host.makeFirstResponder(bodyView), "focus detail body")
    bodyView.string = "Unsaved body draft"
    bodyView.didChangeText()
    expect(submenu("File")!.items[0] === editorSaveItem, "editing form text does not rebuild menu items")

    // 6. Standard text-editing shortcuts (Cmd+A/C/V/X/Z) are NEVER hijacked while editing text.
    let actionsBeforeEditShortcuts = recordedActions().count
    bodyView.setSelectedRange(NSRange(location: 0, length: 0))
    for key in ["a", "c", "x", "v", "z"] {
        let ev = makeKeyEvent(key, modifiers: [.command], windowNumber: host.windowNumber)
        expect(!host.performKeyEquivalent(with: ev), "host does not hijack Cmd+" + key)
    }
    expect(!host.performKeyEquivalent(with: makeKeyEvent("z", modifiers: [.command, .shift], windowNumber: host.windowNumber)),
           "host does not hijack Cmd+Shift+Z")
    // Verify Edit -> Select All keeps its standard responder action and works on the focused text view.
    let selectAllItem = editMenu.items.first { $0.title == "Select All" }!
    expect(selectAllItem.target == nil && selectAllItem.action == #selector(NSText.selectAll(_:)) &&
           selectAllItem.keyEquivalent == "a" && selectAllItem.keyEquivalentModifierMask == [.command],
           "Edit -> Select All keeps first-responder Cmd+A binding")
    expect(NSApp.sendAction(selectAllItem.action!, to: host.firstResponder, from: selectAllItem),
           "Edit -> Select All dispatches to focused text view")
    expect(bodyView.selectedRange() == NSRange(location: 0, length: (bodyView.string as NSString).length),
           "Cmd+A selected all text in focused editor")
    expect(recordedActions().count == actionsBeforeEditShortcuts, "standard edit shortcuts never trigger screen actions")

    // 7. IME marked-text composition suppresses both pane shortcuts and main menu key equivalents.
    bodyView.setMarkedText("nihon", selectedRange: NSRange(location: 5, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
    expect(macIsComposingText(in: host), "body view reports active marked text")
    let cmdS = makeKeyEvent("s", modifiers: [.command], windowNumber: host.windowNumber)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is suppressed during IME composition in text view")
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    expect(mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "top File item stays openable while entry item disables during IME composition")
    expect(recordedActions().count == actionsBeforeEditShortcuts, "no action fires during marked text composition")
    bodyView.unmarkText()
    expect(!macIsComposingText(in: host), "unmarking clears IME composition")
    // Verify mainMenu re-enables and dispatches once composition ends.
    let actionsBeforeUnmarkMenuKey = recordedActions().count
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    awaitUI("mainMenu Cmd+S dispatches and settles after unmarkText") {
        recordedActions().count == actionsBeforeUnmarkMenuKey + 1 &&
        log.matching("complete").count >= recordedActions().count &&
        submenu("File")?.items.first?.isEnabled == true
    }
    expect(submenu("File")!.items[0].isEnabled, "entry item re-enables after unmarkText")

    // Also verify IME marked-text suppression inside a single-line NSTextField field editor.
    expect(host.makeFirstResponder(titleField), "focus single-line title field")
    if let fieldEditor = titleField.currentEditor() as? NSTextView {
        fieldEditor.setMarkedText("kanji", selectedRange: NSRange(location: 5, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        expect(macIsComposingText(in: host), "text field editor reports active marked text")
        expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S suppressed during text field IME composition")
        fieldEditor.unmarkText()
    }
    expect(host.makeFirstResponder(bodyView), "return focus to detail body")

    // 8. Auto-repeat Cmd+S is consumed without firing; fresh Cmd+S submits live unsaved form values.
    let actionsBeforeSave = recordedActions().count
    let repeatingCmdS = makeKeyEvent("s", modifiers: [.command], windowNumber: host.windowNumber, isRepeat: true)
    expect(host.performKeyEquivalent(with: repeatingCmdS), "window consumes auto-repeat Cmd+S")
    expect(mainMenu.performKeyEquivalent(with: repeatingCmdS), "main menu consumes auto-repeat Cmd+S")
    NSApp.sendEvent(repeatingCmdS)
    expect(editorSaveItem.isEnabled && recordedActions().count == actionsBeforeSave, "auto-repeat Cmd+S does not dispatch")

    expect(host.makeFirstResponder(titleField), "focus detail title for edit")
    titleField.stringValue = "Updated Title"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: titleField)
    expect(host.makeFirstResponder(bodyView), "focus detail body for edit")
    bodyView.string = "Draft via shortcut"
    bodyView.didChangeText()
    NSApp.sendEvent(cmdS)
    awaitUI("shortcut save completes") {
        recordedActions().count == actionsBeforeSave + 1 &&
        log.matching("complete").count >= recordedActions().count &&
        submenu("File")?.items.first?.isEnabled == true
    }
    let savedByKey = recordedActions().last!
    expect(savedByKey["action"] as? String == "save" &&
           (savedByKey["values"] as? [String: String])?["title"] == "Updated Title" &&
           (savedByKey["values"] as? [String: String])?["body"] == "Draft via shortcut",
           "Cmd+S submits current unsaved draft values")

    // Trigger via File -> Save note menu item as well.
    bodyView.string = "Draft via menu"
    bodyView.didChangeText()
    let actionsBeforeMenuSave = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    awaitUI("menu save completes") {
        recordedActions().count == actionsBeforeMenuSave + 1 &&
        log.matching("complete").count >= recordedActions().count &&
        submenu("File")?.items.first?.isEnabled == true
    }
    let savedByMenu = recordedActions().last!
    expect(savedByMenu["action"] as? String == "save" &&
           (savedByMenu["values"] as? [String: String])?["body"] == "Draft via menu",
           "File -> Save note submits current unsaved draft values")

    // 9. Split-view focus routing: Cmd+E runs content's "count" when list focused, detail's "export" when detail focused.
    expect(host.makeFirstResponder(contentTable), "focus content list table")
    let actionsBeforeContentE = recordedActions().count
    expect(mainMenu.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)),
           "main-menu Cmd+E dispatches to focused content pane")
    awaitUI("content Cmd+E completes") {
        recordedActions().count == actionsBeforeContentE + 1 &&
        log.matching("complete").count >= recordedActions().count &&
        submenu("File")?.items.first?.isEnabled == true
    }
    expect(recordedActions().last!["action"] as? String == "count", "Cmd+E in content pane ran content action, not detail")

    expect(host.makeFirstResponder(bodyView), "focus detail editor again")
    let actionsBeforeDetailE = recordedActions().count
    expect(host.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)),
           "Cmd+E in focused detail pane dispatches")
    awaitUI("detail Cmd+E completes") {
        recordedActions().count == actionsBeforeDetailE + 1 &&
        log.matching("complete").count >= recordedActions().count &&
        submenu("File")?.items.first?.isEnabled == true
    }
    expect(recordedActions().last!["action"] as? String == "export", "Cmd+E in detail pane ran detail action")

    // Check shortcut dispatch and explicit menu selection with sidebar focus.
    let sidebarTable = mediaViews(NSTableView.self, in: host.contentView!).first { $0.delegate is MacSidebarController }!
    expect(host.makeFirstResponder(sidebarTable), "focus sidebar")
    let actionsBeforeSidebar = recordedActions().count
    expect(editorSaveItem.isEnabled && editorSaveItem.keyEquivalent == "s",
           "File -> Save note still shows an enabled Cmd+S in the sidebar")
    NSApp.sendEvent(cmdS)
    expect(editorSaveItem.isEnabled && recordedActions().count == actionsBeforeSidebar,
           "application Cmd+S cannot save from the sidebar")
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    expect(editorSaveItem.isEnabled && recordedActions().count == actionsBeforeSidebar,
           "main-menu Cmd+S cannot save from the sidebar")
    expect(!host.performKeyEquivalent(with: makeKeyEvent("r", modifiers: [.command], windowNumber: host.windowNumber)),
           "sidebar focus does not trigger a detail shortcut without a menu item")
    editorFile.performActionForItem(at: 0)
    awaitUI("explicit File -> Save note completes with sidebar focus") {
        recordedActions().count == actionsBeforeSidebar + 1 && editorSaveItem.isEnabled
    }
    expect(recordedActions().last?["action"] as? String == "save", "explicit menu selection saves with sidebar focus")
    expect(host.makeFirstResponder(bodyView), "refocus detail editor")

    // 10. Busy state disables menu and blocks both menu items and shortcuts.
    holdComplete = true
    let actionsBeforeSlow = recordedActions().count
    expect(host.performKeyEquivalent(with: makeKeyEvent("b", modifiers: [.command], windowNumber: host.windowNumber)),
           "Cmd+B starts slow action")
    awaitUI("slow action is in flight") { recordedActions().count == actionsBeforeSlow + 1 }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "menu items are disabled while busy")
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked while busy")
    expect(recordedActions().count == actionsBeforeSlow + 1, "no second action starts while busy")
    holdComplete = false
    releaseBusy.signal()
    awaitUI("menu re-enables after slow action finishes") {
        mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true
    }

    // 11. Modal presentation alert blocks menu and shortcuts until answered.
    let actionsBeforeConfirm = recordedActions().count
    submenu("Help")!.performActionForItem(at: 0)
    awaitUI("confirmation alert attaches") { host.attachedSheet != nil }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "menu is disabled under modal presentation alert")
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked under modal presentation alert")
    expect(recordedActions().count == actionsBeforeConfirm + 1, "no action dispatches under modal presentation")
    host.endSheet(host.attachedSheet!, returnCode: .alertSecondButtonReturn)
    awaitUI("menu recovers after modal presentation dismissal") {
        host.attachedSheet == nil && mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true
    }

    // 12. Leave prompt (unsaved dirty form) blocks menu and shortcuts until Keep Editing.
    bodyView.string = "Dirty before leave prompt"
    bodyView.didChangeText()
    expect(!renderer.windowShouldClose(host), "dirty form asks before closing")
    awaitUI("leave prompt attaches") { host.attachedSheet != nil }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "menu is disabled under leave prompt")
    let actionsBeforePrompt = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked under leave prompt")
    expect(recordedActions().count == actionsBeforePrompt, "no action dispatches under leave prompt")
    // Second button is Keep Editing (Keep Draft = first, Keep Editing = second, Discard = third).
    host.endSheet(host.attachedSheet!, returnCode: .alertSecondButtonReturn)
    awaitUI("menu recovers after Keep Editing") {
        host.attachedSheet == nil && mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true
    }

    // Save to clear dirty state so later navigation doesn't prompt.
    let actionsBeforeCleanSave = recordedActions().count
    expect(host.performKeyEquivalent(with: cmdS), "Cmd+S saves after prompt recovery")
    awaitUI("clean save settles") { recordedActions().count == actionsBeforeCleanSave + 1 && submenu("File")?.items[0].isEnabled == true }

    // 13. Background / resigned key window disables menu and blocks shortcuts.
    foreground = false
    renderer.windowDidResignKey(Notification(name: NSWindow.didResignKeyNotification, object: host))
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled,
           "menu disables when window is not foreground")
    let actionsBeforeBg = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked when backgrounded")
    expect(recordedActions().count == actionsBeforeBg, "no action dispatches when backgrounded")
    foreground = true
    renderer.windowDidBecomeKey(Notification(name: NSWindow.didBecomeKeyNotification, object: host))
    expect(mainMenu.item(withTitle: "File")!.isEnabled && submenu("File")!.items[0].isEnabled,
           "menu re-enables when window becomes foreground")

    // 14. Push a non-form detail screen, replace it in place, then switch to a screen without AppMenu.
    expect(host.performKeyEquivalent(with: makeKeyEvent("r", modifiers: [.command], windowNumber: host.windowNumber)),
           "Cmd+R pushes info detail screen")
    awaitUI("info detail screen mounts its menu") {
        menuTitles() == ["MenuFixture", "Edit", "Info", "Go", "Window"] &&
        submenu("Info")?.items.map(\.title) == ["Replace info"] && submenu("Info")?.items.first?.isEnabled == true
    }
    let actionsBeforeReplace = recordedActions().count
    submenu("Info")!.performActionForItem(at: 0)
    awaitUI("replaced detail screen swaps menu") {
        menuTitles() == ["MenuFixture", "Edit", "Document", "Go", "Window"] &&
        submenu("Document")?.items.map(\.title) == ["Export replaced"] && submenu("Document")?.items.first?.isEnabled == true
    }
    expect(recordedActions().count == actionsBeforeReplace + 1, "replace action ran")
    expect(submenu("Document")!.items[0].keyEquivalent == "p", "replaced menu shows new shortcut Cmd+P")

    // Switch tab to Plain (no AppMenu): all managed screen menus are removed.
    sidebarTable.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("plain screen removes all dynamic menus") {
        menuTitles() == ["MenuFixture", "Edit", "Go", "Window"]
    }

    // Switch back to Notes (has AppMenu), then close the window and verify complete cleanup.
    sidebarTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("notes screen restores its menus") {
        menuTitles() == ["MenuFixture", "File", "Edit", "Rows", "Go", "Window"]
    }
    let closedFileMenu = submenu("File")!
    let closedFileItem = closedFileMenu.items[0]
    let closedTarget = closedFileItem.target
    let closedAction = closedFileItem.action
    let closedToken = closedFileItem.representedObject
    host.close()
    expect(terminated == 1, "closing clean window triggers terminate callback")
    expect(menuTitles() == ["MenuFixture", "Edit", "Window"], "window close removes managed screen menus and Go menu")
    expect(closedFileMenu.items.isEmpty && closedFileMenu.delegate == nil, "window close empties managed submenus")
    expect(closedFileItem.target == nil && closedFileItem.action == nil && !closedFileItem.isEnabled,
           "window close clears targets and disables retired menu items")
    expect(host.onKeyEquivalent == nil, "window close detaches key-equivalent handler")
    let actionsAfterClose = recordedActions().count
    if let closedTarget, let closedAction {
        let syntheticStale = NSMenuItem(title: "Stale", action: closedAction, keyEquivalent: "")
        syntheticStale.representedObject = closedToken
        syntheticStale.isEnabled = true
        _ = NSApp.sendAction(closedAction, to: closedTarget, from: syntheticStale)
    }
    expect(!host.performKeyEquivalent(with: makeKeyEvent("n", modifiers: [.command], windowNumber: host.windowNumber)),
           "shortcuts do not fire after window close")
    expect(recordedActions().count == actionsAfterClose, "no action dispatches after window close")
}
`
