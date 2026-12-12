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
            expect(hello["operations"] as? [String: [String]] == ["clipboard/v1": ["read", "write", "read-image", "write-image"], "open-url/v1": ["open"], "sharing/v1": ["text", "files"], "print/v1": ["pdf"]],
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
    return CGImage(
        width: width,
        height: height,
        bitsPerComponent: 8,
        bitsPerPixel: 32,
        bytesPerRow: bytesPerRow,
        space: CGColorSpaceCreateDeviceRGB(),
        bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
        provider: provider,
        decode: nil,
        shouldInterpolate: false,
        intent: .defaultIntent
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
    func writeImage(_ data: String, mediaType: String = "image/png") throws -> MacServiceOutcome {
        try perform(["clipboard": ["operation": "write-image", "image": ["mediaType": mediaType, "data": data]]])
    }
    func readImage() throws -> MacServiceOutcome {
        try perform(["clipboard": ["operation": "read-image"]])
    }

    let samplePNG = encodeTestImage(makeTestBitmap(width: 2, height: 3), type: .png)
    let maxSidePNG = encodeTestImage(makeTestBitmap(width: 2048, height: 1), type: .png)
    let widePNG = encodeTestImage(makeTestBitmap(width: 2049, height: 1), type: .png)
    let tallPNG = encodeTestImage(makeTestBitmap(width: 1, height: 2049), type: .png)
    let hugePNG = encodeTestImage(makeTestBitmap(width: 700, height: 700, noisy: true), type: .png)
    expect(hugePNG.count > (1 << 20), "noisy 700x700 PNG fixture exceeds 1 MiB (\(hugePNG.count) bytes)")
    let sampleTIFF = encodeTestImage(makeTestBitmap(width: 4, height: 5), type: .tiff)
    let sampleJPEG = encodeTestImage(makeTestBitmap(width: 4, height: 5), type: .jpeg)

    // Empty, text-only, and non-PNG clipboards return unsupported without payload.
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

    // Exact PNG round trip (write-image -> read-image) and max dimension boundary.
    let writeOK = try writeImage(samplePNG.base64EncodedString())
    expect(writeOK.status == .completed && writeOK.wire["clipboard"] == nil && board.data(forType: .png) == samplePNG,
           "write-image writes exact PNG bytes to public.png")
    let readOK = try readImage()
    let readImageWire = (readOK.wire["clipboard"] as? [String: Any])?["image"] as? [String: String]
    expect(readOK.status == .completed && readOK.clipboardImage?.data == samplePNG &&
           readImageWire == ["mediaType": "image/png", "data": samplePNG.base64EncodedString()] &&
           (readOK.wire["clipboard"] as? [String: Any])?["text"] == nil,
           "read-image returns exact PNG bytes in typed wire shape")

    expect(try writeImage(maxSidePNG.base64EncodedString()).status == .completed, "2048x1 PNG writes cleanly")
    expect(try readImage().clipboardImage?.data == maxSidePNG, "2048x1 PNG reads back identically")

    // Padded PNG on pasteboard trims trailing bytes after IEND on read.
    board.clearContents()
    var paddedPNG = samplePNG
    paddedPNG.append(contentsOf: [0, 0, 7])
    expect(board.setData(paddedPNG, forType: .png), "seed padded PNG")
    expect(try readImage().clipboardImage?.data == samplePNG, "read-image trims trailing padding after IEND")

    // When both PNG and TIFF are present, PNG is read directly without decoding TIFF.
    board.clearContents()
    expect(board.setData(samplePNG, forType: .png) && board.setData(sampleTIFF, forType: .tiff), "seed both PNG and TIFF")
    expect(try readImage().clipboardImage?.data == samplePNG, "PNG is read directly when TIFF is also present")

    // TIFF-only pasteboard items (valid or corrupt) return unsupported and are never decoded.
    board.clearContents()
    expect(board.setData(sampleTIFF, forType: .tiff), "seed TIFF only")
    let tiffRead = try readImage()
    expect(tiffRead.status == .unsupported && tiffRead.wire["clipboard"] == nil,
           "TIFF-only pasteboard returns unsupported without decoding TIFF")
    board.clearContents()
    expect(board.setData(Data("not a tiff".utf8), forType: .tiff), "seed corrupt TIFF only")
    let corruptTIFFRead = try readImage()
    expect(corruptTIFFRead.status == .unsupported && corruptTIFFRead.wire["clipboard"] == nil,
           "corrupt TIFF-only pasteboard returns unsupported without decoding TIFF")

    // Oversized, corrupt, truncated, or non-PNG data under public.png fails cleanly on read-image.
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

    // Seed sentinel text; every invalid write-image or malformed request must fail WITHOUT touching the pasteboard!
    board.clearContents()
    expect(board.setString("sentinel text", forType: .string), "seed sentinel text")
    let sentinelChangeCount = board.changeCount
    let requestsBefore = pasteboardRequests

    let invalidWrites: [(String, String)] = [
        ("image/jpeg", samplePNG.base64EncodedString()),
        ("image/png", ""),
        ("image/png", "not!base64=="),
        ("image/png", "AA"),
        ("image/png", "AB=="),
        ("image/png", samplePNG.base64EncodedString() + "\n"),
        ("image/png", Data("not an image".utf8).base64EncodedString()),
        ("image/png", Data(truncatedPNG).base64EncodedString()),
        ("image/png", badCRCPNG.base64EncodedString()),
        ("image/png", corruptZlibPNG.base64EncodedString()),
        ("image/png", paddedPNG.base64EncodedString()),
        ("image/png", widePNG.base64EncodedString()),
        ("image/png", tallPNG.base64EncodedString()),
        ("image/png", hugePNG.base64EncodedString()),
    ]
    for (mediaType, encoded) in invalidWrites {
        let outcome = try writeImage(encoded, mediaType: mediaType)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "invalid write-image fails cleanly")
        expect(board.changeCount == sentinelChangeCount && pasteboardRequests == requestsBefore &&
               board.string(forType: .string) == "sentinel text",
               "invalid write-image leaves existing clipboard untouched")
    }
    let validImageObj: [String: Any] = ["mediaType": "image/png", "data": samplePNG.base64EncodedString()]
    let malformedRequests: [[String: Any]] = [
        ["clipboard": ["operation": "write-image"]],
        ["clipboard": ["operation": "write-image", "text": "nope", "image": validImageObj]],
        ["clipboard": ["operation": "read-image", "text": "nope"]],
        ["clipboard": ["operation": "read-image", "image": validImageObj]],
        ["clipboard": ["operation": "read", "image": validImageObj]],
        ["clipboard": ["operation": "write", "text": "hi", "image": validImageObj]],
        ["clipboard": ["image": validImageObj]],
    ]
    for request in malformedRequests {
        let outcome = try perform(request)
        expect(outcome.status == .failed && outcome.wire["clipboard"] == nil, "malformed clipboard image request fails")
        expect(board.changeCount == sentinelChangeCount && pasteboardRequests == requestsBefore &&
               board.string(forType: .string) == "sentinel text",
               "malformed request never touches pasteboard")
    }
}

