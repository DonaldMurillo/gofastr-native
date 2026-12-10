package nativeframe

import (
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
	c.OpenRow(0, 0) // The other row now occupies the first position.
	if len(surface.prompts) != 1 || c.stack[1].screen.Route != "/notes/1" {
		t.Fatalf("changing rows lost the draft or reused the old index: prompts %d, screen %s", len(surface.prompts), c.stack[1].screen.Route)
	}
}
