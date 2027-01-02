package windows

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type gridTile struct {
	row        nativeframe.RowView
	main, open uintptr
	index      int
	checked    bool
	current    bool
	mainRect   rect
	openRect   rect
	placed     bool
}

type gridPanel struct {
	hwnd                   uintptr
	key, columns           int
	offset, height, extent int
	wheel                  int
	multiple               bool
	name                   string
	tiles                  []*gridTile
	controls               map[uintptr]*gridTile
}

var gridSubclass = windows.NewCallback(gridProc)

func (w *window) createGrid(p *pane) uintptr {
	hwnd := w.childControl(w.hwnd, wsExControlParent, "STATIC", wsVScroll|wsClipChildren, "")
	if hwnd != 0 {
		p.grid = &gridPanel{hwnd: hwnd, controls: map[uintptr]*gridTile{}}
		setWindowSubclass.Call(hwnd, gridSubclass, 3, 0)
	}
	return hwnd
}

func (w *window) clearGrid(grid *gridPanel) {
	for _, tile := range grid.tiles {
		w.removeGridControl(grid, tile.main)
		w.removeGridControl(grid, tile.open)
	}
	grid.tiles = nil
	grid.key, grid.offset, grid.wheel = 0, 0, 0
}

func (w *window) removeGridControl(grid *gridPanel, hwnd uintptr) {
	if hwnd != 0 {
		delete(grid.controls, hwnd)
		w.access.clear(hwnd)
		destroyWindow.Call(hwnd)
	}
}

func (w *window) gridButton(grid *gridPanel, tile *gridTile, style uintptr) uintptr {
	hwnd := w.childControl(grid.hwnd, 0, "BUTTON", wsTabStop|bsMultiline|style, "")
	if hwnd != 0 {
		grid.controls[hwnd] = tile
		setWindowSubclass.Call(hwnd, gridSubclass, 3, 0)
		send(hwnd, wmSetFont, w.fonts.body, 0)
		themeControl(hwnd, w.colors)
		visible(hwnd, true)
	}
	return hwnd
}

func (w *window) ensureGridTile(grid *gridPanel, previous map[string]*gridTile, row nativeframe.RowView, index int) (*gridTile, bool) {
	dirty := false
	tile := previous[row.ID]
	delete(previous, row.ID)
	if tile == nil {
		tile = &gridTile{}
		style := uintptr(0)
		if grid.multiple {
			style = bsAutoCheckBox | 0x1000 // BS_PUSHLIKE
		}
		tile.main = w.gridButton(grid, tile, style)
		dirty = true
	} else if tile.index != index {
		dirty = true
	}
	if row.Enabled && grid.multiple && tile.open == 0 {
		tile.open = w.gridButton(grid, tile, 0)
		tile.placed = false
		dirty = true
	} else if !row.Enabled && tile.open != 0 {
		w.removeGridControl(grid, tile.open)
		tile.open = 0
		tile.openRect = rect{}
		tile.placed = false
		dirty = true
	}
	return tile, dirty
}

func (w *window) syncGridTileState(grid *gridPanel, tile *gridTile, row nativeframe.RowView, index int, isChosen, current bool) {
	oldRow := tile.row
	tile.row, tile.index, tile.checked = row, index, isChosen
	currentChanged := current != tile.current
	if currentChanged || row != oldRow {
		label := row.Title
		if row.Detail != "" {
			label += "\n" + row.Detail
		}
		if current && !grid.multiple {
			label += "\nIn detail pane"
		}
		w.gridLabel(tile.main, label, row.GridName())
		enableWindow.Call(tile.main, boolArg(row.GridFocusable()))
		if tile.open != 0 {
			w.gridLabel(tile.open, "Open", "Open "+row.GridName())
		}
	}
	if grid.multiple {
		send(tile.main, bmSetCheck, boolArg(tile.checked), 0)
	}
	if currentChanged {
		tile.current = current
		description := ""
		if current {
			description = "Open in the detail pane."
		}
		hwnd := tile.main
		if tile.open != 0 {
			hwnd = tile.open
		}
		w.access.setDescription(hwnd, description)
	}
}

