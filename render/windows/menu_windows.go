package windows

import (
	"runtime"
	"slices"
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

type appMenu struct {
	bar     uintptr
	key     string
	groups  []nativeui.MenuGroup
	popups  map[uintptr][]nativeui.MenuEntry
	enabled bool
}

func (w *window) menuPane() nativeframe.PaneView {
	if len(w.frame.Panes) == 0 {
		return nativeframe.PaneView{}
	}
	return w.frame.Panes[len(w.frame.Panes)-1]
}

func (w *window) menuAllowed() bool {
	return w.owner == nil && w.controller != nil && !w.closing && !w.menuPrompt &&
		w.frame.Sheet == nil && !w.controller.Busy()
}

func (m appMenu) matches(p nativeframe.PaneView) bool {
	return m.key == p.Key && slices.EqualFunc(m.groups, p.AppMenu, func(a, b nativeui.MenuGroup) bool {
		return a.Label == b.Label && slices.Equal(a.Entries, b.Entries)
	})
}

func (w *window) syncAppMenu() {
	if w.owner != nil || w.closing {
		return
	}
	p := w.menuPane()
	if w.menu.bar == 0 && len(p.AppMenu) == 0 {
		return
	}
	enabled := w.menuAllowed()
	same := w.menu.matches(p)
	if same && w.menu.enabled == enabled {
		return
	}
	if w.menuTracking {
		// Win32 can dispatch work while the menu is open. End tracking
		// before changing the items or destroying a submenu in use.
		endMenu.Call()
		return
	}
	if !same {
		next := appMenu{key: p.Key, groups: p.AppMenu}
		if len(p.AppMenu) != 0 && !next.create() {
			return
		}
		if ok, _, _ := setMenu.Call(w.hwnd, next.bar); ok == 0 {
			if next.bar != 0 {
				destroyMenu.Call(next.bar)
			}
			return
		}
		if w.menu.bar != 0 {
			destroyMenu.Call(w.menu.bar)
		}
		w.menu = next
	}
	if w.menu.bar != 0 {
		w.menu.setEnabled(enabled)
	}
	drawMenuBar.Call(w.hwnd)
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
	text := wide(strings.ReplaceAll(label, "&", "&&"))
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
	entries := w.menu.popups[popup]
	if position >= uintptr(len(entries)) || !w.menu.enabled || !w.menuAllowed() ||
		w.reconciling || !isWindowEnabled(w.hwnd) || !w.menu.matches(p) {
		return
	}
	w.acting().Action(p.Level, entries[position].ActionID)
}
