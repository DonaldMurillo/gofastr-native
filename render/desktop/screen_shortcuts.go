package desktop

import (
	"strings"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func (w *screens) pressScreenShortcut(frame nativeframe.Frame, focus, dialog string, letter byte, shift bool) bool {
	var pane nativeframe.PaneView
	switch {
	case dialog == "sheet" && frame.Sheet != nil:
		pane = frame.Sheet.Pane
	case dialog != "" || frame.Sheet != nil || len(frame.Panes) == 0:
		return false
	case len(frame.Panes) == 1:
		pane = frame.Panes[0]
	default:
		for _, candidate := range frame.Panes {
			if strings.HasPrefix(focus, paneKey(candidate)+"-") {
				pane = candidate
				break
			}
		}
	}
	id := w.controller.ShortcutAction(pane, letter, shift)
	if id == "" {
		return false
	}
	w.controller.Action(pane.Level, id)
	return true
}
