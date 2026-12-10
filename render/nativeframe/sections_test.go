package nativeframe

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestSectionedListRowActionKeepsOpenDraft(t *testing.T) {
	f := framefixture.New(t)
	f.Sections = true
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityCamera] = nativeui.SupportAvailable // The fixture's About action opens this sheet.
	surface := &recorder{}
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	list := c.Frame(true).Panes[0].List
	if list == nil || list.Key == "" || !slices.Equal(list.Sections, []SectionView{
		{ID: "first", Header: "First", Start: 0, End: 1}, {ID: "rest", Header: "Rest", Start: 1, End: 3},
	}) {
		t.Fatalf("sectioned frame: %+v", list)
	}
	key := list.Key
	if len(list.RowActions["x"]) != 0 {
		t.Fatal("a disabled row exposed its actions")
	}
	c.Action(0, "about")
	if c.Frame(true).Sheet == nil {
		t.Fatal("expected the sheet")
	}
	c.RowAction(0, "1", "reverse")
	if f.RowApplied != "" {
		t.Fatal("a row action ran under a sheet")
	}
	c.CloseSheet()
	c.OpenRow(0, 0)
	c.Edit(1, "title", "Unfinished title")
	c.RowAction(0, "rest", "reverse")
	c.RowAction(0, "x", "reverse")
	if f.RowApplied != "" {
		t.Fatal("a section or disabled row ran a row action")
	}
	c.RowAction(0, "2", "reverse")
	frame := c.Frame(true)
	state, _ := c.State(1)
	if f.RowApplied != "2" || len(frame.Panes) != 2 || !state.Dirty || state.Values["title"] != "Unfinished title" ||
		frame.Panes[0].List.Key != key || frame.Panes[0].List.Selected != 1 || frame.Panes[0].List.Rows[1].ID != "1" {
		t.Fatalf("action row %q, state %+v, frame %+v", f.RowApplied, state, frame)
	}
	surface.asking = func() { c.RowAction(0, "1", "reverse") }
	c.OpenRow(0, 0) // The other row now occupies the first position.
	if f.RowApplied != "2" {
		t.Fatal("a row action ran during the leave prompt")
	}
	if len(surface.prompts) != 1 || c.stack[1].screen.Route != "/notes/1" {
		t.Fatalf("changing rows lost the draft or reused the old index: prompts %d, screen %s", len(surface.prompts), c.stack[1].screen.Route)
	}
}

func TestSectionedListPendingOpenUsesRowAndListIdentity(t *testing.T) {
	var reversed, disabled bool
	reload := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			sections := []nativeui.ListSection{
				{ID: "first", Header: "First", Rows: []nativeui.Row{{ID: "a", Title: "A", Destination: "/item"}}},
				{ID: "empty", Header: "Empty"},
				{ID: "last", Header: "Last", Rows: []nativeui.Row{{ID: "b", Title: "B", Destination: "/item", Disabled: disabled}}},
			}
			if reversed {
				slices.Reverse(sections)
			}
			return nativeui.Screen{Title: "Items", List: &nativeui.List{Sections: sections},
				Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}, {ID: "jump", Label: "Open item"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"refresh": reload,
			"jump": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/item"}}, nil
			},
		},
	}, nativeui.Route{
		Path: "/item",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Item", Text: "An item", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"refresh": reload},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binding := App{Name: "Items", ID: "dev.example.sections", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) }}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
	q := &queue{}
	c := NewController(renderer, binding, &recorder{}, q.run)
	c.Start(t.TempDir())
	q.drain(t)

	list := c.Frame(true).Panes[0].List
	if list == nil || !slices.Equal(list.Sections, []SectionView{
		{ID: "first", Header: "First", Start: 0, End: 1}, {ID: "last", Header: "Last", Start: 1, End: 2},
	}) {
		t.Fatalf("the empty section was not omitted: %+v", list)
	}
	assertOpen := func(id string, index int) {
		t.Helper()
		detail := c.at(1)
		if detail == nil || detail.row != index || detail.rowID != id || c.Frame(true).Panes[0].List.Selected != index {
			t.Fatalf("opened detail %+v, want row %q at %d", detail, id, index)
		}
	}

	reversed = true
	c.Action(0, "refresh")
	c.OpenRow(0, 1) // B still appears last while the reread is pending.
	q.drain(t)
	assertOpen("b", 0)
	c.Action(1, "refresh")
	q.drain(t)
	reversed = false
	c.Action(0, "refresh")
	q.drain(t)
	assertOpen("b", 1)

	c.closeFrom(1)
	q.drain(t)
	disabled = true
	c.Action(0, "refresh")
	c.OpenRow(0, 1)
	q.drain(t)
	if c.Depth() != 1 || rowFor(c.at(0), "/item", "b") != -1 {
		t.Fatal("a pending open accepted a row that became disabled")
	}
	c.begin("")
	c.OpenRow(0, 1)
	if c.waiting != nil {
		t.Fatal("opening a disabled row queued work")
	}
	c.finish("")

	disabled = false
	c.Action(0, "refresh")
	q.drain(t)
	c.begin("")
	c.OpenRow(0, 1)
	oldKey := c.at(0).listKey
	c.open("/", nil, func(fresh *session) {
		c.closeFrom(0)
		c.stack = append(c.stack, fresh)
		c.finish("")
	}, func(message string) { t.Fatal(message) })
	q.drain(t)
	if c.Depth() != 1 || c.at(0).listKey == oldKey {
		t.Fatal("a pending open crossed into a replacement list")
	}

	c.Action(0, "jump")
	q.drain(t)
	assertOpen("a", 0)
	reversed = true
	c.Action(0, "refresh")
	q.drain(t)
	assertOpen("a", 1)
}
