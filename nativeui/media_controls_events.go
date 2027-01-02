package nativeui

import (
	"context"
	"errors"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
)

const mediaControlsChannelCapacity = 16

// MediaControlsPublication identifies the renderer session that completed an
// active Now Playing publication. Keep it with the player to update Now Playing
// asynchronously, including after a remote transport command or audio focus
// change. On Android, updates must retain BackgroundAudio; on UIKit and Windows
// desktop renderers, BackgroundAudio is optional.
type MediaControlsPublication struct {
	events                 *AppEvents
	connection             string
	id                     string
	requireBackgroundAudio bool
}

// MediaControlsUpdate carries one live Now Playing update or clear issued by
// Go through MediaControlsPublication.Update.
type MediaControlsUpdate struct {
	ID          string                `json:"id"`
	Publication string                `json:"publication"`
	Request     mediacontrols.Request `json:"request"`
}

type mediaControlsPending struct {
	update    MediaControlsUpdate
	result    chan ServiceResult
	delivered bool
}

// Update publishes a new state or clears this publication. It cannot start a
// new session. On Android, pass BackgroundAudio for publish requests to keep
// the session available while hidden. On UIKit, BackgroundAudio requires
// UIBackgroundModes to include audio. Update waits for the renderer outcome.
// If ctx ends after delivery, the renderer may already have applied the request.
func (publication *MediaControlsPublication) Update(ctx context.Context, request mediacontrols.Request) (ServiceResult, error) {
	if err := request.Validate(); err != nil {
		return ServiceResult{}, err
	}
	if publication != nil && publication.requireBackgroundAudio && request.Operation == mediacontrols.Publish && !request.BackgroundAudio {
		return ServiceResult{}, errors.New("nativeui: a background media update must retain background audio")
	}
	if err := ctx.Err(); err != nil {
		return ServiceResult{}, err
	}
	if publication == nil || publication.events == nil {
		return ServiceResult{Status: EffectCancelled, Message: "This media controls publication has ended."}, nil
	}
	events := publication.events
	events.mu.Lock()
	source := events.sources[publication.connection]
	if source == nil || source.publication != publication.id {
		events.mu.Unlock()
		return ServiceResult{Status: EffectCancelled, Message: "This media controls publication has ended."}, nil
	}
	if source.mediaUpdate != nil {
		events.mu.Unlock()
		return ServiceResult{Status: EffectCancelled, Message: "Another media controls update is already pending."}, nil
	}
	request.AllowedActions = slices.Clone(request.AllowedActions)
	pending := &mediaControlsPending{
		update: MediaControlsUpdate{ID: runtimeID(), Publication: publication.id, Request: request},
		result: make(chan ServiceResult, 1),
	}
	source.mediaUpdate = pending
	close(source.mediaControls.changed)
	source.mediaControls.changed = make(chan struct{})
	events.mu.Unlock()
	select {
	case result := <-pending.result:
		return result, nil
	case <-ctx.Done():
		events.mu.Lock()
		if source.mediaUpdate == pending && !pending.delivered {
			source.mediaUpdate = nil
		}
		events.mu.Unlock()
		return ServiceResult{}, ctx.Err()
	}
}

func (events *AppEvents) mediaControlsPublication(connection, id string) *MediaControlsPublication {
	if events == nil {
		return nil
	}
	events.mu.Lock()
	defer events.mu.Unlock()
	source := events.sources[connection]
	if source == nil || source.mediaControls == nil {
		return nil
	}
	source.publication = id
	if id == "" {
		return nil
	}
	return &MediaControlsPublication{
		events:                 events,
		connection:             connection,
		id:                     id,
		requireBackgroundAudio: source.requireBackgroundAudio,
	}
}

// SubscribeMediaControls receives bounded remote transport commands from
// OS media controls (such as Android lock-screen/notification/headset controls,
// iOS Control Center/Lock Screen/headset controls, or Windows System Media
// Transport Controls) while a supporting renderer is connected. A slow reader
// drops the oldest queued command.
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
	if command.Kind == "media-controls-result" {
		pending := source.mediaUpdate
		if pending == nil || !pending.delivered || command.MediaUpdateID != pending.update.ID {
			reply.Error = commandFailure("stale", "This media controls update has ended.")
			return reply
		}
		outcome := command.ServiceResult
		request := pending.update.Request
		if outcome == nil || (ServiceRequest{MediaControls: &request}).accept(*outcome) != nil || outcome.MediaControlsID != "" {
			reply.Error = commandFailure("validation", "Invalid media controls result.")
			return reply
		}
		if source.publication == pending.update.Publication && outcome.Status == EffectCompleted &&
			(request.Operation == mediacontrols.Clear || request.State == mediacontrols.StateStopped) {
			source.publication = ""
		}
		source.mediaUpdate = nil
		pending.result <- *outcome
		return reply
	}
	pending := source.mediaUpdate
	matchesWatch := command.EventGeneration == observation.watch.Generation
	if matchesWatch && observation.waiting {
		reply.Error = commandFailure("pending", "A media controls interest request is already waiting.")
		return reply
	}
	if matchesWatch && (pending == nil || pending.delivered) {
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
	if pending := source.mediaUpdate; pending != nil && !pending.delivered {
		pending.delivered = true
		update := pending.update
		update.Request.AllowedActions = slices.Clone(update.Request.AllowedActions)
		reply.MediaControlsUpdate = &update
	}
	return reply
}
