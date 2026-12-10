package windows

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// DesktopServices exposes the capabilities of the Win32 window.
func (w *window) DesktopServices() nativeframe.DesktopServices { return w.services }

func (w *window) platformServices() nativeframe.DesktopServices {
	return winhost.Services(func(use func(uintptr)) {
		// The message loop already runs on the window thread.
		if w.closing {
			use(0)
			return
		}
		use(w.dialogOwner())
	}, w.post)
}
