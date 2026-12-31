//go:build windows || darwin || linux

package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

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
		return View{Title: "Views", Content: VStack(0, PushButton("before", Button{Label: "Before", Press: func() {}}).Height(34), viewHostNode("view", content, slots...))}
	})
	mustErr(t, err)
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
	mustErrIf(t, it == nil, "no view node %q", key)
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
	mustErrIf(t, w.drag != "view", "the view did not take the press: drag %q", w.drag)
	w.button(save, false, false)
	if len(*calls) != 1 || (*calls)[0].action != "save" || w.drag != "" {
		t.Fatalf("calls %+v", *calls)
	}
	from := viewItemCenter(t, w, "#card")
	w.button(from, true, true)
	w.button(from.Add(image.Pt(30, 0)), true, false)
	w.button(from.Add(image.Pt(70, 0)), true, false)
	w.button(from.Add(image.Pt(70, 0)), false, false)
	w.viewTick(clock.now())
	mustErrIf(t, !w.viewAnimating, "a settling card does not keep frames coming")
	clock.advance(time.Second)
	w.viewTick(clock.now())
	if len(*calls) != 2 || (*calls)[1].values["snapId"] != "right" || w.viewAnimating {
		t.Fatalf("calls %+v, animating %v", *calls, w.viewAnimating)
	}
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
	root := nativeui.VStack(8, nativeui.TextNode("Settings", nil), nativeui.ButtonNode("Save", "save", nil).WithID("save"),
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
	mustErrIf(t, host.focus != "#sync", "second Tab: %q", host.focus)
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
	mustErrIf(t, save == nil || save.Role != accButtonRole || !save.Focusable || !strings.HasPrefix(save.Key, "view"+viewAccSeparator), "save %+v", save)
	mustErrIf(t, sync == nil || sync.Role != accToggleRole || !sync.Focused, "sync %+v", sync)
	mustErrIf(t, mark == nil || mark.Role != accImageRole || title == nil || title.Role != accTextRole, "mark %+v, title %+v", mark, title)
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
	mustErrIf(t, !ok, "the slot's node was not placed")
	view, _ := w.scene.find("view")
	slot := view.state.view.items["#slot"]
	if want := view.box.Min.Y + int(slot.frame.Y); button.box.Min.Y != want {
		t.Fatalf("slot node at %v, slot at %d", button.box, want)
	}
	w.click(center(button.controlBox()))
	mustErrIf(t, pressed != 1, "the slot's button did not take the click")
}

func TestGPUViewSlotInheritsOpacityAndHidesWhenZeroOrFadedOut(t *testing.T) {
	zero := 0.0
	half := 0.5
	pressed := 0
	hiddenRoot := nativeui.VStack(8, nativeui.TextNode("Above", nil), nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithStyle(nativeui.ViewStyle{Opacity: &zero}))
	wHidden, _, _ := viewWindow(t, hiddenRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { pressed++ }}).Height(34))
	if _, ok := wHidden.scene.find("slotted"); ok {
		t.Fatal("slot under Opacity=0 ancestor was placed in scene")
	}
	viewHidden, _ := wHidden.scene.find("view")
	slotHidden := viewHidden.state.view.items["#slot"]
	hiddenCenter := viewHidden.box.Min.Add(image.Pt(int(slotHidden.frame.X+slotHidden.frame.W/2), int(slotHidden.frame.Y+slotHidden.frame.H/2)))
	wHidden.click(hiddenCenter)
	mustErrIf(t, pressed != 0, "hidden slot button received a click")
	partialRoot := nativeui.VStack(8, nativeui.TextNode("Above", nil), nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithStyle(nativeui.ViewStyle{Opacity: &half}))
	wPartial, _, _ := viewWindow(t, partialRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { pressed++ }}).Height(34))
	button, ok := wPartial.scene.find("slotted")
	mustErrIf(t, !ok, "partially transparent slot was not placed")
	mustErrIf(t, button.alpha != 0.5, "mounted slot alpha = %v, want 0.5", button.alpha)
	fadePressed := 0
	fadeRoot := nativeui.VStack(8, nativeui.TextNode("Above", nil),
		nativeui.VStack(0, nativeui.SlotNode("slot").WithID("slot")).WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 200}),
	)
	wFade, clock, _ := viewWindow(t, fadeRoot, PushButton("slotted", Button{Label: "Inside", Press: func() { fadePressed++ }}).Height(34))
	btnStart, ok := wFade.scene.find("slotted")
	mustErrIf(t, !ok, "fading slot should be placed at t=0")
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
	mustErrIf(t, fadePressed != 0, "faded-out slot button received a click")
}

