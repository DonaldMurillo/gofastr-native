package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestPDFPreviewAndPrintSwiftContract(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	samplePDF := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	doc := files.Document{Name: "report.pdf", MediaType: "application/pdf", Data: samplePDF}
	fixture := map[string]any{
		"preview": nativeui.FilePreview{
			File: nativeui.Attachment{
				ID:          "att-pdf",
				Name:        doc.Name,
				MediaType:   doc.MediaType,
				Size:        len(doc.Data),
				Destination: "/notes/1/files/att-pdf",
			},
			Caption:      "Private attachment",
			PreviewTitle: "PDF preview",
			PDF:          &doc,
		},
		"printRequest": nativeui.ServiceRequest{
			ID:    "print",
			Print: &nativeui.PrintRequest{PDF: doc},
		},
	}
	encoded, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(directory, "pdf-print-fixture.json")
	if err := os.WriteFile(fixturePath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	mediaSource, err := os.ReadFile("../../extension/media/GofastrMedia.swift")
	if err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(directory, "GofastrMedia.swift")
	if err := os.WriteFile(mediaPath, mediaSource, 0o600); err != nil {
		t.Fatal(err)
	}
	sources := append(swiftSources(t, directory, Sources, rendererSourceFiles...), mediaPath)
	compileRunChecks(
		t,
		directory,
		"pdf-print-checks",
		"import Foundation\nimport CoreGraphics\n"+draftDTOs(t)+pdfPrintChecks,
		"PDF preview and print Foundation checks do not compile",
		"PDF preview, printing policy, lifecycle, or legacy hello regression",
		append([]string{"-O"}, sources...),
		[]string{fixturePath},
	)
}

func TestPDFPreviewAndPrintUIKitSimulatorCompiles(t *testing.T) {
	directory := t.TempDir()
	arguments := uikitSimulatorArguments(t, directory, "-O", "-parse-as-library", "-emit-library", "-module-name", "GofastrPDFPrintChecks")
	arguments = append(arguments, swiftDirectorySources(t, directory, Sources)...)
	mediaSource, err := os.ReadFile("../../extension/media/GofastrMedia.swift")
	if err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(directory, "GofastrMedia.swift")
	if err := os.WriteFile(mediaPath, mediaSource, 0o600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(directory, "PDFPrintUIKitProbe.swift")
	if err := os.WriteFile(probe, []byte(`
import UIKit

func verifyPDFPreviewAndPrintTypes() {
    let preview = MobilePDFPreviewControl()
    preview.suspend()
    let presenter = UIKitPrintPresenter(anchorView: preview)
    let controller = MobilePrintController(presenter: presenter, isForegroundActive: { true })
    controller.cancel()
    _ = GofastrPrint.isPrintingAvailable
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	arguments = append(arguments, mediaPath, probe, "-o", filepath.Join(directory, "libGofastrPDFPrintChecks.dylib"))
	requireXcrun(t, "UIKit simulator build for PDF preview and printing must compile and link", arguments...)
}

func TestPDFPreviewAndPrintSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"pdf-preview/v1": "available"`,
			`if capabilities["print/v1"] == "available" { operations["print/v1"] = ["pdf"] }`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`if !preservePermissionPrompts { host.foreground.suspendPrint() }`,
			`makeWindow(MobileNativeWindow(windowScene: scene))`,
			`let pdf = MobilePDFPreviewControl()`,
			`self.updateFilePreview(model.filePreview)`,
			`self.pdfPreview?.resume()`,
			`host.command(["kind": "render-media", "instance": origin, "revision": bufferRevision])`,
			`let capabilities = routeCapabilities`, `guard capabilities != nil || duringStartup`,
			`host.foreground.cancelPrint(for: self)`,
		},
		"GofastrServiceRunner.swift": {
			`"print/v1": GofastrPrint.isPrintingAvailable ? "available" : "unavailable"`,
			`request.print != nil`,
			`if let printRequest = request.print { performPrint(printRequest, token: token); return }`,
			`if let printController { printController.cancel(); return }`,
			`UIKitPrintPresenter(anchorView: anchor)`,
		},
		"GofastrForeground.swift": {
			`func suspendPrint()`,
			`func cancelPrint(for source: UIViewController)`,
			`guard model.print != nil`,
		},
		"GofastrPDFPreview.swift": {
			`CGDataProvider`,
			`CGPDFDocument`,
			`!document.isEncrypted`,
			`context.drawPDFPage(page)`,
			`"Previous page"`,
			`"Next page"`,
			`native.pdf.page`,
			`native.pdf.previous`,
			`native.pdf.next`,
			`native.pdf.status`,
			`native.pdf.unavailable`,
		},
		"GofastrPrint.swift": {
			`protocol MobilePrintPresenter`,
			`UIPrintInteractionController.isPrintingAvailable`,
			`UIPrintInfo(dictionary: nil)`,
			`info.outputType = .general`,
			`controller.printingItem = pdfData`,
			`UIPrintInteractionController.shared.dismiss(animated: animated)`,
		},
	}, "%s is missing PDF preview or print wiring")

	for _, name := range []string{"GofastrPDFPreview.swift", "GofastrPrint.swift", "GofastrNative.swift", "GofastrFilePreview.swift"} {
		source := readSource(t, Sources, name)
		for _, forbidden := range []string{"import PDFKit", "PDFView"} {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s must not mount interactive %s", name, forbidden)
			}
		}
	}
	mediaSource, err := os.ReadFile("../../extension/media/GofastrMedia.swift")
	if err != nil {
		t.Fatal(err)
	}
	requireTokens(t, string(mediaSource), "GofastrMedia.swift is missing PDF preview wiring",
		`MobilePDFPreviewControl()`, `pdfPreview.update(media.preview)`, `pdfPreview.update(nil)`)
	for _, forbidden := range []string{"import PDFKit", "PDFView"} {
		if strings.Contains(string(mediaSource), forbidden) {
			t.Errorf("GofastrMedia.swift must not mount interactive %s", forbidden)
		}
	}
}

