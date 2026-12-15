package desktop

import (
	"image"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func tapBox(id string, tap nativeui.ViewAction) nativeui.View {
	return sized(nativeui.Box(nativeui.TextNode(id, nil)).WithID(id), 100, 60).
		WithGestures(nativeui.ViewGestures{OnTap: &tap})
}

func TestViewTapRunsOnReleaseInsideAndHonorsGuardInsets(t *testing.T) {
	root := nativeui.VStack(0,
		tapBox("plain", nativeui.ViewAction{Action: "tap", Values: map[string]string{"k": "v"}, FlashHex: "#FFFFFF80"}),
		tapBox("guarded", nativeui.ViewAction{Action: "guard", GuardInset: 10}),
		tapBox("edges", nativeui.ViewAction{Action: "edges", GuardInsets: &nativeui.EdgeInsets{Leading: 30}}),
	)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 400)
	if !vh.tap(vh.center("#plain")) || len(vh.calls) != 1 || vh.calls[0].action != "tap" || vh.calls[0].values["k"] != "v" {
		t.Fatalf("tap: %+v", vh.calls)
	}
	if len(vh.host.flashes) != 1 {
		t.Fatal("FlashHex added no wash")
	}
	ops := vh.host.paintOps(vh.clock.now(), false)
	washed := false
	for _, op := range ops {
		if op.kind == viewOpBox && op.key == "" && op.box.fill.solid.A > 0.4 && op.box.fill.solid.R == 1 {
			washed = true
		}
	}
	if !washed {
		t.Fatal("the wash is not drawn over the node")
	}
	vh.clock.advance(viewFlashTime)
	vh.host.tick(vh.clock.now())
	if len(vh.host.flashes) != 0 {
		t.Fatal("the wash did not fade out")
	}
	// A press that moves past the slop does not tap.
	p := vh.center("#plain")
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{p.X + 20, p.Y})
	vh.host.pointerUp(viewPoint{p.X + 20, p.Y}, true)
	if len(vh.calls) != 1 {
		t.Fatalf("a moved press tapped: %+v", vh.calls)
	}
	guarded := vh.abs("#guarded")
	vh.tap(viewPoint{guarded.X + 5, guarded.Y + 30})
	vh.tap(viewPoint{guarded.X + 95, guarded.Y + 55})
	if len(vh.calls) != 1 {
		t.Fatalf("a tap in the guard margin ran: %+v", vh.calls)
	}
	vh.tap(viewPoint{guarded.X + 50, guarded.Y + 30})
	edges := vh.abs("#edges")
	vh.tap(viewPoint{edges.X + 20, edges.Y + 30})
	vh.tap(viewPoint{edges.X + 90, edges.Y + 5})
	if len(vh.calls) != 3 || vh.calls[1].action != "guard" || vh.calls[2].action != "edges" {
		t.Fatalf("guarded taps: %+v", vh.calls)
	}
}

func TestViewButtonsSwitchesAndDestinations(t *testing.T) {
	root := nativeui.VStack(4,
		nativeui.ButtonNode("Save", "save", map[string]string{"id": "7"}).WithID("save"),
		nativeui.View{Kind: nativeui.ViewButton, ID: "open", Label: "Open", Destination: "/next"},
		nativeui.View{Kind: nativeui.ViewButton, ID: "off", Label: "Off", Action: "save", Disabled: true},
		nativeui.SwitchNode("Wi-Fi", true, "wifi", map[string]string{"net": "home"}).WithID("wifi"),
	)
	vh := newViewHarness(t, root, 300, 400)
	vh.tap(vh.center("#save"))
	vh.tap(vh.center("#open"))
	vh.tap(vh.center("#off"))
	vh.tap(vh.center("#wifi"))
	if len(vh.calls) != 2 || vh.calls[0].values["id"] != "7" || vh.calls[1].action != "wifi" ||
		vh.calls[1].values["checked"] != "false" || vh.calls[1].values["net"] != "home" {
		t.Fatalf("calls %+v", vh.calls)
	}
	if len(vh.opened) != 1 || vh.opened[0] != "/next" {
		t.Fatalf("opened %v", vh.opened)
	}
}

func TestViewPressesPassThroughNodesWithoutInput(t *testing.T) {
	root := nativeui.ZStack(
		nativeui.ButtonNode("Under", "under", nil).WithID("under"),
		nativeui.TextNode("A label over the button", nil).WithID("label"),
	)
	vh := newViewHarness(t, root, 200, 100)
	vh.tap(viewPoint{100, 50})
	if len(vh.calls) != 1 || vh.calls[0].action != "under" {
		t.Fatalf("a label blocked the button: %+v", vh.calls)
	}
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
	vh.clock.advance(time.Millisecond)
	vh.host.tick(vh.clock.now())
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(p, true)
	if len(vh.calls) != 3 {
		t.Fatalf("hold, two repeats and no tap: %+v", vh.calls)
	}
	for _, call := range vh.calls {
		if call.action != "hold" {
			t.Fatalf("a tap ran after a hold: %+v", vh.calls)
		}
	}
	// Moving past DragCancelPt cancels the hold; a short press taps.
	vh.calls = nil
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{p.X + 13, p.Y})
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(viewPoint{p.X + 13, p.Y}, true)
	vh.tap(p)
	if len(vh.calls) != 1 || vh.calls[0].action != "tap" {
		t.Fatalf("calls %+v", vh.calls)
	}
}

