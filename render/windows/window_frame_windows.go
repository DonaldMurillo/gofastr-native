package windows

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf16"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// wide reports whether the window has room for master-detail, given how
// wide the navigation pane is.
func (w *window) wide(tabs bool) bool {
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
		// Keep the current panes and their live controls until the window is restored.
		return w.wideNow
	}
	width := clientRect(w.hwnd).width()
	if tabs {
		width -= w.px(navWidthEP)
	}
	return width >= w.px(masterEP+detailMinEP)
}

func (w *window) update() {
	if w.owner != nil {
		w.owner.update()
		return
	}
	narrow := w.controller.Frame(false)
	w.wideNow = w.wide(len(narrow.Tabs) > 0)
	frame := narrow
	if w.wideNow {
		frame = w.controller.Frame(true)
	}
	w.pdf.reconcile(frame)
	w.show(frame)
	w.invalidateNotificationMenu()
	w.syncFileDrops()
	w.syncAppMenu()
	w.updateSheet(frame.Sheet, frame.Status)
}

// show draws frame in this window.
func (w *window) show(frame nativeframe.Frame) {
	previousFocus := focused()
	previousGrid, previousTile := w.gridControl(previousFocus)
	previousGridKey := 0
	if previousTile != nil {
		previousGridKey = previousGrid.grid.key
	}
	oldLast := w.frame.Panes
	w.reconciling = true
	defer func() { w.reconciling = false }()
	mediaChanged := false

	caption := frame.Title
	// A sheet is a dialog: its caption is the screen alone.
	if caption != w.app.Name && w.app.Name != "" && w.owner == nil {
		caption += " - " + w.app.Name
	}
	if windowText(w.hwnd) != caption {
		setText(w.hwnd, caption)
	}
	w.updateNav(frame)
	for i, p := range w.panes {
		if i < len(frame.Panes) {
			mediaChanged = w.updatePane(p, frame.Panes[i]) || mediaChanged
		} else {
			w.hidePane(p)
		}
	}
	recognizing := w.controller != nil && w.controller.RecognizingText() && frame.Sheet == nil
	ocrChanged := recognizing != w.ocrActive
	var restoreFocus uintptr
	restoredOCR := false
	if ocrChanged {
		if recognizing {
			w.ocrActive = true
			if previousFocus != 0 && (w.ocrCancel == nil || previousFocus != w.ocrCancel.hwnd) &&
				(previousFocus == w.hwnd || isChildWindow(w.hwnd, previousFocus)) {
				w.ocrFocus = previousFocus
			}
			if w.ocrCancel != nil {
				visible(w.ocrCancel.hwnd, true)
			}
		} else {
			w.ocrActive = false
			restoreFocus, w.ocrFocus = w.ocrFocus, 0
			restoredOCR = true
			if w.ocrCancel != nil {
				visible(w.ocrCancel.hwnd, false)
			}
		}
	}
	statusText := frame.Status
	if recognizing && statusText == "" {
		statusText = "Recognizing text…"
	}
	setIfChanged(w.placeholder, frame.Placeholder)
	visible(w.placeholder, frame.Placeholder != "")
	setIfChanged(w.status, statusText)
	if w.owner != nil {
		visible(w.status, statusText != "")
	}
	relayout := mediaChanged || ocrChanged || shape(w.frame) != shape(frame)
	w.frame = frame
	if relayout {
		w.layout()
	}

	// Move focus to the new screen when it replaced the focused one, or
	// when focus was on a control that is now hidden or gone. Under a
	// sheet, focus stays in the sheet.
	if frame.Sheet != nil {
		return
	}
	if recognizing && w.ocrCancel != nil {
		if previousFocus != w.ocrCancel.hwnd {
			setFocus.Call(w.ocrCancel.hwnd)
		}
		return
	}
	last := frame.Panes[len(frame.Panes)-1]
	changed := len(oldLast) == 0 || oldLast[len(oldLast)-1].Key != last.Key
	if restoredOCR && !changed && restoreFocus != 0 &&
		(restoreFocus == w.hwnd || isChildWindow(w.hwnd, restoreFocus)) &&
		hasVisibleStyle(restoreFocus) && isWindowEnabled(restoreFocus) {
		setFocus.Call(restoreFocus)
		return
	}
	lost := previousFocus == 0 || !hasVisibleStyle(previousFocus)
	if b := w.byHandle[previousFocus]; b != nil && b.kind == kindPDFPage {
		lost = lost || !isWindowEnabled(previousFocus)
	}
	if previousTile != nil && previousGrid.grid.key == previousGridKey && previousGrid.shown && isVisible(previousGrid.grid.hwnd) {
		if p, tile := w.gridControl(previousFocus); p != nil && tile.row.GridFocusable() && !lost {
			return // focus stayed on the same native control
		}
		if w.focusGrid(previousGrid) {
			return
		}
	}
	inMaster := len(frame.Panes) == 2 && (previousFocus == w.panes[0].list || previousFocus == w.panes[0].table)
	// A search's results replace the list's screen; typing goes on.
	inSearch := false
	for _, p := range w.panes {
		inSearch = inSearch || (p.search != 0 && previousFocus == p.search)
	}
	if lost || (changed && !inMaster && !inSearch && previousFocus != w.nav) {
		w.focusPane(w.panes[len(frame.Panes)-1])
	}
}

