package winhost

import (
	"image"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const DropFilesMessage = 0x0233 // WM_DROPFILES

var (
	dropShell      = windows.NewLazySystemDLL("shell32.dll")
	dragAccept     = dropShell.NewProc("DragAcceptFiles")
	dragQueryPoint = dropShell.NewProc("DragQueryPoint")
	dragQueryFile  = dropShell.NewProc("DragQueryFileW")
	dragFinish     = dropShell.NewProc("DragFinish")
)

var ShellDropsAvailable = sync.OnceValue(func() bool {
	return dragAccept.Find() == nil && dragQueryPoint.Find() == nil && dragQueryFile.Find() == nil && dragFinish.Find() == nil
})

func AcceptShellDrops(hwnd uintptr, accept bool) {
	var enable uintptr
	if accept {
		enable = 1
	}
	dragAccept.Call(hwnd, enable)
}

// ShellDrop owns the HDROP delivered by WM_DROPFILES. Call Close once.
type ShellDrop uintptr

func (drop ShellDrop) Close() {
	if drop != 0 && dragFinish.Find() == nil {
		dragFinish.Call(uintptr(drop))
	}
}

func (drop ShellDrop) ClientPoint() (image.Point, bool) {
	var pt struct{ X, Y int32 }
	client, _, _ := dragQueryPoint.Call(uintptr(drop), uintptr(unsafe.Pointer(&pt)))
	return image.Pt(int(pt.X), int(pt.Y)), client != 0
}

// SinglePath returns the absolute path of exactly one dropped item.
func (drop ShellDrop) SinglePath() string {
	handle := uintptr(drop)
	if count, _, _ := dragQueryFile.Call(handle, 0xffffffff, 0, 0); count != 1 {
		return ""
	}
	length, _, _ := dragQueryFile.Call(handle, 0, 0, 0)
	if length == 0 || length >= 32767 {
		return ""
	}
	buf := make([]uint16, length+1)
	if n, _, _ := dragQueryFile.Call(handle, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n != length {
		return ""
	}
	path := windows.UTF16ToString(buf)
	if !filepath.IsAbs(path) {
		return ""
	}
	return path
}
