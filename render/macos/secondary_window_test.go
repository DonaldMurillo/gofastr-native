package macos

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const secondaryWindowChecks = `
func checkSecondaryWindowRouteValidation() {
    for valid in ["/", "/draft", "/gallery/draft", "/notes/new"] {
        expect(macValidWindowRoute(valid), "literal route should be accepted: " + valid)
    }
    let tooLong = "/" + String(repeating: "a", count: 256)
    for invalid in ["", "draft", "https://example.com/draft", "/draft?value=x", "/draft#section",
                    "/notes/{id}", "/a b", "/a\\b", "/a\nb", tooLong] {
        expect(!macValidWindowRoute(invalid), "invalid route should be rejected: " + invalid)
    }
}

func checkSecondaryWindowsLegacyDiscard(in dir: URL, acceptsSecondaryWindows: Bool, quit: Bool, multiple: Bool = false) throws {
    let lock = NSLock()
    var hellos: [[String: String]] = []
    var choices: [String] = []
    var disconnects = 0
    var stops = 0
    let screen: [String: Any] = [
        "route": "/",
        "title": "Legacy Root",
        "form": [
            "fields": [["key": "note", "label": "Note", "kind": "text", "value": ""]],
            "draft": ["key": "legacy-draft", "discard": "Discard Changes"],
        ],
    ]
    let backend = GofastrMacBackend(
        start: { _ in },
        stop: { lock.lock(); stops += 1; lock.unlock() },
        root: { "/" },
        command: { raw in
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
                if acceptsSecondaryWindows {
                    return try reply([
                        "connection": "legacy-conn",
                        "contract": ["version": 1, "renderer": "appkit", "capabilities": caps],
                    ])
                }
                if caps["secondary-windows/v1"] != nil {
                    return try reply(["error": ["code": "protocol", "message": "nativeui: invalid capability \"secondary-windows/v1\""]])
                }
                return try reply(["connection": "legacy-conn"])
            case "open":
                let route = input["route"] as? String ?? "/"
                let model = screen.merging(["route": route]) { $1 }
                return try reply(["instance": route, "screen": model])
            case "checkpoint", "leave":
                let choice = input["choice"] as? String ?? ""
                if input["kind"] as? String == "leave" { choices.append(choice) }
                // An older runtime treats an unrecognized choice like a leave check.
                let values = choice == "discard" ? ["note": ""] : input["values"] as? [String: String] ?? [:]
                let dirty = values["note"]?.isEmpty == false
                let editor: [String: Any] = [
                    "baseline": ["note": ""], "values": values, "dirty": dirty, "pending": false,
                    "unknown": false, "restored": false, "draftStored": dirty, "canLeave": !dirty,
                ]
                return try reply(["revision": input["revision"] ?? 0, "editor": editor])
            case "disconnect":
                disconnects += 1
                return try reply([:])
            default:
                return try reply([:])
            }
        }
    )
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
        expect(seenHellos[1] == seenHellos[0].filter { $0.key != "secondary-windows/v1" },
               "downgraded hello drops only secondary-windows/v1")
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
    let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(),
                                     statusBarHost: FakeStatusBarHost(), terminateApp: {})
    primary.start(directory: dir.path, title: "Stop")
    awaitUI("primary starts before stop") { primary.isStarted }
    primary.coordinator!.openSecondary(route: "/draft", requestedBy: primary) { _ in }
    awaitUI("secondary starts before stop") { primary.secondaryWindowRenderers.first?.isStarted == true }
    lock.withLock {
        expect(active == ["conn-1", "conn-2"] && disconnects.isEmpty, "both connections open before stop")
    }
    if worker {
        let returned = DispatchSemaphore(value: 0)
        DispatchQueue.global().async {
            primary.stop()
            returned.signal()
        }
        expect(returned.wait(timeout: .now() + 3) == .success, "worker stop does not wait for AppKit")
    } else {
        primary.stop()
    }
    func verifyStop() {
        lock.withLock {
            expect(disconnects.sorted() == ["conn-1", "conn-2"] && remainingAtStop == [0] && active.isEmpty,
                   "each connection disconnects once before backend stop: \(disconnects), remaining at stop: \(remainingAtStop)")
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

    let rootScreen: [String: Any] = [
        "route": "/",
        "title": "Main Hub",
        "actions": [
            ["id": "open-draft", "label": "Open draft in new window", "primary": true, "windowRoute": "/draft"],
            ["id": "open-inspector", "label": "Open inspector", "icon": "info", "windowRoute": "/inspector"],
            ["id": "open-third", "label": "Open third", "windowRoute": "/third"],
            ["id": "slow", "label": "Slow Action", "icon": "refresh"],
            ["id": "export", "label": "Save As", "icon": "file"],
        ],
        "form": [
            "fields": [["key": "main-note", "label": "Main note", "kind": "text", "value": ""]],
            "draft": ["key": "main-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"],
        ],
    ]
    let draftScreen: [String: Any] = [
        "route": "/draft",
        "title": "Secondary Draft",
        "actions": [
            ["id": "show-sheet", "label": "Show Sheet", "primary": true],
            ["id": "slow", "label": "Slow Action", "icon": "refresh"],
            ["id": "export", "label": "Save As", "icon": "file"],
        ],
        "form": [
            "fields": [["key": "draft-text", "label": "Draft", "kind": "text", "value": ""]],
            "draft": ["key": "secondary-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"],
        ],
    ]
    let inspectorScreen: [String: Any] = [
        "route": "/inspector",
        "title": "Inspector",
        "text": "Inspector body",
    ]
    let thirdScreen: [String: Any] = [
        "route": "/third",
        "title": "Third Window",
        "text": "Third body",
    ]
    let sheetScreen: [String: Any] = [
        "route": "/sheet",
        "title": "Secondary Sheet",
        "text": "Sheet body",
        "actions": [["id": "done", "label": "Done", "primary": true]],
    ]
    let exporter: [String: Any] = ["id": "def-export", "export": ["name": "Note.txt", "data": Data("hi".utf8).base64EncodedString()]]

    var actionsByRequest: [String: (action: String, connection: String)] = [:]
    var dirtyByInstance: [String: Bool] = [:]

    let backend = GofastrMacBackend(
        start: { _ in lock.lock(); starts += 1; lock.unlock() },
        stop: { lock.lock(); stops += 1; lock.unlock() },
        root: { "/" },
        command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            let kind = input["kind"] as! String
            let conn = input["connection"] as? String ?? ""
            let inst = input["instance"] as? String ?? ""
            let req = input["requestId"] as? String ?? ""
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            func editorJSON(values: [String: String], dirty: Bool, canLeave: Bool) -> [String: Any] {
                [
                    "baseline": [:], "values": values, "dirty": dirty, "pending": false,
                    "unknown": false, "restored": false, "draftStored": dirty, "canLeave": canLeave,
                ]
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
                return try reply([
                    "connection": id,
                    "contract": ["version": 1, "renderer": "appkit", "capabilities": caps],
                    "recoverableCloseDiscard": true,
                ])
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
        }
    )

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
    hooks.presentError = { owner, message in
        errorLog.append((owner, message))
    }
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

    // 1-4. Open secondary window, verify independent connections, busy/sheets/panels,
    // and per-window unsaved-edit leave prompts. Scoped in an autoreleasepool so
    // neither locals nor AppKit autoreleases retain the closed secondary renderer.
    weak var weakSecondary: GofastrMacRenderer?
    autoreleasepool {
        click("Open draft in new window", in: primaryWindow)
        awaitUI("secondary draft window opens") {
            primary.secondaryWindowRenderers.first?.isStarted == true
        }
        let secondary = primary.secondaryWindowRenderers[0]
        weakSecondary = secondary
        let secondaryWindow = secondary.hostWindow!
        expect(secondaryWindow !== primaryWindow, "secondary owns a distinct NSWindow")
        expect(secondaryWindow.title == "Secondary Draft", "secondary window title matches its screen")
        expect(secondaryWindow.initialFirstResponder === textField(id: "draft-text", in: secondaryWindow.contentView!),
               "secondary window sets initialFirstResponder to its first form control")
        lock.lock()
        expect(activeConns.count == 2, "primary and secondary have separate connections")
        expect(actionConnections.isEmpty, "windowRoute action never dispatches a Go action command")
        lock.unlock()

        // 2. Repeated click on same WindowRoute reuses existing window without new connection.
        click("Open draft in new window", in: primaryWindow)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        expect(primary.secondaryWindowRenderers.count == 1 && primary.secondaryWindowRenderers[0] === secondary,
               "reopening same route reuses existing secondary window")
        lock.lock()
        expect(activeConns.count == 2, "reusing existing window creates no extra connection")
        lock.unlock()

        // 3. Independent busy state, sheets, and file panel ownership.
        click("Slow Action", in: primaryWindow)
        expect(slowActionEntered.wait(timeout: .now() + 5) == .success, "primary entered slow action")
        expect(primary.isBusy && !secondary.isBusy, "primary busy state does not block secondary window")

        // While primary is busy, secondary opens its own sheet and dismisses it!
        click("Show Sheet", in: secondaryWindow)
        awaitUI("secondary opens its own sheet while primary is busy") { secondaryWindow.attachedSheet != nil }
        expect(primaryWindow.attachedSheet == nil, "secondary sheet does not attach to primary window")
        let sheetController = secondaryWindow.attachedSheet!.contentViewController as! MacSheetController
        sheetController.onAction?("done")
        awaitUI("secondary sheet dismisses") { secondaryWindow.attachedSheet == nil }

        // Secondary file panel belongs to secondaryWindow.
        click("Save As", in: secondaryWindow)
        awaitUI("secondary file panel runs") { panelOwners.count == 1 }
        expect(panelOwners[0] === secondaryWindow, "secondary file panel attaches to secondary window")

        // Release primary's slow action and verify primary file panel attaches to primaryWindow.
        releaseSlowAction.signal()
        awaitUI("primary slow action finishes") { !primary.isBusy }
        click("Save As", in: primaryWindow)
        awaitUI("primary file panel runs") { panelOwners.count == 2 }
        expect(panelOwners[1] === primaryWindow, "primary file panel attaches to primary window")

        // 4. Independent unsaved form edits & per-window leave prompt.
        let mainField = textField(id: "main-note", in: primaryWindow.contentView!)!
        let draftField = textField(id: "draft-text", in: secondaryWindow.contentView!)!
        editText(mainField, to: "primary unsaved edit")
        editText(draftField, to: "secondary unsaved edit")
        expect(primary.hasUnsavedEdits && secondary.hasUnsavedEdits, "both windows track independent dirty state")

        // Cancel close on secondary -> stays open, primary untouched.
        nextPromptAnswers = [""]
        expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary delays close for prompt")
        awaitUI("secondary prompt answered") { promptLog.count == 1 && !secondary.isBusy }
        expect(promptLog[0].window === secondaryWindow && promptLog[0].hasDraft,
               "secondary leave prompt attaches strictly to secondary window")
        expect(primary.secondaryWindowRenderers.count == 1 && draftField.stringValue == "secondary unsaved edit",
               "Keep Editing keeps secondary window and edits intact")

        // Confirm close on secondary with Keep Draft -> closes & disconnects ONLY secondary.
        nextPromptAnswers = ["keep"]
        expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary asks before closing")
        awaitUI("secondary closes and disconnects") {
            primary.secondaryWindowRenderers.isEmpty && promptLog.count == 2
        }
        expect(primary.hasUnsavedEdits && mainField.stringValue == "primary unsaved edit",
               "closing secondary leaves primary edits untouched")
        lock.lock()
        expect(activeConns.count == 1 && disconnects == ["conn-2"], "closing secondary disconnects only its connection")
        expect(leaveLog.count == 1 && leaveLog[0].connection == "conn-2" && leaveLog[0].choice == "keep",
               "secondary leave ran on secondary connection")
        expect(stops == 0 && !terminated, "closing secondary does not stop the app")
        lock.unlock()
    }
    panelOwners.removeAll()
    promptLog.removeAll()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    expect(weakSecondary == nil, "closed secondary renderer deallocated with no retain cycle")

    // 5. Window cap enforcement (max = 2) and failed-open cleanup.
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
    awaitUI("two secondary windows open up to cap") {
        primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted)
    }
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

    // Clicking toolbar action directly at cap surfaces error alert on requesting window.
    primary.openSecondaryWindow(route: "/third")
    awaitUI("cap alert surfaces on requesting window") { errorLog.count == countBeforeCap + 1 }
    expect(errorLog.last?.window === primaryWindow, "cap alert belongs to requesting window")

    // Close inspector (clean window) -> frees slot -> /third can now open!
    let inspector = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Inspector" }!
    let inspectorWindow = inspector.hostWindow!
    expect(inspector.windowShouldClose(inspectorWindow), "clean secondary closes without prompt")
    inspectorWindow.close()
    awaitUI("inspector closed") { primary.secondaryWindowRenderers.count == 1 }

    primary.openSecondaryWindow(route: "/third")
    awaitUI("third opens after freeing slot") {
        primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted)
    }

    // Close clean /third so only /draft remains, make /draft dirty.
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

    // The primary leave sheet is document-modal. The secondary can still take edits.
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
    expect(promptLog.count == 2 && promptLog[1].window === draft2Window,
           "edits made during the primary prompt require a secondary leave decision")
    expect(!terminated && !primary.isClosingOrClosed && !draft2.isClosingOrClosed &&
           draft2.hasUnsavedEdits && draft2Field.stringValue == "edited while the primary prompt is open",
           "Keep Editing preserves the late edit and both windows")

    // Edits after an earlier approval also need a new decision.
    editText(primaryField, to: "primary edit before revision check")
    promptLog.removeAll()
    nextPromptAnswers = ["keep", ""]
    holdPromptOn = primaryWindow
    expect(!primary.windowShouldClose(primaryWindow), "primary close waits after Keep Draft")
    awaitUI("primary prompt follows the secondary draft approval") { pendingPrompt != nil }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow,
           "secondary approved its original revision before the primary prompt")
    editText(draft2Field, to: "new edits after Keep Draft")
    answerHeldPrompt("discard")
    awaitUI("primary close settles after the revised draft prompt") { primary.coordinator?.isClosingAll == false }
    expect(promptLog.count == 3 && promptLog[2].window === draft2Window &&
           !terminated && !draft2.isClosingOrClosed && draft2Field.stringValue == "new edits after Keep Draft",
           "the prior approval does not cover the newer draft revision")

    // A secondary can start an action while the primary prompt is up.
    editText(primaryField, to: "primary edit before busy check")
    promptLog.removeAll()
    nextPromptAnswers = ["keep"]
    holdPromptOn = primaryWindow
    expect(!primary.windowShouldClose(primaryWindow), "primary close waits while windows can still start actions")
    awaitUI("primary prompt is pending before the secondary action") { pendingPrompt != nil }
    click("Slow Action", in: draft2Window)
    expect(slowActionEntered.wait(timeout: .now() + 5) == .success && draft2.isBusy,
           "secondary started an action while awaiting primary approval")
    answerHeldPrompt("discard")
    awaitUI("primary close settles while secondary is busy") { primary.coordinator?.isClosingAll == false }
    expect(!terminated && !primary.isClosingOrClosed && !draft2.isClosingOrClosed && draft2.isBusy,
           "a newly busy secondary cancels the close without interrupting its action")
    releaseSlowAction.signal()
    awaitUI("secondary action finishes after cancelled close") { !draft2.isBusy }

    // Approving one window cannot close it before a later window decides.
    editText(primaryField, to: "new primary edit")
    promptLog.removeAll()
    nextPromptAnswers = ["discard", ""]
    expect(!primary.windowShouldClose(primaryWindow), "primary prompts secondary then itself")
    awaitUI("secondary approved, primary cancelled") { primary.coordinator?.isClosingAll == false }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow,
           "prompts ran on secondary first, then primary")
    expect(!terminated && stops == 0 && primary.hasUnsavedEdits && !draft2.isClosingOrClosed,
           "primary Keep Editing keeps both windows open")
    lock.lock()
    expect(disconnects == disconnectsBeforeClose && activeConns.count == 2,
           "cancelled primary closes preserve both runtime connections")
    lock.unlock()

    // Approve both discards to close, disconnect, and terminate.
    promptLog.removeAll()
    nextPromptAnswers = ["discard", "discard"]
    expect(!primary.windowShouldClose(primaryWindow), "primary asks before discarding either editor")
    awaitUI("primary closes and terminates") { terminated }
    expect(promptLog.count == 2 && promptLog[0].window === draft2Window && promptLog[1].window === primaryWindow,
           "both editors are prompted again after cancellation")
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

    let rootScreen: [String: Any] = [
        "route": "/",
        "title": "Toolbar Hub",
        "text": "Hub",
        "actions": [
            ["id": "open-alpha", "label": "Open Alpha", "primary": true, "windowRoute": "/alpha"],
            ["id": "open-beta", "label": "Open Beta", "icon": "info", "windowRoute": "/beta"],
        ],
    ]
    let alphaInitialScreen: [String: Any] = [
        "route": "/alpha",
        "title": "Alpha",
        "text": "Alpha initial",
        "appMenu": [["label": "Alpha", "entries": [["actionId": "alpha-refresh", "label": "Refresh Alpha"]]]],
        "actions": [
            ["id": "alpha-refresh", "label": "Refresh Alpha", "primary": true],
            ["id": "alpha-note", "label": "Alpha Note", "icon": "notes"],
        ],
    ]
    let alphaRefreshedScreen: [String: Any] = [
        "route": "/alpha",
        "title": "Alpha Refreshed",
        "text": "Alpha updated",
        "appMenu": [["label": "Alpha", "entries": [["actionId": "alpha-save", "label": "Alpha Save"]]]],
        "actions": [
            ["id": "alpha-save", "label": "Alpha Save", "primary": true],
            ["id": "alpha-sync", "label": "Alpha Sync", "icon": "refresh"],
        ],
    ]
    let betaScreen: [String: Any] = [
        "route": "/beta",
        "title": "Beta",
        "text": "Beta body",
        "appMenu": [["label": "Beta", "entries": [["actionId": "beta-run", "label": "Beta Run"]]]],
        "actions": [
            ["id": "beta-run", "label": "Beta Run", "primary": true],
            ["id": "beta-info", "label": "Beta Info", "icon": "info"],
        ],
    ]

    let backend = GofastrMacBackend(
        start: { _ in },
        stop: {},
        root: { "/" },
        command: { raw in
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
                return try reply([
                    "connection": id,
                    "contract": ["version": 1, "renderer": "appkit", "capabilities": caps],
                    "recoverableCloseDiscard": true,
                ])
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
                if pair?.action == "alpha-refresh" {
                    return try reply(["response": ["version": 1, "screen": alphaRefreshedScreen]])
                }
                return try reply(["response": ["version": 1, "announcement": "ok"]])
            default:
                return try reply([:])
            }
        }
    )

    var hooks = MacWindowHooks()
    hooks.terminate = {}
    let bar = NSMenu()
    let primary = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: FakeStatusBarHost(),
                                     menuBar: bar, hooks: hooks)
    primary.start(directory: dir.path, title: "Toolbar Hub")
    awaitUI("toolbar fixture primary starts") { primary.isStarted }
    let primaryWindow = primary.hostWindow!
    defer {
        primaryWindow.orderOut(nil)
        primary.stop()
    }

    func itemIDs(in win: NSWindow) -> [String] {
        (win.toolbar?.items ?? []).map(\.itemIdentifier.rawValue)
    }
    func clickItem(_ id: String, in win: NSWindow) {
        let item = win.toolbar?.items.first { $0.itemIdentifier.rawValue == id }
        expect(item != nil, "toolbar item present: " + id)
        expect(NSApp.sendAction(item!.action!, to: item!.target, from: item!), "click toolbar item: " + id)
    }

    // Open both secondary windows simultaneously with distinct action sets.
    primary.openSecondaryWindow(route: "/alpha")
    primary.openSecondaryWindow(route: "/beta")
    awaitUI("two secondary windows open for toolbar isolation") {
        primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted)
    }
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
    expect(itemIDs(in: alphaWindow) == [flex, "gofastr.content.alpha-refresh", "gofastr.content.alpha-note"],
           "alpha toolbar initially matches alpha actions")
    expect(itemIDs(in: betaWindow) == [flex, "gofastr.content.beta-run", "gofastr.content.beta-info"],
           "beta toolbar initially matches beta actions")

    // Refresh Alpha's screen/toolbar and verify Beta's toolbar is unaffected.
    clickItem("gofastr.content.alpha-refresh", in: alphaWindow)
    awaitUI("alpha screen and toolbar refresh") { alphaWindow.title == "Alpha Refreshed" && !alpha.isBusy }
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))

    expect(itemIDs(in: alphaWindow) == [flex, "gofastr.content.alpha-save", "gofastr.content.alpha-sync"],
           "alpha toolbar updated to refreshed alpha actions")
    expect(itemIDs(in: betaWindow) == [flex, "gofastr.content.beta-run", "gofastr.content.beta-info"],
           "beta toolbar preserved its own identifiers after alpha refreshed")
    let betaLabels = (betaWindow.toolbar?.items ?? []).filter { $0.itemIdentifier != .flexibleSpace }.map(\.label)
    expect(betaLabels == ["Beta Run", "Beta Info"], "beta toolbar labels stayed intact after alpha refreshed")
    expect(bar.item(withTitle: "Beta") != nil && bar.item(withTitle: "Alpha") == nil, "background refresh preserves Beta's menu")

    // Clicking an action in each window dispatches that window's action ID on its own connection.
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
    expect(!alphaConn.isEmpty && !betaConn.isEmpty && alphaConn != betaConn && alphaConn != primaryConn && betaConn != primaryConn,
           "primary, alpha, and beta hold distinct connections")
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

    let rootScreen: [String: Any] = [
        "route": "/",
        "title": "Quit Hub",
        "text": "Hub",
        "actions": [
            ["id": "open-draft", "label": "Open Draft", "primary": true, "windowRoute": "/draft"],
            ["id": "open-clean", "label": "Open Clean", "icon": "info", "windowRoute": "/clean"],
            ["id": "slow-primary", "label": "Slow Primary", "icon": "refresh"],
        ],
    ]
    let draftScreen: [String: Any] = [
        "route": "/draft",
        "title": "Quit Draft",
        "actions": [
            ["id": "slow-secondary", "label": "Slow Secondary", "icon": "refresh"],
        ],
        "form": [
            "fields": [["key": "draft-text", "label": "Draft", "kind": "text", "value": ""]],
            "draft": ["key": "quit-draft", "keepDraft": "Keep Draft", "keepEditing": "Keep Editing", "discard": "Discard Changes"],
        ],
    ]
    let cleanScreen: [String: Any] = [
        "route": "/clean",
        "title": "Clean Window",
        "text": "Clean body",
    ]

    let backend = GofastrMacBackend(
        start: { _ in },
        stop: { lock.lock(); stops += 1; lock.unlock() },
        root: { "/" },
        command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            let kind = input["kind"] as! String
            let conn = input["connection"] as? String ?? ""
            func reply(_ fields: [String: Any]) throws -> String {
                String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
            }
            func editorJSON(values: [String: String], dirty: Bool, canLeave: Bool) -> [String: Any] {
                [
                    "baseline": [:], "values": values, "dirty": dirty, "pending": false,
                    "unknown": false, "restored": false, "draftStored": dirty, "canLeave": canLeave,
                ]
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
                return try reply([
                    "connection": id,
                    "contract": ["version": 1, "renderer": "appkit", "capabilities": caps],
                    "recoverableCloseDiscard": true,
                ])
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
        }
    )

    var promptLog: [(window: NSWindow, hasDraft: Bool)] = []
    var nextPromptAnswers: [String] = []
    var terminateReplies: [Bool] = []

    var hooks = MacWindowHooks()
    hooks.askLeave = { owner, _, hasDraft, done in
        promptLog.append((owner, hasDraft))
        let answer = nextPromptAnswers.isEmpty ? "" : nextPromptAnswers.removeFirst()
        done(answer)
    }
    hooks.replyTerminate = { allow in
        terminateReplies.append(allow)
    }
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
    awaitUI("quit fixture opens draft and clean secondary windows") {
        primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers.allSatisfy(\.isStarted)
    }
    let draft = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Quit Draft" }!
    let clean = primary.secondaryWindowRenderers.first { $0.hostWindow?.title == "Clean Window" }!
    let draftWindow = draft.hostWindow!
    let cleanWindow = clean.hostWindow!

    // Verify ownsWindow / activeRenderer walks sheetParent on attached sheets.
    let childSheet = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 220, height: 120),
                              styleMask: [.titled], backing: .buffered, defer: false)
    draftWindow.beginSheet(childSheet, completionHandler: nil)
    awaitUI("child sheet attaches to secondary") { draftWindow.attachedSheet === childSheet }
    expect(draft.ownsWindow(childSheet), "secondary owns an attached child sheet via sheetParent")
    expect(primary.coordinator?.activeRenderer(for: childSheet) === draft,
           "activeRenderer resolves an attached sheet on a secondary window to that secondary")
    draftWindow.endSheet(childSheet)
    awaitUI("child sheet ends on secondary") { draftWindow.attachedSheet == nil }

    let draftField = mediaViews(NSTextField.self, in: draftWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }!
    draftField.stringValue = "unsaved secondary text"
    NotificationCenter.default.post(name: NSControl.textDidChangeNotification, object: draftField)
    expect(draft.hasUnsavedEdits && !clean.hasUnsavedEdits && !primary.hasUnsavedEdits,
           "only the draft secondary window is dirty")

    // Case (c): Busy secondary window -> shouldTerminate returns .terminateCancel.
    click("Slow Secondary", in: draftWindow)
    expect(secondarySlowEntered.wait(timeout: .now() + 5) == .success, "secondary entered slow action")
    expect(draft.isBusy && !primary.isBusy, "secondary is busy while primary is idle")
    expect(primary.shouldTerminate() == .terminateCancel, "busy secondary cancels termination")
    expect(promptLog.isEmpty && terminateReplies.isEmpty, "busy secondary sends no prompt or replyTerminate")
    releaseSecondarySlow.signal()
    awaitUI("secondary slow action completes") { !draft.isBusy }

    // Busy primary also returns .terminateCancel.
    click("Slow Primary", in: primaryWindow)
    expect(primarySlowEntered.wait(timeout: .now() + 5) == .success, "primary entered slow action")
    expect(primary.isBusy && primary.shouldTerminate() == .terminateCancel, "busy primary cancels termination")
    releasePrimarySlow.signal()
    awaitUI("primary slow action completes") { !primary.isBusy }

    // Case (a): Dirty secondary window + Keep Editing -> .terminateLater, replyTerminate(false), all windows stay open.
    promptLog.removeAll()
    terminateReplies.removeAll()
    nextPromptAnswers = [""]
    expect(primary.shouldTerminate() == .terminateLater, "dirty secondary returns .terminateLater")
    awaitUI("Keep Editing invokes replyTerminate(false)") { terminateReplies.count == 1 && !draft.isBusy }
    expect(terminateReplies == [false], "Keep Editing invokes replyTerminate(false)")
    expect(promptLog.count == 1 && promptLog[0].window === draftWindow && promptLog[0].hasDraft,
           "Keep Editing prompted on dirty secondary window")
    expect(primary.secondaryWindowRenderers.count == 2 && !primary.isClosingOrClosed &&
           !draft.isClosingOrClosed && !clean.isClosingOrClosed &&
           draftWindow.isVisible && cleanWindow.isVisible &&
           draftField.stringValue == "unsaved secondary text",
           "Keep Editing keeps primary, dirty secondary, and clean secondary windows open")
    lock.lock()
    expect(disconnects.isEmpty && activeConns.count == 3, "Keep Editing disconnects no connection")
    lock.unlock()

    // Case (b): Dirty secondary window + Discard -> .terminateLater, replyTerminate(true), disconnect sent for every connection.
    promptLog.removeAll()
    terminateReplies.removeAll()
    nextPromptAnswers = ["discard"]
    expect(primary.shouldTerminate() == .terminateLater, "dirty secondary Discard returns .terminateLater")
    awaitUI("Discard invokes replyTerminate(true)") { terminateReplies.count == 1 }
    expect(terminateReplies == [true], "Discard invokes replyTerminate(true)")
    expect(promptLog.count == 1 && promptLog[0].window === draftWindow, "Discard prompted on dirty secondary window")
    expect(primary.secondaryWindowRenderers.isEmpty, "Discard closed every secondary window")

    // Mirror AppDelegate.applicationWillTerminate after replyTerminate(true).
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
    expect(leaves.count == 1 && leaves[0].connection == draftConn && leaves[0].choice == "discard-on-close",
           "Quit sends a recoverable discard on the dirty secondary connection")
    expect(allOpened.count == 3 && allDisconnected == allOpened && disconnectedCount == 3 && remainingActive.isEmpty,
           "Discard quit sent disconnect for every secondary and primary connection")
    expect(stopCount == 1, "backend stopped once on termination")
}
`