func scrollWindow(t *testing.T) (*gpuWindow, *int) {
	t.Helper()
	pressed := 0
	window, err := newGPUWindow(t.Context(), func() View {
		fields := []Node{}
		for i := range 10 {
			fields = append(fields, TextInput(fmt.Sprintf("field-%d", i), Field{Label: fmt.Sprintf("Field %d", i), Change: func(string) {}}))
		}
		fields = append(fields, PushButton("end", Button{Label: "End", Press: func() { pressed++ }}))
		return View{Title: "Scroll", Content: VStack(8, PushButton("save", Button{Label: "Save", Press: func() {}}), Scroll("form", VStack(8, fields...))).Padding(10)}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(400, 300))
	return window, &pressed
}

func center(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }

func TestScrollHitsTheScrolledControls(t *testing.T) {
	window, pressed := scrollWindow(t)
	end, _ := window.scene.find("end")
	area, _ := window.scene.find("form")
	mustErrIf(t, end.box.Overlaps(end.clip), "the end button starts in view")
	window.click(image.Pt(end.box.Min.X+20, area.box.Max.Y+5))
	mustErrIf(t, *pressed != 0, "a control outside the scroll area took a click")
	field, _ := window.scene.find("field-2")
	hit, _ := window.hit(center(field.box))
	if hit.node.key != "field-2" {
		t.Fatalf("hit %q, want field-2", hit.node.key)
	}
	window.wheel(hit, -1)
	if area.state.offset != wheelPixels {
		t.Fatalf("one wheel step scrolled to %d, want %d", area.state.offset, wheelPixels)
	}
	window.wheel(hit, -1000)
	end, _ = window.scene.find("end")
	if area.state.offset != area.state.extent-area.state.page || !end.box.In(end.clip) {
		t.Fatalf("wheel to the end: offset %d, end button %v in %v", area.state.offset, end.box, end.clip)
	}
	window.click(center(end.controlBox()))
	mustErrIf(t, *pressed != 1, "the scrolled end button did not take the click")
	window.scene.scrollTo("form", 30)
	first, _ := window.scene.find("field-0")
	save, _ := window.scene.find("save")
	point := image.Pt(center(save.controlBox()).X, save.box.Max.Y-2)
	mustErrIf(t, !point.In(first.box), "test setup: field 0 at %v does not lie under %v", first.box, point)
	if hit, _ := window.hit(point); hit.node.key != "save" {
		t.Fatalf("a click on the toolbar hit %q", hit.node.key)
	}
	hit, _ = window.hit(image.Pt(area.split.Min.X+2, area.box.Min.Y+2))
	if hit.node.key != "form" {
		t.Fatalf("over the bar hit %q, want the area", hit.node.key)
	}
	window.wheel(hit, 1000)
	if area.state.offset != 0 {
		t.Fatalf("wheel to the top left offset %d", area.state.offset)
	}
}

func TestScrollBarDragsAndPageKeys(t *testing.T) {
	window, _ := scrollWindow(t)
	area, _ := window.scene.find("form")
	window.button(image.Pt(area.split.Min.X+6, area.split.Max.Y-1), true, true)
	if window.drag != "form" || area.state.offset != area.state.extent-area.state.page {
		t.Fatalf("a press at the bottom of the bar: drag %q, offset %d", window.drag, area.state.offset)
	}
	window.button(image.Pt(area.split.Min.X+6, area.split.Min.Y), true, false)
	if area.state.offset != 0 {
		t.Fatalf("dragging the thumb to the top left offset %d", area.state.offset)
	}
	window.button(image.Pt(area.split.Min.X+6, area.split.Min.Y), false, false)
	mustErrIf(t, window.drag != "", "the drag outlived the release")
	window.scene.request("field-0")
	window.handleKeys(keyEvents{pageDown: true})
	page := area.state.page - 2*textLineHeight
	if area.state.offset != page || window.scene.focus != "field-0" {
		t.Fatalf("Page Down: offset %d, want %d, focus %q", area.state.offset, page, window.scene.focus)
	}
	window.handleKeys(keyEvents{pageUp: true})
	if area.state.offset != 0 {
		t.Fatalf("Page Up: offset %d", area.state.offset)
	}
	window.scene.request("save")
	window.handleKeys(keyEvents{pageDown: true})
	mustErrIf(t, area.state.offset != 0, "Page Down scrolled an area that does not hold the focus")
	for range 12 {
		window.handleKeys(keyEvents{tab: true})
		item, _ := window.scene.find(window.scene.focus)
		if item.scroll == "form" && !item.box.In(item.clip) {
			t.Fatalf("Tab left %q out of view: %v in %v", item.node.key, item.box, item.clip)
		}
	}
}

func TestScrollLeavesTablesTheirOwnPageKeysAndWheel(t *testing.T) {
	selected := 0
	window, err := newGPUWindow(t.Context(), func() View {
		table := VirtualTable("rows", Table{Key: "rows", Count: 100, Selected: selected, Columns: []Column{{Title: "Row"}}, Cell: func(row, _ int) string { return fmt.Sprint(row) },
			Select: func(row int) { selected = row }}).Height(200)
		return View{Content: Scroll("page", VStack(8, table, Text("a").Height(400)))}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(400, 300))
	window.scene.request("rows")
	window.handleKeys(keyEvents{pageDown: true})
	area, _ := window.scene.find("page")
	if area.state.offset != 0 || selected == 0 {
		t.Fatalf("Page Down in a table: area offset %d, selected row %d", area.state.offset, selected)
	}
	table, _ := window.scene.find("rows")
	window.wheel(table, -1)
	if area.state.offset != 0 || table.state.viewport.top == 0 {
		t.Fatalf("the wheel over a table moved the area to %d and the rows to %d", area.state.offset, table.state.viewport.top)
	}
}

func TestTypingBringsAScrolledFieldBack(t *testing.T) {
	window, _ := scrollWindow(t)
	window.scene.focus = "field-0"
	window.scene.scrollTo("form", 1000)
	if field, _ := window.scene.find("field-0"); field.box.Overlaps(field.clip) {
		t.Fatal("test setup: field 0 is still in view")
	}
	window.commitInput("field-0", "x", false, "", "")
	window.scene.layout(window.scene.size)
	field, _ := window.scene.find("field-0")
	mustErrIf(t, !field.box.In(field.clip), "typed into field 0 at %v, outside the area %v", field.box, field.clip)
}

func TestScrollKeepsItsPlaceWhileAFieldInItTakesInput(t *testing.T) {
	window, _ := scrollWindow(t)
	area, _ := window.scene.find("form")
	field := func() placedNode {
		item, _ := window.scene.find("field-0")
		return item
	}
	window.scene.request("field-0")
	window.resumeInput(field())
	if window.text.key != "field-0" {
		t.Fatalf("test setup: no input session, key %q", window.text.key)
	}
	steps := []struct {
		name   string
		scroll func()
	}{
		{"the wheel", func() {
			hit, _ := window.hit(center(area.box))
			window.wheel(hit, -1)
		}},
		{"Page Down", func() { window.handleKeys(keyEvents{pageDown: true}) }},
		{"the scroll bar", func() {
			window.button(image.Pt(area.split.Min.X+6, area.split.Max.Y-1), true, true)
			window.button(image.Pt(area.split.Min.X+6, area.split.Max.Y-1), false, false)
		}},
	}
	for _, step := range steps {
		before := area.state.offset
		step.scroll()
		moved := area.state.offset
		if moved <= before {
			t.Fatalf("%s did not scroll: offset %d, was %d", step.name, moved, before)
		}
		window.resumeInput(field())
		window.scene.layout(window.scene.size)
		if area.state.offset != moved || window.text.key != "field-0" || window.scene.focus != "field-0" {
			t.Fatalf("after %s: offset %d, want %d; session %q, focus %q", step.name, area.state.offset, moved, window.text.key, window.scene.focus)
		}
	}
	window.commitInput("field-0", "x", false, "", "")
	window.scene.layout(window.scene.size)
	if f := field(); !f.box.In(f.clip) {
		t.Fatalf("typed into field 0 at %v, outside the area %v", f.box, f.clip)
	}
}

func TestSurfaceGetsPressDragAndRelease(t *testing.T) {
	var events []PointerEvent
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(0, Text("Header"), Draw("wave", Surface{Pointer: func(e PointerEvent) { events = append(events, e) }}).Height(100),
			Draw("still", Surface{Paint: func(Canvas) {}}),
		)}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(400, 300))
	wave, _ := window.scene.find("wave")
	at := wave.box.Min.Add(image.Pt(30, 40))
	window.button(at, true, true)
	window.button(at, true, false)
	window.button(at.Add(image.Pt(10, 0)), true, false)
	window.button(image.Pt(500, 500), false, false)
	want := []PointerEvent{
		{PointerDown, image.Pt(30, 40), wave.box.Size()},
		{PointerDrag, image.Pt(40, 40), wave.box.Size()},
		{PointerUp, image.Pt(500, 500).Sub(wave.box.Min), wave.box.Size()},
	}
	mustErrIf(t, len(events) != len(want), "events %+v", events)
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
	still, _ := window.scene.find("still")
	window.button(still.box.Min.Add(image.Pt(5, 5)), true, true)
	mustErrIf(t, window.drag != "", "a surface without Pointer captured the drag")
}

