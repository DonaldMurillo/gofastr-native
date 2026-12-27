package mediacontrols

import (
	"math"
	"strings"
	"testing"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestRequestValidate(t *testing.T) {
	validPublish := Request{
		Operation:       Publish,
		Title:           "Track One",
		Artist:          "Artist",
		Album:           "Album",
		State:           StatePlaying,
		PositionMillis:  15000,
		DurationMillis:  180000,
		PlaybackRate:    1.0,
		AllowedActions:  []Action{ActionPause, ActionStop, ActionNext, ActionPrevious, ActionSeek},
		BackgroundAudio: true,
	}
	mustErrf(t, validPublish.Validate(), "valid publish rejected")
	mustErrf(t, (Request{Operation: Clear}).Validate(), "valid clear rejected")
	for _, tc := range []struct {
		name    string
		request Request
		valid   bool
	}{
		{
			name:    "paused with rate 0",
			request: Request{Operation: Publish, Title: "Episode 1", State: StatePaused, PositionMillis: 0, DurationMillis: 0, PlaybackRate: 0, AllowedActions: []Action{ActionPlay}},
			valid:   true,
		},
		{name: "stopped with rate 0 and empty actions", request: Request{Operation: Publish, Title: "Episode 1", State: StateStopped}, valid: true},
		{
			name:    "buffering with rate 0",
			request: Request{Operation: Publish, Title: "Live Stream", State: StateBuffering, PositionMillis: 5000, DurationMillis: 0, PlaybackRate: 0},
			valid:   true,
		},
		{
			name:    "buffering with playback rate 1.5",
			request: Request{Operation: Publish, Title: "Podcast", State: StateBuffering, PositionMillis: 5000, DurationMillis: 10000, PlaybackRate: 1.5},
			valid:   true,
		},
		{
			name: "playing at max rate 4.0 and max 128 byte fields",
			request: Request{
				Operation: Publish, Title: strings.Repeat("a", MaxTextBytes),
				Artist: strings.Repeat("b", MaxTextBytes), Album: strings.Repeat("c", MaxTextBytes),
				State: StatePlaying, PositionMillis: 100, DurationMillis: 100, PlaybackRate: MaxPlaybackRate,
			},
			valid: true,
		},
		{name: "playing at min rate 0.25", request: Request{Operation: Publish, Title: "Slow", State: StatePlaying, PlaybackRate: MinPlaybackRate}, valid: true},
		{name: "unknown operation", request: Request{Operation: "observe-controls"}},
		{name: "empty operation", request: Request{}},
		{name: "clear with title", request: Request{Operation: Clear, Title: "Track"}},
		{name: "clear with backgroundAudio", request: Request{Operation: Clear, BackgroundAudio: true}},
		{name: "clear with allowed actions", request: Request{Operation: Clear, AllowedActions: []Action{ActionPlay}}},
		{name: "empty title", request: Request{Operation: Publish, State: StatePaused}},
		{name: "whitespace-only title", request: Request{Operation: Publish, Title: "   ", State: StatePaused}},
		{name: "title over 128 bytes", request: Request{Operation: Publish, Title: strings.Repeat("x", MaxTextBytes+1), State: StatePaused}},
		{name: "title with control char", request: Request{Operation: Publish, Title: "Track\nOne", State: StatePaused}},
		{name: "artist with control char", request: Request{Operation: Publish, Title: "Track", Artist: "Bad\x00Artist", State: StatePaused}},
		{name: "album over 128 bytes", request: Request{Operation: Publish, Title: "Track", Album: strings.Repeat("z", MaxTextBytes+1), State: StatePaused}},
		{name: "invalid state", request: Request{Operation: Publish, Title: "Track", State: "fast-forward"}},
		{name: "negative position", request: Request{Operation: Publish, Title: "Track", State: StatePaused, PositionMillis: -1}},
		{name: "negative duration", request: Request{Operation: Publish, Title: "Track", State: StatePaused, DurationMillis: -10}},
		{name: "position exceeds positive duration", request: Request{Operation: Publish, Title: "Track", State: StatePaused, PositionMillis: 101, DurationMillis: 100}},
		{name: "playing with zero rate", request: Request{Operation: Publish, Title: "Track", State: StatePlaying, PlaybackRate: 0}},
		{name: "playing below min rate", request: Request{Operation: Publish, Title: "Track", State: StatePlaying, PlaybackRate: 0.24}},
		{name: "playing above max rate", request: Request{Operation: Publish, Title: "Track", State: StatePlaying, PlaybackRate: 4.1}},
		{name: "paused with nonzero rate", request: Request{Operation: Publish, Title: "Track", State: StatePaused, PlaybackRate: 1.0}},
		{name: "stopped with nonzero rate", request: Request{Operation: Publish, Title: "Track", State: StateStopped, PlaybackRate: 1.0}},
		{name: "buffering with out-of-range rate", request: Request{Operation: Publish, Title: "Track", State: StateBuffering, PlaybackRate: 0.1}},
		{name: "NaN playback rate", request: Request{Operation: Publish, Title: "Track", State: StatePlaying, PlaybackRate: math.NaN()}},
		{name: "Inf playback rate", request: Request{Operation: Publish, Title: "Track", State: StatePlaying, PlaybackRate: math.Inf(1)}},
		{name: "duplicate allowed actions", request: Request{Operation: Publish, Title: "Track", State: StatePaused, AllowedActions: []Action{ActionPlay, ActionPlay}}},
		{name: "unknown allowed action", request: Request{Operation: Publish, Title: "Track", State: StatePaused, AllowedActions: []Action{"rewind"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.request.Validate()
			mustErrIf(t, (err == nil) != tc.valid, "Validate() error = %v, want valid=%t", err, tc.valid)
		})
	}
}

func TestControlEventValidateAndAccept(t *testing.T) {
	published := Request{
		Operation:      Publish,
		Title:          "Chapter 1",
		State:          StatePlaying,
		PositionMillis: 1000,
		DurationMillis: 60000,
		PlaybackRate:   1.0,
		AllowedActions: []Action{ActionPause, ActionNext, ActionSeek},
	}
	for _, tc := range []struct {
		name      string
		event     ControlEvent
		wantValid bool
		wantAllow bool
	}{
		{"valid pause", ControlEvent{Command: ActionPause, TimestampNanos: 100}, true, true},
		{"valid next", ControlEvent{Command: ActionNext, TimestampNanos: 200}, true, true},
		{"valid seek zero", ControlEvent{Command: ActionSeek, SeekPositionMillis: 0, TimestampNanos: 300}, true, true},
		{"valid seek in range", ControlEvent{Command: ActionSeek, SeekPositionMillis: 60000, TimestampNanos: 400}, true, true},
		{"seek beyond duration", ControlEvent{Command: ActionSeek, SeekPositionMillis: 60001, TimestampNanos: 500}, true, false},
		{"disallowed play", ControlEvent{Command: ActionPlay, TimestampNanos: 600}, true, false},
		{"disallowed stop", ControlEvent{Command: ActionStop, TimestampNanos: 700}, true, false},
		{"disallowed previous", ControlEvent{Command: ActionPrevious, TimestampNanos: 800}, true, false},
		{"negative seek", ControlEvent{Command: ActionSeek, SeekPositionMillis: -1, TimestampNanos: 900}, false, false},
		{"seek position on non-seek command", ControlEvent{Command: ActionPause, SeekPositionMillis: 100, TimestampNanos: 1000}, false, false},
		{"zero timestamp", ControlEvent{Command: ActionPause, TimestampNanos: 0}, false, false},
		{"negative timestamp", ControlEvent{Command: ActionPause, TimestampNanos: -5}, false, false},
		{"unknown command", ControlEvent{Command: "fast-forward", TimestampNanos: 1100}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.event.Validate(); (err == nil) != tc.wantValid {
				t.Fatalf("event.Validate() = %v, want valid=%t", err, tc.wantValid)
			}
			if err := published.Accept(tc.event); (err == nil) != tc.wantAllow {
				t.Fatalf("published.Accept() = %v, want allow=%t", err, tc.wantAllow)
			}
		})
	}
	if err := (Request{Operation: Clear}).Accept(ControlEvent{Command: ActionPause, TimestampNanos: 100}); err == nil {
		t.Fatal("clear request accepted a control event")
	}
}
