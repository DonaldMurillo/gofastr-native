package winhost

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"golang.org/x/sys/windows"
)

func TestWindowsSpeechProbeAndCOMApartmentSafety(t *testing.T) {
	available := SpeechAvailable()
	t.Logf("SAPI5 SpeechAvailable = %t", available)

	for _, tc := range []struct {
		name  string
		flags uint32
	}{
		{"STA_RPC_E_CHANGED_MODE", windows.COINIT_APARTMENTTHREADED | windows.COINIT_DISABLE_OLE1DDE},
		{"MTA_S_FALSE", windows.COINIT_MULTITHREADED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				err := windows.CoInitializeEx(0, tc.flags)
				if err != nil && err != syscall.Errno(windows.S_FALSE) {
					done <- err
					return
				}
				defer windows.CoUninitialize()
				if got := SpeechAvailable(); got != available {
					done <- errors.New("SpeechAvailable disagreed under existing COM apartment")
					return
				}
				if available {
					err = withSpeechCOM(func() error {
						engine, err := openSAPISpeechEngine()
						if err != nil {
							return err
						}
						defer engine.Close()
						voices, err := engine.Voices()
						if err != nil {
							return err
						}
						if len(voices) == 0 {
							return errors.New("SAPI5 reported available default voice but zero enumerated voices")
						}
						return nil
					})
					if err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWindowsSpeakTextCancelledAndUnsupported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SpeakText(ctx, speech.Request{Operation: speech.Speak, Text: "Hello"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled SpeakText = %v, want context.Canceled", err)
	}
	if err := SpeakText(context.Background(), speech.Request{Operation: speech.Recognize}); !errors.Is(err, ErrSpeechUnavailable) {
		t.Fatalf("Recognize SpeakText = %v, want ErrSpeechUnavailable", err)
	}
	if SpeechAvailable() {
		// An unassigned BCP 47 primary language subtag ("qaa") must settle as unsupported
		// without opening audio output.
		if err := SpeakText(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello", Language: "qaa"}); !errors.Is(err, ErrSpeechLanguageUnsupported) {
			t.Fatalf("unmatched language SpeakText = %v, want ErrSpeechLanguageUnsupported", err)
		}
	}
}
