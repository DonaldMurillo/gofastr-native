package linux

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// surface is a nativeframe.Surface that keeps alerts and runs nothing
// later.
type surface struct{ alerts []string }

func (s *surface) Changed()                                                {}
func (s *surface) Alert(message string)                                    { s.alerts = append(s.alerts, message) }
func (s *surface) Ask(_ nativeframe.LeavePrompt, answer func(string))      { answer("discard") }
func (s *surface) After(time.Duration, func()) func()                      { return func() {} }
func (s *surface) Present(nativeframe.PresentView, func(string, []string)) {}

func started(t *testing.T) (*nativeframe.Controller, *surface) {
	t.Helper()
	f := framefixture.New(t)
	s := &surface{}
	app := nativeframe.App{Name: "Fixture", ID: "dev.gofastr.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	c := nativeframe.NewController(renderer, app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	if !c.Started() || len(s.alerts) != 0 {
		t.Fatalf("start: alerts %v", s.alerts)
	}
	return c, s
}

func ids(buttons []button) []string {
	var out []string
	for _, b := range buttons {
		out = append(out, b.ID)
	}
	return out
}

func TestMapFrameListTabsAndActions(t *testing.T) {
	c, _ := started(t)
	v := mapFrame(c.Frame(false))
	if v.Title != "Notes" || v.Back || v.ActiveTab != 0 || len(v.Tabs) != 3 || v.Tabs[1] != (tab{ID: "settings", Label: "Settings"}) {
		t.Fatalf("root: %+v", v)
	}
	if got := ids(v.Buttons); !slices.Equal(got, []string{"new", "about"}) || v.Buttons[0].Icon != "document-edit-symbolic" || v.Buttons[0].Label != "New note" {
		t.Errorf("header buttons: %+v", v.Buttons)
	}
	if got := ids(v.Menu); !slices.Equal(got, []string{"share", "broken"}) {
		t.Errorf("More menu: %+v", v.Menu)
	}
	content := v.Content
	if !content.List || content.Header != "All notes" || content.Prompt != "On this device" || !strings.Contains(content.Footer, "notes") || content.Route != "/" {
		t.Errorf("content: %+v", content)
	}
	if len(content.Rows) != 3 || content.Rows[0] != (row{Title: "Groceries", Detail: "Body · Pinned", Enabled: true}) || content.Rows[2].Enabled {
		t.Errorf("rows: %+v", content.Rows)
	}

	// A row opens its screen and its form.
	c.OpenRow(content.Level, 1)
	v = mapFrame(c.Frame(false))
	if !v.Back || v.Content.Key == content.Key || v.Content.Level != 1 {
		t.Fatalf("opened row: %+v", v)
	}
	if len(v.Buttons) != 1 || v.Buttons[0] != (button{ID: "save", Label: "Done", Suggested: true}) || !slices.Equal(ids(v.Menu), []string{"copy", "top"}) {
		t.Errorf("form actions: %+v %+v", v.Buttons, v.Menu)
	}
	f := v.Content.Form
	if f == nil || v.Content.List || v.Content.Text != "" {
		t.Fatalf("form content: %+v", v.Content)
	}
	if !f.Document || f.DetailsTitle != "Note details" || f.Status != "Saved on this device" || f.Key != v.Content.Key {
		t.Errorf("form: %+v", f)
	}
	want := []field{
		{Key: "title", Label: "Title", Kind: "text", Placeholder: "Title", Value: "Trip", Required: true, Title: true, Full: true},
		{Key: "body", Label: "Note", Kind: "multiline", Placeholder: "Start writing", Value: "first\nsecond", Full: true},
		{Key: "pinned", Label: "Pinned", Kind: "toggle", Value: "false", Detail: true},
		{Key: "tag", Label: "Tag", Kind: "select", Value: "work", Detail: true, Options: []option{{Value: "", Label: "No tag"}, {Value: "work", Label: "Work"}}},
		{Key: "day", Label: "Reminder date", Kind: "date", Detail: true},
		{Key: "hour", Label: "Reminder time", Kind: "time", Detail: true},
	}
	if !reflect.DeepEqual(f.Fields, want) {
		t.Errorf("fields:\n got %+v\nwant %+v", f.Fields, want)
	}
	// A saved note has no empty text field, so the focus goes to its
	// body, as in the Win32 window.
	if key := f.focusField(); key != "body" {
		t.Errorf("focus %q", key)
	}

	c.Back()
	if v = mapFrame(c.Frame(false)); v.Back || v.TabsLocked || v.Content.Level != 0 || !v.Content.List {
		t.Fatalf("back: %+v", v)
	}

	c.OpenTab(1)
	if v = mapFrame(c.Frame(false)); v.ActiveTab != 1 || v.Title != "Settings" {
		t.Fatalf("settings tab: %+v", v)
	}
}

