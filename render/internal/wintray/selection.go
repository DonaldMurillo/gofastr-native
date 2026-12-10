package wintray

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// registration is the shell registration state that a popup choice is
// checked against. Icon embeds it; the shell calls stay Windows-only.
type registration struct {
	added      bool
	menu       *notificationMenu
	generation uint64
}

// Selection retains the menu and shell registration that supplied the choice.
// A host may resolve it after the window procedure returns.
type Selection struct {
	icon       *registration
	menu       *notificationMenu
	item       uintptr
	generation uint64
}

// Command reports the chosen command. A choice from an icon that was removed
// or registered again since its popup opened runs nothing.
func (s Selection) Command() Command {
	if s.icon == nil || !s.icon.added || s.icon.generation != s.generation {
		return None
	}
	switch s.item {
	case 0:
		return focusIcon
	case OpenItem:
		return Open
	case CloseItem:
		return Close
	default:
		return ScreenAction
	}
}

// Action returns the screen action ID only while the icon, owner, pane and
// menu entries still match the popup that supplied the choice.
func (s Selection) Action(p nativeframe.PaneView, owner uintptr, state winmenu.State) string {
	if s.Command() != ScreenAction {
		return ""
	}
	return s.menu.action(s.item, p, owner, state)
}

// CloseAllowed reports whether a command may request Close. A native dialog
// that disables the owner must finish first.
func CloseAllowed(command Command, ownerEnabled bool) bool {
	return command == Close && ownerEnabled
}
