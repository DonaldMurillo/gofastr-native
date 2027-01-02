package windows

import (
	"fmt"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func waitFor(t *testing.T, w *window, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		mustErrIf(t, time.Now().After(deadline), "timed out")
		time.Sleep(20 * time.Millisecond)
		pump(t, w)
	}
}

func selectedRows(list uintptr) []int {
	var rows []int
	for row := -1; ; {
		row = int(int32(send(list, lvmGetNextItem, uintptr(row), lvisSelected)))
		if row < 0 {
			return rows
		}
		rows = append(rows, row)
	}
}

func click(w *window, hwnd uintptr, b *button) { send(hwnd, wmCommand, uintptr(b.id), b.hwnd) }

func TestWindowListQueries(t *testing.T) {
	f, w, list := setup(t)
	p0 := w.panes[0]
	w.controller.OpenTab(2)
	pump(t, w)
	if !shown(p0.search) || !shown(p0.filter.hwnd) || !shown(p0.loadMore.hwnd) || windowText(p0.loadMore.hwnd) != "Load more" {
		t.Fatalf("query controls: search %v, filter %v, load more %v", shown(p0.search), shown(p0.filter.hwnd), shown(p0.loadMore.hwnd))
	}
	if count := send(list, lvmGetItemCount, 0, 0); count != 2 || p0.cue != "Search rows" {
		t.Fatalf("rows %d, cue %q", count, p0.cue)
	}
	opened := len(f.Queries)
	setFocus.Call(p0.search)
	typeText(p0.search, "Row 3")
	waitFor(t, w, func() bool { return len(f.Queries) > opened })
	if q := f.Queries[len(f.Queries)-1]; q["q"] != "Row 3" || q["page"] != "" || send(list, lvmGetItemCount, 0, 0) != 1 || shown(p0.loadMore.hwnd) {
		t.Fatalf("search: %v, rows %d", q, send(list, lvmGetItemCount, 0, 0))
	}
	if windowText(p0.search) != "Row 3" || focused() != p0.search {
		t.Errorf("the search box shows %q, keeps focus %v", windowText(p0.search), focused() == p0.search)
	}
	typeText(p0.search, "")
	waitFor(t, w, func() bool { return send(list, lvmGetItemCount, 0, 0) == 2 })
	click(w, w.hwnd, p0.loadMore)
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["page"] != "4" || send(list, lvmGetItemCount, 0, 0) != 4 {
		t.Fatalf("load more: %v, rows %d", q, send(list, lvmGetItemCount, 0, 0))
	}
	view := w.controller.Frame(true).Panes[0].List
	items := filterMenuItems(view)
	mustErrIf(t, len(items) != 1 || len(items[0]) != 2 || !items[0][0].checked || items[0][1].checked, "filter items %+v", items)
	key, value, ok := filterChoice(view, items[0][1].id)
	mustErrIf(t, !ok || key != "parity" || value != "even", "filter choice %q=%q %v", key, value, ok)
	if _, _, ok := filterChoice(view, 5*filterMenuStride+1); ok {
		t.Error("an unknown menu item chose a filter")
	}
	toggle := &nativeframe.ListView{Filters: []nativeframe.FieldView{{Key: "open", Kind: "toggle", Value: "true"}}}
	if key, value, _ := filterChoice(toggle, filterMenuItems(toggle)[0][0].id); key != "open" || value != "false" {
		t.Errorf("toggle choice %q=%q", key, value)
	}
	w.controller.Query(0, key, value)
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["parity"] != "even" || q["page"] != "" {
		t.Fatalf("filter: %v", q)
	}
	setFocus.Call(p0.search)
	typeText(p0.search, "Row 6")
	w.controller.Query(0, "parity", "")
	pump(t, w)
	if q := f.Queries[len(f.Queries)-1]; q["parity"] != "" || windowText(p0.search) != "Row 6" {
		t.Fatalf("reply over newer typing: %v, box %q", q, windowText(p0.search))
	}
	waitFor(t, w, func() bool { return f.Queries[len(f.Queries)-1]["q"] == "Row 6" })
}

