package desktop

import (
	"image"
	"math"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winrange"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestGPUScreensSliderKeyboardUIAAndDraft(t *testing.T) {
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
	provider := accNewTestProvider(actions)
	const gain, reference = "pane1-field-gain", "pane1-field-reference"
	open := func() {
		t.Helper()
		item, ok := w.scene.find("pane0-rows")
		if !ok {
			t.Fatal("gallery list is missing")
		}
		item.node.value.(Table).Select(2)
		w.refresh()
	}
	assertValue := func(want int) {
		t.Helper()
		provider.Publish(w.scene.accSnapshot())
		el := provider.objs[accID(gain, -1)]
		state, _ := screens.controller.State(1)
		if el == nil || el.el.Value != strconv.Itoa(want) || state.Values["gain"] != el.el.Value {
			t.Fatalf("gain element %+v, editor %v. Want %d.", el, state.Values, want)
		}
	}
	open()
	assertValue(0)
	checkPattern := func(key, name string, readonly bool) *accElementObj {
		t.Helper()
		obj := provider.objs[accID(key, -1)]
		if obj == nil || obj.el.Role != accSliderRole || obj.el.Name != name || obj.el.Focusable == readonly {
			t.Fatalf("slider element %s: %+v", key, obj)
		}
		var pattern unsafe.Pointer
		if hr := accCbSimplePattern(unsafe.Pointer(&obj.simple), winrange.PatternID, unsafe.Pointer(&pattern)); hr != accHROk ||
			pattern != unsafe.Pointer(&obj.rangeValue) {
			t.Fatalf("RangeValue for %s: HRESULT %#x, pattern %p", key, hr, pattern)
		}
		defer obj.rangeValue.Release()
		iid := winrange.IID
		var queried unsafe.Pointer
		if hr := accElementQueryInterface(obj, unsafe.Pointer(&iid), unsafe.Pointer(&queried)); hr != accHROk || queried != pattern {
			t.Fatalf("query RangeValue for %s: HRESULT %#x, interface %p", key, hr, queried)
		}
		defer obj.rangeValue.Release()
		for method, want := range map[int]float64{4: 0, 6: 12, 7: -12, 9: 3} {
			var value float64
			hr, _, _ := syscall.SyscallN(obj.rangeValue.VTable[method], uintptr(pattern), uintptr(unsafe.Pointer(&value)))
			if hr != accHROk || value != want {
				t.Fatalf("RangeValue for %s method %d: %g, HRESULT %#x. Want %g.", key, method, value, hr, want)
			}
		}
		var readOnlyValue int32
		hr, _, _ := syscall.SyscallN(obj.rangeValue.VTable[5], uintptr(pattern), uintptr(unsafe.Pointer(&readOnlyValue)))
		if hr != accHROk || (readOnlyValue != 0) != readonly {
			t.Fatalf("RangeValue read-only for %s: %d, HRESULT %#x", key, readOnlyValue, hr)
		}
		return obj
	}
	enabled := checkPattern(gain, "Gain (dB)", false)
	disabled := checkPattern(reference, "Reference gain (dB)", true)
	if hr := disabled.rangeValue.Set(9); hr == accHROk {
		t.Fatal("the disabled slider accepted a value")
	}
	if hr := enabled.rangeValue.Set(13); hr == accHROk {
		t.Fatal("the slider accepted a value beyond its maximum")
	}
	if runtime.GOARCH == "amd64" {
		// Call SetValue through the amd64 COM entry, where the double arrives
		// in a floating-point argument register.
		target := float64(-5)
		hr, _, _ := syscall.SyscallN(enabled.rangeValue.VTable[3], uintptr(unsafe.Pointer(&enabled.rangeValue)), uintptr(math.Float64bits(target)))
		if hr != accHROk {
			t.Fatalf("RangeValue.SetValue: HRESULT %#x", hr)
		}
		provider.Drain()
		assertValue(-6)
	}
	actions.SetFocus(gain)
	for _, tc := range []struct {
		key  keyEvents
		want int
	}{{keyEvents{end: true}, 12}, {keyEvents{down: true}, 9}, {keyEvents{left: true}, 6},
		{keyEvents{home: true}, -12}, {keyEvents{up: true}, -9}, {keyEvents{right: true}, -6}} {
		w.handleKeys(tc.key)
		assertValue(tc.want)
	}
	screens.controller.Back()
	w.refresh()
	actions.SetRange(gain, 3) // The slider is behind the leave dialog.
	actions.Invoke("ask-keep")
	open()
	assertValue(-6)
	actions.SetRange(gain, 10)
	actions.Invoke("pane1-do-save")
	assertValue(9)
	if state, _ := screens.controller.State(1); state.Dirty || state.Values["reference"] != "0" {
		t.Fatalf("save did not settle the slider values: %+v", state)
	}
}
