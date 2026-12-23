package voice

import (
	"fmt"
	"io"
	"runtime"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm                       = windows.NewLazySystemDLL("winmm.dll")
	procWaveInOpen              = winmm.NewProc("waveInOpen")
	procWaveInPrepare           = winmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepare         = winmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer         = winmm.NewProc("waveInAddBuffer")
	procWaveInStart             = winmm.NewProc("waveInStart")
	procWaveInReset             = winmm.NewProc("waveInReset")
	procWaveInClose             = winmm.NewProc("waveInClose")
	procWaveOutOpen             = winmm.NewProc("waveOutOpen")
	procWaveOutPrepare          = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepare        = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutWrite            = winmm.NewProc("waveOutWrite")
	procWaveOutReset            = winmm.NewProc("waveOutReset")
	procWaveOutClose            = winmm.NewProc("waveOutClose")
	waveMapper                  = uintptr(0xFFFFFFFF)
	waveBuffers                 = 4
	callbackEvent               = uintptr(0x00050000)
	waveHeaderDone       uint32 = 1
)

type waveFormat struct {
	tag, channels      uint16
	rate, bytesPerSec  uint32
	blockAlign, bits   uint16
	extra, structAlign uint16
}

type waveHeader struct {
	data             uintptr
	length, recorded uint32
	user             uintptr
	flags, loops     uint32
	next, reserved   uintptr
}

type waveBlock struct {
	header waveHeader
	pcm    [FrameSamples]int16
}

type systemAudio struct{}

func monoFormat() *waveFormat {
	return &waveFormat{tag: 1, channels: 1, rate: SampleRate, bytesPerSec: SampleRate * 2, blockAlign: 2, bits: 16}
}

// waveCall keeps pointer arguments valid while Find loads the DLL and Call
// passes them to Windows.
//
//go:uintptrescapes
func waveCall(what string, proc *windows.LazyProc, args ...uintptr) error {
	if err := proc.Find(); err != nil {
		return fmt.Errorf("voice: %s: %w", what, err)
	}
	r, _, _ := proc.Call(args...)
	switch r {
	case 0:
		return nil
	case 2, 6:
		return fmt.Errorf("voice: %s: no device is connected", what)
	case 4:
		return fmt.Errorf("voice: %s: another program is using the device", what)
	case 1:
		return fmt.Errorf("voice: %s: the device is unavailable, or Windows blocks access to it in the privacy settings", what)
	}
	return fmt.Errorf("voice: %s: wave error %d", what, r)
}

// The device reads and writes the blocks, so they stay pinned until it has
// let go of them.
func waveBlocks(pin *runtime.Pinner) []*waveBlock {
	blocks := make([]*waveBlock, waveBuffers)
	for i := range blocks {
		b := new(waveBlock)
		pin.Pin(b)
		b.header.data = uintptr(unsafe.Pointer(&b.pcm[0]))
		b.header.length = uint32(len(b.pcm) * 2)
		blocks[i] = b
	}
	return blocks
}

const waveHeaderSize = unsafe.Sizeof(waveHeader{})

func (systemAudio) Capture(heard func([]int16)) (io.Closer, error) {
	return openWave(waveDevice{
		what: "open the microphone", open: procWaveInOpen, prepare: procWaveInPrepare, unprepare: procWaveInUnprepare,
		queue: procWaveInAddBuffer, start: procWaveInStart, reset: procWaveInReset, close: procWaveInClose,
		done: func(b *waveBlock) { heard(b.pcm[:min(int(b.header.recorded/2), len(b.pcm))]) },
	})
}

func (systemAudio) Play(fill func([]int16)) (io.Closer, error) {
	return openWave(waveDevice{
		what: "open the speaker", open: procWaveOutOpen, prepare: procWaveOutPrepare, unprepare: procWaveOutUnprepare,
		queue: procWaveOutWrite, reset: procWaveOutReset, close: procWaveOutClose,
		done: func(b *waveBlock) { fill(b.pcm[:]) },
	})
}

type waveDevice struct {
	what                                                 string
	open, prepare, unprepare, queue, start, reset, close *windows.LazyProc
	done                                                 func(*waveBlock)
}

func openWave(d waveDevice) (io.Closer, error) {
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return nil, fmt.Errorf("voice: %s: %w", d.what, err)
	}
	var handle uintptr
	format := monoFormat()
	if err := waveCall(d.what, d.open, uintptr(unsafe.Pointer(&handle)), waveMapper, uintptr(unsafe.Pointer(format)), uintptr(event), 0, callbackEvent); err != nil {
		_ = windows.CloseHandle(event)
		return nil, err
	}
	pin := new(runtime.Pinner)
	blocks := waveBlocks(pin)
	release := func() {
		_, _, _ = d.reset.Call(handle)
		for _, b := range blocks {
			_, _, _ = d.unprepare.Call(handle, uintptr(unsafe.Pointer(&b.header)), waveHeaderSize)
		}
		_, _, _ = d.close.Call(handle)
		_ = windows.CloseHandle(event)
		pin.Unpin()
	}
	for _, b := range blocks {
		if err = waveCall(d.what, d.prepare, handle, uintptr(unsafe.Pointer(&b.header)), waveHeaderSize); err == nil {
			err = waveCall(d.what, d.queue, handle, uintptr(unsafe.Pointer(&b.header)), waveHeaderSize)
		}
		if err != nil {
			release()
			return nil, err
		}
	}
	if d.start != nil {
		if err := waveCall(d.what, d.start, handle); err != nil {
			release()
			return nil, err
		}
	}
	var stopping atomic.Bool
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer release()
		for next := 0; !stopping.Load(); {
			b := blocks[next]
			if atomic.LoadUint32(&b.header.flags)&waveHeaderDone == 0 {
				_, _ = windows.WaitForSingleObject(event, 200)
				continue
			}
			d.done(b)
			if r, _, _ := d.queue.Call(handle, uintptr(unsafe.Pointer(&b.header)), waveHeaderSize); r != 0 {
				return
			}
			next = (next + 1) % len(blocks)
		}
	}()
	return closerFunc(func() error {
		if !stopping.Swap(true) {
			_ = windows.SetEvent(event)
		}
		<-finished
		return nil
	}), nil
}
