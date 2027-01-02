package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/renderertest"

	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func tapBox(id string, tap nativeui.ViewAction) nativeui.View {
	return sized(nativeui.Box(nativeui.TextNode(id, nil)).WithID(id), 100, 60).WithGestures(nativeui.ViewGestures{OnTap: &tap})
}

func motionCard(motion nativeui.ViewMotion) nativeui.View {
	return sized(nativeui.Box(nativeui.TextNode("Card", nil)).WithID("card"), 100, 100).WithMotion(motion)
}

func findViewOp(ops []viewOp, key string, kind viewOpKind) *viewOp {
	for i := range ops {
		if ops[i].key == key && ops[i].kind == kind {
			return &ops[i]
		}
	}
	return nil
}

func TestViewTapRunsOnReleaseInsideAndHonorsGuardInsets(t *testing.T) {
	root := nativeui.VStack(0, tapBox("plain", nativeui.ViewAction{Action: "tap", Values: map[string]string{"k": "v"}, FlashHex: "#FFFFFF80"}),
		tapBox("guarded", nativeui.ViewAction{Action: "guard", GuardInset: 10}),
		tapBox("edges", nativeui.ViewAction{Action: "edges", GuardInsets: &nativeui.EdgeInsets{Leading: 30}}),
	)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 400)
	if !vh.tap(vh.center("#plain")) || len(vh.calls) != 1 || vh.calls[0].action != "tap" || vh.calls[0].values["k"] != "v" || len(vh.host.flashes) != 1 {
		t.Fatalf("tap: calls=%+v flashes=%d", vh.calls, len(vh.host.flashes))
	}
	mustErrIf(t, !slices.ContainsFunc(vh.host.paintOps(vh.clock.now(), false), func(op viewOp) bool {
		return op.kind == viewOpBox && op.key == "" && op.box.fill.solid.A > 0.4 && op.box.fill.solid.R == 1
	}),
		"the wash is not drawn over the node")
	vh.clock.advance(viewFlashTime)
	vh.host.tick(vh.clock.now())
	mustErrIf(t, len(vh.host.flashes) != 0, "the wash did not fade out")
	p := vh.center("#plain")
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{p.X + 20, p.Y})
	vh.host.pointerUp(viewPoint{p.X + 20, p.Y}, true)
	mustErrIf(t, len(vh.calls) != 1, "a moved press tapped: %+v", vh.calls)
	guarded := vh.abs("#guarded")
	vh.tap(viewPoint{guarded.X + 5, guarded.Y + 30})
	vh.tap(viewPoint{guarded.X + 95, guarded.Y + 55})
	mustErrIf(t, len(vh.calls) != 1, "a tap in the guard margin ran: %+v", vh.calls)
	vh.tap(viewPoint{guarded.X + 50, guarded.Y + 30})
	edges := vh.abs("#edges")
	vh.tap(viewPoint{edges.X + 20, edges.Y + 30})
	vh.tap(viewPoint{edges.X + 90, edges.Y + 5})
	mustErrIf(t, len(vh.calls) != 3 || vh.calls[1].action != "guard" || vh.calls[2].action != "edges", "guarded taps: %+v", vh.calls)
}

func TestViewButtonsSwitchesAndDestinations(t *testing.T) {
	root := nativeui.VStack(4, nativeui.ButtonNode("Save", "save", map[string]string{"id": "7"}).WithID("save"),
		nativeui.View{Kind: nativeui.ViewButton, ID: "open", Label: "Open", Destination: "/next"},
		nativeui.View{Kind: nativeui.ViewButton, ID: "off", Label: "Off", Action: "save", Disabled: true},
		nativeui.SwitchNode("Wi-Fi", true, "wifi", map[string]string{"net": "home"}).WithID("wifi"),
	)
	vh := newViewHarness(t, root, 300, 400)
	for _, id := range []string{"#save", "#open", "#off", "#wifi"} {
		vh.tap(vh.center(id))
	}
	mustErrIf(t, len(vh.calls) != 2 || vh.calls[0].values["id"] != "7" || vh.calls[1].action != "wifi" ||
		vh.calls[1].values["checked"] != "false" || vh.calls[1].values["net"] != "home" || len(vh.opened) != 1 || vh.opened[0] != "/next",
		"calls %+v opened %v", vh.calls, vh.opened)
}

func TestViewPressesPassThroughNodesWithoutInput(t *testing.T) {
	root := nativeui.ZStack(nativeui.ButtonNode("Under", "under", nil).WithID("under"), nativeui.TextNode("A label over the button", nil).WithID("label"))
	vh := newViewHarness(t, root, 200, 100)
	vh.tap(viewPoint{100, 50})
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "under", "a label blocked the button: %+v", vh.calls)
}

func TestViewHoldDelaysRepeatsAndCancels(t *testing.T) {
	hold := sized(nativeui.Box().WithID("hold"), 100, 100).WithGestures(nativeui.ViewGestures{
		OnTap:  &nativeui.ViewAction{Action: "tap"},
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 300, RepeatMs: 100, DragCancelPt: 12},
	})
	vh := newViewHarness(t, nativeui.ZStack(hold), 100, 100)
	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	vh.clock.advance(299 * time.Millisecond)
	if acted, animating := vh.host.tick(vh.clock.now()); acted || !animating {
		t.Fatalf("before the delay: acted %v, animating %v", acted, animating)
	}
	for _, d := range []time.Duration{time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond} {
		vh.clock.advance(d)
		vh.host.tick(vh.clock.now())
	}
	vh.host.pointerUp(p, true)
	mustErrIf(t, len(vh.calls) != 3 || slices.ContainsFunc(vh.calls, func(c viewCall) bool { return c.action != "hold" }), "hold, two repeats and no tap: %+v", vh.calls)
	vh.calls = nil
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{p.X + 13, p.Y})
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(viewPoint{p.X + 13, p.Y}, true)
	vh.tap(p)
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "tap", "calls %+v", vh.calls)
}

func TestViewDragAndDropHighlightsAndDispatches(t *testing.T) {
	chip := sized(nativeui.Box(nativeui.TextNode("Apple", nil)).WithID("chip"), 60, 40).WithGestures(nativeui.ViewGestures{
		Draggable: &nativeui.DragSource{Payload: "apple", PreviewLabel: "Apple", MultiTouchRemove: true, ExcludeTargetID: "skip"},
	})
	bin := sized(nativeui.Box().WithID("bin"), 120, 80).WithGestures(nativeui.ViewGestures{
		DropTarget: &nativeui.DropZone{Action: "drop", Values: map[string]string{"zone": "basket"}, HighlightTintHex: "#00FF00"},
	})
	skip := sized(nativeui.Box().WithID("skip"), 120, 80).WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop"}})
	root := nativeui.VStack(20, chip, bin, skip)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 400)
	from, to := vh.center("#chip"), vh.center("#bin")
	vh.host.pointerDown(from, false)
	vh.host.pointerMove(viewPoint{from.X + 10, from.Y})
	vh.host.pointerMove(to)
	if press := vh.host.press; press == nil || !press.dragging || press.hover != "#bin" {
		t.Fatalf("press %+v", vh.host.press)
	}
	ops := vh.host.paintOps(vh.clock.now(), false)
	highlight := slices.ContainsFunc(ops, func(op viewOp) bool {
		return op.kind == viewOpBox && op.box.fill.solid.G == 1 && op.box.fill.solid.R == 0
	})
	puck := slices.ContainsFunc(ops, func(op viewOp) bool {
		return op.kind == viewOpText && len(op.text.lines) == 1 && op.text.lines[0] == "Apple" && op.key == ""
	})
	mustErrIf(t, !highlight || !puck, "highlight %v, preview %v", highlight, puck)
	if _, animating := vh.host.tick(vh.clock.now()); !animating || !vh.host.pointerUp(to, true) {
		t.Fatal("drag did not animate or drop")
	}
	got := vh.calls[0]
	mustErrIf(t, got.action != "drop" || got.values["dragPayload"] != "apple" || got.values["dropTarget"] != "bin" ||
		got.values["count"] != "1" || got.values["remove"] != "false" || got.values["zone"] != "basket",
		"drop %+v", got)
	vh.calls = nil
	for _, dst := range []viewPoint{vh.center("#skip"), to} {
		vh.host.pointerDown(from, true)
		vh.host.pointerMove(dst)
		vh.host.pointerUp(dst, true)
	}
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].values["remove"] != "true" || vh.calls[0].values["count"] != "-1", "calls %+v", vh.calls)
}

func TestViewMotionPansRubberBandsAndSnaps(t *testing.T) {
	card := motionCard(nativeui.ViewMotion{Axis: "x", MinX: 0, MaxX: 200, RubberBand: true, SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 200}},
		OnSnap:   &nativeui.ViewAction{Action: "snapped", Values: map[string]string{"panel": "a"}},
		Bindings: []nativeui.MotionBinding{{TargetID: "shade", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1, Clamp: true}},
	})
	root := nativeui.ZStack(card, sized(nativeui.Box().WithID("shade"), 50, 50))
	root.Align = "top-leading"
	vh := newViewHarness(t, root, 400, 300)
	start := vh.center("#card")
	vh.host.pointerDown(start, false)
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 100, start.Y + 30})
	ms := vh.host.motionState(vh.item("#card"))
	mustErrIf(t, !viewNear(ms.tx, 100) || ms.ty != 0 || !viewNear(vh.host.visualsAt(vh.clock.now())[vh.item("#shade").index].alpha, 0.5), "pan x: tx=%v ty=%v", ms.tx, ms.ty)
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 320, start.Y})
	mustErrIf(t, ms.tx <= 200 || ms.tx >= 320, "rubber band: %v", ms.tx)
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 330, start.Y})
	mustErrIf(t, vh.host.pointerUp(viewPoint{start.X + 330, start.Y}, true) || !ms.settling || ms.toX != 200 || ms.snap != "open", "settle %+v", ms)
	vh.clock.advance(100 * time.Millisecond)
	if acted, animating := vh.host.tick(vh.clock.now()); acted || !animating {
		t.Fatalf("mid-settle: acted %v animating %v", acted, animating)
	}
	vh.clock.advance(time.Second)
	if acted, _ := vh.host.tick(vh.clock.now()); !acted || ms.tx != 200 || ms.settling {
		t.Fatalf("settled: acted %v, tx %v", acted, ms.tx)
	}
	got := vh.calls[0]
	mustErrIf(t, got.action != "snapped" || got.values["snapId"] != "open" || got.values["x"] != "200" || got.values["y"] != "0" || got.values["panel"] != "a", "snap call %+v", got)
	if !viewNear(vh.center("#card").X, start.X+200) {
		t.Fatalf("card center %v, want %v", vh.center("#card").X, start.X+200)
	}
	vh.set(root, 400, 300)
	if ms := vh.host.motionState(vh.item("#card")); ms.tx != 200 {
		t.Fatalf("after a patch the card is at %v", ms.tx)
	}
}

func TestViewMotionInitialSnapAndPressBindings(t *testing.T) {
	card := motionCard(nativeui.ViewMotion{Axis: "y", MaxY: 300, InitialSnapID: "half", SnapPoints: []nativeui.MotionSnap{{ID: "top"}, {ID: "half", Y: 150}}})
	button := sized(nativeui.Box().WithID("press"), 80, 40).WithMotion(nativeui.ViewMotion{Axis: "press",
		Bindings: []nativeui.MotionBinding{{Input: "press", Property: "scale", InputMin: 0, InputMax: 1, OutputMin: 1, OutputMax: 0.9}}})
	root := nativeui.VStack(0, card, button)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 600)
	if ms := vh.host.motionState(vh.item("#card")); ms.ty != 150 {
		t.Fatalf("initial snap ty %v", ms.ty)
	}
	p := vh.center("#press")
	vh.host.pointerDown(p, false)
	if m := vh.host.visualsAt(vh.clock.now())[vh.item("#press").index].m; !viewNear(m.a, 0.9) {
		t.Fatalf("pressed scale %v", m.a)
	}
	vh.host.pointerUp(p, true)
	if m := vh.host.visualsAt(vh.clock.now())[vh.item("#press").index].m; !viewNear(m.a, 1) {
		t.Fatalf("released scale %v", m.a)
	}
}

func TestViewTransformsMoveHitTestingAndOpacityHides(t *testing.T) {
	zero := 0.0
	moved := tapBox("moved", nativeui.ViewAction{Action: "moved"})
	moved.Style.OffsetX, moved.Style.OffsetY = 150, 20
	hidden := tapBox("hidden", nativeui.ViewAction{Action: "hidden"})
	hidden.Style.Opacity = &zero
	turned := tapBox("turned", nativeui.ViewAction{Action: "turned"})
	turned.Style.RotationDeg, turned.Style.Scale = 90, 0.5
	root := nativeui.VStack(0, moved, hidden, turned)
	root.Align = "leading"
	vh := newViewHarness(t, root, 400, 400)
	box, turnedBox := vh.abs("#moved"), vh.abs("#turned")
	for _, pt := range []viewPoint{{box.X + 10, box.Y + 10}, {box.X + 160, box.Y + 30}, vh.center("#hidden"), {turnedBox.X + 5, turnedBox.Y + 30}, {turnedBox.X + 50, turnedBox.Y + 30}} {
		vh.tap(pt)
	}
	mustErrIf(t, len(vh.calls) != 2 || vh.calls[0].action != "moved" || vh.calls[1].action != "turned", "calls %+v", vh.calls)
}

