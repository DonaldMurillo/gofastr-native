package multitrack

import (
	"bytes"
	"encoding/binary"
	"math"
	"runtime"
	"testing"
)

// fmtOffset is where the fmt chunk's body starts in a wavFile: the RIFF
// header and the chunk header.
const fmtOffset = 12 + 8

func TestReadWAVReservesOnlyWhatItReads(t *testing.T) {
	// A 52-byte file whose data chunk claims almost 2 GiB.
	file := wavFile(formatPCM, 2, 16, []int16{1, 2, 3, 4})
	binary.LittleEndian.PutUint32(file[len(file)-12:], 0x7ffffff8)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	track, err := ReadWAV(bytes.NewReader(file))
	runtime.ReadMemStats(&after)
	if err != nil || track.Frames() != 2 {
		t.Fatalf("%v, %v", err, track)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
		t.Fatalf("reading 2 frames allocated %d MiB", grew>>20)
	}
}

func TestReadWAVStopsAtMaxSamples(t *testing.T) {
	defer func(limit int64) { maxSamples = limit }(maxSamples)
	maxSamples = 4
	track, err := ReadWAV(bytes.NewReader(wavFile(formatPCM, 2, 16, []int16{1, 2, 3, 4, 5, 6, 7, 8})))
	if err != nil || len(track.Samples) != 4 {
		t.Fatalf("%v, %v", err, track)
	}
}

func TestReadWAVKeepsWholeFrames(t *testing.T) {
	// The file ends one sample into its third frame.
	file := wavFile(formatPCM, 2, 16, []int16{1, -1, 2, -2, 3, -3})
	track, err := ReadWAV(bytes.NewReader(file[:len(file)-2]))
	if err != nil || len(track.Samples) != 4 {
		t.Fatalf("%v, %v", err, track)
	}
}

func TestReadWAVRejectsMalformedHeaders(t *testing.T) {
	valid := func() []byte { return wavFile(formatPCM, 2, 16, []int16{1, 2, 3, 4}) }
	patch := func(at int, value uint32) []byte {
		file := valid()
		binary.LittleEndian.PutUint32(file[at:], value)
		return file
	}
	notRIFF := valid()
	copy(notRIFF, "RIFX")
	notWAVE := valid()
	copy(notWAVE[8:], "AVI ")
	// A 2000-byte fmt chunk that is otherwise valid PCM.
	bigFmt := append([]byte(nil), valid()[:fmtOffset-4]...)
	bigFmt = binary.LittleEndian.AppendUint32(bigFmt, 2000)
	bigFmt = append(bigFmt, valid()[fmtOffset:fmtOffset+16]...)
	bigFmt = append(bigFmt, make([]byte, 2000-16)...)
	bigFmt = append(bigFmt, valid()[fmtOffset+16:]...)
	// An extensible format chunk too short for its sub-format GUID.
	shortExtensible := valid()
	binary.LittleEndian.PutUint16(shortExtensible[fmtOffset:], formatExtensible)
	bad := map[string][]byte{
		"RIFX header":            notRIFF,
		"not WAVE":               notWAVE,
		"14-byte fmt chunk":      patch(fmtOffset-4, 14),
		"2000-byte fmt chunk":    bigFmt,
		"short extensible chunk": shortExtensible,
		"4 kHz":                  patch(fmtOffset+4, 4000),
		"384 kHz":                patch(fmtOffset+4, 384000),
	}
	for name, file := range bad {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			if _, err := ReadWAV(bytes.NewReader(file)); err == nil {
				t.Errorf("%s: accepted", name)
			}
		}()
	}
	if _, err := ReadWAV(bytes.NewReader(valid())); err != nil {
		t.Fatalf("the unpatched file: %v", err)
	}
}

func TestTrackAndPeaksEdges(t *testing.T) {
	if f := (&Track{Samples: []int16{1, 2}}).Frames(); f != 0 {
		t.Fatalf("a track without channels has %d frames", f)
	}
	track := constant(1000, 1)
	if p := NewPeaks(track, 0); p.Bucket != DefaultBucket || p.Len() != 4 {
		t.Fatalf("default bucket: %d, %d buckets", p.Bucket, p.Len())
	}
	p := NewPeaks(track, 256)
	if lo, hi := p.Range(-3, 1); lo != 1.0/32768 || hi != 1.0/32768 {
		t.Fatalf("negative from: %v %v", lo, hi)
	}
}

func TestNewRejectsBadTracks(t *testing.T) {
	bad := map[string]*Track{
		"nil":        nil,
		"3 channels": {SampleRate: rate, Channels: 3, Samples: make([]int16, 9)},
		"0 Hz":       {SampleRate: 0, Channels: 2, Samples: make([]int16, 4)},
	}
	for name, track := range bad {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			if _, err := New(track); err == nil {
				t.Errorf("%s: accepted", name)
			}
		}()
	}
}

