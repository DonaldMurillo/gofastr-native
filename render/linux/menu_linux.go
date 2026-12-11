package linux

// GTK 4 application menu bar (GtkPopoverMenuBar over GIO GMenu) and
// focus-scoped keyboard shortcut dispatch (GtkEventControllerKey in the
// bubble phase so focused widgets, popovers and input methods take
// precedence).

func (w *window) menuState() menuState {
	return menuState{
		HasController: w.controller != nil,
		Closing:       w.closing,
		Busy:          w.controller != nil && w.controller.Busy() || w.frame.Busy,
		Sheet:         w.sheet != nil || w.frame.Sheet != nil,
		Present:       w.present != nil,
		Dialog:        len(w.dialogs) > 0,
		Reconciling:   w.reconciling,
	}
}

// syncAppMenu updates the main window's GtkPopoverMenuBar and its
// GSimpleAction to reflect the active screen's AppMenu and current modal
// ownership state. It hides the bar when Screen.AppMenu is empty and
// avoids rebuilding the GMenu model when only sensitivity changes.
func (w *window) syncAppMenu() {
	if w.menuBar == 0 || w.menuAction == 0 {
		return
	}
	next := projectAppMenu(w.frame, w.menuState())
	if !next.visible() {
		if w.appMenu.visible() {
			gtkPopoverMenuBarSetMenuModel(w.menuBar, 0)
		}
		gtkWidgetSetVisible(w.menuBar, false)
		gtkWidgetSetSensitive(w.menuBar, false)
		gSimpleActionSetEnabled(w.menuAction, false)
		w.appMenu = next
		return
	}
	if !w.appMenu.sameStructure(next) {
		model := buildGTKMenuModel(next)
		gtkPopoverMenuBarSetMenuModel(w.menuBar, model)
		gObjectUnref(model)
	}
	gtkWidgetSetVisible(w.menuBar, true)
	gtkWidgetSetSensitive(w.menuBar, next.Enabled)
	gSimpleActionSetEnabled(w.menuAction, next.Enabled)
	w.appMenu = next
}

// buildGTKMenuModel builds a GIO GMenu hierarchy for m. Each MenuGroup
// becomes a top-level submenu in GtkPopoverMenuBar, and each entry binds
// to win.menu with its action ID and optional GTK accelerator display hint.
func buildGTKMenuModel(m appMenu) uintptr {
	root := gMenuNew()
	for _, group := range m.Groups {
		sub := gMenuNew()
		for _, entry := range group.Entries {
			item := gMenuItemNew(escapeGTKMenuLabel(entry.Label), nil)
			// When the menu is globally enabled, omit the action binding on
			// an individually disabled entry so GTK renders it insensitive.
			if !m.Enabled || !entry.Disabled {
				gMenuItemSetActionValue(item, "win.menu", gVariantNewString(entry.ActionID))
			}
			if entry.Accel != "" {
				gMenuItemSetAttributeValue(item, "accel", gVariantNewString(entry.Accel))
			}
			gMenuAppendItem(sub, item)
			gObjectUnref(item)
		}
		gMenuAppendSubmenu(root, escapeGTKMenuLabel(group.Label), sub)
		gObjectUnref(sub)
	}
	return root
}

// activateAppMenu handles a win.menu activation from GtkPopoverMenuBar.
func (w *window) activateAppMenu(actionID string) {
	dispatchAppMenu(w.controller, w.appMenu, w.frame, actionID, w.menuState())
}

