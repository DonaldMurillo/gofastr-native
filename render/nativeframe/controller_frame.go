package nativeframe

import (
	"fmt"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Busy reports whether a request is in flight.
func (c *Controller) Busy() bool { return c.busy }

// ScreenState describes one open screen, for tests and diagnostics.
type ScreenState struct {
	Route string
	// Instance is the runtime's instance of the screen; it changes when
	// the screen is opened again.
	Instance string
	// Values are the screen's values; for a form, its live buffer.
	Values map[string]string
	// Dirty reports unsaved edits, typed or restored from a draft.
	Dirty bool
	// Picked are the selected row IDs of a list with multiple selection,
	// sorted.
	Picked []string
}

// State describes the screen at level of the navigation stack; ok is
// false when none is open there.
func (c *Controller) State(level int) (state ScreenState, ok bool) {
	s := c.at(level)
	if s == nil {
		return ScreenState{}, false
	}
	return ScreenState{Route: s.screen.Route, Instance: s.instance, Values: maps.Clone(s.values), Dirty: s.dirty(), Picked: slices.Clone(s.picked)}, true
}

// Depth is the number of screens on the navigation stack.
func (c *Controller) Depth() int { return len(c.stack) }

// Frame returns what to draw. wide reports whether the window has room
// for a list and a detail pane side by side.
func (c *Controller) Frame(wide bool) Frame {
	if c.wide != wide {
		// The window has room for more or fewer screens: the list on
		// view may be another one.
		c.wide = wide
		c.syncKeepAwake()
		c.updateLive()
		c.cancelSpeechIfInactive()
	}
	frame := Frame{Title: c.app.Name, ActiveTab: -1, Busy: c.busy}
	if len(c.stack) == 0 {
		frame.Panes = []PaneView{{Key: "empty", Heading: c.app.Name, Text: c.failed}}
		frame.Status = c.status
		return frame
	}
	n := c.mainLen()
	top := c.stack[n-1]
	if top.screen.Title != "" {
		frame.Title = top.screen.Title
	}
	for i, tab := range top.screen.Tabs {
		frame.Tabs = append(frame.Tabs, TabView{ID: tab.ID, Label: tab.Label, Icon: tab.Icon})
		if tab.ID == top.screen.ActiveTab {
			frame.ActiveTab = i
		}
	}
	switch {
	case wide && c.navigable(top.screen):
		frame.Panes = []PaneView{c.pane(n-1, -1)}
		frame.Placeholder = "Select an item to see it here."
		if picked := len(top.picked); picked > 1 {
			frame.Placeholder = fmt.Sprintf("%d items selected", picked)
		}
	case wide && n >= 2 && c.detailParent(c.stack[n-2].screen, top):
		frame.Panes = []PaneView{c.pane(n-2, top.row), c.pane(n-1, -1)}
		frame.Panes[1].CanGoBack = false
	default:
		frame.Panes = []PaneView{c.pane(n-1, -1)}
	}
	notice := frame.Panes[len(frame.Panes)-1].Notice
	if c.sheetAt >= 0 {
		last := len(c.stack) - 1
		pane := c.pane(last, -1)
		pane.CanGoBack = last > c.sheetAt
		dismiss := "Close"
		if c.stack[last].isForm() {
			dismiss = "Cancel"
		}
		frame.Sheet = &SheetView{Pane: pane, Dismiss: dismiss}
		notice = pane.Notice
	}
	frame.Status = joinStatus(c.status, notice, c.liveStatus())
	return frame
}

// mainLen is the number of screens in the window, under any sheet.
func (c *Controller) mainLen() int {
	if c.sheetAt >= 0 {
		return c.sheetAt
	}
	return len(c.stack)
}

func buildRowMoves(level int, s *session) map[string]RowMoveTargets {
	rows := s.screen.List.Rows
	var moves map[string]RowMoveTargets
	var seenNoMove map[string]struct{}
	for i, row := range rows {
		if row.ID == "" || row.Disabled {
			continue
		}
		if _, dup := moves[row.ID]; dup {
			continue
		}
		if _, dup := seenNoMove[row.ID]; dup {
			continue
		}
		var up, down *RowMoveTarget
		if i > 0 && !rows[i-1].Disabled && rows[i-1].ID != "" {
			up = &RowMoveTarget{level: level, serial: s.serial, row: row.ID, neighbor: rows[i-1].ID, offset: -1}
		}
		if i+1 < len(rows) && !rows[i+1].Disabled && rows[i+1].ID != "" {
			down = &RowMoveTarget{level: level, serial: s.serial, row: row.ID, neighbor: rows[i+1].ID, offset: 1}
		}
		if up != nil || down != nil {
			if moves == nil {
				moves = make(map[string]RowMoveTargets, len(rows))
			}
			moves[row.ID] = RowMoveTargets{Up: up, Down: down}
		} else if len(rows) > 1 {
			if seenNoMove == nil {
				seenNoMove = make(map[string]struct{})
			}
			seenNoMove[row.ID] = struct{}{}
		}
	}
	return moves
}

func (c *Controller) populatePaneList(level, selected int, s *session, list *ListView) {
	if len(s.screen.List.Sections) != 0 {
		list.Key = fmt.Sprint(s.listKey)
	}
	list.Selected = selected
	list.Loading = s.loading
	if list.Grid != nil {
		list.Grid.Key = s.gridKey
		list.Grid.Focused = s.gridFocus
	}
	if list.Reorder {
		list.Selected = rowIndex(s.screen.List, s.selectedID)
		if c.reorderList(level) == s {
			list.MoveUp = s.moveTarget(level, -1)
			list.MoveDown = s.moveTarget(level, 1)
			if s.screen.List.ReorderAction != "" {
				list.RowMoves = buildRowMoves(level, s)
			}
		}
	}
	// The query being typed shows instead of the opened one.
	if list.Search != nil {
		if value, ok := s.pending[list.Search.Key]; ok {
			list.Search.Value = value
		}
	}
	for i := range list.Filters {
		if value, ok := s.pending[list.Filters[i].Key]; ok {
			list.Filters[i].Value = value
		}
	}
	if len(s.picked) > 0 {
		picked := make(map[string]struct{}, len(s.picked))
		for _, id := range s.picked {
			picked[id] = struct{}{}
		}
		for i, row := range s.screen.List.OrderedRows() {
			if _, ok := picked[row.ID]; ok {
				list.Chosen = append(list.Chosen, i)
			}
		}
	}
}

func populatePaneForm(s *session, pane *PaneView) {
	pane.Form.Key = pane.Key
	pane.Form.Version = s.version
	editor := s.editor
	if editor != nil && editor.Message != "" && s.revision > s.reported {
		quiet := *editor
		quiet.Message = ""
		editor = &quiet
	}
	pane.Form.Status = formStatus(*s.screen.Form, editor, s.changed, s.message)
	for i := range pane.Form.Fields {
		field := &pane.Form.Fields[i]
		if field.Kind == nativeui.FieldSecureText {
			field.Value = s.secure[field.Key].value
		} else if value, ok := s.values[field.Key]; ok {
			field.Value = value
		}
		field.Error = s.errors[field.Key]
	}
}

func (c *Controller) pane(level, selected int) PaneView {
	s := c.stack[level]
	pane := c.renderer.mapScreen(s.screen, s.media, s.tableOrder, s.picked)
	pane.Level = level
	pane.Key = s.key()
	pane.CanGoBack = level > 0
	if s.retryFile != nil {
		pane.Commands, pane.More = nil, nil
		pane.Primary = &ActionView{ID: checkFileResult, Label: "Check result", Primary: true}
	} else if c.fileDrop && !c.busy && !c.asking && !s.unresolvedSave() && s.screen.FileDropAction != "" && c.renderer.blocked(s.screen) == "" {
		pane.FileDrop = &FileDropTarget{level: level, serial: s.serial, revision: s.revision, action: s.screen.FileDropAction}
	}
	if list := pane.List; list != nil {
		c.populatePaneList(level, selected, s, list)
	}
	if pane.Form != nil {
		populatePaneForm(s, &pane)
	}
	return pane
}

// navigable reports whether a screen's collection opens details, so
// it can sit beside them in master-detail.
func (c *Controller) navigable(screen nativeui.Screen) bool {
	if c.renderer.blocked(screen) != "" {
		return false
	}
	if table := screen.Table; table != nil && c.renderer.Capabilities[nativeui.CapabilityTable] == nativeui.SupportAvailable {
		return slices.ContainsFunc(table.Rows, func(row nativeui.TableRow) bool { return !row.Disabled && row.Destination != "" })
	}
	if screen.List == nil || screen.Form != nil {
		return false
	}
	for _, row := range screen.List.OrderedRows() {
		if row.Destination != "" {
			return true
		}
	}
	return false
}

// A table refresh can remove its last navigable row while its editor
// remains open. Keep both panes until the person leaves the editor.
func (c *Controller) detailParent(parent nativeui.Screen, detail *session) bool {
	return c.navigable(parent) || parent.Table != nil && detail.rowID != "" && c.renderer.blocked(parent) == ""
}

// rowFor is the index of the row on s that opens route, or -1.
func rowFor(s *session, route, id string) int {
	if s.screen.List == nil || route == "" {
		return -1
	}
	return slices.IndexFunc(s.screen.List.OrderedRows(), func(row nativeui.Row) bool {
		return row.Destination == route && (id == "" || row.ID == id && !row.Disabled)
	})
}

// at returns the session at level, or nil.
func (c *Controller) at(level int) *session {
	if level < 0 || level >= len(c.stack) {
		return nil
	}
	return c.stack[level]
}
