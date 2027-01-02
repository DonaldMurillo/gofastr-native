package linux

import (
	"bufio"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
	"github.com/godbus/dbus/v5"
)

func TestGTKFileDialogCallbackAfterTeardown(t *testing.T) {
	for _, nextRun := range []bool{false, true} {
		name := "between runs"
		if nextRun {
			name = "during next run"
		}
		t.Run(name, func(t *testing.T) {
			type operation struct{ dialog, cancellable, callback, id uintptr }
			var save, open operation
			var finished []fileDialogKind
			var cancelled []uintptr
			unrefs := map[uintptr]int{}
			newDialog, newCancellable := gtkFileDialogNew, gCancellableNew
			setModal, setTitle, setName := gtkFileDialogSetModal, gtkFileDialogSetTitle, gtkFileDialogSetInitialName
			saveDialog, openDialog := gtkFileDialogSave, gtkFileDialogOpen
			saveFinish, openFinish := gtkFileDialogSaveFinish, gtkFileDialogOpenFinish
			cancel, unref, present := gCancellableCancel, gObjectUnref, gtkWindowPresent
			t.Cleanup(func() {
				gtkFileDialogNew, gCancellableNew = newDialog, newCancellable
				gtkFileDialogSetModal, gtkFileDialogSetTitle, gtkFileDialogSetInitialName = setModal, setTitle, setName
				gtkFileDialogSave, gtkFileDialogOpen = saveDialog, openDialog
				gtkFileDialogSaveFinish, gtkFileDialogOpenFinish = saveFinish, openFinish
				gCancellableCancel, gObjectUnref, gtkWindowPresent = cancel, unref, present
			})
			var object uintptr
			newObject := func() uintptr { object++; return object }
			gtkFileDialogNew, gCancellableNew = newObject, newObject
			gtkFileDialogSetModal = func(uintptr, bool) {}
			gtkFileDialogSetTitle = func(uintptr, string) {}
			gtkFileDialogSetInitialName = func(uintptr, string) {}
			gtkWindowPresent = func(uintptr) {}
			gtkFileDialogSave = func(dialog, _, cancellable, callback, id uintptr) {
				save = operation{dialog, cancellable, callback, id}
			}
			gtkFileDialogOpen = func(dialog, _, cancellable, callback, id uintptr) {
				open = operation{dialog, cancellable, callback, id}
			}
			gtkFileDialogSaveFinish = func(uintptr, uintptr, uintptr) uintptr {
				finished = append(finished, fileDialogSave)
				return 0
			}
			gtkFileDialogOpenFinish = func(uintptr, uintptr, uintptr) uintptr {
				finished = append(finished, fileDialogOpen)
				return 0
			}
			gCancellableCancel = func(cancellable uintptr) { cancelled = append(cancelled, cancellable) }
			gObjectUnref = func(object uintptr) { unrefs[object]++ }
			handlersOnce.Do(makeHandlers)
			old := &window{fileDialogs: map[uintptr]*gtkFileDialogPending{}}
			old.register(t)
			mgr := newFileManager(fileHost{
				activeOwner: func() (fileOwner, bool) { return fileOwner{id: 1}, true },
				openDialog: func(_ fileOwner, spec fileDialogSpec, done func(string, nativeui.EffectStatus)) fileDialogHandle {
					return old.openGTKFileDialog(100, spec, done)
				},
			})
			mgr.File(nativeui.FileRequest{Export: &files.Document{Name: "out", MediaType: "text/plain"}},
				func(nativeui.FileResult) { t.Error("torn-down file manager got an answer") })
			mustErrIf(t, save.callback == 0, "save dialog did not open")
			mgr.closeAll()
			delete(windows, old.id)
			if !slices.Equal(cancelled, []uintptr{save.cancellable}) || unrefs[save.dialog] != 1 || unrefs[save.cancellable] != 1 || len(old.fileDialogs) != 0 {
				t.Errorf("teardown left native state: cancelled=%v unrefs=%v pending=%d", cancelled, unrefs, len(old.fileDialogs))
			}
			answers := 0
			var current *window
			if nextRun {
				current = &window{fileDialogs: map[uintptr]*gtkFileDialogPending{}}
				current.register(t)
				current.openGTKFileDialog(101, fileDialogSpec{Kind: fileDialogOpen}, func(string, nativeui.EffectStatus) { answers++ })
			}
			purego.SyscallN(save.callback, save.dialog, 0, save.id)
			mustErrLogIf(t, !slices.Equal(finished, []fileDialogKind{fileDialogSave}) || answers != 0 || unrefs[save.dialog] != 1 || unrefs[save.cancellable] != 1,
				"late save callback: finish=%v answers=%d unrefs=%v", finished, answers, unrefs)
			if nextRun {
				mustErrLogIf(t, save.id == open.id || current.fileDialogs[open.id] == nil || unrefs[open.cancellable] != 0, "late save callback consumed the next run's open dialog")
				purego.SyscallN(open.callback, open.dialog, 0, open.id)
				if !slices.Equal(finished, []fileDialogKind{fileDialogSave, fileDialogOpen}) || answers != 1 ||
					len(current.fileDialogs) != 0 || unrefs[open.dialog] != 1 || unrefs[open.cancellable] != 1 {
					t.Errorf("current open callback: finish=%v answers=%d unrefs=%v pending=%d", finished, answers, unrefs, len(current.fileDialogs))
				}
			}
		})
	}
}

