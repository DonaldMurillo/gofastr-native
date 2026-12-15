//go:build windows || darwin || linux

package desktop

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewWindow is a GPU window showing root in a view host, with a clock
// the test moves and the actions the view ran.
func viewWindow(t *testing.T, root nativeui.View, slots ...Node) (*gpuWindow, *viewClock, *[]viewCall) {
	t.Helper()
	clock := &viewClock{at: time.Unix(1_700_000_000, 0)}
	var calls []viewCall
	content := viewContent{root: &root, label: "Test view",
		dispatch: func(action string, values map[string]string) { calls = append(calls, viewCall{action, values}) }}
	if len(slots) > 0 {
		content.slots = map[string]int{"slot": 0}
	}
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Title: "Views", Content: VStack(0, PushButton("before", Button{Label: "Before", Press: func() {}}).Height(34),
			viewHostNode("view", content, slots...))}
	})
	if err != nil {
		t.Fatal(err)
	}
	window.scene.viewClock = clock.now
	window.scene.dirty = true
	window.scene.layout(image.Pt(500, 400))
	return window, clock, &calls
}

func viewItemCenter(t *testing.T, w *gpuWindow, key string) image.Point {
	t.Helper()
	item, _ := w.scene.find("view")
	host := item.state.view
	it := host.items[key]
	if it == nil {
		t.Fatalf("no view node %q", key)
	}
	p := host.visualsAt(host.now())[it.index].m.apply(viewPoint{it.frame.W / 2, it.frame.H / 2})
	return item.box.Min.Add(image.Pt(int(p.X), int(p.Y)))
}

func TestGPUViewTakesClicksDragsAndTheWheel(t *testing.T) {
	var rows []nativeui.View
	for i := range 20 {
		rows = append(rows, nativeui.ButtonNode("Row "+string(rune('A'+i)), "row", map[string]string{"id": string(rune('A' + i))}).WithID("row"+string(rune('A'+i))))
	}
	card := sized(nativeui.Box().WithID("card"), 80, 60).WithMotion(nativeui.ViewMotion{Axis: "x", MaxX: 100,
		SnapPoints: []nativeui.MotionSnap{{ID: "left"}, {ID: "right", X: 100}}, OnSnap: &nativeui.ViewAction{Action: "snap"}})
	root := nativeui.VStack(8, nativeui.ButtonNode("Save", "save", nil).WithID("save"), card,
		nativeui.ScrollView("vertical", rows...).WithID("rows").WithStyle(nativeui.ViewStyle{Height: 150}))
	root.Align = "leading"
	w, clock, calls := viewWindow(t, root)
	save := viewItemCenter(t, w, "#save")
	w.button(save, true, true)
	if w.drag != "view" {
		t.Fatalf("the view did not take the press: drag %q", w.drag)
	}
	w.button(save, false, false)
	if len(*calls) != 1 || (*calls)[0].action != "save" || w.drag != "" {
		t.Fatalf("calls %+v", *calls)
	}
	// Dragging the card past halfway snaps it right.
	from := viewItemCenter(t, w, "#card")
	w.button(from, true, true)
	w.button(from.Add(image.Pt(30, 0)), true, false)
	w.button(from.Add(image.Pt(70, 0)), true, false)
	w.button(from.Add(image.Pt(70, 0)), false, false)
	w.viewTick(clock.now())
	if !w.viewAnimating {
		t.Fatal("a settling card does not keep frames coming")
	}
	clock.advance(time.Second)
	w.viewTick(clock.now())
	if len(*calls) != 2 || (*calls)[1].values["snapId"] != "right" || w.viewAnimating {
		t.Fatalf("calls %+v, animating %v", *calls, w.viewAnimating)
	}
	// The wheel over the list scrolls it, not the window.
	item, _ := w.scene.find("view")
	host := item.state.view
	over := viewItemCenter(t, w, "#rowB")
	hit, _ := w.hit(over)
	w.pointerInput(over, false, false, -1)
	if hit.node.key != "view" || host.nodeState("#rows").scrollY != viewWheelPixels {
		t.Fatalf("hit %q, list offset %v", hit.node.key, host.nodeState("#rows").scrollY)
	}
}

