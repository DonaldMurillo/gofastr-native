package windows

import (
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	notificationIconID      = 1
	ninSelect               = 0x0400
	ninKeySelect            = 0x0401
	wmLeftButtonUp          = 0x0202
	wmContextMenu           = 0x007b
	notificationOpen        = 1
	notificationClose       = 2
	notificationFirstAction = 3
)

type notificationAction uint8

const (
	ignoreNotification notificationAction = iota
	openNotificationWindow
	showNotificationMenu
	focusNotificationIcon
	closeNotificationWindow
	selectNotificationScreenAction
)

func notificationEvent(lparam uintptr, added, menuOpen bool) notificationAction {
	// Version 4 puts the icon ID in HIWORD and the event in LOWORD.
	if !added || menuOpen || uint16(lparam>>16) != notificationIconID {
		return ignoreNotification
	}
	switch uint16(lparam) {
	case ninSelect, ninKeySelect, wmLeftButtonUp:
		return openNotificationWindow
	case wmContextMenu:
		return showNotificationMenu
	default:
		return ignoreNotification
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
	if choice < notificationFirstAction || choice-notificationFirstAction >= uintptr(len(m.entries)) || !m.matches(p, owner, state) {
		return ""
	}
	return m.entries[choice-notificationFirstAction].ActionID
}

func notificationMenuAction(choice uintptr, sameIcon, added bool, current, opened uint64) notificationAction {
	if !sameIcon || !added || current != opened {
		return ignoreNotification
	}
	switch choice {
	case 0:
		return focusNotificationIcon
	case notificationOpen:
		return openNotificationWindow
	case notificationClose:
		return closeNotificationWindow
	default:
		return selectNotificationScreenAction
	}
}

func notificationCloseAllowed(choice uintptr, ownerEnabled bool) bool {
	return choice == notificationClose && ownerEnabled
}

func notificationTip(name string) (tip [128]uint16) {
	end := copy(tip[:len(tip)-1], utf16.Encode([]rune(strings.TrimSpace(name))))
	if end > 0 && tip[end-1] >= 0xd800 && tip[end-1] <= 0xdbff {
		tip[end-1] = 0 // the last surrogate pair did not fit
	}
	return tip
}
