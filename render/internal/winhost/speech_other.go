//go:build !windows

package winhost

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
)

// SpeechAvailable reports false off Windows.
func SpeechAvailable() bool { return false }

// SpeakText reports ErrSpeechUnavailable off Windows.
func SpeakText(context.Context, speech.Request) error { return ErrSpeechUnavailable }