func TestViewDragAndDropHighlightsAndDispatches(t *testing.T) {
	chip := sized(nativeui.Box(nativeui.TextNode("Apple", nil)).WithID("chip"), 60, 40).WithGestures(nativeui.ViewGestures{
		Draggable: &nativeui.DragSource{Payload: "apple", PreviewLabel: "Apple", MultiTouchRemove: true, ExcludeTargetID: "skip"},
	})
	bin := sized(nativeui.Box().WithID("bin"), 120, 80).WithGestures(nativeui.ViewGestures{
		DropTarget: &nativeui.DropZone{Action: "drop", Values: map[string]string{"zone": "basket"}, HighlightTintHex: "#00FF00"},
	})
	skip := sized(nativeui.Box().WithID("skip"), 120, 80).WithGestures(nativeui.ViewGestures{
		DropTarget: &nativeui.DropZone{Action: "drop"},
	})
	root := nativeui.VStack(20, chip, bin, skip)
	root.Align = "leading"
	vh := newViewHarness(t, root, 300, 400)
	from := vh.center("#chip")
	to := vh.center("#bin")
	vh.host.pointerDown(from, false)
	vh.host.pointerMove(viewPoint{from.X + 10, from.Y})
	vh.host.pointerMove(to)
	if press := vh.host.press; press == nil || !press.dragging || press.hover != "#bin" {
		t.Fatalf("press %+v", vh.host.press)
	}
	highlight, puck := false, false
	for _, op := range vh.host.paintOps(vh.clock.now(), false) {
		if op.kind == viewOpBox && op.box.fill.solid.G == 1 && op.box.fill.solid.R == 0 {
			highlight = true
		}
		if op.kind == viewOpText && len(op.text.lines) == 1 && op.text.lines[0] == "Apple" && op.key == "" {
			puck = true
		}
	}
	if !highlight || !puck {
		t.Fatalf("highlight %v, preview %v", highlight, puck)
	}
	if _, animating := vh.host.tick(vh.clock.now()); !animating {
		t.Fatal("a drag does not keep frames coming")
	}
	if !vh.host.pointerUp(to, true) {
		t.Fatal("the drop ran nothing")
	}
	got := vh.calls[0]
	if got.action != "drop" || got.values["dragPayload"] != "apple" || got.values["dropTarget"] != "bin" ||
		got.values["count"] != "1" || got.values["remove"] != "false" || got.values["zone"] != "basket" {
		t.Fatalf("drop %+v", got)
	}
	// ExcludeTargetID skips that target; Alt with MultiTouchRemove removes.
	vh.calls = nil
	vh.host.pointerDown(from, true)
	vh.host.pointerMove(vh.center("#skip"))
	vh.host.pointerUp(vh.center("#skip"), true)
	vh.host.pointerDown(from, true)
	vh.host.pointerMove(to)
	vh.host.pointerUp(to, true)
	if len(vh.calls) != 1 || vh.calls[0].values["remove"] != "true" || vh.calls[0].values["count"] != "-1" {
		t.Fatalf("calls %+v", vh.calls)
	}
}

func motionCard(motion nativeui.ViewMotion) nativeui.View {
	return sized(nativeui.Box(nativeui.TextNode("Card", nil)).WithID("card"), 100, 100).WithMotion(motion)
}

func TestViewMotionPansRubberBandsAndSnaps(t *testing.T) {
	card := motionCard(nativeui.ViewMotion{Axis: "x", MinX: 0, MaxX: 200, RubberBand: true,
		SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 200}},
		OnSnap:     &nativeui.ViewAction{Action: "snapped", Values: map[string]string{"panel": "a"}},
		Bindings: []nativeui.MotionBinding{
			{TargetID: "shade", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 0, OutputMax: 1, Clamp: true},
		},
	})
	shade := sized(nativeui.Box().WithID("shade"), 50, 50)
	root := nativeui.ZStack(card, shade)
	root.Align = "top-leading"
	vh := newViewHarness(t, root, 400, 300)
	start := vh.center("#card")
	vh.host.pointerDown(start, false)
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 100, start.Y + 30})
	ms := vh.host.motionState(vh.item("#card"))
	if !viewNear(ms.tx, 100) || ms.ty != 0 {
		t.Fatalf("pan x: %v, %v", ms.tx, ms.ty)
	}
	visuals := vh.host.visualsAt(vh.clock.now())
	if !viewNear(visuals[vh.item("#shade").index].alpha, 0.5) {
		t.Fatalf("binding opacity %v, want 0.5", visuals[vh.item("#shade").index].alpha)
	}
	// Past the bounds the card resists.
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 320, start.Y})
	if ms.tx <= 200 || ms.tx >= 320 {
		t.Fatalf("rubber band: %v", ms.tx)
	}
	// Released fast toward open, the card settles there and reports it.
	vh.clock.advance(10 * time.Millisecond)
	vh.host.pointerMove(viewPoint{start.X + 330, start.Y})
	if vh.host.pointerUp(viewPoint{start.X + 330, start.Y}, true) {
		t.Fatal("OnSnap ran before the spring settled")
	}
	if !ms.settling || ms.toX != 200 || ms.snap != "open" {
		t.Fatalf("settle %+v", ms)
	}
	vh.clock.advance(100 * time.Millisecond)
	if acted, animating := vh.host.tick(vh.clock.now()); acted || !animating {
		t.Fatalf("mid-settle: acted %v animating %v", acted, animating)
	}
	vh.clock.advance(time.Second)
	acted, _ := vh.host.tick(vh.clock.now())
	if !acted || ms.tx != 200 || ms.settling {
		t.Fatalf("settled: acted %v, tx %v", acted, ms.tx)
	}
	got := vh.calls[0]
	if got.action != "snapped" || got.values["snapId"] != "open" || got.values["x"] != "200" || got.values["y"] != "0" || got.values["panel"] != "a" {
		t.Fatalf("snap call %+v", got)
	}
	// Hit testing follows the moved card.
	moved := vh.center("#card")
	if !viewNear(moved.X, start.X+200) {
		t.Fatalf("card center %v, want %v", moved.X, start.X+200)
	}
	// A patched tree keeps the card where it settled.
	vh.set(root, 400, 300)
	if ms := vh.host.motionState(vh.item("#card")); ms.tx != 200 {
		t.Fatalf("after a patch the card is at %v", ms.tx)
	}
}

