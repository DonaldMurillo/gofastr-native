package nativeframe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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
	app, err := nativeui.New("/counter",
		nativeui.Route{Path: "/counter", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			a.mu.Lock()
			count, on, version := a.count, a.on, a.version
			a.mu.Unlock()
			card := nativeui.Box(nativeui.TextNode("Drag me", nil)).WithID("card").
				WithGestures(nativeui.ViewGestures{Motion: &nativeui.ViewMotion{Axis: "x", MaxX: 100, SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 100}},
					OnSnap: &nativeui.ViewAction{Action: "snap"}}})
			root := nativeui.VStack(8, nativeui.TextNode("Count "+strconv.Itoa(count), nil).WithID("count"), nativeui.ButtonNode("Add", "add", map[string]string{"step": "1"}).WithID("add"),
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
			"add": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				a.record(req)
				a.mu.Lock()
				a.count++
				a.mu.Unlock()
				return nativeui.Result{}, nil
			},
			"power": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				a.record(req)
				a.mu.Lock()
				a.on = req.Values["checked"] == "true"
				a.mu.Unlock()
				return nativeui.Result{}, nil
			},
			"snap": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				a.record(req)
				return nativeui.Result{}, nil
			},
		}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "More about the counter."}, nil
		}},
	)
	mustErr(t, err)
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
		Stop:    func() error { return nil },
		Root:    func() string { return "/counter" },
		Command: func(payload string) (string, error) { return a.runtime.CommandJSON(context.Background(), payload) },
	}
}

func viewRenderer(patch bool) Renderer {
	r := testRenderer
	r.Capabilities = maps.Clone(r.Capabilities)
	r.Capabilities[nativeui.CapabilityView] = nativeui.SupportAvailable
	if patch {
		r.Capabilities[nativeui.CapabilityViewPatch] = nativeui.SupportAvailable
	}
	return r
}

func startViewCtrl(t *testing.T, patch bool) (*viewApp, *Controller, *recorder) {
	t.Helper()
	a, surface := newViewApp(t), &recorder{}
	c := NewController(viewRenderer(patch), a.App(), surface, inline)
	c.Start(t.TempDir())
	return a, c, surface
}

func viewText(t *testing.T, pane PaneView) string {
	t.Helper()
	mustErrIf(t, pane.View == nil || len(pane.View.Children) == 0, "pane has no view: %+v", pane)
	return pane.View.Children[0].Text
}

func TestPaneCarriesTheViewOnlyWithViewSupport(t *testing.T) {
	_, c, _ := startViewCtrl(t, true)
	pane := c.Frame(false).Panes[0]
	mustErrIf(t, pane.View == nil || pane.Notice != "" || pane.Text != "" || viewText(t, pane) != "Count 0", "view pane = %+v", pane)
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
	a, c, _ := startViewCtrl(t, true)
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
	mustErrIf(t, after.View == before.View || viewText(t, before) != "Count 0", "the patch changed the tree the pane had already handed out")
	if c.stack[0].viewRevision <= revision || a.got[0]["step"] != "1" {
		t.Fatalf("view revision %d (was %d), action values %v", c.stack[0].viewRevision, revision, a.got[0])
	}
	c.ViewAction(0, "power", map[string]string{"checked": "true"})
	if pane := c.Frame(false).Panes[0]; !pane.View.Children[2].Checked || c.stack[0].instance != instance {
		t.Fatalf("switch: %+v", pane.View.Children[2])
	}
	c.ViewAction(0, "snap", map[string]string{"snapId": "open", "x": "100", "y": "0"})
	if got := a.got[len(a.got)-1]; got["snapId"] != "open" || got["x"] != "100" {
		t.Fatalf("snap values %v", got)
	}
}

func TestViewActionsMustBeDeclaredByTheView(t *testing.T) {
	a, c, _ := startViewCtrl(t, true)
	c.ViewAction(0, "missing", nil)
	c.ViewAction(3, "add", nil)
	c.ViewNavigate(0, "/elsewhere")
	if len(a.got) != 0 || c.Depth() != 1 {
		t.Fatalf("undeclared actions ran: %v, depth %d", a.got, c.Depth())
	}
	mustErrIf(t, !viewDeclares(nativeui.View{Kind: nativeui.ViewBox, Gestures: &nativeui.ViewGestures{Motion: &nativeui.ViewMotion{OnSnap: &nativeui.ViewAction{Action: "s"}}}}, "s"),
		"a motion snap action is declared")
	mustErrIf(t, viewDeclares(nativeui.View{Kind: nativeui.ViewButton, Action: "x", Disabled: true}, "x"), "a disabled button declares its action")
	for _, node := range []nativeui.View{
		nativeui.Box().WithGestures(nativeui.ViewGestures{OnHold: &nativeui.HoldAction{Action: "gesture"}}),
		nativeui.Box().WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "gesture"}}),
	} {
		if !viewDeclares(node, "gesture") {
			t.Fatalf("gesture action is missing from the view: %+v", node.Gestures)
		}
	}
}

