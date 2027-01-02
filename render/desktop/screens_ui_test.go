package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func newScreens(app nativeframe.App, dir string, run nativeframe.Runner, after func(time.Duration, func()) func() bool, choose func(nativeui.FileRequest) (string, nativeui.EffectStatus), decodePDF pdfDecoder) *screens {
	return newScreensWithFileDialogs(app, dir, run, after, buildWindowsFileDialogs(choose != nil, false, choose, nil), decodePDF)
}

type screensHarness struct {
	t      *testing.T
	f      *framefixture.Fixture
	w      *screens
	s      scene
	view   View
	timers []func()
	size   image.Point
}

func openScreens(t *testing.T) *screensHarness { t.Helper(); return openScreensAt(t, "") }

func openScreensAt(t *testing.T, first string) *screensHarness {
	t.Helper()
	h := &screensHarness{t: t, f: framefixture.New(t)}
	h.f.First = first
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: h.f.Start, Stop: h.f.Stop, Root: h.f.Root, Command: h.f.Command}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	h.refresh()
	mustErrIf(t, !h.f.Started, "the app did not start")
	return h
}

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
		for _, it := range h.s.items {
			if it.node.key != "" {
				keys = append(keys, it.node.key)
			}
		}
		h.t.Fatalf("no %q in %v", key, keys)
	}
	return item.node
}

func (h *screensHarness) has(key string) bool { _, ok := h.s.find(key); return ok }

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

func (h *screensHarness) status() string {
	for _, item := range h.s.items {
		if item.node.kind == statusNode {
			return item.node.value.(string)
		}
	}
	return ""
}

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

func (h *screensHarness) rowsTab() { h.t.Helper(); h.node("tabs").value.(Tabs).Change(2); h.refresh() }

func (h *screensHarness) selectRow(i int) {
	h.t.Helper()
	h.node("pane0-rows").value.(Table).Select(i)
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

func (h *screensHarness) fire() {
	timers := h.timers
	h.timers = nil
	for _, run := range timers {
		run()
	}
	h.refresh()
}

func TestScreensShowTabsListAndActions(t *testing.T) {
	h := openScreens(t)
	if h.view.Title != "Notes" {
		t.Errorf("title %q", h.view.Title)
	}
	tabs := h.node("tabs").value.(Tabs)
	mustErrIf(t, !slices.Equal(tabs.Labels, []string{"Notes", "Settings", "Rows"}) || tabs.Selected != 0, "tabs %+v", tabs)
	table := h.node("pane0-rows").value.(Table)
	if table.Count != 3 || table.Cell(0, 0) != "Groceries" || table.Cell(1, 0) != "Trip" {
		t.Fatalf("rows: %d, %q", table.Count, table.Cell(0, 0))
	}
	mustErrIf(t, h.node("pane0-do-new").value.(Button).Label != "New note" || len(h.node("pane0-more").value.(Menu).Items) != 2, "actions")
	tabs.Change(1)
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
		t.Fatalf("new note focus %q; on %q", h.view.Focus, h.s.focus)
	}
	h.refresh()
	if h.view.Focus != "" {
		t.Fatalf("focus request %q repeated", h.view.Focus)
	}
	h = openScreens(t)
	h.selectRow(0)
	if h.node("pane1-field-title").value.(Field).Value != "Groceries" || h.view.Focus != "" {
		t.Fatalf("opening saved note asked to focus %q", h.view.Focus)
	}
}

func TestScreensCloseAsksAboutUnsavedChanges(t *testing.T) {
	h := openScreens(t)
	closed := 0
	h.view.Close(func() { closed++ })
	mustErrIf(t, closed != 1, "clean window closed %d times", closed)
	closed = 0
	h.selectRow(0)
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	for range 2 {
		h.view.Close(func() { closed++ })
		h.refresh()
	}
	mustErrIf(t, closed != 0 || !h.has("ask-keep"), "closing with unsaved changes did not ask first")
	h.press("ask-stay")
	mustErrIf(t, closed != 0 || h.node("pane1-field-title").value.(Field).Value != "Groceries for Sunday", "Keep Editing closed the window or lost the edit")
	h.view.Close(func() { closed++ })
	h.refresh()
	h.press("ask-discard")
	mustErrIf(t, closed != 1, "Discard closed the window %d times", closed)
}

func TestScreensSelectionAndDisabledChoices(t *testing.T) {
	h := openScreens(t)
	pane := nativeframe.PaneView{Level: 0, List: &nativeframe.ListView{Multiple: true, Rows: []nativeframe.RowView{{Title: "Pick only", Selectable: true}, {Title: "Off", Enabled: true}}}}
	nodes := h.w.listNodes(pane, false, false)
	mustErrIf(t, nodes[0].value.(Toggle).Disabled || !nodes[1].value.(Toggle).Disabled, "selectable/unselectable row toggle mismatch")
	field := nativeframe.FieldView{Key: "plan", Kind: "select", Value: "a", Disabled: true, Options: []nativeframe.OptionView{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}}
	mustErrIf(t, h.w.choiceNode("plan", field, func(string) { t.Fatal("disabled select changed") }).value.(Choice).Change != nil, "disabled select takes input")
}

func TestScreensSelectListsADisabledOptionOnlyAsItsValue(t *testing.T) {
	h := openScreens(t)
	options := []nativeframe.OptionView{{Value: "", Label: "No tag"}, {Value: "old", Label: "Old", Disabled: true}, {Value: "work", Label: "Work"}}
	var picked []string
	change := func(v string) { picked = append(picked, v) }
	open := h.w.choiceNode("tag", nativeframe.FieldView{Key: "tag", Kind: "select", Value: "old", Options: options}, change).value.(Choice)
	mustErrIf(t, !slices.Equal(open.Options, []string{"No tag", "Old", "Work"}) || open.Selected != 1, "on Old: options %q, selected %d", open.Options, open.Selected)
	open.Change(1)
	open.Change(2)
	after := h.w.choiceNode("tag", nativeframe.FieldView{Key: "tag", Kind: "select", Value: "work", Options: options}, change).value.(Choice)
	mustErrIf(t, !slices.Equal(after.Options, []string{"No tag", "Work"}) || after.Selected != 1, "on Work: options %q, selected %d", after.Options, after.Selected)
	after.Change(0)
	mustErrIf(t, !slices.Equal(picked, []string{"work", ""}), "picked %q", picked)
}

func TestScreensEditANoteAndAskBeforeLeaving(t *testing.T) {
	h := openScreens(t)
	h.selectRow(0)
	mustErrIf(t, h.node("pane1-field-title").value.(Field).Value != "Groceries" || h.node("pane0-rows").value.(Table).Selected != 0 ||
		h.node("pane1-field-tag").value.(Choice).Selected != 1 || h.node("pane1-field-pinned").value.(Toggle).Checked,
		"detail fields mismatch")
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	if got := h.node("pane1-field-title").value.(Field).Value; got != "Groceries for Sunday" {
		t.Fatalf("typing replaced: %q", got)
	}
	h.selectRow(1)
	if h.node("ask-keep").value.(Button).Label != "Keep Draft" || h.s.focus != "ask-keep" {
		t.Fatalf("keep draft dialog focus=%q", h.s.focus)
	}
	h.press("ask-stay")
	mustErrIf(t, h.has("ask-keep") || h.node("pane1-field-title").value.(Field).Value != "Groceries for Sunday", "Keep Editing left the note")
	h.selectRow(1)
	h.press("ask-discard")
	mustErrIf(t, h.has("ask-keep") || h.node("pane1-field-title").value.(Field).Value != "Trip", "Discard did not open the other note")
}

func TestScreensSaveFollowsTheResult(t *testing.T) {
	h := openScreens(t)
	h.selectRow(0)
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	h.press("pane1-do-save")
	if len(h.f.Saved) != 1 || h.f.Saved[0]["title"] != "Groceries for Sunday" || h.node("pane0-rows").value.(Table).Cell(0, 0) != "Groceries for Sunday" {
		t.Fatalf("saved %v", h.f.Saved)
	}
}

func TestScreensSearchKeepsTyping(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.typeInto("pane0-search", "Row 4")
	if got := h.node("pane0-search").value.(Field).Value; got != "Row 4" {
		t.Fatalf("typing lost: %q", got)
	}
	h.fire()
	if !h.has("pane0-pick-0") || h.has("pane0-pick-1") || !strings.HasPrefix(h.node("pane0-pick-0").value.(Toggle).Label, "Row 4") || len(h.w.typed) != 0 {
		t.Fatalf("search results/typed=%v", h.w.typed)
	}
	h.typeInto("pane0-search", "")
	h.fire()
	h.press("pane0-load-more")
	mustErrIf(t, !h.has("pane0-pick-3"), "Load More")
	h.node("pane0-filter-parity").value.(Choice).Change(1)
	h.refresh()
	mustErrIf(t, h.node("pane0-filter-parity").value.(Choice).Selected != 1 || !strings.HasPrefix(h.node("pane0-pick-0").value.(Toggle).Label, "Row 2"), "filter")
}

func TestScreensMultipleSelection(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.check("pane0-pick-0", true)
	mustErrIf(t, !h.shows("One row."), "one selected row does not open beside list")
	h.check("pane0-pick-1", true)
	mustErrIf(t, h.shows("One row.") || !h.node("pane0-pick-1").value.(Toggle).Checked, "two rows")
	h.menu("pane0-more", "Count")
	if h.f.Counted != `["r1","r2"]` {
		t.Fatalf("counted %q", h.f.Counted)
	}
}

func TestScreensSheet(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.menu("pane0-more", "Open sheet")
	mustErrIf(t, h.node("sheet-cancel").value.(Button).Label != "Cancel" || h.node("sheet-confirm").value.(Button).Label != "Create", "sheet buttons")
	h.typeInto("pane1-field-name", "Errands")
	h.press("sheet-cancel")
	h.press("ask-discard")
	mustErrIf(t, h.has("sheet-cancel"), "sheet stayed open")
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
	if h.node("present-choice-0").value.(Button).Label != "Delete" || h.node("present-choice-1").value.(Button).Label != "Keep" || h.s.focus != "present-choice-1" {
		t.Fatalf("choices/focus=%q", h.s.focus)
	}
	h.press("present-choice-0")
	if h.has("present-choice-0") || len(h.f.Answers) != 1 || h.f.Answers[0].Choice != "delete" {
		t.Fatalf("answers %+v", h.f.Answers)
	}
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
	mustErrIf(t, !h.has("alert-confirm"), "second alert did not show")
	h.press("alert-confirm")
	mustErrIf(t, h.has("alert-confirm"), "alert stayed")
}

