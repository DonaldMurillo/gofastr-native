package companion

import (
	"fmt"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/render/desktop"
)

var tabLabels = []string{"Devices", "Apps", "Builds", "Log"}

var (
	deviceColumns = []desktop.Column{{Title: "Device", Width: 190}, {Title: "Kind", Width: 140}, {Title: "OS", Width: 90}, {Title: "State", Width: 170}}
	appColumns    = []desktop.Column{{Title: "App", Width: 150}, {Title: "ID", Width: 220}, {Title: "Version", Width: 80}, {Title: "Build", Width: 70}}
	buildColumns  = []desktop.Column{{Title: "Built", Width: 120}, {Title: "App", Width: 140}, {Title: "Version", Width: 90}, {Title: "For", Width: 110}, {Title: "Profile", Width: 80}}
	logColumns    = []desktop.Column{{Title: "Line", Width: 900}}
)

// View builds the window from the current state. The renderer calls it on
// the window thread after input and after each update.
func (w *Window) View() desktop.View {
	w.mu.Lock()
	defer w.mu.Unlock()

	var body desktop.View
	switch w.tab {
	case AppsTab:
		body = w.appsView()
	case BuildsTab:
		body = w.buildsView()
	case LogTab:
		body = w.logView()
	default:
		body = w.devicesView()
	}
	status := body.Status
	switch {
	case w.busy != "":
		status = w.busy
	case w.message != "":
		status = w.message
	}

	refresh := desktop.Button{Label: "Refresh", Disabled: w.listing, Press: w.Refresh}
	if w.listing {
		refresh.Label = "Refreshing…"
	}
	toolbar := []desktop.Node{desktop.PushButton("refresh", refresh)}
	for _, b := range body.Buttons {
		toolbar = append(toolbar, desktop.PushButton(fmt.Sprintf("action-%d-%s", w.tab, b.Label), b))
	}
	if len(body.Filter.Options) > 0 {
		toolbar = append([]desktop.Node{desktop.SelectBox("device", body.Filter).Width(280)}, toolbar...)
	}
	content := desktop.VStack(6,
		desktop.HStack(8, toolbar...).Height(40),
		desktop.Split(fmt.Sprintf("split-%d", w.tab), 62,
			desktop.VirtualTable(fmt.Sprintf("table-%d", w.tab), body.Table),
			desktop.Details(fmt.Sprintf("details-%d", w.tab), body.Detail),
		),
	)
	if w.tab == LogTab {
		content = desktop.VStack(6,
			desktop.HStack(8, toolbar...).Height(40),
			desktop.VirtualTable("table-log", body.Table),
		)
	}
	root := desktop.VStack(6,
		desktop.Heading("Devices"),
		desktop.TabStrip("tabs", desktop.Tabs{Labels: tabLabels, Selected: w.tab, Change: w.setTab}, content),
		desktop.Status(status),
	).Padding(12)
	if w.confirm != nil {
		root = w.confirmLayer(root)
	}
	return desktop.View{
		Title:   "GoFastr Devices",
		Content: root,
		Buttons: append([]desktop.Button{refresh}, body.Buttons...),
		Filter:  body.Filter,
		Table:   body.Table,
		Detail:  body.Detail,
		Status:  status,
	}
}

func (w *Window) setTab(tab int) {
	w.mu.Lock()
	if tab >= 0 && tab < len(tabLabels) {
		w.tab = tab
	}
	w.mu.Unlock()
}

func (w *Window) selectDevice(id string) {
	w.mu.Lock()
	if w.device != id {
		w.device, w.app = id, ""
	}
	w.mu.Unlock()
	w.spawn(func() { w.loadApps(id, false) })
}