func TestViewWheelScrollsAndKeepsOffsetsAcrossPatches(t *testing.T) {
	rows := func(n int, label string) []nativeui.View {
		out := make([]nativeui.View, n)
		for i := range n {
			out[i] = nativeui.ButtonNode(label+string(rune('A'+i)), "row", map[string]string{"row": string(rune('A' + i))})
		}
		return out
	}
	vh := newViewHarness(t, nativeui.VStack(0, nativeui.ScrollView("vertical", rows(20, "Row ")...).WithID("list")), 300, 200)
	if !vh.host.wheel(viewPoint{100, 100}, 0, -1) || vh.host.nodeState("#list").scrollY != viewWheelPixels {
		t.Fatalf("wheel scroll failed: offset %v", vh.host.nodeState("#list").scrollY)
	}
	vh.tap(viewPoint{100, 20})
	if vh.calls[0].values["row"] != "B" {
		t.Fatalf("tapped %+v", vh.calls[0])
	}
	vh.set(nativeui.VStack(0, nativeui.ScrollView("vertical", rows(20, "Item ")...).WithID("list")), 300, 200)
	mustErrIf(t, vh.host.nodeState("#list").scrollY != viewWheelPixels, "a patch lost the scroll offset")
	vh.host.wheel(viewPoint{100, 100}, 0, -100)
	_, limit := vh.item("#list").scrollLimit()
	if vh.host.nodeState("#list").scrollY != limit {
		t.Fatalf("offset %v, limit %v", vh.host.nodeState("#list").scrollY, limit)
	}
	vh.set(nativeui.VStack(0, nativeui.ScrollView("vertical", rows(5, "Row ")...).WithID("list")), 300, 200)
	_, limit = vh.item("#list").scrollLimit()
	if got := vh.host.nodeState("#list").scrollY; got != limit {
		t.Fatalf("offset %v after shrink, limit %v", got, limit)
	}
	strip := nativeui.ScrollView("horizontal", rows(20, "Tab ")...).WithID("strip").WithStyle(nativeui.ViewStyle{Height: 50})
	vh.set(nativeui.VStack(0, strip), 300, 200)
	if !vh.host.wheel(viewPoint{100, 25}, 0, -1) || vh.host.nodeState("#strip").scrollX != viewWheelPixels {
		t.Fatalf("horizontal offset %v", vh.host.nodeState("#strip").scrollX)
	}
	vh.set(nativeui.VStack(0), 300, 200)
	if _, kept := vh.host.states["#strip"]; kept {
		t.Fatal("removed node kept its state")
	}
}

func TestViewKeyboardFocusVisitsTargets(t *testing.T) {
	root := nativeui.VStack(0, nativeui.TextNode("Title", nil), nativeui.ButtonNode("One", "one", nil).WithID("one"), tapBox("two", nativeui.ViewAction{Action: "two"}),
		nativeui.View{Kind: nativeui.ViewButton, ID: "off", Label: "Off", Action: "one", Disabled: true},
		nativeui.SwitchNode("Three", false, "three", nil).WithID("three"),
	)
	vh := newViewHarness(t, root, 300, 600)
	var visited []string
	for vh.host.focusStep(false) {
		visited = append(visited, vh.host.focus)
	}
	mustErrIf(t, !slices.Equal(visited, []string{"#one", "#two", "#three"}), "focus visited %v", visited)
	vh.host.focusEdge(true)
	if vh.host.focus != "#three" || !vh.host.activateFocus() || vh.calls[0].values["checked"] != "true" {
		t.Fatalf("focus %q, calls %+v", vh.host.focus, vh.calls)
	}
	vh.host.focusStep(true)
	vh.host.activateFocus()
	if vh.calls[1].action != "two" {
		t.Fatalf("calls %+v", vh.calls)
	}
}

func TestViewFocusRevealsTargetsInScrollAreas(t *testing.T) {
	rows := make([]nativeui.View, 12)
	for i := range rows {
		rows[i] = nativeui.ButtonNode("Row", "row", nil).WithID("row" + string(rune('a'+i)))
	}
	vh := newViewHarness(t, nativeui.VStack(0, nativeui.ScrollView("vertical", rows...).WithID("list")), 300, 120)
	vh.host.focusEdge(true)
	_, limit := vh.item("#list").scrollLimit()
	if got := vh.host.nodeState("#list").scrollY; got != limit {
		t.Fatalf("offset %v, want the end %v", got, limit)
	}
}

func TestViewAnimationsSampleAndDoNotReplayAfterPatches(t *testing.T) {
	for _, c := range []struct {
		kind    string
		elapsed time.Duration
		check   func(viewAnimSample) bool
		running bool
	}{
		{"spin", 600 * time.Millisecond, func(s viewAnimSample) bool { return viewNear(s.rotation, 180) }, true},
		{"spin", 3 * time.Second, func(s viewAnimSample) bool { return s.rotation >= 0 && s.rotation < 360 }, true},
		{"pulse", 550 * time.Millisecond, func(s viewAnimSample) bool { return viewNear(s.opacity, 1) }, true},
		{"flip-y", 500 * time.Millisecond, func(s viewAnimSample) bool { return viewNear(s.scaleX, -1) }, true},
		{"ease-out", 0, func(s viewAnimSample) bool { return viewNear(s.opacity, 0) }, true},
		{"ease-out", time.Second, func(s viewAnimSample) bool { return viewNear(s.opacity, 1) }, false},
		{"fade-out", time.Second, func(s viewAnimSample) bool { return viewNear(s.opacity, 0) }, false},
		{"spring", time.Second, func(s viewAnimSample) bool { return viewNear(s.scale, 1) }, false},
	} {
		if s, running := sampleViewAnimation(&nativeui.ViewAnimation{Kind: c.kind}, c.elapsed); !c.check(s) || running != c.running {
			t.Errorf("%s at %v: %+v running %v", c.kind, c.elapsed, s, running)
		}
	}
	if s, running := sampleViewAnimation(&nativeui.ViewAnimation{Kind: "spin", DurationMs: 100, RepeatCount: 2}, time.Second); running || s.rotation != 0 {
		t.Errorf("a counted spin still runs: %+v", s)
	}
	if s, _ := sampleViewAnimation(&nativeui.ViewAnimation{Kind: "ease-out", DelayMs: 200}, 100*time.Millisecond); s.opacity != 0 {
		t.Errorf("ease-out shows before its delay: %+v", s)
	}
	fade := nativeui.TextNode("Saved", nil).WithID("toast").WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 400})
	vh := newViewHarness(t, nativeui.VStack(0, fade), 300, 100)
	started := vh.host.nodeState("#toast").animStart
	vh.clock.advance(time.Second)
	if _, animating := vh.host.tick(vh.clock.now()); animating || vh.host.visualsAt(vh.clock.now())[vh.item("#toast").index].alpha != 0 {
		t.Fatal("finished fade still animating or visible")
	}
	vh.set(nativeui.VStack(4, fade), 300, 100)
	mustErrIf(t, vh.host.nodeState("#toast").animStart != started, "a patch replayed a one-shot animation")
	vh.set(nativeui.VStack(4, fade.WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 800})), 300, 100)
	mustErrIf(t, vh.host.nodeState("#toast").animStart == started, "a changed animation did not start again")
}

func TestViewPaintOpsDrawTheTree(t *testing.T) {
	path := "M 4 4 L 20 4 L 12 20 Z"
	root := nativeui.VStack(8,
		nativeui.TextNode("Heading", &nativeui.TextStyle{Size: 20, Weight: "bold", ColorHex: "#FF0000", Align: "center", Shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 2, DY: 1}}).WithID("title"),
		nativeui.Box().WithID("card").WithStyle(nativeui.ViewStyle{Height: 40, Width: 200,
			Background: nativeui.LinearGradientFill(90, nativeui.ColorStop{ColorHex: "#000000"}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 1}),
			Border:     &nativeui.BorderStyle{ColorHex: "#00FF00", Width: 2, Radius: 12}}),
		nativeui.VectorNode(path, "#0000FF", 2, 24).WithID("icon"),
		nativeui.DividerNode("", 0).WithID("rule"),
		nativeui.SwitchNode("On", true, "", nil).WithID("toggle"),
	)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 400)
	vh.host.content.theme = &nativeui.ScreenTheme{Background: nativeui.Solid("#101010"), AccentHex: "#FF8800"}
	ops := vh.host.paintOps(vh.clock.now(), false)
	if ops[0].kind != viewOpBox || ops[0].box.fill.solid.key() != "101010ff" {
		t.Fatalf("theme background %+v", ops[0])
	}
	if title := findViewOp(ops, "#title", viewOpText); title == nil || title.text.font.size != 20 || !title.text.font.bold || title.text.align != "center" || title.text.ink.R != 1 || title.text.shadow == nil {
		t.Fatalf("title %+v", title)
	}
	if card := findViewOp(ops, "#card", viewOpBox); card == nil || card.box.fill.gradient == nil || card.box.borderWidth != 2 || card.box.radius != 12 {
		t.Fatalf("card %+v", card)
	}
	if icon := findViewOp(ops, "#icon", viewOpVector); icon == nil || icon.vector.path != path || icon.vector.thickness != 2 || icon.w != 24 {
		t.Fatalf("icon %+v", icon)
	}
	if rule := findViewOp(ops, "#rule", viewOpBox); rule == nil || rule.h != 1 || rule.w != 300 || rule.box.fill.solid != viewDividerInk {
		t.Fatalf("rule %+v", rule)
	}
	mustErrIf(t, !slices.ContainsFunc(ops, func(op viewOp) bool {
		return op.key == "#toggle" && op.kind == viewOpBox && op.box.fill.solid.key() == "ff8800ff"
	}),
		"the checked switch does not use the accent")
}

func TestViewPatchCancelsRetainedDragAndHoverWhenGesturesDisappear(t *testing.T) {
	source := sized(nativeui.Box().WithID("src"), 80, 60).WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{Payload: "card", PreviewLabel: "Card"}})
	target := sized(nativeui.Box().WithID("dst"), 80, 60).WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop", HighlightTintHex: "#FFAA00"}})
	row := func(a, b nativeui.View) nativeui.View { r := nativeui.HStack(20, a, b); r.Align = "top"; return r }
	vh := newViewHarness(t, row(source, target), 300, 120)
	from, to := vh.center("#src"), vh.center("#dst")
	mustErrIf(t, !vh.host.pointerDown(from, false), "pointerDown did not start on draggable")
	vh.host.pointerMove(to)
	if vh.host.press == nil || !vh.host.press.dragging || vh.host.press.hover != "#dst" {
		t.Fatalf("expected active drag hovering #dst, got %+v", vh.host.press)
	}
	vh.set(row(source, sized(nativeui.Box().WithID("dst"), 80, 60)), 300, 120)
	if vh.host.press.hover != "" || !vh.host.press.dragging || vh.host.press.drag != "#src" {
		t.Fatalf("hover/drag mismatch after DropTarget removal: %+v", vh.host.press)
	}
	_ = vh.host.paintOps(vh.clock.now(), false)
	vh.host.pointerMove(viewPoint{to.X + 2, to.Y})
	vh.set(row(sized(nativeui.Box().WithID("src"), 80, 60), target), 300, 120)
	if vh.host.press.drag != "" || vh.host.press.dragging || vh.host.press.hover != "" {
		t.Fatalf("drag retained after Draggable removal: %+v", vh.host.press)
	}
	_ = vh.host.paintOps(vh.clock.now(), false)
	vh.host.pointerMove(to)
	if vh.host.pointerUp(to, true) || len(vh.calls) != 0 {
		t.Fatalf("cancelled drag dispatched: %+v", vh.calls)
	}
}

func TestViewPatchCancelsRetainedPressTargetsWhenDisabledOrRemoved(t *testing.T) {
	holdNode := sized(nativeui.Box().WithID("hold"), 80, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 100}, OnTap: &nativeui.ViewAction{Action: "tap"},
	})
	vh := newViewHarness(t, nativeui.VStack(0, holdNode), 200, 120)
	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	if vh.host.press == nil || vh.host.press.hold != "#hold" || vh.host.press.tap != "#hold" {
		t.Fatalf("expected hold and tap targets, got %+v", vh.host.press)
	}
	vh.set(nativeui.VStack(0, sized(nativeui.Box().WithID("hold"), 80, 60)), 200, 120)
	if vh.host.press.hold != "" || vh.host.press.tap != "" {
		t.Fatalf("press retained removed gestures: %+v", vh.host.press)
	}
	vh.clock.advance(200 * time.Millisecond)
	if acted, _ := vh.host.tick(vh.clock.now()); acted || vh.host.pointerUp(p, true) || len(vh.calls) != 0 {
		t.Fatalf("removed gestures still fired: acted=%v calls=%+v", acted, vh.calls)
	}
}

