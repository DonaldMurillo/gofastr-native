package macos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAppKitSecondaryWindowsNativeUIContract(t *testing.T) {
	t.Parallel()
	screens := mustVal(gallery.New())(t)
	drafts := mustVal(behavior.NewFileDraftStore(t.TempDir()))(t)
	rt := mustVal(nativeui.NewRuntime(screens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 16}))(t)
	ctx := context.Background()
	hello := func(withSecondary bool) string {
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityDrafts:     nativeui.SupportAvailable,
		}
		if withSecondary {
			caps[nativeui.CapabilitySecondaryWindows] = nativeui.SupportAvailable
		}
		reply := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: caps}})
		if reply.Error != nil || reply.Connection == "" || !reply.RecoverableCloseDiscard {
			t.Fatalf("hello(secondary=%t): %+v", withSecondary, reply)
		}
		return reply.Connection
	}
	legacy := hello(false)
	legacyRoot := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "open", Connection: legacy, Route: gallery.Root})
	if legacyRoot.Error != nil || slices.ContainsFunc(legacyRoot.Screen.Actions, func(a nativeui.Action) bool { return a.WindowRoute != "" }) {
		t.Fatalf("downgraded appkit: %+v", legacyRoot)
	}
	_ = rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "disconnect", Connection: legacy})

	primary := hello(true)
	root := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "open", Connection: primary, Route: gallery.Root})
	if root.Error != nil || !slices.ContainsFunc(root.Screen.Actions, func(a nativeui.Action) bool { return a.WindowRoute == "/gallery/draft" }) {
		t.Fatalf("primary window missing /gallery/draft action: %+v", root)
	}
	secondary := hello(true)
	draft := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "open", Connection: secondary, Route: "/gallery/draft"})
	if draft.Error != nil {
		t.Fatal(draft.Error)
	}
	third := hello(true)
	if conflict := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "open", Connection: third, Route: "/gallery/draft"}); conflict.Error == nil || conflict.Error.Code != "conflict" {
		t.Fatalf("expected draft conflict, got %+v", conflict)
	}
	if r := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "disconnect", Connection: third}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if keep := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "leave", Connection: secondary, Instance: draft.Instance, Choice: "keep", Revision: 1, Values: map[string]string{"draft-text": "appkit secondary draft"}}); keep.Error != nil || keep.Editor == nil || !keep.Editor.DraftStored || !keep.Editor.CanLeave {
		t.Fatalf("keep draft: %+v", keep)
	}
	if r := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "disconnect", Connection: secondary}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if snap := rt.Inspect(); len(snap.Connections) != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].Route != gallery.Root {
		t.Fatalf("after secondary disconnect: %+v", snap)
	}
	reopenedConn := hello(true)
	if reopened := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "open", Connection: reopenedConn, Route: "/gallery/draft"}); reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["draft-text"] != "appkit secondary draft" {
		t.Fatalf("reopened draft: %+v", reopened)
	}
	_ = rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "disconnect", Connection: reopenedConn})
	_ = rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "disconnect", Connection: primary})
	if snap := rt.Inspect(); len(snap.Connections) != 0 || len(snap.Sessions) != 0 {
		t.Fatalf("after full disconnect: %+v", snap)
	}
}

type quitDraftStore struct {
	*behavior.FileDraftStore
	failKey string
	clears  []string
	failed  bool
}

func (store *quitDraftStore) ClearIfRevision(ctx context.Context, key string, revision behavior.DraftRevision) (bool, error) {
	store.clears = append(store.clears, key)
	cleared, err := store.FileDraftStore.ClearIfRevision(ctx, key, revision)
	if cleared && err == nil && key == store.failKey {
		store.failKey, store.failed = "", true
		return true, errors.New("simulated draft directory sync failure")
	}
	return cleared, err
}

func TestAppKitSecondaryWindowsWithNativeUIRuntime(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, realRuntimeBridgeProgram)
	screens := mustVal(gallery.New())(t)
	var mu sync.Mutex
	var rt *nativeui.Runtime
	var drafts *quitDraftStore
	var starts, stops int
	runMacRPC(t, exe, []string{t.TempDir()}, func(ctx context.Context, req map[string]any) (map[string]any, bool) {
		str := func(k string) string { v, _ := req[k].(string); return v }
		resp := map[string]any{}
		switch str("op") {
		case "start":
			mu.Lock()
			starts++
			if fs, err := behavior.NewFileDraftStore(str("dir")); err != nil {
				resp["error"] = err.Error()
			} else {
				drafts = &quitDraftStore{FileDraftStore: fs}
				var rerr error
				rt, rerr = nativeui.NewRuntime(screens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 16})
				if rerr != nil {
					resp["error"] = rerr.Error()
				}
			}
			mu.Unlock()
		case "stop":
			mu.Lock()
			stops++
			mu.Unlock()
		case "root":
			resp["root"] = gallery.Root
		case "command":
			mu.Lock()
			cur := rt
			mu.Unlock()
			if reply, err := cur.CommandJSON(ctx, str("payload")); err != nil {
				resp["error"] = err.Error()
			} else {
				resp["reply"] = reply
			}
		case "inspect":
			mu.Lock()
			cur := rt
			mu.Unlock()
			snap := cur.Inspect()
			resp["connections"], resp["sessions"] = len(snap.Connections), len(snap.Sessions)
		case "fail-clear":
			drafts.failKey, drafts.clears, drafts.failed = str("key"), nil, false
		case "clear-log":
			resp["keys"], resp["failed"] = drafts.clears, drafts.failed
		case "inspect-draft":
			key := str("key")
			route, field := "/gallery/draft", "draft-text"
			if key == "stock-note-boxes" {
				route, field = "/gallery/table/{id}", "note"
			}
			if snap, found, err := drafts.Load(ctx, key); err != nil {
				resp["error"] = err.Error()
			} else if found {
				resp["text"] = snap.Current[field]
			}
			for _, s := range rt.Inspect().Sessions {
				if s.Route == route && s.Editor != nil {
					resp["dirty"] = s.Editor.Dirty
				}
			}
		case "done":
			return resp, true
		}
		return resp, false
	})
	if starts != 1 || stops != 1 {
		t.Fatalf("expected 1 start and 1 stop, got starts=%d stops=%d", starts, stops)
	}
}

func TestStatusItemEmbeddedAndWired(t *testing.T) {
	statusText, macText := readMacSrc(t, "GofastrMacStatusItem.swift"), readMacSrc(t, "GofastrMac.swift")
	for _, want := range []string{"protocol MacStatusBarHost", "NSStatusItem.variableLength", "removeStatusItem", "setAccessibilityLabel", "button.toolTip", "macStatusItemActions"} {
		if !strings.Contains(statusText, want) {
			t.Fatalf("GofastrMacStatusItem.swift missing %q", want)
		}
	}
	for _, want := range []string{"statusBarHost: MacStatusBarHost = MacSystemStatusBarHost()", "statusItem.install(appName: title)", "statusItem.uninstall()", "window.performClose(nil)"} {
		if !strings.Contains(macText, want) {
			t.Fatalf("GofastrMac.swift missing %q", want)
		}
	}
}

