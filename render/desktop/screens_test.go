package desktop

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// screensHarness drives a screens window over the fixture app without a
// GPU: it lays the view out in a scene and calls the nodes' callbacks as
// the window would.
type screensHarness struct {
	t      *testing.T
	f      *framefixture.Fixture
	w      *screens
	s      scene
	view   View
	timers []func()
}

func openScreens(t *testing.T) *screensHarness {
	t.Helper()
	h := &screensHarness{t: t, f: framefixture.New(t)}
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: h.f.Start, Stop: h.f.Stop, Root: h.f.Root, Command: h.f.Command}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after)
	h.refresh()
	if !h.f.Started {
		t.Fatal("the app did not start")
	}
	return h
}

// refresh builds the view again and lays it out, as the window does after
// input or an update.
func (h *screensHarness) refresh() {
	h.t.Helper()
	h.view = h.w.view()
	if err := h.s.set(h.view.Content); err != nil {
		h.t.Fatalf("the view was refused: %v", err)
	}
	h.s.layout(image.Pt(1100, 760))
}

func (h *screensHarness) node(key string) Node {
	h.t.Helper()
	item, ok := h.s.find(key)
	if !ok {
		var keys []string
		for _, item := range h.s.items {
			if item.node.key != "" {
				keys = append(keys, item.node.key)
			}
		}
		h.t.Fatalf("no %q in %v", key, keys)
	}
	return item.node
}

func (h *screensHarness) has(key string) bool {
	_, ok := h.s.find(key)
	return ok
}

// shows reports whether any text, paragraph or heading reads value.
func (h *screensHarness) shows(value string) bool {
	for _, item := range h.s.items {
		switch item.node.kind {
		case textNode, paragraphNode, headingNode:
			if item.node.value == value {
				return true
			}
		}
	}
	return false
}

func (h *screensHarness) press(key string) {
	h.t.Helper()
	h.node(key).value.(Button).Press()
	h.refresh()
}

func (h *screensHarness) menu(key, label string) {
	h.t.Helper()
	for _, item := range h.node(key).value.(Menu).Items {
		if item.Label == label {
			item.Action()
			h.refresh()
			return
		}
	}
	h.t.Fatalf("%s has no %q", key, label)
}

func (h *screensHarness) typeInto(key, text string) {
	h.t.Helper()
	h.node(key).value.(Field).Change(text)
	h.refresh()
}

func (h *screensHarness) check(key string, on bool) {
	h.t.Helper()
	h.node(key).value.(Toggle).Change(on)
	h.refresh()
}

// fire runs the timers set so far, then the work they posted.
func (h *screensHarness) fire() {
	timers := h.timers
	h.timers = nil
	for _, run := range timers {
		run()
	}
	h.refresh()
}

func (h *screensHarness) rowsTab() {
	h.t.Helper()
	h.node("tabs").value.(Tabs).Change(2)
	h.refresh()
}

func TestScreensShowTabsListAndActions(t *testing.T) {
	h := openScreens(t)
	if h.view.Title != "Notes" {
		t.Errorf("title %q", h.view.Title)
	}
	tabs := h.node("tabs").value.(Tabs)
	if !slices.Equal(tabs.Labels, []string{"Notes", "Settings", "Rows"}) || tabs.Selected != 0 {
		t.Fatalf("tabs %+v", tabs)
	}
	table := h.node("pane0-rows").value.(Table)
	if table.Count != 3 || table.Cell(0, 0) != "Groceries" || table.Cell(1, 0) != "Trip" {
		t.Fatalf("rows: %d, %q", table.Count, table.Cell(0, 0))
	}
	// Actions with an icon are buttons; the rest are in More.
	if h.node("pane0-do-new").value.(Button).Label != "New note" || len(h.node("pane0-more").value.(Menu).Items) != 2 {
		t.Fatal("actions")
	}
	h.node("tabs").value.(Tabs).Change(1)
	h.refresh()
	if h.view.Title != "Settings" || h.has("pane0-rows") {
		t.Fatalf("settings tab: %q", h.view.Title)
	}
}

func TestScreensFocusANewNotesTitle(t *testing.T) {
	h := openScreens(t)
	h.s.focus = "tabs"
	h.press("pane0-do-new")
	if h.view.Focus != "pane1-field-title" || !h.s.request(h.view.Focus) || h.s.focus != "pane1-field-title" {
		t.Fatalf("a new note asked to focus %q; focus is on %q", h.view.Focus, h.s.focus)
	}
	h.refresh()
	if h.view.Focus != "" {
		t.Fatalf("the focus request %q repeated", h.view.Focus)
	}
	// A saved note opened from the list keeps the focus on the list.
	h = openScreens(t)
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	if h.node("pane1-field-title").value.(Field).Value != "Groceries" || h.view.Focus != "" {
		t.Fatalf("opening a saved note asked to focus %q", h.view.Focus)
	}
}

