package winhost

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestServicesRequireValidURLAndWindowOwner(t *testing.T) {
	owners := 0
	services := Services(func(run func(uintptr)) {
		owners++
		run(0)
	}, func(run func()) { run() })
	if services.OpenURL("file:///example") || owners != 0 {
		t.Fatal("the invalid URL reached the window thread")
	}
	if services.OpenURL("https://example.org/") || services.WriteClipboard("text") || owners != 2 {
		t.Fatalf("unexpected result with no HWND, used the window thread %d times", owners)
	}
	if read := services.ReadClipboard(); read.Status != nativeui.EffectUnsupported || read.Clipboard != nil || owners != 3 {
		t.Fatalf("unexpected read with no HWND: %+v, used the window thread %d times", read, owners)
	}
}