func TestMapFrameSheetOverWindow(t *testing.T) {
	under := nativeframe.PaneView{Key: "1", Heading: "Notes", Route: "/", List: &nativeframe.ListView{}}
	sheetPane := nativeframe.PaneView{Key: "2", Level: 1, Heading: "About", Text: "Version 1",
		Commands: []nativeframe.ActionView{{ID: "share", Label: "Share", Icon: nativeui.IconShare}},
		Primary:  &nativeframe.ActionView{ID: "done", Label: "Done", Primary: true},
		More:     []nativeframe.ActionView{{ID: "copy", Label: "Copy"}}}
	v := mapFrame(nativeframe.Frame{Title: "Notes", ActiveTab: -1, Panes: []nativeframe.PaneView{under}, Sheet: &nativeframe.SheetView{Pane: sheetPane, Dismiss: "Close"}})
	// The window keeps drawing the screen under the sheet, with its
	// sidebar locked.
	if v.Title != "Notes" || v.Back || !v.TabsLocked || v.Content.Key != "1" || !v.Content.List || len(v.Buttons) != 0 {
		t.Fatalf("window under the sheet: %+v", v)
	}
	s := v.Sheet
	if s == nil || s.Title != "About" || s.Back || s.Dismiss != "Close" || s.Content.Key != "2" || s.Content.Level != 1 || s.Content.Text != "Version 1" {
		t.Fatalf("sheet: %+v", s)
	}
	if got := ids(s.Buttons); !slices.Equal(got, []string{"share", "done"}) || s.Buttons[0].Icon != "send-to-symbolic" || !s.Buttons[1].Suggested || !slices.Equal(ids(s.Menu), []string{"copy"}) {
		t.Errorf("sheet actions: %+v %+v", s.Buttons, s.Menu)
	}
	// A second screen in the sheet goes back within it; a sheet without
	// a dismiss label gets Close.
	sheetPane.CanGoBack = true
	if v = mapFrame(nativeframe.Frame{Title: "Notes", Panes: []nativeframe.PaneView{under}, Sheet: &nativeframe.SheetView{Pane: sheetPane}}); !v.Sheet.Back || v.Sheet.Dismiss != "Close" || v.Back {
		t.Fatalf("second sheet screen: %+v", v.Sheet)
	}
	if v = mapFrame(nativeframe.Frame{Title: "Notes", Panes: []nativeframe.PaneView{under}}); v.Sheet != nil || v.TabsLocked {
		t.Fatalf("no sheet: %+v", v)
	}
}

