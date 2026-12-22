package voice

import (
	"math"
	"sync"
	"time"
)

const (
	startDepth = 3 * FrameSamples  // 60 ms held before a voice starts
	maxDepth   = 10 * FrameSamples // 200 ms, then the oldest part is skipped
	speechRMS  = 350
	speechHold = 400 * time.Millisecond
)

// stream holds one person's samples in order of their RTP timestamps. A lost
// packet leaves silence, a late one is dropped.
type stream struct {
	mu      sync.Mutex
	pcm     []int16
	base    uint32 // timestamp of pcm[0]
	started bool
	playing bool
	spoke   time.Time
}

func (s *stream) push(timestamp uint32, pcm []int16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.started, s.base = true, timestamp
	}
	offset := int(int32(timestamp - s.base))
	if offset > 5*maxDepth || offset < -5*maxDepth {
		s.pcm, s.base, s.playing, offset = s.pcm[:0], timestamp, false, 0
	}
	if offset < 0 {
		if -offset >= len(pcm) {
			return
		}
		pcm, offset = pcm[-offset:], 0
	}
	for len(s.pcm) < offset+len(pcm) {
		s.pcm = append(s.pcm, 0)
	}
	copy(s.pcm[offset:], pcm)
	if len(s.pcm) > maxDepth {
		s.drop(len(s.pcm) - startDepth)
	}
}

func (s *stream) drop(n int) {
	s.pcm = append(s.pcm[:0], s.pcm[n:]...)
	s.base += uint32(n)
}

func (s *stream) add(sum []int32, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.playing && len(s.pcm) < startDepth {
		return
	}
	n := min(len(sum), len(s.pcm))
	s.playing = n == len(sum)
	if rms(s.pcm[:n]) > speechRMS {
		s.spoke = now
	}
	for i, v := range s.pcm[:n] {
		sum[i] += int32(v)
	}
	s.drop(n)
}

func (s *stream) speaking(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.spoke.IsZero() && now.Sub(s.spoke) < speechHold
}

func rms(pcm []int16) float64 {
	if len(pcm) == 0 {
		return 0
	}
	var total float64
	for _, v := range pcm {
		total += float64(v) * float64(v)
	}
	return math.Sqrt(total / float64(len(pcm)))
}

// echoGuard turns the microphone down while the others are louder than it.
// The wave, queue and pulse devices do not remove echo, so without this a
// person on speakers would send everyone their own voice back.
type echoGuard struct {
	mu   sync.Mutex
	far  float64
	gain float64
}

const (
	guardFloor = 0.05
	guardRatio = 0.5
)

func (g *echoGuard) heard(level float64) {
	g.mu.Lock()
	g.far = max(level, g.far*0.85)
	g.mu.Unlock()
}

func (g *echoGuard) apply(pcm []int16) {
	near := rms(pcm)
	g.mu.Lock()
	want := 1.0
	if g.far > speechRMS && near < g.far*guardRatio {
		want = guardFloor
	}
	from := g.gain
	if want < from {
		g.gain = want
	} else {
		g.gain = min(want, from+0.25)
	}
	to := g.gain
	g.mu.Unlock()
	for i, v := range pcm {
		pcm[i] = int16(float64(v) * (from + (to-from)*float64(i+1)/float64(len(pcm))))
	}
}
