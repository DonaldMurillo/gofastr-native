package desktop

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const trayTestWindow = 7

// trayTestChoice stands in for a wintray.Selection: its screen action is
// current only for the window, pane and an enabled, dispatchable state.
type trayTestChoice struct {
	command wintray.Command
	action  string
}

func (c trayTestChoice) Command() wintray.Command { return c.command }

func (c trayTestChoice) Action(p nativeframe.PaneView, owner uintptr, state winmenu.State) string {
	if c.command != wintray.ScreenAction || owner != trayTestWindow || p.Key != "notes" || !state.WindowEnabled || !state.CanDispatch() {
		return ""
	}
	return c.action
}

var (
	trayTestClose  = trayTestChoice{command: wintray.Close}
	trayTestOpen   = trayTestChoice{command: wintray.Open}
	trayTestAction = trayTestChoice{command: wintray.ScreenAction, action: "new"}
)

func newTrayTestAdmission() *trayAdmission {
	return &trayAdmission{hwnd: trayTestWindow, view: screenNotificationArea{
		name: "Fixture", pane: nativeframe.PaneView{Key: "notes"},
		state: winmenu.State{HasController: true, WindowEnabled: true},
	}}
}

func TestTrayCloseRequiresIdleEnabledWindow(t *testing.T) {
	for _, test := range []struct {
		name  string
		block func(*winmenu.State)
		want  bool
	}{
		{"allowed", func(*winmenu.State) {}, true},
		{"modal sheet", func(s *winmenu.State) { s.Sheet = true }, true},
		{"disabled window", func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"no controller", func(s *winmenu.State) { s.HasController = false }, false},
		{"closing", func(s *winmenu.State) { s.Closing = true }, false},
		{"leave prompt", func(s *winmenu.State) { s.Prompt = true }, false},
		{"busy", func(s *winmenu.State) { s.Busy = true }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			test.block(&m.view.state)
			if got := m.closeAllowed(); got != test.want {
				t.Fatalf("closeAllowed = %t, want %t", got, test.want)
			}
			m.pending = trayTestClose
			if closeWindow, id := m.take(true); closeWindow != test.want || id != "" {
				t.Fatalf("take = (%t, %q), want (%t, \"\")", closeWindow, id, test.want)
			}
		})
	}
}

func TestTrayRecheckDropsInadmissibleChoices(t *testing.T) {
	for _, test := range []struct {
		name    string
		pending trayChoice
		block   func(*winmenu.State)
		keep    bool
	}{
		{"current close", trayTestClose, func(*winmenu.State) {}, true},
		{"close while disabled", trayTestClose, func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"close while prompting", trayTestClose, func(s *winmenu.State) { s.Prompt = true }, false},
		{"close while busy", trayTestClose, func(s *winmenu.State) { s.Busy = true }, false},
		{"current action", trayTestAction, func(*winmenu.State) {}, true},
		{"action while disabled", trayTestAction, func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"action under a sheet", trayTestAction, func(s *winmenu.State) { s.Sheet = true }, false},
		{"open", trayTestOpen, func(*winmenu.State) {}, false},
		{"obsolete selection", trayTestChoice{}, func(*winmenu.State) {}, false},
		{"nothing pending", nil, func(*winmenu.State) {}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			m.pending, m.popupClose = test.pending, true
			test.block(&m.view.state)
			m.recheck()
			if kept := m.pending != nil; kept != test.keep {
				t.Fatalf("pending kept = %t, want %t", kept, test.keep)
			}
			if m.popupClose != m.closeAllowed() {
				t.Fatalf("popup Close = %t after recheck, want %t", m.popupClose, m.closeAllowed())
			}
		})
	}
}

func TestTrayTakeRequiresRestoredWindowAndCurrentChoice(t *testing.T) {
	m := newTrayTestAdmission()
	for _, pending := range []trayChoice{trayTestClose, trayTestAction} {
		m.pending = pending
		if closeWindow, id := m.take(false); closeWindow || id != "" || m.pending != nil {
			t.Fatalf("a hidden or minimized window took %v as (%t, %q)", pending, closeWindow, id)
		}
	}
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("an empty admission returned (%t, %q)", closeWindow, id)
	}
	m.pending = trayTestAction
	if closeWindow, id := m.take(true); closeWindow || id != "new" || m.pending != nil {
		t.Fatalf("current action = (%t, %q)", closeWindow, id)
	}
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("a choice was taken twice as (%t, %q)", closeWindow, id)
	}
	m.pending = trayTestAction
	m.view.pane.Key = "other"
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("an action from another screen = (%t, %q)", closeWindow, id)
	}
	m.view.pane.Key = "notes"
	m.pending = trayTestOpen
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("Open = (%t, %q)", closeWindow, id)
	}
}

func TestTrayPopupWaitsForModalDialogAndPendingChoice(t *testing.T) {
	m := newTrayTestAdmission()
	m.view.state.WindowEnabled = false
	if open, activate := m.popupAllowed(); open || !activate || m.popupClose {
		t.Fatalf("a native modal dialog allowed a popup (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
	m.view.state.WindowEnabled = true
	m.pending = trayTestAction
	if open, activate := m.popupAllowed(); open || activate {
		t.Fatalf("a second popup opened while a choice was pending (open %t, activate %t)", open, activate)
	}
	m.pending = nil
	m.view.state.Busy = true
	if open, activate := m.popupAllowed(); !open || activate || m.popupClose {
		t.Fatalf("busy popup = (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
	m.view.state.Busy = false
	if open, activate := m.popupAllowed(); !open || activate || !m.popupClose {
		t.Fatalf("idle popup = (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
}

func TestTrayChooseRechecksClose(t *testing.T) {
	idle := func(*trayAdmission) {}
	for _, test := range []struct {
		name             string
		pick             trayChoice
		opened, tracked  func(*trayAdmission) // before the popup opens, while it is tracked
		queued, activate bool
	}{
		{"open", trayTestOpen, idle, idle, false, true},
		{"close", trayTestClose, idle, idle, true, true},
		{"close opened while busy", trayTestClose, func(m *trayAdmission) { m.view.state.Busy = true },
			func(m *trayAdmission) { m.view.state.Busy = false }, false, true},
		{"close after a modal dialog", trayTestClose, idle, func(m *trayAdmission) {
			// WM_ENABLE arrives while the menu is tracked.
			m.view.state.WindowEnabled = false
			m.recheck()
			m.view.state.WindowEnabled = true
			m.recheck()
		}, false, true},
		{"action", trayTestAction, idle, idle, true, true},
		{"obsolete action", trayTestAction, idle, func(m *trayAdmission) { m.view.state.Sheet = true }, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			test.opened(m)
			if open, _ := m.popupAllowed(); !open {
				t.Fatal("the popup did not open")
			}
			test.tracked(m)
			queued, activate := m.choose(test.pick)
			if queued != test.queued || activate != test.activate {
				t.Fatalf("choose = (queued %t, activate %t), want (%t, %t)", queued, activate, test.queued, test.activate)
			}
			if (m.pending != nil) != test.queued {
				t.Fatalf("pending = %v, want queued %t", m.pending, test.queued)
			}
		})
	}
}
