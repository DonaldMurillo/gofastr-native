package windows

import (
	"runtime"
	"strings"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// A list's query controls: a search box and a Filter button above the
// list, and a Load More button below it. A list with multiple selection
// lets the person select several rows.

var (
	getWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	setWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	checkMenuRadio   = user32.NewProc("CheckMenuRadioItem")
)

const (
	gwlStyle          = ^uintptr(15) // GWL_STYLE, -16
	enChangeCode      = 0x0300
	lvnODStateChanged = -115
	mfChecked         = 0x0008
	mfDisabled        = 0x0002
	mfPopup           = 0x0010
	mfRadioCheck      = 0x0200
	filterMenuStride  = 1000
	lvifState         = 0x0008
)

// createListControls makes the search box and the Filter button. They
// come before the list in tab order, so it is created after them.
func (w *window) createListControls(p *pane) uintptr {
	p.search = w.createEx(wsExClientEdge, "EDIT", wsTabStop|esAutoHScroll, "")
	if p.search != 0 {
		send(p.search, 0x00d3, 0x3, uintptr(w.px(4))|uintptr(w.px(4))<<16) // EM_SETMARGINS
	}
	p.filter = w.newButton(kindFilter, GlyphFilter, "Filter", p.index, "")
	return p.search
}

// updateListControls shows the query controls a list has. While the
// search box has focus it is written only for another screen, so a
// query's reply never replaces newer typing.
func (w *window) updateListControls(p *pane, list *nativeframe.ListView) {
	search := list != nil && list.Search != nil
	visible(p.search, search)
	if search {
		if p.cue != list.Search.Placeholder {
			p.cue = list.Search.Placeholder
			sendPtr(p.search, emSetCueBanner, 1, unsafe.Pointer(wide(p.cue)))
			w.access.setName(p.search, p.cue)
		}
		if focused() != p.search || p.searchRoute != list.Search.Route {
			setIfChanged(p.search, list.Search.Value)
		}
		p.searchRoute = list.Search.Route
	}
	visible(p.filter.hwnd, list != nil && len(list.Filters) > 0)
	more := list != nil && list.More != ""
	if more {
		w.relabel(p.loadMore, list.More)
	}
	visible(p.loadMore.hwnd, more)
	enableWindow.Call(p.loadMore.hwnd, boolArg(more && !list.Loading))
	w.updateReorderControls(p, list)
	multiple := list != nil && list.Multiple
	style, _, _ := getWindowLongPtr.Call(p.list, gwlStyle)
	if single := style&lvsSingleSel != 0; single == multiple {
		style ^= lvsSingleSel
		setWindowLongPtr.Call(p.list, gwlStyle, style)
	}
}

func (w *window) updateReorderControls(p *pane, list *nativeframe.ListView) {
	show := list != nil && list.Reorder && len(list.Rows) > 0
	for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
		visible(b.hwnd, show)
	}
	if !show {
		return
	}
	title, open := "", false
	if list.Selected >= 0 {
		row := list.Rows[list.Selected]
		title, open = row.Title, row.Enabled
	}
	if title != p.moveTitle {
		p.moveTitle = title
		for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
			w.access.setDescription(b.hwnd, title)
		}
	}
	enableWindow.Call(p.openRow.hwnd, boolArg(open && !w.controller.Busy()))
	enableWindow.Call(p.moveUp.hwnd, boolArg(list.MoveUp != nil))
	enableWindow.Call(p.moveDown.hwnd, boolArg(list.MoveDown != nil))
}

func (w *window) reorderCommand(p *pane, kind int) {
	list := p.view.List
	if list == nil || !list.Reorder || list.Selected < 0 {
		return
	}
	if int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisSelected))) != list.Selected {
		return
	}
	controller := w.act()
	if kind == kindOpenRow {
		controller.OpenReorderRow(p.view.Level, p.view.Key, list.Rows[list.Selected].ID)
		return
	}
	target := list.MoveUp
	if kind == kindMoveDown {
		target = list.MoveDown
	}
	if target != nil && controller.MoveRow(*target) && hasVisibleStyle(p.list) {
		setFocus.Call(p.list)
	}
}

func (w *window) reorderSelectionChanged(p *pane) {
	if p.selecting || w.reconciling {
		return
	}
	key := p.view.Key
	p.selecting = true
	w.post(func() {
		p.selecting = false
		list := p.view.List
		if !p.shown || p.view.Key != key || list == nil || !list.Reorder {
			return
		}
		id := ""
		row := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisSelected)))
		if row >= 0 && row < len(list.Rows) {
			id = list.Rows[row].ID
		}
		if !w.act().PickReorderRow(p.view.Level, key, id) {
			w.Changed()
		}
	})
}

// layoutQuery places the search box and the Filter button at y and
// returns the y below them.
func (w *window) layoutQuery(p *pane, left, y, width int) int {
	list := p.view.List
	search, filters := list.Search != nil, len(list.Filters) > 0
	if !search && !filters {
		return y
	}
	height := w.px(buttonEP)
	right := left + width
	if filters {
		right -= height
		move(p.filter.hwnd, right, y, height, height)
		right -= w.px(tightEP)
	}
	if search {
		move(p.search, left, y, right-left, height)
	}
	return y + height + w.px(gapEP)
}

