package desktop

import (
	"image"
	"math"
	"testing"
)

func TestSliderValueSnapsAndClamps(t *testing.T) {
	r := Range{Min: -1, Max: 1, Step: 0.5}
	for in, want := range map[float64]float64{-3: -1, -0.3: -0.5, 0.2: 0, 0.8: 1, 9: 1} {
		if got := sliderValue(r, in); got != want {
			t.Errorf("sliderValue(%v) = %v, want %v", in, got, want)
		}
	}
	nan := math.NaN()
	for name, c := range map[string]struct {
		r    Range
		v    float64
		want float64
	}{
		"NaN value":     {Range{Min: 0.2, Max: 1}, nan, 0.2},
		"infinite step": {Range{Max: 1, Step: math.Inf(1)}, 0.4, 0.4},
		"NaN min":       {Range{Min: nan, Max: 1}, 0.4, 0},
		"NaN max":       {Range{Max: nan}, 0.4, 0},
		"min above max": {Range{Min: 1, Max: 0}, 0.4, 1},
	} {
		if got := sliderValue(c.r, c.v); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func placedSlider(t *testing.T, r Range) placedNode {
	t.Helper()
	var s scene
	if err := s.set(Slider("s", r)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(300, 100))
	item, _ := s.find("s")
	return item
}

func TestSliderFocusableOnlyWhenItCanChange(t *testing.T) {
	change := func(float64) {}
	if !placedSlider(t, Range{Max: 1, Change: change}).focusable() {
		t.Fatal("an enabled slider is not focusable")
	}
	for name, r := range map[string]Range{
		"no Change": {Max: 1},
		"disabled":  {Max: 1, Disabled: true, Change: change},
		"empty":     {Min: 1, Max: 1, Change: change},
		"reversed":  {Min: 1, Max: 0, Change: change},
		"NaN bound": {Max: math.NaN(), Change: change},
		"infinite":  {Min: math.Inf(-1), Max: 1, Change: change},
		"unbounded": {Max: math.Inf(1), Change: change},
	} {
		if placedSlider(t, r).focusable() {
			t.Errorf("%s: focusable", name)
		}
	}
}

func TestAccessibilityNamesSlidersAndLabeledSurfaces(t *testing.T) {
	var s scene
	err := s.set(VStack(0,
		Slider("gain", Range{Label: "Gain", Value: 7, Max: 2, Change: func(float64) {}}),
		Draw("wave", Surface{Label: "Vocals waveform"}),
		Draw("plain", Surface{}),
	))
	if err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	elements := map[string]accElement{}
	for _, e := range s.accSnapshot().Elements {
		elements[e.Key] = e
	}
	if e := elements["gain"]; e.Role != accSliderRole || e.Name != "Gain" || e.Value != "2" || !e.Enabled {
		t.Fatalf("slider %+v, want role slider, name Gain, the clamped value 2", e)
	}
	if e, ok := elements["wave"]; !ok || e.Role != accTextRole || e.Name != "Vocals waveform" {
		t.Fatalf("labeled surface %+v", e)
	}
	if _, ok := elements["plain"]; ok {
		t.Fatal("an unlabeled surface is in the accessibility tree")
	}
}
