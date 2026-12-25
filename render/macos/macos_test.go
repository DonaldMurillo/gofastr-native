package macos

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// checkProgram drives renderer decisions and controlled AppKit windows.
// It emits the print result commands for Go to verify when its checks pass.
const checkProgram = `
import AppKit
import PDFKit
import ImageIO
import UniformTypeIdentifiers

switch CommandLine.arguments.dropFirst().first {
case "sectioned-refresh":
    _ = NSApplication.shared
    try checkSectionedRefreshSelection()
    print("ok")
    exit(0)
case "stale-move-menu":
    _ = NSApplication.shared
    try checkStaleMoveMenu()
    print("ok")
    exit(0)
default:
    break
}

if CommandLine.arguments.count == 3, !CommandLine.arguments[1].hasPrefix("/") {
    _ = NSApplication.shared
    let dir = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
    switch CommandLine.arguments[1] {
    case "--app-menu":
        try checkMenuLogic()
        try checkMenuWiring(in: dir)
    case "status-action": try checkStatusItemMenuSyncAndGating(in: dir)
    case "status-close": try checkStatusItemCloseGuardsDrafts(in: dir)
    case "status-stop": try checkStatusItemLifecycle(in: dir)
    case "window-stop-main", "window-stop-worker":
        checkSecondaryWindowStop(in: dir, worker: CommandLine.arguments[1] == "window-stop-worker")
    default: expect(false, "unknown renderer check")
    }
    print("ok")
    exit(0)
}

switch CommandLine.arguments.dropFirst().first {
case "secure-editor":
    try checkSecureFieldEditor()
    print("ok")
    exit(0)
case "secure-navigation":
    try checkSecureNavigation()
    exit(0)
default:
    break
}

let opened = try decodeReply(#"{"version":1,"instance":"i1","revision":0,"screen":{"route":"/notes","title":"Notes","tabs":[{"id":"notes","label":"Notes","route":"/","icon":"notes"},{"id":"settings","label":"Settings","route":"/settings","icon":"settings"}],"activeTab":"notes","actions":[{"id":"new","label":"New","icon":"compose"},{"id":"about","label":"About","icon":"info","leading":true},{"id":"archive","label":"Archive","commit":true},{"id":"save","label":"Save","primary":true}],"list":{"rows":[{"id":"1","title":"First","subtitle":"Body","destination":"/notes/1","trailingActions":[{"id":"trash","label":"Trash","role":"destructive"}]},{"id":"2","title":"Off","destination":"","disabled":true}],"empty":"No notes"},"unknownField":true}}"#)
let list = opened.screen!
expect(opened.instance == "i1", "instance")
expect(list.list?.rows.count == 2, "rows")
expect(list.list?.rows[0].rowActions.map { $0.id } == ["trash"], "row actions")
expect(list.list?.rows[0].opens == true, "a row with a destination opens")
expect(list.list?.rows[1].opens == false, "a disabled row does not open")
expect(list.tabs?.map { $0.id } == ["notes", "settings"], "tabs")
expect(list.activeTab == "notes", "active tab")

let layout = macToolbarLayout(list.actions!)
expect(layout.buttons.map { $0.id } == ["new", "about", "save"], "actions with icons and the primary action get buttons")
expect(layout.more.map { $0.id } == ["archive"], "the rest go in More")
expect(macSymbol("compose") == "square.and.pencil", "compose symbol")
expect(macSymbol("unknown") == nil, "unknown icons have no symbol")
for icon in ["compose", "info", "share", "file", "photo", "audio", "notes", "settings", "refresh", "device", "build"] {
    expect(NSImage(systemSymbolName: macSymbol(icon)!, accessibilityDescription: nil) != nil, "symbol for " + icon)
}

let pushed = try response(#"{"version":1,"navigation":{"kind":"push","route":"/notes/9"},"screen":{"route":"/notes/9","title":"Nine","text":"Body"}}"#)
expect(macStep(for: pushed, from: .content) == .show("/notes/9"), "a push from the list shows beside it")
expect(macStep(for: pushed, from: .detail) == .push("/notes/9"), "a push from the detail goes deeper")
let sheet = try response(#"{"version":1,"navigation":{"kind":"sheet","route":"/about"}}"#)
expect(macStep(for: sheet, from: .content) == .present("/about"), "a sheet opens over the window")
expect(macStep(for: sheet, from: .detail) == .present("/about"), "a sheet from the detail opens over the window too")
expect(macStep(for: sheet, from: .sheet) == .push("/about"), "a sheet from a sheet goes deeper in it")
expect(macStep(for: pushed, from: .sheet) == .push("/notes/9"), "a push in a sheet stays in it")
let dismissed = try response(#"{"version":1,"navigation":{"kind":"dismiss"}}"#)
expect(macStep(for: dismissed, from: .sheet) == .pop(.sheet), "dismiss ends the sheet")
let saved = try response(#"{"version":1,"navigation":{"kind":"pop"},"announcement":"Note saved","saved":{"route":"/notes/7","draftKey":"k7"}}"#)
expect(macStep(for: saved, from: .detail) == .pop(.detail), "pop")
expect(saved.saved?.route == "/notes/7", "saved route")
let replaced = try response(#"{"version":1,"screen":{"route":"/notes","title":"Notes"}}"#)
expect(macStep(for: replaced, from: .content) == .replace(.content), "a screen without navigation replaces its column")
let quiet = try response(#"{"version":1,"announcement":"Done"}"#)
expect(macStep(for: quiet, from: .detail) == .reload, "a result without a screen reloads")
// An action's note stays only on the screens the action led to.
expect(macNoteRoutes(.reload, current: "/apps/1") == ["/apps/1"], "a note stays on the screen that reloads")
expect(macNoteRoutes(.push("/apps/1/log"), current: "/apps/1") == ["/apps/1", "/apps/1/log"], "and on the one it pushes")
expect(macNoteRoutes(.pop(.detail), current: "/apps/1").isEmpty, "a pop leaves it to the pane it returns to")

// A list's search, filters, paging and selection.
let queried = try decodeReply(#"{"version":1,"instance":"q1","screen":{"route":"/","title":"Notes","values":{"search":"milk","view":"archived","tag":"","page":"2","page_scope":"x","selected":"[]"},"list":{"searchKey":"search","searchPlaceholder":"Search your notes","selection":{"key":"selected","selected":["b"],"maximum":2},"paging":{"key":"page","next":"3","label":"Load more"},"filters":[{"key":"view","label":"View","kind":"select","value":"archived","required":true,"options":[{"value":"active","label":"Active"},{"value":"archived","label":"Archived"}]},{"key":"tag","label":"Tag","kind":"select","value":"","options":[{"value":"","label":"All tags"},{"value":"shared","label":"Shared","disabled":true}]},{"key":"done","label":"Done only","kind":"toggle","value":"false"},{"key":"since","label":"Since","kind":"date","value":""}],"rows":[{"id":"a","title":"A","destination":"/notes/a"},{"id":"b","title":"B","destination":"/notes/b"},{"id":"c","title":"C","destination":"/notes/c"}]}}}"#).screen!
let queriedList = queried.list!
let listSession = MacSession(instance: "q1", screen: queried, editor: nil)
expect(listSession.values["search"] == "milk", "a list keeps the values it was read with")
expect(queriedList.queryValues(listSession.values) == ["search": "milk", "view": "archived", "tag": "", "page": "2"], "a reload sends only the list's query")
expect(macQuery(queriedList, current: listSession.values, changing: "view", to: "active") == ["search": "milk", "view": "active", "tag": "", "page": ""], "a filter change starts from the first page")
expect(macQuery(queriedList, current: listSession.values, changing: "page", to: "3")["page"] == "3", "Load More asks for the next page")
expect(macSelectionValue(["b", "a"]) == #"["a","b"]"#, "a selection goes as a sorted JSON array")
let asked = try decodeReply(#"{"version":1,"presentationId":"p9","response":{"version":1,"presentation":{"id":"trash","kind":"confirmation","title":"Move notes to Trash?","choices":[{"id":"cancel","label":"Cancel","role":"cancel"},{"id":"apply","label":"Move to Trash","role":"destructive"}],"dismissible":true,"commit":true}}}"#)
expect(asked.presentationId == "p9", "presentation identity")
let question = asked.response!.presentation!
expect(macAlertChoices(question).map(\.id) == ["apply", "cancel"], "the action is the default button and Cancel comes last")
expect(!macAlertHasDefault(macAlertChoices(question)), "Return never confirms a destructive choice")
let open = try decodeReply(#"{"version":1,"response":{"version":1,"presentation":{"id":"tag","kind":"dialog","title":"Tag","choices":[{"id":"apply","label":"Apply"}],"selection":{"options":[{"id":"none","label":"No tag"},{"id":"work","label":"Work","detail":"Job","disabled":true}],"selected":[],"multiple":false,"min":1,"max":1},"dismissible":true}}}"#).response!.presentation!
expect(macAlertChoices(open).map(\.id) == ["apply", ""], "a dismissible question without Cancel gets one")
expect(macAlertHasDefault(macAlertChoices(open)), "Return answers with a plain choice")
expect(open.selection?.single == true && open.selection?.options[1].disabled == true, "one tag at a time")
expect(macSelectionValue([]) == "[]", "an empty selection")
let menu = macFilterMenu(queriedList, values: listSession.values)
expect(menu.map(\.key) == ["view", "tag", "done"], "selects and switches are offered as filters")
expect(menu[0].choices.map(\.chosen) == [false, true], "the current option is checked")
expect(menu[1].choices.map(\.enabled) == [true, false], "a disabled option is shown but cannot be chosen")
expect(menu[2].choices == [.init(value: "true", label: "Done only", chosen: false, enabled: true)], "a switch turns on")
expect(macFilterMenu(nil, values: [:]).isEmpty, "no list, no filters")

// A form, a restored draft over it, and the line under it.
let editorJSON = #"{"version":1,"instance":"e1","screen":{"route":"/notes/new","title":"New note","form":{"style":"document","detailsTitle":"Note details","fields":[{"key":"title","label":"Title","value":"","kind":"text","style":"title","required":true},{"key":"body","label":"Note","value":"","kind":"multiline"},{"key":"pinned","label":"Pinned","value":"false","kind":"toggle","style":"detail"},{"key":"tag","label":"Tag","value":"","kind":"select","style":"detail","options":[{"value":"","label":"No tag"},{"value":"work","label":"Work"},{"value":"old","label":"Old","disabled":true}]},{"key":"reminder_date","label":"Reminder date","value":"","kind":"date","style":"detail"},{"key":"reminder_time","label":"Reminder time","value":"","kind":"time","style":"detail"}],"draft":{"key":"d","changed":"Unsaved changes · draft kept","restored":"Draft restored","title":"Keep your draft?","message":"Not saved yet.","keepEditing":"Keep Editing","keepDraft":"Keep Draft","discard":"Discard Changes"}},"components":[{"kind":"gallery"}]},"editor":{"baseline":{"title":""},"values":{"title":"Draft title","body":"Draft body","stray":"x"},"revision":3,"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false,"canNavigate":true}}"#
let editorReply = try decodeReply(editorJSON)
let session = MacSession(instance: editorReply.instance!, screen: editorReply.screen!, editor: editorReply.editor)
let form = session.screen.form!
expect(form.isDocument, "document form")
expect(session.values["title"] == "Draft title" && session.values["body"] == "Draft body", "a restored draft fills the fields")
expect(session.values["stray"] == nil, "draft values without a field are dropped")
expect(session.values["pinned"] == "false", "fields keep their own values")
expect(session.dirty, "a restored draft is unsaved")
expect(session.status == "Draft restored", "restored status")
session.changed = true
expect(session.status == "Draft restored", "still restored while editing")
let clean = MacSession(instance: "e2", screen: editorReply.screen!, editor: nil)
expect(!clean.dirty, "an untouched form is clean")
expect(clean.status == nil, "no status without one")
clean.changed = true
expect(clean.status == "Unsaved changes · draft kept", "changed status")
let plain = try decodeReply(#"{"version":1,"instance":"p1","screen":{"route":"/","title":"Speech","form":{"status":"Ready","fields":[{"key":"text","label":"Text","value":"Hi","kind":"multiline"}]}}}"#)
let speech = MacSession(instance: "p1", screen: plain.screen!, editor: nil)
speech.changed = true
expect(speech.dirty && speech.status == "Ready", "a form without a draft keeps its own status")
expect(MacLeavePrompt(nil).title == "Discard your changes?", "a prompt without a draft asks to discard")
expect(MacLeavePrompt(form.draft).keepDraft == "Keep Draft" && MacLeavePrompt(nil).discard == "Discard Changes", "leave prompt words")
func leaveEditor(_ fields: String) throws -> MacEditor {
    try JSONDecoder().decode(MacEditor.self, from: Data(("{\"baseline\":{},\"values\":{},\"dirty\":true,\"restored\":false,\"draftStored\":false," + fields + "}").utf8))
}
let mayLeave = try leaveEditor(#""pending":false,"unknown":false,"canLeave":true"#)
expect(macLeaveOutcome(mayLeave, sent: 4, current: 4) == .leave, "an approved leave leaves")
expect(macLeaveOutcome(mayLeave, sent: 4, current: 5) == .typed, "typing during the leave keeps the form open")
expect(macLeaveOutcome(try leaveEditor(#""pending":false,"unknown":false,"canLeave":false"#), sent: 4, current: 4) == .ask, "a dirty form asks")
expect(macLeaveOutcome(try leaveEditor(#""pending":true,"unknown":false,"canLeave":false"#), sent: 4, current: 4) == .wait("Wait for the save to finish before leaving."), "a pending save waits")
expect(session.screen.hasUndrawnContent, "unknown components are flagged")

expect(macParseDate("2024-02-29", kind: "date") != nil, "leap day")
expect(macParseDate("2023-02-29", kind: "date") == nil, "no such day")
expect(macParseDate("", kind: "date") == nil, "empty date")
expect(macParseDate("24:00", kind: "time") == nil, "no such time")
expect(macFormatDate(macParseDate("2024-06-01", kind: "date")!, kind: "date") == "2024-06-01", "date round trip")
expect(macFormatDate(macParseDate("07:05", kind: "time")!, kind: "time") == "07:05", "time round trip")

do {
    _ = try decodeReply("not json")
    expect(false, "bad JSON decoded")
} catch {}
do {
    _ = try decodeReply(#"{"version":2}"#)
    expect(false, "another protocol version decoded")
} catch {}

// The views build without a window, and the form reports edits.
let pane = MacPaneController(column: .detail)
pane.view.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
pane.show(MacSession(instance: "l1", screen: list, editor: nil))
pane.select(route: "/notes/1")
pane.show(session)
pane.showErrors(["tag": "Choose a tag."])
pane.placeholder("No Selection")
let listPane = MacPaneController(column: .content)
listPane.view.frame = NSRect(x: 0, y: 0, width: 400, height: 400)
listPane.show(listSession)
expect(listPane.selectedRows.map(\.id) == ["b"], "a new list starts with the rows it names selected")
listPane.show(MacSession(instance: "q2", screen: queried, editor: nil))
expect(listPane.selectedRows.map(\.id) == ["b"], "a reload keeps the selection")
// A context menu acts on the row it was opened on, even after a reload
// moves that row, and on nothing once the row is gone.
func trashList(_ ids: [String]) throws -> MacScreen {
    let rows = ids.map { #"{"id":""# + $0 + #"","title":""# + $0 + #"","destination":"/notes/"# + $0 + #"","trailingActions":[{"id":"trash","label":"Move to Trash","role":"destructive"}]}"# }
    return try decodeReply(#"{"version":1,"screen":{"route":"/","title":"Notes","list":{"rows":["# + rows.joined(separator: ",") + "]}}}").screen!
}
expect(macRowKey(try trashList(["a"]).list!.rows[0]) == "id:a", "a row is known by its ID")
let menuPane = MacPaneController(column: .content)
menuPane.view.frame = NSRect(x: 0, y: 0, width: 400, height: 400)
var trashed: [String] = []
menuPane.onRowAction = { row, action in trashed.append(row.id! + ":" + action.id) }
menuPane.show(MacSession(instance: "m1", screen: try trashList(["a", "b", "c"]), editor: nil))
menuPane.select(route: "/notes/b")
let rowMenu = NSMenu()
menuPane.menuNeedsUpdate(rowMenu)
let trashIndex = rowMenu.items.firstIndex { $0.title == "Move to Trash" }!
menuPane.show(MacSession(instance: "m2", screen: try trashList(["c", "a", "b"]), editor: nil))
rowMenu.performActionForItem(at: trashIndex)
expect(trashed == ["b:trash"], "the menu's row is found by ID after a reload")
menuPane.show(MacSession(instance: "m3", screen: try trashList(["c", "a"]), editor: nil))
rowMenu.performActionForItem(at: trashIndex)
expect(trashed == ["b:trash"], "a row that is gone gets no action")

let sheetController = MacSheetController()
sheetController.configure(MacSession(instance: "s1", screen: try decodeReply(#"{"version":1,"screen":{"route":"/about","title":"About","text":"Hi","actions":[{"id":"close","label":"Done","primary":true}]}}"#).screen!, editor: nil), canGoBack: true, isPreview: false)
sheetController.pane.show(session)
let sidebar = MacSidebarController()
sidebar.view.frame = NSRect(x: 0, y: 0, width: 200, height: 300)
sidebar.show(list.tabs!)
sidebar.select("settings")

var edits: [String: String] = [:]
let formView = MacFormView(form: form, values: session.values)
formView.onChange = { edits[$0] = $1 }
formView.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
formView.setValues(["pinned": "true", "tag": "work", "reminder_date": "2024-06-01"])
formView.setErrors(["reminder_time": "Choose a time."])
let date = MacDateField(kind: "date", optional: true, label: "Reminder date")
expect(date.value == "", "an optional date starts empty")
date.value = "2024-06-01"
expect(date.value == "2024-06-01", "a date keeps its value")
date.value = ""
expect(date.value == "", "an optional date clears")
let time = MacDateField(kind: "time", optional: false, label: "Time")
expect(macParseDate(time.value, kind: "time") != nil, "a required time always has a value")
` + fileChecksRun + `
try checkMediaWiring()

checkPDFWorkerPendingPayload()
try checkPDFBoundsAndRasterizer()
try checkPDFWiring()
try checkPDFMultiPreviewCoordination()
try checkPDFCancellationAndCleanup()
try checkFileStreams(in: filesTemp, helloFile: URL(fileURLWithPath: CommandLine.arguments[1]))
try checkMultiFileImports(in: filesTemp)
try checkFileDropPolicy(in: filesTemp)
try checkFileDropWiring(in: filesTemp)
try checkFileDropLegacyDowngrade(in: filesTemp)
try checkDesktopServices()
try checkClipboardImageServices()
try checkClipboardFileServices(in: filesTemp)
try checkServiceWiring(in: filesTemp)
try checkClipboardImageWiring(in: filesTemp)
try checkClipboardFileWiring(in: filesTemp, resultFile: URL(fileURLWithPath: ProcessInfo.processInfo.environment["GOFASTR_CLIPBOARD_FILES_RESULT"]!))
try checkClipboardFilesLegacyHelloDowngrade(in: filesTemp)
try checkServiceHistoryRenewal(in: filesTemp)
try checkShareAdapter(in: filesTemp)
try checkShareWiring(in: filesTemp)
try checkFileShareWiring(in: filesTemp)
checkSecondaryWindowRouteValidation()
for acceptsSecondaryWindows in [false, true] {
    for quit in [false, true] {
        try checkSecondaryWindowsLegacyDiscard(in: filesTemp, acceptsSecondaryWindows: acceptsSecondaryWindows, quit: quit)
    }
}
try checkSecondaryWindowsLegacyDiscard(in: filesTemp, acceptsSecondaryWindows: true, quit: true, multiple: true)
try checkSecondaryWindowsLifecycle(in: filesTemp)
try checkSecondaryWindowsIndependentToolbars(in: filesTemp)
try checkSecondaryWindowsShouldTerminate(in: filesTemp)
try checkStatusItemProjection()
try checkStatusItemDynamicReplaceAndStale(in: filesTemp)
let sectionedFixtureDir = URL(fileURLWithPath: ProcessInfo.processInfo.environment["GOFASTR_SECTIONED_FIXTURE_DIR"]!, isDirectory: true)
try checkSectionedLists(in: sectionedFixtureDir)
try checkListReordering(in: sectionedFixtureDir)
try checkSectionedAndReorderRendererWiring(in: filesTemp)
try checkGridAndRichText(fixturesPath: CommandLine.arguments[2], in: filesTemp)
let collectionFixtures = try JSONDecoder().decode(GalleryGridRichTextFixtures.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2]))).collection
checkOrdinarySheetSelection(collectionFixtures, in: filesTemp)
try checkGridQuery(collectionFixtures, in: filesTemp)
try checkRejectedGridActions(collectionFixtures)
try checkEmptyGrid(collectionFixtures)
let formFixturesPath = ProcessInfo.processInfo.environment["GOFASTR_FORM_FIXTURES"]!
try checkGalleryDecodingAndControls(fixturesPath: formFixturesPath)
try checkFormControlsRendererWiring(in: filesTemp, fixturesPath: formFixturesPath)
try checkTables(in: URL(fileURLWithPath: CommandLine.arguments[1]).deletingLastPathComponent())
try checkPrintAdapter()
let printResults = try checkPrintWiring(in: filesTemp)
print(String(decoding: printResults, as: UTF8.self))
`

