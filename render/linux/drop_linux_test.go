package linux

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

// Exercise the GTK drag source, format negotiation and asynchronous drop on
// the same isolated X11 display used by the keyboard tests.
func TestGTKFileDrop(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated X11 display with GOFASTR_GTK_TEST=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var register func(app, cancellable, failure uintptr) bool
	var iterate func(context uintptr, block bool) bool
	var widget, surface, xid, drag func(uintptr) uintptr
	var width func(uintptr) int32
	var newWindow, newSource func() uintptr
	var setContent func(source, provider uintptr)
	var forBytes func(mime string, data uintptr) uintptr
	var fileForURI func(uri string) uintptr
	var fileList func(files *uintptr, n uintptr) unsafe.Pointer
	var forValue func(value *gValue) uintptr
	var alloc func(size uintptr) unsafe.Pointer
	var takeBoxed func(value *gValue, boxed unsafe.Pointer)
	var weakInit func(ref unsafe.Pointer, object uintptr)
	var weakGet func(ref unsafe.Pointer) uintptr
	var weakClear func(ref unsafe.Pointer)
	for _, s := range []gtkSymbol{
		{&register, "g_application_register"}, {&iterate, "g_main_context_iteration"},
		{&width, "gtk_widget_get_width"}, {&alloc, "g_malloc0"}, {&takeBoxed, "g_value_take_boxed"},
		{&weakInit, "g_weak_ref_init"}, {&weakGet, "g_weak_ref_get"}, {&weakClear, "g_weak_ref_clear"},
		{&widget, "gtk_event_controller_get_widget"}, {&surface, "gtk_native_get_surface"}, {&xid, "gdk_x11_surface_get_xid"},
		{&newWindow, "gtk_window_new"}, {&newSource, "gtk_drag_source_new"}, {&drag, "gtk_drag_source_get_drag"},
		{&setContent, "gtk_drag_source_set_content"}, {&forBytes, "gdk_content_provider_new_for_bytes"},
		{&fileForURI, "g_file_new_for_uri"}, {&fileList, "gdk_file_list_new_from_array"}, {&forValue, "gdk_content_provider_new_for_value"},
	} {
		if err := bind(lib, s.fn, s.name); err != nil {
			t.Fatal(err)
		}
	}
	f := newDropFixture(t)
	w := &window{app: f.App, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0),
		dialogs: map[uintptr]func(int){}, timers: map[uintptr]uint32{}, afterRuns: map[uintptr]func(){}}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	if !register(w.gapp, 0, 0) {
		t.Fatal("register GTK application")
	}
	w.files = newFileManager(w.newGTKFileHost())
	w.controller = nativeframe.NewController(rendererFor(true), f.App, newFileSurface(gtkCollectionSurface{w, t}, w.files), func(work func() func()) { work()() })
	w.register(t)
	var refs []unsafe.Pointer
	defer func() {
		w.closing = true
		w.finishURIRead("")
		w.files.closeAll()
		w.teardownPane(w.main)
		gtkWindowDestroy(w.win)
		gObjectUnref(w.main.box)
		delete(windows, w.id)
		gApplicationRun(w.gapp, 0, 0)
		for _, ref := range refs {
			if target := weakGet(ref); target != 0 {
				t.Errorf("%s survived pane teardown", gTypeNameFromInstance(target))
				gObjectUnref(target)
			}
			weakClear(ref)
			gFree(ref)
		}
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	w.activate()
	p := w.main
	for _, target := range []uintptr{p.drop, p.uriDrop} {
		if target == 0 || widget(target) != p.box {
			t.Fatal("no drop controller on the pane")
		}
		ref := alloc(unsafe.Sizeof(uintptr(0)))
		weakInit(ref, target)
		refs = append(refs, ref)
	}
	win := newWindow()
	defer gtkWindowDestroy(win)
	gtkWindowSetDefaultSize(win, 180, 180)
	label := gtkLabelNew("Drag a file")
	gtkWindowSetChild(win, label)
	source := newSource()
	gtkWidgetAddController(label, source)
	gtkWindowPresent(win)
	id := func(win uintptr) string { return strconv.FormatUint(uint64(xid(surface(win))), 10) }
	input := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), "xdotool", args...).CombinedOutput(); err != nil {
			t.Fatalf("pointer input: %v %s", err, out)
		}
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			for iterate(0, false) {
			}
			if ready() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s, outcomes %v", what, f.outcomes)
	}
	wait("windows", func() bool { return width(p.box) > 450 && width(label) > 135 })
	uri := func(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }
	raw := func(list string) uintptr {
		b := gBytesNew(unsafe.StringData(list), uintptr(len(list)))
		defer gBytesUnref(b)
		return forBytes("text/uri-list", b)
	}
	native := func(uris ...string) uintptr {
		var files []uintptr
		for _, uri := range uris {
			file := fileForURI(uri)
			defer gObjectUnref(file)
			files = append(files, file)
		}
		var value gValue
		gValueInit(&value, gdkFileListGetType())
		defer gValueUnset(&value)
		takeBoxed(&value, fileList(&files[0], uintptr(len(files))))
		return forValue(&value)
	}
	var beforeRelease func()
	dragToPane := func(provider uintptr) {
		t.Helper()
		setContent(source, provider)
		gObjectUnref(provider)
		gtkWindowPresent(win)
		input("windowraise", id(win), "mousemove", "--window", id(win), "70", "90", "mousedown", "1")
		defer input("mouseup", "1")
		// GtkDragSource requires both elapsed time and pointer movement.
		x := 100
		wait("drag start", func() bool {
			if drag(source) != 0 {
				return true
			}
			input("mousemove", "--window", id(win), strconv.Itoa(x), "135")
			x = 235 - x
			return false
		})
		input("mousemove", "--window", id(w.win), "450", "330")
		if _, target := w.dropPane(p.drop, paneMain); target != nil {
			wait("drag enter", func() bool {
				if p.offered != nil {
					return true
				}
				input("mousemove", "--window", id(w.win), "455", strconv.Itoa(x+210))
				x = 235 - x
				return false
			})
		} else {
			for i := 0; i < 3; i++ {
				for iterate(0, false) {
				}
				input("mousemove", "--window", id(w.win), strconv.Itoa(455+i), "330")
			}
			if p.offered != nil {
				t.Fatal("unavailable pane accepted a drag")
			}
		}
		if beforeRelease != nil {
			beforeRelease()
			beforeRelease = nil
		}
		input("mouseup", "1")
		wait("drop", func() bool {
			return drag(source) == 0 && w.pendingDrop == nil && !w.controller.Busy() && w.files.active == nil
		})
	}
	send := func(provider uintptr, want nativeui.EffectStatus) {
		t.Helper()
		before, n := len(f.commands), len(f.outcomes)
		dragToPane(provider)
		if want == "" {
			if len(f.commands) != before {
				t.Fatal("invalid drop ran an action")
			}
		} else if len(f.outcomes) != n+1 || f.outcomes[n] != want || w.fileProgress != nil {
			t.Fatalf("want %q, outcomes %v", want, f.outcomes)
		}
	}
	valid := uri(dropInput(t, ".txt", "contents"))
	send(raw(valid+"\r\n"), nativeui.EffectCompleted)
	if f.contents != "contents" {
		t.Fatalf("got %q", f.contents)
	}
	send(native(valid), nativeui.EffectCompleted)
	path := strings.TrimPrefix(valid, "file://")
	send(raw("file://localhost"+path), nativeui.EffectCompleted)
	send(raw("file://LOCALHOST"+path), nativeui.EffectCompleted)
	send(raw("file://localho%C5%BFt"+path), "")
	send(raw("file://localho\u017ft"+path), "")
	send(native(valid, valid), "")
	send(raw("file://remote/some.txt\r\n"), "")
	send(raw(valid+"\r\n"+valid), "")
	send(raw(valid+"\n#"+strings.Repeat("x", maxDropURIBytes)), "")
	send(raw(uri(dropInput(t, ".txt", "oversized"))), nativeui.EffectFailed)
	dir := t.TempDir()
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(dropInput(t, ".txt", "secret"), link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "pipe.txt")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, link, fifo} {
		send(raw(uri(path)), nativeui.EffectFailed)
	}
	w.dialogs[1] = func(int) {}
	send(raw(valid), "")
	delete(w.dialogs, 1)
	beforeRelease = func() { w.controller.Edit(0, "body", "new revision") }
	send(raw(valid), "")
	w.controller.Edit(0, "body", "")
	w.controller.Action(0, "next")
	if dropTarget(w.frame, false) != nil {
		t.Fatal("next screen declared a target")
	}
	send(raw(valid), "")

	// Lose the save completion. The displayed target is stale until the
	// runtime refuses the first drop and returns the pending editor.
	w.controller.Back()
	w.controller.Edit(0, "body", "draft")
	f.holdComplete = true
	w.controller.Action(0, "save")
	if f.held == "" || f.lastReply.Editor == nil || !f.lastReply.Editor.Pending {
		t.Fatalf("expected a pending save, got %+v", f.lastReply)
	}
	run := w.files.host.run
	w.files.host.run = func(fn func()) {
		t.Error("started a file worker during an unresolved save")
		run(fn)
	}
	f.contents = ""
	before := len(f.outcomes)
	dragToPane(raw(valid))
	if f.lastReply.Error == nil || f.lastReply.Error.Code != "save_pending" || f.lastReply.Editor == nil ||
		!f.lastReply.Editor.Pending || dropTarget(w.frame, false) != nil {
		t.Fatalf("stale drop did not retire the pending target: %+v", f.lastReply)
	}
	send(native(valid), "")

	// Deliver the delayed completion and let the next checkpoint report
	// the unknown outcome to the controller.
	if _, err := f.Command(f.held); err != nil {
		t.Fatal(err)
	}
	w.controller.Edit(0, "body", "later draft")
	wait("unknown save checkpoint", func() bool {
		return f.commands[len(f.commands)-1].Kind == "checkpoint" && f.lastReply.Editor != nil && f.lastReply.Editor.Unknown
	})
	if dropTarget(w.frame, false) != nil {
		t.Fatal("unknown save offered a drop target")
	}
	send(raw(valid), "")
	send(native(valid), "")
	if f.contents != "" || len(f.outcomes) != before {
		t.Fatalf("unresolved save imported %q, outcomes %v", f.contents, f.outcomes[before:])
	}
}
