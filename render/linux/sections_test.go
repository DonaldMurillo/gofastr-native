package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func galleryController(t *testing.T) (*nativeframe.Controller, *recorder, *nativeui.App) {
	t.Helper()
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	binding := nativeframe.App{
		Name: "Gallery",
		ID:   "dev.gofastr.gallery",
		Root: app.Root,
		Start: func(string) error {
			return nil
		},
		Stop: func() error {
			return nil
		},
		Command: func(payload string) (string, error) {
			return runtime.CommandJSON(t.Context(), payload)
		},
	}
	c := nativeframe.NewController(renderer, binding, rec, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(rec.alerts) != 0 {
		t.Fatalf("gallery start: started=%v alerts=%v", c.Started(), rec.alerts)
	}
	return c, rec, app
}

func TestSectionedListGroupingAndFlatFallback(t *testing.T) {
	// Flat list (no sections): items map 1:1 to rows without headers.
	flat := &nativeframe.ListView{
		Rows: []nativeframe.RowView{
			{ID: "a", Title: "Alpha", Enabled: true},
			{ID: "b", Title: "Beta", Enabled: false},
		},
	}
	sections, items := buildListItems(flat, false)
	if len(sections) != 0 || len(items) != 2 {
		t.Fatalf("flat list: sections=%+v items=%+v", sections, items)
	}
	if items[0].Kind != listItemRow || items[0].RowIndex != 0 || items[1].Kind != listItemRow || items[1].RowIndex != 1 {
		t.Fatalf("flat items: %+v", items)
	}
	if pos := firstRowItemPosition(items); pos != 0 {
		t.Errorf("flat firstRowItemPosition = %d, want 0", pos)
	}

	// Sectioned list: empty and out-of-range sections are omitted, headers
	// precede their rows in declared order, and row indices stay flat.
	sectioned := &nativeframe.ListView{
		Key:      "1",
		Multiple: true,
		Rows: []nativeframe.RowView{
			{ID: "r0", Title: "First", Enabled: true, Selectable: true},
			{ID: "r1", Title: "Disabled", Enabled: false, Selectable: false},
			{ID: "r2", Title: "Third", Enabled: true, Selectable: true},
		},
		Sections: []nativeframe.SectionView{
			{ID: "empty-leading", Header: "Empty", Start: 0, End: 0},
			{ID: "s1", Header: "Group A", Start: 0, End: 2},
			{ID: "empty-middle", Header: "Skipped", Start: 2, End: 2},
			{ID: "s2", Header: "Group B", Start: 2, End: 3},
			{ID: "oob", Header: "Out of range", Start: 10, End: 12},
		},
		RowActions: map[string][]nativeui.RowAction{
			"r0": {{ID: "archive", Label: "Archive"}},
		},
	}
	sections, items = buildListItems(sectioned, false)
	if len(sections) != 2 || sections[0].ID != "s1" || sections[1].ID != "s2" {
		t.Fatalf("sections = %+v", sections)
	}
	// Expected visual order: [Header("Group A"), r0(0), r1(1), Header("Group B"), r2(2)].
	if len(items) != 5 {
		t.Fatalf("items len = %d, want 5: %+v", len(items), items)
	}
	if items[0].Kind != listItemHeader || items[0].Header != "Group A" || items[0].RowIndex != -1 || items[0].interactive() {
		t.Errorf("header 0: %+v", items[0])
	}
	if items[3].Kind != listItemHeader || items[3].Header != "Group B" || items[3].RowIndex != -1 || items[3].interactive() {
		t.Errorf("header 3: %+v", items[3])
	}
	if items[1].RowIndex != 0 || items[2].RowIndex != 1 || items[4].RowIndex != 2 {
		t.Errorf("row index mapping: %d, %d, %d", items[1].RowIndex, items[2].RowIndex, items[4].RowIndex)
	}
	if items[2].interactive() {
		t.Errorf("disabled row should not be interactive: %+v", items[2])
	}
	if !items[1].ActionsOK || len(items[1].Actions) != 1 || items[1].Actions[0].ID != "archive" {
		t.Errorf("row actions on r0: %+v", items[1])
	}

	// Section headers, disabled rows, and stale/out-of-range positions must
	// never activate or select.
	for _, pos := range []uint32{0, 2, 3, 5, 99, 0xffffffff} {
		if idx, ok := activatableRowAt(items, pos); ok || idx != -1 {
			t.Errorf("activatableRowAt(%d) = (%d, %v), want (-1, false)", pos, idx, ok)
		}
	}
	if idx, ok := activatableRowAt(items, 1); !ok || idx != 0 {
		t.Errorf("activatableRowAt(1) = (%d, %v), want (0, true)", idx, ok)
	}
	if idx, ok := activatableRowAt(items, 4); !ok || idx != 2 {
		t.Errorf("activatableRowAt(4) = (%d, %v), want (2, true)", idx, ok)
	}
	for _, pos := range []uint32{0, 2, 3, 5, 0xffffffff} {
		if selectableItemPosition(items, pos) {
			t.Errorf("selectableItemPosition(%d) = true, want false", pos)
		}
	}
	if !selectableItemPosition(items, 1) || !selectableItemPosition(items, 4) {
		t.Error("expected selectable rows at visual positions 1 and 4")
	}

	// Selection mapping between visual positions and real row indices skips
	// headers and disabled rows.
	gotSelected := selectedRowIndices(items, func(pos int) bool {
		return pos == 0 || pos == 1 || pos == 2 || pos == 3 || pos == 4
	})
	if !slices.Equal(gotSelected, []int{0, 2}) {
		t.Errorf("selectedRowIndices = %v, want [0 2]", gotSelected)
	}
	for pos, item := range items {
		want := pos == 1 || pos == 4
		if got := wantItemSelected(item, []int{0, 2}); got != want {
			t.Errorf("wantItemSelected(pos=%d) = %v, want %v", pos, got, want)
		}
	}
	if pos := firstRowItemPosition(items); pos != 1 {
		t.Errorf("sectioned firstRowItemPosition = %d, want 1", pos)
	}
	if pos := itemPositionForRow(items, 2); pos != 4 {
		t.Errorf("itemPositionForRow(2) = %d, want 4", pos)
	}
	if pos := itemPositionForRow(items, -1); pos != -1 {
		t.Errorf("itemPositionForRow(-1) = %d, want -1", pos)
	}
	if pos := itemPositionForRowID(items, "r2"); pos != 4 {
		t.Errorf("itemPositionForRowID(r2) = %d, want 4", pos)
	}

	// Busy gating disables row actions in the mapped view model.
	_, busyItems := buildListItems(sectioned, true)
	if busyItems[1].ActionsOK || canRunRowAction(busyItems, "r0", "archive") {
		t.Errorf("busy sectioned list allowed row action: %+v", busyItems[1])
	}
	if !canRunRowAction(items, "r0", "archive") || canRunRowAction(items, "r0", "unknown") || canRunRowAction(items, "r1", "archive") {
		t.Error("canRunRowAction did not match declared actions")
	}
}

func TestGallerySectionedListThroughController(t *testing.T) {
	c, _, _ := galleryController(t)
	c.OpenTab(1) // Lists tab
	lists := mapFrame(c.Frame(false)).Content
	secIdx := slices.IndexFunc(lists.Items, func(item listItem) bool { return item.RowID == "sections" })
	if secIdx < 0 {
		t.Fatalf("Gallery Lists tab missing sections row: %+v", lists.Items)
	}
	rowIdx, ok := activatableRowAt(lists.Items, uint32(secIdx))
	if !ok {
		t.Fatal("sections row not activatable")
	}
	c.OpenRow(lists.Level, rowIdx)

	v := mapFrame(c.Frame(false))
	before := v.Content
	if !before.List || !before.Multiple || len(before.Sections) != 2 || len(before.Items) != 5 {
		t.Fatalf("Gallery sectioned list: %+v", before)
	}
	// Visual layout: [Header("To do"), budget(0), agenda(1), Header("Done"), venue(2)].
	if before.Items[0].Kind != listItemHeader || before.Items[0].Header != "To do" ||
		before.Items[1].RowID != "budget" || before.Items[2].RowID != "agenda" ||
		before.Items[3].Kind != listItemHeader || before.Items[3].Header != "Done" ||
		before.Items[4].RowID != "venue" {
		t.Fatalf("unexpected visual items: %+v", before.Items)
	}
	if len(before.Items[1].Actions) != 1 || before.Items[1].Actions[0].ID != "done" || !before.Items[1].ActionsOK {
		t.Fatalf("budget row actions: %+v", before.Items[1])
	}
	if rowActionsLabel(before.Items[1].Title) != "Actions for Review budget" {
		t.Errorf("rowActionsLabel = %q", rowActionsLabel(before.Items[1].Title))
	}

	// Select rows across both sections (real indices 0="budget" and 2="venue").
	if !c.Select(before.Level, []int{0, 2}) {
		t.Fatal("selecting across sections refused")
	}
	selected := mapFrame(c.Frame(false)).Content
	if !slices.Equal(selected.Chosen, []int{0, 2}) || !sameShape(selected, before) {
		t.Fatalf("after select: chosen=%v sameShape=%v", selected.Chosen, sameShape(selected, before))
	}

	// Reverse sections: selection must follow stable row IDs to their new
	// flat indices (0="venue", 1="budget") and visual positions (1 and 3).
	c.Action(before.Level, "reverse")
	reversed := mapFrame(c.Frame(false)).Content
	if !sameShape(reversed, before) || !reversed.requeries(before) {
		t.Fatalf("reverse changed shape or lost requery identity")
	}
	if reversed.Items[0].Header != "Done" || reversed.Items[1].RowID != "venue" ||
		reversed.Items[2].Header != "To do" || reversed.Items[3].RowID != "budget" {
		t.Fatalf("reversed visual items: %+v", reversed.Items)
	}
	if !slices.Equal(reversed.Chosen, []int{0, 1}) {
		t.Fatalf("selection after reverse = %v, want [0 1]", reversed.Chosen)
	}
	if !wantItemSelected(reversed.Items[1], reversed.Chosen) || !wantItemSelected(reversed.Items[3], reversed.Chosen) ||
		wantItemSelected(reversed.Items[0], reversed.Chosen) || wantItemSelected(reversed.Items[2], reversed.Chosen) {
		t.Fatal("visual selection mapping included a header or missed a moved row")
	}

	// Invoke row action "done" on "budget" using encoded target.
	target := encodeRowActionTarget("budget", "done")
	rowID, actionID, ok := decodeRowActionTarget(target)
	if !ok || rowID != "budget" || actionID != "done" || !canRunRowAction(reversed.Items, rowID, actionID) {
		t.Fatalf("row action target decode/guard failed: %q", target)
	}
	c.RowAction(reversed.Level, rowID, actionID)
	afterAction := mapFrame(c.Frame(false))
	if !sameShape(afterAction.Content, reversed) {
		t.Fatal("row action changed list shape")
	}
	if !strings.Contains(afterAction.Status, "Review budget moved to Done.") {
		t.Errorf("status = %q, want announcement", afterAction.Status)
	}
	budgetPos := itemPositionForRowID(afterAction.Content.Items, "budget")
	if budgetPos != 2 || len(afterAction.Content.Items[budgetPos].Actions) != 0 {
		t.Fatalf("budget after Mark done: pos=%d item=%+v", budgetPos, afterAction.Content.Items)
	}
}

func TestSectionedListSearchFilterAndLoadMore(t *testing.T) {
	app, err := nativeui.New("/items", nativeui.Route{
		Path: "/items",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			q := strings.ToLower(req.Values["q"])
			onlyOpen := req.Values["open"] == "true"
			page := req.Values["page"]
			openRows := []nativeui.Row{
				{ID: "a", Title: "Alpha task", Destination: "/items/a"},
				{ID: "b", Title: "Beta task", Destination: "/items/b"},
			}
			closedRows := []nativeui.Row{
				{ID: "c", Title: "Closed task", Disabled: true},
			}
			if page == "2" {
				closedRows = append(closedRows, nativeui.Row{ID: "d", Title: "Delta archived", Destination: "/items/d"})
			}
			filter := func(in []nativeui.Row) []nativeui.Row {
				var out []nativeui.Row
				for _, r := range in {
					if q == "" || strings.Contains(strings.ToLower(r.Title), q) {
						out = append(out, r)
					}
				}
				return out
			}
			sections := []nativeui.ListSection{{ID: "open", Header: "Open", Rows: filter(openRows)}}
			if !onlyOpen {
				sections = append(sections, nativeui.ListSection{ID: "closed", Header: "Closed", Rows: filter(closedRows)})
			}
			var paging *nativeui.Paging
			if page != "2" && q == "" && !onlyOpen {
				paging = &nativeui.Paging{Key: "page", Next: "2", Label: "Load More"}
			}
			return nativeui.Screen{
				Title: "Tasks",
				List: &nativeui.List{
					SearchKey: "q",
					Empty:     "No matching tasks.",
					Filters:   []nativeui.Field{{Key: "open", Label: "Open only", Kind: "toggle", Value: req.Values["open"]}},
					Paging:    paging,
					Sections:  sections,
				},
			}, nil
		},
	}, nativeui.Route{
		Path: "/items/{id}",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: req.Params["id"], Text: "Detail"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	c := nativeframe.NewController(renderer, nativeframe.App{
		Name: "Tasks", ID: "dev.gofastr.tasks", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}, rec, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })

	initial := mapFrame(c.Frame(false)).Content
	if len(initial.Sections) != 2 || len(initial.Rows) != 3 || len(initial.Items) != 5 {
		t.Fatalf("initial sectioned list: %+v", initial)
	}

	// Load More adds a row into the second section; real row index 3 maps to
	// visual position 5 (after 2 section headers + 3 prior rows).
	oldCount := len(initial.Rows)
	c.LoadMore(initial.Level)
	paged := mapFrame(c.Frame(false)).Content
	if !sameShape(paged, initial) || !paged.requeries(initial) {
		t.Fatal("Load More changed sectioned list shape")
	}
	if len(paged.Rows) != 4 || itemPositionForRow(paged.Items, oldCount) != 5 {
		t.Fatalf("Load More visual position = %d, items = %+v", itemPositionForRow(paged.Items, oldCount), paged.Items)
	}

	// Filter to "Open only" omits the Closed section while keeping shape.
	c.Query(paged.Level, "open", "true")
	filtered := mapFrame(c.Frame(false)).Content
	if !sameShape(filtered, paged) || len(filtered.Sections) != 1 || filtered.Sections[0].ID != "open" || len(filtered.Items) != 3 {
		t.Fatalf("filtered sectioned list: %+v", filtered)
	}

	// Search with zero matches empties all sections and keeps shape so search
	// entry focus is preserved.
	c.Search(filtered.Level, "zzzz")
	rec.flush()
	empty := mapFrame(c.Frame(false)).Content
	if !sameShape(empty, filtered) || len(empty.Sections) != 0 || len(empty.Items) != 0 || empty.Empty != "No matching tasks." {
		t.Fatalf("empty search sectioned list: %+v", empty)
	}
	if pos := firstRowItemPosition(empty.Items); pos != -1 {
		t.Errorf("empty list firstRowItemPosition = %d, want -1", pos)
	}
}

func TestGalleryListReorderTargetsDispatchAndGating(t *testing.T) {
	c, _, _ := galleryController(t)
	c.OpenTab(1) // Lists tab
	lists := mapFrame(c.Frame(false)).Content
	idx := slices.IndexFunc(lists.Items, func(item listItem) bool { return item.RowID == "reorder" })
	if idx < 0 {
		t.Fatalf("Gallery Lists tab missing reorder row: %+v", lists.Items)
	}
	rowIdx, ok := activatableRowAt(lists.Items, uint32(idx))
	if !ok {
		t.Fatal("reorder row not activatable")
	}
	c.OpenRow(lists.Level, rowIdx)

	frame := c.Frame(false)
	v := mapFrame(frame)
	before := v.Content
	if !before.List || !before.Reorder || len(before.Items) != 4 {
		t.Fatalf("Gallery reorder list: %+v", before)
	}
	// Verify per-row MoveUp / MoveDown targets and accessible labels:
	// 0: plan (boundary top -> MoveUp nil, MoveDown -> moveAfter "pack")
	// 1: pack (interior -> MoveUp -> moveBefore "plan", MoveDown -> moveAfter "meet")
	// 2: meet (adjacent to disabled "archived" -> MoveUp -> moveBefore "pack", MoveDown nil)
	// 3: archived (disabled -> MoveUp nil, MoveDown nil)
	plan, pack, meet, archived := before.Items[0], before.Items[1], before.Items[2], before.Items[3]
	if plan.MoveUp != nil || plan.MoveDown == nil || plan.MoveDown.Key != "moveAfter" || plan.MoveDown.Neighbor != "pack" {
		t.Fatalf("plan moves: up=%+v down=%+v", plan.MoveUp, plan.MoveDown)
	}
	if pack.MoveUp == nil || pack.MoveUp.Key != "moveBefore" || pack.MoveUp.Neighbor != "plan" ||
		pack.MoveDown == nil || pack.MoveDown.Key != "moveAfter" || pack.MoveDown.Neighbor != "meet" {
		t.Fatalf("pack moves: up=%+v down=%+v", pack.MoveUp, pack.MoveDown)
	}
	if meet.MoveUp == nil || meet.MoveUp.Key != "moveBefore" || meet.MoveUp.Neighbor != "pack" || meet.MoveDown != nil {
		t.Fatalf("meet moves (adjacent to disabled): up=%+v down=%+v", meet.MoveUp, meet.MoveDown)
	}
	if archived.MoveUp != nil || archived.MoveDown != nil || archived.interactive() {
		t.Fatalf("disabled row should not move or be interactive: %+v", archived)
	}
	if moveUpLabel(pack.Title) != "Move Pack supplies up" || moveDownLabel(pack.Title) != "Move Pack supplies down" {
		t.Errorf("accessible move labels: %q / %q", moveUpLabel(pack.Title), moveDownLabel(pack.Title))
	}
	if moveUpLabel("") != "Move up" || moveDownLabel("") != "Move down" {
		t.Error("empty title move label fallbacks failed")
	}

	// Busy and sheet gating strip move targets from the view model.
	busyFrame := frame
	busyFrame.Busy = true
	busyView := mapFrame(busyFrame)
	for i, item := range busyView.Content.Items {
		if item.MoveUp != nil || item.MoveDown != nil {
			t.Errorf("busy frame row %d still offered a move: %+v", i, item)
		}
	}
	sheetFrame := frame
	sheetFrame.Sheet = &nativeframe.SheetView{Pane: nativeframe.PaneView{Key: "s", Level: 2, Heading: "Modal", Text: "Hi"}, Dismiss: "Close"}
	sheetView := mapFrame(sheetFrame)
	for i, item := range sheetView.Content.Items {
		if item.MoveUp != nil || item.MoveDown != nil {
			t.Errorf("sheet-covered frame row %d still offered a move: %+v", i, item)
		}
	}

	// Dispatch Move Up on "pack" through the controller.
	oldTarget := pack.MoveUp.Target
	if !c.MoveAnyRow(oldTarget) {
		t.Fatal("MoveAnyRow refused pack move up")
	}
	afterUp := mapFrame(c.Frame(false))
	if !sameShape(afterUp.Content, before) || !afterUp.Content.requeries(before) {
		t.Fatal("reorder changed list shape or lost requery identity")
	}
	if afterUp.Status != "Moved Pack supplies." {
		t.Errorf("status = %q, want announcement", afterUp.Status)
	}
	if afterUp.Content.Items[0].RowID != "pack" || afterUp.Content.Items[1].RowID != "plan" {
		t.Fatalf("order after move up: %+v", afterUp.Content.Items)
	}
	if pos := itemPositionForRowID(afterUp.Content.Items, "pack"); pos != 0 {
		t.Errorf("focus position for moved row pack = %d, want 0", pos)
	}
	// Now at top boundary: MoveUp is nil, MoveDown targets "plan".
	if afterUp.Content.Items[0].MoveUp != nil || afterUp.Content.Items[0].MoveDown == nil ||
		afterUp.Content.Items[0].MoveDown.Neighbor != "plan" {
		t.Fatalf("pack at boundary: %+v", afterUp.Content.Items[0])
	}
	// Splice touches rows 0..2 and leaves disabled row 3 untouched.
	at, removed, added := spliceItems(before.Items, afterUp.Content.Items)
	if at != 0 || removed != 3 || len(added) != 3 {
		t.Errorf("spliceItems after move = (%d, %d, len=%d), want (0, 3, 3)", at, removed, len(added))
	}
	// Stale target from before the move is refused.
	if c.MoveAnyRow(oldTarget) {
		t.Fatal("stale move target was admitted after reload")
	}

	// Move "pack" back down.
	if !c.MoveAnyRow(afterUp.Content.Items[0].MoveDown.Target) {
		t.Fatal("MoveAnyRow refused pack move down")
	}
	afterDown := mapFrame(c.Frame(false))
	if afterDown.Content.Items[0].RowID != "plan" || afterDown.Content.Items[1].RowID != "pack" {
		t.Fatalf("order after move down: %+v", afterDown.Content.Items)
	}
}

func TestLinuxRendererLegacyHelloDowngradeKeepsRendererMapIntact(t *testing.T) {
	f := framefixture.New(t)
	var hellos int
	app := nativeframe.App{
		Name: "Fixture", ID: "dev.gofastr.fixture",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				hellos++
				for _, cap := range []nativeui.Capability{nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder} {
					if _, ok := cmd.Hello.Capabilities[cap]; ok {
						reply := nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)},
						}
						encoded, err := json.Marshal(reply)
						return string(encoded), err
					}
				}
			}
			return f.Command(payload)
		},
	}
	s := &surface{}
	c := nativeframe.NewController(renderer, app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(s.alerts) != 0 || hellos != 3 {
		t.Fatalf("legacy start: started=%v alerts=%v hellos=%d", c.Started(), s.alerts, hellos)
	}
	if renderer.Capabilities[nativeui.CapabilitySectionedList] != nativeui.SupportAvailable ||
		renderer.Capabilities[nativeui.CapabilityListReorder] != nativeui.SupportAvailable {
		t.Fatalf("package renderer.Capabilities was mutated: %v", renderer.Capabilities)
	}
}
