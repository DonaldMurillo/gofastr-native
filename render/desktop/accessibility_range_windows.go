package desktop

import (
	"math"
	"strconv"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winrange"
)

func sliderRangeState(el accElement) winrange.State {
	value, _ := strconv.ParseFloat(el.Value, 64)
	return winrange.State{Value: value, Min: el.Min, Max: el.Max, ReadOnly: !el.Enabled,
		Small: sliderKeyStep(el.Min, el.Max, el.Step), Large: math.NaN()}
}

func rangeProperty(el accElement, prop uintptr) accVariant {
	if el.Role != accSliderRole {
		return accVariant{}
	}
	vt, val := sliderRangeState(el).Property(prop)
	return accVariant{VT: vt, Val: val}
}

func (o *accElementObj) raiseValueChanged(old, current accElement) {
	if o.role == accSliderRole {
		oldV, newV := rangeProperty(old, winrange.ValueProperty), rangeProperty(current, winrange.ValueProperty)
		accUiaRaiseProp.Call(uintptr(unsafe.Pointer(&o.simple)), winrange.ValueProperty,
			uintptr(unsafe.Pointer(&oldV)), uintptr(unsafe.Pointer(&newV)))
		return
	}
	oldV, newV := accVarBSTR(old.Value), accVarBSTR(current.Value)
	accUiaRaiseProp.Call(uintptr(unsafe.Pointer(&o.simple)), accPropValue,
		uintptr(unsafe.Pointer(&oldV)), uintptr(unsafe.Pointer(&newV)))
	accBSTRFree(uintptr(oldV.Val))
	accBSTRFree(uintptr(newV.Val))
}

func (o *accElementObj) initRange() {
	o.rangeValue = winrange.New(winrange.Callbacks{
		Query:   func(riid, out unsafe.Pointer) uintptr { return accElementQueryInterface(o, riid, out) },
		AddRef:  func() uintptr { return uintptr(o.refs.add(o)) },
		Release: func() uintptr { return uintptr(o.refs.release(o)) },
		Read:    o.readRange,
		Set:     o.setRange,
	})
}

func (o *accElementObj) readRange() (winrange.State, uintptr) {
	o.provider.mu.Lock()
	defer o.provider.mu.Unlock()
	if o.dead {
		return winrange.State{}, accHRElementGone
	}
	return sliderRangeState(o.el), accHROk
}

func (o *accElementObj) setRange(value float64) uintptr {
	o.provider.mu.Lock()
	el, dead := o.el, o.dead
	o.provider.mu.Unlock()
	if dead {
		return accHRElementGone
	}
	if hr := sliderRangeState(el).Check(value); hr != accHROk {
		return hr
	}
	o.provider.enqueue(accPending{verb: "setrange", key: el.Key, value: value})
	return accHROk
}
