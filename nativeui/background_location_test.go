package nativeui

import (
	"context"
	"math"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
)

func backgroundLocationHello(runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	caps := map[Capability]Support{
		CapabilityNavigation: SupportAvailable,
		CapabilityEditor:     SupportAvailable,
		CapabilityLocation:   SupportAvailable,
	}
	if lifecycle {
		caps[CapabilityLifecycle] = SupportAvailable
	}
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(operations) > 0 {
		hello.Operations = map[Capability][]string{CapabilityLocation: operations}
	}
	return runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
}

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
	hello := Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: "android",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityLocation:   SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityLocation: {string(location.Status), "unknown-bg-op"},
		},
	}
	if _, err := Negotiate(hello); err == nil {
		t.Fatal("accepted unknown location/v1 operation")
	}
}

func TestBackgroundLocationRequiresAdvertisedAndroidOperationAndWithholdsOnAction(t *testing.T) {
	allOps := []string{
		string(location.Status), string(location.Authorize), string(location.Current), string(location.Track),
		string(location.AuthorizeBackground), string(location.StartBackground),
		string(location.StopBackground), string(location.ObserveBackground),
	}
	startReq := &location.Request{Operation: location.StartBackground, IntervalMillis: 10000, Reason: "Recording route."}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		req            *location.Request
	}{
		{name: "legacy Android without operations", renderer: "android", support: SupportAvailable, req: startReq},
		{name: "default Android without background opt-in", renderer: "android", support: SupportAvailable, operations: []string{string(location.Status), string(location.Authorize), string(location.Current), string(location.Track)}, req: startReq},
		{name: "location unavailable", renderer: "android", support: SupportUnavailable, req: startReq},
		{name: "fallback support", renderer: "android", support: SupportFallback, operations: allOps, req: startReq},
		{name: "missing specific operation", renderer: "android", support: SupportAvailable, operations: []string{string(location.AuthorizeBackground)}, req: startReq},
		{name: "uikit renderer", renderer: "uikit", support: SupportAvailable, operations: allOps, req: startReq},
		{name: "webview renderer", renderer: "webview", support: SupportAvailable, operations: allOps, req: &location.Request{Operation: location.StopBackground}},
		{name: "appkit renderer", renderer: "appkit", support: SupportAvailable, operations: allOps, req: &location.Request{Operation: location.AuthorizeBackground}},
		{name: "win32 renderer", renderer: "win32", support: SupportAvailable, operations: allOps, req: startReq},
		{name: "gpu renderer", renderer: "gpu", support: SupportAvailable, operations: allOps, req: startReq},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := serviceHello(tc.renderer)
			hello.Capabilities[CapabilityLocation] = tc.support
			if tc.operations != nil {
				hello.Operations = map[Capability][]string{CapabilityLocation: tc.operations}
			}
			definition := &ServiceRequest{ID: "device", Location: tc.req}
			runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported background location request reached continuation")
				return Result{}, nil
			}, nil, hello)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			actionReply := serviceCommand(t, context.Background(), runtime, command)
			if actionReply.Error != nil {
				t.Fatal(actionReply.Error)
			}
			if actionReply.Response != nil && actionReply.Response.Service != nil {
				t.Fatalf("background location service was not withheld from action reply: %+v", actionReply.Response.Service)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
				t.Fatalf("background location request was not refused: %+v", reply)
			}
			// Replaying complete preserves the refusal and never exposes the withheld payload.
			replay := serviceCommand(t, context.Background(), runtime, command)
			if replay.Error == nil || replay.Error.Code != "unsupported" || replay.ServiceID != "" || (replay.Response != nil && replay.Response.Service != nil) {
				t.Fatalf("replayed complete did not preserve refusal: %+v", replay)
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
	definition := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com"}}
	runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: &ServiceRequest{
			ID:       "device",
			Location: &location.Request{Operation: location.StartBackground, IntervalMillis: 10000},
		}}, nil
	}, nil, hello)
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	openReply := serviceCommand(t, context.Background(), runtime, command)
	if openReply.Error != nil || openReply.ServiceID == "" {
		t.Fatalf("openURL action failed: %+v", openReply)
	}
	settle := command
	settle.Kind, settle.RequestID, settle.Action = "service-result", "settle-open", ""
	settle.ServiceID, settle.ServiceResult = openReply.ServiceID, &ServiceResult{Status: EffectCompleted}
	if reply := serviceCommand(t, context.Background(), runtime, settle); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	settle.Kind = "complete"
	reply := serviceCommand(t, context.Background(), runtime, settle)
	if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
		t.Fatalf("service continuation was allowed to run background location operation: %+v", reply)
	}
}

