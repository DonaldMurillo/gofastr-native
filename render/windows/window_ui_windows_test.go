package windows

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	_ "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"
	"golang.org/x/sys/windows"
)

var (
	getWindowLong   = user32.NewProc("GetWindowLongPtrW")
	printWindow     = user32.NewProc("PrintWindow")
	lbGetCountProc  = uint32(0x018b)
	lvmGetItemCount = uint32(lvmFirst + 4)
)

func shown(hwnd uintptr) bool {
	style, _, _ := getWindowLong.Call(hwnd, ^uintptr(15))
	return style&wsVisible != 0
}

func pump(t *testing.T, w *window) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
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
		mustErrIf(t, time.Now().After(deadline), "the window did not settle")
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
	mustErr(t, err)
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
	mustErrLogIf(t, len(p0.commands) != 2 || windowText(p0.commands[0].hwnd) != "New note" || windowText(p0.commands[1].hwnd) != "About", "icon commands: %d", len(p0.commands))
	if !shown(p0.more.hwnd) || shown(p0.primary.hwnd) || shown(p0.back) {
		t.Errorf("more %v, primary %v, back %v", shown(p0.more.hwnd), shown(p0.primary.hwnd), shown(p0.back))
	}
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
	resizeEP(w, 560, 600)
	pump(t, w)
	mustErrIf(t, w.wideNow || shown(w.placeholder), "still master-detail in a narrow window")
	focusRow(list, 0)
	mustErrIf(t, !w.translate(&message{Window: list, Message: wmKeyDown, WParam: 0x0d}), "Enter on the list was not handled")
	pump(t, w)
	if w.controller.Depth() != 2 || windowText(p0.heading) != "Note" || !shown(p0.back) || shown(p0.list) {
		t.Fatalf("narrow push: depth %d, heading %q, back %v", w.controller.Depth(), windowText(p0.heading), shown(p0.back))
	}
	w.translate(&message{Window: w.hwnd, Message: wmSysKeyDown, WParam: 0x25})
	pump(t, w)
	if w.controller.Depth() != 1 || windowText(p0.heading) != "Notes" || shown(p0.back) {
		t.Fatalf("Alt+Left: depth %d, heading %q", w.controller.Depth(), windowText(p0.heading))
	}
	focusRow(list, 0)
	w.translate(&message{Window: list, Message: wmKeyDown, WParam: 0x0d})
	pump(t, w)
	send(w.hwnd, wmCommand, uintptr(w.byHandle[p0.back].id), p0.back)
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatalf("Back button: depth %d", w.controller.Depth())
	}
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
	w.panes[0].clicked = time.Time{}
	listNotify(w, list, lvnItemActivate, 1)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("activate: depth %d, want 2", w.controller.Depth())
	}
	w.controller.Back()
	pump(t, w)
	send(nav, lbSetCurSel, 1, 0)
	send(w.hwnd, wmCommand, uintptr(lbnSelChange)<<16, nav)
	pump(t, w)
	if windowText(p0.heading) != "Settings" || windowText(p0.text) != "Stored on this device." || shown(p0.list) || send(nav, lbGetCurSel, 0, 0) != 1 {
		t.Fatalf("settings tab: heading %q, text %q", windowText(p0.heading), windowText(p0.text))
	}
	long := strings.Repeat("A line of text that wraps. ", 200)
	setText(p0.text, long)
	if got := windowText(p0.text); got != long {
		t.Errorf("windowText returned %d of %d characters", len(got), len(long))
	}
	before := w.rowHeight()
	send(w.hwnd, wmDPIChanged, uintptr(w.dpi*2)<<16|uintptr(w.dpi*2), 0)
	if w.rowHeight() < before*19/10 || windowText(p0.heading) != "Settings" {
		t.Errorf("DPI change: row height %d, was %d", w.rowHeight(), before)
	}
	w.close()
	mustErrIf(t, !f.Stopped || active != nil, "close: stopped %v", f.Stopped)
}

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
	mustErrIf(t, p == nil, "the rename form did not open")
	control(t, p, "since")
	mustErrIf(t, w.fieldValue(p.form.fields[1]) == "", "the required picker shows no date")
	if top, _ := w.controller.State(w.controller.Depth() - 1); top.Dirty {
		t.Error("the picker's default made the form dirty before any action")
	}
	shownValue := w.fieldValue(p.form.fields[1])
	send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
	pump(t, w)
	mustErrIf(t, f.Applied == nil || f.Applied["since"] != shownValue, "applied %v, the picker showed %q", f.Applied, shownValue)
	w.close()
}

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
	pinned, tag, day := control(t, p1, "pinned"), control(t, p1, "tag"), control(t, p1, "day")
	if p1.form.details == nil || !shown(p1.form.details.hwnd) || shown(pinned) || shown(tag) || shown(day) {
		t.Fatalf("details group: shown %v", shown(pinned))
	}
	send(w.hwnd, wmCommand, uintptr(p1.form.details.id), p1.form.details.hwnd)
	mustErrIf(t, !p1.form.open || !shown(pinned) || !shown(tag) || !shown(day) || !shown(control(t, p1, "hour")), "the details group did not open")
	setText(title, "Groceries for Sunday")
	typeText(body, "eggs\r\nflour")
	send(pinned, 0x00f5, 0, 0)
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
	selectListRow(list, 1)
	pump(t, w)
	mustErrIf(t, len(asked) != 1 || asked[0].KeepDraft != "Keep Draft" || !sameInstance(w, 1, s) || windowText(title) != "Groceries for Sunday", "keep editing: asked %d", len(asked))
	if selected := int(int32(send(list, lvmGetNextItem, ^uintptr(0), lvisSelected))); selected != 0 {
		t.Errorf("the list should select the open note again, not row %d", selected)
	}
	answer = "discard"
	selectListRow(list, 1)
	pump(t, w)
	if len(asked) != 2 || windowText(control(t, p1, "title")) != "Trip" {
		t.Fatalf("discard: asked %d, title %q", len(asked), windowText(control(t, p1, "title")))
	}
	send(w.hwnd, wmCommand, uintptr(w.panes[0].commands[0].id), w.panes[0].commands[0].hwnd)
	pump(t, w)
	title = control(t, p1, "title")
	mustErrLogIf(t, focused() != title, "a new note should focus its empty title")
	setText(title, "x")
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	problem := p1.form.fields[0].problem
	if windowText(problem) != "Use at least two characters." || !shown(problem) || len(f.Saved) != 0 {
		t.Fatalf("validation: %q shown %v", windowText(problem), shown(problem))
	}
	setText(title, "Packing")
	setText(control(t, p1, "body"), "boots")
	send(w.hwnd, wmCommand, uintptr(p1.primary.id), p1.primary.hwnd)
	pump(t, w)
	if len(f.Saved) != 1 || routeAt(w, 1) != "/notes/10" || shown(problem) || f.Saved[0]["body"] != "boots" {
		t.Fatalf("saved new note: %v, route %q", f.Saved, routeAt(w, 1))
	}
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
	mustErr(t, err)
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
		mustErrIf(t, p.form == nil || p.view.Route != "/gallery/number", "number form did not open: %+v", p.view)
		return p
	}
	p := open()
	offset, reference := control(t, p, "offset"), control(t, p, "reference")
	mustErrIf(t, windowText(offset) != "" || windowText(reference) != "0" || isWindowEnabled(reference), "expected empty offset and a disabled reference containing zero")
	setText(reference, "0.0")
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
	mustErrIf(t, w.controller.Depth() != 1, "keeping draft did not leave the editor")
	p = open()
	offset = control(t, p, "offset")
	mustErrIf(t, windowText(offset) != "-1." || windowText(p.form.status) != "Restored your offset draft.", "partial draft did not restore into the edit control")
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

