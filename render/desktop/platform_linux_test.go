package desktop

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/godbus/dbus/v5"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/unix"
)

func atspiTestSnapshot(t *testing.T) accSnapshot {
	t.Helper()
	view := View{
		Title:   "Notes",
		Buttons: []Button{{Label: "New note", Press: func() {}}, {Label: "Save", Disabled: true, Press: func() {}}},
		Filter:  Choice{Options: []string{"All notes", "Pinned"}, Selected: 1, Change: func(int) {}},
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
	password := accElement{Role: accInputRole, Password: true, Enabled: true}
	role := (&atspiBridge{}).roleLocked(atspiNode{kind: atspiElementNode}, password)
	if role != 40 || atspiRoleName(role) != "password text" || atspiEditable(password) || slices.Contains(atspiInterfaces(password), atspiEditableText) {
		t.Fatalf("password field exposed as ordinary text: %d %v", role, atspiInterfaces(password))
	}
	snap := atspiTestSnapshot(t)
	button := accFind(t, snap, "button-0", -1)
	if atspiRole(button.Role) != atspiRolePushButton || atspiRoleName(atspiRolePushButton) != "button" {
		t.Fatalf("button role %d", atspiRole(button.Role))
	}
	s := atspiStates(button)
	for _, want := range []int{atspiStateEnabled, atspiStateSensitive, atspiStateFocusable, atspiStateShowing, atspiStateVisible} {
		mustErrLogIf(t, !s.has(want), "enabled button lacks state %d: %v", want, s)
	}
	disabled := atspiStates(accFind(t, snap, "button-1", -1))
	mustErrLogIf(t, disabled.has(atspiStateEnabled) || disabled.has(atspiStateSensitive), "disabled button is enabled: %v", disabled)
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
	field := accElement{Role: accInputRole, Enabled: true, ReadOnly: true, Help: "Required", Caret: -1, Anchor: -1}
	fs := atspiStates(field)
	mustErrLogIf(t, !fs.has(atspiStateReadOnly) || fs.has(atspiStateEditable) || !fs.has(atspiStateInvalidEntry) || !fs.has(atspiStateSingleLine), "read-only field states %v", fs)
	mustErrLogIf(t, fs[1]&(1<<(atspiStateReadOnly-32)) == 0, "read-only is not in the second word: %v", fs)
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
	mustErrLogIf(t, !ok || press.verb != "invoke" || press.key != "save", "press: %+v %v", press, ok)
	if _, ok := atspiDoAction(accElement{Key: "save", Role: accButtonRole}, 0); ok {
		t.Error("a disabled button accepted its action")
	}
	if _, ok := atspiDoAction(accElement{Key: "save", Role: accButtonRole, Enabled: true}, 1); ok {
		t.Error("an out-of-range action was accepted")
	}
	item, ok := atspiDoAction(accElement{Key: "actions", Row: 2, Role: accMenuItemRole, Enabled: true}, 0)
	mustErrLogIf(t, !ok || item.verb != "menu-item" || item.row != 2, "menu item: %+v %v", item, ok)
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
		mustErrLogIf(t, got != c.want || start != c.start || end != c.end,
			"offset %d granularity %d: %q [%d,%d), want %q [%d,%d)", c.offset, c.granularity, got, start, end, c.want, c.start, c.end)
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
		mustErrLogIf(t, got != c.want || start != c.start || end != c.end,
			"%q offset %d dir %d: %q [%d,%d), want %q [%d,%d)", c.text, c.offset, c.dir, got, start, end, c.want, c.start, c.end)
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
	mustErrLogIf(t, !ok || start != 2 || end != 6, "selection %d-%d %v", start, end, ok)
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
	mustErrIf(t, len(tree.childNodes(frame)) == 0, "the frame has no children")
	table := tree.nodeOf(snap.accFindByKey("table", -1))
	rows := tree.childNodes(table)
	mustErrIf(t, len(rows) != 5, "table has %d rows, want 5", len(rows))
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
	events := tree.diff(snapOf(field("Shopping Xlist", 10), save, pinned), true)
	ins, ok := atspiFindEvent(events, "TextChanged", "insert")
	mustErrLogIf(t, !ok || ins.d1 != 9 || ins.d2 != 1 || ins.value != "X", "insert event %+v %v", ins, ok)
	if _, ok := atspiFindEvent(events, "TextChanged", "delete"); ok {
		t.Error("an insertion reported a deletion")
	}
	if caret, ok := atspiFindEvent(events, "TextCaretMoved", ""); !ok || caret.d1 != 10 {
		t.Errorf("caret event %+v %v", caret, ok)
	}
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
	added := accElement{Key: "discard", Row: -1, Role: accButtonRole, Name: "Discard", Enabled: true, Parent: -1}
	events = tree.diff(snapOf(unfocused, saveFocused, added), true)
	if ev, ok := atspiFindEvent(events, "ChildrenChanged", "remove"); !ok || ev.d1 != 2 {
		t.Errorf("remove event %+v %v", ev, ok)
	}
	if ev, ok := atspiFindEvent(events, "ChildrenChanged", "add"); !ok || ev.d1 != 2 || ev.node.kind != atspiFrameNode {
		t.Errorf("add event %+v %v", ev, ok)
	}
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
			s.Elements = append(s.Elements, accElement{Key: "tabs", Row: -1, Role: accTabRole, Name: "Tabs", Parent: -1},
				accElement{Key: "tabs", Row: 0, Role: accTabItemRole, Name: "Write", Parent: 1},
				accElement{Key: "tabs", Row: 1, Role: accTabItemRole, Name: "Details", Parent: 1})
		}
		s.hash()
		return s
	}
	tree := newATSPITree()
	tree.diff(tabs(false), true)
	events := tree.diff(tabs(true), true)
	mustErrIf(t, len(events) != 1 || events[0].minor != "add" || events[0].node.kind != atspiFrameNode || events[0].d1 != 1,
		"adding the tab strip raised %+v, want one add on the frame", events)
	events = tree.diff(tabs(false), true)
	mustErrIf(t, len(events) != 1 || events[0].minor != "remove" || events[0].node.kind != atspiFrameNode || events[0].d1 != 1,
		"removing the tab strip raised %+v, want one remove on the frame", events)
}

