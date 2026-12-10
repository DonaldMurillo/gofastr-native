package nativeframe

import "strconv"

// ShortcutAction resolves a key in the displayed pane. The host must
// route input to its focused pane and give menus and editors priority.
// Use Action to invoke the returned ID through the usual action guards.
func (c *Controller) ShortcutAction(pane PaneView, letter byte, shift bool) string {
	s := c.at(pane.Level)
	if s == nil || s.closed || c.busy || c.asking || pane.Key != strconv.Itoa(s.paneSerial) {
		return ""
	}
	if c.sheetAt >= 0 && pane.Level != len(c.stack)-1 {
		return ""
	}
	if c.renderer.blocked(s.screen) != "" || letter < 'A' || letter > 'Z' {
		return ""
	}
	prefix := "Ctrl+"
	if shift {
		prefix += "Shift+"
	}
	chord := prefix + string(letter)
	for _, action := range s.screen.Actions {
		if action.Shortcut == chord {
			return action.ID
		}
	}
	return ""
}
