package nativeui

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/network"
)

func eventRuntime(t *testing.T, events *AppEvents, now func() time.Time) *Runtime {
	t.Helper()
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Home"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Events: events, Now: now, IdleTimeout: 11 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func eventHello(runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}
	if lifecycle {
		caps[CapabilityLifecycle] = SupportAvailable
	}
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(operations) > 0 {
		caps[CapabilityNetwork] = SupportAvailable
		hello.Operations = map[Capability][]string{CapabilityNetwork: operations}
	}
	return runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
}

func sendAppEvent(runtime *Runtime, connection string, command Command) Reply {
	command.Version, command.Connection = 1, connection
	return runtime.Handle(context.Background(), command)
}

func needEvent[T comparable](t *testing.T, ch <-chan T, want T) {
	t.Helper()
	select {
	case got, ok := <-ch:
		if got != want || !ok {
			t.Fatalf("event = %v, open = %v, want %v", got, ok, want)
		}
	default:
		t.Fatalf("no event, want %v", want)
	}
}

func noEvent[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case got, ok := <-ch:
		t.Fatalf("unexpected event = %v, open = %v", got, ok)
	default:
	}
}

func closedEvents[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case got, ok := <-ch:
		if ok {
			t.Fatalf("pending event after cancel: %v", got)
		}
	default:
		t.Fatal("cancel did not close channel")
	}
}

func needInterestReply(t *testing.T, done <-chan Reply, after string) Reply {
	t.Helper()
	synctest.Wait()
	// Check before waiting on the reply, which can advance the fake clock to the timeout.
	select {
	case reply := <-done:
		return reply
	default:
		t.Fatalf("app event interest still waiting after %s", after)
		return Reply{}
	}
}

func needExpiredInterest(t *testing.T, done <-chan Reply) {
	t.Helper()
	if reply := needInterestReply(t, done, "close"); reply.Error == nil || reply.Error.Code != "expired" {
		t.Fatalf("closed event source returned %+v, want expired", reply)
	}
}

func TestAppEventsLifecycleAndDiscovery(t *testing.T) {
	events := new(AppEvents)
	t.Cleanup(events.Close)
	runtime := eventRuntime(t, events, nil)
	states, cancel := events.SubscribeLifecycle()
	android := eventHello(runtime, "android", true, network.Status, network.Observe)
	ios := eventHello(runtime, "uikit", true, network.Status)
	windows := eventHello(runtime, "win32", true)
	legacy := eventHello(runtime, "uikit", false, network.Status)
	optOut := eventHello(eventRuntime(t, nil, nil), "android", true, network.Status, network.Observe)
	if android.Error != nil || ios.Error != nil || windows.Error != nil || legacy.Error != nil || optOut.Error != nil ||
		!android.AppEvents || !ios.AppEvents || windows.AppEvents || legacy.AppEvents || optOut.AppEvents {
		t.Fatalf("event source negotiation: Android %+v, iOS %+v, Windows %+v, legacy %+v, opt-out %+v", android, ios, windows, legacy, optOut)
	}
	if android.Contract.OperationSupport(CapabilityNetwork, network.Status) != SupportAvailable ||
		android.Contract.OperationSupport(CapabilityNetwork, network.Observe) != SupportAvailable ||
		ios.Contract.OperationSupport(CapabilityNetwork, network.Status) != SupportAvailable ||
		ios.Contract.OperationSupport(CapabilityNetwork, network.Observe) != SupportUnavailable {
		t.Fatal("network discovery changed snapshot or observation availability")
	}
	noEvent(t, states)
	phase := func(id string, state LifecycleState, wantError string) {
		t.Helper()
		reply := sendAppEvent(runtime, id, Command{Kind: "lifecycle", Lifecycle: state})
		got := ""
		if reply.Error != nil {
			got = reply.Error.Code
		}
		if got != wantError {
			t.Fatalf("lifecycle %q: %+v", state, reply)
		}
	}
	phase(windows.Connection, Foreground, "expired")
	phase(android.Connection, "invalid", "invalid_request")
	noEvent(t, states)
	phase(android.Connection, Foreground, "")
	needEvent(t, states, Foreground)
	phase(android.Connection, Foreground, "")
	phase(ios.Connection, Foreground, "")
	phase(android.Connection, Background, "")
	noEvent(t, states)
	latest, _ := events.SubscribeLifecycle()
	needEvent(t, latest, Foreground)
	sendAppEvent(runtime, ios.Connection, Command{Kind: "events-close"})
	needEvent(t, states, Background)
	phase(ios.Connection, Foreground, "expired")
	cancel()
	cancel()
	closedEvents(t, states)
	phase(android.Connection, Foreground, "")
	events.Close()
	events.Close()
	closedEvents(t, latest)
	afterClose, afterCancel := events.SubscribeLifecycle()
	closedEvents(t, afterClose)
	afterCancel()
}

func TestAppEventsNetworkDemandAndOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		runtime := eventRuntime(t, events, nil)
		hello := eventHello(runtime, "android", true, network.Status, network.Observe)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		foreground := Command{Kind: "lifecycle", Lifecycle: Foreground}
		send(foreground)
		interest := Command{Kind: "network-interest"}
		started := time.Now()
		initial := send(interest).NetworkWatch
		if elapsed := time.Since(started); elapsed != 0 {
			t.Fatalf("stale network interest waited %s for the current generation", elapsed)
		}
		if initial == nil || initial.Active {
			t.Fatalf("foreground without subscribers started network work: %+v", initial)
		}
		interest.EventGeneration = initial.Generation
		wait := func() <-chan Reply {
			done := make(chan Reply, 1)
			go func() { done <- send(interest) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		waiting := wait()
		if reply := send(interest); reply.Error == nil || reply.Error.Code != "pending" {
			t.Fatalf("admitted a second wait for the same connection: %+v", reply)
		}
		results, cancel := events.SubscribeNetwork()
		noEvent(t, results)
		active := needInterestReply(t, waiting, "subscribe").NetworkWatch
		if active == nil || !active.Active || active.Generation == initial.Generation {
			t.Fatalf("subscribe failed to wake renderer: %+v", active)
		}

		wifi := network.Result{Connected: true, Transport: "wifi", Validated: true}
		change := Command{Kind: "network-change", EventGeneration: active.Generation, NetworkChange: &wifi}
		if reply := send(change); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		needEvent(t, results, wifi)
		send(change)
		noEvent(t, results)
		second, cancelSecond := events.SubscribeNetwork()
		needEvent(t, second, wifi)
		cancelSecond()
		closedEvents(t, second)
		if reply := send(Command{Kind: "network-change", EventGeneration: active.Generation, NetworkChange: &network.Result{}}); reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Fatalf("accepted malformed provider result: %+v", reply)
		}

		send(Command{Kind: "lifecycle", Lifecycle: Background})
		if reply := send(change); reply.Error == nil || reply.Error.Code != "stale" {
			t.Fatalf("accepted network callback in background: %+v", reply)
		}
		send(foreground)
		resumed := send(interest).NetworkWatch
		if resumed == nil || !resumed.Active || resumed.Generation == active.Generation {
			t.Fatalf("resume did not start a fresh watch: %+v", resumed)
		}
		if reply := send(change); reply.Error == nil || reply.Error.Code != "stale" {
			t.Fatalf("accepted callback from previous foreground: %+v", reply)
		}
		change.EventGeneration = resumed.Generation
		send(change)
		needEvent(t, results, wifi)

		offline := network.Result{Transport: "none"}
		send(Command{Kind: "network-change", EventGeneration: resumed.Generation, NetworkChange: &offline})
		send(change)
		needEvent(t, results, wifi)
		interest.EventGeneration = resumed.Generation
		waiting = wait()
		send(Command{Kind: "network-change", EventGeneration: resumed.Generation, NetworkChange: &offline})
		cancel()
		closedEvents(t, results)
		stopped := needInterestReply(t, waiting, "last subscriber cancelled").NetworkWatch
		if stopped == nil || stopped.Active || stopped.Generation == resumed.Generation {
			t.Fatalf("last cancellation did not release provider demand: %+v", stopped)
		}
		results, _ = events.SubscribeNetwork()
		noEvent(t, results)
		if reply := send(change); reply.Error == nil || reply.Error.Code != "stale" {
			t.Fatalf("accepted callback from cancelled subscription: %+v", reply)
		}
		interest.EventGeneration = send(interest).NetworkWatch.Generation
		waiting = wait()
		events.Close()
		closedEvents(t, results)
		needExpiredInterest(t, waiting)
	})
}

func TestAppEventsSourceCloseWakesNetworkInterest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := eventHello(runtime, "android", true, network.Status, network.Observe)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }

		interest := Command{Kind: "network-interest"}
		initial := send(interest)
		if initial.Error != nil || initial.NetworkWatch == nil {
			t.Fatalf("initial network interest: %+v", initial)
		}
		interest.EventGeneration = initial.NetworkWatch.Generation
		done := make(chan Reply, 1)
		go func() { done <- send(interest) }()
		synctest.Wait()
		noEvent(t, done)

		if reply := send(Command{Kind: "events-close"}); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		needExpiredInterest(t, done)
	})
}

func TestAppEventsConnectionExpiryAndUnsupportedNetwork(t *testing.T) {
	now := time.Now()
	events := new(AppEvents)
	t.Cleanup(events.Close)
	runtime := eventRuntime(t, events, func() time.Time { return now })
	states, _ := events.SubscribeLifecycle()
	noNetwork, _ := events.SubscribeNetwork()
	ios := eventHello(runtime, "uikit", true, network.Status, network.Observe)
	android := eventHello(runtime, "android", true)
	for _, hello := range []Reply{ios, android} {
		sendAppEvent(runtime, hello.Connection, Command{Kind: "lifecycle", Lifecycle: Foreground})
		if reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "network-interest"}); reply.Error == nil || reply.Error.Code != "unsupported" {
			t.Fatalf("renderer without network observation exposed a watch: %+v", reply)
		}
	}
	needEvent(t, states, Foreground)
	noEvent(t, noNetwork)
	now = now.Add(12 * time.Second)
	eventHello(runtime, "win32", false)
	needEvent(t, states, Background)
}
