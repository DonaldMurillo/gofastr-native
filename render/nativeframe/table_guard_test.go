package nativeframe

import (
	"context"
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// tableFixture is a table screen whose rows and columns a test can change
// before the next read. The refresh action records the selection it got.
type tableFixture struct {
	c         *Controller
	key       string
	surface   *recorder
	rows      []nativeui.TableRow
	countSort nativeui.TableSortKind
	submitted []string
	onRefresh func() // runs in the refresh action, before the table is read again
}

func newTableFixture(t *testing.T) *tableFixture {
	t.Helper()
	f := &tableFixture{countSort: nativeui.TableSortInteger, rows: []nativeui.TableRow{
		{ID: "boxes", Cells: []string{"10"}, Destination: "/detail"},
		{ID: "tape", Cells: []string{"2"}, Destination: "/detail"},
		{ID: "labels", Cells: []string{"4"}, Destination: "/detail"},
		{ID: "glue", Cells: []string{"7"}, Destination: "/detail", Disabled: true},
	}}
	ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Stock", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
			Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "count", Label: "Count", Sort: f.countSort}},
				Rows: f.rows, Selection: &nativeui.Selection{Key: "stock"}}}, nil
	}, Actions: map[string]nativeui.Handle{"refresh": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		f.submitted = append(f.submitted, req.Values["stock"])
		if f.onRefresh != nil {
			f.onRefresh()
			f.onRefresh = nil
		}
		return nativeui.Result{}, nil
	}}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Stock note"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app := App{Name: "Stock", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
	f.surface = &recorder{}
	f.c = NewController(renderer, app, f.surface, inline)
	f.c.Start(t.TempDir())
	f.key = f.c.Frame(true).Panes[0].Key
	return f
}

func (f *tableFixture) table() *TableView { return f.c.Frame(true).Panes[0].Table }

func (f *tableFixture) selectedID() string {
	if table := f.table(); table.Selected >= 0 {
		return table.Rows[table.Selected].ID
	}
	return ""
}

func TestTableInputWaitsForPromptsSheetsAndCapability(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Controller)
	}{
		{"leave prompt", func(c *Controller) { c.asking = true }},
		{"file prompt", func(c *Controller) { c.filePending = true }},
		{"sheet above", func(c *Controller) { c.sheetAt = 1 }},
		{"missing capability", func(c *Controller) {
			// Without its requirement the screen is not blocked, so only
			// the capability check can refuse the input.
			c.stack[0].screen.Requires = nil
			c.renderer.Capabilities = maps.Clone(c.renderer.Capabilities)
			delete(c.renderer.Capabilities, nativeui.CapabilityTable)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTableFixture(t)
			if !f.c.SelectTableRow(0, f.key, "boxes") {
				t.Fatal("an enabled row was refused before blocking")
			}
			tc.block(f.c)
			if f.c.SelectTableRow(0, f.key, "tape") {
				t.Error("selection was accepted")
			}
			f.c.SortTable(0, f.key, "count")
			f.c.OpenTableRow(0, f.key, "tape")
			s := f.c.stack[0]
			if s.tableOrder != (nativeui.TableOrder{}) || len(s.picked) != 1 || s.picked[0] != "boxes" || len(f.c.stack) != 1 {
				t.Fatalf("blocked input changed the table: order %+v, picked %v, %d screens", s.tableOrder, s.picked, len(f.c.stack))
			}
		})
	}
}

func TestTableWithoutCapabilityIsNotMappedOrNavigable(t *testing.T) {
	f := newTableFixture(t)
	screen := f.c.stack[0].screen
	screen.Requires = nil
	renderer := f.c.renderer
	if !f.c.navigable(screen) || renderer.mapScreen(screen, screenMedia{}, nativeui.TableOrder{}, nil).Table == nil {
		t.Fatal("a table with the capability is not shown beside its details")
	}
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	delete(renderer.Capabilities, nativeui.CapabilityTable)
	f.c.renderer = renderer
	if f.c.navigable(screen) {
		t.Error("a renderer without tables offers master-detail for one")
	}
	if pane := renderer.mapScreen(screen, screenMedia{}, nativeui.TableOrder{}, nil); pane.Table != nil {
		t.Error("a renderer without tables mapped one")
	}
}

