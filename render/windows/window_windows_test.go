package windows

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	// Common controls 6 and per-monitor DPI awareness, as in a built app.
	_ "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"
)

var (
	getWindowLong   = user32.NewProc("GetWindowLongPtrW")
	printWindow     = user32.NewProc("PrintWindow")
	createMemoryDC  = gdi32.NewProc("CreateCompatibleDC")
	createDIB       = gdi32.NewProc("CreateDIBSection")
	deleteDC        = gdi32.NewProc("DeleteDC")
	lbGetCountProc  = uint32(0x018b) // LB_GETCOUNT
	lvmGetItemCount = uint32(lvmFirst + 4)
)

// shown reports a control's WS_VISIBLE style, which is set even while the
// top-level window itself is hidden.
func shown(hwnd uintptr) bool {
	style, _, _ := getWindowLong.Call(hwnd, ^uintptr(15)) // GWL_STYLE (-16)
	return style&wsVisible != 0
}

// pump dispatches window messages until no backend call is in flight.
func pump(t *testing.T, w *window) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
			if got == 0 {
				break
			}
			if !w.translate(&msg) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		w.work.Lock()
		queued := len(w.work.queue)
		w.work.Unlock()
		if !w.controller.Busy() && queued == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the window did not settle")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func openFixtureWindow(t *testing.T) (*fixture, *window) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	f := newFixture(t)
	w, err := newWindow(f.App())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if active == w {
			w.destroy()
		}
	})
	w.controller = NewController(f.App(), w, w.runner)
	w.update()
	w.controller.Start(t.TempDir())
	pump(t, w)
	return f, w
}

func TestWindowDrawsAndNavigates(t *testing.T) {
	f, w, list := setup(t)
	nav, p0, p1 := w.nav, w.panes[0], w.panes[1]

	if got := windowText(w.hwnd); got != "Notes - Fixture" {
		t.Errorf("caption %q", got)
	}
	if count := send(nav, lbGetCountProc, 0, 0); count != 2 || send(nav, lbGetCurSel, 0, 0) != 0 || !shown(nav) {
		t.Errorf("navigation pane: %d tabs, selection %d", count, send(nav, lbGetCurSel, 0, 0))
	}
	if count := send(list, lvmGetItemCount, 0, 0); count != 3 {
		t.Errorf("list rows %d", count)
	}
	if windowText(p0.heading) != "Notes" || windowText(p0.header) != "All notes" || windowText(p0.footer) != "2 notes" || !shown(w.placeholder) || shown(p1.heading) {
		t.Errorf("wide root: heading %q, placeholder shown %v", windowText(p0.heading), shown(w.placeholder))
	}
	if len(p0.commands) != 2 || windowText(p0.commands[0].hwnd) != "New note" || windowText(p0.commands[1].hwnd) != "About" {
		t.Errorf("icon commands: %d", len(p0.commands))
	}
	if !shown(p0.more.hwnd) || shown(p0.primary.hwnd) || shown(p0.back) {
		t.Errorf("more %v, primary %v, back %v", shown(p0.more.hwnd), shown(p0.primary.hwnd), shown(p0.back))
	}

	// Selecting a row, as a click or arrow key does, opens it beside the list.
	selectListRow(list, 1)
	pump(t, w)
	if w.controller.Depth() != 2 || windowText(p1.heading) != "Note" || !shown(p1.text) || !strings.Contains(windowText(p1.text), "Title: Trip") {
		t.Fatalf("detail pane: depth %d, heading %q, text %q", w.controller.Depth(), windowText(p1.heading), windowText(p1.text))
	}
	if !shown(p1.primary.hwnd) || windowText(p1.primary.hwnd) != "Done" || w.defaultButton() != p1.primary {
		t.Fatalf("primary button: shown %v, label %q", shown(p1.primary.hwnd), windowText(p1.primary.hwnd))
	}
	if id := send(w.hwnd, dmGetDefID, 0, 0); id&0xffff != uintptr(p1.primary.id) || id>>16 != 0x534b {
		t.Errorf("DM_GETDEFID = %#x, want the Done button", id)
	}
	if !strings.Contains(windowText(w.status), "Editing is not available") {
		t.Errorf("status %q", windowText(w.status))
	}

	// Done runs the action; its pop and announcement come back.
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	if len(f.saved) != 1 || w.controller.Depth() != 1 || windowText(w.status) != "Note saved" || shown(p1.heading) {
		t.Fatalf("after Done: saved %d, depth %d, status %q", len(f.saved), w.controller.Depth(), windowText(w.status))
	}

	// A narrow window falls back to push navigation with Back.
	resizeEP(w, 560, 600)
	pump(t, w)
	if w.wideNow || shown(w.placeholder) {
		t.Fatal("still master-detail in a narrow window")
	}
	focusRow(list, 0)
	if !w.translate(&message{Window: list, Message: wmKeyDown, WParam: 0x0d}) {
		t.Fatal("Enter on the list was not handled")
	}
	pump(t, w)
	if w.controller.Depth() != 2 || windowText(p0.heading) != "Note" || !shown(p0.back) || shown(p0.list) {
		t.Fatalf("narrow push: depth %d, heading %q, back %v", w.controller.Depth(), windowText(p0.heading), shown(p0.back))
	}
	w.translate(&message{Window: w.hwnd, Message: wmSysKeyDown, WParam: 0x25}) // Alt+Left
	pump(t, w)
	if w.controller.Depth() != 1 || windowText(p0.heading) != "Notes" || shown(p0.back) {
		t.Fatalf("Alt+Left: depth %d, heading %q", w.controller.Depth(), windowText(p0.heading))
	}
	focusRow(list, 0)
	w.translate(&message{Window: list, Message: wmKeyDown, WParam: 0x0d})
	pump(t, w)
	send(w.hwnd, wmCommand, uintptr(w.byHandle[p0.back].id), p0.back) // the Back button
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatalf("Back button: depth %d", w.controller.Depth())
	}

	// A double-click is a click, which opens the row, then an activate,
	// which must not open a row of whatever list the click left showing.
	// Going back in between stands in for a pushed screen with a list.
	listNotify(w, list, nmClick, 0)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("click: depth %d, want 2", w.controller.Depth())
	}
	w.controller.Back()
	pump(t, w)
	listNotify(w, list, lvnItemActivate, 1)
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatalf("the activate after a click opened a row: depth %d", w.controller.Depth())
	}
	// An activate on its own, from the keyboard or accessibility, opens.
	w.panes[0].clicked = time.Time{}
	listNotify(w, list, lvnItemActivate, 1)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("activate: depth %d, want 2", w.controller.Depth())
	}
	w.controller.Back()
	pump(t, w)

	// Choosing a tab replaces the stack.
	send(nav, lbSetCurSel, 1, 0)
	send(w.hwnd, wmCommand, uintptr(lbnSelChange)<<16, nav)
	pump(t, w)
	if windowText(p0.heading) != "Settings" || windowText(p0.text) != "Stored on this device." || shown(p0.list) || send(nav, lbGetCurSel, 0, 0) != 1 {
		t.Fatalf("settings tab: heading %q, text %q", windowText(p0.heading), windowText(p0.text))
	}

	// Long text is read back whole, so layout measures all of it.
	long := strings.Repeat("A line of text that wraps. ", 200)
	setText(p0.text, long)
	if got := windowText(p0.text); got != long {
		t.Errorf("windowText returned %d of %d characters", len(got), len(long))
	}

	// A DPI change rebuilds fonts and keeps drawing.
	before := w.rowHeight()
	send(w.hwnd, wmDPIChanged, uintptr(w.dpi*2)<<16|uintptr(w.dpi*2), 0)
	if w.rowHeight() < before*19/10 || windowText(p0.heading) != "Settings" {
		t.Errorf("DPI change: row height %d, was %d", w.rowHeight(), before)
	}

	w.close()
	if !f.stopped || active != nil {
		t.Fatalf("close: stopped %v", f.stopped)
	}
}

