package desktop

import (
	"bytes"
	"encoding/base64"
	"hash/fnv"
	"image"
	"image/draw"
	_ "image/gif" // GIF data images
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
	_ "golang.org/x/image/webp" // WebP data images
)

// The value controls of composable views (text inputs, sliders and
// pickers), images and overlays, without the GPU: their state across
// layouts, their editing, and what a press or key does to them.

// viewChangeDelay is how long a text input waits after the last edit
// before it runs its ChangeAction, as the WebView renderer does.
const viewChangeDelay = 200 * time.Millisecond

// viewMenuRow is the height of one option in an open menu picker.
const viewMenuRow = 28.0

// viewEdit is a text input's text as the person edits it.
type viewEdit struct {
	value string
	caret int // in runes
	// model is the value the app last sent. dirty marks text the person
	// typed since then, which a new value from the app does not replace
	// while the field has the focus.
	model string
	dirty bool
	// due is when the ChangeAction runs, or zero.
	due time.Time
}

// viewIsControl reports whether a node is a text input, slider or picker.
func viewIsControl(v *nativeui.View) bool {
	switch v.Kind {
	case nativeui.ViewTextInput, nativeui.ViewSlider, nativeui.ViewPicker:
		return true
	}
	return false
}

// concealed reports whether an item is out of reach: inside a closed
// overlay, or outside the topmost open one.
func (h *viewHost) concealed(it *viewItem) bool {
	for p := it; p != nil; p = p.parent {
		if p.view.Kind == nativeui.ViewOverlay && !p.view.Open {
			return true
		}
	}
	if top := h.topOverlay(); top != nil && (it.index < top.index || it.index >= top.end) {
		return true
	}
	return false
}

// topOverlay is the open overlay over all others, or nil.
func (h *viewHost) topOverlay() *viewItem {
	if h.root == nil {
		return nil
	}
	for i := len(h.root.layers) - 1; i >= 0; i-- {
		if layer := h.root.layers[i]; layer.view.Open && !h.closedAbove(layer) {
			return layer
		}
	}
	if h.root.layer && h.root.view.Open {
		return h.root
	}
	return nil
}

// closedAbove reports whether an overlay sits in a closed overlay.
func (h *viewHost) closedAbove(it *viewItem) bool {
	key := it.key
	for _, layer := range h.root.layers {
		if layer != it && !layer.view.Open && strings.HasPrefix(key, layer.key+"/") {
			return true
		}
	}
	return false
}

// dismiss runs an open overlay's DismissLocalMutation, then its
// DismissAction.
func (h *viewHost) dismiss(it *viewItem) bool {
	if it == nil || !it.view.Open || it.view.DismissAction == "" && it.view.DismissLocalMutation == nil {
		return false
	}
	v := it.view
	local := h.local(it, v.DismissLocalMutation, nil)
	return h.dispatch(v.DismissAction, v.Values) || local
}

// syncControls carries the controls' state into a new tree: a text
// input's edits, a slider's or picker's value while it waits for the
// app, and the focus as overlays open and close.
//
// before is the focus before the new tree, which an overlay that opens
// keeps to return the focus to when it closes.
func (h *viewHost) syncControls(before string) {
	focused := h.focus
	for _, it := range h.order {
		v := it.view
		switch v.Kind {
		case nativeui.ViewTextInput:
			state := h.nodeState(it.key)
			e := state.edit
			if e == nil {
				state.edit = &viewEdit{value: v.Value, caret: utf8.RuneCountInString(v.Value), model: v.Value}
				continue
			}
			if v.Value == e.model {
				continue
			}
			e.model = v.Value
			if e.value == v.Value {
				e.dirty = false
				continue
			}
			if e.dirty && focused == it.key {
				continue
			}
			e.value, e.dirty = v.Value, false
			e.caret = min(e.caret, utf8.RuneCountInString(v.Value))
			if focused != it.key {
				e.caret = utf8.RuneCountInString(v.Value)
			}
		case nativeui.ViewSlider, nativeui.ViewPicker:
			if state := h.states[it.key]; state != nil {
				state.slidePending, state.pickPending = false, false
			}
		}
	}
	if h.menu != "" {
		if it := h.items[h.menu]; it == nil || it.view.Kind != nativeui.ViewPicker || it.view.PickerStyle != "menu" || !h.targetable(it) {
			h.menu = ""
		}
	}
	if h.root == nil {
		return
	}
	layers := h.root.layers
	if h.root.layer {
		layers = append([]*viewItem{h.root}, layers...)
	}
	for _, layer := range layers {
		state := h.nodeState(layer.key)
		open := layer.view.Open
		switch {
		case open && !state.wasOpen:
			state.opener = before
			h.focus, h.menu = "", ""
			for _, it := range h.order[layer.index:layer.end] {
				if h.targetable(it) {
					h.focus = it.key
					break
				}
			}
			h.claimFocus = true
		case !open && state.wasOpen:
			if it := h.items[h.focus]; it == nil || it.index >= layer.index && it.index < layer.end || !h.targetable(it) {
				h.focus = ""
				if opener := h.items[state.opener]; h.targetable(opener) {
					h.focus = opener.key
				}
				h.claimFocus = h.focus != ""
			}
			state.opener = ""
		}
		state.wasOpen = open
	}
}

