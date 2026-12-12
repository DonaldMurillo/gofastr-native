package nativeframe

import (
	"errors"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const keepAwakeRetryDelay = 250 * time.Millisecond

// ReleaseKeepAwake drops the screen's ownership and clears the host request.
// A failed host release stays pending for the timer or the next teardown.
func (c *Controller) ReleaseKeepAwake() {
	if c.keepAwakeOwner == nil && c.cancelKeepAwakeRetry == nil {
		return
	}
	c.keepAwakeOwner = nil
	c.releaseKeepAwake()
}

// FinalizeKeepAwake releases an active or pending request before the window
// stops dispatching. It cancels any timer and retries once immediately.
func (c *Controller) FinalizeKeepAwake() error {
	if c.keepAwakeOwner == nil && c.cancelKeepAwakeRetry == nil {
		return nil
	}
	c.keepAwakeOwner = nil
	c.stopKeepAwakeRetry()
	for range 2 {
		if c.tryReleaseKeepAwake() {
			return nil
		}
	}
	return errors.New("could not release keep-awake before the window closed")
}

func (c *Controller) releaseKeepAwake() bool {
	c.stopKeepAwakeRetry()
	if c.tryReleaseKeepAwake() {
		return true
	}
	if c.keepAwakeOwner == nil {
		c.cancelKeepAwakeRetry = c.surface.After(keepAwakeRetryDelay, c.ReleaseKeepAwake)
	}
	return false
}

func (c *Controller) tryReleaseKeepAwake() bool {
	if c.services.KeepAwake != nil && !c.services.KeepAwake(false) {
		return false
	}
	c.keepAwakeOwner = nil
	return true
}

func (c *Controller) stopKeepAwakeRetry() {
	if c.cancelKeepAwakeRetry != nil {
		c.cancelKeepAwakeRetry()
		c.cancelKeepAwakeRetry = nil
	}
}

// SetWindowVisible reports whether the host window is currently visible on
// screen (neither minimized nor hidden). Hiding or minimizing releases any
// active keep-awake request and cancels speech. Restoring visibility leaves
// both services idle until another action requests them.
func (c *Controller) SetWindowVisible(visible bool) {
	hidden := !visible
	if c.windowHidden == hidden {
		return
	}
	c.windowHidden = hidden
	if hidden {
		c.ReleaseKeepAwake()
		c.cancelSpeechIfInactive()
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
		c.stopKeepAwakeRetry()
		c.keepAwakeOwner = s
		answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Screen will stay awake."})
		return
	}
	if (c.keepAwakeOwner == s || c.cancelKeepAwakeRetry != nil) && !c.releaseKeepAwake() {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not release keep-awake."})
		return
	}
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Screen sleep allowed."})
}