func TestSliderClickDragAndKeys(t *testing.T) {
	value, disabled := 0.3, false
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(0, Slider("gain", Range{Label: "Gain", Value: value, Max: 1, Step: 0.1, Disabled: disabled, Change: func(v float64) { value = v }})).Padding(10)}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(400, 200))
	item, _ := window.scene.find("gain")
	track := window.sliderTrack(item)
	mustErrIf(t, track.Min.X <= item.box.Min.X+10, "track %v does not leave room for the label", track)
	middle := image.Pt(track.Min.X+track.Dx()/2, track.Min.Y+track.Dy()/2)
	window.button(middle, true, true)
	if value != 0.5 || window.scene.focus != "gain" || window.drag != "gain" {
		t.Fatalf("click: value %v focus %q drag %q", value, window.scene.focus, window.drag)
	}
	window.button(image.Pt(track.Max.X+300, middle.Y), true, false)
	mustErrIf(t, value != 1, "drag past the end: %v", value)
	window.button(middle, false, false)
	item, _ = window.scene.find("gain")
	window.handleKeys(keyEvents{left: true})
	mustErrIf(t, value < 0.899 || value > 0.901, "left arrow: %v", value)
	window.handleKeys(keyEvents{home: true})
	mustErrIf(t, value != 0, "home: %v", value)
	snap := window.scene.accSnapshot()
	found := false
	for _, e := range snap.Elements {
		if e.Key == "gain" {
			found = e.Role == accSliderRole && e.Name == "Gain" && e.Value == "0" && e.Focused
		}
	}
	mustErrIf(t, !found, "slider missing from the accessibility snapshot")
	disabled = true
	window.refresh()
	window.button(middle, true, true)
	mustErrIf(t, value != 0, "a disabled slider changed")
}

func TestSliderKeysWithoutAStep(t *testing.T) {
	for _, step := range []float64{0, math.Inf(1), math.NaN()} {
		value := 0.5
		window, err := newGPUWindow(t.Context(), func() View {
			return View{Content: Slider("s", Range{Value: value, Max: 2, Step: step, Change: func(v float64) { value = v }})}
		})
		mustErr(t, err)
		window.scene.layout(image.Pt(400, 200))
		window.scene.focus = "s"
		for _, press := range []struct {
			keys keyEvents
			want float64
		}{
			{keyEvents{right: true}, 0.6},
			{keyEvents{up: true}, 0.7},
			{keyEvents{down: true}, 0.6},
			{keyEvents{left: true}, 0.5},
			{keyEvents{end: true}, 2},
			{keyEvents{home: true}, 0},
		} {
			window.handleKeys(press.keys)
			mustErrIf(t, math.Abs(value-press.want) > 1e-9, "Step %v, %+v: value %v, want %v", step, press.keys, value, press.want)
		}
	}
}

func TestSliderDisabledWhileFocusedIgnoresKeys(t *testing.T) {
	value, disabled := 0.5, false
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: Slider("s", Range{Value: value, Max: 1, Disabled: disabled, Change: func(v float64) { value = v }})}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(400, 200))
	window.scene.focus = "s"
	disabled = true
	window.refresh()
	window.scene.focus = "s"
	for _, keys := range []keyEvents{{home: true}, {end: true}, {left: true}, {right: true}} {
		window.handleKeys(keys)
	}
	mustErrIf(t, value != 0.5, "a disabled slider changed to %v", value)
}

func skipAfterWindowCheck(t *testing.T) {
	t.Helper()
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		t.Skip("Ebitengine's game has already ended in this process")
	}
}

func TestFirstFrameTakesTheViewsFrameMode(t *testing.T) {
	skipAfterWindowCheck(t)
	window, err := newGPUWindow(t.Context(), func() View { return View{Animate: true, Content: Text("x")} })
	mustErr(t, err)
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)
	window.Draw(ebiten.NewImage(400, 300))
	mustErrIf(t, ebiten.FPSMode() != ebiten.FPSModeVsyncOn, "a view that starts animating does not animate")
	window.current.Animate = false
	window.Draw(ebiten.NewImage(400, 300))
	mustErrIf(t, ebiten.FPSMode() != ebiten.FPSModeVsyncOn, "later frames changed the frame mode")
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)
}

