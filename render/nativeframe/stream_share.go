package nativeframe

import (
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type streamShareTask struct {
	owner  *session
	id     string
	answer func(nativeui.ServiceResult)
}

func (c *Controller) shareStreamFiles(s *session, id string, wire sharing.Request, answer func(nativeui.ServiceResult)) {
	if c.services.ShareStreamFiles == nil {
		sharebridge.Release(id)
		answer(shareResult(nativeui.EffectUnsupported, true))
		return
	}
	if wire.ValidateWire() != nil {
		sharebridge.Release(id)
		answer(shareResult(nativeui.EffectFailed, true))
		return
	}
	ctx, source, ok := sharebridge.Take(id)
	if !ok {
		answer(shareResult(nativeui.EffectCancelled, true))
		return
	}
	if source.Validate() != nil || !streamShareWireMatches(wire, source) {
		sharebridge.Release(id)
		answer(shareResult(nativeui.EffectFailed, true))
		return
	}
	task := &streamShareTask{owner: s, id: id, answer: answer}
	c.streamShare = task
	c.changed()
	c.services.ShareStreamFiles(ctx, source, func(status nativeui.EffectStatus) {
		if c.streamShare != task {
			return
		}
		if ctx.Err() != nil {
			status = nativeui.EffectCancelled
		}
		c.stopStreamShare()
		answer(shareResult(status, true))
	})
}

func streamShareWireMatches(wire, source sharing.Request) bool {
	if wire.Title != source.Title || wire.Text != source.Text || len(wire.StreamFiles) != len(source.StreamFiles) {
		return false
	}
	for i := range wire.StreamFiles {
		w, s := wire.StreamFiles[i], source.StreamFiles[i]
		if w.Name != s.Name || w.MediaType != s.MediaType || w.Size != s.Size {
			return false
		}
	}
	return true
}

// SharingStreamFiles reports whether the window has an active streamed file share.
func (c *Controller) SharingStreamFiles() bool { return c.streamShare != nil }

// CancelStreamShare stops the active streamed file share and settles a cancellation.
func (c *Controller) CancelStreamShare() {
	if task := c.streamShare; task != nil {
		c.stopStreamShare()
		task.answer(shareResult(nativeui.EffectCancelled, true))
	}
}

func (c *Controller) stopStreamShare() {
	if c.streamShare == nil {
		return
	}
	sharebridge.Release(c.streamShare.id)
	c.streamShare = nil
	c.changed()
}
