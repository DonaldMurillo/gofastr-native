// Package devicesnative binds the devices companion's screens for the
// native desktop renderers: the phones, simulators and emulators this
// computer reaches, the apps on them, and the builds gofastr-native made.
//
// Build it with
//
//	gofastr-native build --platform macos --renderer native \
//	    --pkg ./cmd/gofastr-devices/devicesnative --name Devices
//
// Builds are read from the build history (see GOFASTR_NATIVE_HISTORY).
package devicesnative

import (
	"context"
	"errors"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/companion"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

var state struct {
	sync.RWMutex
	app     *nativeui.App
	runtime *nativeui.Runtime
}

var errNotStarted = errors.New("devicesnative: not started")

// Root is the first screen's route.
func Root() string { return companion.Root }

// Start opens the companion. The data directory is not used: devices are
// read from the platform tools, builds from the build history.
func Start(_ string) error {
	state.Lock()
	defer state.Unlock()
	if state.runtime != nil {
		return errors.New("devicesnative: already started")
	}
	// Without a history path the Builds tab says the history is off.
	history, _ := buildhistory.DefaultPath()
	app, err := companion.NewApp(devicekit.Tools{}, history)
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

// Stop ends the companion.
func Stop() error {
	state.Lock()
	defer state.Unlock()
	state.app, state.runtime = nil, nil
	return nil
}

// Command runs one renderer command (see docs/mobile-runtime.md).
func Command(payload string) (string, error) {
	state.RLock()
	runtime := state.runtime
	state.RUnlock()
	if runtime == nil {
		return "", errNotStarted
	}
	return runtime.CommandJSON(context.Background(), payload)
}

// Handle runs one renderer command directly without JSON marshaling.
func Handle(ctx context.Context, command nativeui.Command) nativeui.Reply {
	state.RLock()
	runtime := state.runtime
	state.RUnlock()
	if runtime == nil {
		return nativeui.Reply{
			Version: nativeui.ProtocolVersion,
			Error:   &nativeui.ActionError{Code: "not_started", Message: errNotStarted.Error()},
		}
	}
	return runtime.Handle(ctx, command)
}

// Render draws one screen, for renderers without the command protocol.
func Render(route, values string) (string, error) {
	state.RLock()
	app := state.app
	state.RUnlock()
	if app == nil {
		return "", errNotStarted
	}
	return app.RenderJSON(context.Background(), route, values)
}

// Dispatch runs one action, for renderers without the command protocol.
func Dispatch(route, action, values string) (string, error) {
	state.RLock()
	app := state.app
	state.RUnlock()
	if app == nil {
		return "", errNotStarted
	}
	return app.DispatchJSON(context.Background(), route, action, values)
}