func TestAppKitSecondaryWindowsNativeUIContract(t *testing.T) {
	screens, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(screens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 16})
	if err != nil {
		t.Fatal(err)
	}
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
		reply := rt.Handle(ctx, nativeui.Command{
			Version: nativeui.ProtocolVersion,
			Kind:    "hello",
			Hello: &nativeui.Hello{
				Minimum:      nativeui.ProtocolVersion,
				Maximum:      nativeui.ProtocolVersion,
				Renderer:     "appkit",
				Capabilities: caps,
			},
		})
		if reply.Error != nil || reply.Connection == "" {
			t.Fatalf("hello(secondary=%t): %+v", withSecondary, reply)
		}
		if !reply.RecoverableCloseDiscard {
			t.Fatalf("hello(secondary=%t) did not advertise recoverable close discard", withSecondary)
		}
		return reply.Connection
	}

	// Single-window (downgraded) appkit hides WindowRoute actions.
	legacy := hello(false)
	legacyRoot := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: legacy, Route: gallery.Root})
	if legacyRoot.Error != nil {
		t.Fatal(legacyRoot.Error)
	}
	if slices.ContainsFunc(legacyRoot.Screen.Actions, func(a nativeui.Action) bool { return a.WindowRoute != "" }) {
		t.Fatalf("downgraded appkit exposed WindowRoute actions: %+v", legacyRoot.Screen.Actions)
	}
	_ = rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: legacy})

	// Multi-window appkit exposes Gallery's WindowRoute action and isolates sessions per connection.
	primary := hello(true)
	root := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: primary, Route: gallery.Root})
	if root.Error != nil {
		t.Fatal(root.Error)
	}
	idx := slices.IndexFunc(root.Screen.Actions, func(a nativeui.Action) bool { return a.WindowRoute == "/gallery/draft" })
	if idx < 0 {
		t.Fatalf("appkit with secondary-windows/v1 missing /gallery/draft window action: %+v", root.Screen.Actions)
	}

	secondary := hello(true)
	draft := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: secondary, Route: "/gallery/draft"})
	if draft.Error != nil {
		t.Fatal(draft.Error)
	}
	// A third window cannot hijack the draft owned by secondary.
	third := hello(true)
	conflict := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: third, Route: "/gallery/draft"})
	if conflict.Error == nil || conflict.Error.Code != "conflict" {
		t.Fatalf("expected draft conflict across appkit windows, got %+v", conflict)
	}
	if reply := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: third}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	// Save draft on secondary and disconnect only secondary.
	keep := rt.Handle(ctx, nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "leave",
		Connection: secondary,
		Instance:   draft.Instance,
		Choice:     "keep",
		Revision:   1,
		Values:     map[string]string{"draft-text": "appkit secondary draft"},
	})
	if keep.Error != nil || keep.Editor == nil || !keep.Editor.DraftStored || !keep.Editor.CanLeave {
		t.Fatalf("keep draft: %+v", keep)
	}
	if reply := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: secondary}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	snap := rt.Inspect()
	if len(snap.Connections) != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].Route != gallery.Root {
		t.Fatalf("after secondary disconnect, want only primary session: %+v", snap)
	}
	// Reopening in a new secondary window restores the saved draft.
	reopenedConn := hello(true)
	reopened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: reopenedConn, Route: "/gallery/draft"})
	if reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["draft-text"] != "appkit secondary draft" {
		t.Fatalf("reopened draft: %+v", reopened)
	}
	_ = rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: reopenedConn})
	_ = rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: primary})
	snap = rt.Inspect()
	if len(snap.Connections) != 0 || len(snap.Sessions) != 0 {
		t.Fatalf("after full disconnect, want empty runtime: %+v", snap)
	}
}