func TestViewButtonDestinationPushes(t *testing.T) {
	_, c, _ := startViewCtrl(t, true)
	c.ViewNavigate(0, "/detail")
	if frame := c.Frame(false); c.Depth() != 2 || frame.Panes[len(frame.Panes)-1].Heading != "Detail" {
		t.Fatalf("depth %d, panes %+v", c.Depth(), frame.Panes)
	}
}

func TestLiveViewPatchesInPlace(t *testing.T) {
	a, c, surface := startViewCtrl(t, true)
	frame := c.Frame(false)
	mustErrIf(t, frame.Status != "Live updates", "status %q", frame.Status)
	instance, key := c.stack[0].instance, frame.Panes[0].Key
	a.mu.Lock()
	a.count, a.version = 5, 1
	a.mu.Unlock()
	surface.fire()
	pane := c.Frame(false).Panes[0]
	if viewText(t, pane) != "Count 5" || c.stack[0].instance != instance || pane.Key != key || c.stack[0].dataVersion != "1" {
		t.Fatalf("live: %q, instance %q (was %q), key %q (was %q), version %q", viewText(t, pane), c.stack[0].instance, instance, pane.Key, key, c.stack[0].dataVersion)
	}
}

func TestStaleViewRevisionTakesTheFullScreen(t *testing.T) {
	_, c, _ := startViewCtrl(t, true)
	instance := c.stack[0].instance
	c.stack[0].viewRevision += 40
	c.ViewAction(0, "add", nil)
	s := c.stack[0]
	if viewText(t, c.Frame(false).Panes[0]) != "Count 1" || s.instance != instance || s.viewBase != s.screen.View || s.viewRevision == 0 {
		t.Fatalf("instance %q (was %q), revision %d", s.instance, instance, s.viewRevision)
	}
	revision := s.viewRevision
	c.ViewAction(0, "add", nil)
	if viewText(t, c.Frame(false).Panes[0]) != "Count 2" || c.stack[0].viewRevision != revision+1 {
		t.Fatalf("revision %d, want %d", c.stack[0].viewRevision, revision+1)
	}
}

func TestViewWithoutPatchesOpensAgain(t *testing.T) {
	_, c, _ := startViewCtrl(t, false)
	instance := c.stack[0].instance
	if c.stack[0].viewRevision != 0 {
		t.Fatalf("a view revision without view-patch/v1: %d", c.stack[0].viewRevision)
	}
	c.ViewAction(0, "add", nil)
	if viewText(t, c.Frame(false).Panes[0]) != "Count 1" || c.stack[0].instance == instance {
		t.Fatalf("instance %q, was %q", c.stack[0].instance, instance)
	}
}

func interceptViewCommands(t *testing.T, app App, intercept func(nativeui.Command) (*nativeui.Reply, error)) App {
	t.Helper()
	run := app.Command
	app.Command = func(payload string) (string, error) {
		var cmd nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &cmd))
		reply, err := intercept(cmd)
		if err != nil {
			return "", err
		}
		if reply == nil {
			return run(payload)
		}
		reply.Version = nativeui.ProtocolVersion
		encoded, err := json.Marshal(reply)
		return string(encoded), err
	}
	return app
}

func TestViewActionReopensWhenRefreshCannotApply(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*nativeui.Reply) error
	}{
		{"wrong base", func(r *nativeui.Reply) error { r.ViewPatch.BaseRevision++; return nil }},
		{"revision unchanged", func(r *nativeui.Reply) error { r.ViewRevision = r.ViewPatch.BaseRevision; return nil }},
		{"revision goes backwards", func(r *nativeui.Reply) error { r.ViewRevision = r.ViewPatch.BaseRevision - 1; return nil }},
		{"unknown operation", func(r *nativeui.Reply) error { r.ViewPatch.Ops[0].Op = "unknown"; return nil }},
		{"invalid path", func(r *nativeui.Reply) error { r.ViewPatch.Ops[0].Path = []int{999}; return nil }},
		{"transport error", func(*nativeui.Reply) error { return errors.New("refresh failed") }},
		{"error reply", func(r *nativeui.Reply) error { r.Error = &nativeui.ActionError{Code: "conflict"}; return nil }},
		{"unchanged at a different revision", func(r *nativeui.Reply) error { r.Changed = false; return nil }},
		{"snapshot for a different route", func(r *nativeui.Reply) error {
			r.ViewPatch, r.Screen = nil, &nativeui.Screen{Route: "/detail"}
			return nil
		}},
		{"snapshot with a form", func(r *nativeui.Reply) error {
			r.ViewPatch, r.Screen = nil, &nativeui.Screen{Route: "/counter", Form: &nativeui.Form{}}
			return nil
		}},
		{"snapshot with no revision", func(r *nativeui.Reply) error {
			r.ViewPatch, r.Screen, r.ViewRevision = nil, &nativeui.Screen{Route: "/counter"}, 0
			return nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, refreshes := newViewApp(t), 0
			app := interceptViewCommands(t, a.App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
				if cmd.Kind != "refresh-view" {
					return nil, nil
				}
				refreshes++
				reply := &nativeui.Reply{Changed: true, ViewRevision: cmd.ViewRevision + 1,
					ViewPatch: &nativeui.ViewPatch{BaseRevision: cmd.ViewRevision, Ops: []nativeui.ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Stale"}}}}
				return reply, tt.mutate(reply)
			})
			c := NewController(viewRenderer(true), app, &recorder{}, inline)
			c.Start(t.TempDir())
			old := c.stack[0]
			c.ViewAction(0, "add", nil)
			pane := c.Frame(false).Panes[0]
			if refreshes != 1 || c.stack[0].instance == old.instance || viewText(t, pane) != "Count 1" || a.count != 1 {
				t.Fatalf("invalid refresh did not recover without replay: refreshes %d, count %d, instance %q, view %q", refreshes, a.count, c.stack[0].instance, viewText(t, pane))
			}
		})
	}
}

