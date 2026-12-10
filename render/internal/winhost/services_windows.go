package winhost

import (
	"syscall"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

// Services runs each operation on the owning window's thread. withOwner
// synchronously supplies that window's HWND, or zero if it is unavailable.
// post returns asynchronous outcomes to the controller's thread.
func Services(withOwner func(func(uintptr)), post func(func())) nativeframe.DesktopServices {
	services := nativeframe.DesktopServices{
		WriteClipboard: func(text string) (ok bool) {
			withOwner(func(hwnd uintptr) { ok = WriteClipboard(hwnd, text) })
			return ok
		},
		OpenURL: func(url string) (ok bool) {
			if (links.Open{URL: url}).Validate() != nil {
				return false
			}
			withOwner(func(hwnd uintptr) { ok = openURL(hwnd, url) })
			return ok
		},
	}
	if ShareAvailable() {
		services.ShareText = func(title, text string, answer func(nativeui.EffectStatus)) {
			if (sharing.Request{Title: title, Text: text}).Validate() != nil {
				answer(nativeui.EffectFailed)
				return
			}
			status := nativeui.EffectFailed
			withOwner(func(hwnd uintptr) {
				status = showTextShare(hwnd, title, text, func(outcome nativeui.EffectStatus) {
					post(func() { answer(outcome) })
				})
			})
			if status != "" {
				answer(status)
			}
		}
	}
	return services
}

// openURL hands an already validated HTTP(S) URL to the Windows handler.
func openURL(hwnd uintptr, url string) bool {
	if hwnd == 0 {
		return false
	}
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return false
	}
	// Shell extensions can require an STA. S_FALSE means this thread already
	// has one and still needs a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return false
	}
	defer windows.CoUninitialize()
	verb, _ := windows.UTF16PtrFromString("open")
	return windows.ShellExecute(windows.Handle(hwnd), verb, target, nil, nil, windows.SW_SHOWNORMAL) == nil
}
