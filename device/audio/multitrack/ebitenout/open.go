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

// claim checks that m can play through a context at contextRate (0 when no
// context exists yet) and marks it as having an output.
func claim(m *multitrack.Mixer, contextRate int) error {
	if contextRate != 0 && contextRate != m.SampleRate() {
		return fmt.Errorf("ebitenout: the audio context runs at %d Hz, but the tracks are %d Hz", contextRate, m.SampleRate())
	}
	open.Lock()
	defer open.Unlock()
	if open.mixers[m] {
		return errors.New("ebitenout: the mixer already has an open output")
	}
	open.mixers[m] = true
	return nil
}

func release(m *multitrack.Mixer) {
	open.Lock()
	delete(open.mixers, m)
	open.Unlock()
}

// frames converts a played duration to frames at rate without overflowing
// for long sessions.
func frames(d time.Duration, rate int64) int64 {
	return int64(d/time.Second)*rate + int64(d%time.Second)*rate/int64(time.Second)
}
