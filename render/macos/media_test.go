package macos

// The Swift fixture drives real AppKit views and windows against an in-process
// wire fixture. It does not inject input into other applications.
const mediaChecks = `
func mediaViews<View: NSView>(_ type: View.Type, in view: NSView) -> [View] {
    (view as? View).map { [$0] } ?? view.subviews.flatMap { mediaViews(type, in: $0) }
}

func checkMediaWiring() throws {
    let log = FileWireLog()
    let releasePreview = DispatchSemaphore(value: 0)
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 16, pixelsHigh: 12,
                                  bitsPerSample: 8, samplesPerPixel: 3, hasAlpha: false, isPlanar: false, colorSpaceName: .deviceRGB,
                                  bytesPerRow: 0, bitsPerPixel: 0)!
    for y in 0..<12 {
        for x in 0..<16 { bitmap.setColor(NSColor(deviceRed: 0, green: 0.3, blue: 1, alpha: 1), atX: x, y: y) }
    }
    let bytes = bitmap.representation(using: .jpeg, properties: [:])!
    func image(_ alt: String, destination: String? = nil, width: Int = 16, data: Data? = nil) -> [String: Any] {
        var image: [String: Any] = ["id": alt, "alt": alt, "width": width, "height": 12,
                                    "data": (data ?? bytes).base64EncodedString()]
        image["destination"] = destination
        return image
    }
    func file(_ name: String, type: String, route: String) -> [String: Any] {
        ["id": name, "name": name, "mediaType": type, "size": 128, "destination": route,
         "detail": type == "application/pdf" ? "PDF document · 128 B" : "Text document · 128 B", "icon": "file"]
    }
    func json(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object), as: UTF8.self)
    }
    let noteFile = file("Note.md", type: "text/markdown", route: "/note/text")
    let pdf = file("Invoice.pdf", type: "application/pdf", route: "/pdf")
    let source = "<b>literal Markdown source</b>\nhttps://example.invalid"
    let textPreview: [String: Any] = ["file": noteFile, "caption": "Private attachment",
                                     "previewTitle": "Markdown source", "text": source]
    func component(_ content: [String: Any], _ events: [String: String]) throws -> [String: Any] {
        ["id": "media", "name": "gofastr.media/v1", "payload": try json(content), "destinations": events]
    }
    let images = [image("Note thumbnail", destination: "/note/image"),
                  image("Wrong dimensions", width: 500), image("Oversized image", data: Data(count: 128 * 1024 + 1))]
    let blocked = file("Unregistered.txt", type: "text/plain", route: "/mismatched")
    let unsafe = file("../private.txt", type: "text/plain", route: "/illegal")
    let media = try component(["attachments": [noteFile, blocked, unsafe], "images": images],
                              ["file.0": "/note/text", "file.1": "/unrelated", "file.2": "/illegal", "image.0": "/note/image"])
    let updated = try component(["images": [images[0]]], ["image.0": "/note/image"])
    let form: [String: Any] = ["fields": [["key": "body", "label": "Body", "value": "", "kind": "multiline"]],
                                "draft": ["key": "note", "changed": "Draft kept"]]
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
                screen["list"] = ["rows": [["id": "note", "title": "Draft note", "destination": "/note"],
                                           ["id": "other", "title": "Other note", "destination": "/other"]]]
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
                if log.matching("open").filter({ $0["route"] as? String == route }).count == 1 {
                    expect(releasePreview.wait(timeout: .now() + 10) == .success, "release the pending preview open")
                }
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
            return try reply(["revision": input["revision"]!, "editor": [
                "baseline": ["body": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false,
            ]])
        case "complete":
            let request = input["requestId"] as? String
            let action = log.matching("action").first { $0["requestId"] as? String == request }
            let nav = action?["action"] as? String == "remove"
                ? ["kind": "pop"] : ["kind": "sheet", "route": "/app-sheet"]
            return try reply(["response": ["version": 1, "navigation": nav]])
        case "render-media":
            expect(input["instance"] as? String == "instance:/note" && input["values"] == nil,
                   "media refresh uses the original instance without editor values")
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
        let escape = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: 0,
                                      windowNumber: sheet.windowNumber, context: nil, characters: "\u{1b}",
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
    expect(button("Unregistered.txt", in: detail.view) == nil && labels(in: detail.view).contains("Unregistered.txt"),
           "a component requires the matching registered event to activate")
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
    expect(log.matching("checkpoint").last?["values"] as? [String: String] == ["body": "Unsaved note text"],
           "the current draft is checkpointed")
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
    expect(text?.isEditable == false && text?.isRichText == false && text?.isSelectable == true,
           "Markdown is shown as selectable, read-only source")
    expect(labels(in: preview.contentView!).contains("Markdown source") && button("Note.md", in: preview.contentView!) == nil,
           "preview metadata is shown without a self-link")
    card.performClick(nil)
    close(preview)
    awaitUI("closing the preview restores the original editor focus") { host.attachedSheet == nil && host.firstResponder === body }
    expect(body.selectedRange() == NSRange(location: 2, length: 4) && body.string == "Typing continued",
           "selection and unsaved text survive dismissal")
    expect(opened("/note/text") == 1 && opened("/note") == 1 && table.selectedRow == 0 &&
           log.matching("leave").isEmpty, "closing a preview neither navigates nor leaves the owner")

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
    awaitUI("Go's remove result pops the preview and refreshes the same editor's media") {
        host.attachedSheet == nil && button("Note.md", in: detail.view) == nil
    }
    expect(log.matching("action").last?["instance"] as? String == "instance:/note/text" &&
           log.matching("action").last?["action"] as? String == "remove" && opened("/note") == 1,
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
    expect(fallback.contains("Invoice.pdf") && fallback.contains("PDF document · 128 B") &&
           fallback.contains("No preview is available for this file."), "oversized text and unsupported files show metadata fallback")
    close(child)
    awaitUI("the owning app sheet stays open after its preview closes") { parent.attachedSheet == nil && host.attachedSheet === parent }
    button("Close", in: parent.contentView!)!.performClick(nil)
    awaitUI("the app sheet can close independently") { host.attachedSheet == nil }
}

try checkMediaWiring()
`
