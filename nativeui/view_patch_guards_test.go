package nativeui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

type viewPatchHarness struct {
	t          *testing.T
	rt         *Runtime
	connection string
	opened     Reply
}

func newViewPatchHarness(t *testing.T, patch bool, render func() Screen, defs ...extension.Definition) *viewPatchHarness {
	t.Helper()
	app, err := NewWithExtensions("/v", defs,
		Route{Path: "/v", Screen: func(context.Context, Request) (Screen, error) { return render(), nil }, Actions: map[string]Handle{"pick": func(context.Context, Request) (Result, error) { return Result{}, nil }}},
		Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Locked", Text: "Locked"}, nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityView: SupportAvailable, CapabilityPrivacy: SupportAvailable}
	if patch {
		caps[CapabilityViewPatch] = SupportAvailable
	}
	for _, def := range defs {
		caps[Capability(def.Manifest.Name)] = SupportAvailable
	}
	hello := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: ProtocolVersion, Renderer: "uikit", Capabilities: caps}})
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
	return h.rt.Handle(h.t.Context(), Command{Version: ProtocolVersion, Kind: kind, Connection: h.connection, Instance: h.opened.Instance, Revision: h.opened.Revision, ViewRevision: viewRevision})
}

func listView(items ...string) *View {
	children := make([]View, 0, len(items))
	for _, item := range items {
		children = append(children, ButtonNode(item, "pick", map[string]string{"item": item}).WithID(item))
	}
	root := VStack(4, children...).WithID("root")
	return &root
}

func TestRenderScreenAdvancesViewRevisionWithItsBaseline(t *testing.T) {
	items := []string{"x", "y"}
	h := newViewPatchHarness(t, true, func() Screen { return Screen{Title: "List", View: listView(items...)} })
	if h.opened.ViewRevision == 0 {
		t.Fatalf("open returned no view revision: %+v", h.opened)
	}
	items = []string{"x"}
	if r := h.send("render-screen", h.opened.ViewRevision); r.Error != nil || r.Screen == nil || r.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("render-screen did not return a new baseline revision: %+v", r)
	}
	items = []string{"x", "z"}
	stale := h.send("refresh-view", h.opened.ViewRevision)
	if stale.Error != nil || stale.ViewPatch != nil || stale.Screen == nil || stale.Screen.View == nil || len(stale.Screen.View.Children) != 2 || stale.Screen.View.Children[1].ID != "z" {
		t.Fatalf("stale renderer received wrong reply: %+v", stale)
	}
}

func TestRefreshViewWithoutViewPatchCapabilitySendsFullScreen(t *testing.T) {
	items := []string{"x", "y"}
	h := newViewPatchHarness(t, false, func() Screen { return Screen{Title: "List", View: listView(items...)} })
	if h.opened.ViewRevision != 0 {
		t.Fatalf("open returned a view revision without view-patch/v1: %+v", h.opened)
	}
	if r := h.send("render-screen", 0); r.Error != nil || r.ViewRevision != 0 {
		t.Fatalf("render-screen reported a view revision without view-patch/v1: %+v", r)
	}
	items = []string{"x", "z"}
	if r := h.send("refresh-view", 1); r.Error != nil || r.ViewPatch != nil || r.Screen == nil || !r.Changed {
		t.Fatalf("refresh-view without view-patch/v1 sent %+v, want a full screen", r)
	}
}

func TestRefreshViewRedactsANewEditor(t *testing.T) {
	editor := false
	h := newViewPatchHarness(t, true, func() Screen {
		if editor {
			return Screen{Title: "Edit", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "text", Value: "private body"}}}}
		}
		return Screen{Title: "List", View: listView("x")}
	})
	editor = true
	if r := h.send("refresh-view", h.opened.ViewRevision); r.Error != nil || r.Screen == nil || r.Screen.Form == nil || len(r.Screen.Form.Fields) != 0 || r.Screen.Title != "" || r.ViewPatch != nil {
		t.Fatalf("refresh-view exposed the new editor: %+v", r.Screen)
	}
}

