package nativeui

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/network"
)

// LifecycleState describes whether any connected native renderer is active.
type LifecycleState string

const (
	Foreground LifecycleState = "foreground"
	Background LifecycleState = "background"
)

// AppEvents owns optional native event subscriptions for one app startup.
// Pass its address in RuntimeOptions.Events and call Close from the binding's
// Stop. The zero value is ready to use.
type AppEvents struct {
	mu        sync.Mutex
	closed    bool
	sources   map[string]*appEventSource
	lifecycle latestEvent[LifecycleState]
	network   latestEvent[network.Result]
	motion    motionEvents
}

// SubscribeLifecycle returns the latest known state, if any, and subsequent
// changes. A slow reader receives the newest pending state. Cancel discards
// any pending state and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeLifecycle() (<-chan LifecycleState, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.lifecycle.subscribe(events.closed)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.lifecycle.cancel(ch)
	}
}

// SubscribeNetwork receives the initial active network status and changes
// observed while a supporting native renderer is in the foreground. A slow
// reader receives the newest pending status. Supporting renderers take a
// fresh observation on resume. Cancel discards pending status and closes the
// channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeNetwork() (<-chan network.Result, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.network.subscribe(events.closed)
	events.updateNetworkDemand()
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.network.cancel(ch)
		events.updateNetworkDemand()
	}
}

// Close cancels all subscriptions and releases the attached native event
// sources. It is safe to call twice. A new startup uses a new AppEvents.
func (events *AppEvents) Close() {
	events.mu.Lock()
	defer events.mu.Unlock()
	events.closed = true
	for ch := range events.lifecycle.subscribers {
		events.lifecycle.cancel(ch)
	}
	for ch := range events.network.subscribers {
		events.network.cancel(ch)
	}
	events.motion.close()
	for _, source := range events.sources {
		close(source.changed)
		events.motion.remove(source.motion)
	}
	clear(events.sources)
}

type latestEvent[T comparable] struct {
	subscribers map[chan T]struct{}
	current     T
	known       bool
}

func (event *latestEvent[T]) subscribe(closed bool) chan T {
	ch := make(chan T, 1)
	if closed {
		close(ch)
		return ch
	}
	if event.subscribers == nil {
		event.subscribers = make(map[chan T]struct{})
	}
	event.subscribers[ch] = struct{}{}
	if event.known {
		ch <- event.current
	}
	return ch
}

func (event *latestEvent[T]) publish(value T) {
	if event.known && event.current == value {
		return
	}
	event.current, event.known = value, true
	event.offer(value)
}

func (event *latestEvent[T]) offer(value T) {
	for ch := range event.subscribers {
		discardPending(ch)
		ch <- value
	}
}

func (event *latestEvent[T]) cancel(ch chan T) {
	if _, exists := event.subscribers[ch]; !exists {
		return
	}
	delete(event.subscribers, ch)
	discardPending(ch)
	close(ch)
}

func discardPending[T any](ch chan T) {
	select {
	case <-ch:
	default:
	}
}

type appEventSource struct {
	phase   LifecycleState
	network bool
	watch   NetworkWatch
	changed chan struct{}
	waiting bool
	motion  *motionSource
}