func TestWindowMultipleSelection(t *testing.T) {
	f, w, list := setup(t)
	w.controller.OpenTab(2)
	pump(t, w)
	click(w, w.hwnd, w.panes[0].loadMore)
	pump(t, w)
	selectListRow(list, 0)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("one row: depth %d", w.controller.Depth())
	}
	selectListRow(list, 1)
	pump(t, w)
	if got := pickedAt(w, 0); !slices.Equal(got, []string{"r1", "r2"}) || w.controller.Depth() != 1 || windowText(w.placeholder) != "2 items selected" {
		t.Fatalf("two rows: picked %v, depth %d, placeholder %q", got, w.controller.Depth(), windowText(w.placeholder))
	}
	selectListRow(list, 2)
	pump(t, w)
	if got := selectedRows(list); !slices.Equal(got, []int{0, 1}) || windowText(w.status) != "You can select up to 2 items." {
		t.Fatalf("over the maximum: rows %v, status %q", got, windowText(w.status))
	}
	w.controller.Action(0, "count")
	pump(t, w)
	mustErrIf(t, f.Counted != `["r1","r2"]`, "count received %q", f.Counted)
	selectListRow(list, -1)
	pump(t, w)
	resizeEP(w, 560, 600)
	pump(t, w)
	selectListRow(list, 0)
	listNotify(w, list, nmClick, 0)
	pump(t, w)
	if w.controller.Depth() != 1 || !slices.Equal(pickedAt(w, 0), []string{"r1"}) {
		t.Fatalf("narrow click: depth %d, picked %v", w.controller.Depth(), pickedAt(w, 0))
	}
	listNotify(w, list, lvnItemActivate, 0)
	pump(t, w)
	if w.controller.Depth() != 2 {
		t.Fatalf("narrow activate: depth %d", w.controller.Depth())
	}
}

func TestWindowSheet(t *testing.T) {
	f, w, _ := setup(t)
	var asked int
	answer := ""
	w.ask = func(nativeframe.LeavePrompt) string { asked++; return answer }
	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "sheet")
	pump(t, w)
	s := w.sheet
	mustErrIf(t, s == nil || !shown(s.hwnd) || s.owner != w, "no sheet window")
	if enabled, _, _ := isWindowEnabledProc.Call(w.hwnd); enabled != 0 {
		t.Error("the window stays enabled under the sheet")
	}
	if s.sheetLabels() != "Next|Rows|Save as row 2|Create|Cancel" || s.sheetDefault == nil || s.sheetDefault.label != "Create" || windowText(s.hwnd) != "New list" {
		t.Fatalf("buttons %q, caption %q", s.sheetLabels(), windowText(s.hwnd))
	}
	click(w, s.hwnd, s.sheetButtons[0])
	pump(t, w)
	if s.sheetLabels() != "Back|Back to the form|Close all|Close" || s.sheetDefault == nil || s.sheetDefault.label != "Close" {
		t.Fatalf("second screen: %q", s.sheetLabels())
	}
	click(w, s.hwnd, s.sheetButtons[0])
	pump(t, w)
	if s.sheetLabels() != "Next|Rows|Save as row 2|Create|Cancel" {
		t.Fatalf("back: %q", s.sheetLabels())
	}
	typeText(control(t, s.panes[0], "name"), "Errands")
	pump(t, w)
	send(s.hwnd, wmCommand, 2, 0)
	pump(t, w)
	mustErrIf(t, asked != 1 || w.sheet != s || windowText(control(t, s.panes[0], "name")) != "Errands", "escape: asked %d", asked)
	click(w, s.hwnd, s.sheetDefault)
	pump(t, w)
	if w.sheet != nil || f.Applied["name"] != "Errands" {
		t.Fatalf("create: sheet %v, applied %v", w.sheet != nil, f.Applied)
	}
	if enabled, _, _ := isWindowEnabledProc.Call(w.hwnd); enabled == 0 {
		t.Error("the window stays disabled")
	}
	w.controller.Action(0, "sheet")
	pump(t, w)
	send(w.sheet.hwnd, wmClose, 0, 0)
	pump(t, w)
	mustErrIf(t, w.sheet != nil || asked != 1 || active != w, "close: sheet %v, asked %d", w.sheet != nil, asked)
}

