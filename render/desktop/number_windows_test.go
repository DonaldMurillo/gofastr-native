package desktop

import (
	"image"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUScreensNumberFieldEditSaveAndRestore(t *testing.T) {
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
	actions := w.accDefaultActions()
	const offset, reference = "pane1-field-offset", "pane1-field-reference"
	open := func() {
		t.Helper()
		item, ok := w.scene.find("pane0-rows")
		if !ok {
			t.Fatal("gallery list is missing")
		}
		item.node.value.(Table).Select(1)
		w.refresh()
	}
	element := func(key string) accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Key == key {
				return el
			}
		}
		t.Fatalf("%s missing from accessibility snapshot", key)
		return accElement{}
	}
	open()
	if el := element(offset); el.Name != "Offset (mm)" || el.Role != accInputRole || el.Value != "" || !el.Enabled {
		t.Fatalf("numeric edit semantics: %+v", el)
	}
	actions.SetText(reference, "0.0")
	if el := element(reference); el.Name != "Reference (mm)" || el.Value != "0" || el.Enabled || el.Focusable {
		t.Fatalf("disabled number semantics: %+v", el)
	}
	actions.SetText(offset, "-1.")
	item, _ := w.scene.find(offset)
	item.node.value.(Field).Submit()
	w.refresh()
	if el := element(offset); el.Value != "-1." || el.Help == "" {
		t.Fatalf("submit changed editable text or omitted the error: %+v", el)
	}
	screens.controller.Back()
	w.refresh()
	if _, ok := w.accessibleControl(offset); ok {
		t.Fatal("numeric edit remained active behind the leave dialog")
	}
	actions.SetText(offset, "8")
	actions.Invoke("ask-keep")
	if screens.controller.Depth() != 1 {
		t.Fatal("keeping draft did not leave the form")
	}
	open()
	if el := element(offset); el.Value != "-1." {
		t.Fatalf("reopened numeric draft: %+v", el)
	}
	for _, value := range []string{"-1.50", "0", ""} {
		actions.SetText(offset, value)
		actions.Invoke("pane1-do-save")
		state, _ := screens.controller.State(1)
		if el := element(offset); state.Dirty || state.Values["offset"] != value || el.Value != value || el.Help != "" {
			t.Fatalf("save of %q: state %+v, element %+v", value, state, el)
		}
	}
}
