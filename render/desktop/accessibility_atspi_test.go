//go:build linux

package desktop

import (
	"image"
	"slices"
	"testing"
)

func atspiTestSnapshot(t *testing.T) accSnapshot {
	t.Helper()
	view := View{
		Title: "Notes",
		Buttons: []Button{
			{Label: "New note", Press: func() {}},
			{Label: "Save", Disabled: true, Press: func() {}},
		},
		Filter: Choice{Options: []string{"All notes", "Pinned"}, Selected: 1, Change: func(int) {}},
		Table: Table{
			Key:      "rows",
			Columns:  []Column{{Title: "When"}, {Title: "Text"}},
			Count:    5,
			Cell:     func(row, column int) string { return []string{"12:00", "line"}[column] },
			Select:   func(int) {},
			Selected: 1,
		},
		Status: "3 notes",
	}
	snap := accScene(t, view, image.Pt(1120, 700))
	snap.Title = "Notes"
	return snap
}

func TestATSPIRolesAndStates(t *testing.T) {
	snap := atspiTestSnapshot(t)
	button := accFind(t, snap, "button-0", -1)
	if atspiRole(button.Role) != atspiRolePushButton || atspiRoleName(atspiRolePushButton) != "button" {
		t.Fatalf("button role %d", atspiRole(button.Role))
	}
	s := atspiStates(button)
	for _, want := range []int{atspiStateEnabled, atspiStateSensitive, atspiStateFocusable, atspiStateShowing, atspiStateVisible} {
		if !s.has(want) {
			t.Errorf("enabled button lacks state %d: %v", want, s)
		}
	}
	disabled := atspiStates(accFind(t, snap, "button-1", -1))
	if disabled.has(atspiStateEnabled) || disabled.has(atspiStateSensitive) {
		t.Errorf("disabled button is enabled: %v", disabled)
	}
	if got := atspiRole(accFind(t, snap, "table", -1).Role); got != atspiRoleList {
		t.Errorf("table role %d, want list", got)
	}
	row := accFind(t, snap, "table", 1)
	if atspiRole(row.Role) != atspiRoleListItem || !atspiStates(row).has(atspiStateSelected) || !atspiStates(row).has(atspiStateSelectable) {
		t.Errorf("selected row: role %d states %v", atspiRole(row.Role), atspiStates(row))
	}
	if got := atspiRole(accFindByRole(snap, accStatusRole).Role); got != atspiRoleStatusBar {
		t.Errorf("status role %d", got)
	}
	if attrs := atspiAttributes(accFindByRole(snap, accStatusRole)); attrs["container-live"] != "polite" {
		t.Errorf("status attributes %v", attrs)
	}

	// The state set packs states above 31 into the second word.
	field := accElement{Role: accInputRole, Enabled: true, ReadOnly: true, Help: "Required", Caret: -1, Anchor: -1}
	fs := atspiStates(field)
	if !fs.has(atspiStateReadOnly) || fs.has(atspiStateEditable) || !fs.has(atspiStateInvalidEntry) || !fs.has(atspiStateSingleLine) {
		t.Errorf("read-only field states %v", fs)
	}
	if fs[1]&(1<<(atspiStateReadOnly-32)) == 0 {
		t.Errorf("read-only is not in the second word: %v", fs)
	}
	field.ReadOnly = false
	if s := atspiStates(field); !s.has(atspiStateEditable) || s.has(atspiStateReadOnly) {
		t.Errorf("editable field states %v", s)
	}
	menu := accElement{Role: accMenuButtonRole, Enabled: true}
	if s := atspiStates(menu); !s.has(atspiStateHasPopup) || !s.has(atspiStateCollapsed) || s.has(atspiStateExpanded) {
		t.Errorf("closed menu button states %v", s)
	}
	menu.Expanded = true
	if s := atspiStates(menu); !s.has(atspiStateExpanded) || s.has(atspiStateCollapsed) {
		t.Errorf("open menu button states %v", s)
	}
	toggle := accElement{Role: accToggleRole, Enabled: true, Checked: true}
	if s := atspiStates(toggle); !s.has(atspiStateChecked) || !s.has(atspiStateCheckable) || atspiRole(toggle.Role) != atspiRoleCheckBox {
		t.Errorf("checked toggle states %v", s)
	}
	if s := atspiStates(accElement{Role: accButtonRole, Offscreen: true}); s.has(atspiStateShowing) || !s.has(atspiStateVisible) {
		t.Errorf("scrolled-out element states %v", s)
	}
	if s := atspiFrameStates(true); !s.has(atspiStateActive) {
		t.Errorf("active frame states %v", s)
	}
}