func TestWindowPresentation(t *testing.T) {
	f, w, _ := setup(t)
	var shown []nativeframe.PresentView
	w.present = func(view nativeframe.PresentView) (string, []string) {
		shown = append(shown, view)
		if view.Multiple {
			return "ok", []string{"red"}
		}
		return "delete", nil
	}
	w.controller.OpenTab(2)
	pump(t, w)
	w.controller.Action(0, "ask")
	pump(t, w)
	w.controller.Action(0, "pick")
	pump(t, w)
	if len(shown) != 2 || len(f.Answers) != 2 || f.Answers[0].Choice != "delete" || !slices.Equal(f.Answers[1].Selected, []string{"red"}) {
		t.Fatalf("shown %d, answers %+v", len(shown), f.Answers)
	}
	mustErrLogIf(t, shown[0].Default >= 0 && shown[0].Buttons[shown[0].Default].Destructive, "the destructive choice is the default")
	if windowText(w.status) != "Colors chosen" {
		t.Errorf("status %q", windowText(w.status))
	}
}

func pickedAt(w *window, level int) []string {
	state, _ := w.controller.State(level)
	return state.Picked
}

func TestWindowSectionedList(t *testing.T) {
	w := openTestWindow(t, App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Command: gallerynative.Command,
		Root: func() string { return "/lists/sections" }})
	t.Cleanup(func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	p := w.panes[0]
	list := p.list
	mustErrIf(t, list != p.groupedList || send(list, lvmGetItemCount, 0, 0) != 3, "sectioned list did not fill its native group control")
	groupAt := func(index int, want string) int32 {
		t.Helper()
		var label [128]uint16
		group := listGroup{Mask: lvgfHeader | lvgfGroupID, Header: &label[0], HeaderLimit: int32(len(label))}
		group.Size = uint32(unsafe.Sizeof(group))
		const lvmGetGroupInfoByIndex = lvmFirst + 153
		if sendPtr(list, lvmGetGroupInfoByIndex, uintptr(index), unsafe.Pointer(&group)) == 0 || windows.UTF16ToString(label[:]) != want {
			t.Fatalf("group %d label = %q, want %q", index, windows.UTF16ToString(label[:]), want)
		}
		return group.ID
	}
	todo, done := groupAt(0, "To do"), groupAt(1, "Done")
	focus := func() int { return int(int32(send(list, lvmGetNextItem, ^uintptr(0), lvisFocused))) }
	setFocus.Call(list)
	focusRow(list, 1)
	if got := focus(); got != 1 {
		t.Fatalf("could not focus row 1: %d", got)
	}
	for _, step := range []struct {
		key uintptr
		row int
	}{
		{0x28, 2},
		{0x26, 1},
		{0x24, 0},
		{0x23, 2},
	} {
		send(list, wmKeyDown, step.key, 0)
		pump(t, w)
		if got := focus(); got != step.row {
			t.Fatalf("key 0x%x focused row %d, want %d", step.key, got, step.row)
		}
	}
	selectListRow(list, -1)
	selectListRow(list, 1)
	pump(t, w)
	w.controller.Action(0, "reverse")
	pump(t, w)
	mustErrIf(t, groupAt(0, "Done") != done || groupAt(1, "To do") != todo, "the reorder reassigned native group IDs")
	if got := selectedRows(list); !slices.Equal(got, []int{2}) || focus() != 2 || !slices.Equal(pickedAt(w, 0), []string{"agenda"}) {
		t.Fatalf("after reorder: rows %v, focus %d, picks %v", got, focus(), pickedAt(w, 0))
	}
	menus := 0
	w.rowMenu = func(actions []nativeui.RowAction) int {
		menus++
		mustErrIf(t, len(actions) != 1 || actions[0].ID != "done", "row menu = %+v", actions)
		return 0
	}
	keyAt := func(area rect) uintptr {
		return uintptr(uint16(area.Left+4)) | uintptr(uint16((area.Top+area.Bottom)/2))<<16
	}
	const lvmGetGroupRect = lvmFirst + 98
	header := rect{Top: 1}
	mustErrIf(t, sendPtr(list, lvmGetGroupRect, uintptr(todo), unsafe.Pointer(&header)) == 0, "the To do header has no bounds")
	send(list, wmLButtonDown, 0, keyAt(header))
	send(list, wmLButtonUp, 0, keyAt(header))
	send(list, wmRButtonUp, 0, keyAt(header))
	pump(t, w)
	if menus != 0 || !slices.Equal(pickedAt(w, 0), []string{"agenda"}) || focus() != 2 {
		at := keyAt(header)
		hit := hitTest{Point: point{X: int32(int16(at)), Y: int32(int16(at >> 16))}}
		row := int(int32(sendPtr(list, lvmHitTest, ^uintptr(0), unsafe.Pointer(&hit))))
		t.Fatalf("header %+v hit row %d with flags %#x: menus %d, picks %v, focus %d", header, row, hit.Flags, menus, pickedAt(w, 0), focus())
	}
	var budget rect
	sendPtr(list, lvmGetItemRect, 1, unsafe.Pointer(&budget))
	send(list, wmRButtonDown, 0, keyAt(budget))
	send(list, wmRButtonUp, 0, keyAt(budget))
	pump(t, w)
	if menus != 1 || !slices.Equal(pickedAt(w, 0), []string{"agenda"}) || focus() != 2 || p.view.List.Rows[1].ID != "budget" || p.view.List.Sections[0].End != 2 {
		t.Fatalf("after Mark done: menus %d, picks %v, focus %d, list %+v", menus, pickedAt(w, 0), focus(), p.view.List)
	}
}

