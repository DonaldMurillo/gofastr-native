package companion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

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
		mustErr(t, buildhistory.Append(path, r))
	}
	return path
}

func touchApp(t *testing.T, name string) string {
	path := filepath.Join(t.TempDir(), name)
	mustErr(t, os.MkdirAll(path, 0o755))
	mustErr(t, os.WriteFile(filepath.Join(path, "Info.plist"), []byte("<plist/>"), 0o644))
	return path
}

func TestCompatible(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	app := touchApp(t, "Notes.app")
	apk := filepath.Join(t.TempDir(), "notes.apk")
	mustErr(t, os.WriteFile(apk, nil, 0o644))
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
		mustErrLogIf(t, ok != (c.want == "") || !strings.Contains(why, c.want), "case %d: ok %v why %q, want %q", i, ok, why, c.want)
	}
}

func TestReplacedBuildIsNotInstallable(t *testing.T) {
	app := touchApp(t, "Notes.app")
	plist := filepath.Join(app, "Info.plist")
	write := func(when time.Time) time.Time {
		mustErr(t, os.WriteFile(plist, []byte("<plist/>"), 0o644))
		mustErr(t, os.Chtimes(plist, when, when))
		stamp, err := buildhistory.Stamp(app)
		mustErr(t, err)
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
	mustErrIf(t, screen.DataVersion == "", "the device list is not live")
	src.setDevices(sim, emu)
	reply := r.send(watchCommand(screen))
	mustErrIf(t, reply.Error != nil || !reply.Changed || reply.DataVersion == screen.DataVersion, "a new emulator: %+v", reply)
	if rows := rowTitles(r.open("/devices", nil)); len(rows) != 2 {
		t.Fatalf("rows after the change: %q", rows)
	}
}

func TestDeviceListWatchIgnoresWhatItDoesNotShow(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}}
	s := &screens{src: src, apps: make(map[string]appList), now: (&testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), step: devicesEvery}).now}
	screen, err := s.devicesScreen(t.Context(), nativeui.Request{})
	mustErr(t, err)
	moved := sim
	moved.UDID = "OTHER"
	src.setDevices(moved)
	again, _ := s.devicesScreen(t.Context(), nativeui.Request{})
	mustErrIf(t, again.Live.Version != screen.Live.Version, "a detail the list does not show changed its version")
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
	mustErrIf(t, reply.Error != nil || !reply.Changed, "a new app: %+v", reply)
	if rows := rowTitles(r.open("/devices/SIM", nil)); len(rows) != 2 {
		t.Fatalf("rows after the change: %q", rows)
	}
}

func TestFailedAppReadIsNoChange(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	clock := &testClock{at: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}
	s := &screens{src: src, apps: make(map[string]appList), now: clock.now}
	request := nativeui.Request{Route: "/devices/SIM", Params: map[string]string{"device": "SIM"}}
	screen, err := s.deviceScreen(t.Context(), request)
	mustErr(t, err)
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
	mustErrIf(t, reads != 1, "the watch read the apps %d times in two ticks of one interval", reads)
}

func contextWithTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.Context(), d)
}

type renderer struct {
	t          *testing.T
	runtime    *nativeui.Runtime
	connection string
	requests   int
}

func newRenderer(t *testing.T, src Source, history string) *renderer {
	t.Helper()
	return newRendererAt(t, src, history, func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) })
}

func newRendererAt(t *testing.T, src Source, history string, now func() time.Time) *renderer {
	t.Helper()
	s := &screens{src: src, historyPath: history, apps: make(map[string]appList), now: now}
	app, err := s.routes()
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	r := &renderer{t: t, runtime: runtime}
	available := map[nativeui.Capability]nativeui.Support{}
	for _, c := range []nativeui.Capability{nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityPresentation, nativeui.CapabilityAnnouncement, nativeui.CapabilityLive} {
		available[c] = nativeui.SupportAvailable
	}
	hello := r.send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: available}})
	r.connection = hello.Connection
	return r
}

