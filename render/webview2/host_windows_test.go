package webview2

import (
	"testing"
	"unsafe"
)

// SetWindowPlacement refuses a WINDOWPLACEMENT whose length is not 44.
func TestWindowPlacementSize(t *testing.T) {
	if n := unsafe.Sizeof(windowPlacement{}); n != 44 {
		t.Errorf("windowPlacement is %d bytes, want 44", n)
	}
}

func TestRuntimeDLL(t *testing.T) {
	path, err := runtimeDLL()
	if err != nil {
		t.Skipf("no WebView2 Runtime on this computer: %v", err)
	}
	if path == "" {
		t.Error("runtimeDLL returned an empty path and no error")
	}
}
