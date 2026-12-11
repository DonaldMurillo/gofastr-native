package winhost

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// SpeechSpeaker returns a DesktopServices.SpeakText handler that runs SAPI5
// synthesis off the UI thread, cancels when either the utterance context or the
// window's lifetime context ends, and posts outcomes back on the UI thread.
func SpeechSpeaker(lifetime context.Context, workers *sync.WaitGroup, post func(func())) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	return SpeechSpeakerWith(lifetime, workers, post, SpeakText)
}

// SpeechSpeakerWith builds a DesktopServices.SpeakText handler around speak so
// lifetime cancellation, WaitGroup accounting, and UI-thread posting are
// portable and testable on every platform.
func SpeechSpeakerWith(
	lifetime context.Context,
	workers *sync.WaitGroup,
	post func(func()),
	speak func(context.Context, speech.Request) error,
) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	if speak == nil {
		speak = SpeakText
	}
	return func(ctx context.Context, request speech.Request, answer func(nativeui.ServiceResult)) {
		runCtx, cancel := context.WithCancel(ctx)
		stop := func() bool { return false }
		if lifetime != nil {
			stop = context.AfterFunc(lifetime, cancel)
		}
		if workers != nil {
			workers.Add(1)
		}
		go func() {
			if workers != nil {
				defer workers.Done()
			}
			defer stop()
			defer cancel()
			outcome := SpeechOutcome(speak(runCtx, request))
			if post != nil {
				post(func() { answer(outcome) })
				return
			}
			answer(outcome)
		}()
	}
}