// realRuntimeBridgeProgram compiles against the real AppKit renderer sources
// and speaks line-delimited JSON to a live Go nativeui.Runtime running Gallery.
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

let backend = GofastrMacBackend(
    start: { dir in
        let resp = try bridge.call(["op": "start", "dir": dir])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
    },
    stop: {
        let resp = try bridge.call(["op": "stop"])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
    },
    root: {
        let resp = (try? bridge.call(["op": "root"])) ?? [:]
        return resp["root"] as? String ?? "/"
    },
    command: { wire in
        let resp = try bridge.call(["op": "command", "payload": wire])
        if let err = resp["error"] as? String { throw MacFailure(message: err) }
        return resp["reply"] as! String
    }
)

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

// Click Gallery's real WindowRoute toolbar button.
let openBtn = primaryWindow.toolbar?.items.first { $0.label == "Open draft in new window" }
expect(openBtn != nil, "Gallery exposes Open draft in new window toolbar item")
expect(NSApp.sendAction(openBtn!.action!, to: openBtn!.target, from: openBtn!), "click Open draft in new window")
awaitUI("secondary draft window opens from real runtime") {
    primary.secondaryWindowRenderers.first?.isStarted == true
}
let secondary = primary.secondaryWindowRenderers[0]
let secondaryWindow = secondary.hostWindow!
expect(secondaryWindow.title == "Drafts", "secondary window shows Gallery Drafts title")
expect(inspect().connections == 2, "secondary opened a second runtime connection")

