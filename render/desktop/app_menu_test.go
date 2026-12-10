package desktop

import (
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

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
	if !h.view.appMenu.state.Allowed() {
		t.Fatal("closing the sheet left its parent menu disabled")
	}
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
	if !h.view.appMenu.state.Allowed() || h.view.appMenu.pane.Level != 1 || h.node("pane1-field-body").value.(Field).Value != "unfinished" {
		t.Fatal("keeping the draft did not restore the editor menu and draft")
	}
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
