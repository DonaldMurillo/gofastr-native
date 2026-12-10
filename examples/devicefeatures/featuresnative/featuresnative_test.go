package featuresnative

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestEveryDemoActionUsesValidSharedServiceContracts(t *testing.T) {
	app, err := newApp(new(deviceObservations))
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/features", "/features/network", "/features/inbox", "/features/secure", "/features/widgets", "/features/location", "/features/sign-in", "/features/calendar", "/features/refresh", "/features/device"} {
		screen, err := app.Render(context.Background(), route, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range screen.Actions {
			response, err := app.Dispatch(context.Background(), route, action.ID, nil)
			if err != nil {
				t.Fatalf("%s/%s: %v", route, action.ID, err)
			}
			if response.Service != nil {
				if err := response.Service.Validate(); err != nil {
					t.Fatalf("%s/%s: %v", route, action.ID, err)
				}
			}
		}
	}
}

func demoCommand(t *testing.T) func(nativeui.Command) nativeui.Reply {
	t.Helper()
	return func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		data, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := Command(string(data))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(encoded), &reply); err != nil || reply.Error != nil {
			t.Fatalf("%s: %+v (%v)", command.Kind, reply, err)
		}
		return reply
	}
}

func TestDemoStatusBarUsesAdvertisedOperations(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	send := demoCommand(t)
	hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
	}}
	older := send(nativeui.Command{Kind: "hello", Hello: hello})
	root := send(nativeui.Command{Kind: "open", Connection: older.Connection, Route: Root()})
	for _, row := range root.Screen.List.Rows {
		if row.Destination == statusBarPath {
			t.Fatal("demo showed the status-bar screen without advertised operations")
		}
	}
	hello.Capabilities[nativeui.CapabilityStatusBar] = nativeui.SupportAvailable
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityStatusBar: {string(statusbar.DarkIcons)}}
	connection := send(nativeui.Command{Kind: "hello", Hello: hello}).Connection
	root = send(nativeui.Command{Kind: "open", Connection: connection, Route: Root()})
	visible := false
	for _, row := range root.Screen.List.Rows {
		if row.Destination == statusBarPath {
			visible = true
		}
	}
	if !visible {
		t.Fatal("demo did not show the status-bar screen")
	}
	opened := send(nativeui.Command{Kind: "open", Connection: connection, Route: statusBarPath})
	if actions := opened.Screen.Actions; len(actions) != 1 || actions[0].ID != string(statusbar.DarkIcons) {
		t.Fatalf("status-bar actions = %+v", actions)
	}
	command := nativeui.Command{Kind: "action", Action: string(statusbar.DarkIcons), RequestID: "icons", Connection: connection, Instance: opened.Instance, Revision: 1}
	send(command)
	command.Kind = "complete"
	admitted := send(command)
	if admitted.ServiceID == "" || admitted.Response.Service.StatusBar.Operation != statusbar.DarkIcons {
		t.Fatalf("status-bar service = %+v", admitted)
	}
	command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", admitted.ServiceID, 2
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
	if result := send(command); result.Response.Announcement != "Set dark status-bar icons." {
		t.Fatalf("status-bar result = %+v", result.Response)
	}
}

