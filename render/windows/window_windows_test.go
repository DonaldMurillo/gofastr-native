package windows

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	// Common controls 6 and per-monitor DPI awareness, as in a built app.
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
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

func openFixtureWindow(t *testing.T) (*framefixture.Fixture, *window) {
	t.Helper()
	f := framefixture.New(t)
	return f, openTestWindow(t, appOf(f))
}

func openTestWindow(t *testing.T, app App) *window {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if active == w {
			w.destroy()
		}
	})
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.update()
	w.controller.Start(t.TempDir())
	pump(t, w)
	return w
}

func TestWindowDrawsAndNavigates(t *testing.T) {
	f, w, list := setup(t)
	nav, p0, p1 := w.nav, w.panes[0], w.panes[1]

	if got := windowText(w.hwnd); got != "Notes - Fixture" {
		t.Errorf("caption %q", got)
	}
	if count := send(nav, lbGetCountProc, 0, 0); count != 3 || send(nav, lbGetCurSel, 0, 0) != 0 || !shown(nav) {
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
	if w.controller.Depth() != 2 || windowText(p1.heading) != "Note" || p1.form == nil {
		t.Fatalf("detail pane: depth %d, heading %q", w.controller.Depth(), windowText(p1.heading))
	}
	if title := control(t, p1, "title"); windowText(title) != "Trip" || !shown(title) {
		t.Fatalf("title field %q", windowText(title))
	}
	if !shown(p1.primary.hwnd) || windowText(p1.primary.hwnd) != "Done" || w.defaultButton() != p1.primary {
		t.Fatalf("primary button: shown %v, label %q", shown(p1.primary.hwnd), windowText(p1.primary.hwnd))
	}
	if id := send(w.hwnd, dmGetDefID, 0, 0); id&0xffff != uintptr(p1.primary.id) || id>>16 != 0x534b {
		t.Errorf("DM_GETDEFID = %#x, want the Done button", id)
	}

	// Done runs the action. Beside the list the saved note stays open,
	// its row selected, and the announcement shows.
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	if len(f.Saved) != 1 || w.controller.Depth() != 2 || windowText(w.status) != "Note saved" || !shown(p1.heading) {
		t.Fatalf("after Done: saved %d, depth %d, status %q", len(f.Saved), w.controller.Depth(), windowText(w.status))
	}
	if selected := int(int32(send(list, lvmGetNextItem, ^uintptr(0), lvisSelected))); selected != 1 {
		t.Errorf("selected row %d after saving", selected)
	}
	selectListRow(list, -1)
	w.controller.Back()
	pump(t, w)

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
	if !f.Stopped || active != nil {
		t.Fatalf("close: stopped %v", f.Stopped)
	}
}

// TestWindowRequiredPickerSubmitsWhatItShows applies a form whose required
// date is empty. The picker shows today, and the action submits it.
func TestWindowRequiredPickerSubmitsWhatItShows(t *testing.T) {
	f, w, _ := setup(t)
	w.controller.OpenTab(1)
	pump(t, w)
	w.controller.Action(0, "rename")
	pump(t, w)
	var p *pane
	for _, candidate := range w.panes {
		if candidate != nil && candidate.form != nil && candidate.shown {
			p = candidate
		}
	}
	if p == nil {
		t.Fatal("the rename form did not open")
	}
	control(t, p, "since")
	if w.fieldValue(p.form.fields[1]) == "" {
		t.Fatal("the required picker shows no date")
	}
	if top, _ := w.controller.State(w.controller.Depth() - 1); top.Dirty {
		t.Error("the picker's default made the form dirty before any action")
	}
	shownValue := w.fieldValue(p.form.fields[1])
	send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
	pump(t, w)
	if f.Applied == nil || f.Applied["since"] != shownValue {
		t.Fatalf("applied %v, the picker showed %q", f.Applied, shownValue)
	}
	w.close()
}

// TestWindowFormsEditAndLeave types into native controls and checks that
// the edits reach the runtime, the details group opens, errors show beside
// their fields, and leaving asks first.
func TestWindowFormsEditAndLeave(t *testing.T) {
	f, w, list := setup(t)
	p1 := w.panes[1]
	var asked []nativeframe.LeavePrompt
	answer := ""
	w.ask = func(prompt nativeframe.LeavePrompt) string {
		asked = append(asked, prompt)
		return answer
	}

	selectListRow(list, 0)
	pump(t, w)
	title, body := control(t, p1, "title"), control(t, p1, "body")
	if windowText(body) != "first\r\nsecond" || focused() != body {
		t.Errorf("body %q, focused on the body %v", windowText(body), focused() == body)
	}
	// The details group starts closed.
	pinned, tag, day := control(t, p1, "pinned"), control(t, p1, "tag"), control(t, p1, "day")
	if p1.form.details == nil || !shown(p1.form.details.hwnd) || shown(pinned) || shown(tag) || shown(day) {
		t.Fatalf("details group: shown %v", shown(pinned))
	}
	send(w.hwnd, wmCommand, uintptr(p1.form.details.id), p1.form.details.hwnd)
	if !p1.form.open || !shown(pinned) || !shown(tag) || !shown(day) || !shown(control(t, p1, "hour")) {
		t.Fatal("the details group did not open")
	}

	// Typing, a check box and a drop-down reach the runtime.
	setText(title, "Groceries for Sunday")
	typeText(body, "eggs\r\nflour")
	send(pinned, 0x00f5, 0, 0) // BM_CLICK
	send(tag, cbSetCurSel, 0, 0)
	send(w.hwnd, wmCommand, uintptr(cbnSelChange)<<16, tag)
	pump(t, w)
	s, _ := w.controller.State(1)
	if s.Values["title"] != "Groceries for Sunday" || s.Values["body"] != "eggs\nflour" || s.Values["pinned"] != "true" || s.Values["tag"] != "" || !s.Dirty {
		t.Fatalf("buffer %v", s.Values)
	}
	if got := windowText(p1.form.status); got != "Unsaved changes, draft kept" {
		t.Errorf("form status %q", got)
	}

	// Choosing another note asks; keeping editing stays.
	selectListRow(list, 1)
	pump(t, w)
	if len(asked) != 1 || asked[0].KeepDraft != "Keep Draft" || !sameInstance(w, 1, s) || windowText(title) != "Groceries for Sunday" {
		t.Fatalf("keep editing: asked %d", len(asked))
	}
	if selected := int(int32(send(list, lvmGetNextItem, ^uintptr(0), lvisSelected))); selected != 0 {
		t.Errorf("the list should select the open note again, not row %d", selected)
	}
	// Discarding moves on.
	answer = "discard"
	selectListRow(list, 1)
	pump(t, w)
	if len(asked) != 2 || windowText(control(t, p1, "title")) != "Trip" {
		t.Fatalf("discard: asked %d, title %q", len(asked), windowText(control(t, p1, "title")))
	}

	// A new note with a short title shows the error beside the title.
	send(w.hwnd, wmCommand, uintptr(w.panes[0].commands[0].id), w.panes[0].commands[0].hwnd) // New note
	pump(t, w)
	title = control(t, p1, "title")
	if focused() != title {
		t.Error("a new note should focus its empty title")
	}
	setText(title, "x")
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	problem := p1.form.fields[0].problem
	if windowText(problem) != "Use at least two characters." || !shown(problem) || len(f.Saved) != 0 {
		t.Fatalf("validation: %q shown %v", windowText(problem), shown(problem))
	}
	setText(title, "Packing")
	// WM_SETTEXT, as a UI Automation client sends, gives a multiline
	// edit no change notification; Done still saves what it shows.
	setText(control(t, p1, "body"), "boots")
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	if len(f.Saved) != 1 || routeAt(w, 1) != "/notes/10" || shown(problem) || f.Saved[0]["body"] != "boots" {
		t.Fatalf("saved new note: %v, route %q", f.Saved, routeAt(w, 1))
	}

	// Closing with unsaved changes asks too; keeping the draft closes.
	typeText(control(t, p1, "body"), "socks")
	answer = "keep"
	send(w.hwnd, wmClose, 0, 0)
	pump(t, w)
	if len(asked) != 3 || !f.Stopped || active != nil {
		t.Fatalf("close: asked %d, stopped %v", len(asked), f.Stopped)
	}
}

func TestWindowNumberFieldEditSaveAndRestore(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: gallerynative.Root, Command: gallerynative.Command}
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	defer w.destroy()
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	defer w.controller.Shutdown()
	w.controller.Start(t.TempDir())
	pump(t, w)
	open := func() *pane {
		t.Helper()
		w.controller.OpenRow(0, 1)
		pump(t, w)
		p := w.panes[len(w.frame.Panes)-1]
		if p.form == nil || p.view.Route != "/gallery/number" {
			t.Fatalf("number form did not open: %+v", p.view)
		}
		return p
	}
	p := open()
	offset, reference := control(t, p, "offset"), control(t, p, "reference")
	if windowText(offset) != "" || windowText(reference) != "0" || isWindowEnabled(reference) {
		t.Fatal("expected empty offset and a disabled reference containing zero")
	}
	setText(reference, "0.0") // Even a targeted window message cannot change the editor baseline.
	if state, _ := w.controller.State(1); state.Dirty || state.Values["reference"] != "0" {
		t.Fatalf("disabled edit changed editor state: %+v", state)
	}
	setText(reference, "0")
	const wmChar = 0x0102
	for _, key := range "-1." {
		send(offset, wmChar, uintptr(key), 1)
	}
	if state, _ := w.controller.State(1); state.Values["offset"] != "-1." {
		t.Fatalf("numeric edit notifications: %+v", state)
	}
	save := func(p *pane) {
		t.Helper()
		send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
		pump(t, w)
	}
	save(p)
	problem := p.form.fields[0].problem
	if !shown(problem) || windowText(problem) == "" || windowText(offset) != "-1." {
		t.Fatalf("validation lost partial text or its error: %q, %q", windowText(offset), windowText(problem))
	}

	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	w.act().Back()
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatal("keeping draft did not leave the editor")
	}
	p = open()
	offset = control(t, p, "offset")
	if windowText(offset) != "-1." || windowText(p.form.status) != "Restored your offset draft." {
		t.Fatal("partial draft did not restore into the edit control")
	}
	for _, value := range []string{"-1.50", "0", ""} {
		setText(offset, value)
		save(p)
		state, _ := w.controller.State(1)
		if state.Dirty || state.Values["offset"] != value || windowText(offset) != value || shown(p.form.fields[0].problem) {
			t.Fatalf("save of %q: state %+v, control %q", value, state, windowText(offset))
		}
	}
	w.act().Back()
	pump(t, w)
	p = open()
	if got := windowText(control(t, p, "offset")); got != "" {
		t.Fatalf("reopened empty value as %q", got)
	}
}

