package nativeui

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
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
	mu                  sync.Mutex
	closed              bool
	sources             map[string]*appEventSource
	lifecycle           latestEvent[LifecycleState]
	network             latestEvent[network.Result]
	battery             latestEvent[deviceinfo.Battery]
	locale              latestEvent[deviceinfo.Locale]
	thermal             latestEvent[deviceinfo.Thermal]
	viewport            latestEvent[Viewport]
	audioRoute          audioRouteStream
	audioInterruption   audioInterruptionStream
	motion              motionEvents
	geofences           eventQueue[location.GeofenceEvent]
	backgroundLocation  eventQueue[location.Fix]
	notificationReplies eventQueue[notifications.Reply]
	mediaControls       mediaControlEvents
	extensions          map[string]*eventQueue[ExtensionEvent]
}

func subscribeLatest[T comparable](events *AppEvents, stream *latestEvent[T], onChange func()) (<-chan T, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := stream.subscribe(events.closed)
	if onChange != nil {
		onChange()
	}
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		stream.cancel(ch)
		if onChange != nil {
			onChange()
		}
	}
}

func subscribeQueue[T any](events *AppEvents, stream *eventQueue[T], onChange func()) (<-chan T, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := stream.subscribe(events.closed)
	if onChange != nil {
		onChange()
	}
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		stream.cancel(ch)
		if onChange != nil {
			onChange()
		}
	}
}

func subscribeObservation[T comparable](events *AppEvents, stream *latestEvent[T]) (<-chan T, func()) {
	return subscribeLatest(events, stream, func() { events.updateDemand(nil) })
}

// SubscribeLifecycle returns the latest known state, if any, and subsequent
// changes. A slow reader receives the newest pending state. Cancel discards
// any pending state and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeLifecycle() (<-chan LifecycleState, func()) {
	return subscribeLatest(events, &events.lifecycle, nil)
}

// SubscribeNetwork receives the initial active network status and changes
// observed while a supporting native renderer is in the foreground. A slow
// reader receives the newest pending status. Supporting renderers take a
// fresh observation on resume. Cancel discards pending status and closes the
// channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeNetwork() (<-chan network.Result, func()) {
	return subscribeObservation(events, &events.network)
}

// SubscribeBattery receives the initial battery snapshot and distinct changes
// while a supporting native Android renderer is in the foreground. A slow
// reader receives the newest pending snapshot. Observation restarts with a
// fresh snapshot after backgrounding. Cancel discards pending snapshots and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeBattery() (<-chan deviceinfo.Battery, func()) {
	return subscribeObservation(events, &events.battery)
}

// SubscribeLocale receives the initial locale and time zone and distinct
// changes while a supporting native Android activity is visible. Observation
// restarts with a fresh snapshot after backgrounding. A slow reader receives
// the newest pending snapshot. Cancel discards pending snapshots and closes
// the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeLocale() (<-chan deviceinfo.Locale, func()) {
	return subscribeObservation(events, &events.locale)
}

// SubscribeThermal receives an initial thermal snapshot and distinct changes
// while a supporting native Android renderer is in the foreground. A slow
// reader receives the newest pending snapshot. Observation restarts with a
// fresh snapshot after backgrounding. Cancel discards pending snapshots and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeThermal() (<-chan deviceinfo.Thermal, func()) {
	return subscribeObservation(events, &events.thermal)
}

// SubscribeViewport receives the latest window size a renderer reported, if
// any, and later changes. Renderers with viewport/v1 report it on connect
// and when the window is resized or rotated; with several windows open the
// newest report wins. A slow reader receives the newest pending viewport.
// Cancel discards the pending viewport and closes the channel. Cancel is
// safe to call twice.
func (events *AppEvents) SubscribeViewport() (<-chan Viewport, func()) {
	return subscribeLatest(events, &events.viewport, nil)
}

