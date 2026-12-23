//go:build linux && !android

package voice

import (
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/jfreymuth/pulse"
)

type systemAudio struct{}

func (systemAudio) Capture(heard func([]int16)) (io.Closer, error) {
	client, err := pulse.NewClient(pulse.ClientApplicationName("Voice call"))
	if err != nil {
		return nil, fmt.Errorf("voice: no PulseAudio or PipeWire server: %w", err)
	}
	stream, err := client.NewRecord(pulse.Int16Writer(func(pcm []int16) (int, error) {
		heard(pcm)
		return len(pcm), nil
	}), pulse.RecordMono, pulse.RecordSampleRate(SampleRate), pulse.RecordBufferFragmentSize(FrameSamples*2))
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("voice: open the microphone: %w", err)
	}
	stream.Start()
	return closePulse(client, stream), nil
}

func (systemAudio) Play(fill func([]int16)) (io.Closer, error) {
	client, err := pulse.NewClient(pulse.ClientApplicationName("Voice call"))
	if err != nil {
		return nil, fmt.Errorf("voice: no PulseAudio or PipeWire server: %w", err)
	}
	stream, err := client.NewPlayback(pulse.Int16Reader(func(pcm []int16) (int, error) {
		fill(pcm)
		return len(pcm), nil
	}), pulse.PlaybackMono, pulse.PlaybackSampleRate(SampleRate), pulse.PlaybackLatency(0.06))
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("voice: open the speaker: %w", err)
	}
	stream.Start()
	return closePulse(client, stream), nil
}

func closePulse(client *pulse.Client, stream interface{ Close() }) io.Closer {
	var once sync.Once
	return closerFunc(func() error {
		once.Do(func() {
			// stream.Close waits for the server's reply. Closing the
			// connection ends the stream too, so do not wait long for one.
			cut := time.AfterFunc(500*time.Millisecond, client.Close)
			stream.Close()
			if cut.Stop() {
				client.Close()
			}
		})
		return nil
	})
}
