package nativeframe

import (
	"fmt"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// RowMoveTarget identifies a move from one displayed list instance. The
// neighbor is captured with the row so a stale command cannot move it
// past an item the person did not see.
type RowMoveTarget struct {
	level, serial int
	row, neighbor string
	offset        int
}

// RowMoveTargets holds the available Move up and Move down targets for one row.
type RowMoveTargets struct {
	Up, Down *RowMoveTarget
}

// Key distinguishes available moves for different rows and neighbors.
func (t RowMoveTarget) Key() string { return t.row + "/" + t.neighbor }

// Row returns the stable ID of the row being moved.
func (t RowMoveTarget) Row() string { return t.row }

// Neighbor returns the stable ID of the adjacent row the move crosses.
func (t RowMoveTarget) Neighbor() string { return t.neighbor }

// MoveKey returns "moveBefore" for Move up and "moveAfter" for Move down.
func (t RowMoveTarget) MoveKey() string {
	if t.offset == 1 {
		return "moveAfter"
	}
	return "moveBefore"
}

func (r Renderer) reorders(list *nativeui.List) bool {
	return list != nil && list.ReorderAction != "" && r.Capabilities[nativeui.CapabilityListReorder] == nativeui.SupportAvailable
}

func rowIndex(list *nativeui.List, id string) int {
	if list == nil || id == "" {
		return -1
	}
	return slices.IndexFunc(list.Rows, func(row nativeui.Row) bool { return row.ID == id })
}

func (s *session) moveTarget(level, offset int) *RowMoveTarget {
	return s.moveTargetFor(level, s.selectedID, offset)
}

func (s *session) moveTargetFor(level int, rowID string, offset int) *RowMoveTarget {
	neighbor := s.screen.List.MoveNeighbor(rowID, offset)
	if neighbor == "" {
		return nil
	}
	return &RowMoveTarget{level: level, serial: s.serial, row: rowID, neighbor: neighbor, offset: offset}
}

func (c *Controller) reorderList(level int) *session {
	s := c.at(level)
	if s == nil || c.busy || c.asking || !c.renderer.reorders(s.screen.List) || c.renderer.blocked(s.screen) != "" {
		return nil
	}
	top := len(c.stack) - 1
	if level == top || (c.sheetAt < 0 && c.wide && level == top-1 && c.navigable(s.screen) && !c.navigable(c.stack[top].screen)) {
		return s
	}
	return nil
}

// PickReorderRow selects a row by ID, or clears the selection for an
// empty ID, without opening or closing any detail.
func (c *Controller) PickReorderRow(level int, key, id string) bool {
	s := c.reorderList(level)
	if s == nil || key != fmt.Sprint(s.serial) || id != "" && rowIndex(s.screen.List, id) < 0 {
		return false
	}
	if id != s.selectedID {
		s.selectedID = id
		c.changed()
	}
	return true
}

// OpenReorderRow opens the selected row by ID after an explicit activation.
func (c *Controller) OpenReorderRow(level int, key, id string) {
	s := c.reorderList(level)
	if s != nil && key == fmt.Sprint(s.serial) && id == s.selectedID {
		c.OpenRow(level, rowIndex(s.screen.List, id))
	}
}

// MoveRow runs a displayed move for the selected row through the runtime's
// action path.
func (c *Controller) MoveRow(target RowMoveTarget) bool {
	s := c.reorderList(target.level)
	if s == nil {
		return false
	}
	current := s.moveTarget(target.level, target.offset)
	if current == nil || *current != target {
		return false
	}
	c.runAction(s, s.screen.List.ReorderAction, map[string]string{"row": target.row, target.MoveKey(): target.neighbor}, nil)
	return true
}

// MoveAnyRow runs a displayed per-row move from ListView.RowMoves through
// the runtime's action path and updates the selected row to the moved row.
func (c *Controller) MoveAnyRow(target RowMoveTarget) bool {
	s := c.reorderList(target.level)
	if s == nil {
		return false
	}
	current := s.moveTargetFor(target.level, target.row, target.offset)
	if current == nil || *current != target {
		return false
	}
	s.selectedID = target.row
	c.runAction(s, s.screen.List.ReorderAction, map[string]string{"row": target.row, target.MoveKey(): target.neighbor}, nil)
	return true
}
