package desktop

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUSectionedList(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/lists/sections" }, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	if err != nil {
		t.Fatal(err)
	}
	w.scene.layout(image.Pt(1100, 760))
	list := screens.controller.Frame(screens.wide).Panes[0].List
	key := "pane0-list:" + list.Key
	budget, agenda, venue := key+"-row:budget", key+"-row:agenda", key+"-row:venue"
	a := w.accDefaultActions()
	for _, id := range []string{"todo", "done"} {
		snap := w.scene.accSnapshot()
		index := snap.accFindByKey(key+"-section:"+id, -1)
		if index < 0 || snap.Elements[index].Role != accHeadingRole || snap.Elements[index].Name == "" ||
			snap.Elements[index].Focusable || snap.Elements[index].Role.selectionItem() {
			t.Fatalf("section %q lacks a read-only heading: %+v", id, snap.Elements)
		}
	}
	a.SetFocus(agenda)
	w.handleKeys(keyEvents{down: true})
	if w.scene.focus != venue {
		t.Fatalf("Down focused %q, want %q", w.scene.focus, venue)
	}
	w.handleKeys(keyEvents{up: true})
	w.handleKeys(keyEvents{space: true})
	w.refresh()
	if state, _ := screens.controller.State(0); w.scene.focus != agenda || !slices.Equal(state.Picked, []string{"agenda"}) {
		t.Fatalf("space: focus %q, picks %v", w.scene.focus, state.Picked)
	}
	screens.controller.Action(0, "reverse")
	w.refresh()
	list = screens.controller.Frame(screens.wide).Panes[0].List
	if w.scene.focus != agenda || list.Sections[0].ID != "done" || !slices.Equal(list.Chosen, []int{2}) {
		t.Fatalf("reverse: focus %q, list %+v", w.scene.focus, list)
	}
	a.Invoke(budget + "/actions")
	a.MenuItem(budget+"/actions", 0)
	w.refresh()
	if state, _ := screens.controller.State(0); !slices.Equal(state.Picked, []string{"agenda"}) ||
		screens.controller.Frame(screens.wide).Panes[0].List.Sections[0].End != 2 {
		t.Fatalf("row action affected the wrong task or selection: %+v", state)
	}
}
