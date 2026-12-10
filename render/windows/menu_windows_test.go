package windows

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	mfGrayed     = 0x0001
	mfByPosition = 0x0400
)

var (
	getMenu          = user32.NewProc("GetMenu")
	getSubMenu       = user32.NewProc("GetSubMenu")
	getMenuItemCount = user32.NewProc("GetMenuItemCount")
	getMenuString    = user32.NewProc("GetMenuStringW")
	getMenuState     = user32.NewProc("GetMenuState")
	isMenu           = user32.NewProc("IsMenu")
)

func openMenuWindow(t *testing.T) (*framefixture.Fixture, *window) {
	t.Helper()
	f := framefixture.New(t)
	f.AppMenu = func(s nativeui.Screen) []nativeui.MenuGroup {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuGroup{
				{Label: "File & notes", Entries: []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}},
				{Label: "Help", Entries: []nativeui.MenuEntry{{ActionID: "about", Label: "About"}}},
			}
		case "Note":
			return []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{
				{ActionID: "copy", Label: "Copy"},
				{ActionID: "save", Label: "Save note"},
			}}}
		case "Rows":
			return []nativeui.MenuGroup{{Label: "Rows", Entries: []nativeui.MenuEntry{
				{ActionID: "count", Label: "Count"},
				{ActionID: "sheet", Label: "Open sheet"},
			}}}
		}
		return nil
	}
	return f, openTestWindow(t, appOf(f))
}

func TestWindowAppMenuTracksActiveScreen(t *testing.T) {
	f, w := openMenuWindow(t)
	resizeEP(w, 600, 600) // Keep this test independent of the available screen width.
	pump(t, w)
	root, file := testMenuGroup(t, w, 0, "File && notes", 1)
	_, help := testMenuGroup(t, w, 1, "Help", 1)
	send(w.hwnd, wmCommand, 1<<16|1, 0)          // an accelerator notification
	send(w.hwnd, winmenu.WMMenuCommand, 1, file) // beyond the end of File
	send(w.hwnd, winmenu.WMMenuCommand, 0, root) // the bar is not a popup
	if w.controller.Busy() {
		t.Fatal("invalid notification dispatched an action")
	}

	send(w.hwnd, winmenu.WMMenuCommand, 0, file)
	pump(t, w)
	if route := routeAt(w, 1); route != "/notes/new" {
		t.Fatalf("File > New note opened %q", route)
	}
	editor, editFile := testMenuGroup(t, w, 0, "File", 2)
	assertMenusDestroyed(t, root, file, help)
	send(w.hwnd, winmenu.WMMenuCommand, 0, file)
	if w.controller.Busy() {
		t.Fatal("a command from the retired File menu ran on the editor")
	}

	p := w.panes[0]
	setText(control(t, p, "title"), "Packing list")
	setText(control(t, p, "body"), "boots\r\nsocks") // multiline WM_SETTEXT sends no EN_CHANGE
	if bar, _, _ := getMenu.Call(w.hwnd); bar != editor {
		t.Fatal("editing rebuilt the menu")
	}
	send(w.hwnd, winmenu.WMMenuCommand, 1, editFile)
	pump(t, w)
	if len(f.Saved) != 1 || f.Saved[0]["body"] != "boots\nsocks" || f.Saved[0]["title"] != "Packing list" {
		t.Fatalf("File > Save note submitted %v", f.Saved)
	}
	assertMenusDestroyed(t, editor, editFile)
	root, file = testMenuGroup(t, w, 0, "File && notes", 1)
	w.controller.OpenTab(1)
	pump(t, w)
	if bar, _, _ := getMenu.Call(w.hwnd); bar != 0 {
		t.Fatalf("screen without a menu still has bar %#x", bar)
	}
	assertMenusDestroyed(t, root, file)
	w.controller.OpenTab(0)
	pump(t, w)
	root, file = testMenuGroup(t, w, 0, "File && notes", 1)
	_, help = testMenuGroup(t, w, 1, "Help", 1)
	w.close()
	assertMenusDestroyed(t, root, file, help)
}

func TestWindowAppMenuRespectsWindowOwnership(t *testing.T) {
	f, w := openMenuWindow(t)
	w.controller.OpenTab(2)
	pump(t, w)
	bar, rows := testMenuGroup(t, w, 0, "Rows", 2)
	blocked := func() {
		t.Helper()
		for _, h := range []uintptr{bar, rows} {
			state, _, _ := getMenuState.Call(h, 0, mfByPosition)
			if uint32(state) == ^uint32(0) || state&mfGrayed == 0 {
				t.Fatalf("item in %#x is not grayed: %#x", h, state)
			}
		}
		send(w.hwnd, winmenu.WMMenuCommand, 0, rows)
	}
	send(w.hwnd, winmenu.WMMenuCommand, 1, rows)
	if !w.controller.Busy() {
		t.Fatal("Rows > Open sheet did not dispatch")
	}
	blocked()
	pump(t, w)
	if w.sheet == nil || w.controller.Depth() != 2 || routeAt(w, 1) != "/sheet" || isWindowEnabled(w.hwnd) {
		t.Fatal("Rows > Open sheet did not open its modal sheet")
	}
	blocked()
	send(w.sheet.hwnd, winmenu.WMMenuCommand, 0, rows)
	if w.controller.Busy() {
		t.Fatal("a command ran while the sheet owned the window")
	}
	w.controller.CloseSheet()
	pump(t, w)
	if w.sheet != nil || w.controller.Depth() != 1 {
		t.Fatal("the sheet did not close")
	}
	bar, rows = testMenuGroup(t, w, 0, "Rows", 2)
	w.ask = func(nativeframe.LeavePrompt) string {
		blocked()
		if w.controller.Busy() {
			t.Fatal("a command ran while the leave prompt owned the window")
		}
		return ""
	}
	w.Ask(nativeframe.LeavePrompt{}, func(string) {})
	send(w.hwnd, winmenu.WMMenuCommand, 0, rows)
	pump(t, w)
	if f.Counted != "[]" {
		t.Fatal("the menu did not recover after modal ownership ended")
	}
}

func testMenuGroup(t *testing.T, w *window, position uintptr, label string, count int) (bar, popup uintptr) {
	t.Helper()
	bar, _, _ = getMenu.Call(w.hwnd)
	popup, _, _ = getSubMenu.Call(bar, position)
	n, _, _ := getMenuItemCount.Call(popup)
	var text [64]uint16
	getMenuString.Call(bar, position, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), mfByPosition)
	if bar == 0 || popup == 0 || int(n) != count || windows.UTF16ToString(text[:]) != label {
		t.Fatalf("menu %#x popup %d (handle %#x) has %d entries and label %q", bar, position, popup, n, windows.UTF16ToString(text[:]))
	}
	return bar, popup
}

func assertMenusDestroyed(t *testing.T, handles ...uintptr) {
	t.Helper()
	for _, h := range handles {
		if exists, _, _ := isMenu.Call(h); exists != 0 {
			t.Errorf("menu handle %#x still exists", h)
		}
	}
}
