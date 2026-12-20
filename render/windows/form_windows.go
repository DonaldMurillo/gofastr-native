package windows

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Form controls. Each field is a native control: an edit, a multiline
// edit, a check box, a drop-down list, a slider or a date and time picker.
// Labels sit in a column to the left. A document form shows its title and
// body full width and groups its detail fields under a disclosure button.

const (
	labelGapEP     = 12  // between a label and its control
	controlEP      = 32  // single-line control height
	multilineEP    = 96  // multiline field height in a plain form
	bodyMinEP      = 120 // smallest document body
	fieldMaxEP     = 360 // widest single-line control
	labelMinEP     = 80
	toggleWidthEP  = 28
	disclosureEP   = 32
	statusLinesMax = 2
)

const (
	esAutoHScroll   = 0x0080
	esPassword      = 0x0020
	esWantReturn    = 0x1000
	wsExClientEdge  = 0x0200
	bsAutoCheckBox  = 0x0003
	cbsDropDownList = 0x0003
	cbsHasStrings   = 0x0200
	dtsShowNone     = 0x0002
	dtsTimeFormat   = 0x0009
	wsDisabled      = 0x08000000

	enChange          = 0x0300
	cbnSelChange      = 1
	stnClicked        = 0
	bmGetCheck        = 0x00f0
	bmSetCheck        = 0x00f1
	cbAddString       = 0x0143
	cbResetContent    = 0x014b
	cbSetCurSel       = 0x014e
	cbGetCurSel       = 0x0147
	cbSetItemHt       = 0x0153
	emSetCueBanner    = 0x1501
	emSetPasswordChar = 0x00cc
	dtmGetTime        = 0x1001
	dtmSetTime        = 0x1002
	dtmSetFormat      = 0x1032
	dtnChange         = -759
	gdtValid          = 0
	gdtNone           = 1
	wmEnable          = 0x000a
)

var (
	getLocaleInfoEx     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLocaleInfoEx")
	enableWindow        = user32.NewProc("EnableWindow")
	isWindowEnabledProc = user32.NewProc("IsWindowEnabled")
	secureEditSubclass  = windows.NewCallback(secureEditProc)
)

// fieldControl is one field's controls.
type fieldControl struct {
	field     nativeframe.FieldView
	label     uintptr // the label in the label column; 0 for a document's title and body
	control   uintptr
	readout   uintptr // the current slider position
	sliderUIA *sliderProvider
	problem   uintptr // the field's error message
	options   []nativeframe.OptionView
	// full marks a document's title or body, drawn full width.
	full bool
}

// formControls are the controls of the form shown in one pane.
type formControls struct {
	key     string
	version int
	view    nativeframe.FormView
	fields  []*fieldControl
	details *button // opens and closes a document's detail fields
	open    bool
	status  uintptr
	// top is where the form starts in the pane, below the heading.
	top int
}

type systemTime struct {
	Year, Month, DayOfWeek, Day, Hour, Minute, Second, Milliseconds uint16
}

// updateForm shows view in p, creating its controls when a different form
// arrives and writing values only when the form's version changes.
func (w *window) updateForm(p *pane, view *nativeframe.FormView) {
	if view == nil {
		w.removeForm(p)
		return
	}
	f := p.form
	if f == nil || f.key != view.Key {
		w.removeForm(p)
		f = w.createForm(p, *view)
		p.form = f
		f.version = -1
	}
	if f.version != view.Version {
		for _, c := range f.fields {
			w.setFieldValue(c, fieldOf(view, c.field.Key).Value)
		}
		f.version = view.Version
	}
	opened := false
	for _, c := range f.fields {
		next := fieldOf(view, c.field.Key)
		if (c.field.Kind == "number" || c.field.Kind == "slider" || c.field.Kind == nativeui.FieldSecureText) && c.field.Error != next.Error {
			w.access.setDescription(c.control, next.Error)
			if c.sliderUIA != nil {
				message := next.Error
				c.sliderUIA.help.Store(&message)
			}
		}
		c.field.Error = next.Error
		setIfChanged(c.problem, next.Error)
		visible(c.problem, next.Error != "")
		if next.Error != "" && next.Detail && !f.open {
			opened = true
		}
	}
	if opened {
		w.setDetails(p, true)
	}
	setIfChanged(f.status, view.Status)
	visible(f.status, view.Status != "")
	f.view = *view
}

