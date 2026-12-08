package windows

import (
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// waitFor pumps w until ok holds, for work that waits on a timer.
func waitFor(t *testing.T, w *window, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
		pump(t, w)
	}
}

func selectedRows(list uintptr) []int {
	var rows []int
	for row := -1; ; {
		row = int(int32(send(list, lvmGetNextItem, uintptr(row), lvisSelected)))
		if row < 0 {
			return rows
		}
		rows = append(rows, row)
	}
}

func click(w *window, hwnd uintptr, b *button) {
	send(hwnd, wmCommand, uintptr(b.id), b.hwnd)
}

func TestWindowListQueries(t *testing.T) {
	f, w, list := setup(t)
	p0 := w.panes[0]
	w.controller.OpenTab(2)
	pump(t, w)
	if !shown(p0.search) || !shown(p0.filter.hwnd) || !shown(p0.loadMore.hwnd) || windowText(p0.loadMore.hwnd) != "Load more" {
		t.Fatalf("query controls: search %v, filter %v, load more %v", shown(p0.search), shown(p0.filter.hwnd), shown(p0.loadMore.hwnd))
	}
	if count := send(list, lvmGetItemCount, 0, 0); count != 2 || p0.cue != "Search rows" {
		t.Fatalf("rows %d, cue %q", count, p0.cue)
	}

	// Typing searches once it pauses, from the first page.
	opened := len(f.Queries)
	setFocus.Call(p0.search)
	typeText(p0.search, "Row 3")
	waitFor(t, w, func() bool { return len(f.Queries) > opened })
	if q := f.Queries[len(f.Queries)-1]; q["q"] != "Row 3" || q["page"] != "" || send(list, lvmGetItemCount, 0, 0) != 1 || shown(p0.loadMore.hwnd) {
		t.Fatalf("search: %v, rows %d", q, send(list, lvmGetItemCount, 0, 0))
	}
	if windowText(p0.search) != "Row 3" || focused() != p0.search {
		t.Errorf("the search box shows %q, keeps focus %v", windowText(p0.search), focused() == p0.search)
	}

	// Load More asks for the next page.
	typeText(p0.search, "")
	waitFor(t, w, func() bool { return send(list, lvmGetItemCount, 0, 0) == 2 })
	click(w, w.hwnd, p0.loadMore)
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["page"] != "4" || send(list, lvmGetItemCount, 0, 0) != 4 {
		t.Fatalf("load more: %v, rows %d", q, send(list, lvmGetItemCount, 0, 0))
	}

	// The Filter menu's items, and what each one chooses.
	view := w.controller.Frame(true).Panes[0].List
	items := filterMenuItems(view)
	if len(items) != 1 || len(items[0]) != 2 || !items[0][0].checked || items[0][1].checked {
		t.Fatalf("filter items %+v", items)
	}
	key, value, ok := filterChoice(view, items[0][1].id)
	if !ok || key != "parity" || value != "even" {
		t.Fatalf("filter choice %q=%q %v", key, value, ok)
	}
	if _, _, ok := filterChoice(view, 5*filterMenuStride+1); ok {
		t.Error("an unknown menu item chose a filter")
	}
	toggle := &nativeframe.ListView{Filters: []nativeframe.FieldView{{Key: "open", Kind: "toggle", Value: "true"}}}
	if key, value, _ := filterChoice(toggle, filterMenuItems(toggle)[0][0].id); key != "open" || value != "false" {
		t.Errorf("toggle choice %q=%q", key, value)
	}
	w.controller.Query(0, key, value) // as the menu does
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["parity"] != "even" || q["page"] != "" {
		t.Fatalf("filter: %v", q)
	}

	// A reply that arrives while newer typing waits for the search delay
	// leaves that typing in the box.
	setFocus.Call(p0.search)
	typeText(p0.search, "Row 6")
	w.controller.Query(0, "parity", "")
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["parity"] != "" || windowText(p0.search) != "Row 6" {
		t.Fatalf("reply over newer typing: %v, box %q", q, windowText(p0.search))
	}
	waitFor(t, w, func() bool { return f.Queries[len(f.Queries)-1]["q"] == "Row 6" })
}

