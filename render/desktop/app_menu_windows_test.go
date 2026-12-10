package desktop

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"golang.org/x/sys/windows"
)

func TestGPUAppMenuNativeSelection(t *testing.T) {
	hwnd := openAppMenuTestWindow(t)
	h := menuScreens(t, func(work func() func()) { work()() })
	menu := &gpuAppMenu{}
	menu.attach(hwnd)
	client := appMenuClient(hwnd)
	getFocus := user32.NewProc("GetFocus")
	focus, _, _ := getFocus.Call()
	menu.sync(h.view.appMenu)
	bar, popup := testGPUMenuHandles(t, hwnd)
	if next := appMenuClient(hwnd); next != client {
		t.Fatalf("attaching the menu resized the client from %+v to %+v", client, next)
	}
	if next, _, _ := getFocus.Call(); next != focus {
		t.Fatalf("attaching the menu moved focus from %#x to %#x", focus, next)
	}

	// Let Windows open File and select the first item. The menu loop must
	// generate WM_MENUCOMMAND with the popup and position itself.
	selectTestGPUMenu(t, hwnd, menu)
	view := h.view.appMenu
	if id := menu.take(view); id == "new" {
		view.action(view.pane.Level, id)
	} else {
		t.Fatalf("File > New note queued %q", id)
	}
	h.refresh()
	menu.sync(h.view.appMenu)
	testDeadGPUMenus(t, bar, popup)
	bar, popup = testGPUMenuHandles(t, hwnd)
	h.node("pane1-field-title").value.(Field).Change("Packing list")
	h.node("pane1-field-body").value.(Field).Change("boots\nsocks")
	h.refresh()
	menu.sync(h.view.appMenu)
	if next, _ := testGPUMenuHandles(t, hwnd); next != bar {
		t.Fatal("editing rebuilt the menu")
	}

	selectTestGPUMenu(t, hwnd, menu, 0x28) // VK_DOWN moves from Copy to Save
	w := &gpuWindow{current: h.view}
	if w.closeRequested(true) || !w.dirty.Load() {
		t.Fatal("a close request with pending edits should refresh the prompt")
	}
	h.refresh()
	if id := menu.take(h.view.appMenu); id != "" {
		t.Fatalf("queued selection %q ran behind the leave prompt", id)
	}
	menu.sync(h.view.appMenu)
	getState := user32.NewProc("GetMenuState")
	for _, handle := range []uintptr{bar, popup} {
		state, _, _ := getState.Call(handle, 0, 0x0400) // MF_BYPOSITION
		if uint32(state) == ^uint32(0) || state&0x0001 == 0 {
			t.Fatalf("item in %#x is not grayed: %#x", handle, state)
		}
	}
	send(hwnd, winmenu.WMMenuCommand, 1, popup)
	h.node("ask-stay").value.(Button).Press()
	h.refresh()
	menu.sync(h.view.appMenu)
	if id := menu.take(h.view.appMenu); id != "" {
		t.Fatalf("selection sent to the disabled menu later ran %q", id)
	}

	selectTestGPUMenu(t, hwnd, menu, 0x28)
	view = h.view.appMenu
	if id := menu.take(view); id == "save" {
		view.action(view.pane.Level, id)
	} else {
		t.Fatalf("File > Save note queued %q", id)
	}
	if len(h.f.Saved) != 1 || h.f.Saved[0]["title"] != "Packing list" || h.f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("File > Save note submitted %v", h.f.Saved)
	}
	h.refresh()
	menu.sync(h.view.appMenu)
	testDeadGPUMenus(t, bar, popup)
	bar, popup = testGPUMenuHandles(t, hwnd)
	h.w.controller.OpenTab(1)
	h.refresh()
	menu.sync(h.view.appMenu)
	if menu.bar.Handle() != 0 || appMenuClient(hwnd) != client {
		t.Fatal("switching to Settings did not remove the bar and restore the client area")
	}
	testDeadGPUMenus(t, bar, popup)
	h.w.controller.OpenTab(0)
	h.refresh()
	menu.sync(h.view.appMenu)
	bar, popup = testGPUMenuHandles(t, hwnd)
	destroyWindow.Call(hwnd)
	testDeadGPUMenus(t, bar, popup)
	if _, found := gpuMenusByHandle.Load(hwnd); found || menu.hwnd != 0 {
		t.Fatal("destroying the window retained the menu subclass")
	}
}

