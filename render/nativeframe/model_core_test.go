package nativeframe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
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

func startIn(t *testing.T, dir string) (*framefixture.Fixture, *Controller, *recorder) {
	t.Helper()
	f := framefixture.New(t)
	surface := &recorder{}
	c := NewController(testRenderer, appOf(f), surface, inline)
	c.Start(dir)
	if !f.Started || !c.Started() || c.Depth() != 1 || len(surface.alerts) != 0 {
		t.Fatalf("start: started %v, depth %d, alerts %v", f.Started, c.Depth(), surface.alerts)
	}
	return f, c, surface
}

func started(t *testing.T) (*framefixture.Fixture, *Controller, *recorder) {
	t.Helper()
	return startIn(t, t.TempDir())
}

func form(t *testing.T, c *Controller) *FormView {
	t.Helper()
	pane := c.Frame(false).Panes[0]
	mustErrIf(t, pane.Form == nil, "no form on top: %+v", pane)
	return pane.Form
}

func field(view *FormView, key string) FieldView {
	for _, f := range view.Fields {
		if f.Key == key {
			return f
		}
	}
	return FieldView{}
}

func TestMapScreenCommandBar(t *testing.T) {
	pane := testRenderer.MapScreen(nativeui.Screen{Title: "Note", Actions: []nativeui.Action{
		{ID: "share", Label: "Share", Icon: nativeui.IconShare},
		{ID: "save", Label: "Done", Primary: true},
		{ID: "copy", Label: "Copy"},
		{ID: "second", Label: "Second primary", Primary: true},
	}})
	mustErrLogIf(t, len(pane.Commands) != 1 || pane.Commands[0].Icon != nativeui.IconShare || pane.Commands[0].Label != "Share", "icon commands: %+v", pane.Commands)
	if pane.Primary == nil || pane.Primary.ID != "save" || pane.Default() != "save" {
		t.Errorf("primary: %+v, default %q", pane.Primary, pane.Default())
	}
	mustErrLogIf(t, len(pane.More) != 2 || pane.More[0].ID != "copy" || pane.More[1].ID != "second" || pane.More[1].Primary, "more menu: %+v", pane.More)
	withIcon := testRenderer.MapScreen(nativeui.Screen{Title: "List", Actions: []nativeui.Action{{ID: "new", Label: "New", Icon: nativeui.IconCompose, Primary: true}}})
	mustErrLogIf(t, withIcon.Primary != nil || withIcon.Default() != "new" || len(withIcon.More) != 0, "primary icon action: %+v", withIcon)
}

func TestMenusMapOnlyOnAnAvailablePane(t *testing.T) {
	f := framefixture.New(t)
	menu := []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}}}
	f.AppMenu = func(nativeui.Screen) []nativeui.MenuGroup { return menu }
	f.NotificationAreaMenu = func(nativeui.Screen) []nativeui.MenuEntry { return menu[0].Entries }
	c := NewController(testRenderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	pane := c.Frame(false).Panes[0]
	mustErrIf(t, !reflect.DeepEqual(pane.AppMenu, menu) || !slices.Equal(pane.NotificationAreaMenu, menu[0].Entries),
		"mapped menus = %+v and %+v", pane.AppMenu, pane.NotificationAreaMenu)
	c.at(0).screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityFiles}}
	if pane := c.Frame(false).Panes[0]; len(pane.AppMenu) != 0 || len(pane.NotificationAreaMenu) != 0 || pane.Text == "" {
		t.Fatalf("unavailable pane exposed a menu: %+v", pane)
	}
}

func TestMapScreenListAndText(t *testing.T) {
	pane := testRenderer.MapScreen(nativeui.Screen{Title: "Notes", Prompt: "On this device", LargeTitle: true, Text: "Intro", List: &nativeui.List{
		Header: "All", Footer: "2 notes", Rows: []nativeui.Row{
			{Title: "One", Subtitle: "Body", Metadata: "Pinned · work", Destination: "/1"},
			{Title: "Two", Destination: "/2", Disabled: true},
			{Title: "Three"},
		}}})
	mustErrLogIf(t, pane.Heading != "Notes" || pane.Prompt != "On this device" || !pane.LargeTitle || pane.Text != "Intro", "heading: %+v", pane)
	list := pane.List
	mustErrLogIf(t, list.Header != "All" || list.Footer != "2 notes" || list.Empty != "Nothing here yet." || list.Selected != -1, "list: %+v", list)
	want := []RowView{{Title: "One", Detail: "Body · Pinned · work", Subtitle: "Body", Metadata: "Pinned · work", Enabled: true}, {Title: "Two"}, {Title: "Three"}}
	for i, row := range want {
		if list.Rows[i] != row {
			t.Errorf("row %d: %+v, want %+v", i, list.Rows[i], row)
		}
	}
	if empty := testRenderer.MapScreen(nativeui.Screen{Title: "E", List: &nativeui.List{Empty: "No notes yet."}}); empty.List.Empty != "No notes yet." {
		t.Errorf("empty text: %q", empty.List.Empty)
	}
}

func TestMapFormFields(t *testing.T) {
	document := mapForm(nativeui.Form{Style: "document", Fields: []nativeui.Field{
		{Key: "title", Label: "Title", Kind: "text", Style: "title", Required: true},
		{Key: "body", Label: "Note", Kind: "multiline"},
		{Key: "tag", Label: "Tag", Kind: "select", Style: "detail", Options: []nativeui.Option{{Value: "", Label: "None"}, {Value: "a", Label: "A", Disabled: true}}},
		{Key: "odd", Label: "Odd", Kind: "color", Style: "detail"},
	}})
	mustErrLogIf(t, !document.Document || document.DetailsTitle != "Details", "document: %+v", document)
	if f := field(document, "title"); !f.Title || f.Detail || !f.Required {
		t.Errorf("title field: %+v", f)
	}
	if f := field(document, "tag"); !f.Detail || len(f.Options) != 2 || !f.Options[1].Disabled {
		t.Errorf("detail select: %+v", f)
	}
	if f := field(document, "odd"); f.Kind != "text" {
		t.Errorf("an unknown kind should edit as text: %+v", f)
	}
	plain := mapForm(nativeui.Form{Fields: []nativeui.Field{{Key: "name", Label: "Name", Kind: "text", Style: "title"}}})
	mustErrLogIf(t, plain.Document || field(plain, "name").Title, "styles apply only to document forms: %+v", plain)
}

func TestFormStatusAndLeaveWords(t *testing.T) {
	draft := &nativeui.Draft{Key: "k", Changed: "Draft kept", Restored: "Draft restored"}
	form := nativeui.Form{Status: "Saved", Draft: draft}
	cases := []struct {
		editor  *nativeui.EditorState
		changed bool
		message string
		want    string
	}{
		{nil, false, "", "Saved"},
		{nil, true, "", "Draft kept"},
		{&nativeui.EditorState{Dirty: true, Restored: true, DraftStored: true}, false, "", "Draft restored"},
		{&nativeui.EditorState{Dirty: true, DraftStored: false}, false, "", "Draft recovery is unavailable. Save before leaving."},
		{&nativeui.EditorState{Message: "Saving failed"}, false, "", "Saving failed"},
		{nil, true, "Check the title", "Check the title"},
	}
	for i, test := range cases {
		if got := formStatus(form, test.editor, test.changed, test.message); got != test.want {
			t.Errorf("case %d: %q, want %q", i, got, test.want)
		}
	}
	if got := formStatus(nativeui.Form{Status: "Plain"}, nil, true, ""); got != "Plain" {
		t.Errorf("a form without a draft has no draft state: %q", got)
	}
	words := leavePrompt(&nativeui.Form{Draft: &nativeui.Draft{Key: "k", KeepDraft: "Save draft", Title: "Leave?"}})
	mustErrLogIf(t, words.KeepDraft != "Save draft" || words.Title != "Leave?" || words.KeepEditing != "Keep Editing" || words.Discard != "Discard Changes", "draft words: %+v", words)
	if words := leavePrompt(&nativeui.Form{}); words.KeepDraft != "" || words.Discard == "" {
		t.Errorf("a form without a draft cannot keep one: %+v", words)
	}
}

