//go:build darwin || windows

// Package ebitenout plays a multitrack.Mixer through Ebitengine's audio
// package (oto): Core Audio on macOS and WASAPI on Windows, without cgo.
//
// Ebitengine opens the sound device on the first update of its game loop,
// so audio starts once a window is running (render/desktop or
// ebiten.RunGame). Ebitengine allows one audio context per process, at one
// sample rate.
package ebitenout

import (
	"time"

	"github.com/hajimehoshi/ebiten/v2/audio"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
)

// BufferSize is the player's buffer. Smaller buffers make controls feel
// faster but risk dropouts when the process is busy.
const BufferSize = 40 * time.Millisecond

// Output streams a mixer to the default sound device.
type Output struct {
	mixer  *multitrack.Mixer
	player *audio.Player
	rate   int64
	lease  *lease
}

// Open starts streaming m and makes m.Position follow what the device has
// played. The mixer stays paused until m.Play. A mixer takes one output at a
// time; Close stops the stream so another can open.
func Open(m *multitrack.Mixer) (*Output, error) {
	ctx, rate := audio.CurrentContext(), 0
	if ctx != nil {
		rate = ctx.SampleRate()
	}
	lease, err := claim(m, rate)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = audio.NewContext(m.SampleRate())
	}
	player, err := ctx.NewPlayerF32(m)
	if err != nil {
		lease.end(func() error { return nil })
		return nil, err
	}
	player.SetBufferSize(BufferSize)
	o := &Output{mixer: m, player: player, rate: int64(m.SampleRate()), lease: lease}
	m.SetClock(o)
	player.Play()
	return o, nil
}

// Played returns the frames the device has played since Open.
func (o *Output) Played() int64 {
	return frames(o.player.Position(), o.rate)
}

// Close stops the stream. The mixer keeps its position and reports mixed
// frames until another output opens. Later calls do nothing.
func (o *Output) Close() error {
	return o.lease.end(func() error {
		o.mixer.SetClock(nil)
		return o.player.Close()
	})
}