func TestATSPIProgressValue(t *testing.T) {
	e := accElement{Role: accProgressRole, Enabled: true, ReadOnly: true, RangeValue: 3, Max: 8}
	if atspiRole(e.Role) != 42 || !slices.Contains(atspiInterfaces(e), atspiValue) {
		t.Fatal("missing progress bar value interface")
	}
	if lo, hi, step, value := atspiValueInfo(e); lo != 0 || hi != 8 || step != 0 || value != 3 {
		t.Fatalf("progress range: %v %v %v %v", lo, hi, step, value)
	}
	if _, ok := atspiSetValue(e, 7); ok {
		t.Fatal("progress bar accepted a change")
	}
}

func TestATSPISliderValue(t *testing.T) {
	slider := accElement{Key: "volume", Row: -1, Role: accSliderRole, Name: "Volume", Value: "0.25", Min: 0, Max: 1, Step: 0.05, Enabled: true}
	if !slices.Contains(atspiInterfaces(slider), atspiValue) || atspiRole(slider.Role) != atspiRoleSlider {
		t.Fatalf("slider interfaces %v", atspiInterfaces(slider))
	}
	lo, hi, step, current := atspiValueInfo(slider)
	mustErrLogIf(t, lo != 0 || hi != 1 || step != 0.05 || current != 0.25, "value info %v %v %v %v", lo, hi, step, current)
	if p, ok := atspiSetValue(slider, 0.5); !ok || p.verb != "setrange" || p.key != "volume" || p.value != 0.5 {
		t.Errorf("set value: %+v %v", p, ok)
	}
	slider.Enabled = false
	if _, ok := atspiSetValue(slider, 0.5); ok {
		t.Error("a disabled slider accepted a value")
	}
}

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

