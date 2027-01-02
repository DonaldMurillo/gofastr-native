package desktop

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func longForm(key string, n int) Node {
	fields := make([]Node, n)
	for i := range fields {
		fields[i] = TextInput(fmt.Sprintf("field-%d", i), Field{Label: fmt.Sprintf("Field %d", i), Change: func(string) {}})
	}
	return VStack(8, PushButton("save", Button{Label: "Save", Press: func() {}}), Scroll(key, VStack(8, fields...))).Padding(10)
}

func TestScrollLaysContentOutAtFullHeightAndClipsIt(t *testing.T) {
	var s scene
	mustErr(t, s.set(longForm("form", 10)))
	s.layout(image.Pt(400, 300))
	area, ok := s.find("form")
	mustErrIf(t, !ok, "the scroll area was not placed")
	if want := 10*58 + 9*8; area.state.extent != want || area.state.page != area.box.Dy() || area.state.offset != 0 {
		t.Fatalf("extent %d, page %d, offset %d; want extent %d, page %d", area.state.extent, area.state.page, area.state.offset, want, area.box.Dy())
	}
	mustErrIf(t, area.box != image.Rect(10, 52, 390, 290) || area.split != image.Rect(378, 52, 390, 290), "area %v, bar %v", area.box, area.split)
	clip := image.Rect(10, 52, 378, 290)
	for i := range 10 {
		field, _ := s.find(fmt.Sprintf("field-%d", i))
		mustErrIf(t, field.scroll != "form" || field.clip != clip, "field %d: scroll %q, clip %v", i, field.scroll, field.clip)
		if want := image.Rect(10, 52+i*66, 378, 52+i*66+58); field.box != want {
			t.Fatalf("field %d at %v, want %v", i, field.box, want)
		}
	}
	button, _ := s.find("save")
	mustErrIf(t, button.scroll != "", "the toolbar button was placed in the scroll area")
	mustErrIf(t, !s.scrollBy("form", 100), "the area did not scroll")
	first, _ := s.find("field-0")
	if first.box.Min.Y != 52-100 || area.state.offset != 100 {
		t.Fatalf("after scrolling 100, field 0 is at %v, offset %d", first.box, area.state.offset)
	}
	s.scrollTo("form", 10_000)
	last, _ := s.find("field-9")
	if area.state.offset != area.state.extent-area.state.page || last.box.Max.Y != clip.Max.Y {
		t.Fatalf("scrolled to the end: offset %d, last field %v", area.state.offset, last.box)
	}
	mustErrIf(t, s.scrollBy("form", 50), "the area scrolled past its end")
	mustErr(t, s.set(longForm("form", 10)))
	s.layout(image.Pt(400, 300))
	again, _ := s.find("field-9")
	mustErrIf(t, again.box != last.box, "after a new view the last field is at %v, want %v", again.box, last.box)
	s.layout(image.Pt(400, 600))
	area, _ = s.find("form")
	if area.state.offset != area.state.extent-area.state.page {
		t.Fatalf("offset %d after growing the window, want %d", area.state.offset, area.state.extent-area.state.page)
	}
	mustErr(t, s.set(longForm("other", 10)))
	s.layout(image.Pt(400, 300))
	if area, _ := s.find("other"); area.state.offset != 0 {
		t.Fatalf("a new scroll area starts at offset %d", area.state.offset)
	}
}

func TestScrollWithShortContentHasNoBar(t *testing.T) {
	var s scene
	mustErr(t, s.set(longForm("form", 2)))
	s.layout(image.Pt(400, 300))
	area, _ := s.find("form")
	if !area.split.Empty() || area.state.extent != area.state.page || s.scrollBy("form", 10) {
		t.Fatalf("short content: bar %v, extent %d, page %d", area.split, area.state.extent, area.state.page)
	}
	field, _ := s.find("field-0")
	mustErrIf(t, field.box.Max.X != area.box.Max.X, "short content kept room for a bar")
}