func TestRefreshViewRefusesEditorSessionsAndProtectionChanges(t *testing.T) {
	t.Run("protection", func(t *testing.T) {
		protected := false
		h := newViewPatchHarness(t, true, func() Screen {
			s := Screen{Title: "List", View: listView("x")}
			if protected {
				s.Protection = &ScreenProtection{LockRoute: "/locked"}
			}
			return s
		})
		protected = true
		if r := h.send("refresh-view", h.opened.ViewRevision); r.Error == nil || r.Error.Code != "stale" || r.Screen != nil || r.ViewPatch != nil {
			t.Fatalf("refresh-view crossed a protection change: %+v", r)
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
		if r := h.send("refresh-view", h.opened.ViewRevision); r.Error == nil || r.Error.Code != "stale" || r.Screen != nil || r.ViewPatch != nil {
			t.Fatalf("refresh-view replaced an editor session in place: %+v", r)
		}
	})
}

func TestRefreshViewSendsComponentOnlyChanges(t *testing.T) {
	payload := `{"n":1}`
	h := newViewPatchHarness(t, true, func() Screen {
		root := VStack(4, TextNode("Title", nil).WithID("t"), SlotNode("w")).WithID("root")
		return Screen{Title: "Widget", View: &root, Components: []extension.Component{{ID: "w", Name: "example.widget/v1", Payload: payload}}}
	}, testViewComponentDef())
	payload = `{"n":2}`
	r := h.send("refresh-view", h.opened.ViewRevision)
	if r.Error != nil || !r.Changed || r.Screen != nil || r.ViewPatch == nil || len(r.ViewPatch.Ops) != 0 ||
		!r.ComponentsUpdated || len(r.Components) != 1 || r.Components[0].Payload != `{"n":2}` ||
		r.ViewPatch.BaseRevision != h.opened.ViewRevision || r.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("component-only change mismatch: %+v", r)
	}
}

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
	if r := h.send("refresh-view", h.opened.ViewRevision); r.Error != nil || !r.Changed || r.ViewPatch != nil || r.Screen == nil || r.Screen.View == nil || r.Screen.View.Children[0].Text != "new-0" || r.ViewRevision <= h.opened.ViewRevision {
		t.Fatalf("over-budget refresh mismatch: changed=%v patch=%v screen=%v rev=%d", r.Changed, r.ViewPatch != nil, r.Screen != nil, r.ViewRevision)
	}
}

func TestDiffViewReplacesNodesThatCannotBePatchedInPlace(t *testing.T) {
	opacity := 0.5
	axisRow := VStack(4, TextNode("a", nil))
	axisRow.Axis = "horizontal"
	withTap := TextNode("a", nil)
	withTap.Gestures = &ViewGestures{OnTap: &ViewAction{Action: "tap"}}
	for _, tc := range []struct {
		name       string
		prev, next View
	}{
		{"kind", TextNode("Same", nil).WithID("n"), BadgeNode("Same", nil, nil).WithID("n")},
		{"id", TextNode("Same", nil).WithID("a"), TextNode("Same", nil).WithID("b")},
		{"component", SlotNode("one"), SlotNode("two")},
		{"axis", VStack(4, TextNode("a", nil)), axisRow},
		{"safe area", Box(TextNode("a", nil)).WithStyle(ViewStyle{Opacity: &opacity}), Box(TextNode("a", nil)).WithStyle(ViewStyle{SafeArea: true, Opacity: &opacity})},
		{"style wrapper", TextNode("a", nil), TextNode("a", nil).WithStyle(ViewStyle{Opacity: &opacity})},
		{"gesture wrapper", TextNode("a", nil), withTap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev, next := VStack(4, tc.prev, TextNode("pad", nil)).WithID("root"), VStack(4, tc.next, TextNode("pad", nil)).WithID("root")
			patch, changed := DiffView(&prev, &next)
			if !changed || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "replace" || !reflect.DeepEqual(patch.Ops[0].Path, []int{0}) {
				t.Fatalf("expected one replace at [0], got %+v", patch)
			}
			if applied, err := ApplyViewPatch(&prev, patch); err != nil || !reflect.DeepEqual(*applied, next) {
				t.Fatalf("replace did not produce next tree: %v\n%+v", err, applied)
			}
		})
	}
}