// typeText replaces an edit's text the way typing does, so a multiline
// edit sends EN_CHANGE (it does not for WM_SETTEXT).
func typeText(edit uintptr, text string) {
	send(edit, 0x00b1, 0, ^uintptr(0))                   // EM_SETSEL: all
	sendPtr(edit, 0x00c2, 1, unsafe.Pointer(wide(text))) // EM_REPLACESEL, undoable
}

// control returns the control for field key in p's form.
func control(t *testing.T, p *pane, key string) uintptr {
	t.Helper()
	if p.form != nil {
		for _, c := range p.form.fields {
			if c.field.Key == key {
				return c.control
			}
		}
	}
	t.Fatalf("no %s field", key)
	return 0
}

func setup(t *testing.T) (*framefixture.Fixture, *window, uintptr) {
	f, w := openFixtureWindow(t)
	if !w.wideNow {
		t.Skip("this display is too small for the default window size")
	}
	return f, w, w.panes[0].list
}

func selectListRow(list uintptr, row int) {
	if row < 0 {
		clear := listItem{StateMask: lvisSelected}
		sendPtr(list, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clear))
		return
	}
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

// appOf is the App a generated main package would pass for f.
func appOf(f *framefixture.Fixture) App {
	return App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
}

func routeAt(w *window, level int) string {
	state, _ := w.controller.State(level)
	return state.Route
}

