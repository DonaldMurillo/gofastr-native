package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSystemParametersInfo = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

// spiGetClientAreaAnimation reads the "Show animations in Windows" setting.
const spiGetClientAreaAnimation = 0x1042

// platformReduceMotion reports whether Windows animations are turned off.
func platformReduceMotion() bool {
	var enabled int32 = 1
	ok, _, _ := procSystemParametersInfo.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	return ok != 0 && enabled == 0
}
