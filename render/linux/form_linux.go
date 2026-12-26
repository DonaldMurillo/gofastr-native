package linux

import (
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Form widgets, following the GNOME HIG: a GtkEntry for text, a
// GtkTextView in a scrolled window for multiline text, a GtkSwitch for a
// toggle, a GtkDropDown for a select, and a GtkMenuButton whose popover
// holds a GtkCalendar for a date or hour and minute spin buttons for a
// time. A plain form puts labels in a column to the left of the controls.
// A document form shows its title and body full width with no visible
// label, and its detail fields in a GtkExpander. Errors show in a line
// under their field and are its accessible description.
//
// The widgets are built when a form is shown and kept while the person
// types: a frame that only echoes typed values changes nothing in them.
// Values are written only when the form's Version changes, and then only
// into widgets that show something else.

// formWidgets are the widgets of the form on screen.
type formWidgets struct {
	key     string
	version int
	fields  []*fieldWidget
	details uintptr // expander, or 0
	status  uintptr
}

// fieldWidget is one field's widgets. control is the widget that takes
// the focus and carries the accessible label.
type fieldWidget struct {
	id      uintptr
	pane    *pane
	spec    field
	label   uintptr // visible label, or 0 for a full-width field
	control uintptr
	outer   uintptr // the widget placed in the form: control, or what holds it
	problem uintptr // error line
	// buffer and hint belong to a multiline field: its text buffer and
	// the placeholder shown over it while it is empty.
	buffer, hint uintptr
	// A secure field's editor contains one mask character per rune.
	reveal, secureEditor, securePreview uintptr
	secure                              secureFieldState
	secureValue                         []rune
	writingMask                         bool
	// readout belongs to a slider field: its formatted value label.
	readout uintptr
	// options are what a select's drop-down lists, in order.
	options []option
	// A date or time is a menu button showing value; its popover holds
	// calendar, or hour and minute. current is the wire value shown;
	// sliders also keep their snapped wire value here.
	value, calendar, hour, minute uintptr
	current                       string
	// problem shows shownError; both start empty.
	shownError string
}

// Field handler data: the field's id shifted left, with the event in the
// low bits.
const (
	fieldChanged = iota
	fieldCleared
	fieldSet
	fieldReveal
	fieldFocus
	fieldEventBits = 3
)

func (w *window) fieldByID(id uintptr) *fieldWidget {
	for _, p := range w.panes() {
		if p == nil || p.form == nil {
			continue
		}
		if i := slices.IndexFunc(p.form.fields, func(f *fieldWidget) bool { return f.id == id }); i >= 0 {
			return p.form.fields[i]
		}
	}
	return nil
}

func (w *window) fieldEvent(data uintptr) {
	if w.reconciling {
		return
	}
	f, event := w.fieldByID(data>>fieldEventBits), data&(1<<fieldEventBits-1)
	if f == nil || f.spec.Disabled {
		return
	}
	switch event {
	case fieldFocus:
		if gtkWidgetHasFocus(f.secureEditor) && f.secure.remask() {
			w.applySecureVisibility(f)
		}
		return
	case fieldReveal:
		if f.spec.Kind != nativeui.FieldSecureText {
			return
		}
		if !f.secure.canToggle() {
			f.secure.remask()
			w.applySecureVisibility(f)
			return
		}
		f.secure.revealed = gtkToggleButtonGetActive(f.reveal)
		w.applySecureVisibility(f)
		return
	case fieldCleared:
		w.setChoice(f, "")
		gtkMenuButtonPopdown(f.control)
		return
	case fieldSet:
		// Set commits the date or time the popover shows, which may be
		// the one it showed when it opened: clicking the day already
		// selected emits no day-selected.
		w.setChoice(f, w.pickerValue(f))
		gtkMenuButtonPopdown(f.control)
		return
	case fieldChanged:
		if f.spec.ReadOnly {
			return
		}
		switch f.spec.Kind {
		case nativeui.FieldSecureText:
			if f.secure.remask() {
				w.applySecureVisibility(f)
			}
		case "date", "time":
			w.setChoice(f, w.pickerValue(f))
			return
		case "multiline":
			gtkWidgetSetVisible(f.hint, w.read(f) == "")
		case "select", nativeui.FieldCombobox:
			// A disabled option left behind is no longer listed.
			value := w.read(f)
			w.report(f)
			w.setOptions(f, value)
			return
		case "slider":
			if f.spec.Slider == nil {
				return
			}
			if !sliderCanEdit(f.spec.Disabled, w.shown.Busy || w.controller.Busy(), w.isPaneModalBlocked(f.pane)) {
				was := w.reconciling
				w.reconciling = true
				val, text := f.spec.Slider.parseOrSnap(f.current)
				gtkRangeSetValue(f.control, val)
				gtkLabelSetText(f.readout, text)
				w.reconciling = was
				return
			}
			raw := gtkRangeGetValue(f.control)
			snapped, text := f.spec.Slider.snap(raw)
			if math.Abs(snapped-raw) > 1e-9 {
				was := w.reconciling
				w.reconciling = true
				gtkRangeSetValue(f.control, snapped)
				w.reconciling = was
			}
			f.current = text
			gtkLabelSetText(f.readout, text)
			w.report(f)
			return
		}
	}
	w.report(f)
}

// setOptions lists the options a select offers while its value is value,
// replacing the drop-down's model when they change.
func (w *window) setOptions(f *fieldWidget, value string) {
	w.setDropDownOptions(f.control, &f.options, f.spec.choices(value), value)
}

func (w *window) setDropDownOptions(control uintptr, cur *[]option, next []option, value string) {
	if slices.Equal(next, *cur) {
		return
	}
	labels := make([]string, len(next))
	for i, o := range next {
		labels[i] = o.Label
	}
	array, first := cStrings(labels)
	model := gtkStringListNew(first)
	runtime.KeepAlive(array)
	was := w.reconciling
	w.reconciling = true
	gtkDropDownSetModel(control, model)
	gObjectUnref(model)
	*cur = next
	if index := slices.IndexFunc(next, func(o option) bool { return o.Value == value }); index >= 0 {
		gtkDropDownSetSelected(control, uint32(index))
	}
	w.reconciling = was
}

// report sends f's value to the controller.
func (w *window) report(f *fieldWidget) {
	w.controller.Edit(f.pane.shown.Level, f.spec.Key, w.read(f))
}

// setChoice shows value in a date or time field and reports it.
func (w *window) setChoice(f *fieldWidget, value string) {
	if f.current == value {
		return
	}
	w.showChoice(f, value)
	w.report(f)
}

// read is f's value in the wire form.
func (w *window) read(f *fieldWidget) string {
	switch f.spec.Kind {
	case nativeui.FieldSecureText:
		return string(f.secureValue)
	case "multiline":
		var start, end textIter
		gtkTextBufferGetBounds(f.buffer, &start, &end)
		return takeString(gtkTextBufferGetText(f.buffer, &start, &end, false))
	case "toggle":
		if gtkSwitchGetActive(f.control) {
			return "true"
		}
		return "false"
	case "select", nativeui.FieldCombobox:
		index := gtkDropDownGetSelected(f.control)
		if index == invalidListPosition || int(index) >= len(f.options) {
			return ""
		}
		return f.options[index].Value
	case "date", "time", "slider":
		return f.current
	}
	return gtkEditableGetText(f.control)
}

// pickerValue is the date or time f's popover shows.
func (w *window) pickerValue(f *fieldWidget) string {
	if f.spec.Kind == "time" {
		return formatWire("time", 0, 0, 0, int(gtkSpinButtonGetValueAsInt(f.hour)), int(gtkSpinButtonGetValueAsInt(f.minute)))
	}
	date := gtkCalendarGetDate(f.calendar)
	defer gDateTimeUnref(date)
	return formatWire("date", int(gDateTimeGetYear(date)), int(gDateTimeGetMonth(date)), int(gDateTimeGetDayOfMonth(date)), 0, 0)
}

// write puts value into f's widgets when they show something else.
func (w *window) write(f *fieldWidget, value string) {
	switch f.spec.Kind {
	case "multiline":
		if w.read(f) != value {
			gtkTextBufferSetText(f.buffer, value, -1)
		}
		gtkWidgetSetVisible(f.hint, value == "")
	case "toggle":
		gtkSwitchSetActive(f.control, value == "true")
	case "select", nativeui.FieldCombobox:
		w.setOptions(f, value)
		index := slices.IndexFunc(f.options, func(o option) bool { return o.Value == value })
		position := uint32(invalidListPosition)
		if index >= 0 {
			position = uint32(index)
		}
		if gtkDropDownGetSelected(f.control) != position {
			gtkDropDownSetSelected(f.control, position)
		}
	case "date", "time":
		w.showChoice(f, value)
	case "slider":
		if f.spec.Slider != nil {
			val, text := f.spec.Slider.parseOrSnap(value)
			f.current = text
			gtkRangeSetValue(f.control, val)
			gtkLabelSetText(f.readout, text)
		}
	case nativeui.FieldSecureText:
		if f.secure.onReset() {
			w.applySecureVisibility(f)
		}
		f.writeSecureValue(value)
	default:
		if gtkEditableGetText(f.control) != value {
			gtkEditableSetText(f.control, value)
		}
	}
}

// showChoice shows a date or time value on f's button and in its popover.
// An empty value shows the field's placeholder, and the popover shows
// today or the current hour.
func (w *window) showChoice(f *fieldWidget, value string) {
	f.current = value
	when, ok := parseWire(f.spec.Kind, value)
	if !ok {
		now := time.Now()
		when = time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, time.Local)
	}
	text := f.spec.emptyChoice()
	was := w.reconciling
	w.reconciling = true
	if f.spec.Kind == "time" {
		gtkSpinButtonSetValue(f.hour, float64(when.Hour()))
		gtkSpinButtonSetValue(f.minute, float64(when.Minute()))
		if ok {
			text = value
		}
	} else {
		date := gDateTimeNewLocal(int32(when.Year()), int32(when.Month()), int32(when.Day()), 12, 0, 0)
		gtkCalendarSelectDay(f.calendar, date)
		if ok {
			text = takeString(gDateTimeFormat(date, "%x"))
		}
		gDateTimeUnref(date)
	}
	w.reconciling = was
	gtkLabelSetText(f.value, text)
	if ok {
		gtkWidgetRemoveCSSClass(f.value, "dim-label")
	} else {
		gtkWidgetAddCSSClass(f.value, "dim-label")
	}
	// The button's name is the field's label and the value it shows.
	gtkAccessibleUpdateProperty(f.control, accessibleLabel, f.spec.Label+", "+text, -1)
}

