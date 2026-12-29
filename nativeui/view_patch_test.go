package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func openViewPatchSession(t *testing.T, route Route, extraCaps ...Capability) (*Runtime, string, Reply) {
	t.Helper()
	app, err := New(route.Path, route)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	caps := map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityView: SupportAvailable, CapabilityViewPatch: SupportAvailable,
	}
	for _, c := range extraCaps {
		caps[c] = SupportAvailable
	}
	ctx := t.Context()
	hello := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: ProtocolVersion, Renderer: "uikit", Capabilities: caps}})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: route.Path})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}
	return rt, hello.Connection, opened
}

func TestDiffAndApplyViewPatchCoversAllOpsAndKeyedReorders(t *testing.T) {
	op05, op09 := 0.5, 0.9
	prev := VStack(8,
		TextNode("40", &TextStyle{Size: 48, Weight: "heavy", ColorHex: "#FFFFFF"}).WithID("life"),
		ButtonNode("Add", "inc", map[string]string{"n": "1"}).WithID("btn").WithStyle(ViewStyle{Background: Solid("#111827"), Opacity: &op05}),
		SwitchNode("Alerts", false, "toggle", nil).WithID("sw"),
		VectorNode("M2 2 L22 22", "#FFFFFF", 2, 24).WithID("ico"),
		VStack(4,
			BadgeNode("A", &ViewStyle{Background: Solid("#111111")}, nil).WithID("k-a"),
			BadgeNode("B", &ViewStyle{Background: Solid("#222222")}, nil).WithID("k-b"),
			BadgeNode("C", &ViewStyle{Background: Solid("#333333")}, nil).WithID("k-c"),
		).WithID("list"),
	).WithID("root")

	if patch, changed := DiffView(&prev, &prev); changed || patch != nil {
		t.Fatalf("identical views produced changed=%v patch=%+v", changed, patch)
	}

	next := VStack(8,
		TextNode("39", &TextStyle{Size: 48, Weight: "heavy", ColorHex: "#F59E0B"}).WithID("life").WithAnimation(ViewAnimation{Kind: "spring", DurationMs: 200}),
		ButtonNode("Added", "inc", map[string]string{"n": "2"}).WithID("btn").WithStyle(ViewStyle{Background: Solid("#1F2937"), Opacity: &op09}),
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
	if err != nil || !reflect.DeepEqual(*applied, next) {
		t.Fatalf("ApplyViewPatch mismatch: err=%v\ngot:  %+v\nwant: %+v", err, applied, next)
	}
}

func TestDiffViewFallsBackWhenExceedingOpBudget(t *testing.T) {
	n := maxViewPatchOps + 20
	prevChildren, nextChildren := make([]View, n), make([]View, n)
	for i := range n {
		id := fmt.Sprintf("n-%d", i)
		prevChildren[i] = TextNode(fmt.Sprintf("old-%d", i), nil).WithID(id)
		nextChildren[i] = TextNode(fmt.Sprintf("new-%d", i), nil).WithID(id)
	}
	prev, next := VStack(4, prevChildren...).WithID("root"), VStack(4, nextChildren...).WithID("root")
	if patch, changed := DiffView(&prev, &next); !changed || patch != nil {
		t.Fatalf("expected full-snapshot fallback, got changed=%v patch=%+v", changed, patch)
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
			if view, err := ApplyViewPatch(&base, &ViewPatch{Ops: []ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Updated"}, tc.op}}); err == nil || view != nil || base.Children[0].Text != "First" {
				t.Fatalf("invalid patch returned view=%+v err=%v base=%+v", view, err, base)
			}
		})
	}
	if _, err := ApplyViewPatch(&base, &ViewPatch{Ops: slices.Repeat([]ViewPatchOp{{Op: "set-text", Path: []int{0}, Text: "Updated"}}, maxViewPatchOps+1)}); err == nil {
		t.Fatal("oversized patch succeeded")
	}
}

