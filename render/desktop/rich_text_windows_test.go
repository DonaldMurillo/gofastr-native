package desktop

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/hajimehoshi/ebiten/v2/text/v2"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUScreensRichTextWrapsAndUpdates(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(700, 600))
	pane := screens.controller.Frame(false).Panes[0]
	key := "pane0-rich-text:" + pane.Key
	item, found := w.scene.find(key)
	if !found || item.editable() || !w.scene.request(key) {
		t.Fatalf("read-only area with key %q is missing or cannot take focus", key)
	}
	wide := w.wrappedLines(item)
	if w.fieldAdvance(item, 0, len("Saturday")) != text.Advance("Saturday", w.theme.heading) {
		t.Fatal("bold words did not use the bold face for measurement")
	}
	w.scene.layout(image.Pt(220, 600))
	item, _ = w.scene.find(key)
	if narrow := w.wrappedLines(item); narrow <= wide || wide < 3 {
		t.Fatalf("visual lines at narrow and wide widths: %d and %d", narrow, wide)
	}
	item.state.edit.move(0, false)
	item.state.edit.move(3, true)
	p := accNewTestProvider(accActions{})
	p.Publish(w.scene.accSnapshot())
	obj := p.objs[accID(key, -1)]
	if obj == nil || !obj.el.ReadOnly || !obj.el.Focused || accPropString(t, obj, accPropName) != pane.Heading ||
		accPropString(t, obj, accPropValue) != pane.RichText.PlainText() {
		t.Fatalf("missing initial accessible text: %+v", obj)
	}
	if hr := accCbValueSet(unsafe.Pointer(&obj.value), nil); hr != accHRFalse {
		t.Fatalf("UI Automation allowed a write to rich text: %#x", hr)
	}

	// Reload through the normal screen action and publish the same UIA
	// element with the new text, retaining its keyboard focus.
	screens.controller.Action(0, "update")
	w.refresh()
	p.Publish(w.scene.accSnapshot())
	next := p.objs[accID(key, -1)]
	if w.err != nil || next != obj || !next.el.Focused || next.el.Caret != 3 || next.el.Anchor != 0 ||
		!strings.Contains(accPropString(t, next, accPropValue), "Noon to 6 p.m.") {
		t.Fatalf("refresh did not update the focused accessible element: %+v, %v", next, w.err)
	}
	state, _ := w.scene.find(key)
	frame := screens.controller.Frame(false)
	frame.Panes[0].RichText = slices.Clone(frame.Panes[0].RichText)
	frame.Panes[0].RichText[0].Bold = false
	if err := w.scene.set(screens.frameNode(frame)); err != nil {
		t.Fatal(err)
	}
	w.scene.layout(w.scene.size)
	plain, _ := w.scene.find(key)
	w.wrapText(plain)
	if plain.state != state.state || w.scene.focus != key || len(plain.state.edit.wrapBold) != 0 ||
		w.fieldAdvance(plain, 0, len("Saturday")) != text.Advance("Saturday", w.theme.body) {
		t.Fatal("style-only update did not remeasure the same focused area")
	}
}
