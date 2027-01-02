package windows

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
)

func windowProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	w := windowsByHandle[hwnd]
	if msg == winhost.DropFilesMessage {
		w.receiveFileDrop(winhost.ShellDrop(wparam))
		return 0
	}
	if w == nil {
		result, _, _ := defWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
		return result
	}
	if w.notificationIcon != nil && w.notificationIconMessage(msg, lparam) {
		return 0
	}
	switch msg {
	case wmClose:
		if w.owner != nil {
			w.act().CloseSheet()
			return 0
		}
		w.requestClose()
		return 0
	case wmDestroy:
		w.pdf.clear()
		w.removeNotificationIcon()
		if w == active {
			postQuitMessage.Call(0)
		}
		return 0
	case wmEnable:
		if wparam == 0 {
			w.invalidateNotificationMenu()
		}
	case wmShowWindow:
		if w.owner == nil && w.controller != nil && !w.closing {
			minimized, _, _ := isIconic.Call(w.hwnd)
			applyWindowShowVisibility(w.controller, wparam != 0, minimized != 0)
		}
	case wmSize:
		if w.owner != nil {
			if wparam == sizeMinimized {
				applyWindowSizeVisibility(w.act(), wparam)
			}
			w.layout()
			return 0
		}
		if w.controller != nil && !w.closing {
			applyWindowSizeVisibility(w.controller, wparam)
			if w.wide(len(w.frame.Tabs) > 0) != w.wideNow {
				w.update()
			} else {
				w.layout()
			}
		}
		return 0
	case wmEraseBackground:
		return 1
	case wmPaint:
		w.paint()
		return 0
	case wmGetMinMaxInfo:
		if lparam != 0 {
			info := *(**minMaxInfo)(unsafe.Pointer(&lparam))
			info.MinTrack = point{int32(w.px(minWidthEP)), int32(w.px(minHeightEP))}
		}
		return 0
	case wmDPIChanged:
		w.dpiChanged(int(uint16(wparam)), lparam)
		return 0
	case wmSettingChange:
		if lparam != 0 && windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&lparam))) == "ImmersiveColorSet" {
			w.applyTheme()
		}
	case wmThemeChanged, 0x0015: // WM_SYSCOLORCHANGE
		w.applyTheme()
	case wmWork:
		w.drain()
		return 0
	case dmGetDefID:
		if b := w.defaultButton(); b != nil {
			return 0x534b<<16 | uintptr(b.id) // DC_HASDEFID
		}
		return 0
	case wmCommand:
		w.command(int(uint16(wparam)), uint16(wparam>>16), lparam)
		return 0
	case wmHScroll:
		if lparam != 0 && w.sliderScroll(lparam) {
			return 0
		}
	case winmenu.WMMenuCommand:
		w.menuCommand(lparam, wparam)
		return 0
	case winmenu.WMEnterLoop:
		if w.menu.Handle() != 0 && wparam == 0 { // the menu bar, outside TrackPopupMenu
			w.menuTracking = true
		}
	case winmenu.WMExitLoop:
		if wparam == 0 && w.menuTracking {
			w.menuTracking = false
			w.post(w.syncAppMenu)
		}
	case wmNotify:
		if lparam != 0 {
			return w.notify(*(**notification)(unsafe.Pointer(&lparam)), lparam)
		}
		return 0
	case wmMeasureItem:
		if lparam != 0 {
			item := *(**measureItem)(unsafe.Pointer(&lparam))
			if item.ControlType == odtListBox {
				item.ItemHeight = uint32(w.px(navItemEP))
				return 1
			}
		}
	case wmDrawItem:
		if lparam != 0 {
			item := *(**drawItem)(unsafe.Pointer(&lparam))
			switch item.ControlType {
			case odtButton:
				w.drawButton(item)
				return 1
			case odtListBox:
				w.drawNavItem(item)
				return 1
			}
		}
	case wmCtlColorStatic, wmCtlColorEdit, wmCtlColorList:
		return w.controlColor(wparam, lparam)
	}
	result, _, _ := defWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
	return result
}