func typeText(edit uintptr, text string) {
	send(edit, 0x00b1, 0, ^uintptr(0))
	sendPtr(edit, 0x00c2, 1, unsafe.Pointer(wide(text)))
}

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

func listNotify(w *window, list uintptr, code int32, row int32) {
	n := itemActivate{Header: notification{From: list, Code: code}, Item: row}
	sendPtr(w.hwnd, wmNotify, 0, unsafe.Pointer(&n))
}

func resizeEP(w *window, width, height int) {
	setWindowPos.Call(w.hwnd, 0, 0, 0, uintptr(w.px(width)), uintptr(w.px(height)), 0x0002|0x0004|0x0010)
}

func TestWindowSnapshots(t *testing.T) {
	dir := os.Getenv("GOFASTR_WINDOWS_SNAPSHOTS")
	if dir == "" {
		t.Skip("set GOFASTR_WINDOWS_SNAPSHOTS to a directory to write window captures")
	}
	_, w, list := setup(t)
	showWindow.Call(w.hwnd, 4)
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
		mustErr(t, capture(w.hwnd, filepath.Join(dir, name)))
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
	printWindow.Call(hwnd, dc, 2)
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
		for i := range int(send(tag, 0x0146, 0, 0)) {
			buf := make([]uint16, 64)
			sendPtr(tag, 0x0148, uintptr(i), unsafe.Pointer(&buf[0]))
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

func TestSecondaryWindowKeepsItsDraftAndOwnsItsDialogs(t *testing.T) {
	const child = "GOFASTR_TEST_SECONDARY_WINDOW"
	if os.Getenv(child) == "" {
		probe := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		probe.Env = append(os.Environ(), child+"=1")
		output, err := probe.CombinedOutput()
		mustErrIf(t, err != nil, "secondary window fixture: %v\n%s", err, output)
		if strings.Contains(string(output), "--- SKIP:") {
			t.Skip(string(output))
		}
		return
	}
	usePrivateTestDesktop(t)
	screens, err := gallery.New()
	mustErr(t, err)
	var starts, stops int
	var rt *nativeui.Runtime
	app := App{Name: "Gallery", Root: screens.Root,
		Start: func(dir string) error {
			starts++
			drafts, err := behavior.NewFileDraftStore(dir)
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(screens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 4})
			return err
		},
		Stop: func() error { stops++; return nil },
		Command: func(payload string) (string, error) {
			return rt.CommandJSON(context.Background(), payload)
		}}
	main, err := newWindow(app)
	mustErr(t, err)
	t.Cleanup(main.close)
	main.start(t.TempDir())
	pumpAppWindows(t, main)
	origin, _ := main.controller.State(0)
	button := main.panes[0].primary
	if label := windowText(button.hwnd); label != "Open draft in new window" || !shown(button.hwnd) {
		t.Fatalf("secondary window button %q is not visible", label)
	}
	open := func() *window {
		send(main.hwnd, wmCommand, uintptr(button.id), button.hwnd)
		secondary := main.appWindows.secondary
		mustErrIf(t, secondary == nil, "opening did not reserve the secondary window")
		send(main.hwnd, wmCommand, uintptr(button.id), button.hwnd)
		pumpAppWindows(t, main)
		mustErrIf(t, main.appWindows.secondary != secondary || !secondary.controller.Started(), "a repeated action changed the secondary window")
		return secondary
	}
	// A failed open releases its connection and reserved window before a retry.
	var failed error
	main.appWindows.openSecondary("/missing", func(err error) { failed = err })
	pumpAppWindows(t, main)
	mustErrIf(t, failed == nil || main.appWindows.secondary != nil || len(rt.Inspect().Connections) != 1, "failed open kept a window or connection")
	second := open()
	mustErrIf(t, main.keepAwake == nil || second.keepAwake != main.keepAwake, "secondary window does not share the primary keep-awake group")
	secondState, _ := second.controller.State(0)
	var refused error
	main.appWindows.openSecondary(gallery.Root, func(err error) { refused = err })
	pumpAppWindows(t, main)
	mustErrIf(t, refused == nil || main.appWindows.secondary != second || len(rt.Inspect().Connections) != 2, "opening another route with a secondary window: %v", refused)
	showWindow.Call(second.hwnd, 6)
	if minimized, _, _ := isIconic.Call(second.hwnd); minimized == 0 {
		t.Fatal("secondary window did not minimize")
	}
	send(main.hwnd, wmCommand, uintptr(button.id), button.hwnd)
	pumpAppWindows(t, main)
	minimized, _, _ := isIconic.Call(second.hwnd)
	reactivated, _ := second.controller.State(0)
	mustErrIf(t, main.appWindows.secondary != second || minimized != 0 || reactivated.Instance != secondState.Instance,
		"reopening the same route did not restore the existing window and screen")
	edit := control(t, second.panes[0], "draft-text")
	owner, _, _ := user32.NewProc("GetWindow").Call(second.hwnd, 4)
	mustErrIf(t, owner != main.hwnd || !isWindowEnabled(main.hwnd) || windowOf(edit) != second || windowOf(button.hwnd) != main,
		"the secondary is not an independently routed owned window")
	for _, w := range []*window{main, second} {
		var picked bool
		w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
			picked = owner == w.hwnd
			return "", nativeui.EffectCancelled
		}
		w.File(nativeui.FileRequest{}, func(result nativeui.FileResult) {
			mustErrLogIf(t, !picked || result.Status != nativeui.EffectCancelled, "file chooser used another window's owner")
		})
	}
	typeText(edit, "a draft in the second window")
	answer := ""
	prompts := 0
	second.ask = func(prompt nativeframe.LeavePrompt) string {
		prompts++
		mustErrLogIf(t, second.dialogOwner() != second.hwnd || prompt.KeepDraft == "", "secondary close prompt did not offer draft recovery")
		return answer
	}
	for _, w := range []*window{second, main} {
		send(w.hwnd, wmClose, 0, 0)
		pumpAppWindows(t, main)
		mustErrIf(t, main.appWindows.secondary != second || windowText(edit) != "a draft in the second window" || stops != 0, "Keep editing did not cancel the close")
	}
	answer = "keep"
	send(second.hwnd, wmClose, 0, 0)
	pumpAppWindows(t, main)
	state, _ := main.controller.State(0)
	mustErrIf(t, prompts != 3 || stops != 0 || starts != 1 || state.Instance != origin.Instance || main.appWindows.secondary != nil || len(rt.Inspect().Connections) != 1,
		"secondary close changed the primary: prompts %d, starts %d, stops %d, state %+v", prompts, starts, stops, state)
	second = open()
	reopened, _ := second.controller.State(0)
	mustErrIf(t, !reopened.Dirty || reopened.Values["draft-text"] != "a draft in the second window", "secondary draft was not restored: %+v", reopened)
	rows := main.controller.Frame(main.wideNow).Panes[0].List.Rows
	numberRow := slices.IndexFunc(rows, func(row nativeframe.RowView) bool { return row.Title == "Number field" })
	mustErrIf(t, numberRow < 0, "Gallery has no number field row")
	main.controller.OpenRow(0, numberRow)
	pumpAppWindows(t, main)
	setText(control(t, main.panes[len(main.frame.Panes)-1], "offset"), "4.5")
	primaryEdit, ok := main.controller.State(1)
	if !ok || !primaryEdit.Dirty || primaryEdit.Values["offset"] != "4.5" {
		t.Fatalf("primary number editor: state %+v, status %q, sessions %+v", primaryEdit, main.frame.Status, rt.Inspect().Sessions)
	}
	var closePrompts []string
	second.ask = func(nativeframe.LeavePrompt) string {
		closePrompts = append(closePrompts, "secondary")
		return "discard"
	}
	mainAnswer := ""
	main.ask = func(nativeframe.LeavePrompt) string {
		closePrompts = append(closePrompts, "primary")
		mustErrLogIf(t, main.appWindows.secondary != nil || !second.closing || stops != 0, "primary prompted before the secondary closed")
		return mainAnswer
	}
	send(main.hwnd, wmClose, 0, 0)
	pumpAppWindows(t, main)
	primaryEdit, ok = main.controller.State(1)
	if !slices.Equal(closePrompts, []string{"secondary", "primary"}) || main.closing || stops != 0 || !ok || !primaryEdit.Dirty || primaryEdit.Values["offset"] != "4.5" {
		t.Fatalf("primary Keep Editing: prompts %v, closing %t, stops %d, state %+v", closePrompts, main.closing, stops, primaryEdit)
	}
	mainAnswer = "discard"
	send(main.hwnd, wmClose, 0, 0)
	pumpAppWindows(t, main)
	snapshot := rt.Inspect()
	if !slices.Equal(closePrompts, []string{"secondary", "primary", "primary"}) || starts != 1 || stops != 1 || active != nil || len(windowsByHandle) != 0 ||
		len(snapshot.Connections) != 0 || len(snapshot.Sessions) != 0 || main.closeErr != nil || main.appWindows.secondaryErr != nil {
		t.Fatalf("shutdown: prompts %v, starts %d, stops %d, snapshot %+v, errors %v / %v", closePrompts, starts, stops, snapshot, main.closeErr, main.appWindows.secondaryErr)
	}
}

