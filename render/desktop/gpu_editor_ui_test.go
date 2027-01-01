//go:build windows || darwin || linux

package desktop

import (
	"context"
	"encoding/json"
	"image"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

func newIMETestWindow(t *testing.T, build func() Node) (*gpuWindow, func(key string)) {
	t.Helper()
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Title: "IME test", Content: build()}
	})
	mustErr(t, err)
	window.scene.layout(image.Pt(640, 480))
	return window, func(key string) {
		window.scene.focus = key
		window.startInput(key)
	}
}

func focusedBuffer(t *testing.T, w *gpuWindow, key string) *textBuffer {
	t.Helper()
	item, ok := w.scene.find(key)
	mustErrIf(t, !ok || !item.isText(), "field %q is not a text node", key)
	return item.state.edit
}

func TestIMECompositionShowsClauseAndCancels(t *testing.T) {
	value := ""
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	w.preeditChanged("title", "にほんご", 0, 6)
	if w.text.preedit != "にほんご" || w.text.preeditStart != 0 || w.text.preeditEnd != 6 {
		t.Fatalf("preedit state = %q [%d,%d)", w.text.preedit, w.text.preeditStart, w.text.preeditEnd)
	}
	mustErrIf(t, value != "", "composition leaked into the committed value: %q", value)
	w.preeditChanged("title", "", 9, 9)
	if w.text.preedit != "" || w.text.preeditStart != 0 || w.text.preeditEnd != 0 {
		t.Fatalf("cancel left preedit state %q [%d,%d)", w.text.preedit, w.text.preeditStart, w.text.preeditEnd)
	}
}

func TestIMECompositionClampsUntrustedClauseRange(t *testing.T) {
	w, focus := newIMETestWindow(t, func() Node { return TextInput("title", Field{}) })
	focus("title")
	w.preeditChanged("title", "にほん", 9, -4)
	if w.text.preeditStart != 0 || w.text.preeditEnd != 9 {
		t.Fatalf("clause range = [%d,%d), want [0,9)", w.text.preeditStart, w.text.preeditEnd)
	}
	w.preeditChanged("title", "にほん", 8, 2)
	if w.text.preeditStart != 2 || w.text.preeditEnd != 8 {
		t.Fatalf("clause range = [%d,%d), want [2,8)", w.text.preeditStart, w.text.preeditEnd)
	}
}

func TestIMECommitInsertsAtCaret(t *testing.T) {
	value := ""
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	w.commitInput("title", "日本語", false, "", "")
	b := focusedBuffer(t, w, "title")
	mustErrIf(t, value != "日本語" || b.value != "日本語", "committed value = %q", value)
	if start, end := b.selection(); start != end || start != len("日本語") {
		t.Fatalf("caret after commit = [%d,%d)", start, end)
	}
	mustErrIf(t, w.text.key != "title" || w.text.preedit != "", "commit state not retained for the next session")
}

func TestIMECommitReplacesSelection(t *testing.T) {
	value := "hello world"
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	b := focusedBuffer(t, w, "title")
	b.move(6, false)
	b.move(11, true)
	w.commitInput("title", "世界", false, "", "")
	mustErrIf(t, value != "hello 世界", "value = %q", value)
	mustErrIf(t, b.cursor != len("hello 世界") || b.anchor != b.cursor, "caret = %d anchor = %d", b.cursor, b.anchor)
}

func TestIMECommitReplacesSurroundingTextRange(t *testing.T) {
	value := "abcdef"
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	b := focusedBuffer(t, w, "title")
	b.move(3, false)
	w.commitInput("title", "X", true, "ab", "f")
	mustErrIf(t, value != "abXf", "value = %q, want abXf", value)
	mustErrIf(t, b.cursor != len("abX"), "cursor = %d", b.cursor)
}

func TestIMECommitDropsStaleSurroundingRange(t *testing.T) {
	value := "ab"
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	w.commitInput("title", "X", true, "abcdef", "")
	mustErrIf(t, value != "ab", "stale commit changed the value to %q", value)
}

func TestIMECommitIntoMissingFieldIsDropped(t *testing.T) {
	value := "same"
	w, _ := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	w.commitInput("gone", "日本語", false, "", "")
	mustErrIf(t, value != "same", "a commit for a removed field changed the value")
}

func TestIMECommitCleansControlCharacters(t *testing.T) {
	value := ""
	w, focus := newIMETestWindow(t, func() Node {
		return TextInput("title", Field{Value: value, Change: func(next string) { value = next }})
	})
	focus("title")
	w.commitInput("title", "a\r\nb\tc\x00", false, "", "")
	mustErrIf(t, value != "a b c", "single-line commit = %q", value)
}

func TestIMEPreeditFollowsCaretLineOfMultiLineSelection(t *testing.T) {
	for _, test := range []struct {
		name                     string
		line                     string
		start, end, lo, hi, want int
		preedit                  string
	}{
		{name: "caret at line end", line: "hello", start: 5, end: 5, lo: 0, hi: 5, preedit: "に", want: 5},
		{name: "mid-line selection", line: "hello world", start: 2, end: 5, lo: 0, hi: 11, preedit: "世", want: 2},
		{name: "selection spans from an earlier line", line: "abc", start: 0, end: 9, lo: 4, hi: 7, preedit: "世", want: 0},
		{name: "selection starts on this line and continues", line: "abcde", start: 6, end: 9, lo: 4, hi: 9, preedit: "世", want: 2},
		{name: "range past the line is clamped", line: "abc", start: 8, end: 9, lo: 0, hi: 3, preedit: "世", want: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			drawn, at := composedLine(test.line, test.preedit, test.start, test.end, test.lo, test.hi)
			mustErrIf(t, at != test.want, "preedit offset = %d, want %d", at, test.want)
			mustErrIf(t, !strings.HasPrefix(drawn[at:], test.preedit), "drawn line %q does not place the preedit at %d", drawn, at)
		})
	}
}

