package windows

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
)

const wmNotificationIcon = 0x8002 // WM_APP + 2

var isIconic = user32.NewProc("IsIconic")

func (w *window) startNotificationIcon() {
	w.notificationIcon = wintray.NewIcon(w.hwnd, wmNotificationIcon, w.app.Name)
	w.notificationIcon.Add()
}

func (w *window) removeNotificationIcon() {
	if icon := w.notificationIcon; icon != nil {
		w.notificationIcon = nil
		icon.Remove()
	}
}

func (w *window) notificationIconMessage(msg uint32, lparam uintptr) bool {
	event, handled := w.notificationIcon.Message(msg, lparam)
	switch event {
	case wintray.Open:
		w.notificationIconCommand(wintray.Open)
	case wintray.ContextMenu:
		w.notificationIconMenu(nil)
	}
	return handled
}

func (w *window) notificationIconMenu(track func(menu, owner, iconWindow uintptr) uintptr) {
	owner := w.dialogOwner()
	if !isWindowEnabled(owner) {
		w.activate()
		return
	}
	w.notificationIcon.Popup(owner, winmenu.Pane(w.frame), w.menuState(), track, func(pick wintray.Selection) {
		switch command := pick.Command(); command {
		case wintray.Open, wintray.Close:
			w.notificationIconCommand(command)
		case wintray.ScreenAction:
			currentAction := func() string {
				return pick.Action(winmenu.Pane(w.frame), w.dialogOwner(), w.menuState())
			}
			if currentAction() == "" {
				return
			}
			// Restoring can change the pane layout. Read the controls before it does.
			controller := w.acting()
			if currentAction() == "" {
				return
			}
			w.activate()
			if !wintray.Restored(w.hwnd) {
				return
			}
			if id := currentAction(); id != "" {
				controller.Action(winmenu.Pane(w.frame).Level, id)
			}
		}
	})
}

func (w *window) invalidateNotificationMenu() {
	if icon := w.notificationIcon; icon != nil {
		icon.Invalidate(winmenu.Pane(w.frame), w.dialogOwner(), w.menuState())
	}
}

func (w *window) notificationIconCommand(command wintray.Command) {
	w.activate()
	// A native dialog over the main window or a sheet must finish before
	// another close request.
	if wintray.CloseAllowed(command, isWindowEnabled(w.dialogOwner())) {
		w.requestClose()
	}
}

// activate restores the window and focuses it, or the enabled dialog that
// a native modal window shows over it.
func (w *window) activate() {
	wintray.Restore(w.hwnd)
	wintray.Focus(w.dialogOwner())
}
