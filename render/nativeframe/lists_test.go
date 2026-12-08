package nativeframe

import (
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// rowsTab opens the fixture's Rows tab and returns its list.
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
	if list.Search == nil || list.Search.Key != "q" || list.Search.Placeholder != "Search rows" {
		t.Errorf("search: %+v", list.Search)
	}
	if len(list.Filters) != 1 || list.Filters[0].Key != "parity" || len(list.Filters[0].Options) != 2 {
		t.Errorf("filters: %+v", list.Filters)
	}
	if list.More != "Load more" || !list.Multiple || list.Maximum != 2 || len(list.Rows) != 2 {
		t.Errorf("list: more %q, multiple %v, maximum %d, rows %d", list.More, list.Multiple, list.Maximum, len(list.Rows))
	}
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
	// Only the query goes: no selection, no row.
	sent := f.Queries[len(f.Queries)-1]
	for key := range sent {
		if key != "q" && key != "parity" && key != "page" {
			t.Errorf("open sent %q", key)
		}
	}
}

func TestNewerQueryReplacesOneInFlight(t *testing.T) {
	f, c, _, q := queued(t)
	c.OpenTab(2)
	q.drain(t)
	opened := len(f.Queries)
	c.Query(0, "q", "Row 1")
	c.Query(0, "q", "Row 2") // while the first is read
	c.Query(0, "q", "Row 3") // replaces the waiting one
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
	// The same value again opens nothing.
	opened := len(f.Queries)
	c.Query(0, "parity", "even")
	if len(f.Queries) != opened {
		t.Error("an unchanged filter opened the list again")
	}
}

func TestMultipleSelection(t *testing.T) {
	f, c, _ := started(t)
	rowsTab(t, c)
	c.LoadMore(0)
	if !c.Select(0, []int{1, 0}) || !slices.Equal(c.stack[0].picked, []string{"r1", "r2"}) {
		t.Fatalf("picked %v", c.stack[0].picked)
	}
	// Past the maximum: refused, and the selection stays.
	if c.Select(0, []int{0, 1, 2}) || !slices.Equal(c.stack[0].picked, []string{"r1", "r2"}) || !strings.Contains(c.Frame(false).Status, "up to 2") {
		t.Fatalf("over the maximum: picked %v, status %q", c.stack[0].picked, c.Frame(false).Status)
	}
	// The action receives the sorted IDs; the reload after it keeps them.
	c.Action(0, "count")
	if f.Counted != `["r1","r2"]` {
		t.Fatalf("counted %q", f.Counted)
	}
	if list := c.Frame(false).Panes[0].List; !slices.Equal(list.Chosen, []int{0, 1}) || len(list.Rows) != 4 {
		t.Fatalf("after reload: chosen %v, rows %d", list.Chosen, len(list.Rows))
	}
	// Nothing selected sends an empty array.
	c.Select(0, nil)
	c.Action(0, "count")
	if f.Counted != `[]` {
		t.Errorf("counted %q", f.Counted)
	}
}

func TestSelectionBesideTheDetail(t *testing.T) {
	_, c, surface := started(t)
	rowsTab(t, c)
	// A narrow window keeps the list, so a second row can be picked.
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
	if len(surface.alerts) != 0 {
		t.Errorf("alerts %v", surface.alerts)
	}
}

func TestPresentViewDefaults(t *testing.T) {
	confirm := nativeui.Presentation{Title: "Delete?", Dismissible: true, Choices: []nativeui.PresentationChoice{
		{ID: "delete", Label: "Delete", Role: "destructive"}, {ID: "keep", Label: "Keep", Role: "cancel"}}}
	view := presentView(confirm, "", nil)
	if view.Default != 1 || view.Buttons[view.Default].ID != "keep" || view.Cancel != "keep" || !view.Cancellable {
		t.Fatalf("confirmation: %+v", view)
	}
	// With no cancel choice, a dismissible presentation gains Cancel.
	alert := nativeui.Presentation{Dismissible: true, Choices: []nativeui.PresentationChoice{{ID: "erase", Label: "Erase", Role: "destructive"}, {ID: "later", Label: "Later"}}}
	view = presentView(alert, "", nil)
	if len(view.Buttons) != 3 || view.Buttons[2].Label != "Cancel" || view.Buttons[view.Default].Destructive || view.Buttons[view.Default].ID != "" {
		t.Fatalf("dismissible: %+v", view)
	}
	// Not dismissible: the first safe choice is the default.
	alert.Dismissible = false
	view = presentView(alert, "", nil)
	if view.Default != 1 || view.Cancellable {
		t.Fatalf("not dismissible: %+v", view)
	}
	// A destructive choice is never the default, even alone.
	alone := nativeui.Presentation{Choices: []nativeui.PresentationChoice{{ID: "erase", Label: "Erase", Role: "destructive"}}}
	if view = presentView(alone, "", nil); view.Default != -1 {
		t.Fatalf("lone destructive choice is the default: %+v", view)
	}
	// A disabled option shows why.
	single := nativeui.Presentation{Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}},
		Selection: &nativeui.Selection{Options: []nativeui.SelectionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B", Detail: "Sold out", Disabled: true}}, Selected: []string{"a"}, Max: 1}}
	view = presentView(single, "", nil)
	if view.Multiple || view.Options[1].Label != "B · Sold out" || !view.Options[1].Disabled || !slices.Equal(view.Picked, []string{"a"}) {
		t.Fatalf("single: %+v", view)
	}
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
	// Cancelling runs nothing.
	surface.choose = nil
	c.Action(0, "ask")
	if len(surface.presented) != 2 || len(f.Answers) != 1 || c.Busy() || len(surface.alerts) != 0 {
		t.Fatalf("cancel: answers %+v, busy %v, alerts %v", f.Answers, c.Busy(), surface.alerts)
	}
}