func TestIMEPreeditRevealsCaret(t *testing.T) {
	value := ""
	w, focus := newIMETestWindow(t, func() Node {
		return VStack(4, TextInput("title", Field{Value: value, Change: func(next string) { value = next }}).Width(120),
			TextArea("body", Field{Value: "a\nb\nc\nd\ne", Change: func(string) {}}).Height(100),
		)
	})
	focus("title")
	w.preeditChanged("title", "abcdefghijklmnopqrstuvwxyz", 0, 0)
	if b := focusedBuffer(t, w, "title"); b.scrollX <= 0 {
		t.Fatalf("horizontal scroll = %d, want the preedit kept visible", b.scrollX)
	}
	focus("body")
	b := focusedBuffer(t, w, "body")
	b.move(len("a\nb\nc\nd\ne"), false)
	w.preeditChanged("body", "にほん", 0, 6)
	mustErrIf(t, b.scrollLine < 1, "vertical scroll = %d, want the composed line scrolled in", b.scrollLine)
}

func TestIMEFocusSwitchRestartsSession(t *testing.T) {
	value := ""
	w, focus := newIMETestWindow(t, func() Node {
		return VStack(4, TextInput("first", Field{Value: value, Change: func(next string) { value = next }}),
			TextInput("second", Field{Value: value, Change: func(next string) { value = next }}),
		)
	})
	focus("first")
	w.preeditChanged("first", "にほん", 0, 6)
	w.confirmInput()
	mustErrIf(t, w.text.key != "" || w.text.preedit != "", "confirm did not reset the input state")
	focus("second")
	if w.text.key != "second" {
		t.Fatalf("session key = %q, want second", w.text.key)
	}
}

func TestReadOnlyAreaRefusesEdits(t *testing.T) {
	const log = "first line\nsecond line"
	w, focus := newIMETestWindow(t, func() Node {
		return TextArea("log", Field{Value: log, ReadOnly: true})
	})
	focus("log")
	item, ok := w.scene.find("log")
	if !ok || !item.focusable() || item.editable() {
		t.Fatalf("found %v, focusable %v, editable %v", ok, item.focusable(), item.editable())
	}
	if opts := w.text.composer.OnNewSession(); opts != nil {
		t.Fatal("an input method session started in a read-only area")
	}
	b := focusedBuffer(t, w, "log")
	b.move(0, false)
	b.move(5, true)
	w.commitInput("log", "typed", false, "", "")
	w.replaceInput(item, 0, len(log), "")
	mustErrIf(t, b.value != log, "value = %q", b.value)
	if start, end := b.selection(); start != 0 || end != 5 {
		t.Fatalf("selection = [%d,%d), want [0,5)", start, end)
	}
}

func TestTextAreaWrapsToItsWidth(t *testing.T) {
	long := strings.Repeat("word ", 60)
	w, focus := newIMETestWindow(t, func() Node {
		return TextArea("log", Field{Value: long + "\nlast", ReadOnly: true}).Height(200)
	})
	focus("log")
	item, _ := w.scene.find("log")
	lines := w.wrappedLines(item)
	mustErrIf(t, lines < 4, "%d lines for a 300-character line in a 640-pixel area", lines)
	b := focusedBuffer(t, w, "log")
	for line := 0; line+1 < lines; line++ {
		lo, hi := b.lineBounds(line)
		if width := text.Advance(b.value[lo:hi], w.fieldFace(item)); width > float64(item.textClip().Dx()) {
			t.Fatalf("line %d is %.0f pixels wide", line, width)
		}
	}
	b.move(0, false)
	down := w.verticalPosition(item, 1)
	if b.line(down) != 1 {
		t.Fatalf("Down went to line %d", b.line(down))
	}
	page := max(1, visibleTextLines(item)-1)
	if got := b.line(w.verticalPosition(item, page)); got != min(lines-1, page) {
		t.Fatalf("a page went to line %d, want %d", got, min(lines-1, page))
	}
}

func TestQueuedAccessibilityEditsApplyInOrder(t *testing.T) {
	value := ""
	w, _ := newIMETestWindow(t, func() Node {
		return TextInput("name", Field{Value: value, Change: func(v string) { value = v }})
	})
	actions := w.accDefaultActions()
	for _, p := range []accPending{
		{verb: "edittext", key: "name", row: 0, end: 0, text: "a"},
		{verb: "edittext", key: "name", row: 1, end: 1, text: "b"},
		{verb: "edittext", key: "name", row: 0, end: -1, text: "hello"},
		{verb: "edittext", key: "name", row: 5, end: 5, text: " world"},
		{verb: "edittext", key: "name", row: 0, end: 1, text: "H"},
	} {
		actions.run(p)
	}
	mustErrIf(t, value != "Hello world", "value = %q, want %q", value, "Hello world")
	const log = "kept"
	r, _ := newIMETestWindow(t, func() Node {
		return TextArea("log", Field{Value: log, ReadOnly: true, Change: func(string) { t.Fatal("a read-only area changed") }})
	})
	r.accDefaultActions().run(accPending{verb: "edittext", key: "log", row: 0, end: -1, text: "x"})
}