func TestScrollGivesFlexibleChildrenALeastHeight(t *testing.T) {
	build := func(fields int) Node {
		nodes := []Node{TextArea("note", Field{Change: func(string) {}})}
		for i := range fields {
			nodes = append(nodes, TextInput(fmt.Sprintf("field-%d", i), Field{Change: func(string) {}}))
		}
		return Scroll("form", VStack(0, append(nodes, Node{})...))
	}
	var s scene
	mustErr(t, s.set(build(1)))
	s.layout(image.Pt(400, 300))
	note, _ := s.find("note")
	if want := scrollFlexMin + (300-58-scrollFlexMin)/2; note.box.Dy() != want {
		t.Fatalf("text area height %d with room to spare, want %d", note.box.Dy(), want)
	}
	mustErr(t, s.set(build(6)))
	s.layout(image.Pt(400, 300))
	note, _ = s.find("note")
	area, _ := s.find("form")
	if note.box.Dy() != scrollFlexMin || area.state.extent != scrollFlexMin+6*58 {
		t.Fatalf("overflowing content: text area %d high, extent %d", note.box.Dy(), area.state.extent)
	}
}

func TestScrollRevealsTheFocusedControl(t *testing.T) {
	var s scene
	mustErr(t, s.set(longForm("form", 10)))
	s.layout(image.Pt(400, 300))
	mustErrIf(t, s.focus != "save", "first focus %q", s.focus)
	inView := func(key string) bool {
		item, _ := s.find(key)
		return item.box.In(item.clip)
	}
	for i := range 10 {
		s.tab(false)
		key := fmt.Sprintf("field-%d", i)
		if s.focus != key || !inView(key) {
			item, _ := s.find(key)
			t.Fatalf("Tab to %q: focus %q, box %v, clip %v", key, s.focus, item.box, item.clip)
		}
	}
	for i := 8; i >= 0; i-- {
		s.tab(true)
		if key := fmt.Sprintf("field-%d", i); s.focus != key || !inView(key) {
			t.Fatalf("Shift+Tab to %q: focus %q", key, s.focus)
		}
	}
	s.tab(true)
	s.tab(true)
	mustErrIf(t, s.focus != "field-9" || !inView("field-9"), "wrapping Shift+Tab: focus %q", s.focus)
	mustErrIf(t, !s.request("field-0") || !inView("field-0"), "a focus request did not scroll its control into view")
	mustErrIf(t, !s.request("field-7") || !inView("field-7"), "a focus request did not scroll down to its control")
}

func TestScrollRefusesNestedAreasOutsideDialogs(t *testing.T) {
	var s scene
	if err := s.set(Scroll("outer", VStack(0, Scroll("inner", Text("x"))))); err == nil || !strings.Contains(err.Error(), "inner") {
		t.Fatalf("a nested scroll area was accepted: %v", err)
	}
	root := Scroll("page", DialogLayer("dialog", Dialog{Content: Scroll("panel", Text("x"))}, Text("base")))
	mustErr(t, s.set(root))
	size := image.Pt(400, 300)
	s.layout(size)
	dialog, ok := s.topDialog()
	if !ok || dialog.scroll != "" || dialog.box != (image.Rectangle{Max: size}) {
		t.Fatalf("dialog in a scroll area: scroll %q, box %v", dialog.scroll, dialog.box)
	}
	if panel, _ := s.find("panel"); panel.scroll != "" || panel.dialog != "dialog" {
		t.Fatalf("the dialog's scroll area: scroll %q, layer %q", panel.scroll, panel.dialog)
	}
}

