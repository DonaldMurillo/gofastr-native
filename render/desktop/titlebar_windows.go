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
			repaintCaption(hwnd)
			return
		}
	}
}

// repaintCaption redraws a shown window's title bar, which Windows 10
// otherwise draws in the new colours only at the next activation change.
// The caption is drawn inactive, then as it is.
func repaintCaption(hwnd uintptr) {
	const wmNCActivate = 0x0086
	active := uintptr(0)
	if foreground, _, _ := getForeground.Call(); foreground == hwnd {
		active = 1
	}
	sendMessage.Call(hwnd, wmNCActivate, 1-active, 0)
	sendMessage.Call(hwnd, wmNCActivate, active, 0)
}
