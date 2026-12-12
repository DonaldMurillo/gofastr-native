package nativeui

import (
	"context"
	"encoding/json"
	"math"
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
		{name: "compass-and-barometer", sensors: []string{motion.Compass, motion.Barometer}},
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
			if hasAccel != want(motion.Accelerometer) || hasGyro != want(motion.Gyroscope) ||
				hasCompass != want(motion.Compass) || hasBaro != want(motion.Barometer) {
				t.Fatalf("unexpected motion contract: %+v", hello.Contract)
			}
			send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
			send(Command{Kind: "lifecycle", Lifecycle: Foreground})
			a, _ := events.SubscribeAccelerometer()
			g, _ := events.SubscribeGyroscope()
			c, _ := events.SubscribeCompass()
			b, _ := events.SubscribeBarometer()
			interest := send(Command{Kind: "motion-interest"})
			watch := interest.MotionWatch
			if tc.name == "neither" {
				requireMotionError(t, interest, "unsupported")
				return
			}
			if interest.Error != nil || watch == nil ||
				(watch.Accelerometer > 0) != hasAccel || (watch.Gyroscope > 0) != hasGyro ||
				(watch.Compass > 0) != hasCompass || (watch.Barometer > 0) != hasBaro {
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
			noEvent(t, a)
			noEvent(t, g)
			noEvent(t, c)
			noEvent(t, b)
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
		for _, op := range []string{motion.Accelerometer, motion.Gyroscope, motion.Compass, motion.Barometer} {
			if reply.Contract.OperationSupport(CapabilityMotion, op) != SupportUnavailable {
				t.Fatalf("legacy hello advertised %s", op)
			}
		}
		requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{Kind: "motion-interest"}), "unsupported")
	})

	t.Run("non-android-renderer", func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityLifecycle: SupportAvailable, CapabilityMotion: SupportAvailable,
			},
			Operations: map[Capability][]string{CapabilityMotion: {motion.Compass, motion.Barometer}},
		}
		reply := runtime.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &hello})
		if reply.Error != nil || !reply.AppEvents {
			t.Fatalf("uikit hello: %+v", reply)
		}
		requireMotionError(t, sendAppEvent(runtime, reply.Connection, Command{Kind: "motion-interest"}), "unsupported")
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