func TestGTKFileDrop(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated X11 display with GOFASTR_GTK_TEST=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mustErr(t, loadGTK())
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	mustErr(t, err)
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
		mustErr(t, bind(lib, s.fn, s.name))
	}
	f := newDropFixture(t)
	w := &window{app: f.App, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0),
		dialogs: map[uintptr]func(int){}, timers: map[uintptr]uint32{}, afterRuns: map[uintptr]func(){}}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	mustErrIf(t, !register(w.gapp, 0, 0), "register GTK application")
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
		mustErrIf(t, target == 0 || widget(target) != p.box, "no drop controller on the pane")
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
			mustErrIf(t, p.offered != nil, "unavailable pane accepted a drag")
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
			mustErrIf(t, len(f.commands) != before, "invalid drop ran an action")
		} else if len(f.outcomes) != n+1 || f.outcomes[n] != want || w.fileProgress != nil {
			t.Fatalf("want %q, outcomes %v", want, f.outcomes)
		}
	}
	valid := uri(dropInput(t, ".txt", "contents"))
	send(raw(valid+"\r\n"), nativeui.EffectCompleted)
	mustErrIf(t, f.contents != "contents", "got %q", f.contents)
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
	mustErr(t, os.Symlink(dropInput(t, ".txt", "secret"), link))
	fifo := filepath.Join(dir, "pipe.txt")
	mustErr(t, syscall.Mkfifo(fifo, 0600))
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
	mustErrIf(t, dropTarget(w.frame, false) != nil, "next screen declared a target")
	send(raw(valid), "")
	w.controller.Back()
	w.controller.Edit(0, "body", "draft")
	f.holdComplete = true
	w.controller.Action(0, "save")
	mustErrIf(t, f.held == "" || f.lastReply.Editor == nil || !f.lastReply.Editor.Pending, "expected a pending save, got %+v", f.lastReply)
	run := w.files.host.run
	w.files.host.run = func(fn func()) {
		t.Error("started a file worker during an unresolved save")
		run(fn)
	}
	f.contents = ""
	before := len(f.outcomes)
	dragToPane(raw(valid))
	if f.lastReply.Error == nil || f.lastReply.Error.Code != "save_pending" || f.lastReply.Editor == nil || !f.lastReply.Editor.Pending || dropTarget(w.frame, false) != nil {
		t.Fatalf("stale drop did not retire the pending target: %+v", f.lastReply)
	}
	send(native(valid), "")
	if _, err := f.Command(f.held); err != nil {
		t.Fatal(err)
	}
	w.controller.Edit(0, "body", "later draft")
	wait("unknown save checkpoint", func() bool {
		return f.commands[len(f.commands)-1].Kind == "checkpoint" && f.lastReply.Editor != nil && f.lastReply.Editor.Unknown
	})
	mustErrIf(t, dropTarget(w.frame, false) != nil, "unknown save offered a drop target")
	send(raw(valid), "")
	send(native(valid), "")
	if f.contents != "" || len(f.outcomes) != before {
		t.Fatalf("unresolved save imported %q, outcomes %v", f.contents, f.outcomes[before:])
	}
}

