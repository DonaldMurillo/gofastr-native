package desktop

import (
	"image"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowsGPUSecureTextField(t *testing.T) {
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
	open := func() string {
		t.Helper()
		root := screens.controller.Frame(true).Panes[0]
		index := slices.IndexFunc(root.List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Secure text field" })
		if index < 0 {
			t.Fatal("the Gallery row is missing")
		}
		screens.controller.OpenRow(0, index)
		w.refresh()
		frame := screens.controller.Frame(true)
		p := frame.Panes[len(frame.Panes)-1]
		if p.Form == nil || p.Route != "/gallery/secure-text" {
			t.Fatal("the secure form did not open")
		}
		return formFieldKey(p, p.Form.Fields[0])
	}
	field := func(key string) placedNode {
		t.Helper()
		item, ok := w.scene.find(key)
		if !ok || !item.isText() {
			t.Fatalf("field %q is missing", key)
		}
		return item
	}
	key := open()
	actions.Invoke("pane1-do-submit")
	if f := field(key).node.value.(Field); f.Error != "Required." {
		t.Fatal("an empty submit did not show a required-field error")
	}
	w.startInput(key)
	w.preeditChanged(key, "\u732b", 0, 3)
	if got := field(key).displayText(w.text.preedit); got != "•" {
		t.Fatalf("preedit display is %q", got)
	}
	w.commitInput(key, "blue \U0001f3d5", false, "", "")
	item := field(key)
	if got := item.displayText(item.state.edit.value); got != "••••••" || item.clipboardSelection(0, len(item.state.edit.value)) != "" {
		t.Fatal("paint or clipboard exposed the secure input")
	}
	if opts := w.text.composer.OnNewSession(); opts == nil || opts.TextBeforeCaret != "" || opts.TextAfterCaret != "" {
		t.Fatal("the input method received the existing secure value")
	}
	provider := accNewTestProvider(actions)
	provider.Publish(w.scene.accSnapshot())
	object := provider.objs[accID(key, -1)]
	if object == nil || object.el.Name != "Sample text (required)" || !object.el.Password || !object.el.Enabled || !object.el.Focusable ||
		object.el.Value != "" || object.el.Caret != -1 || object.el.Anchor != -1 {
		t.Fatal("the accessibility snapshot is missing password semantics or exposed editor data")
	}
	var flag, property accVariant
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropIsPassword, unsafe.Pointer(&flag))
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropValue, unsafe.Pointer(&property))
	var value uintptr
	if flag != accVarBool(true) || property.VT != 0 || accCbValueValue(unsafe.Pointer(&object.value), unsafe.Pointer(&value)) != accHRNotSupported || value != 0 {
		t.Fatal("the UI Automation provider exposed a password value")
	}
	actions.SetText("pane1-field-note", "draft note")
	screens.controller.Back()
	w.refresh()
	actions.Invoke("ask-keep")
	if _, exists := w.scene.states[key]; exists || screens.controller.Depth() != 1 {
		t.Fatal("the old secure field was retained after closing")
	}
	fresh := open()
	w.commitInput(key, "late input", false, "", "")
	if fresh == key || field(fresh).state.edit.value != "" || field("pane1-field-note").state.edit.value != "draft note" {
		t.Fatal("the note draft did not restore independently of the secure field")
	}
	actions.SetText(fresh, "blue kite")
	actions.Invoke("pane1-do-submit")
	if screens.controller.Frame(true).Status != "Sample received." || field(fresh).state.edit.value != "" {
		t.Fatal("the action did not receive and clear the sample")
	}
}

func TestWindowsGPUSecureTextReadOnlyAndDisabled(t *testing.T) {
	w, _ := newIMETestWindow(t, func() Node {
		return VStack(4,
			TextInput("fixed", Field{Label: "Read-only", ReadOnly: true, secure: true, Change: func(string) { t.Fatal("read-only field was edited") }}),
			TextInput("disabled", Field{Label: "Disabled", Disabled: true, secure: true, Change: func(string) { t.Fatal("disabled field was edited") }}),
		)
	})
	for _, element := range w.scene.accSnapshot().Elements {
		if element.Key != "fixed" && element.Key != "disabled" {
			continue
		}
		readOnly := element.Key == "fixed"
		if !element.Password || element.Enabled != readOnly || element.Focusable != readOnly || element.ReadOnly != readOnly {
			t.Fatalf("unexpected accessibility state for %s", element.Key)
		}
		w.commitInput(element.Key, "sample", false, "", "")
		w.accDefaultActions().SetText(element.Key, "sample")
	}
}
