package voice

import (
	"errors"
	"io"
)

const (
	// SampleRate is the rate of all audio in this package, in Hz.
	SampleRate = 8000
	// FrameSamples is one 20 ms block.
	FrameSamples = SampleRate / 50
)

// ErrNoAudio means this system has no audio support in this package.
var ErrNoAudio = errors.New("voice: no audio support on this system")

// Audio opens the microphone and the speaker. Samples are 16-bit mono at
// SampleRate. The functions run on the device's own goroutine or thread and
// must return within a few milliseconds.
//
// A device that can stop on its own may also have a Lost() <-chan error method.
// The call closes the device on its first error and shows that error in State.
type Audio interface {
	// Capture calls heard with new microphone samples until it is closed. The
	// slice is only valid during the call.
	Capture(heard func([]int16)) (io.Closer, error)
	// Play calls fill for each block the speaker needs until it is closed.
	// fill must write every sample.
	Play(fill func([]int16)) (io.Closer, error)
}

// SystemAudio uses the default microphone and speaker: the wave API on
// Windows, Audio Queue Services on macOS, and PulseAudio or PipeWire on Linux.
// On macOS the terminal program that runs the app asks for the microphone.
func SystemAudio() Audio { return systemAudio{} }

type closerFunc func() error

func (f closerFunc) Close() error { return f() }
