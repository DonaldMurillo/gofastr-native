package wintray

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestNotificationIconCallbackSelection(t *testing.T) {
	for _, test := range []struct {
		name            string
		event, id       uintptr
		added, menuOpen bool
		want            Command
	}{
		{"mouse", wmLeftButtonUp, 1, true, false, Open},
		{"select", ninSelect, 1, true, false, Open},
		{"keyboard", ninKeySelect, 1, true, false, Open},
		{"menu", wmContextMenu, 1, true, false, ContextMenu},
		{"unknown event", 0xFFFF, 1, true, false, None},
		{"wrong icon", ninSelect, 2, true, false, None},
		{"removed icon", ninSelect, 1, false, false, None},
		{"menu tracking", wmContextMenu, 1, true, true, None},
	} {
		t.Run(test.name, func(t *testing.T) {
			if action := notificationEvent(test.id<<16|test.event, test.added, test.menuOpen); action != test.want {
				t.Fatalf("action = %d, want %d", action, test.want)
			}
		})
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
			choice, owner := uintptr(FirstActionItem), m.owner
			want := ""
			switch name {
			case "current":
				want = "save"
			case "second entry":
				choice, want = FirstActionItem+1, "copy"
			case "unknown choice":
				choice = ^uintptr(0)
			case "built-in choice":
				choice = CloseItem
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

func TestNotificationMenuChoiceRequiresCurrentIcon(t *testing.T) {
	entries := []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}}
	p := nativeframe.PaneView{Key: "editor", NotificationAreaMenu: slices.Clone(entries)}
	state := winmenu.State{HasController: true, WindowEnabled: true}
	mustErrIf(t, (Selection{}).Command() != None || (Selection{item: FirstActionItem}).Action(p, 1, state) != "", "an empty selection has a command")
	for _, test := range []struct {
		name       string
		choice     uintptr
		added      bool
		generation uint64
		want       Command
		action     string
	}{
		{"dismiss", 0, true, 1, focusIcon, ""},
		{"open", OpenItem, true, 1, Open, ""},
		{"close", CloseItem, true, 1, Close, ""},
		{"screen action", FirstActionItem, true, 1, ScreenAction, "save"},
		{"removed icon", FirstActionItem, false, 1, None, ""},
		{"removed icon close", CloseItem, false, 1, None, ""},
		{"re-registered icon", FirstActionItem, true, 2, None, ""},
		{"re-registered icon close", CloseItem, true, 2, None, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			menu := &notificationMenu{owner: 1, key: p.Key, entries: entries}
			pick := Selection{icon: &registration{added: test.added, generation: test.generation}, menu: menu, item: test.choice, generation: 1}
			if command := pick.Command(); command != test.want {
				t.Fatalf("command = %d, want %d", command, test.want)
			}
			if id := pick.Action(p, 1, state); id != test.action {
				t.Fatalf("action = %q, want %q", id, test.action)
			}
		})
	}
}

func TestNotificationCloseRequiresEnabledOwner(t *testing.T) {
	for _, test := range []struct {
		command Command
		enabled bool
		want    bool
	}{
		{Close, true, true},
		{Close, false, false},
		{Open, true, false},
		{ScreenAction, true, false},
		{None, true, false},
	} {
		if got := CloseAllowed(test.command, test.enabled); got != test.want {
			t.Errorf("CloseAllowed(%d, %t) = %t, want %t", test.command, test.enabled, got, test.want)
		}
	}
}

func TestValidName(t *testing.T) {
	for _, test := range []struct {
		name string
		want bool
	}{
		{"Notes", true},
		{" Notes ", true},
		{"", false},
		{" \t\n", false},
		{"\x00", false},
		{"No\x00tes", false},
		{"Notes\x00", false},
	} {
		if got := ValidName(test.name); got != test.want {
			t.Errorf("ValidName(%q) = %t, want %t", test.name, got, test.want)
		}
	}
}