func TestGPUViewHoldRepeatsOnFrames(t *testing.T) {
	root := nativeui.ZStack(sized(nativeui.Box().WithID("hold"), 100, 100).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{Action: "hold", DelayMs: 200, RepeatMs: 50}}))
	root.Align = "top-leading"
	w, clock, calls := viewWindow(t, root)
	p := viewItemCenter(t, w, "#hold")
	w.button(p, true, true)
	w.viewTick(clock.now())
	if !w.viewAnimating || len(*calls) != 0 {
		t.Fatalf("pending hold: animating %v, calls %+v", w.viewAnimating, *calls)
	}
	clock.advance(200 * time.Millisecond)
	w.viewTick(clock.now())
	clock.advance(50 * time.Millisecond)
	w.viewTick(clock.now())
	w.button(p, false, false)
	clock.advance(time.Second)
	w.viewTick(clock.now())
	if len(*calls) != 2 || w.viewAnimating {
		t.Fatalf("calls %+v, animating %v", *calls, w.viewAnimating)
	}
}

func TestGPUViewKeyboardAndAccessibility(t *testing.T) {
	root := nativeui.VStack(8,
		nativeui.TextNode("Settings", nil),
		nativeui.ButtonNode("Save", "save", nil).WithID("save"),
		nativeui.SwitchNode("Sync", false, "sync", nil).WithID("sync"),
		nativeui.VectorNode("M 4 4 L 20 20", "#FFFFFF", 2, 24).WithID("mark"),
		nativeui.View{Kind: nativeui.ViewButton, ID: "blocked", Label: "Blocked", Action: "save", Disabled: true},
	)
	root.Children[3].AccessibilityLabel = "Checkmark"
	w, _, calls := viewWindow(t, root)
	w.scene.request("before")
	w.handleKeys(keyEvents{tab: true})
	item, _ := w.scene.find("view")
	host := item.state.view
	if w.scene.focus != "view" || host.focus != "#save" {
		t.Fatalf("Tab into the view: scene %q, view %q", w.scene.focus, host.focus)
	}
	w.handleKeys(keyEvents{tab: true})
	if host.focus != "#sync" {
		t.Fatalf("second Tab: %q", host.focus)
	}
	w.handleKeys(keyEvents{space: true})
	if len(*calls) != 1 || (*calls)[0].values["checked"] != "true" {
		t.Fatalf("Space: %+v", *calls)
	}
	w.handleKeys(keyEvents{tab: true})
	if w.scene.focus != "before" {
		t.Fatalf("Tab out of the view: %q", w.scene.focus)
	}
	w.handleKeys(keyEvents{tab: true, shift: true})
	if w.scene.focus != "view" || host.focus != "#sync" {
		t.Fatalf("Shift+Tab back: %q %q", w.scene.focus, host.focus)
	}
	snap := w.scene.accSnapshot()
	var save, sync, mark, title *accElement
	for i := range snap.Elements {
		e := &snap.Elements[i]
		switch {
		case e.Name == "Save":
			save = e
		case e.Name == "Sync":
			sync = e
		case e.Name == "Checkmark":
			mark = e
		case e.Name == "Settings":
			title = e
		}
	}
	if save == nil || save.Role != accButtonRole || !save.Focusable || !strings.HasPrefix(save.Key, "view"+viewAccSeparator) {
		t.Fatalf("save %+v", save)
	}
	if sync == nil || sync.Role != accToggleRole || !sync.Focused {
		t.Fatalf("sync %+v", sync)
	}
	if mark == nil || mark.Role != accImageRole || title == nil || title.Role != accTextRole {
		t.Fatalf("mark %+v, title %+v", mark, title)
	}
	w.accDefaultActions().Invoke(save.Key)
	if len(*calls) != 2 || (*calls)[1].action != "save" || host.focus != "#save" {
		t.Fatalf("Invoke: %+v, focus %q", *calls, host.focus)
	}
	w.accDefaultActions().SetFocus(sync.Key)
	if host.focus != "#sync" || w.scene.focus != "view" {
		t.Fatalf("SetFocus: %q %q", host.focus, w.scene.focus)
	}
	blockedKey := "view" + viewAccSeparator + "#blocked"
	w.accDefaultActions().SetFocus(blockedKey)
	w.accDefaultActions().Invoke(blockedKey)
	if host.focus != "#sync" || len(*calls) != 2 {
		t.Fatalf("disabled accessibility target took focus or invoked: %q, calls %+v", host.focus, *calls)
	}
}

