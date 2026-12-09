package linux

import (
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
	if !content.List || content.Header != "All notes" || content.Prompt != "On this device" || !strings.Contains(content.Footer, "notes") || content.Notice != "" {
		t.Errorf("content: %+v", content)
	}
	if len(content.Rows) != 3 || content.Rows[0] != (row{Title: "Groceries", Detail: "Body · Pinned", Enabled: true}) || content.Rows[2].Enabled {
		t.Errorf("rows: %+v", content.Rows)
	}

	// A row opens its screen; its form shows as text until editing is
	// built, with a notice saying so.
	c.OpenRow(content.Level, 1)
	v = mapFrame(c.Frame(false))
	if !v.Back || v.BackCloses || v.Content.Key == content.Key || v.Content.Level != 1 {
		t.Fatalf("opened row: %+v", v)
	}
	if len(v.Buttons) != 1 || v.Buttons[0] != (button{ID: "save", Label: "Done", Suggested: true}) || !slices.Equal(ids(v.Menu), []string{"copy", "top"}) {
		t.Errorf("form actions: %+v %+v", v.Buttons, v.Menu)
	}
	for _, want := range []string{"Title: Trip", "Note: first\nsecond", "Pinned: Off", "Tag: Work", "Saved on this device"} {
		if !strings.Contains(v.Content.Text, want) {
			t.Errorf("form text lacks %q:\n%s", want, v.Content.Text)
		}
	}
	if v.Content.Notice != noticeForm || v.Content.List {
		t.Errorf("form notice: %+v", v.Content)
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

func TestMapFrameSheetShowsInPlace(t *testing.T) {
	under := nativeframe.PaneView{Key: "1", Heading: "Notes", List: &nativeframe.ListView{}}
	sheet := nativeframe.PaneView{Key: "2", Level: 1, Heading: "About", Text: "Version 1",
		Commands: []nativeframe.ActionView{{ID: "share", Label: "Share", Icon: nativeui.IconShare}}}
	v := mapFrame(nativeframe.Frame{Title: "Notes", ActiveTab: -1, Panes: []nativeframe.PaneView{under}, Sheet: &nativeframe.SheetView{Pane: sheet, Dismiss: "Close"}})
	if v.Title != "About" || !v.Back || !v.BackCloses || !v.TabsLocked || v.Content.Key != "2" || v.Content.Level != 1 || v.Content.Notice != noticeSheet {
		t.Fatalf("sheet: %+v", v)
	}
	if len(v.Buttons) != 1 || v.Buttons[0].Icon != "send-to-symbolic" {
		t.Errorf("sheet actions: %+v", v.Buttons)
	}
	// A second screen in the sheet goes back within it.
	sheet.CanGoBack = true
	if v = mapFrame(nativeframe.Frame{Title: "Notes", Panes: []nativeframe.PaneView{under}, Sheet: &nativeframe.SheetView{Pane: sheet}}); !v.Back || v.BackCloses {
		t.Fatalf("second sheet screen: %+v", v)
	}
}

func TestMapFrameNoticesForListParts(t *testing.T) {
	frame := nativeframe.Frame{Title: "Rows", ActiveTab: 2, Status: "Opening…", Busy: true, Panes: []nativeframe.PaneView{{
		Key: "3", Level: 0,
		List: &nativeframe.ListView{Empty: "Nothing here yet.", Search: &nativeframe.SearchView{Key: "q"}, Filters: []nativeframe.FieldView{{Key: "tag"}},
			More: "Load More", Multiple: true},
	}}}
	v := mapFrame(frame)
	if v.ActiveTab != -1 || len(v.Tabs) != 0 {
		t.Errorf("a frame without tabs has no active tab: %+v", v)
	}
	if !v.Busy || v.Status != "Opening…" || !v.Content.List || v.Content.Empty != "Nothing here yet." {
		t.Errorf("view: %+v", v)
	}
	for _, want := range []string{noticeSearch, noticeFilters, noticePaging, noticeMultiple} {
		if !strings.Contains(v.Content.Notice, want) {
			t.Errorf("notice lacks %q: %q", want, v.Content.Notice)
		}
	}
	if empty := mapFrame(nativeframe.Frame{Title: "Fixture", ActiveTab: -1}); empty.Title != "Fixture" || empty.Back || empty.Content.List {
		t.Errorf("empty frame: %+v", empty)
	}
}

func TestFormTextShowsChoices(t *testing.T) {
	text := formText(nativeframe.FormView{Fields: []nativeframe.FieldView{
		{Key: "done", Label: "Done", Kind: "toggle", Value: "true"},
		{Key: "tag", Kind: "select", Value: "w", Options: []nativeframe.OptionView{{Value: "w", Label: "Work"}}},
	}})
	if text != "Done: On\ntag: Work" {
		t.Errorf("form text %q", text)
	}
}

func TestIconsCoverEveryIcon(t *testing.T) {
	for _, icon := range []nativeui.Icon{nativeui.IconCompose, nativeui.IconInfo, nativeui.IconShare, nativeui.IconFile, nativeui.IconPhoto,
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
	// This step draws no editable forms, sheets or presentations, so it
	// offers no drafts, sheets or presentations.
	for _, capability := range []nativeui.Capability{nativeui.CapabilityDrafts, nativeui.CapabilitySheets, nativeui.CapabilityPresentation} {
		if _, ok := renderer.Capabilities[capability]; ok {
			t.Errorf("%s is advertised", capability)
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