func fieldOf(view *nativeframe.FormView, key string) nativeframe.FieldView {
	for _, field := range view.Fields {
		if field.Key == key {
			return field
		}
	}
	return nativeframe.FieldView{}
}

// createForm creates view's controls in tab order after the pane's text.
func (w *window) createForm(p *pane, view nativeframe.FormView) *formControls {
	f := &formControls{key: view.Key, view: view}
	after := p.text
	add := func(hwnd uintptr) uintptr {
		if hwnd != 0 {
			setWindowPos.Call(hwnd, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
			after = hwnd
		}
		return hwnd
	}
	field := func(spec nativeframe.FieldView) {
		c := &fieldControl{field: spec, full: view.Document && (spec.Title || (spec.Kind == "multiline" && !spec.Detail))}
		if !c.full {
			style := uintptr(ssNoPrefix)
			if spec.Kind == "toggle" {
				style |= ssNotify // clicking the label toggles the box
			}
			c.label = add(w.create("STATIC", style, spec.Label))
		}
		c.control = add(w.fieldControl(c))
		if spec.Kind == "slider" {
			c.readout = add(w.create("STATIC", ssNoPrefix, ""))
			w.secondary[c.readout] = true
		}
		c.problem = add(w.create("STATIC", ssNoPrefix, ""))
		w.danger[c.problem] = true
		send(c.problem, wmSetFont, w.fonts.caption, 0)
		name := spec.Label
		if (spec.Kind == "number" || spec.Kind == nativeui.FieldSecureText) && spec.Required {
			name += " (required)"
		}
		w.access.setName(c.control, name)
		if spec.Disabled {
			enableWindow.Call(c.control, 0)
		}
		f.fields = append(f.fields, c)
	}
	var details []nativeframe.FieldView
	for _, spec := range view.Fields {
		if spec.Detail {
			details = append(details, spec)
			continue
		}
		field(spec)
	}
	if len(details) > 0 {
		f.details = w.newButton(kindDisclosure, 0xE76C, view.DetailsTitle, p.index, "")
		add(f.details.hwnd)
		for _, spec := range details {
			field(spec)
		}
	}
	f.status = add(w.create("STATIC", ssNoPrefix, ""))
	w.secondary[f.status] = true
	send(f.status, wmSetFont, w.fonts.caption, 0)
	for _, c := range f.fields {
		visible(c.control, !c.field.Detail)
		if c.readout != 0 {
			visible(c.readout, !c.field.Detail)
		}
		if c.label != 0 {
			visible(c.label, !c.field.Detail)
		}
		w.themeField(c)
	}
	if f.details != nil {
		visible(f.details.hwnd, true)
	}
	return f
}

// fieldControl creates the native control for c's kind.
func (w *window) fieldControl(c *fieldControl) uintptr {
	spec := c.field
	switch spec.Kind {
	case "multiline":
		ex := uintptr(wsExClientEdge)
		if c.full {
			ex = 0
		}
		hwnd := w.createEx(ex, "EDIT", wsTabStop|wsVScroll|esMultiline|esWantReturn|esAutoVScroll, "")
		send(hwnd, 0x00d3, 0x3, uintptr(w.px(4))|uintptr(w.px(4))<<16) // EM_SETMARGINS
		return hwnd
	case "toggle":
		// The check box's text is its accessible name; it draws only its
		// box, beside the label in the label column.
		return w.create("BUTTON", wsTabStop|bsAutoCheckBox, spec.Label)
	case "slider":
		return w.createSlider(c)
	case "select", nativeui.FieldCombobox:
		hwnd := w.create("COMBOBOX", wsTabStop|wsVScroll|cbsDropDownList|cbsHasStrings, "")
		c.control = hwnd
		w.listOptions(c, spec.Value)
		return hwnd
	case "date", "time":
		style := uintptr(wsTabStop)
		if !spec.Required {
			style |= dtsShowNone
		}
		if spec.Kind == "time" {
			style |= dtsTimeFormat
		}
		hwnd := w.create("SysDateTimePick32", style, "")
		if spec.Kind == "time" {
			if format := localeString(0x79); format != "" { // LOCALE_SSHORTTIME
				sendPtr(hwnd, dtmSetFormat, 0, unsafe.Pointer(wide(format)))
			}
		}
		return hwnd
	}
	ex := uintptr(wsExClientEdge)
	if c.full {
		ex = 0
	}
	style := uintptr(wsTabStop | esAutoHScroll)
	if spec.Kind == nativeui.FieldSecureText {
		style |= esPassword
	}
	if spec.ReadOnly {
		style |= esReadOnly
	}
	hwnd := w.createEx(ex, "EDIT", style, "")
	if spec.Kind == nativeui.FieldSecureText {
		setWindowSubclass.Call(hwnd, secureEditSubclass, 3, 0)
	}
	if spec.Placeholder != "" {
		sendPtr(hwnd, emSetCueBanner, 1, unsafe.Pointer(wide(spec.Placeholder)))
	}
	send(hwnd, 0x00d3, 0x3, uintptr(w.px(4))|uintptr(w.px(4))<<16) // EM_SETMARGINS
	return hwnd
}

// Keep the native password style and keyboard paste. The edit menu would
// otherwise offer commands such as copy and cut for a selected value.
func secureEditProc(hwnd, msg, wparam, lparam, _, _ uintptr) uintptr {
	switch msg {
	case 0x0300, 0x0301, wmContextMenu, emSetPasswordChar: // WM_CUT, WM_COPY
		return 0
	}
	result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
	return result
}

func (w *window) createEx(ex uintptr, class string, style uintptr, text string) uintptr {
	name, label := wide(class), wide(text)
	hwnd, _, _ := createWindow.Call(ex, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(label)), wsChild|style,
		0, 0, 0, 0, w.hwnd, 0, 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(label)
	if hwnd != 0 {
		send(hwnd, wmSetFont, w.fonts.body, 0)
	}
	return hwnd
}

func localeString(kind uintptr) string {
	buffer := make([]uint16, 80)
	n, _, _ := getLocaleInfoEx.Call(0, kind, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buffer)
}

func isSelectKind(kind string) bool {
	return kind == "select" || kind == nativeui.FieldCombobox
}

// themeField matches a field's control to the light or dark palette.
func (w *window) themeField(c *fieldControl) {
	if setWindowTheme.Find() != nil {
		return
	}
	name := "Explorer"
	switch {
	case w.colors.dark && (isSelectKind(c.field.Kind) || c.field.Kind == "text" || c.field.Kind == "number" || c.field.Kind == nativeui.FieldSecureText):
		name = "DarkMode_CFD"
	case w.colors.dark:
		name = "DarkMode_Explorer"
	}
	setWindowTheme.Call(c.control, uintptr(unsafe.Pointer(wide(name))), 0)
	if c.field.Title && c.full {
		send(c.control, wmSetFont, w.fonts.subtitle, 1)
	}
}

// setFieldValue writes value into c's control.
func (w *window) setFieldValue(c *fieldControl, value string) {
	switch c.field.Kind {
	case "slider":
		position, _ := c.field.Slider.Parse(value)
		send(c.control, tbmSetPos, 1, uintptr(position))
		setIfChanged(c.readout, value)
		if c.sliderUIA != nil {
			c.sliderUIA.update(position)
		}
	case "toggle":
		check := uintptr(0)
		if value == "true" {
			check = 1
		}
		send(c.control, bmSetCheck, check, 0)
	case "select", nativeui.FieldCombobox:
		w.listOptions(c, value)
		index := -1
		for i, option := range c.options {
			if option.Value == value {
				index = i
			}
		}
		send(c.control, cbSetCurSel, uintptr(index), 0)
	case "date", "time":
		when, ok := parseWire(c.field.Kind, value)
		if !ok && !c.field.Required {
			send(c.control, dtmSetTime, gdtNone, 0)
			return
		}
		if !ok {
			when = defaultWire(c.field.Kind)
		}
		st := systemTime{Year: uint16(when.Year()), Month: uint16(when.Month()), Day: uint16(when.Day()), Hour: uint16(when.Hour()), Minute: uint16(when.Minute())}
		sendPtr(c.control, dtmSetTime, gdtValid, unsafe.Pointer(&st))
	default:
		setIfChanged(c.control, value)
	}
}

// listedOptions are the options a select lists for value: every enabled
// option, and a disabled one only while it is the value, so a form that
// opens on a retired choice shows it without offering it again.
func listedOptions(options []nativeframe.OptionView, value string) []nativeframe.OptionView {
	var listed []nativeframe.OptionView
	for _, option := range options {
		if option.Disabled && option.Value != value {
			continue
		}
		listed = append(listed, option)
	}
	return listed
}

// listOptions fills c's combo box with the options listed for value,
// keeping the selection on value, and leaves it alone when the list is
// already right.
func (w *window) listOptions(c *fieldControl, value string) {
	listed := listedOptions(c.field.Options, value)
	if slices.Equal(listed, c.options) {
		return
	}
	c.options = listed
	send(c.control, cbResetContent, 0, 0)
	index := -1
	for i, option := range listed {
		label := wide(option.Label)
		sendPtr(c.control, cbAddString, 0, unsafe.Pointer(label))
		runtime.KeepAlive(label)
		if option.Value == value {
			index = i
		}
	}
	send(c.control, cbSetCurSel, uintptr(index), 0)
}

// fieldValue reads c's control as a wire value.
func (w *window) fieldValue(c *fieldControl) string {
	switch c.field.Kind {
	case "slider":
		return sliderText(c.control)
	case "toggle":
		if send(c.control, bmGetCheck, 0, 0) == 1 {
			return "true"
		}
		return "false"
	case "select", nativeui.FieldCombobox:
		index := int(int32(send(c.control, cbGetCurSel, 0, 0)))
		if index < 0 || index >= len(c.options) {
			return ""
		}
		return c.options[index].Value
	case "date", "time":
		var st systemTime
		if sendPtr(c.control, dtmGetTime, 0, unsafe.Pointer(&st)) != gdtValid {
			return ""
		}
		return formatWire(c.field.Kind, st)
	}
	return strings.ReplaceAll(windowText(c.control), "\r\n", "\n")
}

// Dates and times cross the wire as text: YYYY-MM-DD and 24-hour HH:MM,
// with no time zone.
func parseWire(kind, value string) (time.Time, bool) {
	layout := "2006-01-02"
	if kind == "time" {
		layout = "15:04"
	}
	when, err := time.Parse(layout, value)
	if err != nil || when.Format(layout) != value {
		return time.Time{}, false
	}
	if kind == "time" {
		now := time.Now()
		when = time.Date(now.Year(), now.Month(), now.Day(), when.Hour(), when.Minute(), 0, 0, time.Local)
	}
	return when, true
}

func formatWire(kind string, st systemTime) string {
	if kind == "time" {
		return fmt.Sprintf("%02d:%02d", st.Hour, st.Minute)
	}
	return fmt.Sprintf("%04d-%02d-%02d", st.Year, st.Month, st.Day)
}

// defaultWire is today, or the current whole hour, for a required date or
// time with no value.
func defaultWire(kind string) time.Time {
	now := time.Now()
	if kind == "time" {
		return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.Local)
	}
	return now
}

