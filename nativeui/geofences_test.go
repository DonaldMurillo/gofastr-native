package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
)

func testGeofence() location.Geofence {
	return location.Geofence{
		ID:               "office",
		Latitude:         37.3349,
		Longitude:        -122.009,
		RadiusMeters:     150,
		ExpirationMillis: location.MinGeofenceExpiration,
		NotifyOnEntry:    true,
		NotifyOnExit:     true,
	}
}

func geofenceEventHello(runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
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

func TestGeofenceServiceValidationRejectsCommit(t *testing.T) {
	fence := testGeofence()
	for _, req := range []*location.Request{
		{Operation: location.RegisterGeofence, Geofence: &fence},
		{Operation: location.RemoveGeofence, GeofenceID: "office"},
		{Operation: location.ListGeofences},
	} {
		service := ServiceRequest{ID: "geo", Location: req}
		if err := service.Validate(); err != nil || service.capability() != CapabilityLocation {
			t.Fatalf("valid geofence service failed: %+v %v", service, err)
		}
		service.Commit = true
		if service.Validate() == nil {
			t.Fatalf("accepted committing geofence request: %+v", service)
		}
	}
	// Existing location operations remain unaffected.
	status := ServiceRequest{ID: "loc", Location: &location.Request{Operation: location.Status}}
	if err := status.Validate(); err != nil {
		t.Fatalf("status validation regressed: %v", err)
	}
}

func TestGeofenceRequiresAdvertisedAndroidOperation(t *testing.T) {
	fence := testGeofence()
	allOps := []string{
		string(location.Status), string(location.Authorize), string(location.Current), string(location.Track),
		string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences), string(location.ObserveGeofences),
	}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		req            *location.Request
	}{
		{name: "legacy Android without operations", renderer: "android", support: SupportAvailable, req: &location.Request{Operation: location.ListGeofences}},
		{name: "location unavailable", renderer: "android", support: SupportUnavailable, req: &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{name: "fallback support", renderer: "android", support: SupportFallback, operations: allOps, req: &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{name: "missing specific operation", renderer: "android", support: SupportAvailable, operations: []string{string(location.RegisterGeofence)}, req: &location.Request{Operation: location.RemoveGeofence, GeofenceID: "office"}},
		{name: "uikit renderer", renderer: "uikit", support: SupportAvailable, operations: allOps, req: &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{name: "webview renderer", renderer: "webview", support: SupportAvailable, operations: allOps, req: &location.Request{Operation: location.ListGeofences}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := serviceHello(tc.renderer)
			hello.Capabilities[CapabilityLocation] = tc.support
			if tc.operations != nil {
				hello.Operations = map[Capability][]string{CapabilityLocation: tc.operations}
			}
			definition := &ServiceRequest{ID: "device", Location: tc.req}
			runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported geofence request reached continuation")
				return Result{}, nil
			}, nil, hello)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
				t.Fatalf("geofence request was not refused: %+v", reply)
			}
		})
	}
}

func TestLegacyLocationStillWorksWithoutGeofenceOperations(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	var settled ServiceResult
	definition := &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.Status}}
	runtime, command := serviceFixtureWithHello(t, definition, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
		settled = outcome
		return Result{Announcement: "Checked location status."}, nil
	}, nil, hello)
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	opened := serviceCommand(t, context.Background(), runtime, command)
	if opened.Error != nil || opened.ServiceID == "" {
		t.Fatalf("legacy location status refused: %+v", opened)
	}
	settle := command
	settle.Kind, settle.RequestID, settle.Action = "service-result", "done", ""
	settle.ServiceID = opened.ServiceID
	settle.ServiceResult = &ServiceResult{
		Status:   EffectCompleted,
		Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true},
	}
	if reply := serviceCommand(t, context.Background(), runtime, settle); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	settle.Kind = "complete"
	if reply := serviceCommand(t, context.Background(), runtime, settle); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if settled.Status != EffectCompleted || settled.Location == nil || settled.Location.Permission != location.WhenInUse {
		t.Fatalf("unexpected settled result: %+v", settled)
	}
}

func TestGeofenceRefusesServiceContinuation(t *testing.T) {
	fence := testGeofence()
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{
		CapabilityOpenURL:  {links.OpenOperation},
		CapabilityLocation: {string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences)},
	}
	definition := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com"}}
	runtime, command := serviceFixtureWithHello(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}}}, nil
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
		t.Fatalf("service continuation was allowed to run geofence operation: %+v", reply)
	}
}

