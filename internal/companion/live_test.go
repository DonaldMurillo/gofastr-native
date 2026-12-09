package companion

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// testClock moves on by step each time it is read, so every read of the
// tools in a watch finds the kept lists old enough to read again.
type testClock struct {
	mu   sync.Mutex
	at   time.Time
	step time.Duration
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(c.step)
	return c.at
}

func watchCommand(screen nativeui.Reply) nativeui.Command {
	return nativeui.Command{Kind: "watch", Instance: screen.Instance, Revision: 1, DataVersion: screen.DataVersion}
}

func (f *fakeSource) setDevices(devices ...devicekit.Device) {
	f.mu.Lock()
	f.devices = devices
	f.mu.Unlock()
}

func TestDeviceListUpdatesWhileWatched(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}}
	clock := &testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), step: devicesEvery}
	r := newRendererAt(t, src, "", clock.now)
	screen := r.open("/devices", nil)
	if screen.DataVersion == "" {
		t.Fatal("the device list is not live")
	}
	src.setDevices(sim, emu)
	reply := r.send(watchCommand(screen))
	if reply.Error != nil || !reply.Changed || reply.DataVersion == screen.DataVersion {
		t.Fatalf("a new emulator: %+v", reply)
	}
	if rows := rowTitles(r.open("/devices", nil)); len(rows) != 2 {
		t.Fatalf("rows after the change: %q", rows)
	}
}

func TestDeviceListWatchIgnoresWhatItDoesNotShow(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}}
	s := &screens{src: src, apps: make(map[string]appList), now: (&testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), step: devicesEvery}).now}
	screen, err := s.devicesScreen(t.Context(), nativeui.Request{})
	if err != nil {
		t.Fatal(err)
	}
	// The simulator's path is not on the screen: changing it is no change.
	moved := sim
	moved.UDID = "OTHER"
	src.setDevices(moved)
	again, _ := s.devicesScreen(t.Context(), nativeui.Request{})
	if again.Live.Version != screen.Live.Version {
		t.Fatal("a detail the list does not show changed its version")
	}
	ctx, cancel := contextWithTimeout(t, 1500*time.Millisecond)
	defer cancel()
	if _, err := s.watch(s.devicesScreen, nil)(ctx, nativeui.Request{}, screen.Live.Version); !errors.Is(err, ctx.Err()) || ctx.Err() == nil {
		t.Fatalf("the watch returned %v before its time ran out", err)
	}
}

func TestAppListUpdatesWhileWatched(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	clock := &testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), step: appsEvery}
	r := newRendererAt(t, src, "", clock.now)
	screen := r.open("/devices/SIM", nil)
	src.mu.Lock()
	src.apps["SIM"] = append(src.apps["SIM"], devicekit.App{ID: "dev.example.chords", Name: "Chords"})
	src.mu.Unlock()
	reply := r.send(watchCommand(screen))
	if reply.Error != nil || !reply.Changed {
		t.Fatalf("a new app: %+v", reply)
	}
	if rows := rowTitles(r.open("/devices/SIM", nil)); len(rows) != 2 {
		t.Fatalf("rows after the change: %q", rows)
	}
}

// A read that fails, as an iPhone that drops off Wi-Fi does, keeps the
// list and is not a change while the list is younger than listTTL.
func TestFailedAppReadIsNoChange(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	clock := &testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}
	s := &screens{src: src, apps: make(map[string]appList), now: clock.now}
	request := nativeui.Request{Route: "/devices/SIM", Params: map[string]string{"device": "SIM"}}
	screen, err := s.deviceScreen(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	src.appsErr = errors.New("tunnel closed")
	src.mu.Unlock()
	clock.mu.Lock()
	clock.at = clock.at.Add(appsEvery + time.Second)
	clock.mu.Unlock()
	s.readApps(t.Context(), request)
	again, err := s.deviceScreen(t.Context(), request)
	if err != nil || again.Live.Version != screen.Live.Version {
		t.Fatalf("a failed read changed the screen: %v, footer %q", err, again.List.Footer)
	}
	if calls := strings.Join(src.calls, ","); !strings.HasSuffix(calls, "apps SIM") {
		t.Fatalf("the watch did not read the apps again: %s", calls)
	}

	// Past listTTL, a watch still compares the kept list and reads the
	// apps only on its own schedule, not again to draw the screen.
	clock.mu.Lock()
	clock.at = clock.at.Add(listTTL)
	clock.mu.Unlock()
	src.mu.Lock()
	src.calls = nil
	src.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	if version, err := s.watch(s.deviceScreen, s.readApps)(ctx, request, screen.Live.Version); err == nil {
		t.Fatalf("a failed read past listTTL changed the version to %q", version)
	}
	src.mu.Lock()
	reads := strings.Count(strings.Join(src.calls, ","), "apps SIM")
	src.mu.Unlock()
	if reads != 1 {
		t.Fatalf("the watch read the apps %d times in two ticks of one interval", reads)
	}
}

func contextWithTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.Context(), d)
}