var (
	macZeroWarnOnce sync.Once
	macZeroWarnErr  error
)

func requireMacSwiftZeroWarnings(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the AppKit renderer builds only on macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
	macZeroWarnOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gofastr-mac-warn-")
		if err != nil {
			macZeroWarnErr = err
			return
		}
		defer os.RemoveAll(dir)
		sources, err := swiftcheck.ReadSourcesFromFS(Sources)
		if err != nil {
			macZeroWarnErr = err
			return
		}
		modCache, err := swiftcheck.ModuleCacheDir("macosx")
		if err != nil {
			macZeroWarnErr = err
			return
		}
		swiftFiles := make([]string, 0, len(sources))
		for _, src := range sources {
			path := filepath.Join(dir, src.Name)
			if err := os.WriteFile(path, src.Data, 0o600); err != nil {
				macZeroWarnErr = err
				return
			}
			swiftFiles = append(swiftFiles, path)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		args := append([]string{
			"--sdk", "macosx", "swiftc",
			"-parse-as-library", "-typecheck", "-warnings-as-errors",
			"-j", strconv.Itoa(swiftcheck.Jobs()),
			"-module-cache-path", modCache,
			"-target", targetTriple() + "-apple-macos14",
		}, swiftFiles...)
		if out, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
			macZeroWarnErr = &macSwiftError{err: err, out: string(out)}
		}
	})
	if macZeroWarnErr != nil {
		t.Fatalf("swiftc -warnings-as-errors failed: %v", macZeroWarnErr)
	}
}

