package desktop

import (
	"fmt"
	"image"
	"runtime"
	"slices"
	"testing"

	"github.com/ebitengine/purego/objc"
)

// axTestScene lays out a form with a read-only field, a table and tabs.
func axTestScene(t *testing.T, checked bool, selectedRow int) accSnapshot {
	t.Helper()
	content := VStack(8,
		Heading("Notes"),
		HStack(8,
			PushButton("new", Button{Label: "New note", Press: func() {}}),
			PushButton("save", Button{Label: "Save", Disabled: true, Press: func() {}}),
		),
		TextInput("title", Field{Label: "Title", Value: "draft", Change: func(string) {}}),
		TextInput("id", Field{Label: "ID", Value: "n-1", ReadOnly: true}),
		Checkbox("pin", Toggle{Label: "Pin", Checked: checked, Change: func(bool) {}}),
		Status("ready"),
		VirtualTable("table", Table{
			Key: "rows", Columns: []Column{{Title: "Name"}}, Count: 3,
			Cell: func(r, _ int) string { return fmt.Sprintf("row %d", r) }, Select: func(int) {}, Selected: selectedRow,
		}),
	)
	var s scene
	if err := s.set(content); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 600))
	return s.accSnapshot()
}

func axElement(t *testing.T, snap accSnapshot, key string, row int) accElement {
	t.Helper()
	i := snap.accFindByKey(key, row)
	if i < 0 {
		t.Fatalf("no element %s/%d", key, row)
	}
	return snap.Elements[i]
}

func TestAXRolesLabelsAndValues(t *testing.T) {
	snap := axTestScene(t, true, 1)
	cases := []struct {
		key        string
		row        int
		role, sub  string
		label      string
		kind       axValueKind
		text       string
		number     float64
		editable   bool
		pressVerb  string
		selectVerb string
	}{
		{key: "new", row: -1, role: "AXButton", label: "New note", pressVerb: "invoke"},
		{key: "title", row: -1, role: "AXTextField", label: "Title", kind: axStringValue, text: "draft", editable: true},
		{key: "id", row: -1, role: "AXTextField", label: "ID", kind: axStringValue, text: "n-1"},
		{key: "pin", row: -1, role: "AXCheckBox", label: "Pin", kind: axBoolValue, number: 1, pressVerb: "toggle"},
		{key: "table", row: -1, role: "AXTable", label: "Name"},
		{key: "table", row: 1, role: "AXRow", sub: "AXTableRow", label: "row 1", selectVerb: "select"},
	}
	for _, c := range cases {
		e := axElement(t, snap, c.key, c.row)
		if got := axRole(e.Role); got != c.role {
			t.Errorf("%s/%d role = %s, want %s", c.key, c.row, got, c.role)
		}
		if got := axSubrole(e.Role); got != c.sub {
			t.Errorf("%s/%d subrole = %q, want %q", c.key, c.row, got, c.sub)
		}
		if got := axLabel(e); got != c.label {
			t.Errorf("%s/%d label = %q, want %q", c.key, c.row, got, c.label)
		}
		kind, text, number := axValue(e)
		if kind != c.kind || text != c.text || number != c.number {
			t.Errorf("%s/%d value = %d %q %g, want %d %q %g", c.key, c.row, kind, text, number, c.kind, c.text, c.number)
		}
		if got := axEditable(e); got != c.editable {
			t.Errorf("%s/%d editable = %t", c.key, c.row, got)
		}
		item, ok := axPressAction(e)
		if ok != (c.pressVerb != "") || item.verb != c.pressVerb {
			t.Errorf("%s/%d press = %+v %t, want %q", c.key, c.row, item, ok, c.pressVerb)
		}
		item, ok = axSelectAction(e)
		if ok != (c.selectVerb != "") || item.verb != c.selectVerb || (ok && item.row != c.row) {
			t.Errorf("%s/%d select = %+v %t, want %q", c.key, c.row, item, ok, c.selectVerb)
		}
	}
	// Plain text reads as its value, a heading as its title.
	for _, e := range snap.Elements {
		switch e.Role {
		case accHeadingRole:
			if axRole(e.Role) != "AXHeading" || axTitle(e) != "Notes" || axLabel(e) != "" {
				t.Errorf("heading: role %s title %q label %q", axRole(e.Role), axTitle(e), axLabel(e))
			}
		case accStatusRole:
			if kind, text, _ := axValue(e); kind != axStringValue || text != "ready" || axLabel(e) != "" {
				t.Errorf("status: value %d %q label %q", kind, text, axLabel(e))
			}
		}
	}
}

