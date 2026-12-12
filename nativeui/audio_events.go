package nativeui

import "github.com/DonaldMurillo/gofastr-native/device/audio"

const audioInterruptionBuffer = 8

// SubscribeAudioRoute receives the initial selected media route and distinct
// changes while a supporting native Android activity is resumed. A slow
// reader receives the newest pending snapshot. Observation
// restarts with a fresh snapshot after pausing or backgrounding. Cancel
// discards pending snapshots and closes the channel. Cancel is safe to call
// twice.
func (events *AppEvents) SubscribeAudioRoute() (<-chan audio.Route, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.audioRoute.subscribe(events.closed)
	events.updateAudioDemand(nil)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.audioRoute.cancel(ch)
		events.updateAudioDemand(nil)
	}
}

// SubscribeAudioInterruptions requests foreground media audio focus on a
// supporting native Android renderer and reports focus interruption transitions
// while subscribed and resumed. On Android, requesting AUDIOFOCUS_GAIN stops
// other apps' media playback; subscribe only while this app is actively playing
// audio and cancel as soon as playback stops. The subscriber handles playback
// changes on duck and unduck. Cancel discards pending events,
// abandons audio focus, and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeAudioInterruptions() (<-chan audio.Interruption, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.audioInterruption.subscribe(events.closed)
	events.updateAudioDemand(nil)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.audioInterruption.cancel(ch)
		events.updateAudioDemand(nil)
	}
}

type audioRouteStream struct {
	subscribers map[chan audio.Route]struct{}
	current     audio.Route
	known       bool
}

func (stream *audioRouteStream) subscribe(closed bool) chan audio.Route {
	ch := make(chan audio.Route, 1)
	if closed {
		close(ch)
		return ch
	}
	if stream.subscribers == nil {
		stream.subscribers = make(map[chan audio.Route]struct{})
	}
	stream.subscribers[ch] = struct{}{}
	if stream.known {
		ch <- stream.current.Clone()
	}
	return ch
}

func (stream *audioRouteStream) publish(value audio.Route) {
	if stream.known && stream.current.Equal(value) {
		return
	}
	stream.current, stream.known = value.Clone(), true
	for ch := range stream.subscribers {
		discardPending(ch)
		ch <- stream.current.Clone()
	}
}

func (stream *audioRouteStream) cancel(ch chan audio.Route) {
	if _, exists := stream.subscribers[ch]; !exists {
		return
	}
	delete(stream.subscribers, ch)
	discardPending(ch)
	close(ch)
}

func (stream *audioRouteStream) clearPending() {
	if !stream.known {
		return
	}
	stream.known = false
	stream.current = audio.Route{}
	for ch := range stream.subscribers {
		discardPending(ch)
	}
}

type audioInterruptionStream struct {
	subscribers map[chan audio.Interruption]struct{}
}

func (stream *audioInterruptionStream) subscribe(closed bool) chan audio.Interruption {
	ch := make(chan audio.Interruption, audioInterruptionBuffer)
	if closed {
		close(ch)
		return ch
	}
	if stream.subscribers == nil {
		stream.subscribers = make(map[chan audio.Interruption]struct{})
	}
	stream.subscribers[ch] = struct{}{}
	return ch
}

func (stream *audioInterruptionStream) publish(value audio.Interruption) {
	for ch := range stream.subscribers {
		select {
		case ch <- value:
		default:
			discardPending(ch)
			ch <- value
		}
	}
}

func (stream *audioInterruptionStream) cancel(ch chan audio.Interruption) {
	if _, exists := stream.subscribers[ch]; !exists {
		return
	}
	delete(stream.subscribers, ch)
	drainChannel(ch)
	close(ch)
}

func (stream *audioInterruptionStream) clearPending() {
	for ch := range stream.subscribers {
		drainChannel(ch)
	}
}

func drainChannel[T any](ch chan T) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
