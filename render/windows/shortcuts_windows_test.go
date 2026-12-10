package windows

import "testing"

func TestWindowScreenShortcuts(t *testing.T) {
	f, w, list := setup(t)
	w.controller.OpenRow(0, 1)
	pump(t, w)
	body := control(t, w.panes[1], "body")
	if w.pressShortcut(w.nav, 'S', false) || w.pressShortcut(body, 'S', true) {
		t.Fatal("a shortcut ran outside its pane or with extra Shift")
	}
	if !w.pressShortcut(list, 'S', false) {
		t.Fatal("the master pane's More action did not run")
	}
	if w.pressShortcut(body, 'S', false) {
		t.Fatal("a second action started while the first one was pending")
	}
	pump(t, w)
	if len(f.Saved) != 0 {
		t.Fatal("focus in the master pane saved the detail")
	}
	setText(body, "latest draft")
	if w.translate(&message{Window: body, Message: wmKeyDown, WParam: 'S', LParam: 1 << 30}) {
		t.Fatal("the window handled an auto-repeat")
	}
	if !w.pressShortcut(body, 'S', false) {
		t.Fatal("the detail pane's primary action did not run")
	}
	pump(t, w)
	if len(f.Saved) != 1 || f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("saved values = %v", f.Saved)
	}

	w.controller.OpenTab(2)
	pump(t, w)
	search := w.panes[0].search
	if !w.pressShortcut(search, 'S', true) {
		t.Fatal("Ctrl+Shift+S did not open the sheet")
	}
	pump(t, w)
	sheet := w.sheet
	if sheet == nil {
		t.Fatal("no sheet window")
	}
	if w.pressShortcut(search, 'S', false) || sheet.pressShortcut(search, 'S', false) {
		t.Fatal("input from the covered owner ran an action")
	}
	name := control(t, sheet.panes[0], "name")
	setText(name, "Errands")
	if !sheet.pressShortcut(name, 'S', false) {
		t.Fatal("the sheet's primary action did not run")
	}
	pump(t, w)
	if w.sheet != nil || f.Applied["name"] != "Errands" || f.Counted != "" {
		t.Fatalf("sheet open = %t, submitted = %v, owner counted = %q", w.sheet != nil, f.Applied, f.Counted)
	}
}
