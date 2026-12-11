package windows

import (
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func pumpUntil(t *testing.T, w *window, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
			if got == 0 {
				break
			}
			if !w.translate(&msg) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		if ready() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition never became true while pumping window messages")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWindowNetworkStatus(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	f := framefixture.NewNetwork(t)
	var hello *nativeui.Hello
	app := App{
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
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	destroyed := false
	defer func() {
		if !destroyed {
			w.destroy()
		}
	}()
	if installed := w.DesktopServices().NetworkStatus != nil; installed != winhost.NetworkStatusAvailable() {
		t.Fatalf("Win32 NetworkStatus installed=%v, available=%v", installed, winhost.NetworkStatusAvailable())
	}

	var pending []func(network.Result, error)
	w.services = nativeframe.DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			pending = append(pending, answer)
		},
	}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)

	if hello == nil || hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}) {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	if len(pending) != 0 {
		t.Fatal("opening the Win32 window queried network status")
	}

	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "win32 network draft"
	setText(body, draft)

	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 1 })
	if !w.controller.Busy() {
		t.Fatal("expected controller to remain busy while network snapshot is pending")
	}
	want := network.Result{Connected: true, Transport: "ethernet", Validated: true}
	w.post(func() { pending[0](want, nil) })
	pump(t, w)
	if w.controller.Busy() || len(f.Calls) != 1 || windowText(w.status) != "Connected to a network." ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want {
		t.Fatalf("connected outcome=%+v status=%q busy=%v", f.Calls, windowText(w.status), w.controller.Busy())
	}
	state, _ := w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft ||
		control(t, p, "body") != body || windowText(body) != draft {
		t.Fatalf("editor after connected snapshot: %+v, text %q", state, windowText(body))
	}

	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 2 })
	w.post(func() { pending[1](network.Result{Transport: "none"}, nil) })
	pump(t, w)
	if len(f.Calls) != 2 || windowText(w.status) != "No network connection." ||
		f.Calls[1].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[1].Outcome.Network == nil || *f.Calls[1].Outcome.Network != (network.Result{Transport: "none"}) {
		t.Fatalf("disconnected outcome=%+v status=%q", f.Calls, windowText(w.status))
	}

	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 3 })
	w.post(func() { pending[2](network.Result{}, errors.New("timeout")) })
	pump(t, w)
	if len(f.Calls) != 3 || windowText(w.status) != "Could not read the network status." ||
		f.Calls[2].Outcome.Status != nativeui.EffectFailed || f.Calls[2].Outcome.Network != nil {
		t.Fatalf("failed outcome=%+v status=%q", f.Calls, windowText(w.status))
	}

	// Start a snapshot and close the window before the async answer arrives.
	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 4 })
	w.closing = true
	if err := w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	w.destroy()
	destroyed = true
	w.post(func() { pending[3](want, nil) })
	w.drain()
	if len(f.Calls) != 3 {
		t.Fatalf("late snapshot after window close ran continuation: %d", len(f.Calls))
	}
}
