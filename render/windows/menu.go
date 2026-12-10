package windows

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type appMenu struct {
	bar     uintptr
	key     string
	groups  []nativeui.MenuGroup
	popups  map[uintptr][]nativeui.MenuEntry
	enabled bool
}

type menuState struct {
	owned, hasController, closing, prompt, sheet, busy bool
	reconciling, windowEnabled                         bool
}

func (state menuState) allowed() bool {
	return !state.owned && state.hasController && !state.closing && !state.prompt && !state.sheet && !state.busy
}

func (state menuState) canDispatch() bool {
	return state.allowed() && !state.reconciling && state.windowEnabled
}

func (m appMenu) matches(p nativeframe.PaneView) bool {
	return m.key == p.Key && slices.EqualFunc(m.groups, p.AppMenu, func(a, b nativeui.MenuGroup) bool {
		return a.Label == b.Label && slices.Equal(a.Entries, b.Entries)
	})
}

func (m appMenu) action(p nativeframe.PaneView, popup, position uintptr, state menuState) string {
	entries := m.popups[popup]
	if position >= uintptr(len(entries)) || !m.enabled || !state.canDispatch() || !m.matches(p) {
		return ""
	}
	return entries[position].ActionID
}

type menuDriver struct {
	endTracking func()
	create      func(*appMenu) bool
	attach      func(uintptr) bool
	destroy     func(uintptr)
	enable      func(*appMenu, bool)
	redraw      func()
}

func (m *appMenu) sync(p nativeframe.PaneView, enabled, tracking bool, driver menuDriver) {
	if m.bar == 0 && len(p.AppMenu) == 0 {
		return
	}
	same := m.matches(p)
	if same && m.enabled == enabled {
		return
	}
	if tracking {
		// Win32 can dispatch work while a menu is open. End tracking
		// before changing the items or destroying a submenu in use.
		driver.endTracking()
		return
	}
	if !same {
		next := appMenu{key: p.Key, groups: p.AppMenu}
		if len(p.AppMenu) != 0 && !driver.create(&next) {
			return
		}
		if !driver.attach(next.bar) {
			if next.bar != 0 {
				driver.destroy(next.bar)
			}
			return
		}
		if m.bar != 0 {
			driver.destroy(m.bar)
		}
		*m = next
	}
	if m.bar != 0 {
		driver.enable(m, enabled)
	}
	driver.redraw()
}
