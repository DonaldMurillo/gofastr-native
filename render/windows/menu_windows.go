package windows

import "github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"

func (w *window) menuState() winmenu.State {
	return winmenu.State{
		Owned: w.owner != nil, HasController: w.controller != nil, Closing: w.closing,
		Prompt: w.menuPrompt, Sheet: w.frame.Sheet != nil, Busy: w.controller != nil && w.controller.Busy(),
		Reconciling: w.reconciling, WindowEnabled: isWindowEnabled(w.hwnd),
	}
}

func (w *window) syncAppMenu() {
	if w.owner != nil || w.closing {
		return
	}
	w.menu.SyncWindow(w.hwnd, winmenu.Pane(w.frame), w.menuState().Allowed(), w.menuTracking)
}

func (w *window) menuCommand(popup, position uintptr) {
	p := winmenu.Pane(w.frame)
	if id := w.menu.Action(p, popup, position, w.menuState()); id != "" {
		w.acting().Action(p.Level, id)
	}
}
