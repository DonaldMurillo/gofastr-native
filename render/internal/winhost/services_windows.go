package winhost

import (
	"context"
	"os"
	"syscall"

	"github.com/DonaldMurillo/gofastr-native/device/files"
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
	fileClipboard := windowsBinaryClipboard(cfHDrop)
	services := nativeframe.DesktopServices{
		ReadClipboardFiles: func() nativeui.ServiceResult {
			outcome := clipboardFailure(errClipboardOwner)
			withOwner(func(hwnd uintptr) { outcome = fileClipboard.readFiles(hwnd) })
			return outcome
		},
		WriteClipboardFiles: func(documents []files.Document) nativeui.ServiceResult {
			outcome := clipboardFailure(errClipboardOwner)
			withOwner(func(hwnd uintptr) { outcome = fileClipboard.writeFiles(hwnd, os.TempDir(), documents) })
			return outcome
		},
		ReadClipboard: func() nativeui.ServiceResult {
			var text string
			err := errClipboardOwner
			withOwner(func(hwnd uintptr) { text, err = readClipboardText(hwnd) })
			if err != nil {
				status := nativeui.EffectFailed
				if err == errClipboardOwner {
					status = nativeui.EffectUnsupported
				}
				return nativeui.ServiceResult{Status: status, Message: err.Error()}
			}
			message := "Read text from the clipboard."
			if text == "" {
				message = "The clipboard text is empty."
			}
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message, Clipboard: &sharing.ClipboardResult{Text: text}}
		},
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
		KeepAwake:         NewKeepAwakeGroup().Bind(withOwner),
		ReadDeviceInfo:    readDeviceInfoSnapshot,
		ReadDeviceBattery: readDeviceBatterySnapshot,
		ReadDeviceLocale:  readDeviceLocaleSnapshot,
	}
	if format := clipboardPNGFormat(); format != 0 {
		clipboard := windowsBinaryClipboard(format)
		services.ReadClipboardImage = func() nativeui.ServiceResult {
			outcome := clipboardFailure(errClipboardOwner)
			withOwner(func(hwnd uintptr) { outcome = clipboard.readPNG(hwnd) })
			return outcome
		}
		services.WriteClipboardImage = func(image sharing.ClipboardImage) nativeui.ServiceResult {
			outcome := clipboardFailure(errClipboardOwner)
			withOwner(func(hwnd uintptr) { outcome = clipboard.writePNG(hwnd, image) })
			return outcome
		}
	}
	if post != nil && NetworkStatusAvailable() {
		services.NetworkStatus = networkService(post, readNetworkStatus, networkTimeout)
	}
	textShare, fileShare := shareSupport()
	if textShare {
		share := func(request sharing.Request, answer func(nativeui.EffectStatus)) {
			if request.Validate() != nil || !validShareFilenames(request.Files) {
				answer(nativeui.EffectFailed)
				return
			}
			status := nativeui.EffectFailed
			withOwner(func(hwnd uintptr) {
				status = showShare(hwnd, request, func(outcome nativeui.EffectStatus) {
					post(func() { answer(outcome) })
				})
			})
			if status != "" {
				answer(status)
			}
		}
		services.ShareText = func(title, text string, answer func(nativeui.EffectStatus)) {
			share(sharing.Request{Title: title, Text: text}, answer)
		}
		if fileShare {
			services.ShareFiles = func(request sharing.Request, answer func(nativeui.EffectStatus)) {
				if len(request.Files) == 0 {
					answer(nativeui.EffectFailed)
					return
				}
				share(request, answer)
			}
			services.ShareStreamFiles = StreamFileSharer(context.Background(), withOwner, post, ShareStreamOptions{})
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
