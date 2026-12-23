package voice_test

import (
	"math"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
)

// TestSystemAudio opens the real microphone and speaker for a second. It plays
// silence. Run it with VOICE_DEVICE_TEST=1 on a computer that has both.
func TestSystemAudio(t *testing.T) {
	if os.Getenv("VOICE_DEVICE_TEST") == "" {
		t.Skip("set VOICE_DEVICE_TEST=1 to use the real microphone and speaker")
	}
	before := runtime.NumGoroutine()
	var heard, played, loudest atomic.Int64
	microphone, err := voice.SystemAudio().Capture(func(pcm []int16) {
		heard.Add(int64(len(pcm)))
		for _, v := range pcm {
			loudest.Store(max(loudest.Load(), int64(math.Abs(float64(v)))))
		}
	})
	if err != nil {
		t.Errorf("microphone: %v", err)
	}
	speaker, err := voice.SystemAudio().Play(func(pcm []int16) {
		clear(pcm)
		played.Add(int64(len(pcm)))
	})
	if err != nil {
		t.Errorf("speaker: %v", err)
	}
	time.Sleep(2 * time.Second)
	if microphone != nil {
		if err := microphone.Close(); err != nil {
			t.Error(err)
		}
	}
	if speaker != nil {
		if err := speaker.Close(); err != nil {
			t.Error(err)
		}
	}
	after := heard.Load() + played.Load()
	time.Sleep(200 * time.Millisecond)
	if heard.Load()+played.Load() != after {
		t.Error("a device went on after it was closed")
	}
	for end := time.Now().Add(3 * time.Second); runtime.NumGoroutine() > before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("%d goroutines before the devices opened, %d after they closed", before, runtime.NumGoroutine())
			break
		}
	}
	t.Logf("2 seconds: %d samples heard, loudest %d, %d played", heard.Load(), loudest.Load(), played.Load())
	for name, n := range map[string]int64{"microphone": heard.Load(), "speaker": played.Load()} {
		if n < 1.6*voice.SampleRate || n > 2.6*voice.SampleRate {
			t.Errorf("%s moved %d samples in 2 seconds, want about %d", name, n, 2*voice.SampleRate)
		}
	}
}
