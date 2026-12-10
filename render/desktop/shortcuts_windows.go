package desktop

import (
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

func (w *gpuWindow) handleScreenShortcuts() bool {
	if w.current.shortcut == nil || !ebiten.IsFocused() || !ebiten.IsKeyPressed(ebiten.KeyControl) ||
		ebiten.IsKeyPressed(ebiten.KeyAlt) || ebiten.IsKeyPressed(ebiten.KeyMeta) {
		return false
	}
	var keys [8]ebiten.Key
	key, ok := singleShortcutKey(inpututil.AppendJustPressedKeys(keys[:0]))
	if !ok {
		return false
	}
	letter := ebiten.KeyName(key)
	if len(letter) != 1 {
		return false
	}
	ascii := letter[0]
	if ascii >= 'a' && ascii <= 'z' {
		ascii -= 'a' - 'A'
	}
	return w.dispatchScreenShortcut(ascii, ebiten.IsKeyPressed(ebiten.KeyShift))
}

func singleShortcutKey(keys []ebiten.Key) (ebiten.Key, bool) {
	var key ebiten.Key
	found := false
	for _, pressed := range keys {
		switch pressed {
		case ebiten.KeyControlLeft, ebiten.KeyControlRight, ebiten.KeyShiftLeft, ebiten.KeyShiftRight:
			continue
		}
		if found {
			return 0, false
		}
		key, found = pressed, true
	}
	return key, found
}

func (w *gpuWindow) dispatchScreenShortcut(letter byte, shift bool) bool {
	if w.current.shortcut == nil || w.openMenu != "" || w.openChoice != "" || w.text.preedit != "" {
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