// buildForm adds v's widgets to box, in field order, so the Tab order
// follows the fields.
func (w *window) buildForm(p *pane, box uintptr, v *form) {
	fw := &formWidgets{key: v.Key, version: -1}
	p.form = fw
	var main, details uintptr
	rows := map[uintptr]int32{}
	newGrid := func() uintptr {
		g := gtkGridNew()
		gtkGridSetRowSpacing(g, 6)
		gtkGridSetColumnSpacing(g, 12)
		return g
	}
	place := func(f *fieldWidget) {
		fw.fields = append(fw.fields, f)
		if f.spec.Full {
			gtkBoxAppend(box, f.outer)
			gtkBoxAppend(box, f.problem)
			return
		}
		var parent uintptr
		if f.spec.Detail {
			if details == 0 {
				details = newGrid()
				gtkWidgetSetMarginTop(details, 6)
				fw.details = gtkExpanderNew(v.DetailsTitle)
				gtkExpanderSetChild(fw.details, details)
				gtkBoxAppend(box, fw.details)
			}
			parent = details
		} else {
			if main == 0 {
				main = newGrid()
				gtkBoxAppend(box, main)
			}
			parent = main
		}
		r := rows[parent]
		gtkGridAttach(parent, f.label, 0, r, 1, 1)
		gtkGridAttach(parent, f.outer, 1, r, 1, 1)
		gtkGridAttach(parent, f.problem, 1, r+1, 1, 1)
		rows[parent] = r + 2
	}
	for _, spec := range v.Fields {
		if !spec.Detail {
			place(w.newField(p, spec))
		}
	}
	for _, spec := range v.Fields {
		if spec.Detail {
			place(w.newField(p, spec))
		}
	}
	fw.status = wrapped("")
	gtkWidgetAddCSSClass(fw.status, "dim-label")
	gtkBoxAppend(box, fw.status)
	w.updateForm(p, v)
}