func TestViewPatchReplacesStateWhenKindChangesUnderSameID(t *testing.T) {
	motion := nativeui.ViewMotion{Axis: "x", MaxX: 200, InitialSnapID: "start", SnapPoints: []nativeui.MotionSnap{{ID: "start", X: 20}}}
	gesture := nativeui.ViewGestures{OnTap: &nativeui.ViewAction{Action: "tap", FlashHex: "#FFFFFF80"}, Motion: &motion}
	makeNode := func(node nativeui.View) nativeui.View {
		return sized(node.WithID("card"), 100, 60).WithGestures(gesture).WithAnimation(nativeui.ViewAnimation{Kind: "ease-out", DurationMs: 400})
	}
	vh := newViewHarness(t, nativeui.ZStack(makeNode(nativeui.TextNode("Old", nil))), 300, 120)
	vh.clock.advance(time.Second)
	p := vh.center("#card")
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{X: p.X + 50, Y: p.Y})
	if old := vh.host.motionState(vh.item("#card")); old.tx != 70 || !old.pressed || len(vh.host.flashes) != 1 {
		t.Fatalf("old node did not accumulate state: %+v", old)
	}
	vh.set(nativeui.ZStack(makeNode(nativeui.Box(nativeui.TextNode("New", nil)))), 300, 120)
	if rep := vh.host.motionState(vh.item("#card")); rep.tx != 20 || rep.pressed {
		t.Fatalf("new kind inherited old motion: %+v", rep)
	}
	if v := vh.host.visualsAt(vh.clock.now())[vh.item("#card").index]; v.alpha != 0 || vh.host.focus != "" || len(vh.host.flashes) != 0 || vh.host.press.panning {
		t.Fatalf("new kind inherited animation, focus or press: alpha %v focus %q flashes %d press %+v", v.alpha, vh.host.focus, len(vh.host.flashes), vh.host.press)
	}
	vh.clock.advance(time.Second)
	vh.host.pointerUp(vh.center("#card"), true)
	mustErrIf(t, len(vh.calls) != 0, "release activated a replacement node: %+v", vh.calls)
}

func TestViewPatchClearsFocusAndMotionForUnavailableTargets(t *testing.T) {
	card := motionCard(nativeui.ViewMotion{Axis: "x", MaxX: 200})
	card.Gestures.OnTap = &nativeui.ViewAction{Action: "tap"}
	vh := newViewHarness(t, nativeui.ZStack(card), 300, 120)
	p := vh.center("#card")
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{X: p.X + 30, Y: p.Y})
	state := vh.host.motionState(vh.item("#card"))
	if !state.pressed || !vh.host.press.panning || vh.host.focus != "#card" {
		t.Fatalf("did not start a focused pan: %+v", vh.host.press)
	}
	disabled := card
	disabled.Disabled = true
	vh.set(nativeui.ZStack(disabled), 300, 120)
	if state.pressed || vh.host.press.motion != "" || vh.host.press.panning || vh.host.focus != "" {
		t.Fatalf("disabled node kept focus or pan: %+v, focus %q", vh.host.press, vh.host.focus)
	}
	vh.host.pointerUp(p, true)
	vh.set(nativeui.ZStack(card.WithGestures(nativeui.ViewGestures{OnTap: &nativeui.ViewAction{Action: "tap"}})), 300, 120)
	mustErrIf(t, vh.host.nodeState("#card").motion != nil, "motion state retained after motion gesture removed")
	vh.host.update(viewContent{}, viewSize{W: 300, H: 120}, nil)
	mustErrIf(t, len(vh.host.states) != 0 || len(vh.host.accElements("view", image.Point{}, true)) != 0, "clearing the tree kept state or accessibility elements")
}

func TestViewDisabledControlsAreInertAcrossInputPaths(t *testing.T) {
	disabled := sized(nativeui.Box().WithID("disabled"), 100, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold"}, OnTap: &nativeui.ViewAction{Action: "tap"}, Motion: &nativeui.ViewMotion{Axis: "x", MaxX: 100},
	})
	disabled.Disabled = true
	vh := newViewHarness(t, nativeui.ZStack(disabled.WithGestures(nativeui.ViewGestures{OnHold: &nativeui.HoldAction{Action: "hold"}})), 200, 100)
	it := vh.item("#disabled")
	mustErrIf(t, viewInteractive(it.view) || vh.host.targetable(it) || vh.host.focusEdge(false) || vh.host.pointerDown(vh.center("#disabled"), false),
		"disabled hold target took pointer or keyboard focus")
	vh.set(nativeui.ZStack(disabled), 200, 100)
	if it = vh.item("#disabled"); viewTappable(it.view) || vh.host.activate(it) || len(vh.calls) != 0 {
		t.Fatal("direct activation dispatched a disabled action")
	}
	disabled.Children = []nativeui.View{nativeui.ButtonNode("Child", "child", nil).WithID("child")}
	vh.set(nativeui.ZStack(disabled), 200, 100)
	if !vh.host.pointerDown(vh.center("#child"), false) || vh.host.press.hold != "" || vh.host.press.motion != "" || vh.host.press.tap != "#child" {
		t.Fatalf("enabled child/disabled ancestor mismatch: %+v", vh.host.press)
	}
}

func TestViewRejectsDisabledInFlightGestureTargets(t *testing.T) {
	driver := motionCard(nativeui.ViewMotion{Axis: "x", MaxX: 100})
	driver.Gestures.OnHold, driver.Disabled = &nativeui.HoldAction{Action: "hold"}, true
	source := sized(nativeui.Box().WithID("source"), 60, 60).WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{Payload: "card"}})
	target := sized(nativeui.Box().WithID("target"), 60, 60).WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop"}})
	root := nativeui.HStack(10, driver, source, target)
	vh := newViewHarness(t, root, 300, 100)
	p := vh.center("#card")
	vh.host.press = &viewPress{hold: "#card", holdCancel: 100, motion: "#card", panning: true, start: p, last: p, lastTime: vh.clock.now()}
	vh.host.pointerMove(viewPoint{X: p.X + 50, Y: p.Y})
	ms := vh.host.motionState(vh.item("#card"))
	mustErrIf(t, ms.tx != 0, "a stale pan moved the disabled node to %v", ms.tx)
	ms.tx = 120
	if acted, _ := vh.host.tick(vh.clock.now()); acted || len(vh.calls) != 0 {
		t.Fatalf("a stale hold fired: %+v", vh.calls)
	}
	vh.host.pointerUp(p, true)
	mustErrIf(t, ms.settling, "a stale release settled a disabled motion driver")
	for _, disabledKey := range []string{"source", "target"} {
		t.Run(disabledKey, func(t *testing.T) {
			patched := root
			patched.Children = slices.Clone(root.Children)
			for i := range patched.Children {
				patched.Children[i].Disabled = patched.Children[i].ID == disabledKey
			}
			vh.set(patched, 300, 100)
			press := &viewPress{drag: "#source", hover: "#target", dragging: true}
			mustErrIf(t, vh.host.drop(press), "a stale drag dispatched with a disabled source or target")
			vh.host.dragOver(press, vh.center("#target"))
			mustErrIf(t, press.hover != "" || (disabledKey == "source" && press.dragging), "disabled %s still participated in drag: %+v", disabledKey, press)
		})
	}
}

func TestViewHoldFiresOnceAndIgnoresCancelledTap(t *testing.T) {
	hold := sized(nativeui.Box().WithID("hold"), 100, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 1}, OnTap: &nativeui.ViewAction{Action: "tap", GuardInset: 10},
	})
	vh := newViewHarness(t, nativeui.ZStack(hold), 200, 100)
	box := vh.abs("#hold")
	edge := viewPoint{X: box.X + 3, Y: box.Y + 20}
	vh.host.pointerDown(edge, false)
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(edge, true)
	mustErrIf(t, len(vh.calls) != 0, "hold in the guard margin ran: %+v", vh.calls)
	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	vh.clock.advance(49 * time.Millisecond)
	if acted, _ := vh.host.tick(vh.clock.now()); acted {
		t.Fatal("the hold fired before its 50 ms floor")
	}
	vh.clock.advance(time.Millisecond)
	if acted, _ := vh.host.tick(vh.clock.now()); !acted || vh.host.press.tap != "" {
		t.Fatal("the hold did not fire and clear the pending tap")
	}
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(p, true)
	vh.host.pointerDown(p, false)
	vh.host.pointerUp(p, false)
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "hold", "repeated hold or cancelled tap dispatched: %+v", vh.calls)
}

func TestViewMotionDoesNotEmitCancelledOrRemovedSnap(t *testing.T) {
	for _, tc := range []struct {
		name   string
		commit bool
		patch  func(*nativeui.View)
	}{
		{"cancelled pan", false, func(*nativeui.View) {}},
		{"disabled driver", true, func(v *nativeui.View) { v.Disabled = true }},
		{"removed snap point", true, func(v *nativeui.View) {
			m := *v.Gestures.Motion
			m.SnapPoints = m.SnapPoints[:1]
			*v = v.WithMotion(m)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := motionCard(nativeui.ViewMotion{Axis: "x", MaxX: 100, SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 100}}, OnSnap: &nativeui.ViewAction{Action: "snap"}})
			vh := newViewHarness(t, nativeui.ZStack(card), 300, 120)
			p := vh.center("#card")
			vh.host.pointerDown(p, false)
			p.X += 75
			vh.clock.advance(time.Second)
			vh.host.pointerMove(p)
			vh.host.pointerUp(p, tc.commit)
			if state := vh.host.motionState(vh.item("#card")); !state.settling || state.snap != "open" {
				t.Fatalf("pan did not spring toward an open snap: %+v", state)
			}
			tc.patch(&card)
			vh.set(nativeui.ZStack(card), 300, 120)
			vh.clock.advance(time.Second)
			vh.host.tick(vh.clock.now())
			mustErrIf(t, len(vh.calls) != 0, "invalid snap emitted an action: %+v", vh.calls)
		})
	}
}

func TestViewPatchUpdatesDropRulesDuringDrag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exclude bool
	}{{"removal no longer allowed", false}, {"target newly excluded", true}} {
		t.Run(tc.name, func(t *testing.T) {
			source := sized(nativeui.Box().WithID("source"), 80, 60).WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{Payload: "item", MultiTouchRemove: true}})
			target := sized(nativeui.Box().WithID("target"), 80, 60).WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop"}})
			vh := newViewHarness(t, nativeui.HStack(20, source, target), 300, 120)
			p := vh.center("#target")
			vh.host.pointerDown(vh.center("#source"), true)
			vh.host.pointerMove(p)
			if press := vh.host.press; press.hover != "#target" || !press.remove {
				t.Fatalf("expected a removal drag: %+v", press)
			}
			updated := *source.Gestures.Draggable
			updated.MultiTouchRemove = false
			if tc.exclude {
				updated.ExcludeTargetID = "target"
			}
			vh.set(nativeui.HStack(20, source.WithGestures(nativeui.ViewGestures{Draggable: &updated}), target), 300, 120)
			vh.host.pointerUp(p, true)
			if tc.exclude {
				mustErrIf(t, len(vh.calls) != 0, "newly excluded target received %+v", vh.calls)
			} else if len(vh.calls) != 1 || vh.calls[0].values["remove"] != "false" || vh.calls[0].values["count"] != "1" {
				t.Fatalf("removed modifier persisted in %+v", vh.calls)
			}
		})
	}
}

func TestViewDragTakesPriorityAndCapsSwirlCount(t *testing.T) {
	source := sized(nativeui.Box().WithID("source"), 80, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 50}, Motion: &nativeui.ViewMotion{Axis: "x", MaxX: 100},
		Draggable: &nativeui.DragSource{Payload: "item", SwirlMultiply: true, SwirlMax: 2},
	})
	target := sized(nativeui.Box().WithID("target"), 120, 100).WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop"}})
	vh := newViewHarness(t, nativeui.HStack(20, source, target), 300, 120)
	vh.host.pointerDown(vh.center("#source"), false)
	vh.clock.advance(time.Second)
	if acted, _ := vh.host.tick(vh.clock.now()); acted || vh.host.press.motion != "" {
		t.Fatalf("hold or motion preempted the drag: %+v", vh.host.press)
	}
	center := vh.center("#target")
	for i := range 36 {
		angle := float64(i) * math.Pi / 4
		vh.host.pointerMove(viewPoint{X: center.X + 24*math.Cos(angle), Y: center.Y + 24*math.Sin(angle)})
	}
	if vh.host.press.count != 2 {
		t.Fatalf("swirl count %d, want cap 2", vh.host.press.count)
	}
	vh.host.pointerUp(center, false)
	mustErrIf(t, len(vh.calls) != 0, "cancelled drop dispatched: %+v", vh.calls)
}

func TestViewAccessibilityOmitsHiddenClippedAndInertTargets(t *testing.T) {
	zero := 0.0
	hidden := nativeui.ButtonNode("Hidden", "hidden", nil).WithStyle(nativeui.ViewStyle{Opacity: &zero})
	clipped := sized(nativeui.Box(nativeui.ButtonNode("Clipped", "clipped", nil).WithStyle(nativeui.ViewStyle{OffsetX: 125})).WithStyle(nativeui.ViewStyle{ClipToBounds: true}), 100, 50)
	vh := newViewHarness(t, nativeui.VStack(0, hidden, clipped, nativeui.ButtonNode("Inert", "", nil)), 220, 160)
	elements := vh.host.accElements("view", image.Point{}, false)
	for _, e := range elements {
		mustErrIf(t, e.Name == "Hidden" || e.Name == "Clipped" || (e.Name == "Inert" && (e.Enabled || e.Focusable)), "unexpected element exposure: %+v", e)
	}
	mustErrIf(t, !slices.ContainsFunc(elements, func(e accElement) bool { return e.Name == "Inert" }), "inert button lost its accessible name")
}

