//go:build windows || darwin || linux

package desktop

import "github.com/hajimehoshi/ebiten/v2"

func (w *gpuWindow) handleScreenShortcuts(letter byte, shift bool) bool {
	if letter == 0 || w.current.shortcut == nil || w.openMenu != "" || w.openChoice != "" ||
		w.text.preedit != "" || !w.kb().focused() {
		return false
	}
	var dialog string
	if top, ok := w.scene.topDialog(); ok {
		dialog = top.node.key
	}
	if !w.current.shortcut(w.scene.focus, dialog, letter, shift) {
		return false
	}
	w.refresh()
	return true
}

// shortcutChord resolves the layout letter once for editing and screen
// actions. A zero letter means there is no shortcut this frame.
func shortcutChord(primary ebiten.Key) (byte, bool) {
	return shortcutChordWith(&gpuKeyboard, primary)
}

func shortcutChordWith(kb *gpuKeyboardSource, primary ebiten.Key) (byte, bool) {
	pressed := kb.pressed
	other := ebiten.KeyMeta
	if primary == ebiten.KeyMeta {
		other = ebiten.KeyControl
	}
	if !pressed(primary) || pressed(other) || pressed(ebiten.KeyAlt) {
		return 0, false
	}
	var keys [8]ebiten.Key
	key, ok := singleShortcutKey(kb.appendJustPressed(keys[:0]))
	if !ok {
		return 0, false
	}
	letter := kb.keyName(key)
	if len(letter) != 1 {
		return 0, false
	}
	ascii := letter[0]
	if ascii >= 'a' && ascii <= 'z' {
		ascii -= 'a' - 'A'
	}
	if ascii < 'A' || ascii > 'Z' {
		return 0, false
	}
	shift := pressed(ebiten.KeyShift)
	// Keep Quit, Log Out and Close with macOS, as in the AppKit renderer.
	if primary == ebiten.KeyMeta && (ascii == 'Q' || ascii == 'W' && !shift) {
		return 0, false
	}
	return ascii, shift
}

func singleShortcutKey(keys []ebiten.Key) (ebiten.Key, bool) {
	var key ebiten.Key
	found := false
	for _, pressed := range keys {
		switch pressed {
		case ebiten.KeyControl, ebiten.KeyControlLeft, ebiten.KeyControlRight,
			ebiten.KeyMeta, ebiten.KeyMetaLeft, ebiten.KeyMetaRight,
			ebiten.KeyShift, ebiten.KeyShiftLeft, ebiten.KeyShiftRight,
			ebiten.KeyAlt, ebiten.KeyAltLeft, ebiten.KeyAltRight:
			continue
		}
		if found {
			return 0, false
		}
		key, found = pressed, true
	}
	return key, found
}