func TestScreensDrawEachLineOfText(t *testing.T) {
	if nodes := textLines("No notes yet.\nTap New note."); len(nodes) != 2 || nodes[1].value != "Tap New note." || textLines("") != nil {
		t.Fatalf("lines %d", len(nodes))
	}
}

func TestScreensTextAloneIsAReadOnlyArea(t *testing.T) {
	h := openScreens(t)
	h.rowsTab()
	h.check("pane0-pick-0", true)
	text := h.node("pane1-text")
	if field, ok := text.value.(Field); text.kind != areaNode || !ok || !field.ReadOnly || field.Change != nil || field.Value != "One row." {
		t.Fatalf("row text %v %+v", text.kind, field)
	}
	if item, _ := h.s.find("pane1-text"); !item.focusable() || item.editable() {
		t.Fatalf("focusable %v editable %v", item.focusable(), item.editable())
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
	last, ok := h.s.find("pane1-field-hour")
	if !ok || last.scroll == "" {
		t.Fatalf("last field not in scroll area: %+v", last.scroll)
	}
	area, _ := h.s.find(last.scroll)
	window := image.Rectangle{Max: h.size}
	if area.state.extent <= area.state.page || !area.box.In(window) || last.box.Overlaps(last.clip) {
		t.Fatalf("scroll setup: extent=%d page=%d area=%v last=%v", area.state.extent, area.state.page, area.box, last.box)
	}
	if done, _ := h.s.find("pane1-do-save"); done.scroll != "" {
		t.Fatal("toolbar scrolls with form")
	}
	if !h.s.request(h.view.Focus) || h.s.focus != "pane1-field-title" {
		t.Fatalf("focus %q", h.view.Focus)
	}
	for range 10 {
		if h.s.focus == "pane1-field-hour" {
			break
		}
		h.s.tab(false)
	}
	last, _ = h.s.find("pane1-field-hour")
	if h.s.focus != "pane1-field-hour" || !last.box.In(last.clip) || !last.box.In(window) {
		t.Fatalf("focus %q last=%v clip=%v", h.s.focus, last.box, last.clip)
	}
	h.typeInto("pane1-field-hour", "09:30")
	if again, _ := h.s.find("pane1-field-hour"); again.box != last.box {
		t.Fatalf("moved from %v to %v", last.box, again.box)
	}
	if note, _ := h.s.find("pane1-field-body"); note.box.Dy() < scrollFlexMin {
		t.Fatalf("note field height %d", note.box.Dy())
	}
}

func TestScreensScrollChecklistsAndSheets(t *testing.T) {
	h := openScreens(t)
	rows := make([]nativeframe.RowView, 30)
	for i := range rows {
		rows[i] = nativeframe.RowView{Title: fmt.Sprintf("Row %d", i), Selectable: true}
	}
	var s scene
	mustErr(t, s.set(h.w.paneNode(nativeframe.PaneView{Level: 0, Key: "/pick", Heading: "Pick", List: &nativeframe.ListView{Multiple: true, Rows: rows}}, false)))
	s.layout(image.Pt(800, 400))
	last, _ := s.find("pane0-pick-29")
	mustErrIf(t, last.scroll == "" || last.box.Overlaps(last.clip) || !s.request("pane0-pick-29"), "last check box: scroll=%q box=%v", last.scroll, last.box)
	if last, _ = s.find("pane0-pick-29"); !last.box.In(last.clip) {
		t.Fatalf("focused check box %v outside %v", last.box, last.clip)
	}
	fields := make([]nativeframe.FieldView, 12)
	for i := range fields {
		fields[i] = nativeframe.FieldView{Key: fmt.Sprintf("f%d", i), Label: fmt.Sprintf("Field %d", i), Kind: "text"}
	}
	sheet := nativeframe.SheetView{Dismiss: "Cancel", Pane: nativeframe.PaneView{Level: 1, Key: "/sheet", Heading: "Sheet",
		Primary: &nativeframe.ActionView{ID: "done", Label: "Done"}, Form: &nativeframe.FormView{Fields: fields}}}
	mustErr(t, s.set(DialogLayer("sheet", h.w.sheetDialog(sheet), Text("base"))))
	s.layout(image.Pt(800, 400))
	field, _ := s.find("pane1-field-f11")
	confirm, _ := s.find("sheet-confirm")
	if field.scroll == "" || confirm.scroll != "" || !confirm.box.In(image.Rect(0, 0, 800, 400)) || !s.request("pane1-field-f11") {
		t.Fatalf("sheet scroll mismatch: field=%q confirm=%q", field.scroll, confirm.scroll)
	}
	if field, _ = s.find("pane1-field-f11"); !field.box.In(field.clip) || field.box.Overlaps(confirm.box) {
		t.Fatalf("sheet last field %v clip %v buttons %v", field.box, field.clip, confirm.box)
	}
}

func TestScreensNarrowBelowTheSplitWidth(t *testing.T) {
	h := openScreens(t)
	h.resize(splitWidth - 1)
	mustErrIf(t, !h.has("pane0-rows") || h.shows("Select an item to see it here."), "narrow window does not show list alone")
	h.selectRow(0)
	mustErrIf(t, h.has("pane0-rows") || h.has("panes") || !h.has("pane1-back") || h.node("pane1-field-title").value.(Field).Value != "Groceries",
		"narrow window does not show note alone with Back")
	h.resize(splitWidth)
	mustErrIf(t, !h.has("panes") || h.has("pane1-back") || h.node("pane0-rows").value.(Table).Selected != 0 || h.node("pane1-field-title").value.(Field).Value != "Groceries",
		"split width does not show note beside list")
	h.resize(splitWidth - 1)
	mustErrIf(t, h.has("panes") || !h.has("pane1-back"), "below split width still shows two screens")
}

func TestScreensGoBackInANarrowWindow(t *testing.T) {
	h := openScreens(t)
	h.resize(splitWidth - 100)
	h.selectRow(1)
	h.s.focus = "pane1-back"
	h.press("pane1-back")
	mustErrIf(t, !h.has("pane0-rows") || h.has("pane1-field-title") || h.has("pane1-back"), "Back did not return to list")
	h.resize(splitWidth + 100)
	mustErrIf(t, !h.has("pane0-rows") || h.has("pane1-field-title") || !h.shows("Select an item to see it here."), "after Back wide window shows a note")
}

func TestScreensResizeKeepsTheSelection(t *testing.T) {
	h := openScreens(t)
	h.selectRow(1)
	h.s.focus = "pane0-rows"
	h.resize(splitWidth - 1)
	if h.has("pane0-rows") || h.node("pane1-field-title").value.(Field).Value != "Trip" || h.s.focus != "pane1-back" {
		t.Fatalf("narrowing lost note or focus %q", h.s.focus)
	}
	h.resize(splitWidth)
	if h.node("pane0-rows").value.(Table).Selected != 1 || h.node("pane1-field-title").value.(Field).Value != "Trip" || h.s.focus != "pane0-rows" {
		t.Fatalf("widening lost selection or focus %q", h.s.focus)
	}
	h = openScreens(t)
	h.rowsTab()
	h.resize(splitWidth - 1)
	h.check("pane0-pick-0", true)
	mustErrIf(t, h.shows("One row."), "picking row in narrow window left list")
	h.press("pane0-open-0")
	mustErrIf(t, h.has("pane0-pick-0") || !h.shows("One row."), "Open in narrow window did not show row alone")
	h.menu("pane1-more", "Open sheet")
	h.typeInto("pane2-field-name", "Shelf")
	h.menu("pane2-more", "Save as row 2")
	mustErrIf(t, h.has("sheet-cancel") || !h.shows("Row r1") || !h.has("pane1-back") || h.has("pane0-pick-0"), "saving sheet did not return to row")
	h.resize(splitWidth)
	mustErrIf(t, !h.shows("Row r1") || !h.node("pane0-pick-0").value.(Toggle).Checked || h.has("pane1-back"), "widening after saved sheet did not show row beside list")
}

func TestScreensResizeWhileAFormIsDirty(t *testing.T) {
	h := openScreens(t)
	h.selectRow(0)
	h.s.focus = "pane1-field-title"
	h.typeInto("pane1-field-title", "Groceries for Sunday")
	state := h.s.states["pane1-field-title"]
	for _, width := range []int{splitWidth - 1, splitWidth} {
		h.resize(width)
		mustErrIf(t, h.has("ask-keep") || h.node("pane1-field-title").value.(Field).Value != "Groceries for Sunday" || h.s.focus != "pane1-field-title" || h.s.states["pane1-field-title"] != state,
			"dirty form resize failed at %d", width)
	}
}

func TestScreensShowActionIconsNamedByTheirLabels(t *testing.T) {
	h := openScreens(t)
	for key, want := range map[string]struct {
		label string
		icon  Icon
	}{"pane0-do-new": {"New note", IconCompose}, "pane0-do-about": {"About", IconInfo}} {
		node := h.node(key)
		if b := node.value.(Button); b.Label != want.label || b.Icon != want.icon || node.width != iconButtonWidth {
			t.Errorf("%s: label %q icon %q width %d", key, b.Label, b.Icon, node.width)
		}
	}
	more := h.node("pane0-more")
	if m := more.value.(Menu); m.Label != "More" || m.Icon != IconMore || more.width != iconButtonWidth {
		t.Errorf("More: %+v width %d", m, more.width)
	}
	snap := h.s.accSnapshot()
	for key, name := range map[string]string{"pane0-do-new": "New note", "pane0-do-about": "About"} {
		if e := accFind(t, snap, key, -1); e.Role != accButtonRole || e.Name != name {
			t.Errorf("%s: %+v", key, e)
		}
	}
	if e := accFind(t, snap, "pane0-more", -1); e.Role != accMenuButtonRole || e.Name != "More" {
		t.Errorf("More: %+v", e)
	}
	if item, _ := h.s.find("pane0-do-new"); item.controlBox().Dx() != iconButtonWidth || item.controlBox().Dy() != 34 {
		t.Errorf("New note button %v", item.controlBox())
	}
	h.resize(splitWidth - 1)
	h.selectRow(0)
	back := h.node("pane1-back")
	if b := back.value.(Button); b.Label != "Back" || b.Icon != IconBack || back.width != iconButtonWidth || accFind(t, h.s.accSnapshot(), "pane1-back", -1).Name != "Back" {
		t.Errorf("Back: %+v width %d", b, back.width)
	}
}

func TestScreensLiveListRefreshesItself(t *testing.T) {
	h := openScreensAt(t, "/live")
	if h.status() != "Live updates" || !slices.Equal(h.rows("pane0"), []string{"Alpha", "Beta"}) {
		t.Fatalf("status %q rows %v", h.status(), h.rows("pane0"))
	}
	h.selectRow(1)
	h.fire()
	h.fire()
	h.f.SetLive("v2", "Zero", "Alpha", "Beta")
	h.fire()
	if table := h.node("pane0-rows").value.(Table); !slices.Equal(h.rows("pane0"), []string{"Zero", "Alpha", "Beta"}) || table.Selected != 2 || !h.shows("Row Beta") {
		t.Fatalf("rows %v selected %d", h.rows("pane0"), table.Selected)
	}
	h.f.Watch(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	h.fire()
	if !strings.HasPrefix(h.status(), "Live updates stopped.") || len(h.timers) != 0 {
		t.Fatalf("status %q timers %d", h.status(), len(h.timers))
	}
}

func TestDesktopComboboxRendersAsSelectPicker(t *testing.T) {
	ui, err := nativeui.New("/issue", nativeui.Route{
		Path: "/issue",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Issue",
				Form: &nativeui.Form{Fields: []nativeui.Field{{
					Key: "project", Label: "Project", Kind: nativeui.FieldCombobox, Value: "alpha",
					Options: []nativeui.Option{{Value: "alpha", Label: "Alpha Launch"}, {Value: "beta", Label: "Beta Migration"}, {Value: "old", Label: "Old Archive", Disabled: true}},
				}}},
			}, nil
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	h := &screensHarness{t: t}
	app := nativeframe.App{
		Name: "Combo", ID: "dev.example.combo", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/issue" }, Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	h.refresh()
	p := h.w.controller.Frame(false).Panes[0]
	node := h.node(formFieldKey(p, p.Form.Fields[0]))
	mustErrIf(t, node.kind != choiceNode, "kind = %v, want choiceNode", node.kind)
	choice := node.value.(Choice)
	mustErrIf(t, !slices.Equal(choice.Options, []string{"Alpha Launch", "Beta Migration"}) || choice.Selected != 0, "options=%v selected=%d", choice.Options, choice.Selected)
	choice.Change(1)
	h.refresh()
	if got := h.w.controller.Frame(false).Panes[0].Form.Fields[0].Value; got != "beta" {
		t.Fatalf("value = %q, want beta", got)
	}
}

func screenTableWindow(t *testing.T) (*gpuWindow, *screens, string) {
	t.Helper()
	rows := make([]nativeui.TableRow, 40)
	for i := range rows {
		rows[i] = nativeui.TableRow{ID: fmt.Sprintf("r%02d", i), Cells: []string{fmt.Sprintf("Item %02d", i), fmt.Sprint(i)},
			Destination: "/detail", Disabled: i == 0 || i == 2 || i == 39}
	}
	ui, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Stock", Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}, {ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}},
			Rows:    rows, Selection: &nativeui.Selection{Key: "stock"},
		}}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Stock note"}, nil
	}})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	app := nativeframe.App{Name: "Stock", ID: "dev.example.stock", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	pane := screens.controller.Frame(true).Panes[0]
	mustErrIf(t, pane.Table == nil, "table was not drawn: %+v", pane)
	return w, screens, screenTableKey(pane)
}

