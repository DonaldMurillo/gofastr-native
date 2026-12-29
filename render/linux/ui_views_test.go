package linux

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/renderertest"

	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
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

type surface struct{ alerts []string }

func (s *surface) Changed() {}

func (s *surface) Alert(message string) { s.alerts = append(s.alerts, message) }

func (s *surface) Ask(_ nativeframe.LeavePrompt, answer func(string)) { answer("discard") }

func (s *surface) After(time.Duration, func()) func() { return func() {} }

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
	mustErrIf(t, v.Title != "Notes" || v.Back || v.ActiveTab != 0 || len(v.Tabs) != 3 || v.Tabs[1] != (tab{ID: "settings", Label: "Settings"}), "root: %+v", v)
	if got := ids(v.Buttons); !slices.Equal(got, []string{"new", "about"}) || v.Buttons[0].Icon != "document-edit-symbolic" || v.Buttons[0].Label != "New note" {
		t.Errorf("header buttons: %+v", v.Buttons)
	}
	if got := ids(v.Menu); !slices.Equal(got, []string{"share", "broken"}) {
		t.Errorf("More menu: %+v", v.Menu)
	}
	content := v.Content
	mustErrLogIf(t, !content.List || content.Header != "All notes" || content.Prompt != "On this device" || !strings.Contains(content.Footer, "notes") || content.Route != "/",
		"content: %+v", content)
	mustErrLogIf(t, len(content.Rows) != 3 || content.Rows[0] != (row{Title: "Groceries", Detail: "Body · Pinned", Enabled: true}) || content.Rows[2].Enabled,
		"rows: %+v", content.Rows)
	c.OpenRow(content.Level, 1)
	v = mapFrame(c.Frame(false))
	mustErrIf(t, !v.Back || v.Content.Key == content.Key || v.Content.Level != 1, "opened row: %+v", v)
	mustErrLogIf(t, len(v.Buttons) != 1 || v.Buttons[0] != (button{ID: "save", Label: "Done", Suggested: true}) || !slices.Equal(ids(v.Menu), []string{"copy", "top"}),
		"form actions: %+v %+v", v.Buttons, v.Menu)
	f := v.Content.Form
	if f == nil || v.Content.List || v.Content.Text != "" {
		t.Fatalf("form content: %+v", v.Content)
	}
	mustErrLogIf(t, !f.Document || f.DetailsTitle != "Note details" || f.Status != "Saved on this device" || f.Key != v.Content.Key, "form: %+v", f)
	want := []field{
		{Key: "title", Label: "Title", Kind: "text", Placeholder: "Title", Value: "Trip", Required: true, Title: true, Full: true},
		{Key: "body", Label: "Note", Kind: "multiline", Placeholder: "Start writing", Value: "first\nsecond", Full: true},
		{Key: "pinned", Label: "Pinned", Kind: "toggle", Value: "false", Detail: true},
		{Key: "tag", Label: "Tag", Kind: "select", Value: "work", Detail: true, Options: []option{{Value: "", Label: "No tag"}, {Value: "work", Label: "Work"}}},
		{Key: "day", Label: "Reminder date", Kind: "date", Detail: true},
		{Key: "hour", Label: "Reminder time", Kind: "time", Detail: true},
	}
	mustErrLogIf(t, !reflect.DeepEqual(f.Fields, want), "fields:\n got %+v\nwant %+v", f.Fields, want)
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
	mustErrIf(t, v.Title != "Notes" || v.Back || !v.TabsLocked || v.Content.Key != "1" || !v.Content.List || len(v.Buttons) != 0, "window under the sheet: %+v", v)
	s := v.Sheet
	mustErrIf(t, s == nil || s.Title != "About" || s.Back || s.Dismiss != "Close" || s.Content.Key != "2" || s.Content.Level != 1 || s.Content.Text != "Version 1", "sheet: %+v", s)
	if got := ids(s.Buttons); !slices.Equal(got, []string{"share", "done"}) || s.Buttons[0].Icon != "send-to-symbolic" || !s.Buttons[1].Suggested || !slices.Equal(ids(s.Menu), []string{"copy"}) {
		t.Errorf("sheet actions: %+v %+v", s.Buttons, s.Menu)
	}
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
	mustErrLogIf(t, v.ActiveTab != -1 || len(v.Tabs) != 0, "a frame without tabs has no active tab: %+v", v)
	c := v.Content
	mustErrLogIf(t, !v.Busy || v.Status != "Opening…" || !c.List || c.Empty != "Nothing here yet." || c.Route != "/rows", "view: %+v", v)
	mustErrLogIf(t, c.Search == nil || *c.Search != (search{Placeholder: "Search rows", Value: "ro"}), "search: %+v", c.Search)
	want := []field{
		{Key: "tag", Label: "Tag", Kind: "select", Value: "b", Options: []option{{Value: "", Label: "All"}, {Value: "b", Label: "Blue", Disabled: true}}},
		{Key: "mine", Label: "mine", Kind: "toggle", Value: "true"},
	}
	mustErrLogIf(t, !reflect.DeepEqual(c.Filters, want), "filters:\n got %+v\nwant %+v", c.Filters, want)
	if got := c.Filters[0].choices(""); len(got) != 1 {
		t.Errorf("filter choices: %+v", got)
	}
	mustErrLogIf(t, c.More != "Load More" || !c.Loading || !c.Multiple || !slices.Equal(c.Chosen, []int{1}), "paging and selection: %+v", c)
	if !c.Rows[0].Selectable || !c.Rows[1].Selectable || c.Rows[1].Enabled || c.Rows[2].Selectable {
		t.Errorf("rows: %+v", c.Rows)
	}
	frame.Panes[0].List.Multiple = false
	if c = mapFrame(frame).Content; c.Multiple || c.Chosen != nil || c.Rows[0].Selectable {
		t.Errorf("single selection: %+v", c)
	}
	if empty := mapFrame(nativeframe.Frame{Title: "Fixture", ActiveTab: -1}); empty.Title != "Fixture" || empty.Back || empty.Content.List {
		t.Errorf("empty frame: %+v", empty)
	}
}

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
	mustErrLogIf(t, !state.Dirty || state.Values["hour"] != "09:30", "state after edits: %+v", state)
	if status := before.Form.Status; status != "Unsaved changes, draft kept" {
		t.Errorf("draft notice %q", status)
	}
	c.Edit(1, "title", "T")
	c.Action(1, "save")
	refused := mapFrame(c.Frame(false))
	if fl := fieldOf(refused.Content.Form, "title"); fl.Error != "Use at least two characters." || fl.Value != "T" {
		t.Errorf("title after a refused save: %+v", fl)
	}
	if refused.Content.Form.Status != "Check the highlighted field." || !sameShape(refused.Content, before) {
		t.Errorf("refused save: %+v", refused.Content.Form)
	}
	mustErrLogIf(t, len(s.alerts) != 0, "alerts %v", s.alerts)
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
	for _, fl := range f.Fields {
		mustErrLogIf(t, fl.Full || fl.Detail || fl.Title, "plain field %+v", fl)
	}
	if id := fieldOf(f, "id"); !id.Disabled || id.Value != "A-1" {
		t.Errorf("disabled field: %+v", id)
	}
	if name := fieldOf(f, "name"); name.Label != "name" || name.Error != "Too short" {
		t.Errorf("a field without a label is named by its key and keeps its error: %+v", name)
	}
	if key := f.focusField(); key != "notes" {
		t.Errorf("focus %q", key)
	}
	size := fieldOf(f, "size")
	if got := size.choices(size.Value); len(got) != 2 || got[1].Value != "xl" {
		t.Errorf("choices for xl: %+v", got)
	}
	if got := size.choices("s"); len(got) != 1 {
		t.Errorf("choices for s: %+v", got)
	}
	filled := &form{Fields: []field{{Key: "on", Kind: "toggle"}, {Key: "name", Kind: "text", Value: "x"},
		{Key: "off", Kind: "multiline", Value: "y", Disabled: true}, {Key: "notes", Kind: "multiline", Value: "z"}}}
	if key := filled.focusField(); key != "notes" {
		t.Errorf("filled form: focus %q, want the body", key)
	}
	filled.Fields = filled.Fields[:2]
	if key := filled.focusField(); key != "on" {
		t.Errorf("no multiline field: focus %q, want the first field", key)
	}
	if key := (&form{Fields: []field{{Key: "a", Kind: "text", Disabled: true}}}).focusField(); key != "" {
		t.Errorf("all disabled: focus %q", key)
	}
	changed := v.Content
	changed.Form = &form{Key: f.Key, Version: f.Version, Fields: slices.Clone(f.Fields)}
	changed.Form.Fields[0].Disabled = false
	mustErrLogIf(t, sameShape(changed, v.Content), "enabling a field kept the shape")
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
	mustErrLogIf(t, (field{Kind: "time"}).emptyChoice() != "No time" || (field{Kind: "date", Placeholder: "Pick a day"}).emptyChoice() != "Pick a day", "empty choices")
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
	mustErrLogIf(t, renderer.Name != "gtk", "name %q", renderer.Name)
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
		mustErrLogIf(t, renderer.Capabilities[capability] != nativeui.SupportAvailable, "%s is not advertised", capability)
	}
	for _, icon := range []string{IconBack, IconMore, IconMoveUp, IconMoveDown} {
		mustErrLogIf(t, !strings.HasSuffix(icon, "-symbolic"), "window icon %q is not a symbolic icon", icon)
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
		mustErrLogIf(t, (err != nil) != c.fails || (!c.fails && got != c.want), "dataDir(%q, %q, %q) = %q, %v", c.id, c.xdg, c.home, got, err)
	}
}

