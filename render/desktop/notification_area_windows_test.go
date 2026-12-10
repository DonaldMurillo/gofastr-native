package desktop

import (
	"image"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func newGPUNotificationTest(t *testing.T, run nativeframe.Runner) (*framefixture.Fixture, *screens, *gpuWindow) {
	t.Helper()
	f := framefixture.New(t)
	f.NotificationAreaMenu = func(s nativeui.Screen) []nativeui.MenuEntry {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}
		case "Note":
			return []nativeui.MenuEntry{{ActionID: "copy", Label: "Copy title & text"}, {ActionID: "save", Label: "Save note"}}
		case "Rows":
			return []nativeui.MenuEntry{{ActionID: "sheet", Label: "Open sheet"}}
		}
		return nil
	}
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", NotificationAreaIcon: true,
		Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	s := newScreens(app, t.TempDir(), run, func(time.Duration, func()) func() bool { return func() bool { return true } }, nil, nil)
	t.Cleanup(func() { _ = s.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), s.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 650))
	return f, s, w
}

func attachGPUNotificationTest(t *testing.T, w *gpuWindow, hwnd uintptr, notify func(uint32, *wintray.NotifyIconData) bool) {
	t.Helper()
	icon := wintray.NewIcon(hwnd, wmGPUNotificationArea, w.current.notificationArea.name)
	icon.Notify = notify
	w.tray.attach(hwnd, icon, func() {})
	if w.tray.hwnd != hwnd || !icon.Registered() {
		t.Fatal("could not attach the notification-area icon")
	}
	w.tray.sync(w.notificationAreaView())
}

func refreshGPUNotificationTest(w *gpuWindow) {
	w.refresh()
	w.tray.sync(w.notificationAreaView())
}

func TestGPUNotificationAreaContracts(t *testing.T) {
	// All scenarios use the same private desktop and its locked window thread.
	hwnd := openAppMenuTestWindow(t)
	testGPUNotificationAreaUsesActivePaneAndLiveDraft(t, hwnd)
	testGPUNotificationAreaRejectsObsoleteAndBlockedChoices(t, hwnd)
	testGPUNotificationAreaCloseGuardsDirtySheet(t, hwnd)
	testGPUNotificationAreaLifecycle(t, hwnd)
}

func testGPUNotificationAreaLifecycle(t *testing.T, hwnd uintptr) {
	t.Helper()
	_, _, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	if _, attached := gpuTrayWindows.Load(hwnd); attached {
		t.Fatal("the window attached a tray subclass before registration")
	}
	var calls []uint32
	attachGPUNotificationTest(t, w, hwnd, func(command uint32, data *wintray.NotifyIconData) bool {
		calls = append(calls, command)
		if data.Window != hwnd || data.ID != wintray.IconID {
			t.Errorf("notification icon identity is HWND %#x, ID %d", data.Window, data.ID)
		}
		if command == wintray.NIMAdd && (data.Callback != wmGPUNotificationArea || windows.UTF16ToString(data.Tip[:]) != "Fixture" || data.Icon == 0) {
			t.Errorf("notification icon registration = %+v", data)
		}
		return true
	})
	showWindow.Call(hwnd, 7) // SW_SHOWMINNOACTIVE
	send(hwnd, wmGPUNotificationArea, 0, (wintray.IconID+1)<<16|0x0400)
	if wintray.Restored(hwnd) {
		t.Fatal("a different icon restored the window")
	}
	send(hwnd, wmGPUNotificationArea, 0, wintray.IconID<<16|0x0401) // NIN_KEYSELECT
	if !wintray.Restored(hwnd) {
		t.Fatal("activation did not restore the minimized window")
	}
	showWindow.Call(hwnd, 0) // SW_HIDE
	w.tray.popup(func(_, _, _ uintptr) uintptr { return wintray.OpenItem })
	if !wintray.Restored(hwnd) {
		t.Fatal("Open did not show the hidden window")
	}
	w.tray.popup(func(_, _, _ uintptr) uintptr { return wintray.FirstActionItem })
	if w.tray.pending.Command() != wintray.ScreenAction {
		t.Fatal("the popup did not queue New note")
	}
	taskbar := wide("TaskbarCreated")
	msg, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(taskbar)))
	runtime.KeepAlive(taskbar)
	if msg == 0 {
		t.Fatal("could not register TaskbarCreated")
	}
	send(hwnd, uint32(msg), 0, 0)
	if closeWindow, id := w.tray.take(); closeWindow || id != "" {
		t.Fatalf("taskbar recreation kept an old command (%t, %q)", closeWindow, id)
	}
	destroyWindow.Call(hwnd)
	if _, attached := gpuTrayWindows.Load(hwnd); attached || w.tray.icon != nil {
		t.Fatal("destroying the window left the notification-area subclass or icon attached")
	}
	want := []uint32{wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete, wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete}
	if !slices.Equal(calls, want) {
		t.Fatalf("shell calls = %v, want %v", calls, want)
	}
}

