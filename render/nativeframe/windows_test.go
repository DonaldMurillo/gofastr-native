package nativeframe

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type windowRecorder struct {
	recorder
	routes []string
}

func (r *windowRecorder) OpenWindow(route string) { r.routes = append(r.routes, route) }

func windowTestRenderer() Renderer {
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySecondaryWindows] = nativeui.SupportAvailable
	return renderer
}

type windowTestApp struct {
	App
	commands []nativeui.Command
}

func newWindowTestApp(t *testing.T) *windowTestApp {
	t.Helper()
	screens, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Editor", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Body"}}},
			Actions: []nativeui.Action{{ID: "window", Label: "Open window", WindowRoute: "/detail"}, {ID: "sheet", Label: "Open sheet"}}}, nil
	}, Actions: map[string]nativeui.Handle{"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/detail"}}, nil
	}}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail", Text: "Details"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(screens, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a := &windowTestApp{}
	a.App = App{Name: "Windows", Root: screens.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			a.commands = append(a.commands, command)
			return runtime.CommandJSON(t.Context(), payload)
		}}
	return a
}

func TestWindowActionRoutesOnlyFromAnActivePane(t *testing.T) {
	app := newWindowTestApp(t)
	surface := &windowRecorder{}
	c := NewController(windowTestRenderer(), app.App, surface, inline)
	c.Start(t.TempDir())
	state, ok := c.State(0)
	if !ok || state.Route != "/" {
		t.Fatalf("root state: %+v", state)
	}
	check := func(t *testing.T, invoke func(), wantRoutes []string) {
		t.Helper()
		surface.routes = nil
		before := len(app.commands)
		invoke()
		if !slices.Equal(surface.routes, wantRoutes) || len(app.commands) != before {
			t.Fatalf("window routes %v, want %v, Go commands %v", surface.routes, wantRoutes, app.commands[before:])
		}
	}
	t.Run("button", func(t *testing.T) {
		check(t, func() { c.Action(0, "window") }, []string{"/detail"})
	})
	t.Run("file drop", func(t *testing.T) {
		check(t, func() {
			// Valid screens cannot declare a window action as a drop target.
			c.action(0, "window", "", func(string, nativeui.FileRequest, func(nativeui.FileResult)) {
				t.Fatal("window action read the file drop")
			})
		}, nil)
	})
	t.Run("behind sheet", func(t *testing.T) {
		c.Action(0, "sheet")
		if c.Frame(false).Sheet == nil {
			t.Fatal("sheet did not open")
		}
		check(t, func() { c.Action(0, "window") }, nil)
		c.CloseSheet()
	})
	t.Run("leave prompt", func(t *testing.T) {
		c.Edit(0, "body", "Unsaved text")
		surface.asking = func() { check(t, func() { c.Action(0, "window") }, nil) }
		cancelled := 0
		c.CloseWithCancel(func() { t.Fatal("Keep Editing closed the window") }, func() { cancelled++ })
		state, ok := c.State(0)
		if len(surface.prompts) != 1 || cancelled != 1 || !ok || !state.Dirty || state.Values["body"] != "Unsaved text" {
			t.Fatalf("Keep Editing: %d prompts, %d cancellations, state %+v", len(surface.prompts), cancelled, state)
		}
	})
}

func TestConnectReportsReadinessAfterOpen(t *testing.T) {
	for _, route := range []string{"/detail", "/missing"} {
		t.Run(route, func(t *testing.T) {
			app := newWindowTestApp(t)
			q := &queue{}
			c := NewController(windowTestRenderer(), app.App, &windowRecorder{}, q.run)
			var reported []error
			wantStarted := route == "/detail"
			c.Connect(route, func(err error) {
				reported = append(reported, err)
				if c.Busy() || c.Started() != wantStarted {
					t.Errorf("ready with busy=%t, started=%t, error %v", c.Busy(), c.Started(), err)
				}
			})
			q.step(t) // hello, with open still queued
			if len(reported) != 0 || !c.Busy() {
				t.Fatalf("Connect settled before open: %v, busy=%t", reported, c.Busy())
			}
			q.drain(t)
			if len(reported) != 1 {
				t.Fatalf("ready calls: %v", reported)
			}
			if wantStarted {
				state, ok := c.State(0)
				if reported[0] != nil || !ok || state.Route != route {
					t.Fatalf("Connect to %q: error %v, state %+v", route, reported[0], state)
				}
			} else if err := reported[0]; err == nil || !strings.Contains(err.Error(), "The first screen could not be shown") || c.Depth() != 0 {
				t.Fatalf("Connect to %q: error %v, depth %d", route, err, c.Depth())
			}
		})
	}
}

func TestCloseWithCancelRefusesPendingWork(t *testing.T) {
	for _, pending := range []string{"file", "service", "action"} {
		t.Run(pending, func(t *testing.T) {
			_, c, surface := started(t)
			c.busy = pending == "action"
			c.filePending = pending == "file"
			c.servicePending = pending == "service"
			cancelled := 0
			c.CloseWithCancel(func() { t.Fatal("closed while work was pending") }, func() { cancelled++ })
			if cancelled != 1 || len(surface.prompts) != 0 || c.Depth() != 1 {
				t.Fatalf("pending %s: %d cancellations, %d prompts, depth %d", pending, cancelled, len(surface.prompts), c.Depth())
			}
		})
	}
}

func TestShutdownReleasesWindowConnectionAndStopsOnlyItsApp(t *testing.T) {
	for _, test := range []struct {
		name        string
		ownsApp     bool
		multiWindow bool
		want        []string
	}{
		{name: "primary window", ownsApp: true, multiWindow: true, want: []string{"disconnect", "stop"}},
		{name: "secondary window", multiWindow: true, want: []string{"disconnect"}},
		{name: "single window", ownsApp: true, want: []string{"stop"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := newWindowTestApp(t)
			var events []string
			command := app.Command
			app.Command = func(payload string) (string, error) {
				reply, err := command(payload)
				sent := app.commands[len(app.commands)-1]
				if sent.Kind == "disconnect" {
					events = append(events, sent.Kind)
					if sent.Connection == "" || sent.Connection != app.commands[1].Connection {
						t.Errorf("disconnect connection %q, open connection %q", sent.Connection, app.commands[1].Connection)
					}
				}
				return reply, err
			}
			starts := 0
			app.Start = func(string) error { starts++; return nil }
			app.Stop = func() error { events = append(events, "stop"); return nil }
			renderer := testRenderer
			if test.multiWindow {
				renderer = windowTestRenderer()
			} else {
				renderer.Name = "gtk"
			}
			c := NewController(renderer, app.App, &windowRecorder{}, inline)
			wantStarts := 0
			if test.ownsApp {
				wantStarts = 1
				c.Start(t.TempDir())
			} else {
				c.Connect("/detail", func(err error) {
					if err != nil {
						t.Fatal(err)
					}
				})
			}
			if !c.Started() || starts != wantStarts {
				t.Fatalf("started=%t, Start calls=%d, want %d", c.Started(), starts, wantStarts)
			}
			for range 2 {
				if err := c.Shutdown(); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(events, test.want) {
					t.Fatalf("Shutdown events %v, want %v", events, test.want)
				}
			}
		})
	}
}
