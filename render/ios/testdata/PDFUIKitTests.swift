import UIKit
import XCTest

final class PDFUIKitTests: XCTestCase {
    @MainActor
    func testDirectAndMediaShareOneExplicitViewer() async throws {
        let fixture = PDFBackend()
        let (renderer, window, controller) = try await mount(fixture)
        defer { renderer.stop() }

        XCTAssertTrue(descendants(controller.view).filter { $0 is MobilePDFPreviewView }.isEmpty)
        let buttons = previewButtons(in: controller.view)
        XCTAssertEqual(buttons.count, 2)
        let media = try XCTUnwrap(buttons.first)
        let direct = try XCTUnwrap(buttons.last)
        direct.sendActions(for: .touchUpInside)
        await expect("direct page") { self.renderedPage(in: controller.view) == "PDF preview, Page 1 of 2" }
        let viewer = try XCTUnwrap(descendants(controller.view).first { $0 is MobilePDFPreviewView })

        media.sendActions(for: .touchUpInside)
        XCTAssertEqual(direct.title(for: .normal), "Preview PDF")
        XCTAssertEqual(media.title(for: .normal), "Close PDF preview")
        XCTAssertNil(renderedPage(in: controller.view))
        await expect("media page") { self.renderedPage(in: controller.view) == "PDF preview, Page 1 of 1" }
        let viewers = descendants(controller.view).filter { $0 is MobilePDFPreviewView }
        XCTAssertEqual(viewers.count, 1)
        XCTAssertTrue(viewers.first === viewer)
        XCTAssertTrue(controller.view.window === window)
    }

    @MainActor
    func testSwitchWaitsForDrawToReturn() async throws {
        let (renderer, window, controller) = try await mount(PDFBackend())
        defer { renderer.stop() }
        let worker = try XCTUnwrap(window as? MobileNativeWindow).pdfPreviewWorker
        let firstDraw = expectation(description: "direct draw is in progress")
        let secondDraw = expectation(description: "media draw entered the same worker")
        let releaseDraw = DispatchSemaphore(value: 0)
        let directDrawReturned = DispatchSemaphore(value: 0)
        var draws = 0
        // The hook runs at the draw boundary, inside the worker's serial slot.
        worker.beforeRenderHook = {
            draws += 1
            if draws == 1 {
                firstDraw.fulfill()
                XCTAssertEqual(releaseDraw.wait(timeout: .now() + 5), .success)
                directDrawReturned.signal()
            } else {
                XCTAssertEqual(directDrawReturned.wait(timeout: .now()), .success)
                secondDraw.fulfill()
            }
        }
        defer { releaseDraw.signal() }
        let buttons = previewButtons(in: controller.view)
        try XCTUnwrap(buttons.last).sendActions(for: .touchUpInside)
        await fulfillment(of: [firstDraw], timeout: 4)
        try XCTUnwrap(buttons.first).sendActions(for: .touchUpInside)
        // Give the second request a chance to publish while the first draw is still gated.
        try await Task.sleep(nanoseconds: 100_000_000)
        XCTAssertNil(renderedPage(in: controller.view))
        releaseDraw.signal()
        await fulfillment(of: [secondDraw], timeout: 4)
        await expect("only the new viewer receives a page") {
            self.renderedPage(in: controller.view) == "PDF preview, Page 1 of 1"
        }
    }

    @MainActor
    func testSuspensionAndBackNavigationRefreshTheExistingInstance() async throws {
        let fixture = PDFBackend()
        let (renderer, window, controller) = try await mount(fixture)
        defer { renderer.stop() }

        // A PDF is already visible on older renderers that eagerly start work.
        previewButtons(in: controller.view).last?.sendActions(for: .touchUpInside)
        await expect("first page") { self.renderedPage(in: controller.view) == "PDF preview, Page 1 of 2" }
        let next = try XCTUnwrap(descendants(controller.view).last { $0.accessibilityIdentifier == "native.pdf.next" } as? UIButton)
        next.sendActions(for: .touchUpInside)
        await expect("second page") { self.renderedPage(in: controller.view) == "PDF preview, Page 2 of 2" }

        controller.suspendReads()
        XCTAssertTrue(controller.view.window === window)
        XCTAssertNil(renderedPage(in: controller.view))
        controller.resumeVisibleReads()
        await expect("same document resumes on page two") {
            self.renderedPage(in: controller.view) == "PDF preview, Page 2 of 2"
        }
        XCTAssertEqual(fixture.mediaReads, ["root-instance"])
        XCTAssertEqual(previewButtons(in: controller.view).count, 2)

        let navigation = try XCTUnwrap(controller.navigationController)
        let destination = UIViewController()
        navigation.pushViewController(destination, animated: false)
        await expect("the pushed controller has appeared and the PDF was suspended") {
            destination.viewIfLoaded?.window === window && self.renderedPage(in: controller.view) == nil
        }
        fixture.replaceDirectPDF(pages: 3)
        XCTAssertTrue(navigation.popViewController(animated: false) === destination)
        await expect("replacement document starts on page one") {
            self.renderedPage(in: controller.view) == "PDF preview, Page 1 of 3"
        }
        XCTAssertEqual(fixture.mediaReads, ["root-instance", "root-instance"])
        XCTAssertEqual(previewButtons(in: controller.view).count, 2)

        controller.suspendReads()
        fixture.replaceDirectPDF(pages: nil)
        controller.resumeVisibleReads()
        await expect("removed document closes the viewer") {
            !self.descendants(controller.view).contains { $0 is MobilePDFPreviewView } &&
                self.previewButtons(in: controller.view).count == 1
        }
    }

