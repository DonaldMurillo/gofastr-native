package windows

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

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
	w.notificationIconCommand(notificationClose)
	pump(t, w)
	if asked != 1 || active != w || w.sheet != s || w.notificationIcon == nil || deletes != 0 ||
		windowText(control(t, s.panes[0], "name")) != "Errands" {
		t.Fatalf("Keep Editing lost the draft, window or icon: prompts %d, deletes %d", asked, deletes)
	}
	answer = "discard"
	w.notificationIconCommand(notificationClose)
	pump(t, w)
	if asked != 2 || !f.Stopped || active != nil || deletes != 1 {
		t.Fatalf("confirmed close: prompts %d, stopped %v, deletes %d", asked, f.Stopped, deletes)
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