func (w *window) removeForm(p *pane) {
	f := p.form
	if f == nil {
		return
	}
	for _, c := range f.fields {
		if c.sliderUIA != nil {
			c.sliderUIA.closed.Store(true)
		}
		for _, hwnd := range []uintptr{c.label, c.control, c.problem, c.readout} {
			if hwnd != 0 {
				w.access.clear(hwnd)
				delete(w.danger, hwnd)
				delete(w.secondary, hwnd)
				destroyWindow.Call(hwnd)
			}
		}
		if c.sliderUIA != nil {
			sliderUIADisconnect.Call(uintptr(unsafe.Pointer(c.sliderUIA)))
		}
	}
	if f.details != nil {
		w.access.clear(f.details.hwnd)
		w.removeButton(f.details)
	}
	delete(w.secondary, f.status)
	destroyWindow.Call(f.status)
	p.form = nil
}

// setDetails opens or closes a document's detail fields.
func (w *window) setDetails(p *pane, open bool) {
	f := p.form
	if f == nil || f.details == nil {
		return
	}
	f.open = open
	f.details.glyph = 0xE76C // ChevronRight
	if open {
		f.details.glyph = 0xE70D // ChevronDown
	}
	state := "collapsed"
	if open {
		state = "expanded"
	}
	w.access.setName(f.details.hwnd, f.details.label+", "+state)
	for _, c := range f.fields {
		if c.field.Detail {
			visible(c.control, open)
			visible(c.label, open)
			if c.readout != 0 {
				visible(c.readout, open)
			}
			visible(c.problem, open && c.field.Error != "")
		}
	}
	invalidateRect.Call(f.details.hwnd, 0, 1)
	w.layout()
}

