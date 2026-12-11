package linux

import (
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// listSection records one non-empty section's header and flat row span.
type listSection struct {
	ID     string
	Header string
	Start  int
	End    int
}

// rowAction is one action exposed by an enabled row in a sectioned list.
type rowAction struct {
	ID    string
	Label string
	Role  string
}

// rowMove describes an available Move up or Move down transition for one row.
type rowMove struct {
	RowID    string
	Neighbor string
	Key      string // "moveBefore" or "moveAfter"
	Target   nativeframe.RowMoveTarget
}

// listItemKind distinguishes section headers from real list rows in the
// visual model shown by GtkListView.
type listItemKind uint8

const (
	listItemRow listItemKind = iota
	listItemHeader
)

// listItem is one visual entry in a list view: either a non-activatable,
// non-selectable section header or a real row mapped back to its flat index
// in content.Rows.
type listItem struct {
	Kind listItemKind
	// Section header fields (Kind == listItemHeader).
	SectionID string
	Header    string
	// Row fields (Kind == listItemRow).
	RowIndex   int
	RowID      string
	Title      string
	Detail     string
	Enabled    bool
	Selectable bool
	Actions    []rowAction
	ActionsOK  bool
	MoveUp     *rowMove
	MoveDown   *rowMove
}

// interactive reports whether a row has any enabled interaction (opening,
// multi-select, row actions, or reordering) so its text stays sensitive.
func (item listItem) interactive() bool {
	return item.Kind == listItemRow && (item.Enabled || item.Selectable || len(item.Actions) > 0 || item.MoveUp != nil || item.MoveDown != nil)
}

// modelText is the plain label stored in GtkStringList for item.
func (item listItem) modelText() string {
	if item.Kind == listItemHeader {
		return item.Header
	}
	return item.Title
}

// buildListItems maps a nativeframe ListView into non-empty sections and
// visual list items. When no sections are declared, it returns flat row items
// matching list.Rows directly. Empty sections and out-of-range spans are
// omitted safely. When busy is true, row actions and move targets are gated.
func buildListItems(list *nativeframe.ListView, busy bool) ([]listSection, []listItem) {
	if list == nil || len(list.Rows) == 0 {
		return nil, nil
	}
	makeRow := func(index int, r nativeframe.RowView) listItem {
		item := listItem{
			Kind:       listItemRow,
			RowIndex:   index,
			RowID:      r.ID,
			Title:      r.Title,
			Detail:     r.Detail,
			Enabled:    r.Enabled,
			Selectable: list.Multiple && r.Selectable,
		}
		if r.ID != "" {
			if raw := list.RowActions[r.ID]; len(raw) > 0 {
				item.Actions = make([]rowAction, len(raw))
				for i, a := range raw {
					item.Actions[i] = rowAction{ID: a.ID, Label: a.Label, Role: a.Role}
				}
				item.ActionsOK = !busy
			}
			if list.Reorder && !busy {
				if moves, ok := list.RowMoves[r.ID]; ok {
					if moves.Up != nil {
						t := *moves.Up
						item.MoveUp = &rowMove{RowID: t.Row(), Neighbor: t.Neighbor(), Key: t.MoveKey(), Target: t}
					}
					if moves.Down != nil {
						t := *moves.Down
						item.MoveDown = &rowMove{RowID: t.Row(), Neighbor: t.Neighbor(), Key: t.MoveKey(), Target: t}
					}
				}
			}
		}
		return item
	}
	if len(list.Sections) == 0 {
		items := make([]listItem, len(list.Rows))
		for i, r := range list.Rows {
			items[i] = makeRow(i, r)
		}
		return nil, items
	}
	var sections []listSection
	items := make([]listItem, 0, len(list.Rows)+len(list.Sections))
	for _, s := range list.Sections {
		start := max(0, s.Start)
		end := min(len(list.Rows), s.End)
		if start >= end {
			continue
		}
		sections = append(sections, listSection{ID: s.ID, Header: s.Header, Start: start, End: end})
		items = append(items, listItem{
			Kind:      listItemHeader,
			SectionID: s.ID,
			Header:    s.Header,
			RowIndex:  -1,
		})
		for i := start; i < end; i++ {
			items = append(items, makeRow(i, list.Rows[i]))
		}
	}
	return sections, items
}

func sameRowMove(a, b *rowMove) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameListItem(a, b listItem) bool {
	return a.Kind == b.Kind &&
		a.SectionID == b.SectionID &&
		a.Header == b.Header &&
		a.RowIndex == b.RowIndex &&
		a.RowID == b.RowID &&
		a.Title == b.Title &&
		a.Detail == b.Detail &&
		a.Enabled == b.Enabled &&
		a.Selectable == b.Selectable &&
		a.ActionsOK == b.ActionsOK &&
		slices.Equal(a.Actions, b.Actions) &&
		sameRowMove(a.MoveUp, b.MoveUp) &&
		sameRowMove(a.MoveDown, b.MoveDown)
}

func cloneListItems(items []listItem) []listItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]listItem, len(items))
	for i, item := range items {
		item.Actions = slices.Clone(item.Actions)
		if item.MoveUp != nil {
			m := *item.MoveUp
			item.MoveUp = &m
		}
		if item.MoveDown != nil {
			m := *item.MoveDown
			item.MoveDown = &m
		}
		out[i] = item
	}
	return out
}

