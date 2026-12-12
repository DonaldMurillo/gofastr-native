package winhost

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const (
	timeZoneIDUnknown  uint32 = 0
	timeZoneIDStandard uint32 = 1
	timeZoneIDDaylight uint32 = 2
	timeZoneIDInvalid  uint32 = 0xFFFFFFFF
)

var (
	infoLocalePattern         = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)
	privateLanguageTagPattern = regexp.MustCompile(`^[xX](-[A-Za-z0-9]{1,8})+$`)
	timeZoneIDPattern         = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.+-]*(/[A-Za-z][A-Za-z0-9_.+-]*)*|GMT[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
)

type windowsVersion struct {
	Major uint32
	Minor uint32
	Build uint32
}

type windowsInfoSource struct {
	Version      windowsVersion
	Manufacturer string
	Model        string
	Locale       string
	AppVersion   string
}

type powerStatus struct {
	ACLineStatus       byte
	BatteryFlag        byte
	BatteryLifePercent byte
	SystemStatusFlag   byte
}

type timeZoneReading struct {
	KeyName      string
	Bias         int32
	StandardBias int32
	DaylightBias int32
	Mode         uint32
	Valid        bool
}

func sanitizePlainText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	var out strings.Builder
	for _, r := range value {
		if r == utf8.RuneError || unicode.IsControl(r) {
			continue
		}
		if out.Len()+utf8.RuneLen(r) > 128 {
			break
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

func sanitizeHardwareText(value string) string {
	cleaned := sanitizePlainText(value)
	switch strings.ToLower(cleaned) {
	case "", "to be filled by o.e.m.", "system manufacturer", "system product name",
		"default string", "not specified", "not available", "none", "n/a",
		"unknown", "default", "o.e.m.", "oem":
		return ""
	default:
		return cleaned
	}
}

func normalizeInfoLocale(tag string) string {
	tag = strings.TrimSpace(tag)
	if len(tag) <= 128 && infoLocalePattern.MatchString(tag) {
		return tag
	}
	return "und"
}

func normalizeLanguageTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if len(tag) <= 128 && (infoLocalePattern.MatchString(tag) || privateLanguageTagPattern.MatchString(tag)) {
		return tag
	}
	return "und"
}

func localeRegion(tag string) string {
	parts := strings.Split(tag, "-")
	for _, sub := range parts[1:] {
		if len(sub) == 1 {
			break
		}
		if len(sub) == 2 && isASCIILetter(sub[0]) && isASCIILetter(sub[1]) {
			return strings.ToUpper(sub)
		}
	}
	return ""
}

func isASCIILetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func normalizeTimeZone(zone string) string {
	zone = strings.TrimSpace(zone)
	if zone == "" || len(zone) > 128 || zone == "Etc/Unknown" || !timeZoneIDPattern.MatchString(zone) {
		return ""
	}
	return zone
}

func formatGMTOffset(offsetMinutes int32) string {
	if offsetMinutes <= -24*60 || offsetMinutes >= 24*60 {
		return ""
	}
	sign := "+"
	abs := offsetMinutes
	if abs < 0 {
		sign = "-"
		abs = -abs
	}
	return fmt.Sprintf("GMT%s%02d:%02d", sign, abs/60, abs%60)
}

func buildDeviceInfo(source windowsInfoSource) deviceinfo.Info {
	osVersion := ""
	if source.Version.Major > 0 || source.Version.Minor > 0 || source.Version.Build > 0 {
		osVersion = fmt.Sprintf("%d.%d.%d", source.Version.Major, source.Version.Minor, source.Version.Build)
	}
	return deviceinfo.Info{
		Platform:     "windows",
		Manufacturer: sanitizeHardwareText(source.Manufacturer),
		Model:        sanitizeHardwareText(source.Model),
		OSVersion:    osVersion,
		APILevel:     0,
		Locale:       normalizeInfoLocale(source.Locale),
		AppVersion:   sanitizePlainText(source.AppVersion),
	}
}

func buildBattery(status powerStatus) deviceinfo.Battery {
	powerSave := status.SystemStatusFlag == 1
	powerSource := deviceinfo.UnknownSource
	switch status.ACLineStatus {
	case 0:
		powerSource = deviceinfo.None
	case 1:
		powerSource = deviceinfo.AC
	}
	// Bit 0x80 (128) indicates no system battery (typical desktop PC).
	if status.BatteryFlag != 0xFF && status.BatteryFlag&0x80 != 0 {
		return deviceinfo.Battery{
			LevelKnown:  false,
			Level:       0,
			State:       deviceinfo.UnknownState,
			PowerSource: powerSource,
			PowerSave:   powerSave,
		}
	}
	levelKnown := status.BatteryLifePercent <= 100
	level := 0
	if levelKnown {
		level = int(status.BatteryLifePercent)
	}
	state := deviceinfo.UnknownState
	if status.BatteryFlag != 0xFF {
		switch {
		case status.BatteryFlag&0x08 != 0:
			state = deviceinfo.Charging
		case status.ACLineStatus == 0:
			state = deviceinfo.Discharging
		case status.ACLineStatus == 1:
			if levelKnown && level == 100 {
				state = deviceinfo.Full
			} else {
				state = deviceinfo.NotCharging
			}
		}
	}
	return deviceinfo.Battery{
		LevelKnown:  levelKnown,
		Level:       level,
		State:       state,
		PowerSource: powerSource,
		PowerSave:   powerSave,
	}
}

func buildLocale(localeName string, tz timeZoneReading, mapWindowsTZ func(winID, region string) string) deviceinfo.Locale {
	tag := normalizeLanguageTag(localeName)
	zone := ""
	if tz.Valid {
		if tz.KeyName != "" && mapWindowsTZ != nil {
			if region := localeRegion(tag); region != "" {
				zone = normalizeTimeZone(mapWindowsTZ(tz.KeyName, region))
			}
			if zone == "" {
				zone = normalizeTimeZone(mapWindowsTZ(tz.KeyName, ""))
			}
		}
		if zone == "" && tz.Mode != timeZoneIDInvalid {
			totalBias := tz.Bias
			switch tz.Mode {
			case timeZoneIDStandard:
				totalBias += tz.StandardBias
			case timeZoneIDDaylight:
				totalBias += tz.DaylightBias
			}
			// Win32 defines UTC = local + bias, so local - UTC = -bias.
			zone = formatGMTOffset(-totalBias)
		}
	}
	return deviceinfo.Locale{
		LanguageTag: tag,
		TimeZone:    zone,
	}
}

func deviceInfoResult(info deviceinfo.Info) nativeui.ServiceResult {
	return nativeui.ServiceResult{
		Status:     nativeui.EffectCompleted,
		DeviceInfo: &deviceinfo.Result{Info: &info},
	}
}

func batteryResult(status powerStatus, ok bool) nativeui.ServiceResult {
	if !ok {
		return nativeui.ServiceResult{
			Status:  nativeui.EffectFailed,
			Message: "Could not read battery status.",
		}
	}
	battery := buildBattery(status)
	return nativeui.ServiceResult{
		Status:     nativeui.EffectCompleted,
		DeviceInfo: &deviceinfo.Result{Battery: &battery},
	}
}

func localeResult(locale deviceinfo.Locale) nativeui.ServiceResult {
	return nativeui.ServiceResult{
		Status:     nativeui.EffectCompleted,
		DeviceInfo: &deviceinfo.Result{Locale: &locale},
	}
}
