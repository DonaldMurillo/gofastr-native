package multitrack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
)

// MaxGain is the highest per-track gain, about +12 dB.
const MaxGain = 4

// Clock reports how many output frames a device has played since it was
// passed to SetClock. Outputs that buffer audio provide one so Position
// reports what is heard rather than what was last mixed.
type Clock interface {
	Played() int64
}

// Mixer mixes tracks of equal sample rate to interleaved stereo float32.
// All methods are safe to call from any goroutine. Each Render or Read call
// advances playback, so normally one output calls them.
type Mixer struct {
	rate     int
	frames   int64
	tracks   []*Track
	controls []control

	playing atomic.Bool
	ended   atomic.Bool
	seek    atomic.Int64 // pending seek target, or -1
	clock   atomic.Pointer[clockHolder]

	renderMu sync.Mutex
	frame    int64     // next frame to mix
	out      int64     // output frames produced
	gains    []float32 // current per-track gain, ramped toward the target
	targets  []float32
	fade     float32 // transport fade for play, pause and seek
	gainStep float32
	fadeStep float32
	moving   bool // whether the last output frame advanced the playhead

	readMu  sync.Mutex
	scratch []float32

	historyMu sync.Mutex
	history   [historySize]segment
	written   int     // segments ever written
	jump      segment // the most recent seek
	rendered  int64   // frame after the last Render, for outputs without a clock
}

type control struct {
	gain atomic.Uint64 // float64 bits
	mute atomic.Bool
	solo atomic.Bool
}

// clockHolder pairs a clock with the output frame count when it was set,
// since the clock counts from zero.
type clockHolder struct {
	Clock
	base int64
}

// segment maps output frames to track frames from out onward: the playhead
// is at frame at output frame out and advances one frame per output frame
// while moving.
type segment struct {
	out, frame int64
	moving     bool
}

const historySize = 128

// New returns a paused mixer at frame zero. All tracks must share a sample
// rate. Mono tracks play in both channels. Shorter tracks are padded with
// silence to the longest one, since stem separators can differ by a few
// frames.
func New(tracks ...*Track) (*Mixer, error) {
	m := &Mixer{
		tracks: tracks, controls: make([]control, len(tracks)),
		gains: make([]float32, len(tracks)), targets: make([]float32, len(tracks)),
	}
	for i, t := range tracks {
		if t == nil || t.Frames() == 0 || (t.Channels != 1 && t.Channels != 2) {
			return nil, fmt.Errorf("multitrack: track %d is empty or has an unsupported channel count", i)
		}
		if i == 0 {
			m.rate = t.SampleRate
		} else if t.SampleRate != m.rate {
			return nil, fmt.Errorf("multitrack: track %d is %d Hz, but track 0 is %d Hz", i, t.SampleRate, m.rate)
		}
		m.frames = max(m.frames, t.Frames())
		m.controls[i].gain.Store(math.Float64bits(1))
		m.gains[i] = 1
	}
	if m.rate <= 0 {
		// Also the case with no tracks.
		return nil, errors.New("multitrack: no tracks or invalid sample rate")
	}
	// A full gain change takes 10 ms; play, pause and seek fade over 5 ms.
	m.gainStep = 100 / float32(m.rate)
	m.fadeStep = 200 / float32(m.rate)
	m.seek.Store(-1)
	m.history[0] = segment{}
	m.written = 1
	return m, nil
}

// SampleRate returns the tracks' sample rate.
func (m *Mixer) SampleRate() int { return m.rate }

// Frames returns the length of the longest track.
func (m *Mixer) Frames() int64 { return m.frames }

// Tracks returns the number of tracks.
func (m *Mixer) Tracks() int { return len(m.tracks) }

// Track returns track i.
func (m *Mixer) Track(i int) *Track { return m.tracks[i] }

// SetClock makes Position follow c, which counts from the output frames
// mixed so far. Pass nil to report mixed frames.
func (m *Mixer) SetClock(c Clock) {
	if c == nil {
		m.clock.Store(nil)
		return
	}
	m.renderMu.Lock()
	defer m.renderMu.Unlock()
	m.clock.Store(&clockHolder{Clock: c, base: m.out})
}

// Play starts or resumes playback. At the end it starts again from zero.
func (m *Mixer) Play() {
	if m.ended.Load() {
		m.SetPosition(0)
	}
	m.playing.Store(true)
}

// Pause stops playback after a short fade.
func (m *Mixer) Pause() { m.playing.Store(false) }

// Playing reports whether playback is requested and has not reached the end.
func (m *Mixer) Playing() bool { return m.playing.Load() }

// SetPosition moves the playhead to frame, clamped to the tracks. While playing it
// fades out, jumps and fades back in.
func (m *Mixer) SetPosition(frame int64) {
	m.ended.Store(false)
	m.seek.Store(max(0, min(m.frames, frame)))
}

// SetGain sets track i's linear gain, clamped to [0, MaxGain].
func (m *Mixer) SetGain(i int, gain float64) {
	if math.IsNaN(gain) {
		gain = 0
	}
	m.controls[i].gain.Store(math.Float64bits(max(0, min(MaxGain, gain))))
}

// Gain returns track i's linear gain.
func (m *Mixer) Gain(i int) float64 { return math.Float64frombits(m.controls[i].gain.Load()) }

// SetMute mutes or unmutes track i. A muted track stays silent even when
// soloed.
func (m *Mixer) SetMute(i int, mute bool) { m.controls[i].mute.Store(mute) }

