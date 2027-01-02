package cell

import (
	"image"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/tui/uni"
)

// Cell is one terminal cell. Text is one grapheme cluster of display Width 1
// or 2. A width-2 cell is followed by a continuation cell with empty Text and
// Width 0, which carries the same style.
type Cell struct {
	Text     string
	Width    uint8
	Style    Style
	Reserved bool
}

// Blank is an empty cell in the default style.
var Blank = Cell{Text: " ", Width: 1}

// IsContinuation reports whether c is the right half of a wide cell.
func (c Cell) IsContinuation() bool { return c.Width == 0 }

// Replacement is drawn in place of text that may not reach the terminal.
const Replacement = "�"

var asciiText [128]string

func init() {
	for i := 0x20; i < 0x7f; i++ {
		asciiText[i] = string(rune(i))
	}
}

// Buffer is a grid of cells. Its methods keep wide cells consistent: a write
// over either half of a wide cell blanks the other half.
type Buffer struct {
	width, height int
	cells         []Cell
	images        []ImagePlacement
	nextImage     uint32
	dirtyRows     []bool
	dirtyMinX     []int
	dirtyMaxX     []int
	// drawnBy cleared the dirty cells last; any other renderer compares all.
	drawnBy  *Renderer
	anyDirty bool
	gen      uint64
}

// NewBuffer returns a width by height buffer of blank cells.
func NewBuffer(width, height int) *Buffer {
	b := &Buffer{}
	b.Resize(width, height)
	return b
}

// Width returns the number of columns.
func (b *Buffer) Width() int { return b.width }

// Height returns the number of rows.
func (b *Buffer) Height() int { return b.height }

// Resize sets the size and blanks every cell.
func (b *Buffer) Resize(width, height int) {
	width, height = max(width, 0), max(height, 0)
	b.width, b.height = width, height
	if cap(b.cells) >= width*height {
		b.cells = b.cells[:width*height]
	} else {
		b.cells = make([]Cell, width*height)
	}
	if cap(b.dirtyRows) >= height {
		b.dirtyRows = b.dirtyRows[:height]
		b.dirtyMinX = b.dirtyMinX[:height]
		b.dirtyMaxX = b.dirtyMaxX[:height]
	} else {
		b.dirtyRows = make([]bool, height)
		b.dirtyMinX = make([]int, height)
		b.dirtyMaxX = make([]int, height)
	}
	b.Clear()
}

// Clear blanks every cell in the default style.
func (b *Buffer) Clear() {
	clear(b.images)
	b.images = b.images[:0]
	b.nextImage = 0
	if len(b.cells) > 0 {
		b.cells[0] = Blank
		for n := 1; n < len(b.cells); n *= 2 {
			copy(b.cells[n:], b.cells[:n])
		}
	}
	b.gen++
	b.markAllDirty()
}

func (b *Buffer) markAllDirty() {
	for y := 0; y < b.height; y++ {
		b.dirtyRows[y] = true
		b.dirtyMinX[y] = 0
		b.dirtyMaxX[y] = b.width
	}
	b.anyDirty = b.height > 0 && b.width > 0
}

func (b *Buffer) markDirty(y, x0, x1 int) {
	if x0 < 0 {
		x0 = 0
	}
	if x1 > b.width {
		x1 = b.width
	}
	if x0 >= x1 {
		return
	}
	if !b.dirtyRows[y] {
		b.dirtyRows[y] = true
		b.dirtyMinX[y] = x0
		b.dirtyMaxX[y] = x1
	} else {
		if x0 < b.dirtyMinX[y] {
			b.dirtyMinX[y] = x0
		}
		if x1 > b.dirtyMaxX[y] {
			b.dirtyMaxX[y] = x1
		}
	}
	b.anyDirty = true
}

func (b *Buffer) clearDirty() {
	if !b.anyDirty {
		return
	}
	clear(b.dirtyRows)
	b.anyDirty = false
}

// At returns the cell at x, y, or Blank outside the buffer.
func (b *Buffer) At(x, y int) Cell {
	if x < 0 || y < 0 || x >= b.width || y >= b.height {
		return Blank
	}
	return b.cells[y*b.width+x]
}

