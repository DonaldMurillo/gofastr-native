package wintray

import (
	"testing"
	"unsafe"
)

func TestNotificationIconInterop(t *testing.T) {
	var data NotifyIconData
	wantSize, wantTip, wantVersion, wantIdentifier := uintptr(976), uintptr(40), uintptr(816), uintptr(40)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		wantSize, wantTip, wantVersion, wantIdentifier = 956, 24, 800, 28
	}
	if unsafe.Sizeof(data) != wantSize || unsafe.Offsetof(data.Tip) != wantTip || unsafe.Offsetof(data.Version) != wantVersion ||
		unsafe.Sizeof(notifyIconIdentifier{}) != wantIdentifier {
		t.Fatalf("Win32 notification icon ABI mismatch: size %d, tip %d, version %d, identifier %d",
			unsafe.Sizeof(data), unsafe.Offsetof(data.Tip), unsafe.Offsetof(data.Version), unsafe.Sizeof(notifyIconIdentifier{}))
	}
}

func TestNotificationMenuChoiceRequiresCurrentIcon(t *testing.T) {
	if (Selection{}).Command() != None {
		t.Fatal("an empty selection has a command")
	}
	for _, test := range []struct {
		name       string
		choice     uintptr
		added      bool
		generation uint64
		want       Command
	}{
		{"dismiss", 0, true, 1, focusIcon},
		{"open", OpenItem, true, 1, Open},
		{"close", CloseItem, true, 1, Close},
		{"screen action", FirstActionItem, true, 1, ScreenAction},
		{"removed icon", FirstActionItem, false, 1, None},
		{"re-registered icon", FirstActionItem, true, 2, None},
	} {
		t.Run(test.name, func(t *testing.T) {
			pick := Selection{icon: &Icon{added: test.added, generation: test.generation}, item: test.choice, generation: 1}
			if action := pick.Command(); action != test.want {
				t.Fatalf("action = %d, want %d", action, test.want)
			}
		})
	}
}