func startGallery(t *testing.T, wrap func(func(string) (string, error)) func(string) (string, error)) (*nativeframe.Controller, *recorder, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := gallerynative.Command
	if wrap != nil {
		cmd = wrap(cmd)
	}
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: gallerynative.Root, Command: cmd}
	r := &recorder{}
	c := nativeframe.NewController(renderer, app, r, inlineRun)
	c.Start(dir)
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("gallery start failed: started=%v alerts=%v", c.Started(), r.alerts)
	}
	return c, r, dir
}

func openGalleryRow(t *testing.T, c *nativeframe.Controller, title string) view {
	t.Helper()
	root := mapFrame(c.Frame(false))
	if !root.Content.List {
		t.Fatalf("expected root list, got %+v", root.Content)
	}
	index := slices.IndexFunc(root.Content.Rows, func(r row) bool { return r.Title == title })
	if index < 0 {
		t.Fatalf("gallery row %q not found in %+v", title, titles(root.Content.Rows))
	}
	c.OpenRow(root.Content.Level, index)
	return mapFrame(c.Frame(false))
}

func runLegacyDowngrade(t *testing.T, rejected []nativeui.Capability, routes ...nativeui.Route) (*nativeframe.Controller, []map[nativeui.Capability]nativeui.Support) {
	t.Helper()
	_, rt, bound := makeBoundApp(t, "LegacyGTK", "dev.example.legacygtk", routes...)
	snapshot := maps.Clone(renderer.Capabilities)
	var attempts []map[nativeui.Capability]nativeui.Support
	bound.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
			attempts = append(attempts, maps.Clone(cmd.Hello.Capabilities))
			for _, capName := range rejected {
				if _, ok := cmd.Hello.Capabilities[capName]; ok {
					raw, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", capName)}})
					return string(raw), nil
				}
			}
		}
		return rt.CommandJSON(t.Context(), payload)
	}
	r := &recorder{}
	c := nativeframe.NewController(renderer, bound, r, inlineRun)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("GTK legacy hello downgrade failed: started=%v alerts=%v", c.Started(), r.alerts)
	}
	mustErrIf(t, !maps.Equal(renderer.Capabilities, snapshot), "package-level GTK renderer capabilities were mutated by downgrade")
	return c, attempts
}

func TestNumberInputPurposeMapping(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    *nativeui.NumberRange
		want int32
	}{
		{"nil", nil, inputPurposeNumber}, {"signed int", &nativeui.NumberRange{Min: -10, Max: 10}, inputPurposeNumber},
		{"signed dec", &nativeui.NumberRange{Min: -10.5, Max: 10.5}, inputPurposeNumber}, {"unsigned dec max", &nativeui.NumberRange{Min: 0, Max: 1.5}, inputPurposeNumber},
		{"unsigned dec min", &nativeui.NumberRange{Min: 0.25, Max: 10}, inputPurposeNumber}, {"unsigned int", &nativeui.NumberRange{Min: 0, Max: 100}, inputPurposeNumber},
		{"positive int", &nativeui.NumberRange{Min: 1, Max: 999}, inputPurposeNumber}, {"zero only", &nativeui.NumberRange{Min: 0, Max: 0}, inputPurposeDigits},
		{"inverted", &nativeui.NumberRange{Min: 5, Max: 1}, inputPurposeNumber}, {"nan", &nativeui.NumberRange{Min: math.NaN(), Max: 5}, inputPurposeNumber},
		{"inf", &nativeui.NumberRange{Min: 0, Max: math.Inf(1)}, inputPurposeNumber},
	} {
		if got := numberInputPurpose(tc.r); got != tc.want {
			t.Errorf("%s: numberInputPurpose(%+v) = %d, want %d", tc.name, tc.r, got, tc.want)
		}
	}
}

func TestNumberFieldAcceptsFractionWithinIntegralBounds(t *testing.T) {
	bounds := nativeui.NumberRange{Min: 0, Max: 1}
	if value, present, err := bounds.Parse("0.5"); err != nil || !present || value != 0.5 {
		t.Fatalf("Parse(0.5) = %v, %t, %v", value, present, err)
	}
	if got := numberInputPurpose(&bounds); got != inputPurposeNumber {
		t.Errorf("input purpose = %d, want %d", got, inputPurposeNumber)
	}
}

