package linux

import (
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// A single Linux path can expand threefold when percent-encoded.
const maxDropURIBytes = 16 << 10

// dropPath accepts exactly one local URI. Validate the original spelling
// before GIO can discard a file authority or resolve dot segments.
func dropPath(list string) string {
	if len(list) > maxDropURIBytes || strings.ContainsRune(list, 0) {
		return ""
	}
	var name string
	for line := range strings.SplitSeq(list, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if name != "" || !strings.HasPrefix(strings.ToLower(line), "file://") || strings.ContainsAny(line, "?#") {
			return ""
		}
		u, err := url.Parse(line)
		if err != nil || u.User != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) ||
			!path.IsAbs(u.Path) || u.Path == "/" || path.Clean(u.Path) != u.Path ||
			!utf8.ValidString(u.Path) || strings.ContainsAny(u.Path, "\x00\r\n\\") ||
			strings.Contains(strings.ToLower(u.RawPath), "%2f") {
			return ""
		}
		name = u.Path
	}
	return name
}

// A sheet owns its own target. Never fall through to a covered pane.
func dropTarget(frame nativeframe.Frame, sheet bool) *nativeframe.FileDropTarget {
	if frame.Busy || sheet != (frame.Sheet != nil) {
		return nil
	}
	if sheet {
		return frame.Sheet.Pane.FileDrop
	}
	if len(frame.Panes) == 0 {
		return nil
	}
	return frame.Panes[len(frame.Panes)-1].FileDrop
}

type fileDrop struct {
	owner fileOwner
	path  string
}

// The host keeps the path until the runtime issues a stream ticket for
// this exact screen, action and draft revision.
func (m *fileManager) dropFile(c *nativeframe.Controller, target nativeframe.FileDropTarget, drop fileDrop) bool {
	if m.closed.Load() || m.active != nil || drop.path == "" {
		return false
	}
	if current := dropTarget(c.Frame(false), drop.owner.sheet); current == nil || *current != target {
		return false
	}
	c.DropFile(target, func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
		m.start(id, request, true, &drop, answer)
	})
	return true
}