func TestViewLightAppearanceUsesReadablePalette(t *testing.T) {
	root := nativeui.VStack(8, nativeui.TextNode("Light heading", nil).WithID("heading"), nativeui.ButtonNode("Continue", "go", nil).WithID("btn"),
		nativeui.SwitchNode("Notifications", false, "toggle", nil).WithID("sw"),
		nativeui.DividerNode("", 1).WithID("div"),
		nativeui.VectorNode("M 2 2 L 18 18", "", 2, 20).WithID("vec"),
	)
	vh := newViewHarness(t, root, 320, 260)
	vh.host.content.theme = &nativeui.ScreenTheme{Appearance: "light"}
	ops := vh.host.paintOps(vh.clock.now(), false)
	if len(ops) == 0 || ops[0].kind != viewOpBox || ops[0].key != "" || ops[0].box.fill.solid != viewBgLight {
		t.Fatalf("expected light pane background, got %+v", ops[0])
	}
	if op := findViewOp(ops, "#heading", viewOpText); op == nil || op.text.ink != viewInkLight {
		t.Fatalf("light text op %+v", op)
	}
	if op := findViewOp(ops, "#btn", viewOpBox); op == nil || op.box.fill.solid != viewControlLight || op.box.border.solid != viewControlRimLight {
		t.Fatalf("light button box %+v", op)
	}
	if op := findViewOp(ops, "#btn", viewOpText); op == nil || op.text.ink != viewInkLight {
		t.Fatalf("light button text %+v", op)
	}
	if op := findViewOp(ops, "#sw", viewOpBox); op == nil || op.box.fill.solid != viewControlRimLight {
		t.Fatalf("light switch track %+v", op)
	}
	if op := findViewOp(ops, "#sw", viewOpText); op == nil || op.text.ink != viewInkLight {
		t.Fatalf("light switch text %+v", op)
	}
	if op := findViewOp(ops, "#div", viewOpBox); op == nil || op.box.fill.solid != viewDividerInkLight {
		t.Fatalf("light divider %+v", op)
	}
	if op := findViewOp(ops, "#vec", viewOpVector); op == nil || op.vector.color != viewInkLight {
		t.Fatalf("light vector %+v", op)
	}
}

const viewTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAABCAYAAAD0In+KAAAAD0lEQVR4nGNgYGD4D8QMAAUEAQCwBUiSAAAAAElFTkSuQmCC"

func TestViewGridPlacesColumnsAndAdaptsToWidth(t *testing.T) {
	cell := func(id string) nativeui.View { return sized(nativeui.Box().WithID(id), 0, 30) }
	grid := nativeui.GridNode(3, 10, cell("a"), cell("b"), cell("c"), cell("d")).WithID("grid")
	vh := newViewHarness(t, nativeui.VStack(0, grid), 320, 400)
	for key, want := range map[string]viewRect{
		"#a": {0, 0, 100, 30}, "#b": {110, 0, 100, 30}, "#c": {220, 0, 100, 30}, "#d": {0, 40, 100, 30},
	} {
		if got := vh.abs(key); !rectNear(got, want) {
			t.Errorf("%s at %+v, want %+v", key, got, want)
		}
	}
	if h := vh.item("#grid").frame.H; !viewNear(h, 70) {
		t.Errorf("grid height %v, want 70", h)
	}
	adaptive := nativeui.AdaptiveGridNode(90, 8, cell("a"), cell("b"), cell("c"), cell("d"), cell("e")).WithID("grid")
	adaptive.ColumnSpacing = 4
	vh.set(nativeui.VStack(0, adaptive), 300, 400)
	if got := vh.abs("#d"); !rectNear(got, viewRect{0, 38, 292.0 / 3, 30}) {
		t.Errorf("adaptive #d at %+v", got)
	}
	vh.set(nativeui.VStack(0, adaptive), 200, 400)
	if got := vh.abs("#c"); !viewNear(got.X, 0) || !viewNear(got.Y, 38) {
		t.Errorf("a narrower grid keeps two columns: #c at %+v", got)
	}
}

func TestViewAspectRatioAndFractionsSizeNodes(t *testing.T) {
	half := nativeui.Box().WithID("half").WithStyle(nativeui.ViewStyle{WidthFraction: 0.5, AspectRatio: 2})
	wide := nativeui.Box().WithID("wide").WithStyle(nativeui.ViewStyle{AspectRatio: 4})
	root := nativeui.VStack(0, half, wide)
	vh := newViewHarness(t, root, 400, 600)
	if got := vh.abs("#half"); !rectNear(got, viewRect{0, 0, 200, 100}) {
		t.Errorf("half-width 2:1 box at %+v", got)
	}
	if got := vh.abs("#wide"); !rectNear(got, viewRect{0, 100, 400, 100}) {
		t.Errorf("full-width 4:1 box at %+v", got)
	}
	row := nativeui.HStack(0, nativeui.Box().WithID("third").WithStyle(nativeui.ViewStyle{WidthFraction: 0.25}), sized(nativeui.Box().WithID("rest"), 50, 20))
	vh.set(nativeui.VStack(0, row), 400, 600)
	if got := vh.abs("#third"); !viewNear(got.W, 100) {
		t.Errorf("quarter-width child is %v wide", got.W)
	}
	circle := sized(nativeui.Box().WithID("dot"), 40, 40).WithStyle(nativeui.ViewStyle{Width: 40, Height: 40, Background: nativeui.Solid("#FF0000"), ClipShape: "circle"})
	vh.set(nativeui.VStack(0, circle), 400, 600)
	for _, op := range vh.host.paintOps(vh.clock.now(), false) {
		if op.key == "#dot" && op.kind == viewOpBox && !viewNear(op.box.radius, 20) {
			t.Errorf("a circle clip draws radius %v", op.box.radius)
		}
	}
}

func TestViewOverlayIsALayerThatTrapsFocusAndDismisses(t *testing.T) {
	under := nativeui.ButtonNode("Under", "under", nil).WithID("under")
	ok := nativeui.ButtonNode("OK", "ok", nil).WithID("ok")
	sheet := nativeui.OverlayNode(true, "sheet", "close", sized(nativeui.Box().WithID("body"), 0, 100), ok).WithID("sheet")
	root := nativeui.VStack(0, under, sheet, nativeui.TextNode("after", nil).WithID("after"))
	vh := newViewHarness(t, root, 400, 600)
	if got := vh.abs("#after"); !viewNear(got.Y, vh.abs("#under").H) {
		t.Errorf("an overlay takes no room in its stack: after at %+v", got)
	}
	layer := vh.item("#sheet")
	mustErrIf(t, !layer.layer || layer.index < vh.item("#after").index, "the overlay is not a layer drawn after the tree")
	if p := layer.panel; !viewNear(p.Y+p.H, 600) || !viewNear(p.W, 400) || p.H < 100+32 {
		t.Errorf("sheet panel %+v", p)
	}
	if vh.host.focus != "#ok" || !vh.host.claimFocus {
		t.Errorf("opening moves the focus in: %q", vh.host.focus)
	}
	targets := vh.host.targets()
	mustErrLogIf(t, len(targets) != 1 || targets[0].key != "#ok", "focus stays inside the open overlay: %v", len(targets))
	vh.tap(vh.center("#body"))
	vh.tap(vh.center("#under"))
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "close", "scrim and panel presses: %+v", vh.calls)
	if handled, acted := vh.host.controlKey(viewKeyEscape); !handled || !acted || vh.calls[1].action != "close" {
		t.Fatalf("Escape: %+v", vh.calls)
	}
	vh.host.focus = "#ok"
	closed := root
	closed.Children = append([]nativeui.View(nil), root.Children...)
	closed.Children[1].Open = false
	vh.set(closed, 400, 600)
	mustErrLogIf(t, vh.host.visualsAt(vh.clock.now())[vh.item("#sheet").index].alpha != 0, "a closed overlay still shows")
	if vh.host.focus != "" && vh.host.focus != "#under" {
		t.Errorf("closing left the focus on %q", vh.host.focus)
	}
	if vh.tap(vh.center("#under")); vh.calls[len(vh.calls)-1].action != "under" {
		t.Errorf("a closed overlay still takes presses: %+v", vh.calls)
	}
	if handled, _ := vh.host.controlKey(viewKeyEscape); handled {
		t.Error("Escape with no open overlay was taken")
	}
}

func TestViewOverlayRestoresTheOpenersFocus(t *testing.T) {
	open := nativeui.ButtonNode("Open", "open", nil).WithID("open")
	view := func(shown bool) nativeui.View {
		return nativeui.VStack(0, open, nativeui.OverlayNode(shown, "center", "close", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("dlg"))
	}
	vh := newViewHarness(t, view(false), 400, 400)
	vh.host.focus = "#open"
	vh.set(view(true), 400, 400)
	if vh.host.focus != "#done" {
		t.Fatalf("open: focus %q", vh.host.focus)
	}
	p := vh.item("#dlg").panel
	mustErrLogIf(t, !viewNear(p.X, (400-p.W)/2) || !viewNear(p.Y, (400-p.H)/2), "a center panel is centered: %+v", p)
	vh.set(view(false), 400, 400)
	if vh.host.focus != "#open" {
		t.Fatalf("close: focus %q, want the opener", vh.host.focus)
	}
}

func TestViewTextInputEditsSubmitsAndSendsChangesAfterAPause(t *testing.T) {
	field := nativeui.TextInputNode("Name", "Ada", "Your name", "save", map[string]string{"form": "p"}).WithID("name")
	field.ChangeAction = "draft"
	field.MaxLength = 8
	vh := newViewHarness(t, nativeui.VStack(0, field), 300, 200)
	mustErrIf(t, !vh.host.pointerDown(vh.center("#name"), false) || vh.host.pointerUp(vh.center("#name"), true), "a press on a field focuses it without an action")
	if vh.host.focus != "#name" || !vh.host.editing() {
		t.Fatalf("focus %q", vh.host.focus)
	}
	_, e := vh.host.focusedEdit()
	e.caret = 3
	vh.host.typeText(" Lovelace")
	mustErrIf(t, e.value != "Ada Love", "MaxLength: %q", e.value)
	vh.host.editKey(viewEditBackspace)
	vh.host.editKey(viewEditLeft)
	vh.host.typeText("\nx")
	mustErrIf(t, e.value != "Ada Lo v" || e.caret != 7, "value %q caret %d", e.value, e.caret)
	if acted, _ := vh.host.tick(vh.clock.now()); acted || len(vh.calls) != 0 {
		t.Fatal("the change ran before a pause")
	}
	vh.clock.advance(viewChangeDelay)
	if acted, _ := vh.host.tick(vh.clock.now()); !acted || vh.calls[0].action != "draft" || vh.calls[0].values["value"] != e.value || vh.calls[0].values["form"] != "p" {
		t.Fatalf("change: %+v", vh.calls)
	}
	typed := e.value
	if _, acted := vh.host.editKey(viewEditEnter); !acted || vh.calls[1].action != "save" || vh.calls[1].values["value"] != typed {
		t.Fatalf("submit: %+v", vh.calls)
	}
	vh.host.editKey(viewEditBackspace)
	server := field
	server.Value = "Grace"
	vh.set(nativeui.VStack(0, server), 300, 200)
	if _, e = vh.host.focusedEdit(); e.value != "Ada Lov" {
		t.Fatalf("a new value replaced unsent text: %q", e.value)
	}
	vh.host.editKey(viewEditSubmit)
	server.Value = "Hopper"
	vh.set(nativeui.VStack(0, server), 300, 200)
	if _, e = vh.host.focusedEdit(); e.value != "Hopper" {
		t.Fatalf("a new value after submit: %q", e.value)
	}
}

func TestViewMultilineAndSecureInputs(t *testing.T) {
	notes := nativeui.TextInputNode("Notes", "one", "", "send", nil).WithID("notes")
	notes.Multiline = true
	pin := nativeui.TextInputNode("PIN", "", "", "", nil).WithID("pin")
	pin.Secure = true
	vh := newViewHarness(t, nativeui.VStack(8, notes, pin), 300, 300)
	vh.host.focus = "#notes"
	_, e := vh.host.focusedEdit()
	vh.host.editKey(viewEditEnd)
	if _, acted := vh.host.editKey(viewEditEnter); acted {
		t.Fatal("Return in a multiline field submitted")
	}
	vh.host.typeText("two")
	vh.host.editKey(viewEditUp)
	mustErrIf(t, e.value != "one\ntwo" || e.caret != 3, "multiline: %q caret %d", e.value, e.caret)
	if _, acted := vh.host.editKey(viewEditSubmit); !acted || vh.calls[0].values["value"] != "one\ntwo" {
		t.Fatalf("Control+Return submits: %+v", vh.calls)
	}
	vh.host.focus = "#pin"
	vh.host.typeText("1234")
	for _, op := range vh.host.paintOps(vh.clock.now(), true) {
		if op.key == "#pin" && op.kind == viewOpText && op.text.lines[0] != "••••" {
			t.Fatalf("a secure field shows %q", op.text.lines[0])
		}
	}
}

func TestViewSliderDragsSnapsAndTakesKeys(t *testing.T) {
	slider := sized(nativeui.SliderNode("Volume", 0.5, 0, 1, 0.25, "vol", map[string]string{"ch": "1"}).WithID("vol"), 218, 28)
	vh := newViewHarness(t, nativeui.VStack(0, slider), 300, 100)
	box := vh.abs("#vol")
	vh.host.pointerDown(viewPoint{box.X + 20, box.Y + 14}, false)
	vh.host.pointerMove(viewPoint{box.X + 169, box.Y + 14})
	if got := vh.host.sliderValue(vh.item("#vol")); got != 0.75 {
		t.Fatalf("dragged value %v", got)
	}
	if !vh.host.pointerUp(viewPoint{box.X + 169, box.Y + 14}, true) || vh.calls[0].action != "vol" || vh.calls[0].values["value"] != "0.75" || vh.calls[0].values["ch"] != "1" {
		t.Fatalf("release: %+v", vh.calls)
	}
	mustErrIf(t, vh.host.focus != "#vol", "a pressed slider takes the focus")
	vh.set(nativeui.VStack(0, slider), 300, 100)
	if handled, acted := vh.host.controlKey(viewKeyRight); !handled || !acted || vh.calls[1].values["value"] != "0.75" {
		t.Fatalf("Right: %+v", vh.calls)
	}
	vh.host.controlKey(viewKeyEnd)
	if vh.calls[2].values["value"] != "1" {
		t.Fatalf("End: %+v", vh.calls)
	}
	if v := viewSnapSlider(&nativeui.View{Min: 0, Max: 1, Step: 0.1}, 0.30000000000000004); viewFormatNumber(v) != "0.3" {
		t.Fatalf("snap keeps float noise: %v", v)
	}
}

func TestViewPickersChooseByPressKeysAndMenu(t *testing.T) {
	options := []nativeui.ViewPickerOption{{Value: "d", Label: "Day"}, {Value: "w", Label: "Week"}, {Value: "m", Label: "Month"}}
	seg := sized(nativeui.PickerNode("Range", options, "w", "", "range", nil).WithID("seg"), 304, 32)
	menu := sized(nativeui.PickerNode("Size", options, "", "menu", "size", nil).WithID("menu"), 200, 32)
	vh := newViewHarness(t, nativeui.VStack(10, seg, menu), 400, 400)
	box := vh.abs("#seg")
	vh.tap(viewPoint{box.X + 250, box.Y + 16})
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].values["value"] != "m", "segment press: %+v", vh.calls)
	mustErrIf(t, vh.host.pickerSelected(vh.item("#seg")) != "m", "the chosen segment does not show before the app answers")
	vh.host.controlKey(viewKeyRight)
	if vh.calls[1].values["value"] != "d" {
		t.Fatalf("Right wraps: %+v", vh.calls)
	}
	vh.tap(vh.center("#menu"))
	if vh.host.menu != "#menu" || len(vh.calls) != 2 {
		t.Fatalf("a press opens the menu: %q", vh.host.menu)
	}
	_, list, ok := vh.host.menuBox(vh.host.visualsAt(vh.clock.now()))
	mustErrIf(t, !ok || list.Y < vh.abs("#menu").Y+32, "menu list %+v", list)
	vh.tap(viewPoint{list.X + 20, list.Y + 4 + viewMenuRow*1.5})
	if vh.host.menu != "" || len(vh.calls) != 3 || vh.calls[2].action != "size" || vh.calls[2].values["value"] != "w" {
		t.Fatalf("menu choice: %+v", vh.calls)
	}
	vh.host.controlKey(viewKeyActivate)
	vh.host.controlKey(viewKeyDown)
	if handled, _ := vh.host.controlKey(viewKeyEscape); !handled || vh.host.menu != "" {
		t.Fatal("Escape closes the menu")
	}
}