func TestAppMenuAndShortcutWireContract(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app := mustVal(nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor", Text: "Body",
				Actions: []nativeui.Action{{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"}, {ID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E"}},
				AppMenu: []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Save note"}, {ActionID: "export", Label: "Export"}}}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"save": noop, "export": noop},
	}))(t)
	raw := mustVal(app.RenderJSON(context.Background(), "/", "{}"))(t)
	for _, want := range []string{`"appMenu":[`, `"entries":[`, `"actionId":"save"`, `"actionId":"export"`, `"shortcut":"Ctrl+S"`, `"shortcut":"Ctrl+Shift+E"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("RenderJSON missing %s in %s", want, raw)
		}
	}
	var rawMap map[string]any
	must(t, json.Unmarshal([]byte(raw), &rawMap))
	sm := rawMap["screen"].(map[string]any)
	groups := sm["appMenu"].([]any)
	gm := groups[0].(map[string]any)
	entries := gm["entries"].([]any)
	e0, e1 := entries[0].(map[string]any), entries[1].(map[string]any)
	acts := sm["actions"].([]any)
	a0, a1 := acts[0].(map[string]any), acts[1].(map[string]any)
	if len(groups) != 1 || gm["label"] != "File" || len(entries) != 2 ||
		e0["actionId"] != "save" || e0["label"] != "Save note" || e1["actionId"] != "export" || e1["label"] != "Export" ||
		len(acts) != 2 || a0["id"] != "save" || a0["shortcut"] != "Ctrl+S" || a1["id"] != "export" || a1["shortcut"] != "Ctrl+Shift+E" {
		t.Fatalf("unexpected menu/action wire JSON: %s", raw)
	}
}

const secondaryWindowChecks = `
func checkSecondaryWindowRouteValidation() {
    for valid in ["/", "/draft", "/gallery/draft", "/notes/new"] {
        expect(macValidWindowRoute(valid), "literal route should be accepted: " + valid)
    }
    let tooLong = "/" + String(repeating: "a", count: 256)
    for invalid in ["", "draft", "https://example.com/draft", "/draft?value=x", "/draft#section", "/notes/{id}", "/a b", "/a\\b", "/a\nb", tooLong] {
        expect(!macValidWindowRoute(invalid), "invalid route should be rejected: " + invalid)
    }
}

func checkFullBleedWindowChrome(in dir: URL) throws {
    let lock = NSLock()
    var mode = "bare"
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        func makeReply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        lock.lock()
        let current = mode
        lock.unlock()
        switch input["kind"] as! String {
        case "hello":
            let caps = (input["hello"] as! [String: Any])["capabilities"] as! [String: String]
            return try makeReply(["connection": "fb-conn", "contract": ["version": 1, "renderer": "appkit", "capabilities": caps]])
        case "open":
            let route = input["route"] as? String ?? "/"
            var screen: [String: Any] = ["route": route, "title": "Workspace", "text": "Body"]
            switch current {
            case "bare":
                screen["theme"] = ["appearance": "dark", "background": ["solidHex": "#141416"], "fullBleed": true]
            case "compact":
                screen["theme"] = ["appearance": "dark", "background": ["solidHex": "#141416"], "fullBleed": true]
                screen["actions"] = [["id": "new", "label": "New", "primary": true]]
            default:
                break
            }
            return try makeReply(["instance": "fb-\(current)", "screen": screen])
        case "action":
            let next = input["action"] as? String ?? "standard"
            lock.lock()
            mode = next
            lock.unlock()
            return try makeReply(["response": ["navigation": ["kind": "reload"]]])
        default:
            return try makeReply([:])
        }
    })
    let hooks = MacWindowHooks(terminate: {}, replyTerminate: { _ in })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
    renderer.start(directory: dir.path, title: "FullBleedTest")
    awaitUI("full-bleed bare screen opens") { renderer.hostWindow != nil && !renderer.isBusy }
    let win = renderer.hostWindow!
    expect(win.styleMask.contains(.fullSizeContentView), "full-bleed uses fullSizeContentView")
    expect(win.titleVisibility == .hidden, "full-bleed hides title text")
    expect(win.titlebarAppearsTransparent, "full-bleed uses transparent titlebar")
    expect(win.titlebarSeparatorStyle == .none, "full-bleed removes titlebar separator")
    expect(win.isMovableByWindowBackground, "full-bleed enables window background dragging")
    expect(win.toolbar?.isVisible == false, "full-bleed without toolbar items hides empty toolbar")
    expect(win.appearance?.name == .darkAqua, "full-bleed applies dark appearance")
    lock.lock(); mode = "compact"; lock.unlock()
    let compact = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
    compact.start(directory: dir.path, title: "CompactTest")
    awaitUI("full-bleed compact screen opens") { compact.hostWindow != nil && !compact.isBusy }
    let compactWin = compact.hostWindow!
    expect(compactWin.titleVisibility == .hidden && compactWin.titlebarAppearsTransparent, "compact full-bleed hides titlebar")
    expect(compactWin.toolbar?.isVisible == true && compactWin.toolbarStyle == .unifiedCompact, "full-bleed with actions uses compact toolbar")
    lock.lock(); mode = "standard"; lock.unlock()
    let standard = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
    standard.start(directory: dir.path, title: "StandardTest")
    awaitUI("standard screen opens") { standard.hostWindow != nil && !standard.isBusy }
    let stdWin = standard.hostWindow!
    expect(stdWin.titleVisibility == .visible && !stdWin.titlebarAppearsTransparent && stdWin.toolbarStyle == .unified && stdWin.toolbar?.isVisible == true && !stdWin.isMovableByWindowBackground, "standard screen keeps default titlebar chrome")
    win.close()
    compactWin.close()
    stdWin.close()
    renderer.stop()
    compact.stop()
    standard.stop()
}
func checkSecondaryWindowsLegacyDiscard(in dir: URL, acceptsSecondaryWindows: Bool, quit: Bool, multiple: Bool = false) throws {
    let lock = NSLock()
    var hellos: [[String: String]] = []
    var choices: [String] = []
    var disconnects = 0
    var stops = 0
    let screen: [String: Any] = ["route": "/", "title": "Legacy Root", "form": [
            "fields": [["key": "note", "label": "Note", "kind": "text", "value": ""]], "draft": ["key": "legacy-draft", "discard": "Discard Changes"], ], ]
    let backend = GofastrMacBackend(start: { _ in }, stop: { lock.lock(); stops += 1; lock.unlock() }, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            lock.lock()
            defer { lock.unlock() }
            switch input["kind"] as! String {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                hellos.append(caps)
                if acceptsSecondaryWindows { return try reply(["connection": "legacy-conn", "contract": ["version": 1, "renderer": "appkit", "capabilities": caps], ]) }
                if caps["secondary-windows/v1"] != nil { return try reply(["error": ["code": "protocol", "message": "nativeui: invalid capability \"secondary-windows/v1\""]]) }
                return try reply(["connection": "legacy-conn"])
            case "open":
                let route = input["route"] as? String ?? "/"
                let model = screen.merging(["route": route]) { $1 }
                return try reply(["instance": route, "screen": model])
            case "checkpoint", "leave":
                let choice = input["choice"] as? String ?? ""
                if input["kind"] as? String == "leave" { choices.append(choice) }
                let values = choice == "discard" ? ["note": ""] : input["values"] as? [String: String] ?? [:]
                let dirty = values["note"]?.isEmpty == false
                let editor: [String: Any] = ["baseline": ["note": ""], "values": values, "dirty": dirty, "pending": false, "unknown": false, "restored": false, "draftStored": dirty, "canLeave": !dirty, ]
                return try reply(["revision": input["revision"] ?? 0, "editor": editor])
            case "disconnect":
                disconnects += 1
                return try reply([:])
            default:
                return try reply([:])
            }
        })
    var promptedOn: NSWindow?
    var terminated = false
    var terminateReplies: [Bool] = []
    var hooks = MacWindowHooks()
    hooks.askLeave = { owner, _, hasDraft, done in
        expect(hasDraft, "legacy editor prompts with a draft option")
        promptedOn = owner
        done("discard")
    }
    hooks.terminate = { terminated = true }
    hooks.replyTerminate = { terminateReplies.append($0) }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
    renderer.start(directory: dir.path, title: "Legacy")
    awaitUI("legacy hello opens root") { renderer.isStarted }
    let window = renderer.hostWindow!
    defer { window.orderOut(nil) }
    lock.lock()
    let seenHellos = hellos
    lock.unlock()
    expect(seenHellos.count == (acceptsSecondaryWindows ? 1 : 2), "only a rejected hello triggers a downgrade")
    expect(seenHellos[0]["secondary-windows/v1"] == "available", "initial hello advertises secondary-windows/v1")
    expect(renderer.secondaryWindowsEnabled == acceptsSecondaryWindows, "renderer honors secondary window negotiation")
    if !acceptsSecondaryWindows {
        expect(seenHellos[1] == seenHellos[0].filter { $0.key != "secondary-windows/v1" }, "downgraded hello drops only secondary-windows/v1")
        var openRefused = false
        renderer.openSecondaryWindow(route: "/draft") { result in
            if case .failure = result { openRefused = true }
        }
        awaitUI("secondary open refuses after downgrade") { openRefused }
        expect(renderer.secondaryWindowRenderers.isEmpty, "downgraded renderer refuses secondary windows")
    }
    let field = mediaViews(NSTextField.self, in: window.contentView!).first { $0.identifier?.rawValue == "note" }!
    field.stringValue = "unsaved text"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: field)
    expect(renderer.hasUnsavedEdits, "legacy primary editor is dirty before close or quit")
    if multiple {
        var second: GofastrMacRenderer?
        renderer.openSecondaryWindow(route: "/draft") { result in
            if case .success(let opened) = result { second = opened }
        }
        awaitUI("legacy runtime opens the secondary editor") { second?.isStarted == true }
        let secondaryField = mediaViews(NSTextField.self, in: second!.hostWindow!.contentView!).first { $0.identifier?.rawValue == "note" }!
        secondaryField.stringValue = "secondary unsaved text"
        NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: secondaryField)
        expect(renderer.shouldTerminate() == .terminateLater, "legacy multi-editor quit asks before discarding")
        awaitUI("legacy multi-editor quit settles") { !terminateReplies.isEmpty }
        expect(terminateReplies == [false], "legacy multi-editor discard must cancel quit")
        lock.lock()
        let seenChoices = choices
        lock.unlock()
        expect(seenChoices == ["", ""], "legacy quit must preserve both drafts before any discard")
        expect(renderer.hasUnsavedEdits && second!.hasUnsavedEdits, "both legacy editors remain dirty")
        renderer.stop()
        return
    }
    if quit {
        expect(renderer.shouldTerminate() == .terminateLater, "dirty legacy primary prompts on quit")
        awaitUI("legacy quit decision settles") { !terminateReplies.isEmpty }
        expect(terminateReplies == [true], "Discard Changes allows legacy primary quit")
    } else {
        expect(!renderer.windowShouldClose(window), "dirty legacy primary prompts on close")
        awaitUI("legacy close decision settles") { renderer.coordinator?.isClosingAll == false }
        expect(renderer.isClosingOrClosed && terminated, "Discard Changes closes the legacy primary window")
    }
    expect(promptedOn === window, "Discard Changes is prompted on the legacy primary window")
    renderer.stop()
    lock.lock()
    let seenChoices = choices
    let disconnectCount = disconnects
    let stopCount = stops
    lock.unlock()
    expect(seenChoices == ["", "discard"], "legacy close or quit uses the original discard choice once")
    expect(disconnectCount == (acceptsSecondaryWindows ? 1 : 0), "disconnect follows secondary window negotiation")
    expect(stopCount == 1, "legacy backend stops once")
}
func checkSecondaryWindowStop(in dir: URL, worker: Bool) {
    let lock = NSLock()
    var active = Set<String>()
    var disconnects: [String] = []
    var remainingAtStop: [Int] = []
    let backend = GofastrMacBackend(start: { _ in }, stop: {
        lock.withLock { remainingAtStop.append(active.count) }
    }, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        return lock.withLock {
            switch input["kind"] as? String {
            case "hello":
                let id = "conn-\(active.count + 1)"
                active.insert(id)
                return #"{"version":1,"connection":"\#(id)","contract":{"capabilities":{"secondary-windows/v1":"available"}}}"#
            case "open":
                let route = input["route"] as! String
                return #"{"version":1,"instance":"i\#(active.count)","screen":{"route":"\#(route)","title":"Stop","text":"Ready"}}"#
            case "disconnect":
                let id = input["connection"] as! String
                disconnects.append(id)
                active.remove(id)
            default: break
            }
            return #"{"version":1}"#
        }
    })
    let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: FakeStatusBarHost(), terminateApp: {})
    primary.start(directory: dir.path, title: "Stop")
    awaitUI("primary starts before stop") { primary.isStarted }
    primary.coordinator!.openSecondary(route: "/draft", requestedBy: primary) { _ in }
    awaitUI("secondary starts before stop") { primary.secondaryWindowRenderers.first?.isStarted == true }
    lock.withLock { expect(active == ["conn-1", "conn-2"] && disconnects.isEmpty, "both connections open before stop") }
    if worker {
        let returned = DispatchSemaphore(value: 0)
        DispatchQueue.global().async {
            primary.stop()
            returned.signal()
        }
        expect(returned.wait(timeout: .now() + 3) == .success, "worker stop does not wait for AppKit")
    } else { primary.stop() }
    func verifyStop() {
        lock.withLock {
            expect(disconnects.sorted() == ["conn-1", "conn-2"] && remainingAtStop == [0] && active.isEmpty, "each connection disconnects once before backend stop: \(disconnects), remaining at stop: \(remainingAtStop)")
        }
    }
    verifyStop()
    awaitUI("stop closes secondary windows") { primary.secondaryWindowRenderers.isEmpty }
    primary.stop()
    verifyStop()
    primary.hostWindow?.orderOut(nil)
}
func checkSecondaryWindowsLifecycle(in dir: URL) throws {
    let lock = NSLock()
    var nextConn = 0
    var nextInst = 0
    var activeConns: Set<String> = []
    var disconnects: [String] = []
    var actionConnections: [String] = []
    var leaveLog: [(connection: String, choice: String)] = []
    var starts = 0
    var stops = 0
    let releaseSlowAction = DispatchSemaphore(value: 0)
    let slowActionEntered = DispatchSemaphore(value: 0)
    let rootScreen: [String: Any] = ["route": "/", "title": "Main Hub", "actions": [
            ["id": "open-draft", "label": "Open draft in new window", "primary": true, "windowRoute": "/draft"], ["id": "open-inspector", "label": "Open inspector", "icon": "info", "windowRoute": "/inspector"],
            ["id": "open-third", "label": "Open third", "windowRoute": "/third"], ["id": "slow", "label": "Slow Action", "icon": "refresh"], ["id": "export", "label": "Save As", "icon": "file"], ],
        "form": ["fields": [["key": "main-note", "label": "Main note", "kind": "text", "value": ""]],
            "draft": ["key": "main-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"], ], ]
    let draftScreen: [String: Any] = ["route": "/draft", "title": "Secondary Draft", "actions": [
            ["id": "show-sheet", "label": "Show Sheet", "primary": true], ["id": "slow", "label": "Slow Action", "icon": "refresh"], ["id": "export", "label": "Save As", "icon": "file"], ],
        "form": ["fields": [["key": "draft-text", "label": "Draft", "kind": "text", "value": ""]],
            "draft": ["key": "secondary-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"], ], ]
    let inspectorScreen: [String: Any] = ["route": "/inspector", "title": "Inspector", "text": "Inspector body", ]
    let thirdScreen: [String: Any] = ["route": "/third", "title": "Third Window", "text": "Third body", ]
    let sheetScreen: [String: Any] = ["route": "/sheet", "title": "Secondary Sheet", "text": "Sheet body", "actions": [["id": "done", "label": "Done", "primary": true]], ]
    let exporter: [String: Any] = ["id": "def-export", "export": ["name": "Note.txt", "data": Data("hi".utf8).base64EncodedString()]]
    var actionsByRequest: [String: (action: String, connection: String)] = [:]
    var dirtyByInstance: [String: Bool] = [:]
    let backend = GofastrMacBackend(start: { _ in lock.lock(); starts += 1; lock.unlock() }, stop: { lock.lock(); stops += 1; lock.unlock() }, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            let kind = input["kind"] as! String
            let conn = input["connection"] as? String ?? ""
            let inst = input["instance"] as? String ?? ""
            let req = input["requestId"] as? String ?? ""
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            func editorJSON(values: [String: String], dirty: Bool, canLeave: Bool) -> [String: Any] {
                ["baseline": [:], "values": values, "dirty": dirty, "pending": false, "unknown": false, "restored": false, "draftStored": dirty, "canLeave": canLeave, ]
            }
            switch kind {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                expect(caps["secondary-windows/v1"] == "available", "hello advertises secondary-windows/v1")
                lock.lock()
                nextConn += 1
                let id = "conn-\(nextConn)"
                activeConns.insert(id)
                lock.unlock()
                return try reply(["connection": id, "contract": ["version": 1, "renderer": "appkit", "capabilities": caps], "recoverableCloseDiscard": true, ])
            case "open":
                let route = input["route"] as! String
                let screen: [String: Any]
                switch route {
                case "/": screen = rootScreen
                case "/draft": screen = draftScreen
                case "/inspector": screen = inspectorScreen
                case "/third": screen = thirdScreen
                case "/sheet": screen = sheetScreen
                default:
                    return try reply(["error": ["code": "not_found", "message": "Unknown route " + route]])
                }
                lock.lock()
                nextInst += 1
                let instanceID = "inst-\(nextInst)"
                dirtyByInstance[instanceID] = false
                lock.unlock()
                return try reply(["instance": instanceID, "screen": screen])
            case "checkpoint":
                let values = input["values"] as? [String: String] ?? [:]
                let dirty = values.values.contains { !$0.isEmpty }
                lock.lock()
                dirtyByInstance[inst] = dirty
                lock.unlock()
                return try reply(["revision": input["revision"] ?? 0, "editor": editorJSON(values: values, dirty: dirty, canLeave: !dirty)])
            case "leave":
                let values = input["values"] as? [String: String] ?? [:]
                let choice = input["choice"] as? String ?? ""
                let dirty = values.values.contains { !$0.isEmpty }
                if !choice.isEmpty {
                    lock.lock()
                    leaveLog.append((conn, choice))
                    dirtyByInstance[inst] = false
                    lock.unlock()
                    return try reply(["editor": editorJSON(values: values, dirty: choice == "keep", canLeave: true)])
                }
                return try reply(["editor": editorJSON(values: values, dirty: dirty, canLeave: !dirty)])
            case "action":
                let action = input["action"] as! String
                lock.lock()
                actionConnections.append(conn + ":" + action)
                actionsByRequest[req] = (action, conn)
                lock.unlock()
                if action == "slow" {
                    slowActionEntered.signal()
                    expect(releaseSlowAction.wait(timeout: .now() + 5) == .success, "slow action released")
                }
                return try reply(["response": ["version": 1]])
            case "complete":
                lock.lock()
                let pair = actionsByRequest[req]
                lock.unlock()
                if let pair {
                    switch pair.action {
                    case "show-sheet":
                        return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
                    case "done":
                        return try reply(["response": ["version": 1, "navigation": ["kind": "dismiss"]]])
                    case "export":
                        return try reply(["fileId": "f-\(pair.connection)", "response": ["version": 1, "files": exporter]])
                    default:
                        return try reply(["response": ["version": 1, "announcement": "Done"]])
                    }
                }
                return try reply(["response": ["version": 1]])
            case "file-result":
                return try reply(["response": ["version": 1]])
            case "disconnect":
                lock.lock()
                activeConns.remove(conn)
                disconnects.append(conn)
                lock.unlock()
                return try reply([:])
            default:
                return try reply([:])
            }
        })
    var panelOwners: [NSWindow] = []
    var promptLog: [(window: NSWindow, prompt: MacLeavePrompt, hasDraft: Bool)] = []
    var nextPromptAnswers: [String] = []
    var errorLog: [(window: NSWindow?, message: String)] = []
    var holdPromptOn: NSWindow?
    var pendingPrompt: ((String) -> Void)?
    var terminated = false
    func makePanel() -> MacFilePanel {
        MacFilePanel { _, owner, callback in
            panelOwners.append(owner)
            callback(.cancel, nil)
        }
    }
    var hooks = MacWindowHooks()
    hooks.makeFilePanel = makePanel
    hooks.askLeave = { owner, prompt, hasDraft, done in
        promptLog.append((owner, prompt, hasDraft))
        if owner === holdPromptOn {
            holdPromptOn = nil
            let alert = NSAlert()
            alert.messageText = prompt.title
            var answer = ""
            alert.beginSheetModal(for: owner) { _ in done(answer) }
            pendingPrompt = { choice in
                answer = choice
                owner.endSheet(alert.window)
            }
            return
        }
        let answer = nextPromptAnswers.isEmpty ? "" : nextPromptAnswers.removeFirst()
        done(answer)
    }
    hooks.presentError = { owner, message in errorLog.append((owner, message)) }
    hooks.terminate = { terminated = true }
    hooks.maxSecondaryWindows = 2
    let primary = GofastrMacRenderer(backend: backend, filePanel: makePanel(), hooks: hooks)
    primary.start(directory: dir.path, title: "Main Hub")
    awaitUI("primary window starts") { primary.isStarted }
    let primaryWindow = primary.hostWindow!
    defer {
        primaryWindow.orderOut(nil)
        primary.stop()
    }
    func toolbar(_ title: String, in win: NSWindow) -> NSToolbarItem? {
        win.toolbar?.items.first { $0.label == title }
    }
    func click(_ title: String, in win: NSWindow) {
        let item = toolbar(title, in: win)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar " + title)
    }
    func textField(id: String, in view: NSView) -> NSTextField? {
        mediaViews(NSTextField.self, in: view).first { $0.identifier?.rawValue == id }
    }
    func editText(_ field: NSTextField, to value: String) {
        field.stringValue = value
        NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: field)
    }
    weak var weakSecondary: GofastrMacRenderer?
    autoreleasepool {
        click("Open draft in new window", in: primaryWindow)
        awaitUI("secondary draft window opens") { primary.secondaryWindowRenderers.first?.isStarted == true }
        let secondary = primary.secondaryWindowRenderers[0]
        weakSecondary = secondary
        let secondaryWindow = secondary.hostWindow!
        expect(secondaryWindow !== primaryWindow, "secondary owns a distinct NSWindow")
        expect(secondaryWindow.title == "Secondary Draft", "secondary window title matches its screen")
        expect(secondaryWindow.initialFirstResponder === textField(id: "draft-text", in: secondaryWindow.contentView!), "secondary window sets initialFirstResponder to its first form control")
        lock.lock()
        expect(activeConns.count == 2, "primary and secondary have separate connections")
        expect(actionConnections.isEmpty, "windowRoute action never dispatches a Go action command")
        lock.unlock()
        click("Open draft in new window", in: primaryWindow)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        expect(primary.secondaryWindowRenderers.count == 1 && primary.secondaryWindowRenderers[0] === secondary, "reopening same route reuses existing secondary window")
        lock.lock()
        expect(activeConns.count == 2, "reusing existing window creates no extra connection")
        lock.unlock()
        click("Slow Action", in: primaryWindow)
        expect(slowActionEntered.wait(timeout: .now() + 5) == .success, "primary entered slow action")
        expect(primary.isBusy && !secondary.isBusy, "primary busy state does not block secondary window")
        click("Show Sheet", in: secondaryWindow)
        awaitUI("secondary opens its own sheet while primary is busy") { secondaryWindow.attachedSheet != nil }
        expect(primaryWindow.attachedSheet == nil, "secondary sheet does not attach to primary window")
        let sheetController = secondaryWindow.attachedSheet!.contentViewController as! MacSheetController
        sheetController.onAction?("done")
        awaitUI("secondary sheet dismisses") { secondaryWindow.attachedSheet == nil }
        click("Save As", in: secondaryWindow)
        awaitUI("secondary file panel runs") { panelOwners.count == 1 }
        expect(panelOwners[0] === secondaryWindow, "secondary file panel attaches to secondary window")
        releaseSlowAction.signal()
        awaitUI("primary slow action finishes") { !primary.isBusy }
        click("Save As", in: primaryWindow)
        awaitUI("primary file panel runs") { panelOwners.count == 2 }
        expect(panelOwners[1] === primaryWindow, "primary file panel attaches to primary window")
        let mainField = textField(id: "main-note", in: primaryWindow.contentView!)!
        let draftField = textField(id: "draft-text", in: secondaryWindow.contentView!)!
        editText(mainField, to: "primary unsaved edit")
        editText(draftField, to: "secondary unsaved edit")
        expect(primary.hasUnsavedEdits && secondary.hasUnsavedEdits, "both windows track independent dirty state")
        nextPromptAnswers = [""]
        expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary delays close for prompt")
        awaitUI("secondary prompt answered") { promptLog.count == 1 && !secondary.isBusy }
        expect(promptLog[0].window === secondaryWindow && promptLog[0].hasDraft, "secondary leave prompt attaches strictly to secondary window")
        expect(primary.secondaryWindowRenderers.count == 1 && draftField.stringValue == "secondary unsaved edit", "Keep Editing keeps secondary window and edits intact")
        nextPromptAnswers = ["keep"]
        expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary asks before closing")
        awaitUI("secondary closes and disconnects") { primary.secondaryWindowRenderers.isEmpty && promptLog.count == 2 }
        expect(primary.hasUnsavedEdits && mainField.stringValue == "primary unsaved edit", "closing secondary leaves primary edits untouched")
        lock.lock()
        expect(activeConns.count == 1 && disconnects == ["conn-2"], "closing secondary disconnects only its connection")
        expect(leaveLog.count == 1 && leaveLog[0].connection == "conn-2" && leaveLog[0].choice == "keep", "secondary leave ran on secondary connection")
        expect(stops == 0 && !terminated, "closing secondary does not stop the app")
        lock.unlock()
    }
    panelOwners.removeAll()
    promptLog.removeAll()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    expect(weakSecondary == nil, "closed secondary renderer deallocated with no retain cycle")
    var failedOpenErr: Error?
    var failedOpenDone = false
    primary.openSecondaryWindow(route: "/missing") { result in
        if case .failure(let error) = result { failedOpenErr = error }
        failedOpenDone = true
    }
    awaitUI("failed open settles") { failedOpenDone }
    expect(failedOpenErr != nil && primary.secondaryWindowRenderers.isEmpty, "failed open leaves no secondary window")
    lock.lock()
    expect(activeConns.count == 1, "failed open releases its connection immediately")
    lock.unlock()
    click("Open draft in new window", in: primaryWindow)
    click("Open inspector", in: primaryWindow)
    awaitUI("two secondary windows open up to cap") { primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted) }
    let countBeforeCap = errorLog.count
    var capError: Error?
    var capDone = false
    primary.openSecondaryWindow(route: "/third") { result in
        if case .failure(let error) = result { capError = error }
        capDone = true
    }
    awaitUI("cap refusal settles") { capDone }
    expect(capError != nil && primary.secondaryWindowRenderers.count == 2, "window cap refuses opening beyond limit")
    expect(errorLog.count == countBeforeCap, "explicit ready callback receives error without duplicate alert")
    primary.openSecondaryWindow(route: "/third")
    awaitUI("cap alert surfaces on requesting window") { errorLog.count == countBeforeCap + 1 }
    expect(errorLog.last?.window === primaryWindow, "cap alert belongs to requesting window")
    let inspector = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Inspector" }!
    let inspectorWindow = inspector.hostWindow!
    expect(inspector.windowShouldClose(inspectorWindow), "clean secondary closes without prompt")
    inspectorWindow.close()
    awaitUI("inspector closed") { primary.secondaryWindowRenderers.count == 1 }
    primary.openSecondaryWindow(route: "/third")
    awaitUI("third opens after freeing slot") { primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted) }
    let third = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Third Window" }!
    third.hostWindow?.close()
    awaitUI("third closed") { primary.secondaryWindowRenderers.count == 1 }
    let draft2 = primary.secondaryWindowRenderers[0]
    let draft2Window = draft2.hostWindow!
    let draft2Field = textField(id: "draft-text", in: draft2Window.contentView!)!
    let primaryField = textField(id: "main-note", in: primaryWindow.contentView!)!
    lock.lock()
    let disconnectsBeforeClose = disconnects
    lock.unlock()
    func answerHeldPrompt(_ choice: String) {
        let answer = pendingPrompt!
        pendingPrompt = nil
        answer(choice)
    }
    promptLog.removeAll()
    holdPromptOn = primaryWindow
    expect(!draft2.hasUnsavedEdits && primary.hasUnsavedEdits, "primary is dirty and secondary starts clean")
    expect(!primary.windowShouldClose(primaryWindow), "primary close waits for approval")
    awaitUI("primary leave sheet is attached") { pendingPrompt != nil && primaryWindow.attachedSheet != nil }
    expect(promptLog.count == 1 && promptLog[0].window === primaryWindow, "primary prompts first while secondary is clean")
    editText(draft2Field, to: "edited while the primary prompt is open")
    nextPromptAnswers = [""]
    answerHeldPrompt("discard")
    awaitUI("primary close settles after the late edit") { primary.coordinator?.isClosingAll == false }
    expect(promptLog.count == 2 && promptLog[1].window === draft2Window, "edits made during the primary prompt require a secondary leave decision")
    expect(!terminated && !primary.isClosingOrClosed && !draft2.isClosingOrClosed && draft2.hasUnsavedEdits && draft2Field.stringValue == "edited while the primary prompt is open",
           "Keep Editing preserves the late edit and both windows")
    editText(primaryField, to: "primary edit before revision check")
    promptLog.removeAll()
    nextPromptAnswers = ["keep", ""]
    holdPromptOn = primaryWindow
    expect(!primary.windowShouldClose(primaryWindow), "primary close waits after Keep Draft")
    awaitUI("primary prompt follows the secondary draft approval") { pendingPrompt != nil }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow, "secondary approved its original revision before the primary prompt")
    editText(draft2Field, to: "new edits after Keep Draft")
    answerHeldPrompt("discard")
    awaitUI("primary close settles after the revised draft prompt") { primary.coordinator?.isClosingAll == false }
    expect(promptLog.count == 3 && promptLog[2].window === draft2Window && !terminated && !draft2.isClosingOrClosed && draft2Field.stringValue == "new edits after Keep Draft",
           "the prior approval does not cover the newer draft revision")
    editText(primaryField, to: "primary edit before busy check")
    promptLog.removeAll()
    nextPromptAnswers = ["keep"]
    holdPromptOn = primaryWindow
    expect(!primary.windowShouldClose(primaryWindow), "primary close waits while windows can still start actions")
    awaitUI("primary prompt is pending before the secondary action") { pendingPrompt != nil }
    click("Slow Action", in: draft2Window)
    expect(slowActionEntered.wait(timeout: .now() + 5) == .success && draft2.isBusy, "secondary started an action while awaiting primary approval")
    answerHeldPrompt("discard")
    awaitUI("primary close settles while secondary is busy") { primary.coordinator?.isClosingAll == false }
    expect(!terminated && !primary.isClosingOrClosed && !draft2.isClosingOrClosed && draft2.isBusy, "a newly busy secondary cancels the close without interrupting its action")
    releaseSlowAction.signal()
    awaitUI("secondary action finishes after cancelled close") { !draft2.isBusy }
    editText(primaryField, to: "new primary edit")
    promptLog.removeAll()
    nextPromptAnswers = ["discard", ""]
    expect(!primary.windowShouldClose(primaryWindow), "primary prompts secondary then itself")
    awaitUI("secondary approved, primary cancelled") { primary.coordinator?.isClosingAll == false }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow, "prompts ran on secondary first, then primary")
    expect(!terminated && stops == 0 && primary.hasUnsavedEdits && !draft2.isClosingOrClosed, "primary Keep Editing keeps both windows open")
    lock.lock()
    expect(disconnects == disconnectsBeforeClose && activeConns.count == 2, "cancelled primary closes preserve both runtime connections")
    lock.unlock()
    promptLog.removeAll()
    nextPromptAnswers = ["discard", "discard"]
    expect(!primary.windowShouldClose(primaryWindow), "primary asks before discarding either editor")
    awaitUI("primary closes and terminates") { terminated }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow, "both editors are prompted again after cancellation")
    primary.stop()
    lock.lock()
    expect(activeConns.isEmpty, "all connections disconnected on shutdown")
    expect(starts == 1 && stops == 1, "app started once and stopped once")
    lock.unlock()
}
func checkSecondaryWindowsIndependentToolbars(in dir: URL) throws {
    let lock = NSLock()
    var nextConn = 0
    var nextInst = 0
    var connByRoute: [String: String] = [:]
    var actionsByRequest: [String: (action: String, connection: String)] = [:]
    var actionLog: [String] = []
    let rootScreen: [String: Any] = ["route": "/", "title": "Toolbar Hub", "text": "Hub",
        "actions": [["id": "open-alpha", "label": "Open Alpha", "primary": true, "windowRoute": "/alpha"], ["id": "open-beta", "label": "Open Beta", "icon": "info", "windowRoute": "/beta"], ], ]
    let alphaInitialScreen: [String: Any] = ["route": "/alpha", "title": "Alpha", "text": "Alpha initial",
        "appMenu": [["label": "Alpha", "entries": [["actionId": "alpha-refresh", "label": "Refresh Alpha"]]]], "actions": [
            ["id": "alpha-refresh", "label": "Refresh Alpha", "primary": true], ["id": "alpha-note", "label": "Alpha Note", "icon": "notes"], ], ]
    let alphaRefreshedScreen: [String: Any] = ["route": "/alpha", "title": "Alpha Refreshed", "text": "Alpha updated",
        "appMenu": [["label": "Alpha", "entries": [["actionId": "alpha-save", "label": "Alpha Save"]]]], "actions": [
            ["id": "alpha-save", "label": "Alpha Save", "primary": true], ["id": "alpha-sync", "label": "Alpha Sync", "icon": "refresh"], ], ]
    let betaScreen: [String: Any] = ["route": "/beta", "title": "Beta", "text": "Beta body", "appMenu": [["label": "Beta", "entries": [["actionId": "beta-run", "label": "Beta Run"]]]], "actions": [
            ["id": "beta-run", "label": "Beta Run", "primary": true], ["id": "beta-info", "label": "Beta Info", "icon": "info"], ], ]
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            let kind = input["kind"] as! String
            let conn = input["connection"] as? String ?? ""
            let req = input["requestId"] as? String ?? ""
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            switch kind {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                lock.lock()
                nextConn += 1
                let id = "tb-conn-\(nextConn)"
                lock.unlock()
                return try reply(["connection": id, "contract": ["version": 1, "renderer": "appkit", "capabilities": caps], "recoverableCloseDiscard": true, ])
            case "open":
                let route = input["route"] as! String
                let screen: [String: Any]
                switch route {
                case "/": screen = rootScreen
                case "/alpha": screen = alphaInitialScreen
                case "/beta": screen = betaScreen
                default:
                    return try reply(["error": ["code": "not_found", "message": "Unknown route " + route]])
                }
                lock.lock()
                nextInst += 1
                let instanceID = "tb-inst-\(nextInst)"
                connByRoute[route] = conn
                lock.unlock()
                return try reply(["instance": instanceID, "screen": screen])
            case "action":
                let action = input["action"] as! String
                lock.lock()
                actionLog.append(conn + ":" + action)
                actionsByRequest[req] = (action, conn)
                lock.unlock()
                return try reply(["response": ["version": 1]])
            case "complete":
                lock.lock()
                let pair = actionsByRequest[req]
                lock.unlock()
                if pair?.action == "alpha-refresh" { return try reply(["response": ["version": 1, "screen": alphaRefreshedScreen]]) }
                return try reply(["response": ["version": 1, "announcement": "ok"]])
            default:
                return try reply([:])
            }
        })
    var hooks = MacWindowHooks()
    hooks.terminate = {}
    let bar = NSMenu()
    let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: FakeStatusBarHost(), menuBar: bar, hooks: hooks)
    primary.start(directory: dir.path, title: "Toolbar Hub")
    awaitUI("toolbar fixture primary starts") { primary.isStarted }
    let primaryWindow = primary.hostWindow!
    defer {
        primaryWindow.orderOut(nil)
        primary.stop()
    }
    func itemIDs(in win: NSWindow) -> [String] { (win.toolbar?.items ?? []).map(\.itemIdentifier.rawValue) }
    func clickItem(_ id: String, in win: NSWindow) {
        let item = win.toolbar?.items.first { $0.itemIdentifier.rawValue == id }
        expect(item != nil, "toolbar item present: " + id)
        expect(NSApp.sendAction(item!.action!, to: item!.target, from: item!), "click toolbar item: " + id)
    }
    primary.openSecondaryWindow(route: "/alpha")
    primary.openSecondaryWindow(route: "/beta")
    awaitUI("two secondary windows open for toolbar isolation") { primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted) }
    let alpha = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Alpha" }!
    let beta = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Beta" }!
    let alphaWindow = alpha.hostWindow!
    let betaWindow = beta.hostWindow!
    alpha.windowDidBecomeMain(Notification(name: NSWindow.didBecomeMainNotification, object: alphaWindow))
    expect(bar.item(withTitle: "Alpha") != nil && bar.item(withTitle: "Beta") == nil, "Alpha owns the app menu")
    beta.windowDidBecomeMain(Notification(name: NSWindow.didBecomeMainNotification, object: betaWindow))
    expect(bar.item(withTitle: "Beta") != nil && bar.item(withTitle: "Alpha") == nil, "Beta replaces Alpha's menu")
    let alphaToolbarID = alphaWindow.toolbar?.identifier ?? ""
    let betaToolbarID = betaWindow.toolbar?.identifier ?? ""
    expect(alphaToolbarID.hasPrefix("GofastrSecondaryToolbar."), "alpha toolbar uses secondary prefix")
    expect(betaToolbarID.hasPrefix("GofastrSecondaryToolbar."), "beta toolbar uses secondary prefix")
    expect(alphaToolbarID != betaToolbarID, "each secondary window gets a unique NSToolbar identifier")
    let flex = NSToolbarItem.Identifier.flexibleSpace.rawValue
    expect(itemIDs(in: alphaWindow) == [flex, "gofastr.content.alpha-refresh", "gofastr.content.alpha-note"], "alpha toolbar initially matches alpha actions")
    expect(itemIDs(in: betaWindow) == [flex, "gofastr.content.beta-run", "gofastr.content.beta-info"], "beta toolbar initially matches beta actions")
    clickItem("gofastr.content.alpha-refresh", in: alphaWindow)
    awaitUI("alpha screen and toolbar refresh") { alphaWindow.title == "Alpha Refreshed" && !alpha.isBusy }
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    expect(itemIDs(in: alphaWindow) == [flex, "gofastr.content.alpha-save", "gofastr.content.alpha-sync"], "alpha toolbar updated to refreshed alpha actions")
    expect(itemIDs(in: betaWindow) == [flex, "gofastr.content.beta-run", "gofastr.content.beta-info"], "beta toolbar preserved its own identifiers after alpha refreshed")
    let betaLabels = (betaWindow.toolbar?.items ?? []).filter { $0.itemIdentifier != .flexibleSpace }.map(\.label)
    expect(betaLabels == ["Beta Run", "Beta Info"], "beta toolbar labels stayed intact after alpha refreshed")
    expect(bar.item(withTitle: "Beta") != nil && bar.item(withTitle: "Alpha") == nil, "background refresh preserves Beta's menu")
    clickItem("gofastr.content.alpha-sync", in: alphaWindow)
    awaitUI("alpha-sync dispatched") {
        lock.lock()
        defer { lock.unlock() }
        return !alpha.isBusy && actionLog.contains { $0.hasSuffix(":alpha-sync") }
    }
    clickItem("gofastr.content.beta-info", in: betaWindow)
    awaitUI("beta-info dispatched") {
        lock.lock()
        defer { lock.unlock() }
        return !beta.isBusy && actionLog.contains { $0.hasSuffix(":beta-info") }
    }
    lock.lock()
    let primaryConn = connByRoute["/"] ?? ""
    let alphaConn = connByRoute["/alpha"] ?? ""
    let betaConn = connByRoute["/beta"] ?? ""
    let seenActions = actionLog
    lock.unlock()
    expect(!alphaConn.isEmpty && !betaConn.isEmpty && alphaConn != betaConn && alphaConn != primaryConn && betaConn != primaryConn, "primary, alpha, and beta hold distinct connections")
    expect(seenActions.contains(alphaConn + ":alpha-sync"), "alpha toolbar button sent alpha-sync on alpha connection")
    expect(seenActions.contains(betaConn + ":beta-info"), "beta toolbar button sent beta-info on beta connection")
}
func checkSecondaryWindowsShouldTerminate(in dir: URL) throws {
    let lock = NSLock()
    var nextConn = 0
    var nextInst = 0
    var openedConns: [String] = []
    var activeConns: Set<String> = []
    var disconnects: [String] = []
    var connByRoute: [String: String] = [:]
    var leaveLog: [(connection: String, choice: String)] = []
    var stops = 0
    let secondarySlowEntered = DispatchSemaphore(value: 0)
    let releaseSecondarySlow = DispatchSemaphore(value: 0)
    let primarySlowEntered = DispatchSemaphore(value: 0)
    let releasePrimarySlow = DispatchSemaphore(value: 0)
    let rootScreen: [String: Any] = ["route": "/", "title": "Quit Hub", "text": "Hub", "actions": [["id": "open-draft", "label": "Open Draft", "primary": true, "windowRoute": "/draft"],
            ["id": "open-clean", "label": "Open Clean", "icon": "info", "windowRoute": "/clean"], ["id": "slow-primary", "label": "Slow Primary", "icon": "refresh"], ], ]
    let draftScreen: [String: Any] = ["route": "/draft", "title": "Quit Draft", "actions": [
            ["id": "slow-secondary", "label": "Slow Secondary", "icon": "refresh"], ], "form": ["fields": [["key": "draft-text", "label": "Draft", "kind": "text", "value": ""]],
            "draft": ["key": "quit-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"], ], ]
    let cleanScreen: [String: Any] = ["route": "/clean", "title": "Clean Window", "text": "Clean body", ]
    let backend = GofastrMacBackend(start: { _ in }, stop: { lock.lock(); stops += 1; lock.unlock() }, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            let kind = input["kind"] as! String
            let conn = input["connection"] as? String ?? ""
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            func editorJSON(values: [String: String], dirty: Bool, canLeave: Bool) -> [String: Any] {
                ["baseline": [:], "values": values, "dirty": dirty, "pending": false, "unknown": false, "restored": false, "draftStored": dirty, "canLeave": canLeave, ]
            }
            switch kind {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                lock.lock()
                nextConn += 1
                let id = "quit-conn-\(nextConn)"
                openedConns.append(id)
                activeConns.insert(id)
                lock.unlock()
                return try reply(["connection": id, "contract": ["version": 1, "renderer": "appkit", "capabilities": caps], "recoverableCloseDiscard": true, ])
            case "open":
                let route = input["route"] as! String
                let screen: [String: Any]
                switch route {
                case "/": screen = rootScreen
                case "/draft": screen = draftScreen
                case "/clean": screen = cleanScreen
                default:
                    return try reply(["error": ["code": "not_found", "message": "Unknown route " + route]])
                }
                lock.lock()
                nextInst += 1
                let instanceID = "quit-inst-\(nextInst)"
                connByRoute[route] = conn
                lock.unlock()
                return try reply(["instance": instanceID, "screen": screen])
            case "checkpoint":
                let values = input["values"] as? [String: String] ?? [:]
                let dirty = values.values.contains { !$0.isEmpty }
                return try reply(["revision": input["revision"] ?? 0, "editor": editorJSON(values: values, dirty: dirty, canLeave: !dirty)])
            case "leave":
                let values = input["values"] as? [String: String] ?? [:]
                let choice = input["choice"] as? String ?? ""
                let dirty = values.values.contains { !$0.isEmpty }
                if !choice.isEmpty {
                    lock.lock()
                    leaveLog.append((conn, choice))
                    lock.unlock()
                    return try reply(["editor": editorJSON(values: values, dirty: choice == "keep", canLeave: true)])
                }
                return try reply(["editor": editorJSON(values: values, dirty: dirty, canLeave: !dirty)])
            case "action":
                let action = input["action"] as! String
                if action == "slow-secondary" {
                    secondarySlowEntered.signal()
                    expect(releaseSecondarySlow.wait(timeout: .now() + 5) == .success, "secondary slow action released")
                } else if action == "slow-primary" {
                    primarySlowEntered.signal()
                    expect(releasePrimarySlow.wait(timeout: .now() + 5) == .success, "primary slow action released")
                }
                return try reply(["response": ["version": 1]])
            case "complete":
                return try reply(["response": ["version": 1]])
            case "disconnect":
                lock.lock()
                activeConns.remove(conn)
                disconnects.append(conn)
                lock.unlock()
                return try reply([:])
            default:
                return try reply([:])
            }
        })
    var promptLog: [(window: NSWindow, hasDraft: Bool)] = []
    var nextPromptAnswers: [String] = []
    var terminateReplies: [Bool] = []
    var hooks = MacWindowHooks()
    hooks.askLeave = { owner, _, hasDraft, done in
        promptLog.append((owner, hasDraft))
        let answer = nextPromptAnswers.isEmpty ? "" : nextPromptAnswers.removeFirst()
        done(answer)
    }
    hooks.replyTerminate = { allow in terminateReplies.append(allow) }
    hooks.terminate = {}
    let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
    primary.start(directory: dir.path, title: "Quit Hub")
    awaitUI("quit fixture primary starts") { primary.isStarted }
    let primaryWindow = primary.hostWindow!
    defer {
        primaryWindow.orderOut(nil)
        primary.stop()
    }
    func click(_ title: String, in win: NSWindow) {
        let item = win.toolbar?.items.first { $0.label == title }
        expect(item != nil, "quit fixture toolbar item: " + title)
        expect(NSApp.sendAction(item!.action!, to: item!.target, from: item!), "click " + title)
    }
    primary.openSecondaryWindow(route: "/draft")
    primary.openSecondaryWindow(route: "/clean")
    awaitUI("quit fixture opens draft and clean secondary windows") { primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted) }
    let draft = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Quit Draft" }!
    let clean = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Clean Window" }!
    let draftWindow = draft.hostWindow!
    let cleanWindow = clean.hostWindow!
    let childSheet = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 220, height: 120), styleMask: [.titled], backing: .buffered, defer: false)
    draftWindow.beginSheet(childSheet, completionHandler: nil)
    awaitUI("child sheet attaches to secondary") { draftWindow.attachedSheet === childSheet }
    expect(draft.ownsWindow(childSheet), "secondary owns an attached child sheet via sheetParent")
    expect(primary.coordinator?.activeRenderer(for: childSheet) === draft, "activeRenderer resolves an attached sheet on a secondary window to that secondary")
    draftWindow.endSheet(childSheet)
    awaitUI("child sheet ends on secondary") { draftWindow.attachedSheet == nil }
    let draftField = mediaViews(NSTextField.self, in: draftWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }!
    draftField.stringValue = "unsaved secondary text"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: draftField)
    expect(draft.hasUnsavedEdits && !clean.hasUnsavedEdits && !primary.hasUnsavedEdits, "only the draft secondary window is dirty")
    click("Slow Secondary", in: draftWindow)
    expect(secondarySlowEntered.wait(timeout: .now() + 5) == .success, "secondary entered slow action")
    expect(draft.isBusy && !primary.isBusy, "secondary is busy while primary is idle")
    expect(primary.shouldTerminate() == .terminateCancel, "busy secondary cancels termination")
    expect(promptLog.isEmpty && terminateReplies.isEmpty, "busy secondary sends no prompt or replyTerminate")
    releaseSecondarySlow.signal()
    awaitUI("secondary slow action completes") { !draft.isBusy }
    click("Slow Primary", in: primaryWindow)
    expect(primarySlowEntered.wait(timeout: .now() + 5) == .success, "primary entered slow action")
    expect(primary.isBusy && primary.shouldTerminate() == .terminateCancel, "busy primary cancels termination")
    releasePrimarySlow.signal()
    awaitUI("primary slow action completes") { !primary.isBusy }
    promptLog.removeAll()
    terminateReplies.removeAll()
    nextPromptAnswers = [""]
    expect(primary.shouldTerminate() == .terminateLater, "dirty secondary returns .terminateLater")
    awaitUI("Keep Editing invokes replyTerminate(false)") { terminateReplies.count == 1 && !draft.isBusy }
    expect(terminateReplies == [false], "Keep Editing invokes replyTerminate(false)")
    expect(promptLog.count == 1 && promptLog[0].window === draftWindow && promptLog[0].hasDraft, "Keep Editing prompted on dirty secondary window")
    expect(primary.secondaryWindowRenderers.count == 2 && !primary.isClosingOrClosed && !draft.isClosingOrClosed && !clean.isClosingOrClosed &&
           draftWindow.isVisible && cleanWindow.isVisible && draftField.stringValue == "unsaved secondary text", "Keep Editing keeps primary, dirty secondary, and clean secondary windows open")
    lock.lock()
    expect(disconnects.isEmpty && activeConns.count == 3, "Keep Editing disconnects no connection")
    lock.unlock()
    promptLog.removeAll()
    terminateReplies.removeAll()
    nextPromptAnswers = ["discard"]
    expect(primary.shouldTerminate() == .terminateLater, "dirty secondary Discard returns .terminateLater")
    awaitUI("Discard invokes replyTerminate(true)") { terminateReplies.count == 1 }
    expect(terminateReplies == [true], "Discard invokes replyTerminate(true)")
    expect(promptLog.count == 1 && promptLog[0].window === draftWindow, "Discard prompted on dirty secondary window")
    expect(primary.secondaryWindowRenderers.isEmpty, "Discard closed every secondary window")
    primary.stop()
    lock.lock()
    let draftConn = connByRoute["/draft"] ?? ""
    let allOpened = Set(openedConns)
    let allDisconnected = Set(disconnects)
    let disconnectedCount = disconnects.count
    let remainingActive = activeConns
    let leaves = leaveLog
    let stopCount = stops
    lock.unlock()
    expect(leaves.count == 1 && leaves[0].connection == draftConn && leaves[0].choice == "discard-on-close", "Quit sends a recoverable discard on the dirty secondary connection")
    expect(allOpened.count == 3 && allDisconnected == allOpened && disconnectedCount == 3 && remainingActive.isEmpty, "Discard quit sent disconnect for every secondary and primary connection")
    expect(stopCount == 1, "backend stopped once on termination")
}
`

const realRuntimeBridgeProgram = `
import AppKit
import Foundation
func expect(_ condition: Bool, _ message: String) {
    if !condition {
        fputs("FAIL: " + message + "\n", stderr)
        exit(1)
    }
}
func awaitUI(_ message: String, timeout: TimeInterval = 10, _ ready: () -> Bool) {
    let deadline = Date().addingTimeInterval(timeout)
    while !ready() {
        expect(Date() < deadline, message)
        RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
    }
}
func findViews<T: NSView>(_ kind: T.Type, in root: NSView) -> [T] {
    var result: [T] = []
    if let match = root as? T { result.append(match) }
    for child in root.subviews { result += findViews(kind, in: child) }
    return result
}
final class PipeBridge {
    private let lock = NSLock()
    private let out = FileHandle.standardOutput
    private var buffer = Data()
    func call(_ payload: [String: Any]) throws -> [String: Any] {
        lock.lock()
        defer { lock.unlock() }
        var line = try JSONSerialization.data(withJSONObject: payload)
        line.append(0x0A)
        try out.write(contentsOf: line)
        while true {
            if let nl = buffer.firstIndex(of: 0x0A) {
                let frame = buffer.prefix(upTo: nl)
                buffer.removeSubrange(...nl)
                return try JSONSerialization.jsonObject(with: Data(frame)) as! [String: Any]
            }
            let chunk = FileHandle.standardInput.availableData
            if chunk.isEmpty { throw MacFailure(message: "EOF from Go runtime bridge") }
            buffer.append(chunk)
        }
    }
}
let bridge = PipeBridge()
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)
let backend = GofastrMacBackend(start: { dir in
        let resp = try bridge.call(["op": "start", "dir": dir])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
    }, stop: {
        let resp = try bridge.call(["op": "stop"])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
    }, root: {
        let resp = (try? bridge.call(["op": "root"])) ?? [:]
        return resp["root"] as? String ?? "/"
    }, command: { wire in
        let resp = try bridge.call(["op": "command", "payload": wire])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
        return resp["reply"] as! String
    })
