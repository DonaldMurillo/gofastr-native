package macos

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

func TestMacPDFBoundsMatchSharedPolicy(t *testing.T) {
	pdfSource, filesSource := readMacSrc(t, "GofastrMacPDF.swift"), readMacSrc(t, "GofastrMacFiles.swift")
	boundsBody := mustVal(extractSwiftEnumBody(pdfSource, "MacPDFBounds"))(t)
	constPattern := regexp.MustCompile(`(?m)^\s*static\s+let\s+([A-Za-z0-9_]+)(?:\s*:\s*[^=]+)?\s*=\s*(.+?)\s*$`)
	got := map[string]string{}
	for _, m := range constPattern.FindAllStringSubmatch(boundsBody, -1) {
		if _, exists := got[m[1]]; exists {
			t.Fatalf("duplicate MacPDFBounds constant %q", m[1])
		}
		got[m[1]] = strings.TrimSpace(m[2])
	}
	if winhost.PDFRenderTimeout%time.Second != 0 {
		t.Fatalf("winhost.PDFRenderTimeout (%v) must be whole seconds", winhost.PDFRenderTimeout)
	}
	for name, want := range map[string]int{
		"maxSourceEdge": winhost.PDFMaxSourceEdge, "targetEdge": winhost.PDFTargetEdge,
		"maxPixelEdge": winhost.PDFMaxPixelEdge, "timeoutSeconds": int(winhost.PDFRenderTimeout / time.Second),
	} {
		raw, ok := got[name]
		if !ok {
			t.Fatalf("MacPDFBounds missing %q", name)
		}
		if val := mustVal(parseSwiftIntExpr(raw))(t); val != want {
			t.Errorf("MacPDFBounds.%s = %d, want %d", name, val, want)
		}
	}
	maxBytesExpr := got["maxBytes"]
	if maxBytesExpr == "MacFileAccess.maximumBytes" {
		m := regexp.MustCompile(`(?m)^\s*static\s+let\s+maximumBytes(?:\s*:\s*[^=]+)?\s*=\s*(.+?)\s*$`).FindStringSubmatch(mustVal(extractSwiftEnumBody(filesSource, "MacFileAccess"))(t))
		if m == nil {
			t.Fatal("MacFileAccess missing maximumBytes")
		}
		maxBytesExpr = m[1]
	}
	if val := mustVal(parseSwiftIntExpr(maxBytesExpr))(t); val != files.MaxBytes {
		t.Errorf("MacPDFBounds.maxBytes = %d, want %d", val, files.MaxBytes)
	}
	if sig := got["signature"]; sig != `Data("%PDF-".utf8)` {
		t.Errorf("MacPDFBounds.signature = %q", sig)
	}
}

func TestAppKitPrintBoundsMatchGoPolicy(t *testing.T) {
	source := readMacSrc(t, "GofastrMacPrint.swift")
	parse := func(name string) int {
		m := regexp.MustCompile(`static\s+let\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^\r\n/]+)`).FindStringSubmatch(source)
		if len(m) != 2 {
			t.Fatalf("GofastrMacPrint.swift missing %s", name)
		}
		return mustVal(parseSwiftIntExpr(m[1]))(t)
	}
	if got := parse("maxPages"); got != winhost.PrintPageLimit {
		t.Fatalf("MacPrintRequest.maxPages = %d, want %d", got, winhost.PrintPageLimit)
	}
	if got := parse("maxBytes"); got != files.MaxBytes {
		t.Fatalf("MacPrintRequest.maxBytes = %d, want %d", got, files.MaxBytes)
	}
}