// --- text inputs ---

// focusedEdit is the focused text input and its edit, if one has the focus.
func (h *viewHost) focusedEdit() (*viewItem, *viewEdit) {
	it := h.items[h.focus]
	if it == nil || it.view.Kind != nativeui.ViewTextInput || !h.targetable(it) {
		return nil, nil
	}
	state := h.nodeState(it.key)
	if state.edit == nil {
		state.edit = &viewEdit{value: it.view.Value, caret: utf8.RuneCountInString(it.view.Value), model: it.view.Value}
	}
	return it, state.edit
}

// editing reports whether a text input has the view's focus.
func (h *viewHost) editing() bool {
	it, _ := h.focusedEdit()
	return it != nil
}

// viewFitInput fits typed, pasted or assistive-technology text into a
// field that already holds kept: it applies uitext.FitInput's rules with
// the runes left under MaxLength and the bytes left under
// nativeui.MaxTextInputBytes, so the value Go receives and echoes back
// always passes its validation.
func viewFitInput(view *nativeui.View, kept, text string) string {
	maxRunes := -1
	if view.MaxLength > 0 {
		maxRunes = max(0, view.MaxLength-utf8.RuneCountInString(kept))
	}
	return uitext.FitInput(text, view.Multiline, maxRunes, max(0, nativeui.MaxTextInputBytes-len(kept)))
}

// changed marks an edit as the person's and schedules its ChangeAction.
func (h *viewHost) changed(it *viewItem, e *viewEdit) {
	e.dirty = true
	if it.view.ChangeAction != "" {
		e.due = h.now().Add(viewChangeDelay)
	}
}

// typeText inserts text at the focused field's caret, up to its MaxLength,
// and reports whether the text changed.
func (h *viewHost) typeText(text string) bool {
	it, e := h.focusedEdit()
	if it == nil {
		return false
	}
	insert := []rune(viewFitInput(it.view, e.value, text))
	runes := []rune(e.value)
	if len(insert) == 0 {
		return false
	}
	e.caret = max(0, min(e.caret, len(runes)))
	runes = append(runes[:e.caret], append(insert, runes[e.caret:]...)...)
	e.value, e.caret = string(runes), e.caret+len(insert)
	h.changed(it, e)
	return true
}

// setText replaces the focused-or-named field's text, as assistive
// technology does.
func (h *viewHost) setText(it *viewItem, text string) bool {
	if it == nil || it.view.Kind != nativeui.ViewTextInput || !h.targetable(it) {
		return false
	}
	state := h.nodeState(it.key)
	if state.edit == nil {
		state.edit = &viewEdit{model: it.view.Value}
	}
	runes := []rune(viewFitInput(it.view, "", text))
	state.edit.value, state.edit.caret = string(runes), len(runes)
	h.changed(it, state.edit)
	return true
}

// viewEditKey is a key a focused text input handles.
type viewEditKey uint8

