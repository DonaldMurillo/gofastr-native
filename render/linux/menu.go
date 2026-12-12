package linux

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// GDK 4 modifier mask constants (GdkModifierType) and X11/GDK keyvals.
const (
	gdkShiftMask   uint32 = 1 << 0
	gdkLockMask    uint32 = 1 << 1
	gdkControlMask uint32 = 1 << 2
	gdkAltMask     uint32 = 1 << 3
	gdkSuperMask   uint32 = 1 << 26
	gdkHyperMask   uint32 = 1 << 27
	gdkMetaMask    uint32 = 1 << 28

	// gdkDefaultModMask matches gtk_accelerator_get_default_mod_mask():
	// significant shortcut modifiers, excluding Lock (CapsLock), Mod2
	// (NumLock), and pointer button masks.
	gdkDefaultModMask = gdkShiftMask | gdkControlMask | gdkAltMask | gdkSuperMask | gdkHyperMask | gdkMetaMask

	gdkKeyBackSpace uint32 = 0xff08
	gdkKeyTab       uint32 = 0xff09
	gdkKeyReturn    uint32 = 0xff0d
	gdkKeyEscape    uint32 = 0xff1b
	gdkKeySpace     uint32 = 0x0020
	gdkKeyHome      uint32 = 0xff50
	gdkKeyLeft      uint32 = 0xff51
	gdkKeyUp        uint32 = 0xff52
	gdkKeyRight     uint32 = 0xff53
	gdkKeyDown      uint32 = 0xff54
	gdkKeyPageUp    uint32 = 0xff55
	gdkKeyPageDown  uint32 = 0xff56
	gdkKeyEnd       uint32 = 0xff57
	gdkKeyInsert    uint32 = 0xff63
	gdkKeyF1        uint32 = 0xffbe
	gdkKeyF12       uint32 = 0xffc9
	gdkKeyDelete    uint32 = 0xffff
)

// menuState captures the window ownership flags that gate both the
// application menu bar and keyboard shortcut dispatch.
type menuState struct {
	HasController bool
	Closing       bool
	Busy          bool
	Sheet         bool
	Present       bool
	Dialog        bool
	Reconciling   bool
}

// allowed reports whether the main window's application menu may be active.
func (s menuState) allowed() bool {
	return s.HasController && !s.Closing && !s.Busy && !s.Sheet && !s.Present && !s.Dialog
}

// canDispatch reports whether the main window's application menu can invoke
// a screen action right now.
func (s menuState) canDispatch() bool {
	return s.allowed() && !s.Reconciling
}

// appMenu is the main window's projected application menu bar. Key and
// Level identify the pane that owns the menu so stale activations after a
// navigation change are refused.
type appMenu struct {
	Key     string
	Level   int
	Groups  []menuGroup
	Enabled bool
}

// menuGroup is one top-level menu in the application menu bar.
type menuGroup struct {
	Label   string
	Entries []menuEntry
}

// menuEntry is one projected item in a menu group.
type menuEntry struct {
	ActionID string
	Label    string
	Shortcut string // normalized chord, e.g. "Ctrl+S"
	Accel    string // GTK 4 accelerator string, e.g. "<Control>s"
	Disabled bool
}

// visible reports whether the menu bar has any groups to show.
func (m appMenu) visible() bool {
	return len(m.Groups) > 0
}

// sameStructure reports whether m and other have the same owning pane and
// menu model structure, ignoring global enable/disable transitions so
// busy or modal gating updates sensitivity without rebuilding widgets.
func (m appMenu) sameStructure(other appMenu) bool {
	if m.Key != other.Key || m.Level != other.Level || len(m.Groups) != len(other.Groups) {
		return false
	}
	for i := range m.Groups {
		a, b := m.Groups[i], other.Groups[i]
		if a.Label != b.Label || len(a.Entries) != len(b.Entries) {
			return false
		}
		for j := range a.Entries {
			ae, be := a.Entries[j], b.Entries[j]
			if ae.ActionID != be.ActionID || ae.Label != be.Label || ae.Shortcut != be.Shortcut || ae.Accel != be.Accel {
				return false
			}
			// Per-entry disabled state while the menu is globally enabled
			// changes the GMenu item's action binding.
			if (m.Enabled && ae.Disabled) != (other.Enabled && be.Disabled) {
				return false
			}
		}
	}
	return true
}

