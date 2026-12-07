package ebitenout

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
)

func mixer(t *testing.T, rate int) *multitrack.Mixer {
	t.Helper()
	m, err := multitrack.New(&multitrack.Track{SampleRate: rate, Channels: 1, Samples: []int16{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func noStop() error { return nil }

func TestClaimChecksTheContextRate(t *testing.T) {
	m := mixer(t, 44100)
	if _, err := claim(m, 48000); err == nil {
		t.Fatal("a 48 kHz context accepted 44.1 kHz tracks")
	}
	for _, rate := range []int{0, 44100} {
		l, err := claim(m, rate)
		if err != nil {
			t.Fatalf("context at %d Hz: %v", rate, err)
		}
		l.end(noStop)
	}
}

func TestClaimAllowsOneOutputPerMixer(t *testing.T) {
	m := mixer(t, 44100)
	first, err := claim(m, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claim(m, 0); err == nil {
		t.Fatal("a second output opened on one mixer")
	}
	other, err := claim(mixer(t, 44100), 0)
	if err != nil {
		t.Fatalf("another mixer: %v", err)
	}
	other.end(noStop)
	first.end(noStop)
	second, err := claim(m, 0)
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	defer second.end(noStop)
	// Closing the first output again must not release the second's claim.
	stops := 0
	first.end(func() error { stops++; return nil })
	if _, err := claim(m, 0); err == nil || stops != 0 {
		t.Fatalf("a second Close released the mixer (stop ran %d times)", stops)
	}
}

func TestEndRunsStopOnceAndKeepsItsError(t *testing.T) {
	l, err := claim(mixer(t, 44100), 0)
	if err != nil {
		t.Fatal(err)
	}
	failed, stops := errors.New("device gone"), 0
	for range 2 {
		if err := l.end(func() error { stops++; return failed }); err != failed {
			t.Fatalf("end = %v", err)
		}
	}
	if stops != 1 {
		t.Fatalf("stop ran %d times", stops)
	}
}

func TestClaimsFromManyGoroutines(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 2000 {
				l, err := claim(mixer(t, 44100), 0)
				if err != nil {
					t.Error(err)
					return
				}
				l.end(noStop)
			}
		})
	}
	wg.Wait()
}

func TestFramesDoesNotOverflow(t *testing.T) {
	if got := frames(1500*time.Millisecond, 44100); got != 66150 {
		t.Fatalf("1.5 s = %d frames", got)
	}
	day := 24 * time.Hour
	if got, want := frames(day, 192000), int64(24*3600*192000); got != want {
		t.Fatalf("a day at 192 kHz = %d, want %d", got, want)
	}
}
