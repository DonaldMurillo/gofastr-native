package windows

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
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
		{"screen action", notificationFirstAction, true, true, 1, selectNotificationScreenAction},
		{"replaced icon", notificationFirstAction, false, true, 1, ignoreNotification},
		{"removed icon", notificationFirstAction, true, false, 1, ignoreNotification},
		{"re-registered icon", notificationFirstAction, true, true, 2, ignoreNotification},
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

func TestNotificationScreenActionRequiresCurrentMenu(t *testing.T) {
	for _, name := range []string{"current", "second entry", "unknown choice", "built-in choice", "different screen", "different level",
		"different owner", "changed label", "changed action", "reordered entries", "removed entry", "stale", "owned window",
		"no controller", "closing", "leave prompt", "sheet", "busy", "reconciling", "disabled window"} {
		t.Run(name, func(t *testing.T) {
			entries := []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}, {ActionID: "copy", Label: "Copy"}}
			p := nativeframe.PaneView{Key: "editor", Level: 1, NotificationAreaMenu: slices.Clone(entries)}
			m := notificationMenu{owner: 1, key: p.Key, level: p.Level, entries: entries}
			state := winmenu.State{HasController: true, WindowEnabled: true}
			choice, owner := uintptr(notificationFirstAction), m.owner
			want := ""
			switch name {
			case "current":
				want = "save"
			case "second entry":
				choice, want = notificationFirstAction+1, "copy"
			case "unknown choice":
				choice = ^uintptr(0)
			case "built-in choice":
				choice = notificationClose
			case "different screen":
				p.Key = "other"
			case "different level":
				p.Level = 0
			case "different owner":
				owner = 2
			case "changed label":
				p.NotificationAreaMenu[0].Label = "Save note"
			case "changed action":
				p.NotificationAreaMenu[0].ActionID = "other"
			case "reordered entries":
				slices.Reverse(p.NotificationAreaMenu)
			case "removed entry":
				p.NotificationAreaMenu = nil
			case "stale":
				m.stale = true
			case "owned window":
				state.Owned = true
			case "no controller":
				state.HasController = false
			case "closing":
				state.Closing = true
			case "leave prompt":
				state.Prompt = true
			case "sheet":
				state.Sheet = true
			case "busy":
				state.Busy = true
			case "reconciling":
				state.Reconciling = true
			case "disabled window":
				state.WindowEnabled = false
			}
			if id := m.action(choice, p, owner, state); id != want {
				t.Fatalf("action = %q, want %q", id, want)
			}
		})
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
