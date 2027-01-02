package windows

import (
	"errors"
	"runtime"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func (w *window) createControls() error {
	var made []uintptr
	keep := func(hwnd uintptr) uintptr {
		made = append(made, hwnd)
		return hwnd
	}
	w.nav = keep(w.create("LISTBOX", wsTabStop|wsVScroll|lbsNotify|lbsOwnerDrawFixed|lbsHasStrings|lbsNoIntegralHeight, ""))
	w.onBase[w.nav] = true
	hasRichEdit := richEdit.Load() == nil
	for i := range w.panes {
		p := &pane{index: i, hotRow: -1}
		if i == 0 {
			p.back = w.newButton(kindBack, GlyphBack, "Back", i, "").hwnd
		}
		// Creation order is tab order, and a control's accessible name
		// comes from the static just before it: the read-only text
		// follows the heading, the list follows its header. Icon buttons
		// are inserted after the hidden anchor, before the primary button.
		p.anchor = keep(w.create("STATIC", 0, ""))
		p.primary = w.newButton(kindAccent, 0, "", i, "")
		p.more = w.newButton(kindMore, GlyphMore, "More options", i, "")
		p.heading = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.text = keep(w.create("EDIT", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, ""))
		send(p.text, 0x00d3, 0x3, 0) // EM_SETMARGINS: no left or right margin
		if hasRichEdit {
			p.richText = keep(w.create("RICHEDIT50W", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, ""))
		}
		p.progressLabel = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.progressBar = keep(w.create("msctls_progress32", 0, ""))
		p.prompt = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.header = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		keep(w.createListControls(p))
		p.flatList = keep(w.newList(lvsOwnerData))
		p.groupedList = keep(w.newList(0))
		p.list = p.flatList
		p.table = keep(w.create("SysListView32", wsTabStop|lvsReport|lvsSingleSel|lvsShowSelAlways|lvsNoColumnHeader|lvsOwnerData, ""))
		send(p.table, lvmSetExtendedStyle, lvsExFullRowSelect|lvsExDoubleBuffer, lvsExFullRowSelect|lvsExDoubleBuffer)
		keep(w.createGrid(p))
		p.openRow = w.newButton(kindOpenRow, 0, "Open", i, "")
		p.moveUp = w.newButton(kindMoveUp, 0, "Move up", i, "")
		p.moveDown = w.newButton(kindMoveDown, 0, "Move down", i, "")
		for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
			keep(b.hwnd)
		}
		p.loadMore = w.newButton(kindLoad, 0, "Load more", i, "")
		p.empty = keep(w.create("STATIC", ssNoPrefix|ssCenter, ""))
		p.footer = keep(w.create("STATIC", ssNoPrefix, ""))
		for _, hwnd := range []uintptr{p.prompt, p.header, p.empty, p.footer} {
			w.secondary[hwnd] = true
		}
		w.rowImages(p)
		w.panes[i] = p
	}
	w.placeholder = keep(w.create("STATIC", ssNoPrefix|ssCenter, ""))
	w.secondary[w.placeholder] = true
	w.status = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
	w.secondary[w.status] = true
	send(w.status, wmSetFont, w.fonts.caption, 0)
	visible(w.status, true)
	w.ocrCancel = w.newButton(kindCancelOCR, 0, "Cancel", 0, "")
	keep(w.ocrCancel.hwnd)
	for _, hwnd := range made {
		if hwnd == 0 {
			return errors.New("windows: could not create a control")
		}
	}
	setWindowSubclass.Call(w.nav, subclassProc, 1, 0)
	w.access.setName(w.nav, "Navigation")
	w.access.setName(w.ocrCancel.hwnd, "Cancel text recognition")
	w.tooltip, _, _ = createWindow.Call(0x8, uintptr(unsafe.Pointer(wide("tooltips_class32"))), 0, 0x80000000|ttsAlwaysTip|ttsNoPrefix,
		0x80000000, 0x80000000, 0x80000000, 0x80000000, w.hwnd, 0, 0, 0) // WS_EX_TOPMOST, WS_POPUP
	if w.tooltip != 0 {
		send(w.tooltip, ttmSetMaxTipWidth, 0, uintptr(w.px(400)))
		for _, b := range w.buttons {
			w.addTip(b)
		}
	}
	w.setFonts()
	return nil
}

// newButton creates an owner-drawn button. Its window text is the label,
// which is also its accessible name.
func (w *window) newButton(kind int, glyph rune, label string, paneIndex int, action string) *button {
	return w.newChildButton(w.hwnd, kind, glyph, label, paneIndex, action)
}

func (w *window) newChildButton(parent uintptr, kind int, glyph rune, label string, paneIndex int, action string) *button {
	w.nextID++
	b := &button{id: w.nextID, kind: kind, glyph: glyph, label: label, pane: paneIndex, action: action}
	name, text := wide("BUTTON"), wide(label)
	b.hwnd, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(text)), wsChild|wsTabStop|bsOwnerDraw,
		0, 0, 0, 0, parent, uintptr(b.id), 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(text)
	if b.hwnd == 0 {
		return b
	}
	send(b.hwnd, wmSetFont, w.fonts.body, 0)
	setWindowSubclass.Call(b.hwnd, subclassProc, 1, 0)
	w.buttons[b.id], w.byHandle[b.hwnd] = b, b
	if w.tooltip != 0 {
		w.addTip(b)
	}
	return b
}

func (w *window) addTip(b *button) {
	if b.kind == kindAccent {
		return // the label is on the button
	}
	tip := b.label
	switch b.kind {
	case kindBack:
		tip = "Back (Alt+Left)"
	case kindCancelOCR:
		tip = "Cancel text recognition (Esc)"
	}
	info := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Window: w.hwnd, ID: b.hwnd, Text: wide(tip)}
	info.Size = uint32(unsafe.Sizeof(info))
	sendPtr(w.tooltip, ttmAddTool, 0, unsafe.Pointer(&info))
	runtime.KeepAlive(info.Text)
}