func TestPortalStartupBoundsStalledAuthentication(t *testing.T) {
	listener := listenPortalTestBus(t)
	done := make(chan fileDialogs, 1)
	go func() { done <- platformFileDialogs(context.Background()) }()
	peer, reader := acceptPortalTestBus(t, listener)
	select {
	case dialogs := <-done:
		if dialogs.choose != nil {
			t.Fatal("stalled bus advertised files")
		}
	case <-time.After(portalProbeTimeout + time.Second):
		t.Fatal("startup discovery waited past its deadline")
	}
	requirePortalPeerClosed(t, peer, reader)
}

func TestPortalWindowShutdownCancelsStalledHello(t *testing.T) {
	listener := listenPortalTestBus(t)
	window, closeWindow := context.WithCancel(context.Background())
	defer closeWindow()
	dialogs := buildPortalFileDialogs(context.Background(), 1, connectDBusPortalRequest)
	w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
	var result nativeui.FileResult
	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
			w.File(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}, func(reply nativeui.FileResult) { result = reply })
			<-window.Done()
			return nil
		})
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	_ = readPortalTestHello(t, peer, reader)
	closeWindow()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("window shutdown waited for a stalled D-Bus Hello")
	}
	mustErrIf(t, result.Status != nativeui.EffectCancelled, "file status = %q, want cancellation", result.Status)
	requirePortalPeerClosed(t, peer, reader)
}

func TestPortalWindowShutdownRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pick.txt")
	mustErr(t, unix.Mkfifo(path, 0o600))
	dialogs := fileDialogs{async: true, choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) { return path, nativeui.EffectCompleted }}
	run := func(work func() func()) { go func() { work()() }() }
	w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
	request := nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}
	result := make(chan nativeui.FileResult, 1)
	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
			w.File(request, func(reply nativeui.FileResult) { result <- reply })
			w.fileWorkers.Wait()
			w.drain()
			return nil
		})
	}()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline.C:
		t.Fatal("window shutdown waited for a bounded import from a FIFO with no writer")
	}
	select {
	case got := <-result:
		if got.Status != nativeui.EffectFailed || got.File != nil {
			t.Fatalf("FIFO import = %+v, want failure without file data", got)
		}
	case <-deadline.C:
		t.Fatal("FIFO import did not report its result")
	}
}

func TestPortalRequestConnectionCanCloseAfterCancellation(t *testing.T) {
	listener := listenPortalTestBus(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := portalRequestPathPrefix + "1_42/token"
	connected := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		client, err := connectDBusPortalRequest(ctx)
		if err != nil {
			done <- err
			return
		}
		defer client.Close()
		close(connected)
		<-ctx.Done()
		closeCtx, cancelClose := context.WithTimeout(context.Background(), portalCloseTimeout)
		defer cancelClose()
		done <- client.CloseRequest(closeCtx, path)
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	hello := readPortalTestHello(t, peer, reader)
	replyPortalTestBus(t, peer, hello, ":1.42")
	select {
	case <-connected:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("request connection did not finish its handshake")
	}
	cancel()
	message, err := dbus.DecodeMessage(reader)
	mustErr(t, err)
	if member := message.Headers[dbus.FieldMember].Value(); member != "Close" {
		t.Fatalf("D-Bus method = %v, want Close", member)
	}
	if got := message.Headers[dbus.FieldPath].Value(); got != dbus.ObjectPath(path) {
		t.Fatalf("Close request path = %v, want %q", got, path)
	}
	replyPortalTestBus(t, peer, message)
	mustErr(t, <-done)
	requirePortalPeerClosed(t, peer, reader)
}

func listenPortalTestBus(t *testing.T) *net.UnixListener {
	t.Helper()
	name := fmt.Sprintf("gofastr-portal-%d-%s", os.Getpid(), t.Name())
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + name, Net: "unix"})
	mustErr(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:abstract="+dbus.EscapeBusAddressValue(name))
	return listener
}

