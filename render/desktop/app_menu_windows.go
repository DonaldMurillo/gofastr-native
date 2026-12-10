package desktop

import (
	"sync"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

var (
	menuComctl32        = windows.NewLazySystemDLL("comctl32.dll")
	setMenuSubclass     = menuComctl32.NewProc("SetWindowSubclass")
	removeMenuSubclass  = menuComctl32.NewProc("RemoveWindowSubclass")
	defMenuSubclass     = menuComctl32.NewProc("DefSubclassProc")
	menuIsWindowEnabled = user32.NewProc("IsWindowEnabled")
	menuIsIconic        = user32.NewProc("IsIconic")
	menuIsZoomed        = user32.NewProc("IsZoomed")
	menuGetWindowRect   = user32.NewProc("GetWindowRect")
	menuSetWindowPos    = user32.NewProc("SetWindowPos")
	gpuMenusByHandle    sync.Map // HWND -> *gpuAppMenu
	gpuMenuSubclass     uintptr
)

func init() { gpuMenuSubclass = windows.NewCallback(gpuMenuProc) }

const (
	menuSysCommand = 0x0112 // WM_SYSCOMMAND
	menuSysKey     = 0xf100 // SC_KEYMENU
	menuNCDestroy  = 0x0082 // WM_NCDESTROY
)

// GPU actions run in Update. The native window procedure records the
// selection on the owning thread without calling the Go app in a menu loop.
type gpuAppMenu struct {
	started bool // game loop only

	hwnd     uintptr
	bar      winmenu.Menu
	pane     nativeframe.PaneView
	state    winmenu.State
	tracking bool
	syncing  bool
	sizing   bool
	pending  struct{ popup, position uintptr }
}

func (w *gpuWindow) appMenuUpdate() {
	m := &w.appMenu
	view := w.current.appMenu
	if !m.started && len(view.pane.AppMenu) == 0 {
		return
	}
	m.started = true
	var id string
	ebiten.RunOnMainThread(func() {
		if m.hwnd == 0 && len(view.pane.AppMenu) > 0 {
			m.attach(findGPUWindow())
		}
		id = m.take(view)
		m.sync(view)
	})
	if id != "" {
		view.action(view.pane.Level, id)
		w.refresh()
		ebiten.RunOnMainThread(func() { m.sync(w.current.appMenu) })
	}
}

func (w *gpuWindow) appMenuClose() {
	if w.appMenu.started {
		ebiten.RunOnMainThread(w.appMenu.detach)
	}
}

func (m *gpuAppMenu) attach(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if ok, _, _ := setMenuSubclass.Call(hwnd, gpuMenuSubclass, 0, 0); ok != 0 {
		m.hwnd = hwnd
		gpuMenusByHandle.Store(hwnd, m)
	}
}

func (m *gpuAppMenu) detach() {
	if m.hwnd != 0 {
		removeMenuSubclass.Call(m.hwnd, gpuMenuSubclass, 0)
		gpuMenusByHandle.Delete(m.hwnd)
		// DestroyWindow frees the bar still attached to the window.
		m.hwnd, m.bar = 0, winmenu.Menu{}
		m.tracking, m.pending.popup = false, 0
	}
}

func (m *gpuAppMenu) windowEnabled() bool {
	enabled, _, _ := menuIsWindowEnabled.Call(m.hwnd)
	return enabled != 0
}

func (m *gpuAppMenu) take(view screenAppMenu) string {
	if m.hwnd == 0 || m.syncing || m.tracking || m.pending.popup == 0 {
		return ""
	}
	pick := m.pending
	m.pending.popup = 0
	// The current view may have changed while Windows returned from the
	// menu loop. Resolve against its ownership and pane before dispatch.
	view.state.WindowEnabled = m.windowEnabled()
	return m.bar.Action(view.pane, pick.popup, pick.position, view.state)
}

func (m *gpuAppMenu) sync(view screenAppMenu) {
	if m.hwnd == 0 || m.syncing {
		return
	}
	m.syncing = true
	defer func() { m.syncing = false }()
	m.pane, m.state = view.pane, view.state
	m.state.WindowEnabled = m.windowEnabled()
	before := m.bar.Handle()
	var client rect
	maximized := false
	if !m.tracking && !m.bar.Matches(m.pane) && (before != 0 || len(m.pane.AppMenu) != 0) {
		iconic, _, _ := menuIsIconic.Call(m.hwnd)
		if iconic == 0 {
			client = appMenuClient(m.hwnd)
			zoomed, _, _ := menuIsZoomed.Call(m.hwnd)
			maximized = zoomed != 0
		}
	}
	// SetMenu changes the client area before we can adjust the outer window.
	// GLFW reacts to WM_SIZE immediately and can resize the window again
	// from inside SetMenu. Let it see only the settled client size.
	m.sizing = client.Bottom > 0
	m.bar.SyncWindow(m.hwnd, m.pane, m.state.Allowed() && m.state.WindowEnabled, m.tracking)
	if before != m.bar.Handle() && m.sizing && !maximized {
		preserveMenuClientHeight(m.hwnd, client.Bottom)
	}
	if m.sizing {
		m.sizing = false
		if actual := appMenuClient(m.hwnd); actual != client {
			kind := uintptr(0) // SIZE_RESTORED
			if maximized {
				kind = 2 // SIZE_MAXIMIZED
			}
			send(m.hwnd, wmSize, kind, uintptr(uint16(actual.Right))|uintptr(uint16(actual.Bottom))<<16)
		}
	}
}

func appMenuClient(hwnd uintptr) (client rect) {
	getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	return client
}

func preserveMenuClientHeight(hwnd uintptr, height int32) {
	// Windows takes the menu out of the client area, including any extra
	// rows it needs. Adjust the outer height without activating the window.
	delta := height - appMenuClient(hwnd).Bottom
	if delta == 0 {
		return
	}
	var outer rect
	if ok, _, _ := menuGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&outer))); ok != 0 {
		const flags = 0x0002 | 0x0004 | 0x0010 // NOMOVE, NOZORDER, NOACTIVATE
		menuSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(outer.Right-outer.Left), uintptr(outer.Bottom-outer.Top+delta), flags)
	}
}

func gpuMenuProc(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
	if v, ok := gpuMenusByHandle.Load(hwnd); ok {
		m := v.(*gpuAppMenu)
		switch msg {
		case menuNCDestroy:
			m.detach()
		case wmSize:
			if m.sizing {
				return 0
			}
		case menuSysCommand:
			if wparam&0xfff0 == menuSysKey && m.bar.Handle() != 0 && m.state.Allowed() && m.state.WindowEnabled {
				// GLFW suppresses SC_KEYMENU. Let Windows handle Alt and F10
				// for windows that have an active native menu bar.
				r, _, _ := defWindowProc.Call(hwnd, msg, wparam, lparam)
				return r
			}
		case winmenu.WMEnterLoop:
			if wparam == 0 && m.bar.Handle() != 0 {
				m.tracking = true
			}
		case winmenu.WMExitLoop:
			if wparam == 0 && m.tracking {
				m.tracking = false
				ebiten.ScheduleFrame()
			}
		case winmenu.WMMenuCommand:
			if !m.syncing && m.pending.popup == 0 {
				state := m.state
				state.WindowEnabled = m.windowEnabled()
				if m.bar.Action(m.pane, lparam, wparam, state) != "" {
					m.pending.popup, m.pending.position = lparam, wparam
					ebiten.ScheduleFrame()
				}
			}
			return 0
		}
	}
	r, _, _ := defMenuSubclass.Call(hwnd, msg, wparam, lparam)
	return r
}