func TestViewImageDecodesDataAndDrawsPlaceholders(t *testing.T) {
	w, h, ok := viewImageBounds(viewTestPNG)
	mustErrIf(t, !ok || w != 2 || h != 1, "decoded %dx%d %t", w, h, ok)
	if _, _, ok := viewImageBounds("asset:logo"); ok {
		t.Fatal("an asset decodes on the desktop")
	}
	img := nativeui.ImageNode(viewTestPNG, "fill", "Dots").WithID("img")
	img.TintHex = "#FF0000"
	remote := nativeui.ImageNode("https://example.com/a.png", "", "").WithID("remote").WithStyle(nativeui.ViewStyle{Width: 20, Height: 20})
	vh := newViewHarness(t, nativeui.VStack(0, img, remote), 100, 100)
	if got := vh.abs("#img"); !viewNear(got.H, 1) {
		t.Errorf("an image's intrinsic height: %+v", got)
	}
	var tinted, placeholder bool
	for _, op := range vh.host.paintOps(vh.clock.now(), false) {
		if op.kind == viewOpImage && op.key == "#img" && op.image.tinted {
			tinted = true
		}
		if op.kind == viewOpImage && op.key == "#remote" && op.image.placeholder.A > 0 {
			placeholder = true
		}
	}
	mustErrIf(t, !tinted || !placeholder, "image ops: tinted %t placeholder %t", tinted, placeholder)
	bitmap := rasterViewImage(viewImageSpec{source: viewTestPNG, w: 2, h: 1, mode: "fill", tint: viewColor{1, 0, 0, 1}, tinted: true}, 1)
	if c := bitmap.RGBAAt(0, 0); c.R < 200 || c.A < 200 || c.G > 40 {
		t.Errorf("tinted opaque pixel %+v", c)
	}
	if c := bitmap.RGBAAt(1, 0); c.A > 40 {
		t.Errorf("tinted clear pixel %+v", c)
	}
	if bitmap.Bounds() != image.Rect(0, 0, 2, 1) {
		t.Errorf("bounds %v", bitmap.Bounds())
	}
}

func TestViewTextInputFitsTheSharedCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json"))
	mustErr(t, err)
	var fixture struct {
		MaxBytes int `json:"maxBytes"`
		Cases    []struct {
			Name      string  `json:"name"`
			Existing  [][]any `json:"existing"`
			Insert    [][]any `json:"insert"`
			Multiline bool    `json:"multiline"`
			MaxLength int     `json:"maxLength"`
			Want      [][]any `json:"want"`
		} `json:"cases"`
	}
	mustErr(t, json.Unmarshal(raw, &fixture))
	mustErrIf(t, fixture.MaxBytes != nativeui.MaxTextInputBytes, "fixture caps at %d bytes, nativeui at %d", fixture.MaxBytes, nativeui.MaxTextInputBytes)
	expand := func(pieces [][]any) string {
		var out strings.Builder
		for _, piece := range pieces {
			out.WriteString(strings.Repeat(piece[0].(string), int(piece[1].(float64))))
		}
		return out.String()
	}
	for _, c := range fixture.Cases {
		existing, insert, want := expand(c.Existing), expand(c.Insert), expand(c.Want)
		field := nativeui.TextInputNode("Field", existing, "", "save", nil).WithID("field")
		field.Multiline, field.MaxLength = c.Multiline, c.MaxLength
		vh := newViewHarness(t, nativeui.VStack(0, field), 300, 200)
		vh.host.focus = "#field"
		_, e := vh.host.focusedEdit()
		e.caret = utf8.RuneCountInString(existing)
		vh.host.typeText(insert)
		if e.value != want {
			t.Errorf("%s: typed %q (%d bytes), want %q (%d bytes)", c.Name, e.value, len(e.value), want, len(want))
		}
		vh.host.setText(vh.item("#field"), existing+insert)
		if e.value != want {
			t.Errorf("%s: SetText %q (%d bytes), want %q (%d bytes)", c.Name, e.value, len(e.value), want, len(want))
		}
	}
}

func TestViewImageDecodeIsBounded(t *testing.T) {
	encode := func(w, h int, trailing int) string {
		var buf bytes.Buffer
		mustErr(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))))
		buf.Write(make([]byte, trailing))
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	for _, size := range [][2]int{{viewMaxImageSide, 1}, {1, viewMaxImageSide}} {
		if w, h, ok := viewImageBounds(encode(size[0], size[1], 0)); !ok || w != size[0] || h != size[1] {
			t.Fatalf("an image at the side cap: %dx%d %t", w, h, ok)
		}
	}
	for _, size := range [][2]int{{viewMaxImageSide + 1, 1}, {1, viewMaxImageSide + 1}} {
		if w, h, ok := viewImageBounds(encode(size[0], size[1], 0)); ok {
			t.Fatalf("%dx%d decoded at %dx%d; the side cap must refuse it before decoding", size[0], size[1], w, h)
		}
	}
	small := encode(2, 2, 0)
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(small, "data:image/png;base64,"))
	mustErrIf(t, !strings.HasPrefix(small, "data:image/png;base64,") || len(raw) > 1024, "test image")
	if _, _, ok := viewImageBounds(encode(2, 2, viewMaxImageBytes-len(raw))); !ok {
		t.Fatal("a source at the byte cap must decode")
	}
	if _, _, ok := viewImageBounds(encode(2, 2, viewMaxImageBytes+64-len(raw))); ok {
		t.Fatal("a source over the byte cap decoded")
	}
}

func localFloat(v float64) *float64 { return &v }

func localTree(likes float64) nativeui.View {
	counter := nativeui.ButtonNode("+1", "like", nil).WithID("plus").
		WithLocalMutation(nativeui.LocalMutation{Key: "likes", Op: "increment"})
	label := nativeui.View{Kind: nativeui.ViewText, ID: "count", Bindings: &nativeui.ViewBindings{TextTemplate: "{{likes}} likes"}}
	toggle := nativeui.SwitchNode("Wi-Fi", false, "", nil).WithID("wifi").
		WithLocalMutation(nativeui.LocalMutation{Key: "wifi", Op: "set"}).
		WithBindings(nativeui.ViewBindings{CheckedKey: "wifi"})
	details := nativeui.TextNode("Details", nil).WithID("details").
		WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "wifi", Op: "truthy"}})
	opener := nativeui.ButtonNode("Open", "", nil).WithID("opener").
		WithLocalMutation(nativeui.LocalMutation{Key: "open", Op: "set", Bool: true})
	sheet := nativeui.OverlayNode(false, "sheet", "", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("sheet").
		WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "open", Op: "set"}
	tabs := nativeui.PickerNode("Tab", []nativeui.ViewPickerOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, "a", "", "", nil).WithID("tabs").
		WithLocalMutation(nativeui.LocalMutation{Key: "tab", Op: "set"}).
		WithBindings(nativeui.ViewBindings{SelectedKey: "tab"})
	chip := nativeui.BadgeNode("B", nil, nil).WithID("chip").WithBindings(nativeui.ViewBindings{
		ActiveWhen:  &nativeui.LocalCondition{Key: "tab", Op: "eq", String: "b"},
		ActiveStyle: &nativeui.ViewStyle{Opacity: localFloat(0.5)},
	})
	tail := nativeui.TextNode("Tail", nil)
	return nativeui.VStack(4, counter, label, toggle, details, opener, sheet, tabs, chip, tail).WithID("root").
		WithLocalState("likes", nativeui.LocalStateVar{Type: "number", Number: likes, Reconcile: "server", Min: localFloat(0), Max: localFloat(7)}).
		WithLocalState("wifi", nativeui.LocalBool(false)).
		WithLocalState("open", nativeui.LocalBool(false)).
		WithLocalState("tab", nativeui.LocalString("a"))
}

func TestViewLocalStateDrivesBindingsControlsAndOverlays(t *testing.T) {
	vh := newViewHarness(t, localTree(5), 320, 800)
	if got := vh.item("#count").view.Text; got != "5 likes" {
		t.Fatalf("first text %q", got)
	}
	if _, shown := vh.host.items["#details"]; shown {
		t.Fatal("details shown while wifi is off")
	}
	tailKey := "#root/8"
	vh.item(tailKey)
	for range 3 {
		vh.tap(vh.center("#plus"))
	}
	if got := vh.item("#count").view.Text; got != "7 likes" {
		t.Fatalf("after three taps %q", got)
	}
	mustErrIf(t, len(vh.calls) != 3 || vh.calls[0].action != "like", "calls %+v", vh.calls)
	vh.set(localTree(5), 320, 800)
	if got := vh.item("#count").view.Text; got != "7 likes" {
		t.Fatalf("unchanged declaration reset the count: %q", got)
	}
	vh.set(localTree(3), 320, 800)
	if got := vh.item("#count").view.Text; got != "3 likes" {
		t.Fatalf("server value not taken: %q", got)
	}
	vh.calls = nil
	vh.tap(vh.center("#wifi"))
	mustErrIf(t, !vh.item("#wifi").view.Checked, "switch did not turn on")
	vh.item("#details")
	vh.item(tailKey)
	mustErrIf(t, len(vh.calls) != 0, "a local-only switch sent %+v", vh.calls)
	vh.tap(vh.center("#opener"))
	mustErrIf(t, !vh.item("#sheet").view.Open || vh.host.topOverlay() == nil, "sheet did not open")
	if handled, _ := vh.host.controlKey(viewKeyEscape); !handled {
		t.Fatal("Escape not taken by the local sheet")
	}
	mustErrIf(t, vh.item("#sheet").view.Open, "sheet did not close")
	vh.host.pick(vh.item("#tabs"), 1)
	if got := vh.item("#tabs").view.Selected; got != "b" {
		t.Fatalf("tab %q", got)
	}
	chip := vh.item("#chip").view
	mustErrIf(t, chip.Style == nil || chip.Style.Opacity == nil || *chip.Style.Opacity != 0.5, "chip style %+v", chip.Style)
	mustErrIf(t, len(vh.calls) != 0, "local-only controls sent %+v", vh.calls)
}