func TestClosedSecondaryWindowDispatchesKeepAwakeRetryOnPrimary(t *testing.T) {
	main := &window{}
	app := &appWindows{main: main}
	secondary := &window{closing: true, appWindows: app}
	secondary.work.closed = true
	var attempts int
	stop := secondary.After(time.Millisecond, func() {
		attempts++
		t.Cleanup(secondary.After(time.Millisecond, func() { attempts++ }))
	})
	t.Cleanup(stop)
	deadline := time.Now().Add(2 * time.Second)
	for attempts < 2 && time.Now().Before(deadline) {
		main.drain()
		time.Sleep(time.Millisecond)
	}
	mustErrIf(t, attempts != 2, "retry callbacks after secondary destruction = %d, want 2", attempts)
}

func pumpAppWindows(t *testing.T, main *window) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var quit bool
		for {
			var msg message
			ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if ok == 0 {
				break
			}
			if msg.Message == wmQuit {
				quit = true
				continue
			}
			dispatch(&msg)
		}
		mustErrIf(t, quit != main.closing, "WM_QUIT did not match the primary window's close")
		second := main.appWindows.secondary
		if main.closing || !main.controller.Busy() && (second == nil || !second.controller.Busy()) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the windows did not settle")
}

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
	resizeEP(w, 600, 600)
	pump(t, w)
	root, file := testMenuGroup(t, w, 0, "File && notes", 1)
	_, help := testMenuGroup(t, w, 1, "Help", 1)
	send(w.hwnd, wmCommand, 1<<16|1, 0)
	send(w.hwnd, winmenu.WMMenuCommand, 1, file)
	send(w.hwnd, winmenu.WMMenuCommand, 0, root)
	mustErrIf(t, w.controller.Busy(), "invalid notification dispatched an action")
	send(w.hwnd, winmenu.WMMenuCommand, 0, file)
	pump(t, w)
	if route := routeAt(w, 1); route != "/notes/new" {
		t.Fatalf("File > New note opened %q", route)
	}
	editor, editFile := testMenuGroup(t, w, 0, "File", 2)
	assertMenusDestroyed(t, root, file, help)
	send(w.hwnd, winmenu.WMMenuCommand, 0, file)
	mustErrIf(t, w.controller.Busy(), "a command from the retired File menu ran on the editor")
	p := w.panes[0]
	setText(control(t, p, "title"), "Packing list")
	setText(control(t, p, "body"), "boots\r\nsocks")
	if bar, _, _ := getMenu.Call(w.hwnd); bar != editor {
		t.Fatal("editing rebuilt the menu")
	}
	send(w.hwnd, winmenu.WMMenuCommand, 1, editFile)
	pump(t, w)
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["body"] != "boots\nsocks" || f.Saved[0]["title"] != "Packing list", "File > Save note submitted %v", f.Saved)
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
			mustErrIf(t, uint32(state) == ^uint32(0) || state&mfGrayed == 0, "item in %#x is not grayed: %#x", h, state)
		}
		send(w.hwnd, winmenu.WMMenuCommand, 0, rows)
	}
	send(w.hwnd, winmenu.WMMenuCommand, 1, rows)
	mustErrIf(t, !w.controller.Busy(), "Rows > Open sheet did not dispatch")
	blocked()
	pump(t, w)
	mustErrIf(t, w.sheet == nil || w.controller.Depth() != 2 || routeAt(w, 1) != "/sheet" || isWindowEnabled(w.hwnd), "Rows > Open sheet did not open its modal sheet")
	blocked()
	send(w.sheet.hwnd, winmenu.WMMenuCommand, 0, rows)
	mustErrIf(t, w.controller.Busy(), "a command ran while the sheet owned the window")
	w.controller.CloseSheet()
	pump(t, w)
	mustErrIf(t, w.sheet != nil || w.controller.Depth() != 1, "the sheet did not close")
	bar, rows = testMenuGroup(t, w, 0, "Rows", 2)
	w.ask = func(nativeframe.LeavePrompt) string {
		blocked()
		mustErrIf(t, w.controller.Busy(), "a command ran while the leave prompt owned the window")
		return ""
	}
	w.Ask(nativeframe.LeavePrompt{}, func(string) {})
	send(w.hwnd, winmenu.WMMenuCommand, 0, rows)
	pump(t, w)
	mustErrIf(t, f.Counted != "[]", "the menu did not recover after modal ownership ended")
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