// devicesView needs mu held.
func (w *Window) devicesView() desktop.View {
	devices := w.devices
	selected := -1
	for i, d := range devices {
		if d.ID == w.device {
			selected = i
		}
	}
	keys := make([]string, len(devices))
	for i, d := range devices {
		keys[i] = d.ID
	}
	v := desktop.View{
		Table: desktop.Table{
			Key: strings.Join(keys, ","), Columns: deviceColumns, Count: len(devices), Selected: selected,
			Cell: func(row, column int) string {
				if row < 0 || row >= len(devices) {
					return ""
				}
				d := devices[row]
				return [...]string{d.Name, kindLabel(d), osLabel(d), stateLabel(d)}[column%4]
			},
			Select: func(row int) {
				if row >= 0 && row < len(devices) {
					w.selectDevice(devices[row].ID)
				}
			},
		},
		Detail: desktop.Detail{Title: "Device", Text: "Select a device to see its details."},
	}
	if selected >= 0 {
		d := devices[selected]
		v.Detail.Text = deviceDetail(d)
		v.Detail.Copy = d.ID
	}
	switch {
	case !w.listed:
		v.Status = "Looking for devices…"
	default:
		v.Status = count(len(devices), "device")
		for _, err := range w.listErrs {
			v.Status += " · " + oneLine(err)
		}
	}
	if w.listed && len(devices) == 0 && len(w.listErrs) == 0 {
		v.Detail.Text = "No devices found. Connect a phone with a cable, boot a simulator, or start an emulator, then press Refresh."
	}
	return v
}

// deviceChoice is the device picker on the Apps and Builds tabs. Needs mu
// held.
func (w *Window) deviceChoice() (desktop.Choice, devicekit.Device, bool) {
	c := desktop.Choice{Selected: -1}
	ids := make([]string, len(w.devices))
	for i, d := range w.devices {
		ids[i] = d.ID
		c.Options = append(c.Options, d.Name+" · "+stateLabel(d))
		if d.ID == w.device {
			c.Selected = i
		}
	}
	c.Change = func(i int) {
		if i >= 0 && i < len(ids) {
			w.selectDevice(ids[i])
		}
	}
	if c.Selected < 0 {
		if len(c.Options) == 0 {
			c.Options = []string{"No devices"}
		}
		return c, devicekit.Device{}, false
	}
	return c, w.devices[c.Selected], true
}