func TestViewMotionInitialSnapAndPressBindings(t *testing.T) {
	card := motionCard(nativeui.ViewMotion{Axis: "y", MaxY: 300, InitialSnapID: "half",
		SnapPoints: []nativeui.MotionSnap{{ID: "top"}, {ID: "half", Y: 150}}})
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
	m := vh.host.visualsAt(vh.clock.now())[vh.item("#press").index].m
	if !viewNear(m.a, 0.9) {
		t.Fatalf("pressed scale %v", m.a)
	}
	vh.host.pointerUp(p, true)
	m = vh.host.visualsAt(vh.clock.now())[vh.item("#press").index].m
	if !viewNear(m.a, 1) {
		t.Fatalf("released scale %v", m.a)
	}
}

func TestViewTransformsMoveHitTestingAndOpacityHides(t *testing.T) {
	half := 0.0
	moved := tapBox("moved", nativeui.ViewAction{Action: "moved"})
	moved.Style.OffsetX, moved.Style.OffsetY = 150, 20
	hidden := tapBox("hidden", nativeui.ViewAction{Action: "hidden"})
	hidden.Style.Opacity = &half
	turned := tapBox("turned", nativeui.ViewAction{Action: "turned"})
	turned.Style.RotationDeg, turned.Style.Scale = 90, 0.5
	root := nativeui.VStack(0, moved, hidden, turned)
	root.Align = "leading"
	vh := newViewHarness(t, root, 400, 400)
	box := vh.abs("#moved")
	vh.tap(viewPoint{box.X + 10, box.Y + 10}) // where it was laid out
	vh.tap(viewPoint{box.X + 160, box.Y + 30})
	vh.tap(vh.center("#hidden"))
	turnedBox := vh.abs("#turned")
	vh.tap(viewPoint{turnedBox.X + 5, turnedBox.Y + 30}) // outside the scaled, turned box
	vh.tap(viewPoint{turnedBox.X + 50, turnedBox.Y + 30})
	if len(vh.calls) != 2 || vh.calls[0].action != "moved" || vh.calls[1].action != "turned" {
		t.Fatalf("calls %+v", vh.calls)
	}
}

func TestViewWheelScrollsAndKeepsOffsetsAcrossPatches(t *testing.T) {
	rows := func(n int, label string) []nativeui.View {
		var out []nativeui.View
		for i := range n {
			out = append(out, nativeui.ButtonNode(label+string(rune('A'+i)), "row", map[string]string{"row": string(rune('A' + i))}))
		}
		return out
	}
	list := nativeui.ScrollView("vertical", rows(20, "Row ")...).WithID("list")
	vh := newViewHarness(t, nativeui.VStack(0, list), 300, 200)
	if !vh.host.wheel(viewPoint{100, 100}, 0, -1) {
		t.Fatal("the wheel did not scroll")
	}
	state := vh.host.nodeState("#list")
	if state.scrollY != viewWheelPixels {
		t.Fatalf("offset %v", state.scrollY)
	}
	// The button under the pointer is the scrolled one.
	vh.tap(viewPoint{100, 20})
	if vh.calls[0].values["row"] != "B" {
		t.Fatalf("tapped %+v", vh.calls[0])
	}
	// A new tree with the same keys keeps the offset; a shorter list clamps it.
	vh.set(nativeui.VStack(0, nativeui.ScrollView("vertical", rows(20, "Item ")...).WithID("list")), 300, 200)
	if vh.host.nodeState("#list").scrollY != viewWheelPixels {
		t.Fatal("a patch lost the scroll offset")
	}
	vh.host.wheel(viewPoint{100, 100}, 0, -100)
	_, limit := vh.item("#list").scrollLimit()
	if vh.host.nodeState("#list").scrollY != limit {
		t.Fatalf("offset %v, limit %v", vh.host.nodeState("#list").scrollY, limit)
	}
	vh.set(nativeui.VStack(0, nativeui.ScrollView("vertical", rows(5, "Row ")...).WithID("list")), 300, 200)
	_, limit = vh.item("#list").scrollLimit()
	if got := vh.host.nodeState("#list").scrollY; got != limit {
		t.Fatalf("offset %v after the list shrank, limit %v", got, limit)
	}
	// A horizontal area takes a vertical wheel too.
	strip := nativeui.ScrollView("horizontal", rows(20, "Tab ")...).WithID("strip").WithStyle(nativeui.ViewStyle{Height: 50})
	vh.set(nativeui.VStack(0, strip), 300, 200)
	if !vh.host.wheel(viewPoint{100, 25}, 0, -1) || vh.host.nodeState("#strip").scrollX != viewWheelPixels {
		t.Fatalf("horizontal offset %v", vh.host.nodeState("#strip").scrollX)
	}
	// A scroll area that was removed takes its state with it.
	vh.set(nativeui.VStack(0), 300, 200)
	if _, kept := vh.host.states["#strip"]; kept {
		t.Fatal("removed node kept its state")
	}
}

