package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestSecondaryWindowRouteValidationAndCap(t *testing.T) {
	var sessions gpuWindowSessions
	invalid := []string{
		"", "detail", "//host", "/a//b", "/a/..", "/.", "/{id}",
		"/x?y", "/x#y", "/x\\y", "/%2f", "/x\n", "/" + strings.Repeat("a", 4096),
	}
	for _, route := range invalid {
		if _, err := sessions.reserve(route, 1); err == nil {
			t.Errorf("accepted invalid route %q", route)
		}
	}
	for i := 1; i <= maxSecondaryWindows; i++ {
		if id, err := sessions.reserve(fmt.Sprintf("/%d", i), uintptr(i)); err != nil || id != uintptr(i) {
			t.Fatalf("window %d: id %d, err %v", i, id, err)
		}
	}
	if sessions.count() != maxSecondaryWindows {
		t.Fatalf("count = %d, want %d", sessions.count(), maxSecondaryWindows)
	}
	// Re-requesting an existing route at the cap reuses its window ID.
	if id, err := sessions.reserve("/1", 99); id != 1 || err != nil {
		t.Fatalf("reuse at cap: id %d, err %v", id, err)
	}
	// Opening a 9th route is rejected cleanly.
	if _, err := sessions.reserve("/extra", 99); err == nil {
		t.Fatal("opened past maxSecondaryWindows")
	}
	// Releasing one slot allows opening another route.
	sessions.release("/1")
	if id, err := sessions.reserve("/extra", 99); id != 99 || err != nil {
		t.Fatalf("after release: id %d, err %v", id, err)
	}
}

func TestSecondaryWindowsCapabilityAndLegacyDowngrade(t *testing.T) {
	makeApp := func(t *testing.T, rejectSecondary bool) (nativeframe.App, *[]nativeui.Command) {
		t.Helper()
		appScreens, err := nativeui.New("/",
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{
						Title:   "Home",
						Text:    "Welcome",
						Actions: []nativeui.Action{{ID: "open-win", Label: "Open detail", WindowRoute: "/detail"}},
					}, nil
				},
			},
			nativeui.Route{
				Path: "/detail",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Detail", Text: "Details"}, nil
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := nativeui.NewRuntime(appScreens, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var commands []nativeui.Command
		app := nativeframe.App{
			Name: "CapTest", ID: "dev.example.captest", Root: appScreens.Root,
			Start: func(string) error { return nil },
			Stop:  func() error { return nil },
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				commands = append(commands, cmd)
				if rejectSecondary && cmd.Kind == "hello" && cmd.Hello != nil {
					if _, ok := cmd.Hello.Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
						reply, err := json.Marshal(nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error: &nativeui.ActionError{
								Code:    "protocol",
								Message: `nativeui: invalid capability "secondary-windows/v1"`,
							},
						})
						return string(reply), err
					}
				}
				return rt.CommandJSON(t.Context(), payload)
			},
		}
		return app, &commands
	}
	inline := func(work func() func()) { work()() }
	noopAfter := func(time.Duration, func()) func() bool { return func() bool { return true } }

	t.Run("unwired never advertises secondary-windows", func(t *testing.T) {
		app, cmds := makeApp(t, false)
		w := newScreensWithFileDialogs(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil)
		_ = w.view()
		t.Cleanup(func() { _ = w.stopServices() })
		var hello *nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
		}
		if hello == nil {
			t.Fatal("missing hello command")
		}
		if _, ok := hello.Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
			t.Fatalf("unwired screens advertised secondary-windows/v1: %+v", hello.Capabilities)
		}
	})

	t.Run("wired advertises only on Windows", func(t *testing.T) {
		app, cmds := makeApp(t, false)
		var opened []string
		w := newScreensWithHost(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil, screensHostOptions{
			openWindow: func(route string) { opened = append(opened, route) },
		})
		_ = w.view()
		t.Cleanup(func() { _ = w.stopServices() })
		var hello *nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
		}
		if hello == nil {
			t.Fatal("missing hello command")
		}
		got := hello.Capabilities[nativeui.CapabilitySecondaryWindows] == nativeui.SupportAvailable
		want := runtime.GOOS == "windows"
		if got != want {
			t.Fatalf("GOOS=%s: secondary-windows/v1 advertised=%v, want %v", runtime.GOOS, got, want)
		}
		frame := w.controller.Frame(true)
		hasWindowAction := len(frame.Panes) > 0 && slices.ContainsFunc(frame.Panes[0].More, func(a nativeframe.ActionView) bool { return a.ID == "open-win" })
		if hasWindowAction != want {
			t.Fatalf("GOOS=%s: WindowRoute action visible=%v, want %v (pane=%+v)", runtime.GOOS, hasWindowAction, want, frame.Panes)
		}
		if want {
			w.controller.Action(0, "open-win")
			if !slices.Equal(opened, []string{"/detail"}) {
				t.Fatalf("OpenWindow routes = %v, want [/detail]", opened)
			}
		}
	})

	t.Run("legacy runtime hello downgrade", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			t.Skip("Windows GPU advertises secondary-windows/v1 only on Windows")
		}
		app, cmds := makeApp(t, true)
		w := newScreensWithHost(app, t.TempDir(), inline, noopAfter, fileDialogs{}, nil, screensHostOptions{
			openWindow: func(string) { t.Error("legacy downgraded window should not open secondary windows") },
		})
		_ = w.view()
		if !w.controller.Started() {
			t.Fatal("legacy downgrade failed to start window")
		}
		var hellos []*nativeui.Hello
		for _, cmd := range *cmds {
			if cmd.Kind == "hello" {
				hellos = append(hellos, cmd.Hello)
			}
		}
		if len(hellos) != 2 {
			t.Fatalf("expected 2 hello attempts for legacy downgrade, got %d", len(hellos))
		}
		if hellos[0].Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable {
			t.Fatalf("initial hello missing secondary-windows/v1: %+v", hellos[0].Capabilities)
		}
		if _, ok := hellos[1].Capabilities[nativeui.CapabilitySecondaryWindows]; ok {
			t.Fatalf("downgraded hello retained secondary-windows/v1: %+v", hellos[1].Capabilities)
		}
		// Other capabilities remain intact after downgrade.
		if hellos[1].Capabilities[nativeui.CapabilityGrid] != nativeui.SupportAvailable {
			t.Fatalf("downgraded hello dropped unrelated capability: %+v", hellos[1].Capabilities)
		}
		// Shutdown on a downgraded single-window session must not send disconnect.
		if err := w.stopServices(); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range *cmds {
			if cmd.Kind == "disconnect" {
				t.Fatal("downgraded single-window session sent disconnect")
			}
		}
	})
}

func TestWindowSessionsDeferredStopRunsOnce(t *testing.T) {
	var stops int
	var sessions gpuWindowSessions
	app := sessions.controllerApp(nativeframe.App{
		Stop: func() error {
			stops++
			return errors.New("stop-sentinel")
		},
	})
	if err := app.Stop(); err != nil || stops != 0 {
		t.Fatalf("wrapped Stop ran early: err=%v stops=%d", err, stops)
	}
	if err := sessions.stopApp(); err == nil || err.Error() != "stop-sentinel" || stops != 1 {
		t.Fatalf("first stopApp: err=%v stops=%d", err, stops)
	}
	if err := sessions.stopApp(); err != nil || stops != 1 {
		t.Fatalf("second stopApp ran again: err=%v stops=%d", err, stops)
	}
}