func TestTableRefusesDisabledRows(t *testing.T) {
	f := newTableFixture(t)
	if f.c.SelectTableRow(0, f.key, "glue") || len(f.c.stack[0].picked) != 0 {
		t.Fatal("a disabled row was selected")
	}
	f.c.OpenTableRow(0, f.key, "glue")
	if len(f.c.stack) != 1 || len(f.c.stack[0].picked) != 0 {
		t.Fatal("a disabled row was opened")
	}
	if f.c.SelectTableRow(0, f.key, "missing") {
		t.Fatal("an unknown row was selected")
	}
}

func TestTableOpenWaitsWhileBusy(t *testing.T) {
	f := newTableFixture(t)
	f.c.busy = true
	f.c.OpenTableRow(0, f.key, "tape")
	if len(f.c.stack) != 1 || f.c.waiting == nil {
		t.Fatalf("a busy controller opened the row: %d screens", len(f.c.stack))
	}
	f.c.busy = false
	waiting := f.c.waiting
	f.c.waiting = nil
	waiting()
	if len(f.c.stack) != 2 || f.c.stack[1].rowID != "tape" || f.selectedID() != "tape" {
		t.Fatalf("the deferred open did not run: %d screens", len(f.c.stack))
	}
	// Opening the same row again keeps the open detail.
	detail := f.c.stack[1]
	f.c.OpenTableRow(0, f.key, "tape")
	if len(f.c.stack) != 2 || f.c.stack[1] != detail {
		t.Fatal("reopening the open row replaced its detail")
	}
}

func TestTableRefreshDropsStaleSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		open   bool
		change func(rows []nativeui.TableRow) []nativeui.TableRow
	}{
		{"removed", false, func(rows []nativeui.TableRow) []nativeui.TableRow { return rows[1:] }},
		{"disabled", false, func(rows []nativeui.TableRow) []nativeui.TableRow {
			rows[0].Disabled = true
			return rows
		}},
		{"removed while open", true, func(rows []nativeui.TableRow) []nativeui.TableRow { return rows[1:] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTableFixture(t)
			if tc.open {
				f.c.OpenTableRow(0, f.key, "boxes")
				if len(f.c.stack) != 2 {
					t.Fatal("row did not open")
				}
			} else if !f.c.SelectTableRow(0, f.key, "boxes") {
				t.Fatal("enabled row refused")
			}
			f.onRefresh = func() { f.rows = tc.change(append([]nativeui.TableRow(nil), f.rows...)) }
			f.c.Action(0, "refresh")
			f.c.Action(0, "refresh")
			if len(f.submitted) != 2 || f.submitted[0] != `["boxes"]` || f.submitted[1] != `[]` {
				t.Fatalf("submitted %q, want the old row and then none", f.submitted)
			}
			if f.selectedID() != "" || len(f.c.stack[0].picked) != 0 || len(f.surface.alerts) != 0 {
				t.Fatalf("stale selection kept: %v, alerts %v", f.c.stack[0].picked, f.surface.alerts)
			}
		})
	}
}

func TestTableRefreshKeepsOrderOnlyWhileSortable(t *testing.T) {
	f := newTableFixture(t)
	f.c.SortTable(0, f.key, "count")
	f.c.SelectTableRow(0, f.key, "tape")
	f.c.Action(0, "refresh")
	if got := f.table(); got.Order != (nativeui.TableOrder{Column: "count"}) || f.selectedID() != "tape" {
		t.Fatalf("refresh lost the order or selection: %+v", got)
	}
	f.countSort = ""
	f.c.Action(0, "refresh")
	if got := f.table(); got.Order != (nativeui.TableOrder{}) || got.Rows[0].ID != "boxes" || f.selectedID() != "tape" {
		t.Fatalf("an unsortable column kept its order: %+v", got)
	}
}
