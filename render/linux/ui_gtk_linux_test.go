package linux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
	"github.com/godbus/dbus/v5"
)

type gtkCollectionSurface struct {
	*window
	t *testing.T
}

func (s gtkCollectionSurface) Alert(message string) { s.t.Fatal(message) }

func TestGTKCollectionKeyboard(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated X11 display; set GOFASTR_GTK_TEST=1")
	}
	xdotool, err := exec.LookPath("xdotool")
	mustErr(t, err)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mustErr(t, loadGTK())
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	mustErr(t, err)
	defer purego.Dlclose(lib)
	var register func(app, cancellable, failure uintptr) bool
	var iterate func(context uintptr, block bool) bool
	var surface func(native uintptr) uintptr
	var xid func(surface uintptr) uintptr
	var sidebarStack func(sidebar uintptr) uintptr
	purego.RegisterLibFunc(&register, lib, "g_application_register")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&surface, lib, "gtk_native_get_surface")
	purego.RegisterLibFunc(&xid, lib, "gdk_x11_surface_get_xid")
	purego.RegisterLibFunc(&sidebarStack, lib, "gtk_stack_sidebar_get_stack")
	var reversed, emptyGrid bool
	columns := 2
	tabs := []nativeui.Tab{{ID: "grid", Label: "Grid", Route: "/grid"}, {ID: "table", Label: "Table", Route: "/"}}
	ui, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Tabs: tabs, ActiveTab: "table", Table: &nativeui.Table{
				Columns:   []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}},
				Rows:      []nativeui.TableRow{{ID: "alpha", Cells: []string{"Alpha"}}, {ID: "beta", Cells: []string{"Beta"}, Destination: "/detail"}},
				Order:     nativeui.TableOrder{Column: "name"},
				Selection: &nativeui.Selection{Key: "selected"},
			}}, nil
		}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Beta detail."}, nil
		}},
		nativeui.Route{Path: "/grid", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{{ID: "alpha", Title: "Alpha"}, {ID: "beta", Title: "Beta", Destination: "/detail"}}
			if emptyGrid {
				rows = nil
			} else if reversed {
				slices.Reverse(rows)
			}
			return nativeui.Screen{Title: "Grid", Tabs: tabs, ActiveTab: "grid", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}, {ID: "resize", Label: "Resize"}, {ID: "clear", Label: "Clear"}}, List: &nativeui.List{
				SearchKey: "q", Grid: &nativeui.GridLayout{Columns: columns}, Rows: rows,
				Selection: &nativeui.Selection{Key: "chosen", Maximum: 1},
			}}, nil
		}, Actions: map[string]nativeui.Handle{"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			reversed = !reversed
			return nativeui.Result{}, nil
		}, "resize": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			columns = 3
			return nativeui.Result{}, nil
		}, "clear": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			emptyGrid = true
			return nativeui.Result{}, nil
		}}},
	)
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	app := App{Name: "Collections", Root: func() string { return "/" },
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	w := &window{app: app, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0)}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	mustErrIf(t, !register(w.gapp, 0, 0), "could not register the GTK application")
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
	p := w.main
	if w.main.table == nil {
		t.Fatalf("expected the table, got %+v", w.main.shown)
	}
	windowID := strconv.FormatUint(uint64(xid(surface(w.win))), 10)
	press := func(key string, changed func() bool) bool {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if output, err := exec.CommandContext(ctx, xdotool, "windowfocus", "--sync", windowID, "key", key).CombinedOutput(); err != nil {
			t.Fatalf("send %s: %v\n%s", key, err, output)
		}
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			for iterate(0, false) {
			}
			if changed() {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return false
	}
	focus := func(widget uintptr) {
		t.Helper()
		mustErrIf(t, !gtkWidgetGrabFocus(widget), "GTK refused focus on the test control")
	}
	checkFocus := func(widget uintptr, action string) {
		t.Helper()
		mustErrLogIf(t, !inside(gtkWindowGetFocus(w.win), widget), "%s lost focus on the expected control", action)
	}
	table := p.table
	focus(table.rowWidgets[1])
	mustErrIf(t, !press("space", func() bool { return p.shown.Table.Selected == 1 }), "Space did not select the focused table row")
	checkFocus(table.rowWidgets[1], "Selecting Beta")
	focus(table.rowWidgets[1])
	w.controller.SortTable(p.shown.Level, p.shown.Key, "name")
	checkFocus(table.rowWidgets[0], "Sorting Beta to a new position")
	for open := range table.openButtons {
		focus(open)
	}
	w.controller.SortTable(p.shown.Level, p.shown.Key, "name")
	for open := range table.openButtons {
		checkFocus(open, "Sorting with Beta's Open button focused")
	}
	for _, enter := range []string{"Return", "KP_Enter"} {
		focus(p.table.rowWidgets[1])
		mustErrIf(t, !press(enter, func() bool { return p.shown.Route == "/detail" }), "%s on the selected table row did not open its detail", enter)
		mustErrIf(t, gtkWidgetGetVisible(w.sidebar) || !inside(p.box, w.pages[noTab]), "detail did not replace the tabs with a single page")
		w.controller.Back()
		mustErrIf(t, p.table == nil || !gtkWidgetGetVisible(w.sidebar) || sidebarStack(w.sidebar) != w.stack ||
			gtkStackGetVisibleChildName(w.stack) != "table" || !inside(p.box, w.pages["table"]),
			"Back did not restore the table tab and its sidebar")
		checkFocus(p.table.rowWidgets[1], "Returning to Beta")
	}
	gtkStackSetVisibleChildName(w.stack, "grid")
	grid := p.grid
	mustErrIf(t, grid == nil || grid.search == 0, "expected a searchable grid")
	focus(grid.tileWidgets[1])
	mustErrIf(t, !press("space", func() bool { return p.shown.Grid.Tiles[1].Chosen }), "Space did not select the focused grid tile")
	checkFocus(grid.tileWidgets[1], "Selecting Beta in a searchable grid")
	focus(grid.tileWidgets[0])
	mustErrIf(t, !press("space", func() bool { return w.shown.Status == "You can select up to 1 items." }), "Space did not reach the grid selection limit")
	if tiles := p.shown.Grid.Tiles; tiles[0].Chosen || !tiles[1].Chosen {
		t.Errorf("the controller did not keep Beta as the only selection: %+v", tiles)
	}
	mustErrLogIf(t, gtkToggleButtonGetActive(grid.tileWidgets[0]) || !gtkToggleButtonGetActive(grid.tileWidgets[1]),
		"the GTK toggles did not keep Beta as the only selection after rejecting Alpha")
	checkFocus(grid.tileWidgets[0], "Rejecting Alpha")
	focus(grid.tileWidgets[1])
	w.controller.Action(p.shown.Level, "refresh")
	mustErrIf(t, grid.tiles[0].ID != "beta" || !grid.tiles[0].Chosen, "refresh did not move the selected grid tile")
	checkFocus(grid.tileWidgets[0], "Refreshing Beta to a new position")
	for open := range grid.openButtons {
		focus(open)
	}
	w.controller.Action(p.shown.Level, "refresh")
	for open := range grid.openButtons {
		checkFocus(open, "Refreshing with Beta's Open button focused")
	}
	for open := range grid.openButtons {
		focus(open)
	}
	w.controller.Action(p.shown.Level, "resize")
	mustErrIf(t, p.grid == grid || p.shown.Grid.MaxColumns != 3 || len(p.grid.openButtons) != 1, "changing the column count did not rebuild the grid with Beta's Open button")
	grid = p.grid
	for open := range grid.openButtons {
		checkFocus(open, "Changing columns with Beta's Open button focused")
	}
	focus(grid.search)
	w.controller.Action(p.shown.Level, "refresh")
	checkFocus(grid.search, "Refreshing with grid search focused")
	oldFocus := grid.tileWidgets[0]
	focus(oldFocus)
	isAncestor := gtkWidgetIsAncestor
	defer func() { gtkWidgetIsAncestor = isAncestor }()
	gtkWidgetIsAncestor = func(widget, ancestor uintptr) bool {
		if widget == oldFocus && ancestor == grid.search && gtkWidgetGetFirstChild(grid.flow) == 0 {
			t.Error("clearing the grid queried the old focus after removing its tile")
			return false
		}
		return isAncestor(widget, ancestor)
	}
	w.controller.Action(p.shown.Level, "clear")
	mustErrIf(t, p.grid != grid || len(grid.tiles) != 0, "clearing the focused tile did not update the grid in place")
}