// newField makes spec's widgets.
func (w *window) newField(p *pane, spec field) *fieldWidget {
	w.nextField++
	f := &fieldWidget{id: w.nextField, pane: p, spec: spec}
	data := func(event uintptr) uintptr { return f.id<<fieldEventBits | event }
	switch spec.Kind {
	case "multiline":
		f.control = gtkTextViewNew()
		w.connect(f.control, "preedit-changed", onPreeditChanged, 0)
		gtkTextViewSetWrapMode(f.control, wrapWordChar)
		// Tab moves the focus on, so the Tab order follows the fields.
		gtkTextViewSetAcceptsTab(f.control, false)
		gtkTextViewSetTopMargin(f.control, 8)
		gtkTextViewSetBottomMargin(f.control, 8)
		gtkTextViewSetLeftMargin(f.control, 8)
		gtkTextViewSetRightMargin(f.control, 8)
		f.buffer = gtkTextViewGetBuffer(f.control)
		w.connect(f.buffer, "changed", onField, data(fieldChanged))
		scroller := gtkScrolledWindowNew()
		gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
		gtkScrolledWindowSetChild(scroller, f.control)
		gtkWidgetAddCSSClass(scroller, "frame")
		// GtkTextView has no placeholder; a dimmed label over it shows
		// one while it is empty.
		f.hint = gtkLabelNew(spec.Placeholder)
		gtkWidgetAddCSSClass(f.hint, "dim-label")
		gtkWidgetSetHalign(f.hint, alignStart)
		gtkWidgetSetValign(f.hint, alignStart)
		gtkWidgetSetMarginTop(f.hint, 9)
		gtkWidgetSetMarginStart(f.hint, 9)
		gtkWidgetSetCanTarget(f.hint, false)
		gtkWidgetSetVisible(f.hint, spec.Placeholder != "")
		f.outer = gtkOverlayNew()
		gtkOverlaySetChild(f.outer, scroller)
		gtkOverlayAddOverlay(f.outer, f.hint)
		if spec.Full {
			gtkWidgetSetVexpand(f.outer, true)
			gtkWidgetSetSizeRequest(f.outer, -1, 160)
		} else {
			gtkWidgetSetSizeRequest(f.outer, -1, 96)
		}
	case "toggle":
		f.control = gtkSwitchNew()
		gtkWidgetSetHalign(f.control, alignStart)
		gtkWidgetSetValign(f.control, alignCenter)
		w.connect(f.control, "notify::active", onFieldNotify, data(fieldChanged))
	case "select", nativeui.FieldCombobox:
		f.options = spec.choices(spec.Value)
		labels := make([]string, len(f.options))
		for i, o := range f.options {
			labels[i] = o.Label
		}
		array, first := cStrings(labels)
		f.control = gtkDropDownNewFromStrings(first)
		runtime.KeepAlive(array)
		gtkWidgetSetHalign(f.control, alignStart)
		w.connect(f.control, "notify::selected", onFieldNotify, data(fieldChanged))
	case "date", "time":
		f.control = gtkMenuButtonNew()
		f.value = gtkLabelNew("")
		gtkLabelSetXalign(f.value, 0)
		gtkMenuButtonSetChild(f.control, f.value)
		gtkWidgetSetHalign(f.control, alignStart)
		// Opening the popover sets nothing. A date is picked by clicking
		// a day other than the selected one, or with Set; a time by
		// changing a spin button, or with Set.
		popover := gtkPopoverNew()
		inside := gtkBoxNew(orientationVertical, 6)
		buttons := gtkBoxNew(orientationHorizontal, 6)
		gtkWidgetSetHalign(buttons, alignEnd)
		if spec.Kind == "time" {
			spins := gtkBoxNew(orientationHorizontal, 6)
			f.hour = gtkSpinButtonNewWithRange(0, 23, 1)
			f.minute = gtkSpinButtonNewWithRange(0, 59, 1)
			for _, spin := range []uintptr{f.hour, f.minute} {
				gtkSpinButtonSetWrap(spin, true)
				gtkEditableSetWidthChars(spin, 2)
				gtkWidgetSetHexpand(spin, true)
				w.connect(spin, "value-changed", onField, data(fieldChanged))
			}
			gtkAccessibleUpdateProperty(f.hour, accessibleLabel, "Hour", -1)
			gtkAccessibleUpdateProperty(f.minute, accessibleLabel, "Minute", -1)
			gtkBoxAppend(spins, f.hour)
			gtkBoxAppend(spins, gtkLabelNew(":"))
			gtkBoxAppend(spins, f.minute)
			gtkBoxAppend(inside, spins)
		} else {
			f.calendar = gtkCalendarNew()
			w.connect(f.calendar, "day-selected", onField, data(fieldChanged))
			gtkBoxAppend(inside, f.calendar)
		}
		set := gtkButtonNewWithLabel("Set")
		gtkWidgetAddCSSClass(set, "suggested-action")
		w.connect(set, "clicked", onField, data(fieldSet))
		gtkBoxAppend(buttons, set)
		if !spec.Required {
			clear := gtkButtonNewWithLabel("Clear")
			w.connect(clear, "clicked", onField, data(fieldCleared))
			gtkBoxPrepend(buttons, clear)
		}
		gtkBoxAppend(inside, buttons)
		gtkPopoverSetChild(popover, inside)
		gtkMenuButtonSetPopover(f.control, popover)
	case "number":
		f.control = gtkEntryNew()
		watchEditablePreedit(f.control)
		gtkWidgetSetHexpand(f.control, true)
		gtkEntrySetInputPurpose(f.control, numberInputPurpose(spec.Number))
		gtkEntrySetActivatesDefault(f.control, p.index == paneSheet)
		if spec.Placeholder != "" {
			gtkEntrySetPlaceholderText(f.control, spec.Placeholder)
		}
		if spec.ReadOnly {
			gtkEditableSetEditable(f.control, false)
		}
		w.connect(f.control, "changed", onField, data(fieldChanged))
	case nativeui.FieldSecureText:
		w.buildSecureField(f)
	case "slider":
		specSlider := sliderSpec{Min: 0, Max: 100, Step: 1}
		if spec.Slider != nil {
			specSlider = *spec.Slider
		}
		step := specSlider.Step
		if step <= 0 {
			step = 1
		}
		f.control = gtkScaleNewWithRange(orientationHorizontal, specSlider.Min, specSlider.Max, step)
		gtkScaleSetDrawValue(f.control, false)
		digits := specSlider.digits()
		gtkScaleSetDigits(f.control, digits)
		gtkRangeSetRoundDigits(f.control, digits)
		gtkRangeSetIncrements(f.control, step, step)
		gtkWidgetSetHexpand(f.control, true)
		gtkWidgetSetValign(f.control, alignCenter)
		w.connect(f.control, "value-changed", onField, data(fieldChanged))
		f.readout = gtkLabelNew("")
		gtkLabelSetXalign(f.readout, 1)
		gtkLabelSetWidthChars(f.readout, specSlider.readoutWidthChars())
		gtkWidgetAddCSSClass(f.readout, "dim-label")
		gtkWidgetSetValign(f.readout, alignCenter)
		f.outer = gtkBoxNew(orientationHorizontal, 8)
		gtkBoxAppend(f.outer, f.control)
		gtkBoxAppend(f.outer, f.readout)
	default:
		f.control = gtkEntryNew()
		watchEditablePreedit(f.control)
		gtkWidgetSetHexpand(f.control, true)
		// In a sheet, Enter runs the sheet's suggested action.
		gtkEntrySetActivatesDefault(f.control, p.index == paneSheet)
		if spec.Placeholder != "" {
			gtkEntrySetPlaceholderText(f.control, spec.Placeholder)
		}
		if spec.ReadOnly {
			gtkEditableSetEditable(f.control, false)
		}
		if spec.Title {
			gtkWidgetAddCSSClass(f.control, "title-2")
		}
		w.connect(f.control, "changed", onField, data(fieldChanged))
	}
	if f.outer == 0 {
		f.outer = f.control
	}
	if spec.Kind == "text" || spec.Kind == "multiline" || spec.Kind == "select" || spec.Kind == nativeui.FieldCombobox || spec.Kind == "number" || spec.Kind == nativeui.FieldSecureText || spec.Kind == "slider" {
		gtkWidgetSetHexpand(f.outer, true)
	}
	if spec.Full {
		// A full-width field shows no label; its label is its name.
		gtkAccessibleUpdateProperty(f.control, accessibleLabel, spec.Label, -1)
	} else {
		f.label = gtkLabelNew(spec.Label)
		gtkLabelSetXalign(f.label, 0)
		gtkWidgetSetValign(f.label, alignCenter)
		if spec.Kind == "multiline" {
			gtkWidgetSetValign(f.label, alignStart)
			gtkWidgetSetMarginTop(f.label, 8)
		}
		// The mnemonic widget relation makes the label the control's
		// accessible label (GTK_ACCESSIBLE_RELATION_LABELLED_BY). A date
		// or time button names itself with its value instead.
		if spec.Kind != "date" && spec.Kind != "time" {
			gtkLabelSetMnemonicWidget(f.label, f.control)
		}
	}
	if spec.Required {
		gtkAccessibleUpdateFlag(f.control, accessibleRequired, 1, -1)
	}
	f.problem = wrapped("")
	gtkWidgetAddCSSClass(f.problem, "error")
	gtkWidgetAddCSSClass(f.problem, "caption")
	gtkWidgetSetVisible(f.problem, false)
	if spec.Disabled {
		gtkWidgetSetSensitive(f.outer, false)
		if f.label != 0 {
			gtkWidgetSetSensitive(f.label, false)
		}
	}
	return f
}

