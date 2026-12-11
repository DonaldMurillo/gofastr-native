package macos

import (
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

func TestAppKitPrintBoundsMatchGoPolicy(t *testing.T) {
	source, err := Sources.ReadFile("GofastrMacPrint.swift")
	if err != nil {
		t.Fatal(err)
	}
	parseSwiftInt := func(name string) int {
		t.Helper()
		re := regexp.MustCompile(`static\s+let\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^\r\n/]+)`)
		match := re.FindSubmatch(source)
		if len(match) != 2 {
			t.Fatalf("GofastrMacPrint.swift missing %s declaration", name)
		}
		expr := regexp.MustCompile(`\s+`).ReplaceAllString(string(match[1]), "")
		if shift := regexp.MustCompile(`^(\d+)<<(\d+)$`).FindStringSubmatch(expr); len(shift) == 3 {
			base, err1 := strconv.Atoi(shift[1])
			exp, err2 := strconv.Atoi(shift[2])
			if err1 == nil && err2 == nil {
				return base << exp
			}
		}
		val, err := strconv.Atoi(expr)
		if err != nil {
			t.Fatalf("could not parse Swift %s expression %q: %v", name, expr, err)
		}
		return val
	}
	if got := parseSwiftInt("maxPages"); got != winhost.PrintPageLimit {
		t.Fatalf("MacPrintRequest.maxPages = %d, want shared Go PrintPageLimit %d", got, winhost.PrintPageLimit)
	}
	if got := parseSwiftInt("maxBytes"); got != files.MaxBytes {
		t.Fatalf("MacPrintRequest.maxBytes = %d, want shared Go files.MaxBytes %d (%s)", got, files.MaxBytes, fmt.Sprintf("1 << 20"))
	}
}

// Drive real PDFKit document parsing, NSPrintOperation construction, and
// AppKit window/sheet print wiring with a controlled modal presentation seam.
const printChecks = `
import PDFKit

final class PrintTerminateGuard: NSObject, NSApplicationDelegate {
    var terminateRequests = 0
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        terminateRequests += 1
        return .terminateCancel
    }
}

func makePrintPDFData(
    pages: Int,
    size: NSSize = NSSize(width: 612, height: 792),
    userPassword: String? = nil,
    ownerPassword: String? = nil
) -> Data {
    let data = NSMutableData()
    var box = CGRect(origin: .zero, size: size)
    var aux: [CFString: Any] = [:]
    if let userPassword { aux[kCGPDFContextUserPassword] = userPassword }
    if let ownerPassword { aux[kCGPDFContextOwnerPassword] = ownerPassword }
    guard let consumer = CGDataConsumer(data: data as CFMutableData),
          let ctx = CGContext(consumer: consumer, mediaBox: &box, aux.isEmpty ? nil : aux as CFDictionary) else {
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
    // Minimal structurally valid PDF with /Count 0 and exact xref offsets.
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
    func decodePrint(_ json: String) throws -> MacPrintRequest {
        try JSONDecoder().decode(MacPrintRequest.self, from: Data(json.utf8))
    }
    func printJSON(
        operation: Any? = nil,
        name: String? = "Quarterly Report.pdf",
        mediaType: String? = "application/pdf",
        data: String? = makePrintPDFData(pages: 1).base64EncodedString(),
        extraPDF: [String: Any] = [:],
        extraRoot: [String: Any] = [:]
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

    // Confirm fixtures genuinely exercise PDFKit encryption and page-count parsing.
    expect(PDFDocument(data: lockedPDF)?.isEncrypted == true && PDFDocument(data: lockedPDF)?.isLocked == true,
           "locked fixture is encrypted and locked")
    expect(PDFDocument(data: encryptedOnlyPDF)?.isEncrypted == true,
           "owner-password fixture is encrypted")
    expect((PDFDocument(data: zeroPagePDF)?.pageCount ?? 0) == 0,
           "zero-page fixture has no pages")
    expect(MacPrintRequest.validateDocument(PDFDocument()) == nil,
           "explicit zero-page PDFDocument is rejected")
    expect(PDFDocument(data: exactLimitPDF)?.pageCount == 1,
           "exact 1 MiB PDF parses with one page")

    // Valid requests: omitted operation (nativeui.PrintRequest wire shape), explicit "pdf", multi-page,
    // exact 1 MiB ceiling, exact 64-page ceiling, exact 16384-pt dimension ceiling, and 200-byte UTF-8 name.
    let validThree = try decodePrint(try printJSON(name: "Quarterly Report.pdf", data: threePages.base64EncodedString()))
    let validatedThree = validThree.validated()
    expect(validatedThree != nil && validatedThree?.pageCount == 3 && validatedThree?.name == "Quarterly Report.pdf",
           "valid three-page PDF passes validation")
    expect(try decodePrint(try printJSON(operation: "pdf")).validated() != nil,
           "explicit pdf operation passes validation")
    expect(try decodePrint(try printJSON(data: exactLimitPDF.base64EncodedString())).validated() != nil,
           "exact 1 MiB PDF passes validation")
    expect(try decodePrint(try printJSON(data: maxPagesPDF.base64EncodedString())).validated()?.pageCount == MacPrintRequest.maxPages,
           "exact 64-page PDF passes validation")
    expect(try decodePrint(try printJSON(data: maxDimPDF.base64EncodedString())).validated() != nil,
           "exact 16384-pt page dimension passes validation")
    let maxName = String(repeating: "a", count: 196) + ".pdf"
    expect(try decodePrint(try printJSON(name: maxName)).validated()?.name == maxName,
           "200-byte canonical filename passes validation")
    expect(try decodePrint(try printJSON(name: "R\u{00E9}sum\u{00E9} 2026.pdf")).validated() != nil,
           "Unicode leaf filename passes validation")

    // Invalid operations, unknown fields, malformed shapes.
    for invalidJSON in [
        try printJSON(operation: "html"),
        try printJSON(operation: ""),
        try printJSON(operation: 42),
        try printJSON(extraRoot: ["extra": true]),
        try printJSON(extraPDF: ["path": "/etc/passwd"]),
        #"{}"#,
        #"{"pdf":"not-an-object"}"#,
        #"{"pdf":null}"#,
        try printJSON(name: nil),
        try printJSON(mediaType: nil),
        try printJSON(data: nil),
    ] {
        expect(try decodePrint(invalidJSON).validated() == nil, "reject invalid request shape \(invalidJSON)")
    }

    // Invalid media types (must match "application/pdf" exactly).
    for badMediaType in ["", "text/plain", "application/PDF", "application/pdf; charset=utf-8", "application/octet-stream"] {
        expect(try decodePrint(try printJSON(mediaType: badMediaType)).validated() == nil,
               "reject mediaType \(badMediaType.debugDescription)")
    }

    // Invalid filenames/titles.
    for badName in ["", ".", "..", "../escape.pdf", "..\\escape.pdf", "dir/report.pdf", "dir\\report.pdf",
                    "a:b.pdf", "a*b.pdf", "a?b.pdf", "bad\nname.pdf", "bad\u{0000}name.pdf", "bad\tname.pdf",
                    " leading.pdf", "trailing.pdf ", "trailing.", "CON.pdf", "nul.pdf", "COM1.pdf", "LPT\u{00B2}.pdf",
                    String(repeating: "a", count: 197) + ".pdf"] {
        expect(try decodePrint(try printJSON(name: badName)).validated() == nil,
               "reject filename \(badName.debugDescription)")
    }

    // Invalid base64, oversized bytes, non-PDF bytes, corrupt PDF, encrypted/locked, zero-page, >64 pages, >16384pt.
    for badBase64 in ["", "not!base64", "JVBE Ri0x", "JVBERi0", "JVBERi0xLjQ\n="] {
        expect(try decodePrint(try printJSON(data: badBase64)).validated() == nil,
               "reject invalid base64 \(badBase64.debugDescription)")
    }
    for (label, bytes) in [
        ("oversized bytes", overLimitPDF),
        ("non-PDF bytes", Data("Hello, world! Not a PDF.".utf8)),
        ("corrupt PDF with signature", Data("%PDF-1.4\nnot actually valid pdf content".utf8)),
        ("encrypted and locked PDF", lockedPDF),
        ("encrypted owner-password PDF", encryptedOnlyPDF),
        ("zero-page PDF", zeroPagePDF),
        ("too many pages", tooManyPagesPDF),
        ("oversized page dimensions", overDimPDF),
    ] {
        expect(try decodePrint(try printJSON(data: bytes.base64EncodedString())).validated() == nil,
               "reject \(label)")
    }

    // Real PDFKit NSPrintOperation construction.
    let presentation = MacPrint.makePresentation(for: validatedThree!)
    expect(presentation != nil, "builds a real PDFKit NSPrintOperation")
    expect(presentation!.jobTitle == "Quarterly Report.pdf" &&
           presentation!.operation.jobTitle == "Quarterly Report.pdf",
           "sets jobTitle from canonical leaf filename")
    expect(presentation!.pageCount == 3 && presentation!.document.pageCount == 3,
           "retains in-memory PDFDocument page count")
    expect(presentation!.operation.showsPrintPanel && presentation!.operation.showsProgressPanel,
           "shows both print panel and progress panel")
    expect(presentation!.operation.printInfo.horizontalPagination == .fit &&
           presentation!.operation.printInfo.verticalPagination == .fit &&
           presentation!.operation.printInfo.isHorizontallyCentered &&
           presentation!.operation.printInfo.isVerticallyCentered,
           "configures fit pagination and centering")
    expect(presentation!.operation.view != nil, "attaches PDFKit print view")

    // Direct MacPrintOperationBridge selector tests.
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
    expect(bridgeResults == [.completed, .failed, .cancelled],
           "didRun distinguishes submission failure from confirmed cancellation and settles once")

    // Adapter lifecycle tests with injectable presentation seam.
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 320, height: 220),
                         styleMask: .titled, backing: .buffered, defer: false)
    let otherWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 150),
                               styleMask: .titled, backing: .buffered, defer: false)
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

    // 1. Invalid PDF never constructs or presents print UI and never echoes PDF bytes/filename.
    let corruptMarker = "%PDF-1.4\nSECRET_MARKER_BYTES"
    let corruptReq = try decodePrint(try printJSON(name: "secret-doc.pdf", data: Data(corruptMarker.utf8).base64EncodedString()))
    adapter.show(corruptReq, on: owner, done: record)
    expect(presented.isEmpty && outcomes.count == 1 && outcomes[0].status == .failed,
           "invalid PDF settles failed without presenting")
    expect(!outcomes[0].message.contains("%PDF-") && !outcomes[0].message.contains("SECRET_MARKER") &&
           !outcomes[0].message.contains("secret-doc.pdf"),
           "failure message never echoes PDF bytes or filename")

    // 2. Non-foreground owner is rejected with denied without presenting.
    foreground = false
    adapter.show(validThree, on: owner, done: record)
    expect(presented.isEmpty && outcomes.last?.status == .denied,
           "non-foreground window returns denied without presenting")
    foreground = true

    // 3. Completion + concurrent busy rejection while active.
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 1 && presented[0].owner === owner && presented[0].presentation.jobTitle == "Quarterly Report.pdf",
           "valid print opens modal presentation on owning window")
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 1 && outcomes.last?.status == .failed,
           "concurrent print request fails cleanly without disturbing active operation")
    // ownerLost on an unrelated window must not disturb the active print.
    adapter.ownerLost(otherWindow)
    expect(cancelCalls == 0 && outcomes.count == 3, "unrelated window loss does not cancel active print")
    let firstFinish = activeFinish!
    firstFinish(.completed)
    firstFinish(.failed) // late callback must be ignored
    expect(outcomes.count == 4 && outcomes.last?.status == .completed && outcomes.last?.message == "Print job submitted.",
           "completion settles one-shot and ignores late callbacks")

    // 4. User cancellation.
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 2, "next print starts after completion")
    activeFinish!(.cancelled)
    expect(outcomes.last?.status == .cancelled && outcomes.last?.message == "Printing cancelled.",
           "user cancellation settles cancelled")

    // 5. Operation failure.
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 3, "next print starts after cancellation")
    activeFinish!(.failed)
    expect(outcomes.last?.status == .failed && outcomes.last?.message == "Could not confirm print submission.",
           "operation failure settles failed")

    // 6. Owner loss during active print invokes cancel hook, settles cancelled, and ignores late callback.
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 4, "print starts before owner loss")
    let lateFinish = activeFinish!
    let beforeLoss = outcomes.count
    adapter.ownerLost(owner)
    lateFinish(.completed)
    expect(cancelCalls == 1 && outcomes.count == beforeLoss + 1 &&
           outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message,
           "owner loss cancels print operation once and ignores late completion")

    // 7. Hidden window settles ownerLost without presenting.
    owner.orderOut(nil)
    adapter.show(validThree, on: owner, done: record)
    expect(presented.count == 4 && outcomes.last?.status == .cancelled && outcomes.last?.message == MacServiceOutcome.ownerLost.message,
           "hidden owner cannot present print panel")
}

func checkPrintWiring(in dir: URL) throws -> Data {
    let log = FileWireLog()
    let admitFirst = DispatchSemaphore(value: 0)
    let validPDF = makePrintPDFData(pages: 2)
    let printPayload: [String: Any] = [
        "id": "print",
        "print": [
            "pdf": [
                "name": "Invoice 42.pdf",
                "mediaType": "application/pdf",
                "data": validPDF.base64EncodedString(),
            ],
        ],
    ]
    let badPrintPayload: [String: Any] = [
        "id": "print-bad",
        "print": [
            "pdf": [
                "name": "../secret.pdf",
                "mediaType": "application/pdf",
                "data": validPDF.base64EncodedString(),
            ],
        ],
    ]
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
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { first, _ in first })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            let caps = hello["capabilities"] as! [String: String]
            let ops = hello["operations"] as! [String: [String]]
            expect(caps["print/v1"] == "available" && ops["print/v1"] == ["pdf"],
                   "AppKit hello advertises print/v1 with pdf operation")
            return try reply(["connection": "conn-print"])
        case "open":
            let isRoot = input["route"] as? String == "/"
            let screen = try JSONSerialization.jsonObject(with: Data((isRoot ? root : sheet).utf8))
            return try reply(["screen": screen, "instance": isRoot ? "root" : "sheet"])
        case "action":
            let action = input["action"] as! String
            actionKinds[request] = action
            // Raw action response must never open the print panel before admission.
            return try reply(["response": ["version": 1, "service": printPayload]])
        case "complete":
            if actionKinds[request] == "sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            }
            if actionKinds[request] == "print" || actionKinds[request] == "bad" {
                admitted += 1
                if admitted == 1 { expect(admitFirst.wait(timeout: .now() + 5) == .success, "release first print admission") }
                let payload = actionKinds[request] == "bad" ? badPrintPayload : printPayload
                return try reply(["serviceId": "print-admitted-\(admitted)", "response": ["version": 1, "service": payload]])
            }
            expect(observations[request] != nil, "print settlement uses the service-result requestId")
            return try reply(["response": ["version": 1]])
        case "service-result":
            if let first = observations[request] {
                expect(first == wire, "print transport retry is byte-identical")
            } else {
                observations[request] = wire
            }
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
    let renderer = GofastrMacRenderer(
        backend: backend,
        filePanel: MacFilePanel(),
        printer: macPrint,
        isForeground: { _ in foreground }
    )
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

    // 1. Wait for Go admission, verify real NSPrintOperation, lose first responder during sheet,
    // complete print, recover lost acknowledgement, and verify draft + focus + selection restoration.
    click("Print PDF")
    awaitUI("print waits for Go admission") { log.matching("complete").count == 1 }
    expect(presentations.isEmpty, "no print panel before Go admission")
    admitFirst.signal()
    awaitUI("show admitted print panel") { presentations.count == 1 }
    expect(presentations[0].owner === host && presentations[0].presentation.jobTitle == "Invoice 42.pdf" &&
           presentations[0].presentation.pageCount == 2,
           "admitted print attaches to owning window with real PDFDocument")
    // Clicking Print PDF again while busy is ignored.
    click("Print PDF")
    expect(log.matching("action").count == 1, "a second click cannot preempt an active print panel")
    // Simulate AppKit dropping first responder to the window while the modal sheet ran.
    expect(host.makeFirstResponder(nil), "clear first responder during modal sheet")
    didRun(0, success: true)
    didRun(0, success: false) // late callback ignored
    awaitUI("print completion settles after lost acknowledgement") { shows("Print job submitted.") }
    expect(log.matching("service-result").count == 2 && presentations.count == 1,
           "retries print service-result once without reopening print panel")
    expect(outcome(0) == ["status": "completed", "message": "Print job submitted."],
           "completed print reports job submission")
    expect(result(0)["values"] as? [String: String] == ["body": "Unsaved print draft"],
           "print result carries live draft values")
    expect(body.string == "Unsaved print draft" && body.selectedRange() == selection && host.firstResponder === body,
           "print completion restores first responder, selection, and draft")

    // 2. User cancellation preserves draft and restores focus.
    click("Print PDF")
    awaitUI("open print panel for cancellation") { presentations.count == 2 }
    expect(host.makeFirstResponder(nil), "clear first responder before cancel")
    didRun(1, success: false, disposition: .cancel)
    awaitUI("print cancellation settles") {
        log.matching("service-result").count == 3 && shows(outcome(2)["message"]!)
    }
    expect(body.string == "Unsaved print draft" &&
           body.selectedRange() == selection && host.firstResponder === body,
           "print cancellation preserves draft, selection, and focus")

    // 3. Operation failure preserves draft and restores focus.
    click("Print PDF")
    awaitUI("open print panel for failure") { presentations.count == 3 }
    expect(host.makeFirstResponder(nil), "clear first responder before failure")
    didRun(2, success: false)
    awaitUI("print failure settles") {
        log.matching("service-result").count == 4 && shows(outcome(3)["message"]!)
    }
    expect(body.string == "Unsaved print draft" &&
           body.selectedRange() == selection && host.firstResponder === body,
           "print failure preserves draft, selection, and focus")

    // 4. Non-foreground window settles denied without presenting and preserves draft/focus.
    foreground = false
    click("Print PDF")
    awaitUI("non-foreground print settles denied") { shows("Printing requires the active foreground window.") }
    expect(log.matching("service-result").count == 5 && outcome(4)["status"] == "denied" && presentations.count == 3 &&
           body.string == "Unsaved print draft" && host.firstResponder === body,
           "non-foreground window returns denied without opening print panel")
    foreground = true

    // 5. Invalid PDF payload settles failed without presenting.
    click("Print Bad")
    awaitUI("invalid print settles failed") { shows("Could not prepare the PDF for printing.") }
    expect(log.matching("service-result").count == 6 && outcome(5)["status"] == "failed" && presentations.count == 3,
           "invalid PDF settles failed without opening print panel")

    // 6. Sheet-owned print: owner loss on sheet dismissal cancels print and settles before close.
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
    expect(cancelCalls == 1 && log.matching("service-result").count == 7 &&
           outcome(6)["status"] == "cancelled" && result(6)["instance"] as? String == "sheet",
           "sheet dismissal cancels print once and sends cancelled to sheet before close")

    // 7. stop() cancels an active print operation on the main window.
    click("Print PDF")
    awaitUI("open print panel before stop") { presentations.count == 5 }
    renderer.stop()
    expect(cancelCalls == 2, "stop() cancels active print operation")
    awaitUI("stop cancellation settles") { log.matching("service-result").count == 8 }
    expect(outcome(7)["status"] == "cancelled", "stop() settles active print as cancelled")
    didRun(4, success: false, disposition: .cancel)

    // 8. windowWillClose cancels an active print operation on a dedicated renderer.
    let closeLog = FileWireLog()
    var closeCancels = 0
    var closePresentations = 0
    let closeBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        closeLog.record(input)
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { first, _ in first })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello": return try reply(["connection": "conn-close"])
        case "open":
            let screen = try JSONSerialization.jsonObject(with: Data(root.utf8))
            return try reply(["screen": screen, "instance": "root-close"])
        case "action":
            return try reply(["response": ["version": 1]])
        case "complete":
            if closeLog.matching("service-result").isEmpty {
                return try reply(["serviceId": "print-close-1", "response": ["version": 1, "service": printPayload]])
            }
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
    let closeRenderer = GofastrMacRenderer(
        backend: closeBackend,
        filePanel: MacFilePanel(),
        printer: closePrinter,
        isForeground: { _ in true }
    )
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
    expect(closeCancels == 1 && closeOutcome["status"] == "cancelled",
           "windowWillClose cancels active print and settles cancelled")

    return try JSONSerialization.data(withJSONObject: [result(2), result(3)])
}
`
