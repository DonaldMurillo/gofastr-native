package winhost

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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
