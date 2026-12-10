package nativeui

import (
	"context"
	"math"

	"github.com/DonaldMurillo/gofastr-native/device/motion"
)

// SubscribeAccelerometer receives acceleration samples while a supporting
// native Android activity is resumed and focused. A slow reader receives
// the newest pending sample. Cancel discards pending samples and closes the channel.
// Cancel is safe to call twice.
func (events *AppEvents) SubscribeAccelerometer() (<-chan motion.Acceleration, func()) {
	return subscribeMotion(events, &events.motion.acceleration)
}

// SubscribeGyroscope receives angular velocity samples while a supporting
// native Android activity is resumed and focused. A slow reader receives
// the newest pending sample. Cancel discards pending samples and closes the channel.
// Cancel is safe to call twice.
func (events *AppEvents) SubscribeGyroscope() (<-chan motion.AngularVelocity, func()) {
	return subscribeMotion(events, &events.motion.angularVelocity)
}

func subscribeMotion[T comparable](events *AppEvents, stream *latestEvent[T]) (<-chan T, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := stream.subscribe(events.closed)
	events.updateMotionDemand()
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		stream.cancel(ch)
		events.updateMotionDemand()
	}
}

func (events *AppEvents) updateMotionDemand() {
	for _, source := range events.sources {
		events.motion.updateDemand(source)
	}
}

type motionEvents struct {
	acceleration    latestEvent[motion.Acceleration]
	angularVelocity latestEvent[motion.AngularVelocity]
}

func (events *motionEvents) close() {
	for ch := range events.acceleration.subscribers {
		events.acceleration.cancel(ch)
	}
	for ch := range events.angularVelocity.subscribers {
		events.angularVelocity.cancel(ch)
	}
}

type motionSource struct {
	accelerometer motionSensor
	gyroscope     motionSensor
	generation    uint64
	changed       chan struct{}
	waiting       bool
}

type motionSensor struct {
	available bool
	lease     uint64
	last      int64
}

func newMotionSource(contract Contract) *motionSource {
	if contract.Renderer != "android" {
		return nil
	}
	accelerometer := contract.OperationSupport(CapabilityMotion, motion.Accelerometer) == SupportAvailable
	gyroscope := contract.OperationSupport(CapabilityMotion, motion.Gyroscope) == SupportAvailable
	if !accelerometer && !gyroscope {
		return nil
	}
	return &motionSource{
		accelerometer: motionSensor{available: accelerometer},
		gyroscope:     motionSensor{available: gyroscope},
		generation:    1,
		changed:       make(chan struct{}),
	}
}

func (events *motionEvents) updateDemand(source *appEventSource) {
	m := source.motion
	if m == nil {
		return
	}
	foreground := source.phase == Foreground
	next := m.generation + 1
	a := m.accelerometer.update(foreground && len(events.acceleration.subscribers) > 0, next)
	g := m.gyroscope.update(foreground && len(events.angularVelocity.subscribers) > 0, next)
	events.discard(a && m.accelerometer.lease == 0, g && m.gyroscope.lease == 0)
	if a || g {
		m.generation = next
		close(m.changed)
		m.changed = make(chan struct{})
	}
}

func (sensor *motionSensor) update(wanted bool, next uint64) bool {
	wanted = wanted && sensor.available
	if wanted == (sensor.lease != 0) {
		return false
	}
	sensor.lease, sensor.last = 0, 0
	if wanted {
		sensor.lease = next
	}
	return true
}

func (events *motionEvents) remove(source *motionSource) {
	if source != nil {
		close(source.changed)
		events.discard(source.accelerometer.lease != 0, source.gyroscope.lease != 0)
	}
}

func (events *motionEvents) discard(acceleration, angularVelocity bool) {
	if acceleration {
		for ch := range events.acceleration.subscribers {
			discardPending(ch)
		}
	}
	if angularVelocity {
		for ch := range events.angularVelocity.subscribers {
			discardPending(ch)
		}
	}
}

func (events *AppEvents) handleMotion(ctx context.Context, command Command, reply Reply) Reply {
	if events == nil {
		reply.Error = commandFailure("unsupported", "App events are unavailable.")
		return reply
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	source := events.sources[command.Connection]
	if source == nil {
		reply.Error = commandFailure("expired", "This app event source is closed.")
		return reply
	}
	m := source.motion
	if m == nil {
		reply.Error = commandFailure("unsupported", "Motion observations are unavailable.")
		return reply
	}
	if command.Kind == "motion-sample" {
		reply.Error = events.motion.publish(m, command)
		return reply
	}
	if command.EventGeneration == m.generation {
		if m.waiting {
			reply.Error = commandFailure("pending", "A motion interest request is already waiting.")
			return reply
		}
		m.waiting = true
		changed := m.changed
		events.mu.Unlock()
		wait, cancel := context.WithTimeout(ctx, WatchTimeout)
		select {
		case <-changed:
		case <-wait.Done():
		}
		cancel()
		events.mu.Lock()
		m.waiting = false
		if events.sources[command.Connection] != source {
			reply.Error = commandFailure("expired", "This app event source is closed.")
			return reply
		}
	}
	reply.MotionWatch = &MotionWatch{
		Generation: m.generation, Accelerometer: m.accelerometer.lease, Gyroscope: m.gyroscope.lease,
	}
	return reply
}

func (events *motionEvents) publish(source *motionSource, command Command) *ActionError {
	switch {
	case command.Acceleration != nil && command.AngularVelocity == nil:
		sample := *command.Acceleration
		if err := source.accelerometer.accept(command.EventGeneration, sample.TimestampNanos, sample.X, sample.Y, sample.Z); err != nil {
			return err
		}
		events.acceleration.offer(sample)
	case command.AngularVelocity != nil && command.Acceleration == nil:
		sample := *command.AngularVelocity
		if err := source.gyroscope.accept(command.EventGeneration, sample.TimestampNanos, sample.X, sample.Y, sample.Z); err != nil {
			return err
		}
		events.angularVelocity.offer(sample)
	default:
		return commandFailure("invalid_request", "Expected one motion sensor sample.")
	}
	return nil
}

func (sensor *motionSensor) accept(lease uint64, timestamp int64, x, y, z float64) *ActionError {
	if !sensor.available {
		return commandFailure("unsupported", "This motion sensor is unavailable.")
	}
	if sensor.lease == 0 || lease != sensor.lease {
		return commandFailure("stale", "This motion observation has ended.")
	}
	if timestamp <= 0 || !finiteMotionValue(x) || !finiteMotionValue(y) || !finiteMotionValue(z) {
		return commandFailure("invalid_request", "Invalid motion sample.")
	}
	if timestamp <= sensor.last {
		return commandFailure("stale", "This motion sample is out of order.")
	}
	sensor.last = timestamp
	return nil
}

func finiteMotionValue(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