func TestNumberFieldGalleryAndValidation(t *testing.T) {
	c, r, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Number field")
	if v.Content.Route != "/gallery/number" || v.Content.Form == nil {
		t.Fatalf("number screen did not open: %+v", v.Content)
	}
	offset, ref := fieldOf(v.Content.Form, "offset"), fieldOf(v.Content.Form, "reference")
	if offset.Kind != "number" || offset.Number == nil || numberInputPurpose(offset.Number) != inputPurposeNumber ||
		ref.Kind != "number" || !ref.Disabled || ref.Number == nil || numberInputPurpose(ref.Number) != inputPurposeDigits || v.Content.Form.focusField() != "offset" {
		t.Fatalf("fields: offset=%+v ref=%+v focus=%q", offset, ref, v.Content.Form.focusField())
	}
	before := v.Content
	c.Edit(before.Level, "offset", "-1.")
	after := mapFrame(c.Frame(false)).Content
	if !sameShape(after, before) || after.Form.Version != before.Form.Version || valueOf(after.Form, "offset") != "-1." {
		t.Fatalf("typing changed shape/version/value: %+v", after.Form)
	}
	r.flush()
	c.Action(after.Level, "save")
	invalid := mapFrame(c.Frame(false)).Content
	if fl := fieldOf(invalid.Form, "offset"); fl.Error == "" || fl.Value != "-1." || !sameShape(invalid, before) {
		t.Fatalf("expected inline validation error for partial number: %+v", fl)
	}
	c.Edit(after.Level, "offset", "11")
	c.Action(after.Level, "save")
	if fl := fieldOf(mapFrame(c.Frame(false)).Content.Form, "offset"); !strings.Contains(fl.Error, "-10.5") || !strings.Contains(fl.Error, "10.5") {
		t.Fatalf("expected range error, got %+v", fl)
	}
	c.Edit(after.Level, "reference", "5")
	if got := valueOf(mapFrame(c.Frame(false)).Content.Form, "reference"); got != "0" {
		t.Fatalf("disabled number field changed to %q", got)
	}
	c.Edit(after.Level, "offset", "-2.5")
	c.Action(after.Level, "save")
	if fl := fieldOf(mapFrame(c.Frame(false)).Content.Form, "offset"); fl.Error != "" || fl.Value != "-2.5" {
		t.Fatalf("after save: %+v", fl)
	}
	c.Back()
	if got := valueOf(openGalleryRow(t, c, "Number field").Content.Form, "offset"); got != "-2.5" {
		t.Fatalf("reopened offset = %q, want -2.5", got)
	}
}

func TestSecureFieldStateMachine(t *testing.T) {
	st := newSecureFieldState(field{Key: "token", Label: "API token", Kind: nativeui.FieldSecureText})
	if st.visible() || !st.canToggle() || st.toggleLabel() != "Show API token" || st.toggleIcon() != iconViewReveal {
		t.Fatalf("initial secure state: %+v label=%q icon=%q", st, st.toggleLabel(), st.toggleIcon())
	}
	if !st.toggle() || !st.visible() || st.toggleLabel() != "Hide API token" || st.toggleIcon() != iconViewConceal {
		t.Fatalf("after toggle on: %+v label=%q icon=%q", st, st.toggleLabel(), st.toggleIcon())
	}
	mustErrIf(t, st.toggle() || st.visible(), "after toggle off: %+v", st)
	for name, reset := range map[string]func(*secureFieldState) bool{
		"navigate": (*secureFieldState).onNavigate, "window-hide": (*secureFieldState).onWindowHide,
		"accepted-action": (*secureFieldState).onAcceptedAction, "reset": (*secureFieldState).onReset,
	} {
		st.toggle()
		mustErrLogIf(t, !st.visible() || !reset(&st) || st.visible() || reset(&st), "%s: reset failed: %+v", name, st)
	}
	for _, spec := range []field{
		{Key: "d", Label: "Disabled", Kind: nativeui.FieldSecureText, Disabled: true},
		{Key: "r", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
	} {
		if locked := newSecureFieldState(spec); locked.canToggle() || locked.toggle() || locked.visible() {
			t.Errorf("locked field %q allowed reveal: %+v", spec.Key, locked)
		}
	}
	unnamed := newSecureFieldState(field{Key: "s", Kind: nativeui.FieldSecureText})
	if unnamed.toggleLabel() != "Show value" {
		t.Errorf("unnamed masked label = %q", unnamed.toggleLabel())
	}
	unnamed.toggle()
	if unnamed.toggleLabel() != "Hide value" {
		t.Errorf("unnamed revealed label = %q", unnamed.toggleLabel())
	}
}

func TestSecureTextFieldGalleryVolatileOnly(t *testing.T) {
	const secret = "blue kite"
	var commands []nativeui.Command
	c, r, dir := startGallery(t, func(next func(string) (string, error)) func(string) (string, error) {
		return func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErrf(t, json.Unmarshal([]byte(payload), &cmd), "decode command")
			commands = append(commands, cmd)
			return next(payload)
		}
	})
	v := openGalleryRow(t, c, "Secure text field")
	if v.Content.Route != "/gallery/secure-text" || v.Content.Form == nil || v.Content.Form.focusField() != "sample" {
		t.Fatalf("secure-text screen bad: %+v", v.Content)
	}
	if sample := fieldOf(v.Content.Form, "sample"); sample.Kind != nativeui.FieldSecureText || sample.Value != "" || !sample.Required {
		t.Fatalf("initial sample field: %+v", sample)
	}
	c.Action(v.Content.Level, "submit")
	emptySubmit := mapFrame(c.Frame(false))
	if fl := fieldOf(emptySubmit.Content.Form, "sample"); fl.Error != "Required." {
		t.Fatalf("empty submit error = %+v", fl)
	}
	before := emptySubmit.Content
	c.Edit(before.Level, "sample", secret)
	c.Edit(before.Level, "note", "draft note")
	edited := mapFrame(c.Frame(false)).Content
	mustErrIf(t, !sameShape(edited, before) || edited.Form.Version != before.Form.Version || valueOf(edited.Form, "sample") != secret,
		"editing secure field broke shape, version, or active widget value")
	if state, ok := c.State(before.Level); !ok || state.Values["sample"] != "" {
		t.Fatalf("controller ScreenState exposed secure input in draft values: %+v", state)
	}
	r.flush()
	r.keep = "keep"
	c.Back()
	if r.asked != 1 || c.Depth() != 1 {
		t.Fatalf("expected leave prompt and return to list: asked=%d depth=%d", r.asked, c.Depth())
	}
	mustErr(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if data, rErr := os.ReadFile(path); rErr != nil {
			return rErr
		} else if strings.Contains(string(data), secret) {
			t.Errorf("secret leaked into persisted file %s", filepath.Base(path))
		}
		return nil
	}))
	reopened := openGalleryRow(t, c, "Secure text field")
	if valueOf(reopened.Content.Form, "sample") != "" || valueOf(reopened.Content.Form, "note") != "draft note" {
		t.Fatalf("reopened values: sample=%q note=%q", valueOf(reopened.Content.Form, "sample"), valueOf(reopened.Content.Form, "note"))
	}
	versionBefore := reopened.Content.Form.Version
	c.Edit(reopened.Content.Level, "sample", secret)
	c.Action(reopened.Content.Level, "submit")
	afterSubmit := mapFrame(c.Frame(false))
	if afterSubmit.Status != "Sample received." || afterSubmit.Content.Form.Version == versionBefore || valueOf(afterSubmit.Content.Form, "sample") != "" {
		t.Fatalf("accepted action failed to reset secure field: status=%q ver=%d->%d val=%q", afterSubmit.Status, versionBefore, afterSubmit.Content.Form.Version, valueOf(afterSubmit.Content.Form, "sample"))
	}
	var sawCheckpoint, sawSubmit bool
	for _, cmd := range commands {
		val, present := cmd.Values["sample"]
		switch {
		case cmd.Kind == "checkpoint":
			sawCheckpoint = true
			if present {
				t.Error("checkpoint transmitted secure text value")
			}
		case cmd.Kind == "action" && cmd.Action == "submit" && val == secret:
			sawSubmit = true
		case cmd.Kind == "action":
		default:
			if present {
				t.Errorf("command %s transmitted secure text value", cmd.Kind)
			}
		}
	}
	mustErrIf(t, !sawCheckpoint || !sawSubmit, "expected both checkpoint and explicit submit: checkpoint=%v submit=%v", sawCheckpoint, sawSubmit)
}