func selectedTableRow(t *testing.T, s *screens) string {
	t.Helper()
	table := s.controller.Frame(true).Panes[0].Table
	if table.Selected < 0 {
		return ""
	}
	return table.Rows[table.Selected].ID
}

func TestGPUScreenTableKeyboardSkipsDisabledRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	w.scene.focus = key
	for _, step := range []struct {
		name string
		keys keyEvents
		want string
	}{
		{"Home", keyEvents{home: true}, "r01"},
		{"Down", keyEvents{down: true}, "r03"},
		{"Up", keyEvents{up: true}, "r01"},
		{"Up at the first enabled row", keyEvents{up: true}, "r01"},
		{"End", keyEvents{end: true}, "r38"},
		{"Down at the last enabled row", keyEvents{down: true}, "r38"},
	} {
		w.handleKeys(step.keys)
		if got := selectedTableRow(t, s); got != step.want {
			t.Fatalf("%s selected %q, want %q", step.name, got, step.want)
		}
	}
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 {
		t.Fatal("moving the selection opened a row")
	}
}

func TestGPUScreenTableDoesNotActivateDisabledRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	item, ok := w.scene.find(key)
	mustErrIf(t, !ok, "table missing from scene")
	mustErrIf(t, item.canSelectRow(0) || !item.canSelectRow(1) || item.canSelectRow(-1) || item.canSelectRow(40), "canSelectRow disagrees with the rows")
	table := item.node.value.(Table)
	table.Selected = 2
	w.scene.focus = key
	w.screenTableKeys(item, table, keyEvents{enter: true})
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 {
		t.Fatal("Enter opened a disabled row")
	}
	rows, _ := item.tableBounds()
	point := image.Pt(rows.Min.X+20, rows.Min.Y+table.rowHeight()/2)
	w.click(point)
	w.click(point)
	if frame := s.controller.Frame(true); len(frame.Panes) != 1 || selectedTableRow(t, s) != "" {
		t.Fatal("double-clicking a disabled row selected or opened it")
	}
	point.Y += table.rowHeight()
	w.click(point)
	if got := selectedTableRow(t, s); got != "r01" {
		t.Fatalf("click selected %q", got)
	}
	w.handleKeys(keyEvents{enter: true})
	if frame := s.controller.Frame(true); len(frame.Panes) != 2 {
		t.Fatal("Enter did not open the selected row")
	}
}

func TestGPUScreenTableAccessibleRows(t *testing.T) {
	w, s, key := screenTableWindow(t)
	w.scene.focus = key
	w.handleKeys(keyEvents{down: true})
	if got := selectedTableRow(t, s); got != "r01" {
		t.Fatalf("Down selected %q", got)
	}
	snap := w.scene.accSnapshot()
	rows := map[string]accElement{}
	var table accElement
	for _, el := range snap.Elements {
		switch {
		case el.Key == key && el.Role == accRowRole:
			rows[el.RowID] = el
		case el.Key == key && el.Role == accListRole:
			table = el
		}
	}
	if len(rows) != 40 || table.Name != "Stock" {
		t.Fatalf("published %d rows in table %q, want all 40 in Stock", len(rows), table.Name)
	}
	for id, el := range rows {
		disabled := id == "r00" || id == "r02" || id == "r39"
		mustErrLogIf(t, el.Enabled == disabled || el.Focusable != el.Enabled, "%s: enabled %t, focusable %t", id, el.Enabled, el.Focusable)
		mustErrLogIf(t, el.Selected != (id == "r01") || el.Focused != (id == "r01"), "%s: selected %t, focused %t", id, el.Selected, el.Focused)
	}
	if rows["r01"].Offscreen || !rows["r39"].Offscreen || table.Focused {
		t.Fatalf("offscreen or focus state wrong: first %+v, last %+v, table focused %t", rows["r01"], rows["r39"], table.Focused)
	}
	actions := w.accDefaultActions()
	w.scene.focus = ""
	actions.SelectID(key, "r02", true)
	if got := selectedTableRow(t, s); got != "r01" || w.scene.focus != "" {
		t.Fatalf("a disabled row was selected or focused through accessibility: %q, focus %q", got, w.scene.focus)
	}
	s.controller.SortTable(0, s.controller.Frame(true).Panes[0].Key, "count")
	s.controller.SortTable(0, s.controller.Frame(true).Panes[0].Key, "count")
	w.refresh()
	w.scene.focus = key + "-sort-count"
	actions.SelectID(key, "r38", false)
	if got := selectedTableRow(t, s); got != "r38" || w.scene.focus != key {
		t.Fatalf("select by ID after sorting: %q, focus %q", got, w.scene.focus)
	}
}

func TestScreenShortcutsUseTheFocusedPane(t *testing.T) {
	h := openScreens(t)
	c := h.w.controller
	c.OpenRow(0, 1)
	c.Edit(1, "body", "latest draft")
	frame := c.Frame(true)
	mustErrIf(t, len(frame.Panes) != 2, "expected master and detail panes")
	mustErrIf(t, h.w.pressScreenShortcut(frame, "tabs", "", 'S', false) || h.w.pressScreenShortcut(frame, "pane1-field-body", "alert", 'S', false),
		"a shortcut ran without pane focus or behind an alert")
	if !h.w.pressScreenShortcut(frame, "pane0-rows", "", 'S', false) || len(h.f.Saved) != 0 {
		t.Fatalf("list shortcut saved a detail editor: %v", h.f.Saved)
	}
	if !h.w.pressScreenShortcut(c.Frame(true), "pane1-field-body", "", 'S', false) || len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("detail shortcut did not save the focused editor: %v", h.f.Saved)
	}
}

func TestScreenShortcutsRequireTheSheetDialog(t *testing.T) {
	h := openScreens(t)
	c := h.w.controller
	c.OpenTab(2)
	frame := c.Frame(true)
	frame.Sheet = &nativeframe.SheetView{}
	mustErrIf(t, h.w.pressScreenShortcut(frame, "pane0-search", "", 'S', false) || h.f.Counted != "", "a pending sheet passed the shortcut to its background pane")
	mustErrIf(t, !h.w.pressScreenShortcut(c.Frame(true), "pane0-search", "", 'S', true) || c.Frame(true).Sheet == nil, "Ctrl+Shift+S did not open the sheet")
	c.Edit(c.Frame(true).Sheet.Pane.Level, "name", "Errands")
	if !h.w.pressScreenShortcut(c.Frame(true), "", "sheet", 'S', false) || h.f.Applied["name"] != "Errands" || h.f.Counted != "" {
		t.Fatalf("sheet shortcut did not reach its own action: applied %v, counted %q", h.f.Applied, h.f.Counted)
	}
}

func TestSecondaryWindowRouteValidationAndCap(t *testing.T) {
	var sessions gpuWindowSessions
	invalid := []string{"", "detail", "//host", "/a//b", "/a/..", "/.", "/{id}", "/x?y", "/x#y", "/x\\y", "/%2f", "/x\n", "/" + strings.Repeat("a", 4096)}
	for _, route := range invalid {
		if _, err := sessions.reserve(route, 1); err == nil {
			t.Errorf("accepted invalid route %q", route)
		}
	}
	for i := 1; i <= maxSecondaryWindows; i++ {
		if id, err := sessions.reserve(fmt.Sprintf("/%d", i), uintptr(i)); err != nil || id != uintptr(i) {
			t.Fatalf("window %d: id %d, err %v", i, id, err)
		}
	}
	if sessions.count() != maxSecondaryWindows {
		t.Fatalf("count = %d, want %d", sessions.count(), maxSecondaryWindows)
	}
	if id, err := sessions.reserve("/1", 99); id != 1 || err != nil {
		t.Fatalf("reuse at cap: id %d, err %v", id, err)
	}
	if _, err := sessions.reserve("/extra", 99); err == nil {
		t.Fatal("opened past maxSecondaryWindows")
	}
	sessions.release("/1")
	if id, err := sessions.reserve("/extra", 99); id != 99 || err != nil {
		t.Fatalf("after release: id %d, err %v", id, err)
	}
}