func TestATSPIPreviewImageRole(t *testing.T) {
	if role := atspiRole(previewImageElement(t).Role); role != 27 || atspiRoleName(role) != "image" {
		t.Fatalf("AT-SPI preview role = %d (%s)", role, atspiRoleName(role))
	}
}

func TestATSPIInterfacesAndActions(t *testing.T) {
	cases := []struct {
		e      accElement
		ifaces []string
		action string
	}{
		{accElement{Role: accButtonRole}, []string{atspiAccessible, atspiComponent, atspiAction}, "click"},
		{accElement{Role: accToggleRole}, []string{atspiAccessible, atspiComponent, atspiAction}, "toggle"},
		{accElement{Role: accInputRole}, []string{atspiAccessible, atspiComponent, atspiText, atspiEditableText}, ""},
		{accElement{Role: accAreaRole}, []string{atspiAccessible, atspiComponent, atspiText, atspiEditableText}, ""},
		{accElement{Role: accListRole}, []string{atspiAccessible, atspiComponent, atspiSelection}, ""},
		{accElement{Role: accTabRole}, []string{atspiAccessible, atspiComponent, atspiSelection}, ""},
		{accElement{Role: accTabItemRole}, []string{atspiAccessible, atspiComponent, atspiAction}, "activate"},
		{accElement{Role: accHeadingRole}, []string{atspiAccessible, atspiComponent, atspiText}, ""},
		{accElement{Role: accMenuItemRole}, []string{atspiAccessible, atspiComponent, atspiAction}, "click"},
	}
	for _, c := range cases {
		if got := atspiInterfaces(c.e); !slices.Equal(got, c.ifaces) {
			t.Errorf("role %d interfaces %v, want %v", c.e.Role, got, c.ifaces)
		}
		actions := atspiActions(c.e)
		if c.action == "" && len(actions) != 0 || c.action != "" && (len(actions) != 1 || actions[0].Name != c.action) {
			t.Errorf("role %d actions %v, want %q", c.e.Role, actions, c.action)
		}
	}

	press, ok := atspiDoAction(accElement{Key: "save", Row: -1, Role: accButtonRole, Enabled: true}, 0)
	if !ok || press.verb != "invoke" || press.key != "save" {
		t.Errorf("press: %+v %v", press, ok)
	}
	if _, ok := atspiDoAction(accElement{Key: "save", Role: accButtonRole}, 0); ok {
		t.Error("a disabled button accepted its action")
	}
	if _, ok := atspiDoAction(accElement{Key: "save", Role: accButtonRole, Enabled: true}, 1); ok {
		t.Error("an out-of-range action was accepted")
	}
	item, ok := atspiDoAction(accElement{Key: "actions", Row: 2, Role: accMenuItemRole, Enabled: true}, 0)
	if !ok || item.verb != "menu-item" || item.row != 2 {
		t.Errorf("menu item: %+v %v", item, ok)
	}
}

func TestATSPIEditableTextRefusesReadOnly(t *testing.T) {
	field := accElement{Key: "title", Role: accInputRole, Value: "Shopping list", Enabled: true}
	if got, ok := atspiEdit(field, 9, 9, "X"); !ok || got != "Shopping Xlist" {
		t.Errorf("insert: %q %v", got, ok)
	}
	if got, ok := atspiEdit(field, 0, -1, "Groceries"); !ok || got != "Groceries" {
		t.Errorf("set contents: %q %v", got, ok)
	}
	if got, ok := atspiEdit(field, 8, 99, ""); !ok || got != "Shopping" {
		t.Errorf("delete past the end: %q %v", got, ok)
	}
	field.ReadOnly = true
	if _, ok := atspiEdit(field, 0, -1, "x"); ok {
		t.Error("a read-only field accepted an edit")
	}
	field.ReadOnly, field.Enabled = false, false
	if _, ok := atspiEdit(field, 0, -1, "x"); ok {
		t.Error("a disabled field accepted an edit")
	}
	if _, ok := atspiEdit(accElement{Role: accTextRole, Enabled: true}, 0, -1, "x"); ok {
		t.Error("static text accepted an edit")
	}
}