func TestGTKAttachmentPreviews(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated display with GOFASTR_GTK_TEST=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mustErr(t, loadGTK())
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	mustErr(t, err)
	defer purego.Dlclose(lib)
	var register func(app, cancellable, failure uintptr) bool
	var iterate func(context uintptr, block bool) bool
	var emit func(widget uintptr, name string)
	var paintable func(uintptr) uintptr
	var findSource func(context uintptr, id uint32) uintptr
	var width func(texture uintptr) int32
	var text, alt func(widget uintptr) string
	var selectable, sensitive func(widget uintptr) bool
	var checkProperty func(widget uintptr, property int32, expected string) unsafe.Pointer
	purego.RegisterLibFunc(&register, lib, "g_application_register")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&emit, lib, "g_signal_emit_by_name")
	purego.RegisterLibFunc(&paintable, lib, "gtk_picture_get_paintable")
	purego.RegisterLibFunc(&width, lib, "gdk_texture_get_width")
	purego.RegisterLibFunc(&alt, lib, "gtk_picture_get_alternative_text")
	purego.RegisterLibFunc(&text, lib, "gtk_label_get_text")
	purego.RegisterLibFunc(&selectable, lib, "gtk_label_get_selectable")
	purego.RegisterLibFunc(&sensitive, lib, "gtk_widget_get_sensitive")
	purego.RegisterLibFunc(&findSource, lib, "g_main_context_find_source_by_id")
	purego.RegisterLibFunc(&checkProperty, lib, "gtk_test_accessible_check_property")
	app, _ := mediaTestApp(t)
	w := &window{app: app, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0),
		timers: map[uintptr]uint32{}, afterRuns: map[uintptr]func(){}, dialogs: map[uintptr]func(int){}}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	mustErrIf(t, !register(w.gapp, 0, 0), "could not register GTK application")
	w.controller = nativeframe.NewController(renderer, app, gtkCollectionSurface{window: w, t: t}, func(work func() func()) { work()() })
	w.register(t)
	defer func() {
		w.teardownPane(w.main)
		gtkWindowDestroy(w.win)
		gObjectUnref(w.main.box)
		delete(windows, w.id)
		gApplicationRun(w.gapp, 0, 0)
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	w.activate()
	checkImage := func(m *mediaWidgets, want int32) {
		t.Helper()
		mustErrIf(t, m == nil || len(m.pending) != 1 || m.idle == 0, "missing scheduled picture")
		picture := m.pending[0].picture
		for deadline := time.Now().Add(3 * time.Second); m.idle != 0 && time.Now().Before(deadline); {
			iterate(0, false)
		}
		if texture := paintable(picture); texture == 0 || width(texture) != want || alt(picture) != "Red sky" {
			t.Fatalf("missing %d-pixel picture or alternative text", want)
		}
	}
	button := func(p *pane, key string) uintptr {
		t.Helper()
		for widget, target := range p.media.buttons {
			if target == key {
				return widget
			}
		}
		t.Fatalf("missing button for %s", key)
		return 0
	}
	p := w.main
	checkImage(p.media, 128)
	checkSheetActions(t, lib, w, func() {
		emit(button(p, "component/files/file/agenda"), "clicked")
	}, iterate)
	file := button(p, "component/files/file/agenda")
	gObjectRef(file)
	defer gObjectUnref(file)
	field := p.form.fields[0].control
	gtkEditableSetText(field, "Unsaved")
	mustErrIf(t, file != button(p, "component/files/file/agenda") || !gtkWidgetGrabFocus(file), "typing replaced the attachment button or it cannot take focus")
	w.dialogs[1] = func(int) {}
	emit(file, "clicked")
	delete(w.dialogs, 1)
	mustErrIf(t, w.sheet != nil, "opened an attachment behind a dialog")
	emit(file, "clicked")
	mustErrIf(t, w.sheet == nil || sensitive(file) || w.sheet.pane.shown.Route != "/agenda", "attachment did not open a modal sheet")
	sheet := w.sheet.pane
	checkImage(sheet.media, 640)
	body := gtkWidgetGetFirstChild(gtkWidgetGetFirstChild(sheet.media.scroller))
	body = gtkWidgetGetFirstChild(body)
	for gtkWidgetGetNextSibling(body) != 0 {
		body = gtkWidgetGetNextSibling(body)
	}
	mustErrIf(t, text(body) != previewText || !selectable(body), "preview text changed or cannot be selected")
	emit(file, "clicked")
	mustErrIf(t, w.controller.Depth() != 2, "the covered editor accepted a click")
	emit(button(sheet, "component/detail/image/sun"), "clicked")
	mustErrIf(t, w.sheet.pane != sheet || sheet.shown.Route != "/photo" || len(sheet.media.buttons) != 0, "image did not push a read-only preview in the same sheet")
	checkImage(sheet.media, 640)
	w.controller.Back()
	mustErrIf(t, sheet.shown.Route != "/agenda" || sheet.media.idle == 0, "expected a new pending preview after Back")
	idle := sheet.media.idle
	w.controller.Action(sheet.shown.Level, "remove")
	mustErrIf(t, w.sheet != nil || sheet.media != nil || findSource(0, idle) != 0 || p.media != nil || p.form.fields[0].control != field || gtkEditableGetText(field) != "Unsaved",
		"removal did not retire the media and preserve the editor")
	emit(file, "clicked")
	mustErrIf(t, w.sheet != nil, "removed button opened a sheet")
	bad := mediaPhoto(t)
	bad.Data = bad.Data[:len(bad.Data)-100]
	next := p.shown
	next.Media = []nativeframe.MediaView{{Images: []nativeframe.MediaImageView{
		{Picture: bad, Key: "truncated", Linked: true},
		{Picture: bad},
		{Picture: mediaPhoto(t)},
	}}}
	w.drawPane(p, next, w.win, 0)
	failed := p.media.pending[:2]
	for deadline := time.Now().Add(3 * time.Second); len(p.media.pending) > 1 && time.Now().Before(deadline); {
		iterate(0, false)
	}
	const fallback = "Red sky (preview unavailable)"
	for _, item := range failed {
		picture := item.picture
		mustErrIf(t, gtkWidgetGetVisible(picture) || paintable(picture) != 0 || text(gtkWidgetGetNextSibling(picture)) != fallback,
			"truncated JPEG did not fall back to its alternative text")
	}
	if mismatch := checkProperty(button(p, "truncated"), accessibleLabel, fallback); mismatch != nil {
		t.Errorf("truncated JPEG button accessible label = %q, want %q", takeString(mismatch), fallback)
	}
	checkImage(p.media, 128)
}

