package nativeui

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func audioEventHello(t *testing.T, rt *Runtime, renderer string, lifecycle bool, ops ...string) Reply {
	t.Helper()
	hello := Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityAudio: SupportAvailable, CapabilityNetwork: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityNetwork: {network.Status, network.Observe}},
	}
	if lifecycle {
		hello.Capabilities[CapabilityLifecycle] = SupportAvailable
	}
	if len(ops) > 0 {
		hello.Operations[CapabilityAudio] = ops
	}
	reply := serviceCommand(t, context.Background(), rt, Command{Kind: "hello", Hello: &hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply
}

func assertAudioWatch(t *testing.T, reply Reply, watch *NetworkWatch, active bool, label string) uint64 {
	t.Helper()
	if reply.Error != nil || watch == nil || watch.Active != active {
		t.Fatalf("%s = %+v, want active %v", label, reply, active)
	}
	return watch.Generation
}

func assertAudioErrCode(t *testing.T, reply Reply, want, label string) {
	t.Helper()
	code := ""
	if reply.Error != nil {
		code = reply.Error.Code
	}
	if code != want {
		t.Fatalf("%s = %+v, want error %q", label, reply, want)
	}
}

func waitAudioInterest(t *testing.T, send func(Command) Reply, kind string, gen uint64) <-chan Reply {
	t.Helper()
	done := make(chan Reply, 1)
	go func() { done <- send(Command{Kind: kind, EventGeneration: gen}) }()
	synctest.Wait()
	noEvent(t, done)
	return done
}

func TestAppEventsAudioDiscovery(t *testing.T) {
	events, closed := new(AppEvents), new(AppEvents)
	t.Cleanup(events.Close)
	closed.Close()
	allObs := []string{audio.ObserveRoute, audio.ObserveInterruptions}
	allRec := []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}
	for _, tc := range []struct {
		name, renderer                 string
		events                         *AppEvents
		lifecycle                      bool
		operations                     []string
		wantRecord, wantRoute, wantInt Support
		routeError, interruptionError  string
	}{
		{"full with record", "android", events, true, allRec, SupportAvailable, SupportAvailable, SupportAvailable, "", ""},
		{"observe only", "android", events, true, allObs, SupportUnavailable, SupportAvailable, SupportAvailable, "", ""},
		{"route only", "android", events, true, []string{audio.ObserveRoute}, SupportUnavailable, SupportAvailable, SupportUnavailable, "", "unsupported"},
		{"interruptions only", "android", events, true, []string{audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportAvailable, "unsupported", ""},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"no lifecycle", "android", events, false, allRec, SupportAvailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
		{"no owner", "android", nil, true, allRec, SupportAvailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"closed owner", "android", closed, true, allRec, SupportAvailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
		{"UIKit", "uikit", events, true, allObs, SupportUnavailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"WebView", "webview", events, true, allObs, SupportUnavailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := eventRuntime(t, tc.events, nil)
			hello := audioEventHello(t, rt, tc.renderer, tc.lifecycle, tc.operations...)
			for _, chk := range []struct {
				op   string
				want Support
			}{{audio.Record, tc.wantRecord}, {audio.ObserveRoute, tc.wantRoute}, {audio.ObserveInterruptions, tc.wantInt}} {
				if got := hello.Contract.OperationSupport(CapabilityAudio, chk.op); got != chk.want {
					t.Fatalf("%s support = %q, want %q", chk.op, got, chk.want)
				}
			}
			if want := tc.wantRoute == SupportAvailable || tc.wantInt == SupportAvailable; hello.AudioEvents != want {
				t.Fatalf("AudioEvents handshake = %t, want %t", hello.AudioEvents, want)
			}
			checkInterest := func(kind, wantErr string, watch func(Reply) *NetworkWatch) {
				r := sendAppEvent(rt, hello.Connection, Command{Kind: kind})
				if wantErr == "" {
					assertAudioWatch(t, r, watch(r), false, kind)
				} else if watch(r) != nil || r.Error == nil || r.Error.Code != wantErr {
					t.Fatalf("%s = %+v, want %q", kind, r, wantErr)
				}
			}
			checkInterest("audio-route-interest", tc.routeError, func(r Reply) *NetworkWatch { return (*NetworkWatch)(r.AudioRouteWatch) })
			checkInterest("audio-interruption-interest", tc.interruptionError, func(r Reply) *NetworkWatch { return (*NetworkWatch)(r.AudioInterruptionWatch) })
		})
	}
}

func TestAppEventsAudioRouteDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		rt := eventRuntime(t, events, nil)
		hello := audioEventHello(t, rt, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
		send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
		watch := func(r Reply, active bool) uint64 {
			return assertAudioWatch(t, r, (*NetworkWatch)(r.AudioRouteWatch), active, "audio route interest")
		}
		change := func(gen uint64, route *audio.Route, code string) {
			assertAudioErrCode(t, send(Command{Kind: "audio-route-change", EventGeneration: gen, AudioRouteChange: route}), code, "audio route change")
		}
		needRoute := func(ch <-chan audio.Route, want audio.Route) audio.Route {
			t.Helper()
			select {
			case got, ok := <-ch:
				if !ok || !got.Equal(want) {
					t.Fatalf("route = %+v (open=%v), want %+v", got, ok, want)
				}
				return got
			default:
				t.Fatalf("no route event, want %+v", want)
				return audio.Route{}
			}
		}

		routes, cancel := events.SubscribeAudioRoute()
		watch(send(Command{Kind: "audio-route-interest"}), false)
		noEvent(t, routes)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground})
		gen := watch(send(Command{Kind: "audio-route-interest"}), true)

		otherInt := send(Command{Kind: "audio-interruption-interest"})
		assertAudioWatch(t, otherInt, (*NetworkWatch)(otherInt.AudioInterruptionWatch), false, "interruption watch")
		if other := send(Command{Kind: "network-interest"}); other.Error != nil || other.NetworkWatch == nil || other.NetworkWatch.Active {
			t.Fatalf("route demand affected network watch: %+v", other)
		}

		speaker := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker}}
		bt := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker, audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
		wired := audio.Route{Outputs: []audio.OutputKind{audio.OutputWiredHeadphones}, HasExternalOutput: true}
		change(gen, nil, "invalid_request")
		change(gen, &audio.Route{Outputs: []audio.OutputKind{"user-airpods"}}, "invalid_request")
		change(gen, &audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}, HasExternalOutput: true}, "invalid_request")

		change(gen, &speaker, "")
		received := needRoute(routes, speaker)
		received.Outputs[0] = audio.OutputOther
		change(gen, &speaker, "")
		noEvent(t, routes)

		second, cancelSecond := events.SubscribeAudioRoute()
		needRoute(second, speaker)
		cancelSecond()
		closedEvents(t, second)

		change(gen, &bt, "")
		change(gen, &wired, "")
		needRoute(routes, wired)

		waiting := waitAudioInterest(t, send, "audio-route-interest", gen)
		assertAudioErrCode(t, send(Command{Kind: "audio-route-interest", EventGeneration: gen}), "pending", "overlapping route interest")
		change(gen, &bt, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		if bg := watch(needInterestReply(t, waiting, "background"), false); bg == gen {
			t.Fatal("background did not revoke route generation")
		}
		noEvent(t, routes)
		change(gen, &wired, "stale")

		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground})
		resumed := watch(send(Command{Kind: "audio-route-interest"}), true)
		change(gen, &wired, "stale")
		change(resumed, &wired, "")
		needRoute(routes, wired)

		waiting = waitAudioInterest(t, send, "audio-route-interest", resumed)
		change(resumed, &speaker, "")
		cancel()
		cancel()
		closedEvents(t, routes)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		if stopped == resumed {
			t.Fatal("last unsubscribe did not revoke route generation")
		}
		change(resumed, &bt, "stale")

		waiting = waitAudioInterest(t, send, "audio-route-interest", stopped)
		routes, _ = events.SubscribeAudioRoute()
		noEvent(t, routes)
		resub := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = waitAudioInterest(t, send, "audio-route-interest", resub)
		change(resub, &bt, "")
		send(Command{Kind: "events-close"})
		needExpiredInterest(t, waiting)
		noEvent(t, routes)
		change(resub, &bt, "expired")
		events.Close()
		closedEvents(t, routes)
	})
}

func TestAppEventsAudioInterruptionDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		rt := eventRuntime(t, events, nil)
		hello := audioEventHello(t, rt, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
		send := func(c Command) Reply { return sendAppEvent(rt, hello.Connection, c) }
		watch := func(r Reply, active bool) uint64 {
			return assertAudioWatch(t, r, (*NetworkWatch)(r.AudioInterruptionWatch), active, "audio interruption interest")
		}
		change := func(gen uint64, ev *audio.Interruption, code string) {
			assertAudioErrCode(t, send(Command{Kind: "audio-interruption-change", EventGeneration: gen, AudioInterruptionChange: ev}), code, "audio interruption change")
		}

		interruptions, cancel := events.SubscribeAudioInterruptions()
		watch(send(Command{Kind: "audio-interruption-interest"}), false)
		noEvent(t, interruptions)
		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground})
		gen := watch(send(Command{Kind: "audio-interruption-interest"}), true)

		if other := send(Command{Kind: "audio-route-interest"}); other.Error != nil || other.AudioRouteWatch == nil || other.AudioRouteWatch.Active {
			t.Fatalf("interruption demand affected route watch: %+v", other)
		}

		beganTransient := audio.Interruption{Kind: audio.InterruptionBegan, Reason: audio.InterruptionReasonTransient}
		endedResume := audio.Interruption{Kind: audio.InterruptionEnded, Reason: audio.InterruptionReasonRegained, ShouldResume: true}
		duck := audio.Interruption{Kind: audio.InterruptionDuck, Reason: audio.InterruptionReasonDuck}
		unduck := audio.Interruption{Kind: audio.InterruptionUnduck, Reason: audio.InterruptionReasonRegained}
		beganLoss := audio.Interruption{Kind: audio.InterruptionBegan, Reason: audio.InterruptionReasonLoss}
		change(gen, nil, "invalid_request")
		change(gen, &audio.Interruption{Kind: audio.InterruptionBegan, Reason: audio.InterruptionReasonTransient, ShouldResume: true}, "invalid_request")

		change(gen, &beganTransient, "")
		change(gen, &endedResume, "")
		needEvent(t, interruptions, beganTransient)
		needEvent(t, interruptions, endedResume)

		second, cancelSecond := events.SubscribeAudioInterruptions()
		noEvent(t, second)
		change(gen, &duck, "")
		change(gen, &unduck, "")
		for _, ch := range []<-chan audio.Interruption{interruptions, second} {
			needEvent(t, ch, duck)
			needEvent(t, ch, unduck)
		}
		cancelSecond()
		closedEvents(t, second)

		for i := range audioInterruptionBuffer + 3 {
			ev := beganTransient
			if i == audioInterruptionBuffer+2 {
				ev = beganLoss
			}
			change(gen, &ev, "")
		}
		var last audio.Interruption
		for i := range audioInterruptionBuffer {
			select {
			case last = <-interruptions:
			default:
				t.Fatalf("expected %d buffered interruptions, got %d", audioInterruptionBuffer, i)
			}
		}
		if last != beganLoss {
			t.Fatalf("newest buffered interruption = %+v, want %+v", last, beganLoss)
		}
		noEvent(t, interruptions)

		waiting := waitAudioInterest(t, send, "audio-interruption-interest", gen)
		change(gen, &beganLoss, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		if bg := watch(needInterestReply(t, waiting, "background"), false); bg == gen {
			t.Fatal("background did not revoke interruption generation")
		}
		noEvent(t, interruptions)
		change(gen, &endedResume, "stale")

		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground})
		resumed := watch(send(Command{Kind: "audio-interruption-interest"}), true)
		waiting = waitAudioInterest(t, send, "audio-interruption-interest", resumed)
		change(resumed, &beganTransient, "")
		cancel()
		cancel()
		closedEvents(t, interruptions)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		if stopped == resumed {
			t.Fatal("last unsubscribe did not revoke interruption generation")
		}
		change(resumed, &endedResume, "stale")

		waiting = waitAudioInterest(t, send, "audio-interruption-interest", stopped)
		interruptions, _ = events.SubscribeAudioInterruptions()
		active := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = waitAudioInterest(t, send, "audio-interruption-interest", active)
		change(active, &beganLoss, "")
		events.Close()
		needExpiredInterest(t, waiting)
		closedEvents(t, interruptions)
		change(active, &endedResume, "expired")
	})
}

func TestAppEventsAudioPauseWhileScreenOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		entered, subscribe := make(chan struct{}), make(chan struct{})
		var pausedRoutes <-chan audio.Route
		var pausedInterruptions <-chan audio.Interruption
		app, err := New("/", Route{Path: "/", Screen: func(ctx context.Context, _ Request) (Screen, error) {
			close(entered)
			select {
			case <-subscribe:
			case <-ctx.Done():
				return Screen{}, ctx.Err()
			}
			pausedRoutes, _ = events.SubscribeAudioRoute()
			pausedInterruptions, _ = events.SubscribeAudioInterruptions()
			return Screen{Title: "Home", Text: "Audio"}, nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := NewRuntime(app, RuntimeOptions{Events: events})
		if err != nil {
			t.Fatal(err)
		}
		hello := audioEventHello(t, rt, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
		send := func(c Command, wantCode string) Reply {
			r := sendAppEvent(rt, hello.Connection, c)
			assertAudioErrCode(t, r, wantCode, c.Kind)
			return r
		}
		watches := func(active bool) (uint64, uint64) {
			r1 := send(Command{Kind: "audio-route-interest"}, "")
			r2 := send(Command{Kind: "audio-interruption-interest"}, "")
			return assertAudioWatch(t, r1, (*NetworkWatch)(r1.AudioRouteWatch), active, "route"), assertAudioWatch(t, r2, (*NetworkWatch)(r2.AudioInterruptionWatch), active, "interruption")
		}
		speaker := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker}}
		duck := audio.Interruption{Kind: audio.InterruptionDuck, Reason: audio.InterruptionReasonDuck}
		publish := func(routeGen, intGen uint64, code string) {
			send(Command{Kind: "audio-route-change", EventGeneration: routeGen, AudioRouteChange: &speaker}, code)
			send(Command{Kind: "audio-interruption-change", EventGeneration: intGen, AudioInterruptionChange: &duck}, code)
		}

		lifecycle, _ := events.SubscribeLifecycle()
		routes, _ := events.SubscribeAudioRoute()
		interruptions, _ := events.SubscribeAudioInterruptions()
		send(Command{Kind: "lifecycle", Lifecycle: Foreground}, "")
		needEvent(t, lifecycle, Foreground)
		watches(false)
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground}, "")
		routeGen, interruptionGen := watches(true)
		publish(routeGen, interruptionGen, "")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		opened := make(chan Reply, 1)
		go func() {
			opened <- rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
		}()
		<-entered
		send(Command{Kind: "audio-visibility", Lifecycle: Background}, "")
		watches(false)
		noEvent(t, lifecycle)
		noEvent(t, routes)
		noEvent(t, interruptions)
		publish(routeGen, interruptionGen, "stale")
		close(subscribe)
		if reply := <-opened; reply.Error != nil {
			t.Fatal(reply.Error)
		}
		noEvent(t, pausedRoutes)
		noEvent(t, pausedInterruptions)
		watches(false)

		send(Command{Kind: "audio-visibility", Lifecycle: Foreground}, "")
		newRouteGen, newInterruptionGen := watches(true)
		publish(routeGen, interruptionGen, "stale")
		publish(newRouteGen, newInterruptionGen, "")
		for _, ch := range []<-chan audio.Route{routes, pausedRoutes} {
			select {
			case got := <-ch:
				if !got.Equal(speaker) {
					t.Fatalf("resumed route = %+v, want %+v", got, speaker)
				}
			default:
				t.Fatal("missing fresh route after resume")
			}
		}
		needEvent(t, interruptions, duck)
		needEvent(t, pausedInterruptions, duck)
		noEvent(t, lifecycle)
	})
}

