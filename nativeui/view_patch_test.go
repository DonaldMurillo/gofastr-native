package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDiffAndApplyViewPatchCoversAllOpsAndKeyedReorders(t *testing.T) {
	op05 := 0.5
	op09 := 0.9
	prev := VStack(8,
		TextNode("40", &TextStyle{Size: 48, Weight: "heavy", ColorHex: "#FFFFFF"}).WithID("life"),
		ButtonNode("Add", "inc", map[string]string{"n": "1"}).WithID("btn").WithStyle(ViewStyle{
			Background: Solid("#111827"),
			Opacity:    &op05,
		}),
		SwitchNode("Alerts", false, "toggle", nil).WithID("sw"),
		VectorNode("M2 2 L22 22", "#FFFFFF", 2, 24).WithID("ico"),
		VStack(4,
			BadgeNode("A", &ViewStyle{Background: Solid("#111111")}, nil).WithID("k-a"),
			BadgeNode("B", &ViewStyle{Background: Solid("#222222")}, nil).WithID("k-b"),
			BadgeNode("C", &ViewStyle{Background: Solid("#333333")}, nil).WithID("k-c"),
		).WithID("list"),
	).WithID("root")

	// Identical trees produce no patch.
	if patch, changed := DiffView(&prev, &prev); changed || patch != nil {
		t.Fatalf("identical views produced changed=%v patch=%+v", changed, patch)
	}

	next := VStack(8,
		TextNode("39", &TextStyle{Size: 48, Weight: "heavy", ColorHex: "#F59E0B"}).WithID("life").
			WithAnimation(ViewAnimation{Kind: "spring", DurationMs: 200}),
		ButtonNode("Added", "inc", map[string]string{"n": "2"}).WithID("btn").WithStyle(ViewStyle{
			Background: Solid("#1F2937"),
			Opacity:    &op09,
		}),
		SwitchNode("Alerts", true, "toggle", nil).WithID("sw"),
		VectorNode("M4 4 L20 20", "#818CF8", 3, 24).WithID("ico"),
		VStack(4,
			BadgeNode("C!", &ViewStyle{Background: Solid("#333333")}, nil).WithID("k-c"),
			BadgeNode("D", &ViewStyle{Background: Solid("#444444")}, nil).WithID("k-d"),
			BadgeNode("A", &ViewStyle{Background: Solid("#111111")}, nil).WithID("k-a"),
		).WithID("list"),
	).WithID("root")
	next.Children[1].Disabled = true
	next.Children[3].AccessibilityLabel = "Updated icon"

	patch, changed := DiffView(&prev, &next)
	if !changed || patch == nil {
		t.Fatalf("expected compact patch, got changed=%v patch=%v", changed, patch)
	}
	opsSeen := map[string]bool{}
	for _, op := range patch.Ops {
		opsSeen[op.Op] = true
	}
	for _, want := range []string{"set-text", "set-typography", "set-animation", "set-label", "set-disabled", "set-style", "set-gestures", "set-checked", "set-vector", "set-accessibility", "remove", "reorder", "insert"} {
		if !opsSeen[want] {
			t.Fatalf("expected op %q in patch %+v", want, patch.Ops)
		}
	}

	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil {
		t.Fatalf("ApplyViewPatch failed: %v", err)
	}
	if !reflect.DeepEqual(*applied, next) {
		t.Fatalf("patched tree mismatch:\ngot:  %+v\nwant: %+v", *applied, next)
	}
}

func TestDiffViewFallsBackWhenExceedingOpBudget(t *testing.T) {
	prevChildren := make([]View, 0, maxViewPatchOps+20)
	nextChildren := make([]View, 0, maxViewPatchOps+20)
	for i := 0; i < maxViewPatchOps+20; i++ {
		prevChildren = append(prevChildren, TextNode(fmt.Sprintf("old-%d", i), nil).WithID(fmt.Sprintf("n-%d", i)))
		nextChildren = append(nextChildren, TextNode(fmt.Sprintf("new-%d", i), nil).WithID(fmt.Sprintf("n-%d", i)))
	}
	prev := VStack(4, prevChildren...).WithID("root")
	next := VStack(4, nextChildren...).WithID("root")
	patch, changed := DiffView(&prev, &next)
	if !changed || patch != nil {
		t.Fatalf("expected full-snapshot fallback (changed=true, patch=nil), got changed=%v patch=%+v", changed, patch)
	}
}