func TestRuntimeRefreshViewNegotiatedPatchAndFallback(t *testing.T) {
	count, version, title := 40, "v1", "Counter"
	rt, conn, opened := openViewPatchSession(t, Route{
		Path: "/counter",
		Screen: func(context.Context, Request) (Screen, error) {
			root := VStack(8, TextNode(fmt.Sprintf("%d", count), &TextStyle{Size: 42, Weight: "heavy"}).WithID("val"), ButtonNode("Dec", "dec", nil).WithID("dec")).WithID("root")
			return Screen{Title: title, Live: &Live{Version: version}, View: &root}, nil
		},
		Watch: func(context.Context, Request, string) (string, error) { return version, nil },
		Actions: map[string]Handle{"dec": func(context.Context, Request) (Result, error) {
			count--
			version = fmt.Sprintf("v%d", 41-count)
			return Result{}, nil
		}},
	}, CapabilityLive)
	if opened.Screen == nil || opened.Screen.View == nil || opened.ViewRevision == 0 {
		t.Fatalf("open failed: %+v", opened)
	}
	refresh := func(viewRev uint64) Reply {
		return rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "refresh-view", Connection: conn, Instance: opened.Instance, Revision: opened.Revision, ViewRevision: viewRev})
	}

	if noop := refresh(opened.ViewRevision); noop.Error != nil || noop.Changed || noop.Screen != nil || noop.ViewPatch != nil || noop.ViewRevision != opened.ViewRevision {
		t.Fatalf("expected unchanged refresh-view, got %+v", noop)
	}

	count, version = 39, "v2"
	patched := refresh(opened.ViewRevision)
	if patched.Error != nil || !patched.Changed || patched.Screen != nil || patched.ViewPatch == nil ||
		patched.DataVersion != "v2" || len(patched.ViewPatch.Ops) != 1 || patched.ViewPatch.Ops[0].Op != "set-text" || patched.ViewPatch.Ops[0].Text != "39" ||
		patched.ViewPatch.BaseRevision != opened.ViewRevision || patched.ViewRevision <= opened.ViewRevision {
		t.Fatalf("unexpected patch reply: %+v", patched)
	}
	if updated, err := ApplyViewPatch(opened.Screen.View, patched.ViewPatch); err != nil || updated.Children[0].Text != "39" {
		t.Fatalf("ApplyViewPatch failed: %v %+v", err, updated)
	}

	recovered := refresh(opened.ViewRevision)
	if recovered.Error != nil || !recovered.Changed || recovered.ViewPatch != nil || recovered.Screen == nil || recovered.Screen.View.Children[0].Text != "39" || recovered.ViewRevision <= patched.ViewRevision {
		t.Fatalf("stale renderer did not receive a current snapshot: %+v", recovered)
	}
	count = 38
	afterRecovery := refresh(recovered.ViewRevision)
	if afterRecovery.Error != nil || afterRecovery.ViewPatch == nil || afterRecovery.ViewPatch.BaseRevision != recovered.ViewRevision {
		t.Fatalf("refresh did not use the recovered baseline: %+v", afterRecovery)
	}

	title, version = "Renamed", "v3"
	full := refresh(afterRecovery.ViewRevision)
	if full.Error != nil || !full.Changed || full.Screen == nil || full.Screen.Title != "Renamed" || full.ViewPatch != nil {
		t.Fatalf("expected full screen fallback on title change, got %+v", full)
	}

	session := rt.sessions[opened.Instance]
	for _, blocked := range []struct {
		flag *bool
		code string
	}{{&session.active, "pending"}, {&session.uncertain, "pending"}, {&session.privacyRevoked, "expired"}} {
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
	actions := map[string]Handle{"snapped": func(context.Context, Request) (Result, error) { return Result{}, nil }}
	validMotion := ViewMotion{
		Axis: "y", MinY: 0, MaxY: 320, RubberBand: true,
		SnapPoints: []MotionSnap{{ID: "open", Y: 0}, {ID: "closed", Y: 320}}, InitialSnapID: "open",
		OnSnap: &ViewAction{Action: "snapped", Haptic: "light"},
		Bindings: []MotionBinding{
			{TargetID: "backdrop", Input: "ty", Property: "opacity", InputMin: 0, InputMax: 320, OutputMin: 0.7, OutputMax: 0, Clamp: true},
			{Input: "progress", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1, OutputMax: 0.94, Clamp: true},
		},
		SpringDamping: 0.78, SpringDurationMs: 280,
	}
	root := Box(TextNode("Sheet", nil)).WithID("sheet").WithMotion(validMotion)
	if err := validateViewTree(root, actions, nil); err != nil || !viewHasAction(root, "snapped") {
		t.Fatalf("valid ViewMotion failed: %v", err)
	}
	vecOnly := Box(VectorNode("M2 2 L22 22", "#FFFFFF", 2, 24)).WithMotion(ViewMotion{Axis: "press"})
	if validateViewTree(vecOnly, actions, nil) == nil {
		t.Fatal("expected vector-only motion without accessibilityLabel to fail")
	}
	vecOnly.AccessibilityLabel = "Interactive icon"
	if err := validateViewTree(vecOnly, actions, nil); err != nil {
		t.Fatalf("labelled vector motion failed: %v", err)
	}

	extraSnaps := make([]MotionSnap, maxMotionSnapPoints+1)
	for i := range extraSnaps {
		extraSnaps[i] = MotionSnap{ID: fmt.Sprintf("snap%d", i)}
	}
	extraBindings := slices.Repeat([]MotionBinding{validMotion.Bindings[1]}, maxMotionBindings+1)
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			if validateViewTree(Box(TextNode("Motion", nil)).WithMotion(tc.m), actions, nil) == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestDiffViewSerializesZeroIndexAndMetadataFallback(t *testing.T) {
	before := VStack(4, TextNode("First", nil).WithID("first"), TextNode("Second", nil).WithID("second")).WithID("root")
	after := VStack(4, TextNode("InsertedZero", nil).WithID("zero"), TextNode("Second", nil).WithID("second")).WithID("root")
	patch, changed := DiffView(&before, &after)
	if !changed || patch == nil {
		t.Fatal("expected compact patch for index-0 replace-by-key")
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	if wire := string(raw); !strings.Contains(wire, `"op":"remove"`) || !strings.Contains(wire, `"op":"insert"`) || strings.Count(wire, `"index":0`) < 2 {
		t.Fatalf("unexpected wire JSON: %s", wire)
	}

	actionLabel, promptText := "Initial", "Step 1"
	rt, conn, opened := openViewPatchSession(t, Route{
		Path: "/meta",
		Screen: func(context.Context, Request) (Screen, error) {
			v := VStack(4, TextNode("Static", nil).WithID("s")).WithID("root")
			return Screen{Title: "Same Title", Prompt: promptText, Actions: []Action{{ID: "act", Label: actionLabel}}, View: &v}, nil
		},
		Actions: map[string]Handle{"act": func(context.Context, Request) (Result, error) { return Result{}, nil }},
	}, CapabilityDrafts)
	actionLabel, promptText = "Updated", "Step 2"
	refreshed := rt.Handle(t.Context(), Command{Version: ProtocolVersion, Kind: "refresh-view", Connection: conn, Instance: opened.Instance, Revision: opened.Revision, ViewRevision: opened.ViewRevision})
	if refreshed.Error != nil || !refreshed.Changed || refreshed.ViewPatch != nil || refreshed.Screen == nil ||
		len(refreshed.Screen.Actions) != 1 || refreshed.Screen.Actions[0].Label != "Updated" || refreshed.Screen.Prompt != "Step 2" {
		t.Fatalf("full Screen fallback failed: %+v", refreshed)
	}
}

func TestLongLivedViewPatchSessionReclaimsSettledActionReceipts(t *testing.T) {
	life := 40
	rt, conn, opened := openViewPatchSession(t, Route{
		Path: "/counter",
		Screen: func(context.Context, Request) (Screen, error) {
			v := VStack(8, TextNode(fmt.Sprintf("%d", life), nil).WithID("life"), ButtonNode("+1", "inc", nil).WithID("inc"), ButtonNode("Reset", "confirm", nil).WithID("confirm")).WithID("root")
			return Screen{Title: "Counter", View: &v}, nil
		},
		Actions: map[string]Handle{
			"inc": func(context.Context, Request) (Result, error) { life++; return Result{Haptic: "selection"}, nil },
			"confirm": func(context.Context, Request) (Result, error) {
				return Result{Presentation: &Presentation{ID: "confirm", Kind: PresentationAlert, Title: "Reset?", Choices: []PresentationChoice{{ID: "reset", Label: "Reset"}}}}, nil
			},
		},
		Presentations: map[string]Respond{"confirm": func(context.Context, Request, PresentationResult) (Result, error) { life = 40; return Result{}, nil }},
	}, CapabilityDrafts, CapabilityHaptics, CapabilityPresentation)
	ctx := t.Context()
	send := func(cmd Command) Reply {
		cmd.Version, cmd.Connection = ProtocolVersion, conn
		if cmd.Instance == "" {
			cmd.Instance = opened.Instance
		}
		return rt.Handle(ctx, cmd)
	}

	viewRev := opened.ViewRevision
	for i := 1; i <= 200; i++ {
		reqID := fmt.Sprintf("tap-%d", i)
		if r := send(Command{Kind: "action", RequestID: reqID, Action: "inc"}); r.Error != nil {
			t.Fatalf("tap %d action failed: %+v", i, r.Error)
		}
		done := send(Command{Kind: "complete", RequestID: reqID})
		if done.Error != nil {
			t.Fatalf("tap %d complete failed: %+v", i, done.Error)
		}
		if hapticID := done.EffectIDs["haptic"]; hapticID != "" {
			if ack := send(Command{Kind: "ack", RequestID: reqID, Receipt: &EffectReceipt{ID: hapticID, Capability: CapabilityHaptics, Status: EffectCompleted}}); ack.Error != nil {
				t.Fatalf("tap %d ack failed: %+v", i, ack.Error)
			}
		}
		ref := send(Command{Kind: "refresh-view", ViewRevision: viewRev})
		if ref.Error != nil || !ref.Changed || ref.ViewPatch == nil || ref.Screen != nil {
			t.Fatalf("tap %d expected incremental viewPatch: %+v", i, ref)
		}
		viewRev = ref.ViewRevision
	}
	if life != 240 {
		t.Fatalf("expected life=240 after 200 taps, got %d", life)
	}
	session := rt.sessions[opened.Instance]
	session.mu.Lock()
	actionCount, effectCount := len(session.actions), len(session.effects)
	session.mu.Unlock()
	if actionCount != maxActionReceipts/2 || effectCount > maxActionReceipts/2 {
		t.Fatalf("unexpected ledger sizes: actions=%d effects=%d", actionCount, effectCount)
	}
	for _, kind := range []string{"action", "complete"} {
		if replay := send(Command{Kind: kind, RequestID: "tap-1", Action: "inc"}); replay.Error == nil || replay.Error.Code != "conflict" || replay.Response != nil || life != 240 {
			t.Fatalf("reclaimed %s replay changed the outcome: life=%d reply=%+v", kind, life, replay)
		}
	}
	if recent := send(Command{Kind: "action", RequestID: "tap-169", Action: "inc"}); recent.Error != nil || recent.Response == nil || life != 240 {
		t.Fatalf("oldest retained receipt did not replay: life=%d reply=%+v", life, recent)
	}

	for i := 1; i <= 100; i++ {
		reqID := fmt.Sprintf("burst-%d", i)
		if r := send(Command{Kind: "action", RequestID: reqID, Action: "inc"}); r.Error != nil {
			t.Fatalf("burst %d action failed: %+v", i, r.Error)
		}
		if i == maxActionReceipts/2+1 && len(session.actions) != maxActionReceipts/2+1 {
			t.Fatalf("action admission did not keep settled replay window: %d", len(session.actions))
		}
		if r := send(Command{Kind: "complete", RequestID: reqID}); r.Error != nil {
			t.Fatalf("burst %d complete failed: %+v", i, r.Error)
		}
	}
	if life != 340 {
		t.Fatalf("expected life=340 after burst, got %d", life)
	}
	if replay := send(Command{Kind: "action", RequestID: "burst-100", Action: "inc"}); replay.Error != nil || life != 340 {
		t.Fatalf("recent request did not deduplicate: err=%+v life=%d", replay.Error, life)
	}

	if r := send(Command{Kind: "action", RequestID: "pres-start", Action: "confirm"}); r.Error != nil {
		t.Fatalf("presentation action failed: %+v", r.Error)
	}
	admitted := send(Command{Kind: "complete", RequestID: "pres-start"})
	if admitted.Error != nil || admitted.PresentationID == "" {
		t.Fatalf("presentation admission failed: %+v", admitted)
	}
	if r := send(Command{Kind: "respond", RequestID: "pres-finish", PresentationID: admitted.PresentationID, Choice: "reset"}); r.Error != nil {
		t.Fatalf("presentation respond failed: %+v", r.Error)
	}
	if r := send(Command{Kind: "complete", RequestID: "pres-finish"}); r.Error != nil || life != 40 {
		t.Fatalf("presentation settle failed: err=%+v life=%d", r.Error, life)
	}

	openedUnsettled := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: conn, Route: "/counter"})
	if openedUnsettled.Error != nil {
		t.Fatalf("open unsettled failed: %v", openedUnsettled.Error)
	}
	for i := 1; i <= maxActionReceipts; i++ {
		if r := send(Command{Instance: openedUnsettled.Instance, Kind: "action", RequestID: fmt.Sprintf("unsettled-%d", i), Action: "inc"}); r.Error != nil {
			t.Fatalf("unsettled action %d failed: %+v", i, r.Error)
		}
	}
	if overflow := send(Command{Instance: openedUnsettled.Instance, Kind: "action", RequestID: "unsettled-overflow", Action: "inc"}); overflow.Error == nil || overflow.Error.Code != "pending" {
		t.Fatalf("expected unsettled action cap to return pending, got %+v", overflow)
	}
}

