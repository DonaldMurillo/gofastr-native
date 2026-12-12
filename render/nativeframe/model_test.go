package nativeframe

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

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

// form returns the open form at the top of the stack in a narrow window.
func form(t *testing.T, c *Controller) *FormView {
	t.Helper()
	pane := c.Frame(false).Panes[0]
	if pane.Form == nil {
		t.Fatalf("no form on top: %+v", pane)
	}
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
	if len(pane.Commands) != 1 || pane.Commands[0].Icon != nativeui.IconShare || pane.Commands[0].Label != "Share" {
		t.Errorf("icon commands: %+v", pane.Commands)
	}
	if pane.Primary == nil || pane.Primary.ID != "save" || pane.Default() != "save" {
		t.Errorf("primary: %+v, default %q", pane.Primary, pane.Default())
	}
	if len(pane.More) != 2 || pane.More[0].ID != "copy" || pane.More[1].ID != "second" || pane.More[1].Primary {
		t.Errorf("more menu: %+v", pane.More)
	}

	withIcon := testRenderer.MapScreen(nativeui.Screen{Title: "List", Actions: []nativeui.Action{{ID: "new", Label: "New", Icon: nativeui.IconCompose, Primary: true}}})
	if withIcon.Primary != nil || withIcon.Default() != "new" || len(withIcon.More) != 0 {
		t.Errorf("primary icon action: %+v", withIcon)
	}
}

func TestMenusMapOnlyOnAnAvailablePane(t *testing.T) {
	f := framefixture.New(t)
	menu := []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}}}
	f.AppMenu = func(nativeui.Screen) []nativeui.MenuGroup { return menu }
	f.NotificationAreaMenu = func(nativeui.Screen) []nativeui.MenuEntry { return menu[0].Entries }
	c := NewController(testRenderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	pane := c.Frame(false).Panes[0]
	if !reflect.DeepEqual(pane.AppMenu, menu) || !slices.Equal(pane.NotificationAreaMenu, menu[0].Entries) {
		t.Fatalf("mapped menus = %+v and %+v", pane.AppMenu, pane.NotificationAreaMenu)
	}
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
	if pane.Heading != "Notes" || pane.Prompt != "On this device" || !pane.LargeTitle || pane.Text != "Intro" {
		t.Errorf("heading: %+v", pane)
	}
	list := pane.List
	if list.Header != "All" || list.Footer != "2 notes" || list.Empty != "Nothing here yet." || list.Selected != -1 {
		t.Errorf("list: %+v", list)
	}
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
	if !document.Document || document.DetailsTitle != "Details" {
		t.Errorf("document: %+v", document)
	}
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
	if plain.Document || field(plain, "name").Title {
		t.Errorf("styles apply only to document forms: %+v", plain)
	}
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
	if words.KeepDraft != "Save draft" || words.Title != "Leave?" || words.KeepEditing != "Keep Editing" || words.Discard != "Discard Changes" {
		t.Errorf("draft words: %+v", words)
	}
	if words := leavePrompt(&nativeui.Form{}); words.KeepDraft != "" || words.Discard == "" {
		t.Errorf("a form without a draft cannot keep one: %+v", words)
	}
}