func (w *window) controlColor(dc, control uintptr) uintptr {
	color, background, brush := w.colors.text, w.colors.layer, w.layer
	if w.onBase[control] {
		background, brush = w.colors.base, w.base
	}
	if w.secondary[control] {
		color = w.colors.secondary
	}
	if w.danger[control] {
		color = w.colors.critical
	}
	setTextColor.Call(dc, uintptr(color))
	setBkColor.Call(dc, uintptr(background))
	return brush
}

func (w *window) defaultButton() *button {
	if w.ocrActive && w.ocrCancel != nil {
		return w.ocrCancel
	}
	if w.owner != nil {
		return w.sheetDefault
	}
	if len(w.frame.Panes) == 0 {
		return nil
	}
	p := w.panes[len(w.frame.Panes)-1]
	id := p.view.Default()
	if id == "" {
		return nil
	}
	if p.view.Primary != nil && p.view.Primary.ID == id {
		return p.primary
	}
	for _, b := range p.commands {
		if b.action == id {
			return b
		}
	}
	return nil
}

func (w *window) command(id int, code uint16, control uintptr) {
	if control != 0 && (w.formCommand(control, code) || w.listCommand(control, code)) {
		return
	}
	if ocrCommandCancel(w.controller, control, id, idCancel) {
		return
	}
	if control == 0 && id == idCancel && w.owner != nil {
		w.act().CloseSheet()
		return
	}
	if control == w.nav {
		if code == lbnSelChange && !w.reconciling {
			index := int(int32(send(w.nav, lbGetCurSel, 0, 0)))
			if index != w.frame.ActiveTab {
				w.act().OpenTab(index)
			}
		}
		return
	}
	b := w.buttons[id]
	if b == nil || code != 0 { // BN_CLICKED
		return
	}
	if ocrButtonCancel(w.controller, b.kind == kindCancelOCR) {
		return
	}
	p := w.panes[b.pane]
	if !p.shown {
		return
	}
	switch b.kind {
	case kindBack:
		w.act().Back()
	case kindMore:
		w.showMore(p, b)
	case kindFilter:
		w.showFilter(p, b)
	case kindDismiss:
		w.act().CloseSheet()
	case kindLoad:
		w.act().LoadMore(p.view.Level)
	case kindTableSort:
		if b.hwnd == control {
			w.act().SortTable(p.view.Level, p.view.Key, b.action)
		}
	case kindOpenRow, kindMoveUp, kindMoveDown:
		if control == b.hwnd && !w.reconciling && w.sheet == nil {
			w.reorderCommand(p, b.kind)
		}
	case kindMedia:
		if b.hwnd == control && w.sheet == nil && !w.reconciling && !w.controller.Busy() {
			setFocus.Call(b.hwnd)
			controller := w.act()
			if w.owner == nil {
				w.sheetFocus = b.hwnd
			}
			controller.OpenMedia(p.view.Level, p.view.Key, b.action)
			if !controller.Busy() && w.sheet == nil {
				w.sheetFocus = 0
			}
		}
	case kindPDFPage:
		if b.hwnd == control && !w.reconciling && isWindowEnabled(control) {
			w.openPDF(p, b.media)
		}
	default:
		w.acting().Action(p.view.Level, b.action)
	}
}

func (w *window) showMore(p *pane, b *button) {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	for i, action := range p.view.More {
		label := wide(strings.ReplaceAll(action.Label, "&", "&&"))
		appendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(label)))
		runtime.KeepAlive(label)
	}
	at := screenRect(b.hwnd)
	choice, _, _ := trackPopupMenu.Call(menu, 0x0100|0x0008|0x0002, uintptr(at.Right), uintptr(at.Bottom), 0, w.hwnd, 0) // RETURNCMD|RIGHTALIGN|RIGHTBUTTON
	if index := int(choice) - 1; index >= 0 && index < len(p.view.More) {
		w.acting().Action(p.view.Level, p.view.More[index].ID)
	}
}

