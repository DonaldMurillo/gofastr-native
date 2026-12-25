package macos

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind"
)

func TestFileDropWiringGuards(t *testing.T) {
	dropSource, err := Sources.ReadFile("GofastrMacDrop.swift")
	if err != nil {
		t.Fatal(err)
	}
	macSource, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ name, source, body string }{
		{"inspects paths with lstat without following symlinks", string(dropSource), "guard lstat(url.path, &info) == 0"},
		{"rejects Finder aliases and packages", string(dropSource), "values.isAliasFile != true"},
		{"requires exactly one pasteboard item", string(dropSource), "guard let items = pasteboard.pasteboardItems, items.count == 1"},
		{"advertises stream, drop, and bookmarks with file streams", string(macSource), `if backend.fileStreams != nil { operations["files/v1"] = ["stream", "drop", "bookmarks"] }`},
		{"downgrades drop on older runtimes", string(macSource), `fallbackOperations["files/v1"] = ["stream"]`},
		{"marks drop action on wire", string(macSource), `"fileDrop": true`},
		{"cancels active transfers on stop", string(macSource), "filePanel.cancelAll()"},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(check.source, check.body) {
				t.Fatalf("missing AppKit file drop guard: %s", check.name)
			}
		})
	}
}

// dropChecks compiles against the real AppKit renderer in TestRendererCompilesAndDecides
// and exercises NSDraggingDestination admission, validation, highlight clearing,
// legacy runtime downgrade, sheet/alert blocking, cancellation, and owner loss.
const dropChecks = `
final class FakeDraggingInfo: NSObject, NSDraggingInfo {
    var draggingDestinationWindow: NSWindow?
    var draggingSourceOperationMask: NSDragOperation
    var draggingLocation: NSPoint = .zero
    var draggedImageLocation: NSPoint = .zero
    var draggedImage: NSImage? = nil
    var draggingPasteboard: NSPasteboard
    var draggingSource: Any? = nil
    var draggingSequenceNumber: Int = 1
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination: Bool = false
    var numberOfValidItemsForDrop: Int = 1
    var springLoadingHighlight: NSSpringLoadingHighlight = .none

    init(pasteboard: NSPasteboard, window: NSWindow? = nil, mask: NSDragOperation = .copy) {
        self.draggingPasteboard = pasteboard
        self.draggingDestinationWindow = window
        self.draggingSourceOperationMask = mask
        super.init()
    }

    func slideDraggedImage(to screenPoint: NSPoint) {}
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?,
                                classes classArray: [AnyClass], searchOptions: [NSPasteboard.ReadingOptionKey: Any],
                                using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
    func resetSpringLoading() {}
}

func dropPasteboard(items: [(NSPasteboard.PasteboardType, String)]) -> NSPasteboard {
    let pb = NSPasteboard.withUniqueName()
    let pbItems = items.map { pair -> NSPasteboardItem in
        let item = NSPasteboardItem()
        item.setString(pair.1, forType: pair.0)
        return item
    }
    pb.writeObjects(pbItems)
    return pb
}

func dropPasteboard(urls: [URL]) -> NSPasteboard {
    dropPasteboard(items: urls.map { (.fileURL, $0.absoluteString) })
}

func checkFileDropPolicy(in dir: URL) throws {
    let valid = dir.appendingPathComponent("Sample.txt")
    try Data("hello drop".utf8).write(to: valid)
    let subdir = dir.appendingPathComponent("Folder", isDirectory: true)
    try FileManager.default.createDirectory(at: subdir, withIntermediateDirectories: true)
    let link = dir.appendingPathComponent("Symlink.txt")
    try FileManager.default.createSymbolicLink(at: link, withDestinationURL: valid)
    let alias = dir.appendingPathComponent("Alias.txt")
    let bookmark = try valid.bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
    try URL.writeBookmarkData(bookmark, to: alias)
    let pipe = dir.appendingPathComponent("DropPipe.txt")
    expect(mkfifo(pipe.path, 0o600) == 0, "create FIFO for drop check")
    let other = dir.appendingPathComponent("Other.bin")
    try Data("binary".utf8).write(to: other)

    let singlePB = dropPasteboard(urls: [valid])
    defer { singlePB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: singlePB)?.path == valid.path, "single regular file URL accepted")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".txt"], maxBytes: 64)) == valid, "matching extension and size accepted")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".md"], maxBytes: 64)) == nil, "disallowed extension rejected")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".txt"], maxBytes: 4)) == nil, "oversized file rejected")

    // File-reference URLs from Finder resolve to the regular file.
    if let refURL = (valid as NSURL).fileReferenceURL() {
        let refPB = dropPasteboard(items: [(.fileURL, refURL.absoluteString)])
        defer { refPB.releaseGlobally() }
        let source = MacFileDrop.singleFileURL(from: refPB)!
        expect(source.absoluteString == refURL.absoluteString, "hover keeps the Finder file reference unresolved")
        let resolved = try MacFileDrop.validatedURL(source, suffixes: [], maxBytes: 64)
        expect(resolved.resolvingSymlinksInPath() == valid.resolvingSymlinksInPath(), "file reference resolves during validation")
    }

    let multiPB = dropPasteboard(urls: [valid, other])
    defer { multiPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: multiPB) == nil, "multi-file drop rejected")

    let mixedPB = dropPasteboard(items: [(.fileURL, valid.absoluteString), (.string, "extra")])
    defer { mixedPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: mixedPB) == nil, "mixed file + text drag rejected")

    let webPB = dropPasteboard(items: [(.fileURL, "https://example.com/file.txt")])
    defer { webPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: webPB) == nil, "non-file URL rejected")

    let remoteFilePB = dropPasteboard(items: [(.fileURL, "file://remotehost/share/file.txt")])
    defer { remoteFilePB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: remoteFilePB) == nil, "non-local file URL host rejected")

    let emptyPB = NSPasteboard.withUniqueName()
    defer { emptyPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: emptyPB) == nil, "empty pasteboard rejected")

    for (label, rejected) in [("directory", subdir), ("symlink", link), ("Finder alias", alias), ("FIFO", pipe)] {
        let pb = dropPasteboard(urls: [rejected])
        defer { pb.releaseGlobally() }
        let source = MacFileDrop.singleFileURL(from: pb)!
        expect((try? MacFileDrop.validatedURL(source, suffixes: [], maxBytes: 64)) == nil, label + " rejected by drop validation")
    }

    // Screen FileDropAction target decoding and commit rejection.
    let validScreen = try decodeReply(#"{"version":1,"instance":"d1","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"import","actions":[{"id":"import","label":"Import File"}]}}"#).screen!
    let validSession = MacSession(instance: "d1", screen: validScreen, editor: nil)
    let target = macFileDropTarget(for: validSession, in: .content)
    expect(target?.actionID == "import" && target?.actionLabel == "Import File" && target?.route == "/drop", "valid FileDropAction decoded")

    let commitScreen = try decodeReply(#"{"version":1,"instance":"d2","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"import","actions":[{"id":"import","label":"Import File","commit":true}]}}"#).screen!
    expect(macFileDropTarget(for: MacSession(instance: "d2", screen: commitScreen, editor: nil), in: .content) == nil, "commit action rejected as drop target")

    let missingActionScreen = try decodeReply(#"{"version":1,"instance":"d3","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"missing","actions":[{"id":"other","label":"Other"}]}}"#).screen!
    expect(macFileDropTarget(for: MacSession(instance: "d3", screen: missingActionScreen, editor: nil), in: .content) == nil, "undeclared drop action rejected")
}

func checkFileDropWiring(in dir: URL) throws {
    let log = FileWireLog()
    let validFile = dir.appendingPathComponent("DropPayload.txt")
    let payloadBytes = Data((0..<((48 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0 &* 7 &+ 3) })
    try payloadBytes.write(to: validFile)
    let badExtFile = dir.appendingPathComponent("Disallowed.bin")
    try Data("nope".utf8).write(to: badExtFile)
    let hugeFile = dir.appendingPathComponent("Oversized.txt")
    try Data(repeating: 0x41, count: 100 << 10).write(to: hugeFile)

    let chunkSize = 32 << 10
    let interrupted = DispatchSemaphore(value: 0)
    var importedByID: [String: Data] = [:]
    var beginCount = 0
    var blockImportID: String?
    let streamLock = NSLock()

    let streams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread, "drop import runs off main thread")
            expect(directory == dir.path && name == "DropPayload.txt" && mediaType == "text/plain", "drop import metadata")
            streamLock.withLock {
                beginCount += 1
                importedByID[id] = Data()
            }
        },
        writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "drop import chunk bounded")
            let shouldBlock: Bool = streamLock.withLock {
                importedByID[id, default: Data()].append(data)
                return blockImportID == id
            }
            if shouldBlock {
                log.record(["kind": "drop-blocked", "id": id])
                expect(interrupted.wait(timeout: .now() + 5) == .success, "cancelled drop unblocks worker")
            }
        },
        finishImport: { id in
            log.record(["kind": "drop-finished", "id": id])
        },
        readExport: { _ in Data() },
        check: { _ in },
        cancel: { id in
            log.record(["kind": "drop-cancel", "id": id])
            interrupted.signal()
        },
        release: { id in
            log.record(["kind": "drop-release", "id": id])
        }
    )

    let rootScreen = #"{"route":"/","title":"Drop Root","fileDropAction":"import","actions":[{"id":"import","label":"Import","primary":true},{"id":"sheet","label":"Open Sheet","icon":"file"},{"id":"detail","label":"Show Detail","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let detailScreen = #"{"route":"/detail","title":"Detail Without Drop","text":"No drop here.","actions":[{"id":"ok","label":"OK"}]}"#
    let sheetScreen = #"{"route":"/sheet","title":"Drop Sheet","fileDropAction":"sheet-import","actions":[{"id":"sheet-import","label":"Import Sheet","primary":true}],"text":"Drop on sheet."}"#
    let draft = #"{"baseline":{"body":""},"values":{"body":"keep draft"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let streamPick = #"{"id":"drop-pick","streamPick":{"title":"Import Text","extensions":[".txt"],"maxBytes":65536}}"#

    var delayComplete = false
    let releaseComplete = DispatchSemaphore(value: 0)
    var dropCounter = 0

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: String) -> String { #"{"version":1,"# + fields + "}" }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let ops = hello?["operations"] as? [String: [String]]
            expect(ops?["files/v1"] == ["stream", "drop", "bookmarks"], "AppKit advertises stream, drop, and bookmarks")
            return reply(#""connection":"drop-fixture","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream","drop"]}}"#)
        case "open":
            switch input["route"] as? String {
            case "/sheet": return reply(#""instance":"sheet-1","screen":"# + sheetScreen)
            case "/detail": return reply(#""instance":"detail-1","screen":"# + detailScreen)
            default: return reply(#""instance":"root-1","screen":"# + rootScreen + #","editor":"# + draft)
            }
        case "action":
            return reply(#""response":{"version":1}"#)
        case "complete":
            let request = input["requestId"] as? String
            if let actionCmd = log.matching("action").first(where: { $0["requestId"] as? String == request }) {
                let action = actionCmd["action"] as? String ?? ""
                if action == "sheet" {
                    return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#)
                }
                if action == "detail" {
                    return reply(#""response":{"version":1,"navigation":{"kind":"push","route":"/detail"}}"#)
                }
                expect(actionCmd["fileDrop"] as? Bool == true, "drop sets fileDrop flag on action command")
                if delayComplete {
                    delayComplete = false
                    log.record(["kind": "complete-waiting"])
                    expect(releaseComplete.wait(timeout: .now() + 5) == .success, "complete resumed")
                }
                dropCounter += 1
                return reply(#""fileId":"drop-\#(dropCounter)","response":{"version":1,"files":"# + streamPick + "}")
            }
            let fileRes = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = fileRes["fileId"] as! String
            let status = (fileRes["fileResult"] as? [String: String])?["status"] ?? ""
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id):\#(status)"}"#)
        case "file-result":
            return reply(#""response":{"version":1}"#)
        default:
            return #"{"version":1}"#
        }
    }, fileStreams: streams)

    let validationStarted = DispatchGroup()
    validationStarted.enter()
    let resumeValidation = DispatchSemaphore(value: 0)
    var stallFirstLookup = true
    let filePanel = MacFilePanel(validateDrop: { url, suffixes, limit in
        expect(!Thread.isMainThread, "file metadata is checked on the worker")
        if stallFirstLookup {
            stallFirstLookup = false
            validationStarted.leave()
            expect(resumeValidation.wait(timeout: .now() + 5) == .success, "UI releases the stalled lookup")
        }
        return try MacFileDrop.validatedURL(url, suffixes: suffixes, maxBytes: limit)
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: filePanel)
    renderer.start(directory: dir.path, title: "Drop Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let s = host.attachedSheet { host.endSheet(s) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    let detailPane = split.splitViewItems[2].viewController as! MacPaneController

    func click(_ label: String) {
        let item = host.toolbar!.items.first { $0.label == label }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + label)
    }
    func cancelButton(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { cancelButton(in: $0) }.first
    }

    awaitUI("root drop pane is registered") { contentPane.dropView.isDropRegistered }

    // 1. Highlight enters and clears on draggingExited / draggingEnded / screen change.
    let validPB = dropPasteboard(urls: [validFile])
    defer { validPB.releaseGlobally() }
    let validDrag = FakeDraggingInfo(pasteboard: validPB, window: host)
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "valid drag enters with copy")
    expect(contentPane.dropView.isDropHighlighted, "highlight shown on draggingEntered")
    expect(contentPane.dropView.draggingUpdated(validDrag) == .copy, "valid drag updates with copy")
    contentPane.dropView.draggingExited(validDrag)
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on draggingExited")
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "highlight re-enters")
    contentPane.dropView.draggingEnded(validDrag)
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on draggingEnded")
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "highlight enters before screen change")
    contentPane.placeholder("Transitioning")
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on screen change")
    let restoredRoot = try decodeReply(#"{"version":1,"instance":"root-1","screen":"# + rootScreen + "}").screen!
    contentPane.show(MacSession(instance: "root-1", screen: restoredRoot, editor: nil))

    // 2. Reject malformed payloads without dispatching any Go action.
    for (label, pb) in [
        ("multi-file", dropPasteboard(urls: [validFile, badExtFile])),
        ("non-file URL", dropPasteboard(items: [(.fileURL, "https://example.com/a.txt")])),
    ] {
        defer { pb.releaseGlobally() }
        let info = FakeDraggingInfo(pasteboard: pb, window: host)
        expect(contentPane.dropView.draggingEntered(info) == [], label + " refused in draggingEntered")
        expect(!contentPane.dropView.isDropHighlighted, label + " does not highlight")
        expect(!contentPane.dropView.performDragOperation(info), label + " refused in performDragOperation")
    }
    expect(log.matching("action").isEmpty, "rejected drags dispatch no Go actions")

    // 3. Valid single-file drop streams bytes end-to-end and clears highlight.
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "valid drag ready to drop")
    expect(contentPane.dropView.performDragOperation(validDrag), "valid drop accepted")
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on performDragOperation")
    awaitUI("file metadata lookup is stalled") { validationStarted.wait(timeout: .now()) == .success }
    var uiUpdated = false
    DispatchQueue.main.async { uiUpdated = true }
    awaitUI("AppKit remains responsive while the file lookup is stalled") { uiUpdated }
    expect(host.attachedSheet != nil && !contentPane.dropView.isDropRegistered, "stalled lookup has a cancellable sheet")
    expect(streamLock.withLock { beginCount == 0 }, "metadata is checked before opening the transfer")
    resumeValidation.signal()
    awaitUI("drop-1 completed and settled") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-1" } &&
            host.attachedSheet == nil && contentPane.dropView.isDropRegistered
    }
    let res1 = log.matching("file-result").first { $0["fileId"] as? String == "drop-1" }!
    expect((res1["fileResult"] as? [String: String]) == ["status": "completed"], "drop-1 settled completed")
    expect(res1["values"] as? [String: String] == ["body": "keep draft"], "drop-1 preserved draft values")
    expect(streamLock.withLock { importedByID["drop-1"] == payloadBytes }, "drop-1 streamed exact bytes")
    expect(log.matching("drop-finished").contains { $0["id"] as? String == "drop-1" }, "drop-1 finished import")
    expect(log.matching("drop-release").contains { $0["id"] as? String == "drop-1" }, "drop-1 released")
    let beginsAfterValid = streamLock.withLock { beginCount }

    // 4. Disallowed extension and oversized file fail before opening any stream.
    let badExtPB = dropPasteboard(urls: [badExtFile])
    defer { badExtPB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(FakeDraggingInfo(pasteboard: badExtPB, window: host)), "disallowed extension admitted for stream check")
    awaitUI("drop-2 rejected before stream") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-2" } && contentPane.dropView.isDropRegistered
    }
    let res2 = log.matching("file-result").first { $0["fileId"] as? String == "drop-2" }!
    expect((res2["fileResult"] as? [String: String]) == ["status": "unsupported"], "disallowed extension settles unsupported")

    let hugePB = dropPasteboard(urls: [hugeFile])
    defer { hugePB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(FakeDraggingInfo(pasteboard: hugePB, window: host)), "oversized file admitted for stream check")
    awaitUI("drop-3 rejected before stream") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-3" } && contentPane.dropView.isDropRegistered
    }
    let res3 = log.matching("file-result").first { $0["fileId"] as? String == "drop-3" }!
    expect((res3["fileResult"] as? [String: String]) == ["status": "failed"], "oversized file settles failed")
    expect(streamLock.withLock { beginCount == beginsAfterValid }, "disallowed/oversized files never call beginImport")

    // 5. Alert sheet on main window blocks drops.
    let alertSheet = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 200, height: 100), styleMask: [.titled], backing: .buffered, defer: false)
    host.beginSheet(alertSheet)
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "alert sheet blocks draggingEntered")
    expect(!contentPane.dropView.performDragOperation(validDrag), "alert sheet blocks performDragOperation")
    host.endSheet(alertSheet)
    awaitUI("alert sheet ended") { host.attachedSheet == nil }

    // 6. Cancellation in progress dialog aborts cleanly, keeps draft, refuses concurrent drops while busy.
    streamLock.withLock { blockImportID = "drop-4" }
    expect(contentPane.dropView.performDragOperation(validDrag), "drop-4 starts")
    awaitUI("drop-4 blocked in progress sheet") {
        host.attachedSheet != nil && log.matching("drop-blocked").contains { $0["id"] as? String == "drop-4" }
    }
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "busy transfer blocks second drag")
    expect(!contentPane.dropView.performDragOperation(validDrag), "busy transfer blocks second drop")
    cancelButton(in: host.attachedSheet!.contentView!)!.performClick(nil)
    awaitUI("drop-4 cancelled cleanly") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-4" } &&
            host.attachedSheet == nil && contentPane.dropView.isDropRegistered
    }
    let res4 = log.matching("file-result").filter { $0["fileId"] as? String == "drop-4" }
    expect(res4.count == 1 && (res4[0]["fileResult"] as? [String: String]) == ["status": "cancelled"], "drop-4 settled once as cancelled")
    expect(res4[0]["values"] as? [String: String] == ["body": "keep draft"], "cancelled drop preserves draft")
    expect(log.matching("drop-cancel").contains { $0["id"] as? String == "drop-4" }, "drop-4 called cancel")
    expect(log.matching("drop-release").contains { $0["id"] as? String == "drop-4" }, "drop-4 called release")
    streamLock.withLock { blockImportID = nil }

    // 7. Target mismatch: editing form while drop admission is in flight cancels before opening stream.
    let beginsBeforeMismatch = streamLock.withLock { beginCount }
    delayComplete = true
    expect(contentPane.dropView.performDragOperation(validDrag), "drop-5 starts")
    awaitUI("drop-5 waiting in complete") { !log.matching("complete-waiting").isEmpty }
    contentPane.onFieldChange?("body", "edited during drop")
    releaseComplete.signal()
    awaitUI("drop-5 cancelled on revision mismatch") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-5" } && contentPane.dropView.isDropRegistered
    }
    let res5 = log.matching("file-result").first { $0["fileId"] as? String == "drop-5" }!
    expect((res5["fileResult"] as? [String: String]) == ["status": "cancelled"], "revision mismatch cancels drop")
    expect(res5["values"] as? [String: String] == ["body": "edited during drop"], "newer edit preserved on mismatch")
    expect(streamLock.withLock { beginCount == beginsBeforeMismatch }, "mismatched drop never opens stream")

    // 8. Modal sheet blocks main window; sheet itself accepts drop and aborts on sheet close!
    click("Open Sheet")
    awaitUI("drop sheet is open") { host.attachedSheet?.title == "Drop Sheet" }
    let sheetWin = host.attachedSheet!
    let sheetController = sheetWin.contentViewController as! MacSheetController
    expect(!contentPane.dropView.isDropRegistered, "main window unregistered while sheet is open")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "sheet blocks main window drop")
    expect(sheetController.pane.dropView.isDropRegistered, "opted-in sheet pane is registered")

    let sheetDrag = FakeDraggingInfo(pasteboard: validPB, window: sheetWin)
    streamLock.withLock { blockImportID = "drop-6" }
    expect(sheetController.pane.dropView.draggingEntered(sheetDrag) == .copy, "sheet accepts valid drag")
    expect(sheetController.pane.dropView.performDragOperation(sheetDrag), "sheet starts drop-6")
    awaitUI("drop-6 blocked in sheet progress") {
        sheetWin.attachedSheet != nil && log.matching("drop-blocked").contains { $0["id"] as? String == "drop-6" }
    }
    host.endSheet(sheetWin)
    awaitUI("closing sheet cancels and releases drop-6") {
        log.matching("drop-release").contains { $0["id"] as? String == "drop-6" } &&
            log.matching("file-result").contains { $0["fileId"] as? String == "drop-6" }
    }
    let res6 = log.matching("file-result").filter { $0["fileId"] as? String == "drop-6" }
    expect(res6.count == 1 && (res6[0]["fileResult"] as? [String: String]) == ["status": "cancelled"], "owner loss settles once as cancelled")
    streamLock.withLock { blockImportID = nil }

    // 9. Opening a detail pane without FileDropAction makes detail the front pane and disables drops on content.
    awaitUI("root ready after sheet close") { host.attachedSheet == nil && contentPane.dropView.isDropRegistered }
    click("Show Detail")
    awaitUI("detail pane shown") { detailPane.screen?.route == "/detail" }
    expect(!contentPane.dropView.isDropRegistered && !detailPane.dropView.isDropRegistered,
           "detail without FileDropAction disables drop on both panes")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "background content pane refuses drag while detail is open")
    expect(detailPane.dropView.draggingEntered(validDrag) == [], "detail pane without FileDropAction refuses drag")

    // 10. Window-close teardown during an active drop stream cancels and releases once without double settlement.
    let closeLog = FileWireLog()
    let closeUnblock = DispatchSemaphore(value: 0)
    let closeStreams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, _, _, _ in closeLog.record(["kind": "begin", "id": id]) },
        writeImport: { id, _ in
            closeLog.record(["kind": "blocked", "id": id])
            expect(closeUnblock.wait(timeout: .now() + 5) == .success, "window close unblocks worker")
        },
        finishImport: { id in closeLog.record(["kind": "finish", "id": id]) },
        readExport: { _ in Data() },
        check: { _ in },
        cancel: { id in closeLog.record(["kind": "cancel", "id": id]); closeUnblock.signal() },
        release: { id in closeLog.record(["kind": "release", "id": id]) }
    )
    let closeBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        closeLog.record(input)
        switch input["kind"] as? String {
        case "hello": return #"{"version":1,"connection":"close-drop","contract":{"capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream","drop"]}}}"#
        case "open": return #"{"version":1,"instance":"close-root","screen":"# + rootScreen + #","editor":"# + draft + "}"
        case "action": return #"{"version":1,"response":{"version":1}}"#
        case "complete":
            let request = input["requestId"] as? String
            if closeLog.matching("action").contains(where: { $0["requestId"] as? String == request }) {
                return #"{"version":1,"fileId":"drop-close-1","response":{"version":1,"files":"# + streamPick + "}}"
            }
            return #"{"version":1,"response":{"version":1}}"#
        case "file-result": return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    }, fileStreams: closeStreams)
    let closeRenderer = GofastrMacRenderer(backend: closeBackend)
    closeRenderer.start(directory: dir.path, title: "Close Drop")
    let closeHost = NSApp.windows.first { $0.delegate === closeRenderer }!
    defer { closeHost.orderOut(nil); closeRenderer.stop() }
    let closeSplit = closeHost.contentViewController as! NSSplitViewController
    let closePane = closeSplit.splitViewItems[1].viewController as! MacPaneController
    awaitUI("close-drop root ready") { closePane.dropView.isDropRegistered }
    let closeDrag = FakeDraggingInfo(pasteboard: validPB, window: closeHost)
    expect(closePane.dropView.performDragOperation(closeDrag), "close-drop starts")
    awaitUI("close-drop blocked in worker") {
        closeHost.attachedSheet != nil && closeLog.matching("blocked").contains { $0["id"] as? String == "drop-close-1" }
    }
    closeHost.delegate = nil
    NotificationCenter.default.post(name: NSWindow.willCloseNotification, object: closeHost)
    awaitUI("window close cancels, releases, and settles once") {
        closeLog.matching("cancel").contains { $0["id"] as? String == "drop-close-1" } &&
            closeLog.matching("release").contains { $0["id"] as? String == "drop-close-1" } &&
            closeLog.matching("file-result").contains { $0["fileId"] as? String == "drop-close-1" }
    }
    let closeResults = closeLog.matching("file-result").filter { $0["fileId"] as? String == "drop-close-1" }
    expect(closeResults.count == 1 && (closeResults[0]["fileResult"] as? [String: String]) == ["status": "cancelled"],
           "window close settles drop once as cancelled")
    expect(closeResults[0]["values"] as? [String: String] == ["body": "keep draft"],
           "window close preserves draft values")
    expect(closeLog.matching("finish").isEmpty, "window close never finishes import")
}

func checkFileDropLegacyDowngrade(in dir: URL) throws {
    let validFile = dir.appendingPathComponent("LegacyCheck.txt")
    try Data("legacy".utf8).write(to: validFile)
    let streams = GofastrMacFileStreams(
        chunkSize: 32 << 10,
        beginImport: { _, _, _, _ in }, writeImport: { _, _ in }, finishImport: { _ in },
        readExport: { _ in Data() }, check: { _ in }, cancel: { _ in }, release: { _ in }
    )
    let rootScreen = #"{"route":"/","title":"Legacy","fileDropAction":"import","actions":[{"id":"import","label":"Import"}],"text":"Legacy host."}"#

    for mode in ["protocol-error", "invalid-command", "stream-only", "contract-omitted", "windows-first", "drop-first"] {
        let log = FileWireLog()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input)
            switch input["kind"] as? String {
            case "hello":
                let ops = ((input["hello"] as? [String: Any])?["operations"] as? [String: [String]])?["files/v1"]
                let caps = (input["hello"] as? [String: Any])?["capabilities"] as? [String: String]
                let both = mode == "windows-first" || mode == "drop-first"
                if both, caps?["secondary-windows/v1"] != nil, mode == "windows-first" || ops == ["stream"] {
                    return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"secondary-windows/v1\""}}"#
                }
                if mode == "protocol-error" || both, ops?.contains("drop") == true {
                    return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}"#
                }
                if mode == "invalid-command", ops?.contains("drop") == true {
                    throw MacFailure(message: "nativeui: invalid command")
                }
                if mode == "stream-only" {
                    return #"{"version":1,"connection":"legacy-conn","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream"]}}}"#
                }
                if mode == "contract-omitted" {
                    expect(ops == ["stream", "drop", "bookmarks"], "legacy peer accepted the original hello")
                } else {
                    expect(ops == ["stream"], "downgraded hello advertises stream only for " + mode)
                }
                return #"{"version":1,"connection":"legacy-conn"}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)

        let renderer = GofastrMacRenderer(backend: backend)
        renderer.start(directory: dir.path, title: "Legacy " + mode)
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let contentPane = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("legacy root opened for " + mode) { contentPane.screen?.route == "/" }
        let both = mode == "windows-first" || mode == "drop-first"
        let expectedHellos = both ? 4 : (["stream-only", "contract-omitted"].contains(mode) ? 1 : 3)
        if both { expect(!renderer.secondaryWindowsEnabled, "secondary downgrade survives file fallback") }
        expect(log.matching("hello").count == expectedHellos, "hello count for " + mode)
        let pb = dropPasteboard(urls: [validFile])
        defer { pb.releaseGlobally() }
        let drag = FakeDraggingInfo(pasteboard: pb, window: host)
        expect(!contentPane.dropView.isDropRegistered, "drop disabled after downgrade for " + mode)
        expect(contentPane.dropView.draggingEntered(drag) == [], "drag rejected after downgrade for " + mode)
        expect(!contentPane.dropView.performDragOperation(drag), "performDragOperation rejected after downgrade for " + mode)
    }
}
`