func TestFrameTabsAndPanes(t *testing.T) {
	_, c, _ := started(t)
	narrow := c.Frame(false)
	if narrow.Title != "Notes" || len(narrow.Tabs) != 3 || narrow.ActiveTab != 0 || narrow.Tabs[1].Icon != nativeui.IconSettings {
		t.Fatalf("tabs: %+v", narrow)
	}
	if len(narrow.Panes) != 1 || narrow.Placeholder != "" || narrow.Panes[0].CanGoBack {
		t.Fatalf("narrow root: %+v", narrow)
	}
	wide := c.Frame(true)
	if len(wide.Panes) != 1 || wide.Placeholder == "" {
		t.Fatalf("wide root should show the list beside a placeholder: %+v", wide)
	}

	c.OpenRow(0, 1)
	wide = c.Frame(true)
	if c.Depth() != 2 || len(wide.Panes) != 2 || wide.Panes[0].List.Selected != 1 || wide.Panes[1].Form == nil || wide.Panes[1].CanGoBack {
		t.Fatalf("master-detail: depth %d, %+v", c.Depth(), wide)
	}
	if f := wide.Panes[1].Form; !f.Document || field(f, "title").Value != "Trip" || f.Status != "Saved on this device" {
		t.Errorf("detail form: %+v", f)
	}
	narrow = c.Frame(false)
	if len(narrow.Panes) != 1 || !narrow.Panes[0].CanGoBack || narrow.Panes[0].Form == nil {
		t.Fatalf("narrow detail: %+v", narrow)
	}

	// Another row replaces the open one instead of stacking.
	c.OpenRow(0, 0)
	if c.Depth() != 2 || field(form(t, c), "title").Value != "Groceries" {
		t.Fatalf("second row: depth %d", c.Depth())
	}
	// Disabled rows and rows past the end do nothing.
	c.OpenRow(0, 2)
	c.OpenRow(0, 9)
	if c.Depth() != 2 {
		t.Fatalf("disabled row opened: depth %d", c.Depth())
	}

	c.Back()
	if c.Depth() != 1 || c.Frame(true).Placeholder == "" {
		t.Fatalf("back: depth %d", c.Depth())
	}
	c.Back() // nothing below the root
	if c.Depth() != 1 {
		t.Fatal("back past the root")
	}

	c.OpenTab(1)
	frame := c.Frame(true)
	if c.Depth() != 1 || frame.ActiveTab != 1 || frame.Panes[0].Heading != "Settings" || frame.Placeholder != "" {
		t.Fatalf("settings tab: %+v", frame)
	}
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
	c.Edit(1, "title", "Trip to Porto") // unchanged value
	c.Edit(1, "missing", "x")           // not a field
	if s.revision != 2 {
		t.Fatalf("a non-edit raised the revision to %d", s.revision)
	}
	surface.fire()
	if s.changed || s.editor == nil || !s.editor.Dirty || !s.editor.DraftStored || s.editor.Values["title"] != "Trip to Porto" {
		t.Fatalf("after the checkpoint: changed %v, editor %+v", s.changed, s.editor)
	}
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
	if len(f.Saved) != 1 || f.Saved[0]["title"] != "Trip to Porto" || f.Saved[0]["pinned"] != "true" || f.Saved[0]["tag"] != "work" {
		t.Fatalf("save got values %v", f.Saved)
	}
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

// TestEditRefusesADisabledOption covers a select whose value was a
// disabled option when the form opened: once the person picks another
// option, picking the disabled one again is refused and the window is
// asked to draw the value it keeps.
func TestEditRefusesADisabledOption(t *testing.T) {
	_, c, r := started(t)
	c.OpenRow(0, 0)
	tag := &c.stack[1].screen.Form.Fields[3]
	if tag.Key != "tag" {
		t.Fatalf("field 3 is %q", tag.Key)
	}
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
	if r.changes == before {
		t.Error("a refused option did not ask the window to draw again")
	}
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
	if frame.Status != "Note saved" {
		t.Errorf("status %q", frame.Status)
	}
}

func TestValidationErrorsShowBesideFields(t *testing.T) {
	f, c, surface := started(t)
	c.Action(0, "new")
	c.Action(1, "save")
	view := form(t, c)
	// The runtime checks required fields before the action runs.
	if len(f.Saved) != 0 || c.Depth() != 2 || field(view, "title").Error == "" || view.Status == "" || len(surface.alerts) != 0 {
		t.Fatalf("validation: depth %d, field %+v, status %q, alerts %v", c.Depth(), field(view, "title"), view.Status, surface.alerts)
	}
	message := view.Status
	// The action's own validation shows the same way.
	c.Edit(1, "title", "x")
	c.Action(1, "save")
	if view := form(t, c); field(view, "title").Error != "Use at least two characters." || view.Status != "Check the highlighted field." {
		t.Fatalf("action validation: %+v, status %q", field(view, "title"), view.Status)
	}
	c.Edit(1, "title", "Fixed")
	surface.fire() // the next checkpoint replaces the editor's message
	if view := form(t, c); view.Status == message || view.Status == "Check the highlighted field." {
		t.Errorf("typing should clear the message: %q", view.Status)
	}
}

func TestLeavePromptChoices(t *testing.T) {
	_, c, surface := started(t)
	c.OpenRow(0, 1)
	c.Edit(1, "body", "a new line")

	// Keep editing: nothing moves, the typing stays.
	surface.answer = ""
	c.OpenRow(0, 0)
	if len(surface.prompts) != 1 || c.Depth() != 2 || c.stack[1].values["body"] != "a new line" {
		t.Fatalf("keep editing: prompts %d, depth %d", len(surface.prompts), c.Depth())
	}
	words := surface.prompts[0]
	if words.Title != "Keep this draft?" || words.KeepDraft != "Keep Draft" || words.KeepEditing != "Keep Editing" || words.Discard != "Discard" {
		t.Errorf("prompt words: %+v", words)
	}

	// Keep the draft: the other note opens; reopening restores the draft.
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

	// Discard: the note reopens with its saved text.
	surface.answer = "discard"
	c.OpenRow(0, 0)
	c.OpenRow(0, 1)
	if got := field(form(t, c), "body").Value; got != "first\nsecond" {
		t.Fatalf("after discard the body is %q", got)
	}
	if len(surface.prompts) != 3 {
		t.Errorf("prompts: %d", len(surface.prompts))
	}

	// Back and tabs ask too.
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

	// Closing clean asks nothing.
	_, clean, cleanSurface := started(t)
	closed = false
	clean.Close(func() { closed = true })
	if !closed || len(cleanSurface.prompts) != 0 {
		t.Fatalf("clean close: closed %v, prompts %d", closed, len(cleanSurface.prompts))
	}
}

// queue is a Runner whose work waits until step runs it, in order.
type queue struct{ work []func() func() }

func (q *queue) run(work func() func()) { q.work = append(q.work, work) }

// step runs the oldest queued call and applies its result.
func (q *queue) step(t *testing.T) {
	t.Helper()
	if len(q.work) == 0 {
		t.Fatal("nothing queued")
	}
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
	if c.Depth() != 1 {
		t.Fatal("did not start")
	}
	return f, c, surface, q
}

func TestCompleteAsksAgainWhenTypingMovesTheBuffer(t *testing.T) {
	f, c, surface, q := queued(t)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Edit(1, "title", "Trip one")
	c.Action(1, "save")
	q.step(t) // the action runs with "Trip one"
	c.Edit(1, "title", "Trip two")
	q.step(t) // complete sees an older revision and asks again
	c.Edit(1, "title", "Trip three")
	q.drain(t)
	if len(f.Saved) != 1 || f.Saved[0]["title"] != "Trip one" {
		t.Fatalf("saved %v", f.Saved)
	}
	view := form(t, c)
	if c.Depth() != 2 || field(view, "title").Value != "Trip three" || !strings.Contains(view.Status, "could not be confirmed") {
		t.Fatalf("depth %d, title %q, status %q", c.Depth(), field(view, "title").Value, view.Status)
	}
	if len(surface.alerts) != 0 {
		t.Errorf("alerts %v", surface.alerts)
	}

	// One edit during the action is settled by asking again.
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

// Typing while a leave is in flight keeps the form open: the runtime's
// answer was for older text.
func TestTypingDuringLeaveKeepsTheForm(t *testing.T) {
	// During the first leave, before any prompt.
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

	// After choosing Keep Draft, before its reply.
	_, c2, surface2, q2 := queued(t)
	c2.OpenRow(0, 1)
	q2.drain(t)
	c2.Edit(1, "body", "second")
	surface2.answer = "keep"
	c2.OpenRow(0, 0)
	q2.step(t) // the first leave asks, and Keep Draft is sent
	c2.Edit(1, "body", "second and more")
	q2.drain(t)
	if c2.Depth() != 2 || c2.stack[1].row != 1 || c2.stack[1].values["body"] != "second and more" || !c2.stack[1].dirty() || len(surface2.prompts) != 1 {
		t.Fatalf("depth %d, row %d, body %q, prompts %d", c2.Depth(), c2.stack[1].row, c2.stack[1].values["body"], len(surface2.prompts))
	}
	if status := form(t, c2).Status; !strings.Contains(status, "kept typing") {
		t.Errorf("status %q", status)
	}
}

// A pop from the list beside a form closes the form, so it asks first.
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
	surface.answer = "" // keep editing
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

// Rows move when a list is read again. The open row's highlight follows
// its item, and a row clicked while busy opens the item that was clicked.
func TestRowsFollowTheirItemsWhenTheListReorders(t *testing.T) {
	_, c, _, q := queued(t)
	c.Frame(true)
	c.OpenRow(0, 1) // Trip, the second row
	q.drain(t)
	c.Action(1, "top")
	c.OpenRow(0, 0) // Groceries, clicked while Trip moves to the top
	q.drain(t)
	if c.Depth() != 2 || c.stack[1].screen.Route != "/notes/1" || c.stack[1].row != 1 {
		t.Fatalf("queued click: route %q, row %d", c.stack[1].screen.Route, c.stack[1].row)
	}

	// Without a queued click, the open note's row moves with it.
	_, c2, _ := started(t)
	c2.Frame(true)
	c2.OpenRow(0, 1)
	c2.Action(1, "top")
	if c2.stack[1].screen.Route != "/notes/2" || c2.stack[1].row != 0 || c2.Frame(true).Panes[0].List.Selected != 0 {
		t.Fatalf("after reorder: route %q, row %d", c2.stack[1].screen.Route, c2.stack[1].row)
	}
}

// Keep Editing drops a tab chosen while the leave ran; a later request
// does not open it.
func TestKeepEditingDropsTheQueuedOpen(t *testing.T) {
	_, c, surface, q := queued(t)
	c.OpenRow(0, 1)
	q.drain(t)
	c.Edit(1, "body", "unsaved")
	surface.answer = "" // keep editing
	c.OpenRow(0, 0)
	c.OpenTab(1) // chosen while the leave is in flight
	q.drain(t)
	// Had the tab stayed queued, this request's end would open it, and
	// this answer would let it past the form.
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
	if !c.Busy() {
		t.Fatal("not busy while opening")
	}
	c.OpenRow(0, 1) // arrives while the first is still opening
	c.OpenTab(1)    // and then a tab: the latest wins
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
	c.Action(1, "save") // refused while busy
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
	if len(surface.alerts) != 2 || surface.alerts[1] != "Could not do that." || c.Busy() {
		t.Fatalf("action error: %v", surface.alerts)
	}
	c.Action(0, "undeclared")
	if len(surface.alerts) != 2 {
		t.Fatalf("an undeclared action ran: %v", surface.alerts)
	}
	// A pushed screen ends the request: "Opening…" does not stay.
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
	step() // Start
	step() // hello
	step() // open the root
	c.OpenRow(0, 1)
	step()
	c.Edit(1, "title", "Trip saved late")
	c.Action(1, "save") // accepted, but its call has not started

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
	for _, kind := range []string{"first", "second", "third"} {
		c.command(nativeui.Command{Kind: kind}, func(nativeui.Reply, error) {})
	}
	panics := make(chan any, len(queued))
	for _, work := range slices.Backward(queued) {
		go func() {
			defer func() {
				if value := recover(); value != nil {
					panics <- value
				}
			}()
			work()
		}()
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
	select {
	case value := <-panics:
		if value != "backend failure" {
			t.Fatalf("panic = %v", value)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first command did not panic")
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
			if !strings.Contains(payload, `"renderer":"win32"`) {
				t.Errorf("hello: %s", payload)
			}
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

// testRenderer provides what the Windows renderer does.
var testRenderer = Renderer{Name: "win32", Label: "test", Capabilities: map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
	nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	nativeui.CapabilitySheets:       nativeui.SupportAvailable,
	nativeui.CapabilityLive:         nativeui.SupportAvailable,
}}

// appOf is the App a generated main package would pass for f.
func appOf(f *framefixture.Fixture) App {
	return App{Name: "Fixture", ID: "dev.example.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
}
