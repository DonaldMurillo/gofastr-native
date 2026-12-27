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
		ID: "office", Latitude: 37.3349, Longitude: -122.009, RadiusMeters: 150,
		ExpirationMillis: location.MinGeofenceExpiration, NotifyOnEntry: true, NotifyOnExit: true,
	}
}

func geofenceEventHello(rt *Runtime, renderer string, lifecycle bool, ops ...string) Reply {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityLocation: SupportAvailable}
	if lifecycle {
		caps[CapabilityLifecycle] = SupportAvailable
	}
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(ops) > 0 {
		hello.Operations = map[Capability][]string{CapabilityLocation: ops}
	}
	return rt.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
}

func runStartService(t *testing.T, rt *Runtime, cmd Command) Reply {
	t.Helper()
	cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
	if reply := serviceCommand(t, context.Background(), rt, cmd); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	cmd.Kind = "complete"
	return serviceCommand(t, context.Background(), rt, cmd)
}

func settleServiceCmd(t *testing.T, rt *Runtime, base Command, reqID, serviceID string, res *ServiceResult) Reply {
	t.Helper()
	s := base
	s.Kind, s.RequestID, s.Action, s.ServiceID, s.ServiceResult = "service-result", reqID, "", serviceID, res
	if reply := serviceCommand(t, context.Background(), rt, s); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	s.Kind = "complete"
	return serviceCommand(t, context.Background(), rt, s)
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
	if err := (ServiceRequest{ID: "loc", Location: &location.Request{Operation: location.Status}}).Validate(); err != nil {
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
		{"legacy Android without operations", "android", SupportAvailable, nil, &location.Request{Operation: location.ListGeofences}},
		{"location unavailable", "android", SupportUnavailable, nil, &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{"fallback support", "android", SupportFallback, allOps, &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{"missing specific operation", "android", SupportAvailable, []string{string(location.RegisterGeofence)}, &location.Request{Operation: location.RemoveGeofence, GeofenceID: "office"}},
		{"uikit renderer", "uikit", SupportAvailable, allOps, &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}},
		{"webview renderer", "webview", SupportAvailable, allOps, &location.Request{Operation: location.ListGeofences}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := serviceHello(tc.renderer)
			hello.Capabilities[CapabilityLocation] = tc.support
			if tc.operations != nil {
				hello.Operations = map[Capability][]string{CapabilityLocation: tc.operations}
			}
			rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: tc.req}, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported geofence request reached continuation")
				return Result{}, nil
			}, nil, hello)
			if reply := runStartService(t, rt, cmd); reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
				t.Fatalf("geofence request was not refused: %+v", reply)
			}
		})
	}
}

func TestLegacyLocationStillWorksWithoutGeofenceOperations(t *testing.T) {
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	var settled ServiceResult
	rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.Status}}, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
		settled = outcome
		return Result{Announcement: "Checked location status."}, nil
	}, nil, hello)
	opened := runStartService(t, rt, cmd)
	if opened.Error != nil || opened.ServiceID == "" {
		t.Fatalf("legacy location status refused: %+v", opened)
	}
	if r := settleServiceCmd(t, rt, cmd, "done", opened.ServiceID, &ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true}}); r.Error != nil {
		t.Fatal(r.Error)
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
	rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com"}}, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: &ServiceRequest{ID: "device", Location: &location.Request{Operation: location.RegisterGeofence, Geofence: &fence}}}, nil
	}, nil, hello)
	openReply := runStartService(t, rt, cmd)
	if openReply.Error != nil || openReply.ServiceID == "" {
		t.Fatalf("openURL action failed: %+v", openReply)
	}
	if reply := settleServiceCmd(t, rt, cmd, "settle-open", openReply.ServiceID, &ServiceResult{Status: EffectCompleted}); reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
		t.Fatalf("service continuation was allowed to run geofence operation: %+v", reply)
	}
}

func TestGeofenceServiceRoundTripsAndOutcomeValidation(t *testing.T) {
	fence := testGeofence()
	hello := serviceHello("android")
	hello.Capabilities[CapabilityLocation] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityLocation: {string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences)}}
	for _, tc := range []struct {
		name      string
		req       *location.Request
		good, bad ServiceResult
	}{
		{"register", &location.Request{Operation: location.RegisterGeofence, Geofence: &fence},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []location.Geofence{fence}}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: false, Geofences: []location.Geofence{fence}}}},
		{"list", &location.Request{Operation: location.ListGeofences},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []location.Geofence{fence}}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, Geofences: []location.Geofence{fence, fence}}}},
		{"remove", &location.Request{Operation: location.RemoveGeofence, GeofenceID: "office"},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.Denied}},
			ServiceResult{Status: EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, Geofences: []location.Geofence{fence}}}},
		{"denied carries permission without payload", &location.Request{Operation: location.RegisterGeofence, Geofence: &fence},
			ServiceResult{Status: EffectDenied, Permission: string(location.Denied), Message: "Precise location permission is required."},
			ServiceResult{Status: EffectDenied, Permission: "bogus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got ServiceResult
			rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Location: tc.req}, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				got = outcome
				return Result{Announcement: "Settled."}, nil
			}, nil, hello)
			opened := runStartService(t, rt, cmd)
			if opened.Error != nil || opened.ServiceID == "" {
				t.Fatalf("geofence admission failed: %+v", opened)
			}
			bad := cmd
			bad.Kind, bad.RequestID, bad.Action, bad.ServiceID, bad.ServiceResult = "service-result", "bad-result", "", opened.ServiceID, &tc.bad
			if reply := serviceCommand(t, context.Background(), rt, bad); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatalf("accepted invalid geofence outcome: %+v", reply)
			}
			if reply := settleServiceCmd(t, rt, cmd, "good-result", opened.ServiceID, &tc.good); reply.Error != nil || got.Status != tc.good.Status {
				t.Fatalf("settled = %+v (status %q, want %q)", reply, got.Status, tc.good.Status)
			}
		})
	}
}

func TestAppEventsGeofenceDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	allOps := []string{string(location.Status), string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences), string(location.ObserveGeofences)}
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := eventRuntime(t, tc.owner, nil)
			hello := geofenceEventHello(rt, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if hello.GeofenceEvents != tc.flag {
				t.Errorf("GeofenceEvents = %t, want %t", hello.GeofenceEvents, tc.flag)
			}
			for op, want := range map[location.Operation]Support{location.RegisterGeofence: tc.manage, location.RemoveGeofence: tc.manage, location.ListGeofences: tc.manage, location.ObserveGeofences: tc.observe} {
				if got := hello.Contract.OperationSupport(CapabilityLocation, string(op)); got != want {
					t.Errorf("%s support = %q, want %q", op, got, want)
				}
			}
			reply := sendAppEvent(rt, hello.Connection, Command{Kind: "geofence-interest"})
			if tc.observe == SupportAvailable {
				assertAudioWatch(t, reply, (*NetworkWatch)(reply.GeofenceWatch), false, "geofence-interest")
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
		rt := eventRuntime(t, events, nil)
		hello := geofenceEventHello(rt, "android", true, string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences), string(location.ObserveGeofences))
		send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
		interest := Command{Kind: "geofence-interest"}
		watch := func(r Reply, active bool) uint64 {
			return assertAudioWatch(t, r, (*NetworkWatch)(r.GeofenceWatch), active, "geofence interest")
		}
		deliver := func(gen uint64, ev *location.GeofenceEvent, code string) {
			assertAudioErrCode(t, send(Command{Kind: "geofence-event", EventGeneration: gen, GeofenceEvent: ev}), code, "geofence event")
		}

		observed, cancel := events.SubscribeGeofences()
		watch(send(interest), false)
		noEvent(t, observed)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		gen := watch(send(interest), true)

		deliver(gen, nil, "invalid_request")
		deliver(gen, &location.GeofenceEvent{GeofenceID: "-bad", Transition: location.GeofenceEnter, TimestampMillis: 1}, "invalid_request")
		deliver(gen, &location.GeofenceEvent{GeofenceID: "office", Transition: "dwell", TimestampMillis: 1}, "invalid_request")
		deliver(gen, &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: 0}, "invalid_request")
		noEvent(t, observed)

		enter := location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: 1000}
		exit := location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceExit, TimestampMillis: 2000}
		second, cancelSecond := events.SubscribeGeofences()
		deliver(gen, &enter, "")
		deliver(gen, &exit, "")
		for _, ch := range []<-chan location.GeofenceEvent{observed, second} {
			needEvent(t, ch, enter)
			needEvent(t, ch, exit)
		}
		cancelSecond()
		closedEvents(t, second)

		for i := int64(1); i <= 70; i++ {
			deliver(gen, &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i}, "")
		}
		for i := int64(7); i <= 70; i++ {
			needEvent(t, observed, location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i})
		}
		noEvent(t, observed)

		waiting := waitAudioInterest(t, send, interest.Kind, gen)
		deliver(gen, &enter, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		watch(needInterestReply(t, waiting, "background"), false)
		deliver(gen, &exit, "stale")
		needEvent(t, observed, enter)
		noEvent(t, observed)

		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		resumed := watch(send(interest), true)
		deliver(gen, &exit, "stale")
		deliver(resumed, &exit, "")
		needEvent(t, observed, exit)

		waiting = waitAudioInterest(t, send, interest.Kind, resumed)
		cancel()
		cancel()
		closedEvents(t, observed)
		stopped := watch(needInterestReply(t, waiting, "last unsubscribe"), false)
		deliver(resumed, &enter, "stale")

		waiting = waitAudioInterest(t, send, interest.Kind, stopped)
		observed, _ = events.SubscribeGeofences()
		resubscribed := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = waitAudioInterest(t, send, interest.Kind, resubscribed)
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		deliver(resubscribed, &enter, "expired")
		events.Close()
		closedEvents(t, observed)
	})
}

func TestAppEventsGeofenceCancelDrainsBufferedEventsAndPostClose(t *testing.T) {
	events := new(AppEvents)
	rt := eventRuntime(t, events, nil)
	hello := geofenceEventHello(rt, "android", true, string(location.RegisterGeofence), string(location.RemoveGeofence), string(location.ListGeofences), string(location.ObserveGeofences))
	send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
	observed, cancel := events.SubscribeGeofences()
	send(Command{Kind: "lifecycle", Lifecycle: Foreground})
	ir := send(Command{Kind: "geofence-interest"})
	gen := assertAudioWatch(t, ir, (*NetworkWatch)(ir.GeofenceWatch), true, "geofence interest")
	for i := int64(1); i <= 3; i++ {
		if r := send(Command{Kind: "geofence-event", EventGeneration: gen, GeofenceEvent: &location.GeofenceEvent{GeofenceID: "office", Transition: location.GeofenceEnter, TimestampMillis: i * 1000}}); r.Error != nil {
			t.Fatalf("deliver event %d: %+v", i, r)
		}
	}
	if len(observed) != 3 {
		t.Fatalf("buffered len = %d, want 3", len(observed))
	}
	cancel()
	if len(observed) != 0 {
		t.Fatalf("buffered len after cancel = %d, want 0", len(observed))
	}
	closedEvents(t, observed)
	events.Close()
	afterClose, cancelAfter := events.SubscribeGeofences()
	closedEvents(t, afterClose)
	cancelAfter()
}
