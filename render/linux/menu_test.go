package linux

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func menuFixture(t *testing.T, run nativeframe.Runner) (*nativeframe.Controller, *recorder, *framefixture.Fixture) {
	t.Helper()
	f := framefixture.New(t)
	f.AppMenu = func(s nativeui.Screen) []nativeui.MenuGroup {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuGroup{
				{Label: "File_Menu", Entries: []nativeui.MenuEntry{
					{ActionID: "new", Label: "New note"},
					{ActionID: "share", Label: "Share_list"},
				}},
				{Label: "Help", Entries: []nativeui.MenuEntry{
					{ActionID: "about", Label: "About"},
				}},
			}
		case "Note":
			return []nativeui.MenuGroup{
				{Label: "File", Entries: []nativeui.MenuEntry{
					{ActionID: "copy", Label: "Copy note"},
					{ActionID: "save", Label: "Save note"},
				}},
			}
		case "Rows":
			return []nativeui.MenuGroup{
				{Label: "Rows", Entries: []nativeui.MenuEntry{
					{ActionID: "count", Label: "Count"},
					{ActionID: "sheet", Label: "Open sheet"},
				}},
			}
		}
		return nil
	}
	r := &recorder{}
	app := nativeframe.App{Name: "Fixture", ID: "dev.gofastr.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	if run == nil {
		run = func(work func() func()) { work()() }
	}
	c := nativeframe.NewController(renderer, app, r, run)
	c.Start(t.TempDir())
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("start: alerts %v", r.alerts)
	}
	return c, r, f
}

