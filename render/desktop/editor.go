//go:build windows || darwin || linux

package desktop

import (
	"image"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

type gpuTextInput struct {
	key                      string
	preedit                  string
	preeditStart, preeditEnd int // the IME's target-clause selection within preedit, in bytes
	composer                 textinput.Composer
}

func (p placedNode) isText() bool { return p.node.kind == inputNode || p.node.kind == areaNode }

// displayText is used for painting and measuring, including preedit. The
// editing buffer still uses byte offsets into the original string.
func (p placedNode) displayText(value string) string {
	if p.node.value.(Field).secure {
		return strings.Repeat("•", utf8.RuneCountInString(value))
	}
	return value
}

func (p placedNode) clipboardSelection(start, end int) string {
	if p.node.value.(Field).secure {
		return ""
	}
	return p.state.edit.value[start:end]
}

func (p placedNode) editBox() image.Rectangle {
	box := p.box
	if p.node.value.(Field).Label != "" {
		box.Min.Y = min(box.Max.Y, box.Min.Y+21)
	}
	if p.node.value.(Field).Error != "" {
		box.Max.Y = max(box.Min.Y, box.Max.Y-21)
	}
	return box
}

func (p placedNode) textClip() image.Rectangle {
	box := p.editBox()
	clip := image.Rectangle{
		Min: box.Min.Add(image.Pt(8, 4)),
		Max: box.Max.Sub(image.Pt(8, 4)),
	}
	// A single-line input centers its one line in the box.
	if p.node.kind == inputNode && clip.Dy() > textLineHeight {
		clip.Min.Y += (clip.Dy() - textLineHeight) / 2
		clip.Max.Y = clip.Min.Y + textLineHeight
	}
	return clip
}

// fieldFace is the face a field's text is measured in, in logical pixels:
// the proportional UI face, or the monospaced face for a Mono field.
func (w *gpuWindow) fieldFace(item placedNode) *text.GoTextFace {
	if item.node.value.(Field).Mono {
		return w.theme.mono
	}
	return w.theme.body
}

// fieldPaintFace is fieldFace at the display's scale, for drawing.
func (w *gpuWindow) fieldPaintFace(item placedNode) *text.GoTextFace {
	if item.node.value.(Field).Mono {
		return w.paintTheme.mono
	}
	return w.paintTheme.body
}

func (w *gpuWindow) fieldAdvance(item placedNode, start, end int) float64 {
	value := item.state.edit.value
	face := w.fieldFace(item)
	if len(item.node.bold) == 0 {
		return text.Advance(item.displayText(value[start:end]), face)
	}
	var width float64
	textParts(value, item.node.bold, start, end, func(part string, bold bool) {
		runFace := face
		if bold {
			runFace = w.theme.heading
		}
		width += text.Advance(part, runFace)
	})
	return width
}

func visibleTextLines(item placedNode) int { return max(1, item.textClip().Dy()/textLineHeight) }

// wrapText wraps a text area's lines to its width, so a long line reads on
// the lines below rather than running out of view. Callers wrap before they
// count or place lines.
func (w *gpuWindow) wrapText(item placedNode) {
	if item.node.kind != areaNode || item.state == nil || item.state.edit == nil {
		return
	}
	face := w.fieldFace(item)
	item.state.edit.wrap(item.textClip().Dx()-2, face, item.node.bold, func(start, end int) float64 {
		return w.fieldAdvance(item, start, end)
	})
}

func (w *gpuWindow) caret(item placedNode) image.Point {
	w.wrapText(item)
	b := item.state.edit
	clip := item.textClip()
	line := b.line(b.cursor)
	x := int(w.fieldAdvance(item, b.lines[line], b.cursor))
	return image.Pt(clip.Min.X+x-b.scrollX, clip.Min.Y+(line-b.scrollLine)*textLineHeight)
}

func (w *gpuWindow) revealCaret(item placedNode) {
	w.keepCaret(item)
	// A field in a scroll area comes back into view as it is edited.
	w.scene.reveal(item.node.key)
}

// keepCaret scrolls a field's text so its caret is inside the field. It
// leaves any scroll area holding the field where it is.
func (w *gpuWindow) keepCaret(item placedNode) {
	w.wrapText(item)
	b := item.state.edit
	line := b.line(b.cursor)
	b.scrollLine = max(0, min(line, max(b.scrollLine, line-visibleTextLines(item)+1)))
	x := int(w.fieldAdvance(item, b.lines[line], b.cursor))
	width := max(1, item.textClip().Dx()-2)
	b.scrollX = max(0, min(x, max(b.scrollX, x-width)))
}

// revealPreedit keeps the composition visible: the caret an IME user sees sits
// at the end of the preedit, which grows past the committed text's caret.
func (w *gpuWindow) revealPreedit(item placedNode) {
	w.wrapText(item)
	b := item.state.edit
	line := b.line(b.cursor)
	b.scrollLine = max(0, min(line, max(b.scrollLine, line-visibleTextLines(item)+1)))
	start, _ := b.selection()
	lo, _ := b.lineBounds(line)
	from := max(start, lo)
	x := int(text.Advance(item.displayText(b.value[lo:from]+w.text.preedit), w.fieldFace(item)))
	width := max(1, item.textClip().Dx()-2)
	b.scrollX = max(0, min(x, max(b.scrollX, x-width)))
	w.scene.reveal(item.node.key)
}

func (w *gpuWindow) textPosition(item placedNode, point image.Point) int {
	w.wrapText(item)
	b := item.state.edit
	clip := item.textClip()
	line := max(0, min(len(b.lines)-1, b.scrollLine+(point.Y-clip.Min.Y)/textLineHeight))
	return w.stopNear(item, line, float64(point.X-clip.Min.X+b.scrollX))
}

// stopNear returns the caret stop on a line nearest x, measured in the
// field's face from the line's start: the first stop whose next
// character's middle lies past x.
func (w *gpuWindow) stopNear(item placedNode, line int, x float64) int {
	b := item.state.edit
	start, end := b.lines[line], b.lineEnd(line)
	left, _ := slices.BinarySearch(b.stops, start)
	right, _ := slices.BinarySearch(b.stops, end)
	i := sort.Search(right-left, func(i int) bool {
		a := w.fieldAdvance(item, start, b.stops[left+i])
		z := w.fieldAdvance(item, start, b.stops[left+i+1])
		return (a+z)/2 >= x
	})
	return b.stops[left+i]
}

// verticalPosition is where Up (delta -1) or Down (+1) puts the caret in a
// text area: the stop on the next line nearest the caret's x, or the x the
// last Up or Down aimed for.
func (w *gpuWindow) verticalPosition(item placedNode, delta int) int {
	w.wrapText(item)
	b := item.state.edit
	line := b.line(b.cursor)
	if !b.keepGoal {
		b.goalX = w.fieldAdvance(item, b.lines[line], b.cursor)
	}
	next := max(0, min(len(b.lines)-1, line+delta))
	if next == line {
		return b.cursor
	}
	return w.stopNear(item, next, b.goalX)
}

func (w *gpuWindow) confirmInput() {
	if w.text.key != "" {
		w.text.composer.Confirm()
		w.text.key, w.text.preedit = "", ""
	}
}

func (w *gpuWindow) startInput(key string) {
	if w.kb().update == nil {
		return
	}
	item, ok := w.scene.find(key)
	// Secure inputs use direct keyboard characters. Starting a composer on
	// Windows would associate the input method with the window again.
	if !ok || !item.isText() || item.node.value.(Field).secure {
		return
	}
	w.text.key = key
	w.text.composer = textinput.Composer{
		OnNewSession: func() *textinput.SessionOptions {
			item, ok := w.scene.find(key)
			if !ok || !item.editable() || item.node.value.(Field).secure {
				return nil
			}
			b := item.state.edit
			start, end := b.selection()
			caret := w.caret(item)
			clip := item.textClip()
			if item.scroll != "" {
				// Keep the input method's window by the visible part of
				// a field scrolled partly out of view, or at the edge of
				// the area when it is scrolled wholly out of view.
				if visible := clip.Intersect(item.clip); !visible.Empty() {
					clip = visible
				} else {
					clip = item.clip
				}
			}
			caret.X = max(clip.Min.X, min(caret.X, clip.Max.X))
			caret.Y = max(clip.Min.Y, min(caret.Y, clip.Max.Y))
			return &textinput.SessionOptions{
				CaretBounds:     w.deviceScale.rect(image.Rectangle{Min: caret, Max: caret.Add(image.Pt(2, textLineHeight))}),
				TextBeforeCaret: b.value[:start], TextAfterCaret: b.value[end:],
			}
		},
		OnComposition: func(c *textinput.Composition) {
			start, end := c.SelectionRangeInBytes()
			w.preeditChanged(key, c.Text(), start, end)
		},
		OnCommit: func(c *textinput.Commit) {
			before, after := c.IsSurroundingTextReplaced()
			prefix, suffix := c.SurroundingText()
			w.commitInput(key, c.Text(), before || after, prefix, suffix)
		},
	}
}

// preeditChanged mirrors one IME composition update: a non-empty preedit
// carrying the IME's target-clause selection, or an empty one when the IME
// cancelled. The clause range is clamped because IME offsets are untrusted.
func (w *gpuWindow) preeditChanged(key, text string, selStart, selEnd int) {
	item, ok := w.scene.find(key)
	if !ok || !item.isText() || item.node.value.(Field).secure {
		return
	}
	selStart, selEnd = max(0, min(selStart, len(text))), max(0, min(selEnd, len(text)))
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}
	w.text.preedit, w.text.preeditStart, w.text.preeditEnd = text, selStart, selEnd
	if text != "" {
		w.revealPreedit(item)
	}
}

