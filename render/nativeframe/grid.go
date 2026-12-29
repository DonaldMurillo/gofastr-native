package nativeframe

import (
	"math"
	"math/bits"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// GridView carries a grid's layout and its last focused tile across reads.
type GridView struct {
	Columns int
	Key     int
	Focused string
}

const (
	GridGap    = 8
	GridHeight = 84
	gridWidth  = 144
)

// GridColumns fits as many columns as the pane and the author allow.
func GridColumns(width, maximum int) int {
	if maximum < 1 {
		return 0
	}
	return min(maximum, max(1, int((uint(max(0, width))+GridGap)/(gridWidth+GridGap))))
}

// GridExtent is the height of the tiles and gaps, at the renderer's scale.
func GridExtent(count, columns, height, gap int) int {
	if count <= 0 || columns <= 0 || height < 0 || gap < 0 {
		return 0
	}
	lines := 1 + (count-1)/columns
	if height > math.MaxInt/lines {
		return math.MaxInt
	}
	tiles := lines * height
	if lines > 1 && gap > (math.MaxInt-tiles)/(lines-1) {
		return math.MaxInt
	}
	return tiles + (lines-1)*gap
}

// GridSlot returns a column's left edge and width, distributing rounding
// across the row so the last tile ends at the pane's edge.
func GridSlot(width, columns, column, gap int) (int, int) {
	if width <= 0 || columns <= 0 || column < 0 || column >= columns || gap < 0 {
		return 0, 0
	}
	if columns > 1 && gap > width/(columns-1) {
		return 0, 0
	}
	available := width - (columns-1)*gap
	// The quotient fits in the pane even when the product exceeds an int.
	edge := func(i int) int {
		hi, lo := bits.Mul64(uint64(i), uint64(available))
		x, _ := bits.Div64(hi, lo, uint64(columns))
		return int(x)
	}
	start, end := edge(column), edge(column+1)
	return start + column*gap, end - start
}

func (r RowView) GridName() string {
	if r.Detail != "" {
		return r.Title + ", " + r.Detail
	}
	return r.Title
}

func (r RowView) GridFocusable() bool { return r.Enabled || r.Selectable }

func (l *ListView) GridFocusIndex() int {
	if index := slices.IndexFunc(l.Rows, func(row RowView) bool {
		return row.ID == l.Grid.Focused && row.GridFocusable()
	}); index >= 0 {
		return index
	}
	if l.Selected >= 0 && l.Selected < len(l.Rows) && l.Rows[l.Selected].GridFocusable() {
		return l.Selected
	}
	if len(l.Chosen) != 0 {
		return l.Chosen[0]
	}
	return slices.IndexFunc(l.Rows, RowView.GridFocusable)
}

type GridDirection int

const (
	GridLeft GridDirection = iota
	GridRight
	GridUp
	GridDown
	GridFirst
	GridLast
)

// MoveGridFocus returns a tile in the requested direction, or -1.
// Horizontal arrows stay in the current row. Vertical arrows stay in the
// current column. Home and End find the first and last enabled tiles.
func MoveGridFocus(rows []RowView, columns, index int, direction GridDirection) int {
	start, end, step := 0, len(rows), 1
	switch direction {
	case GridLeft:
		start, end, step = index-1, index/columns*columns-1, -1
	case GridRight:
		start, end = index+1, min(len(rows), (index/columns+1)*columns)
	case GridUp:
		start, end, step = index-columns, -1, -columns
	case GridDown:
		start, step = index+columns, columns
	case GridLast:
		start, end, step = len(rows)-1, -1, -1
	}
	for at := start; at >= 0 && at < len(rows) && (step > 0 && at < end || step < 0 && at > end); at += step {
		if rows[at].GridFocusable() {
			return at
		}
	}
	return -1
}

func gridRow(s *session, id string) int {
	if s.screen.List == nil {
		return -1
	}
	return slices.IndexFunc(s.screen.List.Rows, func(row nativeui.Row) bool { return row.ID == id && !row.Disabled })
}

// gridItem admits an interaction only for the grid that issued it. The
// stable ID resolves against the current rows, even after a query or read.
func (c *Controller) gridItem(level, key int, id string) (*session, int) {
	s := c.at(level)
	if s == nil || s.gridKey != key || s.screen.List == nil || s.screen.List.Grid == nil ||
		(c.sheetAt >= 0 && level < c.sheetAt) || c.renderer.blocked(s.screen) != "" {
		return nil, -1
	}
	return s, gridRow(s, id)
}

func (c *Controller) FocusGridItem(level, key int, id string) {
	if s, index := c.gridItem(level, key, id); index >= 0 {
		s.gridFocus = id
	}
}

func (c *Controller) OpenGridItem(level, key int, id string) {
	if _, index := c.gridItem(level, key, id); index >= 0 {
		c.OpenRow(level, index)
	}
}

func (c *Controller) ToggleGridItem(level, key int, id string) bool {
	s, index := c.gridItem(level, key, id)
	if index < 0 {
		return false // Select refuses a grid without selection.
	}
	var chosen []int
	for i, row := range s.screen.List.Rows {
		if slices.Contains(s.picked, row.ID) != (i == index) {
			chosen = append(chosen, i)
		}
	}
	return c.Select(level, chosen)
}