func TestViewKeyboardFocusVisitsTargets(t *testing.T) {
	root := nativeui.VStack(0,
		nativeui.TextNode("Title", nil),
		nativeui.ButtonNode("One", "one", nil).WithID("one"),
		tapBox("two", nativeui.ViewAction{Action: "two"}),
		nativeui.View{Kind: nativeui.ViewButton, ID: "off", Label: "Off", Action: "one", Disabled: true},
		nativeui.SwitchNode("Three", false, "three", nil).WithID("three"),
	)
	vh := newViewHarness(t, root, 300, 600)
	var visited []string
	for vh.host.focusStep(false) {
		visited = append(visited, vh.host.focus)
	}
	if got := len(visited); got != 3 || visited[0] != "#one" || visited[1] != "#two" || visited[2] != "#three" {
		t.Fatalf("focus visited %v", visited)
	}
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
	var rows []nativeui.View
	for i := range 12 {
		rows = append(rows, nativeui.ButtonNode("Row", "row", nil).WithID("row"+string(rune('a'+i))))
	}
	vh := newViewHarness(t, nativeui.VStack(0, nativeui.ScrollView("vertical", rows...).WithID("list")), 300, 120)
	vh.host.focusEdge(true)
	state := vh.host.nodeState("#list")
	_, limit := vh.item("#list").scrollLimit()
	if state.scrollY != limit {
		t.Fatalf("offset %v, want the end %v", state.scrollY, limit)
	}
}

func TestViewAnimationsSampleAndDoNotReplayAfterPatches(t *testing.T) {
	cases := []struct {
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
	}
	for _, c := range cases {
		s, running := sampleViewAnimation(&nativeui.ViewAnimation{Kind: c.kind}, c.elapsed)
		if !c.check(s) || running != c.running {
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
	if _, animating := vh.host.tick(vh.clock.now()); animating {
		t.Fatal("a finished fade keeps frames coming")
	}
	if alpha := vh.host.visualsAt(vh.clock.now())[vh.item("#toast").index].alpha; alpha != 0 {
		t.Fatalf("faded toast alpha %v", alpha)
	}
	// A patched tree with the same animation does not replay it.
	vh.set(nativeui.VStack(4, fade), 300, 100)
	if vh.host.nodeState("#toast").animStart != started {
		t.Fatal("a patch replayed a one-shot animation")
	}
	changed := fade.WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 800})
	vh.set(nativeui.VStack(4, changed), 300, 100)
	if vh.host.nodeState("#toast").animStart == started {
		t.Fatal("a changed animation did not start again")
	}
}

func TestViewPaintOpsDrawTheTree(t *testing.T) {
	path := "M 4 4 L 20 4 L 12 20 Z"
	root := nativeui.VStack(8,
		nativeui.TextNode("Heading", &nativeui.TextStyle{Size: 20, Weight: "bold", ColorHex: "#FF0000", Align: "center",
			Shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 2, DY: 1}}).WithID("title"),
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
	find := func(key string, kind viewOpKind) *viewOp {
		for i := range ops {
			if ops[i].key == key && ops[i].kind == kind {
				return &ops[i]
			}
		}
		return nil
	}
	if ops[0].kind != viewOpBox || ops[0].box.fill.solid.key() != "101010ff" {
		t.Fatalf("theme background %+v", ops[0])
	}
	title := find("#title", viewOpText)
	if title == nil || title.text.font.size != 20 || !title.text.font.bold || title.text.align != "center" || title.text.ink.R != 1 || title.text.shadow == nil {
		t.Fatalf("title %+v", title)
	}
	card := find("#card", viewOpBox)
	if card == nil || card.box.fill.gradient == nil || card.box.borderWidth != 2 || card.box.radius != 12 {
		t.Fatalf("card %+v", card)
	}
	icon := find("#icon", viewOpVector)
	if icon == nil || icon.vector.path != path || icon.vector.thickness != 2 || icon.w != 24 {
		t.Fatalf("icon %+v", icon)
	}
	rule := find("#rule", viewOpBox)
	if rule == nil || rule.h != 1 || rule.w != 300 || rule.box.fill.solid != viewDividerInk {
		t.Fatalf("rule %+v", rule)
	}
	// The switch's track takes the theme's accent when checked.
	accented := false
	for _, op := range ops {
		if op.key == "#toggle" && op.kind == viewOpBox && op.box.fill.solid.key() == "ff8800ff" {
			accented = true
		}
	}
	if !accented {
		t.Fatal("the checked switch does not use the accent")
	}
}

