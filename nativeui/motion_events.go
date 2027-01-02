package nativeui

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/motion"
)

// SubscribeAccelerometer receives acceleration samples while a supporting
// native Android activity or iOS UIKit window is active in the foreground. A slow
// reader receives the newest pending sample. Cancel discards pending samples and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeAccelerometer() (<-chan motion.Acceleration, func()) {
	return subscribeMotion(events, &events.motion.acceleration)
}

// SubscribeGyroscope receives angular velocity samples while a supporting
// native Android activity or iOS UIKit window is active in the foreground. A slow
// reader receives the newest pending sample. Cancel discards pending samples and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeGyroscope() (<-chan motion.AngularVelocity, func()) {
	return subscribeMotion(events, &events.motion.angularVelocity)
}

// SubscribeCompass receives magnetic heading samples while a supporting
// native Android activity or iOS UIKit window is active in the foreground. A slow
// reader receives the newest pending sample. Cancel discards pending samples and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeCompass() (<-chan motion.Heading, func()) {
	return subscribeMotion(events, &events.motion.heading)
}

// SubscribeBarometer receives atmospheric pressure samples while a supporting
// native Android activity or iOS UIKit window is active in the foreground. A slow
// reader receives the newest pending sample. Cancel discards pending samples and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeBarometer() (<-chan motion.Pressure, func()) {
	return subscribeMotion(events, &events.motion.pressure)
}

// SubscribeSteps receives monotonic non-negative foreground step counts observed
// during the active lease while a supporting native Android activity or iOS UIKit
// window is active in the foreground. A slow reader receives the newest pending
// sample. Cancel discards pending samples and closes the channel. Cancel is safe
// to call twice.
func (events *AppEvents) SubscribeSteps() (<-chan motion.StepCount, func()) {
	return subscribeMotion(events, &events.motion.steps)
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
	heading         latestEvent[motion.Heading]
	pressure        latestEvent[motion.Pressure]
	steps           latestEvent[motion.StepCount]
}

func (events *motionEvents) close() {
	for ch := range events.acceleration.subscribers {
		events.acceleration.cancel(ch)
	}
	for ch := range events.angularVelocity.subscribers {
		events.angularVelocity.cancel(ch)
	}
	for ch := range events.heading.subscribers {
		events.heading.cancel(ch)
	}
	for ch := range events.pressure.subscribers {
		events.pressure.cancel(ch)
	}
	for ch := range events.steps.subscribers {
		events.steps.cancel(ch)
	}
}

type motionSource struct {
	accelerometer motionSensor
	gyroscope     motionSensor
	compass       motionSensor
	barometer     motionSensor
	steps         motionSensor
	generation    uint64
	changed       chan struct{}
	waiting       bool
}

type motionSensor struct {
	available bool
	lease     uint64
	last      int64
	lastSteps int64
	hasSteps  bool
}