func inspect() -> (connections: Int, sessions: Int) {
    let resp = (try? bridge.call(["op": "inspect"])) ?? [:]
    return (resp["connections"] as? Int ?? -1, resp["sessions"] as? Int ?? -1)
}
func inspectDraft(_ key: String = "gallery-draft") throws -> (dirty: Bool, text: String?) {
    let resp = try bridge.call(["op": "inspect-draft", "key": key])
    if let err = resp["error"] as? String { throw MacFailure(message: err) }
    return (resp["dirty"] as? Bool ?? false, resp["text"] as? String)
}
var promptLog: [(window: NSWindow, hasDraft: Bool)] = []
var promptAnswers: [String] = []
var terminated = false
var terminateReplies: [Bool] = []
var hooks = MacWindowHooks()
hooks.askLeave = { owner, _, hasDraft, done in
    promptLog.append((owner, hasDraft))
    let choice = promptAnswers.isEmpty ? "" : promptAnswers.removeFirst()
    done(choice)
}
hooks.presentError = { _, _ in }
hooks.terminate = { terminated = true }
hooks.replyTerminate = { terminateReplies.append($0) }
let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
primary.start(directory: CommandLine.arguments[1], title: "Gallery")
awaitUI("primary opens gallery root") { primary.isStarted }
let primaryWindow = primary.hostWindow!
expect(inspect().connections == 1, "primary opened one runtime connection")
let openBtn = primaryWindow.toolbar?.items.first { $0.label == "Open draft in new window" }
expect(openBtn != nil, "Gallery exposes Open draft in new window toolbar item")
expect(NSApp.sendAction(openBtn!.action!, to: openBtn!.target, from: openBtn!), "click Open draft in new window")
awaitUI("secondary draft window opens from real runtime") { primary.secondaryWindowRenderers.first?.isStarted == true }
let secondary = primary.secondaryWindowRenderers[0]
let secondaryWindow = secondary.hostWindow!
expect(secondaryWindow.title == "Drafts", "secondary window shows Gallery Drafts title")
expect(inspect().connections == 2, "secondary opened a second runtime connection")
var missingFailed = false
var missingSettled = false
primary.openSecondaryWindow(route: "/missing") { result in
    if case .failure = result { missingFailed = true }
    missingSettled = true
}
awaitUI("missing route settles") { missingSettled }
expect(missingFailed && primary.secondaryWindowRenderers.count == 1 && inspect().connections == 2, "failed /missing open releases its connection")
let draftField = findViews(MacTextView.self, in: secondaryWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }
expect(draftField != nil, "secondary mounted draft-text multiline editor")
expect(secondaryWindow.initialFirstResponder === draftField, "secondary initialFirstResponder targets draft-text")
draftField!.string = "a draft in the second window"
draftField!.didChangeText()
promptAnswers = [""]
expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary prompts on close")
awaitUI("secondary cancel settles") { promptLog.count == 1 && !secondary.isBusy }
expect(promptLog[0].window === secondaryWindow && promptLog[0].hasDraft, "leave prompt owned by secondary with draft option")
expect(primary.secondaryWindowRenderers.count == 1 && inspect().connections == 2, "Keep Editing keeps secondary open")
promptAnswers = ["keep"]
expect(!secondary.windowShouldClose(secondaryWindow), "secondary asks again")
awaitUI("secondary closes and disconnects") { primary.secondaryWindowRenderers.isEmpty && inspect().connections == 1 }
primary.openSecondaryWindow(route: "/gallery/table/boxes")
awaitUI("stock note window opens") { primary.secondaryWindowRenderers.count == 1 && primary.secondaryWindowRenderers[0].isStarted }
let stockNote = primary.secondaryWindowRenderers[0]
let stockNoteWindow = stockNote.hostWindow!
let stockNoteField = findViews(MacTextView.self, in: stockNoteWindow.contentView!).first { $0.identifier?.rawValue == "note" }!
expect(NSApp.sendAction(openBtn!.action!, to: openBtn!.target, from: openBtn!), "reopen draft window")
awaitUI("secondary reopens") { primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers[1].isStarted }
let reopened = primary.secondaryWindowRenderers[1]
let reopenedWindow = reopened.hostWindow!
let reopenedField = findViews(MacTextView.self, in: reopenedWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }!
expect(reopenedField.string == "a draft in the second window", "saved draft restored in reopened secondary window")
expect(inspect().connections == 3, "reopened secondary has its own connection")
promptLog.removeAll()
promptAnswers = [""]
expect(!primary.windowShouldClose(primaryWindow), "primary prompts dirty secondary first")
awaitUI("secondary cancelled primary close") { promptLog.count == 1 && !reopened.isBusy }
expect(promptLog[0].window === reopenedWindow && !terminated && primary.secondaryWindowRenderers.count == 2, "secondary Keep Editing keeps every window open")
stockNoteField.string = "order more boxes"
stockNoteField.didChangeText()
expect(reopened.hasUnsavedEdits && stockNote.hasUnsavedEdits, "both secondary windows are dirty")
let beforeQuitDraft = try inspectDraft()
expect(beforeQuitDraft.dirty && beforeQuitDraft.text == reopenedField.string, "the first window has a dirty runtime editor and a recoverable draft before quit")
promptLog.removeAll()
promptAnswers = ["discard", ""]
let beforeCancelledQuit = inspect()
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both secondary leave decisions")
awaitUI("quit cancellation reply arrives") { terminateReplies.count == 1 }
expect(terminateReplies == [false] && promptLog.count == 2 && promptLog[0].window === reopenedWindow && promptLog[0].hasDraft && promptLog[1].window === stockNoteWindow && promptLog[1].hasDraft,
       "the second secondary cancels after Discard on the draft-backed form")
