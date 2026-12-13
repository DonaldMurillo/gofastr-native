package macos

import (
	"strings"
	"testing"
)

func TestFileSettlementWiring(t *testing.T) {
	source, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, check := range []struct{ name, body string }{
		{"rejected import releases its admission", `if effectiveOutcome.isImport, error.code == "validation" {
                    // Go rejected the bytes or inputs before invoking the
                    // continuation. Release this admission with no payload.
                    return self.fileResult(.failed, id: id, session: session, column: column, values: values)
                }`},
		{"transfer blocks navigation from a clean screen", `private func leave(_ session: MacSession?, _ proceed: @escaping () -> Void,
                       cancelled: @escaping () -> Void, deferDiscard: (() -> Void)? = nil) {
        guard !busy else { return cancelled() }
        guard let top = session, top.dirty else { return proceed() }`},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(text, check.body) {
				t.Fatal("missing AppKit file settlement guard")
			}
		})
	}
}

// The SDK test drives real panel configuration and renderer commands, with a
// controlled panel answer so a test runner does not need to click the sheet.
const fileChecks = `
func fileDefinition(_ json: String) throws -> MacFiles {
    try response(#"{"version":1,"files":"# + json + "}").files!
}

func checkFileError(_ outcome: MacFileOutcome, _ body: () throws -> Void) {
    do {
        try body()
        expect(false, "file operation should fail")
    } catch {
        expect(MacFileAccess.outcome(for: error) == outcome, "file failure maps to the expected status")
    }
}

func checkFilePolicy(in dir: URL) throws {
    let limit = 1_048_576
    let url = dir.appendingPathComponent("Note.TXT")
    let contents = Data(repeating: 0x61, count: limit)
    try contents.write(to: url)
    let picked = try MacFileAccess.read(url, suffixes: [".txt"], limit: limit)
    let payload = picked.wire["file"] as! [String: String]
    expect(payload["name"] == "Note.TXT" && payload["mediaType"] == "text/plain", "pick returns plain filename and MIME type")
    expect(Data(base64Encoded: payload["data"]!) == contents, "pick reads exactly 1 MiB")
    checkFileError(.failed) { _ = try MacFileAccess.read(url, suffixes: [], limit: limit - 1) }
    checkFileError(.failed) { _ = try MacFileAccess.read(url, suffixes: [], limit: limit + 1) }
    checkFileError(.unsupported) { _ = try MacFileAccess.read(url, suffixes: [".md"], limit: limit) }
    checkFileError(.unsupported) { _ = try MacFileAccess.read(dir, suffixes: [], limit: limit) }
    let link = dir.appendingPathComponent("Link.txt")
    try FileManager.default.createSymbolicLink(at: link, withDestinationURL: url)
    checkFileError(.unsupported) { _ = try MacFileAccess.read(link, suffixes: [], limit: limit) }
    let fifo = dir.appendingPathComponent("pipe.txt")
    expect(mkfifo(fifo.path, 0o600) == 0, "create a FIFO fixture")
    checkFileError(.unsupported) { _ = try MacFileAccess.read(fifo, suffixes: [], limit: limit) }
    let empty = dir.appendingPathComponent("Empty.txt")
    try Data().write(to: empty)
    let emptyResult = try MacFileAccess.read(empty, suffixes: [], limit: limit)
    expect(emptyResult == .picked(name: "Empty.txt", mediaType: "text/plain", data: ""), "empty files use empty base64")
    try MacFileAccess.write(.init(name: "Note.TXT", data: contents.base64EncodedString()), to: empty)
    expect(try Data(contentsOf: empty) == contents, "atomic export replaces a file at the limit")
    checkFileError(.failed) {
        try MacFileAccess.write(.init(name: "Note.TXT", data: Data(count: limit + 1).base64EncodedString()), to: empty)
    }
    checkFileError(.failed) { try MacFileAccess.write(.init(name: "Note.TXT", data: "%%"), to: empty) }
    checkFileError(.failed) { try MacFileAccess.write(.init(name: "../Note.TXT", data: ""), to: empty) }
    expect(try Data(contentsOf: empty) == contents, "invalid exports leave the destination intact")
    let noAccess = NSError(domain: NSPOSIXErrorDomain, code: Int(EACCES))
    let provider = NSError(domain: "provider", code: 1, userInfo: [NSUnderlyingErrorKey: noAccess])
    expect(MacFileAccess.outcome(for: provider) == .denied, "provider permission errors are denied")
    expect(MacFileAccess.outcome(for: CocoaError(.userCancelled)) == .cancelled, "provider cancellation is normalized")
    for outcome in [MacFileOutcome.saved, .cancelled, .denied, .unsupported, .failed] {
        expect(outcome.wire["file"] == nil, "only a successful pick carries content")
    }
}

final class FileWireLog {
    private let lock = NSLock()
    private var commands: [[String: Any]] = []

    func record(_ command: [String: Any]) {
        lock.lock()
        defer { lock.unlock() }
        commands.append(command)
    }

    func matching(_ kind: String) -> [[String: Any]] {
        lock.lock()
        defer { lock.unlock() }
        return commands.filter { $0["kind"] as? String == kind }
    }
}

func awaitUI(_ message: String, _ condition: () -> Bool) {
    let deadline = Date().addingTimeInterval(5)
    while !condition() && Date() < deadline {
        RunLoop.current.run(until: Date().addingTimeInterval(0.01))
    }
    expect(condition(), message)
}

func checkFileWiring(in dir: URL) throws {
    let log = FileWireLog()
    let source = dir.appendingPathComponent("Import.txt")
    let dest = dir.appendingPathComponent("Export.txt")
    try Data("picked content".utf8).write(to: source)
    let picker = #"{"id":"definition-import","pick":{"title":"Open a note","extensions":[".txt"],"maxBytes":256}}"#
    let exporter = #"{"id":"definition-export","export":{"name":"Export.txt","data":"ZHJhZnQgYnl0ZXM=","mediaType":"text/plain"}}"#
    let rootScreen = #"{"route":"/","title":"File Fixture","actions":[{"id":"export","label":"Save As","primary":true},{"id":"show","label":"Show Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let sheetScreen = #"{"route":"/sheet","title":"Sheet Fixture","actions":[{"id":"import","label":"Open","primary":true}],"text":"Choose a document."}"#
    let editor = #"{"baseline":{"body":""},"values":{"body":"draft bytes"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: String) -> String { #"{"version":1,"# + fields + "}" }
        let kind = input["kind"] as? String
        switch kind {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let capabilities = hello?["capabilities"] as? [String: String]
            let operations = hello?["operations"] as? [String: [String]]
            expect(capabilities?["files/v1"] == "available" && operations?["files/v1"] == nil, "hello advertises bounded files only")
            return reply(#""connection":"appkit-fixture""#)
        case "open":
            if input["route"] as? String == "/sheet" { return reply(#""instance":"sheet","screen":"# + sheetScreen) }
            return reply(#""instance":"root","editor":"# + editor + #","screen":"# + rootScreen)
        case "action":
            // Effects are admitted only by complete.
            return reply(#""response":{"version":1,"files":"# + exporter + "}")
        case "complete":
            let request = input["requestId"] as? String
            if let action = log.matching("action").first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "show" {
                    return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#)
                }
                if action == "export" { return reply(#""fileId":"opaque-export","response":{"version":1,"files":"# + exporter + "}") }
                let pickNumber = log.matching("action").filter { $0["action"] as? String == "import" }.count
                if pickNumber == 3 {
                    expect(log.matching("file-result").contains {
                        $0["fileId"] as? String == "opaque-import-2" && ($0["fileResult"] as? [String: String]) == ["status": "failed"]
                    }, "a new Open is admitted only after the rejected import releases its admission")
                }
                return reply(#""fileId":"opaque-import-\#(pickNumber)","response":{"version":1,"files":"# + picker + "}")
            }
            let submitted = log.matching("file-result").first { $0["requestId"] as? String == request }
            expect(submitted != nil, "complete reads the result's identity")
            if input["instance"] as? String == "sheet" {
                if (submitted?["fileResult"] as? [String: String])?["status"] == "cancelled" {
                    return reply(#""response":{"version":1,"announcement":"File task cancelled"}"#)
                }
                if (submitted?["fileResult"] as? [String: String])?["status"] == "failed" {
                    return reply(#""response":{"version":1,"announcement":"File access failed"}"#)
                }
                return reply(#""response":{"version":1,"navigation":{"kind":"dismiss"}}"#)
            }
            return reply(#""editor":"# + editor + #","response":{"version":1}"#)
        case "file-result":
            if input["fileId"] as? String == "opaque-export" {
                // Simulate losing the acknowledgement after the write ran.
                throw MacFailure(message: "missing acknowledgement")
            }
            if input["fileId"] as? String == "opaque-import-2",
               (input["fileResult"] as? [String: Any])?["status"] as? String == "completed" {
                return reply(#""error":{"code":"validation","message":"Go rejected the selected file"}"#)
            }
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    })

    var answer: MacFilePanel.Selection?
    var panelCount = 0
    let panel = MacFilePanel { panel, owner, callback in
        panelCount += 1
        if let picker = panel as? NSOpenPanel {
            expect(owner.title == "Sheet Fixture" && owner.sheetParent != nil, "Open belongs to the current app sheet")
            expect(picker.title == "Open a note" && picker.canChooseFiles && !picker.canChooseDirectories &&
                !picker.allowsMultipleSelection && !picker.allowedContentTypes.isEmpty, "native Open panel policy")
        } else {
            expect(owner.attachedSheet == nil && owner.sheetParent == nil, "Save As belongs to the main window")
            expect(panel.nameFieldStringValue == "Export.txt", "Save As offers the suggested leaf name")
        }
        answer = callback
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    func toolbarAction(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func click(_ item: NSToolbarItem) {
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch toolbar action")
    }
    func shows(_ text: String, in view: NSView) -> Bool {
        if let label = view as? NSTextField, !label.isHidden, label.stringValue == text { return true }
        return view.subviews.contains { shows(text, in: $0) }
    }
    awaitUI("root actions are drawn") { toolbarAction("Save As") != nil }
    click(toolbarAction("Save As")!)
    awaitUI("Save As is admitted") { panelCount == 1 }
    expect(renderer.shouldTerminate() == .terminateCancel && !renderer.windowShouldClose(host), "a pending file task keeps its owner alive")
    answer?(.OK, dest)
    answer?(.OK, dest)
    awaitUI("Save As settles with complete") { shows("File saved", in: host.contentView!) }
    let saved = log.matching("file-result")[0]
    expect(saved["fileId"] as? String == "opaque-export" && saved["instance"] as? String == "root", "export returns to the issuing screen")
    expect(saved["values"] as? [String: String] == ["body": "draft bytes"], "export result preserves the draft buffer")
    expect(saved["fileResult"] as? [String: String] == ["status": "completed"], "export sends status only")
    expect(try String(contentsOf: dest, encoding: .utf8) == "draft bytes", "Save As writes the submitted bytes")

    click(toolbarAction("Show Sheet")!)
    awaitUI("export releases its owner and the next action opens a sheet") { host.attachedSheet != nil }
    let sheetController = host.attachedSheet!.contentViewController as! MacSheetController
    sheetController.onAction?("import")
    awaitUI("Open is admitted in the sheet") { panelCount == 2 }
    answer?(.cancel, nil)
    awaitUI("the cancelled Open keeps its sheet and becomes ready again") {
        shows("File task cancelled", in: sheetController.view)
    }
    sheetController.onAction?("import")
    awaitUI("Open after cancellation is admitted") { panelCount == 3 }
    answer?(.OK, source)
    awaitUI("a rejected pick settles as failed and keeps the sheet open") {
        shows("File access failed", in: sheetController.view)
    }
    let rejected = log.matching("file-result")
    expect(rejected.count == 4 && rejected[2]["fileId"] as? String == "opaque-import-2" &&
        rejected[3]["fileId"] as? String == "opaque-import-2", "rejected pick retries only its original admission")
    expect(rejected[2]["requestId"] as? String != nil && rejected[3]["requestId"] as? String != nil &&
        rejected[2]["requestId"] as? String != rejected[3]["requestId"] as? String, "failure settlement uses a new request identity")
    expect(rejected[3]["fileResult"] as? [String: String] == ["status": "failed"], "failure settlement carries no file payload")
    sheetController.onAction?("import")
    awaitUI("Open after a rejected import is admitted") { panelCount == 4 }
    answer?(.OK, source)
    answer?(.cancel, nil)
    awaitUI("the import continuation closes its sheet") { host.attachedSheet == nil }
    let outcomes = log.matching("file-result")
    expect(outcomes.count == 5 && panelCount == 4, "duplicate callbacks and a lost acknowledgement do not repeat work")
    expect(outcomes[1]["fileId"] as? String == "opaque-import-1", "cancel resolves the first admission")
    expect(outcomes[1]["fileResult"] as? [String: String] == ["status": "cancelled"], "cancellation carries no payload")
    let imported = outcomes[4]
    expect(imported["fileId"] as? String == "opaque-import-3" && imported["instance"] as? String == "sheet", "import uses the sheet's new admission")
    let fileResult = imported["fileResult"] as! [String: Any]
    let file = fileResult["file"] as! [String: String]
    expect(file == ["name": "Import.txt", "mediaType": "text/plain", "data": Data("picked content".utf8).base64EncodedString()],
        "result contains bounded content and metadata with no path")
    host.orderOut(nil)
    renderer.stop()
}

func checkFileTransferBlocksNavigation(in dir: URL) {
    let log = FileWireLog()
    let releaseResult = DispatchSemaphore(value: 0)
    let picker = #"{"id":"definition-import","pick":{"title":"Open a note","extensions":[".txt"],"maxBytes":256}}"#
    let rootScreen = #"{"route":"/","title":"Files","text":"Ready to import.","tabs":[{"id":"files","label":"Files","route":"/"},{"id":"other","label":"Other","route":"/other"}],"activeTab":"files","actions":[{"id":"import","label":"Open","primary":true}]}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello": return #"{"version":1,"connection":"file-transfer-fixture"}"#
        case "open":
            switch input["route"] as? String {
            case "/": return #"{"version":1,"instance":"files","screen":"# + rootScreen + "}"
            case "/imported": return #"{"version":1,"instance":"imported","screen":{"route":"/imported","title":"Imported","text":"The import continuation ran."}}"#
            default: return #"{"version":1,"instance":"other","screen":{"route":"/other","title":"Other","text":"The other tab opened."}}"#
            }
        case "action": return #"{"version":1,"response":{"version":1}}"#
        case "complete":
            let request = input["requestId"] as? String
            if log.matching("action").contains(where: { $0["requestId"] as? String == request }) {
                return #"{"version":1,"fileId":"pending-import","response":{"version":1,"files":"# + picker + "}}"
            }
            expect(log.matching("file-result").contains { $0["requestId"] as? String == request }, "complete settles the blocked import")
            return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/imported"}}}"#
        case "file-result":
            expect(input["instance"] as? String == "files" && input["fileId"] as? String == "pending-import" &&
                (input["fileResult"] as? [String: Any])?["status"] as? String == "completed", "the original screen submits the pick")
            expect(releaseResult.wait(timeout: .now() + 10) == .success, "the fixture released the pending file result")
            return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    })
    var answer: MacFilePanel.Selection?
    let panel = MacFilePanel { _, _, callback in answer = callback }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Transfer fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releaseResult.signal()
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    awaitUI("the clean screen is shown") { host.toolbar?.items.contains { $0.label == "Open" } == true }
    let split = host.contentViewController as! NSSplitViewController
    let sidebar = split.splitViewItems[0].viewController as! MacSidebarController
    let tabs = (sidebar.view as! NSScrollView).documentView as! NSTableView
    let content = split.splitViewItems[1].viewController as! MacPaneController
    expect(tabs.selectedRow == 0 && content.screen?.route == "/", "the main tab owns the import")
    let open = host.toolbar!.items.first { $0.label == "Open" }!
    expect(NSApp.sendAction(open.action!, to: open.target, from: open), "dispatch Open on the clean screen")
    awaitUI("Open is admitted on the clean screen") { answer != nil }
    answer?(.OK, dir.appendingPathComponent("Import.txt"))
    awaitUI("the file result reached the backend") { log.matching("file-result").count == 1 }
    tabs.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    expect(tabs.selectedRow == 0 && content.screen?.route == "/" && host.attachedSheet == nil,
        "tab selection is reverted while the file result is pending")
    releaseResult.signal()
    awaitUI("the import continuation opens its sheet") { host.attachedSheet?.title == "Imported" }
    expect(content.screen?.route == "/" && log.matching("open").compactMap { $0["route"] as? String } == ["/", "/imported"],
        "settling the file does not replay the rejected tab switch")
}

let filesTemp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
try FileManager.default.createDirectory(at: filesTemp, withIntermediateDirectories: false)
defer { try? FileManager.default.removeItem(at: filesTemp) }
try checkFilePolicy(in: filesTemp)
if case .streamPick = try fileDefinition(#"{"id":"stream","streamPick":{"title":"Stream","maxBytes":3145728}}"#) {} else {
    expect(false, "stream picks can exceed the small-file limit")
}
if case .invalid = try fileDefinition(#"{"id":"bad","pick":{},"export":{}}"#) {} else {
    expect(false, "ambiguous requests cannot open a panel")
}
try checkFileWiring(in: filesTemp)
checkFileTransferBlocksNavigation(in: filesTemp)
`