// Fill sets a rectangle to blanks in style s, clipped to the buffer.
func (b *Buffer) Fill(x, y, width, height int, s Style) {
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+width, b.width), min(y+height, b.height)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	if len(b.images) != 0 {
		for row := y0; row < y1; row++ {
			left, right := x0, x1
			rSlice := b.cells[row*b.width : (row+1)*b.width]
			if rSlice[left].Width == 0 && left > 0 {
				left--
			}
			if rSlice[right-1].Width == 2 && right < b.width {
				right++
			}
			b.cutImages(image.Rect(left, row, right, row+1))
		}
	}
	fillCell := Cell{Text: " ", Width: 1, Style: s}
	for row := y0; row < y1; row++ {
		rSlice := b.cells[row*b.width : (row+1)*b.width]
		d0, d1 := x0, x1
		if rSlice[x0].Width == 0 && x0 > 0 {
			rSlice[x0-1] = Cell{Text: " ", Width: 1, Style: rSlice[x0-1].Style}
			d0 = x0 - 1
		}
		if rSlice[x1-1].Width == 2 && x1 < b.width {
			rSlice[x1] = Cell{Text: " ", Width: 1, Style: rSlice[x1-1].Style}
			d1 = x1 + 1
		}
		for col := x0; col < x1; col++ {
			rSlice[col] = fillCell
		}
		b.markDirty(row, d0, d1)
	}
}

// Set writes one grapheme of the given display width at x, y and returns the
// number of columns it used: width, or 0 when nothing was written.
//
// Text containing control characters, invalid UTF-8, or only zero-width code
// points (with a positive width supplied) is drawn as U+FFFD.
// A width-2 grapheme that does not fit in the last column becomes a blank.
func (b *Buffer) Set(x, y int, text string, width int, s Style) int {
	if x < 0 || y < 0 || x >= b.width || y >= b.height || width <= 0 {
		return 0
	}
	width = min(width, 2)
	if len(b.images) != 0 {
		left, right := x, min(x+width, b.width)
		if b.At(x, y).Width == 0 {
			left--
		}
		if b.At(right-1, y).Width == 2 {
			right++
		}
		b.cutImages(image.Rect(left, y, right, y+1))
	}
	text = safeText(text)
	if width == 2 && x == b.width-1 {
		text, width = " ", 1
	}
	row := b.cells[y*b.width : (y+1)*b.width]
	d0, d1 := b.release(row, x)
	if width == 2 {
		r0, r1 := b.release(row, x+1)
		d0, d1 = min(d0, r0), max(d1, r1)
		row[x] = Cell{Text: text, Width: 2, Style: s}
		row[x+1] = Cell{Width: 0, Style: s}
		b.markDirty(y, d0, max(d1, x+2))
		return 2
	}
	row[x] = Cell{Text: text, Width: 1, Style: s}
	b.markDirty(y, d0, max(d1, x+1))
	return 1
}

// release blanks the other half of any wide cell occupying column x, so x
// can be overwritten, and returns the modified column range [lo, hi).
func (b *Buffer) release(row []Cell, x int) (int, int) {
	switch c := row[x]; {
	case c.Width == 0 && x > 0:
		row[x-1] = Cell{Text: " ", Width: 1, Style: row[x-1].Style}
		return x - 1, x + 1
	case c.Width == 2 && x+1 < len(row):
		row[x+1] = Cell{Text: " ", Width: 1, Style: c.Style}
		return x, x + 2
	}
	return x, x + 1
}

// safeText returns text if it is valid UTF-8 with a printable base, else
// Replacement. Marks and selectors with a base remain part of its cluster.
func safeText(text string) string {
	if len(text) == 1 {
		if c := text[0]; c >= 0x20 && c < 0x7f {
			return asciiText[c]
		}
		return Replacement
	}
	if text == "" {
		return " "
	}
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && n == 1 || r < 0x20 || r >= 0x7f && r <= 0x9f {
			return Replacement
		}
		i += n
	}
	if uni.Graphemes.Width(text) == 0 {
		return Replacement
	}
	return text
}