func TestGPUScreensNumberFieldEditSaveAndRestore(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	actions := w.accDefaultActions()
	const offset, reference = "pane1-field-offset", "pane1-field-reference"
	open := func() {
		t.Helper()
		item, ok := w.scene.find("pane0-rows")
		mustErrIf(t, !ok, "gallery list is missing")
		item.node.value.(Table).Select(1)
		w.refresh()
	}
	element := func(key string) accElement {
		t.Helper()
		return accFind(t, w.scene.accSnapshot(), key, -1)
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
	mustErrIf(t, screens.controller.Depth() != 1, "keeping draft did not leave the form")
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

func TestGPUSecureTextField(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	actions := w.accDefaultActions()
	open := func() string {
		t.Helper()
		root := screens.controller.Frame(true).Panes[0]
		index := slices.IndexFunc(root.List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Secure text field" })
		mustErrIf(t, index < 0, "the Gallery row is missing")
		screens.controller.OpenRow(0, index)
		w.refresh()
		frame := screens.controller.Frame(true)
		p := frame.Panes[len(frame.Panes)-1]
		mustErrIf(t, p.Form == nil || p.Route != "/gallery/secure-text", "the secure form did not open")
		return formFieldKey(p, p.Form.Fields[0])
	}
	field := func(key string) placedNode {
		t.Helper()
		item, ok := w.scene.find(key)
		mustErrIf(t, !ok || !item.isText(), "field %q is missing", key)
		return item
	}
	key := open()
	actions.Invoke("pane1-do-submit")
	if f := field(key).node.value.(Field); f.Error != "Required." {
		t.Fatal("an empty submit did not show a required-field error")
	}
	actions.SetFocus(key)
	w.startInput(key)
	mustErrIf(t, w.text.key != "" || w.text.composer.OnNewSession != nil, "the secure field prepared an input method session")
	w.preeditChanged(key, "\u732b", 0, 3)
	w.commitInput(key, "stale byte range", true, "", "")
	mustErrIf(t, w.text.preedit != "" || field(key).state.edit.value != "", "the secure field accepted composition input")
	mustErrIf(t, !w.insertSecureInput(key, []rune("blue \U0001f3d5")), "the secure field refused direct characters")
	item := field(key)
	if got := item.displayText(item.state.edit.value); got != "••••••" || item.clipboardSelection(0, len(item.state.edit.value)) != "" {
		t.Fatal("paint or clipboard exposed the secure input")
	}
	snap := w.scene.accSnapshot()
	index := snap.accFindByKey(key, -1)
	mustErrIf(t, index < 0, "the secure field was missing from the accessibility snapshot")
	element := snap.Elements[index]
	mustErrIf(t, element.Name != "Sample text (required)" || !element.Password || !element.Enabled || !element.Focusable ||
		element.Value != "" || element.Caret != -1 || element.Anchor != -1,
		"the accessibility snapshot is missing password semantics or exposed editor data")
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
	mustErrIf(t, w.insertSecureInput(key, []rune("late characters")), "the old form received character input")
	mustErrIf(t, fresh == key || field(fresh).state.edit.value != "" || field("pane1-field-note").state.edit.value != "draft note",
		"the note draft did not restore independently of the secure field")
	actions.SetText(fresh, "blue\r\nkite\x00")
	mustErrIf(t, field(fresh).state.edit.value != "blue kite", "accessible set text did not clean secure input")
	actions.EditText(fresh, 0, 4, "red")
	mustErrIf(t, field(fresh).state.edit.value != "blue kite", "accessible range editing changed a secure field")
	actions.Invoke("pane1-do-submit")
	mustErrIf(t, screens.controller.Frame(true).Status != "Sample received." || field(fresh).state.edit.value != "", "the action did not receive and clear the sample")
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
		mustErrIf(t, !element.Password || element.Enabled != readOnly || element.Focusable != readOnly || element.ReadOnly != readOnly,
			"unexpected accessibility state for %s", element.Key)
		w.scene.request(element.Key)
		mustErrIf(t, w.insertSecureInput(element.Key, []rune("sample")), "a read-only or disabled field accepted direct input")
		w.accDefaultActions().SetText(element.Key, "sample")
	}
	mustErrIf(t, seen != 2, "read-only or disabled node was missing")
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
	mustErrIf(t, w.text.key != "ordinary", "the ordinary field did not prepare a composer")
	w.preeditChanged("ordinary", "old preedit", 0, 11)
	secure = true
	w.refresh()
	mustErrIf(t, w.text.key != "" || w.text.preedit != "", "a text field removed from the scene retained a composer")
	focus("secure")
	mustErrIf(t, w.text.key != "", "focusing a secure field prepared a composer")
}

func TestGPUAdvertisesSharedControls(t *testing.T) {
	var got map[nativeui.Capability]nativeui.Support
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			if command.Hello != nil {
				got = command.Hello.Capabilities
			}
			return gallerynative.Command(payload)
		}}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	screens.view()
	for _, cap := range []nativeui.Capability{
		nativeui.CapabilityNumberField, nativeui.CapabilityRichText, nativeui.CapabilitySecureTextField,
		nativeui.CapabilitySlider, nativeui.CapabilitySectionedList, nativeui.CapabilityGrid,
		nativeui.CapabilityTable, nativeui.CapabilityProgress, nativeui.CapabilityListReorder,
	} {
		if got[cap] != nativeui.SupportAvailable {
			t.Errorf("%s on %s: %q", cap, runtime.GOOS, got[cap])
		}
	}
}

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
		if c.OnNewSession == nil || c.OnNewSession() != nil {
			k.sessions++
		}
		return false, nil
	}
	return k
}

func (k *testKeyboard) frame(w *gpuWindow, chars string, key ebiten.Key, pressed bool) bool {
	k.chars, k.key, k.pressed = []rune(chars), key, pressed
	return w.inputKeys(0)
}