func TestAXPreviewImageRole(t *testing.T) {
	if role := axRole(previewImageElement(t).Role); role != "AXImage" {
		t.Fatalf("AX preview role = %s", role)
	}
}

func TestAXRefusesWhatTheSceneWouldNotKeep(t *testing.T) {
	snap := axTestScene(t, false, 0)
	readOnly := axElement(t, snap, "id", -1)
	editable := axElement(t, snap, "title", -1)
	disabled := axElement(t, snap, "save", -1)
	cases := []struct {
		e       accElement
		sel     string
		allowed bool
		handled bool
	}{
		{editable, "setAccessibilityValue:", true, true},
		{readOnly, "setAccessibilityValue:", false, true},
		{readOnly, "setAccessibilityFocused:", true, true},
		{disabled, "accessibilityPerformPress", false, true},
		{disabled, "setAccessibilityFocused:", false, true},
		{editable, "setAccessibilityLabel:", false, true},
		{editable, "accessibilityPerformShowMenu", false, true},
		{editable, "accessibilityLabel", false, false},
	}
	for _, c := range cases {
		allowed, handled := axAllowed(c.e, c.sel)
		if allowed != c.allowed || handled != c.handled {
			t.Errorf("%s %s: allowed %t handled %t, want %t %t", c.e.Key, c.sel, allowed, handled, c.allowed, c.handled)
		}
	}
}

func TestAXFramesAndHitTesting(t *testing.T) {
	size := image.Pt(800, 600)
	box := image.Rect(10, 20, 110, 50)
	// A Retina view reports points; the scene works in the same points.
	bounds := cgRect{Size: cgSize{W: 800, H: 600}}
	r := axViewRect(box, size, bounds, false)
	if want := (cgRect{Origin: cgPoint{X: 10, Y: 550}, Size: cgSize{W: 100, H: 30}}); r != want {
		t.Fatalf("unflipped rect = %+v, want %+v", r, want)
	}
	if r := axViewRect(box, size, bounds, true); r.Origin.Y != 20 {
		t.Fatalf("flipped rect = %+v", r)
	}
	if p := axScenePoint(cgPoint{X: 15, Y: 575}, size, bounds, false); p != image.Pt(15, 25) {
		t.Fatalf("scene point = %v", p)
	}
	// A view twice the scene's size scales both ways.
	double := cgRect{Size: cgSize{W: 1600, H: 1200}}
	if r := axViewRect(box, size, double, false); r.Size.W != 200 || r.Origin.Y != 1100 {
		t.Fatalf("scaled rect = %+v", r)
	}
	if p := axScenePoint(cgPoint{X: 30, Y: 1150}, size, double, false); p != image.Pt(15, 25) {
		t.Fatalf("scaled scene point = %v", p)
	}

	snap := axTestScene(t, false, 0)
	row := axElement(t, snap, "table", 2)
	center := row.Box.Min.Add(row.Box.Size().Div(2))
	if i := axHit(&snap, center); i < 0 || snap.Elements[i].Role != accRowRole || snap.Elements[i].Row != 2 {
		t.Fatalf("hit at row 2's center = %d", i)
	}
	if i := axHit(&snap, image.Pt(-5, -5)); i != -1 {
		t.Fatalf("hit outside the window = %d", i)
	}
}

func TestAXNotifications(t *testing.T) {
	names := func(notes []axNote, snap accSnapshot) []string {
		var out []string
		for _, n := range notes {
			target := "window"
			if n.Index >= 0 {
				e := snap.Elements[n.Index]
				target = fmt.Sprintf("%s/%d", e.Key, e.Row)
			}
			out = append(out, n.Name+"@"+target+n.Text)
		}
		return out
	}
	prev := axTestScene(t, false, 0)
	if notes := axNotes(&prev, &prev); len(notes) != 0 {
		t.Fatalf("an unchanged snapshot posts %v", names(notes, prev))
	}
	next := axTestScene(t, true, 2)
	got := names(axNotes(&prev, &next), next)
	for _, want := range []string{"AXValueChanged@pin/-1", "AXSelectedRowsChanged@table/-1", "AXSelectedChildrenChanged@table/-1"} {
		if !slices.Contains(got, want) {
			t.Errorf("notifications %v lack %s", got, want)
		}
	}
	if slices.Contains(got, "AXLayoutChanged@window") {
		t.Errorf("a state change posted a layout change: %v", got)
	}

	// A focus move and a status change.
	focused := prev
	focused.Elements = slices.Clone(prev.Elements)
	i := focused.accFindByKey("title", -1)
	focused.Elements[i].Focused, focused.Focus = true, i
	for j := range focused.Elements {
		if focused.Elements[j].Role == accStatusRole {
			focused.Elements[j].Name = "saved"
		}
	}
	notes := axNotes(&prev, &focused)
	if got := names(notes, focused); !slices.Contains(got, "AXFocusedUIElementChanged@title/-1") {
		t.Errorf("focus move posted %v", got)
	}
	if !slices.ContainsFunc(notes, func(n axNote) bool { return n.Name == "AXAnnouncementRequested" && n.Text == "saved" }) {
		t.Errorf("status change posted %v", names(notes, focused))
	}

	// A new element changes the layout.
	var s scene
	if err := s.set(VStack(8, Heading("Notes"))); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 600))
	small := s.accSnapshot()
	if got := names(axNotes(&prev, &small), small); len(got) == 0 || got[0] != "AXLayoutChanged@window" {
		t.Errorf("a structure change posted %v", got)
	}
}

