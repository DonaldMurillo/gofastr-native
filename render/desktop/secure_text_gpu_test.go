//go:build windows || darwin || linux

package desktop

import (
	"encoding/json"
	"image"
	"maps"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
)

func TestGPUSecureTextField(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	renderer := screensRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
	screens.controller = nativeframe.NewController(renderer, app, screens, inline)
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
	actions.SetFocus(key)
	w.startInput(key)
	if w.text.key != "" || w.text.composer.OnNewSession != nil {
		t.Fatal("the secure field prepared an input method session")
	}
	w.preeditChanged(key, "\u732b", 0, 3)
	w.commitInput(key, "stale byte range", true, "", "")
	if w.text.preedit != "" || field(key).state.edit.value != "" {
		t.Fatal("the secure field accepted composition input")
	}
	if !w.insertSecureInput(key, []rune("blue \U0001f3d5")) {
		t.Fatal("the secure field refused direct characters")
	}
	item := field(key)
	if got := item.displayText(item.state.edit.value); got != "••••••" || item.clipboardSelection(0, len(item.state.edit.value)) != "" {
		t.Fatal("paint or clipboard exposed the secure input")
	}
	snap := w.scene.accSnapshot()
	index := snap.accFindByKey(key, -1)
	if index < 0 {
		t.Fatal("the secure field was missing from the accessibility snapshot")
	}
	element := snap.Elements[index]
	if element.Name != "Sample text (required)" || !element.Password || !element.Enabled || !element.Focusable ||
		element.Value != "" || element.Caret != -1 || element.Anchor != -1 {
		t.Fatal("the accessibility snapshot is missing password semantics or exposed editor data")
	}
	actions.SetText("pane1-field-note", "draft note")
	screens.controller.Back()
	w.refresh()
	actions.Invoke("ask-keep")
	if _, exists := w.scene.states[key]; exists || screens.controller.Depth() != 1 {
		t.Fatal("the old secure field was retained after closing")
	}
	fresh := open()
	actions.SetFocus(fresh)
	w.commitInput(key, "late input", false, "", "")
	if w.insertSecureInput(key, []rune("late characters")) {
		t.Fatal("the old form received character input")
	}
	if fresh == key || field(fresh).state.edit.value != "" || field("pane1-field-note").state.edit.value != "draft note" {
		t.Fatal("the note draft did not restore independently of the secure field")
	}
	actions.SetText(fresh, "blue\r\nkite\x00")
	if field(fresh).state.edit.value != "blue kite" {
		t.Fatal("accessible set text did not clean secure input")
	}
	actions.EditText(fresh, 0, 4, "red")
	if field(fresh).state.edit.value != "blue kite" {
		t.Fatal("accessible range editing changed a secure field")
	}
	actions.Invoke("pane1-do-submit")
	if screens.controller.Frame(true).Status != "Sample received." || field(fresh).state.edit.value != "" {
		t.Fatal("the action did not receive and clear the sample")
	}
}

func TestGPUSecureTextReadOnlyAndDisabled(t *testing.T) {
	pane := nativeframe.PaneView{Key: "sample", Form: &nativeframe.FormView{Fields: []nativeframe.FieldView{
		{Key: "fixed", Label: "Read-only", Kind: nativeui.FieldSecureText, ReadOnly: true},
		{Key: "disabled", Label: "Disabled", Kind: nativeui.FieldSecureText, Disabled: true},
	}}}
	fixed, disabled := formFieldKey(pane, pane.Form.Fields[0]), formFieldKey(pane, pane.Form.Fields[1])
	screens := &screens{}
	w, _ := newIMETestWindow(t, func() Node { return VStack(4, screens.formNodes(pane, false)...) })
	seen := 0
	for _, element := range w.scene.accSnapshot().Elements {
		if element.Key != fixed && element.Key != disabled {
			continue
		}
		seen++
		readOnly := element.Key == fixed
		if !element.Password || element.Enabled != readOnly || element.Focusable != readOnly || element.ReadOnly != readOnly {
			t.Fatalf("unexpected accessibility state for %s", element.Key)
		}
		w.scene.request(element.Key)
		if w.insertSecureInput(element.Key, []rune("sample")) {
			t.Fatal("a read-only or disabled field accepted direct input")
		}
		w.accDefaultActions().SetText(element.Key, "sample")
	}
	if seen != 2 {
		t.Fatal("read-only or disabled node was missing")
	}
}