// masterDetail reports whether pane 0 is a list beside a detail pane.
func (w *window) masterDetail() bool {
	return len(w.frame.Panes) == 2 || w.frame.Placeholder != ""
}

func (w *window) paneOfList(hwnd uintptr) *pane {
	for i, p := range w.panes {
		if p.list == hwnd && p.shown && i < len(w.frame.Panes) {
			return p
		}
	}
	return nil
}

func (w *window) notify(n *notification, lparam uintptr) uintptr {
	if result, handled := w.formNotify(n, lparam); handled {
		return result
	}
	if p := w.paneOfTable(n.From); p != nil {
		return w.tableNotify(p, n.Code, lparam)
	}
	p := w.paneOfList(n.From)
	if p == nil || p.view.List == nil {
		return 0
	}
	rows := p.view.List.Rows
	switch n.Code {
	case lvnGetDispInfo:
		// The rows are drawn by hand; this text is what screen readers and
		// type-to-find read.
		item := &(*(**displayInfo)(unsafe.Pointer(&lparam))).Item
		if item.Mask&lvifText != 0 && item.TextLimit > 0 && item.Text != nil && item.Index >= 0 && int(item.Index) < len(rows) {
			row := rows[item.Index]
			copyUTF16(item.Text, int(item.TextLimit), listRowText(row))
		}
	case nmCustomDraw:
		draw := *(**customDraw)(unsafe.Pointer(&lparam))
		switch draw.Stage {
		case cddsPrePaint:
			return cdrfNotifyItemDraw
		case cddsItemPrePaint:
			if p.list == p.groupedList && (*(**listCustomDraw)(unsafe.Pointer(&lparam))).ItemType != 0 {
				return 0 // The common control draws native group headers.
			}
			w.drawRow(p, draw.DC, int(draw.ItemSpec))
			return cdrfSkipDefault
		}
	case lvnODStateChanged:
		if p.view.List.Multiple {
			w.selectionChanged(p)
		} else if p.view.List.Reorder {
			w.reorderSelectionChanged(p)
		}
	case lvnItemChanged:
		change := *(**listChange)(unsafe.Pointer(&lparam))
		if p.view.List.Multiple {
			if change.Changed&lvifState != 0 && (change.NewState^change.OldState)&lvisSelected != 0 {
				w.selectionChanged(p)
			}
			break
		}
		if p.view.List.Reorder {
			if change.Changed&lvifState != 0 && (change.NewState^change.OldState)&lvisSelected != 0 {
				w.reorderSelectionChanged(p)
			}
			break
		}
		if !w.reconciling && p.index == 0 && w.masterDetail() && change.Item >= 0 &&
			change.NewState&lvisSelected != 0 && change.OldState&lvisSelected == 0 {
			w.act().OpenRow(p.view.Level, int(change.Item))
		}
	case nmClick, lvnItemActivate:
		activate := *(**itemActivate)(unsafe.Pointer(&lparam))
		if activate.Item < 0 {
			break
		}
		if p.view.List.Reorder {
			if n.Code == lvnItemActivate && int(activate.Item) < len(rows) {
				controller := w.act()
				id := rows[activate.Item].ID
				if controller.PickReorderRow(p.view.Level, p.view.Key, id) {
					controller.OpenReorderRow(p.view.Level, p.view.Key, id)
				}
			}
			break
		}
		if n.Code == nmClick {
			if p.view.List.Multiple {
				break // a click selects; Enter or a double-click opens
			}
			if p.index == 0 && w.masterDetail() {
				break // selecting the row already opened it
			}
			p.clicked = time.Now()
		} else if doubleClick, _, _ := getDoubleClickTime.Call(); time.Since(p.clicked) <= time.Duration(doubleClick)*time.Millisecond {
			break // the second half of a double-click
		}
		w.act().OpenRow(p.view.Level, int(activate.Item))
	}
	return 0
}