func sameInstance(w *window, level int, was nativeframe.ScreenState) bool {
	state, ok := w.controller.State(level)
	return ok && state.Instance == was.Instance
}

// TestWindowSelectDropsADisabledOptionOncePicked keeps a draft whose tag
// is Old, retires Old, and opens the note again. The combo box lists Old
// while it is the value and drops it once the person picks another tag,
// so it cannot go on showing a choice the runtime refuses.
func TestWindowSelectDropsADisabledOptionOncePicked(t *testing.T) {
	f, w, list := setup(t)
	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	f.OldTag = true
	selectListRow(list, 1)
	pump(t, w)
	p1 := w.panes[1]
	tag := control(t, p1, "tag")
	labels := func() []string {
		var out []string
		for i := range int(send(tag, 0x0146, 0, 0)) { // CB_GETCOUNT
			buf := make([]uint16, 64)
			sendPtr(tag, 0x0148, uintptr(i), unsafe.Pointer(&buf[0])) // CB_GETLBTEXT
			out = append(out, windows.UTF16ToString(buf))
		}
		return out
	}
	selected := func() int { return int(int32(send(tag, cbGetCurSel, 0, 0))) }
	pick := func(i int) {
		send(tag, cbSetCurSel, uintptr(i), 0)
		send(w.hwnd, wmCommand, uintptr(cbnSelChange)<<16, tag)
		pump(t, w)
	}
	if got := labels(); !slices.Equal(got, []string{"No tag", "Work", "Old"}) {
		t.Fatalf("test setup: options %q", got)
	}
	pick(2)
	// Leave with the draft kept, retire Old, and come back.
	selectListRow(list, 0)
	pump(t, w)
	f.RetiredOldTag = true
	selectListRow(list, 1)
	pump(t, w)
	tag = control(t, p1, "tag")
	if s, _ := w.controller.State(1); s.Values["tag"] != "old" {
		t.Fatalf("test setup: the draft reopened with tag %q", s.Values["tag"])
	}
	if got := labels(); !slices.Equal(got, []string{"No tag", "Work", "Old"}) || selected() != 2 {
		t.Fatalf("reopened on Old: options %q, selected %d", got, selected())
	}
	pick(1)
	if s, _ := w.controller.State(1); s.Values["tag"] != "work" {
		t.Fatalf("picked Work, the runtime has %q", s.Values["tag"])
	}
	if got := labels(); !slices.Equal(got, []string{"No tag", "Work"}) || selected() != 1 {
		t.Fatalf("after picking Work: options %q, selected %d", got, selected())
	}
	w.close()
}