func TestWindowMultipleSelection(t *testing.T) {
	f, w, list := setup(t)
	w.controller.OpenTab(2)
	pump(t, w)
	click(w, w.hwnd, w.panes[0].loadMore)
	pump(t, w)

	// One row opens beside the list; a second shows the count.
	selectListRow(list, 0)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("one row: depth %d", w.controller.Depth())
	}
	selectListRow(list, 1)
	pump(t, w)
	if got := pickedAt(w, 0); !slices.Equal(got, []string{"r1", "r2"}) || w.controller.Depth() != 1 || windowText(w.placeholder) != "2 items selected" {
		t.Fatalf("two rows: picked %v, depth %d, placeholder %q", got, w.controller.Depth(), windowText(w.placeholder))
	}
	// A third is more than the list allows.
	selectListRow(list, 2)
	pump(t, w)
	if got := selectedRows(list); !slices.Equal(got, []int{0, 1}) || windowText(w.status) != "You can select up to 2 items." {
		t.Fatalf("over the maximum: rows %v, status %q", got, windowText(w.status))
	}
	w.controller.Action(0, "count")
	pump(t, w)
	if f.Counted != `["r1","r2"]` {
		t.Fatalf("count received %q", f.Counted)
	}

	// In a narrow window a click only selects; activating the row opens it.
	selectListRow(list, -1)
	pump(t, w)
	resizeEP(w, 560, 600)
	pump(t, w)
	selectListRow(list, 0)
	listNotify(w, list, nmClick, 0)
	pump(t, w)
	if w.controller.Depth() != 1 || !slices.Equal(pickedAt(w, 0), []string{"r1"}) {
		t.Fatalf("narrow click: depth %d, picked %v", w.controller.Depth(), pickedAt(w, 0))
	}
	listNotify(w, list, lvnItemActivate, 0)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("narrow activate: depth %d", w.controller.Depth())
	}
}

func TestWindowSheet(t *testing.T) {
	f, w, _ := setup(t)
	var asked int
	answer := ""
	w.ask = func(nativeframe.LeavePrompt) string { asked++; return answer }
	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "sheet")
	pump(t, w)
	s := w.sheet
	if s == nil || !shown(s.hwnd) || s.owner != w {
		t.Fatal("no sheet window")
	}
	if enabled, _, _ := isWindowEnabledProc.Call(w.hwnd); enabled != 0 {
		t.Error("the window stays enabled under the sheet")
	}
	if s.sheetLabels() != "Next|Rows|Save as row 2|Create|Cancel" || s.sheetDefault == nil || s.sheetDefault.label != "Create" || windowText(s.hwnd) != "New list" {
		t.Fatalf("buttons %q, caption %q", s.sheetLabels(), windowText(s.hwnd))
	}
	// Next pushes a second screen inside the sheet, with Back.
	click(w, s.hwnd, s.sheetButtons[0])
	pump(t, w)
	if s.sheetLabels() != "Back|Back to the form|Close all|Close" || s.sheetDefault == nil || s.sheetDefault.label != "Close" {
		t.Fatalf("second screen: %q", s.sheetLabels())
	}
	click(w, s.hwnd, s.sheetButtons[0]) // Back
	pump(t, w)
	if s.sheetLabels() != "Next|Rows|Save as row 2|Create|Cancel" {
		t.Fatalf("back: %q", s.sheetLabels())
	}
	typeText(control(t, s.panes[0], "name"), "Errands")
	pump(t, w)

	// Escape asks before it drops the typing; Keep Editing stays.
	send(s.hwnd, wmCommand, 2, 0) // IDCANCEL
	pump(t, w)
	if asked != 1 || w.sheet != s || windowText(control(t, s.panes[0], "name")) != "Errands" {
		t.Fatalf("escape: asked %d", asked)
	}
	// Create runs, closes the sheet and enables the window again.
	click(w, s.hwnd, s.sheetDefault)
	pump(t, w)
	if w.sheet != nil || f.Applied["name"] != "Errands" {
		t.Fatalf("create: sheet %v, applied %v", w.sheet != nil, f.Applied)
	}
	if enabled, _, _ := isWindowEnabledProc.Call(w.hwnd); enabled == 0 {
		t.Error("the window stays disabled")
	}

	// Closing the sheet's window with nothing typed just closes it.
	w.controller.Action(0, "sheet")
	pump(t, w)
	send(w.sheet.hwnd, wmClose, 0, 0)
	pump(t, w)
	if w.sheet != nil || asked != 1 || active != w {
		t.Fatalf("close: sheet %v, asked %d", w.sheet != nil, asked)
	}
}

func TestWindowPresentation(t *testing.T) {
	f, w, _ := setup(t)
	var shown []nativeframe.PresentView
	w.present = func(view nativeframe.PresentView) (string, []string) {
		shown = append(shown, view)
		if view.Multiple {
			return "ok", []string{"red"}
		}
		return "delete", nil
	}
	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "ask")
	pump(t, w)
	w.controller.Action(0, "pick")
	pump(t, w)
	if len(shown) != 2 || len(f.Answers) != 2 || f.Answers[0].Choice != "delete" || !slices.Equal(f.Answers[1].Selected, []string{"red"}) {
		t.Fatalf("shown %d, answers %+v", len(shown), f.Answers)
	}
	if shown[0].Default >= 0 && shown[0].Buttons[shown[0].Default].Destructive {
		t.Error("the destructive choice is the default")
	}
	if windowText(w.status) != "Colors chosen" {
		t.Errorf("status %q", windowText(w.status))
	}
}

func pickedAt(w *window, level int) []string {
	state, _ := w.controller.State(level)
	return state.Picked
}
