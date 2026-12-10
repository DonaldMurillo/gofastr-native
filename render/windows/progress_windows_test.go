package windows

import (
	"fmt"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

func TestProgressNativeControlKeepsFocusAndExposesRange(t *testing.T) {
	useNotificationTestDesktop(t)
	f := framefixture.New(t)
	f.First = "/progress"
	w := openTestWindow(t, appOf(f))
	p := w.panes[0]
	showWindow.Call(w.hwnd, 1)
	setFocus.Call(p.primary.hwnd)
	if focused() != p.primary.hwnd || !shown(p.progressBar) || windowText(p.progressLabel) != "Files copied" {
		t.Fatalf("initial progress control or button focus is missing")
	}
	bar, paneKey := p.progressBar, p.view.Key
	if style, _, _ := getWindowLong.Call(bar, ^uintptr(15)); style&wsTabStop != 0 {
		t.Fatal("the progress bar is in the tab order")
	}
	check := func(value int32) {
		t.Helper()
		const pbmGetPos = 0x0408
		if p.view.Key != paneKey || p.progressBar != bar || focused() != p.primary.hwnd || int32(send(bar, pbmGetPos, 0, 0)) != value {
			t.Fatalf("progress update changed pane, control or focus, or failed to set value %d", value)
		}
		checkControlUIA(t, w, bar, func(el *uiaObject) error {
			name, err := el.string(uiaName)
			if err != nil {
				return err
			}
			kind, err := el.number(uiaControlType)
			if err != nil {
				return err
			}
			if name != "Files copied" || kind != 50012 { // ProgressBar control type
				return fmt.Errorf("UI Automation progress name %q and control type %d", name, kind)
			}
			rangeValue, err := el.pattern(10003) // RangeValue pattern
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
