package linux

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// recorder is a nativeframe.Surface that keeps what the controller asks
// for: timers to run later, the leave questions with a set answer, and
// presentations with a set answer.
type recorder struct {
	alerts  []string
	timers  []func()
	asked   int
	keep    string // the answer to a leave question
	present []nativeframe.PresentView
	choose  func(nativeframe.PresentView) (string, []string)
}

func (r *recorder) Changed()             {}
func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }
func (r *recorder) Ask(_ nativeframe.LeavePrompt, answer func(string)) {
	r.asked++
	answer(r.keep)
}
func (r *recorder) After(_ time.Duration, run func()) func() {
	r.timers = append(r.timers, run)
	i := len(r.timers) - 1
	return func() { r.timers[i] = nil }
}
func (r *recorder) Present(v nativeframe.PresentView, answer func(string, []string)) {
	r.present = append(r.present, v)
	if r.choose != nil {
		answer(r.choose(v))
	}
}

// flush runs the timers waiting, such as a search's.
func (r *recorder) flush() {
	timers := r.timers
	r.timers = nil
	for _, run := range timers {
		if run != nil {
			run()
		}
	}
}

func startedFixture(t *testing.T) (*nativeframe.Controller, *recorder, *framefixture.Fixture) {
	t.Helper()
	f := framefixture.New(t)
	r := &recorder{}
	app := nativeframe.App{Name: "Fixture", ID: "dev.gofastr.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	c := nativeframe.NewController(renderer, app, r, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("start: alerts %v", r.alerts)
	}
	return c, r, f
}

func titles(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Title)
	}
	return out
}

// TestListQueryKeepsWidgets searches, filters, loads a page and selects
// rows through the controller, as the window reports them, and checks
// that each new list is the same list read again with the same shape, so
// the window keeps its search entry, filters and list widget.
func TestListQueryKeepsWidgets(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	list := mapFrame(c.Frame(false)).Content
	if list.Route != "/rows" || list.Search == nil || list.Search.Placeholder != "Search rows" || list.More != "Load more" || !list.Multiple {
		t.Fatalf("rows list: %+v", list)
	}
	if len(list.Filters) != 1 || list.Filters[0].Kind != "select" || list.Filters[0].Label != "Show" || len(list.Filters[0].Options) != 2 {
		t.Fatalf("filters: %+v", list.Filters)
	}
	if got := titles(list.Rows); !slices.Equal(got, []string{"Row 1", "Row 2"}) || !list.Rows[0].Selectable {
		t.Fatalf("first page: %+v", list.Rows)
	}
	step := func(name string) content {
		t.Helper()
		next := mapFrame(c.Frame(false)).Content
		if next.Key != list.Key && !next.requeries(list) {
			t.Fatalf("%s: a new screen, not the list read again: %+v", name, next)
		}
		if !sameShape(next, list) {
			t.Fatalf("%s changed the list's shape:\n%+v\n%+v", name, next.shape(), list.shape())
		}
		list = next
		return next
	}

	// Typing waits for the pause before it searches.
	c.Search(list.Level, "Row 1")
	if got := step("typing"); got.Search.Value != "" || len(got.Rows) != 2 {
		t.Fatalf("searched before the pause: %+v", got)
	}
	r.flush()
	got := step("search")
	if got.Search.Value != "Row 1" || !slices.Equal(titles(got.Rows), []string{"Row 1"}) || got.More != "" {
		t.Fatalf("search results: %+v", got)
	}
	c.Search(list.Level, "")
	r.flush()
	if got = step("cleared search"); len(got.Rows) != 2 || got.More == "" {
		t.Fatalf("cleared search: %+v", got)
	}

	// Load More adds rows at the end, which the window splices in.
	before := got.Rows
	c.LoadMore(list.Level)
	got = step("next page")
	if !slices.Equal(titles(got.Rows), []string{"Row 1", "Row 2", "Row 3", "Row 4"}) || got.Loading {
		t.Fatalf("next page: %+v", got)
	}
	if at, removed, added := spliceRange(before, got.Rows); at != 2 || removed != 0 || len(added) != 2 {
		t.Errorf("next page splice: %d %d %+v", at, removed, added)
	}

	// Two rows selected stay selected when a filter reads the list again,
	// where they are still listed.
	if !c.Select(list.Level, []int{1, 3}) {
		t.Fatal("select refused")
	}
	if got = step("selection"); !slices.Equal(got.Chosen, []int{1, 3}) || got.Key != list.Key {
		t.Fatalf("selection: %+v", got)
	}
	if c.Select(list.Level, []int{0, 1, 3}) {
		t.Error("a third row was selected beyond the maximum")
	}
	if v := mapFrame(c.Frame(false)); !slices.Equal(v.Content.Chosen, []int{1, 3}) || !strings.Contains(v.Status, "up to 2") {
		t.Errorf("over the maximum: %+v %q", v.Content.Chosen, v.Status)
	}
	c.Query(list.Level, "parity", "even")
	got = step("filter")
	if got.Filters[0].Value != "even" || !slices.Equal(titles(got.Rows), []string{"Row 2", "Row 4"}) || !slices.Equal(got.Chosen, []int{0, 1}) {
		t.Fatalf("filtered: %+v", got)
	}
	// The list's actions get the selected row IDs.
	c.Action(list.Level, "count")
	if f.Counted != `["r2","r4"]` {
		t.Errorf("count got %q", f.Counted)
	}
	if got = step("after the action"); !slices.Equal(got.Chosen, []int{0, 1}) {
		t.Errorf("selection after the action: %+v", got.Chosen)
	}
}