// Muted reports whether track i is muted.
func (m *Mixer) Muted(i int) bool { return m.controls[i].mute.Load() }

// SetSolo solos or unsolos track i. While any track is soloed, only soloed
// tracks are heard.
func (m *Mixer) SetSolo(i int, solo bool) { m.controls[i].solo.Store(solo) }

// Soloed reports whether track i is soloed.
func (m *Mixer) Soloed(i int) bool { return m.controls[i].solo.Load() }

// Audible reports whether track i is heard under the current mute and solo
// settings, ignoring its gain.
func (m *Mixer) Audible(i int) bool {
	if m.controls[i].mute.Load() {
		return false
	}
	return m.controls[i].solo.Load() || !m.anySolo()
}

func (m *Mixer) anySolo() bool {
	for i := range m.controls {
		if m.controls[i].solo.Load() {
			return true
		}
	}
	return false
}

// Position returns the frame being heard: the mixed frame minus what the
// output's clock says is still buffered. A pending seek reports its target.
func (m *Mixer) Position() int64 {
	if target := m.seek.Load(); target >= 0 {
		return target
	}
	holder := m.clock.Load()
	m.historyMu.Lock()
	defer m.historyMu.Unlock()
	if holder == nil {
		return m.rendered
	}
	played := holder.base + holder.Played()
	if played < m.jump.out {
		// The output has not reached the last seek yet; show its target
		// rather than the frames before it.
		return m.jump.frame
	}
	oldest := max(0, m.written-historySize)
	for i := m.written - 1; i >= oldest; i-- {
		s := m.history[i%historySize]
		if s.out <= played || i == oldest {
			if !s.moving || played < s.out {
				return s.frame
			}
			return min(m.frames, s.frame+played-s.out)
		}
	}
	return m.rendered
}

func (m *Mixer) mark(moving, jumped bool) {
	m.historyMu.Lock()
	s := segment{out: m.out, frame: m.frame, moving: moving}
	m.history[m.written%historySize] = s
	m.written++
	if jumped {
		m.jump = s
	}
	m.historyMu.Unlock()
}

// Render fills dst with interleaved stereo frames. len(dst) should be even;
// a trailing odd sample is set to zero. Render never blocks on the controls
// and always fills dst, with silence while paused.
func (m *Mixer) Render(dst []float32) {
	m.renderMu.Lock()
	defer m.renderMu.Unlock()
	if len(dst)%2 == 1 {
		dst[len(dst)-1] = 0
		dst = dst[:len(dst)-1]
	}
	targets := m.targets
	anySolo := m.anySolo()
	for i := range m.controls {
		c := &m.controls[i]
		targets[i] = 0
		if !c.mute.Load() && (!anySolo || c.solo.Load()) {
			targets[i] = float32(math.Float64frombits(c.gain.Load()))
		}
	}
	playing := m.playing.Load()
	target := m.seek.Load()
	for f := 0; f < len(dst); f += 2 {
		if target >= 0 && m.fade == 0 {
			m.frame = target
			m.seek.CompareAndSwap(target, -1)
			target = -1
			m.ended.Store(m.frame >= m.frames)
			m.mark(false, true)
			m.moving = false
		}
		if m.frame >= m.frames && playing {
			playing = false
			m.playing.Store(false)
			m.ended.Store(true)
		}
		want := float32(0)
		if playing && target < 0 {
			want = 1
		}
		m.fade = approach(m.fade, want, m.fadeStep)
		moving := m.fade > 0 && m.frame < m.frames
		if moving != m.moving {
			m.mark(moving, false)
			m.moving = moving
		}
		if !moving {
			dst[f], dst[f+1] = 0, 0
			m.out++
			continue
		}
		var left, right float32
		for i, t := range m.tracks {
			m.gains[i] = approach(m.gains[i], targets[i], m.gainStep)
			g := m.gains[i] * m.fade
			if g == 0 || m.frame >= t.Frames() {
				continue
			}
			if t.Channels == 2 {
				left += g * float32(t.Samples[2*m.frame]) / 32768
				right += g * float32(t.Samples[2*m.frame+1]) / 32768
			} else {
				s := g * float32(t.Samples[m.frame]) / 32768
				left += s
				right += s
			}
		}
		dst[f], dst[f+1] = clip(left), clip(right)
		m.frame++
		m.out++
	}
	// Nothing is heard while paused, so gains take their targets at once
	// and resuming does not ramp from a stale value.
	if !m.moving {
		for i := range m.gains {
			m.gains[i] = targets[i]
		}
	}
	m.historyMu.Lock()
	m.rendered = m.frame
	m.historyMu.Unlock()
}

// Read implements io.Reader for outputs that take a byte stream: little-
// endian float32, two channels. It fills whole frames and never returns an
// error, so the stream does not end while paused.
func (m *Mixer) Read(p []byte) (int, error) {
	n := len(p) / 8 * 2
	m.readMu.Lock()
	defer m.readMu.Unlock()
	if cap(m.scratch) < n {
		m.scratch = make([]float32, n)
	}
	buffer := m.scratch[:n]
	m.Render(buffer)
	for i, s := range buffer {
		binary.LittleEndian.PutUint32(p[4*i:], math.Float32bits(s))
	}
	return 4 * n, nil
}

func approach(value, target, step float32) float32 {
	switch {
	case value < target:
		return min(target, value+step)
	case value > target:
		return max(target, value-step)
	}
	return value
}

func clip(s float32) float32 { return max(-1, min(1, s)) }
