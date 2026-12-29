package nativeframe

import (
	"fmt"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Search asks for a list's results once typing in its search box pauses.
func (c *Controller) Search(level int, text string) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.SearchKey == "" {
		return
	}
	if c.cancelSearch != nil {
		c.cancelSearch()
	}
	route, key := s.screen.Route, s.screen.List.SearchKey
	c.cancelSearch = c.surface.After(SearchDelay, func() {
		c.cancelSearch = nil
		// The list may have been read again meanwhile; search the one
		// now at its place.
		if now := c.at(level); now != nil && now.screen.Route == route {
			c.Query(level, key, text)
		}
		c.updateLive()
	})
	// Typing stops watching the list; its results are watched instead.
	c.updateLive()
}

// LoadMore reads a list's next page.
func (c *Controller) LoadMore(level int) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.Paging == nil || s.screen.List.Paging.Next == "" || s.loading {
		return
	}
	s.loading = true
	c.Query(level, s.screen.List.Paging.Key, s.screen.List.Paging.Next)
}

// Query sets one of a list's query values, a filter, its search or its
// page, and opens the list again with the query. A search or filter
// change starts again from the first page. Only the newest query is
// opened: one set while another is read waits, and replaces any older
// one waiting.
func (c *Controller) Query(level int, key, value string) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || !slices.Contains(queryKeys(s.screen), key) {
		return
	}
	query := maps.Clone(s.pending)
	if query == nil {
		query = queryValues(s.screen, s.screen.Values)
	}
	if query[key] == value && s.pending == nil {
		return
	}
	query[key] = value
	if paging := s.screen.List.Paging; paging != nil && key != paging.Key {
		query[paging.Key] = ""
	}
	s.pending = query
	c.changed()
	c.requery(s)
}

// requery opens list s again with its pending query and puts the new
// instance in its place. While busy it waits for finish.
func (c *Controller) requery(s *session) {
	if c.busy || c.asking || s.pending == nil {
		return
	}
	sent := maps.Clone(s.pending)
	c.begin("")
	c.open(s.screen.Route, sent, func(fresh *session) {
		at := slices.Index(c.stack, s)
		if at < 0 {
			c.closeSession(fresh)
			c.finish("")
			return
		}
		c.adopt(s, fresh)
		if !maps.Equal(sent, s.pending) {
			fresh.pending = s.pending // newer typing, opened next
		}
		c.stack[at] = fresh
		c.closeSession(s)
		c.finish("")
	}, func(message string) {
		s.pending, s.loading = nil, false
		c.finish("")
		c.surface.Alert(message)
	})
}

// adopt carries what the person chose on old over to fresh, the same
// list read again: its place in the parent list, and the selected rows
// that are still there. The screen above, opened from one of fresh's
// rows, finds its row again.
func (c *Controller) adopt(old, fresh *session) {
	if c.keepAwakeOwner == old {
		c.keepAwakeOwner = fresh
	}
	fresh.row, fresh.destination, fresh.rowID, fresh.listKey = old.row, old.destination, old.rowID, old.listKey
	if rowIndex(fresh.screen.List, old.selectedID) >= 0 {
		fresh.selectedID = old.selectedID
	}
	adoptTable(old, fresh)
	if fresh.screen.List != nil && fresh.screen.List.Grid != nil && old.screen.List != nil && old.screen.List.Grid != nil {
		fresh.gridKey, fresh.gridFocus = old.gridKey, old.gridFocus
	}
	if list := fresh.screen.List; list != nil && list.Selection != nil && old.screen.List != nil && old.screen.List.Selection != nil {
		fresh.picked = nil
		for _, row := range list.OrderedRows() {
			if !row.Disabled && slices.Contains(old.picked, row.ID) {
				fresh.picked = append(fresh.picked, row.ID)
			}
		}
		slices.Sort(fresh.picked)
	}
	if at := slices.Index(c.stack, old); at >= 0 {
		if above := c.at(at + 1); above != nil && above.destination != "" {
			above.row = rowFor(fresh, above.destination, above.rowID)
		}
	}
}

func sectionRowID(s *session, index int) string {
	if index >= 0 && s.screen.List != nil && len(s.screen.List.Sections) != 0 {
		return s.screen.List.OrderedRows()[index].ID
	}
	return ""
}

// Select records the rows selected in a list with multiple selection.
// It refuses more than the list's maximum and returns false, so the
// window puts the selection back. Beside a list, one selected row opens
// it; several close the screen beside it, which shows the count.
func (c *Controller) Select(level int, indexes []int) bool {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.Selection == nil {
		return false
	}
	rows := s.screen.List.OrderedRows()
	var ids []string
	for _, i := range indexes {
		if i >= 0 && i < len(rows) && !rows[i].Disabled {
			ids = append(ids, rows[i].ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if maximum := s.screen.List.Selection.Maximum; maximum > 0 && len(ids) > maximum {
		c.status = fmt.Sprintf("You can select up to %d items.", maximum)
		c.changed()
		return false
	}
	if slices.Equal(ids, s.picked) {
		return true
	}
	previous := s.picked
	s.picked = ids
	switch {
	case s.screen.List.Grid != nil:
		c.changed()
	// One row opens beside the list. A narrow window or a sheet keeps
	// the list, so more rows can be picked; Enter or a double-click
	// opens one.
	case len(ids) == 1 && c.wide && level < c.mainLen() && rows[slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == ids[0] })].Destination != "":
		c.OpenRow(level, slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == ids[0] }))
	case len(ids) > 1 && level+1 < c.mainLen():
		c.closeBeside(level, s, previous)
	default:
		c.changed()
	}
	return true
}

// closeBeside closes the screen beside list s at level once several of
// its rows are selected. While an action runs it waits, so the screen
// the action belongs to stays open until the reply, and stays open if
// that reply opens a sheet over it.
func (c *Controller) closeBeside(level int, s *session, previous []string) {
	if c.busy {
		c.waiting = func() {
			if c.at(level) == s && len(s.picked) > 1 && c.sheetAt < 0 && level+1 < c.mainLen() {
				c.closeBeside(level, s, previous)
			}
		}
		c.changed()
		return
	}
	c.leaveFrom(level+1, func() {
		c.closeFrom(level + 1)
		c.changed()
	}, func() {
		s.picked = previous
		c.changed()
	})
}
