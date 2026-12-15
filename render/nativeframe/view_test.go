package nativeframe

import (
	"context"
	"maps"
	"strconv"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewApp is a small app with a composable view: a counter that buttons,
// a switch, a snap point and a drop target change, a live version, and a
// button that opens a detail screen.
type viewApp struct {
	mu      sync.Mutex
	count   int
	on      bool
	version int
	got     []map[string]string
	runtime *nativeui.Runtime
	app     *nativeui.App
}

func (a *viewApp) record(request nativeui.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got = append(a.got, maps.Clone(request.Values))
}

func newViewApp(t *testing.T) *viewApp {
	t.Helper()
	a := &viewApp{}
	bump := func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		a.record(request)
		a.mu.Lock()
		a.count++
		a.mu.Unlock()
		return nativeui.Result{}, nil
	}
	app, err := nativeui.New("/counter",
		nativeui.Route{Path: "/counter", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			a.mu.Lock()
			count, on, version := a.count, a.on, a.version
			a.mu.Unlock()
			card := nativeui.Box(nativeui.TextNode("Drag me", nil)).WithID("card").
				WithGestures(nativeui.ViewGestures{Motion: &nativeui.ViewMotion{Axis: "x", MaxX: 100,
					SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 100}},
					OnSnap:     &nativeui.ViewAction{Action: "snap"}}})
			root := nativeui.VStack(8,
				nativeui.TextNode("Count "+strconv.Itoa(count), nil).WithID("count"),
				nativeui.ButtonNode("Add", "add", map[string]string{"step": "1"}).WithID("add"),
				nativeui.SwitchNode("Power", on, "power", nil).WithID("power"),
				nativeui.View{Kind: nativeui.ViewButton, ID: "more", Label: "More", Destination: "/detail"},
				card,
				nativeui.Box(nativeui.TextNode("Drop here", nil)).WithID("bin").
					WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "add"}}),
			)
			return nativeui.Screen{Title: "Counter", View: &root, Live: &nativeui.Live{Version: strconv.Itoa(version)}}, nil
		}, Watch: func(context.Context, nativeui.Request, string) (string, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			return strconv.Itoa(a.version), nil
		}, Actions: map[string]nativeui.Handle{
			"add": bump,
			"power": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				a.record(request)
				a.mu.Lock()
				a.on = request.Values["checked"] == "true"
				a.mu.Unlock()
				return nativeui.Result{}, nil
			},
			"snap": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				a.record(request)
				return nativeui.Result{}, nil
			},
		}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "More about the counter."}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	a.app = app
	return a
}