func TestGTKList(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("GTK unavailable: %v", err)
	}
	defer purego.Dlclose(lib)
	var gtkInitCheck func() bool
	var gtkMinorVersion func() uint32
	var gtkWindowNew func() uintptr
	var gtkSelectRange func(uintptr, uint32, uint32, bool) bool
	var gListModelGetNItems func(uintptr) uint32
	var iterateMainContext func(uintptr, bool) bool
	var gtkGetHeaderFactory func(uintptr) uintptr
	var gtkGetSection func(uintptr, uint32, *uint32, *uint32)
	purego.RegisterLibFunc(&gtkMinorVersion, lib, "gtk_get_minor_version")
	if gtkMinorVersion() < minimumMinor {
		t.Skipf("GTK 4.%d or newer required", minimumMinor)
	}
	mustErr(t, loadGTK())
	purego.RegisterLibFunc(&gtkInitCheck, lib, "gtk_init_check")
	if !gtkInitCheck() {
		t.Skip("GTK display unavailable")
	}
	purego.RegisterLibFunc(&gtkWindowNew, lib, "gtk_window_new")
	purego.RegisterLibFunc(&gtkSelectRange, lib, "gtk_selection_model_select_range")
	purego.RegisterLibFunc(&gListModelGetNItems, lib, "g_list_model_get_n_items")
	purego.RegisterLibFunc(&iterateMainContext, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&gtkGetHeaderFactory, lib, "gtk_list_view_get_header_factory")
	purego.RegisterLibFunc(&gtkGetSection, lib, "gtk_section_model_get_section")
	handlersOnce.Do(makeHandlers)
	build := func(t *testing.T, c content) *window {
		w := &window{win: gtkWindowNew(), main: &pane{box: gtkBoxNew(orientationVertical, 0), shown: c}}
		w.register(t)
		t.Cleanup(func() {
			gtkWindowDestroy(w.win)
			delete(windows, w.id)
		})
		gtkWindowSetChild(w.win, w.main.box)
		w.buildList(w.main, c)
		return w
	}
	t.Run("Shift range across sections", func(t *testing.T) {
		controller, _, _ := galleryController(t)
		controller.OpenTab(1)
		lists := mapFrame(controller.Frame(false)).Content
		pos := itemPositionForRowID(lists.Items, "sections")
		mustErrIf(t, pos < 0, "Gallery sections row missing")
		controller.OpenRow(lists.Level, lists.Items[pos].RowIndex)
		mustErrIf(t, !controller.Select(mapFrame(controller.Frame(false)).Content.Level, []int{1, 2}), "could not set the initial selection")
		c := mapFrame(controller.Frame(false)).Content
		w := build(t, c)
		w.controller = controller
		l := w.main.list
		first := itemPositionForRowID(l.items, "agenda")
		last := itemPositionForRowID(l.items, "venue")
		mustErrIf(t, first < 0 || last <= first, "range endpoints = %d, %d", first, last)
		mustErrIf(t, !gtkSelectRange(l.selection, uint32(first), uint32(last-first+1), true), "GTK refused range selection")
		for i := 0; l.reporting && i < 100; i++ {
			iterateMainContext(0, false)
		}
		mustErrLogIf(t, l.reporting, "GTK selection report did not finish")
		var selected []int
		for pos := range gListModelGetNItems(l.selection) {
			if gtkSelectionModelIsSelected(l.selection, pos) {
				selected = append(selected, int(pos))
			}
		}
		mustErrLogIf(t, !slices.Equal(selected, []int{first, last}), "GTK model selected %v, want row positions [%d %d]", selected, first, last)
		if count := gListModelGetNItems(l.selection); count != uint32(len(c.Rows)) {
			t.Errorf("GTK model has %d items for %d rows", count, len(c.Rows))
		}
		mustErrLogIf(t, gtkGetHeaderFactory(l.view) == 0, "GTK list view has no header factory")
		var start, end uint32
		gtkGetSection(l.selection, uint32(first), &start, &end)
		mustErrLogIf(t, start != 0 || end != uint32(last), "first GTK section = [%d, %d), want [0, %d)", start, end, last)
		gtkGetSection(l.selection, uint32(last), &start, &end)
		if start != uint32(last) || end != uint32(last+1) {
			t.Errorf("second GTK section = [%d, %d), want [%d, %d)", start, end, last, last+1)
		}
	})
	t.Run("move focus across refreshes", func(t *testing.T) {
		frame := func(ids ...string) content {
			c := content{List: true, Reorder: true, Search: &search{Placeholder: "Search"}}
			for i, id := range ids {
				c.Rows = append(c.Rows, row{Title: id, Enabled: true})
				c.Items = append(c.Items, listItem{RowIndex: i, RowID: id, Title: id, Enabled: true})
			}
			return c
		}
		w := build(t, frame("a", "b", "c"))
		l := w.main.list
		gtkWindowPresent(w.win)
		mustErrIf(t, gtkWidgetGetFrameClock(l.view) == 0, "list view has no frame clock")
		t.Cleanup(w.runPainted)
		getFocus, isAncestor, splice, scroll := gtkWindowGetFocus, gtkWidgetIsAncestor, gtkStringListSplice, gtkListViewScrollTo
		defer func() {
			gtkWindowGetFocus, gtkWidgetIsAncestor, gtkStringListSplice, gtkListViewScrollTo = getFocus, isAncestor, splice, scroll
		}()
		// Treat the borrowed focus as invalid once the splice can recycle its widget.
		const oldFocus = 1
		spliced := false
		gtkWindowGetFocus = func(owner uintptr) uintptr {
			if spliced {
				return getFocus(owner)
			}
			return oldFocus
		}
		gtkWidgetIsAncestor = func(widget, ancestor uintptr) bool {
			if widget != oldFocus {
				return isAncestor(widget, ancestor)
			}
			mustErrLogIf(t, spliced, "used the borrowed focus widget after the splice")
			return ancestor == l.view || ancestor == w.main.box
		}
		gtkStringListSplice = func(model uintptr, position, removed uint32, additions uintptr) {
			spliced = true
			splice(model, position, removed, additions)
		}
		type scrollCall struct{ position, flags uint32 }
		var calls []scrollCall
		gtkListViewScrollTo = func(view uintptr, position, flags uint32, info uintptr) {
			calls = append(calls, scrollCall{position, flags})
		}
		l.focusRowID = "b"
		w.updateList(w.main, frame("b", "a", "c"), w.win)
		w.updateList(w.main, frame("a", "c", "b"), w.win)
		w.runPainted()
		if want := []scrollCall{{0, listScrollFocus}, {2, listScrollNone}}; !slices.Equal(calls, want) {
			t.Errorf("scroll calls = %+v, want %+v", calls, want)
		}
	})
}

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
	mustErr(t, loadGTK())
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	mustErr(t, err)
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
		mustErr(t, bind(lib, symbol.fn, symbol.name))
	}
	waitFor := func(description string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !ready() && time.Now().Before(deadline) {
			if !iterate(0, false) {
				time.Sleep(time.Millisecond)
			}
		}
		mustErrIf(t, !ready(), "timed out waiting for %s", description)
	}
	activations, declared := 0, true
	app := gtkMenuTestApp(t, &activations, &declared)
	gapp := gtkApplicationNew(nil, 0)
	defer gObjectUnref(gapp)
	mustErrIf(t, !register(gapp, 0, 0), "could not register GTK application")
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
	mustErrIf(t, !w.controller.Started() || !w.appMenu.visible(), "could not open a window with a populated menu")
	{
		filterTarget := func() uintptr {
			t.Helper()
			submenu := menuLink(menuModel(w.menuBar), 0, "submenu")
			mustErrIf(t, submenu == 0, "missing menu submenu")
			defer gObjectUnref(submenu)
			target := menuValue(submenu, 0, "target", 0)
			mustErrIf(t, target == 0, "missing filter target")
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
		mustErrIf(t, w.frame.Panes[0].Heading != "Replacement Screen", "could not open the replacement screen")
		checkTarget("retired target on replacement screen", retired, 0)
		replacement := filterTarget()
		defer variantUnref(replacement)
		checkTarget("replacement target", replacement, 1)
		w.controller.Back()
		mustErrIf(t, w.frame.Panes[0].Heading != "Shortcut Test", "could not return to the original screen")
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
		mustErrIf(t, err != nil, "send %s to %s: %v (%s)", chord, title, err, out)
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
		mustErrIf(t, w.sheet == nil || w.sheet.pane.list == nil, "could not open a searchable sheet")
		gtkWidgetGrabFocus(w.sheet.pane.list.view)
		label := "unclaimed Ctrl+F in sheet"
		if claimed {
			label = "claimed Ctrl+F in sheet"
		}
		check(label, w.sheet.win, "Search Sheet", "ctrl+f", w.sheet.pane, claimed, !claimed)
		w.controller.CloseSheet()
	}
	mustErrIf(t, !w.appMenu.visible(), "menu disappeared before closing the window")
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
					List:  &nativeui.List{SearchKey: "search", SearchPlaceholder: "Search rows", Rows: []nativeui.Row{{ID: "one", Title: "One", Destination: destination}}},
				}
				if *declared {
					screen.Actions = []nativeui.Action{{ID: "filter", Label: "Filter", Shortcut: "Ctrl+F"}, {ID: "bookmark", Label: "Bookmark", Shortcut: "Ctrl+B"}}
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
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	return App{
		Name: "Shortcut Test", Start: func(string) error { return nil }, Stop: func() error { return nil }, Root: app.Root,
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
}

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
	mustErr(t, loadGTK())
	handlersOnce.Do(makeHandlers)
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW)
	mustErr(t, err)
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
		mustErr(t, bind(lib, sym.fn, sym.name))
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ready() {
			mustErrIf(t, time.Now().After(deadline), "timed out waiting for %s", what)
			if !iterate(0, false) {
				time.Sleep(time.Millisecond)
			}
		}
	}
	group := &application{}
	gapp := gtkApplicationNew(cString(app.ID), 0)
	t.Cleanup(func() { gObjectUnref(gapp) })
	connect(gapp, "activate", onActivate, 0)
	mustErrIf(t, !register(gapp, 0, 0), "register GTK application")
	main := newAppWindow(group, nextID(), gapp, app, t.TempDir(), "")
	t.Cleanup(func() {
		for _, w := range windows {
			w.destroy()
		}
	})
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
		mustErr(t, bind(test.lib, sym.fn, sym.name))
	}
	main.activate()
	wait("primary", main.controller.Started)
	open := func(w *window, route string) *window {
		t.Helper()
		activate(w.win, "menu", gVariantNewString(fmt.Sprintf("%d:window", w.menuGeneration)))
		child := windows[group.routes[route]]
		mustErrIf(t, child == nil, "menu did not open %s", route)
		wait(route, func() bool { return child.controller.Started() && gtkWidgetGetMapped(child.win) })
		return child
	}
	watch := func(w *window) func() {
		refs := map[string]unsafe.Pointer{}
		track := func(name string, object uintptr) {
			mustErrIf(t, object == 0, "missing %s", name)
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
	mustErrIf(t, len(windows) != 1 || len(group.routes) != 0 || len(f.rt.Inspect().Connections) != 1, "failed open retained a window, reservation or connection")
	child := open(main, "/draft")
	mustErrIf(t, open(main, "/draft") != child || len(windows) != 2 || child.files == main.files || windowGroup(main.win) == windowGroup(child.win),
		"window reuse or isolation failed")
	if _, target := main.dropPane(child.main.drop, paneMain); target != nil || signalWindow(child.main.uriDrop) != child {
		t.Fatal("cross-window drop target")
	}
	mustErrIf(t, !child.handleKeyPressed('b', 0, gdkControlMask, paneMain), "secondary shortcut was not handled")
	info := open(child, "/info")
	closeWindow(info.win)
	wait("nested window close", func() bool { return len(windows) == 2 })
	activate(child.win, "run", gVariantNewString("sheet"))
	wait("secondary sheet", func() bool { return child.sheet != nil })
	mustErrIf(t, main.sheet != nil || !main.appMenu.Enabled || child.appMenu.Enabled || test.parent(child.sheet.win) != child.win, "sheet changed another window's menu or parent")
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
		mustErrIf(t, len(child.timers) != 0 || child.win != 0 || child.menuAction != 0 || len(group.routes) != 0 || len(f.rt.Inspect().Connections) != 1,
			"window resources or connection survived close")
	}
	if state, _ := main.controller.State(0); !state.Dirty || state.Values["body"] != "primary" || !main.appMenu.Enabled {
		t.Fatal("primary draft or menu changed")
	}
	child = open(main, "/draft")
	closeWindow(main.win)
	answer(main, "Discard Changes")
	wait("primary disconnect", func() bool { return windows[main.id] == nil })
	mustErrIf(t, f.stops != 0 || !gtkWidgetGetMapped(child.win) || len(f.rt.Inspect().Connections) != 1, "primary stopped the app early")
	post(func() { closeWindow(child.win) })
	mustErr(t, group.run(gapp))
	if snapshot := f.rt.Inspect(); len(windows) != 0 || len(snapshot.Connections) != 0 || len(snapshot.Sessions) != 0 || f.starts != 1 || f.stops != 1 {
		t.Fatalf("last close: starts %d, stops %d, runtime %+v", f.starts, f.stops, snapshot)
	}
}

