package linux

import (
	"slices"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	trayItemRoot        int32 = 0
	trayItemOpen        int32 = 1
	trayItemSepTop      int32 = 2
	trayItemSepBottom   int32 = 3
	trayItemClose       int32 = 4
	trayItemFirstAction int32 = 100

	maxTrayMenuEntries = 32
)

// validTrayName reports whether name can be used as a notification-area title
// and tooltip.
func validTrayName(name string) bool {
	return strings.TrimSpace(name) != "" && !strings.ContainsRune(name, 0)
}

// sanitizeTrayID derives a stable StatusNotifierItem Id from app.ID or app.Name.
func sanitizeTrayID(id, name string) string {
	raw := strings.TrimSpace(id)
	if raw == "" {
		raw = strings.TrimSpace(name)
	}
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "gofastr-native"
	}
	return b.String()
}

// trayMenuEntry is one projected NotificationAreaMenu action bound to a
// monotonic DBusMenu item ID so clicks from an earlier screen never match.
type trayMenuEntry struct {
	ID       int32
	ActionID string
	Label    string
	RawLabel string
}

// trayMenuSnapshot captures the primary window's notification-area menu state
// at a single point in time.
type trayMenuSnapshot struct {
	Revision   uint32
	PaneKey    string
	PaneLevel  int
	Entries    []trayMenuEntry
	RawEntries []nativeui.MenuEntry
	Enabled    bool
}

func (s trayMenuSnapshot) sameStructure(other trayMenuSnapshot) bool {
	if s.PaneKey != other.PaneKey || s.PaneLevel != other.PaneLevel || len(s.Entries) != len(other.Entries) {
		return false
	}
	for i := range s.Entries {
		if s.Entries[i].ActionID != other.Entries[i].ActionID || s.Entries[i].RawLabel != other.Entries[i].RawLabel {
			return false
		}
	}
	return true
}

func filterTrayEntries(pane nativeframe.PaneView) []nativeui.MenuEntry {
	if len(pane.NotificationAreaMenu) == 0 {
		return nil
	}
	_, declared := declaredActions(pane)
	seen := make(map[string]bool, len(pane.NotificationAreaMenu))
	var out []nativeui.MenuEntry
	for _, entry := range pane.NotificationAreaMenu {
		if len(out) >= maxTrayMenuEntries {
			break
		}
		if entry.ActionID == "" || !validMenuText(entry.Label) || seen[entry.ActionID] {
			continue
		}
		if _, exists := declared[entry.ActionID]; !exists {
			continue
		}
		seen[entry.ActionID] = true
		out = append(out, entry)
	}
	return out
}

// projectTrayMenu projects the primary window's active pane NotificationAreaMenu
// into a DBusMenu snapshot. Each structural change allocates fresh monotonic
// item IDs so stale menu clicks cannot invoke an action on a newer screen.
func projectTrayMenu(frame nativeframe.Frame, state menuState, prev trayMenuSnapshot, nextID *int32) (trayMenuSnapshot, bool) {
	enabled := state.allowed()
	pane, ok := activeMenuPane(frame)
	if !ok {
		next := trayMenuSnapshot{Revision: prev.Revision, Enabled: enabled}
		changed := len(prev.Entries) != 0 || prev.PaneKey != "" || prev.PaneLevel != 0 || prev.Enabled != enabled
		if changed {
			next.Revision++
		}
		return next, changed
	}
	raw := filterTrayEntries(pane)
	next := trayMenuSnapshot{
		Revision:   prev.Revision,
		PaneKey:    pane.Key,
		PaneLevel:  pane.Level,
		RawEntries: raw,
		Enabled:    enabled,
	}
	if len(raw) > 0 {
		next.Entries = make([]trayMenuEntry, len(raw))
		for i, entry := range raw {
			next.Entries[i] = trayMenuEntry{
				ActionID: entry.ActionID,
				Label:    escapeGTKMenuLabel(entry.Label),
				RawLabel: entry.Label,
			}
		}
	}
	if prev.sameStructure(next) {
		for i := range next.Entries {
			next.Entries[i].ID = prev.Entries[i].ID
		}
		if prev.Enabled == next.Enabled {
			return prev, false
		}
		next.Revision++
		return next, true
	}
	if *nextID < trayItemFirstAction {
		*nextID = trayItemFirstAction
	}
	for i := range next.Entries {
		if *nextID < trayItemFirstAction || *nextID > 1<<30 {
			*nextID = trayItemFirstAction
		}
		next.Entries[i].ID = *nextID
		*nextID++
	}
	next.Revision++
	return next, true
}

// resolveTrayAction re-validates a clicked DBusMenu action item against the
// current primary-window frame and modal/busy ownership state on the GTK thread.
func resolveTrayAction(snapshot trayMenuSnapshot, frame nativeframe.Frame, itemID int32, state menuState) (level int, actionID string, ok bool) {
	if itemID < trayItemFirstAction || !snapshot.Enabled || !state.canDispatch() {
		return 0, "", false
	}
	pane, hasPane := activeMenuPane(frame)
	if !hasPane || pane.Key != snapshot.PaneKey || pane.Level != snapshot.PaneLevel {
		return 0, "", false
	}
	currentRaw := filterTrayEntries(pane)
	if !slices.Equal(currentRaw, snapshot.RawEntries) {
		return 0, "", false
	}
	_, declared := declaredActions(pane)
	for _, entry := range snapshot.Entries {
		if entry.ID == itemID {
			if _, exists := declared[entry.ActionID]; !exists {
				return 0, "", false
			}
			return pane.Level, entry.ActionID, true
		}
	}
	return 0, "", false
}
