package desktop

import "github.com/DonaldMurillo/gofastr-native/render/nativeframe"

const tableScrollWidth = 12

// screenTable gives the virtual table the identities and behavior of a
// shared screen. Workspace tables continue to use indexed rows.
type screenTable struct {
	*nativeframe.TableView
	name     string
	activate func(string)
}

func screenTableKey(p nativeframe.PaneView) string { return paneKey(p) + "-table-" + p.Key }

func (w *screens) tableNodes(p nativeframe.PaneView, sheet bool) []Node {
	view := p.Table
	key := screenTableKey(p)
	columns := make([]Column, len(view.Columns))
	headers := make([]Node, 0, len(view.Columns)+1)
	for i, column := range view.Columns {
		columns[i] = Column{Title: column.Label}
		if column.Sort == "" {
			headers = append(headers, Text(column.Label))
		} else {
			label, name := view.Header(column)
			header := PushButton(key+"-sort-"+column.ID, Button{Label: label,
				Press: func() { w.controller.SortTable(p.Level, p.Key, column.ID) }})
			header.flexWidth, header.accessName = true, name
			headers = append(headers, header)
		}
	}
	headers = append(headers, Node{}.Width(tableScrollWidth))
	nodes := []Node{HStack(0, headers...).Height(34)}
	if len(view.Rows) == 0 {
		nodes = append(nodes, Text(view.Empty))
	}
	rows := VirtualTable(key, Table{
		Key: key, Columns: columns, Count: len(view.Rows), Selected: view.Selected,
		Cell:   func(row, col int) string { return view.Rows[row].Cells[col] },
		Select: func(row int) { w.controller.SelectTableRow(p.Level, p.Key, view.Rows[row].ID) },
	})
	rows.table = &screenTable{TableView: view, name: p.Heading,
		activate: func(id string) { w.controller.OpenTableRow(p.Level, p.Key, id) }}
	rows.rowID = func(row int) string { return view.Rows[row].ID }
	if sheet {
		rows = rows.Height(240)
	}
	return append(nodes, rows)
}

func (p placedNode) canSelectRow(row int) bool {
	t := p.node.value.(Table)
	return row >= 0 && row < t.Count && t.Select != nil && (p.node.table == nil || !p.node.table.Rows[row].Disabled)
}
