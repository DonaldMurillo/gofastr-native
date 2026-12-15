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

func subscribeObservation[T comparable](events *AppEvents, stream *latestEvent[T]) (<-chan T, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := stream.subscribe(events.closed)
	events.updateDemand(nil)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		stream.cancel(ch)
		events.updateDemand(nil)
	}
}

// SubscribeThermal receives an initial thermal snapshot and distinct changes
// while a supporting native Android renderer is in the foreground. A slow
// reader receives the newest pending snapshot. Observation restarts with a
// fresh snapshot after backgrounding. Cancel discards pending snapshots and
// closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeThermal() (<-chan deviceinfo.Thermal, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.thermal.subscribe(events.closed)
	events.updateDemand(nil)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.thermal.cancel(ch)
		events.updateDemand(nil)
	}
}

// SubscribeViewport receives the latest window size a renderer reported, if
// any, and later changes. Renderers with viewport/v1 report it on connect
// and when the window is resized or rotated; with several windows open the
// newest report wins. A slow reader receives the newest pending viewport.
// Cancel discards the pending viewport and closes the channel. Cancel is
// safe to call twice.
func (events *AppEvents) SubscribeViewport() (<-chan Viewport, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.viewport.subscribe(events.closed)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.viewport.cancel(ch)
	}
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
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.notificationReplies.subscribe(events.closed)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.notificationReplies.cancel(ch)
	}
}

// SubscribeGeofences receives validated entry and exit geofence transitions
// from a supporting native Android renderer, including buffered transitions
// drained while the app is in the foreground. Up to 64 events are buffered per
// subscriber; if a slow reader falls behind, the oldest buffered event is
// dropped. Cancel discards pending events and closes the channel. Cancel is
// safe to call twice.
func (events *AppEvents) SubscribeGeofences() (<-chan location.GeofenceEvent, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.geofences.subscribe(events.closed)
	events.updateDemand(nil)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.geofences.cancel(ch)
		events.updateDemand(nil)
	}
}

// SubscribeBackgroundLocation receives validated background location fixes from
// a supporting native Android renderer, including buffered fixes drained after
// reconnecting. Up to 64 fixes are buffered per subscriber; if a slow reader
// falls behind, the oldest buffered fix is dropped. Cancel discards pending
// fixes and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeBackgroundLocation() (<-chan location.Fix, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.backgroundLocation.subscribe(events.closed)
	events.updateBackgroundLocationDemand()
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.backgroundLocation.cancel(ch)
		events.updateBackgroundLocationDemand()
	}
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
	for ch := range events.lifecycle.subscribers {
		events.lifecycle.cancel(ch)
	}
	for ch := range events.network.subscribers {
		events.network.cancel(ch)
	}
	for ch := range events.battery.subscribers {
		events.battery.cancel(ch)
	}
	for ch := range events.locale.subscribers {
		events.locale.cancel(ch)
	}
	for ch := range events.thermal.subscribers {
		events.thermal.cancel(ch)
	}
	for ch := range events.viewport.subscribers {
		events.viewport.cancel(ch)
	}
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
			select {
			case <-ch:
			default:
			}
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
	lifecycle              bool
	requireBackgroundAudio bool
	phase                  LifecycleState
	audioResumed           bool
	network                *appEventWatch
	battery                *appEventWatch
	locale                 *appEventWatch
	thermal                *appEventWatch
	audioRoute             *appEventWatch
	audioInterruption      *appEventWatch
	motion                 *motionSource
	geofences              *appEventWatch
	backgroundLocation     *appEventWatch
	mediaControls          *appEventWatch
	publication            string
	mediaUpdate            *mediaControlsPending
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
	if source.network != nil {
		close(source.network.changed)
	}
	if source.battery != nil {
		close(source.battery.changed)
	}
	if source.locale != nil {
		close(source.locale.changed)
	}
	if source.thermal != nil {
		close(source.thermal.changed)
	}
	if source.audioRoute != nil {
		close(source.audioRoute.changed)
	}
	if source.audioInterruption != nil {
		close(source.audioInterruption.changed)
	}
	if source.geofences != nil {
		close(source.geofences.changed)
	}
	if source.backgroundLocation != nil {
		close(source.backgroundLocation.changed)
	}
	if source.mediaControls != nil {
		close(source.mediaControls.changed)
	}
	if source.mediaUpdate != nil {
		source.mediaUpdate.result <- ServiceResult{Status: EffectCancelled, Message: "The media controls source is closed."}
	}
}