type gtkAccessibleRef struct {
	Bus  string
	Path dbus.ObjectPath
}

func TestGTKSecureField(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated GTK display and AT-SPI bus")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mustErr(t, loadGTK())
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_LOCAL)
	mustErr(t, err)
	defer purego.Dlclose(lib)
	var init func() bool
	var iterate func(uintptr, bool) bool
	var newWindow func() uintptr
	var delegate func(uintptr) uintptr
	var selectRegion func(uintptr, int32, int32)
	var insertText func(uintptr, string, int32, *int32)
	var deleteText func(uintptr, int32, int32)
	var activateAction func(uintptr, string, uintptr) bool
	var getClipboard func(uintptr) uintptr
	var setClipboard func(uintptr, string)
	var getClipboardContent func(uintptr) uintptr
	purego.RegisterLibFunc(&init, lib, "gtk_init_check")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&newWindow, lib, "gtk_window_new")
	purego.RegisterLibFunc(&delegate, lib, "gtk_editable_get_delegate")
	purego.RegisterLibFunc(&selectRegion, lib, "gtk_editable_select_region")
	purego.RegisterLibFunc(&insertText, lib, "gtk_editable_insert_text")
	purego.RegisterLibFunc(&deleteText, lib, "gtk_editable_delete_text")
	purego.RegisterLibFunc(&activateAction, lib, "gtk_widget_activate_action_variant")
	purego.RegisterLibFunc(&getClipboard, lib, "gtk_widget_get_clipboard")
	purego.RegisterLibFunc(&setClipboard, lib, "gdk_clipboard_set_text")
	purego.RegisterLibFunc(&getClipboardContent, lib, "gdk_clipboard_get_content")
	mustErrIf(t, !init(), "GTK could not open the test display")
	handlersOnce.Do(makeHandlers)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := dbus.ConnectSessionBus()
	mustErr(t, err)
	defer session.Close()
	var address string
	mustErr(t, session.Object("org.a11y.Bus", "/org/a11y/bus").CallWithContext(ctx, "org.a11y.Bus.GetAddress", 0).Store(&address))
	bus, err := dbus.Connect(address)
	mustErr(t, err)
	defer bus.Close()
	const accessible = "org.a11y.atspi.Accessible"
	const text = "org.a11y.atspi.Text"
	const textChanged = "org.a11y.atspi.Event.Object.TextChanged"
	events := make(chan *dbus.Signal, 32)
	bus.Signal(events)
	mustErr(t, bus.AddMatchSignal(dbus.WithMatchInterface("org.a11y.atspi.Event.Object"), dbus.WithMatchMember("TextChanged")))
	registry := bus.Object("org.a11y.atspi.Registry", "/org/a11y/atspi/registry")
	mustErr(t, registry.CallWithContext(ctx, "org.a11y.atspi.Registry.RegisterEvent", 0, "object:text-changed").Err)
	defer func() {
		_ = registry.Call("org.a11y.atspi.Registry.DeregisterEvent", 0, "object:text-changed").Err
	}()
	p := &pane{form: &formWidgets{}}
	w := &window{main: p, controller: &nativeframe.Controller{}, win: newWindow()}
	w.register(t)
	defer func() {
		w.clearSecureFields(p)
		gtkWindowDestroy(w.win)
		delete(windows, w.id)
	}()
	const fieldName = "Secure field fixture"
	f := w.newField(p, field{Key: "secret", Kind: nativeui.FieldSecureText, Label: fieldName, Full: true})
	p.form.fields = []*fieldWidget{f}
	gtkWindowSetChild(w.win, f.outer)
	gtkWindowPresent(w.win)
	editor := delegate(f.control)
	call := func(peer dbus.BusObject, method string, args ...any) *dbus.Call {
		done := make(chan *dbus.Call, 1)
		go func() { done <- peer.CallWithContext(ctx, method, 0, args...) }()
		for {
			select {
			case result := <-done:
				return result
			case <-ctx.Done():
				t.Fatalf("AT-SPI call %s timed out", method)
			default:
				iterate(0, false)
				time.Sleep(time.Millisecond)
			}
		}
	}
	var find func(gtkAccessibleRef) gtkAccessibleRef
	find = func(ref gtkAccessibleRef) gtkAccessibleRef {
		obj := bus.Object(ref.Bus, ref.Path)
		var name dbus.Variant
		if err := call(obj, "org.freedesktop.DBus.Properties.Get", accessible, "Name").Store(&name); err == nil && name.Value() == fieldName {
			return ref
		}
		var children []gtkAccessibleRef
		mustErr(t, call(obj, accessible+".GetChildren").Store(&children))
		for _, child := range children {
			if got := find(child); got.Bus != "" {
				return got
			}
		}
		return gtkAccessibleRef{}
	}
	root := gtkAccessibleRef{"org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root"}
	var ref gtkAccessibleRef
	for ref.Bus == "" {
		ref = find(root)
	}
	peer := bus.Object(ref.Bus, ref.Path)
	assertPrivate := func(state, secret string) {
		t.Helper()
		length := utf8.RuneCountInString(secret)
		var contents string
		mustErr(t, call(peer, text+".GetText", int32(0), int32(length)).Store(&contents))
		mustErrLogIf(t, strings.ContainsAny(contents, secret) || utf8.RuneCountInString(contents) != length, "%s AT-SPI text = %q", state, contents)
		var first int32
		mustErr(t, call(peer, text+".GetCharacterAtOffset", int32(0)).Store(&first))
		mustErrLogIf(t, strings.ContainsRune(secret, rune(first)), "%s AT-SPI exposed the first character", state)
		const passwordTextRole = 40 // ATSPI_ROLE_PASSWORD_TEXT
		var role uint32
		if err := call(peer, accessible+".GetRole").Store(&role); err != nil || role != passwordTextRole {
			t.Errorf("%s AT-SPI role = %d, want password text role %d, error = %v", state, role, passwordTextRole, err)
		}
		clipboard := getClipboard(f.control)
		setClipboard(clipboard, "clipboard fixture")
		before := getClipboardContent(clipboard)
		selectRegion(editor, 0, -1)
		for _, action := range []string{"clipboard.copy", "clipboard.cut"} {
			activateAction(editor, action, 0)
			mustErrLogIf(t, getClipboardContent(clipboard) != before || w.read(f) != secret, "%s %s changed the clipboard or field value", state, action)
		}
	}
	const secret = "λ界9"
	var position int32
	insertText(editor, secret, -1, &position)
	if got := w.read(f); got != secret || position != 3 {
		t.Fatalf("insert read %q at %d, want %q at 3", got, position, secret)
	}
	assertPrivate("masked", secret)
	gtkToggleButtonSetActive(f.reveal, true)
	mustErrIf(t, !f.secure.visible(), "show toggle did not reveal the field")
	assertPrivate("revealed", secret)
	deleteText(editor, 1, 2)
	mustErrLogIf(t, f.secure.visible(), "editing did not re-mask the field")
	position = 1
	insertText(editor, "ç", -1, &position)
	if got := w.read(f); got != "λç9" || position != 2 {
		t.Errorf("replacement read %q at %d, want %q at 2", got, position, "λç9")
	}
	assertPrivate("edited", "λç9")
	seen := map[string]int{}
	for seen["insert"] < 2 || seen["delete"] < 1 {
		select {
		case event := <-events:
			if event.Path != ref.Path || event.Name != textChanged {
				continue
			}
			if strings.ContainsAny(fmt.Sprint(event.Body[3]), "λ界9ç") {
				t.Errorf("AT-SPI text event contained plaintext: %v", event.Body)
			}
			seen[event.Body[0].(string)]++
		case <-ctx.Done():
			t.Fatalf("AT-SPI text events received: %v", seen)
		}
	}
	mustErrLogIf(t, !w.focusForm(p, f.spec.Key) || w.focusedField(p, gtkWindowGetFocus(w.win)) != f.spec.Key, "password entry did not accept form focus")
	gtkToggleButtonSetActive(f.reveal, true)
	w.reconciling = true
	w.write(f, "新版")
	w.reconciling = false
	mustErrLogIf(t, f.secure.visible() || w.read(f) != "新版", "reset did not store the new value and re-mask the field")
	assertPrivate("reset", "新版")
	gtkToggleButtonSetActive(f.reveal, true)
	w.clearSecureFields(p)
	mustErrLogIf(t, w.read(f) != "" || gtkEditableGetText(f.control) != "" || f.secure.visible(), "clearing the form left secure field data behind")
}
