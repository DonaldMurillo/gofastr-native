package webview2

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM over x/sys/windows: an interface pointer points at a pointer to its
// method table, and every method takes the interface pointer first.

var (
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx  = ole32.NewProc("CoInitializeEx")
	coTaskMemFree   = ole32.NewProc("CoTaskMemFree")
	coTaskMemAlloc  = ole32.NewProc("CoTaskMemAlloc")
	shlwapi         = windows.NewLazySystemDLL("shlwapi.dll")
	shCreateMemStrm = shlwapi.NewProc("SHCreateMemStream")
)

// Standard IUnknown slots.
const (
	slotQueryInterface = 0
	slotAddRef         = 1
	slotRelease        = 2
)

// call invokes method slot of the COM interface obj. Convert pointers in the
// argument list: that keeps them on the heap, where a stack move cannot
// leave WebView2 writing to an old address.
//
//go:uintptrescapes
func call(obj uintptr, slot int, args ...uintptr) uintptr {
	table := *(*uintptr)(ptr(obj))
	method := *(*uintptr)(ptr(table + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(method, append([]uintptr{obj}, args...)...)
	return r
}

// failed reports whether the HRESULT hr is a failure.
func failed(hr uintptr) bool { return int32(hr) < 0 }

// hresult turns a failed HRESULT into an error naming what failed.
func hresult(what string, hr uintptr) error {
	if !failed(hr) {
		return nil
	}
	return fmt.Errorf("%s: %w", what, windows.Errno(uint32(hr)))
}

// release drops a reference to obj, if any.
func release(obj uintptr) {
	if obj != 0 {
		call(obj, slotRelease)
	}
}

// takeString frees a CoTaskMemAlloc'd UTF-16 string WebView2 returned and
// returns it.
func takeString(p uintptr) string {
	if p == 0 {
		return ""
	}
	s := windows.UTF16PtrToString((*uint16)(ptr(p)))
	coTaskMemFree.Call(p)
	return s
}

// getString calls a method that returns an LPWSTR through its last
// parameter.
func getString(obj uintptr, slot int) string {
	var p uintptr
	if failed(call(obj, slot, uintptr(unsafe.Pointer(&p)))) {
		return ""
	}
	return takeString(p)
}

// getObject calls a method that returns an interface pointer through its
// last parameter.
func getObject(obj uintptr, slot int) uintptr {
	var p uintptr
	if failed(call(obj, slot, uintptr(unsafe.Pointer(&p)))) {
		return 0
	}
	return p
}

// getInt calls a method that returns an INT32, BOOL or UINT32 through its
// last parameter.
func getInt(obj uintptr, slot int) int32 {
	var v int32
	if failed(call(obj, slot, uintptr(unsafe.Pointer(&v)))) {
		return 0
	}
	return v
}

// oleString copies s into memory from CoTaskMemAlloc, as a COM method
// returning a string must.
func oleString(s string) uintptr {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		u = []uint16{0}
	}
	p, _, _ := coTaskMemAlloc.Call(uintptr(len(u) * 2))
	if p == 0 {
		return 0
	}
	copy(unsafe.Slice((*uint16)(ptr(p)), len(u)), u)
	return p
}

// wide is s as a NUL-terminated UTF-16 string for a call's argument; keep
// the result alive (runtime.KeepAlive) until the call returns.
func wide(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString(stripNUL(s))
	}
	return p
}

func stripNUL(s string) string {
	b := []byte(s)
	n := 0
	for _, c := range b {
		if c != 0 {
			b[n] = c
			n++
		}
	}
	return string(b[:n])
}

// ---- handlers ----------------------------------------------------------

// A handler is a COM object with one method after IUnknown's: Invoke. Every
// WebView2 completion and event handler has this shape, taking two
// arguments (an HRESULT and a result, or a sender and its event args).
type handler struct {
	table  *[4]uintptr
	refs   int32
	invoke func(a, b uintptr) uintptr
}

var handlerTable = [4]uintptr{
	windows.NewCallback(func(this, iid, out uintptr) uintptr {
		// A handler answers for its own interface, whose IID it does not
		// know: each handler interface has only Invoke. It refuses the COM
		// plumbing interfaces, whose methods it lacks.
		if refused[*(*windows.GUID)(ptr(iid))] {
			*(*uintptr)(ptr(out)) = 0
			return eNoInterface
		}
		*(*uintptr)(ptr(out)) = this
		atomic.AddInt32(&(*handler)(ptr(this)).refs, 1)
		return 0
	}),
	windows.NewCallback(func(this uintptr) uintptr {
		return uintptr(atomic.AddInt32(&(*handler)(ptr(this)).refs, 1))
	}),
	windows.NewCallback(func(this uintptr) uintptr {
		return uintptr(atomic.AddInt32(&(*handler)(ptr(this)).refs, -1))
	}),
	windows.NewCallback(func(this, a, b uintptr) uintptr {
		return (*handler)(ptr(this)).invoke(a, b)
	}),
}

// handlers keeps every handler reachable: WebView2 holds them, and the
// host makes a fixed handful, so they live as long as the process.
var (
	handlersMu sync.Mutex
	handlers   []*handler
)

