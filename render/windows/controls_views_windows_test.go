package windows

import (
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func TestProgressNativeControlKeepsFocusAndExposesRange(t *testing.T) {
	usePrivateTestDesktop(t)
	f := framefixture.New(t)
	f.First = "/progress"
	w := openTestWindow(t, appOf(f))
	p := w.panes[0]
	showWindow.Call(w.hwnd, 1)
	setFocus.Call(p.primary.hwnd)
	mustErrIf(t, focused() != p.primary.hwnd || !shown(p.progressBar) || windowText(p.progressLabel) != "Files copied", "initial progress control or button focus is missing")
	bar, paneKey := p.progressBar, p.view.Key
	if style, _, _ := getWindowLong.Call(bar, ^uintptr(15)); style&wsTabStop != 0 {
		t.Fatal("the progress bar is in the tab order")
	}
	check := func(value int32) {
		t.Helper()
		const pbmGetPos = 0x0408
		mustErrIf(t, p.view.Key != paneKey || p.progressBar != bar || focused() != p.primary.hwnd || int32(send(bar, pbmGetPos, 0, 0)) != value,
			"progress update changed pane, control or focus, or failed to set value %d", value)
		checkControlUIA(t, w, bar, func(el *uiaObject) error {
			name, err := el.string(uiaName)
			if err != nil {
				return err
			}
			kind, err := el.number(uiaControlType)
			if err != nil {
				return err
			}
			if name != "Files copied" || kind != 50012 {
				return fmt.Errorf("UI Automation progress name %q and control type %d", name, kind)
			}
			rangeValue, err := el.pattern(10003)
			if err != nil {
				return err
			}
			defer rangeValue.call(uiaRelease)
			var current, max, min float64
			for method, result := range map[int]*float64{4: &current, 6: &max, 7: &min} {
				if err := rangeValue.call(method, uintptr(unsafe.Pointer(result))); err != nil {
					return err
				}
			}
			readOnly, err := rangeValue.number(5)
			if err != nil {
				return err
			}
			if current != float64(value) || min != 0 || max != 8 || readOnly == 0 {
				return fmt.Errorf("UI Automation range [%v, %v], value %v, read-only %d", min, max, current, readOnly)
			}
			return nil
		})
	}
	check(0)
	click(w, w.hwnd, p.primary)
	pump(t, w)
	check(1)
	f.SetProgress(8)
	waitFor(t, w, func() bool { return p.view.Progress.Value == 8 })
	check(8)
}

func TestWindowRichTextFormatsWrapsAndUpdates(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	w := openTestWindow(t, app)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	showWindow.Call(w.hwnd, 4)
	p := w.panes[0]
	hwnd := p.richText
	if hwnd == 0 || !shown(hwnd) || shown(p.text) || p.view.RichText == nil || p.view.Route != "/gallery/rich-text" {
		t.Fatalf("rich text pane did not open: %+v", p.view)
	}
	normalized := func(text string) string {
		return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}
	read := func(want string) {
		t.Helper()
		if got := normalized(windowText(hwnd)); got != want {
			t.Fatalf("native text = %q, want %q", got, want)
		}
	}
	read(p.view.RichText.PlainText())
	setFocus.Call(hwnd)
	mustErrIf(t, focused() != hwnd, "could not focus the rich text control")
	selection := richRange{start: 1, end: 3}
	sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&selection))
	send(hwnd, 0x0102, 'x', 1)
	read(p.view.RichText.PlainText())
	w.controller.Action(0, "update")
	pump(t, w)
	var after richRange
	sendPtr(hwnd, richGetSelection, 0, unsafe.Pointer(&after))
	if focused() != hwnd || after != selection || !strings.Contains(p.view.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("refresh lost focus or selection, or omitted the update: %#x %+v %+v", focused(), after, p.view)
	}
	read(p.view.RichText.PlainText())
	// A literal RTF prefix, a supplementary character and a line break
	// precede the bold run. Rich Edit indexes the run in UTF-16.
	const prefix = "{\\rtf1\\ansi literal} 🌳\n"
	rich := nativeui.RichText{{Text: prefix}, {Text: "Bold", Bold: true}, {Text: strings.Repeat(" long word", 12)}}
	frame := w.frame
	frame.Panes = slices.Clone(frame.Panes)
	frame.Panes[0].RichText = rich
	w.show(frame)
	read(rich.PlainText())
	checkStyle := func(start, end int32, bold bool) {
		t.Helper()
		selection := richRange{start, end}
		sendPtr(hwnd, richSetSelection, 0, unsafe.Pointer(&selection))
		format := richFormat(0, 0, 0)
		const getCharFormat = 0x043a // EM_GETCHARFORMAT
		sendPtr(hwnd, getCharFormat, richFormatSelection, unsafe.Pointer(&format))
		mustErrIf(t, format.mask&richBold == 0 || (format.effects&richBold != 0) != bold, "range %d:%d, format %#x/%#x, want bold %v", start, end, format.mask, format.effects, bold)
	}
	at := int32(len([]rune(prefix)) + 1)
	checkStyle(0, at-1, false)
	checkStyle(at, at+4, true)
	checkStyle(at+4, at+9, false)
	const getLineCount = 0x00ba // EM_GETLINECOUNT
	move(hwnd, 0, 0, 700, 230)
	wide := send(hwnd, getLineCount, 0, 0)
	move(hwnd, 0, 0, 130, 230)
	if narrow := send(hwnd, getLineCount, 0, 0); narrow <= wide || wide < 2 {
		t.Fatalf("visual lines at narrow and wide widths: %d and %d", narrow, wide)
	}
	attachments := nativeframe.MediaView{Key: "files"}
	for i := range 16 {
		name := fmt.Sprintf("Attachment %d", i+1)
		attachments.Files = append(attachments.Files, nativeframe.MediaFileView{Key: name, Name: name})
	}
	frame.Panes[0].Media = []nativeframe.MediaView{attachments}
	w.show(frame)
	w.layout()
	mustErrIf(t, p.media == nil || p.media.height >= p.media.total || clientRect(hwnd).height() < w.px(32), "tall attachments must leave room for the rich-text control")
	checkControlUIA(t, w, hwnd, func(element *uiaObject) error {
		const (
			textPattern   = 10014 // UIA_TextPatternId
			documentRange = 7     // IUIAutomationTextPattern::get_DocumentRange
			getText       = 12    // IUIAutomationTextRange::GetText
		)
		pattern, err := element.pattern(textPattern)
		if err != nil {
			return err
		}
		defer pattern.call(uiaRelease)
		var doc *uiaObject
		if err := pattern.call(documentRange, uintptr(unsafe.Pointer(&doc))); err != nil {
			return err
		}
		if doc == nil {
			return fmt.Errorf("UI Automation returned no rich text document range")
		}
		defer doc.call(uiaRelease)
		var value *uint16
		if err := doc.call(getText, uintptr(^uint32(0)), uintptr(unsafe.Pointer(&value))); err != nil {
			return err
		}
		defer freeBSTR.Call(uintptr(unsafe.Pointer(value)))
		if got := normalized(windows.UTF16PtrToString(value)); strings.TrimSuffix(got, "\n") != rich.PlainText() {
			return fmt.Errorf("UI Automation read %q, want %q", got, rich.PlainText())
		}
		return nil
	})
}

