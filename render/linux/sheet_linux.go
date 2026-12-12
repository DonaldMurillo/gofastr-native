package linux

import "reflect"

// A sheet is a modal GtkWindow over the app's window, which stays drawn
// behind it with its sidebar disabled. libadwaita's AdwDialog would be
// the GNOME widget for it, but the renderer uses GTK alone. The sheet's
// accessible role is dialog. It has its own header bar, following the
// GNOME HIG for dialogs: at the start Back, while the sheet has a screen
// of its own to go back to, and the Dismiss button (Cancel for a form,
// Close otherwise); at the end the screen's actions, the primary one as
// the suggested action. Under it the screen is drawn with the same code
// as the window's, and a status line.
//
// Escape, Dismiss and the window's close request all close the sheet
// through the controller, which asks first when the sheet's form has
// unsaved changes. Alt+Left goes back within the sheet. Ctrl+F focuses
// its search entry when the screen leaves the chord unclaimed.

// sheetWindow is the sheet on screen.
type sheetWindow struct {
	id                                  uint64
	win, back, dismiss, actions, status uintptr
	backAction                          uintptr // borrowed from the sheet's action group
	// primary is the suggested action's button, or 0.
	primary uintptr
	pane    *pane
	// shown is the sheet last drawn, or nil before the first draw.
	shown *sheet
}

// updateSheet opens, draws or closes the sheet to match s.
func (w *window) updateSheet(s *sheet, status string) {
	if s == nil {
		if ws := w.sheet; ws != nil {
			w.teardownPane(ws.pane)
			ws.backAction = 0
			w.sheet = nil
			if w.services != nil {
				w.services.cancelOwner(ws.win)
			}
			if w.files != nil {
				w.files.ownerLost(fileOwner{sheet: true, id: ws.id})
			}
			gtkWindowDestroy(ws.win)
			gtkWindowPresent(w.win)
		}
		return
	}
	opening := w.sheet == nil
	if opening && !w.openSheet() {
		return
	}
	ws := w.sheet
	gtkWindowSetTitle(ws.win, s.Title)
	gtkWidgetSetVisible(ws.back, s.Back)
	gSimpleActionSetEnabled(ws.backAction, s.Back)
	gtkButtonSetLabel(ws.dismiss, s.Dismiss)
	if ws.shown == nil || !reflect.DeepEqual(s.Buttons, ws.shown.Buttons) || !reflect.DeepEqual(s.Menu, ws.shown.Menu) {
		// The suggested action is the sheet's default, so Enter in a
		// one-line field runs it, as in a GNOME dialog.
		ws.primary = setActions(ws.actions, "win.run", s.Buttons, s.Menu)
		gtkWindowSetDefaultWidget(ws.win, ws.primary)
	}
	// A sheet without a list or form focuses its suggested action, else
	// Back or the dismiss button, rather than its first selectable text.
	back := ws.dismiss
	switch {
	case ws.primary != 0:
		back = ws.primary
	case s.Back:
		back = ws.back
	}
	w.drawPane(ws.pane, s.Content, ws.win, back)
	gtkLabelSetText(ws.status, status)
	gtkWidgetSetVisible(ws.status, status != "")
	ws.shown = s
	if opening {
		gtkWindowPresent(ws.win)
	}
}

// openSheet makes the sheet window, or alerts and returns false.
func (w *window) openSheet() bool {
	win := newDialogWindow("dialog")
	if win == 0 {
		w.Alert("This screen could not open: GTK has no dialog role.")
		return false
	}
	gtkWindowSetModal(win, true)
	gtkWindowSetTransientFor(win, w.win)
	gtkWindowSetDestroyWithParent(win, true)
	gtkAccessibleUpdateFlag(win, accessibleModal, 1, -1)
	gtkWindowSetDefaultSize(win, 560, 560)
	w.connect(win, "close-request", onDialogClose, closeSheet)
	w.connect(win, "hide", onWindowHide, 0)
	w.connect(win, "notify::is-active", onWindowActive, 0)
	w.connect(win, "destroy", onDestroy, destroySheet)

	w.nextSheetID++
	ws := &sheetWindow{id: w.nextSheetID, win: win}
	header := gtkHeaderBarNew()
	// Dismiss and Escape close the sheet, so it has no close button.
	gtkHeaderBarSetShowTitleButtons(header, false)
	ws.back = gtkButtonNewFromIconName(IconBack)
	label(ws.back, "Back")
	gtkActionableSetActionName(ws.back, "win.back")
	gtkHeaderBarPackStart(header, ws.back)
	ws.dismiss = gtkButtonNewWithLabel("Close")
	w.connect(ws.dismiss, "clicked", onClicked, clickDismiss)
	gtkHeaderBarPackStart(header, ws.dismiss)
	ws.actions = gtkBoxNew(orientationHorizontal, 6)
	gtkHeaderBarPackEnd(header, ws.actions)
	gtkWindowSetTitlebar(win, header)

	// The header bar's buttons use the same action names as the main
	// window's, from an action group of the sheet's own.
	group := gSimpleActionGroupNew()
	ws.backAction = gSimpleActionNew("back", 0)
	w.connect(ws.backAction, "activate", onAction, actionSheetBack)
	gActionMapAddAction(group, ws.backAction)
	gObjectUnref(ws.backAction)
	stringType := gVariantTypeNew("s")
	run := gSimpleActionNew("run", stringType)
	rowAction := gSimpleActionNew("row-action", stringType)
	gVariantTypeFree(stringType)
	w.connect(run, "activate", onAction, actionSheetRun)
	gActionMapAddAction(group, run)
	gObjectUnref(run)
	w.connect(rowAction, "activate", onAction, actionSheetRowAction)
	gActionMapAddAction(group, rowAction)
	gObjectUnref(rowAction)
	gtkWidgetInsertActionGroup(win, "win", group)
	gObjectUnref(group)

	// Capture Back and Find. Handle Escape after the focused widget,
	// giving popovers and the search entry first chance at it.
	early := gtkShortcutControllerNew()
	gtkEventControllerSetPropagationPhase(early, phaseCapture)
	addShortcut(early, "<Alt>Left", shortcutSheetBack)
	addShortcut(early, "<Control>f", shortcutSheetFind)
	gtkWidgetAddController(win, early)
	late := gtkShortcutControllerNew()
	addShortcut(late, "Escape", shortcutSheetEscape)
	gtkWidgetAddController(win, late)

	keys := gtkEventControllerKeyNew()
	gtkEventControllerSetPropagationPhase(keys, phaseBubble)
	w.connect(keys, "key-pressed", onKeyPressed, paneSheet)
	gtkWidgetAddController(win, keys)

	outer := gtkBoxNew(orientationVertical, 0)
	ws.pane = &pane{index: paneSheet, box: gtkBoxNew(orientationVertical, 12)}
	gtkWidgetSetVexpand(ws.pane.box, true)
	gtkBoxAppend(outer, ws.pane.box)
	ws.status = statusLine()
	gtkBoxAppend(outer, ws.status)
	gtkWindowSetChild(win, outer)
	w.sheet = ws
	return true
}

// sheetBack goes back within the sheet, for its Back button and
// Alt+Left.
func (w *window) sheetBack() bool {
	if w.sheet == nil || w.sheet.shown == nil || !w.sheet.shown.Back {
		return false
	}
	w.controller.Back()
	return true
}