func testGPUNotificationAreaUsesActivePaneAndLiveDraft(t *testing.T, hwnd uintptr) {
	t.Helper()
	f, s, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	s.controller.OpenRow(0, 0)
	w.refresh()
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	w.tray.popup(func(menu, owner, iconWindow uintptr) uintptr {
		if owner != hwnd || iconWindow != hwnd {
			t.Fatalf("popup owner and icon windows = %#x and %#x, want %#x", owner, iconWindow, hwnd)
		}
		count, _, _ := user32.NewProc("GetMenuItemCount").Call(menu)
		if w.tray.view.pane.Level != 1 || count != 6 {
			t.Fatalf("detail pane level = %d, popup items = %d", w.tray.view.pane.Level, count)
		}
		var label [64]uint16
		user32.NewProc("GetMenuStringW").Call(menu, wintray.FirstActionItem, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), 0)
		if got := windows.UTF16ToString(label[:]); got != "Copy title && text" {
			t.Fatalf("first authored menu label = %q", got)
		}
		return wintray.FirstActionItem + 1
	})
	editor, ok := w.scene.find("pane1-field-body")
	if !ok || !editor.editable() {
		t.Fatal("missing editable detail body")
	}
	w.replaceInput(editor, 0, len(editor.state.edit.value), "boots\nsocks")
	s.resized(720, "")
	refreshGPUNotificationTest(w)
	closing, id := w.tray.take()
	if closing || id != "save" || w.applyNotificationAreaChoice(closing, id) {
		t.Fatalf("detail selection = (%t, %q)", closing, id)
	}
	if len(f.Saved) != 1 || f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("Save note received %v", f.Saved)
	}
}

func testGPUNotificationAreaRejectsObsoleteAndBlockedChoices(t *testing.T, hwnd uintptr) {
	t.Helper()
	var held func() func()
	hold := false
	_, s, w := newGPUNotificationTest(t, func(work func() func()) {
		if hold {
			held = work
		} else {
			work()()
		}
	})
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	expectEmpty := func() {
		t.Helper()
		if closing, id := w.tray.take(); closing || id != "" {
			t.Fatalf("obsolete choice dispatched (%t, %q)", closing, id)
		}
	}
	chooseAction := func(_, _, _ uintptr) uintptr { return wintray.FirstActionItem }
	w.tray.popup(func(_, _, _ uintptr) uintptr {
		enableWindow.Call(hwnd, 0)
		enableWindow.Call(hwnd, 1)
		return wintray.FirstActionItem
	})
	expectEmpty()
	w.tray.popup(func(_, _, _ uintptr) uintptr {
		enableWindow.Call(hwnd, 0)
		enableWindow.Call(hwnd, 1)
		return wintray.CloseItem
	})
	expectEmpty()
	w.tray.popup(chooseAction)
	s.controller.OpenTab(2)
	refreshGPUNotificationTest(w)
	expectEmpty()

	w.tray.popup(chooseAction)
	hold = true
	s.controller.Action(0, "count")
	refreshGPUNotificationTest(w)
	hold = false
	held()()
	refreshGPUNotificationTest(w)
	expectEmpty()

	s.controller.Action(0, "sheet")
	refreshGPUNotificationTest(w)
	w.tray.popup(func(menu, _, _ uintptr) uintptr {
		if count, _, _ := user32.NewProc("GetMenuItemCount").Call(menu); count != 2 {
			t.Fatalf("a modal sheet left authored entries in the popup, got %d items", count)
		}
		return wintray.FirstActionItem
	})
	expectEmpty()
}

func testGPUNotificationAreaCloseGuardsDirtySheet(t *testing.T, hwnd uintptr) {
	t.Helper()
	_, s, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	s.controller.OpenTab(2)
	s.controller.Action(0, "sheet")
	s.controller.Edit(1, "name", "Errands")
	refreshGPUNotificationTest(w)
	chooseClose := func(_, _, _ uintptr) uintptr { return wintray.CloseItem }
	applyClose := func() bool {
		w.tray.popup(chooseClose)
		closing, id := w.tray.take()
		if !closing || id != "" {
			t.Fatalf("Close selection = (%t, %q)", closing, id)
		}
		closed := w.applyNotificationAreaChoice(closing, id)
		w.tray.sync(w.notificationAreaView())
		return closed
	}
	if applyClose() || s.asking == nil {
		t.Fatal("Close did not ask about the draft")
	}
	w.tray.popup(chooseClose)
	if closing, id := w.tray.take(); closing || id != "" {
		t.Fatal("Close dispatched again while the leave prompt was open")
	}
	press := func(key string) {
		t.Helper()
		item, ok := w.scene.find(key)
		if !ok {
			t.Fatalf("the leave prompt has no %q button", key)
		}
		item.node.value.(Button).Press()
	}
	press("ask-stay")
	refreshGPUNotificationTest(w)
	p := s.controller.Frame(true).Sheet
	if w.closing || p == nil || p.Pane.Form == nil || !w.tray.icon.Registered() ||
		!slices.ContainsFunc(p.Pane.Form.Fields, func(f nativeframe.FieldView) bool { return f.Key == "name" && f.Value == "Errands" }) {
		t.Fatal("Keep Editing did not preserve the sheet, draft and icon")
	}
	if applyClose() || s.asking == nil {
		t.Fatal("Close did not ask again after Keep Editing")
	}
	press("ask-discard")
	if !w.closeRequested(false) {
		t.Fatal("discarding the draft did not approve the close")
	}
}

func TestGPUNotificationAreaRequiresName(t *testing.T) {
	f := framefixture.New(t)
	for _, name := range []string{" ", "\x00Notes"} {
		app := nativeframe.App{Name: name, ID: "dev.example.fixture", NotificationAreaIcon: true,
			Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
		if err := RunScreens(t.Context(), app); err == nil || !strings.Contains(err.Error(), "App.Name") {
			t.Fatalf("RunScreens with name %q returned %v", name, err)
		}
	}
}