func TestAudioRecordingCompatibilityWithObservationOperations(t *testing.T) {
	ctx := context.Background()
	request := ServiceRequest{ID: "device", Audio: &audio.Request{Title: "Voice note"}}
	for _, tc := range []struct {
		name, renderer string
		withEvents     bool
		operations     []string
		wantAllowed    bool
	}{
		{"Android observe only with events refuses record", "android", true, []string{audio.ObserveRoute, audio.ObserveInterruptions}, false},
		{"Android observe only without events refuses record", "android", false, []string{audio.ObserveRoute, audio.ObserveInterruptions}, false},
		{"Android record plus observe admits record", "android", true, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}, true},
		{"Legacy Android without operations admits record", "android", false, nil, true},
		{"UIKit without operations admits record", "uikit", false, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/device", Route{
				Path: "/device",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Audio", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: &request}, nil }},
				Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Announcement: "Recorded"}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var events *AppEvents
			if tc.withEvents {
				events = new(AppEvents)
				t.Cleanup(events.Close)
			}
			rt, err := NewRuntime(app, RuntimeOptions{Events: events})
			if err != nil {
				t.Fatal(err)
			}
			hello := audioEventHello(t, rt, tc.renderer, true, tc.operations...)
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/device"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			reply := runFileAction(t, rt, hello.Connection, opened.Instance, "start", "start")
			if tc.wantAllowed {
				if reply.Error != nil || reply.ServiceID == "" {
					t.Fatalf("expected audio recording admission, got %+v", reply)
				}
			} else if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("expected unsupported recording refusal, got %+v", reply)
			}
		})
	}
}

