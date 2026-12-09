// Package companion is the model and view of the gofastr-devices window:
// the phones, simulators and emulators this computer reaches, the apps
// installed on them, and the builds gofastr-native recorded.
//
// Reading devices and apps happens in the background; the window never
// waits on a platform tool. Launch, install, uninstall and log reads run
// only when the person presses their button, one at a time.
package companion

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// Source is what the window needs from the platform tools.
// devicekit.Tools is the real one.
type Source interface {
	List(ctx context.Context) ([]devicekit.Device, []error)
	Apps(ctx context.Context, d devicekit.Device) ([]devicekit.App, error)
	Launch(ctx context.Context, d devicekit.Device, appID string) error
	Install(ctx context.Context, d devicekit.Device, path string) error
	Uninstall(ctx context.Context, d devicekit.Device, appID string) error
	Logs(ctx context.Context, d devicekit.Device, a devicekit.App) (string, error)
}

// How often the background loop looks for devices and new builds.
const (
	DeviceInterval  = 15 * time.Second
	HistoryInterval = 2 * time.Second
	// actionTimeout bounds one launch, install, uninstall or log read.
	actionTimeout = 5 * time.Minute
	listTimeout   = time.Minute
)

// Tab indexes.
const (
	DevicesTab = iota
	AppsTab
	BuildsTab
	LogTab
)

type appList struct {
	apps    []devicekit.App
	err     error
	loading bool
	loaded  time.Time
}

// Window holds the window's state. View and the actions it hands the
// renderer run on the window thread; loads and actions finish on worker
// goroutines. mu guards every field below it.
type Window struct {
	ctx         context.Context
	src         Source
	historyPath string
	updates     chan struct{}
	now         func() time.Time
	wg          sync.WaitGroup

	mu         sync.Mutex
	devices    []devicekit.Device
	listErrs   []error
	listed     bool
	listing    bool
	apps       map[string]*appList
	builds     []buildhistory.Record
	historyErr error
	historyMod time.Time
	historyLen int64
	busy       string
	message    string
	failed     bool
	logs       []string
	logsFor    string
	logsKey    int

	tab     int
	device  string // selected device ID
	app     string // selected app ID on the Apps tab
	build   string // selected build key on the Builds tab
	logLine int
	confirm *pendingUninstall
}

// pendingUninstall is an uninstall waiting for confirmation. It keeps the
// device it was asked for, so a change of selection cannot retarget it.
type pendingUninstall struct {
	device devicekit.Device
	app    devicekit.App
}

// New returns a window over src that reads build history from
// historyPath; an empty path means history is off.
func New(ctx context.Context, src Source, historyPath string) *Window {
	return &Window{
		ctx: ctx, src: src, historyPath: historyPath,
		updates: make(chan struct{}, 1), now: time.Now,
		apps: map[string]*appList{}, logLine: -1,
	}
}

// Updates tells the renderer to call View again.
func (w *Window) Updates() <-chan struct{} { return w.updates }

func (w *Window) notify() {
	select {
	case w.updates <- struct{}{}:
	default:
	}
}

// Start reads devices and history now and then on their intervals, until
// the window's context ends.
func (w *Window) Start() {
	w.Refresh()
	go func() {
		devices := time.NewTicker(DeviceInterval)
		history := time.NewTicker(HistoryInterval)
		defer devices.Stop()
		defer history.Stop()
		for {
			select {
			case <-w.ctx.Done():
				return
			case <-devices.C:
				w.spawn(w.refreshDevices)
			case <-history.C:
				w.reloadHistory()
			}
		}
	}()
}

// Refresh reads the devices, the selected device's apps and the history
// again.
func (w *Window) Refresh() {
	w.reloadHistory()
	w.spawn(func() {
		w.refreshDevices()
		w.mu.Lock()
		id := w.device
		w.mu.Unlock()
		if id != "" {
			w.loadApps(id, true)
		}
	})
}

func (w *Window) spawn(fn func()) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		fn()
	}()
}

// wait blocks until background work started so far is done, for tests.
func (w *Window) wait() { w.wg.Wait() }