// escapeGTKMenuLabel escapes underscores so GTK GMenu items display literal
// underscores instead of treating them as mnemonic underlines.
func escapeGTKMenuLabel(label string) string {
	return strings.ReplaceAll(label, "_", "__")
}

// validMenuText reports whether label is valid non-blank plain text with no
// control characters, matching nativeui's menu label rules.
func validMenuText(label string) bool {
	return utf8.ValidString(label) && strings.TrimSpace(label) != "" &&
		strings.IndexFunc(label, unicode.IsControl) < 0
}

// activeMenuPane returns the top pane in frame (the detail pane when a
// split view is open, or the single content pane), or false when empty.
func activeMenuPane(frame nativeframe.Frame) (nativeframe.PaneView, bool) {
	if len(frame.Panes) == 0 {
		return nativeframe.PaneView{}, false
	}
	return frame.Panes[len(frame.Panes)-1], true
}

// declaredActions returns every action declared on pane, in display order,
// together with a lookup map by action ID.
func declaredActions(pane nativeframe.PaneView) ([]nativeframe.ActionView, map[string]nativeframe.ActionView) {
	ordered := make([]nativeframe.ActionView, 0, len(pane.Commands)+len(pane.More)+1)
	byID := make(map[string]nativeframe.ActionView, len(pane.Commands)+len(pane.More)+1)
	add := func(a nativeframe.ActionView) {
		if a.ID == "" {
			return
		}
		if _, exists := byID[a.ID]; exists {
			return
		}
		byID[a.ID] = a
		ordered = append(ordered, a)
	}
	for _, a := range pane.Commands {
		add(a)
	}
	if pane.Primary != nil {
		add(*pane.Primary)
	}
	for _, a := range pane.More {
		add(a)
	}
	return ordered, byID
}

// projectAppMenu projects the active pane's Screen.AppMenu into the GTK 4
// menu bar model, preserving declared group and entry order, skipping
// invalid or undeclared actions, attaching GTK accelerator hints from
// declared Action.Shortcut chords, and honoring busy/modal gating.
func projectAppMenu(frame nativeframe.Frame, state menuState) appMenu {
	pane, ok := activeMenuPane(frame)
	if !ok || len(pane.AppMenu) == 0 {
		return appMenu{}
	}
	_, declared := declaredActions(pane)
	enabled := state.allowed()
	seenGroups := make(map[string]bool, len(pane.AppMenu))
	seenActions := make(map[string]bool)
	var groups []menuGroup
	for _, group := range pane.AppMenu {
		trimmed := strings.TrimSpace(group.Label)
		if !validMenuText(group.Label) || seenGroups[trimmed] {
			continue
		}
		var entries []menuEntry
		for _, entry := range group.Entries {
			if !validMenuText(entry.Label) || entry.ActionID == "" || seenActions[entry.ActionID] {
				continue
			}
			act, exists := declared[entry.ActionID]
			if !exists {
				continue
			}
			seenActions[entry.ActionID] = true
			projected := menuEntry{
				ActionID: entry.ActionID,
				Label:    entry.Label,
				Disabled: !enabled,
			}
			if parsed, ok := parseShortcut(act.Shortcut); ok {
				projected.Shortcut = parsed.Canonical
				projected.Accel = parsed.Accel
			}
			entries = append(entries, projected)
		}
		if len(entries) == 0 {
			continue
		}
		seenGroups[trimmed] = true
		groups = append(groups, menuGroup{Label: group.Label, Entries: entries})
	}
	if len(groups) == 0 {
		return appMenu{}
	}
	return appMenu{
		Key:     pane.Key,
		Level:   pane.Level,
		Groups:  groups,
		Enabled: enabled,
	}
}

// resolveAction verifies that activating actionID on m is permitted for
// frame and state, returning the target pane level and action ID.
func (m appMenu) resolveAction(frame nativeframe.Frame, actionID string, state menuState) (level int, id string, ok bool) {
	if actionID == "" || !m.visible() || !m.Enabled || !state.canDispatch() {
		return 0, "", false
	}
	pane, hasPane := activeMenuPane(frame)
	if !hasPane || pane.Key != m.Key || pane.Level != m.Level {
		return 0, "", false
	}
	_, declared := declaredActions(pane)
	if _, exists := declared[actionID]; !exists {
		return 0, "", false
	}
	for _, group := range m.Groups {
		for _, entry := range group.Entries {
			if entry.ActionID == actionID {
				if entry.Disabled {
					return 0, "", false
				}
				return pane.Level, actionID, true
			}
		}
	}
	return 0, "", false
}

