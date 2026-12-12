package winhost

import (
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestWindowsDeviceInfoStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(winSystemPowerStatus{}); got != 12 {
		t.Fatalf("sizeof(SYSTEM_POWER_STATUS) = %d, want 12", got)
	}
	if got := unsafe.Sizeof(dynamicTimeZoneInformation{}); got != 432 {
		t.Fatalf("sizeof(DYNAMIC_TIME_ZONE_INFORMATION) = %d, want 432", got)
	}
}

func TestWindowsDeviceInfoRealSnapshots(t *testing.T) {
	t.Run("info", func(t *testing.T) {
		outcome := readDeviceInfoSnapshot()
		if outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Info == nil {
			t.Fatalf("unexpected info outcome: %+v", outcome)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("info snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Info)
		}
		info := outcome.DeviceInfo.Info
		if info.Platform != "windows" || info.OSVersion == "" || info.APILevel != 0 {
			t.Fatalf("unexpected Windows info fields: %+v", info)
		}
	})

	t.Run("battery", func(t *testing.T) {
		outcome := readDeviceBatterySnapshot()
		if outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Battery == nil {
			t.Fatalf("unexpected battery outcome: %+v", outcome)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadBattery}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("battery snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Battery)
		}
	})

	t.Run("locale", func(t *testing.T) {
		outcome := readDeviceLocaleSnapshot()
		if outcome.Status != nativeui.EffectCompleted || outcome.DeviceInfo == nil || outcome.DeviceInfo.Locale == nil {
			t.Fatalf("unexpected locale outcome: %+v", outcome)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(*outcome.DeviceInfo); err != nil {
			t.Fatalf("locale snapshot failed contract validation: %v (%+v)", err, outcome.DeviceInfo.Locale)
		}
		if outcome.DeviceInfo.Locale.LanguageTag == "" {
			t.Fatal("empty language tag")
		}
	})

	t.Run("ICU timezone mapping", func(t *testing.T) {
		if ucalGetTZIDForWinID.Find() != nil {
			t.Skip("icu.dll unavailable on this Windows build")
		}
		if got := mapWindowsTimeZoneICU("Eastern Standard Time", "US"); got != "America/New_York" {
			t.Fatalf("Eastern Standard Time (US) = %q, want America/New_York", got)
		}
		if got := mapWindowsTimeZoneICU("UTC", ""); got != "Etc/UTC" {
			t.Fatalf("UTC = %q, want Etc/UTC", got)
		}
	})
}
