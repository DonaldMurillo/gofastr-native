package winhost

import (
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestSharePollsForAnObservedOutcome(t *testing.T) {
	start := time.Unix(0, 0)
	t.Run("no data request", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start}
		if status := s.poll(start.Add(shareDataDeadline-time.Millisecond), 1); status != "" {
			t.Fatalf("share ended before the data deadline with %q", status)
		}
		if status := s.poll(start.Add(shareDataDeadline), 1); status != nativeui.EffectFailed {
			t.Fatalf("no data request reported %q", status)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		if status := s.poll(start.Add(time.Second), 2); status != "" {
			t.Fatalf("share ended early with %q", status)
		}
		s.observe(nativeui.EffectCancelled)
		s.observe(nativeui.EffectCompleted)
		if status := s.poll(start.Add(2*time.Second), 1); status != nativeui.EffectCancelled {
			t.Fatalf("cancellation reported %q", status)
		}
	})
	t.Run("no cancellation event", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true}
		if status := s.poll(start, 1); status != nativeui.EffectCompleted {
			t.Fatalf("handoff without a cancel event reported %q", status)
		}
	})
	t.Run("no ending event", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		if status := s.poll(start.Add(shareChooserDeadline-time.Millisecond), 2); status != "" {
			t.Fatalf("share ended before the chooser deadline with %q", status)
		}
		if status := s.poll(start.Add(shareChooserDeadline), 2); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
	t.Run("owner regains focus", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		s.poll(start.Add(time.Second), 2)
		returned := start.Add(2 * time.Second)
		if status := s.poll(returned, 1); status != "" {
			t.Fatalf("share ended before the event grace period with %q", status)
		}
		if status := s.poll(returned.Add(shareReturnGrace-time.Millisecond), 2); status != "" {
			t.Fatalf("share ended after focus left again with %q", status)
		}
		returned = returned.Add(time.Second)
		if status := s.poll(returned, 1); status != "" {
			t.Fatalf("share reused the old focus return with %q", status)
		}
		if status := s.poll(returned.Add(shareReturnGrace), 1); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
}
