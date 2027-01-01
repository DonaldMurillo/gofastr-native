package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func rowsTab(t *testing.T, c *Controller) *ListView {
	t.Helper()
	c.OpenTab(2)
	frame := c.Frame(false)
	if c.stack[0].screen.Route != "/rows" || frame.Panes[0].List == nil {
		t.Fatalf("rows tab: %+v", frame.Panes[0])
	}
	return frame.Panes[0].List
}

func titles(list *ListView) []string {
	var out []string
	for _, row := range list.Rows {
		out = append(out, row.Title)
	}
	return out
}

func TestListShowsSearchFiltersAndPaging(t *testing.T) {
	_, c, _ := started(t)
	list := rowsTab(t, c)
	mustErrLogIf(t, list.Search == nil || list.Search.Key != "q" || list.Search.Placeholder != "Search rows", "search: %+v", list.Search)
	mustErrLogIf(t, len(list.Filters) != 1 || list.Filters[0].Key != "parity" || len(list.Filters[0].Options) != 2, "filters: %+v", list.Filters)
	mustErrLogIf(t, list.More != "Load more" || !list.Multiple || list.Maximum != 2 || len(list.Rows) != 2,
		"list: more %q, multiple %v, maximum %d, rows %d", list.More, list.Multiple, list.Maximum, len(list.Rows))
}

func TestSearchWaitsForTypingToPause(t *testing.T) {
	f, c, surface := started(t)
	rowsTab(t, c)
	opened := len(f.Queries)
	c.Search(0, "Row")
	c.Search(0, "Row 4")
	if len(f.Queries) != opened || surface.pending() != 1 {
		t.Fatalf("searched before typing paused: %d opens, %d timers", len(f.Queries)-opened, surface.pending())
	}
	surface.fire()
	list := c.Frame(false).Panes[0].List
	if len(f.Queries) != opened+1 || !slices.Equal(titles(list), []string{"Row 4"}) || list.Search.Value != "Row 4" {
		t.Fatalf("search: %d opens, rows %v", len(f.Queries)-opened, titles(list))
	}
	sent := f.Queries[len(f.Queries)-1]
	for key := range sent {
		mustErrLogIf(t, key != "q" && key != "parity" && key != "page", "open sent %q", key)
	}
}

func TestNewerQueryReplacesOneInFlight(t *testing.T) {
	f, c, _, q := queued(t)
	c.OpenTab(2)
	q.drain(t)
	opened := len(f.Queries)
	c.Query(0, "q", "Row 1")
	c.Query(0, "q", "Row 2")
	c.Query(0, "q", "Row 3")
	q.drain(t)
	if got := len(f.Queries) - opened; got != 2 {
		t.Errorf("%d opens, want the first and the newest", got)
	}
	if list := c.Frame(false).Panes[0].List; !slices.Equal(titles(list), []string{"Row 3"}) {
		t.Fatalf("rows %v", titles(list))
	}
}

func TestLoadMoreThenFilterStartsFromTheFirstPage(t *testing.T) {
	f, c, _ := started(t)
	rowsTab(t, c)
	c.LoadMore(0)
	list := c.Frame(false).Panes[0].List
	if len(list.Rows) != 4 || f.Queries[len(f.Queries)-1]["page"] != "4" || list.Loading {
		t.Fatalf("load more: %v, sent %v", titles(list), f.Queries[len(f.Queries)-1])
	}
	c.Query(0, "parity", "even")
	list = c.Frame(false).Panes[0].List
	if sent := f.Queries[len(f.Queries)-1]; sent["page"] != "" || sent["parity"] != "even" {
		t.Errorf("filter sent %v", sent)
	}
	if !slices.Equal(titles(list), []string{"Row 2", "Row 4"}) || list.Filters[0].Value != "even" {
		t.Fatalf("filtered rows %v", titles(list))
	}
	opened := len(f.Queries)
	c.Query(0, "parity", "even")
	mustErrLogIf(t, len(f.Queries) != opened, "an unchanged filter opened the list again")
}

func TestMultipleSelection(t *testing.T) {
	f, c, _ := started(t)
	rowsTab(t, c)
	c.LoadMore(0)
	if !c.Select(0, []int{1, 0}) || !slices.Equal(c.stack[0].picked, []string{"r1", "r2"}) {
		t.Fatalf("picked %v", c.stack[0].picked)
	}
	if c.Select(0, []int{0, 1, 2}) || !slices.Equal(c.stack[0].picked, []string{"r1", "r2"}) || !strings.Contains(c.Frame(false).Status, "up to 2") {
		t.Fatalf("over the maximum: picked %v, status %q", c.stack[0].picked, c.Frame(false).Status)
	}
	c.Action(0, "count")
	mustErrIf(t, f.Counted != `["r1","r2"]`, "counted %q", f.Counted)
	if list := c.Frame(false).Panes[0].List; !slices.Equal(list.Chosen, []int{0, 1}) || len(list.Rows) != 4 {
		t.Fatalf("after reload: chosen %v, rows %d", list.Chosen, len(list.Rows))
	}
	c.Select(0, nil)
	c.Action(0, "count")
	mustErrLogIf(t, f.Counted != `[]`, "counted %q", f.Counted)
}

func TestSelectionBesideTheDetail(t *testing.T) {
	_, c, surface := started(t)
	rowsTab(t, c)
	c.Frame(false)
	c.Select(0, []int{0})
	if c.Depth() != 1 || !slices.Equal(c.stack[0].picked, []string{"r1"}) {
		t.Fatalf("narrow: depth %d, picked %v", c.Depth(), c.stack[0].picked)
	}
	c.Select(0, nil)
	c.Frame(true)
	c.Select(0, []int{0})
	if c.Depth() != 2 || c.stack[1].screen.Route != "/row/r1" {
		t.Fatalf("one row: depth %d", c.Depth())
	}
	c.Select(0, []int{0, 1})
	frame := c.Frame(true)
	if c.Depth() != 1 || frame.Placeholder != "2 items selected" {
		t.Fatalf("two rows: depth %d, placeholder %q", c.Depth(), frame.Placeholder)
	}
	mustErrLogIf(t, len(surface.alerts) != 0, "alerts %v", surface.alerts)
}

