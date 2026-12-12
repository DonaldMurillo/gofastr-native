package winhost

import (
	"runtime"
	"runtime/debug"
	"unicode/utf16"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	getSystemPowerStatus          = kernel32.NewProc("GetSystemPowerStatus")
	getUserDefaultLocaleName      = kernel32.NewProc("GetUserDefaultLocaleName")
	getDynamicTimeZoneInformation = kernel32.NewProc("GetDynamicTimeZoneInformation")
	icuDLL                        = windows.NewLazySystemDLL("icu.dll")
	ucalGetTZIDForWinID           = icuDLL.NewProc("ucal_getTimeZoneIDForWindowsID")
)

type winSystemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type dynamicTimeZoneInformation struct {
	windows.Timezoneinformation
	TimeZoneKeyName             [128]uint16
	DynamicDaylightTimeDisabled byte
}

func readDeviceInfoSnapshot() nativeui.ServiceResult {
	version := windowsVersion{}
	if raw := windows.RtlGetVersion(); raw != nil {
		version = windowsVersion{
			Major: raw.MajorVersion,
			Minor: raw.MinorVersion,
			Build: raw.BuildNumber,
		}
	}
	manufacturer, model := readHardwareInfo()
	return deviceInfoResult(buildDeviceInfo(windowsInfoSource{
		Version:      version,
		Manufacturer: manufacturer,
		Model:        model,
		Locale:       readUserLocaleName(),
		AppVersion:   readAppVersion(),
	}))
}

func readDeviceBatterySnapshot() nativeui.ServiceResult {
	status, ok := readSystemPowerStatus()
	return batteryResult(status, ok)
}

func readDeviceLocaleSnapshot() nativeui.ServiceResult {
	return localeResult(buildLocale(readUserLocaleName(), readTimeZone(), mapWindowsTimeZoneICU))
}

func readHardwareInfo() (manufacturer, model string) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\BIOS`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer key.Close()
	manufacturer, _, _ = key.GetStringValue("SystemManufacturer")
	model, _, _ = key.GetStringValue("SystemProductName")
	return manufacturer, model
}

func readAppVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return ""
	}
	return info.Main.Version
}

func readSystemPowerStatus() (powerStatus, bool) {
	if getSystemPowerStatus.Find() != nil {
		return powerStatus{}, false
	}
	var raw winSystemPowerStatus
	ok, _, _ := getSystemPowerStatus.Call(uintptr(unsafe.Pointer(&raw)))
	if ok == 0 {
		return powerStatus{}, false
	}
	return powerStatus{
		ACLineStatus:       raw.ACLineStatus,
		BatteryFlag:        raw.BatteryFlag,
		BatteryLifePercent: raw.BatteryLifePercent,
		SystemStatusFlag:   raw.SystemStatusFlag,
	}, true
}

func readUserLocaleName() string {
	if getUserDefaultLocaleName.Find() != nil {
		return ""
	}
	var buf [128]uint16
	n, _, _ := getUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n > uintptr(len(buf)) {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func readTimeZone() timeZoneReading {
	if getDynamicTimeZoneInformation.Find() == nil {
		var raw dynamicTimeZoneInformation
		mode, _, _ := getDynamicTimeZoneInformation.Call(uintptr(unsafe.Pointer(&raw)))
		if uint32(mode) != timeZoneIDInvalid {
			return timeZoneReading{
				KeyName:      windows.UTF16ToString(raw.TimeZoneKeyName[:]),
				Bias:         raw.Bias,
				StandardBias: raw.StandardBias,
				DaylightBias: raw.DaylightBias,
				Mode:         uint32(mode),
				Valid:        true,
			}
		}
	}
	var fallback windows.Timezoneinformation
	mode, err := windows.GetTimeZoneInformation(&fallback)
	if err != nil || mode == timeZoneIDInvalid {
		return timeZoneReading{}
	}
	return timeZoneReading{
		Bias:         fallback.Bias,
		StandardBias: fallback.StandardBias,
		DaylightBias: fallback.DaylightBias,
		Mode:         mode,
		Valid:        true,
	}
}

func mapWindowsTimeZoneICU(winID, region string) string {
	if winID == "" || ucalGetTZIDForWinID.Find() != nil {
		return ""
	}
	winUTF16 := utf16.Encode([]rune(winID))
	if len(winUTF16) == 0 {
		return ""
	}
	var regionPtr uintptr
	var regionBuf []byte
	if region != "" {
		regionBuf = append([]byte(region), 0)
		regionPtr = uintptr(unsafe.Pointer(&regionBuf[0]))
	}
	var out [128]uint16
	var status int32
	n, _, _ := ucalGetTZIDForWinID.Call(
		uintptr(unsafe.Pointer(&winUTF16[0])),
		uintptr(len(winUTF16)),
		regionPtr,
		uintptr(unsafe.Pointer(&out[0])),
		uintptr(len(out)),
		uintptr(unsafe.Pointer(&status)),
	)
	runtime.KeepAlive(winUTF16)
	runtime.KeepAlive(regionBuf)
	// ICU's U_SUCCESS(status) is status <= 0.
	length := int32(n)
	if status > 0 || length <= 0 || int(length) > len(out) {
		return ""
	}
	return windows.UTF16ToString(out[:length])
}