var (
	findWindowEx             = user32.NewProc("FindWindowExW")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	getGUIThreadInfo         = user32.NewProc("GetGUIThreadInfo")
)

func focusIn(dialog uintptr) uintptr {
	thread, _, _ := getWindowThreadProcessID.Call(dialog, 0)
	var info struct {
		size, flags                                 uint32
		active, focus, capture, menuOwner, moveSize uintptr
		caret                                       uintptr
		rect                                        [4]int32
	}
	info.size = uint32(unsafe.Sizeof(info))
	getGUIThreadInfo.Call(thread, uintptr(unsafe.Pointer(&info)))
	return info.focus
}

func inDialog(act func(dialog uintptr)) {
	go func() {
		for range 400 {
			time.Sleep(25 * time.Millisecond)
			for d := uintptr(0); ; {
				d, _, _ = findWindowEx.Call(0, d, uintptr(unsafe.Pointer(wide("#32770"))), 0)
				if d == 0 {
					break
				}
				var pid uint32
				getWindowThreadProcessID.Call(d, uintptr(unsafe.Pointer(&pid)))
				if int(pid) == os.Getpid() {
					act(d)
					return
				}
			}
		}
	}()
}

func TestTaskDialogAnswers(t *testing.T) {
	_, w, _ := setup(t)
	view := nativeframe.PresentView{Title: "Install", Message: "Choose a device.", Warning: "Choose a device first.",
		Buttons: []nativeframe.ChoiceView{{ID: "install", Label: "Install"}, {ID: "", Label: "Cancel"}}, Default: 0, Cancellable: true,
		Options: []nativeframe.SelectionView{{ID: "a", Label: "Phone"}, {ID: "b", Label: "Tablet"}, {ID: "c", Label: "Watch · Offline", Disabled: true}}}
	inDialog(func(d uintptr) {
		postMessage.Call(d, 0x0400+110, uintptr(idOption+1), 0)
		postMessage.Call(d, 0x0400+102, uintptr(idChoice), 0)
	})
	var choice string
	var selected []string
	w.Present(view, func(c string, s []string) { choice, selected = c, s })
	mustErrIf(t, choice != "install" || !slices.Equal(selected, []string{"b"}), "answer %q %v", choice, selected)
}