// translate handles the window's keyboard and mouse shortcuts before
// dialog navigation sees the message.
func (w *window) translate(msg *message) bool {
	switch msg.Message {
	case wmSysKeyDown:
		if msg.WParam == 0x25 { // Alt+Left
			w.act().Back()
			return true
		}
	case wmKeyDown:
		if w.mediaKey(msg) || w.gridKey(msg) {
			return true
		}
		switch msg.WParam {
		case 0x1b: // Escape cancels OCR or speech, or dismisses a read-only multiline preview.
			if ocrEscapeKey(w.controller, msg.LParam) {
				return true
			}
			if w.act().SpeakingText() {
				if msg.LParam&(1<<30) == 0 {
					w.act().CancelSpeech()
				}
				return true
			}
			if item := w.mediaItem(msg.Window); item != nil {
				handled, dismiss := previewEscape(w.owner != nil, item.spec.kind, msg.LParam&(1<<30) != 0)
				if dismiss {
					w.act().CloseSheet()
				}
				return handled
			}
		case 0xa6: // VK_BROWSER_BACK
			w.act().Back()
			return true
		case 0x0d: // Enter activates a card or opens the focused list row.
			repeat := msg.LParam&(1<<30) != 0
			if repeat && w.owner != nil {
				return true // Held Enter may arrive after focus moves into a sheet.
			}
			if b := w.byHandle[msg.Window]; b != nil && (b.kind == kindMedia || b.kind == kindOpenRow || b.kind == kindMoveUp || b.kind == kindMoveDown || b.kind == kindPDFPage || b.kind == kindTableSort || b.kind == kindCancelOCR) {
				if !repeat {
					send(b.hwnd, bmClick, 0, 0)
				}
				return true
			}
			if p := w.paneOfTable(msg.Window); p != nil {
				if !repeat {
					w.openTableRow(p, tableRowIndex(p.table, lvisFocused))
				}
				return true
			}
			if p := w.paneOfList(msg.Window); p != nil {
				if row := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisFocused))); row >= 0 {
					if list := p.view.List; list != nil && list.Reorder && row < len(list.Rows) {
						w.act().PickReorderRow(p.view.Level, p.view.Key, list.Rows[row].ID)
						w.act().OpenReorderRow(p.view.Level, p.view.Key, list.Rows[row].ID)
					} else {
						w.act().OpenRow(p.view.Level, row)
					}
				}
				return true
			}
		}
		return w.translateShortcut(msg)
	case wmXButtonUp:
		if uint16(msg.WParam>>16) == 1 { // XBUTTON1, the mouse's back button
			w.act().Back()
			return true
		}
	}
	return false
}

// subclassed tracks the pointer over buttons, list rows and navigation
// items so they can draw a hover state.
func (w *window) subclassed(hwnd uintptr, msg uint32, lparam uintptr) {
	switch msg {
	case wmMouseMove:
		track := mouseTrack{Flags: 0x2, Window: hwnd} // TME_LEAVE
		track.Size = uint32(unsafe.Sizeof(track))
		trackMouseEvent.Call(uintptr(unsafe.Pointer(&track)))
		if b := w.byHandle[hwnd]; b != nil && w.hot != hwnd {
			old := w.hot
			w.hot = hwnd
			invalidateRect.Call(hwnd, 0, 0)
			if old != 0 {
				invalidateRect.Call(old, 0, 0)
			}
		}
		pointAt := point{int32(int16(lparam)), int32(int16(lparam >> 16))}
		if hwnd == w.nav {
			index := int(int32(send(w.nav, 0x01a9, 0, uintptr(uint32(pointAt.X)&0xffff|uint32(pointAt.Y)<<16)))) // LB_ITEMFROMPOINT
			if index>>16 != 0 {
				index = -1
			} else {
				index &= 0xffff
			}
			if index != w.navHot {
				w.navHot = index
				invalidateRect.Call(w.nav, 0, 0)
			}
		}
		for _, p := range w.panes {
			if p.list == hwnd {
				test := hitTest{Point: pointAt}
				row := int(int32(sendPtr(p.list, lvmHitTest, 0, unsafe.Pointer(&test))))
				if row != p.hotRow {
					w.redrawRows(p, p.hotRow, row)
					p.hotRow = row
				}
			}
		}
	case wmMouseLeave:
		if w.hot == hwnd {
			w.hot = 0
			invalidateRect.Call(hwnd, 0, 0)
		}
		if hwnd == w.nav && w.navHot != -1 {
			w.navHot = -1
			invalidateRect.Call(w.nav, 0, 0)
		}
		for _, p := range w.panes {
			if p.list == hwnd && p.hotRow != -1 {
				old := p.hotRow
				p.hotRow = -1
				w.redrawRows(p, old, -1)
			}
		}
	}
}