func checkClipboardImageWiring(in dir: URL) throws {
    let board = NSPasteboard.withUniqueName()
    defer { board.releaseGlobally() }
    let samplePNG = encodeTestImage(makeTestBitmap(width: 3, height: 4), type: .png)
    let sampleB64 = samplePNG.base64EncodedString()
    let log = FileWireLog()
    let releaseLate = DispatchSemaphore(value: 0)
    let requests: [String: [String: Any]] = [
        "write-image": ["id": "copy-img", "clipboard": ["operation": "write-image", "image": ["mediaType": "image/png", "data": sampleB64]]],
        "read-image": ["id": "read-img", "clipboard": ["operation": "read-image"]],
        "late-image": ["id": "late-img", "clipboard": ["operation": "write-image", "image": ["mediaType": "image/png", "data": sampleB64]]],
    ]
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
                if action == "sheet" {
                    return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
                }
                if action == "late-image" {
                    expect(releaseLate.wait(timeout: .now() + 5) == .success, "late image admission released")
                }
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
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), services: services,
                                      isForeground: { _ in foreground })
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

    // 1. Copy PNG image while preserving draft, selection, and focus.
    click("Copy Image")
    awaitUI("write-image settles") { shows("Write settled: completed", in: host.contentView!) }
    let writeResult = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(writeResult["status"] as? String == "completed" && writeResult["clipboard"] == nil &&
           board.data(forType: .png) == samplePNG && pasteboardAccesses == 1,
           "write-image stored exact PNG and reported no payload")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved image draft",
           "write-image preserves draft, selection and focus")

    // 2. Read PNG image with lost ack recovery, preserving draft, selection, and focus without re-reading pasteboard.
    click("Read Image")
    awaitUI("read-image settles after lost ack") { shows("Read settled: completed", in: host.contentView!) }
    let readResult = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    let readImage = (readResult["clipboard"] as? [String: Any])?["image"] as? [String: String]
    expect(readResult["status"] as? String == "completed" &&
           readImage == ["mediaType": "image/png", "data": sampleB64] &&
           pasteboardAccesses == 2,
           "read-image returned exact PNG once across ack recovery")
    expect(host.firstResponder === body && body.selectedRange() == selection && body.string == "Unsaved image draft",
           "read-image preserves draft, selection and focus")

    // 3. Background window rejects read-image and write-image with denied and never touches pasteboard.
    foreground = false
    let countBeforeBackground = board.changeCount
    click("Read Image")
    awaitUI("background read-image denied") { shows("Read settled: denied", in: host.contentView!) }
    let deniedRead = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedRead["status"] as? String == "denied" && deniedRead["clipboard"] == nil && pasteboardAccesses == 2,
           "background read-image denied without accessing pasteboard")

    click("Copy Image")
    awaitUI("background write-image denied") { shows("Write settled: denied", in: host.contentView!) }
    let deniedWrite = log.matching("service-result").last!["serviceResult"] as! [String: Any]
    expect(deniedWrite["status"] as? String == "denied" && deniedWrite["clipboard"] == nil &&
           pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "background write-image denied without altering pasteboard")

    // 4. Dismissed sheet owner cancels in-flight image clipboard action without touching pasteboard.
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
    expect(cancelled["status"] as? String == "cancelled" && cancelled["clipboard"] == nil &&
           pasteboardAccesses == 2 && board.changeCount == countBeforeBackground,
           "dismissed sheet cancels late image clipboard write without touching pasteboard")
}
`
