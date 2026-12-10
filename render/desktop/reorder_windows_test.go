package desktop

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUScreensListReorderKeyboardAndAccessibility(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	screens.controller.OpenTab(1)
	pane := screens.controller.Frame(true).Panes[0]
	screens.controller.OpenRow(pane.Level, slices.IndexFunc(pane.List.Rows, func(row nativeframe.RowView) bool { return row.ID == "reorder" }))
	w.refresh()
	actions := w.accDefaultActions()
	const rows, note = "pane1-rows", "pane2-field-note"
	button := func(label string) accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Name == label && el.Role == accButtonRole {
				return el
			}
		}
		t.Fatalf("button %q missing from accessibility snapshot", label)
		return accElement{}
	}
	pack := func() accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Key == rows && el.Name == "Pack supplies" {
				return el
			}
		}
		t.Fatal("Pack supplies missing from accessibility snapshot")
		return accElement{}
	}
	if button("Move up").Enabled || button("Move down").Enabled {
		t.Fatal("a move was available without a selection")
	}
	actions.SetFocus(rows)
	w.handleKeys(keyEvents{down: true})
	w.handleKeys(keyEvents{down: true})
	before := pack()
	if before.Row != 1 || !before.Focused || !before.Selected || before.RowID == "" || screens.controller.Depth() != 2 {
		t.Fatalf("selecting Pack: %+v, depth %d", before, screens.controller.Depth())
	}
	w.handleKeys(keyEvents{enter: true})
	actions.SetText(note, "Keep these notes")
	up := button("Move up")
	if !up.Enabled || !up.Focusable || up.Help != "Pack supplies" {
		t.Fatalf("move button semantics: %+v", up)
	}
	actions.SetFocus(rows)
	w.handleKeys(keyEvents{tab: true}) // Open
	w.handleKeys(keyEvents{tab: true}) // Move up
	if w.scene.focus != up.Key {
		t.Fatalf("tab order did not reach Move up: %s", w.scene.focus)
	}
	w.handleKeys(keyEvents{enter: true})
	after := pack()
	if after.identity() != before.identity() || after.Row != 0 || !after.Selected || !after.Focused ||
		button("Move up").Enabled || button("Move up").Focusable {
		t.Fatalf("Pack changed identity or focus, or still offers Move up: before %+v, after %+v", before, after)
	}
	actions.Invoke(up.Key) // The button from the prior order cannot act on the new order.
	if pack().Row != 0 {
		t.Fatal("stale button moved Pack")
	}
	actions.Invoke(button("Move down").Key)
	if el := pack(); el.Row != 1 || !el.Focused || !el.Selected {
		t.Fatalf("Invoke did not restore row focus after moving down: %+v", el)
	}
	actions.Select(rows, 3)
	if button("Move up").Enabled || button("Move down").Enabled {
		t.Fatal("the disabled row offered move actions")
	}
	// A queued selection for Pack still finds it after its index changes.
	actions.run(accPending{verb: "select", key: rows, row: after.Row, rowID: after.RowID})
	if !pack().Selected {
		t.Fatal("stale index selected a different row")
	}
	if state, ok := screens.controller.State(2); !ok || !state.Dirty || state.Values["note"] != "Keep these notes" {
		t.Fatalf("detail draft was lost: %+v", state)
	}
}
