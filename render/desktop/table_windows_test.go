package desktop

import (
	"image"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUSharedTableHeaderAndStableUIASelection(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	screen := newScreens(app, t.TempDir(), func(work func() func()) { work()() },
		func(time.Duration, func()) func() bool { return func() bool { return true } }, nil, nil)
	t.Cleanup(func() { _ = screen.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screen.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	root := screen.controller.Frame(true).Panes[0]
	for i, row := range root.List.Rows {
		if row.Title == "Sortable table" {
			screen.controller.OpenRow(root.Level, i)
			break
		}
	}
	w.refresh()
	pane := screen.controller.Frame(true).Panes[0]
	if pane.Table == nil {
		t.Fatalf("table was not drawn: %+v", pane)
	}
	tableKey := screenTableKey(pane)
	headerKey := tableKey + "-sort-count"
	provider := accNewTestProvider(w.accDefaultActions())
	provider.Publish(w.scene.accSnapshot())
	header := provider.objs[accID(headerKey, -1)]
	boxes := provider.objs[accKey{key: tableKey, rowID: "boxes"}]
	if header == nil || boxes == nil || accPropString(t, header, accPropName) != "Count" {
		t.Fatal("table header or row is missing")
	}
	var pattern unsafe.Pointer
	if hr := accCbSimplePattern(unsafe.Pointer(&header.simple), accPatInvoke, unsafe.Pointer(&pattern)); hr != accHROk || pattern != unsafe.Pointer(&header.invoke) {
		t.Fatal("sortable header has no Invoke pattern")
	}
	// Queue the sort first and a selection from the old row order second.
	accCbInvoke(unsafe.Pointer(&header.invoke))
	accCbSelItemSelect(unsafe.Pointer(&boxes.selectionItem))
	provider.Drain()
	provider.Publish(w.scene.accSnapshot())
	if got := provider.objs[boxes.el.identity()]; got != boxes || got.el.Row != 2 || !got.el.Selected || !got.el.Focused {
		t.Fatalf("queued selection lost its row after sort: %+v", got)
	}
	if name := accPropString(t, header, accPropName); name != "Count, sorted ascending" {
		t.Fatalf("header name %q", name)
	}
	w.handleKeys(keyEvents{enter: true})
	const note = "pane2-field-note"
	actions := w.accDefaultActions()
	actions.SetText(note, "Unsaved note")
	if w.scene.focus != note {
		t.Fatalf("detail field not focused: %q", w.scene.focus)
	}
	screen.controller.Action(pane.Level, "refresh")
	w.refresh()
	item, ok := w.scene.find(note)
	if !ok || w.scene.focus != note || item.node.value.(Field).Value != "Unsaved note" {
		t.Fatalf("refresh lost the focused draft")
	}
	view := screen.controller.Frame(true).Panes[0].Table
	if view.Selected != 2 || view.Rows[1].Cells[1] != "5" {
		t.Fatalf("refresh lost the selection or count update: %+v", view)
	}
}