func TestGPUSecureFieldKeyboardLoopSkipsTheInputMethod(t *testing.T) {
	for _, earlier := range []bool{false, true} {
		k := useTestKeyboard(t)
		secret := ""
		w, focus := newIMETestWindow(t, func() Node {
			return VStack(4, TextInput("ordinary", Field{Change: func(string) {}}), TextInput("secure", Field{secure: true, Value: secret, Change: func(value string) { secret = value }}))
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
		mustErrIf(t, !k.frame(w, "blue", 0, false) || secret != "blue", "earlier field %t: typed characters did not reach the secure field", earlier)
		for _, key := range []ebiten.Key{ebiten.KeyBackspace, ebiten.KeyArrowLeft, ebiten.KeyDelete, ebiten.KeyEnd} {
			mustErrIf(t, !k.frame(w, "", key, true), "earlier field %t: %s was not handled", earlier, key)
		}
		mustErrIf(t, secret != "bl", "earlier field %t: editing keys left %q", earlier, secret)
		if k.updates != 0 || k.sessions != 0 || w.text.key != "" {
			t.Fatalf("earlier field %t: the secure field reached the input method: %+v", earlier, *k)
		}
	}
}

func TestGPUScreenShortcuts(t *testing.T) {
	useTestKeyboard(t)
	primary := ebiten.KeyControl
	if runtime.GOOS == "darwin" {
		primary = ebiten.KeyMeta
	}
	shift := false
	gpuKeyboard.pressed = func(key ebiten.Key) bool { return key == primary || key == ebiten.KeyShift && shift }
	gpuKeyboard.appendJustPressed = func(keys []ebiten.Key) []ebiten.Key { return append(keys, ebiten.KeyS) }
	gpuKeyboard.keyName = func(key ebiten.Key) string { return "s" }
	h := openScreens(t)
	h.w.controller.OpenRow(0, 1)
	w, err := newGPUWindow(context.Background(), h.w.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	dispatch := func() bool { return w.handleScreenShortcuts(shortcutChord(shortcutKey)) }
	w.scene.request("tabs")
	mustErrIf(t, dispatch(), "a shortcut ran with focus on the tabs outside both panes")
	w.scene.request("pane0-rows")
	if !dispatch() || len(h.f.Saved) != 0 {
		t.Fatalf("the master pane did not own the chord, saved %v", h.f.Saved)
	}
	w.scene.request("pane1-field-body")
	body, _ := w.scene.find("pane1-field-body")
	body.state.edit.selectAll()
	w.commitInput(body.node.key, "latest draft", false, "", "")
	w.text.preedit = "preedit"
	mustErrIf(t, dispatch(), "a shortcut ran during IME composition")
	w.text.preedit = ""
	w.openMenu = "pane0-more"
	mustErrIf(t, dispatch(), "a shortcut ran with a menu open")
	w.openMenu = ""
	w.openChoice = "choice"
	mustErrIf(t, dispatch(), "a shortcut ran with a choice open")
	w.openChoice = ""
	gpuKeyboard.focused = func() bool { return false }
	mustErrIf(t, dispatch(), "a shortcut ran in a background window")
	gpuKeyboard.focused = func() bool { return true }
	w.keyboard()
	if len(h.f.Saved) != 1 || h.f.Saved[0]["body"] != "latest draft" {
		t.Fatalf("detail shortcut saved %v", h.f.Saved)
	}
	h.w.controller.OpenTab(2)
	w.refresh()
	w.scene.request("pane0-search")
	shift = true
	mustErrIf(t, !dispatch() || h.w.controller.Frame(true).Sheet == nil, "the shifted shortcut did not open the sheet")
	shift = false
	h.w.Alert("An alert above the sheet")
	w.refresh()
	mustErrIf(t, dispatch(), "a shortcut ran behind an alert")
	w.handleKeys(keyEvents{escape: true})
	name, ok := w.scene.find("pane1-field-name")
	mustErrIf(t, !ok, "no name field in the sheet")
	w.commitInput(name.node.key, "Errands", false, "", "")
	if !dispatch() || h.f.Applied["name"] != "Errands" || h.f.Counted != "" {
		t.Fatalf("sheet applied %v, owner counted %q", h.f.Applied, h.f.Counted)
	}
}

func TestGPUFocusedFieldShortcuts(t *testing.T) {
	type result struct {
		actions, draft, clipboard string
		start, end                int
	}
	unchanged := result{"", "draft", "!", 1, 4}
	qAction := unchanged
	if shortcutKey != ebiten.KeyMeta {
		qAction.actions = "Q"
	}
	selectAll := result{"", "draft", "!", 0, 5}
	copyText := result{"", "draft", "raf", 1, 4}
	cut := result{"", "dt", "raf", 1, 1}
	paste := result{"", "d!t", "!", 2, 2}
	for _, tc := range []struct {
		layout string
		key    ebiten.Key
		label  string
		want   result
	}{
		{"Dvorak", ebiten.KeyV, "k", result{"K", "draft", "!", 1, 4}},
		{"AZERTY", ebiten.KeyA, "q", qAction},
		{"Dvorak", ebiten.KeyA, "a", selectAll},
		{"Dvorak", ebiten.KeyI, "c", copyText},
		{"Dvorak", ebiten.KeyB, "x", cut},
		{"Dvorak", ebiten.KeyPeriod, "v", paste},
		{"AZERTY", ebiten.KeyQ, "a", selectAll},
		{"AZERTY", ebiten.KeyC, "c", copyText},
		{"AZERTY", ebiten.KeyX, "x", cut},
		{"AZERTY", ebiten.KeyV, "v", paste},
		{"US", ebiten.KeyA, "a", selectAll},
		{"US", ebiten.KeyC, "c", copyText},
		{"US", ebiten.KeyX, "x", cut},
		{"US", ebiten.KeyV, "v", paste},
	} {
		t.Run(tc.layout+"/"+tc.label, func(t *testing.T) {
			k := useTestKeyboard(t)
			k.key, k.pressed = tc.key, true
			gpuKeyboard.pressed = func(key ebiten.Key) bool { return key == shortcutKey }
			gpuKeyboard.appendJustPressed = func(keys []ebiten.Key) []ebiten.Key { return append(keys, k.key) }
			gpuKeyboard.keyName = func(key ebiten.Key) string {
				mustErrIf(t, key != k.key, "looked up %v, pressed %v", key, k.key)
				return tc.label
			}
			clipboard := "!"
			gpuKeyboard.readClipboard = func() (string, bool) { return clipboard, true }
			gpuKeyboard.writeClipboard = func(s string) bool { clipboard = s; return true }
			draft, actions := "draft", ""
			shortcut := func(focus, dialog string, letter byte, shift bool) bool {
				mustErrIf(t, focus != "body" || dialog != "" || shift, "unexpected shortcut target %q, dialog %q, shift=%t", focus, dialog, shift)
				actions += string(letter)
				return letter == 'K' || letter == 'Q'
			}
			w, err := newGPUWindow(t.Context(), func() View {
				field := TextInput("body", Field{Value: draft, Change: func(s string) { draft = s }})
				return View{Content: field, shortcut: shortcut}
			})
			mustErr(t, err)
			w.scene.layout(image.Pt(640, 480))
			w.scene.request("body")
			w.startInput("body")
			b := focusedBuffer(t, w, "body")
			b.move(1, false)
			b.move(4, true)
			press := func(preedit string, want result) {
				t.Helper()
				w.text.preedit = preedit
				w.keyboard()
				b := focusedBuffer(t, w, "body")
				start, end := b.selection()
				got := result{actions, draft, clipboard, start, end}
				if got != want || b.value != want.draft || w.text.preedit != preedit {
					t.Fatalf("preedit %q: got %+v, buffer %q, preedit %q, want %+v", preedit, got, b.value, w.text.preedit, want)
				}
			}
			press("composing", unchanged)
			press("", tc.want)
		})
	}
}

func TestScreenShortcutHostChords(t *testing.T) {
	useTestKeyboard(t)
	const ctrl, cmd, alt, shift = ebiten.KeyControl, ebiten.KeyMeta, ebiten.KeyAlt, ebiten.KeyShift
	for _, tc := range []struct {
		name    string
		primary ebiten.Key
		held    []ebiten.Key
		label   string
		want    byte
		shift   bool
	}{
		{"control", ctrl, []ebiten.Key{ctrl}, "s", 'S', false},
		{"command", cmd, []ebiten.Key{cmd}, "s", 'S', false},
		{"control shift", ctrl, []ebiten.Key{ctrl, shift}, "S", 'S', true},
		{"command shift", cmd, []ebiten.Key{cmd, shift}, "S", 'S', true},
		{"bare letter", ctrl, nil, "s", 0, false},
		{"control on Mac", cmd, []ebiten.Key{ctrl}, "s", 0, false},
		{"super on Linux", ctrl, []ebiten.Key{cmd}, "s", 0, false},
		{"AltGr", ctrl, []ebiten.Key{ctrl, alt}, "s", 0, false},
		{"option", cmd, []ebiten.Key{cmd, alt}, "s", 0, false},
		{"control command", cmd, []ebiten.Key{ctrl, cmd}, "s", 0, false},
		{"control super", ctrl, []ebiten.Key{ctrl, cmd}, "s", 0, false},
		{"quit", cmd, []ebiten.Key{cmd}, "q", 0, false},
		{"log out", cmd, []ebiten.Key{cmd, shift}, "Q", 0, false},
		{"close", cmd, []ebiten.Key{cmd}, "w", 0, false},
		{"shift W", cmd, []ebiten.Key{cmd, shift}, "w", 'W', true},
		{"control Q", ctrl, []ebiten.Key{ctrl}, "q", 'Q', false},
		{"control W", ctrl, []ebiten.Key{ctrl}, "w", 'W', false},
		{"non-ASCII", cmd, []ebiten.Key{cmd}, "ß", 0, false},
		{"digit", ctrl, []ebiten.Key{ctrl}, "1", 0, false},
		{"no layout name", cmd, []ebiten.Key{cmd}, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gpuKeyboard.pressed = func(key ebiten.Key) bool { return slices.Contains(tc.held, key) }
			gpuKeyboard.appendJustPressed = func(keys []ebiten.Key) []ebiten.Key { return append(keys, ebiten.KeyD) }
			gpuKeyboard.keyName = func(key ebiten.Key) string {
				mustErrIf(t, key != ebiten.KeyD, "looked up %v instead of the pressed key", key)
				return tc.label
			}
			if letter, shifted := shortcutChord(tc.primary); letter != tc.want || shifted != tc.shift {
				t.Fatalf("got %q shift=%t, want %q shift=%t", letter, shifted, tc.want, tc.shift)
			}
		})
	}
}

func TestGPUShortcutKeyPress(t *testing.T) {
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyControlLeft, ebiten.KeyS, ebiten.KeyShiftRight}); !ok || key != ebiten.KeyS {
		t.Fatalf("Ctrl+Shift+S resolved to %v, %t", key, ok)
	}
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyControl, ebiten.KeyShift, ebiten.KeyS}); !ok || key != ebiten.KeyS {
		t.Fatalf("generic Ctrl+Shift+S resolved to %v, %t", key, ok)
	}
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyMetaRight, ebiten.KeyS, ebiten.KeyShiftLeft}); !ok || key != ebiten.KeyS {
		t.Fatalf("Command+Shift+S resolved to %v, %t", key, ok)
	}
	if key, ok := singleShortcutKey([]ebiten.Key{ebiten.KeyControl, ebiten.KeyAlt, ebiten.KeyS}); !ok || key != ebiten.KeyS {
		t.Fatalf("generic Ctrl+Alt+S resolved to %v, %t", key, ok)
	}
	for _, keys := range [][]ebiten.Key{
		nil,
		{ebiten.KeyControlLeft},
		{ebiten.KeyShift},
		{ebiten.KeyAlt},
		{ebiten.KeyS, ebiten.KeyTab},
		{ebiten.KeyS, ebiten.KeyN},
	} {
		if _, ok := singleShortcutKey(keys); ok {
			t.Errorf("resolved concurrent input %v to a shortcut", keys)
		}
	}
}