func TestViewLocalHoldRepeatsMutation(t *testing.T) {
	hold := sized(nativeui.Box().WithID("hold"), 100, 100).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{DelayMs: 300, RepeatMs: 100, LocalMutation: &nativeui.LocalMutation{Key: "n", Op: "increment", Number: 2}},
	})
	label := nativeui.View{Kind: nativeui.ViewText, ID: "n", Bindings: &nativeui.ViewBindings{TextTemplate: "{{n}}"}}
	vh := newViewHarness(t, nativeui.VStack(0, hold, label).WithLocalState("n", nativeui.LocalNumber(0)), 100, 200)
	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	for _, step := range []time.Duration{300, 100, 100} {
		vh.clock.advance(step * time.Millisecond)
		vh.host.tick(vh.clock.now())
	}
	vh.host.pointerUp(p, true)
	if got := vh.item("#n").view.Text; got != "6" {
		t.Fatalf("hold and two repeats made %q", got)
	}
	mustErrIf(t, len(vh.calls) != 0, "a local-only hold sent %+v", vh.calls)
}

func dieTree() nativeui.View {
	die := nativeui.Box(nativeui.TextNode("?", nil).WithID("face").WithBindings(nativeui.ViewBindings{
		Visible: &nativeui.LocalCondition{Key: "stage", Op: "eq", String: "idle"},
	})).WithID("die").WithStyle(nativeui.ViewStyle{Width: 80, Height: 80}).WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{
			{Kind: "spin", DurationMs: 400, RotationDeg: 720},
			{Kind: "spring", DurationMs: 300, Scale: 1.2, Damping: 0.5, OnComplete: &nativeui.LocalMutation{Key: "stage", Op: "set", String: "sprung"}},
			{Kind: "fade-out", DelayMs: 100, DurationMs: 200, Opacity: localFloat(0.6)},
		},
		OnComplete:       &nativeui.LocalMutation{Key: "stage", Op: "set", String: "done"},
		OnCompleteAction: "rolled",
		OnCompleteValues: map[string]string{"die": "1"},
		TriggerKey:       "rolls",
	})
	roll := nativeui.ButtonNode("Roll", "", nil).WithID("roll").
		WithLocalMutation(nativeui.LocalMutation{Key: "rolls", Op: "increment"})
	stage := nativeui.View{Kind: nativeui.ViewText, ID: "stage", Bindings: &nativeui.ViewBindings{TextTemplate: "{{stage}}"}}
	return nativeui.VStack(8, die, roll, stage).
		WithLocalState("rolls", nativeui.LocalNumber(0)).
		WithLocalState("stage", nativeui.LocalString("idle"))
}

func (vh *viewHarness) visual(key string) viewVisual {
	vh.t.Helper()
	return vh.host.visualsAt(vh.clock.now())[vh.item(key).index]
}

func TestViewLocalSequenceRunsOnTriggerAndCompletesInOrder(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.host.reduceMotion = func() bool { return false }
	rest := vh.visual("#die")
	mustErrIf(t, rest.alpha != 1 || !rest.m.simple(), "a sequence with a trigger ran on mount: %+v", rest)
	if _, running := vh.host.tick(vh.clock.now()); running {
		t.Fatal("idle sequence reported running")
	}
	vh.tap(vh.center("#roll"))
	vh.clock.advance(100 * time.Millisecond)
	if acted, animating := vh.host.tick(vh.clock.now()); acted || !animating {
		t.Fatalf("mid-spin: acted %v, animating %v", acted, animating)
	}
	if m := vh.visual("#die").m; !viewNear(m.a, -1) || !viewNear(m.d, -1) {
		t.Fatalf("the die is not half turned mid-spin: %+v", m)
	}
	vh.tap(vh.center("#roll"))
	vh.clock.advance(650 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "idle" {
		t.Fatalf("a replaced run completed a step: %q", got)
	}
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "sprung" {
		t.Fatalf("after the spring step %q", got)
	}
	if _, shown := vh.host.items["#face"]; shown {
		t.Fatal("the face still shows after the stage moved on")
	}
	mustErrIf(t, len(vh.calls) != 0, "action before the end: %+v", vh.calls)
	vh.clock.advance(300 * time.Millisecond)
	acted, animating := vh.host.tick(vh.clock.now())
	if !acted || vh.item("#stage").view.Text != "done" {
		t.Fatalf("end: acted %v, stage %q", acted, vh.item("#stage").view.Text)
	}
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "rolled" || vh.calls[0].values["die"] != "1", "calls %+v", vh.calls)
	if _, animating = vh.host.tick(vh.clock.now()); animating {
		t.Fatal("finished sequence still animating")
	}
	final := vh.visual("#die")
	mustErrIf(t, !viewNear(final.m.a, 1.2) || !viewNear(final.m.d, 1.2) || !viewNear(final.m.b, 0) || !viewNear(final.alpha, 0.6), "final pose %+v", final)
	vh.set(dieTree(), 300, 400)
	if again := vh.visual("#die"); !viewNear(again.alpha, 0.6) {
		t.Fatal("a new tree with the same sequence reset the final pose")
	}
	vh.host.tick(vh.clock.now())
	mustErrIf(t, len(vh.calls) != 1, "completions fired twice: %+v", vh.calls)
}

func TestViewLocalSequenceWithReduceMotionCompletesAtOnce(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.host.reduceMotion = func() bool { return true }
	vh.tap(vh.center("#roll"))
	v := vh.visual("#die")
	mustErrIf(t, !v.m.simple() || !viewNear(v.alpha, 0.6), "reduced pose %+v", v)
	acted, animating := vh.host.tick(vh.clock.now())
	mustErrIf(t, !acted || animating, "reduced run: acted %v, animating %v", acted, animating)
	if got := vh.item("#stage").view.Text; got != "done" {
		t.Fatalf("completions out of order or missing: stage %q", got)
	}
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "rolled", "calls %+v", vh.calls)
}

func TestViewSequenceWithoutTriggerRunsOnMount(t *testing.T) {
	box := sized(nativeui.Box().WithID("box"), 50, 50).WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{{Kind: "linear", DurationMs: 100, OffsetX: 40}, {Kind: "flip-y", DurationMs: 100, RotationDeg: 180}},
	})
	vh := newViewHarness(t, nativeui.ZStack(box), 200, 200)
	vh.host.reduceMotion = func() bool { return false }
	start := vh.visual("#box").m.tx
	vh.clock.advance(50 * time.Millisecond)
	if got := vh.visual("#box").m.tx - start; !viewNear(got, 20) {
		t.Fatalf("half way along a linear step moved %v", got)
	}
	vh.clock.advance(150 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	if m := vh.visual("#box").m; !viewNear(m.a, -1) || !viewNear(m.d, 1) {
		t.Fatalf("flip-y end %+v", m)
	}
	if _, n := viewSeqPoseAt(box.Animation.Sequence, 150*time.Millisecond); n != 1 {
		t.Fatalf("steps done at 150ms: %d", n)
	}
	if got := viewSeqSpring(0.5, 1); math.IsNaN(got) || got <= 0 || got >= 1.0001 {
		t.Fatalf("critically damped spring at 0.5: %v", got)
	}
}

func TestPlatformReduceMotionAnswers(t *testing.T) {
	t.Logf("reduce motion: %v", platformReduceMotion())
}

func TestViewLocalSequenceDropsCompletionsOfAReplacedRun(t *testing.T) {
	tree := dieTree()
	die := &tree.Children[0]
	die.Animation.Sequence[0].OnComplete = &nativeui.LocalMutation{Key: "rolls", Op: "increment"}
	vh := newViewHarness(t, tree, 300, 400)
	vh.host.reduceMotion = func() bool { return true }
	vh.tap(vh.center("#roll"))
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "idle" {
		t.Fatalf("a replaced run completed a later step: stage %q", got)
	}
	mustErrIf(t, len(vh.calls) != 0, "a replaced run sent its action: %+v", vh.calls)
}

func TestViewLocalSequenceRemovedMidRun(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.tap(vh.center("#roll"))
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	still := dieTree()
	still.Children[0].Animation = nil
	vh.set(still, 300, 400)
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.set(dieTree(), 300, 400)
	if v := vh.visual("#die"); v.alpha != 1 || !v.m.simple() {
		t.Fatalf("a sequence that came back did not start at rest: %+v", v)
	}
	vh.clock.advance(time.Second)
	if _, running := vh.host.tick(vh.clock.now()); running || len(vh.calls) != 0 || vh.item("#stage").view.Text != "idle" {
		t.Fatalf("the removed run went on: running %v, calls %+v, stage %q", running, vh.calls, vh.item("#stage").view.Text)
	}
}

func TestViewLocalDismissNeedsAnOpenOverlay(t *testing.T) {
	sheet := nativeui.OverlayNode(false, "sheet", "closed", nativeui.TextNode("Sheet", nil)).WithID("sheet").
		WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "n", Op: "increment"}
	label := nativeui.View{Kind: nativeui.ViewText, ID: "n", Bindings: &nativeui.ViewBindings{TextTemplate: "{{n}}"}}
	vh := newViewHarness(t, nativeui.VStack(0, sheet, label).WithID("root").
		WithLocalState("open", nativeui.LocalBool(false)).WithLocalState("n", nativeui.LocalNumber(0)), 300, 400)
	mustErrIf(t, vh.host.dismiss(vh.item("#sheet")), "a closed overlay reported a dismissal")
	if len(vh.calls) != 0 || vh.item("#n").view.Text != "0" {
		t.Fatalf("a closed overlay dismissed: calls %+v, n %q", vh.calls, vh.item("#n").view.Text)
	}
}

func TestViewLocalStoreResetsWhenLocalStateLeaves(t *testing.T) {
	for _, between := range []string{"plain tree", "no root"} {
		t.Run(between, func(t *testing.T) {
			vh := newViewHarness(t, localTree(5), 320, 800)
			vh.tap(vh.center("#wifi"))
			mustErrIf(t, !vh.item("#wifi").view.Checked, "switch did not turn on")
			if between == "no root" {
				vh.host.update(viewContent{}, viewSize{320, 800}, nil)
			} else {
				vh.set(nativeui.VStack(0, nativeui.TextNode("plain", nil)).WithID("root"), 320, 800)
			}
			mustErrIf(t, vh.host.store != nil, "the store outlived its local state")
			vh.set(localTree(5), 320, 800)
			mustErrIf(t, vh.item("#wifi").view.Checked, "a client value survived a tree without local state")
		})
	}
}

func TestViewLocalFocusedControlThatHidesItselfLeavesNoSiblingFocused(t *testing.T) {
	tip := nativeui.ButtonNode("Hide tip", "like", map[string]string{"id": "tip"}).
		WithLocalMutation(nativeui.LocalMutation{Key: "tip", Op: "toggle"}).
		WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "tip", Op: "truthy"}})
	acct := nativeui.ButtonNode("Delete account", "delete", map[string]string{"id": "acct"})
	vh := newViewHarness(t, nativeui.VStack(0, tip, acct).WithID("root").
		WithLocalState("tip", nativeui.LocalBool(true)), 300, 400)
	targets := vh.host.targets()
	mustErrIf(t, len(targets) != 2 || targets[0].view.Label != "Hide tip", "targets = %d", len(targets))
	vh.host.focus = targets[0].key
	mustErrIf(t, !vh.host.activateFocus(), "the focused button did not activate")
	mustErrIf(t, len(vh.host.targets()) != 1, "the button did not hide itself")
	if it := vh.host.items[vh.host.focus]; it != nil && it.view.Action == "delete" {
		t.Fatal("focus passed to Delete account")
	}
	vh.host.activateFocus()
	mustErrIf(t, len(vh.calls) != 1 || vh.calls[0].action != "like" || vh.calls[0].values["id"] != "tip", "calls = %+v", vh.calls)
}

type viewClock struct{ at time.Time }

func (c *viewClock) now() time.Time { return c.at }

func (c *viewClock) advance(d time.Duration) { c.at = c.at.Add(d) }

type viewCall struct {
	action string
	values map[string]string
}

type viewHarness struct {
	t      *testing.T
	host   *viewHost
	clock  *viewClock
	calls  []viewCall
	opened []string
	root   *nativeui.View
}

func newViewHarness(t *testing.T, root nativeui.View, w, h float64) *viewHarness {
	t.Helper()
	vh := &viewHarness{t: t, clock: &viewClock{at: time.Unix(1_700_000_000, 0)}}
	vh.host = newViewHost(vh.clock.now, approxViewText{})
	vh.host.reduceMotion = func() bool { return false }
	vh.set(root, w, h)
	return vh
}

func (vh *viewHarness) set(root nativeui.View, w, h float64) {
	vh.root = &root
	vh.host.update(viewContent{root: vh.root,
		dispatch: func(action string, values map[string]string) {
			vh.calls = append(vh.calls, viewCall{action, values})
		},
		navigate: func(destination string) { vh.opened = append(vh.opened, destination) },
	}, viewSize{w, h}, nil)
}

func (vh *viewHarness) item(key string) *viewItem {
	vh.t.Helper()
	it := vh.host.items[key]
	if it == nil {
		vh.t.Fatalf("no item %q", key)
	}
	return it
}

func (vh *viewHarness) center(key string) viewPoint {
	vh.t.Helper()
	it := vh.item(key)
	v := vh.host.visualsAt(vh.clock.now())[it.index]
	return v.m.apply(viewPoint{it.frame.W / 2, it.frame.H / 2})
}

func (vh *viewHarness) abs(key string) viewRect {
	it := vh.item(key)
	r := it.frame
	for p := it.parent; p != nil; p = p.parent {
		r.X, r.Y = r.X+p.frame.X, r.Y+p.frame.Y
	}
	return r
}

