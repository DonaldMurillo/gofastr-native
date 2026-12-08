package macos

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// checkProgram drives the renderer's decoding and navigation decisions
// without opening a window. It prints "ok" when every check passes.
const checkProgram = `
import AppKit

func expect(_ condition: Bool, _ message: String) {
    if !condition { print("FAIL: " + message); exit(1) }
}

let list = try decodeResponse(#"{"version":1,"screen":{"route":"/notes","title":"Notes","tabs":[{"id":"notes","label":"Notes","route":"/","icon":"notes"},{"id":"settings","label":"Settings","route":"/settings","icon":"settings"}],"activeTab":"notes","actions":[{"id":"new","label":"New","icon":"compose"},{"id":"about","label":"About","icon":"info","leading":true},{"id":"archive","label":"Archive","commit":true},{"id":"save","label":"Save","primary":true}],"list":{"rows":[{"id":"1","title":"First","subtitle":"Body","destination":"/notes/1","trailingActions":[{"id":"trash","label":"Trash","role":"destructive"}]},{"id":"2","title":"Off","destination":"","disabled":true}],"empty":"No notes"},"unknownField":true}}"#)
expect(list.screen?.title == "Notes", "title")
expect(list.screen?.list?.rows.count == 2, "rows")
expect(list.screen?.list?.rows[0].rowActions.map { $0.id } == ["trash"], "row actions")
expect(list.screen?.list?.rows[0].opens == true, "a row with a destination opens")
expect(list.screen?.list?.rows[1].opens == false, "a disabled row does not open")
expect(list.screen?.tabs?.map { $0.id } == ["notes", "settings"], "tabs")
expect(list.screen?.activeTab == "notes", "active tab")
expect(macStep(for: list, from: .content) == .replace(.content), "a screen without navigation replaces its column")
expect(macStep(for: list, from: .detail) == .replace(.detail), "a detail screen replaces the detail")

let layout = macToolbarLayout(list.screen!.actions!)
expect(layout.buttons.map { $0.id } == ["new", "about", "save"], "actions with icons and the primary action get buttons")
expect(layout.more.map { $0.id } == ["archive"], "the rest go in More")
expect(macSymbol("compose") == "square.and.pencil", "compose symbol")
expect(macSymbol("unknown") == nil, "unknown icons have no symbol")
for icon in ["compose", "info", "share", "file", "photo", "audio", "notes", "settings"] {
    expect(NSImage(systemSymbolName: macSymbol(icon)!, accessibilityDescription: nil) != nil, "symbol for " + icon)
}

let pushed = try decodeResponse(#"{"version":1,"navigation":{"kind":"push","route":"/notes/9"},"screen":{"route":"/notes/9","title":"Nine","text":"Body"}}"#)
expect(macStep(for: pushed, from: .content) == .show(.detail), "a push from the list shows beside it")
expect(macStep(for: pushed, from: .detail) == .push(.detail), "a push from the detail goes deeper")
expect(pushed.screen?.text == "Body", "text")
expect(pushed.screen?.hasUndrawnContent == false, "a text screen is drawn")
let form = try decodeResponse(#"{"version":1,"screen":{"route":"/new","title":"New note","form":{"fields":[{"id":"title","kind":"text"}]}}}"#)
expect(form.screen?.hasUndrawnContent == true, "a form is not drawn yet")

let popped = try decodeResponse(#"{"version":1,"navigation":{"kind":"pop"}}"#)
expect(macStep(for: popped, from: .detail) == .pop(.detail), "pop")

let saved = try decodeResponse(#"{"version":1,"announcement":"Saved"}"#)
expect(macStep(for: saved, from: .content) == .reload, "a result without a screen reloads")

let sheetWithoutScreen = try decodeResponse(#"{"version":1,"navigation":{"kind":"sheet","route":"/x"}}"#)
expect(macStep(for: sheetWithoutScreen, from: .content) == .none, "a push without its screen does nothing")

do {
    _ = try decodeResponse("not json")
    expect(false, "bad JSON decoded")
} catch {}

// The panes build without a window.
let pane = MacPaneController(column: .detail)
pane.view.frame = NSRect(x: 0, y: 0, width: 400, height: 300)
pane.show(list.screen!)
pane.show(pushed.screen!, canGoBack: true)
pane.placeholder("No Selection")
let sidebar = MacSidebarController()
sidebar.view.frame = NSRect(x: 0, y: 0, width: 200, height: 300)
sidebar.show(list.screen!.tabs!)
sidebar.select("settings")
print("ok")
`

func TestRendererCompilesAndDecides(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the AppKit renderer builds only on macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
	dir := t.TempDir()
	entries, err := fs.ReadDir(Sources, ".")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, entry := range entries {
		content, err := Sources.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	main := filepath.Join(dir, "main.swift")
	if err := os.WriteFile(main, []byte(checkProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "check")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	args := append([]string{"--sdk", "macosx", "swiftc", "-target", targetTriple() + "-apple-macos14", "-o", exe}, append(files, main)...)
	if out, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v\n%s", err, out)
	}
	out, err := exec.CommandContext(ctx, exe).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("check: %v\n%s", err, out)
	}
}

func targetTriple() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return "arm64"
}