// TestSheetDrawsOverTheList opens the fixture's sheet, a form, over the
// rows list and checks the sheet and the window under it, the question
// before closing it with unsaved changes, a screen pushed inside it, and
// its primary action.
func TestSheetDrawsOverTheList(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	c.Action(0, "sheet")
	v := mapFrame(c.Frame(false))
	s := v.Sheet
	if s == nil || s.Title != "New list" || s.Dismiss != "Cancel" || s.Back || s.Content.Form == nil {
		t.Fatalf("sheet: %+v", s)
	}
	if got := ids(s.Buttons); !slices.Equal(got, []string{"done"}) || !s.Buttons[0].Suggested || !slices.Equal(ids(s.Menu), []string{"next", "list", "save"}) {
		t.Errorf("sheet actions: %+v %+v", s.Buttons, s.Menu)
	}
	if !v.TabsLocked || v.Content.Route != "/rows" || !v.Content.List || v.Title != "Rows" {
		t.Errorf("window under the sheet: %+v", v)
	}
	if key := s.Content.Form.focusField(); key != "name" {
		t.Errorf("sheet focus %q", key)
	}

	// Next pushes a screen inside the sheet, which goes back within it.
	c.Action(s.Content.Level, "next")
	if v = mapFrame(c.Frame(false)); v.Sheet == nil || !v.Sheet.Back || v.Sheet.Title != "More" || v.Sheet.Dismiss != "Close" {
		t.Fatalf("second sheet screen: %+v", v.Sheet)
	}
	c.Back()
	if v = mapFrame(c.Frame(false)); v.Sheet == nil || v.Sheet.Back || v.Sheet.Content.Form == nil {
		t.Fatalf("back in the sheet: %+v", v.Sheet)
	}

	// Closing with unsaved changes asks; keeping on editing keeps the
	// sheet and the typing.
	c.Edit(v.Sheet.Content.Level, "name", "Groceries")
	c.CloseSheet()
	if v = mapFrame(c.Frame(false)); r.asked != 1 || v.Sheet == nil || valueOf(v.Sheet.Content.Form, "name") != "Groceries" {
		t.Fatalf("kept editing: asked %d, sheet %+v", r.asked, v.Sheet)
	}

	// The primary action saves and closes the sheet.
	c.Action(v.Sheet.Content.Level, "done")
	if v = mapFrame(c.Frame(false)); v.Sheet != nil || v.TabsLocked || f.Applied["name"] != "Groceries" {
		t.Fatalf("after Create: sheet %+v, applied %v", v.Sheet, f.Applied)
	}
	if !strings.Contains(v.Status, "List created") {
		t.Errorf("status %q", v.Status)
	}
}

// TestPresentations maps the fixture's presentations to the dialog and
// answers them.
func TestPresentations(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	var shown []presentation
	r.choose = func(v nativeframe.PresentView) (string, []string) {
		p := mapPresent(v)
		shown = append(shown, p)
		if len(p.Options) > 0 {
			return p.Buttons[p.Default].ID, []string{"red"}
		}
		return p.Cancel, nil
	}

	// A confirmation: the cancel choice comes first and is the default;
	// the destructive choice never is.
	c.Action(0, "ask")
	p := shown[0]
	if len(p.Buttons) != 2 || p.Buttons[0] != (choice{ID: "keep", Label: "Keep"}) || !p.Buttons[1].Destructive || p.Default != 0 || !p.Cancellable || p.Cancel != "keep" {
		t.Fatalf("confirmation: %+v", p)
	}
	if button, option := p.focus(); button != 0 || option != -1 {
		t.Errorf("confirmation focus: %d %d", button, option)
	}

	// A multiple choice: check buttons, the disabled option with its
	// reason, the plain Cancel first and OK the default.
	c.Action(0, "pick")
	p = shown[1]
	if !p.Multiple || len(p.Options) != 3 || !p.Options[2].Disabled || p.Options[2].Label != "Gray · Out of stock" {
		t.Fatalf("options: %+v", p.Options)
	}
	if got := []string{p.Buttons[0].Label, p.Buttons[1].Label}; !slices.Equal(got, []string{"Cancel", "OK"}) || p.Default != 1 || p.Buttons[0].ID != p.Cancel {
		t.Errorf("buttons: %+v default %d", p.Buttons, p.Default)
	}
	// Cancelling runs nothing; OK sends the picked option.
	if len(f.Answers) != 1 || f.Answers[0].Choice != "ok" || !slices.Equal(f.Answers[0].Selected, []string{"red"}) {
		t.Errorf("answers: %+v", f.Answers)
	}
}

