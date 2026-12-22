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
        save: { _, _, _, _ in "{\"ok\":true}" },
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
    "{\"id\":\"d1\",\"revision\":\"bad revision\"}",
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
var saveRevisions: [String] = []
var cancelCalls: [String] = []
var nextSaveResponse = "{\"ok\":true}"
let bridge = IOSBlockEditorBridge(
    save: { s, r, t, m in
        saveRevisions.append(r)
        saveCalls.append((s, t, m))
        return nextSaveResponse
    },
    cancel: { s in
        cancelCalls.append(s)
    }
)

// Guarded when readOnly, empty session, invalid session, or nil bridge.
expect(!coordinator.startSave(readOnly: true, session: "blk-1", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "readOnly blocked")
expect(!coordinator.startSave(readOnly: false, session: "", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "empty session blocked")
expect(!coordinator.startSave(readOnly: false, session: "bad", revision: "", title: "T", markdown: "M", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "invalid session blocked")
expect(!coordinator.startSave(readOnly: false, session: "blk-1", revision: "", title: "T", markdown: "M", bridge: nil, onStart: {}, onComplete: { _, _, _, _ in }), "nil bridge blocked")
expect(saveCalls.isEmpty, "zero calls on guarded attempts")

// Save success + duplicate-save guard.
var startedCount = 0
var completions: [(Bool, String, String)] = []
let started1 = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    revision: "r1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started1 && coordinator.isSaving && startedCount == 1, "save 1 started")
let dup = coordinator.startSave(
    readOnly: false,
    session: "blk-ok1",
    revision: "r1",
    title: "Title 1",
    markdown: "# Body 1",
    bridge: bridge,
    onStart: { startedCount += 1 },
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(!dup && startedCount == 1 && workQueue.count == 1, "duplicate save blocked")
workQueue.removeFirst()()
expect(saveCalls.count == 1 && saveCalls[0].0 == "blk-ok1" && saveCalls[0].1 == "Title 1" && saveCalls[0].2 == "# Body 1", "bridge save args")
mainQueue.removeFirst()()
expect(!coordinator.isSaving && completions.count == 1 && completions[0].0 == true, "save 1 succeeded")
expect(saveRevisions == ["r1"], "save carries the revision")
expect(GofastrBlockEditorSaveCoordinator.parseResponse("{\"ok\":true,\"revision\":\"r7\"}") == (true, "r7"), "revision parsed")

// Save error response.
nextSaveResponse = "{\"ok\":false,\"error\":\"disk full\"}"
let started2 = coordinator.startSave(
    readOnly: false,
    session: "blk-err1",
    revision: "r1",
    title: "Title 2",
    markdown: "M2",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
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
    revision: "r1",
    title: "Title 3",
    markdown: "M3",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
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
    revision: "r1",
    title: "Title 4",
    markdown: "M4",
    bridge: bridge,
    onStart: {},
    onComplete: { ok, t, m, _ in completions.append((ok, t, m)) }
)
expect(started4, "save 4 started")
coordinator.dispose(bridge: bridge)
expect(cancelCalls == ["blk-cancel1", "blk-dispose1"], "dispose notifies bridge.cancel")
expect(!coordinator.startSave(readOnly: false, session: "blk-after", revision: "", title: "Title 5", markdown: "M5", bridge: bridge, onStart: {}, onComplete: { _, _, _, _ in }), "disposed blocks save")

var base = GofastrBlockEditorTextBase(title: "T", markdown: "One", revision: "r1")
expect(base.offer(title: "T", markdown: "Two", revision: "r2", currentTitle: "T", currentMarkdown: "One", held: false) && base.revision == "r2", "clean editor shows newer text")
expect(!base.offer(title: "T", markdown: "Three", revision: "r3", currentTitle: "T", currentMarkdown: "Mine", held: true) && base.waiting && base.revision == "r2", "unsaved text keeps its revision")
expect(!base.offer(title: "T", markdown: "Two", revision: "r4", currentTitle: "T", currentMarkdown: "Mine", held: true) && !base.waiting && base.revision == "r4", "same text moves the revision")
base.saved(title: "T", markdown: "Mine", revision: "r5")
expect(base.revision == "r5" && base.markdown == "Mine", "a save moves the revision")
base.saved(title: "T", markdown: "Mine 2", revision: "")
expect(base.revision == "r5", "a save without a revision keeps it")
expect(!base.offer(title: "T", markdown: "Landed", revision: "r6", currentTitle: "T", currentMarkdown: "Landed", held: true) && base.revision == "r6", "a save that landed is recognized")
expect(!base.offer(title: "T", markdown: "Other", revision: "", currentTitle: "T", currentMarkdown: "Mine", held: true) && !base.waiting, "no revisions, no notice")
_ = base.offer(title: "T", markdown: "Older", revision: "r7", currentTitle: "T", currentMarkdown: "Mine", held: true)
base.saving()
_ = base.offer(title: "T", markdown: "Older", revision: "r7", currentTitle: "T", currentMarkdown: "Mine", held: true)
base.saved(title: "T", markdown: "Mine", revision: "r8")
expect(!base.waiting, "a save replaces the text it was warned about")
base.saving()
_ = base.offer(title: "T", markdown: "Newest", revision: "r9", currentTitle: "T", currentMarkdown: "Mine", held: true)
base.saved(title: "T", markdown: "Mine", revision: "r8")
expect(base.waiting, "text that arrived during a save still waits")
expect(base.offer(title: "T", markdown: "Newest", revision: "r9", currentTitle: "T", currentMarkdown: "Mine", held: false) && base.revision == "r9", "waiting text shows once nothing holds it")
let oldBlocks = GofastrBlockMarkdown.parse("One\n\nTwo")
let newBlocks = GofastrBlockMarkdown.parse("Zero\n\nOne\n\nTwo")
let settledBase = GofastrBlockEditorTextBase(title: "T", markdown: "One\n\nTwo", revision: "r1")
expect(settledBase.settled(title: "T", blocks: oldBlocks), "loaded text is settled")
expect(!settledBase.settled(title: "T ", blocks: oldBlocks), "a space after the title is not")
expect(!settledBase.settled(title: "T", blocks: oldBlocks + [GofastrEditorBlock(kind: .paragraph)]), "a new empty paragraph is not")
let keptBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: newBlocks)
expect(keptBlocks.count == 3 && keptBlocks[1].id == oldBlocks[0].id && keptBlocks[2].id == oldBlocks[1].id, "unchanged blocks are kept")
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: keptBlocks) == 2, "follows its block")
let editedBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: GofastrBlockMarkdown.parse("Zero\n\nOne\n\nTwo more\n\nEnd"))
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: editedBlocks) == 2, "a changed block is found by the one above it")
let dividedBlocks = GofastrBlockEditorTextBase.keep(oldBlocks, in: GofastrBlockMarkdown.parse("One\n\n---\n\nThree"))
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: dividedBlocks) != 1, "a divider takes no text")
expect(GofastrBlockEditorTextBase.follow(1, from: oldBlocks, to: GofastrBlockMarkdown.parse("Gone")) == 0, "stays in range")

