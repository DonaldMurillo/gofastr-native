package winhost

import (
	"errors"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"golang.org/x/sys/windows"
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	windowThread             = user32.NewProc("GetWindowThreadProcessId")
	openClipboard            = user32.NewProc("OpenClipboard")
	closeClipboard           = user32.NewProc("CloseClipboard")
	emptyClipboard           = user32.NewProc("EmptyClipboard")
	getClipboardData         = user32.NewProc("GetClipboardData")
	setClipboardData         = user32.NewProc("SetClipboardData")
	clipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	globalAlloc              = kernel32.NewProc("GlobalAlloc")
	globalLock               = kernel32.NewProc("GlobalLock")
	globalUnlock             = kernel32.NewProc("GlobalUnlock")
	globalFree               = kernel32.NewProc("GlobalFree")
	globalSize               = kernel32.NewProc("GlobalSize")

	errClipboardOwner   = errors.New("The app window is unavailable for clipboard access.")
	errClipboardOpen    = errors.New("The clipboard is busy or unavailable.")
	errClipboardNoText  = errors.New("The clipboard contains no text.")
	errClipboardRead    = errors.New("Could not read text from the clipboard.")
	errClipboardInvalid = errors.New("The clipboard contains invalid text.")
	errClipboardTooLong = errors.New("Clipboard text exceeds 64 KiB.")
)

const cfUnicodeText = 13

// ReadClipboard reads Unicode text for the desktop editor's Paste command.
func ReadClipboard() (string, bool) {
	if ok, _, _ := openClipboard.Call(0); ok == 0 {
		return "", false
	}
	defer closeClipboard.Call()
	block, _, _ := getClipboardData.Call(cfUnicodeText)
	if block == 0 {
		return "", false
	}
	size, _, _ := globalSize.Call(block)
	if size < 2 || size > 4<<20 {
		return "", false
	}
	data := copyClipboardBlock(block, size/2)
	if data == nil {
		return "", false
	}
	return windows.UTF16ToString(data), true
}

// readClipboardText opens the clipboard for an explicit service action with
// the originating window or sheet on its own thread.
func readClipboardText(hwnd uintptr) (string, error) {
	thread, _, _ := windowThread.Call(hwnd, 0)
	if thread != uintptr(windows.GetCurrentThreadId()) {
		return "", errClipboardOwner
	}
	if ok, _, _ := openClipboard.Call(hwnd); ok == 0 {
		return "", errClipboardOpen
	}
	defer closeClipboard.Call()
	if available, _, _ := clipboardFormatAvailable.Call(cfUnicodeText); available == 0 {
		return "", errClipboardNoText
	}
	block, _, _ := getClipboardData.Call(cfUnicodeText)
	if block == 0 {
		return "", errClipboardRead
	}
	size, _, _ := globalSize.Call(block)
	if size < 2 {
		return "", errClipboardRead
	}
	// A UTF-16 code unit requires at least one UTF-8 byte. Copy at most
	// the limit plus the terminator, regardless of allocation padding.
	data := copyClipboardBlock(block, min(size/2, sharing.MaxTextBytes+1))
	if data == nil {
		return "", errClipboardRead
	}
	return decodeClipboardText(data)
}

func copyClipboardBlock(block, units uintptr) []uint16 {
	address, _, _ := globalLock.Call(block)
	if address == 0 {
		return nil
	}
	defer globalUnlock.Call(block)
	data := make([]uint16, units)
	var read uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), uintptr(len(data))*2, &read); err != nil {
		return nil
	}
	return data
}

func decodeClipboardText(data []uint16) (string, error) {
	end := slices.Index(data, 0)
	if end == -1 {
		if len(data) > sharing.MaxTextBytes {
			return "", errClipboardTooLong
		}
		return "", errClipboardInvalid
	}
	text := make([]byte, 0, end)
	for i := 0; i < end; i++ {
		r := rune(data[i])
		if utf16.IsSurrogate(r) {
			if i+1 == end {
				return "", errClipboardInvalid
			}
			i++
			r = utf16.DecodeRune(r, rune(data[i]))
			if r == utf8.RuneError {
				return "", errClipboardInvalid
			}
		}
		text = utf8.AppendRune(text, r)
		if len(text) > sharing.MaxTextBytes {
			return "", errClipboardTooLong
		}
	}
	return string(text), nil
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
	result, _, _ := setClipboardData.Call(cfUnicodeText, block)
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
