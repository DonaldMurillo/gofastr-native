package winhost

import (
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestBuildDeviceInfo(t *testing.T) {
	info := buildDeviceInfo(windowsInfoSource{
		Version:      windowsVersion{Major: 10, Minor: 0, Build: 22631},
		Manufacturer: "  Contoso Hardware\nInc. ",
		Model:        "Workstation\x00Pro",
		Locale:       "en-US",
		AppVersion:   "v1.2.3",
	})
	if err := (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(deviceinfo.Result{Info: &info}); err != nil {
		t.Fatalf("contract rejected info %+v: %v", info, err)
	}
	if info.Platform != "windows" || info.APILevel != 0 || info.OSVersion != "10.0.22631" ||
		info.Manufacturer != "Contoso HardwareInc." || info.Model != "WorkstationPro" ||
		info.Locale != "en-US" || info.AppVersion != "v1.2.3" {
		t.Fatalf("unexpected info: %+v", info)
	}

	// OEM placeholders, invalid locales and oversized strings are sanitized safely.
	sanitized := buildDeviceInfo(windowsInfoSource{
		Manufacturer: "To be filled by O.E.M.",
		Model:        "System Product Name",
		Locale:       "en_US",
		AppVersion:   strings.Repeat("é", 80),
	})
	if err := (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(deviceinfo.Result{Info: &sanitized}); err != nil {
		t.Fatalf("contract rejected sanitized info %+v: %v", sanitized, err)
	}
	if sanitized.Manufacturer != "" || sanitized.Model != "" || sanitized.Locale != "und" || len(sanitized.AppVersion) > 128 {
		t.Fatalf("unexpected sanitized info: %+v", sanitized)
	}
}

func TestBuildBattery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status powerStatus
		want   deviceinfo.Battery
	}{
		{
			name:   "desktop without battery on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x80, BatteryLifePercent: 255, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "desktop without battery even with bogus percent",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x80, BatteryLifePercent: 100, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop charging on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x08 | 0x01, BatteryLifePercent: 72, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 72, State: deviceinfo.Charging, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop discharging with battery saver",
			status: powerStatus{ACLineStatus: 0, BatteryFlag: 0x02, BatteryLifePercent: 18, SystemStatusFlag: 1},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 18, State: deviceinfo.Discharging, PowerSource: deviceinfo.None, PowerSave: true},
		},
		{
			name:   "laptop full on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x01, BatteryLifePercent: 100, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 100, State: deviceinfo.Full, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop plugged in not charging below full",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x01, BatteryLifePercent: 80, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 80, State: deviceinfo.NotCharging, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "unknown power status",
			status: powerStatus{ACLineStatus: 255, BatteryFlag: 255, BatteryLifePercent: 255, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource, PowerSave: false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildBattery(tc.status)
			if got != tc.want {
				t.Fatalf("buildBattery = %+v, want %+v", got, tc.want)
			}
			if err := (deviceinfo.Request{Operation: deviceinfo.ReadBattery}).Accept(deviceinfo.Result{Battery: &got}); err != nil {
				t.Fatalf("contract rejected battery %+v: %v", got, err)
			}
		})
	}

	failed := batteryResult(powerStatus{}, false)
	if failed.Status != nativeui.EffectFailed || failed.DeviceInfo != nil {
		t.Fatalf("failed battery read = %+v", failed)
	}
}

func TestBuildLocaleAndTimeZone(t *testing.T) {
	t.Run("ICU mapping with region", func(t *testing.T) {
		var seen []string
		got := buildLocale("en-CA", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, DaylightBias: -60, Mode: timeZoneIDDaylight, Valid: true,
		}, func(winID, region string) string {
			seen = append(seen, winID+"@"+region)
			if winID == "Eastern Standard Time" && region == "CA" {
				return "America/Toronto"
			}
			return ""
		})
		if got.LanguageTag != "en-CA" || got.TimeZone != "America/Toronto" {
			t.Fatalf("locale = %+v, seen = %v", got, seen)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &got}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("ICU fallback to default region", func(t *testing.T) {
		got := buildLocale("zh-Hant-TW", timeZoneReading{
			KeyName: "Taipei Standard Time", Bias: -480, Mode: timeZoneIDStandard, Valid: true,
		}, func(winID, region string) string {
			if region == "" {
				return "Asia/Taipei"
			}
			return "Etc/Unknown"
		})
		if got.LanguageTag != "zh-Hant-TW" || got.TimeZone != "Asia/Taipei" {
			t.Fatalf("locale = %+v", got)
		}
	})

	t.Run("GMT offset fallback when ICU unavailable", func(t *testing.T) {
		est := buildLocale("en-US", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, StandardBias: 0, DaylightBias: -60, Mode: timeZoneIDStandard, Valid: true,
		}, nil)
		if est.TimeZone != "GMT-05:00" {
			t.Fatalf("standard offset = %+v", est)
		}
		edt := buildLocale("en-US", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, StandardBias: 0, DaylightBias: -60, Mode: timeZoneIDDaylight, Valid: true,
		}, nil)
		if edt.TimeZone != "GMT-04:00" {
			t.Fatalf("daylight offset = %+v", edt)
		}
		ist := buildLocale("en-IN", timeZoneReading{
			KeyName: "India Standard Time", Bias: -330, Mode: timeZoneIDUnknown, Valid: true,
		}, nil)
		if ist.TimeZone != "GMT+05:30" {
			t.Fatalf("half-hour offset = %+v", ist)
		}
		for _, sample := range []deviceinfo.Locale{est, edt, ist} {
			if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &sample}); err != nil {
				t.Fatalf("contract rejected %+v: %v", sample, err)
			}
		}
	})

	t.Run("unknown locale and invalid timezone", func(t *testing.T) {
		got := buildLocale("", timeZoneReading{Mode: timeZoneIDInvalid, Valid: true}, nil)
		if got.LanguageTag != "und" || got.TimeZone != "" {
			t.Fatalf("unknown locale = %+v", got)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &got}); err != nil {
			t.Fatal(err)
		}
		outOfRange := buildLocale("x-custom", timeZoneReading{Bias: 24 * 60, Mode: timeZoneIDStandard, Valid: true}, nil)
		if outOfRange.LanguageTag != "x-custom" || outOfRange.TimeZone != "" {
			t.Fatalf("out-of-range timezone = %+v", outOfRange)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &outOfRange}); err != nil {
			t.Fatal(err)
		}
		unread := buildLocale("en-US", timeZoneReading{}, nil)
		if unread.LanguageTag != "en-US" || unread.TimeZone != "" {
			t.Fatalf("failed timezone read = %+v, want empty TimeZone", unread)
		}
		if err := (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &unread}); err != nil {
			t.Fatal(err)
		}
	})
}
