package windows

import (
	"image"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// dropPaneIndex selects the front pane of a top-level window. A modal sheet
// has its own window and is drawn there as a single pane.
func dropPaneIndex(frame nativeframe.Frame) int {
	i := len(frame.Panes) - 1
	if i < 0 || frame.Busy || frame.Sheet != nil || frame.Panes[i].FileDrop == nil {
		return -1
	}
	return i
}

func dropPointInPane(at image.Point, client, sheet bool, paneBounds, windowBounds image.Rectangle) bool {
	if sheet {
		paneBounds = windowBounds
	}
	return client && at.In(paneBounds)
}

func matchesDropTarget(pane nativeframe.PaneView, captured nativeframe.FileDropTarget) bool {
	return pane.FileDrop != nil && *pane.FileDrop == captured
}