// spliceItems computes one minimal splice from old to next visual items.
func spliceItems(old, next []listItem) (at, removed int, added []listItem) {
	for at < len(old) && at < len(next) && sameListItem(old[at], next[at]) {
		at++
	}
	tail := 0
	for tail < len(old)-at && tail < len(next)-at && sameListItem(old[len(old)-1-tail], next[len(next)-1-tail]) {
		tail++
	}
	return at, len(old) - at - tail, next[at : len(next)-tail]
}

// listItemAt returns the item at visual position pos, safely ignoring stale
// or out-of-range positions.
func listItemAt(items []listItem, pos uint32) (listItem, bool) {
	if pos == 0xffffffff || int(pos) < 0 || int(pos) >= len(items) {
		return listItem{}, false
	}
	return items[pos], true
}

// activatableRowAt returns the real row index at visual position pos when it
// is an enabled row. Section headers, disabled rows, and stale positions
// return (-1, false).
func activatableRowAt(items []listItem, pos uint32) (int, bool) {
	item, ok := listItemAt(items, pos)
	if !ok || item.Kind != listItemRow || !item.Enabled || item.RowIndex < 0 {
		return -1, false
	}
	return item.RowIndex, true
}

// selectableItemPosition reports whether visual position pos is a selectable
// row (never a section header or disabled row).
func selectableItemPosition(items []listItem, pos uint32) bool {
	item, ok := listItemAt(items, pos)
	return ok && item.Kind == listItemRow && item.Selectable && item.RowIndex >= 0
}

// selectedRowIndices maps selected visual positions back to real row indices,
// skipping section headers and non-selectable rows.
func selectedRowIndices(items []listItem, isSelected func(pos int) bool) []int {
	var rows []int
	for pos, item := range items {
		if item.Kind == listItemRow && item.Selectable && item.RowIndex >= 0 && isSelected(pos) {
			rows = append(rows, item.RowIndex)
		}
	}
	return rows
}

// wantItemSelected reports whether visual item at pos should be selected for
// the controller's chosen real row indices. Section headers are never selected.
func wantItemSelected(item listItem, chosen []int) bool {
	return item.Kind == listItemRow && item.Selectable && item.RowIndex >= 0 && slices.Contains(chosen, item.RowIndex)
}

// firstRowItemPosition returns the visual position of the first real row,
// skipping any leading section header, or -1 if there are no rows.
func firstRowItemPosition(items []listItem) int {
	for pos, item := range items {
		if item.Kind == listItemRow {
			return pos
		}
	}
	return -1
}

// itemPositionForRow returns the visual position of real row index rowIndex,
// or -1 if absent.
func itemPositionForRow(items []listItem, rowIndex int) int {
	if rowIndex < 0 {
		return -1
	}
	for pos, item := range items {
		if item.Kind == listItemRow && item.RowIndex == rowIndex {
			return pos
		}
	}
	return -1
}

// itemPositionForRowID returns the visual position of the row with stable ID
// rowID, or -1 if absent.
func itemPositionForRowID(items []listItem, rowID string) int {
	if rowID == "" {
		return -1
	}
	for pos, item := range items {
		if item.Kind == listItemRow && item.RowID == rowID {
			return pos
		}
	}
	return -1
}

func moveUpLabel(title string) string {
	if strings.TrimSpace(title) == "" {
		return "Move up"
	}
	return "Move " + title + " up"
}

func moveDownLabel(title string) string {
	if strings.TrimSpace(title) == "" {
		return "Move down"
	}
	return "Move " + title + " down"
}

func rowActionsLabel(title string) string {
	if strings.TrimSpace(title) == "" {
		return "Row actions"
	}
	return "Actions for " + title
}

func encodeRowActionTarget(rowID, actionID string) string {
	return rowID + "\t" + actionID
}

func decodeRowActionTarget(target string) (rowID, actionID string, ok bool) {
	rowID, actionID, ok = strings.Cut(target, "\t")
	if !ok || rowID == "" || actionID == "" {
		return "", "", false
	}
	return rowID, actionID, true
}

func canRunRowAction(items []listItem, rowID, actionID string) bool {
	if rowID == "" || actionID == "" {
		return false
	}
	for _, item := range items {
		if item.Kind == listItemRow && item.RowID == rowID && item.ActionsOK {
			return slices.ContainsFunc(item.Actions, func(a rowAction) bool { return a.ID == actionID })
		}
	}
	return false
}