// parsedShortcut is a normalized keyboard shortcut together with its GTK 4
// accelerator string and GDK key-event matching fields.
type parsedShortcut struct {
	Canonical string // e.g. "Ctrl+S", "Ctrl+Shift+P", "Alt+Left", "F5"
	Accel     string // e.g. "<Control>s", "<Control><Shift>p", "<Alt>Left", "F5"
	Keyval    uint32
	Modifiers uint32
	Letter    byte // uppercase 'A'..'Z' for letter chords, 0 otherwise
	Shift     bool
}

// parseShortcut parses and normalizes a shortcut chord into a GTK 4
// accelerator string and GDK key-event matcher. Malformed and reserved
// editing/system chords are rejected.
func parseShortcut(chord string) (parsedShortcut, bool) {
	if chord == "" || strings.ContainsAny(chord, " \t\r\n") {
		return parsedShortcut{}, false
	}
	parts := strings.Split(chord, "+")
	if len(parts) == 0 {
		return parsedShortcut{}, false
	}
	var mods uint32
	for _, mod := range parts[:len(parts)-1] {
		if mod == "" {
			return parsedShortcut{}, false
		}
		var bit uint32
		switch strings.ToLower(mod) {
		case "ctrl", "control":
			bit = gdkControlMask
		case "shift":
			bit = gdkShiftMask
		case "alt":
			bit = gdkAltMask
		default:
			return parsedShortcut{}, false
		}
		if mods&bit != 0 {
			return parsedShortcut{}, false
		}
		mods |= bit
	}
	// Reject Ctrl+Alt combinations: AltGr on European layouts and VT
	// switching on Linux (Ctrl+Alt+F1..F12).
	if mods&gdkControlMask != 0 && mods&gdkAltMask != 0 {
		return parsedShortcut{}, false
	}

	rawKey := parts[len(parts)-1]
	if rawKey == "" {
		return parsedShortcut{}, false
	}

	var canonicalKey, accelKey string
	var keyval uint32
	var letter byte

	if len(rawKey) == 1 && ((rawKey[0] >= 'A' && rawKey[0] <= 'Z') || (rawKey[0] >= 'a' && rawKey[0] <= 'z')) {
		// Letter chords require Ctrl or Alt (reject bare letters and Shift+letter).
		if mods&(gdkControlMask|gdkAltMask) == 0 {
			return parsedShortcut{}, false
		}
		upper := rawKey[0]
		if upper >= 'a' && upper <= 'z' {
			upper -= 'a' - 'A'
		}
		if mods&gdkControlMask != 0 && isReservedCtrlLetter(upper) {
			return parsedShortcut{}, false
		}
		letter = upper
		canonicalKey = string(upper)
		accelKey = string(upper + ('a' - 'A'))
		keyval = uint32(upper + ('a' - 'A'))
	} else if fnum, ok := parseFunctionKey(rawKey); ok {
		canonicalKey = "F" + strconv.Itoa(fnum)
		accelKey = canonicalKey
		keyval = gdkKeyF1 + uint32(fnum-1)
	} else if name, kv, ok := parseNamedNavKey(rawKey); ok {
		// Navigation keys require Alt (e.g. Alt+Left) and refuse Ctrl or bare keys.
		if mods&gdkAltMask == 0 || mods&gdkControlMask != 0 {
			return parsedShortcut{}, false
		}
		canonicalKey = name
		accelKey = name
		keyval = kv
	} else {
		return parsedShortcut{}, false
	}

	var canonicalParts []string
	var accel strings.Builder
	if mods&gdkControlMask != 0 {
		canonicalParts = append(canonicalParts, "Ctrl")
		accel.WriteString("<Control>")
	}
	if mods&gdkAltMask != 0 {
		canonicalParts = append(canonicalParts, "Alt")
		accel.WriteString("<Alt>")
	}
	if mods&gdkShiftMask != 0 {
		canonicalParts = append(canonicalParts, "Shift")
		accel.WriteString("<Shift>")
	}
	canonicalParts = append(canonicalParts, canonicalKey)
	accel.WriteString(accelKey)

	return parsedShortcut{
		Canonical: strings.Join(canonicalParts, "+"),
		Accel:     accel.String(),
		Keyval:    keyval,
		Modifiers: mods,
		Letter:    letter,
		Shift:     mods&gdkShiftMask != 0,
	}, true
}