// Failed open for unregistered route releases its connection immediately.
var missingFailed = false
var missingSettled = false
primary.openSecondaryWindow(route: "/missing") { result in
    if case .failure = result { missingFailed = true }
    missingSettled = true
}
awaitUI("missing route settles") { missingSettled }
expect(missingFailed && primary.secondaryWindowRenderers.count == 1 && inspect().connections == 2,
       "failed /missing open releases its connection")

// Edit multiline draft in secondary window.
let draftField = findViews(MacTextView.self, in: secondaryWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }
expect(draftField != nil, "secondary mounted draft-text multiline editor")
expect(secondaryWindow.initialFirstResponder === draftField, "secondary initialFirstResponder targets draft-text")
draftField!.string = "a draft in the second window"
draftField!.didChangeText()

// Keep Editing keeps secondary open; Keep Draft saves to disk & disconnects only secondary.
promptAnswers = [""]
expect(!secondary.windowShouldClose(secondaryWindow), "dirty secondary prompts on close")
awaitUI("secondary cancel settles") { promptLog.count == 1 && !secondary.isBusy }
expect(promptLog[0].window === secondaryWindow && promptLog[0].hasDraft, "leave prompt owned by secondary with draft option")
expect(primary.secondaryWindowRenderers.count == 1 && inspect().connections == 2, "Keep Editing keeps secondary open")

