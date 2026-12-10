package windows

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestNotificationIconCallbackSelection(t *testing.T) {
	for _, test := range []struct {
		name            string
		event, id       uintptr
		added, menuOpen bool
		want            notificationAction
	}{
		{"mouse", wmLeftButtonUp, 1, true, false, openNotificationWindow},
		{"select", ninSelect, 1, true, false, openNotificationWindow},
		{"keyboard", ninKeySelect, 1, true, false, openNotificationWindow},
		{"menu", wmContextMenu, 1, true, false, showNotificationMenu},
		{"unknown event", 0xFFFF, 1, true, false, ignoreNotification},
		{"wrong icon", ninSelect, 2, true, false, ignoreNotification},
		{"removed icon", ninSelect, 1, false, false, ignoreNotification},
		{"menu tracking", wmContextMenu, 1, true, true, ignoreNotification},
	} {
		t.Run(test.name, func(t *testing.T) {
			if action := notificationEvent(test.id<<16|test.event, test.added, test.menuOpen); action != test.want {
				t.Fatalf("action = %d, want %d", action, test.want)
			}
		})
	}
}

func TestNotificationMenuChoiceRequiresCurrentIcon(t *testing.T) {
	for _, test := range []struct {
		name        string
		choice      uintptr
		same, added bool
		generation  uint64
		want        notificationAction
	}{
		{"dismiss", 0, true, true, 1, focusNotificationIcon},
		{"open", notificationOpen, true, true, 1, openNotificationWindow},
		{"close", notificationClose, true, true, 1, closeNotificationWindow},
		{"unknown choice", 9, true, true, 1, ignoreNotification},
		{"replaced icon", notificationClose, false, true, 1, ignoreNotification},
		{"removed icon", notificationClose, true, false, 1, ignoreNotification},
		{"re-registered icon", notificationClose, true, true, 2, ignoreNotification},
	} {
		t.Run(test.name, func(t *testing.T) {
			if action := notificationMenuAction(test.choice, test.same, test.added, test.generation, 1); action != test.want {
				t.Fatalf("action = %d, want %d", action, test.want)
			}
		})
	}
	if notificationCloseAllowed(notificationClose, false) || notificationCloseAllowed(notificationOpen, true) || !notificationCloseAllowed(notificationClose, true) {
		t.Fatal("only Close with an enabled window may request a close")
	}
}

func TestNotificationTipUTF16Limit(t *testing.T) {
	for _, test := range []struct{ name, input, want string }{
		{"trimmed", "  Notes 🎵  ", "Notes 🎵"},
		{"full pair fits", strings.Repeat("a", 125) + "🎵b", strings.Repeat("a", 125) + "🎵"},
		{"partial pair removed", strings.Repeat("a", 126) + "🎵", strings.Repeat("a", 126)},
		{"plain text truncated", strings.Repeat("a", 140), strings.Repeat("a", 127)},
	} {
		t.Run(test.name, func(t *testing.T) {
			tip := notificationTip(test.input)
			if tip[127] != 0 || strings.TrimRight(string(utf16.Decode(tip[:])), "\x00") != test.want {
				t.Fatalf("tooltip = %q, want %q followed by NUL", string(utf16.Decode(tip[:])), test.want)
			}
		})
	}
}
