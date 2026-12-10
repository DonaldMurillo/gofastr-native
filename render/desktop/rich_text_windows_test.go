package desktop

import (
	"image"
	"strings"
	"testing"
	"unsafe"
)

// TestGPUScreensRichTextProvider checks the parts of the rich text pane
// that only the UI Automation provider shows: the read-only value it
// returns, its refused writes, and the element it keeps across a refresh.
// TestGPUScreensRichTextWrapsAndUpdates covers the rest on every platform.
func TestGPUScreensRichTextProvider(t *testing.T) {
	screens, w := openRichTextGallery(t)
	w.scene.layout(image.Pt(700, 600))
	pane := screens.controller.Frame(false).Panes[0]
	key := "pane0-rich-text:" + pane.Key
	item, found := w.scene.find(key)
	if !found || !w.scene.request(key) {
		t.Fatalf("read-only area with key %q is missing or cannot take focus", key)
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
}