func advance(value string, face *text.GoTextFace) int { return int(text.Advance(value, face)) }

func TestFieldsUseTheProportionalFace(t *testing.T) {
	value := "Wiiiiw lily MMMM"
	w, focus := newIMETestWindow(t, func() Node {
		return VStack(8, TextInput("title", Field{Value: value, Change: func(next string) { value = next }}), TextInput("code", Field{Value: value, Mono: true, Change: func(string) {}}))
	})
	body, mono := w.theme.body, w.theme.mono
	mustErrIf(t, advance("iiii", body) >= advance("WWWW", body), "the UI face is not proportional")
	focus("title")
	item, _ := w.scene.find("title")
	clip := item.textClip()
	b := item.state.edit
	for _, pos := range []int{0, 1, 6, len(value)} {
		b.move(pos, false)
		if got, want := w.caret(item).X, clip.Min.X+advance(value[:pos], body); got != want {
			t.Errorf("caret after %q at x=%d, want %d", value[:pos], got, want)
		}
	}
	for i := range len(value) {
		left, right := advance(value[:i], body), advance(value[:i+1], body)
		if right-left < 4 {
			continue
		}
		y := clip.Min.Y + textLineHeight/2
		if got := w.textPosition(item, image.Pt(clip.Min.X+left+1, y)); got != i {
			t.Errorf("click at the left of %q = %d, want %d", value[i:i+1], got, i)
		}
		if got := w.textPosition(item, image.Pt(clip.Min.X+right-1, y)); got != i+1 {
			t.Errorf("click at the right of %q = %d, want %d", value[i:i+1], got, i+1)
		}
	}
	mid := strings.Index(value, "lily") + 2
	x := clip.Min.X + advance(value[:mid], body)
	if got := w.textPosition(item, image.Pt(x, clip.Min.Y+5)); got != mid {
		t.Errorf("click in the middle of %q = %d, want %d", value, got, mid)
	}
	w.button(image.Pt(x, clip.Min.Y+5), true, true)
	w.button(image.Pt(clip.Max.X+20, clip.Min.Y+5), true, false)
	w.button(image.Pt(clip.Max.X+20, clip.Min.Y+5), false, false)
	item, _ = w.scene.find("title")
	if start, end := item.state.edit.selection(); start != mid || end != len(value) {
		t.Errorf("drag selected [%d,%d), want [%d,%d)", start, end, mid, len(value))
	}
	code, _ := w.scene.find("code")
	code.state.edit.move(6, false)
	if got, want := w.caret(code).X, code.textClip().Min.X+advance(value[:6], mono); got != want {
		t.Errorf("Mono caret at x=%d, want %d", got, want)
	}
	mustErrLogIf(t, w.fieldFace(code) != mono || w.fieldPaintFace(item) != w.paintTheme.body, "the faces were not chosen by Mono")
}

