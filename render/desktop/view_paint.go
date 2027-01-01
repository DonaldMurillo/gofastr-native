package desktop

import (
	"strconv"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// What a view draws, as a list of operations in paint order. The GPU
// window turns each into textures and text; the model tests read the list.

type viewOpKind uint8

const (
	viewOpBox    viewOpKind = iota // a decoration, divider, wash or focus ring
	viewOpText                     // lines of text
	viewOpVector                   // a vector icon
	viewOpIcon                     // a nativeui icon on a button
	viewOpImage                    // an image node's picture
)

// viewOp is one drawing step. m maps the op's own logical pixels, a w by h
// box, to the host's; clip is in host pixels.
type viewOp struct {
	kind  viewOpKind
	key   string // the item it draws, or "" for overlays
	m     viewAffine
	alpha float64
	clip  viewRect
	w, h  float64

	box    viewBoxSpec
	text   viewTextOp
	vector viewVectorSpec
	image  viewImageSpec
	icon   nativeui.Icon
	ink    viewColor
}

// viewTextOp is text laid out in the op's box: lines from the top, each
// placed by align, or the block centered when center is set.
type viewTextOp struct {
	lines  []string
	font   viewFont
	ink    viewColor
	align  string
	center bool
	shadow *nativeui.ShadowStyle
}

var (
	viewInk             = viewRGB(234, 240, 247)
	viewInkLight        = viewRGB(17, 24, 39)
	viewBgLight         = viewRGB(244, 246, 249)
	viewAccent          = viewRGB(107, 219, 231)
	viewAccentLight     = viewRGB(14, 116, 144)
	viewControl         = viewRGB(42, 49, 58)
	viewControlRim      = viewRGB(63, 73, 86)
	viewControlLight    = viewRGB(255, 255, 255)
	viewControlRimLight = viewRGB(203, 213, 225)
	viewDividerInk      = viewColor{1, 1, 1, 0.16}
	viewDividerInkLight = viewColor{0, 0, 0, 0.14}
	viewVectorInk       = viewColor{0xF8 / 255.0, 0xFA / 255.0, 0xFC / 255.0, 1}
	viewKnob            = viewRGB(248, 250, 252)
)

// viewDisabledAlpha dims a disabled control.
const viewDisabledAlpha = 0.45

func (h *viewHost) isLight() bool {
	return h.content.theme != nil && h.content.theme.Appearance == "light"
}

func (h *viewHost) defaultInk() viewColor {
	if h.isLight() {
		return viewInkLight
	}
	return viewInk
}

func (h *viewHost) defaultControl() (fill, rim viewColor) {
	if h.isLight() {
		return viewControlLight, viewControlRimLight
	}
	return viewControl, viewControlRim
}

func (h *viewHost) accent() viewColor {
	if t := h.content.theme; t != nil && t.AccentHex != "" {
		if c, ok := parseViewColor(t.AccentHex); ok {
			return c
		}
	}
	if h.isLight() {
		return viewAccentLight
	}
	return viewAccent
}

// viewBlurTint stands in for a translucent material, which the GPU window
// does not blur.
func viewBlurTint(blur string) viewColor {
	switch blur {
	case "light":
		return viewColor{1, 1, 1, 0.62}
	case "ultra-thin-dark":
		return viewColor{0.06, 0.07, 0.09, 0.45}
	case "system":
		return viewColor{0.16, 0.18, 0.22, 0.7}
	}
	return viewColor{0.06, 0.07, 0.09, 0.72}
}

// decoration is a node's style as a box, with the default look of a
// button that has no background of its own.
func (h *viewHost) decoration(it *viewItem) viewBoxSpec {
	v := it.view
	spec := viewBoxSpec{w: it.frame.W, h: it.frame.H}
	st := viewStyleOf(v)
	if st.Background != nil {
		spec.fill = viewPaintOfFill(st.Background)
	} else if st.Blur != "" {
		spec.fill = viewPaint{solid: viewBlurTint(st.Blur)}
	}
	if b := st.Border; b != nil {
		spec.radius = b.Radius
		if b.Width > 0 {
			spec.borderWidth = b.Width
			if b.Gradient != nil {
				spec.border = viewPaint{gradient: b.Gradient}
			} else if c, ok := parseViewColor(b.ColorHex); ok {
				spec.border = viewPaint{solid: c}
			}
		}
	}
	spec.shadow = st.Shadow
	fielded := v.Kind == nativeui.ViewTextInput || v.Kind == nativeui.ViewPicker
	if (v.Kind == nativeui.ViewButton || fielded) && st.Background == nil && st.Blur == "" {
		fill, rim := h.defaultControl()
		spec.fill = viewPaint{solid: fill}
		if spec.borderWidth == 0 {
			spec.borderWidth, spec.border = 1, viewPaint{solid: rim}
		}
		if st.Border == nil {
			spec.radius = 8
		}
	}
	spec.radius = viewClipRadius(st, spec.w, spec.h, spec.radius)
	return spec
}

// panelDecoration is an overlay panel's box: the overlay's style, or a
// plain sheet in the theme's colors.
func (h *viewHost) panelDecoration(it *viewItem) viewBoxSpec {
	v := it.view
	st := viewStyleOf(v)
	spec := viewBoxSpec{w: it.panel.W, h: it.panel.H}
	switch v.OverlayStyle {
	case "fullscreen":
	case "popover":
		spec.radius = 12
	case "center":
		spec.radius = 14
	default:
		spec.radius = 16
	}
	if st.Background != nil {
		spec.fill = viewPaintOfFill(st.Background)
	} else if st.Blur != "" {
		spec.fill = viewPaint{solid: viewBlurTint(st.Blur)}
	} else if h.isLight() {
		spec.fill = viewPaint{solid: viewControlLight}
	} else {
		spec.fill = viewPaint{solid: viewRGB(28, 32, 39)}
	}
	if b := st.Border; b != nil {
		spec.radius = b.Radius
		if b.Width > 0 {
			spec.borderWidth = b.Width
			if b.Gradient != nil {
				spec.border = viewPaint{gradient: b.Gradient}
			} else if c, ok := parseViewColor(b.ColorHex); ok {
				spec.border = viewPaint{solid: c}
			}
		}
	}
	spec.shadow = st.Shadow
	spec.radius = viewClipRadius(st, spec.w, spec.h, spec.radius)
	return spec
}

func (h *viewHost) inkOf(v *nativeui.View) viewColor {
	if t := v.Typography; t != nil && t.ColorHex != "" {
		if c, ok := parseViewColor(t.ColorHex); ok {
			return c
		}
	}
	return h.defaultInk()
}

func viewTextShadow(v *nativeui.View) *nativeui.ShadowStyle {
	if v.Typography != nil {
		return v.Typography.Shadow
	}
	return nil
}

// paintOps lists what the view draws at now. focused reports whether the
// host node has the window's focus, which shows its focused target.
func viewUsesInnerArea(st nativeui.ViewStyle, safeAreaTop float64) bool {
	return st.Padding != nil || (st.SafeArea && safeAreaTop > 0)
}

func (h *viewHost) paintOps(now time.Time, focused bool) []viewOp {
	if len(h.order) == 0 {
		return nil
	}
	visuals := h.visualsAt(now)
	var ops []viewOp
	if t := h.content.theme; t != nil && t.Background != nil {
		ops = append(ops, viewOp{kind: viewOpBox, m: viewIdentity(), alpha: 1, clip: viewRect{0, 0, h.size.W, h.size.H},
			w: h.size.W, h: h.size.H, box: viewBoxSpec{w: h.size.W, h: h.size.H, fill: viewPaintOfFill(t.Background)}})
	} else if h.isLight() {
		ops = append(ops, viewOp{kind: viewOpBox, m: viewIdentity(), alpha: 1, clip: viewRect{0, 0, h.size.W, h.size.H},
			w: h.size.W, h: h.size.H, box: viewBoxSpec{w: h.size.W, h: h.size.H, fill: viewPaint{solid: viewBgLight}}})
	}
	// Overlays (washes, highlights and the focus ring) go over a node's
	// whole subtree, so they wait until its last descendant is drawn.
	type pending struct {
		end int
		op  viewOp
	}
	var overlays []pending
	flush := func(index int) {
		for len(overlays) > 0 && overlays[len(overlays)-1].end <= index {
			ops = append(ops, overlays[len(overlays)-1].op)
			overlays = overlays[:len(overlays)-1]
		}
	}
	press := h.press
	var indicators []viewOp
	for _, it := range h.order {
		flush(it.index)
		vis := visuals[it.index]
		if vis.alpha <= 0.003 || vis.clip.empty() {
			continue
		}
		v := it.view
		alpha := vis.alpha
		if v.Disabled && (v.Kind == nativeui.ViewButton || v.Kind == nativeui.ViewSwitch || viewIsControl(v)) {
			alpha *= viewDisabledAlpha
		}
		base := viewOp{key: it.key, m: vis.m, alpha: alpha, clip: vis.clip, w: it.frame.W, h: it.frame.H}
		if v.Kind != nativeui.ViewSwitch && v.Kind != nativeui.ViewOverlay &&
			!(v.Kind == nativeui.ViewPicker && v.PickerStyle != "menu") {
			if spec := h.decoration(it); spec.visible() {
				op := base
				op.kind, op.box = viewOpBox, spec
				ops = append(ops, op)
			}
		}
		top, leading, bottom, trailing := h.paddingOf(v)
		inner := viewRect{leading, top, max(0, it.frame.W-leading-trailing), max(0, it.frame.H-top-bottom)}
		inside := func(r viewRect) viewOp {
			op := base
			op.m = viewTranslate(r.X, r.Y).then(vis.m)
			op.w, op.h = r.W, r.H
			return op
		}
		switch v.Kind {
		case nativeui.ViewText:
			if len(it.lines) > 0 {
				op := inside(inner)
				align := ""
				if v.Typography != nil {
					align = v.Typography.Align
				}
				op.kind, op.text = viewOpText, viewTextOp{lines: it.lines, font: it.font, ink: h.inkOf(v), align: align, shadow: viewTextShadow(v)}
				ops = append(ops, op)
			}
		case nativeui.ViewButton, nativeui.ViewBadge:
			label := v.Label
			area := viewRect{0, 0, it.frame.W, it.frame.H}
			if v.Style != nil && viewUsesInnerArea(*v.Style, h.safeAreaTop) {
				area = inner
			}
			if v.Kind == nativeui.ViewButton && v.Icon != "" {
				textWidth := h.text.advance(label, it.font)
				iconX := area.X + (area.W-textWidth-viewIconSize)/2
				if label != "" {
					iconX -= 3
				}
				icon := inside(viewRect{iconX, area.Y + (area.H-viewIconSize)/2, viewIconSize, viewIconSize})
				icon.kind, icon.icon, icon.ink = viewOpIcon, v.Icon, h.inkOf(v)
				ops = append(ops, icon)
				if label != "" {
					area.X, area.W = iconX+viewIconSize+6, textWidth
				}
			}
			if label != "" {
				op := inside(area)
				op.kind = viewOpText
				op.text = viewTextOp{lines: []string{label}, font: it.font, ink: h.inkOf(v), center: true, shadow: viewTextShadow(v)}
				ops = append(ops, op)
			}
		case nativeui.ViewSwitch:
			track := viewRect{inner.X + inner.W - viewSwitchTrack, inner.Y + (inner.H-viewSwitchKnob)/2, viewSwitchTrack, viewSwitchKnob}
			_, fill := h.defaultControl()
			if v.Checked {
				fill = h.accent()
				if c, ok := parseViewColor(v.TintHex); ok {
					fill = c
				}
			}
			op := inside(track)
			op.kind, op.box = viewOpBox, viewBoxSpec{w: track.W, h: track.H, radius: track.H / 2, fill: viewPaint{solid: fill}}
			ops = append(ops, op)
			knob := viewSwitchKnob - 4.0
			x := track.X + 2
			if v.Checked {
				x = track.X + track.W - 2 - knob
			}
			op = inside(viewRect{x, track.Y + 2, knob, knob})
			op.kind, op.box = viewOpBox, viewBoxSpec{w: knob, h: knob, radius: knob / 2, fill: viewPaint{solid: viewKnob}}
			ops = append(ops, op)
			if v.Label != "" {
				op := inside(viewRect{inner.X, inner.Y, max(0, inner.W-viewSwitchTrack-10), inner.H})
				op.kind = viewOpText
				op.text = viewTextOp{lines: []string{v.Label}, font: it.font, ink: h.inkOf(v), center: true, align: "leading", shadow: viewTextShadow(v)}
				ops = append(ops, op)
			}
		case nativeui.ViewDivider:
			ink := viewDividerInk
			if h.isLight() {
				ink = viewDividerInkLight
			}
			if c, ok := parseViewColor(v.TintHex); ok {
				ink = c
			}
			op := base
			op.kind, op.box = viewOpBox, viewBoxSpec{w: it.frame.W, h: it.frame.H, fill: viewPaint{solid: ink}}
			ops = append(ops, op)
		case nativeui.ViewVector:
			ink := viewVectorInk
			if h.isLight() {
				ink = viewInkLight
			}
			if c, ok := parseViewColor(v.TintHex); ok {
				ink = c
			}
			op := inside(inner)
			op.kind, op.vector = viewOpVector, viewVectorSpec{path: v.PathData, color: ink, thickness: v.Thickness, w: inner.W, h: inner.H}
			ops = append(ops, op)
		case nativeui.ViewScroll:
			if st := viewStyleOf(v); st.ShowsIndicator {
				if op, ok := h.indicator(it, base); ok {
					indicators = append(indicators, op)
				}
			}
		case nativeui.ViewImage, nativeui.ViewTextInput, nativeui.ViewSlider, nativeui.ViewPicker, nativeui.ViewOverlay:
			ops = append(ops, h.controlOps(it, base, vis, inside, focused)...)
		}
		radius := 0.0
		if v.Style != nil && v.Style.Border != nil {
			radius = v.Style.Border.Radius
		} else if v.Kind == nativeui.ViewButton || v.Kind == nativeui.ViewTextInput || v.Kind == nativeui.ViewPicker {
			radius = 8
		}
		radius = viewClipRadius(viewStyleOf(v), it.frame.W, it.frame.H, radius)
		wash := func(c viewColor) {
			op := base
			op.key = ""
			op.kind, op.box = viewOpBox, viewBoxSpec{w: it.frame.W, h: it.frame.H, radius: radius, fill: viewPaint{solid: c}}
			overlays = append(overlays, pending{it.end, op})
		}
		for _, flash := range h.flashes {
			if flash.key == it.key {
				t := float64(now.Sub(flash.start)) / float64(viewFlashTime)
				wash(flash.color.withAlpha(max(0, 1-t)))
			}
		}
		if press != nil && press.dragging && press.hover == it.key && v.Gestures != nil && v.Gestures.DropTarget != nil {
			c := h.accent().withAlpha(0.25)
			if hex := v.Gestures.DropTarget.HighlightTintHex; hex != "" {
				if parsed, ok := parseViewColor(hex); ok {
					c = parsed.withAlpha(0.35)
				}
			}
			wash(c)
		}
		if focused && h.focus == it.key && v.Kind != nativeui.ViewTextInput {
			op := base
			op.key = ""
			op.alpha = 1
			op.kind, op.box = viewOpBox, viewBoxSpec{w: it.frame.W, h: it.frame.H, radius: radius, borderWidth: 2, border: viewPaint{solid: h.accent()}}
			overlays = append(overlays, pending{it.end, op})
		}
	}
	flush(len(h.order))
	ops = append(ops, indicators...)
	ops = append(ops, h.menuOps(visuals)...)
	if press != nil && press.dragging {
		ops = append(ops, h.dragPreview(press)...)
	}
	return ops
}

// indicator is a scroll area's thin bar along its trailing or bottom edge.
func (h *viewHost) indicator(it *viewItem, base viewOp) (viewOp, bool) {
	state := h.nodeState(it.key)
	limitX, limitY := it.scrollLimit()
	op := base
	op.key = ""
	op.kind = viewOpBox
	const thickness = 3.0
	switch {
	case limitY > 0:
		length := max(24, it.frame.H*it.frame.H/it.content.H)
		y := (it.frame.H - length) * state.scrollY / limitY
		op.m = viewTranslate(it.frame.W-thickness-2, y).then(base.m)
		op.w, op.h = thickness, length
	case limitX > 0:
		length := max(24, it.frame.W*it.frame.W/it.content.W)
		x := (it.frame.W - length) * state.scrollX / limitX
		op.m = viewTranslate(x, it.frame.H-thickness-2).then(base.m)
		op.w, op.h = length, thickness
	default:
		return viewOp{}, false
	}
	op.clip = base.clip
	fill := viewColor{1, 1, 1, 0.45}
	if h.isLight() {
		fill = viewColor{0, 0, 0, 0.35}
	}
	op.box = viewBoxSpec{w: op.w, h: op.h, radius: thickness / 2, fill: viewPaint{solid: fill}}
	return op, true
}

// dragPreview is the puck that follows the pointer during a drag: the
// source's PreviewLabel on its PreviewTintHex, with the count when
// circling multiplied it.
func (h *viewHost) dragPreview(press *viewPress) []viewOp {
	source := h.items[press.drag]
	if source == nil || source.view.Disabled || source.view.Gestures == nil || source.view.Gestures.Draggable == nil {
		return nil
	}
	drag := source.view.Gestures.Draggable
	tint := h.accent().withAlpha(0.92)
	if c, ok := parseViewColor(drag.PreviewTintHex); ok {
		tint = c
	}
	label := drag.PreviewLabel
	if press.count > 1 || press.remove {
		count := press.count
		if press.remove {
			count = -count
		}
		if label != "" {
			label += " "
		}
		label += "×" + strconv.Itoa(count)
	}
	font := viewFont{size: 12, bold: true}
	w := max(44, h.text.advance(label, font)+20)
	const size = 44.0
	at := viewTranslate(press.pointer.X-w/2, press.pointer.Y-size-8)
	clip := viewRect{0, 0, h.size.W, h.size.H}
	ops := []viewOp{{kind: viewOpBox, m: at, alpha: 0.95, clip: clip, w: w, h: size,
		box: viewBoxSpec{w: w, h: size, radius: size / 2, fill: viewPaint{solid: tint}}}}
	if label != "" {
		ops = append(ops, viewOp{kind: viewOpText, m: at, alpha: 1, clip: clip, w: w, h: size,
			text: viewTextOp{lines: []string{label}, font: font, ink: viewKnob, center: true}})
	}
	return ops
}
