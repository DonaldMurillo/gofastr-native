package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestSecondaryWindowRoutes(t *testing.T) {
	var sessions windowSessions
	for _, route := range []string{"", "detail", "//host", "/a//b", "/a/..", "/{id}", "/x?y", "/x#y", "/x\\y", "/%2f", "/x\n"} {
		if _, err := sessions.reserve(route, 1); err == nil {
			t.Errorf("accepted %q", route)
		}
	}
	for i := 1; i <= maxSecondaryWindows; i++ {
		if id, err := sessions.reserve(fmt.Sprintf("/%d", i), uintptr(i)); err != nil || id != uintptr(i) {
			t.Fatalf("window %d: id %d, error %v", i, id, err)
		}
	}
	if id, err := sessions.reserve("/1", 99); id != 1 || err != nil {
		t.Fatalf("reuse at limit: id %d, error %v", id, err)
	}
	if _, err := sessions.reserve("/extra", 99); err == nil {
		t.Fatal("opened past the limit")
	}
	delete(sessions.routes, "/1")
	if id, err := sessions.reserve("/extra", 99); id != 99 || err != nil {
		t.Fatalf("released slot: id %d, error %v", id, err)
	}
}

type windowFixture struct {
	App
	rt            *nativeui.Runtime
	starts, stops int
}

func newWindowFixture(t *testing.T) *windowFixture {
	t.Helper()
	editor := func(path, key, target string) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: key, Form: &nativeui.Form{
				Fields: []nativeui.Field{{Kind: "text", Key: "body", Label: "Body"}}, Draft: &nativeui.Draft{Key: key}},
				Actions: []nativeui.Action{
					{ID: "window", Label: "Open window", WindowRoute: target, Shortcut: "Ctrl+B"},
					{ID: "sheet", Label: "Show sheet"},
					{ID: "import", Label: "Import"},
				},
				AppMenu:        []nativeui.MenuGroup{{Label: "Window", Entries: []nativeui.MenuEntry{{ActionID: "window", Label: "Open window"}}}},
				FileDropAction: "import",
			}, nil
		}, Actions: map[string]nativeui.Handle{
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/info"}}, nil
			},
			"import": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		}}
	}
	app, err := nativeui.New("/", editor("/", "Main", "/draft"), editor("/draft", "Draft", "/info"),
		nativeui.Route{Path: "/info", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Information", Text: "Details"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var tick atomic.Int64
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts, IdleTimeout: time.Second,
		Now: func() time.Time { return time.Unix(tick.Add(2), 0) }})
	if err != nil {
		t.Fatal(err)
	}
	f := &windowFixture{rt: rt}
	f.App = App{Name: "Windows", ID: "dev.gofastr.windows", Root: app.Root,
		Start:   func(string) error { f.starts++; return nil },
		Stop:    func() error { f.stops++; return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) }}
	return f
}

type windowSurface struct {
	surface
	route, choice string
	prompts       int
}

func (s *windowSurface) OpenWindow(route string) { s.route = route }
func (s *windowSurface) Ask(_ nativeframe.LeavePrompt, answer func(string)) {
	s.prompts++
	answer(s.choice)
}

func TestSecondaryWindowSessions(t *testing.T) {
	f := newWindowFixture(t)
	var sessions windowSessions
	controller := func(s *windowSurface) *nativeframe.Controller {
		return nativeframe.NewController(rendererFor(true), sessions.controllerApp(f.App), s, func(work func() func()) { work()() })
	}
	a, b := &windowSurface{}, &windowSurface{}
	main, child := controller(a), controller(b)
	main.Start(t.TempDir())
	main.Edit(0, "body", "primary")
	main.Action(0, "missing")
	if a.route != "" {
		t.Fatal("an undeclared action opened a window")
	}
	main.Action(0, "window")
	if a.route != "/draft" {
		t.Fatalf("route %q, alerts %v", a.route, a.alerts)
	}
	child.Connect(a.route, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	child.Action(0, "window")
	if b.route != "/info" {
		t.Fatal("secondary window could not open a declared route")
	}
	snapshot := f.rt.Inspect()
	if len(snapshot.Sessions) != 2 || len(snapshot.Connections) != 2 {
		t.Fatalf("idle connections: %+v", snapshot)
	}
	for _, conn := range snapshot.Connections {
		if conn.Renderer != "gtk" || conn.Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable {
			t.Fatalf("hello: %+v", conn)
		}
	}
	for _, route := range []string{"/missing", "/draft"} {
		other := controller(&windowSurface{})
		other.Connect(route, func(err error) {
			if err == nil {
				t.Errorf("accepted missing or already owned draft %s", route)
			}
		})
		if err := other.Shutdown(); err != nil {
			t.Fatal(err)
		}
	}
	child.Edit(0, "body", "secondary")
	closed := false
	child.Close(func() { closed = true })
	if closed || b.prompts != 1 || a.prompts != 0 {
		t.Fatal("Keep Editing did not protect just the secondary draft")
	}
	b.choice = "keep"
	child.Close(func() { closed = true })
	if !closed || child.Shutdown() != nil {
		t.Fatal("could not keep and close the draft")
	}
	state, _ := main.State(0)
	if !state.Dirty || state.Values["body"] != "primary" || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("primary changed: %+v", state)
	}
	restored := controller(b)
	restored.Connect("/draft", func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	if state, _ := restored.State(0); !state.Dirty || state.Values["body"] != "secondary" {
		t.Fatalf("restored: %+v", state)
	}
	a.choice = "discard"
	main.Close(func() {
		if err := main.Shutdown(); err != nil {
			t.Fatal(err)
		}
	})
	if f.stops != 0 || len(f.rt.Inspect().Sessions) != 1 {
		t.Fatal("primary close stopped another window")
	}
	if err := restored.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if sessions.stop == nil || sessions.stop() != nil || f.starts != 1 || f.stops != 1 || len(f.rt.Inspect().Connections) != 0 {
		t.Fatal("app lifecycle or disconnect mismatch")
	}
}

func TestSecondaryWindowSaveGuards(t *testing.T) {
	for _, pending := range []bool{false, true} {
		f := newWindowFixture(t)
		command := f.Command
		f.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind != "leave" {
				return command(payload)
			}
			reply, err := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Editor: &nativeui.EditorState{Pending: pending, Unknown: !pending}})
			return string(reply), err
		}
		s := &windowSurface{choice: "discard"}
		child := nativeframe.NewController(renderer, f.App, s, func(work func() func()) { work()() })
		child.Connect("/draft", func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		})
		child.Edit(0, "body", "unconfirmed")
		// A pending or unknown outcome can survive a return to the
		// baseline. A second close must still check the runtime.
		for range 2 {
			cancelled := false
			child.CloseWithCancel(func() { t.Error("closed during an unresolved save") }, func() { cancelled = true })
			if !cancelled || s.prompts != 0 {
				t.Fatalf("pending=%t: offered discard or failed to cancel", pending)
			}
		}
		if err := child.Shutdown(); err != nil {
			t.Fatal(err)
		}
	}
}
