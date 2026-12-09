//go:build windows || darwin || linux

package desktop

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

// advance is how far text reaches in a face, in whole logical pixels, as
// the editor measures it.
func advance(value string, face *text.GoTextFace) int { return int(text.Advance(value, face)) }

func TestFieldsUseTheProportionalFace(t *testing.T) {
	value := "Wiiiiw lily MMMM"
	w, focus := newIMETestWindow(t, func() Node {
		return VStack(8,
			TextInput("title", Field{Value: value, Change: func(next string) { value = next }}),
			TextInput("code", Field{Value: value, Mono: true, Change: func(string) {}}),
		)
	})
	body, mono := w.theme.body, w.theme.mono
	if advance("iiii", body) >= advance("WWWW", body) {
		t.Fatal("the UI face is not proportional")
	}
	focus("title")
	item, _ := w.scene.find("title")
	clip := item.textClip()
	b := item.state.edit

	// The caret after each character sits where the proportional face
	// puts it.
	for _, pos := range []int{0, 1, 6, len(value)} {
		b.move(pos, false)
		if got, want := w.caret(item).X, clip.Min.X+advance(value[:pos], body); got != want {
			t.Errorf("caret after %q at x=%d, want %d", value[:pos], got, want)
		}
	}

	// Clicking a character's left half puts the caret before it; its right
	// half, after it. "Wiiiiw" makes monospaced measuring land elsewhere.
	for i := range len(value) {
		left, right := advance(value[:i], body), advance(value[:i+1], body)
		if right-left < 4 {
			continue
		}
		y := clip.Min.Y + textLineHeight/2
		if got := w.textPosition(item, image.Pt(clip.Min.X+left+1, y)); got != i {
			t.Errorf("click at the left of %q = %d, want %d", value[i:i+1], got, i)
		}
		if got := w.textPosition(item, image.Pt(clip.Min.X+right-1, y)); got != i+1 {
			t.Errorf("click at the right of %q = %d, want %d", value[i:i+1], got, i+1)
		}
	}
	mid := strings.Index(value, "lily") + 2 // between "li" and "ly"
	x := clip.Min.X + advance(value[:mid], body)
	if got := w.textPosition(item, image.Pt(x, clip.Min.Y+5)); got != mid {
		t.Errorf("click in the middle of %q = %d, want %d", value, got, mid)
	}

	// A drag from that point to the end selects by the same measure.
	w.button(image.Pt(x, clip.Min.Y+5), true, true)
	w.button(image.Pt(clip.Max.X+20, clip.Min.Y+5), true, false)
	w.button(image.Pt(clip.Max.X+20, clip.Min.Y+5), false, false)
	item, _ = w.scene.find("title")
	if start, end := item.state.edit.selection(); start != mid || end != len(value) {
		t.Errorf("drag selected [%d,%d), want [%d,%d)", start, end, mid, len(value))
	}

	// A Mono field keeps measuring with the monospaced face.
	code, _ := w.scene.find("code")
	code.state.edit.move(6, false)
	if got, want := w.caret(code).X, code.textClip().Min.X+advance(value[:6], mono); got != want {
		t.Errorf("Mono caret at x=%d, want %d", got, want)
	}
	if w.fieldFace(code) != mono || w.fieldPaintFace(item) != w.paintTheme.body {
		t.Error("the faces were not chosen by Mono")
	}
}

func TestFieldScrollsAndPlacesTheIMEByProportionalWidth(t *testing.T) {
	value := strings.Repeat("W", 60) + strings.Repeat("i", 20)
	w, focus := newIMETestWindow(t, func() Node {
		return HStack(0, TextInput("title", Field{Value: value, Change: func(next string) { value = next }}).Width(300), Node{})
	})
	focus("title")
	item, _ := w.scene.find("title")
	clip := item.textClip()
	b := item.state.edit
	b.move(len(value), false)
	w.keepCaret(item)
	width := clip.Dx() - 2
	if want := advance(value, w.theme.body) - width; b.scrollX != want {
		t.Fatalf("scrolled to %d, want %d to show the caret at the right edge", b.scrollX, want)
	}
	if caret := w.caret(item); caret.X != clip.Min.X+width {
		t.Fatalf("caret at x=%d, want the right edge %d", caret.X, clip.Min.X+width)
	}
	// Home scrolls back to the start.
	b.move(0, false)
	w.keepCaret(item)
	if b.scrollX != 0 {
		t.Fatalf("scrolled to %d at the start", b.scrollX)
	}

	// The input method's caret rectangle is the caret measured in the
	// proportional face, at the display's scale.
	w.deviceScale = 2
	b.move(10, false)
	w.keepCaret(item)
	options := w.text.composer.OnNewSession()
	want := w.deviceScale.rect(image.Rectangle{Min: w.caret(item), Max: w.caret(item).Add(image.Pt(2, textLineHeight))})
	if options == nil || options.CaretBounds != want {
		t.Fatalf("IME caret bounds %+v, want %v", options, want)
	}
	if got := w.caret(item).X; got != clip.Min.X+advance(value[:10], w.theme.body) {
		t.Fatalf("caret at x=%d", got)
	}
}

