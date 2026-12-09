package companion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// How often a watched screen reads the tools again. Device lists are
// cheap; an iPhone's app list over Wi-Fi takes seconds.
const (
	devicesEvery = 3 * time.Second
	appsEvery    = 10 * time.Second
	watchTick    = time.Second
)

// live marks a screen as live, with a version that changes when anything
// it shows changes. A tool's internal state that the screen does not show
// leaves the version alone, so the window redraws only for a change the
// person can see.
func live(screen nativeui.Screen) nativeui.Screen {
	screen.Live = nil
	data, err := json.Marshal(screen)
	if err != nil {
		data = []byte(err.Error())
	}
	sum := sha256.Sum256(data)
	screen.Live = &nativeui.Live{Version: hex.EncodeToString(sum[:8])}
	return screen
}

// watch waits for screen's version to differ from the one the window
// shows. Each tick it reads the devices again if the last read is older
// than devicesEvery, and runs more (a device's apps) as well, then builds
// the screen from what was read. It returns when the version changed or
// ctx ends.
func (s *screens) watch(screen nativeui.Render, more func(context.Context, nativeui.Request)) nativeui.Watch {
	return func(ctx context.Context, r nativeui.Request, version string) (string, error) {
		for {
			s.readDevices(ctx)
			if more != nil {
				more(ctx, r)
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			current, err := screen(ctx, r)
			if err != nil {
				return "", err
			}
			if current.Live.Version != version {
				return current.Live.Version, nil
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(watchTick):
			}
		}
	}
}

// readDevices reads the device list again when the kept one is older
// than devicesEvery. A read cut short by ctx keeps the old list, so a
// watch that ends mid-read does not show its own cancellation as a tool
// error.
func (s *screens) readDevices(ctx context.Context) {
	s.mu.Lock()
	fresh := !s.devicesAt.IsZero() && s.now().Sub(s.devicesAt) < devicesEvery
	s.mu.Unlock()
	if fresh {
		return
	}
	devices, errs := s.src.List(ctx)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	s.devices, s.deviceErrs, s.devicesAt = devices, errs, s.now()
	s.mu.Unlock()
}

// readApps reads the watched device's apps again when the kept list is
// older than appsEvery. A failed read keeps the last list and does not
// count as a change: a phone that drops off Wi-Fi for a moment does not
// make the list flicker.
func (s *screens) readApps(ctx context.Context, r nativeui.Request) {
	id := param(r, "device")
	var d devicekit.Device
	s.mu.Lock()
	for _, candidate := range s.devices {
		if candidate.ID == id {
			d = candidate
		}
	}
	cached, ok := s.apps[id]
	s.mu.Unlock()
	if d.ID == "" || !d.Ready() || (ok && s.now().Sub(cached.loaded) < appsEvery) {
		return
	}
	apps, err := s.src.Apps(ctx, d)
	if err != nil || ctx.Err() != nil {
		return
	}
	apps = named(apps, s.builds())
	s.mu.Lock()
	s.apps[id] = appList{apps: apps, loaded: s.now()}
	s.mu.Unlock()
}