    @MainActor
    func testDowngradedConnectionRejectsPDFOnlyRouteBeforeOpen() async throws {
        let fixture = PDFBackend(rejectPDF: true)
        let (renderer, _, _) = try await mount(fixture)
        defer { renderer.stop() }

        XCTAssertGreaterThan(fixture.helloCount, 1)
        XCTAssertFalse(renderer.openURL(try XCTUnwrap(URL(string: "/requires-pdf"))))
        XCTAssertTrue(renderer.openURL(try XCTUnwrap(URL(string: "/text"))))
        await expect("supported route opens") { fixture.openedRoutes.contains("/text") }
        XCTAssertEqual(fixture.openedRoutes, ["/", "/text"])
    }

    @MainActor
    func testDowngradedConnectionRefreshesAttachmentsAfterCheckpoint() async throws {
        let fixture = PDFBackend(rejectPDF: true, mediaError: "Unknown mobile command.")
        let (renderer, window, controller) = try await mount(fixture)
        defer { renderer.stop() }

        XCTAssertGreaterThan(fixture.helloCount, 1)
        let attachment = try XCTUnwrap(descendants(controller.view).first {
            $0.accessibilityIdentifier == "native.attachment.report"
        })
        XCTAssertEqual(attachment.accessibilityLabel, "original.txt")
        let field = try XCTUnwrap(descendants(controller.view).first {
            $0.accessibilityIdentifier == "native.field.title"
        } as? UITextField)
        XCTAssertEqual(field.text, "Original title")
        func checkpoint(_ title: String) async {
            field.text = title
            field.sendActions(for: .editingChanged)
            let stored = await withCheckedContinuation { continuation in
                controller.checkpointForBackground { continuation.resume(returning: $0) }
            }
            XCTAssertTrue(stored)
        }
        await checkpoint("First edit")

        let navigation = try XCTUnwrap(controller.navigationController)
        let destination = UIViewController()
        navigation.pushViewController(destination, animated: false)
        await expect("the source screen is covered") { destination.viewIfLoaded?.window === window }
        fixture.renameAttachment("updated.txt")
        XCTAssertTrue(navigation.popViewController(animated: false) === destination)
        await expect("return refreshes the retained attachment card") { attachment.accessibilityLabel == "updated.txt" }
        XCTAssertEqual(field.text, "First edit")

        await checkpoint("Second edit")
        controller.suspendReads()
        fixture.renameAttachment("resumed.txt")
        controller.resumeVisibleReads()
        await expect("resume refreshes the same attachment card") { attachment.accessibilityLabel == "resumed.txt" }
        XCTAssertTrue(descendants(controller.view).contains { $0 === field })
        XCTAssertEqual(field.text, "Second edit")
        XCTAssertEqual(fixture.mediaReads, ["root-instance", "root-instance"])
        XCTAssertEqual(fixture.rawRootReads, 3)
        XCTAssertEqual(fixture.openedRoutes, ["/"])
    }

    @MainActor
    func testOtherInvalidRequestKeepsTheAttachmentRefreshError() async throws {
        let fixture = PDFBackend(mediaError: "Invalid field values.")
        let (renderer, _, controller) = try await mount(fixture)
        defer { renderer.stop() }

        controller.suspendReads()
        controller.resumeVisibleReads()
        await expect("the refresh reports the error") {
            self.descendants(controller.view).contains {
                $0.accessibilityIdentifier == "native.status" &&
                    ($0 as? UILabel)?.text == "Attachments could not be refreshed. Your text is still here."
            }
        }
        XCTAssertEqual(fixture.mediaReads, ["root-instance"])
        XCTAssertEqual(fixture.rawRootReads, 1)
    }