func TestWindowListReorderKeyboardKeepsFocusAndDraft(t *testing.T) {
	w := openTestWindow(t, App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start,
		Stop: gallerynative.Stop, Root: gallerynative.Root, Command: gallerynative.Command})
	defer w.controller.Shutdown()
	w.controller.OpenTab(1)
	pump(t, w)
	p := w.panes[0]
	w.controller.OpenRow(p.view.Level, slices.IndexFunc(p.view.List.Rows, func(row nativeframe.RowView) bool { return row.ID == "reorder" }))
	pump(t, w)
	resizeEP(w, 1120, 740)
	pump(t, w)
	mustErrIf(t, !p.view.List.Reorder || !shown(p.moveUp.hwnd) || !shown(p.moveDown.hwnd) || windowText(p.moveUp.hwnd) != "Move up" || windowText(p.moveDown.hwnd) != "Move down" ||
		isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd),
		"expected named, disabled move buttons before a row is selected")
	enter := func(hwnd uintptr) {
		t.Helper()
		msg := message{Window: hwnd, Message: wmKeyDown, WParam: 0x0d}
		mustErrIf(t, !w.translate(&msg), "Enter was not handled")
		pump(t, w)
	}
	selectListRow(p.list, 1)
	pump(t, w)
	mustErrIf(t, w.controller.Depth() != 2 || !isWindowEnabled(p.moveUp.hwnd), "selection should enable the move without opening the detail")
	enter(p.list)
	detail := w.panes[1]
	note := control(t, detail, "note")
	typeText(note, "Keep these notes")
	setFocus.Call(p.moveUp.hwnd)
	enter(p.moveUp.hwnd)
	list := p.view.List
	focusedRow := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisFocused)))
	if list.Rows[0].ID != "pack" || focusedRow != 0 || focused() != p.list || !slices.Equal(selectedRows(p.list), []int{0}) ||
		isWindowEnabled(p.moveUp.hwnd) || !isWindowEnabled(p.moveDown.hwnd) {
		t.Fatalf("moved row %s, focused row %d, list focus %v, selection %v", list.Rows[0].ID, focusedRow, focused() == p.list, selectedRows(p.list))
	}
	mustErrIf(t, control(t, detail, "note") != note || windowText(note) != "Keep these notes", "the detail was rebuilt or lost its draft")
	enter(p.moveDown.hwnd)
	mustErrIf(t, p.view.List.Rows[1].ID != "pack" || !slices.Equal(selectedRows(p.list), []int{1}) || windowText(note) != "Keep these notes",
		"move down lost the selected row or its draft")
	selectListRow(p.list, 3)
	pump(t, w)
	mustErrIf(t, isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd) || windowText(note) != "Keep these notes",
		"selecting the disabled row enabled a move or changed the detail")
	selectListRow(p.list, -1)
	pump(t, w)
	mustErrIf(t, p.view.List.Selected != -1 || isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd), "clearing selection left a pending move")
}