func TestAnimateSwitchesFrameMode(t *testing.T) {
	skipAfterWindowCheck(t)
	animate := false
	window, err := newGPUWindow(t.Context(), func() View { return View{Animate: animate, Content: Text("x")} })
	mustErr(t, err)
	window.firstFrame = false
	animate = true
	window.refresh()
	mustErrIf(t, ebiten.FPSMode() != ebiten.FPSModeVsyncOn, "Animate did not draw every frame")
	animate = false
	window.refresh()
	mustErrIf(t, ebiten.FPSMode() != ebiten.FPSModeVsyncOffMinimum, "stopping Animate did not return to on-demand drawing")
}

const previewText = "# Schedule\n<em>plain text</em>"

var previewInk = color.RGBA{37, 184, 116, 255}

func previewImageElement(t *testing.T) accElement {
	t.Helper()
	pane := nativeframe.PaneView{Media: []nativeframe.MediaView{{Images: []nativeframe.MediaImageView{{
		Key: "screen/image/park", Picture: nativeui.Image{ID: "park", Alt: "A green park"},
	}}}}}
	window := &screens{}
	snap := accScene(t, View{Content: VStack(8, window.mediaNodes(pane)...)}, image.Pt(600, 400))
	return accFind(t, snap, "pane0-media/screen/image/park", -1)
}

func TestPreviewImageAccessibility(t *testing.T) {
	if image := previewImageElement(t); image.Role != accImageRole || image.Name != "A green park" || image.Focusable {
		t.Fatalf("unlinked preview accessibility: %+v", image)
	}
}

func previewFixture(compiled bool, pdfData []byte) (nativeframe.App, error) {
	photo := image.NewRGBA(image.Rect(0, 0, 380, 150))
	draw.Draw(photo, photo.Bounds(), image.NewUniform(previewInk), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, photo); err != nil {
		return nativeframe.App{}, err
	}
	picture, err := nativeui.NewImage("park", "A green park", encoded.Bytes(), 380)
	if err != nil {
		return nativeframe.App{}, err
	}
	file := nativeui.Attachment{ID: "agenda", Name: "agenda.md", MediaType: "text/markdown", Size: len(previewText), Destination: "/agenda"}
	pdf := nativeui.Attachment{ID: "map", Name: "map.pdf", MediaType: "application/pdf", Size: 42, Destination: "/map"}
	if len(pdfData) != 0 {
		pdf.Size = len(pdfData)
	}
	removed := false
	decorate := func(screen nativeui.Screen, content nativeui.Media) (nativeui.Screen, error) {
		if compiled {
			block, err := media.Block("files", content)
			screen.Components = []extension.Component{block}
			return screen, err
		}
		screen.Images, screen.Attachments, screen.FilePreview = content.Images, content.Attachments, content.Preview
		return screen, nil
	}
	var definitions []extension.Definition
	if compiled {
		definitions = []extension.Definition{media.Definition()}
	}
	app, err := nativeui.NewWithExtensions("/", definitions,
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			list := &nativeui.List{}
			for i := range 30 {
				list.Rows = append(list.Rows, nativeui.Row{ID: fmt.Sprint(i), Title: fmt.Sprintf("Note %d", i), Destination: fmt.Sprintf("/note/%d", i)})
			}
			return nativeui.Screen{Title: "Notes", List: list}, nil
		}}, nativeui.Route{Path: "/note/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			thumbnail := picture
			thumbnail.Destination = "/photo"
			content := nativeui.Media{Images: []nativeui.Image{thumbnail}, Attachments: []nativeui.Attachment{pdf}}
			if !removed {
				content.Attachments = append([]nativeui.Attachment{file}, content.Attachments...)
			}
			return decorate(nativeui.Screen{Title: "Note", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Label: "Note", Kind: "multiline", Value: "Saved body"},
			}, Draft: &nativeui.Draft{Key: "note", Title: "Keep draft?", Message: "Keep your changes?", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"}}}, content)
		}}, nativeui.Route{Path: "/agenda", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return decorate(nativeui.Screen{Title: "Attachment", Actions: []nativeui.Action{{ID: "remove", Label: "Remove", Primary: true}}},
				nativeui.Media{Preview: &nativeui.FilePreview{File: file, Caption: "Meeting agenda", PreviewTitle: "Markdown source", Text: previewText}})
		}, Actions: map[string]nativeui.Handle{"remove": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			removed = true
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
		}}}, nativeui.Route{Path: "/map", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			preview := &nativeui.FilePreview{File: pdf}
			if len(pdfData) != 0 {
				preview.PDF = &files.Document{Name: pdf.Name, MediaType: pdf.MediaType, Data: pdfData}
			}
			return decorate(nativeui.Screen{Title: "Attachment"}, nativeui.Media{Preview: preview})
		}}, nativeui.Route{Path: "/photo", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			file := nativeui.Attachment{ID: picture.ID, Name: "park.jpg", MediaType: "image/jpeg", Size: len(picture.Data), Destination: "/photo"}
			return decorate(nativeui.Screen{Title: "Attachment"}, nativeui.Media{Preview: &nativeui.FilePreview{File: file}, Images: []nativeui.Image{picture}})
		}})
	if err != nil {
		return nativeframe.App{}, err
	}
	var runtime *nativeui.Runtime
	return nativeframe.App{Name: "Attachment fixture", ID: "dev.example.attachment", Root: app.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err == nil {
				runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
			}
			return err
		},
		Command: func(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) },
	}, nil
}