// commitInput applies one IME commit. Typically the committed text replaces
// the current selection; when the IME replaced surrounding text, the commit's
// prefix and suffix carry what remains of the text the session started with,
// and the replaced range is derived from their lengths. The offsets are
// checked against the current buffer so a stale session cannot corrupt it.
func (w *gpuWindow) commitInput(key, text string, replaced bool, prefix, suffix string) {
	item, ok := w.scene.find(key)
	if !ok || !item.editable() || item.node.value.(Field).secure {
		return
	}
	b := item.state.edit
	start, end := b.selection()
	if replaced {
		start, end = len(prefix), len(b.value)-len(suffix)
	}
	if start >= 0 && end >= start && end <= len(b.value) {
		w.replaceInput(item, start, end, text)
	}
}

func (w *gpuWindow) insertSecureInput(key string, chars []rune) bool {
	if len(chars) == 0 || key != w.scene.focus {
		return false
	}
	item, ok := w.scene.find(key)
	if !ok || !item.editable() || !item.node.value.(Field).secure {
		return false
	}
	start, end := item.state.edit.selection()
	w.replaceInput(item, start, end, string(chars))
	return true
}

func (w *gpuWindow) replaceInput(item placedNode, start, end int, value string) {
	if !item.editable() {
		return
	}
	b := item.state.edit
	value = cleanInput(value, item.node.kind == areaNode)
	if b.replace(start, end, value) {
		item.node.value.(Field).Change(b.value)
		w.refresh()
	}
	if next, ok := w.scene.find(item.node.key); ok && next.state == item.state {
		w.revealCaret(next)
	}
}