// formCommand handles a WM_COMMAND from a form control. It reports
// whether control belongs to a form.
func (w *window) formCommand(control uintptr, code uint16) bool {
	for _, p := range w.panes {
		if p.form == nil || !p.shown {
			continue
		}
		if f := p.form; f.details != nil && control == f.details.hwnd {
			if code == 0 {
				w.setDetails(p, !f.open)
			}
			return true
		}
		for _, c := range p.form.fields {
			if control == c.label && c.field.Kind == "toggle" && code == stnClicked && isWindowEnabled(c.control) {
				send(c.control, bmSetCheck, 1-send(c.control, bmGetCheck, 0, 0), 0)
				setFocus.Call(c.control)
				w.edited(p, c)
				return true
			}
			if control != c.control {
				continue
			}
			switch {
			case c.field.Kind == "toggle" && code == 0, // BN_CLICKED
				isSelectKind(c.field.Kind) && code == cbnSelChange,
				(c.field.Kind == "text" || c.field.Kind == "multiline" || c.field.Kind == "number" || c.field.Kind == nativeui.FieldSecureText) && code == enChange:
				w.edited(p, c)
				w.fitScroll(c)
			}
			return true
		}
	}
	return false
}

// formNotify handles a WM_NOTIFY from a form control: a date or time
// change, and the check boxes' custom drawing.
func (w *window) formNotify(n *notification, lparam uintptr) (uintptr, bool) {
	for _, p := range w.panes {
		if p.form == nil || !p.shown {
			continue
		}
		for _, c := range p.form.fields {
			if n.From != c.control {
				continue
			}
			switch {
			case n.Code == dtnChange:
				w.edited(p, c)
			case n.Code == nmCustomDraw && c.field.Kind == "toggle":
				draw := *(**customDraw)(unsafe.Pointer(&lparam))
				if draw.Stage == cddsPrePaint {
					w.drawToggle(c, draw)
					return cdrfSkipDefault, true
				}
			}
			return 0, true
		}
	}
	return 0, false
}

