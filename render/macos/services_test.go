package macos

// The executable uses real AppKit controls and a private pasteboard. The URL
// handler and backend acknowledgements are controlled by the fixture.
const serviceChecks = `
func checkDesktopServices() throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    var targets: [URL] = []
    var acceptLink = true
    var pasteboardRequests = 0
    let services = MacDesktopServices(pasteboard: { pasteboardRequests += 1; return board }, openURL: {
        targets.append($0)
        return acceptLink
    })
    func perform(_ json: String) throws -> MacServiceOutcome {
        services.perform(try JSONDecoder().decode(MacServiceRequest.self, from: Data(json.utf8)))
    }
    func write(_ text: String) throws -> MacServiceOutcome {
        let data = try JSONSerialization.data(withJSONObject: ["clipboard": ["operation": "write", "text": text]])
        return try perform(String(decoding: data, as: UTF8.self))
    }
    func read() throws -> MacServiceOutcome { try perform(#"{"clipboard":{"operation":"read"}}"#) }
    let sample = "\u{FEFF}雪 🖇\nGöfastr"
    expect(try write(sample).status == .completed && board.data(forType: .string) == Data(sample.utf8), "native write stores exact Unicode text")
    expect(try read().wire["clipboard"] as? [String: String] == ["text": sample], "read returns private text only in the typed outcome")
    let invalid = [String(repeating: "雪", count: 22000), "x\u{0}y"]
    for text in invalid {
        let before = board.changeCount
        expect(try write(text).status == .failed && board.changeCount == before, "invalid write leaves the pasteboard untouched")
        board.clearContents()
        expect(board.setString(text, forType: .string), "seed the private pasteboard")
        let result = try read()
        expect(result.status == .failed && result.wire["clipboard"] == nil, "invalid text fails without a payload")
    }
    board.clearContents()
    expect(board.setData(Data([0xFF, 0xFE]), forType: .string), "seed invalid UTF-8")
    expect(try read().status == .failed, "malformed UTF-8 fails without replacement characters")
    let limit = String(repeating: "é", count: 32768)
    expect(try write(limit).status == .completed && read().clipboardText == limit, "64 KiB of UTF-8 round trips")
    expect(try perform(#"{"clipboard":{"text":"legacy"}}"#).status == .completed, "omitted operation writes per the Go contract")
    let nontext = NSPasteboard.PasteboardType("dev.gofastr.fixture")
    expect(board.setData(Data([42]), forType: nontext), "seed a private nontext format")
    let clear = try write("")
    expect(clear.status == .completed && clear.wire["clipboard"] == nil && board.types?.isEmpty != false, "empty write removes the past contents")
    expect(try read().status == .failed, "a cleared clipboard has no text")
    expect(board.setData(Data([42]), forType: nontext), "seed nontext only")
    expect(try read().status == .failed, "nontext contents are not converted")
    board.clearContents()
    expect(board.setString("", forType: .string), "seed empty text")
    expect(try read().wire["clipboard"] as? [String: String] == ["text": ""], "explicit empty text reads successfully")

    let before = pasteboardRequests
    for request in [#"{"clipboard":{"operation":"image"}}"#, #"{"clipboard":{"operation":"read","text":"x"}}"#,
                    #"{"clipboard":{},"openURL":{"url":"https://example.org"}}"#] {
        expect(try perform(request).status == .failed, "unsupported clipboard format or malformed request fails")
    }
    for value in ["https://example.org/a%20b?q=x%2By#section", "HTTP://[::1]:8080/", "https://example.org/café"] {
        let outcome = services.perform(MacServiceRequest(clipboard: nil, openURL: .init(url: value), share: nil))
        expect(outcome.status == .completed && outcome.wire["clipboard"] == nil, "a web handoff reports only acceptance")
    }
    expect(targets.first?.absoluteString == "https://example.org/a%20b?q=x%2By#section", "handoff preserves the web target")
    expect(targets.last?.absoluteString == "https://example.org/caf%C3%A9", "Foundation encodes an admitted Unicode path")
    acceptLink = false
    expect(services.perform(.init(clipboard: nil, openURL: .init(url: "https://example.org"), share: nil)).status == .failed, "a rejected handoff reports failure")
    for value in ["file:///tmp/fixture", "https://user@example.org", "https://example.org:0", "https://example.org:",
                  "https://example.org/a b", "https://example.org/?q=%GG", "https:///missing-host", "https://bücher.example"] {
        expect(services.perform(.init(clipboard: nil, openURL: .init(url: value), share: nil)).status == .failed, "unsafe URL stays inside the app")
    }
    expect(targets.count == 4 && pasteboardRequests == before, "unsupported and URL requests cannot access the pasteboard or hand off twice")
}

func checkServiceWiring(in dir: URL) throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    expect(board.setString("clipboard sample", forType: .string), "seed the isolated pasteboard")
    let log = FileWireLog()
    let releaseRead = DispatchSemaphore(value: 0)
    let releaseLate = DispatchSemaphore(value: 0)
    let requests: [String: [String: Any]] = [
        "read": ["id": "definition-read", "clipboard": ["operation": "read", "text": ""]],
        "late": ["id": "definition-late", "clipboard": ["text": "must never be written"]],
        "open": ["id": "definition-link", "openURL": ["url": "https://example.org/help"]],
    ]
    var actions: [String: String] = [:]
    var outcomes: [String: [String: Any]] = [:]
    var reads = 0
    var targets: [URL] = []
    let services = MacDesktopServices(pasteboard: { reads += 1; return board }, openURL: { targets.append($0); return true })
    let rootScreen = #"{"route":"/","title":"Services","actions":[{"id":"read","label":"Read Clipboard","primary":true},{"id":"sheet","label":"Show Service Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":""}]}}"#
    let sheetScreen = #"{"route":"/sheet","title":"Service Sheet","actions":[{"id":"late","label":"Late Clipboard"}],"list":{"rows":[{"id":"doc","title":"Help","trailingActions":[{"id":"open","label":"Open Link"}]}]}}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        switch kind {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            let caps = hello["capabilities"] as! [String: String]
            expect(caps["clipboard/v1"] == "available" && caps["open-url/v1"] == "available" &&
                   caps["sharing/v1"] == "available" && caps["print/v1"] == "available",
                   "AppKit advertises text clipboard, external links, sharing, and PDF printing")
            expect(hello["operations"] as? [String: [String]] == ["clipboard/v1": ["read", "write"], "open-url/v1": ["open"], "sharing/v1": ["text", "files"], "print/v1": ["pdf"]],
                   "only the supported operations are advertised")
            return try reply(["connection": "conn"])
        case "open":
            let root = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((root ? rootScreen : sheetScreen).utf8))
            return try reply(["screen": screen, "instance": root ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actions[request] = action
            // The immediate action reply contains a definition without admission.
            return try reply(["response": requests[action].map { ["version": 1, "service": $0] } ?? ["version": 1]])
        case "complete":
            if let action = actions[request] {
                if action == "sheet" {
                    return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
                }
                if action == "read" { expect(releaseRead.wait(timeout: .now() + 5) == .success, "read admission was released") }
                if action == "late" { expect(releaseLate.wait(timeout: .now() + 5) == .success, "late admission was released") }
                return try reply(["serviceId": "opaque-\(action)", "response": ["version": 1, "service": requests[action]!]])
            }
            let result = outcomes[request]!
            let announcement = result["serviceId"] as? String == "opaque-read" ? "Clipboard read settled" : "Service settled"
            return try reply(["response": ["version": 1, "announcement": announcement]])
        case "service-result":
            if input["serviceId"] as? String == "opaque-read",
               (input["values"] as? [String: String])?["body"] == "Newer live draft" {
                return try reply(["error": ["code": "validation", "message": "Correct the draft field.", "fields": ["body": "Correct this text."]]])
            }
            outcomes[request] = input
            throw MacFailure(message: "Simulated lost acknowledgement")
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services)
    renderer.start(directory: dir.path, title: "Services Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    func toolbar(_ title: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == title } }
    func click(_ title: String) {
        let item = toolbar(title)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch explicit toolbar action")
    }
    func shows(_ title: String, in view: NSView) -> Bool {
        mediaViews(NSTextField.self, in: view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == title }
    }
    awaitUI("service controls are drawn") { toolbar("Read Clipboard") != nil }
    expect(reads == 0 && targets.isEmpty, "launch performs no service")
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus the mounted editor")
    body.string = "Draft at action"
    body.didChangeText()
    click("Read Clipboard")
    awaitUI("the read waits for admission") { log.matching("complete").count == 1 }
    expect(reads == 0 && log.matching("service-result").isEmpty, "the raw action reply does not access the clipboard")
    body.string = "Newer live draft"
    body.didChangeText()
    releaseRead.signal()
    awaitUI("Go can reject current draft inputs before invoking the continuation") { shows("Correct the draft field.", in: host.contentView!) }
    let first = log.matching("service-result")[0]
    expect(first["values"] as? [String: String] == ["body": "Newer live draft"] && first["revision"] as? Int == 2,
           "result carries the live draft that changed during admission")
    body.string = "Corrected live draft"
    body.didChangeText()
    let selected = NSRange(location: 2, length: 4)
    body.setSelectedRange(selected)
    awaitUI("read settles after acknowledgement loss") { shows("Clipboard read settled", in: host.contentView!) }
    let read = log.matching("service-result")[1]
    expect(read["instance"] as? String == "root" && read["connection"] as? String == "conn" &&
           read["serviceId"] as? String == "opaque-read", "result reaches the originating instance and opaque admission")
    expect(read["values"] as? [String: String] == ["body": "Corrected live draft"] && read["revision"] as? Int == 3,
           "settlement retries with the corrected draft revision")
    let result = read["serviceResult"] as! [String: Any]
    expect(result["status"] as? String == "completed" && result["clipboard"] as? [String: String] == ["text": "clipboard sample"],
           "only the typed result carries clipboard text")
    expect(log.matching("complete").last?["requestId"] as? String == read["requestId"] as? String && reads == 1,
           "recover the result using its new request identity without repeating the read")
    expect(host.firstResponder === body && body.selectedRange() == selected && body.string == "Corrected live draft", "service preserves draft, selection and focus")

    releaseRead.signal()
    click("Read Clipboard")
    awaitUI("a replayed admission is rejected") { shows("The device service could not be confirmed.", in: host.contentView!) }
    expect(reads == 1 && log.matching("service-result").count == 2, "a replay cannot touch the clipboard again")

    click("Show Service Sheet")
    awaitUI("an explicit action opens the service sheet") { host.attachedSheet != nil }
    let sheet = host.attachedSheet!
    let controller = sheet.contentViewController as! MacSheetController
    click("Read Clipboard")
    expect(log.matching("action").count == 3, "an underlying pane cannot act while a sheet owns the window")
    let row = controller.pane.screen!.list!.rows[0]
    controller.pane.onRowAction?(row, row.rowActions[0])
    awaitUI("the sheet hands off the link and remains mounted") { shows("Service settled", in: controller.view) }
    expect(targets.map(\.absoluteString) == ["https://example.org/help"] && host.attachedSheet === sheet, "handoff keeps its sheet")
    let opened = log.matching("service-result").last!
    expect(opened["instance"] as? String == "sheet" && opened["values"] as? [String: String] == ["row": "doc"],
           "link result belongs to the sheet and original row")
    let admission = log.matching("complete").first { $0["requestId"] as? String == log.matching("action").last?["requestId"] as? String }
    expect(admission?["values"] as? [String: String] == ["row": "doc"], "completion admits the same row target")
    controller.onAction?("late")
    awaitUI("wait for admission of the late clipboard action") { log.matching("complete").count == 7 }
    host.endSheet(sheet)
    awaitUI("the issuing sheet is gone") { host.attachedSheet == nil }
    releaseLate.signal()
    awaitUI("the lost owner receives cancellation") { log.matching("service-result").count == 4 && log.matching("close").count == 1 }
    let cancelled = log.matching("service-result").last?["serviceResult"] as? [String: String]
    expect(cancelled?["status"] == "cancelled" && reads == 1 && board.string(forType: .string) == "clipboard sample",
           "a late clipboard write cannot run for a dismissed sheet")
}

func checkServiceHistoryRenewal(in dir: URL) throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    expect(board.setString("private sample", forType: .string), "seed the renewal fixture")
    let log = FileWireLog()
    let service = ["id": "copy", "clipboard": ["operation": "read"]] as [String: Any]
    let raw = #"{"route":"/","title":"Service History","actions":[{"id":"read","label":"Read Clipboard","primary":true},{"id":"save","label":"Save","icon":"compose"}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":""}]}}"#
    let screen = try JSONSerialization.jsonObject(with: Data(raw.utf8))
    var instance = ""
    var opened = 0
    var history = 0
    var reads = 0
    var outcomes = 0
    var values: [String: String] = ["body": ""]
    var actions: [String: String] = [:]
    var settlements: [String: Int] = [:]
    let services = MacDesktopServices(pasteboard: { reads += 1; return board }, openURL: { _ in false })
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as! String
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any]) throws -> String {
            String(decoding: try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { $1 }), as: UTF8.self)
        }
        func editor() -> [String: Any] {
            ["values": values, "baseline": ["body": ""], "dirty": values["body"] != "", "pending": false,
             "unknown": false, "restored": false, "draftStored": true, "canLeave": false]
        }
        switch kind {
        case "hello": return try reply(["connection": "history"])
        case "open":
            opened += 1
            instance = "form-\(opened)"
            history = 0
            return try reply(["instance": instance, "screen": screen, "editor": editor()])
        case "checkpoint":
            values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"] as! Int, "editor": editor()])
        case "action", "service-result":
            expect(input["instance"] as? String == instance, "new commands use the current instance")
            expect(history < 64, "repeated services leave room for the next action and result")
            history += 1
            if kind == "action" {
                actions[request] = input["action"] as? String
            } else {
                outcomes += 1
                settlements[request] = outcomes
            }
            return try reply([:])
        case "complete":
            if actions[request] == "read" {
                return try reply(["serviceId": "service-\(request)", "response": ["version": 1, "service": service]])
            }
            let message = settlements[request].map { "Clipboard result \($0)" } ?? "Draft saved"
            return try reply(["response": ["version": 1, "announcement": message]])
        default: return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services)
    renderer.start(directory: dir.path, title: "Service History Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func toolbar(_ title: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == title } }
    func click(_ title: String) {
        let item = toolbar(title)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch \(title)")
    }
    func shows(_ message: String) -> Bool {
        mediaViews(NSTextField.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == message }
    }
    awaitUI("history fixture shows the actions") { toolbar("Read Clipboard") != nil && toolbar("Save") != nil }
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus the editor before renewing its instance")
    body.string = "Unsaved draft"
    body.didChangeText()
    let selection = NSRange(location: 3, length: 4)
    body.setSelectedRange(selection)
    for index in 1...35 {
        click("Read Clipboard")
        awaitUI("settle clipboard action \(index)") { shows("Clipboard result \(index)") }
    }
    expect(reads == 35 && log.matching("open").count == 2, "repeated clipboard actions renew once without extra reads")
    expect(log.matching("close").first?["instance"] as? String == "form-1", "renewal closes the retired instance")
    expect(log.matching("checkpoint").first?["values"] as? [String: String] == ["body": "Unsaved draft"],
           "renewal checkpoints the live draft")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved draft",
           "renewal keeps the same editor, focus, selection, and draft")
    click("Save")
    awaitUI("save works after more than 64 history entries") { shows("Draft saved") }
    let save = log.matching("action").last!
    expect(save["instance"] as? String == "form-2" && save["values"] as? [String: String] == ["body": "Unsaved draft"],
           "Save uses the renewed instance and the current draft")
}
`
