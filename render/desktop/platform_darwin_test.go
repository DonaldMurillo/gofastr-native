package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

func axTestScene(t *testing.T, checked bool, selectedRow int) accSnapshot {
	t.Helper()
	content := VStack(8, Heading("Notes"), HStack(8, PushButton("new", Button{Label: "New note", Press: func() {}}),
		PushButton("save", Button{Label: "Save", Disabled: true, Press: func() {}}),
	),
		TextInput("title", Field{Label: "Title", Value: "draft", Change: func(string) {}}),
		TextInput("password", Field{Label: "Password", Value: "secret", secure: true, Change: func(string) {}}),
		TextInput("id", Field{Label: "ID", Value: "n-1", ReadOnly: true}),
		Checkbox("pin", Toggle{Label: "Pin", Checked: checked, Change: func(bool) {}}),
		Slider("gain", Range{Label: "Gain", Min: -12, Max: 12, Step: 3, Value: 0, Change: func(float64) {}}),
		Status("ready"),
		VirtualTable("table", Table{
			Key: "rows", Columns: []Column{{Title: "Name"}}, Count: 3,
			Cell: func(r, _ int) string { return fmt.Sprintf("row %d", r) }, Select: func(int) {}, Selected: selectedRow,
		}),
	)
	var s scene
	mustErr(t, s.set(content))
	s.layout(image.Pt(400, 600))
	return s.accSnapshot()
}

func axElement(t *testing.T, snap accSnapshot, key string, row int) accElement {
	t.Helper()
	i := snap.accFindByKey(key, row)
	mustErrIf(t, i < 0, "no element %s/%d", key, row)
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
		{key: "password", row: -1, role: "AXTextField", sub: "AXSecureTextField", label: "Password", kind: axNoValue},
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
		if got := axSubrole(e); got != c.sub {
			t.Errorf("%s/%d subrole = %q, want %q", c.key, c.row, got, c.sub)
		}
		if got := axLabel(e); got != c.label {
			t.Errorf("%s/%d label = %q, want %q", c.key, c.row, got, c.label)
		}
		kind, text, number := axValue(e)
		mustErrLogIf(t, kind != c.kind || text != c.text || number != c.number, "%s/%d value = %d %q %g, want %d %q %g", c.key, c.row, kind, text, number, c.kind, c.text, c.number)
		if got := axEditable(e); got != c.editable {
			t.Errorf("%s/%d editable = %t", c.key, c.row, got)
		}
		item, ok := axPressAction(e)
		mustErrLogIf(t, ok != (c.pressVerb != "") || item.verb != c.pressVerb, "%s/%d press = %+v %t, want %q", c.key, c.row, item, ok, c.pressVerb)
		item, ok = axSelectAction(e)
		mustErrLogIf(t, ok != (c.selectVerb != "") || item.verb != c.selectVerb || (ok && item.row != c.row), "%s/%d select = %+v %t, want %q", c.key, c.row, item, ok, c.selectVerb)
	}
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

func TestAXProgressValue(t *testing.T) {
	e := accElement{Role: accProgressRole, Enabled: true, ReadOnly: true, RangeValue: 3, Max: 8}
	kind, _, value := axValue(e)
	if axRole(e.Role) != "AXProgressIndicator" || kind != axNumberValue || value != 3 || axEditable(e) {
		t.Fatal("expected read-only progress indicator with numeric value")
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
		{accElement{Role: accSliderRole, Value: "3"}, "accessibilityPerformIncrement", false, true},
		{accElement{Role: accProgressRole, Enabled: true}, "accessibilityPerformDecrement", false, true},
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
		mustErrLogIf(t, !slices.Contains(got, want), "notifications %v lack %s", got, want)
	}
	mustErrLogIf(t, slices.Contains(got, "AXLayoutChanged@window"), "a state change posted a layout change: %v", got)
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
	mustErr(t, s.set(VStack(8, Heading("Notes"))))
	s.layout(image.Pt(400, 600))
	small := s.accSnapshot()
	if got := names(axNotes(&prev, &small), small); len(got) == 0 || got[0] != "AXLayoutChanged@window" {
		t.Errorf("a structure change posted %v", got)
	}
}

