package nativeframe

import (
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestGridKeepsDetailAndFocusByID(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/grid/pick"
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityGrid] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	grid := c.Frame(true).Panes[0].List.Grid
	key := grid.Key
	c.FocusGridItem(0, key, "beta")
	if !c.ToggleGridItem(0, key, "beta") || c.ToggleGridItem(0, key, "locked") || c.Depth() != 1 {
		t.Fatal("grid selection admitted the wrong item or opened details")
	}
	c.OpenGridItem(0, key, "beta") // Alpha opens the same destination.
	if frame := c.Frame(true); len(frame.Panes) != 2 || frame.Panes[0].List.Selected != 2 {
		t.Fatalf("opened the wrong detail: %+v", frame)
	}
	c.Action(0, "reflow")
	list := c.Frame(true).Panes[0].List
	if list.Grid.Key != key || list.Grid.Columns != 3 || list.GridFocusIndex() != 3 || list.Selected != 3 ||
		!slices.Equal(list.Chosen, []int{3}) || list.Rows[3].ID != "beta" {
		t.Fatalf("grid after reorder: %+v, layout %+v", list, list.Grid)
	}
	c.Action(0, "gridCount")
	if f.Counted != `["beta"]` {
		t.Fatalf("action received %q", f.Counted)
	}
	c.OpenGridItem(0, key+1, "gamma")
	if pane := c.Frame(false).Panes[0]; pane.Route != "/row/r1" {
		t.Fatalf("stale grid action opened %s", pane.Route)
	}
}