// appsView needs mu held.
func (w *Window) appsView() desktop.View {
	choice, d, ok := w.deviceChoice()
	v := desktop.View{
		Filter: choice,
		Detail: desktop.Detail{Title: "App", Text: "Select an app to see its details."},
		Table:  desktop.Table{Columns: appColumns, Selected: -1, Cell: func(int, int) string { return "" }, Select: func(int) {}},
	}
	busy := w.busy != ""
	v.Buttons = []desktop.Button{
		{Label: "Launch", Disabled: true},
		{Label: "Install latest build", Disabled: true},
		{Label: "Log", Disabled: true},
		{Label: "Uninstall…", Disabled: true},
	}
	if !ok {
		v.Status = "Select a device."
		return v
	}
	if !d.Ready() {
		v.Detail.Text = d.Name + " is not ready: " + stateLabel(d) + "."
		v.Status = "Apps on " + d.Name + " cannot be listed now."
		return v
	}
	list := w.apps[d.ID]
	var apps []devicekit.App
	switch {
	case list == nil || (list.loading && list.loaded.IsZero()):
		v.Status = "Reading the apps on " + d.Name + "…"
	case list.err != nil && list.apps == nil:
		v.Status = "Could not list the apps on " + d.Name + ": " + oneLine(list.err)
	default:
		apps = w.named(list.apps)
		v.Status = count(len(apps), "app") + " on " + d.Name
		switch {
		case list.loading:
			v.Status += " · reading again…"
		case list.err != nil:
			v.Status += " · the last read failed: " + oneLine(list.err)
		}
	}
	selected := -1
	for i, a := range apps {
		if a.ID == w.app {
			selected = i
		}
	}
	var loaded string
	if list != nil {
		loaded = list.loaded.String()
	}
	v.Table = desktop.Table{
		Key: d.ID + " " + loaded, Columns: appColumns, Count: len(apps), Selected: selected,
		Cell: func(row, column int) string {
			if row < 0 || row >= len(apps) {
				return ""
			}
			a := apps[row]
			return [...]string{a.Name, a.ID, a.Version, a.Build}[column%4]
		},
		Select: func(row int) {
			w.mu.Lock()
			if row >= 0 && row < len(apps) {
				w.app = apps[row].ID
			} else {
				w.app = ""
			}
			w.mu.Unlock()
		},
	}
	if selected < 0 {
		return v
	}
	a := apps[selected]
	rec, found, installable, why := w.latestBuild(a.ID, d)
	var text strings.Builder
	fmt.Fprintf(&text, "%s\r\n%s\r\n", appName(a), a.ID)
	if a.Version != "" || a.Build != "" {
		fmt.Fprintf(&text, "Version %s, build %s\r\n", dash(a.Version), dash(a.Build))
	}
	if a.Path != "" {
		fmt.Fprintf(&text, "%s\r\n", a.Path)
	}
	text.WriteString("\r\n")
	switch {
	case !found:
		text.WriteString("No build of this app in the build history.")
	case installable:
		fmt.Fprintf(&text, "Latest build: %s, built %s.", buildLabel(rec), rec.Time.Local().Format("2 Jan 15:04"))
	default:
		fmt.Fprintf(&text, "Latest build: %s, built %s, cannot be installed here: %s.", buildLabel(rec), rec.Time.Local().Format("2 Jan 15:04"), why)
	}
	v.Detail.Text, v.Detail.Copy = text.String(), a.ID
	v.Buttons = []desktop.Button{
		{Label: "Launch", Disabled: busy, Press: func() { w.launch(d, a) }},
		{Label: "Install latest build", Disabled: busy || !installable, Press: func() { w.install(d, rec) }},
		{Label: "Log", Disabled: busy || (d.Platform == devicekit.IOS && d.Kind == devicekit.Physical), Press: func() { w.readLogs(d, a) }},
		{Label: "Uninstall…", Disabled: busy, Press: func() {
			w.mu.Lock()
			w.confirm = &pendingUninstall{device: d, app: a}
			w.mu.Unlock()
		}},
	}
	if d.Platform == devicekit.IOS && d.Kind == devicekit.Physical {
		v.Detail.Text += "\r\n\r\nThe iPhone's log is in Console.app."
	}
	return v
}

// confirmLayer asks before an uninstall. Needs mu held.
func (w *Window) confirmLayer(root desktop.Node) desktop.Node {
	p := *w.confirm
	cancel := func() {
		w.mu.Lock()
		w.confirm = nil
		w.mu.Unlock()
	}
	return desktop.DialogLayer("confirm-uninstall", desktop.Dialog{
		Title:   "Uninstall " + appName(p.app) + "?",
		Content: desktop.Text("This removes " + p.app.ID + " and its data from " + p.device.Name + "."),
		Confirm: "Uninstall", Cancel: "Cancel", Width: 420,
		OnConfirm: func() {
			w.mu.Lock()
			pending := w.confirm
			w.confirm = nil
			w.mu.Unlock()
			// The dialog may have been closed by a refresh that lost the
			// device; only the uninstall still pending runs.
			if pending != nil && pending.device.ID == p.device.ID && pending.app.ID == p.app.ID {
				w.uninstall(pending.device, pending.app)
			}
		},
		OnCancel: cancel,
	}, root)
}

