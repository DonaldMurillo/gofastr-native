package desktop

import (
	"sync"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

const (
	wmDropFiles  = winhost.DropFilesMessage
	wmNCDestroy  = 0x0082
	dropSubclass = 1
)

var (
	dropControls       = windows.NewLazySystemDLL("comctl32.dll")
	setDropSubclass    = dropControls.NewProc("SetWindowSubclass")
	removeDropSubclass = dropControls.NewProc("RemoveWindowSubclass")
	defDropSubclass    = dropControls.NewProc("DefSubclassProc")
	dropWindows        sync.Map // HWND -> *fileDropHost
)

var platformFileDropsAvailable = sync.OnceValue(func() bool {
	for _, proc := range []*windows.LazyProc{
		setDropSubclass, removeDropSubclass, defDropSubclass,
	} {
		if proc.Find() != nil {
			return false
		}
	}
	return winhost.ShellDropsAvailable()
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
	drop := winhost.ShellDrop(handle)
	defer drop.Close()
	if h.pending.drop != nil || len(h.areas) == 0 {
		return false
	}
	at, client := drop.ClientPoint()
	if !client {
		return false
	}
	for _, area := range h.areas {
		if at.In(area.box) {
			// An empty path settles an admitted GPU import as failed.
			h.pending = droppedFile{drop: area.drop, path: drop.SinglePath()}
			return true
		}
	}
	return false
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
