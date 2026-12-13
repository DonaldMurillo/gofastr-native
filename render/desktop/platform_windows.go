package desktop

import (
	"os"
	"sync"
	"syscall"
	"unsafe"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

const (
	graphicsLibrary = ebiten.GraphicsLibraryDirectX
	// shortcutKey is the modifier for copy, cut, paste and select all.
	shortcutKey = ebiten.KeyControl
)

var (
	getClassName    = user32.NewProc("GetClassNameW")
	isWindowVisible = user32.NewProc("IsWindowVisible")
	enumWindows     = user32.NewProc("EnumWindows")

	commonControls       = windows.NewLazySystemDLL("comctl32.dll")
	setWindowSubclass    = commonControls.NewProc("SetWindowSubclass")
	removeWindowSubclass = commonControls.NewProc("RemoveWindowSubclass")
	defWindowSubclass    = commonControls.NewProc("DefSubclassProc")
)

var windowSubclassAvailable = sync.OnceValue(func() bool {
	return setWindowSubclass.Find() == nil && removeWindowSubclass.Find() == nil && defWindowSubclass.Find() == nil
})

// findGPUWindow locates the visible Ebitengine window in this process.
func findGPUWindow() uintptr {
	found := uintptr(0)
	enumWindows.Call(gpuWindowCallback, uintptr(unsafe.Pointer(&found)))
	return found
}

func (w *gpuWindow) windowHWND() uintptr {
	if w.ownerHWND != nil {
		return w.ownerHWND()
	}
	return findGPUWindow()
}

// runMainOrFallback runs fn on Ebitengine's main thread while RunGame is active.
// If RunGame has already exited (so ebiten.RunOnMainThread returns without
// invoking fn), fn runs directly on the caller's thread as a teardown fallback.
func runMainOrFallback(fn func()) {
	ran := false
	ebiten.RunOnMainThread(func() {
		ran = true
		fn()
	})
	if !ran {
		fn()
	}
}

var gpuWindowCallback = syscall.NewCallback(func(hwnd uintptr, target *uintptr) uintptr {
	var buf [16]uint16
	n, _, _ := getClassName.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if windows.UTF16ToString(buf[:n]) != "GLFW30" {
		return 1
	}
	var pid uint32
	getWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if int(pid) != os.Getpid() {
		return 1
	}
	if v, _, _ := isWindowVisible.Call(hwnd); v == 0 {
		return 1
	}
	*target = hwnd
	return 0
})
