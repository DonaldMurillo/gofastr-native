package companion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// renderer drives the companion's screens through the command protocol,
// as a native desktop renderer does.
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

// newRendererAt is newRenderer on the clock now, which also says the
// window can watch live screens.
func newRendererAt(t *testing.T, src Source, history string, now func() time.Time) *renderer {
	t.Helper()
	s := &screens{src: src, historyPath: history, apps: make(map[string]appList), now: now}
	app, err := s.routes()
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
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

// act runs an action on an open screen and returns its settled reply.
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

// answer responds to a presentation the reply asked and returns the
// settled result.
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
	if len(screen.Tabs) != 2 || screen.ActiveTab != "devices" || screen.Tabs[0].Icon != nativeui.IconDevice {
		t.Fatalf("tabs %+v", screen.Tabs)
	}
	rows := screen.List.Rows
	if len(rows) != 3 || rows[0].Metadata != "Allow USB debugging on the phone" || rows[1].Subtitle != "iPhone · Wi-Fi · iOS 27.1" {
		t.Fatalf("rows %+v", rows)
	}
	if rows[1].Destination != "/devices/PHONE" {
		t.Fatalf("destination %q", rows[1].Destination)
	}
	if !strings.Contains(screen.List.Footer, "3 devices") || !strings.Contains(screen.List.Footer, "adb: tool not installed") {
		t.Fatalf("footer %q", screen.List.Footer)
	}

	// The list is kept until Refresh.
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
	if row.Destination != "/devices/SIM/apps/dev.example.notes" || len(row.TrailingActions) != 3 || row.TrailingActions[2].Role != "destructive" {
		t.Fatalf("row %+v", row)
	}
	searched := r.open("/devices/SIM", map[string]string{"search": "map"})
	if got := rowTitles(searched); strings.Join(got, ",") != "Maps" {
		t.Fatalf("search: %q", got)
	}
	// A search counts what it shows out of all the apps.
	if want := fmt.Sprintf("1 of %d apps", len(apps.Screen.List.Rows)); searched.Screen.List.Footer != want {
		t.Fatalf("searched footer %q, want %q", searched.Screen.List.Footer, want)
	}
	// Beside the device list's Refresh, this one says what it reads.
	if got := apps.Screen.Actions[0]; got.ID != "refresh" || got.Label != "Refresh Apps" {
		t.Fatalf("device refresh %+v", got)
	}
	// A device that is not ready says why instead of listing.
	blocked := r.open("/devices/R5CT", nil)
	if len(blocked.Screen.List.Rows) != 0 || !strings.Contains(blocked.Screen.List.Empty, "Allow USB debugging") {
		t.Fatalf("not ready: %+v", blocked.Screen.List)
	}
	if src.took("apps R5CT") {
		t.Fatal("read apps from a device that is not ready")
	}
	// A row action runs on its row.
	if reply := r.act(apps, "launch", map[string]string{"row": "dev.example.maps"}); reply.Error != nil || reply.Response.Announcement != "Launched Maps on Sim." {
		t.Fatalf("launch: %+v", reply)
	}
	if !src.took("launch SIM dev.example.maps") {
		t.Fatalf("calls %q", src.calls)
	}
	// A device that is gone is reported, not drawn empty.
	gone := r.send(nativeui.Command{Kind: "open", Route: "/devices/NOPE"})
	if gone.Error == nil || !strings.Contains(gone.Error.Message, "no longer available") {
		t.Fatalf("missing device: %+v", gone)
	}
}

