package nativeframe

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// reload reads the screens on view again, since an action or a closed
// screen may have changed their data. Forms keep their buffers and refresh
// presentation data when supported. Other screens open again with their
// values. When set, then runs even when a read fails and must call finish.
func (c *Controller) reload(then func()) {
	var stale []*session
	n := c.mainLen()
	for _, s := range c.stack[max(0, n-2):n] {
		if !s.isForm() || c.renderer.MediaComponent != "" || s.screen.Progress != nil {
			stale = append(stale, s)
		}
	}
	if top := c.stack[len(c.stack)-1]; c.sheetAt >= 0 && (!top.isForm() || c.renderer.MediaComponent != "" || top.screen.Progress != nil) {
		stale = append(stale, top)
	}
	status := c.status
	var next func(i int)
	next = func(i int) {
		if i == len(stale) {
			if then != nil {
				then() // it ends the request itself
				return
			}
			c.finish(status)
			return
		}
		old := stale[i]
		if old.isForm() {
			c.refreshMedia(old, func() { next(i + 1) })
			return
		}
		// A view refreshes in place when the runtime can send a patch,
		// keeping the instance and the pane's key.
		if c.viewPatchable(old) {
			c.refreshView(old, func(ok bool) {
				if ok {
					next(i + 1)
				} else {
					c.reopen(old, func() { next(i + 1) })
				}
			})
			return
		}
		c.reopen(old, func() { next(i + 1) })
	}
	c.begin(status)
	next(0)
}

// reopen opens the screen of old again with its values and puts the new
// instance in its place, then runs then, also when the read fails.
func (c *Controller) reopen(old *session, then func()) {
	// A list is read again with its query and page; its selection
	// is kept here and carried over.
	values := old.screen.Values
	if old.screen.List != nil || old.screen.Table != nil {
		values = queryValues(old.screen, values)
	}
	c.open(old.screen.Route, values, func(fresh *session) {
		if at := slices.Index(c.stack, old); at >= 0 {
			c.adopt(old, fresh)
			if old.screen.RichText != nil && fresh.screen.RichText != nil ||
				old.screen.Progress != nil && fresh.screen.Progress != nil {
				fresh.paneSerial = old.paneSerial
			}
			fresh.pending = old.pending
			c.stack[at] = fresh
			c.closeSession(old)
		} else {
			c.closeSession(fresh)
		}
		then()
	}, func(string) { then() })
}

// leaveFrom leaves every session from level up, top first, then calls
// proceed. cancelled runs if one of them stays.
func (c *Controller) leaveFrom(level int, proceed, cancelled func()) {
	var next func(i int)
	next = func(i int) {
		if i < max(level, 0) {
			proceed()
			return
		}
		c.leave(c.stack[i], func() { next(i - 1) }, cancelled)
	}
	next(len(c.stack) - 1)
}

// leave asks the runtime whether s may close and runs proceed when it may:
// at once without unsaved changes, or after the person keeps or discards
// them. cancelled runs when they keep editing or leaving is refused.
func (c *Controller) leave(s *session, proceed, cancelled func()) {
	if s == nil || (!s.dirty() && !s.unresolvedSave()) {
		proceed()
		return
	}
	if c.busy {
		cancelled()
		return
	}
	cancelled = c.staying(cancelled)
	s.stopCheckpoint()
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", nil, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		if message := replyFailure(reply, err, "Couldn't check the draft."); message != "" || reply.Editor == nil {
			c.notify(s, firstNonEmpty(message, "Couldn't check the draft."))
			cancelled()
			return
		}
		s.editor, s.changed = reply.Editor, false
		if reply.Editor.Pending || reply.Editor.Unknown {
			c.notify(s, firstNonEmpty(reply.Editor.Message, "Wait for the save to finish before leaving."))
			cancelled()
			return
		}
		if reply.Editor.CanLeave {
			proceed()
			c.flushQueries()
			return
		}
		c.changed()
		c.asking = true
		c.surface.Ask(leavePrompt(s.screen.Form), func(choice string) {
			c.asking = false
			if choice != "keep" && choice != "discard" {
				cancelled()
				return
			}
			c.choose(s, choice, proceed, cancelled)
		})
	})
}

func (c *Controller) choose(s *session, choice string, proceed, cancelled func()) {
	cancelled = c.staying(cancelled)
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", func(command *nativeui.Command) { command.Choice = choice }, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		editor := reply.Editor
		if message := replyFailure(reply, err, ""); message != "" || editor == nil || !editor.CanLeave || editor.Pending || editor.Unknown {
			c.notify(s, firstNonEmpty(message, "The draft could not be kept. Save it or try again."))
			cancelled()
			return
		}
		s.editor = editor
		proceed()
		c.flushQueries()
	})
}

// staying wraps cancelled to also drop a row or tab chosen while the
// leave ran: the person stayed, so it must not open later.
func (c *Controller) staying(cancelled func()) func() {
	return func() {
		c.waiting = nil
		cancelled()
		c.flushQueries()
	}
}

// typedSince stays on form s when it was edited while a leave was in
// flight: the answer was for older text, and closing would lose the newer.
func (c *Controller) typedSince(s *session, cancelled func()) {
	s.changed = true
	c.notify(s, "You kept typing, so this form stayed open.")
	cancelled()
}

// report shows a failed action beside a form's fields, or as an alert.
func (c *Controller) report(s *session, failure *nativeui.ActionError) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.errors = failure.Fields
		if s.editor != nil && len(s.editor.Fields) > 0 {
			s.errors = s.editor.Fields
		}
		s.message = failure.Message
		s.reported = s.revision
		c.finish("")
		return
	}
	c.finish("")
	c.surface.Alert(failure.Message)
}

// notify shows message under an open form, or as an alert.
func (c *Controller) notify(s *session, message string) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.message = message
		s.reported = s.revision
		c.changed()
		return
	}
	c.changed()
	c.surface.Alert(message)
}

func (c *Controller) openFailed(message string) {
	c.finish("")
	c.surface.Alert(message)
}

// replaceAbove puts fresh above level, closing what was there, if the
// screen at level is still the one with serial.
func (c *Controller) replaceAbove(level, serial int, fresh *session) {
	if c.at(level) == nil || c.stack[level].serial != serial {
		c.closeSession(fresh)
		return
	}
	c.closeFrom(level + 1)
	c.stack = append(c.stack, fresh)
}

// closeFrom closes the sessions from level up and drops them.
func (c *Controller) closeFrom(level int) {
	if c.sheetAt >= 0 && level <= c.sheetAt {
		c.sheetAt = -1
	}
	for _, s := range c.stack[level:] {
		c.closeSession(s)
	}
	c.stack = c.stack[:level]
}

func (c *Controller) closeSession(s *session) {
	if s.closed {
		return
	}
	s.closed = true
	s.secure = nil
	if c.keepAwakeOwner == s {
		c.ReleaseKeepAwake()
	}
	if c.ocr != nil && c.ocr.owner == s {
		c.busy, c.servicePending = false, false
		c.stopTextRecognition()
	}
	if c.streamShare != nil && c.streamShare.owner == s {
		c.busy, c.servicePending = false, false
		c.stopStreamShare()
	}
	if c.serviceOwner == s {
		c.cancelService()
		c.busy, c.servicePending = false, false
	}
	if c.speech != nil && c.speech.owner == s {
		c.busy, c.servicePending = false, false
		c.stopSpeech()
	}
	s.stopCheckpoint()
	c.send(s, "close", nil, func(nativeui.Reply, error) {})
}