func (r *renderer) send(command nativeui.Command) nativeui.Reply {
	r.t.Helper()
	command.Version, command.Connection = nativeui.ProtocolVersion, r.connection
	encoded, _ := json.Marshal(command)
	out, err := r.runtime.CommandJSON(context.Background(), string(encoded))
	if err != nil {
		r.t.Fatal(err)
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		r.t.Fatal(err)
	}
	return reply
}

func (r *renderer) open(route string, values map[string]string) nativeui.Reply {
	r.t.Helper()
	reply := r.send(nativeui.Command{Kind: "open", Route: route, Values: values})
	if reply.Error != nil {
		r.t.Fatalf("open %s: %s", route, reply.Error.Message)
	}
	return reply
}

func (r *renderer) act(screen nativeui.Reply, action string, values map[string]string) nativeui.Reply {
	r.t.Helper()
	r.requests++
	command := nativeui.Command{Kind: "action", Instance: screen.Instance, RequestID: fmt.Sprint("r", r.requests), Action: action, Values: values}
	if reply := r.send(command); reply.Error != nil {
		return reply
	}
	command.Kind = "complete"
	return r.send(command)
}

func (r *renderer) answer(screen, asked nativeui.Reply, choice string, selected []string, values map[string]string) nativeui.Reply {
	r.t.Helper()
	if asked.Response == nil || asked.Response.Presentation == nil {
		r.t.Fatalf("no question asked: %+v", asked)
	}
	r.requests++
	command := nativeui.Command{Kind: "respond", Instance: screen.Instance, RequestID: fmt.Sprint("r", r.requests),
		PresentationID: asked.PresentationID, Choice: choice, Selected: selected, Values: values}
	if reply := r.send(command); reply.Error != nil {
		return reply
	}
	command.Kind = "complete"
	return r.send(command)
}

func rowTitles(reply nativeui.Reply) []string {
	var titles []string
	for _, row := range reply.Screen.List.Rows {
		titles = append(titles, row.Title)
	}
	return titles
}

func TestDevicesScreenListsDevicesWithTheirState(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{off, phone, sim}, errs: []error{errors.New("adb: tool not installed")}}
	r := newRenderer(t, src, "")
	devices := r.open(Root, nil)
	screen := devices.Screen
	mustErrIf(t, len(screen.Tabs) != 2 || screen.ActiveTab != "devices" || screen.Tabs[0].Icon != nativeui.IconDevice, "tabs %+v", screen.Tabs)
	rows := screen.List.Rows
	mustErrIf(t, len(rows) != 3 || rows[0].Metadata != "Allow USB debugging on the phone" || rows[1].Subtitle != "iPhone · Wi-Fi · iOS 27.1", "rows %+v", rows)
	if rows[1].Destination != "/devices/PHONE" {
		t.Fatalf("destination %q", rows[1].Destination)
	}
	if !strings.Contains(screen.List.Footer, "3 devices") || !strings.Contains(screen.List.Footer, "adb: tool not installed") {
		t.Fatalf("footer %q", screen.List.Footer)
	}
	r.open(Root, nil)
	if n := strings.Count(strings.Join(src.calls, ","), "list"); n != 1 {
		t.Fatalf("listed %d times: %q", n, src.calls)
	}
	if reply := r.act(devices, "refresh", nil); reply.Error != nil {
		t.Fatal(reply.Error.Message)
	}
	r.open(Root, nil)
	if n := strings.Count(strings.Join(src.calls, ","), "list"); n != 2 {
		t.Fatalf("refresh did not read again: %q", src.calls)
	}
}

