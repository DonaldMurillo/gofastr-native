package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
)

func TestLocaleReadRequiresAdvertisedOperation(t *testing.T) {
	definition := &ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}}
	for _, renderer := range []string{"android", "win32", "gpu"} {
		t.Run(renderer+" unadvertised", func(t *testing.T) {
			runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("unadvertised locale read reached its continuation")
				return Result{}, nil
			}, nil, renderer)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.ServiceID != "" || reply.Error == nil || reply.Error.Code != "unsupported" {
				t.Fatalf("%s admitted an unadvertised locale read: %+v", renderer, reply)
			}
		})
	}
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer+" advertised", func(t *testing.T) {
			ctx := context.Background()
			calls := 0
			app, err := New("/locale", Route{
				Path: "/locale",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Locale", Text: "Snapshot", Actions: []Action{{ID: "read", Label: "Read"}}}, nil
				},
				Actions: map[string]Handle{"read": func(context.Context, Request) (Result, error) {
					return Result{Service: definition}, nil
				}},
				Services: map[string]ServiceRespond{"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					calls++
					if outcome.Status != EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Locale == nil ||
						outcome.DeviceInfo.Locale.LanguageTag != "en-US" || outcome.DeviceInfo.Locale.TimeZone != "America/New_York" {
						t.Fatalf("unexpected locale outcome: %+v", outcome)
					}
					return Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityDeviceInfo: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityDeviceInfo: {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale)},
				},
			}})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/locale"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, Action: "read", RequestID: "read"}
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, command)
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil {
				t.Fatalf("%s did not admit locale read: %+v", renderer, admitted)
			}
			settle := command
			settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "outcome", admitted.ServiceID
			settle.ServiceResult = &ServiceResult{
				Status:     EffectCompleted,
				DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}},
			}
			if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || calls != 1 {
				t.Fatalf("%s locale settlement failed: %+v, calls=%d", renderer, reply, calls)
			}
		})
	}
}

func TestAppEventsLocaleDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	for _, tc := range []struct {
		name, renderer string
		owner          *AppEvents
		lifecycle      bool
		operations     []string
		read, observe  Support
	}{
		{"Android", "android", events, true, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportAvailable, SupportAvailable},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable},
		{"no event owner", "android", nil, true, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportAvailable, SupportUnavailable},
		{"no lifecycle", "android", events, false, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportAvailable, SupportUnavailable},
		{"Win32", "win32", nil, false, []string{string(deviceinfo.ReadLocale)}, SupportAvailable, SupportUnavailable},
		{"Win32 strips observe", "win32", events, true, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportAvailable, SupportUnavailable},
		{"GPU", "gpu", nil, false, []string{string(deviceinfo.ReadLocale)}, SupportAvailable, SupportUnavailable},
		{"GPU without locale", "gpu", nil, false, nil, SupportUnavailable, SupportUnavailable},
		{"UIKit", "uikit", events, true, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportUnavailable, SupportUnavailable},
		{"WebView", "webview", events, true, []string{string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale}, SupportAvailable, SupportUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.owner, nil)
			hello := deviceEventHello(runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			for operation, want := range map[string]Support{
				string(deviceinfo.ReadLocale): tc.read, deviceinfo.ObserveLocale: tc.observe,
				string(deviceinfo.ReadInfo): SupportAvailable, string(deviceinfo.ReadBattery): SupportAvailable,
			} {
				if got := hello.Contract.OperationSupport(CapabilityDeviceInfo, operation); got != want {
					t.Errorf("%s support = %q, want %q", operation, got, want)
				}
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "locale-interest"})
			if tc.observe == SupportAvailable {
				if reply.Error != nil || reply.LocaleWatch == nil || reply.LocaleWatch.Active {
					t.Fatalf("discovery started observation: %+v", reply)
				}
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
		runtime := eventRuntime(t, events, nil)
		hello := deviceEventHello(runtime, "android", true, deviceinfo.ObserveLocale, deviceinfo.ObserveBattery)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		interest := Command{Kind: "locale-interest"}
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.LocaleWatch == nil || reply.LocaleWatch.Active != active {
				t.Fatalf("locale interest = %+v, want active %t", reply, active)
			}
			return reply.LocaleWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: interest.Kind, EventGeneration: generation}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		change := func(generation uint64, snapshot *deviceinfo.Locale, code string) {
			t.Helper()
			reply := send(Command{Kind: "locale-change", EventGeneration: generation, LocaleChange: snapshot})
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("locale change = %+v, want error %q", reply, code)
			}
		}

		observed, cancel := events.SubscribeLocale()
		watch(send(interest), false)
		noEvent(t, observed)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		generation := watch(send(interest), true)
		if battery := send(Command{Kind: "battery-interest"}).BatteryWatch; battery == nil || battery.Active {
			t.Fatalf("locale demand changed battery demand: %+v", battery)
		}
		unknown := deviceinfo.Locale{LanguageTag: "und"}
		newYork := deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}
		paris := deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "Europe/Paris"}
		change(generation, nil, "invalid_request")
		change(generation, &deviceinfo.Locale{LanguageTag: "en_US", TimeZone: "UTC"}, "invalid_request")
		change(generation, &unknown, "")
		needEvent(t, observed, unknown)
		change(generation, &unknown, "")
		noEvent(t, observed)
		second, cancelSecond := events.SubscribeLocale()
		needEvent(t, second, unknown)
		change(generation, &newYork, "")
		change(generation, &paris, "")
		needEvent(t, observed, paris)
		needEvent(t, second, paris)
		cancelSecond()
		closedEvents(t, second)

		waiting := wait(generation)
		change(generation, &newYork, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		watch(needInterestReply(t, waiting, "background"), false)
		noEvent(t, observed)
		change(generation, &paris, "stale")
		third, cancelThird := events.SubscribeLocale()
		noEvent(t, third)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		resumed := watch(send(interest), true)
		change(generation, &paris, "stale")
		change(resumed, &newYork, "")
		needEvent(t, observed, newYork)
		needEvent(t, third, newYork)
		cancelThird()

		waiting = wait(resumed)
		change(resumed, &paris, "")
		cancel()
		cancel()
		closedEvents(t, observed)
		stopped := watch(needInterestReply(t, waiting, "last unsubscribe"), false)
		change(resumed, &newYork, "stale")
		waiting = wait(stopped)
		observed, _ = events.SubscribeLocale()
		noEvent(t, observed)
		resubscribed := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait(resubscribed)
		change(resubscribed, &paris, "")
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		change(resubscribed, &paris, "expired")
		noEvent(t, observed)
		events.Close()
		closedEvents(t, observed)
	})
}
