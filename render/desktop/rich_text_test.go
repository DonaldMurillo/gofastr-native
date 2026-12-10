//go:build windows || darwin || linux

package desktop

import (
	"image"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2/text/v2"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// openRichTextGallery opens the Gallery's rich text screen in a GPU
// window whose renderer advertises rich-text/v1 on every platform.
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
	if err != nil {
		t.Fatal(err)
	}
	return screens, w
}

func TestGPUScreensRichTextWrapsAndUpdates(t *testing.T) {
	screens, w := openRichTextGallery(t)
	w.scene.layout(image.Pt(700, 600))
	pane := screens.controller.Frame(false).Panes[0]
	if pane.RichText == nil || pane.Route != "/gallery/rich-text" {
		t.Fatalf("the rich text pane did not open: %+v", pane)
	}
	key := "pane0-rich-text:" + pane.Key
	item, found := w.scene.find(key)
	if !found || item.editable() || !w.scene.request(key) {
		t.Fatalf("read-only area with key %q is missing or cannot take focus", key)
	}
	if item.box.Dy() < w.scene.size.Y/2 {
		t.Fatalf("rich text is %d pixels tall in a %d pixel window; it should fill the pane", item.box.Dy(), w.scene.size.Y)
	}

	// Bold runs measure in the heading face and the rest in the body face.
	const bold = "Saturday"
	boldWidth, bodyWidth := text.Advance(bold, w.theme.heading), text.Advance(bold, w.theme.body)
	if int(boldWidth) == int(bodyWidth) {
		t.Fatal("the bold and body faces measure the same, so the checks below prove nothing")
	}
	if got := w.fieldAdvance(item, 0, len(bold)); got != boldWidth {
		t.Fatalf("bold words measure %v, want %v in the bold face", got, boldWidth)
	}
	b := item.state.edit
	w.wrapText(item)
	lo, hi := b.lineBounds(1)
	if got, want := w.fieldAdvance(item, lo, hi), text.Advance(b.value[lo:hi], w.theme.body); want == 0 || got != want {
		t.Fatalf("regular text after the bold run measures %v, want %v", got, want)
	}

	// The caret after the bold word sits where the bold face ends.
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
	if at < 0 {
		t.Fatal("the rich text has no accessible element")
	}
	if el := snap.Elements[at]; !el.ReadOnly || !el.Focused || el.Name != pane.Heading || el.Value != pane.RichText.PlainText() ||
		el.Caret != 3 || el.Anchor != 0 {
		t.Fatalf("initial accessible text: %+v", el)
	}

	// Reload through the normal screen action. The pane keeps its key, so
	// the same area keeps its focus and selection and shows the new text.
	state := item.state
	screens.controller.Action(0, "update")
	w.refresh()
	next := screens.controller.Frame(false).Panes[0]
	if next.Key != pane.Key || next.RichText == nil || !strings.Contains(next.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("refresh changed the pane key or lost the text: %q, %+v", pane.Key, next)
	}
	item, found = w.scene.find(key)
	snap = w.scene.accSnapshot()
	at = snap.accFindByKey(key, -1)
	if w.err != nil || !found || item.state != state || w.scene.focus != key || at < 0 {
		t.Fatalf("refresh replaced the focused area: %v", w.err)
	}
	if el := snap.Elements[at]; !el.Focused || !el.ReadOnly || el.Caret != 3 || el.Anchor != 0 || el.Value != next.RichText.PlainText() {
		t.Fatalf("refresh did not update the focused accessible element: %+v", el)
	}

	// A style-only update remeasures the same focused area.
	restyle := func(bold func(i int) bool) placedNode {
		t.Helper()
		frame := screens.controller.Frame(false)
		frame.Panes[0].RichText = slices.Clone(frame.Panes[0].RichText)
		for i := range frame.Panes[0].RichText {
			frame.Panes[0].RichText[i].Bold = bold(i)
		}
		if err := w.scene.set(screens.frameNode(frame)); err != nil {
			t.Fatal(err)
		}
		w.scene.layout(w.scene.size)
		item, _ := w.scene.find(key)
		w.wrapText(item)
		if item.state != state || w.scene.focus != key {
			t.Fatal("a style-only update replaced the focused area")
		}
		return item
	}
	plain := restyle(func(int) bool { return false })
	if len(plain.state.edit.wrapBold) != 0 || w.fieldAdvance(plain, 0, len(bold)) != bodyWidth {
		t.Fatal("removing bold did not remeasure in the body face")
	}
	plainLines := slices.Clone(plain.state.edit.lines)
	// The same text, all bold, at the same width breaks in other places,
	// and each line still fits.
	heavy := restyle(func(int) bool { return true })
	hb := heavy.state.edit
	if slices.Equal(hb.lines, plainLines) {
		t.Fatalf("all-bold text kept the regular line breaks %v", plainLines)
	}
	width := float64(heavy.textClip().Dx() - 2)
	for line := range hb.lines {
		lo, hi := hb.lineBounds(line)
		if got := w.fieldAdvance(heavy, lo, hi); got > width {
			t.Fatalf("line %d %q is %v wide in a %v pixel area", line, hb.value[lo:hi], got, width)
		}
	}
}
