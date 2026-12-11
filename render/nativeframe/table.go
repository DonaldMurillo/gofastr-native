package nativeframe

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TableView is a table in display order. It carries stable IDs to the
// renderer so a repaint or delayed input can resolve the same row.
type TableView struct {
	Columns  []nativeui.TableColumn
	Rows     []nativeui.TableRow
	Empty    string
	Order    nativeui.TableOrder
	Selected int // -1 when no row is selected
}

func (t TableView) Index(id string) int {
	return slices.IndexFunc(t.Rows, func(row nativeui.TableRow) bool { return row.ID == id })
}

// Header returns the visible label and the accessible name that spells
// out the sort direction.
func (t TableView) Header(column nativeui.TableColumn) (label, name string) {
	switch {
	case t.Order.Column != column.ID:
		return column.Label, column.Label
	case t.Order.Descending:
		return "↓ " + column.Label, column.Label + ", sorted descending"
	default:
		return "↑ " + column.Label, column.Label + ", sorted ascending"
	}
}

func mapTable(table nativeui.Table, order nativeui.TableOrder, picked []string) *TableView {
	view := &TableView{Columns: table.Columns, Rows: table.OrderedRows(order), Order: order, Empty: firstNonEmpty(table.Empty, "No rows."), Selected: -1}
	if len(picked) > 0 {
		view.Selected = view.Index(picked[0])
	}
	return view
}

func selectionFor(screen nativeui.Screen) *nativeui.Selection {
	if screen.List != nil {
		return screen.List.Selection
	}
	if screen.Table != nil {
		return screen.Table.Selection
	}
	return nil
}

func initialSelection(screen nativeui.Screen) []string {
	if selection := selectionFor(screen); selection != nil {
		return slices.Sorted(slices.Values(selection.Selected))
	}
	return nil
}

func initialTableOrder(screen nativeui.Screen) nativeui.TableOrder {
	if screen.Table != nil {
		return screen.Table.Order
	}
	return nativeui.TableOrder{}
}

func (c *Controller) tableAt(level int, key string) *session {
	s := c.at(level)
	if s == nil || s.screen.Table == nil || c.asking || c.filePending || c.sheetAt >= 0 && level < c.sheetAt ||
		s.key() != key || c.renderer.Capabilities[nativeui.CapabilityTable] != nativeui.SupportAvailable || c.renderer.blocked(s.screen) != "" {
		return nil
	}
	return s
}

// SortTable applies the header's next order without reopening the screen.
func (c *Controller) SortTable(level int, key, column string) {
	s := c.tableAt(level, key)
	if s == nil || !s.screen.Table.CanSort(column) {
		return
	}
	s.tableOrder = nativeui.TableOrder{Column: column, Descending: s.tableOrder.Column == column && !s.tableOrder.Descending}
	c.changed()
}

// SelectTableRow records one row ID. An empty ID clears the selection.
func (c *Controller) SelectTableRow(level int, key, id string) bool {
	s := c.tableAt(level, key)
	if s == nil || id != "" && !slices.ContainsFunc(s.screen.Table.Rows, func(r nativeui.TableRow) bool { return r.ID == id && !r.Disabled }) {
		return false
	}
	var picked []string
	if id != "" {
		picked = []string{id}
	}
	if !slices.Equal(picked, s.picked) {
		s.picked = picked
		c.changed()
	}
	return true
}

// OpenTableRow activates the selected record's detail route by stable ID.
func (c *Controller) OpenTableRow(level int, key, id string) {
	s := c.tableAt(level, key)
	if s == nil {
		return
	}
	if c.busy {
		c.waiting = func() { c.OpenTableRow(level, key, id) }
		return
	}
	table := s.screen.Table
	index := slices.IndexFunc(table.Rows, func(r nativeui.TableRow) bool { return r.ID == id })
	if index < 0 {
		return
	}
	row := table.Rows[index]
	// SelectTableRow refuses a disabled row.
	if row.Destination == "" || !c.SelectTableRow(level, key, id) {
		return
	}
	c.openRow(level, s, -1, id, row.Destination)
}

func adoptTable(old, fresh *session) {
	table := fresh.screen.Table
	if table == nil || old.screen.Table == nil || old.screen.Route != fresh.screen.Route {
		return
	}
	fresh.serial = old.serial
	fresh.paneSerial = old.paneSerial
	if old.tableOrder.Column == "" || table.CanSort(old.tableOrder.Column) {
		fresh.tableOrder = old.tableOrder
	}
	// Recheck against the new rows before carrying a picked ID forward.
	if len(old.picked) == 0 || !slices.ContainsFunc(table.Rows, func(r nativeui.TableRow) bool { return r.ID == old.picked[0] && !r.Disabled }) {
		fresh.picked = nil
		return
	}
	fresh.picked = old.picked
}
