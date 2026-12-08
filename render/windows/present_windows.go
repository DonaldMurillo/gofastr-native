package windows

import (
	"encoding/binary"
	"runtime"
	"slices"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Presentations: a task dialog for alerts, confirmations and single
// choices (radio buttons), and a small dialog with check boxes for
// multiple choices, which a task dialog cannot show.

var (
	dialogBoxIndirect = user32.NewProc("DialogBoxIndirectParamW")
	endDialog         = user32.NewProc("EndDialog")
	getDlgItem        = user32.NewProc("GetDlgItem")
)

const (
	idChoice = 100 // + the button's index
	idOption = 200 // + the option's index
	idCancel = 2   // IDCANCEL: Escape and the close box

	tdnCreated         = 0
	tdmEnableButton    = 0x0400 + 111
	tdmEnableRadio     = 0x0400 + 112
	tdfAllowCancel     = 0x0008
	tdfRelative        = 0x1000
	tdfNoDefaultRadio  = 0x4000
	tdfSizeToContent   = 0x01000000
	bsDefPushButton    = 0x0001
	bsAutoRadioButton  = 0x0009
	wsGroup            = 0x00020000
	bsMultiline        = 0x2000
	bsTop              = 0x0400
	dsSetFont          = 0x40
	dsModalFrame       = 0x80
	wsCaption          = 0x00C00000
	wsSysMenu          = 0x00080000
	wsPopup            = 0x80000000
	wmInitDialog       = 0x0110
	dmSetDefID         = 0x0401
	bmGetCheckDialog   = 0x00F0
	bmSetCheckDialog   = 0x00F1
	buttonClassAtom    = 0x0080
	staticClassAtom    = 0x0082
	dialogUnitsWidth   = 260
	dialogButtonWidth  = 64
	dialogButtonHeight = 14
)

// presenting is the presentation on screen. Dialogs are modal, so there
// is at most one; the callbacks below read and fill it.
var presenting *presentState

type presentState struct {
	view    nativeframe.PresentView
	choices []nativeframe.ChoiceView // the buttons, in order
	checked []bool                   // the options, for the check box dialog
	owner   uintptr                  // the window the check box dialog centers over
}

// Present shows view and calls answer with the chosen button and the
// selected options.
func (w *window) Present(view nativeframe.PresentView, answer func(choice string, selected []string)) {
	if w.present != nil {
		answer(w.present(view))
		return
	}
	state := &presentState{view: view, choices: view.Buttons}
	presenting = state
	defer func() { presenting = nil }()
	var choice string
	var selected []string
	// A task dialog always has a default button, so one with no safe
	// default uses the dialog built here, which can go without.
	if (view.Multiple && len(view.Options) > 0) || view.Default < 0 {
		choice, selected = w.checkDialog(state)
	} else {
		choice, selected = w.taskDialog(state)
	}
	answer(choice, selected)
}

// cancelChoice is the answer Escape or the close box gives.
func (s *presentState) cancelChoice() string { return s.view.Cancel }

func (w *window) taskDialog(state *presentState) (string, []string) {
	view := state.view
	var keep []*uint16
	str := func(s string) uintptr {
		if s == "" {
			return 0
		}
		p := wide(s)
		keep = append(keep, p)
		return uintptr(unsafe.Pointer(p))
	}
	var buttons, radios packed
	for i, b := range view.Buttons {
		buttons.u32(uint32(idChoice + i))
		buttons.ptr(str(b.Label))
	}
	defaultRadio := 0
	for i, option := range view.Options {
		radios.u32(uint32(idOption + i))
		radios.ptr(str(option.Label))
		if defaultRadio == 0 && slices.Contains(view.Picked, option.ID) && !option.Disabled {
			defaultRadio = idOption + i
		}
	}
	flags := uint32(tdfRelative | tdfSizeToContent)
	if view.Cancellable {
		flags |= tdfAllowCancel
	}
	if len(view.Options) > 0 && defaultRadio == 0 {
		flags |= tdfNoDefaultRadio
	}
	defaultButton := 0
	if view.Default >= 0 {
		defaultButton = idChoice + view.Default
	}
	pointer := func(p *packed) uintptr {
		if len(p.b) == 0 {
			return 0
		}
		return uintptr(unsafe.Pointer(&p.b[0]))
	}
	var config packed
	config.u32(0) // cbSize, set below
	config.ptr(w.dialogOwner())
	config.ptr(0) // hInstance
	config.u32(flags)
	config.u32(0) // common buttons
	config.ptr(str(w.app.Name))
	config.ptr(0) // main icon
	config.ptr(str(view.Title))
	config.ptr(str(view.Message))
	config.u32(uint32(len(view.Buttons)))
	config.ptr(pointer(&buttons))
	config.u32(uint32(defaultButton))
	config.u32(uint32(len(view.Options)))
	config.ptr(pointer(&radios))
	config.u32(uint32(defaultRadio))
	config.ptr(0) // verification text
	config.ptr(0) // expanded information
	config.ptr(0) // expanded control text
	config.ptr(0) // collapsed control text
	if view.Warning != "" {
		config.ptr(0xffff) // TD_WARNING_ICON, MAKEINTRESOURCE(-1): a WORD, not a pointer
	} else {
		config.ptr(0)
	}
	config.ptr(str(view.Warning)) // footer
	config.ptr(taskDialogCallback)
	config.ptr(0) // callback data
	config.u32(0) // cxWidth
	binary.LittleEndian.PutUint32(config.b, uint32(len(config.b)))

	var pressed, radio int32
	result, _, _ := taskDialogIndirect.Call(uintptr(unsafe.Pointer(&config.b[0])), uintptr(unsafe.Pointer(&pressed)), uintptr(unsafe.Pointer(&radio)), 0)
	runtime.KeepAlive(keep)
	runtime.KeepAlive(buttons.b)
	runtime.KeepAlive(radios.b)
	if result != 0 { // S_OK
		return state.cancelChoice(), nil
	}
	var selected []string
	if i := int(radio) - idOption; i >= 0 && i < len(view.Options) {
		selected = []string{view.Options[i].ID}
	}
	if i := int(pressed) - idChoice; i >= 0 && i < len(view.Buttons) {
		return view.Buttons[i].ID, selected
	}
	return state.cancelChoice(), selected
}

// taskDialogCallback disables the choices and options that are disabled
// once the dialog exists.
var taskDialogCallback = windows.NewCallback(func(hwnd, msg, wparam, lparam, data uintptr) uintptr {
	state := presenting
	if msg != tdnCreated || state == nil {
		return 0
	}
	for i, b := range state.view.Buttons {
		if b.Disabled {
			send(hwnd, tdmEnableButton, uintptr(idChoice+i), 0)
		}
	}
	for i, option := range state.view.Options {
		if option.Disabled {
			send(hwnd, tdmEnableRadio, uintptr(idOption+i), 0)
		}
	}
	return 0
})

// checkDialog shows a presentation as a dialog built in memory: a check
// box per option for a multiple choice, otherwise radio buttons in one
// group, a single tab stop that arrow keys move within. With no default
// button the focus starts off the buttons, on the first option when
// there is one, so Enter answers nothing until the person picks a
// button.
func (w *window) checkDialog(state *presentState) (string, []string) {
	view := state.view
	state.checked = make([]bool, len(view.Options))
	for i, option := range view.Options {
		state.checked[i] = slices.Contains(view.Picked, option.ID)
	}
	var t dialogTemplate
	const margin, width = 7, dialogUnitsWidth
	y := margin
	// An average character is four dialog units wide; a check box's
	// box and gap take about fourteen.
	lines := func(text string, room int) int {
		perLine := max(1, room/4)
		return max(1, (len([]rune(text))+perLine-1)/perLine)
	}
	room := width - 2*margin
	items := []dialogItem{}
	if view.Title != "" {
		items = append(items, dialogItem{class: staticClassAtom, style: ssNoPrefix, x: margin, y: y, cx: width - 2*margin, cy: 10, text: view.Title, id: 0xffff})
		y += 14
	}
	if view.Message != "" {
		h := 9 * lines(view.Message, room)
		items = append(items, dialogItem{class: staticClassAtom, style: ssNoPrefix, x: margin, y: y, cx: width - 2*margin, cy: h, text: view.Message, id: 0xffff})
		y += h + 5
	}
	if view.Warning != "" {
		h := 9 * lines(view.Warning, room)
		items = append(items, dialogItem{class: staticClassAtom, style: ssNoPrefix, x: margin, y: y, cx: width - 2*margin, cy: h, text: view.Warning, id: 0xffff})
		y += h + 5
	}
	for i, option := range view.Options {
		style := uint32(bsAutoCheckBox | bsMultiline | bsTop | wsTabStop)
		if !view.Multiple {
			style = bsAutoRadioButton | bsMultiline | bsTop
			if i == 0 {
				style |= wsGroup | wsTabStop
			}
		}
		if option.Disabled {
			style |= wsDisabled
		}
		h := 10 * lines(option.Label, room-14)
		items = append(items, dialogItem{class: buttonClassAtom, style: style, x: margin, y: y, cx: width - 2*margin, cy: h, text: option.Label, id: idOption + i})
		y += h + 2
	}
	y += 6
	// Buttons that do not fit one row wrap to more, so none overlap.
	lefts, rows := buttonRows(len(view.Buttons), width-2*margin, dialogButtonWidth, 4)
	for i, b := range view.Buttons {
		style := uint32(wsTabStop)
		if i == 0 {
			style |= wsGroup // ends the radio buttons' group
		}
		if i == view.Default {
			style |= bsDefPushButton
		}
		if b.Disabled {
			style |= wsDisabled
		}
		items = append(items, dialogItem{class: buttonClassAtom, style: style, x: margin + lefts[i], y: y + rows[i]*(dialogButtonHeight+4), cx: dialogButtonWidth, cy: dialogButtonHeight, text: b.Label, id: idChoice + i})
	}
	if len(rows) > 0 {
		y += rows[len(rows)-1] * (dialogButtonHeight + 4)
	}
	y += dialogButtonHeight + margin
	style := uint32(wsPopup | wsCaption | wsSysMenu | dsModalFrame | dsSetFont)
	t.header(style, len(items), width, y, w.app.Name)
	for _, item := range items {
		t.item(item)
	}
	state.owner = w.dialogOwner()
	result, _, _ := dialogBoxIndirect.Call(0, uintptr(unsafe.Pointer(&t.b[0])), state.owner, checkDialogProc, 0)
	runtime.KeepAlive(t.b)
	var selected []string
	for i, on := range state.checked {
		if on {
			selected = append(selected, view.Options[i].ID)
		}
	}
	if i := int(result) - idChoice; i >= 0 && i < len(view.Buttons) {
		return view.Buttons[i].ID, selected
	}
	return state.cancelChoice(), selected
}

var checkDialogProc = windows.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
	state := presenting
	if state == nil {
		return 0
	}
	switch msg {
	case wmInitDialog:
		for i, on := range state.checked {
			if on {
				item, _, _ := getDlgItem.Call(hwnd, uintptr(idOption+i))
				send(item, bmSetCheckDialog, 1, 0)
			}
		}
		noDefault := state.view.Default < 0
		if !noDefault {
			send(hwnd, dmSetDefID, uintptr(idChoice+state.view.Default), 0)
		}
		// Center over the window that asked, as a task dialog does.
		over, area := screenRect(state.owner), screenRect(hwnd)
		x, y := int(over.Left)+(over.width()-area.width())/2, int(over.Top)+(over.height()-area.height())/2
		setWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), 0, 0, 0x0001|0x0004|0x0010) // NOSIZE|NOZORDER|NOACTIVATE
		if noDefault {
			setFocus.Call(hwnd)
			return 0 // the focus is set
		}
		return 1
	case wmCommand:
		id := int(wparam & 0xffff)
		if id == idCancel && !state.view.Cancellable {
			return 1
		}
		if id == idCancel || (id >= idChoice && id < idChoice+len(state.view.Buttons)) {
			for i := range state.checked {
				item, _, _ := getDlgItem.Call(hwnd, uintptr(idOption+i))
				state.checked[i] = send(item, bmGetCheckDialog, 0, 0) == 1
			}
			endDialog.Call(hwnd, uintptr(id))
			return 1
		}
	}
	return 0
})

