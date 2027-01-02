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

func (t TextArea) Handle(n *view.Node, e view.Event) bool {
	if paste, ok := e.(view.PasteEvent); ok && t.OnPaste != nil && t.OnPaste(paste.Text) {
		return true
	}
	st := n.State().(*textAreaState)
	value := t.Value
	method := n.Tree().Method
	st.ensureLines(value)
	numLines := len(st.lineStarts)
	st.cursor = min(st.cursor, len(value))
	cur := st.cursor
	row := st.rowOf(cur)
	lineStart, lineEnd := st.lineBounds(value, row)

	var curLine textLine
	curLineLoaded := false
	loadCurLine := func() textLine {
		if !curLineLoaded {
			curLine = st.lineAt(method, value, row)
			curLineLoaded = true
		}
		return curLine
	}

	edit := func(v string, at int) {
		st.cursor, st.want = at, -1
		if t.OnChange != nil && v != value {
			t.OnChange(v)
		}
	}
	insert := func(text string) {
		if t.OnChange != nil {
			text = limitInsert(text, value, t.MaxLength)
			edit(value[:cur]+text+value[cur:], cur+len(text))
		}
	}
	vertical := func(to int) {
		if st.want < 0 {
			st.want = colOf(loadCurLine(), cur)
		}
		to = min(max(to, 0), numLines-1)
		st.cursor = offsetAt(st.lineAt(method, value, to), st.want)
	}
	prev := func() int {
		line := loadCurLine()
		for i := len(line.units) - 1; i >= 0; i-- {
			if line.units[i].start < cur {
				return line.units[i].start
			}
		}
		return max(lineStart-1, 0) // join with the line above
	}
	next := func() int {
		line := loadCurLine()
		for _, u := range line.units {
			if u.end > cur {
				return u.end
			}
		}
		return min(lineEnd+1, len(value))
	}

	switch e := e.(type) {
	case view.PasteEvent:
		if t.OnChange == nil {
			return false
		}
		insert(pasteText(e.Text, true))
		return true
	case *view.PointerEvent:
		switch {
		case e.Kind == view.Wheel:
			st.by(wheel(e))
		case (e.Kind == view.Press || e.Kind == view.Drag) && e.Button == input.ButtonLeft:
			r := min(max(st.offset+e.Local.Y, 0), numLines-1)
			st.cursor, st.want = offsetAt(st.lineAt(method, value, r), e.Local.X+st.left), -1
		default:
			return e.Kind == view.Release
		}
		return true
	case view.KeyEvent:
		k := e.Key
		ctrl, alt := k.Mods&input.ModCtrl != 0, k.Mods&input.ModAlt != 0
		switch {
		case k.Code == input.KeyUp:
			if row == 0 {
				st.cursor, st.want = lineStart, -1
			} else {
				vertical(row - 1)
			}
			return true
		case k.Code == input.KeyDown:
			if row == numLines-1 {
				st.cursor, st.want = lineEnd, -1
			} else {
				vertical(row + 1)
			}
			return true
		case k.Code == input.KeyPageUp:
			vertical(row - max(st.view-1, 1))
			return true
		case k.Code == input.KeyPageDown:
			vertical(row + max(st.view-1, 1))
			return true
		}
		st.want = -1
		switch {
		case k.Code == input.KeyLeft, k.Code == input.KeyRune && ctrl && k.Rune == 'b':
			st.cursor = prev()
		case k.Code == input.KeyRight, k.Code == input.KeyRune && ctrl && k.Rune == 'f':
			st.cursor = next()
		case k.Code == input.KeyHome && ctrl:
			st.cursor = 0
		case k.Code == input.KeyEnd && ctrl:
			st.cursor = len(value)
		case k.Code == input.KeyHome, k.Code == input.KeyRune && ctrl && k.Rune == 'a':
			st.cursor = lineStart
		case k.Code == input.KeyEnd, k.Code == input.KeyRune && ctrl && k.Rune == 'e':
			st.cursor = lineEnd
		case k.Code == input.KeyBackspace:
			at := prev()
			edit(value[:at]+value[cur:], at)
		case k.Code == input.KeyDelete, k.Code == input.KeyRune && ctrl && k.Rune == 'd':
			edit(value[:cur]+value[next():], cur)
		case k.Code == input.KeyRune && ctrl && k.Rune == 'k':
			end := lineEnd
			if cur == end {
				end = next() // at the end of a line, join the next one
			}
			edit(value[:cur]+value[end:], cur)
		case k.Code == input.KeyEnter && k.Mods == 0:
			insert("\n")
		case k.Code == input.KeyRune && !ctrl && !alt:
			insert(string(k.Rune))
		default:
			return false
		}
		return true
	}
	return false
}
