package ebitenout

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
)

// open records the mixers that have a live output. Two outputs on one
// mixer would each advance its playhead.
var open = struct {
	sync.Mutex
	mixers map[*multitrack.Mixer]bool
}{mixers: map[*multitrack.Mixer]bool{}}

// lease is one output's claim on a mixer.
type lease struct {
	mixer *multitrack.Mixer
	once  sync.Once
	err   error
}

// claim checks that m can play through a context at contextRate (0 when no
// context exists yet) and marks it as having an output.
func claim(m *multitrack.Mixer, contextRate int) (*lease, error) {
	if contextRate != 0 && contextRate != m.SampleRate() {
		return nil, fmt.Errorf("ebitenout: the audio context runs at %d Hz, but the tracks are %d Hz", contextRate, m.SampleRate())
	}
	open.Lock()
	defer open.Unlock()
	if open.mixers[m] {
		return nil, errors.New("ebitenout: the mixer already has an open output")
	}
	open.mixers[m] = true
	return &lease{mixer: m}, nil
}

// end runs stop and releases the mixer the first time it is called, so a
// second Close cannot release a mixer that another output has claimed.
func (l *lease) end(stop func() error) error {
	l.once.Do(func() {
		l.err = stop()
		open.Lock()
		delete(open.mixers, l.mixer)
		open.Unlock()
	})
	return l.err
}

// frames converts a played duration to frames at rate without overflowing
// for long sessions.
func frames(d time.Duration, rate int64) int64 {
	return int64(d/time.Second)*rate + int64(d%time.Second)*rate/int64(time.Second)
}
