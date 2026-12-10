package windows

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestNotificationIconInterop(t *testing.T) {
	var data notifyIconData
	wantSize, wantTip, wantVersion, wantIdentifier := uintptr(976), uintptr(40), uintptr(816), uintptr(40)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		wantSize, wantTip, wantVersion, wantIdentifier = 956, 24, 800, 28
	}
	if unsafe.Sizeof(data) != wantSize || unsafe.Offsetof(data.Tip) != wantTip || unsafe.Offsetof(data.Version) != wantVersion ||
		unsafe.Sizeof(notifyIconIdentifier{}) != wantIdentifier {
		t.Fatalf("Win32 notification icon ABI mismatch: size %d, tip %d, version %d, identifier %d",
			unsafe.Sizeof(data), unsafe.Offsetof(data.Tip), unsafe.Offsetof(data.Version), unsafe.Sizeof(notifyIconIdentifier{}))
	}
}

func TestNotificationIconRequiresName(t *testing.T) {
	a := appOf(framefixture.New(t))
	a.NotificationAreaIcon = true
	for _, name := range []string{" ", "\x00Notes"} {
		a.Name = name
		if err := Run(a); err == nil || !strings.Contains(err.Error(), "App.Name") {
			t.Fatalf("Run with name %q returned %v", name, err)
		}
	}
}

func TestNotificationIconLifecycle(t *testing.T) {
	_, w := openFixtureWindow(t)
	if w.notificationIcon != nil {
		t.Fatal("the default window registered an icon")
	}
	const taskbarCreated = 0xc001
	customIcon, _, _ := loadIcon.Call(0, 32516) // IDI_INFORMATION
	send(w.hwnd, 0x0080, 0, customIcon)         // WM_SETICON, ICON_SMALL
	if customIcon == 0 {
		t.Fatal("could not load the test window icon")
	}
	name := strings.Repeat("n", 126)
	w.app.Name = name + "\U0001f4d3"
	var calls []uint32
	allowAdd, allowVersion := false, false
	icon := &notificationIcon{taskbarCreated: taskbarCreated, notify: func(command uint32, data *notifyIconData) bool {
		calls = append(calls, command)
		if data.ID != notificationIconID || data.Window != w.hwnd || data.Size != uint32(unsafe.Sizeof(*data)) {
			t.Errorf("invalid icon identity: ID %d, HWND %#x, size %d", data.ID, data.Window, data.Size)
		}
		switch command {
		case nimAdd:
			if data.Flags != 0x87 || data.Callback != wmNotificationIcon || data.Icon != customIcon ||
				windows.UTF16ToString(data.Tip[:]) != name || data.Tip[127] != 0 {
				t.Errorf("invalid icon registration: flags %#x, callback %#x, icon %#x, tip %q",
					data.Flags, data.Callback, data.Icon, windows.UTF16ToString(data.Tip[:]))
			}
			return allowAdd
		case nimSetVersion:
			if data.Version != notifyIconVersion4 {
				t.Errorf("version %d", data.Version)
			}
			return allowVersion
		}
		return true
	}}
	w.notificationIcon = icon
	icon.add(w.hwnd, w.app.Name)
	if icon.added || !slices.Equal(calls, []uint32{nimAdd}) {
		t.Fatalf("failed add: added %v, calls %v", icon.added, calls)
	}
	allowAdd = true
	send(w.hwnd, taskbarCreated, 0, 0)
	if icon.added || !slices.Equal(calls[1:], []uint32{nimAdd, nimSetVersion, nimDelete}) {
		t.Fatalf("failed version setup: added %v, calls %v", icon.added, calls)
	}
	allowVersion = true
	send(w.hwnd, taskbarCreated, 0, 0)
	icon.add(w.hwnd, w.app.Name)
	send(w.hwnd, taskbarCreated, 0, 0)
	if !icon.added || !slices.Equal(calls[4:], []uint32{nimAdd, nimSetVersion, nimDelete, nimAdd, nimSetVersion}) {
		t.Fatalf("taskbar recreation: added %v, calls %v", icon.added, calls)
	}
	w.destroy()
	w.removeNotificationIcon()
	if icon.added || !slices.Equal(calls[9:], []uint32{nimDelete}) {
		t.Fatalf("shutdown: added %v, calls %v", icon.added, calls)
	}
}

