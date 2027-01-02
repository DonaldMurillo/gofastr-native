//go:build darwin

package desktop

import (
	"fmt"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

var (
	selMainMenu               = objc.RegisterName("mainMenu")
	selSetMainMenu            = objc.RegisterName("setMainMenu:")
	selInitWithTitle          = objc.RegisterName("initWithTitle:")
	selInitWithTitleActionKey = objc.RegisterName("initWithTitle:action:keyEquivalent:")
	selSetSubmenu             = objc.RegisterName("setSubmenu:")
	selSetAutoenablesItems    = objc.RegisterName("setAutoenablesItems:")
	selSetEnabled             = objc.RegisterName("setEnabled:")
	selSetTarget              = objc.RegisterName("setTarget:")
	selAddItem                = objc.RegisterName("addItem:")
	selInsertItemAtIndex      = objc.RegisterName("insertItem:atIndex:")
	selRemoveItem             = objc.RegisterName("removeItem:")
	selNumberOfItems          = objc.RegisterName("numberOfItems")
	selItemAtIndex            = objc.RegisterName("itemAtIndex:")
	selTitle                  = objc.RegisterName("title")
	selGPUAppMenuSelected     = objc.RegisterName("gofastrGPUAppMenuSelected:")

	darwinAppMenus sync.Map // objc.ID (target) -> *gpuAppMenu
)

var registerDarwinAppMenuTargetClass = sync.OnceValues(func() (objc.Class, error) {
	methods := []objc.MethodDef{
		{
			Cmd: selGPUAppMenuSelected,
			Fn: func(self objc.ID, _ objc.SEL, sender objc.ID) {
				value, ok := darwinAppMenus.Load(self)
				if !ok {
					return
				}
				m := value.(*gpuAppMenu)
				sel, ok := m.lookupEntry(sender)
				if ok && m.state.record(sel) {
					ebiten.ScheduleFrame()
				}
			},
		},
	}
	cls, err := objc.RegisterClass("GoFastrGPUAppMenuTarget", objc.GetClass("NSObject"), nil, nil, methods)
	if err != nil {
		return 0, fmt.Errorf("desktop: register macOS menu target: %w", err)
	}
	return cls, nil
})

type gpuAppMenu struct {
	started bool // game loop only
	state   appMenuBridgeState

	mu         sync.Mutex
	target     objc.ID
	topItems   []objc.ID
	entryItems []objc.ID
	entryMeta  map[objc.ID]appMenuSelection
}

func (w *gpuWindow) appMenuUpdate() {
	m := &w.appMenu
	view := w.current.appMenu
	if !m.started && len(view.pane.AppMenu) == 0 {
		return
	}
	m.started = true
	if id := m.state.take(view); id != "" {
		view.action(view.pane.Level, id)
		w.refresh()
		w.visualDirty = true
		view = w.current.appMenu
	}
	rebuilt, enabledChanged, paneKey, groups, enabled := m.state.syncPlan(view)
	if !rebuilt && !enabledChanged {
		return
	}
	ebiten.RunOnMainThread(func() {
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
		defer pool.Send(selDrainPool)
		if rebuilt {
			m.rebuildOnMainThread(paneKey, groups, enabled)
			return
		}
		m.setEnabledOnMainThread(enabled)
	})
}

func (w *gpuWindow) appMenuClose() {
	if !w.appMenu.started {
		return
	}
	w.appMenu.state.reset()
	ebiten.RunOnMainThread(func() {
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
		defer pool.Send(selDrainPool)
		w.appMenu.detachOnMainThread()
	})
}

func (m *gpuAppMenu) lookupEntry(item objc.ID) (appMenuSelection, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sel, ok := m.entryMeta[item]
	return sel, ok
}

func (m *gpuAppMenu) ensureTargetOnMainThread() objc.ID {
	m.mu.Lock()
	target := m.target
	m.mu.Unlock()
	if target != 0 {
		return target
	}
	cls, err := registerDarwinAppMenuTargetClass()
	if err != nil || cls == 0 {
		return 0
	}
	target = objc.ID(cls).Send(selAlloc).Send(selInit)
	if target == 0 {
		return 0
	}
	m.mu.Lock()
	m.target = target
	m.mu.Unlock()
	darwinAppMenus.Store(target, m)
	return target
}

func (m *gpuAppMenu) rebuildOnMainThread(paneKey string, groups []nativeui.MenuGroup, enabled bool) {
	mainMenu := darwinMainMenuOnMainThread()
	m.clearItemsOnMainThread(mainMenu)
	if mainMenu == 0 || len(groups) == 0 {
		return
	}
	target := m.ensureTargetOnMainThread()
	if target == 0 {
		return
	}
	insertAt := darwinAppMenuInsertIndex(mainMenu)
	topItems := make([]objc.ID, 0, len(groups))
	entryItems := make([]objc.ID, 0)
	entryMeta := make(map[objc.ID]appMenuSelection)

	menuClass := objc.GetClass("NSMenu")
	itemClass := objc.GetClass("NSMenuItem")
	if menuClass == 0 || itemClass == 0 {
		return
	}
	emptyKey := axString("")
	for _, group := range groups {
		topItem := objc.ID(itemClass).Send(selAlloc).Send(selInitWithTitleActionKey, axString(group.Label), uintptr(0), emptyKey)
		submenu := objc.ID(menuClass).Send(selAlloc).Send(selInitWithTitle, axString(group.Label))
		if topItem == 0 || submenu == 0 {
			if topItem != 0 {
				topItem.Send(selRelease)
			}
			if submenu != 0 {
				submenu.Send(selRelease)
			}
			continue
		}
		submenu.Send(selSetAutoenablesItems, false)
		for _, entry := range group.Entries {
			item := objc.ID(itemClass).Send(selAlloc).Send(selInitWithTitleActionKey, axString(entry.Label), uintptr(selGPUAppMenuSelected), emptyKey)
			if item == 0 {
				continue
			}
			item.Send(selSetTarget, target)
			item.Send(selSetEnabled, enabled)
			submenu.Send(selAddItem, item)
			entryItems = append(entryItems, item)
			entryMeta[item] = appMenuSelection{paneKey: paneKey, actionID: entry.ActionID}
		}
		topItem.Send(selSetSubmenu, submenu)
		submenu.Send(selRelease)
		mainMenu.Send(selInsertItemAtIndex, topItem, insertAt)
		insertAt++
		topItems = append(topItems, topItem)
	}

	m.mu.Lock()
	m.topItems = topItems
	m.entryItems = entryItems
	m.entryMeta = entryMeta
	m.mu.Unlock()
}

func (m *gpuAppMenu) setEnabledOnMainThread(enabled bool) {
	m.mu.Lock()
	items := append([]objc.ID(nil), m.entryItems...)
	m.mu.Unlock()
	for _, item := range items {
		if item != 0 {
			item.Send(selSetEnabled, enabled)
		}
	}
}

func (m *gpuAppMenu) clearItemsOnMainThread(mainMenu objc.ID) {
	m.mu.Lock()
	topItems := m.topItems
	entryItems := m.entryItems
	m.topItems = nil
	m.entryItems = nil
	m.entryMeta = nil
	m.mu.Unlock()

	for _, item := range entryItems {
		if item != 0 {
			item.Send(selSetTarget, objc.ID(0))
			item.Send(selRelease)
		}
	}
	for _, top := range topItems {
		if top != 0 {
			if mainMenu != 0 {
				mainMenu.Send(selRemoveItem, top)
			}
			top.Send(selRelease)
		}
	}
}

func (m *gpuAppMenu) detachOnMainThread() {
	m.clearItemsOnMainThread(darwinMainMenuOnMainThread())
	m.mu.Lock()
	target := m.target
	m.target = 0
	m.mu.Unlock()
	if target != 0 {
		darwinAppMenus.Delete(target)
		target.Send(selRelease)
	}
}

func darwinMainMenuOnMainThread() objc.ID {
	nsApp := objc.GetClass("NSApplication")
	if nsApp == 0 {
		return 0
	}
	app := objc.ID(nsApp).Send(selSharedApplication)
	if app == 0 {
		return 0
	}
	mainMenu := app.Send(selMainMenu)
	if mainMenu != 0 {
		return mainMenu
	}
	menuClass := objc.GetClass("NSMenu")
	if menuClass == 0 {
		return 0
	}
	mainMenu = objc.ID(menuClass).Send(selAlloc).Send(selInit)
	if mainMenu == 0 {
		return 0
	}
	app.Send(selSetMainMenu, mainMenu)
	mainMenu.Send(selRelease)
	return app.Send(selMainMenu)
}

func darwinAppMenuInsertIndex(mainMenu objc.ID) int {
	count := objc.Send[int](mainMenu, selNumberOfItems)
	if count <= 0 {
		return 0
	}
	selSubmenu := objc.RegisterName("submenu")
	for i := 1; i < count; i++ {
		item := mainMenu.Send(selItemAtIndex, i)
		if item == 0 {
			continue
		}
		if title, ok := axGoString(item.Send(selTitle)); ok && (title == "Window" || title == "Help") {
			return i
		}
		if sub := item.Send(selSubmenu); sub != 0 {
			if title, ok := axGoString(sub.Send(selTitle)); ok && (title == "Window" || title == "Help") {
				return i
			}
		}
	}
	return count
}