func TestPresentViewDefaults(t *testing.T) {
	confirm := nativeui.Presentation{Title: "Delete?", Dismissible: true, Choices: []nativeui.PresentationChoice{
		{ID: "delete", Label: "Delete", Role: "destructive"}, {ID: "keep", Label: "Keep", Role: "cancel"}}}
	view := presentView(confirm, "", nil)
	mustErrIf(t, view.Default != 1 || view.Buttons[view.Default].ID != "keep" || view.Cancel != "keep" || !view.Cancellable, "confirmation: %+v", view)
	alert := nativeui.Presentation{Dismissible: true, Choices: []nativeui.PresentationChoice{{ID: "erase", Label: "Erase", Role: "destructive"}, {ID: "later", Label: "Later"}}}
	view = presentView(alert, "", nil)
	mustErrIf(t, len(view.Buttons) != 3 || view.Buttons[2].Label != "Cancel" || view.Buttons[view.Default].Destructive || view.Buttons[view.Default].ID != "",
		"dismissible: %+v", view)
	alert.Dismissible = false
	view = presentView(alert, "", nil)
	mustErrIf(t, view.Default != 1 || view.Cancellable, "not dismissible: %+v", view)
	alone := nativeui.Presentation{Choices: []nativeui.PresentationChoice{{ID: "erase", Label: "Erase", Role: "destructive"}}}
	if view = presentView(alone, "", nil); view.Default != -1 {
		t.Fatalf("lone destructive choice is the default: %+v", view)
	}
	single := nativeui.Presentation{Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}},
		Selection: &nativeui.Selection{Options: []nativeui.SelectionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B", Detail: "Sold out", Disabled: true}}, Selected: []string{"a"}, Max: 1}}
	view = presentView(single, "", nil)
	mustErrIf(t, view.Multiple || view.Options[1].Label != "B · Sold out" || !view.Options[1].Disabled || !slices.Equal(view.Picked, []string{"a"}), "single: %+v", view)
}

func TestPresentationAnswers(t *testing.T) {
	f, c, surface := started(t)
	rowsTab(t, c)
	c.Select(0, []int{0})
	surface.choose = func(view PresentView) (string, []string) { return "delete", nil }
	c.Action(0, "ask")
	if len(surface.presented) != 1 || len(f.Answers) != 1 || f.Answers[0].Choice != "delete" || f.Answers[0].Cancelled {
		t.Fatalf("delete: presented %d, answers %+v", len(surface.presented), f.Answers)
	}
	if status := c.Frame(false).Status; status != "Deleted" || c.Busy() {
		t.Errorf("status %q, busy %v", status, c.Busy())
	}
	surface.choose = nil
	c.Action(0, "ask")
	if len(surface.presented) != 2 || len(f.Answers) != 1 || c.Busy() || len(surface.alerts) != 0 {
		t.Fatalf("cancel: answers %+v, busy %v, alerts %v", f.Answers, c.Busy(), surface.alerts)
	}
}

func TestRefusedAnswerAsksAgainWithTheReason(t *testing.T) {
	f, c, surface := started(t)
	rowsTab(t, c)
	answers := [][]string{{}, {"red"}}
	surface.choose = func(view PresentView) (string, []string) {
		answer := answers[0]
		answers = answers[1:]
		return "ok", answer
	}
	c.Action(0, "pick")
	mustErrIf(t, len(surface.presented) != 2, "presented %d times", len(surface.presented))
	again := surface.presented[1]
	mustErrIf(t, again.Warning == "" || !again.Multiple || len(again.Picked) != 0 || !again.Options[2].Disabled, "asked again: %+v", again)
	mustErrIf(t, len(f.Answers) != 1 || !slices.Equal(f.Answers[0].Selected, []string{"red"}) || c.Busy(), "answers %+v", f.Answers)
}

func TestSheets(t *testing.T) {
	f, c, surface := started(t)
	c.Frame(true)
	c.OpenRow(0, 0)
	c.OpenTab(2)
	c.Action(0, "sheet")
	frame := c.Frame(true)
	mustErrIf(t, frame.Sheet == nil || frame.Sheet.Pane.Heading != "New list" || frame.Sheet.Dismiss != "Cancel" || frame.Sheet.Pane.CanGoBack, "sheet: %+v", frame.Sheet)
	if frame.Panes[0].Heading != "Rows" {
		t.Errorf("the window shows %q under the sheet", frame.Panes[0].Heading)
	}
	c.OpenTab(0)
	mustErrIf(t, c.stack[0].screen.Route != "/rows", "a tab opened under the sheet")
	c.Action(1, "next")
	if frame = c.Frame(true); frame.Sheet == nil || frame.Sheet.Pane.Heading != "More" || !frame.Sheet.Pane.CanGoBack || frame.Sheet.Dismiss != "Close" {
		t.Fatalf("pushed in the sheet: %+v", frame.Sheet)
	}
	c.Back()
	if frame = c.Frame(true); frame.Sheet == nil || frame.Sheet.Pane.Heading != "New list" {
		t.Fatalf("back in the sheet: %+v", frame.Sheet)
	}
	c.Back()
	mustErrIf(t, c.Frame(true).Sheet == nil, "Back closed the sheet")
	c.Edit(1, "name", "Errands")
	surface.answer = ""
	c.CloseSheet()
	mustErrIf(t, len(surface.prompts) != 1 || c.Frame(true).Sheet == nil, "cancel: prompts %d", len(surface.prompts))
	c.Action(1, "done")
	if frame = c.Frame(true); frame.Sheet != nil || f.Applied["name"] != "Errands" || !strings.Contains(frame.Status, "List created") || c.Depth() != 1 {
		t.Fatalf("done: sheet %v, applied %v, status %q, depth %d", frame.Sheet, f.Applied, frame.Status, c.Depth())
	}
	c.OpenRow(0, 0)
	c.Action(1, "sheet")
	c.Edit(2, "name", "Shelf")
	c.Action(2, "done")
	if frame = c.Frame(true); frame.Sheet != nil || c.Depth() != 2 || c.stack[1].screen.Route != "/row/r1" {
		t.Fatalf("sheet from the detail: depth %d, sheet %v", c.Depth(), frame.Sheet != nil)
	}
	c.Back()
	c.Action(0, "sheet")
	c.Action(1, "next")
	c.Edit(1, "name", "Chores")
	surface.answer = "discard"
	c.Action(2, "close")
	if c.Frame(true).Sheet != nil || c.Depth() != 1 || len(surface.prompts) != 2 {
		t.Fatalf("dismiss: depth %d, sheetAt %d, prompts %d, alerts %v, status %q, top %q", c.Depth(), c.sheetAt, len(surface.prompts), surface.alerts, c.Frame(true).Status, c.stack[len(c.stack)-1].screen.Route)
	}
}