func TestViewPatchCancelsRetainedDragAndHoverWhenGesturesDisappear(t *testing.T) {
	source := sized(nativeui.Box().WithID("src"), 80, 60).WithGestures(nativeui.ViewGestures{
		Draggable: &nativeui.DragSource{Payload: "card", PreviewLabel: "Card"},
	})
	target := sized(nativeui.Box().WithID("dst"), 80, 60).WithGestures(nativeui.ViewGestures{
		DropTarget: &nativeui.DropZone{Action: "drop", HighlightTintHex: "#FFAA00"},
	})
	root := nativeui.HStack(20, source, target)
	root.Align = "top"
	vh := newViewHarness(t, root, 300, 120)

	// Start dragging #src over #dst.
	from := vh.center("#src")
	to := vh.center("#dst")
	if !vh.host.pointerDown(from, false) {
		t.Fatal("pointerDown did not start on draggable")
	}
	vh.host.pointerMove(to)
	if vh.host.press == nil || !vh.host.press.dragging || vh.host.press.hover != "#dst" {
		t.Fatalf("expected active drag hovering #dst, got %+v", vh.host.press)
	}

	// Patch 1: keep #dst's ID but remove its DropTarget gesture.
	noDrop := nativeui.HStack(20, source, sized(nativeui.Box().WithID("dst"), 80, 60))
	noDrop.Align = "top"
	vh.set(noDrop, 300, 120)
	if vh.host.press.hover != "" {
		t.Fatalf("hover was retained after DropTarget removal: %q", vh.host.press.hover)
	}
	if !vh.host.press.dragging || vh.host.press.drag != "#src" {
		t.Fatalf("drag should remain active while source still has Draggable: %+v", vh.host.press)
	}
	// Painting and moving must not panic when hover was cleared.
	_ = vh.host.paintOps(vh.clock.now(), false)
	vh.host.pointerMove(viewPoint{to.X + 2, to.Y})

	// Patch 2: keep #src's ID but remove its Draggable gesture.
	noDrag := nativeui.HStack(20, sized(nativeui.Box().WithID("src"), 80, 60), target)
	noDrag.Align = "top"
	vh.set(noDrag, 300, 120)
	if vh.host.press.drag != "" || vh.host.press.dragging || vh.host.press.hover != "" {
		t.Fatalf("drag was retained after Draggable removal: %+v", vh.host.press)
	}
	// Painting, moving, and releasing must not panic or dispatch a drop.
	_ = vh.host.paintOps(vh.clock.now(), false)
	vh.host.pointerMove(to)
	if vh.host.pointerUp(to, true) {
		t.Fatal("cancelled drag dispatched an action on release")
	}
	if len(vh.calls) != 0 {
		t.Fatalf("unexpected calls after cancelled drag: %+v", vh.calls)
	}
}

func TestViewPatchCancelsRetainedPressTargetsWhenDisabledOrRemoved(t *testing.T) {
	holdNode := sized(nativeui.Box().WithID("hold"), 80, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 100},
		OnTap:  &nativeui.ViewAction{Action: "tap"},
	})
	root := nativeui.VStack(0, holdNode)
	vh := newViewHarness(t, root, 200, 120)

	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	if vh.host.press == nil || vh.host.press.hold != "#hold" || vh.host.press.tap != "#hold" {
		t.Fatalf("expected hold and tap targets, got %+v", vh.host.press)
	}
	// Patch retains #hold ID but removes gestures.
	plain := nativeui.VStack(0, sized(nativeui.Box().WithID("hold"), 80, 60))
	vh.set(plain, 200, 120)
	if vh.host.press.hold != "" || vh.host.press.tap != "" {
		t.Fatalf("press retained removed hold/tap gestures: %+v", vh.host.press)
	}
	vh.clock.advance(200 * time.Millisecond)
	acted, _ := vh.host.tick(vh.clock.now())
	if acted || vh.host.pointerUp(p, true) || len(vh.calls) != 0 {
		t.Fatalf("removed gestures still fired: acted=%v calls=%+v", acted, vh.calls)
	}
}

