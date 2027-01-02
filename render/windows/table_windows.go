package windows

import (
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

const (
	lvmDeleteColumn = lvmFirst + 28
	lvmSetTextColor = lvmFirst + 36
	lvnItemChanging = -100
	lvnODFindItem   = -179
)

// findInfo is LVFINDINFOW: the text typed to find a row.
type findInfo struct {
	Flags     uint32
	Text      *uint16
	Param     uintptr
	Point     point
	Direction uint32
}

// findItem is NMLVFINDITEMW.
type findItem struct {
	Header notification
	Start  int32
	Info   findInfo
}

type tableHeader struct {
	id     string
	hwnd   uintptr
	button *button
}

func (w *window) updateTable(p *pane, old *nativeframe.TableView, reset bool) {
	table := p.view.Table
	visible(p.table, table != nil)
	if table == nil {
		// Keep the controls for the next table, including their column count.
		for _, header := range p.tableHeaders {
			visible(header.hwnd, false)
		}
		return
	}
	columnsChanged := old == nil || !slices.Equal(old.Columns, table.Columns)
	if columnsChanged {
		w.tableColumns(p, table)
	}
	for i, col := range table.Columns {
		header := p.tableHeaders[i]
		if header.button != nil {
			label, name := table.Header(col)
			if header.button.label != label || old == nil {
				w.relabel(header.button, label)
				w.access.setName(header.hwnd, name)
				notifyWinEvent.Call(0x800c, header.hwnd, 0xfffffffc, 0) // EVENT_OBJECT_NAMECHANGE, OBJID_CLIENT, CHILDID_SELF
			}
		}
		visible(header.hwnd, true)
	}
	w.access.setName(p.table, p.view.Heading)
	setIfChanged(p.empty, table.Empty)
	visible(p.empty, len(table.Rows) == 0)

	focusRow := tableRowIndex(p.table, lvisFocused)
	dataChanged := columnsChanged || !slices.EqualFunc(old.Rows, table.Rows, sameTableRow)
	if dataChanged {
		if !reset && old != nil && focusRow >= 0 && focusRow < len(old.Rows) {
			focusRow = table.Index(old.Rows[focusRow].ID)
		}
		flags := uintptr(0)
		if !reset {
			flags = 0x2 // LVSICF_NOSCROLL
		}
		send(p.table, lvmSetItemCount, uintptr(len(table.Rows)), flags)
		if len(table.Rows) > 0 {
			send(p.table, lvmRedrawItems, 0, uintptr(len(table.Rows)-1))
		}
	}
	if dataChanged || reset {
		if reset || focusRow < 0 || focusRow >= len(table.Rows) {
			focusRow = max(0, table.Selected)
		}
		clearFocus := listItem{StateMask: lvisFocused}
		sendPtr(p.table, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clearFocus))
		if focusRow < len(table.Rows) {
			item := listItem{State: lvisFocused, StateMask: lvisFocused}
			sendPtr(p.table, lvmSetItemState, uintptr(focusRow), unsafe.Pointer(&item))
			send(p.table, lvmEnsureVisible, uintptr(focusRow), 0)
		}
	}
	if tableRowIndex(p.table, lvisSelected) != table.Selected {
		clear := listItem{StateMask: lvisSelected}
		sendPtr(p.table, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clear))
		if table.Selected >= 0 {
			item := listItem{State: lvisSelected, StateMask: lvisSelected}
			sendPtr(p.table, lvmSetItemState, uintptr(table.Selected), unsafe.Pointer(&item))
		}
	}
}

func sameTableRow(a, b nativeui.TableRow) bool {
	return a.ID == b.ID && a.Disabled == b.Disabled && slices.Equal(a.Cells, b.Cells)
}

func (w *window) tableColumns(p *pane, table *nativeframe.TableView) {
	old := p.tableHeaders
	p.tableHeaders = nil
	for range old {
		send(p.table, lvmDeleteColumn, 0, 0)
	}
	after := p.list
	for i, col := range table.Columns {
		column := listColumn{Mask: 0x6, Text: wide(col.Label)} // LVCF_WIDTH | LVCF_TEXT
		sendPtr(p.table, lvmInsertColumn, uintptr(i), unsafe.Pointer(&column))
		runtime.KeepAlive(column.Text)
		header := tableHeader{id: col.ID}
		for j, existing := range old {
			if existing.id == col.ID && (existing.button != nil) == (col.Sort != "") {
				header, old[j] = existing, tableHeader{}
				break
			}
		}
		if header.hwnd == 0 {
			if col.Sort == "" {
				header.hwnd = w.create("STATIC", ssNoPrefix|ssEndEllipsis, col.Label)
			} else {
				header.button = w.newButton(kindTableSort, 0, "", p.index, col.ID)
				header.hwnd = header.button.hwnd
			}
		}
		if header.button == nil {
			setIfChanged(header.hwnd, col.Label)
		}
		setWindowPos.Call(header.hwnd, after, 0, 0, 0, 0, 0x1|0x2|0x10) // NOSIZE | NOMOVE | NOACTIVATE
		after = header.hwnd
		p.tableHeaders = append(p.tableHeaders, header)
	}
	for _, header := range old {
		if header.button != nil {
			w.access.clear(header.hwnd)
			w.removeButton(header.button)
		} else if header.hwnd != 0 {
			destroyWindow.Call(header.hwnd)
		}
	}
}