func TestFieldScrollsAndPlacesTheIMEByProportionalWidth(t *testing.T) {
	value := strings.Repeat("W", 60) + strings.Repeat("i", 20)
	w, focus := newIMETestWindow(t, func() Node {
		return HStack(0, TextInput("title", Field{Value: value, Change: func(next string) { value = next }}).Width(300), Node{})
	})
	focus("title")
	item, _ := w.scene.find("title")
	clip := item.textClip()
	b := item.state.edit
	b.move(len(value), false)
	w.keepCaret(item)
	width := clip.Dx() - 2
	if want := advance(value, w.theme.body) - width; b.scrollX != want {
		t.Fatalf("scrolled to %d, want %d to show the caret at the right edge", b.scrollX, want)
	}
	if caret := w.caret(item); caret.X != clip.Min.X+width {
		t.Fatalf("caret at x=%d, want the right edge %d", caret.X, clip.Min.X+width)
	}
	b.move(0, false)
	w.keepCaret(item)
	mustErrIf(t, b.scrollX != 0, "scrolled to %d at the start", b.scrollX)
	w.deviceScale = 2
	b.move(10, false)
	w.keepCaret(item)
	options := w.text.composer.OnNewSession()
	want := w.deviceScale.rect(image.Rectangle{Min: w.caret(item), Max: w.caret(item).Add(image.Pt(2, textLineHeight))})
	mustErrIf(t, options == nil || options.CaretBounds != want, "IME caret bounds %+v, want %v", options, want)
	if got := w.caret(item).X; got != clip.Min.X+advance(value[:10], w.theme.body) {
		t.Fatalf("caret at x=%d", got)
	}
}

func TestIconButtonTooltip(t *testing.T) {
	w, err := newGPUWindow(t.Context(), func() View {
		return View{Content: VStack(8, HStack(8, PushButton("share", Button{Label: "Share", Icon: IconShare, Press: func() {}}).Width(iconButtonWidth),
			PushButton("plain", Button{Label: "Plain", Press: func() {}}), Node{},
			PushButton("edge", Button{Label: "A long label at the edge", Icon: IconInfo, Press: func() {}}).Width(iconButtonWidth)),
			Node{},
		)}
	})
	mustErr(t, err)
	size := image.Pt(640, 480)
	w.scene.layout(size)
	share, _ := w.scene.find("share")
	at := share.controlBox().Min.Add(image.Pt(5, 5))
	now := time.Now()
	w.hover(share, at, false, now)
	if _, _, ok := w.tooltip(now.Add(tooltipDelay / 2)); ok {
		t.Fatal("the tooltip showed before its delay")
	}
	label, box, ok := w.tooltip(now.Add(tooltipDelay))
	mustErrIf(t, !ok || label != "Share", "tooltip %q, %v", label, ok)
	if control := share.controlBox(); box.Min.Y <= control.Max.Y || box.Dx() <= advance("Share", w.theme.body) {
		t.Fatalf("tooltip %v does not fit its label below %v", box, control)
	}
	select {
	case <-w.tooltipWake:
	case <-time.After(5 * tooltipDelay):
		t.Fatal("no frame was asked for when the tooltip was due")
	}
	w.hover(share, at.Add(image.Pt(3, 3)), false, now.Add(tooltipDelay))
	if _, _, ok := w.tooltip(now.Add(tooltipDelay)); !ok {
		t.Fatal("moving within the button restarted the tooltip")
	}
	w.hover(share, at, true, now.Add(tooltipDelay))
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("the tooltip stayed after a press")
	}
	plain, _ := w.scene.find("plain")
	w.hover(plain, plain.controlBox().Min.Add(image.Pt(5, 5)), false, now)
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("a text button showed a tooltip")
	}
	edge, _ := w.scene.find("edge")
	w.hover(edge, edge.controlBox().Min.Add(image.Pt(5, 5)), false, now)
	if _, box, ok := w.tooltip(now.Add(tooltipDelay)); !ok || box.Max.X > size.X || box.Min.X < 0 {
		t.Fatalf("edge tooltip %v leaves the %v window", box, size)
	}
	w.hover(placedNode{}, image.Pt(1, 470), false, now)
	if _, _, ok := w.tooltip(now.Add(2 * tooltipDelay)); ok {
		t.Fatal("a tooltip showed over nothing")
	}
}

