package windows

import (
	"runtime"
	"strings"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	wmMenuCommand   = 0x0126
	wmEnterMenuLoop = 0x0211
	wmExitMenuLoop  = 0x0212

	mfGrayed     = 0x0001
	mfByPosition = 0x0400
)

var (
	createMenu  = user32.NewProc("CreateMenu")
	setMenu     = user32.NewProc("SetMenu")
	setMenuInfo = user32.NewProc("SetMenuInfo")
	drawMenuBar = user32.NewProc("DrawMenuBar")
	enableMenu  = user32.NewProc("EnableMenuItem")
	endMenu     = user32.NewProc("EndMenu")
)

func (w *window) menuPane() nativeframe.PaneView {
	if len(w.frame.Panes) == 0 {
		return nativeframe.PaneView{}
	}
	return w.frame.Panes[len(w.frame.Panes)-1]
}

func (w *window) menuState() menuState {
	return menuState{
		owned: w.owner != nil, hasController: w.controller != nil, closing: w.closing,
		prompt: w.menuPrompt, sheet: w.frame.Sheet != nil, busy: w.controller != nil && w.controller.Busy(),
		reconciling: w.reconciling, windowEnabled: isWindowEnabled(w.hwnd),
	}
}

func (w *window) syncAppMenu() {
	if w.owner != nil || w.closing {
		return
	}
	w.menu.sync(w.menuPane(), w.menuState().allowed(), w.menuTracking, menuDriver{
		endTracking: func() { endMenu.Call() },
		create:      (*appMenu).create,
		attach: func(bar uintptr) bool {
			ok, _, _ := setMenu.Call(w.hwnd, bar)
			return ok != 0
		},
		destroy: func(bar uintptr) { destroyMenu.Call(bar) },
		enable:  (*appMenu).setEnabled,
		redraw:  func() { drawMenuBar.Call(w.hwnd) },
	})
}

// create builds a detached bar. Destroying the bar frees all appended popups.
func (m *appMenu) create() (created bool) {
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

func (m *appMenu) addGroup(group nativeui.MenuGroup) bool {
	popup, _, _ := createPopupMenu.Call()
	if popup == 0 {
		return false
	}
	if !appendMenuLabel(m.bar, mfPopup, popup, group.Label) {
		destroyMenu.Call(popup)
		return false
	}
	for i, entry := range group.Entries {
		if !appendMenuLabel(popup, 0, uintptr(i+1), entry.Label) {
			return false
		}
	}
	m.popups[popup] = group.Entries
	return true
}

func appendMenuLabel(menu, flags, item uintptr, label string) bool {
	return appendMenuText(menu, flags, item, strings.ReplaceAll(label, "&", "&&"))
}

func appendMenuText(menu, flags, item uintptr, label string) bool {
	text := wide(label)
	ok, _, _ := appendMenu.Call(menu, flags, item, uintptr(unsafe.Pointer(text)))
	runtime.KeepAlive(text)
	return ok != 0
}

func (m *appMenu) setEnabled(enabled bool) {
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

func (w *window) menuCommand(popup, position uintptr) {
	p := w.menuPane()
	if id := w.menu.action(p, popup, position, w.menuState()); id != "" {
		w.acting().Action(p.Level, id)
	}
}