func (events *AppEvents) attach(id string, contract Contract) bool {
	if events == nil {
		return false
	}
	mobileLifecycle := contract.Capabilities[CapabilityLifecycle] == SupportAvailable &&
		(contract.Renderer == "android" || contract.Renderer == "uikit")
	desktopMediaControls := (contract.Renderer == "win32" || contract.Renderer == "gpu") &&
		contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable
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
	source := &appEventSource{
		lifecycle:              mobileLifecycle,
		requireBackgroundAudio: contract.Renderer == "android",
		motion:                 newMotionSource(contract),
	}
	if contract.Renderer == "android" {
		if contract.OperationSupport(CapabilityNetwork, network.Observe) == SupportAvailable {
			source.network = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveBattery) == SupportAvailable {
			source.battery = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveLocale) == SupportAvailable {
			source.locale = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveThermal) == SupportAvailable {
			source.thermal = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityAudio, audio.ObserveRoute) == SupportAvailable {
			source.audioRoute = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityAudio, audio.ObserveInterruptions) == SupportAvailable {
			source.audioInterruption = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityLocation, string(location.ObserveGeofences)) == SupportAvailable {
			source.geofences = newAppEventWatch()
		}
		if contract.OperationSupport(CapabilityLocation, string(location.ObserveBackground)) == SupportAvailable {
			source.backgroundLocation = newAppEventWatch()
			if len(events.backgroundLocation.subscribers) > 0 {
				source.backgroundLocation.watch = NetworkWatch{Generation: 2, Active: true}
			}
		}
	}
	if (contract.Renderer == "android" || desktopMediaControls) &&
		contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable {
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
	var observingNetwork, observingBattery, observingThermal, observingLocale bool
	for _, source := range events.sources {
		visible := source.phase == Foreground
		observingNetwork = source.network.update(visible && len(events.network.subscribers) > 0, source == transition) || observingNetwork
		observingBattery = source.battery.update(visible && len(events.battery.subscribers) > 0, source == transition) || observingBattery
		observingThermal = source.thermal.update(visible && len(events.thermal.subscribers) > 0, source == transition) || observingThermal
		observingLocale = source.locale.update(visible && len(events.locale.subscribers) > 0, source == transition) || observingLocale
		source.geofences.update(visible && len(events.geofences.subscribers) > 0, source == transition)
	}
	if !observingNetwork {
		events.network.known = false
	}
	if !observingBattery {
		events.battery.clearPending()
	}
	if !observingThermal {
		events.thermal.clearPending()
	}
	if !observingLocale {
		events.locale.clearPending()
	}
	events.updateAudioDemand(transition)
}

func (events *AppEvents) updateAudioDemand(transition *appEventSource) {
	var observingAudioRoute, observingAudioInterruption bool
	for _, source := range events.sources {
		resumed := source.phase == Foreground && source.audioResumed
		observingAudioRoute = source.audioRoute.update(resumed && len(events.audioRoute.subscribers) > 0, source == transition) || observingAudioRoute
		observingAudioInterruption = source.audioInterruption.update(resumed && len(events.audioInterruption.subscribers) > 0, source == transition) || observingAudioInterruption
	}
	if !observingAudioRoute {
		events.audioRoute.clearPending()
	}
	if !observingAudioInterruption {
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
		resumed := source.phase == Foreground && command.Lifecycle == Foreground
		if resumed != source.audioResumed {
			source.audioResumed = resumed
			events.updateAudioDemand(source)
		}
	case "network-change":
		if !source.network.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This network observation has ended.")
			return reply
		}
		request := network.Request{Operation: network.Status}
		if command.NetworkChange == nil || request.Accept(*command.NetworkChange) != nil {
			reply.Error = commandFailure("invalid_request", "Invalid network status.")
			return reply
		}
		events.network.publish(*command.NetworkChange)
	case "battery-change":
		if !source.battery.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This battery observation has ended.")
			return reply
		}
		request := deviceinfo.Request{Operation: deviceinfo.ReadBattery}
		if request.Accept(deviceinfo.Result{Battery: command.BatteryChange}) != nil {
			reply.Error = commandFailure("invalid_request", "Invalid battery snapshot.")
			return reply
		}
		events.battery.publish(*command.BatteryChange)
	case "thermal-change":
		if !source.thermal.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This thermal observation has ended.")
			return reply
		}
		request := deviceinfo.Request{Operation: deviceinfo.ReadThermal}
		if request.Accept(deviceinfo.Result{Thermal: command.ThermalChange}) != nil {
			reply.Error = commandFailure("invalid_request", "Invalid thermal snapshot.")
			return reply
		}
		events.thermal.publish(*command.ThermalChange)
	case "locale-change":
		if !source.locale.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This locale observation has ended.")
			return reply
		}
		request := deviceinfo.Request{Operation: deviceinfo.ReadLocale}
		if request.Accept(deviceinfo.Result{Locale: command.LocaleChange}) != nil {
			reply.Error = commandFailure("invalid_request", "Invalid locale snapshot.")
			return reply
		}
		events.locale.publish(*command.LocaleChange)
	case "audio-route-change":
		if !source.audioRoute.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This audio route observation has ended.")
			return reply
		}
		if command.AudioRouteChange == nil || command.AudioRouteChange.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid audio route snapshot.")
			return reply
		}
		events.audioRoute.publish(*command.AudioRouteChange)
	case "audio-interruption-change":
		if !source.audioInterruption.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This audio interruption observation has ended.")
			return reply
		}
		if command.AudioInterruptionChange == nil || command.AudioInterruptionChange.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid audio interruption.")
			return reply
		}
		events.audioInterruption.publish(*command.AudioInterruptionChange)
	case "geofence-event":
		if !source.geofences.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This geofence observation has ended.")
			return reply
		}
		if command.GeofenceEvent == nil || command.GeofenceEvent.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid geofence event.")
			return reply
		}
		events.geofences.offer(*command.GeofenceEvent)
	case "background-location-fix":
		if !source.backgroundLocation.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This background location observation has ended.")
			return reply
		}
		if command.BackgroundLocationFix == nil || command.BackgroundLocationFix.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid background location fix.")
			return reply
		}
		events.backgroundLocation.offer(*command.BackgroundLocationFix)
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
	switch command.Kind {
	case "battery-interest":
		observation, name, unavailable = source.battery, "battery", "Battery changes are unavailable."
	case "thermal-interest":
		observation, name, unavailable = source.thermal, "thermal", "Thermal changes are unavailable."
	case "locale-interest":
		observation, name, unavailable = source.locale, "locale", "Locale changes are unavailable."
	case "audio-route-interest":
		observation, name, unavailable = source.audioRoute, "audio route", "Audio route observation is unavailable."
	case "audio-interruption-interest":
		observation, name, unavailable = source.audioInterruption, "audio interruption", "Audio interruption observation is unavailable."
	case "geofence-interest":
		observation, name, unavailable = source.geofences, "geofence", "Geofence events are unavailable."
	case "background-location-interest":
		observation, name, unavailable = source.backgroundLocation, "background location", "Background location events are unavailable."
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
	switch command.Kind {
	case "battery-interest":
		watch := BatteryWatch(observation.watch)
		reply.BatteryWatch = &watch
	case "thermal-interest":
		watch := ThermalWatch(observation.watch)
		reply.ThermalWatch = &watch
	case "locale-interest":
		watch := LocaleWatch(observation.watch)
		reply.LocaleWatch = &watch
	case "audio-route-interest":
		watch := AudioRouteWatch(observation.watch)
		reply.AudioRouteWatch = &watch
	case "audio-interruption-interest":
		watch := AudioInterruptionWatch(observation.watch)
		reply.AudioInterruptionWatch = &watch
	case "geofence-interest":
		watch := GeofenceWatch(observation.watch)
		reply.GeofenceWatch = &watch
	case "background-location-interest":
		watch := BackgroundLocationWatch(observation.watch)
		reply.BackgroundLocationWatch = &watch
	default:
		watch := observation.watch
		reply.NetworkWatch = &watch
	}
	return reply
}
