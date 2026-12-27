package multitrack

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

const rate = 44100

func wavFile(format, channels, bits int, samples []int16, extra ...[]byte) []byte {
	var fmtChunk bytes.Buffer
	le := binary.LittleEndian
	binary.Write(&fmtChunk, le, uint16(format))
	binary.Write(&fmtChunk, le, uint16(channels))
	binary.Write(&fmtChunk, le, uint32(rate))
	binary.Write(&fmtChunk, le, uint32(rate*channels*bits/8))
	binary.Write(&fmtChunk, le, uint16(channels*bits/8))
	binary.Write(&fmtChunk, le, uint16(bits))
	if format == formatExtensible {
		binary.Write(&fmtChunk, le, uint16(22))
		binary.Write(&fmtChunk, le, uint16(bits))
		binary.Write(&fmtChunk, le, uint32(3))
		binary.Write(&fmtChunk, le, uint16(formatPCM))
		fmtChunk.Write(make([]byte, 14))
	}
	var body bytes.Buffer
	body.WriteString("WAVE")
	chunk := func(id string, data []byte) {
		body.WriteString(id)
		binary.Write(&body, le, uint32(len(data)))
		body.Write(data)
		if len(data)%2 == 1 {
			body.WriteByte(0)
		}
	}
	chunk("fmt ", fmtChunk.Bytes())
	for _, e := range extra {
		chunk(string(e[:4]), e[4:])
	}
	var data bytes.Buffer
	binary.Write(&data, le, samples)
	chunk("data", data.Bytes())
	var file bytes.Buffer
	file.WriteString("RIFF")
	binary.Write(&file, le, uint32(body.Len()))
	file.Write(body.Bytes())
	return file.Bytes()
}

func TestReadWAV(t *testing.T) {
	samples := []int16{1, -1, 2, -2, 3, -3}
	for _, format := range []int{formatPCM, formatExtensible} {
		file := wavFile(format, 2, 16, samples, []byte("LISTabc"))
		track, err := ReadWAV(bytes.NewReader(file))
		mustErrf(t, err, "format %d", format)
		mustErrIf(t, track.Channels != 2 || track.SampleRate != rate || track.Frames() != 3 || track.Samples[5] != -3, "format %d: got %+v", format, track)
	}
	truncated := wavFile(formatPCM, 2, 16, samples)
	truncated = truncated[:len(truncated)-3]
	track, err := ReadWAV(bytes.NewReader(truncated))
	mustErrIf(t, err != nil || track.Frames() != 2, "truncated file: %v, %v frames", err, track)
	bad := map[string][]byte{
		"not RIFF":      []byte("RIFX0000WAVEfmt "),
		"24-bit":        wavFile(formatPCM, 2, 24, samples),
		"three channel": wavFile(formatPCM, 3, 16, samples),
		"float":         wavFile(3, 2, 16, samples),
		"no data":       wavFile(formatPCM, 2, 16, nil)[:36],
		"empty data":    wavFile(formatPCM, 2, 16, nil),
	}
	dataFirst := wavFile(formatPCM, 1, 16, samples)
	dataFirst = append(append(dataFirst[:12:12], dataFirst[36:]...), dataFirst[12:36]...)
	bad["data first"] = dataFirst
	for name, file := range bad {
		if track, err := ReadWAV(bytes.NewReader(file)); err == nil || track != nil {
			t.Errorf("%s: got %v, %v; want only an error", name, track, err)
		}
	}
}

func TestLoadWAVNamesTrack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lead vocal.wav")
	mustErr(t, os.WriteFile(path, wavFile(formatPCM, 1, 16, []int16{5, 6}), 0o600))
	track, err := LoadWAV(path)
	mustErrIf(t, err != nil || track.Name != "lead vocal" || track.Channels != 1, "%v %+v", err, track)
}

func coded(frames int, channels int, sign int16) *Track {
	t := &Track{SampleRate: rate, Channels: channels, Samples: make([]int16, frames*channels)}
	for i := range frames {
		v := sign * int16(1+i%20000)
		for c := range channels {
			t.Samples[i*channels+c] = v
		}
	}
	return t
}