// newHandler returns a COM handler whose Invoke calls fn.
func newHandler(fn func(a, b uintptr) uintptr) uintptr {
	h := &handler{table: &handlerTable, refs: 1, invoke: fn}
	handlersMu.Lock()
	handlers = append(handlers, h)
	handlersMu.Unlock()
	return uintptr(unsafe.Pointer(h))
}

// ---- environment options ---------------------------------------------

// envOptions is an ICoreWebView2EnvironmentOptions with every value at its
// default: the runtime's client DLL reads it while it creates the
// environment.
type envOptions struct {
	table *[11]uintptr
	refs  int32
}

var (
	iidUnknown    = windows.GUID{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidEnvOptions = windows.GUID{Data1: 0x2fde08a8, Data2: 0x1e9a, Data3: 0x4766, Data4: [8]byte{0x8c, 0x05, 0x95, 0xa9, 0xce, 0xb9, 0xd1, 0xc5}}
)

const eNoInterface = 0x80004002

// refused are COM infrastructure interfaces a handler must not claim:
// COM would call methods its table does not have.
var refused = map[windows.GUID]bool{
	{Data1: 0x00000003, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}:                                                 true, // IMarshal
	{Data1: 0x00000018, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}:                                                 true, // IStdMarshalInfo
	{Data1: 0x00000019, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}:                                                 true, // IExternalConnection
	{Data1: 0x00020400, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}:                                                 true, // IDispatch
	{Data1: 0xAF86E2E0, Data2: 0xB12D, Data3: 0x4c6a, Data4: [8]byte{0x9C, 0x5A, 0xD7, 0xAA, 0x65, 0x10, 0x1E, 0x90}}: true, // IInspectable
	{Data1: 0xB196B283, Data2: 0xBAB4, Data3: 0x101A, Data4: [8]byte{0xB6, 0x9C, 0x00, 0xAA, 0x00, 0x34, 0x1D, 0x07}}: true, // IProvideClassInfo
}

var envOptionsTable = [11]uintptr{
	windows.NewCallback(func(this, iid, out uintptr) uintptr {
		// Only IUnknown and the first options interface: answering for a
		// later one would let the runtime call methods this table lacks.
		g := *(*windows.GUID)(ptr(iid))
		if g != iidUnknown && g != iidEnvOptions {
			*(*uintptr)(ptr(out)) = 0
			return eNoInterface
		}
		*(*uintptr)(ptr(out)) = this
		atomic.AddInt32(&(*envOptions)(ptr(this)).refs, 1)
		return 0
	}),
	windows.NewCallback(func(this uintptr) uintptr {
		return uintptr(atomic.AddInt32(&(*envOptions)(ptr(this)).refs, 1))
	}),
	windows.NewCallback(func(this uintptr) uintptr {
		return uintptr(atomic.AddInt32(&(*envOptions)(ptr(this)).refs, -1))
	}),
	optionString(""), // get_AdditionalBrowserArguments
	optionPut,        // put_AdditionalBrowserArguments
	optionString(""), // get_Language
	optionPut,        // put_Language
	// get_TargetCompatibleBrowserVersion: the oldest runtime whose
	// interfaces the host uses.
	optionString(minimumRuntime),
	optionPut, // put_TargetCompatibleBrowserVersion
	windows.NewCallback(func(this, out uintptr) uintptr { // get_AllowSingleSignOnUsingOSPrimaryAccount
		*(*int32)(ptr(out)) = 0
		return 0
	}),
	optionPut, // put_AllowSingleSignOnUsingOSPrimaryAccount
}

var optionPut = windows.NewCallback(func(this, value uintptr) uintptr { return 0 })

func optionString(v string) uintptr {
	return windows.NewCallback(func(this, out uintptr) uintptr {
		*(*uintptr)(ptr(out)) = oleString(v)
		return 0
	})
}

var defaultOptions = &envOptions{table: &envOptionsTable, refs: 1}

// ---- streams ------------------------------------------------------------

// memStream returns an IStream over a copy of b.
func memStream(b []byte) (uintptr, error) {
	var p uintptr
	if len(b) > 0 {
		p = uintptr(unsafe.Pointer(&b[0]))
	}
	s, _, _ := shCreateMemStrm.Call(p, uintptr(len(b)))
	if s == 0 {
		return 0, errors.New("SHCreateMemStream failed")
	}
	return s, nil
}

// readStream reads all of an IStream (a request body). WebView2 hands
// small bodies whole and larger ones a piece at a time.
func readStream(s uintptr, limit int) ([]byte, error) {
	var out []byte
	buf := make([]byte, 64<<10)
	for {
		var n uint32
		hr := call(s, 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n))) // ISequentialStream::Read
		if failed(hr) {
			return nil, hresult("read the request body", hr)
		}
		out = append(out, buf[:n]...)
		if len(out) > limit {
			return nil, errors.New("request body too large")
		}
		if n == 0 || hr == 1 { // S_FALSE: the end
			return out, nil
		}
	}
}

// ptr turns an address WebView2 or Windows handed over (an interface
// pointer, memory from CoTaskMemAlloc, a message's lParam, or one of this
// package's own COM objects, which stay reachable in handlers or streams)
// back into a pointer. The garbage collector does not move any of them.
func ptr(address uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&address)) }