func TestWin32SecureTextField(t *testing.T) {
	usePrivateTestDesktop(t)
	const route, sample = "/gallery/secure-text", "blue kite"
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: gallerynative.Root}
	app.Command = func(encoded string) (string, error) {
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(encoded), &cmd); err != nil {
			return "", err
		}
		if _, exists := cmd.Values["sample"]; exists && cmd.Kind != "action" {
			t.Errorf("the secure field was sent with %s", cmd.Kind)
		}
		return gallerynative.Command(encoded)
	}
	w := openTestWindow(t, app)
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	open := func() *pane {
		t.Helper()
		root := w.controller.Frame(true).Panes[0]
		index := slices.IndexFunc(root.List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Secure text field" })
		mustErrIf(t, index < 0, "the Gallery row is missing")
		w.controller.OpenRow(0, index)
		pump(t, w)
		p := w.panes[len(w.frame.Panes)-1]
		mustErrIf(t, p.form == nil || p.view.Route != route, "the secure form did not open")
		return p
	}
	const wmChar, wmCut, wmCopy, emGetPasswordChar = 0x0102, 0x0300, 0x0301, 0x00d2
	p := open()
	edit := control(t, p, "sample")
	style, _, _ := getWindowLong.Call(edit, gwlStyle)
	mask := send(edit, emGetPasswordChar, 0, 0)
	mustErrIf(t, style&esPassword == 0 || mask == 0, "the native edit control has no password mask")
	submit := func(p *pane) {
		t.Helper()
		send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
		pump(t, w)
	}
	submit(p)
	if problem := p.form.fields[0].problem; !shown(problem) || windowText(problem) != "Required." {
		t.Fatal("an empty submit did not show a required-field error")
	}
	for _, char := range sample {
		send(edit, wmChar, uintptr(char), 1)
	}
	send(edit, 0x00b1, 0, ^uintptr(0))
	send(edit, wmCopy, 0, 0)
	send(edit, wmCut, 0, 0)
	send(edit, wmChar, 0x18, 1)
	send(edit, emSetPasswordChar, 0, 0)
	mustErrIf(t, send(edit, emGetPasswordChar, 0, 0) != mask || windowText(edit) != sample, "a cut or reveal command changed the secure edit")
	checkControlUIA(t, w, edit, func(el *uiaObject) error {
		if err := el.check("Sample text (required)", uiaEdit, 1); err != nil {
			return err
		}
		// IUIAutomationElement::GetCurrentPropertyValue(30019, &variant).
		var password struct {
			kind  uint16
			_     [3]uint16
			value uint64
			_     uint64
		}
		if err := el.call(10, 30019, uintptr(unsafe.Pointer(&password))); err != nil || password.kind != 11 || uint16(password.value) == 0 {
			return fmt.Errorf("UI Automation did not mark the input as a password: %v", err)
		}
		if value, err := el.pattern(uiaValueID); err == nil {
			defer value.call(uiaRelease)
			if text, err := value.string(uiaValue); err == nil && text != "" {
				return fmt.Errorf("UI Automation exposed text for the native password edit")
			}
		}
		return nil
	})
	setText(control(t, p, "note"), "draft note")
	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	w.act().Back()
	pump(t, w)
	mustErrIf(t, w.controller.Depth() != 1, "keeping the note draft did not close the form")
	if live, _, _ := user32.NewProc("IsWindow").Call(edit); live != 0 {
		t.Fatal("the old secure control is still alive")
	}
	p = open()
	edit = control(t, p, "sample")
	mustErrIf(t, windowText(edit) != "" || windowText(control(t, p, "note")) != "draft note", "the note draft did not restore independently of the secure field")
	setText(edit, sample)
	submit(p)
	mustErrIf(t, w.frame.Status != "Sample received." || windowText(edit) != "", "the action did not receive and clear the sample")
	for _, spec := range []nativeframe.FieldView{
		{Kind: nativeui.FieldSecureText, ReadOnly: true},
		{Kind: nativeui.FieldSecureText, ReadOnly: true, Disabled: true},
	} {
		control := w.fieldControl(&fieldControl{field: spec})
		if spec.Disabled {
			enableWindow.Call(control, 0)
		}
		style, _, _ := getWindowLong.Call(control, gwlStyle)
		send(control, wmChar, 'a', 1)
		mustErrIf(t, style&esReadOnly == 0 || isWindowEnabled(control) == spec.Disabled || windowText(control) != "", "a disabled or read-only secure control accepted input")
		destroyWindow.Call(control)
	}
}