func TestScreensCloseAsksAboutUnsavedChanges(t *testing.T) {
	h := openScreens(t)
	closed := 0
	h.view.Close(func() { closed++ })
	if closed != 1 {
		t.Fatalf("a window with no edits closed %d times", closed)
	}
	closed = 0
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	h.view.Close(func() { closed++ })
	h.refresh()
	h.view.Close(func() { closed++ }) // a second request waits for the answer
	h.refresh()
	if closed != 0 || !h.has("ask-keep") {
		t.Fatal("closing with unsaved changes did not ask first")
	}
	h.press("ask-stay")
	if closed != 0 || h.node("pane1-field-title").value.(Field).Value != "Groceries for Sunday" {
		t.Fatal("Keep Editing closed the window or lost the edit")
	}
	h.view.Close(func() { closed++ })
	h.refresh()
	h.press("ask-discard")
	if closed != 1 {
		t.Fatalf("Discard closed the window %d times", closed)
	}
}

func TestScreensSelectionAndDisabledChoices(t *testing.T) {
	h := openScreens(t)
	pane := nativeframe.PaneView{Level: 0, List: &nativeframe.ListView{Multiple: true, Rows: []nativeframe.RowView{
		{Title: "Pick only", Selectable: true}, {Title: "Off", Enabled: true}}}}
	nodes := h.w.listNodes(pane, false, false)
	if nodes[0].value.(Toggle).Disabled || !nodes[1].value.(Toggle).Disabled {
		t.Fatal("a selectable row without a destination could not be picked, or an unselectable one could")
	}
	field := nativeframe.FieldView{Key: "plan", Kind: "select", Value: "a", Disabled: true, Options: []nativeframe.OptionView{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}}
	if h.w.choiceNode("plan", field, func(string) { t.Fatal("a disabled select changed") }).value.(Choice).Change != nil {
		t.Fatal("a disabled select takes input")
	}
}

func TestScreensEditANoteAndAskBeforeLeaving(t *testing.T) {
	h := openScreens(t)
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	title := h.node("pane1-field-title").value.(Field)
	if title.Value != "Groceries" || h.node("pane0-rows").value.(Table).Selected != 0 {
		t.Fatalf("note beside the list: title %q", title.Value)
	}
	if h.node("pane1-field-tag").value.(Choice).Selected != 1 || h.node("pane1-field-pinned").value.(Toggle).Checked {
		t.Fatal("detail fields")
	}
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	if got := h.node("pane1-field-title").value.(Field).Value; got != "Groceries for Sunday" {
		t.Fatalf("typing was replaced: %q", got)
	}

	// Another row asks first; Keep Editing stays.
	h.node("pane0-rows").value.(Table).Select(1)
	h.refresh()
	if h.node("ask-keep").value.(Button).Label != "Keep Draft" {
		t.Fatal("no Keep Draft")
	}
	if h.s.focus != "ask-keep" {
		t.Errorf("the question opened with %q focused, not Keep Draft", h.s.focus)
	}
	h.press("ask-stay")
	if h.has("ask-keep") || h.node("pane1-field-title").value.(Field).Value != "Groceries for Sunday" {
		t.Fatal("Keep Editing left the note")
	}
	// Discard moves on.
	h.node("pane0-rows").value.(Table).Select(1)
	h.refresh()
	h.press("ask-discard")
	if h.has("ask-keep") || h.node("pane1-field-title").value.(Field).Value != "Trip" {
		t.Fatal("Discard did not open the other note")
	}
}

func TestScreensSaveFollowsTheResult(t *testing.T) {
	h := openScreens(t)
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	h.press("pane1-do-save")
	if len(h.f.Saved) != 1 || h.f.Saved[0]["title"] != "Groceries for Sunday" {
		t.Fatalf("saved %v", h.f.Saved)
	}
	if h.node("pane0-rows").value.(Table).Cell(0, 0) != "Groceries for Sunday" {
		t.Fatal("the list was not read again")
	}
}

