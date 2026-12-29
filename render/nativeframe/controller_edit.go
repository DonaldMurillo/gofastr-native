package nativeframe

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Edit records a change to field key of the form at level. A disabled
// field keeps its value, and a select refuses a disabled option: a window
// may still list one that was the value when the form opened.
func (c *Controller) Edit(level int, key string, value string) {
	s := c.at(level)
	if s == nil || s.closed || !s.isForm() {
		return
	}
	fields := s.screen.Form.Fields
	i := slices.IndexFunc(fields, func(f nativeui.Field) bool { return f.Key == key })
	if i < 0 || fields[i].Disabled || fields[i].ReadOnly {
		return
	}
	if fields[i].Kind == nativeui.FieldSecureText {
		if s.secure[key].value != value {
			s.secureRevision++
			if value == "" {
				delete(s.secure, key)
			} else {
				if s.secure == nil {
					s.secure = make(map[string]secureInput)
				}
				s.secure[key] = secureInput{value: value, revision: s.secureRevision}
			}
			delete(s.errors, key)
			s.message = ""
			c.changed()
		}
		return
	}
	if (fields[i].Kind == "select" || fields[i].Kind == nativeui.FieldCombobox) && slices.ContainsFunc(fields[i].Options, func(o nativeui.Option) bool { return o.Value == value && o.Disabled }) {
		c.changed()
		return
	}
	if field := fields[i]; field.Kind == "slider" {
		if _, err := field.Slider.Parse(value); err != nil {
			return
		}
	}
	if old, ok := s.values[key]; !ok || old == value {
		return
	}
	s.values[key] = value
	s.revision++
	s.changed = true
	s.message = ""
	s.stopCheckpoint()
	s.cancelCheckpoint = c.surface.After(CheckpointDelay, func() { c.checkpoint(s) })
	c.changed()
}

func (c *Controller) checkpoint(s *session) {
	s.cancelCheckpoint = nil
	if s.closed {
		return
	}
	revision := s.revision
	c.send(s, "checkpoint", nil, func(reply nativeui.Reply, err error) {
		if s.closed || revision != s.revision {
			return
		}
		if err == nil && reply.Error == nil && reply.Editor != nil && reply.Revision == revision {
			s.editor = reply.Editor
			s.changed = false
			c.changed()
		}
		if retry := s.retryService; retry != nil {
			s.retryService = nil
			retry()
		}
	})
}

// The prefix keeps this local command distinct from app action IDs.
const checkFileResult = "@check-file-result"

// Complete checks the topmost pending file result. It never repeats the
// picker or its continuation and does nothing if no result is pending.
func (c *Controller) Complete() {
	for _, s := range slices.Backward(c.stack) {
		if s.retryFile != nil {
			s.retryFile()
			return
		}
	}
}
