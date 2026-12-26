package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
)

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
