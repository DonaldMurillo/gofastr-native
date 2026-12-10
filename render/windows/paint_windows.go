package windows

import (
	"unsafe"
)

// paint fills the base color, the rounded content layer beside the
// navigation pane, and the divider between master and detail panes.
func (w *window) paint() {
	var ps paintStruct
	dc, _, _ := beginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	area := clientRect(w.hwnd)
	w.fill(dc, area, w.colors.base)
	// The content layer runs to the window's bottom and holds the status
	// line. Beside the navigation pane only its top-left corner is
	// rounded: the other corners run past the window's edges.
	content := rect{Left: int32(w.navWidth), Top: 0, Right: area.Right, Bottom: area.Bottom}
	if w.navWidth > 0 {
		outer := content
		outer.Right += int32(w.px(cornerEP) * 2)
		outer.Bottom += int32(w.px(cornerEP) * 2)
		w.roundRect(dc, outer, w.colors.layer, w.colors.stroke, w.px(cornerEP))
	} else {
		w.fill(dc, content, w.colors.layer)
	}
	if w.divider >= 0 {
		bottom := area.Bottom - int32(w.px(statusEP))
		w.fill(dc, rect{Left: int32(w.divider), Top: content.Top + 1, Right: int32(w.divider) + 1, Bottom: bottom}, w.colors.stroke)
	}
}

func (w *window) fill(dc uintptr, area rect, color uint32) {
	brush, _, _ := createSolidBrush.Call(uintptr(color))
	fillRect.Call(dc, uintptr(unsafe.Pointer(&area)), brush)
	deleteObject.Call(brush)
}

// roundRect fills area with a rounded rectangle outlined in stroke.
func (w *window) roundRect(dc uintptr, area rect, fill, stroke uint32, radius int) {
	brush, _, _ := createSolidBrush.Call(uintptr(fill))
	pen, _, _ := createPen.Call(0, 1, uintptr(stroke)) // PS_SOLID
	oldBrush, _, _ := selectObject.Call(dc, brush)
	oldPen, _, _ := selectObject.Call(dc, pen)
	roundRect.Call(dc, uintptr(area.Left), uintptr(area.Top), uintptr(area.Right), uintptr(area.Bottom), uintptr(radius*2), uintptr(radius*2))
	selectObject.Call(dc, oldBrush)
	selectObject.Call(dc, oldPen)
	deleteObject.Call(brush)
	deleteObject.Call(pen)
}

// ring draws the keyboard focus visual: a 2 px rounded outline.
func (w *window) ring(dc uintptr, area rect, radius int) {
	pen, _, _ := createPen.Call(0, uintptr(w.px(2)), uintptr(w.colors.text))
	hollow, _, _ := getStockObject.Call(5) // NULL_BRUSH
	oldBrush, _, _ := selectObject.Call(dc, hollow)
	oldPen, _, _ := selectObject.Call(dc, pen)
	inset := int32(w.px(1))
	roundRect.Call(dc, uintptr(area.Left+inset), uintptr(area.Top+inset), uintptr(area.Right-inset+1), uintptr(area.Bottom-inset+1), uintptr(radius*2), uintptr(radius*2))
	selectObject.Call(dc, oldBrush)
	selectObject.Call(dc, oldPen)
	deleteObject.Call(pen)
}

func (w *window) text(dc uintptr, text string, area rect, font uintptr, color uint32, format uintptr) {
	if text == "" {
		return
	}
	old, _, _ := selectObject.Call(dc, font)
	setTextColor.Call(dc, uintptr(color))
	setBkMode.Call(dc, 1) // TRANSPARENT
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&area)), format|dtNoPrefix)
	selectObject.Call(dc, old)
}

// pill draws the accent indicator at the left of a selected row or tab.
func (w *window) pill(dc uintptr, area rect) {
	height := int32(w.px(pillHeightEP))
	top := area.Top + (int32(area.height())-height)/2
	bar := rect{Left: area.Left, Top: top, Right: area.Left + int32(w.px(pillWidthEP)), Bottom: top + height}
	w.roundRect(dc, bar, w.colors.accent, w.colors.accent, w.px(2))
}

func inset(area rect, dx, dy int) rect {
	return rect{Left: area.Left + int32(dx), Top: area.Top + int32(dy), Right: area.Right - int32(dx), Bottom: area.Bottom - int32(dy)}
}

func (w *window) drawButton(item *drawItem) {
	b := w.byHandle[item.Item]
	if b == nil {
		return
	}
	dc, area := item.DC, item.Rect
	w.fill(dc, area, w.colors.layer)
	pressed := item.ItemState&odsSelected != 0
	radius := w.px(4)
	switch b.kind {
	case kindMedia:
		w.drawMediaCard(dc, area, b.media, pressed, w.hot == b.hwnd)
	case kindDisclosure:
		if pressed {
			w.roundRect(dc, area, w.colors.pressed, w.colors.pressed, radius)
		} else if w.hot == b.hwnd {
			w.roundRect(dc, area, w.colors.hover, w.colors.hover, radius)
		}
		glyph := area
		glyph.Right = glyph.Left + int32(w.px(32))
		w.text(dc, string(b.glyph), glyph, w.fonts.iconSmall, w.colors.text, dtCenter|dtVCenter|dtSingleLine)
		label := area
		label.Left = glyph.Right
		w.text(dc, b.label, label, w.fonts.body, w.colors.text, dtVCenter|dtSingleLine)
	case kindPlain, kindLoad, kindDismiss, kindBack, kindOpenRow, kindMoveUp, kindMoveDown, kindPDFPage, kindTableSort, kindCancelOCR:
		if b.kind == kindBack && b.glyph != 0 {
			w.drawIconButton(dc, area, b, item, pressed, radius)
			break
		}
		fill := w.colors.layer
		if pressed {
			fill = w.colors.pressed
		} else if w.hot == b.hwnd {
			fill = w.colors.hover
		}
		w.roundRect(dc, area, fill, w.colors.secondary, radius)
		color := w.colors.text
		if item.ItemState&odsDisabled != 0 {
			color = w.colors.secondary
		}
		w.text(dc, b.label, area, w.fonts.body, color, dtCenter|dtVCenter|dtSingleLine)
	case kindAccent:
		color := w.colors.accent
		if pressed {
			color = lighten(color, 20)
		} else if w.hot == b.hwnd {
			color = lighten(color, 10)
		}
		w.roundRect(dc, area, color, color, radius)
		w.text(dc, b.label, area, w.fonts.body, w.colors.onAccent, dtCenter|dtVCenter|dtSingleLine)
	default:
		w.drawIconButton(dc, area, b, item, pressed, radius)
	}
	if item.ItemState&odsFocus != 0 && item.ItemState&odsNoFocusRect == 0 {
		w.ring(dc, area, radius)
	}
}