// dialogTemplate builds a DLGTEMPLATE with its items in memory.
type dialogTemplate struct{ b []byte }

type dialogItem struct {
	class, id    int
	style        uint32
	x, y, cx, cy int
	text         string
}

func (t *dialogTemplate) u16(v uint16) { t.b = binary.LittleEndian.AppendUint16(t.b, v) }
func (t *dialogTemplate) u32(v uint32) { t.b = binary.LittleEndian.AppendUint32(t.b, v) }

func (t *dialogTemplate) text(s string) {
	for _, unit := range utf16.Encode([]rune(s)) {
		t.u16(unit)
	}
	t.u16(0)
}

func (t *dialogTemplate) align() {
	for len(t.b)%4 != 0 {
		t.b = append(t.b, 0)
	}
}

func (t *dialogTemplate) header(style uint32, items, cx, cy int, title string) {
	t.u32(style)
	t.u32(0) // extended style
	t.u16(uint16(items))
	t.u16(0)
	t.u16(0)
	t.u16(uint16(cx))
	t.u16(uint16(cy))
	t.u16(0) // no menu
	t.u16(0) // the default dialog class
	t.text(title)
	t.u16(9) // point size
	t.text("Segoe UI")
}

func (t *dialogTemplate) item(item dialogItem) {
	t.align()
	t.u32(item.style | wsChild | wsVisible)
	t.u32(0)
	t.u16(uint16(item.x))
	t.u16(uint16(item.y))
	t.u16(uint16(item.cx))
	t.u16(uint16(item.cy))
	t.u16(uint16(item.id))
	t.u16(0xffff)
	t.u16(uint16(item.class))
	t.text(item.text)
	t.u16(0) // no creation data
}
