package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func thermalEventHello(t *testing.T, runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	t.Helper()
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityDeviceInfo: SupportAvailable, CapabilityNetwork: SupportAvailable,
	}, Operations: map[Capability][]string{
		CapabilityDeviceInfo: append([]string{string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), deviceinfo.ObserveBattery}, operations...),
		CapabilityNetwork:    {network.Status, network.Observe},
	}}
	if lifecycle {
		hello.Capabilities[CapabilityLifecycle] = SupportAvailable
	}
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply
}

func TestAppEventsThermalDiscovery(t *testing.T) {
	events, closed := new(AppEvents), new(AppEvents)
	t.Cleanup(events.Close)
	closed.Close()
	read, observe := string(deviceinfo.ReadThermal), deviceinfo.ObserveThermal
	for _, tc := range []struct {
		name, renderer        string
		events                *AppEvents
		lifecycle             bool
		operations            []string
		wantRead, wantObserve Support
		interestError         string
	}{
		{"full", "android", events, true, []string{read, observe}, SupportAvailable, SupportAvailable, ""},
		{"read only", "android", events, true, []string{read}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"observe only", "android", events, true, []string{observe}, SupportUnavailable, SupportAvailable, ""},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable, "unsupported"},
		{"no lifecycle", "android", events, false, []string{read, observe}, SupportAvailable, SupportUnavailable, "expired"},
		{"no owner", "android", nil, true, []string{read, observe}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"closed owner", "android", closed, true, []string{read, observe}, SupportAvailable, SupportUnavailable, "expired"},
		{"UIKit", "uikit", events, true, []string{read, observe}, SupportUnavailable, SupportUnavailable, "unsupported"},
		{"WebView", "webview", events, true, []string{read, observe}, SupportUnavailable, SupportUnavailable, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.events, nil)
			hello := thermalEventHello(t, runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if got := hello.Contract.OperationSupport(CapabilityDeviceInfo, read); got != tc.wantRead {
				t.Fatalf("thermal read support = %q, want %q", got, tc.wantRead)
			}
			if got := hello.Contract.OperationSupport(CapabilityDeviceInfo, observe); got != tc.wantObserve ||
				hello.ThermalEvents != (tc.wantObserve == SupportAvailable) {
				t.Fatalf("thermal observation support = %q, handshake = %t, want %q", got, hello.ThermalEvents, tc.wantObserve)
			}
			if hello.Contract.OperationSupport(CapabilityDeviceInfo, string(deviceinfo.ReadBattery)) != SupportAvailable {
				t.Fatal("thermal support affected the battery snapshot")
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "thermal-interest"})
			if tc.interestError == "" {
				if reply.Error != nil || reply.ThermalWatch == nil || reply.ThermalWatch.Active {
					t.Fatalf("discovery started thermal observation: %+v", reply)
				}
			} else if reply.ThermalWatch != nil || reply.Error == nil || reply.Error.Code != tc.interestError {
				t.Fatalf("thermal interest = %+v, want %q", reply, tc.interestError)
			}
		})
	}
}

func TestAppEventsThermalDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := thermalEventHello(t, runtime, "android", true, deviceinfo.ObserveThermal)
		send := func(command Command) Reply { return serviceCommand(t, context.Background(), runtime, command) }
		command := func(kind string) Command { return Command{Kind: kind, Connection: hello.Connection} }
		phase := func(state LifecycleState) {
			c := command("lifecycle")
			c.Lifecycle = state
			if reply := send(c); reply.Error != nil {
				t.Fatal(reply.Error)
			}
		}
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.ThermalWatch == nil || reply.ThermalWatch.Active != active {
				t.Fatalf("thermal interest = %+v, want active %v", reply, active)
			}
			return reply.ThermalWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			c := command("thermal-interest")
			c.EventGeneration = generation
			done := make(chan Reply, 1)
			go func() { done <- send(c) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		change := func(generation uint64, pressure deviceinfo.ThermalPressure, code string) {
			t.Helper()
			c := command("thermal-change")
			c.EventGeneration, c.ThermalChange = generation, &deviceinfo.Thermal{Pressure: pressure}
			reply := send(c)
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("thermal change = %+v, want error %q", reply, code)
			}
		}

		changes, cancel := events.SubscribeThermal()
		defer cancel()
		watch(send(command("thermal-interest")), false)
		noEvent(t, changes)
		phase(Foreground)
		active := watch(send(command("thermal-interest")), true)
		for _, other := range []Reply{send(command("battery-interest")), send(command("network-interest"))} {
			if other.Error != nil || (other.BatteryWatch == nil && other.NetworkWatch == nil) ||
				(other.BatteryWatch != nil && other.BatteryWatch.Active) || (other.NetworkWatch != nil && other.NetworkWatch.Active) {
				t.Fatalf("thermal demand affected a different observer: %+v", other)
			}
		}
		change(active, "", "invalid_request")
		change(active, deviceinfo.ThermalUnknown, "")
		needEvent(t, changes, deviceinfo.Thermal{Pressure: deviceinfo.ThermalUnknown})
		change(active, deviceinfo.ThermalUnknown, "")
		noEvent(t, changes)
		second, cancelSecond := events.SubscribeThermal()
		needEvent(t, second, deviceinfo.Thermal{Pressure: deviceinfo.ThermalUnknown})
		cancelSecond()
		closedEvents(t, second)
		change(active, deviceinfo.ThermalModerate, "")
		change(active, deviceinfo.ThermalSevere, "")
		needEvent(t, changes, deviceinfo.Thermal{Pressure: deviceinfo.ThermalSevere})

		waiting := wait(active)
		change(active, deviceinfo.ThermalNone, "")
		phase(Background)
		watch(needInterestReply(t, waiting, "background"), false)
		noEvent(t, changes)
		change(active, deviceinfo.ThermalNone, "stale")
		phase(Foreground)
		resumed := watch(send(command("thermal-interest")), true)
		change(active, deviceinfo.ThermalSevere, "stale")
		change(resumed, deviceinfo.ThermalNone, "")
		needEvent(t, changes, deviceinfo.Thermal{Pressure: deviceinfo.ThermalNone})

		waiting = wait(resumed)
		change(resumed, deviceinfo.ThermalCritical, "")
		cancel()
		closedEvents(t, changes)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		change(resumed, deviceinfo.ThermalNone, "stale")
		waiting = wait(stopped)
		changes, cancelAgain := events.SubscribeThermal()
		defer cancelAgain()
		noEvent(t, changes)
		active = watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait(active)
		change(active, deviceinfo.ThermalCritical, "")
		events.Close()
		needExpiredInterest(t, waiting)
		closedEvents(t, changes)
		change(active, deviceinfo.ThermalNone, "expired")
	})
}

func TestThermalServiceRequiresAdvertisedRead(t *testing.T) {
	ctx := context.Background()
	request := ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}}
	want := deviceinfo.Thermal{Pressure: deviceinfo.ThermalSevere}
	calls := 0
	runtime, command := serviceFixture(t, &request, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
		calls++
		if outcome.DeviceInfo == nil || outcome.DeviceInfo.Thermal == nil || *outcome.DeviceInfo.Thermal != want {
			t.Errorf("unexpected thermal outcome: %+v", outcome)
		}
		return Result{Announcement: "Thermal status read"}, nil
	}, nil)
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
		t.Fatalf("unsupported renderer admitted thermal request: %+v", reply)
	}
	hello := thermalEventHello(t, runtime, "android", false, string(deviceinfo.ReadThermal))
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/device"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	command.Connection, command.Instance = hello.Connection, opened.Instance
	shown := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "thermal-result", shown.ServiceID
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{Thermal: &want}}
	if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 {
		t.Fatalf("thermal result did not settle: %+v, %d calls", reply, calls)
	}
}
