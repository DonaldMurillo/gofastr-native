package chordharp

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/chordharp/harpview"
	"github.com/DonaldMurillo/gofastr-native/examples/chordharp/screens"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func decode(t *testing.T) harpview.Snapshot {
	t.Helper()
	var s harpview.Snapshot
	if err := json.Unmarshal([]byte(State()), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func loudest(pcm []byte) int {
	peak := 0
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int(int16(binary.LittleEndian.Uint16(pcm[i:])))
		peak = max(peak, v, -v)
	}
	return peak
}

func TestPlaying(t *testing.T) {
	if got := len(Fill(64)); got != 128 {
		t.Fatalf("Fill(64) gave %d bytes", got)
	}
	Open(48000)
	if loudest(Fill(4800)) != 0 {
		t.Fatal("sound before anything was played")
	}
	Hold(1, 6) // A minor
	s := decode(t)
	if !s.Held || s.Chord != "A minor" || s.Tones != "A C E" || s.Short != "Am" || s.Zones[0] != "A3" {
		t.Fatalf("after Hold: %+v", s)
	}
	Pluck(0, 0)
	if loudest(Fill(4800)) < 1000 {
		t.Fatal("pluck is silent")
	}
	Release()
	if decode(t).Held {
		t.Fatal("still held")
	}
	Hold(5, 0)
	Hold(0, 99)
	Pluck(12, 0)
	if s := decode(t); s.Held || s.Chord != "A minor" {
		t.Fatalf("out-of-range input changed state: %+v", s)
	}
}

func TestRhythmControls(t *testing.T) {
	Open(44100)
	NextPattern(-1)
	if s := decode(t); s.Pattern != 5 || s.Steps != 12 || s.PerBeat != 3 {
		t.Fatalf("pattern wrap: %+v", s)
	}
	NextPattern(1)
	for range 100 {
		NudgeTempo(2)
	}
	if decode(t).Tempo != 200 {
		t.Fatal("tempo above 200")
	}
	for range 100 {
		NudgeTempo(-2)
	}
	if decode(t).Tempo != 50 {
		t.Fatal("tempo below 50")
	}
	Toggle()
	Fill(64)
	if !decode(t).Playing || Step() < 0 {
		t.Fatal("rhythm did not start")
	}
	// A new engine keeps the rhythm and the latch.
	SetLatch(true)
	Open(22050)
	Fill(64)
	if s := decode(t); !s.Playing || !s.Latch || Step() < 0 {
		t.Fatalf("Open lost state: %+v", s)
	}
	Toggle()
	if Step() != -1 {
		t.Fatal("rhythm did not stop")
	}
}

func TestScreenRenders(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	out, err := Render(Root(), "{}")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Screen struct {
			Title      string                  `json:"title"`
			Components []struct{ Name string } `json:"components"`
		} `json:"screen"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	screen := envelope.Screen
	if screen.Title != "Chord Harp" || len(screen.Components) != 1 || screen.Components[0].Name != "dev.gofastr.chordharp/v1" {
		t.Fatalf("screen %s", out)
	}
}

func TestGuideStaysLocal(t *testing.T) {
	app, err := screens.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, vp := range []nativeui.Viewport{{Width: 390, Height: 844}, {Width: 844, Height: 390}, {Width: 1024, Height: 768}} {
		s, err := app.RenderWithViewport(t.Context(), screens.Root, nil, vp)
		if err != nil {
			t.Fatal(err)
		}
		root := s.View
		if root == nil || len(s.Components) != 1 {
			t.Fatalf("%v: missing instrument", vp)
		}
		slot := root
		if vp.Height >= 520 {
			if len(root.Children) != 2 {
				t.Fatalf("%v: missing guide", vp)
			}
			slot = &root.Children[1]
			store := nativeui.NewLocalStore()
			store.Sync(root)
			tip := &store.Resolve(root).Children[0]
			if tip.AccessibilityID != "chordharp.guide" || tip.AccessibilityHint == "" || tip.Animation == nil || tip.LocalMutation == nil || !store.Apply(tip, *tip.LocalMutation, nil) {
				t.Fatalf("%v: inaccessible or inactive guide", vp)
			}
			if next := store.Resolve(root).Children[0].Label; next == tip.Label || next == "" {
				t.Errorf("%v: guide text did not advance", vp)
			}
		}
		if slot.Kind != nativeui.ViewSlot || slot.ComponentID != s.Components[0].ID {
			t.Errorf("%v: wrong slot %+v", vp, slot)
		}
	}
}

func TestPadOwnership(t *testing.T) {
	SetLatch(false)
	defer Release()
	p := NewPads()
	p.Press(1, 0, 99)
	if p.Slide(1, 0, 3) || p.Lift(1) {
		t.Fatal("untracked contact played a chord")
	}
	p.Press(1, 0, 3)
	p.Press(2, 1, 6)
	if p.Slide(1, 0, 3) || p.Slide(2, -1, 3) || decode(t).Short != "Am" {
		t.Fatal("stationary finger stole the chord")
	}
	if !p.Slide(1, 0, 4) || decode(t).Column != 4 {
		t.Fatal("slide did not take ownership")
	}
	if !p.Lift(1) || decode(t).Short != "Am" {
		t.Fatal("did not return to held A minor")
	}
	p.Press(3, 0, 3)
	p.Lift(2)
	if s := decode(t); !s.Held || s.Short != "C" {
		t.Fatalf("lifting older finger changed chord: %+v", s)
	}
	next := NewPads()
	next.Press(1, 1, 6)
	p.Cancel()
	if !decode(t).Held {
		t.Fatal("old view silenced new view")
	}
	next.Cancel()
	if decode(t).Held {
		t.Fatal("stuck pad after cancel")
	}
}

func TestLatchAcrossAudioRestart(t *testing.T) {
	SetLatch(false)
	defer SetLatch(false)
	defer Release()
	p := NewPads()
	p.ToggleLatch()
	p.Press(4, 1, 6)
	p.Lift(4)
	p.Cancel()
	Open(48000)
	if s := decode(t); !s.Latch || !s.Held || s.Short != "Am" {
		t.Fatalf("lost latched chord: %+v", s)
	}
	p.Press(5, 1, 6)
	if decode(t).Held || p.Slide(5, 0, 3) {
		t.Fatal("second tap did not unlatch the chord")
	}
	p.ToggleLatch()
	if !decode(t).Held {
		t.Fatal("momentary mode lost the finger still down")
	}
	p.Lift(5)
	if decode(t).Held {
		t.Fatal("momentary chord stuck")
	}
}

func TestRestartDuringPlayback(t *testing.T) {
	SetLatch(false)
	Open(44100)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			Fill(128)
		}
	}()
	p := NewPads()
	for range 10 {
		p.Press(1, 0, 3)
		Pluck(2, 0)
		p.Cancel()
		Open(48000)
	}
	<-done
	if decode(t).Held || loudest(Fill(128)) != 0 {
		t.Fatal("stale audio after restart")
	}
	Pluck(0, 0)
	if loudest(Fill(4800)) < 1000 {
		t.Fatal("silent after restart")
	}
}
