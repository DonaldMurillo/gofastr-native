package windows

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
)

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
	if p.tableHeaders[2].button != nil {
		t.Fatal("plain column is a sort button")
	}
	setFocus.Call(p.table)
	selectListRow(p.table, 0)
	pump(t, w)
	if !w.translate(&message{Window: p.table, Message: wmKeyDown, WParam: 0x0d}) {
		t.Fatal("Enter did not activate the focused row")
	}
	pump(t, w)
	editor := control(t, w.panes[1], "note")
	setFocus.Call(editor)
	typeText(editor, "Unsaved note")
	pump(t, w)
	setFocus.Call(count)
	if !w.translate(&message{Window: count, Message: wmKeyDown, WParam: 0x0d}) {
		t.Fatal("Enter did not activate the sort header")
	}
	pump(t, w)
	if p.view.Table.Rows[0].ID != "labels" || p.view.Table.Selected != 2 ||
		tableRowIndex(p.table, lvisSelected) != 2 || tableRowIndex(p.table, lvisFocused) != 2 ||
		focused() != count || windowText(count) != "↑ Count" {
		t.Fatalf("sort failed to carry focus or selection: %+v, focused HWND %v", p.view.Table, focused())
	}
	setFocus.Call(editor)
	w.controller.Action(p.view.Level, "refresh")
	pump(t, w)
	if p.view.Table.Rows[1].Cells[1] != "5" || p.view.Table.Selected != 2 || focused() != editor ||
		control(t, w.panes[1], "note") != editor || windowText(editor) != "Unsaved note" {
		t.Fatalf("refresh lost editor or selection: %+v, text %q", p.view.Table, windowText(editor))
	}
}
