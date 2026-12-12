package winhost

import (
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestServicesRequireValidURLAndWindowOwner(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer setExecutionState(esContinuous)

	owners := 0
	var hwnd uintptr
	services := Services(func(run func(uintptr)) {
		owners++
		run(hwnd)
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
	if services.KeepAwake == nil || services.ReadDeviceInfo == nil || services.ReadDeviceBattery == nil || services.ReadDeviceLocale == nil {
		t.Fatal("missing keep-awake or device-info handlers in Services")
	}
	if services.KeepAwake(true) || owners != 4 {
		t.Fatalf("KeepAwake(true) succeeded with no HWND, owners=%d", owners)
	}
	hwnd = 1
	if !services.KeepAwake(true) || !services.KeepAwake(false) || owners != 6 {
		t.Fatalf("KeepAwake enable/release failed with live HWND, owners=%d", owners)
	}
	for _, tc := range []struct {
		op   deviceinfo.Operation
		read func() nativeui.ServiceResult
	}{
		{deviceinfo.ReadInfo, services.ReadDeviceInfo},
		{deviceinfo.ReadBattery, services.ReadDeviceBattery},
		{deviceinfo.ReadLocale, services.ReadDeviceLocale},
	} {
		got := tc.read()
		if got.Status != nativeui.EffectCompleted || got.DeviceInfo == nil {
			t.Fatalf("%s snapshot failed: %+v", tc.op, got)
		}
		if err := (deviceinfo.Request{Operation: tc.op}).Accept(*got.DeviceInfo); err != nil {
			t.Fatalf("%s snapshot invalid: %v", tc.op, err)
		}
	}
}
