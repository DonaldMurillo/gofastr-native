//go:build linux && !android

package voice

import (
	"fmt"
	"io"
	"runtime"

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
	return closePulse(client), nil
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
	if err := startPulsePlayback(stream); err != nil {
		client.Close()
		return nil, fmt.Errorf("voice: start the speaker: %w", err)
	}
	return closePulse(client), nil
}

func startPulsePlayback(stream *pulse.PlaybackStream) (err error) {
	defer func() {
		if value := recover(); value != nil {
			// PulseAudio can disconnect between Start's initial request and
			// its send on the request channel closed by the library reader.
			if failure, ok := value.(runtime.Error); ok && failure.Error() == "send on closed channel" {
				err = pulse.ErrConnectionClosed
				return
			}
			panic(value)
		}
	}()
	stream.Start()
	return nil
}

func closePulse(client *pulse.Client) io.Closer {
	return closerFunc(func() error {
		// Each device has its own connection. Closing it releases the stream
		// server-side and lets the library reader close its request channel.
		client.Close()
		return nil
	})
}