const pdfPrintChecks = `
private struct PDFPrintWireFixture: Decodable {
    let preview: MobileFilePreview
    let printRequest: MobileServiceRequest
}

private final class FakePrintPresenter: MobilePrintPresenter {
    var isPrintingAvailable: Bool
    var canPrint: Bool
    var presentReturns: Bool
    var presentedData: [Data] = []
    var presentedTitles: [String] = []
    var dismissCount = 0
    var pendingCompletion: ((MobilePrintOutcome) -> Void)?
    var onPresent: (() -> Void)?

    init(available: Bool = true, canPrint: Bool = true, presentReturns: Bool = true) {
        self.isPrintingAvailable = available
        self.canPrint = canPrint
        self.presentReturns = presentReturns
    }

    func canPrintData(_ data: Data) -> Bool { canPrint }

    func present(pdfData: Data, jobTitle: String, completion: @escaping (MobilePrintOutcome) -> Void) -> Bool {
        presentedData.append(pdfData)
        presentedTitles.append(jobTitle)
        guard presentReturns else { return false }
        pendingCompletion = completion
        onPresent?()
        return true
    }

    func dismiss(animated: Bool) {
        dismissCount += 1
    }
}

private func makeColoredPDF(pages: [(size: CGSize, r: CGFloat, g: CGFloat, b: CGFloat)]) -> Data {
    let data = NSMutableData()
    guard let consumer = CGDataConsumer(data: data as CFMutableData) else {
        preconditionFailure("failed to create CGDataConsumer")
    }
    var defaultBox = CGRect(origin: .zero, size: pages.first?.size ?? CGSize(width: 200, height: 200))
    guard let context = CGContext(consumer: consumer, mediaBox: &defaultBox, nil) else {
        preconditionFailure("failed to create PDF CGContext")
    }
    let rgb = CGColorSpaceCreateDeviceRGB()
    for page in pages {
        var box = CGRect(origin: .zero, size: page.size)
        let info = [kCGPDFContextMediaBox as String: Data(bytes: &box, count: MemoryLayout<CGRect>.size)] as CFDictionary
        context.beginPDFPage(info)
        let color = CGColor(colorSpace: rgb, components: [page.r, page.g, page.b, 1])!
        context.setFillColor(color)
        context.fill(CGRect(x: page.size.width * 0.25, y: page.size.height * 0.25, width: page.size.width * 0.5, height: page.size.height * 0.5))
        context.endPDFPage()
    }
    context.closePDF()
    return data as Data
}

private func buildSyntheticPDF(objects: [String], extraTrailer: String = "") -> Data {
    var text = "%PDF-1.4\n"
    var offsets: [Int] = [0]
    for (index, body) in objects.enumerated() {
        offsets.append(text.utf8.count)
        text += "\(index + 1) 0 obj\n\(body)\nendobj\n"
    }
    let xrefStart = text.utf8.count
    text += "xref\n0 \(objects.count + 1)\n"
    text += "0000000000 65535 f \n"
    for offset in offsets.dropFirst() {
        text += String(format: "%010d 00000 n \n", offset)
    }
    text += "trailer\n<< /Size \(objects.count + 1) /Root 1 0 R \(extraTrailer)>>\n"
    text += "startxref\n\(xrefStart)\n%%EOF\n"
    return Data(text.utf8)
}

private func samplePixelRGBA(_ image: CGImage, x: Int, y: Int) -> (UInt8, UInt8, UInt8, UInt8) {
    let width = image.width
    let height = image.height
    precondition(x >= 0 && x < width && y >= 0 && y < height)
    var buffer = [UInt8](repeating: 0, count: width * height * 4)
    let colorSpace = CGColorSpaceCreateDeviceRGB()
    guard let ctx = CGContext(
        data: &buffer,
        width: width,
        height: height,
        bitsPerComponent: 8,
        bytesPerRow: width * 4,
        space: colorSpace,
        bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
    ) else {
        preconditionFailure("could not read rendered CGImage pixels")
    }
    ctx.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
    let idx = (y * width + x) * 4
    return (buffer[idx], buffer[idx + 1], buffer[idx + 2], buffer[idx + 3])
}

private func check(_ condition: Bool, _ message: String, line: Int = #line) {
    if !condition {
        fputs("check failed at line \(line): \(message)\n", stderr)
        exit(1)
    }
}

@main
enum PDFPrintChecks {
    static func main() throws {
        let fixtureURL = URL(fileURLWithPath: CommandLine.arguments[1])
        let fixture = try JSONDecoder().decode(PDFPrintWireFixture.self, from: Data(contentsOf: fixtureURL))
        check(fixture.preview.pdf?.name == "report.pdf", "preview name")
        check(fixture.preview.pdf?.mediaType == "application/pdf", "preview mediaType")
        let decodedPreviewBytes = try MobilePDFValidation.validatePreviewBytes(fixture.preview)
        check(decodedPreviewBytes.starts(with: Data("%PDF-".utf8)), "preview PDF header")
        try fixture.printRequest.validate()

        // Commit on print request must be rejected.
        let commitPrint = MobileServiceRequest(
            id: "print-commit",
            notification: nil,
            share: nil,
            print: fixture.printRequest.print,
            clipboard: nil,
            audio: nil,
            incomingShare: nil,
            secureStorage: nil,
            location: nil,
            widget: nil,
            contacts: nil,
            authentication: nil,
            refresh: nil,
            commit: true
        )
        do {
            try commitPrint.validate()
            check(false, "print request with commit=true must be rejected")
        } catch {}

        // 1. Valid multi-page PDF parsing and static rasterization.
        let multiPage = makeColoredPDF(pages: [
            (CGSize(width: 200, height: 100), 1, 0, 0),
            (CGSize(width: 100, height: 200), 0, 0, 1)
        ])
        let doc = try MobilePDFValidation.openDocument(multiPage)
        check(doc.numberOfPages == 2, "multiPage count=\(doc.numberOfPages)")
        let page1 = try MobilePDFValidation.rasterize(document: doc, pageNumber: 1, maxPixelEdge: 2048, scale: 1.0)
        check(page1.pixelWidth == 200 && page1.pixelHeight == 100 && page1.pageCount == 2, "page1 dims \(page1.pixelWidth)x\(page1.pixelHeight)")
        let corner1 = samplePixelRGBA(page1.image, x: 2, y: 2)
        check(corner1 == (255, 255, 255, 255), "background must be opaque white, got \(corner1)")
        let center1 = samplePixelRGBA(page1.image, x: 100, y: 50)
        check(center1.0 > 200 && center1.1 < 30 && center1.2 < 30 && center1.3 == 255, "page 1 center must be red, got \(center1)")

        let page2 = try MobilePDFValidation.rasterize(document: doc, pageNumber: 2, maxPixelEdge: 2048, scale: 1.0)
        check(page2.pixelWidth == 100 && page2.pixelHeight == 200, "page2 dims \(page2.pixelWidth)x\(page2.pixelHeight)")
        let center2 = samplePixelRGBA(page2.image, x: 50, y: 100)
        check(center2.2 > 200 && center2.0 < 30 && center2.1 < 30 && center2.3 == 255, "page 2 center must be blue, got \(center2)")

        // 2. 2048 px raster cap on large (valid <= 16384 pt) page.
        let largeValid = makeColoredPDF(pages: [(CGSize(width: 4000, height: 2000), 0, 1, 0)])
        let largeDoc = try MobilePDFValidation.openDocument(largeValid)
        let largeRendered = try MobilePDFValidation.rasterize(document: largeDoc, pageNumber: 1, maxPixelEdge: 2048, scale: 2.0)
        check(largeRendered.pixelWidth == 2048 && largeRendered.pixelHeight == 1024, "expected 2048x1024, got \(largeRendered.pixelWidth)x\(largeRendered.pixelHeight)")

        // 3. Page navigation boundaries.
        var nav = MobilePDFPageNavigation(pageCount: 2)
        check(!nav.canGoPrevious && nav.canGoNext && nav.statusText == "Page 1 of 2", "nav page 1")
        check(!nav.previous(), "nav prev at 1")
        check(nav.next() && nav.currentPage == 2 && nav.canGoPrevious && !nav.canGoNext && nav.statusText == "Page 2 of 2", "nav page 2")
        check(!nav.next(), "nav next at 2")
        check(nav.previous() && nav.currentPage == 1, "nav back to 1")

        // 4. Reject > 16384 pt page bounds.
        let hugePagePDF = buildSyntheticPDF(objects: [
            "<< /Type /Catalog /Pages 2 0 R >>",
            "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
            "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 20000 100] >>"
        ])
        let hugeDoc = try MobilePDFValidation.openDocument(hugePagePDF)
        do {
            _ = try MobilePDFValidation.rasterize(document: hugeDoc, pageNumber: 1)
            check(false, "expected page > 16384 pt to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .pageTooLarge, "expected .pageTooLarge, got \(error)")
        }

        // 5. Reject encrypted PDF.
        let encryptedPDF = buildSyntheticPDF(objects: [
            "<< /Type /Catalog /Pages 2 0 R >>",
            "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
            "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
            "<< /Filter /Standard /V 1 /R 2 /O (01234567890123456789012345678901) /U (01234567890123456789012345678901) /P -4 >>"
        ], extraTrailer: "/Encrypt 4 0 R /ID [<0123456789abcdef> <0123456789abcdef>] ")
        do {
            _ = try MobilePDFValidation.openDocument(encryptedPDF)
            check(false, "expected encrypted PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .encrypted, "expected .encrypted, got \(error)")
        }

        // 6. Reject > 1000 pages (genuine 1,001-page CoreGraphics PDF under 1 MiB).
        let tooManyPagesData = NSMutableData()
        guard let manyConsumer = CGDataConsumer(data: tooManyPagesData as CFMutableData) else {
            preconditionFailure("failed to create CGDataConsumer")
        }
        var smallBox = CGRect(x: 0, y: 0, width: 100, height: 100)
        guard let manyCtx = CGContext(consumer: manyConsumer, mediaBox: &smallBox, nil) else {
            preconditionFailure("failed to create 1001-page CGContext")
        }
        for _ in 0..<1001 {
            manyCtx.beginPDFPage(nil)
            manyCtx.endPDFPage()
        }
        manyCtx.closePDF()
        let tooManyPagesPDF = tooManyPagesData as Data
        check(tooManyPagesPDF.count <= MobilePDFBounds.maximumBytes, "1001-page fixture fits 1 MiB: \(tooManyPagesPDF.count)")
        do {
            _ = try MobilePDFValidation.openDocument(tooManyPagesPDF)
            check(false, "expected >1000 page PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .tooManyPages, "expected .tooManyPages, got \(error)")
        }

        // 7. Reject zero-page, corrupt, non-PDF, oversized > 1 MiB, and mismatched preview metadata.
        let zeroPagePDF = buildSyntheticPDF(objects: [
            "<< /Type /Catalog /Pages 2 0 R >>",
            "<< /Type /Pages /Kids [] /Count 0 >>"
        ])
        do {
            _ = try MobilePDFValidation.openDocument(zeroPagePDF)
            check(false, "expected zero-page PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .emptyDocument || error == .corrupt, "zero-page got \(error)")
        }
        do {
            _ = try MobilePDFValidation.openDocument(Data("%PDF-1.4\ngarbage".utf8))
            check(false, "expected corrupt PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .corrupt || error == .emptyDocument, "corrupt got \(error)")
        }
        do {
            _ = try MobilePDFValidation.openDocument(Data("not a pdf".utf8))
            check(false, "expected non-PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .notPDF, "non-pdf got \(error)")
        }
        let oversizedData = Data("%PDF-1.4\n".utf8) + Data(repeating: 0x20, count: MobilePDFBounds.maximumBytes)
        do {
            _ = try MobilePDFValidation.openDocument(oversizedData)
            check(false, "expected >1 MiB PDF to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .tooLarge, "oversized got \(error)")
        }
        let mismatchedPreview = MobileFilePreview(
            file: MobileAttachment(id: "id", name: "a.pdf", mediaType: "application/pdf", size: multiPage.count + 1, destination: "/f", audio: nil, icon: nil, displayDetail: nil),
            caption: nil,
            previewTitle: nil,
            text: nil,
            pdf: MobileFileExport(name: "a.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString())
        )
        do {
            _ = try MobilePDFValidation.validatePreviewBytes(mismatchedPreview)
            check(false, "expected size-mismatched preview to be rejected")
        } catch let error as MobilePDFValidationError {
            check(error == .invalidMetadata, "mismatched got \(error)")
        }

        // 8. Immediate cancellation on unmount and bounded worker timeout.
        let cbQueue = DispatchQueue(label: "pdf.checks.callback")
        let cancelWorker = MobilePDFPreviewWorker(callbackQueue: cbQueue, timeoutSeconds: 5.0)
        let enteredWorker = DispatchSemaphore(value: 0)
        let releaseWorker = DispatchSemaphore(value: 0)
        var cancelledCallbackCount = 0
        cancelWorker.beforeRenderHook = {
            enteredWorker.signal()
            _ = releaseWorker.wait(timeout: .now() + 2.0)
        }
        cancelWorker.render(data: multiPage, pageNumber: 1) { _ in
            cancelledCallbackCount += 1
        }
        check(enteredWorker.wait(timeout: .now() + 2.0) == .success, "enteredWorker")
        cancelWorker.cancel()
        releaseWorker.signal()
        let drain = DispatchSemaphore(value: 0)
        cbQueue.asyncAfter(deadline: .now() + 0.1) { drain.signal() }
        check(drain.wait(timeout: .now() + 2.0) == .success, "cancel drain")
        check(cancelledCallbackCount == 0, "cancelled render must not invoke completion")

        let timeoutWorker = MobilePDFPreviewWorker(callbackQueue: cbQueue, timeoutSeconds: 0.05)
        let releaseSlow = DispatchSemaphore(value: 0)
        let timedOut = DispatchSemaphore(value: 0)
        var timeoutErrors: [MobilePDFValidationError] = []
        timeoutWorker.beforeRenderHook = {
            _ = releaseSlow.wait(timeout: .now() + 1.0)
        }
        timeoutWorker.render(data: multiPage, pageNumber: 1) { result in
            if case .failure(let err) = result { timeoutErrors.append(err) }
            timedOut.signal()
        }
        check(timedOut.wait(timeout: .now() + 2.0) == .success, "timedOut")
        releaseSlow.signal()
        check(timeoutErrors == [.timedOut], "expected single .timedOut, got \(timeoutErrors)")

        // 9. Print controller policy & lifecycle checks via injectable presenter seam.
        let printCallbackQueue = DispatchQueue(label: "print.checks.callback")
        func runPrint(
            pdf: MobileFileExport,
            presenter: FakePrintPresenter,
            foreground: Bool = true,
            outcome: MobilePrintOutcome? = nil
        ) -> [MobileServiceResult] {
            var results: [MobileServiceResult] = []
            let done = DispatchSemaphore(value: 0)
            let controller = MobilePrintController(
                presenter: presenter,
                isForegroundActive: { foreground },
                callbackQueue: printCallbackQueue
            )
            if let outcome {
                presenter.onPresent = {
                    presenter.pendingCompletion?(outcome)
                    // Duplicate callback must be ignored (single settlement).
                    presenter.pendingCompletion?(.failed("duplicate"))
                }
            }
            controller.perform(MobilePrintRequest(pdf: pdf)) { result in
                results.append(result)
                done.signal()
            }
            check(done.wait(timeout: .now() + 2.0) == .success, "runPrint done")
            let settleDrain = DispatchSemaphore(value: 0)
            printCallbackQueue.asyncAfter(deadline: .now() + 0.05) { settleDrain.signal() }
            check(settleDrain.wait(timeout: .now() + 2.0) == .success, "runPrint drain")
            return results
        }

        let validExport = MobileFileExport(name: "Q4\u{0007} " + String(repeating: "a", count: 140) + ".pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString())
        check(MobilePrintValidation.sanitizedJobTitle(validExport.name).utf8.count <= 128, "job title len")
        check(!MobilePrintValidation.sanitizedJobTitle(validExport.name).contains("\u{0007}"), "job title control")

        let completedPresenter = FakePrintPresenter()
        let completed = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: completedPresenter, outcome: .completed)
        check(completed.count == 1 && completed[0].status == "completed", "completed=\(completed)")
        check(completedPresenter.presentedData == [multiPage] && completedPresenter.presentedTitles == ["invoice.pdf"], "presented data/title")

        let cancelledPresenter = FakePrintPresenter()
        let cancelled = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: cancelledPresenter, outcome: .cancelled)
        check(cancelled.count == 1 && cancelled[0].status == "cancelled", "cancelled=\(cancelled)")

        let unavailablePresenter = FakePrintPresenter(available: false)
        let unavailable = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: unavailablePresenter)
        check(unavailable.count == 1 && unavailable[0].status == "unsupported" && unavailablePresenter.presentedData.isEmpty, "unavailable=\(unavailable)")

        let encryptedPresenter = FakePrintPresenter()
        let encryptedRes = runPrint(pdf: MobileFileExport(name: "locked.pdf", mediaType: "application/pdf", data: encryptedPDF.base64EncodedString()), presenter: encryptedPresenter)
        check(encryptedRes.count == 1 && encryptedRes[0].status == "unsupported" && encryptedPresenter.presentedData.isEmpty, "encrypted=\(encryptedRes)")

        let corruptPresenter = FakePrintPresenter()
        let corruptRes = runPrint(pdf: MobileFileExport(name: "bad.pdf", mediaType: "application/pdf", data: Data("%PDF-1.4\n???".utf8).base64EncodedString()), presenter: corruptPresenter)
        check(corruptRes.count == 1 && corruptRes[0].status == "failed" && corruptPresenter.presentedData.isEmpty, "corrupt=\(corruptRes)")

        let oversizedPresenter = FakePrintPresenter()
        let oversizedRes = runPrint(pdf: MobileFileExport(name: "big.pdf", mediaType: "application/pdf", data: oversizedData.base64EncodedString()), presenter: oversizedPresenter)
        check(oversizedRes.count == 1 && oversizedRes[0].status == "failed" && oversizedPresenter.presentedData.isEmpty, "oversized=\(oversizedRes)")

        let bgPresenter = FakePrintPresenter()
        let bgRes = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: bgPresenter, foreground: false)
        check(bgRes.count == 1 && bgRes[0].status == "cancelled" && bgPresenter.presentedData.isEmpty, "bg=\(bgRes)")

        // Concurrent request refusal + owner loss / background cancellation + single settlement.
        let activePresenter = FakePrintPresenter()
        let presentedSem = DispatchSemaphore(value: 0)
        activePresenter.onPresent = { presentedSem.signal() }
        let liveController = MobilePrintController(presenter: activePresenter, isForegroundActive: { true }, callbackQueue: printCallbackQueue)
        var primaryResults: [MobileServiceResult] = []
        let primaryDone = DispatchSemaphore(value: 0)
        let validReq = MobilePrintRequest(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()))
        liveController.perform(validReq) { result in
            primaryResults.append(result)
            primaryDone.signal()
        }
        check(presentedSem.wait(timeout: .now() + 2.0) == .success, "presentedSem")
        var concurrentResults: [MobileServiceResult] = []
        let concurrentDone = DispatchSemaphore(value: 0)
        liveController.perform(validReq) { result in
            concurrentResults.append(result)
            concurrentDone.signal()
        }
        check(concurrentDone.wait(timeout: .now() + 2.0) == .success, "concurrentDone")
        check(concurrentResults.count == 1 && concurrentResults[0].status == "failed", "concurrent=\(concurrentResults)")
        check(activePresenter.presentedData.count == 1, "activePresenter presented count")

        // Owner loss / background cancellation dismisses sheet and settles once.
        printCallbackQueue.sync {
            liveController.cancel()
            liveController.cancel()
        }
        check(primaryDone.wait(timeout: .now() + 2.0) == .success, "primaryDone")
        activePresenter.pendingCompletion?(.completed) // Late OS callback after cancel must be ignored.
        let finalDrain = DispatchSemaphore(value: 0)
        printCallbackQueue.asyncAfter(deadline: .now() + 0.05) { finalDrain.signal() }
        check(finalDrain.wait(timeout: .now() + 2.0) == .success, "finalDrain")
        check(primaryResults.count == 1 && primaryResults[0].status == "cancelled", "primary=\(primaryResults)")
        check(activePresenter.dismissCount == 1, "dismissCount=\(activePresenter.dismissCount)")

        // 10. Legacy hello capability downgrade checks.
        let initialCaps: [String: String] = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "lifecycle/v1": "available",
            "pdf-preview/v1": "available",
            "print/v1": "available",
            "network/v1": "available"
        ]
        let initialOps: [String: [String]] = [
            "network/v1": ["status"],
            "print/v1": ["pdf"]
        ]
        var veryOld = MobileHelloNegotiation(capabilities: initialCaps, operations: initialOps)
        check(veryOld.downgrade(commandError: "nativeui: invalid command"), "veryOld downgrade")
        check(!veryOld.includeOperations && veryOld.operations.isEmpty, "veryOld ops")
        check(veryOld.capabilities["lifecycle/v1"] == nil && veryOld.capabilities["pdf-preview/v1"] == nil && veryOld.capabilities["print/v1"] == nil, "veryOld caps")
        check(veryOld.capabilities["network/v1"] == "available", "veryOld keeps network")
        check(!veryOld.downgrade(commandError: "nativeui: invalid command"), "veryOld no repeat")

        var intermediate = MobileHelloNegotiation(capabilities: initialCaps, operations: initialOps)
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"print/v1\""), "strip print")
        check(intermediate.capabilities["print/v1"] == nil && intermediate.operations["print/v1"] == nil, "print stripped")
        check(intermediate.capabilities["pdf-preview/v1"] == "available" && intermediate.operations["network/v1"] == ["status"], "keeps pdf-preview")
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"pdf-preview/v1\""), "strip pdf-preview")
        check(intermediate.capabilities["pdf-preview/v1"] == nil, "pdf-preview stripped")
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"lifecycle/v1\""), "strip lifecycle")
        check(intermediate.capabilities["lifecycle/v1"] == nil && intermediate.includeOperations, "lifecycle stripped")
        check(!intermediate.downgradeForErrorMessage("nativeui: invalid capability \"unknown/v1\""), "unknown not stripped")
    }
}
`