type macSwiftError struct {
	err error
	out string
}

func (e *macSwiftError) Error() string {
	return e.err.Error() + "\n" + e.out
}

func compileMacSwift(t *testing.T, mainSource string, extraLibraries ...string) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the AppKit renderer builds only on macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
	dir := t.TempDir()
	writeTableFixtures(t, dir)
	main := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(main, []byte(mainSource), 0o600); err != nil {
		t.Fatal(err)
	}
	const sharedImports = "import AppKit\nimport PDFKit\nimport ImageIO\nimport UniformTypeIdentifiers\n"
	libPaths := make([]string, 0, len(extraLibraries))
	for i, src := range extraLibraries {
		p := filepath.Join(dir, "checks-"+strconv.Itoa(i)+".swift")
		if err := os.WriteFile(p, []byte(sharedImports+src), 0o600); err != nil {
			t.Fatal(err)
		}
		libPaths = append(libPaths, p)
	}
	exe := filepath.Join(dir, "check")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pre, err := swiftcheck.Prepare(ctx, t, swiftcheck.BaseSpec{
		SDK:        "macosx",
		Partition:  "macosx",
		Target:     targetTriple() + "-apple-macos14",
		ModuleName: "GofastrMacChecks",
		Sources:    swiftcheck.SourcesFromFS(t, Sources),
	})
	if err != nil {
		t.Fatalf("swiftc: %v", err)
	}
	if len(libPaths) > 0 {
		if err := pre.LinkExecutableSplit(ctx, dir, exe, main, libPaths...); err != nil {
			t.Fatalf("swiftc: %v", err)
		}
		return exe
	}
	if err := pre.LinkExecutable(ctx, dir, exe, false, nil, main); err != nil {
		t.Fatalf("swiftc: %v", err)
	}
	return exe
}

