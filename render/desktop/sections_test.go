package desktop

import (
	"image"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUSectionedList(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/lists/sections" }, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
	screens.controller = nativeframe.NewController(renderer, app, screens, inline)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	list := screens.controller.Frame(screens.wide).Panes[0].List
	key := "pane0-list:" + list.Key
	budget, agenda, venue := key+"-row:budget", key+"-row:agenda", key+"-row:venue"
	a := w.accDefaultActions()
	for _, id := range []string{"todo", "done"} {
		snap := w.scene.accSnapshot()
		index := snap.accFindByKey(key+"-section:"+id, -1)
		if index < 0 || snap.Elements[index].Role != accHeadingRole || snap.Elements[index].Name == "" ||
			snap.Elements[index].Focusable || snap.Elements[index].Role.selectionItem() {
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
	if state, _ := screens.controller.State(0); !slices.Equal(state.Picked, []string{"agenda"}) ||
		screens.controller.Frame(screens.wide).Panes[0].List.Sections[0].End != 2 {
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
		Sections: []nativeframe.SectionView{
			{ID: "first", Header: "First", Start: 0, End: 2},
			{ID: "next", Header: "Next", Start: 2, End: 4},
		},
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
		if err := s.set(HStack(8, w.paneNode(pane, false), Scroll("other-list", VStack(8, other.Height(36))))); err != nil {
			t.Fatal(err)
		}
		s.layout(image.Pt(620, 165))
	}
	item := func(key string) placedNode {
		t.Helper()
		row, ok := s.find(key)
		if !ok {
			t.Fatalf("row %q missing", key)
		}
		return row
	}
	move := func(key string, ev keyEvents, want string) {
		t.Helper()
		s.moveListRow(item(key), ev)
		if s.focus != want {
			t.Fatalf("row movement from %q focused %q, want %q", key, s.focus, want)
		}
	}
	layout()
	if !s.request(one) {
		t.Fatal("could not focus the first row")
	}
	move(one, keyEvents{up: true}, one)
	move(one, keyEvents{down: true}, two) // Skip the row action and disabled row.
	move(two, keyEvents{down: true}, three)
	move(three, keyEvents{down: true}, three) // Stay within the list's scroll area.
	move(three, keyEvents{home: true}, one)

	before := item(one)
	if before.scroll != scrollKey || !before.box.Overlaps(before.clip) {
		t.Fatalf("first row is outside its scroll area: %q %v", before.scroll, before.box)
	}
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
	if s.focus == one {
		t.Fatal("a row that became disabled kept keyboard focus")
	}
}
