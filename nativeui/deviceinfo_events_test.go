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
		{"WebView", "webview", events, true, []string{read, observe}, SupportAvailable, SupportUnavailable, "expired"},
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

func TestLocaleReadRequiresAdvertisedOperation(t *testing.T) {
	def := &ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}}
	for _, renderer := range []string{"android", "win32", "gpu"} {
		t.Run(renderer+" unadvertised", func(t *testing.T) {
			rt, cmd := serviceFixtureForRenderer(t, def, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("unadvertised locale read reached its continuation")
				return Result{}, nil
			}, nil, renderer)
			assertRefusedCode(t, runStartService(t, rt, cmd), "unsupported", renderer+" unadvertised locale")
		})
	}
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer+" advertised", func(t *testing.T) {
			calls := 0
			rt, conn, inst := openClipApp(t, Route{
				Path: "/locale",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Locale", Text: "Snapshot", Actions: []Action{{ID: "read", Label: "Read"}}}, nil
				},
				Actions: map[string]Handle{"read": func(context.Context, Request) (Result, error) { return Result{Service: def}, nil }},
				Services: map[string]ServiceRespond{"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					calls++
					if outcome.Status != EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Locale == nil || outcome.DeviceInfo.Locale.LanguageTag != "en-US" || outcome.DeviceInfo.Locale.TimeZone != "America/New_York" {
						t.Fatalf("unexpected locale outcome: %+v", outcome)
					}
					return Result{}, nil
				}},
			}, RuntimeOptions{}, &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityDeviceInfo: SupportAvailable},
				Operations:   map[Capability][]string{CapabilityDeviceInfo: {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale)}},
			})
			admitted := runFileAction(t, rt, conn, inst, "read", "read")
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil {
				t.Fatalf("%s did not admit locale read: %+v", renderer, admitted)
			}
			if r := serviceCommand(t, context.Background(), rt, Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 1, RequestID: "outcome", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}}},
			}); r.Error != nil || calls != 1 {
				t.Fatalf("%s locale settlement failed: %+v, calls=%d", renderer, r, calls)
			}
		})
	}
}

func TestAppEventsLocaleDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	readObs := []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}
	for _, tc := range []struct {
		name, renderer string
		owner          *AppEvents
		lifecycle      bool
		operations     []string
		read, observe  Support
	}{
		{"Android", "android", events, true, readObs, SupportAvailable, SupportAvailable},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable},
		{"no event owner", "android", nil, true, readObs, SupportAvailable, SupportUnavailable},
		{"no lifecycle", "android", events, false, readObs, SupportAvailable, SupportUnavailable},
		{"Win32", "win32", nil, false, []string{string(deviceinfo.ReadLocale)}, SupportAvailable, SupportUnavailable},
		{"Win32 strips observe", "win32", events, true, readObs, SupportAvailable, SupportUnavailable},
		{"GPU", "gpu", nil, false, []string{string(deviceinfo.ReadLocale)}, SupportAvailable, SupportUnavailable},
		{"GPU without locale", "gpu", nil, false, nil, SupportUnavailable, SupportUnavailable},
		{"UIKit", "uikit", events, true, readObs, SupportUnavailable, SupportUnavailable},
		{"WebView", "webview", events, true, readObs, SupportAvailable, SupportUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := eventRuntime(t, tc.owner, nil)
			hello := deviceEventHello(rt, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			for op, want := range map[string]Support{string(deviceinfo.ReadLocale): tc.read, deviceinfo.ObserveLocale: tc.observe, string(deviceinfo.ReadInfo): SupportAvailable, string(deviceinfo.ReadBattery): SupportAvailable} {
				if got := hello.Contract.OperationSupport(CapabilityDeviceInfo, op); got != want {
					t.Errorf("%s support = %q, want %q", op, got, want)
				}
			}
			reply := sendAppEvent(rt, hello.Connection, Command{Kind: "locale-interest"})
			if tc.observe == SupportAvailable {
				assertAudioWatch(t, reply, (*NetworkWatch)(reply.LocaleWatch), false, "locale-interest")
			} else if reply.LocaleWatch != nil || reply.Error == nil {
				t.Fatalf("unsupported locale interest: %+v", reply)
			}
		})
	}
}

func TestAppEventsLocaleDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		rt := eventRuntime(t, events, nil)
		hello := deviceEventHello(rt, "android", true, deviceinfo.ObserveLocale, deviceinfo.ObserveBattery)
		send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
		interest := Command{Kind: "locale-interest"}
		watch := func(r Reply, active bool) uint64 {
			return assertAudioWatch(t, r, (*NetworkWatch)(r.LocaleWatch), active, "locale interest")
		}
		change := func(gen uint64, snap *deviceinfo.Locale, code string) {
			assertAudioErrCode(t, send(Command{Kind: "locale-change", EventGeneration: gen, LocaleChange: snap}), code, "locale change")
		}

		observed, cancel := events.SubscribeLocale()
		watch(send(interest), false)
		noEvent(t, observed)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		gen := watch(send(interest), true)
		if b := send(Command{Kind: "battery-interest"}).BatteryWatch; b == nil || b.Active {
			t.Fatalf("locale demand changed battery demand: %+v", b)
		}
		unknown, newYork, paris := deviceinfo.Locale{LanguageTag: "und"}, deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}, deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "Europe/Paris"}
		change(gen, nil, "invalid_request")
		change(gen, &deviceinfo.Locale{LanguageTag: "en_US", TimeZone: "UTC"}, "invalid_request")
		change(gen, &unknown, "")
		needEvent(t, observed, unknown)
		change(gen, &unknown, "")
		noEvent(t, observed)
		second, cancelSecond := events.SubscribeLocale()
		needEvent(t, second, unknown)
		change(gen, &newYork, "")
		change(gen, &paris, "")
		needEvent(t, observed, paris)
		needEvent(t, second, paris)
		cancelSecond()
		closedEvents(t, second)

		waiting := waitAudioInterest(t, send, interest.Kind, gen)
		change(gen, &newYork, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		watch(needInterestReply(t, waiting, "background"), false)
		noEvent(t, observed)
		change(gen, &paris, "stale")
		third, cancelThird := events.SubscribeLocale()
		noEvent(t, third)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		resumed := watch(send(interest), true)
		change(gen, &paris, "stale")
		change(resumed, &newYork, "")
		needEvent(t, observed, newYork)
		needEvent(t, third, newYork)
		cancelThird()

		waiting = waitAudioInterest(t, send, interest.Kind, resumed)
		change(resumed, &paris, "")
		cancel()
		cancel()
		closedEvents(t, observed)
		stopped := watch(needInterestReply(t, waiting, "last unsubscribe"), false)
		change(resumed, &newYork, "stale")
		waiting = waitAudioInterest(t, send, interest.Kind, stopped)
		observed, _ = events.SubscribeLocale()
		noEvent(t, observed)
		resubscribed := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = waitAudioInterest(t, send, interest.Kind, resubscribed)
		change(resubscribed, &paris, "")
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		change(resubscribed, &paris, "expired")
		noEvent(t, observed)
		events.Close()
		closedEvents(t, observed)
	})
}
