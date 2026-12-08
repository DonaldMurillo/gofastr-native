package companion

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/render/desktop"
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

func newTestWindow(t *testing.T, src *fakeSource, history string) *Window {
	w := New(t.Context(), src, history)
	w.now = func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) }
	return w
}

func TestRefreshSelectsFirstReadyDeviceAndListsApps(t *testing.T) {
	src := &fakeSource{
		devices: []devicekit.Device{off, phone, sim},
		errs:    []error{errors.New("adb: tool not installed")},
		apps:    map[string][]devicekit.App{"PHONE": {notes}},
	}
	w := newTestWindow(t, src, "")
	w.Refresh()
	w.wait()
	v := w.View()
	if v.Table.Count != 3 || v.Table.Selected != 1 || v.Table.Cell(1, 1) != "iPhone · Wi-Fi" || v.Table.Cell(0, 3) != "Allow USB debugging on the phone" {
		t.Fatalf("devices table: count %d selected %d", v.Table.Count, v.Table.Selected)
	}
	if !strings.Contains(v.Status, "3 devices") || !strings.Contains(v.Status, "adb: tool not installed") {
		t.Fatalf("status %q", v.Status)
	}
	if !strings.Contains(v.Detail.Text, "Developer Mode: enabled") || !strings.Contains(v.Detail.Text, "UDID: UDID-1") {
		t.Fatalf("detail %q", v.Detail.Text)
	}
	if !src.took("apps PHONE") {
		t.Fatalf("calls %q", src.calls)
	}

	w.setTab(AppsTab)
	v = w.View()
	if v.Table.Count != 1 || v.Table.Cell(0, 1) != notes.ID || v.Status != "1 app on Phone" {
		t.Fatalf("apps: %d rows, status %q", v.Table.Count, v.Status)
	}
	if v.Filter.Selected != 1 || v.Filter.Options[1] != "Phone · Ready" {
		t.Fatalf("device choice %+v", v.Filter)
	}

	// Choosing a device that is not ready explains instead of listing.
	v.Filter.Change(0)
	w.wait()
	v = w.View()
	if v.Table.Count != 0 || !strings.Contains(v.Detail.Text, "not ready: Allow USB debugging") {
		t.Fatalf("not ready view: %q", v.Detail.Text)
	}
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

func TestInstallLatestBuildPicksTheOneThatFits(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	phoneApp := touchApp(t, "Notes.app")
	simApp := touchApp(t, "Notes.app")
	history := writeHistory(t,
		buildhistory.Record{Time: when, Command: "build", Platform: "ios-device", ID: notes.ID, Name: "Notes", Version: "1.0", Build: 1,
			Artifact: phoneApp + ".ipa", App: phoneApp, Signing: &buildhistory.Signing{ProfileKind: "development", Devices: []string{"UDID-1"}, Expiry: when.AddDate(0, 6, 0)}},
		buildhistory.Record{Time: when.Add(time.Hour), Command: "run", Platform: "ios-sim", ID: notes.ID, Name: "Notes", Version: "1.1", Build: 2, Artifact: simApp},
	)
	src := &fakeSource{devices: []devicekit.Device{phone, sim}, apps: map[string][]devicekit.App{"PHONE": {notes}, "SIM": {notes}}}
	w := newTestWindow(t, src, history)
	w.Refresh()
	w.wait()
	w.setTab(AppsTab)
	w.View().Table.Select(0)
	v := w.View()
	if !strings.Contains(v.Detail.Text, "Latest build: Notes 1.0 (1)") || !button(t, v, "Log").Disabled {
		t.Fatalf("phone detail %q, buttons %+v", v.Detail.Text, v.Buttons)
	}
	if button(t, v, "Install latest build").Disabled {
		t.Fatal("install button disabled")
	}
	button(t, v, "Install latest build").Press()
	w.wait()
	if !src.took("install PHONE Notes.app") || w.View().Status != "Installed Notes 1.0 (1) on Phone." {
		t.Fatalf("calls %q status %q", src.calls, w.View().Status)
	}

	// On the simulator the newer simulator build is the one offered.
	w.View().Filter.Change(1)
	w.wait()
	w.View().Table.Select(0)
	if v := w.View(); !strings.Contains(v.Detail.Text, "Latest build: Notes 1.1 (2)") {
		t.Fatalf("sim detail %q", v.Detail.Text)
	}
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

func TestUninstallAsksFirst(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	w := newTestWindow(t, src, "")
	w.Refresh()
	w.wait()
	w.setTab(AppsTab)
	w.View().Table.Select(0)
	button(t, w.View(), "Uninstall…").Press()
	w.wait()
	if src.took("uninstall SIM " + notes.ID) {
		t.Fatal("uninstalled without asking")
	}
	w.mu.Lock()
	asking := w.confirm != nil
	w.mu.Unlock()
	if !asking {
		t.Fatal("no confirmation dialog")
	}
	// The dialog's buttons are inside the node tree; drive its callbacks
	// the way the renderer does.
	w.mu.Lock()
	pending := *w.confirm
	w.confirm = nil
	w.mu.Unlock()
	if pending.device.ID != "SIM" {
		t.Fatalf("pending uninstall on %q", pending.device.ID)
	}
	w.uninstall(pending.device, pending.app)
	w.wait()
	if !src.took("uninstall SIM "+notes.ID) || !strings.HasPrefix(w.View().Status, "Uninstalled Notes") {
		t.Fatalf("calls %q", src.calls)
	}
	if !src.took("apps SIM") || w.View().Table.Count != 0 {
		t.Fatal("app list was not read again after the uninstall")
	}
}

func TestLogsOpenTheLogTab(t *testing.T) {
	pkg := devicekit.App{ID: notes.ID, Build: "3"}
	history := writeHistory(t, buildhistory.Record{Time: time.Now(), Platform: "android-emu", ID: notes.ID, Name: "Notes", Artifact: "notes.apk"})
	src := &fakeSource{devices: []devicekit.Device{emu}, apps: map[string][]devicekit.App{"emulator-5554": {pkg}}, logs: "one\ntwo\n"}
	w := newTestWindow(t, src, history)
	w.Refresh()
	w.wait()
	w.setTab(AppsTab)
	w.View().Table.Select(0)
	if name := w.View().Table.Cell(0, 0); name != "Notes" {
		t.Fatalf("Android app name from history = %q", name)
	}
	button(t, w.View(), "Log").Press()
	w.wait()
	v := w.View()
	if v.Table.Count != 2 || v.Table.Cell(1, 0) != "two" || !strings.Contains(v.Status, "Read 2 log lines") {
		t.Fatalf("log view: %d rows, status %q", v.Table.Count, v.Status)
	}
}

func TestActionErrorsShowInStatus(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}, fail: errors.New("launch failed:\n  app crashed")}
	w := newTestWindow(t, src, "")
	w.Refresh()
	w.wait()
	w.setTab(AppsTab)
	w.View().Table.Select(0)
	button(t, w.View(), "Launch").Press()
	w.wait()
	if got := w.View().Status; got != "launch failed: app crashed" {
		t.Fatalf("status %q", got)
	}
}