const (
	viewEditBackspace viewEditKey = iota
	viewEditDelete
	viewEditLeft
	viewEditRight
	viewEditUp
	viewEditDown
	viewEditHome
	viewEditEnd
	viewEditEnter  // Return: a new line in a multiline field, else submit
	viewEditSubmit // Control or Command with Return: submit
)

// editKey runs a key in the focused text input. It reports whether the
// field took the key and whether it ran an action.
func (h *viewHost) editKey(key viewEditKey) (handled, acted bool) {
	it, e := h.focusedEdit()
	if it == nil {
		return false, false
	}
	runes := []rune(e.value)
	e.caret = max(0, min(e.caret, len(runes)))
	lineStart := func(at int) int {
		for at > 0 && runes[at-1] != '\n' {
			at--
		}
		return at
	}
	lineEnd := func(at int) int {
		for at < len(runes) && runes[at] != '\n' {
			at++
		}
		return at
	}
	switch key {
	case viewEditBackspace:
		if e.caret > 0 {
			runes = append(runes[:e.caret-1], runes[e.caret:]...)
			e.value, e.caret = string(runes), e.caret-1
			h.changed(it, e)
		}
	case viewEditDelete:
		if e.caret < len(runes) {
			runes = append(runes[:e.caret], runes[e.caret+1:]...)
			e.value = string(runes)
			h.changed(it, e)
		}
	case viewEditLeft:
		e.caret = max(0, e.caret-1)
	case viewEditRight:
		e.caret = min(len(runes), e.caret+1)
	case viewEditHome:
		e.caret = lineStart(e.caret)
	case viewEditEnd:
		e.caret = lineEnd(e.caret)
	case viewEditUp, viewEditDown:
		if !it.view.Multiline {
			return false, false
		}
		start := lineStart(e.caret)
		column := e.caret - start
		if key == viewEditUp {
			if start == 0 {
				e.caret = 0
				break
			}
			prev := lineStart(start - 1)
			e.caret = min(prev+column, start-1)
		} else {
			end := lineEnd(e.caret)
			if end == len(runes) {
				e.caret = end
				break
			}
			e.caret = min(end+1+column, lineEnd(end+1))
		}
	case viewEditEnter:
		if it.view.Multiline {
			h.typeText("\n")
			return true, false
		}
		return true, h.submit(it, e)
	case viewEditSubmit:
		return true, h.submit(it, e)
	}
	return true, false
}

// submit runs a text input's Action with its text in "value".
func (h *viewHost) submit(it *viewItem, e *viewEdit) bool {
	e.due = time.Time{}
	if it.view.Action == "" {
		return false
	}
	e.dirty = false
	return h.dispatch(it.view.Action, viewWithValue(it.view.Values, e.value))
}

func viewWithValue(values map[string]string, value string) map[string]string {
	out := maps.Clone(values)
	if out == nil {
		out = map[string]string{}
	}
	out["value"] = value
	return out
}

// viewInputLines are a text input's lines as it shows them: its text, a
// row of bullets for a secure field, or its placeholder when empty.
func viewInputLines(v *nativeui.View, value string) (lines []string, placeholder bool) {
	if value == "" {
		if v.Placeholder == "" {
			return nil, true
		}
		return strings.Split(v.Placeholder, "\n"), true
	}
	if v.Secure {
		return []string{strings.Repeat("•", utf8.RuneCountInString(value))}, false
	}
	return strings.Split(value, "\n"), false
}

// caretAt is where a field's caret sits, in its inner box: the line and
// the x offset, and how far a single line scrolls left to keep it in view.
func (h *viewHost) caretAt(it *viewItem, e *viewEdit, innerW float64) (line int, x, scroll float64) {
	runes := []rune(e.value)
	at := max(0, min(e.caret, len(runes)))
	before := string(runes[:at])
	if it.view.Secure {
		before = strings.Repeat("•", at)
	}
	line = strings.Count(before, "\n")
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		before = before[i+1:]
	}
	x = h.text.advance(before, it.font)
	if !it.view.Multiline {
		scroll = max(0, x-innerW+2)
	}
	return line, x, scroll
}