func TestScreensAttachmentCardsKeepTheEditor(t *testing.T) {
	for _, compiled := range []bool{false, true} {
		group := "screen"
		if compiled {
			group = "component/files"
		}
		t.Run(group, func(t *testing.T) {
			app, err := previewFixture(compiled, nil)
			mustErr(t, err)
			w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
			t.Cleanup(func() { _ = w.controller.Shutdown() })
			window, err := newGPUWindow(t.Context(), w.view)
			mustErr(t, err)
			window.scene.layout(image.Pt(1100, 680))
			w.controller.OpenRow(0, 12)
			w.controller.Edit(1, "body", "My unsaved edit")
			window.refresh()
			before, _ := w.controller.State(1)
			list, _ := window.scene.find("pane0-rows")
			body, _ := window.scene.find("pane1-field-body")
			key := "pane1-media/" + group + "/file/agenda"
			card, ok := window.scene.find(key)
			if !ok || !card.focusable() || card.controlBox() != card.box {
				t.Fatalf("attachment card is missing or not fully interactive: %v", card.box)
			}
			a := accFind(t, window.scene.accSnapshot(), key, -1)
			mustErrIf(t, a.Role != accButtonRole || !a.Focusable || a.Name != "agenda.md, Markdown · 30 B", "attachment semantics: %+v", a)
			window.scene.request(key)
			window.handleKeys(keyEvents{enter: true})
			text, ok := window.scene.find("pane2-media/" + group + "/text")
			if !ok {
				t.Fatalf("Enter did not open the text preview: %v", w.controller.Frame(true))
			}
			if field := text.node.value.(Field); !field.ReadOnly || field.Value != previewText || field.Label != "Markdown source" {
				t.Fatalf("text preview: %+v", field)
			}
			window.handleKeys(keyEvents{escape: true})
			after, _ := w.controller.State(1)
			if window.scene.focus != key || after.Instance != before.Instance || after.Values["body"] != "My unsaved edit" {
				t.Fatalf("return lost focus or editor: %s %+v", window.scene.focus, after)
			}
			if now, _ := window.scene.find("pane0-rows"); now.state != list.state || now.node.value.(Table).Selected != 12 {
				t.Fatal("return rebuilt the list viewport or changed its selection")
			}
			window.accDefaultActions().Invoke("pane1-media/" + group + "/file/map")
			fallback := false
			for _, el := range window.scene.accSnapshot().Elements {
				fallback = fallback || el.Name == "No preview is available for this file."
			}
			mustErrIf(t, !fallback, "unsupported PDF has no message")
			window.handleKeys(keyEvents{escape: true})
			window.accDefaultActions().Invoke(key)
			window.accDefaultActions().Invoke("sheet-confirm")
			after, _ = w.controller.State(1)
			if _, ok := window.scene.find(key); ok || after.Instance != before.Instance || after.Values["body"] != "My unsaved edit" {
				t.Fatalf("remove left stale media or replaced the editor: %+v", after)
			}
			if now, _ := window.scene.find("pane1-field-body"); now.state != body.state {
				t.Fatal("media refresh replaced the field's control state")
			}
		})
	}
}

func openRichTextGallery(t *testing.T) (*screens, *gpuWindow) {
	t.Helper()
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityRichText] = nativeui.SupportAvailable
	screens.controller = nativeframe.NewController(renderer, app, screens, inline)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	return screens, w
}

func TestGPUScreensRichTextWrapsAndUpdates(t *testing.T) {
	screens, w := openRichTextGallery(t)
	w.scene.layout(image.Pt(700, 600))
	pane := screens.controller.Frame(false).Panes[0]
	mustErrIf(t, pane.RichText == nil || pane.Route != "/gallery/rich-text", "the rich text pane did not open: %+v", pane)
	key := "pane0-rich-text:" + pane.Key
	item, found := w.scene.find(key)
	mustErrIf(t, !found || item.editable() || !w.scene.request(key), "read-only area with key %q is missing or cannot take focus", key)
	if item.box.Dy() < w.scene.size.Y/2 {
		t.Fatalf("rich text is %d pixels tall in a %d pixel window; it should fill the pane", item.box.Dy(), w.scene.size.Y)
	}
	// Bold runs measure in the heading face and the rest in the body face.
	const bold = "Saturday"
	boldWidth, bodyWidth := text.Advance(bold, w.theme.heading), text.Advance(bold, w.theme.body)
	mustErrIf(t, int(boldWidth) == int(bodyWidth), "the bold and body faces measure the same, so the checks below prove nothing")
	if got := w.fieldAdvance(item, 0, len(bold)); got != boldWidth {
		t.Fatalf("bold words measure %v, want %v in the bold face", got, boldWidth)
	}
	b := item.state.edit
	w.wrapText(item)
	lo, hi := b.lineBounds(1)
	if got, want := w.fieldAdvance(item, lo, hi), text.Advance(b.value[lo:hi], w.theme.body); want == 0 || got != want {
		t.Fatalf("regular text after the bold run measures %v, want %v", got, want)
	}
	b.move(len(bold), false)
	if got, want := w.caret(item).X, item.textClip().Min.X+int(boldWidth)-b.scrollX; got != want {
		t.Fatalf("caret after bold text at x=%d, want %d", got, want)
	}
	wide := w.wrappedLines(item)
	w.scene.layout(image.Pt(220, 600))
	item, _ = w.scene.find(key)
	if narrow := w.wrappedLines(item); narrow <= wide || wide < 3 {
		t.Fatalf("visual lines at narrow and wide widths: %d and %d", narrow, wide)
	}
	item.state.edit.move(0, false)
	item.state.edit.move(3, true)
	snap := w.scene.accSnapshot()
	at := snap.accFindByKey(key, -1)
	mustErrIf(t, at < 0, "the rich text has no accessible element")
	if el := snap.Elements[at]; !el.ReadOnly || !el.Focused || el.Name != pane.Heading || el.Value != pane.RichText.PlainText() || el.Caret != 3 || el.Anchor != 0 {
		t.Fatalf("initial accessible text: %+v", el)
	}
	state := item.state
	screens.controller.Action(0, "update")
	w.refresh()
	next := screens.controller.Frame(false).Panes[0]
	mustErrIf(t, next.Key != pane.Key || next.RichText == nil || !strings.Contains(next.RichText.PlainText(), "Noon to 6 p.m."),
		"refresh changed the pane key or lost the text: %q, %+v", pane.Key, next)
	item, found = w.scene.find(key)
	snap = w.scene.accSnapshot()
	at = snap.accFindByKey(key, -1)
	mustErrIf(t, w.err != nil || !found || item.state != state || w.scene.focus != key || at < 0, "refresh replaced the focused area: %v", w.err)
	if el := snap.Elements[at]; !el.Focused || !el.ReadOnly || el.Caret != 3 || el.Anchor != 0 || el.Value != next.RichText.PlainText() {
		t.Fatalf("refresh did not update the focused accessible element: %+v", el)
	}
	restyle := func(bold func(i int) bool) placedNode {
		t.Helper()
		frame := screens.controller.Frame(false)
		frame.Panes[0].RichText = slices.Clone(frame.Panes[0].RichText)
		for i := range frame.Panes[0].RichText {
			frame.Panes[0].RichText[i].Bold = bold(i)
		}
		mustErr(t, w.scene.set(screens.frameNode(frame)))
		w.scene.layout(w.scene.size)
		item, _ := w.scene.find(key)
		w.wrapText(item)
		mustErrIf(t, item.state != state || w.scene.focus != key, "a style-only update replaced the focused area")
		return item
	}
	plain := restyle(func(int) bool { return false })
	mustErrIf(t, len(plain.state.edit.wrapBold) != 0 || w.fieldAdvance(plain, 0, len(bold)) != bodyWidth, "removing bold did not remeasure in the body face")
	plainLines := slices.Clone(plain.state.edit.lines)
	heavy := restyle(func(int) bool { return true })
	hb := heavy.state.edit
	mustErrIf(t, slices.Equal(hb.lines, plainLines), "all-bold text kept the regular line breaks %v", plainLines)
	width := float64(heavy.textClip().Dx() - 2)
	for line := range hb.lines {
		lo, hi := hb.lineBounds(line)
		if got := w.fieldAdvance(heavy, lo, hi); got > width {
			t.Fatalf("line %d %q is %v wide in a %v pixel area", line, hb.value[lo:hi], got, width)
		}
	}
}

