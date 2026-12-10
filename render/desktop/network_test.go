package desktop

import (
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreenNetworkStatus(t *testing.T) {
	if services := platformServices(nil); services.NetworkStatus != nil {
		t.Fatal("network status installed without a post callback")
	}
	services := platformServices(func(func()) {})
	if (services.NetworkStatus != nil) != (runtime.GOOS == "windows") {
		t.Fatalf("unexpected network status availability on %s: %v", runtime.GOOS, services.NetworkStatus != nil)
	}

	f := framefixture.NewNetwork(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name:  "Network",
		ID:    "dev.example.network",
		Start: f.Start,
		Stop:  f.Stop,
		Root:  f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	var pending []func(network.Result, error)
	h.w.services = nativeframe.DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			pending = append(pending, answer)
		},
	}
	h.refresh()
	if hello == nil || hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}) {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	if len(pending) != 0 {
		t.Fatal("opening the screen queried network status")
	}
	initial, _ := h.w.controller.State(0)
	const draft = "draft notes while offline"
	h.typeInto("pane0-field-body", draft)

	h.press("pane0-do-network")
	if len(pending) != 1 || !h.w.controller.Busy() {
		t.Fatalf("expected one pending network snapshot, got %d (busy=%v)", len(pending), h.w.controller.Busy())
	}
	want := network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}
	h.w.post(func() { pending[0](want, nil) })
	h.refresh()
	if h.w.controller.Busy() || len(f.Calls) != 1 || h.status() != "Connected to a network." ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want {
		t.Fatalf("connected outcome=%+v status=%q busy=%v", f.Calls, h.status(), h.w.controller.Busy())
	}
	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance || state.Values["body"] != draft {
		t.Fatalf("editor after connected snapshot: %+v", state)
	}

	h.press("pane0-do-network")
	if len(pending) != 2 {
		t.Fatalf("expected second pending snapshot, got %d", len(pending))
	}
	h.w.post(func() { pending[1](network.Result{Transport: "none"}, nil) })
	h.refresh()
	if len(f.Calls) != 2 || h.status() != "No network connection." ||
		f.Calls[1].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[1].Outcome.Network == nil || *f.Calls[1].Outcome.Network != (network.Result{Transport: "none"}) {
		t.Fatalf("disconnected outcome=%+v status=%q", f.Calls, h.status())
	}

	h.press("pane0-do-network")
	if len(pending) != 3 {
		t.Fatalf("expected third pending snapshot, got %d (busy=%v status=%q)", len(pending), h.w.controller.Busy(), h.status())
	}
	h.w.post(func() { pending[2](network.Result{}, errors.New("nlm unavailable")) })
	h.refresh()
	if len(f.Calls) != 3 || h.status() != "Could not read the network status." ||
		f.Calls[2].Outcome.Status != nativeui.EffectFailed || f.Calls[2].Outcome.Network != nil {
		t.Fatalf("failed outcome=%+v status=%q", f.Calls, h.status())
	}

	// Start a fourth snapshot and shut down before it completes.
	h.press("pane0-do-network")
	if len(pending) != 4 {
		t.Fatalf("expected fourth pending snapshot, got %d", len(pending))
	}
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	// A late post after shutdown must not block or invoke the continuation.
	h.w.post(func() { pending[3](want, nil) })
	if len(f.Calls) != 3 {
		t.Fatalf("late snapshot after shutdown ran continuation: %d", len(f.Calls))
	}
}
