package shelldrop

import (
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"golang.org/x/sys/windows"
)

// SendShellDrop delivers a WM_DROPFILES fixture and checks that the target
// releases the HDROP before returning.
func SendShellDrop(t *testing.T, hwnd uintptr, x, y int, nonClient bool, paths ...string) {
	t.Helper()
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	sendMessage := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	const headerBytes = 20 // DROPFILES: offset, POINT, fNC, fWide
	data := []uint16{headerBytes, 0, uint16(x), uint16(x >> 16), uint16(y), uint16(y >> 16), 0, 0, 1, 0}
	if nonClient {
		data[6] = 1
	}
	for _, path := range paths {
		wide, err := windows.UTF16FromString(path)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, wide...)
	}
	data = append(data, 0)
	size := uintptr(len(data)) * 2
	handle, _, err := kernel.NewProc("GlobalAlloc").Call(2, size) // GMEM_MOVEABLE
	if handle == 0 {
		t.Fatal(err)
	}
	free := kernel.NewProc("GlobalFree")
	address, _, err := kernel.NewProc("GlobalLock").Call(handle)
	if address == 0 {
		free.Call(handle)
		t.Fatal(err)
	}
	var written uintptr
	writeErr := windows.WriteProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), size, &written)
	kernel.NewProc("GlobalUnlock").Call(handle)
	if writeErr != nil {
		free.Call(handle)
		t.Fatal(writeErr)
	}
	sendMessage.Call(hwnd, winhost.DropFilesMessage, handle, 0)
	if remaining, _, _ := kernel.NewProc("GlobalSize").Call(handle); remaining != 0 {
		free.Call(handle)
		t.Fatal("Windows drop handle was not released")
	}
}