func checkSheetActions(t *testing.T, lib uintptr, w *window, open func(), iterate func(uintptr, bool) bool) {
	t.Helper()
	var weakRef func(object, notify, data uintptr)
	purego.RegisterLibFunc(&weakRef, lib, "g_object_weak_ref")
	var finalized int
	notify := purego.NewCallback(func(data, object uintptr) { finalized++ })
	newAction := gSimpleActionNew
	defer func() { gSimpleActionNew = newAction }()
	gSimpleActionNew = func(name string, parameterType uintptr) uintptr {
		action := newAction(name, parameterType)
		weakRef(action, notify, 0)
		return action
	}
	const cycles = 10
	for i := range cycles {
		open()
		ws := w.sheet
		mustErrIf(t, ws == nil || ws.backAction == 0, "missing sheet or Back action")
		w.controller.CloseSheet()
		if w.sheet != nil || ws.backAction != 0 {
			t.Fatalf("sheet or borrowed Back action still set after close %d", i+1)
		}
	}
	const want = 3 * cycles // back, run and row-action
	for deadline := time.Now().Add(3 * time.Second); finalized < want && time.Now().Before(deadline); {
		iterate(0, false)
	}
	mustErrLogIf(t, finalized != want, "%d of %d sheet actions finalized", finalized, want)
}

func TestGTKWindowCloseAfterURLResultWithInvalidDraft(t *testing.T) {
	var calls []framefixture.ServiceCall
	test := newGTKWindowTest(t, gtkServiceApp(t, &calls))
	w := test.main
	backend := newFakeServiceBackend()
	w.services.backend = backend
	w.activate()
	test.wait("service editor", w.controller.Started)
	backend.activeOwner = w.win
	w.controller.Action(0, "open")
	test.wait("URL launch", func() bool { return backend.launchDone != nil })
	url := w.main.form.fields[1]
	gtkEditableSetText(url.control, "")
	backend.launchDone(uriLaunchInput{ok: true})
	test.wait("required URL error", func() bool { return url.shownError != "" })
	mustErrIf(t, !w.controller.Busy() || len(w.services.pending) != 0 || len(calls) != 0, "expected a completed launch with its result held for validation")
	w.requestClose()
	test.answer(w, "Keep Editing")
	state, ok := w.controller.State(0)
	mustErrIf(t, w.controller.Busy() || w.checkingClose || w.closing || !ok || !state.Dirty || state.Values["url"] != "",
		"Keep Editing lost the draft or left close blocked: %+v", state)
	mustErrIf(t, len(calls) != 1 || calls[0].Outcome.Status != nativeui.EffectCompleted || calls[0].Request.Values["url"] != "https://example.org/docs",
		"expected one successful handoff with the original URL, got %+v", calls)
	w.requestClose()
	test.answer(w, "Discard Changes")
	test.wait("window close", func() bool { return windows[w.id] == nil })
	mustErrIf(t, len(calls) != 1 || backend.launchStarts != 1 || backend.launchCancelCnt != 0, "closing repeated or cancelled the completed handoff")
}

func TestGTKBoundedClipboardDisplayType(t *testing.T) {
	previous := gTypeNameFromInstance
	t.Cleanup(func() { gTypeNameFromInstance = previous })
	for _, backend := range []string{"GdkX11Display", "GdkWaylandDisplay", "GdkBroadwayDisplay"} {
		gTypeNameFromInstance = func(uintptr) string { return backend }
		mustErrIf(t, isBoundedClipboardDisplay(1) != (backend == "GdkWaylandDisplay") || isBoundedClipboardDisplay(0), "incorrect clipboard operation support on %s", backend)
	}
}