func TestNotificationIconRestoresAndGuardsClose(t *testing.T) {
	useNotificationTestDesktop(t)
	f, w := openFixtureWindow(t)
	var deletes int
	w.notificationIcon = &notificationIcon{added: true, notify: func(command uint32, _ *notifyIconData) bool {
		if command == nimDelete {
			deletes++
		}
		return true
	}}
	showWindow.Call(w.hwnd, 7) // SW_SHOWMINNOACTIVE
	send(w.hwnd, wmNotificationIcon, 0, (notificationIconID+1)<<16|ninSelect)
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized == 0 {
		t.Fatal("callback for a different icon changed the window state")
	}
	for _, event := range []uintptr{wmLeftButtonUp, ninSelect, ninKeySelect} {
		showWindow.Call(w.hwnd, 7) // SW_SHOWMINNOACTIVE
		send(w.hwnd, wmNotificationIcon, 0, notificationIconID<<16|event)
		if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
			t.Fatalf("icon callback %#x did not restore the window", event)
		}
	}

	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "sheet")
	pump(t, w)
	s := w.sheet
	if s == nil || isWindowEnabled(w.hwnd) {
		t.Fatal("expected an owned modal sheet")
	}
	typeText(control(t, s.panes[0], "name"), "Errands")
	var asked int
	answer := ""
	w.ask = func(prompt nativeframe.LeavePrompt) string {
		asked++
		if w.dialogOwner() != s.hwnd || prompt.KeepEditing == "" {
			t.Error("expected the sheet's guarded leave prompt")
		}
		return answer
	}
	enableWindow.Call(s.hwnd, 0) // a native modal dialog disables its owner
	w.notificationIconCommand(notificationClose)
	pump(t, w)
	enableWindow.Call(s.hwnd, 1)
	if asked != 0 || active != w {
		t.Fatal("Close acted while the modal owner was disabled")
	}
	chooseClose := func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu)
		return notificationClose
	}
	w.notificationIconMenu(chooseClose)
	pump(t, w)
	if asked != 1 || active != w || w.sheet != s || w.notificationIcon == nil || deletes != 0 ||
		windowText(control(t, s.panes[0], "name")) != "Errands" {
		t.Fatalf("Keep Editing lost the draft, window or icon: prompts %d, deletes %d", asked, deletes)
	}
	answer = "discard"
	w.notificationIconMenu(chooseClose)
	pump(t, w)
	if asked != 2 || !f.Stopped || active != nil || deletes != 1 {
		t.Fatalf("confirmed close: prompts %d, stopped %v, deletes %d", asked, f.Stopped, deletes)
	}
}

func openNotificationMenuWindow(t *testing.T) (*framefixture.Fixture, *window) {
	t.Helper()
	useNotificationTestDesktop(t)
	f := framefixture.New(t)
	f.NotificationAreaMenu = func(s nativeui.Screen) []nativeui.MenuEntry {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}
		case "Note":
			return []nativeui.MenuEntry{{ActionID: "copy", Label: "Copy title & text"}, {ActionID: "save", Label: "Save note"}}
		case "Rows":
			return []nativeui.MenuEntry{{ActionID: "count", Label: "Count rows"}, {ActionID: "sheet", Label: "Open sheet"}}
		}
		return nil
	}
	w := openTestWindow(t, appOf(f))
	w.notificationIcon = &notificationIcon{added: true, generation: 1, notify: func(uint32, *notifyIconData) bool { return true }}
	t.Cleanup(w.close)
	return f, w
}

func TestNotificationAreaMenuUsesDetailAndSubmitsLiveFields(t *testing.T) {
	f, w := openNotificationMenuWindow(t)
	showWindow.Call(w.hwnd, 1) // SW_SHOWNORMAL
	resizeEP(w, 1100, 650)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	if len(w.frame.Panes) != 2 {
		t.Fatal("expected a list and its detail pane")
	}
	p := w.panes[1]
	setText(control(t, p, "title"), "Packing list")
	setText(control(t, p, "body"), "boots\r\nsocks") // WM_SETTEXT sends no multiline EN_CHANGE
	showWindow.Call(w.hwnd, 7)                       // SW_SHOWMINNOACTIVE
	if live := windowText(control(t, w.panes[len(w.frame.Panes)-1], "body")); live != "boots\r\nsocks" {
		t.Fatalf("minimizing replaced the editor text with %q", live)
	}
	var handle uintptr
	w.notificationIconMenu(func(menu, owner, iconWindow uintptr) uintptr {
		handle = menu
		if owner != w.hwnd || iconWindow != w.hwnd {
			t.Fatalf("menu owner %#x, icon window %#x, main window %#x", owner, iconWindow, w.hwnd)
		}
		assertNotificationPopup(t, menu, "Copy title && text", "Save note")
		return notificationFirstAction + 1
	})
	assertMenusDestroyed(t, handle)
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 || !isVisible(w.hwnd) {
		t.Fatal("selecting Save note did not restore the window")
	}
	pump(t, w)
	if len(f.Saved) != 1 || f.Saved[0]["title"] != "Packing list" || f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("notification-area Save note submitted %v", f.Saved)
	}
}

