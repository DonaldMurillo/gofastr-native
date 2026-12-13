package hostfiles

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

var (
	fileCoCreate        = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	classFileOpen       = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	classFileSave       = windows.GUID{Data1: 0xc0b4e2f3, Data2: 0xba21, Data3: 0x4773, Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	interfaceFileDialog = windows.GUID{Data1: 0x42f85136, Data2: 0xdb7e, Data3: 0x439c, Data4: [8]byte{0x85, 0xf1, 0xe4, 0x07, 0x5d, 0x13, 0x5f, 0xc8}}
	interfaceFileOpen   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

// These vtables follow shobjidl_core.h. The unnamed entries are methods we
// don't call. Only IFileOpenDialog has getResults.
type fileDialogVTable struct {
	queryInterface, addRef, release uintptr
	show, setFileTypes              uintptr
	_                               [4]uintptr
	setOptions, getOptions          uintptr
	_                               [4]uintptr
	setFileName, _, setTitle        uintptr
	_                               [2]uintptr
	getResult                       uintptr
	_                               [6]uintptr
	getResults                      uintptr
}

type shellItemVTable struct {
	queryInterface, addRef, release uintptr
	_, _, getDisplayName            uintptr
}

type shellItemArrayVTable struct {
	queryInterface, addRef, release uintptr
	_                               [4]uintptr
	getCount, getItemAt             uintptr
}

type fileTypeFilter struct {
	label, pattern *uint16
}

// ChooserAvailable reports whether Windows provides the COM entry point.
func ChooserAvailable() bool { return fileCoCreate.Find() == nil }

// Choose shows the native Open or Save As dialog on the owner's window thread.
// The selected path stays in the renderer.
func Choose(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if request.MultiPick != nil {
		return "", nativeui.EffectFailed
	}
	paths, status := choose(owner, request)
	if status != nativeui.EffectCompleted {
		return "", status
	}
	return paths[0], status
}

// ChooseMultiple shows a native Open dialog and returns filesystem paths in
// the order reported by the shell. An over-limit selection is rejected whole.
func ChooseMultiple(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
	if request.MultiPick == nil || request.MultiPick.Validate() != nil {
		return nil, nativeui.EffectFailed
	}
	return choose(owner, request)
}

func choose(owner uintptr, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
	const (
		forceFilesystem = 0x40       // FOS_FORCEFILESYSTEM
		allowMulti      = 0x200      // FOS_ALLOWMULTISELECT
		cancelled       = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		failed          = nativeui.EffectFailed
	)
	if owner == 0 {
		return nil, failed
	}
	// S_FALSE (1) means this thread already has an apartment and still
	// needs a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return nil, failed
	}
	defer windows.CoUninitialize()

	class, iid := &classFileOpen, &interfaceFileDialog
	flags := uint32(forceFilesystem)
	if request.MultiPick != nil {
		iid = &interfaceFileOpen
		flags |= allowMulti
	} else if request.Export != nil || request.StreamExport != nil {
		class = &classFileSave
	}
	var dialog **fileDialogVTable
	if hr, _, _ := fileCoCreate.Call(uintptr(unsafe.Pointer(class)), 0, windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&dialog))); int32(hr) < 0 {
		return nil, failed
	}
	defer syscall.SyscallN((*dialog).release, uintptr(unsafe.Pointer(dialog)))

	var options uint32
	if hr, _, _ := syscall.SyscallN((*dialog).getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options))); int32(hr) < 0 {
		return nil, failed
	}
	if hr, _, _ := syscall.SyscallN((*dialog).setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options|flags)); int32(hr) < 0 {
		return nil, failed
	}
	if !configureFileDialog(dialog, request) {
		return nil, failed
	}
	hr, _, _ := syscall.SyscallN((*dialog).show, uintptr(unsafe.Pointer(dialog)), owner)
	switch {
	case uint32(hr) == cancelled:
		return nil, nativeui.EffectCancelled
	case int32(hr) < 0:
		return nil, failed
	}

	if pick := request.MultiPick; pick != nil {
		paths := selectedPaths(dialog, pick.MaxFiles)
		if len(paths) == 0 {
			return nil, failed
		}
		return paths, nativeui.EffectCompleted
	}
	var item **shellItemVTable
	if hr, _, _ := syscall.SyscallN((*dialog).getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
		return nil, failed
	}
	path := shellItemPath(item)
	if path == "" {
		return nil, failed
	}
	return []string{path}, nativeui.EffectCompleted
}

func selectedPaths(dialog **fileDialogVTable, maxFiles int) []string {
	var items **shellItemArrayVTable
	if hr, _, _ := syscall.SyscallN((*dialog).getResults, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&items))); int32(hr) < 0 {
		return nil
	}
	defer syscall.SyscallN((*items).release, uintptr(unsafe.Pointer(items)))
	var count uint32
	if hr, _, _ := syscall.SyscallN((*items).getCount, uintptr(unsafe.Pointer(items)), uintptr(unsafe.Pointer(&count))); int32(hr) < 0 || count == 0 || count > uint32(maxFiles) {
		return nil
	}
	paths := make([]string, 0, count)
	for index := range count {
		var item **shellItemVTable
		if hr, _, _ := syscall.SyscallN((*items).getItemAt, uintptr(unsafe.Pointer(items)), uintptr(index), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
			return nil
		}
		path := shellItemPath(item)
		if path == "" {
			return nil
		}
		paths = append(paths, path)
	}
	return paths
}

func shellItemPath(item **shellItemVTable) string {
	const fsPath = 0x80058000 // SIGDN_FILESYSPATH
	defer syscall.SyscallN((*item).release, uintptr(unsafe.Pointer(item)))
	var name *uint16
	if hr, _, _ := syscall.SyscallN((*item).getDisplayName, uintptr(unsafe.Pointer(item)), fsPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name)
}

func configureFileDialog(dialog **fileDialogVTable, request nativeui.FileRequest) bool {
	var name string
	if document := request.Export; document != nil {
		name = document.Name
	} else if export := request.StreamExport; export != nil {
		name = export.Name
	}
	if name != "" {
		value, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return false
		}
		hr, _, _ := syscall.SyscallN((*dialog).setFileName, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(value)))
		return int32(hr) >= 0
	}
	var caption string
	var extensions []string
	if pick := request.Pick; pick != nil {
		caption, extensions = pick.Title, pick.Extensions
	} else if pick := request.StreamPick; pick != nil {
		caption, extensions = pick.Title, pick.Extensions
	} else if pick := request.MultiPick; pick != nil {
		caption, extensions = pick.Title, pick.Extensions
	} else if pick := request.PickBookmark; pick != nil {
		caption, extensions = pick.Title, pick.Extensions
	} else {
		return false
	}
	title, err := windows.UTF16PtrFromString(caption)
	if err != nil {
		return false
	}
	hr, _, _ := syscall.SyscallN((*dialog).setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title)))
	if int32(hr) < 0 || len(extensions) == 0 {
		return int32(hr) >= 0
	}
	pattern := "*" + strings.Join(extensions, ";*")
	value, err := windows.UTF16PtrFromString(pattern)
	if err != nil {
		return false
	}
	filter := fileTypeFilter{label: value, pattern: value}
	hr, _, _ = syscall.SyscallN((*dialog).setFileTypes, uintptr(unsafe.Pointer(dialog)), 1, uintptr(unsafe.Pointer(&filter)))
	return int32(hr) >= 0
}