promptAnswers = ["keep"]
expect(!secondary.windowShouldClose(secondaryWindow), "secondary asks again")
awaitUI("secondary closes and disconnects") { primary.secondaryWindowRenderers.isEmpty && inspect().connections == 1 }

// Open the stock note first so the draft window is asked first during quit.
primary.openSecondaryWindow(route: "/gallery/table/boxes")
awaitUI("stock note window opens") {
    primary.secondaryWindowRenderers.count == 1 && primary.secondaryWindowRenderers[0].isStarted
}
let stockNote = primary.secondaryWindowRenderers[0]
let stockNoteWindow = stockNote.hostWindow!
let stockNoteField = findViews(MacTextView.self, in: stockNoteWindow.contentView!).first { $0.identifier?.rawValue == "note" }!

// Reopening the draft restores its text from the file store.
expect(NSApp.sendAction(openBtn!.action!, to: openBtn!.target, from: openBtn!), "reopen draft window")
awaitUI("secondary reopens") {
    primary.secondaryWindowRenderers.count == 2 && primary.secondaryWindowRenderers[1].isStarted
}
let reopened = primary.secondaryWindowRenderers[1]
let reopenedWindow = reopened.hostWindow!
let reopenedField = findViews(MacTextView.self, in: reopenedWindow.contentView!).first { $0.identifier?.rawValue == "draft-text" }!
expect(reopenedField.string == "a draft in the second window", "saved draft restored in reopened secondary window")
expect(inspect().connections == 3, "reopened secondary has its own connection")

