//gofastr:test-reads render/ios/

package blockeditor_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode unavailable")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	host, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit sources: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "BlockEditorCatalog.swift")
	catalogSrc := `func installBlockEditor() {
    GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(
        save: { _, _, _ in "{\"ok\":true}" },
        cancel: { _ in }
    )
    MobileComponentExtensions.install([GofastrBlockEditorComponent.self])
}
`
	if err := os.WriteFile(catalog, []byte(catalogSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-typecheck",
		"-target", "arm64-apple-ios16.0-simulator", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"), catalog, "GofastrBlockEditor.swift"}, host...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("typecheck UIKit adapter with renderer: %v\n%s", err, output)
	}
}

func TestIOSFoundationMarkdownAndDecode(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: compiles Foundation Swift fixture")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("swiftc unavailable")
	}
	dir := t.TempDir()
	mainFile := filepath.Join(dir, "main.swift")
	harness := `import Foundation

func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        fputs("FAIL: \(msg)\n", stderr)
        exit(1)
    }
}

// 1. Document decode & Markdown round-trip.
let payload = """
{"id":"doc-1","title":"Notes","subtitle":"Draft","badge":"V1","markdown":"# Heading\\n\\n- [x] Ship\\n- [ ] Polish\\n\\n> [!NOTE]\\n> Remember tests\\n\\n` + "```" + `swift\\nprint(1)\\n` + "```" + `\\n\\n---","saveSession":"blk-0123456789abcdef"}
"""
let doc = try GofastrBlockEditorDocument.decode(payload)
expect(doc.id == "doc-1", "doc id")
expect(doc.saveSession == "blk-0123456789abcdef", "saveSession")
expect(doc.canSave == true, "canSave")

let noSessionDoc = try GofastrBlockEditorDocument.decode("{\"id\":\"doc-nosave\"}")
expect(noSessionDoc.canSave == false, "canSave false without saveSession")
let readOnlyDoc = try GofastrBlockEditorDocument.decode("{\"id\":\"doc-ro\",\"readOnly\":true,\"saveSession\":\"blk-1234\"}")
expect(readOnlyDoc.canSave == false, "canSave false when readOnly")

let parsed = GofastrBlockMarkdown.parse(doc.markdown ?? "")
expect(parsed.count == 6, "parsed count \(parsed.count)")
expect(parsed[0].kind == .heading1 && parsed[0].text == "Heading", "heading1")
expect(parsed[1].kind == .todo && parsed[1].checked && parsed[1].text == "Ship", "todo checked")
expect(parsed[2].kind == .todo && !parsed[2].checked && parsed[2].text == "Polish", "todo unchecked")
expect(parsed[3].kind == .callout && parsed[3].text == "Remember tests", "callout")
expect(parsed[4].kind == .code && parsed[4].language == "swift" && parsed[4].text == "print(1)", "code")
expect(parsed[5].kind == .divider, "divider")
let rendered = GofastrBlockMarkdown.render(parsed)
let reparsed = GofastrBlockMarkdown.parse(rendered)
expect(reparsed.map(\.kind) == parsed.map(\.kind), "round-trip kinds")
expect(reparsed.map(\.text) == parsed.map(\.text), "round-trip texts")
expect(reparsed.map(\.checked) == parsed.map(\.checked), "round-trip checked")
expect(reparsed.map(\.language) == parsed.map(\.language), "round-trip language")

// Empty headings/lists, nested code fences, and ASCII-only numbered prefix.
let edgeInput: [GofastrEditorBlock] = [
    GofastrEditorBlock(kind: .heading1, text: ""),
    GofastrEditorBlock(kind: .heading2, text: ""),
    GofastrEditorBlock(kind: .heading3, text: ""),
    GofastrEditorBlock(kind: .bullet, text: ""),
    GofastrEditorBlock(kind: .numbered, text: ""),
    GofastrEditorBlock(kind: .code, text: "line\n` + "```" + `go\nx\n` + "```" + `", language: "md")
]
let edgeRendered = GofastrBlockMarkdown.render(edgeInput)
let edgeReparsed = GofastrBlockMarkdown.parse(edgeRendered)
expect(edgeReparsed.map(\.kind) == edgeInput.map(\.kind), "edge kinds")
expect(edgeReparsed.map(\.text) == edgeInput.map(\.text), "edge texts")
expect(edgeReparsed.map(\.language) == edgeInput.map(\.language), "edge language")
let arabicNumber = GofastrBlockMarkdown.parse("١. not numbered")
expect(arabicNumber.count == 1 && arabicNumber[0].kind == .paragraph, "non-ASCII digits stay paragraph")

// 2. Payload validation rejections.
let invalidPayloads = [
    "{\"id\":\"\"}",
    "{\"id\":\"../bad\"}",
    "{\"id\":\".\"}",
    "{\"id\":\"..\"}",
    "{\"id\":\"d1\",\"saveSession\":\"https://example.com/save\"}",
    "{\"id\":\"d1\",\"saveSession\":\"blk-\"}",
    "{\"id\":\"d1\",\"saveSession\":\"blk-../bad\"}",
    "{\"id\":\"d1\",\"saveSession\":\"not-blk\"}"
]
for bad in invalidPayloads {
    var threw = false
    do { _ = try GofastrBlockEditorDocument.decode(bad) } catch { threw = true }
    expect(threw, "expected decode failure for \(bad)")
}
let tooManyMD = String(repeating: "- x\\n", count: 2001)
var threwBlocks = false
do { _ = try GofastrBlockEditorDocument.decode("{\"id\":\"d1\",\"markdown\":\"\(tooManyMD)\"}") } catch { threwBlocks = true }
expect(threwBlocks, "expected MaxBlocks decode failure")

// 3. SaveCoordinator with mock IOSBlockEditorBridge.
var workQueue: [() -> Void] = []
var mainQueue: [() -> Void] = []
let coordinator = GofastrBlockEditorSaveCoordinator(
    dispatchWork: { workQueue.append($0) },
    dispatchMain: { mainQueue.append($0) }
)

var saveCalls: [(String, String, String)] = []
var cancelCalls: [String] = []
var nextSaveResponse = "{\"ok\":true}"
let bridge = IOSBlockEditorBridge(
    save: { s, t, m in
        saveCalls.append((s, t, m))
        return nextSaveResponse
    },
    cancel: { s in
        cancelCalls.append(s)
    }
)

// Guarded when readOnly, empty session, invalid session, or nil bridge.
expect(!coordinator.startSave(readOnly: true, session: "blk-1", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _ in }), "readOnly blocked")
expect(!coordinator.startSave(readOnly: false, session: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _ in }), "empty session blocked")
expect(!coordinator.startSave(readOnly: false, session: "bad", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _ in }), "invalid session blocked")
expect(!coordinator.startSave(readOnly: false, session: "blk-1", title: "T", markdown: "M", bridge: nil, onStart: {}, onComplete: { _, _, _ in }), "nil bridge blocked")
expect(saveCalls.isEmpty, "zero calls on guarded attempts")

// Save success + duplicate-save guard.
var startedCount = 0
var completions: [(Bool, String, String)] = []
let started1 = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m in completions.append((ok, t, m)) }
)
expect(started1 && coordinator.isSaving && startedCount == 1, "save 1 started")
let dup = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m in completions.append((ok, t, m)) }
)
expect(!dup && startedCount == 1 && workQueue.count == 1, "duplicate save blocked")
workQueue.removeFirst()()
expect(saveCalls.count == 1 && saveCalls[0].0 == "blk-ok1" && saveCalls[0].1 == "Title 1" && saveCalls[0].2 == "# Body 1", "bridge save args")
mainQueue.removeFirst()()
expect(!coordinator.isSaving && completions.count == 1 && completions[0].0 == true, "save 1 succeeded")

// Save error response.
nextSaveResponse = "{\"ok\":false,\"error\":\"disk full\"}"
let started2 = coordinator.startSave(
    readOnly: false,
    session: "blk-err1",
    title: "Title 2",
    markdown: "M2",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m in completions.append((ok, t, m)) }
)
expect(started2, "save 2 started")
workQueue.removeFirst()()
mainQueue.removeFirst()()
expect(!coordinator.isSaving && completions.count == 2 && completions[1].0 == false, "save 2 failed cleanly")

// Cancel in-flight save + generation fence drops stale completion.
nextSaveResponse = "{\"ok\":true}"
let started3 = coordinator.startSave(
    readOnly: false,
    session: "blk-cancel1",
    title: "Title 3",
    markdown: "M3",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m in completions.append((ok, t, m)) }
)
expect(started3 && coordinator.isSaving, "save 3 started")
workQueue.removeFirst()()
coordinator.cancelInFlightSave(bridge: bridge)
expect(!coordinator.isSaving, "cancel clears isSaving")
expect(cancelCalls == ["blk-cancel1"], "cancel calls bridge.cancel")
// Stale main-queue completion must be ignored!
mainQueue.removeFirst()()
expect(completions.count == 2, "stale completion ignored by generation fence")

// Dispose cancels active save and blocks future saves.
let started4 = coordinator.startSave(
    readOnly: false,
    session: "blk-dispose1",
    title: "Title 4",
    markdown: "M4",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m in completions.append((ok, t, m)) }
)
expect(started4, "save 4 started")
coordinator.dispose(bridge: bridge)
expect(cancelCalls == ["blk-cancel1", "blk-dispose1"], "dispose notifies bridge.cancel")
expect(!coordinator.startSave(readOnly: false, session: "blk-after", title: "Title 5", markdown: "M5", bridge: bridge, onStart: {}, onComplete: { _, _, _ in }), "disposed blocks save")
`
	if err := os.WriteFile(mainFile, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fixture")
	compExt := filepath.Join("..", "..", "render", "ios", "GofastrComponentExtensions.swift")
	if output, err := exec.Command(swiftc, "-o", bin, mainFile, compExt, "GofastrBlockEditor.swift").CombinedOutput(); err != nil {
		t.Fatalf("compile Foundation fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("run Foundation fixture: %v\n%s", err, output)
	}
}