    @MainActor
    func testLinkPreflightUsesTheContractReturnedByGo() async throws {
        let fixture = PDFBackend(useNegotiatedContract: true)
        let (renderer, _, _) = try await mount(fixture)
        defer { renderer.stop() }

        XCTAssertFalse(renderer.openURL(try XCTUnwrap(URL(string: "/requires-drafts"))))
        XCTAssertFalse(renderer.openURL(try XCTUnwrap(URL(string: "/requires-haptics"))))
        XCTAssertTrue(renderer.openURL(try XCTUnwrap(URL(string: "/allows-haptic-fallback"))))
        await expect("the route that permits fallback opens") {
            fixture.openedRoutes.contains("/allows-haptic-fallback")
        }
        XCTAssertEqual(fixture.openedRoutes, ["/", "/allows-haptic-fallback"])
    }

    @MainActor
    private func mount(_ fixture: PDFBackend) async throws -> (GofastrNativeRenderer, UIWindow, NativeScreenController) {
        MobileComponentExtensions.install([GofastrMediaComponent.self])
        let renderer = GofastrNativeRenderer(backend: fixture.backend)
        await expect("a window scene is connected") {
            UIApplication.shared.connectedScenes.contains { $0 is UIWindowScene }
        }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = renderer.makeWindow(scene: scene)
        await expect("the negotiated screen is attached") {
            (window.rootViewController as? UINavigationController)?.topViewController?.viewIfLoaded?.window === window &&
                (window.rootViewController as? UINavigationController)?.topViewController is NativeScreenController
        }
        let root = (window.rootViewController as? UINavigationController)?.topViewController
        return (renderer, window, try XCTUnwrap(root as? NativeScreenController))
    }

    @MainActor
    private func expect(_ description: String, _ predicate: () -> Bool) async {
        let deadline = Date().addingTimeInterval(4)
        while !predicate(), Date() < deadline {
            try? await Task.sleep(nanoseconds: 10_000_000)
        }
        XCTAssertTrue(predicate(), description)
    }

    @MainActor
    private func descendants(_ root: UIView) -> [UIView] {
        [root] + root.subviews.flatMap(descendants)
    }

    @MainActor
    private func previewButtons(in view: UIView) -> [UIButton] {
        descendants(view).compactMap {
            guard !$0.isHidden, $0.superview?.isHidden == false, $0.accessibilityIdentifier == "native.pdf.open" else { return nil }
            return $0 as? UIButton
        }
    }

    @MainActor
    private func renderedPage(in view: UIView) -> String? {
        descendants(view).compactMap { $0 as? UIImageView }.last {
            $0.accessibilityIdentifier == "native.pdf.page" && $0.image != nil
        }?.accessibilityLabel
    }
}

private final class PDFBackend {
    private let lock = NSLock()
    private let rejectPDF: Bool
    private let mediaError: String?
    private let useNegotiatedContract: Bool
    private let media = PDFBackend.preview(pages: 1)
    private var direct: [String: Any]? = PDFBackend.preview(pages: 2)
    private var attachmentName = "original.txt"
    private var reads: [String] = []
    private var routes: [String] = []
    private var hellos = 0
    private var rawReads = 0
    private var checkpointRevision = 0
    var mediaReads: [String] { lock.withLock { reads } }
    var openedRoutes: [String] { lock.withLock { routes } }
    var helloCount: Int { lock.withLock { hellos } }
    var rawRootReads: Int { lock.withLock { rawReads } }

    init(rejectPDF: Bool = false, mediaError: String? = nil, useNegotiatedContract: Bool = false) {
        self.rejectPDF = rejectPDF
        self.mediaError = mediaError
        self.useNegotiatedContract = useNegotiatedContract
    }