func TestPresentWithoutASafeDefault(t *testing.T) {
	_, w, _ := setup(t)
	view := nativeframe.PresentView{Title: "Delete everything?", Default: -1,
		Buttons: []nativeframe.ChoiceView{{ID: "delete", Label: "Delete", Destructive: true}, {ID: "wipe", Label: "Wipe", Destructive: true}},
		Options: []nativeframe.SelectionView{{ID: "a", Label: "Notes"}, {ID: "b", Label: "Files"}}}
	focused, defaults := uintptr(1), false
	inDialog(func(d uintptr) {
		time.Sleep(100 * time.Millisecond)
		focused = focusIn(d)
		for i := range view.Buttons {
			button, _, _ := getDlgItem.Call(d, uintptr(idChoice+i))
			style, _, _ := getWindowLong.Call(button, ^uintptr(15))
			defaults = defaults || focused == button || style&bsDefPushButton != 0
		}
		files, _, _ := getDlgItem.Call(d, uintptr(idOption+1))
		send(files, bmSetCheckDialog, 1, 0)
		postMessage.Call(d, wmCommand, uintptr(idChoice+1), 0)
	})
	var choice string
	var selected []string
	w.Present(view, func(c string, s []string) { choice, selected = c, s })
	mustErrIf(t, defaults, "a destructive button was the default or had the focus")
	mustErrIf(t, choice != "wipe" || !slices.Equal(selected, []string{"b"}), "answer %q %v", choice, selected)
}

