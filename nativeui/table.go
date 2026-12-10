package nativeui

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// Table shows up to 512 rows in 1 to 8 declared columns. Cells are read-only
// plain text and follow column order. Sort and single-row selection are local
// to the open screen. A row can also open a detail screen.
type Table struct {
	Columns []TableColumn `json:"columns"`
	Rows    []TableRow    `json:"rows"`
	Empty   string        `json:"empty,omitempty"`
	Order   TableOrder    `json:"order,omitzero"`
	// Selection optionally binds the picked row ID to a screen action as
	// a JSON array of zero or one IDs, using the same encoding as List.
	Selection *Selection `json:"selection,omitempty"`
}

type TableColumn struct {
	ID    string        `json:"id"`
	Label string        `json:"label"`
	Sort  TableSortKind `json:"sort,omitempty"`
}

type TableSortKind string

const (
	// TableSortText compares cells lexicographically, with case preserved.
	TableSortText TableSortKind = "text"
	// TableSortInteger compares signed base-10 int64 values. Each cell in
	// such a column must parse with strconv.ParseInt(value, 10, 64).
	TableSortInteger TableSortKind = "integer"
)

type TableRow struct {
	ID          string   `json:"id"`
	Cells       []string `json:"cells"`
	Destination string   `json:"destination,omitempty"`
	Disabled    bool     `json:"disabled,omitempty"`
}

// TableOrder sorts on one column. The zero value leaves rows in source order.
// Activating a new column sorts ascending. Activating it again reverses the
// direction. Ties retain source order in both directions.
type TableOrder struct {
	Column     string `json:"column,omitempty"`
	Descending bool   `json:"descending,omitempty"`
}

// CanSort reports whether the column exists and declares a sort kind.
func (t Table) CanSort(id string) bool {
	return t.sortColumn(id) >= 0
}

func (t Table) sortColumn(id string) int {
	return slices.IndexFunc(t.Columns, func(c TableColumn) bool {
		return c.ID == id && (c.Sort == TableSortText || c.Sort == TableSortInteger)
	})
}

// OrderedRows returns a shallow copy in the requested order. A missing sort
// column leaves the rows in source order. The table must have been validated.
func (t Table) OrderedRows(order TableOrder) []TableRow {
	rows := slices.Clone(t.Rows)
	column := t.sortColumn(order.Column)
	if column < 0 {
		return rows
	}
	numeric := t.Columns[column].Sort == TableSortInteger
	slices.SortStableFunc(rows, func(a, b TableRow) int {
		if order.Descending {
			a, b = b, a
		}
		left, right := a.Cells[column], b.Cells[column]
		if numeric {
			x, _ := strconv.ParseInt(left, 10, 64)
			y, _ := strconv.ParseInt(right, 10, 64)
			return cmp.Compare(x, y)
		}
		return strings.Compare(left, right)
	})
	return rows
}

func validateTable(table Table) error {
	if len(table.Columns) == 0 || len(table.Columns) > 8 || len(table.Rows) > 512 || !tableText(table.Empty) {
		return errors.New("nativeui: invalid table size or empty message")
	}
	columns := make(map[string]bool, len(table.Columns))
	for _, column := range table.Columns {
		if !behavior.SafeToken(column.ID) || columns[column.ID] || strings.TrimSpace(column.Label) == "" || !tableText(column.Label) {
			return errors.New("nativeui: invalid or duplicate table column")
		}
		switch column.Sort {
		case "", TableSortText, TableSortInteger:
		default:
			return errors.New("nativeui: unsupported table sort kind")
		}
		columns[column.ID] = true
	}
	if table.Order.Column == "" && table.Order.Descending || table.Order.Column != "" && !table.CanSort(table.Order.Column) {
		return errors.New("nativeui: invalid initial table order")
	}
	available := make(map[string]bool, len(table.Rows))
	for _, row := range table.Rows {
		if _, duplicate := available[row.ID]; duplicate || !behavior.SafeToken(row.ID) || len(row.Cells) != len(table.Columns) {
			return errors.New("nativeui: invalid or duplicate table row")
		}
		available[row.ID] = !row.Disabled
		for i, cell := range row.Cells {
			if !tableText(cell) {
				return errors.New("nativeui: invalid table cell")
			}
			if table.Columns[i].Sort == TableSortInteger {
				if _, err := strconv.ParseInt(cell, 10, 64); err != nil {
					return fmt.Errorf("nativeui: table row %q needs an integer in column %q", row.ID, table.Columns[i].ID)
				}
			}
		}
	}
	if selection := table.Selection; selection != nil {
		if selection.Maximum != 0 && selection.Maximum != 1 {
			return errors.New("nativeui: table selection permits one row")
		}
		return validateCollectionSelection(selection, available, nil, 1)
	}
	return nil
}

func tableText(s string) bool {
	return len(s) <= 256 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) == -1
}

func tableRows(t Table) map[string]bool {
	available := make(map[string]bool, len(t.Rows))
	for _, row := range t.Rows {
		available[row.ID] = !row.Disabled
	}
	return available
}