func (w *window) edited(p *pane, c *fieldControl) {
	if w.reconciling || w.controller == nil || c.field.Disabled {
		return
	}
	value := w.fieldValue(c)
	if c.readout != 0 {
		setIfChanged(c.readout, value)
		if c.sliderUIA != nil {
			c.sliderUIA.update(sliderPosition(c.control))
		}
	}
	w.controller.Edit(p.view.Level, c.field.Key, value)
	if isSelectKind(c.field.Kind) {
		// A disabled option leaves the list once another one is picked.
		w.listOptions(c, value)
	}
}

// act returns the controller after recording any text the fields hold
// that it has not seen. A multiline edit control sends no change
// notification when its text is set with WM_SETTEXT, which is how UI
// Automation clients such as voice control set a value.
func (w *window) act() *nativeframe.Controller {
	w.readFields(false)
	return w.controller
}

// acting is act before an action. It also records the date or time a
// required picker shows for an empty value, so the action submits what
// the person sees. Leaving does not, so an untouched form stays clean.
func (w *window) acting() *nativeframe.Controller {
	w.readFields(true)
	return w.controller
}

func (w *window) readFields(pickers bool) {
	for _, p := range w.panes {
		w.readPaneFields(p, pickers)
	}
}

func (w *window) readPaneFields(p *pane, pickers bool) {
	if p == nil || p.form == nil || !p.shown {
		return
	}
	for _, c := range p.form.fields {
		switch c.field.Kind {
		case "text", "multiline", "number", "slider", nativeui.FieldSecureText:
			w.edited(p, c)
		case "date", "time":
			if pickers && c.field.Required && !c.field.Disabled {
				w.edited(p, c)
			}
		}
	}
}

