package nativeframe

import (
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func (c *Controller) file(s *session, values map[string]string, id string, exporting bool, run func(func(nativeui.FileResult))) {
	c.filePending = true
	c.begin(c.status)
	answered := false
	run(func(outcome nativeui.FileResult) {
		if answered {
			return
		}
		answered = true
		s.stopCheckpoint()
		submitted := maps.Clone(values)
		if s.isForm() {
			maps.Copy(submitted, s.values)
		}
		c.fileResult(s, submitted, id, outcome, exporting)
	})
}

func (c *Controller) fileResult(s *session, values map[string]string, id string, outcome nativeui.FileResult, exporting bool) {
	request := requestID()
	c.send(s, "file-result", func(command *nativeui.Command) {
		command.RequestID, command.FileID, command.FileResult, command.Values = request, id, &outcome, values
	}, func(reply nativeui.Reply, err error) {
		if err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code != "pending" {
			if reply.Error.Code == "validation" && outcome.Status == nativeui.EffectCompleted {
				// The runtime rejected the input before it ran the continuation.
				// Settle the open task as failed so the editor can be used again.
				c.fileResult(s, values, id, nativeui.FileResult{Status: nativeui.EffectFailed}, false)
				return
			}
			c.filePending = false
			if reply.Editor != nil {
				s.editor = reply.Editor
			}
			c.report(s, reply.Error)
			return
		}
		announcement := ""
		if exporting && outcome.Status == nativeui.EffectCompleted {
			announcement = "File saved"
		}
		// Read completion even if the acknowledgement was lost. Never resubmit
		// an outcome that might already have run the continuation.
		c.complete(request, id, s, 1, values, announcement, nil, false)
	})
}

// present shows a presentation the action asked for and sends the answer
// with respond, then completes the respond like an action. Cancelling
// sends respond too; the runtime runs nothing for it. The controller
// stays busy throughout, so nothing else starts meanwhile.
func (c *Controller) present(s *session, values map[string]string, presentation nativeui.Presentation, id, warning string, picked []string) {
	c.changed()
	c.surface.Present(presentView(presentation, warning, picked), func(choice string, selected []string) {
		if selected == nil {
			selected = []string{}
		}
		request := requestID()
		c.send(s, "respond", func(command *nativeui.Command) {
			command.RequestID, command.PresentationID, command.Choice = request, id, choice
			command.Selected, command.Values = selected, maps.Clone(values)
		}, func(reply nativeui.Reply, err error) {
			code := ""
			if reply.Error != nil {
				code = reply.Error.Code
			}
			switch {
			case err != nil:
				c.busy, c.status = false, ""
				c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
			case code == "validation" || code == "stale":
				// Ask again, with the reason and the person's choices.
				c.present(s, values, presentation, id, reply.Error.Message, selected)
			case code != "" && code != "unknown" && code != "internal" && code != "pending":
				c.busy, c.status = false, ""
				c.report(s, reply.Error)
			default:
				c.complete(request, "", s, 1, values, "", nil, false)
			}
		})
	})
}

// apply follows an action's result from session s.
func (c *Controller) apply(response nativeui.Response, s *session) {
	level := slices.Index(c.stack, s)
	if level < 0 {
		c.reload(nil)
		return
	}
	navigation := response.Navigation
	switch {
	case navigation != nil && (navigation.Kind == "push" || navigation.Kind == "sheet"):
		route := navigation.Route
		if route == "" && response.Screen != nil {
			route = response.Screen.Route
		}
		if route == "" {
			c.reload(nil)
			return
		}
		// A sheet opens over the window and leaves its screens alone.
		if navigation.Kind == "sheet" && c.sheetAt < 0 {
			announced := c.status
			c.begin("Opening…")
			c.open(route, nil, func(fresh *session) {
				if !slices.Contains(c.stack, s) {
					c.closeSession(fresh)
					c.finish(announced)
					return
				}
				c.sheetAt = len(c.stack)
				c.stack = append(c.stack, fresh)
				c.cancelSpeechIfInactive()
				c.finish(announced)
			}, c.openFailed)
			return
		}
		// The new screen replaces whatever is open above s, which may
		// have changes to keep or discard first.
		serial := s.serial
		announced := c.status
		c.leaveFrom(level+1, func() {
			c.begin("Opening…")
			c.open(route, nil, func(fresh *session) {
				fresh.row, fresh.destination = rowFor(s, route, ""), route
				fresh.rowID = sectionRowID(s, fresh.row)
				c.replaceAbove(level, serial, fresh)
				c.finish(announced)
			}, c.openFailed)
		}, c.changed)
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss") &&
		c.sheetAt >= 0 && level >= c.sheetAt && (navigation.Kind == "dismiss" || level == c.sheetAt):
		// Dismissing the sheet, or popping its first screen, closes it.
		announced := c.status
		var saved string
		if response.Saved != nil {
			saved = response.Saved.Route
		}
		c.endSheet(func() {
			c.status = announced
			// savedLevel may close a clean detail to make room, so it
			// runs only when there is a saved screen to show, beside a
			// list in a wide window.
			level := -1
			if saved != "" && c.wide {
				level = c.savedLevel()
			}
			c.reloadShowing(saved, level)
		})
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss"):
		target := level - 1
		if navigation.Route != "" {
			for i := level - 1; i >= 0; i-- {
				if c.stack[i].screen.Route == navigation.Route {
					target = i
					break
				}
			}
		}
		if target < 0 {
			c.reload(nil)
			return
		}
		// Screens above s, such as a form beside the list that popped,
		// close too, so their unsaved changes are kept or discarded first.
		announced := c.status
		c.leaveFrom(level+1, func() {
			if slices.Index(c.stack, s) != level || c.at(target) == nil {
				c.changed()
				return
			}
			c.status = announced
			c.closeFrom(target + 1)
			// Beside a list, a saved item stays open as the item it now
			// is, with its row selected. The list is checked once it is
			// read again: the first item saved gives an empty list a row.
			if saved := response.Saved; saved != nil && c.sheetAt < 0 && (c.stack[target].screen.List != nil || c.stack[target].screen.Table != nil) {
				c.reloadShowing(saved.Route, target)
				return
			}
			c.reload(nil)
		}, c.changed)
	default:
		if response.Screen != nil && !s.isForm() {
			s.screen = *response.Screen
			s.media = c.renderer.mapMedia(s.screen)
		}
		c.reload(nil)
	}
}

// reloadShowing reads the screens on view again and, beside a list at
// level, opens saved as the item it now is, with its row selected.
func (c *Controller) reloadShowing(saved string, level int) {
	if saved == "" || !c.wide || level < 0 {
		c.reload(nil)
		return
	}
	c.reload(func() {
		parent := c.at(level)
		if parent == nil || level != c.mainLen()-1 || !c.navigable(parent.screen) {
			c.finish(c.status)
			return
		}
		serial := parent.serial
		c.begin(c.status)
		c.open(saved, nil, func(fresh *session) {
			fresh.row, fresh.destination = rowFor(parent, saved, ""), saved
			fresh.rowID = sectionRowID(parent, fresh.row)
			// In a list with multiple selection, one picked row is the
			// row that is open, as picking one opens it. Several picked
			// rows stay picked.
			if list := parent.screen.List; list != nil && list.Selection != nil && fresh.row >= 0 && len(parent.picked) <= 1 {
				parent.picked = []string{list.OrderedRows()[fresh.row].ID}
			}
			if table := parent.screen.Table; table != nil {
				match := func(row nativeui.TableRow) bool { return !row.Disabled && row.Destination == saved }
				at := slices.IndexFunc(table.Rows, func(row nativeui.TableRow) bool {
					return match(row) && slices.Contains(parent.picked, row.ID)
				})
				if at < 0 {
					at = slices.IndexFunc(table.Rows, match)
				}
				if at >= 0 {
					fresh.rowID = table.Rows[at].ID
					parent.picked = []string{fresh.rowID}
				}
			}
			c.replaceAbove(level, serial, fresh)
			c.finish(c.status)
		}, c.openFailed)
	})
}

// savedLevel is where a saved item opens after a sheet closes: the list
// at the top of the window. A list with a screen open beside it counts
// only when that screen has no unsaved changes, which closing it would
// lose.
func (c *Controller) savedLevel() int {
	n := c.mainLen()
	switch {
	case n >= 1 && c.navigable(c.stack[n-1].screen):
		return n - 1
	case n >= 2 && c.navigable(c.stack[n-2].screen) && !c.stack[n-1].dirty():
		c.closeFrom(n - 1)
		return n - 2
	}
	return -1
}

// endSheet leaves the sheet's screens, closes the sheet and runs then. A
// person who keeps editing stays in the sheet.
func (c *Controller) endSheet(then func()) {
	at := c.sheetAt
	if at < 0 {
		then()
		return
	}
	c.leaveFrom(at, func() {
		if c.sheetAt != at {
			c.changed()
			return
		}
		c.closeFrom(at)
		then()
	}, c.changed)
}

// CloseSheet closes the sheet: its Cancel or Close button, or Escape.
func (c *Controller) CloseSheet() {
	at := c.sheetAt
	if at < 0 || c.asking {
		return
	}
	if c.ocr != nil {
		c.waiting = c.CloseSheet
		c.CancelTextRecognition()
		return
	}
	if c.streamShare != nil {
		c.waiting = c.CloseSheet
		c.CancelStreamShare()
		return
	}
	if c.speech != nil {
		c.waiting = c.CloseSheet
		c.CancelSpeech()
		return
	}
	if c.settleServiceForClose(c.CloseSheet) {
		return
	}
	if surface, ok := c.surface.(FileCancelSurface); ok && c.filePending {
		if c.fileClose == nil {
			c.fileClose = func() {
				if c.sheetAt == at {
					c.CloseSheet()
				}
			}
			surface.CancelFile()
		}
		return
	}
	if c.busy {
		return
	}
	c.endSheet(c.changed)
}

func (c *Controller) settleServiceForClose(close func()) bool {
	if !c.servicePending || (c.services.CancelPending == nil && !c.serviceAsync) {
		return false
	}
	if c.closeAfterService != nil {
		return true
	}
	c.closeAfterService = close
	c.waiting = nil
	for _, s := range c.stack {
		if retry := s.retryService; retry != nil {
			s.retryService = nil
			retry()
			return true
		}
	}
	if c.serviceAsync && c.serviceCancel != nil {
		c.serviceCancel()
	}
	if c.services.CancelPending != nil {
		c.services.CancelPending()
	}
	return true
}
