package windows

import (
	"fmt"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// A sheet is a modal dialog window owned by the app's window. It shows
// one screen with a button row at the bottom: Back, the screen's
// actions, the primary action, and Cancel or Close. The app's window is
// disabled while it is open.

const (
	sheetWidthEP  = 560
	sheetHeightEP = 600
)

// updateSheet opens, updates or closes the sheet window to match view.
func (w *window) updateSheet(view *nativeframe.SheetView, status string) {
	if view == nil {
		if s := w.sheet; s != nil {
			w.sheet = nil
			enableWindow.Call(w.hwnd, 1)
			s.closing = true
			s.destroy()
			if item := w.mediaItem(w.sheetFocus); item != nil && isVisible(item.hwnd) {
				setFocus.Call(item.hwnd)
			} else if len(w.frame.Panes) > 0 {
				w.focusPane(w.panes[len(w.frame.Panes)-1])
			}
		}
		if !w.frame.Busy {
			w.sheetFocus = 0
		}
		return
	}
	if w.sheet != nil {
		w.sheet.showSheet(*view, status)
		return
	}
	instance, err := moduleHandle()
	var s *window
	if err == nil {
		s, err = newTopLevel(w.app, w, instance, 0)
	}
	if err != nil {
		w.Alert("This screen could not open: " + err.Error())
		return
	}
	s.controller = w.controller
	area := screenRect(w.hwnd)
	width, height := s.px(sheetWidthEP), s.px(sheetHeightEP)
	x, y := int(area.Left)+(area.width()-width)/2, int(area.Top)+(area.height()-height)/2
	setWindowPos.Call(s.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x0004|0x0010) // NOZORDER|NOACTIVATE
	w.sheet = s
	enableWindow.Call(w.hwnd, 0)
	s.showSheet(*view, status)
	showWindow.Call(s.hwnd, 1) // SW_SHOWNORMAL
	s.focusPane(s.panes[0])
}

// showSheet draws the sheet's screen. Its actions move to the button
// row, where a dialog has them.
func (w *window) showSheet(view nativeframe.SheetView, status string) {
	pane := view.Pane
	var actions []nativeframe.ActionView
	var primary *nativeframe.ActionView
	for _, command := range pane.Commands {
		if command.Primary && primary == nil {
			copied := command
			primary = &copied
			continue
		}
		actions = append(actions, command)
	}
	actions = append(actions, pane.More...)
	if pane.Primary != nil {
		primary = pane.Primary
	}
	back := pane.CanGoBack
	pane.Commands, pane.More, pane.Primary, pane.CanGoBack = nil, nil, nil, false
	key := fmt.Sprint(back, view.Dismiss, primary, actions, pane.Form != nil)
	if key != w.sheetKey {
		w.sheetKey = key
		w.makeSheetButtons(back, view.Dismiss, actions, primary, pane.Form != nil)
	}
	visible(w.status, status != "" || (w.controller != nil && w.controller.RecognizingText()))
	w.show(nativeframe.Frame{Title: pane.Heading, Panes: []nativeframe.PaneView{pane}, Status: status})
	w.layout()
	w.syncFileDrops()
}

// makeSheetButtons recreates the button row. Creation order is tab
// order: Back, the actions, the primary action, then Cancel or Close.
func (w *window) makeSheetButtons(back bool, dismiss string, actions []nativeframe.ActionView, primary *nativeframe.ActionView, form bool) {
	for _, b := range w.sheetButtons {
		w.removeButton(b)
	}
	w.sheetButtons, w.sheetDefault = nil, nil
	add := func(kind int, label, action string) *button {
		b := w.newButton(kind, 0, label, 0, action)
		visible(b.hwnd, true)
		w.sheetButtons = append(w.sheetButtons, b)
		return b
	}
	if back {
		add(kindBack, "Back", "")
	}
	for _, action := range actions {
		add(kindPlain, action.Label, action.ID)
	}
	if primary != nil {
		w.sheetDefault = add(kindAccent, primary.Label, primary.ID)
	}
	closing := add(kindDismiss, dismiss, "")
	// Return closes a screen that has nothing else to do; a form's
	// Cancel is never the default.
	if w.sheetDefault == nil && !form {
		w.sheetDefault = closing
	}
}

// layoutSheetButtons places the button row along the bottom: Back on the
// left, the rest on the right.
func (w *window) layoutSheetButtons(area rect, top int) {
	m, height := w.px(marginEP), w.px(buttonEP)
	y := top + (int(area.Bottom)-top-height)/2
	width := func(b *button) int { return max(w.px(88), w.textWidth(b.label, w.fonts.body)+w.px(24)) }
	x := int(area.Right) - m
	for i := len(w.sheetButtons) - 1; i >= 0; i-- {
		b := w.sheetButtons[i]
		if b.kind == kindBack {
			move(b.hwnd, int(area.Left)+m, y, width(b), height)
			continue
		}
		x -= width(b)
		move(b.hwnd, x, y, width(b), height)
		x -= w.px(tightEP)
	}
}

// sheetLabels are the button row's labels, for tests.
func (w *window) sheetLabels() string {
	var labels []string
	for _, b := range w.sheetButtons {
		labels = append(labels, b.label)
	}
	return strings.Join(labels, "|")
}
