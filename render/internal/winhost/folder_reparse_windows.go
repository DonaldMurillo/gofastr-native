//go:build windows

package winhost

import (
	"os"
	"syscall"
)

func isReparsePoint(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	if attrs, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && attrs != nil {
		return attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return false
}
