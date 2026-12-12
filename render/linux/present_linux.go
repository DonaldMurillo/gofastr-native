package linux

import "github.com/DonaldMurillo/gofastr-native/render/nativeframe"

// A presentation is a modal GtkWindow with the alert-dialog role over the
// top window: its title in a header bar, the message, the runtime's
// reason for refusing an earlier answer, a selection's options as check
// buttons (several) or radio buttons (one), and the choices as buttons
// along the bottom, cancel first. GtkAlertDialog cannot hold options,
// and it focuses a button even when none is the default, so the window
// builds its own dialog.
//
// Enter presses the default button, which has the focus. A presentation
// with no safe choice has no default: the focus starts on the first
// option, or nowhere, so Enter answers nothing until the person picks a
// button. Escape and the close button answer with the cancel choice, and
// a presentation that cannot be cancelled has neither.

// presentDialog is the presentation on screen. The controller is busy
// while it shows, so there is at most one.
type presentDialog struct {
	win     uintptr
	view    presentation
	options []uintptr
	answer  func(choice string, selected []string)
}

// Present shows a presentation and calls answer with the chosen button's
// ID and the selected options.
func (w *window) Present(v nativeframe.PresentView, answer func(choice string, selected []string)) {
	p := mapPresent(v)
	win := newDialogWindow("alert-dialog")
	if win == 0 {
		answer(p.Cancel, nil)
		return
	}
	gtkWindowSetModal(win, true)
	gtkWindowSetTransientFor(win, w.top())
	gtkWindowSetDestroyWithParent(win, true)
	gtkWindowSetResizable(win, false)
	gtkWindowSetDeletable(win, p.Cancellable)
	gtkAccessibleUpdateFlag(win, accessibleModal, 1, -1)
	gtkWindowSetDefaultSize(win, 420, -1)
	title := p.Title
	if title == "" {
		title = w.app.Name
	}
	gtkWindowSetTitle(win, title)
	header := gtkHeaderBarNew()
	gtkHeaderBarSetShowTitleButtons(header, p.Cancellable)
	gtkWindowSetTitlebar(win, header)
	w.connect(win, "close-request", onDialogClose, closePresent)
	escape := gtkShortcutControllerNew()
	addShortcut(escape, "Escape", shortcutPresentEscape)
	gtkWidgetAddController(win, escape)

	d := &presentDialog{win: win, view: p, answer: answer}
	body := gtkBoxNew(orientationVertical, 12)
	margins(body, 18, 18)
	if p.Message != "" {
		gtkBoxAppend(body, wrapped(p.Message))
	}
	if p.Warning != "" {
		warning := wrapped(p.Warning)
		gtkWidgetAddCSSClass(warning, "error")
		gtkBoxAppend(body, warning)
	}
	if len(p.Options) > 0 {
		options := gtkBoxNew(orientationVertical, 6)
		for i, o := range p.Options {
			option := gtkCheckButtonNewWithLabel(o.Label)
			// Check buttons in one group are radio buttons.
			if !p.Multiple && i > 0 {
				gtkCheckButtonSetGroup(option, d.options[0])
			}
			gtkCheckButtonSetActive(option, o.Picked)
			gtkWidgetSetSensitive(option, !o.Disabled)
			gtkBoxAppend(options, option)
			d.options = append(d.options, option)
		}
		gtkBoxAppend(body, options)
	}
	row := gtkBoxNew(orientationHorizontal, 6)
	gtkWidgetSetHalign(row, alignEnd)
	gtkWidgetSetMarginTop(row, 6)
	var buttons []uintptr
	for i, b := range p.Buttons {
		widget := gtkButtonNewWithLabel(b.Label)
		switch {
		case b.Destructive:
			gtkWidgetAddCSSClass(widget, "destructive-action")
		case i == p.Default && !(p.Cancellable && b.ID == p.Cancel):
			gtkWidgetAddCSSClass(widget, "suggested-action")
		}
		gtkWidgetSetSensitive(widget, !b.Disabled)
		w.connect(widget, "clicked", onClicked, clickPresent+uintptr(i))
		gtkBoxAppend(row, widget)
		buttons = append(buttons, widget)
	}
	gtkBoxAppend(body, row)
	gtkWindowSetChild(win, body)
	w.present = d
	w.remaskAll()
	w.syncAllSliders()
	w.syncAppMenu()

	button, option := p.focus()
	switch {
	case button >= 0:
		gtkWindowSetDefaultWidget(win, buttons[button])
		gtkWidgetGrabFocus(buttons[button])
	case option >= 0:
		gtkWidgetGrabFocus(d.options[option])
	}
	gtkWindowPresent(win)
	if button < 0 && option < 0 {
		// GTK focuses the first button of a window shown without a
		// focus; take it away again, so Enter answers nothing.
		post(func() {
			if w.present == d {
				gtkWindowSetFocus(win, 0)
			}
		})
	}
}

// answerPresent answers the presentation with button index, or with its
// cancel choice for -1 when it can be cancelled.
func (w *window) answerPresent(index int) {
	d := w.present
	if d == nil {
		return
	}
	var choice string
	switch {
	case index < 0 && !d.view.Cancellable:
		return
	case index < 0:
		choice = d.view.Cancel
	case index >= len(d.view.Buttons) || d.view.Buttons[index].Disabled:
		return
	default:
		choice = d.view.Buttons[index].ID
	}
	var selected []string
	for i, option := range d.options {
		if gtkCheckButtonGetActive(option) {
			selected = append(selected, d.view.Options[i].ID)
		}
	}
	w.present = nil
	gtkWindowDestroy(d.win)
	w.syncAllSliders()
	w.syncAppMenu()
	d.answer(choice, selected)
}
