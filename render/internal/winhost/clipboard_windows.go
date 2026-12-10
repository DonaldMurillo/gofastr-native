package winhost

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	openClipboard    = user32.NewProc("OpenClipboard")
	closeClipboard   = user32.NewProc("CloseClipboard")
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	getClipboardData = user32.NewProc("GetClipboardData")
	setClipboardData = user32.NewProc("SetClipboardData")
	globalAlloc      = kernel32.NewProc("GlobalAlloc")
	globalLock       = kernel32.NewProc("GlobalLock")
	globalUnlock     = kernel32.NewProc("GlobalUnlock")
	globalFree       = kernel32.NewProc("GlobalFree")
	globalSize       = kernel32.NewProc("GlobalSize")
)

// ReadClipboard reads Unicode text for the desktop editor's Paste command.
func ReadClipboard() (string, bool) {
	if ok, _, _ := openClipboard.Call(0); ok == 0 {
		return "", false
	}
	defer closeClipboard.Call()
	block, _, _ := getClipboardData.Call(13) // CF_UNICODETEXT
	if block == 0 {
		return "", false
	}
	size, _, _ := globalSize.Call(block)
	if size < 2 || size > 4<<20 {
		return "", false
	}
	address, _, _ := globalLock.Call(block)
	if address == 0 {
		return "", false
	}
	defer globalUnlock.Call(block)
	data := make([]uint16, size/2)
	var read uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), uintptr(len(data))*2, &read); err != nil {
		return "", false
	}
	return windows.UTF16ToString(data), true
}

// WriteClipboard writes Unicode text on the caller's window thread. Empty
// text clears all formats. The caller supplies its own window as the owner.
func WriteClipboard(hwnd uintptr, text string) bool {
	if hwnd == 0 {
		return false
	}
	data, err := windows.UTF16FromString(text)
	if err != nil {
		return false
	}
	if ok, _, _ := openClipboard.Call(hwnd); ok == 0 {
		return false
	}
	defer closeClipboard.Call()
	if text == "" {
		ok, _, _ := emptyClipboard.Call()
		return ok != 0
	}
	block, _, _ := globalAlloc.Call(0x02, uintptr(len(data))*2) // GMEM_MOVEABLE
	if block == 0 {
		return false
	}
	owned := true
	defer func() {
		if owned {
			globalFree.Call(block)
		}
	}()
	if err := fillClipboardBlock(block, data); err != nil {
		return false
	}
	if ok, _, _ := emptyClipboard.Call(); ok == 0 {
		return false
	}
	result, _, _ := setClipboardData.Call(13, block) // CF_UNICODETEXT
	owned = result == 0
	return !owned
}

func fillClipboardBlock(block uintptr, data []uint16) error {
	address, _, err := globalLock.Call(block)
	if address == 0 {
		return err
	}
	defer globalUnlock.Call(block)
	var written uintptr
	return windows.WriteProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), uintptr(len(data))*2, &written)
}
