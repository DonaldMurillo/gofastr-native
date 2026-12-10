package desktop

import (
	"fmt"
	"image"
	"maps"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// gridWindow opens the fixture's grid in a GPU window. newScreens grants
// grids only on Windows; the scene, keyboard and accessibility logic is
// portable, so the test grants the capability everywhere.
func gridWindow(t *testing.T, first string, size image.Point) (*gpuWindow, *screens) {
	t.Helper()
	f := framefixture.New(t)
	f.First = first
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityGrid] = nativeui.SupportAvailable
	screens.controller = nativeframe.NewController(renderer, app, screens, inline)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(size)
	if pane := screens.controller.Frame(screens.wide).Panes[0]; pane.List == nil || pane.List.Grid == nil {
		t.Fatalf("grid was not drawn: %+v", pane)
	}
	return w, screens
}

func gridTileKey(t *testing.T, s *screens, id string) string {
	t.Helper()
	return gridPrefix(s.controller.Frame(s.wide).Panes[0]) + "tile-" + id
}

// The fixture's tiles are Alpha, Locked (disabled), Beta, Gamma, Delta and
// Epsilon. In pick mode every tile but Locked can be selected; Alpha, Beta
// and Gamma also open a detail.
func TestGPUGridKeyboard(t *testing.T) {
	w, s := gridWindow(t, "/grid/pick", image.Pt(1100, 760))
	key := func(id string) string { return gridTileKey(t, s, id) }
	if !w.scene.request(key("alpha")) {
		t.Fatal("Alpha could not take focus")
	}
	// Beside the detail pane the grid has two columns:
	// Alpha, Locked / Beta, Gamma / Delta, Epsilon.
	alpha, _ := w.scene.find(key("alpha"))
	if alpha.grid == nil || alpha.grid.columns != 2 {
		t.Fatalf("Alpha placement: %+v", alpha.grid)
	}
	for _, step := range []struct {
		name string
		keys keyEvents
		want string
	}{
		{"Right stops before Locked at the row end", keyEvents{right: true}, "alpha"},
		{"Down moves a full row", keyEvents{down: true}, "beta"},
		{"Right", keyEvents{right: true}, "gamma"},
		{"Right at the row end", keyEvents{right: true}, "gamma"},
		{"Left", keyEvents{left: true}, "beta"},
		{"Left at the row start", keyEvents{left: true}, "beta"},
		{"Up", keyEvents{up: true}, "alpha"},
		{"Up at the first row", keyEvents{up: true}, "alpha"},
		{"Down twice", keyEvents{down: true}, "beta"},
		{"Down to the last row", keyEvents{down: true}, "delta"},
		{"Home", keyEvents{home: true}, "alpha"},
		{"End", keyEvents{end: true}, "epsilon"},
	} {
		w.handleKeys(step.keys)
		if want := key(step.want); w.scene.focus != want {
			t.Fatalf("%s focused %q, want %q", step.name, w.scene.focus, want)
		}
	}
	// Enter on a tile without a destination does nothing; on Alpha it
	// opens the detail.
	w.handleKeys(keyEvents{end: true})
	w.handleKeys(keyEvents{enter: true})
	if frame := s.controller.Frame(s.wide); len(frame.Panes) != 1 {
		t.Fatal("Enter opened a tile without a destination")
	}
	w.handleKeys(keyEvents{home: true})
	w.handleKeys(keyEvents{enter: true})
	if frame := s.controller.Frame(s.wide); len(frame.Panes) != 2 || frame.Panes[1].Route != "/row/r1" {
		t.Fatalf("Enter did not open Alpha: %+v", frame.Panes)
	}
}

func TestGPUGridHelpNamesTheOpenTile(t *testing.T) {
	w, s := gridWindow(t, "/grid/open", image.Pt(1100, 760))
	pane := s.controller.Frame(s.wide).Panes[0]
	s.controller.OpenGridItem(pane.Level, pane.List.Grid.Key, "beta")
	w.refresh()
	help := map[string]string{}
	for _, el := range w.scene.accSnapshot().Elements {
		help[el.Key] = el.Help
	}
	if got := help[gridTileKey(t, s, "beta")]; got != "Open in the detail pane." {
		t.Fatalf("Beta help %q", got)
	}
	if got := help[gridTileKey(t, s, "alpha")]; got != "" {
		t.Fatalf("Alpha help %q", got)
	}
}

func gridScene(t *testing.T, count, columns int, disabled map[int]bool) Node {
	t.Helper()
	list := &nativeframe.ListView{Grid: &nativeframe.GridView{Columns: columns}}
	node := Node{kind: gridNode, value: screenGrid{list: list, focus: func(string) {}}}
	for i := range count {
		id := fmt.Sprint("tile", i)
		list.Rows = append(list.Rows, nativeframe.RowView{ID: id, Title: id, Enabled: !disabled[i]})
		node.children = append(node.children, PushButton(id, Button{Label: id, Press: func() {}, Disabled: disabled[i]}))
	}
	return Scroll("tiles", node)
}

func TestGPUGridLayoutDropsFocusFromADisabledTile(t *testing.T) {
	var s scene
	if err := s.set(gridScene(t, 4, 4, nil)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 600))
	if !s.request("tile3") {
		t.Fatal("tile3 could not take focus")
	}
	if err := s.set(gridScene(t, 4, 4, map[int]bool{3: true})); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 600))
	if s.focus == "tile3" {
		t.Fatal("focus stayed on a disabled tile")
	}
}

func TestGPUGridRevealsTheFocusedTileAfterReflow(t *testing.T) {
	var s scene
	if err := s.set(gridScene(t, 12, 6, nil)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 300))
	if !s.request("tile11") {
		t.Fatal("tile11 could not take focus")
	}
	if item, _ := s.find("tile11"); item.grid.columns != 5 || !item.box.In(item.clip) {
		t.Fatalf("tile11 before reflow: %+v in %v", item.grid, item.clip)
	}
	s.layout(image.Pt(450, 300))
	if item, _ := s.find("tile11"); item.grid.columns != 2 || !item.box.In(item.clip) {
		t.Fatalf("tile11 after reflow: columns %d, box %v outside %v", item.grid.columns, item.box, item.clip)
	}
}

func TestGPUGridScrollHeight(t *testing.T) {
	grid := gridScene(t, 7, 3, nil).children[0]
	for _, tc := range []struct{ width, want int }{
		{1000, nativeframe.GridExtent(7, 3, nativeframe.GridHeight, nativeframe.GridGap)},
		{300, nativeframe.GridExtent(7, 2, nativeframe.GridHeight, nativeframe.GridGap)},
		{0, nativeframe.GridExtent(7, 1, nativeframe.GridHeight, nativeframe.GridGap)},
	} {
		if got := scrollHeightAt(grid, tc.width); got != tc.want || got == 0 {
			t.Errorf("scrollHeightAt(grid, %d) = %d, want %d", tc.width, got, tc.want)
		}
	}
}