func viewportScreensApp(t *testing.T) (nativeframe.App, func() []nativeui.Viewport) {
	t.Helper()
	var mu sync.Mutex
	var seen []nativeui.Viewport
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			seen = append(seen, request.Viewport)
			mu.Unlock()
			layout := "One column"
			if request.Viewport.IsExpanded() {
				layout = "Two columns"
			}
			root := nativeui.VStack(8, nativeui.TextNode(layout, nil).WithID("layout"))
			return nativeui.Screen{Title: "Viewport", View: &root}, nil
		}},
	)
	mustErr(t, err)
	var runtime *nativeui.Runtime
	appDef := nativeframe.App{
		Name: "Viewport",
		ID:   "dev.example.viewport",
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop:    func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) },
	}
	return appDef, func() []nativeui.Viewport {
		mu.Lock()
		defer mu.Unlock()
		return append([]nativeui.Viewport(nil), seen...)
	}
}

func TestScreensReportViewportAndRelayOnResize(t *testing.T) {
	mustErrIf(t, screensRenderer.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable, "the GPU window does not advertise viewport/v1")
	app, seen := viewportScreensApp(t)
	h := &screensHarness{t: t}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
	h.w.viewportChanged(700, 760, 2, nativeui.TitlebarInsets{})
	h.refresh()
	first := seen()
	mustErrIf(t, len(first) == 0 || first[0].Width != 700 || first[0].Height != 760 || first[0].Scale != 2 ||
		first[0].DeviceClass != nativeui.DeviceClassDesktop || first[0].SizeClass != nativeui.SizeClassMedium,
		"first render viewport = %+v", first)
	item := findViewItem(t, &h.s)
	host := item.state.view
	mustErrIf(t, host == nil || host.items["#layout"].view.Text != "One column", "the narrow layout was not drawn")
	before, _ := h.w.controller.State(0)
	h.view.viewport(1000, 760, 2, nativeui.TitlebarInsets{})
	h.view.viewport(1200, 800, 2, nativeui.TitlebarInsets{Height: 28, Leading: 78})
	mustErrIf(t, len(h.timers) == 0, "a resize scheduled no report")
	timers := h.timers
	h.timers = nil
	for _, run := range timers {
		run()
	}
	h.refresh()
	all := seen()
	if last := all[len(all)-1]; last.Width != 1200 || last.Height != 800 || last.Orientation != nativeui.OrientationLandscape || last.Titlebar != (nativeui.TitlebarInsets{Height: 28, Leading: 78}) {
		t.Fatalf("resize viewport = %+v", last)
	}
	item = findViewItem(t, &h.s)
	if item.state.view != host || host.items["#layout"].view.Text != "Two columns" {
		t.Fatalf("the wide layout was not patched into the same view: same host %v", item.state.view == host)
	}
	after1, _ := h.w.controller.State(0)
	mustErrIf(t, after1.Instance != before.Instance, "the resize opened the screen again instead of patching it")
	if renders := len(all) - len(first); renders != 1 {
		t.Fatalf("a settled resize rendered %d times", renders)
	}
}

func TestGPUWindowReportsViewportOnlyOnChange(t *testing.T) {
	var reports []image.Point
	var scales []float64
	t.Setenv("NO_AT_BRIDGE", "1")
	w, err := newGPUWindow(t.Context(), func() View {
		return View{viewport: func(width, height int, scale float64, _ nativeui.TitlebarInsets) {
			reports = append(reports, image.Pt(width, height))
			scales = append(scales, scale)
		}}
	})
	mustErr(t, err)
	w.windowVisible = func() bool { return false }
	update := func() {
		t.Helper()
		mustErr(t, w.Update())
	}
	w.deviceScale = 1.5
	w.layoutSize = image.Pt(800, 600)
	update()
	update()
	w.layoutSize = image.Pt(800, 640)
	update()
	w.deviceScale = 2
	update()
	w.layoutSize = image.Point{}
	update()
	mustErrIf(t, len(reports) != 3 || reports[1] != image.Pt(800, 640) || scales[2] != 2, "reports = %v, scales = %v", reports, scales)
}

