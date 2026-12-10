package nativeframe

import (
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ReleaseKeepAwake clears any active keep-awake request owned by the
// controller's screens. Safe to call repeatedly or when inactive.
func (c *Controller) ReleaseKeepAwake() {
	if c.keepAwakeOwner == nil {
		return
	}
	c.keepAwakeOwner = nil
	if c.services.KeepAwake != nil {
		c.services.KeepAwake(false)
	}
}

// SetWindowVisible reports whether the host window is currently visible on
// screen (neither minimized nor hidden). Hiding or minimizing releases any
// active keep-awake request; becoming visible again does not re-acquire it
// until a new action requests keep-awake.
func (c *Controller) SetWindowVisible(visible bool) {
	hidden := !visible
	if c.windowHidden == hidden {
		return
	}
	c.windowHidden = hidden
	if hidden {
		c.ReleaseKeepAwake()
	}
}

func (c *Controller) isKeepAwakeForeground(s *session) bool {
	if c.windowHidden || s == nil || s.closed || len(c.stack) == 0 {
		return false
	}
	if c.sheetAt >= 0 {
		return s == c.stack[len(c.stack)-1]
	}
	n := len(c.stack)
	if s == c.stack[n-1] {
		return true
	}
	return c.wide && n >= 2 && c.navigable(c.stack[n-2].screen) && s == c.stack[n-2]
}

func (c *Controller) syncKeepAwake() {
	if c.keepAwakeOwner != nil && !c.isKeepAwakeForeground(c.keepAwakeOwner) {
		c.ReleaseKeepAwake()
	}
}

func (c *Controller) performKeepAwake(s *session, request keepawake.Request, answer func(nativeui.ServiceResult)) {
	if c.services.KeepAwake == nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Keep-awake is unavailable in this window."})
		return
	}
	if !c.isKeepAwakeForeground(s) {
		answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "The screen left the foreground."})
		return
	}
	if request.Enabled {
		if c.keepAwakeOwner == s {
			answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Screen will stay awake."})
			return
		}
		if c.keepAwakeOwner == nil && !c.services.KeepAwake(true) {
			answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not keep the screen awake."})
			return
		}
		c.keepAwakeOwner = s
		answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Screen will stay awake."})
		return
	}
	if c.keepAwakeOwner == s {
		if !c.services.KeepAwake(false) {
			answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not release keep-awake."})
			return
		}
		c.keepAwakeOwner = nil
	}
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Screen sleep allowed."})
}