func TestViewPatchReplacesStateWhenKindChangesUnderSameID(t *testing.T) {
	motion := nativeui.ViewMotion{Axis: "x", MaxX: 200, InitialSnapID: "start",
		SnapPoints: []nativeui.MotionSnap{{ID: "start", X: 20}}}
	animation := nativeui.ViewAnimation{Kind: "ease-out", DurationMs: 400}
	gesture := nativeui.ViewGestures{OnTap: &nativeui.ViewAction{Action: "tap", FlashHex: "#FFFFFF80"}, Motion: &motion}
	makeNode := func(node nativeui.View) nativeui.View {
		return sized(node.WithID("card"), 100, 60).WithGestures(gesture).WithAnimation(animation)
	}
	first := makeNode(nativeui.TextNode("Old", nil))
	vh := newViewHarness(t, nativeui.ZStack(first), 300, 120)
	vh.clock.advance(time.Second)
	p := vh.center("#card")
	vh.host.pointerDown(p, false)
	vh.host.pointerMove(viewPoint{X: p.X + 50, Y: p.Y})
	if old := vh.host.motionState(vh.item("#card")); old.tx != 70 || !old.pressed || len(vh.host.flashes) != 1 {
		t.Fatalf("old node did not accumulate motion and press state: %+v", old)
	}

	second := makeNode(nativeui.Box(nativeui.TextNode("New", nil)))
	vh.set(nativeui.ZStack(second), 300, 120)
	if replacement := vh.host.motionState(vh.item("#card")); replacement.tx != 20 || replacement.pressed {
		t.Fatalf("new kind inherited old motion: %+v", replacement)
	}
	visual := vh.host.visualsAt(vh.clock.now())[vh.item("#card").index]
	if visual.alpha != 0 || vh.host.focus != "" || len(vh.host.flashes) != 0 || vh.host.press.panning {
		t.Fatalf("new kind inherited animation, focus or press: alpha %v, focus %q, flashes %d, press %+v",
			visual.alpha, vh.host.focus, len(vh.host.flashes), vh.host.press)
	}
	vh.clock.advance(time.Second)
	vh.host.pointerUp(vh.center("#card"), true)
	if len(vh.calls) != 0 {
		t.Fatalf("release activated a replacement node: %+v", vh.calls)
	}
}

func TestViewPatchClearsFocusAndMotionForUnavailableTargets(t *testing.T) {
	motion := nativeui.ViewMotion{Axis: "x", MaxX: 200}
	card := motionCard(motion)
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
		t.Fatalf("disabled node kept focus or an active pan: %+v, focus %q", vh.host.press, vh.host.focus)
	}
	vh.host.pointerUp(p, true)

	withoutMotion := card.WithGestures(nativeui.ViewGestures{OnTap: &nativeui.ViewAction{Action: "tap"}})
	vh.set(nativeui.ZStack(withoutMotion), 300, 120)
	if vh.host.nodeState("#card").motion != nil {
		t.Fatal("a node still has motion state after its motion gesture was removed")
	}
	vh.host.update(viewContent{}, viewSize{W: 300, H: 120}, nil)
	if len(vh.host.states) != 0 || len(vh.host.accElements("view", image.Point{}, true)) != 0 {
		t.Fatal("clearing the tree kept state or accessibility elements")
	}
}

func TestViewDisabledControlsAreInertAcrossInputPaths(t *testing.T) {
	disabled := sized(nativeui.Box().WithID("disabled"), 100, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold"},
		OnTap:  &nativeui.ViewAction{Action: "tap"},
		Motion: &nativeui.ViewMotion{Axis: "x", MaxX: 100},
	})
	disabled.Disabled = true
	holdOnly := disabled.WithGestures(nativeui.ViewGestures{OnHold: &nativeui.HoldAction{Action: "hold"}})
	vh := newViewHarness(t, nativeui.ZStack(holdOnly), 200, 100)
	it := vh.item("#disabled")
	if viewInteractive(it.view) || vh.host.targetable(it) || vh.host.focusEdge(false) || vh.host.pointerDown(vh.center("#disabled"), false) {
		t.Fatal("disabled hold target took pointer or keyboard focus")
	}
	vh.set(nativeui.ZStack(disabled), 200, 100)
	it = vh.item("#disabled")
	if viewTappable(it.view) || vh.host.activate(it) || len(vh.calls) != 0 {
		t.Fatal("direct activation dispatched a disabled action")
	}

	// An enabled child may take input, but it must not delegate that input to
	// gestures on a disabled ancestor.
	child := nativeui.ButtonNode("Child", "child", nil).WithID("child")
	disabled.Children = []nativeui.View{child}
	vh.set(nativeui.ZStack(disabled), 200, 100)
	if !vh.host.pointerDown(vh.center("#child"), false) {
		t.Fatal("enabled child did not take input")
	}
	if p := vh.host.press; p.hold != "" || p.motion != "" || p.tap != "#child" {
		t.Fatalf("disabled ancestor owned a gesture: %+v", p)
	}
}

