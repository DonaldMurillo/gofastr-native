package windows

import (
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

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
	if !p.view.List.Reorder || !shown(p.moveUp.hwnd) || !shown(p.moveDown.hwnd) ||
		windowText(p.moveUp.hwnd) != "Move up" || windowText(p.moveDown.hwnd) != "Move down" ||
		isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd) {
		t.Fatal("expected named, disabled move buttons before a row is selected")
	}
	enter := func(hwnd uintptr) {
		t.Helper()
		msg := message{Window: hwnd, Message: wmKeyDown, WParam: 0x0d}
		if !w.translate(&msg) {
			t.Fatal("Enter was not handled")
		}
		pump(t, w)
	}
	selectListRow(p.list, 1)
	pump(t, w)
	if w.controller.Depth() != 2 || !isWindowEnabled(p.moveUp.hwnd) {
		t.Fatal("selection should enable the move without opening the detail")
	}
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
		t.Fatalf("moved row %s, focused row %d, list focus %v, selection %v",
			list.Rows[0].ID, focusedRow, focused() == p.list, selectedRows(p.list))
	}
	if control(t, detail, "note") != note || windowText(note) != "Keep these notes" {
		t.Fatal("the detail was rebuilt or lost its draft")
	}
	enter(p.moveDown.hwnd)
	if p.view.List.Rows[1].ID != "pack" || !slices.Equal(selectedRows(p.list), []int{1}) || windowText(note) != "Keep these notes" {
		t.Fatal("move down lost the selected row or its draft")
	}
	selectListRow(p.list, 3)
	pump(t, w)
	if isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd) || windowText(note) != "Keep these notes" {
		t.Fatal("selecting the disabled row enabled a move or changed the detail")
	}
	selectListRow(p.list, -1)
	pump(t, w)
	if p.view.List.Selected != -1 || isWindowEnabled(p.moveUp.hwnd) || isWindowEnabled(p.moveDown.hwnd) {
		t.Fatal("clearing selection left a pending move")
	}
}
