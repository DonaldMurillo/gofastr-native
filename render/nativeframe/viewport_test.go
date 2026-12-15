package nativeframe

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewportApp lays its view out for a phone or a tablet and records the
// viewport of each render and the commands the window sends.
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
	if err != nil {
		t.Fatal(err)
	}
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
	if surface.pending() != 0 {
		t.Fatal("a viewport before connecting waits for negotiation")
	}
	c.Start(t.TempDir())
	hellos := a.kinds("hello")
	if len(hellos) != 1 || hellos[0].Hello.Viewport != nil ||
		hellos[0].Hello.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable {
		t.Fatalf("hello = %+v", hellos)
	}
	opens := a.kinds("open")
	want := nativeui.Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: nativeui.DeviceClassPhone,
		Orientation: nativeui.OrientationPortrait, SizeClass: nativeui.SizeClassCompact}
	if len(opens) != 1 || opens[0].Viewport == nil || *opens[0].Viewport != want {
		t.Fatalf("open viewport = %+v", opens)
	}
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

	// Sub-point jitter during layout is not a change.
	c.SetViewport(nativeui.Viewport{Width: 390.4, Height: 843.6, Scale: 3})
	if surface.pending() != 0 {
		t.Fatalf("a rounded repeat scheduled a report: %d timers", surface.pending())
	}
	// A drag-resize reports once, after the size holds still.
	c.SetViewport(nativeui.Viewport{Width: 700, Height: 844, Scale: 3})
	c.SetViewport(nativeui.Viewport{Width: 900, Height: 844, Scale: 3})
	c.SetViewport(nativeui.Viewport{Width: 1180, Height: 820, Scale: 3})
	if surface.pending() != 1 || surface.timers[len(surface.timers)-1].delay != ViewportDelay {
		t.Fatalf("pending timers = %d", surface.pending())
	}
	if len(a.kinds("viewport")) != 0 {
		t.Fatal("a viewport was sent before the resize settled")
	}
	surface.fire()
	sent := a.kinds("viewport")
	if len(sent) != 1 || sent[0].Viewport == nil || sent[0].Viewport.Width != 1180 || sent[0].Instance != instance || sent[0].ViewRevision != revision {
		t.Fatalf("viewport commands = %+v", sent)
	}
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
	// Firing again with nothing new sends nothing.
	c.sendViewport()
	if len(a.kinds("viewport")) != 1 {
		t.Fatal("an unchanged viewport was sent again")
	}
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
		if len(a.kinds("viewport")) != 1 {
			t.Fatal("the settled viewport was not sent when the command finished")
		}
		c.SetViewport(nativeui.Viewport{Width: 844, Height: 390})
		if err := c.Shutdown(); err != nil {
			t.Fatal(err)
		}
		if surface.pending() != 0 {
			t.Fatal("shutdown left a queued viewport report")
		}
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
	// A screen without a patch baseline cannot be refreshed by this command.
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
	if surface.pending() != 0 || len(a.kinds("viewport")) != 0 || !c.Viewport().IsZero() {
		t.Fatal("a renderer without viewport/v1 reported its size")
	}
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
