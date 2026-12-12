package winhost

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestSpeechSpeakerWaitsForCancelledPlaybackToReleaseVoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, cancelFirst := context.WithCancel(t.Context())
		var workers sync.WaitGroup
		var started []string
		var released bool
		releaseVoice := make(chan struct{})
		defer func() {
			cancelFirst()
			close(releaseVoice)
		}()
		speaker := SpeechSpeakerWith(t.Context(), &workers, nil, func(ctx context.Context, request speech.Request) error {
			started = append(started, request.Text)
			if request.Text == "First" {
				<-ctx.Done()
				<-releaseVoice
				return ctx.Err()
			}
			if !released {
				t.Error("second utterance started before the cancelled voice was released")
			}
			return nil
		})
		firstResult := make(chan nativeui.ServiceResult, 1)
		speaker(first, speech.Request{Operation: speech.Speak, Text: "First"}, func(result nativeui.ServiceResult) { firstResult <- result })
		synctest.Wait()
		if len(started) != 1 || started[0] != "First" {
			t.Fatalf("first utterance never started: %v", started)
		}
		cancelFirst()
		synctest.Wait()

		secondResult := make(chan nativeui.ServiceResult, 1)
		speaker(t.Context(), speech.Request{Operation: speech.Speak, Text: "Second"}, func(result nativeui.ServiceResult) { secondResult <- result })
		synctest.Wait()
		if len(started) != 1 {
			t.Fatalf("playback overlapped cancellation cleanup: %v", started)
		}
		// Let the first worker finish cleanup while the next one waits.
		released = true
		releaseVoice <- struct{}{}
		workers.Wait()
		if result := <-firstResult; result.Status != nativeui.EffectCancelled {
			t.Fatalf("first result = %+v, want cancelled", result)
		}
		if result := <-secondResult; result.Status != nativeui.EffectCompleted || len(started) != 2 || started[1] != "Second" {
			t.Fatalf("second playback did not finish: started=%v result=%+v", started, result)
		}
	})
}

func TestSpeechSpeakerLifetimeCancelWaitAndPost(t *testing.T) {
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	defer cancelLifetime()

	var workers sync.WaitGroup
	posted := make(chan func(), 1)
	started := make(chan struct{})
	release := make(chan struct{})
	var workerFinished atomic.Bool

	speaker := SpeechSpeakerWith(lifetime, &workers, func(fn func()) {
		posted <- fn
	}, func(ctx context.Context, req speech.Request) error {
		if req.Text != "Hello" {
			t.Errorf("unexpected request text: %q", req.Text)
		}
		close(started)
		<-ctx.Done()
		<-release
		workerFinished.Store(true)
		return ctx.Err()
	})

	var answered atomic.Bool
	var gotOutcome nativeui.ServiceResult
	// Pass an uncancelled utterance context so only lifetime cancellation can stop it.
	speaker(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello"}, func(outcome nativeui.ServiceResult) {
		gotOutcome = outcome
		answered.Store(true)
	})

	<-started

	waitDone := make(chan struct{})
	go func() {
		workers.Wait()
		close(waitDone)
	}()

	// Cancelling lifetime must cancel the utterance context passed to speak,
	// while Wait must still block until the worker finishes.
	cancelLifetime()
	select {
	case <-waitDone:
		t.Fatal("workers.Wait returned before speech worker finished")
	case <-time.After(30 * time.Millisecond):
	}
	if answered.Load() {
		t.Fatal("answer ran before worker finished and before post drained")
	}

	// Let the worker finish; Wait must unblock only after workerFinished is set.
	close(release)
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("workers.Wait did not return after worker finished")
	}
	if !workerFinished.Load() {
		t.Fatal("workers.Wait returned before worker recorded completion")
	}

	// The answer must be delivered through post, not directly from the worker goroutine.
	if answered.Load() {
		t.Fatal("answer bypassed post")
	}
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("speaker did not post answer callback")
	}
	if !answered.Load() || gotOutcome.Status != nativeui.EffectCancelled || gotOutcome.Transcript != "" {
		t.Fatalf("unexpected posted outcome: answered=%t outcome=%+v", answered.Load(), gotOutcome)
	}
}

func TestSpeechSpeakerPostsSuccessAndSupportsDirectAnswer(t *testing.T) {
	var workers sync.WaitGroup
	posted := make(chan func(), 1)
	speaker := SpeechSpeakerWith(context.Background(), &workers, func(fn func()) {
		posted <- fn
	}, func(_ context.Context, req speech.Request) error {
		if req.Language != "fr-FR" {
			return errors.New("wrong language")
		}
		return nil
	})

	var got nativeui.ServiceResult
	speaker(context.Background(), speech.Request{Operation: speech.Speak, Text: "Bonjour", Language: "fr-FR"}, func(outcome nativeui.ServiceResult) {
		got = outcome
	})
	workers.Wait()
	if got.Status != "" {
		t.Fatalf("answer ran before posted callback executed: %+v", got)
	}
	(<-posted)()
	if got.Status != nativeui.EffectCompleted {
		t.Fatalf("posted outcome = %+v, want completed", got)
	}

	// With post == nil, answer runs directly on completion.
	done := make(chan nativeui.ServiceResult, 1)
	direct := SpeechSpeakerWith(context.Background(), &workers, nil, func(context.Context, speech.Request) error {
		return ErrSpeechLanguageUnsupported
	})
	direct(context.Background(), speech.Request{Operation: speech.Speak, Text: "Test"}, func(outcome nativeui.ServiceResult) {
		done <- outcome
	})
	workers.Wait()
	if outcome := <-done; outcome.Status != nativeui.EffectUnsupported {
		t.Fatalf("direct outcome = %+v, want unsupported", outcome)
	}
}
