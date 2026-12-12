package linux

import (
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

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
		wasVisible := w.appMenu.visible()
		w.appMenu = next
		if wasVisible {
			gtkPopoverMenuBarSetMenuModel(w.menuBar, 0)
		}
		gtkWidgetSetVisible(w.menuBar, false)
		gtkWidgetSetSensitive(w.menuBar, false)
		gSimpleActionSetEnabled(w.menuAction, false)
		return
	}
	if !w.appMenu.sameStructure(next) {
		w.menuGeneration++
		model := buildGTKMenuModel(next, w.menuGeneration)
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
// to win.menu with its model generation, action ID and optional accelerator hint.
func buildGTKMenuModel(m appMenu, generation uint64) uintptr {
	prefix := strconv.FormatUint(generation, 10) + ":"
	root := gMenuNew()
	for _, group := range m.Groups {
		sub := gMenuNew()
		for _, entry := range group.Entries {
			item := gMenuItemNew(escapeGTKMenuLabel(entry.Label), nil)
			// When the menu is globally enabled, omit the action binding on
			// an individually disabled entry so GTK renders it insensitive.
			if !m.Enabled || !entry.Disabled {
				gMenuItemSetActionValue(item, "win.menu", gVariantNewString(prefix+entry.ActionID))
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
func (w *window) activateAppMenu(target string) {
	generation, actionID, ok := strings.Cut(target, ":")
	if !ok || generation != strconv.FormatUint(w.menuGeneration, 10) {
		return
	}
	if dispatchAppMenu(w.controller, w.appMenu, w.frame, actionID, w.menuState()) {
		w.remaskAll()
	}
}

const preeditDataKey = "gofastr-native-preedit"

// The editable wrapper delegates input to the GtkText that receives focus.
func watchEditablePreedit(editable uintptr) {
	if text := gtkEditableGetDelegate(editable); text != 0 {
		connect(text, "preedit-changed", onPreeditChanged, 0)
	}
}

func (w *window) shortcutWindow(paneIndex uintptr) uintptr {
	if paneIndex == paneSheet && w.sheet != nil {
		return w.sheet.win
	}
	if paneIndex == paneMain {
		return w.win
	}
	return 0
}

// focusContextFor samples the active window's focus, composition and popovers.
func (w *window) focusContextFor(owner, paneIndex uintptr) focusContext {
	focus := gtkWindowGetFocus(owner)
	p := w.pane(paneIndex)
	ctx := focusContext{
		IMPreedit: focus != 0 && gObjectGetData(focus, preeditDataKey) != 0,
		PopupOpen: hasMappedPopover(owner, gtkPopoverGetType()),
	}
	switch {
	case paneIndex == paneSheet && isEditableFocus(p, focus):
		ctx.Kind = focusSheetEditable
	case paneIndex == paneSheet:
		ctx.Kind = focusSheet
	case focus == 0:
		ctx.Kind = focusNone
	case inside(focus, w.menuBar):
		ctx.Kind = focusMenuBar
	case inside(focus, w.sidebar):
		ctx.Kind = focusSidebar
	case isEditableFocus(p, focus):
		ctx.Kind = focusEditable
	case p != nil && inside(focus, p.box):
		ctx.Kind = focusPane
	default:
		ctx.Kind = focusWindow
	}
	return ctx
}

// Popovers are children of their anchor widgets. Some leave keyboard focus
// outside the popover, so inspect the mapped tree even when focus is elsewhere.
func hasMappedPopover(widget, popoverType uintptr) bool {
	if !gtkWidgetGetMapped(widget) {
		return false
	}
	if gTypeCheckInstanceIsA(widget, popoverType) {
		return true
	}
	for child := gtkWidgetGetFirstChild(widget); child != 0; child = gtkWidgetGetNextSibling(child) {
		if hasMappedPopover(child, popoverType) {
			return true
		}
	}
	return false
}

// isEditableFocus reports whether focus sits inside an editable text entry,
// search entry, or text view owned by p.
func isEditableFocus(p *pane, focus uintptr) bool {
	if p == nil || focus == 0 {
		return false
	}
	if p.list != nil && p.list.search != 0 && inside(focus, p.list.search) ||
		p.grid != nil && p.grid.search != 0 && inside(focus, p.grid.search) {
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
	owner := w.shortcutWindow(paneIndex)
	if owner == 0 || w.top() != owner {
		return false
	}
	event := keyEvent{Keyval: keyval, Keycode: keycode, State: state}
	focus := w.focusContextFor(owner, paneIndex)
	if !dispatchShortcut(w.controller, w.frame, event, focus, w.menuState()) {
		return false
	}
	w.remaskAll()
	return true
}

// findShortcut implements the capture-phase Ctrl+F fallback. A declared
// chord goes through the screen shortcut path, including its input guards.
func (w *window) findShortcut(paneIndex uintptr) bool {
	owner := w.shortcutWindow(paneIndex)
	if owner == 0 || w.top() != owner || w.closing || len(w.dialogs) != 0 {
		return false
	}
	var view nativeframe.PaneView
	if paneIndex == paneSheet && w.frame.Sheet != nil {
		view = w.frame.Sheet.Pane
	} else if paneIndex == paneMain && len(w.frame.Panes) > 0 {
		view = w.frame.Panes[0]
	}
	for _, binding := range paneShortcuts(view) {
		if binding.Shortcut.matchesKeyEvent('f', gdkControlMask) {
			return false
		}
	}
	focus := w.focusContextFor(owner, paneIndex)
	return !focus.IMPreedit && !focus.PopupOpen && findIn(w.pane(paneIndex))
}

// handleDestroy clears borrowed widget handles and releases owned references.
func (w *window) handleDestroy(widget, kind uintptr) {
	switch kind {
	case destroyMain:
		if w.win != widget {
			return
		}
		// GtkWindow has already released its child tree. GTK owns the menu
		// model and window key controller and releases both during disposal.
		w.win, w.menuBar = 0, 0
		w.main.retireMedia()
		if w.menuAction != 0 && w.menuActionHandler != 0 {
			gSignalHandlerDisconnect(w.menuAction, w.menuActionHandler)
			w.menuActionHandler = 0
		}
		if w.menuAction != 0 {
			gObjectUnref(w.menuAction)
			w.menuAction = 0
		}
		w.appMenu = appMenu{}
		w.disconnectPaint()
		w.painted = nil
	case destroySheet:
		if w.sheet != nil && w.sheet.win == widget {
			w.sheet.backAction = 0
			w.sheet.pane.retireMedia()
			w.sheet = nil
		}
	}
}