func constant(frames int, value int16) *Track {
	t := &Track{SampleRate: rate, Channels: 2, Samples: make([]int16, frames*2)}
	for i := range t.Samples {
		t.Samples[i] = value
	}
	return t
}

func render(m *Mixer, frames int) []float32 {
	out := make([]float32, 2*frames)
	m.Render(out)
	return out
}

func TestTracksStaySampleAccurateAcrossSeeksAndPauses(t *testing.T) {
	a, b := coded(rate*3, 2, 1), coded(rate*3, 1, -1)
	m, err := New(a, b)
	mustErr(t, err)
	m.Play()
	steps := []func(){
		func() { m.SetPosition(12345) },
		m.Pause,
		func() { m.SetPosition(777) },
		m.Play,
		func() { m.SetPosition(rate * 2) },
		func() { m.SetPosition(1) },
	}
	for i, step := range steps {
		step()
		for j, s := range render(m, 997+i*311) {
			mustErrIf(t, s != 0, "step %d sample %d: tracks drifted (%v)", i, j, s)
		}
	}
	m.SetMute(1, true)
	m.SetPosition(5000)
	render(m, rate/50)
	position := m.Position()
	out := render(m, 100)
	for k := range 100 {
		want := float32(1+(position+int64(k))%20000) / 32768
		if out[2*k] != want || out[2*k+1] != want {
			t.Fatalf("frame %d: got %v, want %v", k, out[2*k], want)
		}
	}
}

func maxStep(out []float32) float64 {
	var worst float64
	for i := 2; i < len(out); i++ {
		worst = max(worst, math.Abs(float64(out[i]-out[i-2])))
	}
	return worst
}

func TestChangesRampWithoutClicks(t *testing.T) {
	// A constant signal makes any step in the output come from a gain or
	// transport change, which must be spread over the ramp.
	const level = 16384 // 0.5
	m, err := New(constant(rate*2, level), constant(rate*2, level))
	mustErr(t, err)
	bound := 0.5*float64(2*m.gainStep+(MaxGain+1)*m.fadeStep) + 1e-6
	var out []float32
	m.Play()
	actions := []func(){
		func() { m.SetMute(0, true) },
		func() { m.SetSolo(1, true) },
		func() { m.SetSolo(0, true); m.SetMute(0, false) },
		func() { m.SetGain(1, 0.1) },
		func() { m.SetGain(0, MaxGain) },
		func() { m.SetPosition(rate) },
		m.Pause,
		m.Play,
		func() { m.SetSolo(0, false); m.SetSolo(1, false) },
	}
	for _, action := range actions {
		action()
		out = append(out, render(m, rate/20)...)
	}
	if worst := maxStep(out); worst > bound {
		t.Fatalf("largest step %.5f exceeds ramp bound %.5f", worst, bound)
	}
	if worst := maxStep(out); worst == 0 {
		t.Fatal("the mix never changed")
	}
}

func TestMuteAndSoloRules(t *testing.T) {
	m, _ := New(constant(10, 1), constant(10, 1), constant(10, 1))
	m.SetSolo(1, true)
	m.SetSolo(2, true)
	m.SetMute(2, true)
	got := []bool{m.Audible(0), m.Audible(1), m.Audible(2)}
	mustErrIf(t, got[0] || !got[1] || got[2], "audible = %v, want [false true false]", got)
	m.SetSolo(1, false)
	m.SetSolo(2, false)
	mustErrIf(t, !m.Audible(0) || m.Audible(2), "without solo, unmuted tracks play and muted ones do not")
	m.SetGain(0, 99)
	m.SetGain(1, -1)
	m.SetGain(2, math.NaN())
	mustErrIf(t, m.Gain(0) != MaxGain || m.Gain(1) != 0 || m.Gain(2) != 0, "gain not clamped")
}