func TestRowChosenWhileASheetOpensStaysShut(t *testing.T) {
	_, c, surface, q := queued(t)
	c.Frame(true)
	c.OpenTab(2)
	q.drain(t)
	c.Action(0, "sheet")
	c.OpenRow(0, 0)
	q.drain(t)
	if c.sheetAt != 1 || c.Depth() != 2 || c.stack[1].screen.Route != "/sheet" {
		t.Fatalf("sheetAt %d, depth %d, top %q", c.sheetAt, c.Depth(), c.stack[len(c.stack)-1].screen.Route)
	}
	c.OpenRow(0, 1)
	q.drain(t)
	if c.sheetAt != 1 || c.Depth() != 2 || len(surface.prompts) != 0 {
		t.Fatalf("a row under the sheet: sheetAt %d, depth %d", c.sheetAt, c.Depth())
	}
}

func TestSelectingSeveralWaitsForTheDetailsAction(t *testing.T) {
	_, c, surface, q := queued(t)
	c.Frame(true)
	c.OpenTab(2)
	q.drain(t)
	c.Select(0, []int{0})
	q.drain(t)
	if c.Depth() != 2 || c.stack[1].screen.Route != "/row/r1" {
		t.Fatalf("one row: depth %d", c.Depth())
	}
	c.Action(1, "sheet")
	c.Select(0, []int{0, 1})
	mustErrIf(t, c.Depth() != 2, "the detail closed under its own action")
	q.drain(t)
	if c.sheetAt != 2 || c.stack[1].screen.Route != "/row/r1" || len(surface.alerts) != 0 {
		t.Fatalf("sheetAt %d, depth %d, alerts %v", c.sheetAt, c.Depth(), surface.alerts)
	}
	c.CloseSheet()
	q.drain(t)
	c.Select(0, []int{1})
	q.drain(t)
	c.Select(0, []int{0, 1})
	q.drain(t)
	if c.Depth() != 1 || c.Frame(true).Placeholder != "2 items selected" {
		t.Fatalf("two rows: depth %d", c.Depth())
	}
}

func TestOneRowSelectedInASheetKeepsTheList(t *testing.T) {
	_, c, _ := started(t)
	rowsTab(t, c)
	c.Frame(true)
	c.Action(0, "sheet")
	c.Action(1, "list")
	if c.Depth() != 3 || c.stack[2].screen.Route != "/rows" {
		t.Fatalf("rows in the sheet: depth %d", c.Depth())
	}
	c.Select(2, []int{0})
	c.Select(2, []int{0, 1})
	if c.Depth() != 3 || !slices.Equal(c.stack[2].picked, []string{"r1", "r2"}) {
		t.Fatalf("depth %d, picked %v", c.Depth(), c.stack[2].picked)
	}
}

func TestSavedSheetKeepsTheDetailInANarrowWindow(t *testing.T) {
	_, c, surface := started(t)
	rowsTab(t, c)
	c.Frame(false)
	c.OpenRow(0, 0)
	c.Action(1, "sheet")
	c.Edit(2, "name", "Shelf")
	c.Action(2, "save")
	if c.Frame(false).Sheet != nil || c.Depth() != 2 || c.stack[1].screen.Route != "/row/r1" {
		t.Fatalf("narrow: depth %d, top %q, status %q, alerts %v, sheet %+v", c.Depth(), c.stack[len(c.stack)-1].screen.Route, c.Frame(false).Status, surface.alerts, c.Frame(false).Sheet)
	}
	c.Frame(true)
	c.Action(1, "sheet")
	c.Edit(2, "name", "Shelf")
	c.Action(2, "save")
	if c.Depth() != 2 || c.stack[1].screen.Route != "/row/r2" {
		t.Fatalf("wide: depth %d, top %q", c.Depth(), c.stack[len(c.stack)-1].screen.Route)
	}
	if !slices.Equal(c.stack[0].picked, []string{"r2"}) || !slices.Equal(c.Frame(true).Panes[0].List.Chosen, []int{1}) {
		t.Fatalf("the saved row is not picked: %v", c.stack[0].picked)
	}
}

func TestSearchWaitsForTheLeavePrompt(t *testing.T) {
	f, c, surface := started(t)
	rowsTab(t, c)
	c.Action(0, "sheet")
	c.Edit(1, "name", "Errands")
	c.Search(0, "Row 4")
	before, during := len(f.Queries), -1
	surface.asking = func() {
		surface.fire()
		during = len(f.Queries)
	}
	surface.answer = "discard"
	c.CloseSheet()
	if during != before {
		t.Fatalf("searched while the prompt was open: %d opens", during-before)
	}
	list := c.Frame(false).Panes[0].List
	if c.sheetAt >= 0 || len(f.Queries) != before+1 || !slices.Equal(titles(list), []string{"Row 4"}) {
		t.Fatalf("after the prompt: sheetAt %d, opens %d, rows %v", c.sheetAt, len(f.Queries)-before, titles(list))
	}
}

