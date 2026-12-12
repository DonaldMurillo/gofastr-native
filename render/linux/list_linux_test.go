package linux

import (
	"runtime"
	"slices"
	"testing"

	"github.com/ebitengine/purego"
)

func TestGTKList(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib, err := purego.Dlopen(gtkLibrary, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("GTK unavailable: %v", err)
	}
	defer purego.Dlclose(lib)
	var gtkInitCheck func() bool
	var gtkMinorVersion func() uint32
	var gtkWindowNew func() uintptr
	var gtkSelectRange func(uintptr, uint32, uint32, bool) bool
	var gListModelGetNItems func(uintptr) uint32
	var iterateMainContext func(uintptr, bool) bool
	var gtkGetHeaderFactory func(uintptr) uintptr
	var gtkGetSection func(uintptr, uint32, *uint32, *uint32)
	purego.RegisterLibFunc(&gtkMinorVersion, lib, "gtk_get_minor_version")
	if gtkMinorVersion() < minimumMinor {
		t.Skipf("GTK 4.%d or newer required", minimumMinor)
	}
	// Keep GTK loaded even if the display check fails. gtk_init_check
	// can start font discovery that outlives the test's library handle.
	if err := loadGTK(); err != nil {
		t.Fatal(err)
	}
	purego.RegisterLibFunc(&gtkInitCheck, lib, "gtk_init_check")
	if !gtkInitCheck() {
		t.Skip("GTK display unavailable")
	}
	purego.RegisterLibFunc(&gtkWindowNew, lib, "gtk_window_new")
	purego.RegisterLibFunc(&gtkSelectRange, lib, "gtk_selection_model_select_range")
	purego.RegisterLibFunc(&gListModelGetNItems, lib, "g_list_model_get_n_items")
	purego.RegisterLibFunc(&iterateMainContext, lib, "g_main_context_iteration")
	purego.RegisterLibFunc(&gtkGetHeaderFactory, lib, "gtk_list_view_get_header_factory")
	purego.RegisterLibFunc(&gtkGetSection, lib, "gtk_section_model_get_section")
	handlersOnce.Do(makeHandlers)

	build := func(t *testing.T, c content) *window {
		w := &window{win: gtkWindowNew(), main: &pane{box: gtkBoxNew(orientationVertical, 0), shown: c}}
		w.register(t)
		t.Cleanup(func() {
			gtkWindowDestroy(w.win)
			delete(windows, w.id)
		})
		gtkWindowSetChild(w.win, w.main.box)
		w.buildList(w.main, c)
		return w
	}

	t.Run("Shift range across sections", func(t *testing.T) {
		controller, _, _ := galleryController(t)
		controller.OpenTab(1)
		lists := mapFrame(controller.Frame(false)).Content
		pos := itemPositionForRowID(lists.Items, "sections")
		if pos < 0 {
			t.Fatal("Gallery sections row missing")
		}
		controller.OpenRow(lists.Level, lists.Items[pos].RowIndex)
		// The range already matches the controller's selection, so it will not redraw.
		if !controller.Select(mapFrame(controller.Frame(false)).Content.Level, []int{1, 2}) {
			t.Fatal("could not set the initial selection")
		}
		c := mapFrame(controller.Frame(false)).Content
		w := build(t, c)
		w.controller = controller
		l := w.main.list
		first := itemPositionForRowID(l.items, "agenda")
		last := itemPositionForRowID(l.items, "venue")
		if first < 0 || last <= first {
			t.Fatalf("range endpoints = %d, %d", first, last)
		}
		// GtkListView uses select_range to extend selection between the anchor and Shift target.
		if !gtkSelectRange(l.selection, uint32(first), uint32(last-first+1), true) {
			t.Fatal("GTK refused range selection")
		}
		for i := 0; l.reporting && i < 100; i++ {
			iterateMainContext(0, false)
		}
		if l.reporting {
			t.Error("GTK selection report did not finish")
		}
		var selected []int
		for pos := range gListModelGetNItems(l.selection) {
			if gtkSelectionModelIsSelected(l.selection, pos) {
				selected = append(selected, int(pos))
			}
		}
		if !slices.Equal(selected, []int{first, last}) {
			t.Errorf("GTK model selected %v, want row positions [%d %d]", selected, first, last)
		}
		if count := gListModelGetNItems(l.selection); count != uint32(len(c.Rows)) {
			t.Errorf("GTK model has %d items for %d rows", count, len(c.Rows))
		}
		if gtkGetHeaderFactory(l.view) == 0 {
			t.Error("GTK list view has no header factory")
		}
		var start, end uint32
		gtkGetSection(l.selection, uint32(first), &start, &end)
		if start != 0 || end != uint32(last) {
			t.Errorf("first GTK section = [%d, %d), want [0, %d)", start, end, last)
		}
		gtkGetSection(l.selection, uint32(last), &start, &end)
		if start != uint32(last) || end != uint32(last+1) {
			t.Errorf("second GTK section = [%d, %d), want [%d, %d)", start, end, last, last+1)
		}
	})

	t.Run("move focus across refreshes", func(t *testing.T) {
		frame := func(ids ...string) content {
			c := content{List: true, Reorder: true, Search: &search{Placeholder: "Search"}}
			for i, id := range ids {
				c.Rows = append(c.Rows, row{Title: id, Enabled: true})
				c.Items = append(c.Items, listItem{RowIndex: i, RowID: id, Title: id, Enabled: true})
			}
			return c
		}
		w := build(t, frame("a", "b", "c"))
		l := w.main.list
		gtkWindowPresent(w.win)
		if gtkWidgetGetFrameClock(l.view) == 0 {
			t.Fatal("list view has no frame clock")
		}
		t.Cleanup(w.runPainted)

		getFocus, isAncestor, splice, scroll := gtkWindowGetFocus, gtkWidgetIsAncestor, gtkStringListSplice, gtkListViewScrollTo
		defer func() {
			gtkWindowGetFocus, gtkWidgetIsAncestor, gtkStringListSplice, gtkListViewScrollTo = getFocus, isAncestor, splice, scroll
		}()
		// Treat the borrowed focus as invalid once the splice can recycle its widget.
		const oldFocus = 1
		spliced := false
		gtkWindowGetFocus = func(owner uintptr) uintptr {
			if spliced {
				return getFocus(owner)
			}
			return oldFocus
		}
		gtkWidgetIsAncestor = func(widget, ancestor uintptr) bool {
			if widget != oldFocus {
				return isAncestor(widget, ancestor)
			}
			if spliced {
				t.Error("used the borrowed focus widget after the splice")
			}
			return ancestor == l.view || ancestor == w.main.box
		}
		gtkStringListSplice = func(model uintptr, position, removed uint32, additions uintptr) {
			spliced = true
			splice(model, position, removed, additions)
		}
		type scrollCall struct{ position, flags uint32 }
		var calls []scrollCall
		gtkListViewScrollTo = func(view uintptr, position, flags uint32, info uintptr) {
			calls = append(calls, scrollCall{position, flags})
		}
		l.focusRowID = "b"
		w.updateList(w.main, frame("b", "a", "c"), w.win)
		w.updateList(w.main, frame("a", "c", "b"), w.win)
		w.runPainted()
		if want := []scrollCall{{0, listScrollFocus}, {2, listScrollNone}}; !slices.Equal(calls, want) {
			t.Errorf("scroll calls = %+v, want %+v", calls, want)
		}
	})
}