func (vh *viewHarness) tap(p viewPoint) bool {
	if !vh.host.pointerDown(p, false) {
		return false
	}
	return vh.host.pointerUp(p, true)
}

func viewNear(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func rectNear(a, b viewRect) bool {
	return viewNear(a.X, b.X) && viewNear(a.Y, b.Y) && viewNear(a.W, b.W) && viewNear(a.H, b.H)
}

func sized(v nativeui.View, w, h float64) nativeui.View {
	st := nativeui.ViewStyle{}
	if v.Style != nil {
		st = *v.Style
	}
	st.Width, st.Height = w, h
	return v.WithStyle(st)
}

func TestViewStacksPlaceFixedFlexibleAndSpacerChildren(t *testing.T) {
	root := nativeui.VStack(10, nativeui.TextNode("Hello", nil).WithID("text"), nativeui.Box().WithID("box").WithStyle(nativeui.ViewStyle{Height: 40}),
		nativeui.Spacer(1).WithID("gap"),
		nativeui.ButtonNode("Go", "go", nil).WithID("go"),
	).WithStyle(nativeui.ViewStyle{Padding: nativeui.UniformPadding(8)})
	vh := newViewHarness(t, root, 300, 400)
	line := viewFont{size: 14}.lineHeight()
	if got, want := vh.abs("#text"), (viewRect{8, 8, 284, line}); !rectNear(got, want) {
		t.Fatalf("text %+v, want %+v", got, want)
	}
	if got := vh.abs("#box"); !rectNear(got, viewRect{8, 8 + line + 10, 284, 40}) {
		t.Fatalf("box %+v", got)
	}
	button := vh.abs("#go")
	if want := max(float64(viewButtonMinH), line+2*viewButtonPadY); !viewNear(button.H, want) || !viewNear(button.Y+button.H, 392) {
		t.Fatalf("button %+v, want height %v ending at 392", button, want)
	}
	gap := vh.abs("#gap")
	if !viewNear(gap.Y, 8+line+10+40+10) || !viewNear(gap.Y+gap.H+10, button.Y) {
		t.Fatalf("spacer %+v does not fill to the button at %v", gap, button.Y)
	}
}

func TestViewHStackJustifyAlignFlexAndEqual(t *testing.T) {
	boxes := func(prefix string, n int) []nativeui.View {
		var out []nativeui.View
		for i := range n {
			out = append(out, sized(nativeui.Box().WithID(prefix+string(rune('a'+i))), 50, 20))
		}
		return out
	}
	row := nativeui.HStack(0, boxes("j", 3)...)
	row.Justify, row.Align = "space-between", "center"
	vh := newViewHarness(t, row, 300, 100)
	for i, want := range []float64{0, 125, 250} {
		got := vh.abs("#j" + string(rune('a'+i)))
		mustErrIf(t, !viewNear(got.X, want) || !viewNear(got.Y, 40) || !viewNear(got.H, 20), "box %d at %+v, want x %v centered", i, got, want)
	}
	row.Justify, row.Align = "end", "bottom"
	vh.set(row, 300, 100)
	if got := vh.abs("#ja"); !viewNear(got.X, 150) || !viewNear(got.Y, 80) {
		t.Fatalf("end/bottom: %+v", got)
	}
	flex := nativeui.HStack(0, nativeui.Box().WithID("one").WithStyle(nativeui.ViewStyle{Flex: 1}), nativeui.Box().WithID("two").WithStyle(nativeui.ViewStyle{Flex: 2}))
	vh.set(flex, 300, 50)
	if a, b := vh.abs("#one"), vh.abs("#two"); !viewNear(a.W, 100) || !viewNear(b.W, 200) || !viewNear(b.X, 100) || !viewNear(a.H, 50) {
		t.Fatalf("flex: %+v %+v", a, b)
	}
	equal := nativeui.HStack(10, nativeui.TextNode("a", nil).WithID("e1"), nativeui.TextNode("bbbbbbbb", nil).WithID("e2"))
	equal.Justify = "equal"
	vh.set(equal, 210, 50)
	if a, b := vh.abs("#e1"), vh.abs("#e2"); !viewNear(a.W, 100) || !viewNear(b.W, 100) || !viewNear(b.X, 110) {
		t.Fatalf("equal: %+v %+v", a, b)
	}
}

func TestViewZStackEdgeAndCornerAlignment(t *testing.T) {
	cases := map[string]viewRect{
		"top-leading":     {0, 0, 20, 10},
		"top":             {90, 0, 20, 10},
		"top-trailing":    {180, 0, 20, 10},
		"leading":         {0, 45, 20, 10},
		"center":          {90, 45, 20, 10},
		"trailing":        {180, 45, 20, 10},
		"bottom-leading":  {0, 90, 20, 10},
		"bottom":          {90, 90, 20, 10},
		"bottom-trailing": {180, 90, 20, 10},
		"":                {90, 45, 20, 10},
	}
	for align, want := range cases {
		z := nativeui.ZStack(sized(nativeui.Box().WithID("child"), 20, 10), nativeui.Box().WithID("other"))
		z.Align = align
		vh := newViewHarness(t, z, 200, 100)
		if got := vh.abs("#child"); !rectNear(got, want) {
			t.Errorf("align %q: %+v, want %+v", align, got, want)
		}
		if align == "" {
			if got := vh.abs("#other"); !rectNear(got, viewRect{0, 0, 200, 100}) {
				t.Errorf("fill: unsized child %+v", got)
			}
		}
	}
}

func TestViewScrollShrinksToContentUpToMaxHeight(t *testing.T) {
	rows := func(n int) []nativeui.View {
		var out []nativeui.View
		for range n {
			out = append(out, nativeui.Box().WithStyle(nativeui.ViewStyle{Height: 20}))
		}
		return out
	}
	short := nativeui.ScrollView("vertical", rows(3)...).WithID("list").WithStyle(nativeui.ViewStyle{MaxHeight: 100})
	vh := newViewHarness(t, nativeui.VStack(0, short, nativeui.TextNode("after", nil).WithID("after")), 300, 400)
	if got := vh.abs("#list"); !viewNear(got.H, 3*20+2*8) {
		t.Fatalf("short scroll height %v, want its content %v", got.H, 3*20+2*8)
	}
	if got := vh.abs("#after"); !viewNear(got.Y, 76) {
		t.Fatalf("text after the scroll at %v", got.Y)
	}
	long := nativeui.ScrollView("vertical", rows(10)...).WithID("list").WithStyle(nativeui.ViewStyle{MaxHeight: 100})
	vh.set(nativeui.VStack(0, long), 300, 400)
	list := vh.item("#list")
	if _, limit := list.scrollLimit(); !viewNear(list.frame.H, 100) || !viewNear(limit, 10*20+9*8-100) {
		t.Fatalf("long scroll %+v, limit %v", list.frame, limit)
	}
	flexible := nativeui.ScrollView("vertical", rows(2)...).WithID("list")
	vh.set(nativeui.VStack(0, nativeui.TextNode("top", nil), flexible), 300, 400)
	if got := vh.abs("#list"); !viewNear(got.H, 400-viewFont{size: 14}.lineHeight()) {
		t.Fatalf("flexible scroll %+v", got)
	}
}

func TestViewMinMaxSizingAndVerticalDivider(t *testing.T) {
	root := nativeui.VStack(0, nativeui.Box().WithID("min").WithStyle(nativeui.ViewStyle{MinHeight: 50}),
		nativeui.TextNode("Wide", nil).WithID("max").WithStyle(nativeui.ViewStyle{MaxWidth: 120}),
		nativeui.HStack(4, nativeui.TextNode("a", nil), nativeui.DividerNode("#FF0000", 2).WithID("rule"), nativeui.TextNode("b", nil)).WithID("row").WithStyle(nativeui.ViewStyle{Height: 30}),
	)
	vh := newViewHarness(t, root, 300, 400)
	if got := vh.abs("#min"); !viewNear(got.H, 50) {
		t.Fatalf("min height %v", got.H)
	}
	if got := vh.abs("#max"); !viewNear(got.W, 120) {
		t.Fatalf("max width %v", got.W)
	}
	if got := vh.abs("#rule"); !viewNear(got.W, 2) || !viewNear(got.H, 30) || !vh.item("#rule").vertical {
		t.Fatalf("vertical divider %+v", got)
	}
}

func TestViewTextWrapsAndEllipsizes(t *testing.T) {
	text := "one two three four five six seven eight nine ten"
	vh := newViewHarness(t, nativeui.VStack(0, nativeui.TextNode(text, nil).WithID("t")), 100, 400)
	it := vh.item("#t")
	mustErrIf(t, len(it.lines) < 3 || strings.Join(it.lines, " ") != text, "wrapped lines %q", it.lines)
	for _, line := range it.lines {
		if w := (approxViewText{}).advance(line, it.font); w > 100.5 && strings.Contains(line, " ") {
			t.Fatalf("line %q is %v wide", line, w)
		}
	}
	if !viewNear(it.frame.H, float64(len(it.lines))*it.font.lineHeight()) {
		t.Fatalf("height %v for %d lines", it.frame.H, len(it.lines))
	}
	limited := nativeui.TextNode(text, nil).WithID("t")
	limited.MaxLines = 2
	vh.set(nativeui.VStack(0, limited), 100, 400)
	if it := vh.item("#t"); len(it.lines) != 2 || !strings.HasSuffix(it.lines[1], "…") {
		t.Fatalf("two lines: %q", it.lines)
	}
}

func TestViewKeysFollowIDsAndPositions(t *testing.T) {
	root := nativeui.VStack(0, nativeui.Box(nativeui.TextNode("a", nil)).WithID("card"), nativeui.TextNode("b", nil))
	_, order := buildViewItems(&root, nil)
	keys := make([]string, len(order))
	for i, it := range order {
		keys[i] = it.key
	}
	mustErrIf(t, strings.Join(keys, ",") != "/,#card,#card/0,/1", "keys %v", keys)
	if order[0].end != 4 || order[1].end != 3 {
		t.Fatalf("subtree ends %d %d", order[0].end, order[1].end)
	}
}

func viewScreensApp(t *testing.T) (nativeframe.App, *int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			n := count
			mu.Unlock()
			var rows []nativeui.View
			for i := range 30 {
				rows = append(rows, nativeui.ButtonNode("Add "+strconv.Itoa(i), "add", map[string]string{"index": strconv.Itoa(i)}).WithID("add"+strconv.Itoa(i)))
			}
			root := nativeui.VStack(8, nativeui.TextNode("Count "+strconv.Itoa(n), nil).WithID("count"),
				nativeui.View{Kind: nativeui.ViewButton, ID: "more", Label: "More", Destination: "/detail"},
				nativeui.ScrollView("vertical", rows...).WithID("rows"),
			)
			return nativeui.Screen{Title: "Views", View: &root, Theme: &nativeui.ScreenTheme{AccentHex: "#FF8800"}}, nil
		}, Actions: map[string]nativeui.Handle{"add": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			mu.Lock()
			count++
			mu.Unlock()
			return nativeui.Result{}, nil
		}}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "More."}, nil
		}},
	)
	mustErr(t, err)
	var runtime *nativeui.Runtime
	return nativeframe.App{Name: "Views", ID: "dev.example.views",
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop:    func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) },
	}, &count
}

func findViewItem(t *testing.T, s *scene) placedNode {
	t.Helper()
	for _, item := range s.items {
		if item.node.kind == viewNode {
			return item
		}
	}
	t.Fatal("no view on screen")
	return placedNode{}
}

func TestScreensDrawViewsAndPatchThemInPlace(t *testing.T) {
	app, count := viewScreensApp(t)
	h := &screensHarness{t: t}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
	h.refresh()
	item := findViewItem(t, &h.s)
	host := item.state.view
	mustErrIf(t, host == nil || host.items["#count"] == nil || host.items["#count"].view.Text != "Count 0", "the view was not laid out")
	mustErrIf(t, host.accent().key() != "ff8800ff", "the screen theme did not reach the view")
	before, _ := h.w.controller.State(0)
	mustErrIf(t, !host.wheel(viewPoint{50, float64(item.box.Dy() - 20)}, 0, -3), "the list did not scroll")
	offset := host.nodeState("#rows").scrollY
	target := host.items["#add5"]
	visuals := host.visualsAt(host.now())
	p := visuals[target.index].m.apply(viewPoint{target.frame.W / 2, target.frame.H / 2})
	mustErrIf(t, !host.pointerDown(p, false) || !host.pointerUp(p, true), "the scrolled button did not take the press")
	h.refresh()
	after1, _ := h.w.controller.State(0)
	item = findViewItem(t, &h.s)
	if *count != 1 || item.state.view != host || host.items["#count"].view.Text != "Count 1" {
		t.Fatalf("count %d, same host %v, text %q, alerts %v", *count, item.state.view == host, host.items["#count"].view.Text, h.w.alerts)
	}
	mustErrIf(t, after1.Instance != before.Instance, "the action opened the screen again instead of patching it")
	if host.nodeState("#rows").scrollY != offset {
		t.Fatalf("the patch moved the list from %v to %v", offset, host.nodeState("#rows").scrollY)
	}
	more := host.items["#more"]
	visuals = host.visualsAt(host.now())
	p = visuals[more.index].m.apply(viewPoint{more.frame.W / 2, more.frame.H / 2})
	host.pointerDown(p, false)
	host.pointerUp(p, true)
	h.refresh()
	if h.w.controller.Depth() != 2 {
		t.Fatalf("depth %d after the destination", h.w.controller.Depth())
	}
}