func TestRefusedAnswerAsksAgainWithTheReason(t *testing.T) {
	f, c, surface := started(t)
	rowsTab(t, c)
	answers := [][]string{{}, {"red"}} // none violates the minimum of one
	surface.choose = func(view PresentView) (string, []string) {
		answer := answers[0]
		answers = answers[1:]
		return "ok", answer
	}
	c.Action(0, "pick")
	if len(surface.presented) != 2 {
		t.Fatalf("presented %d times", len(surface.presented))
	}
	again := surface.presented[1]
	if again.Warning == "" || !again.Multiple || len(again.Picked) != 0 || !again.Options[2].Disabled {
		t.Fatalf("asked again: %+v", again)
	}
	if len(f.Answers) != 1 || !slices.Equal(f.Answers[0].Selected, []string{"red"}) || c.Busy() {
		t.Fatalf("answers %+v", f.Answers)
	}
}

func TestSheets(t *testing.T) {
	f, c, surface := started(t)
	c.Frame(true)
	c.OpenRow(0, 0) // a note beside the list
	c.OpenTab(2)
	c.Action(0, "sheet")
	frame := c.Frame(true)
	if frame.Sheet == nil || frame.Sheet.Pane.Heading != "New list" || frame.Sheet.Dismiss != "Cancel" || frame.Sheet.Pane.CanGoBack {
		t.Fatalf("sheet: %+v", frame.Sheet)
	}
	if frame.Panes[0].Heading != "Rows" {
		t.Errorf("the window shows %q under the sheet", frame.Panes[0].Heading)
	}
	// Tabs do not change under a sheet.
	c.OpenTab(0)
	if c.stack[0].screen.Route != "/rows" {
		t.Fatal("a tab opened under the sheet")
	}

	// A second screen inside the sheet, Back, then pop to the form.
	c.Action(1, "next")
	if frame = c.Frame(true); frame.Sheet == nil || frame.Sheet.Pane.Heading != "More" || !frame.Sheet.Pane.CanGoBack || frame.Sheet.Dismiss != "Close" {
		t.Fatalf("pushed in the sheet: %+v", frame.Sheet)
	}
	c.Back()
	if frame = c.Frame(true); frame.Sheet == nil || frame.Sheet.Pane.Heading != "New list" {
		t.Fatalf("back in the sheet: %+v", frame.Sheet)
	}
	c.Back() // at the sheet's first screen Back does nothing
	if c.Frame(true).Sheet == nil {
		t.Fatal("Back closed the sheet")
	}

	// Cancel with unsaved changes asks; Keep Editing stays.
	c.Edit(1, "name", "Errands")
	surface.answer = ""
	c.CloseSheet()
	if len(surface.prompts) != 1 || c.Frame(true).Sheet == nil {
		t.Fatalf("cancel: prompts %d", len(surface.prompts))
	}
	// Create dismisses the sheet and shows its announcement.
	c.Action(1, "done")
	if frame = c.Frame(true); frame.Sheet != nil || f.Applied["name"] != "Errands" || !strings.Contains(frame.Status, "List created") || c.Depth() != 1 {
		t.Fatalf("done: sheet %v, applied %v, status %q, depth %d", frame.Sheet, f.Applied, frame.Status, c.Depth())
	}

	// A sheet opened from the detail beside the list returns to it.
	c.OpenRow(0, 0)
	c.Action(1, "sheet")
	c.Edit(2, "name", "Shelf")
	c.Action(2, "done")
	if frame = c.Frame(true); frame.Sheet != nil || c.Depth() != 2 || c.stack[1].screen.Route != "/row/r1" {
		t.Fatalf("sheet from the detail: depth %d, sheet %v", c.Depth(), frame.Sheet != nil)
	}
	c.Back()

	// Dismiss from the second screen closes the whole sheet; Discard
	// lets the form go.
	c.Action(0, "sheet")
	c.Action(1, "next")
	c.Edit(1, "name", "Chores") // the form under the second screen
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
	c.OpenRow(0, 0) // clicked while the action runs
	q.drain(t)
	if c.sheetAt != 1 || c.Depth() != 2 || c.stack[1].screen.Route != "/sheet" {
		t.Fatalf("sheetAt %d, depth %d, top %q", c.sheetAt, c.Depth(), c.stack[len(c.stack)-1].screen.Route)
	}
	c.OpenRow(0, 1) // the window under the sheet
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
	c.Select(0, []int{0, 1}) // while the detail's action runs
	if c.Depth() != 2 {
		t.Fatal("the detail closed under its own action")
	}
	q.drain(t)
	if c.sheetAt != 2 || c.stack[1].screen.Route != "/row/r1" || len(surface.alerts) != 0 {
		t.Fatalf("sheetAt %d, depth %d, alerts %v", c.sheetAt, c.Depth(), surface.alerts)
	}
	// Without an action in flight the detail closes once the queued
	// selection runs.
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
	// A wide window opens the saved item beside the list.
	c.Frame(true)
	c.Action(1, "sheet")
	c.Edit(2, "name", "Shelf")
	c.Action(2, "save")
	if c.Depth() != 2 || c.stack[1].screen.Route != "/row/r2" {
		t.Fatalf("wide: depth %d, top %q", c.Depth(), c.stack[len(c.stack)-1].screen.Route)
	}
	// Its row is picked, as picking one row opens it.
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
		surface.fire() // the search timer runs inside the prompt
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
