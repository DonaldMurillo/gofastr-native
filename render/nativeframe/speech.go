package nativeframe

import (
	"context"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type speechPlayback struct {
	owner  *session
	id     string
	cancel context.CancelFunc
	answer func(nativeui.ServiceResult, bool)
}

func speechCancelledResult() nativeui.ServiceResult {
	return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Speech cancelled."}
}

func (c *Controller) speakText(s *session, id string, request speech.Request, answer func(nativeui.ServiceResult, bool)) {
	if request.Operation != speech.Speak {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Speech recognition is unavailable in this window."}, false)
		return
	}
	if c.services.SpeakText == nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Text-to-speech is unavailable in this window."}, false)
		return
	}
	if c.speech != nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Another speech request is already in progress."}, false)
		return
	}
	if !c.speechOwnerActive(s) {
		answer(speechCancelledResult(), true)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	task := &speechPlayback{owner: s, id: id, cancel: cancel, answer: answer}
	c.speech = task
	c.changed()
	c.services.SpeakText(ctx, request, func(outcome nativeui.ServiceResult) {
		if c.speech != task {
			return
		}
		stale := !c.speechOwnerActive(task.owner)
		cancelled := stale || ctx.Err() != nil
		c.stopSpeech()
		if cancelled {
			answer(speechCancelledResult(), stale)
			return
		}
		// Synthesis never returns a transcript.
		outcome.Transcript = ""
		answer(outcome, false)
	})
}

// SpeakingText reports whether the window can cancel an active text-to-speech request.
func (c *Controller) SpeakingText() bool { return c.speech != nil }

// CancelSpeech stops active speech playback and settles a cancellation.
func (c *Controller) CancelSpeech() {
	if task := c.speech; task != nil {
		stale := !c.speechOwnerActive(task.owner)
		c.stopSpeech()
		task.answer(speechCancelledResult(), stale)
	}
}

func (c *Controller) stopSpeech() {
	if c.speech == nil {
		return
	}
	task := c.speech
	c.speech = nil
	task.cancel()
	c.changed()
}

func (c *Controller) cancelSpeechIfInactive() {
	if task := c.speech; task != nil && !c.speechOwnerActive(task.owner) {
		c.stopSpeech()
		task.answer(speechCancelledResult(), true)
	}
}

// SetWindowVisible records whether the host window is visible in the
// foreground (not minimized or hidden). Leaving the foreground cancels any
// active foreground speech playback.
func (c *Controller) SetWindowVisible(visible bool) {
	c.windowHidden = !visible
	if c.windowHidden {
		c.cancelSpeechIfInactive()
	}
}

func (c *Controller) speechOwnerActive(s *session) bool {
	if s == nil || s.closed || c.shutdown || c.windowHidden {
		return false
	}
	level := slices.Index(c.stack, s)
	if level < 0 {
		return false
	}
	if c.sheetAt >= 0 {
		return level == len(c.stack)-1 && level >= c.sheetAt
	}
	if level == len(c.stack)-1 {
		return true
	}
	return c.wide && len(c.stack) >= 2 && level == len(c.stack)-2 && c.detailParent(s.screen, c.stack[level+1])
}