// resumeInput starts an input session for the focused text field when it
// has none: after the focus moved to it, or after its scroll area moved and
// ended the old session. Either way the area stays put. The focus change
// already brought the field into view, and scrolling the area back here
// would undo the wheel, the scroll bar and Page Up and Page Down.
func (w *gpuWindow) resumeInput(item placedNode) {
	if w.text.key == item.node.key {
		return
	}
	w.confirmInput()
	w.keepCaret(item)
	w.startInput(item.node.key)
}

type gpuKeyboardSource struct {
	focused           func() bool
	chars             func([]rune) []rune
	justPressed       func(ebiten.Key) bool
	pressed           func(ebiten.Key) bool
	appendJustPressed func([]ebiten.Key) []ebiten.Key
	keyName           func(ebiten.Key) string
	readClipboard     func() (string, bool)
	writeClipboard    func(string) bool
	update            func(*textinput.Composer) (bool, error)
}

// gpuKeyboard supplies editor input and screen shortcuts. Tests replace
// it to run the keyboard loop without a game.
var gpuKeyboard = gpuKeyboardSource{
	focused:           ebiten.IsFocused,
	chars:             ebiten.AppendInputChars,
	justPressed:       inpututil.IsKeyJustPressed,
	pressed:           ebiten.IsKeyPressed,
	appendJustPressed: inpututil.AppendJustPressedKeys,
	keyName:           ebiten.KeyName,
	readClipboard:     readClipboard,
	writeClipboard:    writeClipboardText,
	update:            (*textinput.Composer).Update,
}

func (w *gpuWindow) insertTypedInput(key string, runes []rune) bool {
	item, ok := w.scene.find(key)
	if !ok || !item.editable() {
		return false
	}
	var filtered []rune
	for _, r := range runes {
		if r >= 0x20 && r != 0x7f {
			filtered = append(filtered, r)
		}
	}
	if len(filtered) == 0 {
		return false
	}
	b := item.state.edit
	start, end := b.selection()
	w.replaceInput(item, start, end, string(filtered))
	return true
}