func acceptPortalTestBus(t *testing.T, listener *net.UnixListener) (*net.UnixConn, *bufio.Reader) {
	t.Helper()
	mustErr(t, listener.SetDeadline(time.Now().Add(3*time.Second)))
	peer, err := listener.AcceptUnix()
	mustErr(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	mustErr(t, peer.SetDeadline(time.Now().Add(3*time.Second)))
	reader := bufio.NewReader(peer)
	if command, err := reader.ReadString('\n'); err != nil || command != "\x00AUTH\r\n" {
		t.Fatalf("authentication start = %q, %v", command, err)
	}
	return peer, reader
}

func readPortalTestHello(t *testing.T, peer *net.UnixConn, reader *bufio.Reader) *dbus.Message {
	t.Helper()
	for _, step := range []struct{ reply, want string }{
		{"REJECTED EXTERNAL\r\n", "AUTH EXTERNAL\r\n"},
		{"OK 12345678901234567890123456789012\r\n", "NEGOTIATE_UNIX_FD\r\n"},
		{"AGREE_UNIX_FD\r\n", "BEGIN\r\n"},
	} {
		if _, err := io.WriteString(peer, step.reply); err != nil {
			t.Fatal(err)
		}
		if command, err := reader.ReadString('\n'); err != nil || command != step.want {
			t.Fatalf("authentication command = %q, %v, want %q", command, err, step.want)
		}
	}
	message, err := dbus.DecodeMessage(reader)
	mustErr(t, err)
	if member := message.Headers[dbus.FieldMember].Value(); member != "Hello" {
		t.Fatalf("first D-Bus method = %v, want Hello", member)
	}
	return message
}

func replyPortalTestBus(t *testing.T, peer *net.UnixConn, call *dbus.Message, body ...any) {
	t.Helper()
	reply := dbus.Message{Type: dbus.TypeMethodReply, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
	}, Body: body}
	if len(body) != 0 {
		reply.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(body...))
	}
	mustErr(t, reply.EncodeTo(peer, binary.LittleEndian))
}

func requirePortalPeerClosed(t *testing.T, peer *net.UnixConn, reader *bufio.Reader) {
	t.Helper()
	mustErr(t, peer.SetReadDeadline(time.Now().Add(time.Second)))
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("read after cancel = %v, want EOF", err)
	}
}

func TestPortalFilterDBusSignature(t *testing.T) {
	filters := portalFiltersForExtensions([]string{".txt", ".md"})
	if got := dbus.SignatureOf(filters).String(); got != "a(sa(us))" {
		t.Fatalf("filters D-Bus signature = %q, want a(sa(us))", got)
	}
	variant := dbus.MakeVariant(filters)
	if got := variant.Signature().String(); got != "a(sa(us))" {
		t.Fatalf("filters variant signature = %q, want a(sa(us))", got)
	}
}

