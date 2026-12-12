package linux

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

// gtkCollectionSurface reports unexpected controller alerts as test failures.
type gtkCollectionSurface struct {
	*window
	t *testing.T
}

func (s gtkCollectionSurface) Alert(message string) {
	s.t.Fatal(message)
}

// Run on an isolated X11 display with GTK 4.12 or newer and xdotool:
//
//	xvfb-run -a dbus-run-session -- env GOWORK=off GDK_BACKEND=x11 GTK_A11Y=none G_DEBUG=fatal-criticals GOFASTR_GTK_TEST=1 go test ./render/linux -run '^TestGTKCollectionKeyboard$'
func TestGTKCollectionKeyboard(t *testing.T) {
	if os.Getenv("GOFASTR_GTK_TEST") != "1" {
		t.Skip("requires an isolated X11 display; set GOFASTR_GTK_TEST=1")
	}
	xdotool, err := exec.LookPath("xdotool")
	if err != nil {
		t.Fatal(err)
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
	tabs := []nativeui.Tab{
		{ID: "grid", Label: "Grid", Route: "/grid"},
		{ID: "table", Label: "Table", Route: "/"},
	}
	ui, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Tabs: tabs, ActiveTab: "table", Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}},
				Rows: []nativeui.TableRow{
					{ID: "alpha", Cells: []string{"Alpha"}},
					{ID: "beta", Cells: []string{"Beta"}, Destination: "/detail"},
				},
				Order:     nativeui.TableOrder{Column: "name"},
				Selection: &nativeui.Selection{Key: "selected"},
			}}, nil
		}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Beta detail."}, nil
		}},
		nativeui.Route{Path: "/grid", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{
				{ID: "alpha", Title: "Alpha"},
				{ID: "beta", Title: "Beta", Destination: "/detail"},
			}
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
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app := App{Name: "Collections", Root: func() string { return "/" },
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	w := &window{app: app, dir: t.TempDir(), wantTab: -1, gapp: gtkApplicationNew(nil, 0)}
	defer gObjectUnref(w.gapp)
	connect(w.gapp, "activate", onActivate, 0)
	if !register(w.gapp, 0, 0) {
		t.Fatal("could not register the GTK application")
	}
	w.controller = nativeframe.NewController(renderer, app, gtkCollectionSurface{window: w, t: t}, func(work func() func()) { work()() })
	w.register(t)
	defer func() {
		w.teardownPane(w.main)
		gtkWindowDestroy(w.win)
		gObjectUnref(w.main.box)
		delete(windows, w.id)
		// With no window to activate, the run exits and unregisters the application.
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
		if !gtkWidgetGrabFocus(widget) {
			t.Fatal("GTK refused focus on the test control")
		}
	}
	checkFocus := func(widget uintptr, action string) {
		t.Helper()
		if !inside(gtkWindowGetFocus(w.win), widget) {
			t.Errorf("%s lost focus on the expected control", action)
		}
	}

	table := p.table
	focus(table.rowWidgets[1])
	if !press("space", func() bool { return p.shown.Table.Selected == 1 }) {
		t.Fatal("Space did not select the focused table row")
	}
	checkFocus(table.rowWidgets[1], "Selecting Beta")
	focus(table.rowWidgets[1])
	w.controller.SortTable(p.shown.Level, p.shown.Key, "name")
	checkFocus(table.rowWidgets[0], "Sorting Beta to a new position")
	for open := range table.openButtons { // Beta is the only navigable row.
		focus(open)
	}
	w.controller.SortTable(p.shown.Level, p.shown.Key, "name")
	for open := range table.openButtons {
		checkFocus(open, "Sorting with Beta's Open button focused")
	}
	// Each round trip replaces the tab pages with a single detail page
	// and restores the non-first tab with its selected row focused.
	for _, enter := range []string{"Return", "KP_Enter"} {
		focus(p.table.rowWidgets[1])
		if !press(enter, func() bool { return p.shown.Route == "/detail" }) {
			t.Fatalf("%s on the selected table row did not open its detail", enter)
		}
		if gtkWidgetGetVisible(w.sidebar) || !inside(p.box, w.pages[noTab]) {
			t.Fatal("detail did not replace the tabs with a single page")
		}
		w.controller.Back()
		if p.table == nil || !gtkWidgetGetVisible(w.sidebar) || sidebarStack(w.sidebar) != w.stack ||
			gtkStackGetVisibleChildName(w.stack) != "table" || !inside(p.box, w.pages["table"]) {
			t.Fatal("Back did not restore the table tab and its sidebar")
		}
		checkFocus(p.table.rowWidgets[1], "Returning to Beta")
	}

	// Follow the same visible-child notification as a sidebar selection.
	gtkStackSetVisibleChildName(w.stack, "grid")
	grid := p.grid
	if grid == nil || grid.search == 0 {
		t.Fatal("expected a searchable grid")
	}
	focus(grid.tileWidgets[1])
	if !press("space", func() bool { return p.shown.Grid.Tiles[1].Chosen }) {
		t.Fatal("Space did not select the focused grid tile")
	}
	checkFocus(grid.tileWidgets[1], "Selecting Beta in a searchable grid")
	focus(grid.tileWidgets[0])
	if !press("space", func() bool { return w.shown.Status == "You can select up to 1 items." }) {
		t.Fatal("Space did not reach the grid selection limit")
	}
	if tiles := p.shown.Grid.Tiles; tiles[0].Chosen || !tiles[1].Chosen {
		t.Errorf("the controller did not keep Beta as the only selection: %+v", tiles)
	}
	if gtkToggleButtonGetActive(grid.tileWidgets[0]) || !gtkToggleButtonGetActive(grid.tileWidgets[1]) {
		t.Error("the GTK toggles did not keep Beta as the only selection after rejecting Alpha")
	}
	checkFocus(grid.tileWidgets[0], "Rejecting Alpha")

	focus(grid.tileWidgets[1])
	w.controller.Action(p.shown.Level, "refresh")
	if grid.tiles[0].ID != "beta" || !grid.tiles[0].Chosen {
		t.Fatal("refresh did not move the selected grid tile")
	}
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
	if p.grid == grid || p.shown.Grid.MaxColumns != 3 || len(p.grid.openButtons) != 1 {
		t.Fatal("changing the column count did not rebuild the grid with Beta's Open button")
	}
	grid = p.grid
	for open := range grid.openButtons {
		checkFocus(open, "Changing columns with Beta's Open button focused")
	}
	focus(grid.search)
	w.controller.Action(p.shown.Level, "refresh")
	checkFocus(grid.search, "Refreshing with grid search focused")
	oldFocus := grid.tileWidgets[0]
	focus(oldFocus)
	// GTK may keep the old focus widget alive temporarily. Check the order
	// of the ancestry query and removal without depending on finalization.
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
	if p.grid != grid || len(grid.tiles) != 0 {
		t.Fatal("clearing the focused tile did not update the grid in place")
	}
}