func openAppMenuTestWindow(t *testing.T) uintptr {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	previous, _, err := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	if previous == 0 {
		t.Skipf("cannot get the current desktop: %v", err)
	}
	name := wide(fmt.Sprintf("GoFastrGPUAppMenuTest-%d", windows.GetCurrentProcessId()))
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x000F01FF, 0) // DESKTOP_ALL_ACCESS
	runtime.KeepAlive(name)
	if desktop == 0 {
		t.Skipf("cannot create a private desktop: %v", err)
	}
	t.Cleanup(func() { user32.NewProc("CloseDesktop").Call(desktop) })
	useDesktop := user32.NewProc("SetThreadDesktop")
	if ok, _, err := useDesktop.Call(desktop); ok == 0 {
		t.Skipf("cannot use a private desktop: %v", err)
	}
	t.Cleanup(func() { useDesktop.Call(previous) })
	instance, err := initWindowClass()
	if err != nil {
		t.Fatal(err)
	}
	class, title := wide(windowClassName), wide("GPU app menu fixture")
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0x00cf0000, 40, 40, 800, 600, 0, 0, instance, 0)
	runtime.KeepAlive(class)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if alive, _, _ := user32.NewProc("IsWindow").Call(hwnd); alive != 0 {
			destroyWindow.Call(hwnd)
		}
	})
	showWindow.Call(hwnd, 5) // SW_SHOW on the private desktop
	setFocus.Call(hwnd)
	return hwnd
}

func selectTestGPUMenu(t *testing.T, hwnd uintptr, menu *gpuAppMenu, keys ...uintptr) {
	t.Helper()
	for _, key := range append(append([]uintptr{0x28}, keys...), 0x0d) { // VK_DOWN, VK_RETURN
		postMessage.Call(hwnd, 0x0100, key, 0) // WM_KEYDOWN
	}
	// Unwind the native menu loop if Windows cannot process the input.
	done := make(chan struct{})
	timer := time.AfterFunc(time.Second, func() {
		postMessage.Call(hwnd, 0x001f, 0, 0) // WM_CANCELMODE
		close(done)
	})
	send(hwnd, menuSysCommand, menuSysKey, 0)
	if !timer.Stop() {
		<-done
	}
	// Windows can post WM_MENUCOMMAND after unwinding the menu loop.
	var msg message
	peekMessage := user32.NewProc("PeekMessageW")
	for {
		ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), hwnd, 0, 0, 1) // PM_REMOVE
		if ok == 0 {
			break
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if menu.tracking || menu.pending.popup == 0 {
		t.Fatal("Windows did not finish the menu selection")
	}
}

func testGPUMenuHandles(t *testing.T, hwnd uintptr) (bar, popup uintptr) {
	t.Helper()
	bar, _, _ = user32.NewProc("GetMenu").Call(hwnd)
	popup, _, _ = user32.NewProc("GetSubMenu").Call(bar, 0)
	if bar == 0 || popup == 0 {
		t.Fatalf("native bar %#x or popup %#x is missing", bar, popup)
	}
	return bar, popup
}

func testDeadGPUMenus(t *testing.T, handles ...uintptr) {
	t.Helper()
	isMenu := user32.NewProc("IsMenu")
	for _, h := range handles {
		if exists, _, _ := isMenu.Call(h); exists != 0 {
			t.Errorf("menu handle %#x still exists", h)
		}
	}
}
