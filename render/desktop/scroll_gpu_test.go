//go:build windows || darwin || linux

package desktop

import (
	"fmt"
	"image"
	"testing"
)

// scrollWindow is a window over a toolbar button and a scroll area of
// eleven controls: ten text inputs and a button at the end.
func scrollWindow(t *testing.T) (*gpuWindow, *int) {
	t.Helper()
	pressed := 0
	window, err := newGPUWindow(t.Context(), func() View {
		fields := []Node{}
		for i := range 10 {
			fields = append(fields, TextInput(fmt.Sprintf("field-%d", i), Field{Label: fmt.Sprintf("Field %d", i), Change: func(string) {}}))
		}
		fields = append(fields, PushButton("end", Button{Label: "End", Press: func() { pressed++ }}))
		return View{Title: "Scroll", Content: VStack(8,
			PushButton("save", Button{Label: "Save", Press: func() {}}),
			Scroll("form", VStack(8, fields...)),
		).Padding(10)}
	})
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(400, 300))
	return window, &pressed
}

func center(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }

func TestScrollHitsTheScrolledControls(t *testing.T) {
	window, pressed := scrollWindow(t)
	end, _ := window.scene.find("end")
	area, _ := window.scene.find("form")
	if end.box.Overlaps(end.clip) {
		t.Fatal("the end button starts in view")
	}
	// A click where the hidden button would be, below the area, reaches
	// nothing.
	window.click(image.Pt(end.box.Min.X+20, area.box.Max.Y+5))
	if *pressed != 0 {
		t.Fatal("a control outside the scroll area took a click")
	}
	// The wheel over a field scrolls the area, not the field.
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
	if *pressed != 1 {
		t.Fatal("the scrolled end button did not take the click")
	}
	// Scrolled a little, the first field's top is under the toolbar: a
	// click there reaches the toolbar's button, not the hidden field.
	window.scene.scrollTo("form", 30)
	first, _ := window.scene.find("field-0")
	save, _ := window.scene.find("save")
	point := image.Pt(center(save.controlBox()).X, save.box.Max.Y-2)
	if !point.In(first.box) {
		t.Fatalf("test setup: field 0 at %v does not lie under %v", first.box, point)
	}
	if hit, _ := window.hit(point); hit.node.key != "save" {
		t.Fatalf("a click on the toolbar hit %q", hit.node.key)
	}
	// Wheel up scrolls back to the top, also over the area's empty part.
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
	if window.drag != "" {
		t.Fatal("the drag outlived the release")
	}

	// Page Down scrolls while a control in the area has the focus.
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
	// Outside the area, Page Down does nothing to it.
	window.scene.request("save")
	window.handleKeys(keyEvents{pageDown: true})
	if area.state.offset != 0 {
		t.Fatal("Page Down scrolled an area that does not hold the focus")
	}
	// Tab through the area brings each control into view.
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
		table := VirtualTable("rows", Table{Key: "rows", Count: 100, Selected: selected,
			Columns: []Column{{Title: "Row"}}, Cell: func(row, _ int) string { return fmt.Sprint(row) },
			Select: func(row int) { selected = row }}).Height(200)
		return View{Content: Scroll("page", VStack(8, table, Text("a").Height(400)))}
	})
	if err != nil {
		t.Fatal(err)
	}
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
	if !field.box.In(field.clip) {
		t.Fatalf("typed into field 0 at %v, outside the area %v", field.box, field.clip)
	}
}

// Scrolling an area ends the input session of the text field focused in
// it, so the input method's window follows the caret. The session that
// starts again on the next frame leaves the area where it was scrolled.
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
		// The next frame: a new session for the focused field.
		window.resumeInput(field())
		window.scene.layout(window.scene.size)
		if area.state.offset != moved || window.text.key != "field-0" || window.scene.focus != "field-0" {
			t.Fatalf("after %s: offset %d, want %d; session %q, focus %q", step.name, area.state.offset, moved, window.text.key, window.scene.focus)
		}
	}
	// Typing still brings the field back.
	window.commitInput("field-0", "x", false, "", "")
	window.scene.layout(window.scene.size)
	if f := field(); !f.box.In(f.clip) {
		t.Fatalf("typed into field 0 at %v, outside the area %v", f.box, f.clip)
	}
}