func TestTrackbarSliderBounds(t *testing.T) {
	_, w := openFixtureWindow(t)
	defer w.controller.Shutdown()
	for _, bounds := range []nativeui.NumberRange{
		{Min: -32768, Max: 32767}, {Min: -32768, Max: -32000}, {Min: 32000, Max: 32767},
	} {
		c := &fieldControl{field: nativeframe.FieldView{Kind: "slider", Slider: nativeui.SliderRange{NumberRange: bounds, Step: 1}}}
		hwnd := w.createSlider(c)
		for _, want := range []int{int(bounds.Min), int(bounds.Max)} {
			send(hwnd, tbmSetPos, 1, uintptr(want))
			if got := sliderPosition(hwnd); got != want {
				t.Errorf("bounds %+v: position %d, want %d", bounds, got, want)
			}
		}
		destroyWindow.Call(hwnd)
	}
}

func TestWindowSliderKeyboardUIAAndDraft(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: gallerynative.Root, Command: gallerynative.Command}
	w := openTestWindow(t, app)
	defer w.controller.Shutdown()
	open := func() *pane {
		t.Helper()
		w.controller.OpenRow(0, 2)
		pump(t, w)
		p := w.panes[len(w.frame.Panes)-1]
		if p.view.Route != "/gallery/slider" || p.form == nil {
			t.Fatalf("slider form did not open: %+v", p.view)
		}
		return p
	}
	p := open()
	gain, reference := control(t, p, "gain"), control(t, p, "reference")
	assertValue := func(want int) {
		t.Helper()
		state, _ := w.controller.State(p.view.Level)
		if value, readout := sliderPosition(gain), windowText(p.form.fields[0].readout); value != want || readout != strconv.Itoa(want) || state.Values["gain"] != readout {
			t.Fatalf("gain position %d, readout %q, editor %v. Want %d.", value, readout, state.Values, want)
		}
	}
	assertValue(0)
	mustErrIf(t, isWindowEnabled(reference), "reference slider is enabled")
	send(reference, tbmSetPos, 1, 9)
	mustErrIf(t, sliderPosition(reference) != 0, "a disabled slider moved")
	for _, tc := range []struct {
		key  uintptr
		want int
	}{{0x25, -3}, {0x28, -6}, {0x27, -3}, {0x26, 0}, {0x23, 12}, {0x22, 9}, {0x24, -12}, {0x21, -9}} {
		send(gain, wmKeyDown, tc.key, 1)
		assertValue(tc.want)
	}
	checkControlUIA(t, w, reference, func(el *uiaObject) error { return checkSliderRange(el, "Reference gain (dB)", 0, true, nil) })
	checkControlUIA(t, w, gain, func(el *uiaObject) error {
		set := func(pattern *uiaObject) error {
			if runtime.GOARCH == "amd64" {
				value := float64(-5)
				if err := pattern.call(3, uintptr(math.Float64bits(value))); err != nil {
					return err
				}
				var selected float64
				if err := pattern.call(4, uintptr(unsafe.Pointer(&selected))); err != nil {
					return err
				}
				if selected != -6 {
					return fmt.Errorf("UI Automation read %g immediately after SetValue, want -6", selected)
				}
			}
			return nil
		}
		return checkSliderRange(el, "Gain (dB)", -9, false, set)
	})
	if runtime.GOARCH == "amd64" {
		assertValue(-6)
	}
	send(gain, tbmSetPos, 1, 8)
	assertValue(9)
	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	w.act().Back()
	pump(t, w)
	mustErrIf(t, w.controller.Depth() != 1, "keeping the draft did not leave the slider form")
	p = open()
	gain = control(t, p, "gain")
	assertValue(9)
	if status := windowText(p.form.status); status != "Restored your gain draft." {
		t.Fatalf("draft status %q", status)
	}
	send(gain, wmKeyDown, 0x23, 1)
	send(w.hwnd, wmCommand, uintptr(p.primary.id), p.primary.hwnd)
	pump(t, w)
	assertValue(12)
	if state, _ := w.controller.State(p.view.Level); state.Dirty || state.Values["reference"] != "0" {
		t.Fatalf("save did not settle the slider values: %+v", state)
	}
	w.act().Back()
	pump(t, w)
	p = open()
	gain = control(t, p, "gain")
	assertValue(12)
}