func TestClipboardReadBoundsWithGIOStream(t *testing.T) {
	lib, err := purego.Dlopen("libgio-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("GIO unavailable: %v", err)
	}
	var unixInputStream func(fd int32, closeFD bool) uintptr
	var iterate func(ctx uintptr, mayBlock bool) bool
	var timeoutAdd func(interval uint32, callback, value uintptr) uint32
	for _, symbol := range []struct {
		fn   any
		name string
	}{
		{&unixInputStream, "g_unix_input_stream_new"},
		{&iterate, "g_main_context_iteration"},
		{&timeoutAdd, "g_timeout_add"},
		{&gSourceRemove, "g_source_remove"},
		{&gCancellableNew, "g_cancellable_new"},
		{&gCancellableCancel, "g_cancellable_cancel"},
		{&gObjectUnref, "g_object_unref"},
		{&gInputStreamReadBytesAsync, "g_input_stream_read_bytes_async"},
		{&gInputStreamReadBytesFinish, "g_input_stream_read_bytes_finish"},
		{&gBytesGetData, "g_bytes_get_data"},
		{&gBytesUnref, "g_bytes_unref"},
		{&gErrorFree, "g_error_free"},
		{&gErrorMatches, "g_error_matches"},
		{&gIOErrorQuark, "g_io_error_quark"},
	} {
		mustErr(t, bind(lib, symbol.fn, symbol.name))
	}
	handlersOnce.Do(makeHandlers)
	var source uintptr
	var deliverStream func()
	oldDisplay, oldClipboard := gtkWidgetGetDisplay, gdkDisplayGetClipboard
	oldTypeName := gTypeNameFromInstance
	oldRead, oldFinish, oldTimeout := gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd
	readBytes := gInputStreamReadBytesAsync
	finishBytes := gInputStreamReadBytesFinish
	cancelRead := gCancellableCancel
	startedReads, finishedReads := 0, 0
	var received uintptr
	cancellations := 0
	gInputStreamReadBytesAsync = func(stream, count uintptr, priority int32, cancellable, callback, data uintptr) {
		startedReads++
		readBytes(stream, count, priority, cancellable, callback, data)
	}
	gInputStreamReadBytesFinish = func(stream, result uintptr, failure *uintptr) uintptr {
		finishedReads++
		bytes := finishBytes(stream, result, failure)
		if bytes != 0 {
			var size uintptr
			gBytesGetData(bytes, &size)
			received += size
		}
		return bytes
	}
	gCancellableCancel = func(cancellable uintptr) {
		cancellations++
		cancelRead(cancellable)
	}
	defer func() {
		gtkWidgetGetDisplay, gdkDisplayGetClipboard = oldDisplay, oldClipboard
		gTypeNameFromInstance = oldTypeName
		gdkClipboardReadAsync, gdkClipboardReadFinish, gTimeoutAdd = oldRead, oldFinish, oldTimeout
		gInputStreamReadBytesAsync = readBytes
		gInputStreamReadBytesFinish = finishBytes
		gCancellableCancel = cancelRead
	}()
	gtkWidgetGetDisplay = func(uintptr) uintptr { return 1 }
	gTypeNameFromInstance = func(uintptr) string { return "GdkWaylandDisplay" }
	gdkDisplayGetClipboard = func(uintptr) uintptr { return 1 }
	gdkClipboardReadAsync = func(clipboard, _ uintptr, _ int32, _, _, id uintptr) {
		deliverStream = func() { handleClipboardReadCallback(clipboard, source, id) }
	}
	gdkClipboardReadFinish = func(_, stream uintptr, _, _ *uintptr) uintptr { return stream }
	current := &window{win: 1, clipboardReads: make(map[uintptr]*gtkClipboardReadOp),
		timers: make(map[uintptr]uint32), afterRuns: make(map[uintptr]func())}
	current.register(t)
	for _, tc := range []struct {
		name        string
		text        string
		keepOpen    bool
		shortenTime bool
		delayStream bool
		cancelOwner bool
		wantBytes   uintptr
		status      nativeui.EffectStatus
		message     string
	}{
		{name: "at limit", text: strings.Repeat("é", sharing.MaxTextBytes/2), wantBytes: sharing.MaxTextBytes, status: nativeui.EffectCompleted},
		{name: "over limit", text: strings.Repeat("a", sharing.MaxTextBytes+2), keepOpen: true, wantBytes: sharing.MaxTextBytes + 1, status: nativeui.EffectFailed, message: "Clipboard text exceeds 64 KiB."},
		{name: "stalled", keepOpen: true, shortenTime: true, status: nativeui.EffectFailed, message: errClipboardReadFailed.Error()},
		{name: "stream arrives after deadline", keepOpen: true, shortenTime: true, delayStream: true, status: nativeui.EffectFailed, message: errClipboardReadFailed.Error()},
		{name: "owner closed", keepOpen: true, cancelOwner: true, status: nativeui.EffectCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			reader, writer, err := os.Pipe()
			mustErr(t, err)
			defer reader.Close()
			defer writer.Close()
			if tc.text != "" {
				written := make(chan struct{})
				defer func() {
					writer.Close()
					<-written
				}()
				go func() {
					defer close(written)
					_, _ = io.WriteString(writer, tc.text)
					if !tc.keepOpen {
						writer.Close()
					}
				}()
			}
			gTimeoutAdd = func(interval uint32, callback, value uintptr) uint32 {
				if interval != uint32(clipboardReadTimeout.Milliseconds()) {
					t.Fatalf("clipboard deadline = %d ms, want %d ms", interval, clipboardReadTimeout.Milliseconds())
				}
				if tc.shortenTime {
					interval = 25
				}
				return timeoutAdd(interval, callback, value)
			}
			source = unixInputStream(int32(reader.Fd()), false)
			startedReads, finishedReads, received, cancellations = 0, 0, 0, 0
			manager := newServiceManager(&gtkServiceBackend{w: current})
			defer manager.shutdown()
			var outcomes []nativeui.ServiceResult
			manager.readClipboard(t.Context(), func(outcome nativeui.ServiceResult) { outcomes = append(outcomes, outcome) })
			if !tc.delayStream {
				deliverStream()
			}
			if tc.cancelOwner {
				manager.cancelOwner(1)
			}
			deadline := time.Now().Add(2 * time.Second)
			for len(outcomes) == 0 && time.Now().Before(deadline) {
				if !iterate(0, false) {
					time.Sleep(time.Millisecond)
				}
			}
			mustErrIf(t, len(outcomes) != 1, "native clipboard settled %d times", len(outcomes))
			got := outcomes[0]
			mustErrIf(t, got.Status != tc.status || tc.message != "" && got.Message != tc.message, "unexpected native clipboard outcome: %s %s", got.Status, got.Message)
			mustErrIf(t, tc.status == nativeui.EffectCompleted && (got.Clipboard == nil || got.Clipboard.Text != tc.text), "native clipboard stream changed the text")
			mustErrIf(t, tc.status != nativeui.EffectCompleted && got.Clipboard != nil, "unsuccessful native clipboard read exposed a partial result")
			mustErrIf(t, len(current.clipboardReads) != 0 || len(current.timers) != 0 || len(manager.pending) != 0, "native clipboard settlement retained the operation or its deadline")
			if tc.delayStream {
				deliverStream()
				mustErrIf(t, startedReads != 0, "reading started after the clipboard deadline")
			}
			for !tc.delayStream && finishedReads == 0 && time.Now().Before(deadline) {
				if !iterate(0, false) {
					time.Sleep(time.Millisecond)
				}
			}
			mustErrIf(t, !tc.delayStream && finishedReads == 0, "native clipboard input stream did not finish")
			mustErrIf(t, received != tc.wantBytes, "native clipboard read %d bytes, want %d", received, tc.wantBytes)
			wantCancellations := 1
			if tc.status == nativeui.EffectCompleted {
				wantCancellations = 0
			}
			if cancellations != wantCancellations {
				t.Fatalf("native clipboard cancelled %d times after %s, want %d", cancellations, got.Status, wantCancellations)
			}
			mustErrIf(t, len(outcomes) != 1, "late native clipboard completion settled twice")
		})
	}
}