func TestDemoOrientationUsesAdvertisedActionsAndKeepsDraft(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	send := demoCommand(t)
	hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
		}}
	connected := send(nativeui.Command{Kind: "hello", Hello: hello})
	opened := send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
	if slices.ContainsFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "orientation" }) {
		t.Fatal("a WebView without orientation support advertised the demo")
	}

	hello.Renderer = "android"
	hello.Capabilities[nativeui.CapabilityScreenOrientation] = nativeui.SupportAvailable
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityScreenOrientation: {"landscape", "reset"}}
	connected = send(nativeui.Command{Kind: "hello", Hello: hello})
	opened = send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
	index := slices.IndexFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "orientation" })
	if index == -1 {
		t.Fatal("orientation demo missing from the native Android list")
	}
	opened = send(nativeui.Command{Kind: "open", Route: opened.Screen.List.Rows[index].Destination, Connection: connected.Connection})
	if actions := opened.Screen.Actions; len(actions) != 2 || actions[0].ID != "landscape" || actions[1].ID != "reset" {
		t.Fatalf("orientation actions = %+v", actions)
	}
	command := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
		Revision: 1, Action: "landscape", RequestID: "landscape", Values: map[string]string{"sample": "Keep this draft"}}
	send(command)
	command.Kind = "complete"
	admitted := send(command)
	if admitted.ServiceID == "" || admitted.Response.Service.Orientation.Operation != orientation.Landscape || !admitted.Editor.DraftStored {
		t.Fatalf("orientation admission or draft storage failed: %+v", admitted)
	}
	command.Kind, command.RequestID, command.ServiceID = "service-result", "result", admitted.ServiceID
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "App orientation request accepted."}
	observed := send(command)
	if observed.Response.Announcement != command.ServiceResult.Message || observed.Editor.Values["sample"] != "Keep this draft" || !observed.Editor.Dirty {
		t.Fatalf("orientation result or draft mismatch: %+v", observed)
	}
}

func TestDemoKeepAwakeThroughBinding(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	send := demoCommand(t)
	hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
	}}
	connect := func() nativeui.Reply {
		connection := send(nativeui.Command{Kind: "hello", Hello: &hello}).Connection
		return send(nativeui.Command{Kind: "open", Connection: connection, Route: "/features/device"})
	}
	if old := connect(); len(old.Screen.Actions) != 2 {
		t.Fatalf("host without keep-awake got actions: %+v", old.Screen.Actions)
	}
	hello.Capabilities[nativeui.CapabilityKeepAwake] = nativeui.SupportAvailable
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityKeepAwake: {keepawake.Set}}
	opened := connect()
	if len(opened.Screen.Actions) != 4 || opened.ServiceID != "" {
		t.Fatalf("keep-awake did not discover both explicit actions: %+v", opened)
	}
	for _, action := range []struct {
		id      string
		enabled bool
		message string
	}{
		{"keep-awake", true, "Keep-awake requested."},
		{"allow-sleep", false, "Keep-awake released."},
	} {
		command := nativeui.Command{Kind: "action", Connection: opened.Connection, Instance: opened.Instance, Revision: 1, RequestID: action.id, Action: action.id}
		send(command)
		command.Kind = "complete"
		admitted := send(command)
		if admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.KeepAwake == nil ||
			admitted.Response.Service.KeepAwake.Enabled != action.enabled {
			t.Fatalf("%s issued a different request: %+v", action.id, admitted)
		}
		command.Kind, command.ServiceID, command.RequestID = "service-result", admitted.ServiceID, action.id+"-result"
		command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
		if observed := send(command); observed.Response.Announcement != action.message {
			t.Fatalf("%s acknowledgement: %+v", action.id, observed)
		}
		command.Kind = "complete"
		send(command)
	}
}