// buildsView needs mu held.
func (w *Window) buildsView() desktop.View {
	builds := w.builds
	choice, d, ok := w.deviceChoice()
	selected := -1
	for i, r := range builds {
		if buildKey(r) == w.build {
			selected = i
		}
	}
	key := "none"
	if len(builds) > 0 {
		key = buildKey(builds[0])
	}
	v := desktop.View{
		Filter: choice,
		Table: desktop.Table{
			Key: key, Columns: buildColumns, Count: len(builds), Selected: selected,
			Cell: func(row, column int) string {
				if row < 0 || row >= len(builds) {
					return ""
				}
				r := builds[row]
				version := r.Version
				if r.Build != 0 {
					version += fmt.Sprintf(" (%d)", r.Build)
				}
				return [...]string{r.Time.Local().Format("2 Jan 15:04"), nameOr(r.Name, r.ID), version, platformLabel(r.Platform), r.Profile}[column%5]
			},
			Select: func(row int) {
				w.mu.Lock()
				if row >= 0 && row < len(builds) {
					w.build = buildKey(builds[row])
				} else {
					w.build = ""
				}
				w.mu.Unlock()
			},
		},
		Detail:  desktop.Detail{Title: "Build", Text: "Select a build to see its details."},
		Buttons: []desktop.Button{{Label: "Install on device", Disabled: true}},
	}
	switch {
	case w.historyPath == "":
		v.Status = "Build history is off (" + buildhistory.Env + "=off)."
		v.Detail.Text = "Build history is off."
	case w.historyErr != nil:
		v.Status = "Could not read the build history: " + oneLine(w.historyErr)
	default:
		v.Status = count(len(builds), "build") + " · " + w.historyPath
	}
	if len(builds) == 0 && w.historyPath != "" {
		v.Detail.Text = "No builds yet. gofastr-native build and run record each build they finish here."
	}
	if selected < 0 {
		return v
	}
	r := builds[selected]
	text := buildDetail(r, w.now())
	if ok {
		good, why := Compatible(r, d, w.now())
		install := desktop.Button{Label: "Install on " + d.Name, Disabled: w.busy != "" || !good || !d.Ready(), Press: func() { w.install(d, r) }}
		v.Buttons = []desktop.Button{install}
		switch {
		case !d.Ready():
			text += "\r\n\r\n" + d.Name + " is not ready: " + stateLabel(d) + "."
		case !good:
			text += "\r\n\r\nCannot be installed on " + d.Name + ": " + why + "."
		}
	}
	v.Detail.Text, v.Detail.Copy = text, r.Artifact
	return v
}

// logView needs mu held.
func (w *Window) logView() desktop.View {
	lines := w.logs
	v := desktop.View{
		Table: desktop.Table{
			Key: fmt.Sprint(w.logsKey), Columns: logColumns, Count: len(lines), Selected: w.logLine,
			Cell: func(row, _ int) string {
				if row < 0 || row >= len(lines) {
					return ""
				}
				return lines[row]
			},
			Select: func(row int) {
				w.mu.Lock()
				w.logLine = row
				w.mu.Unlock()
			},
		},
	}
	if w.logLine >= 0 && w.logLine < len(lines) {
		v.Table.Copy = lines[w.logLine]
	}
	switch {
	case w.logsFor == "":
		v.Status = "Select an app on the Apps tab and press Log."
	case len(lines) == 0:
		v.Status = "No recent log lines from " + w.logsFor + "."
	default:
		v.Status = "Last " + count(len(lines), "log line") + " of " + w.logsFor
	}
	return v
}

func deviceDetail(d devicekit.Device) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\r\n%s, %s\r\n\r\n", d.Name, kindLabel(d), osLabel(d))
	fmt.Fprintf(&b, "State: %s\r\n", stateLabel(d))
	if d.Model != "" {
		fmt.Fprintf(&b, "Model: %s\r\n", d.Model)
	}
	fmt.Fprintf(&b, "ID: %s\r\n", d.ID)
	if d.UDID != "" && d.UDID != d.ID {
		fmt.Fprintf(&b, "UDID: %s\r\n", d.UDID)
	}
	if d.Platform == devicekit.IOS && d.Kind == devicekit.Physical {
		fmt.Fprintf(&b, "Paired: %s · Developer Mode: %s · Developer services mounted: %s\r\n",
			yesNo(d.Paired), dash(d.DeveloperMode), yesNo(d.DDI))
	}
	return b.String()
}