// shape is what in a frame decides the layout. Typing changes field
// values and status lines, which do not move anything, so it does not
// lay the window out again.
func shape(frame nativeframe.Frame) string {
	frame.Status = ""
	frame.Sheet = nil // the sheet's own window lays it out
	frame.Panes = slices.Clone(frame.Panes)
	for i := range frame.Panes {
		frame.Panes[i].AppMenu = nil
		frame.Panes[i].NotificationAreaMenu = nil
		frame.Panes[i].FileDrop = nil // changes drop admission only
		// Media reconciles its own snapshots, which can contain image bytes.
		frame.Panes[i].Media = nil
		if frame.Panes[i].Progress != nil {
			frame.Panes[i].Progress = &nativeui.Progress{} // only its presence affects layout
		}
		if frame.Panes[i].View != nil {
			frame.Panes[i].View = &nativeui.View{} // only its presence affects layout
		}
		if frame.Panes[i].RichText != nil {
			frame.Panes[i].RichText = nativeui.RichText{{}} // only its presence affects layout
		}
		// Typing a search, selecting rows, reordering and loading rows move
		// nothing in the pane layout; only structural presence matters.
		if list := frame.Panes[i].List; list != nil {
			copied := *list
			if copied.Search != nil {
				search := *copied.Search
				search.Value = ""
				copied.Search = &search
			}
			hasRows := len(list.Rows) > 0 || len(list.Sections) > 0
			if hasRows {
				copied.Empty = ""
			}
			copied.Rows = nil
			if hasRows && (list.Reorder || list.Grid != nil) {
				// Preserve non-empty state for the reorder button bar and grid visibility.
				copied.Rows = []nativeframe.RowView{{}}
			}
			copied.Sections = nil
			copied.RowActions = nil
			copied.RowMoves = nil
			copied.MoveUp, copied.MoveDown = nil, nil
			copied.Selected = -1
			copied.Chosen, copied.Loading = nil, false
			if copied.Grid != nil {
				grid := *copied.Grid
				grid.Focused = ""
				copied.Grid = &grid
			}
			frame.Panes[i].List = &copied
		}
		if table := frame.Panes[i].Table; table != nil {
			copied := *table
			if len(table.Rows) > 0 {
				copied.Empty = ""
			}
			copied.Rows, copied.Order, copied.Selected = nil, nativeui.TableOrder{}, -1
			frame.Panes[i].Table = &copied
		}
		if form := frame.Panes[i].Form; form != nil {
			copied := *form
			copied.Fields = slices.Clone(form.Fields)
			for j := range copied.Fields {
				copied.Fields[j].Value = ""
			}
			copied.Status = boolText(copied.Status != "")
			copied.Version = 0
			frame.Panes[i].Form = &copied
		}
	}
	// JSON follows pointers, where %v would print their addresses.
	encoded, _ := json.Marshal(frame)
	return string(encoded)
}

