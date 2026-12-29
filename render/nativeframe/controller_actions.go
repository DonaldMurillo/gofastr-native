package nativeframe

import (
	"encoding/json"
	"maps"
	"slices"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Action runs action id on the screen at level and follows its result.
func (c *Controller) Action(level int, id string) {
	if s := c.at(level); id == checkFileResult && s != nil && s.retryFile != nil {
		s.retryFile()
		return
	}
	c.action(level, id, "", nil)
}

// RowAction runs an action exposed by an enabled row in a sectioned list.
// It uses the row key directly and leaves the picked rows as they were.
func (c *Controller) RowAction(level int, rowID, id string) {
	if rowID != "" && !c.asking && (c.sheetAt < 0 || level >= c.sheetAt) {
		c.action(level, id, rowID, nil)
	}
}

// FileDropTarget identifies one displayed pane or sheet at its current revision.
type FileDropTarget struct {
	level, serial int
	revision      uint64
	action        string
}

// DropFile admits the target's action with a host stream in place of the picker.
// The selected file stays with the host until the action requests the stream.
func (c *Controller) DropFile(target FileDropTarget, stream func(string, nativeui.FileRequest, func(nativeui.FileResult))) {
	frame := c.Frame(c.wide)
	panes := frame.Panes
	if frame.Sheet != nil {
		panes = []PaneView{frame.Sheet.Pane}
	}
	for _, pane := range panes {
		if pane.FileDrop != nil && *pane.FileDrop == target {
			s := c.stack[target.level]
			c.action(target.level, target.action, "", func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
				if s.revision != target.revision {
					answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
					return
				}
				stream(id, request, func(result nativeui.FileResult) {
					if s.revision != target.revision {
						result = nativeui.FileResult{Status: nativeui.EffectCancelled}
					}
					answer(result)
				})
			})
			return
		}
	}
	if !c.busy && !c.asking {
		c.status = "Drop cancelled. The screen changed."
		c.changed()
	}
}

type fileStream func(string, nativeui.FileRequest, func(nativeui.FileResult))

func (c *Controller) action(level int, id, rowID string, drop fileStream) {
	s := c.at(level)
	if s == nil || c.busy || c.asking || (c.sheetAt >= 0 && level < c.sheetAt) || c.renderer.blocked(s.screen) != "" {
		return
	}
	if rowID == "" {
		index := slices.IndexFunc(s.screen.Actions, func(a nativeui.Action) bool { return a.ID == id })
		if index < 0 {
			return
		}
		if route := s.screen.Actions[index].WindowRoute; route != "" {
			if surface, ok := c.surface.(WindowSurface); ok && drop == nil {
				surface.OpenWindow(route)
			}
			return
		}
	} else if list := s.screen.List; list == nil || len(list.Sections) == 0 || !slices.ContainsFunc(list.OrderedRows(), func(row nativeui.Row) bool {
		return row.ID == rowID && !row.Disabled && (hasRowAction(row.LeadingActions, id) || hasRowAction(row.TrailingActions, id))
	}) {
		return
	}
	var extra map[string]string
	if rowID != "" {
		extra = map[string]string{"row": rowID}
	}
	c.runAction(s, id, extra, drop)
}

func (c *Controller) runAction(s *session, id string, extra map[string]string, drop fileStream) {
	s.stopCheckpoint()
	request := requestID()
	values := maps.Clone(s.values)
	if values == nil && len(extra) != 0 {
		values = make(map[string]string)
	}
	maps.Copy(values, extra)
	if selection := selectionFor(s.screen); selection != nil {
		values[selection.Key] = encodeSelection(s.picked)
	}
	var secure map[string]secureInput
	if drop == nil {
		secure = maps.Clone(s.secure)
	}
	c.begin("Working…")
	c.send(s, "action", func(command *nativeui.Command) {
		command.RequestID, command.Action, command.Values = request, id, maps.Clone(values)
		for key, input := range secure {
			command.Values[key] = input.value
		}
		command.FileDrop = drop != nil
	}, func(reply nativeui.Reply, err error) {
		switch {
		case err != nil:
			c.busy, c.status = false, ""
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
		case reply.Error != nil && reply.Response == nil:
			c.busy, c.status = false, ""
			if reply.Editor != nil {
				s.editor = reply.Editor
			}
			c.report(s, reply.Error)
		default:
			if reply.Error == nil {
				version := s.version
				for key, value := range secure {
					if s.secure[key] == value {
						delete(s.secure, key)
						s.version++
					}
				}
				if s.version != version {
					c.changed()
				}
			}
			c.complete(request, "", s, 1, values, "", drop, false)
		}
	})
}

func hasRowAction(actions []nativeui.RowAction, id string) bool {
	return slices.ContainsFunc(actions, func(action nativeui.RowAction) bool { return action.ID == id })
}

// encodeSelection is the wire form of selected row IDs: a sorted JSON
// array.
func encodeSelection(ids []string) string {
	sorted := slices.Sorted(slices.Values(ids))
	if sorted == nil {
		sorted = []string{}
	}
	encoded, _ := json.Marshal(sorted)
	return string(encoded)
}