func checkSliderRange(el *uiaObject, name string, current float64, disabled bool, set func(*uiaObject) error) error {
	const uiaSlider, rangeValuePattern, uiaEnabled = 50015, 10003, 28
	gotName, err := el.string(uiaName)
	if err != nil {
		return err
	}
	kind, err := el.number(uiaControlType)
	if err != nil {
		return err
	}
	enabled, err := el.number(uiaEnabled)
	if err != nil {
		return err
	}
	if gotName != name || kind != uiaSlider || (enabled == 0) != disabled {
		return fmt.Errorf("UI Automation name %q, control type %d, enabled %d for %q", gotName, kind, enabled, name)
	}
	pattern, err := el.pattern(rangeValuePattern)
	if err != nil {
		return err
	}
	defer pattern.call(uiaRelease)
	readOnly, err := pattern.number(5)
	if err != nil {
		return err
	}
	if (readOnly != 0) != disabled {
		return fmt.Errorf("UI Automation slider %s read-only = %d, want disabled %v", name, readOnly, disabled)
	}
	for method, want := range map[int]float64{4: current, 6: 12, 7: -12, 8: 3, 9: 3} {
		var got float64
		if err := pattern.call(method, uintptr(unsafe.Pointer(&got))); err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("UI Automation slider %s method %d = %g, want %g", name, method, got, want)
		}
	}
	if set != nil {
		return set(pattern)
	}
	return nil
}