func TestGPUViewMountsSlotNodesThatTakeInput(t *testing.T) {
	pressed := 0
	root := nativeui.VStack(8, nativeui.TextNode("Above", nil), nativeui.SlotNode("slot").WithID("slot"))
	w, _, _ := viewWindow(t, root, PushButton("slotted", Button{Label: "Inside", Press: func() { pressed++ }}).Height(34))
	button, ok := w.scene.find("slotted")
	if !ok {
		t.Fatal("the slot's node was not placed")
	}
	view, _ := w.scene.find("view")
	slot := view.state.view.items["#slot"]
	if want := view.box.Min.Y + int(slot.frame.Y); button.box.Min.Y != want {
		t.Fatalf("slot node at %v, slot at %d", button.box, want)
	}
	w.click(center(button.controlBox()))
	if pressed != 1 {
		t.Fatal("the slot's button did not take the click")
	}
}

func TestGPUViewSlotInheritsOpacityAndHidesWhenZeroOrFadedOut(t *testing.T) {
	zero := 0.0
	half := 0.5

	// An ancestor with Opacity=0 excludes the mounted slot from scene placement and hit testing.
	pressed := 0
	hiddenRoot := nativeui.VStack(8,
		nativeui.TextNode("Above", nil),
		nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithStyle(nativeui.ViewStyle{Opacity: &zero}),
	)
	wHidden, _, _ := viewWindow(t, hiddenRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { pressed++ }}).Height(34))
	if _, ok := wHidden.scene.find("slotted"); ok {
		t.Fatal("slot under Opacity=0 ancestor was placed in scene")
	}
	viewHidden, _ := wHidden.scene.find("view")
	slotHidden := viewHidden.state.view.items["#slot"]
	hiddenCenter := viewHidden.box.Min.Add(image.Pt(int(slotHidden.frame.X+slotHidden.frame.W/2), int(slotHidden.frame.Y+slotHidden.frame.H/2)))
	wHidden.click(hiddenCenter)
	if pressed != 0 {
		t.Fatal("hidden slot button received a click")
	}

	// Partial ancestor opacity propagates to the mounted slot node.
	partialRoot := nativeui.VStack(8,
		nativeui.TextNode("Above", nil),
		nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithStyle(nativeui.ViewStyle{Opacity: &half}),
	)
	wPartial, _, _ := viewWindow(t, partialRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { pressed++ }}).Height(34))
	button, ok := wPartial.scene.find("slotted")
	if !ok {
		t.Fatal("partially transparent slot was not placed")
	}
	if button.alpha != 0.5 {
		t.Fatalf("mounted slot alpha = %v, want 0.5", button.alpha)
	}

	// A fade-out animation on an ancestor updates the mounted slot's alpha and removes it once finished.
	fadePressed := 0
	fadeRoot := nativeui.VStack(8,
		nativeui.TextNode("Above", nil),
		nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 200}),
	)
	wFade, clock, _ := viewWindow(t, fadeRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { fadePressed++ }}).Height(34))
	btnStart, ok := wFade.scene.find("slotted")
	if !ok {
		t.Fatal("fading slot should be placed at t=0")
	}
	btnCenter := center(btnStart.controlBox())

	clock.advance(100 * time.Millisecond)
	wFade.viewTick(clock.now())
	btnMid, ok := wFade.scene.find("slotted")
	if !ok || btnMid.alpha <= 0 || btnMid.alpha >= 1 {
		t.Fatalf("mid-fade slot should have partial alpha, got ok=%v alpha=%v", ok, btnMid.alpha)
	}

	clock.advance(150 * time.Millisecond)
	wFade.viewTick(clock.now())
	if _, ok := wFade.scene.find("slotted"); ok {
		t.Fatal("slot remained placed after ancestor fade-out finished")
	}
	wFade.click(btnCenter)
	if fadePressed != 0 {
		t.Fatal("faded-out slot button received a click")
	}
}