func (w *window) updateGrid(p *pane) {
	grid, list := p.grid, p.view.List
	if list == nil || list.Grid == nil {
		visible(grid.hwnd, false)
		w.clearGrid(grid)
		return
	}
	layoutDirty := false
	if grid.key != list.Grid.Key || grid.multiple != list.Multiple {
		w.clearGrid(grid)
		grid.key, grid.multiple = list.Grid.Key, list.Multiple
		layoutDirty = true
	}
	name := list.Header
	if name == "" {
		name = p.view.Heading
	}
	if grid.name != name {
		grid.name = name
		w.access.setName(grid.hwnd, name)
	}
	var chosen map[int]struct{}
	if len(list.Chosen) > 0 {
		chosen = make(map[int]struct{}, len(list.Chosen))
		for _, idx := range list.Chosen {
			chosen[idx] = struct{}{}
		}
	}
	previous := make(map[string]*gridTile, len(grid.tiles))
	for _, tile := range grid.tiles {
		previous[tile.row.ID] = tile
	}
	grid.tiles = grid.tiles[:0]
	after := uintptr(0) // HWND_TOP
	for i, row := range list.Rows {
		tile, tileDirty := w.ensureGridTile(grid, previous, row, i)
		layoutDirty = layoutDirty || tileDirty
		_, isChosen := chosen[i]
		w.syncGridTileState(grid, tile, row, i, isChosen, list.Selected == i)
		grid.tiles = append(grid.tiles, tile)
		for _, hwnd := range []uintptr{tile.main, tile.open} {
			if hwnd != 0 {
				setWindowPos.Call(hwnd, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
				after = hwnd
			}
		}
	}
	if len(previous) > 0 {
		layoutDirty = true
		for _, tile := range previous {
			w.removeGridControl(grid, tile.main)
			w.removeGridControl(grid, tile.open)
		}
	}
	visible(grid.hwnd, len(grid.tiles) > 0)
	if layoutDirty && grid.columns > 0 && grid.height > 0 && len(grid.tiles) > 0 {
		grid.extent = nativeframe.GridExtent(len(grid.tiles), grid.columns, w.px(nativeframe.GridHeight), w.px(nativeframe.GridGap))
		showScrollBar.Call(grid.hwnd, 1, boolArg(grid.extent > grid.height)) // SB_VERT
		w.scrollGrid(grid, grid.offset)
	}
}

func (w *window) gridLabel(hwnd uintptr, label, name string) {
	text := strings.ReplaceAll(strings.ReplaceAll(label, "&", "&&"), "\n", "\r\n")
	if windowText(hwnd) != text {
		setText(hwnd, text)
	}
	w.access.setName(hwnd, name)
}

func (w *window) themeGrid(p *pane) {
	if p.grid == nil {
		return
	}
	for _, tile := range p.grid.tiles {
		for _, hwnd := range []uintptr{tile.main, tile.open} {
			if hwnd != 0 {
				themeControl(hwnd, w.colors)
			}
		}
	}
}

func (w *window) layoutGrid(p *pane, left, top, width, height int) {
	grid := p.grid
	if width <= 0 || height <= 0 || len(grid.tiles) == 0 {
		visible(grid.hwnd, false)
		return
	}
	grid.height = height
	move(grid.hwnd, left, top, width, height)
	columns := func(width int) int { return nativeframe.GridColumns(width*96/w.dpi, p.view.List.Grid.Columns) }
	extent := func(columns int) int {
		return nativeframe.GridExtent(len(grid.tiles), columns, w.px(nativeframe.GridHeight), w.px(nativeframe.GridGap))
	}
	showScrollBar.Call(grid.hwnd, 1, boolArg(extent(columns(width)) > height)) // SB_VERT
	grid.columns = columns(clientRect(grid.hwnd).width())
	grid.extent = extent(grid.columns)
	w.scrollGrid(grid, grid.offset)
	visible(grid.hwnd, true)
	if tile := grid.controls[focused()]; tile != nil {
		w.revealGrid(grid, tile)
	}
}

func (w *window) scrollGrid(grid *gridPanel, offset int) {
	grid.offset = min(max(0, offset), max(0, grid.extent-grid.height))
	info := scrollInfo{mask: 0x7, max: int32(grid.extent - 1), page: uint32(grid.height), pos: int32(grid.offset)}
	info.size = uint32(unsafe.Sizeof(info))
	setScrollInfo.Call(grid.hwnd, 1, uintptr(unsafe.Pointer(&info)), 1)
	width, height, gap := clientRect(grid.hwnd).width(), w.px(nativeframe.GridHeight), w.px(nativeframe.GridGap)
	openHeight := w.px(buttonEP)
	openGap := w.px(2)

	type tileMove struct {
		hwnd       uintptr
		x, y, w, h int
	}
	var pending []tileMove
	for _, tile := range grid.tiles {
		x, span := nativeframe.GridSlot(width, grid.columns, tile.index%grid.columns, gap)
		y, main := tile.index/grid.columns*(height+gap)-grid.offset, height
		if tile.open != 0 {
			main -= openHeight
			nextOpen := rect{Left: int32(x), Top: int32(y + main + openGap), Right: int32(x + span), Bottom: int32(y + height)}
			if !tile.placed || tile.openRect != nextOpen {
				tile.openRect = nextOpen
				pending = append(pending, tileMove{hwnd: tile.open, x: x, y: y + main + openGap, w: span, h: height - main - openGap})
			}
		}
		nextMain := rect{Left: int32(x), Top: int32(y), Right: int32(x + span), Bottom: int32(y + main)}
		if !tile.placed || tile.mainRect != nextMain {
			tile.mainRect = nextMain
			pending = append(pending, tileMove{hwnd: tile.main, x: x, y: y, w: span, h: main})
		}
		tile.placed = true
	}
	if len(pending) == 0 {
		return
	}
	const swpFlags = 0x0004 | 0x0010 // SWP_NOZORDER | SWP_NOACTIVATE
	hdwp, _, _ := beginDeferWindowPos.Call(uintptr(len(pending)))
	for _, m := range pending {
		if hdwp != 0 {
			hdwp, _, _ = deferWindowPos.Call(hdwp, m.hwnd, 0, uintptr(m.x), uintptr(m.y), uintptr(m.w), uintptr(m.h), swpFlags)
		} else {
			move(m.hwnd, m.x, m.y, m.w, m.h)
		}
	}
	if hdwp != 0 {
		endDeferWindowPos.Call(hdwp)
	}
	invalidateRect.Call(grid.hwnd, 0, 1)
}

func (w *window) revealGrid(grid *gridPanel, tile *gridTile) {
	if grid.columns == 0 || grid.height == 0 {
		return
	}
	height := w.px(nativeframe.GridHeight)
	top := tile.index / grid.columns * (height + w.px(nativeframe.GridGap))
	offset := min(top, max(grid.offset, top+height-grid.height))
	if offset != grid.offset {
		w.scrollGrid(grid, offset)
	}
}

func (w *window) gridControl(hwnd uintptr) (*pane, *gridTile) {
	for _, p := range w.panes {
		if p != nil && p.grid != nil {
			if tile := p.grid.controls[hwnd]; tile != nil {
				return p, tile
			}
		}
	}
	return nil, nil
}

func (w *window) focusGrid(p *pane) bool {
	grid := p.grid
	if !isVisible(grid.hwnd) || len(grid.tiles) == 0 {
		return false
	}
	if index := p.view.List.GridFocusIndex(); index >= 0 {
		setFocus.Call(grid.tiles[index].main)
		return true
	}
	return false
}

func (w *window) gridKey(msg *message) bool {
	p, tile := w.gridControl(msg.Window)
	if tile == nil {
		return false
	}
	grid := p.grid
	var direction nativeframe.GridDirection
	switch msg.WParam {
	case 0x25: // Left
		direction = nativeframe.GridLeft
	case 0x27: // Right
		direction = nativeframe.GridRight
	case 0x26: // Up
		direction = nativeframe.GridUp
	case 0x28: // Down
		direction = nativeframe.GridDown
	case 0x24: // Home
		direction = nativeframe.GridFirst
	case 0x23: // End
		direction = nativeframe.GridLast
	case 0x0d: // Enter
		if msg.LParam&(1<<30) == 0 {
			if tile.open != 0 {
				w.act().OpenGridItem(p.view.Level, grid.key, tile.row.ID)
			} else {
				send(tile.main, bmClick, 0, 0)
			}
		}
		return true
	default:
		return false
	}
	if index := nativeframe.MoveGridFocus(p.view.List.Rows, max(1, grid.columns), tile.index, direction); index >= 0 {
		setFocus.Call(grid.tiles[index].main)
	}
	return true
}

func gridProc(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
	if w := windowOf(hwnd); w != nil {
		if p, tile := w.gridControl(hwnd); tile != nil {
			if msg == wmSetFocus {
				w.controller.FocusGridItem(p.view.Level, p.grid.key, tile.row.ID)
				w.revealGrid(p.grid, tile)
			}
		} else {
			for _, p := range w.panes {
				if p != nil && p.grid != nil && p.grid.hwnd == hwnd && w.gridMessage(p, uint32(msg), wparam, lparam) {
					return 0
				}
			}
		}
	}
	result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
	return result
}

func (w *window) gridMessage(p *pane, msg uint32, wparam, lparam uintptr) bool {
	grid := p.grid
	switch msg {
	case wmCommand:
		if tile := grid.controls[lparam]; tile != nil && uint16(wparam>>16) == 0 && tile.row.GridFocusable() && !w.reconciling {
			setFocus.Call(lparam)
			if grid.multiple && tile.main == lparam {
				if !w.act().ToggleGridItem(p.view.Level, grid.key, tile.row.ID) {
					send(tile.main, bmSetCheck, boolArg(tile.checked), 0)
				}
			} else {
				w.act().OpenGridItem(p.view.Level, grid.key, tile.row.ID)
			}
		}
	case wmMouseWheel:
		grid.wheel += int(int16(wparam >> 16))
		steps := grid.wheel / 120
		grid.wheel %= 120
		if steps != 0 && grid.columns != 0 {
			w.scrollGrid(grid, grid.offset-steps*w.px(48))
		}
	case wmVScroll:
		if grid.columns == 0 {
			return true
		}
		w.scrollGrid(grid, w.vscrollPos(grid.hwnd, wparam, grid.offset, grid.height, grid.extent))
	default:
		return false
	}
	return true
}

func (w *window) vscrollPos(hwnd, wparam uintptr, offset, page, max int) int {
	switch uint16(wparam) {
	case 0: // SB_LINEUP
		return offset - w.px(24)
	case 1: // SB_LINEDOWN
		return offset + w.px(24)
	case 2: // SB_PAGEUP
		return offset - page
	case 3: // SB_PAGEDOWN
		return offset + page
	case 4, 5: // SB_THUMBPOSITION, SB_THUMBTRACK
		info := scrollInfo{mask: 0x10} // SIF_TRACKPOS
		info.size = uint32(unsafe.Sizeof(info))
		getScrollInfo.Call(hwnd, 1, uintptr(unsafe.Pointer(&info)))
		return int(info.trackPos)
	case 6: // SB_TOP
		return 0
	case 7: // SB_BOTTOM
		return max
	}
	return offset
}