func (w *window) layoutTable(p *pane, left, y, width, bottom int) {
	height := w.px(buttonEP)
	body := y + height + w.px(tightEP)
	if len(p.view.Table.Rows) == 0 {
		line := w.lineHeight(w.fonts.body)
		move(p.empty, left, body, width, line)
		body += line
	}
	move(p.table, left, body, width, bottom-body)
	x, remaining := left, clientRect(p.table).width()
	for i, header := range p.tableHeaders {
		share := remaining / (len(p.tableHeaders) - i)
		move(header.hwnd, x, y, share, height)
		send(p.table, lvmSetColumnWidth, uintptr(i), uintptr(share))
		x, remaining = x+share, remaining-share
	}
}

func tableRowIndex(hwnd uintptr, state uint32) int {
	return int(int32(send(hwnd, lvmGetNextItem, ^uintptr(0), uintptr(state))))
}

func (w *window) paneOfTable(hwnd uintptr) *pane {
	for _, p := range w.panes {
		if p != nil && p.table == hwnd && p.shown && p.view.Table != nil {
			return p
		}
	}
	return nil
}

func tableDispInfo(p *pane, lparam uintptr) {
	item := &(*(**displayInfo)(unsafe.Pointer(&lparam))).Item
	rows := p.view.Table.Rows
	if item.Mask&lvifText == 0 || item.TextLimit <= 0 || item.Text == nil ||
		item.Index < 0 || int(item.Index) >= len(rows) {
		return
	}
	row := rows[item.Index]
	col := int(item.Column)
	text := ""
	if col >= 0 && col < len(row.Cells) {
		text = row.Cells[col]
	}
	if col == 0 && row.Disabled {
		text += " (unavailable)"
	}
	copyUTF16(item.Text, int(item.TextLimit), text)
}

// tableFind answers type-to-find: the list view holds no text of its own.
func tableFind(p *pane, lparam uintptr) uintptr {
	find := *(**findItem)(unsafe.Pointer(&lparam))
	rows := p.view.Table.Rows
	if find.Info.Flags&0x41 != 0 || find.Info.Text == nil { // LVFI_PARAM | LVFI_NEARESTXY
		return ^uintptr(0)
	}
	typed := strings.ToLower(windows.UTF16PtrToString(find.Info.Text))
	start := max(0, int(find.Start))
	for i := range rows {
		row := (start + i) % len(rows)
		if cells := rows[row].Cells; len(cells) > 0 && strings.HasPrefix(strings.ToLower(cells[0]), typed) {
			return uintptr(row)
		}
	}
	return ^uintptr(0)
}

func (w *window) tableSelectionNotify(p *pane, code int32, lparam uintptr) uintptr {
	change := *(**listChange)(unsafe.Pointer(&lparam))
	if change.Changed&lvifState == 0 || (change.NewState^change.OldState)&lvisSelected == 0 {
		return 0
	}
	row := int(change.Item)
	if code == lvnItemChanging && change.NewState&lvisSelected != 0 &&
		row >= 0 && row < len(p.view.Table.Rows) && p.view.Table.Rows[row].Disabled {
		return 1
	}
	if code != lvnItemChanged || p.tableSelecting {
		return 0
	}
	p.tableSelecting = true
	key := p.view.Key
	w.post(func() {
		p.tableSelecting = false
		if !p.shown || p.view.Key != key || p.view.Table == nil {
			return
		}
		id := ""
		if i := tableRowIndex(p.table, lvisSelected); i >= 0 && i < len(p.view.Table.Rows) {
			id = p.view.Table.Rows[i].ID
		}
		if !w.act().SelectTableRow(p.view.Level, key, id) {
			w.Changed()
		}
	})
	return 0
}

func (w *window) tableNotify(p *pane, code int32, lparam uintptr) uintptr {
	if code == lvnGetDispInfo {
		tableDispInfo(p, lparam)
		return 0
	}
	if code == lvnODFindItem {
		return tableFind(p, lparam)
	}
	if w.reconciling {
		return 0
	}
	switch code {
	case lvnItemChanging, lvnItemChanged:
		return w.tableSelectionNotify(p, code, lparam)
	case lvnItemActivate:
		activate := *(**itemActivate)(unsafe.Pointer(&lparam))
		w.openTableRow(p, int(activate.Item))
	}
	return 0
}

func (w *window) openTableRow(p *pane, row int) {
	if row >= 0 && row < len(p.view.Table.Rows) {
		w.act().OpenTableRow(p.view.Level, p.view.Key, p.view.Table.Rows[row].ID)
	}
}
