package nativeframe

import (
	"context"
	"encoding/json"
	"maps"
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

func TestViewportGoesWithHelloAndOpen(t *testing.T) {
	a := newViewportApp(t)
	surface := &recorder{}
	c := NewController(viewportRenderer(), a.App(), surface, inline)
	c.SetViewport(nativeui.Viewport{Width: 390.2, Height: 844.4, Scale: 3, DeviceClass: nativeui.DeviceClassPhone})
	if surface.pending() != 0 {
		t.Fatal("a viewport before connecting waits for the hello")
	}
	c.Start(t.TempDir())
	hellos := a.kinds("hello")
	if len(hellos) != 1 || hellos[0].Hello.Viewport == nil || hellos[0].Hello.Viewport.Width != 390 || hellos[0].Hello.Viewport.Height != 844 {
		t.Fatalf("hello viewport = %+v", hellos)
	}
	if hellos[0].Hello.Viewport.Orientation != nativeui.OrientationPortrait || hellos[0].Hello.Viewport.SizeClass != nativeui.SizeClassCompact {
		t.Fatalf("hello viewport is not normalized: %+v", hellos[0].Hello.Viewport)
	}
	opens := a.kinds("open")
	if len(opens) != 1 || opens[0].Viewport == nil || *opens[0].Viewport != *hellos[0].Hello.Viewport {
		t.Fatalf("open viewport = %+v", opens)
	}
	if text := viewText(t, c.Frame(false).Panes[0]); text != "Phone" {
		t.Fatalf("first layout = %q", text)
	}
	if got := a.rendered[0]; got.Width != 390 || got.DeviceClass != nativeui.DeviceClassPhone {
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

func TestViewportDroppedWithLegacyCapability(t *testing.T) {
	hello := &nativeui.Hello{Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityViewport: nativeui.SupportAvailable}}
	reply := nativeui.Reply{Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid capability "viewport/v1"`}}
	if !omitLegacyCapability(hello, reply) || len(hello.Capabilities) != 0 {
		t.Fatalf("viewport/v1 is not downgradable: %+v", hello.Capabilities)
	}
	c := &Controller{viewport: nativeui.Viewport{Width: 1}}
	if c.reportedViewport(maps.Clone(hello.Capabilities)) != nil {
		t.Fatal("a hello without viewport/v1 carries a viewport")
	}
}
