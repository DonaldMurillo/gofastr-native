package nativeui

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// viewPatchHarness opens /v on a runtime whose screen comes from render. With
// patch false the renderer does not offer view-patch/v1.
type viewPatchHarness struct {
	t          *testing.T
	rt         *Runtime
	connection string
	opened     Reply
}

func newViewPatchHarness(t *testing.T, patch bool, render func() Screen, defs ...extension.Definition) *viewPatchHarness {
	t.Helper()
	app, err := NewWithExtensions("/v", defs, Route{
		Path:    "/v",
		Screen:  func(context.Context, Request) (Screen, error) { return render(), nil },
		Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) { return Result{}, nil }},
	}, Route{
		Path:   "/locked",
		Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Locked", Text: "Locked"}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := map[Capability]Support{
		CapabilityNavigation: SupportAvailable,
		CapabilityEditor:     SupportAvailable,
		CapabilityView:       SupportAvailable,
		CapabilityPrivacy:    SupportAvailable,
	}
	if patch {
		capabilities[CapabilityViewPatch] = SupportAvailable
	}
	for _, def := range defs {
		capabilities[Capability(def.Manifest.Name)] = SupportAvailable
	}
	hello := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: ProtocolVersion, Renderer: "uikit", Capabilities: capabilities,
	}})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/v"})
	if opened.Error != nil || opened.Screen == nil {
		t.Fatalf("open: %+v", opened)
	}
	return &viewPatchHarness{t: t, rt: rt, connection: hello.Connection, opened: opened}
}

func (h *viewPatchHarness) send(kind string, viewRevision uint64) Reply {
	return h.rt.Handle(h.t.Context(), Command{
		Version:      ProtocolVersion,
		Kind:         kind,
		Connection:   h.connection,
		Instance:     h.opened.Instance,
		Revision:     h.opened.Revision,
		ViewRevision: viewRevision,
	})
}

func listView(items ...string) *View {
	children := make([]View, 0, len(items))
	for _, item := range items {
		children = append(children, ButtonNode(item, "pick", map[string]string{"item": item}).WithID(item))
	}
	root := VStack(4, children...).WithID("root")
	return &root
}

// A render-screen reply that the renderer dropped must not leave the server
// baseline at the revision the renderer still shows: the next refresh-view at
// that revision would otherwise be diffed against a tree it never mounted.
func TestRenderScreenAdvancesViewRevisionWithItsBaseline(t *testing.T) {
	items := []string{"x", "y"}
	h := newViewPatchHarness(t, true, func() Screen { return Screen{Title: "List", View: listView(items...)} })
	if h.opened.ViewRevision == 0 {
		t.Fatalf("open returned no view revision: %+v", h.opened)
	}

	items = []string{"x"}
	rendered := h.send("render-screen", h.opened.ViewRevision)
	if rendered.Error != nil || rendered.Screen == nil || rendered.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("render-screen did not return a new baseline revision: %+v", rendered)
	}

	// The renderer dropped that reply and still shows [x, y] at the opened
	// revision. It must get a full snapshot, not a patch against [x].
	items = []string{"x", "z"}
	stale := h.send("refresh-view", h.opened.ViewRevision)
	if stale.Error != nil || stale.ViewPatch != nil || stale.Screen == nil || stale.Screen.View == nil {
		t.Fatalf("stale renderer received a patch for a baseline it never mounted: %+v", stale)
	}
	if got := len(stale.Screen.View.Children); got != 2 || stale.Screen.View.Children[1].ID != "z" {
		t.Fatalf("snapshot children = %+v, want [x z]", stale.Screen.View.Children)
	}
}

// A renderer that never negotiated view-patch/v1 always gets a full screen,
// even when the revision it sends happens to match the session's.
func TestRefreshViewWithoutViewPatchCapabilitySendsFullScreen(t *testing.T) {
	items := []string{"x", "y"}
	h := newViewPatchHarness(t, false, func() Screen { return Screen{Title: "List", View: listView(items...)} })
	if h.opened.ViewRevision != 0 {
		t.Fatalf("open returned a view revision without view-patch/v1: %+v", h.opened)
	}
	// render-screen stores the baseline and moves the session revision to 1,
	// but does not report it to this renderer.
	rendered := h.send("render-screen", 0)
	if rendered.Error != nil || rendered.ViewRevision != 0 {
		t.Fatalf("render-screen reported a view revision without view-patch/v1: %+v", rendered)
	}
	items = []string{"x", "z"}
	reply := h.send("refresh-view", 1)
	if reply.Error != nil || reply.ViewPatch != nil || reply.Screen == nil || !reply.Changed {
		t.Fatalf("refresh-view without view-patch/v1 sent %+v, want a full screen", reply)
	}
}

