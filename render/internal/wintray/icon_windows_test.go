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
