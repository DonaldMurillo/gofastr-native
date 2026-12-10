package macos

// A real AppKit window owns the progress sheet. Fixture chooser answers and
// binary callbacks make cancellation and ownership changes deterministic.
const streamFileChecks = `
func checkFileStreams(in dir: URL) throws {
    let log = FileWireLog()
    let destination = dir.appendingPathComponent("Stream.bin")
    let previous = Data("keep the existing export".utf8)
    let bytes = Data((0..<((2 << 20) + 17)).map { UInt8(truncatingIfNeeded: $0) })
    let chunkSize = 32 << 10
    let interrupted = DispatchSemaphore(value: 0)
    var positions: [String: Int] = [:]
    var imported = Data()
    let streams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-open-"), "import starts on a worker with the admitted ID")
            expect(directory == dir.path && name == "Stream.bin" && mediaType == MacFileAccess.mediaType(of: destination),
                "the bridge receives the app directory and leaf metadata")
            imported = Data()
        },
        writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "import uses bounded binary chunks off the UI thread")
            imported.append(data)
            if id == "opaque-open-2" {
                log.record(["kind": "blocked", "id": id])
                expect(interrupted.wait(timeout: .now() + 5) == .success, "owner loss cancels the import worker")
            }
        },
        finishImport: { id in
            expect(id == "opaque-open-1" && imported == bytes, "the imported snapshot matches every exported byte")
        },
        readExport: { id in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-save-"), "export opens on a worker with the admitted ID")
            let offset = positions[id, default: 0]
            if offset != 0 && id != "opaque-save-1" {
                if id == "opaque-save-2" {
                    log.record(["kind": "blocked", "id": id])
                    expect(interrupted.wait(timeout: .now() + 5) == .success, "Cancel unblocks the export source")
                }
                throw CocoaError(.fileReadUnknown)
            }
            let end = min(bytes.count, offset + chunkSize)
            positions[id] = end
            return bytes.subdata(in: offset..<end)
        },
        check: { _ in },
        cancel: { id in log.record(["kind": "cancel", "id": id]); interrupted.signal() },
        release: { id in log.record(["kind": "release", "id": id]) }
    )
    let root = #"{"route":"/","title":"Streams","actions":[{"id":"save","label":"Save As","primary":true},{"id":"sheet","label":"Choose","icon":"file"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let draft = #"{"baseline":{"body":""},"values":{"body":"unsaved"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let sheet = #"{"route":"/sheet","title":"Stream Owner","actions":[{"id":"open","label":"Open","primary":true}]}"#
    let pick = #"{"id":"pick-definition","streamPick":{"title":"Open Large File","extensions":[".bin"],"maxBytes":3145728}}"#
    let save = #"{"id":"save-definition","streamExport":{"name":"Stream.bin","mediaType":"application/octet-stream"}}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: String) -> String { #"{"version":1,"# + fields + "}" }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            expect(hello?["operations"] as? [String: [String]] == ["files/v1": ["stream"]], "the binary bridge enables stream negotiation")
            return reply(#""connection":"stream-fixture""#)
        case "open":
            if input["route"] as? String == "/sheet" { return reply(#""instance":"owner","screen":"# + sheet) }
            return reply(#""instance":"root","screen":"# + root + #","editor":"# + draft)
        case "complete":
            let request = input["requestId"] as? String
            let actions = log.matching("action")
            if let action = actions.first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#) }
                let number = actions.filter { $0["action"] as? String == action }.count
                return reply(#""fileId":"opaque-\#(action)-\#(number)","response":{"version":1,"files":"# + (action == "open" ? pick : save) + "}")
            }
            let result = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = result["fileId"] as! String
            if id == "opaque-open-1" { return reply(#""response":{"version":1,"navigation":{"kind":"dismiss"}}"#) }
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id) settled"}"#)
        case "file-result":
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    }, fileStreams: streams)

    var answer: MacFilePanel.Selection?
    var chooser: NSSavePanel?
    var owner: NSWindow?
    let panel = MacFilePanel { panel, window, callback in
        chooser = panel
        owner = window
        answer = callback
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel)
    renderer.start(directory: dir.path, title: "Stream Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func click(_ label: String) {
        let item = host.toolbar!.items.first { $0.label == label }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + label)
    }
    func contains(_ view: NSView, _ text: String) -> Bool {
        if let label = view as? NSTextField, label.stringValue == text { return true }
        return view.subviews.contains { contains($0, text) }
    }
    func button(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { button(in: $0) }.first
    }
    func select(_ response: NSApplication.ModalResponse) {
        awaitUI("chooser supplied a callback") { answer != nil }
        let callback = answer!
        answer = nil
        callback(response, response == .OK ? destination : nil)
        callback(.OK, destination)
    }
    func outcome(_ id: String, _ status: String, _ instance: String) {
        let results = log.matching("file-result").filter { $0["fileId"] as? String == id }
        expect(results.count == 1 && results[0]["instance"] as? String == instance &&
            results[0]["fileResult"] as? [String: String] == ["status": status], "one path-free result for " + id)
    }
    func saveAs(_ number: Int) {
        click("Save As")
        awaitUI("Save As is admitted") { answer != nil }
        expect(owner === host && chooser?.nameFieldStringValue == "Stream.bin", "Save As belongs to the root window")
        select(.OK)
        if number == 2 {
            awaitUI("the partial export waits in its owner's copy sheet") {
                host.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-save-2" }
            }
            expect(!renderer.windowShouldClose(host) && renderer.shouldTerminate() == .terminateCancel,
                "the active copy keeps the owner busy")
            button(in: host.attachedSheet!.contentView!)!.performClick(nil)
        }
        awaitUI("Save As finishes its copy and settlement") { contains(host.contentView!, "opaque-save-\(number) settled") }
        expect(host.attachedSheet == nil, "the copy sheet has ended")
    }
    func open() -> NSWindow {
        click("Choose")
        awaitUI("the app sheet is open") { host.attachedSheet?.title == "Stream Owner" }
        let sheet = host.attachedSheet!
        (sheet.contentViewController as! MacSheetController).onAction?("open")
        awaitUI("Open is admitted") { answer != nil }
        let picker = chooser as! NSOpenPanel
        expect(owner === sheet && picker.canChooseFiles && !picker.canChooseDirectories &&
            !picker.allowsMultipleSelection && !picker.allowedContentTypes.isEmpty, "Open is single-file and belongs to its app sheet")
        return sheet
    }
    awaitUI("the root can export") { host.toolbar?.items.contains { $0.label == "Save As" } == true }
    try previous.write(to: destination)
    saveAs(1)
    expect(try Data(contentsOf: destination) == bytes, "Save As atomically replaces the old file with the full stream")
    outcome("opaque-save-1", "completed", "root")
    expect(log.matching("file-result")[0]["values"] as? [String: String] == ["body": "unsaved"], "export retains the draft")
    _ = open()
    select(.OK)
    awaitUI("a streamed import can apply continuation navigation") { host.attachedSheet == nil }
    outcome("opaque-open-1", "completed", "owner")

    try previous.write(to: destination)
    saveAs(2)
    outcome("opaque-save-2", "cancelled", "root")
    expect(try Data(contentsOf: destination) == previous, "cancelling an export leaves the previous file intact")
    saveAs(3)
    outcome("opaque-save-3", "failed", "root")
    expect(try Data(contentsOf: destination) == previous, "a source failure leaves the previous file intact")
    expect(try !FileManager.default.contentsOfDirectory(atPath: dir.path).contains { $0.hasPrefix(".gofastr-export-") },
        "no temporary export survives success, failure or cancellation")

    try bytes.write(to: destination)
    let lost = open()
    select(.OK)
    awaitUI("the nested copy sheet belongs to the app sheet") {
        lost.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-open-2" }
    }
    host.endSheet(lost)
    awaitUI("ending the owner cancels and releases the transfer") {
        log.matching("release").contains { $0["id"] as? String == "opaque-open-2" } && log.matching("close").count == 2
    }
    outcome("opaque-open-2", "cancelled", "owner")
    let remaining = open()
    select(.cancel)
    awaitUI("chooser cancellation settles on its live owner") {
        contains(remaining.contentView!, "opaque-open-3 settled")
    }
    outcome("opaque-open-3", "cancelled", "owner")
    expect(log.matching("blocked").count == 2, "a cancelled chooser never starts copying")
    host.endSheet(remaining)
}
`
