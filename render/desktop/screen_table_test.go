package desktop

import (
	"context"
	"fmt"
	"image"
	"maps"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// screenTableWindow opens a 40-row shared table in a GPU window. Rows r00,
// r02 and r39 are disabled, and every row opens a detail. newScreens grants
// tables only on Windows; the scene, keyboard and accessibility logic is
// portable, so the test grants the capability everywhere.
func screenTableWindow(t *testing.T) (*gpuWindow, *screens, string) {
	t.Helper()
	rows := make([]nativeui.TableRow, 40)
	for i := range rows {
		rows[i] = nativeui.TableRow{ID: fmt.Sprintf("r%02d", i), Cells: []string{fmt.Sprintf("Item %02d", i), fmt.Sprint(i)},
			Destination: "/detail", Disabled: i == 0 || i == 2 || i == 39}
	}
	ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Stock", Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}, {ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}},
			Rows:    rows, Selection: &nativeui.Selection{Key: "stock"},
		}}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Stock note"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app := nativeframe.App{Name: "Stock", ID: "dev.example.stock", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
	screens.controller = nativeframe.NewController(renderer, app, screens, inline)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	pane := screens.controller.Frame(true).Panes[0]
	if pane.Table == nil {
		t.Fatalf("table was not drawn: %+v", pane)
	}
	return w, screens, screenTableKey(pane)
}

func selectedTableRow(t *testing.T, s *screens) string {
	t.Helper()
	table := s.controller.Frame(true).Panes[0].Table
	if table.Selected < 0 {
		return ""
	}
	return table.Rows[table.Selected].ID
}

func TestGPUScreenTableKeyboardSkipsDisabledRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	w.scene.focus = key
	for _, step := range []struct {
		name string
		keys keyEvents
		want string
	}{
		{"Home", keyEvents{home: true}, "r01"},
		{"Down", keyEvents{down: true}, "r03"},
		{"Up", keyEvents{up: true}, "r01"},
		{"Up at the first enabled row", keyEvents{up: true}, "r01"},
		{"End", keyEvents{end: true}, "r38"},
		{"Down at the last enabled row", keyEvents{down: true}, "r38"},
	} {
		w.handleKeys(step.keys)
		if got := selectedTableRow(t, s); got != step.want {
			t.Fatalf("%s selected %q, want %q", step.name, got, step.want)
		}
	}
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 {
		t.Fatal("moving the selection opened a row")
	}
}

func TestGPUScreenTableDoesNotActivateDisabledRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	item, ok := w.scene.find(key)
	if !ok {
		t.Fatal("table missing from scene")
	}
	if item.canSelectRow(0) || !item.canSelectRow(1) || item.canSelectRow(-1) || item.canSelectRow(40) {
		t.Fatal("canSelectRow disagrees with the rows")
	}
	// A selection can point at a row that a refresh disabled before
	// the repaint, so Enter checks the row itself.
	table := item.node.value.(Table)
	table.Selected = 2
	w.scene.focus = key
	w.screenTableKeys(item, table, keyEvents{enter: true})
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 {
		t.Fatal("Enter opened a disabled row")
	}
	// Double-clicking a disabled row neither selects nor opens it.
	rows, _ := item.tableBounds()
	point := image.Pt(rows.Min.X+20, rows.Min.Y+table.rowHeight()/2)
	w.click(point)
	w.click(point)
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 || selectedTableRow(t, s) != "" {
		t.Fatal("double-clicking a disabled row selected or opened it")
	}
	// The next row is enabled: one click selects it and Enter opens it.
	point.Y += table.rowHeight()
	w.click(point)
	if got := selectedTableRow(t, s); got != "r01" {
		t.Fatalf("click selected %q", got)
	}
	w.handleKeys(keyEvents{enter: true})
	if frame := s.controller.Frame(true); len(frame.Panes) != 2 {
		t.Fatal("Enter did not open the selected row")
	}
}

func TestGPUScreenTableAccessibleRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	w.scene.focus = key
	w.handleKeys(keyEvents{down: true})
	if got := selectedTableRow(t, s); got != "r01" {
		t.Fatalf("Down selected %q", got)
	}
	snap := w.scene.accSnapshot()
	rows := map[string]accElement{}
	var table accElement
	for _, el := range snap.Elements {
		switch {
		case el.Key == key && el.Role == accRowRole:
			rows[el.RowID] = el
		case el.Key == key && el.Role == accListRole:
			table = el
		}
	}
	if len(rows) != 40 || table.Name != "Stock" {
		t.Fatalf("published %d rows in table %q, want all 40 in Stock", len(rows), table.Name)
	}
	for id, el := range rows {
		disabled := id == "r00" || id == "r02" || id == "r39"
		if el.Enabled == disabled || el.Focusable != el.Enabled {
			t.Errorf("%s: enabled %t, focusable %t", id, el.Enabled, el.Focusable)
		}
		if el.Selected != (id == "r01") || el.Focused != (id == "r01") {
			t.Errorf("%s: selected %t, focused %t", id, el.Selected, el.Focused)
		}
	}
	if rows["r01"].Offscreen || !rows["r39"].Offscreen || table.Focused {
		t.Fatalf("offscreen or focus state wrong: first %+v, last %+v, table focused %t", rows["r01"], rows["r39"], table.Focused)
	}
	// Selecting by ID ignores a disabled row and follows the ID after a sort.
	actions := w.accDefaultActions()
	w.scene.focus = ""
	actions.SelectID(key, "r02", true)
	if got := selectedTableRow(t, s); got != "r01" || w.scene.focus != "" {
		t.Fatalf("a disabled row was selected or focused through accessibility: %q, focus %q", got, w.scene.focus)
	}
	s.controller.SortTable(0, s.controller.Frame(true).Panes[0].Key, "count")
	s.controller.SortTable(0, s.controller.Frame(true).Panes[0].Key, "count")
	w.refresh()
	w.scene.focus = key + "-sort-count"
	actions.SelectID(key, "r38", false)
	if got := selectedTableRow(t, s); got != "r38" || w.scene.focus != key {
		t.Fatalf("select by ID after sorting: %q, focus %q", got, w.scene.focus)
	}
}