func TestSliderSnappingFormattingAndGating(t *testing.T) {
	gain := sliderSpecFromRange(nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -12, Max: 12}, Step: 3})
	if gain.digits() != 0 {
		t.Fatalf("integer slider digits = %d, want 0", gain.digits())
	}
	for _, tc := range []struct {
		raw, wantVal float64
		wantText     string
	}{
		{-100, -12, "-12"}, {-12, -12, "-12"}, {-10.5, -9, "-9"}, {-5, -6, "-6"}, {-1.5, 0, "0"},
		{-0.0, 0, "0"}, {1.5, 3, "3"}, {8, 9, "9"}, {12, 12, "12"}, {999, 12, "12"}, {math.NaN(), -12, "-12"},
	} {
		if val, text := gain.snap(tc.raw); val != tc.wantVal || text != tc.wantText {
			t.Errorf("gain.snap(%v) = (%v, %q), want (%v, %q)", tc.raw, val, text, tc.wantVal, tc.wantText)
		}
	}
	extreme := sliderSpecFromRange(nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 1})
	if val, text := extreme.snap(-40000); val != -32768 || text != "-32768" {
		t.Errorf("extreme min = (%v, %q)", val, text)
	}
	if val, text := extreme.snap(40000); val != 32767 || text != "32767" {
		t.Errorf("extreme max = (%v, %q)", val, text)
	}
	dec := sliderSpec{Min: -1.0, Max: 1.0, Step: 0.25}
	if dec.digits() != 2 {
		t.Fatalf("decimal slider digits = %d, want 2", dec.digits())
	}
	for _, tc := range []struct {
		raw, wantVal float64
		wantText     string
	}{{-2.0, -1.0, "-1.00"}, {-0.125, 0.0, "0.00"}, {0.3, 0.25, "0.25"}, {0.375, 0.5, "0.50"}, {1.5, 1.0, "1.00"}} {
		if val, text := dec.snap(tc.raw); val != tc.wantVal || text != tc.wantText {
			t.Errorf("dec.snap(%v) = (%v, %q), want (%v, %q)", tc.raw, val, text, tc.wantVal, tc.wantText)
		}
	}
	if val, text := gain.parseOrSnap("bad"); val != -12 || text != "-12" {
		t.Errorf("parseOrSnap invalid = (%v, %q)", val, text)
	}
	if val, text := gain.parseOrSnap("8"); val != 9 || text != "9" {
		t.Errorf("parseOrSnap off-step = (%v, %q)", val, text)
	}
	for _, d := range []bool{false, true} {
		for _, b := range []bool{false, true} {
			for _, m := range []bool{false, true} {
				if got := sliderCanEdit(d, b, m); got != (!d && !b && !m) {
					t.Errorf("sliderCanEdit(%v,%v,%v) = %v", d, b, m, got)
				}
			}
		}
	}
}

func TestSliderGalleryAndDraft(t *testing.T) {
	c, r, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Slider")
	if v.Content.Route != "/gallery/slider" || v.Content.Form == nil {
		t.Fatalf("slider screen did not open: %+v", v.Content)
	}
	gain, ref := fieldOf(v.Content.Form, "gain"), fieldOf(v.Content.Form, "reference")
	mustErrIf(t, gain.Kind != "slider" || gain.Slider == nil || gain.Slider.Min != -12 || gain.Slider.Max != 12 || gain.Slider.Step != 3 || gain.Value != "0" ||
		ref.Kind != "slider" || !ref.Disabled || ref.Value != "0",
		"slider fields: gain=%+v ref=%+v", gain, ref)
	before := v.Content
	c.Edit(before.Level, "gain", "4")
	c.Edit(before.Level, "gain", "3.0")
	c.Edit(before.Level, "reference", "9")
	if got := mapFrame(c.Frame(false)).Content.Form; valueOf(got, "gain") != "0" || valueOf(got, "reference") != "0" {
		t.Fatalf("rejected slider edits mutated state: %+v", got)
	}
	_, snapped := gain.Slider.snap(8)
	c.Edit(before.Level, "gain", snapped)
	edited := mapFrame(c.Frame(false)).Content
	if !sameShape(edited, before) || edited.Form.Version != before.Form.Version || valueOf(edited.Form, "gain") != "9" {
		t.Fatalf("slider edit: %+v", edited.Form)
	}
	r.flush()
	r.keep = "keep"
	c.Back()
	reopened := openGalleryRow(t, c, "Slider")
	if valueOf(reopened.Content.Form, "gain") != "9" {
		t.Fatalf("restored slider draft = %q, want 9", valueOf(reopened.Content.Form, "gain"))
	}
	c.Edit(reopened.Content.Level, "gain", "12")
	c.Action(reopened.Content.Level, "save")
	c.Back()
	if final := openGalleryRow(t, c, "Slider").Content.Form; valueOf(final, "gain") != "12" || valueOf(final, "reference") != "0" {
		t.Fatalf("persisted slider values: %+v", final.Fields)
	}
}

func TestProgressMappingClampingAndGallery(t *testing.T) {
	if got := mapProgress(nil); got != nil {
		t.Fatalf("mapProgress(nil) = %+v, want nil", got)
	}
	for _, tc := range []struct {
		name string
		in   nativeui.Progress
		want progressView
	}{
		{"zero", nativeui.Progress{Label: "Copying", Value: 0, Max: 4}, progressView{Label: "Copying", Fraction: 0}},
		{"half", nativeui.Progress{Label: "Copying", Value: 2, Max: 4}, progressView{Label: "Copying", Fraction: 0.5}},
		{"full", nativeui.Progress{Label: "Copying", Value: 4, Max: 4}, progressView{Label: "Copying", Fraction: 1}},
		{"below zero", nativeui.Progress{Label: "Copying", Value: -3, Max: 4}, progressView{Label: "Copying", Fraction: 0}},
		{"above max", nativeui.Progress{Label: "Copying", Value: 9, Max: 4}, progressView{Label: "Copying", Fraction: 1}},
		{"zero max", nativeui.Progress{Label: "Working", Value: 0, Max: 0}, progressView{Label: "Working", Indeterminate: true}},
		{"negative max", nativeui.Progress{Label: "Working", Value: 5, Max: -1}, progressView{Label: "Working", Indeterminate: true}},
	} {
		if got := mapProgress(&tc.in); got == nil || *got != tc.want {
			t.Errorf("%s: mapProgress(%+v) = %+v, want %+v", tc.name, tc.in, got, tc.want)
		}
	}
	a := content{Key: "1", Route: "/p", Progress: &progressView{Label: "Step 1", Fraction: 0.25}}
	b := content{Key: "1", Route: "/p", Progress: &progressView{Label: "Step 2", Indeterminate: true}}
	mustErrLogIf(t, !sameShape(a, b) || sameShape(a, content{Key: "1", Route: "/p"}), "progress shape invariant broken")
	c, _, _ := startGallery(t, nil)
	v := openGalleryRow(t, c, "Progress indicator")
	initial := v.Content
	mustErrIf(t, initial.Route != "/gallery/progress" || initial.Progress == nil || initial.Progress.Label != "Files copied" || initial.Progress.Fraction != 0 || initial.Progress.Indeterminate,
		"initial progress: %+v", initial)
	for _, want := range []float64{0.25, 0.5, 0.75, 1.0, 0.0} {
		c.Action(initial.Level, "advance")
		next := mapFrame(c.Frame(false)).Content
		mustErrIf(t, next.Key != initial.Key || !sameShape(next, initial) || next.Progress == nil || next.Progress.Fraction != want || next.Progress.Indeterminate,
			"progress after advance = %+v, want %v", next.Progress, want)
	}
	c.Back()
	if back := mapFrame(c.Frame(false)).Content; back.Progress != nil {
		t.Fatalf("progress did not clear after leaving screen: %+v", back.Progress)
	}
}

