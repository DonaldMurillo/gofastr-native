package nativeui

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/motion"
)

func motionHello(t *testing.T, runtime *Runtime, sensors ...string) Reply {
	t.Helper()
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityLifecycle: SupportAvailable,
	}}
	if len(sensors) > 0 {
		hello.Capabilities[CapabilityMotion] = SupportAvailable
		hello.Operations = map[Capability][]string{CapabilityMotion: sensors}
	}
	reply := runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
	if reply.Error != nil || !reply.AppEvents {
		t.Fatalf("motion hello: %+v", reply)
	}
	return reply
}

func TestMotionEventsDiscoverSensorsIndependently(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sensors []string
	}{
		{name: "neither"},
		{name: "accelerometer", sensors: []string{motion.Accelerometer}},
		{name: "gyroscope", sensors: []string{motion.Gyroscope}},
		{name: "compass", sensors: []string{motion.Compass}},
		{name: "barometer", sensors: []string{motion.Barometer}},
		{name: "steps", sensors: []string{motion.Steps}},
		{name: "compass-and-barometer", sensors: []string{motion.Compass, motion.Barometer}},
		{name: "all-with-steps", sensors: []string{motion.Accelerometer, motion.Gyroscope, motion.Compass, motion.Barometer, motion.Steps}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := new(AppEvents)
			defer events.Close()
			runtime := eventRuntime(t, events, nil)
			hello := motionHello(t, runtime, tc.sensors...)
			want := func(op string) bool {
				for _, s := range tc.sensors {
					if s == op {
						return true
					}
				}
				return false
			}
			hasAccel := hello.Contract.OperationSupport(CapabilityMotion, motion.Accelerometer) == SupportAvailable
			hasGyro := hello.Contract.OperationSupport(CapabilityMotion, motion.Gyroscope) == SupportAvailable
			hasCompass := hello.Contract.OperationSupport(CapabilityMotion, motion.Compass) == SupportAvailable
			hasBaro := hello.Contract.OperationSupport(CapabilityMotion, motion.Barometer) == SupportAvailable
			hasSteps := hello.Contract.OperationSupport(CapabilityMotion, motion.Steps) == SupportAvailable
			if hasAccel != want(motion.Accelerometer) || hasGyro != want(motion.Gyroscope) ||
				hasCompass != want(motion.Compass) || hasBaro != want(motion.Barometer) || hasSteps != want(motion.Steps) {
				t.Fatalf("unexpected motion contract: %+v", hello.Contract)
			}
			send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
			send(Command{Kind: "lifecycle", Lifecycle: Foreground})
			a, _ := events.SubscribeAccelerometer()
			g, _ := events.SubscribeGyroscope()
			c, _ := events.SubscribeCompass()
			b, _ := events.SubscribeBarometer()
			s, _ := events.SubscribeSteps()
			interest := send(Command{Kind: "motion-interest"})
			watch := interest.MotionWatch
			if tc.name == "neither" {
				requireMotionError(t, interest, "unsupported")
				return
			}
			if interest.Error != nil || watch == nil ||
				(watch.Accelerometer > 0) != hasAccel || (watch.Gyroscope > 0) != hasGyro ||
				(watch.Compass > 0) != hasCompass || (watch.Barometer > 0) != hasBaro ||
				(watch.Steps > 0) != hasSteps {
				t.Fatalf("unexpected motion demand: %+v", watch)
			}
			activeLease := watch.Generation
			if !hasAccel {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: activeLease,
					Acceleration: &motion.Acceleration{TimestampNanos: 1}}), "unsupported")
			}
			if !hasGyro {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: activeLease,
					AngularVelocity: &motion.AngularVelocity{TimestampNanos: 1}}), "unsupported")
			}
			if !hasCompass {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: activeLease,
					Heading: &motion.Heading{Degrees: 90, TimestampNanos: 1}}), "unsupported")
			}
			if !hasBaro {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: activeLease,
					Pressure: &motion.Pressure{Hectopascals: 1013.25, TimestampNanos: 1}}), "unsupported")
			}
			if !hasSteps {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: activeLease,
					StepCount: &motion.StepCount{Steps: 1, TimestampNanos: 1}}), "unsupported")
			}
			noEvent(t, a)
			noEvent(t, g)
			noEvent(t, c)
			noEvent(t, b)
			noEvent(t, s)
		})
	}
}

