package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func newScreens(app nativeframe.App, dir string, run nativeframe.Runner, after func(time.Duration, func()) func() bool, choose func(nativeui.FileRequest) (string, nativeui.EffectStatus), decodePDF pdfDecoder) *screens {
	return newScreensWithFileDialogs(app, dir, run, after, buildWindowsFileDialogs(choose != nil, false, choose, nil), decodePDF)
}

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
	// size is the window's size; zero is 1100 by 760.
	size image.Point
}

func openScreens(t *testing.T) *screensHarness {
	t.Helper()
	return openScreensAt(t, "")
}

// openScreensAt opens the window on the fixture's route first, or on its
// root when first is "".
func openScreensAt(t *testing.T, first string) *screensHarness {
	t.Helper()
	h := &screensHarness{t: t, f: framefixture.New(t)}
	h.f.First = first
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: h.f.Start, Stop: h.f.Stop, Root: h.f.Root, Command: h.f.Command}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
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
	size := h.size
	if size == (image.Point{}) {
		size = image.Pt(1100, 760)
	}
	h.s.layout(size)
}

// resize gives the view a new window width, as the GPU window does when
// it lays out at a new size, then builds the view again if it asks and
// moves the focus as the window would.
func (h *screensHarness) resize(width int) {
	h.t.Helper()
	h.size = image.Pt(width, 760)
	before := h.view.Focus
	if h.view.resize != nil && h.view.resize(width, h.s.focus) {
		h.refresh()
	} else {
		h.s.layout(h.size)
	}
	if h.view.Focus != "" && h.view.Focus != before {
		h.s.request(h.view.Focus)
	}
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

// shows reports whether any text, paragraph, heading or read-only area
// reads value.
func (h *screensHarness) shows(value string) bool {
	for _, item := range h.s.items {
		switch item.node.kind {
		case textNode, paragraphNode, headingNode:
			if item.node.value == value {
				return true
			}
		case areaNode:
			if f := item.node.value.(Field); f.ReadOnly && f.Value == value {
				return true
			}
		}
	}
	return false
}

// status is the window's status line.
func (h *screensHarness) status() string {
	for _, item := range h.s.items {
		if item.node.kind == statusNode {
			return item.node.value.(string)
		}
	}
	return ""
}

// rows are the titles of the rows in pane's table.
func (h *screensHarness) rows(pane string) []string {
	h.t.Helper()
	table := h.node(pane + "-rows").value.(Table)
	out := make([]string, table.Count)
	for i := range out {
		out[i] = table.Cell(i, 0)
	}
	return out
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

// A select lists a disabled option only while it is the value: a form
// that opens on a retired choice shows it, and once another is picked the
// retired one is no longer offered.
func TestScreensSelectListsADisabledOptionOnlyAsItsValue(t *testing.T) {
	h := openScreens(t)
	options := []nativeframe.OptionView{{Value: "", Label: "No tag"}, {Value: "old", Label: "Old", Disabled: true}, {Value: "work", Label: "Work"}}
	var picked []string
	change := func(value string) { picked = append(picked, value) }
	open := h.w.choiceNode("tag", nativeframe.FieldView{Key: "tag", Kind: "select", Value: "old", Options: options}, change).value.(Choice)
	if !slices.Equal(open.Options, []string{"No tag", "Old", "Work"}) || open.Selected != 1 {
		t.Fatalf("on Old: options %q, selected %d", open.Options, open.Selected)
	}
	open.Change(1) // Old again: refused
	open.Change(2)
	after := h.w.choiceNode("tag", nativeframe.FieldView{Key: "tag", Kind: "select", Value: "work", Options: options}, change).value.(Choice)
	if !slices.Equal(after.Options, []string{"No tag", "Work"}) || after.Selected != 1 {
		t.Fatalf("on Work: options %q, selected %d", after.Options, after.Selected)
	}
	after.Change(0)
	if !slices.Equal(picked, []string{"work", ""}) {
		t.Fatalf("picked %q", picked)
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

// Text alone in a pane, such as an app's log, can run past the window: it
// is a read-only area that scrolls and copies but takes no edits.
func TestScreensTextAloneIsAReadOnlyArea(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.check("pane0-pick-0", true)
	text := h.node("pane1-text")
	field, ok := text.value.(Field)
	if text.kind != areaNode || !ok || !field.ReadOnly || field.Change != nil || field.Value != "One row." {
		t.Fatalf("the row's text is %v %+v", text.kind, field)
	}
	item, _ := h.s.find("pane1-text")
	if !item.focusable() || item.editable() {
		t.Fatalf("focusable %v, editable %v", item.focusable(), item.editable())
	}
}

func TestScreensDataDir(t *testing.T) {
	for _, id := range []string{"", ".", "..", "a/b"} {
		if _, err := ScreensDataDir(id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
}

func TestScreensScrollALongFormToItsLastField(t *testing.T) {
	h := openScreens(t)
	h.size = image.Pt(1100, 420)
	h.press("pane0-do-new")
	// The note's form is taller than the window: title, note, the details
	// heading, a switch, a select, two inputs and the status line.
	last, ok := h.s.find("pane1-field-hour")
	if !ok || last.scroll == "" {
		t.Fatalf("the last field is not in a scroll area: %+v", last.scroll)
	}
	area, _ := h.s.find(last.scroll)
	window := image.Rectangle{Max: h.size}
	if area.state.extent <= area.state.page || !area.box.In(window) {
		t.Fatalf("the form fits or its area leaves the window: extent %d, page %d, box %v", area.state.extent, area.state.page, area.box)
	}
	if last.box.Overlaps(last.clip) {
		t.Fatalf("test setup: the last field starts in view at %v", last.box)
	}
	// The toolbar stays out of the scroll area.
	if done, _ := h.s.find("pane1-do-save"); done.scroll != "" {
		t.Fatal("the toolbar scrolls with the form")
	}
	// Tab from the title reaches the last field and brings it into view.
	if !h.s.request(h.view.Focus) || h.s.focus != "pane1-field-title" {
		t.Fatalf("the new note asked to focus %q", h.view.Focus)
	}
	for range 10 {
		if h.s.focus == "pane1-field-hour" {
			break
		}
		h.s.tab(false)
	}
	last, _ = h.s.find("pane1-field-hour")
	if h.s.focus != "pane1-field-hour" || !last.box.In(last.clip) || !last.box.In(window) {
		t.Fatalf("focus %q; the last field is at %v in %v", h.s.focus, last.box, last.clip)
	}
	// A new frame, such as one after typing, keeps the position.
	h.typeInto("pane1-field-hour", "09:30")
	again, _ := h.s.find("pane1-field-hour")
	if again.box != last.box {
		t.Fatalf("after typing the last field moved from %v to %v", last.box, again.box)
	}
	// The note's text area keeps a usable height.
	if note, _ := h.s.find("pane1-field-body"); note.box.Dy() < scrollFlexMin {
		t.Fatalf("the note field is %d high", note.box.Dy())
	}
}

func TestScreensScrollChecklistsAndSheets(t *testing.T) {
	h := openScreens(t)
	rows := make([]nativeframe.RowView, 30)
	for i := range rows {
		rows[i] = nativeframe.RowView{Title: fmt.Sprintf("Row %d", i), Selectable: true}
	}
	pane := nativeframe.PaneView{Level: 0, Key: "/pick", Heading: "Pick", List: &nativeframe.ListView{Multiple: true, Rows: rows}}
	var s scene
	if err := s.set(h.w.paneNode(pane, false)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 400))
	last, _ := s.find("pane0-pick-29")
	if last.scroll == "" || last.box.Overlaps(last.clip) {
		t.Fatalf("the last check box: scroll %q, box %v", last.scroll, last.box)
	}
	if !s.request("pane0-pick-29") {
		t.Fatal("the last check box could not take the focus")
	}
	last, _ = s.find("pane0-pick-29")
	if !last.box.In(last.clip) {
		t.Fatalf("the focused check box is at %v, outside %v", last.box, last.clip)
	}

	// A sheet's form scrolls above its buttons.
	fields := make([]nativeframe.FieldView, 12)
	for i := range fields {
		fields[i] = nativeframe.FieldView{Key: fmt.Sprintf("f%d", i), Label: fmt.Sprintf("Field %d", i), Kind: "text"}
	}
	sheet := nativeframe.SheetView{Dismiss: "Cancel", Pane: nativeframe.PaneView{Level: 1, Key: "/sheet", Heading: "Sheet",
		Primary: &nativeframe.ActionView{ID: "done", Label: "Done"}, Form: &nativeframe.FormView{Fields: fields}}}
	if err := s.set(DialogLayer("sheet", h.w.sheetDialog(sheet), Text("base"))); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(800, 400))
	field, _ := s.find("pane1-field-f11")
	confirm, _ := s.find("sheet-confirm")
	if field.scroll == "" || confirm.scroll != "" || !confirm.box.In(image.Rect(0, 0, 800, 400)) {
		t.Fatalf("sheet: field scroll %q, confirm button scroll %q at %v", field.scroll, confirm.scroll, confirm.box)
	}
	if !s.request("pane1-field-f11") {
		t.Fatal("the sheet's last field could not take the focus")
	}
	field, _ = s.find("pane1-field-f11")
	if !field.box.In(field.clip) || field.box.Overlaps(confirm.box) {
		t.Fatalf("the sheet's last field is at %v, clip %v, buttons at %v", field.box, field.clip, confirm.box)
	}
}

// At splitWidth and wider the window shows the list beside the picked
// note. One pixel narrower it shows one screen at a time: the list, then
// the note alone with Back.
func TestScreensNarrowBelowTheSplitWidth(t *testing.T) {
	h := openScreens(t)
	h.resize(splitWidth - 1)
	if !h.has("pane0-rows") || h.shows("Select an item to see it here.") {
		t.Fatal("a narrow window does not show the list alone")
	}
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	if h.has("pane0-rows") || h.has("panes") || !h.has("pane1-back") || h.node("pane1-field-title").value.(Field).Value != "Groceries" {
		t.Fatal("a narrow window does not show the note alone with Back")
	}
	h.resize(splitWidth)
	if !h.has("panes") || h.has("pane1-back") || h.node("pane0-rows").value.(Table).Selected != 0 || h.node("pane1-field-title").value.(Field).Value != "Groceries" {
		t.Fatal("a window at the split width does not show the note beside the list")
	}
	h.resize(splitWidth - 1)
	if h.has("panes") || !h.has("pane1-back") {
		t.Fatal("a window one pixel under the split width still shows two screens")
	}
}

func TestScreensGoBackInANarrowWindow(t *testing.T) {
	h := openScreens(t)
	h.resize(splitWidth - 100)
	h.node("pane0-rows").value.(Table).Select(1)
	h.refresh()
	h.s.focus = "pane1-back"
	h.press("pane1-back")
	if !h.has("pane0-rows") || h.has("pane1-field-title") || h.has("pane1-back") {
		t.Fatal("Back did not return to the list")
	}
	// Back leaves the window as it was; widening shows the list alone.
	h.resize(splitWidth + 100)
	if !h.has("pane0-rows") || h.has("pane1-field-title") || !h.shows("Select an item to see it here.") {
		t.Fatal("after Back a wide window shows a note")
	}
}

// Resizing keeps the picked note and its row. The focus moves only when
// its control goes away: from the list to the note's Back, and from Back
// to the list.
func TestScreensResizeKeepsTheSelection(t *testing.T) {
	h := openScreens(t)
	h.node("pane0-rows").value.(Table).Select(1)
	h.refresh()
	h.s.focus = "pane0-rows"
	h.resize(splitWidth - 1)
	if h.has("pane0-rows") || h.node("pane1-field-title").value.(Field).Value != "Trip" {
		t.Fatal("narrowing did not keep the picked note")
	}
	if h.s.focus != "pane1-back" {
		t.Fatalf("narrowing left the focus on %q, not Back", h.s.focus)
	}
	h.resize(splitWidth)
	if h.node("pane0-rows").value.(Table).Selected != 1 || h.node("pane1-field-title").value.(Field).Value != "Trip" {
		t.Fatal("widening lost the selection")
	}
	if h.s.focus != "pane0-rows" {
		t.Fatalf("widening left the focus on %q, not the list", h.s.focus)
	}
	// In a narrow window, saving a sheet opened from a row goes back to
	// that row, and widening shows it beside the list with its row picked.
	h = openScreens(t)
	h.rowsTab()
	h.resize(splitWidth - 1)
	h.check("pane0-pick-0", true)
	if h.shows("One row.") {
		t.Fatal("picking a row in a narrow window left the list")
	}
	h.press("pane0-open-0")
	if h.has("pane0-pick-0") || !h.shows("One row.") {
		t.Fatal("Open in a narrow window does not show the row alone")
	}
	h.menu("pane1-more", "Open sheet")
	h.typeInto("pane2-field-name", "Shelf")
	h.menu("pane2-more", "Save as row 2")
	if h.has("sheet-cancel") || !h.shows("Row r1") || !h.has("pane1-back") || h.has("pane0-pick-0") {
		t.Fatal("saving the sheet did not go back to the row it opened from")
	}
	h.resize(splitWidth)
	if !h.shows("Row r1") || !h.node("pane0-pick-0").value.(Toggle).Checked || h.has("pane1-back") {
		t.Fatal("widening after a saved sheet does not show the row beside the list, picked")
	}
}

// A note with unsaved changes survives resizing both ways: nothing asks
// to leave it, and the field being typed in keeps its text, its editing
// state and the focus.
func TestScreensResizeWhileAFormIsDirty(t *testing.T) {
	h := openScreens(t)
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	h.s.focus = "pane1-field-title"
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	state := h.s.states["pane1-field-title"]
	for _, width := range []int{splitWidth - 1, splitWidth} {
		h.resize(width)
		if h.has("ask-keep") {
			t.Fatalf("resizing to %d asked about the unsaved note", width)
		}
		if got := h.node("pane1-field-title").value.(Field).Value; got != "Groceries for Sunday" {
			t.Fatalf("at %d the title reads %q", width, got)
		}
		if h.s.focus != "pane1-field-title" || h.s.states["pane1-field-title"] != state {
			t.Fatalf("at %d the focus is on %q, or the field's editing state was replaced", width, h.s.focus)
		}
	}
}

func TestScreensShowActionIconsNamedByTheirLabels(t *testing.T) {
	h := openScreens(t)
	for key, want := range map[string]struct {
		label string
		icon  Icon
	}{
		"pane0-do-new":   {"New note", IconCompose},
		"pane0-do-about": {"About", IconInfo},
	} {
		node := h.node(key)
		if b := node.value.(Button); b.Label != want.label || b.Icon != want.icon || node.width != iconButtonWidth {
			t.Errorf("%s: label %q, icon %q, width %d", key, b.Label, b.Icon, node.width)
		}
	}
	more := h.node("pane0-more")
	if m := more.value.(Menu); m.Label != "More" || m.Icon != IconMore || more.width != iconButtonWidth {
		t.Errorf("More: label %q, icon %q, width %d", m.Label, m.Icon, more.width)
	}
	snap := h.s.accSnapshot()
	for key, name := range map[string]string{"pane0-do-new": "New note", "pane0-do-about": "About"} {
		if e := accFind(t, snap, key, -1); e.Role != accButtonRole || e.Name != name {
			t.Errorf("%s: role %v, name %q", key, e.Role, e.Name)
		}
	}
	if e := accFind(t, snap, "pane0-more", -1); e.Role != accMenuButtonRole || e.Name != "More" {
		t.Errorf("More: role %v, name %q", e.Role, e.Name)
	}
	// The icon buttons sit in the toolbar, each as wide as an icon button.
	item, _ := h.s.find("pane0-do-new")
	if box := item.controlBox(); box.Dx() != iconButtonWidth || box.Dy() != 34 {
		t.Errorf("New note's button is %v", box)
	}

	// A note shown alone has Back as an icon, named Back.
	h.resize(splitWidth - 1)
	h.node("pane0-rows").value.(Table).Select(0)
	h.refresh()
	back := h.node("pane1-back")
	if b := back.value.(Button); b.Label != "Back" || b.Icon != IconBack || back.width != iconButtonWidth {
		t.Errorf("Back: label %q, icon %q, width %d", b.Label, b.Icon, back.width)
	}
	if e := accFind(t, h.s.accSnapshot(), "pane1-back", -1); e.Name != "Back" {
		t.Errorf("Back is named %q", e.Name)
	}
}

func TestScreensLiveListRefreshesItself(t *testing.T) {
	h := openScreensAt(t, "/live")
	if h.status() != "Live updates" || !slices.Equal(h.rows("pane0"), []string{"Alpha", "Beta"}) {
		t.Fatalf("status %q, rows %v", h.status(), h.rows("pane0"))
	}
	// Pick a row: it opens beside the list, and stays open and selected
	// when a new row arrives above it.
	h.node("pane0-rows").value.(Table).Select(1)
	h.refresh()
	h.fire() // the list is read again, as a screen opened since
	h.fire() // the first watch: nothing changed
	h.f.SetLive("v2", "Zero", "Alpha", "Beta")
	h.fire()
	table := h.node("pane0-rows").value.(Table)
	if got := h.rows("pane0"); !slices.Equal(got, []string{"Zero", "Alpha", "Beta"}) || table.Selected != 2 || !h.shows("Row Beta") {
		t.Fatalf("rows %v, selected %d", got, table.Selected)
	}
	// A failed watch stops live updates and says so.
	h.f.Watch(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	h.fire()
	if !strings.HasPrefix(h.status(), "Live updates stopped.") || len(h.timers) != 0 {
		t.Fatalf("status %q, %d timers", h.status(), len(h.timers))
	}
}

func TestDesktopComboboxRendersAsSelectPicker(t *testing.T) {
	ui, err := nativeui.New("/issue", nativeui.Route{
		Path: "/issue",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Issue",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{
						Key:   "project",
						Label: "Project",
						Kind:  nativeui.FieldCombobox,
						Value: "alpha",
						Options: []nativeui.Option{
							{Value: "alpha", Label: "Alpha Launch"},
							{Value: "beta", Label: "Beta Migration"},
							{Value: "old", Label: "Old Archive", Disabled: true},
						},
					}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	h := &screensHarness{t: t}
	app := nativeframe.App{
		Name:    "Combo",
		ID:      "dev.example.combo",
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Root:    func() string { return "/issue" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
	h.refresh()

	p := h.w.controller.Frame(false).Panes[0]
	fieldKey := formFieldKey(p, p.Form.Fields[0])
	node := h.node(fieldKey)
	if node.kind != choiceNode {
		t.Fatalf("desktop combobox node kind = %v, want choiceNode (not text input)", node.kind)
	}
	choice := node.value.(Choice)
	if !slices.Equal(choice.Options, []string{"Alpha Launch", "Beta Migration"}) || choice.Selected != 0 {
		t.Fatalf("desktop combobox options = %v selected=%d, want [Alpha Launch, Beta Migration] selected=0", choice.Options, choice.Selected)
	}
	choice.Change(1)
	h.refresh()
	if got := h.w.controller.Frame(false).Panes[0].Form.Fields[0].Value; got != "beta" {
		t.Fatalf("desktop combobox value after select = %q, want beta", got)
	}
}