// 4. Triggers, ToolbarActions decoding & validation.
let richPayload = """
{
  "id": "doc-rich",
  "title": "Spec",
  "triggers": [
    {
      "prefix": "@",
      "label": "People",
      "presentation": "popover",
      "items": [
        {"id": "u1", "label": "Alice Chen", "subtitle": "Design", "badge": "lead", "tint": "#3B82F6", "keywords": "ui ux", "insertText": "[@Alice](user:u1)", "tokenLabel": "@Alice", "event": "ev_mention"},
        {"id": "u2", "label": "Bob Lee", "subtitle": "Infra", "insertText": "[@Bob](user:u2)", "tokenLabel": "@Bob"}
      ]
    },
    {
      "prefix": "[[",
      "label": "Pages",
      "presentation": "sheet",
      "items": [
        {"id": "p1", "label": "Launch Plan", "insertText": "[[page:p1]]", "tokenLabel": "Launch Plan", "tint": "#10B981"}
      ]
    },
    {
      "prefix": ":",
      "label": "Command",
      "presentation": "action",
      "event": "ev_cmd"
    }
  ],
  "toolbarActions": [
    {"id": "tb1", "label": "Mention", "icon": "at", "triggerPrefix": "@"},
    {"id": "tb2", "label": "Cite", "icon": "quote", "insertText": "> Line 1\\n> — Source"},
    {"id": "tb3", "label": "Publish", "icon": "doc", "event": "ev_pub"}
  ]
}
"""
let richDoc = try GofastrBlockEditorDocument.decode(richPayload)
expect(richDoc.triggers?.count == 3, "decoded 3 triggers")
expect(richDoc.toolbarActions?.count == 3, "decoded 3 toolbarActions")
expect(richDoc.triggers?[0].resolvedPresentation == "popover", "popover presentation")
expect(richDoc.triggers?[2].resolvedPresentation == "action", "action presentation")

