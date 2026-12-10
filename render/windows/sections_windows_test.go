package windows

import (
	"slices"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestWindowSectionedList(t *testing.T) {
	w := openTestWindow(t, App{Name: "Gallery", ID: "dev.example.gallery",
		Start: gallerynative.Start, Stop: gallerynative.Stop, Command: gallerynative.Command,
		Root: func() string { return "/lists/sections" }})
	t.Cleanup(func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	p := w.panes[0]
	list := p.list
	if list != p.groupedList || send(list, lvmGetItemCount, 0, 0) != 3 {
		t.Fatal("sectioned list did not fill its native group control")
	}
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

	// Down goes from the final row of the first group to the first row
	// of the second group. Send messages only to the hidden control.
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
		{0x28, 2}, // Down crosses the first section boundary.
		{0x26, 1}, // Up crosses back.
		{0x24, 0}, // Home reaches the first row.
		{0x23, 2}, // End reaches the last row.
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
	if groupAt(0, "Done") != done || groupAt(1, "To do") != todo {
		t.Fatal("the reorder reassigned native group IDs")
	}
	if got := selectedRows(list); !slices.Equal(got, []int{2}) || focus() != 2 || !slices.Equal(pickedAt(w, 0), []string{"agenda"}) {
		t.Fatalf("after reorder: rows %v, focus %d, picks %v", got, focus(), pickedAt(w, 0))
	}

	menus := 0
	w.rowMenu = func(actions []nativeui.RowAction) int {
		menus++
		if len(actions) != 1 || actions[0].ID != "done" {
			t.Fatalf("row menu = %+v", actions)
		}
		return 0
	}
	keyAt := func(area rect) uintptr {
		return uintptr(uint16(area.Left+4)) | uintptr(uint16((area.Top+area.Bottom)/2))<<16
	}
	const lvmGetGroupRect = lvmFirst + 98
	header := rect{Top: 1} // LVGGR_HEADER
	if sendPtr(list, lvmGetGroupRect, uintptr(todo), unsafe.Pointer(&header)) == 0 {
		t.Fatal("the To do header has no bounds")
	}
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
	if menus != 1 || !slices.Equal(pickedAt(w, 0), []string{"agenda"}) || focus() != 2 ||
		p.view.List.Rows[1].ID != "budget" || p.view.List.Sections[0].End != 2 {
		t.Fatalf("after Mark done: menus %d, picks %v, focus %d, list %+v", menus, pickedAt(w, 0), focus(), p.view.List)
	}
}
