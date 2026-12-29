package nativeframe

// OpenRow opens row index of the list on the screen at level. Screens
// above level are left first, so in master-detail the new screen replaces
// the open one once its unsaved changes are kept or discarded.
func (c *Controller) OpenRow(level, index int) {
	s := c.at(level)
	if s == nil {
		return
	}
	if s.screen.List == nil {
		return
	}
	rows := s.screen.List.OrderedRows()
	if index < 0 || index >= len(rows) {
		return
	}
	row := rows[index]
	if row.Disabled || row.Destination == "" {
		return
	}
	var rowID string
	if len(s.screen.List.Sections) != 0 || c.renderer.reorders(s.screen.List) || s.screen.List.Grid != nil {
		rowID = row.ID
	}
	if c.busy {
		// A reread can move the row before the pending open runs.
		c.waiting = func() {
			if parent := c.at(level); parent != nil && parent.listKey == s.listKey {
				if at := rowFor(parent, row.Destination, rowID); at >= 0 {
					c.OpenRow(level, at)
				}
			}
		}
		if c.speech != nil && (c.sheetAt < 0 || level >= c.sheetAt) {
			c.CancelSpeech()
		}
		return
	}
	if c.sheetAt >= 0 && level < c.sheetAt {
		return // the sheet is modal
	}
	if c.renderer.blocked(s.screen) != "" {
		return
	}
	c.openRow(level, s, index, rowID, row.Destination)
}

// openRow opens destination above level. A list row is found by index and
// a table row (index -1) by ID.
func (c *Controller) openRow(level int, s *session, index int, id, destination string) {
	if above := c.at(level + 1); len(c.stack) == level+2 &&
		(index >= 0 && above.row == index || index < 0 && above.rowID == id && above.destination == destination) {
		return // already open
	}
	serial := s.serial
	c.leaveFrom(level+1, func() {
		if c.at(level) == nil || c.stack[level].serial != serial {
			c.changed()
			return
		}
		c.begin("Opening…")
		c.open(destination, nil, func(fresh *session) {
			fresh.row, fresh.rowID, fresh.destination = index, id, destination
			c.replaceAbove(level, serial, fresh)
			c.finish("")
		}, c.openFailed)
	}, c.changed)
}

// OpenTab replaces the navigation stack with tab index's route, after
// leaving every open form.
func (c *Controller) OpenTab(index int) {
	if len(c.stack) == 0 {
		return
	}
	if c.busy {
		c.waiting = func() { c.OpenTab(index) }
		if c.speech != nil && c.sheetAt < 0 {
			c.CancelSpeech()
		}
		return
	}
	if c.sheetAt >= 0 {
		return // the sheet is modal
	}
	tabs := c.stack[len(c.stack)-1].screen.Tabs
	if index < 0 || index >= len(tabs) {
		return
	}
	tab := tabs[index]
	if len(c.stack) == 1 && c.stack[0].screen.Route == tab.Route {
		return
	}
	c.leaveFrom(0, func() {
		c.begin("Opening…")
		c.open(tab.Route, nil, func(fresh *session) {
			c.closeFrom(0)
			c.stack = []*session{fresh}
			c.finish("")
		}, c.openFailed)
	}, c.changed)
}

// Back leaves the top screen and shows the one below it, read again.
func (c *Controller) Back() {
	if len(c.stack) < 2 || len(c.stack)-1 == c.sheetAt {
		return
	}
	if c.speech != nil {
		c.waiting = func() { c.Back() }
		c.CancelSpeech()
		return
	}
	if c.busy {
		return
	}
	top := c.stack[len(c.stack)-1]
	c.leave(top, func() {
		if len(c.stack) < 2 || c.stack[len(c.stack)-1] != top {
			return
		}
		c.closeFrom(len(c.stack) - 1)
		c.status = ""
		c.reload(nil)
	}, c.changed)
}

// Close leaves every open form, top first, and calls proceed when the
// window may close. A person who keeps editing cancels it.
func (c *Controller) Close(proceed func()) {
	c.CloseWithCancel(proceed, func() {})
}

// CloseWithCancel also reports when the close was blocked or declined.
// Cancellable file operations and text recognition settle before closing.
func (c *Controller) CloseWithCancel(proceed, cancelled func()) {
	if c.ocr != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelTextRecognition()
		return
	}
	if c.streamShare != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelStreamShare()
		return
	}
	if c.speech != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelSpeech()
		return
	}
	if c.settleServiceForClose(func() { c.CloseWithCancel(proceed, cancelled) }) {
		return
	}
	if surface, ok := c.surface.(FileCancelSurface); ok && c.filePending {
		c.fileClose = func() { c.CloseWithCancel(proceed, cancelled) }
		surface.CancelFile()
		return
	}
	if c.busy || c.filePending || c.servicePending || c.asking {
		cancelled()
		return
	}
	if !c.started {
		proceed()
		return
	}
	c.leaveFrom(0, proceed, func() {
		c.changed()
		cancelled()
	})
}