func (w *window) redrawRows(p *pane, rows ...int) {
	for _, row := range rows {
		if row >= 0 {
			send(p.list, lvmRedrawItems, uintptr(row), uintptr(row))
		}
	}
}

func (w *window) dpiChanged(dpi int, lparam uintptr) {
	if dpi <= 0 {
		return
	}
	w.dpi = dpi
	old := w.fonts
	w.fonts = newFonts(dpi)
	w.setFonts()
	old.release()
	for _, p := range w.panes {
		w.rowImages(p)
	}
	send(w.nav, lbSetItemHeight, 0, uintptr(w.px(navItemEP)))
	if lparam != 0 {
		suggested := *(**rect)(unsafe.Pointer(&lparam))
		setWindowPos.Call(w.hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.width()), uintptr(suggested.height()), 0x0004|0x0010) // NOZORDER|NOACTIVATE
	}
	w.update()
}

// requestClose closes the window once every open form may be left: the
// person keeps or discards unsaved changes first, or keeps editing and
// the window stays open.
func (w *window) requestClose() {
	app := w.appWindows
	if app != nil && app.main == w && app.secondary != nil {
		app.requestClose()
		return
	}
	w.checkClose(w.close, func() {})
}

func (w *window) busyForClose() bool {
	// CloseWithCancel can cancel active recognition, speech, or streamed sharing and resume closing.
	return w.controller != nil && w.controller.Busy() && !w.controller.RecognizingText() && !w.controller.SpeakingText() && !w.controller.SharingStreamFiles()
}

func (w *window) checkClose(proceed, cancelled func()) {
	app := w.appWindows
	multiWindowClose := app != nil && (app.quitting || app.secondary == w)
	if w.closing || w.checkingClose || (multiWindowClose && w.busyForClose()) {
		cancelled()
		return
	}
	if w.controller == nil {
		proceed()
		return
	}
	w.checkingClose = true
	editor := w
	if w.sheet != nil {
		editor = w.sheet
	}
	editor.act().CloseWithCancel(func() {
		w.checkingClose = false
		proceed()
	}, func() {
		w.checkingClose = false
		cancelled()
	})
}

func (w *window) close() {
	if w.closing {
		return
	}
	w.closing = true
	if app := w.appWindows; app != nil && app.main == w && app.secondary != nil {
		app.secondary.close()
	}
	w.pdf.clear()
	w.removeNotificationIcon()
	showWindow.Call(w.hwnd, 0)
	if w.controller != nil {
		w.controller.ReleaseKeepAwake()
		w.closeErr = w.controller.Shutdown()
	}
	if app := w.appWindows; app != nil && app.secondary == w {
		app.secondaryErr = errors.Join(app.secondaryErr, w.closeErr)
	}
	w.destroy()
}