func TestViewRefreshKeepsSessionBaselineAndComponentsConsistent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*session, *nativeui.Reply)
		wantOK  bool
		applied bool
	}{
		{"session advanced", func(s *session, _ *nativeui.Reply) { s.viewRevision += 2 }, false, false},
		{"session closed", func(s *session, _ *nativeui.Reply) { s.closed = true }, true, false},
		{"component removal", func(_ *session, r *nativeui.Reply) { r.ComponentsUpdated = true }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reply nativeui.Reply
			app := interceptViewCommands(t, newViewApp(t).App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
				if cmd.Kind == "refresh-view" {
					return &reply, nil
				}
				return nil, nil
			})
			q := &queue{}
			c := NewController(viewRenderer(true), app, &recorder{}, q.run)
			c.Start(t.TempDir())
			q.drain(t)
			s := c.stack[0]
			old := s.viewBase
			s.screen.Components = []extension.Component{{ID: "old"}}
			reply = nativeui.Reply{Changed: true, ViewRevision: s.viewRevision + 1,
				ViewPatch: &nativeui.ViewPatch{BaseRevision: s.viewRevision, Ops: []nativeui.ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Patched"}}}}
			called, ok := false, false
			c.refreshView(s, func(result bool) { called, ok = true, result })
			tc.change(s, &reply)
			q.drain(t)
			if !called || ok != tc.wantOK || (s.viewBase != old) != tc.applied || (len(s.screen.Components) == 0) != tc.applied {
				t.Fatalf("called %t, accepted %t, changed view %t, components %v", called, ok, s.viewBase != old, s.screen.Components)
			}
		})
	}
}

func TestViewRefreshClearsRevisionWhenSnapshotRemovesView(t *testing.T) {
	app := interceptViewCommands(t, newViewApp(t).App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
		if cmd.Kind != "refresh-view" {
			return nil, nil
		}
		return &nativeui.Reply{Changed: true, ViewRevision: cmd.ViewRevision + 1, Screen: &nativeui.Screen{Route: "/counter", Text: "No view"}}, nil
	})
	c := NewController(viewRenderer(true), app, &recorder{}, inline)
	c.Start(t.TempDir())
	s := c.stack[0]
	c.ViewAction(0, "add", nil)
	if c.stack[0] != s || s.viewBase != nil || s.viewRevision != 0 || c.viewPatchable(s) {
		t.Fatalf("snapshot without a view kept its baseline or reopened the screen: %p, %d", s.viewBase, s.viewRevision)
	}
}

func TestViewInputRequiresAvailablePaneAndEnabledControls(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*Controller)
	}{
		{"busy", func(c *Controller) { c.busy = true }},
		{"leave confirmation", func(c *Controller) { c.asking = true }},
		{"covered by sheet", func(c *Controller) { c.sheetAt = 1 }},
		{"unsupported screen", func(c *Controller) { c.stack[0].screen.Requires = []nativeui.Requirement{{Capability: "missing/v1"}} }},
		{"disabled controls", func(c *Controller) {
			root := nativeui.VStack(0, nativeui.View{Kind: nativeui.ViewButton, Action: "add", Disabled: true},
				nativeui.View{Kind: nativeui.ViewButton, Destination: "/detail", Disabled: true})
			c.stack[0].screen.View = &root
		}},
		{"undeclared input", func(c *Controller) { root := nativeui.TextNode("No controls", nil); c.stack[0].screen.View = &root }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands []string
			app := interceptViewCommands(t, newViewApp(t).App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
				commands = append(commands, cmd.Kind)
				return nil, nil
			})
			c := NewController(viewRenderer(true), app, &recorder{}, inline)
			c.Start(t.TempDir())
			tc.block(c)
			commands = nil
			c.ViewAction(0, "add", nil)
			c.ViewNavigate(0, "/detail")
			if len(commands) != 0 || c.Depth() != 1 {
				t.Fatalf("blocked input sent %v and left depth %d", commands, c.Depth())
			}
		})
	}
}

