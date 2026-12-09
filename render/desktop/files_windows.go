package desktop

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

var (
	fileCoCreate        = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	classFileOpen       = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	classFileSave       = windows.GUID{Data1: 0xc0b4e2f3, Data2: 0xba21, Data3: 0x4773, Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	interfaceFileDialog = windows.GUID{Data1: 0x42f85136, Data2: 0xdb7e, Data3: 0x439c, Data4: [8]byte{0x85, 0xf1, 0xe4, 0x07, 0x5d, 0x13, 0x5f, 0xc8}}
)

// These vtables follow IFileDialog (including IModalWindow) and IShellItem
// in shobjidl_core.h. The unnamed entries are methods we don't call.
type fileDialogVTable struct {
	queryInterface, addRef, release uintptr
	show, setFileTypes              uintptr
	_                               [4]uintptr
	setOptions, getOptions          uintptr
	_                               [4]uintptr
	setFileName, _, setTitle        uintptr
	_                               [2]uintptr
	getResult                       uintptr
}

type shellItemVTable struct {
	queryInterface, addRef, release uintptr
	_, _, getDisplayName            uintptr
}

type fileTypeFilter struct {
	label, pattern *uint16
}

func platformFileDialog() fileDialog {
	if fileCoCreate.Find() != nil {
		return nil
	}
	return func(request nativeui.FileRequest) (path string, status nativeui.EffectStatus) {
		ebiten.RunOnMainThread(func() {
			path, status = showFileDialog(findGPUWindow(), request)
		})
		return path, status
	}
}

func showFileDialog(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	const (
		forceFilesystem = 0x40       // FOS_FORCEFILESYSTEM
		fsPath          = 0x80058000 // SIGDN_FILESYSPATH
		cancelled       = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		failed          = nativeui.EffectFailed
	)
	if owner == 0 {
		return "", failed
	}
	// S_FALSE (1) means this thread already has an apartment and still
	// needs a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return "", failed
	}
	defer windows.CoUninitialize()

	class := &classFileOpen
	if request.Export != nil {
		class = &classFileSave
	}
	var dialog **fileDialogVTable
	if hr, _, _ := fileCoCreate.Call(uintptr(unsafe.Pointer(class)), 0, windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&interfaceFileDialog)), uintptr(unsafe.Pointer(&dialog))); int32(hr) < 0 {
		return "", failed
	}
	defer syscall.SyscallN((*dialog).release, uintptr(unsafe.Pointer(dialog)))

	var options uint32
	if hr, _, _ := syscall.SyscallN((*dialog).getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options))); int32(hr) < 0 {
		return "", failed
	}
	if hr, _, _ := syscall.SyscallN((*dialog).setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options|forceFilesystem)); int32(hr) < 0 {
		return "", failed
	}
	if !configureFileDialog(dialog, request) {
		return "", failed
	}
	hr, _, _ := syscall.SyscallN((*dialog).show, uintptr(unsafe.Pointer(dialog)), owner)
	switch {
	case uint32(hr) == cancelled:
		return "", nativeui.EffectCancelled
	case int32(hr) < 0:
		return "", failed
	}

	var item **shellItemVTable
	if hr, _, _ := syscall.SyscallN((*dialog).getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
		return "", failed
	}
	defer syscall.SyscallN((*item).release, uintptr(unsafe.Pointer(item)))
	var name *uint16
	if hr, _, _ := syscall.SyscallN((*item).getDisplayName, uintptr(unsafe.Pointer(item)), fsPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 {
		return "", failed
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	path := windows.UTF16PtrToString(name)
	if path == "" {
		return "", failed
	}
	return path, nativeui.EffectCompleted
}

func configureFileDialog(dialog **fileDialogVTable, request nativeui.FileRequest) bool {
	if document := request.Export; document != nil {
		name := wide(document.Name)
		hr, _, _ := syscall.SyscallN((*dialog).setFileName, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(name)))
		return int32(hr) >= 0
	}
	pick := request.Pick
	if pick == nil {
		return false
	}
	title, err := windows.UTF16PtrFromString(pick.Title)
	if err != nil {
		return false
	}
	hr, _, _ := syscall.SyscallN((*dialog).setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title)))
	if int32(hr) < 0 || len(pick.Extensions) == 0 {
		return int32(hr) >= 0
	}
	pattern := "*" + strings.Join(pick.Extensions, ";*")
	filter := fileTypeFilter{label: wide(pattern), pattern: wide(pattern)}
	hr, _, _ = syscall.SyscallN((*dialog).setFileTypes, uintptr(unsafe.Pointer(dialog)), 1, uintptr(unsafe.Pointer(&filter)))
	return int32(hr) >= 0
}
