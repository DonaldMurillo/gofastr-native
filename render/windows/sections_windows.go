package windows

import (
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	lvsShareImageLists = 0x0040
	lvifGroupID        = 0x0100
	lvgfHeader         = 0x0001
	lvgfGroupID        = 0x0010
	lvmDeleteAllItems  = lvmFirst + 9
	lvmSetItem         = lvmFirst + 76 // LVM_SETITEMW
	lvmInsertItem      = lvmFirst + 77 // LVM_INSERTITEMW
	lvmInsertGroup     = lvmFirst + 145
	lvmEnableGroupView = lvmFirst + 157
	lvmRemoveAllGroups = lvmFirst + 160
	lvhtExGroupHeader  = 0x10000000
	wmLButtonDown      = 0x0201
	wmLButtonUp        = 0x0202
	wmLButtonDblClk    = 0x0203
	wmRButtonDown      = 0x0204
	wmRButtonUp        = 0x0205
	wmContextMenu      = 0x007b
)

// listGroup is the original LVGROUP prefix, enough for a named group.
type listGroup struct {
	Size, Mask  uint32
	Header      *uint16
	HeaderLimit int32
	Footer      *uint16
	FooterLimit int32
	ID          int32
	StateMask   uint32
	State       uint32
	Align       uint32
}

type listCustomDraw struct {
	customDraw
	TextColor, TextBackground uint32
	SubItem                   int32
	ItemType                  uint32
}

var (
	listScreenToClient = user32.NewProc("ScreenToClient")
	listClientToScreen = user32.NewProc("ClientToScreen")
)

func (w *window) newList(style uintptr) uintptr {
	list := w.create("SysListView32", style|wsTabStop|lvsReport|lvsSingleSel|lvsShowSelAlways|lvsNoColumnHeader|lvsShareImageLists, "")
	if list != 0 {
		send(list, 0x2005, 1, 0) // CCM_SETUNICODEFORMAT
		send(list, lvmSetExtendedStyle, lvsExFullRowSelect|lvsExDoubleBuffer, lvsExFullRowSelect|lvsExDoubleBuffer)
		column := listColumn{Mask: 0x2, Width: int32(w.px(300))} // LVCF_WIDTH
		sendPtr(list, lvmInsertColumn, 0, unsafe.Pointer(&column))
		setWindowSubclass.Call(list, subclassProc, 1, 0)
	}
	return list
}

func listRowText(row nativeframe.RowView) string {
	if row.Detail == "" {
		return row.Title
	}
	return row.Title + ", " + row.Detail
}

func listFocus(hwnd uintptr) int {
	return int(int32(send(hwnd, lvmGetNextItem, ^uintptr(0), lvisFocused)))
}

func setListFocus(hwnd uintptr, row int) {
	item := listItem{StateMask: lvisFocused, State: lvisFocused}
	sendPtr(hwnd, lvmSetItemState, uintptr(row), unsafe.Pointer(&item))
}

// Win32 group view needs a stored-item list. The ordinary list keeps its
// virtual control. The grouped control uses the same flat row indexes.
func (w *window) updateGroupedList(p *pane, old, list *nativeframe.ListView) {
	sameList := old != nil && old.Key == list.Key
	focus := listFocus(p.list)
	rebuild := !sameList || !slices.Equal(old.Rows, list.Rows) || !slices.Equal(old.Sections, list.Sections)
	if rebuild {
		key := ""
		if sameList && focus >= 0 && focus < len(old.Rows) {
			key = old.Rows[focus].ID
		}
		if !sameList {
			p.groupIDs, p.nextGroupID = nil, 0
		}
		w.fillGroups(p, list)
		p.hotRow = -1
		focus = slices.IndexFunc(list.Rows, func(row nativeframe.RowView) bool { return row.ID == key })
	}
	if list.Multiple {
		w.chooseRows(p, list.Chosen)
	} else {
		w.selectRow(p, list.Selected, false)
	}
	if focus < 0 {
		focus = list.Selected
	}
	if focus < 0 && len(list.Rows) > 0 {
		focus = 0
	}
	if focus >= 0 {
		setListFocus(p.list, focus)
		if rebuild && (!sameList || focused() == p.list) {
			send(p.list, lvmEnsureVisible, uintptr(focus), 0)
		}
	}
}

// The common control stops on a group header between rows. Pass the key
// through the native selection logic, then step over a header if needed.
func (w *window) sectionListKey(hwnd, key, lparam uintptr) (uintptr, bool) {
	const up, down = 0x26, 0x28
	var step uintptr
	switch key {
	case up, 0x21, 0x23: // Up, Page Up, End.
		step = up
	case down, 0x22, 0x24: // Down, Page Down, Home.
		step = down
	default:
		return 0, false
	}
	p := w.paneOfList(hwnd)
	if p == nil || p.groupedList != hwnd || p.view.List == nil || len(p.view.List.Rows) == 0 {
		return 0, false
	}
	before := listFocus(hwnd)
	result, _, _ := defSubclassProc.Call(hwnd, wmKeyDown, key, lparam)
	if p.list == hwnd && listFocus(hwnd) < 0 {
		defSubclassProc.Call(hwnd, wmKeyDown, step, lparam)
		if listFocus(hwnd) < 0 && before >= 0 && p.view.List != nil && before < len(p.view.List.Rows) {
			setListFocus(hwnd, before)
		}
	}
	return result, true
}