func TestATSPITextBoundaries(t *testing.T) {
	text := "Héllo wörld. Second line\nThird"
	cases := []struct {
		offset      int
		granularity uint32
		want        string
		start, end  int
	}{
		{1, atspiGranularityChar, "é", 1, 2},
		{2, atspiGranularityWord, "Héllo", 0, 5},
		{5, atspiGranularityWord, "Héllo", 0, 5},
		{7, atspiGranularityWord, "wörld", 6, 11},
		{3, atspiGranularitySentence, "Héllo wörld. ", 0, 13},
		{15, atspiGranularitySentence, "Second line\n", 13, 25},
		{3, atspiGranularityLine, "Héllo wörld. Second line\n", 0, 25},
		{27, atspiGranularityLine, "Third", 25, 30},
		{30, atspiGranularityChar, "", 30, 30},
	}
	for _, c := range cases {
		got, start, end := atspiStringAt(text, c.offset, c.granularity)
		if got != c.want || start != c.start || end != c.end {
			t.Errorf("offset %d granularity %d: %q [%d,%d), want %q [%d,%d)", c.offset, c.granularity, got, start, end, c.want, c.start, c.end)
		}
	}
	if got, _, _ := atspiTextAround(text, 7, atspiBoundaryWordStart, -1); got != "Héllo" {
		t.Errorf("word before: %q", got)
	}
	words := []struct {
		text        string
		offset, dir int
		want        string
		start, end  int
	}{
		{"hello world", 1, 1, "world", 6, 11},
		{"hello world", 5, 1, "world", 6, 11},
		{"hello world", 7, 1, "", 11, 11},
		{"one,  two", 1, 1, "two", 6, 9},
		{"one,  two", 4, 1, "two", 6, 9},
		{"one,  two", 7, -1, "one", 0, 3},
		{"one,  two", 5, -1, "one", 0, 3},
		{"one,  two", 1, -1, "", 0, 0},
	}
	for _, c := range words {
		got, start, end := atspiTextAround(c.text, c.offset, atspiBoundaryWordStart, c.dir)
		if got != c.want || start != c.start || end != c.end {
			t.Errorf("%q offset %d dir %d: %q [%d,%d), want %q [%d,%d)", c.text, c.offset, c.dir, got, start, end, c.want, c.start, c.end)
		}
	}
	if got, _, _ := atspiTextAround(text, 27, atspiBoundaryLineStart, -1); got != "Héllo wörld. Second line\n" {
		t.Errorf("line before: %q", got)
	}
	if got, _, _ := atspiTextAround(text, 3, atspiBoundaryLineStart, 1); got != "Third" {
		t.Errorf("line after: %q", got)
	}
	if got := atspiSubstring(text, 6, -1); got != "wörld. Second line\nThird" {
		t.Errorf("substring to the end: %q", got)
	}
	start, end, ok := atspiSelectionRange(accElement{Role: accInputRole, Caret: 2, Anchor: 6})
	if !ok || start != 2 || end != 6 {
		t.Errorf("selection %d-%d %v", start, end, ok)
	}
	if _, _, ok := atspiSelectionRange(accElement{Role: accInputRole, Caret: 3, Anchor: 3}); ok {
		t.Error("a bare caret reported a selection")
	}
}

