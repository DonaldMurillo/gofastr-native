package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func deviceEventHello(runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityDeviceInfo: SupportAvailable, CapabilityNetwork: SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityDeviceInfo: append([]string{string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)}, operations...),
			CapabilityNetwork:    {network.Status, network.Observe},
		},
	}
	if lifecycle {
		hello.Capabilities[CapabilityLifecycle] = SupportAvailable
	}
	return runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
}

func TestAppEventsBatteryDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	closed := new(AppEvents)
	closed.Close()
	for _, tc := range []struct {
		name, renderer string
		events         *AppEvents
		lifecycle      bool
		advertised     bool
		want           Support
		interestError  string
	}{
		{"Android", "android", events, true, true, SupportAvailable, ""},
		{"legacy Android", "android", events, true, false, SupportUnavailable, "unsupported"},
		{"without lifecycle", "android", events, false, true, SupportUnavailable, "expired"},
		{"without owner", "android", nil, true, true, SupportUnavailable, "unsupported"},
		{"closed owner", "android", closed, true, true, SupportUnavailable, "expired"},
		{"UIKit", "uikit", events, true, true, SupportUnavailable, "unsupported"},
		{"WebView", "webview", events, true, true, SupportUnavailable, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.events, nil)
			var operations []string
			if tc.advertised {
				operations = append(operations, deviceinfo.ObserveBattery)
			}
			hello := deviceEventHello(runtime, tc.renderer, tc.lifecycle, operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if got := hello.Contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveBattery); got != tc.want {
				t.Fatalf("battery observation support = %q, want %q", got, tc.want)
			}
			if hello.Contract.OperationSupport(CapabilityDeviceInfo, string(deviceinfo.ReadBattery)) != SupportAvailable {
				t.Fatal("battery read must remain available")
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "battery-interest"})
			if tc.interestError == "" {
				if reply.Error != nil || reply.BatteryWatch == nil || reply.BatteryWatch.Active {
					t.Fatalf("discovery started battery observation: %+v", reply)
				}
			} else if reply.BatteryWatch != nil || reply.Error == nil || reply.Error.Code != tc.interestError {
				t.Fatalf("unsupported battery interest: %+v, want %q", reply, tc.interestError)
			}
		})
	}
}

func TestAppEventsBatteryDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := deviceEventHello(runtime, "android", true, deviceinfo.ObserveBattery)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		interest := Command{Kind: "battery-interest"}
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.BatteryWatch == nil || reply.BatteryWatch.Active != active {
				t.Fatalf("battery interest = %+v, want active %v", reply, active)
			}
			return reply.BatteryWatch.Generation
		}
		wait := func(kind string, generation uint64) <-chan Reply {
			t.Helper()
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: kind, EventGeneration: generation}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		change := func(generation uint64, battery *deviceinfo.Battery, code string) {
			t.Helper()
			reply := send(Command{Kind: "battery-change", EventGeneration: generation, BatteryChange: battery})
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("battery change = %+v, want error %q", reply, code)
			}
		}

		batteries, cancel := events.SubscribeBattery()
		watch(send(interest), false)
		noEvent(t, batteries)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		generation := watch(send(interest), true)
		unknown := deviceinfo.Battery{State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource}
		known := deviceinfo.Battery{LevelKnown: true, Level: 42, State: deviceinfo.Charging, PowerSource: deviceinfo.AC}
		invalid := deviceinfo.Battery{Level: 42, State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource}
		change(generation, nil, "invalid_request")
		change(generation, &invalid, "invalid_request")
		change(generation, &unknown, "")
		needEvent(t, batteries, unknown)
		change(generation, &unknown, "")
		noEvent(t, batteries)
		second, cancelSecond := events.SubscribeBattery()
		needEvent(t, second, unknown)
		change(generation, &known, "")
		known.PowerSave = true
		change(generation, &known, "")
		needEvent(t, batteries, known)
		cancelSecond()
		closedEvents(t, second)
		waiting := wait("battery-interest", generation)
		networkGeneration := send(Command{Kind: "network-interest"}).NetworkWatch.Generation
		networkWait := wait("network-interest", networkGeneration)
		if reply := send(Command{Kind: "battery-interest", EventGeneration: generation}); reply.Error == nil || reply.Error.Code != "pending" {
			t.Fatalf("admitted overlapping battery interest: %+v", reply)
		}
		change(generation, &unknown, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		background := watch(needInterestReply(t, waiting, "background"), false)
		if background == generation {
			t.Fatal("background did not revoke the battery generation")
		}
		noEvent(t, batteries)
		change(generation, &known, "stale")
		if reply := needInterestReply(t, networkWait, "background"); reply.NetworkWatch == nil || reply.NetworkWatch.Active {
			t.Fatalf("network interest changed behavior: %+v", reply)
		}
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		resumed := watch(send(interest), true)
		change(generation, &known, "stale")
		change(resumed, &known, "")
		needEvent(t, batteries, known)
		waiting = wait("battery-interest", resumed)
		change(resumed, &unknown, "")
		cancel()
		cancel()
		closedEvents(t, batteries)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		if stopped == resumed {
			t.Fatal("last unsubscribe did not revoke the battery generation")
		}
		change(resumed, &known, "stale")
		waiting = wait("battery-interest", stopped)
		batteries, _ = events.SubscribeBattery()
		noEvent(t, batteries)
		resubscribed := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait("battery-interest", resubscribed)
		change(resubscribed, &known, "")
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		noEvent(t, batteries)
		change(resubscribed, &known, "expired")
		events.Close()
		closedEvents(t, batteries)
	})
}
