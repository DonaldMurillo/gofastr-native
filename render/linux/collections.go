package linux

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// tableView is a sortable table as the GTK window draws it.
type tableView struct {
	Columns  []tableColumn
	Rows     []tableRow
	Empty    string
	Order    nativeui.TableOrder
	Selected int // -1 when no row is selected
}

// tableColumn is one declared table header. Label carries the active sort
// indicator (↑ / ↓), and Name spells out the direction for screen readers.
type tableColumn struct {
	ID       string
	Label    string
	Name     string
	Sortable bool
	Sort     nativeui.TableSortKind
}

// tableRow is one table row in display order.
type tableRow struct {
	ID         string
	Cells      []string
	Enabled    bool // navigable: !Disabled && Destination != ""
	Selectable bool // !Disabled
	Disabled   bool
	Selected   bool
	Summary    string
}

// gridView is a collection grid as the GTK window draws it.
type gridView struct {
	Key        int
	MinColumns int
	MaxColumns int
	Focused    string
	Selected   int // open detail tile index, or -1
	Multiple   bool
	Maximum    int // SelectionMax (0 means no explicit limit)
	Chosen     []int
	Tiles      []gridTile
}

// gridTile is one plain-text tile in a collection grid.
type gridTile struct {
	ID         string
	Title      string
	Subtitle   string
	Badge      string
	Detail     string
	Name       string
	Enabled    bool // navigable: !Disabled && Destination != ""
	Selectable bool // can join multi-select: Multiple && !Disabled
	Disabled   bool
	Chosen     bool
	Current    bool
}

// Focusable reports whether the tile can take focus, open or be selected.
func (t gridTile) Focusable() bool {
	return t.Enabled || t.Selectable
}

// richTextView is read-only rich text projected to plain text and escaped
// Pango markup.
type richTextView struct {
	Spans     []richSpan
	PlainText string
	Markup    string
}

// richSpan is one literal text run with optional bold emphasis.
type richSpan struct {
	Text string
	Bold bool
}

// mapTable maps a nativeframe.TableView to the GTK renderer's view model.
func mapTable(t *nativeframe.TableView) *tableView {
	if t == nil {
		return nil
	}
	out := &tableView{
		Columns:  make([]tableColumn, 0, len(t.Columns)),
		Rows:     make([]tableRow, 0, len(t.Rows)),
		Empty:    t.Empty,
		Order:    t.Order,
		Selected: t.Selected,
	}
	if out.Empty == "" {
		out.Empty = "No rows."
	}
	for _, col := range t.Columns {
		label, name := tableHeaderState(col, t.Order)
		out.Columns = append(out.Columns, tableColumn{
			ID:       col.ID,
			Label:    label,
			Name:     name,
			Sortable: col.Sort != "",
			Sort:     col.Sort,
		})
	}
	for i, r := range t.Rows {
		out.Rows = append(out.Rows, tableRow{
			ID:         r.ID,
			Cells:      slices.Clone(r.Cells),
			Enabled:    !r.Disabled && r.Destination != "",
			Selectable: !r.Disabled,
			Disabled:   r.Disabled,
			Selected:   i == t.Selected && !r.Disabled,
			Summary:    tableRowSummary(r),
		})
	}
	return out
}

// tableHeaderState returns the visible header text with ↑/↓ indicator and
// the accessible name spelling out the active sort direction.
func tableHeaderState(col nativeui.TableColumn, order nativeui.TableOrder) (label, name string) {
	switch {
	case col.Sort == "" || order.Column != col.ID:
		return col.Label, col.Label
	case order.Descending:
		return "↓ " + col.Label, col.Label + ", sorted descending"
	default:
		return "↑ " + col.Label, col.Label + ", sorted ascending"
	}
}

// tableRowSummary formats a row's plain-text cells for accessible naming.
func tableRowSummary(r nativeui.TableRow) string {
	summary := strings.Join(r.Cells, " | ")
	if r.Disabled {
		if summary == "" {
			return "unavailable"
		}
		return summary + " (unavailable)"
	}
	return summary
}