func TestGPUViewControlsTakeKeysAndReachAssistiveTechnology(t *testing.T) {
	k := useTestKeyboard(t)
	field := nativeui.TextInputNode("Name", "", "Your name", "save", nil).WithID("name")
	slider := nativeui.SliderNode("Volume", 2, 0, 10, 1, "vol", nil).WithID("vol")
	picker := nativeui.PickerNode("Size", []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "l", Label: "Large"}}, "s", "menu", "size", nil).WithID("size")
	pin := nativeui.TextInputNode("PIN", "1234", "", "", nil).WithID("pin")
	pin.Secure = true
	root := nativeui.VStack(8, field, slider, picker, pin)
	w, _, calls := viewWindow(t, root)
	w.scene.request("before")
	w.handleKeys(keyEvents{tab: true})
	item, _ := w.scene.find("view")
	host := item.state.view
	mustErrIf(t, host.focus != "#name", "Tab into the view: %q", host.focus)
	k.chars = []rune("Ada")
	mustErrIf(t, !w.viewTextKeys(0), "typing into the focused field was not taken")
	k.chars, k.key, k.pressed = nil, ebiten.KeyEnter, true
	w.viewTextKeys(0)
	if len(*calls) != 1 || (*calls)[0].action != "save" || (*calls)[0].values["value"] != "Ada" {
		t.Fatalf("Return: %+v", *calls)
	}
	k.pressed = false
	mustErrIf(t, w.viewTextKeys(0), "a frame with no keys was taken, so Tab could not leave the field")
	w.handleKeys(keyEvents{tab: true})
	mustErrIf(t, host.focus != "#vol", "Tab to the slider: %q", host.focus)
	w.handleKeys(keyEvents{right: true})
	if len(*calls) != 2 || (*calls)[1].values["value"] != "3" || host.focus != "#vol" {
		t.Fatalf("Right on the slider: %+v, focus %q", *calls, host.focus)
	}
	snap := w.scene.accSnapshot()
	find := func(name string) *accElement {
		for i := range snap.Elements {
			if snap.Elements[i].Name == name {
				return &snap.Elements[i]
			}
		}
		t.Fatalf("no element %q", name)
		return nil
	}
	if e := find("Name"); e.Role != accInputRole || e.Value != "Ada" || !e.Focusable {
		t.Errorf("field %+v", e)
	}
	if e := find("Volume"); e.Role != accSliderRole || e.Max != 10 || e.RangeValue != 3 || !e.Focused {
		t.Errorf("slider %+v", e)
	}
	if e := find("Size"); e.Role != accComboRole || e.Value != "Small" {
		t.Errorf("picker %+v", e)
	}
	if e := find("PIN"); !e.Password || e.Value != "" {
		t.Errorf("secure field %+v", e)
	}
	w.accDefaultActions().SetRange(find("Volume").Key, 7)
	if len(*calls) != 3 || (*calls)[2].values["value"] != "7" {
		t.Fatalf("SetRange: %+v", *calls)
	}
	w.accDefaultActions().SetText(find("Name").Key, "Grace")
	if _, e := host.focusedEdit(); e == nil || e.value != "Grace" {
		t.Fatalf("SetText left %+v", e)
	}
	w.accDefaultActions().Invoke(find("Size").Key)
	mustErrIf(t, host.menu != "#size", "Invoke opens a menu picker")
	w.handleKeys(keyEvents{down: true})
	w.handleKeys(keyEvents{enter: true})
	if len(*calls) != 4 || (*calls)[3].action != "size" || (*calls)[3].values["value"] != "l" {
		t.Fatalf("menu keys: %+v", *calls)
	}
}