func TestViewPatchabilityRequiresNegotiatedViewBaseline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove func(*Controller, *session)
	}{
		{"capability", func(c *Controller, _ *session) { delete(c.renderer.Capabilities, nativeui.CapabilityViewPatch) }},
		{"revision", func(_ *Controller, s *session) { s.viewRevision = 0 }},
		{"baseline", func(_ *Controller, s *session) { s.viewBase = nil }},
		{"current view", func(_ *Controller, s *session) { s.screen.View = nil }},
		{"non-form", func(_ *Controller, s *session) { s.screen.Form = &nativeui.Form{} }},
		{"open session", func(_ *Controller, s *session) { s.closed = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c, _ := startViewCtrl(t, true)
			s := c.stack[0]
			mustErrIf(t, !c.viewPatchable(s), "valid view cannot be patched")
			tc.remove(c, s)
			mustErrIf(t, c.viewPatchable(s), "an incomplete view baseline can still be patched")
		})
	}
}

func TestViewHelloFallsBackForLegacyRuntime(t *testing.T) {
	for _, rejected := range []nativeui.Capability{nativeui.CapabilityView, nativeui.CapabilityViewPatch} {
		t.Run(string(rejected), func(t *testing.T) {
			attempts := 0
			app := interceptViewCommands(t, newViewApp(t).App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
				if cmd.Kind != "hello" {
					return nil, nil
				}
				attempts++
				if _, ok := cmd.Hello.Capabilities[rejected]; ok {
					return &nativeui.Reply{Error: &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", rejected)}}, nil
				}
				return nil, nil
			})
			app.Root = func() string { return "/detail" }
			c := NewController(viewRenderer(true), app, &recorder{}, inline)
			c.Start(t.TempDir())
			if attempts != 2 || c.Depth() != 1 || c.renderer.Capabilities[rejected] == nativeui.SupportAvailable {
				t.Fatalf("legacy hello: attempts %d, depth %d, capabilities %v", attempts, c.Depth(), c.renderer.Capabilities)
			}
		})
	}
}

func TestViewLiveRefreshReopensOlderOrRecoveringSessions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		older     bool
		recovered bool
		wantPatch bool
	}{
		{"newest view", false, false, true},
		{"older view", true, false, false},
		{"recovering view", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refreshes := 0
			app := interceptViewCommands(t, newViewApp(t).App(), func(cmd nativeui.Command) (*nativeui.Reply, error) {
				if cmd.Kind == "refresh-view" {
					refreshes++
				}
				return nil, nil
			})
			c := NewController(viewRenderer(true), app, &recorder{}, inline)
			c.Start(t.TempDir())
			s := c.stack[0]
			if tc.older {
				c.opened++
			}
			s.liveRetries, s.liveRecovered = 2, true
			c.refreshLive(s, tc.recovered)
			if (refreshes == 1) != tc.wantPatch || (c.stack[0] == s) != tc.wantPatch {
				t.Fatalf("refreshes %d, session kept %t", refreshes, c.stack[0] == s)
			}
			mustErrIf(t, tc.wantPatch && (s.liveRetries != 0 || s.liveRecovered), "successful patch did not reset watch recovery")
		})
	}
}

type viewportApp struct {
	mu       sync.Mutex
	rendered []nativeui.Viewport
	commands []nativeui.Command
	runtime  *nativeui.Runtime
	app      *nativeui.App
}

func newViewportApp(t *testing.T) *viewportApp {
	t.Helper()
	a := &viewportApp{}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			a.mu.Lock()
			a.rendered = append(a.rendered, request.Viewport)
			a.mu.Unlock()
			label := "Phone"
			if request.Viewport.IsTablet() {
				label = "Tablet"
			}
			root := nativeui.VStack(8, nativeui.TextNode(label, nil).WithID("label")).WithID("root")
			return nativeui.Screen{Title: "Home", View: &root}, nil
		}},
	)
	mustErr(t, err)
	a.app = app
	return a
}