func TestDiffViewPatchesAccessibilityIdentifier(t *testing.T) {
	prev, next := VStack(4, TextNode("a", nil).WithID("n")).WithID("root"), VStack(4, TextNode("a", nil).WithID("n")).WithID("root")
	next.Children[0].AccessibilityID = "row.a"
	if patch, changed := DiffView(&prev, &next); !changed || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "set-accessibility" || patch.Ops[0].AccessibilityID != "row.a" {
		t.Fatalf("accessibility identifier change was not patched: changed=%v patch=%+v", changed, patch)
	}
}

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
			prev, next := VStack(4, tc.prev...).WithID("root"), VStack(4, tc.next...).WithID("root")
			patch, changed := DiffView(&prev, &next)
			if !changed || patch == nil {
				t.Fatalf("expected a patch, got changed=%v", changed)
			}
			for _, op := range patch.Ops {
				if op.Op == "reorder" {
					t.Fatalf("children without unique non-empty IDs were reordered by key: %+v", patch.Ops)
				}
			}
			if applied, err := ApplyViewPatch(&prev, patch); err != nil || !reflect.DeepEqual(*applied, next) {
				t.Fatalf("patch did not produce next tree: %v\ngot  %+v\nwant %+v", err, applied, next)
			}
		})
	}
}

func TestApplyViewPatchRejectsNilBaseNegativePathAndMissingDisabled(t *testing.T) {
	if view, err := ApplyViewPatch(nil, &ViewPatch{}); err == nil || view != nil {
		t.Fatalf("nil base returned view=%+v err=%v", view, err)
	}
	base := Box(TextNode("First", nil), TextNode("Second", nil))
	for _, op := range []ViewPatchOp{{Op: "set-text", Path: []int{-1}, Text: "Negative"}, {Op: "set-disabled", Path: []int{0}}} {
		if view, err := ApplyViewPatch(&base, &ViewPatch{Ops: []ViewPatchOp{op}}); err == nil || view != nil {
			t.Fatalf("%+v returned view=%+v err=%v", op, view, err)
		}
	}
}

func TestRefreshCannotRollBackNewerRender(t *testing.T) {
	for _, kind := range []string{"refresh-view", "render-screen", "render-media"} {
		t.Run(kind, func(t *testing.T) {
			item := "initial"
			var during func()
			h := newViewPatchHarness(t, true, func() Screen {
				snapshot := Screen{Title: "List", View: listView(item)}
				if during != nil {
					f := during
					during = nil
					f()
				}
				return snapshot
			})
			item = "slow"
			var latest Reply
			during = func() {
				item = "latest"
				latest = h.send("refresh-view", h.opened.ViewRevision)
				if latest.Error != nil || latest.ViewPatch == nil {
					t.Fatalf("newer refresh: %+v", latest)
				}
			}
			if r := h.send(kind, h.opened.ViewRevision); r.Error == nil || r.Error.Code != "stale" || r.Screen != nil || r.ViewPatch != nil {
				t.Fatalf("obsolete refresh accepted: %+v", r)
			}
			if r := h.send("refresh-view", latest.ViewRevision); r.Error != nil || r.Changed {
				t.Fatalf("latest baseline lost: %+v", r)
			}
		})
	}
}

func TestRefreshRecoversAfterCallbackPanic(t *testing.T) {
	fail := false
	h := newViewPatchHarness(t, true, func() Screen {
		if fail {
			panic("render failed")
		}
		return Screen{Title: "List", View: listView("x")}
	})
	fail = true
	r := h.send("refresh-view", h.opened.ViewRevision)
	if r.Error == nil || r.Error.Code != "internal" || strings.Contains(r.Error.Message, "render failed") || r.Changed || r.ViewPatch != nil || r.Screen != nil {
		t.Fatalf("refresh failure: %+v", r)
	}
	fail = false
	if r := h.send("refresh-view", h.opened.ViewRevision); r.Error != nil || r.Changed {
		t.Fatalf("refresh after failure: %+v", r)
	}
}
