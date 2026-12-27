package nativeui

import (
	"context"
	"math"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
)

func TestBackgroundLocationServiceValidationRejectsCommit(t *testing.T) {
	for _, req := range []*location.Request{
		{Operation: location.AuthorizeBackground, Reason: "Track route while screen is off."},
		{Operation: location.StartBackground, Accuracy: location.Balanced, IntervalMillis: 10000, DistanceFilterMeters: 25, Reason: "Recording route."},
		{Operation: location.StopBackground},
	} {
		service := ServiceRequest{ID: "bgloc", Location: req}
		if err := service.Validate(); err != nil || service.capability() != CapabilityLocation {
			t.Fatalf("valid background location service failed: %+v %v", service, err)
		}
		service.Commit = true
		if service.Validate() == nil {
			t.Fatalf("accepted committing background location request: %+v", service)
		}
	}
}

func TestBackgroundLocationProtocolNegotiationRejectsUnknownOperation(t *testing.T) {
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityLocation: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityLocation: {string(location.Status), "unknown-bg-op"}},
	}); err == nil {
		t.Fatal("accepted unknown location/v1 operation")
	}
}

func TestBackgroundLocationRequiresAdvertisedAndroidOperationAndWithholdsOnAction(t *testing.T) {
	allOps := []string{
		string(location.Status), string(location.Authorize), string(location.Current), string(location.Track),
		string(location.AuthorizeBackground), string(location.StartBackground), string(location.StopBackground), string(location.ObserveBackground),
	}
	startReq := &location.Request{Operation: location.StartBackground, IntervalMillis: 10000, Reason: "Recording route."}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		req            *location.Request
	}{
		{"legacy Android without operations", "android", SupportAvailable, nil, startReq},
		{"default Android without background opt-in", "android", SupportAvailable, []string{string(location.Status), string(location.Authorize), string(location.Current), string(location.Track)}, startReq},
		{"location unavailable", "android", SupportUnavailable, nil, startReq},
		{"fallback support", "android", SupportFallback, allOps, startReq},
		{"missing specific operation", "android", SupportAvailable, []string{string(location.AuthorizeBackground)}, startReq},
		{"uikit renderer", "uikit", SupportAvailable, allOps, startReq},
		{"webview renderer", "webview", SupportAvailable, allOps, &location.Request{Operation: location.StopBackground}},
		{"appkit renderer", "appkit", SupportAvailable, allOps, &location.Request{Operation: location.AuthorizeBackground}},
		{"win32 renderer", "win32", SupportAvailable, allOps, startReq},
		{"gpu renderer", "gpu", SupportAvailable, allOps, startReq},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := serviceHello(tc.renderer)
			hello.Capabilities[CapabilityLocation] = tc.support
			if tc.operations != nil {
				hello.Operations = map[Capability][]string{CapabilityLocation: tc.operations}
			}
			rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: tc.req}, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported background location request reached continuation")
				return Result{}, nil
			}, nil, hello)
			cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
			if r := serviceCommand(t, context.Background(), rt, cmd); r.Error != nil || (r.Response != nil && r.Response.Service != nil) {
				t.Fatalf("action reply leaked or failed: %+v", r)
			}
			cmd.Kind = "complete"
			for range 2 {
				assertRefusedCode(t, serviceCommand(t, context.Background(), rt, cmd), "unsupported", "background location")
			}
		})
	}
}

func TestBackgroundLocationRefusesServiceContinuation(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{
		CapabilityOpenURL:  {links.OpenOperation},
		CapabilityLocation: {string(location.AuthorizeBackground), string(location.StartBackground), string(location.StopBackground)},
	}
	rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com"}}, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.StartBackground, IntervalMillis: 10000}}}, nil
	}, nil, hello)
	openReply := runStartService(t, rt, cmd)
	if openReply.Error != nil || openReply.ServiceID == "" {
		t.Fatalf("openURL action failed: %+v", openReply)
	}
	assertRefusedCode(t, settleServiceCmd(t, rt, cmd, "settle-open", openReply.ServiceID, &ServiceResult{Status: EffectCompleted}), "invalid_request", "bg location continuation")
}

