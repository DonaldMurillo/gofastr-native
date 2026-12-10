package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// trayChoice is a notification-area popup choice. wintray.Selection
// implements it.
type trayChoice interface {
	Command() wintray.Command
	Action(p nativeframe.PaneView, owner uintptr, state winmenu.State) string
}

// trayAdmission decides which notification-area choices may run for the
// current view. It holds no shell state, so every platform tests it; the
// Windows host supplies the window state and performs the shell calls.
type trayAdmission struct {
	hwnd       uintptr
	view       screenNotificationArea
	pending    trayChoice // nil when no choice waits for the game loop
	popupClose bool
}

func (m *trayAdmission) pendingCommand() wintray.Command {
	if m.pending == nil {
		return wintray.None
	}
	return m.pending.Command()
}

func (m *trayAdmission) closeAllowed() bool {
	state := m.view.state
	return state.WindowEnabled && state.HasController && !state.Closing && !state.Prompt && !state.Busy
}

// recheck drops a pending choice once the view no longer admits it.
func (m *trayAdmission) recheck() {
	canClose := m.closeAllowed()
	if !canClose {
		m.popupClose = false
	}
	switch m.pendingCommand() {
	case wintray.Close:
		if canClose {
			return
		}
	case wintray.ScreenAction:
		if m.pending.Action(m.view.pane, m.hwnd, m.view.state) != "" {
			return
		}
	}
	m.pending = nil
}

// take returns the pending choice once, and only while the window is restored.
func (m *trayAdmission) take(restored bool) (closeWindow bool, actionID string) {
	pick := m.pending
	m.pending = nil
	if !restored || pick == nil {
		return false, ""
	}
	return pick.Command() == wintray.Close && m.closeAllowed(), pick.Action(m.view.pane, m.hwnd, m.view.state)
}

// popupAllowed reports whether a popup may open. A native modal dialog
// disables the window, so the icon only activates it.
func (m *trayAdmission) popupAllowed() (open, activate bool) {
	if !m.view.state.WindowEnabled {
		return false, true
	}
	if m.pendingCommand() != wintray.None {
		return false, false
	}
	m.popupClose = m.closeAllowed()
	return true, false
}

// choose records a popup choice for the game loop. Close is admitted only if
// it was allowed when the popup opened and recheck did not withdraw it while
// the menu was open.
func (m *trayAdmission) choose(pick trayChoice) (queued, activate bool) {
	switch pick.Command() {
	case wintray.Open:
		return false, true
	case wintray.Close:
		if !m.popupClose {
			return false, true
		}
	case wintray.ScreenAction:
		if pick.Action(m.view.pane, m.hwnd, m.view.state) == "" {
			return false, false
		}
	}
	m.pending = pick
	return true, true
}