func TestAppScreenInstallsTheLatestBuildThatFits(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	simApp := touchApp(t, "Notes.app")
	history := writeHistory(t,
		buildhistory.Record{Time: when, Command: "build", Platform: "android-emu", ID: notes.ID, Name: "Notes", Version: "0.9", Artifact: simApp},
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
	if src.took("uninstall SIM dev.example.notes") {
		t.Fatal("uninstalled before the answer")
	}
	cancelled := r.answer(app, asked, "cancel", nil, nil)
	if cancelled.Error != nil || src.took("uninstall SIM dev.example.notes") {
		t.Fatalf("cancel: %+v", cancelled)
	}
	asked = r.act(app, "uninstall", nil)
	done := r.answer(app, asked, "uninstall", nil, nil)
	if done.Error != nil || done.Response.Navigation == nil || done.Response.Navigation.Kind != "pop" {
		t.Fatalf("uninstall: %+v", done)
	}
	if !src.took("uninstall SIM dev.example.notes") || done.Response.Announcement != "Uninstalled Notes from Sim." {
		t.Fatalf("calls %q, %+v", src.calls, done.Response)
	}
}

func TestBuildInstallsOnTheDeviceChosen(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	simApp := touchApp(t, "Notes.app")
	stamp, err := buildhistory.Stamp(simApp)
	if err != nil {
		t.Fatal(err)
	}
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
	if len(options) != 2 || !options[0].Disabled || options[0].Detail != "built for the iOS Simulator, not an iPhone" || options[1].Disabled {
		t.Fatalf("options %+v", options)
	}
	refused := r.answer(build, asked, "install", []string{"PHONE"}, nil)
	if refused.Error == nil || src.took("install PHONE Notes.app") {
		t.Fatalf("a disabled device was accepted: %+v", refused)
	}
	done := r.answer(build, asked, "install", []string{"SIM"}, nil)
	if done.Error != nil || !src.took("install SIM Notes.app") || done.Response.Announcement != "Installed Notes 1.1 (2) on Sim." {
		t.Fatalf("install: %+v, calls %q", done, src.calls)
	}

	// A later build at the same path, made while the dialog is open, is
	// not installed in this build's name.
	asked = r.act(build, "install", nil)
	later := stamp.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(simApp, "Info.plist"), later, later); err != nil {
		t.Fatal(err)
	}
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
	if !strings.HasPrefix(log.Prompt, fmt.Sprintf("Newest %d of %d lines", maxLogLines, maxLogLines+20)) {
		t.Fatalf("prompt %q", log.Prompt)
	}
	src.fail = errors.New("log stream: no such process")
	failed := r.send(nativeui.Command{Kind: "open", Route: "/devices/SIM/apps/dev.example.notes/log"})
	if failed.Error == nil || !strings.Contains(failed.Error.Message, "no such process") {
		t.Fatalf("failed read: %+v", failed)
	}
}

func TestIPhoneLogsAndDesktopBuilds(t *testing.T) {
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	mac := touchApp(t, "Notes.app")
	history := writeHistory(t, buildhistory.Record{Time: when, Command: "build", Platform: "macos", ID: notes.ID, Name: "Notes", Version: "1.0", Artifact: mac})
	src := &fakeSource{devices: []devicekit.Device{phone}, apps: map[string][]devicekit.App{"PHONE": {notes}}}
	r := newRenderer(t, src, history)

	// devicectl cannot read an iPhone's log, so it is not offered.
	app := r.open("/devices/PHONE/apps/dev.example.notes", nil).Screen
	for _, action := range app.Actions {
		if action.ID == "logs" {
			t.Fatalf("an iPhone app offers its log: %+v", app.Actions)
		}
	}
	if !strings.Contains(app.Text, "open Console") {
		t.Fatalf("text %q", app.Text)
	}
	for _, action := range r.open("/devices/PHONE", nil).Screen.List.Rows[0].TrailingActions {
		if action.ID == "logs" {
			t.Fatal("an iPhone app row offers its log")
		}
	}

	// A Mac build is listed as one, without a size or an install.
	builds := r.open("/builds", nil).Screen.List.Rows
	if len(builds) != 1 || builds[0].Subtitle[:3] != "Mac" || builds[0].Metadata != "" {
		t.Fatalf("builds %+v", builds)
	}
	if build := r.open(builds[0].Destination, nil).Screen; len(build.Actions) != 0 {
		t.Fatalf("a Mac build offers %+v", build.Actions)
	}
}

// A started simulator reads as ready like a phone, and an app the device
// names only by its ID shows that ID once.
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
	if rows[0].Title != "dev.example.bare" || rows[0].Subtitle != "" || rows[1].Subtitle != "dev.example.notes · 1.0" {
		t.Fatalf("app rows %+v", rows)
	}
}

// A read that fails after one that worked keeps the apps it listed and
// says the last read failed.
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
