package nativeframe

import (
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// MediaControlsService manages OS Now Playing metadata, playback state, and
// remote transport control observation for one top-level desktop window.
type MediaControlsService interface {
	Publish(request mediacontrols.Request, reportPublication bool) nativeui.ServiceResult
	Update(publication string, request mediacontrols.Request) nativeui.ServiceResult
	Clear() nativeui.ServiceResult
	Observe(handler func(mediacontrols.ControlEvent))
	Close()
}

type mediaControlsRelay struct {
	mu       sync.Mutex
	closed   bool
	waiting  bool
	gen      uint64
	lease    uint64
	resultCh chan nativeui.Command
	eventCh  chan nativeui.Command
	stopCh   chan struct{}
	sendDone chan struct{}
}

func (r *mediaControlsRelay) isClosed() bool {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	return closed
}

// enqueueEvent queues a remote transport command on the bounded event channel,
// dropping only the oldest queued transport event if full so OS callbacks never
// block and update acknowledgements are never evicted.
func (r *mediaControlsRelay) enqueueEvent(cmd nativeui.Command, lease uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.lease != lease {
		return
	}
	select {
	case r.eventCh <- cmd:
	default:
		select {
		case <-r.eventCh:
		default:
		}
		select {
		case r.eventCh <- cmd:
		default:
		}
	}
}

// enqueueResult queues a media-controls-result acknowledgement on a lossless
// path separate from droppable transport events.
func (r *mediaControlsRelay) enqueueResult(cmd nativeui.Command) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	stopCh := r.stopCh
	resultCh := r.resultCh
	r.mu.Unlock()
	select {
	case resultCh <- cmd:
	case <-stopCh:
	}
}

func (c *Controller) performMediaControls(request mediacontrols.Request, answer func(nativeui.ServiceResult)) {
	if c.services.MediaControls == nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Media controls are unavailable in this window."})
		return
	}
	switch request.Operation {
	case mediacontrols.Publish:
		answer(c.services.MediaControls.Publish(request, c.mediaControlsUpdates))
	case mediacontrols.Clear:
		answer(c.services.MediaControls.Clear())
	default:
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Unsupported media controls operation."})
	}
}

func (c *Controller) startMediaControls() {
	if c.shutdown || !c.mediaControlEvents || c.services.MediaControls == nil || c.mediaRelay != nil {
		return
	}
	relay := &mediaControlsRelay{
		resultCh: make(chan nativeui.Command, 4),
		eventCh:  make(chan nativeui.Command, 32),
		stopCh:   make(chan struct{}),
		sendDone: make(chan struct{}),
	}
	c.mediaRelay = relay
	app := c.app
	go func() {
		defer close(relay.sendDone)
		for {
			// Prioritize lossless update acknowledgements ahead of transport events.
			select {
			case cmd := <-relay.resultCh:
				_, _ = call(app, cmd)
				continue
			default:
			}
			select {
			case cmd := <-relay.resultCh:
				_, _ = call(app, cmd)
			case cmd := <-relay.eventCh:
				_, _ = call(app, cmd)
			case <-relay.stopCh:
				for {
					select {
					case cmd := <-relay.resultCh:
						_, _ = call(app, cmd)
					default:
						return
					}
				}
			}
		}
	}()
	c.pollMediaControls(relay)
}

func (c *Controller) pollMediaControls(relay *mediaControlsRelay) {
	if c.shutdown || relay == nil {
		return
	}
	relay.mu.Lock()
	if relay.closed || relay.waiting {
		relay.mu.Unlock()
		return
	}
	relay.waiting = true
	cursor := relay.gen
	relay.mu.Unlock()

	command := nativeui.Command{
		Version:         nativeui.ProtocolVersion,
		Kind:            "media-controls-interest",
		Connection:      c.connection,
		EventGeneration: cursor,
	}
	c.run(func() func() {
		if relay.isClosed() {
			return func() {}
		}
		reply, err := call(c.app, command)
		return func() { c.mediaControlsReplied(relay, reply, err) }
	})
}

func (c *Controller) mediaControlsReplied(relay *mediaControlsRelay, reply nativeui.Reply, err error) {
	relay.mu.Lock()
	relay.waiting = false
	closed := relay.closed || c.shutdown
	relay.mu.Unlock()
	if closed || c.mediaRelay != relay {
		return
	}
	if err != nil || reply.Error != nil || reply.MediaControlsWatch == nil {
		relay.mu.Lock()
		relay.lease++
		relay.mu.Unlock()
		if c.services.MediaControls != nil {
			c.services.MediaControls.Observe(nil)
		}
		return
	}
	watch := reply.MediaControlsWatch
	relay.mu.Lock()
	changed := watch.Generation != relay.gen
	var currentLease uint64
	if changed {
		relay.gen = watch.Generation
		relay.lease++
		currentLease = relay.lease
	}
	relay.mu.Unlock()

	if changed && c.services.MediaControls != nil {
		if watch.Active {
			conn := c.connection
			gen := watch.Generation
			c.services.MediaControls.Observe(func(event mediacontrols.ControlEvent) {
				ev := event
				relay.enqueueEvent(nativeui.Command{
					Version:         nativeui.ProtocolVersion,
					Kind:            "media-controls-event",
					Connection:      conn,
					EventGeneration: gen,
					MediaControl:    &ev,
				}, currentLease)
			})
		} else {
			c.services.MediaControls.Observe(nil)
		}
	}

	if update := reply.MediaControlsUpdate; update != nil && c.mediaControlsUpdates && c.services.MediaControls != nil {
		outcome := c.services.MediaControls.Update(update.Publication, update.Request)
		relay.enqueueResult(nativeui.Command{
			Version:       nativeui.ProtocolVersion,
			Kind:          "media-controls-result",
			Connection:    c.connection,
			MediaUpdateID: update.ID,
			ServiceResult: &outcome,
		})
	}
	c.pollMediaControls(relay)
}

func (c *Controller) stopMediaControls() {
	if c.services.MediaControls != nil {
		c.services.MediaControls.Observe(nil)
		c.services.MediaControls.Close()
	}
	relay := c.mediaRelay
	if relay == nil {
		return
	}
	c.mediaRelay = nil
	relay.mu.Lock()
	if !relay.closed {
		relay.closed = true
		relay.lease++
		close(relay.stopCh)
	}
	relay.mu.Unlock()
	if c.connection != "" {
		_, _ = call(c.app, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "events-close",
			Connection: c.connection,
		})
	}
	<-relay.sendDone
}