func TestRendererCompilesAndDecides(t *testing.T) {
	t.Parallel()
	const expectHelper = `
let filesTemp = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
func expect(_ condition: Bool, _ message: String) {
    if !condition { print("FAIL: " + message); exit(1) }
}
func response(_ json: String) throws -> MacResponse {
    try decodeReply(#"{"version":1,"response":"# + json + "}").response!
}
`
	exe := compileMacSwift(t, checkProgram,
		expectHelper,
		fileChecks, streamFileChecks, mediaChecks, pdfChecks, serviceChecks, sharingChecks, menuChecks,
		printChecks, secondaryWindowChecks, dropChecks, statusItemChecks,
		sectionedListChecks, gridRichTextChecks, formControlChecks, tableChecks,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dir := filepath.Dir(exe)
	for _, check := range []string{"status-action", "status-close", "status-stop", "window-stop-main", "window-stop-worker"} {
		t.Run(check, func(t *testing.T) {
			out, err := exec.CommandContext(ctx, exe, check, t.TempDir()).CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "ok" {
				t.Fatalf("check: %v\n%s", err, out)
			}
		})
	}
	fixtureDir := filepath.Join(dir, "sectioned-fixtures")
	if err := os.MkdirAll(fixtureDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rt, conn, reorderInstance := prepareSectionedListFixtures(t, fixtureDir)
	fixturesPath := writeFormControlFixtures(t, dir)
	clipboardFilesResultFile := filepath.Join(dir, "clipboard-files-result.json")
	run := func(t *testing.T, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Env = append(os.Environ(), "GOFASTR_FORM_FIXTURES="+fixturesPath, "GOFASTR_SECTIONED_FIXTURE_DIR="+fixtureDir,
			"GOFASTR_CLIPBOARD_FILES_RESULT="+clipboardFilesResultFile)
		out, err := cmd.Output()
		if err != nil {
			if failure, ok := err.(*exec.ExitError); ok {
				t.Fatalf("check: %v\n%s\n%s", err, out, failure.Stderr)
			}
			t.Fatalf("check: %v", err)
		}
		return out
	}
	helloFile := filepath.Join(dir, "stream-hello.json")
	t.Run("app-menu", func(t *testing.T) {
		out, err := exec.CommandContext(ctx, exe, "--app-menu", dir).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("check: %v\n%s", err, out)
		}
	})
	t.Run("sectioned-refresh", func(t *testing.T) {
		if out := run(t, "sectioned-refresh"); strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("unexpected check output: %s", out)
		}
	})
	t.Run("stale-move-menu", func(t *testing.T) {
		if out := run(t, "stale-move-menu"); strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("unexpected check output: %s", out)
		}
	})
	stdout := run(t, helloFile, writeGalleryGridRichTextFixtures(t, dir))
	verifyEmittedReorders(t, fixtureDir, rt, conn, reorderInstance)
	var commands []nativeui.Command
	if err := json.Unmarshal(stdout, &commands); err != nil {
		t.Fatalf("decode print result commands: %v\nstdout:\n%s", err, stdout)
	}
	wantOutcomes := []nativeui.ServiceResult{
		{Status: nativeui.EffectCancelled, Message: "Printing cancelled."},
		{Status: nativeui.EffectFailed, Message: "Could not confirm print submission."},
	}
	if len(commands) != len(wantOutcomes) {
		t.Fatalf("got %d print commands, want %d", len(commands), len(wantOutcomes))
	}
	for i, want := range wantOutcomes {
		t.Run(string(want.Status), func(t *testing.T) {
			command := commands[i]
			got := command.ServiceResult
			if command.Kind != "service-result" || got == nil {
				t.Fatalf("got command %q with result present = %t, want service-result with an outcome", command.Kind, got != nil)
			}
			if got.Status != want.Status || got.Message != want.Message {
				t.Fatalf("print result = (%q, %q), want (%q, %q)", got.Status, got.Message, want.Status, want.Message)
			}
		})
	}
	t.Run("clipboard files service-result in Go", func(t *testing.T) {
		raw, err := os.ReadFile(clipboardFilesResultFile)
		if err != nil {
			t.Fatal(err)
		}
		var command nativeui.Command
		if err := json.Unmarshal(raw, &command); err != nil {
			t.Fatalf("decode clipboard files service-result: %v\n%s", err, raw)
		}
		if command.Kind != "service-result" || command.ServiceResult == nil || command.ServiceResult.Status != nativeui.EffectCompleted || command.ServiceResult.Clipboard == nil {
			t.Fatalf("unexpected clipboard files service-result: %+v", command)
		}
		req := sharing.Clipboard{Operation: sharing.ClipboardReadFiles}
		if err := req.Accept(*command.ServiceResult.Clipboard); err != nil {
			t.Fatalf("Go sharing contract rejected Swift clipboard files result: %v", err)
		}
		docs := command.ServiceResult.Clipboard.Files
		if len(docs) != 3 ||
			docs[0].Name != "note.txt" || docs[0].MediaType != "text/plain" || string(docs[0].Data) != "alpha doc" ||
			docs[1].Name != "note.txt" || docs[1].MediaType != "text/plain" || string(docs[1].Data) != "beta doc" ||
			docs[2].Name != "\u0301leading-combining.txt" || docs[2].MediaType != "text/plain" || string(docs[2].Data) != "combining doc" {
			t.Fatalf("unexpected decoded clipboard files: %+v", docs)
		}
	})
	t.Run("legacy stream hello in Go", func(t *testing.T) {
		raw, err := os.ReadFile(helloFile)
		if err != nil {
			t.Fatal(err)
		}
		var command nativeui.Command
		if err := json.Unmarshal(raw, &command); err != nil {
			t.Fatal(err)
		}
		if command.Kind != "hello" || command.Hello == nil {
			t.Fatalf("expected a renderer hello, got %s", raw)
		}
		contract, err := nativeui.Negotiate(*command.Hello)
		if err != nil {
			t.Fatal(err)
		}
		if got := contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation); got != nativeui.SupportAvailable {
			t.Errorf("stream support = %q, want available", got)
		}
		if got := contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDropOperation); got != nativeui.SupportAvailable {
			t.Errorf("drop support = %q, want available", got)
		}
		if got := contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation); got != nativeui.SupportUnavailable {
			t.Errorf("multi-import support = %q, want unavailable for the legacy initializer", got)
		}
	})
	t.Run("secure-editor", func(t *testing.T) {
		if out := run(t, "secure-editor"); strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("unexpected check output: %s", out)
		}
	})
	t.Run("secure-navigation", func(t *testing.T) {
		var actions []nativeui.Command
		if err := json.Unmarshal(run(t, "secure-navigation"), &actions); err != nil {
			t.Fatalf("decode submitted actions: %v", err)
		}
		if len(actions) != 2 || actions[0].Instance != actions[1].Instance {
			t.Fatal("expected two explicit actions on the same form instance")
		}
		t.Run("exact-UTF8", func(t *testing.T) {
			if got := actions[0].Values["secret"]; got != "cafe\u0301" {
				t.Errorf("action submitted UTF-8 %x, want %x", got, "cafe\u0301")
			}
		})
		t.Run("back", func(t *testing.T) {
			if _, ok := actions[1].Values["secret"]; ok {
				t.Error("Back restored a blank secure control but the next action sent a secret")
			}
			if got := actions[1].Values["note"]; got != "ordinary draft" {
				t.Errorf("Back action sent note %q, want ordinary draft", got)
			}
		})
	})
}

func targetTriple() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return "arm64"
}
