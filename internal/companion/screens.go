package companion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// The companion as a nativeui app, so each native desktop renderer draws
// it with its own controls. The routes:
//
//	/devices                          devices this computer reaches
//	/devices/{device}                 apps on one device
//	/devices/{device}/about           the device's details
//	/devices/{device}/apps/{app}      one app: launch, install, log, uninstall
//	/devices/{device}/apps/{app}/log  the app's recent log
//	/builds                           the build history
//	/builds/{build}                   one build, and installing it on a device
//
// Screens read the tools when they are drawn. Device and app lists are
// kept for listTTL so moving between screens does not run the tools each
// time; Refresh reads them again. While a window shows the device list or
// a device's apps, it watches them (live.go): the companion reads the
// devices every few seconds and the apps less often, and the window
// redraws when what it shows changed.

// Root is the companion app's first screen.
const Root = "/devices"

const listTTL = 30 * time.Second

// screens holds what the screens read between draws. mu guards the
// fields below it.
type screens struct {
	src         Source
	historyPath string
	now         func() time.Time

	mu         sync.Mutex
	devices    []devicekit.Device
	deviceErrs []error
	devicesAt  time.Time
	apps       map[string]appList
}

// NewApp builds the companion's screens over src, reading builds from the
// history at historyPath (empty: no history).
func NewApp(src Source, historyPath string) (*nativeui.App, error) {
	s := &screens{src: src, historyPath: historyPath, now: time.Now, apps: make(map[string]appList)}
	return s.routes()
}

func (s *screens) routes() (*nativeui.App, error) {
	refresh := func(ctx context.Context, request nativeui.Request) (nativeui.Result, error) {
		s.forget(request.Params["device"])
		return nativeui.Result{}, nil
	}
	return nativeui.New(Root,
		nativeui.Route{Path: "/devices", Screen: s.devicesScreen, Watch: s.watch(s.devicesScreen, nil),
			Actions: map[string]nativeui.Handle{"refresh": refresh}},
		nativeui.Route{Path: "/devices/{device}", Screen: s.deviceScreen, Watch: s.watch(s.deviceScreen, s.readApps), Actions: map[string]nativeui.Handle{
			"refresh": refresh,
			"about": func(_ context.Context, r nativeui.Request) (nativeui.Result, error) {
				return push(r.Route + "/about"), nil
			},
			"launch": s.rowAction(s.launch),
			"logs":   s.rowAction(s.logs),
			"uninstall": s.rowAction(func(ctx context.Context, d devicekit.Device, a devicekit.App) (nativeui.Result, error) {
				return confirmUninstall(d, a), nil
			}),
		}, Presentations: map[string]nativeui.Respond{"uninstall": s.respondUninstall(false)}},
		nativeui.Route{Path: "/devices/{device}/about", Screen: s.aboutScreen},
		nativeui.Route{Path: "/devices/{device}/apps/{app}", Screen: s.appScreen, Actions: map[string]nativeui.Handle{
			"launch":  s.appAction(s.launch),
			"logs":    s.appAction(s.logs),
			"install": s.appAction(s.installLatest),
			"uninstall": s.appAction(func(ctx context.Context, d devicekit.Device, a devicekit.App) (nativeui.Result, error) {
				return confirmUninstall(d, a), nil
			}),
		}, Presentations: map[string]nativeui.Respond{"uninstall": s.respondUninstall(true)}},
		nativeui.Route{Path: "/devices/{device}/apps/{app}/log", Screen: s.logScreen, Actions: map[string]nativeui.Handle{
			"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		}},
		nativeui.Route{Path: "/builds", Screen: s.buildsScreen},
		nativeui.Route{Path: "/builds/{build}", Screen: s.buildScreen, Actions: map[string]nativeui.Handle{"install": s.chooseDevice},
			Presentations: map[string]nativeui.Respond{"install": s.respondInstall}},
	)
}

var tabs = []nativeui.Tab{
	{ID: "devices", Label: "Devices", Route: "/devices", Icon: nativeui.IconDevice},
	{ID: "builds", Label: "Builds", Route: "/builds", Icon: nativeui.IconBuild},
}

var refreshAction = nativeui.Action{ID: "refresh", Label: "Refresh", Icon: nativeui.IconRefresh}

// refreshAppsAction reads one device's apps again. Beside the device list
// on a wide window both show at once, so its label says which it reads.
var refreshAppsAction = nativeui.Action{ID: "refresh", Label: "Refresh Apps", Icon: nativeui.IconRefresh}

func push(route string) nativeui.Result {
	return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: route}}
}