func TestViewRejectsDisabledInFlightGestureTargets(t *testing.T) {
	// Inject stale keys into the gesture paths directly to verify their own
	// guards, independently of cancellation in update.
	driver := motionCard(nativeui.ViewMotion{Axis: "x", MaxX: 100})
	driver.Gestures.OnHold = &nativeui.HoldAction{Action: "hold"}
	driver.Disabled = true
	source := sized(nativeui.Box().WithID("source"), 60, 60).
		WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{Payload: "card"}})
	target := sized(nativeui.Box().WithID("target"), 60, 60).
		WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "drop"}})
	root := nativeui.HStack(10, driver, source, target)
	vh := newViewHarness(t, root, 300, 100)
	p := vh.center("#card")
	vh.host.press = &viewPress{hold: "#card", holdCancel: 100, motion: "#card", panning: true, start: p, last: p, lastTime: vh.clock.now()}
	vh.host.pointerMove(viewPoint{X: p.X + 50, Y: p.Y})
	ms := vh.host.motionState(vh.item("#card"))
	if ms.tx != 0 {
		t.Fatalf("a stale pan moved the disabled node to %v", ms.tx)
	}
	ms.tx = 120 // A cancelled release must also avoid starting a spring.
	if acted, _ := vh.host.tick(vh.clock.now()); acted || len(vh.calls) != 0 {
		t.Fatalf("a stale hold fired: %+v", vh.calls)
	}
	vh.host.pointerUp(p, true)
	if ms.settling {
		t.Fatal("a stale release settled a disabled motion driver")
	}

	for _, disabledKey := range []string{"source", "target"} {
		t.Run(disabledKey, func(t *testing.T) {
			patched := root
			patched.Children = slices.Clone(root.Children)
			for i := range patched.Children {
				patched.Children[i].Disabled = patched.Children[i].ID == disabledKey
			}
			vh.set(patched, 300, 100)
			press := &viewPress{drag: "#source", hover: "#target", dragging: true}
			if vh.host.drop(press) {
				t.Fatal("a stale drag dispatched with a disabled source or target")
			}
			vh.host.dragOver(press, vh.center("#target"))
			if press.hover != "" || (disabledKey == "source" && press.dragging) {
				t.Fatalf("disabled %s still participated in drag: %+v", disabledKey, press)
			}
		})
	}
}

func TestViewHoldFiresOnceAndIgnoresCancelledTap(t *testing.T) {
	hold := sized(nativeui.Box().WithID("hold"), 100, 60).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 1},
		OnTap:  &nativeui.ViewAction{Action: "tap", GuardInset: 10},
	})
	vh := newViewHarness(t, nativeui.ZStack(hold), 200, 100)
	box := vh.abs("#hold")
	edge := viewPoint{X: box.X + 3, Y: box.Y + 20}
	vh.host.pointerDown(edge, false)
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.host.pointerUp(edge, true)
	if len(vh.calls) != 0 {
		t.Fatalf("hold in the guard margin ran: %+v", vh.calls)
	}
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
	if len(vh.calls) != 1 || vh.calls[0].action != "hold" {
		t.Fatalf("repeated hold or cancelled tap dispatched: %+v", vh.calls)
	}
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
			motion := *v.Gestures.Motion
			motion.SnapPoints = motion.SnapPoints[:1]
			*v = v.WithMotion(motion)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := motionCard(nativeui.ViewMotion{Axis: "x", MaxX: 100,
				SnapPoints: []nativeui.MotionSnap{{ID: "closed"}, {ID: "open", X: 100}},
				OnSnap:     &nativeui.ViewAction{Action: "snap"}})
			vh := newViewHarness(t, nativeui.ZStack(card), 300, 120)
			p := vh.center("#card")
			vh.host.pointerDown(p, false)
			p.X += 75
			vh.clock.advance(time.Second)
			vh.host.pointerMove(p)
			vh.host.pointerUp(p, tc.commit)
			state := vh.host.motionState(vh.item("#card"))
			if !state.settling || state.snap != "open" {
				t.Fatalf("pan did not spring toward an open snap: %+v", state)
			}
			tc.patch(&card)
			vh.set(nativeui.ZStack(card), 300, 120)
			vh.clock.advance(time.Second)
			vh.host.tick(vh.clock.now())
			if len(vh.calls) != 0 {
				t.Fatalf("invalid snap emitted an action: %+v", vh.calls)
			}
		})
	}
}

func TestViewPatchUpdatesDropRulesDuringDrag(t *testing.T) {
	for _, exclude := range []bool{false, true} {
		name := "removal no longer allowed"
		if exclude {
			name = "target newly excluded"
		}
		t.Run(name, func(t *testing.T) {
			source := sized(nativeui.Box().WithID("source"), 80, 60).WithGestures(nativeui.ViewGestures{
				Draggable: &nativeui.DragSource{Payload: "item", MultiTouchRemove: true},
			})
			target := sized(nativeui.Box().WithID("target"), 80, 60).WithGestures(nativeui.ViewGestures{
				DropTarget: &nativeui.DropZone{Action: "drop"},
			})
			vh := newViewHarness(t, nativeui.HStack(20, source, target), 300, 120)
			p := vh.center("#target")
			vh.host.pointerDown(vh.center("#source"), true)
			vh.host.pointerMove(p)
			if press := vh.host.press; press.hover != "#target" || !press.remove {
				t.Fatalf("expected a removal drag: %+v", press)
			}
			updated := *source.Gestures.Draggable
			updated.MultiTouchRemove = false
			if exclude {
				updated.ExcludeTargetID = "target"
			}
			vh.set(nativeui.HStack(20, source.WithGestures(nativeui.ViewGestures{Draggable: &updated}), target), 300, 120)
			vh.host.pointerUp(p, true)
			if exclude {
				if len(vh.calls) != 0 {
					t.Fatalf("newly excluded target received %+v", vh.calls)
				}
			} else if len(vh.calls) != 1 || vh.calls[0].values["remove"] != "false" || vh.calls[0].values["count"] != "1" {
				t.Fatalf("removed modifier persisted in %+v", vh.calls)
			}
		})
	}
}

