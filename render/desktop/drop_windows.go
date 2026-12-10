package desktop

import (
	"image"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

const (
	wmDropFiles  = 0x0233
	wmNCDestroy  = 0x0082
	dropSubclass = 1
)

var (
	dropShell          = windows.NewLazySystemDLL("shell32.dll")
	dragQueryPoint     = dropShell.NewProc("DragQueryPoint")
	dragQueryFile      = dropShell.NewProc("DragQueryFileW")
	dragFinish         = dropShell.NewProc("DragFinish")
	dropControls       = windows.NewLazySystemDLL("comctl32.dll")
	setDropSubclass    = dropControls.NewProc("SetWindowSubclass")
	removeDropSubclass = dropControls.NewProc("RemoveWindowSubclass")
	defDropSubclass    = dropControls.NewProc("DefSubclassProc")
	dropWindows        sync.Map // HWND -> *fileDropHost
)

var platformFileDropsAvailable = sync.OnceValue(func() bool {
	for _, proc := range []*windows.LazyProc{
		setDropSubclass, removeDropSubclass, defDropSubclass, dragQueryFile, dragQueryPoint, dragFinish,
	} {
		if proc.Find() != nil {
			return false
		}
	}
	return true
})

type droppedFile struct {
	drop func(string)
	path string
}

// fileDropHost bridges the Windows message thread and the GPU game loop.
// The message thread reads the last drawn target boxes in client pixels.
// It retains at most one drop and always releases the Windows handle before
// the game loop can start an import.
type fileDropHost struct {
	hwnd uintptr
	wake func()

	mu      sync.Mutex
	areas   []fileDropArea
	pending droppedFile
}

// attach intercepts Ebitengine's existing WM_DROPFILES registration. Its
// virtual filesystem does not retain the exact native drop point or count.
func (h *fileDropHost) attach(hwnd uintptr, wake func()) {
	if ok, _, _ := setDropSubclass.Call(hwnd, dropWndProc, dropSubclass, 0); ok != 0 {
		h.hwnd, h.wake = hwnd, wake
		dropWindows.Store(hwnd, h)
	}
}

func (h *fileDropHost) close() {
	removeDropSubclass.Call(h.hwnd, dropWndProc, dropSubclass)
	dropWindows.Delete(h.hwnd)
	h.hwnd = 0
	h.mu.Lock()
	h.pending, h.areas = droppedFile{}, nil
	h.mu.Unlock()
}

var dropWndProc uintptr

func init() {
	dropWndProc = windows.NewCallback(fileDropWndProc)
}

func fileDropWndProc(hwnd, message, wparam, lparam, _, _ uintptr) uintptr {
	switch message {
	case wmDropFiles:
		if value, ok := dropWindows.Load(hwnd); ok {
			h := value.(*fileDropHost)
			if h.receive(wparam) {
				h.wake()
			}
			return 0
		}
	case wmNCDestroy:
		removeDropSubclass.Call(hwnd, dropWndProc, dropSubclass)
		dropWindows.Delete(hwnd)
	}
	result, _, _ := defDropSubclass.Call(hwnd, message, wparam, lparam)
	return result
}

func (h *fileDropHost) receive(handle uintptr) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	defer dragFinish.Call(handle)
	if h.pending.drop != nil || len(h.areas) == 0 {
		return false
	}
	var pt point
	if client, _, _ := dragQueryPoint.Call(handle, uintptr(unsafe.Pointer(&pt))); client == 0 {
		return false
	}
	at := image.Pt(int(pt.X), int(pt.Y))
	for _, area := range h.areas {
		if at.In(area.box) {
			h.pending = droppedFile{drop: area.drop, path: singleDropPath(handle)}
			return true
		}
	}
	return false
}

// singleDropPath queries exactly one path. An empty string settles the
// admitted import as failed for invalid shell input.
func singleDropPath(handle uintptr) string {
	if count, _, _ := dragQueryFile.Call(handle, 0xffffffff, 0, 0); count != 1 {
		return ""
	}
	length, _, _ := dragQueryFile.Call(handle, 0, 0, 0)
	if length == 0 || length >= 32767 {
		return ""
	}
	buf := make([]uint16, length+1)
	if n, _, _ := dragQueryFile.Call(handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n != length {
		return ""
	}
	path := windows.UTF16ToString(buf)
	if !filepath.IsAbs(path) {
		return ""
	}
	return path
}

func (h *fileDropHost) publish(areas []fileDropArea, scale dpiScale) {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.areas)
	h.areas = h.areas[:0]
	for _, area := range areas {
		h.areas = append(h.areas, fileDropArea{box: scale.rect(area.box), drop: area.drop})
	}
}

func (h *fileDropHost) take() droppedFile {
	h.mu.Lock()
	defer h.mu.Unlock()
	event := h.pending
	h.pending = droppedFile{}
	return event
}

func (w *gpuWindow) updateFileDrops() {
	if !w.current.fileDrops {
		return
	}
	if w.drops.hwnd == 0 {
		ebiten.RunOnMainThread(func() {
			if hwnd := findGPUWindow(); hwnd != 0 {
				w.drops.attach(hwnd, ebiten.ScheduleFrame)
			}
		})
	}
	if event := w.drops.take(); event.drop != nil && w.openChoice == "" && w.openMenu == "" {
		event.drop(event.path)
	}
}

func (w *gpuWindow) publishFileDrops() {
	if w.drops.hwnd != 0 {
		areas := w.scene.fileDrops
		if w.openChoice != "" || w.openMenu != "" {
			areas = nil
		}
		w.drops.publish(areas, w.deviceScale)
	}
}

func (w *gpuWindow) closeFileDrops() {
	if w.drops.hwnd != 0 {
		ebiten.RunOnMainThread(w.drops.close)
	}
}
