package linux

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Main runs app in a window until the window closes and returns the
// process exit code, printing any error. A generated main package calls
// it.
func Main(app App) int {
	if err := Run(app); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", app.Name, err)
		return 1
	}
	return 0
}

// Run opens the window, starts the app with its data in DataDir(app.ID)
// and returns when the window closes, after the app's Stop. Every GTK call
// runs on the calling goroutine's thread, which Run locks.
func Run(app App) error {
	if err := app.Validate(); err != nil {
		return fmt.Errorf("linux: %w", err)
	}
	if current != nil {
		return errors.New("linux: a window is already running in this process")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir, err := DataDir(app.ID)
	if err != nil {
		return err
	}
	if err := loadGTK(); err != nil {
		return fmt.Errorf("linux: %w", err)
	}
	handlersOnce.Do(makeHandlers)
	w := &window{
		app:            app,
		dir:            dir,
		wantTab:        -1,
		timers:         map[uintptr]uint32{},
		afterRuns:      map[uintptr]func(){},
		dialogs:        map[uintptr]func(int){},
		clipboardReads: map[uintptr]*gtkClipboardReadOp{},
		uriLaunches:    map[uintptr]*gtkURILaunchOp{},
		fileDialogs:    map[uintptr]*gtkFileDialogPending{},
		nativeDialogs:  map[uintptr]*gtkNativeDialogPending{},
	}
	w.services = newServiceManager(&gtkServiceBackend{w: w})
	w.files = newFileManager(w.newGTKFileHost())
	var surf nativeframe.Surface = w
	r := rendererFor(false)
	if gtkFileDialogsAvailable() {
		r = rendererFor(true)
		surf = struct {
			*fileSurface
			nativeframe.ServiceSurface
		}{newFileSurface(w, w.files), w}
	}
	w.controller = nativeframe.NewController(r, app, surf, runner)
	current = w
	// An ID GApplication accepts makes the app single-instance: a second
	// launch shows the running window. Any other ID runs without one.
	var id *byte
	if gApplicationIDIsValid(app.ID) {
		id = cString(app.ID)
	}
	w.gapp = gtkApplicationNew(id, 0)
	runtime.KeepAlive(id)
	connect(w.gapp, "activate", onActivate, 0)
	status := gApplicationRun(w.gapp, 0, 0)
	w.closing = true
	w.finishURIRead("")
	w.services.shutdown()
	w.files.closeAll()
	gObjectUnref(w.gapp)
	if w.main != nil {
		// Release the reference held across tab changes, including any
		// attachment pictures still parented to the main content box.
		w.main.retireMedia()
		gObjectUnref(w.main.box)
	}
	err = w.controller.Shutdown()
	current = nil
	if status != 0 && err == nil {
		err = fmt.Errorf("linux: the application exited with status %d", status)
	}
	return err
}