func TestGTKWindowCloseSettlesRetainedURLResult(t *testing.T) {
	var calls []framefixture.ServiceCall
	c, surface, backend := startGTKServiceEditors(t, func(work func() func()) { work()() }, &calls)
	w := &window{controller: c, services: surface.manager}
	c.Action(0, "open")
	c.Edit(0, "url", "")
	backend.launchDone(uriLaunchInput{ok: true})
	if !c.Busy() || len(calls) != 0 {
		t.Fatalf("URL result was not retained: busy=%v, calls=%d", c.Busy(), len(calls))
	}
	for attempt := 1; attempt <= 2; attempt++ {
		w.requestClose()
		if c.Busy() || w.closing || w.checkingClose || surface.asked != attempt || len(calls) != 1 {
			t.Fatalf("close %d: busy=%v, closing=%v, checking=%v, prompts=%d, calls=%d", attempt, c.Busy(), w.closing, w.checkingClose, surface.asked, len(calls))
		}
	}
	mustErrIf(t, backend.launchStarts != 1 || backend.launchCancelCnt != 0, "close re-ran the URL handoff: launches=%d, cancelled=%d", backend.launchStarts, backend.launchCancelCnt)
}

func TestGTKMultiFolderAndFileLauncherCallbacks(t *testing.T) {
	newDialog, newCancellable := gtkFileDialogNew, gCancellableNew
	setModal, setTitle := gtkFileDialogSetModal, gtkFileDialogSetTitle
	openMulti, openMultiFinish := gtkFileDialogOpenMultiple, gtkFileDialogOpenMultipleFinish
	selectFolder, selectFolderFinish := gtkFileDialogSelectFolder, gtkFileDialogSelectFolderFinish
	getNItems, getItem := gListModelGetNItems, gListModelGetItem
	getPath, freeFn := gFileGetPath, gFree
	cancelFn, unrefFn, presentFn := gCancellableCancel, gObjectUnref, gtkWindowPresent
	newForPath := gFileNewForPath
	launcherNew, launcherAsk := gtkFileLauncherNew, gtkFileLauncherSetAlwaysAsk
	launcherLaunch, launcherFinish := gtkFileLauncherLaunch, gtkFileLauncherLaunchFinish
	launcherAvail := gtkFileLauncherAvailable
	ioQuark, dlgQuark, errMatches, errFree := gIOErrorQuark, gtkDialogErrorQuark, gErrorMatches, gErrorFree
	t.Cleanup(func() {
		gtkFileDialogNew, gCancellableNew = newDialog, newCancellable
		gtkFileDialogSetModal, gtkFileDialogSetTitle = setModal, setTitle
		gtkFileDialogOpenMultiple, gtkFileDialogOpenMultipleFinish = openMulti, openMultiFinish
		gtkFileDialogSelectFolder, gtkFileDialogSelectFolderFinish = selectFolder, selectFolderFinish
		gListModelGetNItems, gListModelGetItem = getNItems, getItem
		gFileGetPath, gFree = getPath, freeFn
		gCancellableCancel, gObjectUnref, gtkWindowPresent = cancelFn, unrefFn, presentFn
		gFileNewForPath = newForPath
		gtkFileLauncherNew, gtkFileLauncherSetAlwaysAsk = launcherNew, launcherAsk
		gtkFileLauncherLaunch, gtkFileLauncherLaunchFinish = launcherLaunch, launcherFinish
		gtkFileLauncherAvailable = launcherAvail
		gIOErrorQuark, gtkDialogErrorQuark, gErrorMatches, gErrorFree = ioQuark, dlgQuark, errMatches, errFree
	})

	handlersOnce.Do(makeHandlers)
	var nextObj uintptr = 10
	newObj := func() uintptr { nextObj++; return nextObj }
	unrefs := map[uintptr]int{}
	gtkFileDialogNew, gCancellableNew = newObj, newObj
	gtkFileDialogSetModal = func(uintptr, bool) {}
	gtkFileDialogSetTitle = func(uintptr, string) {}
	gtkWindowPresent = func(uintptr) {}
	gCancellableCancel = func(uintptr) {}
	gObjectUnref = func(o uintptr) { unrefs[o]++ }
	gFree = func(unsafe.Pointer) {}

	var multiCb, multiDlg, multiID uintptr
	gtkFileDialogOpenMultiple = func(dialog, _, _, cb, id uintptr) { multiDlg, multiCb, multiID = dialog, cb, id }
	gtkFileDialogOpenMultipleFinish = func(uintptr, uintptr, uintptr) uintptr { return 500 }
	gListModelGetNItems = func(uintptr) uint32 { return 2 }
	gListModelGetItem = func(_ uintptr, pos uint32) uintptr { return uintptr(600 + pos) }
	cPaths := map[uintptr][]byte{600: append([]byte("/tmp/one.txt"), 0), 601: append([]byte("/tmp/two.txt"), 0)}
	gFileGetPath = func(f uintptr) unsafe.Pointer { return unsafe.Pointer(&cPaths[f][0]) }

	w := &window{
		fileDialogs: map[uintptr]*gtkFileDialogPending{},
		fileShares:  map[uintptr]*gtkFileShareOp{},
		timers:      map[uintptr]uint32{},
		afterRuns:   map[uintptr]func(){},
	}
	w.register(t)
	var gotPaths []string
	var gotStatus nativeui.EffectStatus
	w.openGTKFileDialogMultiple(99, fileDialogSpec{Kind: fileDialogOpenMultiple, Title: "Pick"}, func(paths []string, st nativeui.EffectStatus) {
		gotPaths, gotStatus = paths, st
	})
	purego.SyscallN(multiCb, multiDlg, 0, multiID)
	mustErrIf(t, gotStatus != nativeui.EffectCompleted || !slices.Equal(gotPaths, []string{"/tmp/one.txt", "/tmp/two.txt"}),
		"multi dialog callback = %q %v", gotStatus, gotPaths)
	mustErrIf(t, unrefs[500] != 1 || unrefs[600] != 1 || unrefs[601] != 1 || len(w.fileDialogs) != 0,
		"multi dialog refs = %v pending=%d", unrefs, len(w.fileDialogs))

	var folderCb, folderDlg, folderID uintptr
	gtkFileDialogSelectFolder = func(dialog, _, _, cb, id uintptr) { folderDlg, folderCb, folderID = dialog, cb, id }
	gtkFileDialogSelectFolderFinish = func(uintptr, uintptr, uintptr) uintptr { return 600 }
	var folderPath string
	w.openGTKFileDialog(99, fileDialogSpec{Kind: fileDialogSelectFolder, Title: "Folder"}, func(p string, st nativeui.EffectStatus) {
		folderPath, gotStatus = p, st
	})
	purego.SyscallN(folderCb, folderDlg, 0, folderID)
	mustErrIf(t, gotStatus != nativeui.EffectCompleted || folderPath != "/tmp/one.txt", "folder callback = %q %q", gotStatus, folderPath)

	gtkFileLauncherAvailable = true
	gFileNewForPath = func(string) uintptr { return newObj() }
	gtkFileLauncherNew = func(uintptr) uintptr { return newObj() }
	askedAlways := false
	gtkFileLauncherSetAlwaysAsk = func(_ uintptr, ask bool) { askedAlways = ask }
	var shareCb, shareLauncher, shareID uintptr
	gtkFileLauncherLaunch = func(l, _, _, cb, id uintptr) { shareLauncher, shareCb, shareID = l, cb, id }
	gIOErrorQuark = func() uint32 { return 1 }
	gtkDialogErrorQuark = func() uint32 { return 2 }
	gErrorFree = func(uintptr) {}

	oldTimeout, oldRemove := gTimeoutAdd, gSourceRemove
	gTimeoutAdd = func(uint32, uintptr, uintptr) uint32 { return 42 }
	gSourceRemove = func(uint32) bool { return true }
	t.Cleanup(func() { gTimeoutAdd, gSourceRemove = oldTimeout, oldRemove })

	backend := &gtkServiceBackend{w: w}
	var shareOutcome fileShareInput
	gtkFileLauncherLaunchFinish = func(uintptr, uintptr, *uintptr) bool { return true }
	_, err := backend.startFileShare(99, "/tmp/share.txt", func(in fileShareInput) { shareOutcome = in })
	mustErr(t, err)
	mustErrIf(t, !askedAlways, "GtkFileLauncher did not enable always-ask")
	purego.SyscallN(shareCb, shareLauncher, 0, shareID)
	mustErrIf(t, !shareOutcome.ok || len(w.fileShares) != 0, "file share ok = %+v pending=%d", shareOutcome, len(w.fileShares))

	_, err = backend.startFileShare(99, "/tmp/share.txt", func(in fileShareInput) { shareOutcome = in })
	mustErr(t, err)
	gtkFileLauncherLaunchFinish = func(_, _ uintptr, errPtr *uintptr) bool {
		*errPtr = 777
		return false
	}
	gErrorMatches = func(_ uintptr, domain uint32, code int32) bool { return domain == 2 && code == gtkDialogErrorDismissed }
	purego.SyscallN(shareCb, shareLauncher, 0, shareID)
	mustErrIf(t, !shareOutcome.cancelled || shareOutcome.ok, "file share dismissed = %+v", shareOutcome)

	_, err = backend.startFileShare(99, "/tmp/share.txt", func(in fileShareInput) { shareOutcome = in })
	mustErr(t, err)
	gErrorMatches = func(_ uintptr, domain uint32, code int32) bool { return domain == 1 && code == gIOErrorNotSupported }
	purego.SyscallN(shareCb, shareLauncher, 0, shareID)
	mustErrIf(t, !shareOutcome.unsupported, "file share unsupported = %+v", shareOutcome)
}

