package windows

import (
	"bytes"
	"image"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func init() { renderer.MediaComponent = media.Name }

const (
	bmClick       = 0x00f5
	ssOwnerDraw   = 0x000d
	ssBitmap      = 0x000e
	wmSetFocus    = 0x0007
	wmKillFocus   = 0x0008
	wmGetDlgCode  = 0x0087
	wmVScroll     = 0x0115
	wmMouseWheel  = 0x020a
	wmPrintClient = 0x0318
)

type mediaSpec struct {
	key, title, detail string
	kind               int
	linked, large      bool
	glyph              rune
	image              *nativeframe.MediaImageView
	page               *pdfPage
	pdf                *files.Document
	index              uint32
	disabled           bool
}

type mediaControl struct {
	spec        mediaSpec
	hwnd, label uintptr
	button      *button
	top, height int
	bitmap      uintptr
	bitmapSize  image.Point
	decoded     bool
}

func (item *mediaControl) focusable() bool {
	return item.button != nil && !item.spec.disabled || item.spec.kind == mediaText
}

type mediaPanel struct {
	hwnd                         uintptr
	items                        []*mediaControl
	controls                     map[uintptr]*mediaControl
	offset, height, total, wheel int
}

type scrollInfo struct {
	size, mask    uint32
	min, max      int32
	page          uint32
	pos, trackPos int32
}

var (
	getScrollInfo = user32.NewProc("GetScrollInfo")
	setScrollInfo = user32.NewProc("SetScrollInfo")
	mediaSubclass = windows.NewCallback(mediaProc)
)

func mediaSpecs(pane nativeframe.PaneView, pdf *pdfViewer) []mediaSpec {
	var specs []mediaSpec
	file := func(f nativeframe.MediaFileView) {
		specs = append(specs, mediaSpec{key: f.Key, title: f.Name, detail: f.Detail, kind: mediaFile,
			linked: f.Linked, glyph: Glyphs[f.Icon]})
	}
	for _, group := range pane.Media {
		preview := group.Preview
		if preview != nil {
			file(preview.File)
			if preview.Caption != "" {
				specs = append(specs, mediaSpec{key: group.Key + "/caption", kind: mediaLabel, title: preview.Caption})
			}
		}
		for i := range group.Images {
			img := &group.Images[i]
			specs = append(specs, mediaSpec{key: img.Key, kind: mediaImage, title: img.Picture.Alt,
				image: img, linked: img.Linked, large: preview != nil})
		}
		for _, attachment := range group.Files {
			file(attachment)
		}
		if preview != nil {
			if preview.PDF != nil {
				specs = append(specs, pdfSpecs(pdf, pane.Key, preview)...)
			}
			if preview.Notice != "" {
				specs = append(specs, mediaSpec{key: group.Key + "/notice", kind: mediaLabel, title: preview.Notice})
			}
			if preview.Text != "" {
				specs = append(specs, mediaSpec{key: group.Key + "/text", kind: mediaText, title: preview.Title, detail: preview.Text})
			}
		}
	}
	return specs
}

func (w *window) updateMedia(p *pane, old nativeframe.PaneView) bool {
	if old.Route != p.view.Route || (p.form != nil && old.Key != p.view.Key) {
		w.removeMedia(p)
	}
	groups := p.view.Media
	if len(groups) == 0 {
		changed := p.media != nil
		w.removeMedia(p)
		return changed
	}
	pdf := w.pdfViewer()
	sameGroups := p.media != nil && len(old.Media) > 0 && &old.Media[0] == &groups[0]
	if sameGroups && !slices.ContainsFunc(groups, func(group nativeframe.MediaView) bool {
		return group.Preview != nil && group.Preview.PDF != nil
	}) {
		return false // the controller publishes immutable snapshots
	}
	specs := mediaSpecs(p.view, pdf)
	if sameGroups && slices.EqualFunc(p.media.items, specs, func(item *mediaControl, spec mediaSpec) bool { return item.spec == spec }) {
		return false
	}
	if p.media == nil {
		hwnd := w.childControl(w.hwnd, wsExControlParent, "STATIC", wsVScroll|wsClipChildren|ssNoPrefix, "")
		if hwnd == 0 {
			return false
		}
		p.media = &mediaPanel{hwnd: hwnd, controls: map[uintptr]*mediaControl{}}
		setWindowPos.Call(hwnd, p.heading, 0, 0, 0, 0, 0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
		w.access.setName(hwnd, "Attachments and previews")
		setWindowSubclass.Call(hwnd, mediaSubclass, 2, 0)
	}
	panel := p.media
	previous := make(map[string]*mediaControl, len(panel.items))
	for _, item := range panel.items {
		previous[item.spec.key] = item
	}
	panel.items = make([]*mediaControl, 0, len(specs))
	for _, spec := range specs {
		item := previous[spec.key]
		delete(previous, spec.key)
		if item != nil && (item.spec.kind != spec.kind || item.spec.linked != spec.linked) {
			w.removeMediaItem(panel, item)
			item = nil
		}
		if item == nil {
			item = w.newMediaItem(p, spec)
			if item == nil {
				continue
			}
		}
		w.updateMediaItem(item, spec)
		panel.items = append(panel.items, item)
	}
	for _, item := range previous {
		w.removeMediaItem(panel, item)
	}
	if len(panel.items) == 0 {
		w.removeMedia(p)
		return true
	}
	after := uintptr(0) // HWND_TOP
	for _, item := range panel.items {
		if item.label != 0 {
			setWindowPos.Call(item.label, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010)
			after = item.label
		}
		setWindowPos.Call(item.hwnd, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010)
		after = item.hwnd
	}
	return true
}

func (w *window) childControl(parent, ex uintptr, class string, style uintptr, text string) uintptr {
	name, label := wide(class), wide(text)
	hwnd, _, _ := createWindow.Call(ex, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(label)), wsChild|style,
		0, 0, 0, 0, parent, 0, 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(label)
	return hwnd
}

func (w *window) newMediaItem(p *pane, spec mediaSpec) *mediaControl {
	panel := p.media
	item := &mediaControl{}
	switch {
	case spec.kind == mediaPDFButton:
		item.button = w.newChildButton(panel.hwnd, kindPDFPage, 0, "", p.index, "")
		item.hwnd = item.button.hwnd
		item.button.media = item
	case spec.linked:
		item.button = w.newChildButton(panel.hwnd, kindMedia, 0, "", p.index, spec.key)
		item.hwnd = item.button.hwnd
		item.button.media = item
	case spec.kind == mediaText:
		item.hwnd = w.childControl(panel.hwnd, wsExClientEdge, "EDIT", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, "")
		if item.hwnd != 0 {
			item.label = w.childControl(panel.hwnd, 0, "STATIC", ssNoPrefix|ssEndEllipsis, "")
			themeControl(item.hwnd, w.colors)
			visible(item.label, true)
		}
	case spec.kind == mediaImage:
		// SS_BITMAP gives the passive preview the standard graphic role.
		item.hwnd = w.childControl(panel.hwnd, 0, "STATIC", ssBitmap, "")
	case spec.kind == mediaFile:
		item.hwnd = w.childControl(panel.hwnd, 0, "STATIC", ssNoPrefix|ssOwnerDraw, "")
	default:
		item.hwnd = w.childControl(panel.hwnd, 0, "STATIC", ssNoPrefix, "")
	}
	if item.hwnd == 0 {
		return nil
	}
	panel.controls[item.hwnd] = item
	setWindowSubclass.Call(item.hwnd, mediaSubclass, 2, 0)
	w.setMediaFont(item, spec.kind)
	visible(item.hwnd, true)
	return item
}

func (w *window) updateMediaItem(item *mediaControl, spec mediaSpec) {
	old := item.spec
	if old.page != spec.page || old.image != spec.image && (old.image == nil || spec.image == nil || !bytes.Equal(old.image.Picture.Data, spec.image.Picture.Data)) {
		item.clearBitmap()
	}
	item.spec = spec
	if old.disabled != spec.disabled {
		enableWindow.Call(item.hwnd, boolArg(!spec.disabled))
	}
	if old.title != spec.title || old.detail != spec.detail {
		name := spec.title
		switch {
		case spec.kind == mediaText:
			setIfChanged(item.label, name)
			setIfChanged(item.hwnd, spec.detail)
		case spec.kind == mediaFile:
			if spec.detail != "" {
				name += ", " + spec.detail
			}
		}
		if item.button != nil {
			w.relabel(item.button, name)
			// The native button name interprets ampersands as mnemonics.
			setText(item.hwnd, strings.ReplaceAll(name, "&", "&&"))
		} else if spec.kind != mediaText && spec.kind != mediaImage {
			setIfChanged(item.hwnd, name)
		}
		w.access.setName(item.hwnd, name)
	}
	invalidateRect.Call(item.hwnd, 0, 0)
}

func (w *window) removeMediaItem(panel *mediaPanel, item *mediaControl) {
	item.clearBitmap()
	w.access.clear(item.hwnd)
	delete(panel.controls, item.hwnd)
	if item.button != nil {
		w.removeButton(item.button)
	} else {
		destroyWindow.Call(item.hwnd)
	}
	if item.label != 0 {
		destroyWindow.Call(item.label)
	}
}

func (w *window) removeMedia(p *pane) {
	if panel := p.media; panel != nil {
		for _, item := range panel.items {
			w.removeMediaItem(panel, item)
		}
		w.access.clear(panel.hwnd)
		p.media = nil
		destroyWindow.Call(panel.hwnd)
	}
}

func (w *window) setMediaFont(item *mediaControl, kind int) {
	font := w.fonts.body
	if kind == mediaLabel {
		font = w.fonts.caption
	}
	send(item.hwnd, wmSetFont, font, 1)
	if item.label != 0 {
		send(item.label, wmSetFont, w.fonts.body, 1)
	}
}

func (w *window) mediaFonts(p *pane) {
	if p.media != nil {
		for _, item := range p.media.items {
			w.setMediaFont(item, item.spec.kind)
		}
	}
}

func (w *window) themeMedia(p *pane) {
	if p.media != nil {
		for _, item := range p.media.items {
			if item.spec.kind == mediaText {
				themeControl(item.hwnd, w.colors)
			}
		}
	}
}

func (w *window) mediaItem(hwnd uintptr) *mediaControl {
	for _, p := range w.panes {
		if p != nil && p.media != nil {
			if item := p.media.controls[hwnd]; item != nil {
				return item
			}
		}
	}
	return nil
}

// layoutMedia keeps a separate scroll area when media shares a pane with
// a form or list. Scrolling attachments leaves those controls in place.
func (w *window) layoutMedia(p *pane, left, top, width, bottom int) int {
	panel := p.media
	if panel == nil {
		return top
	}
	limit := max(0, bottom-top)
	if p.form != nil || p.view.List != nil || p.view.Text != "" || len(p.view.RichText) != 0 {
		limit = min(w.px(200), limit*2/5)
	}
	if width <= w.px(4) || limit == 0 {
		visible(panel.hwnd, false)
		return top
	}
	panel.total = w.measureMedia(panel, width)
	panel.height = min(panel.total, limit)
	move(panel.hwnd, left, top, width, panel.height)
	overflow := panel.total > panel.height
	showScrollBar.Call(panel.hwnd, 1, boolArg(overflow)) // SB_VERT
	if overflow {
		panel.total = w.measureMedia(panel, clientRect(panel.hwnd).width())
	}
	style, _, _ := getWindowLongPtr.Call(panel.hwnd, gwlStyle)
	newStyle := style &^ wsTabStop
	if overflow {
		newStyle |= wsTabStop
	}
	if style != newStyle {
		setWindowLongPtr.Call(panel.hwnd, gwlStyle, newStyle)
	}
	w.scrollMedia(panel, panel.offset)
	visible(panel.hwnd, true)
	return top + panel.height + w.px(gapEP)
}

func (w *window) measureMedia(panel *mediaPanel, width int) int {
	gutter := w.px(2)
	y := gutter
	for _, item := range panel.items {
		item.top, item.height = y, w.px(56)
		switch item.spec.kind {
		case mediaPDFButton:
			item.height = w.px(buttonEP)
		case mediaImage:
			item.height = w.px(126)
			if item.spec.large {
				item.height = w.px(300)
			}
		case mediaLabel:
			item.height = w.textHeight(item.hwnd, w.fonts.caption, width-2*gutter) + gutter
		case mediaText:
			item.height = w.lineHeight(w.fonts.body) + w.px(136)
		}
		y += item.height + w.px(tightEP)
	}
	return y - w.px(tightEP) + gutter
}

func (w *window) scrollMedia(panel *mediaPanel, y int) {
	panel.offset = min(max(0, y), max(0, panel.total-panel.height))
	info := scrollInfo{mask: 0x7, max: int32(panel.total - 1), page: uint32(panel.height), pos: int32(panel.offset)} // RANGE|PAGE|POS
	info.size = uint32(unsafe.Sizeof(info))
	setScrollInfo.Call(panel.hwnd, 1, uintptr(unsafe.Pointer(&info)), 1)
	gutter := w.px(2)
	width := clientRect(panel.hwnd).width() - 2*gutter
	for _, item := range panel.items {
		top, height := item.top-panel.offset, item.height
		if item.label != 0 {
			line := w.lineHeight(w.fonts.body) + gutter
			move(item.label, gutter, top, width, line)
			top, height = top+line, height-line
		}
		move(item.hwnd, gutter, top, width, height)
		if top >= panel.height || top+height <= 0 {
			item.clearBitmap()
		}
	}
	invalidateRect.Call(panel.hwnd, 0, 1)
}

func (w *window) revealMedia(panel *mediaPanel, item *mediaControl) {
	if item.top < panel.offset || item.height > panel.height {
		w.scrollMedia(panel, item.top-w.px(2))
	} else if end := item.top + item.height + w.px(2); end > panel.offset+panel.height {
		w.scrollMedia(panel, end-panel.height)
	}
}

// Forward native control notifications through the clipping parent.
func mediaProc(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
	if w := windowOf(hwnd); w != nil {
		for _, pane := range w.panes {
			if pane == nil || pane.media == nil {
				continue
			}
			panel := pane.media
			if hwnd == panel.hwnd {
				if result, handled := w.mediaPanelMessage(panel, uint32(msg), wparam, lparam); handled {
					return result
				}
				break
			}
			if item := panel.controls[hwnd]; item != nil {
				if msg == wmSetFocus {
					w.revealMedia(panel, item)
				}
				if item.spec.kind == mediaImage && item.button == nil && (msg == wmPaint || msg == wmPrintClient) {
					w.paintMedia(hwnd, uint32(msg), wparam, item)
					return 0
				}
				break
			}
		}
	}
	result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
	return result
}

func (w *window) mediaPanelMessage(panel *mediaPanel, msg uint32, wparam, lparam uintptr) (uintptr, bool) {
	switch msg {
	case wmCommand, wmCtlColorStatic, wmCtlColorEdit:
		return send(w.hwnd, msg, wparam, lparam), true
	case wmDrawItem:
		item := *(**drawItem)(unsafe.Pointer(&lparam))
		if item.ControlType == odtButton {
			w.drawButton(item)
		} else if media := panel.controls[item.Item]; media != nil {
			w.drawMediaCard(item.DC, item.Rect, media, false, false)
		}
		return 1, true
	case wmPaint, wmPrintClient:
		w.paintMedia(panel.hwnd, msg, wparam, nil)
		return 0, true
	case wmSetFocus, wmKillFocus:
		invalidateRect.Call(panel.hwnd, 0, 1)
	case wmGetDlgCode:
		return 0x1, true // DLGC_WANTARROWS
	case wmMouseWheel:
		panel.wheel += int(int16(wparam >> 16))
		steps := panel.wheel / 120
		panel.wheel %= 120
		if steps != 0 {
			w.scrollMedia(panel, panel.offset-steps*w.px(48))
		}
		return 0, true
	case wmVScroll:
		y := panel.offset
		switch uint16(wparam) {
		case 0: // SB_LINEUP
			y -= w.px(24)
		case 1: // SB_LINEDOWN
			y += w.px(24)
		case 2: // SB_PAGEUP
			y -= panel.height
		case 3: // SB_PAGEDOWN
			y += panel.height
		case 4, 5: // SB_THUMBPOSITION, SB_THUMBTRACK
			info := scrollInfo{mask: 0x10} // SIF_TRACKPOS
			info.size = uint32(unsafe.Sizeof(info))
			getScrollInfo.Call(panel.hwnd, 1, uintptr(unsafe.Pointer(&info)))
			y = int(info.trackPos)
		case 6: // SB_TOP
			y = 0
		case 7: // SB_BOTTOM
			y = panel.total
		}
		if y != panel.offset {
			w.scrollMedia(panel, y)
		}
		return 0, true
	}
	return 0, false
}

func (w *window) mediaKey(msg *message) bool {
	for _, p := range w.panes {
		if p.media == nil || p.media.hwnd != msg.Window {
			continue
		}
		var scroll uintptr
		switch msg.WParam {
		case 0x26: // VK_UP
			scroll = 0
		case 0x28: // VK_DOWN
			scroll = 1
		case 0x21: // VK_PRIOR
			scroll = 2
		case 0x22: // VK_NEXT
			scroll = 3
		case 0x24: // VK_HOME
			scroll = 6
		case 0x23: // VK_END
			scroll = 7
		default:
			return false
		}
		send(p.media.hwnd, wmVScroll, scroll, 0)
		return true
	}
	return false
}
