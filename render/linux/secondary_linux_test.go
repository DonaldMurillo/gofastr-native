package linux

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

func (w *window) register(t *testing.T) {
	w.id = nextID()
	windows[w.id] = w
	t.Cleanup(func() { delete(windows, w.id) })
}

type gtkWindowTest struct {
	main   *window
	lib    uintptr
	parent func(uintptr) uintptr
	wait   func(string, func() bool)
	answer func(*window, string)
}

func newGTKWindowTest(t *testing.T, app App) gtkWindowTest {
	t.Helper()
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("set GOFASTR_GTK_TEST=1 on an isolated display")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { purego.Dlclose(lib) })
	var register func(app, cancellable, failure uintptr) bool
	var iterate func(context uintptr, block bool) bool
	var toplevels func() uintptr
	var count func(model uintptr) uint32
	var item func(model uintptr, index uint32) uintptr
	var parent func(win uintptr) uintptr
	var buttonLabel func(widget uintptr) string
	var click func(widget uintptr, signal string)
	for _, sym := range []gtkSymbol{
		{&register, "g_application_register"}, {&iterate, "g_main_context_iteration"},
		{&toplevels, "gtk_window_get_toplevels"}, {&count, "g_list_model_get_n_items"}, {&item, "g_list_model_get_item"},
		{&parent, "gtk_window_get_transient_for"},
		{&buttonLabel, "gtk_button_get_label"}, {&click, "g_signal_emit_by_name"},
	} {
		if err := bind(lib, sym.fn, sym.name); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ready() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			if !iterate(0, false) {
				time.Sleep(time.Millisecond)
			}
		}
	}
	group := &application{}
	gapp := gtkApplicationNew(cString(app.ID), 0)
	t.Cleanup(func() { gObjectUnref(gapp) })
	connect(gapp, "activate", onActivate, 0)
	if !register(gapp, 0, 0) {
		t.Fatal("register GTK application")
	}
	main := newAppWindow(group, nextID(), gapp, app, t.TempDir(), "")
	t.Cleanup(func() {
		for _, w := range windows {
			w.destroy()
		}
	})
	// Exercise the actual GtkAlertDialog response and its transient parent.
	answer := func(w *window, label string) {
		t.Helper()
		wait("alert", func() bool { return len(w.dialogs) == 1 })
		model := toplevels()
		var findButton func(uintptr) uintptr
		findButton = func(widget uintptr) uintptr {
			if gTypeNameFromInstance(widget) == "GtkButton" && buttonLabel(widget) == label {
				return widget
			}
			for c := gtkWidgetGetFirstChild(widget); c != 0; c = gtkWidgetGetNextSibling(c) {
				if b := findButton(c); b != 0 {
					return b
				}
			}
			return 0
		}
		for i := uint32(0); i < count(model); i++ {
			win := item(model, i)
			if parent(win) == w.win {
				if button := findButton(win); button != 0 {
					click(button, "clicked")
					gObjectUnref(win)
					wait("dialog response", func() bool { return len(w.dialogs) == 0 })
					return
				}
			}
			gObjectUnref(win)
		}
		t.Fatalf("no %q button over the requesting window", label)
	}
	return gtkWindowTest{main: main, lib: lib, parent: parent, wait: wait, answer: answer}
}

