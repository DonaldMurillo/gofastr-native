package windows

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Main runs app in a window until the window closes and returns the
// process exit code. A generated main package calls it.
func Main(app App) int {
	if err := Run(app); err != nil {
		title, text := wide(app.Name), wide(err.Error())
		messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10) // MB_ICONERROR
		runtime.KeepAlive(title)
		runtime.KeepAlive(text)
		return 1
	}
	return 0
}

// Run opens the window, starts the app with its data in DataDir(app.ID)
// and returns when the window closes, after the app's Stop.
func Run(app App) error {
	if err := app.Validate(); err != nil {
		return fmt.Errorf("windows: %w", err)
	}
	if app.NotificationAreaIcon && !wintray.ValidName(app.Name) {
		return fmt.Errorf("windows: a notification-area icon requires a valid App.Name")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir, err := DataDir(app.ID)
	if err != nil {
		return err
	}
	w, err := newWindow(app)
	if err != nil {
		return err
	}
	w.bindController(dir)
	w.update()
	showWindow.Call(w.hwnd, 1) // SW_SHOWNORMAL
	w.controller.Start(dir)
	if app.NotificationAreaIcon {
		w.startNotificationIcon()
		defer w.removeNotificationIcon()
	}
	return w.loop()
}

func (w *window) bindController(dir string) {
	w.files = &fileWindow{window: w, dataDir: dir}
	if winhost.PDFAvailable() {
		w.pdf.decode = winhost.DecodePDF
	}
	r := rendererWithPDF(w.pdf.decode)
	if w.panes[0].richText == 0 {
		r.Capabilities = maps.Clone(r.Capabilities)
		delete(r.Capabilities, nativeui.CapabilityRichText)
	}
	r.FileDrop = winhost.ShellDropsAvailable()
	w.controller = nativeframe.NewController(r, w.app, w.files, w.runner)
}

// DataDir is the app's private data directory, %LOCALAPPDATA%\<id>,
// created if missing.
func DataDir(id string) (string, error) {
	root, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, id)
	return dir, os.MkdirAll(dir, 0o700)
}
