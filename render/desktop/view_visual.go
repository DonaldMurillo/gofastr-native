package desktop

import (
	"math"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Visual state of a laid-out view: transforms, opacity and clipping at a
// moment, after offsets, gestures, motion bindings and animations.

// viewAffine maps x, y to a*x + c*y + tx, b*x + d*y + ty.
type viewAffine struct{ a, b, c, d, tx, ty float64 }

func viewIdentity() viewAffine { return viewAffine{a: 1, d: 1} }

func viewTranslate(x, y float64) viewAffine { return viewAffine{a: 1, d: 1, tx: x, ty: y} }

func viewScale(sx, sy float64) viewAffine { return viewAffine{a: sx, d: sy} }

func viewRotate(degrees float64) viewAffine {
	s, c := math.Sincos(degrees * math.Pi / 180)
	return viewAffine{a: c, b: s, c: -s, d: c}
}

// then is m applied first and n after it.
func (m viewAffine) then(n viewAffine) viewAffine {
	return viewAffine{
		a:  n.a*m.a + n.c*m.b,
		b:  n.b*m.a + n.d*m.b,
		c:  n.a*m.c + n.c*m.d,
		d:  n.b*m.c + n.d*m.d,
		tx: n.a*m.tx + n.c*m.ty + n.tx,
		ty: n.b*m.tx + n.d*m.ty + n.ty,
	}
}

func (m viewAffine) apply(p viewPoint) viewPoint {
	return viewPoint{m.a*p.X + m.c*p.Y + m.tx, m.b*p.X + m.d*p.Y + m.ty}
}

func (m viewAffine) invert() (viewAffine, bool) {
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-12 {
		return viewAffine{}, false
	}
	inv := viewAffine{a: m.d / det, b: -m.b / det, c: -m.c / det, d: m.a / det}
	inv.tx = -(inv.a*m.tx + inv.c*m.ty)
	inv.ty = -(inv.b*m.tx + inv.d*m.ty)
	return inv, true
}

// bounds is the axis-aligned box around the rectangle 0..w by 0..h after m.
func (m viewAffine) bounds(w, h float64) viewRect {
	points := [4]viewPoint{m.apply(viewPoint{0, 0}), m.apply(viewPoint{w, 0}), m.apply(viewPoint{0, h}), m.apply(viewPoint{w, h})}
	x0, y0, x1, y1 := points[0].X, points[0].Y, points[0].X, points[0].Y
	for _, p := range points[1:] {
		x0, y0, x1, y1 = min(x0, p.X), min(y0, p.Y), max(x1, p.X), max(y1, p.Y)
	}
	return viewRect{x0, y0, x1 - x0, y1 - y0}
}

// simple reports whether m only translates, so pixels can stay aligned.
func (m viewAffine) simple() bool {
	return m.a == 1 && m.b == 0 && m.c == 0 && m.d == 1
}

// viewVisual is where one item draws at a moment.
type viewVisual struct {
	m     viewAffine // item-local logical pixels to host logical pixels
	alpha float64
	clip  viewRect // in host pixels; every item is at least clipped to the host
}

// viewAnimSample is what an animation contributes at a moment.
type viewAnimSample struct {
	opacity, scale, scaleX, rotation, offsetY float64
}

func restingViewAnim() viewAnimSample {
	return viewAnimSample{opacity: 1, scale: 1, scaleX: 1}
}

// viewAnimDefaults are the duration of one cycle and whether the kind
// repeats until told otherwise, matching the WebView renderer.
func viewAnimDefaults(kind string) (time.Duration, bool) {
	switch kind {
	case "spin":
		return 1200 * time.Millisecond, true
	case "pulse":
		return 1100 * time.Millisecond, true
	case "flip-y":
		return time.Second, true
	case "ease-out":
		return 300 * time.Millisecond, false
	case "fade-out":
		return 350 * time.Millisecond, false
	case "spring":
		return 320 * time.Millisecond, false
	}
	return 300 * time.Millisecond, false
}

func viewEaseOut(t float64) float64 { return 1 - math.Pow(1-t, 3) }

// viewSpring is a damped spring from 0 to 1 over t in 0..1.
func viewSpring(t, damping float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	const omega = 10.0
	zeta := max(0.15, min(1, damping))
	if zeta >= 0.999 {
		return 1 - math.Exp(-omega*t)*(1+omega*t)
	}
	wd := omega * math.Sqrt(1-zeta*zeta)
	return 1 - math.Exp(-zeta*omega*t)*(math.Cos(wd*t)+(zeta*omega/wd)*math.Sin(wd*t))
}

// sampleViewAnimation is animation a, elapsed after it started, and
// whether it is still running. Continuous kinds (spin, pulse, flip-y)
// repeat forever unless RepeatCount sets a count; one-shot kinds run once
// unless RepeatCount repeats them, -1 forever. A finished fade-out stays
// hidden.
func sampleViewAnimation(a *nativeui.ViewAnimation, elapsed time.Duration) (viewAnimSample, bool) {
	s := restingViewAnim()
	if a == nil {
		return s, false
	}
	cycle, continuous := viewAnimDefaults(a.Kind)
	if a.DurationMs > 0 {
		cycle = time.Duration(a.DurationMs) * time.Millisecond
	}
	delay := time.Duration(a.DelayMs) * time.Millisecond
	cycles := 1
	switch {
	case a.RepeatCount < 0:
		cycles = 0
	case a.RepeatCount > 0:
		cycles = a.RepeatCount
	case continuous:
		cycles = 0
	}
	if elapsed < delay {
		switch a.Kind {
		case "ease-out":
			s.opacity = 0
		}
		return s, true
	}
	run := elapsed - delay
	iteration := int(run / cycle)
	frac := float64(run%cycle) / float64(cycle)
	running := true
	if cycles > 0 && iteration >= cycles {
		running = false
		iteration, frac = cycles-1, 1
	}
	if a.AutoReverse && iteration%2 == 1 {
		frac = 1 - frac
	}
	switch a.Kind {
	case "spin":
		if running {
			s.rotation = 360 * frac
		}
	case "pulse":
		if running {
			s.opacity = 0.65 + 0.35*(1-math.Cos(2*math.Pi*frac))/2
		}
	case "flip-y":
		if running {
			s.scaleX = math.Cos(2 * math.Pi * frac)
		}
	case "ease-out":
		s.opacity = viewEaseOut(frac)
	case "fade-out":
		s.opacity = 1 - viewEaseOut(frac)
	case "spring":
		damping := a.Damping
		if damping == 0 {
			damping = 0.55
		}
		s.scale = 0.94 + 0.06*viewSpring(frac, damping)
	}
	return s, running
}

// viewOverride holds properties a motion binding sets on a node.
type viewOverride struct {
	opacity, scale, rotation, offsetX, offsetY    float64
	hasOpacity, hasScale, hasRotation, hasX, hasY bool
}

// viewBindingValue maps input over [inMin, inMax] to [outMin, outMax].
func viewBindingValue(b nativeui.MotionBinding, input float64) float64 {
	span := b.InputMax - b.InputMin
	t := 0.0
	if math.Abs(span) > 1e-9 {
		t = (input - b.InputMin) / span
	}
	if b.Clamp {
		t = max(0, min(1, t))
	}
	return b.OutputMin + (b.OutputMax-b.OutputMin)*t
}

// viewMotionInputs are a motion driver's binding inputs.
func viewMotionInputs(m *nativeui.ViewMotion, st *viewMotionState) (tx, ty, progress, press float64) {
	tx, ty = st.tx, st.ty
	if st.pressed {
		press = 1
	}
	switch m.Axis {
	case "y":
		if span := m.MaxY - m.MinY; math.Abs(span) > 1e-6 {
			progress = (ty - m.MinY) / span
		}
	case "press":
		progress = press
	default:
		if span := m.MaxX - m.MinX; math.Abs(span) > 1e-6 {
			progress = (tx - m.MinX) / span
		}
	}
	return tx, ty, progress, press
}

// overrides are the properties motion bindings set this moment, by key.
func (h *viewHost) overrides() map[string]*viewOverride {
	var out map[string]*viewOverride
	for _, it := range h.order {
		g := it.view.Gestures
		if g == nil || g.Motion == nil || len(g.Motion.Bindings) == 0 {
			continue
		}
		st := h.motionState(it)
		tx, ty, progress, press := viewMotionInputs(g.Motion, st)
		for _, b := range g.Motion.Bindings {
			key := it.key
			if b.TargetID != "" {
				key = "#" + b.TargetID
			}
			input := tx
			switch b.Input {
			case "ty":
				input = ty
			case "progress":
				input = progress
			case "press":
				input = press
			}
			value := viewBindingValue(b, input)
			if out == nil {
				out = map[string]*viewOverride{}
			}
			o := out[key]
			if o == nil {
				o = &viewOverride{}
				out[key] = o
			}
			switch b.Property {
			case "opacity":
				o.opacity, o.hasOpacity = max(0, min(1, value)), true
			case "scale":
				o.scale, o.hasScale = max(0.05, value), true
			case "rotationDeg":
				o.rotation, o.hasRotation = value, true
			case "offsetX":
				o.offsetX, o.hasX = value, true
			case "offsetY":
				o.offsetY, o.hasY = value, true
			}
		}
	}
	return out
}

// visualsAt computes where every item draws at now.
func (h *viewHost) visualsAt(now time.Time) []viewVisual {
	if len(h.order) == 0 {
		return nil
	}
	if cap(h.visuals) < len(h.order) {
		h.visuals = make([]viewVisual, len(h.order))
	}
	h.visuals = h.visuals[:len(h.order)]
	overrides := h.overrides()
	hostClip := viewRect{0, 0, h.size.W, h.size.H}
	h.animating = false
	for _, it := range h.order {
		var parentM viewAffine
		parentAlpha, clip := 1.0, hostClip
		if p := it.parent; p != nil && !it.layer {
			pv := h.visuals[p.index]
			parentM, parentAlpha, clip = pv.m, pv.alpha, pv.clip
			if p.view.Kind == nativeui.ViewScroll || p.view.Style != nil && p.view.Style.ClipToBounds {
				clip = clip.intersect(pv.m.bounds(p.frame.W, p.frame.H))
			}
			if p.layer {
				// An overlay's children stay inside its panel.
				clip = clip.intersect(viewTranslate(p.panel.X, p.panel.Y).then(pv.m).bounds(p.panel.W, p.panel.H))
			}
			if p.view.Kind == nativeui.ViewScroll {
				state := h.nodeState(p.key)
				parentM = viewTranslate(-state.scrollX, -state.scrollY).then(parentM)
			}
		} else {
			parentM = viewIdentity()
		}
		st := viewStyleOf(it.view)
		if it.layer {
			// An overlay's style dresses its panel; the layer stays put.
			st = nativeui.ViewStyle{Opacity: st.Opacity}
		}
		offX, offY, rotation := st.OffsetX, st.OffsetY, st.RotationDeg
		scale, opacity := 1.0, 1.0
		if st.Scale > 0 {
			scale = st.Scale
		}
		if st.Opacity != nil {
			opacity = *st.Opacity
		}
		if it.view.Kind == nativeui.ViewOverlay && !it.view.Open {
			opacity = 0
		}
		if o := overrides[it.key]; o != nil {
			if o.hasOpacity {
				opacity = o.opacity
			}
			if o.hasScale {
				scale = o.scale
			}
			if o.hasRotation {
				rotation = o.rotation
			}
			if o.hasX {
				offX = o.offsetX
			}
			if o.hasY {
				offY = o.offsetY
			}
		}
		if g := it.view.Gestures; g != nil && g.Motion != nil {
			ms := h.motionState(it)
			offX += ms.tx
			offY += ms.ty
		}
		scaleX := scale
		if a := it.view.Animation; a != nil && len(a.Sequence) > 0 {
			pose := h.seqPose(it, now)
			opacity *= pose.opacity
			scale *= pose.scale
			// A turn about the vertical axis draws as a horizontal squash.
			scaleX = scale * math.Cos(pose.rotY*math.Pi/180)
			rotation += pose.rot
			offX += pose.x
			offY += pose.y
		} else if it.view.Animation != nil {
			state := h.nodeState(it.key)
			sample, running := sampleViewAnimation(it.view.Animation, now.Sub(state.animStart))
			if running {
				h.animating = true
			}
			opacity *= sample.opacity
			scale *= sample.scale
			scaleX = scale * sample.scaleX
			rotation += sample.rotation
			offY += sample.offsetY
		}
		cx, cy := it.frame.W/2, it.frame.H/2
		local := viewTranslate(-cx, -cy).
			then(viewScale(scaleX, scale)).
			then(viewRotate(rotation)).
			then(viewTranslate(cx+it.frame.X+offX, cy+it.frame.Y+offY))
		h.visuals[it.index] = viewVisual{m: local.then(parentM), alpha: parentAlpha * opacity, clip: clip}
	}
	return h.visuals
}

// itemAt is the topmost item at p, in host pixels, that want accepts.
// Hidden items and items clipped away at p take nothing.
func (h *viewHost) itemAt(visuals []viewVisual, p viewPoint, want func(*viewItem) bool) *viewItem {
	for i := len(h.order) - 1; i >= 0; i-- {
		it := h.order[i]
		v := visuals[i]
		if v.alpha <= 0.01 || !v.clip.contains(p) || want != nil && !want(it) {
			continue
		}
		inv, ok := v.m.invert()
		if !ok {
			continue
		}
		local := inv.apply(p)
		if local.X >= 0 && local.Y >= 0 && local.X < it.frame.W && local.Y < it.frame.H {
			return it
		}
	}
	return nil
}

// localPoint is p, in host pixels, in item's own pixels.
func (h *viewHost) localPoint(visuals []viewVisual, it *viewItem, p viewPoint) viewPoint {
	inv, ok := visuals[it.index].m.invert()
	if !ok {
		return viewPoint{-1, -1}
	}
	return inv.apply(p)
}
