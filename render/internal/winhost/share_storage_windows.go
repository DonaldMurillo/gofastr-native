package winhost

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows SDK declares these interfaces in windows.storage.h,
// windows.foundation.collections.h, and asyncinfo.h.
var (
	iidStorageFileStatics = windows.GUID{Data1: 0x5984c710, Data2: 0xdaf2, Data3: 0x43c8, Data4: [8]byte{0x8b, 0xb4, 0xa4, 0xd3, 0xea, 0xcf, 0xd0, 0x3f}}
	iidStorageItem        = windows.GUID{Data1: 0x4207a996, Data2: 0xca2f, Data3: 0x42f7, Data4: [8]byte{0xbd, 0xe8, 0x8b, 0x10, 0x45, 0x7a, 0x7f, 0x30}}
	iidStorageIterable    = windows.GUID{Data1: 0xbb8b8418, Data2: 0x65d1, Data3: 0x544b, Data4: [8]byte{0xb0, 0x83, 0x6d, 0x17, 0x2f, 0x56, 0x8c, 0x73}}
	iidStorageIterator    = windows.GUID{Data1: 0x05b487c2, Data2: 0x3830, Data3: 0x5d3c, Data4: [8]byte{0x98, 0xda, 0x25, 0xfa, 0x11, 0x54, 0x2d, 0xbd}}
	iidInspectable        = windows.GUID{Data1: 0xaf86e2e0, Data2: 0xb12d, Data3: 0x4c6a, Data4: [8]byte{0x9c, 0x5a, 0xd7, 0xaa, 0x65, 0x10, 0x1e, 0x90}}
	iidAsyncInfo          = windows.GUID{Data1: 0x36, Data4: iidUnknown.Data4}
	shareTaskMemAlloc     = combase.NewProc("CoTaskMemAlloc")
)

const (
	storageFileClass    = "Windows.Storage.StorageFile"
	storageFileFromPath = 6
	asyncGetResults     = 8
	asyncGetStatus      = 7
	asyncCancel         = 9
	asyncStarted        = 0
	asyncCompleted      = 1
)

func storageFileFromPathAsync(factory *shareCOM, path string) *shareCOM {
	name := newHString(path)
	if name == 0 {
		return nil
	}
	defer windowsDeleteString.Call(name)
	var op *shareCOM
	hr, _, _ := syscall.SyscallN(factory.vtable[storageFileFromPath], uintptr(unsafe.Pointer(factory)), name, uintptr(unsafe.Pointer(&op)))
	if int32(hr) < 0 {
		return nil
	}
	return op
}

func asyncStatus(info *shareCOM) (uint32, bool) {
	var status uint32
	hr, _, _ := syscall.SyscallN(info.vtable[asyncGetStatus], uintptr(unsafe.Pointer(info)), uintptr(unsafe.Pointer(&status)))
	return status, int32(hr) >= 0
}

// storageCollection implements the IIterable<IStorageItem> and
// IIterator<IStorageItem> ABI expected by DataPackage.SetStorageItems. Each
// iterator owns references to the same immutable list of storage items.
type storageCollection struct {
	vtable *[10]uintptr
	refs   atomic.Uint32
	pin    runtime.Pinner
	iid    windows.GUID
	items  []*shareCOM
	mu     sync.Mutex
	index  int
}

var storageCollections sync.Map

func newStorageCollection(vtable *[10]uintptr, iid windows.GUID, items []*shareCOM) *storageCollection {
	for _, item := range items {
		item.call(1)
	}
	c := &storageCollection{vtable: vtable, iid: iid, items: items}
	c.refs.Store(1)
	c.pin.Pin(c)
	storageCollections.Store(c, struct{}{})
	return c
}

func (c *storageCollection) addRef() uintptr { return uintptr(c.refs.Add(1)) }

func (c *storageCollection) release() uintptr {
	refs := c.refs.Add(^uint32(0))
	if refs == 0 {
		for _, item := range c.items {
			item.release()
		}
		storageCollections.Delete(c)
		c.pin.Unpin()
	}
	return uintptr(refs)
}

func (c *storageCollection) query(iid *windows.GUID, out **storageCollection) uintptr {
	*out = nil
	if *iid != c.iid && *iid != iidUnknown && *iid != iidInspectable && *iid != iidAgile {
		return 0x80004002 // E_NOINTERFACE
	}
	c.addRef()
	*out = c
	return 0
}

func (c *storageCollection) iids(count *uint32, out *uintptr) uintptr {
	*count = 0
	p, _, _ := shareTaskMemAlloc.Call(unsafe.Sizeof(c.iid))
	*out = p
	if p == 0 {
		return 0x8007000e // E_OUTOFMEMORY
	}
	// The allocation belongs to COM. CopyMemory avoids converting the native
	// allocation address from uintptr to a Go pointer.
	shareCopyMemory.Call(p, uintptr(unsafe.Pointer(&c.iid)), unsafe.Sizeof(c.iid))
	*count = 1
	return 0
}

var shareCopyMemory = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")

func (c *storageCollection) current(out **shareCOM) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	*out = nil
	if c.index == len(c.items) {
		return 0x8000000b // E_BOUNDS
	}
	item := c.items[c.index]
	item.call(1)
	*out = item
	return 0
}

func (c *storageCollection) hasCurrent(out *bool) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	*out = c.index < len(c.items)
	return 0
}

func (c *storageCollection) moveNext(out *bool) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.index < len(c.items) {
		c.index++
	}
	*out = c.index < len(c.items)
	return 0
}

func (c *storageCollection) getMany(capacity uintptr, out **shareCOM, count *uint32) uintptr {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := int(min(capacity, uintptr(len(c.items)-c.index)))
	values := unsafe.Slice(out, n)
	for i := range values {
		item := c.items[c.index+i]
		item.call(1)
		values[i] = item
	}
	c.index += n
	*count = uint32(n)
	return 0
}

var inspectableSlots = [6]uintptr{
	syscall.NewCallback((*storageCollection).query),
	syscall.NewCallback((*storageCollection).addRef),
	syscall.NewCallback((*storageCollection).release),
	syscall.NewCallback((*storageCollection).iids),
	syscall.NewCallback(func(_ *storageCollection, out *uintptr) uintptr { *out = 0; return 0 }),
	syscall.NewCallback(func(_ *storageCollection, out *int32) uintptr { *out = 0; return 0 }),
}

var storageIteratorSlots = [10]uintptr{
	inspectableSlots[0], inspectableSlots[1], inspectableSlots[2], inspectableSlots[3], inspectableSlots[4], inspectableSlots[5],
	syscall.NewCallback((*storageCollection).current),
	syscall.NewCallback((*storageCollection).hasCurrent),
	syscall.NewCallback((*storageCollection).moveNext),
	syscall.NewCallback((*storageCollection).getMany),
}

var storageIterableSlots = [10]uintptr{
	inspectableSlots[0], inspectableSlots[1], inspectableSlots[2], inspectableSlots[3], inspectableSlots[4], inspectableSlots[5],
	syscall.NewCallback(func(c *storageCollection, out **storageCollection) uintptr {
		*out = newStorageCollection(&storageIteratorSlots, iidStorageIterator, c.items)
		return 0
	}),
}