func boolText(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

func setIfChanged(hwnd uintptr, text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	if windowText(hwnd) != text {
		setText(hwnd, text)
	}
}

func (w *window) focusPane(p *pane) {
	if w.focusForm(p) || w.focusGrid(p) {
		return
	}
	for _, hwnd := range []uintptr{p.list, p.table, p.text, p.richText} {
		if isVisible(hwnd) {
			setFocus.Call(hwnd)
			return
		}
	}
	if p.media != nil {
		for _, item := range p.media.items {
			if item.focusable() && isVisible(item.hwnd) {
				setFocus.Call(item.hwnd)
				return
			}
		}
		if p.media.total > p.media.height && isVisible(p.media.hwnd) {
			setFocus.Call(p.media.hwnd)
			return
		}
	}
	for _, b := range p.commands {
		setFocus.Call(b.hwnd)
		return
	}
	for _, b := range []*button{p.primary, p.more} {
		if isVisible(b.hwnd) {
			setFocus.Call(b.hwnd)
			return
		}
	}
	if w.owner != nil && w.sheetDefault != nil {
		setFocus.Call(w.sheetDefault.hwnd)
		return
	}
	setFocus.Call(w.hwnd)
}

func (w *window) updateNav(frame nativeframe.Frame) {
	same := len(frame.Tabs) == len(w.frame.Tabs)
	for i := 0; same && i < len(frame.Tabs); i++ {
		same = frame.Tabs[i] == w.frame.Tabs[i]
	}
	if !same {
		send(w.nav, lbResetContent, 0, 0)
		for _, tab := range frame.Tabs {
			sendPtr(w.nav, lbAddString, 0, unsafe.Pointer(wide(tab.Label)))
		}
	}
	if int(int32(send(w.nav, lbGetCurSel, 0, 0))) != frame.ActiveTab {
		send(w.nav, lbSetCurSel, uintptr(frame.ActiveTab), 0)
	}
	visible(w.nav, len(frame.Tabs) > 0)
}

func (w *window) updatePane(p *pane, view nativeframe.PaneView) bool {
	old := p.view
	p.view, p.shown = view, true
	reset := old.Key != view.Key
	setIfChanged(p.heading, view.Heading)
	send(p.heading, wmSetFont, w.headingFont(view), 1)
	setIfChanged(p.prompt, view.Prompt)
	visible(p.heading, true)
	visible(p.prompt, view.Prompt != "")
	if p.back != 0 {
		visible(p.back, view.CanGoBack)
	}
	w.updateCommands(p, view)
	if view.Primary != nil {
		w.relabel(p.primary, view.Primary.Label)
		p.primary.action = view.Primary.ID
	}
	visible(p.primary.hwnd, view.Primary != nil)
	visible(p.more.hwnd, len(view.More) > 0)

	list := view.List
	w.updateGrid(p)
	visible(p.header, list != nil && list.Header != "")
	visible(p.footer, list != nil && list.Footer != "")
	activeList := p.flatList
	if list != nil && list.Key != "" {
		activeList = p.groupedList
	}
	if p.list != activeList {
		visible(p.list, false)
		p.list = activeList
		reset = true
	}
	w.updateListControls(p, list)
	if list == nil {
		visible(p.list, false)
		if view.Table == nil {
			visible(p.empty, false)
			setIfChanged(p.empty, "")
		}
		for _, hwnd := range []uintptr{p.header, p.footer} {
			setIfChanged(hwnd, "")
		}
	} else {
		setIfChanged(p.header, list.Header)
		setIfChanged(p.footer, list.Footer)
		setIfChanged(p.empty, list.Empty)
		visible(p.list, list.Grid == nil && len(list.Rows) > 0)
		visible(p.empty, len(list.Rows) == 0)
		switch {
		case list.Grid != nil:
			// updateGrid draws the tiles; the list view stays hidden.
		case p.list == p.groupedList:
			w.updateGroupedList(p, old.List, list)
		default:
			flags := uintptr(0)
			if !reset {
				flags = 0x2 // LVSICF_NOSCROLL
			}
			send(p.list, lvmSetItemCount, uintptr(len(list.Rows)), flags)
			if reset {
				p.hotRow = -1
				send(p.list, lvmEnsureVisible, 0, 0)
			}
			if list.Multiple {
				w.chooseRows(p, list.Chosen)
			} else {
				w.selectRow(p, list.Selected, reset)
			}
		}
		invalidateRect.Call(p.list, 0, 1)
	}
	w.updateTable(p, old.Table, reset)
	setIfChanged(p.text, view.Text)
	visible(p.text, view.Text != "")
	w.updateRichText(p, old)
	w.updateForm(p, view.Form)
	w.updateProgress(p, old.Progress, view.Progress)
	return w.updateMedia(p, old) || view.Table != nil && old.Table != nil && len(old.Table.Rows) != len(view.Table.Rows)
}

func (w *window) selectRow(p *pane, row int, reset bool) {
	current := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisSelected)))
	if current == row && !reset {
		return
	}
	clear := listItem{StateMask: lvisSelected}
	sendPtr(p.list, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clear))
	if row >= 0 {
		set := listItem{State: lvisSelected | lvisFocused, StateMask: lvisSelected | lvisFocused}
		sendPtr(p.list, lvmSetItemState, uintptr(row), unsafe.Pointer(&set))
		send(p.list, lvmEnsureVisible, uintptr(row), 0)
	} else if reset {
		// Focus the first row without selecting it, so arrow keys start there.
		set := listItem{State: lvisFocused, StateMask: lvisFocused}
		sendPtr(p.list, lvmSetItemState, 0, unsafe.Pointer(&set))
	}
}