func FuzzViewPatchRoundTrip(f *testing.F) {
	f.Add("before", "after", true)
	f.Add("", "🚲", false)
	f.Fuzz(func(t *testing.T, a, b string, reverse bool) {
		if len(a)+len(b) > 4096 {
			t.Skip()
		}
		one := TextNode(a, nil).WithID("a")
		two := TextNode(b, nil).WithID("b")
		prev := VStack(4, one, two)
		next := VStack(4, TextNode(b, nil).WithID("a"), TextNode(a, nil).WithID("b"))
		if reverse {
			next.Children[0], next.Children[1] = next.Children[1], next.Children[0]
		}
		patch, changed := DiffView(&prev, &next)
		if !changed {
			if !reflect.DeepEqual(prev, next) {
				t.Fatal("changed view reported as unchanged")
			}
			return
		}
		if patch == nil {
			t.Fatal("missing two-node patch")
		}
		result, err := ApplyViewPatch(&prev, patch)
		if err != nil || !reflect.DeepEqual(result, &next) {
			t.Fatalf("round trip failed: %v", err)
		}
		if !reflect.DeepEqual(prev, VStack(4, one, two)) {
			t.Fatal("patch mutated the baseline")
		}
	})
}

func BenchmarkViewRefresh(b *testing.B) {
	rows := make([]View, 100)
	for i := range rows {
		rows[i] = TextNode("old", nil).WithID(fmt.Sprint("row", i))
	}
	prev := VStack(4, rows...)
	rows = slices.Clone(rows)
	rows[50] = TextNode("updated", nil).WithID("row50")
	next := VStack(4, rows...)
	patch, changed := DiffView(&prev, &next)
	if !changed || patch == nil {
		b.Fatal("expected a patch")
	}
	b.Run("diff", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if p, _ := DiffView(&prev, &next); p == nil {
				b.Fatal("no patch")
			}
		}
	})
	b.Run("apply", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := ApplyViewPatch(&prev, patch); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("serialize", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := json.Marshal(next); err != nil {
				b.Fatal(err)
			}
		}
	})
}
