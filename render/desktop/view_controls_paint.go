package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// What images, text inputs, sliders, pickers and overlays draw.

// viewChevron is a menu picker's down chevron in the 24 by 24 viewBox.
const viewChevron = "M 6 9 L 12 15 L 18 9"

// controlOps are the drawing steps of an image, a value control or an
// overlay, over its decoration. inside places an op in a part of the
// node's box.
func (h *viewHost) controlOps(it *viewItem, base viewOp, vis viewVisual, inside func(viewRect) viewOp, focused bool) []viewOp {
	v := it.view
	st := viewStyleOf(v)
	// clipTo keeps an op inside a part of the node's box.
	clipTo := func(op viewOp, r viewRect) viewOp {
		op.clip = op.clip.intersect(viewTranslate(r.X, r.Y).then(vis.m).bounds(r.W, r.H))
		return op
	}
	box := func(r viewRect, spec viewBoxSpec) viewOp {
		op := inside(r)
		spec.w, spec.h = r.W, r.H
		op.kind, op.box = viewOpBox, spec
		return op
	}
	label := func(r viewRect, text string, font viewFont, ink viewColor, align string) viewOp {
		op := clipTo(inside(r), r)
		op.kind = viewOpText
		op.text = viewTextOp{lines: []string{text}, font: font, ink: ink, center: true, align: align}
		return op
	}
	fill, rim := h.defaultControl()
	accent := h.accent()
	if c, ok := parseViewColor(v.TintHex); ok && v.Kind != nativeui.ViewImage {
		accent = c
	}
	var ops []viewOp
	switch v.Kind {
	case nativeui.ViewImage:
		top, leading, bottom, trailing := viewPaddingOf(v)
		inner := viewRect{leading, top, max(0, it.frame.W-leading-trailing), max(0, it.frame.H-top-bottom)}
		if inner.empty() {
			return nil
		}
		radius := 0.0
		if st.Border != nil {
			radius = st.Border.Radius
		}
		spec := viewImageSpec{source: v.ImageSource, w: inner.W, h: inner.H, mode: v.ContentMode,
			radius: viewClipRadius(st, inner.W, inner.H, radius)}
		if c, ok := parseViewColor(v.PlaceholderHex); ok {
			spec.placeholder = c
		} else if !viewDecode(v.ImageSource).ok {
			// A picture the window cannot show keeps its box visible.
			spec.placeholder = fill.withAlpha(0.6)
		}
		if c, ok := parseViewColor(v.TintHex); ok {
			spec.tint, spec.tinted = c, true
		}
		op := clipTo(inside(inner), viewRect{0, 0, it.frame.W, it.frame.H})
		op.kind, op.image = viewOpImage, spec
		ops = append(ops, op)
	case nativeui.ViewTextInput:
		top, leading, bottom, trailing := viewInputPadding(v)
		inner := viewRect{leading, top, max(0, it.frame.W-leading-trailing), max(0, it.frame.H-top-bottom)}
		value := v.Value
		e := (*viewEdit)(nil)
		if state := h.states[it.key]; state != nil && state.edit != nil {
			e, value = state.edit, state.edit.value
		}
		lines, placeholder := viewInputLines(v, value)
		ink := h.inkOf(v)
		lh := it.font.lineHeight()
		line, caretX, scroll := 0, 0.0, 0.0
		if e != nil {
			line, caretX, scroll = h.caretAt(it, e, inner.W)
		}
		if placeholder {
			ink, scroll = ink.withAlpha(0.45), 0
		}
		if len(lines) > 0 {
			area := viewRect{inner.X - scroll, inner.Y, inner.W + scroll, inner.H}
			op := clipTo(inside(area), inner)
			op.kind = viewOpText
			op.text = viewTextOp{lines: lines, font: it.font, ink: ink, align: "leading", center: !v.Multiline}
			ops = append(ops, op)
		}
		if focused && h.focus == it.key && !v.Disabled {
			radius := 8.0
			if st.Border != nil {
				radius = st.Border.Radius
			}
			ring := box(viewRect{0, 0, it.frame.W, it.frame.H}, viewBoxSpec{radius: viewClipRadius(st, it.frame.W, it.frame.H, radius),
				borderWidth: 2, border: viewPaint{solid: h.accent()}})
			ring.key = ""
			ops = append(ops, ring)
			y := inner.Y + float64(line)*lh
			if !v.Multiline {
				y = inner.Y + (inner.H-lh)/2
			}
			if placeholder {
				caretX = 0
			}
			caret := box(viewRect{inner.X + caretX - scroll, y + 2, 1.5, lh - 4}, viewBoxSpec{fill: viewPaint{solid: h.inkOf(v)}})
			ops = append(ops, clipTo(caret, viewRect{inner.X - 1, inner.Y, inner.W + 2, inner.H}))
		}
	case nativeui.ViewSlider:
		x0, x1, cy := viewSliderTrack(it)
		t := 0.0
		if span := v.Max - v.Min; span > 0 {
			t = max(0, min(1, (h.sliderValue(it)-v.Min)/span))
		}
		at := x0 + (x1-x0)*t
		ops = append(ops,
			box(viewRect{x0, cy - 2, max(0, x1-x0), 4}, viewBoxSpec{radius: 2, fill: viewPaint{solid: rim}}),
			box(viewRect{x0, cy - 2, max(0, at-x0), 4}, viewBoxSpec{radius: 2, fill: viewPaint{solid: accent}}),
			box(viewRect{at - viewSliderThumb/2, cy - viewSliderThumb/2, viewSliderThumb, viewSliderThumb},
				viewBoxSpec{radius: viewSliderThumb / 2, fill: viewPaint{solid: viewKnob}, borderWidth: 1, border: viewPaint{solid: rim}}))
	case nativeui.ViewPicker:
		selected := h.pickerSelected(it)
		if v.PickerStyle == "menu" {
			top, leading, bottom, trailing := viewInputPadding(v)
			inner := viewRect{leading, top, max(0, it.frame.W-leading-trailing-viewChevronW), max(0, it.frame.H-top-bottom)}
			text, ink := "Choose…", h.inkOf(v).withAlpha(0.45)
			if i := viewPickerIndex(v, selected); i >= 0 {
				text, ink = v.Options[i].Label, h.inkOf(v)
			}
			ops = append(ops, label(inner, text, it.font, ink, "leading"))
			chevron := inside(viewRect{it.frame.W - trailing - viewChevronW, (it.frame.H - viewChevronW) / 2, viewChevronW, viewChevronW})
			chevron.kind = viewOpVector
			chevron.vector = viewVectorSpec{path: viewChevron, color: h.inkOf(v).withAlpha(0.7), thickness: 2, w: viewChevronW, h: viewChevronW}
			ops = append(ops, chevron)
			break
		}
		n := len(v.Options)
		if n == 0 {
			break
		}
		track := h.decoration(it)
		if !track.visible() {
			track = viewBoxSpec{fill: viewPaint{solid: fill}, borderWidth: 1, border: viewPaint{solid: rim}}
		}
		track.radius = viewClipRadius(st, it.frame.W, it.frame.H, max(track.radius, 8))
		ops = append(ops, box(viewRect{0, 0, it.frame.W, it.frame.H}, track))
		segW := (it.frame.W - 4) / float64(n)
		chip := viewRGB(72, 82, 96)
		chipInk := h.inkOf(v)
		if h.isLight() {
			chip = viewControlLight
		}
		if _, ok := parseViewColor(v.TintHex); ok {
			chip, chipInk = accent, viewKnob
		}
		for i, option := range v.Options {
			r := viewRect{2 + float64(i)*segW, 2, segW, it.frame.H - 4}
			font, ink := it.font, h.inkOf(v)
			if option.Value == selected {
				ops = append(ops, box(r, viewBoxSpec{radius: 6, fill: viewPaint{solid: chip}}))
				font.bold, ink = true, chipInk
			}
			ops = append(ops, label(r, option.Label, font, ink, "center"))
		}
	case nativeui.ViewOverlay:
		scrim := viewColor{0, 0, 0, 0.4}
		if c, ok := parseViewColor(v.BackdropHex); ok {
			scrim = c
		}
		if v.OverlayStyle != "fullscreen" || scrim.A > 0 {
			op := box(viewRect{0, 0, it.frame.W, it.frame.H}, viewBoxSpec{fill: viewPaint{solid: scrim}})
			op.key = ""
			ops = append(ops, op)
		}
		if spec := h.panelDecoration(it); spec.visible() {
			ops = append(ops, box(it.panel, spec))
		}
	}
	return ops
}