func TestSetPositionClampsToTheTracks(t *testing.T) {
	m, _ := New(constant(rate, 100))
	m.Play()
	render(m, 2000)
	m.SetPosition(-5)
	if got := m.Position(); got != 0 {
		t.Fatalf("seek to -5 reports %d", got)
	}
	render(m, 1000)
	if got := m.Position(); got >= 1000 {
		t.Fatalf("seek to -5 was ignored: at %d", got)
	}
	m.SetPosition(m.Frames() + 100)
	if got := m.Position(); got != m.Frames() {
		t.Fatalf("seek past the end reports %d of %d", got, m.Frames())
	}
}

func TestSeekToTheEndThenPlayRestarts(t *testing.T) {
	m, _ := New(constant(rate/10, 100))
	m.SetPosition(m.Frames())
	render(m, 10)
	m.Play()
	render(m, 100)
	if !m.Playing() || m.Position() != 100 {
		t.Fatalf("playing %v at %d, want a restart from 0", m.Playing(), m.Position())
	}
}

func TestRenderOddLengthAndClipping(t *testing.T) {
	m, _ := New(constant(rate, 32767), constant(rate, 32767), constant(rate, 32767), constant(rate, 32767))
	for i := range m.Tracks() {
		m.SetGain(i, MaxGain)
	}
	m.Play()
	render(m, rate/10)
	out := make([]float32, 2*100+1)
	for i := range out {
		out[i] = 7
	}
	m.Render(out)
	if out[len(out)-1] != 0 {
		t.Fatalf("odd trailing sample = %v", out[len(out)-1])
	}
	for i, s := range out[:len(out)-1] {
		if s != 1 {
			t.Fatalf("sample %d = %v, want clipped to 1", i, s)
		}
	}
	if got := m.Position(); got != rate/10+100 {
		t.Fatalf("an odd buffer advanced to %d", got)
	}
}

func TestSoloSelectsWhatIsHeard(t *testing.T) {
	m, _ := New(constant(rate, 1000), constant(rate, 3000))
	m.SetSolo(1, true)
	m.Play()
	render(m, rate/20)
	if got, want := render(m, 1)[0], float32(3000)/32768; got != want {
		t.Fatalf("soloed mix = %v, want only track 1 (%v)", got, want)
	}
}

func TestGainsTakeTheirTargetsWhilePaused(t *testing.T) {
	m, _ := New(constant(rate, 16384))
	m.SetMute(0, true)
	render(m, 10) // paused
	m.Play()
	for i, s := range render(m, 1000) {
		if s != 0 {
			t.Fatalf("sample %d = %v: the muted track ramped down after resuming", i, s)
		}
	}
}

func TestPositionNeverPassesTheEnd(t *testing.T) {
	m, _ := New(constant(1000, 1))
	clock := &fakeClock{}
	m.SetClock(clock)
	m.Play()
	render(m, 500)
	clock.played = 1_000_000 // a clock ahead of what was mixed
	if got := m.Position(); got > m.Frames() {
		t.Fatalf("position %d past %d frames", got, m.Frames())
	}
}

func TestClockSetAfterMixingCountsFromThen(t *testing.T) {
	m, _ := New(constant(rate*4, 100))
	first := &fakeClock{}
	m.SetClock(first)
	m.Play()
	for range 20 {
		render(m, 4096)
	}
	m.SetClock(nil)
	second := &fakeClock{}
	m.SetClock(second)
	render(m, 4096)
	second.played = 1000
	if got, want := m.Position(), int64(20*4096+1000); got != want {
		t.Fatalf("position %d, want %d", got, want)
	}
}

func TestConcurrentReadsDoNotShareABuffer(t *testing.T) {
	// Frame i of a coded track holds 1+i%20000, so each Read must return
	// consecutive values; another reader's frames in the buffer break the run.
	m, _ := New(coded(rate*4, 2, 1))
	m.Play()
	render(m, rate/50) // past the fade-in
	done := make(chan struct{})
	for range 4 {
		go func() {
			defer func() { done <- struct{}{} }()
			p := make([]byte, 8*256)
			for range 150 {
				m.Read(p)
				previous := -1
				for i := 0; i < len(p); i += 8 {
					v := int(math.Round(float64(math.Float32frombits(binary.LittleEndian.Uint32(p[i:]))) * 32768))
					if previous >= 0 && v != previous+1 && !(previous == 20000 && v == 1) {
						t.Errorf("%d after %d: a Read returned frames from two places", v, previous)
						return
					}
					previous = v
				}
			}
		}()
	}
	for range 4 {
		<-done
	}
}