// sortTableRows returns a deterministically sorted shallow copy of rows using
// the shared Go/desktop/mobile contract: case-sensitive UTF-8 text ordering
// for TableSortText, base-10 int64 numeric ordering with lexicographic text
// fallback for TableSortInteger, and stable tie-breaks preserving source
// order in both ascending and descending directions.
func sortTableRows(columns []nativeui.TableColumn, rows []nativeui.TableRow, order nativeui.TableOrder) []nativeui.TableRow {
	sorted := slices.Clone(rows)
	colIdx := slices.IndexFunc(columns, func(c nativeui.TableColumn) bool {
		return c.ID == order.Column && (c.Sort == nativeui.TableSortText || c.Sort == nativeui.TableSortInteger)
	})
	if colIdx < 0 {
		return sorted
	}
	numeric := columns[colIdx].Sort == nativeui.TableSortInteger
	cellAt := func(r nativeui.TableRow, idx int) string {
		if idx < 0 || idx >= len(r.Cells) {
			return ""
		}
		return r.Cells[idx]
	}
	slices.SortStableFunc(sorted, func(a, b nativeui.TableRow) int {
		if order.Descending {
			a, b = b, a
		}
		left, right := cellAt(a, colIdx), cellAt(b, colIdx)
		if numeric {
			x, xErr := strconv.ParseInt(left, 10, 64)
			y, yErr := strconv.ParseInt(right, 10, 64)
			if xErr == nil && yErr == nil {
				return cmp.Compare(x, y)
			}
		}
		return strings.Compare(left, right)
	})
	return sorted
}

// nextTableOrder cycles the sort state when a column header is activated.
// Non-sortable or unknown columns are refused and leave current unchanged.
func nextTableOrder(columns []nativeui.TableColumn, current nativeui.TableOrder, columnID string) (nativeui.TableOrder, bool) {
	colIdx := slices.IndexFunc(columns, func(c nativeui.TableColumn) bool {
		return c.ID == columnID && (c.Sort == nativeui.TableSortText || c.Sort == nativeui.TableSortInteger)
	})
	if colIdx < 0 {
		return current, false
	}
	return nativeui.TableOrder{
		Column:     columnID,
		Descending: current.Column == columnID && !current.Descending,
	}, true
}

// tableInteractionAllowed gates table actions while busy or behind a modal.
func tableInteractionAllowed(busy, modal bool) bool {
	return !busy && !modal
}

// tableSelectRow validates a single-row selection change against disabled rows
// and busy/modal gating. An empty id clears the selection.
func tableSelectRow(tv *tableView, id string, busy, modal bool) (string, bool) {
	if tv == nil || !tableInteractionAllowed(busy, modal) {
		return "", false
	}
	if id == "" {
		return "", true
	}
	idx := slices.IndexFunc(tv.Rows, func(r tableRow) bool { return r.ID == id })
	if idx < 0 || !tv.Rows[idx].Selectable {
		return "", false
	}
	return id, true
}

// tableCanActivateRow reports whether activating row id is permitted.
func tableCanActivateRow(tv *tableView, id string, busy, modal bool) bool {
	if tv == nil || !tableInteractionAllowed(busy, modal) {
		return false
	}
	idx := slices.IndexFunc(tv.Rows, func(r tableRow) bool { return r.ID == id })
	return idx >= 0 && tv.Rows[idx].Enabled
}

// mapGrid maps a nativeframe.ListView with a non-nil Grid layout to the GTK
// renderer's grid view model.
func mapGrid(list *nativeframe.ListView) *gridView {
	if list == nil || list.Grid == nil {
		return nil
	}
	maxCols := max(1, list.Grid.Columns)
	out := &gridView{
		Key:        list.Grid.Key,
		MinColumns: 1,
		MaxColumns: maxCols,
		Focused:    list.Grid.Focused,
		Selected:   list.Selected,
		Multiple:   list.Multiple,
		Maximum:    list.Maximum,
		Tiles:      make([]gridTile, 0, len(list.Rows)),
	}
	if out.Multiple {
		out.Chosen = slices.Clone(list.Chosen)
	}
	for i, r := range list.Rows {
		selectable := out.Multiple && r.Selectable
		disabled := !r.Enabled && !selectable
		name := r.GridName()
		if disabled {
			name += " (unavailable)"
		}
		out.Tiles = append(out.Tiles, gridTile{
			ID:         r.ID,
			Title:      r.Title,
			Subtitle:   r.Subtitle,
			Badge:      r.Metadata,
			Detail:     r.Detail,
			Name:       name,
			Enabled:    r.Enabled,
			Selectable: selectable,
			Disabled:   disabled,
			Chosen:     out.Multiple && slices.Contains(out.Chosen, i),
			Current:    list.Selected == i,
		})
	}
	return out
}