func TestGTKSecondaryWindows(t *testing.T) {
	f := newWindowFixture(t)
	test := newGTKWindowTest(t, f.App)
	main, wait, answer := test.main, test.wait, test.answer
	group, gapp := main.group, main.gapp
	var closeWindow func(win uintptr)
	var activate func(group uintptr, name string, target uintptr)
	var lookup func(group uintptr, name string) uintptr
	var windowGroup func(win uintptr) uintptr
	var alloc func(n uintptr) unsafe.Pointer
	var weakInit func(ref unsafe.Pointer, object uintptr)
	var weakGet func(ref unsafe.Pointer) uintptr
	var weakClear func(ref unsafe.Pointer)
	for _, sym := range []gtkSymbol{
		{&closeWindow, "gtk_window_close"}, {&activate, "g_action_group_activate_action"}, {&lookup, "g_action_map_lookup_action"},
		{&windowGroup, "gtk_window_get_group"},
		{&alloc, "g_malloc0"}, {&weakInit, "g_weak_ref_init"}, {&weakGet, "g_weak_ref_get"}, {&weakClear, "g_weak_ref_clear"},
	} {
		if err := bind(test.lib, sym.fn, sym.name); err != nil {
			t.Fatal(err)
		}
	}
	main.activate()
	wait("primary", main.controller.Started)
	open := func(w *window, route string) *window {
		t.Helper()
		activate(w.win, "menu", gVariantNewString(fmt.Sprintf("%d:window", w.menuGeneration)))
		child := windows[group.routes[route]]
		if child == nil {
			t.Fatalf("menu did not open %s", route)
		}
		wait(route, func() bool { return child.controller.Started() && gtkWidgetGetMapped(child.win) })
		return child
	}
	// An extra reference to an action, a controller or a pane keeps its
	// signal closures alive. Observe their disposal without retaining them.
	watch := func(w *window) func() {
		refs := map[string]unsafe.Pointer{}
		track := func(name string, object uintptr) {
			if object == 0 {
				t.Fatalf("missing %s", name)
			}
			ref := alloc(unsafe.Sizeof(uintptr(0)))
			weakInit(ref, object)
			refs[name] = ref
		}
		for _, name := range []string{"menu", "back", "run", "row-action"} {
			track(name, lookup(w.win, name))
		}
		track("window", w.win)
		track("content", w.main.box)
		track("drop", w.main.drop)
		track("uri-drop", w.main.uriDrop)
		return func() {
			for name, ref := range refs {
				if object := weakGet(ref); object != 0 {
					t.Errorf("%s survived close", name)
					gObjectUnref(object)
				}
				weakClear(ref)
				gFree(ref)
			}
		}
	}
	main.OpenWindow("/missing")
	answer(main, "OK")
	if len(windows) != 1 || len(group.routes) != 0 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatal("failed open retained a window, reservation or connection")
	}
	child := open(main, "/draft")
	if open(main, "/draft") != child || len(windows) != 2 || child.files == main.files || windowGroup(main.win) == windowGroup(child.win) {
		t.Fatal("window reuse or isolation failed")
	}
	if _, target := main.dropPane(child.main.drop, paneMain); target != nil || signalWindow(child.main.uriDrop) != child {
		t.Fatal("cross-window drop target")
	}
	if !child.handleKeyPressed('b', 0, gdkControlMask, paneMain) {
		t.Fatal("secondary shortcut was not handled")
	}
	info := open(child, "/info")
	closeWindow(info.win)
	wait("nested window close", func() bool { return len(windows) == 2 })
	activate(child.win, "run", gVariantNewString("sheet"))
	wait("secondary sheet", func() bool { return child.sheet != nil })
	if main.sheet != nil || !main.appMenu.Enabled || child.appMenu.Enabled || test.parent(child.sheet.win) != child.win {
		t.Fatal("sheet changed another window's menu or parent")
	}
	closeWindow(child.sheet.win)
	wait("sheet close", func() bool { return child.sheet == nil })
	gtkEditableSetText(main.main.form.fields[0].control, "primary")
	gtkEditableSetText(child.main.form.fields[0].control, "secondary")
	closeWindow(child.win)
	answer(child, "Keep Editing")
	if state, _ := child.controller.State(0); !state.Dirty || state.Values["body"] != "secondary" || len(main.dialogs) != 0 || child.closing {
		t.Fatal("Keep Editing changed the wrong window or lost the draft")
	}
	check := watch(child)
	closeWindow(child.win)
	answer(child, "Discard Changes")
	wait("secondary disconnect", func() bool { return windows[child.id] == nil })
	check()
	for range 5 {
		child = open(main, "/draft")
		check = watch(child)
		child.After(time.Hour, func() { t.Error("closed window timer fired") })
		closeWindow(child.win)
		wait("clean close", func() bool { return windows[child.id] == nil })
		check()
		if len(child.timers) != 0 || child.win != 0 || child.menuAction != 0 || len(group.routes) != 0 || len(f.rt.Inspect().Connections) != 1 {
			t.Fatal("window resources or connection survived close")
		}
	}
	if state, _ := main.controller.State(0); !state.Dirty || state.Values["body"] != "primary" || !main.appMenu.Enabled {
		t.Fatal("primary draft or menu changed")
	}
	child = open(main, "/draft")
	closeWindow(main.win)
	answer(main, "Discard Changes")
	wait("primary disconnect", func() bool { return windows[main.id] == nil })
	if f.stops != 0 || !gtkWidgetGetMapped(child.win) || len(f.rt.Inspect().Connections) != 1 {
		t.Fatal("primary stopped the app early")
	}
	post(func() { closeWindow(child.win) })
	if err := group.run(gapp); err != nil {
		t.Fatal(err)
	}
	if snapshot := f.rt.Inspect(); len(windows) != 0 || len(snapshot.Connections) != 0 || len(snapshot.Sessions) != 0 || f.starts != 1 || f.stops != 1 {
		t.Fatalf("last close: starts %d, stops %d, runtime %+v", f.starts, f.stops, snapshot)
	}
}