func TestApplyViewPatchRejectsInvalidOperations(t *testing.T) {
	first := TextNode("First", nil)
	base := Box(first, TextNode("Second", nil))
	for _, tc := range []struct {
		name string
		op   ViewPatchOp
	}{
		{"outside path", ViewPatchOp{Op: "set-text", Path: []int{2}, Text: "Outside"}},
		{"missing replacement", ViewPatchOp{Op: "replace"}},
		{"missing checked", ViewPatchOp{Op: "set-checked", Path: []int{0}}},
		{"missing insert index", ViewPatchOp{Op: "insert", Node: &first}},
		{"negative insert", ViewPatchOp{Op: "insert", Index: intPtr(-1), Node: &first}},
		{"outside insert", ViewPatchOp{Op: "insert", Index: intPtr(3), Node: &first}},
		{"missing remove index", ViewPatchOp{Op: "remove"}},
		{"negative remove", ViewPatchOp{Op: "remove", Index: intPtr(-1)}},
		{"outside remove", ViewPatchOp{Op: "remove", Index: intPtr(2)}},
		{"short reorder", ViewPatchOp{Op: "reorder", Order: []int{1}}},
		{"outside reorder", ViewPatchOp{Op: "reorder", Order: []int{0, 2}}},
		{"duplicate reorder", ViewPatchOp{Op: "reorder", Order: []int{0, 0}}},
		{"unknown operation", ViewPatchOp{Op: "unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch := &ViewPatch{Ops: []ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Updated"}, tc.op}}
			if view, err := ApplyViewPatch(&base, patch); err == nil || view != nil {
				t.Fatalf("invalid patch returned view=%+v, err=%v", view, err)
			}
			if base.Children[0].Text != "First" {
				t.Fatalf("rejected patch changed its base: %+v", base)
			}
		})
	}
	ops := make([]ViewPatchOp, maxViewPatchOps+1)
	for i := range ops {
		ops[i] = ViewPatchOp{Op: "set-text", Path: []int{0}, Text: "Updated"}
	}
	if _, err := ApplyViewPatch(&base, &ViewPatch{Ops: ops}); err == nil {
		t.Fatal("oversized patch succeeded")
	}
}

