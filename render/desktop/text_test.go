package desktop

import (
	"image"
	"strings"
	"testing"
)

func TestTextBufferMovesAndDeletesGraphemes(t *testing.T) {
	var b textBuffer
	b.sync("e\u0301👩‍💻\r\nsecond", true)
	if len(b.lines) != 2 {
		t.Fatalf("lines = %v", b.lines)
	}
	b.move(0, false)
	b.move(b.step(b.cursor, 1), false)
	if b.cursor != len("e\u0301") {
		t.Fatal("caret stopped inside an accented character")
	}
	b.move(b.step(b.cursor, 1), true)
	start, end := b.selection()
	if b.value[start:end] != "👩‍💻" {
		t.Fatal("selection split an emoji sequence")
	}
	b.replace(start, end, "")
	if b.value != "e\u0301\nsecond" || b.cursor != len("e\u0301") {
		t.Fatalf("after delete: %#v", b)
	}
}

func TestTextInputNormalizesPastedControlCharacters(t *testing.T) {
	const value = "a\r\nb\tc\x00d"
	if got := cleanInput(value, false); got != "a b cd" {
		t.Fatalf("single line = %q", got)
	}
	if got := cleanInput(value, true); got != "a\nb\tcd" {
		t.Fatalf("multiline = %q", got)
	}
}

func TestTextSelectionSurvivesKeyedViewUpdate(t *testing.T) {
	var s scene
	field := Field{Label: "Title", Value: "Draft title", Change: func(string) {}}
	if err := s.set(TextInput("title", field)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(300, 100))
	first, _ := s.find("title")
	first.state.edit.move(0, false)
	first.state.edit.move(5, true)
	field.Error = "Check the title."
	if err := s.set(VStack(4, Text("Draft"), TextInput("title", field))); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(300, 120))
	next, _ := s.find("title")
	start, end := next.state.edit.selection()
	if next.state.edit != first.state.edit || start != 0 || end != 5 || s.focus != "title" {
		t.Fatal("moving the field or showing validation reset keyboard focus or selection")
	}
}

// tenPixels measures every byte as ten pixels wide.
func tenPixels(start, end int) float64 { return float64(10 * (end - start)) }

func TestTextAreaWrapsAtSpacesAndInsideLongWords(t *testing.T) {
	var b textBuffer
	b.sync("one two three\nabcdefghij\nshort", true)
	b.wrap(80, "face", nil, tenPixels) // eight characters a line
	want := []struct {
		text string
		soft bool
	}{
		{"one two ", false}, {"three", true},
		{"abcdefgh", false}, {"ij", true},
		{"short", false},
	}
	if len(b.lines) != len(want) {
		t.Fatalf("lines %v soft %v", b.lines, b.soft)
	}
	for i, line := range want {
		lo, hi := b.lineBounds(i)
		if b.value[lo:hi] != line.text || b.soft[i] != line.soft {
			t.Errorf("line %d = %q soft %v, want %q soft %v", i, b.value[lo:hi], b.soft[i], line.text, line.soft)
		}
	}
	// The caret's last place on a wrapped line is before its last
	// character; after the wrap it is on the next line.
	if end := b.lineEnd(0); end != len("one two") {
		t.Errorf("end of the first line = %d", end)
	}
	if b.line(len("one two ")) != 1 {
		t.Error("the place after a wrap is not on the next line")
	}
	// Wrapping again for the same width and face changes nothing; a new
	// width wraps again, and an edit goes back to whole lines until then.
	b.wrap(80, "face", nil, func(int, int) float64 { t.Fatal("measured again"); return 0 })
	b.wrap(200, "face", nil, tenPixels)
	if len(b.lines) != 3 {
		t.Fatalf("at twenty characters a line: %v", b.lines)
	}
	b.replace(0, 0, "x")
	if len(b.lines) != 3 || b.wrapWidth != 0 {
		t.Fatalf("after an edit: %v, wrapped to %d", b.lines, b.wrapWidth)
	}
}

func TestTextAreaWrapKeepsItsScroll(t *testing.T) {
	var b textBuffer
	b.sync("aaaa aaaa aaaa aaaa\nb", true)
	b.wrap(50, "face", nil, tenPixels)
	b.scrollLine = 3
	// A new value, as a log that grew, keeps the scroll until it wraps.
	b.sync("aaaa aaaa aaaa aaaa\nb\nc", true)
	if b.scrollLine != 3 {
		t.Fatalf("scroll before wrapping = %d", b.scrollLine)
	}
	b.wrap(50, "face", nil, tenPixels)
	if b.scrollLine != 3 || len(b.lines) != 6 {
		t.Fatalf("scroll %d of %d lines", b.scrollLine, len(b.lines))
	}
	// A wider area keeps the same text at the top: the fourth "aaaa"
	// is now on the second line.
	b.wrap(100, "face", nil, tenPixels)
	if b.scrollLine != 1 || len(b.lines) != 4 {
		t.Fatalf("at ten characters a line: scroll %d of %d lines", b.scrollLine, len(b.lines))
	}
}

// Wrapping a long line measures about each visual line, not the rest of
// the text each time.
func TestTextAreaWrapMeasuresEachLineOnly(t *testing.T) {
	var b textBuffer
	b.sync(strings.Repeat("abcd ", 2000), true)
	measured := 0
	b.wrap(80, "face", nil, func(start, end int) float64 {
		measured += end - start
		return tenPixels(start, end)
	})
	if len(b.lines) != 2000 { // one "abcd " a line
		t.Fatalf("%d lines", len(b.lines))
	}
	// Each line costs under a hundred measured bytes; the
	// whole rest of the text each time would be millions.
	if measured > 200_000 {
		t.Fatalf("measured %d bytes to wrap 10000", measured)
	}
}
