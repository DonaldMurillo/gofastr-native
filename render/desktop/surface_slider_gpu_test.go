//go:build windows || darwin

package desktop

import (
	"image"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestSurfaceGetsPressDragAndRelease(t *testing.T) {
	var events []PointerEvent
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(0,
			Text("Header"),
			Draw("wave", Surface{Pointer: func(e PointerEvent) { events = append(events, e) }}).Height(100),
			Draw("still", Surface{Paint: func(Canvas) {}}),
		)}
	})
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(400, 300))
	wave, _ := window.scene.find("wave")
	at := wave.box.Min.Add(image.Pt(30, 40))
	window.button(at, true, true)
	window.button(at, true, false) // no movement, no event
	window.button(at.Add(image.Pt(10, 0)), true, false)
	window.button(image.Pt(500, 500), false, false) // released outside
	want := []PointerEvent{
		{PointerDown, image.Pt(30, 40), wave.box.Size()},
		{PointerDrag, image.Pt(40, 40), wave.box.Size()},
		{PointerUp, image.Pt(500, 500).Sub(wave.box.Min), wave.box.Size()},
	}
	if len(events) != len(want) {
		t.Fatalf("events %+v", events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
	still, _ := window.scene.find("still")
	window.button(still.box.Min.Add(image.Pt(5, 5)), true, true)
	if window.drag != "" {
		t.Fatal("a surface without Pointer captured the drag")
	}
}

func TestSliderClickDragAndKeys(t *testing.T) {
	value, disabled := 0.3, false
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(0,
			Slider("gain", Range{Label: "Gain", Value: value, Max: 1, Step: 0.1, Disabled: disabled,
				Change: func(v float64) { value = v }}),
		).Padding(10)}
	})
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(400, 200))
	item, _ := window.scene.find("gain")
	track := window.sliderTrack(item)
	if track.Min.X <= item.box.Min.X+10 {
		t.Fatalf("track %v does not leave room for the label", track)
	}
	middle := image.Pt(track.Min.X+track.Dx()/2, track.Min.Y+track.Dy()/2)
	window.button(middle, true, true)
	if value != 0.5 || window.scene.focus != "gain" || window.drag != "gain" {
		t.Fatalf("click: value %v focus %q drag %q", value, window.scene.focus, window.drag)
	}
	window.button(image.Pt(track.Max.X+300, middle.Y), true, false)
	if value != 1 {
		t.Fatalf("drag past the end: %v", value)
	}
	window.button(middle, false, false)
	item, _ = window.scene.find("gain")
	window.handleKeys(keyEvents{left: true})
	if value < 0.899 || value > 0.901 {
		t.Fatalf("left arrow: %v", value)
	}
	window.handleKeys(keyEvents{home: true})
	if value != 0 {
		t.Fatalf("home: %v", value)
	}
	snap := window.scene.accSnapshot()
	found := false
	for _, e := range snap.Elements {
		if e.Key == "gain" {
			found = e.Role == accSliderRole && e.Name == "Gain" && e.Value == "0" && e.Focused
		}
	}
	if !found {
		t.Fatal("slider missing from the accessibility snapshot")
	}
	disabled = true
	window.refresh()
	window.button(middle, true, true)
	if value != 0 {
		t.Fatal("a disabled slider changed")
	}
}

func TestSliderValueSnapsAndClamps(t *testing.T) {
	r := Range{Min: -1, Max: 1, Step: 0.5}
	for in, want := range map[float64]float64{-3: -1, -0.3: -0.5, 0.2: 0, 0.8: 1, 9: 1} {
		if got := sliderValue(r, in); got != want {
			t.Errorf("sliderValue(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestAnimateSwitchesFrameMode(t *testing.T) {
	animate := false
	window, err := newGPUWindow(t.Context(), func() View { return View{Animate: animate, Content: Text("x")} })
	if err != nil {
		t.Fatal(err)
	}
	window.firstFrame = false
	animate = true
	window.refresh()
	if ebiten.FPSMode() != ebiten.FPSModeVsyncOn {
		t.Fatal("Animate did not draw every frame")
	}
	animate = false
	window.refresh()
	if ebiten.FPSMode() != ebiten.FPSModeVsyncOffMinimum {
		t.Fatal("stopping Animate did not return to on-demand drawing")
	}
}