func TestSectionedListRowActionKeepsOpenDraft(t *testing.T) {
	f := framefixture.New(t)
	f.Sections = true
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityCamera] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	list := c.Frame(true).Panes[0].List
	mustErrIf(t, list == nil || list.Key == "" || !slices.Equal(list.Sections, []SectionView{
		{ID: "first", Header: "First", Start: 0, End: 1}, {ID: "rest", Header: "Rest", Start: 1, End: 3},
	}),
		"sectioned frame: %+v", list)
	key := list.Key
	mustErrIf(t, len(list.RowActions["x"]) != 0, "a disabled row exposed its actions")
	c.Action(0, "about")
	mustErrIf(t, c.Frame(true).Sheet == nil, "expected the sheet")
	c.RowAction(0, "1", "reverse")
	mustErrIf(t, f.RowApplied != "", "a row action ran under a sheet")
	c.CloseSheet()
	c.OpenRow(0, 0)
	c.Edit(1, "title", "Unfinished title")
	c.RowAction(0, "rest", "reverse")
	c.RowAction(0, "x", "reverse")
	mustErrIf(t, f.RowApplied != "", "a section or disabled row ran a row action")
	c.RowAction(0, "2", "reverse")
	frame := c.Frame(true)
	state, _ := c.State(1)
	mustErrIf(t, f.RowApplied != "2" || len(frame.Panes) != 2 || !state.Dirty || state.Values["title"] != "Unfinished title" ||
		frame.Panes[0].List.Key != key || frame.Panes[0].List.Selected != 1 || frame.Panes[0].List.Rows[1].ID != "1",
		"action row %q, state %+v, frame %+v", f.RowApplied, state, frame)
	surface.asking = func() { c.RowAction(0, "1", "reverse") }
	c.OpenRow(0, 0)
	mustErrIf(t, f.RowApplied != "2", "a row action ran during the leave prompt")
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
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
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
	mustErrIf(t, list == nil || !slices.Equal(list.Sections, []SectionView{{ID: "first", Header: "First", Start: 0, End: 1}, {ID: "last", Header: "Last", Start: 1, End: 2}}),
		"the empty section was not omitted: %+v", list)
	assertOpen := func(id string, index int) {
		t.Helper()
		detail := c.at(1)
		mustErrIf(t, detail == nil || detail.row != index || detail.rowID != id || c.Frame(true).Panes[0].List.Selected != index,
			"opened detail %+v, want row %q at %d", detail, id, index)
	}
	reversed = true
	c.Action(0, "refresh")
	c.OpenRow(0, 1)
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
	mustErrIf(t, c.Depth() != 1 || rowFor(c.at(0), "/item", "b") != -1, "a pending open accepted a row that became disabled")
	c.begin("")
	c.OpenRow(0, 1)
	mustErrIf(t, c.waiting != nil, "opening a disabled row queued work")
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
	mustErrIf(t, c.Depth() != 1 || c.at(0).listKey == oldKey, "a pending open crossed into a replacement list")
	c.Action(0, "jump")
	q.drain(t)
	assertOpen("a", 0)
	reversed = true
	c.Action(0, "refresh")
	q.drain(t)
	assertOpen("a", 1)
}

