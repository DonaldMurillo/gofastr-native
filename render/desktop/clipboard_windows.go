package desktop

import (
	"os"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

var (
	getForeground = user32.NewProc("GetForegroundWindow")
	getWindowPID  = user32.NewProc("GetWindowThreadProcessId")
)

func readClipboard() (string, bool) { return winhost.ReadClipboard() }

// writeClipboardText copies editor text while this process owns the
// foreground window.
func writeClipboardText(text string) bool {
	window, _, _ := getForeground.Call()
	if window == 0 {
		return false
	}
	var owner uint32
	getWindowPID.Call(window, uintptr(unsafe.Pointer(&owner)))
	return int(owner) == os.Getpid() && winhost.WriteClipboard(window, text)
}
