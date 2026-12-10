package desktop

import (
	"sync"

	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

const (
	wmGPUNotificationArea = 0x8003 // WM_APP + 3
	trayWMEnable          = 0x000a
)

var (
	gpuTrayWindows  sync.Map // HWND -> *gpuNotificationArea
	gpuTraySubclass uintptr
)

func init() { gpuTraySubclass = windows.NewCallback(gpuTrayProc) }

// The window procedure tracks the popup and records one selection. The game
// loop admits it after applying input and posted work for the current view.
type gpuNotificationArea struct {
	started bool // game loop only

	hwnd       uintptr
	icon       *wintray.Icon
	view       screenNotificationArea
	pending    wintray.Selection
	popupClose bool
	wake       func()
}

func (w *gpuWindow) notificationAreaView() screenNotificationArea {
	view := w.current.notificationArea
	view.state.Closing = w.closing
	view.state.Reconciling = w.openChoice != "" || w.openMenu != ""
	return view
}

func (w *gpuWindow) notificationAreaSync() {
	if w.tray.started {
		view := w.notificationAreaView()
		ebiten.RunOnMainThread(func() { w.tray.sync(view) })
	}
}

func (w *gpuWindow) notificationAreaUpdate() bool {
	if w.current.notificationArea.name == "" {
		return false
	}
	tray := &w.tray
	tray.started = true
	view := w.notificationAreaView()
	var pending bool
	ebiten.RunOnMainThread(func() {
		if tray.hwnd == 0 {
			if hwnd := findGPUWindow(); hwnd != 0 {
				tray.attach(hwnd, wintray.NewIcon(hwnd, wmGPUNotificationArea, view.name), ebiten.ScheduleFrame)
			}
		}
		tray.sync(view)
		pending = tray.pending.Command() != wintray.None
	})
	if !pending {
		return false
	}
	w.confirmInput()
	w.refresh()
	if w.err != nil {
		return false
	}
	var closeWindow bool
	var id string
	ebiten.RunOnMainThread(func() {
		closeWindow, id = tray.take()
	})
	return w.applyNotificationAreaChoice(closeWindow, id)
}

func (w *gpuWindow) applyNotificationAreaChoice(closeWindow bool, id string) bool {
	if closeWindow {
		if w.closeRequested(true) {
			return true
		}
		w.refresh()
	} else if id != "" {
		view := w.current.notificationArea
		view.action(view.pane.Level, id)
		w.refresh()
	}
	return false
}

func (w *gpuWindow) notificationAreaClose() {
	if w.tray.started {
		ebiten.RunOnMainThread(w.tray.detach)
	}
}

func (m *gpuNotificationArea) attach(hwnd uintptr, icon *wintray.Icon, wake func()) {
	if ok, _, _ := setMenuSubclass.Call(hwnd, gpuTraySubclass, 0, 0); ok != 0 {
		m.hwnd, m.icon, m.wake = hwnd, icon, wake
		gpuTrayWindows.Store(hwnd, m)
		icon.Add()
	}
}

func (m *gpuNotificationArea) detach() {
	if m.hwnd != 0 {
		m.icon.Remove()
		removeMenuSubclass.Call(m.hwnd, gpuTraySubclass, 0)
		gpuTrayWindows.Delete(m.hwnd)
		m.hwnd, m.icon, m.pending = 0, nil, wintray.Selection{}
	}
}

func (m *gpuNotificationArea) sync(view screenNotificationArea) {
	m.view = view
	m.windowEnabled(wintray.Enabled(m.hwnd))
}

func (m *gpuNotificationArea) windowEnabled(enabled bool) {
	m.view.state.WindowEnabled = enabled
	if m.icon == nil {
		return
	}
	m.icon.Invalidate(m.view.pane, m.hwnd, m.view.state)
	canClose := m.closeAllowed()
	if !canClose {
		m.popupClose = false
	}
	switch m.pending.Command() {
	case wintray.Close:
		if canClose {
			return
		}
	case wintray.ScreenAction:
		if m.pending.Action(m.view.pane, m.hwnd, m.view.state) != "" {
			return
		}
	}
	m.pending = wintray.Selection{}
}

func (m *gpuNotificationArea) closeAllowed() bool {
	state := m.view.state
	return state.WindowEnabled && state.HasController && !state.Closing && !state.Prompt && !state.Busy
}

func (m *gpuNotificationArea) take() (closeWindow bool, actionID string) {
	pick := m.pending
	m.pending = wintray.Selection{}
	if !wintray.Restored(m.hwnd) {
		return false, ""
	}
	return pick.Command() == wintray.Close && m.closeAllowed(), pick.Action(m.view.pane, m.hwnd, m.view.state)
}

func (m *gpuNotificationArea) activate() {
	wintray.Restore(m.hwnd)
	wintray.Focus(m.hwnd)
}

func (m *gpuNotificationArea) popup(track func(menu, owner, iconWindow uintptr) uintptr) {
	m.windowEnabled(wintray.Enabled(m.hwnd))
	if !m.view.state.WindowEnabled {
		m.activate()
		return
	}
	if m.pending.Command() != wintray.None {
		return
	}
	m.popupClose = m.closeAllowed()
	m.icon.Popup(m.hwnd, m.view.pane, m.view.state, track, func(pick wintray.Selection) {
		switch pick.Command() {
		case wintray.Open:
			m.activate()
			return
		case wintray.Close:
			if !m.popupClose {
				m.activate()
				return
			}
		case wintray.ScreenAction:
			if pick.Action(m.view.pane, m.hwnd, m.view.state) == "" {
				return
			}
		}
		m.pending = pick
		m.activate()
		m.wake()
	})
}

func gpuTrayProc(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
	if v, ok := gpuTrayWindows.Load(hwnd); ok {
		m := v.(*gpuNotificationArea)
		switch msg {
		case wmNCDestroy:
			m.detach()
		case trayWMEnable:
			m.windowEnabled(wparam != 0)
		default:
			event, handled := m.icon.Message(uint32(msg), lparam)
			switch event {
			case wintray.Open:
				m.activate()
			case wintray.ContextMenu:
				m.popup(nil)
			}
			if handled {
				return 0
			}
		}
	}
	r, _, _ := defMenuSubclass.Call(hwnd, msg, wparam, lparam)
	return r
}