func TestGeofenceServiceRoundTripsAndOutcomeValidation(t *testing.T) {
	fence := testGeofence()
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{
		CapabilityLocation: {string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences)},
	}
	for _, tc := range []struct {
		name    string
		req     *location.Request
		good    ServiceResult
		bad     ServiceResult
		wantErr string
	}{
		{
			name: "register",
			req:  &location.Request{Operation: location.RegisterGeofence, Geofence: &fence},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []location.Geofence{fence}}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: false, Geofences: []location.Geofence{fence}}},
		},
		{
			name: "list",
			req:  &location.Request{Operation: location.ListGeofences},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []location.Geofence{fence}}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, Geofences: []location.Geofence{fence, fence}}},
		},
		{
			name: "remove",
			req:  &location.Request{Operation: location.RemoveGeofence, GeofenceID: "office"},
			good: ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Denied}},
			bad:  ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, Geofences: []location.Geofence{fence}}},
		},
		{
			name: "denied carries permission without payload",
			req:  &location.Request{Operation: location.RegisterGeofence, Geofence: &fence},
			good: ServiceResult{Status: EffectDenied, Permission: string(location.Denied), Message: "Precise location permission is required."},
			bad:  ServiceResult{Status: EffectDenied, Permission: "bogus"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got ServiceResult
			definition := &ServiceRequest{ID: "device", Location: tc.req}
			runtime, command := serviceFixtureWithHello(t, definition, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				got = outcome
				return Result{Announcement: "Settled."}, nil
			}, nil, hello)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			opened := serviceCommand(t, context.Background(), runtime, command)
			if opened.Error != nil || opened.ServiceID == "" {
				t.Fatalf("geofence admission failed: %+v", opened)
			}
			// Malformed outcome is rejected without consuming the task.
			bad := command
			bad.Kind, bad.RequestID, bad.Action = "service-result", "bad-result", ""
			bad.ServiceID, bad.ServiceResult = opened.ServiceID, &tc.bad
			if reply := serviceCommand(t, context.Background(), runtime, bad); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("accepted invalid geofence outcome: %+v", reply)
			}
			// Valid outcome settles cleanly.
			good := command
			good.Kind, good.RequestID, good.Action = "service-result", "good-result", ""
			good.ServiceID, good.ServiceResult = opened.ServiceID, &tc.good
			if reply := serviceCommand(t, context.Background(), runtime, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			good.Kind = "complete"
			if reply := serviceCommand(t, context.Background(), runtime, good); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if got.Status != tc.good.Status {
				t.Fatalf("settled status = %q, want %q", got.Status, tc.good.Status)
			}
		})
	}
}

func TestAppEventsGeofenceDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	allOps := []string{
		string(location.Status), string(location.RegisterGeofence),
		string(location.RemoveGeofence), string(location.ListGeofences), string(location.ObserveGeofences),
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.owner, nil)
			hello := geofenceEventHello(runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if hello.GeofenceEvents != tc.flag {
				t.Errorf("GeofenceEvents = %t, want %t", hello.GeofenceEvents, tc.flag)
			}
			for op, want := range map[location.Operation]Support{
				location.RegisterGeofence: tc.manage,
				location.RemoveGeofence:   tc.manage,
				location.ListGeofences:    tc.manage,
				location.ObserveGeofences: tc.observe,
			} {
				if got := hello.Contract.OperationSupport(CapabilityLocation, string(op)); got != want {
					t.Errorf("%s support = %q, want %q", op, got, want)
				}
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "geofence-interest"})
			if tc.observe == SupportAvailable {
				if reply.Error != nil || reply.GeofenceWatch == nil || reply.GeofenceWatch.Active {
					t.Fatalf("discovery started geofence observation: %+v", reply)
				}
			} else if reply.GeofenceWatch != nil || reply.Error == nil {
				t.Fatalf("unsupported geofence interest succeeded: %+v", reply)
			}
		})
	}
}