// Closing primary prompts dirty secondary first: Keep Editing cancels, Discard closes all cleanly.
promptLog.removeAll()
promptAnswers = [""]
expect(!primary.windowShouldClose(primaryWindow), "primary prompts dirty secondary first")
awaitUI("secondary cancelled primary close") { promptLog.count == 1 && !reopened.isBusy }
expect(promptLog[0].window === reopenedWindow && !terminated && primary.secondaryWindowRenderers.count == 2,
       "secondary Keep Editing keeps every window open")

// Discard the stored draft, then cancel quit from the other dirty window.
stockNoteField.string = "order more boxes"
stockNoteField.didChangeText()
expect(reopened.hasUnsavedEdits && stockNote.hasUnsavedEdits, "both secondary windows are dirty")
let beforeQuitDraft = try inspectDraft()
expect(beforeQuitDraft.dirty && beforeQuitDraft.text == reopenedField.string,
       "the first window has a dirty runtime editor and a recoverable draft before quit")

promptLog.removeAll()
promptAnswers = ["discard", ""]
let beforeCancelledQuit = inspect()
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both secondary leave decisions")
awaitUI("quit cancellation reply arrives") { terminateReplies.count == 1 }
expect(terminateReplies == [false] && promptLog.count == 2 &&
       promptLog[0].window === reopenedWindow && promptLog[0].hasDraft && promptLog[1].window === stockNoteWindow && promptLog[1].hasDraft,
       "the second secondary cancels after Discard on the draft-backed form")
