// Package winrange implements the Windows UI Automation IRangeValueProvider
// interface used by the Win32 and GPU slider providers.
package winrange

import (
	"math"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	PatternID        = 10003
	ValueProperty    = 30047
	ReadOnlyProperty = 30048
	MinProperty      = 30049
	MaxProperty      = 30050
	LargeProperty    = 30051
	SmallProperty    = 30052

	ElementNotEnabled   = 0x80040200
	ElementNotAvailable = 0x80040201
	InvalidArgument     = 0x80070057
)

var IID = windows.GUID{Data1: 0x36DC7AEF, Data2: 0x33E6, Data3: 0x4691, Data4: [8]byte{0xAF, 0xE1, 0x2B, 0xE7, 0x27, 0x4B, 0x3D, 0x33}}

type State struct {
	Value, Min, Max, Small, Large float64
	ReadOnly                      bool
}

// Property returns the VARTYPE and payload for a RangeValue property.
func (s State) Property(id uintptr) (uint16, uint64) {
	switch id {
	case ReadOnlyProperty:
		if s.ReadOnly {
			return 11, 0xffff // VT_BOOL, VARIANT_TRUE
		}
		return 11, 0
	case ValueProperty:
		return 5, math.Float64bits(s.Value) // VT_R8
	case MinProperty:
		return 5, math.Float64bits(s.Min)
	case MaxProperty:
		return 5, math.Float64bits(s.Max)
	case SmallProperty:
		return 5, math.Float64bits(s.Small)
	case LargeProperty:
		return 5, math.Float64bits(s.Large)
	}
	return 0, 0 // VT_EMPTY
}

func (s State) Check(value float64) uintptr {
	if s.ReadOnly {
		return ElementNotEnabled
	}
	if math.IsNaN(value) || value < s.Min || value > s.Max {
		return InvalidArgument
	}
	return 0
}

type Callbacks struct {
	Query           func(riid, out unsafe.Pointer) uintptr
	AddRef, Release func() uintptr
	Read            func() (State, uintptr)
	Set             func(float64) uintptr
}

// Provider is a COM interface. Its owner keeps it alive for the lifetime
// of the window and all outstanding COM references.
type Provider struct {
	VTable *[10]uintptr
	Callbacks
}

func New(cb Callbacks) Provider {
	return Provider{VTable: &vtable, Callbacks: cb}
}

func getter(property uintptr) uintptr {
	return syscall.NewCallback(func(self *Provider, out unsafe.Pointer) uintptr {
		state, hr := self.Read()
		if hr != 0 {
			return hr
		}
		_, bits := state.Property(property)
		if property == ReadOnlyProperty {
			*(*int32)(out) = int32(bits)
		} else {
			*(*uint64)(out) = bits
		}
		return 0
	})
}

// IRangeValueProvider methods in Windows SDK vtable order.
var vtable = [10]uintptr{
	syscall.NewCallback(func(self *Provider, riid, out unsafe.Pointer) uintptr { return self.Query(riid, out) }),
	syscall.NewCallback(func(self *Provider) uintptr { return self.AddRef() }),
	syscall.NewCallback(func(self *Provider) uintptr { return self.Release() }),
	setEntry(),
	getter(ValueProperty),
	getter(ReadOnlyProperty),
	getter(MaxProperty),
	getter(MinProperty),
	getter(LargeProperty),
	getter(SmallProperty),
}