func TestCheckDialogAnswers(t *testing.T) {
	_, w, _ := setup(t)
	view := nativeframe.PresentView{Title: "Colors", Warning: "Pick at most two.", Multiple: true, Picked: []string{"red"},
		Buttons: []nativeframe.ChoiceView{{ID: "ok", Label: "Choose"}, {ID: "", Label: "Cancel"}}, Default: 0, Cancellable: true,
		Options: []nativeframe.SelectionView{{ID: "red", Label: "Red"}, {ID: "green", Label: "Green"}, {ID: "gray", Label: "Gray", Disabled: true}}}
	inDialog(func(d uintptr) {
		green, _, _ := getDlgItem.Call(d, uintptr(idOption+1))
		send(green, bmSetCheckDialog, 1, 0)
		postMessage.Call(d, wmCommand, uintptr(idChoice), 0)
	})
	var choice string
	var selected []string
	w.Present(view, func(c string, s []string) { choice, selected = c, s })
	mustErrIf(t, choice != "ok" || !slices.Equal(selected, []string{"red", "green"}), "answer %q %v", choice, selected)
	inDialog(func(d uintptr) { postMessage.Call(d, wmCommand, 2, 0) })
	w.Present(view, func(c string, s []string) { choice = c })
	mustErrIf(t, choice != "", "cancel answered %q", choice)
}

func TestWindowScreenShortcuts(t *testing.T) {
	f, w, list := setup(t)
	w.controller.OpenRow(0, 1)
	pump(t, w)
	body := control(t, w.panes[1], "body")
	mustErrIf(t, w.pressShortcut(w.nav, 'S', false) || w.pressShortcut(body, 'S', true), "a shortcut ran outside its pane or with extra Shift")
	mustErrIf(t, !w.pressShortcut(list, 'S', false), "the master pane's More action did not run")
	mustErrIf(t, w.pressShortcut(body, 'S', false), "a second action started while the first one was pending")
	pump(t, w)
	mustErrIf(t, len(f.Saved) != 0, "focus in the master pane saved the detail")
	setText(body, "latest draft")
	mustErrIf(t, w.translate(&message{Window: body, Message: wmKeyDown, WParam: 'S', LParam: 1 << 30}), "the window handled an auto-repeat")
	mustErrIf(t, !w.pressShortcut(body, 'S', false), "the detail pane's primary action did not run")
	pump(t, w)
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["body"] != "latest draft", "saved values = %v", f.Saved)
	w.controller.OpenTab(2)
	pump(t, w)
	search := w.panes[0].search
	mustErrIf(t, !w.pressShortcut(search, 'S', true), "Ctrl+Shift+S did not open the sheet")
	pump(t, w)
	sheet := w.sheet
	mustErrIf(t, sheet == nil, "no sheet window")
	mustErrIf(t, w.pressShortcut(search, 'S', false) || sheet.pressShortcut(search, 'S', false), "input from the covered owner ran an action")
	name := control(t, sheet.panes[0], "name")
	setText(name, "Errands")
	mustErrIf(t, !sheet.pressShortcut(name, 'S', false), "the sheet's primary action did not run")
	pump(t, w)
	if w.sheet != nil || f.Applied["name"] != "Errands" || f.Counted != "" {
		t.Fatalf("sheet open = %t, submitted = %v, owner counted = %q", w.sheet != nil, f.Applied, f.Counted)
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
	mustErrIf(t, w.notificationIcon != nil, "the default window registered an icon")
	taskbar := wide("TaskbarCreated")
	taskbarCreated, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(taskbar)))
	runtime.KeepAlive(taskbar)
	mustErrIf(t, taskbarCreated == 0, "could not register TaskbarCreated")
	customIcon, _, _ := loadIcon.Call(0, 32516)
	send(w.hwnd, 0x0080, 0, customIcon)
	mustErrIf(t, customIcon == 0, "could not load the test window icon")
	name := strings.Repeat("n", 126)
	w.app.Name = name + "\U0001f4d3"
	var calls []uint32
	allowAdd, allowVersion := false, false
	icon := wintray.NewIcon(w.hwnd, wmNotificationIcon, w.app.Name)
	icon.Notify = func(command uint32, data *wintray.NotifyIconData) bool {
		calls = append(calls, command)
		mustErrLogIf(t, data.ID != wintray.IconID || data.Window != w.hwnd || data.Size != uint32(unsafe.Sizeof(*data)),
			"invalid icon identity: ID %d, HWND %#x, size %d", data.ID, data.Window, data.Size)
		switch command {
		case wintray.NIMAdd:
			if data.Flags != 0x87 || data.Callback != wmNotificationIcon || data.Icon != customIcon || windows.UTF16ToString(data.Tip[:]) != name || data.Tip[127] != 0 {
				t.Errorf("invalid icon registration: flags %#x, callback %#x, icon %#x, tip %q", data.Flags, data.Callback, data.Icon, windows.UTF16ToString(data.Tip[:]))
			}
			return allowAdd
		case wintray.NIMSetVersion:
			if data.Version != 4 {
				t.Errorf("version %d", data.Version)
			}
			return allowVersion
		}
		return true
	}
	w.notificationIcon = icon
	icon.Add()
	if icon.Registered() || !slices.Equal(calls, []uint32{wintray.NIMAdd}) {
		t.Fatalf("failed add: added %v, calls %v", icon.Registered(), calls)
	}
	allowAdd = true
	send(w.hwnd, uint32(taskbarCreated), 0, 0)
	if icon.Registered() || !slices.Equal(calls[1:], []uint32{wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete}) {
		t.Fatalf("failed version setup: added %v, calls %v", icon.Registered(), calls)
	}
	allowVersion = true
	send(w.hwnd, uint32(taskbarCreated), 0, 0)
	icon.Add()
	send(w.hwnd, uint32(taskbarCreated), 0, 0)
	if !icon.Registered() || !slices.Equal(calls[4:], []uint32{wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete, wintray.NIMAdd, wintray.NIMSetVersion}) {
		t.Fatalf("taskbar recreation: added %v, calls %v", icon.Registered(), calls)
	}
	w.destroy()
	w.removeNotificationIcon()
	if icon.Registered() || !slices.Equal(calls[9:], []uint32{wintray.NIMDelete}) {
		t.Fatalf("shutdown: added %v, calls %v", icon.Registered(), calls)
	}
}