// updateCommands recreates the icon buttons when the screen's icon
// actions change, keeping them in tab order after the heading.
func (w *window) updateCommands(p *pane, view nativeframe.PaneView) {
	same := len(p.commands) == len(view.Commands)
	for i := 0; same && i < len(view.Commands); i++ {
		b, c := p.commands[i], view.Commands[i]
		same = b.action == c.ID && b.label == c.Label && b.glyph == Glyphs[c.Icon]
	}
	if same {
		return
	}
	for _, b := range p.commands {
		w.removeButton(b)
	}
	p.commands = p.commands[:0]
	after := p.anchor
	for _, c := range view.Commands {
		b := w.newButton(kindIcon, Glyphs[c.Icon], c.Label, p.index, c.ID)
		setWindowPos.Call(b.hwnd, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
		visible(b.hwnd, true)
		after = b.hwnd
		p.commands = append(p.commands, b)
	}
}

func (w *window) hidePane(p *pane) {
	p.shown = false
	for _, header := range p.tableHeaders {
		visible(header.hwnd, false)
	}
	for _, hwnd := range []uintptr{p.back, p.heading, p.prompt, p.header, p.list, p.table, p.empty, p.footer, p.text, p.richText, p.primary.hwnd, p.more.hwnd, p.search, p.filter.hwnd, p.loadMore.hwnd, p.openRow.hwnd, p.moveUp.hwnd, p.moveDown.hwnd} {
		if hwnd != 0 {
			visible(hwnd, false)
		}
	}
	for _, b := range p.commands {
		w.removeButton(b)
	}
	p.commands = nil
	w.removeForm(p)
	w.removeMedia(p)
	w.updateProgress(p, p.view.Progress, nil)
	p.view = nativeframe.PaneView{}
	w.updateGrid(p)
}

func (w *window) layout() {
	if len(w.frame.Panes) == 0 {
		return
	}
	area := clientRect(w.hwnd)
	statusHeight := w.px(statusEP)
	buttonHeight := 0
	if w.owner != nil {
		buttonHeight = w.px(buttonEP) + 2*w.px(marginEP)
		if w.frame.Status == "" && !w.ocrActive {
			statusHeight = 0
		}
	}
	contentBottom := int32(max(0, area.height()-statusHeight-buttonHeight))
	if w.owner != nil {
		w.layoutSheetButtons(area, int(contentBottom)+statusHeight)
	}
	w.navWidth = 0
	if len(w.frame.Tabs) > 0 {
		w.navWidth = w.px(navWidthEP)
		move(w.nav, w.px(tightEP), w.px(gapEP), w.navWidth-w.px(gapEP), int(contentBottom)-w.px(gapEP))
	}
	statusLeft := w.navWidth + w.px(marginEP)
	statusWidth := area.width() - w.navWidth - w.px(marginEP*2)
	if w.ocrActive && w.ocrCancel != nil {
		cancelWidth := max(w.px(72), w.textWidth(w.ocrCancel.label, w.fonts.body)+w.px(24))
		cancelHeight := min(statusHeight-w.px(4), w.px(buttonEP-4))
		cancelX := area.width() - w.px(marginEP) - cancelWidth
		cancelY := int(contentBottom) + (statusHeight-cancelHeight)/2
		move(w.ocrCancel.hwnd, cancelX, cancelY, cancelWidth, cancelHeight)
		statusWidth = max(0, cancelX-w.px(gapEP)-statusLeft)
	}
	move(w.status, statusLeft, int(contentBottom), statusWidth, statusHeight)
	content := rect{Left: int32(w.navWidth), Top: 0, Right: area.Right, Bottom: contentBottom}
	w.divider = -1
	if len(w.frame.Panes) == 2 || w.frame.Placeholder != "" {
		master := content
		master.Right = master.Left + int32(w.px(masterEP))
		detail := content
		detail.Left = master.Right + 1
		w.divider = int(master.Right)
		w.layoutPane(w.panes[0], master)
		if len(w.frame.Panes) == 2 {
			w.layoutPane(w.panes[1], detail)
		}
		height := w.textHeight(w.placeholder, w.fonts.body, detail.width()-w.px(marginEP*2))
		move(w.placeholder, int(detail.Left)+w.px(marginEP), int(detail.Top)+(detail.height()-height)/2, detail.width()-w.px(marginEP*2), height)
	} else {
		w.layoutPane(w.panes[0], content)
	}
	redrawWindow.Call(w.hwnd, 0, 0, 0x1|0x4|0x80) // INVALIDATE|ERASE|ALLCHILDREN
}

func (w *window) layoutPane(p *pane, b rect) {
	p.bounds = b
	view := p.view
	m, g := w.px(marginEP), w.px(gapEP)
	left, right, y := int(b.Left)+m, int(b.Right)-m, int(b.Top)+m
	headingHeight := w.lineHeight(w.headingFont(view))
	rowHeight := max(w.px(buttonEP), headingHeight)
	x := left
	if view.CanGoBack && p.back != 0 {
		move(p.back, x, y+(rowHeight-w.px(buttonEP))/2, w.px(buttonEP), w.px(buttonEP))
		x += w.px(buttonEP) + g
	}
	edge := right
	place := func(hwnd uintptr, width int) {
		edge -= width
		move(hwnd, edge, y+(rowHeight-w.px(buttonEP))/2, width, w.px(buttonEP))
		edge -= w.px(tightEP)
	}
	if len(view.More) > 0 {
		place(p.more.hwnd, w.px(buttonEP))
	}
	if view.Primary != nil {
		place(p.primary.hwnd, max(w.px(80), w.textWidth(view.Primary.Label, w.fonts.body)+w.px(24)))
	}
	for i := len(p.commands) - 1; i >= 0; i-- {
		place(p.commands[i].hwnd, w.px(buttonEP))
	}
	move(p.heading, x, y+(rowHeight-headingHeight)/2, edge-g-x+w.px(tightEP), headingHeight)
	y += rowHeight
	if view.Prompt != "" {
		line := w.lineHeight(w.fonts.caption)
		move(p.prompt, left, y, right-left, line)
		y += line
	}
	y += g
	bottom := int(b.Bottom) - m
	width := right - left
	y = w.layoutProgress(p, left, y, width)
	y = w.layoutMedia(p, left, y, width, bottom)
	if list := view.List; list != nil {
		caption := w.lineHeight(w.fonts.caption)
		if list.Header != "" {
			move(p.header, left, y, width, caption)
			y += caption + w.px(tightEP)
		}
		y = w.layoutQuery(p, left, y, width)
		if list.Footer != "" {
			height := min(w.textHeight(p.footer, w.fonts.caption, width), caption*3)
			bottom -= height
			move(p.footer, left, bottom, width, height)
			bottom -= w.px(tightEP)
		}
		if list.More != "" {
			height := w.px(buttonEP)
			bottom -= height
			move(p.loadMore.hwnd, left, bottom, max(w.px(120), w.textWidth(list.More, w.fonts.body)+w.px(32)), height)
			bottom -= w.px(tightEP)
		}
		if list.Reorder && len(list.Rows) > 0 {
			height := w.px(buttonEP)
			bottom -= height
			x := left
			for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
				width := w.textWidth(b.label, w.fonts.body) + w.px(28)
				move(b.hwnd, x, bottom, width, height)
				x += width + w.px(tightEP)
			}
			bottom -= w.px(tightEP)
		}
		if view.Text != "" {
			height := min(w.textHeight(p.text, w.fonts.body, width)+w.px(4), (bottom-y)*2/5)
			w.placeText(p, left, y, width, height)
			y += height + g
		}
		if list.Grid != nil {
			w.layoutGrid(p, left, y, width, bottom-y)
		} else {
			// The list spans the pane; rows draw their own 12 px inset.
			move(p.list, int(b.Left), y, b.width(), bottom-y)
			send(p.list, lvmSetColumnWidth, 0, uintptr(clientRect(p.list).width()))
		}
		height := w.textHeight(p.empty, w.fonts.body, width)
		move(p.empty, left, y+(bottom-y-height)/2, width, height)
	} else if view.Table != nil {
		w.layoutTable(p, left, y, width, bottom)
	} else if view.Form != nil {
		if view.Text != "" {
			height := min(w.textHeight(p.text, w.fonts.body, width)+w.px(4), (bottom-y)/3)
			w.placeText(p, left, y, width, height)
			y += height + g
		}
		w.layoutForm(p, left, y, width, bottom)
	} else if view.Text != "" {
		w.placeText(p, left, y, width, bottom-y)
	} else if view.RichText != nil {
		move(p.richText, left, y, width, bottom-y)
	}
}

