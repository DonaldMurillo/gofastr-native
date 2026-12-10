package desktop

import (
	"math"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	accPatRangeValue      = 10003
	accPropRangeValue     = 30047
	accPropRangeReadOnly  = 30048
	accPropRangeMin       = 30049
	accPropRangeMax       = 30050
	accPropRangeLarge     = 30051
	accPropRangeSmall     = 30052
	accCtlProgress        = 50012
	accHRInvalidOperation = 0x80131509
)

var accIIDRangeValue = windows.GUID{Data1: 0x36DC7AEF, Data2: 0x33E6, Data3: 0x4691, Data4: [8]byte{0xAF, 0xE1, 0x2B, 0xE7, 0x27, 0x4B, 0x3D, 0x33}}

func accVarR8(value float64) accVariant {
	return accVariant{VT: accVtR8, Val: math.Float64bits(value)}
}

func accProgressProperty(el accElement, prop uintptr) accVariant {
	switch prop {
	case accPropRangeReadOnly:
		return accVarBool(true)
	case accPropRangeValue:
		return accVarR8(el.RangeValue)
	case accPropRangeMin:
		return accVarR8(0)
	case accPropRangeMax:
		return accVarR8(el.Max)
	default:
		return accVarR8(math.NaN()) // read-only controls have no keyboard increments
	}
}

func accRaiseProgressChange(obj *accElementObj, old, current accElement) {
	provider := unsafe.Pointer(&obj.simple)
	if old.Name != current.Name {
		before, after := accVarBSTR(old.Name), accVarBSTR(current.Name)
		accUiaRaiseProp.Call(uintptr(provider), accPropName, uintptr(unsafe.Pointer(&before)), uintptr(unsafe.Pointer(&after)))
		accBSTRFree(uintptr(before.Val))
		accBSTRFree(uintptr(after.Val))
	}
	for _, prop := range []uintptr{accPropRangeMax, accPropRangeValue} {
		before, after := accProgressProperty(old, prop), accProgressProperty(current, prop)
		if before != after {
			accUiaRaiseProp.Call(uintptr(provider), prop, uintptr(unsafe.Pointer(&before)), uintptr(unsafe.Pointer(&after)))
		}
	}
}

func accProgressRead(self unsafe.Pointer) (accElement, uintptr) {
	obj := (*accIface)(self).el
	obj.provider.mu.Lock()
	defer obj.provider.mu.Unlock()
	if obj.dead {
		return accElement{}, accHRElementGone
	}
	return obj.el, accHROk
}

func accProgressGetter(prop uintptr) uintptr {
	return syscall.NewCallback(func(self unsafe.Pointer, out *float64) uintptr {
		el, result := accProgressRead(self)
		if result == accHROk {
			*out = math.Float64frombits(accProgressProperty(el, prop).Val)
		}
		return result
	})
}

func accRejectProgressWrite(self unsafe.Pointer) uintptr {
	if _, result := accProgressRead(self); result != accHROk {
		return result
	}
	return accHRInvalidOperation
}

func accProgressSetter() uintptr {
	// SetValue takes a double. Its bits are unused, but the x86 callback must
	// pop two stack words for it. The 64-bit ABIs can ignore that argument.
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return syscall.NewCallback(func(self unsafe.Pointer, low, high uintptr) uintptr { return accRejectProgressWrite(self) })
	}
	return syscall.NewCallback(accRejectProgressWrite)
}

var accVTProgressRange = accVTable{[12]uintptr{
	syscall.NewCallback(accCbSimpleQI),
	syscall.NewCallback(accCbSimpleAddRef),
	syscall.NewCallback(accCbSimpleRelease),
	accProgressSetter(),
	accProgressGetter(accPropRangeValue),
	syscall.NewCallback(func(self unsafe.Pointer, readOnly *int32) uintptr {
		_, result := accProgressRead(self)
		if result == accHROk {
			*readOnly = 1
		}
		return result
	}),
	accProgressGetter(accPropRangeMax),
	accProgressGetter(accPropRangeMin),
	accProgressGetter(accPropRangeLarge),
	accProgressGetter(accPropRangeSmall),
}}