// refresh-view must not send the fields of an editor the route now renders;
// the renderer navigates to it instead.
func TestRefreshViewRedactsANewEditor(t *testing.T) {
	editor := false
	h := newViewPatchHarness(t, true, func() Screen {
		if editor {
			return Screen{Title: "Edit", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text", Value: "private body"}}}}
		}
		return Screen{Title: "List", View: listView("x")}
	})
	editor = true
	reply := h.send("refresh-view", h.opened.ViewRevision)
	if reply.Error != nil || reply.Screen == nil || reply.Screen.Form == nil || len(reply.Screen.Form.Fields) != 0 ||
		reply.Screen.Title != "" || reply.ViewPatch != nil {
		t.Fatalf("refresh-view exposed the new editor: %+v", reply.Screen)
	}
}

// A view screen that becomes protected, or a session that holds an editor,
// must be opened again rather than refreshed in place.
func TestRefreshViewRefusesEditorSessionsAndProtectionChanges(t *testing.T) {
	t.Run("protection", func(t *testing.T) {
		protected := false
		h := newViewPatchHarness(t, true, func() Screen {
			screen := Screen{Title: "List", View: listView("x")}
			if protected {
				screen.Protection = &ScreenProtection{LockRoute: "/locked"}
			}
			return screen
		})
		protected = true
		reply := h.send("refresh-view", h.opened.ViewRevision)
		if reply.Error == nil || reply.Error.Code != "stale" || reply.Screen != nil || reply.ViewPatch != nil {
			t.Fatalf("refresh-view crossed a protection change: %+v", reply)
		}
	})
	t.Run("editor session", func(t *testing.T) {
		editor := true
		h := newViewPatchHarness(t, true, func() Screen {
			if editor {
				return Screen{Title: "Edit", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text"}}}}
			}
			return Screen{Title: "List", View: listView("x")}
		})
		editor = false
		reply := h.send("refresh-view", h.opened.ViewRevision)
		if reply.Error == nil || reply.Error.Code != "stale" || reply.Screen != nil || reply.ViewPatch != nil {
			t.Fatalf("refresh-view replaced an editor session in place: %+v", reply)
		}
	})
}

// When only the slotted components change, refresh-view sends an empty patch
// with the new components and marks them updated.
func TestRefreshViewSendsComponentOnlyChanges(t *testing.T) {
	payload := `{"n":1}`
	h := newViewPatchHarness(t, true, func() Screen {
		root := VStack(4, TextNode("Title", nil).WithID("t"), SlotNode("w")).WithID("root")
		return Screen{
			Title:      "Widget",
			View:       &root,
			Components: []extension.Component{{ID: "w", Name: "example.widget/v1", Payload: payload}},
		}
	}, testViewComponentDef())
	payload = `{"n":2}`
	reply := h.send("refresh-view", h.opened.ViewRevision)
	if reply.Error != nil || !reply.Changed || reply.Screen != nil || reply.ViewPatch == nil || len(reply.ViewPatch.Ops) != 0 {
		t.Fatalf("component-only change did not produce an empty patch: %+v", reply)
	}
	if !reply.ComponentsUpdated || len(reply.Components) != 1 || reply.Components[0].Payload != `{"n":2}` {
		t.Fatalf("component-only change did not send the new components: updated=%v components=%+v", reply.ComponentsUpdated, reply.Components)
	}
	if reply.ViewPatch.BaseRevision != h.opened.ViewRevision || reply.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("component-only patch has wrong revisions: %+v", reply)
	}
}

// A view change larger than the patch budget is sent as a full screen. It must
// never become an empty patch that leaves the renderer on the old tree.
func TestRefreshViewSendsFullScreenWhenPatchExceedsBudget(t *testing.T) {
	prefix := "old"
	h := newViewPatchHarness(t, true, func() Screen {
		children := make([]View, 0, maxViewPatchOps+8)
		for i := range maxViewPatchOps + 8 {
			children = append(children, TextNode(fmt.Sprintf("%s-%d", prefix, i), nil).WithID(fmt.Sprintf("n-%d", i)))
		}
		root := VStack(0, children...).WithID("root")
		return Screen{Title: "Big", View: &root}
	})
	prefix = "new"
	reply := h.send("refresh-view", h.opened.ViewRevision)
	if reply.Error != nil || !reply.Changed || reply.ViewPatch != nil || reply.Screen == nil || reply.Screen.View == nil ||
		reply.Screen.View.Children[0].Text != "new-0" {
		t.Fatalf("over-budget refresh did not send the full screen: changed=%v patch=%v screen=%v", reply.Changed, reply.ViewPatch != nil, reply.Screen != nil)
	}
	if reply.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("over-budget snapshot did not advance the view revision: %+v", reply)
	}
}

