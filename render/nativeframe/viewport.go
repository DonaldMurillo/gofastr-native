package nativeframe

import (
	"math"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ViewportDelay is how long the window size must hold still before the
// runtime hears it, so a drag-resize renders the screen once, not per frame.
const ViewportDelay = 150 * time.Millisecond

// SetViewport takes the window's logical size. Call it on the window's
// thread whenever the size or scale changes; repeated and sub-point
// changes are ignored. Before the window connects, the size goes with the
// hello. After it connects, the latest size is sent once the window has
// held still for ViewportDelay, and each pane showing a view is laid out
// again in place from the runtime's patch.
func (c *Controller) SetViewport(viewport nativeui.Viewport) {
	if c.renderer.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable || c.shutdown {
		return
	}
	viewport.Width, viewport.Height = math.Round(viewport.Width), math.Round(viewport.Height)
	viewport.Scale = math.Round(min(max(viewport.Scale, 1), 6)*100) / 100
	normalized, err := nativeui.NormalizeViewport(viewport)
	if err != nil || normalized == c.viewport {
		return
	}
	c.viewport = normalized
	if c.connection == "" {
		return
	}
	c.scheduleViewport()
}

// Viewport returns the latest window size given to SetViewport.
func (c *Controller) Viewport() nativeui.Viewport { return c.viewport }

func (c *Controller) scheduleViewport() {
	c.stopViewport()
	c.cancelViewport = c.surface.After(ViewportDelay, func() {
		c.cancelViewport = nil
		c.sendViewport()
	})
}

func (c *Controller) stopViewport() {
	if c.cancelViewport != nil {
		c.cancelViewport()
		c.cancelViewport = nil
	}
}

// reportedViewport is the viewport to send with a hello or open that
// advertises capabilities, or nil.
func (c *Controller) reportedViewport(capabilities map[nativeui.Capability]nativeui.Support) *nativeui.Viewport {
	if capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable || c.viewport.IsZero() {
		return nil
	}
	viewport := c.viewport
	return &viewport
}

// sendViewport reports the latest size and refreshes the panes that show
// a view. While a request is in flight it waits for the next quiet moment;
// an action's own refresh already uses the latest size the runtime has.
func (c *Controller) sendViewport() {
	if c.shutdown || c.connection == "" || c.viewport == c.sentViewport {
		return
	}
	if c.busy || c.asking {
		c.scheduleViewport()
		return
	}
	viewport := c.viewport
	c.sentViewport = viewport
	var panes []*session
	for _, s := range c.stack {
		if c.viewPatchable(s) {
			panes = append(panes, s)
		}
	}
	if len(panes) == 0 {
		c.command(nativeui.Command{Kind: "viewport", Viewport: &viewport}, func(nativeui.Reply, error) {})
		return
	}
	for _, s := range panes {
		base := s.viewRevision
		command := nativeui.Command{Kind: "viewport", Instance: s.instance, Revision: s.revision, ViewRevision: base, Viewport: &viewport}
		c.command(command, func(reply nativeui.Reply, err error) {
			if err == nil && reply.Error != nil && reply.Error.Code == "pending" {
				// The action that made the screen busy refreshes it.
				return
			}
			if c.applyViewReply(s, base, reply, err) {
				c.changed()
				return
			}
			if !c.busy && !c.shutdown && !s.closed {
				c.reload(nil)
			}
		})
	}
}