// axSendString calls an Objective-C getter that returns an NSString.
func axSendString(t *testing.T, id objc.ID, sel string) string {
	t.Helper()
	s, _ := axGoString(id.Send(objc.RegisterName(sel)))
	return s
}

// TestAXElementObjects publishes a snapshot to the real Objective-C element
// class without a window, and calls the objects the way AppKit does.
func TestAXElementObjects(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))

	var log []string
	p, err := newAXProvider(0, 0, accActions{
		Invoke:   func(key string) { log = append(log, "invoke:"+key) },
		Toggle:   func(key string) { log = append(log, "toggle:"+key) },
		SetText:  func(key, value string) { log = append(log, "set:"+key+"="+value) },
		Select:   func(key string, row int) { log = append(log, fmt.Sprintf("select:%s/%d", key, row)) },
		SetFocus: func(key string) { log = append(log, "focus:"+key) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.Publish(axTestScene(t, true, 0))
	node := func(key string, row int) objc.ID {
		t.Helper()
		n := p.byKey[accID(key, row)]
		if n == nil || n.id == 0 {
			t.Fatalf("no object for %s/%d", key, row)
		}
		return n.id
	}
	pin, title, id, save, table := node("pin", -1), node("title", -1), node("id", -1), node("save", -1), node("table", -1)

	if got := axSendString(t, pin, "accessibilityRole"); got != "AXCheckBox" {
		t.Errorf("pin role = %q", got)
	}
	if got := axSendString(t, pin, "accessibilityLabel"); got != "Pin" {
		t.Errorf("pin label = %q", got)
	}
	if got := axSendString(t, pin, "accessibilityRoleDescription"); got == "" {
		t.Error("pin has no role description")
	}
	if v := objc.Send[int](pin.Send(selAXValue), objc.RegisterName("intValue")); v != 1 {
		t.Errorf("pin value = %d", v)
	}
	if got := axSendString(t, title, "accessibilityValue"); got != "draft" {
		t.Errorf("title value = %q", got)
	}
	if got := axSendString(t, title, "accessibilityIdentifier"); got != "title" {
		t.Errorf("title identifier = %q", got)
	}
	if objc.Send[bool](save, selAXEnabled) {
		t.Error("the disabled button reports enabled")
	}
	// Only classes of elements that take a setter implement it, since
	// AppKit reports settability from the class.
	for _, c := range []struct {
		key  string
		caps axCaps
	}{{"title", axSetValue | axSetFocused}, {"id", axSetFocused}, {"save", 0}, {"pin", axSetFocused}} {
		n := p.byKey[accID(c.key, -1)]
		if n.caps != c.caps || n.id.Class() != axRuntime.classes[c.caps] {
			t.Errorf("%s caps = %05b class %#x, want %05b class %#x", c.key, n.caps, n.id.Class(), c.caps, axRuntime.classes[c.caps])
		}
	}
	allowed := func(obj objc.ID, sel string) bool {
		return objc.Send[bool](obj, selAXSelectorAllowed, objc.RegisterName(sel))
	}
	if !allowed(title, "setAccessibilityValue:") || allowed(id, "setAccessibilityValue:") {
		t.Error("only the editable field may take a value")
	}
	if allowed(save, "accessibilityPerformPress") || !allowed(pin, "accessibilityPerformPress") {
		t.Error("press must be allowed on the check box and refused on the disabled button")
	}
	if !allowed(title, "accessibilityLabel") {
		t.Error("getters must stay allowed")
	}
	rows := table.Send(selAXRows)
	if n := objc.Send[uint](rows, selCount); n != 3 {
		t.Fatalf("table rows = %d", n)
	}
	if n := objc.Send[uint](table.Send(selAXSelectedRows), selCount); n != 1 {
		t.Errorf("selected rows = %d", n)
	}
	if parent := node("table", 2).Send(selAXParent); parent != table {
		t.Errorf("row parent = %#x, want the table %#x", parent, table)
	}

	// Actions queue until the UI thread drains them; a read-only field
	// and a disabled button refuse theirs.
	if !objc.Send[bool](pin, selAXPress) {
		t.Error("press on the check box returned NO")
	}
	if objc.Send[bool](save, selAXPress) {
		t.Error("press on the disabled button returned YES")
	}
	title.Send(selAXSetValue, axString("typed"))
	id.Send(selAXSetValue, axString("rewritten"))
	title.Send(selAXSetFocused, true)
	node("table", 2).Send(selAXSetSelected, true)
	if len(log) != 0 {
		t.Fatalf("actions ran before the drain: %v", log)
	}
	p.Drain()
	want := []string{"toggle:pin", "set:title=typed", "focus:title", "select:table/2"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("drained %v, want %v", log, want)
	}

	// A republish keeps objects whose element stays and retires the rest.
	var s scene
	if err := s.set(VStack(8, Checkbox("pin", Toggle{Label: "Pin", Change: func(bool) {}}))); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 600))
	p.Publish(s.accSnapshot())
	if n := p.byKey[accID("pin", -1)]; n.id != pin || n.caps != axSetFocused {
		t.Error("the check box got a new object")
	}
	if _, ok := axNodes.Load(title); ok {
		t.Error("the removed field's object is still registered")
	}
	if v := objc.Send[int](pin.Send(selAXValue), objc.RegisterName("intValue")); v != 0 {
		t.Errorf("pin value after republish = %d", v)
	}

	// A field that turns read-only keeps its object and loses its setter.
	field := func(readOnly bool) accSnapshot {
		var s scene
		if err := s.set(VStack(8, TextInput("title", Field{Label: "Title", ReadOnly: readOnly, Change: func(string) {}}))); err != nil {
			t.Fatal(err)
		}
		s.layout(image.Pt(400, 600))
		return s.accSnapshot()
	}
	p.Publish(field(false))
	before := p.byKey[accID("title", -1)]
	p.Publish(field(true))
	after := p.byKey[accID("title", -1)]
	if after.id != before.id || after.caps&axSetValue != 0 || after.id.Class() != axRuntime.classes[after.caps] {
		t.Errorf("read-only field: id %#x -> %#x, caps %05b, class %#x", before.id, after.id, after.caps, after.id.Class())
	}
}