expect(!primary.isClosingOrClosed && !stockNote.isClosingOrClosed && !reopened.isClosingOrClosed && primary.secondaryWindowRenderers.count == 2 &&
       stockNoteField.string == "order more boxes" && reopenedField.string == "a draft in the second window", "a later quit cancellation keeps every window and its live text open")
let afterCancelledQuit = inspect()
expect(beforeCancelledQuit.connections == 3 && afterCancelledQuit == beforeCancelledQuit, "a later quit cancellation keeps every runtime connection and session open")
let afterCancelledQuitDraft = try inspectDraft()
expect(reopened.hasUnsavedEdits && stockNote.hasUnsavedEdits && afterCancelledQuitDraft.dirty && afterCancelledQuitDraft.text == beforeQuitDraft.text,
       "a later quit cancellation keeps both editors dirty and preserves the recoverable draft")
let beforeFailedClear = try inspectDraft("stock-note-boxes")
expect(beforeFailedClear.dirty && beforeFailedClear.text == stockNoteField.string, "the second window has a distinct recoverable draft before the clear failure")
_ = try bridge.call(["op": "fail-clear", "key": "stock-note-boxes"])
promptLog.removeAll()
terminateReplies.removeAll()
promptAnswers = ["discard", "discard"]
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both draft discard decisions")
awaitUI("failed draft clear cancels quit") { terminateReplies.count == 1 }
let clearLog = try bridge.call(["op": "clear-log"])
expect(clearLog["keys"] as? [String] == ["gallery-draft", "stock-note-boxes"] && clearLog["failed"] as? Bool == true, "the second clear failed after the first clear succeeded")
expect(terminateReplies == [false] && promptLog.count == 2 && promptLog[0].window === reopenedWindow && promptLog[1].window === stockNoteWindow, "the clear error cancels the approved quit after both prompts")
expect(!primary.isClosingOrClosed && !reopened.isClosingOrClosed && !stockNote.isClosingOrClosed && primary.secondaryWindowRenderers.count == 2 && inspect() == beforeCancelledQuit,
       "failed clear keeps all windows, connections and sessions open")
