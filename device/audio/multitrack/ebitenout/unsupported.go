//go:build !darwin && !windows

package ebitenout

import (
	"errors"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
)

// Output streams a mixer to the default sound device.
type Output struct{}

// Open reports that this platform has no output yet. Linux would need
// Ebitengine's cgo ALSA backend.
func Open(*multitrack.Mixer) (*Output, error) {
	return nil, errors.New("ebitenout: sound output is available on macOS and Windows")
}

// Played returns zero.
func (*Output) Played() int64 { return 0 }

// Close does nothing.
func (*Output) Close() error { return nil }
