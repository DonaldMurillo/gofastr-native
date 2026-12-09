//go:build windows || darwin || linux

package desktop

import (
	"image"
	"image/color"
	"math"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

// iconLabel returns the label of a button or menu that shows an icon, which
// is its accessible name and its tooltip.
func iconLabel(item placedNode) (string, bool) {
	var label string
	var icon Icon
	switch item.node.kind {
	case buttonNode:
		b := item.node.value.(Button)
		label, icon = b.Label, b.Icon
	case menuNode:
		m := item.node.value.(Menu)
		label, icon = m.Label, m.Icon
	default:
		return "", false
	}
	_, ok := iconShapeFor(icon)
	return label, ok
}

// iconBox is the square an icon is drawn in, centred in box.
func iconBox(box image.Rectangle) image.Rectangle {
	side := min(iconSize, box.Dx(), box.Dy())
	min := box.Min.Add(image.Pt((box.Dx()-side)/2, (box.Dy()-side)/2))
	return image.Rectangle{Min: min, Max: min.Add(image.Pt(side, side))}
}

// drawIconControl draws a button or menu button that shows an icon.
func (w *gpuWindow) drawIconControl(p gpuPainter, box image.Rectangle, shape iconShape, inactive, focused bool) {
	outline, ink := border, textColor
	if focused && !inactive {
		outline = accent
	}
	if inactive {
		ink = disabled
	}
	p.fill(box, outline)
	p.fill(box.Inset(1), control)
	p.drawIcon(box, iconBox(box), shape, ink)
}

// drawIcon strokes an icon's outline into the square at, in device pixels
// so it stays sharp at any display scale, clipped to clip.
func (p gpuPainter) drawIcon(clip, at image.Rectangle, shape iconShape, ink color.Color) {
	dst := p.rect(clip).Intersect(p.screen.Bounds())
	if dst.Empty() || at.Empty() {
		return
	}
	s := float64(p.dpiScale)
	scale := float64(at.Dx()) * s / iconGrid
	ox, oy := math.Round(float64(at.Min.X)*s), math.Round(float64(at.Min.Y)*s)
	pt := func(q iconPoint) (float32, float32) {
		return float32(ox + q.x*scale), float32(oy + q.y*scale)
	}
	var path vector.Path
	for _, op := range shape {
		switch op.kind {
		case 'M':
			path.MoveTo(pt(op.pts[0]))
		case 'L':
			path.LineTo(pt(op.pts[0]))
		case 'C':
			x1, y1 := pt(op.pts[0])
			x2, y2 := pt(op.pts[1])
			x3, y3 := pt(op.pts[2])
			path.CubicTo(x1, y1, x2, y2, x3, y3)
		case 'Z':
			path.Close()
		}
	}
	stroke := vector.StrokeOptions{
		Width:    float32(iconStroke * scale),
		LineCap:  vector.LineCapRound,
		LineJoin: vector.LineJoinRound,
	}
	draw := vector.DrawPathOptions{AntiAlias: true}
	draw.ColorScale.ScaleWithColor(ink)
	vector.StrokePath(p.screen.SubImage(dst).(*ebiten.Image), &path, &stroke, &draw)
}

// tooltipDelay is how long the pointer rests on an icon button before its
// label shows.
const tooltipDelay = 600 * time.Millisecond

// tooltipState follows the icon button under the pointer.
type tooltipState struct {
	key   string
	since time.Time
	// pressed hides the tooltip after a press, until the pointer leaves.
	pressed bool
	timer   *time.Timer
}

// hover notes the icon button or menu under the pointer, and asks for a
// frame once its tooltip is due.
func (w *gpuWindow) hover(hit placedNode, point image.Point, pressed bool, now time.Time) {
	key := ""
	if _, ok := iconLabel(hit); ok && point.In(hit.controlBox()) && w.drag == "" {
		key = hit.node.key
	}
	if key != w.tip.key {
		w.tip.key, w.tip.since, w.tip.pressed = key, now, false
		if w.tip.timer != nil {
			w.tip.timer.Stop()
			w.tip.timer = nil
		}
		if key != "" {
			wake := w.tooltipWake
			w.tip.timer = time.AfterFunc(tooltipDelay, func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			})
		}
	}
	if pressed {
		w.tip.pressed = true
	}
}

// tooltip returns the label to show for the icon button under the pointer
// and the box to show it in, once the pointer has rested there for
// tooltipDelay with no popup open.
func (w *gpuWindow) tooltip(now time.Time) (string, image.Rectangle, bool) {
	if w.tip.key == "" || w.tip.pressed || now.Sub(w.tip.since) < tooltipDelay || w.openChoice != "" || w.openMenu != "" {
		return "", image.Rectangle{}, false
	}
	item, ok := w.scene.find(w.tip.key)
	if !ok {
		return "", image.Rectangle{}, false
	}
	label, ok := iconLabel(item)
	if !ok || label == "" {
		return "", image.Rectangle{}, false
	}
	control := item.controlBox()
	width := int(math.Ceil(text.Advance(label, w.theme.body))) + 16
	const height = 26
	x := control.Min.X + (control.Dx()-width)/2
	if size := w.scene.size; size.X > 0 {
		x = max(0, min(x, size.X-width))
	} else {
		x = max(0, x)
	}
	y := control.Max.Y + 4
	if size := w.scene.size; size.Y > 0 && y+height > size.Y {
		y = control.Min.Y - 4 - height
	}
	return label, image.Rect(x, y, x+width, y+height), true
}

func (w *gpuWindow) drawTooltip(p gpuPainter, now time.Time) {
	label, box, ok := w.tooltip(now)
	if !ok {
		return
	}
	p.fill(box, border)
	p.fill(box.Inset(1), shaded)
	p.label(box.Inset(1), label, w.paintTheme.body, textColor, 7)
}