func isWindowEnabled(hwnd uintptr) bool {
	enabled, _, _ := isWindowEnabledProc.Call(hwnd)
	return enabled != 0
}

// drawToggle draws a check box's box in the Fluent style: a rounded
// outline, filled with the accent and a check mark when checked. The
// control stays a real check box, so its state reaches assistive
// technology; only its drawing is custom.
func (w *window) drawToggle(c *fieldControl, draw *customDraw) {
	dc, area := draw.DC, draw.Rect
	w.fill(dc, area, w.colors.layer)
	checked := send(c.control, bmGetCheck, 0, 0) == 1
	disabled := draw.ItemState&0x4 != 0 // CDIS_DISABLED
	pressed := draw.ItemState&0x1 != 0  // CDIS_SELECTED
	hot := draw.ItemState&0x40 != 0     // CDIS_HOT
	size := w.px(20)
	box := rect{Left: area.Left + int32(w.px(2)), Top: area.Top + (int32(area.height())-int32(size))/2}
	box.Right, box.Bottom = box.Left+int32(size), box.Top+int32(size)
	radius := w.px(4)
	if checked {
		fill := w.colors.accent
		switch {
		case disabled:
			fill = w.colors.secondary
		case pressed:
			fill = lighten(fill, 20)
		case hot:
			fill = lighten(fill, 10)
		}
		w.roundRect(dc, box, fill, fill, radius)
		w.text(dc, string(rune(0xE73E)), box, w.fonts.iconSmall, w.colors.onAccent, dtCenter|dtVCenter|dtSingleLine) // CheckMark
	} else {
		fill := w.colors.layer
		switch {
		case pressed:
			fill = w.colors.pressed
		case hot:
			fill = w.colors.hover
		}
		w.roundRect(dc, box, fill, w.colors.secondary, radius)
	}
	if draw.ItemState&0x10 != 0 && draw.ItemState&0x200 != 0 { // CDIS_FOCUS, CDIS_SHOWKEYBOARDCUES
		w.ring(dc, inset(box, -w.px(3), -w.px(3)), w.px(6))
	}
}

// fitScroll shows a multiline field's scroll bar only while its text is
// taller than the field.
func (w *window) fitScroll(c *fieldControl) {
	if c.field.Kind != "multiline" {
		return
	}
	area := clientRect(c.control)
	need := w.textHeight(c.control, w.fonts.body, area.width()-w.px(28)) > area.height()-w.px(4)
	showScrollBar.Call(c.control, 1, boolArg(need)) // SB_VERT
}