// gridColumns computes the responsive column count for width pixels, clamped
// to [minCols, maxCols] with minCols >= 1.
func gridColumns(width, minCols, maxCols int) int {
	if minCols < 1 {
		minCols = 1
	}
	if maxCols < minCols {
		maxCols = minCols
	}
	cols := nativeframe.GridColumns(width, maxCols)
	if cols < minCols {
		return minCols
	}
	return cols
}

// gridTileAt safely resolves a tile index without panicking on stale indices.
func gridTileAt(tiles []gridTile, index int) (gridTile, bool) {
	if index < 0 || index >= len(tiles) {
		return gridTile{}, false
	}
	return tiles[index], true
}

// gridFocusIndex picks the initial focusable tile index for g, or -1 if none.
func gridFocusIndex(g *gridView) int {
	if g == nil {
		return -1
	}
	if idx := slices.IndexFunc(g.Tiles, func(t gridTile) bool {
		return t.ID == g.Focused && t.Focusable()
	}); idx >= 0 {
		return idx
	}
	if g.Selected >= 0 && g.Selected < len(g.Tiles) && g.Tiles[g.Selected].Focusable() {
		return g.Selected
	}
	for _, idx := range g.Chosen {
		if idx >= 0 && idx < len(g.Tiles) && g.Tiles[idx].Focusable() {
			return idx
		}
	}
	return slices.IndexFunc(g.Tiles, gridTile.Focusable)
}

// gridCanActivateTile reports whether activating tile at index is permitted.
func gridCanActivateTile(g *gridView, index int, busy, modal bool) (gridTile, bool) {
	if g == nil || busy || modal {
		return gridTile{}, false
	}
	tile, ok := gridTileAt(g.Tiles, index)
	if !ok || !tile.Enabled {
		return gridTile{}, false
	}
	return tile, true
}

// gridToggleTile computes the next selection slice for toggling tile index,
// enforcing busy/modal gating, stale-index safety, disabled-tile refusal, and
// SelectionMax.
func gridToggleTile(g *gridView, index int, busy, modal bool) ([]int, bool) {
	if g == nil || !g.Multiple || busy || modal {
		return nil, false
	}
	tile, ok := gridTileAt(g.Tiles, index)
	if !ok || !tile.Selectable {
		return slices.Clone(g.Chosen), false
	}
	next := make([]int, 0, len(g.Chosen)+1)
	removed := false
	for _, existing := range g.Chosen {
		if existing == index {
			removed = true
			continue
		}
		if existing >= 0 && existing < len(g.Tiles) && g.Tiles[existing].Selectable {
			next = append(next, existing)
		}
	}
	if !removed {
		next = append(next, index)
	}
	slices.Sort(next)
	next = slices.Compact(next)
	if g.Maximum > 0 && len(next) > g.Maximum {
		return slices.Clone(g.Chosen), false
	}
	return next, true
}

// escapePangoMarkup escapes XML/Pango special characters so literal span text
// displays verbatim and can never inject Pango markup tags or entities.
func escapePangoMarkup(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// formatRichTextMarkup builds Pango markup from flat TextSpan runs, escaping
// every span's literal text before wrapping bold spans in <b>...</b>.
func formatRichTextMarkup(spans nativeui.RichText) string {
	if len(spans) == 0 {
		return ""
	}
	var b strings.Builder
	for _, span := range spans {
		if span.Text == "" {
			continue
		}
		escaped := escapePangoMarkup(span.Text)
		if span.Bold {
			b.WriteString("<b>")
			b.WriteString(escaped)
			b.WriteString("</b>")
		} else {
			b.WriteString(escaped)
		}
	}
	return b.String()
}

// mapRichText projects nativeui.RichText into a read-only richTextView. It
// returns nil when rich is empty so the renderer clears any previous text.
func mapRichText(rich nativeui.RichText) *richTextView {
	if len(rich) == 0 {
		return nil
	}
	out := &richTextView{
		Spans:     make([]richSpan, 0, len(rich)),
		PlainText: rich.PlainText(),
		Markup:    formatRichTextMarkup(rich),
	}
	for _, span := range rich {
		out.Spans = append(out.Spans, richSpan{Text: span.Text, Bold: span.Bold})
	}
	return out
}
