package winmenu

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type Menu struct {
	bar     uintptr
	key     string
	groups  []nativeui.MenuGroup
	popups  map[uintptr][]nativeui.MenuEntry
	enabled bool
}

type State struct {
	Owned, HasController, Closing, Prompt, Sheet, Busy bool
	Reconciling, WindowEnabled                         bool
}

// Pane returns the top screen in the main window, under any sheet.
func Pane(frame nativeframe.Frame) nativeframe.PaneView {
	if len(frame.Panes) == 0 {
		return nativeframe.PaneView{}
	}
	return frame.Panes[len(frame.Panes)-1]
}

func (m Menu) Handle() uintptr { return m.bar }

func (state State) Allowed() bool {
	return !state.Owned && state.HasController && !state.Closing && !state.Prompt && !state.Sheet && !state.Busy
}

// CanDispatch reports whether the current menu can run a screen action.
func (state State) CanDispatch() bool {
	return state.Allowed() && !state.Reconciling && state.WindowEnabled
}

func (m Menu) Matches(p nativeframe.PaneView) bool {
	return m.key == p.Key && slices.EqualFunc(m.groups, p.AppMenu, func(a, b nativeui.MenuGroup) bool {
		return a.Label == b.Label && slices.Equal(a.Entries, b.Entries)
	})
}

func (m Menu) Action(p nativeframe.PaneView, popup, position uintptr, state State) string {
	entries := m.popups[popup]
	if position >= uintptr(len(entries)) || !m.enabled || !state.CanDispatch() || !m.Matches(p) {
		return ""
	}
	return entries[position].ActionID
}

type menuDriver struct {
	endTracking func()
	create      func(*Menu) bool
	attach      func(uintptr) bool
	destroy     func(uintptr)
	enable      func(*Menu, bool)
	redraw      func()
}

func (m *Menu) sync(p nativeframe.PaneView, enabled, tracking bool, driver menuDriver) {
	if m.bar == 0 && len(p.AppMenu) == 0 {
		return
	}
	same := m.Matches(p)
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
		next := Menu{key: p.Key, groups: p.AppMenu}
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