func TestNotificationIconRestoresAndGuardsClose(t *testing.T) {
	usePrivateTestDesktop(t)
	f, w := openFixtureWindow(t)
	var deletes int
	w.notificationIcon = wintray.NewIcon(w.hwnd, wmNotificationIcon, w.app.Name)
	w.notificationIcon.Notify = func(command uint32, _ *wintray.NotifyIconData) bool {
		if command == wintray.NIMDelete {
			deletes++
		}
		return true
	}
	w.notificationIcon.Add()
	showWindow.Call(w.hwnd, 7)
	send(w.hwnd, wmNotificationIcon, 0, (wintray.IconID+1)<<16|0x0400)
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized == 0 {
		t.Fatal("callback for a different icon changed the window state")
	}
	for _, event := range []uintptr{0x0202, 0x0400, 0x0401} {
		showWindow.Call(w.hwnd, 7)
		send(w.hwnd, wmNotificationIcon, 0, wintray.IconID<<16|event)
		if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
			t.Fatalf("icon callback %#x did not restore the window", event)
		}
	}
	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "sheet")
	pump(t, w)
	s := w.sheet
	mustErrIf(t, s == nil || isWindowEnabled(w.hwnd), "expected an owned modal sheet")
	typeText(control(t, s.panes[0], "name"), "Errands")
	var asked int
	answer := ""
	w.ask = func(prompt nativeframe.LeavePrompt) string {
		asked++
		mustErrLogIf(t, w.dialogOwner() != s.hwnd || prompt.KeepEditing == "", "expected the sheet's guarded leave prompt")
		return answer
	}
	enableWindow.Call(s.hwnd, 0)
	w.notificationIconCommand(wintray.Close)
	pump(t, w)
	enableWindow.Call(s.hwnd, 1)
	mustErrIf(t, asked != 0 || active != w, "Close acted while the modal owner was disabled")
	chooseClose := func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu)
		return wintray.CloseItem
	}
	w.notificationIconMenu(chooseClose)
	pump(t, w)
	mustErrIf(t, asked != 1 || active != w || w.sheet != s || w.notificationIcon == nil || deletes != 0 || windowText(control(t, s.panes[0], "name")) != "Errands",
		"Keep Editing lost the draft, window or icon: prompts %d, deletes %d", asked, deletes)
	answer = "discard"
	w.notificationIconMenu(chooseClose)
	pump(t, w)
	if asked != 2 || !f.Stopped || active != nil || deletes != 1 {
		t.Fatalf("confirmed close: prompts %d, stopped %v, deletes %d", asked, f.Stopped, deletes)
	}
}

