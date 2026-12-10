package macos

// Drive the native picker delegates and AppKit controls with controlled
// provider answers and backend admissions.
const sharingChecks = `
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
    var presentations: [(picker: NSSharingServicePicker, owner: NSWindow)] = []
    var foreground = true
    let textShare = MacTextShare { picker, anchor in
        presentations.append((picker, anchor.window!))
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), textShare: textShare,
                                     isForeground: { _ in foreground })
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

func checkShareAdapter() throws {
    func request(_ json: String) throws -> MacShareRequest {
        try JSONDecoder().decode(MacShareRequest.self, from: Data(json.utf8))
    }
    let text = String(repeating: "é", count: 32768)
    let data = try JSONSerialization.data(withJSONObject: ["text": text, "title": String(repeating: "é", count: 100)])
    expect(try request(String(decoding: data, as: UTF8.self)).validText == text, "valid UTF-8 byte limits are inclusive")
    let oversized = try JSONSerialization.data(withJSONObject: ["text": text + "x"])
    expect(try request(String(decoding: oversized, as: UTF8.self)).validText == nil, "64 KiB limit counts UTF-8 bytes")
    expect(try request(#"{"text":"x","title":"bad\nsubject"}"#).validText == nil, "reject subject controls")
    expect(try request(#"{"text":"x\u0000y"}"#).validText == nil, "reject NUL in share text")
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 300, height: 200),
                         styleMask: .titled, backing: .buffered, defer: false)
    owner.orderFront(nil)
    defer { owner.orderOut(nil) }
    let anchor = owner.contentView!
    var picker: NSSharingServicePicker?
    let adapter = MacTextShare(timeout: 0.1) { shown, _ in picker = shown }
    var outcomes: [MacServiceOutcome.Status] = []
    func report(_ outcome: MacServiceOutcome) { outcomes.append(outcome.status) }
    adapter.show(try request(#"{"text":"x","files":[{"name":"note.txt"}]}"#), on: anchor, done: report)
    adapter.show(try request(#"{"text":""}"#), on: anchor, done: report)
    expect(picker == nil && outcomes == [.unsupported, .failed], "attachments and empty text never open the chooser")
    let valid = try request(#"{"text":"A note","files":[]}"#)
    adapter.show(valid, on: anchor, done: report)
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: nil)
    let provider = NSSharingService(title: "Fixture", image: NSImage(size: .zero), alternateImage: nil) {}
    for error in [NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError),
                  NSError(domain: "fixture", code: 1)] {
        adapter.show(valid, on: anchor, done: report)
        let delegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
        delegate.sharingService?(provider, didFailToShareItems: [], error: error)
        delegate.sharingService?(provider, didShareItems: ["A note"])
    }
    adapter.show(valid, on: anchor, done: report)
    let timedOut = picker!.delegate!
    awaitUI("a silent provider cannot keep the chooser busy") { outcomes.count == 6 }
    timedOut.sharingServicePicker?(picker!, didChoose: nil)
    expect(outcomes == [.unsupported, .failed, .cancelled, .cancelled, .failed, .failed],
           "dismissal, provider cancellation, failure and missing callbacks have one outcome each")
}
`
