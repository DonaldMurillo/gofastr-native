package winhost

import (
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const (
	shareDataDeadline    = 5 * time.Second
	shareChooserDeadline = 30 * time.Second
	shareReturnGrace     = 500 * time.Millisecond
)

// shareSettlement tracks the chooser outcome. The host serializes access.
type shareSettlement struct {
	owner          uintptr
	started        time.Time
	handedOff      bool
	hasCancelEvent bool
	leftOwner      bool
	returned       time.Time
	result         nativeui.EffectStatus
}

func (s *shareSettlement) poll(now time.Time, foreground uintptr) nativeui.EffectStatus {
	if s.result != "" {
		return s.result
	}
	if !s.handedOff {
		if now.Sub(s.started) >= shareDataDeadline {
			s.result = nativeui.EffectFailed
		}
		return s.result
	}
	// Some chooser actions have no ending event. Allow cancellation to arrive
	// when focus returns, and bound the wait when focus never returns.
	if foreground != s.owner {
		s.leftOwner = true
		s.returned = time.Time{}
	} else if s.leftOwner && s.returned.IsZero() {
		s.returned = now
	}
	if !s.hasCancelEvent || now.Sub(s.started) >= shareChooserDeadline ||
		(!s.returned.IsZero() && now.Sub(s.returned) >= shareReturnGrace) {
		s.result = nativeui.EffectCompleted
	}
	return s.result
}

func (s *shareSettlement) observe(status nativeui.EffectStatus) {
	if s.result == "" {
		s.result = status
	}
}