func TestDeviceScreenListsAndSearchesApps(t *testing.T) {
	maps := devicekit.App{ID: "dev.example.maps", Name: "Maps", Version: "2.0"}
	src := &fakeSource{devices: []devicekit.Device{off, sim}, apps: map[string][]devicekit.App{"SIM": {notes, maps}}}
	r := newRenderer(t, src, "")
	apps := r.open("/devices/SIM", nil)
	if got := rowTitles(apps); strings.Join(got, ",") != "Notes,Maps" {
		t.Fatalf("apps %q", got)
	}
	row := apps.Screen.List.Rows[0]
	mustErrIf(t, row.Destination != "/devices/SIM/apps/dev.example.notes" || len(row.TrailingActions) != 3 || row.TrailingActions[2].Role != "destructive", "row %+v", row)
	searched := r.open("/devices/SIM", map[string]string{"search": "map"})
	if got := rowTitles(searched); strings.Join(got, ",") != "Maps" {
		t.Fatalf("search: %q", got)
	}
	if want := fmt.Sprintf("1 of %d apps", len(apps.Screen.List.Rows)); searched.Screen.List.Footer != want {
		t.Fatalf("searched footer %q, want %q", searched.Screen.List.Footer, want)
	}
	if got := apps.Screen.Actions[0]; got.ID != "refresh" || got.Label != "Refresh Apps" {
		t.Fatalf("device refresh %+v", got)
	}
	blocked := r.open("/devices/R5CT", nil)
	if len(blocked.Screen.List.Rows) != 0 || !strings.Contains(blocked.Screen.List.Empty, "Allow USB debugging") {
		t.Fatalf("not ready: %+v", blocked.Screen.List)
	}
	mustErrIf(t, src.took("apps R5CT"), "read apps from a device that is not ready")
	if reply := r.act(apps, "launch", map[string]string{"row": "dev.example.maps"}); reply.Error != nil || reply.Response.Announcement != "Launched Maps on Sim." {
		t.Fatalf("launch: %+v", reply)
	}
	if !src.took("launch SIM dev.example.maps") {
		t.Fatalf("calls %q", src.calls)
	}
	gone := r.send(nativeui.Command{Kind: "open", Route: "/devices/NOPE"})
	mustErrIf(t, gone.Error == nil || !strings.Contains(gone.Error.Message, "no longer available"), "missing device: %+v", gone)
}

func TestAppScreenInstallsTheLatestBuildThatFits(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	simApp := touchApp(t, "Notes.app")
	history := writeHistory(t, buildhistory.Record{Time: when, Command: "build", Platform: "android-emu", ID: notes.ID, Name: "Notes", Version: "0.9", Artifact: simApp},
		buildhistory.Record{Time: when.Add(-time.Hour), Command: "run", Platform: "ios-sim", ID: notes.ID, Name: "Notes", Version: "1.1", Build: 2, Artifact: simApp},
	)
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	r := newRenderer(t, src, history)
	app := r.open("/devices/SIM/apps/dev.example.notes", nil)
	if !strings.Contains(app.Screen.Text, "Latest build: Notes 1.1 (2)") {
		t.Fatalf("text %q", app.Screen.Text)
	}
	var install *nativeui.Action
	for i, action := range app.Screen.Actions {
		if action.ID == "install" {
			install = &app.Screen.Actions[i]
		}
	}
	if install == nil || install.Label != "Install Notes 1.1 (2)" || !app.Screen.Actions[0].Primary {
		t.Fatalf("actions %+v", app.Screen.Actions)
	}
	if reply := r.act(app, "install", nil); reply.Error != nil || !src.took("install SIM Notes.app") {
		t.Fatalf("install: %+v, calls %q", reply, src.calls)
	}
	if reply := r.act(app, "logs", nil); reply.Response.Navigation == nil || reply.Response.Navigation.Route != "/devices/SIM/apps/dev.example.notes/log" {
		t.Fatalf("logs: %+v", reply.Response)
	}
}

