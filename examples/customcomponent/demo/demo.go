// Package demo is the phone app's gomobile binding.
package demo

import (
	"context"
	"errors"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

var state struct {
	sync.RWMutex
	app     *nativeui.App
	runtime *nativeui.Runtime
}

var stopped = errors.New("demo: not started")

func Start(dataDir string) error {
	state.Lock()
	defer state.Unlock()
	if state.app != nil {
		return errors.New("demo: already started")
	}
	app, err := newApp()
	if err != nil {
		return err
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		return err
	}
	state.app, state.runtime = app, runtime
	return nil
}

func Stop() error {
	state.Lock()
	defer state.Unlock()
	state.app, state.runtime = nil, nil
	return nil
}

func Command(payload string) (string, error) {
	state.RLock()
	defer state.RUnlock()
	if state.runtime == nil {
		return "", stopped
	}
	return state.runtime.CommandJSON(context.Background(), payload)
}

func Render(route, values string) (string, error) {
	state.RLock()
	defer state.RUnlock()
	if state.app == nil {
		return "", stopped
	}
	return state.app.RenderJSON(context.Background(), route, values)
}

func Dispatch(route, action, values string) (string, error) {
	state.RLock()
	defer state.RUnlock()
	if state.app == nil {
		return "", stopped
	}
	return state.app.DispatchJSON(context.Background(), route, action, values)
}