func (w *window) fillGroups(p *pane, list *nativeframe.ListView) {
	send(p.list, lvmEnableGroupView, 0, 0)
	send(p.list, lvmDeleteAllItems, 0, 0)
	send(p.list, lvmRemoveAllGroups, 0, 0)
	if len(list.Rows) == 0 {
		clear(p.groupIDs)
		return
	}
	// Inserting groups requires an existing item. Assign the first row's
	// group after both have been inserted.
	first := listItem{Mask: lvifText, Text: wide(listRowText(list.Rows[0]))}
	sendPtr(p.list, lvmInsertItem, 0, unsafe.Pointer(&first))
	ids := make(map[string]int32, len(list.Sections))
	for _, section := range list.Sections {
		id, found := p.groupIDs[section.ID]
		if !found {
			id = p.nextGroupID
			p.nextGroupID++
		}
		ids[section.ID] = id
		group := listGroup{Mask: lvgfHeader | lvgfGroupID, Header: wide(section.Header), ID: id}
		group.Size = uint32(unsafe.Sizeof(group))
		sendPtr(p.list, lvmInsertGroup, ^uintptr(0), unsafe.Pointer(&group))
		for i := section.Start; i < section.End; i++ {
			item := listItem{Mask: lvifGroupID, Index: int32(i), Group: id}
			if i == 0 {
				sendPtr(p.list, lvmSetItem, 0, unsafe.Pointer(&item))
			} else {
				item.Mask |= lvifText
				item.Text = wide(listRowText(list.Rows[i]))
				sendPtr(p.list, lvmInsertItem, 0, unsafe.Pointer(&item))
			}
		}
	}
	p.groupIDs = ids
	send(p.list, lvmEnableGroupView, 1, 0)
}

// sectionListMessage keeps a right click from changing the native list's
// selection before opening the clicked row's menu.
func (w *window) sectionListMessage(hwnd, msg, lparam uintptr) bool {
	switch msg {
	case wmContextMenu, wmRButtonDown, wmRButtonUp, wmLButtonDown, wmLButtonUp, wmLButtonDblClk:
	default:
		return false
	}
	p := w.paneOfList(hwnd)
	if p == nil || p.view.List == nil || p.list != p.groupedList {
		return false
	}
	if msg == wmRButtonDown {
		return true
	}
	at := point{X: int32(int16(lparam)), Y: int32(int16(lparam >> 16))}
	switch msg {
	case wmLButtonDown, wmLButtonDblClk:
		hit := hitTest{Point: at}
		sendPtr(hwnd, lvmHitTest, ^uintptr(0), unsafe.Pointer(&hit))
		p.headerPress = hit.Flags&lvhtExGroupHeader != 0
		return p.headerPress
	case wmLButtonUp:
		handled := p.headerPress
		p.headerPress = false
		return handled
	}
	keyboard := msg == wmContextMenu && at.X == -1 && at.Y == -1
	if msg == wmRButtonUp {
		listClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&at)))
	}
	w.listContextMenu(p, at, keyboard)
	return true
}

// listContextMenu opens actions on the pointed-at or keyboard-focused row.
// A group header has no row index to act on.
func (w *window) listContextMenu(p *pane, at point, keyboard bool) {
	hwnd := p.list
	list := p.view.List
	var row int
	if keyboard {
		row = listFocus(hwnd)
		if row >= 0 {
			area := rect{}
			sendPtr(hwnd, lvmGetItemRect, uintptr(row), unsafe.Pointer(&area))
			at = point{X: area.Left, Y: area.Bottom}
			listClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&at)))
		}
	} else {
		local := at
		listScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&local)))
		hit := hitTest{Point: local}
		row = int(int32(sendPtr(hwnd, lvmHitTest, 0, unsafe.Pointer(&hit))))
	}
	if row < 0 || row >= len(list.Rows) {
		return
	}
	rowID := list.Rows[row].ID
	actions := list.RowActions[rowID]
	if len(actions) == 0 {
		return
	}
	choice := w.chooseRowAction(actions, at)
	if choice >= 0 && choice < len(actions) && p.shown && p.view.List != nil && p.view.List.Key == list.Key {
		w.act().RowAction(p.view.Level, rowID, actions[choice].ID)
	}
}

func (w *window) chooseRowAction(actions []nativeui.RowAction, at point) int {
	if w.rowMenu != nil {
		return w.rowMenu(actions)
	}
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return -1
	}
	defer destroyMenu.Call(menu)
	for i, action := range actions {
		label := wide(strings.ReplaceAll(action.Label, "&", "&&"))
		appendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(label)))
		runtime.KeepAlive(label)
	}
	choice, _, _ := trackPopupMenu.Call(menu, 0x0100|0x0002, uintptr(at.X), uintptr(at.Y), 0, w.hwnd, 0) // RETURNCMD|RIGHTBUTTON
	return int(choice) - 1
}