// publishViewport records a normalized viewport. A nil AppEvents ignores it.
func (events *AppEvents) publishViewport(viewport Viewport) {
	if events == nil {
		return
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	if !events.closed {
		events.viewport.publish(viewport)
	}
}

// SubscribeNotificationReplies receives inline replies, including those that
// launch the app. Subscribe before connecting the renderer. A slow reader keeps
// the latest 64 replies. Cancel discards pending replies and closes the channel.
func (events *AppEvents) SubscribeNotificationReplies() (<-chan notifications.Reply, func()) {
	return subscribeQueue(events, &events.notificationReplies, nil)
}

// SubscribeGeofences receives validated entry and exit geofence transitions
// from a supporting native Android renderer, including buffered transitions
// drained while the app is in the foreground. Up to 64 events are buffered per
// subscriber; if a slow reader falls behind, the oldest buffered event is
// dropped. Cancel discards pending events and closes the channel. Cancel is
// safe to call twice.
func (events *AppEvents) SubscribeGeofences() (<-chan location.GeofenceEvent, func()) {
	return subscribeQueue(events, &events.geofences, func() { events.updateDemand(nil) })
}

// SubscribeBackgroundLocation receives validated background location fixes from
// a supporting native Android renderer, including buffered fixes drained after
// reconnecting. Up to 64 fixes are buffered per subscriber; if a slow reader
// falls behind, the oldest buffered fix is dropped. Cancel discards pending
// fixes and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeBackgroundLocation() (<-chan location.Fix, func()) {
	return subscribeQueue(events, &events.backgroundLocation, events.updateBackgroundLocationDemand)
}

func (events *AppEvents) updateBackgroundLocationDemand() {
	active := len(events.backgroundLocation.subscribers) > 0
	for _, source := range events.sources {
		source.backgroundLocation.update(active, false)
	}
}

