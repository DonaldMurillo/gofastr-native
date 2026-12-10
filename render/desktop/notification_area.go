package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type screenNotificationArea struct {
	name   string
	pane   nativeframe.PaneView
	state  winmenu.State
	action func(level int, id string)
}

func (w *screens) screenNotificationArea(frame nativeframe.Frame) screenNotificationArea {
	if !w.app.NotificationAreaIcon {
		return screenNotificationArea{}
	}
	return screenNotificationArea{
		name: w.app.Name, pane: winmenu.Pane(frame),
		state: w.screenMenuState(frame), action: w.controller.Action,
	}
}