func TestRuntimeRefreshViewNegotiatedPatchAndFallback(t *testing.T) {
	count := 40
	version := "v1"
	title := "Counter"
	app, err := New("/counter", Route{
		Path: "/counter",
		Screen: func(context.Context, Request) (Screen, error) {
			root := VStack(8,
				TextNode(fmt.Sprintf("%d", count), &TextStyle{Size: 42, Weight: "heavy"}).WithID("val"),
				ButtonNode("Dec", "dec", nil).WithID("dec"),
			).WithID("root")
			return Screen{
				Title: title,
				Live:  &Live{Version: version},
				View:  &root,
			}, nil
		},
		Watch: func(context.Context, Request, string) (string, error) {
			return version, nil
		},
		Actions: map[string]Handle{
			"dec": func(context.Context, Request) (Result, error) {
				count--
				version = fmt.Sprintf("v%d", 41-count)
				return Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	ctx := context.Background()

	// Negotiate with CapabilityViewPatch.
	hello := rt.Handle(ctx, Command{
		Version: ProtocolVersion,
		Kind:    "hello",
		Hello: &Hello{
			Minimum:  1,
			Maximum:  ProtocolVersion,
			Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityLive:       SupportAvailable,
				CapabilityView:       SupportAvailable,
				CapabilityViewPatch:  SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "open",
		Connection: hello.Connection,
		Route:      "/counter",
	})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.View == nil || opened.ViewRevision == 0 {
		t.Fatalf("open failed: %+v", opened)
	}
	refresh := func(viewRevision uint64) Reply {
		return rt.Handle(ctx, Command{
			Version:      ProtocolVersion,
			Kind:         "refresh-view",
			Connection:   hello.Connection,
			Instance:     opened.Instance,
			Revision:     opened.Revision,
			ViewRevision: viewRevision,
		})
	}

	// Unchanged refresh returns Changed=false and no screen or patch.
	noop := refresh(opened.ViewRevision)
	if noop.Error != nil || noop.Changed || noop.Screen != nil || noop.ViewPatch != nil || noop.ViewRevision != opened.ViewRevision {
		t.Fatalf("expected unchanged refresh-view, got %+v", noop)
	}

	// Mutate state and refresh-view: must send a 1-op set-text ViewPatch, no full Screen.
	count = 39
	version = "v2"
	patched := refresh(opened.ViewRevision)
	if patched.Error != nil || !patched.Changed || patched.Screen != nil || patched.ViewPatch == nil {
		t.Fatalf("expected incremental viewPatch reply, got %+v", patched)
	}
	if patched.DataVersion != "v2" || len(patched.ViewPatch.Ops) != 1 || patched.ViewPatch.Ops[0].Op != "set-text" || patched.ViewPatch.Ops[0].Text != "39" {
		t.Fatalf("unexpected patch reply: %+v", patched.ViewPatch)
	}
	if patched.ViewPatch.BaseRevision != opened.ViewRevision || patched.ViewRevision <= opened.ViewRevision {
		t.Fatalf("patch did not identify its base and result revisions: %+v", patched)
	}

	// Apply patch to original view and verify exact match.
	updatedView, err := ApplyViewPatch(opened.Screen.View, patched.ViewPatch)
	if err != nil {
		t.Fatalf("ApplyViewPatch: %v", err)
	}
	if updatedView.Children[0].Text != "39" {
		t.Fatalf("updated text = %q, want 39", updatedView.Children[0].Text)
	}

	// Simulate dropping that reply. An unchanged server tree still requires a
	// full snapshot when the renderer only acknowledges the earlier baseline.
	recovered := refresh(opened.ViewRevision)
	if recovered.Error != nil || !recovered.Changed || recovered.ViewPatch != nil ||
		recovered.Screen == nil || recovered.Screen.View.Children[0].Text != "39" ||
		recovered.ViewRevision <= patched.ViewRevision {
		t.Fatalf("stale renderer did not receive a current snapshot: %+v", recovered)
	}
	count = 38
	afterRecovery := refresh(recovered.ViewRevision)
	if afterRecovery.Error != nil || afterRecovery.ViewPatch == nil ||
		afterRecovery.ViewPatch.BaseRevision != recovered.ViewRevision {
		t.Fatalf("refresh did not use the recovered baseline: %+v", afterRecovery)
	}

	// Title change falls back cleanly to a full Screen reply.
	title = "Renamed"
	version = "v3"
	full := refresh(afterRecovery.ViewRevision)
	if full.Error != nil || !full.Changed || full.Screen == nil || full.Screen.Title != "Renamed" || full.ViewPatch != nil {
		t.Fatalf("expected full screen fallback on title change, got %+v", full)
	}

	session := rt.sessions[opened.Instance]
	for _, blocked := range []struct {
		flag *bool
		code string
	}{
		{&session.active, "pending"},
		{&session.uncertain, "pending"},
		{&session.privacyRevoked, "expired"},
	} {
		*blocked.flag = true
		reply := refresh(full.ViewRevision)
		*blocked.flag = false
		if reply.Error == nil || reply.Error.Code != blocked.code || reply.Screen != nil || reply.ViewPatch != nil {
			t.Fatalf("refresh returned content during %s: %+v", blocked.code, reply)
		}
	}
	if session.viewRevision != full.ViewRevision {
		t.Fatalf("blocked refresh advanced the baseline to %d", session.viewRevision)
	}
}

func TestViewMotionValidationAndActionDiscovery(t *testing.T) {
	actions := map[string]Handle{
		"snapped": func(context.Context, Request) (Result, error) { return Result{}, nil },
	}
	validMotion := ViewMotion{
		Axis:          "y",
		MinY:          0,
		MaxY:          320,
		RubberBand:    true,
		SnapPoints:    []MotionSnap{{ID: "open", Y: 0}, {ID: "closed", Y: 320}},
		InitialSnapID: "open",
		OnSnap:        &ViewAction{Action: "snapped", Haptic: "light"},
		Bindings: []MotionBinding{
			{TargetID: "backdrop", Input: "ty", Property: "opacity", InputMin: 0, InputMax: 320, OutputMin: 0.7, OutputMax: 0, Clamp: true},
			{Input: "progress", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1, OutputMax: 0.94, Clamp: true},
		},
		SpringDamping:    0.78,
		SpringDurationMs: 280,
	}
	root := Box(TextNode("Sheet", nil)).WithID("sheet").WithMotion(validMotion)
	if err := validateViewTree(root, actions, nil); err != nil {
		t.Fatalf("valid ViewMotion rejected: %v", err)
	}
	if !viewHasAction(root, "snapped") {
		t.Fatalf("viewHasAction missed Motion.OnSnap action")
	}

	// Vector-only motion requires AccessibilityLabel.
	vecOnly := Box(VectorNode("M2 2 L22 22", "#FFFFFF", 2, 24)).WithMotion(ViewMotion{Axis: "press"})
	if err := validateViewTree(vecOnly, actions, nil); err == nil {
		t.Fatalf("expected vector-only motion without accessibilityLabel to fail")
	}
	vecOnly.AccessibilityLabel = "Interactive icon"
	if err := validateViewTree(vecOnly, actions, nil); err != nil {
		t.Fatalf("labelled vector motion failed: %v", err)
	}

	extraSnaps := make([]MotionSnap, maxMotionSnapPoints+1)
	for i := range extraSnaps {
		extraSnaps[i] = MotionSnap{ID: fmt.Sprintf("snap%d", i)}
	}
	extraBindings := make([]MotionBinding, maxMotionBindings+1)
	for i := range extraBindings {
		extraBindings[i] = validMotion.Bindings[1]
	}
	badCases := []struct {
		name string
		m    ViewMotion
	}{
		{"bad axis", ViewMotion{Axis: "diagonal"}},
		{"inverted X bounds", ViewMotion{Axis: "x", MinX: 100, MaxX: 10}},
		{"out of range X", ViewMotion{Axis: "x", MaxX: 2049}},
		{"inverted Y bounds", ViewMotion{Axis: "y", MinY: 100, MaxY: 10}},
		{"out of range Y", ViewMotion{Axis: "y", MaxY: 5000}},
		{"press with snaps", ViewMotion{Axis: "press", SnapPoints: []MotionSnap{{ID: "a"}}}},
		{"too many snaps", ViewMotion{Axis: "y", SnapPoints: extraSnaps}},
		{"bad snap id", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "bad id!"}}}},
		{"duplicate snap id", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}, {ID: "a"}}}},
		{"snap out of range", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a", Y: 9999}}}},
		{"snap X out of range", ViewMotion{Axis: "x", SnapPoints: []MotionSnap{{ID: "a", X: 2049}}}},
		{"unknown initialSnapId", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, InitialSnapID: "missing"}},
		{"onSnap without snaps", ViewMotion{Axis: "y", OnSnap: &ViewAction{Action: "snapped"}}},
		{"onSnap undeclared action", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, OnSnap: &ViewAction{Action: "nope"}}},
		{"onSnap invalid values", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, OnSnap: &ViewAction{Action: "snapped", Values: map[string]string{"bad key": "value"}}}},
		{"onSnap invalid haptic", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, OnSnap: &ViewAction{Action: "snapped", Haptic: "nope"}}},
		{"too many bindings", ViewMotion{Axis: "y", Bindings: extraBindings}},
		{"bad targetId", ViewMotion{Axis: "y", Bindings: []MotionBinding{{TargetID: "bad id", Input: "ty", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"bad input", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "tz", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"equal input range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "opacity", InputMin: 1, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"input range beyond bound", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "opacity", InputMin: -2049, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"opacity out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1.5}}}},
		{"scale out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 0.01, OutputMax: 1}}}},
		{"rotation out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "rotationDeg", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 900}}}},
		{"offset out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "offsetX", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 9000}}}},
		{"bad property", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "blur", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"bad damping", ViewMotion{Axis: "y", SpringDamping: 0.05}},
		{"bad duration", ViewMotion{Axis: "y", SpringDurationMs: 20}},
		{"oversized duration", ViewMotion{Axis: "y", SpringDurationMs: 3001}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			node := Box(TextNode("Motion", nil)).WithMotion(tc.m)
			if err := validateViewTree(node, actions, nil); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestDiffViewSerializesZeroIndexAndMetadataFallback(t *testing.T) {
	before := VStack(4,
		TextNode("First", nil).WithID("first"),
		TextNode("Second", nil).WithID("second"),
	).WithID("root")
	after := VStack(4,
		TextNode("InsertedZero", nil).WithID("zero"),
		TextNode("Second", nil).WithID("second"),
	).WithID("root")

	patch, changed := DiffView(&before, &after)
	if !changed || patch == nil {
		t.Fatalf("expected compact patch for index-0 replace-by-key")
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	if !strings.Contains(wire, `"op":"remove"`) || !strings.Contains(wire, `"op":"insert"`) {
		t.Fatalf("expected remove and insert ops in wire JSON: %s", wire)
	}
	if strings.Count(wire, `"index":0`) < 2 {
		t.Fatalf("expected explicit \"index\":0 for both remove and insert at index 0, got: %s", wire)
	}

	// Verify runtime refresh-view falls back to a full Screen snapshot when screen metadata changes.
	actionLabel := "Initial"
	promptText := "Step 1"
	app, err := New("/meta", Route{
		Path: "/meta",
		Screen: func(context.Context, Request) (Screen, error) {
			v := VStack(4, TextNode("Static", nil).WithID("s")).WithID("root")
			return Screen{
				Title:   "Same Title",
				Prompt:  promptText,
				Actions: []Action{{ID: "act", Label: actionLabel}},
				View:    &v,
			}, nil
		},
		Actions: map[string]Handle{
			"act": func(context.Context, Request) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), Command{
		Version: ProtocolVersion,
		Kind:    "hello",
		Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityDrafts:     SupportAvailable,
				CapabilityView:       SupportAvailable,
				CapabilityViewPatch:  SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %v", hello.Error)
	}
	opened := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/meta"})
	if opened.Error != nil {
		t.Fatalf("open failed: %v", opened.Error)
	}

	// Change only Actions and Prompt (Title, Theme, View unchanged).
	actionLabel = "Updated"
	promptText = "Step 2"
	refreshed := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "refresh-view", Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision, ViewRevision: opened.ViewRevision})
	if refreshed.Error != nil {
		t.Fatalf("refresh-view failed: %v", refreshed.Error)
	}
	if !refreshed.Changed || refreshed.ViewPatch != nil || refreshed.Screen == nil {
		t.Fatalf("expected full Screen fallback when Actions/Prompt changed, got changed=%v patch=%v screen=%v", refreshed.Changed, refreshed.ViewPatch, refreshed.Screen != nil)
	}
	if len(refreshed.Screen.Actions) != 1 || refreshed.Screen.Actions[0].Label != "Updated" || refreshed.Screen.Prompt != "Step 2" {
		t.Fatalf("full Screen fallback carried stale metadata: actions=%+v prompt=%q", refreshed.Screen.Actions, refreshed.Screen.Prompt)
	}
}

func TestLongLivedViewPatchSessionReclaimsSettledActionReceipts(t *testing.T) {
	life := 40
	app, err := New("/counter", Route{
		Path: "/counter",
		Screen: func(context.Context, Request) (Screen, error) {
			v := VStack(8,
				TextNode(fmt.Sprintf("%d", life), nil).WithID("life"),
				ButtonNode("+1", "inc", nil).WithID("inc"),
				ButtonNode("Reset", "confirm", nil).WithID("confirm"),
			).WithID("root")
			return Screen{Title: "Counter", View: &v}, nil
		},
		Actions: map[string]Handle{
			"inc": func(context.Context, Request) (Result, error) {
				life++
				return Result{Haptic: "selection"}, nil
			},
			"confirm": func(context.Context, Request) (Result, error) {
				return Result{Presentation: &Presentation{
					ID:      "confirm",
					Kind:    PresentationAlert,
					Title:   "Reset?",
					Choices: []PresentationChoice{{ID: "reset", Label: "Reset"}},
				}}, nil
			},
		},
		Presentations: map[string]Respond{
			"confirm": func(context.Context, Request, PresentationResult) (Result, error) {
				life = 40
				return Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	hello := rt.Handle(ctx, Command{
		Version: ProtocolVersion,
		Kind:    "hello",
		Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityDrafts:       SupportAvailable,
				CapabilityHaptics:      SupportAvailable,
				CapabilityPresentation: SupportAvailable,
				CapabilityView:         SupportAvailable,
				CapabilityViewPatch:    SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %v", hello.Error)
	}
	opened := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/counter"})
	if opened.Error != nil {
		t.Fatalf("open failed: %v", opened.Error)
	}
	viewRev := opened.ViewRevision

	// 1. Run 200 settled action -> complete -> ack -> refresh-view cycles (>3x maxActionReceipts).
	for i := 1; i <= 200; i++ {
		reqID := fmt.Sprintf("tap-%d", i)
		act := rt.Handle(ctx, Command{
			Version:    ProtocolVersion,
			Kind:       "action",
			Connection: hello.Connection,
			Instance:   opened.Instance,
			RequestID:  reqID,
			Action:     "inc",
		})
		if act.Error != nil {
			t.Fatalf("tap %d action failed: %+v", i, act.Error)
		}
		done := rt.Handle(ctx, Command{
			Version:    ProtocolVersion,
			Kind:       "complete",
			Connection: hello.Connection,
			Instance:   opened.Instance,
			RequestID:  reqID,
		})
		if done.Error != nil {
			t.Fatalf("tap %d complete failed: %+v", i, done.Error)
		}
		if hapticID := done.EffectIDs["haptic"]; hapticID != "" {
			ack := rt.Handle(ctx, Command{
				Version:    ProtocolVersion,
				Kind:       "ack",
				Connection: hello.Connection,
				Instance:   opened.Instance,
				RequestID:  reqID,
				Receipt:    &EffectReceipt{ID: hapticID, Capability: CapabilityHaptics, Status: EffectCompleted},
			})
			if ack.Error != nil {
				t.Fatalf("tap %d ack failed: %+v", i, ack.Error)
			}
		}
		ref := rt.Handle(ctx, Command{
			Version:      ProtocolVersion,
			Kind:         "refresh-view",
			Connection:   hello.Connection,
			Instance:     opened.Instance,
			ViewRevision: viewRev,
		})
		if ref.Error != nil {
			t.Fatalf("tap %d refresh-view failed: %+v", i, ref.Error)
		}
		if !ref.Changed || ref.ViewPatch == nil || ref.Screen != nil {
			t.Fatalf("tap %d expected incremental viewPatch, got changed=%v patch=%v screen=%v", i, ref.Changed, ref.ViewPatch != nil, ref.Screen != nil)
		}
		viewRev = ref.ViewRevision
	}
	if life != 240 {
		t.Fatalf("expected life=240 after 200 taps, got %d", life)
	}
	session := rt.sessions[opened.Instance]
	session.mu.Lock()
	actionCount := len(session.actions)
	effectCount := len(session.effects)
	session.mu.Unlock()
	if actionCount != maxActionReceipts/2 {
		t.Fatalf("expected settled replay window of %d, got %d", maxActionReceipts/2, actionCount)
	}
	if effectCount > maxActionReceipts/2 {
		t.Fatalf("expected bounded effect ledger <= %d, got %d", maxActionReceipts/2, effectCount)
	}
	for _, kind := range []string{"action", "complete"} {
		replay := rt.Handle(ctx, Command{
			Version: ProtocolVersion, Kind: kind, Connection: hello.Connection,
			Instance: opened.Instance, RequestID: "tap-1", Action: "inc",
		})
		if replay.Error == nil || replay.Error.Code != "conflict" || replay.Response != nil || life != 240 {
			t.Fatalf("reclaimed %s replay changed the outcome: life=%d reply=%+v", kind, life, replay)
		}
	}
	recent := rt.Handle(ctx, Command{
		Version: ProtocolVersion, Kind: "action", Connection: hello.Connection,
		Instance: opened.Instance, RequestID: "tap-169", Action: "inc",
	})
	if recent.Error != nil || recent.Response == nil || life != 240 {
		t.Fatalf("oldest retained receipt did not replay: life=%d reply=%+v", life, recent)
	}

	// 2. Rapid-fire 100 settled actions WITHOUT intermediate refresh-view calls.
	for i := 1; i <= 100; i++ {
		reqID := fmt.Sprintf("burst-%d", i)
		act := rt.Handle(ctx, Command{
			Version:    ProtocolVersion,
			Kind:       "action",
			Connection: hello.Connection,
			Instance:   opened.Instance,
			RequestID:  reqID,
			Action:     "inc",
		})
		if act.Error != nil {
			t.Fatalf("burst %d action failed: %+v", i, act.Error)
		}
		if i == maxActionReceipts/2+1 && len(session.actions) != maxActionReceipts/2+1 {
			t.Fatalf("action admission did not keep the settled replay window: got %d receipts", len(session.actions))
		}
		done := rt.Handle(ctx, Command{
			Version:    ProtocolVersion,
			Kind:       "complete",
			Connection: hello.Connection,
			Instance:   opened.Instance,
			RequestID:  reqID,
		})
		if done.Error != nil {
			t.Fatalf("burst %d complete failed: %+v", i, done.Error)
		}
	}
	if life != 340 {
		t.Fatalf("expected life=340 after burst, got %d", life)
	}
	// Duplicate replay of the most recent burst request still deduplicates cleanly.
	replay := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "action",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		RequestID:  "burst-100",
		Action:     "inc",
	})
	if replay.Error != nil || life != 340 {
		t.Fatalf("recent request did not deduplicate: err=%+v life=%d", replay.Error, life)
	}

	// 3. After 300 plain taps, starting and settling a foreground presentation still succeeds.
	openPres := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "action",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		RequestID:  "pres-start",
		Action:     "confirm",
	})
	if openPres.Error != nil {
		t.Fatalf("presentation action failed after 300 taps: %+v", openPres.Error)
	}
	admitted := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "complete",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		RequestID:  "pres-start",
	})
	if admitted.Error != nil || admitted.PresentationID == "" {
		t.Fatalf("presentation admission failed after 300 taps: %+v", admitted)
	}
	resp := rt.Handle(ctx, Command{
		Version:        ProtocolVersion,
		Kind:           "respond",
		Connection:     hello.Connection,
		Instance:       opened.Instance,
		RequestID:      "pres-finish",
		PresentationID: admitted.PresentationID,
		Choice:         "reset",
	})
	if resp.Error != nil {
		t.Fatalf("presentation respond failed: %+v", resp.Error)
	}
	settled := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "complete",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		RequestID:  "pres-finish",
	})
	if settled.Error != nil || life != 40 {
		t.Fatalf("presentation settle failed: err=%+v life=%d", settled.Error, life)
	}

	// 4. Unsettled actions (never completed) still enforce maxActionReceipts.
	openedUnsettled := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: "/counter"})
	if openedUnsettled.Error != nil {
		t.Fatalf("open unsettled failed: %v", openedUnsettled.Error)
	}
	for i := 1; i <= maxActionReceipts; i++ {
		r := rt.Handle(ctx, Command{
			Version:    ProtocolVersion,
			Kind:       "action",
			Connection: hello.Connection,
			Instance:   openedUnsettled.Instance,
			RequestID:  fmt.Sprintf("unsettled-%d", i),
			Action:     "inc",
		})
		if r.Error != nil {
			t.Fatalf("unsettled action %d failed unexpectedly: %+v", i, r.Error)
		}
	}
	overflow := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "action",
		Connection: hello.Connection,
		Instance:   openedUnsettled.Instance,
		RequestID:  "unsettled-overflow",
		Action:     "inc",
	})
	if overflow.Error == nil || overflow.Error.Code != "pending" {
		t.Fatalf("expected unsettled action cap to return pending, got %+v", overflow)
	}
}