func TestATSPIExtents(t *testing.T) {
	box := image.Rect(10, 20, 110, 52)
	parent := image.Rect(5, 5, 300, 300)
	origin := image.Pt(400, 300)
	if x, y, w, h := atspiExtents(box, parent, origin, 1, atspiCoordScreen); x != 410 || y != 320 || w != 100 || h != 32 {
		t.Errorf("screen extents %d,%d %dx%d", x, y, w, h)
	}
	if x, y, w, h := atspiExtents(box, parent, origin, 2, atspiCoordWindow); x != 20 || y != 40 || w != 200 || h != 64 {
		t.Errorf("window extents at scale 2: %d,%d %dx%d", x, y, w, h)
	}
	if x, y, _, _ := atspiExtents(box, parent, origin, 1, atspiCoordParent); x != 5 || y != 15 {
		t.Errorf("parent extents %d,%d", x, y)
	}
	if p := atspiPoint(410, 320, origin, 1, atspiCoordScreen); p != image.Pt(10, 20) {
		t.Errorf("screen point %v", p)
	}
	if p := atspiPoint(40, 80, origin, 2, atspiCoordWindow); p != image.Pt(20, 40) {
		t.Errorf("window point at scale 2: %v", p)
	}
}

func TestATSPITreeNavigation(t *testing.T) {
	snap := atspiTestSnapshot(t)
	tree := newATSPITree()
	tree.set(snap)
	root, frame := atspiNode{kind: atspiRootNode}, atspiNode{kind: atspiFrameNode}
	if got := tree.childNodes(root); len(got) != 1 || got[0] != frame {
		t.Fatalf("root children %v", got)
	}
	if len(tree.childNodes(frame)) == 0 {
		t.Fatal("the frame has no children")
	}
	table := tree.nodeOf(snap.accFindByKey("table", -1))
	rows := tree.childNodes(table)
	if len(rows) != 5 {
		t.Fatalf("table has %d rows, want 5", len(rows))
	}
	if p, ok := tree.parent(rows[2]); !ok || p != table {
		t.Errorf("row parent %v", p)
	}
	if got := tree.indexInParent(rows[2]); got != 2 {
		t.Errorf("row index %d", got)
	}
	if p, ok := tree.parent(table); !ok || p != frame {
		t.Errorf("table parent %v", p)
	}
	if sel := tree.selected(table); !slices.Equal(sel, []int{1}) {
		t.Errorf("selected rows %v", sel)
	}
	if p, ok := tree.selectChild(table, 3); !ok || p.verb != "select" || p.key != "table" || p.row != 3 {
		t.Errorf("select child: %+v %v", p, ok)
	}
	if _, ok := tree.selectChild(table, 9); ok {
		t.Error("selected a row that does not exist")
	}
	row := snap.Elements[snap.accFindByKey("table", 2)]
	at, ok := tree.at(frame, int32(row.Box.Min.X+2), int32(row.Box.Min.Y+2), atspiCoordWindow)
	if !ok || at != rows[2] {
		t.Errorf("hit test found %v, want row 2 %v", at, rows[2])
	}

	// Ids survive a new snapshot with the same elements.
	before := tree.nodeOf(snap.accFindByKey("button-0", -1))
	tree.set(atspiTestSnapshot(t))
	if after := tree.nodeOf(snap.accFindByKey("button-0", -1)); after != before {
		t.Errorf("button id changed from %v to %v", before, after)
	}
}

func atspiFindEvent(events []atspiEvent, member, minor string) (atspiEvent, bool) {
	for _, ev := range events {
		if ev.member == member && ev.minor == minor {
			return ev, true
		}
	}
	return atspiEvent{}, false
}

