package desktop

import (
	"runtime"
	"testing"
)

func TestNonWindowsGPUOmitsStreamFileSharing(t *testing.T) {
	services := platformServices(nil)
	if runtime.GOOS != "windows" && services.ShareStreamFiles != nil {
		t.Fatalf("non-Windows GPU (%s) unexpectedly installed ShareStreamFiles", runtime.GOOS)
	}
	if runtime.GOOS == "windows" && services.ShareFiles != nil && services.ShareStreamFiles == nil {
		t.Fatal("Windows GPU omitted ShareStreamFiles while ShareFiles is available")
	}
}