expect(!primary.isClosingOrClosed && !stockNote.isClosingOrClosed && !reopened.isClosingOrClosed &&
       primary.secondaryWindowRenderers.count == 2 &&
       stockNoteField.string == "order more boxes" && reopenedField.string == "a draft in the second window",
       "a later quit cancellation keeps every window and its live text open")
let afterCancelledQuit = inspect()
expect(beforeCancelledQuit.connections == 3 && afterCancelledQuit == beforeCancelledQuit,
       "a later quit cancellation keeps every runtime connection and session open")
let afterCancelledQuitDraft = try inspectDraft()
expect(reopened.hasUnsavedEdits && stockNote.hasUnsavedEdits && afterCancelledQuitDraft.dirty &&
       afterCancelledQuitDraft.text == beforeQuitDraft.text,
       "a later quit cancellation keeps both editors dirty and preserves the recoverable draft")

// Fail the second clear after the file is removed, as a directory sync can fail after unlink.
let beforeFailedClear = try inspectDraft("stock-note-boxes")
expect(beforeFailedClear.dirty && beforeFailedClear.text == stockNoteField.string,
       "the second window has a distinct recoverable draft before the clear failure")
_ = try bridge.call(["op": "fail-clear", "key": "stock-note-boxes"])
promptLog.removeAll()
terminateReplies.removeAll()
promptAnswers = ["discard", "discard"]
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both draft discard decisions")
awaitUI("failed draft clear cancels quit") { terminateReplies.count == 1 }
let clearLog = try bridge.call(["op": "clear-log"])
expect(clearLog["keys"] as? [String] == ["gallery-draft", "stock-note-boxes"] &&
       clearLog["failed"] as? Bool == true, "the second clear failed after the first clear succeeded")