func newMotionSource(contract Contract) *motionSource {
	if contract.Renderer != "android" && contract.Renderer != "uikit" {
		return nil
	}
	accelerometer := contract.OperationSupport(CapabilityMotion, motion.Accelerometer) == SupportAvailable
	gyroscope := contract.OperationSupport(CapabilityMotion, motion.Gyroscope) == SupportAvailable
	compass := contract.OperationSupport(CapabilityMotion, motion.Compass) == SupportAvailable
	barometer := contract.OperationSupport(CapabilityMotion, motion.Barometer) == SupportAvailable
	steps := contract.OperationSupport(CapabilityMotion, motion.Steps) == SupportAvailable
	if !accelerometer && !gyroscope && !compass && !barometer && !steps {
		return nil
	}
	return &motionSource{
		accelerometer: motionSensor{available: accelerometer},
		gyroscope:     motionSensor{available: gyroscope},
		compass:       motionSensor{available: compass},
		barometer:     motionSensor{available: barometer},
		steps:         motionSensor{available: steps},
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
	c := m.compass.update(foreground && len(events.heading.subscribers) > 0, next)
	b := m.barometer.update(foreground && len(events.pressure.subscribers) > 0, next)
	s := m.steps.update(foreground && len(events.steps.subscribers) > 0, next)
	events.discard(
		a && m.accelerometer.lease == 0,
		g && m.gyroscope.lease == 0,
		c && m.compass.lease == 0,
		b && m.barometer.lease == 0,
		s && m.steps.lease == 0,
	)
	if a || g || c || b || s {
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
	sensor.lease, sensor.last, sensor.lastSteps, sensor.hasSteps = 0, 0, 0, false
	if wanted {
		sensor.lease = next
	}
	return true
}

func (events *motionEvents) remove(source *motionSource) {
	if source != nil {
		close(source.changed)
		events.discard(
			source.accelerometer.lease != 0,
			source.gyroscope.lease != 0,
			source.compass.lease != 0,
			source.barometer.lease != 0,
			source.steps.lease != 0,
		)
	}
}

func (events *motionEvents) discard(acceleration, angularVelocity, heading, pressure, steps bool) {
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
	if heading {
		for ch := range events.heading.subscribers {
			discardPending(ch)
		}
	}
	if pressure {
		for ch := range events.pressure.subscribers {
			discardPending(ch)
		}
	}
	if steps {
		for ch := range events.steps.subscribers {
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
		Generation:    m.generation,
		Accelerometer: m.accelerometer.lease,
		Gyroscope:     m.gyroscope.lease,
		Compass:       m.compass.lease,
		Barometer:     m.barometer.lease,
		Steps:         m.steps.lease,
	}
	return reply
}

func (events *motionEvents) publish(source *motionSource, command Command) *ActionError {
	count := 0
	for _, present := range []bool{
		command.Acceleration != nil,
		command.AngularVelocity != nil,
		command.Heading != nil,
		command.Pressure != nil,
		command.StepCount != nil,
	} {
		if present {
			count++
		}
	}
	if count != 1 {
		return commandFailure("invalid_request", "Expected one motion sensor sample.")
	}
	switch {
	case command.Acceleration != nil:
		sample := *command.Acceleration
		if err := source.accelerometer.accept(command.EventGeneration, sample.TimestampNanos, sample.Validate() == nil); err != nil {
			return err
		}
		events.acceleration.offer(sample)
	case command.AngularVelocity != nil:
		sample := *command.AngularVelocity
		if err := source.gyroscope.accept(command.EventGeneration, sample.TimestampNanos, sample.Validate() == nil); err != nil {
			return err
		}
		events.angularVelocity.offer(sample)
	case command.Heading != nil:
		sample := *command.Heading
		if err := source.compass.accept(command.EventGeneration, sample.TimestampNanos, sample.Validate() == nil); err != nil {
			return err
		}
		if sample.Degrees == 0 {
			sample.Degrees = 0
		}
		events.heading.offer(sample)
	case command.Pressure != nil:
		sample := *command.Pressure
		if err := source.barometer.accept(command.EventGeneration, sample.TimestampNanos, sample.Validate() == nil); err != nil {
			return err
		}
		events.pressure.offer(sample)
	case command.StepCount != nil:
		sample := *command.StepCount
		if err := source.steps.acceptSteps(command.EventGeneration, sample); err != nil {
			return err
		}
		events.steps.offer(sample)
	}
	return nil
}

func (sensor *motionSensor) acceptSteps(lease uint64, sample motion.StepCount) *ActionError {
	if !sensor.available {
		return commandFailure("unsupported", "This motion sensor is unavailable.")
	}
	if sensor.lease == 0 || lease != sensor.lease {
		return commandFailure("stale", "This motion observation has ended.")
	}
	if sample.Validate() != nil {
		return commandFailure("invalid_request", "Invalid motion sample.")
	}
	if sample.TimestampNanos <= sensor.last {
		return commandFailure("stale", "This motion sample is out of order.")
	}
	if sensor.hasSteps && sample.Steps < sensor.lastSteps {
		return commandFailure("invalid_request", "Step count must not decrease within a subscription.")
	}
	sensor.last = sample.TimestampNanos
	sensor.lastSteps = sample.Steps
	sensor.hasSteps = true
	return nil
}

func (sensor *motionSensor) accept(lease uint64, timestamp int64, valid bool) *ActionError {
	if !sensor.available {
		return commandFailure("unsupported", "This motion sensor is unavailable.")
	}
	if sensor.lease == 0 || lease != sensor.lease {
		return commandFailure("stale", "This motion observation has ended.")
	}
	if !valid {
		return commandFailure("invalid_request", "Invalid motion sample.")
	}
	if timestamp <= sensor.last {
		return commandFailure("stale", "This motion sample is out of order.")
	}
	sensor.last = timestamp
	return nil
}
