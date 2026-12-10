package wintray

import (
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestNotificationMenuChoiceRequiresCurrentIcon(t *testing.T) {
	entries := []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}}
	p := nativeframe.PaneView{Key: "editor", NotificationAreaMenu: slices.Clone(entries)}
	state := winmenu.State{HasController: true, WindowEnabled: true}
	if (Selection{}).Command() != None || (Selection{item: FirstActionItem}).Action(p, 1, state) != "" {
		t.Fatal("an empty selection has a command")
	}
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