expect(terminateReplies == [false] && promptLog.count == 2 &&
       promptLog[0].window === reopenedWindow && promptLog[1].window === stockNoteWindow,
       "the clear error cancels the approved quit after both prompts")
expect(!primary.isClosingOrClosed && !reopened.isClosingOrClosed && !stockNote.isClosingOrClosed &&
       primary.secondaryWindowRenderers.count == 2 && inspect() == beforeCancelledQuit,
       "failed clear keeps all windows, connections and sessions open")
let recoveredDraft = try inspectDraft()
let recoveredNote = try inspectDraft("stock-note-boxes")
expect(reopened.hasUnsavedEdits && recoveredDraft.dirty &&
       recoveredDraft.text == beforeQuitDraft.text && reopenedField.string == recoveredDraft.text,
       "failed second clear restores the first dirty editor and its stored draft")
expect(stockNote.hasUnsavedEdits && recoveredNote.dirty &&
       recoveredNote.text == beforeFailedClear.text && stockNoteField.string == recoveredNote.text,
       "failed clear preserves the second dirty editor and its stored draft")

promptLog.removeAll()
terminateReplies.removeAll()
promptAnswers = ["discard", "discard"]
expect(primary.shouldTerminate() == .terminateLater, "quit waits for both discard decisions")
awaitUI("approved quit reply arrives") { terminateReplies.count == 1 }
expect(terminateReplies == [true], "quit proceeds after both discard decisions")
expect(promptLog.count == 2 && promptLog[0].window === reopenedWindow && promptLog[1].window === stockNoteWindow,
       "the next close asks both dirty editors again")
let discardedDraft = try inspectDraft()
let discardedNote = try inspectDraft("stock-note-boxes")
expect(discardedDraft.text == nil && discardedNote.text == nil, "approved close removes both stored drafts")
primary.stop()
let finalSnap = inspect()
expect(finalSnap.connections == 0 && finalSnap.sessions == 0, "all connections and sessions cleaned up on shutdown")

_ = try bridge.call(["op": "done"])
`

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
		store.failKey = ""
		store.failed = true
		return true, errors.New("simulated draft directory sync failure")
	}
	return cleared, err
}

func TestAppKitSecondaryWindowsWithNativeUIRuntime(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the AppKit renderer builds only on macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
	dir := t.TempDir()
	entries, err := fs.ReadDir(Sources, ".")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, entry := range entries {
		content, err := Sources.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	mainPath := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(mainPath, []byte(realRuntimeBridgeProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "bridge")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := append([]string{"--sdk", "macosx", "swiftc", "-target", targetTriple() + "-apple-macos14", "-o", exe}, append(files, mainPath)...)
	if out, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v\n%s", err, out)
	}

	screens, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var rt *nativeui.Runtime
	var drafts *quitDraftStore
	var starts, stops int

	cmd := exec.CommandContext(ctx, exe, t.TempDir())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	enc := json.NewEncoder(stdin)
	done := false
	for scanner.Scan() {
		var req struct {
			Op      string `json:"op"`
			Dir     string `json:"dir"`
			Key     string `json:"key"`
			Payload string `json:"payload"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatalf("decode bridge request: %v", err)
		}
		resp := map[string]any{}
		switch req.Op {
		case "start":
			mu.Lock()
			starts++
			fileStore, derr := behavior.NewFileDraftStore(req.Dir)
			if derr != nil {
				resp["error"] = derr.Error()
			} else {
				drafts = &quitDraftStore{FileDraftStore: fileStore}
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
			currentRT := rt
			mu.Unlock()
			reply, cerr := currentRT.CommandJSON(ctx, req.Payload)
			if cerr != nil {
				resp["error"] = cerr.Error()
			} else {
				resp["reply"] = reply
			}
		case "inspect":
			mu.Lock()
			currentRT := rt
			mu.Unlock()
			snap := currentRT.Inspect()
			resp["connections"] = len(snap.Connections)
			resp["sessions"] = len(snap.Sessions)
		case "fail-clear":
			drafts.failKey = req.Key
			drafts.clears = nil
			drafts.failed = false
		case "clear-log":
			resp["keys"], resp["failed"] = drafts.clears, drafts.failed
		case "inspect-draft":
			route, field := "/gallery/draft", "draft-text"
			if req.Key == "stock-note-boxes" {
				route, field = "/gallery/table/{id}", "note"
			}
			snapshot, found, err := drafts.Load(ctx, req.Key)
			if err != nil {
				resp["error"] = err.Error()
			} else if found {
				resp["text"] = snapshot.Current[field]
			}
			for _, session := range rt.Inspect().Sessions {
				if session.Route == route && session.Editor != nil {
					resp["dirty"] = session.Editor.Dirty
				}
			}
		case "done":
			done = true
		}
		if err := enc.Encode(resp); err != nil {
			t.Fatalf("encode bridge response: %v", err)
		}
		if done {
			break
		}
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil || !done {
		t.Fatalf("bridge exited err=%v done=%t stderr=%s", err, done, stderr.String())
	}
	if starts != 1 || stops != 1 {
		t.Fatalf("expected 1 start and 1 stop, got starts=%d stops=%d", starts, stops)
	}
}