func TestMotionEventsLegacyHelloAndNonAndroidRenderer(t *testing.T) {
	t.Run("legacy-hello-without-operations", func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityLifecycle: SupportAvailable, CapabilityMotion: SupportAvailable,
		}}
		reply := runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
		if reply.Error != nil || !reply.AppEvents {
			t.Fatalf("legacy motion hello: %+v", reply)
		}
		for _, op := range []string{motion.Accelerometer, motion.Gyroscope, motion.Compass, motion.Barometer, motion.Steps} {
			if reply.Contract.OperationSupport(CapabilityMotion, op) != SupportUnavailable {
				t.Fatalf("legacy hello advertised %s", op)
			}
		}
		requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{Kind: "motion-interest"}), "unsupported")
	})

	t.Run("unknown-motion-operation-rejected", func(t *testing.T) {
		hello := Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityLifecycle: SupportAvailable, CapabilityMotion: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityMotion: {motion.Accelerometer, "pedometer-bogus"}},
		}
		if _, err := Negotiate(hello); err == nil {
			t.Fatal("expected unknown motion/v1 operation to fail negotiation")
		}
	})

	t.Run("non-android-renderers-refuse-steps-and-motion", func(t *testing.T) {
		for _, renderer := range []string{"uikit", "webview", "appkit", "win32", "gtk", "gpu", "tui"} {
			t.Run(renderer, func(t *testing.T) {
				events := new(AppEvents)
				defer events.Close()
				runtime := eventRuntime(t, events, nil)
				hello := Hello{
					Minimum: 1, Maximum: 1, Renderer: renderer,
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
						CapabilityLifecycle: SupportAvailable, CapabilityMotion: SupportAvailable,
					},
					Operations: map[Capability][]string{CapabilityMotion: {motion.Compass, motion.Barometer, motion.Steps}},
				}
				reply := runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
				if reply.Error != nil {
					t.Fatalf("%s hello: %+v", renderer, reply)
				}
				if reply.Contract.Capabilities[CapabilityMotion] != SupportUnavailable {
					t.Fatalf("%s retained motion/v1 capability: %+v", renderer, reply.Contract)
				}
				if reply.Contract.OperationSupport(CapabilityMotion, motion.Steps) != SupportUnavailable {
					t.Fatalf("%s advertised steps operation: %+v", renderer, reply.Contract)
				}
				if err := reply.Contract.Check([]Requirement{{Capability: CapabilityMotion}}); err == nil {
					t.Fatalf("%s satisfied CapabilityMotion requirement", renderer)
				}
				wantErr := "unsupported"
				if !reply.AppEvents {
					wantErr = "expired"
				}
				requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{Kind: "motion-interest"}), wantErr)
				requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{
					Kind: "motion-sample", EventGeneration: 1, StepCount: &motion.StepCount{Steps: 1, TimestampNanos: 1},
				}), wantErr)
			})
		}
	})

	t.Run("android-without-app-events", func(t *testing.T) {
		runtime := eventRuntime(t, nil, nil)
		hello := Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityLifecycle: SupportAvailable, CapabilityMotion: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityMotion: {motion.Steps}},
		}
		reply := runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
		if reply.Error != nil || reply.AppEvents {
			t.Fatalf("android without events hello: %+v", reply)
		}
		if reply.Contract.OperationSupport(CapabilityMotion, motion.Steps) != SupportUnavailable {
			t.Fatalf("android without AppEvents advertised steps: %+v", reply.Contract)
		}
		requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{Kind: "motion-interest"}), "unsupported")
	})
}

