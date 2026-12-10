package winmenu

import (
	"runtime"
	"strings"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

const (
	WMMenuCommand = 0x0126
	WMEnterLoop   = 0x0211
	WMExitLoop    = 0x0212

	mfPopup      = 0x0010
	mfGrayed     = 0x0001
	mfByPosition = 0x0400
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	createPopupMenu = user32.NewProc("CreatePopupMenu")
	appendMenu      = user32.NewProc("AppendMenuW")
	destroyMenu     = user32.NewProc("DestroyMenu")
	createMenu      = user32.NewProc("CreateMenu")
	setMenu         = user32.NewProc("SetMenu")
	setMenuInfo     = user32.NewProc("SetMenuInfo")
	drawMenuBar     = user32.NewProc("DrawMenuBar")
	enableMenu      = user32.NewProc("EnableMenuItem")
	endMenu         = user32.NewProc("EndMenu")
)

// SyncWindow reconciles the bar on the thread that owns hwnd.
func (m *Menu) SyncWindow(hwnd uintptr, pane nativeframe.PaneView, enabled, tracking bool) {
	m.sync(pane, enabled, tracking, menuDriver{
		endTracking: func() { endMenu.Call() },
		create:      (*Menu).create,
		attach: func(bar uintptr) bool {
			ok, _, _ := setMenu.Call(hwnd, bar)
			return ok != 0
		},
		destroy: func(bar uintptr) { destroyMenu.Call(bar) },
		enable:  (*Menu).setEnabled,
		redraw:  func() { drawMenuBar.Call(hwnd) },
	})
}

// create builds a detached bar. Destroying the bar frees all appended popups.
func (m *Menu) create() (created bool) {
	bar, _, _ := createMenu.Call()
	if bar == 0 {
		return false
	}
	defer func() {
		if !created {
			destroyMenu.Call(bar)
		}
	}()
	m.bar = bar
	m.popups = make(map[uintptr][]nativeui.MenuEntry, len(m.groups))
	info := struct {
		size, mask, style, maxHeight uint32
		background                   uintptr
		helpID                       uint32
		data                         uintptr
	}{mask: 0x0010, style: 0x08000000} // MIM_STYLE, MNS_NOTIFYBYPOS
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := setMenuInfo.Call(bar, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return false
	}
	for _, group := range m.groups {
		if !m.addGroup(group) {
			return false
		}
	}
	return true
}

func (m *Menu) addGroup(group nativeui.MenuGroup) bool {
	popup, _, _ := createPopupMenu.Call()
	if popup == 0 {
		return false
	}
	if !AppendLabel(m.bar, mfPopup, popup, group.Label) {
		destroyMenu.Call(popup)
		return false
	}
	for i, entry := range group.Entries {
		if !AppendLabel(popup, 0, uintptr(i+1), entry.Label) {
			return false
		}
	}
	m.popups[popup] = group.Entries
	return true
}

// AppendLabel adds literal text to a native menu.
func AppendLabel(menu, flags, item uintptr, label string) bool {
	return AppendText(menu, flags, item, strings.ReplaceAll(label, "&", "&&"))
}

// AppendText adds native menu text, including any mnemonic markers.
func AppendText(menu, flags, item uintptr, label string) bool {
	text, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return false
	}
	ok, _, _ := appendMenu.Call(menu, flags, item, uintptr(unsafe.Pointer(text)))
	runtime.KeepAlive(text)
	return ok != 0
}

func (m *Menu) setEnabled(enabled bool) {
	m.enabled = enabled
	flags := uintptr(mfByPosition)
	if !enabled {
		flags |= mfGrayed
	}
	for i := range m.groups {
		enableMenu.Call(m.bar, uintptr(i), flags)
	}
	for popup, entries := range m.popups {
		for i := range entries {
			enableMenu.Call(popup, uintptr(i), flags)
		}
	}
}