func (a *viewApp) App() App {
	return App{Name: "Views", ID: "dev.example.views",
		Start: func(string) error {
			var err error
			a.runtime, err = nativeui.NewRuntime(a.app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: func() string { return "/counter" },
		Command: func(payload string) (string, error) {
			return a.runtime.CommandJSON(context.Background(), payload)
		},
	}
}

// viewRenderer is testRenderer with composable views, and with patches
// when patch is set.
func viewRenderer(patch bool) Renderer {
	r := testRenderer
	r.Capabilities = maps.Clone(r.Capabilities)
	r.Capabilities[nativeui.CapabilityView] = nativeui.SupportAvailable
	if patch {
		r.Capabilities[nativeui.CapabilityViewPatch] = nativeui.SupportAvailable
	}
	return r
}

func viewText(t *testing.T, pane PaneView) string {
	t.Helper()
	if pane.View == nil || len(pane.View.Children) == 0 {
		t.Fatalf("pane has no view: %+v", pane)
	}
	return pane.View.Children[0].Text
}

func TestPaneCarriesTheViewOnlyWithViewSupport(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(true), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	pane := c.Frame(false).Panes[0]
	if pane.View == nil || pane.Notice != "" || pane.Text != "" || viewText(t, pane) != "Count 0" {
		t.Fatalf("view pane = %+v", pane)
	}
	if c.stack[0].viewRevision == 0 || c.stack[0].viewBase != pane.View {
		t.Fatalf("view baseline = %d %p, pane view %p", c.stack[0].viewRevision, c.stack[0].viewBase, pane.View)
	}
	plain := NewController(testRenderer, newViewApp(t).App(), &recorder{}, inline)
	plain.Start(t.TempDir())
	if pane := plain.Frame(false).Panes[0]; pane.View != nil {
		t.Fatalf("a renderer without view/v1 got a view: %+v", pane)
	}
}

func TestViewActionPatchesTheViewInPlace(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(true), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	instance, revision := c.stack[0].instance, c.stack[0].viewRevision
	c.ViewAction(0, "add", map[string]string{"step": "1"})
	after := c.Frame(false).Panes[0]
	if viewText(t, after) != "Count 1" || a.count != 1 {
		t.Fatalf("after add: %q, count %d", viewText(t, after), a.count)
	}
	if c.stack[0].instance != instance || after.Key != before.Key {
		t.Fatalf("the screen was opened again: instance %q -> %q, key %q -> %q", instance, c.stack[0].instance, before.Key, after.Key)
	}
	if after.View == before.View || viewText(t, before) != "Count 0" {
		t.Fatal("the patch changed the tree the pane had already handed out")
	}
	if c.stack[0].viewRevision <= revision {
		t.Fatalf("view revision %d, was %d", c.stack[0].viewRevision, revision)
	}
	if got := a.got[0]; got["step"] != "1" {
		t.Fatalf("action values %v", got)
	}
	// The switch sends its new state.
	c.ViewAction(0, "power", map[string]string{"checked": "true"})
	if pane := c.Frame(false).Panes[0]; !pane.View.Children[2].Checked || c.stack[0].instance != instance {
		t.Fatalf("switch: %+v", pane.View.Children[2])
	}
	// A drop and a snap reach their handlers with the gesture's values.
	c.ViewAction(0, "snap", map[string]string{"snapId": "open", "x": "100", "y": "0"})
	if got := a.got[len(a.got)-1]; got["snapId"] != "open" || got["x"] != "100" {
		t.Fatalf("snap values %v", got)
	}
}

func TestViewActionsMustBeDeclaredByTheView(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(true), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	c.ViewAction(0, "missing", nil)
	c.ViewAction(3, "add", nil)
	c.ViewNavigate(0, "/elsewhere")
	if len(a.got) != 0 || c.Depth() != 1 {
		t.Fatalf("undeclared actions ran: %v, depth %d", a.got, c.Depth())
	}
	if !viewDeclares(nativeui.View{Kind: nativeui.ViewBox, Gestures: &nativeui.ViewGestures{Motion: &nativeui.ViewMotion{OnSnap: &nativeui.ViewAction{Action: "s"}}}}, "s") {
		t.Fatal("a motion snap action is declared")
	}
	if viewDeclares(nativeui.View{Kind: nativeui.ViewButton, Action: "x", Disabled: true}, "x") {
		t.Fatal("a disabled button declares its action")
	}
}

func TestViewButtonDestinationPushes(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(true), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	c.ViewNavigate(0, "/detail")
	frame := c.Frame(false)
	if c.Depth() != 2 || frame.Panes[len(frame.Panes)-1].Heading != "Detail" {
		t.Fatalf("depth %d, panes %+v", c.Depth(), frame.Panes)
	}
}

func TestLiveViewPatchesInPlace(t *testing.T) {
	a := newViewApp(t)
	surface := &recorder{}
	c := NewController(viewRenderer(true), a.App(), surface, inline)
	c.Start(t.TempDir())
	frame := c.Frame(false)
	if frame.Status != "Live updates" {
		t.Fatalf("status %q", frame.Status)
	}
	instance, key := c.stack[0].instance, frame.Panes[0].Key
	a.mu.Lock()
	a.count, a.version = 5, 1
	a.mu.Unlock()
	surface.fire()
	pane := c.Frame(false).Panes[0]
	if viewText(t, pane) != "Count 5" || c.stack[0].instance != instance || pane.Key != key {
		t.Fatalf("live: %q, instance %q (was %q), key %q (was %q)", viewText(t, pane), c.stack[0].instance, instance, pane.Key, key)
	}
	if c.stack[0].dataVersion != "1" {
		t.Fatalf("data version %q", c.stack[0].dataVersion)
	}
}

func TestStaleViewRevisionTakesTheFullScreen(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(true), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	instance := c.stack[0].instance
	c.stack[0].viewRevision += 40 // the runtime no longer has this baseline
	c.ViewAction(0, "add", nil)
	s := c.stack[0]
	if viewText(t, c.Frame(false).Panes[0]) != "Count 1" || s.instance != instance || s.viewBase != s.screen.View || s.viewRevision == 0 {
		t.Fatalf("instance %q (was %q), revision %d", s.instance, instance, s.viewRevision)
	}
	// The next refresh patches from the snapshot's revision.
	revision := s.viewRevision
	c.ViewAction(0, "add", nil)
	if viewText(t, c.Frame(false).Panes[0]) != "Count 2" || c.stack[0].viewRevision != revision+1 {
		t.Fatalf("revision %d, want %d", c.stack[0].viewRevision, revision+1)
	}
}

func TestViewWithoutPatchesOpensAgain(t *testing.T) {
	a := newViewApp(t)
	c := NewController(viewRenderer(false), a.App(), &recorder{}, inline)
	c.Start(t.TempDir())
	instance := c.stack[0].instance
	if c.stack[0].viewRevision != 0 {
		t.Fatalf("a view revision without view-patch/v1: %d", c.stack[0].viewRevision)
	}
	c.ViewAction(0, "add", nil)
	if viewText(t, c.Frame(false).Panes[0]) != "Count 1" || c.stack[0].instance == instance {
		t.Fatalf("instance %q, was %q", c.stack[0].instance, instance)
	}
}