func TestBuildsTab(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	app := touchApp(t, "Notes.app")
	history := writeHistory(t, buildhistory.Record{Time: when, Command: "build", Platform: "ios-device", Profile: "debug", ID: notes.ID, Name: "Notes",
		Version: "1.0", Build: 1, Artifact: app + ".ipa", App: app, SHA256: "abc", Bytes: 3 << 20,
		Signing: &buildhistory.Signing{Team: "ABCDE12345", ProfileName: "dev", ProfileKind: "development", Expiry: when.AddDate(0, 0, -1), Devices: []string{"UDID-1"}}})
	src := &fakeSource{devices: []devicekit.Device{phone}, apps: map[string][]devicekit.App{}}
	w := newTestWindow(t, src, history)
	w.Refresh()
	w.wait()
	w.setTab(BuildsTab)
	v := w.View()
	if v.Table.Count != 1 || v.Table.Cell(0, 3) != "iPhone" || !strings.Contains(v.Status, "1 build") {
		t.Fatalf("builds: %d rows, status %q", v.Table.Count, v.Status)
	}
	v.Table.Select(0)
	v = w.View()
	for _, want := range []string{"Notes 1.0 (1)", "SHA-256 abc, 3.0 MB", "team ABCDE12345", "Profile expired", "Cannot be installed on Phone: its provisioning profile expired"} {
		if !strings.Contains(v.Detail.Text, want) {
			t.Errorf("detail lacks %q:\n%s", want, v.Detail.Text)
		}
	}
	if !button(t, v, "Install on Phone").Disabled {
		t.Fatal("install of an expired build is enabled")
	}

	// A build appended later shows up on the next history check.
	time.Sleep(10 * time.Millisecond)
	if err := buildhistory.Append(history, buildhistory.Record{Time: when.Add(time.Hour), Platform: "ios-sim", ID: "dev.example.other", Artifact: app}); err != nil {
		t.Fatal(err)
	}
	w.reloadHistory()
	if v := w.View(); v.Table.Count != 2 || v.Table.Cell(0, 1) != "dev.example.other" {
		t.Fatalf("after append: %d rows", v.Table.Count)
	}
}