func TestDemoCalendarAndScannerThroughBinding(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	send := demoCommand(t)
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityScanner: nativeui.SupportAvailable, nativeui.CapabilityCalendar: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityScanner:  {scanner.ModeImage},
			nativeui.CapabilityCalendar: {string(calendar.Edit)},
		},
	}})
	start := func(route, action string) (nativeui.Command, nativeui.Reply) {
		t.Helper()
		opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: route})
		if route == Root() && (len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "scan-image") {
			t.Fatalf("image-only host exposed other scanner modes: %+v", opened.Screen.Actions)
		}
		command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, Action: action, RequestID: "start"}
		send(command)
		command.Kind = "complete"
		shown := send(command)
		if shown.ServiceID == "" || shown.Response.Service == nil {
			t.Fatalf("service was not admitted: %+v", shown)
		}
		command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", shown.ServiceID, 2
		return command, shown
	}
	for _, test := range []struct {
		result nativeui.ServiceResult
		want   string
	}{
		{nativeui.ServiceResult{Status: nativeui.EffectCompleted, Calendar: &calendar.Result{EditorOutcome: calendar.EditorSaved}}, "Calendar event saved."},
		{nativeui.ServiceResult{Status: nativeui.EffectCancelled}, "Calendar editor: cancelled"},
		{nativeui.ServiceResult{Status: nativeui.EffectCompleted, Calendar: &calendar.Result{EditorOutcome: calendar.EditorClosed}}, "Calendar editor closed. Saving is not confirmed."},
		{nativeui.ServiceResult{Status: nativeui.EffectCompleted}, "Calendar editor closed. Saving is not confirmed."},
	} {
		command, shown := start("/features/calendar", "calendar-edit")
		request := shown.Response.Service.Calendar
		if request == nil || request.Operation != calendar.Edit || request.Event == nil || request.Event.Title != "GoFastr sample event" {
			t.Fatalf("editor request = %+v", request)
		}
		command.ServiceResult = &test.result
		if reply := send(command); reply.Response.Announcement != test.want {
			t.Fatalf("editor closed with %q, want %q", reply.Response.Announcement, test.want)
		}
		command.Kind = "complete"
		send(command)
	}

	command, shown := start(Root(), "scan-image")
	if request := shown.Response.Service.Scan; request == nil || request.Mode != scanner.ModeImage {
		t.Fatalf("scanner request = %+v", request)
	}
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCancelled}
	result := send(command)
	if result.Response.Navigation == nil || result.Response.Navigation.Route != "/features/scanned" {
		t.Fatalf("scan continuation = %+v", result.Response)
	}
	command.Kind = "complete"
	send(command)
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/features/scanned"})
	if opened.Screen.Text != "Device result: cancelled" {
		t.Fatalf("scan result = %+v", opened.Screen)
	}
}

func TestDemoAppEventsThroughBinding(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	owner := appEvents
	owned, _ := owner.SubscribeLifecycle()
	send := demoCommand(t)
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityLifecycle: nativeui.SupportAvailable, nativeui.CapabilityNetwork: nativeui.SupportAvailable,
			nativeui.CapabilityDeviceInfo: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityNetwork:    {network.Status, network.Observe},
			nativeui.CapabilityDeviceInfo: {string(deviceinfo.ReadLocale), deviceinfo.ObserveLocale},
		},
	}})
	if !hello.AppEvents {
		t.Fatal("Start did not attach the event owner")
	}
	send(nativeui.Command{Kind: "lifecycle", Connection: hello.Connection, Lifecycle: nativeui.Foreground})
	watch := send(nativeui.Command{Kind: "network-interest", Connection: hello.Connection}).NetworkWatch
	if watch == nil || !watch.Active {
		t.Fatal("Start did not subscribe to network status")
	}
	send(nativeui.Command{Kind: "network-change", Connection: hello.Connection, EventGeneration: watch.Generation,
		NetworkChange: &network.Result{Connected: true, Transport: "wifi", Validated: true}})
	reply := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/features/network"})
	if reply.Screen == nil || !strings.Contains(reply.Screen.Text, "foreground") || !strings.Contains(reply.Screen.Text, "transport: wifi") {
		t.Fatalf("network screen missed lifecycle or provider status: %+v", reply.Screen)
	}
	localeWatch := send(nativeui.Command{Kind: "locale-interest", Connection: hello.Connection}).LocaleWatch
	if localeWatch == nil || !localeWatch.Active {
		t.Fatal("Start did not subscribe to locale settings")
	}
	snapshot := deviceinfo.Locale{LanguageTag: "fr-CA", TimeZone: "America/Toronto"}
	send(nativeui.Command{Kind: "locale-change", Connection: hello.Connection, EventGeneration: localeWatch.Generation, LocaleChange: &snapshot})
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/features/locale"})
	if !strings.Contains(opened.Screen.Text, "Language fr-CA. Time zone America/Toronto.") {
		t.Fatalf("locale screen missed the observation: %+v", opened.Screen)
	}
	read := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, Action: "read", RequestID: "read"}
	send(read)
	read.Kind = "complete"
	shown := send(read)
	if shown.ServiceID == "" || shown.Response == nil || shown.Response.Service == nil ||
		shown.Response.Service.DeviceInfo == nil || shown.Response.Service.DeviceInfo.Operation != deviceinfo.ReadLocale {
		t.Fatalf("locale read was not admitted: %+v", shown)
	}
	read.Kind, read.RequestID, read.ServiceID, read.Revision = "service-result", "observed", shown.ServiceID, 2
	read.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &snapshot}}
	if got := send(read).Response.Announcement; got != "Language fr-CA. Time zone America/Toronto." {
		t.Fatalf("one-shot locale read = %q", got)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-owned:
		if ok {
			t.Fatal("Stop left a pending lifecycle event")
		}
	default:
		t.Fatal("Stop left its event stream open")
	}
}