func TestMotionEventsStepsDeliveryValidationAndTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := motionHello(t, runtime, motion.Accelerometer, motion.Steps)
		if err := hello.Contract.Check([]Requirement{{Capability: CapabilityMotion}}); err != nil {
			t.Fatalf("android with steps failed CapabilityMotion requirement: %v", err)
		}
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		foreground := Command{Kind: "lifecycle", Lifecycle: Foreground}
		send(foreground)
		interest := Command{Kind: "motion-interest"}
		initial := requireMotionWatch(t, send(interest))
		if initial.Steps != 0 || initial.Accelerometer != 0 {
			t.Fatalf("discovery alone started motion observation: %+v", initial)
		}

		wait := func(cursor uint64) <-chan Reply {
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: "motion-interest", EventGeneration: cursor}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}

		pending := wait(initial.Generation)
		s, stopSteps := events.SubscribeSteps()
		stepsOnly := requireMotionWatch(t, needInterestReply(t, pending, "steps subscription"))
		if stepsOnly.Steps == 0 || stepsOnly.Accelerometer != 0 || stepsOnly.Gyroscope != 0 || stepsOnly.Compass != 0 || stepsOnly.Barometer != 0 {
			t.Fatalf("expected steps demand only: %+v", stepsOnly)
		}

		pending = wait(stepsOnly.Generation)
		a, stopAccel := events.SubscribeAccelerometer()
		both := requireMotionWatch(t, needInterestReply(t, pending, "accelerometer subscription alongside steps"))
		if both.Steps != stepsOnly.Steps || both.Accelerometer == 0 {
			t.Fatalf("accelerometer demand altered steps lease: %+v", both)
		}

		// Baseline 0 and monotonic increasing samples via struct and JSON wire decoding.
		sample := motion.StepCount{Steps: 0, TimestampNanos: 9_007_199_254_740_993}
		cmd := Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &sample}
		requireMotionError(t, send(cmd), "")
		needEvent(t, s, sample)
		noEvent(t, a)

		// Equal step count with newer timestamp is valid; slow reader receives newest sample.
		sample.TimestampNanos++
		requireMotionError(t, send(cmd), "")
		sample.TimestampNanos++
		sample.Steps = 12
		requireMotionError(t, sendMotionJSON(t, runtime, hello.Connection, cmd), "")
		needEvent(t, s, sample)

		// Out-of-order / duplicate timestamp rejected as stale.
		requireMotionError(t, send(cmd), "stale")

		// Decreasing step count within the same lease is rejected as invalid_request.
		decreasing := motion.StepCount{Steps: 11, TimestampNanos: sample.TimestampNanos + 1}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &decreasing}), "invalid_request")

		// Invalid bounds rejected cleanly.
		nextTS := sample.TimestampNanos + 2
		for _, bad := range []motion.StepCount{
			{Steps: -1, TimestampNanos: nextTS},
			{Steps: motion.MaxSteps + 1, TimestampNanos: nextTS},
			{Steps: 12, TimestampNanos: 0},
			{Steps: 12, TimestampNanos: -5},
		} {
			requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &bad}), "invalid_request")
		}

		// Unknown wire fields on stepCount rejected by HandleJSON.
		badWire := `{"version":1,"kind":"motion-sample","connection":"` + hello.Connection + `","eventGeneration":` +
			strconv.FormatUint(both.Steps, 10) + `,"stepCount":{"steps":15,"timestampNanos":` + strconv.FormatUint(uint64(nextTS), 10) + `,"extra":1}}`
		if _, err := runtime.CommandJSON(context.Background(), badWire); err == nil {
			t.Fatal("expected unknown field in stepCount JSON to be rejected")
		}

		// Multiple samples in one command rejected.
		accel := motion.Acceleration{X: 0, Y: 0, Z: 9.81, TimestampNanos: nextTS}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &sample, Acceleration: &accel}), "invalid_request")
		noEvent(t, s)

		// MaxSteps is accepted.
		maxSample := motion.StepCount{Steps: motion.MaxSteps, TimestampNanos: nextTS}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &maxSample}), "")
		needEvent(t, s, maxSample)

		// Unsubscribing steps releases its lease while leaving accelerometer intact.
		pending = wait(both.Generation)
		maxSample.TimestampNanos++
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &maxSample}), "")
		stopSteps()
		stopSteps()
		closedEvents(t, s)
		accelOnly := requireMotionWatch(t, needInterestReply(t, pending, "last steps unsubscribe"))
		if accelOnly.Steps != 0 || accelOnly.Accelerometer != both.Accelerometer {
			t.Fatalf("last steps unsubscribe altered accelerometer demand: %+v", accelOnly)
		}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Steps, StepCount: &maxSample}), "stale")

		// Re-subscribing steps issues a fresh lease and resets step baseline to 0.
		pending = wait(accelOnly.Generation)
		s2, stopSteps2 := events.SubscribeSteps()
		fresh := requireMotionWatch(t, needInterestReply(t, pending, "second steps subscription"))
		if fresh.Steps == 0 || fresh.Steps == both.Steps || fresh.Accelerometer != accelOnly.Accelerometer {
			t.Fatalf("expected fresh steps lease alongside accelerometer: %+v", fresh)
		}
		freshSample := motion.StepCount{Steps: 0, TimestampNanos: maxSample.TimestampNanos + 1}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: fresh.Steps, StepCount: &freshSample}), "")
		needEvent(t, s2, freshSample)

		// Backgrounding clears lease and discards pending samples; resuming issues fresh lease.
		freshSample.TimestampNanos++
		freshSample.Steps = 4
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: fresh.Steps, StepCount: &freshSample}), "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		noEvent(t, s2)
		bgWatch := requireMotionWatch(t, send(interest))
		if bgWatch.Steps != 0 || bgWatch.Accelerometer != 0 {
			t.Fatalf("background kept active motion leases: %+v", bgWatch)
		}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: fresh.Steps, StepCount: &freshSample}), "stale")

		send(foreground)
		resumed := requireMotionWatch(t, send(interest))
		if resumed.Steps == 0 || resumed.Steps == fresh.Steps {
			t.Fatalf("resume failed to issue fresh steps lease: %+v", resumed)
		}
		resumedSample := motion.StepCount{Steps: 0, TimestampNanos: freshSample.TimestampNanos + 1}
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: resumed.Steps, StepCount: &resumedSample}), "")
		needEvent(t, s2, resumedSample)

		// Connection loss (events-close) expires waiting polls and discards pending samples.
		resumedSample.TimestampNanos++
		resumedSample.Steps = 2
		pending = wait(resumed.Generation)
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: resumed.Steps, StepCount: &resumedSample}), "")
		requireMotionError(t, send(Command{Kind: "events-close"}), "")
		needExpiredInterest(t, pending)
		noEvent(t, s2)
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: resumed.Steps, StepCount: &resumedSample}), "expired")

		// events.Close closes remaining subscriptions.
		events.Close()
		closedEvents(t, s2)
		closedEvents(t, a)
		stopSteps2()
		stopAccel()
	})
}