func (w *gpuWindow) inputKeys(letter byte) bool {
	kb := w.kb()
	item, ok := w.scene.find(w.scene.focus)
	if !ok || !item.isText() || !item.focusable() || !kb.focused() {
		w.confirmInput()
		return false
	}
	if w.drag == item.node.key {
		return true
	}
	if item.node.value.(Field).secure {
		w.confirmInput()
		if w.insertSecureInput(item.node.key, kb.chars(nil)) {
			return true
		}
	} else if kb.update == nil {
		w.confirmInput()
		if letter == 0 && w.insertTypedInput(item.node.key, kb.chars(nil)) {
			return true
		}
	} else {
		w.resumeInput(item)
		handled, err := kb.update(&w.text.composer)
		if err != nil {
			w.err = err
			return true
		}
		if handled || w.text.preedit != "" {
			return true
		}
	}
	item, ok = w.scene.find(w.scene.focus)
	if !ok || !item.isText() || !item.focusable() {
		return false
	}
	just := kb.justPressed
	ctrl, shift := kb.pressed(shortcutKey), kb.pressed(ebiten.KeyShift)
	w.wrapText(item)
	b := item.state.edit
	start, end := b.selection()
	restart := func() { w.confirmInput() }
	move := func(pos int) {
		restart()
		b.move(pos, shift)
		w.revealCaret(item)
	}
	switch {
	case letter == 'A':
		restart()
		b.selectAll()
		w.revealCaret(item)
	case letter == 'C':
		w.copyMessage(item.clipboardSelection(start, end))
	case letter == 'X':
		if value := item.clipboardSelection(start, end); value != "" && item.editable() && w.copyText(value) {
			restart()
			w.replaceInput(item, start, end, "")
		}
	case letter == 'V':
		if value, ok := kb.readClipboard(); ok && item.editable() {
			restart()
			w.replaceInput(item, start, end, value)
		}
	case just(ebiten.KeyArrowLeft):
		pos := b.step(b.cursor, -1)
		if !shift && start != end {
			pos = start
		}
		move(pos)
	case just(ebiten.KeyArrowRight):
		pos := b.step(b.cursor, 1)
		if !shift && start != end {
			pos = end
		}
		move(pos)
	case (just(ebiten.KeyArrowUp) || just(ebiten.KeyArrowDown)) && item.node.kind == areaNode:
		delta := 1
		if just(ebiten.KeyArrowUp) {
			delta = -1
		}
		pos := w.verticalPosition(item, delta)
		goal := b.goalX
		move(pos)
		b.goalX, b.keepGoal = goal, true
	case just(ebiten.KeyHome):
		move(b.lines[b.line(b.cursor)])
	case just(ebiten.KeyEnd):
		move(b.lineEnd(b.line(b.cursor)))
	case (just(ebiten.KeyPageUp) || just(ebiten.KeyPageDown)) && item.node.kind == areaNode:
		// A page is the lines in view less one, so a line stays in view.
		delta := max(1, visibleTextLines(item)-1)
		if just(ebiten.KeyPageUp) {
			delta = -delta
		}
		pos := w.verticalPosition(item, delta)
		goal := b.goalX
		move(pos)
		b.goalX, b.keepGoal = goal, true
	case just(ebiten.KeyBackspace):
		restart()
		if start == end {
			start = b.step(start, -1)
		}
		w.replaceInput(item, start, end, "")
	case just(ebiten.KeyDelete):
		restart()
		if start == end {
			end = b.step(end, 1)
		}
		w.replaceInput(item, start, end, "")
	case just(ebiten.KeyEnter):
		restart()
		field := item.node.value.(Field)
		if item.node.kind == areaNode && !ctrl {
			w.replaceInput(item, start, end, "\n")
		} else if field.Submit != nil {
			field.Submit()
			w.refresh()
		}
	default:
		return false
	}
	// Restart now so the very next character goes to the new caret session.
	if next, ok := w.scene.find(w.scene.focus); w.err == nil && w.text.key == "" && ok && next.isText() && next.focusable() && kb.update != nil {
		w.startInput(next.node.key)
		if w.text.key != "" {
			_, w.err = kb.update(&w.text.composer)
		}
	}
	return true
}

// wrappedLines is how many lines a text area draws.
func (w *gpuWindow) wrappedLines(item placedNode) int {
	w.wrapText(item)
	return len(item.state.edit.lines)
}
