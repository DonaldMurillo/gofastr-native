package nativeframe

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestNetworkDiscoveryAndRequires(t *testing.T) {
	for _, available := range []bool{false, true} {
		name := "unavailable"
		if available {
			name = "available"
		}
		t.Run(name, func(t *testing.T) {
			app, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{
						Title:    "Network",
						Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityNetwork}},
						Text:     "Network check",
					}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var runtime *nativeui.Runtime
			var hello *nativeui.Hello
			framed := App{
				Name: "Network",
				ID:   "dev.example.network",
				Start: func(string) error {
					var err error
					runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
					return err
				},
				Stop: func() error { return nil },
				Root: func() string { return "/" },
				Command: func(payload string) (string, error) {
					var command nativeui.Command
					if err := json.Unmarshal([]byte(payload), &command); err != nil {
						t.Fatal(err)
					}
					if command.Kind == "hello" {
						hello = command.Hello
					}
					return runtime.CommandJSON(context.Background(), payload)
				},
			}
			var services DesktopServices
			if available {
				services.NetworkStatus = func(answer func(network.Result, error)) {
					answer(network.Result{Transport: "none"}, nil)
				}
			}
			surface := &serviceSurface{services: services}
			c := NewController(testRenderer, framed, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			if hello == nil {
				t.Fatal("missing hello")
			}
			if available {
				if hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable ||
					!slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}) ||
					!c.Started() {
					t.Fatalf("expected network capability and started screen, hello=%+v started=%v", hello, c.Started())
				}
			} else {
				if _, ok := hello.Capabilities[nativeui.CapabilityNetwork]; ok ||
					len(hello.Operations[nativeui.CapabilityNetwork]) != 0 ||
					c.Started() {
					t.Fatalf("expected unavailable network capability and refused screen, hello=%+v started=%v", hello, c.Started())
				}
			}
		})
	}
}

func TestNetworkStatusOutcomesAndDraftPreservation(t *testing.T) {
	for _, test := range []struct {
		name      string
		install   bool
		result    network.Result
		err       error
		want      nativeui.EffectStatus
		wantValue *network.Result
		message   string
	}{
		{
			name:      "connected wifi",
			install:   true,
			result:    network.Result{Connected: true, Transport: "wifi", Validated: true},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Connected: true, Transport: "wifi", Validated: true},
			message:   "Connected to a network.",
		},
		{
			name:      "metered cellular",
			install:   true,
			result:    network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true},
			message:   "Connected to a network.",
		},
		{
			name:      "disconnected",
			install:   true,
			result:    network.Result{Transport: "none"},
			want:      nativeui.EffectCompleted,
			wantValue: &network.Result{Transport: "none"},
			message:   "No network connection.",
		},
		{
			name:    "provider failure",
			install: true,
			result:  network.Result{Connected: true, Transport: "wifi"},
			err:     errors.New("timeout"),
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{
			name:    "invalid contract result",
			install: true,
			result:  network.Result{Connected: true, Transport: "none"},
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{
			name:    "validation unknown conflict",
			install: true,
			result:  network.Result{Connected: true, Transport: "wifi", Validated: true, ValidationUnknown: true},
			want:    nativeui.EffectFailed,
			message: "Could not read the network status.",
		},
		{
			name:    "unavailable host",
			install: false,
			want:    nativeui.EffectUnsupported,
			message: "Network status is unavailable in this window.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := framefixture.NewNetwork(t)
			app := App{Name: "Network", ID: "dev.example.network", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
			calls := 0
			var services DesktopServices
			if test.install {
				services.NetworkStatus = func(answer func(network.Result, error)) {
					calls++
					answer(test.result, test.err)
					// A buggy second callback must be ignored.
					answer(network.Result{Transport: "none"}, nil)
				}
			}
			surface := &serviceSurface{services: services}
			c := NewController(testRenderer, app, surface, inline)
			c.Start(t.TempDir())
			t.Cleanup(func() {
				if err := c.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			initial, _ := c.State(0)
			c.Edit(0, "body", "unsaved network notes")
			surface.fire()
			if calls != 0 {
				t.Fatal("editing invoked network status")
			}
			c.Action(0, "network")
			state, _ := c.State(0)
			wantCalls := 0
			if test.install {
				wantCalls = 1
			}
			if calls != wantCalls || len(f.Calls) != 1 || c.Busy() ||
				state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved network notes" {
				t.Fatalf("calls %d, continuations %d, busy %v, editor %+v", calls, len(f.Calls), c.Busy(), state)
			}
			got := f.Calls[0].Outcome
			if got.Status != test.want || c.Frame(true).Status != test.message {
				t.Fatalf("outcome %+v, status %q", got, c.Frame(true).Status)
			}
			if test.wantValue == nil {
				if got.Network != nil {
					t.Fatalf("unexpected network payload: %+v", got.Network)
				}
			} else if got.Network == nil || *got.Network != *test.wantValue {
				t.Fatalf("network payload %+v, want %+v", got.Network, test.wantValue)
			}
		})
	}
}

func TestNetworkInvalidRequestNeverCallsHost(t *testing.T) {
	called := false
	services := DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			called = true
			answer(network.Result{Transport: "none"}, nil)
		},
	}
	var got nativeui.ServiceResult
	services.perform(nativeui.ServiceRequest{ID: "network", Network: &network.Request{Operation: "subscribe"}}, func(outcome nativeui.ServiceResult) {
		got = outcome
	})
	if called || got.Status != nativeui.EffectFailed {
		t.Fatalf("called=%v outcome=%+v", called, got)
	}
}

func TestNetworkLateAnswerAfterCloseIsIgnored(t *testing.T) {
	f := framefixture.NewNetwork(t)
	app := App{Name: "Network", ID: "dev.example.network", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	var pending func(network.Result, error)
	surface := &serviceSurface{services: DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) { pending = answer },
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	c.Action(0, "network")
	if pending == nil || !c.Busy() {
		t.Fatal("expected pending network snapshot")
	}
	// Mark the open session closed before the async host finishes.
	c.at(0).closed = true
	pending(network.Result{Connected: true, Transport: "ethernet", Validated: true}, nil)
	if len(f.Calls) != 0 || c.Busy() {
		t.Fatalf("late answer settled closed session: calls=%d busy=%v", len(f.Calls), c.Busy())
	}
}

func TestNetworkLostSettlementRecoversOnce(t *testing.T) {
	f := framefixture.NewNetwork(t)
	dropped := false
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
			encoded, err := f.Command(payload)
			if command.Kind == "service-result" && !dropped {
				dropped = true
				return "", errors.New("lost reply")
			}
			return encoded, err
		},
	}
	calls := 0
	want := network.Result{Connected: true, Transport: "vpn", Validated: true}
	surface := &serviceSurface{services: DesktopServices{
		NetworkStatus: func(answer func(network.Result, error)) {
			calls++
			answer(want, nil)
		},
	}}
	c := NewController(testRenderer, app, surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	c.Action(0, "network")
	if !dropped || calls != 1 || len(f.Calls) != 1 || c.Busy() ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want ||
		c.Frame(true).Status != "Connected to a network." {
		t.Fatalf("dropped=%v calls=%d continuations=%+v busy=%v status=%q", dropped, calls, f.Calls, c.Busy(), c.Frame(true).Status)
	}
}
