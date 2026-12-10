package desktop

import (
	"context"
	"image"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUScreenShortcuts(t *testing.T) {
	h := openScreens(t)
	h.w.controller.OpenRow(0, 1)
	w, err := newGPUWindow(context.Background(), h.w.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	w.scene.request("tabs")
	if w.dispatchScreenShortcut('S', false) {
		t.Fatal("a shortcut ran with focus on the tabs outside both panes")
	}
	w.scene.request("pane0-rows")
	if !w.dispatchScreenShortcut('S', false) || len(h.f.Saved) != 0 {
		t.Fatalf("the master pane did not own the chord, saved %v", h.f.Saved)
	}
	w.scene.request("pane1-field-body")
	body, _ := w.scene.find("pane1-field-body")
	body.state.edit.selectAll()
	w.commitInput(body.node.key, "latest draft", false, "", "")
	w.text.preedit = "preedit"
	if w.dispatchScreenShortcut('S', false) {
		t.Fatal("a shortcut ran during IME composition")
	}
	w.text.preedit = ""
	w.openMenu = "pane0-more"
	if w.dispatchScreenShortcut('S', false) {
		t.Fatal("a shortcut ran with a menu open")
	}
	w.openMenu = ""
	if !w.dispatchScreenShortcut('S', false) || len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("detail shortcut saved %v", h.f.Saved)
	}

	h.w.controller.OpenTab(2)
	w.refresh()
	w.scene.request("pane0-search")
	if !w.dispatchScreenShortcut('S', true) || h.w.controller.Frame(true).Sheet == nil {
		t.Fatal("Ctrl+Shift+S did not open the sheet")
	}
	h.w.Alert("An alert above the sheet")
	w.refresh()
	if w.dispatchScreenShortcut('S', false) {
		t.Fatal("a shortcut ran behind an alert")
	}
	w.handleKeys(keyEvents{escape: true})
	name, ok := w.scene.find("pane1-field-name")
	if !ok {
		t.Fatal("no name field in the sheet")
	}
	w.commitInput(name.node.key, "Errands", false, "", "")
	if !w.dispatchScreenShortcut('S', false) || h.f.Applied["name"] != "Errands" || h.f.Counted != "" {
		t.Fatalf("sheet applied %v, owner counted %q", h.f.Applied, h.f.Counted)
	}
}

func TestGPUShortcutKeyPress(t *testing.T) {
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyControlLeft, ebiten.KeyS, ebiten.KeyShiftRight}); !ok || key != ebiten.KeyS {
		t.Fatalf("Ctrl+Shift+S resolved to %v, %t", key, ok)
	}
	for _, keys := range [][]ebiten.Key{
		nil, // the letter is held, with no new key-down
		{ebiten.KeyControlLeft},
		{ebiten.KeyS, ebiten.KeyTab},
		{ebiten.KeyS, ebiten.KeyN},
	} {
		if _, ok := singleShortcutKey(keys); ok {
			t.Errorf("resolved concurrent input %v to a shortcut", keys)
		}
	}
}