func (w *window) drawNavItem(item *drawItem) {
	dc, area := item.DC, item.Rect
	w.fill(dc, area, w.colors.base)
	index := int(int32(item.ItemID))
	if index < 0 || index >= len(w.frame.Tabs) {
		return
	}
	tab := w.frame.Tabs[index]
	selected := item.ItemState&odsSelected != 0
	box := inset(area, w.px(tightEP), w.px(2))
	switch {
	case selected:
		w.roundRect(dc, box, w.colors.selected, w.colors.selected, w.px(4))
		w.pill(dc, box)
	case index == w.navHot:
		w.roundRect(dc, box, w.colors.hover, w.colors.hover, w.px(4))
	}
	x := box.Left + int32(w.px(marginEP))
	if glyph := Glyphs[tab.Icon]; glyph != 0 {
		icon := rect{Left: x, Top: box.Top, Right: x + int32(w.px(20)), Bottom: box.Bottom}
		w.text(dc, string(glyph), icon, w.fonts.icon, w.colors.text, dtCenter|dtVCenter|dtSingleLine)
		x += int32(w.px(20 + marginEP))
	}
	label := rect{Left: x, Top: box.Top, Right: box.Right - int32(w.px(gapEP)), Bottom: box.Bottom}
	w.text(dc, tab.Label, label, w.fonts.body, w.colors.text, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
	if item.ItemState&odsFocus != 0 && item.ItemState&odsNoFocusRect == 0 {
		w.ring(dc, box, w.px(4))
	}
}

// drawRow draws one list row: the title in the text color and the detail
// line below it in the secondary color.
func (w *window) drawRow(p *pane, dc uintptr, index int) {
	if p.view.List == nil || index < 0 || index >= len(p.view.List.Rows) {
		return
	}
	row := p.view.List.Rows[index]
	area := rect{Left: 0} // LVIR_BOUNDS
	sendPtr(p.list, lvmGetItemRect, uintptr(index), unsafe.Pointer(&area))
	w.fill(dc, area, w.colors.layer)
	state := send(p.list, lvmGetItemState, uintptr(index), lvisSelected|lvisFocused)
	box := inset(area, w.px(tightEP), w.px(2))
	radius := w.px(4)
	switch {
	case state&lvisSelected != 0:
		w.roundRect(dc, box, w.colors.selected, w.colors.selected, radius)
		w.pill(dc, box)
	case index == p.hotRow && row.Enabled:
		w.roundRect(dc, box, w.colors.hover, w.colors.hover, radius)
	}
	titleColor := w.colors.text
	if !row.Enabled {
		titleColor = w.colors.secondary
	}
	left := box.Left + int32(w.px(gapEP))
	right := box.Right - int32(w.px(gapEP))
	titleHeight, detailHeight := int32(w.lineHeight(w.fonts.body)), int32(w.lineHeight(w.fonts.caption))
	top := box.Top + (int32(box.height())-titleHeight)/2
	if row.Detail != "" {
		top = box.Top + (int32(box.height())-titleHeight-detailHeight-int32(w.px(2)))/2
	}
	w.text(dc, row.Title, rect{Left: left, Top: top, Right: right, Bottom: top + titleHeight}, w.fonts.body, titleColor, dtLeft|dtSingleLine|dtEndEllipsis)
	if row.Detail != "" {
		detailTop := top + titleHeight + int32(w.px(2))
		w.text(dc, row.Detail, rect{Left: left, Top: detailTop, Right: right, Bottom: detailTop + detailHeight}, w.fonts.caption, w.colors.secondary, dtLeft|dtSingleLine|dtEndEllipsis)
	}
	// WM_QUERYUISTATE: UISF_HIDEFOCUS is set until the keyboard is used.
	if state&lvisFocused != 0 && focused() == p.list && send(p.list, 0x0129, 0, 0)&0x1 == 0 {
		w.ring(dc, box, radius)
	}
}

// drawIconButton draws a borderless glyph button.
func (w *window) drawIconButton(dc uintptr, area rect, b *button, item *drawItem, pressed bool, radius int) {
	if pressed {
		w.roundRect(dc, area, w.colors.pressed, w.colors.pressed, radius)
	} else if w.hot == b.hwnd {
		w.roundRect(dc, area, w.colors.hover, w.colors.hover, radius)
	}
	color := w.colors.text
	if item.ItemState&odsDisabled != 0 {
		color = w.colors.secondary
	}
	w.text(dc, string(b.glyph), area, w.fonts.icon, color, dtCenter|dtVCenter|dtSingleLine)
}
