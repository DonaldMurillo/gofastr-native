package nativeui

import "slices"

func (screen Screen) isReorderAction(id string) bool {
	return id != "" && screen.List != nil && screen.List.ReorderAction == id
}

// MoveNeighbor returns the ID of the adjacent enabled row a move would cross.
// The offset is -1 for Move up and +1 for Move down. An empty result means
// the move is unavailable.
func (list List) MoveNeighbor(rowID string, offset int) string {
	if list.ReorderAction == "" || rowID == "" || (offset != -1 && offset != 1) {
		return ""
	}
	index := slices.IndexFunc(list.Rows, func(row Row) bool { return row.ID == rowID && !row.Disabled })
	if index < 0 {
		return ""
	}
	neighbor := index + offset
	if neighbor < 0 || neighbor >= len(list.Rows) || list.Rows[neighbor].Disabled {
		return ""
	}
	return list.Rows[neighbor].ID
}

func (list List) moveAction(values map[string]string) (Action, error) {
	before, up := values["moveBefore"]
	after, down := values["moveAfter"]
	if up != down {
		if up && before != "" && list.MoveNeighbor(values["row"], -1) == before {
			return Action{ID: list.ReorderAction, Label: "Move up", Commit: true}, nil
		}
		if down && after != "" && list.MoveNeighbor(values["row"], 1) == after {
			return Action{ID: list.ReorderAction, Label: "Move down", Commit: true}, nil
		}
	}
	return Action{}, &ActionError{
		Code: "conflict", Message: "This row cannot be moved there. Select a row and try again.",
		Err: ErrInvalidValues,
	}
}
