//go:build windows || darwin || linux

package desktop

import (
	"image"
	"math"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

// gpuViewText measures and draws view text with the window's Go fonts.
type gpuViewText struct {
	theme gpuTheme
	faces map[viewFont]*text.GoTextFace
}

func newGPUViewText(theme gpuTheme) *gpuViewText {
	return &gpuViewText{theme: theme, faces: map[viewFont]*text.GoTextFace{}}
}

// face is font's face, at size device pixels when scaled.
func (g *gpuViewText) face(font viewFont) *text.GoTextFace {
	if face := g.faces[font]; face != nil {
		return face
	}
	source := g.theme.body.Source
	switch {
	case font.mono:
		source = g.theme.mono.Source
	case font.bold:
		source = g.theme.heading.Source
	}
	face := &text.GoTextFace{Source: source, Size: font.size}
	if len(g.faces) > 256 {
		clear(g.faces)
	}
	g.faces[font] = face
	return face
}

func (g *gpuViewText) advance(value string, font viewFont) float64 {
	return text.Advance(value, g.face(font))
}

// viewTextureCache keeps the textures of view decorations and vectors by
// what they show, and releases those no frame has drawn for a while.
type viewTextureCache struct {
	frame   uint64
	entries map[string]*viewTexture
}

type viewTexture struct {
	img    *ebiten.Image
	margin float64
	used   uint64
}

// viewTextureFrames is how many frames an unused texture is kept.
const viewTextureFrames = 120

func (c *viewTextureCache) get(key string, draw func() (*image.RGBA, float64)) *viewTexture {
	if c.entries == nil {
		c.entries = map[string]*viewTexture{}
	}
	if tex := c.entries[key]; tex != nil {
		tex.used = c.frame
		return tex
	}
	bitmap, margin := draw()
	tex := &viewTexture{img: ebiten.NewImageFromImage(bitmap), margin: margin, used: c.frame}
	c.entries[key] = tex
	return tex
}

// sweep ends a frame and releases textures that have gone unused.
func (c *viewTextureCache) sweep() {
	c.frame++
	for key, tex := range c.entries {
		if c.frame-tex.used > viewTextureFrames {
			tex.img.Deallocate()
			delete(c.entries, key)
		}
	}
}

func (c *viewTextureCache) release() {
	for key, tex := range c.entries {
		tex.img.Deallocate()
		delete(c.entries, key)
	}
}

// viewGeoM maps an op's logical pixels to device pixels for a host at
// origin. A transform that only moves keeps device pixels aligned.
func viewGeoM(m viewAffine, origin image.Point, scale float64) ebiten.GeoM {
	var g ebiten.GeoM
	if m.simple() {
		g.Scale(scale, scale)
		g.Translate(math.Round((m.tx+float64(origin.X))*scale), math.Round((m.ty+float64(origin.Y))*scale))
		return g
	}
	g.SetElement(0, 0, m.a)
	g.SetElement(0, 1, m.c)
	g.SetElement(0, 2, m.tx)
	g.SetElement(1, 0, m.b)
	g.SetElement(1, 1, m.d)
	g.SetElement(1, 2, m.ty)
	g.Translate(float64(origin.X), float64(origin.Y))
	g.Scale(scale, scale)
	return g
}

// drawView draws a view host node.
func (w *gpuWindow) drawView(p gpuPainter, item placedNode, focused bool) {
	if item.state == nil || item.state.view == nil || w.viewText == nil {
		return
	}
	host := item.state.view
	scale := float64(p.dpiScale)
	origin := item.box.Min
	bounds := item.box
	if item.scroll != "" {
		bounds = bounds.Intersect(item.clip)
	}
	for _, op := range host.paintOps(host.now(), focused) {
		clip := viewPixels(origin, op.clip).Intersect(bounds)
		dst := p.rect(clip).Intersect(p.screen.Bounds())
		if dst.Empty() {
			continue
		}
		target := p.screen.SubImage(dst).(*ebiten.Image)
		geo := viewGeoM(op.m, origin, scale)
		switch op.kind {
		case viewOpBox, viewOpVector:
			var tex *viewTexture
			if op.kind == viewOpBox {
				spec := op.box
				tex = w.viewTex.get(spec.key(scale), func() (*image.RGBA, float64) { return rasterViewBox(spec, scale) })
			} else {
				spec := op.vector
				tex = w.viewTex.get(spec.key(scale), func() (*image.RGBA, float64) { return rasterViewVector(spec, scale), 0 })
			}
			var g ebiten.GeoM
			g.Translate(-tex.margin*scale, -tex.margin*scale)
			g.Scale(1/scale, 1/scale)
			g.Concat(geo)
			opts := &ebiten.DrawImageOptions{GeoM: g, Filter: ebiten.FilterLinear}
			opts.ColorScale.ScaleAlpha(float32(op.alpha))
			target.DrawImage(tex.img, opts)
		case viewOpText:
			w.drawViewText(target, op, geo, scale)
		case viewOpIcon:
			if shape, ok := iconShapeFor(screenIcons[op.icon]); ok {
				at := viewPixels(origin, op.m.bounds(op.w, op.h))
				p.drawIcon(clip, at, shape, op.ink.withAlpha(op.alpha).nrgba())
			}
		}
	}
}

// drawViewText draws an op's lines, with the text's shadow under them.
func (w *gpuWindow) drawViewText(target *ebiten.Image, op viewOp, geo ebiten.GeoM, scale float64) {
	t := op.text
	device := t.font
	device.size *= scale
	face := w.viewText.face(device)
	lineHeight := t.font.lineHeight()
	top := 0.0
	if t.center {
		top = (op.h - lineHeight*float64(len(t.lines))) / 2
	}
	for i, line := range t.lines {
		if line == "" {
			continue
		}
		width := text.Advance(line, face) / scale
		x := 0.0
		switch {
		case t.align == "center" || t.center && t.align == "":
			x = (op.w - width) / 2
		case t.align == "trailing":
			x = op.w - width
		}
		y := top + float64(i)*lineHeight + (lineHeight-t.font.size)/2
		draw := func(dx, dy float64, ink viewColor, alpha float64) {
			var g ebiten.GeoM
			g.Scale(1/scale, 1/scale)
			g.Translate(x+dx, y+dy)
			g.Concat(geo)
			opts := &text.DrawOptions{}
			opts.GeoM = g
			opts.Filter = ebiten.FilterLinear
			opts.ColorScale.ScaleWithColor(ink.nrgba())
			opts.ColorScale.ScaleAlpha(float32(alpha))
			text.Draw(target, line, face, opts)
		}
		if s := t.shadow; s != nil {
			if ink, ok := parseViewColor(s.ColorHex); ok {
				opacity := s.Opacity
				if opacity == 0 {
					opacity = 1
				}
				if s.Radius > 0 {
					r := s.Radius / 2
					for _, d := range [4][2]float64{{-r, 0}, {r, 0}, {0, -r}, {0, r}} {
						draw(s.DX+d[0], s.DY+d[1], ink, op.alpha*opacity*0.3)
					}
				}
				draw(s.DX, s.DY, ink, op.alpha*opacity)
			}
		}
		draw(0, 0, t.ink, op.alpha)
	}
}

// viewHostOf is the host of a view node, or of the view a slot's node is
// mounted in.
func (w *gpuWindow) viewHostOf(item placedNode) (placedNode, *viewHost, bool) {
	if item.node.kind != viewNode && item.scroll != "" {
		if host, found := w.scene.find(item.scroll); found && host.node.kind == viewNode {
			item = host
		}
	}
	if item.node.kind != viewNode || item.state == nil || item.state.view == nil {
		return placedNode{}, nil, false
	}
	return item, item.state.view, true
}

// viewMoved places mounted slots again after a view scrolled or a gesture
// moved them.
func (w *gpuWindow) viewMoved(host *viewHost) {
	if host.moved {
		host.moved = false
		if host.hasSlots() {
			w.scene.dirty = true
		}
	}
}

// viewWheel scrolls the view under the pointer, and reports whether it
// took the wheel.
func (w *gpuWindow) viewWheel(hit placedNode, point image.Point, dx, dy float64) bool {
	item, host, ok := w.viewHostOf(hit)
	if !ok || !point.In(item.box) {
		return false
	}
	if host.wheel(viewLocal(item.box, point), dx, dy) {
		w.viewMoved(host)
		return true
	}
	return false
}

// viewPress starts a press on a view node.
func (w *gpuWindow) viewPress(item placedNode, point image.Point) {
	host := item.state.view
	if host == nil || !host.pointerDown(viewLocal(item.box, point), w.kb().pressed(ebiten.KeyAlt)) {
		return
	}
	w.drag, w.dragPoint = item.node.key, point
	if host.focus != "" && item.focusable() {
		w.scene.focus = item.node.key
	}
	w.viewMoved(host)
}

// viewTick runs what is due in each view and keeps frames coming while a
// view changes over time.
func (w *gpuWindow) viewTick(now time.Time) {
	acted, animating := false, false
	for _, item := range w.scene.items {
		if item.node.kind != viewNode || item.state == nil || item.state.view == nil {
			continue
		}
		a, moving := item.state.view.tick(now)
		acted, animating = acted || a, animating || moving
		w.viewMoved(item.state.view)
	}
	if acted {
		w.refresh()
	} else if w.scene.dirty && w.scene.size != (image.Point{}) {
		w.scene.layout(w.scene.size)
	}
	if animating != w.viewAnimating {
		w.viewAnimating = animating
		if !w.firstFrame {
			w.setAnimating(w.current.Animate || animating)
		}
	}
}

// viewAccessible finds the view node an accessibility key names.
func (w *gpuWindow) viewAccessible(key string) (placedNode, *viewItem, bool) {
	hostKey, itemKey, found := strings.Cut(key, viewAccSeparator)
	if !found {
		return placedNode{}, nil, false
	}
	item, ok := w.accessibleControl(hostKey)
	if !ok || item.node.kind != viewNode || item.state == nil || item.state.view == nil {
		return placedNode{}, nil, false
	}
	it := item.state.view.items[itemKey]
	return item, it, it != nil
}

// viewAccAct activates the view node an accessibility key names.
func (w *gpuWindow) viewAccAct(key string) bool {
	item, it, ok := w.viewAccessible(key)
	if !ok {
		return false
	}
	host := item.state.view
	w.confirmInput()
	if host.targetable(it) {
		host.focus = it.key
		w.scene.focus = item.node.key
	}
	if host.activate(it) {
		w.refresh()
	}
	return true
}
