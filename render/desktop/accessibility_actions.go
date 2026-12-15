//go:build windows || darwin || linux

package desktop

// Actions assistive technology asks for (press, toggle, set text, select,
// focus), shared by the platform bridges. A bridge records each request
// as an accPending from its own thread, wakes the window, and runs the
// queue on the UI thread from Update through the same code paths as
// keyboard input.

type accPending struct {
	verb  string // one of the cases in accActions.run
	key   string
	row   int
	rowID string
	end   int // edittext: replace runes [row, end) with text
	text  string
	value float64
}

type accActions struct {
	Wake      func()
	Invoke    func(key string)
	MenuItem  func(key string, index int)
	MenuFocus func(key string, index int)
	SetMenu   func(key string, expanded bool)
	Toggle    func(key string)
	SetText   func(key, value string)
	EditText  func(key string, start, end int, insert string)
	Select    func(key string, row int)
	SelectID  func(key, id string, focus bool)
	SetFocus  func(key string)
	SetRange  func(key string, value float64)
}

// run performs one queued action. Call it on the UI thread.
func (a accActions) run(it accPending) {
	switch it.verb {
	case "invoke":
		if a.Invoke != nil {
			a.Invoke(it.key)
		}
	case "menu-item":
		if a.MenuItem != nil {
			a.MenuItem(it.key, it.row)
		}
	case "menu-focus":
		if a.MenuFocus != nil {
			a.MenuFocus(it.key, it.row)
		}
	case "expand", "collapse":
		if a.SetMenu != nil {
			a.SetMenu(it.key, it.verb == "expand")
		}
	case "toggle":
		if a.Toggle != nil {
			a.Toggle(it.key)
		}
	case "settext":
		if a.SetText != nil {
			a.SetText(it.key, it.text)
		}
	case "edittext":
		if a.EditText != nil {
			a.EditText(it.key, it.row, it.end, it.text)
		}
	case "select":
		if it.rowID != "" && a.SelectID != nil {
			a.SelectID(it.key, it.rowID, false)
		} else if a.Select != nil {
			a.Select(it.key, it.row)
		}
	case "focus":
		if it.rowID != "" && a.SelectID != nil {
			a.SelectID(it.key, it.rowID, true)
		} else if a.SetFocus != nil {
			a.SetFocus(it.key)
		}
	case "setrange":
		if a.SetRange != nil {
			a.SetRange(it.key, it.value)
		}
	}
}

func (w *gpuWindow) accessibleControl(key string) (placedNode, bool) {
	item, ok := w.scene.find(key)
	if dialog, shown := w.scene.topDialog(); shown && item.dialog != dialog.node.key {
		return placedNode{}, false
	}
	return item, ok
}

