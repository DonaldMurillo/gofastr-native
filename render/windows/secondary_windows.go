package windows

import (
	"errors"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// appWindows owns one optional secondary window for the primary window's
// lifetime. The primary controller is the only one that starts and stops Go.
type appWindows struct {
	main, secondary *window
	dataDir         string
	route           string
	quitting        bool
	secondaryErr    error
}

func (w *window) start(dataDir string) {
	w.appWindows = &appWindows{main: w, dataDir: dataDir}
	w.attachController(dataDir)
	w.controller.Start(dataDir)
}

func (w *window) attachController(dataDir string) {
	w.controller = nativeframe.NewController(renderer, w.app, &fileWindow{window: w, dataDir: dataDir}, w.runner)
	w.update()
}

// OpenWindow implements nativeframe.WindowSurface.
func (w *window) OpenWindow(route string) {
	if w.appWindows == nil {
		return
	}
	w.appWindows.openSecondary(route, func(err error) {
		if err != nil {
			w.Alert("Could not open the second window. " + err.Error())
		}
	})
}

func (app *appWindows) openSecondary(route string, ready func(error)) {
	if app.quitting || app.main.closing {
		return
	}
	if w := app.secondary; w != nil {
		if route != app.route {
			ready(errors.New("Close the open second window first."))
			return
		}
		if w.controller.Started() {
			w.activate()
		}
		ready(nil)
		return
	}
	instance, err := initWindowClass()
	if err != nil {
		ready(err)
		return
	}
	w, err := newTopLevel(app.main.app, nil, instance, app.main.hwnd)
	if err != nil {
		ready(err)
		return
	}
	app.secondary, app.route = w, route
	w.appWindows = app
	w.services = w.platformServices()
	w.attachController(app.dataDir)
	w.controller.Connect(route, func(err error) {
		if err != nil {
			w.close()
			ready(err)
			return
		}
		showWindow.Call(w.hwnd, 1) // SW_SHOWNORMAL
		ready(nil)
	})
}

func (app *appWindows) requestClose() {
	if app.quitting || app.main.closing || app.main.checkingClose || app.main.controller.Busy() {
		return
	}
	app.quitting = true
	cancel := func() { app.quitting = false }
	w := app.secondary
	w.checkClose(func() {
		w.close()
		app.main.checkClose(app.main.close, cancel)
	}, cancel)
}