func TestWindowSharedTableSortAndRefreshKeepFocusSelectionAndEditor(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	w := openTestWindow(t, app)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	for i, row := range w.panes[0].view.List.Rows {
		if row.Title == "Sortable table" {
			w.controller.OpenRow(0, i)
			break
		}
	}
	pump(t, w)
	p := w.panes[0]
	if p.view.Table == nil || !shown(p.table) || shown(p.list) || send(p.table, lvmGetItemCount, 0, 0) != 3 {
		t.Fatalf("shared table was not drawn: %+v", p.view)
	}
	count := p.tableHeaders[1].hwnd
	mustErrIf(t, p.tableHeaders[2].button != nil, "plain column is a sort button")
	for typed, want := range map[string]int{"T": 2, "lab": 1, "b": 0, "x": -1} {
		find := findInfo{Flags: 0x2 | 0x8 | 0x20, Text: wide(typed)}               // LVFI_STRING | LVFI_PARTIAL | LVFI_WRAP
		got := int(int32(sendPtr(p.table, lvmFirst+83, 0, unsafe.Pointer(&find)))) // LVM_FINDITEMW
		mustErrIf(t, got != want, "typing %q finds row %d, want %d", typed, got, want)
	}
	setFocus.Call(p.table)
	selectListRow(p.table, 0)
	pump(t, w)
	mustErrIf(t, !w.translate(&message{Window: p.table, Message: wmKeyDown, WParam: 0x0d}), "Enter did not activate the focused row")
	pump(t, w)
	editor := control(t, w.panes[1], "note")
	setFocus.Call(editor)
	typeText(editor, "Unsaved note")
	pump(t, w)
	setFocus.Call(count)
	mustErrIf(t, !w.translate(&message{Window: count, Message: wmKeyDown, WParam: 0x0d}), "Enter did not activate the sort header")
	pump(t, w)
	if p.view.Table.Rows[0].ID != "labels" || p.view.Table.Selected != 2 || tableRowIndex(p.table, lvisSelected) != 2 || tableRowIndex(p.table, lvisFocused) != 2 ||
		focused() != count || windowText(count) != "↑ Count" {
		t.Fatalf("sort failed to carry focus or selection: %+v, focused HWND %v", p.view.Table, focused())
	}
	setFocus.Call(editor)
	w.controller.Action(p.view.Level, "refresh")
	pump(t, w)
	if p.view.Table.Rows[1].Cells[1] != "5" || p.view.Table.Selected != 2 || focused() != editor || control(t, w.panes[1], "note") != editor || windowText(editor) != "Unsaved note" {
		t.Fatalf("refresh lost editor or selection: %+v, text %q", p.view.Table, windowText(editor))
	}
}