func TestGTKLegacyHelloDowngrade(t *testing.T) {
	c, _ := runLegacyDowngrade(t, []nativeui.Capability{
		nativeui.CapabilityNumberField, nativeui.CapabilitySecureTextField, nativeui.CapabilitySlider, nativeui.CapabilityProgress,
	}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Legacy Home", Text: "Compatible"}, nil
	}})
	if v := mapFrame(c.Frame(false)); v.Title != "Legacy Home" || v.Content.Text != "Compatible" {
		t.Fatalf("unexpected screen after downgrade: %+v", v)
	}
}

func TestCustomFormReadOnlyAndFocusGuards(t *testing.T) {
	_, _, bound := makeBoundApp(t, "Custom", "dev.example.custom", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Custom Controls", Progress: &nativeui.Progress{Label: "Syncing", Value: 2, Max: 5},
				Actions: []nativeui.Action{{ID: "apply", Label: "Apply", Primary: true}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "ro_secret", Label: "Locked token", Kind: nativeui.FieldSecureText, ReadOnly: true},
					{Key: "dis_secret", Label: "Disabled token", Kind: nativeui.FieldSecureText, Disabled: true},
					{Key: "count", Label: "Count", Kind: "number", Number: &nativeui.NumberRange{Min: 0, Max: 100}},
					{Key: "dis_num", Label: "Fixed count", Kind: "number", Value: "5", Disabled: true, Number: &nativeui.NumberRange{Min: 0, Max: 10}},
					{Key: "level", Label: "Level", Kind: "slider", Value: "10", Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: 0, Max: 20}, Step: 5}},
				}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"apply": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Announcement: "Applied " + req.Values["count"] + "/" + req.Values["level"]}, nil
		}},
	})
	r := &recorder{}
	c := nativeframe.NewController(renderer, bound, r, inlineRun)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("custom start failed: alerts=%v", r.alerts)
	}
	v := mapFrame(c.Frame(false))
	if v.Content.Progress == nil || v.Content.Progress.Label != "Syncing" || v.Content.Progress.Fraction != 0.4 {
		t.Fatalf("progress = %+v", v.Content.Progress)
	}
	if key := v.Content.Form.focusField(); key != "count" {
		t.Errorf("focus = %q, want count", key)
	}
	mustErrLogIf(t, numberInputPurpose(fieldOf(v.Content.Form, "count").Number) != inputPurposeNumber, "unexpected number field purpose")
	c.Edit(0, "ro_secret", "nope")
	c.Edit(0, "dis_secret", "nope")
	c.Edit(0, "dis_num", "9")
	c.Edit(0, "count", "42")
	c.Edit(0, "level", "15")
	after := mapFrame(c.Frame(false)).Content.Form
	if valueOf(after, "ro_secret") != "" || valueOf(after, "dis_secret") != "" || valueOf(after, "dis_num") != "5" || valueOf(after, "count") != "42" || valueOf(after, "level") != "15" ||
		!fieldOf(after, "ro_secret").ReadOnly || !fieldOf(after, "dis_secret").Disabled || !fieldOf(after, "dis_num").Disabled {
		t.Fatalf("after edits: %+v", after.Fields)
	}
	c.Action(0, "apply")
	if got := mapFrame(c.Frame(false)).Status; got != "Applied 42/15" {
		t.Fatalf("action status = %q, want Applied 42/15", got)
	}
}

func menuFixture(t *testing.T, run nativeframe.Runner) (*nativeframe.Controller, *recorder, *framefixture.Fixture) {
	t.Helper()
	f := framefixture.New(t)
	f.AppMenu = func(s nativeui.Screen) []nativeui.MenuGroup {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuGroup{
				{Label: "File_Menu", Entries: []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}, {ActionID: "share", Label: "Share_list"}}},
				{Label: "Help", Entries: []nativeui.MenuEntry{{ActionID: "about", Label: "About"}}},
			}
		case "Note":
			return []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "copy", Label: "Copy note"}, {ActionID: "save", Label: "Save note"}}}}
		case "Rows":
			return []nativeui.MenuGroup{{Label: "Rows", Entries: []nativeui.MenuEntry{{ActionID: "count", Label: "Count"}, {ActionID: "sheet", Label: "Open sheet"}}}}
		}
		return nil
	}
	r := &recorder{}
	app := nativeframe.App{Name: "Fixture", ID: "dev.gofastr.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	if run == nil {
		run = inlineRun
	}
	c := nativeframe.NewController(renderer, app, r, run)
	c.Start(t.TempDir())
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("start: alerts %v", r.alerts)
	}
	return c, r, f
}