func TestScrollAccessibilityReportsScrolledBoxes(t *testing.T) {
	var s scene
	mustErr(t, s.set(longForm("form", 10)))
	s.layout(image.Pt(400, 300))
	s.scrollTo("form", 30)
	snap := s.accSnapshot()
	element := func(key string) accElement {
		i := snap.accFindByKey(key, -1)
		mustErrIf(t, i < 0, "no element for %q", key)
		return snap.Elements[i]
	}
	clip := image.Rect(10, 52, 378, 290)
	if e := element("field-0"); e.Offscreen || e.Box != image.Rect(10, 52, 378, 52-30+58) {
		t.Fatalf("partly hidden field: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("field-1"); e.Offscreen || e.Box != image.Rect(10, 52-30+66, 378, 52-30+66+58) {
		t.Fatalf("visible field: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("field-9"); !e.Offscreen || e.Box.Overlaps(clip) {
		t.Fatalf("field below the area: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("save"); e.Offscreen {
		t.Fatal("the toolbar button was reported offscreen")
	}
	before := snap.State
	s.scrollTo("form", 0)
	mustErrIf(t, s.accSnapshot().State == before, "scrolling did not change the accessibility state")
}

func TestScrollMeasuresContainers(t *testing.T) {
	fields := func(prefix string) Node {
		nodes := make([]Node, 10)
		for i := range nodes {
			nodes[i] = TextInput(fmt.Sprintf("%s-%d", prefix, i), Field{Label: "Field", Change: func(string) {}})
		}
		return VStack(8, nodes...)
	}
	form := 10*58 + 9*8
	for _, c := range []struct {
		name  string
		child Node
		last  string
		want  int
	}{
		{"tabs", TabStrip("tabs", Tabs{Labels: []string{"One", "Two"}, Change: func(int) {}}, fields("tab")), "tab-9", tabsHeaderHeight + form},
		{"split", Split("split", 50, fields("left"), Text("short")), "left-9", form},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s scene
			mustErr(t, s.set(Scroll("area", c.child)))
			s.layout(image.Pt(400, 300))
			area, _ := s.find("area")
			if area.state.extent != c.want {
				t.Fatalf("extent %d, want %d", area.state.extent, c.want)
			}
			mustErrIf(t, !s.request(c.last), "%s could not take the focus", c.last)
			last, _ := s.find(c.last)
			if !last.box.In(last.clip) {
				t.Fatalf("%s at %v is outside the area %v", c.last, last.box, last.clip)
			}
		})
	}
}

func gridWindow(t *testing.T, first string, size image.Point) (*gpuWindow, *screens) {
	t.Helper()
	f := framefixture.New(t)
	f.First = first
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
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

func TestGPUGridKeyboard(t *testing.T) {
	w, s := gridWindow(t, "/grid/pick", image.Pt(1100, 760))
	key := func(id string) string { return gridTileKey(t, s, id) }
	mustErrIf(t, !w.scene.request(key("alpha")), "Alpha could not take focus")
	alpha, _ := w.scene.find(key("alpha"))
	mustErrIf(t, alpha.grid == nil || alpha.grid.columns != 2, "Alpha placement: %+v", alpha.grid)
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
	mustErr(t, s.set(gridScene(t, 4, 4, nil)))
	s.layout(image.Pt(800, 600))
	mustErrIf(t, !s.request("tile3"), "tile3 could not take focus")
	mustErr(t, s.set(gridScene(t, 4, 4, map[int]bool{3: true})))
	s.layout(image.Pt(800, 600))
	mustErrIf(t, s.focus == "tile3", "focus stayed on a disabled tile")
}

func TestGPUGridRevealsTheFocusedTileAfterReflow(t *testing.T) {
	var s scene
	mustErr(t, s.set(gridScene(t, 12, 6, nil)))
	s.layout(image.Pt(800, 300))
	mustErrIf(t, !s.request("tile11"), "tile11 could not take focus")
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

func TestGPUSectionedList(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/lists/sections" }, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	list := screens.controller.Frame(screens.wide).Panes[0].List
	key := "pane0-list:" + list.Key
	budget, agenda, venue := key+"-row:budget", key+"-row:agenda", key+"-row:venue"
	a := w.accDefaultActions()
	for _, id := range []string{"todo", "done"} {
		snap := w.scene.accSnapshot()
		index := snap.accFindByKey(key+"-section:"+id, -1)
		if index < 0 || snap.Elements[index].Role != accHeadingRole || snap.Elements[index].Name == "" || snap.Elements[index].Focusable || snap.Elements[index].Role.selectionItem() {
			t.Fatalf("section %q lacks a read-only heading: %+v", id, snap.Elements)
		}
	}
	a.SetFocus(agenda)
	w.handleKeys(keyEvents{down: true})
	if w.scene.focus != venue {
		t.Fatalf("Down focused %q, want %q", w.scene.focus, venue)
	}
	w.handleKeys(keyEvents{up: true})
	w.handleKeys(keyEvents{space: true})
	w.refresh()
	if state, _ := screens.controller.State(0); w.scene.focus != agenda || !slices.Equal(state.Picked, []string{"agenda"}) {
		t.Fatalf("space: focus %q, picks %v", w.scene.focus, state.Picked)
	}
	screens.controller.Action(0, "reverse")
	w.refresh()
	list = screens.controller.Frame(screens.wide).Panes[0].List
	if w.scene.focus != agenda || list.Sections[0].ID != "done" || !slices.Equal(list.Chosen, []int{2}) {
		t.Fatalf("reverse: focus %q, list %+v", w.scene.focus, list)
	}
	a.Invoke(budget + "/actions")
	a.MenuItem(budget+"/actions", 0)
	w.refresh()
	if state, _ := screens.controller.State(0); !slices.Equal(state.Picked, []string{"agenda"}) || screens.controller.Frame(screens.wide).Panes[0].List.Sections[0].End != 2 {
		t.Fatalf("row action affected the wrong task or selection: %+v", state)
	}
}

func TestGPUSectionedListKeyboardAndScroll(t *testing.T) {
	const listKey = "notes"
	const scrollKey = "pane0-scroll:" + listKey
	const rowPrefix = "pane0-list:" + listKey + "-row:"
	one, two, three := rowPrefix+"one", rowPrefix+"two", rowPrefix+"three"
	list := &nativeframe.ListView{
		Key: listKey, Selected: 0,
		Sections: []nativeframe.SectionView{{ID: "first", Header: "First", Start: 0, End: 2}, {ID: "next", Header: "Next", Start: 2, End: 4}},
		Rows: []nativeframe.RowView{
			{ID: "one", Title: "One", Enabled: true},
			{ID: "disabled", Title: "Disabled"},
			{ID: "two", Title: "Two", Enabled: true},
			{ID: "three", Title: "Three", Enabled: true},
		},
		RowActions: map[string][]nativeui.RowAction{"one": {{ID: "mark", Label: "Mark"}}},
	}
	pane := nativeframe.PaneView{Key: "original", Heading: "Notes", List: list}
	other := PushButton("other-row", Button{Label: "Different list", Press: func() {}})
	other.listRow = true
	var s scene
	w := &screens{}
	layout := func() {
		t.Helper()
		mustErr(t, s.set(HStack(8, w.paneNode(pane, false), Scroll("other-list", VStack(8, other.Height(36))))))
		s.layout(image.Pt(620, 165))
	}
	item := func(key string) placedNode {
		t.Helper()
		row, ok := s.find(key)
		mustErrIf(t, !ok, "row %q missing", key)
		return row
	}
	move := func(key string, ev keyEvents, want string) {
		t.Helper()
		s.moveListRow(item(key), ev)
		mustErrIf(t, s.focus != want, "row movement from %q focused %q, want %q", key, s.focus, want)
	}
	layout()
	mustErrIf(t, !s.request(one), "could not focus the first row")
	move(one, keyEvents{up: true}, one)
	move(one, keyEvents{down: true}, two)
	move(two, keyEvents{down: true}, three)
	move(three, keyEvents{down: true}, three)
	move(three, keyEvents{home: true}, one)
	before := item(one)
	mustErrIf(t, before.scroll != scrollKey || !before.box.Overlaps(before.clip), "first row is outside its scroll area: %q %v", before.scroll, before.box)
	pane.Key = "reread"
	list.Rows = append(slices.Clone(list.Rows[1:]), list.Rows[0])
	list.Selected = 3
	layout()
	after := item(one)
	if s.focus != one || after.scroll != before.scroll || !after.box.Overlaps(after.clip) {
		t.Fatalf("reread lost the focused row: %q, scroll=%q, row=%v, clip=%v", s.focus, after.scroll, after.box, after.clip)
	}
	snap := s.accSnapshot()
	index := snap.accFindByKey(one, -1)
	if index < 0 || !snap.Elements[index].Selected || snap.Elements[index].Offscreen {
		t.Fatalf("selected row is missing from the accessible snapshot: %+v", snap.Elements)
	}
	list.Rows[3].Enabled = false
	list.Selected = -1
	layout()
	mustErrIf(t, s.focus == one, "a row that became disabled kept keyboard focus")
}

func TestGPUScreensListReorderKeyboardAndAccessibility(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	screens.controller.OpenTab(1)
	pane := screens.controller.Frame(true).Panes[0]
	screens.controller.OpenRow(pane.Level, slices.IndexFunc(pane.List.Rows, func(row nativeframe.RowView) bool { return row.ID == "reorder" }))
	w.refresh()
	actions := w.accDefaultActions()
	const rows, note = "pane1-rows", "pane2-field-note"
	button := func(label string) accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Name == label && el.Role == accButtonRole {
				return el
			}
		}
		t.Fatalf("button %q missing from accessibility snapshot", label)
		return accElement{}
	}
	pack := func() accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Key == rows && el.Name == "Pack supplies" {
				return el
			}
		}
		t.Fatal("Pack supplies missing from accessibility snapshot")
		return accElement{}
	}
	mustErrIf(t, button("Move up").Enabled || button("Move down").Enabled, "a move was available without a selection")
	actions.SetFocus(rows)
	w.handleKeys(keyEvents{down: true})
	w.handleKeys(keyEvents{down: true})
	before := pack()
	if before.Row != 1 || !before.Focused || !before.Selected || before.RowID == "" || screens.controller.Depth() != 2 {
		t.Fatalf("selecting Pack: %+v, depth %d", before, screens.controller.Depth())
	}
	w.handleKeys(keyEvents{enter: true})
	actions.SetText(note, "Keep these notes")
	up := button("Move up")
	mustErrIf(t, !up.Enabled || !up.Focusable || up.Help != "Pack supplies", "move button semantics: %+v", up)
	actions.SetFocus(rows)
	w.handleKeys(keyEvents{tab: true})
	w.handleKeys(keyEvents{tab: true})
	if w.scene.focus != up.Key {
		t.Fatalf("tab order did not reach Move up: %s", w.scene.focus)
	}
	w.handleKeys(keyEvents{enter: true})
	after := pack()
	mustErrIf(t, after.identity() != before.identity() || after.Row != 0 || !after.Selected || !after.Focused || button("Move up").Enabled || button("Move up").Focusable,
		"Pack changed identity or focus, or still offers Move up: before %+v, after %+v", before, after)
	actions.Invoke(up.Key)
	mustErrIf(t, pack().Row != 0, "stale button moved Pack")
	actions.Invoke(button("Move down").Key)
	if el := pack(); el.Row != 1 || !el.Focused || !el.Selected {
		t.Fatalf("Invoke did not restore row focus after moving down: %+v", el)
	}
	actions.Select(rows, 3)
	mustErrIf(t, button("Move up").Enabled || button("Move down").Enabled, "the disabled row offered move actions")
	actions.run(accPending{verb: "select", key: rows, row: after.Row, rowID: after.RowID})
	mustErrIf(t, !pack().Selected, "stale index selected a different row")
	actions.Select(rows, 0)
	actions.SetFocus(note)
	actions.run(accPending{verb: "focus", key: rows, row: after.Row, rowID: after.RowID})
	if el := pack(); !el.Focused || !el.Selected {
		t.Fatalf("stale index focused a different row: %+v", el)
	}
	if state, ok := screens.controller.State(2); !ok || !state.Dirty || state.Values["note"] != "Keep these notes" {
		t.Fatalf("detail draft was lost: %+v", state)
	}
}