func TestMotionEventsCompassAndBarometerDeliveryValidationAndTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := motionHello(t, runtime, motion.Accelerometer, motion.Gyroscope, motion.Compass, motion.Barometer)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		foreground := Command{Kind: "lifecycle", Lifecycle: Foreground}
		send(foreground)
		interest := Command{Kind: "motion-interest"}
		initial := requireMotionWatch(t, send(interest))
		if initial.Compass != 0 || initial.Barometer != 0 || initial.Accelerometer != 0 || initial.Gyroscope != 0 {
			t.Fatalf("discovery alone started motion observation: %+v", initial)
		}

		wait := func(cursor uint64) <-chan Reply {
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: "motion-interest", EventGeneration: cursor}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}

		pending := wait(initial.Generation)
		c, stopCompass := events.SubscribeCompass()
		compassOnly := requireMotionWatch(t, needInterestReply(t, pending, "compass subscription"))
		if compassOnly.Compass == 0 || compassOnly.Barometer != 0 || compassOnly.Accelerometer != 0 || compassOnly.Gyroscope != 0 {
			t.Fatalf("expected compass demand only: %+v", compassOnly)
		}

		pending = wait(compassOnly.Generation)
		b, stopBaro := events.SubscribeBarometer()
		both := requireMotionWatch(t, needInterestReply(t, pending, "barometer subscription"))
		if both.Compass != compassOnly.Compass || both.Barometer == 0 || both.Accelerometer != 0 || both.Gyroscope != 0 {
			t.Fatalf("barometer demand altered compass lease: %+v", both)
		}

		heading := motion.Heading{Degrees: math.Copysign(0, -1), TimestampNanos: 9_007_199_254_740_993}
		pressure := motion.Pressure{Hectopascals: 1013.25, TimestampNanos: heading.TimestampNanos}
		cSample := Command{Kind: "motion-sample", EventGeneration: both.Compass, Heading: &heading}
		bSample := Command{Kind: "motion-sample", EventGeneration: both.Barometer, Pressure: &pressure}

		requireMotionError(t, send(cSample), "")
		gotZero := <-c
		if gotZero.Degrees != 0 || math.Signbit(gotZero.Degrees) || gotZero.TimestampNanos != heading.TimestampNanos {
			t.Fatalf("expected normalized +0.0 heading, got %+v (signbit=%v)", gotZero, math.Signbit(gotZero.Degrees))
		}
		noEvent(t, b)

		// Slow reader receives newest sample via JSON round-trip.
		heading.TimestampNanos++
		heading.Degrees = 180.25
		requireMotionError(t, send(cSample), "")
		heading.TimestampNanos++
		heading.Degrees = 270.5
		requireMotionError(t, sendMotionJSON(t, runtime, hello.Connection, cSample), "")
		requireMotionError(t, sendMotionJSON(t, runtime, hello.Connection, bSample), "")
		needEvent(t, c, heading)
		needEvent(t, b, pressure)

		// Out-of-order / duplicate timestamps rejected as stale.
		requireMotionError(t, send(cSample), "stale")
		requireMotionError(t, send(bSample), "stale")

		// Invalid compass values rejected cleanly.
		nextTS := heading.TimestampNanos + 1
		for _, bad := range []motion.Heading{
			{Degrees: math.NaN(), TimestampNanos: nextTS},
			{Degrees: math.Inf(1), TimestampNanos: nextTS},
			{Degrees: math.Inf(-1), TimestampNanos: nextTS},
			{Degrees: -0.01, TimestampNanos: nextTS},
			{Degrees: 360, TimestampNanos: nextTS},
			{Degrees: 365, TimestampNanos: nextTS},
			{Degrees: 45, TimestampNanos: 0},
			{Degrees: 45, TimestampNanos: -1},
		} {
			requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Compass, Heading: &bad}), "invalid_request")
		}

		// Invalid barometer values rejected cleanly.
		for _, bad := range []motion.Pressure{
			{Hectopascals: math.NaN(), TimestampNanos: nextTS},
			{Hectopascals: math.Inf(1), TimestampNanos: nextTS},
			{Hectopascals: math.Inf(-1), TimestampNanos: nextTS},
			{Hectopascals: 0, TimestampNanos: nextTS},
			{Hectopascals: -1013.25, TimestampNanos: nextTS},
			{Hectopascals: 1013.25, TimestampNanos: 0},
			{Hectopascals: 1013.25, TimestampNanos: -5},
		} {
			requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Barometer, Pressure: &bad}), "invalid_request")
		}

		// Zero or multiple samples in one command rejected.
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Compass}), "invalid_request")
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Compass, Heading: &heading, Pressure: &pressure}), "invalid_request")
		noEvent(t, c)
		noEvent(t, b)

		// Unsubscribing compass leaves barometer intact and discards pending compass samples.
		pending = wait(both.Generation)
		heading.TimestampNanos = nextTS
		heading.Degrees = 12.5
		requireMotionError(t, send(cSample), "")
		stopCompass()
		stopCompass()
		closedEvents(t, c)
		baroOnly := requireMotionWatch(t, needInterestReply(t, pending, "last compass unsubscribe"))
		if baroOnly.Compass != 0 || baroOnly.Barometer != both.Barometer {
			t.Fatalf("last compass unsubscribe altered barometer demand: %+v", baroOnly)
		}
		requireMotionError(t, send(cSample), "stale")

		// Re-subscribing compass keeps both sensors active through background, owner loss, and Close.
		pending = wait(baroOnly.Generation)
		c2, stopCompass2 := events.SubscribeCompass()
		bothAgain := requireMotionWatch(t, needInterestReply(t, pending, "second compass subscription"))
		if bothAgain.Compass == 0 || bothAgain.Compass == both.Compass || bothAgain.Barometer != baroOnly.Barometer {
			t.Fatalf("expected fresh compass lease alongside barometer: %+v", bothAgain)
		}
		cSample.EventGeneration = bothAgain.Compass
		heading.TimestampNanos++
		heading.Degrees = 45.25
		pressure.TimestampNanos++
		pressure.Hectopascals = 1005.5
		requireMotionError(t, send(cSample), "")
		requireMotionError(t, send(bSample), "")

		// Backgrounding clears both leases and discards pending samples on both streams.
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		noEvent(t, c2)
		noEvent(t, b)
		bgWatch := requireMotionWatch(t, send(interest))
		if bgWatch.Compass != 0 || bgWatch.Barometer != 0 {
			t.Fatalf("background kept active motion leases: %+v", bgWatch)
		}
		requireMotionError(t, send(cSample), "stale")
		requireMotionError(t, send(bSample), "stale")

		// Resuming issues fresh leases for both compass and barometer.
		send(foreground)
		resumed := requireMotionWatch(t, send(interest))
		if resumed.Compass == 0 || resumed.Compass == bothAgain.Compass || resumed.Barometer == 0 || resumed.Barometer == baroOnly.Barometer {
			t.Fatalf("resume failed to issue fresh compass and barometer leases: %+v", resumed)
		}
		requireMotionError(t, send(cSample), "stale")
		requireMotionError(t, send(bSample), "stale")
		cSample.EventGeneration = resumed.Compass
		bSample.EventGeneration = resumed.Barometer
		heading.TimestampNanos++
		pressure.TimestampNanos++
		requireMotionError(t, send(cSample), "")
		requireMotionError(t, send(bSample), "")
		needEvent(t, c2, heading)
		needEvent(t, b, pressure)

		// Connection loss (events-close) expires waiting polls and discards pending samples on both streams.
		heading.TimestampNanos++
		heading.Degrees = 90.0
		pressure.TimestampNanos++
		pressure.Hectopascals = 1008.75
		pending = wait(resumed.Generation)
		requireMotionError(t, send(cSample), "")
		requireMotionError(t, send(bSample), "")
		requireMotionError(t, send(Command{Kind: "events-close"}), "")
		needExpiredInterest(t, pending)
		noEvent(t, c2)
		noEvent(t, b)
		requireMotionError(t, send(cSample), "expired")
		requireMotionError(t, send(bSample), "expired")

		// events.Close closes remaining compass and barometer subscriptions and expires waiting polls.
		newOwner := motionHello(t, runtime, motion.Compass, motion.Barometer)
		send = func(command Command) Reply { return sendAppEvent(runtime, newOwner.Connection, command) }
		send(foreground)
		reconnected := requireMotionWatch(t, send(interest))
		if reconnected.Compass == 0 || reconnected.Barometer == 0 {
			t.Fatalf("new owner failed to acquire compass and barometer leases: %+v", reconnected)
		}
		pending = wait(reconnected.Generation)
		events.Close()
		needExpiredInterest(t, pending)
		closedEvents(t, c2)
		closedEvents(t, b)
		stopCompass2()
		stopBaro()
	})
}