func TestMapFrameListParts(t *testing.T) {
	frame := nativeframe.Frame{Title: "Rows", ActiveTab: 2, Status: "Opening…", Busy: true, Panes: []nativeframe.PaneView{{
		Key: "3", Level: 0, Route: "/rows",
		List: &nativeframe.ListView{Empty: "Nothing here yet.", Search: &nativeframe.SearchView{Route: "/rows", Key: "q", Placeholder: "Search rows", Value: "ro"},
			Filters: []nativeframe.FieldView{
				{Key: "tag", Label: "Tag", Kind: "select", Value: "b", Options: []nativeframe.OptionView{{Value: "", Label: "All"}, {Value: "b", Label: "Blue", Disabled: true}}},
				{Key: "mine", Kind: "toggle", Value: "true"},
			},
			More: "Load More", Loading: true, Multiple: true, Chosen: []int{1},
			Rows: []nativeframe.RowView{{Title: "One", Enabled: true, Selectable: true}, {Title: "Two", Detail: "2", Selectable: true}, {Title: "Off"}}},
	}}}
	v := mapFrame(frame)
	if v.ActiveTab != -1 || len(v.Tabs) != 0 {
		t.Errorf("a frame without tabs has no active tab: %+v", v)
	}
	c := v.Content
	if !v.Busy || v.Status != "Opening…" || !c.List || c.Empty != "Nothing here yet." || c.Route != "/rows" {
		t.Errorf("view: %+v", v)
	}
	if c.Search == nil || *c.Search != (search{Placeholder: "Search rows", Value: "ro"}) {
		t.Errorf("search: %+v", c.Search)
	}
	want := []field{
		{Key: "tag", Label: "Tag", Kind: "select", Value: "b", Options: []option{{Value: "", Label: "All"}, {Value: "b", Label: "Blue", Disabled: true}}},
		{Key: "mine", Label: "mine", Kind: "toggle", Value: "true"},
	}
	if !reflect.DeepEqual(c.Filters, want) {
		t.Errorf("filters:\n got %+v\nwant %+v", c.Filters, want)
	}
	// The drop-down lists the disabled option only while it is chosen.
	if got := c.Filters[0].choices(""); len(got) != 1 {
		t.Errorf("filter choices: %+v", got)
	}
	if c.More != "Load More" || !c.Loading || !c.Multiple || !slices.Equal(c.Chosen, []int{1}) {
		t.Errorf("paging and selection: %+v", c)
	}
	if !c.Rows[0].Selectable || !c.Rows[1].Selectable || c.Rows[1].Enabled || c.Rows[2].Selectable {
		t.Errorf("rows: %+v", c.Rows)
	}
	// Without multiple selection no row is selectable and nothing is
	// chosen.
	frame.Panes[0].List.Multiple = false
	if c = mapFrame(frame).Content; c.Multiple || c.Chosen != nil || c.Rows[0].Selectable {
		t.Errorf("single selection: %+v", c)
	}
	if empty := mapFrame(nativeframe.Frame{Title: "Fixture", ActiveTab: -1}); empty.Title != "Fixture" || empty.Back || empty.Content.List {
		t.Errorf("empty frame: %+v", empty)
	}
}

// TestFormTypingKeepsShape edits every kind of field through the
// controller, as the window reports typing, and checks that each frame
// keeps the form's shape and version, so the window leaves its widgets
// alone, while the draft notice appears.
func TestFormTypingKeepsShape(t *testing.T) {
	c, s := started(t)
	c.Action(0, "new")
	v := mapFrame(c.Frame(false))
	f := v.Content.Form
	if f == nil || v.Content.Level != 1 {
		t.Fatalf("new note: %+v", v.Content)
	}
	if key := f.focusField(); key != "title" {
		t.Errorf("a new note focuses %q, want the empty title", key)
	}
	before := v.Content
	edits := map[string]string{"title": "Tr", "body": "one\ntwo", "pinned": "true", "tag": "", "day": "2026-12-08", "hour": "09:30"}
	for _, key := range []string{"title", "body", "pinned", "tag", "day", "hour"} {
		c.Edit(1, key, edits[key])
		next := mapFrame(c.Frame(false))
		if next.Content.Key != before.Key || !sameShape(next.Content, before) || next.Content.Form.Version != f.Version {
			t.Fatalf("editing %s changed the form's shape or version:\n%+v\n%+v", key, next.Content.Form, f)
		}
		if got := valueOf(next.Content.Form, key); got != edits[key] {
			t.Errorf("%s = %q, want %q", key, got, edits[key])
		}
		before = next.Content
	}
	state, _ := c.State(1)
	if !state.Dirty || state.Values["hour"] != "09:30" {
		t.Errorf("state after edits: %+v", state)
	}
	if status := before.Form.Status; status != "Unsaved changes, draft kept" {
		t.Errorf("draft notice %q", status)
	}

	// A save the app refuses shows the field's error without touching
	// the values; the error is not part of the shape either.
	c.Edit(1, "title", "T")
	c.Action(1, "save")
	refused := mapFrame(c.Frame(false))
	if fl := fieldOf(refused.Content.Form, "title"); fl.Error != "Use at least two characters." || fl.Value != "T" {
		t.Errorf("title after a refused save: %+v", fl)
	}
	if refused.Content.Form.Status != "Check the highlighted field." || !sameShape(refused.Content, before) {
		t.Errorf("refused save: %+v", refused.Content.Form)
	}
	if len(s.alerts) != 0 {
		t.Errorf("alerts %v", s.alerts)
	}

	// A good title saves the note, which pops back to the list.
	c.Edit(1, "title", "Trip two")
	if fl := fieldOf(mapFrame(c.Frame(false)).Content.Form, "title"); fl.Value != "Trip two" {
		t.Errorf("title while typing again: %+v", fl)
	}
	c.Action(1, "save")
	saved := mapFrame(c.Frame(false))
	if saved.Content.Form != nil || !saved.Content.List || !slices.ContainsFunc(saved.Content.Rows, func(r row) bool { return r.Title == "Trip two" }) {
		t.Errorf("after save: %+v", saved.Content)
	}
}