let recoveredDraft = try inspectDraft()
let recoveredNote = try inspectDraft("stock-note-boxes")
expect(reopened.hasUnsavedEdits && recoveredDraft.dirty && recoveredDraft.text == beforeQuitDraft.text && reopenedField.string == recoveredDraft.text,
       "failed second clear restores the first dirty editor and its stored draft")
expect(stockNote.hasUnsavedEdits && recoveredNote.dirty && recoveredNote.text == beforeFailedClear.text && stockNoteField.string == recoveredNote.text,
       "failed clear preserves the second dirty editor and its stored draft")
promptLog.removeAll()
terminateReplies.removeAll()
promptAnswers = ["discard", "discard"]
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both discard decisions")
awaitUI("approved quit reply arrives") { terminateReplies.count == 1 }
expect(terminateReplies == [true], "quit proceeds after both discard decisions")
expect(promptLog.count == 2 && promptLog[0].window === reopenedWindow && promptLog[1].window === stockNoteWindow, "the next close asks both dirty editors again")
let discardedDraft = try inspectDraft()
let discardedNote = try inspectDraft("stock-note-boxes")
expect(discardedDraft.text == nil && discardedNote.text == nil, "approved close removes both stored drafts")
primary.stop()
let finalSnap = inspect()
expect(finalSnap.connections == 0 && finalSnap.sessions == 0, "all connections and sessions cleaned up on shutdown")
_ = try bridge.call(["op": "done"])
`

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
    func activateApp() { activateCount += 1 }
}
func statusMenuTitles(_ menu: NSMenu) -> [String] {
    menu.items.map { $0.isSeparatorItem ? "---" : $0.title }
}
func statusMenuItem(_ menu: NSMenu, title: String) -> NSMenuItem? {
    menu.items.first { !$0.isSeparatorItem && $0.title == title }
}
func invokeStatusMenuItem(_ item: NSMenuItem) {
    if let action = item.action { _ = NSApp.sendAction(action, to: item.target, from: item) }
}
func clickAlertButton(_ title: String, in sheet: NSWindow) {
    guard let root = sheet.contentView, let button = mediaViews(NSButton.self, in: root).first(where: { $0.title == title }) else {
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
    expect(projected == [MacStatusItemAction(id: "save", label: "Save", primary: true, disabled: false),
        MacStatusItemAction(id: "archive", label: "Archive", primary: false, disabled: false), MacStatusItemAction(id: "off", label: "Disabled Action", primary: false, disabled: true),
    ], "primary comes first, order is preserved, invalid/duplicate entries are skipped, disabled is preserved")
    var manyActions: [[String: Any]] = (1...38).map { ["id": "a\($0)", "label": "Action \($0)"] }
    manyActions.append(["id": "primary-late", "label": "Primary Action", "primary": true])
    let cappedData = try JSONSerialization.data(withJSONObject: ["version": 1, "screen": ["route": "/many", "title": "Many", "actions": manyActions], ])
    let cappedScreen = try decodeReply(String(decoding: cappedData, as: UTF8.self)).screen!
    let capped = macStatusItemActions(for: cappedScreen)
    expect(capped.count == macStatusItemMaxActions, "screen actions are capped cleanly at \(macStatusItemMaxActions)")
    expect(capped.first?.id == "primary-late" && capped.last?.id == "a31", "primary action survives capping and order is preserved")
    let customScreen = try decodeReply(#"{"version":1,"screen":{"route":"/note","title":"Note","actions":[{"id":"save","label":"Done","primary":true},{"id":"off","label":"Disabled","disabled":true}],"notificationAreaMenu":[{"actionId":"save","label":"Save note"},{"actionId":"undeclared","label":"Ghost"},{"actionId":"save","label":"Duplicate Save"},{"actionId":"off","label":"Disabled entry"}]}}"#).screen!
    let custom = macStatusItemActions(for: customScreen)
    expect(custom == [MacStatusItemAction(id: "save", label: "Save note", primary: true, disabled: false),
        MacStatusItemAction(id: "off", label: "Disabled entry", primary: false, disabled: true), ], "notificationAreaMenu validates against declared actions and preserves disabled")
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
        override func orderFront(_ sender: Any?) { orderFrontCalls += 1 }
        override func makeKeyAndOrderFront(_ sender: Any?) { makeKeyCalls += 1 }
    }
    let activateHost = FakeStatusBarHost()
    let mainWin = TrackedWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 150), styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
    let sheetWin = TrackedWindow(contentRect: NSRect(x: 0, y: 0, width: 160, height: 120), styleMask: [.titled], backing: .buffered, defer: false)
    mainWin.miniaturizedState = true
    macActivateStatusWindow(main: mainWin, front: mainWin, host: activateHost)
    expect(mainWin.deminiaturizeCalls == 1 && !mainWin.isMiniaturized && mainWin.makeKeyCalls == 1 && mainWin.orderFrontCalls == 0 && activateHost.activateCount == 1,
           "Show deminiaturizes a miniaturized window, activates the app, and makes it key")
    mainWin.miniaturizedState = true
    macActivateStatusWindow(main: mainWin, front: sheetWin, host: activateHost)
    expect(mainWin.deminiaturizeCalls == 2 && mainWin.orderFrontCalls == 1 && mainWin.makeKeyCalls == 1 && sheetWin.makeKeyCalls == 1 && activateHost.activateCount == 2,
           "Show restores main window and focuses the active sheet when a sheet is open")
}
func checkStatusItemLifecycle(in dir: URL) throws {
    let invalidHost = FakeStatusBarHost()
    let blankController = MacStatusItemController(host: invalidHost)
    blankController.install(appName: "   ")
    blankController.install(appName: "Bad\u{0}Title")
    expect(invalidHost.created.isEmpty, "blank or control-character app names do not install a status item")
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
            return try reply(["instance": "i1", "screen": ["route": "/", "title": "Home", "actions": [["id": "run", "label": "Run"]],
                "form": ["fields": [["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle"], ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "disabled": true], ]], ]])
        default: return try reply([:])
        }
    })
    let publicInitRenderer = GofastrMacRenderer(backend: simpleBackend)
    _ = publicInitRenderer
    let stopRenderer = GofastrMacRenderer(backend: simpleBackend, filePanel: MacFilePanel(), statusBarHost: stopHost, terminateApp: {})
    stopRenderer.start(directory: dir.path, title: "  GoFastr Notes  ")
    let stopWindow = NSApp.windows.first { $0.delegate === stopRenderer }!
    awaitUI("status item created and initial screen opened") { stopHost.activeItem != nil && stopWindow.title == "Home" }
    let handle = stopHost.activeItem!
    expect(handle.title == "GoFastr Notes" && handle.toolTip == "GoFastr Notes" && handle.accessibilityLabel == "GoFastr Notes", "status item sets plain title, tooltip and accessibility label")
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
    expect(stopHost.activateCount == activatesBefore && stopWindow.isVisible, "held Show, screen action and Close are refused before queued cleanup")
    awaitUI("worker stop removes the status item on the main thread") { handle.removed && handle.menu == nil }
    expect(log.matching("action").isEmpty, "held action does not reach the backend after stop")
    stopRenderer.stop()
    expect(stopHost.removed.count == 1, "repeated stop removes the status item only once")
    stopWindow.orderOut(nil)
    let deinitHost = FakeStatusBarHost()
    do {
        var controller: MacStatusItemController? = MacStatusItemController(host: deinitHost)
        controller?.install(appName: "Ephemeral")
        expect(deinitHost.created.count == 1 && deinitHost.removed.isEmpty, "controller installed item")
        controller = nil
    }
    expect(deinitHost.removed.count == 1 && deinitHost.created[0].removed, "deinit removes status item cleanly")
    let closeHost = FakeStatusBarHost()
    var terminated = 0
    let closeRenderer = GofastrMacRenderer(backend: simpleBackend, filePanel: MacFilePanel(), statusBarHost: closeHost, terminateApp: { terminated += 1 })
    closeRenderer.start(directory: dir.path, title: "Clean App")
    let closeWindow = NSApp.windows.first { $0.delegate === closeRenderer }!
    awaitUI("clean app ready") { closeHost.activeItem != nil && closeWindow.title == "Home" }
    let closeMenu = closeHost.activeItem!.menu!
    let closeItem = statusMenuItem(closeMenu, title: "Close Clean App")!
    expect(closeItem.isEnabled, "close item is enabled on clean screen")
    invokeStatusMenuItem(closeItem)
    awaitUI("clean close removes status item and terminates") { closeHost.removed.count == 1 && terminated == 1 && !closeWindow.isVisible }
    expect(log.matching("leave").isEmpty, "untouched empty toggles do not make Close check for a draft")
    closeRenderer.stop()
}
func checkStatusItemMenuSyncAndGating(in dir: URL) throws {
    let log = FileWireLog()
    let releaseSlow = DispatchSemaphore(value: 0)
    let host = FakeStatusBarHost()
    var actionsByRequest: [String: String] = [:]
    var slowReleased = false
    let rootScreen: [String: Any] = ["route": "/notes", "title": "Notes", "tabs": [
            ["id": "notes", "label": "Notes", "route": "/notes", "icon": "notes"], ["id": "settings", "label": "Settings", "route": "/settings", "icon": "settings"], ], "activeTab": "notes",
        "actions": [["id": "archive", "label": "Archive"], ["id": "new", "label": "New Note", "primary": true], ["id": "off", "label": "Disabled Action", "disabled": true],
            ["id": "blank", "label": "   "], ["id": "ctrl", "label": "Bad\nTitle"], ], "list": [
            "rows": [["id": "1", "title": "First Note", "destination": "/notes/1"], ["id": "2", "title": "Second Note", "destination": "/notes/2"], ], ], ]
    let note1Screen: [String: Any] = ["route": "/notes/1", "title": "First Note", "actions": [
            ["id": "export", "label": "Export"], ["id": "save", "label": "Save Note", "primary": true], ["id": "sheet", "label": "Open Sheet"], ["id": "confirm", "label": "Ask Confirm"],
            ["id": "slow", "label": "Slow Action"], ], "form": ["style": "document", "fields": [["key": "title", "label": "Title", "value": "Initial Title", "kind": "text", "style": "title"],
                ["key": "body", "label": "Body", "value": "Initial Body", "kind": "multiline"], ["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle", "style": "detail"],
                ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "style": "detail", "disabled": true], ], ], ]
    let note2Screen: [String: Any] = ["route": "/notes/2", "title": "Second Note", "actions": [
            ["id": "other", "label": "Other Action", "primary": true], ["id": "slow", "label": "Slow Action"], ], "text": "Second note text", ]
    let sheetScreen: [String: Any] = ["route": "/sheet", "title": "Sheet Screen", "actions": [["id": "done", "label": "Done", "primary": true]], "text": "Sheet content", ]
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
            guard let action = actionsByRequest[request] else { return try reply(["response": ["version": 1, "announcement": "Answered"]]) }
            switch action {
            case "save":
                return try reply(["response": ["version": 1, "announcement": "Saved"]])
            case "sheet":
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            case "confirm":
                return try reply(["presentationId": "p-confirm", "response": ["version": 1, "presentation": ["id": "confirm", "kind": "confirmation", "title": "Confirm Action?",
                            "choices": [["id": "ok", "label": "Proceed"], ["id": "cancel", "label": "Cancel", "role": "cancel"], ], "dismissible": true, ], ], ])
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
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: host, terminateApp: {})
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
    awaitUI("root menu synced") { statusMenuTitles(menu) == ["Show Notes", "---", "New Note", "Archive", "Disabled Action", "---", "Close Notes"] }
    expect(statusMenuItem(menu, title: "New Note")!.isEnabled, "primary action is enabled")
    expect(statusMenuItem(menu, title: "Archive")!.isEnabled, "secondary action is enabled")
    expect(statusMenuItem(menu, title: "Disabled Action")!.isEnabled == false, "disabled action is disabled")
    let disabledItem = statusMenuItem(menu, title: "Disabled Action")!
    let activates0 = host.activateCount
    invokeStatusMenuItem(disabledItem)
    expect(host.activateCount == activates0 && log.matching("action").isEmpty, "disabled action is refused cleanly")
    let table = mediaViews(MacTableView.self, in: contentPane.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail menu synced") { statusMenuTitles(menu) == ["Show Notes", "---", "Save Note", "Export", "Open Sheet", "Ask Confirm", "Slow Action", "---", "Close Notes", ] }
    let titleField = mediaViews(NSTextField.self, in: detailPane.view).first { $0.identifier?.rawValue == "title" }!
    let bodyView = mediaViews(MacTextView.self, in: detailPane.view).first!
    let toggles = mediaViews(NSSwitch.self, in: detailPane.view)
    let pinned = toggles.first { $0.identifier?.rawValue == "pinned" }!
    let locked = toggles.first { $0.identifier?.rawValue == "locked" }!
    expect(pinned.state == .off && pinned.isEnabled && locked.state == .off && !locked.isEnabled, "empty toggles display off")
    titleField.stringValue = "Edited Title Before Save"
    bodyView.string = "Edited Body Line 1\nLine 2"
    window.orderOut(nil)
    expect(!window.isVisible, "window is hidden before Show/action")
    let activatesBeforeShow = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
    expect(host.activateCount == activatesBeforeShow + 1 && window.isVisible, "Show activates app and restores hidden window")
    expect(titleField.stringValue == "Edited Title Before Save" && bodyView.string == "Edited Body Line 1\nLine 2", "Show preserves live unsaved edits")
    window.miniaturize(nil)
    if window.isMiniaturized {
        invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
        expect(!window.isMiniaturized && window.isVisible, "Show deminiaturizes miniaturized window")
    }
    window.orderOut(nil)
    let activatesBeforeSave = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    awaitUI("status-item Save Note dispatches with live form values and settles") { log.matching("action").count == 1 && statusMenuItem(menu, title: "Slow Action")?.isEnabled == true }
    expect(host.activateCount == activatesBeforeSave + 1 && window.isVisible, "eligible screen action restores and activates the window")
    let savedValues = log.matching("action").first?["values"] as? [String: String]
    expect(savedValues?["title"] == "Edited Title Before Save" && savedValues?["body"] == "Edited Body Line 1\nLine 2", "status-item action reads current form control values before dispatch")
    expect(savedValues?["pinned"] == "" && savedValues?["locked"] == "", "status-item action preserves the wire values of untouched enabled and disabled toggles")
    pinned.state = .on
    expect(NSApp.sendAction(pinned.action!, to: pinned.target, from: pinned), "toggle reports an actual edit")
    let saveItemBeforeBusy = statusMenuItem(menu, title: "Save Note")!
    let actionsBeforeSlow = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Slow Action")!)
    awaitUI("menu disables screen actions and Close while busy") {
        log.matching("action").count == actionsBeforeSlow + 1 && statusMenuItem(menu, title: "Save Note")?.isEnabled == false &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == false && statusMenuItem(menu, title: "Show Notes")?.isEnabled == true
    }
    let slowValues = log.matching("action").last?["values"] as? [String: String]
    expect(slowValues?["pinned"] == "true" && slowValues?["locked"] == "", "status-item action sends an edited toggle and preserves the disabled toggle")
    let actionsBeforeBusyClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    invokeStatusMenuItem(saveItemBeforeBusy)
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Notes")!)
    expect(log.matching("action").count == actionsBeforeBusyClick, "screen actions and Close are refused while busy")
    releaseSlow.signal()
    awaitUI("menu re-enables after busy clears") { statusMenuItem(menu, title: "Save Note")?.isEnabled == true && statusMenuItem(menu, title: "Close Notes")?.isEnabled == true }
    invokeStatusMenuItem(statusMenuItem(menu, title: "Open Sheet")!)
    awaitUI("sheet opens and disables screen actions") { window.attachedSheet != nil && statusMenuItem(menu, title: "Save Note")?.isEnabled == false && statusMenuItem(menu, title: "Show Notes")?.isEnabled == true }
    let activeSheet = window.attachedSheet!
    let actionsBeforeSheetClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    expect(log.matching("action").count == actionsBeforeSheetClick, "screen actions are refused while a sheet is open")
    let activatesBeforeSheetShow = host.activateCount
    invokeStatusMenuItem(statusMenuItem(menu, title: "Show Notes")!)
    expect(host.activateCount == activatesBeforeSheetShow + 1 && activeSheet.isVisible && window.attachedSheet === activeSheet, "Show activates the app and keeps the active sheet frontmost")
    let sheetController = activeSheet.contentViewController as! MacSheetController
    sheetController.onCancel?()
    awaitUI("sheet closes and re-enables screen actions") { window.attachedSheet == nil && statusMenuItem(menu, title: "Save Note")?.isEnabled == true }
    invokeStatusMenuItem(statusMenuItem(menu, title: "Ask Confirm")!)
    awaitUI("modal alert opens and disables screen actions and Close") {
        window.attachedSheet != nil && statusMenuItem(menu, title: "Save Note")?.isEnabled == false &&
            statusMenuItem(menu, title: "Close Notes")?.isEnabled == false && statusMenuItem(menu, title: "Show Notes")?.isEnabled == true
    }
    let actionsBeforeAlertClick = log.matching("action").count
    invokeStatusMenuItem(statusMenuItem(menu, title: "Save Note")!)
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Notes")!)
    expect(log.matching("action").count == actionsBeforeAlertClick, "screen actions and Close are refused while modal alert is open")
    clickAlertButton("Cancel", in: window.attachedSheet!)
    awaitUI("modal alert dismisses and re-enables menu") { window.attachedSheet == nil && statusMenuItem(menu, title: "Save Note")?.isEnabled == true && statusMenuItem(menu, title: "Close Notes")?.isEnabled == true }
}
func checkStatusItemDynamicReplaceAndStale(in dir: URL) throws {
    let log = FileWireLog()
    let releaseBusy = DispatchSemaphore(value: 0)
    let host = FakeStatusBarHost()
    var actionsByRequest: [String: String] = [:]
    var busyCount = 0
    let listScreen: [String: Any] = ["route": "/items", "title": "Items", "actions": [["id": "new", "label": "New Item", "primary": true]],
        "list": ["rows": [["id": "1", "title": "Item One", "destination": "/items/1"], ["id": "2", "title": "Item Two", "destination": "/items/2"], ], ], ]
    let item1Screen: [String: Any] = ["route": "/items/1", "title": "Item One", "actions": [
            ["id": "replace", "label": "Refresh Actions"], ["id": "act1", "label": "Run Item One", "primary": true], ], "text": "Item one body", ]
    let item1Updated: [String: Any] = ["route": "/items/1", "title": "Item One", "actions": [
            ["id": "act1-new", "label": "Updated Action", "primary": true], ["id": "secondary", "label": "Secondary Action"], ], "text": "Item one updated", ]
    let item2Screen: [String: Any] = ["route": "/items/2", "title": "Item Two", "actions": [["id": "act2", "label": "Run Item Two", "primary": true], ["id": "pulse", "label": "Pulse Busy"], ], "text": "Item two body", ]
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
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: host, terminateApp: {})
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
    awaitUI("item 1 menu synced") { statusMenuTitles(menu) == ["Show Items", "---", "Run Item One", "Refresh Actions", "---", "Close Items"] }
    invokeStatusMenuItem(statusMenuItem(menu, title: "Refresh Actions")!)
    awaitUI("replaced detail screen updates status-item menu and settles") {
        statusMenuTitles(menu) == ["Show Items", "---", "Updated Action", "Secondary Action", "---", "Close Items"] && statusMenuItem(menu, title: "Updated Action")?.isEnabled == true
    }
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
    expect(log.matching("action").count == actionsBeforeStale && host.activateCount == activatesBeforeStale, "stale screen action from open menu is refused without activating window")
    awaitUI("menu rebuilds to item 2 after close") { statusMenuTitles(menu) == ["Show Items", "---", "Run Item Two", "Pulse Busy", "---", "Close Items"] }
    menu.delegate?.menuNeedsUpdate?(menu)
    menu.delegate?.menuWillOpen?(menu)
    let itemBeforeTransientBusy = statusMenuItem(menu, title: "Run Item Two")!
    let toolbarPulse = window.toolbar!.items.first { $0.label == "More" } as! NSMenuToolbarItem
    let pulseMoreItem = toolbarPulse.menu.items.first { $0.title == "Pulse Busy" }!
    expect(NSApp.sendAction(pulseMoreItem.action!, to: pulseMoreItem.target, from: pulseMoreItem), "trigger pulse action")
    awaitUI("pulse entered complete") { busyCount == 1 }
    releaseBusy.signal()
    awaitUI("pulse settled while menu remained open") {
        log.matching("close").contains { $0["instance"] as? String == "i-2" }
    }
    menu.delegate?.menuDidClose?(menu)
    let actionsBeforeTransientClick = log.matching("action").count
    invokeStatusMenuItem(itemBeforeTransientBusy)
    expect(log.matching("action").count == actionsBeforeTransientClick, "transient busy/reload while menu was open rejects click from stale open snapshot")
}
func checkStatusItemCloseGuardsDrafts(in dir: URL) throws {
    let log = FileWireLog()
    let host = FakeStatusBarHost()
    var terminated = 0
    var leaveChoices: [String] = []
    let formScreen: [String: Any] = ["route": "/draft", "title": "Draft Editor", "actions": [["id": "save", "label": "Save Draft", "primary": true], ["id": "sheet", "label": "Open Draft Sheet"], ], "form": [
            "fields": [["key": "title", "label": "Title", "value": "", "kind": "text"],
                ["key": "body", "label": "Body", "value": "", "kind": "multiline"], ["key": "secret", "label": "Secret", "value": "", "kind": "secure-text"],
                ["key": "pinned", "label": "Pinned", "value": "", "kind": "toggle"], ["key": "locked", "label": "Locked", "value": "", "kind": "toggle", "disabled": true], ], "draft": [
                "key": "draft-main", "title": "Keep your draft?", "message": "Your changes have not been saved.", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes", ], ], ]
    let sheetFormScreen: [String: Any] = ["route": "/sheet-draft", "title": "Sheet Draft", "actions": [["id": "save", "label": "Done", "primary": true]],
        "form": ["fields": [["key": "name", "label": "Name", "value": "", "kind": "text"], ], "draft": ["key": "draft-sheet", "title": "Keep sheet draft?", "message": "Sheet edits are unsaved.",
                "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes", ], ], ]
    func editorPayload(values: [String: String], canLeave: Bool) -> [String: Any] {
        ["baseline": [:], "values": values, "dirty": !canLeave, "pending": false, "unknown": false, "restored": false, "draftStored": true, "canLeave": canLeave, ]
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
            if route == "/sheet-draft" { return try reply(["instance": "sheet-draft", "screen": sheetFormScreen, "editor": editorPayload(values: ["name": ""], canLeave: true)]) }
            return try reply(["instance": "main-draft", "screen": formScreen, "editor": editorPayload(values: ["title": "", "body": ""], canLeave: true)])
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
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: host, terminateApp: { terminated += 1 })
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
    expect(window.makeFirstResponder(titleField), "title accepts the field editor")
    titleField.currentEditor()!.string = "Important Unsaved Title"
    bodyView.string = "Do not silently discard"
    let secret = mediaViews(MacSecureTextField.self, in: window.contentView!).first!
    secret.stringValue = "not-for-drafts"
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("Close opens unsaved-draft leave prompt") { window.attachedSheet != nil && statusMenuItem(menu, title: "Save Draft")?.isEnabled == false && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == false }
    expect(terminated == 0 && host.removed.isEmpty, "unsaved draft is not silently discarded on Close")
    let leaveValues = log.matching("leave").first?["values"] as? [String: String]
    expect(leaveValues?["secret"] == nil, "status-item Close never writes secure text to a draft")
    expect(leaveValues == ["title": "Important Unsaved Title", "body": "Do not silently discard", "pinned": "", "locked": ""],
           "status-item Close sends live text and preserves the wire values of untouched enabled and disabled toggles")
    clickAlertButton("Keep Editing", in: window.attachedSheet!)
    awaitUI("Keep Editing dismisses prompt and keeps window open") { window.attachedSheet == nil && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == true }
    expect(terminated == 0 && host.removed.isEmpty && window.isVisible && (titleField.currentEditor()?.string ?? titleField.stringValue) == "Important Unsaved Title" &&
           bodyView.string == "Do not silently discard", "Keep Editing preserves draft, window and status item")
    invokeStatusMenuItem(statusMenuItem(menu, title: "Open Draft Sheet")!)
    awaitUI("draft sheet opens") { window.attachedSheet != nil }
    let sheet = window.attachedSheet!
    let nameField = mediaViews(NSTextField.self, in: sheet.contentView!).first { $0.identifier?.rawValue == "name" }!
    nameField.stringValue = "Errands"
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("Close opens sheet leave prompt") { sheet.attachedSheet != nil && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == false }
    clickAlertButton("Keep Editing", in: sheet.attachedSheet!)
    awaitUI("Keep Editing keeps sheet and its draft open") { sheet.attachedSheet == nil && window.attachedSheet === sheet && statusMenuItem(menu, title: "Close Drafts")?.isEnabled == true }
    expect(nameField.stringValue == "Errands" && terminated == 0 && host.removed.isEmpty, "Keep Editing on sheet preserves sheet draft, window and status item")
    invokeStatusMenuItem(statusMenuItem(menu, title: "Close Drafts")!)
    awaitUI("sheet leave prompt reopens") { alertShows("Keep sheet draft?", in: sheet.attachedSheet) }
    clickAlertButton("Discard Changes", in: sheet.attachedSheet!)
    awaitUI("main form leave prompt opens after sheet discard") { alertShows("Keep your draft?", in: sheet.attachedSheet ?? window.attachedSheet) }
    let secondAlertOwner = sheet.attachedSheet ?? window.attachedSheet!
    clickAlertButton("Discard Changes", in: secondAlertOwner)
    awaitUI("confirmed close shuts window, removes status item and terminates") { terminated == 1 && host.removed.count == 1 && !window.isVisible }
    expect(leaveChoices == ["discard-on-close", "discard-on-close"], "both sheet and main drafts were explicitly confirmed before closing")
}
`