// layoutForm places p's form between y and bottom.
func (w *window) layoutForm(p *pane, left, y, width, bottom int) {
	f := p.form
	if f == nil {
		return
	}
	f.top = y
	g, tight := w.px(gapEP), w.px(tightEP)
	caption := w.lineHeight(w.fonts.caption)
	if f.view.Status != "" {
		height := min(w.textHeight(f.status, w.fonts.caption, width), caption*statusLinesMax)
		bottom -= height
		move(f.status, left, bottom, width, height)
		bottom -= g
	}
	labelWidth := w.px(labelMinEP)
	for _, c := range f.fields {
		if c.label != 0 {
			labelWidth = max(labelWidth, w.textWidth(c.field.Label, w.fonts.body)+w.px(4))
		}
	}
	labelWidth = min(labelWidth, width*2/5)
	rowHeight := func(c *fieldControl) int {
		height := w.px(controlEP)
		if c.field.Kind == "multiline" {
			height = w.px(multilineEP)
		}
		if c.field.Error != "" {
			height += tight + caption
		}
		return height
	}
	row := func(c *fieldControl, y int) int {
		height := w.px(controlEP)
		if c.field.Kind == "multiline" {
			height = w.px(multilineEP)
		}
		x := left + labelWidth + w.px(labelGapEP)
		controlWidth := width - labelWidth - w.px(labelGapEP)
		switch c.field.Kind {
		case "toggle":
			controlWidth = w.px(toggleWidthEP)
		case "multiline":
		default:
			controlWidth = min(controlWidth, w.px(fieldMaxEP))
		}
		line := w.lineHeight(w.fonts.body)
		move(c.label, left, y+(w.px(controlEP)-line)/2, labelWidth, line)
		if isSelectKind(c.field.Kind) {
			send(c.control, cbSetItemHt, ^uintptr(0), uintptr(w.px(controlEP)-w.px(8)))
			move(c.control, x, y, controlWidth, w.px(controlEP)+w.px(240))
		} else {
			if c.readout != 0 {
				readoutWidth := w.textWidth("-32768", w.fonts.body)
				controlWidth = max(0, controlWidth-readoutWidth-tight)
				move(c.readout, x+controlWidth+tight, y+(height-line)/2, readoutWidth, line)
			}
			move(c.control, x, y, controlWidth, height)
		}
		if c.field.Error != "" {
			move(c.problem, x, y+height+tight, width-labelWidth-w.px(labelGapEP), caption)
		}
		return y + rowHeight(c) + g
	}

	var main, details []*fieldControl
	for _, c := range f.fields {
		if c.field.Detail {
			details = append(details, c)
		} else {
			main = append(main, c)
		}
	}
	if !f.view.Document {
		for _, c := range main {
			y = row(c, y)
		}
		for _, c := range f.fields {
			w.fitScroll(c)
		}
		return
	}
	// A document: its title, other fields, then the body filling the
	// space above the details group.
	var body *fieldControl
	for _, c := range main {
		switch {
		case c.full && c.field.Title:
			height := w.lineHeight(w.fonts.subtitle) + w.px(12)
			move(c.control, left, y, width, height)
			y += height
			if c.field.Error != "" {
				move(c.problem, left+w.px(4), y, width, caption)
				y += caption
			}
			y += g
		case c.full:
			body = c
		default:
			y = row(c, y)
		}
	}
	if f.details != nil {
		section := w.px(disclosureEP)
		if f.open {
			section += g
			for _, c := range details {
				section += rowHeight(c) + g
			}
		}
		top := max(bottom-section, y+w.px(bodyMinEP))
		label := w.textWidth(f.details.label, w.fonts.body) + w.px(44)
		move(f.details.hwnd, left, top, label, w.px(disclosureEP))
		next := top + w.px(disclosureEP) + g
		if f.open {
			for _, c := range details {
				next = row(c, next)
			}
		}
		bottom = top - g
	}
	if body != nil {
		height := max(bottom-y, w.px(bodyMinEP))
		if body.field.Error != "" {
			height -= caption + tight
			move(body.problem, left+w.px(4), y+height+tight, width, caption)
		}
		move(body.control, left, y, width, height)
	}
	for _, c := range f.fields {
		w.fitScroll(c)
	}
}

// focusForm focuses a new form's first field: the title when it is empty,
// otherwise the body, otherwise the first control.
func (w *window) focusForm(p *pane) bool {
	f := p.form
	if f == nil || len(f.fields) == 0 {
		return false
	}
	var first, title, body *fieldControl
	for _, c := range f.fields {
		if c.field.Disabled || c.field.Detail && !f.open {
			continue
		}
		if first == nil {
			first = c
		}
		if c.full && c.field.Title {
			title = c
		} else if c.full {
			body = c
		}
	}
	target := first
	switch {
	case title != nil && windowText(title.control) == "":
		target = title
	case body != nil:
		target = body
	}
	if target == nil {
		return false
	}
	setFocus.Call(target.control)
	return true
}

// formFonts applies the current fonts after a DPI change.
func (w *window) formFonts(p *pane) {
	f := p.form
	if f == nil {
		return
	}
	for _, c := range f.fields {
		font := w.fonts.body
		if c.full && c.field.Title {
			font = w.fonts.subtitle
		}
		send(c.control, wmSetFont, font, 1)
		if c.label != 0 {
			send(c.label, wmSetFont, w.fonts.body, 1)
		}
		if c.readout != 0 {
			send(c.readout, wmSetFont, w.fonts.body, 1)
		}
		send(c.problem, wmSetFont, w.fonts.caption, 1)
	}
	send(f.status, wmSetFont, w.fonts.caption, 1)
}