func TestBackgroundLocationServiceRoundTripsOneShotAndRejectsDraftMutations(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityLocation: {string(location.AuthorizeBackground), string(location.StartBackground), string(location.StopBackground)}}
	for _, tc := range []struct {
		name      string
		req       *location.Request
		good, bad ServiceResult
	}{
		{"authorize-background completed", &location.Request{Operation: location.AuthorizeBackground, Reason: "Track route in background."},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true}}},
		{"authorize-background denied carries when_in_use", &location.Request{Operation: location.AuthorizeBackground},
			ServiceResult{Status: EffectDenied, Permission: string(location.WhenInUse), Message: "Background location permission was not granted."},
			ServiceResult{Status: EffectDenied, Permission: "bogus"}},
		{"start-background completed", &location.Request{Operation: location.StartBackground, Accuracy: location.Balanced, IntervalMillis: 15000, DistanceFilterMeters: 20},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true, BackgroundActive: true}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true, BackgroundActive: false}}},
		{"stop-background completed", &location.Request{Operation: location.StopBackground},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Denied}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, BackgroundActive: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var settledCount int
			var got ServiceResult
			rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: tc.req}, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				settledCount++
				got = outcome
				return Result{Announcement: "Settled."}, nil
			}, nil, hello)
			cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
			if r := serviceCommand(t, context.Background(), rt, cmd); r.Error != nil || (r.Response != nil && r.Response.Service != nil) {
				t.Fatalf("action reply leaked or failed: %+v", r)
			}
			cmd.Kind = "complete"
			opened := serviceCommand(t, context.Background(), rt, cmd)
			if opened.Error != nil || opened.ServiceID == "" || opened.Response == nil || opened.Response.Service == nil {
				t.Fatalf("background location admission failed: %+v", opened)
			}
			if reopened := serviceCommand(t, context.Background(), rt, cmd); reopened.Error != nil || reopened.ServiceID != opened.ServiceID {
				t.Fatalf("replayed complete before settlement failed: %+v", reopened)
			}
			bad := cmd
			bad.Kind, bad.RequestID, bad.Action, bad.ServiceID, bad.ServiceResult = "service-result", "bad-result", "", opened.ServiceID, &tc.bad
			assertAudioErrCode(t, serviceCommand(t, context.Background(), rt, bad), "validation", "invalid bg location outcome")
			good := cmd
			good.Kind, good.RequestID, good.Action, good.ServiceID, good.ServiceResult = "service-result", "good-result", "", opened.ServiceID, &tc.good
			for range 2 {
				if reply := serviceCommand(t, context.Background(), rt, good); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			conflict := good
			conflict.ServiceResult = &ServiceResult{Status: EffectCancelled}
			assertAudioErrCode(t, serviceCommand(t, context.Background(), rt, conflict), "conflict", "conflicting replay")
			good.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), rt, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			second := cmd
			second.Kind, second.RequestID, second.Action, second.ServiceID, second.ServiceResult = "service-result", "second-result", "", opened.ServiceID, &tc.good
			assertAudioErrCode(t, serviceCommand(t, context.Background(), rt, second), "invalid_request", "second settlement")
			if settledCount != 1 || got.Status != tc.good.Status {
				t.Fatalf("settledCount=%d status=%q, want 1 %q", settledCount, got.Status, tc.good.Status)
			}
		})
	}

	t.Run("rejects ClearDraft in continuation", func(t *testing.T) {
		rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.StopBackground}}, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{ClearDraft: true}, nil
		}, nil, hello)
		opened := runStartService(t, rt, cmd)
		if opened.Error != nil || opened.ServiceID == "" {
			t.Fatalf("admission failed: %+v", opened)
		}
		settle := cmd
		settle.Kind, settle.RequestID, settle.Action, settle.ServiceID = "service-result", "done", "", opened.ServiceID
		settle.ServiceResult = &ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always}}
		if reply := serviceCommand(t, context.Background(), rt, settle); reply.Error == nil {
			t.Fatal("accepted ClearDraft from background location continuation")
		}
	})
}

func TestAppEventsBackgroundLocationDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	allOps := []string{string(location.Status), string(location.AuthorizeBackground), string(location.StartBackground), string(location.StopBackground), string(location.ObserveBackground)}
	for _, tc := range []struct {
		name, renderer  string
		owner           *AppEvents
		lifecycle       bool
		operations      []string
		manage, observe Support
		flag            bool
	}{
		{"Android", "android", events, true, allOps, SupportAvailable, SupportAvailable, true},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable, false},
		{"no event owner", "android", nil, true, allOps, SupportAvailable, SupportUnavailable, false},
		{"no lifecycle", "android", events, false, allOps, SupportAvailable, SupportUnavailable, false},
		{"UIKit", "uikit", events, true, allOps, SupportUnavailable, SupportUnavailable, false},
		{"WebView", "webview", events, true, allOps, SupportUnavailable, SupportUnavailable, false},
		{"AppKit", "appkit", events, true, allOps, SupportUnavailable, SupportUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := eventRuntime(t, tc.owner, nil)
			hello := geofenceEventHello(rt, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if hello.BackgroundLocationEvents != tc.flag {
				t.Errorf("BackgroundLocationEvents = %t, want %t", hello.BackgroundLocationEvents, tc.flag)
			}
			for op, want := range map[location.Operation]Support{location.AuthorizeBackground: tc.manage, location.StartBackground: tc.manage, location.StopBackground: tc.manage, location.ObserveBackground: tc.observe} {
				if got := hello.Contract.OperationSupport(CapabilityLocation, string(op)); got != want {
					t.Errorf("%s support = %q, want %q", op, got, want)
				}
			}
			reply := sendAppEvent(rt, hello.Connection, Command{Kind: "background-location-interest"})
			if tc.observe == SupportAvailable {
				assertAudioWatch(t, reply, (*NetworkWatch)(reply.BackgroundLocationWatch), false, "bg location watch")
			} else if reply.Error == nil {
				t.Fatalf("unsupported background-location-interest succeeded: %+v", reply)
			}
		})
	}
}

func TestAppEventsBackgroundLocationDemandValidationAndBoundedQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		rt := eventRuntime(t, events, nil)
		hello := geofenceEventHello(rt, "android", true, string(location.Status), string(location.AuthorizeBackground), string(location.StartBackground), string(location.StopBackground), string(location.ObserveBackground))
		if hello.Error != nil || !hello.BackgroundLocationEvents {
			t.Fatalf("hello failed: %+v", hello)
		}
		send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
		initial := send(Command{Kind: "background-location-interest"})
		gen := assertAudioWatch(t, initial, (*NetworkWatch)(initial.BackgroundLocationWatch), false, "initial watch")

		validFix := location.Fix{Latitude: 37.3349, Longitude: -122.009, HorizontalAccuracyMeters: 8, AltitudeMeters: 12, VerticalAccuracyMeters: 4, SpeedMetersPerSecond: 1.5, CourseDegrees: 90, TimestampMillis: 1700000000000}
		assertAudioErrCode(t, send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &validFix}), "stale", "fix while inactive")

		if reply := send(Command{Kind: "lifecycle", Lifecycle: Background}); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		fixes, cancel := events.SubscribeBackgroundLocation()
		active := send(Command{Kind: "background-location-interest", EventGeneration: gen})
		gen = assertAudioWatch(t, active, (*NetworkWatch)(active.BackgroundLocationWatch), true, "active watch")

		waitDone := waitAudioInterest(t, send, "background-location-interest", gen)
		assertAudioErrCode(t, send(Command{Kind: "background-location-interest", EventGeneration: gen}), "pending", "duplicate interest")

		for _, bad := range []*location.Fix{
			nil, {Latitude: math.NaN(), HorizontalAccuracyMeters: 1}, {Latitude: 95, HorizontalAccuracyMeters: 1},
			{HorizontalAccuracyMeters: -1}, {HorizontalAccuracyMeters: 1, CourseDegrees: 360}, {HorizontalAccuracyMeters: 1, TimestampMillis: -1},
		} {
			assertAudioErrCode(t, send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: bad}), "invalid_request", "invalid fix")
		}

		for i := range location.MaxBackgroundFixes + 10 {
			f := validFix
			f.TimestampMillis = int64(i + 1)
			if reply := send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &f}); reply.Error != nil {
				t.Fatalf("fix %d rejected: %+v", i, reply)
			}
		}
		for i := 11; i <= location.MaxBackgroundFixes+10; i++ {
			if got := <-fixes; got.TimestampMillis != int64(i) {
				t.Fatalf("fix timestamp = %d, want %d", got.TimestampMillis, i)
			}
		}

		cancel()
		cancel()
		ended := <-waitDone
		assertAudioWatch(t, ended, (*NetworkWatch)(ended.BackgroundLocationWatch), false, "cancel watch")
		closedEvents(t, fixes)
		assertAudioErrCode(t, send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &validFix}), "stale", "fix after cancel")
	})
}
