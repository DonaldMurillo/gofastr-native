package nativeframe

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestTableControllerKeepsSelectionOrderAndDraftAcrossRefresh(t *testing.T) {
	stock := []nativeui.TableRow{
		{ID: "boxes", Cells: []string{"10"}, Destination: "/detail"},
		{ID: "tape", Cells: []string{"2"}, Destination: "/detail"},
		{ID: "labels", Cells: []string{"4"}},
	}
	var opens int
	var submitted string
	var onRefresh func()
	ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		opens++
		return nativeui.Screen{Title: "Stock", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
			Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}},
				Rows: stock, Selection: &nativeui.Selection{Key: "stock"}}}, nil
	}, Actions: map[string]nativeui.Handle{"refresh": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		submitted = req.Values["stock"]
		onRefresh()
		return nativeui.Result{}, nil
	}}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Edit", Form: &nativeui.Form{
			Fields: []nativeui.Field{{Key: "note", Kind: "text", Label: "Note"}}, Draft: &nativeui.Draft{Key: "note"},
		}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	app := App{Name: "Stock", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(renderer, app, surface, inline)
	c.Start(t.TempDir())
	frame := c.Frame(true)
	key := frame.Panes[0].Key
	c.OpenTableRow(0, key, "tape")
	c.Edit(1, "note", "Unsaved stock note")
	detailKey := c.Frame(true).Panes[1].Key
	assertFrame := func(want int) {
		t.Helper()
		frame := c.Frame(true)
		if len(frame.Panes) != 2 || frame.Panes[0].Key != key || frame.Panes[1].Key != detailKey ||
			frame.Panes[0].Table.Selected != want || field(frame.Panes[1].Form, "note").Value != "Unsaved stock note" ||
			!c.stack[1].dirty() || len(surface.alerts) != 0 {
			t.Fatalf("wanted selected index %d and the same dirty editor: %+v, alerts %v", want, frame, surface.alerts)
		}
	}
	assertFrame(1)
	previousOpens := opens
	c.SortTable(0, key, "count")
	assertFrame(0)
	c.SortTable(0, key, "count")
	assertFrame(2)
	c.SortTable(0, "retired", "count")
	c.SortTable(0, key, "missing")
	assertFrame(2)
	if opens != previousOpens {
		t.Fatal("sort reopened the table")
	}

	onRefresh = func() {
		stock = slices.Clone(stock)
		stock[1].Cells = []string{"20"}
	}
	c.Action(0, "refresh")
	assertFrame(0)
	if submitted != `["tape"]` {
		t.Fatalf("sent %q after sorting", submitted)
	}

	onRefresh = func() { stock = nil }
	c.Action(0, "refresh")
	assertFrame(-1)
	if got := c.Frame(true).Panes[0].Table; len(got.Rows) != 0 || got.Order != (nativeui.TableOrder{Column: "count", Descending: true}) {
		t.Fatalf("empty refreshed table: %+v", got)
	}
	if c.SelectTableRow(0, key, "tape") {
		t.Fatal("a stale row ID was accepted")
	}
}
