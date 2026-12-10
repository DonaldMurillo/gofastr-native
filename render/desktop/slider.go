//go:build windows || darwin || linux

package desktop

import (
	"image"
	"math"

	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

const sliderThumbWidth = 10

// sliderTrack is the slider's track in logical pixels: the control box
// after its label, inset by half a thumb so the thumb stays inside at the
// ends.
func (w *gpuWindow) sliderTrack(item placedNode) image.Rectangle {
	box := item.controlBox()
	if label := item.node.value.(Range).Label; label != "" {
		width, _ := text.Measure(label, w.theme.body, 0)
		box.Min.X = min(box.Max.X, box.Min.X+int(math.Ceil(width))+12)
	}
	box.Min.X += sliderThumbWidth / 2
	box.Max.X = max(box.Min.X, box.Max.X-sliderThumbWidth/2)
	return box
}

func (w *gpuWindow) setSlider(item placedNode, v float64) {
	r := item.node.value.(Range)
	if !item.focusable() {
		return
	}
	if v = sliderValue(r, v); v != r.Value {
		r.Change(v)
		w.refresh()
	}
}

// slideTo sets the value under logical x on the track.
func (w *gpuWindow) slideTo(item placedNode, x int) {
	r, track := item.node.value.(Range), w.sliderTrack(item)
	fraction := 0.0
	if track.Dx() > 0 {
		fraction = float64(x-track.Min.X) / float64(track.Dx())
	}
	w.setSlider(item, r.Min+max(0, min(1, fraction))*(r.Max-r.Min))
}

func (w *gpuWindow) sliderKeys(item placedNode, ev keyEvents) {
	r := item.node.value.(Range)
	step := sliderKeyStep(r.Min, r.Max, r.Step)
	switch {
	case ev.left || ev.down:
		w.setSlider(item, r.Value-step)
	case ev.right || ev.up:
		w.setSlider(item, r.Value+step)
	case ev.home:
		w.setSlider(item, r.Min)
	case ev.end:
		w.setSlider(item, r.Max)
	}
}

func sliderKeyStep(minimum, maximum, step float64) float64 {
	if step > 0 && !math.IsInf(step, 1) {
		return step
	}
	return (maximum - minimum) / 20
}

func (w *gpuWindow) drawSlider(p gpuPainter, item placedNode, focused bool) {
	r := item.node.value.(Range)
	box, track := item.controlBox(), w.sliderTrack(item)
	ink, fill := textColor, accent
	if !item.focusable() {
		ink, fill = disabled, disabled
	}
	if r.Label != "" {
		p.label(image.Rect(box.Min.X, box.Min.Y, track.Min.X, box.Max.Y), r.Label, w.paintTheme.body, ink, 2)
	}
	if track.Dx() <= 0 {
		return
	}
	fraction := 0.0
	if r.Max > r.Min {
		fraction = (sliderValue(r, r.Value) - r.Min) / (r.Max - r.Min)
	}
	x := track.Min.X + int(math.Round(fraction*float64(track.Dx())))
	mid := track.Min.Y + track.Dy()/2
	p.fill(image.Rect(track.Min.X, mid-2, track.Max.X, mid+2), border)
	p.fill(image.Rect(track.Min.X, mid-2, x, mid+2), fill)
	thumb := image.Rect(x-sliderThumbWidth/2, mid-9, x+sliderThumbWidth/2, mid+9)
	outline := border
	if focused && item.focusable() {
		outline = accent
	}
	p.fill(thumb, outline)
	p.fill(thumb.Inset(1), ink)
}

// surfacePointer reports a pointer event to a surface in its local
// coordinates, then rebuilds the view.
func (w *gpuWindow) surfacePointer(item placedNode, phase PointerPhase, point image.Point) {
	w.dragPoint = point
	surface := item.node.value.(Surface)
	if surface.Pointer == nil {
		return
	}
	surface.Pointer(PointerEvent{Phase: phase, At: point.Sub(item.box.Min), Size: item.box.Size()})
	w.refresh()
}
