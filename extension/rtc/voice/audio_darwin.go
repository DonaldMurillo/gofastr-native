//go:build darwin && !ios

package voice

import (
	"fmt"
	"io"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	audioFormatLinearPCM = 0x6C70636D // 'lpcm'
	audioFlagsInt16      = 4 | 8      // signed integer, packed
	queueBuffers         = 3
)

type streamFormat struct {
	rate                                    float64
	id, flags, packetBytes, packetFrames    uint32
	frameBytes, channels, bitsPerChannel, _ uint32
}

type queueBuffer struct {
	capacity uint32
	data     unsafe.Pointer
	size     uint32
}

var queues = struct {
	once sync.Once
	err  error

	newInput, newOutput     func(format *streamFormat, callback, user, runLoop, mode uintptr, flags uint32, queue *uintptr) int32
	allocate                func(queue uintptr, bytes uint32, buffer **queueBuffer) int32
	enqueue                 func(queue uintptr, buffer *queueBuffer, packets uint32, descriptions uintptr) int32
	start                   func(queue, at uintptr) int32
	stop, dispose           func(queue uintptr, now bool) int32
	inputDone, outputNeeded uintptr

	mu   sync.Mutex
	next uintptr
	open map[uintptr]func(queue uintptr, buffer *queueBuffer)
}{open: map[uintptr]func(uintptr, *queueBuffer){}}

func loadQueues() error {
	queues.once.Do(func() {
		lib, err := purego.Dlopen("/System/Library/Frameworks/AudioToolbox.framework/AudioToolbox", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			queues.err = fmt.Errorf("voice: load AudioToolbox: %w", err)
			return
		}
		purego.RegisterLibFunc(&queues.newInput, lib, "AudioQueueNewInput")
		purego.RegisterLibFunc(&queues.newOutput, lib, "AudioQueueNewOutput")
		purego.RegisterLibFunc(&queues.allocate, lib, "AudioQueueAllocateBuffer")
		purego.RegisterLibFunc(&queues.enqueue, lib, "AudioQueueEnqueueBuffer")
		purego.RegisterLibFunc(&queues.start, lib, "AudioQueueStart")
		purego.RegisterLibFunc(&queues.stop, lib, "AudioQueueStop")
		purego.RegisterLibFunc(&queues.dispose, lib, "AudioQueueDispose")
		queues.inputDone = purego.NewCallback(func(user, queue uintptr, buffer *queueBuffer, _ uintptr, _ uint32, _ uintptr) {
			queueCallback(user, queue, buffer)
		})
		queues.outputNeeded = purego.NewCallback(func(user, queue uintptr, buffer *queueBuffer) {
			queueCallback(user, queue, buffer)
		})
	})
	return queues.err
}

func queueCallback(user, queue uintptr, buffer *queueBuffer) {
	queues.mu.Lock()
	ready := queues.open[user]
	queues.mu.Unlock()
	if ready != nil {
		ready(queue, buffer)
	}
}

type systemAudio struct{}

func (systemAudio) Capture(heard func([]int16)) (io.Closer, error) {
	if err := loadQueues(); err != nil {
		return nil, err
	}
	return openQueue("open the microphone", queues.newInput, queues.inputDone, false, func(queue uintptr, buffer *queueBuffer) {
		if n := buffer.size / 2; n > 0 {
			heard(unsafe.Slice((*int16)(buffer.data), n))
		}
		queues.enqueue(queue, buffer, 0, 0)
	})
}

func (systemAudio) Play(fill func([]int16)) (io.Closer, error) {
	if err := loadQueues(); err != nil {
		return nil, err
	}
	return openQueue("open the speaker", queues.newOutput, queues.outputNeeded, true, func(queue uintptr, buffer *queueBuffer) {
		fill(unsafe.Slice((*int16)(buffer.data), FrameSamples))
		buffer.size = FrameSamples * 2
		queues.enqueue(queue, buffer, 0, 0)
	})
}

func openQueue(what string, create func(*streamFormat, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32, callback uintptr, output bool, ready func(uintptr, *queueBuffer)) (io.Closer, error) {
	queues.mu.Lock()
	queues.next++
	user := queues.next
	queues.open[user] = ready
	queues.mu.Unlock()
	forget := func() {
		queues.mu.Lock()
		delete(queues.open, user)
		queues.mu.Unlock()
	}
	format := streamFormat{rate: SampleRate, id: audioFormatLinearPCM, flags: audioFlagsInt16, packetBytes: 2, packetFrames: 1, frameBytes: 2, channels: 1, bitsPerChannel: 16}
	var queue uintptr
	if status := create(&format, callback, user, 0, 0, 0, &queue); status != 0 {
		forget()
		return nil, fmt.Errorf("voice: %s: audio error %d", what, status)
	}
	fail := func(status int32) (io.Closer, error) {
		forget()
		queues.dispose(queue, true)
		return nil, fmt.Errorf("voice: %s: audio error %d", what, status)
	}
	for range queueBuffers {
		var buffer *queueBuffer
		if status := queues.allocate(queue, FrameSamples*2, &buffer); status != 0 {
			return fail(status)
		}
		if output {
			ready(queue, buffer)
		} else if status := queues.enqueue(queue, buffer, 0, 0); status != 0 {
			return fail(status)
		}
	}
	if status := queues.start(queue, 0); status != 0 {
		return fail(status)
	}
	var once sync.Once
	return closerFunc(func() error {
		once.Do(func() {
			forget()
			queues.stop(queue, true)
			queues.dispose(queue, true)
		})
		return nil
	}), nil
}