// updateForm shows v in the form's widgets: values when the version
// changed, and every field's error and the status line.
func (w *window) updateForm(p *pane, v *form) {
	fw := p.form
	if fw == nil {
		return
	}
	if fw.version != v.Version {
		was := w.reconciling
		w.reconciling = true
		for _, f := range fw.fields {
			if i := slices.IndexFunc(v.Fields, func(spec field) bool { return spec.Key == f.spec.Key }); i >= 0 {
				w.write(f, v.Fields[i].Value)
			}
		}
		w.reconciling = was
		fw.version = v.Version
	}
	openDetails := false
	for _, f := range fw.fields {
		i := slices.IndexFunc(v.Fields, func(spec field) bool { return spec.Key == f.spec.Key })
		if i < 0 {
			continue
		}
		problem := v.Fields[i].Error
		if problem == f.shownError {
			continue
		}
		f.shownError = problem
		gtkLabelSetText(f.problem, problem)
		gtkWidgetSetVisible(f.problem, problem != "")
		if problem != "" {
			gtkWidgetAddCSSClass(f.control, "error")
			gtkAccessibleUpdateProperty(f.control, accessibleDescription, problem, -1)
			gtkAccessibleUpdateState(f.control, accessibleInvalid, 1, -1)
			openDetails = openDetails || f.spec.Detail
		} else {
			gtkWidgetRemoveCSSClass(f.control, "error")
			gtkAccessibleResetProperty(f.control, accessibleDescription)
			gtkAccessibleUpdateState(f.control, accessibleInvalid, 0, -1)
		}
	}
	if openDetails && fw.details != 0 {
		gtkExpanderSetExpanded(fw.details, true)
	}
	gtkLabelSetText(fw.status, v.Status)
	gtkWidgetSetVisible(fw.status, v.Status != "")
}