type fakeSNIWatcher struct {
	mu    sync.Mutex
	items chan string
}

func (w *fakeSNIWatcher) RegisterStatusNotifierItem(service string) *dbus.Error {
	w.items <- service
	return nil
}

func TestGTKStatusNotifierTrayDBus(t *testing.T) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	cmd := exec.Command(daemon, "--session", "--print-address=1", "--nofork")
	stdout, err := cmd.StdoutPipe()
	mustErr(t, err)
	mustErr(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	addr, err := bufio.NewReader(stdout).ReadString('\n')
	mustErr(t, err)
	addr = strings.TrimSpace(addr)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)

	watcherConn, err := dbus.Connect(addr)
	mustErr(t, err)
	defer watcherConn.Close()
	watcher := &fakeSNIWatcher{items: make(chan string, 4)}
	mustErr(t, watcherConn.Export(watcher, dbus.ObjectPath(sniWatcherPath), sniWatcherInterface))
	reply, err := watcherConn.RequestName(sniWatcherBusName, dbus.NameFlagDoNotQueue)
	mustErr(t, err)
	mustErrIf(t, reply != dbus.RequestNameReplyPrimaryOwner, "watcher name reply = %v", reply)

	opened := make(chan struct{}, 2)
	closed := make(chan struct{}, 2)
	actions := make(chan int32, 4)
	tray := startLinuxTrayWithDial("com.example.notes", "Notes", trayCallbacks{
		onOpen:   func() { opened <- struct{}{} },
		onClose:  func() { closed <- struct{}{} },
		onAction: func(id int32) { actions <- id },
	}, openPrivateSessionBus)
	defer tray.close()

	var itemService string
	select {
	case itemService = <-watcher.items:
	case <-time.After(3 * time.Second):
		t.Fatal("tray did not register with StatusNotifierWatcher")
	}

	client, err := dbus.Connect(addr)
	mustErr(t, err)
	defer client.Close()

	var titleVar dbus.Variant
	mustErr(t, client.Object(itemService, dbus.ObjectPath(sniItemPath)).
		Call("org.freedesktop.DBus.Properties.Get", 0, sniItemInterface, "Title").Store(&titleVar))
	mustErrIf(t, titleVar.Value() != "Notes", "SNI Title = %v", titleVar.Value())

	mustErr(t, client.Object(itemService, dbus.ObjectPath(sniItemPath)).Call(sniItemInterface+".Activate", 0, int32(0), int32(0)).Err)
	select {
	case <-opened:
	case <-time.After(2 * time.Second):
		t.Fatal("SNI Activate did not trigger onOpen")
	}

	frame := nativeframe.Frame{
		Panes: []nativeframe.PaneView{{
			Key:                  "editor#1",
			Level:                1,
			Primary:              &nativeframe.ActionView{ID: "save", Label: "Save"},
			NotificationAreaMenu: []nativeui.MenuEntry{{ActionID: "save", Label: "Save_note"}},
		}},
	}
	tray.sync(frame, menuState{HasController: true})

	var rev uint32
	var layout dbusMenuItem
	mustErr(t, client.Object(itemService, dbus.ObjectPath(dbusMenuPath)).
		Call(dbusMenuInterface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &layout))
	mustErrIf(t, len(layout.Children) != 5, "menu children count = %d", len(layout.Children))
	saveID := tray.currentSnapshot().Entries[0].ID

	mustErr(t, client.Object(itemService, dbus.ObjectPath(dbusMenuPath)).
		Call(dbusMenuInterface+".Event", 0, saveID, "clicked", dbus.MakeVariant(""), uint32(0)).Err)
	select {
	case gotID := <-actions:
		mustErrIf(t, gotID != saveID, "clicked item ID = %d, want %d", gotID, saveID)
	case <-time.After(2 * time.Second):
		t.Fatal("DBusMenu screen action Event did not trigger onAction")
	}

	mustErr(t, client.Object(itemService, dbus.ObjectPath(dbusMenuPath)).
		Call(dbusMenuInterface+".Event", 0, trayItemClose, "clicked", dbus.MakeVariant(""), uint32(0)).Err)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("DBusMenu Close Event did not trigger onClose")
	}

	_, err = watcherConn.ReleaseName(sniWatcherBusName)
	mustErr(t, err)
	watcher2Conn, err := dbus.Connect(addr)
	mustErr(t, err)
	defer watcher2Conn.Close()
	watcher2 := &fakeSNIWatcher{items: make(chan string, 2)}
	mustErr(t, watcher2Conn.Export(watcher2, dbus.ObjectPath(sniWatcherPath), sniWatcherInterface))
	reply, err = watcher2Conn.RequestName(sniWatcherBusName, dbus.NameFlagDoNotQueue)
	mustErr(t, err)
	mustErrIf(t, reply != dbus.RequestNameReplyPrimaryOwner, "watcher2 name reply = %v", reply)
	select {
	case reregistered := <-watcher2.items:
		mustErrIf(t, reregistered != itemService, "re-registered service = %q, want %q", reregistered, itemService)
	case <-time.After(3 * time.Second):
		t.Fatal("tray did not re-register after StatusNotifierWatcher restart")
	}

	tray.close()
}
