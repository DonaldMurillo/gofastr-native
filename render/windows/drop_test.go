package windows

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestDropPaneIndex(t *testing.T) {
	optedIn := nativeframe.PaneView{FileDrop: &nativeframe.FileDropTarget{}}
	for _, test := range []struct {
		name  string
		frame nativeframe.Frame
		want  int
	}{
		{"no screen", nativeframe.Frame{}, -1},
		{"single pane or sheet window", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}}, 0},
		{"front pane", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn, optedIn}}, 1},
		{"front pane without opt-in", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn, {}}}, -1},
		{"window behind sheet", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}, Sheet: &nativeframe.SheetView{Pane: optedIn}}, -1},
		{"busy window", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}, Busy: true}, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropPaneIndex(test.frame); got != test.want {
				t.Fatalf("drop pane index = %d, want %d", got, test.want)
			}
		})
	}
}
