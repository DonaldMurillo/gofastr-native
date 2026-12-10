package nativeui

import (
	"fmt"
	"strings"
)

func validateShortcut(chord string) error {
	key, ctrl := strings.CutPrefix(chord, "Ctrl+")
	key = strings.TrimPrefix(key, "Shift+")
	if !ctrl || len(key) != 1 || key[0] < 'A' || key[0] > 'Z' {
		return fmt.Errorf("unsupported shortcut %q; use Ctrl+ or Ctrl+Shift+ followed by one uppercase letter A–Z", chord)
	}
	// Reserve editing commands and letters that produce Backspace, Tab
	// or a line break with Control in Windows controls.
	if strings.Contains("ACHIJMVXYZ", key) {
		return fmt.Errorf("shortcut %q is reserved for keyboard editing", chord)
	}
	return nil
}
