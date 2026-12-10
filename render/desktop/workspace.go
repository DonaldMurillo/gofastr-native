package desktop

import "strings"

// viewport is renderer-owned state. A view update can replace the data source
// without changing where the user is looking.
type viewport struct {
	key        string
	top, count int
	page       int
	follow     bool
	pickedRow  string
	pickedAt   int
}

func (v *viewport) update(table Table, page int) {
	if table.Key != v.key {
		v.top = 0
	}
	if table.Follow && (table.Key != v.key || !v.follow || table.Count != v.count || page != v.page) {
		v.top = max(0, table.Count-page)
	}
	v.key, v.count, v.page, v.follow = table.Key, table.Count, page, table.Follow
	v.scroll(0)
}

func (v *viewport) updateScreenTable(table Table, page int, screen *screenTable) {
	id := ""
	if table.Selected >= 0 {
		id = screen.Rows[table.Selected].ID
	}
	reveal := id != "" && table.Key == v.key && id == v.pickedRow && v.pickedAt != table.Selected &&
		v.pickedAt >= v.top && v.pickedAt < v.top+v.page
	v.pickedRow, v.pickedAt = id, table.Selected
	v.update(table, page)
	if reveal {
		v.reveal(table.Selected)
	}
}

func (v *viewport) scroll(rows int) {
	v.top = max(0, min(v.top+rows, v.count-v.page))
}

func (v *viewport) reveal(row int) {
	switch {
	case row < v.top:
		v.scroll(row - v.top)
	case row >= v.top+v.page:
		v.scroll(row - v.top - v.page + 1)
	}
}

const rowHeight = 26

// listRowHeight is the height of a two-line list row (see Table.Subtitle).
const listRowHeight = 46

// listRows reports whether t draws its rows as two-line list rows.
func (t Table) listRows() bool { return t.Subtitle != nil || t.Trailing != nil }

// rowHeight is the height of one of t's rows.
func (t Table) rowHeight() int {
	if t.listRows() {
		return listRowHeight
	}
	return rowHeight
}

// rowText is one row's text as a screen reader reads it: its cells
// between bars, or a list row's title, subtitle and trailing text.
func (t Table) rowText(row int) string {
	cells := make([]string, len(t.Columns))
	if t.Cell != nil {
		for c := range t.Columns {
			cells[c] = t.Cell(row, c)
		}
	}
	if !t.listRows() {
		return strings.Join(cells, " | ")
	}
	parts := []string{}
	for _, cell := range cells {
		if cell != "" {
			parts = append(parts, cell)
		}
	}
	for _, more := range []func(int) string{t.Subtitle, t.Trailing} {
		if more != nil {
			if s := more(row); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, ", ")
}
