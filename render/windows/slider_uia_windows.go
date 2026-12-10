package windows

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winrange"
	"golang.org/x/sys/windows"
)

const (
	wmGetObject     = 0x003d
	uiaRootObjectID = -25
)

var (
	sliderUIACore       = windows.NewLazySystemDLL("uiautomationcore.dll")
	sliderUIAReturn     = sliderUIACore.NewProc("UiaReturnRawElementProvider")
	sliderUIAHost       = sliderUIACore.NewProc("UiaHostProviderFromHwnd")
	sliderUIADisconnect = sliderUIACore.NewProc("UiaDisconnectProvider")
	sliderUIARaise      = sliderUIACore.NewProc("UiaRaiseAutomationPropertyChangedEvent")
	sliderAllocString   = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysAllocString")
	sliderIIDUnknown    = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	sliderIIDSimple     = windows.GUID{Data1: 0xd6dd68d1, Data2: 0x86fd, Data3: 0x4332, Data4: [8]byte{0x86, 0x66, 0x9a, 0xbe, 0xde, 0xa2, 0xd2, 0x4c}}
	sliderReferences    sync.Map
)

// sliderProvider overrides the trackbar's normalized percentage range with
// the form's actual units. The native host still provides HWND navigation,
// focus, and bounds.
type sliderProvider struct {
	vtable  *[7]uintptr
	pattern winrange.Provider
	hwnd    uintptr
	window  *window
	state   winrange.State
	label   string
	value   atomic.Int32
	help    atomic.Pointer[string]
	closed  atomic.Bool
	mu      sync.Mutex
	refs    uintptr
}

func newSliderProvider(w *window, c *fieldControl) *sliderProvider {
	r := c.field.Slider
	p := &sliderProvider{vtable: &sliderUIAVTable, hwnd: c.control, window: w, label: c.field.Label,
		state: winrange.State{Min: r.Min, Max: r.Max, Small: float64(r.Step), Large: float64(r.Step), ReadOnly: c.field.Disabled}}
	p.value.Store(int32(sliderPosition(c.control)))
	label := c.field.Error
	p.help.Store(&label)
	p.pattern = winrange.New(winrange.Callbacks{Query: p.query, AddRef: p.addRef, Release: p.release, Read: p.read, Set: p.set})
	return p
}

func (p *sliderProvider) query(iid, out unsafe.Pointer) uintptr {
	result := (*unsafe.Pointer)(out)
	switch *(*windows.GUID)(iid) {
	case sliderIIDUnknown, sliderIIDSimple:
		*result = unsafe.Pointer(p)
	case winrange.IID:
		*result = unsafe.Pointer(&p.pattern)
	default:
		*result = nil
		return 0x80004002 // E_NOINTERFACE
	}
	p.addRef()
	return 0
}

func (p *sliderProvider) addRef() uintptr {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refs == 0 {
		sliderReferences.Store(p, struct{}{})
	}
	p.refs++
	return p.refs
}

func (p *sliderProvider) release() uintptr {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refs--
	if p.refs == 0 {
		sliderReferences.Delete(p)
	}
	return p.refs
}

func (p *sliderProvider) read() (winrange.State, uintptr) {
	if p.closed.Load() {
		return winrange.State{}, winrange.ElementNotAvailable
	}
	state := p.state
	state.Value = float64(p.value.Load())
	return state, 0
}

func (p *sliderProvider) set(value float64) uintptr {
	state, hr := p.read()
	if hr != 0 {
		return hr
	}
	if hr := state.Check(value); hr != 0 {
		return hr
	}
	if !isWindowEnabled(p.window.hwnd) {
		return winrange.ElementNotEnabled
	}
	// Send synchronously so an ensuing UI Automation invocation of Save
	// sees the new editor value. The trackbar subclass runs on the UI thread.
	step := math.Round((value - state.Min) / state.Small)
	send(p.hwnd, tbmSetPos, 1, uintptr(int(state.Min+step*state.Small)))
	if p.closed.Load() {
		return winrange.ElementNotAvailable
	}
	return 0
}

func (p *sliderProvider) update(position int) {
	old := p.value.Swap(int32(position))
	if old == int32(position) {
		return
	}
	// Queue the event after native notifications and form reconciliation.
	p.window.post(func() {
		if p.closed.Load() {
			return
		}
		a, b := math.Float64bits(float64(old)), math.Float64bits(float64(position))
		if runtime.GOARCH == "386" {
			sliderUIARaise.Call(uintptr(unsafe.Pointer(p)), winrange.ValueProperty,
				5, 0, uintptr(uint32(a)), uintptr(a>>32), 5, 0, uintptr(uint32(b)), uintptr(b>>32))
		} else {
			type eventVariant struct {
				sliderVariant
				_ uint64 // 64-bit VARIANT includes space for a record
			}
			oldV, newV := eventVariant{sliderVariant: sliderVariant{kind: 5, data: a}},
				eventVariant{sliderVariant: sliderVariant{kind: 5, data: b}} // VT_R8
			sliderUIARaise.Call(uintptr(unsafe.Pointer(p)), winrange.ValueProperty,
				uintptr(unsafe.Pointer(&oldV)), uintptr(unsafe.Pointer(&newV)))
		}
	})
}

// sliderVariant holds the scalar types this provider returns.
type sliderVariant struct {
	kind uint16
	_    [3]uint16
	data uint64
}

func (p *sliderProvider) property(id uintptr, out *sliderVariant) uintptr {
	state, hr := p.read()
	if hr != 0 {
		return hr
	}
	*out = sliderVariant{}
	switch id {
	case 30003: // UIA_ControlTypePropertyId
		out.kind, out.data = 3, 50015 // VT_I4, UIA_SliderControlTypeId
	case 30005, 30013: // Name, HelpText
		label := p.label
		if id == 30013 {
			label = *p.help.Load()
		}
		text := wide(label)
		bstr, _, _ := sliderAllocString.Call(uintptr(unsafe.Pointer(text)))
		runtime.KeepAlive(text)
		out.kind, out.data = 8, uint64(bstr) // VT_BSTR
	default:
		out.kind, out.data = state.Property(id)
	}
	return 0
}

// IRawElementProviderSimple methods in Windows SDK vtable order.
var sliderUIAVTable = [7]uintptr{
	syscall.NewCallback((*sliderProvider).query),
	syscall.NewCallback((*sliderProvider).addRef),
	syscall.NewCallback((*sliderProvider).release),
	syscall.NewCallback(func(_ *sliderProvider, out *int32) uintptr {
		*out = 2 // ProviderOptions_ServerSideProvider
		return 0
	}),
	syscall.NewCallback(func(p *sliderProvider, id uintptr, out *unsafe.Pointer) uintptr {
		*out = nil
		if p.closed.Load() {
			return winrange.ElementNotAvailable
		}
		if id == winrange.PatternID {
			*out = unsafe.Pointer(&p.pattern)
			p.addRef()
		}
		return 0
	}),
	syscall.NewCallback((*sliderProvider).property),
	syscall.NewCallback(func(p *sliderProvider, out unsafe.Pointer) uintptr {
		if p.closed.Load() {
			return winrange.ElementNotAvailable
		}
		hr, _, _ := sliderUIAHost.Call(p.hwnd, uintptr(out))
		return hr
	}),
}
