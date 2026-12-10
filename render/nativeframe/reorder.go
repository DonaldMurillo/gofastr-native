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

// Key distinguishes available moves for different rows and neighbors.
func (t RowMoveTarget) Key() string { return t.row + "/" + t.neighbor }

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
	neighbor := s.screen.List.MoveNeighbor(s.selectedID, offset)
	if neighbor == "" {
		return nil
	}
	return &RowMoveTarget{level: level, serial: s.serial, row: s.selectedID, neighbor: neighbor, offset: offset}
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

// MoveRow runs a displayed move through the runtime's action path.
func (c *Controller) MoveRow(target RowMoveTarget) bool {
	s := c.reorderList(target.level)
	if s == nil {
		return false
	}
	current := s.moveTarget(target.level, target.offset)
	if current == nil || *current != target {
		return false
	}
	key := "moveBefore"
	if target.offset == 1 {
		key = "moveAfter"
	}
	c.runAction(s, s.screen.List.ReorderAction, map[string]string{"row": target.row, key: target.neighbor}, nil)
	return true
}
