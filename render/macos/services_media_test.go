package macos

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
    func perform(_ json: String) throws -> MacServiceOutcome { services.perform(try JSONDecoder().decode(MacServiceRequest.self, from: Data(json.utf8))) }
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
    for request in [#"{"clipboard":{"operation":"image"}}"#, #"{"clipboard":{"operation":"read","text":"x"}}"#, #"{"clipboard":{},"openURL":{"url":"https://example.org"}}"#] {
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
    let requests: [String: [String: Any]] = ["read": ["id": "definition-read", "clipboard": ["operation": "read", "text": ""]],
        "late": ["id": "definition-late", "clipboard": ["text": "must never be written"]], "open": ["id": "definition-link", "openURL": ["url": "https://example.org/help"]], ]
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
            expect(caps["clipboard/v1"] == "available" && caps["open-url/v1"] == "available" && caps["sharing/v1"] == "available" && caps["print/v1"] == "available",
                   "AppKit advertises text clipboard, external links, sharing, and PDF printing")
            expect(hello["operations"] as? [String: [String]] == ["clipboard/v1": ["read", "write", "read-image", "write-image", "read-files", "write-files"], "open-url/v1": ["open"], "sharing/v1": ["text", "files"], "print/v1": ["pdf"]],
                   "only the supported operations are advertised")
            return try reply(["connection": "conn"])
        case "open":
            let root = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((root ? rootScreen : sheetScreen).utf8))
            return try reply(["screen": screen, "instance": root ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actions[request] = action
            return try reply(["response": requests[action].map { ["version": 1, "service": $0] } ?? ["version": 1]])
        case "complete":
            if let action = actions[request] {
                if action == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
                if action == "read" { expect(releaseRead.wait(timeout: .now() + 5) == .success, "read admission was released") }
                if action == "late" { expect(releaseLate.wait(timeout: .now() + 5) == .success, "late admission was released") }
                return try reply(["serviceId": "opaque-\(action)", "response": ["version": 1, "service": requests[action]!]])
            }
            let result = outcomes[request]!
            let announcement = result["serviceId"] as? String == "opaque-read" ? "Clipboard read settled" : "Service settled"
            return try reply(["response": ["version": 1, "announcement": announcement]])
        case "service-result":
            if input["serviceId"] as? String == "opaque-read", (input["values"] as? [String: String])?["body"] == "Newer live draft" {
                return try reply(["error": ["code": "validation", "message": "Correct the draft field.", "fields": ["body": "Correct this text."]]])
            }
            outcomes[request] = input
            throw MacFailure(message: "Simulated lost acknowledgement")
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services, statusBarHost: FakeStatusBarHost())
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
    expect(first["values"] as? [String: String] == ["body": "Newer live draft"] && first["revision"] as? Int == 2, "result carries the live draft that changed during admission")
    body.string = "Corrected live draft"
    body.didChangeText()
    let selected = NSRange(location: 2, length: 4)
    body.setSelectedRange(selected)
    awaitUI("read settles after acknowledgement loss") { shows("Clipboard read settled", in: host.contentView!) }
    let read = log.matching("service-result")[1]
    expect(read["instance"] as? String == "root" && read["connection"] as? String == "conn" && read["serviceId"] as? String == "opaque-read", "result reaches the originating instance and opaque admission")
    expect(read["values"] as? [String: String] == ["body": "Corrected live draft"] && read["revision"] as? Int == 3, "settlement retries with the corrected draft revision")
    let result = read["serviceResult"] as! [String: Any]
    expect(result["status"] as? String == "completed" && result["clipboard"] as? [String: String] == ["text": "clipboard sample"], "only the typed result carries clipboard text")
    expect(log.matching("complete").last?["requestId"] as? String == read["requestId"] as? String && reads == 1, "recover the result using its new request identity without repeating the read")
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
    expect(opened["instance"] as? String == "sheet" && opened["values"] as? [String: String] == ["row": "doc"], "link result belongs to the sheet and original row")
    let admission = log.matching("complete").first { $0["requestId"] as? String == log.matching("action").last?["requestId"] as? String }
    expect(admission?["values"] as? [String: String] == ["row": "doc"], "completion admits the same row target")
    controller.onAction?("late")
    awaitUI("wait for admission of the late clipboard action") { log.matching("complete").count == 7 }
    host.endSheet(sheet)
    awaitUI("the issuing sheet is gone") { host.attachedSheet == nil }
    releaseLate.signal()
    awaitUI("the lost owner receives cancellation") { log.matching("service-result").count == 4 && log.matching("close").count == 1 }
    let cancelled = log.matching("service-result").last?["serviceResult"] as? [String: String]
    expect(cancelled?["status"] == "cancelled" && reads == 1 && board.string(forType: .string) == "clipboard sample", "a late clipboard write cannot run for a dismissed sheet")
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
        func editor() -> [String: Any] { ["values": values, "baseline": ["body": ""], "dirty": values["body"] != "", "pending": false, "unknown": false, "restored": false, "draftStored": true, "canLeave": false] }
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
            if kind == "action" { actions[request] = input["action"] as? String } else {
                outcomes += 1
                settlements[request] = outcomes
            }
            return try reply([:])
        case "complete":
            if actions[request] == "read" { return try reply(["serviceId": "service-\(request)", "response": ["version": 1, "service": service]]) }
            let message = settlements[request].map { "Clipboard result \($0)" } ?? "Draft saved"
            return try reply(["response": ["version": 1, "announcement": message]])
        default: return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services, statusBarHost: FakeStatusBarHost())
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
    expect(log.matching("checkpoint").first?["values"] as? [String: String] == ["body": "Unsaved draft"], "renewal checkpoints the live draft")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved draft", "renewal keeps the same editor, focus, selection, and draft")
    click("Save")
    awaitUI("save works after more than 64 history entries") { shows("Draft saved") }
    let save = log.matching("action").last!
    expect(save["instance"] as? String == "form-2" && save["values"] as? [String: String] == ["body": "Unsaved draft"], "Save uses the renewed instance and the current draft")
}
func makeTestBitmap(width: Int, height: Int, noisy: Bool = false) -> CGImage {
    let bytesPerRow = width * 4
    var pixels = [UInt8](repeating: 0, count: height * bytesPerRow)
    if noisy {
        var state: UInt64 = 0x1234_5678_9ABC_DEF0
        for index in stride(from: 0, to: pixels.count, by: 4) {
            state = state &* 6364136223846793005 &+ 1442695040888963407
            pixels[index] = UInt8(truncatingIfNeeded: state >> 56)
            pixels[index + 1] = UInt8(truncatingIfNeeded: state >> 48)
            pixels[index + 2] = UInt8(truncatingIfNeeded: state >> 40)
            pixels[index + 3] = 255
        }
    } else {
        for y in 0..<height {
            for x in 0..<width {
                let offset = y * bytesPerRow + x * 4
                pixels[offset] = UInt8((x * 53 + y * 17) & 0xFF)
                pixels[offset + 1] = UInt8((x * 19 + y * 83) & 0xFF)
                pixels[offset + 2] = 180
                pixels[offset + 3] = 255
            }
        }
    }
    let provider = CGDataProvider(data: Data(pixels) as CFData)!
    return CGImage(width: width, height: height, bitsPerComponent: 8,
        bitsPerPixel: 32, bytesPerRow: bytesPerRow, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
        provider: provider, decode: nil, shouldInterpolate: false, intent: .defaultIntent
    )!
}
func encodeTestImage(_ image: CGImage, type: UTType) -> Data {
    let output = NSMutableData()
    let destination = CGImageDestinationCreateWithData(output, type.identifier as CFString, 1, nil)!
    CGImageDestinationAddImage(destination, image, nil)
    expect(CGImageDestinationFinalize(destination), "encode test image as \(type.identifier)")
    return output as Data
}
func testCRC32(_ slice: ArraySlice<UInt8>) -> UInt32 {
    var crc: UInt32 = 0xFFFF_FFFF
    for byte in slice {
        var value = (crc ^ UInt32(byte)) & 0xFF
        for _ in 0..<8 {
            value = (value & 1) != 0 ? (0xEDB88320 ^ (value >> 1)) : (value >> 1)
        }
        crc = value ^ (crc >> 8)
    }
    return crc ^ 0xFFFF_FFFF
}
func corruptIDATKeepingCRC(_ png: Data) -> Data {
    var bytes = [UInt8](png)
    func uint32BE(_ index: Int) -> UInt32 {
        (UInt32(bytes[index]) << 24) | (UInt32(bytes[index + 1]) << 16) |
        (UInt32(bytes[index + 2]) << 8) | UInt32(bytes[index + 3])
    }
    var offset = 8
    while offset + 12 <= bytes.count {
        let length = Int(uint32BE(offset))
        let typeStart = offset + 4
        let dataStart = offset + 8
        let crcStart = dataStart + length
        if uint32BE(typeStart) == 0x49444154, length > 4 {
            bytes[dataStart] ^= 0xFF
            bytes[dataStart + 1] ^= 0xFF
            let crc = testCRC32(bytes[typeStart..<crcStart])
            bytes[crcStart] = UInt8((crc >> 24) & 0xFF)
            bytes[crcStart + 1] = UInt8((crc >> 16) & 0xFF)
            bytes[crcStart + 2] = UInt8((crc >> 8) & 0xFF)
            bytes[crcStart + 3] = UInt8(crc & 0xFF)
            return Data(bytes)
        }
        offset = crcStart + 4
    }
    expect(false, "PNG fixture had no IDAT chunk")
    return Data()
}
func checkClipboardImageServices() throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    var pasteboardRequests = 0
    let services = MacDesktopServices(pasteboard: { pasteboardRequests += 1; return board }, openURL: { _ in false })
    func perform(_ object: [String: Any]) throws -> MacServiceOutcome {
        let data = try JSONSerialization.data(withJSONObject: object)
        return services.perform(try JSONDecoder().decode(MacServiceRequest.self, from: data))
    }
    func writeImage(_ data: String, mediaType: String = "image/png") throws -> MacServiceOutcome { try perform(["clipboard": ["operation": "write-image", "image": ["mediaType": mediaType, "data": data]]]) }
    func readImage() throws -> MacServiceOutcome { try perform(["clipboard": ["operation": "read-image"]]) }
    let samplePNG = encodeTestImage(makeTestBitmap(width: 2, height: 3), type: .png)
    let maxSidePNG = encodeTestImage(makeTestBitmap(width: 2048, height: 1), type: .png)
    let widePNG = encodeTestImage(makeTestBitmap(width: 2049, height: 1), type: .png)
    let tallPNG = encodeTestImage(makeTestBitmap(width: 1, height: 2049), type: .png)
    let hugePNG = encodeTestImage(makeTestBitmap(width: 700, height: 700, noisy: true), type: .png)
    expect(hugePNG.count > (1 << 20), "noisy 700x700 PNG fixture exceeds 1 MiB (\(hugePNG.count) bytes)")
    let sampleTIFF = encodeTestImage(makeTestBitmap(width: 4, height: 5), type: .tiff)
    let sampleJPEG = encodeTestImage(makeTestBitmap(width: 4, height: 5), type: .jpeg)
    board.clearContents()
    let emptyRead = try readImage()
    expect(emptyRead.status == .unsupported && emptyRead.wire["clipboard"] == nil, "empty clipboard returns unsupported for read-image")
    expect(board.setString("only text", forType: .string), "seed text only")
    let textOnlyRead = try readImage()
    expect(textOnlyRead.status == .unsupported && textOnlyRead.wire["clipboard"] == nil, "text-only clipboard returns unsupported for read-image")
    board.clearContents()
    expect(board.setData(Data([1, 2, 3]), forType: NSPasteboard.PasteboardType("dev.gofastr.binary")), "seed non-image custom UTI")
    let customRead = try readImage()
    expect(customRead.status == .unsupported && customRead.wire["clipboard"] == nil, "non-image UTI returns unsupported for read-image")
    board.clearContents()
    expect(board.setData(sampleJPEG, forType: NSPasteboard.PasteboardType(UTType.jpeg.identifier)), "seed JPEG only")
    let jpegRead = try readImage()
    expect(jpegRead.status == .unsupported && jpegRead.wire["clipboard"] == nil, "JPEG-only clipboard returns unsupported for read-image")
    board.clearContents()
    expect(board.setString("file:///example.png", forType: .fileURL), "seed file URL only")
    let fileURLRead = try readImage()
    expect(fileURLRead.status == .unsupported && fileURLRead.wire["clipboard"] == nil, "file URL clipboard returns unsupported for read-image")
    let writeOK = try writeImage(samplePNG.base64EncodedString())
    expect(writeOK.status == .completed && writeOK.wire["clipboard"] == nil && board.data(forType: .png) == samplePNG, "write-image writes exact PNG bytes to public.png")
    let readOK = try readImage()
    let readImageWire = (readOK.wire["clipboard"] as? [String: Any])?["image"] as? [String: String]
    expect(readOK.status == .completed && readOK.clipboardImage?.data == samplePNG && readImageWire == ["mediaType": "image/png", "data": samplePNG.base64EncodedString()] &&
           (readOK.wire["clipboard"] as? [String: Any])?["text"] == nil, "read-image returns exact PNG bytes in typed wire shape")
    expect(try writeImage(maxSidePNG.base64EncodedString()).status == .completed, "2048x1 PNG writes cleanly")
    expect(try readImage().clipboardImage?.data == maxSidePNG, "2048x1 PNG reads back identically")
    board.clearContents()
    var paddedPNG = samplePNG
    paddedPNG.append(contentsOf: [0, 0, 7])
    expect(board.setData(paddedPNG, forType: .png), "seed padded PNG")
    expect(try readImage().clipboardImage?.data == samplePNG, "read-image trims trailing padding after IEND")
    board.clearContents()
    expect(board.setData(samplePNG, forType: .png) && board.setData(sampleTIFF, forType: .tiff), "seed both PNG and TIFF")
    expect(try readImage().clipboardImage?.data == samplePNG, "PNG is read directly when TIFF is also present")
    board.clearContents()
    expect(board.setData(sampleTIFF, forType: .tiff), "seed TIFF only")
    let tiffRead = try readImage()
    expect(tiffRead.status == .unsupported && tiffRead.wire["clipboard"] == nil, "TIFF-only pasteboard returns unsupported without decoding TIFF")
    board.clearContents()
    expect(board.setData(Data("not a tiff".utf8), forType: .tiff), "seed corrupt TIFF only")
    let corruptTIFFRead = try readImage()
    expect(corruptTIFFRead.status == .unsupported && corruptTIFFRead.wire["clipboard"] == nil, "corrupt TIFF-only pasteboard returns unsupported without decoding TIFF")
    var badCRCPNG = samplePNG
    badCRCPNG[badCRCPNG.count - 1] ^= 1
    let corruptZlibPNG = corruptIDATKeepingCRC(samplePNG)
    let truncatedPNG = samplePNG.prefix(samplePNG.count - 13)
    for invalidPNG in [hugePNG, widePNG, tallPNG, badCRCPNG, corruptZlibPNG, Data(truncatedPNG), Data("not a png".utf8), Data()] {
        board.clearContents()
        expect(board.setData(invalidPNG, forType: .png), "seed invalid PNG on pasteboard")
        let result = try readImage()
        expect(result.status == .failed && result.wire["clipboard"] == nil, "invalid/oversized read-image fails cleanly")
    }
    board.clearContents()
    expect(board.setString("sentinel text", forType: .string), "seed sentinel text")
    let sentinelChangeCount = board.changeCount
    let requestsBefore = pasteboardRequests
    let invalidWrites: [(String, String)] = [("image/jpeg", samplePNG.base64EncodedString()), ("image/png", ""), ("image/png", "not!base64=="),
        ("image/png", "AA"), ("image/png", "AB=="), ("image/png", samplePNG.base64EncodedString() + "\n"), ("image/png", Data("not an image".utf8).base64EncodedString()),
        ("image/png", Data(truncatedPNG).base64EncodedString()), ("image/png", badCRCPNG.base64EncodedString()), ("image/png", corruptZlibPNG.base64EncodedString()), ("image/png", paddedPNG.base64EncodedString()),
        ("image/png", widePNG.base64EncodedString()), ("image/png", tallPNG.base64EncodedString()), ("image/png", hugePNG.base64EncodedString()), ]
    for (mediaType, encoded) in invalidWrites {
        let outcome = try writeImage(encoded, mediaType: mediaType)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "invalid write-image fails cleanly")
        expect(board.changeCount == sentinelChangeCount && pasteboardRequests == requestsBefore && board.string(forType: .string) == "sentinel text", "invalid write-image leaves existing clipboard untouched")
    }
    let validImageObj: [String: Any] = ["mediaType": "image/png", "data": samplePNG.base64EncodedString()]
    let malformedRequests: [[String: Any]] = [["clipboard": ["operation": "write-image"]],
        ["clipboard": ["operation": "write-image", "text": "nope", "image": validImageObj]], ["clipboard": ["operation": "read-image", "text": "nope"]],
        ["clipboard": ["operation": "read-image", "image": validImageObj]], ["clipboard": ["operation": "read", "image": validImageObj]],
        ["clipboard": ["operation": "write", "text": "hi", "image": validImageObj]], ["clipboard": ["image": validImageObj]], ]
    for request in malformedRequests {
        let outcome = try perform(request)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "malformed clipboard image request fails")
        expect(board.changeCount == sentinelChangeCount && pasteboardRequests == requestsBefore && board.string(forType: .string) == "sentinel text", "malformed request never touches pasteboard")
    }
}
func checkClipboardImageWiring(in dir: URL) throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    let samplePNG = encodeTestImage(makeTestBitmap(width: 3, height: 4), type: .png)
    let sampleB64 = samplePNG.base64EncodedString()
    let log = FileWireLog()
    let releaseLate = DispatchSemaphore(value: 0)
    let requests: [String: [String: Any]] = ["write-image": ["id": "copy-img", "clipboard": ["operation": "write-image", "image": ["mediaType": "image/png", "data": sampleB64]]],
        "read-image": ["id": "read-img", "clipboard": ["operation": "read-image"]], "late-image": ["id": "late-img", "clipboard": ["operation": "write-image", "image": ["mediaType": "image/png", "data": sampleB64]]], ]
    var actions: [String: String] = [:]
    var outcomes: [String: [String: Any]] = [:]
    var droppedReadAck = false
    var pasteboardAccesses = 0
    var foreground = true
    let services = MacDesktopServices(pasteboard: { pasteboardAccesses += 1; return board }, openURL: { _ in false })
    let rootScreen = #"{"route":"/","title":"Image Clipboard","actions":[{"id":"write-image","label":"Copy Image","icon":"photo"},{"id":"read-image","label":"Read Image","primary":true},{"id":"sheet","label":"Open Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":""}]}}"#
    let sheetScreen = #"{"route":"/sheet","title":"Image Sheet","actions":[{"id":"late-image","label":"Late Copy Image"}]}"#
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
            return try reply(["connection": "img-conn"])
        case "open":
            let root = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((root ? rootScreen : sheetScreen).utf8))
            return try reply(["screen": screen, "instance": root ? "root" : "sheet"])
        case "action":
            actions[request] = input["action"] as? String
            return try reply(["response": ["version": 1]])
        case "complete":
            if let action = actions[request] {
                if action == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
                if action == "late-image" { expect(releaseLate.wait(timeout: .now() + 5) == .success, "late image admission released") }
                return try reply(["serviceId": "opaque-\(action)-\(request)", "response": ["version": 1, "service": requests[action]!]])
            }
            let result = outcomes[request]!
            let serviceResult = result["serviceResult"] as! [String: Any]
            let status = serviceResult["status"] as! String
            let label = (result["serviceId"] as? String ?? "").contains("read-image") ? "Read" : "Write"
            return try reply(["response": ["version": 1, "announcement": "\(label) settled: \(status)"]])
        case "service-result":
            outcomes[request] = input
            if (input["serviceId"] as? String ?? "").contains("read-image"), !droppedReadAck {
                droppedReadAck = true
                throw MacFailure(message: "Simulated lost image read acknowledgement")
            }
            return try reply([:])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services, isForeground: { _ in foreground })
    renderer.start(directory: dir.path, title: "Image Clipboard Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    func toolbar(_ title: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == title } }
    func click(_ title: String) {
        let item = toolbar(title)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch \(title)")
    }
    func shows(_ title: String, in view: NSView) -> Bool {
        mediaViews(NSTextField.self, in: view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == title }
    }
    awaitUI("image clipboard controls drawn") { toolbar("Copy Image") != nil && toolbar("Read Image") != nil }
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus editor")
    body.string = "Unsaved image draft"
    body.didChangeText()
    let selection = NSRange(location: 2, length: 5)
    body.setSelectedRange(selection)
    click("Copy Image")
    awaitUI("write-image settles") { shows("Write settled: completed", in: host.contentView!) }
    let writeResult = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(writeResult["status"] as? String == "completed" && writeResult["clipboard"] == nil && board.data(forType: .png) == samplePNG && pasteboardAccesses == 1, "write-image stored exact PNG and reported no payload")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved image draft", "write-image preserves draft, selection and focus")
    click("Read Image")
    awaitUI("read-image settles after lost ack") { shows("Read settled: completed", in: host.contentView!) }
    let readResult = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    let readImage = (readResult["clipboard"] as? [String: Any])?["image"] as? [String: String]
    expect(readResult["status"] as? String == "completed" && readImage == ["mediaType": "image/png", "data": sampleB64] && pasteboardAccesses == 2, "read-image returned exact PNG once across ack recovery")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved image draft", "read-image preserves draft, selection and focus")
    foreground = false
    let countBeforeBackground = board.changeCount
    click("Read Image")
    awaitUI("background read-image denied") { shows("Read settled: denied", in: host.contentView!) }
    let deniedRead = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedRead["status"] as? String == "denied" && deniedRead["clipboard"] == nil && pasteboardAccesses == 2, "background read-image denied without accessing pasteboard")
    click("Copy Image")
    awaitUI("background write-image denied") { shows("Write settled: denied", in: host.contentView!) }
    let deniedWrite = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedWrite["status"] as? String == "denied" && deniedWrite["clipboard"] == nil && pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "background write-image denied without altering pasteboard")
    foreground = true
    click("Open Sheet")
    awaitUI("sheet opens for owner-loss image test") { host.attachedSheet != nil }
    let sheet = host.attachedSheet!
    let controller = sheet.contentViewController as! MacSheetController
    let completesBefore = log.matching("complete").count
    controller.onAction?("late-image")
    awaitUI("wait for late-image admission") { log.matching("complete").count > completesBefore }
    host.endSheet(sheet)
    awaitUI("sheet dismissed") { host.attachedSheet == nil }
    let resultsBefore = log.matching("service-result").count
    releaseLate.signal()
    awaitUI("owner-loss image action cancels") { log.matching("service-result").count == resultsBefore + 1 }
    let cancelled = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(cancelled["status"] as? String == "cancelled" && cancelled["clipboard"] == nil && pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "dismissed sheet cancels late image clipboard write without touching pasteboard")
}
func checkClipboardFileServices(in dir: URL) throws {
    let fm = FileManager.default
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    let stagingRoot = dir.appendingPathComponent("clipboard-files-staging", isDirectory: true)
    var pasteboardRequests = 0
    var allowPasteboardWrite = true
    var failStageAtIndex: Int? = nil
    let services = MacDesktopServices(pasteboard: { pasteboardRequests += 1; return board }, openURL: { _ in false }, stagingRoot: stagingRoot, onStageFile: { index, _ in
            if failStageAtIndex == index { throw MacFailure(message: "simulated staging failure at \(index)") }
        }, writeFileURLs: { board, urls in
            guard allowPasteboardWrite else { return false }
            let before = board.changeCount
            return board.clearContents() != before && board.writeObjects(urls as [NSURL])
        })
    defer { services.cleanup() }
    func perform(_ object: [String: Any]) throws -> MacServiceOutcome {
        let data = try JSONSerialization.data(withJSONObject: object)
        return services.perform(try JSONDecoder().decode(MacServiceRequest.self, from: data))
    }
    func writeFiles(_ files: [[String: Any]]) throws -> MacServiceOutcome { try perform(["clipboard": ["operation": "write-files", "files": files]]) }
    func readFiles() throws -> MacServiceOutcome { try perform(["clipboard": ["operation": "read-files"]]) }
    func posixMode(_ path: String) -> mode_t {
        var st = stat()
        expect(lstat(path, &st) == 0, "lstat succeeded for \(path)")
        return st.st_mode & 0o777
    }
    board.clearContents()
    let emptyRead = try readFiles()
    expect(emptyRead.status == .unsupported && emptyRead.wire["clipboard"] == nil, "empty clipboard returns unsupported for read-files")
    expect(board.setString("only text", forType: .string), "seed text only")
    let textOnlyRead = try readFiles()
    expect(textOnlyRead.status == .unsupported && textOnlyRead.wire["clipboard"] == nil, "text-only clipboard returns unsupported for read-files")
    board.clearContents()
    let samplePNG = encodeTestImage(makeTestBitmap(width: 2, height: 2), type: .png)
    expect(board.setData(samplePNG, forType: .png), "seed PNG only")
    let pngOnlyRead = try readFiles()
    expect(pngOnlyRead.status == .unsupported && pngOnlyRead.wire["clipboard"] == nil, "image-only clipboard returns unsupported for read-files")
    board.clearContents()
    expect(board.writeObjects([NSURL(string: "https://example.org/doc.txt")!]), "seed web URL only")
    let webURLRead = try readFiles()
    expect(webURLRead.status == .unsupported && webURLRead.wire["clipboard"] == nil, "non-file URL pasteboard returns unsupported for read-files")
    board.clearContents()
    expect(board.setData(Data([1, 2, 3]), forType: NSPasteboard.PasteboardType("dev.gofastr.custom")), "seed custom UTI only")
    let customRead = try readFiles()
    expect(customRead.status == .unsupported && customRead.wire["clipboard"] == nil, "custom-UTI clipboard returns unsupported for read-files")
    let firstBytes = Data("alpha payload".utf8)
    let secondBytes = Data("beta duplicate payload".utf8)
    let thirdBytes = Data("%PDF-1.7\nbody".utf8)
    let fourthBytes = Data([0x01, 0x02, 0xFF, 0xFE])
    let writeOne = try writeFiles([["name": "solo.txt", "mediaType": #"text/plain; note="a;b""#, "data": firstBytes.base64EncodedString()], ])
    expect(writeOne.status == .completed && writeOne.wire["clipboard"] == nil, "single write-files succeeds with quoted-semicolon MIME")
    let batchOne = services.fileStaging.currentBatchDirectory!
    expect(fm.fileExists(atPath: batchOne.path), "batch one staged on disk")
    expect(posixMode(stagingRoot.path) == 0o700 && posixMode(batchOne.path) == 0o700, "staging root and batch dirs have 0700 mode")
    expect(posixMode(batchOne.appendingPathComponent("0").path) == 0o700, "slot dir has 0700 mode")
    expect(posixMode(batchOne.appendingPathComponent("0/solo.txt").path) == 0o600, "staged file has 0600 mode")
    let readOne = try readFiles()
    expect(readOne.status == .completed && readOne.clipboardFiles == [.init(name: "solo.txt", mediaType: "text/plain", data: firstBytes)], "single file round-trips with exact bytes and MIME")
    let fourFiles: [[String: Any]] = [["name": "notes.txt", "mediaType": "text/plain; charset=utf-8", "data": firstBytes.base64EncodedString()],
        ["name": "notes.txt", "mediaType": #"text/plain; note="a\"b;c"; charset=utf-8"#, "data": secondBytes.base64EncodedString()],
        ["name": "Report.pdf", "mediaType": "application/pdf", "data": thirdBytes.base64EncodedString()],
        ["name": "blob.unknownext999", "mediaType": "application/octet-stream", "data": fourthBytes.base64EncodedString()], ]
    let writeFour = try writeFiles(fourFiles)
    expect(writeFour.status == .completed && writeFour.wire["clipboard"] == nil, "four-file write-files with duplicate names succeeds")
    let batchTwo = services.fileStaging.currentBatchDirectory!
    expect(batchTwo != batchOne && !fm.fileExists(atPath: batchOne.path) && fm.fileExists(atPath: batchTwo.path), "second write-files cleans up prior batch after writeObjects succeeds")
    let readFour = try readFiles()
    expect(readFour.status == .completed, "four-file read-files succeeds")
    expect(readFour.clipboardFiles == [.init(name: "notes.txt", mediaType: "text/plain", data: firstBytes),
        .init(name: "notes.txt", mediaType: "text/plain", data: secondBytes), .init(name: "Report.pdf", mediaType: "application/pdf", data: thirdBytes),
        .init(name: "blob.unknownext999", mediaType: "application/octet-stream", data: fourthBytes), ], "duplicate filenames, exact order, distinct bytes, and MIME fallback round-trip cleanly")
    let wireClip = readFour.wire["clipboard"] as! [String: Any]
    expect(wireClip["text"] == nil && wireClip["image"] == nil, "read-files wire contains only files key")
    let wireList = wireClip["files"] as! [[String: String]]
    expect(wireList.count == 4 && wireList[0] == ["name": "notes.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()] &&
           wireList[1] == ["name": "notes.txt", "mediaType": "text/plain", "data": secondBytes.base64EncodedString()], "wire JSON shape matches device/sharing.ClipboardResult")
    allowPasteboardWrite = false
    let failedPub = try writeFiles([["name": "unpub.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()], ])
    allowPasteboardWrite = true
    expect(failedPub.status == .failed && services.fileStaging.currentBatchDirectory == batchTwo && fm.fileExists(atPath: batchTwo.path), "failed writeObjects preserves prior staged batch")
    let rootEntriesAfterFailedPub = try fm.contentsOfDirectory(atPath: stagingRoot.path)
    expect(rootEntriesAfterFailedPub == [batchTwo.lastPathComponent], "failed writeObjects leaves no orphaned staging batch")
    let changeBeforeRollback = board.changeCount
    let pbReqsBeforeRollback = pasteboardRequests
    failStageAtIndex = 1
    let partialFail = try writeFiles([["name": "ok.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()],
        ["name": "boom.txt", "mediaType": "text/plain", "data": secondBytes.base64EncodedString()], ])
    failStageAtIndex = nil
    expect(partialFail.status == .failed && board.changeCount == changeBeforeRollback && pasteboardRequests == pbReqsBeforeRollback, "partial staging failure fails without touching pasteboard")
    expect(services.fileStaging.currentBatchDirectory == batchTwo && fm.fileExists(atPath: batchTwo.path), "partial staging failure preserves prior batch")
    let rootEntriesAfterPartial = try fm.contentsOfDirectory(atPath: stagingRoot.path)
    expect(rootEntriesAfterPartial == [batchTwo.lastPathComponent], "partial staging failure rolls back partial batch cleanly")
    let halfMiB = Data(repeating: 0x41, count: 512 << 10)
    let exactMax = try writeFiles([["name": "part1.bin", "mediaType": "application/octet-stream", "data": halfMiB.base64EncodedString()],
        ["name": "part2.bin", "mediaType": "application/octet-stream", "data": halfMiB.base64EncodedString()], ])
    expect(exactMax.status == .completed, "exact 1 MiB combined write-files succeeds")
    let readExactMax = try readFiles()
    expect(readExactMax.status == .completed && readExactMax.clipboardFiles?.map(\.data.count) == [512 << 10, 512 << 10], "exact 1 MiB combined read-files succeeds")
    let changeBeforeInvalid = board.changeCount
    let reqsBeforeInvalid = pasteboardRequests
    let batchBeforeInvalid = services.fileStaging.currentBatchDirectory!
    let oneByteB64 = Data([0x01]).base64EncodedString()
    let invalidBatches: [[[String: Any]]] = [[], [["name": "a.txt", "mediaType": "text/plain", "data": oneByteB64],
            ["name": "b.txt", "mediaType": "text/plain", "data": oneByteB64], ["name": "c.txt", "mediaType": "text/plain", "data": oneByteB64],
            ["name": "d.txt", "mediaType": "text/plain", "data": oneByteB64], ["name": "e.txt", "mediaType": "text/plain", "data": oneByteB64], ], [
            ["name": "part1.bin", "mediaType": "application/octet-stream", "data": halfMiB.base64EncodedString()], ["name": "part2.bin", "mediaType": "application/octet-stream", "data": halfMiB.base64EncodedString()],
            ["name": "overflow.bin", "mediaType": "application/octet-stream", "data": oneByteB64], ],
        [["name": "empty.txt", "mediaType": "text/plain", "data": ""]], [["name": "badb64.txt", "mediaType": "text/plain", "data": "AA"]],
        [["name": "noncanon.txt", "mediaType": "text/plain", "data": "AB=="]], [["name": "spaceb64.txt", "mediaType": "text/plain", "data": oneByteB64 + "\n"]],
        [["name": "", "mediaType": "text/plain", "data": oneByteB64]], [["name": ".", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": "..", "mediaType": "text/plain", "data": oneByteB64]], [["name": "a/b.txt", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": #"a\b.txt"#, "mediaType": "text/plain", "data": oneByteB64]], [["name": "a:b.txt", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": "bad\u{0007}.txt", "mediaType": "text/plain", "data": oneByteB64]], [["name": "bad\u{0000}.txt", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": String(repeating: "a", count: 201), "mediaType": "text/plain", "data": oneByteB64]], [["name": "   ", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": "\u{00A0}", "mediaType": "text/plain", "data": oneByteB64]], [["name": "\u{2003}", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": "\u{3000}", "mediaType": "text/plain", "data": oneByteB64]], [["name": "\u{00A0}\u{2003}\u{3000}", "mediaType": "text/plain", "data": oneByteB64]],
        [["name": "badmime.txt", "mediaType": "text", "data": oneByteB64]], [["name": "badmime2.txt", "mediaType": "text/plain;", "data": oneByteB64]],
        [["name": "badmime3.txt", "mediaType": "text/plain; a=1; a=2", "data": oneByteB64]], [["name": "badmime4.txt", "mediaType": #"text/plain; note="unclosed"#, "data": oneByteB64]],
        [["name": "badmime5.txt", "mediaType": "text/plain; bad=a;b", "data": oneByteB64]], [["name": "badmime6.txt", "mediaType": "text/plain\n", "data": oneByteB64]],
        [["name": "badmime7.txt", "mediaType": "text/" + String(repeating: "a", count: 124), "data": oneByteB64]], ]
    for batch in invalidBatches {
        let outcome = try writeFiles(batch)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "invalid write-files batch fails cleanly")
        expect(board.changeCount == changeBeforeInvalid && pasteboardRequests == reqsBeforeInvalid && services.fileStaging.currentBatchDirectory == batchBeforeInvalid,
               "invalid write-files never touches pasteboard or active batch")
    }
    let validFileObj: [String: Any] = ["name": "ok.txt", "mediaType": "text/plain", "data": oneByteB64]
    let malformedRequests: [[String: Any]] = [["clipboard": ["operation": "write-files"]], ["clipboard": ["operation": "write-files", "text": "nope", "files": [validFileObj]]],
        ["clipboard": ["operation": "write-files", "image": ["mediaType": "image/png", "data": samplePNG.base64EncodedString()], "files": [validFileObj]]],
        ["clipboard": ["operation": "write-files", "files": ["not-an-object"]]], ["clipboard": ["operation": "read-files", "text": "nope"]],
        ["clipboard": ["operation": "read-files", "files": [validFileObj]]], ["clipboard": ["operation": "read", "files": [validFileObj]]],
        ["clipboard": ["operation": "write", "text": "hi", "files": [validFileObj]]], ["clipboard": ["files": [validFileObj]]], ]
    for request in malformedRequests {
        let outcome = try perform(request)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "malformed clipboard file request fails")
        expect(board.changeCount == changeBeforeInvalid && pasteboardRequests == reqsBeforeInvalid, "malformed clipboard file request never touches pasteboard")
    }
    let symlinkTarget = dir.appendingPathComponent("symlink-stage-target", isDirectory: true)
    try fm.createDirectory(at: symlinkTarget, withIntermediateDirectories: true)
    let symlinkRoot = dir.appendingPathComponent("symlink-stage-root", isDirectory: true)
    try fm.createSymbolicLink(at: symlinkRoot, withDestinationURL: symlinkTarget)
    let symlinkServices = MacDesktopServices(pasteboard: { pasteboardRequests += 1; return board }, openURL: { _ in false }, stagingRoot: symlinkRoot)
    let symlinkData = try JSONSerialization.data(withJSONObject: ["clipboard": ["operation": "write-files", "files": [validFileObj]]])
    let symlinkOutcome = symlinkServices.perform(try JSONDecoder().decode(MacServiceRequest.self, from: symlinkData))
    expect(symlinkOutcome.status == .failed && board.changeCount == changeBeforeInvalid && pasteboardRequests == reqsBeforeInvalid, "symlinked staging root fails without touching pasteboard")
    let textWrite = try perform(["clipboard": ["operation": "write", "text": "replaced"]])
    expect(textWrite.status == .completed && !fm.fileExists(atPath: batchBeforeInvalid.path), "subsequent text write cleans up prior staged clipboard files")
    expect(try writeFiles([validFileObj]).status == .completed, "stage file before explicit cleanup")
    let beforeCleanup = services.fileStaging.currentBatchDirectory!
    expect(fm.fileExists(atPath: beforeCleanup.path), "batch exists before cleanup")
    services.cleanup()
    expect(!fm.fileExists(atPath: beforeCleanup.path) && services.fileStaging.currentBatchDirectory == nil, "cleanup removes active staged batch")
    let fixtures = dir.appendingPathComponent("read-files-fixtures", isDirectory: true)
    try fm.createDirectory(at: fixtures, withIntermediateDirectories: true)
    func seedURLs(_ urls: [URL]) {
        board.clearContents()
        expect(board.writeObjects(urls as [NSURL]), "seed pasteboard with file URLs")
    }
    var fiveURLs: [URL] = []
    for i in 1...5 {
        let u = fixtures.appendingPathComponent("f\(i).txt")
        try Data("file \(i)".utf8).write(to: u)
        fiveURLs.append(u)
    }
    seedURLs(fiveURLs)
    let fiveRead = try readFiles()
    expect(fiveRead.status == .failed && fiveRead.wire["clipboard"] == nil, ">4 files rejected with failed")
    func makeFileReferenceURLString(for url: URL) -> String {
        var err: Unmanaged<CFError>?
        let cfRef = CFURLCreateFileReferenceURL(kCFAllocatorDefault, url as CFURL, &err)?.takeRetainedValue()
        expect(cfRef != nil, "CFURLCreateFileReferenceURL succeeded for \(url.path)")
        let raw = CFURLGetString(cfRef!) as String
        expect(raw.hasPrefix("file:///.file/id="), "CFURLCreateFileReferenceURL returned genuine file-reference URL: \(raw)")
        expect((cfRef! as NSURL).isFileReferenceURL(), "file-reference NSURL reports isFileReferenceURL() == true")
        return raw
    }
    let refRaw = makeFileReferenceURLString(for: fiveURLs[0])
    board.clearContents()
    expect(board.setString(refRaw, forType: .fileURL), "seed genuine file-reference URL")
    expect(board.string(forType: .fileURL)?.hasPrefix("file:///.file/id=") == true, "pasteboard retains genuine file:///.file/id= string")
    let refRead = try readFiles()
    expect(refRead.status == .completed && refRead.clipboardFiles == [.init(name: "f1.txt", mediaType: "text/plain", data: Data("file 1".utf8))], "genuine Finder file-reference URL reads cleanly")
    let refSymFile = fixtures.appendingPathComponent("ref-link.txt")
    try fm.createSymbolicLink(at: refSymFile, withDestinationURL: fiveURLs[0])
    let refSymRaw = makeFileReferenceURLString(for: refSymFile)
    board.clearContents()
    expect(board.setString(refSymRaw, forType: .fileURL), "seed symlink file-reference URL")
    let refSymRead = try readFiles()
    expect(refSymRead.status == .failed && refSymRead.wire["clipboard"] == nil, "symlink file-reference URL rejected with failed")
    let refDeletedFile = fixtures.appendingPathComponent("ref-deleted.txt")
    try Data("ephemeral".utf8).write(to: refDeletedFile)
    let refDeletedRaw = makeFileReferenceURLString(for: refDeletedFile)
    try fm.removeItem(at: refDeletedFile)
    board.clearContents()
    expect(board.setString(refDeletedRaw, forType: .fileURL), "seed deleted file-reference URL")
    let refDeletedRead = try readFiles()
    expect(refDeletedRead.status == .failed && refDeletedRead.wire["clipboard"] == nil, "deleted file-reference URL rejected with failed")
    let overSingle = fixtures.appendingPathComponent("over.bin")
    try Data(repeating: 0x42, count: (1 << 20) + 1).write(to: overSingle)
    seedURLs([overSingle])
    expect(try readFiles().status == .failed, "single file > 1 MiB rejected with failed")
    let halfA = fixtures.appendingPathComponent("halfA.bin")
    let halfB = fixtures.appendingPathComponent("halfB.bin")
    try halfMiB.write(to: halfA)
    try (halfMiB + Data([0x01])).write(to: halfB)
    seedURLs([halfA, halfB])
    expect(try readFiles().status == .failed, "combined > 1 MiB rejected with failed")
    let emptyFile = fixtures.appendingPathComponent("zero.txt")
    try Data().write(to: emptyFile)
    seedURLs([emptyFile])
    expect(try readFiles().status == .failed, "0-byte file rejected with failed")
    let subDir = fixtures.appendingPathComponent("folder", isDirectory: true)
    try fm.createDirectory(at: subDir, withIntermediateDirectories: true)
    seedURLs([subDir])
    expect(try readFiles().status == .failed, "directory rejected with failed")
    let symFile = fixtures.appendingPathComponent("link.txt")
    try fm.createSymbolicLink(at: symFile, withDestinationURL: fiveURLs[0])
    seedURLs([symFile])
    expect(try readFiles().status == .failed, "symlink rejected with failed")
    let fifoURL = fixtures.appendingPathComponent("pipe.fifo")
    expect(mkfifo(fifoURL.path, 0o600) == 0, "create FIFO fixture")
    seedURLs([fifoURL])
    expect(try readFiles().status == .failed, "FIFO rejected immediately without hanging")
    let realDir = fixtures.appendingPathComponent("real-dir", isDirectory: true)
    let nestedRealDir = realDir.appendingPathComponent("nested", isDirectory: true)
    try fm.createDirectory(at: nestedRealDir, withIntermediateDirectories: true)
    let secretFile = realDir.appendingPathComponent("secret.txt")
    let deepSecretFile = nestedRealDir.appendingPathComponent("deep.txt")
    try Data("secret payload".utf8).write(to: secretFile)
    try Data("deep secret payload".utf8).write(to: deepSecretFile)
    let symDir = fixtures.appendingPathComponent("symlink-dir", isDirectory: true)
    try fm.createSymbolicLink(at: symDir, withDestinationURL: realDir)
    seedURLs([symDir.appendingPathComponent("secret.txt")])
    let symDirRead = try readFiles()
    expect(symDirRead.status == .failed && symDirRead.wire["clipboard"] == nil, "intermediate directory symlink rejected with failed")
    seedURLs([symDir.appendingPathComponent("nested/deep.txt")])
    let nestedSymDirRead = try readFiles()
    expect(nestedSymDirRead.status == .failed && nestedSymDirRead.wire["clipboard"] == nil, "nested intermediate directory symlink rejected with failed")
    let tmpFilename = "gofastr-clip-tmp-\(UUID().uuidString).txt"
    let tmpFilePath = "/tmp/" + tmpFilename
    let tmpPayload = Data("tmp system symlink payload".utf8)
    try tmpPayload.write(to: URL(fileURLWithPath: tmpFilePath))
    defer { try? fm.removeItem(atPath: tmpFilePath) }
    board.clearContents()
    expect(board.setString("file://" + tmpFilePath, forType: .fileURL), "seed /tmp file URL")
    let tmpRead = try readFiles()
    expect(tmpRead.status == .completed && tmpRead.clipboardFiles == [.init(name: tmpFilename, mediaType: "text/plain", data: tmpPayload)], "legitimate file under /tmp/... is accepted")
    let tempDirFilename = "gofastr-clip-tempdir-\(UUID().uuidString).txt"
    let tempDirURL = fm.temporaryDirectory.appendingPathComponent(tempDirFilename, isDirectory: false)
    let tempDirPayload = Data("temporaryDirectory payload".utf8)
    try tempDirPayload.write(to: tempDirURL)
    defer { try? fm.removeItem(at: tempDirURL) }
    seedURLs([tempDirURL])
    let tempDirRead = try readFiles()
    expect(tempDirRead.status == .completed && tempDirRead.clipboardFiles == [.init(name: tempDirFilename, mediaType: "text/plain", data: tempDirPayload)], "legitimate file under temporaryDirectory is accepted")
    board.clearContents()
    expect(board.setString("file://localhost" + fiveURLs[0].path, forType: .fileURL), "seed file://localhost URL")
    let localhostRead = try readFiles()
    expect(localhostRead.status == .completed && localhostRead.clipboardFiles == [.init(name: "f1.txt", mediaType: "text/plain", data: Data("file 1".utf8))], "canonical file://localhost URL is accepted")
    let validFilePath = fiveURLs[0].path
    let validDirPath = fixtures.path
    let validDirName = fixtures.lastPathComponent
    for badURL in ["https://example.org/doc.txt", "file://remote.example/share/doc.txt", "not a url",
        "file:" + validFilePath, "file://user@localhost" + validFilePath, "file://user:pass@localhost" + validFilePath, "file://localhost:8080" + validFilePath,
        "file://localhost:" + validFilePath, "file://" + validFilePath + "?foo=bar", "file://" + validFilePath + "?", "file://" + validFilePath + "#frag",
        "file://" + validFilePath + "#", "file://" + validDirPath + "/../" + validDirName + "/f1.txt", "file://" + validDirPath + "/./f1.txt", "file://" + validDirPath + "/%2e%2e/" + validDirName + "/f1.txt",
        "file://" + validDirPath + "/%2e/f1.txt", "file://" + validDirPath + "//f1.txt", "file://" + validFilePath + "/", ] {
        board.clearContents()
        expect(board.setString(badURL, forType: .fileURL), "seed bad fileURL \(badURL)")
        let badRead = try readFiles()
        expect(badRead.status == .failed && badRead.wire["clipboard"] == nil, "non-local/non-canonical file URL \(badURL) rejected with failed")
    }
    board.clearContents()
    let fileItem = NSPasteboardItem()
    fileItem.setString(fiveURLs[0].absoluteString, forType: .fileURL)
    let textItem = NSPasteboardItem()
    textItem.setString("stray text", forType: .string)
    expect(board.writeObjects([fileItem, textItem]), "seed mixed pasteboard")
    expect(try readFiles().status == .failed, "mixed file and text pasteboard rejected with failed")
    let nbspURL = fixtures.appendingPathComponent("\u{00A0}\u{2003}")
    let ideoURL = fixtures.appendingPathComponent("\u{3000}")
    try Data("nbsp".utf8).write(to: nbspURL)
    try Data("ideo".utf8).write(to: ideoURL)
    seedURLs([nbspURL, ideoURL])
    let wsRead = try readFiles()
    expect(wsRead.status == .completed && wsRead.clipboardFiles == [.init(name: "file-1", mediaType: "application/octet-stream", data: Data("nbsp".utf8)),
        .init(name: "file-2", mediaType: "application/octet-stream", data: Data("ideo".utf8)), ], "Unicode-whitespace-only filenames fall back to file-1 and file-2")
    let combiningName = "\u{0301}leading-combining.txt"
    let bareCombiningName = "\u{0308}"
    let unicodeWrite = try writeFiles([["name": "caf\u{00E9}.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()],
        ["name": combiningName, "mediaType": "text/plain", "data": secondBytes.base64EncodedString()], ["name": bareCombiningName, "mediaType": "application/octet-stream", "data": fourthBytes.base64EncodedString()], ])
    expect(unicodeWrite.status == .completed, "Unicode and leading combining-mark write-files succeeds")
    let unicodeRead = try readFiles()
    expect(unicodeRead.status == .completed && unicodeRead.clipboardFiles == [.init(name: "caf\u{00E9}.txt", mediaType: "text/plain", data: firstBytes),
        .init(name: combiningName, mediaType: "text/plain", data: secondBytes), .init(name: bareCombiningName, mediaType: "application/octet-stream", data: fourthBytes),
    ], "Unicode and leading combining-mark filenames round-trip cleanly")
    if geteuid() != 0 {
        let lockedURL = fixtures.appendingPathComponent("locked.txt")
        try Data("secret".utf8).write(to: lockedURL)
        expect(chmod(lockedURL.path, 0o000) == 0, "remove read permissions on locked.txt")
        defer { _ = chmod(lockedURL.path, 0o600) }
        seedURLs([lockedURL])
        let lockedRead = try readFiles()
        expect(lockedRead.status == .denied && lockedRead.wire["clipboard"] == nil, "unreadable regular file returns denied without payload")
    }
}
func checkClipboardFileWiring(in dir: URL, resultFile: URL) throws {
    let fm = FileManager.default
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    let stagingRoot = dir.appendingPathComponent("wiring-clipboard-staging", isDirectory: true)
    let alphaBytes = Data("alpha doc".utf8)
    let betaBytes = Data("beta doc".utf8)
    let combiningName = "\u{0301}leading-combining.txt"
    let combiningBytes = Data("combining doc".utf8)
    let log = FileWireLog()
    let releaseLate = DispatchSemaphore(value: 0)
    let requests: [String: [String: Any]] = ["write-files": ["id": "copy-files", "clipboard": ["operation": "write-files", "files": [
                ["name": "note.txt", "mediaType": "text/plain", "data": alphaBytes.base64EncodedString()], ["name": "note.txt", "mediaType": #"text/plain; note="a;b""#, "data": betaBytes.base64EncodedString()],
                ["name": combiningName, "mediaType": "text/plain", "data": combiningBytes.base64EncodedString()], ], ]], "read-files": ["id": "read-files", "clipboard": ["operation": "read-files"]],
        "late-files": ["id": "late-files", "clipboard": ["operation": "write-files", "files": [["name": "late.txt", "mediaType": "text/plain", "data": alphaBytes.base64EncodedString()]], ]], ]
    var actions: [String: String] = [:]
    var outcomes: [String: [String: Any]] = [:]
    var droppedReadAck = false
    var pasteboardAccesses = 0
    var foreground = true
    let services = MacDesktopServices(pasteboard: { pasteboardAccesses += 1; return board }, openURL: { _ in false }, stagingRoot: stagingRoot)
    let rootScreen = #"{"route":"/","title":"File Clipboard","actions":[{"id":"write-files","label":"Copy Files","icon":"file"},{"id":"read-files","label":"Read Files","primary":true},{"id":"sheet","label":"Open Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":""}]}}"#
    let sheetScreen = #"{"route":"/sheet","title":"Files Sheet","actions":[{"id":"late-files","label":"Late Copy Files"}]}"#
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
            return try reply(["connection": "files-conn"])
        case "open":
            let root = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((root ? rootScreen : sheetScreen).utf8))
            return try reply(["screen": screen, "instance": root ? "root" : "sheet"])
        case "action":
            actions[request] = input["action"] as? String
            return try reply(["response": ["version": 1]])
        case "complete":
            if let action = actions[request] {
                if action == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
                if action == "late-files" { expect(releaseLate.wait(timeout: .now() + 5) == .success, "late files admission released") }
                return try reply(["serviceId": "opaque-\(action)-\(request)", "response": ["version": 1, "service": requests[action]!]])
            }
            let result = outcomes[request]!
            let serviceResult = result["serviceResult"] as! [String: Any]
            let status = serviceResult["status"] as! String
            let label = (result["serviceId"] as? String ?? "").contains("read-files") ? "Read" : "Write"
            return try reply(["response": ["version": 1, "announcement": "\(label) files settled: \(status)"]])
        case "service-result":
            outcomes[request] = input
            if (input["serviceId"] as? String ?? "").contains("read-files"), !droppedReadAck {
                droppedReadAck = true
                throw MacFailure(message: "Simulated lost file read acknowledgement")
            }
            return try reply([:])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services, isForeground: { _ in foreground })
    renderer.start(directory: dir.path, title: "File Clipboard Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    var stopped = false
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        if !stopped { renderer.stop() }
    }
    func toolbar(_ title: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == title } }
    func click(_ title: String) {
        let item = toolbar(title)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch \(title)")
    }
    func shows(_ title: String, in view: NSView) -> Bool {
        mediaViews(NSTextField.self, in: view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == title }
    }
    awaitUI("file clipboard controls drawn") { toolbar("Copy Files") != nil && toolbar("Read Files") != nil }
    expect(pasteboardAccesses == 0, "launch never touches pasteboard")
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus editor")
    body.string = "Unsaved files draft"
    body.didChangeText()
    let selection = NSRange(location: 3, length: 5)
    body.setSelectedRange(selection)
    click("Copy Files")
    awaitUI("write-files settles") { shows("Write files settled: completed", in: host.contentView!) }
    let writeResult = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    let stagedBatch = services.fileStaging.currentBatchDirectory!
    expect(writeResult["status"] as? String == "completed" && writeResult["clipboard"] == nil && fm.fileExists(atPath: stagedBatch.path) && pasteboardAccesses == 1, "write-files staged batch and reported no payload")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved files draft", "write-files preserves draft, selection and focus")
    click("Read Files")
    awaitUI("read-files settles after lost ack") { shows("Read files settled: completed", in: host.contentView!) }
    let readCommand = log.matching("service-result").last!
    try JSONSerialization.data(withJSONObject: readCommand).write(to: resultFile)
    let readResult = readCommand["serviceResult"] as! [String: Any]
    let readDocs = (readResult["clipboard"] as? [String: Any])?["files"] as? [[String: String]]
    expect(readResult["status"] as? String == "completed" && readDocs == [
               ["name": "note.txt", "mediaType": "text/plain", "data": alphaBytes.base64EncodedString()], ["name": "note.txt", "mediaType": "text/plain", "data": betaBytes.base64EncodedString()],
               ["name": combiningName, "mediaType": "text/plain", "data": combiningBytes.base64EncodedString()], ] && pasteboardAccesses == 2,
           "read-files returned exact duplicate-name and leading-combining batch once across ack recovery")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved files draft", "read-files preserves draft, selection and focus")
    foreground = false
    let countBeforeBackground = board.changeCount
    click("Read Files")
    awaitUI("background read-files denied") { shows("Read files settled: denied", in: host.contentView!) }
    let deniedRead = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedRead["status"] as? String == "denied" && deniedRead["clipboard"] == nil && pasteboardAccesses == 2, "background read-files denied without touching pasteboard")
    click("Copy Files")
    awaitUI("background write-files denied") { shows("Write files settled: denied", in: host.contentView!) }
    let deniedWrite = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedWrite["status"] as? String == "denied" && deniedWrite["clipboard"] == nil && pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "background write-files denied without altering pasteboard")
    foreground = true
    click("Open Sheet")
    awaitUI("sheet opens for owner-loss files test") { host.attachedSheet != nil }
    let sheet = host.attachedSheet!
    let controller = sheet.contentViewController as! MacSheetController
    let completesBefore = log.matching("complete").count
    controller.onAction?("late-files")
    awaitUI("wait for late-files admission") { log.matching("complete").count > completesBefore }
    host.endSheet(sheet)
    awaitUI("sheet dismissed") { host.attachedSheet == nil }
    let resultsBefore = log.matching("service-result").count
    releaseLate.signal()
    awaitUI("owner-loss files action cancels") { log.matching("service-result").count == resultsBefore + 1 }
    let cancelled = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(cancelled["status"] as? String == "cancelled" && cancelled["clipboard"] == nil && pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "dismissed sheet cancels late write-files without touching pasteboard")
    host.orderOut(nil)
    renderer.stop()
    stopped = true
    expect(!fm.fileExists(atPath: stagedBatch.path) && services.fileStaging.currentBatchDirectory == nil, "renderer stop() cleans up staged clipboard files")
}
func checkClipboardFilesLegacyHelloDowngrade(in dir: URL) throws {
    let streams = GofastrMacFileStreams(chunkSize: 32 << 10,
        beginImport: { _, _, _, _ in }, writeImport: { _, _ in }, finishImport: { _ in }, readExport: { _ in Data() }, check: { _ in }, cancel: { _ in }, release: { _ in })
    let rootScreen = #"{"route":"/","title":"Legacy Clipboard","text":"Ready."}"#
    for mode in ["strip-file-ops", "strip-write-only", "strip-files-then-images", "combined-with-drop-and-secondary"] {
        let log = FileWireLog()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input)
            switch input["kind"] as? String {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                let ops = hello["operations"] as! [String: [String]]
                let clipOps = ops["clipboard/v1"] ?? []
                let fileOps = ops["files/v1"] ?? []
                switch mode {
                case "strip-file-ops":
                    if clipOps.contains("read-files") || clipOps.contains("write-files") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"clipboard/v1\""}}"# }
                    expect(clipOps == ["read", "write", "read-image", "write-image"], "selective downgrade preserves text and image clipboard ops")
                    expect(fileOps == ["stream", "drop", "bookmarks"] && ops["sharing/v1"] == ["text", "files"] && ops["open-url/v1"] == ["open"] && ops["print/v1"] == ["pdf"] &&
                           caps["secondary-windows/v1"] == "available", "selective clipboard downgrade preserves all other operations and capabilities")
                case "strip-write-only":
                    if clipOps.contains("write-files") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation \"write-files\" for capability \"clipboard/v1\""}}"# }
                    expect(clipOps == ["read", "write", "read-image", "write-image", "read-files"], "named write-files rejection strips only write-files")
                case "strip-files-then-images":
                    if clipOps.contains("read-files") || clipOps.contains("write-files") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"clipboard/v1\""}}"# }
                    if clipOps.contains("read-image") || clipOps.contains("write-image") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operations for capability \"clipboard/v1\""}}"# }
                    expect(clipOps == ["read", "write"], "stepwise downgrade preserves text clipboard ops")
                case "combined-with-drop-and-secondary":
                    if caps["secondary-windows/v1"] != nil { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"secondary-windows/v1\""}}"# }
                    if clipOps.contains("read-files") || clipOps.contains("write-files") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"clipboard/v1\""}}"# }
                    if fileOps.contains("drop") { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}"# }
                    expect(clipOps == ["read", "write", "read-image", "write-image"] && fileOps == ["stream"] && caps["secondary-windows/v1"] == nil, "combined legacy downgrade keeps all prior downgrades intact")
                default:
                    expect(false, "unexpected downgrade mode")
                }
                return #"{"version":1,"connection":"legacy-clip-conn"}"#
            case "open":
                return #"{"version":1,"instance":"legacy-clip-1","screen":"# + rootScreen + "}"
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        let renderer = GofastrMacRenderer(backend: backend)
        renderer.start(directory: dir.path, title: "Legacy Clipboard " + mode)
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let contentPane = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("legacy clipboard root opened for " + mode) { contentPane.screen?.route == "/" }
        let expectedHellos: Int
        switch mode {
        case "strip-file-ops", "strip-write-only": expectedHellos = 2
        case "strip-files-then-images": expectedHellos = 3
        case "combined-with-drop-and-secondary": expectedHellos = 5
        default: expectedHellos = 0
        }
        expect(log.matching("hello").count == expectedHellos, "hello retry count for " + mode)
    }
}
`

const sharingChecks = `
func posixMode(of url: URL) throws -> Int {
    let attrs = try FileManager.default.attributesOfItem(atPath: url.path)
    return (attrs[.posixPermissions] as! NSNumber).intValue & 0o777
}
func stagingEntries(in root: URL) -> [String] { (try? FileManager.default.contentsOfDirectory(atPath: root.path)) ?? [] }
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
            return try reply(["response": ["version": 1, "service": share]])
        case "complete":
            if actionKinds[request] == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
            if actionKinds[request] == "share" {
                admitted += 1
                if admitted == 1 { expect(admitFirst.wait(timeout: .now() + 5) == .success, "release share admission") }
                return try reply(["serviceId": "admitted-\(admitted)", "response": ["version": 1, "service": share]])
            }
            expect(observations[request] != nil, "observation uses the result identity")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] { expect(first == wire, "the one transport retry is byte-identical") } else { observations[request] = wire }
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
    let macShare = MacShare(stagingRoot: stagingRoot) { picker, items, anchor in presentations.append((picker, items, anchor.window!)) }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), share: macShare, statusBarHost: FakeStatusBarHost(), isForeground: { _ in foreground })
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
    expect(presentations[0].items.count == 1 && (presentations[0].items[0] as? String) == "Shared draft", "text-only share passes one plain-text item")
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
    expect(body.string == "Latest live draft" && body.selectedRange() == selection && host.firstResponder === body, "handoff preserves the draft, selection and first responder")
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
    expect(log.matching("service-result").count == 4 && outcome(3)["status"] == "cancelled" && result(3)["instance"] as? String == "sheet", "owner loss sends one cancellation to the originating sheet")
}
func checkFileShareWiring(in dir: URL) throws {
    let log = FileWireLog()
    let firstBytes = Data("First document".utf8)
    let secondBytes = Data("Second document".utf8)
    let filesPayload: [String: Any] = ["id": "share-files", "share": ["title": "Export bundle",
            "text": "Summary caption", "files": [["name": "r\u{00E9}sum\u{00E9}.txt", "mediaType": "text/plain", "data": firstBytes.base64EncodedString()],
                ["name": "R\u{00C9}SUM\u{00C9}.txt", "mediaType": "text/plain", "data": secondBytes.base64EncodedString()], ["name": "empty.dat", "mediaType": "application/octet-stream", "data": ""], ], ], ]
    let invalidPayload: [String: Any] = ["id": "share-invalid", "share": ["files": [["name": "../secret.txt", "mediaType": "text/plain", "data": Data("nope".utf8).base64EncodedString()], ], ], ]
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
            if actionKinds[request] == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
            if actionKinds[request] == "share" || actionKinds[request] == "bad" {
                admitted += 1
                let payload = actionKinds[request] == "bad" ? invalidPayload : filesPayload
                return try reply(["serviceId": "file-admitted-\(admitted)", "response": ["version": 1, "service": payload]])
            }
            expect(observations[request] != nil, "file share observation uses the result identity")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] { expect(first == wire, "file share retry is byte-identical") } else { observations[request] = wire }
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
    let macShare = MacShare(stagingRoot: stagingRoot) { picker, items, anchor in presentations.append((picker, items, anchor.window!)) }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), share: macShare, statusBarHost: FakeStatusBarHost(), isForeground: { _ in foreground })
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
    expect(stagedURLs.map(\.lastPathComponent) == ["r\u{00E9}sum\u{00E9}.txt", "R\u{00C9}SUM\u{00C9}.txt", "empty.dat"], "case-equivalent filenames keep their exact spelling")
    expect(try Data(contentsOf: stagedURLs[0]) == firstBytes && Data(contentsOf: stagedURLs[1]) == secondBytes && Data(contentsOf: stagedURLs[2]).isEmpty, "staged files hold exact payloads")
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
    expect(!FileManager.default.fileExists(atPath: stagedDir.path) && stagingEntries(in: stagingRoot).isEmpty, "staged files are removed immediately on handoff completion")
    awaitUI("file share settles after lost acknowledgement") { shows("Files handed to the sharing service.") }
    expect(log.matching("service-result").count == 2 && presentations.count == 1, "file share retries result once without restaging or reopening")
    expect(outcome(0) == ["status": "completed", "message": "Files handed to the sharing service."], "file share result reports file handoff message")
    expect(body.string == "Draft updated during file share" && body.selectedRange() == selection && host.firstResponder === body, "file share preserves draft, selection and first responder")
    click("Share Invalid")
    awaitUI("invalid file share reports failure") { log.matching("service-result").count == 3 }
    expect(outcome(2)["status"] == "failed" && presentations.count == 1 && stagingEntries(in: stagingRoot).isEmpty, "invalid file request never opens chooser or leaves staged files")
    foreground = false
    click("Share Files")
    awaitUI("background owner cancels file share") { log.matching("service-result").count == 4 }
    expect(outcome(3)["status"] == "cancelled" && presentations.count == 1 && stagingEntries(in: stagingRoot).isEmpty, "background owner never stages files")
    foreground = true
    click("Open Sheet")
    awaitUI("open sheet for file share") { host.attachedSheet != nil }
    let sheetOwner = host.attachedSheet!
    let controller = sheetOwner.contentViewController as! MacSheetController
    controller.onAction?("share")
    awaitUI("show sheet file chooser") { presentations.count == 2 }
    let sheetURLs = presentations[1].items.compactMap { $0 as? URL }
    expect(sheetURLs.count == 3 && FileManager.default.fileExists(atPath: sheetURLs[0].path), "sheet file share stages files while chooser is open")
    let sheetStage = sheetURLs[0].deletingLastPathComponent().deletingLastPathComponent()
    host.endSheet(sheetOwner)
    awaitUI("sheet owner loss settles file share") { log.matching("close").count == 1 }
    expect(!FileManager.default.fileExists(atPath: sheetStage.path) && stagingEntries(in: stagingRoot).isEmpty, "sheet dismissal deletes staged files immediately")
    expect(log.matching("service-result").count == 5 && outcome(4)["status"] == "cancelled" && result(4)["instance"] as? String == "sheet", "sheet owner loss sends one cancellation")
}
func checkShareAdapter(in dir: URL) throws {
    func request(_ json: String) throws -> MacShareRequest { try JSONDecoder().decode(MacShareRequest.self, from: Data(json.utf8)) }
    func fileObject(name: String, mediaType: String = "text/plain", data: Data = Data("ok".utf8)) -> [String: Any] { ["name": name, "mediaType": mediaType, "data": data.base64EncodedString()] }
    func fileRequest(title: String? = nil, text: String? = nil, files: [[String: Any]]) throws -> MacShareRequest {
        var obj: [String: Any] = ["files": files]
        if let title { obj["title"] = title }
        if let text { obj["text"] = text }
        let encoded = try JSONSerialization.data(withJSONObject: obj)
        return try JSONDecoder().decode(MacShareRequest.self, from: encoded)
    }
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
    for validName in ["summary.txt", "Plan 1.PDF", ".env", "com10.txt", "auxiliary.txt", "Caf\u{00E9}.txt", String(repeating: "a", count: 196) + ".txt"] {
        expect(MacShareRequest.validFilename(validName), "accept valid filename \(validName)")
    }
    for badName in ["", ".", "..", "../a.txt", "..\\a.txt", "a/b.txt", "a\\b.txt", "C:a.txt", "a:b.txt", "<a>", "a|b", "a?", "a*", "a\"b", "a\u{0000}b", "a\nb", "a\tb",
                    " leading.txt", "trailing.txt ", "trailing.", "CON", "prn.txt", "Aux .txt", "nul.pdf", "conin$", "ConOut$.csv", "COM1", "lpt9.txt", "LPT\u{00B9}.dat",
                    "COM\u{00B2}.txt", "lpt\u{00B3}", String(repeating: "a", count: 197) + ".txt"] { expect(!MacShareRequest.validFilename(badName), "reject invalid filename \(badName.debugDescription)") }
    for validType in ["text/plain", "application/pdf", "application/octet-stream", "text/plain; charset=utf-8", "text/markdown; charset=\"utf-8\""] {
        expect(MacShareRequest.validMediaType(validType), "accept valid media type \(validType)")
    }
    for badType in ["", "text", "text/", "/plain", "text/plain/extra", "text /plain", "text/plain; badparam", "text/plain; charset=\"unclosed",
                    "text/plain; a=1; a=2", "text/plain\n", "text/" + String(repeating: "a", count: 124)] { expect(!MacShareRequest.validMediaType(badType), "reject invalid media type \(badType.debugDescription)") }
    let halfMiB = Data(repeating: 0x41, count: MacShareRequest.maxBytes / 2)
    let fullMiB = Data(repeating: 0x42, count: MacShareRequest.maxBytes)
    expect(try fileRequest(files: [fileObject(name: "full.bin", mediaType: "application/octet-stream", data: fullMiB)]).validated()?.files.count == 1, "single 1 MiB file is accepted")
    expect(try fileRequest(files: [fileObject(name: "too-big.bin", mediaType: "application/octet-stream", data: fullMiB + Data([1]))]).validated() == nil, "single file over 1 MiB is rejected")
    expect(try fileRequest(files: [fileObject(name: "a.bin", mediaType: "application/octet-stream", data: halfMiB),
                                   fileObject(name: "b.bin", mediaType: "application/octet-stream", data: halfMiB)]).validated()?.files.count == 2, "combined 1 MiB across files is accepted")
    expect(try fileRequest(files: [fileObject(name: "a.bin", mediaType: "application/octet-stream", data: halfMiB), fileObject(name: "b.bin", mediaType: "application/octet-stream", data: halfMiB),
                                   fileObject(name: "c.bin", mediaType: "application/octet-stream", data: Data([1]))]).validated() == nil, "combined bytes over 1 MiB are rejected")
    expect(try fileRequest(files: (0..<4).map { fileObject(name: "f\($0).txt", data: Data()) }).validated()?.files.count == 4, "four empty files are accepted")
    expect(try fileRequest(files: (0..<5).map { fileObject(name: "f\($0).txt", data: Data()) }).validated() == nil, "five files are rejected")
    expect(try request(#"{"files":[{"name":"note.txt","mediaType":"text/plain","data":"not!base64"}]}"#).validated() == nil, "invalid base64 is rejected")
    expect(try request(#"{"files":[{"name":"note.txt","mediaType":"text/plain","data":"aGVs bG8="}]}"#).validated() == nil, "base64 with whitespace is rejected")
    expect(try request(#"{"files":[{"name":"note.txt"}]}"#).validated() == nil, "file missing mediaType/data is rejected")
    expect(try request(#"{"files":"not-an-array"}"#).validated() == nil, "malformed files field is rejected")
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 300, height: 200), styleMask: .titled, backing: .buffered, defer: false)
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
    adapter.show(try request(#"{"text":"x","files":[{"name":"note.txt"}]}"#), on: anchor, done: report)
    adapter.show(try request(#"{"text":""}"#), on: anchor, done: report)
    adapter.show(try fileRequest(files: [fileObject(name: "../escape.txt")]), on: anchor, done: report)
    adapter.show(try fileRequest(files: [fileObject(name: "CON.txt")]), on: anchor, done: report)
    adapter.show(try fileRequest(files: (0..<5).map { fileObject(name: "n\($0).txt") }), on: anchor, done: report)
    expect(picker == nil && outcomes.map(\.status) == [.failed, .failed, .failed, .failed, .failed], "invalid requests never open the chooser")
    expect(!FileManager.default.fileExists(atPath: stagingRoot.path), "invalid requests never create a staging directory")
    let validText = try request(#"{"text":"A note","files":[]}"#)
    adapter.show(validText, on: anchor, done: report)
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: nil)
    let provider = NSSharingService(title: "Fixture", image: NSImage(size: .zero), alternateImage: nil) {}
    for error in [NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError), NSError(domain: "fixture", code: 1)] {
        adapter.show(validText, on: anchor, done: report)
        let delegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
        delegate.sharingService?(provider, didFailToShareItems: [], error: error)
        delegate.sharingService?(provider, didShareItems: ["A note"])
    }
    adapter.show(validText, on: anchor, done: report)
    let timedOutText = picker!.delegate!
    awaitUI("a silent text provider cannot keep the chooser busy") { outcomes.count == 9 }
    timedOutText.sharingServicePicker?(picker!, didChoose: nil)
    expect(outcomes.dropFirst(5).map(\.status) == [.cancelled, .cancelled, .failed, .failed], "text dismissal, provider cancellation, failure and timeout have one outcome each")
    expect(!FileManager.default.fileExists(atPath: stagingRoot.path), "text-only shares never touch the staging directory")
    let validFiles = try fileRequest(title: "Docs", files: [fileObject(name: "report.txt", mediaType: "text/plain", data: Data("report body".utf8)),
        fileObject(name: "report.txt", mediaType: "text/plain", data: Data("duplicate name".utf8)), ])
    adapter.show(validFiles, on: anchor, done: report)
    let completionURLs = presentedItems.compactMap { $0 as? URL }
    expect(presentedItems.count == 2 && completionURLs.count == 2, "file-only share passes only file URLs")
    expect(try Data(contentsOf: completionURLs[0]) == Data("report body".utf8) && Data(contentsOf: completionURLs[1]) == Data("duplicate name".utf8), "duplicate filenames are isolated and keep their bytes")
    let activeEntries = stagingEntries(in: stagingRoot)
    adapter.show(validFiles, on: anchor, done: report)
    expect(outcomes.last?.status == .failed && stagingEntries(in: stagingRoot) == activeEntries, "a concurrent request fails without staging extra files")
    let completeDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    completeDelegate.sharingService?(provider, didShareItems: presentedItems)
    expect(outcomes.last?.status == .completed && outcomes.last?.message == "Files handed to the sharing service." && stagingEntries(in: stagingRoot).isEmpty, "file completion removes staged files")
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists while chooser is open")
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: nil)
    expect(outcomes.last?.status == .cancelled && stagingEntries(in: stagingRoot).isEmpty, "chooser dismissal removes staged files")
    adapter.show(validFiles, on: anchor, done: report)
    let cancelDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    cancelDelegate.sharingService?(provider, didFailToShareItems: presentedItems, error: NSError(domain: NSCocoaErrorDomain, code: NSUserCancelledError))
    expect(outcomes.last?.status == .cancelled && stagingEntries(in: stagingRoot).isEmpty, "provider cancellation removes staged files")
    adapter.show(validFiles, on: anchor, done: report)
    let failDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    failDelegate.sharingService?(provider, didFailToShareItems: presentedItems, error: NSError(domain: "fixture", code: 2))
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "The sharing service could not accept the files." && stagingEntries(in: stagingRoot).isEmpty, "provider error removes staged files")
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists before timeout")
    let beforeTimeout = outcomes.count
    awaitUI("silent file provider times out") { outcomes.count == beforeTimeout + 1 }
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "The share handoff could not be confirmed." && stagingEntries(in: stagingRoot).isEmpty, "timeout removes staged files")
    adapter.show(validFiles, on: anchor, done: report)
    expect(stagingEntries(in: stagingRoot).count == 1, "staged dir exists before owner loss")
    let chosenDelegate = picker!.delegate!.sharingServicePicker!(picker!, delegateFor: provider)!
    picker!.delegate?.sharingServicePicker?(picker!, didChoose: provider)
    let beforeOwnerLoss = outcomes.count
    adapter.ownerLost(owner)
    chosenDelegate.sharingService?(provider, didShareItems: presentedItems)
    expect(outcomes.count == beforeOwnerLoss + 1 && outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message &&
           stagingEntries(in: stagingRoot).isEmpty, "owner loss removes staged files and ignores late provider completion")
    let targetDir = dir.appendingPathComponent("symlink-target", isDirectory: true)
    try FileManager.default.createDirectory(at: targetDir, withIntermediateDirectories: true)
    let symlinkRoot = dir.appendingPathComponent("symlink-stage", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: symlinkRoot, withDestinationURL: targetDir)
    var symlinkPresented = false
    let symlinkAdapter = MacShare(timeout: 0.1, stagingRoot: symlinkRoot) { _, _, _ in symlinkPresented = true }
    var symlinkOutcome: MacServiceOutcome?
    symlinkAdapter.show(validFiles, on: anchor) { symlinkOutcome = $0 }
    expect(!symlinkPresented && symlinkOutcome?.status == .failed && stagingEntries(in: targetDir).isEmpty, "symlinked staging root is refused without writing files")
}
`

const mediaChecks = `
func mediaViews<View: NSView>(_ type: View.Type, in view: NSView) -> [View] {
    (view as? View).map { [$0] } ?? view.subviews.flatMap { mediaViews(type, in: $0) }
}
func checkMediaWiring() throws {
    let log = FileWireLog()
    let releasePreview = DispatchSemaphore(value: 0)
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 16, pixelsHigh: 12, bitsPerSample: 8, samplesPerPixel: 3, hasAlpha: false, isPlanar: false, colorSpaceName: .deviceRGB,
                                  bytesPerRow: 0, bitsPerPixel: 0)!
    for y in 0..<12 {
        for x in 0..<16 { bitmap.setColor(NSColor(deviceRed: 0, green: 0.3, blue: 1, alpha: 1), atX: x, y: y) }
    }
    let bytes = bitmap.representation(using: .jpeg, properties: [:])!
    func image(_ alt: String, destination: String? = nil, width: Int = 16, data: Data? = nil) -> [String: Any] {
        var image: [String: Any] = ["id": alt, "alt": alt, "width": width, "height": 12, "data": (data ?? bytes).base64EncodedString()]
        image["destination"] = destination
        return image
    }
    func file(_ name: String, type: String, route: String) -> [String: Any] {
        ["id": name, "name": name, "mediaType": type, "size": 128, "destination": route, "detail": type == "application/pdf" ? "PDF document · 128 B" : "Text document · 128 B", "icon": "file"]
    }
    let noteFile = file("Note.md", type: "text/markdown", route: "/note/text")
    let pdf = file("Invoice.pdf", type: "application/pdf", route: "/pdf")
    let source = "<b>literal Markdown source</b>\nhttps://example.invalid"
    let textPreview: [String: Any] = ["file": noteFile, "caption": "Private attachment", "previewTitle": "Markdown source", "text": source]
    func component(_ content: [String: Any], _ events: [String: String]) throws -> [String: Any] { ["id": "media", "name": "gofastr.media/v1", "payload": try json(content), "destinations": events] }
    let images = [image("Note thumbnail", destination: "/note/image"), image("Wrong dimensions", width: 500), image("Oversized image", data: Data(count: 128 * 1024 + 1))]
    let blocked = file("Unregistered.txt", type: "text/plain", route: "/mismatched")
    let unsafe = file("../private.txt", type: "text/plain", route: "/illegal")
    let media = try component(["attachments": [noteFile, blocked, unsafe], "images": images], ["file.0": "/note/text", "file.1": "/unrelated", "file.2": "/illegal", "image.0": "/note/image"])
    let updated = try component(["images": [images[0]]], ["image.0": "/note/image"])
    let form: [String: Any] = ["fields": [["key": "body", "label": "Body", "value": "", "kind": "multiline"]], "draft": ["key": "note", "changed": "Draft kept"]]
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ values: [String: Any]) throws -> String {
            try json(values.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            expect(hello?["components"] as? [String] == ["gofastr.media/v1"], "AppKit advertises the media adapter")
            return try reply(["connection": "media"])
        case "open":
            let route = input["route"] as! String
            let id = "instance:" + route
            var screen: [String: Any] = ["route": route, "title": route]
            switch route {
            case "/":
                screen["title"] = "Attachment Fixture"
                screen["list"] = ["rows": [["id": "note", "title": "Draft note", "destination": "/note"], ["id": "other", "title": "Other note", "destination": "/other"]]]
                screen["attachments"] = [pdf]
                screen["actions"] = [["id": "show", "label": "Show Sheet", "icon": "info"]]
            case "/note":
                screen["title"] = "Draft note"
                screen["form"] = form
                screen["components"] = [media]
            case "/note/text":
                screen["title"] = "Text Attachment"
                screen["components"] = [try component(["preview": textPreview], ["preview": route])]
                screen["actions"] = [["id": "remove", "label": "Remove"]]
            case "/note/image":
                if log.matching("open").filter({ $0["route"] as? String == route }).count == 1 { expect(releasePreview.wait(timeout: .now() + 10) == .success, "release the pending preview open") }
                screen["title"] = "Image Attachment"
                screen["images"] = [image("Full note image")]
            case "/pdf":
                screen["title"] = "PDF Attachment"
                screen["filePreview"] = ["file": pdf, "text": String(repeating: "x", count: 16 * 1024 + 1)]
            case "/app-sheet":
                screen["title"] = "App Sheet"
                screen["attachments"] = [pdf]
            default:
                expect(false, "unexpected route: " + route)
            }
            return try reply(["instance": id, "screen": screen])
        case "checkpoint":
            let values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"]!, "editor": ["baseline": ["body": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        case "complete":
            let request = input["requestId"] as? String
            let action = log.matching("action").first { $0["requestId"] as? String == request }
            let nav = action?["action"] as? String == "remove"
                ? ["kind": "pop"] : ["kind": "sheet", "route": "/app-sheet"]
            return try reply(["response": ["version": 1, "navigation": nav]])
        case "render-media":
            expect(input["instance"] as? String == "instance:/note" && input["values"] == nil, "media refresh uses the original instance without editor values")
            return try reply(["screen": ["route": "/note", "title": "Draft note", "components": [updated]]])
        default: return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), statusBarHost: FakeStatusBarHost())
    renderer.start(directory: filesTemp.path, title: "Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releasePreview.signal()
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let list = split.splitViewItems[1].viewController as! MacPaneController
    let detail = split.splitViewItems[2].viewController as! MacPaneController
    func button(_ label: String, in view: NSView) -> NSButton? {
        mediaViews(NSButton.self, in: view).first { $0.accessibilityLabel() == label || $0.title == label }
    }
    func labels(in view: NSView) -> [String] {
        mediaViews(NSTextField.self, in: view).filter { !$0.isHiddenOrHasHiddenAncestor }.map(\.stringValue)
    }
    func close(_ sheet: NSWindow) {
        let escape = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: sheet.windowNumber, context: nil, characters: "\u{1b}",
                                      charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53)!
        expect(sheet.contentView?.performKeyEquivalent(with: escape) == true, "Escape activates the native Close button")
    }
    func opened(_ route: String) -> Int { log.matching("open").filter { $0["route"] as? String == route }.count }
    awaitUI("the direct attachment card is drawn") { button("Invoice.pdf", in: list.view) != nil }
    let table = mediaViews(MacTableView.self, in: list.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("the selected row opens the media editor") { button("Note.md", in: detail.view) != nil }
    let card = button("Note.md", in: detail.view)!
    let thumbnail = button("Note thumbnail", in: detail.view)!
    host.contentView!.layoutSubtreeIfNeeded()
    expect(card.frame.width > 150 && card.frame.height > 32, "a file card fills its scrolling section")
    let point = card.convert(NSPoint(x: card.bounds.midX, y: card.bounds.midY), to: card.superview)
    expect(card.accessibilityRole() == .button, "the card exposes the native button role")
    expect(card.hitTest(point) === card, "the face is one hit target (point \(point), frame \(card.frame), hidden \(card.isHiddenOrHasHiddenAncestor))")
    expect(mediaViews(NSImageView.self, in: thumbnail).first?.image?.isValid == true, "bounded JPEG thumbnail renders")
    expect(button("Unregistered.txt", in: detail.view) == nil && labels(in: detail.view).contains("Unregistered.txt"), "a component requires the matching registered event to activate")
    expect(!labels(in: detail.view).contains("../private.txt") && button("Wrong dimensions", in: detail.view) == nil &&
           button("Oversized image", in: detail.view) == nil, "paths and invalid images stay out of the rendered views")
    expect(detail.screen?.hasUndrawnContent == false, "the shared component is recognized")
    let body = mediaViews(MacTextView.self, in: detail.view).first!
    expect(host.makeFirstResponder(body), "focus the original editor")
    body.string = "Unsaved note text"
    body.setSelectedRange(NSRange(location: 2, length: 4))
    body.didChangeText()
    thumbnail.performClick(nil)
    awaitUI("the dirty editor checkpoints before opening the preview") { opened("/note/image") == 1 }
    expect(log.matching("checkpoint").last?["values"] as? [String: String] == ["body": "Unsaved note text"], "the current draft is checkpointed")
    body.string = "Typing continued"
    body.didChangeText()
    releasePreview.signal()
    awaitUI("the stale open is closed") {
        log.matching("close").contains { $0["instance"] as? String == "instance:/note/image" }
    }
    expect(host.attachedSheet == nil && table.selectedRow == 0, "stale activation leaves the editor and row alone")
    body.setSelectedRange(NSRange(location: 2, length: 4))
    expect(card.accessibilityPerformPress(), "the native accessibility press activates the card")
    awaitUI("text preview owns a sheet") { host.attachedSheet?.title == "Text Attachment" }
    let preview = host.attachedSheet!
    expect(preview.sheetParent === host && renderer.shouldTerminate() == .terminateCancel, "the owner stays alive under the preview")
    let text = mediaViews(NSTextView.self, in: preview.contentView!).first { $0.string == source }
    expect(text?.isEditable == false && text?.isRichText == false && text?.isSelectable == true, "Markdown is shown as selectable, read-only source")
    expect(labels(in: preview.contentView!).contains("Markdown source") && button("Note.md", in: preview.contentView!) == nil, "preview metadata is shown without a self-link")
    card.performClick(nil)
    close(preview)
    awaitUI("closing the preview restores the original editor focus") { host.attachedSheet == nil && host.firstResponder === body }
    expect(body.selectedRange() == NSRange(location: 2, length: 4) && body.string == "Typing continued", "selection and unsaved text survive dismissal")
    expect(opened("/note/text") == 1 && opened("/note") == 1 && table.selectedRow == 0 && log.matching("leave").isEmpty, "closing a preview neither navigates nor leaves the owner")
    expect(host.makeFirstResponder(thumbnail), "a thumbnail can take keyboard focus")
    thumbnail.performClick(nil)
    awaitUI("the updated image activation opens an image preview") { host.attachedSheet?.title == "Image Attachment" }
    let imageSheet = host.attachedSheet!
    expect(mediaViews(NSImageView.self, in: imageSheet.contentView!).contains {
        $0.accessibilityLabel() == "Full note image" && $0.image?.isValid == true
    }, "the full image is exposed as an accessible image")
    close(imageSheet)
    awaitUI("the image sheet restores focus to its thumbnail") { host.attachedSheet == nil && host.firstResponder === thumbnail }
    expect(host.makeFirstResponder(body), "the editor can take focus again")
    card.performClick(nil)
    awaitUI("text sheet reopened") { host.attachedSheet?.title == "Text Attachment" }
    button("Remove", in: host.attachedSheet!.contentView!)!.performClick(nil)
    awaitUI("Go's remove result pops the preview and refreshes the same editor's media") { host.attachedSheet == nil && button("Note.md", in: detail.view) == nil }
    expect(log.matching("action").last?["instance"] as? String == "instance:/note/text" && log.matching("action").last?["action"] as? String == "remove" && opened("/note") == 1,
           "the preview routes regular Go actions on its own instance")
    expect(body.window === host && body.string == "Typing continued" && table.selectedRow == 0, "refresh keeps the original editor and row")
    card.performClick(nil)
    expect(opened("/note/text") == 2, "a removed control cannot activate")
    let show = host.toolbar!.items.first { $0.label == "Show Sheet" }!
    expect(NSApp.sendAction(show.action!, to: show.target, from: show), "open the app's existing sheet")
    awaitUI("the existing app sheet is presented") { host.attachedSheet?.title == "App Sheet" }
    let parent = host.attachedSheet!
    button("Invoice.pdf", in: parent.contentView!)!.performClick(nil)
    awaitUI("the preview belongs to the initiating app sheet") { parent.attachedSheet?.title == "PDF Attachment" }
    let child = parent.attachedSheet!
    expect(child.sheetParent === parent && host.attachedSheet === parent, "the app sheet stays mounted under the preview")
    let fallback = labels(in: child.contentView!)
    expect(fallback.contains("Invoice.pdf") && fallback.contains("PDF document · 128 B") && fallback.contains("No preview is available for this file."), "oversized text and unsupported files show metadata fallback")
    close(child)
    awaitUI("the owning app sheet stays open after its preview closes") { parent.attachedSheet == nil && host.attachedSheet === parent }
    button("Close", in: parent.contentView!)!.performClick(nil)
    awaitUI("the app sheet can close independently") { host.attachedSheet == nil }
}
`