func TestFrameTabsAndPanes(t *testing.T) {
	_, c, _ := started(t)
	narrow := c.Frame(false)
	mustErrIf(t, narrow.Title != "Notes" || len(narrow.Tabs) != 3 || narrow.ActiveTab != 0 || narrow.Tabs[1].Icon != nativeui.IconSettings, "tabs: %+v", narrow)
	mustErrIf(t, len(narrow.Panes) != 1 || narrow.Placeholder != "" || narrow.Panes[0].CanGoBack, "narrow root: %+v", narrow)
	wide := c.Frame(true)
	mustErrIf(t, len(wide.Panes) != 1 || wide.Placeholder == "", "wide root should show the list beside a placeholder: %+v", wide)
	c.OpenRow(0, 1)
	wide = c.Frame(true)
	if c.Depth() != 2 || len(wide.Panes) != 2 || wide.Panes[0].List.Selected != 1 || wide.Panes[1].Form == nil || wide.Panes[1].CanGoBack {
		t.Fatalf("master-detail: depth %d, %+v", c.Depth(), wide)
	}
	if f := wide.Panes[1].Form; !f.Document || field(f, "title").Value != "Trip" || f.Status != "Saved on this device" {
		t.Errorf("detail form: %+v", f)
	}
	narrow = c.Frame(false)
	mustErrIf(t, len(narrow.Panes) != 1 || !narrow.Panes[0].CanGoBack || narrow.Panes[0].Form == nil, "narrow detail: %+v", narrow)
	c.OpenRow(0, 0)
	if c.Depth() != 2 || field(form(t, c), "title").Value != "Groceries" {
		t.Fatalf("second row: depth %d", c.Depth())
	}
	c.OpenRow(0, 2)
	c.OpenRow(0, 9)
	if c.Depth() != 2 {
		t.Fatalf("disabled row opened: depth %d", c.Depth())
	}
	c.Back()
	if c.Depth() != 1 || c.Frame(true).Placeholder == "" {
		t.Fatalf("back: depth %d", c.Depth())
	}
	c.Back()
	mustErrIf(t, c.Depth() != 1, "back past the root")
	c.OpenTab(1)
	frame := c.Frame(true)
	mustErrIf(t, c.Depth() != 1 || frame.ActiveTab != 1 || frame.Panes[0].Heading != "Settings" || frame.Placeholder != "", "settings tab: %+v", frame)
}

func TestEditsCheckpointAfterTypingStops(t *testing.T) {
	_, c, surface := started(t)
	c.OpenRow(0, 1)
	c.Edit(1, "title", "Trip to")
	c.Edit(1, "title", "Trip to Porto")
	if surface.pending() != 1 || surface.timers[len(surface.timers)-1].delay != CheckpointDelay {
		t.Fatalf("checkpoints: %d pending", surface.pending())
	}
	s := c.stack[1]
	if !s.changed || s.revision != 2 || form(t, c).Status != "Unsaved changes, draft kept" {
		t.Fatalf("before the checkpoint: changed %v, revision %d, status %q", s.changed, s.revision, form(t, c).Status)
	}
	c.Edit(1, "title", "Trip to Porto")
	c.Edit(1, "missing", "x")
	mustErrIf(t, s.revision != 2, "a non-edit raised the revision to %d", s.revision)
	surface.fire()
	mustErrIf(t, s.changed || s.editor == nil || !s.editor.Dirty || !s.editor.DraftStored || s.editor.Values["title"] != "Trip to Porto",
		"after the checkpoint: changed %v, editor %+v", s.changed, s.editor)
	if got := field(form(t, c), "title").Value; got != "Trip to Porto" {
		t.Errorf("the form shows %q", got)
	}
}

func TestSaveFollowsResultAndRefreshesTheList(t *testing.T) {
	f, c, _ := started(t)
	c.OpenRow(0, 1)
	c.Edit(1, "title", "Trip to Porto")
	c.Edit(1, "pinned", "true")
	c.Action(1, "save")
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["title"] != "Trip to Porto" || f.Saved[0]["pinned"] != "true" || f.Saved[0]["tag"] != "work", "save got values %v", f.Saved)
	frame := c.Frame(false)
	if c.Depth() != 1 || frame.Status != "Note saved" {
		t.Fatalf("after save: depth %d, status %q", c.Depth(), frame.Status)
	}
	if got := frame.Panes[0].List.Rows[1].Title; got != "Trip to Porto" {
		t.Errorf("the list was not read again after the pop: %q", got)
	}
}

func TestEditKeepsADisabledFieldsValue(t *testing.T) {
	_, c, _ := started(t)
	c.OpenRow(0, 0)
	c.stack[1].screen.Form.Fields[0].Disabled = true
	c.Edit(1, "title", "Changed")
	if got := c.stack[1].values["title"]; got != "Groceries" {
		t.Fatalf("a disabled field took the edit: %q", got)
	}
	c.Edit(1, "body", "Changed")
	if got := c.stack[1].values["body"]; got != "Changed" {
		t.Fatalf("an enabled field lost the edit: %q", got)
	}
}

func TestEditRefusesADisabledOption(t *testing.T) {
	_, c, r := started(t)
	c.OpenRow(0, 0)
	tag := &c.stack[1].screen.Form.Fields[3]
	mustErrIf(t, tag.Key != "tag", "field 3 is %q", tag.Key)
	tag.Options = append(tag.Options, nativeui.Option{Value: "old", Label: "Old", Disabled: true})
	c.stack[1].values["tag"] = "old"
	c.Edit(1, "tag", "")
	if got := c.stack[1].values["tag"]; got != "" {
		t.Fatalf("an enabled option was refused: %q", got)
	}
	before := r.changes
	c.Edit(1, "tag", "old")
	if got := c.stack[1].values["tag"]; got != "" {
		t.Fatalf("a disabled option was taken: %q", got)
	}
	mustErrLogIf(t, r.changes == before, "a refused option did not ask the window to draw again")
}

