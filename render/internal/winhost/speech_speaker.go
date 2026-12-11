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
// playback, lifetime cancellation, and UI-thread posting can be tested on
// every platform. Each handler runs one utterance at a time.
func SpeechSpeakerWith(
	lifetime context.Context,
	workers *sync.WaitGroup,
	post func(func()),
	speak func(context.Context, speech.Request) error,
) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	if speak == nil {
		speak = SpeakText
	}
	playback := make(chan struct{}, 1)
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
			// The preceding utterance must finish purging and releasing its voice.
			var err error
			select {
			case <-runCtx.Done():
				err = runCtx.Err()
			case playback <- struct{}{}:
				err = runCtx.Err()
				if err == nil && lifetime != nil {
					err = lifetime.Err()
				}
				if err == nil {
					err = speak(runCtx, request)
				}
				<-playback
			}
			outcome := SpeechOutcome(err)
			if post != nil {
				post(func() { answer(outcome) })
				return
			}
			answer(outcome)
		}()
	}
}
