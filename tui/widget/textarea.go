package widget

import (
	"sort"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/layout"
	"github.com/DonaldMurillo/gofastr-native/tui/uni"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
)

// TextArea is a multi-line text field without soft wrap: long lines
// scroll sideways. Like Input it is controlled through Value and
// OnChange. Enter inserts a newline; Tab is left for focus traversal.
type TextArea struct {
	Value       string
	Placeholder string
	OnChange    func(string)
	// MaxLength limits the value in runes; zero means unlimited.
	MaxLength int
	// OnPaste receives raw text first; true consumes the paste.
	OnPaste     func(text string) bool
	AutoFocused bool
	Style       cell.Style
	FocusStyle  cell.Style
}

type textAreaState struct {
	scroller
	cursor     int // byte offset
	left       int // first visible column
	want       int // column Up and Down aim for, -1 to use the cursor's
	at         layout.Point
	cachedVal  string
	lineStarts []int
}

func (TextArea) NewState() any                                           { return &textAreaState{want: -1} }
func (t TextArea) Focusable() bool                                       { return true }
func (t TextArea) AutoFocus() bool                                       { return t.AutoFocused }
func (t TextArea) Layout(_ *view.Node, c layout.Constraints) layout.Size { return c.Max() }

// textLine is one line of the value: its byte range and units.
type textLine struct {
	start, end int
	units      []unit
}

func (st *textAreaState) ensureLines(s string) {
	if st.lineStarts != nil && st.cachedVal == s {
		return
	}
	starts := st.lineStarts[:0]
	starts = append(starts, 0)
	for pos := 0; pos < len(s); {
		nl := strings.IndexByte(s[pos:], '\n')
		if nl < 0 {
			break
		}
		pos += nl + 1
		starts = append(starts, pos)
	}
	st.lineStarts = starts
	st.cachedVal = s
}

func (st *textAreaState) lineBounds(s string, row int) (start, end int) {
	start = st.lineStarts[row]
	if row+1 < len(st.lineStarts) {
		return start, st.lineStarts[row+1] - 1
	}
	return start, len(s)
}

func (st *textAreaState) rowOf(offset int) int {
	row := sort.SearchInts(st.lineStarts, offset+1) - 1
	if row < 0 {
		return 0
	}
	return row
}

func (st *textAreaState) lineAt(m uni.Method, s string, row int) textLine {
	start, end := st.lineBounds(s, row)
	us := units(m, s[start:end])
	for i := range us {
		us[i].start += start
		us[i].end += start
	}
	return textLine{start: start, end: end, units: us}
}

func colOf(l textLine, offset int) int {
	col := 0
	for _, u := range l.units {
		if u.start >= offset {
			break
		}
		col += u.width
	}
	return col
}

// offsetAt returns the offset nearest column col on line l.
func offsetAt(l textLine, col int) int {
	x := 0
	for _, u := range l.units {
		if col < x+(u.width+1)/2 {
			return u.start
		}
		x += u.width
	}
	return l.end
}

func (t TextArea) Draw(n *view.Node, c *view.Canvas) {
	st := n.State().(*textAreaState)
	size := c.Size()
	style := pick(t.Style, Theme.Input)
	if n.Focused() {
		style = pick(t.FocusStyle, Theme.InputFocus)
	}
	c.Fill(layout.Rect{W: size.W, H: size.H}, style)
	st.ensureLines(t.Value)
	numLines := len(st.lineStarts)
	st.cursor = min(st.cursor, len(t.Value))
	row := st.rowOf(st.cursor)
	cursorLine := st.lineAt(c.Method(), t.Value, row)
	col := colOf(cursorLine, st.cursor)
	st.view, st.total = size.H, numLines
	st.reveal(row, row)
	if col < st.left {
		st.left = col
	}
	if col >= st.left+size.W {
		st.left = col - size.W + 1
	}
	if t.Value == "" && t.Placeholder != "" {
		c.Text(0, 0, t.Placeholder, merge(style, Theme.Placeholder))
	}
	for r := 0; r < size.H && st.offset+r < numLines; r++ {
		lineIdx := st.offset + r
		var line textLine
		if lineIdx == row {
			line = cursorLine
		} else {
			line = st.lineAt(c.Method(), t.Value, lineIdx)
		}
		x := -st.left
		for _, u := range line.units {
			if u.width > 0 && x >= 0 && x+u.width <= size.W {
				c.Set(x, r, t.Value[u.start:u.end], u.width, style)
			}
			x += u.width
		}
	}
	st.at = layout.Point{X: col - st.left, Y: row - st.offset}
}

func (t TextArea) Cursor(n *view.Node) (layout.Point, bool) {
	return n.State().(*textAreaState).at, true
}

type textAreaEditCtx struct {
	ta            TextArea
	st            *textAreaState
	method        uni.Method
	value         string
	cur           int
	row           int
	numLines      int
	lineStart     int
	lineEnd       int
	curLine       textLine
	curLineLoaded bool
}

func (c *textAreaEditCtx) loadCurLine() textLine {
	if !c.curLineLoaded {
		c.curLine = c.st.lineAt(c.method, c.value, c.row)
		c.curLineLoaded = true
	}
	return c.curLine
}