func TestFirstNoteStaysOpenWhenWide(t *testing.T) {
	f := framefixture.New(t)
	f.Notes, f.Order, f.NoArchived = map[string]string{}, nil, true
	c := NewController(testRenderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	if frame := c.Frame(true); len(frame.Panes) != 1 || frame.Placeholder != "" {
		t.Fatalf("an empty list split the window: %+v", frame)
	}
	c.Action(0, "new")
	c.Edit(1, "title", "Packing list")
	c.Action(1, "save")
	frame := c.Frame(true)
	if len(f.Saved) != 1 || len(frame.Panes) != 2 || c.stack[1].screen.Route != "/notes/10" {
		t.Fatalf("the first saved note closed: depth %d, panes %d", c.Depth(), len(frame.Panes))
	}
	if frame.Panes[0].List.Selected != 0 || field(frame.Panes[1].Form, "title").Value != "Packing list" {
		t.Fatalf("the saved note is not open and selected: %+v", frame.Panes[0].List)
	}
}

func TestNewNoteStaysOpenAndSelectedWhenWide(t *testing.T) {
	f, c, _ := started(t)
	c.Frame(true)
	c.Action(0, "new")
	if c.Depth() != 2 || c.stack[1].screen.Route != "/notes/new" {
		t.Fatalf("new note: depth %d", c.Depth())
	}
	c.Edit(1, "title", "Packing list")
	c.Action(1, "save")
	frame := c.Frame(true)
	if len(f.Saved) != 1 || c.Depth() != 2 || c.stack[1].screen.Route != "/notes/10" {
		t.Fatalf("saved new note: depth %d, route %q", c.Depth(), c.stack[len(c.stack)-1].screen.Route)
	}
	if frame.Panes[0].List.Selected != 2 || frame.Panes[0].List.Rows[2].Title != "Packing list" || field(frame.Panes[1].Form, "title").Value != "Packing list" {
		t.Fatalf("the saved note is not open and selected: %+v", frame.Panes[0].List)
	}
	mustErrLogIf(t, frame.Status != "Note saved", "status %q", frame.Status)
}

func TestValidationErrorsShowBesideFields(t *testing.T) {
	f, c, surface := started(t)
	c.Action(0, "new")
	c.Action(1, "save")
	view := form(t, c)
	if len(f.Saved) != 0 || c.Depth() != 2 || field(view, "title").Error == "" || view.Status == "" || len(surface.alerts) != 0 {
		t.Fatalf("validation: depth %d, field %+v, status %q, alerts %v", c.Depth(), field(view, "title"), view.Status, surface.alerts)
	}
	message := view.Status
	c.Edit(1, "title", "x")
	c.Action(1, "save")
	if view := form(t, c); field(view, "title").Error != "Use at least two characters." || view.Status != "Check the highlighted field." {
		t.Fatalf("action validation: %+v, status %q", field(view, "title"), view.Status)
	}
	c.Edit(1, "title", "Fixed")
	surface.fire()
	if view := form(t, c); view.Status == message || view.Status == "Check the highlighted field." {
		t.Errorf("typing should clear the message: %q", view.Status)
	}
}

func TestLeavePromptChoices(t *testing.T) {
	_, c, surface := started(t)
	c.OpenRow(0, 1)
	c.Edit(1, "body", "a new line")
	surface.answer = ""
	c.OpenRow(0, 0)
	if len(surface.prompts) != 1 || c.Depth() != 2 || c.stack[1].values["body"] != "a new line" {
		t.Fatalf("keep editing: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}
	words := surface.prompts[0]
	mustErrLogIf(t, words.Title != "Keep this draft?" || words.KeepDraft != "Keep Draft" || words.KeepEditing != "Keep Editing" || words.Discard != "Discard",
		"prompt words: %+v", words)
	surface.answer = "keep"
	c.OpenRow(0, 0)
	if c.Depth() != 2 || field(form(t, c), "title").Value != "Groceries" {
		t.Fatalf("keep draft: depth %d", c.Depth())
	}
	c.OpenRow(0, 1)
	restored := form(t, c)
	if field(restored, "body").Value != "a new line" || restored.Status != "Draft restored" || !c.stack[1].dirty() {
		t.Fatalf("restored draft: body %q, status %q", field(restored, "body").Value, restored.Status)
	}
	surface.answer = "discard"
	c.OpenRow(0, 0)
	c.OpenRow(0, 1)
	if got := field(form(t, c), "body").Value; got != "first\nsecond" {
		t.Fatalf("after discard the body is %q", got)
	}
	mustErrLogIf(t, len(surface.prompts) != 3, "prompts: %d", len(surface.prompts))
	c.Edit(1, "title", "Trip!")
	surface.answer = ""
	c.Back()
	c.OpenTab(1)
	if c.Depth() != 2 || len(surface.prompts) != 5 {
		t.Fatalf("back and tab: depth %d, prompts %d", c.Depth(), len(surface.prompts))
	}
}

func TestFormWithoutDraftOffersKeepEditingAndDiscard(t *testing.T) {
	_, c, surface := started(t)
	c.OpenTab(1)
	c.Action(0, "rename")
	c.Edit(1, "name", "Laptop")
	surface.answer = "discard"
	c.Back()
	if len(surface.prompts) != 1 || surface.prompts[0].KeepDraft != "" || c.Depth() != 1 {
		t.Fatalf("prompt %+v, depth %d", surface.prompts, c.Depth())
	}
}

func TestQuitWithDraftThenRelaunchRestoresIt(t *testing.T) {
	dir := t.TempDir()
	f, c, surface := startIn(t, dir)
	c.OpenRow(0, 0)
	c.Edit(1, "title", "Groceries for Sunday")
	surface.answer = "keep"
	closed := false
	c.Close(func() { closed = true })
	if !closed || len(surface.prompts) != 1 {
		t.Fatalf("close: closed %v, prompts %d", closed, len(surface.prompts))
	}
	if err := c.Shutdown(); err != nil || !f.Stopped {
		t.Fatalf("shutdown: %v", err)
	}
	_, again, _ := startIn(t, dir)
	again.OpenRow(0, 0)
	view := form(t, again)
	if field(view, "title").Value != "Groceries for Sunday" || view.Status != "Draft restored" {
		t.Fatalf("relaunch: title %q, status %q", field(view, "title").Value, view.Status)
	}
	_, clean, cleanSurface := started(t)
	closed = false
	clean.Close(func() { closed = true })
	if !closed || len(cleanSurface.prompts) != 0 {
		t.Fatalf("clean close: closed %v, prompts %d", closed, len(cleanSurface.prompts))
	}
}

type queue struct{ work []func() func() }

func (q *queue) run(work func() func()) { q.work = append(q.work, work) }

func (q *queue) step(t *testing.T) {
	t.Helper()
	mustErrIf(t, len(q.work) == 0, "nothing queued")
	work := q.work[0]
	q.work = q.work[1:]
	work()()
}

func (q *queue) drain(t *testing.T) {
	for len(q.work) > 0 {
		q.step(t)
	}
}

func queued(t *testing.T) (*framefixture.Fixture, *Controller, *recorder, *queue) {
	t.Helper()
	f := framefixture.New(t)
	surface := &recorder{}
	q := &queue{}
	c := NewController(testRenderer, appOf(f), surface, q.run)
	c.Start(t.TempDir())
	q.drain(t)
	mustErrIf(t, c.Depth() != 1, "did not start")
	return f, c, surface, q
}

func TestCompleteAsksAgainWhenTypingMovesTheBuffer(t *testing.T) {
	f, c, surface, q := queued(t)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Edit(1, "title", "Trip one")
	c.Action(1, "save")
	q.step(t)
	c.Edit(1, "title", "Trip two")
	q.step(t)
	c.Edit(1, "title", "Trip three")
	q.drain(t)
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["title"] != "Trip one", "saved %v", f.Saved)
	view := form(t, c)
	if c.Depth() != 2 || field(view, "title").Value != "Trip three" || !strings.Contains(view.Status, "could not be confirmed") {
		t.Fatalf("depth %d, title %q, status %q", c.Depth(), field(view, "title").Value, view.Status)
	}
	mustErrLogIf(t, len(surface.alerts) != 0, "alerts %v", surface.alerts)
	f2, c2, _, q2 := queued(t)
	c2.OpenRow(0, 0)
	q2.drain(t)
	c2.Edit(1, "title", "Shopping")
	c2.Action(1, "save")
	q2.step(t)
	c2.Edit(1, "title", "Shopping list")
	q2.drain(t)
	if len(f2.Saved) != 1 || c2.Depth() != 2 || field(form(t, c2), "title").Value != "Shopping list" || !c2.stack[1].dirty() {
		t.Fatalf("newer typing after a save: depth %d, saved %v", c2.Depth(), f2.Saved)
	}
}

func TestTypingDuringLeaveKeepsTheForm(t *testing.T) {
	_, c, surface, q := queued(t)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Edit(1, "body", "first")
	surface.answer = "keep"
	c.OpenRow(0, 0)
	c.Edit(1, "body", "first and more")
	q.drain(t)
	if c.Depth() != 2 || c.stack[1].row != 1 || c.stack[1].values["body"] != "first and more" || !c.stack[1].dirty() || len(surface.prompts) != 0 {
		t.Fatalf("depth %d, row %d, body %q, prompts %d", c.Depth(), c.stack[1].row, c.stack[1].values["body"], len(surface.prompts))
	}
	_, c2, surface2, q2 := queued(t)
	c2.OpenRow(0, 1)
	q2.drain(t)
	c2.Edit(1, "body", "second")
	surface2.answer = "keep"
	c2.OpenRow(0, 0)
	q2.step(t)
	c2.Edit(1, "body", "second and more")
	q2.drain(t)
	if c2.Depth() != 2 || c2.stack[1].row != 1 || c2.stack[1].values["body"] != "second and more" || !c2.stack[1].dirty() || len(surface2.prompts) != 1 {
		t.Fatalf("depth %d, row %d, body %q, prompts %d", c2.Depth(), c2.stack[1].row, c2.stack[1].values["body"], len(surface2.prompts))
	}
	if status := form(t, c2).Status; !strings.Contains(status, "kept typing") {
		t.Errorf("status %q", status)
	}
}

func TestPopBesideAFormAsksFirst(t *testing.T) {
	_, c, surface := started(t)
	c.Frame(true)
	c.OpenTab(1)
	c.Action(0, "archive")
	c.OpenRow(1, 0)
	if c.Depth() != 3 || !c.stack[2].isForm() {
		t.Fatalf("setup: depth %d", c.Depth())
	}
	c.Edit(2, "body", "unsaved")
	surface.answer = ""
	c.Action(1, "done")
	if len(surface.prompts) != 1 || c.Depth() != 3 || c.stack[2].values["body"] != "unsaved" {
		t.Fatalf("keep editing: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}
	surface.answer = "discard"
	c.Action(1, "done")
	if len(surface.prompts) != 2 || c.Depth() != 1 || c.stack[0].screen.Route != "/settings" {
		t.Fatalf("discard: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}
}

func TestRowsFollowTheirItemsWhenTheListReorders(t *testing.T) {
	_, c, _, q := queued(t)
	c.Frame(true)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Action(1, "top")
	c.OpenRow(0, 0)
	q.drain(t)
	if c.Depth() != 2 || c.stack[1].screen.Route != "/notes/1" || c.stack[1].row != 1 {
		t.Fatalf("queued click: route %q, row %d", c.stack[1].screen.Route, c.stack[1].row)
	}
	_, c2, _ := started(t)
	c2.Frame(true)
	c2.OpenRow(0, 1)
	c2.Action(1, "top")
	if c2.stack[1].screen.Route != "/notes/2" || c2.stack[1].row != 0 || c2.Frame(true).Panes[0].List.Selected != 0 {
		t.Fatalf("after reorder: route %q, row %d", c2.stack[1].screen.Route, c2.stack[1].row)
	}
}

func TestKeepEditingDropsTheQueuedOpen(t *testing.T) {
	_, c, surface, q := queued(t)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Edit(1, "body", "unsaved")
	surface.answer = ""
	c.OpenRow(0, 0)
	c.OpenTab(1)
	q.drain(t)
	surface.answer = "discard"
	c.Action(1, "copy")
	q.drain(t)
	if c.stack[0].screen.Route != "/" || c.Depth() != 2 || c.stack[1].screen.Route != "/notes/2" {
		t.Fatalf("route %q, depth %d", c.stack[0].screen.Route, c.Depth())
	}
}

func TestBusyKeepsTheLatestOpen(t *testing.T) {
	_, c, _, q := queued(t)
	c.OpenRow(0, 0)
	mustErrIf(t, !c.Busy(), "not busy while opening")
	c.OpenRow(0, 1)
	c.OpenTab(1)
	q.drain(t)
	frame := c.Frame(true)
	if c.Depth() != 1 || frame.ActiveTab != 1 || frame.Panes[0].Heading != "Settings" {
		t.Fatalf("latest open: depth %d, %+v", c.Depth(), frame.Panes[0].Heading)
	}
	_, c, _, q = queued(t)
	c.OpenRow(0, 0)
	c.OpenRow(0, 1)
	q.drain(t)
	if c.Depth() != 2 || field(form(t, c), "title").Value != "Trip" {
		t.Fatalf("pending row: depth %d", c.Depth())
	}
	c.Action(1, "copy")
	c.Action(1, "save")
	q.drain(t)
	if c.Frame(false).Status != "Copied" {
		t.Errorf("status %q", c.Frame(false).Status)
	}
}

func TestActionsFollowResults(t *testing.T) {
	_, c, surface := started(t)
	c.Action(0, "share")
	if status := c.Frame(false).Status; !strings.Contains(status, "Sharing is not available") || c.Depth() != 1 {
		t.Errorf("unsupported share: %q", status)
	}
	c.Action(0, "about")
	if c.Depth() != 1 || len(surface.alerts) != 1 || !strings.Contains(surface.alerts[0], "camera") {
		t.Fatalf("a screen needing the camera: depth %d, alerts %v", c.Depth(), surface.alerts)
	}
	c.Action(0, "broken")
	mustErrIf(t, len(surface.alerts) != 2 || surface.alerts[1] != "Could not do that." || c.Busy(), "action error: %v", surface.alerts)
	c.Action(0, "undeclared")
	mustErrIf(t, len(surface.alerts) != 2, "an undeclared action ran: %v", surface.alerts)
	c.Action(0, "new")
	if frame := c.Frame(true); c.Depth() != 2 || c.Busy() || frame.Status != "" {
		t.Fatalf("after new: depth %d, busy %v, status %q", c.Depth(), c.Busy(), frame.Status)
	}
}

func TestShutdownWaitsForScheduledCalls(t *testing.T) {
	f := framefixture.New(t)
	work := make(chan func() func(), 16)
	c := NewController(testRenderer, appOf(f), &recorder{}, func(w func() func()) { work <- w })
	step := func() { (<-work)()() }
	c.Start(t.TempDir())
	step()
	step()
	step()
	c.OpenRow(0, 1)
	step()
	c.Edit(1, "title", "Trip saved late")
	c.Action(1, "save")
	done := make(chan error)
	go func() { done <- c.Shutdown() }()
	select {
	case <-done:
		t.Fatal("Shutdown returned before the scheduled save ran")
	case <-time.After(50 * time.Millisecond):
	}
	(<-work)()
	if err := <-done; err != nil || len(f.Saved) != 1 || !f.Stopped {
		t.Fatalf("shutdown: %v, saved %d, stopped %v", err, len(f.Saved), f.Stopped)
	}
}

func TestShutdownDrainsCommandsAfterPanic(t *testing.T) {
	var commands []string
	app := App{
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			commands = append(commands, cmd.Kind)
			if cmd.Kind == "first" {
				panic("backend failure")
			}
			return `{"version":1}`, nil
		},
		Stop: func() error {
			commands = append(commands, "stop")
			return nil
		},
	}
	var queued []func() func()
	c := NewController(testRenderer, app, &recorder{}, func(work func() func()) { queued = append(queued, work) })
	c.appStarted = true
	type outcome struct {
		kind string
		err  error
	}
	results := make(chan outcome, 3)
	for _, kind := range []string{"first", "second", "third"} {
		c.command(nativeui.Command{Kind: kind}, func(_ nativeui.Reply, err error) { results <- outcome{kind, err} })
	}
	for _, work := range slices.Backward(queued) {
		go func() { work()() }()
	}
	done := make(chan error, 1)
	go func() { done <- c.Shutdown() }()
	select {
	case err := <-done:
		if err != nil || !slices.Equal(commands, []string{"first", "second", "third", "stop"}) {
			t.Fatalf("shutdown = %v, command order = %v", err, commands)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown did not drain commands queued after a panic")
	}
	seen := map[string]bool{}
	for range queued {
		select {
		case result := <-results:
			if seen[result.kind] || (result.err != nil) != (result.kind == "first") {
				t.Fatalf("unexpected completion: %+v", result)
			}
			if result.err != nil && strings.Contains(result.err.Error(), "backend failure") {
				t.Fatal("panic details reached renderer")
			}
			seen[result.kind] = true
		case <-time.After(3 * time.Second):
			t.Fatal("missing command completion")
		}
	}
}

func TestStartFailure(t *testing.T) {
	f := framefixture.New(t)
	app := appOf(f)
	app.Start = func(string) error { return errStart }
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	frame := c.Frame(true)
	if c.Started() || len(surface.alerts) != 1 || !strings.Contains(frame.Panes[0].Text, "disk full") {
		t.Fatalf("start failure: %+v %v", frame, surface.alerts)
	}
	if err := c.Shutdown(); err != nil || f.Stopped {
		t.Fatalf("Stop ran after a failed Start: %v", err)
	}
}

func TestBadReplies(t *testing.T) {
	for _, reply := range []string{"{", `{"version":2}`} {
		app := App{Command: func(string) (string, error) { return reply, nil }}
		if _, err := call(app, nativeui.Command{Kind: "open"}); err == nil {
			t.Errorf("accepted reply %s", reply)
		}
	}
	if err := (App{}).Validate(); err == nil {
		t.Error("an App without functions validated")
	}
}

func TestHelloNamesTheRenderer(t *testing.T) {
	var hello *nativeui.Hello
	app := App{Command: func(payload string) (string, error) {
		if strings.Contains(payload, `"kind":"hello"`) {
			hello = &nativeui.Hello{}
			mustErrLogIf(t, !strings.Contains(payload, `"renderer":"win32"`), "hello: %s", payload)
		}
		return `{"version":1,"error":{"code":"protocol","message":"no"}}`, nil
	}, Start: func(string) error { return nil }, Root: func() string { return "/" }}
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	if hello == nil || c.Started() || !slices.ContainsFunc(surface.alerts, func(a string) bool { return strings.Contains(a, "no") }) {
		t.Fatalf("hello %v, alerts %v", hello, surface.alerts)
	}
}

var testRenderer = Renderer{Name: "win32", Label: "test", Capabilities: map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
	nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	nativeui.CapabilitySheets:       nativeui.SupportAvailable,
	nativeui.CapabilityLive:         nativeui.SupportAvailable,
}}

func appOf(f *framefixture.Fixture) App {
	return App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
}

func TestHelloDowngradesUnknownOptionalCapabilities(t *testing.T) {
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "OK"}, nil
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(t, err)
	r := testRenderer
	r.Capabilities = maps.Clone(testRenderer.Capabilities)
	optional := []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText, nativeui.CapabilitySecondaryWindows}
	for _, cap := range optional {
		r.Capabilities[cap] = nativeui.SupportAvailable
	}
	var helloCount int
	app := App{
		Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
				helloCount++
				for _, cap := range optional {
					if _, present := cmd.Hello.Capabilities[cap]; present {
						raw, _ := json.Marshal(nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)},
						})
						return string(raw), nil
					}
				}
			}
			mustErrLogIf(t, cmd.Kind == "disconnect", "single-window runtime received disconnect")
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	surface := &recorder{}
	c := NewController(r, app, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 || helloCount != len(optional)+1 {
		t.Fatalf("started=%v alerts=%v helloCount=%d", c.Started(), surface.alerts, helloCount)
	}
	for _, cap := range optional {
		if _, present := c.renderer.Capabilities[cap]; present {
			t.Errorf("controller retained downgraded capability %s", cap)
		}
	}
	mustErr(t, c.Shutdown())
}

func TestHelloDoesNotDowngradeCoreCapabilityRejection(t *testing.T) {
	var helloCount int
	app := App{
		Name: "Broken", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			helloCount++
			raw, _ := json.Marshal(nativeui.Reply{
				Version: nativeui.ProtocolVersion,
				Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "navigation/v1"`},
			})
			return string(raw), nil
		},
	}
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	if c.Started() || helloCount != 1 || len(surface.alerts) != 1 {
		t.Fatalf("started=%v helloCount=%d alerts=%v", c.Started(), helloCount, surface.alerts)
	}
}

type recorder struct {
	changes int
	alerts  []string
	prompts []LeavePrompt
	answer  string
	timers  []*fakeTimer
	// presented are the presentations shown; choose answers each one,
	// or cancels with "" when nil.
	// asking runs while a leave prompt is open, as window messages do
	// in its modal loop.
	asking    func()
	presented []PresentView
	choose    func(PresentView) (string, []string)
}

func (r *recorder) Present(view PresentView, answer func(string, []string)) {
	r.presented = append(r.presented, view)
	if r.choose == nil {
		answer("", nil)
		return
	}
	answer(r.choose(view))
}

type fakeTimer struct {
	delay time.Duration
	run   func()
	done  bool
}

func (r *recorder) Changed() { r.changes++ }

func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }

func (r *recorder) Ask(prompt LeavePrompt, answer func(string)) {
	r.prompts = append(r.prompts, prompt)
	if r.asking != nil {
		r.asking()
	}
	answer(r.answer)
}

func (r *recorder) After(delay time.Duration, run func()) func() {
	timer := &fakeTimer{delay: delay, run: run}
	r.timers = append(r.timers, timer)
	return func() { timer.done = true }
}

func (r *recorder) pending() int {
	n := 0
	for _, timer := range r.timers {
		if !timer.done {
			n++
		}
	}
	return n
}

func (r *recorder) fire() {
	for _, timer := range r.timers {
		if !timer.done {
			timer.done = true
			timer.run()
		}
	}
}

func inline(work func() func()) { work()() }

var errStart = errors.New("disk full")

type windowRecorder struct {
	recorder
	routes []string
}

func (r *windowRecorder) OpenWindow(route string) { r.routes = append(r.routes, route) }

func windowTestRenderer() Renderer {
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySecondaryWindows] = nativeui.SupportAvailable
	return renderer
}

type windowTestApp struct {
	App
	commands []nativeui.Command
}

func newWindowTestApp(t *testing.T) *windowTestApp {
	t.Helper()
	screens, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Editor", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Body"}}},
			Actions: []nativeui.Action{{ID: "window", Label: "Open window", WindowRoute: "/detail"}, {ID: "sheet", Label: "Open sheet"}}}, nil
	}, Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/detail"}}, nil
	}}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Details"}, nil
	}})
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(screens, nativeui.RuntimeOptions{})
	mustErr(t, err)
	a := &windowTestApp{}
	a.App = App{Name: "Windows", Root: screens.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			a.commands = append(a.commands, command)
			return runtime.CommandJSON(t.Context(), payload)
		}}
	return a
}

func TestWindowActionRoutesOnlyFromAnActivePane(t *testing.T) {
	app := newWindowTestApp(t)
	surface := &windowRecorder{}
	c := NewController(windowTestRenderer(), app.App, surface, inline)
	c.Start(t.TempDir())
	state, ok := c.State(0)
	mustErrIf(t, !ok || state.Route != "/", "root state: %+v", state)
	check := func(t *testing.T, invoke func(), wantRoutes []string) {
		t.Helper()
		surface.routes = nil
		before := len(app.commands)
		invoke()
		if !slices.Equal(surface.routes, wantRoutes) || len(app.commands) != before {
			t.Fatalf("window routes %v, want %v, Go commands %v", surface.routes, wantRoutes, app.commands[before:])
		}
	}
	t.Run("button", func(t *testing.T) {
		check(t, func() { c.Action(0, "window") }, []string{"/detail"})
	})
	t.Run("file drop", func(t *testing.T) {
		check(t, func() {
			c.action(0, "window", "", func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
				t.Fatal("window action read the file drop")
			})
		}, nil)
	})
	t.Run("behind sheet", func(t *testing.T) {
		c.Action(0, "sheet")
		mustErrIf(t, c.Frame(false).Sheet == nil, "sheet did not open")
		check(t, func() { c.Action(0, "window") }, nil)
		c.CloseSheet()
	})
	t.Run("leave prompt", func(t *testing.T) {
		c.Edit(0, "body", "Unsaved text")
		surface.asking = func() { check(t, func() { c.Action(0, "window") }, nil) }
		cancelled := 0
		c.CloseWithCancel(func() { t.Fatal("Keep Editing closed the window") }, func() { cancelled++ })
		state, ok := c.State(0)
		mustErrIf(t, len(surface.prompts) != 1 || cancelled != 1 || !ok || !state.Dirty || state.Values["body"] != "Unsaved text",
			"Keep Editing: %d prompts, %d cancellations, state %+v", len(surface.prompts), cancelled, state)
	})
}

func TestConnectReportsReadinessAfterOpen(t *testing.T) {
	for _, route := range []string{"/detail", "/missing"} {
		t.Run(route, func(t *testing.T) {
			app := newWindowTestApp(t)
			q := &queue{}
			c := NewController(windowTestRenderer(), app.App, &windowRecorder{}, q.run)
			var reported []error
			wantStarted := route == "/detail"
			c.Connect(route, func(err error) {
				reported = append(reported, err)
				if c.Busy() || c.Started() != wantStarted {
					t.Errorf("ready with busy=%t, started=%t, error %v", c.Busy(), c.Started(), err)
				}
			})
			q.step(t)
			if len(reported) != 0 || !c.Busy() {
				t.Fatalf("Connect settled before open: %v, busy=%t", reported, c.Busy())
			}
			q.drain(t)
			mustErrIf(t, len(reported) != 1, "ready calls: %v", reported)
			if wantStarted {
				state, ok := c.State(0)
				if reported[0] != nil || !ok || state.Route != route {
					t.Fatalf("Connect to %q: error %v, state %+v", route, reported[0], state)
				}
			} else if err := reported[0]; err == nil || !strings.Contains(err.Error(), "The first screen could not be shown") || c.Depth() != 0 {
				t.Fatalf("Connect to %q: error %v, depth %d", route, err, c.Depth())
			}
		})
	}
}

func TestCloseWithCancelRefusesPendingWork(t *testing.T) {
	for _, pending := range []string{"file", "service", "action"} {
		t.Run(pending, func(t *testing.T) {
			_, c, surface := started(t)
			c.busy = pending == "action"
			c.filePending = pending == "file"
			c.servicePending = pending == "service"
			cancelled := 0
			c.CloseWithCancel(func() { t.Fatal("closed while work was pending") }, func() { cancelled++ })
			if cancelled != 1 || len(surface.prompts) != 0 || c.Depth() != 1 {
				t.Fatalf("pending %s: %d cancellations, %d prompts, depth %d", pending, cancelled, len(surface.prompts), c.Depth())
			}
		})
	}
}

func TestShutdownReleasesWindowConnectionAndStopsOnlyItsApp(t *testing.T) {
	for _, test := range []struct {
		name        string
		ownsApp     bool
		multiWindow bool
		want        []string
	}{
		{name: "primary window", ownsApp: true, multiWindow: true, want: []string{"disconnect", "stop"}},
		{name: "secondary window", multiWindow: true, want: []string{"disconnect"}},
		{name: "single window", ownsApp: true, want: []string{"stop"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := newWindowTestApp(t)
			var events []string
			command := app.Command
			app.Command = func(payload string) (string, error) {
				reply, err := command(payload)
				sent := app.commands[len(app.commands)-1]
				if sent.Kind == "disconnect" {
					events = append(events, sent.Kind)
					if sent.Connection == "" || sent.Connection != app.commands[1].Connection {
						t.Errorf("disconnect connection %q, open connection %q", sent.Connection, app.commands[1].Connection)
					}
				}
				return reply, err
			}
			starts := 0
			app.Start = func(string) error { starts++; return nil }
			app.Stop = func() error { events = append(events, "stop"); return nil }
			renderer := testRenderer
			if test.multiWindow {
				renderer = windowTestRenderer()
			} else {
				renderer.Name = "gtk"
			}
			c := NewController(renderer, app.App, &windowRecorder{}, inline)
			wantStarts := 0
			if test.ownsApp {
				wantStarts = 1
				c.Start(t.TempDir())
			} else {
				c.Connect("/detail", func(err error) { mustErr(t, err) })
			}
			if !c.Started() || starts != wantStarts {
				t.Fatalf("started=%t, Start calls=%d, want %d", c.Started(), starts, wantStarts)
			}
			for range 2 {
				mustErr(t, c.Shutdown())
				mustErrIf(t, !slices.Equal(events, test.want), "Shutdown events %v, want %v", events, test.want)
			}
		})
	}
}

func TestShortcutActionUsesCurrentAvailableScreen(t *testing.T) {
	_, c, _ := started(t)
	notes := c.Frame(false).Panes[0]
	if got := c.ShortcutAction(notes, 'S', false); got != "share" {
		t.Fatalf("notes shortcut = %q", got)
	}
	c.OpenTab(2)
	rows := c.Frame(false).Panes[0]
	if got := c.ShortcutAction(notes, 'S', false); got != "" {
		t.Fatalf("shortcut from the previous screen invoked %q", got)
	}
	if got := c.ShortcutAction(rows, 'S', false); got != "count" {
		t.Fatalf("rows shortcut = %q", got)
	}
	c.serial++
	c.at(rows.Level).serial = c.serial
	if got := c.ShortcutAction(rows, 'S', false); got != "count" {
		t.Fatalf("shortcut on the refreshed pane = %q", got)
	}
	c.at(rows.Level).screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityFiles}}
	if got := c.ShortcutAction(rows, 'S', false); got != "" {
		t.Fatalf("shortcut invoked blocked action %q", got)
	}
}

func TestShortcutActionRequiresTheActivePane(t *testing.T) {
	for _, name := range []string{"asking", "behind sheet", "busy", "closed"} {
		t.Run(name, func(t *testing.T) {
			_, c, _ := started(t)
			c.OpenTab(2)
			pane := c.Frame(false).Panes[0]
			mustErrIf(t, c.ShortcutAction(pane, 'S', false) != "count" || c.ShortcutAction(pane, 'S', true) != "sheet", "plain and shifted chords must resolve to different actions")
			switch name {
			case "asking":
				c.asking = true
			case "behind sheet":
				c.Action(pane.Level, "sheet")
				sheet := c.Frame(false).Sheet
				if sheet == nil || c.ShortcutAction(sheet.Pane, 'S', false) != "done" {
					t.Fatal("the active sheet should own its shortcut")
				}
			case "busy":
				c.busy = true
			case "closed":
				c.at(pane.Level).closed = true
			}
			if got := c.ShortcutAction(pane, 'S', false); got != "" {
				t.Fatalf("blocked shortcut resolved to %q", got)
			}
		})
	}
}

func liveStarted(t *testing.T, run Runner) (*framefixture.Fixture, *Controller, *recorder) {
	t.Helper()
	f := framefixture.New(t)
	f.First = "/live"
	surface := &recorder{}
	c := NewController(testRenderer, appOf(f), surface, run)
	c.Start(t.TempDir())
	return f, c, surface
}

type background struct{ done chan func() }

func newBackground() *background { return &background{done: make(chan func(), 16)} }

func (b *background) run(work func() func()) { go func() { b.done <- work() }() }

func (b *background) settle(t *testing.T, until func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !until() {
		select {
		case done := <-b.done:
			done()
		case <-deadline:
			t.Fatal("the controller did not settle")
		}
	}
}

func (b *background) flush() {
	for {
		select {
		case done := <-b.done:
			done()
		case <-time.After(200 * time.Millisecond):
			return
		}
	}
}

func liveTitles(t *testing.T, c *Controller, wide bool) []string {
	t.Helper()
	list := c.Frame(wide).Panes[0].List
	mustErrIf(t, list == nil, "no list on view")
	return titles(list)
}

func TestLiveChangeRefreshesTheList(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	frame := c.Frame(false)
	if frame.Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("status %q, %d timers", frame.Status, surface.pending())
	}
	key := frame.Panes[0].Key
	surface.fire()
	if got := f.Watches(); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("watches %v", got)
	}
	f.SetLive("v2", "Alpha", "Beta", "Gamma")
	surface.fire()
	frame = c.Frame(false)
	if got := titles(frame.Panes[0].List); !slices.Equal(got, []string{"Alpha", "Beta", "Gamma"}) {
		t.Fatalf("rows %v", got)
	}
	if frame.Panes[0].Key != key || frame.Status != "Live updates" {
		t.Errorf("key %q, was %q; status %q", frame.Panes[0].Key, key, frame.Status)
	}
	surface.fire()
	if got := f.Watches(); !slices.Equal(got, []string{"v1", "v1", "v2"}) {
		t.Fatalf("watches %v, want the new version watched", got)
	}
}

func TestProgressUpdatesKeepPaneIdentity(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/progress"
	surface := &recorder{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	mustErrIf(t, before.Progress == nil || before.Progress.Value != 0, "initial pane = %+v", before)
	check := func(value int32) {
		t.Helper()
		pane := c.Frame(false).Panes[0]
		if pane.Key != before.Key || c.Depth() != 1 || pane.Progress == nil || pane.Progress.Value != value {
			t.Fatalf("pane = %+v, depth = %d, progress = %+v, want key %q and value %d", pane, c.Depth(), pane.Progress, before.Key, value)
		}
	}
	c.Action(0, "advance")
	check(1)
	f.SetProgress(8)
	surface.fire()
	check(8)
}

func TestProgressActionKeepsUnsubmittedFormValues(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/progress?form=yes"
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	instance := c.stack[0].instance
	c.Edit(0, "folder", "Work in progress")
	c.Action(0, "advance")
	pane := c.Frame(false).Panes[0]
	mustErrIf(t, pane.Key != before.Key || c.stack[0].instance != instance || pane.Form == nil || pane.Form.Fields[0].Value != "Work in progress" || pane.Progress == nil || pane.Progress.Value != 1,
		"pane = %+v, form = %+v, progress = %+v", pane, pane.Form, pane.Progress)
}

func TestLiveRefreshKeepsTheRowOpenBesideIt(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	c.Frame(true)
	c.OpenRow(0, 1)
	if c.Depth() != 2 || c.Frame(true).Panes[0].List.Selected != 1 {
		t.Fatalf("depth %d", c.Depth())
	}
	surface.fire()
	if c.Depth() != 2 || len(f.Watches()) != 0 || surface.pending() != 1 {
		t.Fatalf("depth %d, watches %v", c.Depth(), f.Watches())
	}
	surface.fire()
	f.SetLive("v2", "Zero", "Alpha", "Beta")
	surface.fire()
	frame := c.Frame(true)
	list := frame.Panes[0].List
	if !slices.Equal(titles(list), []string{"Zero", "Alpha", "Beta"}) || list.Selected != 2 || c.Depth() != 2 || frame.Panes[1].Heading != "Row Beta" {
		t.Fatalf("rows %v, selected %d, depth %d", titles(list), list.Selected, c.Depth())
	}
}

func TestLiveUnchangedWatchesAgain(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	instance := c.stack[0].instance
	for range 3 {
		if surface.pending() != 1 {
			t.Fatalf("%d timers, want the pause before the next watch", surface.pending())
		}
		surface.fire()
	}
	if got := f.Watches(); len(got) != 3 || c.stack[0].instance != instance {
		t.Fatalf("watches %v; list read again: %v", got, c.stack[0].instance != instance)
	}
	for _, timer := range surface.timers {
		mustErrLogIf(t, timer.delay != LivePause, "waited %v between watches", timer.delay)
	}
}

func blockingWatch(f *framefixture.Fixture) (started, cancelled chan string) {
	started, cancelled = make(chan string, 8), make(chan string, 8)
	f.Watch(func(ctx context.Context, version string) (string, error) {
		started <- version
		<-ctx.Done()
		cancelled <- version
		return version, nil
	})
	return started, cancelled
}

func receive(t *testing.T, events chan string, what string) {
	t.Helper()
	select {
	case <-events:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

func TestLiveOpeningAScreenEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, cancelled := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	c.OpenRow(0, 0)
	receive(t, cancelled, "opening a row did not end the watch")
	b.settle(t, func() bool { return !c.Busy() && c.Depth() == 2 })
	b.flush()
	if frame := c.Frame(false); frame.Status != "" || frame.Panes[0].Heading != "Row Alpha" || surface.pending() != 0 {
		t.Fatalf("status %q, heading %q, %d timers", frame.Status, frame.Panes[0].Heading, surface.pending())
	}
}

func TestLiveTypingASearchEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, cancelled := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	c.Search(0, "Al")
	receive(t, cancelled, "typing did not end the watch")
	surface.fire()
	b.settle(t, func() bool { return !c.Busy() && c.stack[0].screen.Values["q"] == "Al" })
	if got := liveTitles(t, c, false); !slices.Equal(got, []string{"Alpha"}) {
		t.Fatalf("rows %v", got)
	}
	f.Watch(nil)
	surface.fire()
	b.settle(t, func() bool { return len(f.Watches()) == 2 })
	if c.Frame(false).Status != "Live updates" {
		t.Fatalf("status %q", c.Frame(false).Status)
	}
}

func TestLiveErrorStopsAndSaysSo(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	f.Watch(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	surface.fire()
	status := c.Frame(false).Status
	if !strings.HasPrefix(status, "Live updates stopped.") || surface.pending() != 0 {
		t.Fatalf("status %q, %d timers", status, surface.pending())
	}
	f.Watch(nil)
	c.Query(0, "q", "B")
	if c.Frame(false).Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("after a search: status %q, %d timers", c.Frame(false).Status, surface.pending())
	}
}

func TestLiveNoWatchUnderASheetOrBesideAForm(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	c.Action(0, "sheet")
	if frame := c.Frame(true); frame.Sheet == nil || frame.Status != "" || surface.pending() != 0 {
		t.Fatalf("sheet %v, status %q, %d timers", frame.Sheet != nil, frame.Status, surface.pending())
	}
	c.CloseSheet()
	if c.Frame(true).Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("after the sheet: status %q, %d timers", c.Frame(true).Status, surface.pending())
	}
	surface.fire()
	watched := len(f.Watches())
	c.Action(0, "rename")
	if frame := c.Frame(true); len(frame.Panes) != 2 || frame.Panes[1].Form == nil || frame.Status != "" || surface.pending() != 0 {
		t.Fatalf("beside a form: %d panes, status %q, %d timers", len(frame.Panes), frame.Status, surface.pending())
	}
	surface.fire()
	if len(f.Watches()) != watched {
		t.Fatalf("watched beside a form: %v", f.Watches())
	}
}

func TestLiveNeedsTheCapability(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/live"
	surface := &recorder{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	delete(renderer.Capabilities, nativeui.CapabilityLive)
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	if c.Frame(false).Status != "" || surface.pending() != 0 {
		t.Fatalf("status %q, %d timers", c.Frame(false).Status, surface.pending())
	}
}

func TestLiveShutdownEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, _ := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	done := make(chan error, 1)
	go func() { done <- c.Shutdown() }()
	select {
	case err := <-done:
		if err != nil || !f.Stopped {
			t.Fatalf("shutdown: %v, stopped %v", err, f.Stopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waited for the watch")
	}
}

func TestLiveShutdownEndsAWatchThatArrivesLate(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/live"
	arrived, gate := make(chan string, 1), make(chan struct{})
	app := appOf(f)
	command := app.Command
	app.Command = func(payload string) (string, error) {
		if strings.Contains(payload, `"kind":"watch"`) {
			arrived <- "watch"
			<-gate
		}
		return command(payload)
	}
	b := newBackground()
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, b.run)
	c.Start(t.TempDir())
	b.settle(t, c.Started)
	started, _ := blockingWatch(f)
	surface.fire()
	receive(t, arrived, "no watch was sent")
	done := make(chan error, 1)
	begun := time.Now()
	go func() { done <- c.Shutdown() }()
	time.Sleep(200 * time.Millisecond)
	close(gate)
	receive(t, started, "the watch did not reach the runtime")
	select {
	case err := <-done:
		if err != nil || time.Since(begun) > 3*time.Second {
			t.Fatalf("shutdown: %v after %v", err, time.Since(begun))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waited for the late watch")
	}
}

func TestHandleDirectFastPathAndPanicRecovery(t *testing.T) {
	f := framefixture.New(t)
	app := App{
		Name:   "Direct",
		ID:     "dev.example.direct",
		Start:  f.Start,
		Stop:   f.Stop,
		Root:   f.Root,
		Handle: f.Handle,
	}
	mustErr(t, app.Validate())
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()
	mustErrIf(t, !c.Started() || c.Depth() != 1 || len(surface.alerts) != 0,
		"direct handle start failed: started=%v depth=%d alerts=%v", c.Started(), c.Depth(), surface.alerts)
	c.OpenRow(0, 1)
	mustErrIf(t, len(c.Frame(true).Panes) != 2, "detail did not open via direct Handle")
	c.Back()
	mustErrIf(t, c.Depth() != 1, "back failed via direct Handle")

	// Panic recovery must match Command's unconfirmed-outcome contract.
	panicApp := App{
		Name:  "Panic",
		ID:    "dev.example.panic",
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Root:  func() string { return "/" },
		Handle: func(context.Context, nativeui.Command) nativeui.Reply {
			panic("boom")
		},
	}
	_, err := call(panicApp, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello"})
	mustErrIf(t, err == nil || !strings.Contains(err.Error(), "stopped processing"),
		"panic in Handle did not report unconfirmed outcome: %v", err)
}

func BenchmarkFrameNavigation(b *testing.B) {
	f := framefixture.New(b)
	c := NewController(testRenderer, appOf(f), &recorder{}, inline)
	c.Start(b.TempDir())
	defer c.Shutdown()
	b.ReportAllocs()
	for b.Loop() {
		c.OpenRow(0, 1)
		if len(c.Frame(true).Panes) != 2 {
			b.Fatal("detail did not open")
		}
		c.Back()
		if c.Depth() != 1 {
			b.Fatal("did not return to list")
		}
	}
}

func BenchmarkFrameNavigationDirect(b *testing.B) {
	f := framefixture.New(b)
	app := appOf(f)
	app.Handle = f.Handle
	c := NewController(testRenderer, app, &recorder{}, inline)
	c.Start(b.TempDir())
	defer c.Shutdown()
	b.ReportAllocs()
	for b.Loop() {
		c.OpenRow(0, 1)
		if len(c.Frame(true).Panes) != 2 {
			b.Fatal("detail did not open")
		}
		c.Back()
		if c.Depth() != 1 {
			b.Fatal("did not return to list")
		}
	}
}

func BenchmarkFrameReorderable500Rows(b *testing.B) {
	const count = 500
	rows := make([]nativeui.Row, count)
	for i := range count {
		id := fmt.Sprintf("r-%04d", i)
		rows[i] = nativeui.Row{ID: id, Title: "Row " + id, Subtitle: "Detail", Destination: "/row/" + id}
	}
	ui, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:    "Reorder",
					Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
					List: &nativeui.List{
						ReorderAction: "reorder",
						Rows:          rows,
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"reorder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/row/{id}",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Row"}, nil
			},
		},
	)
	mustErr(b, err)
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	mustErr(b, err)
	app := App{
		Name:   "Reorder",
		ID:     "dev.example.reorder",
		Start:  func(string) error { return nil },
		Stop:   func() error { return nil },
		Root:   func() string { return "/" },
		Handle: rt.Handle,
	}
	renderer := Renderer{Name: "win32", Label: "test", Capabilities: DesktopCapabilities()}
	rec := &recorder{}
	c := NewController(renderer, app, rec, inline)
	c.Start(b.TempDir())
	defer c.Shutdown()
	b.ReportAllocs()
	for b.Loop() {
		frame := c.Frame(false)
		if len(frame.Panes) != 1 || frame.Panes[0].List == nil || len(frame.Panes[0].List.RowMoves) != count {
			b.Fatalf("unexpected frame: panes=%d list=%v alerts=%v", len(frame.Panes), frame.Panes[0].List != nil, rec.alerts)
		}
	}
}