func TestNotificationAreaMenuDropsObsoleteSelections(t *testing.T) {
	_, w := openNotificationMenuWindow(t)
	w.notificationIconMenu(func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu, "New note")
		w.controller.OpenTab(2)
		pump(t, w)
		return notificationFirstAction
	})
	if w.controller.Busy() || routeAt(w, 0) != "/rows" {
		t.Fatal("a menu choice ran after switching screens")
	}
	for _, test := range []struct {
		name string
		run  func()
	}{
		{"temporarily disabled owner", func() {
			enableWindow.Call(w.hwnd, 0)
			enableWindow.Call(w.hwnd, 1)
		}},
		{"settled command", func() {
			w.controller.Action(0, "count")
			pump(t, w)
		}},
		{"dismissed leave prompt", func() {
			w.ask = func(nativeframe.LeavePrompt) string { return "" }
			w.Ask(nativeframe.LeavePrompt{}, func(string) {})
		}},
		{"icon re-registered", func() {
			icon := w.notificationIcon
			icon.remove(w.hwnd)
			icon.add(w.hwnd, w.app.Name)
		}},
	} {
		w.notificationIconMenu(func(menu, _, _ uintptr) uintptr {
			assertNotificationPopup(t, menu, "Count rows", "Open sheet")
			test.run()
			return notificationFirstAction + 1
		})
		if w.controller.Busy() || w.sheet != nil {
			t.Fatalf("the obsolete choice opened a sheet after %s", test.name)
		}
	}

	w.controller.Action(0, "sheet")
	checkBuiltins := func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu)
		return notificationFirstAction // no corresponding item
	}
	w.notificationIconMenu(checkBuiltins) // pending sheet command
	pump(t, w)
	if w.sheet == nil {
		t.Fatal("expected a modal sheet")
	}
	w.notificationIconMenu(func(menu, owner, iconWindow uintptr) uintptr {
		if owner != w.sheet.hwnd || iconWindow != w.hwnd {
			t.Fatal("the popup did not use the active sheet as owner")
		}
		return checkBuiltins(menu, owner, iconWindow)
	})
	if w.controller.Busy() {
		t.Fatal("a screen action ran while the sheet owned the window")
	}
}

func assertNotificationPopup(t *testing.T, menu uintptr, labels ...string) {
	t.Helper()
	var want []string
	if len(labels) != 0 {
		want = append([]string{""}, labels...)
		want = append(want, "")
	}
	want = append(append([]string{"&Open"}, want...), "&Close")
	count, _, _ := getMenuItemCount.Call(menu)
	if int(count) != len(want) {
		t.Fatalf("menu has %d items, want %d", count, len(want))
	}
	for i, label := range want {
		var text [64]uint16
		getMenuString.Call(menu, uintptr(i), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), mfByPosition)
		if got := windows.UTF16ToString(text[:]); got != label {
			t.Errorf("item %d label = %q, want %q", i, got, label)
		}
		if label == "" {
			continue
		}
		wantID := uintptr(notificationFirstAction + i - 2)
		if i == 0 {
			wantID = notificationOpen
		} else if i == len(want)-1 {
			wantID = notificationClose
		}
		if id, _, _ := user32.NewProc("GetMenuItemID").Call(menu, uintptr(i)); id != wantID {
			t.Errorf("item %d command = %d, want %d", i, id, wantID)
		}
	}
}

// Keep programmatic activation off the user's input desktop.
func useNotificationTestDesktop(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	previous, _, err := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	if previous == 0 {
		t.Skipf("cannot get the current desktop: %v", err)
	}
	name := wide("GoFastrNativeNotificationIconTest-" + strconv.Itoa(int(windows.GetCurrentProcessId())))
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x000F01FF, 0) // DESKTOP_ALL_ACCESS
	if desktop == 0 {
		t.Skipf("cannot create a private desktop: %v", err)
	}
	t.Cleanup(func() { user32.NewProc("CloseDesktop").Call(desktop) })
	setThreadDesktop := user32.NewProc("SetThreadDesktop")
	if ok, _, err := setThreadDesktop.Call(desktop); ok == 0 {
		t.Skipf("cannot use a private desktop: %v", err)
	}
	t.Cleanup(func() { setThreadDesktop.Call(previous) })
}