func valueOf(f *form, key string) string { return fieldOf(f, key).Value }

func fieldOf(f *form, key string) field {
	for _, fl := range f.Fields {
		if fl.Key == key {
			return fl
		}
	}
	return field{}
}

func TestMapFormPlainDisabledAndErrors(t *testing.T) {
	frame := nativeframe.Frame{Title: "Item", ActiveTab: -1, Panes: []nativeframe.PaneView{{Key: "4", Level: 1, CanGoBack: true,
		Form: &nativeframe.FormView{Key: "4", Version: 2, Status: "Saved", Fields: []nativeframe.FieldView{
			{Key: "id", Label: "ID", Kind: "text", Value: "A-1", Disabled: true},
			{Key: "name", Label: "", Kind: "text", Value: "Desk", Error: "Too short"},
			{Key: "notes", Label: "Notes", Kind: "multiline", Placeholder: "More"},
			{Key: "size", Label: "Size", Kind: "select", Value: "xl", Options: []nativeframe.OptionView{
				{Value: "s", Label: "Small"}, {Value: "xl", Label: "Extra large", Disabled: true}, {Value: "xs", Label: "Tiny", Disabled: true}}},
		}}}}}
	v := mapFrame(frame)
	f := v.Content.Form
	if f == nil || f.Document || f.Version != 2 || f.Status != "Saved" {
		t.Fatalf("form: %+v", v.Content)
	}
	// A plain form shows every field with a label, none full width.
	for _, fl := range f.Fields {
		if fl.Full || fl.Detail || fl.Title {
			t.Errorf("plain field %+v", fl)
		}
	}
	if id := fieldOf(f, "id"); !id.Disabled || id.Value != "A-1" {
		t.Errorf("disabled field: %+v", id)
	}
	if name := fieldOf(f, "name"); name.Label != "name" || name.Error != "Too short" {
		t.Errorf("a field without a label is named by its key and keeps its error: %+v", name)
	}
	// The first enabled empty text field takes the focus, skipping the
	// disabled one and the filled one.
	if key := f.focusField(); key != "notes" {
		t.Errorf("focus %q", key)
	}
	// A disabled option is listed only while it is the value.
	size := fieldOf(f, "size")
	if got := size.choices(size.Value); len(got) != 2 || got[1].Value != "xl" {
		t.Errorf("choices for xl: %+v", got)
	}
	if got := size.choices("s"); len(got) != 1 {
		t.Errorf("choices for s: %+v", got)
	}
	// With every text field filled, the first enabled multiline field
	// takes the focus; without one, the first enabled field does.
	filled := &form{Fields: []field{{Key: "on", Kind: "toggle"}, {Key: "name", Kind: "text", Value: "x"},
		{Key: "off", Kind: "multiline", Value: "y", Disabled: true}, {Key: "notes", Kind: "multiline", Value: "z"}}}
	if key := filled.focusField(); key != "notes" {
		t.Errorf("filled form: focus %q, want the body", key)
	}
	filled.Fields = filled.Fields[:2]
	if key := filled.focusField(); key != "on" {
		t.Errorf("no multiline field: focus %q, want the first field", key)
	}
	// Only disabled fields: nothing to focus.
	if key := (&form{Fields: []field{{Key: "a", Kind: "text", Disabled: true}}}).focusField(); key != "" {
		t.Errorf("all disabled: focus %q", key)
	}
	// Changing a field's kind or disabled state changes the shape; the
	// window builds the form again.
	changed := v.Content
	changed.Form = &form{Key: f.Key, Version: f.Version, Fields: slices.Clone(f.Fields)}
	changed.Form.Fields[0].Disabled = false
	if sameShape(changed, v.Content) {
		t.Error("enabling a field kept the shape")
	}
}