func TestGPUSecureFieldDoesNotKeepAnEarlierComposer(t *testing.T) {
	secure := false
	w, focus := newIMETestWindow(t, func() Node {
		if secure {
			return TextInput("secure", Field{secure: true, Change: func(string) {}})
		}
		return TextInput("ordinary", Field{Change: func(string) {}})
	})
	focus("ordinary")
	if w.text.key != "ordinary" {
		t.Fatal("the ordinary field did not prepare a composer")
	}
	w.preeditChanged("ordinary", "old preedit", 0, 11)
	secure = true
	w.refresh()
	if w.text.key != "" || w.text.preedit != "" {
		t.Fatal("a text field removed from the scene retained a composer")
	}
	focus("secure")
	if w.text.key != "" {
		t.Fatal("focusing a secure field prepared a composer")
	}
}

func TestGPUSecureTextCapabilityIsWindowsOnly(t *testing.T) {
	got := false
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Hello != nil {
				got = command.Hello.Capabilities[nativeui.CapabilitySecureTextField] == nativeui.SupportAvailable
			}
			return gallerynative.Command(payload)
		}}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	screens.view()
	if got != (runtime.GOOS == "windows") {
		t.Fatalf("secure-text-field capability on %s: %t", runtime.GOOS, got)
	}
}

// testKeyboard stands in for the keyboard and the input method while
// inputKeys runs. updates counts composer updates. sessions counts the
// updates whose composer would open an input-method session.
type testKeyboard struct {
	chars             []rune
	key               ebiten.Key
	pressed           bool
	updates, sessions int
}

func useTestKeyboard(t *testing.T) *testKeyboard {
	t.Helper()
	saved := gpuKeyboard
	t.Cleanup(func() { gpuKeyboard = saved })
	k := &testKeyboard{}
	gpuKeyboard.focused = func() bool { return true }
	gpuKeyboard.chars = func(chars []rune) []rune { return append(chars, k.chars...) }
	gpuKeyboard.justPressed = func(key ebiten.Key) bool { return k.pressed && key == k.key }
	gpuKeyboard.pressed = func(ebiten.Key) bool { return false }
	gpuKeyboard.update = func(c *textinput.Composer) (bool, error) {
		k.updates++
		// A composer without OnNewSession still starts a session with
		// default options, so it counts as one too.
		if c.OnNewSession == nil || c.OnNewSession() != nil {
			k.sessions++
		}
		return false, nil
	}
	return k
}

// frame runs one keyboard frame with chars typed or key just pressed.
func (k *testKeyboard) frame(w *gpuWindow, chars string, key ebiten.Key, pressed bool) bool {
	k.chars, k.key, k.pressed = []rune(chars), key, pressed
	return w.inputKeys(0)
}

func TestGPUSecureFieldKeyboardLoopSkipsTheInputMethod(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		k := useTestKeyboard(t)
		secret := ""
		w, focus := newIMETestWindow(t, func() Node {
			return VStack(4,
				TextInput("ordinary", Field{Change: func(string) {}}),
				TextInput("secure", Field{secure: true, Value: secret, Change: func(value string) { secret = value }}))
		})
		if earlier {
			focus("ordinary")
			k.frame(w, "", 0, false)
			if w.text.key != "ordinary" || k.updates != 1 || k.sessions != 1 {
				t.Fatalf("the ordinary field did not update its composer: %+v", *k)
			}
			k.updates, k.sessions = 0, 0
		}
		focus("secure")
		if !k.frame(w, "blue", 0, false) || secret != "blue" {
			t.Fatalf("earlier field %t: typed characters did not reach the secure field", earlier)
		}
		for _, key := range []ebiten.Key{ebiten.KeyBackspace, ebiten.KeyArrowLeft, ebiten.KeyDelete, ebiten.KeyEnd} {
			if !k.frame(w, "", key, true) {
				t.Fatalf("earlier field %t: %s was not handled", earlier, key)
			}
		}
		if secret != "bl" {
			t.Fatalf("earlier field %t: editing keys left %q", earlier, secret)
		}
		if k.updates != 0 || k.sessions != 0 || w.text.key != "" {
			t.Fatalf("earlier field %t: the secure field reached the input method: %+v", earlier, *k)
		}
	}
}