// runtimeDropDriver drives the compiled AppKit renderer over stdin/stdout JSON
// RPC against a real Go nativeui.NewRuntime and macfilebind in the parent test.
const runtimeDropDriver = `
import AppKit

func expect(_ condition: Bool, _ message: String) {
    if !condition {
        FileHandle.standardError.write(Data(("FAIL: " + message + "\n").utf8))
        exit(1)
    }
}

func awaitUI(_ message: String, _ condition: () -> Bool) {
    let deadline = Date().addingTimeInterval(10)
    while !condition() && Date() < deadline {
        RunLoop.current.run(until: Date().addingTimeInterval(0.01))
    }
    expect(condition(), message)
}

final class RuntimeRPC {
    private let lock = NSLock()

    func call(_ request: [String: Any]) throws -> [String: Any] {
        return try lock.withLock {
            let encoded = try JSONSerialization.data(withJSONObject: request)
            var line = encoded
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else {
                throw MacFailure(message: "RPC pipe closed")
            }
            let obj = try JSONSerialization.jsonObject(with: Data(responseLine.utf8)) as! [String: Any]
            if obj["ok"] as? Bool == true {
                return obj
            }
            throw MacFailure(message: obj["error"] as? String ?? "RPC failed")
        }
    }
}

final class DriverDraggingInfo: NSObject, NSDraggingInfo {
    var draggingDestinationWindow: NSWindow?
    var draggingSourceOperationMask: NSDragOperation = .copy
    var draggingLocation: NSPoint = .zero
    var draggedImageLocation: NSPoint = .zero
    var draggedImage: NSImage? = nil
    var draggingPasteboard: NSPasteboard
    var draggingSource: Any? = nil
    var draggingSequenceNumber: Int = 1
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination: Bool = false
    var numberOfValidItemsForDrop: Int = 1
    var springLoadingHighlight: NSSpringLoadingHighlight = .none

    init(pasteboard: NSPasteboard, window: NSWindow) {
        self.draggingPasteboard = pasteboard
        self.draggingDestinationWindow = window
        super.init()
    }

    func slideDraggedImage(to screenPoint: NSPoint) {}
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?,
                                classes classArray: [AnyClass], searchOptions: [NSPasteboard.ReadingOptionKey: Any],
                                using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
    func resetSpringLoading() {}
}

func makePB(_ url: URL) -> NSPasteboard {
    let pb = NSPasteboard.withUniqueName()
    let item = NSPasteboardItem()
    item.setString(url.absoluteString, forType: .fileURL)
    pb.writeObjects([item])
    return pb
}

func containsText(_ view: NSView, _ text: String) -> Bool {
    if let field = view as? NSTextField, !field.isHidden, field.stringValue == text { return true }
    return view.subviews.contains { containsText($0, text) }
}

let args = CommandLine.arguments
expect(args.count == 6, "expected dataDir, validPath, badExtPath, oversizedPath, scenario")
let dataDir = args[1]
let validURL = URL(fileURLWithPath: args[2])
let badExtURL = URL(fileURLWithPath: args[3])
let oversizedURL = URL(fileURLWithPath: args[4])
let scenario = args[5]
let admissionReplied = DispatchSemaphore(value: 0)
let resumeAdmission = DispatchSemaphore(value: 0)
let copyBlocked = DispatchSemaphore(value: 0)
let resumeCopy = DispatchSemaphore(value: 0)

let rpc = RuntimeRPC()

func makeBackend(legacyRejectDrop: Bool) -> GofastrMacBackend {
    let streams = GofastrMacFileStreams(
        chunkSize: 32 << 10,
        beginImport: { id, dir, name, mediaType in
            _ = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        },
        writeImport: { id, data in
            _ = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            if scenario == "stop-copy" {
                copyBlocked.signal()
                expect(resumeCopy.wait(timeout: .now() + 5) == .success, "stop unblocks the copy")
            }
        },
        finishImport: { id in
            _ = try rpc.call(["op": "finishImport", "id": id])
        },
        readExport: { _ in Data() },
        check: { id in
            _ = try rpc.call(["op": "check", "id": id])
        },
        cancel: { id in
            _ = try? rpc.call(["op": "cancel", "id": id])
            if scenario == "stop-copy" { resumeCopy.signal() }
        },
        release: { id in
            _ = try? rpc.call(["op": "release", "id": id])
        }
    )
    return GofastrMacBackend(
        start: { _ in },
        stop: { _ = try rpc.call(["op": "stop"]) },
        root: { "/" },
        command: { payload in
            let res = try rpc.call(["op": "command", "payload": payload, "legacyRejectDrop": legacyRejectDrop])
            let reply = res["reply"] as! String
            if scenario == "stop-admission", try decodeReply(reply).fileId != nil {
                admissionReplied.signal()
                expect(resumeAdmission.wait(timeout: .now() + 5) == .success, "stop drains the admission reply")
            }
            return reply
        },
        fileStreams: streams
    )
}

if scenario == "round-trip" {
    try checkRoundTrip()
    try checkLegacyRuntime()
} else {
    try checkAdmissionAndStop()
}
_ = try rpc.call(["op": "done"])

func checkRoundTrip() throws {
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: false))
    renderer.start(directory: dataDir, title: "Runtime Drop")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController

    awaitUI("runtime root opened with drop enabled") { contentPane.dropView.isDropRegistered }
    // Edit the form so an unsaved draft is active during all drops.
    contentPane.onFieldChange?("body", "draft survives drop")

    // 1. Valid multi-chunk drop.
    let validPB = makePB(validURL)
    defer { validPB.releaseGlobally() }
    let validDrag = DriverDraggingInfo(pasteboard: validPB, window: host)
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "runtime accepts valid drag")
    expect(contentPane.dropView.performDragOperation(validDrag), "runtime starts valid drop")
    awaitUI("valid drop continuation announcement rendered") {
        containsText(host.contentView!, "Imported dropped.txt (81920 bytes)") && contentPane.dropView.isDropRegistered
    }

    // 2. Disallowed extension drop rejected before opening stream.
    let badExtPB = makePB(badExtURL)
    defer { badExtPB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(DriverDraggingInfo(pasteboard: badExtPB, window: host)), "badExt enters stream check")
    awaitUI("badExt settles unsupported") {
        containsText(host.contentView!, "File access is unavailable") && contentPane.dropView.isDropRegistered
    }

    // 3. Oversized file drop rejected before opening stream.
    let hugePB = makePB(oversizedURL)
    defer { hugePB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(DriverDraggingInfo(pasteboard: hugePB, window: host)), "oversized enters stream check")
    awaitUI("oversized settles failed") {
        containsText(host.contentView!, "File access failed") && contentPane.dropView.isDropRegistered
    }
}

// Legacy runtime rejects "drop", so the renderer downgrades to ["stream"].
func checkLegacyRuntime() throws {
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: true))
    renderer.start(directory: dataDir, title: "Legacy Runtime Drop")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController

    awaitUI("legacy runtime root opened") { contentPane.screen?.route == "/" }
    let validPB = makePB(validURL)
    defer { validPB.releaseGlobally() }
    let validDrag = DriverDraggingInfo(pasteboard: validPB, window: host)
    expect(!contentPane.dropView.isDropRegistered, "legacy downgrade disables drop registration")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "legacy downgrade rejects drag")
    expect(!contentPane.dropView.performDragOperation(validDrag), "legacy downgrade rejects drop")
}

func checkAdmissionAndStop() throws {
    let filePanel = MacFilePanel()
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: false), filePanel: filePanel)
    renderer.start(directory: dataDir, title: "Drop Admission")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let view = pane.dropView
    awaitUI("root opened") { pane.screen?.route == "/" }
    let pb = makePB(validURL)
    defer { pb.releaseGlobally() }
    let drag = DriverDraggingInfo(pasteboard: pb, window: host)

    switch scenario {
    case "missing-contract":
        expect(!view.isDropRegistered, "hello without a contract leaves drops unregistered")
        expect(view.draggingEntered(drag) == [], "hello without a contract refuses hover")
        expect(!view.performDragOperation(drag), "hello without a contract refuses drop")
    case "hover":
        let unavailablePB = makePB(validURL.deletingLastPathComponent().appendingPathComponent("unavailable.txt"))
        defer { unavailablePB.releaseGlobally() }
        let unavailableDrag = DriverDraggingInfo(pasteboard: unavailablePB, window: host)
        expect(view.draggingEntered(unavailableDrag) == .copy, "hover admits a local file URL without checking its path")
        expect(view.draggingUpdated(unavailableDrag) == .copy, "drag update leaves path lookup to the worker")
        expect(view.prepareForDragOperation(unavailableDrag), "drag preparation leaves path lookup to the worker")
        expect(view.performDragOperation(unavailableDrag), "drop starts asynchronous path validation")
        awaitUI("unavailable path settles without opening a stream") {
            containsText(host.contentView!, "File access is unavailable") && view.isDropRegistered
        }
    case "modal":
        let modal = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 200, height: 100), styleMask: [.titled],
                            backing: .buffered, defer: false)
        let session = NSApp.beginModalSession(for: modal)
        expect(NSApp.modalWindow === modal && host.attachedSheet == nil, "standalone application-modal window is active")
        expect(view.draggingEntered(drag) == [], "application-modal window refuses hover")
        expect(!view.prepareForDragOperation(drag), "application-modal window refuses preparation")
        expect(!view.performDragOperation(drag), "application-modal window refuses final admission")
        NSApp.updateWindows()
        awaitUI("application-modal window unregisters the pane") { !view.isDropRegistered }
        NSApp.endModalSession(session)
        modal.orderOut(nil)
        host.makeKeyAndOrderFront(nil)
        NSApp.updateWindows()
        awaitUI("dismissing the modal restores registration") { view.isDropRegistered }
        renderer.stop()
        expect(!view.isDropRegistered, "stop unregisters an idle pane")
    case "stop-admission":
        expect(view.performDragOperation(drag), "admission starts")
        var replied = false
        awaitUI("Go issued a transfer ticket") {
            if !replied { replied = admissionReplied.wait(timeout: .now()) == .success }
            return replied
        }
        // Leave the reply queued for AppKit until synchronous stop returns.
        resumeAdmission.signal()
        renderer.stop()
        var drained = false
        DispatchQueue.main.async { drained = true }
        awaitUI("main queue drained the admission reply") { drained }
        expect(host.attachedSheet == nil, "late admission reply cannot open a copy sheet")
        expect(!view.isDropRegistered && !view.performDragOperation(drag), "stopped renderer refuses further drops")
    case "stop-copy":
        expect(view.performDragOperation(drag), "copy starts")
        var blocked = false
        awaitUI("a chunk was written to the Go ticket") {
            if !blocked { blocked = copyBlocked.wait(timeout: .now()) == .success }
            return blocked
        }
        expect(host.attachedSheet != nil, "copy sheet is attached before stop")
        let stopped = DispatchGroup()
        stopped.enter()
        DispatchQueue.global().async { renderer.stop(); stopped.leave() }
        awaitUI("off-main stop returns") { stopped.wait(timeout: .now()) == .success }
        awaitUI("off-main stop dismisses the copy sheet") { host.attachedSheet == nil }
        awaitUI("cancel unblocks the worker and clears the transfer") { !filePanel.isBusy }
        expect(!view.isDropRegistered && !view.performDragOperation(drag), "stopped renderer refuses further drops")
    default:
        expect(false, "unknown admission scenario")
    }
}
`