func TestAXButtonFrameMatchesDrawnControl(t *testing.T) {
	// A button beside a tall text area gets a tall layout cell; its frame is
	// the control drawn in the middle of it.
	var s scene
	if err := s.set(HStack(8,
		PushButton("go", Button{Label: "Go", Press: func() {}}),
		TextArea("notes", Field{Label: "Notes", Change: func(string) {}}),
	)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	item, _ := s.find("go")
	e := axElement(t, s.accSnapshot(), "go", -1)
	if e.Box != item.controlBox() || e.Box.Dy() >= item.box.Dy() {
		t.Fatalf("button frame %v, drawn control %v, cell %v", e.Box, item.controlBox(), item.box)
	}
}

// A point on an open menu finds the menu item, even over a control that
// comes after the menu's button in the scene.
func TestAXHitPrefersOpenMenu(t *testing.T) {
	snap := accSnapshot{
		Size:  image.Pt(400, 300),
		Focus: -1,
		Elements: []accElement{
			{Key: "more", Row: -1, Role: accMenuButtonRole, Enabled: true, Expanded: true, Box: image.Rect(300, 10, 380, 40), Parent: -1},
			{Key: "more", Row: -2, Role: accMenuRole, Enabled: true, Box: image.Rect(220, 44, 380, 108), Parent: 0},
			{Key: "more", Row: 0, Role: accMenuItemRole, Name: "Export", Enabled: true, Box: image.Rect(220, 44, 380, 76), Parent: 1},
			{Key: "more", Row: 1, Role: accMenuItemRole, Name: "Delete", Enabled: true, Box: image.Rect(220, 76, 380, 108), Parent: 1},
			{Key: "body", Row: -1, Role: accAreaRole, Enabled: true, Box: image.Rect(0, 40, 400, 300), Parent: -1},
		},
	}
	if i := axHit(&snap, image.Pt(300, 90)); i != 3 {
		t.Errorf("point on Delete hit %d, want 3", i)
	}
	if i := axHit(&snap, image.Pt(50, 200)); i != 4 {
		t.Errorf("point beside the menu hit %d, want the body 4", i)
	}
}
