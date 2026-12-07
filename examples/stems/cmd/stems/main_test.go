package main

import (
	"context"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
	"github.com/DonaldMurillo/gofastr-native/render/desktop/waveform"
)

func testPlayer(t *testing.T, frames int) *player {
	t.Helper()
	track := &multitrack.Track{SampleRate: 100, Channels: 1, Samples: make([]int16, frames)}
	m, err := multitrack.New(track)
	if err != nil {
		t.Fatal(err)
	}
	return &player{mixer: m, waves: []*waveform.Wave{waveform.New(multitrack.NewPeaks(track, 0))}}
}

func TestClockRoundsBeforeSplittingMinutes(t *testing.T) {
	p := testPlayer(t, 1)
	for frames, want := range map[int64]string{
		0:    "0:00.0",
		5996: "1:00.0", // 59.96 s
		6125: "1:01.3",
		5940: "0:59.4",
	} {
		if got := p.clock(frames); got != want {
			t.Errorf("clock(%d) = %q, want %q", frames, got, want)
		}
	}
}

func TestSeekAndFractionShareTheTrackLength(t *testing.T) {
	p := testPlayer(t, 1000)
	p.seek(0.25)
	if got := p.mixer.Position(); got != 250 {
		t.Fatalf("seek(0.25) moved to %d", got)
	}
	if got := p.fraction(); got != 0.25 {
		t.Fatalf("fraction %v", got)
	}
}

func TestViewAnimatesOnlyWhilePlaying(t *testing.T) {
	p := testPlayer(t, 1000)
	if p.view().Animate {
		t.Fatal("a paused view animates")
	}
	p.mixer.Play()
	if v := p.view(); !v.Animate || v.Title != "Stems" {
		t.Fatalf("playing view %+v", v)
	}
}

func TestTickOnlyWhilePlaying(t *testing.T) {
	p := testPlayer(t, 1000)
	updates := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.tick(ctx, updates, time.Millisecond)
	select {
	case <-updates:
		t.Fatal("a paused player sent an update")
	case <-time.After(50 * time.Millisecond):
	}
	p.mixer.Play()
	select {
	case <-updates:
	case <-time.After(time.Second):
		t.Fatal("no update while playing")
	}
	p.mixer.Pause()
	deadline := time.After(time.Second)
	for drained := false; !drained; {
		select {
		case <-updates:
		case <-time.After(50 * time.Millisecond):
			drained = true
		case <-deadline:
			t.Fatal("updates continued after pausing")
		}
	}
}

func TestTicksRefreshOnceAfterPlaybackStops(t *testing.T) {
	var ticks ticks
	for i, c := range []struct{ playing, want bool }{
		{false, false},
		{true, true},
		{true, true},
		{false, true}, // the view stops animating
		{false, false},
		{false, false},
	} {
		if got := ticks.update(c.playing); got != c.want {
			t.Fatalf("tick %d (playing %v): update %v, want %v", i, c.playing, got, c.want)
		}
	}
}