const menuChecks = `
func makeKeyEvent(_ chars: String, modifiers: NSEvent.ModifierFlags, windowNumber: Int, isRepeat: Bool = false) -> NSEvent {
    NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: modifiers, timestamp: 0, windowNumber: windowNumber, context: nil, characters: chars,
        charactersIgnoringModifiers: chars, isARepeat: isRepeat, keyCode: 0
    )!
}
func checkMenuLogic() throws {
    let cmdS = MacShortcut.parse("Ctrl+S")
    expect(cmdS == MacShortcut(letter: "S", shift: false), "Ctrl+S parses to Cmd+S")
    expect(cmdS?.keyEquivalent == "s" && cmdS?.modifierMask == [.command], "Cmd+S keyEquivalent and mask")
    let cmdShiftE = MacShortcut.parse("Ctrl+Shift+E")
    expect(cmdShiftE == MacShortcut(letter: "E", shift: true), "Ctrl+Shift+E parses to Cmd+Shift+E")
    expect(cmdShiftE?.keyEquivalent == "e" && cmdShiftE?.modifierMask == [.command, .shift], "Cmd+Shift+E keyEquivalent and mask")
    expect(MacShortcut.parse("Ctrl+Shift+W") == MacShortcut(letter: "W", shift: true), "Cmd+Shift+W is allowed")
    for invalid in ["", "S", "Ctrl+s", "Ctrl+ S", "Cmd+S", "Ctrl+Alt+S", "Ctrl+1", "Ctrl+A", "Ctrl+C", "Ctrl+H", "Ctrl+I", "Ctrl+J", "Ctrl+M",
                    "Ctrl+V", "Ctrl+X", "Ctrl+Y", "Ctrl+Z", "Ctrl+Shift+Z", "Ctrl+Q", "Ctrl+Shift+Q", "Ctrl+W"] { expect(MacShortcut.parse(invalid) == nil, "reject unsupported or reserved shortcut " + invalid) }
    for letter in ["a", "c", "v", "x", "z"] {
        expect(macIsStandardTextEditingEvent(makeKeyEvent(letter, modifiers: [.command], windowNumber: 0)), "detect standard edit Cmd+" + letter)
    }
    expect(macIsStandardTextEditingEvent(makeKeyEvent("z", modifiers: [.command, .shift], windowNumber: 0)), "detect standard Redo Cmd+Shift+Z")
    expect(!macIsStandardTextEditingEvent(makeKeyEvent("s", modifiers: [.command], windowNumber: 0)), "Cmd+S is not a standard edit shortcut")
    expect(MacShortcut.from(event: makeKeyEvent("s", modifiers: [.control], windowNumber: 0)) == nil, "Control+S is ignored on macOS")
    expect(MacShortcut.from(event: makeKeyEvent("s", modifiers: [.command, .option], windowNumber: 0)) == nil, "Cmd+Option+S is ignored")
    expect(MacShortcut.from(event: makeKeyEvent("S", modifiers: [.command, .shift], windowNumber: 0)) == MacShortcut(letter: "S", shift: true), "Cmd+Shift+S parses from event")
    let actions = [MacAction(id: "save", label: "Done", icon: nil, primary: true, shortcut: "Ctrl+S"),
        MacAction(id: "export", label: "Export", icon: nil, primary: nil, shortcut: "Ctrl+Shift+E"), MacAction(id: "dup1", label: "Dup1", icon: nil, primary: nil, shortcut: "Ctrl+D"),
        MacAction(id: "dup2", label: "Dup2", icon: nil, primary: nil, shortcut: "Ctrl+D"), ]
    let shortcutMap = macScreenShortcutActions(actions)
    expect(shortcutMap[MacShortcut(letter: "S", shift: false)] == "save", "unique Cmd+S binds save")
    expect(shortcutMap[MacShortcut(letter: "E", shift: true)] == "export", "unique Cmd+Shift+E binds export")
    expect(shortcutMap[MacShortcut(letter: "D", shift: false)] == nil, "duplicate shortcuts on one screen are dropped")
    let rawGroups = [MacMenuGroup(label: "File", entries: [MacMenuEntry(actionId: "save", label: "Save note"), MacMenuEntry(actionId: "missing", label: "Ghost"),
            MacMenuEntry(actionId: "save", label: "Duplicate Save"), MacMenuEntry(actionId: "export", label: "Bad\nLabel"), MacMenuEntry(actionId: "export", label: "Export note"), ]),
        MacMenuGroup(label: " File ", entries: [MacMenuEntry(actionId: "dup1", label: "Dup group")]), MacMenuGroup(label: "Empty", entries: [MacMenuEntry(actionId: "missing", label: "Nothing")]),
        MacMenuGroup(label: "Tools", entries: [MacMenuEntry(actionId: "dup1", label: "Tool 1")]), ]
    let validGroups = macValidatedAppMenu(rawGroups, actions: actions)
    expect(validGroups.map(\.label) == ["File", "Tools"], "valid groups keep order and drop duplicates/empty")
    expect(validGroups[0].entries.map(\.actionId) == ["save", "export"], "valid entries filter undeclared, duplicate, and control labels")
    let bar = macMakeStandardMainMenu(appName: "Notes")
    let goMenu = NSMenu(title: "Go")
    let goItem = NSMenuItem(title: "Go", action: nil, keyEquivalent: "")
    goItem.submenu = goMenu
    bar.insertItem(goItem, at: 2)
    var dispatched: [(MacColumn, String)] = []
    var allow = true
    let controller = MacAppMenuController(menuBar: { bar }, isAvailable: { allow }, canDispatch: { allow }, onKeyEquivalent: { _ in false }, onAction: { col, id, _, _ in dispatched.append((col, id)) })
    expect(controller.standardChords.contains(MacShortcut(letter: "Q", shift: false)), "standard chords include Cmd+Q")
    expect(controller.standardChords.contains(MacShortcut(letter: "C", shift: false)), "standard chords include Cmd+C")
    expect(controller.standardChords.contains(MacShortcut(letter: "W", shift: false)), "standard chords include Cmd+W")
    let binding1 = MacAppMenuBinding(instance: "i1", route: "/edit", column: .detail, groups: [MacMenuGroup(label: "File", entries: [MacMenuEntry(actionId: "save", label: "Save note")]),
            MacMenuGroup(label: "View", entries: [MacMenuEntry(actionId: "export", label: "Export")]), MacMenuGroup(label: "Help", entries: [MacMenuEntry(actionId: "dup1", label: "Tips")]),
        ], shortcuts: ["save": MacShortcut(letter: "S", shift: false), "export": MacShortcut(letter: "E", shift: true)])
    controller.sync(binding: binding1, available: true, enabled: true)
    expect(bar.items.map(\.title) == ["Notes", "File", "Edit", "View", "Go", "Window", "Help"], "File precedes Edit, middle groups precede Go, Help follows Window")
    let binding2 = MacAppMenuBinding(instance: "i2", route: "/custom", column: .content, groups: [MacMenuGroup(label: "Rows", entries: [MacMenuEntry(actionId: "save", label: "Count")]),
            MacMenuGroup(label: "File", entries: [MacMenuEntry(actionId: "export", label: "Export")]), ], shortcuts: [:])
    controller.sync(binding: binding2, available: true, enabled: true)
    expect(bar.items.map(\.title) == ["Notes", "Edit", "Rows", "File", "Go", "Window"], "relative Go group order is preserved")
    let rowsSub = bar.item(withTitle: "Rows")!.submenu!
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
    expect(bar.items.map(\.title) == ["Notes", "File", "Edit", "View", "Go", "Window", "Help"], "deferred rebuild completes when submenu closes")
    expect(rowsSub.items.isEmpty && rowsSub.delegate == nil, "retired submenu is emptied after deferred rebuild")
    if let target = staleCopy.target, let action = staleCopy.action { _ = NSApp.sendAction(action, to: target, from: staleCopy) }
    expect(dispatched.isEmpty, "retained stale token cannot dispatch after rebuild")
    controller.clear()
    expect(bar.items.map(\.title) == ["Notes", "Edit", "Go", "Window"], "clear removes all managed menus and preserves standard menus")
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
    let tabs: [[String: Any]] = [["id": "notes", "label": "Notes", "route": "/", "icon": "notes"], ["id": "plain", "label": "Plain", "route": "/plain", "icon": "settings"], ]
    let listScreen: [String: Any] = ["route": "/", "title": "Notes", "tabs": tabs,
        "activeTab": "notes", "actions": [["id": "new", "label": "New", "icon": "compose", "shortcut": "Ctrl+N"], ["id": "count", "label": "Count", "shortcut": "Ctrl+E"],
            ["id": "sheet", "label": "Open Sheet", "shortcut": "Ctrl+Shift+S"], ["id": "confirm", "label": "Ask", "shortcut": "Ctrl+K"], ], "appMenu": [
            ["label": "File", "entries": [["actionId": "new", "label": "New note"], ["actionId": "sheet", "label": "Open sheet"], ]], ["label": "Rows", "entries": [["actionId": "count", "label": "Count selected"], ]], ],
        "list": ["selection": ["key": "selected", "selected": ["a", "b"], "maximum": 3], "rows": [["id": "a", "title": "First note", "destination": "/notes/a"],
                ["id": "b", "title": "Second note", "destination": "/notes/b"], ], ], ]
    let editorScreen: [String: Any] = ["route": "/notes/a", "title": "First note", "actions": [
            ["id": "save", "label": "Done", "primary": true, "commit": true, "shortcut": "Ctrl+S"], ["id": "export", "label": "Export", "shortcut": "Ctrl+E"],
            ["id": "info", "label": "Info", "shortcut": "Ctrl+R"], ["id": "slow", "label": "Slow", "shortcut": "Ctrl+B"], ["id": "confirm", "label": "Confirm", "shortcut": "Ctrl+K"], ],
        "appMenu": [["label": "File", "entries": [["actionId": "save", "label": "Save note"], ["actionId": "export", "label": "Export note"],
            ]], ["label": "Help", "entries": [["actionId": "confirm", "label": "Ask confirmation"], ]], ], "form": ["style": "document", "fields": [
                ["key": "title", "label": "Title", "value": "First note", "kind": "text", "style": "title", "required": true], ["key": "body", "label": "Note", "value": "Initial body", "kind": "multiline"], ], "draft": [
                "key": "draft-a", "changed": "Unsaved changes", "title": "Keep your draft?", "message": "Not saved yet.", "keepEditing": "Keep Editing", "keepDraft": "Keep Draft", "discard": "Discard Changes", ], ], ]
    let infoDetailScreen: [String: Any] = ["route": "/notes/a/info", "title": "Note Info", "text": "Read-only detail screen", "actions": [["id": "replace", "label": "Replace", "shortcut": "Ctrl+R"], ], "appMenu": [
            ["label": "Info", "entries": [["actionId": "replace", "label": "Replace info"], ]], ], ]
    let replacedDetailScreen: [String: Any] = ["route": "/notes/a/info", "title": "Read Only", "text": "Replaced detail text", "actions": [["id": "export", "label": "Export Again", "shortcut": "Ctrl+P"], ], "appMenu": [
            ["label": "Document", "entries": [["actionId": "export", "label": "Export replaced"], ]], ], ]
    let plainScreen: [String: Any] = ["route": "/plain", "title": "Plain", "tabs": tabs, "activeTab": "plain", "text": "No menu here", ]
    let sheetScreen: [String: Any] = ["route": "/sheet", "title": "Quick Sheet", "actions": [["id": "apply", "label": "Apply", "primary": true, "shortcut": "Ctrl+S"], ], "form": ["fields": [
                ["key": "label", "label": "Label", "value": "", "kind": "text"], ], ], ]
    func jsonString(_ obj: [String: Any]) throws -> String { String(decoding: try JSONSerialization.data(withJSONObject: obj), as: UTF8.self) }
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
            return try reply(["revision": input["revision"] ?? 0, "editor": ["baseline": ["title": "First note", "body": "Initial body"],
                "values": values, "dirty": true, "pending": false, "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        case "leave":
            let values = input["values"] as? [String: String] ?? [:]
            let choice = input["choice"] as? String ?? ""
            let canLeave = !choice.isEmpty
            return try reply(["revision": input["revision"] ?? 0, "editor": ["baseline": ["title": "First note", "body": "Initial body"],
                "values": values, "dirty": !canLeave, "pending": false, "unknown": false, "restored": false, "draftStored": true, "canLeave": canLeave, ]])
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
            if kind == "slow" && holdComplete { expect(releaseBusy.wait(timeout: .now() + 5) == .success, "release slow action") }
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
                return try reply(["presentationId": "p-confirm", "response": ["version": 1, "presentation": ["id": "confirm", "kind": "confirmation", "title": "Proceed?",
                        "choices": [["id": "ok", "label": "OK"], ["id": "cancel", "label": "Cancel", "role": "cancel"]], "dismissible": true, ]], ])
            case "replace":
                return try reply(["response": ["version": 1, "screen": replacedDetailScreen]])
            case "save":
                let values = input["values"] as? [String: String] ?? [:]
                return try reply(["editor": ["baseline": values, "values": values, "dirty": false, "pending": false, "unknown": false, "restored": false, "draftStored": false, "canLeave": true,
                    ], "response": ["version": 1, "announcement": "Saved"], ])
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
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: FakeStatusBarHost(), isForeground: { _ in foreground }, terminateApp: { terminated += 1 })
    renderer.start(directory: dir.path, title: "MenuFixture")
    let host = NSApp.windows.first { $0.delegate === renderer } as! MacHostWindow
    defer {
        releaseBusy.signal()
        host.orderOut(nil)
        renderer.stop()
    }
    func menuTitles() -> [String] { mainMenu.items.map(\.title) }
    func submenu(_ title: String) -> NSMenu? { mainMenu.item(withTitle: title)?.submenu }
    awaitUI("list app menu mounts") { menuTitles() == ["MenuFixture", "File", "Edit", "Rows", "Go", "Window"] }
    let listFile = submenu("File")!
    let listRows = submenu("Rows")!
    expect(listFile.items.map(\.title) == ["New note", "Open sheet"], "File entries preserve order and titles")
    expect(listFile.items[0].keyEquivalent == "n" && listFile.items[0].keyEquivalentModifierMask == [.command], "Cmd+N on New note")
    expect(listFile.items[1].keyEquivalent == "s" && listFile.items[1].keyEquivalentModifierMask == [.command, .shift], "Cmd+Shift+S on Open sheet")
    expect(listRows.items.map(\.title) == ["Count selected"], "Rows entry title")
    expect(listRows.items[0].keyEquivalent == "e" && listRows.items[0].keyEquivalentModifierMask == [.command], "Cmd+E on Count selected")
    expect(mainMenu.item(withTitle: "File")!.isEnabled && listFile.items.allSatisfy(\.isEnabled), "list menu items start enabled")
    let editMenu = submenu("Edit")!
    expect(editMenu.items.first { $0.title == "Copy" }?.keyEquivalent == "c", "standard Edit Copy preserved")
    expect(editMenu.items.first { $0.title == "Paste" }?.keyEquivalent == "v", "standard Edit Paste preserved")
    expect(editMenu.items.first { $0.title == "Cut" }?.keyEquivalent == "x", "standard Edit Cut preserved")
    expect(editMenu.items.first { $0.title == "Select All" }?.keyEquivalent == "a", "standard Edit Select All preserved")
    expect(editMenu.items.first { $0.title == "Undo" }?.keyEquivalent == "z", "standard Edit Undo preserved")
    listRows.performActionForItem(at: 0)
    awaitUI("list menu action completes") { recordedActions().count == 1 && log.matching("complete").count == 1 }
    let countValues = recordedActions()[0]["values"] as? [String: String]
    expect(recordedActions()[0]["action"] as? String == "count" && countValues?["selected"] == #"["a","b"]"#, "list menu action submits current selected row IDs")
    awaitUI("list reloads after count action") { mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items.first?.isEnabled == true }
    let contentTable = mediaViews(MacTableView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(contentTable), "focus the list before opening a sheet by shortcut")
    expect(host.performKeyEquivalent(with: makeKeyEvent("s", modifiers: [.command, .shift], windowNumber: host.windowNumber)), "Cmd+Shift+S triggers Open Sheet")
    awaitUI("sheet attaches") { host.attachedSheet != nil }
    let sheetWin = host.attachedSheet as! MacHostWindow
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "main window app menu is disabled while sheet is open")
    let actionsBeforeSheetBlock = recordedActions().count
    submenu("Rows")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)), "covered main window shortcut is blocked under sheet")
    _ = mainMenu.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber))
    expect(!submenu("Rows")!.items[0].isEnabled, "main menu item remains disabled under sheet")
    expect(recordedActions().count == actionsBeforeSheetBlock, "no main-window action runs under sheet")
    let sheetField = mediaViews(NSTextField.self, in: sheetWin.contentView!).first { $0.isEditable }!
    expect(sheetWin.makeFirstResponder(sheetField), "focus sheet text field")
    sheetField.stringValue = "Urgent"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: sheetField)
    expect(sheetWin.performKeyEquivalent(with: makeKeyEvent("s", modifiers: [.command], windowNumber: sheetWin.windowNumber)), "Cmd+S on sheet dispatches sheet action")
    awaitUI("sheet dismisses after Cmd+S") { host.attachedSheet == nil }
    let sheetAction = recordedActions().last!
    expect(sheetAction["action"] as? String == "apply" && (sheetAction["values"] as? [String: String])?["label"] == "Urgent", "sheet Cmd+S submits live sheet form values")
    awaitUI("main menu re-enables after sheet closes") { mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items.first?.isEnabled == true }
    let staleListRowsMenu = submenu("Rows")!
    let staleListRowsItem = staleListRowsMenu.items[0]
    submenu("File")!.performActionForItem(at: 0)
    awaitUI("detail editor opens and updates app menu") { menuTitles() == ["MenuFixture", "File", "Edit", "Go", "Window", "Help"] && submenu("File")?.items.map(\.title) == ["Save note", "Export note"] }
    expect(staleListRowsItem.target == nil && staleListRowsItem.action == nil && !staleListRowsItem.isEnabled, "retired menu items clear target, action, and enabled state")
    expect(staleListRowsMenu.items.isEmpty && staleListRowsMenu.delegate == nil, "retired submenu empties items and clears delegate")
    let editorFile = submenu("File")!
    let editorSaveItem = editorFile.items[0]
    expect(editorSaveItem.keyEquivalent == "s" && editorSaveItem.keyEquivalentModifierMask == [.command], "Save note shows Cmd+S")
    expect(editorFile.items[1].keyEquivalent == "e" && editorFile.items[1].keyEquivalentModifierMask == [.command], "Export note shows Cmd+E")
    let titleField = mediaViews(NSTextField.self, in: host.contentView!).first { $0.isEditable }!
    let bodyView = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(titleField), "focus detail title")
    titleField.stringValue = "Updated Title"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: titleField)
    expect(host.makeFirstResponder(bodyView), "focus detail body")
    bodyView.string = "Unsaved body draft"
    bodyView.didChangeText()
    expect(submenu("File")!.items[0] === editorSaveItem, "editing form text does not rebuild menu items")
    let actionsBeforeEditShortcuts = recordedActions().count
    bodyView.setSelectedRange(NSRange(location: 0, length: 0))
    for key in ["a", "c", "x", "v", "z"] {
        let ev = makeKeyEvent(key, modifiers: [.command], windowNumber: host.windowNumber)
        expect(!host.performKeyEquivalent(with: ev), "host does not hijack Cmd+" + key)
    }
    expect(!host.performKeyEquivalent(with: makeKeyEvent("z", modifiers: [.command, .shift], windowNumber: host.windowNumber)), "host does not hijack Cmd+Shift+Z")
    let selectAllItem = editMenu.items.first { $0.title == "Select All" }!
    expect(selectAllItem.target == nil && selectAllItem.action == #selector(NSText.selectAll(_:)) && selectAllItem.keyEquivalent == "a" && selectAllItem.keyEquivalentModifierMask == [.command],
           "Edit -> Select All keeps first-responder Cmd+A binding")
    expect(NSApp.sendAction(selectAllItem.action!, to: host.firstResponder, from: selectAllItem), "Edit -> Select All dispatches to focused text view")
    expect(bodyView.selectedRange() == NSRange(location: 0, length: (bodyView.string as NSString).length), "Cmd+A selected all text in focused editor")
    expect(recordedActions().count == actionsBeforeEditShortcuts, "standard edit shortcuts never trigger screen actions")
    bodyView.setMarkedText("nihon", selectedRange: NSRange(location: 5, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
    expect(macIsComposingText(in: host), "body view reports active marked text")
    let cmdS = makeKeyEvent("s", modifiers: [.command], windowNumber: host.windowNumber)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is suppressed during IME composition in text view")
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    expect(mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "top File item stays openable while entry item disables during IME composition")
    expect(recordedActions().count == actionsBeforeEditShortcuts, "no action fires during marked text composition")
    bodyView.unmarkText()
    expect(!macIsComposingText(in: host), "unmarking clears IME composition")
    let actionsBeforeUnmarkMenuKey = recordedActions().count
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    awaitUI("mainMenu Cmd+S dispatches and settles after unmarkText") {
        recordedActions().count == actionsBeforeUnmarkMenuKey + 1 && log.matching("complete").count >= recordedActions().count && submenu("File")?.items.first?.isEnabled == true
    }
    expect(submenu("File")!.items[0].isEnabled, "entry item re-enables after unmarkText")
    expect(host.makeFirstResponder(titleField), "focus single-line title field")
    if let fieldEditor = titleField.currentEditor() as? NSTextView {
        fieldEditor.setMarkedText("kanji", selectedRange: NSRange(location: 5, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        expect(macIsComposingText(in: host), "text field editor reports active marked text")
        expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S suppressed during text field IME composition")
        fieldEditor.unmarkText()
    }
    expect(host.makeFirstResponder(bodyView), "return focus to detail body")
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
    awaitUI("shortcut save completes") { recordedActions().count == actionsBeforeSave + 1 && log.matching("complete").count >= recordedActions().count && submenu("File")?.items.first?.isEnabled == true }
    let savedByKey = recordedActions().last!
    expect(savedByKey["action"] as? String == "save" && (savedByKey["values"] as? [String: String])?["title"] == "Updated Title" &&
           (savedByKey["values"] as? [String: String])?["body"] == "Draft via shortcut", "Cmd+S submits current unsaved draft values")
    bodyView.string = "Draft via menu"
    bodyView.didChangeText()
    let actionsBeforeMenuSave = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    awaitUI("menu save completes") { recordedActions().count == actionsBeforeMenuSave + 1 && log.matching("complete").count >= recordedActions().count && submenu("File")?.items.first?.isEnabled == true }
    let savedByMenu = recordedActions().last!
    expect(savedByMenu["action"] as? String == "save" && (savedByMenu["values"] as? [String: String])?["body"] == "Draft via menu", "File -> Save note submits current unsaved draft values")
    expect(host.makeFirstResponder(contentTable), "focus content list table")
    let actionsBeforeContentE = recordedActions().count
    expect(mainMenu.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)), "main-menu Cmd+E dispatches to focused content pane")
    awaitUI("content Cmd+E completes") { recordedActions().count == actionsBeforeContentE + 1 && log.matching("complete").count >= recordedActions().count && submenu("File")?.items.first?.isEnabled == true }
    expect(recordedActions().last!["action"] as? String == "count", "Cmd+E in content pane ran content action, not detail")
    expect(host.makeFirstResponder(bodyView), "focus detail editor again")
    let actionsBeforeDetailE = recordedActions().count
    expect(host.performKeyEquivalent(with: makeKeyEvent("e", modifiers: [.command], windowNumber: host.windowNumber)), "Cmd+E in focused detail pane dispatches")
    awaitUI("detail Cmd+E completes") { recordedActions().count == actionsBeforeDetailE + 1 && log.matching("complete").count >= recordedActions().count && submenu("File")?.items.first?.isEnabled == true }
    expect(recordedActions().last!["action"] as? String == "export", "Cmd+E in detail pane ran detail action")
    let sidebarTable = mediaViews(NSTableView.self, in: host.contentView!).first { $0.delegate is MacSidebarController }!
    expect(host.makeFirstResponder(sidebarTable), "focus sidebar")
    let actionsBeforeSidebar = recordedActions().count
    expect(editorSaveItem.isEnabled && editorSaveItem.keyEquivalent == "s", "File -> Save note still shows an enabled Cmd+S in the sidebar")
    NSApp.sendEvent(cmdS)
    expect(editorSaveItem.isEnabled && recordedActions().count == actionsBeforeSidebar, "application Cmd+S cannot save from the sidebar")
    _ = mainMenu.performKeyEquivalent(with: cmdS)
    expect(editorSaveItem.isEnabled && recordedActions().count == actionsBeforeSidebar, "main-menu Cmd+S cannot save from the sidebar")
    expect(!host.performKeyEquivalent(with: makeKeyEvent("r", modifiers: [.command], windowNumber: host.windowNumber)), "sidebar focus does not trigger a detail shortcut without a menu item")
    editorFile.performActionForItem(at: 0)
    awaitUI("explicit File -> Save note completes with sidebar focus") { recordedActions().count == actionsBeforeSidebar + 1 && editorSaveItem.isEnabled }
    expect(recordedActions().last?["action"] as? String == "save", "explicit menu selection saves with sidebar focus")
    expect(host.makeFirstResponder(bodyView), "refocus detail editor")
    holdComplete = true
    let actionsBeforeSlow = recordedActions().count
    expect(host.performKeyEquivalent(with: makeKeyEvent("b", modifiers: [.command], windowNumber: host.windowNumber)), "Cmd+B starts slow action")
    awaitUI("slow action is in flight") { recordedActions().count == actionsBeforeSlow + 1 }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "menu items are disabled while busy")
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked while busy")
    expect(recordedActions().count == actionsBeforeSlow + 1, "no second action starts while busy")
    holdComplete = false
    releaseBusy.signal()
    awaitUI("menu re-enables after slow action finishes") { mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true }
    let actionsBeforeConfirm = recordedActions().count
    submenu("Help")!.performActionForItem(at: 0)
    awaitUI("confirmation alert attaches") { host.attachedSheet != nil }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "menu is disabled under modal presentation alert")
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked under modal presentation alert")
    expect(recordedActions().count == actionsBeforeConfirm + 1, "no action dispatches under modal presentation")
    host.endSheet(host.attachedSheet!, returnCode: .alertSecondButtonReturn)
    awaitUI("menu recovers after modal presentation dismissal") { host.attachedSheet == nil && mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true }
    bodyView.string = "Dirty before leave prompt"
    bodyView.didChangeText()
    expect(!renderer.windowShouldClose(host), "dirty form asks before closing")
    awaitUI("leave prompt attaches") { host.attachedSheet != nil }
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "menu is disabled under leave prompt")
    let actionsBeforePrompt = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked under leave prompt")
    expect(recordedActions().count == actionsBeforePrompt, "no action dispatches under leave prompt")
    host.endSheet(host.attachedSheet!, returnCode: .alertSecondButtonReturn)
    awaitUI("menu recovers after Keep Editing") { host.attachedSheet == nil && mainMenu.item(withTitle: "File")?.isEnabled == true && submenu("File")?.items[0].isEnabled == true }
    let actionsBeforeCleanSave = recordedActions().count
    expect(host.performKeyEquivalent(with: cmdS), "Cmd+S saves after prompt recovery")
    awaitUI("clean save settles") { recordedActions().count == actionsBeforeCleanSave + 1 && submenu("File")?.items[0].isEnabled == true }
    foreground = false
    renderer.windowDidResignKey(Notification(name: NSWindow.didResignKeyNotification, object: host))
    expect(!mainMenu.item(withTitle: "File")!.isEnabled && !submenu("File")!.items[0].isEnabled, "menu disables when window is not foreground")
    let actionsBeforeBg = recordedActions().count
    submenu("File")!.performActionForItem(at: 0)
    expect(!host.performKeyEquivalent(with: cmdS), "Cmd+S is blocked when backgrounded")
    expect(recordedActions().count == actionsBeforeBg, "no action dispatches when backgrounded")
    foreground = true
    renderer.windowDidBecomeKey(Notification(name: NSWindow.didBecomeKeyNotification, object: host))
    expect(mainMenu.item(withTitle: "File")!.isEnabled && submenu("File")!.items[0].isEnabled, "menu re-enables when window becomes foreground")
    expect(host.performKeyEquivalent(with: makeKeyEvent("r", modifiers: [.command], windowNumber: host.windowNumber)), "Cmd+R pushes info detail screen")
    awaitUI("info detail screen mounts its menu") {
        menuTitles() == ["MenuFixture", "Edit", "Info", "Go", "Window"] && submenu("Info")?.items.map(\.title) == ["Replace info"] && submenu("Info")?.items.first?.isEnabled == true
    }
    let actionsBeforeReplace = recordedActions().count
    submenu("Info")!.performActionForItem(at: 0)
    awaitUI("replaced detail screen swaps menu") {
        menuTitles() == ["MenuFixture", "Edit", "Document", "Go", "Window"] && submenu("Document")?.items.map(\.title) == ["Export replaced"] && submenu("Document")?.items.first?.isEnabled == true
    }
    expect(recordedActions().count == actionsBeforeReplace + 1, "replace action ran")
    expect(submenu("Document")!.items[0].keyEquivalent == "p", "replaced menu shows new shortcut Cmd+P")
    sidebarTable.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("plain screen removes all dynamic menus") { menuTitles() == ["MenuFixture", "Edit", "Go", "Window"] }
    sidebarTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("notes screen restores its menus") { menuTitles() == ["MenuFixture", "File", "Edit", "Rows", "Go", "Window"] }
    let closedFileMenu = submenu("File")!
    let closedFileItem = closedFileMenu.items[0]
    let closedTarget = closedFileItem.target
    let closedAction = closedFileItem.action
    let closedToken = closedFileItem.representedObject
    host.close()
    expect(terminated == 1, "closing clean window triggers terminate callback")
    expect(menuTitles() == ["MenuFixture", "Edit", "Window"], "window close removes managed screen menus and Go menu")
    expect(closedFileMenu.items.isEmpty && closedFileMenu.delegate == nil, "window close empties managed submenus")
    expect(closedFileItem.target == nil && closedFileItem.action == nil && !closedFileItem.isEnabled, "window close clears targets and disables retired menu items")
    expect(host.onKeyEquivalent == nil, "window close detaches key-equivalent handler")
    let actionsAfterClose = recordedActions().count
    if let closedTarget, let closedAction {
        let syntheticStale = NSMenuItem(title: "Stale", action: closedAction, keyEquivalent: "")
        syntheticStale.representedObject = closedToken
        syntheticStale.isEnabled = true
        _ = NSApp.sendAction(closedAction, to: closedTarget, from: syntheticStale)
    }
    expect(!host.performKeyEquivalent(with: makeKeyEvent("n", modifiers: [.command], windowNumber: host.windowNumber)), "shortcuts do not fire after window close")
    expect(recordedActions().count == actionsAfterClose, "no action dispatches after window close")
}
`