func TestGPUButtonReturnsFocusAfterPress(t *testing.T) {
	pressed := 0
	w, err := newGPUWindow(t.Context(), func() View {
		cell := func(int, int) string { return "Row" }
		other := VirtualTable("other", Table{Columns: []Column{{Title: "Other"}}, Count: 1, Cell: cell, Select: func(int) {}})
		rows := VirtualTable("rows", Table{Columns: []Column{{Title: "Steps"}}, Count: 2, Cell: cell, Select: func(int) {}})
		move := PushButton("move", Button{Label: "Move up", Press: func() { pressed++ }})
		move.returnFocus = "rows"
		return View{Content: VStack(8, other, rows, move)}
	})
	mustErr(t, err)
	w.scene.layout(image.Pt(600, 400))
	actions := w.accDefaultActions()
	actions.SetFocus("move")
	w.handleKeys(keyEvents{enter: true})
	if pressed != 1 || w.scene.focus != "rows" {
		t.Fatalf("Enter: pressed %d, focus %q", pressed, w.scene.focus)
	}
	actions.SetFocus("move")
	actions.Invoke("move")
	if pressed != 2 || w.scene.focus != "rows" {
		t.Fatalf("Invoke: pressed %d, focus %q", pressed, w.scene.focus)
	}
}