func TestNewChecksTracksAndPadsShortOnes(t *testing.T) {
	if _, err := New(); err == nil {
		t.Fatal("no tracks accepted")
	}
	other := constant(10, 1)
	other.SampleRate = 48000
	if _, err := New(constant(10, 1), other); err == nil {
		t.Fatal("mixed sample rates accepted")
	}
	if _, err := New(&Track{SampleRate: rate, Channels: 2}); err == nil {
		t.Fatal("empty track accepted")
	}
	m, err := New(constant(rate, 100), constant(rate/2, 100))
	if err != nil || m.Frames() != rate {
		t.Fatalf("%v, frames %d", err, m.Frames())
	}
	m.SetPosition(rate * 3 / 4)
	m.Play()
	out := render(m, rate/10)
	if last := out[len(out)-2]; last != 100.0/32768 {
		t.Fatalf("after the short track ends, got %v", last)
	}
}

func TestPlaybackStopsAtTheEndAndRestarts(t *testing.T) {
	m, _ := New(constant(rate/10, 100))
	m.Play()
	render(m, rate/5)
	if m.Playing() || m.Position() != m.Frames() {
		t.Fatalf("playing %v at %d of %d", m.Playing(), m.Position(), m.Frames())
	}
	m.Play()
	render(m, 10)
	if !m.Playing() || m.Position() != 10 {
		t.Fatalf("restart: playing %v at %d", m.Playing(), m.Position())
	}
}

type fakeClock struct{ played int64 }

func (c *fakeClock) Played() int64 { return c.played }

func TestPositionFollowsTheOutputClock(t *testing.T) {
	m, _ := New(constant(rate*2, 100))
	clock := &fakeClock{}
	m.SetClock(clock)
	m.Play()
	render(m, 4096)
	clock.played = 1000
	if got := m.Position(); got != 1000 {
		t.Fatalf("position %d, want the 1000 frames heard", got)
	}
	m.SetPosition(30000)
	if got := m.Position(); got != 30000 {
		t.Fatalf("pending seek: %d", got)
	}
	render(m, 4096)
	clock.played = 3000
	if got := m.Position(); got != 30000 {
		t.Fatalf("before the jump is heard: %d, want the seek target", got)
	}
	render(m, 4096)
	jump := m.jump.out
	clock.played = jump + 500
	if got := m.Position(); got != 30500 {
		t.Fatalf("after the jump: %d, want 30500", got)
	}
	m.Pause()
	render(m, 4096)
	paused := m.Position()
	clock.played = m.out
	if got := m.Position(); got != m.rendered || got < paused {
		t.Fatalf("paused at %d, clock caught up: %d", m.rendered, got)
	}
}

func TestReadStreamsFloat32Frames(t *testing.T) {
	m, _ := New(constant(rate, 16384))
	m.Play()
	p := make([]byte, 8*100+5)
	n, err := m.Read(p)
	mustErrIf(t, err != nil || n != 800, "read %d, %v", n, err)
	m.Pause()
	if n, _ := m.Read(p[:7]); n != 0 {
		t.Fatalf("partial frame read %d bytes", n)
	}
}

func TestPeaksFoldToAnyWidth(t *testing.T) {
	track := &Track{SampleRate: rate, Channels: 2, Samples: make([]int16, 2*1000)}
	track.Samples[2*10] = 16384
	track.Samples[2*900+1] = -32768
	p := NewPeaks(track, 256)
	if p.Len() != 4 {
		t.Fatalf("buckets %d", p.Len())
	}
	if lo, hi := p.Range(0, 1); lo != 0 || hi != 0.5 {
		t.Fatalf("bucket 0: %v %v", lo, hi)
	}
	if lo, hi := p.Range(0, 4); lo != -1 || hi != 0.5 {
		t.Fatalf("all: %v %v", lo, hi)
	}
	if lo, hi := p.Range(5, 9); lo != 0 || hi != 0 {
		t.Fatal("out of range span not empty")
	}
}

func TestControlsAreSafeDuringRender(t *testing.T) {
	m, _ := New(coded(rate, 2, 1), coded(rate, 1, 1))
	m.SetClock(&fakeClock{})
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Go(func() {
		buffer := make([]float32, 512)
		for {
			select {
			case <-stop:
				return
			default:
				m.Render(buffer)
			}
		}
	})
	for i := range 2000 {
		m.SetGain(i%2, float64(i%5)/2)
		m.SetMute(i%2, i%3 == 0)
		m.SetSolo(i%2, i%7 == 0)
		if i%50 == 0 {
			m.SetPosition(int64(i * 13))
		}
		if i%10 == 0 {
			m.SetClock(&fakeClock{played: int64(i)})
		}
		if i%2 == 0 {
			m.Play()
		} else {
			m.Pause()
		}
		_ = m.Position()
	}
	close(stop)
	wg.Wait()
}

