package winhost

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"golang.org/x/sys/windows"
)

var (
	networkCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	// GetIfEntry2Ex arrived in Windows 10 1703; x/sys panics if it is absent.
	networkGetIfEntry2Ex = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetIfEntry2Ex")

	clsidNetworkListManager = windows.GUID{Data1: 0xdcb00c01, Data2: 0x570f, Data3: 0x4a9b, Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b}}
	iidNetworkListManager   = windows.GUID{Data1: 0xdcb00000, Data2: 0x570f, Data3: 0x4a9b, Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b}}
	iidNetworkCostManager   = windows.GUID{Data1: 0xdcb00008, Data2: 0x570f, Data3: 0x4a9b, Data4: [8]byte{0x8d, 0x69, 0x19, 0x9f, 0xdb, 0xa5, 0x72, 0x3b}}
)

// Vtable slots from netlistmgr.h. INetworkListManager extends IDispatch;
// INetworkCostManager extends IUnknown.
const (
	nlmGetConnectivity = 13
	nlmGetCost         = 3
	clsctxAll          = 0x17
)

// NetworkStatusAvailable reports whether this system can create COM objects
// for network snapshots. Network List Manager failures are reported when a
// snapshot runs.
func NetworkStatusAvailable() bool { return networkCoCreateInstance.Find() == nil }

// readNetworkStatus takes one snapshot in a multithreaded COM apartment on a
// dedicated OS thread.
func readNetworkStatus() (network.Result, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	switch err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err {
	case nil, syscall.Errno(windows.S_FALSE):
		defer windows.CoUninitialize()
	case syscall.Errno(windows.RPC_E_CHANGED_MODE):
		// The thread already has an apartment; NLM is usable from either.
	default:
		return network.Result{}, err
	}
	var manager *networkCOM
	hr, _, _ := networkCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidNetworkListManager)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidNetworkListManager)), uintptr(unsafe.Pointer(&manager)))
	if int32(hr) < 0 || manager == nil {
		return network.Result{}, fmt.Errorf("network: Network List Manager HRESULT %#08x", uint32(hr))
	}
	defer manager.release()
	return networkProbe{
		connectivity: func() (uint32, error) {
			var flags uint32
			err := manager.call(nlmGetConnectivity, uintptr(unsafe.Pointer(&flags)))
			return flags, err
		},
		route: defaultRouteInterface,
		cost: func() (uint32, error) {
			costs, err := manager.query(&iidNetworkCostManager)
			if err != nil {
				return 0, err
			}
			defer costs.release()
			var cost uint32
			// A nil destination asks for the machine-wide cost.
			err = costs.call(nlmGetCost, uintptr(unsafe.Pointer(&cost)), 0)
			return cost, err
		},
	}.status()
}

// defaultRouteInterface looks up the interface Windows would route public
// traffic through. The documentation addresses are never contacted.
func defaultRouteInterface() (networkInterface, error) {
	var index uint32
	err := windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: [4]byte{192, 0, 2, 1}}, &index)
	if err != nil {
		err = windows.GetBestInterfaceEx(&windows.SockaddrInet6{Addr: [16]byte{0x20, 0x01, 0x0d, 0xb8, 15: 1}}, &index)
	}
	if err == nil {
		err = networkGetIfEntry2Ex.Find()
	}
	if err != nil {
		return networkInterface{}, err
	}
	row := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
		return networkInterface{}, err
	}
	return networkInterface{Type: row.Type, PhysicalMedium: row.PhysicalMediumType}, nil
}

// networkCOM calls IUnknown and Network List Manager interface slots.
type networkCOM struct{ vtable *[16]uintptr }

//go:uintptrescapes
func (p *networkCOM) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(p.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("network: COM HRESULT %#08x", uint32(hr))
	}
	return nil
}

func (p *networkCOM) release() { syscall.SyscallN(p.vtable[2], uintptr(unsafe.Pointer(p))) }

func (p *networkCOM) query(iid *windows.GUID) (*networkCOM, error) {
	var result *networkCOM
	err := p.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&result)))
	if err == nil && result == nil {
		err = fmt.Errorf("network: interface unavailable")
	}
	return result, err
}