const pdfChecks = `
func makeTestPDF(width: Int, height: Int, pages: [(Double, Double, Double)], rotation: Int = 0) -> Data {
    var out = Data("%PDF-1.4\n".utf8)
    var objects: [String] = []
    let kids = pages.indices.map { "\(3 + $0 * 2) 0 R" }.joined(separator: " ")
    objects.append("<< /Type /Catalog /Pages 2 0 R >>")
    objects.append("<< /Type /Pages /Kids [\(kids)] /Count \(pages.count) >>")
    for (index, rgb) in pages.enumerated() {
        let streamObject = 4 + index * 2
        let rotate = rotation == 0 ? "" : " /Rotate \(rotation)"
        objects.append("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 \(width) \(height)]\(rotate) /Resources << >> /Contents \(streamObject) 0 R >>")
        let program = "\(rgb.0) \(rgb.1) \(rgb.2) rg\n0 0 \(width) \(height) re f\n"
        objects.append("<< /Length \(program.utf8.count) >>\nstream\n\(program)endstream")
    }
    var offsets: [Int] = []
    for (index, object) in objects.enumerated() {
        offsets.append(out.count)
        out.append(contentsOf: "\(index + 1) 0 obj\n\(object)\nendobj\n".utf8)
    }
    let xref = out.count
    out.append(contentsOf: "xref\n0 \(objects.count + 1)\n0000000000 65535 f \n".utf8)
    for offset in offsets {
        out.append(contentsOf: String(format: "%010d 00000 n \n", offset).utf8)
    }
    out.append(contentsOf: "trailer\n<< /Size \(objects.count + 1) /Root 1 0 R >>\nstartxref\n\(xref)\n%%EOF\n".utf8)
    return out
}
func makeZeroPageTestPDF() -> Data {
    var out = Data("%PDF-1.4\n".utf8)
    let objects = ["<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", ]
    var offsets: [Int] = []
    for (index, object) in objects.enumerated() {
        offsets.append(out.count)
        out.append(contentsOf: "\(index + 1) 0 obj\n\(object)\nendobj\n".utf8)
    }
    let xref = out.count
    out.append(contentsOf: "xref\n0 \(objects.count + 1)\n0000000000 65535 f \n".utf8)
    for offset in offsets {
        out.append(contentsOf: String(format: "%010d 00000 n \n", offset).utf8)
    }
    out.append(contentsOf: "trailer\n<< /Size \(objects.count + 1) /Root 1 0 R >>\nstartxref\n\(xref)\n%%EOF\n".utf8)
    return out
}
func makeEncryptedTestPDF(userPassword: String?, ownerPassword: String) -> Data {
    let base = makeTestPDF(width: 200, height: 150, pages: [(1, 0, 0)])
    let doc = PDFDocument(data: base)!
    var options: [PDFDocumentWriteOption: Any] = [.ownerPasswordOption: ownerPassword]
    if let userPassword { options[.userPasswordOption] = userPassword }
    let encrypted = doc.dataRepresentation(options: options)!
    let check = PDFDocument(data: encrypted)!
    expect(check.isEncrypted, "generated encrypted PDF fixture reports isEncrypted")
    if userPassword != nil { expect(check.isLocked, "generated user-password PDF fixture reports isLocked") }
    return encrypted
}
func sampleCenterRGB(_ cgImage: CGImage) -> (Int, Int, Int)? {
    let width = cgImage.width
    let height = cgImage.height
    guard width > 0, height > 0, let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) else { return nil }
    var pixel = [UInt8](repeating: 0, count: 4)
    guard let context = CGContext(data: &pixel, width: 1, height: 1, bitsPerComponent: 8, bytesPerRow: 4, space: colorSpace, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
    ) else { return nil }
    context.draw(cgImage, in: CGRect(x: -width / 2, y: -height / 2, width: width, height: height))
    return (Int(pixel[0]), Int(pixel[1]), Int(pixel[2]))
}
func sampleCenterRGB(_ image: NSImage) -> (Int, Int, Int)? {
    var rect = CGRect(origin: .zero, size: image.size)
    guard let cgImage = image.cgImage(forProposedRect: &rect, context: nil, hints: nil) else { return nil }
    return sampleCenterRGB(cgImage)
}
func checkPDFBoundsAndRasterizer() throws {
    expect(macPDFRenderSize(sourceWidth: 1536, sourceHeight: 768, backingScale: 2.0) ==
           MacPDFRenderSize(logicalWidth: 768, logicalHeight: 384, pixelWidth: 1536, pixelHeight: 768), "1536x768 scales to 768x384 logical and 1536x768 pixels at 2x")
    expect(macPDFRenderSize(sourceWidth: 300, sourceHeight: 200, backingScale: 2.0) ==
           MacPDFRenderSize(logicalWidth: 300, logicalHeight: 200, pixelWidth: 600, pixelHeight: 400), "small pages keep their logical dimensions and render at backing scale")
    if let capped = macPDFRenderSize(sourceWidth: 16384, sourceHeight: 16384, backingScale: 10.0) {
        expect(capped.logicalWidth == 768 && capped.logicalHeight == 768 && capped.pixelWidth <= MacPDFBounds.maxPixelEdge && capped.pixelHeight <= MacPDFBounds.maxPixelEdge,
               "extreme backing scale stays within maxPixelEdge")
    } else { expect(false, "16384x16384 should be accepted") }
    expect(macPDFRenderSize(sourceWidth: 0, sourceHeight: 100, backingScale: 2.0) == nil, "zero width rejected")
    expect(macPDFRenderSize(sourceWidth: 100, sourceHeight: -1, backingScale: 2.0) == nil, "negative height rejected")
    expect(macPDFRenderSize(sourceWidth: 16385, sourceHeight: 100, backingScale: 2.0) == nil, "oversized source width rejected")
    expect(macPDFRenderSize(sourceWidth: 100, sourceHeight: 16385, backingScale: 2.0) == nil, "oversized source height rejected")
    expect(macPDFRenderSize(sourceWidth: .nan, sourceHeight: 100, backingScale: 2.0) == nil, "NaN width rejected")
    expect(macPDFRenderSize(sourceWidth: 100, sourceHeight: .infinity, backingScale: 2.0) == nil, "infinite height rejected")
    let singlePDF = makeTestPDF(width: 300, height: 200, pages: [(0, 1, 0)])
    let baseFile = MacAttachment(id: "p1", name: "Report.pdf", mediaType: "application/pdf", size: singlePDF.count, destination: "/pdf/single", detail: nil, icon: "file")
    let validDoc = MacPDFDocument(name: "Report.pdf", mediaType: "application/pdf", data: singlePDF.base64EncodedString())
    expect(validDoc.validatedBytes(matching: baseFile) == singlePDF, "matching PDF document validates")
    expect(MacPDFDocument(name: "Other.pdf", mediaType: "application/pdf", data: singlePDF.base64EncodedString()).validatedBytes(matching: baseFile) == nil, "mismatched filename rejected")
    expect(MacPDFDocument(name: "Report.pdf", mediaType: "text/plain", data: singlePDF.base64EncodedString()).validatedBytes(matching: baseFile) == nil, "non-PDF MIME type rejected")
    expect(MacPDFDocument(name: "../Report.pdf", mediaType: "application/pdf", data: singlePDF.base64EncodedString()).validatedBytes(matching: baseFile) == nil, "path traversal filename rejected")
    expect(MacPDFDocument(name: "Report.pdf", mediaType: "application/pdf", data: Data("not a pdf".utf8).base64EncodedString()).validatedBytes(matching: MacAttachment(
                              id: "p2", name: "Report.pdf", mediaType: "application/pdf", size: 9, destination: "/pdf", detail: nil, icon: "file"
                          )) == nil, "missing %PDF- signature rejected")
    expect(MacPDFDocument(name: "Report.pdf", mediaType: "application/pdf", data: "").validatedBytes(matching: MacAttachment(
        id: "p3", name: "Report.pdf", mediaType: "application/pdf", size: 0, destination: "/pdf", detail: nil, icon: "file"
    )) == nil, "empty PDF bytes rejected")
    expect(MacPDFDocument(name: "Report.pdf", mediaType: "application/pdf", data: singlePDF.base64EncodedString()).validatedBytes(matching: MacAttachment(
                              id: "p4", name: "Report.pdf", mediaType: "application/pdf", size: singlePDF.count + 1, destination: "/pdf", detail: nil, icon: "file"
                          )) == nil, "byte length mismatch rejected")
    let singleResult = MacPDFRasterizer.render(data: singlePDF, pageIndex: 0, backingScale: 2.0, cancel: MacPDFCancelToken())
    guard case .success(let renderedSingle) = singleResult else {
        expect(false, "single-page PDF failed to render: \(singleResult)")
        return
    }
    expect(renderedSingle.pageCount == 1 && renderedSingle.pageIndex == 0, "single-page metadata")
    expect(renderedSingle.cgImage.width == 600 && renderedSingle.cgImage.height == 400, "single-page pixel dimensions")
    if let rgb = sampleCenterRGB(renderedSingle.cgImage) { expect(rgb.0 < 20 && rgb.1 > 235 && rgb.2 < 20, "single-page green center pixel (got \(rgb))") } else { expect(false, "could not sample single-page bitmap") }
    let multiPDF = makeTestPDF(width: 1536, height: 768, pages: [(1, 0, 0), (0, 0, 1), (0, 1, 0)])
    let expectedRGB: [(Int, Int, Int)] = [(255, 0, 0), (0, 0, 255), (0, 255, 0)]
    for (index, want) in expectedRGB.enumerated() {
        let res = MacPDFRasterizer.render(data: multiPDF, pageIndex: index, backingScale: 2.0, cancel: MacPDFCancelToken())
        guard case .success(let bitmap) = res else {
            expect(false, "multi-page PDF page \(index) failed: \(res)")
            continue
        }
        expect(bitmap.pageCount == 3 && bitmap.pageIndex == index, "multi-page count and index \(index)")
        expect(bitmap.cgImage.width == 1536 && bitmap.cgImage.height == 768, "multi-page scaled pixel dimensions")
        if let got = sampleCenterRGB(bitmap.cgImage) { expect(abs(got.0 - want.0) < 20 && abs(got.1 - want.1) < 20 && abs(got.2 - want.2) < 20, "page \(index) center color \(got) matches \(want)") } else {
            expect(false, "could not sample multi-page bitmap")
        }
    }
    if case .failure(.pageOutOfBounds) = MacPDFRasterizer.render(data: multiPDF, pageIndex: -1, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else {
        expect(false, "negative page index must fail with pageOutOfBounds")
    }
    if case .failure(.pageOutOfBounds) = MacPDFRasterizer.render(data: multiPDF, pageIndex: 3, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else {
        expect(false, "page index past end must fail with pageOutOfBounds")
    }
    let rotatedPDF = makeTestPDF(width: 400, height: 200, pages: [(0, 0, 1)], rotation: 90)
    if case .success(let rotatedBitmap) = MacPDFRasterizer.render(data: rotatedPDF, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {
        expect(rotatedBitmap.cgImage.width == 200 && rotatedBitmap.cgImage.height == 400, "90-degree rotated page swaps rendered dimensions")
        if let rgb = sampleCenterRGB(rotatedBitmap.cgImage) { expect(rgb.0 < 20 && rgb.1 < 20 && rgb.2 > 235, "rotated page center pixel is blue (got \(rgb))") } else { expect(false, "could not sample rotated bitmap") }
    } else { expect(false, "rotated PDF failed to render") }
    if case .failure(.invalid) = MacPDFRasterizer.render(data: Data(), pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else { expect(false, "empty bytes must fail with invalid") }
    if case .failure(.invalid) = MacPDFRasterizer.render(data: Data("not pdf".utf8), pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else { expect(false, "non-PDF bytes must fail with invalid") }
    let oversized = Data("%PDF-".utf8) + Data(count: MacPDFBounds.maxBytes)
    if case .failure(.invalid) = MacPDFRasterizer.render(data: oversized, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else { expect(false, "oversized PDF bytes must fail with invalid") }
    let corrupt = Data("%PDF-1.4\ninvalid objects\n%%EOF\n".utf8)
    if case .failure(let err) = MacPDFRasterizer.render(data: corrupt, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) { expect(err == .unreadable || err == .empty, "corrupt PDF rejected cleanly") } else {
        expect(false, "corrupt PDF must be rejected")
    }
    let zeroPage = makeZeroPageTestPDF()
    if case .failure(let err) = MacPDFRasterizer.render(data: zeroPage, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {
        expect(err == .empty || err == .unreadable, "zero-page PDF rejected cleanly")
    } else { expect(false, "zero-page PDF must be rejected") }
    let lockedPDF = makeEncryptedTestPDF(userPassword: "secret", ownerPassword: "owner")
    if case .failure(.encrypted) = MacPDFRasterizer.render(data: lockedPDF, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else { expect(false, "password-locked PDF must fail with encrypted") }
    let ownerEncryptedPDF = makeEncryptedTestPDF(userPassword: nil, ownerPassword: "owner")
    if case .failure(.encrypted) = MacPDFRasterizer.render(data: ownerEncryptedPDF, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else { expect(false, "owner-encrypted PDF must fail with encrypted") }
    let hugePage = makeTestPDF(width: 20000, height: 100, pages: [(1, 0, 0)])
    if case .failure(.dimensionsOutOfBounds) = MacPDFRasterizer.render(data: hugePage, pageIndex: 0, backingScale: 1.0, cancel: MacPDFCancelToken()) {} else {
        expect(false, "oversized page dimensions must fail with dimensionsOutOfBounds")
    }
    let precancelled = MacPDFCancelToken()
    precancelled.cancel()
    if case .failure(.cancelled) = MacPDFRasterizer.render(data: singlePDF, pageIndex: 0, backingScale: 1.0, cancel: precancelled) {} else { expect(false, "pre-cancelled token must fail with cancelled") }
}
func checkPDFWiring() throws {
    let singlePDF = makeTestPDF(width: 300, height: 200, pages: [(0, 1, 0)])
    let multiPDF = makeTestPDF(width: 600, height: 400, pages: [(1, 0, 0), (0, 0, 1), (0, 1, 0)])
    let corruptPDF = Data("%PDF-1.4\ninvalid objects\n%%EOF\n".utf8)
    let nonPDF = Data("plain text pretending to be pdf".utf8)
    let emptyPDF = Data()
    let zeroPagePDF = makeZeroPageTestPDF()
    let lockedPDF = makeEncryptedTestPDF(userPassword: "secret", ownerPassword: "owner")
    func pdfAttachment(_ id: String, _ name: String, _ bytes: Data, _ route: String) -> [String: Any] {
        ["id": id, "name": name, "mediaType": "application/pdf", "size": bytes.count, "destination": route, "detail": "PDF document · \(bytes.count) B", "icon": "file"]
    }
    func pdfDocument(_ name: String, _ bytes: Data) -> [String: Any] { ["name": name, "mediaType": "application/pdf", "data": bytes.base64EncodedString()] }
    let cards: [[String: Any]] = [pdfAttachment("single", "Single.pdf", singlePDF, "/pdf/single"),
        pdfAttachment("multi", "Multi.pdf", multiPDF, "/pdf/multi"), pdfAttachment("corrupt", "Corrupt.pdf", corruptPDF, "/pdf/corrupt"),
        pdfAttachment("nonpdf", "NotPDF.pdf", nonPDF, "/pdf/nonpdf"), pdfAttachment("empty", "Empty.pdf", emptyPDF, "/pdf/empty"),
        pdfAttachment("zeropage", "ZeroPages.pdf", zeroPagePDF, "/pdf/zeropage"), pdfAttachment("locked", "Locked.pdf", lockedPDF, "/pdf/locked"), ]
    let form: [String: Any] = ["fields": [["key": "body", "label": "Body", "value": "", "kind": "multiline"]], "draft": ["key": "pdf-note", "changed": "Draft kept"]]
    let log = FileWireLog()
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ values: [String: Any]) throws -> String {
            try json(values.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let caps = hello?["capabilities"] as? [String: String]
            expect(caps?["pdf-preview/v1"] == "available", "AppKit hello advertises pdf-preview/v1")
            expect(hello?["components"] as? [String] == ["gofastr.media/v1"], "AppKit hello advertises gofastr.media/v1")
            return try reply(["connection": "pdf"])
        case "open":
            let route = input["route"] as! String
            var screen: [String: Any] = ["route": route, "title": route]
            switch route {
            case "/":
                screen["title"] = "PDF Fixture"
                screen["list"] = ["rows": [["id": "note", "title": "PDF Note", "destination": "/note"]]]
            case "/note":
                screen["title"] = "PDF Note"
                screen["form"] = form
                screen["attachments"] = cards
            case "/pdf/single":
                screen["title"] = "Single PDF"
                screen["filePreview"] = ["file": cards[0], "caption": "Single-page fixture", "pdf": pdfDocument("Single.pdf", singlePDF)]
            case "/pdf/multi":
                screen["title"] = "Multi PDF"
                let payload = try json(["preview": ["file": cards[1], "caption": "Three-page fixture", "pdf": pdfDocument("Multi.pdf", multiPDF)]])
                screen["components"] = [["id": "media", "name": "gofastr.media/v1", "payload": payload, "destinations": ["preview": route]]]
            case "/pdf/corrupt":
                screen["title"] = "Corrupt PDF"
                screen["filePreview"] = ["file": cards[2], "pdf": pdfDocument("Corrupt.pdf", corruptPDF)]
            case "/pdf/nonpdf":
                screen["title"] = "Not PDF"
                screen["filePreview"] = ["file": cards[3], "pdf": pdfDocument("NotPDF.pdf", nonPDF)]
            case "/pdf/empty":
                screen["title"] = "Empty PDF"
                screen["filePreview"] = ["file": cards[4], "pdf": pdfDocument("Empty.pdf", emptyPDF)]
            case "/pdf/zeropage":
                screen["title"] = "Zero Page PDF"
                screen["filePreview"] = ["file": cards[5], "pdf": pdfDocument("ZeroPages.pdf", zeroPagePDF)]
            case "/pdf/locked":
                screen["title"] = "Locked PDF"
                screen["filePreview"] = ["file": cards[6], "pdf": pdfDocument("Locked.pdf", lockedPDF)]
            default:
                expect(false, "unexpected PDF fixture route: " + route)
            }
            return try reply(["instance": "inst:" + route, "screen": screen])
        case "checkpoint":
            let values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"]!, "editor": ["baseline": ["body": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: filesTemp.path, title: "PDF Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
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
    func visibleLabels(in view: NSView) -> [String] {
        mediaViews(NSTextField.self, in: view).filter { !$0.isHiddenOrHasHiddenAncestor }.map(\.stringValue)
    }
    func sendKey(_ keyCode: UInt16, characters: String, to sheet: NSWindow) -> Bool {
        let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: sheet.windowNumber, context: nil, characters: characters,
                                     charactersIgnoringModifiers: characters, isARepeat: false, keyCode: keyCode)!
        return sheet.contentView?.performKeyEquivalent(with: event) == true
    }
    func closeSheet(_ sheet: NSWindow) { expect(sendKey(53, characters: "\u{1b}", to: sheet), "Escape closes the PDF preview sheet") }
    awaitUI("list loads PDF note row") { mediaViews(MacTableView.self, in: list.view).first?.numberOfRows == 1 }
    let table = mediaViews(MacTableView.self, in: list.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail loads PDF attachment cards") { button("Single.pdf", in: detail.view) != nil }
    let body = mediaViews(MacTextView.self, in: detail.view).first!
    expect(host.makeFirstResponder(body), "focus source editor")
    let unsaved = "Unsaved PDF draft"
    let selection = NSRange(location: 4, length: 5)
    body.string = unsaved
    body.setSelectedRange(selection)
    body.didChangeText()
    button("Single.pdf", in: detail.view)!.performClick(nil)
    awaitUI("single-page PDF sheet opens with explicit Preview PDF button") {
        guard let sheet = host.attachedSheet, sheet.title == "Single PDF", let content = sheet.contentView else { return false }
        return button("Preview PDF", in: content)?.isHiddenOrHasHiddenAncestor == false
    }
    let singleSheet = host.attachedSheet!
    let singleContent = singleSheet.contentView!
    let singlePreview = mediaViews(MacPDFPreviewView.self, in: singleContent).first!
    expect(!singlePreview.hasRetainedState && !singlePreview.isLoading, "showing single-page PDF sheet parses nothing before clicking Preview PDF")
    expect(!visibleLabels(in: singleContent).contains("Page 1 of 1"), "no page is rendered before clicking Preview PDF")
    button("Preview PDF", in: singleContent)!.performClick(nil)
    awaitUI("single-page PDF sheet renders after Preview PDF click") { visibleLabels(in: singleContent).contains("Page 1 of 1") }
    expect(button("Previous page", in: singleContent)?.isEnabled == false, "Previous page disabled on single-page PDF")
    expect(button("Next page", in: singleContent)?.isEnabled == false, "Next page disabled on single-page PDF")
    let singleImage = mediaViews(NSImageView.self, in: singleContent).first { $0.accessibilityLabel() == "Page 1 of 1" }
    expect(singleImage?.image?.isValid == true, "single-page PDF exposes accessible rasterized image")
    if let img = singleImage?.image, let rgb = sampleCenterRGB(img) { expect(rgb.0 < 20 && rgb.1 > 235 && rgb.2 < 20, "single-page sheet image is green (got \(rgb))") } else {
        expect(false, "could not read single-page sheet image pixels")
    }
    closeSheet(singleSheet)
    awaitUI("single-page sheet closes and restores source editor") { host.attachedSheet == nil && host.firstResponder === body }
    expect(!singlePreview.hasRetainedState, "closing single-page PDF sheet releases retained preview state")
    expect(body.string == unsaved && body.selectedRange() == selection && table.selectedRow == 0, "closing single-page PDF sheet preserves draft, selection, and row")
    button("Multi.pdf", in: detail.view)!.performClick(nil)
    awaitUI("multi-page PDF sheet opens with Preview PDF button") {
        guard let sheet = host.attachedSheet, sheet.title == "Multi PDF", let content = sheet.contentView else { return false }
        return button("Preview PDF", in: content)?.isHiddenOrHasHiddenAncestor == false
    }
    let multiSheet = host.attachedSheet!
    let multiContent = multiSheet.contentView!
    let multiPreview = mediaViews(MacPDFPreviewView.self, in: multiContent).first!
    expect(!multiPreview.hasRetainedState, "multi-page PDF sheet holds no state before clicking Preview PDF")
    button("Preview PDF", in: multiContent)!.performClick(nil)
    awaitUI("multi-page PDF sheet renders page 1") { visibleLabels(in: multiContent).contains("Page 1 of 3") }
    let prevButton = button("Previous page", in: multiContent)!
    let nextButton = button("Next page", in: multiContent)!
    func expectPage(_ label: String, color want: (Int, Int, Int), prevEnabled: Bool, nextEnabled: Bool) {
        awaitUI("multi-page reaches " + label) { visibleLabels(in: multiContent).contains(label) && !multiPreview.isLoading }
        expect(prevButton.isEnabled == prevEnabled, "Previous page enabled=\(prevEnabled) on \(label)")
        expect(nextButton.isEnabled == nextEnabled, "Next page enabled=\(nextEnabled) on \(label)")
        let view = mediaViews(NSImageView.self, in: multiContent).first { $0.accessibilityLabel() == label }
        expect(view?.image?.isValid == true, "accessible image for \(label)")
        if let img = view?.image, let got = sampleCenterRGB(img) { expect(abs(got.0 - want.0) < 20 && abs(got.1 - want.1) < 20 && abs(got.2 - want.2) < 20, "\(label) pixel \(got) matches \(want)") } else {
            expect(false, "could not sample \(label) image")
        }
    }
    expectPage("Page 1 of 3", color: (255, 0, 0), prevEnabled: false, nextEnabled: true)
    nextButton.performClick(nil)
    expectPage("Page 2 of 3", color: (0, 0, 255), prevEnabled: true, nextEnabled: true)
    expect(multiSheet.makeFirstResponder(nextButton), "focus Next page button before reaching last page")
    expect(sendKey(124, characters: "", to: multiSheet), "Right Arrow advances to page 3")
    expectPage("Page 3 of 3", color: (0, 255, 0), prevEnabled: true, nextEnabled: false)
    expect(multiSheet.firstResponder === prevButton, "focus moves to Previous page when Next disables at last page")
    expect(!sendKey(124, characters: "", to: multiSheet), "Right Arrow at last page does not advance past bounds")
    expect(sendKey(123, characters: "", to: multiSheet), "Left Arrow returns to page 2")
    expectPage("Page 2 of 3", color: (0, 0, 255), prevEnabled: true, nextEnabled: true)
    prevButton.performClick(nil)
    expectPage("Page 1 of 3", color: (255, 0, 0), prevEnabled: false, nextEnabled: true)
    closeSheet(multiSheet)
    awaitUI("multi-page sheet closes and restores source editor") { host.attachedSheet == nil && host.firstResponder === body }
    expect(!multiPreview.hasRetainedState, "closing multi-page PDF sheet releases retained preview state")
    expect(body.string == unsaved && body.selectedRange() == selection && table.selectedRow == 0, "closing multi-page PDF sheet preserves draft, selection, and row")
    let rejectedCases: [(card: String, title: String, expectedNotice: String)] = [("Corrupt.pdf", "Corrupt PDF", "PDF preview is unavailable for this file."),
        ("NotPDF.pdf", "Not PDF", "PDF preview is unavailable for this file."), ("Empty.pdf", "Empty PDF", "PDF preview is unavailable for this file."),
        ("ZeroPages.pdf", "Zero Page PDF", "PDF preview is unavailable for this file."), ("Locked.pdf", "Locked PDF", "PDF preview is unavailable for encrypted or password-protected files."), ]
    for item in rejectedCases {
        button(item.card, in: detail.view)!.performClick(nil)
        awaitUI("rejected PDF sheet opens with Preview PDF button for " + item.card) {
            guard let sheet = host.attachedSheet, sheet.title == item.title, let content = sheet.contentView else { return false }
            return button("Preview PDF", in: content)?.isHiddenOrHasHiddenAncestor == false
        }
        let sheet = host.attachedSheet!
        let content = sheet.contentView!
        let preview = mediaViews(MacPDFPreviewView.self, in: content).first!
        expect(!preview.hasRetainedState, "rejected PDF holds no state before clicking Preview PDF for " + item.card)
        button("Preview PDF", in: content)!.performClick(nil)
        awaitUI("rejected PDF sheet shows unavailable notice for " + item.card) { visibleLabels(in: content).contains(item.expectedNotice) }
        let shown = visibleLabels(in: content)
        expect(shown.contains(item.card), "file metadata stays visible for " + item.card)
        expect(!preview.hasRetainedState, "rejected PDF retains no state after failure for " + item.card)
        expect(!mediaViews(NSImageView.self, in: content).contains { !$0.isHiddenOrHasHiddenAncestor && $0.accessibilityLabel()?.hasPrefix("Page ") == true }, "no PDF page image shown for " + item.card)
        expect(button("Next page", in: content)?.isHiddenOrHasHiddenAncestor != false, "page controls stay hidden for " + item.card)
        closeSheet(sheet)
        awaitUI("rejected sheet closes cleanly for " + item.card) { host.attachedSheet == nil && host.firstResponder === body }
        expect(body.string == unsaved && body.selectedRange() == selection, "draft and selection survive rejected PDF " + item.card)
    }
}
func checkPDFWorkerPendingPayload() {
    let started = DispatchSemaphore(value: 0)
    let resume = DispatchSemaphore(value: 0)
    let worker = MacPDFWorker { data, index, _, _ in
        if index == 0 {
            started.signal()
            expect(resume.wait(timeout: .now() + 10) == .success, "release stalled PDF render")
        } else { expect(index == 6, "only the latest pending PDF reaches the decoder") }
        expect(data.count == MacPDFBounds.maxBytes, "decoder receives the submitted PDF payload")
        return .failure(.invalid)
    }
    func submit(_ index: Int, token: MacPDFCancelToken = MacPDFCancelToken(), done: @escaping (Result<MacPDFPageBitmap, MacPDFError>) -> Void = { _ in }) -> DispatchSemaphore {
        let released = DispatchSemaphore(value: 0)
        let count = MacPDFBounds.maxBytes
        let storage = UnsafeMutableRawPointer.allocate(byteCount: count, alignment: 1)
        storage.initializeMemory(as: UInt8.self, repeating: 0, count: count)
        let data = Data(bytesNoCopy: storage, count: count, deallocator: .custom { bytes, _ in
            bytes.deallocate()
            released.signal()
        })
        worker.render(data: data, pageIndex: index, backingScale: 1, cancel: token, done: done)
        return released
    }
    let running = submit(0)
    expect(started.wait(timeout: .now() + 5) == .success, "stall the first PDF render")
    var pending = submit(1)
    for index in 2...4 {
        let latest = submit(index)
        expect(pending.wait(timeout: .now()) == .success, "replacing a queued PDF releases its payload before the stalled render resumes")
        pending = latest
    }
    expect(pending.wait(timeout: .now()) == .timedOut && running.wait(timeout: .now()) == .timedOut, "worker retains only the running and latest pending PDF payloads")
    let cancelled = MacPDFCancelToken()
    let cancelledPayload = submit(5, token: cancelled)
    expect(pending.wait(timeout: .now()) == .success, "newly queued PDF replaces the previous payload")
    worker.cancel(cancelled)
    expect(cancelledPayload.wait(timeout: .now()) == .success, "cancelling pending PDF work releases its payload before the stalled render resumes")
    var finished = false
    let latest = submit(6) { result in
        if case .failure(.invalid) = result { finished = true }
    }
    worker.cancel(cancelled)
    expect(latest.wait(timeout: .now()) == .timedOut, "stale cancellation leaves the current pending payload intact")
    resume.signal()
    awaitUI("latest pending PDF finishes after the stalled render resumes") { finished }
}
func checkPDFMultiPreviewCoordination() throws {
    let pdfA = makeTestPDF(width: 300, height: 200, pages: [(1, 0, 0), (0, 0, 1)])
    let pdfB = makeTestPDF(width: 400, height: 200, pages: [(0, 1, 0), (1, 0, 0)])
    let pdfC = makeTestPDF(width: 240, height: 180, pages: [(0, 0, 1)])
    let lock = NSLock()
    var renderCount = 0
    var gateActive = false
    var lastToken: MacPDFCancelToken?
    var renderStarted = DispatchSemaphore(value: 0)
    var releaseRender = DispatchSemaphore(value: 0)
    let worker = MacPDFWorker(timeout: 30.0) { data, index, scale, cancel in
        lock.lock()
        renderCount += 1
        lastToken = cancel
        let shouldGate = gateActive
        lock.unlock()
        if shouldGate {
            renderStarted.signal()
            expect(releaseRender.wait(timeout: .now() + 20) == .success, "release the stalled multi-preview render")
        }
        return MacPDFRasterizer.render(data: data, pageIndex: index, backingScale: scale, cancel: cancel)
    }
    func pdfAttachment(_ id: String, _ name: String, _ bytes: Data, _ route: String) -> [String: Any] {
        ["id": id, "name": name, "mediaType": "application/pdf", "size": bytes.count, "destination": route, "detail": "PDF document · \(bytes.count) B", "icon": "file"]
    }
    func pdfDocument(_ name: String, _ bytes: Data) -> [String: Any] { ["name": name, "mediaType": "application/pdf", "data": bytes.base64EncodedString()] }
    let cardA = pdfAttachment("a", "A.pdf", pdfA, "/multi")
    let cardB = pdfAttachment("b", "B.pdf", pdfB, "/multi")
    let cardC = pdfAttachment("c", "C.pdf", pdfC, "/multi")
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        func reply(_ values: [String: Any]) throws -> String {
            try json(values.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            return try reply(["connection": "pdf-multi"])
        case "open":
            let route = input["route"] as! String
            var screen: [String: Any] = ["route": route, "title": route]
            switch route {
            case "/":
                screen["title"] = "Multi PDF List"
                screen["list"] = ["rows": [["id": "multi", "title": "Several PDFs", "destination": "/multi"], ["id": "other", "title": "No PDFs", "destination": "/other"], ]]
            case "/multi":
                screen["title"] = "Several PDFs"
                screen["form"] = ["fields": [["key": "due", "label": "Due", "value": "2026-01-15", "kind": "date"]]]
                screen["filePreview"] = ["file": cardA, "caption": "Preview A", "pdf": pdfDocument("A.pdf", pdfA)]
                let payloadB = try json(["preview": ["file": cardB, "caption": "Preview B", "pdf": pdfDocument("B.pdf", pdfB)]])
                let payloadC = try json(["preview": ["file": cardC, "caption": "Preview C", "pdf": pdfDocument("C.pdf", pdfC)]])
                screen["components"] = [["id": "media-b", "name": "gofastr.media/v1", "payload": payloadB, "destinations": ["preview": "/multi"]],
                    ["id": "media-c", "name": "gofastr.media/v1", "payload": payloadC, "destinations": ["preview": "/multi"]], ]
            case "/other":
                screen["title"] = "No PDFs"
            default:
                expect(false, "unexpected multi-PDF route: " + route)
            }
            return try reply(["instance": "m:" + route, "screen": screen])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), pdfWorker: worker)
    renderer.start(directory: filesTemp.path, title: "Multi PDF Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        lock.lock()
        gateActive = false
        lock.unlock()
        releaseRender.signal()
        releaseRender.signal()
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
    func visibleLabels(in view: NSView) -> [String] {
        mediaViews(NSTextField.self, in: view).filter { !$0.isHiddenOrHasHiddenAncestor }.map(\.stringValue)
    }
    func sendKey(_ keyCode: UInt16, to window: NSWindow) -> Bool {
        let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: window.windowNumber, context: nil, characters: "",
                                     charactersIgnoringModifiers: "", isARepeat: false, keyCode: keyCode)!
        return window.contentView?.performKeyEquivalent(with: event) == true
    }
    awaitUI("multi-PDF list ready") { mediaViews(MacTableView.self, in: list.view).first?.numberOfRows == 2 }
    let table = mediaViews(MacTableView.self, in: list.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("three PDF viewers mounted on one screen") { mediaViews(MacPDFPreviewView.self, in: detail.view).count == 3 }
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    let viewers = mediaViews(MacPDFPreviewView.self, in: detail.view)
    let viewerA = viewers[0]
    let viewerB = viewers[1]
    let viewerC = viewers[2]
    lock.lock()
    let initialRenders = renderCount
    lock.unlock()
    expect(initialRenders == 0, "showing a screen with 3 PDFs starts zero parses (got \(initialRenders))")
    for (idx, viewer) in viewers.enumerated() {
        expect(!viewer.hasRetainedState && !viewer.isLoading && viewer.pageCount == 0, "viewer \(idx) holds no decoded bytes or bitmap before clicking Preview PDF")
        expect(button("Preview PDF", in: viewer)?.isHiddenOrHasHiddenAncestor == false, "viewer \(idx) exposes explicit Preview PDF button")
        expect(!mediaViews(NSImageView.self, in: viewer).contains { !$0.isHiddenOrHasHiddenAncestor && $0.image != nil }, "viewer \(idx) shows no bitmap before clicking Preview PDF")
    }
    button("Preview PDF", in: viewerA)!.performClick(nil)
    awaitUI("viewer A loads page 1 of 2") { visibleLabels(in: viewerA).contains("Page 1 of 2") && !viewerA.isLoading }
    lock.lock()
    let rendersAfterA = renderCount
    lock.unlock()
    expect(rendersAfterA == 1, "clicking Preview PDF on viewer A starts exactly one parse (got \(rendersAfterA))")
    expect(viewerA.hasRetainedState && !viewerB.hasRetainedState && !viewerC.hasRetainedState, "only viewer A holds active state after previewing A")
    if let imgA = mediaViews(NSImageView.self, in: viewerA).first?.image, let rgb = sampleCenterRGB(imgA) { expect(rgb.0 > 235 && rgb.1 < 20 && rgb.2 < 20, "viewer A page 1 is red (got \(rgb))") } else {
        expect(false, "viewer A should hold a rasterized page 1 image")
    }
    let datePicker = mediaViews(NSDatePicker.self, in: detail.view).first!
    expect(host.makeFirstResponder(datePicker), "focus NSDatePicker outside PDF viewer")
    expect(!sendKey(124, to: host), "Right Arrow does not steal keys from focused NSDatePicker")
    expect(!sendKey(121, to: host), "Page Down does not steal keys from focused NSDatePicker")
    expect(viewerA.currentPageIndex == 0, "viewer A stays on page 1 when NSDatePicker is focused")
    expect(host.makeFirstResponder(table), "focus table in list pane")
    expect(!sendKey(121, to: host), "Page Down does not steal keys from focused table in another pane")
    expect(viewerA.currentPageIndex == 0, "viewer A stays on page 1 when table is focused")
    let nextA = button("Next page", in: viewerA)!
    expect(host.makeFirstResponder(nextA), "focus Next page button inside viewer A")
    expect(sendKey(124, to: host), "Right Arrow advances viewer A when first responder is inside viewer A")
    awaitUI("viewer A advances to page 2 of 2") { visibleLabels(in: viewerA).contains("Page 2 of 2") && !viewerA.isLoading }
    expect(viewerA.currentPageIndex == 1, "viewer A moved to page 2")
    button("Preview PDF", in: viewerB)!.performClick(nil)
    awaitUI("viewer B loads page 1 of 2") { visibleLabels(in: viewerB).contains("Page 1 of 2") && !viewerB.isLoading }
    expect(!viewerA.hasRetainedState, "switching to viewer B clears viewer A's document and bitmap")
    expect(button("Preview PDF", in: viewerA)?.isHiddenOrHasHiddenAncestor == false, "viewer A restores Preview PDF button when cleared")
    expect(mediaViews(NSImageView.self, in: viewerA).allSatisfy { $0.image == nil && $0.isHidden }, "viewer A releases its page bitmap when cleared")
    expect(viewerB.hasRetainedState && !viewerC.hasRetainedState, "only viewer B keeps active state")
    if let imgB = mediaViews(NSImageView.self, in: viewerB).first?.image, let rgb = sampleCenterRGB(imgB) { expect(rgb.0 < 20 && rgb.1 > 235 && rgb.2 < 20, "viewer B page 1 is green (got \(rgb))") } else {
        expect(false, "viewer B should hold a rasterized page 1 image")
    }
    renderStarted = DispatchSemaphore(value: 0)
    releaseRender = DispatchSemaphore(value: 0)
    lock.lock()
    gateActive = true
    lock.unlock()
    button("Preview PDF", in: viewerC)!.performClick(nil)
    expect(!viewerB.hasRetainedState, "starting viewer C immediately clears viewer B")
    expect(renderStarted.wait(timeout: .now() + 5) == .success, "viewer C in-flight render started")
    lock.lock()
    let tokenC = lastToken
    let rendersWhileStalled = renderCount
    gateActive = false
    lock.unlock()
    for (viewer, byteCount) in [(viewerA, pdfA.count), (viewerC, pdfC.count), (viewerB, pdfB.count), (viewerC, pdfC.count), (viewerA, pdfA.count), (viewerB, pdfB.count)] {
        button("Preview PDF", in: viewer)!.performClick(nil)
        expect(tokenC?.isCancelled == true, "switching viewers cancels the stalled render")
        expect(viewer.isLoading && viewers.filter(\.hasRetainedState) == [viewer], "only the newly selected viewer retains state")
        expect(worker.pendingByteCount == byteCount, "only the newly selected PDF waits behind the stalled render")
    }
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("leaving the screen dismisses the PDF viewers") { mediaViews(MacPDFPreviewView.self, in: detail.view).isEmpty }
    expect(!viewers.contains(where: \.hasRetainedState), "dismissal clears all PDF viewer state")
    expect(worker.pendingByteCount == 0, "dismissal releases the waiting payload before PDFKit resumes")
    lock.lock()
    let rendersAtDismissal = renderCount
    lock.unlock()
    expect(rendersAtDismissal == rendersWhileStalled, "no waiting PDF rendered before dismissal")
    releaseRender.signal()
}
func checkPDFCancellationAndCleanup() throws {
    let validPDF = makeTestPDF(width: 240, height: 160, pages: [(1, 0, 0), (0, 0, 1)])
    let lock = NSLock()
    var lastToken: MacPDFCancelToken?
    var renderStarted = DispatchSemaphore(value: 0)
    var releaseRender = DispatchSemaphore(value: 0)
    let gatedWorker = MacPDFWorker(timeout: 10.0) { data, index, scale, cancel in
        lock.lock()
        lastToken = cancel
        lock.unlock()
        renderStarted.signal()
        _ = releaseRender.wait(timeout: .now() + 10)
        return MacPDFRasterizer.render(data: data, pageIndex: index, backingScale: scale, cancel: cancel)
    }
    let pdfCard: [String: Any] = ["id": "slow", "name": "Slow.pdf", "mediaType": "application/pdf", "size": validPDF.count, "destination": "/pdf/slow", "detail": "PDF document · \(validPDF.count) B", "icon": "file"]
    let pdfDoc: [String: Any] = ["name": "Slow.pdf", "mediaType": "application/pdf", "data": validPDF.base64EncodedString()]
    let form: [String: Any] = ["fields": [["key": "body", "label": "Body", "value": "", "kind": "multiline"]], "draft": ["key": "cancel-note", "changed": "Draft kept"]]
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        func reply(_ values: [String: Any]) throws -> String {
            try json(values.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            return try reply(["connection": "pdf-cancel"])
        case "open":
            let route = input["route"] as! String
            var screen: [String: Any] = ["route": route, "title": route]
            switch route {
            case "/":
                screen["title"] = "Cancel Fixture"
                screen["list"] = ["rows": [["id": "note", "title": "Draft", "destination": "/note"], ["id": "direct", "title": "Direct PDF", "destination": "/pdf/slow"]]]
                screen["actions"] = [["id": "appSheet", "label": "Sheet", "icon": "info"]]
            case "/note":
                screen["title"] = "Draft"
                screen["form"] = form
                screen["attachments"] = [pdfCard]
            case "/app-sheet":
                screen["title"] = "Owner Sheet"
                screen["attachments"] = [pdfCard]
            case "/pdf/slow":
                screen["title"] = "Slow PDF"
                screen["filePreview"] = ["file": pdfCard, "pdf": pdfDoc]
            default:
                expect(false, "unexpected cancel route: " + route)
            }
            return try reply(["instance": "c:" + route, "screen": screen])
        case "checkpoint":
            let values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"]!, "editor": ["baseline": ["body": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false, ]])
        case "complete":
            return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/app-sheet"]]])
        default:
            return try reply([:])
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), pdfWorker: gatedWorker)
    renderer.start(directory: filesTemp.path, title: "Cancel Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releaseRender.signal()
        releaseRender.signal()
        releaseRender.signal()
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
    func visibleLabels(in view: NSView) -> [String] {
        mediaViews(NSTextField.self, in: view).filter { !$0.isHiddenOrHasHiddenAncestor }.map(\.stringValue)
    }
    awaitUI("cancel fixture list ready") { mediaViews(MacTableView.self, in: list.view).first?.numberOfRows == 2 }
    let table = mediaViews(MacTableView.self, in: list.view).first!
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("cancel fixture editor ready") { button("Slow.pdf", in: detail.view) != nil }
    let body = mediaViews(MacTextView.self, in: detail.view).first!
    expect(host.makeFirstResponder(body), "focus editor before in-flight cancellation")
    body.string = "Keep me safe"
    body.setSelectedRange(NSRange(location: 5, length: 2))
    body.didChangeText()
    button("Slow.pdf", in: detail.view)!.performClick(nil)
    awaitUI("slow PDF sheet opens with Preview PDF button") {
        guard let sheet = host.attachedSheet, let content = sheet.contentView else { return false }
        return button("Preview PDF", in: content)?.isHiddenOrHasHiddenAncestor == false
    }
    let sheet = host.attachedSheet!
    let previewView = mediaViews(MacPDFPreviewView.self, in: sheet.contentView!).first!
    expect(!previewView.hasRetainedState, "slow PDF sheet does not start render before Preview PDF click")
    button("Preview PDF", in: sheet.contentView!)!.performClick(nil)
    awaitUI("slow PDF sheet shows loading status") { visibleLabels(in: sheet.contentView!).contains("Loading PDF page…") }
    expect(renderStarted.wait(timeout: .now() + 5) == .success, "background PDF worker started")
    let escape = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: sheet.windowNumber, context: nil, characters: "\u{1b}",
                                  charactersIgnoringModifiers: "\u{1b}", isARepeat: false, keyCode: 53)!
    expect(sheet.contentView?.performKeyEquivalent(with: escape) == true, "Escape closes sheet during render")
    awaitUI("sheet dismissed during in-flight render and editor focus restored") { host.attachedSheet == nil && host.firstResponder === body }
    lock.lock()
    let firstToken = lastToken
    lock.unlock()
    expect(firstToken?.isCancelled == true, "dismissing preview sheet cancels in-flight PDF render")
    expect(!previewView.hasRetainedState, "dismissing preview sheet clears retained PDF state")
    expect(body.string == "Keep me safe" && body.selectedRange() == NSRange(location: 5, length: 2), "draft and selection preserved after cancelling in-flight PDF render")
    releaseRender.signal()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    expect(host.attachedSheet == nil && !previewView.hasRetainedState, "late cancelled render does not reinstall state")
    renderStarted = DispatchSemaphore(value: 0)
    releaseRender = DispatchSemaphore(value: 0)
    let show = host.toolbar!.items.first { $0.label == "Sheet" }!
    expect(NSApp.sendAction(show.action!, to: show.target, from: show), "open owning app sheet")
    awaitUI("owning app sheet presented") { host.attachedSheet?.title == "Owner Sheet" }
    let ownerSheet = host.attachedSheet!
    button("Slow.pdf", in: ownerSheet.contentView!)!.performClick(nil)
    awaitUI("nested PDF preview sheet presented") { ownerSheet.attachedSheet?.title == "Slow PDF" }
    let nestedContent = ownerSheet.attachedSheet!.contentView!
    let nestedPreview = mediaViews(MacPDFPreviewView.self, in: nestedContent).first!
    button("Preview PDF", in: nestedContent)!.performClick(nil)
    expect(renderStarted.wait(timeout: .now() + 5) == .success, "nested PDF worker started")
    host.endSheet(ownerSheet)
    awaitUI("owning app sheet ended") { host.attachedSheet == nil }
    lock.lock()
    let secondToken = lastToken
    lock.unlock()
    expect(secondToken?.isCancelled == true && !nestedPreview.hasRetainedState, "losing owning app sheet cancels and clears nested PDF preview")
    releaseRender.signal()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    renderStarted = DispatchSemaphore(value: 0)
    releaseRender = DispatchSemaphore(value: 0)
    let standaloneWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 420, height: 320), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    standaloneWindow.isReleasedWhenClosed = false
    let attachment = MacAttachment(id: "w1", name: "Slow.pdf", mediaType: "application/pdf", size: validPDF.count, destination: "/pdf/slow", detail: nil, icon: "file")
    let doc = MacPDFDocument(name: "Slow.pdf", mediaType: "application/pdf", data: validPDF.base64EncodedString())
    let windowPreview = MacPDFPreviewView(pdf: doc, matching: attachment, worker: gatedWorker)
    standaloneWindow.contentView = windowPreview
    expect(!windowPreview.hasRetainedState, "standalone preview holds no state before Preview PDF click")
    button("Preview PDF", in: windowPreview)!.performClick(nil)
    expect(renderStarted.wait(timeout: .now() + 5) == .success, "standalone window PDF worker started")
    standaloneWindow.contentView = nil
    standaloneWindow.close()
    lock.lock()
    let thirdToken = lastToken
    lock.unlock()
    expect(thirdToken?.isCancelled == true && !windowPreview.hasRetainedState, "removing preview from closed owner window cancels and releases retained state")
    releaseRender.signal()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    let timeoutStarted = DispatchSemaphore(value: 0)
    let timeoutRelease = DispatchSemaphore(value: 0)
    var timeoutToken: MacPDFCancelToken?
    let slowWorker = MacPDFWorker(timeout: 0.05) { data, index, scale, cancel in
        lock.lock()
        timeoutToken = cancel
        lock.unlock()
        timeoutStarted.signal()
        _ = timeoutRelease.wait(timeout: .now() + 5)
        return MacPDFRasterizer.render(data: data, pageIndex: index, backingScale: scale, cancel: cancel)
    }
    let timeoutPreview = MacPDFPreviewView(pdf: doc, matching: attachment, worker: slowWorker)
    button("Preview PDF", in: timeoutPreview)!.performClick(nil)
    expect(timeoutStarted.wait(timeout: .now() + 5) == .success, "timeout worker started")
    awaitUI("timeout cancels render and reports error") { visibleLabels(in: timeoutPreview).contains("Could not preview this PDF page.") }
    lock.lock()
    let timedOut = timeoutToken?.isCancelled == true
    lock.unlock()
    expect(timedOut, "timeout cancels the active token")
    let retry = button("Preview PDF", in: timeoutPreview)!
    for _ in 0..<3 {
        expect(NSApp.sendAction(retry.action!, to: retry.target, from: retry), "retry a stalled PDF render")
        expect(slowWorker.pendingByteCount == validPDF.count, "retry occupies the waiting slot")
        awaitUI("queued retry times out and releases its payload before PDFKit resumes") {
            !timeoutPreview.hasRetainedState && slowWorker.pendingByteCount == 0
                && visibleLabels(in: timeoutPreview).contains("Could not preview this PDF page.")
        }
    }
    weak var releasedPreview: MacPDFPreviewView?
    autoreleasepool {
        let detached = MacPDFPreviewView(pdf: doc, matching: attachment, worker: slowWorker)
        releasedPreview = detached
        let previewButton = button("Preview PDF", in: detached)!
        expect(NSApp.sendAction(previewButton.action!, to: previewButton.target, from: previewButton), "queue a PDF render for a detached viewer")
        expect(slowWorker.pendingByteCount == validPDF.count, "detached viewer occupies the waiting slot")
    }
    expect(releasedPreview == nil && slowWorker.pendingByteCount == 0, "losing a detached viewer releases its queued payload before PDFKit resumes")
    timeoutRelease.signal()
    RunLoop.main.run(until: Date().addingTimeInterval(0.05))
    expect(!timeoutPreview.hasRetainedState, "timed-out initial load retains no PDF state")
}
`