// menuOps draw an open menu picker's list over the view.
func (h *viewHost) menuOps(visuals []viewVisual) []viewOp {
	it, list, ok := h.menuBox(visuals)
	if !ok {
		return nil
	}
	clip := viewRect{0, 0, h.size.W, h.size.H}
	fill, rim := h.defaultControl()
	at := viewTranslate(list.X, list.Y)
	ops := []viewOp{{kind: viewOpBox, m: at, alpha: 1, clip: clip, w: list.W, h: list.H,
		box: viewBoxSpec{w: list.W, h: list.H, radius: 8, fill: viewPaint{solid: fill}, borderWidth: 1, border: viewPaint{solid: rim},
			shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 8, Opacity: 0.3, DY: 3}}}}
	selected := h.pickerSelected(it)
	for i, option := range it.view.Options {
		row := viewTranslate(list.X+4, list.Y+4+float64(i)*viewMenuRow)
		w := list.W - 8
		if i == h.menuIndex {
			ops = append(ops, viewOp{kind: viewOpBox, m: row, alpha: 1, clip: clip, w: w, h: viewMenuRow,
				box: viewBoxSpec{w: w, h: viewMenuRow, radius: 6, fill: viewPaint{solid: h.accent().withAlpha(0.28)}}})
		}
		font := it.font
		font.bold = option.Value == selected
		text := viewTranslate(viewInputPadX, 0).then(row)
		ops = append(ops, viewOp{kind: viewOpText, m: text, alpha: 1, clip: clip, w: w - 2*viewInputPadX, h: viewMenuRow,
			text: viewTextOp{lines: []string{option.Label}, font: font, ink: h.defaultInk(), center: true, align: "leading"}})
	}
	return ops
}
