//go:build windows || darwin || linux

package desktop

import "github.com/hajimehoshi/ebiten/v2"

func (w *gpuWindow) handleScreenShortcuts() bool {
	if w.current.shortcut == nil || w.openMenu != "" || w.openChoice != "" ||
		w.text.preedit != "" || !gpuKeyboard.focused() {
		return false
	}
	letter, shift := screenShortcut(shortcutKey)
	if letter == 0 {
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

// screenShortcut maps the host's primary modifier to nativeui's Ctrl+
// spelling. A zero letter leaves the event with the window.
func screenShortcut(primary ebiten.Key) (byte, bool) {
	pressed := gpuKeyboard.pressed
	other := ebiten.KeyMeta
	if primary == ebiten.KeyMeta {
		other = ebiten.KeyControl
	}
	if !pressed(primary) || pressed(other) || pressed(ebiten.KeyAlt) {
		return 0, false
	}
	var keys [8]ebiten.Key
	key, ok := singleShortcutKey(gpuKeyboard.appendJustPressed(keys[:0]))
	if !ok {
		return 0, false
	}
	letter := gpuKeyboard.keyName(key)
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
		case ebiten.KeyControlLeft, ebiten.KeyControlRight, ebiten.KeyMetaLeft, ebiten.KeyMetaRight,
			ebiten.KeyShiftLeft, ebiten.KeyShiftRight:
			continue
		}
		if found {
			return 0, false
		}
		key, found = pressed, true
	}
	return key, found
}
