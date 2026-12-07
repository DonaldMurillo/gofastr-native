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
	"fmt"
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
}

// Open starts streaming m and makes m.Position follow what the device has
// played. The mixer stays paused until m.Play. Close stops the stream.
func Open(m *multitrack.Mixer) (*Output, error) {
	ctx := audio.CurrentContext()
	if ctx == nil {
		ctx = audio.NewContext(m.SampleRate())
	} else if ctx.SampleRate() != m.SampleRate() {
		return nil, fmt.Errorf("ebitenout: the audio context runs at %d Hz, but the tracks are %d Hz", ctx.SampleRate(), m.SampleRate())
	}
	player, err := ctx.NewPlayerF32(m)
	if err != nil {
		return nil, err
	}
	player.SetBufferSize(BufferSize)
	o := &Output{mixer: m, player: player, rate: int64(m.SampleRate())}
	m.SetClock(o)
	player.Play()
	return o, nil
}

// Played returns the frames the device has played since Open.
func (o *Output) Played() int64 {
	return int64(o.player.Position()) * o.rate / int64(time.Second)
}

// Close stops the stream. The mixer keeps its position and reports mixed
// frames until another output opens.
func (o *Output) Close() error {
	o.mixer.SetClock(nil)
	return o.player.Close()
}
