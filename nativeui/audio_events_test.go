package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func audioEventHello(t *testing.T, runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	t.Helper()
	hello := Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityAudio: SupportAvailable, CapabilityNetwork: SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityNetwork: {network.Status, network.Observe},
		},
	}
	if lifecycle {
		hello.Capabilities[CapabilityLifecycle] = SupportAvailable
	}
	if len(operations) > 0 {
		hello.Operations[CapabilityAudio] = operations
	}
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply
}

func TestAppEventsAudioDiscovery(t *testing.T) {
	events, closed := new(AppEvents), new(AppEvents)
	t.Cleanup(events.Close)
	closed.Close()
	for _, tc := range []struct {
		name, renderer                 string
		events                         *AppEvents
		lifecycle                      bool
		operations                     []string
		wantRecord, wantRoute, wantInt Support
		routeError, interruptionError  string
	}{
		{"full with record", "android", events, true, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}, SupportAvailable, SupportAvailable, SupportAvailable, "", ""},
		{"observe only", "android", events, true, []string{audio.ObserveRoute, audio.ObserveInterruptions}, SupportUnavailable, SupportAvailable, SupportAvailable, "", ""},
		{"route only", "android", events, true, []string{audio.ObserveRoute}, SupportUnavailable, SupportAvailable, SupportUnavailable, "", "unsupported"},
		{"interruptions only", "android", events, true, []string{audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportAvailable, "unsupported", ""},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"no lifecycle", "android", events, false, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}, SupportAvailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
		{"no owner", "android", nil, true, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}, SupportAvailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"closed owner", "android", closed, true, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions}, SupportAvailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
		{"UIKit", "uikit", events, true, []string{audio.ObserveRoute, audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportUnavailable, "unsupported", "unsupported"},
		{"WebView", "webview", events, true, []string{audio.ObserveRoute, audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportUnavailable, "expired", "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.events, nil)
			hello := audioEventHello(t, runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if got := hello.Contract.OperationSupport(CapabilityAudio, audio.Record); got != tc.wantRecord {
				t.Fatalf("record support = %q, want %q", got, tc.wantRecord)
			}
			if got := hello.Contract.OperationSupport(CapabilityAudio, audio.ObserveRoute); got != tc.wantRoute {
				t.Fatalf("route observation support = %q, want %q", got, tc.wantRoute)
			}
			if got := hello.Contract.OperationSupport(CapabilityAudio, audio.ObserveInterruptions); got != tc.wantInt {
				t.Fatalf("interruption observation support = %q, want %q", got, tc.wantInt)
			}
			wantAudioEvents := tc.wantRoute == SupportAvailable || tc.wantInt == SupportAvailable
			if hello.AudioEvents != wantAudioEvents {
				t.Fatalf("AudioEvents handshake = %t, want %t", hello.AudioEvents, wantAudioEvents)
			}
			routeReply := sendAppEvent(runtime, hello.Connection, Command{Kind: "audio-route-interest"})
			if tc.routeError == "" {
				if routeReply.Error != nil || routeReply.AudioRouteWatch == nil || routeReply.AudioRouteWatch.Active {
					t.Fatalf("discovery started route observation: %+v", routeReply)
				}
			} else if routeReply.AudioRouteWatch != nil || routeReply.Error == nil || routeReply.Error.Code != tc.routeError {
				t.Fatalf("route interest = %+v, want %q", routeReply, tc.routeError)
			}
			intReply := sendAppEvent(runtime, hello.Connection, Command{Kind: "audio-interruption-interest"})
			if tc.interruptionError == "" {
				if intReply.Error != nil || intReply.AudioInterruptionWatch == nil || intReply.AudioInterruptionWatch.Active {
					t.Fatalf("discovery started interruption observation: %+v", intReply)
				}
			} else if intReply.AudioInterruptionWatch != nil || intReply.Error == nil || intReply.Error.Code != tc.interruptionError {
				t.Fatalf("interruption interest = %+v, want %q", intReply, tc.interruptionError)
			}
		})
	}
}

func TestAppEventsAudioRouteDemandAndDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := audioEventHello(t, runtime, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.AudioRouteWatch == nil || reply.AudioRouteWatch.Active != active {
				t.Fatalf("audio route interest = %+v, want active %v", reply, active)
			}
			return reply.AudioRouteWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: "audio-route-interest", EventGeneration: generation}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		change := func(generation uint64, route *audio.Route, code string) {
			t.Helper()
			reply := send(Command{Kind: "audio-route-change", EventGeneration: generation, AudioRouteChange: route})
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("audio route change = %+v, want error %q", reply, code)
			}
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

		// Route demand does not activate interruption or network watches.
		if other := send(Command{Kind: "audio-interruption-interest"}); other.Error != nil || other.AudioInterruptionWatch == nil || other.AudioInterruptionWatch.Active {
			t.Fatalf("route demand affected interruption watch: %+v", other)
		}
		if other := send(Command{Kind: "network-interest"}); other.Error != nil || other.NetworkWatch == nil || other.NetworkWatch.Active {
			t.Fatalf("route demand affected network watch: %+v", other)
		}

		speaker := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker}}
		bt := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker, audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
		wired := audio.Route{Outputs: []audio.OutputKind{audio.OutputWiredHeadphones}, HasExternalOutput: true}
		invalid := audio.Route{Outputs: []audio.OutputKind{"user-airpods"}}
		inconsistent := audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}, BluetoothActive: false, HasExternalOutput: true}

		change(gen, nil, "invalid_request")
		change(gen, &invalid, "invalid_request")
		change(gen, &inconsistent, "invalid_request")

		change(gen, &speaker, "")
		received := needRoute(routes, speaker)
		// Mutating caller slice must not corrupt stored route.
		received.Outputs[0] = audio.OutputOther
		change(gen, &speaker, "")
		noEvent(t, routes)

		second, cancelSecond := events.SubscribeAudioRoute()
		needRoute(second, speaker)
		cancelSecond()
		closedEvents(t, second)

		// Slow reader receives newest pending snapshot.
		change(gen, &bt, "")
		change(gen, &wired, "")
		needRoute(routes, wired)

		waiting := wait(gen)
		if reply := send(Command{Kind: "audio-route-interest", EventGeneration: gen}); reply.Error == nil || reply.Error.Code != "pending" {
			t.Fatalf("admitted overlapping route interest: %+v", reply)
		}
		change(gen, &bt, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		bg := watch(needInterestReply(t, waiting, "background"), false)
		if bg == gen {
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

		waiting = wait(resumed)
		change(resumed, &speaker, "")
		cancel()
		cancel()
		closedEvents(t, routes)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		if stopped == resumed {
			t.Fatal("last unsubscribe did not revoke route generation")
		}
		change(resumed, &bt, "stale")

		waiting = wait(stopped)
		routes, _ = events.SubscribeAudioRoute()
		noEvent(t, routes)
		resub := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait(resub)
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
		runtime := eventRuntime(t, events, nil)
		hello := audioEventHello(t, runtime, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.AudioInterruptionWatch == nil || reply.AudioInterruptionWatch.Active != active {
				t.Fatalf("audio interruption interest = %+v, want active %v", reply, active)
			}
			return reply.AudioInterruptionWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: "audio-interruption-interest", EventGeneration: generation}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		change := func(generation uint64, event *audio.Interruption, code string) {
			t.Helper()
			reply := send(Command{Kind: "audio-interruption-change", EventGeneration: generation, AudioInterruptionChange: event})
			if code == "" && reply.Error != nil || code != "" && (reply.Error == nil || reply.Error.Code != code) {
				t.Fatalf("audio interruption change = %+v, want error %q", reply, code)
			}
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
		invalid := audio.Interruption{Kind: audio.InterruptionBegan, Reason: audio.InterruptionReasonTransient, ShouldResume: true}

		change(gen, nil, "invalid_request")
		change(gen, &invalid, "invalid_request")

		// Rapid back-to-back transitions stay ordered.
		change(gen, &beganTransient, "")
		change(gen, &endedResume, "")
		needEvent(t, interruptions, beganTransient)
		needEvent(t, interruptions, endedResume)

		// New subscriber does not receive past historical interruptions.
		second, cancelSecond := events.SubscribeAudioInterruptions()
		noEvent(t, second)
		change(gen, &duck, "")
		change(gen, &unduck, "")
		needEvent(t, interruptions, duck)
		needEvent(t, interruptions, unduck)
		needEvent(t, second, duck)
		needEvent(t, second, unduck)
		cancelSecond()
		closedEvents(t, second)

		// Bounded buffer drops oldest unread without blocking.
		for i := 0; i < audioInterruptionBuffer+3; i++ {
			ev := beganTransient
			if i == audioInterruptionBuffer+2 {
				ev = beganLoss
			}
			change(gen, &ev, "")
		}
		var drained []audio.Interruption
		for i := 0; i < audioInterruptionBuffer; i++ {
			select {
			case ev := <-interruptions:
				drained = append(drained, ev)
			default:
				t.Fatalf("expected %d buffered interruptions, got %d", audioInterruptionBuffer, i)
			}
		}
		if drained[len(drained)-1] != beganLoss {
			t.Fatalf("newest buffered interruption = %+v, want %+v", drained[len(drained)-1], beganLoss)
		}
		noEvent(t, interruptions)

		waiting := wait(gen)
		change(gen, &beganLoss, "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		bg := watch(needInterestReply(t, waiting, "background"), false)
		if bg == gen {
			t.Fatal("background did not revoke interruption generation")
		}
		noEvent(t, interruptions)
		change(gen, &endedResume, "stale")

		send(Command{Kind: "lifecycle", Lifecycle: Foreground})
		send(Command{Kind: "audio-visibility", Lifecycle: Foreground})
		resumed := watch(send(Command{Kind: "audio-interruption-interest"}), true)
		waiting = wait(resumed)
		change(resumed, &beganTransient, "")
		cancel()
		cancel()
		closedEvents(t, interruptions)
		stopped := watch(needInterestReply(t, waiting, "unsubscribe"), false)
		if stopped == resumed {
			t.Fatal("last unsubscribe did not revoke interruption generation")
		}
		change(resumed, &endedResume, "stale")

		waiting = wait(stopped)
		interruptions, _ = events.SubscribeAudioInterruptions()
		active := watch(needInterestReply(t, waiting, "resubscribe"), true)
		waiting = wait(active)
		change(active, &beganLoss, "")
		events.Close()
		needExpiredInterest(t, waiting)
		closedEvents(t, interruptions)
		change(active, &endedResume, "expired")
	})
}

func TestAppEventsAudioPauseWhileScreenOpens(t *testing.T) {
	synctest.Test(t, testAppEventsAudioPauseWhileScreenOpens)
}

func testAppEventsAudioPauseWhileScreenOpens(t *testing.T) {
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
	runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	hello := audioEventHello(t, runtime, "android", true, audio.ObserveRoute, audio.ObserveInterruptions)
	send := func(command Command, wantCode string) Reply {
		t.Helper()
		reply := sendAppEvent(runtime, hello.Connection, command)
		code := ""
		if reply.Error != nil {
			code = reply.Error.Code
		}
		if code != wantCode {
			t.Fatalf("%s returned %+v, want error code %q", command.Kind, reply.Error, wantCode)
		}
		return reply
	}
	watches := func(active bool) (uint64, uint64) {
		t.Helper()
		route := send(Command{Kind: "audio-route-interest"}, "").AudioRouteWatch
		interruption := send(Command{Kind: "audio-interruption-interest"}, "").AudioInterruptionWatch
		if route == nil || interruption == nil || route.Active != active || interruption.Active != active {
			t.Fatalf("audio demand = route %+v, interruption %+v, want active %t", route, interruption, active)
		}
		return route.Generation, interruption.Generation
	}
	speaker := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker}}
	duck := audio.Interruption{Kind: audio.InterruptionDuck, Reason: audio.InterruptionReasonDuck}
	publish := func(route, interruption uint64, code string) {
		t.Helper()
		send(Command{Kind: "audio-route-change", EventGeneration: route, AudioRouteChange: &speaker}, code)
		send(Command{Kind: "audio-interruption-change", EventGeneration: interruption, AudioInterruptionChange: &duck}, code)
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
		opened <- runtime.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/"})
	}()
	<-entered
	// A blocked screen handler must leave Go free to process the Android pause.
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
}

func TestAudioRecordingCompatibilityWithObservationOperations(t *testing.T) {
	ctx := context.Background()
	request := ServiceRequest{ID: "device", Audio: &audio.Request{Title: "Voice note"}}
	for _, tc := range []struct {
		name        string
		renderer    string
		withEvents  bool
		operations  []string
		wantAllowed bool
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
				Actions: map[string]Handle{
					"start": func(context.Context, Request) (Result, error) { return Result{Service: &request}, nil },
				},
				Services: map[string]ServiceRespond{
					"device": func(_ context.Context, _ Request, _ ServiceResult) (Result, error) {
						return Result{Announcement: "Recorded"}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var events *AppEvents
			if tc.withEvents {
				events = new(AppEvents)
				t.Cleanup(events.Close)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
			if err != nil {
				t.Fatal(err)
			}
			hello := audioEventHello(t, runtime, tc.renderer, true, tc.operations...)
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/device"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			command := Command{Connection: hello.Connection, Instance: opened.Instance, Revision: 1, Kind: "action", RequestID: "start", Action: "start"}
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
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