func TestWindowGridFocusAndSelection(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/grid/pick"
	w := openTestWindow(t, appOf(f))
	showWindow.Call(w.hwnd, 4)
	p := w.panes[0]
	resizeEP(w, 780, 540)
	grid := p.grid
	if shown(p.list) || !shown(grid.hwnd) || len(grid.tiles) != 6 || grid.columns != 4 {
		t.Fatalf("grid did not replace the list: %d tiles, %d columns", len(grid.tiles), grid.columns)
	}
	alpha, locked, beta := grid.tiles[0], grid.tiles[1], grid.tiles[2]
	setFocus.Call(alpha.main)
	mediaKeyDown(t, w, alpha.main, 0x27, 0)
	if focused() != beta.main {
		t.Fatalf("right focused HWND %x, want Beta %x", focused(), beta.main)
	}
	send(beta.main, bmClick, 0, 0)
	pump(t, w)
	mustErrIf(t, !slices.Equal(pickedAt(w, 0), []string{"beta"}) || send(beta.main, bmGetCheck, 0, 0) != 1 || w.controller.Depth() != 1,
		"click did not select Beta or unexpectedly opened it")
	send(locked.main, bmClick, 0, 0)
	mustErrIf(t, !slices.Equal(pickedAt(w, 0), []string{"beta"}), "a disabled tile changed selection")
	setFocus.Call(beta.main)
	w.controller.Action(0, "reflow")
	pump(t, w)
	if grid.tiles[3] != beta || focused() != beta.main || grid.columns != 3 || send(beta.main, bmGetCheck, 0, 0) != 1 {
		t.Fatalf("reflow: tile %q, reused %t, focus %x (Beta %x), columns %d, checked %d",
			grid.tiles[3].row.ID, grid.tiles[3] == beta, focused(), beta.main, grid.columns, send(beta.main, bmGetCheck, 0, 0))
	}
	resizeEP(w, 480, 540)
	if grid.columns != 2 || focused() != beta.main {
		t.Fatalf("resize: %d columns, focus %x", grid.columns, focused())
	}
	w.controller.Action(0, "gridCount")
	pump(t, w)
	mustErrIf(t, f.Counted != `["beta"]`, "action received %q", f.Counted)
	mediaKeyDown(t, w, beta.main, 0x0d, 0)
	pump(t, w)
	mustErrIf(t, w.controller.Frame(false).Panes[0].Route != "/row/r1", "Enter did not open Beta's destination")
	w.controller.Back()
	pump(t, w)
	if got := w.panes[0].grid.controls[focused()]; got == nil || got.row.ID != "beta" || !got.checked {
		t.Fatalf("Back did not restore the focused, checked tile: %+v", got)
	}
}

func TestWindowGridUIA(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/grid/pick"
	w := openTestWindow(t, appOf(f))
	showWindow.Call(w.hwnd, 1)
	grid := w.panes[0].grid
	alpha, locked := grid.tiles[0], grid.tiles[1]
	const (
		checkbox    = 50002
		toggleID    = 10015
		toggleState = 4
		isEnabled   = 28
	)
	checkControlUIA(t, w, locked.main, func(el *uiaObject) error {
		if name, err := el.string(uiaName); err != nil || name != "Locked tile" {
			return fmt.Errorf("disabled tile name = %q, %v", name, err)
		}
		if enabled, err := el.number(isEnabled); err != nil || enabled != 0 {
			return fmt.Errorf("disabled tile enabled = %d, %v", enabled, err)
		}
		return nil
	})
	checkControlUIA(t, w, alpha.main, func(el *uiaObject) error {
		if err := el.check("Alpha & Sons, First tile", checkbox, 1); err != nil {
			return err
		}
		toggle, err := el.pattern(toggleID)
		if err != nil {
			return err
		}
		defer toggle.call(uiaRelease)
		return toggle.call(uiaInvoke)
	})
	pump(t, w)
	checkControlUIA(t, w, alpha.main, func(el *uiaObject) error {
		toggle, err := el.pattern(toggleID)
		if err != nil {
			return err
		}
		defer toggle.call(uiaRelease)
		if state, err := toggle.number(toggleState); err != nil || state != 1 {
			return fmt.Errorf("tile toggle state = %d, %v", state, err)
		}
		return nil
	})
	assertAndInvokeMediaUIA(t, w, alpha.open, "Open Alpha & Sons, First tile")
	pump(t, w)
	mustErrIf(t, w.controller.Frame(false).Panes[0].Route != "/row/r1", "UI Automation did not open the tile")
}