    var backend: GofastrNativeBackend {
        GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { route, _ in try self.lock.withLock { try self.render(route) } },
            dispatch: { _, _, _ in XCTFail("Unexpected dispatch"); return "{}" },
            command: { input in try self.lock.withLock { try self.command(input) } })
    }

    func replaceDirectPDF(pages: Int?) {
        lock.withLock { direct = pages.map(Self.preview) }
    }

    func renameAttachment(_ name: String) {
        lock.withLock { attachmentName = name }
    }

    private func render(_ route: String) throws -> String {
        if route == "/" { rawReads += 1 }
        if route == "/requires-drafts" { return PDFUIKitRouteFixture.draftRoute }
        return try Self.encode(["version": 1, "screen": screen(route, negotiated: false)])
    }

    private func command(_ input: String) throws -> String {
        let command = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(input.utf8)) as? [String: Any])
        var reply: [String: Any] = ["version": 1]
        switch command["kind"] as? String {
        case "hello":
            hellos += 1
            let hello = command["hello"] as? [String: Any]
            let caps = hello?["capabilities"] as? [String: String]
            if useNegotiatedContract {
                XCTAssertEqual(caps?["drafts/v1"], "available")
                return PDFUIKitRouteFixture.hello
            }
            if rejectPDF, let rejected = ["pdf-preview/v1", "print/v1"].first(where: { caps?[$0] != nil }) {
                reply["error"] = ["code": "unsupported", "message": "nativeui: invalid capability \"\(rejected)\""]
            } else {
                reply["connection"] = "connection"
            }
        case "open":
            let route = try XCTUnwrap(command["route"] as? String)
            routes.append(route)
            if route == "/requires-drafts" || route == "/requires-haptics" {
                reply["error"] = ["code": "unsupported", "message": "Required capability unavailable."]
            } else {
                reply["instance"] = route == "/" ? "root-instance" : "destination-instance"
                reply["screen"] = try screen(route, negotiated: true)
            }
        case "checkpoint":
            XCTAssertEqual(command["instance"] as? String, "root-instance")
            let revision = try XCTUnwrap(command["revision"] as? Int)
            XCTAssertGreaterThan(revision, checkpointRevision)
            checkpointRevision = revision
            let values = try XCTUnwrap(command["values"] as? [String: String])
            let baseline = ["title": "Original title"]
            reply["revision"] = revision
            reply["editor"] = [
                "baseline": baseline, "values": values, "dirty": baseline != values,
                "pending": false, "unknown": false, "restored": false,
                "draftStored": true, "canLeave": true, "canNavigate": true
            ]
        case "render-media":
            reads.append(try XCTUnwrap(command["instance"] as? String))
            let revision = command["revision"] as? Int ?? 0
            if rejectPDF && revision < checkpointRevision {
                // Legacy dispatch applies the revision gate before checking the command kind.
                reply["error"] = ["code": "stale", "message": "A newer editor checkpoint is already present."]
            } else if let mediaError {
                if rejectPDF { XCTAssertEqual(revision, checkpointRevision) }
                reply["error"] = ["code": "invalid_request", "message": mediaError]
            } else {
                reply["screen"] = try screen("/", negotiated: true)
            }
        case "close": break
        default: XCTFail("Unexpected command: \(command["kind"] ?? "")")
        }
        return try Self.encode(reply)
    }

    private func screen(_ route: String, negotiated: Bool) throws -> [String: Any] {
        var result: [String: Any] = ["route": route, "title": route == "/" ? "Attachment" : "Destination"]
        if route == "/requires-pdf" { result["requires"] = [["capability": "pdf-preview/v1"]] }
        if route == "/text" { result["requires"] = [["capability": "navigation/v1"]] }
        if route == "/requires-haptics" || route == "/allows-haptic-fallback" {
            result["requires"] = [["capability": "haptics/v1", "allowFallback": route == "/allows-haptic-fallback"]]
        }
        guard route == "/" else { result["text"] = "A destination."; return result }
        if rejectPDF {
            result["form"] = ["fields": [
                ["key": "title", "label": "Title", "kind": "text", "value": "Original title"]
            ]]
            result["attachments"] = [[
                "id": "report", "name": attachmentName, "mediaType": "text/plain", "size": 12, "destination": "/text"
            ]]
            return result
        }
        if let direct { result["filePreview"] = direct } else { result["text"] = "Attachment removed." }
        if negotiated {
            result["components"] = [[
                "id": "media", "name": "gofastr.media/v1", "payload": try Self.encode(["preview": media])
            ]]
        }
        return result
    }

    private static func encode(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]), as: UTF8.self)
    }

    private static func preview(pages: Int) -> [String: Any] {
        let data = NSMutableData()
        let consumer = CGDataConsumer(data: data)!
        var box = CGRect(x: 0, y: 0, width: 72, height: 90)
        let context = CGContext(consumer: consumer, mediaBox: &box, nil)!
        for _ in 0..<pages {
            context.beginPDFPage(nil)
            context.fill(box)
            context.endPDFPage()
        }
        context.closePDF()
        return [
            "file": ["id": "attachment", "name": "sample.pdf", "mediaType": "application/pdf", "size": data.length, "destination": "/"],
            "pdf": ["name": "sample.pdf", "mediaType": "application/pdf", "data": data.base64EncodedString()]
        ]
    }
}
