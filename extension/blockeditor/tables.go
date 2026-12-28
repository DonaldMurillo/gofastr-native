package blockeditor

import "strings"

// Bounds of a table block. A table over one of them stays a paragraph, so an
// editor shows its Markdown as text and never cuts it.
const (
	// MaxTableRows bounds the rows of a table, the header row included.
	MaxTableRows = 200
	// MaxTableColumns bounds the columns of a table.
	MaxTableColumns = 20
	// MaxTableCellBytes bounds the Markdown of one cell.
	MaxTableCellBytes = 2048
)

// Column alignments of a Table.
const (
	AlignNone   = ""
	AlignLeft   = "left"
	AlignCenter = "center"
	AlignRight  = "right"
)

// Table is the parsed form of a table block's Markdown. Header, Align and every
// row have the same length. A cell holds inline Markdown on one line, with
// every pipe written as itself.
type Table struct {
	Header []string
	// Align holds AlignNone, AlignLeft, AlignCenter or AlignRight per column.
	Align []string
	Rows  [][]string
}

// ParseTable reads the Markdown of a GitHub style pipe table: a header row, an
// alignment row with as many cells, and body rows. Rows may leave out the outer
// pipes. A row with fewer cells than the widest one is filled with empty cells,
// and a header with fewer gets empty header cells, so no cell is dropped. It
// reports false for text that is not a table or is over MaxTableRows,
// MaxTableColumns or MaxTableCellBytes.
func ParseTable(text string) (Table, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || len(lines)-1 > MaxTableRows {
		return Table{}, false
	}
	header, piped := splitTableRow(lines[0])
	marks, markPiped := splitTableRow(lines[1])
	if !piped || !markPiped || len(header) != len(marks) {
		return Table{}, false
	}
	align := make([]string, len(marks))
	for i, mark := range marks {
		a, ok := tableAlignment(mark)
		if !ok {
			return Table{}, false
		}
		align[i] = a
	}
	rows := make([][]string, 0, len(lines)-2)
	width := len(header)
	for _, line := range lines[2:] {
		row, _ := splitTableRow(line)
		rows = append(rows, row)
		width = max(width, len(row))
	}
	if width > MaxTableColumns {
		return Table{}, false
	}
	table := Table{Header: padTableRow(header, width), Align: padTableRow(align, width), Rows: rows}
	for i := range rows {
		rows[i] = padTableRow(rows[i], width)
	}
	for _, row := range append([][]string{table.Header}, rows...) {
		for _, cell := range row {
			if len(cell) > MaxTableCellBytes {
				return Table{}, false
			}
		}
	}
	return table, true
}

// RenderTable writes a table in its clean form: outer pipes, one space around
// every cell and an alignment row of "---", ":---", ":---:" or "---:". Pipes in
// cells are escaped and line breaks become spaces. Rows shorter than the header
// are filled, and longer ones widen the table.
func RenderTable(t Table) string {
	width := len(t.Header)
	for _, row := range t.Rows {
		width = max(width, len(row))
	}
	if width == 0 {
		return ""
	}
	var b strings.Builder
	writeRow := func(cells []string) {
		b.WriteByte('|')
		for i := range width {
			b.WriteByte(' ')
			if i < len(cells) {
				b.WriteString(escapeTableCell(cells[i]))
			}
			b.WriteString(" |")
		}
	}
	writeRow(t.Header)
	b.WriteString("\n|")
	for i := range width {
		mark := "---"
		if i < len(t.Align) {
			switch t.Align[i] {
			case AlignLeft:
				mark = ":---"
			case AlignCenter:
				mark = ":---:"
			case AlignRight:
				mark = "---:"
			}
		}
		b.WriteString(" " + mark + " |")
	}
	for _, row := range t.Rows {
		b.WriteByte('\n')
		writeRow(row)
	}
	return b.String()
}

// trimBlank drops ASCII spaces and tabs from both ends. Every codec trims the
// same two characters here, whatever its language calls white space.
func trimBlank(s string) string {
	return strings.Trim(s, " \t")
}

// splitTableRow cuts a row at its pipes. A backslash keeps the character after
// it, so "\|" is part of a cell, also inside inline code. piped reports whether
// the row has a pipe that is not escaped.
func splitTableRow(line string) (cells []string, piped bool) {
	t := trimBlank(line)
	if strings.HasPrefix(t, "|") {
		t = t[1:]
		piped = true
	}
	start := 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, unescapeTableCell(t[start:i]))
			start = i + 1
			piped = true
		}
	}
	// Text after the last pipe is a cell. Nothing after it is the outer pipe.
	if rest := t[start:]; trimBlank(rest) != "" || len(cells) == 0 {
		cells = append(cells, unescapeTableCell(rest))
	}
	return cells, piped
}

func unescapeTableCell(raw string) string {
	return strings.ReplaceAll(trimBlank(raw), `\|`, "|")
}

// escapeTableCell puts a cell on one line and escapes its pipes. A pipe behind
// an odd number of backslashes is escaped already.
func escapeTableCell(cell string) string {
	cell = trimBlank(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(cell))
	var b strings.Builder
	slashes := 0
	for i := range len(cell) {
		c := cell[i]
		if c == '|' && slashes%2 == 0 {
			b.WriteByte('\\')
		}
		if c == '\\' {
			slashes++
		} else {
			slashes = 0
		}
		b.WriteByte(c)
	}
	return b.String()
}

func tableAlignment(mark string) (string, bool) {
	left := strings.HasPrefix(mark, ":")
	right := strings.HasSuffix(mark, ":") && len(mark) > 1
	dashes := strings.TrimSuffix(strings.TrimPrefix(mark, ":"), ":")
	if dashes == "" || strings.Trim(dashes, "-") != "" {
		return "", false
	}
	switch {
	case left && right:
		return AlignCenter, true
	case left:
		return AlignLeft, true
	case right:
		return AlignRight, true
	}
	return AlignNone, true
}

func padTableRow(row []string, width int) []string {
	for len(row) < width {
		row = append(row, "")
	}
	return row
}
