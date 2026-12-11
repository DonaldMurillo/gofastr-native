package nativeui

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
)

const mediaControlsChannelCapacity = 16

// SubscribeMediaControls receives bounded remote transport commands from
// lock-screen, media notification, or headset controls while a supporting
// native Android renderer is connected (including in the background when
// background audio is active). A slow reader drops the oldest queued command.
// Cancel drains pending commands and closes the channel. Cancel is safe to call twice.
func (events *AppEvents) SubscribeMediaControls() (<-chan mediacontrols.ControlEvent, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	ch := events.mediaControls.subscribe(events.closed)
	events.updateMediaControlsDemand()
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		events.mediaControls.cancel(ch)
		events.updateMediaControlsDemand()
	}
}

func (events *AppEvents) updateMediaControlsDemand() {
	active := len(events.mediaControls.subscribers) > 0
	for _, source := range events.sources {
		source.mediaControls.update(active, false)
	}
}

type mediaControlEvents struct {
	subscribers map[chan mediacontrols.ControlEvent]struct{}
}

func (events *mediaControlEvents) subscribe(closed bool) chan mediacontrols.ControlEvent {
	ch := make(chan mediacontrols.ControlEvent, mediaControlsChannelCapacity)
	if closed {
		close(ch)
		return ch
	}
	if events.subscribers == nil {
		events.subscribers = make(map[chan mediacontrols.ControlEvent]struct{})
	}
	events.subscribers[ch] = struct{}{}
	return ch
}

func (events *mediaControlEvents) offer(event mediacontrols.ControlEvent) {
	for ch := range events.subscribers {
		select {
		case ch <- event:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- event
		}
	}
}

func (events *mediaControlEvents) cancel(ch chan mediacontrols.ControlEvent) {
	if _, exists := events.subscribers[ch]; !exists {
		return
	}
	delete(events.subscribers, ch)
	for {
		select {
		case <-ch:
		default:
			close(ch)
			return
		}
	}
}

func (events *mediaControlEvents) close() {
	for ch := range events.subscribers {
		events.cancel(ch)
	}
}

func (events *AppEvents) handleMediaControls(ctx context.Context, command Command, reply Reply) Reply {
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
	observation := source.mediaControls
	if observation == nil {
		reply.Error = commandFailure("unsupported", "Media control events are unavailable.")
		return reply
	}
	if command.Kind == "media-controls-event" {
		if !observation.accepts(command.EventGeneration) {
			reply.Error = commandFailure("stale", "This media controls observation has ended.")
			return reply
		}
		if command.MediaControl == nil || command.MediaControl.Validate() != nil {
			reply.Error = commandFailure("invalid_request", "Invalid media control command.")
			return reply
		}
		events.mediaControls.offer(*command.MediaControl)
		return reply
	}
	if command.EventGeneration == observation.watch.Generation {
		if observation.waiting {
			reply.Error = commandFailure("pending", "A media controls interest request is already waiting.")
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
	watch := MediaControlsWatch(observation.watch)
	reply.MediaControlsWatch = &watch
	return reply
}