func TestMotionEventsDemandDeliveryAndOwnerLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := motionHello(t, runtime, motion.Accelerometer, motion.Gyroscope)
		send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
		foreground := Command{Kind: "lifecycle", Lifecycle: Foreground}
		send(foreground)
		interest := Command{Kind: "motion-interest"}
		initial := requireMotionWatch(t, send(interest))
		if initial.Accelerometer != 0 || initial.Gyroscope != 0 {
			t.Fatalf("discovery alone started motion observation: %+v", initial)
		}
		wait := func(cursor uint64) <-chan Reply {
			done := make(chan Reply, 1)
			go func() { done <- send(Command{Kind: "motion-interest", EventGeneration: cursor}) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		pending := wait(initial.Generation)
		requireMotionError(t, send(Command{Kind: "motion-interest", EventGeneration: initial.Generation}), "pending")
		a, stopAccel := events.SubscribeAccelerometer()
		first := requireMotionWatch(t, needInterestReply(t, pending, "accelerometer subscription"))
		if first.Accelerometer == 0 || first.Gyroscope != 0 {
			t.Fatalf("expected accelerometer demand only: %+v", first)
		}
		pending = wait(first.Generation)
		g, stopGyro := events.SubscribeGyroscope()
		both := requireMotionWatch(t, needInterestReply(t, pending, "gyroscope subscription"))
		if both.Accelerometer != first.Accelerometer || both.Gyroscope == 0 {
			t.Fatalf("gyroscope demand replaced the accelerometer lease: %+v", both)
		}

		accel := motion.Acceleration{X: -1.25, Y: 2, Z: 9.8, TimestampNanos: 9_007_199_254_740_993}
		gyro := motion.AngularVelocity{X: 0.25, Y: 1, Z: -0.5, TimestampNanos: accel.TimestampNanos}
		aSample := Command{Kind: "motion-sample", EventGeneration: both.Accelerometer, Acceleration: &accel}
		gSample := Command{Kind: "motion-sample", EventGeneration: both.Gyroscope, AngularVelocity: &gyro}
		requireMotionError(t, send(aSample), "")
		noEvent(t, g)
		accel.TimestampNanos++
		accel.X = 3
		requireMotionError(t, sendMotionJSON(t, runtime, hello.Connection, aSample), "")
		requireMotionError(t, send(gSample), "")
		needEvent(t, a, accel)
		needEvent(t, g, gyro)
		requireMotionError(t, send(aSample), "stale")
		requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: both.Accelerometer,
			Acceleration: &motion.Acceleration{X: math.NaN(), TimestampNanos: accel.TimestampNanos + 1}}), "invalid_request")
		requireMotionError(t, send(Command{Kind: "motion-sample", Acceleration: &accel, AngularVelocity: &gyro}), "invalid_request")
		noEvent(t, a)
		second, stopSecond := events.SubscribeAccelerometer()
		noEvent(t, second)
		stopSecond()
		closedEvents(t, second)
		if current := requireMotionWatch(t, send(interest)); current != both {
			t.Fatalf("non-last unsubscribe changed demand: %+v", current)
		}

		pending = wait(both.Generation)
		accel.TimestampNanos++
		requireMotionError(t, send(aSample), "")
		stopAccel()
		stopAccel()
		closedEvents(t, a)
		gyroOnly := requireMotionWatch(t, needInterestReply(t, pending, "last accelerometer unsubscribe"))
		if gyroOnly.Accelerometer != 0 || gyroOnly.Gyroscope != both.Gyroscope {
			t.Fatalf("last accelerometer unsubscribe altered gyroscope demand: %+v", gyroOnly)
		}
		requireMotionError(t, send(aSample), "stale")

		gyro.TimestampNanos++
		requireMotionError(t, send(gSample), "")
		send(Command{Kind: "lifecycle", Lifecycle: Background})
		noEvent(t, g)
		requireMotionError(t, send(gSample), "stale")
		send(foreground)
		resumed := requireMotionWatch(t, send(interest))
		if resumed.Gyroscope == 0 || resumed.Gyroscope == gyroOnly.Gyroscope || resumed.Accelerometer != 0 {
			t.Fatalf("resume failed to issue a fresh gyroscope lease: %+v", resumed)
		}
		requireMotionError(t, send(gSample), "stale")
		gSample.EventGeneration = resumed.Gyroscope
		pending = wait(resumed.Generation)
		requireMotionError(t, send(gSample), "")
		requireMotionError(t, send(Command{Kind: "events-close"}), "")
		needExpiredInterest(t, pending)
		noEvent(t, g)
		requireMotionError(t, send(gSample), "expired")
		newOwner := motionHello(t, runtime, motion.Gyroscope)
		send = func(command Command) Reply { return sendAppEvent(runtime, newOwner.Connection, command) }
		send(foreground)
		pending = wait(requireMotionWatch(t, send(interest)).Generation)
		events.Close()
		needExpiredInterest(t, pending)
		closedEvents(t, g)
		stopGyro()
	})
}

func requireMotionWatch(t *testing.T, reply Reply) MotionWatch {
	t.Helper()
	if reply.Error != nil || reply.MotionWatch == nil {
		t.Fatalf("missing motion watch: %+v", reply)
	}
	return *reply.MotionWatch
}

func requireMotionError(t *testing.T, reply Reply, want string) {
	t.Helper()
	got := ""
	if reply.Error != nil {
		got = reply.Error.Code
	}
	if got != want {
		t.Fatalf("motion command error = %q, want %q (%+v)", got, want, reply.Error)
	}
}

func sendMotionJSON(t *testing.T, runtime *Runtime, connection string, command Command) Reply {
	t.Helper()
	command.Version, command.Connection = 1, connection
	request, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	response, err := runtime.CommandJSON(context.Background(), string(request))
	if err != nil {
		t.Fatal(err)
	}
	var reply Reply
	if err := json.Unmarshal([]byte(response), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}