func TestUpAndDownKeepTheCaretsXInProportionalText(t *testing.T) {
	value := "Milk and illicit lilies\nWi\nWWW mmm iii"
	w, focus := newIMETestWindow(t, func() Node {
		return TextArea("body", Field{Value: value, Change: func(next string) { value = next }}).Height(200)
	})
	focus("body")
	item, _ := w.scene.find("body")
	b := item.state.edit
	body := w.theme.body
	third := strings.LastIndex(value, "\n") + 1
	b.move(third+len("WWW mmm"), false)
	goal := text.Advance("WWW mmm", body)
	up := func() {
		pos := w.verticalPosition(item, -1)
		kept := b.goalX
		b.move(pos, false)
		b.goalX, b.keepGoal = kept, true
	}
	up()
	if want := len("Milk and illicit lilies\nWi"); b.cursor != want {
		t.Fatalf("Up into the short line put the caret at %d, want its end %d", b.cursor, want)
	}
	up()
	got := text.Advance(value[:b.cursor], body)
	for _, stop := range b.stops {
		if stop > len("Milk and illicit lilies") {
			break
		}
		if d := text.Advance(value[:stop], body) - goal; d*d < (got-goal)*(got-goal) {
			t.Fatalf("Up put the caret at %d (x=%.1f), but %d is nearer x=%.1f", b.cursor, got, stop, goal)
		}
	}
	mustErrIf(t, b.cursor == len("Milk an"), "Up kept the character column instead of the x position")
	b.move(0, false)
	mustErrIf(t, b.keepGoal, "a move kept the vertical goal")
	b.move(third+len("WWW mmm"), false)
	up()
	b.selectAll()
	mustErrIf(t, b.keepGoal, "Select All kept the vertical goal")
	up()
	want := w.stopNear(item, 1, text.Advance("WWW mmm iii", body))
	mustErrIf(t, b.cursor != want, "Up after Select All put the caret at %d, want %d", b.cursor, want)
}

func TestSingleLineInputCentersItsText(t *testing.T) {
	var s scene
	mustErr(t, s.set(VStack(8, TextInput("title", Field{Label: "Title", Change: func(string) {}}), TextArea("body", Field{Label: "Body", Change: func(string) {}}).Height(140))))
	s.layout(image.Pt(600, 400))
	input, _ := s.find("title")
	edit, clip := input.editBox(), input.textClip()
	if above, below := clip.Min.Y-edit.Min.Y, edit.Max.Y-clip.Max.Y; clip.Dy() != textLineHeight || above-below > 1 || below-above > 1 {
		t.Fatalf("input text line %v is not centered in its box %v", clip, edit)
	}
	area, _ := s.find("body")
	if got, want := area.textClip().Min.Y, area.editBox().Min.Y+4; got != want {
		t.Fatalf("text area starts its text at %d, want the top of the box at %d", got, want)
	}
}

func TestDialogRoutesDismissConfirmAndContainment(t *testing.T) {
	confirming := true
	confirms, cancels, news := 0, 0, 0
	view := func() View {
		content := VStack(8, PushButton("new", Button{Label: "New", Press: func() { news++ }}), PushButton("delete", Button{Label: "Delete", Press: func() {}})).Padding(10)
		if confirming {
			content = DialogLayer("confirm", Dialog{
				Title: "Delete note", Content: Text("Delete this note?"),
				Confirm: "Delete", Cancel: "Keep",
				OnConfirm: func() { confirms++; confirming = false },
				OnCancel:  func() { cancels++; confirming = false },
			}, content)
		}
		return View{Title: "Dialog routing", Content: content}
	}
	window, err := newGPUWindow(t.Context(), view)
	mustErr(t, err)
	size := image.Pt(720, 400)
	window.scene.layout(size)
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	if window.scene.focus != "confirm-cancel" {
		t.Fatalf("focus = %q, want the dialog cancel button", window.scene.focus)
	}
	button, _ := window.scene.find("new")
	window.click(center(button.controlBox()))
	mustErrIf(t, news != 0 || cancels != 1 || confirming, "modal click produced news=%d cancels=%d open=%v", news, cancels, confirming)
	if window.scene.focus != "delete" && window.scene.focus != "new" {
		t.Fatalf("focus = %q, want it restored to the base layer", window.scene.focus)
	}
	if _, open := window.scene.topDialog(); open {
		t.Fatal("the dialog survived its cancel callback")
	}
	confirming = true
	window.refresh()
	window.handleKeys(keyEvents{escape: true})
	mustErrIf(t, cancels != 2 || confirming, "escape produced cancels=%d open=%v", cancels, confirming)
	confirming = true
	window.refresh()
	window.handleKeys(keyEvents{tab: true})
	if window.scene.focus != "confirm-confirm" {
		t.Fatalf("Tab moved to %q, want the confirm button", window.scene.focus)
	}
	window.handleKeys(keyEvents{tab: true})
	if window.scene.focus != "confirm-cancel" {
		t.Fatalf("Tab wrapped to %q, want the cancel button", window.scene.focus)
	}
	window.handleKeys(keyEvents{tab: true, shift: true})
	if window.scene.focus != "confirm-confirm" {
		t.Fatalf("Shift-Tab moved to %q", window.scene.focus)
	}
	window.handleKeys(keyEvents{enter: true})
	mustErrIf(t, confirms != 1 || confirming, "enter confirmed %d times, open=%v", confirms, confirming)
	if window.scene.focus == "" || window.scene.focus == "confirm-confirm" {
		t.Fatalf("focus = %q, want restoration to the base layer", window.scene.focus)
	}
}

func TestDialogTextInputTakesContainedFocus(t *testing.T) {
	typed := ""
	confirming := true
	view := func() View {
		content := VStack(8, PushButton("delete", Button{Label: "Delete", Press: func() {}})).Padding(10)
		if confirming {
			content = DialogLayer("rename", Dialog{
				Title: "Rename note",
				Content: VStack(6, TextInput("name", Field{
					Label: "Name", Placeholder: "New name",
					Change: func(value string) { typed = value },
				})),
				Confirm: "Rename", Cancel: "Cancel",
				OnConfirm: func() { confirming = false },
				OnCancel:  func() { confirming = false },
			}, content)
		}
		return View{Title: "Dialog field", Content: content}
	}
	window, err := newGPUWindow(t.Context(), view)
	mustErr(t, err)
	window.scene.layout(image.Pt(720, 400))
	if window.scene.focus != "name" {
		t.Fatalf("focus = %q, want the dialog text field", window.scene.focus)
	}
	window.handleKeys(keyEvents{tab: true})
	if window.scene.focus != "rename-cancel" {
		t.Fatalf("Tab moved to %q, want the cancel button", window.scene.focus)
	}
	window.handleKeys(keyEvents{escape: true})
	mustErrIf(t, confirming, "Escape did not close the dialog")
	if window.scene.focus != "delete" {
		t.Fatalf("focus = %q, want the delete button restored", window.scene.focus)
	}
	mustErrIf(t, typed != "", "the field reported text without input")
}