func TestWireDatesAndTimes(t *testing.T) {
	if when, ok := parseWire("date", "2026-02-28"); !ok || when.Day() != 28 || formatWire("date", when.Year(), int(when.Month()), when.Day(), 0, 0) != "2026-02-28" {
		t.Errorf("date: %v %v", when, ok)
	}
	if when, ok := parseWire("time", "07:05"); !ok || formatWire("time", 0, 0, 0, when.Hour(), when.Minute()) != "07:05" {
		t.Errorf("time: %v %v", when, ok)
	}
	for _, bad := range []string{"", "2026-2-28", "2026-02-30", "7:05"} {
		kind := "date"
		if bad == "7:05" {
			kind = "time"
		}
		if _, ok := parseWire(kind, bad); ok {
			t.Errorf("%s %q parsed", kind, bad)
		}
	}
	if (field{Kind: "time"}).emptyChoice() != "No time" || (field{Kind: "date", Placeholder: "Pick a day"}).emptyChoice() != "Pick a day" {
		t.Error("empty choices")
	}
}

func TestIconsCoverEveryIcon(t *testing.T) {
	for _, icon := range []nativeui.Icon{nativeui.IconAdd, nativeui.IconCompose, nativeui.IconInfo, nativeui.IconShare, nativeui.IconFile, nativeui.IconPhoto,
		nativeui.IconAudio, nativeui.IconNotes, nativeui.IconSettings, nativeui.IconRefresh, nativeui.IconDevice, nativeui.IconBuild} {
		if name := Icons[icon]; !strings.HasSuffix(name, "-symbolic") {
			t.Errorf("%s: icon name %q is not a symbolic icon", icon, name)
		}
	}
}

func TestRendererAdvertises(t *testing.T) {
	if renderer.Name != "gtk" {
		t.Errorf("name %q", renderer.Name)
	}
	if _, err := nativeui.Negotiate(nativeui.Hello{Minimum: nativeui.ProtocolVersion, Maximum: nativeui.ProtocolVersion, Renderer: renderer.Name, Capabilities: renderer.Capabilities}); err != nil {
		t.Errorf("the runtime refuses the hello: %v", err)
	}
	for _, capability := range []nativeui.Capability{
		nativeui.CapabilityEditor,
		nativeui.CapabilityDrafts,
		nativeui.CapabilityNumberField,
		nativeui.CapabilitySecureTextField,
		nativeui.CapabilitySlider,
		nativeui.CapabilityProgress,
		nativeui.CapabilitySheets,
		nativeui.CapabilitySecondaryWindows,
		nativeui.CapabilityPresentation,
		nativeui.CapabilityLive,
		nativeui.CapabilityTable,
		nativeui.CapabilityGrid,
		nativeui.CapabilityRichText,
		nativeui.CapabilitySectionedList,
		nativeui.CapabilityListReorder,
	} {
		if renderer.Capabilities[capability] != nativeui.SupportAvailable {
			t.Errorf("%s is not advertised", capability)
		}
	}
	for _, icon := range []string{IconBack, IconMore, IconMoveUp, IconMoveDown} {
		if !strings.HasSuffix(icon, "-symbolic") {
			t.Errorf("window icon %q is not a symbolic icon", icon)
		}
	}
}

func TestDataDir(t *testing.T) {
	cases := []struct {
		id, xdg, home, want string
		fails               bool
	}{
		{id: "dev.gofastr.notes", xdg: "/data", home: "/home/you", want: "/data/dev.gofastr.notes"},
		{id: "dev.gofastr.notes", xdg: "", home: "/home/you", want: "/home/you/.local/share/dev.gofastr.notes"},
		{id: "dev.gofastr.notes", xdg: "relative", home: "/home/you", want: "/home/you/.local/share/dev.gofastr.notes"},
		{id: "../x", xdg: "/data", home: "/home/you", fails: true},
		{id: "", xdg: "/data", home: "/home/you", fails: true},
		{id: "dev.gofastr.notes", xdg: "", home: "", fails: true},
	}
	for _, c := range cases {
		got, err := dataDir(c.id, c.xdg, c.home)
		if (err != nil) != c.fails || (!c.fails && got != c.want) {
			t.Errorf("dataDir(%q, %q, %q) = %q, %v", c.id, c.xdg, c.home, got, err)
		}
	}
}