func (a *viewportApp) App() App {
	return App{Name: "Viewport", ID: "dev.example.viewport",
		Start: func(string) error {
			var err error
			a.runtime, err = nativeui.NewRuntime(a.app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err == nil {
				a.mu.Lock()
				a.commands = append(a.commands, command)
				a.mu.Unlock()
			}
			return a.runtime.CommandJSON(context.Background(), payload)
		},
	}
}

func (a *viewportApp) kinds(kind string) []nativeui.Command {
	a.mu.Lock()
	defer a.mu.Unlock()
	var matched []nativeui.Command
	for _, command := range a.commands {
		if command.Kind == kind {
			matched = append(matched, command)
		}
	}
	return matched
}

func viewportRenderer() Renderer {
	r := viewRenderer(true)
	r.Capabilities[nativeui.CapabilityViewport] = nativeui.SupportAvailable
	return r
}

func TestViewportGoesWithOpenAfterNegotiation(t *testing.T) {
	a := newViewportApp(t)
	surface := &recorder{}
	c := NewController(viewportRenderer(), a.App(), surface, inline)
	c.SetViewport(nativeui.Viewport{Width: 390.2, Height: 844.4, Scale: 3, DeviceClass: nativeui.DeviceClassPhone})
	mustErrIf(t, surface.pending() != 0, "a viewport before connecting waits for negotiation")
	c.Start(t.TempDir())
	hellos := a.kinds("hello")
	mustErrIf(t, len(hellos) != 1 || hellos[0].Hello.Viewport != nil || hellos[0].Hello.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable, "hello = %+v", hellos)
	opens := a.kinds("open")
	want := nativeui.Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: nativeui.DeviceClassPhone,
		Orientation: nativeui.OrientationPortrait, SizeClass: nativeui.SizeClassCompact}
	mustErrIf(t, len(opens) != 1 || opens[0].Viewport == nil || *opens[0].Viewport != want, "open viewport = %+v", opens)
	if text := viewText(t, c.Frame(false).Panes[0]); text != "Phone" {
		t.Fatalf("first layout = %q", text)
	}
	if got := a.rendered[0]; got != want {
		t.Fatalf("rendered viewport = %+v", got)
	}
}

func TestViewportResizePatchesTheViewInPlace(t *testing.T) {
	a := newViewportApp(t)
	surface := &recorder{}
	c := NewController(viewportRenderer(), a.App(), surface, inline)
	c.SetViewport(nativeui.Viewport{Width: 390, Height: 844, Scale: 3})
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	instance, revision := c.stack[0].instance, c.stack[0].viewRevision
	c.SetViewport(nativeui.Viewport{Width: 390.4, Height: 843.6, Scale: 3})
	if surface.pending() != 0 {
		t.Fatalf("a rounded repeat scheduled a report: %d timers", surface.pending())
	}
	c.SetViewport(nativeui.Viewport{Width: 700, Height: 844, Scale: 3})
	c.SetViewport(nativeui.Viewport{Width: 900, Height: 844, Scale: 3})
	c.SetViewport(nativeui.Viewport{Width: 1180, Height: 820, Scale: 3})
	if surface.pending() != 1 || surface.timers[len(surface.timers)-1].delay != ViewportDelay {
		t.Fatalf("pending timers = %d", surface.pending())
	}
	mustErrIf(t, len(a.kinds("viewport")) != 0, "a viewport was sent before the resize settled")
	surface.fire()
	sent := a.kinds("viewport")
	mustErrIf(t, len(sent) != 1 || sent[0].Viewport == nil || sent[0].Viewport.Width != 1180 || sent[0].Instance != instance || sent[0].ViewRevision != revision,
		"viewport commands = %+v", sent)
	after := c.Frame(false).Panes[0]
	if viewText(t, after) != "Tablet" {
		t.Fatalf("after resize: %q", viewText(t, after))
	}
	if c.stack[0].instance != instance || after.Key != before.Key || c.stack[0].viewRevision <= revision {
		t.Fatalf("the screen was opened again: instance %q -> %q, key %q -> %q", instance, c.stack[0].instance, before.Key, after.Key)
	}
	if len(a.kinds("open")) != 1 {
		t.Fatalf("a resize reopened the screen: %d opens", len(a.kinds("open")))
	}
	c.sendViewport()
	mustErrIf(t, len(a.kinds("viewport")) != 1, "an unchanged viewport was sent again")
}

func TestViewportDefersWhileCommandsAreInFlight(t *testing.T) {
	for _, awaitingAnswer := range []bool{false, true} {
		a := newViewportApp(t)
		surface := &recorder{}
		c := NewController(viewportRenderer(), a.App(), surface, inline)
		c.Start(t.TempDir())
		c.busy, c.asking = !awaitingAnswer, awaitingAnswer
		c.SetViewport(nativeui.Viewport{Width: 390, Height: 844})
		surface.fire()
		if len(a.kinds("viewport")) != 0 || surface.pending() != 1 {
			t.Fatalf("viewport was not deferred: busy=%t, asking=%t", c.busy, c.asking)
		}
		c.busy, c.asking = false, false
		surface.fire()
		mustErrIf(t, len(a.kinds("viewport")) != 1, "the settled viewport was not sent when the command finished")
		c.SetViewport(nativeui.Viewport{Width: 844, Height: 390})
		mustErr(t, c.Shutdown())
		mustErrIf(t, surface.pending() != 0, "shutdown left a queued viewport report")
	}
}