func setup(t *testing.T) (*fixture, *window, uintptr) {
	f, w := openFixtureWindow(t)
	if !w.wideNow {
		t.Skip("this display is too small for the default window size")
	}
	return f, w, w.panes[0].list
}

func selectListRow(list uintptr, row int) {
	set := listItem{State: lvisSelected | lvisFocused, StateMask: lvisSelected | lvisFocused}
	sendPtr(list, lvmSetItemState, uintptr(row), unsafe.Pointer(&set))
}

func focusRow(list uintptr, row int) {
	set := listItem{State: lvisFocused, StateMask: lvisFocused}
	sendPtr(list, lvmSetItemState, uintptr(row), unsafe.Pointer(&set))
}

// listNotify sends the list view's WM_NOTIFY for code on row.
func listNotify(w *window, list uintptr, code int32, row int32) {
	n := itemActivate{Header: notification{From: list, Code: code}, Item: row}
	sendPtr(w.hwnd, wmNotify, 0, unsafe.Pointer(&n))
}

func resizeEP(w *window, width, height int) {
	setWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(w.px(width)), uintptr(w.px(height)), 0x0002|0x0004|0x0010)
}

// TestWindowSnapshots writes light and dark captures of the window when
// GOFASTR_WINDOWS_SNAPSHOTS names a directory. It shows the window
// briefly, so it is opt-in.
func TestWindowSnapshots(t *testing.T) {
	dir := os.Getenv("GOFASTR_WINDOWS_SNAPSHOTS")
	if dir == "" {
		t.Skip("set GOFASTR_WINDOWS_SNAPSHOTS to a directory to write window captures")
	}
	_, w, list := setup(t)
	showWindow.Call(w.hwnd, 4) // SW_SHOWNOACTIVATE
	selectListRow(list, 0)
	pump(t, w)
	for _, dark := range []bool{false, true} {
		w.forceDark = &dark
		w.applyTheme()
		pump(t, w)
		name := "light.png"
		if dark {
			name = "dark.png"
		}
		if err := capture(w.hwnd, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func capture(hwnd uintptr, path string) error {
	area := screenRect(hwnd)
	width, height := area.width(), area.height()
	dc, _, _ := createMemoryDC.Call(0)
	defer deleteDC.Call(dc)
	header := struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}{Width: int32(width), Height: -int32(height), Planes: 1, BitCount: 32}
	header.Size = uint32(unsafe.Sizeof(header))
	var bits unsafe.Pointer
	bitmap, _, _ := createDIB.Call(dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer deleteObject.Call(bitmap)
	old, _, _ := selectObject.Call(dc, bitmap)
	defer selectObject.Call(dc, old)
	printWindow.Call(hwnd, dc, 2) // PW_RENDERFULLCONTENT
	pixels := unsafe.Slice((*byte)(bits), width*height*4)
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < width*height; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = pixels[i*4+2], pixels[i*4+1], pixels[i*4], 0xff
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, img); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
