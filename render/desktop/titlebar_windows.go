package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var dwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

// darkTitleBar asks Windows to draw the window's title bar dark, to match
// the toolkit's dark theme. Windows 10 before 20H1 numbers the attribute
// 19; later versions use 20. Versions without either keep the light bar.
func darkTitleBar(hwnd uintptr) {
	if dwmSetWindowAttribute.Find() != nil {
		return
	}
	on := uint32(1)
	for _, attribute := range []uintptr{20, 19} { // DWMWA_USE_IMMERSIVE_DARK_MODE
		if r, _, _ := dwmSetWindowAttribute.Call(hwnd, attribute, uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on)); r == 0 {
			return
		}
	}
}