func TestMapPresentWithoutSafeDefault(t *testing.T) {
	v := nativeframe.PresentView{Title: "Erase which?", Default: -1, Buttons: []nativeframe.ChoiceView{
		{ID: "erase", Label: "Erase", Destructive: true}, {ID: "wipe", Label: "Wipe all", Destructive: true}},
		Options: []nativeframe.SelectionView{{ID: "a", Label: "A", Disabled: true}, {ID: "b", Label: "B"}, {ID: "c", Label: "C"}},
		Picked:  []string{"b", "c"}}
	p := mapPresent(v)
	if p.Default != -1 || p.Cancellable || len(p.Buttons) != 2 || p.Buttons[0].ID != "erase" {
		t.Fatalf("no safe default: %+v", p)
	}
	// The focus starts on the first enabled option, off the buttons.
	if button, option := p.focus(); button != -1 || option != 1 {
		t.Errorf("focus %d %d", button, option)
	}
	// A single choice shows one radio button on.
	if !p.Options[1].Picked || p.Options[2].Picked {
		t.Errorf("radio buttons: %+v", p.Options)
	}
	v.Multiple = true
	if p = mapPresent(v); !p.Options[1].Picked || !p.Options[2].Picked {
		t.Errorf("check buttons: %+v", p.Options)
	}
	// With no options and no default nothing has the focus.
	v.Options = nil
	if button, option := mapPresent(v).focus(); button != -1 || option != -1 {
		t.Errorf("no options: focus %d %d", button, option)
	}
}

func TestSpliceRange(t *testing.T) {
	rows := func(names ...string) []row {
		var out []row
		for _, n := range names {
			out = append(out, row{Title: n})
		}
		return out
	}
	cases := []struct {
		old, next   []row
		at, removed int
		added       []string
		name        string
	}{
		{name: "same", old: rows("a", "b"), next: rows("a", "b"), at: 2},
		{name: "next page", old: rows("a", "b"), next: rows("a", "b", "c"), at: 2, added: []string{"c"}},
		{name: "one row changed", old: rows("a", "b", "c"), next: rows("a", "x", "c"), at: 1, removed: 1, added: []string{"x"}},
		{name: "new search", old: rows("a", "b"), next: rows("c"), removed: 2, added: []string{"c"}},
		{name: "emptied", old: rows("a", "b"), next: nil, removed: 2},
		{name: "first rows", old: nil, next: rows("a"), added: []string{"a"}},
		{name: "repeated row", old: rows("a", "a"), next: rows("a", "a", "a"), at: 2, added: []string{"a"}},
	}
	for _, tc := range cases {
		at, removed, added := spliceRange(tc.old, tc.next)
		if at != tc.at || removed != tc.removed || !slices.Equal(titles(added), tc.added) {
			t.Errorf("%s: %d %d %v", tc.name, at, removed, titles(added))
		}
		// Applying the splice to old gives next.
		got := slices.Concat(tc.old[:at], added, tc.old[at+removed:])
		if !slices.Equal(got, tc.next) {
			t.Errorf("%s: splice gives %v", tc.name, titles(got))
		}
	}
}

func TestShapeOfLists(t *testing.T) {
	base := content{Key: "1", Level: 0, Route: "/rows", List: true, Header: "All", Rows: []row{{Title: "a"}},
		Search: &search{Placeholder: "Search", Value: "a"}, More: "More", Multiple: true, Chosen: []int{0},
		Filters: []field{{Key: "tag", Kind: "select", Value: "x", Options: []option{{Value: "x", Label: "X"}}}}}
	changed := base
	changed.Key, changed.Header, changed.Rows, changed.Chosen, changed.More, changed.Loading = "2", "Found", nil, nil, "", true
	changed.Search = &search{Placeholder: "Search", Value: "b"}
	changed.Filters = []field{{Key: "tag", Kind: "select", Value: "", Options: []option{{Value: "x", Label: "X"}}}}
	if !sameShape(base, changed) || !changed.requeries(base) {
		t.Error("a list read again changed shape")
	}
	if base.Search.Value != "a" || base.Filters[0].Value != "x" {
		t.Error("shape changed the content it was taken from")
	}
	other := changed
	other.Filters = []field{{Key: "view", Kind: "select"}}
	if sameShape(base, other) {
		t.Error("another filter kept the shape")
	}
	other = changed
	other.Search = nil
	if sameShape(base, other) {
		t.Error("losing the search entry kept the shape")
	}
	for name, c := range map[string]content{
		"another route": {Key: "2", Route: "/other", List: true},
		"another level": {Key: "2", Level: 1, Route: "/rows", List: true},
		"a form":        {Key: "2", Route: "/rows", List: true, Form: &form{}},
		"no route":      {Key: "2", List: true},
	} {
		was := base
		if name == "no route" {
			was.Route = ""
		}
		if c.requeries(was) {
			t.Errorf("%s requeries", name)
		}
	}
}