// placeCaret moves a field's caret to the character nearest local, a
// point in the field's own pixels.
func (h *viewHost) placeCaret(it *viewItem, local viewPoint) {
	e := h.nodeState(it.key).edit
	if e == nil {
		return
	}
	top, leading, _, trailing := h.inputPadding(it.view)
	innerW := max(0, it.frame.W-leading-trailing)
	_, _, scroll := h.caretAt(it, e, innerW)
	lines := strings.Split(e.value, "\n")
	if it.view.Secure {
		lines = []string{strings.Repeat("•", utf8.RuneCountInString(e.value))}
	}
	row := 0
	if it.view.Multiline {
		row = max(0, min(len(lines)-1, int((local.Y-top)/it.font.lineHeight())))
	}
	offset := 0
	for i := 0; i < row; i++ {
		offset += utf8.RuneCountInString(lines[i]) + 1
	}
	x := local.X - leading + scroll
	line := []rune(lines[row])
	best := len(line)
	for i := 0; i <= len(line); i++ {
		w := h.text.advance(string(line[:i]), it.font)
		if w >= x {
			best = i
			if i > 0 && w-x > x-h.text.advance(string(line[:i-1]), it.font) {
				best = i - 1
			}
			break
		}
	}
	e.caret = offset + best
}

// inputPadding is a text input's or picker's padding: its own, or the
// default inset of a field, including any active safe-area top inset.
func (h *viewHost) inputPadding(v *nativeui.View) (top, leading, bottom, trailing float64) {
	if v.Style != nil && v.Style.Padding != nil {
		return h.paddingOf(v)
	}
	top = viewInputPadY
	if v.Style != nil && v.Style.SafeArea && h.safeAreaTop > 0 {
		top += h.safeAreaTop
	}
	return top, viewInputPadX, viewInputPadY, viewInputPadX
}

// --- sliders ---

// viewSnapSlider clamps x to a slider's range and its step, and rounds
// away the floating point noise of the step.
func viewSnapSlider(v *nativeui.View, x float64) float64 {
	x = max(v.Min, min(v.Max, x))
	if v.Step > 0 {
		x = v.Min + math.Round((x-v.Min)/v.Step)*v.Step
		x = max(v.Min, min(v.Max, x))
		places := 0
		if s := strconv.FormatFloat(v.Step, 'f', -1, 64); strings.Contains(s, ".") {
			places = len(s) - strings.IndexByte(s, '.') - 1
		}
		if m := strconv.FormatFloat(v.Min, 'f', -1, 64); strings.Contains(m, ".") {
			places = max(places, len(m)-strings.IndexByte(m, '.')-1)
		}
		x, _ = strconv.ParseFloat(strconv.FormatFloat(x, 'f', places, 64), 64)
	}
	return x
}

