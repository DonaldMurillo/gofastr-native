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
	sendCh   chan nativeui.Command
	sendDone chan struct{}
}

func (r *mediaControlsRelay) isClosed() bool {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	return closed
}

func (r *mediaControlsRelay) enqueue(cmd nativeui.Command, lease uint64, checkLease bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || (checkLease && r.lease != lease) {
		return
	}
	select {
	case r.sendCh <- cmd:
	default:
		// Bounded queue: drop oldest queued command so callbacks never block the OS thread.
		select {
		case <-r.sendCh:
		default:
		}
		select {
		case r.sendCh <- cmd:
		default:
		}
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
		sendCh:   make(chan nativeui.Command, 32),
		sendDone: make(chan struct{}),
	}
	c.mediaRelay = relay
	app := c.app
	go func() {
		defer close(relay.sendDone)
		for cmd := range relay.sendCh {
			_, _ = call(app, cmd)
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
				relay.enqueue(nativeui.Command{
					Version:         nativeui.ProtocolVersion,
					Kind:            "media-controls-event",
					Connection:      conn,
					EventGeneration: gen,
					MediaControl:    &ev,
				}, currentLease, true)
			})
		} else {
			c.services.MediaControls.Observe(nil)
		}
	}

	if update := reply.MediaControlsUpdate; update != nil && c.mediaControlsUpdates && c.services.MediaControls != nil {
		outcome := c.services.MediaControls.Update(update.Publication, update.Request)
		relay.enqueue(nativeui.Command{
			Version:       nativeui.ProtocolVersion,
			Kind:          "media-controls-result",
			Connection:    c.connection,
			MediaUpdateID: update.ID,
			ServiceResult: &outcome,
		}, 0, false)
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
		close(relay.sendCh)
	}
	relay.mu.Unlock()
	if c.connected != "" {
		_, _ = call(c.app, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "events-close",
			Connection: c.connected,
		})
	}
	<-relay.sendDone
}