func TestDeviceSnapshotText(t *testing.T) {
	for _, test := range []struct {
		result deviceinfo.Result
		want   string
	}{
		{deviceinfo.Result{Info: &deviceinfo.Info{Manufacturer: "Google", Model: "Pixel", Platform: "android", OSVersion: "14", APILevel: 34, Locale: "en-US", AppVersion: "1.0"}}, "Google Pixel; android 14 (API 34); locale en-US; app 1.0"},
		{deviceinfo.Result{Info: &deviceinfo.Info{}}, "app unknown"},
		{deviceinfo.Result{Battery: &deviceinfo.Battery{LevelKnown: true, Level: 42, State: deviceinfo.Charging, PowerSource: deviceinfo.AC}}, "Battery: 42% charging (ac), power save off."},
		{deviceinfo.Result{Battery: &deviceinfo.Battery{State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource, PowerSave: true}}, "Battery: unknown unknown (unknown), power save on."},
		{deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "und"}}, "Language unknown. Time zone unknown."},
		{deviceinfo.Result{}, "Device snapshot unavailable."},
	} {
		if got := snapshotText(test.result); !strings.Contains(got, test.want) {
			t.Fatalf("%q does not contain %q", got, test.want)
		}
	}
}

func TestCalendarMessages(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		result calendar.Result
		want   string
	}{
		{calendar.Result{Authorization: "full"}, "Calendar authorization: full"},
		{calendar.Result{Identifier: "event"}, "Sample event added."},
		{calendar.Result{}, "No calendar events"},
		{calendar.Result{Events: []calendar.Event{{Title: "GoFastr sample event", Start: now}}}, "GoFastr sample event — 2026-01-02T12:00:00Z"},
	} {
		if got := calendarMessage(test.result); !strings.Contains(got, test.want) {
			t.Fatalf("got %q, want %q", got, test.want)
		}
	}
}

func TestBackgroundRefreshRecordsTheLastRun(t *testing.T) {
	if err := Start(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	if lastRefresh() != "never" {
		t.Fatal("refresh reported before it ran")
	}
	if err := BackgroundRefresh(1_000); err != nil {
		t.Fatal(err)
	}
	if lastRefresh() == "never" {
		t.Fatal("refresh did not record its run")
	}
	CancelBackgroundRefresh()
}

// Android serves the root screen's Scan code action through the compiled
// barcode adapter; iOS serves the same scanner/v1 request natively.
func TestScannerAdapterIsRegisteredForAndroid(t *testing.T) {
	app, err := newApp(new(deviceObservations))
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range app.Extensions() {
		for _, capability := range definition.Manifest.Capabilities {
			if capability == string(nativeui.CapabilityScanner) && definition.Manifest.Android != nil {
				return
			}
		}
	}
	t.Fatal("no Android scanner/v1 adapter is registered")
}
