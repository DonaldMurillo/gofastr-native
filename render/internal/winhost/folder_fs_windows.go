//go:build windows

package winhost

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type folderDir struct{ *os.File }

// Omitting FILE_SHARE_DELETE keeps an opened directory in place.
const folderReadSharing = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE

func openFolderRoot(name string) (*folderDir, error) {
	// The picker can return long drive and UNC paths.
	openName := name
	if !strings.HasPrefix(name, `\\?\`) {
		if unc, ok := strings.CutPrefix(name, `\\`); ok {
			openName = `\\?\UNC\` + unc
		} else {
			openName = `\\?\` + name
		}
	}
	name16, err := windows.UTF16PtrFromString(openName)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name16, windows.GENERIC_READ, folderReadSharing, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return &folderDir{os.NewFile(uintptr(handle), name)}, nil
}

func (dir *folderDir) lstat(name string) (os.FileInfo, error) {
	file, err := dir.openChild(name, windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, folderReadSharing|windows.FILE_SHARE_DELETE, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func (dir *folderDir) openDir(name string) (*folderDir, error) {
	file, err := dir.openChild(name, windows.FILE_GENERIC_READ, folderReadSharing, windows.FILE_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	return &folderDir{file}, nil
}

func (dir *folderDir) openSource(name string) (*os.File, error) {
	// Copy from a handle that excludes writers and renames until EOF.
	return dir.openChild(name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_NON_DIRECTORY_FILE)
}

func (dir *folderDir) openChild(name string, access, sharing, options uint32) (*os.File, error) {
	return dir.child(name, access, sharing, windows.FILE_OPEN, options)
}

func (dir *folderDir) child(name string, access, sharing, disposition, options uint32) (*os.File, error) {
	// Open one component relative to the verified parent handle. Opening the
	// reparse point itself lets the caller reject it using handle metadata.
	name16, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		ObjectName:    name16,
		Attributes:    windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, access, &attrs, &windows.IO_STATUS_BLOCK{}, nil, 0, sharing, disposition,
		options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(dir)
	fileName := filepath.Join(dir.Name(), name)
	if err != nil {
		if status, ok := err.(windows.NTStatus); ok {
			err = status.Errno()
		}
		return nil, &os.PathError{Op: "openat", Path: fileName, Err: err}
	}
	return os.NewFile(uintptr(handle), fileName), nil
}

func isReparsePoint(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	if attrs, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && attrs != nil {
		return attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}