func TestSecondaryWindowsCapabilityAndLegacyDowngrade(t *testing.T) {
	makeApp := func(t *testing.T, rejectSecondary bool) (nativeframe.App, *[]nativeui.Command) {
		t.Helper()
		appScreens, err := nativeui.New("/",
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{
						Title:   "Home",
						Text:    "Welcome",
						Actions: []nativeui.Action{{ID: "open-win", Label: "Open detail", WindowRoute: "/detail"}},
					}, nil
				},
			},
			nativeui.Route{
				Path: "/detail",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Detail", Text: "Details"}, nil
				},
			},
		)
		mustErr(t, err)
		rt, err := nativeui.NewRuntime(appScreens, nativeui.RuntimeOptions{})
		mustErr(t, err)
		var commands []nativeui.Command
		app := nativeframe.App{
			Name: "CapTest", ID: "dev.example.captest", Root: appScreens.Root,
			Start: func(string) error { return nil },
			Stop:  func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				mustErr(t, json.Unmarshal([]byte(payload), &cmd))
				commands = append(commands, cmd)
				if rejectSecondary && cmd.Kind == "hello" && cmd.Hello != nil {
					if _, ok := cmd.Hello.Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
						reply, err := json.Marshal(nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "secondary-windows/v1"`},
						})
						return string(reply), err
					}
				}
				return rt.CommandJSON(t.Context(), payload)
			},
		}
		return app, &commands
	}
	inline := func(work func() func()) { work()() }
	noopAfter := func(time.Duration, func()) func() bool { return func() bool { return true } }
	t.Run("unwired never advertises secondary-windows", func(t *testing.T) {
		app, cmds := makeApp(t, false)
		w := newScreensWithFileDialogs(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil)
		_ = w.view()
		t.Cleanup(func() { _ = w.stopServices() })
		var hello *nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
		}
		mustErrIf(t, hello == nil, "missing hello command")
		if _, ok := hello.Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
			t.Fatalf("unwired screens advertised secondary-windows/v1: %+v", hello.Capabilities)
		}
	})
	t.Run("wired advertises only on Windows", func(t *testing.T) {
		app, cmds := makeApp(t, false)
		var opened []string
		w := newScreensWithHost(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil, screensHostOptions{openWindow: func(route string) { opened = append(opened, route) }})
		_ = w.view()
		t.Cleanup(func() { _ = w.stopServices() })
		var hello *nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
		}
		mustErrIf(t, hello == nil, "missing hello command")
		got := hello.Capabilities[nativeui.CapabilitySecondaryWindows] == nativeui.SupportAvailable
		want := runtime.GOOS == "windows"
		if got != want {
			t.Fatalf("GOOS=%s: secondary-windows/v1 advertised=%v, want %v", runtime.GOOS, got, want)
		}
		frame := w.controller.Frame(true)
		hasWindowAction := len(frame.Panes) > 0 && slices.ContainsFunc(frame.Panes[0].More, func(a nativeframe.ActionView) bool { return a.ID == "open-win" })
		if hasWindowAction != want {
			t.Fatalf("GOOS=%s: WindowRoute action visible=%v, want %v (pane=%+v)", runtime.GOOS, hasWindowAction, want, frame.Panes)
		}
		if want {
			w.controller.Action(0, "open-win")
			mustErrIf(t, !slices.Equal(opened, []string{"/detail"}), "OpenWindow routes = %v, want [/detail]", opened)
		}
	})
	t.Run("legacy runtime hello downgrade", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows GPU advertises secondary-windows/v1 only on Windows")
		}
		app, cmds := makeApp(t, true)
		w := newScreensWithHost(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil, screensHostOptions{
			openWindow: func(string) { t.Error("legacy downgraded window should not open secondary windows") },
		})
		_ = w.view()
		mustErrIf(t, !w.controller.Started(), "legacy downgrade failed to start window")
		var hellos []*nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hellos = append(hellos, cmd.Hello)
			}
		}
		mustErrIf(t, len(hellos) != 2, "expected 2 hello attempts for legacy downgrade, got %d", len(hellos))
		if hellos[0].Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable {
			t.Fatalf("initial hello missing secondary-windows/v1: %+v", hellos[0].Capabilities)
		}
		if _, ok := hellos[1].Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
			t.Fatalf("downgraded hello retained secondary-windows/v1: %+v", hellos[1].Capabilities)
		}
		if hellos[1].Capabilities[nativeui.CapabilityGrid] != nativeui.SupportAvailable {
			t.Fatalf("downgraded hello dropped unrelated capability: %+v", hellos[1].Capabilities)
		}
		mustErr(t, w.stopServices())
		for _, cmd := range *cmds {
			mustErrIf(t, cmd.Kind == "disconnect", "downgraded single-window session sent disconnect")
		}
	})
}

func TestWindowSessionsDeferredStopRunsOnce(t *testing.T) {
	var stops int
	var sessions gpuWindowSessions
	app := sessions.controllerApp(nativeframe.App{
		Stop: func() error {
			stops++
			return errors.New("stop-sentinel")
		},
	})
	if err := app.Stop(); err != nil || stops != 0 {
		t.Fatalf("wrapped Stop ran early: err=%v stops=%d", err, stops)
	}
	if err := sessions.stopApp(); err == nil || err.Error() != "stop-sentinel" || stops != 1 {
		t.Fatalf("first stopApp: err=%v stops=%d", err, stops)
	}
	if err := sessions.stopApp(); err != nil || stops != 1 {
		t.Fatalf("second stopApp ran again: err=%v stops=%d", err, stops)
	}
}

func dialogTree(confirming *bool) Node {
	base := VStack(8, PushButton("new", Button{Label: "New note", Press: func() {}}), PushButton("delete", Button{Label: "Delete", Press: func() { *confirming = true }})).Padding(10)
	if !*confirming {
		return base
	}
	return DialogLayer("confirm", Dialog{
		Title: "Delete note", Content: Text("Delete this note?"),
		Confirm: "Delete", Cancel: "Keep",
		OnConfirm: func() { *confirming = false },
		OnCancel:  func() { *confirming = false },
	}, base)
}

func TestDialogContainsAndRestoresFocus(t *testing.T) {
	var s scene
	confirming := false
	size := image.Pt(720, 400)
	mustErr(t, s.set(dialogTree(&confirming)))
	s.layout(size)
	s.focus = "delete"
	confirming = true
	mustErr(t, s.set(dialogTree(&confirming)))
	s.layout(size)
	if _, open := s.topDialog(); !open {
		t.Fatal("the dialog layer was not placed")
	}
	mustErrIf(t, s.focus != "confirm-cancel", "focus = %q, want the dialog cancel button", s.focus)
	s.tab(false)
	mustErrIf(t, s.focus != "confirm-confirm", "Tab in the dialog moved to %q", s.focus)
	s.tab(false)
	mustErrIf(t, s.focus != "confirm-cancel", "Tab did not wrap inside the dialog: %q", s.focus)
	s.tab(true)
	mustErrIf(t, s.focus != "confirm-confirm", "Shift-Tab in the dialog moved to %q", s.focus)
	confirming = false
	mustErr(t, s.set(dialogTree(&confirming)))
	mustErrIf(t, s.focus != "delete", "focus = %q, want restore to the delete button", s.focus)
	mustErrIf(t, len(s.restore) != 0, "closing the dialog left restore state behind")
	s.layout(size)
	if _, open := s.topDialog(); open {
		t.Fatal("the dialog stayed open after leaving the tree")
	}
}

func TestDialogKeepsFocusWhenTheTreeIsRebuilt(t *testing.T) {
	var s scene
	confirming := false
	size := image.Pt(720, 400)
	mustErr(t, s.set(dialogTree(&confirming)))
	s.layout(size)
	s.focus = "delete"
	confirming = true
	mustErr(t, s.set(dialogTree(&confirming)))
	s.layout(size)
	s.focus = "confirm-confirm"
	for range 3 {
		mustErr(t, s.set(dialogTree(&confirming)))
		s.layout(size)
		mustErrIf(t, s.focus != "confirm-confirm", "rebuilding the dialog moved focus to %q", s.focus)
	}
	if s.restore["confirm"] != "delete" {
		t.Fatalf("rebuilds overwrote the captured focus: %q", s.restore["confirm"])
	}
	confirming = false
	mustErr(t, s.set(dialogTree(&confirming)))
	mustErrIf(t, s.focus != "delete", "focus = %q, want delete after the rebuilt dialog closed", s.focus)
}

func TestNestedDialogFocusesItsOwnLayer(t *testing.T) {
	var s scene
	base := Text("background")
	inner := DialogLayer("inner", Dialog{Title: "Inner", Confirm: "OK", OnConfirm: func() {}}, Text("inner base"))
	tree := DialogLayer("outer", Dialog{Title: "Outer", Content: inner}, base)
	mustErr(t, s.set(tree))
	size := image.Pt(720, 400)
	s.layout(size)
	dialog, ok := s.topDialog()
	if !ok || dialog.node.key != "inner" {
		t.Fatalf("topmost dialog = %v, want inner", dialog.node.key)
	}
	mustErrIf(t, s.focus != "inner-confirm", "focus = %q, want the inner dialog button", s.focus)
	s.tab(false)
	mustErrIf(t, s.focus != "inner-confirm", "Tab left the inner dialog: %q", s.focus)
	mustErr(t, s.set(DialogLayer("outer", Dialog{Title: "Outer", Content: Text("no inner")}, base)))
	s.layout(size)
	if dialog, _ := s.topDialog(); dialog.node.key != "outer" {
		t.Fatalf("topmost dialog = %q, want outer", dialog.node.key)
	}
	mustErrIf(t, s.focus != "outer-confirm" && s.focus != "", "focus = %q, want it back in the outer layer", s.focus)
}

func TestDialogPanelBoxCentersAndClamps(t *testing.T) {
	panel := VStack(10, Heading("Title"), Text("Body"), HStack(8, Node{}, PushButton("ok-confirm", Button{Label: "OK"}).Width(120)).Height(34)).Padding(18)
	if got := naturalHeight(panel, 380); got != 44+28+34+2*10+2*18 {
		t.Fatalf("naturalHeight = %d", got)
	}
	node := Node{kind: dialogNode, value: Dialog{}, children: []Node{{}, panel}}
	got := dialogPanelBox(image.Rect(0, 0, 800, 600), node)
	if got.Dx() != 380 || got.Min.X != (800-380)/2 {
		t.Fatalf("width %d at %d, want 380 centered", got.Dx(), got.Min.X)
	}
	if got.Dy() != 162 || got.Min.Y != (600-162)/2 {
		t.Fatalf("height %d at %d, want 162 centered", got.Dy(), got.Min.Y)
	}
	small := dialogPanelBox(image.Rect(0, 0, 100, 80), node)
	mustErrIf(t, small.Dx() != 52 || small.Dy() != 32, "clamped panel = %v, want 52x32", small)
	mustErrIf(t, !small.In(image.Rect(0, 0, 100, 80)), "the clamped panel leaves the window")
}

func TestDialogReservesSpaceForGrid(t *testing.T) {
	grid := Node{kind: gridNode, value: screenGrid{list: &nativeframe.ListView{
		Grid: &nativeframe.GridView{Columns: 2},
		Rows: []nativeframe.RowView{{ID: "first"}, {ID: "second"}, {ID: "last"}},
	}}, children: []Node{
		PushButton("first", Button{Label: "First"}),
		PushButton("second", Button{Label: "Second"}),
		PushButton("last", Button{Label: "Last"}),
	}}
	var s scene
	mustErr(t, s.set(DialogLayer("sheet", Dialog{Title: "Grid", Cancel: "Close", Content: Scroll("grid-scroll", grid)}, Text("Base"))))
	s.layout(image.Pt(800, 600))
	first, firstShown := s.find("first")
	last, lastShown := s.find("last")
	if !firstShown || !lastShown || first.clip.Empty() || last.clip.Empty() || !first.box.In(first.clip) || !last.box.In(last.clip) || first.box.Min.Y >= last.box.Min.Y {
		t.Fatalf("grid tiles do not fit inside the dialog scroll area: first %v in %v, last %v in %v", first.box, first.clip, last.box, last.clip)
	}
}

func TestDialogReservesItsButtonKeys(t *testing.T) {
	var s scene
	tree := DialogLayer("x", Dialog{Confirm: "OK", Cancel: "No"}, PushButton("x-confirm", Button{Label: "Clash", Press: func() {}}))
	if err := s.set(tree); err == nil {
		t.Fatal("a dialog button key collision was accepted")
	}
}

func TestDialogFocusesTheNamedControl(t *testing.T) {
	var s scene
	press := func() {}
	content := PushButton("under", Button{Label: "Under", Press: press})
	body := HStack(8, PushButton("risky", Button{Label: "Erase", Press: press}), PushButton("safe", Button{Label: "Keep", Press: press}))
	for _, c := range []struct{ focus, want string }{{"safe", "safe"}, {"", "risky"}, {"missing", "risky"}, {"under", "risky"}} {
		s = scene{}
		mustErr(t, s.set(DialogLayer("ask", Dialog{Content: body, Focus: c.focus}, content)))
		s.layout(image.Pt(800, 600))
		mustErrLogIf(t, s.focus != c.want, "Focus %q: focused %q, want %q", c.focus, s.focus, c.want)
	}
}

func menuScreens(t *testing.T, run nativeframe.Runner) *screensHarness {
	t.Helper()
	f := framefixture.New(t)
	f.AppMenu = func(s nativeui.Screen) []nativeui.MenuGroup {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuGroup{{Label: "File & notes", Entries: []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}}}
		case "Note":
			return []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "copy", Label: "Copy note"}, {ActionID: "save", Label: "Save note"}}}}
		case "Rows":
			return []nativeui.MenuGroup{{Label: "Rows", Entries: []nativeui.MenuEntry{{ActionID: "sheet", Label: "Open sheet"}}}}
		}
		return nil
	}
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w := newScreens(app, t.TempDir(), run, func(time.Duration, func()) func() bool { return func() bool { return true } }, nil, nil)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	h := &screensHarness{t: t, f: f, w: w}
	h.refresh()
	return h
}

func TestScreenAppMenuUsesTopPaneAndCurrentDraft(t *testing.T) {
	h := menuScreens(t, func(work func() func()) { work()() })
	if m := h.view.appMenu; !m.state.Allowed() || m.pane.Level != 0 || m.pane.AppMenu[0].Label != "File & notes" {
		t.Fatalf("root menu = %+v", m.pane)
	}
	h.w.controller.OpenRow(0, 0)
	h.refresh()
	if m := h.view.appMenu; !m.state.Allowed() || m.pane.Level != 1 || m.pane.AppMenu[0].Label != "File" || len(h.w.controller.Frame(true).Panes) != 2 {
		t.Fatalf("detail menu = %+v", m.pane)
	}
	key := h.view.appMenu.pane.Key
	h.resize(720)
	m := h.view.appMenu
	if m.pane.Key != key || m.pane.Level != 1 || len(h.w.controller.Frame(false).Panes) != 1 {
		t.Fatalf("narrow menu = %+v", m.pane)
	}
	h.node("pane1-field-body").value.(Field).Change("boots\nsocks")
	m.action(m.pane.Level, m.pane.AppMenu[0].Entries[1].ActionID)
	if len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("menu saved %v", h.f.Saved)
	}
	h.w.controller.OpenTab(1)
	h.refresh()
	if m := h.view.appMenu; m.action != nil || len(m.pane.AppMenu) != 0 {
		t.Fatalf("settings menu = %+v", m.pane)
	}
}

func TestScreenAppMenuDisablesWhileWindowIsOwned(t *testing.T) {
	var held func() func()
	hold := false
	h := menuScreens(t, func(work func() func()) {
		if hold {
			held = work
		} else {
			work()()
		}
	})
	c := h.w.controller
	c.OpenTab(2)
	h.refresh()
	hold = true
	c.Action(0, "sheet")
	h.refresh()
	if m := h.view.appMenu; m.state.Allowed() || !m.state.Busy || m.pane.AppMenu[0].Label != "Rows" {
		t.Fatalf("pending command menu state = %+v", m.state)
	}
	hold = false
	held()()
	h.refresh()
	if m := h.view.appMenu; m.state.Allowed() || !m.state.Sheet || m.pane.AppMenu[0].Label != "Rows" {
		t.Fatalf("sheet menu state = %+v", m.state)
	}
	c.CloseSheet()
	h.refresh()
	mustErrIf(t, !h.view.appMenu.state.Allowed(), "closing the sheet left its parent menu disabled")
	c.OpenTab(0)
	c.OpenRow(0, 0)
	c.Edit(1, "body", "unfinished")
	c.Back()
	h.refresh()
	if m := h.view.appMenu; m.state.Allowed() || !m.state.Prompt || m.pane.AppMenu[0].Label != "File" {
		t.Fatalf("leave prompt menu state = %+v", m.state)
	}
	h.node("ask-stay").value.(Button).Press()
	h.refresh()
	mustErrIf(t, !h.view.appMenu.state.Allowed() || h.view.appMenu.pane.Level != 1 || h.node("pane1-field-body").value.(Field).Value != "unfinished",
		"keeping the draft did not restore the editor menu and draft")
	c.Action(0, "broken")
	h.refresh()
	if state := h.view.appMenu.state; !h.has("alert-confirm") || !state.Prompt || state.Allowed() {
		t.Fatalf("alert menu state = %+v", state)
	}
	h.press("alert-confirm")
	if state := h.view.appMenu.state; state.Prompt || !state.Allowed() {
		t.Fatalf("dismissing the alert did not restore the menu: %+v", state)
	}
}

func TestMenuStepSkipsSeparatorsAndDisabledEntries(t *testing.T) {
	menu := Menu{Label: "Actions", Items: []MenuItem{
		{Label: "Rename", Action: func() {}},
		{},
		{Label: "Blocked", Disabled: true, Action: func() {}},
		{Label: "Delete", Action: func() {}},
	}}
	if menu.firstEnabled() != 0 {
		t.Fatalf("firstEnabled = %d, want 0", menu.firstEnabled())
	}
	if got := menu.step(0, 1); got != 3 {
		t.Fatalf("step down = %d, want 3 (skip separator and disabled)", got)
	}
	if got := menu.step(3, 1); got != 0 {
		t.Fatalf("step wrap = %d, want 0", got)
	}
	if got := menu.step(0, -1); got != 3 {
		t.Fatalf("step up from first = %d, want 3", got)
	}
	mustErrIf(t, !menu.focusable(), "a menu with enabled entries must be focusable")
	mustErrIf(t, (Menu{Label: "Empty"}).focusable() || (Menu{Label: "Blocked", Items: []MenuItem{{Label: "No", Disabled: true, Action: func() {}}}}).focusable(),
		"a menu without enabled entries must not be focusable")
}

func TestMenuEntriesLayOutBelowTheButton(t *testing.T) {
	var s scene
	menu := Menu{Label: "Actions", Items: []MenuItem{
		{Label: "Rename", Action: func() {}},
		{},
		{Label: "Delete", Action: func() {}},
	}}
	mustErr(t, s.set(VStack(8, MenuButton("actions", menu)).Padding(10)))
	s.layout(image.Pt(600, 400))
	item, ok := s.find("actions")
	mustErrIf(t, !ok, "the menu button was not placed")
	control := item.controlBox()
	for i := range menu.Items {
		box := item.menuBox(i)
		mustErrIf(t, box.Min.X != control.Min.X || box.Dx() != control.Dx() || box.Dy() != 30, "menu entry %d = %v does not line up under %v", i, box, control)
		if i > 0 && box.Min.Y != item.menuBox(i-1).Max.Y {
			t.Fatalf("menu entries %d and %d do not stack", i-1, i)
		}
	}
	if first := item.menuBox(0); first.Min.Y <= control.Max.Y {
		t.Fatal("the first menu entry overlaps the button")
	}
}

func TestTabStripPlacesHeaderAboveContent(t *testing.T) {
	var s scene
	root := TabStrip("tabs", Tabs{Labels: []string{"One", "Two", "Three"}, Selected: 1, Change: func(int) {}}, PushButton("inside", Button{Label: "OK", Press: func() {}})).Padding(4)
	mustErr(t, s.set(root))
	size := image.Pt(600, 400)
	s.layout(size)
	strip, ok := s.find("tabs")
	mustErrIf(t, !ok, "the tab strip was not placed")
	header := tabsHeader(strip)
	if header.Min != strip.box.Min || header.Dy() != tabsHeaderHeight || header.Dx() != strip.box.Dx() {
		t.Fatalf("unexpected tab header %v inside %v", header, strip.box)
	}
	for i := range 3 {
		segment := tabSegment(strip, i)
		mustErrIf(t, segment.Dy() != header.Dy() || !segment.In(header), "segment %d = %v does not fill the header", i, segment)
		if i > 0 && segment.Min.X != tabSegment(strip, i-1).Max.X {
			t.Fatalf("segments %d and %d leave a gap", i-1, i)
		}
	}
	mustErrIf(t, tabSegment(strip, 2).Max.X != header.Max.X, "the last segment does not reach the header edge")
	button, _ := s.find("inside")
	mustErrIf(t, button.box.Min.Y < header.Max.Y || !button.box.In(strip.box), "tab content overlaps the header or leaves the strip")
}

func TestTabStripWithoutChangeTakesNoFocus(t *testing.T) {
	var s scene
	mustErr(t, s.set(TabStrip("tabs", Tabs{Labels: []string{"Only"}}, Text("body"))))
	s.layout(image.Pt(600, 400))
	item, _ := s.find("tabs")
	mustErrIf(t, item.focusable(), "a strip without Change must not take focus")
	state := s.states["tabs"]
	mustErr(t, s.set(VStack(0, Text("first"), TabStrip("tabs", Tabs{Labels: []string{"Only"}, Change: func(int) {}}, Text("body")))))
	s.layout(image.Pt(600, 400))
	mustErrIf(t, s.states["tabs"] != state, "the strip lost its retained state when it moved")
}

func TestGPUViewportKeepsPausedRowsDuringReplay(t *testing.T) {
	table := Table{Key: "all", Count: 1_000_000, Follow: true}
	var v viewport
	v.update(table, 20)
	mustErrIf(t, v.top != table.Count-20, "live viewport started at %d", v.top)
	table.Follow = false
	v.update(table, 20)
	v.scroll(-50)
	anchor := v.top
	for range 500 {
		table.Count += 100
		v.update(table, 20)
		mustErrIf(t, v.top != anchor, "paused viewport moved from %d to %d", anchor, v.top)
	}
	v.update(table, 24)
	mustErrIf(t, v.top != anchor, "resize moved paused viewport to %d", v.top)
	table.Follow = true
	v.update(table, 24)
	mustErrIf(t, v.top != table.Count-24, "resumed viewport stopped at %d", v.top)
	table.Key, table.Follow = "filtered", false
	v.update(table, 24)
	mustErrIf(t, v.top != 0, "filter started at %d", v.top)
}

func TestSceneReordersKeyedControlsDuringReplay(t *testing.T) {
	var s scene
	table := Table{Key: "all", Count: 1_000_000, Select: func(int) {}}
	left := VirtualTable("left", table)
	right := VirtualTable("right", table)
	size := image.Pt(900, 500)
	mustErr(t, s.set(Split("split", 65, left, right)))
	s.layout(size)
	a, _ := s.find("left")
	b, _ := s.find("right")
	s.states["split"].split = 42
	a.state.viewport.scroll(140)
	b.state.viewport.scroll(30)
	s.focus = "right"
	table.Count += 50_000
	root := Split("split", 65, VirtualTable("right", table), Panel(VirtualTable("left", table)))
	mustErr(t, s.set(root))
	s.layout(size)
	nextA, _ := s.find("left")
	nextB, _ := s.find("right")
	mustErrIf(t, nextA.box.Min.X <= nextB.box.Min.X || s.states["split"].split != 42, "the new order or the retained split size was lost")
	mustErrIf(t, nextA.state != a.state || nextB.state != b.state || nextA.state.viewport.top != 140 || nextB.state.viewport.top != 30 ||
		nextA.state.viewport.count != table.Count || s.focus != "right",
		"the tables lost their independent viewport or focus")
	s.tab(false)
	mustErrIf(t, s.focus != "left", "Tab used the old layout order: focus = %q", s.focus)
	mustErr(t, s.set(VStack(0, PushButton("left", Button{Label: "Reset", Press: func() {}}))))
	s.layout(size)
	mustErrIf(t, s.states["right"] != nil || s.states["split"] != nil || s.states["left"] == a.state, "removed or replaced controls still have retained state")
	mustErrIf(t, s.focus != "left", "focus did not recover to the remaining button")
}

func TestSceneClampsSmallLayoutAndRejectsDuplicateKeys(t *testing.T) {
	var s scene
	mustErr(t, s.set(VStack(8, HStack(8, PushButton("one", Button{}).Width(120), SelectBox("two", Choice{})).Height(40), Panel(Paint(nil))).Padding(4)))
	for _, size := range []image.Point{image.Pt(720, 400), image.Pt(10, 10), image.Pt(1, 1)} {
		s.layout(size)
		for _, item := range s.items {
			if item.box.Empty() || !item.box.In(image.Rectangle{Max: size}) {
				t.Fatalf("layout for %v placed a node outside the window: %v", size, item.box)
			}
		}
	}
	if err := s.set(HStack(0, PushButton("same", Button{}), VirtualTable("same", Table{}))); err == nil {
		t.Fatal("duplicate interactive keys were accepted")
	}
	mustErrIf(t, s.states["one"] == nil || s.states["same"] != nil, "a rejected tree replaced the retained state")
}

func TestEveryIconParsesInsideItsGrid(t *testing.T) {
	icons := []Icon{IconBack, IconMore, IconAdd, IconCompose, IconInfo, IconShare, IconFile, IconPhoto,
		IconAudio, IconNotes, IconSettings, IconRefresh, IconDevice, IconBuild}
	mustErrIf(t, len(iconFiles) != len(icons), "%d icon files for %d icons", len(iconFiles), len(icons))
	for _, icon := range icons {
		shape, ok := iconShapeFor(icon)
		if !ok {
			_, err := loadIcons()
			t.Fatalf("icon %q has no outline: %v", icon, err)
		}
		if shape[0].kind != 'M' {
			t.Errorf("icon %q starts with %q, not a move", icon, shape[0].kind)
		}
		for _, op := range shape {
			n := map[byte]int{'M': 1, 'L': 1, 'C': 3, 'Z': 0}[op.kind]
			for _, p := range op.pts[:n] {
				mustErrLogIf(t, p.x < 0 || p.y < 0 || p.x > iconGrid || p.y > iconGrid || math.IsNaN(p.x) || math.IsNaN(p.y), "icon %q has a point off its grid: %+v", icon, p)
			}
		}
	}
	if _, ok := iconShapeFor("no-such-icon"); ok {
		t.Error("an unknown icon has an outline")
	}
	if _, ok := iconShapeFor(""); ok {
		t.Error("no icon has an outline")
	}
}

func TestScreenIconsCoverNativeUIIcons(t *testing.T) {
	want := map[nativeui.Icon]Icon{
		nativeui.IconAdd:      IconAdd,
		nativeui.IconCompose:  IconCompose,
		nativeui.IconInfo:     IconInfo,
		nativeui.IconShare:    IconShare,
		nativeui.IconFile:     IconFile,
		nativeui.IconPhoto:    IconPhoto,
		nativeui.IconAudio:    IconAudio,
		nativeui.IconNotes:    IconNotes,
		nativeui.IconSettings: IconSettings,
		nativeui.IconRefresh:  IconRefresh,
		nativeui.IconDevice:   IconDevice,
		nativeui.IconBuild:    IconBuild,
	}
	mustErrIf(t, len(screenIcons) != len(want), "screenIcons maps %d icons, want %d", len(screenIcons), len(want))
	for from, to := range want {
		if screenIcons[from] != to {
			t.Errorf("nativeui icon %q maps to %q, want %q", from, screenIcons[from], to)
		}
		if _, ok := iconShapeFor(screenIcons[from]); !ok {
			t.Errorf("nativeui icon %q has no outline", from)
		}
	}
}

func near(a, b iconPoint) bool { return math.Abs(a.x-b.x) < 1e-6 && math.Abs(a.y-b.y) < 1e-6 }

func TestIconPathData(t *testing.T) {
	parse := func(d string) iconShape {
		t.Helper()
		shape, err := parseIcon([]byte(`<svg viewBox="0 0 24 24"><path d="` + d + `"/></svg>`))
		mustErrf(t, err, "%q", d)
		return shape
	}
	arc := parse("M2 12a10 10 0 0 1 20 0")
	mustErrIf(t, len(arc) != 3 || arc[1].kind != 'C' || arc[2].kind != 'C', "half circle = %+v, want a move and two quarter curves", arc)
	if !near(arc[1].pts[2], iconPoint{12, 2}) || !near(arc[2].pts[2], iconPoint{22, 12}) {
		t.Fatalf("half circle runs through %+v to %+v", arc[1].pts[2], arc[2].pts[2])
	}
	box := parse("m1 1 2 0h2v2H1z")
	kinds := ""
	for _, op := range box {
		kinds += string(op.kind)
	}
	mustErrIf(t, kinds != "MLLLLZ" || !near(box[1].pts[0], iconPoint{3, 1}) || !near(box[2].pts[0], iconPoint{5, 1}) ||
		!near(box[3].pts[0], iconPoint{5, 3}) || !near(box[4].pts[0], iconPoint{1, 3}),
		"relative path = %+v", box)
	flags := parse("M10 10a.5.5 0 011 1")
	if end := flags[len(flags)-1].pts[2]; !near(end, iconPoint{11, 11}) {
		t.Fatalf("compact arc ends at %+v", end)
	}
	if _, err := parseIcon([]byte(`<svg><path d="M1 1 X"/></svg>`)); err == nil {
		t.Fatal("an unknown path command was accepted")
	}
	if _, err := parseIcon([]byte(`<svg><ellipse cx="1"/></svg>`)); err == nil {
		t.Fatal("an unsupported element was accepted")
	}
}

func TestIconMenuOpensFromItsRightEdge(t *testing.T) {
	var s scene
	menu := Menu{Label: "More", Icon: IconMore, Items: []MenuItem{
		{Label: "Share this list with someone", Action: func() {}},
		{Label: "Fail", Action: func() {}},
	}}
	mustErr(t, s.set(HStack(8, Node{}, MenuButton("right", menu).Width(iconButtonWidth), Node{}.Width(100))))
	s.layout(image.Pt(600, 400))
	item, _ := s.find("right")
	control := item.controlBox()
	want := buttonWidth(menu.Items[0].Label)
	for i := range menu.Items {
		box := item.menuBox(i)
		if box.Max.X != control.Max.X || box.Dx() != want {
			t.Fatalf("entry %d = %v, want %d wide ending at the button's right edge %d", i, box, want, control.Max.X)
		}
	}
	mustErr(t, s.set(HStack(8, MenuButton("left", menu).Width(iconButtonWidth), Node{})))
	s.layout(image.Pt(600, 400))
	item, _ = s.find("left")
	if box := item.menuBox(0); box.Min.X != 0 || box.Dx() != want {
		t.Fatalf("entry = %v, want it inside the window and %d wide", box, want)
	}
}

func TestTextBufferMovesAndDeletesGraphemes(t *testing.T) {
	var b textBuffer
	b.sync("e\u0301👩‍💻\r\nsecond", true)
	mustErrIf(t, len(b.lines) != 2, "lines = %v", b.lines)
	b.move(0, false)
	b.move(b.step(b.cursor, 1), false)
	mustErrIf(t, b.cursor != len("e\u0301"), "caret stopped inside an accented character")
	b.move(b.step(b.cursor, 1), true)
	start, end := b.selection()
	mustErrIf(t, b.value[start:end] != "👩‍💻", "selection split an emoji sequence")
	b.replace(start, end, "")
	mustErrIf(t, b.value != "e\u0301\nsecond" || b.cursor != len("e\u0301"), "after delete: %#v", b)
}

func TestTextInputNormalizesPastedControlCharacters(t *testing.T) {
	const value = "a\r\nb\tc\x00d"
	if got := cleanInput(value, false); got != "a b cd" {
		t.Fatalf("single line = %q", got)
	}
	if got := cleanInput(value, true); got != "a\nb\tcd" {
		t.Fatalf("multiline = %q", got)
	}
}

func TestTextSelectionSurvivesKeyedViewUpdate(t *testing.T) {
	var s scene
	field := Field{Label: "Title", Value: "Draft title", Change: func(string) {}}
	mustErr(t, s.set(TextInput("title", field)))
	s.layout(image.Pt(300, 100))
	first, _ := s.find("title")
	first.state.edit.move(0, false)
	first.state.edit.move(5, true)
	field.Error = "Check the title."
	mustErr(t, s.set(VStack(4, Text("Draft"), TextInput("title", field))))
	s.layout(image.Pt(300, 120))
	next, _ := s.find("title")
	start, end := next.state.edit.selection()
	mustErrIf(t, next.state.edit != first.state.edit || start != 0 || end != 5 || s.focus != "title", "moving the field or showing validation reset keyboard focus or selection")
}

func tenPixels(start, end int) float64 { return float64(10 * (end - start)) }

func TestTextAreaWrapsAtSpacesAndInsideLongWords(t *testing.T) {
	var b textBuffer
	b.sync("one two three\nabcdefghij\nshort", true)
	b.wrap(80, "face", nil, tenPixels)
	want := []struct {
		text string
		soft bool
	}{{"one two ", false}, {"three", true}, {"abcdefgh", false}, {"ij", true}, {"short", false}}
	mustErrIf(t, len(b.lines) != len(want), "lines %v soft %v", b.lines, b.soft)
	for i, line := range want {
		lo, hi := b.lineBounds(i)
		if b.value[lo:hi] != line.text || b.soft[i] != line.soft {
			t.Errorf("line %d = %q soft %v, want %q soft %v", i, b.value[lo:hi], b.soft[i], line.text, line.soft)
		}
	}
	if end := b.lineEnd(0); end != len("one two") {
		t.Errorf("end of the first line = %d", end)
	}
	mustErrLogIf(t, b.line(len("one two ")) != 1, "the place after a wrap is not on the next line")
	b.wrap(80, "face", nil, func(int, int) float64 { t.Fatal("measured again"); return 0 })
	b.wrap(200, "face", nil, tenPixels)
	mustErrIf(t, len(b.lines) != 3, "at twenty characters a line: %v", b.lines)
	b.replace(0, 0, "x")
	mustErrIf(t, len(b.lines) != 3 || b.wrapWidth != 0, "after an edit: %v, wrapped to %d", b.lines, b.wrapWidth)
}

func TestTextAreaWrapKeepsItsScroll(t *testing.T) {
	var b textBuffer
	b.sync("aaaa aaaa aaaa aaaa\nb", true)
	b.wrap(50, "face", nil, tenPixels)
	b.scrollLine = 3
	b.sync("aaaa aaaa aaaa aaaa\nb\nc", true)
	mustErrIf(t, b.scrollLine != 3, "scroll before wrapping = %d", b.scrollLine)
	b.wrap(50, "face", nil, tenPixels)
	mustErrIf(t, b.scrollLine != 3 || len(b.lines) != 6, "scroll %d of %d lines", b.scrollLine, len(b.lines))
	b.wrap(100, "face", nil, tenPixels)
	mustErrIf(t, b.scrollLine != 1 || len(b.lines) != 4, "at ten characters a line: scroll %d of %d lines", b.scrollLine, len(b.lines))
}

func TestTextAreaWrapMeasuresEachLineOnly(t *testing.T) {
	var b textBuffer
	b.sync(strings.Repeat("abcd ", 2000), true)
	measured := 0
	b.wrap(80, "face", nil, func(start, end int) float64 {
		measured += end - start
		return tenPixels(start, end)
	})
	mustErrIf(t, len(b.lines) != 2000, "%d lines", len(b.lines))
	mustErrIf(t, measured > 200_000, "measured %d bytes to wrap 10000", measured)
}

func accScene(t *testing.T, view View, size image.Point) accSnapshot {
	t.Helper()
	var s scene
	mustErrf(t, s.set(workspaceContent(view)), "scene set")
	s.layout(size)
	return s.accSnapshot()
}

func accFind(t *testing.T, snap accSnapshot, key string, row int) accElement {
	t.Helper()
	i := snap.accFindByKey(key, row)
	mustErrIf(t, i < 0, "no accessible element for key %q row %d", key, row)
	return snap.Elements[i]
}

func accFindByRole(snap accSnapshot, role accRole) accElement {
	for _, e := range snap.Elements {
		if e.Role == role {
			return e
		}
	}
	panic("no element with role")
}

func TestAccSnapshotHidesControlsBehindModal(t *testing.T) {
	view := View{Content: DialogLayer("discard", Dialog{
		Title: "Discard draft?", Content: Text("Discard the unsaved edits."),
		Cancel: "Keep editing", OnCancel: func() {},
		Confirm: "Discard", OnConfirm: func() {},
	}, PushButton("save", Button{Label: "Save", Press: func() {}}))}
	snap := accScene(t, view, image.Pt(900, 600))
	mustErrIf(t, snap.accFindByKey("save", -1) >= 0, "the save button was exposed behind the modal")
	cancel := accFind(t, snap, "discard-cancel", -1)
	mustErrIf(t, !cancel.Focused || cancel.Name != "Keep editing", "modal should expose its safe default with focus: %+v", cancel)
	headings := 0
	for _, e := range snap.Elements {
		if e.Role == accHeadingRole && e.Name == "Discard draft?" {
			headings++
		}
	}
	mustErrIf(t, headings != 1, "the dialog title is exposed %d times, want once", headings)
}

func TestAccSnapshotTracksTabSelectionAndOpenMenu(t *testing.T) {
	var s scene
	content := VStack(8,
		MenuButton("actions", Menu{Label: "Note actions", Items: []MenuItem{
			{Label: "Discard draft", Action: func() {}},
			{},
			{Label: "Restore", Disabled: true, Action: func() {}},
		}}),
		TabStrip("note-tabs", Tabs{Labels: []string{"Write", "Details"}, Selected: 1, Change: func(int) {}}, Text("Editor")),
	)
	mustErr(t, s.set(content))
	s.layout(image.Pt(900, 600))
	s.focus = "note-tabs"
	closed := s.accSnapshotWithMenu("")
	tab := accFind(t, closed, "note-tabs", 1)
	mustErrIf(t, tab.Role != accTabItemRole || !tab.Selected || !tab.Focused || tab.Parent != closed.accFindByKey("note-tabs", -1),
		"second tab was not the focused selection: %+v", tab)
	mustErrIf(t, closed.accFindByKey("actions", 0) >= 0, "a closed menu exposed its items")
	s.focus = "actions"
	open := s.accSnapshotWithMenu("actions")
	trigger := accFind(t, open, "actions", -1)
	item := accFind(t, open, "actions", 0)
	mustErrIf(t, !trigger.Expanded || trigger.Focused || item.Role != accMenuItemRole || !item.Focused || item.Parent != open.accFindByKey("actions", -2),
		"the open menu did not transfer focus to its first item: %+v, %+v", trigger, item)
	if disabled := accFind(t, open, "actions", 2); disabled.Enabled || disabled.Focusable || open.accFindByKey("actions", 1) >= 0 {
		t.Fatal("a disabled entry was focusable or the separator was exposed as an action")
	}
}

func TestAccSnapshotWorkspaceControls(t *testing.T) {
	view := View{
		Title:   "Notes",
		Buttons: []Button{{Label: "New note", Press: func() {}}, {Label: "Save", Disabled: true, Press: func() {}}},
		Filter:  Choice{Options: []string{"All notes", "Pinned"}, Selected: 1, Change: func(int) {}},
		Table: Table{
			Key:     "rows",
			Columns: []Column{{Title: "When"}, {Title: "Text"}},
			Count:   40,
			Cell:    func(row, column int) string { return []string{"12:0" + string(rune('0'+row%10)), "line"}[column] },
			Select:  func(int) {},
		},
		Detail: Detail{Title: "Note", Text: "body", Copy: "body"},
		Status: "3 notes",
	}
	snap := accScene(t, view, image.Pt(1120, 700))
	if got := accFind(t, snap, "button-0", -1); got.Name != "New note" || !got.Enabled || !got.Focusable {
		t.Errorf("button-0: name=%q enabled=%v focusable=%v", got.Name, got.Enabled, got.Focusable)
	}
	if got := accFind(t, snap, "button-1", -1); got.Name != "Save" || got.Enabled || got.Focused {
		t.Errorf("disabled button: name=%q enabled=%v focused=%v", got.Name, got.Enabled, got.Focused)
	}
	filter := accFind(t, snap, "filter", -1)
	mustErrLogIf(t, filter.Role != accComboRole || filter.Name != "Pinned" || filter.Value != "Pinned", "filter: role=%v name=%q value=%q", filter.Role, filter.Name, filter.Value)
	if got := accFind(t, snap, "table", -1); got.Role != accListRole || got.Name != "When, Text" || !got.Focusable {
		t.Errorf("table: role=%v name=%q focusable=%v", got.Role, got.Name, got.Focusable)
	}
	detail := accFind(t, snap, "detail", -1)
	mustErrLogIf(t, detail.Role != accTextRole || detail.Value != "body", "detail: role=%v value=%q", detail.Role, detail.Value)
	if got := accFindByRole(snap, accStatusRole); got.Name != "3 notes" {
		t.Errorf("status: name=%q", got.Name)
	}
	if got := accFind(t, snap, "detail", 0); got.Role != accButtonRole || got.Name != "Copy Note" || got.Parent != snap.accFindByKey("detail", -1) {
		t.Errorf("copy child: %+v", got)
	}
	mustErrLogIf(t, snap.Focus < 0 || snap.Elements[snap.Focus].Key != "table", "focus = %d, want the table", snap.Focus)
	mustErrLogIf(t, !snap.Elements[snap.Focus].Focused, "focused flag not set on the table")
	table := snap.accFindByKey("table", -1)
	rows := 0
	for _, e := range snap.Elements {
		if e.Role == accRowRole && e.Key == "table" {
			mustErrLogIf(t, e.Parent != table, "row %d parent = %d, want %d", e.Row, e.Parent, table)
			if e.Box.Dy() != rowHeight {
				t.Errorf("row %d height = %d, want %d", e.Row, e.Box.Dy(), rowHeight)
			}
			rows++
		}
	}
	mustErrLogIf(t, rows == 0 || rows >= 40, "visible rows = %d, want the visible page of 40", rows)
	first := accFind(t, snap, "table", 0)
	if want := "12:00 | line"; first.Name != want {
		t.Errorf("row 0 name = %q, want %q", first.Name, want)
	}
}

func TestAccSnapshotTableSelectionAndScroll(t *testing.T) {
	var s scene
	err := s.set(workspaceContent(View{
		Title: "log",
		Table: Table{
			Key:      "rows",
			Columns:  []Column{{Title: "Line"}},
			Count:    500,
			Cell:     func(row, column int) string { return "entry" },
			Select:   func(int) {},
			Selected: 3,
		},
	}))
	mustErr(t, err)
	s.layout(image.Pt(800, 600))
	snap := s.accSnapshot()
	if got := accFind(t, snap, "table", 3); !got.Selected {
		t.Errorf("row 3 not marked selected")
	}
	if got := accFind(t, snap, "table", 0); got.Selected {
		t.Errorf("row 0 marked selected")
	}
	table, _ := s.find("table")
	table.state.viewport.scroll(10)
	s.layout(image.Pt(800, 600))
	snap = s.accSnapshot()
	if i := snap.accFindByKey("table", 3); i >= 0 {
		t.Errorf("row 3 still exposed after scrolling away")
	}
	if got := accFind(t, snap, "table", 10); got.Selected {
		t.Errorf("row 10 should be exposed but not selected")
	}
}

func TestAccSnapshotFieldsAndToggles(t *testing.T) {
	content := VStack(8, Heading("New"), TextInput("title", Field{Label: "Title", Value: "hello", Change: func(string) {}}),
		TextInput("draft", Field{Placeholder: "Name", Error: "required", Change: func(string) {}}),
		TextArea("body", Field{Label: "Note", Value: "line", Disabled: true, Change: func(string) {}}),
		TextArea("log", Field{Placeholder: "Log", Value: "started", ReadOnly: true}),
		Checkbox("pin", Toggle{Label: "Pin", Checked: true, Change: func(bool) {}}),
		Switch("auto", Toggle{Label: "Auto", Disabled: true, Change: func(bool) {}}),
		Text("plain"),
		Status("saved"),
	)
	var s scene
	mustErr(t, s.set(content))
	s.layout(image.Pt(400, 700))
	snap := s.accSnapshot()
	title := accFind(t, snap, "title", -1)
	mustErrLogIf(t, title.Role != accInputRole || title.Name != "Title" || title.Value != "hello" || !title.Enabled || !title.Focusable, "title field: %+v", title)
	draft := accFind(t, snap, "draft", -1)
	mustErrLogIf(t, draft.Name != "Name" || draft.Help != "required", "draft field name/help = %q/%q", draft.Name, draft.Help)
	body := accFind(t, snap, "body", -1)
	mustErrLogIf(t, body.Role != accAreaRole || body.Enabled || body.Focused, "disabled area: %+v", body)
	log := accFind(t, snap, "log", -1)
	mustErrLogIf(t, log.Role != accAreaRole || log.Name != "Log" || log.Value != "started" || !log.Enabled || !log.ReadOnly || !log.Focusable, "read-only area: %+v", log)
	mustErrLogIf(t, title.ReadOnly, "an editable field is read-only: %+v", title)
	pin := accFind(t, snap, "pin", -1)
	mustErrLogIf(t, pin.Role != accToggleRole || !pin.Checked || !pin.Enabled, "pin toggle: %+v", pin)
	auto := accFind(t, snap, "auto", -1)
	mustErrLogIf(t, auto.Checked || auto.Enabled, "disabled switch: %+v", auto)
	if got := accFindByRole(snap, accStatusRole); got.Name != "saved" {
		t.Errorf("status: name=%q", got.Name)
	}
}

func TestAccSnapshotFingerprints(t *testing.T) {
	base := View{
		Title:   "t",
		Buttons: []Button{{Label: "Go", Press: func() {}}},
		Table:   Table{Key: "rows", Columns: []Column{{Title: "c"}}, Count: 3, Cell: func(int, int) string { return "x" }, Select: func(int) {}},
	}
	first := accScene(t, base, image.Pt(900, 600))
	same := accScene(t, base, image.Pt(900, 600))
	mustErrLogIf(t, first.Structure != same.Structure || first.State != same.State, "identical scenes produced different fingerprints")
	resized := accScene(t, base, image.Pt(800, 600))
	mustErrLogIf(t, resized.Structure != first.Structure, "resize changed the structure fingerprint")
	mustErrLogIf(t, resized.State == first.State, "resize left the state fingerprint unchanged")
	base.Buttons[0].Disabled = true
	changed := accScene(t, base, image.Pt(900, 600))
	mustErrLogIf(t, changed.Structure != first.Structure, "disabling a button changed the structure fingerprint")
	mustErrLogIf(t, changed.State == first.State, "disabling a button left the state fingerprint unchanged")
}

func TestAccIDStable(t *testing.T) {
	mustErrLogIf(t, accID("pin", -1) != accID("pin", -1) || accID("pin", -1) == accID("pin", 2) || accID("pin", -1) == accID("pin", 0), "accID not stable or not row-sensitive")
	mustErrLogIf(t, accID("a", -1) == accID("b", -1), "distinct keys collided")
}

func TestAccSnapshotListRows(t *testing.T) {
	titles := []string{"Phone", "Simulator"}
	view := View{Title: "Devices", Table: Table{
		Key: "devices", Columns: []Column{{Title: "Devices"}}, Count: 2,
		Cell:     func(row, _ int) string { return titles[row] },
		Subtitle: func(row int) string { return []string{"iPhone · Wi-Fi", ""}[row] },
		Trailing: func(row int) string { return []string{"Ready", "Shut down"}[row] },
		Select:   func(int) {},
	}}
	snap := accScene(t, view, image.Pt(800, 600))
	phone, sim := accFind(t, snap, "table", 0), accFind(t, snap, "table", 1)
	if phone.Name != "Phone, iPhone · Wi-Fi, Ready" || sim.Name != "Simulator, Shut down" {
		t.Fatalf("names %q, %q", phone.Name, sim.Name)
	}
	if phone.Box.Dy() != listRowHeight || sim.Box.Min.Y != phone.Box.Max.Y {
		t.Fatalf("row boxes %v, %v", phone.Box, sim.Box)
	}
}

func TestAppMenuBridgeStateSyncAndStaleRejection(t *testing.T) {
	var st appMenuBridgeState
	groups := []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}}}}
	allowed := screenAppMenu{
		pane:   nativeframe.PaneView{Key: "p1", Level: 1, AppMenu: groups},
		state:  winmenu.State{HasController: true},
		action: func(int, string) {},
	}
	rebuilt, enabledChanged, key, synced, enabled := st.syncPlan(allowed)
	mustErrIf(t, !rebuilt || enabledChanged || key != "p1" || !enabled || len(synced) != 1, "initial sync unexpected")
	rebuilt, enabledChanged, _, _, _ = st.syncPlan(allowed)
	mustErrIf(t, rebuilt || enabledChanged, "identical sync triggered rebuild")

	mustErrIf(t, st.record(appMenuSelection{paneKey: "other", actionID: "save"}), "wrong pane accepted")
	mustErrIf(t, st.record(appMenuSelection{paneKey: "p1", actionID: "missing"}), "unknown action accepted")
	mustErrIf(t, !st.record(appMenuSelection{paneKey: "p1", actionID: "save"}), "valid action rejected")
	mustErrIf(t, st.record(appMenuSelection{paneKey: "p1", actionID: "save"}), "duplicate pending action accepted")

	sheetOpen := allowed
	sheetOpen.state.Sheet = true
	if got := st.take(sheetOpen); got != "" {
		t.Fatalf("take allowed selection under sheet: %q", got)
	}

	mustErrIf(t, !st.record(appMenuSelection{paneKey: "p1", actionID: "save"}), "re-record rejected")
	if got := st.take(allowed); got != "save" {
		t.Fatalf("take = %q, want save", got)
	}

	rebuilt, enabledChanged, _, _, enabled = st.syncPlan(sheetOpen)
	mustErrIf(t, rebuilt || !enabledChanged || enabled, "sheet did not toggle enabled without rebuild")
	mustErrIf(t, st.record(appMenuSelection{paneKey: "p1", actionID: "save"}), "disabled menu accepted selection")
	st.reset()
}

func TestLinuxInlineAppMenuBar(t *testing.T) {
	h := menuScreens(t, func(work func() func()) { work()() })
	on := true
	h.w.inlineAppMenu = &on
	h.refresh()

	rootMenu := h.node("appmenu-0").value.(Menu)
	mustErrIf(t, rootMenu.Label != "File & notes" || len(rootMenu.Items) == 0 || rootMenu.Items[0].Disabled, "root inline menu = %+v", rootMenu)

	h.w.controller.OpenRow(0, 0)
	h.refresh()
	h.node("pane1-field-body").value.(Field).Change("inline menu edit")
	detailMenu := h.node("appmenu-0").value.(Menu)
	mustErrIf(t, detailMenu.Label != "File" || len(detailMenu.Items) < 2 || detailMenu.Items[1].Disabled, "detail inline menu = %+v", detailMenu)

	snap := accScene(t, h.view, image.Pt(1120, 700))
	accMenu := accFind(t, snap, "appmenu-0", -1)
	mustErrIf(t, accMenu.Role != accMenuButtonRole || !accMenu.Enabled || accMenu.Name != "File", "inline menu acc = %+v", accMenu)

	detailMenu.Items[1].Action()
	if len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "inline menu edit" {
		t.Fatalf("inline menu saved %v", h.f.Saved)
	}

	h.w.alerts = []string{"Alert"}
	h.refresh()
	blockedMenu := h.node("appmenu-0").value.(Menu)
	mustErrIf(t, !blockedMenu.Items[0].Disabled, "inline menu stayed enabled under alert")
	h.w.alerts = nil

	h.w.controller.OpenTab(1)
	h.refresh()
	mustErrIf(t, h.has("appmenu-0"), "inline menu stayed visible on tab without AppMenu")
}