func (w *window) destroy() {
	if w.owner == nil && w.controller != nil {
		w.controller.ReleaseKeepAwake()
	}
	if active == w && w.keepAwake != nil && !w.keepAwake.Close() {
		w.closeErr = errors.Join(w.closeErr, errors.New("could not release keep-awake"))
	}
	w.work.Lock()
	if w.work.closed {
		w.work.Unlock()
		return
	}
	pending := w.work.queue
	w.work.closed, w.work.queue = true, nil
	w.work.Unlock()
	for _, item := range pending {
		if item.cancel != nil {
			item.cancel()
		}
	}
	releaseStreamFile(w.hwnd)
	if w.sheet != nil {
		releaseStreamFile(w.sheet.hwnd)
	}
	w.fileWorkers.Wait()
	if w.cancelPrint != nil {
		w.cancelPrint()
		w.printWorkers.Wait()
	}
	stopOCRWorkers(w.cancelOCR, &w.ocrWorkers)
	if w.cancelSpeech != nil {
		w.cancelSpeech()
		w.speechWorkers.Wait()
	}
	if w.cancelShare != nil {
		w.cancelShare()
		w.shareWorkers.Wait()
	}
	if w.mediaControls != nil {
		w.mediaControls.Close()
	}
	w.pdf.clear()
	for _, p := range w.panes {
		if p != nil {
			w.removeForm(p)
			w.removeMedia(p)
			w.clearGrid(p.grid)
			if p.grid != nil {
				w.access.clear(p.grid.hwnd)
			}
			w.access.clear(p.progressBar)
		}
	}
	if w.nav != 0 {
		w.access.clear(w.nav)
	}
	if w.ocrCancel != nil {
		w.access.clear(w.ocrCancel.hwnd)
	}
	for _, p := range w.panes {
		if p != nil {
			w.access.clear(p.search)
			w.access.clear(p.richText)
		}
	}
	if w.sheet != nil {
		w.sheet.closing = true
		w.sheet.destroy()
		w.sheet = nil
	}
	// DestroyWindow also destroys the attached menu bar and its submenus.
	w.menu = winmenu.Menu{}
	destroyWindow.Call(w.hwnd)
	delete(windowsByHandle, w.hwnd)
	if w.owner == nil {
		w.access.release()
	}
	w.fonts.release()
	for _, brush := range []uintptr{w.base, w.layer} {
		if brush != 0 {
			deleteObject.Call(brush)
		}
	}
	// The pane owns the image list shared by its two list controls.
	for _, p := range w.panes {
		if p != nil && p.images != 0 {
			imageListDestroy.Call(p.images)
			p.images = 0
		}
	}
	if active == w {
		active = nil
		windowThread.Unlock()
	}
	if app := w.appWindows; app != nil && app.secondary == w {
		app.secondary = nil
	}
}

// loop runs the message loop until the window is destroyed.
func (w *window) loop() error {
	for {
		var msg message
		pointer := unsafe.Pointer(&msg)
		ok, _, err := getMessage.Call(uintptr(pointer), 0, 0, 0)
		switch int32(ok) {
		case -1:
			return fmt.Errorf("read window message: %w", err)
		case 0:
			return nil
		}
		dispatch(&msg)
		runtime.KeepAlive(&msg)
	}
}

func isChildWindow(parent, child uintptr) bool {
	ok, _, _ := isChild.Call(parent, child)
	return ok != 0
}

func dispatch(msg *message) {
	pointer := unsafe.Pointer(msg)
	if target := windowOf(msg.Window); target != nil && !target.closing && target.sheet == nil && target.controller != nil {
		if target.translate(msg) {
			return
		}
		if handled, _, _ := isDialogMessage.Call(target.hwnd, uintptr(pointer)); handled != 0 {
			return
		}
	}
	translateMessage.Call(uintptr(pointer))
	dispatchMessage.Call(uintptr(pointer))
	runtime.KeepAlive(msg)
}

func syscallN(proc uintptr, args ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(proc, args...)
	return result
}

func copyUTF16(dst *uint16, limit int, text string) {
	buffer := unsafe.Slice(dst, limit)
	end := copy(buffer[:len(buffer)-1], utf16.Encode([]rune(text)))
	if end > 0 && buffer[end-1] >= 0xd800 && buffer[end-1] <= 0xdbff {
		end--
	}
	buffer[end] = 0
}