func startGalleryReorder(t *testing.T, wide bool) (*nativeui.App, *Controller, *recorder, PaneView, PaneView) {
	t.Helper()
	app, err := gallery.New()
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	r := testRenderer
	r.Capabilities = maps.Clone(r.Capabilities)
	r.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	surface := &recorder{}
	c := NewController(r, App{
		Name: "Gallery", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.OpenTab(1)
	lists := c.Frame(wide).Panes[0]
	c.OpenRow(lists.Level, slices.IndexFunc(lists.List.Rows, func(row RowView) bool { return row.ID == "reorder" }))
	return app, c, surface, lists, c.Frame(wide).Panes[0]
}

func TestControllerListReorderWaitsForPendingWork(t *testing.T) {
	var blocked bool
	moves := 0
	rows := []nativeui.Row{{ID: "a", Title: "Alpha", Destination: "/steps/a"}, {ID: "b", Title: "Beta", Destination: "/steps/b"}, {ID: "c", Title: "Gamma", Destination: "/steps/c"}}
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app, err := nativeui.New("/steps",
		nativeui.Route{
			Path: "/steps",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := nativeui.Screen{Title: "Steps", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
					Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}, {ID: "ask", Label: "Ask"}, {ID: "about", Label: "About"}},
					List:    &nativeui.List{ReorderAction: "move", Rows: slices.Clone(rows)}}
				if blocked {
					screen.Requires = append(screen.Requires, nativeui.Requirement{Capability: nativeui.CapabilityCamera, AllowFallback: true})
				}
				return screen, nil
			},
			Actions: map[string]nativeui.Handle{
				"move": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					moves++
					return nativeui.Result{Announcement: "Moved"}, nil
				},
				"refresh": noop,
				"ask": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Continue?",
						Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Continue"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}, Dismissible: true}}, nil
				},
				"about": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/about"}}, nil
				},
			},
			Presentations: map[string]nativeui.Respond{
				"confirm": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
		},
		nativeui.Route{Path: "/steps/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Step", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityEditor}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "note", Label: "Notes", Kind: "multiline"}},
					Draft: &nativeui.Draft{Key: "steps-draft", Changed: "Draft saved.", Restored: "Draft restored.", BackLabel: "Back",
						Title: "Keep this draft?", Message: "Your notes are stored on this device.", KeepEditing: "Keep editing",
						KeepDraft: "Keep draft", Discard: "Discard"}}}, nil
		}},
		nativeui.Route{Path: "/about", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "About", Text: "Steps run in order."}, nil
		}},
	)
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityCamera] = nativeui.SupportFallback
	surface, q := &recorder{}, &queue{}
	c := NewController(renderer, App{Name: "Steps", ID: "dev.example.steps", Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}, surface, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	t.Cleanup(func() { q.drain(t); _ = c.Shutdown() })
	pane := c.Frame(true).Panes[0]
	mustErrIf(t, !c.PickReorderRow(pane.Level, pane.Key, "b"), "selecting Beta was refused")
	if list := c.Frame(true).Panes[0].List; list.MoveUp == nil || list.MoveDown == nil {
		t.Fatalf("Beta offered no moves when idle: %+v", list)
	}
	refused := func(state string, frameHidesMoves bool) {
		t.Helper()
		pane := c.Frame(true).Panes[0]
		if list := pane.List; frameHidesMoves && list != nil && (list.MoveUp != nil || list.MoveDown != nil) {
			t.Errorf("%s: the frame offered a move: %+v", state, list)
		}
		target := c.at(0).moveTarget(0, -1)
		mustErrIf(t, target == nil, "%s: Beta lost its move target", state)
		depth := c.Depth()
		mustErrIf(t, c.MoveRow(*target), "%s: a move was admitted", state)
		mustErrLogIf(t, c.PickReorderRow(pane.Level, pane.Key, "c"), "%s: another row was selected", state)
		c.OpenReorderRow(pane.Level, pane.Key, "b")
		mustErrLogIf(t, c.Depth() != depth || c.waiting != nil, "%s: the selected row opened or queued an open", state)
	}
	c.Action(0, "refresh")
	refused("an action is running", true)
	q.drain(t)
	surface.choose = func(PresentView) (string, []string) { refused("a presentation is open", true); return "cancel", nil }
	c.Action(0, "ask")
	q.drain(t)
	surface.choose = nil
	if len(surface.presented) != 1 {
		t.Fatalf("expected one presentation, got %d (status %q, alerts %v, pane %+v)", len(surface.presented), c.Frame(true).Status, surface.alerts, c.Frame(true).Panes[0])
	}
	c.Action(0, "about")
	q.drain(t)
	mustErrIf(t, c.Frame(true).Sheet == nil, "expected the About sheet")
	refused("a sheet is open", true)
	c.CloseSheet()
	q.drain(t)
	pane = c.Frame(true).Panes[0]
	c.OpenReorderRow(pane.Level, pane.Key, "b")
	q.drain(t)
	mustErrIf(t, c.Depth() != 2, "Beta did not open")
	c.Edit(1, "note", "Unsaved notes")
	surface.asking = func() { refused("a leave prompt is open", true) }
	c.Back()
	q.drain(t)
	surface.asking = nil
	if len(surface.prompts) != 1 || c.Depth() != 2 {
		t.Fatalf("expected the leave prompt to keep the detail: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}
	mustErrIf(t, moves != 0, "%d moves reached Go while work was pending", moves)
	pane = c.Frame(true).Panes[0]
	if pane.List.Selected != 1 || pane.List.MoveUp == nil || !c.MoveRow(*pane.List.MoveUp) {
		t.Fatalf("the idle list refused Beta's move: %+v", pane.List)
	}
	q.drain(t)
	mustErrIf(t, moves != 1, "the idle move reached Go %d times", moves)
	surface.answer = "discard"
	c.Back()
	q.drain(t)
	if c.Depth() != 1 {
		t.Fatalf("discarding the draft left depth %d", c.Depth())
	}
	blocked = true
	c.Action(0, "refresh")
	q.drain(t)
	mustErrIf(t, c.renderer.blocked(c.at(0).screen) == "", "the reread list is not blocked")
	refused("the screen needs a capability the renderer lacks", true)
	mustErrIf(t, moves != 1, "a blocked list moved a row: %d moves", moves)
}

func TestControllerListReorderKeepsSelectionAndDraft(t *testing.T) {
	app, c, surface, lists, pane := startGalleryReorder(t, true)
	if !pane.List.Reorder || pane.List.MoveUp != nil || pane.List.MoveDown != nil {
		t.Fatalf("initial list: %+v", pane.List)
	}
	c.PickReorderRow(pane.Level, pane.Key, "pack")
	c.OpenReorderRow(pane.Level, pane.Key, "pack")
	detail := c.at(pane.Level + 1)
	c.Edit(pane.Level+1, "note", "Draft kept during moves")
	pane = c.Frame(true).Panes[0]
	mustErrIf(t, pane.List.MoveUp == nil, "move up is missing for Pack")
	old := *pane.List.MoveUp
	c.Frame(false)
	mustErrIf(t, c.MoveRow(old), "a list hidden behind its detail admitted a move")
	c.Frame(true)
	mustErrIf(t, !c.MoveRow(old), "displayed move refused")
	frame := c.Frame(true)
	pane = frame.Panes[0]
	if list := pane.List; list.Selected != 0 || list.Rows[0].ID != "pack" || list.MoveUp != nil || list.MoveDown == nil {
		t.Fatalf("moved list: %+v", list)
	}
	mustErrIf(t, frame.Status != "Moved Pack supplies.", "move status %q, want the Gallery's announcement", frame.Status)
	mustErrIf(t, c.at(pane.Level+1) != detail || detail.row != 0 || !detail.dirty() || detail.values["note"] != "Draft kept during moves",
		"detail was replaced or lost edits: %+v", detail)
	mustErrIf(t, c.MoveRow(old) || c.PickReorderRow(pane.Level, lists.Key, "meet"), "stale frame move or old pane key was admitted")
	mustErrIf(t, !c.MoveRow(*pane.List.MoveDown), "move down was refused")
	pane = c.Frame(true).Panes[0]
	if pane.List.Selected != 1 || pane.List.Rows[1].ID != "pack" || detail.row != 1 {
		t.Fatalf("move down lost identity: list %+v, detail row %d", pane.List, detail.row)
	}
	if _, err := app.Dispatch(t.Context(), pane.Route, "move", map[string]string{"row": "meet", "moveBefore": "pack"}); err != nil {
		t.Fatal(err)
	}
	mustErrIf(t, !c.MoveRow(*pane.List.MoveUp), "the displayed move never reached Go for reauthorization")
	frame = c.Frame(true)
	pane = frame.Panes[0]
	if pane.List.Selected != 2 || pane.List.Rows[2].ID != "pack" || pane.List.MoveDown != nil || frame.Status == "" ||
		c.at(pane.Level+1) != detail || detail.values["note"] != "Draft kept during moves" || len(surface.alerts) != 0 {
		t.Fatalf("stale move did not refresh in place: list %+v, status %q, alerts %v", pane.List, frame.Status, surface.alerts)
	}
}

func TestHelloDowngradesLegacySectionedListAndReorder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rejected []nativeui.Capability
	}{
		{"rejects sectioned-list", []nativeui.Capability{nativeui.CapabilitySectionedList}},
		{"rejects list-reorder", []nativeui.Capability{nativeui.CapabilityListReorder}},
		{"rejects both", []nativeui.Capability{nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.New(t)
			app := appOf(f)
			var attempts []map[nativeui.Capability]nativeui.Support
			app.Command = func(payload string) (string, error) {
				var command nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &command))
				if command.Kind == "hello" && command.Hello != nil {
					attempts = append(attempts, maps.Clone(command.Hello.Capabilities))
					for _, cap := range tc.rejected {
						if _, ok := command.Hello.Capabilities[cap]; ok {
							encoded, err := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)}})
							return string(encoded), err
						}
					}
				}
				return f.Command(payload)
			}
			callerCaps := maps.Clone(testRenderer.Capabilities)
			callerCaps[nativeui.CapabilitySectionedList], callerCaps[nativeui.CapabilityListReorder] = nativeui.SupportAvailable, nativeui.SupportAvailable
			r := testRenderer
			r.Capabilities = callerCaps
			surface := &recorder{}
			c := NewController(r, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() { _ = c.Shutdown() })
			if !c.Started() || len(surface.alerts) != 0 || len(attempts) != len(tc.rejected)+1 {
				t.Fatalf("start: started=%v alerts=%v attempts=%d", c.Started(), surface.alerts, len(attempts))
			}
			finalCaps := attempts[len(attempts)-1]
			for _, cap := range tc.rejected {
				if _, ok := finalCaps[cap]; ok {
					t.Errorf("final hello still advertised %s: %v", cap, finalCaps)
				}
				if _, ok := c.renderer.Capabilities[cap]; ok {
					t.Errorf("controller renderer still advertises %s after downgrade", cap)
				}
			}
			mustErrIf(t, callerCaps[nativeui.CapabilitySectionedList] != nativeui.SupportAvailable || callerCaps[nativeui.CapabilityListReorder] != nativeui.SupportAvailable,
				"caller capability map was mutated: %v", callerCaps)
		})
	}
}

