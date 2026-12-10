package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type screenAppMenu struct {
	pane   nativeframe.PaneView
	state  winmenu.State
	action func(level int, id string)
}

func (w *screens) screenAppMenu(frame nativeframe.Frame) screenAppMenu {
	pane := winmenu.Pane(frame)
	if len(pane.AppMenu) == 0 {
		return screenAppMenu{}
	}
	return screenAppMenu{
		pane:   pane,
		state:  w.screenMenuState(frame),
		action: w.controller.Action,
	}
}

func (w *screens) screenMenuState(frame nativeframe.Frame) winmenu.State {
	return winmenu.State{
		HasController: true, Busy: frame.Busy, Sheet: frame.Sheet != nil,
		Prompt: w.asking != nil || w.presenting != nil || len(w.alerts) != 0,
	}
}