func buildDetail(r buildhistory.Record, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\r\n%s\r\n", buildLabel(r), r.ID)
	fmt.Fprintf(&b, "Built %s by gofastr-native %s for %s, %s profile\r\n", r.Time.Local().Format("Mon 2 Jan 2006 15:04"), r.Command, platformLabel(r.Platform), dash(r.Profile))
	if r.Device != "" {
		fmt.Fprintf(&b, "Device: %s\r\n", r.Device)
	}
	fmt.Fprintf(&b, "\r\n%s\r\n", r.Artifact)
	if r.App != "" && r.App != r.Artifact {
		fmt.Fprintf(&b, "%s\r\n", r.App)
	}
	if r.SHA256 != "" {
		fmt.Fprintf(&b, "SHA-256 %s, %s\r\n", r.SHA256, size(r.Bytes))
	}
	if s := r.Signing; s != nil {
		fmt.Fprintf(&b, "\r\nSigned with %s (%s), team %s\r\n", dash(s.ProfileName), dash(s.ProfileKind), dash(s.Team))
		if !s.Expiry.IsZero() {
			word := "expires"
			if now.After(s.Expiry) {
				word = "expired"
			}
			fmt.Fprintf(&b, "Profile %s %s\r\n", word, s.Expiry.Local().Format("2 Jan 2006"))
		}
		if len(s.Devices) > 0 {
			fmt.Fprintf(&b, "Profile lists %s\r\n", count(len(s.Devices), "device"))
		}
	}
	return b.String()
}

func kindLabel(d devicekit.Device) string {
	switch {
	case d.Kind == devicekit.Simulator:
		return "Simulator"
	case d.Kind == devicekit.Emulator:
		return "Emulator"
	}
	kind := dash(d.Type)
	if d.Platform == devicekit.Android {
		kind = "Android phone"
	}
	switch d.Transport {
	case devicekit.USB:
		kind += " · USB"
	case devicekit.Network:
		kind += " · Wi-Fi"
	}
	return kind
}

func osLabel(d devicekit.Device) string {
	name := "iOS"
	if d.Platform == devicekit.Android {
		name = "Android"
	}
	if d.OSVersion == "" {
		return name
	}
	return name + " " + d.OSVersion
}

// stateLabel says whether apps can be installed now, and if not, what the
// person can do.
func stateLabel(d devicekit.Device) string {
	switch {
	case d.Platform == devicekit.IOS && d.Kind == devicekit.Physical:
		switch {
		case !d.Paired:
			return "Not paired: trust this Mac on the phone"
		case d.DeveloperMode != "enabled":
			return "Developer Mode off"
		case d.Transport == "":
			return "Not reachable"
		}
		return "Ready"
	case d.Kind == devicekit.Simulator:
		switch {
		case !d.Available:
			return "Runtime not installed"
		case d.State == "Booted":
			// Started, it takes installs like a ready phone does.
			return "Ready"
		case d.State == "Shutdown":
			return "Shut down"
		}
		return dash(d.State)
	}
	switch {
	case d.State == "device":
		return "Ready"
	case d.State == "unauthorized":
		return "Allow USB debugging on the phone"
	case d.State == "offline":
		return "Offline"
	}
	return dash(d.State)
}

func platformLabel(p string) string {
	switch p {
	case "ios-sim":
		return "iOS Simulator"
	case "ios-device":
		return "iPhone"
	case "android-emu":
		return "Android Emulator"
	case "android-device":
		return "Android phone"
	case "macos":
		return "Mac"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return dash(p)
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func dash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func nameOr(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// named fills in app names a tool does not report (adb lists packages
// only) from the build history. Needs mu held.
func (w *Window) named(apps []devicekit.App) []devicekit.App {
	out := make([]devicekit.App, len(apps))
	for i, a := range apps {
		if a.Name == "" {
			for _, r := range w.builds {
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