func TestIconButtonTooltip(t *testing.T) {
	w, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(8,
			HStack(8, PushButton("share", Button{Label: "Share", Icon: IconShare, Press: func() {}}).Width(iconButtonWidth),
				PushButton("plain", Button{Label: "Plain", Press: func() {}}), Node{},
				PushButton("edge", Button{Label: "A long label at the edge", Icon: IconInfo, Press: func() {}}).Width(iconButtonWidth)),
			Node{},
		)}
	})
	if err != nil {
		t.Fatal(err)
	}
	size := image.Pt(640, 480)
	w.scene.layout(size)
	share, _ := w.scene.find("share")
	at := share.controlBox().Min.Add(image.Pt(5, 5))
	now := time.Now()
	w.hover(share, at, false, now)
	if _, _, ok := w.tooltip(now.Add(tooltipDelay / 2)); ok {
		t.Fatal("the tooltip showed before its delay")
	}
	label, box, ok := w.tooltip(now.Add(tooltipDelay))
	if !ok || label != "Share" {
		t.Fatalf("tooltip %q, %v", label, ok)
	}
	if control := share.controlBox(); box.Min.Y <= control.Max.Y || box.Dx() <= advance("Share", w.theme.body) {
		t.Fatalf("tooltip %v does not fit its label below %v", box, control)
	}
	select {
	case <-w.tooltipWake:
	case <-time.After(5 * tooltipDelay):
		t.Fatal("no frame was asked for when the tooltip was due")
	}

	// Moving within the button keeps the tooltip; a press hides it until
	// the pointer leaves.
	w.hover(share, at.Add(image.Pt(3, 3)), false, now.Add(tooltipDelay))
	if _, _, ok := w.tooltip(now.Add(tooltipDelay)); !ok {
		t.Fatal("moving within the button restarted the tooltip")
	}
	w.hover(share, at, true, now.Add(tooltipDelay))
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("the tooltip stayed after a press")
	}

	// A text button has no tooltip.
	plain, _ := w.scene.find("plain")
	w.hover(plain, plain.controlBox().Min.Add(image.Pt(5, 5)), false, now)
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("a text button showed a tooltip")
	}

	// A tooltip at the window's edge stays inside it.
	edge, _ := w.scene.find("edge")
	w.hover(edge, edge.controlBox().Min.Add(image.Pt(5, 5)), false, now)
	if _, box, ok := w.tooltip(now.Add(tooltipDelay)); !ok || box.Max.X > size.X || box.Min.X < 0 {
		t.Fatalf("edge tooltip %v leaves the %v window", box, size)
	}

	// Nothing under the pointer: no tooltip.
	w.hover(placedNode{}, image.Pt(1, 470), false, now)
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("a tooltip showed over nothing")
	}
}

func TestUpAndDownKeepTheCaretsXInProportionalText(t *testing.T) {
	value := "Milk and illicit lilies\nWi\nWWW mmm iii"
	w, focus := newIMETestWindow(t, func() Node {
		return TextArea("body", Field{Value: value, Change: func(next string) { value = next }}).Height(200)
	})
	focus("body")
	item, _ := w.scene.find("body")
	b := item.state.edit
	body := w.theme.body
	third := strings.LastIndex(value, "\n") + 1
	b.move(third+len("WWW mmm"), false)
	goal := text.Advance("WWW mmm", body)

	// Up through the short middle line ends at its end; Up again returns
	// to the first line at the x the caret started from, not at the
	// seventh character.
	up := func() {
		pos := w.verticalPosition(item, -1)
		kept := b.goalX
		b.move(pos, false)
		b.goalX, b.keepGoal = kept, true
	}
	up()
	if want := len("Milk and illicit lilies\nWi"); b.cursor != want {
		t.Fatalf("Up into the short line put the caret at %d, want its end %d", b.cursor, want)
	}
	up()
	got := text.Advance(value[:b.cursor], body)
	for _, stop := range b.stops {
		if stop > len("Milk and illicit lilies") {
			break
		}
		if d := text.Advance(value[:stop], body) - goal; d*d < (got-goal)*(got-goal) {
			t.Fatalf("Up put the caret at %d (x=%.1f), but %d is nearer x=%.1f", b.cursor, got, stop, goal)
		}
	}
	if b.cursor == len("Milk an") {
		t.Fatal("Up kept the character column instead of the x position")
	}
	// Any other move forgets the goal.
	b.move(0, false)
	if b.keepGoal {
		t.Fatal("a move kept the vertical goal")
	}

	// So does Select All: Up after it starts from the caret at the end
	// of the text, not from the x an earlier Up aimed for.
	b.move(third+len("WWW mmm"), false)
	up()
	b.selectAll()
	if b.keepGoal {
		t.Fatal("Select All kept the vertical goal")
	}
	up()
	want := w.stopNear(item, 1, text.Advance("WWW mmm iii", body))
	if b.cursor != want {
		t.Fatalf("Up after Select All put the caret at %d, want %d", b.cursor, want)
	}
}
