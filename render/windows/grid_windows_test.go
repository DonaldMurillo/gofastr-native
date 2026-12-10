package windows

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestWindowGridFocusAndSelection(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/grid/pick"
	w := openTestWindow(t, appOf(f))
	showWindow.Call(w.hwnd, 4) // SW_SHOWNOACTIVATE
	p := w.panes[0]
	resizeEP(w, 780, 540)
	grid := p.grid
	if shown(p.list) || !shown(grid.hwnd) || len(grid.tiles) != 6 || grid.columns != 4 {
		t.Fatalf("grid did not replace the list: %d tiles, %d columns", len(grid.tiles), grid.columns)
	}
	alpha, locked, beta := grid.tiles[0], grid.tiles[1], grid.tiles[2]
	setFocus.Call(alpha.main)
	mediaKeyDown(t, w, alpha.main, 0x27, 0) // Right skips the disabled tile.
	if focused() != beta.main {
		t.Fatalf("right focused HWND %x, want Beta %x", focused(), beta.main)
	}
	send(beta.main, bmClick, 0, 0)
	pump(t, w)
	if !slices.Equal(pickedAt(w, 0), []string{"beta"}) || send(beta.main, bmGetCheck, 0, 0) != 1 || w.controller.Depth() != 1 {
		t.Fatal("click did not select Beta or unexpectedly opened it")
	}
	send(locked.main, bmClick, 0, 0)
	if !slices.Equal(pickedAt(w, 0), []string{"beta"}) {
		t.Fatal("a disabled tile changed selection")
	}
	setFocus.Call(beta.main)
	w.controller.Action(0, "reflow")
	pump(t, w)
	if grid.tiles[3] != beta || focused() != beta.main || grid.columns != 3 || send(beta.main, bmGetCheck, 0, 0) != 1 {
		t.Fatalf("reflow: tile %q, reused %t, focus %x (Beta %x), columns %d, checked %d",
			grid.tiles[3].row.ID, grid.tiles[3] == beta, focused(), beta.main, grid.columns, send(beta.main, bmGetCheck, 0, 0))
	}
	resizeEP(w, 480, 540)
	if grid.columns != 2 || focused() != beta.main {
		t.Fatalf("resize: %d columns, focus %x", grid.columns, focused())
	}
	w.controller.Action(0, "gridCount")
	pump(t, w)
	if f.Counted != `["beta"]` {
		t.Fatalf("action received %q", f.Counted)
	}
	mediaKeyDown(t, w, beta.main, 0x0d, 0) // Enter opens Beta.
	pump(t, w)
	if w.controller.Frame(false).Panes[0].Route != "/row/r1" {
		t.Fatal("Enter did not open Beta's destination")
	}
	w.controller.Back()
	pump(t, w)
	if got := w.panes[0].grid.controls[focused()]; got == nil || got.row.ID != "beta" || !got.checked {
		t.Fatalf("Back did not restore the focused, checked tile: %+v", got)
	}
}

func TestWindowGridUIA(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/grid/pick"
	w := openTestWindow(t, appOf(f))
	showWindow.Call(w.hwnd, 1)
	grid := w.panes[0].grid
	alpha, locked := grid.tiles[0], grid.tiles[1]
	const (
		checkbox    = 50002
		toggleID    = 10015
		toggleState = 4
		isEnabled   = 28
	)
	checkControlUIA(t, w, locked.main, func(el *uiaObject) error {
		if name, err := el.string(uiaName); err != nil || name != "Locked tile" {
			return fmt.Errorf("disabled tile name = %q, %v", name, err)
		}
		if enabled, err := el.number(isEnabled); err != nil || enabled != 0 {
			return fmt.Errorf("disabled tile enabled = %d, %v", enabled, err)
		}
		return nil
	})
	checkControlUIA(t, w, alpha.main, func(el *uiaObject) error {
		if err := el.check("Alpha & Sons, First tile", checkbox, 1); err != nil {
			return err
		}
		toggle, err := el.pattern(toggleID)
		if err != nil {
			return err
		}
		defer toggle.call(uiaRelease)
		return toggle.call(uiaInvoke)
	})
	pump(t, w)
	checkControlUIA(t, w, alpha.main, func(el *uiaObject) error {
		toggle, err := el.pattern(toggleID)
		if err != nil {
			return err
		}
		defer toggle.call(uiaRelease)
		if state, err := toggle.number(toggleState); err != nil || state != 1 {
			return fmt.Errorf("tile toggle state = %d, %v", state, err)
		}
		return nil
	})
	assertAndInvokeMediaUIA(t, w, alpha.open, "Open Alpha & Sons, First tile")
	pump(t, w)
	if w.controller.Frame(false).Panes[0].Route != "/row/r1" {
		t.Fatal("UI Automation did not open the tile")
	}
}