func TestSliderValueSnapsAndClamps(t *testing.T) {
	r := Range{Min: -1, Max: 1, Step: 0.5}
	for in, want := range map[float64]float64{-3: -1, -0.3: -0.5, 0.2: 0, 0.8: 1, 9: 1} {
		if got := sliderValue(r, in); got != want {
			t.Errorf("sliderValue(%v) = %v, want %v", in, got, want)
		}
	}
	nan := math.NaN()
	for name, c := range map[string]struct {
		r    Range
		v    float64
		want float64
	}{
		"NaN value":     {Range{Min: 0.2, Max: 1}, nan, 0.2},
		"infinite step": {Range{Max: 1, Step: math.Inf(1)}, 0.4, 0.4},
		"NaN min":       {Range{Min: nan, Max: 1}, 0.4, 0},
		"NaN max":       {Range{Max: nan}, 0.4, 0},
		"min above max": {Range{Min: 1, Max: 0}, 0.4, 1},
	} {
		if got := sliderValue(c.r, c.v); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func placedSlider(t *testing.T, r Range) placedNode {
	t.Helper()
	var s scene
	mustErr(t, s.set(Slider("s", r)))
	s.layout(image.Pt(300, 100))
	item, _ := s.find("s")
	return item
}

func TestSliderFocusableOnlyWhenItCanChange(t *testing.T) {
	change := func(float64) {}
	mustErrIf(t, !placedSlider(t, Range{Max: 1, Change: change}).focusable(), "an enabled slider is not focusable")
	for name, r := range map[string]Range{
		"no Change": {Max: 1},
		"disabled":  {Max: 1, Disabled: true, Change: change},
		"empty":     {Min: 1, Max: 1, Change: change},
		"reversed":  {Min: 1, Max: 0, Change: change},
		"NaN bound": {Max: math.NaN(), Change: change},
		"infinite":  {Min: math.Inf(-1), Max: 1, Change: change},
		"unbounded": {Max: math.Inf(1), Change: change},
	} {
		mustErrLogIf(t, placedSlider(t, r).focusable(), "%s: focusable", name)
	}
}

func TestAccessibilityNamesSlidersAndLabeledSurfaces(t *testing.T) {
	var s scene
	err := s.set(VStack(0, Slider("gain", Range{Label: "Gain", Value: 7, Max: 2, Change: func(float64) {}}), Draw("wave", Surface{Label: "Vocals waveform"}), Draw("plain", Surface{})))
	mustErr(t, err)
	s.layout(image.Pt(400, 300))
	elements := map[string]accElement{}
	for _, e := range s.accSnapshot().Elements {
		elements[e.Key] = e
	}
	if e := elements["gain"]; e.Role != accSliderRole || e.Name != "Gain" || e.Value != "2" || !e.Enabled {
		t.Fatalf("slider %+v, want role slider, name Gain, the clamped value 2", e)
	}
	if e, ok := elements["wave"]; !ok || e.Role != accTextRole || e.Name != "Vocals waveform" {
		t.Fatalf("labeled surface %+v", e)
	}
	if _, ok := elements["plain"]; ok {
		t.Fatal("an unlabeled surface is in the accessibility tree")
	}
}

func TestProgressGPUPublishesReadOnlyRange(t *testing.T) {
	progress := &nativeui.Progress{Label: "Files copied", Max: 8}
	pane := nativeframe.PaneView{Key: "progress-screen", Progress: progress}
	key := "pane0-progress:" + pane.Key
	window := &screens{}
	var scene scene
	var structure uint64
	check := func(value int32) {
		t.Helper()
		progress.Value = value
		mustErr(t, scene.set(VStack(8, window.bodyNodes(pane, false, false)...)))
		scene.layout(image.Pt(800, 600))
		node, found := scene.find(key)
		got, valid := node.node.value.(nativeui.Progress)
		if !found || node.node.kind != progressNode || !valid || got != *progress {
			t.Fatalf("progress node = %+v", node.node)
		}
		snapshot := scene.accSnapshot()
		item := accFind(t, snapshot, key, -1)
		mustErrIf(t, item.Role != accProgressRole || item.Name != progress.Label || !item.ReadOnly || !item.Enabled || item.Focusable || item.Focused ||
			item.Min != 0 || item.Max != 8 || item.RangeValue != float64(value),
			"accessibility range = %+v", item)
		if value == 0 {
			structure = snapshot.Structure
		} else if snapshot.Structure != structure {
			t.Fatal("progress update changed the accessibility tree structure")
		}
	}
	check(0)
	check(1)
	check(8)
}

func TestSceneFindIndexKeepsFirstMatchAndReset(t *testing.T) {
	var s scene
	nodes := []Node{
		PushButton("first", Button{Label: "First"}),
		PushButton("tail", Button{Label: "Tail"}),
	}
	mustErr(t, s.set(VStack(4, nodes...)))
	s.layout(image.Pt(400, 300))
	if got, ok := s.find("first"); !ok || got.node.value.(Button).Label != "First" {
		t.Fatalf("find(first) = %+v, %v; want First", got.node, ok)
	}
	if _, ok := s.find("tail"); !ok {
		t.Fatal("find(tail) missed")
	}
	s.appendItem(placedNode{node: PushButton("first", Button{Label: "Second"})})
	if got, ok := s.find("first"); !ok || got.node.value.(Button).Label != "First" {
		t.Fatalf("find(first) after duplicate append = %+v, %v; want first match", got.node, ok)
	}
	mustErr(t, s.set(VStack(4, PushButton("only", Button{Label: "Only"}))))
	s.layout(image.Pt(400, 300))
	if _, ok := s.find("first"); ok {
		t.Fatal("stale key survived relayout")
	}
	if got, ok := s.find("only"); !ok || got.node.value.(Button).Label != "Only" {
		t.Fatalf("find(only) = %+v, %v", got.node, ok)
	}
}

func BenchmarkSceneFind500Items(b *testing.B) {
	const count = 500
	nodes := make([]Node, count)
	keys := make([]string, count)
	for i := range count {
		k := fmt.Sprintf("row-%04d", i)
		keys[i] = k
		nodes[i] = PushButton(k, Button{Label: k})
	}
	var s scene
	if err := s.set(Scroll("list", VStack(2, nodes...))); err != nil {
		b.Fatal(err)
	}
	s.layout(image.Pt(800, 1200))
	b.ReportAllocs()
	for b.Loop() {
		for _, k := range keys {
			if _, ok := s.find(k); !ok {
				b.Fatalf("missing key %s", k)
			}
		}
	}
}