const printChecks = `
import PDFKit
final class PrintTerminateGuard: NSObject, NSApplicationDelegate {
    var terminateRequests = 0
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        terminateRequests += 1
        return .terminateCancel
    }
}
func makePrintPDFData(pages: Int, size: NSSize = NSSize(width: 612, height: 792), userPassword: String? = nil, ownerPassword: String? = nil
) -> Data {
    let data = NSMutableData()
    var box = CGRect(origin: .zero, size: size)
    var aux: [CFString: Any] = [:]
    if let userPassword { aux[kCGPDFContextUserPassword] = userPassword }
    if let ownerPassword { aux[kCGPDFContextOwnerPassword] = ownerPassword }
    guard let consumer = CGDataConsumer(data: data as CFMutableData), let ctx = CGContext(consumer: consumer, mediaBox: &box, aux.isEmpty ? nil : aux as CFDictionary) else {
        fatalError("could not create test PDF context")
    }
    for page in 0..<pages {
        ctx.beginPDFPage(nil)
        ctx.setFillColor(CGColor(gray: 0.15, alpha: 1))
        ctx.fill(CGRect(x: 36, y: 36 + CGFloat(page % 10), width: 120, height: 24))
        ctx.endPDFPage()
    }
    ctx.closePDF()
    return data as Data
}
func makeZeroPagePDFData() -> Data {
    func xrefEntry(_ offset: Int) -> String {
        let digits = String(offset)
        return String(repeating: "0", count: max(0, 10 - digits.count)) + digits + " 00000 n \n"
    }
    var out = "%PDF-1.4\n"
    let obj1 = out.utf8.count
    out += "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"
    let obj2 = out.utf8.count
    out += "2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n"
    let xref = out.utf8.count
    out += "xref\n0 3\n0000000000 65535 f \n"
    out += xrefEntry(obj1)
    out += xrefEntry(obj2)
    out += "trailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n\(xref)\n%%EOF\n"
    return Data(out.utf8)
}
func padPDFToExactSize(_ pdf: Data, target: Int) -> Data {
    precondition(pdf.count <= target)
    guard pdf.count < target else { return pdf }
    let trailer = Data("\n".utf8)
    let padCount = target - pdf.count - trailer.count
    var out = pdf
    out.append(contentsOf: trailer)
    if padCount > 0 {
        out.append(contentsOf: Data(repeating: 0x25, count: padCount)) // '%' comments after %%EOF
    }
    return out
}
func checkPrintAdapter() throws {
    func decodePrint(_ json: String) throws -> MacPrintRequest { try JSONDecoder().decode(MacPrintRequest.self, from: Data(json.utf8)) }
    func printJSON(operation: Any? = nil, name: String? = "Quarterly Report.pdf", mediaType: String? = "application/pdf",
        data: String? = makePrintPDFData(pages: 1).base64EncodedString(), extraPDF: [String: Any] = [:], extraRoot: [String: Any] = [:]
    ) throws -> String {
        var pdfObj: [String: Any] = extraPDF
        if let name { pdfObj["name"] = name }
        if let mediaType { pdfObj["mediaType"] = mediaType }
        if let data { pdfObj["data"] = data }
        var rootObj: [String: Any] = extraRoot
        rootObj["pdf"] = pdfObj
        if let operation { rootObj["operation"] = operation }
        let raw = try JSONSerialization.data(withJSONObject: rootObj)
        return String(decoding: raw, as: UTF8.self)
    }
    let onePage = makePrintPDFData(pages: 1)
    let threePages = makePrintPDFData(pages: 3)
    let maxPagesPDF = makePrintPDFData(pages: MacPrintRequest.maxPages)
    let tooManyPagesPDF = makePrintPDFData(pages: MacPrintRequest.maxPages + 1)
    let exactLimitPDF = padPDFToExactSize(onePage, target: MacPrintRequest.maxBytes)
    let overLimitPDF = padPDFToExactSize(onePage, target: MacPrintRequest.maxBytes + 1)
    let maxDimPDF = makePrintPDFData(pages: 1, size: NSSize(width: MacPrintRequest.maxPageDimension, height: MacPrintRequest.maxPageDimension))
    let overDimPDF = makePrintPDFData(pages: 1, size: NSSize(width: MacPrintRequest.maxPageDimension + 1, height: 792))
    let lockedPDF = makePrintPDFData(pages: 1, userPassword: "secret", ownerPassword: "owner")
    let encryptedOnlyPDF = makePrintPDFData(pages: 1, ownerPassword: "owner")
    let zeroPagePDF = makeZeroPagePDFData()
    expect(PDFDocument(data: lockedPDF)?.isEncrypted == true && PDFDocument(data: lockedPDF)?.isLocked == true, "locked fixture is encrypted and locked")
    expect(PDFDocument(data: encryptedOnlyPDF)?.isEncrypted == true, "owner-password fixture is encrypted")
    expect((PDFDocument(data: zeroPagePDF)?.pageCount ?? 0) == 0, "zero-page fixture has no pages")
    expect(MacPrintRequest.validateDocument(PDFDocument()) == nil, "explicit zero-page PDFDocument is rejected")
    expect(PDFDocument(data: exactLimitPDF)?.pageCount == 1, "exact 1 MiB PDF parses with one page")
    let validThree = try decodePrint(try printJSON(name: "Quarterly Report.pdf", data: threePages.base64EncodedString()))
    let validatedThree = validThree.validated()
    expect(validatedThree != nil && validatedThree?.pageCount == 3 && validatedThree?.name == "Quarterly Report.pdf", "valid three-page PDF passes validation")
    expect(try decodePrint(try printJSON(operation: "pdf")).validated() != nil, "explicit pdf operation passes validation")
    expect(try decodePrint(try printJSON(data: exactLimitPDF.base64EncodedString())).validated() != nil, "exact 1 MiB PDF passes validation")
    expect(try decodePrint(try printJSON(data: maxPagesPDF.base64EncodedString())).validated()?.pageCount == MacPrintRequest.maxPages, "exact 64-page PDF passes validation")
    expect(try decodePrint(try printJSON(data: maxDimPDF.base64EncodedString())).validated() != nil, "exact 16384-pt page dimension passes validation")
    let maxName = String(repeating: "a", count: 196) + ".pdf"
    expect(try decodePrint(try printJSON(name: maxName)).validated()?.name == maxName, "200-byte canonical filename passes validation")
    expect(try decodePrint(try printJSON(name: "R\u{00E9}sum\u{00E9} 2026.pdf")).validated() != nil, "Unicode leaf filename passes validation")
    for invalidJSON in [try printJSON(operation: "html"), try printJSON(operation: ""), try printJSON(operation: 42),
        try printJSON(extraRoot: ["extra": true]), try printJSON(extraPDF: ["path": "/etc/passwd"]), #"{}"#, #"{"pdf":"not-an-object"}"#,
        #"{"pdf":null}"#, try printJSON(name: nil), try printJSON(mediaType: nil), try printJSON(data: nil), ] { expect(try decodePrint(invalidJSON).validated() == nil, "reject invalid request shape \(invalidJSON)") }
    for badMediaType in ["", "text/plain", "application/PDF", "application/pdf; charset=utf-8", "application/octet-stream"] {
        expect(try decodePrint(try printJSON(mediaType: badMediaType)).validated() == nil, "reject mediaType \(badMediaType.debugDescription)")
    }
    for badName in ["", ".", "..", "../escape.pdf", "..\\escape.pdf", "dir/report.pdf", "dir\\report.pdf", "a:b.pdf", "a*b.pdf", "a?b.pdf", "bad\nname.pdf", "bad\u{0000}name.pdf", "bad\tname.pdf",
                    " leading.pdf", "trailing.pdf ", "trailing.", "CON.pdf", "nul.pdf", "COM1.pdf", "LPT\u{00B2}.pdf", String(repeating: "a", count: 197) + ".pdf"] {
        expect(try decodePrint(try printJSON(name: badName)).validated() == nil, "reject filename \(badName.debugDescription)")
    }
    for badBase64 in ["", "not!base64", "JVBE Ri0x", "JVBERi0", "JVBERi0xLjQ\n="] {
        expect(try decodePrint(try printJSON(data: badBase64)).validated() == nil, "reject invalid base64 \(badBase64.debugDescription)")
    }
    for (label, bytes) in [("oversized bytes", overLimitPDF), ("non-PDF bytes", Data("Hello, world! Not a PDF.".utf8)), ("corrupt PDF with signature", Data("%PDF-1.4\nnot actually valid pdf content".utf8)),
        ("encrypted and locked PDF", lockedPDF), ("encrypted owner-password PDF", encryptedOnlyPDF), ("zero-page PDF", zeroPagePDF), ("too many pages", tooManyPagesPDF), ("oversized page dimensions", overDimPDF), ] {
        expect(try decodePrint(try printJSON(data: bytes.base64EncodedString())).validated() == nil, "reject \(label)")
    }
    let presentation = MacPrint.makePresentation(for: validatedThree!)
    expect(presentation != nil, "builds a real PDFKit NSPrintOperation")
    expect(presentation!.jobTitle == "Quarterly Report.pdf" && presentation!.operation.jobTitle == "Quarterly Report.pdf", "sets jobTitle from canonical leaf filename")
    expect(presentation!.pageCount == 3 && presentation!.document.pageCount == 3, "retains in-memory PDFDocument page count")
    expect(presentation!.operation.showsPrintPanel && presentation!.operation.showsProgressPanel, "shows both print panel and progress panel")
    expect(presentation!.operation.printInfo.horizontalPagination == .fit && presentation!.operation.printInfo.verticalPagination == .fit &&
           presentation!.operation.printInfo.isHorizontallyCentered && presentation!.operation.printInfo.isVerticallyCentered, "configures fit pagination and centering")
    expect(presentation!.operation.view != nil, "attaches PDFKit print view")
    var bridgeResults: [MacPrintPresentationResult] = []
    let completeBridge = MacPrintOperationBridge { bridgeResults.append($0) }
    completeBridge.printOperationDidRun(presentation!.operation, success: true, contextInfo: nil)
    completeBridge.printOperationDidRun(presentation!.operation, success: false, contextInfo: nil)
    let failedBridge = MacPrintOperationBridge { bridgeResults.append($0) }
    let operation = presentation!.operation
    operation.printInfo.jobDisposition = .spool
    failedBridge.printOperationDidRun(operation, success: false, contextInfo: nil)
    operation.printInfo.jobDisposition = .cancel
    failedBridge.printOperationDidRun(operation, success: false, contextInfo: nil)
    let cancelBridge = MacPrintOperationBridge { bridgeResults.append($0) }
    cancelBridge.printOperationDidRun(operation, success: false, contextInfo: nil)
    let cancelledEarlyBridge = MacPrintOperationBridge { bridgeResults.append($0) }
    cancelledEarlyBridge.cancel(on: nil)
    cancelledEarlyBridge.printOperationDidRun(presentation!.operation, success: true, contextInfo: nil)
    expect(bridgeResults == [.completed, .failed, .cancelled], "didRun distinguishes submission failure from confirmed cancellation and settles once")
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 320, height: 220), styleMask: .titled, backing: .buffered, defer: false)
    let otherWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 150), styleMask: .titled, backing: .buffered, defer: false)
    owner.orderFront(nil)
    otherWindow.orderFront(nil)
    defer {
        owner.orderOut(nil)
        otherWindow.orderOut(nil)
    }
    var foreground = true
    var activeFinish: ((MacPrintPresentationResult) -> Void)?
    var presented: [(presentation: MacPrintPresentation, owner: NSWindow)] = []
    var cancelCalls = 0
    let adapter = MacPrint(isForeground: { _ in foreground }) { pres, win, finish in
        presented.append((pres, win))
        activeFinish = finish
        return { cancelCalls += 1 }
    }
    var outcomes: [MacServiceOutcome] = []
    func record(_ outcome: MacServiceOutcome) { outcomes.append(outcome) }
    let corruptMarker = "%PDF-1.4\nSECRET_MARKER_BYTES"
    let corruptReq = try decodePrint(try printJSON(name: "secret-doc.pdf", data: Data(corruptMarker.utf8).base64EncodedString()))
    adapter.show(corruptReq, on: owner, done: record)
    expect(presented.isEmpty && outcomes.count == 1 && outcomes[0].status == .failed, "invalid PDF settles failed without presenting")
    expect(!outcomes[0].message.contains("%PDF-") && !outcomes[0].message.contains("SECRET_MARKER") && !outcomes[0].message.contains("secret-doc.pdf"), "failure message never echoes PDF bytes or filename")
    foreground = false
    adapter.show(validThree, on: owner, done: record)
    expect(presented.isEmpty && outcomes.last?.status == .denied, "non-foreground window returns denied without presenting")
    foreground = true
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 1 && presented[0].owner === owner && presented[0].presentation.jobTitle == "Quarterly Report.pdf", "valid print opens modal presentation on owning window")
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 1 && outcomes.last?.status == .failed, "concurrent print request fails cleanly without disturbing active operation")
    adapter.ownerLost(otherWindow)
    expect(cancelCalls == 0 && outcomes.count == 3, "unrelated window loss does not cancel active print")
    let firstFinish = activeFinish!
    firstFinish(.completed)
    firstFinish(.failed) // late callback must be ignored
    expect(outcomes.count == 4 && outcomes.last?.status == .completed && outcomes.last?.message == "Print job submitted.", "completion settles one-shot and ignores late callbacks")
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 2, "next print starts after completion")
    activeFinish!(.cancelled)
    expect(outcomes.last?.status == .cancelled && outcomes.last?.message == "Printing cancelled.", "user cancellation settles cancelled")
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 3, "next print starts after cancellation")
    activeFinish!(.failed)
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "Could not confirm print submission.", "operation failure settles failed")
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 4, "print starts before owner loss")
    let lateFinish = activeFinish!
    let beforeLoss = outcomes.count
    adapter.ownerLost(owner)
    lateFinish(.completed)
    expect(cancelCalls == 1 && outcomes.count == beforeLoss + 1 && outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message,
           "owner loss cancels print operation once and ignores late completion")
    owner.orderOut(nil)
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 4 && outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message, "hidden owner cannot present print panel")
}
func checkPrintWiring(in dir: URL) throws -> Data {
    let log = FileWireLog()
    let admitFirst = DispatchSemaphore(value: 0)
    let validPDF = makePrintPDFData(pages: 2)
    let printPayload: [String: Any] = ["id": "print", "print": ["pdf": ["name": "Invoice 42.pdf", "mediaType": "application/pdf", "data": validPDF.base64EncodedString(), ], ], ]
    let badPrintPayload: [String: Any] = ["id": "print-bad", "print": ["pdf": ["name": "../secret.pdf", "mediaType": "application/pdf", "data": validPDF.base64EncodedString(), ], ], ]
    let root = #"{"route":"/","title":"Printing","actions":[{"id":"print","label":"Print PDF","primary":true},{"id":"bad","label":"Print Bad","icon":"file"},{"id":"sheet","label":"Open Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Note","kind":"multiline","value":""}]}}"#
    let sheet = #"{"route":"/sheet","title":"Attachment","actions":[{"id":"print","label":"Print PDF","primary":true}]}"#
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
            let hello = input["hello"] as! [String: Any]
            let caps = hello["capabilities"] as! [String: String]
            let ops = hello["operations"] as! [String: [String]]
            expect(caps["print/v1"] == "available" && ops["print/v1"] == ["pdf"], "AppKit hello advertises print/v1 with pdf operation")
            return try reply(["connection": "conn-print"])
        case "open":
            let isRoot = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((isRoot ? root : sheet).utf8))
            return try reply(["screen": screen, "instance": isRoot ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actionKinds[request] = action
            return try reply(["response": ["version": 1, "service": printPayload]])
        case "complete":
            if actionKinds[request] == "sheet" { return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]]) }
            if actionKinds[request] == "print" || actionKinds[request] == "bad" {
                admitted += 1
                if admitted == 1 { expect(admitFirst.wait(timeout: .now() + 5) == .success, "release first print admission") }
                let payload = actionKinds[request] == "bad" ? badPrintPayload : printPayload
                return try reply(["serviceId": "print-admitted-\(admitted)", "response": ["version": 1, "service": payload]])
            }
            expect(observations[request] != nil, "print settlement uses the service-result requestId")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] { expect(first == wire, "print transport retry is byte-identical") } else { observations[request] = wire }
            if !lostFirstResult {
                expect(input["serviceId"] as? String == "print-admitted-1", "print result uses Go's opaque admission")
                lostFirstResult = true
                throw MacFailure(message: "Simulated lost print result acknowledgement")
            }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    var presentations: [(presentation: MacPrintPresentation, owner: NSWindow, bridge: MacPrintOperationBridge)] = []
    var cancelCalls = 0
    var foreground = true
    let macPrint = MacPrint(present: { pres, owner, finish in
        let bridge = MacPrintOperationBridge(finish: finish)
        presentations.append((pres, owner, bridge))
        return {
            cancelCalls += 1
            bridge.cancel(on: nil)
        }
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), printer: macPrint, isForeground: { _ in foreground })
    renderer.start(directory: dir.path, title: "Print Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func item(_ label: String) -> NSToolbarItem? { host.toolbar?.items.first { $0.label == label } }
    func click(_ label: String) {
        let button = item(label)!
        expect(NSApp.sendAction(button.action!, to: button.target, from: button), "dispatch \(label)")
    }
    func shows(_ status: String) -> Bool {
        mediaViews(NSTextField.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == status }
    }
    func result(_ index: Int) -> [String: Any] { log.matching("service-result")[index] }
    func outcome(_ index: Int) -> [String: String] { result(index)["serviceResult"] as! [String: String] }
    func didRun(_ index: Int, success: Bool, disposition: NSPrintInfo.JobDisposition = .spool) {
        let (presentation, _, bridge) = presentations[index]
        presentation.operation.printInfo.jobDisposition = disposition
        bridge.printOperationDidRun(presentation.operation, success: success, contextInfo: nil)
    }
    awaitUI("print controls are mounted") { item("Print PDF") != nil }
    expect(presentations.isEmpty, "launch does not print")
    let body = mediaViews(MacTextView.self, in: host.contentView!).first!
    expect(host.makeFirstResponder(body), "focus live draft before printing")
    body.string = "Unsaved print draft"
    body.didChangeText()
    let selection = NSRange(location: 2, length: 5)
    body.setSelectedRange(selection)
    click("Print PDF")
    awaitUI("print waits for Go admission") { log.matching("complete").count == 1 }
    expect(presentations.isEmpty, "no print panel before Go admission")
    admitFirst.signal()
    awaitUI("show admitted print panel") { presentations.count == 1 }
    expect(presentations[0].owner === host && presentations[0].presentation.jobTitle == "Invoice 42.pdf" && presentations[0].presentation.pageCount == 2, "admitted print attaches to owning window with real PDFDocument")
    click("Print PDF")
    expect(log.matching("action").count == 1, "a second click cannot preempt an active print panel")
    expect(host.makeFirstResponder(nil), "clear first responder during modal sheet")
    didRun(0, success: true)
    didRun(0, success: false) // late callback ignored
    awaitUI("print completion settles after lost acknowledgement") { shows("Print job submitted.") }
    expect(log.matching("service-result").count == 2 && presentations.count == 1, "retries print service-result once without reopening print panel")
    expect(outcome(0) == ["status": "completed", "message": "Print job submitted."], "completed print reports job submission")
    expect(result(0)["values"] as? [String: String] == ["body": "Unsaved print draft"], "print result carries live draft values")
    expect(body.string == "Unsaved print draft" && body.selectedRange() == selection && host.firstResponder === body, "print completion restores first responder, selection, and draft")
    click("Print PDF")
    awaitUI("open print panel for cancellation") { presentations.count == 2 }
    expect(host.makeFirstResponder(nil), "clear first responder before cancel")
    didRun(1, success: false, disposition: .cancel)
    awaitUI("print cancellation settles") { log.matching("service-result").count == 3 && shows(outcome(2)["message"]!) }
    expect(body.string == "Unsaved print draft" && body.selectedRange() == selection && host.firstResponder === body, "print cancellation preserves draft, selection, and focus")
    click("Print PDF")
    awaitUI("open print panel for failure") { presentations.count == 3 }
    expect(host.makeFirstResponder(nil), "clear first responder before failure")
    didRun(2, success: false)
    awaitUI("print failure settles") { log.matching("service-result").count == 4 && shows(outcome(3)["message"]!) }
    expect(body.string == "Unsaved print draft" && body.selectedRange() == selection && host.firstResponder === body, "print failure preserves draft, selection, and focus")
    foreground = false
    click("Print PDF")
    awaitUI("non-foreground print settles denied") { shows("Printing requires the active foreground window.") }
    expect(log.matching("service-result").count == 5 && outcome(4)["status"] == "denied" && presentations.count == 3 && body.string == "Unsaved print draft" && host.firstResponder === body,
           "non-foreground window returns denied without opening print panel")
    foreground = true
    click("Print Bad")
    awaitUI("invalid print settles failed") { shows("Could not prepare the PDF for printing.") }
    expect(log.matching("service-result").count == 6 && outcome(5)["status"] == "failed" && presentations.count == 3, "invalid PDF settles failed without opening print panel")
    click("Open Sheet")
    awaitUI("open app sheet for print") { host.attachedSheet != nil }
    let sheetOwner = host.attachedSheet!
    let sheetController = sheetOwner.contentViewController as! MacSheetController
    sheetController.onAction?("print")
    awaitUI("show print panel on app sheet") { presentations.count == 4 }
    expect(presentations[3].owner === sheetOwner, "app sheet owns its print panel")
    host.endSheet(sheetOwner)
    awaitUI("sheet owner loss settles print before closing sheet") { log.matching("close").count == 1 }
    didRun(3, success: true)
    expect(cancelCalls == 1 && log.matching("service-result").count == 7 && outcome(6)["status"] == "cancelled" && result(6)["instance"] as? String == "sheet",
           "sheet dismissal cancels print once and sends cancelled to sheet before close")
    click("Print PDF")
    awaitUI("open print panel before stop") { presentations.count == 5 }
    renderer.stop()
    expect(cancelCalls == 2, "stop() cancels active print operation")
    awaitUI("stop cancellation settles") { log.matching("service-result").count == 8 }
    expect(outcome(7)["status"] == "cancelled", "stop() settles active print as cancelled")
    didRun(4, success: false, disposition: .cancel)
    let closeLog = FileWireLog()
    var closeCancels = 0
    var closePresentations = 0
    let closeBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        closeLog.record(input)
        switch input["kind"] as! String {
        case "hello": return try reply(["connection": "conn-close"])
        case "open":
            let screen = try JSONSerialization.jsonObject(with: Data(root.utf8))
            return try reply(["screen": screen, "instance": "root-close"])
        case "action":
            return try reply(["response": ["version": 1]])
        case "complete":
            if closeLog.matching("service-result").isEmpty { return try reply(["serviceId": "print-close-1", "response": ["version": 1, "service": printPayload]]) }
            return try reply(["response": ["version": 1]])
        case "service-result":
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })
    let closePrinter = MacPrint(present: { _, _, _ in
        closePresentations += 1
        return { closeCancels += 1 }
    })
    let terminateGuard = PrintTerminateGuard()
    let previousDelegate = NSApp.delegate
    NSApp.delegate = terminateGuard
    defer { NSApp.delegate = previousDelegate }
    let closeRenderer = GofastrMacRenderer(backend: closeBackend, filePanel: MacFilePanel(), printer: closePrinter, isForeground: { _ in true })
    closeRenderer.start(directory: dir.path, title: "Print Close Fixture")
    let closeHost = NSApp.windows.first { $0.delegate === closeRenderer }!
    defer { closeHost.orderOut(nil); closeRenderer.stop() }
    awaitUI("close fixture mounts Print PDF") { closeHost.toolbar?.items.first { $0.label == "Print PDF" } != nil }
    let closeItem = closeHost.toolbar!.items.first { $0.label == "Print PDF" }!
    expect(NSApp.sendAction(closeItem.action!, to: closeItem.target, from: closeItem), "dispatch Print PDF on close fixture")
    awaitUI("close fixture opens print panel") { closePresentations == 1 }
    closeRenderer.windowWillClose(Notification(name: NSWindow.willCloseNotification, object: closeHost))
    awaitUI("windowWillClose cancels print and settles") { closeLog.matching("service-result").count == 1 }
    let closeOutcome = closeLog.matching("service-result")[0]["serviceResult"] as! [String: String]
    expect(closeCancels == 1 && closeOutcome["status"] == "cancelled", "windowWillClose cancels active print and settles cancelled")
    return try JSONSerialization.data(withJSONObject: [result(2), result(3)])
}
`
