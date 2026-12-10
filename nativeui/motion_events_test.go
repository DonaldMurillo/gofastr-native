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
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := new(AppEvents)
			defer events.Close()
			runtime := eventRuntime(t, events, nil)
			hello := motionHello(t, runtime, tc.sensors...)
			hasAccel := hello.Contract.OperationSupport(CapabilityMotion, motion.Accelerometer) == SupportAvailable
			hasGyro := hello.Contract.OperationSupport(CapabilityMotion, motion.Gyroscope) == SupportAvailable
			if hasAccel != (tc.name == "accelerometer") || hasGyro != (tc.name == "gyroscope") {
				t.Fatalf("unexpected motion contract: %+v", hello.Contract)
			}
			send := func(command Command) Reply { return sendAppEvent(runtime, hello.Connection, command) }
			send(Command{Kind: "lifecycle", Lifecycle: Foreground})
			a, _ := events.SubscribeAccelerometer()
			g, _ := events.SubscribeGyroscope()
			interest := send(Command{Kind: "motion-interest"})
			watch := interest.MotionWatch
			if tc.name == "neither" {
				requireMotionError(t, interest, "unsupported")
				return
			}
			if interest.Error != nil || watch == nil || (watch.Accelerometer > 0) != hasAccel || (watch.Gyroscope > 0) != hasGyro {
				t.Fatalf("unexpected motion demand: %+v", watch)
			}
			if !hasAccel {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: watch.Gyroscope,
					Acceleration: &motion.Acceleration{TimestampNanos: 1}}), "unsupported")
			}
			if !hasGyro {
				requireMotionError(t, send(Command{Kind: "motion-sample", EventGeneration: watch.Accelerometer,
					AngularVelocity: &motion.AngularVelocity{TimestampNanos: 1}}), "unsupported")
			}
			noEvent(t, a)
			noEvent(t, g)
		})
	}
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