func axSendString(t *testing.T, id objc.ID, sel string) string {
	t.Helper()
	s, _ := axGoString(id.Send(objc.RegisterName(sel)))
	return s
}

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
		SetRange: func(key string, v float64) { log = append(log, fmt.Sprintf("range:%s=%g", key, v)) },
	})
	mustErr(t, err)
	defer p.Close()
	p.Publish(axTestScene(t, true, 0))
	node := func(key string, row int) objc.ID {
		t.Helper()
		n := p.byKey[accID(key, row)]
		mustErrIf(t, n == nil || n.id == 0, "no object for %s/%d", key, row)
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
	mustErrLogIf(t, objc.Send[bool](save, selAXEnabled), "the disabled button reports enabled")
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
	mustErrLogIf(t, !allowed(title, "setAccessibilityValue:") || allowed(id, "setAccessibilityValue:"), "only the editable field may take a value")
	mustErrLogIf(t, allowed(save, "accessibilityPerformPress") || !allowed(pin, "accessibilityPerformPress"),
		"press must be allowed on the check box and refused on the disabled button")
	mustErrLogIf(t, !allowed(title, "accessibilityLabel"), "getters must stay allowed")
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
	mustErrLogIf(t, !objc.Send[bool](pin, selAXPress), "press on the check box returned NO")
	mustErrLogIf(t, objc.Send[bool](save, selAXPress), "press on the disabled button returned YES")
	title.Send(selAXSetValue, axString("typed"))
	id.Send(selAXSetValue, axString("rewritten"))
	title.Send(selAXSetFocused, true)
	node("table", 2).Send(selAXSetSelected, true)
	gain := node("gain", -1)
	for _, sel := range []objc.SEL{selAXIncrement, selAXDecrement} {
		mustErrIf(t, !objc.Send[bool](gain, selAXSelectorAllowed, sel) || !objc.Send[bool](gain, sel), "slider action refused")
	}
	mustErrIf(t, len(log) != 0, "actions ran before the drain: %v", log)
	p.Drain()
	want := []string{"toggle:pin", "set:title=typed", "focus:title", "select:table/2", "range:gain=3", "range:gain=-3"}
	mustErrIf(t, fmt.Sprint(log) != fmt.Sprint(want), "drained %v, want %v", log, want)
	// A republish keeps objects whose element stays and retires the rest.
	var s scene
	mustErr(t, s.set(VStack(8, Checkbox("pin", Toggle{Label: "Pin", Change: func(bool) {}}))))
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
	field := func(readOnly bool) accSnapshot {
		var s scene
		mustErr(t, s.set(VStack(8, TextInput("title", Field{Label: "Title", ReadOnly: readOnly, Change: func(string) {}}))))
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
	mustErr(t, s.set(HStack(8, PushButton("go", Button{Label: "Go", Press: func() {}}), TextArea("notes", Field{Label: "Notes", Change: func(string) {}}))))
	s.layout(image.Pt(400, 300))
	item, _ := s.find("go")
	e := axElement(t, s.accSnapshot(), "go", -1)
	if e.Box != item.controlBox() || e.Box.Dy() >= item.box.Dy() {
		t.Fatalf("button frame %v, drawn control %v, cell %v", e.Box, item.controlBox(), item.box)
	}
}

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

func TestDarwinServiceWiring(t *testing.T) {
	info, err := os.Stat(macOpenPath)
	mustErrf(t, err, "%s missing on macOS", macOpenPath)
	if info.IsDir() || info.Mode()&0o111 == 0 {
		t.Fatalf("%s is not executable: mode=%v", macOpenPath, info.Mode())
	}
	services := platformServices(nil)
	mustErrIf(t, services.ReadClipboardAsync == nil || services.WriteClipboardAsync == nil || services.OpenURLAsync == nil ||
		services.ShareText == nil || services.ShareFiles == nil,
		"darwin platformServices must wire async clipboard read/write, open-url, and sharing")
	mustErrIf(t, services.ReadClipboard != nil || services.WriteClipboard != nil || services.ReadClipboardImage != nil || services.WriteClipboardImage != nil ||
		services.OpenURL != nil || services.ShareStreamFiles != nil || services.PrintPDF != nil || services.RecognizeText != nil,
		"darwin platformServices advertised unexpected synchronous or unimplemented services")
	mustErrIf(t, !platformFileDropsAvailable(), "darwin GPU must advertise single-file drops")
	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.example.editor",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	w := newScreensWithFileDialogs(app, t.TempDir(), func(work func() func()) { work()() }, nil, platformFileDialogs(t.Context()), nil)
	w.services = platformServices(w.post)
	w.view()
	defer w.controller.Shutdown()
	mustErrIf(t, hello == nil || hello.Renderer != ScreensRenderer, "unexpected hello: %+v", hello)
	if hello.Capabilities[nativeui.CapabilityFiles] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityFiles], []string{nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation}) {
		t.Fatalf("unexpected files advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	if hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) {
		t.Fatalf("unexpected clipboard advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	if hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("unexpected open-url advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	if hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareText, sharing.ShareFiles}) {
		t.Fatalf("unexpected sharing advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	for _, unexpected := range []nativeui.Capability{nativeui.CapabilityPrint, nativeui.CapabilityOCR, nativeui.CapabilitySecondaryWindows} {
		mustErrIf(t, hello.Capabilities[unexpected] == nativeui.SupportAvailable, "darwin gpu unexpectedly advertised %s", unexpected)
	}
}

func TestDarwinClipboardSkipsPromisedDataBeforeNativeFetch(t *testing.T) {
	api := darwinPasteboardAPI{
		count: func(_ uintptr, count *int) int32 {
			*count = 1
			return 0
		},
		item: func(_ uintptr, _ int, item *uintptr) int32 {
			*item = 1
			return 0
		},
		flags: func(_, _ uintptr, _ objc.ID, flags *uint32) int32 {
			*flags = pasteboardPromised
			return 0
		},
		copyData: func(_, _ uintptr, _ objc.ID, _ *objc.ID) int32 {
			t.Error("read entered the native data fetch for an unfulfilled promise")
			return -1
		},
	}
	if data, err := readDarwinPasteboardText(t.Context(), api, 1, 1); len(data) != 0 || err == nil {
		t.Fatalf("read returned %d bytes and error %v for promised data", len(data), err)
	}
}

func TestDarwinMacServiceClipboardNeverInfersPasteboardType(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(selNewAutoreleasePool)
	defer pool.Send(selDrainPool)
	board := objc.ID(objc.GetClass("NSPasteboard")).Send(objc.RegisterName("pasteboardWithUniqueName"))
	mustErrIf(t, board == 0, "could not create a private pasteboard")
	defer board.Send(objc.RegisterName("releaseGlobally"))
	name, ok := axGoString(board.Send(objc.RegisterName("name")))
	mustErrIf(t, !ok || name == "", "could not name the private pasteboard")
	pasteboard := darwinPasteboard(name)
	services := (macServiceHost{
		isForeground: func() bool { return true },
		readText:     pasteboard.readText, writeText: pasteboard.writeText,
	}).services()
	ctx := context.Background()
	read := func() nativeui.ServiceResult {
		return awaitMacService(t, func(answer func(nativeui.ServiceResult)) { services.ReadClipboardAsync(ctx, answer) })
	}
	write := func(text string) nativeui.ServiceResult {
		return awaitMacService(t, func(answer func(nativeui.ServiceResult)) { services.WriteClipboardAsync(ctx, text, answer) })
	}
	const rtf = "{\\rtf1 plain text with an RTF header}"
	const eps = "%!PS-Adobe-3.0 EPSF-3.0\nplain text with an EPS header"
	for _, rich := range []struct{ kind, text string }{
		{"public.rtf", rtf},
		{"com.adobe.encapsulated-postscript", eps},
	} {
		board.Send(objc.RegisterName("clearContents"))
		mustErrIf(t, !objc.Send[bool](board, objc.RegisterName("setString:forType:"), axString(rich.text), axString(rich.kind)), "could not seed %q on the private pasteboard", rich.kind)
		if got := read(); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
			t.Fatalf("%q clipboard returned %s with clipboard payload %t", rich.kind, got.Status, got.Clipboard != nil)
		}
	}
	for _, text := range []string{rtf, eps, "\ufeff雪 🖇\nplain text"} {
		if got := write(text); got.Status != nativeui.EffectCompleted || got.Clipboard != nil {
			t.Fatalf("plain-text write: %+v", got)
		}
		item := board.Send(objc.RegisterName("pasteboardItems")).Send(selObjectAtIndex, 0)
		for _, richType := range []string{"public.rtf", "com.adobe.encapsulated-postscript"} {
			mustErrIf(t, item.Send(objc.RegisterName("dataForType:"), axString(richType)) != 0, "pasteboard item published %q", richType)
		}
		if got := read(); got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != text {
			t.Fatalf("plain-text read after writing %q: %+v", text, got)
		}
	}
	if got := write(""); got.Status != nativeui.EffectCompleted {
		t.Fatalf("clear did not complete: %s", got.Status)
	}
	items := board.Send(objc.RegisterName("pasteboardItems"))
	if count := objc.Send[uint](items, selCount); count != 0 {
		t.Fatalf("clear left %d pasteboard items", count)
	}
	if got := read(); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
		t.Fatalf("clear left readable clipboard text: status=%s, payload=%t", got.Status, got.Clipboard != nil)
	}
	externalText := strings.Repeat("é", sharing.MaxTextBytes/2)
	for _, text := range []string{externalText, externalText + "a"} {
		board.Send(objc.RegisterName("clearContents"))
		mustErrIf(t, !objc.Send[bool](board, objc.RegisterName("setString:forType:"), axString(text), axString("public.utf8-plain-text")),
			"could not seed plain text on the private pasteboard")
		got := read()
		if len(text) == sharing.MaxTextBytes {
			mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != text,
				"read at the byte limit: status=%s, payload=%t", got.Status, got.Clipboard != nil)
		} else if got.Status != nativeui.EffectFailed || got.Clipboard != nil {
			t.Fatalf("read above the byte limit: status=%s, payload=%t", got.Status, got.Clipboard != nil)
		}
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := testGPUWorkspace(ebiten.GraphicsLibraryMetal); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Metal workspace rendered and preserved the paused viewport during replay")
	}
	os.Exit(m.Run())
}

