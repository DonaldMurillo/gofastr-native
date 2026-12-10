package wintray

import (
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	IconID          = 1
	ninSelect       = 0x0400
	ninKeySelect    = 0x0401
	wmLeftButtonUp  = 0x0202
	wmContextMenu   = 0x007b
	OpenItem        = 1
	CloseItem       = 2
	FirstActionItem = 3
)

type Command uint8

const (
	None Command = iota
	Open
	ContextMenu
	focusIcon
	Close
	ScreenAction
)

func notificationEvent(lparam uintptr, added, menuOpen bool) Command {
	// Version 4 puts the icon ID in HIWORD and the event in LOWORD.
	if !added || menuOpen || uint16(lparam>>16) != IconID {
		return None
	}
	switch uint16(lparam) {
	case ninSelect, ninKeySelect, wmLeftButtonUp:
		return Open
	case wmContextMenu:
		return ContextMenu
	default:
		return None
	}
}

// notificationMenu keeps the entries bound to the screen and owner that
// supplied them when the popup opened.
type notificationMenu struct {
	owner   uintptr
	key     string
	level   int
	entries []nativeui.MenuEntry
	stale   bool
}

func (m *notificationMenu) matches(p nativeframe.PaneView, owner uintptr, state winmenu.State) bool {
	return !m.stale && state.CanDispatch() && owner == m.owner && p.Key == m.key && p.Level == m.level &&
		slices.Equal(p.NotificationAreaMenu, m.entries)
}

func (m *notificationMenu) action(choice uintptr, p nativeframe.PaneView, owner uintptr, state winmenu.State) string {
	if choice < FirstActionItem || choice-FirstActionItem >= uintptr(len(m.entries)) || !m.matches(p, owner, state) {
		return ""
	}
	return m.entries[choice-FirstActionItem].ActionID
}

// ValidName reports whether the app name can be used as a shell tooltip.
func ValidName(name string) bool {
	return strings.TrimSpace(name) != "" && !strings.ContainsRune(name, 0)
}

func notificationTip(name string) (tip [128]uint16) {
	end := copy(tip[:len(tip)-1], utf16.Encode([]rune(strings.TrimSpace(name))))
	if end > 0 && tip[end-1] >= 0xd800 && tip[end-1] <= 0xdbff {
		tip[end-1] = 0 // the last surrogate pair did not fit
	}
	return tip
}
