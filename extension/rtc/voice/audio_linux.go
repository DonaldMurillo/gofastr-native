//go:build linux && !android

package voice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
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
	return openedPulse(client, nil), nil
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
	device := openedPulse(client, stream)
	started := make(chan error, 1)
	go func() { started <- startPulsePlayback(stream) }()
	// Start waits for the server, also after it is gone. Its goroutine stays
	// then, but the call goes on and says why there is no sound.
	select {
	case err = <-started:
		if err != nil {
			err = fmt.Errorf("voice: start the speaker: %w", err)
		}
	case err = <-device.Lost():
	}
	if err != nil {
		_ = device.Close()
		return nil, err
	}
	return device, nil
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

// pulseDevice is a microphone or a speaker on a connection of its own.
type pulseDevice struct {
	client *pulse.Client
	// speaker is nil for a microphone.
	speaker *pulse.PlaybackStream
	lost    chan error
	closing chan struct{}
	close   func()
}

func openedPulse(client *pulse.Client, speaker *pulse.PlaybackStream) *pulseDevice {
	d := &pulseDevice{client: client, speaker: speaker, lost: make(chan error, 1), closing: make(chan struct{})}
	d.close = sync.OnceFunc(func() {
		close(d.closing)
		client.Close()
	})
	go d.watch()
	return d
}

// Close ends the connection, which releases the stream on the server.
func (d *pulseDevice) Close() error {
	d.close()
	return nil
}

func (d *pulseDevice) Lost() <-chan error { return d.lost }

// watch asks the server for a sign of life until the connection is over.
func (d *pulseDevice) watch() {
	for tries := 0; tries < 5; {
		err := d.client.RawRequest(&proto.GetServerInfo{}, &proto.GetServerInfoReply{})
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			select {
			case <-d.closing:
				tries++
			case <-time.After(2 * time.Second):
			}
			continue
		}
		// After an EOF the library closes the speaker's request channel
		// itself. After any other error it never does, and its goroutine would
		// keep the call in memory.
		if d.speaker != nil && !errors.Is(err, io.EOF) {
			d.speaker.Close()
		}
		select {
		case <-d.closing:
		default:
			d.lost <- fmt.Errorf("voice: the audio server stopped: %w", err)
		}
		return
	}
}