func TestFileDropRoundTripWithRuntime(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, runtimeDropDriver)
	for _, scenario := range []string{"round-trip", "missing-contract", "hover", "modal", "stop-admission", "stop-copy"} {
		t.Run(scenario, func(t *testing.T) { testFileDropWithRuntime(t, exe, scenario) })
	}
}

func testFileDropWithRuntime(t *testing.T, exe, scenario string) {
	t.Helper()
	workDir := t.TempDir()
	dataDir := filepath.Join(workDir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 80<<10)
	for i := range payload {
		payload[i] = byte('a' + (i % 26))
	}
	wantDigest := sha256.Sum256(payload)
	validPath := filepath.Join(workDir, "dropped.txt")
	if err := os.WriteFile(validPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	badExtPath := filepath.Join(workDir, "wrong.bin")
	if err := os.WriteFile(badExtPath, []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	oversizedPath := filepath.Join(workDir, "too-big.txt")
	if err := os.WriteFile(oversizedPath, bytes.Repeat([]byte("x"), 200<<10), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu              sync.Mutex
		importedCount   int
		importedName    string
		importedType    string
		importedDigest  string
		importedDraft   string
		beginImportCnt  int
		legacyDowngrade bool
	)

	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:          "Drop Form",
				FileDropAction: "import",
				Actions:        []nativeui.Action{{ID: "import", Label: "Import File", Primary: true}},
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text", Value: ""}},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID: "import",
					StreamPick: &files.StreamPick{
						Title:      "Import Text",
						Extensions: []string{".txt"},
						MaxBytes:   128 << 10,
					},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				defer result.Handle.Close()
				info := result.Handle.Info()
				reader, err := result.Handle.Open()
				if err != nil {
					return nativeui.Result{}, err
				}
				defer reader.Close()
				got, err := io.ReadAll(reader)
				if err != nil {
					return nativeui.Result{}, err
				}
				sum := sha256.Sum256(got)
				mu.Lock()
				importedCount++
				importedName = info.Name
				importedType = info.MediaType
				importedDigest = hex.EncodeToString(sum[:])
				importedDraft = req.Values["body"]
				mu.Unlock()
				return nativeui.Result{
					Announcement: fmt.Sprintf("Imported %s (%d bytes)", info.Name, info.Size),
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, dataDir, validPath, badExtPath, oversizedPath, scenario)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	writeResp := func(resp map[string]any) {
		encoded, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("marshal RPC reply: %v", err)
		}
		if _, err := stdin.Write(append(encoded, '\n')); err != nil {
			t.Fatalf("write RPC reply: %v", err)
		}
	}

	doneReceived := false
	stopped := false
	tickets := make(map[string]int)
	var actions, results, cancels, finishes, stops int
	for scanner.Scan() {
		var req struct {
			Op               string `json:"op"`
			Payload          string `json:"payload"`
			LegacyRejectDrop bool   `json:"legacyRejectDrop"`
			ID               string `json:"id"`
			Dir              string `json:"dir"`
			Name             string `json:"name"`
			MediaType        string `json:"mediaType"`
			Data             string `json:"data"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatalf("decode RPC request: %v (%s)", err, scanner.Text())
		}
		switch req.Op {
		case "command":
			var parsed nativeui.Command
			if err := json.Unmarshal([]byte(req.Payload), &parsed); err != nil {
				t.Fatal(err)
			}
			if scenario != "round-trip" && stopped {
				t.Errorf("command %q reached stopped backend", parsed.Kind)
			}
			switch parsed.Kind {
			case "action":
				actions++
			case "file-result":
				results++
			}
			if req.LegacyRejectDrop {
				if parsed.Kind == "hello" && parsed.Hello != nil {
					for _, op := range parsed.Hello.Operations[nativeui.CapabilityFiles] {
						if op == nativeui.FileDropOperation {
							mu.Lock()
							legacyDowngrade = true
							mu.Unlock()
							writeResp(map[string]any{
								"ok":    true,
								"reply": `{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}`,
							})
							goto nextReq
						}
					}
				}
			}
			reply, err := rt.CommandJSON(ctx, req.Payload)
			if err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				var decoded nativeui.Reply
				if err := json.Unmarshal([]byte(reply), &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.FileID != "" {
					if _, exists := tickets[decoded.FileID]; !exists {
						tickets[decoded.FileID] = 0
						t.Cleanup(func() { macfilebind.Release(decoded.FileID) })
					}
				}
				if scenario == "missing-contract" && parsed.Kind == "hello" {
					decoded.Contract = nil
					data, err := json.Marshal(decoded)
					if err != nil {
						t.Fatal(err)
					}
					reply = string(data)
				}
				writeResp(map[string]any{"ok": true, "reply": reply})
			}
		case "beginImport":
			mu.Lock()
			beginImportCnt++
			mu.Unlock()
			if err := macfilebind.BeginImport(req.ID, req.Dir, req.Name, req.MediaType); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "writeImport":
			raw, err := base64.StdEncoding.DecodeString(req.Data)
			if err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else if err := macfilebind.WriteImport(req.ID, raw); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "finishImport":
			finishes++
			if err := macfilebind.FinishImport(req.ID); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "check":
			if err := macfilebind.Check(req.ID); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "cancel":
			cancels++
			macfilebind.Cancel(req.ID)
			writeResp(map[string]any{"ok": true})
		case "release":
			if _, exists := tickets[req.ID]; !exists {
				t.Errorf("release for an unknown ticket")
			}
			if scenario != "round-trip" && stopped {
				t.Error("ticket released after backend stop")
			}
			tickets[req.ID]++
			macfilebind.Release(req.ID)
			writeResp(map[string]any{"ok": true})
		case "stop":
			stops++
			stopped = true
			writeResp(map[string]any{"ok": true})
		case "done":
			doneReceived = true
			writeResp(map[string]any{"ok": true})
			goto finished
		default:
			t.Fatalf("unexpected RPC op %q", req.Op)
		}
	nextReq:
	}
finished:
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("driver exited with error: %v\nstderr:\n%s", err, stderr.String())
	}
	if !doneReceived {
		t.Fatalf("driver stopped before done\nstderr:\n%s", stderr.String())
	}

	for id, releases := range tickets {
		if releases != 1 {
			t.Errorf("ticket %s released %d times, want one", id, releases)
		}
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("temporary files left in dataDir: %v, %v", entries, err)
	}
	if scenario != "round-trip" {
		wantActions, wantTickets, wantResults, wantBegin, wantCancel := 0, 0, 0, 0, 0
		switch scenario {
		case "hover":
			wantActions, wantTickets, wantResults = 1, 1, 1
		case "stop-admission":
			wantActions, wantTickets = 1, 1
		case "stop-copy":
			wantActions, wantTickets, wantBegin, wantCancel = 1, 1, 1, 1
		}
		if actions != wantActions || len(tickets) != wantTickets || results != wantResults ||
			beginImportCnt != wantBegin || cancels != wantCancel || finishes != 0 || importedCount != 0 || stops != 1 {
			t.Fatalf("%s: actions/tickets/results/begins/cancels/finishes/imports/stops = %d/%d/%d/%d/%d/%d/%d/%d, want %d/%d/%d/%d/%d/0/0/1",
				scenario, actions, len(tickets), results, beginImportCnt, cancels, finishes, importedCount, stops,
				wantActions, wantTickets, wantResults, wantBegin, wantCancel)
		}
		return
	}

	mu.Lock()
	defer mu.Unlock()
	if importedCount != 1 {
		t.Fatalf("importedCount = %d, want 1", importedCount)
	}
	if importedName != "dropped.txt" || importedType != "text/plain" {
		t.Fatalf("imported metadata = (%q, %q), want (dropped.txt, text/plain)", importedName, importedType)
	}
	if importedDigest != hex.EncodeToString(wantDigest[:]) {
		t.Fatalf("imported sha256 = %s, want %s", importedDigest, hex.EncodeToString(wantDigest[:]))
	}
	if importedDraft != "draft survives drop" {
		t.Fatalf("imported draft = %q, want %q", importedDraft, "draft survives drop")
	}
	if beginImportCnt != 1 {
		t.Fatalf("beginImportCnt = %d, want 1 (disallowed and oversized drops must not open a stream)", beginImportCnt)
	}
	if !legacyDowngrade {
		t.Fatal("legacy downgrade path did not execute")
	}
}