func TestDecodeDBusPortalResponse(t *testing.T) {
	sig := &dbus.Signal{
		Path: dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1_42/tok"),
		Name: portalRequestInterface + ".Response",
		Body: []any{uint32(0), map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///tmp/a.txt", "file:///tmp/b.txt"})}},
	}
	resp, ok := decodeDBusPortalResponse(sig)
	mustErrIf(t, !ok || resp.Path != "/org/freedesktop/portal/desktop/request/1_42/tok" || resp.Code != portalResponseSuccess || !resp.HasURIs ||
		!slices.Equal(resp.URIs, []string{"file:///tmp/a.txt", "file:///tmp/b.txt"}),
		"unexpected decoded response: %+v (ok=%t)", resp, ok)
	if _, ok := decodeDBusPortalResponse(&dbus.Signal{Name: "other.Signal"}); ok {
		t.Fatal("unrelated signal was decoded")
	}
}

func TestPortalDirectoryDBusOption(t *testing.T) {
	listener := listenPortalTestBus(t)
	done := make(chan error, 1)
	go func() {
		client, err := connectDBusPortalRequest(t.Context())
		if err == nil {
			defer client.Close()
			for _, directory := range []bool{true, false} {
				_, err = client.OpenFile(t.Context(), "", "Open", portalOpenOptions{HandleToken: "tok", Modal: true, Directory: directory})
				if err != nil {
					break
				}
			}
		}
		done <- err
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	replyPortalTestBus(t, peer, readPortalTestHello(t, peer, reader), ":1.42")
	for _, directory := range []bool{true, false} {
		call, err := dbus.DecodeMessage(reader)
		mustErr(t, err)
		mustErrIf(t, call.Headers[dbus.FieldMember].Value() != "OpenFile" || len(call.Body) != 3, "unexpected call %v", call)
		options := call.Body[2].(map[string]dbus.Variant)
		value, present := options["directory"]
		mustErrIf(t, present != directory || (present && (value.Signature().String() != "b" || value.Value() != true)) || options["multiple"].Value() != false,
			"directory = %t, options = %v", directory, options)
		replyPortalTestBus(t, peer, call, dbus.ObjectPath(portalRequestPathPrefix+"1_42/tok"))
	}
	mustErr(t, <-done)
}

func TestLinuxPortalFolderRollback(t *testing.T) {
	for _, reason := range []string{
		"root link", "ancestor link", "regular root", "directory link", "file link", "cycle",
		"fifo", "socket", "unsafe name", "depth", "count", "per file", "total",
		"growth", "cancel", "swap directory",
	} {
		t.Run(reason, func(t *testing.T) {
			root, scratch, outside := t.TempDir(), t.TempDir(), t.TempDir()
			pick := &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, Recursive: true, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
			check := func(err error) {
				t.Helper()
				mustErr(t, err)
			}
			write := func(name, body string) {
				t.Helper()
				check(os.MkdirAll(filepath.Dir(name), 0700))
				check(os.WriteFile(name, []byte(body), 0600))
			}
			first := filepath.Join(root, "a.txt")
			second := filepath.Join(root, "sub", "b.txt")
			write(first, "abc")
			write(second, "def")
			selected := root
			switch reason {
			case "root link", "ancestor link":
				selected = filepath.Join(outside, "link")
				check(os.Symlink(root, selected))
				if reason == "ancestor link" {
					selected = filepath.Join(selected, "sub")
				}
			case "regular root":
				selected = first
			case "directory link":
				check(os.Symlink(outside, filepath.Join(root, "linked")))
			case "file link":
				write(filepath.Join(outside, "target"), "x")
				check(os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "link.bin")))
			case "cycle":
				check(os.Symlink(root, filepath.Join(root, "sub", "loop")))
			case "fifo":
				check(unix.Mkfifo(filepath.Join(root, "pipe.bin"), 0600))
			case "socket":
				listener, err := net.Listen("unix", filepath.Join(root, "socket"))
				check(err)
				defer listener.Close()
			case "unsafe name":
				write(filepath.Join(root, `..\escape.bin`), "")
			case "depth":
				check(os.MkdirAll(filepath.Join(root, strings.Repeat("dir/", files.MaxFolderDepth+1)), 0700))
			case "count":
				write(filepath.Join(root, "c.txt"), "")
			case "per file":
				write(first, "12345")
			case "total":
				write(first, "1234")
			}
			id := t.Name()
			var changed bool
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
				if name == "sub/b.txt" {
					switch reason {
					case "growth":
						write(second, "12345")
						changed = true
					case "cancel":
						filebridge.Cancel(id)
						changed = true
					}
				}
				if reason == "swap directory" && name == "a.txt" {
					check(os.Rename(filepath.Join(root, "sub"), filepath.Join(outside, "original")))
					check(os.Symlink(filepath.Join(outside, "original"), filepath.Join(root, "sub")))
					changed = true
				}
				return pick.Accept(name, mediaType)
			})
			defer filebridge.Release(id)
			fake := newFakePortalRequest(":1.88")
			fake.onOpen = func(req *fakePortalRequest, expected string) {
				uri := url.URL{Scheme: "file", Path: selected}
				req.responses <- portalResponse{Path: expected, HasURIs: true, URIs: []string{uri.String()}}
			}
			dialogs := buildPortalFileDialogs(t.Context(), 3, func(context.Context) (portalRequestClient, error) { return fake, nil })
			defer dialogs.close()
			w := newScreensWithFileDialogs(nativeframe.App{}, scratch, func(work func() func()) { work()() }, nil, dialogs, nil)
			var result nativeui.FileResult
			w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(r nativeui.FileResult) { result = r })
			w.fileWorkers.Wait()
			w.drain()
			want := nativeui.EffectFailed
			if reason == "cancel" {
				want = nativeui.EffectCancelled
			}
			mustErrIf(t, result.Status != want || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil || w.presenting != nil,
				"folder result = %+v, want %s with no handles or pending transfer", result, want)
			mustErrIf(t, (reason == "cancel" || reason == "growth" || reason == "swap directory") && !changed, "did not reach copy")
			checkFolderSnapshots(t, scratch, 0)
		})
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := testGPUWorkspace(ebiten.GraphicsLibraryOpenGL); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("OpenGL workspace rendered and preserved the paused viewport during replay")
	}
	os.Exit(m.Run())
}