func TestLocalRecordings(t *testing.T) {
	list := os.Getenv("GOFASTR_MULTITRACK_WAVS")
	if list == "" {
		t.Skip("set GOFASTR_MULTITRACK_WAVS to check local recordings")
	}
	var tracks []*Track
	start := time.Now()
	for _, path := range strings.Split(list, string(os.PathListSeparator)) {
		track, err := LoadWAV(path)
		mustErr(t, err)
		tracks = append(tracks, track)
	}
	loaded := time.Since(start)
	m, err := New(tracks...)
	mustErr(t, err)
	start = time.Now()
	for _, track := range tracks {
		NewPeaks(track, 0)
	}
	peaks := time.Since(start)
	m.Play()
	start = time.Now()
	buffer := make([]float32, 2*rate)
	for range 10 {
		m.Render(buffer)
	}
	mixed := time.Since(start)
	for _, track := range tracks {
		t.Logf("%d Hz, %d ch, %d frames (%.1f s), longest %d", track.SampleRate, track.Channels, track.Frames(), float64(track.Frames())/float64(track.SampleRate), m.Frames())
	}
	t.Logf("load %v, peaks %v, mix 10 s of %d tracks in %v", loaded, peaks, len(tracks), mixed)
}

const fmtOffset = 12 + 8

func TestReadWAVReservesOnlyWhatItReads(t *testing.T) {
	file := wavFile(formatPCM, 2, 16, []int16{1, 2, 3, 4})
	binary.LittleEndian.PutUint32(file[len(file)-12:], 0x7ffffff8)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	track, err := ReadWAV(bytes.NewReader(file))
	runtime.ReadMemStats(&after)
	mustErrIf(t, err != nil || track.Frames() != 2, "%v, %v", err, track)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
		t.Fatalf("reading 2 frames allocated %d MiB", grew>>20)
	}
}

func TestReadWAVStopsAtMaxSamples(t *testing.T) {
	defer func(limit int64) { maxSamples = limit }(maxSamples)
	maxSamples = 4
	track, err := ReadWAV(bytes.NewReader(wavFile(formatPCM, 2, 16, []int16{1, 2, 3, 4, 5, 6, 7, 8})))
	mustErrIf(t, err != nil || len(track.Samples) != 4, "%v, %v", err, track)
}

func TestReadWAVKeepsWholeFrames(t *testing.T) {
	file := wavFile(formatPCM, 2, 16, []int16{1, -1, 2, -2, 3, -3})
	track, err := ReadWAV(bytes.NewReader(file[:len(file)-2]))
	mustErrIf(t, err != nil || len(track.Samples) != 4, "%v, %v", err, track)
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
	bigFmt := append([]byte(nil), valid()[:fmtOffset-4]...)
	bigFmt = binary.LittleEndian.AppendUint32(bigFmt, 2000)
	bigFmt = append(bigFmt, valid()[fmtOffset:fmtOffset+16]...)
	bigFmt = append(bigFmt, make([]byte, 2000-16)...)
	bigFmt = append(bigFmt, valid()[fmtOffset+16:]...)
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
		mustErrIf(t, s != 1, "sample %d = %v, want clipped to 1", i, s)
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
	render(m, 10)
	m.Play()
	for i, s := range render(m, 1000) {
		mustErrIf(t, s != 0, "sample %d = %v: the muted track ramped down after resuming", i, s)
	}
}

func TestPositionNeverPassesTheEnd(t *testing.T) {
	m, _ := New(constant(1000, 1))
	clock := &fakeClock{}
	m.SetClock(clock)
	m.Play()
	render(m, 500)
	clock.played = 1_000_000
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
	m, _ := New(coded(rate*4, 2, 1))
	m.Play()
	render(m, rate/50)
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
