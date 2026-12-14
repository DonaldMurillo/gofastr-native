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
	if opened.Error != nil || opened.Screen == nil || opened.Screen.View == nil {
		t.Fatalf("open failed: %+v", opened)
	}

	// Unchanged refresh returns Changed=false and no screen or patch.
	noop := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "refresh-view",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
	})
	if noop.Error != nil || noop.Changed || noop.Screen != nil || noop.ViewPatch != nil {
		t.Fatalf("expected unchanged refresh-view, got %+v", noop)
	}

	// Mutate state and refresh-view: must send a 1-op set-text ViewPatch, no full Screen.
	count = 39
	version = "v2"
	patched := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "refresh-view",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
	})
	if patched.Error != nil || !patched.Changed || patched.Screen != nil || patched.ViewPatch == nil {
		t.Fatalf("expected incremental viewPatch reply, got %+v", patched)
	}
	if patched.DataVersion != "v2" || len(patched.ViewPatch.Ops) != 1 || patched.ViewPatch.Ops[0].Op != "set-text" || patched.ViewPatch.Ops[0].Text != "39" {
		t.Fatalf("unexpected patch reply: %+v", patched.ViewPatch)
	}

	// Apply patch to original view and verify exact match.
	updatedView, err := ApplyViewPatch(opened.Screen.View, patched.ViewPatch)
	if err != nil {
		t.Fatalf("ApplyViewPatch: %v", err)
	}
	if updatedView.Children[0].Text != "39" {
		t.Fatalf("updated text = %q, want 39", updatedView.Children[0].Text)
	}

	// Title change falls back cleanly to a full Screen reply.
	title = "Renamed"
	version = "v3"
	full := rt.Handle(ctx, Command{
		Version:    ProtocolVersion,
		Kind:       "refresh-view",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
	})
	if full.Error != nil || !full.Changed || full.Screen == nil || full.Screen.Title != "Renamed" || full.ViewPatch != nil {
		t.Fatalf("expected full screen fallback on title change, got %+v", full)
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

	badCases := []struct {
		name string
		m    ViewMotion
	}{
		{"bad axis", ViewMotion{Axis: "diagonal"}},
		{"inverted X bounds", ViewMotion{Axis: "x", MinX: 100, MaxX: 10}},
		{"out of range Y", ViewMotion{Axis: "y", MaxY: 5000}},
		{"press with snaps", ViewMotion{Axis: "press", SnapPoints: []MotionSnap{{ID: "a"}}}},
		{"too many snaps", ViewMotion{Axis: "y", SnapPoints: make([]MotionSnap, maxMotionSnapPoints+1)}},
		{"bad snap id", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "bad id!"}}}},
		{"duplicate snap id", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}, {ID: "a"}}}},
		{"snap out of range", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a", Y: 9999}}}},
		{"unknown initialSnapId", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, InitialSnapID: "missing"}},
		{"onSnap without snaps", ViewMotion{Axis: "y", OnSnap: &ViewAction{Action: "snapped"}}},
		{"onSnap undeclared action", ViewMotion{Axis: "y", SnapPoints: []MotionSnap{{ID: "a"}}, OnSnap: &ViewAction{Action: "nope"}}},
		{"too many bindings", ViewMotion{Axis: "y", Bindings: make([]MotionBinding, maxMotionBindings+1)}},
		{"bad targetId", ViewMotion{Axis: "y", Bindings: []MotionBinding{{TargetID: "bad id", Input: "ty", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"bad input", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "tz", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"equal input range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "opacity", InputMin: 1, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"opacity out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1.5}}}},
		{"scale out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 0.01, OutputMax: 1}}}},
		{"rotation out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "rotationDeg", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 900}}}},
		{"offset out of range", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "offsetX", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 9000}}}},
		{"bad property", ViewMotion{Axis: "y", Bindings: []MotionBinding{{Input: "ty", Property: "blur", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1}}}},
		{"bad damping", ViewMotion{Axis: "y", SpringDamping: 0.05}},
		{"bad duration", ViewMotion{Axis: "y", SpringDurationMs: 20}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewMotion(tc.m, actions); err == nil {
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
	refreshed := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "refresh-view", Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision})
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