func TestScreensSearchKeepsTyping(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.typeInto("pane0-search", "Row 4")
	if got := h.node("pane0-search").value.(Field).Value; got != "Row 4" {
		t.Fatalf("typing lost before the search ran: %q", got)
	}
	h.fire()
	if !h.has("pane0-pick-0") || h.has("pane0-pick-1") || !strings.HasPrefix(h.node("pane0-pick-0").value.(Toggle).Label, "Row 4") {
		t.Fatal("search results")
	}
	if len(h.w.typed) != 0 {
		t.Errorf("typed text kept after the results: %v", h.w.typed)
	}
	// Filters and Load More.
	h.typeInto("pane0-search", "")
	h.fire()
	h.press("pane0-load-more")
	if !h.has("pane0-pick-3") {
		t.Fatal("Load More")
	}
	h.node("pane0-filter-parity").value.(Choice).Change(1)
	h.refresh()
	if h.node("pane0-filter-parity").value.(Choice).Selected != 1 || !strings.HasPrefix(h.node("pane0-pick-0").value.(Toggle).Label, "Row 2") {
		t.Fatal("filter")
	}
}

func TestScreensMultipleSelection(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.check("pane0-pick-0", true)
	if !h.shows("One row.") {
		t.Fatal("one selected row does not open beside the list")
	}
	h.check("pane0-pick-1", true)
	if h.shows("One row.") || !h.node("pane0-pick-1").value.(Toggle).Checked {
		t.Fatal("two rows")
	}
	h.menu("pane0-more", "Count")
	if h.f.Counted != `["r1","r2"]` {
		t.Fatalf("counted %q", h.f.Counted)
	}
}

func TestScreensSheet(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.menu("pane0-more", "Open sheet")
	if h.node("sheet-cancel").value.(Button).Label != "Cancel" || h.node("sheet-confirm").value.(Button).Label != "Create" {
		t.Fatal("sheet buttons")
	}
	// Cancel with changes asks; Discard closes the sheet.
	h.typeInto("pane1-field-name", "Errands")
	h.press("sheet-cancel")
	h.press("ask-discard")
	if h.has("sheet-cancel") {
		t.Fatal("the sheet stayed open")
	}
	// Create dismisses it with the announcement.
	h.menu("pane0-more", "Open sheet")
	h.typeInto("pane1-field-name", "Chores")
	h.press("sheet-confirm")
	if h.has("sheet-cancel") || h.f.Applied["name"] != "Chores" || !strings.Contains(h.node("pane0-more").key, "pane0") {
		t.Fatalf("create: applied %v", h.f.Applied)
	}
}

func TestScreensPresentations(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.menu("pane0-more", "Delete")
	if h.node("present-choice-0").value.(Button).Label != "Delete" || h.node("present-choice-1").value.(Button).Label != "Keep" {
		t.Fatal("choices")
	}
	if h.s.focus != "present-choice-1" {
		t.Errorf("the confirmation opened with %q focused, not Keep", h.s.focus)
	}
	h.press("present-choice-0")
	if h.has("present-choice-0") || len(h.f.Answers) != 1 || h.f.Answers[0].Choice != "delete" {
		t.Fatalf("answers %+v", h.f.Answers)
	}
	// Options are check boxes; a disabled one says why.
	h.menu("pane0-more", "Colors")
	if gray := h.node("present-option-2").value.(Toggle); !gray.Disabled || !strings.Contains(gray.Label, "Out of stock") {
		t.Fatalf("gray %+v", gray)
	}
	h.check("present-option-0", true)
	h.press("present-choice-0")
	if len(h.f.Answers) != 2 || !slices.Equal(h.f.Answers[1].Selected, []string{"red"}) {
		t.Fatalf("answers %+v", h.f.Answers)
	}
}

func TestScreensAlert(t *testing.T) {
	h := openScreens(t)
	h.w.Alert("Disk full")
	h.w.Alert("Still full")
	h.refresh()
	h.press("alert-confirm")
	if !h.has("alert-confirm") {
		t.Fatal("the second alert did not show")
	}
	h.press("alert-confirm")
	if h.has("alert-confirm") {
		t.Fatal("the alert stayed")
	}
}

func TestScreensDrawEachLineOfText(t *testing.T) {
	if nodes := textLines("No notes yet.\nTap New note."); len(nodes) != 2 || nodes[1].value != "Tap New note." {
		t.Fatalf("lines %d", len(nodes))
	}
	if textLines("") != nil {
		t.Error("an empty text drew a line")
	}
}

func TestScreensDataDir(t *testing.T) {
	for _, id := range []string{"", ".", "..", "a/b"} {
		if _, err := ScreensDataDir(id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
}