func TestNativeControlsReportAnErrorOnMacOS(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Host{NativeControls: true, View: func() View { return View{} }}.Run(ctx, nil)
	mustErrIf(t, err == nil || !strings.Contains(err.Error(), "only on Windows"), "Run with NativeControls = %v, want the Windows-only error", err)
}

func TestClipboardCommandsUseUTF8(t *testing.T) {
	t.Setenv("LANG", "C")
	env := clipboardEnv()
	if last := env[len(env)-1]; last != "LANG=en_US.UTF-8" {
		t.Fatalf("last variable %q: pbcopy and pbpaste would not use UTF-8", last)
	}
}

func TestDarwinTitlebarNilWindowSafe(t *testing.T) {
	if got := applyDarwinTitlebarOnWindow(0, true); got != (nativeui.TitlebarInsets{}) {
		t.Fatalf("nil window insets = %+v", got)
	}
	if got := darwinTitlebarInsetsOnWindow(0, true); got != (nativeui.TitlebarInsets{}) {
		t.Fatalf("nil window query = %+v", got)
	}
}

func TestDarwinFilesShareAndMenuNilSafety(t *testing.T) {
	if p, ok := darwinFileURLPath(0); ok || p != "" {
		t.Fatalf("darwinFileURLPath(0) = (%q, %v)", p, ok)
	}
	if paths, status := darwinPanelURLs(0); len(paths) != 0 || status != nativeui.EffectFailed {
		t.Fatalf("darwinPanelURLs(0) = (%v, %s)", paths, status)
	}
	anchor, edge := darwinShareAnchor(cgRect{Origin: cgPoint{X: 10, Y: 20}, Size: cgSize{W: 100, H: 40}}, false)
	mustErrIf(t, anchor.Origin.X != 60 || anchor.Origin.Y != 60 || edge != nsRectEdgeMinY, "unflipped anchor = (%+v, %d)", anchor, edge)
	anchor, edge = darwinShareAnchor(cgRect{Origin: cgPoint{X: 10, Y: 20}, Size: cgSize{W: 100, H: 40}}, true)
	mustErrIf(t, anchor.Origin.X != 60 || anchor.Origin.Y != 20 || edge != nsRectEdgeMaxY, "flipped anchor = (%+v, %d)", anchor, edge)
	applyDarwinPanelExtensions(0, []string{"txt"})
}