// listCommand handles typing in a search box.
func (w *window) listCommand(control uintptr, code uint16) bool {
	for _, p := range w.panes {
		if p == nil || control != p.search {
			continue
		}
		if code == enChangeCode && !w.reconciling && p.view.List != nil && p.view.List.Search != nil {
			w.controller.Search(p.view.Level, windowText(p.search))
		}
		return true
	}
	return false
}

// filterMenu lists a list's filters: a submenu of options for each
// select, a check item for each toggle. Item IDs encode the filter and
// the option.
func filterMenuItems(list *nativeframe.ListView) [][]filterItem {
	var menus [][]filterItem
	for i, filter := range list.Filters {
		var items []filterItem
		switch filter.Kind {
		case "toggle":
			items = append(items, filterItem{id: i*filterMenuStride + 1, label: filter.Label, checked: filter.Value == "true"})
		default:
			for j, option := range filter.Options {
				items = append(items, filterItem{id: i*filterMenuStride + j + 1, label: option.Label, checked: option.Value == filter.Value, disabled: option.Disabled})
			}
		}
		menus = append(menus, items)
	}
	return menus
}

type filterItem struct {
	id                int
	label             string
	checked, disabled bool
}

// filterChoice turns a chosen menu item into the filter key and value.
func filterChoice(list *nativeframe.ListView, id int) (key, value string, ok bool) {
	i, j := id/filterMenuStride, id%filterMenuStride-1
	if id <= 0 || i >= len(list.Filters) || j < 0 {
		return "", "", false
	}
	filter := list.Filters[i]
	if filter.Kind == "toggle" {
		if filter.Value == "true" {
			return filter.Key, "false", true
		}
		return filter.Key, "true", true
	}
	if j >= len(filter.Options) {
		return "", "", false
	}
	return filter.Key, filter.Options[j].Value, true
}

func (w *window) showFilter(p *pane, b *button) {
	list := p.view.List
	if list == nil {
		return
	}
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	var keep []*uint16
	label := func(s string) uintptr {
		text := wide(strings.ReplaceAll(s, "&", "&&"))
		keep = append(keep, text)
		return uintptr(unsafe.Pointer(text))
	}
	for i, items := range filterMenuItems(list) {
		filter := list.Filters[i]
		if filter.Kind == "toggle" {
			item := items[0]
			flags := uintptr(0)
			if item.checked {
				flags |= mfChecked
			}
			appendMenu.Call(menu, flags, uintptr(item.id), label(item.label))
			continue
		}
		sub, _, _ := createPopupMenu.Call()
		for _, item := range items {
			flags := uintptr(0)
			if item.disabled {
				flags |= mfDisabled
			}
			appendMenu.Call(sub, flags, uintptr(item.id), label(item.label))
			if item.checked {
				checkMenuRadio.Call(sub, uintptr(item.id), uintptr(item.id), uintptr(item.id), 0) // MF_BYCOMMAND
			}
		}
		name := filter.Label
		for _, item := range items {
			if item.checked {
				name = filter.Label + ": " + item.label
			}
		}
		appendMenu.Call(menu, mfPopup, sub, label(name))
	}
	at := screenRect(b.hwnd)
	choice, _, _ := trackPopupMenu.Call(menu, 0x0100|0x0008|0x0002, uintptr(at.Right), uintptr(at.Bottom), 0, w.hwnd, 0) // RETURNCMD|RIGHTALIGN|RIGHTBUTTON
	runtime.KeepAlive(keep)
	if key, value, ok := filterChoice(list, int(choice)); ok {
		w.act().Query(p.view.Level, key, value)
	}
}

// selectionChanged reads a multiple-selection list's selected rows once
// the list view has finished changing them; one click can send several
// notifications.
func (w *window) selectionChanged(p *pane) {
	if p.selecting || w.reconciling {
		return
	}
	p.selecting = true
	w.post(func() {
		p.selecting = false
		if !p.shown || p.view.List == nil || !p.view.List.Multiple {
			return
		}
		var rows []int
		for row := -1; ; {
			row = int(int32(send(p.list, lvmGetNextItem, uintptr(row), lvisSelected)))
			if row < 0 {
				break
			}
			rows = append(rows, row)
		}
		if !w.act().Select(p.view.Level, rows) {
			w.Changed() // put back the selection the controller kept
		}
	})
}

// chooseRows shows a multiple-selection list's chosen rows.
func (w *window) chooseRows(p *pane, chosen []int) {
	clear := listItem{StateMask: lvisSelected}
	sendPtr(p.list, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clear))
	for _, row := range chosen {
		set := listItem{State: lvisSelected, StateMask: lvisSelected}
		sendPtr(p.list, lvmSetItemState, uintptr(row), unsafe.Pointer(&set))
	}
}