// toolError shows a tool's failure as one line the person can act on.
func toolError(err error) error {
	return &nativeui.ActionError{Code: "conflict", Message: oneLine(err), Err: err}
}

func notFound(what string) error {
	return &nativeui.ActionError{Code: "not_found", Message: what + " is no longer available. Refresh and try again."}
}

func segment(s string) string { return url.PathEscape(s) }

// rowID is id when it is a valid row ID, otherwise a hash of it. A row ID
// only tells rows apart; routes carry the real ID.
func rowID(id string) string {
	if behavior.SafeToken(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "h" + hex.EncodeToString(sum[:8])
}

func param(r nativeui.Request, key string) string {
	value, err := url.PathUnescape(r.Params[key])
	if err != nil {
		return ""
	}
	return value
}

// --- Data -------------------------------------------------------------

func (s *screens) listDevices(ctx context.Context) ([]devicekit.Device, []error) {
	s.mu.Lock()
	if (!s.devicesAt.IsZero() && s.now().Sub(s.devicesAt) < listTTL) || (isKeptOnly(ctx) && !s.devicesAt.IsZero()) {
		defer s.mu.Unlock()
		return s.devices, s.deviceErrs
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	devices, errs := s.src.List(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices, s.deviceErrs, s.devicesAt = devices, errs, s.now()
	return devices, errs
}

func (s *screens) device(ctx context.Context, id string) (devicekit.Device, error) {
	devices, _ := s.listDevices(ctx)
	for _, d := range devices {
		if d.ID == id {
			return d, nil
		}
	}
	return devicekit.Device{}, notFound("This device")
}

func (s *screens) listApps(ctx context.Context, d devicekit.Device) ([]devicekit.App, error) {
	s.mu.Lock()
	cached, ok := s.apps[d.ID]
	s.mu.Unlock()
	if ok && cached.err == nil && !cached.loaded.IsZero() && (s.now().Sub(cached.loaded) < listTTL || isKeptOnly(ctx)) {
		return cached.apps, nil
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	apps, err := s.src.Apps(ctx, d)
	if err != nil {
		// A failed read keeps the last list, if there was one.
		if ok && cached.apps != nil {
			return cached.apps, err
		}
		return nil, err
	}
	apps = named(apps, s.builds())
	s.mu.Lock()
	s.apps[d.ID] = appList{apps: apps, loaded: s.now()}
	s.mu.Unlock()
	return apps, nil
}

func (s *screens) app(ctx context.Context, d devicekit.Device, id string) (devicekit.App, error) {
	apps, err := s.listApps(ctx, d)
	for _, a := range apps {
		if a.ID == id {
			return a, nil
		}
	}
	if err != nil {
		return devicekit.App{}, toolError(err)
	}
	return devicekit.App{}, notFound("This app")
}

// forget makes the next read ask the tools again: for every device, or
// for one device's apps. The apps already read stay, so a read that fails
// still shows them.
func (s *screens) forget(device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stale := func(id string) {
		if list, ok := s.apps[id]; ok {
			list.loaded = time.Time{}
			s.apps[id] = list
		}
	}
	if device == "" {
		s.devicesAt = time.Time{}
		for id := range s.apps {
			stale(id)
		}
		return
	}
	if id, err := url.PathUnescape(device); err == nil {
		stale(id)
	}
}

func (s *screens) builds() []buildhistory.Record {
	if s.historyPath == "" {
		return nil
	}
	records, err := buildhistory.Load(s.historyPath)
	if err != nil {
		return nil
	}
	return records
}

// named fills in app names a tool does not report (adb lists packages
// only) from the build history.
func named(apps []devicekit.App, builds []buildhistory.Record) []devicekit.App {
	out := make([]devicekit.App, len(apps))
	for i, a := range apps {
		if a.Name == "" {
			for _, r := range builds {
				if r.ID == a.ID && r.Name != "" {
					a.Name = r.Name
					break
				}
			}
		}
		out[i] = a
	}
	return out
}

// latest returns the newest build of appID that installs on d, or, if none
// does, the newest build of appID and why it does not.
func latest(builds []buildhistory.Record, appID string, d devicekit.Device, now time.Time) (rec buildhistory.Record, found, ok bool, why string) {
	for _, r := range builds {
		if r.ID != appID {
			continue
		}
		if good, reason := Compatible(r, d, now); good {
			return r, true, true, ""
		} else if !found {
			rec, found, why = r, true, reason
		}
	}
	return rec, found, false, why
}

// text turns the desktop window's CRLF text into plain lines.
func text(s string) string { return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }

// --- Devices ------------------------------------------------------------

func (s *screens) devicesScreen(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
	devices, errs := s.listDevices(ctx)
	list := &nativeui.List{Header: "Devices", Empty: "No phones, simulators or emulators found.\nConnect a phone, or start a simulator or an emulator, then refresh."}
	for _, d := range devices {
		list.Rows = append(list.Rows, nativeui.Row{ID: rowID(d.ID), Title: d.Name, Subtitle: kindLabel(d) + " · " + osLabel(d),
			Metadata: stateLabel(d), Destination: "/devices/" + segment(d.ID)})
	}
	var notes []string
	for _, err := range errs {
		notes = append(notes, oneLine(err))
	}
	list.Footer = strings.Join(append([]string{count(len(devices), "device")}, notes...), " · ")
	return live(nativeui.Screen{Title: "Devices", Prompt: "On this computer", Tabs: tabs, ActiveTab: "devices",
		Actions: []nativeui.Action{refreshAction}, List: list}), nil
}

func (s *screens) deviceScreen(ctx context.Context, r nativeui.Request) (nativeui.Screen, error) {
	d, err := s.device(ctx, param(r, "device"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	screen := nativeui.Screen{Title: d.Name, Prompt: kindLabel(d) + " · " + osLabel(d) + " · " + stateLabel(d),
		Actions: []nativeui.Action{refreshAppsAction, {ID: "about", Label: "Device Details", Icon: nativeui.IconInfo}}}
	list := &nativeui.List{Header: "Apps", SearchKey: "search", SearchPlaceholder: "Search apps"}
	if !d.Ready() {
		list.Empty = "Apps are listed when the device is ready: " + stateLabel(d) + "."
		screen.List = list
		return live(screen), nil
	}
	apps, readErr := s.listApps(ctx, d)
	query := strings.ToLower(strings.TrimSpace(r.Values["search"]))
	for _, a := range apps {
		if query != "" && !strings.Contains(strings.ToLower(appName(a)+" "+a.ID), query) {
			continue
		}
		// An app the device names only by its ID shows the ID once.
		var parts []string
		if appName(a) != a.ID {
			parts = append(parts, a.ID)
		}
		if a.Version != "" {
			parts = append(parts, a.Version)
		}
		subtitle := strings.Join(parts, " · ")
		list.Rows = append(list.Rows, nativeui.Row{ID: a.ID, Title: appName(a), Subtitle: subtitle,
			Destination:     "/devices/" + segment(d.ID) + "/apps/" + segment(a.ID),
			TrailingActions: appRowActions(d)})
	}
	list.Empty = "No apps found."
	if query != "" {
		list.Empty = "No apps match."
	}
	list.Footer = matched(len(list.Rows), len(apps), query, "app")
	if readErr != nil {
		list.Footer += " · Couldn’t read the apps: " + oneLine(readErr)
	}
	screen.List = list
	return live(screen), nil
}

// logsReadable reports whether the tools can read an app's log on d:
// devicectl cannot read an iPhone's.
func logsReadable(d devicekit.Device) bool {
	return !(d.Platform == devicekit.IOS && d.Kind == devicekit.Physical)
}

func appRowActions(d devicekit.Device) []nativeui.RowAction {
	actions := []nativeui.RowAction{{ID: "launch", Label: "Launch"}}
	if logsReadable(d) {
		actions = append(actions, nativeui.RowAction{ID: "logs", Label: "Show Log"})
	}
	return append(actions, nativeui.RowAction{ID: "uninstall", Label: "Uninstall…", Role: "destructive"})
}

func (s *screens) aboutScreen(ctx context.Context, r nativeui.Request) (nativeui.Screen, error) {
	d, err := s.device(ctx, param(r, "device"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	return nativeui.Screen{Title: "Device Details", Text: text(deviceDetail(d))}, nil
}

// --- Apps -----------------------------------------------------------------

type appWork func(context.Context, devicekit.Device, devicekit.App) (nativeui.Result, error)

// rowAction runs work on the app a row action names.
func (s *screens) rowAction(work appWork) nativeui.Handle {
	return func(ctx context.Context, r nativeui.Request) (nativeui.Result, error) {
		d, err := s.device(ctx, param(r, "device"))
		if err != nil {
			return nativeui.Result{}, err
		}
		a, err := s.app(ctx, d, r.Values["row"])
		if err != nil {
			return nativeui.Result{}, err
		}
		return work(ctx, d, a)
	}
}

// appAction runs work on the app the screen shows.
func (s *screens) appAction(work appWork) nativeui.Handle {
	return func(ctx context.Context, r nativeui.Request) (nativeui.Result, error) {
		d, err := s.device(ctx, param(r, "device"))
		if err != nil {
			return nativeui.Result{}, err
		}
		a, err := s.app(ctx, d, param(r, "app"))
		if err != nil {
			return nativeui.Result{}, err
		}
		return work(ctx, d, a)
	}
}

func (s *screens) appScreen(ctx context.Context, r nativeui.Request) (nativeui.Screen, error) {
	d, err := s.device(ctx, param(r, "device"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	a, err := s.app(ctx, d, param(r, "app"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s on %s\n", a.ID, d.Name, osLabel(d))
	if a.Version != "" || a.Build != "" {
		fmt.Fprintf(&b, "Version %s (%s)\n", dash(a.Version), dash(a.Build))
	}
	if a.Path != "" {
		fmt.Fprintf(&b, "\n%s\n", a.Path)
	}
	actions := []nativeui.Action{{ID: "launch", Label: "Launch", Primary: true}}
	rec, found, ok, why := latest(s.builds(), a.ID, d, s.now())
	switch {
	case ok:
		fmt.Fprintf(&b, "\nLatest build: %s, built %s\n", buildLabel(rec), rec.Time.Local().Format("2 Jan 15:04"))
		actions = append(actions, nativeui.Action{ID: "install", Label: "Install " + buildLabel(rec)})
	case found:
		fmt.Fprintf(&b, "\nLatest build: %s can’t be installed here: %s.\n", buildLabel(rec), why)
	default:
		fmt.Fprintf(&b, "\nNo build of this app in the history.\n")
	}
	if logsReadable(d) {
		actions = append(actions, nativeui.Action{ID: "logs", Label: "Show Log"})
	} else {
		fmt.Fprintf(&b, "\nTo read its log, open Console and choose %s.\n", d.Name)
	}
	actions = append(actions, nativeui.Action{ID: "uninstall", Label: "Uninstall…"})
	return nativeui.Screen{Title: appName(a), Prompt: d.Name, Text: strings.TrimRight(b.String(), "\n"), Actions: actions}, nil
}

func (s *screens) launch(ctx context.Context, d devicekit.Device, a devicekit.App) (nativeui.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	if err := s.src.Launch(ctx, d, a.ID); err != nil {
		return nativeui.Result{}, toolError(err)
	}
	return nativeui.Result{Announcement: "Launched " + appName(a) + " on " + d.Name + "."}, nil
}

func (s *screens) logs(_ context.Context, d devicekit.Device, a devicekit.App) (nativeui.Result, error) {
	if !logsReadable(d) {
		return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "The log of an app on an iPhone is read in Console. Open Console and choose " + d.Name + "."}
	}
	return push("/devices/" + segment(d.ID) + "/apps/" + segment(a.ID) + "/log"), nil
}

func (s *screens) installLatest(ctx context.Context, d devicekit.Device, a devicekit.App) (nativeui.Result, error) {
	rec, _, ok, why := latest(s.builds(), a.ID, d, s.now())
	if !ok {
		return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "No build of " + appName(a) + " installs here: " + why + "."}
	}
	return s.install(ctx, d, rec)
}

func (s *screens) install(ctx context.Context, d devicekit.Device, rec buildhistory.Record) (nativeui.Result, error) {
	// Checked again here: a dialog may have stayed open while a later build
	// replaced this one at the same path.
	if good, why := Compatible(rec, d, s.now()); !good {
		return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: buildLabel(rec) + " does not install on " + d.Name + ": " + why + "."}
	}
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	if err := s.src.Install(ctx, d, rec.Installable()); err != nil {
		return nativeui.Result{}, toolError(err)
	}
	s.forget(segment(d.ID))
	return nativeui.Result{Announcement: "Installed " + buildLabel(rec) + " on " + d.Name + "."}, nil
}

func confirmUninstall(d devicekit.Device, a devicekit.App) nativeui.Result {
	return nativeui.Result{Presentation: &nativeui.Presentation{ID: "uninstall", Kind: nativeui.PresentationConfirmation,
		Title:       "Uninstall " + appName(a) + "?",
		Message:     "This removes " + appName(a) + " and its data from " + d.Name + ".",
		Choices:     []nativeui.PresentationChoice{{ID: "uninstall", Label: "Uninstall", Role: "destructive"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}},
		Dismissible: true}}
}

// respondUninstall uninstalls after the person confirms. From the app's
// own screen it then goes back, since the app is gone.
func (s *screens) respondUninstall(fromApp bool) nativeui.Respond {
	return func(ctx context.Context, r nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
		if result.Cancelled || result.Choice != "uninstall" {
			return nativeui.Result{}, nil
		}
		d, err := s.device(ctx, param(r, "device"))
		if err != nil {
			return nativeui.Result{}, err
		}
		id := r.Values["row"]
		if fromApp {
			id = param(r, "app")
		}
		a, err := s.app(ctx, d, id)
		if err != nil {
			return nativeui.Result{}, err
		}
		ctx, cancel := context.WithTimeout(ctx, actionTimeout)
		defer cancel()
		if err := s.src.Uninstall(ctx, d, a.ID); err != nil {
			return nativeui.Result{}, toolError(err)
		}
		s.forget(segment(d.ID))
		done := nativeui.Result{Announcement: "Uninstalled " + appName(a) + " from " + d.Name + "."}
		if fromApp {
			done.Navigation = &nativeui.Navigation{Kind: "pop"}
		}
		return done, nil
	}
}

// maxLogLines bounds the log screen to its newest lines.
const maxLogLines = 500

func (s *screens) logScreen(ctx context.Context, r nativeui.Request) (nativeui.Screen, error) {
	d, err := s.device(ctx, param(r, "device"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	a, err := s.app(ctx, d, param(r, "app"))
	if err != nil {
		return nativeui.Screen{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()
	out, err := s.src.Logs(ctx, d, a)
	if err != nil {
		return nativeui.Screen{}, toolError(err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if strings.TrimSpace(out) == "" {
		lines = nil
	}
	prompt := count(len(lines), "line")
	if len(lines) > maxLogLines {
		lines = lines[len(lines)-maxLogLines:]
		prompt = fmt.Sprintf("Newest %d of %s", maxLogLines, prompt)
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = "The log is empty."
	}
	return nativeui.Screen{Title: appName(a) + " Log", Prompt: prompt + " · " + d.Name, Text: body,
		Actions: []nativeui.Action{refreshAction}}, nil
}

// --- Builds ---------------------------------------------------------------

func (s *screens) buildsScreen(_ context.Context, r nativeui.Request) (nativeui.Screen, error) {
	list := &nativeui.List{Header: "Builds", SearchKey: "search", SearchPlaceholder: "Search builds",
		Empty: "No builds yet. Builds made with gofastr-native build or run appear here."}
	if s.historyPath == "" {
		list.Empty = "The build history is off (GOFASTR_NATIVE_HISTORY)."
	}
	builds := s.builds()
	query := strings.ToLower(strings.TrimSpace(r.Values["search"]))
	for _, rec := range builds {
		label := buildLabel(rec)
		if query != "" && !strings.Contains(strings.ToLower(label+" "+rec.ID+" "+platformLabel(rec.Platform)), query) {
			continue
		}
		row := nativeui.Row{ID: buildToken(rec), Title: label,
			Subtitle:    platformLabel(rec.Platform) + " · " + rec.Time.Local().Format("2 Jan 15:04"),
			Destination: "/builds/" + buildToken(rec)}
		// A folder (a Mac app) has no single size.
		if rec.Bytes > 0 {
			row.Metadata = size(rec.Bytes)
		}
		list.Rows = append(list.Rows, row)
	}
	if query != "" {
		list.Empty = "No builds match."
	}
	list.Footer = matched(len(list.Rows), len(builds), query, "build")
	return nativeui.Screen{Title: "Builds", Prompt: "Made with gofastr-native", Tabs: tabs, ActiveTab: "builds", List: list}, nil
}

// buildToken names a build in a route and a row: a short hash of its
// time, app and platform, which hold characters a route token may not.
func buildToken(r buildhistory.Record) string {
	sum := sha256.Sum256([]byte(buildKey(r)))
	return hex.EncodeToString(sum[:8])
}

func (s *screens) build(r nativeui.Request) (buildhistory.Record, error) {
	token := r.Params["build"]
	for _, rec := range s.builds() {
		if buildToken(rec) == token {
			return rec, nil
		}
	}
	return buildhistory.Record{}, notFound("This build")
}

func (s *screens) buildScreen(_ context.Context, r nativeui.Request) (nativeui.Screen, error) {
	rec, err := s.build(r)
	if err != nil {
		return nativeui.Screen{}, err
	}
	// The heading names the build; the text starts with its ID.
	detail := text(buildDetail(rec, s.now()))
	detail = strings.TrimPrefix(detail, buildLabel(rec)+"\n")
	screen := nativeui.Screen{Title: buildLabel(rec), Prompt: platformLabel(rec.Platform), Text: detail}
	// Only phone builds install on a device; a desktop build runs where it
	// was built.
	if phoneBuild(rec) {
		screen.Actions = []nativeui.Action{{ID: "install", Label: "Install…", Primary: true}}
	}
	return screen, nil
}

// chooseDevice asks which device to install a build on. Devices it does
// not fit are listed, disabled, with the reason.
func phoneBuild(r buildhistory.Record) bool {
	return strings.HasPrefix(r.Platform, "ios-") || strings.HasPrefix(r.Platform, "android-")
}

func (s *screens) chooseDevice(ctx context.Context, r nativeui.Request) (nativeui.Result, error) {
	rec, err := s.build(r)
	if err != nil {
		return nativeui.Result{}, err
	}
	if !phoneBuild(rec) {
		return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: buildLabel(rec) + " is a " + platformLabel(rec.Platform) + " build; it runs on the computer that built it."}
	}
	devices, _ := s.listDevices(ctx)
	selection := &nativeui.Selection{Min: 1, Max: 1, Selected: []string{}}
	usable := 0
	for _, d := range devices {
		option := nativeui.SelectionOption{ID: d.ID, Label: d.Name + " (" + osLabel(d) + ")"}
		if good, why := Compatible(rec, d, s.now()); !good {
			option.Disabled, option.Detail = true, why
		} else if !d.Ready() {
			option.Disabled, option.Detail = true, stateLabel(d)
		} else {
			usable++
		}
		selection.Options = append(selection.Options, option)
	}
	if usable == 0 {
		return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "No device this computer reaches can install " + buildLabel(rec) + " now."}
	}
	return nativeui.Result{Presentation: &nativeui.Presentation{ID: "install", Kind: nativeui.PresentationDialog,
		Title: "Install " + buildLabel(rec), Message: "Choose a device.", Selection: selection, Dismissible: true,
		Choices: []nativeui.PresentationChoice{{ID: "install", Label: "Install"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}}, nil
}

func (s *screens) respondInstall(ctx context.Context, r nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
	if result.Cancelled || result.Choice != "install" || len(result.Selected) != 1 {
		return nativeui.Result{}, nil
	}
	rec, err := s.build(r)
	if err != nil {
		return nativeui.Result{}, err
	}
	d, err := s.device(ctx, result.Selected[0])
	if err != nil {
		return nativeui.Result{}, err
	}
	return s.install(ctx, d, rec)
}