// Close cancels all subscriptions and releases the attached native event
// sources. It is safe to call twice. A new startup uses a new AppEvents.
func (events *AppEvents) Close() {
	events.mu.Lock()
	defer events.mu.Unlock()
	events.closed = true
	events.lifecycle.close()
	events.network.close()
	events.battery.close()
	events.locale.close()
	events.thermal.close()
	events.viewport.close()
	for ch := range events.audioRoute.subscribers {
		events.audioRoute.cancel(ch)
	}
	for ch := range events.audioInterruption.subscribers {
		events.audioInterruption.cancel(ch)
	}
	events.geofences.close()
	events.backgroundLocation.close()
	events.notificationReplies.close()
	events.closeExtensions()
	events.mediaControls.close()
	events.motion.close()
	for _, source := range events.sources {
		source.close()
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

func (event *latestEvent[T]) close() {
	for ch := range event.subscribers {
		event.cancel(ch)
	}
}

func discardPending[T any](ch chan T) {
	select {
	case <-ch:
	default:
	}
}

func (event *latestEvent[T]) clearPending() {
	if !event.known {
		return
	}
	event.known = false
	for ch := range event.subscribers {
		discardPending(ch)
	}
}

const maxEventBuffer = 64

type eventQueue[T any] struct {
	subscribers map[chan T]struct{}
}

func (stream *eventQueue[T]) subscribe(closed bool) chan T {
	ch := make(chan T, maxEventBuffer)
	if closed {
		close(ch)
		return ch
	}
	if stream.subscribers == nil {
		stream.subscribers = make(map[chan T]struct{})
	}
	stream.subscribers[ch] = struct{}{}
	return ch
}

func (stream *eventQueue[T]) offer(event T) {
	for ch := range stream.subscribers {
		select {
		case ch <- event:
		default:
			discardPending(ch)
			select {
			case ch <- event:
			default:
			}
		}
	}
}

func (stream *eventQueue[T]) cancel(ch chan T) {
	if _, exists := stream.subscribers[ch]; !exists {
		return
	}
	delete(stream.subscribers, ch)
	for {
		select {
		case <-ch:
		default:
			close(ch)
			return
		}
	}
}

func (stream *eventQueue[T]) close() {
	for ch := range stream.subscribers {
		stream.cancel(ch)
	}
}

type appEventSource struct {
	lifecycle, requireBackgroundAudio, audioResumed bool
	phase                                           LifecycleState
	network, battery, locale, thermal               *appEventWatch
	audioRoute, audioInterruption                   *appEventWatch
	geofences, backgroundLocation, mediaControls    *appEventWatch
	motion                                          *motionSource
	publication                                     string
	mediaUpdate                                     *mediaControlsPending
}

type appEventWatch struct {
	watch   NetworkWatch
	changed chan struct{}
	waiting bool
}

func newAppEventWatch() *appEventWatch {
	return &appEventWatch{watch: NetworkWatch{Generation: 1}, changed: make(chan struct{})}
}

func (source *appEventSource) close() {
	for _, w := range []*appEventWatch{source.network, source.battery, source.locale, source.thermal, source.audioRoute, source.audioInterruption, source.geofences, source.backgroundLocation, source.mediaControls} {
		if w != nil {
			close(w.changed)
		}
	}
	if source.mediaUpdate != nil {
		source.mediaUpdate.result <- ServiceResult{Status: EffectCancelled, Message: "The media controls source is closed."}
	}
}

func (events *AppEvents) attach(id string, contract Contract) bool {
	if events == nil {
		return false
	}
	mobileLifecycle := contract.Capabilities[CapabilityLifecycle] == SupportAvailable && (contract.Renderer == "android" || contract.Renderer == "uikit")
	desktopMediaControls := (contract.Renderer == "win32" || contract.Renderer == "gpu") && contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable
	if !mobileLifecycle && !desktopMediaControls {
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
	source := &appEventSource{lifecycle: mobileLifecycle, requireBackgroundAudio: contract.Renderer == "android", motion: newMotionSource(contract)}
	if contract.Renderer == "android" {
		for _, spec := range []struct {
			cap  Capability
			op   string
			slot **appEventWatch
		}{
			{CapabilityNetwork, network.Observe, &source.network},
			{CapabilityDeviceInfo, deviceinfo.ObserveBattery, &source.battery},
			{CapabilityDeviceInfo, deviceinfo.ObserveLocale, &source.locale},
			{CapabilityDeviceInfo, deviceinfo.ObserveThermal, &source.thermal},
			{CapabilityAudio, audio.ObserveRoute, &source.audioRoute},
			{CapabilityAudio, audio.ObserveInterruptions, &source.audioInterruption},
			{CapabilityLocation, string(location.ObserveGeofences), &source.geofences},
			{CapabilityLocation, string(location.ObserveBackground), &source.backgroundLocation},
		} {
			if contract.OperationSupport(spec.cap, spec.op) == SupportAvailable {
				*spec.slot = newAppEventWatch()
			}
		}
		if source.backgroundLocation != nil && len(events.backgroundLocation.subscribers) > 0 {
			source.backgroundLocation.watch = NetworkWatch{Generation: 2, Active: true}
		}
	}
	if (contract.Renderer == "android" || contract.Renderer == "uikit" || desktopMediaControls) && contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable {
		source.mediaControls = newAppEventWatch()
		if len(events.mediaControls.subscribers) > 0 {
			source.mediaControls.watch = NetworkWatch{Generation: 2, Active: true}
		}
	}
	events.sources[id] = source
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
		source.close()
		events.motion.remove(source.motion)
		events.updateLifecycle()
		events.updateDemand(nil)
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

func (events *AppEvents) updateDemand(transition *appEventSource) {
	var obsNet, obsBat, obsTherm, obsLoc bool
	for _, source := range events.sources {
		visible, tr := source.phase == Foreground, source == transition
		obsNet = source.network.update(visible && len(events.network.subscribers) > 0, tr) || obsNet
		obsBat = source.battery.update(visible && len(events.battery.subscribers) > 0, tr) || obsBat
		obsTherm = source.thermal.update(visible && len(events.thermal.subscribers) > 0, tr) || obsTherm
		obsLoc = source.locale.update(visible && len(events.locale.subscribers) > 0, tr) || obsLoc
		source.geofences.update(visible && len(events.geofences.subscribers) > 0, tr)
	}
	if !obsNet {
		events.network.known = false
	}
	if !obsBat {
		events.battery.clearPending()
	}
	if !obsTherm {
		events.thermal.clearPending()
	}
	if !obsLoc {
		events.locale.clearPending()
	}
	events.updateAudioDemand(transition)
}

func (events *AppEvents) updateAudioDemand(transition *appEventSource) {
	var obsRoute, obsInt bool
	for _, source := range events.sources {
		resumed, tr := source.phase == Foreground && source.audioResumed, source == transition
		obsRoute = source.audioRoute.update(resumed && len(events.audioRoute.subscribers) > 0, tr) || obsRoute
		obsInt = source.audioInterruption.update(resumed && len(events.audioInterruption.subscribers) > 0, tr) || obsInt
	}
	if !obsRoute {
		events.audioRoute.clearPending()
	}
	if !obsInt {
		events.audioInterruption.clearPending()
	}
}

func (observation *appEventWatch) update(active, transition bool) bool {
	if observation == nil {
		return false
	}
	if transition || active != observation.watch.Active {
		observation.watch = NetworkWatch{Generation: observation.watch.Generation + 1, Active: active}
		close(observation.changed)
		observation.changed = make(chan struct{})
	}
	return active
}

func deliverWatchEvent(watch *appEventWatch, gen uint64, staleMsg, invalidMsg string, valid bool, deliver func()) *ActionError {
	if !watch.accepts(gen) {
		return commandFailure("stale", staleMsg)
	}
	if !valid {
		return commandFailure("invalid_request", invalidMsg)
	}
	deliver()
	return nil
}

func (events *AppEvents) handle(ctx context.Context, command Command, reply Reply) Reply {
	if events == nil {
		reply.Error = commandFailure("unsupported", "App events are unavailable.")
		return reply
	}
	switch command.Kind {
	case "network-interest", "battery-interest", "thermal-interest", "locale-interest",
		"audio-route-interest", "audio-interruption-interest", "geofence-interest", "background-location-interest":
		return events.interest(ctx, command, reply)
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	source := events.sources[command.Connection]
	if source == nil {
		reply.Error = commandFailure("expired", "This app event source is closed.")
		return reply
	}
	switch command.Kind {
	case "notification-reply":
		events.notificationReplies.offer(*command.NotificationReply)
	case "extension-event":
		wire := command.ExtensionEvent
		events.offerExtension(ExtensionEvent{Name: wire.Name, Payload: json.RawMessage(wire.Payload)})
	case "lifecycle":
		if !source.lifecycle {
			reply.Error = commandFailure("unsupported", "App lifecycle events are unavailable.")
			return reply
		}
		if command.Lifecycle != Foreground && command.Lifecycle != Background {
			reply.Error = commandFailure("invalid_request", "Invalid app lifecycle state.")
			return reply
		}
		if source.phase == command.Lifecycle {
			return reply
		}
		source.phase = command.Lifecycle
		if source.phase == Background {
			source.audioResumed = false
		}
		events.motion.updateDemand(source)
		events.updateLifecycle()
		events.updateDemand(source)
	case "audio-visibility":
		if source.audioRoute == nil && source.audioInterruption == nil {
			reply.Error = commandFailure("unsupported", "Audio observation is unavailable.")
			return reply
		}
		if command.Lifecycle != Foreground && command.Lifecycle != Background {
			reply.Error = commandFailure("invalid_request", "Invalid audio visibility state.")
			return reply
		}
		if resumed := source.phase == Foreground && command.Lifecycle == Foreground; resumed != source.audioResumed {
			source.audioResumed = resumed
			events.updateAudioDemand(source)
		}
	case "network-change":
		reply.Error = deliverWatchEvent(source.network, command.EventGeneration, "This network observation has ended.", "Invalid network status.",
			command.NetworkChange != nil && (network.Request{Operation: network.Status}).Accept(*command.NetworkChange) == nil,
			func() { events.network.publish(*command.NetworkChange) })
	case "battery-change":
		reply.Error = deliverWatchEvent(source.battery, command.EventGeneration, "This battery observation has ended.", "Invalid battery snapshot.",
			(deviceinfo.Request{Operation: deviceinfo.ReadBattery}).Accept(deviceinfo.Result{Battery: command.BatteryChange}) == nil,
			func() { events.battery.publish(*command.BatteryChange) })
	case "thermal-change":
		reply.Error = deliverWatchEvent(source.thermal, command.EventGeneration, "This thermal observation has ended.", "Invalid thermal snapshot.",
			(deviceinfo.Request{Operation: deviceinfo.ReadThermal}).Accept(deviceinfo.Result{Thermal: command.ThermalChange}) == nil,
			func() { events.thermal.publish(*command.ThermalChange) })
	case "locale-change":
		reply.Error = deliverWatchEvent(source.locale, command.EventGeneration, "This locale observation has ended.", "Invalid locale snapshot.",
			(deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: command.LocaleChange}) == nil,
			func() { events.locale.publish(*command.LocaleChange) })
	case "audio-route-change":
		reply.Error = deliverWatchEvent(source.audioRoute, command.EventGeneration, "This audio route observation has ended.", "Invalid audio route snapshot.",
			command.AudioRouteChange != nil && command.AudioRouteChange.Validate() == nil,
			func() { events.audioRoute.publish(*command.AudioRouteChange) })
	case "audio-interruption-change":
		reply.Error = deliverWatchEvent(source.audioInterruption, command.EventGeneration, "This audio interruption observation has ended.", "Invalid audio interruption.",
			command.AudioInterruptionChange != nil && command.AudioInterruptionChange.Validate() == nil,
			func() { events.audioInterruption.publish(*command.AudioInterruptionChange) })
	case "geofence-event":
		reply.Error = deliverWatchEvent(source.geofences, command.EventGeneration, "This geofence observation has ended.", "Invalid geofence event.",
			command.GeofenceEvent != nil && command.GeofenceEvent.Validate() == nil,
			func() { events.geofences.offer(*command.GeofenceEvent) })
	case "background-location-fix":
		reply.Error = deliverWatchEvent(source.backgroundLocation, command.EventGeneration, "This background location observation has ended.", "Invalid background location fix.",
			command.BackgroundLocationFix != nil && command.BackgroundLocationFix.Validate() == nil,
			func() { events.backgroundLocation.offer(*command.BackgroundLocationFix) })
	case "events-close":
		events.removeSource(command.Connection)
	}
	return reply
}

func (observation *appEventWatch) accepts(generation uint64) bool {
	return observation != nil && observation.watch.Active && generation == observation.watch.Generation
}

func (events *AppEvents) interest(ctx context.Context, command Command, reply Reply) Reply {
	events.mu.Lock()
	defer events.mu.Unlock()
	source := events.sources[command.Connection]
	if source == nil {
		reply.Error = commandFailure("expired", "This app event source is closed.")
		return reply
	}
	observation, name, unavailable := source.network, "network", "Network changes are unavailable."
	setReply := func(w NetworkWatch) { reply.NetworkWatch = &w }
	switch command.Kind {
	case "battery-interest":
		observation, name, unavailable, setReply = source.battery, "battery", "Battery changes are unavailable.", func(w NetworkWatch) { v := BatteryWatch(w); reply.BatteryWatch = &v }
	case "thermal-interest":
		observation, name, unavailable, setReply = source.thermal, "thermal", "Thermal changes are unavailable.", func(w NetworkWatch) { v := ThermalWatch(w); reply.ThermalWatch = &v }
	case "locale-interest":
		observation, name, unavailable, setReply = source.locale, "locale", "Locale changes are unavailable.", func(w NetworkWatch) { v := LocaleWatch(w); reply.LocaleWatch = &v }
	case "audio-route-interest":
		observation, name, unavailable, setReply = source.audioRoute, "audio route", "Audio route observation is unavailable.", func(w NetworkWatch) { v := AudioRouteWatch(w); reply.AudioRouteWatch = &v }
	case "audio-interruption-interest":
		observation, name, unavailable, setReply = source.audioInterruption, "audio interruption", "Audio interruption observation is unavailable.", func(w NetworkWatch) { v := AudioInterruptionWatch(w); reply.AudioInterruptionWatch = &v }
	case "geofence-interest":
		observation, name, unavailable, setReply = source.geofences, "geofence", "Geofence events are unavailable.", func(w NetworkWatch) { v := GeofenceWatch(w); reply.GeofenceWatch = &v }
	case "background-location-interest":
		observation, name, unavailable, setReply = source.backgroundLocation, "background location", "Background location events are unavailable.", func(w NetworkWatch) { v := BackgroundLocationWatch(w); reply.BackgroundLocationWatch = &v }
	}
	if observation == nil {
		reply.Error = commandFailure("unsupported", unavailable)
		return reply
	}
	if command.EventGeneration == observation.watch.Generation {
		if observation.waiting {
			reply.Error = commandFailure("pending", "A "+name+" interest request is already waiting.")
			return reply
		}
		observation.waiting = true
		changed := observation.changed
		events.mu.Unlock()
		wait, cancel := context.WithTimeout(ctx, WatchTimeout)
		select {
		case <-changed:
		case <-wait.Done():
		}
		cancel()
		events.mu.Lock()
		observation.waiting = false
		if events.sources[command.Connection] != source {
			reply.Error = commandFailure("expired", "This app event source is closed.")
			return reply
		}
	}
	setReply(observation.watch)
	return reply
}
