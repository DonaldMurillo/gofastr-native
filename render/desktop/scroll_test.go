package desktop

import (
	"fmt"
	"image"
	"strings"
	"testing"
)

// longForm is a toolbar button over a scroll area holding n text inputs,
// each 58 logical pixels high with an 8 pixel gap.
func longForm(key string, n int) Node {
	fields := make([]Node, n)
	for i := range fields {
		fields[i] = TextInput(fmt.Sprintf("field-%d", i), Field{Label: fmt.Sprintf("Field %d", i), Change: func(string) {}})
	}
	return VStack(8,
		PushButton("save", Button{Label: "Save", Press: func() {}}),
		Scroll(key, VStack(8, fields...)),
	).Padding(10)
}

func TestScrollLaysContentOutAtFullHeightAndClipsIt(t *testing.T) {
	var s scene
	if err := s.set(longForm("form", 10)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	area, ok := s.find("form")
	if !ok {
		t.Fatal("the scroll area was not placed")
	}
	// 10 inputs of 58 with 9 gaps of 8.
	if want := 10*58 + 9*8; area.state.extent != want || area.state.page != area.box.Dy() || area.state.offset != 0 {
		t.Fatalf("extent %d, page %d, offset %d; want extent %d, page %d", area.state.extent, area.state.page, area.state.offset, want, area.box.Dy())
	}
	// The area is under the 34 pixel button and its gap, and keeps a bar.
	if area.box != image.Rect(10, 52, 390, 290) || area.split != image.Rect(378, 52, 390, 290) {
		t.Fatalf("area %v, bar %v", area.box, area.split)
	}
	clip := image.Rect(10, 52, 378, 290)
	for i := range 10 {
		field, _ := s.find(fmt.Sprintf("field-%d", i))
		if field.scroll != "form" || field.clip != clip {
			t.Fatalf("field %d: scroll %q, clip %v", i, field.scroll, field.clip)
		}
		if want := image.Rect(10, 52+i*66, 378, 52+i*66+58); field.box != want {
			t.Fatalf("field %d at %v, want %v", i, field.box, want)
		}
	}
	button, _ := s.find("save")
	if button.scroll != "" {
		t.Fatal("the toolbar button was placed in the scroll area")
	}

	// Scrolling moves the content up and keeps it within its bounds.
	if !s.scrollBy("form", 100) {
		t.Fatal("the area did not scroll")
	}
	first, _ := s.find("field-0")
	if first.box.Min.Y != 52-100 || area.state.offset != 100 {
		t.Fatalf("after scrolling 100, field 0 is at %v, offset %d", first.box, area.state.offset)
	}
	s.scrollTo("form", 10_000)
	last, _ := s.find("field-9")
	if area.state.offset != area.state.extent-area.state.page || last.box.Max.Y != clip.Max.Y {
		t.Fatalf("scrolled to the end: offset %d, last field %v", area.state.offset, last.box)
	}
	if s.scrollBy("form", 50) {
		t.Fatal("the area scrolled past its end")
	}

	// A new view with the same key keeps the position; layout matches the
	// moved boxes.
	if err := s.set(longForm("form", 10)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	again, _ := s.find("field-9")
	if again.box != last.box {
		t.Fatalf("after a new view the last field is at %v, want %v", again.box, last.box)
	}
	// A taller window shows more, so the offset shrinks to fit.
	s.layout(image.Pt(400, 600))
	area, _ = s.find("form")
	if area.state.offset != area.state.extent-area.state.page {
		t.Fatalf("offset %d after growing the window, want %d", area.state.offset, area.state.extent-area.state.page)
	}
	// Another key starts at the top.
	if err := s.set(longForm("other", 10)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	if area, _ := s.find("other"); area.state.offset != 0 {
		t.Fatalf("a new scroll area starts at offset %d", area.state.offset)
	}
}

func TestScrollWithShortContentHasNoBar(t *testing.T) {
	var s scene
	if err := s.set(longForm("form", 2)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	area, _ := s.find("form")
	if !area.split.Empty() || area.state.extent != area.state.page || s.scrollBy("form", 10) {
		t.Fatalf("short content: bar %v, extent %d, page %d", area.split, area.state.extent, area.state.page)
	}
	field, _ := s.find("field-0")
	if field.box.Max.X != area.box.Max.X {
		t.Fatal("short content kept room for a bar")
	}
}

func TestScrollGivesFlexibleChildrenALeastHeight(t *testing.T) {
	build := func(fields int) Node {
		nodes := []Node{TextArea("note", Field{Change: func(string) {}})}
		for i := range fields {
			nodes = append(nodes, TextInput(fmt.Sprintf("field-%d", i), Field{Change: func(string) {}}))
		}
		return Scroll("form", VStack(0, append(nodes, Node{})...))
	}
	var s scene
	if err := s.set(build(1)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	// Short content: the area and the spacer share what the input leaves.
	note, _ := s.find("note")
	if want := scrollFlexMin + (300-58-scrollFlexMin)/2; note.box.Dy() != want {
		t.Fatalf("text area height %d with room to spare, want %d", note.box.Dy(), want)
	}
	if err := s.set(build(6)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	note, _ = s.find("note")
	area, _ := s.find("form")
	if note.box.Dy() != scrollFlexMin || area.state.extent != scrollFlexMin+6*58 {
		t.Fatalf("overflowing content: text area %d high, extent %d", note.box.Dy(), area.state.extent)
	}
}

func TestScrollRevealsTheFocusedControl(t *testing.T) {
	var s scene
	if err := s.set(longForm("form", 10)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	if s.focus != "save" {
		t.Fatalf("first focus %q", s.focus)
	}
	inView := func(key string) bool {
		item, _ := s.find(key)
		return item.box.In(item.clip)
	}
	for i := range 10 {
		s.tab(false)
		key := fmt.Sprintf("field-%d", i)
		if s.focus != key || !inView(key) {
			item, _ := s.find(key)
			t.Fatalf("Tab to %q: focus %q, box %v, clip %v", key, s.focus, item.box, item.clip)
		}
	}
	// Shift+Tab walks back up, scrolling as it goes.
	for i := 8; i >= 0; i-- {
		s.tab(true)
		if key := fmt.Sprintf("field-%d", i); s.focus != key || !inView(key) {
			t.Fatalf("Shift+Tab to %q: focus %q", key, s.focus)
		}
	}
	// Tab wraps from the button back to the last field.
	s.tab(true)
	s.tab(true)
	if s.focus != "field-9" || !inView("field-9") {
		t.Fatalf("wrapping Shift+Tab: focus %q", s.focus)
	}
	// A request scrolls too.
	if !s.request("field-0") || !inView("field-0") {
		t.Fatal("a focus request did not scroll its control into view")
	}
	if !s.request("field-7") || !inView("field-7") {
		t.Fatal("a focus request did not scroll down to its control")
	}
}

func TestScrollRefusesNestedAreasOutsideDialogs(t *testing.T) {
	var s scene
	if err := s.set(Scroll("outer", VStack(0, Scroll("inner", Text("x"))))); err == nil || !strings.Contains(err.Error(), "inner") {
		t.Fatalf("a nested scroll area was accepted: %v", err)
	}
	// A dialog's panel is its own layer, so it may scroll inside a page
	// that scrolls. The dialog still covers the whole window.
	root := Scroll("page", DialogLayer("dialog", Dialog{Content: Scroll("panel", Text("x"))}, Text("base")))
	if err := s.set(root); err != nil {
		t.Fatal(err)
	}
	size := image.Pt(400, 300)
	s.layout(size)
	dialog, ok := s.topDialog()
	if !ok || dialog.scroll != "" || dialog.box != (image.Rectangle{Max: size}) {
		t.Fatalf("dialog in a scroll area: scroll %q, box %v", dialog.scroll, dialog.box)
	}
	if panel, _ := s.find("panel"); panel.scroll != "" || panel.dialog != "dialog" {
		t.Fatalf("the dialog's scroll area: scroll %q, layer %q", panel.scroll, panel.dialog)
	}
}

func TestScrollAccessibilityReportsScrolledBoxes(t *testing.T) {
	var s scene
	if err := s.set(longForm("form", 10)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	s.scrollTo("form", 30)
	snap := s.accSnapshot()
	element := func(key string) accElement {
		i := snap.accFindByKey(key, -1)
		if i < 0 {
			t.Fatalf("no element for %q", key)
		}
		return snap.Elements[i]
	}
	clip := image.Rect(10, 52, 378, 290)
	// Field 0 is scrolled partly out of view: its box is what shows.
	if e := element("field-0"); e.Offscreen || e.Box != image.Rect(10, 52, 378, 52-30+58) {
		t.Fatalf("partly hidden field: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("field-1"); e.Offscreen || e.Box != image.Rect(10, 52-30+66, 378, 52-30+66+58) {
		t.Fatalf("visible field: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("field-9"); !e.Offscreen || e.Box.Overlaps(clip) {
		t.Fatalf("field below the area: offscreen %v, box %v", e.Offscreen, e.Box)
	}
	if e := element("save"); e.Offscreen {
		t.Fatal("the toolbar button was reported offscreen")
	}
	before := snap.State
	s.scrollTo("form", 0)
	if s.accSnapshot().State == before {
		t.Fatal("scrolling did not change the accessibility state")
	}
}

// TestScrollMeasuresContainers checks that a form inside a tab strip or a
// split still sets the scroll area's extent, so its last field can be
// reached.
func TestScrollMeasuresContainers(t *testing.T) {
	fields := func(prefix string) Node {
		nodes := make([]Node, 10)
		for i := range nodes {
			nodes[i] = TextInput(fmt.Sprintf("%s-%d", prefix, i), Field{Label: "Field", Change: func(string) {}})
		}
		return VStack(8, nodes...)
	}
	form := 10*58 + 9*8
	for _, c := range []struct {
		name  string
		child Node
		last  string
		want  int
	}{
		{"tabs", TabStrip("tabs", Tabs{Labels: []string{"One", "Two"}, Change: func(int) {}}, fields("tab")), "tab-9", tabsHeaderHeight + form},
		{"split", Split("split", 50, fields("left"), Text("short")), "left-9", form},
	} {
		t.Run(c.name, func(t *testing.T) {
			var s scene
			if err := s.set(Scroll("area", c.child)); err != nil {
				t.Fatal(err)
			}
			s.layout(image.Pt(400, 300))
			area, _ := s.find("area")
			if area.state.extent != c.want {
				t.Fatalf("extent %d, want %d", area.state.extent, c.want)
			}
			if !s.request(c.last) {
				t.Fatalf("%s could not take the focus", c.last)
			}
			last, _ := s.find(c.last)
			if !last.box.In(last.clip) {
				t.Fatalf("%s at %v is outside the area %v", c.last, last.box, last.clip)
			}
		})
	}
}
