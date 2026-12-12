//go:build windows || darwin || linux

package desktop

import (
	"context"
	"image"
	"runtime"
	"slices"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUScreenShortcuts(t *testing.T) {
	useTestKeyboard(t)
	primary := ebiten.KeyControl
	if runtime.GOOS == "darwin" {
		primary = ebiten.KeyMeta
	}
	shift := false
	gpuKeyboard.pressed = func(key ebiten.Key) bool {
		return key == primary || key == ebiten.KeyShift && shift
	}
	gpuKeyboard.appendJustPressed = func(keys []ebiten.Key) []ebiten.Key { return append(keys, ebiten.KeyS) }
	gpuKeyboard.keyName = func(key ebiten.Key) string { return "s" }
	h := openScreens(t)
	h.w.controller.OpenRow(0, 1)
	w, err := newGPUWindow(context.Background(), h.w.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	w.scene.request("tabs")
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran with focus on the tabs outside both panes")
	}
	w.scene.request("pane0-rows")
	if !w.handleScreenShortcuts() || len(h.f.Saved) != 0 {
		t.Fatalf("the master pane did not own the chord, saved %v", h.f.Saved)
	}
	w.scene.request("pane1-field-body")
	body, _ := w.scene.find("pane1-field-body")
	body.state.edit.selectAll()
	w.commitInput(body.node.key, "latest draft", false, "", "")
	w.text.preedit = "preedit"
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran during IME composition")
	}
	w.text.preedit = ""
	w.openMenu = "pane0-more"
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran with a menu open")
	}
	w.openMenu = ""
	w.openChoice = "choice"
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran with a choice open")
	}
	w.openChoice = ""
	gpuKeyboard.focused = func() bool { return false }
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran in a background window")
	}
	gpuKeyboard.focused = func() bool { return true }
	w.keyboard()
	if len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("detail shortcut saved %v", h.f.Saved)
	}

	h.w.controller.OpenTab(2)
	w.refresh()
	w.scene.request("pane0-search")
	shift = true
	if !w.handleScreenShortcuts() || h.w.controller.Frame(true).Sheet == nil {
		t.Fatal("the shifted shortcut did not open the sheet")
	}
	shift = false
	h.w.Alert("An alert above the sheet")
	w.refresh()
	if w.handleScreenShortcuts() {
		t.Fatal("a shortcut ran behind an alert")
	}
	w.handleKeys(keyEvents{escape: true})
	name, ok := w.scene.find("pane1-field-name")
	if !ok {
		t.Fatal("no name field in the sheet")
	}
	w.commitInput(name.node.key, "Errands", false, "", "")
	if !w.handleScreenShortcuts() || h.f.Applied["name"] != "Errands" || h.f.Counted != "" {
		t.Fatalf("sheet applied %v, owner counted %q", h.f.Applied, h.f.Counted)
	}
}

func TestScreenShortcutHostChords(t *testing.T) {
	useTestKeyboard(t)
	const ctrl, cmd, alt, shift = ebiten.KeyControl, ebiten.KeyMeta, ebiten.KeyAlt, ebiten.KeyShift
	for _, tc := range []struct {
		name    string
		primary ebiten.Key
		held    []ebiten.Key
		label   string
		want    byte
		shift   bool
	}{
		{"control", ctrl, []ebiten.Key{ctrl}, "s", 'S', false},
		{"command", cmd, []ebiten.Key{cmd}, "s", 'S', false},
		{"control shift", ctrl, []ebiten.Key{ctrl, shift}, "S", 'S', true},
		{"command shift", cmd, []ebiten.Key{cmd, shift}, "S", 'S', true},
		{"bare letter", ctrl, nil, "s", 0, false},
		{"control on Mac", cmd, []ebiten.Key{ctrl}, "s", 0, false},
		{"super on Linux", ctrl, []ebiten.Key{cmd}, "s", 0, false},
		{"AltGr", ctrl, []ebiten.Key{ctrl, alt}, "s", 0, false},
		{"option", cmd, []ebiten.Key{cmd, alt}, "s", 0, false},
		{"control command", cmd, []ebiten.Key{ctrl, cmd}, "s", 0, false},
		{"control super", ctrl, []ebiten.Key{ctrl, cmd}, "s", 0, false},
		{"quit", cmd, []ebiten.Key{cmd}, "q", 0, false},
		{"log out", cmd, []ebiten.Key{cmd, shift}, "Q", 0, false},
		{"close", cmd, []ebiten.Key{cmd}, "w", 0, false},
		{"shift W", cmd, []ebiten.Key{cmd, shift}, "w", 'W', true},
		{"control Q", ctrl, []ebiten.Key{ctrl}, "q", 'Q', false},
		{"control W", ctrl, []ebiten.Key{ctrl}, "w", 'W', false},
		{"non-ASCII", cmd, []ebiten.Key{cmd}, "ß", 0, false},
		{"digit", ctrl, []ebiten.Key{ctrl}, "1", 0, false},
		{"no layout name", cmd, []ebiten.Key{cmd}, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gpuKeyboard.pressed = func(key ebiten.Key) bool { return slices.Contains(tc.held, key) }
			// The same physical key can have a different name on each layout.
			gpuKeyboard.appendJustPressed = func(keys []ebiten.Key) []ebiten.Key { return append(keys, ebiten.KeyD) }
			gpuKeyboard.keyName = func(key ebiten.Key) string {
				if key != ebiten.KeyD {
					t.Fatalf("looked up %v instead of the pressed key", key)
				}
				return tc.label
			}
			if letter, shifted := screenShortcut(tc.primary); letter != tc.want || shifted != tc.shift {
				t.Fatalf("got %q shift=%t, want %q shift=%t", letter, shifted, tc.want, tc.shift)
			}
		})
	}
}

func TestGPUShortcutKeyPress(t *testing.T) {
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyControlLeft, ebiten.KeyS, ebiten.KeyShiftRight}); !ok || key != ebiten.KeyS {
		t.Fatalf("Ctrl+Shift+S resolved to %v, %t", key, ok)
	}
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyMetaRight, ebiten.KeyS, ebiten.KeyShiftLeft}); !ok || key != ebiten.KeyS {
		t.Fatalf("Command+Shift+S resolved to %v, %t", key, ok)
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