func TestUninstallAsksAndGoesBack(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	r := newRenderer(t, src, "")
	app := r.open("/devices/SIM/apps/dev.example.notes", nil)
	asked := r.act(app, "uninstall", nil)
	question := asked.Response.Presentation
	if question == nil || question.Kind != nativeui.PresentationConfirmation || question.Choices[0].Role != "destructive" {
		t.Fatalf("question %+v", asked.Response)
	}
	mustErrIf(t, src.took("uninstall SIM dev.example.notes"), "uninstalled before the answer")
	cancelled := r.answer(app, asked, "cancel", nil, nil)
	mustErrIf(t, cancelled.Error != nil || src.took("uninstall SIM dev.example.notes"), "cancel: %+v", cancelled)
	asked = r.act(app, "uninstall", nil)
	done := r.answer(app, asked, "uninstall", nil, nil)
	mustErrIf(t, done.Error != nil || done.Response.Navigation == nil || done.Response.Navigation.Kind != "pop", "uninstall: %+v", done)
	if !src.took("uninstall SIM dev.example.notes") || done.Response.Announcement != "Uninstalled Notes from Sim." {
		t.Fatalf("calls %q, %+v", src.calls, done.Response)
	}
}

func TestBuildInstallsOnTheDeviceChosen(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	simApp := touchApp(t, "Notes.app")
	stamp, err := buildhistory.Stamp(simApp)
	mustErr(t, err)
	record := buildhistory.Record{Time: when, Command: "run", Platform: "ios-sim", ID: notes.ID, Name: "Notes", Version: "1.1", Build: 2, Artifact: simApp, Bytes: 3 << 20, Stamp: stamp}
	history := writeHistory(t, record)
	src := &fakeSource{devices: []devicekit.Device{phone, sim}}
	r := newRenderer(t, src, history)
	builds := r.open("/builds", nil)
	rows := builds.Screen.List.Rows
	if len(rows) != 1 || rows[0].Title != "Notes 1.1 (2)" || rows[0].Metadata != "3.0 MB" || builds.Screen.ActiveTab != "builds" {
		t.Fatalf("builds %+v", builds.Screen)
	}
	if rows[0].Destination != "/builds/"+buildToken(record) || len(buildToken(record)) != 16 {
		t.Fatalf("destination %q", rows[0].Destination)
	}
	build := r.open(rows[0].Destination, nil)
	asked := r.act(build, "install", nil)
	options := asked.Response.Presentation.Selection.Options
	mustErrIf(t, len(options) != 2 || !options[0].Disabled || options[0].Detail != "built for the iOS Simulator, not an iPhone" || options[1].Disabled, "options %+v", options)
	refused := r.answer(build, asked, "install", []string{"PHONE"}, nil)
	mustErrIf(t, refused.Error == nil || src.took("install PHONE Notes.app"), "a disabled device was accepted: %+v", refused)
	done := r.answer(build, asked, "install", []string{"SIM"}, nil)
	if done.Error != nil || !src.took("install SIM Notes.app") || done.Response.Announcement != "Installed Notes 1.1 (2) on Sim." {
		t.Fatalf("install: %+v, calls %q", done, src.calls)
	}
	asked = r.act(build, "install", nil)
	later := stamp.Add(time.Minute)
	mustErr(t, os.Chtimes(filepath.Join(simApp, "Info.plist"), later, later))
	src.calls = nil
	replaced := r.answer(build, asked, "install", []string{"SIM"}, nil)
	if replaced.Error == nil || !strings.Contains(replaced.Error.Message, "a later build replaced it") || src.took("install SIM Notes.app") {
		t.Fatalf("a replaced build installed: %+v, calls %q", replaced, src.calls)
	}
}