func TestBackgroundLocationServiceRoundTripsOneShotAndRejectsDraftMutations(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{
		CapabilityLocation: {
			string(location.AuthorizeBackground),
			string(location.StartBackground),
			string(location.StopBackground),
		},
	}
	for _, tc := range []struct {
		name string
		req  *location.Request
		good ServiceResult
		bad  ServiceResult
	}{
		{
			name: "authorize-background completed",
			req:  &location.Request{Operation: location.AuthorizeBackground, Reason: "Track route in background."},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true}},
		},
		{
			name: "authorize-background denied carries when_in_use",
			req:  &location.Request{Operation: location.AuthorizeBackground},
			good: ServiceResult{Status: EffectDenied, Permission: string(location.WhenInUse), Message: "Background location permission was not granted."},
			bad:  ServiceResult{Status: EffectDenied, Permission: "bogus"},
		},
		{
			name: "start-background completed",
			req:  &location.Request{Operation: location.StartBackground, Accuracy: location.Balanced, IntervalMillis: 15000, DistanceFilterMeters: 20},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true, BackgroundActive: true}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, Precise: true, BackgroundActive: false}},
		},
		{
			name: "stop-background completed",
			req:  &location.Request{Operation: location.StopBackground},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Denied}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always, ServicesEnabled: true, BackgroundActive: true}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var settledCount int
			var got ServiceResult
			definition := &ServiceRequest{ID: "device", Location: tc.req}
			runtime, command := serviceFixtureWithHello(t, definition, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				settledCount++
				got = outcome
				return Result{Announcement: "Settled."}, nil
			}, nil, hello)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			actionReply := serviceCommand(t, context.Background(), runtime, command)
			if actionReply.Error != nil {
				t.Fatal(actionReply.Error)
			}
			if actionReply.Response != nil && actionReply.Response.Service != nil {
				t.Fatal("background location request leaked in action reply")
			}
			command.Kind = "complete"
			opened := serviceCommand(t, context.Background(), runtime, command)
			if opened.Error != nil || opened.ServiceID == "" || opened.Response == nil || opened.Response.Service == nil {
				t.Fatalf("background location admission failed: %+v", opened)
			}
			// Replaying complete before settlement returns the admitted service.
			reopened := serviceCommand(t, context.Background(), runtime, command)
			if reopened.Error != nil || reopened.ServiceID != opened.ServiceID {
				t.Fatalf("replayed complete before settlement failed: %+v", reopened)
			}
			// Malformed outcome is rejected without consuming the task.
			bad := command
			bad.Kind, bad.RequestID, bad.Action = "service-result", "bad-result", ""
			bad.ServiceID, bad.ServiceResult = opened.ServiceID, &tc.bad
			if reply := serviceCommand(t, context.Background(), runtime, bad); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("accepted invalid background location outcome: %+v", reply)
			}
			// Valid outcome settles once.
			good := command
			good.Kind, good.RequestID, good.Action = "service-result", "good-result", ""
			good.ServiceID, good.ServiceResult = opened.ServiceID, &tc.good
			if reply := serviceCommand(t, context.Background(), runtime, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			// Replaying same RequestID returns cached response without re-running continuation.
			if reply := serviceCommand(t, context.Background(), runtime, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			// Conflicting payload on same RequestID is rejected.
			conflict := good
			conflict.ServiceResult = &ServiceResult{Status: EffectCancelled}
			if reply := serviceCommand(t, context.Background(), runtime, conflict); reply.Error == nil || reply.Error.Code != "conflict" {
				t.Fatalf("accepted conflicting replay: %+v", reply)
			}
			good.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			// New settlement attempt after completion is rejected (one-shot).
			second := command
			second.Kind, second.RequestID, second.Action = "service-result", "second-result", ""
			second.ServiceID, second.ServiceResult = opened.ServiceID, &tc.good
			if reply := serviceCommand(t, context.Background(), runtime, second); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("accepted second settlement: %+v", reply)
			}
			if settledCount != 1 || got.Status != tc.good.Status {
				t.Fatalf("settledCount=%d status=%q, want 1 %q", settledCount, got.Status, tc.good.Status)
			}
		})
	}

	// Continuation attempting to clear draft is refused.
	t.Run("rejects ClearDraft in continuation", func(t *testing.T) {
		definition := &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.StopBackground}}
		runtime, command := serviceFixtureWithHello(t, definition, func(_ context.Context, _ Request, _ ServiceResult) (Result, error) {
			return Result{ClearDraft: true}, nil
		}, nil, hello)
		command.Kind, command.RequestID, command.Action = "action", "start", "start"
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		opened := serviceCommand(t, context.Background(), runtime, command)
		if opened.Error != nil || opened.ServiceID == "" {
			t.Fatalf("admission failed: %+v", opened)
		}
		settle := command
		settle.Kind, settle.RequestID, settle.Action = "service-result", "done", ""
		settle.ServiceID = opened.ServiceID
		settle.ServiceResult = &ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Always}}
		reply := serviceCommand(t, context.Background(), runtime, settle)
		if reply.Error == nil {
			t.Fatal("accepted ClearDraft from background location continuation")
		}
	})
}

func TestAppEventsBackgroundLocationDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	allOps := []string{
		string(location.Status), string(location.AuthorizeBackground),
		string(location.StartBackground), string(location.StopBackground), string(location.ObserveBackground),
	}
	for _, tc := range []struct {
		name, renderer string
		owner          *AppEvents
		lifecycle      bool
		operations     []string
		manage         Support
		observe        Support
		flag           bool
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
			runtime := eventRuntime(t, tc.owner, nil)
			hello := backgroundLocationHello(runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if hello.BackgroundLocationEvents != tc.flag {
				t.Errorf("BackgroundLocationEvents = %t, want %t", hello.BackgroundLocationEvents, tc.flag)
			}
			for op, want := range map[location.Operation]Support{
				location.AuthorizeBackground: tc.manage,
				location.StartBackground:     tc.manage,
				location.StopBackground:      tc.manage,
				location.ObserveBackground:   tc.observe,
			} {
				if got := hello.Contract.OperationSupport(CapabilityLocation, string(op)); got != want {
					t.Errorf("%s support = %q, want %q", op, got, want)
				}
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "background-location-interest"})
			if tc.observe == SupportAvailable {
				if reply.Error != nil || reply.BackgroundLocationWatch == nil || reply.BackgroundLocationWatch.Active {
					t.Fatalf("unexpected initial background location watch: %+v", reply)
				}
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
		runtime := eventRuntime(t, events, nil)
		hello := backgroundLocationHello(runtime, "android", true,
			string(location.Status), string(location.AuthorizeBackground),
			string(location.StartBackground), string(location.StopBackground), string(location.ObserveBackground))
		if hello.Error != nil || !hello.BackgroundLocationEvents {
			t.Fatalf("hello failed: %+v", hello)
		}
		send := func(command Command) Reply {
			return sendAppEvent(runtime, hello.Connection, command)
		}

		// Initial watch is inactive with no subscriber.
		initial := send(Command{Kind: "background-location-interest"})
		if initial.Error != nil || initial.BackgroundLocationWatch == nil || initial.BackgroundLocationWatch.Active {
			t.Fatalf("unexpected initial watch: %+v", initial)
		}
		gen := initial.BackgroundLocationWatch.Generation

		// Delivering a fix while inactive is rejected as stale.
		validFix := location.Fix{
			Latitude:                 37.3349,
			Longitude:                -122.009,
			HorizontalAccuracyMeters: 8,
			AltitudeMeters:           12,
			VerticalAccuracyMeters:   4,
			SpeedMetersPerSecond:     1.5,
			CourseDegrees:            90,
			TimestampMillis:          1700000000000,
		}
		if reply := send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &validFix}); reply.Error == nil || reply.Error.Code != "stale" {
			t.Fatalf("accepted fix while inactive: %+v", reply)
		}

		// Subscribe activates watch even while lifecycle is Background.
		if reply := send(Command{Kind: "lifecycle", Lifecycle: Background}); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		fixes, cancel := events.SubscribeBackgroundLocation()
		active := send(Command{Kind: "background-location-interest", EventGeneration: gen})
		if active.Error != nil || active.BackgroundLocationWatch == nil || !active.BackgroundLocationWatch.Active {
			t.Fatalf("subscriber did not activate background location watch: %+v", active)
		}
		gen = active.BackgroundLocationWatch.Generation

		// Duplicate concurrent interest wait is rejected as pending.
		waitDone := make(chan Reply, 1)
		go func() {
			waitDone <- send(Command{Kind: "background-location-interest", EventGeneration: gen})
		}()
		synctest.Wait()
		if dup := send(Command{Kind: "background-location-interest", EventGeneration: gen}); dup.Error == nil || dup.Error.Code != "pending" {
			t.Fatalf("expected pending error on duplicate interest: %+v", dup)
		}

		// Invalid fixes are rejected without entering the subscriber channel.
		for _, bad := range []*location.Fix{
			nil,
			{Latitude: math.NaN(), Longitude: 0, HorizontalAccuracyMeters: 1},
			{Latitude: 95, Longitude: 0, HorizontalAccuracyMeters: 1},
			{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: -1},
			{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, CourseDegrees: 360},
			{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, TimestampMillis: -1},
		} {
			if reply := send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: bad}); reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("accepted invalid fix %+v: %+v", bad, reply)
			}
		}

		// Valid fix delivers immediately; bounded queue drops oldest on overflow.
		for i := 0; i < location.MaxBackgroundFixes+10; i++ {
			f := validFix
			f.TimestampMillis = int64(i + 1)
			if reply := send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &f}); reply.Error != nil {
				t.Fatalf("fix %d rejected: %+v", i, reply)
			}
		}
		first := <-fixes
		if first.TimestampMillis != 11 {
			t.Fatalf("oldest kept timestamp = %d, want 11 (bounded buffer=%d)", first.TimestampMillis, location.MaxBackgroundFixes)
		}
		for i := 12; i <= location.MaxBackgroundFixes+10; i++ {
			got := <-fixes
			if got.TimestampMillis != int64(i) {
				t.Fatalf("fix timestamp = %d, want %d", got.TimestampMillis, i)
			}
		}

		// Cancelling subscription wakes the long poll with Active: false and closes channel.
		cancel()
		cancel() // idempotent
		ended := <-waitDone
		if ended.Error != nil || ended.BackgroundLocationWatch == nil || ended.BackgroundLocationWatch.Active {
			t.Fatalf("cancel did not deactivate watch: %+v", ended)
		}
		if _, open := <-fixes; open {
			t.Fatal("cancelled channel remained open")
		}
		if reply := send(Command{Kind: "background-location-fix", EventGeneration: gen, BackgroundLocationFix: &validFix}); reply.Error == nil || reply.Error.Code != "stale" {
			t.Fatalf("accepted fix after cancel: %+v", reply)
		}
	})
}