// placeText moves the read-only text and shows its scroll bar only when
// the text is taller than the control.
func (w *window) placeText(p *pane, x, y, width, height int) {
	move(p.text, x, y, width, height)
	need := w.textHeight(p.text, w.fonts.body, width-w.px(20)) > height
	showScrollBar.Call(p.text, 1, boolArg(need)) // SB_VERT
}

func (w *window) lineHeight(font uintptr) int {
	_, height := w.measure("Ag", font)
	return height
}

func (w *window) textWidth(text string, font uintptr) int {
	width, _ := w.measure(text, font)
	return width
}

func (w *window) measure(text string, font uintptr) (int, int) {
	dc, _, _ := getDC.Call(w.hwnd)
	defer releaseDC.Call(w.hwnd, dc)
	old, _, _ := selectObject.Call(dc, font)
	defer selectObject.Call(dc, old)
	encoded := utf16.Encode([]rune(text))
	if len(encoded) == 0 {
		encoded = []uint16{' '}
	}
	var extent size
	getTextExtent.Call(dc, uintptr(unsafe.Pointer(&encoded[0])), uintptr(len(encoded)), uintptr(unsafe.Pointer(&extent)))
	return int(extent.CX), int(extent.CY)
}

// textHeight is the height control's text needs at width.
func (w *window) textHeight(control, font uintptr, width int) int {
	text := windowText(control)
	if text == "" {
		return w.lineHeight(font)
	}
	dc, _, _ := getDC.Call(w.hwnd)
	defer releaseDC.Call(w.hwnd, dc)
	old, _, _ := selectObject.Call(dc, font)
	defer selectObject.Call(dc, old)
	area := rect{Right: int32(max(1, width))}
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&area)), dtCalcRect|dtWordBreak|dtNoPrefix)
	return area.height()
}