func TestAppMenuWireJSONKeys(t *testing.T) {
	raw, err := json.Marshal(nativeui.Screen{
		Route: "/notes/1", Title: "Note",
		Actions: []nativeui.Action{{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"}},
		AppMenu: []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Save note"}}}},
	})
	mustErr(t, err)
	var decoded map[string]any
	mustErr(t, json.Unmarshal(raw, &decoded))
	groups, _ := decoded["appMenu"].([]any)
	group, _ := groups[0].(map[string]any)
	entries, _ := group["entries"].([]any)
	entry, _ := entries[0].(map[string]any)
	actions, _ := decoded["actions"].([]any)
	act, _ := actions[0].(map[string]any)
	mustErrIf(t, len(groups) != 1 || group["label"] != "File" || len(entries) != 1 || entry["actionId"] != "save" || entry["label"] != "Save note" || len(actions) != 1 || act["shortcut"] != "Ctrl+S",
		"malformed wire keys: %s", raw)
}

func TestProjectAppMenuOrderShortcutsAndFiltering(t *testing.T) {
	c, _, _ := menuFixture(t, nil)
	m := mapFrame(c.Frame(false)).AppMenu
	mustErrIf(t, !m.visible() || !m.Enabled || m.Level != 0 || len(m.Groups) != 2 || m.Groups[0].Label != "File_Menu" || escapeGTKMenuLabel(m.Groups[0].Label) != "File__Menu",
		"root app menu: %+v", m)
	wantG0 := []menuEntry{{ActionID: "new", Label: "New note", Shortcut: "Ctrl+N", Accel: "<Control>n"}, {ActionID: "share", Label: "Share_list", Shortcut: "Ctrl+S", Accel: "<Control>s"}}
	if !slices.Equal(m.Groups[0].Entries, wantG0) || escapeGTKMenuLabel(m.Groups[0].Entries[1].Label) != "Share__list" ||
		m.Groups[1].Label != "Help" || !slices.Equal(m.Groups[1].Entries, []menuEntry{{ActionID: "about", Label: "About"}}) {
		t.Errorf("groups mismatch: %+v", m.Groups)
	}
	c.OpenTab(1)
	if hidden := mapFrame(c.Frame(false)).AppMenu; hidden.visible() || len(hidden.Groups) != 0 {
		t.Fatalf("settings tab should hide menu bar: %+v", hidden)
	}
	synthetic := nativeframe.Frame{Panes: []nativeframe.PaneView{
		{Key: "list", Level: 0, Commands: []nativeframe.ActionView{{ID: "new", Label: "New"}}},
		{
			Key: "detail", Level: 1,
			Primary: &nativeframe.ActionView{ID: "save", Label: "Save", Primary: true, Shortcut: "Ctrl+S"},
			More:    []nativeframe.ActionView{{ID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E"}, {ID: "badchord", Label: "Bad", Shortcut: "Ctrl+C"}},
			AppMenu: []nativeui.MenuGroup{
				{Label: "   ", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Blank group"}}},
				{Label: "File\n", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Control group"}}},
				{Label: "File", Entries: []nativeui.MenuEntry{
					{ActionID: "undeclared", Label: "Ghost"}, {ActionID: "save", Label: "Save\tCtrl+S"}, {ActionID: "save", Label: "Save"},
					{ActionID: "save", Label: "Duplicate save"}, {ActionID: "export", Label: "Export"}, {ActionID: "badchord", Label: "Bad"},
				}},
				{Label: " File ", Entries: []nativeui.MenuEntry{{ActionID: "export", Label: "Dup group"}}},
				{Label: "Empty", Entries: []nativeui.MenuEntry{{ActionID: "missing", Label: "Missing"}}},
			},
		},
	}}
	projected := projectAppMenu(synthetic, menuState{HasController: true})
	wantEntries := []menuEntry{
		{ActionID: "save", Label: "Save", Shortcut: "Ctrl+S", Accel: "<Control>s"},
		{ActionID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E", Accel: "<Control><Shift>e"},
		{ActionID: "badchord", Label: "Bad"},
	}
	mustErrIf(t, projected.Key != "detail" || projected.Level != 1 || len(projected.Groups) != 1 || projected.Groups[0].Label != "File" || !slices.Equal(projected.Groups[0].Entries, wantEntries),
		"projected detail menu: %+v", projected)
	if gated := projectAppMenu(synthetic, menuState{HasController: true, Busy: true}); gated.Enabled || !gated.Groups[0].Entries[0].Disabled || !projected.sameStructure(gated) {
		t.Fatalf("busy menu should stay structurally identical while disabled: %+v", gated)
	}
	perEntry := projected
	perEntry.Groups = []menuGroup{{Label: "File", Entries: slices.Clone(projected.Groups[0].Entries)}}
	perEntry.Groups[0].Entries[0].Disabled = true
	mustErrLogIf(t, projected.sameStructure(perEntry), "per-entry disabled change should invalidate menu structure")
}

func TestParseShortcutAndKeyEventMatching(t *testing.T) {
	for _, tc := range []struct {
		input, canonical, accel string
		keyval, state           uint32
		mismatch                []keyEvent
	}{
		{"Ctrl+S", "Ctrl+S", "<Control>s", 's', gdkControlMask, []keyEvent{{Keyval: 's'}, {Keyval: 's', State: gdkControlMask | gdkShiftMask}, {Keyval: 's', State: gdkControlMask | gdkAltMask}, {Keyval: 'n', State: gdkControlMask}}},
		{"ctrl+s", "Ctrl+S", "<Control>s", 'S', gdkControlMask | gdkLockMask, nil},
		{"Ctrl+Shift+P", "Ctrl+Shift+P", "<Control><Shift>p", 'P', gdkControlMask | gdkShiftMask | (1 << 4), []keyEvent{{Keyval: 'p', State: gdkControlMask}, {Keyval: 'p', State: gdkShiftMask}}},
		{"control+shift+n", "Ctrl+Shift+N", "<Control><Shift>n", 'N', gdkControlMask | gdkShiftMask, nil},
		{"Alt+Left", "Alt+Left", "<Alt>Left", gdkKeyLeft, gdkAltMask, []keyEvent{{Keyval: gdkKeyLeft}, {Keyval: gdkKeyRight, State: gdkAltMask}}},
		{"alt+pageup", "Alt+Page_Up", "<Alt>Page_Up", gdkKeyPageUp, gdkAltMask, nil},
		{"F1", "F1", "F1", gdkKeyF1, 0, []keyEvent{{Keyval: gdkKeyF1, State: gdkControlMask}}},
		{"f12", "F12", "F12", gdkKeyF12, 0, nil},
		{"Ctrl+F5", "Ctrl+F5", "<Control>F5", gdkKeyF1 + 4, gdkControlMask, nil},
		{"Shift+F10", "Shift+F10", "<Shift>F10", gdkKeyF1 + 9, gdkShiftMask, nil},
	} {
		parsed, ok := parseShortcut(tc.input)
		if !ok || parsed.Canonical != tc.canonical || parsed.Accel != tc.accel || !parsed.matchesKeyEvent(tc.keyval, tc.state) {
			t.Fatalf("parseShortcut(%q) = %+v ok=%v", tc.input, parsed, ok)
		}
		for _, bad := range tc.mismatch {
			if parsed.matchesKeyEvent(bad.Keyval, bad.State) {
				t.Errorf("parseShortcut(%q) unexpectedly matched %+v", tc.input, bad)
			}
		}
	}
	for _, chord := range []string{
		"", " ", "S", "Shift+S", "Ctrl+", "+S", "Ctrl++S", "Ctrl+ S", "Ctrl+N Ctrl+P",
		"Ctrl+Ctrl+S", "Ctrl+Alt+S", "Ctrl+Alt+F1", "Win+S", "Super+S", "Meta+S",
		"Ctrl+Tab", "Alt+Tab", "Left", "Ctrl+Left", "Return", "Escape", "F0", "F01", "F13",
		"Ctrl+A", "Ctrl+C", "Ctrl+H", "Ctrl+I", "Ctrl+J", "Ctrl+M", "Ctrl+V", "Ctrl+X", "Ctrl+Y", "Ctrl+Z",
		"Ctrl+Shift+A", "Ctrl+Shift+C", "Ctrl+Shift+V", "Ctrl+Shift+X", "Ctrl+Shift+Z", "ctrl+c", "ctrl+v", "ctrl+z",
	} {
		if parsed, ok := parseShortcut(chord); ok {
			t.Errorf("parseShortcut(%q) unexpectedly accepted: %+v", chord, parsed)
		}
	}
}

func TestTextEditingChordsArePreservedInEditableFocus(t *testing.T) {
	for _, ev := range []keyEvent{
		{Keyval: 'c', State: gdkControlMask}, {Keyval: 'v', State: gdkControlMask}, {Keyval: 'x', State: gdkControlMask}, {Keyval: 'a', State: gdkControlMask},
		{Keyval: 'z', State: gdkControlMask}, {Keyval: 'y', State: gdkControlMask}, {Keyval: 'Z', State: gdkControlMask | gdkShiftMask}, {Keyval: 'h', State: gdkControlMask},
		{Keyval: 'i', State: gdkControlMask}, {Keyval: 'j', State: gdkControlMask}, {Keyval: 'm', State: gdkControlMask}, {Keyval: gdkKeyBackSpace, State: gdkControlMask},
		{Keyval: gdkKeyDelete, State: gdkControlMask}, {Keyval: gdkKeyLeft, State: gdkControlMask}, {Keyval: gdkKeyInsert, State: gdkShiftMask}, {Keyval: gdkKeyDelete, State: gdkShiftMask},
	} {
		mustErrLogIf(t, !isTextEditingChord(ev.Keyval, ev.State), "isTextEditingChord(%+v) = false, want true", ev)
	}
	for _, ev := range []keyEvent{{Keyval: 's', State: gdkControlMask}, {Keyval: 'S', State: gdkControlMask | gdkShiftMask}, {Keyval: 'n', State: gdkControlMask}, {Keyval: gdkKeyF1 + 4}} {
		mustErrLogIf(t, isTextEditingChord(ev.Keyval, ev.State), "isTextEditingChord(%+v) = true, want false", ev)
	}
}

func TestAppMenuDispatchGuardsAndEndToEndSave(t *testing.T) {
	var held func() func()
	hold := false
	c, _, f := menuFixture(t, func(work func() func()) {
		if hold {
			held = work
		} else {
			work()()
		}
	})
	ready := menuState{HasController: true}
	frame := c.Frame(false)
	rootMenu := projectAppMenu(frame, ready)
	for _, tc := range []struct {
		name, actionID string
		mutate         func(*appMenu, *menuState)
	}{
		{"empty action", "", nil}, {"undeclared action", "ghost", nil},
		{"no controller", "new", func(_ *appMenu, st *menuState) { st.HasController = false }},
		{"closing", "new", func(_ *appMenu, st *menuState) { st.Closing = true }},
		{"busy", "new", func(_ *appMenu, st *menuState) { st.Busy = true }},
		{"sheet", "new", func(_ *appMenu, st *menuState) { st.Sheet = true }},
		{"presentation", "new", func(_ *appMenu, st *menuState) { st.Present = true }},
		{"dialog", "new", func(_ *appMenu, st *menuState) { st.Dialog = true }},
		{"reconciling", "new", func(_ *appMenu, st *menuState) { st.Reconciling = true }},
		{"disabled menu", "new", func(m *appMenu, _ *menuState) { m.Enabled = false }},
		{"disabled entry", "new", func(m *appMenu, _ *menuState) {
			m.Groups = []menuGroup{{Label: m.Groups[0].Label, Entries: slices.Clone(m.Groups[0].Entries)}}
			m.Groups[0].Entries[0].Disabled = true
		}},
		{"stale pane key", "new", func(m *appMenu, _ *menuState) { m.Key = "stale" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st := rootMenu, ready
			if tc.mutate != nil {
				tc.mutate(&m, &st)
			}
			if _, _, ok := m.resolveAction(frame, tc.actionID, st); ok {
				t.Fatalf("resolveAction unexpectedly allowed %q", tc.actionID)
			}
		})
	}
	mustErrIf(t, !dispatchAppMenu(c, rootMenu, frame, "new", ready), "File > New note did not dispatch")
	editorFrame := c.Frame(false)
	if editorFrame.Panes[0].Route != "/notes/new" || dispatchAppMenu(c, rootMenu, editorFrame, "new", ready) {
		t.Fatalf("editor route/stale guard failed: %q", editorFrame.Panes[0].Route)
	}
	editorMenu := projectAppMenu(editorFrame, ready)
	c.Edit(editorFrame.Panes[0].Level, "title", "Packing list")
	c.Edit(editorFrame.Panes[0].Level, "body", "boots\nsocks")
	if !dispatchAppMenu(c, editorMenu, c.Frame(false), "save", ready) || len(f.Saved) != 1 || f.Saved[0]["title"] != "Packing list" || f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("save failed: %v", f.Saved)
	}
	c.OpenTab(2)
	rowsFrame := c.Frame(false)
	rowsMenu := projectAppMenu(rowsFrame, ready)
	hold = true
	mustErrIf(t, !dispatchAppMenu(c, rowsMenu, rowsFrame, "sheet", ready), "Rows > Open sheet did not dispatch")
	busyState := menuState{HasController: true, Busy: c.Busy()}
	if busyMenu := projectAppMenu(c.Frame(false), busyState); busyMenu.Enabled || dispatchAppMenu(c, rowsMenu, c.Frame(false), "count", busyState) {
		t.Fatal("menu dispatched while command was pending")
	}
	hold = false
	held()()
	sheetFrame := c.Frame(false)
	sheetState := menuState{HasController: true, Sheet: sheetFrame.Sheet != nil}
	if sheetMenu := projectAppMenu(sheetFrame, sheetState); sheetMenu.Enabled || dispatchAppMenu(c, rowsMenu, sheetFrame, "count", sheetState) {
		t.Fatal("menu dispatched while modal sheet owned the window")
	}
	c.CloseSheet()
	afterSheet := c.Frame(false)
	restoredMenu := projectAppMenu(afterSheet, ready)
	if !restoredMenu.Enabled || !dispatchAppMenu(c, restoredMenu, afterSheet, "count", ready) || f.Counted != "[]" {
		t.Fatalf("menu did not recover after sheet closed: enabled=%v counted=%q", restoredMenu.Enabled, f.Counted)
	}
}

func TestFocusScopedShortcutDispatch(t *testing.T) {
	c, _, f := menuFixture(t, nil)
	ready := menuState{HasController: true}
	c.OpenRow(0, 1)
	wide := c.Frame(true)
	mustErrIf(t, len(wide.Panes) != 2, "expected 2 panes in wide frame, got %d", len(wide.Panes))
	ctrlS := keyEvent{Keyval: 's', State: gdkControlMask}
	ctrlShiftS := keyEvent{Keyval: 'S', State: gdkControlMask | gdkShiftMask}
	for _, blocked := range []focusContext{
		{Kind: focusSidebar}, {Kind: focusMenuBar}, {Kind: focusWindow}, {Kind: focusNone},
		{Kind: focusPane, PaneIndex: 2}, {Kind: focusEditable, PaneIndex: 1, IMPreedit: true}, {Kind: focusPane, PaneIndex: 0, PopupOpen: true},
	} {
		mustErrIf(t, dispatchShortcut(c, wide, ctrlS, blocked, ready), "shortcut dispatched for blocked focus %+v", blocked)
	}
	mustErrIf(t, dispatchShortcut(c, wide, ctrlShiftS, focusContext{Kind: focusEditable, PaneIndex: 1}, ready), "Ctrl+Shift+S unexpectedly matched Ctrl+S")
	if !dispatchShortcut(c, wide, ctrlS, focusContext{Kind: focusPane, PaneIndex: 0}, ready) || len(f.Saved) != 0 || !strings.Contains(c.Frame(true).Status, "Sharing is not available") {
		t.Fatalf("pane 0 shortcut failed: saved=%v status=%q", f.Saved, c.Frame(true).Status)
	}
	c.Edit(wide.Panes[1].Level, "body", "latest draft")
	mustErrIf(t, dispatchShortcut(c, c.Frame(true), keyEvent{Keyval: 'c', State: gdkControlMask}, focusContext{Kind: focusEditable, PaneIndex: 1}, ready),
		"Ctrl+C was hijacked inside editable text view")
	if !dispatchShortcut(c, c.Frame(true), ctrlS, focusContext{Kind: focusEditable, PaneIndex: 1}, ready) || len(f.Saved) != 1 || f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("pane 1 Ctrl+S failed: saved=%v", f.Saved)
	}
	c.OpenTab(2)
	mustErrIf(t, !dispatchShortcut(c, c.Frame(false), ctrlShiftS, focusContext{Kind: focusEditable, PaneIndex: 0}, ready), "Ctrl+Shift+S did not open sheet")
	sheetFrame := c.Frame(false)
	mustErrIf(t, sheetFrame.Sheet == nil, "expected sheet to be open")
	sheetState := menuState{HasController: true, Sheet: true}
	mustErrIf(t, dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusPane, PaneIndex: 0}, sheetState) ||
		dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusEditable, PaneIndex: 0}, sheetState),
		"shortcut ran on main pane behind modal sheet")
	for _, blockedState := range []menuState{
		{HasController: true, Sheet: true, Present: true}, {HasController: true, Sheet: true, Dialog: true},
		{HasController: true, Sheet: true, Busy: true}, {HasController: true, Sheet: true, Closing: true},
		{HasController: true, Sheet: true, Reconciling: true},
	} {
		mustErrIf(t, dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusSheetEditable}, blockedState), "sheet shortcut dispatched under blocked state %+v", blockedState)
	}
	mustErrIf(t, dispatchShortcut(c, sheetFrame, keyEvent{Keyval: 'v', State: gdkControlMask}, focusContext{Kind: focusSheetEditable}, sheetState),
		"Ctrl+V was hijacked in sheet entry")
	c.Edit(sheetFrame.Sheet.Pane.Level, "name", "Errands")
	mustErrIf(t, !dispatchShortcut(c, c.Frame(false), ctrlS, focusContext{Kind: focusSheetEditable}, sheetState), "sheet Ctrl+S did not commit the sheet")
	if after := c.Frame(false); after.Sheet != nil || f.Applied["name"] != "Errands" || f.Counted != "" {
		t.Fatalf("after sheet Ctrl+S: sheet=%+v applied=%v counted=%q", after.Sheet, f.Applied, f.Counted)
	}
}

