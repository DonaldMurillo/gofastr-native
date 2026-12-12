package windows

import "github.com/DonaldMurillo/gofastr-native/render/nativeframe"

// Win32 WM_SIZE wParam values used for foreground speech visibility.
const (
	sizeRestored  = 0
	sizeMinimized = 1
	sizeMaximized = 2
)

// applyWindowSizeVisibility updates the controller's foreground visibility
// from a Win32 WM_SIZE wParam so minimizing cancels active speech and
// restoring re-enables it.
func applyWindowSizeVisibility(c *nativeframe.Controller, sizeType uintptr) {
	if c == nil {
		return
	}
	switch sizeType {
	case sizeMinimized:
		c.SetWindowVisible(false)
	case sizeRestored, sizeMaximized:
		c.SetWindowVisible(true)
	}
}

// applyWindowShowVisibility updates the controller's foreground visibility
// from a Win32 WM_SHOWWINDOW event so hiding the window cancels active speech.
func applyWindowShowVisibility(c *nativeframe.Controller, shown, minimized bool) {
	if c == nil {
		return
	}
	c.SetWindowVisible(shown && !minimized)
}