func TestControllerMoveAnyRow(t *testing.T) {
	_, c, _, _, pane := startGalleryReorder(t, false)
	mustErrIf(t, pane.List == nil || !pane.List.Reorder, "reorder list: %+v", pane.List)
	if got := pane.List.RowMoves["plan"]; got.Up != nil || got.Down == nil || got.Down.Row() != "plan" || got.Down.Neighbor() != "pack" || got.Down.MoveKey() != "moveAfter" {
		t.Fatalf("plan moves: %+v", got)
	}
	if got := pane.List.RowMoves["pack"]; got.Up == nil || got.Up.Neighbor() != "plan" || got.Up.MoveKey() != "moveBefore" || got.Down == nil || got.Down.Neighbor() != "meet" || got.Down.MoveKey() != "moveAfter" {
		t.Fatalf("pack moves: %+v", got)
	}
	if got := pane.List.RowMoves["meet"]; got.Up == nil || got.Up.Neighbor() != "pack" || got.Down != nil {
		t.Fatalf("meet moves (adjacent to disabled row): %+v", got)
	}
	if _, ok := pane.List.RowMoves["archived"]; ok {
		t.Fatalf("disabled row should have no moves: %+v", pane.List.RowMoves["archived"])
	}
	target := *pane.List.RowMoves["pack"].Up
	mustErrIf(t, !c.MoveAnyRow(target), "MoveAnyRow refused valid target")
	if after := c.Frame(false); after.Panes[0].List.Rows[0].ID != "pack" || after.Panes[0].List.Selected != 0 || after.Status != "Moved Pack supplies." {
		t.Fatalf("after MoveAnyRow: rows=%+v selected=%d status=%q", after.Panes[0].List.Rows, after.Panes[0].List.Selected, after.Status)
	}
	mustErrIf(t, c.MoveAnyRow(target), "stale MoveAnyRow target was admitted")
}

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
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Drafts: drafts})
	mustErr(t, err)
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
			frame.Panes[0].Table.Selected != want || field(frame.Panes[1].Form, "note").Value != "Unsaved stock note" || !c.stack[1].dirty() || len(surface.alerts) != 0 {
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
	mustErrIf(t, opens != previousOpens, "sort reopened the table")
	onRefresh = func() {
		stock = slices.Clone(stock)
		stock[1].Cells = []string{"20"}
	}
	c.Action(0, "refresh")
	assertFrame(0)
	mustErrIf(t, submitted != `["tape"]`, "sent %q after sorting", submitted)
	onRefresh = func() { stock = nil }
	c.Action(0, "refresh")
	assertFrame(-1)
	if got := c.Frame(true).Panes[0].Table; len(got.Rows) != 0 || got.Order != (nativeui.TableOrder{Column: "count", Descending: true}) {
		t.Fatalf("empty refreshed table: %+v", got)
	}
	mustErrIf(t, c.SelectTableRow(0, key, "tape"), "a stale row ID was accepted")
}