func TestHelloFiltersOnlyTheNegotiatedCopy(t *testing.T) {
	rt := eventRuntime(t, nil, nil)
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityAudio: SupportAvailable,
	}}
	for _, tc := range []struct {
		ops        []string
		want       Support
		keepRecord bool
	}{
		{nil, SupportAvailable, false},
		{[]string{audio.ObserveRoute}, SupportUnavailable, false},
		{[]string{audio.ObserveRoute, audio.Record}, SupportAvailable, true},
	} {
		hello.Operations = nil
		if tc.ops != nil {
			hello.Operations = map[Capability][]string{CapabilityAudio: slices.Clone(tc.ops)}
		}
		r := rt.Handle(context.Background(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &hello})
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		if got := r.Contract.Capabilities[CapabilityAudio]; got != tc.want {
			t.Errorf("%v: audio support %q, want %q", tc.ops, got, tc.want)
		}
		ops, present := r.Contract.Operations[CapabilityAudio]
		if present != tc.keepRecord || present && !slices.Equal(ops, []string{audio.Record}) {
			t.Errorf("%v: unexpected operations %v", tc.ops, r.Contract.Operations)
		}
		if !slices.Equal(hello.Operations[CapabilityAudio], tc.ops) || hello.Capabilities[CapabilityAudio] != SupportAvailable {
			t.Fatal("negotiation mutated the advertisement")
		}
	}
}