func TestViewportRefreshHandlesPendingAndInvalidPatches(t *testing.T) {
	for _, tc := range []struct {
		name            string
		reply           nativeui.Reply
		wantRenderCount int
	}{
		{name: "pending action", reply: nativeui.Reply{Error: &nativeui.ActionError{Code: "pending"}}, wantRenderCount: 1},
		{name: "stale baseline", reply: nativeui.Reply{Changed: true}, wantRenderCount: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newViewportApp(t)
			app := a.App()
			command := app.Command
			var followUp []string
			app.Command = func(payload string) (string, error) {
				var wire nativeui.Command
				if err := json.Unmarshal([]byte(payload), &wire); err != nil {
					return "", err
				}
				if wire.Kind == "viewport" {
					reply := tc.reply
					reply.Version = nativeui.ProtocolVersion
					raw, err := json.Marshal(reply)
					return string(raw), err
				}
				followUp = append(followUp, wire.Kind)
				return command(payload)
			}
			surface := &recorder{}
			c := NewController(viewportRenderer(), app, surface, inline)
			c.Start(t.TempDir())
			c.SetViewport(nativeui.Viewport{Width: 1024, Height: 768})
			surface.fire()
			if got := len(a.rendered); got != tc.wantRenderCount {
				t.Fatalf("render count = %d, want %d; commands %v", got, tc.wantRenderCount, followUp)
			}
		})
	}
}

func TestViewportReportsSizeWithoutRefreshingNonViewPane(t *testing.T) {
	a := newViewportApp(t)
	surface := &recorder{}
	c := NewController(viewportRenderer(), a.App(), surface, inline)
	c.Start(t.TempDir())
	c.stack[0].screen.View = nil
	c.SetViewport(nativeui.Viewport{Width: 1024, Height: 768})
	surface.fire()
	reports := a.kinds("viewport")
	if len(reports) != 1 || reports[0].Instance != "" || len(a.rendered) != 1 {
		t.Fatalf("non-view pane was refreshed: reports %+v, renders %d", reports, len(a.rendered))
	}
}

func TestViewportIgnoredWithoutTheCapability(t *testing.T) {
	a := newViewportApp(t)
	surface := &recorder{}
	r := viewRenderer(true)
	c := NewController(r, a.App(), surface, inline)
	c.SetViewport(nativeui.Viewport{Width: 1024, Height: 768})
	c.Start(t.TempDir())
	if hello := a.kinds("hello"); len(hello) != 1 || hello[0].Hello.Viewport != nil {
		t.Fatalf("hello without viewport/v1 carried a viewport: %+v", hello)
	}
	c.SetViewport(nativeui.Viewport{Width: 390, Height: 844})
	mustErrIf(t, surface.pending() != 0 || len(a.kinds("viewport")) != 0 || !c.Viewport().IsZero(), "a renderer without viewport/v1 reported its size")
}