func (w *window) removeButton(b *button) {
	if w.tooltip != 0 {
		info := toolInfo{Window: w.hwnd, ID: b.hwnd}
		info.Size = uint32(unsafe.Sizeof(info))
		sendPtr(w.tooltip, ttmDelTool, 0, unsafe.Pointer(&info))
	}
	if w.hot == b.hwnd {
		w.hot = 0
	}
	delete(w.buttons, b.id)
	delete(w.byHandle, b.hwnd)
	destroyWindow.Call(b.hwnd)
}

func (w *window) relabel(b *button, label string) {
	if b.label == label {
		return
	}
	b.label = label
	setText(b.hwnd, label)
	if w.tooltip != 0 && b.kind != kindAccent {
		info := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Window: w.hwnd, ID: b.hwnd, Text: wide(label)}
		info.Size = uint32(unsafe.Sizeof(info))
		sendPtr(w.tooltip, 0x0439, 0, unsafe.Pointer(&info)) // TTM_UPDATETIPTEXTW
		runtime.KeepAlive(info.Text)
	}
}

// rowImages sets the list's row height through a blank image list, which
// a list view honors without owner-draw measuring.
func (w *window) rowImages(p *pane) {
	old := p.images
	p.images, _, _ = imageListCreate.Call(1, uintptr(w.rowHeight()), 0x20, 1, 0) // ILC_COLOR32
	for _, list := range []uintptr{p.flatList, p.groupedList} {
		send(list, lvmSetImageList, 1, p.images) // LVSIL_SMALL
	}
	if old != 0 {
		imageListDestroy.Call(old)
	}
}

func (w *window) rowHeight() int {
	return w.px(8) + w.lineHeight(w.fonts.body) + w.px(2) + w.lineHeight(w.fonts.caption) + w.px(8)
}

func (w *window) setFonts() {
	for _, p := range w.panes {
		for _, hwnd := range []uintptr{p.flatList, p.groupedList, p.table, p.text, p.empty} {
			send(hwnd, wmSetFont, w.fonts.body, 1)
		}
		if p.richText != 0 {
			send(p.richText, wmSetFont, w.fonts.body, 1)
			if p.view.RichText != nil {
				w.setRichText(p.richText, p.view.RichText, false, false)
			}
		}
		send(p.progressLabel, wmSetFont, w.fonts.body, 1)
		for _, hwnd := range []uintptr{p.prompt, p.header, p.footer} {
			send(hwnd, wmSetFont, w.fonts.caption, 1)
		}
		send(p.heading, wmSetFont, w.headingFont(p.view), 1)
		w.formFonts(p)
		w.mediaFonts(p)
		for hwnd := range p.grid.controls {
			send(hwnd, wmSetFont, w.fonts.body, 1)
		}
	}
	send(w.placeholder, wmSetFont, w.fonts.body, 1)
	send(w.status, wmSetFont, w.fonts.caption, 1)
	send(w.nav, wmSetFont, w.fonts.body, 1)
	for _, b := range w.buttons {
		send(b.hwnd, wmSetFont, w.fonts.body, 1)
	}
	if w.tooltip != 0 {
		send(w.tooltip, wmSetFont, w.fonts.body, 1)
	}
}

func (w *window) headingFont(view nativeframe.PaneView) uintptr {
	if view.LargeTitle {
		return w.fonts.title
	}
	return w.fonts.subtitle
}

func (w *window) makeBrushes() {
	for _, brush := range []uintptr{w.base, w.layer} {
		if brush != 0 {
			deleteObject.Call(brush)
		}
	}
	w.base, _, _ = createSolidBrush.Call(uintptr(w.colors.base))
	w.layer, _, _ = createSolidBrush.Call(uintptr(w.colors.layer))
}

// applyTheme reads the app mode, accent and contrast settings and redraws.
func (w *window) applyTheme() {
	w.colors = currentPalette()
	if w.forceDark != nil {
		w.colors = paletteFor(*w.forceDark, accentColor())
	}
	w.makeBrushes()
	applyFrame(w.hwnd, w.colors)
	themeControl(w.nav, w.colors)
	for _, p := range w.panes {
		for _, list := range []uintptr{p.flatList, p.groupedList} {
			themeControl(list, w.colors)
			send(list, lvmSetBkColor, 0, uintptr(w.colors.layer))
			send(list, lvmSetTextBkColor, 0, uintptr(w.colors.layer))
		}
		themeControl(p.table, w.colors)
		send(p.table, lvmSetBkColor, 0, uintptr(w.colors.layer))
		send(p.table, lvmSetTextBkColor, 0, uintptr(w.colors.layer))
		send(p.table, lvmSetTextColor, 0, uintptr(w.colors.text))
		themeControl(p.text, w.colors)
		if p.richText != 0 {
			themeControl(p.richText, w.colors)
			setRichColor(p.richText, w.colors)
		}
		if setWindowTheme.Find() == nil && p.search != 0 {
			name := "Explorer"
			if w.colors.dark {
				name = "DarkMode_CFD"
			}
			setWindowTheme.Call(p.search, uintptr(unsafe.Pointer(wide(name))), 0)
		}
		if p.form != nil {
			for _, c := range p.form.fields {
				w.themeField(c)
			}
		}
		w.themeMedia(p)
		w.themeGrid(p)
	}
	redrawWindow.Call(w.hwnd, 0, 0, 0x1|0x4|0x80|0x100) // INVALIDATE|ERASE|ALLCHILDREN|UPDATENOW
}
