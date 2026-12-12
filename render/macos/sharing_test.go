package macos

// Drive the native picker delegates and AppKit controls with controlled
// provider answers and backend admissions.
const sharingChecks = `
func posixMode(of url: URL) throws -> Int {
    let attrs = try FileManager.default.attributesOfItem(atPath: url.path)
    return (attrs[.posixPermissions] as! NSNumber).intValue & 0o777
}

func stagingEntries(in root: URL) -> [String] {
    (try? FileManager.default.contentsOfDirectory(atPath: root.path)) ?? []
}

func checkShareWiring(in dir: URL) throws {
    let log = FileWireLog()
    let admitFirst = DispatchSemaphore(value: 0)
    let share = ["id": "share", "share": ["title": "Notes", "text": "Shared draft"]] as [String: Any]
    let root = #"{"route":"/","title":"Sharing","actions":[{"id":"share","label":"Share","primary":true},{"id":"sheet","label":"Open Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Note","kind":"multiline","value":""}]}}"#
    let sheet = #"{"route":"/sheet","title":"Sheet","actions":[{"id":"share","label":"Share","primary":true}]}"#
    var actionKinds: [String: String] = [:]
    var admitted = 0
    var observations: [String: String] = [:]
    var lostFirstResult = false
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { first, _ in first })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "conn"])
        case "open":
            let isRoot = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((isRoot ? root : sheet).utf8))
            return try reply(["screen": screen, "instance": isRoot ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actionKinds[request] = action
            // A raw response without admission must never show a chooser.
            return try reply(["response": ["version": 1, "service": share]])
        case "complete":
            if actionKinds[request] == "sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            }
            if actionKinds[request] == "share" {
                admitted += 1
                if admitted == 1 { expect(admitFirst.wait(timeout: .now() + 5) == .success, "release share admission") }
                return try reply(["serviceId": "admitted-\(admitted)", "response": ["version": 1, "service": share]])
            }
            expect(observations[request] != nil, "observation uses the result identity")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] {
                expect(first == wire, "the one transport retry is byte-identical")
            } else {
                observations[request] = wire
            }
            if !lostFirstResult {
                expect(input["serviceId"] as? String == "admitted-1", "the result uses Go's opaque admission")
                lostFirstResult = true
                throw MacFailure(message: "Simulated lost result acknowledgement")
            }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    var presentations: [(picker: NSSharingServicePicker, items: [Any], owner: NSWindow)] = []
    var foreground = true
    let stagingRoot = dir.appendingPathComponent("text-share-stage", isDirectory: true)
    let macShare = MacShare(stagingRoot: stagingRoot) { picker, items, anchor in
        presentations.append((picker, items, anchor.window!))
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), share: macShare,
                                      statusBarHost: FakeStatusBarHost(), isForeground: { _ in foreground })
    renderer.start(directory: dir.path, title: "Sharing Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func item(_ label: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == label } }
    func click(_ label: String) {
        let item = item(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch \(label)")
    }
    func shows(_ status: String) -> Bool {
        mediaViews(NSTextField.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == status }
    }
    func result(_ index: Int) -> [String: Any] { log.matching("service-result")[index] }
    func outcome(_ index: Int) -> [String: String] { result(index)["serviceResult"] as! [String: String] }

    awaitUI("sharing controls are mounted") { item("Share") != nil }
    expect(presentations.isEmpty, "launch does not share")
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus live draft")
    body.string = "Live draft at action"
    body.didChangeText()
    click("Share")
    awaitUI("share waits for Go admission") { log.matching("complete").count == 1 }
    expect(presentations.isEmpty, "no chooser before Go admission")
    admitFirst.signal()
    awaitUI("show the admitted chooser") { presentations.count == 1 }
    let picker = presentations[0].picker
    expect(presentations[0].owner === host, "the chooser anchors to the originating pane's window")
    expect(presentations[0].items.count == 1 && (presentations[0].items[0] as? String) == "Shared draft",
           "text-only share passes one plain-text item")
    expect(!FileManager.default.fileExists(atPath: stagingRoot.path), "text-only share creates no staging directory")
    click("Share")
    expect(log.matching("action").count == 1, "a second click cannot replace an active chooser")
    let icon = NSImage(size: NSSize(width: 16, height: 16))
    let provider = NSSharingService(title: "Fixture", image: icon, alternateImage: nil) {}
    let delegate = picker.delegate!.sharingServicePicker!(picker, delegateFor: provider)!
    provider.delegate = delegate
    picker.delegate?.sharingServicePicker?(picker, didChoose: provider)
    delegate.sharingService?(provider, willShareItems: ["Shared draft"])
    expect(provider.subject == "Notes", "the optional title goes to the chosen provider as its subject")
    expect(log.matching("service-result").isEmpty, "provider selection alone does not confirm the handoff")
    body.string = "Latest live draft"
    body.didChangeText()
    let selection = NSRange(location: 2, length: 5)
    body.setSelectedRange(selection)
    delegate.sharingService?(provider, didShareItems: ["Shared draft"])
    delegate.sharingService?(provider, didFailToShareItems: [], error: MacFailure(message: "late callback"))
    awaitUI("successful handoff settles after lost acknowledgement") { shows("Text handed to the sharing service.") }
    expect(log.matching("service-result").count == 2 && presentations.count == 1, "retry the wire result once without sharing again")
    expect(result(0)["values"] as? [String: String] == ["body": "Latest live draft"], "the result carries current draft values")
    expect(outcome(0) == ["status": "completed", "message": "Text handed to the sharing service."], "the result carries only status and handoff text")
    expect(body.string == "Latest live draft" && body.selectedRange() == selection && host.firstResponder === body,
           "handoff preserves the draft, selection and first responder")

    foreground = false
    click("Share")
    awaitUI("a background owner settles without showing the chooser") { shows(MacServiceOutcome.ownerLost.message) }
    expect(outcome(2)["status"] == "cancelled" && presentations.count == 1, "a background window cannot share")
    foreground = true
    click("Open Sheet")
    awaitUI("open the app sheet") { host.attachedSheet != nil }
    let owner = host.attachedSheet!
    let controller = owner.contentViewController as! MacSheetController
    controller.onAction?("share")
    awaitUI("show the chooser from the sheet") { presentations.count == 2 }
    let sheetPicker = presentations[1].picker
    expect(presentations[1].owner === owner, "the app sheet owns the chooser")
    let late = sheetPicker.delegate!
    host.endSheet(owner)
    awaitUI("settle owner loss before retiring the Go sheet") { log.matching("close").count == 1 }
    late.sharingServicePicker?(sheetPicker, didChoose: nil)
    expect(log.matching("service-result").count == 4 && outcome(3)["status"] == "cancelled" &&
           result(3)["instance"] as? String == "sheet", "owner loss sends one cancellation to the originating sheet")
}

func checkFileShareWiring(in dir: URL) throws {
    let log = FileWireLog()
    let firstBytes = Data("First document".utf8)
    let secondBytes = Data("Second document".utf8)
    let filesPayload: [String: Any] = [
        "id": "share-files",
        "share": [
            "title": "Export bundle",
            "text": "Summary caption",
            "files": [
                ["name": "r\u{00E9}sum\u{00E9}.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()],
                ["name": "R\u{00C9}SUM\u{00C9}.txt", "mediaType": "text/plain", "data": secondBytes.base64EncodedString()],
                ["name": "empty.dat", "mediaType": "application/octet-stream", "data": ""],
            ],
        ],
    ]
    let invalidPayload: [String: Any] = [
        "id": "share-invalid",
        "share": [
            "files": [
                ["name": "../secret.txt", "mediaType": "text/plain", "data": Data("nope".utf8).base64EncodedString()],
            ],
        ],
    ]
    let root = #"{"route":"/","title":"File Sharing","actions":[{"id":"share","label":"Share Files","primary":true},{"id":"bad","label":"Share Invalid","icon":"share"},{"id":"sheet","label":"Open Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Note","kind":"multiline","value":""}]}}"#
    let sheet = #"{"route":"/sheet","title":"Sheet","actions":[{"id":"share","label":"Share Files","primary":true}]}"#
    var actionKinds: [String: String] = [:]
    var admitted = 0
    var observations: [String: String] = [:]
    var lostFirstResult = false
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        let request = input["requestId"] as? String ?? ""
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { first, _ in first })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "conn-files"])
        case "open":
            let isRoot = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((isRoot ? root : sheet).utf8))
            return try reply(["screen": screen, "instance": isRoot ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actionKinds[request] = action
            return try reply(["response": ["version": 1]])
        case "complete":
            if actionKinds[request] == "sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            }
            if actionKinds[request] == "share" || actionKinds[request] == "bad" {
                admitted += 1
                let payload = actionKinds[request] == "bad" ? invalidPayload : filesPayload
                return try reply(["serviceId": "file-admitted-\(admitted)", "response": ["version": 1, "service": payload]])
            }
            expect(observations[request] != nil, "file share observation uses the result identity")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] {
                expect(first == wire, "file share retry is byte-identical")
            } else {
                observations[request] = wire
            }
            if !lostFirstResult {
                lostFirstResult = true
                throw MacFailure(message: "Simulated lost file share acknowledgement")
            }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    var presentations: [(picker: NSSharingServicePicker, items: [Any], owner: NSWindow)] = []
    var foreground = true
    let stagingRoot = dir.appendingPathComponent("file-share-wiring-stage", isDirectory: true)
    let macShare = MacShare(stagingRoot: stagingRoot) { picker, items, anchor in
        presentations.append((picker, items, anchor.window!))
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), share: macShare,
                                      statusBarHost: FakeStatusBarHost(), isForeground: { _ in foreground })
    renderer.start(directory: dir.path, title: "File Sharing Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func item(_ label: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == label } }
    func click(_ label: String) {
        let item = item(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch \(label)")
    }
    func shows(_ status: String) -> Bool {
        mediaViews(NSTextField.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == status }
    }
    func result(_ index: Int) -> [String: Any] { log.matching("service-result")[index] }
    func outcome(_ index: Int) -> [String: String] { result(index)["serviceResult"] as! [String: String] }

    awaitUI("file sharing controls are mounted") { item("Share Files") != nil }
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus live draft before file share")
    body.string = "Draft before file share"
    body.didChangeText()

    click("Share Files")
    awaitUI("show admitted file chooser") { presentations.count == 1 }
    let items = presentations[0].items
    expect(items.count == 4, "text plus three files passed to chooser")
    expect((items[0] as? String) == "Summary caption", "caption accompanies shared files")
    let stagedURLs = items.dropFirst().compactMap { $0 as? URL }
    expect(stagedURLs.count == 3, "each document is passed as a file URL")
    expect(stagedURLs.map(\.lastPathComponent) == ["r\u{00E9}sum\u{00E9}.txt", "R\u{00C9}SUM\u{00C9}.txt", "empty.dat"],
           "case-equivalent filenames keep their exact spelling")
    expect(try Data(contentsOf: stagedURLs[0]) == firstBytes &&
           Data(contentsOf: stagedURLs[1]) == secondBytes &&
           Data(contentsOf: stagedURLs[2]).isEmpty, "staged files hold exact payloads")
    expect(try posixMode(of: stagingRoot) == 0o700, "staging root has 0700 permissions")
    for url in stagedURLs {
        expect(try posixMode(of: url) == 0o600, "staged file has 0600 permissions")
        expect(try posixMode(of: url.deletingLastPathComponent()) == 0o700, "slot dir has 0700 permissions")
    }
    let stagedDir = stagedURLs[0].deletingLastPathComponent().deletingLastPathComponent()
    expect(try posixMode(of: stagedDir) == 0o700, "share staging dir has 0700 permissions")

    let provider = NSSharingService(title: "Fixture", image: NSImage(size: NSSize(width: 16, height: 16)), alternateImage: nil) {}
    let picker = presentations[0].picker
    let delegate = picker.delegate!.sharingServicePicker!(picker, delegateFor: provider)!
    provider.delegate = delegate
    picker.delegate?.sharingServicePicker?(picker, didChoose: provider)
    delegate.sharingService?(provider, willShareItems: items)
    expect(provider.subject == "Export bundle", "optional title sets provider subject for file shares")
    body.string = "Draft updated during file share"
    body.didChangeText()
    let selection = NSRange(location: 6, length: 7)
    body.setSelectedRange(selection)
    delegate.sharingService?(provider, didShareItems: items)
    expect(!FileManager.default.fileExists(atPath: stagedDir.path) && stagingEntries(in: stagingRoot).isEmpty,
           "staged files are removed immediately on handoff completion")
    awaitUI("file share settles after lost acknowledgement") { shows("Files handed to the sharing service.") }
    expect(log.matching("service-result").count == 2 && presentations.count == 1,
           "file share retries result once without restaging or reopening")
    expect(outcome(0) == ["status": "completed", "message": "Files handed to the sharing service."],
           "file share result reports file handoff message")
    expect(body.string == "Draft updated during file share" && body.selectedRange() == selection && host.firstResponder === body,
           "file share preserves draft, selection and first responder")

    // Invalid filename settles cleanly as failed without presenting or staging.
    click("Share Invalid")
    awaitUI("invalid file share reports failure") { log.matching("service-result").count == 3 }
    expect(outcome(2)["status"] == "failed" && presentations.count == 1 && stagingEntries(in: stagingRoot).isEmpty,
           "invalid file request never opens chooser or leaves staged files")

    // Background owner refuses file share without staging.
    foreground = false
    click("Share Files")
    awaitUI("background owner cancels file share") { log.matching("service-result").count == 4 }
    expect(outcome(3)["status"] == "cancelled" && presentations.count == 1 && stagingEntries(in: stagingRoot).isEmpty,
           "background owner never stages files")
    foreground = true

    // Sheet-owned file share removes staged files immediately on sheet dismissal.
    click("Open Sheet")
    awaitUI("open sheet for file share") { host.attachedSheet != nil }
    let sheetOwner = host.attachedSheet!
    let controller = sheetOwner.contentViewController as! MacSheetController
    controller.onAction?("share")
    awaitUI("show sheet file chooser") { presentations.count == 2 }
    let sheetURLs = presentations[1].items.compactMap { $0 as? URL }
    expect(sheetURLs.count == 3 && FileManager.default.fileExists(atPath: sheetURLs[0].path),
           "sheet file share stages files while chooser is open")
    let sheetStage = sheetURLs[0].deletingLastPathComponent().deletingLastPathComponent()
    host.endSheet(sheetOwner)
    awaitUI("sheet owner loss settles file share") { log.matching("close").count == 1 }
    expect(!FileManager.default.fileExists(atPath: sheetStage.path) && stagingEntries(in: stagingRoot).isEmpty,
           "sheet dismissal deletes staged files immediately")
    expect(log.matching("service-result").count == 5 && outcome(4)["status"] == "cancelled" &&
           result(4)["instance"] as? String == "sheet", "sheet owner loss sends one cancellation")
}

func checkShareAdapter(in dir: URL) throws {
    func request(_ json: String) throws -> MacShareRequest {
        try JSONDecoder().decode(MacShareRequest.self, from: Data(json.utf8))
    }
    func fileObject(name: String, mediaType: String = "text/plain", data: Data = Data("ok".utf8)) -> [String: Any] {
        ["name": name, "mediaType": mediaType, "data": data.base64EncodedString()]
    }
    func fileRequest(title: String? = nil, text: String? = nil, files: [[String: Any]]) throws -> MacShareRequest {
        var obj: [String: Any] = ["files": files]
        if let title { obj["title"] = title }
        if let text { obj["text"] = text }
        let encoded = try JSONSerialization.data(withJSONObject: obj)
        return try JSONDecoder().decode(MacShareRequest.self, from: encoded)
    }

    // Text bounds remain identical.
    let text = String(repeating: "é", count: 32768)
    let data = try JSONSerialization.data(withJSONObject: ["text": text, "title": String(repeating: "é", count: 100)])
    expect(try request(String(decoding: data, as: UTF8.self)).validated()?.text == text, "valid UTF-8 byte limits are inclusive")
    let oversized = try JSONSerialization.data(withJSONObject: ["text": text + "x"])
    expect(try request(String(decoding: oversized, as: UTF8.self)).validated() == nil, "64 KiB limit counts UTF-8 bytes")
    let overTitle = try JSONSerialization.data(withJSONObject: ["text": "x", "title": String(repeating: "é", count: 100) + "x"])
    expect(try request(String(decoding: overTitle, as: UTF8.self)).validated() == nil, "200-byte title limit counts UTF-8 bytes")
    expect(try request(#"{"text":"x","title":"bad\nsubject"}"#).validated() == nil, "reject subject controls")
    expect(try request(#"{"text":"x\u0000y"}"#).validated() == nil, "reject NUL in share text")
    expect(try request(#"{"text":""}"#).validated() == nil, "reject empty text without files")

    // Filename validation matches the shared cross-platform contract.
    for validName in ["summary.txt", "Plan 1.PDF", ".env", "com10.txt", "auxiliary.txt", "Caf\u{00E9}.txt",
                      String(repeating: "a", count: 196) + ".txt"] {
        expect(MacShareRequest.validFilename(validName), "accept valid filename \(validName)")
    }
    for badName in ["", ".", "..", "../a.txt", "..\\a.txt", "a/b.txt", "a\\b.txt", "C:a.txt", "a:b.txt",
                    "<a>", "a|b", "a?", "a*", "a\"b", "a\u{0000}b", "a\nb", "a\tb",
                    " leading.txt", "trailing.txt ", "trailing.", "CON", "prn.txt", "Aux .txt",
                    "nul.pdf", "conin$", "ConOut$.csv", "COM1", "lpt9.txt", "LPT\u{00B9}.dat",
                    "COM\u{00B2}.txt", "lpt\u{00B3}", String(repeating: "a", count: 197) + ".txt"] {
        expect(!MacShareRequest.validFilename(badName), "reject invalid filename \(badName.debugDescription)")
    }

    // Media type validation.
    for validType in ["text/plain", "application/pdf", "application/octet-stream",
                      "text/plain; charset=utf-8", "text/markdown; charset=\"utf-8\""] {
        expect(MacShareRequest.validMediaType(validType), "accept valid media type \(validType)")
    }
    for badType in ["", "text", "text/", "/plain", "text/plain/extra", "text /plain",
                    "text/plain; badparam", "text/plain; charset=\"unclosed",
                    "text/plain; a=1; a=2", "text/plain\n", "text/" + String(repeating: "a", count: 124)] {
        expect(!MacShareRequest.validMediaType(badType), "reject invalid media type \(badType.debugDescription)")
    }

    // File count, individual size, combined size, and base64 validation.
    let halfMiB = Data(repeating: 0x41, count: MacShareRequest.maxBytes / 2)
    let fullMiB = Data(repeating: 0x42, count: MacShareRequest.maxBytes)
    expect(try fileRequest(files: [fileObject(name: "full.bin", mediaType: "application/octet-stream", data: fullMiB)]).validated()?.files.count == 1,
           "single 1 MiB file is accepted")
    expect(try fileRequest(files: [fileObject(name: "too-big.bin", mediaType: "application/octet-stream", data: fullMiB + Data([1]))]).validated() == nil,
           "single file over 1 MiB is rejected")
    expect(try fileRequest(files: [fileObject(name: "a.bin", mediaType: "application/octet-stream", data: halfMiB),
                                   fileObject(name: "b.bin", mediaType: "application/octet-stream", data: halfMiB)]).validated()?.files.count == 2,
           "combined 1 MiB across files is accepted")
    expect(try fileRequest(files: [fileObject(name: "a.bin", mediaType: "application/octet-stream", data: halfMiB),
                                   fileObject(name: "b.bin", mediaType: "application/octet-stream", data: halfMiB),
                                   fileObject(name: "c.bin", mediaType: "application/octet-stream", data: Data([1]))]).validated() == nil,
           "combined bytes over 1 MiB are rejected")
    expect(try fileRequest(files: (0..<4).map { fileObject(name: "f\($0).txt", data: Data()) }).validated()?.files.count == 4,
           "four empty files are accepted")
    expect(try fileRequest(files: (0..<5).map { fileObject(name: "f\($0).txt", data: Data()) }).validated() == nil,
           "five files are rejected")
    expect(try request(#"{"files":[{"name":"note.txt","mediaType":"text/plain","data":"not!base64"}]}"#).validated() == nil,
           "invalid base64 is rejected")
    expect(try request(#"{"files":[{"name":"note.txt","mediaType":"text/plain","data":"aGVs bG8="}]}"#).validated() == nil,
           "base64 with whitespace is rejected")
    expect(try request(#"{"files":[{"name":"note.txt"}]}"#).validated() == nil,
           "file missing mediaType/data is rejected")
    expect(try request(#"{"files":"not-an-array"}"#).validated() == nil,
           "malformed files field is rejected")

    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 300, height: 200),
                         styleMask: .titled, backing: .buffered, defer: false)
    owner.orderFront(nil)
    defer { owner.orderOut(nil) }
    let anchor = owner.contentView!
    let stagingRoot = dir.appendingPathComponent("share-adapter-stage", isDirectory: true)
    var picker: NSSharingServicePicker?
    var presentedItems: [Any] = []
    let adapter = MacShare(timeout: 0.1, stagingRoot: stagingRoot) { shown, items, _ in
        picker = shown
        presentedItems = items
    }
    var outcomes: [MacServiceOutcome] = []
    func report(_ outcome: MacServiceOutcome) { outcomes.append(outcome) }

    // Invalid requests never present a picker or create stagingRoot.
    adapter.show(try request(#"{"text":"x","files":[{"name":"note.txt"}]}"#), on: anchor, done: report)
    adapter.show(try request(#"{"text":""}"#), on: anchor, done: report)
    adapter.show(try fileRequest(files: [fileObject(name: "../escape.txt")]), on: anchor, done: report)
    adapter.show(try fileRequest(files: [fileObject(name: "CON.txt")]), on: anchor, done: report)
    adapter.show(try fileRequest(files: (0..<5).map { fileObject(name: "n\($0).txt") }), on: anchor, done: report)
    expect(picker == nil && outcomes.map(\.status) == [.failed, .failed, .failed, .failed, .failed],
           "invalid requests never open the chooser")
    expect(!FileManager.default.fileExists(atPath: stagingRoot.path),
           "invalid requests never create a staging directory")

    // Text-only dismissal, provider cancel, provider error, and timeout still work identically.
    let validText = try request(#"{"text":"A note","files":[]}"#)
    adapter.show(validText, on: anchor, done: report)
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: nil)
    let provider = NSSharingService(title: "Fixture", image: NSImage(size: .zero), alternateImage: nil) {}
    for error in [NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError),
                  NSError(domain: "fixture", code: 1)] {
        adapter.show(validText, on: anchor, done: report)
        let delegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
        delegate.sharingService?(provider, didFailToShareItems: [], error: error)
        delegate.sharingService?(provider, didShareItems: ["A note"])
    }
    adapter.show(validText, on: anchor, done: report)
    let timedOutText = picker!.delegate!
    awaitUI("a silent text provider cannot keep the chooser busy") { outcomes.count == 9 }
    timedOutText.sharingServicePicker?(picker!, didChoose: nil)
    expect(outcomes.dropFirst(5).map(\.status) == [.cancelled, .cancelled, .failed, .failed],
           "text dismissal, provider cancellation, failure and timeout have one outcome each")
    expect(!FileManager.default.fileExists(atPath: stagingRoot.path),
           "text-only shares never touch the staging directory")

    // File-only share: completion, dismissal, provider cancel, provider error, timeout, owner loss, and busy rejection.
    let validFiles = try fileRequest(title: "Docs", files: [
        fileObject(name: "report.txt", mediaType: "text/plain", data: Data("report body".utf8)),
        fileObject(name: "report.txt", mediaType: "text/plain", data: Data("duplicate name".utf8)),
    ])
    // 1. Completion cleans up staged files.
    adapter.show(validFiles, on: anchor, done: report)
    let completionURLs = presentedItems.compactMap { $0 as? URL }
    expect(presentedItems.count == 2 && completionURLs.count == 2, "file-only share passes only file URLs")
    expect(try Data(contentsOf: completionURLs[0]) == Data("report body".utf8) &&
           Data(contentsOf: completionURLs[1]) == Data("duplicate name".utf8),
           "duplicate filenames are isolated and keep their bytes")
    // Busy rejection while first file share is active must not stage another directory.
    let activeEntries = stagingEntries(in: stagingRoot)
    adapter.show(validFiles, on: anchor, done: report)
    expect(outcomes.last?.status == .failed && stagingEntries(in: stagingRoot) == activeEntries,
           "a concurrent request fails without staging extra files")
    let completeDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    completeDelegate.sharingService?(provider, didShareItems: presentedItems)
    expect(outcomes.last?.status == .completed && outcomes.last?.message == "Files handed to the sharing service." &&
           stagingEntries(in: stagingRoot).isEmpty,
           "file completion removes staged files")

    // 2. Dismissal cleans up staged files.
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists while chooser is open")
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: nil)
    expect(outcomes.last?.status == .cancelled && stagingEntries(in: stagingRoot).isEmpty,
           "chooser dismissal removes staged files")

    // 3. Provider cancellation cleans up staged files.
    adapter.show(validFiles, on: anchor, done: report)
    let cancelDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    cancelDelegate.sharingService?(provider, didFailToShareItems: presentedItems,
                                   error: NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
    expect(outcomes.last?.status == .cancelled && stagingEntries(in: stagingRoot).isEmpty,
           "provider cancellation removes staged files")

    // 4. Provider failure cleans up staged files.
    adapter.show(validFiles, on: anchor, done: report)
    let failDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    failDelegate.sharingService?(provider, didFailToShareItems: presentedItems,
                                 error: NSError(domain: "fixture", code: 2))
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "The sharing service could not accept the files." &&
           stagingEntries(in: stagingRoot).isEmpty,
           "provider error removes staged files")

    // 5. Timeout cleans up staged files.
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists before timeout")
    let beforeTimeout = outcomes.count
    awaitUI("silent file provider times out") { outcomes.count == beforeTimeout + 1 }
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "The share handoff could not be confirmed." &&
           stagingEntries(in: stagingRoot).isEmpty,
           "timeout removes staged files")

    // 6. Owner loss after provider selection cleans up staged files and ignores late callbacks.
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists before owner loss")
    let chosenDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: provider)
    let beforeOwnerLoss = outcomes.count
    adapter.ownerLost(owner)
    chosenDelegate.sharingService?(provider, didShareItems: presentedItems)
    expect(outcomes.count == beforeOwnerLoss + 1 &&
           outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message &&
           stagingEntries(in: stagingRoot).isEmpty,
           "owner loss removes staged files and ignores late provider completion")

    // 7. Symlinked staging root fails cleanly without writing through it.
    let targetDir = dir.appendingPathComponent("symlink-target", isDirectory: true)
    try FileManager.default.createDirectory(at: targetDir, withIntermediateDirectories: true)
    let symlinkRoot = dir.appendingPathComponent("symlink-stage", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: symlinkRoot, withDestinationURL: targetDir)
    var symlinkPresented = false
    let symlinkAdapter = MacShare(timeout: 0.1, stagingRoot: symlinkRoot) { _, _, _ in symlinkPresented = true }
    var symlinkOutcome: MacServiceOutcome?
    symlinkAdapter.show(validFiles, on: anchor) { symlinkOutcome = $0 }
    expect(!symlinkPresented && symlinkOutcome?.status == .failed && stagingEntries(in: targetDir).isEmpty,
           "symlinked staging root is refused without writing files")
}
`
