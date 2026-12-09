//go:build windows || darwin || linux

package desktop

import (
	"image"
	"math"
	"os"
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

func TestSliderKeysWithoutAStep(t *testing.T) {
	for _, step := range []float64{0, math.Inf(1), math.NaN()} {
		value := 0.5
		window, err := newGPUWindow(t.Context(), func() View {
			return View{Content: Slider("s", Range{Value: value, Max: 2, Step: step, Change: func(v float64) { value = v }})}
		})
		if err != nil {
			t.Fatal(err)
		}
		window.scene.layout(image.Pt(400, 200))
		window.scene.focus = "s"
		for _, press := range []struct {
			keys keyEvents
			want float64
		}{
			{keyEvents{right: true}, 0.6},
			{keyEvents{up: true}, 0.7},
			{keyEvents{down: true}, 0.6},
			{keyEvents{left: true}, 0.5},
			{keyEvents{end: true}, 2},
			{keyEvents{home: true}, 0},
		} {
			window.handleKeys(press.keys)
			if math.Abs(value-press.want) > 1e-9 {
				t.Fatalf("Step %v, %+v: value %v, want %v", step, press.keys, value, press.want)
			}
		}
	}
}

func TestSliderDisabledWhileFocusedIgnoresKeys(t *testing.T) {
	value, disabled := 0.5, false
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: Slider("s", Range{Value: value, Max: 1, Disabled: disabled, Change: func(v float64) { value = v }})}
	})
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(400, 200))
	window.scene.focus = "s"
	disabled = true
	window.refresh()
	window.scene.focus = "s"
	for _, keys := range []keyEvents{{home: true}, {end: true}, {left: true}, {right: true}} {
		window.handleKeys(keys)
	}
	if value != 0.5 {
		t.Fatalf("a disabled slider changed to %v", value)
	}
}

// skipAfterWindowCheck skips a test that needs Ebitengine before its game
// has run. With GOFASTR_DESKTOP_GPU_TEST=1, TestMain's window check runs
// RunGame to the end first; after that Ebitengine refuses NewImage and
// no longer reports the frame mode it is given.
func skipAfterWindowCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		t.Skip("Ebitengine's game has already ended in this process")
	}
}

func TestFirstFrameTakesTheViewsFrameMode(t *testing.T) {
	skipAfterWindowCheck(t)
	window, err := newGPUWindow(t.Context(), func() View { return View{Animate: true, Content: Text("x")} })
	if err != nil {
		t.Fatal(err)
	}
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)
	window.Draw(ebiten.NewImage(400, 300))
	if ebiten.FPSMode() != ebiten.FPSModeVsyncOn {
		t.Fatal("a view that starts animating does not animate")
	}
	window.current.Animate = false
	window.Draw(ebiten.NewImage(400, 300))
	if ebiten.FPSMode() != ebiten.FPSModeVsyncOn {
		t.Fatal("later frames changed the frame mode")
	}
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)
}

func TestAnimateSwitchesFrameMode(t *testing.T) {
	skipAfterWindowCheck(t)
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