type tableFixture struct {
	c         *Controller
	key       string
	surface   *recorder
	rows      []nativeui.TableRow
	countSort nativeui.TableSortKind
	submitted []string
	onRefresh func() // runs in the refresh action, before the table is read again
}

func newTableFixture(t *testing.T) *tableFixture {
	t.Helper()
	f := &tableFixture{countSort: nativeui.TableSortInteger, rows: []nativeui.TableRow{
		{ID: "boxes", Cells: []string{"10"}, Destination: "/detail"},
		{ID: "tape", Cells: []string{"2"}, Destination: "/detail"},
		{ID: "labels", Cells: []string{"4"}, Destination: "/detail"},
		{ID: "glue", Cells: []string{"7"}, Destination: "/detail", Disabled: true},
	}}
	ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Stock", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
			Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "count", Label: "Count", Sort: f.countSort}},
				Rows: f.rows, Selection: &nativeui.Selection{Key: "stock"}}}, nil
	}, Actions: map[string]nativeui.Handle{"refresh": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		f.submitted = append(f.submitted, req.Values["stock"])
		if f.onRefresh != nil {
			f.onRefresh()
			f.onRefresh = nil
		}
		return nativeui.Result{}, nil
	}}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Stock note"}, nil
	}})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	app := App{Name: "Stock", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
	f.surface = &recorder{}
	f.c = NewController(renderer, app, f.surface, inline)
	f.c.Start(t.TempDir())
	f.key = f.c.Frame(true).Panes[0].Key
	return f
}

func (f *tableFixture) table() *TableView { return f.c.Frame(true).Panes[0].Table }

func (f *tableFixture) selectedID() string {
	if table := f.table(); table.Selected >= 0 {
		return table.Rows[table.Selected].ID
	}
	return ""
}

func TestTableInputWaitsForPromptsSheetsAndCapability(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Controller)
	}{
		{"leave prompt", func(c *Controller) { c.asking = true }},
		{"file prompt", func(c *Controller) { c.filePending = true }},
		{"sheet above", func(c *Controller) { c.sheetAt = 1 }},
		{"missing capability", func(c *Controller) {
			c.stack[0].screen.Requires = nil
			c.renderer.Capabilities = maps.Clone(c.renderer.Capabilities)
			delete(c.renderer.Capabilities, nativeui.CapabilityTable)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTableFixture(t)
			mustErrIf(t, !f.c.SelectTableRow(0, f.key, "boxes"), "an enabled row was refused before blocking")
			tc.block(f.c)
			mustErrLogIf(t, f.c.SelectTableRow(0, f.key, "tape"), "selection was accepted")
			f.c.SortTable(0, f.key, "count")
			f.c.OpenTableRow(0, f.key, "tape")
			s := f.c.stack[0]
			if s.tableOrder != (nativeui.TableOrder{}) || len(s.picked) != 1 || s.picked[0] != "boxes" || len(f.c.stack) != 1 {
				t.Fatalf("blocked input changed the table: order %+v, picked %v, %d screens", s.tableOrder, s.picked, len(f.c.stack))
			}
		})
	}
}

func TestTableWithoutCapabilityIsNotMappedOrNavigable(t *testing.T) {
	f := newTableFixture(t)
	screen := f.c.stack[0].screen
	screen.Requires = nil
	renderer := f.c.renderer
	mustErrIf(t, !f.c.navigable(screen) || renderer.mapScreen(screen, screenMedia{}, nativeui.TableOrder{}, nil).Table == nil,
		"a table with the capability is not shown beside its details")
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	delete(renderer.Capabilities, nativeui.CapabilityTable)
	f.c.renderer = renderer
	mustErrLogIf(t, f.c.navigable(screen), "a renderer without tables offers master-detail for one")
	if pane := renderer.mapScreen(screen, screenMedia{}, nativeui.TableOrder{}, nil); pane.Table != nil {
		t.Error("a renderer without tables mapped one")
	}
}

func TestTableRefusesDisabledRows(t *testing.T) {
	f := newTableFixture(t)
	mustErrIf(t, f.c.SelectTableRow(0, f.key, "glue") || len(f.c.stack[0].picked) != 0, "a disabled row was selected")
	f.c.OpenTableRow(0, f.key, "glue")
	mustErrIf(t, len(f.c.stack) != 1 || len(f.c.stack[0].picked) != 0, "a disabled row was opened")
	mustErrIf(t, f.c.SelectTableRow(0, f.key, "missing"), "an unknown row was selected")
}

func TestTableOpenWaitsWhileBusy(t *testing.T) {
	f := newTableFixture(t)
	f.c.busy = true
	f.c.OpenTableRow(0, f.key, "tape")
	if len(f.c.stack) != 1 || f.c.waiting == nil {
		t.Fatalf("a busy controller opened the row: %d screens", len(f.c.stack))
	}
	f.c.busy = false
	waiting := f.c.waiting
	f.c.waiting = nil
	waiting()
	if len(f.c.stack) != 2 || f.c.stack[1].rowID != "tape" || f.selectedID() != "tape" {
		t.Fatalf("the deferred open did not run: %d screens", len(f.c.stack))
	}
	detail := f.c.stack[1]
	f.c.OpenTableRow(0, f.key, "tape")
	mustErrIf(t, len(f.c.stack) != 2 || f.c.stack[1] != detail, "reopening the open row replaced its detail")
}

func TestTableRefreshDropsStaleSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		open   bool
		change func(rows []nativeui.TableRow) []nativeui.TableRow
	}{
		{"removed", false, func(rows []nativeui.TableRow) []nativeui.TableRow { return rows[1:] }},
		{"disabled", false, func(rows []nativeui.TableRow) []nativeui.TableRow {
			rows[0].Disabled = true
			return rows
		}},
		{"removed while open", true, func(rows []nativeui.TableRow) []nativeui.TableRow { return rows[1:] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTableFixture(t)
			if tc.open {
				f.c.OpenTableRow(0, f.key, "boxes")
				mustErrIf(t, len(f.c.stack) != 2, "row did not open")
			} else if !f.c.SelectTableRow(0, f.key, "boxes") {
				t.Fatal("enabled row refused")
			}
			f.onRefresh = func() { f.rows = tc.change(append([]nativeui.TableRow(nil), f.rows...)) }
			f.c.Action(0, "refresh")
			f.c.Action(0, "refresh")
			mustErrIf(t, len(f.submitted) != 2 || f.submitted[0] != `["boxes"]` || f.submitted[1] != `[]`, "submitted %q, want the old row and then none", f.submitted)
			if f.selectedID() != "" || len(f.c.stack[0].picked) != 0 || len(f.surface.alerts) != 0 {
				t.Fatalf("stale selection kept: %v, alerts %v", f.c.stack[0].picked, f.surface.alerts)
			}
		})
	}
}

func TestTableRefreshKeepsOrderOnlyWhileSortable(t *testing.T) {
	f := newTableFixture(t)
	f.c.SortTable(0, f.key, "count")
	f.c.SelectTableRow(0, f.key, "tape")
	f.c.Action(0, "refresh")
	if got := f.table(); got.Order != (nativeui.TableOrder{Column: "count"}) || f.selectedID() != "tape" {
		t.Fatalf("refresh lost the order or selection: %+v", got)
	}
	f.countSort = ""
	f.c.Action(0, "refresh")
	if got := f.table(); got.Order != (nativeui.TableOrder{}) || got.Rows[0].ID != "boxes" || f.selectedID() != "tape" {
		t.Fatalf("an unsortable column kept its order: %+v", got)
	}
}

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
	mustErrIf(t, !c.ToggleGridItem(0, key, "beta") || c.ToggleGridItem(0, key, "locked") || c.Depth() != 1, "grid selection admitted the wrong item or opened details")
	c.OpenGridItem(0, key, "beta")
	if frame := c.Frame(true); len(frame.Panes) != 2 || frame.Panes[0].List.Selected != 2 {
		t.Fatalf("opened the wrong detail: %+v", frame)
	}
	c.Action(0, "reflow")
	list := c.Frame(true).Panes[0].List
	if list.Grid.Key != key || list.Grid.Columns != 3 || list.GridFocusIndex() != 3 || list.Selected != 3 || !slices.Equal(list.Chosen, []int{3}) || list.Rows[3].ID != "beta" {
		t.Fatalf("grid after reorder: %+v, layout %+v", list, list.Grid)
	}
	c.Action(0, "gridCount")
	mustErrIf(t, f.Counted != `["beta"]`, "action received %q", f.Counted)
	c.OpenGridItem(0, key+1, "gamma")
	if pane := c.Frame(false).Panes[0]; pane.Route != "/row/r1" {
		t.Fatalf("stale grid action opened %s", pane.Route)
	}
}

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
	mustErrIf(t, !(RowView{Selectable: true}).GridFocusable() || !(RowView{Enabled: true}).GridFocusable() || (RowView{}).GridFocusable(),
		"a tile is focusable when it opens or can be selected")
	list := &ListView{Rows: gridTiles(), Selected: 5, Grid: &GridView{Columns: 3, Focused: "h"}}
	if got := list.GridFocusIndex(); got != 7 {
		t.Fatalf("remembered focus: got %d, want 7", got)
	}
	list.Grid.Focused = "e"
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
		{2000, 3, 3},
		{2000, 6, 6},
		{448, 6, 3},
		{447, 6, 2},
		{100, 6, 1},
		{0, 4, 1},
		{-50, 4, 1},
		{152, 1, 1},
		{1000, 1, 1},
		{1000, 10, 6},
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
	mustErrIf(t, c.ToggleGridItem(0, key, "beta") || len(c.stack[0].picked) != 0, "a grid without selection toggled a tile")
}

func TestGridFindsTheOpenTileByIDAfterReorder(t *testing.T) {
	c, _, key := gridController(t, "/grid/open")
	c.OpenGridItem(0, key, "alpha")
	mustErrIf(t, len(c.stack) != 2 || c.stack[1].rowID != "alpha", "alpha did not open: %d screens", len(c.stack))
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
	mustErrIf(t, len(c.stack) != 1 || c.waiting == nil, "a busy controller opened the tile")
	c.busy = false
	c.Action(0, "reflow")
	list := c.Frame(true).Panes[0].List
	if len(c.stack) != 2 || c.stack[1].rowID != "alpha" || list.Selected < 0 || list.Rows[list.Selected].ID != "alpha" {
		t.Fatalf("deferred open chose %d: %+v", list.Selected, list.Rows)
	}
}

func TestGridDimensionLimits(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	for _, c := range []struct{ w, n, i, g, left, size int }{
		{101, 3, 0, 4, 0, 31}, {101, 3, 2, 4, 70, 31}, {100, 3, 1, 4, 34, 31},
		{100, 0, 0, 4, 0, 0}, {100, 2, 2, 4, 0, 0}, {100, 2, -1, 4, 0, 0}, {100, 2, 0, -1, 0, 0},
		{100, 3, 1, maxInt, 0, 0}, {maxInt, 2, 1, 0, maxInt / 2, maxInt/2 + 1}, {maxInt, maxInt, maxInt - 1, 0, maxInt - 1, 1},
	} {
		if x, w := GridSlot(c.w, c.n, c.i, c.g); x != c.left || w != c.size {
			t.Errorf("slot %+v produced %d,%d", c, x, w)
		}
	}
	if GridExtent(1, 0, 1, 0) != 0 || GridExtent(maxInt, 2, 2, 1) != maxInt || GridExtent(5, 2, 10, 3) != 36 || GridColumns(maxInt, 3) != 3 {
		t.Fatal("invalid grid dimensions")
	}
}