func (c *textAreaEditCtx) edit(v string, at int) {
	c.st.cursor, c.st.want = at, -1
	if c.ta.OnChange != nil && v != c.value {
		c.ta.OnChange(v)
	}
}

func (c *textAreaEditCtx) insert(text string) {
	if c.ta.OnChange != nil {
		text = limitInsert(text, c.value, c.ta.MaxLength)
		c.edit(c.value[:c.cur]+text+c.value[c.cur:], c.cur+len(text))
	}
}

func (c *textAreaEditCtx) vertical(to int) {
	if c.st.want < 0 {
		c.st.want = colOf(c.loadCurLine(), c.cur)
	}
	to = min(max(to, 0), c.numLines-1)
	c.st.cursor = offsetAt(c.st.lineAt(c.method, c.value, to), c.st.want)
}

func (c *textAreaEditCtx) prev() int {
	line := c.loadCurLine()
	for i := len(line.units) - 1; i >= 0; i-- {
		if line.units[i].start < c.cur {
			return line.units[i].start
		}
	}
	return max(c.lineStart-1, 0) // join with the line above
}

func (c *textAreaEditCtx) next() int {
	line := c.loadCurLine()
	for _, u := range line.units {
		if u.end > c.cur {
			return u.end
		}
	}
	return min(c.lineEnd+1, len(c.value))
}

func (c *textAreaEditCtx) handleVerticalKey(k input.Key) bool {
	switch k.Code {
	case input.KeyUp:
		if c.row == 0 {
			c.st.cursor, c.st.want = c.lineStart, -1
		} else {
			c.vertical(c.row - 1)
		}
		return true
	case input.KeyDown:
		if c.row == c.numLines-1 {
			c.st.cursor, c.st.want = c.lineEnd, -1
		} else {
			c.vertical(c.row + 1)
		}
		return true
	case input.KeyPageUp:
		c.vertical(c.row - max(c.st.view-1, 1))
		return true
	case input.KeyPageDown:
		c.vertical(c.row + max(c.st.view-1, 1))
		return true
	}
	return false
}

func (c *textAreaEditCtx) handleKey(k input.Key) bool {
	if c.handleVerticalKey(k) {
		return true
	}
	c.st.want = -1
	ctrl, alt := k.Mods&input.ModCtrl != 0, k.Mods&input.ModAlt != 0
	switch {
	case k.Code == input.KeyLeft, k.Code == input.KeyRune && ctrl && k.Rune == 'b':
		c.st.cursor = c.prev()
	case k.Code == input.KeyRight, k.Code == input.KeyRune && ctrl && k.Rune == 'f':
		c.st.cursor = c.next()
	case k.Code == input.KeyHome && ctrl:
		c.st.cursor = 0
	case k.Code == input.KeyEnd && ctrl:
		c.st.cursor = len(c.value)
	case k.Code == input.KeyHome, k.Code == input.KeyRune && ctrl && k.Rune == 'a':
		c.st.cursor = c.lineStart
	case k.Code == input.KeyEnd, k.Code == input.KeyRune && ctrl && k.Rune == 'e':
		c.st.cursor = c.lineEnd
	case k.Code == input.KeyBackspace:
		at := c.prev()
		c.edit(c.value[:at]+c.value[c.cur:], at)
	case k.Code == input.KeyDelete, k.Code == input.KeyRune && ctrl && k.Rune == 'd':
		c.edit(c.value[:c.cur]+c.value[c.next():], c.cur)
	case k.Code == input.KeyRune && ctrl && k.Rune == 'k':
		end := c.lineEnd
		if c.cur == end {
			end = c.next() // at the end of a line, join the next one
		}
		c.edit(c.value[:c.cur]+c.value[end:], c.cur)
	case k.Code == input.KeyEnter && k.Mods == 0:
		c.insert("\n")
	case k.Code == input.KeyRune && !ctrl && !alt:
		c.insert(string(k.Rune))
	default:
		return false
	}
	return true
}

func (t TextArea) Handle(n *view.Node, e view.Event) bool {
	if paste, ok := e.(view.PasteEvent); ok && t.OnPaste != nil && t.OnPaste(paste.Text) {
		return true
	}
	st := n.State().(*textAreaState)
	value := t.Value
	method := n.Tree().Method
	st.ensureLines(value)
	st.cursor = min(st.cursor, len(value))
	row := st.rowOf(st.cursor)
	lineStart, lineEnd := st.lineBounds(value, row)
	ctx := textAreaEditCtx{
		ta: t, st: st, method: method, value: value,
		cur: st.cursor, row: row, numLines: len(st.lineStarts),
		lineStart: lineStart, lineEnd: lineEnd,
	}
	switch e := e.(type) {
	case view.PasteEvent:
		if t.OnChange == nil {
			return false
		}
		ctx.insert(pasteText(e.Text, true))
		return true
	case *view.PointerEvent:
		switch {
		case e.Kind == view.Wheel:
			st.by(wheel(e))
		case (e.Kind == view.Press || e.Kind == view.Drag) && e.Button == input.ButtonLeft:
			r := min(max(st.offset+e.Local.Y, 0), ctx.numLines-1)
			st.cursor, st.want = offsetAt(st.lineAt(method, value, r), e.Local.X+st.left), -1
		default:
			return e.Kind == view.Release
		}
		return true
	case view.KeyEvent:
		return ctx.handleKey(e.Key)
	}
	return false
}
