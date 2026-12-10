package desktop

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreenShortcutsUseTheFocusedPane(t *testing.T) {
	h := openScreens(t)
	c := h.w.controller
	c.OpenRow(0, 1)
	c.Edit(1, "body", "latest draft")
	frame := c.Frame(true)
	if len(frame.Panes) != 2 {
		t.Fatal("expected master and detail panes")
	}
	if h.w.pressScreenShortcut(frame, "tabs", "", 'S', false) || h.w.pressScreenShortcut(frame, "pane1-field-body", "alert", 'S', false) {
		t.Fatal("a shortcut ran without pane focus or behind an alert")
	}
	if !h.w.pressScreenShortcut(frame, "pane0-rows", "", 'S', false) || len(h.f.Saved) != 0 {
		t.Fatalf("list shortcut saved a detail editor: %v", h.f.Saved)
	}
	if !h.w.pressScreenShortcut(c.Frame(true), "pane1-field-body", "", 'S', false) || len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("detail shortcut did not save the focused editor: %v", h.f.Saved)
	}
}

func TestScreenShortcutsRequireTheSheetDialog(t *testing.T) {
	h := openScreens(t)
	c := h.w.controller
	c.OpenTab(2)
	frame := c.Frame(true)
	// A presented snapshot must block its background pane even if the
	// controller has already moved on from the sheet.
	frame.Sheet = &nativeframe.SheetView{}
	if h.w.pressScreenShortcut(frame, "pane0-search", "", 'S', false) || h.f.Counted != "" {
		t.Fatal("a pending sheet passed the shortcut to its background pane")
	}
	if !h.w.pressScreenShortcut(c.Frame(true), "pane0-search", "", 'S', true) || c.Frame(true).Sheet == nil {
		t.Fatal("Ctrl+Shift+S did not open the sheet")
	}
	c.Edit(c.Frame(true).Sheet.Pane.Level, "name", "Errands")
	if !h.w.pressScreenShortcut(c.Frame(true), "", "sheet", 'S', false) || h.f.Applied["name"] != "Errands" || h.f.Counted != "" {
		t.Fatalf("sheet shortcut did not reach its own action: applied %v, counted %q", h.f.Applied, h.f.Counted)
	}
}
