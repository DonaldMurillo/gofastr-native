package voice

import (
	"testing"
	"time"
)

func TestG711(t *testing.T) {
	// Values from the ITU-T G.711 reference tables.
	for b, want := range map[byte]int16{0x00: -32124, 0x80: 32124, 0xFF: 0, 0x7F: 0, 0xF0: 120, 0x70: -120} {
		if got := decodeULaw(b); got != want {
			t.Errorf("mu-law %#x = %d, want %d", b, got, want)
		}
	}
	for b, want := range map[byte]int16{0xD5: 8, 0x55: -8, 0xAA: 32256, 0x2A: -32256} {
		if got := decodeALaw(b); got != want {
			t.Errorf("A-law %#x = %d, want %d", b, got, want)
		}
	}
	for b := range 256 {
		if v := decodeULaw(byte(b)); byte(b) != 0x7F && encodeULaw(v) != byte(b) {
			t.Errorf("mu-law %#x does not survive decoding and encoding", b)
		}
	}
	for v := -32000; v <= 32000; v += 7 {
		if off, most := int(decodeULaw(encodeULaw(int16(v))))-v, (max(v, -v)+ulawBias)/32; off > most || off < -most {
			t.Fatalf("%d is off by %d", v, off)
		}
	}
}

func frame(v int16) []int16 {
	pcm := make([]int16, FrameSamples)
	for i := range pcm {
		pcm[i] = v
	}
	return pcm
}

func pull(s *stream) int32 {
	sum := make([]int32, FrameSamples)
	s.add(sum, time.Now())
	return sum[0]
}

func TestStreamPutsPacketsInOrder(t *testing.T) {
	s := new(stream)
	at := uint32(0xFFFFFFFF - FrameSamples + 1) // the clock wraps after the first packet
	for _, n := range []uint32{0, 2, 1, 4, 5} { // 3 is lost
		s.push(at+n*FrameSamples, frame(int16(n+1)*100))
	}
	for i, want := range []int32{100, 200, 300, 0, 500, 600} {
		if got := pull(s); got != want {
			t.Fatalf("block %d is %d, want %d", i, got, want)
		}
	}
	if got := pull(s); got != 0 {
		t.Fatalf("an empty stream played %d", got)
	}
	s.push(at+3*FrameSamples, frame(400))
	s.push(at+6*FrameSamples, frame(700))
	if got := pull(s); got != 0 {
		t.Fatalf("played %d before enough was held again", got)
	}
	s.push(at+7*FrameSamples, frame(800))
	s.push(at+8*FrameSamples, frame(900))
	if got := pull(s); got != 700 {
		t.Fatalf("went on with %d", got)
	}
}

func TestStreamDoesNotFallBehind(t *testing.T) {
	s := new(stream)
	for n := range uint32(50) {
		s.push(n*FrameSamples, frame(int16(n+1)))
		if len(s.pcm) > maxDepth {
			t.Fatalf("holds %d samples", len(s.pcm))
		}
	}
	s.push(1<<30, frame(9000)) // a new clock
	for range 2 {
		s.push(s.base+uint32(len(s.pcm)), frame(9000))
	}
	if got := pull(s); got != 9000 {
		t.Fatalf("after a jump played %d", got)
	}
}

func TestEchoGuard(t *testing.T) {
	g := echoGuard{gain: 1}
	now := time.Unix(100, 0)
	sent := func(level int16) int16 {
		pcm := frame(level)
		g.apply(pcm, now)
		return pcm[FrameSamples-1]
	}
	// One 20 ms block: the others at far, this microphone at near.
	block := func(far, near int16) int16 {
		now = now.Add(20 * time.Millisecond)
		g.heard(float64(far), now)
		return sent(near)
	}
	if got := sent(1000); got != 1000 {
		t.Fatalf("changed the microphone to %d while nobody else spoke", got)
	}
	// A loud syllable, then quieter ones. The echo arrives late, so it goes on
	// after the others stop.
	for i := range 60 {
		far := int16(8000)
		if i > 5 {
			far = 5000
		}
		if got := block(far, 1000); got > 100 {
			t.Fatalf("let the echo through at %d in block %d", got, i)
		}
	}
	for i := range 15 {
		if got := block(0, 2000); got > 200 {
			t.Fatalf("let the echo through at %d, %d ms after the others stopped", got, 20*i+20)
		}
	}
	for range 10 {
		block(0, 1000)
	}
	if got := block(0, 1000); got != 1000 {
		t.Fatalf("still held the microphone at %d half a second after the others stopped", got)
	}
	for range 4 {
		block(8000, 7000)
	}
	if got := block(8000, 7000); got != 7000 {
		t.Fatalf("held back someone who talks over the others: %d", got)
	}
}