func TestGPUViewOverlayTakesFocusAndEscape(t *testing.T) {
	root := nativeui.VStack(8, nativeui.ButtonNode("Open", "open", nil).WithID("open"),
		nativeui.OverlayNode(true, "center", "close", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("dlg"),
	)
	w, clock, calls := viewWindow(t, root)
	w.scene.request("before")
	w.viewTick(clock.now())
	item, _ := w.scene.find("view")
	if w.scene.focus != "view" || item.state.view.focus != "#done" {
		t.Fatalf("an open overlay takes the window's focus: %q %q", w.scene.focus, item.state.view.focus)
	}
	w.handleKeys(keyEvents{escape: true})
	if len(*calls) != 1 || (*calls)[0].action != "close" {
		t.Fatalf("Escape: %+v", *calls)
	}
}

type gpuTestGame struct {
	*gpuWindow
	beforeDraw func()
	afterDraw  func(*ebiten.Image)
}

func (g *gpuTestGame) Draw(screen *ebiten.Image) {
	if g.beforeDraw != nil {
		g.beforeDraw()
	}
	g.gpuWindow.Draw(screen)
	g.afterDraw(screen)
}

func TestFractionalDPIPaintsAndHitsSamePixels(t *testing.T) {
	for _, scale := range []dpiScale{1, 1.25, 1.5, 2} {
		for x := 0; x < 10; x++ {
			box := image.Rect(x, 1, x+1, 2)
			pixels := scale.rect(box)
			for px := pixels.Min.X; px < pixels.Max.X; px++ {
				if got := scale.logicalPoint(float64(px), float64(pixels.Min.Y)); got != box.Min {
					t.Fatalf("scale %v: physical column %d maps to %v, want %v", scale, px, got, box.Min)
				}
			}
		}
	}
}

func TestGPUCompositionRoutesInputByNode(t *testing.T) {
	first, second, presses := 0, 0, 0
	enabled := false
	view := func() View {
		return View{Title: "Route input", Content: VStack(8, HStack(8,
			SelectBox("first", Choice{Options: []string{"All", "Error"}, Selected: first, Change: func(value int) { first = value }}),
			SelectBox("second", Choice{Options: []string{"Both", "Active"}, Selected: second, Change: func(value int) { second = value }}),
		).Height(34),
			PushButton("save", Button{Label: "Save", Press: func() { presses++ }}).Width(100),
			Switch("setting", Toggle{Label: "Enable", Checked: enabled, Change: func(value bool) { enabled = value }}),
		).Padding(10)}
	}
	window, err := newGPUWindow(t.Context(), view)
	mustErr(t, err)
	window.scene.layout(image.Pt(720, 400))
	clickCenter := func(box image.Rectangle) { window.click(box.Min.Add(box.Size().Div(2))) }
	choice, _ := window.scene.find("second")
	clickCenter(choice.controlBox())
	mustErrIf(t, window.openChoice != "second" || window.scene.focus != "second", "the second select box did not receive focus")
	clickCenter(choice.optionBox(1))
	mustErrIf(t, first != 0 || second != 1 || window.openChoice != "" || presses != 0, "the choice was routed to the wrong control or leaked to the button")
	button, _ := window.scene.find("save")
	clickCenter(button.controlBox())
	mustErrIf(t, presses != 1 || window.scene.focus != "save", "the button did not receive the click")
	toggle, _ := window.scene.find("setting")
	clickCenter(toggle.controlBox())
	mustErrIf(t, !enabled || window.scene.focus != "setting", "the switch did not receive the click")
}

func TestGPUWindowSyncWindowVisibilityRoutesToView(t *testing.T) {
	var events []bool
	w := &gpuWindow{current: View{
		visibility: func(visible bool) bool {
			events = append(events, visible)
			return !visible
		},
	}}
	w.syncWindowVisibility(true)
	if w.dirty.Load() || len(events) != 1 || !events[0] {
		t.Fatalf("initial visible sync: dirty=%t events=%v", w.dirty.Load(), events)
	}
	w.syncWindowVisibility(true)
	mustErrIf(t, len(events) != 1, "duplicate visible sync fired callback: events=%v", events)
	w.syncWindowVisibility(false)
	if !w.dirty.Load() || len(events) != 2 || events[1] {
		t.Fatalf("hide sync did not mark dirty: dirty=%t events=%v", w.dirty.Load(), events)
	}
	w.dirty.Store(false)
	w.syncWindowVisibility(false)
	if w.dirty.Load() || len(events) != 2 {
		t.Fatalf("duplicate hide sync fired callback: dirty=%t events=%v", w.dirty.Load(), events)
	}
	w.syncWindowVisibility(true)
	mustErrIf(t, len(events) != 3 || !events[2], "restore sync did not fire callback: events=%v", events)
}

func TestGPUWindowFullBleedTitlebarInsetsAndDrag(t *testing.T) {
	t.Setenv("NO_AT_BRIDGE", "1")
	var gotTitlebar nativeui.TitlebarInsets
	var tapped, drags, zooms int
	topBar := nativeui.HStack(0,
		nativeui.Box().Width(78),
		nativeui.Button("Workspace", "pick").WithID("ws").Width(120).Height(28),
		nativeui.Spacer(1),
	).Height(28)
	body := nativeui.Box(nativeui.Text("Body").WithID("body-text")).WithID("safe-body").SafeArea()
	leaf := nativeui.Text("Leaf").WithID("safe-leaf").SafeArea()
	root := nativeui.VStack(0, topBar, body, leaf)
	w, err := newGPUWindow(t.Context(), func() View {
		return View{
			FullBleed: true,
			Content: viewHostNode("main-view", viewContent{
				root:  &root,
				theme: &nativeui.ScreenTheme{FullBleed: true},
				dispatch: func(action string, _ map[string]string) {
					if action == "pick" {
						tapped++
					}
				},
			}),
			viewport: func(_, _ int, _ float64, tb nativeui.TitlebarInsets) { gotTitlebar = tb },
		}
	})
	mustErr(t, err)
	w.windowVisible = func() bool { return false }
	w.applyTitlebar = func(fullBleed bool) nativeui.TitlebarInsets {
		if fullBleed {
			return nativeui.TitlebarInsets{Height: 28, Leading: 78}
		}
		return nativeui.TitlebarInsets{}
	}
	w.dragWindow = func() { drags++ }
	w.zoomWindow = func() { zooms++ }
	w.layoutSize = image.Pt(800, 600)
	w.deviceScale = 2
	mustErr(t, w.Update())
	mustErrIf(t, gotTitlebar != (nativeui.TitlebarInsets{Height: 28, Leading: 78}), "reported titlebar = %+v", gotTitlebar)
	item, ok := w.scene.find("main-view")
	mustErrIf(t, !ok || item.state.view == nil, "missing view host")
	safeBody := item.state.view.items["#safe-body"]
	bodyText := item.state.view.items["#body-text"]
	mustErrIf(t, safeBody == nil || bodyText == nil || bodyText.frame.Y != 28, "safe-area top offset = %v", bodyText)
	safeLeaf := item.state.view.items["#safe-leaf"]
	mustErrIf(t, safeLeaf == nil, "missing safe-area leaf")
	var leafPainted bool
	for _, op := range item.state.view.paintOps(time.Now(), false) {
		if op.key == "#safe-leaf" && op.kind == viewOpText {
			leafPainted = true
			wantY := safeLeaf.frame.Y + 28
			mustErrIf(t, op.m.ty != wantY, "safe-area leaf painted at y=%v, want %v", op.m.ty, wantY)
		}
	}
	mustErrIf(t, !leafPainted, "safe-area leaf text op missing")

	w.button(image.Pt(120, 14), true, true)
	w.button(image.Pt(120, 14), false, false)
	mustErrIf(t, tapped != 1 || drags != 0, "button in titlebar: tapped=%d drags=%d", tapped, drags)

	w.button(image.Pt(400, 14), true, true)
	w.button(image.Pt(400, 14), false, false)
	mustErrIf(t, drags != 1 || zooms != 0, "first empty titlebar click: drags=%d zooms=%d", drags, zooms)

	w.button(image.Pt(400, 14), true, true)
	w.button(image.Pt(400, 14), false, false)
	mustErrIf(t, drags != 1 || zooms != 1, "double-click on empty titlebar: drags=%d zooms=%d", drags, zooms)

	sc := &screens{titlebar: nativeui.TitlebarInsets{Height: 28, Leading: 78}}
	pushed := nativeframe.Frame{Panes: []nativeframe.PaneView{{
		Key: "detail", Level: 1, Heading: "Detail", CanGoBack: true,
		Theme: &nativeui.ScreenTheme{FullBleed: true},
	}}}
	var s scene
	mustErr(t, s.set(sc.frameNode(pushed)))
	s.layout(image.Pt(800, 600))
	back, found := s.find("pane1-back")
	mustErrIf(t, !found || back.box.Min.X < 78, "pushed full-bleed back button = %+v (found=%v)", back.box, found)
	tabbed := nativeframe.Frame{
		Tabs:  []nativeframe.TabView{{Label: "Home"}},
		Panes: pushed.Panes,
	}
	mustErr(t, s.set(sc.frameNode(tabbed)))
	s.layout(image.Pt(800, 600))
	back, found = s.find("pane1-back")
	mustErrIf(t, !found || back.box.Min.X >= 78, "tabbed full-bleed back button should not double-inset: %+v", back.box)
}