func TestViewportDroppedWithLegacyRuntime(t *testing.T) {
	a := newViewportApp(t)
	app := a.App()
	command := app.Command
	var hellos, opens int
	app.Command = func(payload string) (string, error) {
		var wire nativeui.Command
		if err := json.Unmarshal([]byte(payload), &wire); err != nil {
			return "", err
		}
		if wire.Viewport != nil || (wire.Hello != nil && wire.Hello.Viewport != nil) {
			return "", errors.New("nativeui: invalid command")
		}
		switch wire.Kind {
		case "hello":
			hellos++
			if _, advertised := wire.Hello.Capabilities[nativeui.CapabilityViewport]; advertised {
				reply := nativeui.Reply{Version: nativeui.ProtocolVersion,
					Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "viewport/v1"`}}
				raw, err := json.Marshal(reply)
				return string(raw), err
			}
		case "open":
			opens++
		case "viewport":
			t.Error("legacy runtime received a resize")
		}
		return command(payload)
	}
	surface := &recorder{}
	c := NewController(viewportRenderer(), app, surface, inline)
	c.SetViewport(nativeui.Viewport{Width: 390, Height: 844})
	c.Start(t.TempDir())
	if !c.Started() || hellos != 2 || opens != 1 || len(surface.alerts) != 0 {
		t.Fatalf("legacy startup: started=%t, hellos=%d, opens=%d, alerts=%v", c.Started(), hellos, opens, surface.alerts)
	}
	c.SetViewport(nativeui.Viewport{Width: 844, Height: 390})
	if surface.pending() != 0 || !a.rendered[0].IsZero() {
		t.Fatalf("legacy viewport: timers=%d, renders=%+v", surface.pending(), a.rendered)
	}
}

func TestMapFormPreservesNumberRange(t *testing.T) {
	bounds := nativeui.NumberRange{Min: -10.5, Max: 10.5}
	view := mapForm(nativeui.Form{Fields: []nativeui.Field{
		{Key: "offset", Label: "Offset", Kind: "number", Value: "-1.5", Number: &bounds},
		{Key: "plain", Label: "Plain", Kind: "text"},
	}})
	bounds.Min = 99
	offset := field(view, "offset")
	mustErrIf(t, offset.Number == nil || offset.Number.Min != -10.5 || offset.Number.Max != 10.5, "number bounds = %+v, want [-10.5, 10.5]", offset.Number)
	mustErrIf(t, field(view, "plain").Number != nil, "non-number field unexpectedly has Number bounds")
}

func TestLegacyHelloDowngradesUnsupportedControlCapabilities(t *testing.T) {
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Home", Text: "Ready"}, nil
		}},
		nativeui.Route{Path: "/progress", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Progress", Progress: &nativeui.Progress{Label: "Work", Value: 1, Max: 4}}, nil
		}},
	)
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	rejected := map[nativeui.Capability]bool{
		nativeui.CapabilityNumberField:     true,
		nativeui.CapabilitySecureTextField: true,
		nativeui.CapabilitySlider:          true,
		nativeui.CapabilityProgress:        true,
	}
	hellos := 0
	var lastHello map[nativeui.Capability]nativeui.Support
	bound := App{
		Name:  "Legacy",
		ID:    "dev.example.legacy",
		Start: func(string) error { return nil },
		Stop:  func() error { return nil },
		Root:  func() string { return "/" },
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				hellos++
				lastHello = maps.Clone(cmd.Hello.Capabilities)
				for _, capability := range legacyDowngradableCapabilities {
					if rejected[capability] {
						if _, ok := cmd.Hello.Capabilities[capability]; ok {
							reply := nativeui.Reply{
								Version: nativeui.ProtocolVersion,
								Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", capability)},
							}
							encoded, _ := json.Marshal(reply)
							return string(encoded), nil
						}
					}
				}
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}
	origCaps := maps.Clone(testRenderer.Capabilities)
	origCaps[nativeui.CapabilityNumberField] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilitySlider] = nativeui.SupportAvailable
	origCaps[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	snapshot := maps.Clone(origCaps)
	r := Renderer{Name: "gtk", Label: "GTK", Capabilities: origCaps}
	surface := &recorder{}
	c := NewController(r, bound, surface, inline)
	c.Start(t.TempDir())
	if !c.Started() || len(surface.alerts) != 0 {
		t.Fatalf("legacy hello failed: started=%v alerts=%v", c.Started(), surface.alerts)
	}
	mustErrIf(t, hellos != 5, "hello attempts = %d, want 5 (4 downgrades + final)", hellos)
	for capability := range rejected {
		if _, ok := lastHello[capability]; ok {
			t.Errorf("final hello still advertised %s", capability)
		}
		if _, ok := c.renderer.Capabilities[capability]; ok {
			t.Errorf("controller renderer still advertises downgraded %s", capability)
		}
	}
	mustErrIf(t, !maps.Equal(origCaps, snapshot), "caller's capability map was mutated: got %v, want %v", origCaps, snapshot)
	blocked := c.renderer.MapScreen(nativeui.Screen{
		Title:    "Progress",
		Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityProgress}},
		Progress: &nativeui.Progress{Label: "Work", Value: 1, Max: 4},
	})
	mustErrIf(t, blocked.Text == "" || blocked.Progress != nil, "downgraded capability was not blocked: %+v", blocked)
	badApp := bound
	badApp.Command = func(payload string) (string, error) {
		reply := nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "navigation/v1"`}}
		encoded, _ := json.Marshal(reply)
		return string(encoded), nil
	}
	badSurface := &recorder{}
	bad := NewController(r, badApp, badSurface, inline)
	bad.Start(t.TempDir())
	if bad.Started() || len(badSurface.alerts) != 1 {
		t.Fatalf("core capability rejection did not fail cleanly: started=%v alerts=%v", bad.Started(), badSurface.alerts)
	}
}

func TestMapFormAndControllerPreserveCombobox(t *testing.T) {
	options := []nativeui.Option{{Value: "alpha", Label: "Alpha Launch"}, {Value: "beta", Label: "Beta Migration"}, {Value: "old", Label: "Archived", Disabled: true}}
	screen := nativeui.Screen{
		Title: "Issues",
		List: &nativeui.List{
			Filters: []nativeui.Field{{Key: "project", Label: "Project", Kind: nativeui.FieldCombobox, Value: "alpha", Options: options}}},
		Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "project", Label: "Project", Kind: nativeui.FieldCombobox, Value: "alpha", Options: options}}}}
	pane := testRenderer.MapScreen(screen)
	mustErrIf(t, pane.Form == nil || len(pane.Form.Fields) != 1 || pane.Form.Fields[0].Kind != nativeui.FieldCombobox, "form combobox kind not preserved: %+v", pane.Form)
	if len(pane.Form.Fields[0].Options) != 3 {
		t.Fatalf("form combobox options = %d, want 3", len(pane.Form.Fields[0].Options))
	}
	mustErrIf(t, pane.List == nil || len(pane.List.Filters) != 1 || pane.List.Filters[0].Kind != nativeui.FieldCombobox, "list combobox filter not preserved: %+v", pane.List)
	app, err := nativeui.New("/form", nativeui.Route{
		Path: "/form",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Edit",
				Form: &nativeui.Form{Fields: []nativeui.Field{{
					Key:     "project",
					Label:   "Project",
					Kind:    nativeui.FieldCombobox,
					Value:   "alpha",
					Options: options,
				}}},
			}, nil
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	bound := App{
		Name:    "Combo",
		ID:      "dev.example.combo",
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Root:    func() string { return "/form" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	c := NewController(testRenderer, bound, &recorder{}, inline)
	c.Start(t.TempDir())
	c.Edit(0, "project", "old")
	if got := c.Frame(false).Panes[0].Form.Fields[0].Value; got != "alpha" {
		t.Fatalf("disabled combobox option was accepted: value = %q, want alpha", got)
	}
	c.Edit(0, "project", "beta")
	if got := c.Frame(false).Panes[0].Form.Fields[0].Value; got != "beta" {
		t.Fatalf("enabled combobox option was rejected: value = %q, want beta", got)
	}
}

func TestSecureTextControllerKeepsInputOnlyForExplicitActions(t *testing.T) {
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Secure fields", FileDropAction: "drop",
				Actions: []nativeui.Action{{ID: "use", Label: "Use"}, {ID: "drop", Label: "Import"}},
				Form: &nativeui.Form{Draft: &nativeui.Draft{Key: "secure-test"}, Fields: []nativeui.Field{
					{Key: "sample", Label: "Sample", Kind: nativeui.FieldSecureText},
					{Key: "fixed", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
					{Key: "note", Label: "Note", Kind: "text"},
				}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"use": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"drop": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "drop",
					StreamPick: &files.StreamPick{Title: "Import", MaxBytes: 16}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"drop": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	binding := bindFileTestApp(t, app)
	handle := binding.App.Command
	var commands []nativeui.Command
	binding.App.Command = func(payload string) (string, error) {
		var command nativeui.Command
		mustErr(t, json.Unmarshal([]byte(payload), &command))
		commands = append(commands, command)
		return handle(payload)
	}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
	renderer.FileDrop = true
	c := NewController(renderer, binding.App, &streamRecorder{}, inline)
	c.Start(t.TempDir())
	s := c.at(0)
	mustErrIf(t, s == nil || !s.isForm(), "secure form did not open")
	if _, exists := s.values["sample"]; exists {
		t.Fatal("the secure field was initialized in draft values")
	}
	assertField := func(want string) {
		t.Helper()
		form := c.Frame(true).Panes[0].Form
		mustErrIf(t, form == nil || form.Fields[0].Kind != nativeui.FieldSecureText || form.Fields[0].Value != want, "the secure field did not use its volatile input")
	}
	c.Edit(0, "sample", "fixture input")
	c.Edit(0, "fixed", "read-only input")
	c.Edit(0, "note", "ordinary draft")
	assertField("fixture input")
	if _, exists := s.secure["fixed"]; exists {
		t.Fatal("a read-only secure field accepted an edit")
	}
	c.checkpoint(s)
	pane := c.Frame(true).Panes[0]
	mustErrIf(t, pane.FileDrop == nil, "the form has no file-drop target")
	c.DropFile(*pane.FileDrop, func(_ string, _ nativeui.FileRequest, done func(nativeui.FileResult)) {
		done(nativeui.FileResult{Status: nativeui.EffectCancelled})
	})
	assertField("fixture input")
	c.Action(0, "use")
	assertField("")
	var checkpoint, drop, action bool
	for _, command := range commands {
		value, present := command.Values["sample"]
		switch {
		case command.Kind == "checkpoint":
			checkpoint = true
			if present || command.Values["note"] != "ordinary draft" {
				t.Error("checkpoint did not send only the ordinary draft")
			}
		case command.Kind == "action" && command.FileDrop:
			drop = true
			if present {
				t.Error("file drop sent secure input")
			}
		case command.Kind == "action" && command.Action == "use":
			action = true
			if !present || value != "fixture input" {
				t.Error("explicit action did not send the secure input")
			}
		default:
			if present {
				t.Errorf("%s sent secure input", command.Kind)
			}
		}
	}
	mustErrIf(t, !checkpoint || !drop || !action, "the fixture did not exercise checkpoint, drop and action")
	c.Edit(0, "sample", "second input")
	c.closeSession(s)
	mustErrIf(t, len(s.secure) != 0, "closing the session retained secure input")
	c.Edit(0, "sample", "late input")
	mustErrIf(t, len(s.secure) != 0, "a closed session accepted a late edit")
}

func TestRichTextReloadKeepsPaneKey(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityRichText] = nativeui.SupportAvailable
	c := NewController(renderer, app, &recorder{}, inline)
	t.Cleanup(func() { _ = c.Shutdown() })
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	mustErrIf(t, len(before.RichText) == 0 || !before.RichText[0].Bold || !strings.Contains(before.RichText.PlainText(), "10 a.m. to 4 p.m."), "initial pane = %+v", before)
	c.Action(0, "update")
	after := c.Frame(false).Panes[0]
	if after.Key != before.Key || c.Depth() != 1 || len(after.RichText) == 0 || !strings.Contains(after.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("after the reload: pane = %+v, depth = %d, want key %q", after, c.Depth(), before.Key)
	}
}