func TestHistoryOff(t *testing.T) {
	w := newTestWindow(t, &fakeSource{}, "")
	w.Refresh()
	w.wait()
	w.setTab(BuildsTab)
	if v := w.View(); !strings.Contains(v.Status, "off") {
		t.Fatalf("status %q", v.Status)
	}
}

func button(t *testing.T, v desktop.View, label string) desktop.Button {
	t.Helper()
	for _, b := range v.Buttons {
		if b.Label == label {
			return b
		}
	}
	t.Fatalf("no %q button in %+v", label, v.Buttons)
	return desktop.Button{}
}

func TestFailedReadKeepsTheLastAppList(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{phone}, apps: map[string][]devicekit.App{"PHONE": {notes}}}
	w := newTestWindow(t, src, "")
	w.Refresh()
	w.wait()
	src.mu.Lock()
	src.appsErr = errors.New("tunnel closed")
	src.mu.Unlock()
	w.loadApps("PHONE", true)
	w.setTab(AppsTab)
	v := w.View()
	if v.Table.Count != 1 || v.Status != "1 app on Phone · the last read failed: tunnel closed" {
		t.Fatalf("%d rows, status %q", v.Table.Count, v.Status)
	}
}

// A device that drops off while the uninstall dialog is open must not let
// the confirmation act on another device the refresh selects.
func TestUninstallConfirmationStaysOnItsDevice(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim, emu}, apps: map[string][]devicekit.App{"SIM": {notes}, "emulator-5554": {notes}}}
	w := newTestWindow(t, src, "")
	w.Refresh()
	w.wait()
	w.setTab(AppsTab)
	w.View().Table.Select(0)
	button(t, w.View(), "Uninstall…").Press()

	src.mu.Lock()
	src.devices = []devicekit.Device{emu}
	src.mu.Unlock()
	w.refreshDevices()
	w.wait()

	w.mu.Lock()
	pending, device := w.confirm, w.device
	w.mu.Unlock()
	if pending != nil {
		t.Fatalf("confirmation survived its device going away (now on %s)", device)
	}
	if got := w.View().Status; !strings.Contains(got, "Did not uninstall Notes: Sim is no longer reachable") {
		t.Fatalf("status %q", got)
	}
	if src.took("uninstall emulator-5554 " + notes.ID) {
		t.Fatal("uninstalled on the other device")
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