// complete reads an action's settled result. The action never runs twice.
// An edit made while it ran makes the reply describe an older buffer, so
// complete asks again once against the newest one, and otherwise reports
// that the result could not be confirmed instead of replacing newer typing.
//
// fileID identifies the task to release if its result never arrived.
// values are what the action sent, including the list selection for any
// foreground effect it opens. complete itself sends the live buffer.
// announcement is a host outcome to show once the runtime settles it.
// keepScreen preserves the open page and editor for print outcomes.
func (c *Controller) complete(request, fileID string, s *session, retries int, values map[string]string, announcement string, drop fileStream, keepScreen bool) {
	sent := s.revision
	c.send(s, "complete", func(command *nativeui.Command) {
		command.RequestID, command.FileID = request, fileID
	}, func(reply nativeui.Reply, err error) {
		if s.closed {
			return
		}
		settlingService := c.servicePending
		if err != nil {
			if (settlingService || fileID != "") && retries > 0 {
				c.complete(request, fileID, s, retries-1, values, announcement, drop, keepScreen)
				return
			}
			c.filePending, c.servicePending = false, false
			c.busy, c.status = false, ""
			message := "The outcome is unconfirmed. It was not retried; check what was saved."
			if settlingService {
				message = serviceUnconfirmed
			}
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: message})
			return
		}
		if fileID != "" && reply.FileID == fileID && reply.Error != nil && reply.Error.Code == "pending" {
			// A manual check and the timer can both be queued. Only one may
			// read this receipt, even if the next read also returns pending.
			retry := sync.OnceFunc(func() {
				s.retryFile = nil
				if s.closed || c.shutdown {
					return
				}
				c.complete(request, fileID, s, 1, values, announcement, nil, false)
			})
			cancel := c.surface.After(fileSettlementDelay, retry)
			s.retryFile = func() {
				cancel()
				retry()
			}
			c.begin("The file operation is still running.")
			return
		}
		response := reply.Response
		issuedService := reply.Error == nil && response != nil && response.Service != nil && reply.ServiceID != ""
		outdated := (reply.Error != nil && reply.Error.Code == "stale") || (reply.Error == nil && s.revision != sent)
		folder := response != nil && response.Files != nil && response.Files.FolderPick != nil
		if outdated && (drop != nil || folder) && reply.FileID != "" {
			// The admission created a transfer for a revision the editor
			// has since left. Close the task without reading from disk.
			c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
				answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
			})
			return
		}
		if outdated && !issuedService && retries > 0 {
			c.complete(request, fileID, s, retries-1, values, announcement, drop, keepScreen)
			return
		}
		c.filePending, c.servicePending = false, false
		c.busy, c.status = false, ""
		if outdated && !issuedService {
			message := "The result could not be confirmed for your newest edits. They are kept; check what was saved."
			if settlingService {
				message = joinStatus(announcement, "Your newer edits are still in the editor.")
				if reply.Error != nil {
					message = serviceUnconfirmed
				}
			}
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: message})
			return
		}
		if !outdated && reply.Editor != nil {
			s.editor = reply.Editor
		}
		if reply.Error != nil {
			if s.screen.List != nil && s.screen.List.ReorderAction != "" && (values["moveBefore"] != "" || values["moveAfter"] != "") &&
				(reply.Error.Code == "conflict" || reply.Error.Code == "forbidden" || reply.Error.Code == "not_found") {
				c.status = reply.Error.Message
				c.reload(nil)
				return
			}
			if settlingService && reply.Error.Code == "pending" {
				c.report(s, &nativeui.ActionError{Code: "unknown", Message: serviceUnconfirmed})
				return
			}
			c.report(s, reply.Error)
			return
		}
		if response == nil {
			c.finish("")
			return
		}
		if response.Saved != nil && response.Saved.Route != "" {
			s.screen.Route = response.Saved.Route
		}
		if !outdated && s.isForm() && reply.Editor != nil {
			s.changed = false
			// A clean editor shows the values Go saved, which may be
			// normalized. Newer typing is never replaced.
			printing := keepScreen || issuedService && response.Service.Print != nil
			if !reply.Editor.Dirty && !printing {
				for key, value := range reply.Editor.Values {
					if _, ok := s.values[key]; ok {
						s.values[key] = value
					}
				}
				s.version++
			}
			s.errors, s.message = nil, ""
		}
		if issuedService {
			// Admission fixes the service input. Settle with the current
			// editor buffer even if it changed after admission.
			c.service(s, values, reply.ServiceID, *response.Service)
			return
		}
		if file := response.Files; file != nil && reply.FileID != "" {
			switch {
			case drop != nil:
				c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
					drop(reply.FileID, *file, answer)
				})
				return
			case file.StreamPick != nil || file.StreamExport != nil || file.MultiPick != nil || file.FolderPick != nil ||
				file.PickBookmark != nil || file.ReopenBookmark != nil || file.ForgetBookmark != nil || file.ListBookmarks != nil:
				if surface, ok := c.surface.(StreamFileSurface); ok {
					c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
						surface.StreamFile(reply.FileID, *file, func(result nativeui.FileResult) {
							// A folder snapshot belongs to the revision that opened the picker.
							if folder && (s.closed || s.revision != sent) {
								result = nativeui.FileResult{Status: nativeui.EffectCancelled}
							}
							answer(result)
						})
					})
					return
				}
			case file.Pick != nil || file.Export != nil:
				if surface, ok := c.surface.(FileSurface); ok {
					c.file(s, values, reply.FileID, file.Export != nil, func(answer func(nativeui.FileResult)) {
						surface.File(*file, answer)
					})
					return
				}
			}
		}
		if settlingService {
			announcement = firstNonEmpty(response.Announcement, announcement)
		} else {
			announcement = joinStatus(response.Announcement, announcement)
		}
		c.status = joinStatus(announcement, unsupportedEffect(response.Result))
		if response.Presentation != nil {
			if reply.PresentationID == "" {
				c.report(s, &nativeui.ActionError{Code: "internal", Message: "The app asked a question this window could not show."})
				return
			}
			c.busy = true
			c.present(s, values, *response.Presentation, reply.PresentationID, "", nil)
			return
		}
		if keepScreen {
			c.finish(c.status)
			return
		}
		c.apply(*response, s)
	})
}