func TestNativeControlsReportAnErrorOnLinux(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Host{NativeControls: true, View: func() View { return View{} }}.Run(ctx, nil)
	mustErrIf(t, err == nil || !strings.Contains(err.Error(), "only on Windows"), "Run with NativeControls = %v, want the Windows-only error", err)
}

func TestPickClipboardTool(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		installed []string
		want      string
	}{
		{"wayland prefers wl-clipboard", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xclip"}, "wl-paste"},
		{"wayland without wl-clipboard uses xclip through XWayland", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"xclip"}, "xclip"},
		{"x11 ignores wl-clipboard", map[string]string{"DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xsel"}, "xsel"},
		{"x11 prefers xclip", map[string]string{"DISPLAY": ":0"}, []string{"xclip", "xsel"}, "xclip"},
		{"half of wl-clipboard is not enough", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-paste"}, ""},
		{"no display", map[string]string{}, []string{"xclip"}, ""},
		{"no tool", map[string]string{"DISPLAY": ":0"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			getenv := func(name string) string { return c.env[name] }
			lookPath := func(name string) (string, error) {
				for _, installed := range c.installed {
					if installed == name {
						return "/usr/bin/" + name, nil
					}
				}
				return "", errors.New("not found")
			}
			tool, ok := pickClipboardTool(getenv, lookPath)
			if got := tool.name; got != c.want || ok != (c.want != "") {
				t.Fatalf("picked %q (%v), want %q", got, ok, c.want)
			}
		})
	}
}

func TestScreensDataDirFollowsXDG(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	dir, err := ScreensDataDir("dev.gofastr.notes")
	mustErr(t, err)
	if want := filepath.Join(base, "dev.gofastr.notes"); dir != want {
		t.Fatalf("ScreensDataDir = %q, want %q", dir, want)
	}
}

func TestLinuxPlatformServicesWiring(t *testing.T) {
	if got := platformServices(nil); got.ReadClipboardAsync != nil || got.WriteClipboardAsync != nil || got.OpenURLAsync != nil {
		t.Fatal("platformServices(nil) installed async services without a post callback")
	}
	host := defaultLinuxServiceHost()
	mustErrIf(t, host.getenv == nil || host.lookPath == nil || host.foreground == nil || host.run == nil, "defaultLinuxServiceHost left a required callback nil")
	mustErrIf(t, linuxWindowForeground(), "linuxWindowForeground reported true without a running focused window")
	mustErrIf(t, !platformFileDropsAvailable(), "linux GPU must advertise single-file drops")
}