func TestATSPIDiffEvents(t *testing.T) {
	field := func(value string, caret int) accElement {
		return accElement{Key: "title", Row: -1, Role: accInputRole, Name: "Title", Value: value,
			Enabled: true, Focusable: true, Focused: true, Caret: caret, Anchor: caret, Parent: -1}
	}
	snapOf := func(els ...accElement) accSnapshot {
		s := accSnapshot{Title: "Notes", Elements: els, Focus: -1, Size: image.Pt(800, 600)}
		for i := range s.Elements {
			if s.Elements[i].Focused {
				s.Focus = i
			}
		}
		s.hash()
		return s
	}
	save := accElement{Key: "save", Row: -1, Role: accButtonRole, Name: "Save", Enabled: true, Focusable: true, Parent: -1}
	pinned := accElement{Key: "pinned", Row: -1, Role: accToggleRole, Name: "Pinned", Enabled: true, Parent: -1}
	tree := newATSPITree()
	if events := tree.diff(snapOf(field("Shopping list", 13), save, pinned), true); len(events) != 0 {
		t.Fatalf("the first snapshot raised %d events", len(events))
	}

	// Typing one character reports one inserted character and the caret.
	events := tree.diff(snapOf(field("Shopping Xlist", 10), save, pinned), true)
	ins, ok := atspiFindEvent(events, "TextChanged", "insert")
	if !ok || ins.d1 != 9 || ins.d2 != 1 || ins.value != "X" {
		t.Errorf("insert event %+v %v", ins, ok)
	}
	if _, ok := atspiFindEvent(events, "TextChanged", "delete"); ok {
		t.Error("an insertion reported a deletion")
	}
	if caret, ok := atspiFindEvent(events, "TextCaretMoved", ""); !ok || caret.d1 != 10 {
		t.Errorf("caret event %+v %v", caret, ok)
	}

	// Toggling and moving the focus raise state changes; focus comes last.
	pinned.Checked = true
	saveFocused := save
	saveFocused.Focused = true
	unfocused := field("Shopping Xlist", -1)
	unfocused.Focused = false
	events = tree.diff(snapOf(unfocused, saveFocused, pinned), true)
	if ev, ok := atspiFindEvent(events, "StateChanged", "checked"); !ok || ev.d1 != 1 {
		t.Errorf("checked event %+v %v", ev, ok)
	}
	if last := events[len(events)-1]; last.member != "StateChanged" || last.minor != "focused" || last.d1 != 1 || last.node != tree.nodeOf(1) {
		t.Errorf("last event %+v, want focus on Save", last)
	}

	// Removing an element reports the removal; a new one reports its
	// addition.
	added := accElement{Key: "discard", Row: -1, Role: accButtonRole, Name: "Discard", Enabled: true, Parent: -1}
	events = tree.diff(snapOf(unfocused, saveFocused, added), true)
	if ev, ok := atspiFindEvent(events, "ChildrenChanged", "remove"); !ok || ev.d1 != 2 {
		t.Errorf("remove event %+v %v", ev, ok)
	}
	if ev, ok := atspiFindEvent(events, "ChildrenChanged", "add"); !ok || ev.d1 != 2 || ev.node.kind != atspiFrameNode {
		t.Errorf("add event %+v %v", ev, ok)
	}

	// The window losing the keyboard focus deactivates the frame.
	events = tree.diff(snapOf(unfocused, saveFocused, added), false)
	if ev, ok := atspiFindEvent(events, "Deactivate", ""); !ok || ev.class != "Window" {
		t.Errorf("deactivate event %+v %v", ev, ok)
	}
	if ev, ok := atspiFindEvent(events, "StateChanged", "active"); !ok || ev.d1 != 0 {
		t.Errorf("active state event %+v %v", ev, ok)
	}
}

func TestATSPIStatusAnnouncement(t *testing.T) {
	status := func(text string) accSnapshot {
		s := accSnapshot{Elements: []accElement{{Key: "#0", Row: -1, Role: accStatusRole, Name: text, Enabled: true, Parent: -1, static: true}}, Focus: -1, Size: image.Pt(100, 100)}
		s.hash()
		return s
	}
	tree := newATSPITree()
	tree.diff(status("3 notes"), true)
	events := tree.diff(status("Note saved"), true)
	if ev, ok := atspiFindEvent(events, "Announcement", ""); !ok || ev.value != "Note saved" {
		t.Errorf("announcement %+v %v", ev, ok)
	}
	if ev, ok := atspiFindEvent(events, "PropertyChange", "accessible-name"); !ok || ev.value != "Note saved" {
		t.Errorf("name change %+v %v", ev, ok)
	}
}