func TestAppMenuWireJSONKeys(t *testing.T) {
	screen := nativeui.Screen{
		Route: "/notes/1",
		Title: "Note",
		Actions: []nativeui.Action{
			{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"},
		},
		AppMenu: []nativeui.MenuGroup{
			{Label: "File", Entries: []nativeui.MenuEntry{
				{ActionID: "save", Label: "Save note"},
			}},
		},
	}
	raw, err := json.Marshal(screen)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	groups, ok := decoded["appMenu"].([]any)
	if !ok || len(groups) != 1 {
		t.Fatalf("missing or malformed appMenu wire key: %s", raw)
	}
	group, ok := groups[0].(map[string]any)
	if !ok || group["label"] != "File" {
		t.Fatalf("missing group label wire key: %s", raw)
	}
	entries, ok := group["entries"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("missing group entries wire key: %s", raw)
	}
	entry, ok := entries[0].(map[string]any)
	if !ok || entry["actionId"] != "save" || entry["label"] != "Save note" {
		t.Fatalf("missing actionId or label wire key: %s", raw)
	}
	actions, ok := decoded["actions"].([]any)
	if !ok || len(actions) != 1 {
		t.Fatalf("missing actions wire key: %s", raw)
	}
	act, ok := actions[0].(map[string]any)
	if !ok || act["shortcut"] != "Ctrl+S" {
		t.Fatalf("missing shortcut wire key: %s", raw)
	}
}

func TestProjectAppMenuOrderShortcutsAndFiltering(t *testing.T) {
	c, _, _ := menuFixture(t, nil)
	v := mapFrame(c.Frame(false))
	m := v.AppMenu
	if !m.visible() || !m.Enabled || m.Level != 0 || len(m.Groups) != 2 {
		t.Fatalf("root app menu: %+v", m)
	}
	if m.Groups[0].Label != "File_Menu" || escapeGTKMenuLabel(m.Groups[0].Label) != "File__Menu" {
		t.Errorf("group 0 label: %q", m.Groups[0].Label)
	}
	wantGroup0 := []menuEntry{
		{ActionID: "new", Label: "New note", Shortcut: "Ctrl+N", Accel: "<Control>n"},
		{ActionID: "share", Label: "Share_list", Shortcut: "Ctrl+S", Accel: "<Control>s"},
	}
	if !slices.Equal(m.Groups[0].Entries, wantGroup0) {
		t.Errorf("group 0 entries:\n got %+v\nwant %+v", m.Groups[0].Entries, wantGroup0)
	}
	if escapeGTKMenuLabel(m.Groups[0].Entries[1].Label) != "Share__list" {
		t.Errorf("escaped entry label = %q", escapeGTKMenuLabel(m.Groups[0].Entries[1].Label))
	}
	wantGroup1 := []menuEntry{{ActionID: "about", Label: "About"}}
	if m.Groups[1].Label != "Help" || !slices.Equal(m.Groups[1].Entries, wantGroup1) {
		t.Errorf("group 1: %+v", m.Groups[1])
	}

	// Opening a tab without AppMenu hides the menu bar.
	c.OpenTab(1)
	if hidden := mapFrame(c.Frame(false)).AppMenu; hidden.visible() || len(hidden.Groups) != 0 {
		t.Fatalf("settings tab should hide menu bar: %+v", hidden)
	}

	// Hand-built frame filtering: skips undeclared, invalid, blank, control,
	// and duplicate entries/groups while keeping valid declared items in order.
	synthetic := nativeframe.Frame{
		Panes: []nativeframe.PaneView{
			{Key: "list", Level: 0, Commands: []nativeframe.ActionView{{ID: "new", Label: "New"}}},
			{
				Key:   "detail",
				Level: 1,
				Primary: &nativeframe.ActionView{
					ID: "save", Label: "Save", Primary: true, Shortcut: "Ctrl+S",
				},
				More: []nativeframe.ActionView{
					{ID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E"},
					{ID: "badchord", Label: "Bad", Shortcut: "Ctrl+C"},
				},
				AppMenu: []nativeui.MenuGroup{
					{Label: "   ", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Blank group"}}},
					{Label: "File\n", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Control group"}}},
					{Label: "File", Entries: []nativeui.MenuEntry{
						{ActionID: "undeclared", Label: "Ghost"},
						{ActionID: "save", Label: "Save\tCtrl+S"},
						{ActionID: "save", Label: "Save"},
						{ActionID: "save", Label: "Duplicate save"},
						{ActionID: "export", Label: "Export"},
						{ActionID: "badchord", Label: "Bad"},
					}},
					{Label: " File ", Entries: []nativeui.MenuEntry{{ActionID: "export", Label: "Dup group"}}},
					{Label: "Empty", Entries: []nativeui.MenuEntry{{ActionID: "missing", Label: "Missing"}}},
				},
			},
		},
	}
	projected := projectAppMenu(synthetic, menuState{HasController: true})
	if projected.Key != "detail" || projected.Level != 1 || len(projected.Groups) != 1 || projected.Groups[0].Label != "File" {
		t.Fatalf("projected detail menu: %+v", projected)
	}
	wantEntries := []menuEntry{
		{ActionID: "save", Label: "Save", Shortcut: "Ctrl+S", Accel: "<Control>s"},
		{ActionID: "export", Label: "Export", Shortcut: "Ctrl+Shift+E", Accel: "<Control><Shift>e"},
		{ActionID: "badchord", Label: "Bad"}, // reserved chord omitted from accel hint
	}
	if !slices.Equal(projected.Groups[0].Entries, wantEntries) {
		t.Errorf("filtered entries:\n got %+v\nwant %+v", projected.Groups[0].Entries, wantEntries)
	}

	// Busy / modal gating marks entries disabled without changing structure.
	gated := projectAppMenu(synthetic, menuState{HasController: true, Busy: true})
	if gated.Enabled || !gated.Groups[0].Entries[0].Disabled || !projected.sameStructure(gated) {
		t.Fatalf("busy menu should stay structurally identical while disabled: %+v", gated)
	}
	// Per-entry disabled while globally enabled changes structure.
	perEntry := projected
	perEntry.Groups = []menuGroup{{Label: "File", Entries: slices.Clone(projected.Groups[0].Entries)}}
	perEntry.Groups[0].Entries[0].Disabled = true
	if projected.sameStructure(perEntry) {
		t.Error("per-entry disabled change should invalidate menu structure")
	}
}

func TestParseShortcutAndKeyEventMatching(t *testing.T) {
	valid := []struct {
		input     string
		canonical string
		accel     string
		keyval    uint32
		state     uint32
		mismatch  []keyEvent
	}{
		{
			input: "Ctrl+S", canonical: "Ctrl+S", accel: "<Control>s",
			keyval: 's', state: gdkControlMask,
			mismatch: []keyEvent{
				{Keyval: 's', State: 0},
				{Keyval: 's', State: gdkControlMask | gdkShiftMask},
				{Keyval: 's', State: gdkControlMask | gdkAltMask},
				{Keyval: 'n', State: gdkControlMask},
			},
		},
		{
			input: "ctrl+s", canonical: "Ctrl+S", accel: "<Control>s",
			keyval: 'S', state: gdkControlMask | gdkLockMask, // CapsLock ignored
		},
		{
			input: "Ctrl+Shift+P", canonical: "Ctrl+Shift+P", accel: "<Control><Shift>p",
			keyval: 'P', state: gdkControlMask | gdkShiftMask | (1 << 4), // NumLock ignored
			mismatch: []keyEvent{
				{Keyval: 'p', State: gdkControlMask},
				{Keyval: 'p', State: gdkShiftMask},
			},
		},
		{
			input: "control+shift+n", canonical: "Ctrl+Shift+N", accel: "<Control><Shift>n",
			keyval: 'N', state: gdkControlMask | gdkShiftMask,
		},
		{
			input: "Alt+Left", canonical: "Alt+Left", accel: "<Alt>Left",
			keyval: gdkKeyLeft, state: gdkAltMask,
			mismatch: []keyEvent{
				{Keyval: gdkKeyLeft, State: 0},
				{Keyval: gdkKeyRight, State: gdkAltMask},
			},
		},
		{
			input: "alt+pageup", canonical: "Alt+Page_Up", accel: "<Alt>Page_Up",
			keyval: gdkKeyPageUp, state: gdkAltMask,
		},
		{
			input: "F1", canonical: "F1", accel: "F1",
			keyval: gdkKeyF1, state: 0,
			mismatch: []keyEvent{{Keyval: gdkKeyF1, State: gdkControlMask}},
		},
		{
			input: "f12", canonical: "F12", accel: "F12",
			keyval: gdkKeyF12, state: 0,
		},
		{
			input: "Ctrl+F5", canonical: "Ctrl+F5", accel: "<Control>F5",
			keyval: gdkKeyF1 + 4, state: gdkControlMask,
		},
		{
			input: "Shift+F10", canonical: "Shift+F10", accel: "<Shift>F10",
			keyval: gdkKeyF1 + 9, state: gdkShiftMask,
		},
	}
	for _, tc := range valid {
		parsed, ok := parseShortcut(tc.input)
		if !ok {
			t.Fatalf("parseShortcut(%q) failed", tc.input)
		}
		if parsed.Canonical != tc.canonical || parsed.Accel != tc.accel {
			t.Errorf("parseShortcut(%q) = (%q, %q), want (%q, %q)", tc.input, parsed.Canonical, parsed.Accel, tc.canonical, tc.accel)
		}
		if !parsed.matchesKeyEvent(tc.keyval, tc.state) {
			t.Errorf("parseShortcut(%q) did not match keyval=%#x state=%#x", tc.input, tc.keyval, tc.state)
		}
		for _, bad := range tc.mismatch {
			if parsed.matchesKeyEvent(bad.Keyval, bad.State) {
				t.Errorf("parseShortcut(%q) unexpectedly matched %+v", tc.input, bad)
			}
		}
	}

	rejected := []string{
		"", " ", "S", "Shift+S", "Ctrl+", "+S", "Ctrl++S", "Ctrl+ S", "Ctrl+N Ctrl+P",
		"Ctrl+Ctrl+S", "Ctrl+Alt+S", "Ctrl+Alt+F1", "Win+S", "Super+S", "Meta+S",
		"Ctrl+Tab", "Alt+Tab", "Left", "Ctrl+Left", "Return", "Escape", "F0", "F01", "F13",
		// Reserved keyboard editing & control chords
		"Ctrl+A", "Ctrl+C", "Ctrl+H", "Ctrl+I", "Ctrl+J", "Ctrl+M", "Ctrl+V", "Ctrl+X", "Ctrl+Y", "Ctrl+Z",
		"Ctrl+Shift+A", "Ctrl+Shift+C", "Ctrl+Shift+V", "Ctrl+Shift+X", "Ctrl+Shift+Z",
		"ctrl+c", "ctrl+v", "ctrl+z",
	}
	for _, chord := range rejected {
		if parsed, ok := parseShortcut(chord); ok {
			t.Errorf("parseShortcut(%q) unexpectedly accepted: %+v", chord, parsed)
		}
	}
}

func TestTextEditingChordsArePreservedInEditableFocus(t *testing.T) {
	editing := []keyEvent{
		{Keyval: 'c', State: gdkControlMask},
		{Keyval: 'v', State: gdkControlMask},
		{Keyval: 'x', State: gdkControlMask},
		{Keyval: 'a', State: gdkControlMask},
		{Keyval: 'z', State: gdkControlMask},
		{Keyval: 'y', State: gdkControlMask},
		{Keyval: 'Z', State: gdkControlMask | gdkShiftMask},
		{Keyval: 'h', State: gdkControlMask},
		{Keyval: 'i', State: gdkControlMask},
		{Keyval: 'j', State: gdkControlMask},
		{Keyval: 'm', State: gdkControlMask},
		{Keyval: gdkKeyBackSpace, State: gdkControlMask},
		{Keyval: gdkKeyDelete, State: gdkControlMask},
		{Keyval: gdkKeyLeft, State: gdkControlMask},
		{Keyval: gdkKeyInsert, State: gdkShiftMask},
		{Keyval: gdkKeyDelete, State: gdkShiftMask},
	}
	for _, ev := range editing {
		if !isTextEditingChord(ev.Keyval, ev.State) {
			t.Errorf("isTextEditingChord(%+v) = false, want true", ev)
		}
	}
	// Non-editing screen action shortcuts remain allowed in editable widgets.
	for _, ev := range []keyEvent{
		{Keyval: 's', State: gdkControlMask},
		{Keyval: 'S', State: gdkControlMask | gdkShiftMask},
		{Keyval: 'n', State: gdkControlMask},
		{Keyval: gdkKeyF1 + 4, State: 0},
	} {
		if isTextEditingChord(ev.Keyval, ev.State) {
			t.Errorf("isTextEditingChord(%+v) = true, want false", ev)
		}
	}
}

func TestAppMenuDispatchGuardsAndEndToEndSave(t *testing.T) {
	var held func() func()
	hold := false
	c, _, f := menuFixture(t, func(work func() func()) {
		if hold {
			held = work
		} else {
			work()()
		}
	})

	ready := menuState{HasController: true}
	frame := c.Frame(false)
	rootMenu := projectAppMenu(frame, ready)

	// Guard checks on menu activation.
	for _, tc := range []struct {
		name     string
		actionID string
		mutate   func(m *appMenu, st *menuState)
	}{
		{name: "empty action", actionID: ""},
		{name: "undeclared action", actionID: "ghost"},
		{name: "no controller", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.HasController = false }},
		{name: "closing", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Closing = true }},
		{name: "busy", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Busy = true }},
		{name: "sheet", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Sheet = true }},
		{name: "presentation", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Present = true }},
		{name: "dialog", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Dialog = true }},
		{name: "reconciling", actionID: "new", mutate: func(_ *appMenu, st *menuState) { st.Reconciling = true }},
		{name: "disabled menu", actionID: "new", mutate: func(m *appMenu, _ *menuState) { m.Enabled = false }},
		{name: "disabled entry", actionID: "new", mutate: func(m *appMenu, _ *menuState) {
			m.Groups = []menuGroup{{Label: m.Groups[0].Label, Entries: slices.Clone(m.Groups[0].Entries)}}
			m.Groups[0].Entries[0].Disabled = true
		}},
		{name: "stale pane key", actionID: "new", mutate: func(m *appMenu, _ *menuState) { m.Key = "stale" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := rootMenu
			st := ready
			if tc.mutate != nil {
				tc.mutate(&m, &st)
			}
			if _, _, ok := m.resolveAction(frame, tc.actionID, st); ok {
				t.Fatalf("resolveAction unexpectedly allowed %q", tc.actionID)
			}
		})
	}

	// File > New note opens the editor through the controller.
	if !dispatchAppMenu(c, rootMenu, frame, "new", ready) {
		t.Fatal("File > New note did not dispatch")
	}
	editorFrame := c.Frame(false)
	if editorFrame.Panes[0].Route != "/notes/new" {
		t.Fatalf("opened route = %q, want /notes/new", editorFrame.Panes[0].Route)
	}
	// A stale activation from the retired root menu must be refused on the editor.
	if dispatchAppMenu(c, rootMenu, editorFrame, "new", ready) {
		t.Fatal("stale menu activation ran on the editor")
	}

	// Edit form values and invoke File > Save note through the app menu.
	editorMenu := projectAppMenu(editorFrame, ready)
	c.Edit(editorFrame.Panes[0].Level, "title", "Packing list")
	c.Edit(editorFrame.Panes[0].Level, "body", "boots\nsocks")
	if !dispatchAppMenu(c, editorMenu, c.Frame(false), "save", ready) {
		t.Fatal("File > Save note did not dispatch")
	}
	if len(f.Saved) != 1 || f.Saved[0]["title"] != "Packing list" || f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("saved values = %v", f.Saved)
	}

	// While a command is in flight or a sheet is open, menu is disabled and refuses activation.
	c.OpenTab(2)
	rowsFrame := c.Frame(false)
	rowsMenu := projectAppMenu(rowsFrame, ready)
	hold = true
	if !dispatchAppMenu(c, rowsMenu, rowsFrame, "sheet", ready) {
		t.Fatal("Rows > Open sheet did not dispatch")
	}
	busyState := menuState{HasController: true, Busy: c.Busy()}
	if busyMenu := projectAppMenu(c.Frame(false), busyState); busyMenu.Enabled || dispatchAppMenu(c, rowsMenu, c.Frame(false), "count", busyState) {
		t.Fatal("menu dispatched while command was pending")
	}
	hold = false
	held()()
	sheetFrame := c.Frame(false)
	sheetState := menuState{HasController: true, Sheet: sheetFrame.Sheet != nil}
	if sheetMenu := projectAppMenu(sheetFrame, sheetState); sheetMenu.Enabled || dispatchAppMenu(c, rowsMenu, sheetFrame, "count", sheetState) {
		t.Fatal("menu dispatched while modal sheet owned the window")
	}
	c.CloseSheet()
	afterSheet := c.Frame(false)
	restoredMenu := projectAppMenu(afterSheet, ready)
	if !restoredMenu.Enabled || !dispatchAppMenu(c, restoredMenu, afterSheet, "count", ready) || f.Counted != "[]" {
		t.Fatalf("menu did not recover after sheet closed: enabled=%v counted=%q", restoredMenu.Enabled, f.Counted)
	}
}