// focusForm gives the keyboard focus to field key, or reports false when
// the form has no such enabled field.
func (w *window) focusForm(p *pane, key string) bool {
	if p.form == nil || key == "" {
		return false
	}
	for _, f := range p.form.fields {
		if f.spec.Key != key || f.spec.Disabled {
			continue
		}
		if f.spec.Detail && p.form.details != 0 {
			gtkExpanderSetExpanded(p.form.details, true)
		}
		if f.spec.Kind == nativeui.FieldSecureText {
			// Focus the delegate to keep the caret and selection in place.
			return gtkWidgetGrabFocus(f.secureEditor)
		}
		if f.spec.Kind == "text" || f.spec.Kind == "number" {
			// Focusing an entry would select its text, and the next key
			// would replace it.
			return gtkEntryGrabFocusWithoutSelecting(f.control)
		}
		return gtkWidgetGrabFocus(f.control)
	}
	return false
}

// focusedField is the key of p's field holding focus, or "".
func (w *window) focusedField(p *pane, focus uintptr) string {
	if p.form == nil || focus == 0 {
		return ""
	}
	for _, f := range p.form.fields {
		if focus == f.outer || gtkWidgetIsAncestor(focus, f.outer) {
			return f.spec.Key
		}
	}
	return ""
}

func (w *window) applySecureVisibility(f *fieldWidget) {
	if f == nil || f.spec.Kind != nativeui.FieldSecureText {
		return
	}
	was := w.reconciling
	w.reconciling = true
	visible := f.secure.visible()
	gtkWidgetSetVisible(f.securePreview, visible && len(f.secureValue) != 0)
	opacity := 1.0
	if visible && len(f.secureValue) != 0 {
		opacity = 0
	}
	gtkWidgetSetOpacity(f.secureEditor, opacity)
	if f.reveal != 0 {
		if gtkToggleButtonGetActive(f.reveal) != visible {
			gtkToggleButtonSetActive(f.reveal, visible)
		}
		gtkButtonSetIconName(f.reveal, f.secure.toggleIcon())
		label(f.reveal, f.secure.toggleLabel())
	}
	w.reconciling = was
}

