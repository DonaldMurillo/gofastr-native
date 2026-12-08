package windows

import (
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func started(t *testing.T) (*fixture, *Controller, *recorder) {
	t.Helper()
	f := newFixture(t)
	surface := &recorder{}
	c := NewController(f.App(), surface, inline)
	c.Start(t.TempDir())
	if !f.started || !c.Started() || c.Depth() != 1 || len(surface.alerts) != 0 {
		t.Fatalf("start: started %v, depth %d, alerts %v", f.started, c.Depth(), surface.alerts)
	}
	return f, c, surface
}

func TestMapScreenCommandBar(t *testing.T) {
	pane := MapScreen(nativeui.Screen{Title: "Note", Actions: []nativeui.Action{
		{ID: "share", Label: "Share", Icon: nativeui.IconShare},
		{ID: "save", Label: "Done", Primary: true},
		{ID: "copy", Label: "Copy"},
		{ID: "second", Label: "Second primary", Primary: true},
	}})
	if len(pane.Commands) != 1 || pane.Commands[0].Glyph != Glyphs[nativeui.IconShare] || pane.Commands[0].Label != "Share" {
		t.Errorf("icon commands: %+v", pane.Commands)
	}
	if pane.Primary == nil || pane.Primary.ID != "save" || pane.Default() != "save" {
		t.Errorf("primary: %+v, default %q", pane.Primary, pane.Default())
	}
	if len(pane.More) != 2 || pane.More[0].ID != "copy" || pane.More[1].ID != "second" || pane.More[1].Primary {
		t.Errorf("more menu: %+v", pane.More)
	}

	withIcon := MapScreen(nativeui.Screen{Title: "List", Actions: []nativeui.Action{{ID: "new", Label: "New", Icon: nativeui.IconCompose, Primary: true}}})
	if withIcon.Primary != nil || withIcon.Default() != "new" || len(withIcon.More) != 0 {
		t.Errorf("primary icon action: %+v", withIcon)
	}
}

func TestGlyphsCoverEveryIcon(t *testing.T) {
	for _, icon := range []nativeui.Icon{nativeui.IconCompose, nativeui.IconInfo, nativeui.IconShare, nativeui.IconFile, nativeui.IconPhoto, nativeui.IconAudio, nativeui.IconNotes, nativeui.IconSettings} {
		if glyph := Glyphs[icon]; glyph < 0xe000 || glyph > 0xf8ff {
			t.Errorf("%s: glyph %#x is not in the private use area icon fonts use", icon, glyph)
		}
	}
}

func TestMapScreenListAndText(t *testing.T) {
	pane := MapScreen(nativeui.Screen{Title: "Notes", Prompt: "On this device", LargeTitle: true, Text: "Intro", List: &nativeui.List{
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
	want := []RowView{{"One", "Body · Pinned · work", true}, {"Two", "", false}, {"Three", "", false}}
	for i, row := range want {
		if list.Rows[i] != row {
			t.Errorf("row %d: %+v, want %+v", i, list.Rows[i], row)
		}
	}
	if empty := MapScreen(nativeui.Screen{Title: "E", List: &nativeui.List{Empty: "No notes yet."}}); empty.List.Empty != "No notes yet." {
		t.Errorf("empty text: %q", empty.List.Empty)
	}
}

func TestMapScreenFormIsReadOnlyText(t *testing.T) {
	pane := MapScreen(nativeui.Screen{Title: "Note", Form: &nativeui.Form{Fields: []nativeui.Field{
		{Key: "title", Label: "Title", Value: "Trip", Kind: "text"},
		{Key: "body", Label: "Note", Value: "a\nb", Kind: "multiline"},
		{Key: "pinned", Label: "Pinned", Value: "false", Kind: "toggle"},
		{Key: "tag", Label: "Tag", Value: "", Kind: "select", Options: []nativeui.Option{{Value: "", Label: "No tag"}}},
		{Key: "date", Label: "Reminder", Kind: "date"},
	}}})
	want := "Title: Trip\n\nNote\na\nb\n\nPinned: Off\n\nTag: No tag\n\nReminder: None"
	if pane.Text != want {
		t.Errorf("form text:\n%q\nwant\n%q", pane.Text, want)
	}
	if !strings.Contains(pane.Notice, "Editing is not available") {
		t.Errorf("notice: %q", pane.Notice)
	}
}

func TestMapScreenBlockedByRequirement(t *testing.T) {
	pane := MapScreen(nativeui.Screen{Title: "Camera", Text: "Point", Actions: []nativeui.Action{{ID: "go", Label: "Go"}},
		Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityCamera}}})
	if !strings.Contains(pane.Text, "camera/v1") || len(pane.More) != 0 || pane.List != nil {
		t.Errorf("blocked screen: %+v", pane)
	}
	if ok := MapScreen(nativeui.Screen{Title: "Nav", Text: "x", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityNavigation}}}); ok.Text != "x" {
		t.Errorf("navigation requirement blocked the screen: %+v", ok)
	}
}