// A node whose shape a renderer builds differently is replaced, not patched.
func TestDiffViewReplacesNodesThatCannotBePatchedInPlace(t *testing.T) {
	opacity := 0.5
	axisRow := VStack(4, TextNode("a", nil))
	axisRow.Axis = "horizontal"
	tap := &ViewGestures{OnTap: &ViewAction{Action: "tap"}}
	for _, tc := range []struct {
		name       string
		prev, next View
	}{
		{"kind", TextNode("Same", nil).WithID("n"), BadgeNode("Same", nil, nil).WithID("n")},
		{"id", TextNode("Same", nil).WithID("a"), TextNode("Same", nil).WithID("b")},
		{"component", SlotNode("one"), SlotNode("two")},
		{"axis", VStack(4, TextNode("a", nil)), axisRow},
		{"safe area", Box(TextNode("a", nil)).WithStyle(ViewStyle{SafeArea: false, Opacity: &opacity}),
			Box(TextNode("a", nil)).WithStyle(ViewStyle{SafeArea: true, Opacity: &opacity})},
		{"style wrapper", TextNode("a", nil), TextNode("a", nil).WithStyle(ViewStyle{Opacity: &opacity})},
		{"gesture wrapper", TextNode("a", nil), withGestures(TextNode("a", nil), tap)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The unkeyed sibling keeps the children positional.
			prev := VStack(4, tc.prev, TextNode("pad", nil)).WithID("root")
			next := VStack(4, tc.next, TextNode("pad", nil)).WithID("root")
			patch, changed := DiffView(&prev, &next)
			if !changed || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "replace" ||
				!reflect.DeepEqual(patch.Ops[0].Path, []int{0}) {
				t.Fatalf("expected one replace at [0], got %+v", patch)
			}
			applied, err := ApplyViewPatch(&prev, patch)
			if err != nil || !reflect.DeepEqual(*applied, next) {
				t.Fatalf("replace did not produce the next tree: %v\n%+v", err, applied)
			}
		})
	}
}

func withGestures(v View, g *ViewGestures) View {
	v.Gestures = g
	return v
}

// An accessibility identifier change alone is a change, and the patch carries it.
func TestDiffViewPatchesAccessibilityIdentifier(t *testing.T) {
	prev := VStack(4, TextNode("a", nil).WithID("n")).WithID("root")
	next := VStack(4, TextNode("a", nil).WithID("n")).WithID("root")
	next.Children[0].AccessibilityID = "row.a"
	patch, changed := DiffView(&prev, &next)
	if !changed || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "set-accessibility" || patch.Ops[0].AccessibilityID != "row.a" {
		t.Fatalf("accessibility identifier change was not patched: changed=%v patch=%+v", changed, patch)
	}
}

// Keyed reconciliation needs unique, non-empty IDs on both sides. Otherwise
// children are matched by position, and the result still equals the next tree.
func TestDiffViewKeysOnlyUniqueNonEmptyIDs(t *testing.T) {
	text := func(label, id string) View { return TextNode(label, nil).WithID(id) }
	for _, tc := range []struct {
		name       string
		prev, next []View
	}{
		{"duplicate next", []View{text("a", "a"), text("b", "b")}, []View{text("b", "b"), text("b2", "b")}},
		{"duplicate prev", []View{text("a", "k"), text("b", "k"), text("c", "c")}, []View{text("c", "c"), text("a", "k")}},
		{"empty id", []View{text("x", ""), text("y", "k")}, []View{text("y", "k"), text("z", "")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := VStack(4, tc.prev...).WithID("root")
			next := VStack(4, tc.next...).WithID("root")
			patch, changed := DiffView(&prev, &next)
			if !changed || patch == nil {
				t.Fatalf("expected a patch, got changed=%v", changed)
			}
			for _, op := range patch.Ops {
				if op.Op == "reorder" {
					t.Fatalf("children without unique non-empty IDs were reordered by key: %+v", patch.Ops)
				}
			}
			applied, err := ApplyViewPatch(&prev, patch)
			if err != nil || !reflect.DeepEqual(*applied, next) {
				t.Fatalf("patch did not produce the next tree: %v\ngot  %+v\nwant %+v", err, applied, next)
			}
		})
	}
}

func TestApplyViewPatchRejectsNilBaseNegativePathAndMissingDisabled(t *testing.T) {
	if view, err := ApplyViewPatch(nil, &ViewPatch{}); err == nil || view != nil {
		t.Fatalf("nil base returned view=%+v err=%v", view, err)
	}
	base := Box(TextNode("First", nil), TextNode("Second", nil))
	for _, op := range []ViewPatchOp{
		{Op: "set-text", Path: []int{-1}, Text: "Negative"},
		{Op: "set-disabled", Path: []int{0}},
	} {
		if view, err := ApplyViewPatch(&base, &ViewPatch{Ops: []ViewPatchOp{op}}); err == nil || view != nil {
			t.Fatalf("%+v returned view=%+v err=%v", op, view, err)
		}
	}
}