func (w *window) remaskPane(p *pane) {
	if p == nil || p.form == nil {
		return
	}
	for _, f := range p.form.fields {
		if f.spec.Kind == nativeui.FieldSecureText && f.secure.remask() {
			w.applySecureVisibility(f)
		}
	}
}

func (w *window) remaskAll() {
	for _, p := range w.panes() {
		w.remaskPane(p)
	}
}

// clearSecureFields re-masks every secure entry in p and clears its GTK text
// buffer before navigation, rebuild or window close.
func (w *window) clearSecureFields(p *pane) {
	if p == nil || p.form == nil {
		return
	}
	was := w.reconciling
	w.reconciling = true
	for _, f := range p.form.fields {
		if f.spec.Kind != nativeui.FieldSecureText {
			continue
		}
		f.secure.onNavigate()
		w.applySecureVisibility(f)
		f.writeSecureValue("")
	}
	w.reconciling = was
}

func (w *window) syncSliders(p *pane) {
	if p == nil || p.form == nil {
		return
	}
	busy := w.shown.Busy || (w.controller != nil && w.controller.Busy())
	modal := w.isPaneModalBlocked(p)
	for _, f := range p.form.fields {
		if f.spec.Kind != "slider" {
			continue
		}
		gtkWidgetSetSensitive(f.outer, sliderCanEdit(f.spec.Disabled, busy, modal))
	}
}
