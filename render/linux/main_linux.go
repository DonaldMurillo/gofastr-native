package linux

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// Main runs app in a window until the last window closes and returns the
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
// and returns when the last window closes, after the app's Stop. Every GTK call
// runs on the calling goroutine's thread, which Run locks.
func Run(app App) error {
	if err := app.Validate(); err != nil {
		return fmt.Errorf("linux: %w", err)
	}
	if app.NotificationAreaIcon && !validTrayName(app.Name) {
		return errors.New("linux: NotificationAreaIcon requires a non-empty App.Name")
	}
	if len(windows) != 0 {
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
	// An ID GApplication accepts makes the app single-instance: a second
	// launch shows the running window. Any other ID runs without one.
	var id *byte
	if gApplicationIDIsValid(app.ID) {
		id = cString(app.ID)
	}
	gapp := gtkApplicationNew(id, 0)
	runtime.KeepAlive(id)
	defer gObjectUnref(gapp)
	group := &application{}
	newAppWindow(group, nextID(), gapp, app, dir, "")
	connect(gapp, "activate", onActivate, 0)
	return group.run(gapp)
}

func (group *application) run(gapp uintptr) error {
	status := gApplicationRun(gapp, 0, 0)
	// A remote activation can return without creating any widgets.
	for _, w := range windows {
		w.destroy()
	}
	err := group.err
	if group.stop != nil {
		err = errors.Join(err, group.stop())
	}
	if status != 0 && err == nil {
		err = fmt.Errorf("linux: the application exited with status %d", status)
	}
	return err
}

type application struct {
	windowSessions
	err error
}

func newAppWindow(group *application, id, gapp uintptr, app App, dir, route string) *window {
	w := &window{
		id:             id,
		group:          group,
		route:          route,
		gapp:           gapp,
		app:            app,
		dir:            dir,
		wantTab:        -1,
		timers:         map[uintptr]uint32{},
		afterRuns:      map[uintptr]func(){},
		dialogs:        map[uintptr]func(int){},
		clipboardReads: map[uintptr]*gtkClipboardReadOp{},
		uriLaunches:    map[uintptr]*gtkURILaunchOp{},
		fileShares:     map[uintptr]*gtkFileShareOp{},
		fileDialogs:    map[uintptr]*gtkFileDialogPending{},
		nativeDialogs:  map[uintptr]*gtkNativeDialogPending{},
	}
	w.services = newServiceManager(&gtkServiceBackend{w: w})
	w.services.shareBaseDir = w.dir
	w.files = newFileManager(w.newGTKFileHost())
	var surf nativeframe.Surface = w
	filesAvailable := gtkFileDialogsAvailable()
	if filesAvailable {
		surf = struct {
			*fileSurface
			nativeframe.ServiceSurface
			nativeframe.WindowSurface
		}{newFileSurface(w, w.files), w, w}
	}
	w.controller = nativeframe.NewController(
		rendererForCapabilities(filesAvailable, gtkMultiFileDialogsAvailable(), gtkFolderDialogsAvailable()),
		group.controllerApp(app), surf, w.runner,
	)
	windows[id] = w
	return w
}

// OpenWindow implements nativeframe.WindowSurface. A pending Connect owns
// its route and a hidden GtkApplicationWindow until the first frame arrives.
func (w *window) OpenWindow(route string) {
	if w.closing || w.group == nil {
		return
	}
	id := nextID()
	owner, err := w.group.reserve(route, id)
	if err != nil {
		w.Alert(err.Error())
		return
	}
	if owner != id {
		existing := windows[owner]
		if !existing.closing && existing.controller.Started() {
			gtkWindowPresent(existing.top())
		}
		return
	}
	child := newAppWindow(w.group, id, w.gapp, w.app, w.dir, route)
	child.build()
	child.controller.Connect(route, func(err error) {
		if err == nil {
			gtkWindowPresent(child.win)
			return
		}
		child.destroy()
		if !w.closing {
			w.Alert("Could not open the window. " + err.Error())
		}
	})
}

func (w *window) requestClose() {
	if w.closing || w.checkingClose || len(w.dialogs) != 0 || w.present != nil {
		return
	}
	w.checkingClose = true
	w.controller.CloseWithCancel(func() {
		w.closing = true
		w.syncAppMenu()
		post(w.destroy)
	}, func() { w.checkingClose = false })
}

func (w *window) destroy() {
	if windows[w.id] != w {
		return
	}
	w.closing = true
	w.stopTray()
	w.finishURIRead("")
	if w.services != nil {
		w.services.shutdown()
	}
	if w.files != nil {
		w.files.closeAll()
	}
	if w.win != 0 {
		for _, p := range w.panes() {
			w.teardownPane(p)
		}
		w.disconnectPaint()
		// The exported action group may outlive its GtkApplicationWindow.
		// Drop its actions and their activate handlers before destruction.
		for _, name := range []string{"back", "run", "row-action", "menu"} {
			gActionMapRemoveAction(w.win, name)
		}
		gtkWindowDestroy(w.win)
	}
	if w.main != nil {
		gObjectUnref(w.main.box)
	}
	err := w.controller.Shutdown()
	for _, source := range w.timers {
		gSourceRemove(source)
	}
	clear(w.timers)
	clear(w.afterRuns)
	delete(windows, w.id)
	if w.group != nil {
		delete(w.group.routes, w.route)
		w.group.err = errors.Join(w.group.err, err)
	}
}