// isReservedCtrlLetter reports whether Ctrl+<letter> (or Ctrl+Shift+<letter>)
// is reserved for editing and control input, matching nativeui/shortcut.go.
func isReservedCtrlLetter(upper byte) bool {
	return strings.IndexByte("ACHIJMVXYZ", upper) >= 0
}

func parseFunctionKey(token string) (int, bool) {
	if len(token) < 2 || len(token) > 3 || (token[0] != 'F' && token[0] != 'f') {
		return 0, false
	}
	if len(token) == 3 && token[1] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(token[1:])
	if err != nil || n < 1 || n > 12 {
		return 0, false
	}
	return n, true
}

func parseNamedNavKey(token string) (name string, keyval uint32, ok bool) {
	switch strings.ToLower(token) {
	case "left":
		return "Left", gdkKeyLeft, true
	case "right":
		return "Right", gdkKeyRight, true
	case "up":
		return "Up", gdkKeyUp, true
	case "down":
		return "Down", gdkKeyDown, true
	case "home":
		return "Home", gdkKeyHome, true
	case "end":
		return "End", gdkKeyEnd, true
	case "pageup", "page_up":
		return "Page_Up", gdkKeyPageUp, true
	case "pagedown", "page_down":
		return "Page_Down", gdkKeyPageDown, true
	}
	return "", 0, false
}

// normalizeKeyval folds uppercase ASCII letter keyvals ('A'..'Z') to
// lowercase ('a'..'z') so Shift and CapsLock match consistently.
func normalizeKeyval(keyval uint32) uint32 {
	if keyval >= 'A' && keyval <= 'Z' {
		return keyval + ('a' - 'A')
	}
	return keyval
}

// normalizeModifiers masks state down to significant shortcut modifiers,
// ignoring CapsLock, NumLock, and pointer button state.
func normalizeModifiers(state uint32) uint32 {
	return state & gdkDefaultModMask
}

// matchesKeyEvent reports whether a GDK key press matches s.
func (s parsedShortcut) matchesKeyEvent(keyval, state uint32) bool {
	if s.Keyval == 0 {
		return false
	}
	return normalizeKeyval(keyval) == s.Keyval && normalizeModifiers(state) == s.Modifiers
}

// isTextEditingChord reports whether a key event is a standard text-editing
// shortcut that must remain with a focused editable text entry or view.
func isTextEditingChord(keyval, state uint32) bool {
	mods := normalizeModifiers(state)
	kv := normalizeKeyval(keyval)

	// Ctrl+<editing letter> (with or without Shift), e.g. Ctrl+C/V/X/A/Z/Y.
	if mods == gdkControlMask || mods == gdkControlMask|gdkShiftMask {
		if kv >= 'a' && kv <= 'z' {
			upper := byte(kv - ('a' - 'A'))
			if isReservedCtrlLetter(upper) {
				return true
			}
		}
		switch kv {
		case gdkKeyBackSpace, gdkKeyDelete, gdkKeyLeft, gdkKeyRight, gdkKeyUp, gdkKeyDown, gdkKeyHome, gdkKeyEnd, gdkKeyInsert:
			return true
		}
	}
	// Legacy X11/GTK clipboard chords: Shift+Insert (paste), Shift+Delete (cut).
	if mods == gdkShiftMask && (kv == gdkKeyInsert || kv == gdkKeyDelete) {
		return true
	}
	return false
}

// paneShortcut binds one parsed shortcut to a pane's action ID.
type paneShortcut struct {
	ActionID string
	Shortcut parsedShortcut
	Disabled bool
}

// paneShortcuts returns the valid, unique shortcut bindings declared on pane.
func paneShortcuts(pane nativeframe.PaneView) []paneShortcut {
	actions, _ := declaredActions(pane)
	seen := make(map[string]bool)
	var out []paneShortcut
	for _, act := range actions {
		if act.Shortcut == "" {
			continue
		}
		parsed, ok := parseShortcut(act.Shortcut)
		if !ok || seen[parsed.Canonical] {
			continue
		}
		seen[parsed.Canonical] = true
		out = append(out, paneShortcut{ActionID: act.ID, Shortcut: parsed})
	}
	return out
}

// keyEvent represents one GDK key-pressed event.
type keyEvent struct {
	Keyval  uint32
	Keycode uint32
	State   uint32
}

