package nativeframe

import (
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestControllerListReorderKeepsSelectionAndDraft(t *testing.T) {
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(renderer, App{Name: "Gallery", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) },
	}, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.OpenTab(1)
	lists := c.Frame(true).Panes[0]
	c.OpenRow(lists.Level, slices.IndexFunc(lists.List.Rows, func(row RowView) bool { return row.ID == "reorder" }))

	pane := c.Frame(true).Panes[0]
	if !pane.List.Reorder || pane.List.MoveUp != nil || pane.List.MoveDown != nil {
		t.Fatalf("initial list: %+v", pane.List)
	}
	c.PickReorderRow(pane.Level, pane.Key, "pack")
	c.OpenReorderRow(pane.Level, pane.Key, "pack")
	detail := c.at(pane.Level + 1)
	c.Edit(pane.Level+1, "note", "Draft kept during moves")
	pane = c.Frame(true).Panes[0]
	if pane.List.MoveUp == nil {
		t.Fatal("move up is missing for Pack")
	}
	old := *pane.List.MoveUp
	c.Frame(false)
	if c.MoveRow(old) {
		t.Fatal("a list hidden behind its detail admitted a move")
	}
	c.Frame(true)
	if !c.MoveRow(old) {
		t.Fatal("displayed move refused")
	}
	frame := c.Frame(true)
	pane = frame.Panes[0]
	if list := pane.List; list.Selected != 0 || list.Rows[0].ID != "pack" || list.MoveUp != nil || list.MoveDown == nil {
		t.Fatalf("moved list: %+v", list)
	}
	if c.at(pane.Level+1) != detail || detail.row != 0 || !detail.dirty() || detail.values["note"] != "Draft kept during moves" {
		t.Fatalf("detail was replaced or lost edits: %+v", detail)
	}
	if c.MoveRow(old) {
		t.Fatal("old frame's move survived the reload")
	}
	if c.PickReorderRow(pane.Level, lists.Key, "meet") {
		t.Fatal("old pane key selected another row")
	}
	if !c.MoveRow(*pane.List.MoveDown) {
		t.Fatal("move down was refused")
	}
	pane = c.Frame(true).Panes[0]
	if pane.List.Selected != 1 || pane.List.Rows[1].ID != "pack" || detail.row != 1 {
		t.Fatalf("move down lost identity: list %+v, detail row %d", pane.List, detail.row)
	}

	// A Go mutation swaps the visible neighbor after the list was opened.
	_, err = app.Dispatch(t.Context(), pane.Route, "move", map[string]string{"row": "meet", "moveBefore": "pack"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.MoveRow(*pane.List.MoveUp) {
		t.Fatal("the displayed move never reached Go for reauthorization")
	}
	frame = c.Frame(true)
	pane = frame.Panes[0]
	if pane.List.Selected != 2 || pane.List.Rows[2].ID != "pack" || pane.List.MoveDown != nil || frame.Status == "" ||
		c.at(pane.Level+1) != detail || detail.values["note"] != "Draft kept during moves" || len(surface.alerts) != 0 {
		t.Fatalf("stale move did not refresh in place: list %+v, status %q, alerts %v", pane.List, frame.Status, surface.alerts)
	}
}
