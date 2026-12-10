package windows

import (
	"context"
	"image"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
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

func TestDropPointInPane(t *testing.T) {
	front := image.Rect(360, 48, 1000, 600)
	clientBounds := image.Rect(0, 0, 660, 520)
	for _, test := range []struct {
		name          string
		at            image.Point
		client, sheet bool
		want          bool
	}{
		{"front pane", image.Pt(360, 48), true, false, true},
		{"inactive pane", image.Pt(100, 160), true, false, false},
		{"above the pane", image.Pt(500, 47), true, false, false},
		{"right edge", image.Pt(1000, 300), true, false, false},
		{"nonclient", image.Pt(500, 300), false, false, false},
		{"inside the sheet client area", image.Pt(5, 5), true, true, true},
		{"outside the sheet client area", image.Pt(675, 100), true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropPointInPane(test.at, test.client, test.sheet, front, clientBounds); got != test.want {
				t.Fatalf("drop accepted = %t, want %t", got, test.want)
			}
		})
	}
}

type dropTargetSurface struct {
	nativeframe.Surface
	t *testing.T
}

func (*dropTargetSurface) Changed()                           {}
func (*dropTargetSurface) After(time.Duration, func()) func() { return func() {} }
func (s *dropTargetSurface) Alert(message string)             { s.t.Fatal(message) }
func (s *dropTargetSurface) StreamFile(string, nativeui.FileRequest, func(nativeui.FileResult)) {
	s.t.Fatal("looking at drop targets must not open a chooser")
}

func TestDropTargetMatchesOnlyTheDisplayedRevision(t *testing.T) {
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", FileDropAction: "import",
				Actions: []nativeui.Action{{ID: "import", Label: "Import"}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
		},
		Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			t.Fatal("checking a target started an action")
			return nativeui.Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	controller := nativeframe.NewController(nativeframe.Renderer{
		Name: "win32", FileDrop: true,
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityFiles: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		},
	}, nativeframe.App{
		Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) { return runtime.CommandJSON(t.Context(), wire) },
	}, &dropTargetSurface{t: t}, func(work func() func()) { work()() })
	t.Cleanup(func() {
		if err := controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	controller.Start(t.TempDir())
	pane := controller.Frame(false).Panes[0]
	if pane.FileDrop == nil || !matchesDropTarget(pane, *pane.FileDrop) {
		t.Fatal("the displayed drop target was not recognized")
	}
	captured := *pane.FileDrop
	controller.Edit(0, "body", "changed after the drop")
	pane = controller.Frame(false).Panes[0]
	if pane.FileDrop == nil || matchesDropTarget(pane, captured) || !matchesDropTarget(pane, *pane.FileDrop) {
		t.Fatal("the previously captured drop must not follow the edit to the new revision")
	}
	pane.FileDrop = nil
	if matchesDropTarget(pane, captured) {
		t.Fatal("accepted a drop after its target was removed")
	}
}