// focusKind describes which part of the GTK window hierarchy currently holds
// keyboard focus.
type focusKind int

const (
	focusNone focusKind = iota
	focusWindow
	focusSidebar
	focusMenuBar
	focusPane
	focusEditable
	focusSheet
	focusSheetEditable
)

// focusContext captures focus ownership and active input/popup precedence
// at the moment a key event arrives.
type focusContext struct {
	Kind      focusKind
	PaneIndex int
	IMPreedit bool
	PopupOpen bool
}

// resolveShortcut enforces busy/modal/focus/text-editing guards and resolves
// event to the owning pane and action ID, or returns ok=false.
func resolveShortcut(frame nativeframe.Frame, event keyEvent, focus focusContext, state menuState) (pane nativeframe.PaneView, actionID string, ok bool) {
	if !state.HasController || state.Closing || state.Busy || state.Present || state.Dialog || state.Reconciling {
		return nativeframe.PaneView{}, "", false
	}
	if focus.IMPreedit || focus.PopupOpen || focus.Kind == focusMenuBar || focus.Kind == focusSidebar {
		return nativeframe.PaneView{}, "", false
	}

	var editable bool
	if frame.Sheet != nil || state.Sheet {
		if frame.Sheet == nil || (focus.Kind != focusSheet && focus.Kind != focusSheetEditable) {
			return nativeframe.PaneView{}, "", false
		}
		pane = frame.Sheet.Pane
		editable = focus.Kind == focusSheetEditable
	} else {
		if focus.Kind == focusSheet || focus.Kind == focusSheetEditable || len(frame.Panes) == 0 {
			return nativeframe.PaneView{}, "", false
		}
		if len(frame.Panes) == 1 {
			if focus.Kind == focusPane || focus.Kind == focusEditable {
				if focus.PaneIndex != 0 {
					return nativeframe.PaneView{}, "", false
				}
				editable = focus.Kind == focusEditable
			}
			pane = frame.Panes[0]
		} else {
			// Split view: focus must be inside the pane that owns the action.
			if (focus.Kind != focusPane && focus.Kind != focusEditable) || focus.PaneIndex < 0 || focus.PaneIndex >= len(frame.Panes) {
				return nativeframe.PaneView{}, "", false
			}
			pane = frame.Panes[focus.PaneIndex]
			editable = focus.Kind == focusEditable
		}
	}

	if editable && isTextEditingChord(event.Keyval, event.State) {
		return nativeframe.PaneView{}, "", false
	}

	for _, binding := range paneShortcuts(pane) {
		if !binding.Disabled && binding.Shortcut.matchesKeyEvent(event.Keyval, event.State) {
			return pane, binding.ActionID, true
		}
	}
	return nativeframe.PaneView{}, "", false
}

// dispatchShortcut resolves event for the focused pane and dispatches the
// matching action through controller, honoring nativeframe.Controller's own
// active-screen and pending-command guards.
func dispatchShortcut(controller *nativeframe.Controller, frame nativeframe.Frame, event keyEvent, focus focusContext, state menuState) bool {
	if controller == nil {
		return false
	}
	pane, id, ok := resolveShortcut(frame, event, focus, state)
	if !ok {
		return false
	}
	mods := normalizeModifiers(event.State)
	kv := normalizeKeyval(event.Keyval)
	if kv >= 'a' && kv <= 'z' && (mods == gdkControlMask || mods == gdkControlMask|gdkShiftMask) {
		letter := byte(kv - ('a' - 'A'))
		shift := mods&gdkShiftMask != 0
		if controller.ShortcutAction(pane, letter, shift) != id {
			return false
		}
	} else if controller.Busy() {
		return false
	}
	controller.Action(pane.Level, id)
	return true
}

// dispatchAppMenu verifies that actionID is active on m for frame and state
// and invokes it through controller.
func dispatchAppMenu(controller *nativeframe.Controller, m appMenu, frame nativeframe.Frame, actionID string, state menuState) bool {
	if controller == nil {
		return false
	}
	level, id, ok := m.resolveAction(frame, actionID, state)
	if !ok {
		return false
	}
	controller.Action(level, id)
	return true
}

// isEditableFieldKind reports whether a form field kind uses a text-editing
// widget where standard text-editing chords must stay with the control.
func isEditableFieldKind(kind string) bool {
	switch kind {
	case "text", "multiline", "number", nativeui.FieldSecureText:
		return true
	}
	return false
}
