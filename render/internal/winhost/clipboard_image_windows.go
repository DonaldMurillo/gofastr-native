package winhost

import (
	"errors"
	"sync"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

var (
	clipboardForeground     = user32.NewProc("GetForegroundWindow")
	registerClipboardFormat = user32.NewProc("RegisterClipboardFormatW")
	clipboardPNGFormat      = sync.OnceValue(func() uintptr {
		name, _ := windows.UTF16PtrFromString("PNG")
		format, _, _ := registerClipboardFormat.Call(uintptr(unsafe.Pointer(name)))
		return format
	})

	errClipboardBackground = errors.New("Activate the app window to access clipboard images.")
	errClipboardNoPNG      = errors.New("The clipboard contains no PNG image.")
	errClipboardPNGRead    = errors.New("Could not read the clipboard image.")
	errClipboardPNGInvalid = errors.New("The clipboard image is invalid or exceeds the PNG limits.")
	errClipboardPNGWrite   = errors.New("Could not copy the image to the clipboard.")
)

// pngClipboard owns one access at a time on the window thread. The clipboard
// calls are injectable so tests can use local global-memory blocks.
type pngClipboard struct {
	checkOwner func(uintptr) error
	open       func(uintptr) bool
	close      func()
	available  func() bool
	get        func() uintptr
	empty      func() bool
	set        func(uintptr) bool
}

func windowsPNGClipboard(format uintptr) pngClipboard {
	return pngClipboard{
		checkOwner: checkClipboardImageOwner,
		open: func(hwnd uintptr) bool {
			ok, _, _ := openClipboard.Call(hwnd)
			return ok != 0
		},
		close: func() { closeClipboard.Call() },
		available: func() bool {
			ok, _, _ := clipboardFormatAvailable.Call(format)
			return ok != 0
		},
		get: func() uintptr {
			block, _, _ := getClipboardData.Call(format)
			return block
		},
		empty: func() bool {
			ok, _, _ := emptyClipboard.Call()
			return ok != 0
		},
		set: func(block uintptr) bool {
			result, _, _ := setClipboardData.Call(format, block)
			return result != 0
		},
	}
}

func checkClipboardImageOwner(hwnd uintptr) error {
	thread, _, _ := windowThread.Call(hwnd, 0)
	if hwnd == 0 || thread != uintptr(windows.GetCurrentThreadId()) {
		return errClipboardOwner
	}
	foreground, _, _ := clipboardForeground.Call()
	if hwnd != foreground {
		return errClipboardBackground
	}
	return nil
}

func (clipboard pngClipboard) read(hwnd uintptr) nativeui.ServiceResult {
	data, err := clipboard.readBytes(hwnd)
	if err != nil {
		return clipboardImageFailure(err)
	}
	image, err := sharing.ParseClipboardPNG(data)
	if err != nil {
		return clipboardImageFailure(errClipboardPNGInvalid)
	}
	// GetClipboardData can dispatch a delayed rendering message to the
	// clipboard owner. Confirm our own window still owns the foreground.
	if err := clipboard.checkOwner(hwnd); err != nil {
		return clipboardImageFailure(err)
	}
	return nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Message:   "Read a PNG image from the clipboard.",
		Clipboard: &sharing.ClipboardResult{Image: &image},
	}
}

func (clipboard pngClipboard) readBytes(hwnd uintptr) ([]byte, error) {
	if err := clipboard.checkOwner(hwnd); err != nil {
		return nil, err
	}
	if !clipboard.open(hwnd) {
		return nil, errClipboardOpen
	}
	defer clipboard.close()
	if !clipboard.available() {
		return nil, errClipboardNoPNG
	}
	block := clipboard.get()
	if block == 0 {
		return nil, errClipboardPNGRead
	}
	size, _, _ := globalSize.Call(block)
	if size == 0 {
		return nil, errClipboardPNGRead
	}
	// GlobalSize can include allocation padding. A PNG must end within
	// the byte limit. Never copy more than that limit from the block.
	data := make([]byte, min(size, sharing.MaxImageBytes))
	address, _, _ := globalLock.Call(block)
	if address == 0 {
		return nil, errClipboardPNGRead
	}
	defer globalUnlock.Call(block)
	var read uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), address, &data[0], uintptr(len(data)), &read); err != nil || read != uintptr(len(data)) {
		return nil, errClipboardPNGRead
	}
	return data, nil
}

func (clipboard pngClipboard) write(hwnd uintptr, image sharing.ClipboardImage) nativeui.ServiceResult {
	if image.Validate() != nil {
		return clipboardImageFailure(errClipboardPNGInvalid)
	}
	block := allocClipboardPNG(image.Data)
	if block == 0 {
		return clipboardImageFailure(errClipboardPNGWrite)
	}
	defer func() {
		if block != 0 {
			globalFree.Call(block)
		}
	}()
	if err := clipboard.checkOwner(hwnd); err != nil {
		return clipboardImageFailure(err)
	}
	if !clipboard.open(hwnd) {
		return clipboardImageFailure(errClipboardOpen)
	}
	defer clipboard.close()
	if !clipboard.empty() {
		return clipboardImageFailure(errClipboardPNGWrite)
	}
	if err := clipboard.checkOwner(hwnd); err != nil {
		return clipboardImageFailure(err)
	}
	if !clipboard.set(block) {
		return clipboardImageFailure(errClipboardPNGWrite)
	}
	block = 0 // The clipboard owns the allocation after SetClipboardData succeeds.
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Copied the PNG image to the clipboard."}
}

func allocClipboardPNG(data []byte) uintptr {
	size := uintptr(len(data))
	block, _, _ := globalAlloc.Call(0x42, size) // GMEM_MOVEABLE | GMEM_ZEROINIT
	if block == 0 {
		return 0
	}
	address, _, _ := globalLock.Call(block)
	if address == 0 {
		globalFree.Call(block)
		return 0
	}
	var written uintptr
	err := windows.WriteProcessMemory(windows.CurrentProcess(), address, &data[0], size, &written)
	globalUnlock.Call(block)
	if err != nil || written != size {
		globalFree.Call(block)
		return 0
	}
	return block
}

func clipboardImageFailure(err error) nativeui.ServiceResult {
	status := nativeui.EffectFailed
	switch err {
	case errClipboardOwner, errClipboardNoPNG:
		status = nativeui.EffectUnsupported
	case errClipboardBackground:
		status = nativeui.EffectDenied
	}
	return nativeui.ServiceResult{Status: status, Message: err.Error()}
}
