package windows

import (
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	tbsNoTicks    = 0x0010
	tbsDownIsLeft = 0x0400

	tbmGetPos       = 0x0400
	tbmSetPos       = 0x0405
	tbmSetRangeMin  = 0x0407
	tbmSetRangeMax  = 0x0408
	tbmSetPageSize  = 0x0415
	tbmSetLineSize  = 0x0417
	tbmSetPosNotify = 0x0422
)

func (w *window) createSlider(c *fieldControl) uintptr {
	hwnd := w.create("msctls_trackbar32", wsTabStop|tbsNoTicks|tbsDownIsLeft, "")
	r := c.field.Slider
	send(hwnd, tbmSetRangeMin, 0, uintptr(int(r.Min)))
	send(hwnd, tbmSetRangeMax, 0, uintptr(int(r.Max)))
	send(hwnd, tbmSetPageSize, 0, uintptr(r.Step))
	send(hwnd, tbmSetLineSize, 0, uintptr(r.Step))
	setWindowSubclass.Call(hwnd, sliderSubclass, 1, 0)
	return hwnd
}

func (w *window) sliderField(hwnd uintptr) (*pane, *fieldControl) {
	for _, p := range w.panes {
		if p == nil || p.form == nil {
			continue
		}
		for _, c := range p.form.fields {
			if c.control == hwnd && c.field.Kind == "slider" {
				return p, c
			}
		}
	}
	return nil, nil
}

func sliderPosition(hwnd uintptr) int {
	return int(int32(send(hwnd, tbmGetPos, 0, 0)))
}

// snapSlider rounds to a step from Min. A tie goes toward Max, as in the
// GPU slider.
func snapSlider(c *fieldControl, position int) int {
	r := c.field.Slider
	low, high := int(r.Min), int(r.Max)
	offset := max(low, min(high, position)) - low
	return low + (offset+r.Step/2)/r.Step*r.Step
}

// sliderSubclass supplies a RangeValue provider using the field's units.
// Position-setting messages also update the editor if they omit WM_HSCROLL.
var sliderSubclass = windows.NewCallback(func(hwnd, msg, wparam, lparam, id, data uintptr) uintptr {
	if msg == wmGetObject && int32(lparam) == uiaRootObjectID {
		if w := windowOf(hwnd); w != nil {
			if _, c := w.sliderField(hwnd); c != nil {
				if c.sliderUIA == nil {
					c.sliderUIA = newSliderProvider(w, c)
				}
				if !c.sliderUIA.closed.Load() {
					result, _, _ := sliderUIAReturn.Call(hwnd, wparam, lparam, uintptr(unsafe.Pointer(c.sliderUIA)))
					return result
				}
			}
		}
	}
	if msg == tbmSetPos || msg == tbmSetPosNotify {
		if w := windowOf(hwnd); w != nil && !w.reconciling {
			if p, c := w.sliderField(hwnd); c != nil {
				if c.field.Disabled || !p.shown || c.field.Detail && !p.form.open || !isWindowEnabled(w.hwnd) {
					return 0
				}
				lparam = uintptr(snapSlider(c, int(int32(lparam))))
				result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
				w.edited(p, c)
				return result
			}
		}
	}
	result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
	return result
})

// sliderScroll handles native mouse and keyboard notifications.
func (w *window) sliderScroll(hwnd uintptr) bool {
	p, c := w.sliderField(hwnd)
	if c == nil {
		return false
	}
	if !w.reconciling && p.shown && !c.field.Disabled {
		position := sliderPosition(hwnd)
		if snapped := snapSlider(c, position); snapped != position {
			send(hwnd, tbmSetPos, 1, uintptr(snapped))
			return true
		}
		w.edited(p, c)
	}
	return true
}

func sliderText(hwnd uintptr) string { return strconv.Itoa(sliderPosition(hwnd)) }
