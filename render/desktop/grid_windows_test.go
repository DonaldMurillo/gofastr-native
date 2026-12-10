package desktop

import (
	"image"
	"testing"
	"unsafe"
)

func TestGPUGridWindowsInputAndProvider(t *testing.T) {
	h := openScreensAt(t, "/grid/pick")
	w, err := newGPUWindow(t.Context(), h.w.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(700, 460))
	h.w.resized(700, "")
	w.refresh()
	pane := h.w.controller.Frame(false).Panes[0]
	prefix := gridPrefix(pane)
	alpha, beta := prefix+"tile-alpha", prefix+"tile-beta"
	if !w.scene.request(alpha) {
		t.Fatal("Alpha could not take focus")
	}
	w.handleKeys(keyEvents{right: true})
	if w.scene.focus != beta {
		t.Fatalf("Right focused %q, want %q", w.scene.focus, beta)
	}
	w.handleKeys(keyEvents{space: true})
	p := accNewTestProvider(w.accDefaultActions())
	p.Publish(w.scene.accSnapshot())
	b := p.objs[accID(beta, -1)]
	a := p.objs[accID(alpha, -1)]
	locked := p.objs[accID(prefix+"tile-locked", -1)]
	if a == nil || b == nil || locked == nil {
		t.Fatal("UI Automation tiles are missing")
	}
	if got := accPropString(t, a, accPropName); got != "Alpha & Sons, First tile" {
		t.Fatalf("Alpha name = %q", got)
	}
	if b.el.Role != accToggleRole || !b.el.Checked || !b.el.Focused || locked.el.Enabled || locked.el.Focusable {
		t.Fatalf("tile states: Beta %+v, Locked %+v", b.el, locked.el)
	}
	if hr := accCbToggleToggle(unsafe.Pointer(&a.toggle)); hr != accHROk {
		t.Fatalf("Toggle hr=%#x", hr)
	}
	p.Drain()
	w.scene.request(beta)
	h.w.controller.Action(0, "reflow")
	w.refresh()
	w.scene.layout(image.Pt(420, 460))
	p.Publish(w.scene.accSnapshot())
	if current := p.objs[accID(beta, -1)]; current != b || !current.el.Checked || !current.el.Focused ||
		p.objs[accID(alpha, -1)] != a || !a.el.Checked {
		t.Fatal("resize and reorder lost UI Automation identity, focus or selection")
	}
	item, _ := w.scene.find(beta)
	if item.grid.columns != 2 || item.grid.index != 3 {
		t.Fatalf("Beta placement after resize: %+v", item.grid)
	}
	open := p.objs[accID(prefix+"open-beta", -1)]
	if open == nil || open.el.Role != accButtonRole || open.el.Name != "Open Beta" {
		t.Fatal("no named Invoke control for Beta")
	}
	if hr := accCbInvoke(unsafe.Pointer(&open.invoke)); hr != accHROk {
		t.Fatalf("Invoke hr=%#x", hr)
	}
	p.Drain()
	if h.w.controller.Frame(false).Panes[0].Route != "/row/r1" {
		t.Fatal("UI Automation did not open Beta's destination")
	}
	h.w.controller.Back()
	w.refresh()
	if w.scene.focus != beta {
		t.Fatalf("Back focused %q, want %q", w.scene.focus, beta)
	}
}