func TestLogScreenShowsTheNewestLines(t *testing.T) {
	var lines []string
	for i := 1; i <= maxLogLines+20; i++ {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}, logs: strings.Join(lines, "\n") + "\n"}
	r := newRenderer(t, src, "")
	log := r.open("/devices/SIM/apps/dev.example.notes/log", nil).Screen
	if !strings.HasPrefix(log.Text, "line 21\n") || !strings.HasSuffix(log.Text, fmt.Sprint("line ", maxLogLines+20)) {
		t.Fatalf("log starts %q", log.Text[:20])
	}
	mustErrIf(t, !strings.HasPrefix(log.Prompt, fmt.Sprintf("Newest %d of %d lines", maxLogLines, maxLogLines+20)), "prompt %q", log.Prompt)
	src.fail = errors.New("log stream: no such process")
	failed := r.send(nativeui.Command{Kind: "open", Route: "/devices/SIM/apps/dev.example.notes/log"})
	mustErrIf(t, failed.Error == nil || !strings.Contains(failed.Error.Message, "no such process"), "failed read: %+v", failed)
}

func TestIPhoneLogsAndDesktopBuilds(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	mac := touchApp(t, "Notes.app")
	history := writeHistory(t, buildhistory.Record{Time: when, Command: "build", Platform: "macos", ID: notes.ID, Name: "Notes", Version: "1.0", Artifact: mac})
	src := &fakeSource{devices: []devicekit.Device{phone}, apps: map[string][]devicekit.App{"PHONE": {notes}}}
	r := newRenderer(t, src, history)
	app := r.open("/devices/PHONE/apps/dev.example.notes", nil).Screen
	for _, action := range app.Actions {
		if action.ID == "logs" {
			t.Fatalf("an iPhone app offers its log: %+v", app.Actions)
		}
	}
	mustErrIf(t, !strings.Contains(app.Text, "open Console"), "text %q", app.Text)
	for _, action := range r.open("/devices/PHONE", nil).Screen.List.Rows[0].TrailingActions {
		mustErrIf(t, action.ID == "logs", "an iPhone app row offers its log")
	}
	builds := r.open("/builds", nil).Screen.List.Rows
	mustErrIf(t, len(builds) != 1 || builds[0].Subtitle[:3] != "Mac" || builds[0].Metadata != "", "builds %+v", builds)
	if build := r.open(builds[0].Destination, nil).Screen; len(build.Actions) != 0 {
		t.Fatalf("a Mac build offers %+v", build.Actions)
	}
}

func TestDeviceAndAppLabels(t *testing.T) {
	shutDown := sim
	shutDown.ID, shutDown.State = "SIM2", "Shutdown"
	unnamed := devicekit.App{ID: "dev.example.bare"}
	src := &fakeSource{devices: []devicekit.Device{sim, shutDown, emu},
		apps: map[string][]devicekit.App{"emulator-5554": {unnamed, notes}}}
	r := newRenderer(t, src, "")
	var states []string
	for _, row := range r.open("/devices", nil).Screen.List.Rows {
		states = append(states, row.Metadata)
	}
	if got := strings.Join(states, ","); got != "Ready,Shut down,Ready" {
		t.Fatalf("states %q", got)
	}
	rows := r.open("/devices/emulator-5554", nil).Screen.List.Rows
	mustErrIf(t, rows[0].Title != "dev.example.bare" || rows[0].Subtitle != "" || rows[1].Subtitle != "dev.example.notes · 1.0", "app rows %+v", rows)
}

func TestFailedReadKeepsTheLastAppList(t *testing.T) {
	src := &fakeSource{devices: []devicekit.Device{sim}, apps: map[string][]devicekit.App{"SIM": {notes}}}
	r := newRenderer(t, src, "")
	if rows := rowTitles(r.open("/devices/SIM", nil)); strings.Join(rows, ",") != "Notes" {
		t.Fatalf("first read %q", rows)
	}
	src.mu.Lock()
	src.appsErr = errors.New("tunnel closed")
	src.mu.Unlock()
	r.act(r.open("/devices/SIM", nil), "refresh", nil)
	screen := r.open("/devices/SIM", nil)
	if rows := rowTitles(screen); strings.Join(rows, ",") != "Notes" || !strings.Contains(screen.Screen.List.Footer, "Couldn’t read the apps: tunnel closed") {
		t.Fatalf("after a failed read: %q, footer %q", rows, screen.Screen.List.Footer)
	}
}