// viewFormatNumber is a number as every renderer sends it.
func viewFormatNumber(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// sliderValue is the value a slider shows: the one being dragged or sent,
// or the app's.
func (h *viewHost) sliderValue(it *viewItem) float64 {
	if state := h.states[it.key]; state != nil && (state.sliding || state.slidePending) {
		return state.slide
	}
	return viewSnapSlider(it.view, it.view.SliderValue)
}

// sliderTrack is a slider's track in its own pixels.
func (h *viewHost) sliderTrack(it *viewItem) (x0, x1, y float64) {
	top, leading, bottom, trailing := h.paddingOf(it.view)
	return leading + viewSliderThumb/2, it.frame.W - trailing - viewSliderThumb/2, top + (it.frame.H-top-bottom)/2
}

// sliderAt is the value under x in a slider's own pixels.
func (h *viewHost) sliderAt(it *viewItem, x float64) float64 {
	x0, x1, _ := h.sliderTrack(it)
	t := 0.0
	if x1 > x0 {
		t = max(0, min(1, (x-x0)/(x1-x0)))
	}
	v := it.view
	return viewSnapSlider(v, v.Min+(v.Max-v.Min)*t)
}

// commitSlider sends a slider's value with its Action.
func (h *viewHost) commitSlider(it *viewItem, value float64) bool {
	v, key := it.view, it.key
	// A local change lays the tree out again, which ends waits; the wait
	// for this value starts after it.
	local := h.local(it, v.LocalMutation, &nativeui.LocalStateVar{Type: "number", Number: value})
	state := h.nodeState(key)
	state.slide, state.slidePending = value, true
	if v.Action == "" {
		return local
	}
	return h.dispatch(v.Action, viewWithValue(v.Values, viewFormatNumber(value))) || local
}

// sliderStep is how far an arrow key moves a slider: its step, or a
// hundredth of its range.
func viewSliderStep(v *nativeui.View) float64 {
	if v.Step > 0 {
		return v.Step
	}
	return (v.Max - v.Min) / 100
}

// --- pickers ---

// pickerSelected is the value a picker shows: the one just chosen, or the
// app's.
func (h *viewHost) pickerSelected(it *viewItem) string {
	if state := h.states[it.key]; state != nil && state.pickPending {
		return state.pick
	}
	return it.view.Selected
}

func viewPickerIndex(v *nativeui.View, value string) int {
	for i, option := range v.Options {
		if option.Value == value {
			return i
		}
	}
	return -1
}

// pick chooses a picker's option and sends it with its Action.
func (h *viewHost) pick(it *viewItem, index int) bool {
	v := it.view
	if index < 0 || index >= len(v.Options) || v.Disabled {
		return false
	}
	value := v.Options[index].Value
	if value == h.pickerSelected(it) {
		return false
	}
	key := it.key
	local := h.local(it, v.LocalMutation, &nativeui.LocalStateVar{Type: "string", String: value})
	state := h.nodeState(key)
	state.pick, state.pickPending = value, true
	if v.Action == "" {
		return local
	}
	return h.dispatch(v.Action, viewWithValue(v.Values, value)) || local
}

// segmentAt is the segment of a segmented picker under x, in its own
// pixels, or -1.
func viewSegmentAt(it *viewItem, x float64) int {
	n := len(it.view.Options)
	if n == 0 || it.frame.W <= 4 {
		return -1
	}
	return max(0, min(n-1, int((x-2)/((it.frame.W-4)/float64(n)))))
}

// menuBox is the open menu picker and its list's box in host pixels.
func (h *viewHost) menuBox(visuals []viewVisual) (*viewItem, viewRect, bool) {
	it := h.items[h.menu]
	if it == nil || len(visuals) <= it.index {
		return nil, viewRect{}, false
	}
	frame := visuals[it.index].m.bounds(it.frame.W, it.frame.H)
	w := frame.W
	for _, option := range it.view.Options {
		w = max(w, h.text.advance(option.Label, it.font)+2*viewInputPadX+viewChevronW)
	}
	height := viewMenuRow*float64(len(it.view.Options)) + 8
	box := viewRect{frame.X, frame.Y + frame.H + 4, min(w, h.size.W), height}
	if box.Y+box.H > h.size.H && frame.Y-height-4 >= 0 {
		box.Y = frame.Y - height - 4
	}
	box.X = max(0, min(box.X, h.size.W-box.W))
	return it, box, true
}

// openMenu opens a menu picker's list with its choice highlighted.
func (h *viewHost) openMenu(it *viewItem) {
	h.menu = it.key
	h.menuIndex = max(0, viewPickerIndex(it.view, h.pickerSelected(it)))
}

// menuPress takes a press while a menu's list is open: on an option it
// chooses the option; anywhere else it closes the list.
func (h *viewHost) menuPress(visuals []viewVisual, p viewPoint) bool {
	it, box, ok := h.menuBox(visuals)
	h.menu = ""
	if !ok || !box.contains(p) {
		return true
	}
	h.press = &viewPress{start: p, last: p, pointer: p, lastTime: h.now(), count: 1, menuPick: it.key,
		segment: int((p.Y - box.Y - 4) / viewMenuRow)}
	return true
}

// --- presses ---

// controlDown starts a press on a control or an overlay and reports
// whether it took the press.
func (h *viewHost) controlDown(hit *viewItem, visuals []viewVisual, p viewPoint, now time.Time) bool {
	v := hit.view
	if !viewIsControl(v) && v.Kind != nativeui.ViewOverlay {
		return false
	}
	press := &viewPress{start: p, last: p, pointer: p, lastTime: now, count: 1}
	local := h.localPoint(visuals, hit, p)
	switch v.Kind {
	case nativeui.ViewOverlay:
		if !hit.panel.contains(local) {
			press.scrim = hit.key
		}
	case nativeui.ViewTextInput:
		h.focus = hit.key
		h.placeCaret(hit, local)
	case nativeui.ViewSlider:
		h.focus = hit.key
		state := h.nodeState(hit.key)
		state.sliding, state.slide = true, h.sliderAt(hit, local.X)
		press.slider = hit.key
	case nativeui.ViewPicker:
		h.focus = hit.key
		press.control = hit.key
		press.segment = viewSegmentAt(hit, local.X)
	}
	h.press = press
	return true
}

// controlMove follows a press on a control, and reports whether it did.
func (h *viewHost) controlMove(press *viewPress, p viewPoint) bool {
	switch {
	case press.slider != "":
		if it := h.items[press.slider]; it != nil && !it.view.Disabled {
			local := h.localPoint(h.visualsAt(h.now()), it, p)
			h.nodeState(it.key).slide = h.sliderAt(it, local.X)
		}
		press.pointer = p
		return true
	case press.control != "" || press.scrim != "" || press.menuPick != "":
		if math.Hypot(p.X-press.start.X, p.Y-press.start.Y) > viewTapSlop {
			press.control, press.scrim, press.menuPick = "", "", ""
		}
		press.pointer = p
		return true
	}
	return false
}

// controlUp ends a press on a control. It reports whether it handled the
// press and whether that ran an action.
func (h *viewHost) controlUp(press *viewPress, p viewPoint, commit bool) (handled, acted bool) {
	switch {
	case press.slider != "":
		it := h.items[press.slider]
		if it == nil || it.view.Kind != nativeui.ViewSlider {
			return true, false
		}
		state := h.nodeState(it.key)
		state.sliding = false
		if !commit || it.view.Disabled {
			return true, false
		}
		value := state.slide
		if value == viewSnapSlider(it.view, it.view.SliderValue) && !state.slidePending {
			return true, false
		}
		return true, h.commitSlider(it, value)
	case press.scrim != "":
		it := h.items[press.scrim]
		if !commit || it == nil {
			return true, false
		}
		local := h.localPoint(h.visualsAt(h.now()), it, p)
		if it.panel.contains(local) {
			return true, false
		}
		return true, h.dismiss(it)
	case press.menuPick != "":
		it := h.items[press.menuPick]
		if !commit || it == nil || !h.targetable(it) {
			return true, false
		}
		h.focus = it.key
		return true, h.pick(it, press.segment)
	case press.control != "":
		it := h.items[press.control]
		if !commit || it == nil || !h.targetable(it) {
			return true, false
		}
		if it.view.PickerStyle == "menu" {
			h.openMenu(it)
			return true, false
		}
		local := h.localPoint(h.visualsAt(h.now()), it, p)
		if i := viewSegmentAt(it, local.X); i == press.segment {
			return true, h.pick(it, i)
		}
		return true, false
	}
	return false, false
}

// viewKey is a key the view handles for its focused control.
type viewKey uint8

const (
	viewKeyEscape viewKey = iota
	viewKeyUp
	viewKeyDown
	viewKeyLeft
	viewKeyRight
	viewKeyHome
	viewKeyEnd
	viewKeyPageUp
	viewKeyPageDown
	viewKeyActivate
)

// controlKey runs a key for an open menu, an overlay or the focused
// control. It reports whether the view took the key and whether that ran
// an action.
func (h *viewHost) controlKey(key viewKey) (handled, acted bool) {
	if h.menu != "" {
		it := h.items[h.menu]
		if it == nil {
			h.menu = ""
			return false, false
		}
		n := len(it.view.Options)
		switch key {
		case viewKeyEscape:
			h.menu = ""
		case viewKeyUp:
			h.menuIndex = max(0, h.menuIndex-1)
		case viewKeyDown:
			h.menuIndex = min(n-1, h.menuIndex+1)
		case viewKeyHome:
			h.menuIndex = 0
		case viewKeyEnd:
			h.menuIndex = n - 1
		case viewKeyActivate:
			h.menu = ""
			return true, h.pick(it, h.menuIndex)
		}
		return true, false
	}
	if key == viewKeyEscape {
		top := h.topOverlay()
		if top == nil {
			return false, false
		}
		return true, h.dismiss(top)
	}
	it := h.items[h.focus]
	if it == nil || !h.targetable(it) {
		return false, false
	}
	v := it.view
	switch v.Kind {
	case nativeui.ViewTextInput:
		// Arrows move the caret, and Return submits, in editKey.
		return key != viewKeyActivate, false
	case nativeui.ViewSlider:
		value, step := h.sliderValue(it), viewSliderStep(v)
		next := value
		switch key {
		case viewKeyLeft, viewKeyDown:
			next = value - step
		case viewKeyRight, viewKeyUp:
			next = value + step
		case viewKeyPageDown:
			next = value - 10*step
		case viewKeyPageUp:
			next = value + 10*step
		case viewKeyHome:
			next = v.Min
		case viewKeyEnd:
			next = v.Max
		default:
			return key == viewKeyActivate, false
		}
		if next = viewSnapSlider(v, next); next == value {
			return true, false
		}
		return true, h.commitSlider(it, next)
	case nativeui.ViewPicker:
		n := len(v.Options)
		at := viewPickerIndex(v, h.pickerSelected(it))
		if v.PickerStyle == "menu" {
			if key == viewKeyActivate || key == viewKeyDown || key == viewKeyUp {
				h.openMenu(it)
				return true, false
			}
			return false, false
		}
		next := at
		switch key {
		case viewKeyLeft, viewKeyUp:
			next = (max(0, at) - 1 + n) % n
		case viewKeyRight, viewKeyDown:
			next = (at + 1) % n
		case viewKeyHome:
			next = 0
		case viewKeyEnd:
			next = n - 1
		case viewKeyActivate:
			return true, false
		default:
			return false, false
		}
		return true, h.pick(it, next)
	}
	return false, false
}

// tickControls runs text inputs' ChangeActions that are due, and reports
// whether it ran one and whether one is still waiting.
func (h *viewHost) tickControls(now time.Time) (acted, waiting bool) {
	for _, it := range h.order {
		if it.view.Kind != nativeui.ViewTextInput {
			continue
		}
		state := h.states[it.key]
		if state == nil || state.edit == nil || state.edit.due.IsZero() {
			continue
		}
		e := state.edit
		if now.Before(e.due) {
			waiting = true
			continue
		}
		e.due, e.dirty = time.Time{}, false
		if it.view.ChangeAction != "" && !it.view.Disabled {
			acted = h.dispatch(it.view.ChangeAction, viewWithValue(it.view.Values, e.value)) || acted
		}
	}
	return acted, waiting
}

// --- images ---

// viewMaxImageSide caps a decoded image's side in pixels.
const viewMaxImageSide = 4096

// viewMaxImageBytes caps a data image's decoded bytes. view/v1 validation
// already refuses a source over 512 KiB; this keeps the decoder bounded
// without relying on that.
const viewMaxImageBytes = 512 << 10

type viewDecodedImage struct {
	img  image.Image
	w, h int
	ok   bool
}

// viewImages keeps decoded data images by source. The cache is small:
// a view shows few images and their sources are at most 512 KiB.
var viewImages struct {
	sync.Mutex
	entries map[string]*viewDecodedImage
}

// viewDecode decodes a data: image source, or reports false for any other
// source, which the desktop window shows as its placeholder.
func viewDecode(source string) *viewDecodedImage {
	if !strings.HasPrefix(source, "data:image/") {
		return &viewDecodedImage{}
	}
	viewImages.Lock()
	defer viewImages.Unlock()
	if d := viewImages.entries[source]; d != nil {
		return d
	}
	if viewImages.entries == nil || len(viewImages.entries) >= 64 {
		viewImages.entries = map[string]*viewDecodedImage{}
	}
	d := &viewDecodedImage{}
	viewImages.entries[source] = d
	_, payload, found := strings.Cut(source, ";base64,")
	if !found || base64.StdEncoding.DecodedLen(len(payload)) > viewMaxImageBytes+2 {
		return d
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return d
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > viewMaxImageSide || config.Height > viewMaxImageSide {
		return d
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return d
	}
	d.img, d.w, d.h, d.ok = img, config.Width, config.Height, true
	return d
}

// viewImageBounds is the size of an image source in logical pixels, when
// the desktop window can show it.
func viewImageBounds(source string) (w, h int, ok bool) {
	d := viewDecode(source)
	return d.w, d.h, d.ok
}

// viewImageSpec is an image node's picture fitted in a w by h box.
type viewImageSpec struct {
	source      string
	w, h        float64
	mode        string
	tint        viewColor
	tinted      bool
	placeholder viewColor
	radius      float64
}

func (s viewImageSpec) key(scale float64) string {
	hash := fnv.New64a()
	hash.Write([]byte(s.source))
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	key := "img:" + strconv.FormatUint(hash.Sum64(), 36) + ":" + f(s.w) + "x" + f(s.h) + ":" + s.mode + ":" +
		s.placeholder.key() + ":" + f(s.radius) + ":" + f(scale)
	if s.tinted {
		key += ":" + s.tint.key()
	}
	return key
}

// rasterViewImage draws spec at scale device pixels per logical pixel: the
// placeholder, then the picture fitted by its content mode, tinted when it
// is a template, all inside the spec's rounded corners.
func rasterViewImage(spec viewImageSpec, scale float64) *image.RGBA {
	pw := min(viewMaxRaster, max(1, int(math.Ceil(spec.w*scale))))
	ph := min(viewMaxRaster, max(1, int(math.Ceil(spec.h*scale))))
	bounds := image.Rect(0, 0, pw, ph)
	layer := image.NewRGBA(bounds)
	if spec.placeholder.A > 0 {
		draw.Draw(layer, bounds, image.NewUniform(spec.placeholder.nrgba()), image.Point{}, draw.Src)
	}
	if d := viewDecode(spec.source); d.ok {
		iw, ih := float64(d.w), float64(d.h)
		fw, fh := float64(pw), float64(ph)
		var dw, dh float64
		switch spec.mode {
		case "fill":
			dw, dh = fw, fh
		case "cover":
			k := max(fw/iw, fh/ih)
			dw, dh = iw*k, ih*k
		case "center":
			dw, dh = iw*scale, ih*scale
		default:
			k := min(fw/iw, fh/ih)
			dw, dh = iw*k, ih*k
		}
		x0, y0 := (fw-dw)/2, (fh-dh)/2
		rect := image.Rect(int(math.Round(x0)), int(math.Round(y0)), int(math.Round(x0+dw)), int(math.Round(y0+dh)))
		picture := image.NewRGBA(bounds)
		xdraw.CatmullRom.Scale(picture, rect, d.img, d.img.Bounds(), xdraw.Over, nil)
		if spec.tinted {
			tint := spec.tint.nrgba()
			for i := 0; i < len(picture.Pix); i += 4 {
				a := uint32(picture.Pix[i+3]) * uint32(tint.A) / 255
				picture.Pix[i+0] = uint8(uint32(tint.R) * a / 255)
				picture.Pix[i+1] = uint8(uint32(tint.G) * a / 255)
				picture.Pix[i+2] = uint8(uint32(tint.B) * a / 255)
				picture.Pix[i+3] = uint8(a)
			}
		}
		draw.Draw(layer, bounds, picture, image.Point{}, draw.Over)
	}
	if spec.radius <= 0 {
		return layer
	}
	mask := image.NewAlpha(bounds)
	z := vector.NewRasterizer(pw, ph)
	viewPolygon(z, viewRoundRect(0, 0, spec.w, spec.h, spec.radius), scale, false)
	z.Draw(mask, bounds, image.Opaque, image.Point{})
	out := image.NewRGBA(bounds)
	draw.DrawMask(out, bounds, layer, image.Point{}, mask, image.Point{}, draw.Src)
	return out
}

// viewClipRadius is the corner radius a ClipShape gives a w by h node, or
// fallback without one.
func viewClipRadius(st nativeui.ViewStyle, w, h, fallback float64) float64 {
	switch st.ClipShape {
	case "circle", "capsule":
		return min(w, h) / 2
	case "rounded-rect":
		if st.Border != nil && st.Border.Radius > 0 {
			return st.Border.Radius
		}
		return 12
	}
	return fallback
}