func (w *Window) refreshDevices() {
	w.mu.Lock()
	if w.listing {
		w.mu.Unlock()
		return
	}
	w.listing = true
	w.mu.Unlock()
	w.notify()

	ctx, cancel := context.WithTimeout(w.ctx, listTimeout)
	devices, errs := w.src.List(ctx)
	cancel()

	w.mu.Lock()
	w.devices, w.listErrs, w.listed, w.listing = devices, errs, true, false
	if w.confirm != nil {
		if d, ok := w.findDevice(w.confirm.device.ID); !ok || !d.Ready() {
			w.message = "Did not uninstall " + appName(w.confirm.app) + ": " + w.confirm.device.Name + " is no longer reachable."
			w.failed, w.confirm = true, nil
		}
	}
	selected, ok := w.findDevice(w.device)
	if !ok {
		w.device, w.app = "", ""
		for _, d := range devices {
			if d.Ready() {
				w.device = d.ID
				break
			}
		}
		selected, ok = w.findDevice(w.device)
	}
	load := ok && selected.Ready() && w.apps[selected.ID] == nil
	w.mu.Unlock()
	w.notify()
	if load {
		w.loadApps(selected.ID, false)
	}
}

// loadApps reads the apps on one device. Without force it skips a device
// whose list is loaded or loading.
func (w *Window) loadApps(id string, force bool) {
	w.mu.Lock()
	d, ok := w.findDevice(id)
	list := w.apps[id]
	if !ok || !d.Ready() || (list != nil && (list.loading || !force)) {
		w.mu.Unlock()
		return
	}
	if list == nil {
		list = &appList{}
		w.apps[id] = list
	}
	list.loading = true
	w.mu.Unlock()
	w.notify()

	ctx, cancel := context.WithTimeout(w.ctx, listTimeout)
	apps, err := w.src.Apps(ctx, d)
	cancel()

	w.mu.Lock()
	// A failed read keeps the apps of the last good one on screen.
	list.err, list.loading = err, false
	if err == nil || list.loaded.IsZero() {
		list.apps, list.loaded = apps, w.now()
	}
	w.mu.Unlock()
	w.notify()
}

