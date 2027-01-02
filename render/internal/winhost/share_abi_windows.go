package winhost

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	combase             = windows.NewLazySystemDLL("combase.dll")
	roInitialize        = combase.NewProc("RoInitialize")
	roUninitialize      = combase.NewProc("RoUninitialize")
	roGetFactory        = combase.NewProc("RoGetActivationFactory")
	windowsCreateString = combase.NewProc("WindowsCreateString")
	windowsDeleteString = combase.NewProc("WindowsDeleteString")
)

// Share uses the WinRT interfaces in windows.applicationmodel.datatransfer.h
// and IDataTransferManagerInterop in shobjidl_core.h.
var (
	iidUnknown           = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidAgile             = windows.GUID{Data1: 0x94ea2b94, Data2: 0xe9cc, Data3: 0x49e0, Data4: [8]byte{0xc0, 0xff, 0xee, 0x64, 0xca, 0x8f, 0x5b, 0x90}}
	iidShareInterop      = windows.GUID{Data1: 0x3a3dcd6c, Data2: 0x3eab, Data3: 0x43dc, Data4: [8]byte{0xbc, 0xde, 0x45, 0x67, 0x1c, 0xe8, 0, 0xc8}}
	iidShareManager      = windows.GUID{Data1: 0xa5caee9b, Data2: 0x8708, Data3: 0x49d1, Data4: [8]byte{0x8d, 0x36, 0x67, 0xd2, 0x5a, 0x8d, 0xa0, 0x0c}}
	iidShareStatics      = windows.GUID{Data1: 0xc54ec2ec, Data2: 0x9f97, Data3: 0x4d63, Data4: [8]byte{0x98, 0x68, 0x39, 0x5e, 0x27, 0x1a, 0xd8, 0xf5}}
	iidDataRequested     = windows.GUID{Data1: 0xec6f9cc8, Data2: 0x46d0, Data3: 0x5e0e, Data4: [8]byte{0xb4, 0xd2, 0x7d, 0x77, 0x73, 0xae, 0x37, 0xa0}}
	iidShareCompleted    = windows.GUID{Data1: 0xf8f7e24a, Data2: 0x56fe, Data3: 0x58df, Data4: [8]byte{0xbc, 0x15, 0x23, 0x65, 0xae, 0xc0, 0x39, 0x66}}
	iidShareCanceled     = windows.GUID{Data1: 0xc156b0c3, Data2: 0x1cbc, Data3: 0x5ca4, Data4: [8]byte{0x90, 0x1c, 0x62, 0xc5, 0xa8, 0xca, 0x5c, 0xb5}}
	iidPackageCompletion = windows.GUID{Data1: 0x88f31f5d, Data2: 0x787b, Data3: 0x4d32, Data4: [8]byte{0x96, 0x5a, 0xa9, 0x83, 0x81, 0x05, 0xa0, 0x56}}
	iidPackageCancel     = windows.GUID{Data1: 0x13a24ec8, Data2: 0x9382, Data3: 0x536f, Data4: [8]byte{0x85, 0x2a, 0x30, 0x45, 0xe1, 0xb2, 0x9a, 0x3b}}
)

const (
	interopGetForWindow      = 3
	interopShowForWindow     = 4
	shareIsSupported         = 6
	shareAddDataRequested    = 6
	eventArgsGetRequest      = 6
	requestGetData           = 6
	requestFailWithText      = 9
	packageGetProperties     = 7
	packageSetOperation      = 9
	packageSetText           = 16
	packageSetStorageItems   = 23
	packageAddShareCompleted = 6
	packageAddShareCanceled  = 6
	propertiesSetTitle       = 7
	dataPackageOperationCopy = 1
)

const shareManagerClass = "Windows.ApplicationModel.DataTransfer.DataTransferManager"

type shareCOM struct {
	vtable *[packageSetStorageItems + 1]uintptr
}

//go:uintptrescapes
func (obj *shareCOM) call(slot int, args ...uintptr) uint32 {
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return uint32(hr)
}

func (obj *shareCOM) read(slot int) *shareCOM {
	var out *shareCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

func (obj *shareCOM) query(iid *windows.GUID) *shareCOM {
	var out *shareCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[0], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

func (obj *shareCOM) release() { obj.call(2) }

func (obj *shareCOM) managerForWindow(owner uintptr) (*shareCOM, uint32) {
	var manager *shareCOM
	hr, _, _ := syscall.SyscallN(obj.vtable[interopGetForWindow], uintptr(unsafe.Pointer(obj)), owner,
		uintptr(unsafe.Pointer(&iidShareManager)), uintptr(unsafe.Pointer(&manager)))
	return manager, uint32(hr)
}

func newHString(text string) uintptr {
	value, err := windows.UTF16FromString(text)
	if err != nil {
		return 0
	}
	var out uintptr
	hr, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)-1), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return 0
	}
	return out
}

