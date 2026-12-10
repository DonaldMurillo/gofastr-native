package windows

import (
	"fmt"
	"math"
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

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
		if value, readout := sliderPosition(gain), windowText(p.form.fields[0].readout); value != want ||
			readout != strconv.Itoa(want) || state.Values["gain"] != readout {
			t.Fatalf("gain position %d, readout %q, editor %v. Want %d.", value, readout, state.Values, want)
		}
	}
	assertValue(0)
	if isWindowEnabled(reference) {
		t.Fatal("reference slider is enabled")
	}
	send(reference, tbmSetPos, 1, 9)
	if sliderPosition(reference) != 0 {
		t.Fatal("a disabled slider moved")
	}
	// Target the hidden control with key messages. No foreground input is used.
	for _, tc := range []struct {
		key  uintptr
		want int
	}{{0x25, -3}, {0x28, -6}, {0x27, -3}, {0x26, 0}, {0x23, 12}, {0x22, 9}, {0x24, -12}, {0x21, -9}} { // Left, Down, Right, Up, End, Page Down, Home, Page Up.
		send(gain, wmKeyDown, tc.key, 1)
		assertValue(tc.want)
	}
	checkControlUIA(t, w, reference, func(el *uiaObject) error {
		return checkSliderRange(el, "Reference gain (dB)", 0, true, nil)
	})
	checkControlUIA(t, w, gain, func(el *uiaObject) error {
		set := func(pattern *uiaObject) error {
			if runtime.GOARCH == "amd64" {
				value := float64(-5)
				if err := pattern.call(3, uintptr(math.Float64bits(value))); err != nil { // IUIAutomationRangeValuePattern.SetValue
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
		assertValue(-6) // UI Automation requested -5, which snaps to -6.
	}
	// Exercise the position-only message path on every architecture.
	send(gain, tbmSetPos, 1, 8)
	assertValue(9)

	w.ask = func(nativeframe.LeavePrompt) string { return "keep" }
	w.act().Back()
	pump(t, w)
	if w.controller.Depth() != 1 {
		t.Fatal("keeping the draft did not leave the slider form")
	}
	p = open()
	gain = control(t, p, "gain")
	assertValue(9)
	if status := windowText(p.form.status); status != "Restored your gain draft." {
		t.Fatalf("draft status %q", status)
	}
	send(gain, wmKeyDown, 0x23, 1) // End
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
