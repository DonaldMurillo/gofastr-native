//go:build windows

package winhost

import (
	"syscall"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

const (
	fosNoChangeDir      uint32 = 0x00000008 // FOS_NOCHANGEDIR
	fosPickFolders      uint32 = 0x00000020 // FOS_PICKFOLDERS
	fosForceFilesystem  uint32 = 0x00000040 // FOS_FORCEFILESYSTEM
	fosPathMustExist    uint32 = 0x00000800 // FOS_PATHMUSTEXIST
	folderDialogOptions uint32 = fosPickFolders | fosForceFilesystem | fosPathMustExist | fosNoChangeDir

	folderDialogCancelled uint32 = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	folderDialogFSPath    uint32 = 0x80058000 // SIGDN_FILESYSPATH
)

var (
	folderCoCreate      = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidIFileOpenDialog  = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
)

// These vtables follow shobjidl_core.h for IFileOpenDialog and IShellItem.
type folderDialogVTable struct {
	queryInterface, addRef, release uintptr
	show, setFileTypes              uintptr
	_                               [4]uintptr
	setOptions, getOptions          uintptr
	_                               [4]uintptr
	setFileName, _, setTitle        uintptr
	_                               [2]uintptr
	getResult                       uintptr
}

type folderShellItemVTable struct {
	queryInterface, addRef, release uintptr
	_, _, getDisplayName            uintptr
}

// FolderChooserAvailable reports whether Windows provides COM for IFileOpenDialog.
func FolderChooserAvailable() bool { return folderCoCreate.Find() == nil }

// ChooseFolder opens the native Windows folder picker via IFileOpenDialog
// parented to owner. The selected folder path remains inside the host.
func ChooseFolder(owner uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if owner == 0 || request.FolderPick == nil || request.FolderPick.Validate() != nil {
		return "", nativeui.EffectFailed
	}
	// S_FALSE (1) means this thread already has an STA apartment and still
	// needs a matching CoUninitialize call.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return "", nativeui.EffectFailed
	}
	defer windows.CoUninitialize()

	var dialog **folderDialogVTable
	if hr, _, _ := folderCoCreate.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		windows.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
		uintptr(unsafe.Pointer(&dialog)),
	); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}
	defer syscall.SyscallN((*dialog).release, uintptr(unsafe.Pointer(dialog)))

	var options uint32
	if hr, _, _ := syscall.SyscallN((*dialog).getOptions, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&options))); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}
	if hr, _, _ := syscall.SyscallN((*dialog).setOptions, uintptr(unsafe.Pointer(dialog)), uintptr(options|folderDialogOptions)); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}
	title, err := windows.UTF16PtrFromString(request.FolderPick.Title)
	if err != nil {
		return "", nativeui.EffectFailed
	}
	if hr, _, _ := syscall.SyscallN((*dialog).setTitle, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(title))); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}

	hr, _, _ := syscall.SyscallN((*dialog).show, uintptr(unsafe.Pointer(dialog)), owner)
	switch {
	case uint32(hr) == folderDialogCancelled:
		return "", nativeui.EffectCancelled
	case int32(hr) < 0:
		return "", nativeui.EffectFailed
	}

	var item **folderShellItemVTable
	if hr, _, _ := syscall.SyscallN((*dialog).getResult, uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}
	defer syscall.SyscallN((*item).release, uintptr(unsafe.Pointer(item)))

	var name *uint16
	if hr, _, _ := syscall.SyscallN((*item).getDisplayName, uintptr(unsafe.Pointer(item)), uintptr(folderDialogFSPath), uintptr(unsafe.Pointer(&name))); int32(hr) < 0 {
		return "", nativeui.EffectFailed
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))

	path := windows.UTF16PtrToString(name)
	if path == "" {
		return "", nativeui.EffectFailed
	}
	return path, nativeui.EffectCompleted
}
