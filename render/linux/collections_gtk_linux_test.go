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

// gtkCollectionSurface draws the controller's pane without window chrome.
type gtkCollectionSurface struct {
	*window
	t *testing.T
}

func (s gtkCollectionSurface) Changed() {
	s.shown = mapFrame(s.controller.Frame(false))
	s.drawPane(s.main, s.shown.Content, s.win, 0)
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
	var initCheck func() bool
	var newWindow func() uintptr
	var iterate func(context uintptr, block bool) bool
	var surface func(native uintptr) uintptr
	var xid func(surface uintptr) uintptr
	purego.RegisterLibFunc(&initCheck, lib, "gtk_init_check")
	purego.RegisterLibFunc(&newWindow, lib, "gtk_window_new")
	purego.RegisterLibFunc(&iterate, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&surface, lib, "gtk_native_get_surface")
	purego.RegisterLibFunc(&xid, lib, "gdk_x11_surface_get_xid")

	var reversed, emptyGrid bool
	ui, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Actions: []nativeui.Action{{ID: "grid", Label: "Grid"}}, Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}},
				Rows: []nativeui.TableRow{
					{ID: "alpha", Cells: []string{"Alpha"}},
					{ID: "beta", Cells: []string{"Beta"}, Destination: "/detail"},
				},
				Order:     nativeui.TableOrder{Column: "name"},
				Selection: &nativeui.Selection{Key: "selected"},
			}}, nil
		}, Actions: map[string]nativeui.Handle{"grid": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/grid"}}, nil
		}}},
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
			return nativeui.Screen{Title: "Grid", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}, {ID: "clear", Label: "Clear"}}, List: &nativeui.List{
				SearchKey: "q", Grid: &nativeui.GridLayout{Columns: 2}, Rows: rows,
				Selection: &nativeui.Selection{Key: "chosen"},
			}}, nil
		}, Actions: map[string]nativeui.Handle{"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			reversed = !reversed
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
	if !initCheck() {
		t.Fatal("could not start GTK on the test display")
	}
	p := &pane{index: paneMain, box: gtkBoxNew(orientationVertical, 12)}
	w := &window{win: newWindow(), main: p}
	gtkWindowSetDefaultSize(w.win, 600, 400)
	gtkWindowSetChild(w.win, p.box)
	w.controller = nativeframe.NewController(renderer, app, gtkCollectionSurface{window: w, t: t}, func(work func() func()) { work()() })
	current = w
	defer func() {
		w.teardownPane(w.main)
		gtkWindowDestroy(w.win)
		current = nil
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	gtkWindowPresent(w.win)
	w.controller.Start(t.TempDir())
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
	for _, enter := range []string{"Return", "KP_Enter"} {
		focus(p.table.rowWidgets[1])
		if !press(enter, func() bool { return p.shown.Route == "/detail" }) {
			t.Errorf("%s on the selected table row did not open its detail", enter)
			w.controller.SelectTableRow(p.shown.Level, p.shown.Key, "beta")
		} else {
			w.controller.Back()
		}
	}

	w.controller.Action(p.shown.Level, "grid")
	grid := p.grid
	if grid == nil || grid.search == 0 {
		t.Fatal("expected a searchable grid")
	}
	focus(grid.tileWidgets[1])
	if !press("space", func() bool { return p.shown.Grid.Tiles[1].Chosen }) {
		t.Fatal("Space did not select the focused grid tile")
	}
	checkFocus(grid.tileWidgets[1], "Selecting Beta in a searchable grid")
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