func TestScreensMountMediaComponentsInViewSlots(t *testing.T) {
	root := nativeui.VStack(8, nativeui.TextNode("Files", nil), nativeui.SlotNode("files").WithID("slot"), nativeui.SlotNode("other"))
	pane := nativeframe.PaneView{Key: "1", View: &root, Media: []nativeframe.MediaView{
		{Key: "component/files", Files: []nativeframe.MediaFileView{{Key: "component/files/file/a", Name: "a.txt", Detail: "Text"}}},
		{Key: "screen", Files: []nativeframe.MediaFileView{{Key: "screen/file/b", Name: "b.txt"}}},
	}}
	w := &screens{}
	node := w.viewNode(pane, false)
	content := node.value.(viewContent)
	if len(node.children) != 1 || content.slots["files"] != 0 {
		t.Fatalf("slots %v, children %d", content.slots, len(node.children))
	}
	if _, mounted := content.slots["other"]; mounted {
		t.Fatal("a slot without a renderable component got a node")
	}
	media := w.mediaNodes(pane)
	mustErrIf(t, len(media) != 1 || media[0].card.title != "b.txt", "media below the view: %+v", media)
	var s scene
	mustErr(t, s.set(VStack(0, node)))
	s.layout(image.Pt(400, 300))
	item := findViewItem(t, &s)
	frames := item.state.view.slotFrames(time.Now())
	slot, ok := frames["files"]
	mustErrIf(t, !ok, "the slot has no frame")
	card, found := s.find(paneKey(pane) + "-media/component/files/file/a")
	want := viewPixels(item.box.Min, slot.box)
	if !found || card.box.Min != want.Min || card.box.Dy() != 58 || card.scroll != item.node.key {
		t.Fatalf("mounted card %+v, want at %v", card.box, want)
	}
	if slot.box.H != 58 {
		t.Fatalf("slot height %v, want the card's", slot.box.H)
	}
}

func rgbaAt(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x, y) }

func TestParseViewColor(t *testing.T) {
	c, ok := parseViewColor("#FF8000")
	if !ok || c.nrgba() != (color.NRGBA{255, 128, 0, 255}) {
		t.Fatalf("#FF8000 = %+v", c.nrgba())
	}
	c, ok = parseViewColor("#00000080")
	if !ok || c.nrgba().A != 128 {
		t.Fatalf("#00000080 = %+v", c.nrgba())
	}
	for _, bad := range []string{"", "FF8000", "#FF80", "#GG8000"} {
		if _, ok := parseViewColor(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestRasterViewBoxFillsRoundsAndBorders(t *testing.T) {
	red, _ := parseViewColor("#FF0000")
	green, _ := parseViewColor("#00FF00")
	img, margin := rasterViewBox(viewBoxSpec{w: 40, h: 20, radius: 8, fill: viewPaint{solid: red}, borderWidth: 2, border: viewPaint{solid: green}}, 2)
	if margin != 0 || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 40 {
		t.Fatalf("bitmap %v, margin %v", img.Bounds(), margin)
	}
	if got := rgbaAt(img, 40, 20); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("center %+v", got)
	}
	if got := rgbaAt(img, 40, 1); got.G != 255 || got.R != 0 {
		t.Fatalf("top border %+v", got)
	}
	if got := rgbaAt(img, 0, 0); got.A != 0 {
		t.Fatalf("rounded corner %+v", got)
	}
}

func TestRasterViewGradients(t *testing.T) {
	black, white := nativeui.ColorStop{ColorHex: "#000000"}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 1}
	linear := nativeui.LinearGradientFill(90, black, white)
	img, _ := rasterViewBox(viewBoxSpec{w: 100, h: 10, fill: viewPaintOfFill(linear)}, 1)
	left, right := rgbaAt(img, 2, 5), rgbaAt(img, 97, 5)
	mustErrIf(t, left.R > 20 || right.R < 235, "90 degrees runs left to right: left %+v, right %+v", left, right)
	down := nativeui.LinearGradientFill(180, black, white)
	img, _ = rasterViewBox(viewBoxSpec{w: 10, h: 100, fill: viewPaintOfFill(down)}, 1)
	if top, bottom := rgbaAt(img, 5, 2), rgbaAt(img, 5, 97); top.R > 20 || bottom.R < 235 {
		t.Fatalf("180 degrees runs top to bottom: %+v %+v", top, bottom)
	}
	radial := nativeui.RadialGradientFill(nativeui.ColorStop{ColorHex: "#FFFFFF"}, nativeui.ColorStop{ColorHex: "#000000", Location: 1})
	img, _ = rasterViewBox(viewBoxSpec{w: 100, h: 100, fill: viewPaintOfFill(radial)}, 1)
	if center, corner := rgbaAt(img, 50, 50), rgbaAt(img, 1, 1); center.R < 240 || corner.R > 20 {
		t.Fatalf("radial: center %+v, corner %+v", center, corner)
	}
	if c := viewStopColor([]nativeui.ColorStop{{ColorHex: "#FFFFFF", Location: 1}, {ColorHex: "#000000"}}, 0.5); !viewNear(c.R, 0.5) {
		t.Fatalf("unsorted stops: %+v", c)
	}
	if c := viewStopColor(nil, 0.5); c != (viewColor{}) {
		t.Fatalf("empty stops: %+v", c)
	}
	if c := viewStopColor([]nativeui.ColorStop{{ColorHex: "#112233", Location: 0.4}}, 0.9); c.nrgba() != (color.NRGBA{0x11, 0x22, 0x33, 0xff}) {
		t.Fatalf("single stop: %+v", c)
	}
	stepStops := []nativeui.ColorStop{
		{ColorHex: "#FF0000", Location: 0.5},
		{ColorHex: "#0000FF", Location: 0.5},
	}
	if c := viewStopColor(stepStops, 0.2); c.nrgba() != (color.NRGBA{0xff, 0, 0, 0xff}) {
		t.Fatalf("before duplicate stop: %+v", c)
	}
	if c := viewStopColor(stepStops, 0.8); c.nrgba() != (color.NRGBA{0, 0, 0xff, 0xff}) {
		t.Fatalf("after duplicate stop: %+v", c)
	}
	// Every gradient, smooth or steep, matches viewGradientAt within one level.
	smooth := []nativeui.ColorStop{
		{ColorHex: "#102030", Location: 0},
		{ColorHex: "#4080C0", Location: 0.4},
		{ColorHex: "#F0E0D080", Location: 1},
	}
	for _, fill := range []*nativeui.Fill{
		nativeui.LinearGradientFill(135, smooth...),
		nativeui.RadialGradientFill(smooth...),
		nativeui.LinearGradientFill(90, nativeui.ColorStop{ColorHex: "#000000", Location: 0.4}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 0.5}),
		nativeui.RadialGradientFill(nativeui.ColorStop{ColorHex: "#FFFFFF00", Location: 0.2}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 0.24}),
	} {
		gImg := newViewGradientImage(fill.Gradient, 80, 50, 4, 2)
		for y := 0; y < 116; y += 7 {
			for x := range 176 {
				lx, ly := (float64(x)+0.5)/2-4, (float64(y)+0.5)/2-4
				want := viewGradientAt(fill.Gradient, 80, 50, lx, ly).nrgba()
				got := gImg.At(x, y).(color.NRGBA)
				diff := func(a, b uint8) int {
					if a > b {
						return int(a - b)
					}
					return int(b - a)
				}
				if diff(got.R, want.R) > 1 || diff(got.G, want.G) > 1 || diff(got.B, want.B) > 1 || diff(got.A, want.A) > 1 {
					t.Fatalf("%s at (%d,%d): got %+v, want %+v", fill.Gradient.Kind, x, y, got, want)
				}
			}
		}
	}
	narrow := nativeui.LinearGradientFill(90,
		nativeui.ColorStop{ColorHex: "#000000", Location: 0.499},
		nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 0.500},
		nativeui.ColorStop{ColorHex: "#000000", Location: 0.501},
	)
	img, _ = rasterViewBox(viewBoxSpec{w: 1000, h: 4, fill: viewPaintOfFill(narrow)}, 1)
	if left, right := rgbaAt(img, 499, 2), rgbaAt(img, 500, 2); left.R < 120 || right.R < 120 {
		t.Fatalf("narrow gradient lost center peak: left %+v, right %+v", left, right)
	}
}

func BenchmarkRasterViewGradients(b *testing.B) {
	stops := []nativeui.ColorStop{
		{ColorHex: "#0F172A", Location: 0},
		{ColorHex: "#2563EB", Location: 0.45},
		{ColorHex: "#38BDF8", Location: 0.8},
		{ColorHex: "#F8FAFC", Location: 1},
	}
	linear := viewBoxSpec{w: 200, h: 120, radius: 12, fill: viewPaintOfFill(nativeui.LinearGradientFill(135, stops...))}
	radial := viewBoxSpec{w: 200, h: 120, radius: 12, fill: viewPaintOfFill(nativeui.RadialGradientFill(stops...))}
	b.Run("linear_400x240", func(b *testing.B) {
		for b.Loop() {
			rasterViewBox(linear, 2)
		}
	})
	b.Run("radial_400x240", func(b *testing.B) {
		for b.Loop() {
			rasterViewBox(radial, 2)
		}
	})
}

func TestRasterViewShadowReachesOutsideTheBox(t *testing.T) {
	white, _ := parseViewColor("#FFFFFF")
	spec := viewBoxSpec{w: 20, h: 20, fill: viewPaint{solid: white}, shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.8, DY: 3}}
	img, margin := rasterViewBox(spec, 1)
	mustErrIf(t, margin <= 0, "a shadow left no margin")
	m := int(margin)
	below := rgbaAt(img, m+10, m+22)
	above := rgbaAt(img, m+10, m-6)
	mustErrIf(t, below.A == 0 || below.A <= above.A, "shadow below %+v, above %+v", below, above)
	if got := rgbaAt(img, m+10, m+10); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("fill over the shadow %+v", got)
	}
}

func TestParseViewPathFlattensCommands(t *testing.T) {
	paths := parseViewPath("M 2 2 L 22 2 Q 22 22 2 22 Z M5,5 C 6 6 7 7 8 8 L 9 9 10 10")
	mustErrIf(t, len(paths) != 2 || !paths[0].closed || paths[1].closed, "subpaths %+v", paths)
	first := paths[0].points
	mustErrIf(t, first[0] != (viewPoint{2, 2}) || first[1] != (viewPoint{22, 2}) || first[len(first)-1] != (viewPoint{2, 22}), "first subpath %v", first)
	if last := paths[1].points; last[len(last)-1] != (viewPoint{10, 10}) || last[len(last)-2] != (viewPoint{9, 9}) {
		t.Fatalf("an implicit line after L is lost: %v", last)
	}
	if got := parseViewPath("M1-2L3-4"); len(got) != 1 || got[0].points[1] != (viewPoint{3, -4}) {
		t.Fatalf("negative separators: %+v", got)
	}
}

func TestRasterViewVectorFillsAndStrokes(t *testing.T) {
	blue, _ := parseViewColor("#0000FF")
	filled := rasterViewVector(viewVectorSpec{path: "M 4 4 L 20 4 L 20 20 L 4 20 Z", color: blue, w: 24, h: 24}, 1)
	if got := rgbaAt(filled, 12, 12); got != (color.RGBA{0, 0, 255, 255}) {
		t.Fatalf("filled square center %+v", got)
	}
	if got := rgbaAt(filled, 1, 1); got.A != 0 {
		t.Fatalf("outside the square %+v", got)
	}
	stroked := rasterViewVector(viewVectorSpec{path: "M 4 12 L 20 12", color: blue, thickness: 2, w: 48, h: 48}, 1)
	if got := rgbaAt(stroked, 24, 24); got.B != 255 || got.A != 255 {
		t.Fatalf("stroke middle %+v", got)
	}
	if got := rgbaAt(stroked, 24, 30); got.A != 0 {
		t.Fatalf("beside the stroke %+v", got)
	}
	if got := rgbaAt(stroked, 7, 24); got.A == 0 {
		t.Fatalf("no round cap: %+v", got)
	}
	ring := rasterViewVector(viewVectorSpec{path: "M 2 2 L 22 2 L 22 22 L 2 22 Z M 8 8 L 8 16 L 16 16 L 16 8 Z", color: blue, w: 24, h: 24}, 1)
	if hole, solid := rgbaAt(ring, 12, 12), rgbaAt(ring, 4, 12); hole.A != 0 || solid.A != 255 {
		t.Fatalf("hole %+v, ring %+v", hole, solid)
	}
}

func TestViewAffineInvertsAndBounds(t *testing.T) {
	m := viewTranslate(-5, -5).then(viewRotate(90)).then(viewScale(2, 2)).then(viewTranslate(100, 50))
	p := m.apply(viewPoint{10, 0})
	inv, ok := m.invert()
	mustErrIf(t, !ok, "not invertible")
	if back := inv.apply(p); !viewNear(back.X, 10) || !viewNear(back.Y, 0) {
		t.Fatalf("round trip %+v", back)
	}
	b := viewRotate(90).bounds(10, 20)
	mustErrIf(t, !viewNear(b.W, 20) || !viewNear(b.H, 10), "bounds %+v", b)
}

func TestSharedScreenContract(t *testing.T) { renderertest.Check(t, screensRenderer) }