// focusContextFor classifies the current focus widget inside paneIndex's
// window so shortcut dispatch respects pane ownership, sidebar/menu-bar
// focus, and editable text-entry protection.
func (w *window) focusContextFor(paneIndex uintptr) focusContext {
	if paneIndex == paneSheet {
		if w.sheet == nil || w.sheet.win == 0 {
			return focusContext{Kind: focusNone}
		}
		focus := gtkWindowGetFocus(w.sheet.win)
		if isEditableFocus(w.sheet.pane, focus) {
			return focusContext{Kind: focusSheetEditable}
		}
		return focusContext{Kind: focusSheet}
	}
	if w.win == 0 {
		return focusContext{Kind: focusNone}
	}
	focus := gtkWindowGetFocus(w.win)
	if focus == 0 {
		return focusContext{Kind: focusNone}
	}
	if w.menuBar != 0 && inside(focus, w.menuBar) {
		return focusContext{Kind: focusMenuBar}
	}
	if w.sidebar != 0 && inside(focus, w.sidebar) {
		return focusContext{Kind: focusSidebar}
	}
	if isEditableFocus(w.main, focus) {
		return focusContext{Kind: focusEditable, PaneIndex: 0}
	}
	if w.main != nil && inside(focus, w.main.box) {
		return focusContext{Kind: focusPane, PaneIndex: 0}
	}
	return focusContext{Kind: focusWindow, PaneIndex: 0}
}

// isEditableFocus reports whether focus sits inside an editable text entry,
// search entry, or text view owned by p.
func isEditableFocus(p *pane, focus uintptr) bool {
	if p == nil || focus == 0 {
		return false
	}
	if p.list != nil && p.list.search != 0 && inside(focus, p.list.search) {
		return true
	}
	if p.form != nil {
		for _, f := range p.form.fields {
			if isEditableFieldKind(f.spec.Kind) && inside(focus, f.outer) {
				return true
			}
		}
	}
	return false
}

// handleKeyPressed runs on GtkEventControllerKey::key-pressed in the bubble
// phase after the focused widget, popovers and input method have had first
// chance at the event.
func (w *window) handleKeyPressed(keyval, keycode, state uint32, paneIndex uintptr) bool {
	switch paneIndex {
	case paneMain:
		if w.win == 0 || w.top() != w.win {
			return false
		}
	case paneSheet:
		if w.sheet == nil || w.sheet.win == 0 || w.top() != w.sheet.win {
			return false
		}
	default:
		return false
	}
	event := keyEvent{Keyval: keyval, Keycode: keycode, State: state}
	focus := w.focusContextFor(paneIndex)
	return dispatchShortcut(w.controller, w.frame, event, focus, w.menuState())
}

// handleDestroy disconnects menu and key-event handlers and clears the
// menu bar model when the main window or a sheet window is destroyed.
func (w *window) handleDestroy(widget, kind uintptr) {
	switch kind {
	case destroyMain:
		if w.win != widget {
			return
		}
		if w.keyController != 0 && w.keyHandler != 0 {
			gSignalHandlerDisconnect(w.keyController, w.keyHandler)
			w.keyHandler, w.keyController = 0, 0
		}
		if w.menuAction != 0 && w.menuActionHandler != 0 {
			gSignalHandlerDisconnect(w.menuAction, w.menuActionHandler)
			w.menuActionHandler = 0
		}
		if w.menuBar != 0 {
			gtkPopoverMenuBarSetMenuModel(w.menuBar, 0)
			w.menuBar = 0
		}
		if w.win != 0 {
			gActionMapRemoveAction(w.win, "menu")
		}
		if w.menuAction != 0 {
			gObjectUnref(w.menuAction)
			w.menuAction = 0
		}
		w.appMenu = appMenu{}
		if w.paintClock != 0 && w.paintHandler != 0 {
			gSignalHandlerDisconnect(w.paintClock, w.paintHandler)
			w.paintClock, w.paintHandler = 0, 0
		}
	case destroySheet:
		if w.sheet != nil && w.sheet.win == widget {
			disconnectSheetKey(w.sheet)
		}
	}
}

func disconnectSheetKey(ws *sheetWindow) {
	if ws != nil && ws.keyController != 0 && ws.keyHandler != 0 {
		gSignalHandlerDisconnect(ws.keyController, ws.keyHandler)
		ws.keyHandler, ws.keyController = 0, 0
	}
}