func TestViewDragTakesPriorityAndCapsSwirlCount(t *testing.T) {
	source := sized(nativeui.Box().WithID("source"), 80, 60).WithGestures(nativeui.ViewGestures{
		OnHold:    &nativeui.HoldAction{Action: "hold", DelayMs: 50},
		Motion:    &nativeui.ViewMotion{Axis: "x", MaxX: 100},
		Draggable: &nativeui.DragSource{Payload: "item", SwirlMultiply: true, SwirlMax: 2},
	})
	target := sized(nativeui.Box().WithID("target"), 120, 100).WithGestures(nativeui.ViewGestures{
		DropTarget: &nativeui.DropZone{Action: "drop"},
	})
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
	if len(vh.calls) != 0 {
		t.Fatalf("cancelled drop dispatched: %+v", vh.calls)
	}
}

func TestViewAccessibilityOmitsHiddenClippedAndInertTargets(t *testing.T) {
	zero := 0.0
	hidden := nativeui.ButtonNode("Hidden", "hidden", nil).WithStyle(nativeui.ViewStyle{Opacity: &zero})
	clipped := sized(nativeui.Box(nativeui.ButtonNode("Clipped", "clipped", nil).
		WithStyle(nativeui.ViewStyle{OffsetX: 125})).WithStyle(nativeui.ViewStyle{ClipToBounds: true}), 100, 50)
	inert := nativeui.ButtonNode("Inert", "", nil)
	vh := newViewHarness(t, nativeui.VStack(0, hidden, clipped, inert), 220, 160)
	elements := vh.host.accElements("view", image.Point{}, false)
	for _, e := range elements {
		if e.Name == "Hidden" || e.Name == "Clipped" {
			t.Fatalf("invisible control exposed as %+v", e)
		}
		if e.Name == "Inert" && (e.Enabled || e.Focusable) {
			t.Fatalf("inert control exposed as %+v", e)
		}
	}
	if !slices.ContainsFunc(elements, func(e accElement) bool { return e.Name == "Inert" }) {
		t.Fatal("inert button lost its accessible name")
	}
}

func TestViewLightAppearanceUsesReadablePalette(t *testing.T) {
	root := nativeui.VStack(8,
		nativeui.TextNode("Light heading", nil).WithID("heading"),
		nativeui.ButtonNode("Continue", "go", nil).WithID("btn"),
		nativeui.SwitchNode("Notifications", false, "toggle", nil).WithID("sw"),
		nativeui.DividerNode("", 1).WithID("div"),
		nativeui.VectorNode("M 2 2 L 18 18", "", 2, 20).WithID("vec"),
	)
	vh := newViewHarness(t, root, 320, 260)
	vh.host.content.theme = &nativeui.ScreenTheme{Appearance: "light"}

	ops := vh.host.paintOps(vh.clock.now(), false)
	if len(ops) == 0 || ops[0].kind != viewOpBox || ops[0].key != "" || ops[0].box.fill.solid != viewBgLight {
		t.Fatalf("expected light pane background as first op, got %+v", ops[0])
	}
	find := func(key string, kind viewOpKind) *viewOp {
		for i := range ops {
			if ops[i].key == key && ops[i].kind == kind {
				return &ops[i]
			}
		}
		return nil
	}
	if heading := find("#heading", viewOpText); heading == nil || heading.text.ink != viewInkLight {
		t.Fatalf("light text op %+v, want dark ink %+v", heading, viewInkLight)
	}
	if btnBox := find("#btn", viewOpBox); btnBox == nil || btnBox.box.fill.solid != viewControlLight || btnBox.box.border.solid != viewControlRimLight {
		t.Fatalf("light button box %+v, want light control fill/rim", btnBox)
	}
	if btnText := find("#btn", viewOpText); btnText == nil || btnText.text.ink != viewInkLight {
		t.Fatalf("light button text %+v, want dark ink", btnText)
	}
	if swTrack := find("#sw", viewOpBox); swTrack == nil || swTrack.box.fill.solid != viewControlRimLight {
		t.Fatalf("light unchecked switch track %+v, want %+v", swTrack, viewControlRimLight)
	}
	if swText := find("#sw", viewOpText); swText == nil || swText.text.ink != viewInkLight {
		t.Fatalf("light switch text %+v, want dark ink", swText)
	}
	if div := find("#div", viewOpBox); div == nil || div.box.fill.solid != viewDividerInkLight {
		t.Fatalf("light divider %+v, want %+v", div, viewDividerInkLight)
	}
	if vec := find("#vec", viewOpVector); vec == nil || vec.vector.color != viewInkLight {
		t.Fatalf("light vector %+v, want %+v", vec, viewInkLight)
	}
}