func TestSecondaryWindowRoutes(t *testing.T) {
	var sessions windowSessions
	for _, route := range []string{"", "detail", "//host", "/a//b", "/a/..", "/{id}", "/x?y", "/x#y", "/x\\y", "/%2f", "/x\n"} {
		if _, err := sessions.reserve(route, 1); err == nil {
			t.Errorf("accepted %q", route)
		}
	}
	for i := 1; i <= maxSecondaryWindows; i++ {
		if id, err := sessions.reserve(fmt.Sprintf("/%d", i), uintptr(i)); err != nil || id != uintptr(i) {
			t.Fatalf("window %d: id %d, error %v", i, id, err)
		}
	}
	if id, err := sessions.reserve("/1", 99); id != 1 || err != nil {
		t.Fatalf("reuse at limit: id %d, error %v", id, err)
	}
	if _, err := sessions.reserve("/extra", 99); err == nil {
		t.Fatal("opened past the limit")
	}
	delete(sessions.routes, "/1")
	if id, err := sessions.reserve("/extra", 99); id != 99 || err != nil {
		t.Fatalf("released slot: id %d, error %v", id, err)
	}
}

type windowFixture struct {
	App
	rt            *nativeui.Runtime
	starts, stops int
}

func newWindowFixture(t *testing.T) *windowFixture {
	t.Helper()
	editor := func(path, key, target string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: key, Form: &nativeui.Form{
				Fields: []nativeui.Field{{Kind: "text", Key: "body", Label: "Body"}}, Draft: &nativeui.Draft{Key: key}},
				Actions:        []nativeui.Action{{ID: "window", Label: "Open window", WindowRoute: target, Shortcut: "Ctrl+B"}, {ID: "sheet", Label: "Show sheet"}, {ID: "import", Label: "Import"}},
				AppMenu:        []nativeui.MenuGroup{{Label: "Window", Entries: []nativeui.MenuEntry{{ActionID: "window", Label: "Open window"}}}},
				FileDropAction: "import",
			}, nil
		}, Actions: map[string]nativeui.Handle{
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/info"}}, nil
			},
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		}}
	}
	app, err := nativeui.New("/", editor("/", "Main", "/draft"), editor("/draft", "Draft", "/info"),
		nativeui.Route{Path: "/info", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Information", Text: "Details"}, nil
		}})
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	var tick atomic.Int64
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts, IdleTimeout: time.Second, Now: func() time.Time { return time.Unix(tick.Add(2), 0) }})
	mustErr(t, err)
	f := &windowFixture{rt: rt}
	f.App = App{Name: "Windows", ID: "dev.gofastr.windows", Root: app.Root,
		Start:   func(string) error { f.starts++; return nil },
		Stop:    func() error { f.stops++; return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	return f
}

type windowSurface struct {
	surface
	route, choice string
	prompts       int
}

func (s *windowSurface) OpenWindow(route string) { s.route = route }

func (s *windowSurface) Ask(_ nativeframe.LeavePrompt, answer func(string)) {
	s.prompts++
	answer(s.choice)
}

func TestSecondaryWindowSessions(t *testing.T) {
	f := newWindowFixture(t)
	var sessions windowSessions
	controller := func(s *windowSurface) *nativeframe.Controller {
		return nativeframe.NewController(rendererFor(true), sessions.controllerApp(f.App), s, func(work func() func()) { work()() })
	}
	a, b := &windowSurface{}, &windowSurface{}
	main, child := controller(a), controller(b)
	main.Start(t.TempDir())
	main.Edit(0, "body", "primary")
	main.Action(0, "missing")
	mustErrIf(t, a.route != "", "an undeclared action opened a window")
	main.Action(0, "window")
	mustErrIf(t, a.route != "/draft", "route %q, alerts %v", a.route, a.alerts)
	child.Connect(a.route, func(err error) { mustErr(t, err) })
	child.Action(0, "window")
	mustErrIf(t, b.route != "/info", "secondary window could not open a declared route")
	snapshot := f.rt.Inspect()
	mustErrIf(t, len(snapshot.Sessions) != 2 || len(snapshot.Connections) != 2, "idle connections: %+v", snapshot)
	for _, conn := range snapshot.Connections {
		mustErrIf(t, conn.Renderer != "gtk" || conn.Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable, "hello: %+v", conn)
	}
	for _, route := range []string{"/missing", "/draft"} {
		other := controller(&windowSurface{})
		other.Connect(route, func(err error) { mustErrLogIf(t, err == nil, "accepted missing or already owned draft %s", route) })
		mustErr(t, other.Shutdown())
	}
	child.Edit(0, "body", "secondary")
	closed := false
	child.Close(func() { closed = true })
	mustErrIf(t, closed || b.prompts != 1 || a.prompts != 0, "Keep Editing did not protect just the secondary draft")
	b.choice = "keep"
	child.Close(func() { closed = true })
	mustErrIf(t, !closed || child.Shutdown() != nil, "could not keep and close the draft")
	state, _ := main.State(0)
	mustErrIf(t, !state.Dirty || state.Values["body"] != "primary" || len(f.rt.Inspect().Connections) != 1, "primary changed: %+v", state)
	restored := controller(b)
	restored.Connect("/draft", func(err error) { mustErr(t, err) })
	if state, _ := restored.State(0); !state.Dirty || state.Values["body"] != "secondary" {
		t.Fatalf("restored: %+v", state)
	}
	a.choice = "discard"
	main.Close(func() { mustErr(t, main.Shutdown()) })
	mustErrIf(t, f.stops != 0 || len(f.rt.Inspect().Sessions) != 1, "primary close stopped another window")
	mustErr(t, restored.Shutdown())
	mustErrIf(t, sessions.stop == nil || sessions.stop() != nil || f.starts != 1 || f.stops != 1 || len(f.rt.Inspect().Connections) != 0, "app lifecycle or disconnect mismatch")
}

func TestSecondaryWindowSaveGuards(t *testing.T) {
	for _, pending := range []bool{false, true} {
		f := newWindowFixture(t)
		command := f.Command
		f.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind != "leave" {
				return command(payload)
			}
			reply, err := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Editor: &nativeui.EditorState{Pending: pending, Unknown: !pending}})
			return string(reply), err
		}
		s := &windowSurface{choice: "discard"}
		child := nativeframe.NewController(renderer, f.App, s, func(work func() func()) { work()() })
		child.Connect("/draft", func(err error) { mustErr(t, err) })
		child.Edit(0, "body", "unconfirmed")
		for range 2 {
			cancelled := false
			child.CloseWithCancel(func() { t.Error("closed during an unresolved save") }, func() { cancelled = true })
			mustErrIf(t, !cancelled || s.prompts != 0, "pending=%t: offered discard or failed to cancel", pending)
		}
		mustErr(t, child.Shutdown())
	}
}

func TestSharedScreenContract(t *testing.T) { renderertest.Check(t, renderer) }