func (events *AppEvents) attach(id string, contract Contract) bool {
	if events == nil || contract.Capabilities[CapabilityLifecycle] != SupportAvailable ||
		(contract.Renderer != "android" && contract.Renderer != "uikit") {
		return false
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	if events.closed {
		return false
	}
	if events.sources == nil {
		events.sources = make(map[string]*appEventSource)
	}
	events.sources[id] = &appEventSource{
		network: contract.Renderer == "android" && contract.OperationSupport(CapabilityNetwork, network.Observe) == SupportAvailable,
		watch:   NetworkWatch{Generation: 1},
		changed: make(chan struct{}),
		motion:  newMotionSource(contract),
	}
	return true
}

func (events *AppEvents) detach(id string) {
	if events != nil {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.removeSource(id)
	}
}

func (events *AppEvents) removeSource(id string) {
	if source := events.sources[id]; source != nil {
		delete(events.sources, id)
		close(source.changed)
		events.motion.remove(source.motion)
		events.updateLifecycle()
		events.updateNetworkDemand()
	}
}

func (events *AppEvents) updateLifecycle() {
	known := events.lifecycle.known
	for _, source := range events.sources {
		if source.phase == Foreground {
			events.lifecycle.publish(Foreground)
			return
		}
		known = known || source.phase == Background
	}
	if known {
		events.lifecycle.publish(Background)
	}
}

func (events *AppEvents) updateNetworkDemand() {
	observing := false
	for _, source := range events.sources {
		active := events.wantsNetwork(source)
		if active != source.watch.Active {
			source.advance(active)
		}
		observing = observing || active
	}
	if !observing {
		events.network.known = false
	}
}

func (events *AppEvents) wantsNetwork(source *appEventSource) bool {
	return source.network && source.phase == Foreground && len(events.network.subscribers) > 0
}

func (source *appEventSource) advance(active bool) {
	source.watch = NetworkWatch{Generation: source.watch.Generation + 1, Active: active}
	close(source.changed)
	source.changed = make(chan struct{})
}

func (events *AppEvents) handle(ctx context.Context, command Command, reply Reply) Reply {
	if events == nil {
		reply.Error = commandFailure("unsupported", "App events are unavailable.")
		return reply
	}
	if command.Kind == "network-interest" {
		return events.networkInterest(ctx, command, reply)
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	source := events.sources[command.Connection]
	if source == nil {
		reply.Error = commandFailure("expired", "This app event source is closed.")
		return reply
	}
	switch command.Kind {
	case "lifecycle":
		if command.Lifecycle != Foreground && command.Lifecycle != Background {
			reply.Error = commandFailure("invalid_request", "Invalid app lifecycle state.")
			return reply
		}
		if source.phase == command.Lifecycle {
			return reply
		}
		source.phase = command.Lifecycle
		events.motion.updateDemand(source)
		if source.network {
			source.advance(events.wantsNetwork(source))
		}
		events.updateLifecycle()
		events.updateNetworkDemand()
	case "network-change":
		if !source.watch.Active || command.EventGeneration != source.watch.Generation {
			reply.Error = commandFailure("stale", "This network observation has ended.")
			return reply
		}
		request := network.Request{Operation: network.Status}
		if command.NetworkChange == nil || request.Accept(*command.NetworkChange) != nil {
			reply.Error = commandFailure("invalid_request", "Invalid network status.")
			return reply
		}
		events.network.publish(*command.NetworkChange)
	case "events-close":
		events.removeSource(command.Connection)
	}
	return reply
}

func (events *AppEvents) networkInterest(ctx context.Context, command Command, reply Reply) Reply {
	events.mu.Lock()
	source := events.sources[command.Connection]
	switch {
	case source == nil:
		reply.Error = commandFailure("expired", "This app event source is closed.")
	case !source.network:
		reply.Error = commandFailure("unsupported", "Network changes are unavailable.")
	case command.EventGeneration != source.watch.Generation:
		watch := source.watch
		reply.NetworkWatch = &watch
	case source.waiting:
		reply.Error = commandFailure("pending", "A network interest request is already waiting.")
	default:
		source.waiting = true
		changed := source.changed
		events.mu.Unlock()
		wait, cancel := context.WithTimeout(ctx, WatchTimeout)
		select {
		case <-changed:
		case <-wait.Done():
		}
		cancel()
		events.mu.Lock()
		source.waiting = false
		if events.sources[command.Connection] != source {
			reply.Error = commandFailure("expired", "This app event source is closed.")
		} else {
			watch := source.watch
			reply.NetworkWatch = &watch
		}
	}
	events.mu.Unlock()
	return reply
}