func openNotificationMenuWindow(t *testing.T) (*framefixture.Fixture, *window) {
	t.Helper()
	usePrivateTestDesktop(t)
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
	w.notificationIcon = wintray.NewIcon(w.hwnd, wmNotificationIcon, w.app.Name)
	w.notificationIcon.Notify = func(uint32, *wintray.NotifyIconData) bool { return true }
	w.notificationIcon.Add()
	t.Cleanup(w.close)
	return f, w
}

func TestNotificationAreaMenuUsesDetailAndSubmitsLiveFields(t *testing.T) {
	f, w := openNotificationMenuWindow(t)
	showWindow.Call(w.hwnd, 1)
	resizeEP(w, 1100, 650)
	pump(t, w)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	// A small desktop can cap the window below the master-detail breakpoint.
	mustErrIf(t, len(w.controller.Frame(true).Panes) != 2, "expected a list and its detail pane")
	want := 1
	if w.wide(len(w.frame.Tabs) > 0) {
		want = 2
	}
	mustErrIf(t, len(w.frame.Panes) != want, "expected %d visible panes, got %d", want, len(w.frame.Panes))
	p := w.panes[want-1]
	setText(control(t, p, "title"), "Packing list")
	setText(control(t, p, "body"), "boots\r\nsocks")
	showWindow.Call(w.hwnd, 7)
	if live := windowText(control(t, w.panes[len(w.frame.Panes)-1], "body")); live != "boots\r\nsocks" {
		t.Fatalf("minimizing replaced the editor text with %q", live)
	}
	var handle uintptr
	w.notificationIconMenu(func(menu, owner, iconWindow uintptr) uintptr {
		handle = menu
		mustErrIf(t, owner != w.hwnd || iconWindow != w.hwnd, "menu owner %#x, icon window %#x, main window %#x", owner, iconWindow, w.hwnd)
		assertNotificationPopup(t, menu, "Copy title && text", "Save note")
		return wintray.FirstActionItem + 1
	})
	assertMenusDestroyed(t, handle)
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 || !isVisible(w.hwnd) {
		t.Fatal("selecting Save note did not restore the window")
	}
	pump(t, w)
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["title"] != "Packing list" || f.Saved[0]["body"] != "boots\nsocks", "notification-area Save note submitted %v", f.Saved)
}

func TestNotificationAreaMenuDropsObsoleteSelections(t *testing.T) {
	_, w := openNotificationMenuWindow(t)
	w.notificationIconMenu(func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu, "New note")
		w.controller.OpenTab(2)
		pump(t, w)
		return wintray.FirstActionItem
	})
	mustErrIf(t, w.controller.Busy() || routeAt(w, 0) != "/rows", "a menu choice ran after switching screens")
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
			icon.Remove()
			icon.Add()
		}},
	} {
		w.notificationIconMenu(func(menu, _, _ uintptr) uintptr {
			assertNotificationPopup(t, menu, "Count rows", "Open sheet")
			test.run()
			return wintray.FirstActionItem + 1
		})
		if w.controller.Busy() || w.sheet != nil {
			t.Fatalf("the obsolete choice opened a sheet after %s", test.name)
		}
	}
	w.controller.Action(0, "sheet")
	checkBuiltins := func(menu, _, _ uintptr) uintptr {
		assertNotificationPopup(t, menu)
		return wintray.FirstActionItem
	}
	w.notificationIconMenu(checkBuiltins)
	pump(t, w)
	mustErrIf(t, w.sheet == nil, "expected a modal sheet")
	w.notificationIconMenu(func(menu, owner, iconWindow uintptr) uintptr {
		mustErrIf(t, owner != w.sheet.hwnd || iconWindow != w.hwnd, "the popup did not use the active sheet as owner")
		return checkBuiltins(menu, owner, iconWindow)
	})
	mustErrIf(t, w.controller.Busy(), "a screen action ran while the sheet owned the window")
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
	mustErrIf(t, int(count) != len(want), "menu has %d items, want %d", count, len(want))
	for i, label := range want {
		var text [64]uint16
		getMenuString.Call(menu, uintptr(i), uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), mfByPosition)
		if got := windows.UTF16ToString(text[:]); got != label {
			t.Errorf("item %d label = %q, want %q", i, got, label)
		}
		if label == "" {
			continue
		}
		wantID := uintptr(wintray.FirstActionItem + i - 2)
		if i == 0 {
			wantID = wintray.OpenItem
		} else if i == len(want)-1 {
			wantID = wintray.CloseItem
		}
		if id, _, _ := user32.NewProc("GetMenuItemID").Call(menu, uintptr(i)); id != wantID {
			t.Errorf("item %d command = %d, want %d", i, id, wantID)
		}
	}
}

func usePrivateTestDesktop(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	previous, _, err := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	if previous == 0 {
		t.Skipf("cannot get the current desktop: %v", err)
	}
	name := wide("GoFastrNativeTest-" + strconv.Itoa(int(windows.GetCurrentProcessId())))
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x000F01FF, 0)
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
