//go:build !windows && (!darwin || ios) && (!linux || android)

package voice

import "io"

type systemAudio struct{}

func (systemAudio) Capture(func([]int16)) (io.Closer, error) { return nil, ErrNoAudio }
func (systemAudio) Play(func([]int16)) (io.Closer, error)    { return nil, ErrNoAudio }