func shareFactory(class string, iid *windows.GUID) *shareCOM {
	name := newHString(class)
	if name == 0 {
		return nil
	}
	defer windowsDeleteString.Call(name)
	var out *shareCOM
	hr, _, _ := roGetFactory.Call(name, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

// shareSupport checks the platform before the renderer advertises sharing.
// A particular window or Windows configuration can still refuse a launch.
func shareSupport() (text, files bool) {
	for _, proc := range []*windows.LazyProc{roInitialize, roUninitialize, roGetFactory, windowsCreateString, windowsDeleteString} {
		if proc.Find() != nil {
			return false, false
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(0) // RO_INIT_SINGLETHREADED
	if int32(hr) >= 0 {
		defer roUninitialize.Call()
	} else if uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE: an apartment already exists.
		return false, false
	}
	interop := shareFactory(shareManagerClass, &iidShareInterop)
	if interop == nil {
		return false, false
	}
	interop.release()
	statics := shareFactory(shareManagerClass, &iidShareStatics)
	if statics == nil {
		return false, false
	}
	defer statics.release()
	var supported byte
	hr, _, _ = syscall.SyscallN(statics.vtable[shareIsSupported], uintptr(unsafe.Pointer(statics)), uintptr(unsafe.Pointer(&supported)))
	if int32(hr) < 0 || supported == 0 {
		return false, false
	}
	storage := shareFactory(storageFileClass, &iidStorageFileStatics)
	if storage == nil {
		return true, false
	}
	storage.release()
	return true, true
}

// WinRT keeps each delegate's address until its last Release. The vtable is
// static, while the pin and root keep the instance valid across native calls.
type shareDelegate struct {
	vtable *[4]uintptr
	refs   atomic.Uint32
	pin    runtime.Pinner
	iid    windows.GUID
	invoke func(*shareCOM)
}

var shareDelegates sync.Map

func (d *shareDelegate) addRef() uintptr { return uintptr(d.refs.Add(1)) }

func (d *shareDelegate) release() uintptr {
	refs := d.refs.Add(^uint32(0))
	if refs == 0 {
		shareDelegates.Delete(d)
		d.pin.Unpin()
	}
	return uintptr(refs)
}

var shareDelegateVTable = [4]uintptr{
	syscall.NewCallback(func(d *shareDelegate, iid *windows.GUID, out **shareDelegate) uintptr {
		*out = nil
		if *iid != d.iid && *iid != iidUnknown && *iid != iidAgile {
			return 0x80004002 // E_NOINTERFACE
		}
		d.addRef()
		*out = d
		return 0
	}),
	syscall.NewCallback((*shareDelegate).addRef),
	syscall.NewCallback((*shareDelegate).release),
	syscall.NewCallback(func(d *shareDelegate, _ *shareCOM, args *shareCOM) uintptr {
		d.invoke(args)
		return 0
	}),
}

type shareSubscription struct {
	source *shareCOM
	slot   int
	token  uint64
}

func (obj *shareCOM) subscribe(slot int, iid windows.GUID, invoke func(*shareCOM)) shareSubscription {
	d := &shareDelegate{vtable: &shareDelegateVTable, iid: iid, invoke: invoke}
	d.refs.Store(1)
	d.pin.Pin(d)
	shareDelegates.Store(d, struct{}{})
	defer d.release()
	token, ok := registerWinRTEvent(obj.vtable[slot], unsafe.Pointer(obj), unsafe.Pointer(d))
	if !ok {
		return shareSubscription{}
	}
	obj.call(1)
	return shareSubscription{source: obj, slot: slot + 1, token: token}
}

func (event shareSubscription) close() {
	if event.source == nil {
		return
	}
	// EventRegistrationToken is an int64 passed by value, including on x86.
	if unsafe.Sizeof(uintptr(0)) == 4 {
		event.source.call(event.slot, uintptr(event.token), uintptr(event.token>>32))
	} else {
		event.source.call(event.slot, uintptr(event.token))
	}
	event.source.release()
}

// registerWinRTEvent calls an add_Event method. The registration token is
// always 64 bits, even when pointers are 32 bits. The caller pins the delegate.
func registerWinRTEvent(method uintptr, source, delegate unsafe.Pointer) (uint64, bool) {
	var token uint64
	hr, _, _ := syscall.SyscallN(method, uintptr(source), uintptr(delegate), uintptr(unsafe.Pointer(&token)))
	return token, int32(hr) >= 0
}