func TestAppEventsGeofenceDemandDeliveryAndTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := geofenceEventHello(runtime, "android", true,
			string(location.RegisterGeofence), string(location.RemoveGeofence),
			string(location.ListGeofences), string(location.ObserveGeofences))
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		interest := Command{Kind: "geofence-interest"}
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.GeofenceWatch == nil || reply.GeofenceWatch.Active != active {
				t.Fatalf("geofence interest = %+v, want active %t", reply, active)
			}
			return reply.GeofenceWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: interest.Kind, EventGeneration: generation}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		deliver := func(generation uint64, event *location.GeofenceEvent, code string) {
			t.Helper()
			reply := send(Command{Kind: "geofence-event", EventGeneration: generation, GeofenceEvent: event})
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("geofence event = %+v, want error %q", reply, code)
			}
		}

		// Passive until foreground + subscriber.
		observed, cancel := events.SubscribeGeofences()
		watch(send(interest), false)
		noEvent(t, observed)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		generation := watch(send(interest), true)

		// Malformed events are rejected.
		deliver(generation, nil, "invalid_request")
		deliver(generation, &location.GeofenceEvent{GeofenceID: "-bad", Transition: location.GeofenceEnter, TimestampMillis: 1}, "invalid_request")
		deliver(generation, &location.GeofenceEvent{GeofenceID: "office", Transition: "dwell", TimestampMillis: 1}, "invalid_request")
		deliver(generation, &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: 0}, "invalid_request")
		noEvent(t, observed)

		// Ordered relaunch drain: enter then exit arrive in sequence without coalescing.
		enter := location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: 1000}
		exit := location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceExit, TimestampMillis: 2000}
		second, cancelSecond := events.SubscribeGeofences()
		deliver(generation, &enter, "")
		deliver(generation, &exit, "")
		needEvent(t, observed, enter)
		needEvent(t, observed, exit)
		needEvent(t, second, enter)
		needEvent(t, second, exit)
		cancelSecond()
		closedEvents(t, second)

		// Slow reader buffer bounds at 64, dropping oldest.
		for i := int64(1); i <= 70; i++ {
			deliver(generation, &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i}, "")
		}
		for i := int64(7); i <= 70; i++ {
			needEvent(t, observed, location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i})
		}
		noEvent(t, observed)

		// Background ends observation and rejects stale generations while keeping already-delivered events.
		waiting := wait(generation)
		deliver(generation, &enter, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		watch(needInterestReply(t, waiting, "background"), false)
		deliver(generation, &exit, "stale")
		needEvent(t, observed, enter)
		noEvent(t, observed)

		// Resume issues a new generation; old generation stays rejected.
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		resumed := watch(send(interest), true)
		deliver(generation, &exit, "stale")
		deliver(resumed, &exit, "")
		needEvent(t, observed, exit)

		// Last unsubscribe stops observation; cancel twice is safe.
		waiting = wait(resumed)
		cancel()
		cancel()
		closedEvents(t, observed)
		stopped := watch(needInterestReply(t, waiting, "last unsubscribe"), false)
		deliver(resumed, &enter, "stale")

		// Resubscribe and events-close teardown.
		waiting = wait(stopped)
		observed, _ = events.SubscribeGeofences()
		resubscribed := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait(resubscribed)
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		deliver(resubscribed, &enter, "expired")
		events.Close()
		closedEvents(t, observed)
	})
}

func TestAppEventsGeofenceCancelDrainsBufferedEventsAndPostClose(t *testing.T) {
	events := new(AppEvents)
	runtime := eventRuntime(t, events, nil)
	hello := geofenceEventHello(runtime, "android", true,
		string(location.RegisterGeofence), string(location.RemoveGeofence),
		string(location.ListGeofences), string(location.ObserveGeofences))
	send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }

	observed, cancel := events.SubscribeGeofences()
	send(Command{Kind: "lifecycle", Lifecycle: Foreground})
	interest := send(Command{Kind: "geofence-interest"})
	if interest.Error != nil || interest.GeofenceWatch == nil || !interest.GeofenceWatch.Active {
		t.Fatalf("geofence interest = %+v, want active", interest)
	}
	generation := interest.GeofenceWatch.Generation

	// Buffer multiple events without reading from observed.
	for i := int64(1); i <= 3; i++ {
		reply := send(Command{
			Kind:            "geofence-event",
			EventGeneration: generation,
			GeofenceEvent:   &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i * 1000},
		})
		if reply.Error != nil {
			t.Fatalf("deliver event %d: %+v", i, reply)
		}
	}
	if got := len(observed); got != 3 {
		t.Fatalf("buffered len = %d, want 3", got)
	}

	// Cancel must discard all buffered events and close the channel immediately.
	cancel()
	if got := len(observed); got != 0 {
		t.Fatalf("buffered len after cancel = %d, want 0", got)
	}
	select {
	case ev, ok := <-observed:
		if ok {
			t.Fatalf("received buffered event after cancel: %+v", ev)
		}
	default:
		t.Fatal("channel was not closed immediately after cancel")
	}

	// SubscribeGeofences after Close returns an immediately closed empty channel.
	events.Close()
	afterClose, cancelAfter := events.SubscribeGeofences()
	select {
	case ev, ok := <-afterClose:
		if ok {
			t.Fatalf("received event on post-close channel: %+v", ev)
		}
	default:
		t.Fatal("SubscribeGeofences after Close returned an open channel")
	}
	cancelAfter()
}