func TestStackDialogBlocksLaterSiblings(t *testing.T) {
	var pressed, dismissed bool
	window, err := newGPUWindow(t.Context(), func() View {
		return View{Content: HStack(8, DialogLayer("dialog", Dialog{OnCancel: func() { dismissed = true }}, Text("Background")),
			PushButton("outside", Button{Label: "Outside", Press: func() { pressed = true }}),
		)}
	})
	mustErr(t, err)
	size := image.Pt(720, 400)
	window.scene.layout(size)
	dialog, _ := window.scene.topDialog()
	mustErrIf(t, dialog.box != (image.Rectangle{Max: size}), "dialog overlay = %v, want the entire window", dialog.box)
	button, _ := window.scene.find("outside")
	box := button.controlBox()
	window.click(box.Min.Add(box.Size().Div(2)))
	mustErrIf(t, pressed || !dismissed, "outside click pressed=%v, dismissed=%v", pressed, dismissed)
}

func TestMenuRoutesClicksAndKeys(t *testing.T) {
	var log []string
	view := func() View {
		return View{Title: "Menu routing", Content: VStack(8, MenuButton("actions", Menu{
			Label: "Actions",
			Items: []MenuItem{
				{Label: "Rename", Action: func() { log = append(log, "rename") }},
				{},
				{Label: "Blocked", Disabled: true, Action: func() { log = append(log, "blocked") }},
				{Label: "Delete", Action: func() { log = append(log, "delete") }},
			},
		})).Padding(10)}
	}
	window, err := newGPUWindow(t.Context(), view)
	mustErr(t, err)
	window.scene.layout(image.Pt(720, 400))
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	button, _ := window.scene.find("actions")
	window.click(center(button.controlBox()))
	if window.openMenu != "actions" || window.scene.focus != "actions" {
		t.Fatalf("open menu = %q focus = %q", window.openMenu, window.scene.focus)
	}
	item, _ := window.scene.find("actions")
	if item.state.menu != 0 {
		t.Fatalf("highlight = %d, want the first enabled entry", item.state.menu)
	}
	window.handleKeys(keyEvents{down: true})
	if item.state.menu != 3 {
		t.Fatalf("ArrowDown highlighted %d, want 3 (skip separator and disabled)", item.state.menu)
	}
	window.handleKeys(keyEvents{down: true})
	if item.state.menu != 0 {
		t.Fatalf("wrap highlight = %d, want 0", item.state.menu)
	}
	window.handleKeys(keyEvents{enter: true})
	if len(log) != 1 || log[0] != "rename" || window.openMenu != "" {
		t.Fatalf("enter picked %v with menu %q", log, window.openMenu)
	}
	window.click(center(button.controlBox()))
	window.handleKeys(keyEvents{escape: true})
	mustErrIf(t, window.openMenu != "" || len(log) != 1, "Escape did not close the menu without an action")
	window.click(center(button.controlBox()))
	window.click(center(button.menuBox(1)))
	mustErrIf(t, window.openMenu != "" || len(log) != 1, "clicking the separator ran an action")
	window.click(center(button.controlBox()))
	window.click(center(button.menuBox(2)))
	mustErrIf(t, len(log) != 1 || window.openMenu != "", "the disabled entry ran its action")
	window.handleKeys(keyEvents{enter: true})
	mustErrIf(t, window.openMenu != "actions", "Enter on the focused menu button did not open it")
	window.click(center(button.menuBox(3)))
	mustErrIf(t, len(log) != 2 || log[1] != "delete", "click picked %v", log)
}

func TestTabStripRoutesClicksAndKeys(t *testing.T) {
	selected, changes := 1, 0
	view := func() View {
		return View{Title: "Tabs routing", Content: TabStrip("tabs", Tabs{Labels: []string{"Inbox", "Drafts", "Archive"}, Selected: selected,
			Change: func(index int) { selected, changes = index, changes+1 }},
			Text("panel")).Padding(10)}
	}
	window, err := newGPUWindow(t.Context(), view)
	mustErr(t, err)
	window.scene.layout(image.Pt(720, 400))
	strip, _ := window.scene.find("tabs")
	center := func(r image.Rectangle) image.Point { return r.Min.Add(r.Size().Div(2)) }
	window.click(center(tabSegment(strip, 2)))
	if selected != 2 || changes != 1 || window.scene.focus != "tabs" {
		t.Fatalf("click moved selection to %d with %d changes and focus %q", selected, changes, window.scene.focus)
	}
	strip, _ = window.scene.find("tabs")
	window.click(center(tabSegment(strip, 2)))
	mustErrIf(t, changes != 1, "re-selecting the active tab fired Change again")
	window.handleKeys(keyEvents{left: true})
	mustErrIf(t, selected != 1 || changes != 2, "ArrowLeft selected %d with %d changes", selected, changes)
	window.handleKeys(keyEvents{home: true})
	mustErrIf(t, selected != 0, "Home selected %d", selected)
	window.handleKeys(keyEvents{left: true})
	mustErrIf(t, selected != 0 || changes != 3, "ArrowLeft past the first tab moved the selection")
	window.handleKeys(keyEvents{end: true})
	mustErrIf(t, selected != 2, "End selected %d", selected)
	window.handleKeys(keyEvents{enter: true})
	mustErrIf(t, changes != 4, "Enter on the active tab fired an extra change")
	window.handleKeys(keyEvents{up: true})
	mustErrIf(t, changes != 4, "an unhandled key changed the selection")
}

func TestCloseRequestGoesThroughTheView(t *testing.T) {
	mustErrIf(t, !(&gpuWindow{}).closeRequested(true), "a view without Close kept the window open")
	asked := 0
	w := &gpuWindow{current: View{Close: func(func()) { asked++ }}}
	mustErrIf(t, w.closeRequested(true) || w.closeRequested(false) || asked != 1, "a view that keeps the window open: closed, or asked %d times", asked)
	w = &gpuWindow{current: View{Close: func(close func()) { close() }}}
	mustErrIf(t, !w.closeRequested(true), "a view that lets the window close kept it open")
}
