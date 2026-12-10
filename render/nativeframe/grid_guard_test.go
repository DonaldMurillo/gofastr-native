package nativeframe

import (
	"maps"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

// gridTiles is a 3-column grid of nine tiles. Tiles 1 and 4 can take
// neither focus nor selection.
func gridTiles() []RowView {
	rows := make([]RowView, 9)
	for i := range rows {
		rows[i] = RowView{ID: string(rune('a' + i)), Title: "Tile", Enabled: i != 1 && i != 4}
	}
	return rows
}

func TestMoveGridFocus(t *testing.T) {
	rows := gridTiles()
	for _, tc := range []struct {
		name      string
		from      int
		direction GridDirection
		want      int
	}{
		{"Left stops at the row start", 3, GridLeft, -1},
		{"Left skips a disabled tile", 2, GridLeft, 0},
		{"Right stops at the row end", 2, GridRight, -1},
		{"Right skips a disabled tile", 0, GridRight, 2},
		{"Right in the last row", 6, GridRight, 7},
		{"Up moves a full row", 8, GridUp, 5},
		{"Up skips disabled tiles in the column", 7, GridUp, -1},
		{"Down moves a full row", 2, GridDown, 5},
		{"Down skips a disabled tile", 1, GridDown, 7},
		{"Down stops at the last row", 7, GridDown, -1},
		{"Home", 5, GridFirst, 0},
		{"End", 3, GridLast, 8},
	} {
		if got := MoveGridFocus(rows, 3, tc.from, tc.direction); got != tc.want {
			t.Errorf("%s: from %d got %d, want %d", tc.name, tc.from, got, tc.want)
		}
	}
	rows[0].Enabled, rows[8].Enabled = false, false
	if first, last := MoveGridFocus(rows, 3, 4, GridFirst), MoveGridFocus(rows, 3, 4, GridLast); first != 2 || last != 7 {
		t.Errorf("Home and End found %d and %d, want 2 and 7", first, last)
	}
}

func TestGridFocusableAndFocusIndex(t *testing.T) {
	if !(RowView{Selectable: true}).GridFocusable() || !(RowView{Enabled: true}).GridFocusable() || (RowView{}).GridFocusable() {
		t.Fatal("a tile is focusable when it opens or can be selected")
	}
	list := &ListView{Rows: gridTiles(), Selected: 5, Grid: &GridView{Columns: 3, Focused: "h"}}
	if got := list.GridFocusIndex(); got != 7 {
		t.Fatalf("remembered focus: got %d, want 7", got)
	}
	list.Grid.Focused = "e" // disabled
	if got := list.GridFocusIndex(); got != 5 {
		t.Fatalf("selected tile: got %d, want 5", got)
	}
	list.Selected, list.Chosen = -1, []int{6}
	if got := list.GridFocusIndex(); got != 6 {
		t.Fatalf("chosen tile: got %d, want 6", got)
	}
	list.Chosen = nil
	if got := list.GridFocusIndex(); got != 0 {
		t.Fatalf("first tile: got %d, want 0", got)
	}
}

func TestGridColumns(t *testing.T) {
	for _, tc := range []struct{ width, maximum, want int }{
		{2000, 3, 3},  // the author's maximum
		{2000, 6, 6},  //
		{448, 6, 3},   // three tiles and two gaps
		{447, 6, 2},   //
		{100, 6, 1},   // narrower than one tile
		{0, 4, 1},     //
		{-50, 4, 1},   //
		{152, 1, 1},   //
		{1000, 1, 1},  //
		{1000, 10, 6}, // the pane allows six
	} {
		if got := GridColumns(tc.width, tc.maximum); got != tc.want {
			t.Errorf("GridColumns(%d, %d) = %d, want %d", tc.width, tc.maximum, got, tc.want)
		}
	}
}

func gridController(t *testing.T, first string) (*Controller, *framefixture.Fixture, int) {
	t.Helper()
	f := framefixture.New(t)
	f.First = first
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityGrid] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	return c, f, c.Frame(true).Panes[0].List.Grid.Key
}

func TestGridItemRefusesSheetsBlockedScreensAndLists(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Controller)
	}{
		{"sheet above", func(c *Controller) { c.sheetAt = 1 }},
		{"blocked screen", func(c *Controller) {
			c.renderer.Capabilities = maps.Clone(c.renderer.Capabilities)
			delete(c.renderer.Capabilities, nativeui.CapabilityGrid)
		}},
		{"not a grid", func(c *Controller) {
			list := *c.stack[0].screen.List
			list.Grid = nil
			c.stack[0].screen.List = &list
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, key := gridController(t, "/grid/pick")
			c.FocusGridItem(0, key, "alpha")
			tc.block(c)
			c.FocusGridItem(0, key, "beta")
			toggled := c.ToggleGridItem(0, key, "beta")
			c.OpenGridItem(0, key, "beta")
			s := c.stack[0]
			if toggled || s.gridFocus != "alpha" || len(s.picked) != 0 || len(c.stack) != 1 {
				t.Fatalf("refused grid accepted input: toggled %t, focus %q, picked %v, %d screens", toggled, s.gridFocus, s.picked, len(c.stack))
			}
		})
	}
}

func TestGridFocusAndToggleRefuseUnavailableTiles(t *testing.T) {
	c, _, key := gridController(t, "/grid/pick")
	c.FocusGridItem(0, key, "beta")
	c.FocusGridItem(0, key, "locked")
	c.FocusGridItem(0, key, "missing")
	if got := c.stack[0].gridFocus; got != "beta" {
		t.Fatalf("focus moved to an unavailable tile: %q", got)
	}
	c, _, key = gridController(t, "/grid/open")
	if c.ToggleGridItem(0, key, "beta") || len(c.stack[0].picked) != 0 {
		t.Fatal("a grid without selection toggled a tile")
	}
}

// Alpha and Beta open the same route. The reflow action reverses the
// tiles, which puts Beta first among them.
func TestGridFindsTheOpenTileByIDAfterReorder(t *testing.T) {
	c, _, key := gridController(t, "/grid/open")
	c.OpenGridItem(0, key, "alpha")
	if len(c.stack) != 2 || c.stack[1].rowID != "alpha" {
		t.Fatalf("alpha did not open: %d screens", len(c.stack))
	}
	c.Action(0, "reflow")
	list := c.Frame(true).Panes[0].List
	if len(c.stack) != 2 || list.Selected < 0 || list.Rows[list.Selected].ID != "alpha" {
		t.Fatalf("after reorder the open tile is %d: %+v", list.Selected, list.Rows)
	}
}

func TestGridOpenWhileBusyFollowsTheTileID(t *testing.T) {
	c, _, key := gridController(t, "/grid/open")
	c.busy = true
	c.OpenGridItem(0, key, "alpha")
	if len(c.stack) != 1 || c.waiting == nil {
		t.Fatal("a busy controller opened the tile")
	}
	c.busy = false
	// The read after the action reverses the tiles; then the open runs.
	c.Action(0, "reflow")
	list := c.Frame(true).Panes[0].List
	if len(c.stack) != 2 || c.stack[1].rowID != "alpha" || list.Selected < 0 || list.Rows[list.Selected].ID != "alpha" {
		t.Fatalf("deferred open chose %d: %+v", list.Selected, list.Rows)
	}
}