let badRichPayloads = [
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@ \",\"items\":[]}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\"},{\"prefix\":\"@\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\":\",\"presentation\":\"action\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\",\"presentation\":\"popup\"}]}",
    "{\"id\":\"d1\",\"triggers\":[{\"prefix\":\"@\",\"items\":[{\"id\":\"u1\",\"label\":\"A\",\"tint\":\"#FFF\"}]}]}",
    "{\"id\":\"d1\",\"toolbarActions\":[{\"id\":\"a1\",\"label\":\"Go\",\"triggerPrefix\":\"@\"}]}",
    "{\"id\":\"d1\",\"toolbarActions\":[{\"id\":\"a1\",\"label\":\"A\"},{\"id\":\"a1\",\"label\":\"B\"}]}"
]
for bad in badRichPayloads {
    var threw = false
    do { _ = try GofastrBlockEditorDocument.decode(bad) } catch { threw = true }
    expect(threw, "expected decode reject for \(bad)")
}

// 5. GofastrBlockTriggerEngine detect & filter.
let trigs = richDoc.triggers ?? []
let mAt = GofastrBlockTriggerEngine.detect(in: "Hello @ali" as NSString, cursorLocation: 10, triggers: trigs)
expect(mAt?.trigger.prefix == "@" && mAt?.query == "ali" && mAt?.replaceRange == NSRange(location: 6, length: 4), "detect @ trigger")

let mWiki = GofastrBlockTriggerEngine.detect(in: "See [[Launch Pl" as NSString, cursorLocation: 15, triggers: trigs)
expect(mWiki?.trigger.prefix == "[[" && mWiki?.query == "Launch Pl" && mWiki?.replaceRange == NSRange(location: 4, length: 11), "detect [[ trigger with space")

let mClosedWiki = GofastrBlockTriggerEngine.detect(in: "See [[Launch]] more" as NSString, cursorLocation: 19, triggers: trigs)
expect(mClosedWiki == nil, "closed [[ ]] does not match")

let mMidWord = GofastrBlockTriggerEngine.detect(in: "email@host" as NSString, cursorLocation: 10, triggers: trigs)
expect(mMidWord == nil, "mid-word @ does not match")

let filtered = GofastrBlockTriggerEngine.filter(items: trigs[0].items ?? [], query: "ux")
expect(filtered.count == 1 && filtered[0].id == "u1", "keyword filter matches u1")

// 6. GofastrBlockTokenCodec serialize, tokenRanges & atomic range expansion.
let attr = NSMutableAttributedString(string: "Hi ")
let tok1 = NSAttributedString(string: "\u{2009}@Alice\u{2009}", attributes: [
    .blockEditorTokenInsertText: "[@Alice](user:u1)",
    .blockEditorTokenID: "id-1"
])
let tok2 = NSAttributedString(string: "\u{2009}@Alice\u{2009}", attributes: [
    .blockEditorTokenInsertText: "[@Alice](user:u1)",
    .blockEditorTokenID: "id-2"
])
attr.append(tok1)
attr.append(tok2)
attr.append(NSAttributedString(string: " done"))
expect(GofastrBlockTokenCodec.serialize(attr) == "Hi [@Alice](user:u1)[@Alice](user:u1) done", "adjacent identical-wire tokens serialize separately")
let tRanges = GofastrBlockTokenCodec.tokenRanges(in: attr)
expect(tRanges.count == 2 && tRanges[0] == NSRange(location: 3, length: 8) && tRanges[1] == NSRange(location: 11, length: 8), "token ranges distinct")
let expanded = GofastrBlockTokenCodec.expandedRange(in: attr, intersecting: NSRange(location: 10, length: 1))
expect(expanded == NSRange(location: 3, length: 8), "backspacing last char of token expands to full token")
let mInsideToken = GofastrBlockTriggerEngine.detect(in: attr.string as NSString, tokenRanges: tRanges, cursorLocation: 9, triggers: trigs)
expect(mInsideToken == nil, "trigger detection ignores ranges overlapping tokens")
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