// accDefaultActions maps accessibility actions to the renderer's input paths.
// They run on the UI thread from Update.
func (w *gpuWindow) accDefaultActions() accActions {
	return accActions{
		Wake: func() {
			select {
			case w.accessibilityWake <- struct{}{}:
			default:
			}
		},
		Invoke: func(key string) {
			if w.viewAccAct(key) {
				return
			}
			item, ok := w.accessibleControl(key)
			if !ok {
				return
			}
			w.confirmInput()
			switch item.node.kind {
			case buttonNode:
				w.press(item)
			case menuNode:
				if w.openMenu == key {
					w.openMenu = ""
				} else {
					w.openMenuList(item)
				}
			case choiceNode:
				c := item.node.value.(Choice)
				if len(c.Options) > 0 {
					w.scene.focus = key
					w.changeChoice(item, (max(0, c.Selected)+1)%len(c.Options))
				}
			case detailNode:
				if d := item.node.value.(Detail); d.Copy != "" {
					w.scene.focus = key
					w.copyMessage(d.Copy)
				}
			}
		},
		MenuItem: func(key string, index int) {
			item, ok := w.accessibleControl(key)
			if ok && item.node.kind == menuNode && w.openMenu == key {
				w.openMenu = ""
				w.pickMenu(item, index)
			}
		},
		MenuFocus: func(key string, index int) {
			item, ok := w.accessibleControl(key)
			if ok && item.node.kind == menuNode && w.openMenu == key {
				menu := item.node.value.(Menu)
				if index >= 0 && index < len(menu.Items) && menu.Items[index].enabled() {
					item.state.menu = index
				}
			}
		},
		SetMenu: func(key string, expanded bool) {
			item, ok := w.accessibleControl(key)
			if !ok || item.node.kind != menuNode {
				return
			}
			if expanded && w.openMenu != key {
				w.confirmInput()
				w.openMenuList(item)
			} else if !expanded && w.openMenu == key {
				w.openMenu = ""
			}
		},
		Toggle: func(key string) {
			if w.viewAccAct(key) {
				return
			}
			if item, ok := w.accessibleControl(key); ok {
				w.pressToggle(item)
			}
		},
		SetText: func(key, value string) {
			if w.viewAccSetText(key, value) {
				return
			}
			item, ok := w.accessibleControl(key)
			if !ok {
				return
			}
			if f, ok := item.node.value.(Field); ok && f.editable() {
				w.confirmInput()
				w.scene.focus = key
				if f.secure {
					value = cleanInput(value, false)
				}
				f.Change(value)
				w.refresh()
			}
		},
		EditText: func(key string, start, end int, insert string) {
			item, ok := w.accessibleControl(key)
			if !ok {
				return
			}
			if f, ok := item.node.value.(Field); ok && f.editable() && !f.secure {
				w.confirmInput()
				w.scene.focus = key
				f.Change(accSplice(f.Value, start, end, insert))
				w.refresh()
			}
		},
		Select: func(key string, row int) {
			if item, ok := w.accessibleControl(key); ok {
				w.confirmInput()
				w.openChoice, w.openMenu = "", ""
				if item.node.kind == tabsNode {
					w.scene.focus = key
					w.selectTab(item, row)
				} else if item.node.kind == tableNode {
					w.selectRow(item, row)
				}
			}
		},
		SelectID: func(key, id string, focus bool) {
			w.confirmInput()
			item, ok := w.accessibleControl(key)
			if !ok || item.node.rowID == nil {
				return
			}
			for row := range item.node.value.(Table).Count {
				if item.node.rowID(row) == id {
					if !item.canSelectRow(row) {
						return // a disabled row takes neither selection nor focus
					}
					w.openChoice, w.openMenu = "", ""
					// A shared table takes focus with its selection, so
					// Enter opens the row a client selected.
					if focus || item.node.table != nil {
						w.scene.focus = key
					}
					w.selectRow(item, row)
					return
				}
			}
		},
		SetRange: func(key string, value float64) {
			if w.viewAccSetRange(key, value) {
				return
			}
			if item, ok := w.accessibleControl(key); ok && item.node.kind == sliderNode {
				w.confirmInput()
				w.setSlider(item, value)
			}
		},
		SetFocus: func(key string) {
			w.confirmInput()
			if item, it, ok := w.viewAccessible(key); ok {
				if item.state.view.targetable(it) {
					item.state.view.focus = it.key
					item.state.view.reveal(it)
					w.viewMoved(item.state.view)
					w.scene.request(item.node.key)
				}
				return
			}
			if item, ok := w.accessibleControl(key); ok && item.focusable() {
				if key != w.openMenu {
					w.openMenu = ""
				}
				if key != w.openChoice {
					w.openChoice = ""
				}
				w.scene.request(key)
			}
		},
	}
}

// accSplice replaces the runes [start, end) of text with insert. Both
// offsets are clamped to the text; an end of -1 or past the text means
// its end.
func accSplice(text string, start, end int, insert string) string {
	runes := []rune(text)
	if end < 0 || end > len(runes) {
		end = len(runes)
	}
	start = max(0, min(start, end))
	return string(runes[:start]) + insert + string(runes[end:])
}
