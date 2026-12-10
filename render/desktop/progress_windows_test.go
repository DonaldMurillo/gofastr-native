package desktop

import (
	"math"
	"syscall"
	"testing"
	"unsafe"
)

func TestProgressGPUKeepsFocusAndExposesRange(t *testing.T) {
	h := openScreensAt(t, "/progress")
	pane := h.w.controller.Frame(false).Panes[0]
	progressKey := "pane0-progress:" + pane.Key
	button := "pane0-do-advance"
	if !h.s.request(button) {
		t.Fatalf("couldn't focus %q", button)
	}
	p := accNewTestProvider(accActions{})
	var original *accElementObj
	var structure uint64
	check := func(value float64) {
		t.Helper()
		if h.s.focus != button {
			t.Fatalf("focus = %q, want %q", h.s.focus, button)
		}
		snap := h.s.accSnapshot()
		p.Publish(snap)
		obj := p.objs[accID(progressKey, -1)]
		if obj == nil || obj.el.Focusable || obj.el.Focused || !obj.el.ReadOnly || accControlType(obj.role) != 50012 {
			t.Fatalf("unexpected progress element %+v", obj)
		}
		if original == nil {
			original, structure = obj, snap.Structure
		} else if obj != original || snap.Structure != structure {
			t.Fatal("progress update changed the automation element or tree structure")
		}
		if name := accPropString(t, obj, accPropName); name != "Files copied" {
			t.Fatalf("progress name = %q", name)
		}
		var pattern *accIface
		if hr := accCbSimplePattern(unsafe.Pointer(&obj.simple), 10003, unsafe.Pointer(&pattern)); hr != accHROk || pattern != &obj.progressRange {
			t.Fatalf("RangeValue pattern = %p, HRESULT %#x", pattern, hr)
		}
		defer accCbSimpleRelease(unsafe.Pointer(pattern))
		for method, want := range map[int]float64{4: value, 6: 8, 7: 0, 8: math.NaN(), 9: math.NaN()} {
			var got float64
			hr, _, _ := syscall.SyscallN(pattern.vt.fns[method], uintptr(unsafe.Pointer(pattern)), uintptr(unsafe.Pointer(&got)))
			if hr != accHROk || got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
				t.Fatalf("RangeValue method %d = %v, HRESULT %#x, want %v", method, got, hr, want)
			}
		}
		var readOnly int32
		if hr, _, _ := syscall.SyscallN(pattern.vt.fns[5], uintptr(unsafe.Pointer(pattern)), uintptr(unsafe.Pointer(&readOnly))); hr != accHROk || readOnly != 1 {
			t.Fatalf("IsReadOnly = %d, HRESULT %#x", readOnly, hr)
		}
		if hr, _, _ := syscall.SyscallN(pattern.vt.fns[3], uintptr(unsafe.Pointer(pattern)), 0, 0); uint32(hr) != accHRInvalidOperation {
			t.Fatalf("SetValue HRESULT = %#x, want invalid operation", hr)
		}
	}
	check(0)
	h.press(button)
	check(1)
	h.f.SetProgress(8)
	h.fire()
	check(8)
}