// reloadHistory reads the history file when its size or time changed.
func (w *Window) reloadHistory() {
	if w.historyPath == "" {
		return
	}
	info, err := os.Stat(w.historyPath)
	w.mu.Lock()
	if err == nil && info.ModTime().Equal(w.historyMod) && info.Size() == w.historyLen && w.historyErr == nil {
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()
	records, err := buildhistory.Load(w.historyPath)
	w.mu.Lock()
	w.builds, w.historyErr = records, err
	if info != nil {
		w.historyMod, w.historyLen = info.ModTime(), info.Size()
	}
	w.mu.Unlock()
	w.notify()
}

// findDevice needs mu held.
func (w *Window) findDevice(id string) (devicekit.Device, bool) {
	for _, d := range w.devices {
		if d.ID == id && id != "" {
			return d, true
		}
	}
	return devicekit.Device{}, false
}

// act runs one action on a worker unless another is running. done runs
// after it succeeds, still on the worker.
func (w *Window) act(busy string, fn func(context.Context) (string, error), done func()) {
	w.mu.Lock()
	if w.busy != "" {
		w.mu.Unlock()
		return
	}
	w.busy, w.message, w.failed = busy, "", false
	w.mu.Unlock()
	w.notify()
	w.spawn(func() {
		ctx, cancel := context.WithTimeout(w.ctx, actionTimeout)
		msg, err := fn(ctx)
		cancel()
		w.mu.Lock()
		w.busy = ""
		if err != nil {
			w.message, w.failed = oneLine(err), true
		} else {
			w.message = msg
		}
		w.mu.Unlock()
		w.notify()
		if err == nil && done != nil {
			done()
		}
	})
}

func (w *Window) launch(d devicekit.Device, a devicekit.App) {
	w.act("Launching "+appName(a)+" on "+d.Name+"…", func(ctx context.Context) (string, error) {
		return "Launched " + appName(a) + " on " + d.Name + ".", w.src.Launch(ctx, d, a.ID)
	}, nil)
}

func (w *Window) install(d devicekit.Device, r buildhistory.Record) {
	label := buildLabel(r)
	w.act("Installing "+label+" on "+d.Name+"…", func(ctx context.Context) (string, error) {
		return "Installed " + label + " on " + d.Name + ".", w.src.Install(ctx, d, r.Installable())
	}, func() { w.loadApps(d.ID, true) })
}

func (w *Window) uninstall(d devicekit.Device, a devicekit.App) {
	w.act("Uninstalling "+appName(a)+" from "+d.Name+"…", func(ctx context.Context) (string, error) {
		return "Uninstalled " + appName(a) + " from " + d.Name + ".", w.src.Uninstall(ctx, d, a.ID)
	}, func() { w.loadApps(d.ID, true) })
}

func (w *Window) readLogs(d devicekit.Device, a devicekit.App) {
	w.act("Reading the log of "+appName(a)+"…", func(ctx context.Context) (string, error) {
		out, err := w.src.Logs(ctx, d, a)
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if strings.TrimSpace(out) == "" {
			lines = nil
		}
		w.mu.Lock()
		w.logs, w.logsFor, w.logLine = lines, appName(a)+" on "+d.Name, -1
		w.logsKey++
		w.tab = LogTab
		w.mu.Unlock()
		return fmt.Sprintf("Read %s of %s.", count(len(lines), "log line"), appName(a)), nil
	}, nil)
}

// builtFor names the platform a build is for, in a reason it cannot
// install: "built for the iOS Simulator".
func builtFor(platform string) string {
	switch platform {
	case "ios-sim", "android-emu", "macos":
		return "built for the " + platformLabel(platform)
	case "ios-device", "android-device":
		return "built for an " + platformLabel(platform)
	case "":
		return "built for another platform"
	}
	return "built for " + platformLabel(platform)
}

// Compatible reports whether build r can be installed on d now, and if not,
// why.
func Compatible(r buildhistory.Record, d devicekit.Device, now time.Time) (bool, string) {
	path := r.Installable()
	switch {
	case d.Platform == devicekit.IOS && d.Kind == devicekit.Physical:
		if r.Platform != "ios-device" {
			return false, builtFor(r.Platform) + ", not an iPhone"
		}
		if s := r.Signing; s != nil {
			switch {
			case s.ProfileKind == "app-store":
				return false, "signed for the App Store, which installs only through TestFlight or the store"
			case !s.Expiry.IsZero() && now.After(s.Expiry):
				return false, "its provisioning profile expired on " + s.Expiry.Local().Format("2 Jan 2006")
			case !s.Covers(d.UDID):
				return false, "its provisioning profile does not list this iPhone"
			}
		}
	case d.Kind == devicekit.Simulator:
		if r.Platform != "ios-sim" {
			return false, builtFor(r.Platform) + ", not the simulator"
		}
	case d.Platform == devicekit.Android:
		if !strings.HasPrefix(r.Platform, "android") {
			return false, builtFor(r.Platform) + ", not Android"
		}
		if path == "" {
			return false, "an App Bundle, which installs only through Google Play"
		}
	default:
		return false, "no install for this device"
	}
	if path == "" {
		return false, "no installable app was recorded"
	}
	current, err := r.Current()
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, "the build is no longer at " + path
	case err != nil:
		return false, err.Error()
	case !current:
		return false, "a later build replaced it at " + path
	}
	return true, ""
}

// latestBuild returns the newest build of appID that installs on d, or, if
// none does, the newest build of appID and why it does not. Needs mu held.
func (w *Window) latestBuild(appID string, d devicekit.Device) (rec buildhistory.Record, found, ok bool, why string) {
	for _, r := range w.builds {
		if r.ID != appID {
			continue
		}
		good, reason := Compatible(r, d, w.now())
		if good {
			return r, true, true, ""
		}
		if !found {
			rec, found, why = r, true, reason
		}
	}
	return rec, found, false, why
}

func appName(a devicekit.App) string {
	if a.Name != "" {
		return a.Name
	}
	return a.ID
}

func buildLabel(r buildhistory.Record) string {
	name := r.Name
	if name == "" {
		name = r.ID
	}
	if r.Version != "" {
		name += " " + r.Version
	}
	if r.Build != 0 {
		name += fmt.Sprintf(" (%d)", r.Build)
	}
	return name
}

func buildKey(r buildhistory.Record) string {
	return r.Time.Format(time.RFC3339Nano) + " " + r.ID + " " + r.Platform
}

func oneLine(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 300 {
		s = s[:297] + "…"
	}
	return s
}

// matched counts a searched list: "3 of 90 builds" while a search hides
// some rows, "90 builds" otherwise.
func matched(shown, total int, query, noun string) string {
	if query == "" || shown == total {
		return count(total, noun)
	}
	return fmt.Sprintf("%d of %s", shown, count(total, noun))
}

// count writes n with a noun in the singular or plural.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