func TestFocusScopedShortcutDispatch(t *testing.T) {
	c, _, f := menuFixture(t, nil)
	ready := menuState{HasController: true}

	// Split view: Notes list (pane 0, Ctrl+S -> share) beside Note editor (pane 1, Ctrl+S -> save).
	c.OpenRow(0, 1)
	wide := c.Frame(true)
	if len(wide.Panes) != 2 {
		t.Fatalf("expected 2 panes in wide frame, got %d", len(wide.Panes))
	}

	ctrlS := keyEvent{Keyval: 's', State: gdkControlMask}
	ctrlShiftS := keyEvent{Keyval: 'S', State: gdkControlMask | gdkShiftMask}

	// Focus outside both panes (sidebar, menu bar, ambiguous window chrome, IME, popup) refuses dispatch.
	for _, blocked := range []focusContext{
		{Kind: focusSidebar},
		{Kind: focusMenuBar},
		{Kind: focusWindow},
		{Kind: focusNone},
		{Kind: focusPane, PaneIndex: 2},
		{Kind: focusEditable, PaneIndex: 1, IMPreedit: true},
		{Kind: focusPane, PaneIndex: 0, PopupOpen: true},
	} {
		if dispatchShortcut(c, wide, ctrlS, blocked, ready) {
			t.Fatalf("shortcut dispatched for blocked focus %+v", blocked)
		}
	}

	// Extra Shift does not match Ctrl+S on the detail pane.
	if dispatchShortcut(c, wide, ctrlShiftS, focusContext{Kind: focusEditable, PaneIndex: 1}, ready) {
		t.Fatal("Ctrl+Shift+S unexpectedly matched Ctrl+S")
	}

	// Focus in pane 0 (content list) runs pane 0's share action, NOT pane 1's save!
	if !dispatchShortcut(c, wide, ctrlS, focusContext{Kind: focusPane, PaneIndex: 0}, ready) {
		t.Fatal("pane 0 Ctrl+S did not dispatch")
	}
	if len(f.Saved) != 0 || !strings.Contains(c.Frame(true).Status, "Sharing is not available") {
		t.Fatalf("pane 0 shortcut ran wrong action: saved=%v status=%q", f.Saved, c.Frame(true).Status)
	}

	// Focus in pane 1 (detail editor body): Ctrl+C is preserved; Ctrl+S saves with live draft!
	c.Edit(wide.Panes[1].Level, "body", "latest draft")
	if dispatchShortcut(c, c.Frame(true), keyEvent{Keyval: 'c', State: gdkControlMask}, focusContext{Kind: focusEditable, PaneIndex: 1}, ready) {
		t.Fatal("Ctrl+C was hijacked inside editable text view")
	}
	if !dispatchShortcut(c, c.Frame(true), ctrlS, focusContext{Kind: focusEditable, PaneIndex: 1}, ready) {
		t.Fatal("pane 1 Ctrl+S did not save the detail editor")
	}
	if len(f.Saved) != 1 || f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("saved values = %v", f.Saved)
	}

	// Switch to /rows: Ctrl+Shift+S opens the modal sheet from the search entry.
	c.OpenTab(2)
	rowsFrame := c.Frame(false)
	if !dispatchShortcut(c, rowsFrame, ctrlShiftS, focusContext{Kind: focusEditable, PaneIndex: 0}, ready) {
		t.Fatal("Ctrl+Shift+S did not open sheet")
	}
	sheetFrame := c.Frame(false)
	if sheetFrame.Sheet == nil {
		t.Fatal("expected sheet to be open")
	}

	// While the modal sheet is open, main-pane focus is blocked and sheet focus owns Ctrl+S.
	sheetState := menuState{HasController: true, Sheet: true}
	if dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusPane, PaneIndex: 0}, sheetState) {
		t.Fatal("shortcut ran on main pane behind modal sheet")
	}
	if dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusEditable, PaneIndex: 0}, sheetState) {
		t.Fatal("editable shortcut ran on main pane behind modal sheet")
	}
	// Presentation, alert dialog, busy, or closing blocks even the sheet's shortcut.
	for _, blockedState := range []menuState{
		{HasController: true, Sheet: true, Present: true},
		{HasController: true, Sheet: true, Dialog: true},
		{HasController: true, Sheet: true, Busy: true},
		{HasController: true, Sheet: true, Closing: true},
		{HasController: true, Sheet: true, Reconciling: true},
	} {
		if dispatchShortcut(c, sheetFrame, ctrlS, focusContext{Kind: focusSheetEditable}, blockedState) {
			t.Fatalf("sheet shortcut dispatched under blocked state %+v", blockedState)
		}
	}
	// Editing chords inside the sheet's text field are preserved.
	if dispatchShortcut(c, sheetFrame, keyEvent{Keyval: 'v', State: gdkControlMask}, focusContext{Kind: focusSheetEditable}, sheetState) {
		t.Fatal("Ctrl+V was hijacked in sheet entry")
	}
	// Ctrl+S inside the sheet submits live sheet values and dismisses the sheet.
	c.Edit(sheetFrame.Sheet.Pane.Level, "name", "Errands")
	if !dispatchShortcut(c, c.Frame(false), ctrlS, focusContext{Kind: focusSheetEditable}, sheetState) {
		t.Fatal("sheet Ctrl+S did not commit the sheet")
	}
	if after := c.Frame(false); after.Sheet != nil || f.Applied["name"] != "Errands" || f.Counted != "" {
		t.Fatalf("after sheet Ctrl+S: sheet=%+v applied=%v counted=%q", after.Sheet, f.Applied, f.Counted)
	}
}
