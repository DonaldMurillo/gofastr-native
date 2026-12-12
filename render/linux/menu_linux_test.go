package linux

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

// Run on an isolated X11 display with GTK 4.12 or newer and xdotool.
// xdotool sends keys through GTK's capture, target and bubble phases.
func TestGTKMenuShortcuts(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_MENU_TEST") != "1" {
		t.Skip("set GOFASTR_GTK_MENU_TEST=1 on an isolated X11 display")
	}
	t.Setenv("GDK_BACKEND", "x11")
	t.Setenv("G_DEBUG", "fatal-criticals")
	t.Setenv("GTK_A11Y", "none")
	t.Setenv("GTK_IM_MODULE", "simple")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var (
		register     func(app, cancellable, err uintptr) bool
		iterate      func(context uintptr, block bool) bool
		removeKeys   func(widget, controller uintptr)
		closeWindow  func(window uintptr)
		emitPreedit  func(widget uintptr, signal, text string)
		textDelegate func(widget uintptr) uintptr
		setAutohide  func(popover uintptr, autohide bool)
		popup        func(popover uintptr)
		popdown      func(popover uintptr)
		isMapped     func(widget uintptr) bool
		menuModel    func(bar uintptr) uintptr
		menuLink     func(model uintptr, index int32, link string) uintptr
		menuValue    func(model uintptr, index int32, attribute string, expectedType uintptr) uintptr
		variantUnref func(variant uintptr)
		activate     func(group uintptr, name string, target uintptr)
	)
	for _, symbol := range []struct {
		fn   any
		name string
	}{
		{&register, "g_application_register"},
		{&iterate, "g_main_context_iteration"},
		{&removeKeys, "gtk_widget_remove_controller"},
		{&closeWindow, "gtk_window_close"},
		{&emitPreedit, "g_signal_emit_by_name"},
		{&textDelegate, "gtk_editable_get_delegate"},
		{&setAutohide, "gtk_popover_set_autohide"},
		{&popup, "gtk_popover_popup"},
		{&popdown, "gtk_popover_popdown"},
		{&isMapped, "gtk_widget_get_mapped"},
		{&menuModel, "gtk_popover_menu_bar_get_menu_model"},
		{&menuLink, "g_menu_model_get_item_link"},
		{&menuValue, "g_menu_model_get_item_attribute_value"},
		{&variantUnref, "g_variant_unref"},
		{&activate, "g_action_group_activate_action"},
	} {
		if err := bind(lib, symbol.fn, symbol.name); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(description string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !ready() && time.Now().Before(deadline) {
			if !iterate(0, false) {
				time.Sleep(time.Millisecond)
			}
		}
		if !ready() {
			t.Fatalf("timed out waiting for %s", description)
		}
	}

	activations, declared := 0, true
	app := gtkMenuTestApp(t, &activations, &declared)
	gapp := gtkApplicationNew(nil, 0)
	defer gObjectUnref(gapp)
	if !register(gapp, 0, 0) {
		t.Fatal("could not register GTK application")
	}
	handlersOnce.Do(makeHandlers)
	connect(gapp, "activate", onActivate, 0)
	w := &window{app: app, dir: t.TempDir(), gapp: gapp, wantTab: -1,
		timers: map[uintptr]uint32{}, afterRuns: map[uintptr]func(){}, dialogs: map[uintptr]func(int){}}
	w.controller = nativeframe.NewController(renderer, app, w, func(work func() func()) { work()() })
	w.register(t)
	defer func() {
		if w.win != 0 && w.menuBar != 0 {
			gtkWindowDestroy(w.win)
		}
		delete(windows, w.id)
		gApplicationRun(gapp, 0, 0)
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	w.activate()
	if !w.controller.Started() || !w.appMenu.visible() {
		t.Fatal("could not open a window with a populated menu")
	}

	{
		filterTarget := func() uintptr {
			t.Helper()
			submenu := menuLink(menuModel(w.menuBar), 0, "submenu")
			if submenu == 0 {
				t.Fatal("missing menu submenu")
			}
			defer gObjectUnref(submenu)
			target := menuValue(submenu, 0, "target", 0)
			if target == 0 {
				t.Fatal("missing filter target")
			}
			return target
		}
		checkTarget := func(label string, target uintptr, want int) {
			t.Helper()
			before := activations
			activate(w.win, "menu", target)
			if got := activations - before; got != want {
				t.Errorf("%s ran the action %d times, want %d", label, got, want)
			}
		}

		retired := filterTarget()
		defer variantUnref(retired)
		checkTarget("original target", retired, 1)
		w.controller.OpenRow(w.main.shown.Level, 0)
		if w.frame.Panes[0].Heading != "Replacement Screen" {
			t.Fatal("could not open the replacement screen")
		}
		checkTarget("retired target on replacement screen", retired, 0)
		replacement := filterTarget()
		defer variantUnref(replacement)
		checkTarget("replacement target", replacement, 1)
		w.controller.Back()
		if w.frame.Panes[0].Heading != "Shortcut Test" {
			t.Fatal("could not return to the original screen")
		}
		checkTarget("retired target after returning", retired, 0)
		rebuilt := filterTarget()
		defer variantUnref(rebuilt)
		checkTarget("rebuilt target", rebuilt, 1)
	}

	// F12 marks the end of each input sequence after the shortcut has propagated.
	var marker bool
	onMarker := purego.NewCallback(func(controller, keyval, keycode, state, data uintptr) uintptr {
		if keyval == uintptr(gdkKeyF12) {
			marker = true
		}
		return 0
	})
	press := func(owner uintptr, title, chord string) {
		t.Helper()
		waitFor("mapped "+title, func() bool { return isMapped(owner) })
		controller := gtkEventControllerKeyNew()
		gtkEventControllerSetPropagationPhase(controller, phaseCapture)
		connect(controller, "key-pressed", onMarker, 0)
		gtkWidgetAddController(owner, controller)
		defer removeKeys(owner, controller)
		marker = false
		out, err := exec.Command("xdotool", "search", "--onlyvisible", "--name", "^"+title+"$", "windowfocus", "key", chord, "F12").CombinedOutput()
		if err != nil {
			t.Fatalf("send %s to %s: %v (%s)", chord, title, err, out)
		}
		waitFor("keyboard input", func() bool { return marker })
	}
	check := func(label string, owner uintptr, title, chord string, p *pane, wantAction, wantSearchFocus bool) {
		t.Helper()
		before := activations
		press(owner, title, chord)
		want := 0
		if wantAction {
			want = 1
		}
		if got := activations - before; got != want {
			t.Errorf("%s ran the action %d times, want %d", label, got, want)
		}
		if got := inside(gtkWindowGetFocus(owner), p.list.search); got != wantSearchFocus {
			t.Errorf("%s search focus = %t, want %t", label, got, wantSearchFocus)
		}
	}

	gtkWidgetGrabFocus(w.main.list.view)
	check("claimed Ctrl+F in main", w.win, "Shortcut Test", "ctrl+f", w.main, true, false)

	gtkWidgetGrabFocus(w.main.list.search)
	text := textDelegate(w.main.list.search)
	// Emit the signal a GtkText input method uses to report preedit.
	emitPreedit(text, "preedit-changed", "x")
	check("shortcut during preedit", w.win, "Shortcut Test", "ctrl+b", w.main, false, true)
	emitPreedit(text, "preedit-changed", "")
	check("shortcut after preedit", w.win, "Shortcut Test", "ctrl+b", w.main, true, true)

	anchor := gtkMenuButtonNew()
	gtkBoxAppend(w.main.box, anchor)
	popover := gtkPopoverNew()
	gtkPopoverSetChild(popover, gtkLabelNew("Popup"))
	setAutohide(popover, false)
	gtkMenuButtonSetPopover(anchor, popover)
	popup(popover)
	waitFor("mapped popover", func() bool { return isMapped(popover) })
	gtkWidgetGrabFocus(w.main.list.view)
	check("shortcut with an open popover", w.win, "Shortcut Test", "ctrl+b", w.main, false, false)
	popdown(popover)
	waitFor("unmapped popover", func() bool { return !isMapped(popover) })
	check("shortcut after popover closes", w.win, "Shortcut Test", "ctrl+b", w.main, true, false)

	for _, claimed := range []bool{true, false} {
		declared = claimed
		w.controller.Action(0, "sheet")
		if w.sheet == nil || w.sheet.pane.list == nil {
			t.Fatal("could not open a searchable sheet")
		}
		gtkWidgetGrabFocus(w.sheet.pane.list.view)
		label := "unclaimed Ctrl+F in sheet"
		if claimed {
			label = "claimed Ctrl+F in sheet"
		}
		check(label, w.sheet.win, "Search Sheet", "ctrl+f", w.sheet.pane, claimed, !claimed)
		w.controller.CloseSheet()
	}

	if !w.appMenu.visible() {
		t.Fatal("menu disappeared before closing the window")
	}
	closeWindow(w.win)
	waitFor("window teardown", func() bool { return w.menuBar == 0 })
}

func gtkMenuTestApp(t *testing.T, activations *int, declared *bool) App {
	t.Helper()
	run := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		(*activations)++
		return nativeui.Result{}, nil
	}
	route := func(path, title string) nativeui.Route {
		return nativeui.Route{
			Path: path,
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				destination := "/"
				if path == "/" {
					destination = "/replacement"
				}
				screen := nativeui.Screen{
					Title: title,
					List: &nativeui.List{
						SearchKey: "search", SearchPlaceholder: "Search rows",
						Rows: []nativeui.Row{{ID: "one", Title: "One", Destination: destination}},
					},
				}
				if *declared {
					screen.Actions = []nativeui.Action{
						{ID: "filter", Label: "Filter", Shortcut: "Ctrl+F"},
						{ID: "bookmark", Label: "Bookmark", Shortcut: "Ctrl+B"},
					}
					screen.AppMenu = []nativeui.MenuGroup{{Label: "List", Entries: []nativeui.MenuEntry{{ActionID: "filter", Label: "Filter"}}}}
				}
				if path == "/" {
					screen.Actions = append(screen.Actions, nativeui.Action{ID: "sheet", Label: "Open sheet"})
				}
				return screen, nil
			},
			Actions: map[string]nativeui.Handle{
				"filter":   run,
				"bookmark": run,
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
		}
	}
	app, err := nativeui.New("/", route("/", "Shortcut Test"), route("/sheet", "Search Sheet"), route("/replacement", "Replacement Screen"))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return App{
		Name: "Shortcut Test", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
}