func TestATSPIDiffReportsSubtreeTops(t *testing.T) {
	tabs := func(present bool) accSnapshot {
		s := accSnapshot{Focus: -1, Size: image.Pt(800, 600)}
		s.Elements = append(s.Elements, accElement{Key: "save", Row: -1, Role: accButtonRole, Name: "Save", Parent: -1})
		if present {
			s.Elements = append(s.Elements,
				accElement{Key: "tabs", Row: -1, Role: accTabRole, Name: "Tabs", Parent: -1},
				accElement{Key: "tabs", Row: 0, Role: accTabItemRole, Name: "Write", Parent: 1},
				accElement{Key: "tabs", Row: 1, Role: accTabItemRole, Name: "Details", Parent: 1})
		}
		s.hash()
		return s
	}
	tree := newATSPITree()
	tree.diff(tabs(false), true)
	events := tree.diff(tabs(true), true)
	if len(events) != 1 || events[0].minor != "add" || events[0].node.kind != atspiFrameNode || events[0].d1 != 1 {
		t.Fatalf("adding the tab strip raised %+v, want one add on the frame", events)
	}
	events = tree.diff(tabs(false), true)
	if len(events) != 1 || events[0].minor != "remove" || events[0].node.kind != atspiFrameNode || events[0].d1 != 1 {
		t.Fatalf("removing the tab strip raised %+v, want one remove on the frame", events)
	}
}

func TestATSPISliderValue(t *testing.T) {
	slider := accElement{Key: "volume", Row: -1, Role: accSliderRole, Name: "Volume", Value: "0.25", Min: 0, Max: 1, Step: 0.05, Enabled: true}
	if !slices.Contains(atspiInterfaces(slider), atspiValue) || atspiRole(slider.Role) != atspiRoleSlider {
		t.Fatalf("slider interfaces %v", atspiInterfaces(slider))
	}
	lo, hi, step, current := atspiValueInfo(slider)
	if lo != 0 || hi != 1 || step != 0.05 || current != 0.25 {
		t.Errorf("value info %v %v %v %v", lo, hi, step, current)
	}
	if p, ok := atspiSetValue(slider, 0.5); !ok || p.verb != "setrange" || p.key != "volume" || p.value != 0.5 {
		t.Errorf("set value: %+v %v", p, ok)
	}
	slider.Enabled = false
	if _, ok := atspiSetValue(slider, 0.5); ok {
		t.Error("a disabled slider accepted a value")
	}
}

// A point on an open menu finds the menu item, though the menu lies
// outside its button's box and over another control.
func TestATSPIHitTestFindsOpenMenuItems(t *testing.T) {
	snap := accSnapshot{
		Size:  image.Pt(400, 300),
		Focus: -1,
		Elements: []accElement{
			{Key: "more", Row: -1, Role: accMenuButtonRole, Name: "More", Enabled: true, Expanded: true, Box: image.Rect(300, 10, 380, 40), Parent: -1},
			{Key: "more", Row: -2, Role: accMenuRole, Name: "More", Enabled: true, Box: image.Rect(220, 44, 380, 108), Parent: 0},
			{Key: "more", Row: 0, Role: accMenuItemRole, Name: "Export", Enabled: true, Box: image.Rect(220, 44, 380, 76), Parent: 1},
			{Key: "more", Row: 1, Role: accMenuItemRole, Name: "Delete", Enabled: true, Box: image.Rect(220, 76, 380, 108), Parent: 1},
			{Key: "body", Row: -1, Role: accAreaRole, Name: "Body", Enabled: true, Box: image.Rect(0, 40, 400, 300), Parent: -1},
		},
	}
	tree := newATSPITree()
	tree.set(snap)
	frame := atspiNode{kind: atspiFrameNode}
	if at, ok := tree.at(frame, 300, 90, atspiCoordWindow); !ok || at != tree.nodeOf(3) {
		t.Errorf("point on Delete found %v %v, want %v", at, ok, tree.nodeOf(3))
	}
	if at, ok := tree.at(frame, 50, 200, atspiCoordWindow); !ok || at != tree.nodeOf(4) {
		t.Errorf("point beside the menu found %v %v, want the body %v", at, ok, tree.nodeOf(4))
	}
}
