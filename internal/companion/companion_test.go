package companion

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

var (
	phone = devicekit.Device{Platform: devicekit.IOS, Kind: devicekit.Physical, ID: "PHONE", UDID: "UDID-1", Name: "Phone",
		Type: "iPhone", OSVersion: "27.1", Transport: devicekit.Network, State: "disconnected", Paired: true, DeveloperMode: "enabled"}
	sim = devicekit.Device{Platform: devicekit.IOS, Kind: devicekit.Simulator, ID: "SIM", UDID: "SIM", Name: "Sim",
		Type: "iPhone", OSVersion: "27.0", State: "Booted", Available: true}
	emu = devicekit.Device{Platform: devicekit.Android, Kind: devicekit.Emulator, ID: "emulator-5554", Name: "Pixel", OSVersion: "15", State: "device"}
	off = devicekit.Device{Platform: devicekit.Android, Kind: devicekit.Physical, ID: "R5CT", Name: "R5CT", State: "unauthorized"}
)

var notes = devicekit.App{ID: "dev.example.notes", Name: "Notes", Version: "1.0", Build: "1", Path: "/sim/Notes.app"}

type fakeSource struct {
	mu      sync.Mutex
	devices []devicekit.Device
	errs    []error
	apps    map[string][]devicekit.App
	logs    string
	fail    error
	appsErr error
	calls   []string
}

func (f *fakeSource) record(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeSource) List(context.Context) ([]devicekit.Device, []error) {
	f.record("list")
	return f.devices, f.errs
}

func (f *fakeSource) Apps(_ context.Context, d devicekit.Device) ([]devicekit.App, error) {
	f.record("apps " + d.ID)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.appsErr != nil {
		return nil, f.appsErr
	}
	return f.apps[d.ID], nil
}

func (f *fakeSource) Launch(_ context.Context, d devicekit.Device, id string) error {
	f.record("launch " + d.ID + " " + id)
	return f.fail
}

func (f *fakeSource) Install(_ context.Context, d devicekit.Device, path string) error {
	f.record("install " + d.ID + " " + filepath.Base(path))
	return f.fail
}

func (f *fakeSource) Uninstall(_ context.Context, d devicekit.Device, id string) error {
	f.record("uninstall " + d.ID + " " + id)
	f.mu.Lock()
	f.apps[d.ID] = nil
	f.mu.Unlock()
	return f.fail
}

func (f *fakeSource) Logs(_ context.Context, d devicekit.Device, a devicekit.App) (string, error) {
	f.record("logs " + d.ID + " " + a.ID)
	return f.logs, f.fail
}

func (f *fakeSource) took(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == s {
			return true
		}
	}
	return false
}

func writeHistory(t *testing.T, records ...buildhistory.Record) string {
	path := filepath.Join(t.TempDir(), "builds.jsonl")
	for _, r := range records {
		if err := buildhistory.Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func touchApp(t *testing.T, name string) string {
	path := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Info.plist"), []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCompatible(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	app := touchApp(t, "Notes.app")
	apk := filepath.Join(t.TempDir(), "notes.apk")
	if err := os.WriteFile(apk, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	signed := func(kind string, expiry time.Time, devices ...string) *buildhistory.Signing {
		return &buildhistory.Signing{ProfileKind: kind, Expiry: expiry, Devices: devices}
	}
	later := now.AddDate(0, 1, 0)
	cases := []struct {
		r    buildhistory.Record
		d    devicekit.Device
		want string
	}{
		{buildhistory.Record{Platform: "ios-device", App: app, Signing: signed("development", later, "UDID-1")}, phone, ""},
		{buildhistory.Record{Platform: "ios-device", App: app, Signing: signed("enterprise", later)}, phone, ""},
		{buildhistory.Record{Platform: "ios-device", App: app}, phone, ""},
		{buildhistory.Record{Platform: "ios-device", App: app, Signing: signed("development", later, "OTHER")}, phone, "does not list this iPhone"},
		{buildhistory.Record{Platform: "ios-device", App: app, Signing: signed("development", now.AddDate(0, 0, -1), "UDID-1")}, phone, "expired"},
		{buildhistory.Record{Platform: "ios-device", App: app, Signing: signed("app-store", later)}, phone, "App Store"},
		{buildhistory.Record{Platform: "ios-sim", Artifact: app}, phone, "not an iPhone"},
		{buildhistory.Record{Platform: "ios-sim", Artifact: app}, sim, ""},
		{buildhistory.Record{Platform: "ios-device", App: app}, sim, "not the simulator"},
		{buildhistory.Record{Platform: "android-emu", Artifact: apk}, emu, ""},
		{buildhistory.Record{Platform: "android-device", Artifact: apk}, emu, ""},
		{buildhistory.Record{Platform: "android-device", Artifact: "notes.aab"}, emu, "App Bundle"},
		{buildhistory.Record{Platform: "ios-sim", Artifact: app}, emu, "not Android"},
		{buildhistory.Record{Platform: "ios-sim", Artifact: filepath.Join(app, "gone.app")}, sim, "no longer at"},
	}
	for i, c := range cases {
		ok, why := Compatible(c.r, c.d, now)
		if ok != (c.want == "") || !strings.Contains(why, c.want) {
			t.Errorf("case %d: ok %v why %q, want %q", i, ok, why, c.want)
		}
	}
}

// Two builds of one app share an output path; only the build whose files
// are still there can be installed.
func TestReplacedBuildIsNotInstallable(t *testing.T) {
	app := touchApp(t, "Notes.app")
	plist := filepath.Join(app, "Info.plist")
	write := func(when time.Time) time.Time {
		if err := os.WriteFile(plist, []byte("<plist/>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(plist, when, when); err != nil {
			t.Fatal(err)
		}
		stamp, err := buildhistory.Stamp(app)
		if err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	first := buildhistory.Record{Platform: "ios-sim", Artifact: app, Stamp: write(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))}
	second := buildhistory.Record{Platform: "ios-sim", Artifact: app, Stamp: write(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))}
	if ok, why := Compatible(first, sim, time.Now()); ok || !strings.Contains(why, "a later build replaced it") {
		t.Fatalf("older build: %v %q", ok, why)
	}
	if ok, why := Compatible(second, sim, time.Now()); !ok {
		t.Fatalf("current build: %q", why)
	}
	legacy := buildhistory.Record{Platform: "ios-sim", Artifact: app}
	if ok, _ := Compatible(legacy, sim, time.Now()); !ok {
		t.Fatal("a record without a stamp is refused")
	}
}
