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
	quiet := frame(1000)
	g.apply(quiet)
	if quiet[FrameSamples-1] != 1000 {
		t.Fatal("changed the microphone while nobody else spoke")
	}
	g.heard(8000)
	echo := frame(1000)
	g.apply(echo)
	if echo[FrameSamples-1] > 100 {
		t.Fatalf("let the echo through at %d", echo[FrameSamples-1])
	}
	for range 4 {
		g.apply(frame(7000))
	}
	louder := frame(7000)
	if g.apply(louder); louder[FrameSamples-1] != 7000 {
		t.Fatalf("held back someone who talks over the others: %d", louder[FrameSamples-1])
	}
}