func TestFrameTabsAndPanes(t *testing.T) {
	_, c, _ := started(t)
	narrow := c.Frame(false)
	if narrow.Title != "Notes" || len(narrow.Tabs) != 2 || narrow.ActiveTab != 0 || narrow.Tabs[1].Glyph != Glyphs[nativeui.IconSettings] {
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
	if c.Depth() != 2 || len(wide.Panes) != 2 || wide.Panes[0].List.Selected != 1 || wide.Panes[1].Heading != "Note" || wide.Panes[1].CanGoBack {
		t.Fatalf("master-detail: depth %d, %+v", c.Depth(), wide)
	}
	if wide.Title != "Note" || !strings.Contains(wide.Status, "Editing is not available") {
		t.Errorf("title %q, status %q", wide.Title, wide.Status)
	}
	narrow = c.Frame(false)
	if len(narrow.Panes) != 1 || !narrow.Panes[0].CanGoBack || narrow.Panes[0].Heading != "Note" {
		t.Fatalf("narrow detail: %+v", narrow)
	}

	// Another row replaces the open one instead of stacking.
	c.OpenRow(0, 0)
	if c.Depth() != 2 || !strings.Contains(c.Frame(true).Panes[1].Text, "Groceries") {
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

func TestActionsFollowResults(t *testing.T) {
	f, c, surface := started(t)
	c.OpenRow(0, 1)
	c.Action(1, "save")
	if len(f.saved) != 1 || f.saved[0]["title"] != "Trip" || f.saved[0]["pinned"] != "true" || f.saved[0]["tag"] != "work" {
		t.Fatalf("save got values %v", f.saved)
	}
	frame := c.Frame(true)
	if c.Depth() != 1 || frame.Status != "Note saved" {
		t.Fatalf("after save: depth %d, status %q", c.Depth(), frame.Status)
	}
	if got := frame.Panes[0].List.Rows[1].Title; got != "Trip (saved)" {
		t.Errorf("list was not refreshed after the pop: %q", got)
	}

	c.Action(0, "new")
	if c.Depth() != 2 || c.Frame(false).Panes[0].Heading != "Note" {
		t.Fatalf("push: depth %d", c.Depth())
	}
	c.Back()

	c.Action(0, "share")
	if status := c.Frame(false).Status; !strings.Contains(status, "Sharing is not available") || c.Depth() != 1 {
		t.Errorf("unsupported share: %q", status)
	}

	c.Action(0, "about")
	if c.Depth() != 2 || !strings.Contains(c.Frame(false).Panes[0].Text, "camera/v1") {
		t.Fatalf("sheet to a blocked screen: %+v", c.Frame(false).Panes[0])
	}
	c.Back()

	c.Action(0, "broken")
	if len(surface.alerts) != 1 || surface.alerts[0] != "Could not do that." || c.Busy() {
		t.Fatalf("action error: %v", surface.alerts)
	}
	c.Action(0, "undeclared")
	if len(surface.alerts) != 1 {
		t.Fatalf("an undeclared action ran: %v", surface.alerts)
	}
	if err := c.Shutdown(); err != nil || !f.stopped {
		t.Fatalf("shutdown: %v, stopped %v", err, f.stopped)
	}
}

func TestBusyQueuesTheLastSelectedRow(t *testing.T) {
	f := newFixture(t)
	var queued []func() func()
	surface := &recorder{}
	c := NewController(f.App(), surface, func(work func() func()) { queued = append(queued, work) })
	finish := func() {
		for len(queued) > 0 {
			work := queued[0]
			queued = queued[1:]
			work()()
		}
	}
	c.Start(t.TempDir())
	finish()
	c.OpenRow(0, 0)
	if !c.Busy() {
		t.Fatal("not busy while rendering")
	}
	c.OpenRow(0, 1) // arrives while the first is still loading
	c.Action(0, "share")
	finish()
	frame := c.Frame(true)
	if c.Depth() != 2 || frame.Panes[0].List.Selected != 1 || !strings.Contains(frame.Panes[1].Text, "Trip") {
		t.Fatalf("pending row: depth %d, %+v", c.Depth(), frame.Panes)
	}
	if strings.Contains(frame.Status, "Sharing") {
		t.Error("an action started while busy")
	}
}

func TestStartFailure(t *testing.T) {
	f := newFixture(t)
	app := f.App()
	app.Start = func(string) error { return errStart }
	surface := &recorder{}
	c := NewController(app, surface, inline)
	c.Start(t.TempDir())
	frame := c.Frame(true)
	if c.Started() || len(surface.alerts) != 1 || !strings.Contains(frame.Panes[0].Text, "disk full") {
		t.Fatalf("start failure: %+v %v", frame, surface.alerts)
	}
	if err := c.Shutdown(); err != nil || f.stopped {
		t.Fatalf("Stop ran after a failed Start: %v", err)
	}
}

func TestBadReplies(t *testing.T) {
	for _, reply := range []string{"{", `{"version":2,"screen":{"title":"x"}}`, `{"version":1}`} {
		app := App{Render: func(string, string) (string, error) { return reply, nil }}
		if _, err := render(app, "/", nil); err == nil {
			t.Errorf("accepted reply %s", reply)
		}
	}
	if err := (App{}).validate(); err == nil {
		t.Error("an App without functions validated")
	}
}

func TestShutdownWaitsForScheduledCalls(t *testing.T) {
	f := newFixture(t)
	queued := make(chan func() func(), 4)
	c := NewController(f.App(), &recorder{}, func(work func() func()) { queued <- work })
	c.Start(t.TempDir())
	(<-queued)()()
	c.OpenRow(0, 1)
	(<-queued)()()
	c.Action(1, "save") // accepted, but its backend call has not started

	done := make(chan error)
	go func() { done <- c.Shutdown() }()
	select {
	case <-done:
		t.Fatal("Shutdown returned before the scheduled save ran")
	case <-time.After(50 * time.Millisecond):
	}
	(<-queued)()
	if err := <-done; err != nil || len(f.saved) != 1 || !f.stopped {
		t.Fatalf("shutdown: %v, saved %d, stopped %v", err, len(f.saved), f.stopped)
	}
}
