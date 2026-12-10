package windows

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Accessible names through Dynamic Annotation (IAccPropServices). A Win32
// control's accessible name normally comes from its own text or from the
// static label before it; annotation names the controls that have
// neither, such as a document's title and body or a date picker.

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx   = ole32.NewProc("CoInitializeEx")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	coUninitialize   = ole32.NewProc("CoUninitialize")

	clsidAccPropServices = windows.GUID{Data1: 0xb5f8350b, Data2: 0x0548, Data3: 0x48b1, Data4: [8]byte{0xa6, 0xee, 0x88, 0xbd, 0x00, 0xb4, 0xa5, 0xe7}}
	iidAccPropServices   = windows.GUID{Data1: 0x6e26e776, Data2: 0x04f0, Data3: 0x495d, Data4: [8]byte{0x80, 0xe4, 0x33, 0x30, 0x35, 0x2e, 0x31, 0x69}}
	propAccName          = windows.GUID{Data1: 0x608d3df8, Data2: 0x8128, Data3: 0x4aa7, Data4: [8]byte{0xa4, 0x28, 0xf5, 0x5e, 0x49, 0x26, 0x72, 0x91}}
	propAccDescription   = windows.GUID{Data1: 0x4d48dfe4, Data2: 0xbd3f, Data3: 0x491f, Data4: [8]byte{0xa6, 0x48, 0x49, 0x2d, 0x6f, 0x20, 0xc5, 0x88}}
	notifyWinEvent       = user32.NewProc("NotifyWinEvent")
)

// accessProps is the window thread's IAccPropServices, or 0.
type accessProps struct {
	services    unsafe.Pointer // IAccPropServices*
	initialized bool
}

// newAccessProps creates the annotation service on the calling thread,
// which must be the window's.
func newAccessProps() *accessProps {
	a := &accessProps{}
	if hr, _, _ := coInitializeEx.Call(0, 0x2); int32(hr) >= 0 { // COINIT_APARTMENTTHREADED
		a.initialized = true
	}
	coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidAccPropServices)), 0, 0x1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidAccPropServices)), uintptr(unsafe.Pointer(&a.services)))
	return a
}

func (a *accessProps) method(index int) uintptr {
	vtable := *(*unsafe.Pointer)(a.services)
	return *(*uintptr)(unsafe.Add(vtable, uintptr(index)*unsafe.Sizeof(uintptr(0))))
}

// guidArgs passes a GUID by value as the platform's calling convention
// does: by hidden pointer on amd64, in two registers on arm64, and on the
// stack as four words on 386.
func guidArgs(guid *windows.GUID) []uintptr {
	words := (*[4]uint32)(unsafe.Pointer(guid))
	switch runtime.GOARCH {
	case "amd64":
		return []uintptr{uintptr(unsafe.Pointer(guid))}
	case "arm64":
		halves := (*[2]uint64)(unsafe.Pointer(guid))
		return []uintptr{uintptr(halves[0]), uintptr(halves[1])}
	default:
		return []uintptr{uintptr(words[0]), uintptr(words[1]), uintptr(words[2]), uintptr(words[3])}
	}
}

// setName sets hwnd's accessible name.
func (a *accessProps) setName(hwnd uintptr, name string) {
	a.setString(hwnd, propAccName, name)
}

// setDescription associates an error message with the edit control.
func (a *accessProps) setDescription(hwnd uintptr, description string) {
	a.setString(hwnd, propAccDescription, description)
	notifyWinEvent.Call(0x800d, hwnd, 0xfffffffc, 0) // EVENT_OBJECT_DESCRIPTIONCHANGE
}

func (a *accessProps) setString(hwnd uintptr, guid windows.GUID, value string) {
	if a == nil || a.services == nil || hwnd == 0 {
		return
	}
	text := wide(value)
	args := append([]uintptr{uintptr(a.services), hwnd, 0xfffffffc, 0}, guidArgs(&guid)...) // OBJID_CLIENT, CHILDID_SELF
	args = append(args, uintptr(unsafe.Pointer(text)))
	syscall.SyscallN(a.method(7), args...) // SetHwndPropStr
	runtime.KeepAlive(text)
	runtime.KeepAlive(&guid)
}

// clear removes hwnd's annotations before it is destroyed.
func (a *accessProps) clear(hwnd uintptr) {
	if a == nil || a.services == nil || hwnd == 0 {
		return
	}
	props := [...]windows.GUID{propAccName, propAccDescription}
	syscall.SyscallN(a.method(9), uintptr(a.services), hwnd, 0xfffffffc, 0, uintptr(unsafe.Pointer(&props[0])), uintptr(len(props))) // ClearHwndProps
	runtime.KeepAlive(&props)
}

func (a *accessProps) release() {
	if a == nil {
		return
	}
	if a.services != nil {
		syscall.SyscallN(a.method(2), uintptr(a.services)) // Release
		a.services = nil
	}
	if a.initialized {
		coUninitialize.Call()
		a.initialized = false
	}
}
