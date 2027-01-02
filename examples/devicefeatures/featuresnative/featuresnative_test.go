package featuresnative

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/orientation"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/statusbar"
	rtcfiles "github.com/DonaldMurillo/gofastr-native/extension/rtc/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr/battery/rtc"
	"github.com/DonaldMurillo/gofastr/core/router"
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

func TestEveryDemoActionUsesValidSharedServiceContracts(t *testing.T) {
	app, err := newApp(new(deviceObservations))
	mustErr(t, err)
	for _, route := range []string{"/features", "/features/network", "/features/inbox", "/features/secure", "/features/widgets", "/features/location", "/features/sign-in", "/features/calendar", "/features/refresh", "/features/jobs", "/features/device"} {
		screen, err := app.Render(context.Background(), route, nil)
		mustErr(t, err)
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
		mustErr(t, err)
		encoded, err := Command(string(data))
		mustErr(t, err)
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(encoded), &reply); err != nil || reply.Error != nil {
			t.Fatalf("%s: %+v (%v)", command.Kind, reply, err)
		}
		return reply
	}
}

func TestDemoStatusBarUsesAdvertisedOperations(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			mustErr(t, Start(t.TempDir()))
			t.Cleanup(func() { _ = Stop() })
			send := demoCommand(t)
			hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			}}
			older := send(nativeui.Command{Kind: "hello", Hello: hello})
			root := send(nativeui.Command{Kind: "open", Connection: older.Connection, Route: Root()})
			for _, row := range root.Screen.List.Rows {
				mustErrIf(t, row.Destination == statusBarPath, "demo showed the status-bar screen without advertised operations")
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
			mustErrIf(t, !visible, "demo did not show the status-bar screen")
			opened := send(nativeui.Command{Kind: "open", Connection: connection, Route: statusBarPath})
			if actions := opened.Screen.Actions; len(actions) != 1 || actions[0].ID != string(statusbar.DarkIcons) {
				t.Fatalf("status-bar actions = %+v", actions)
			}
			command := nativeui.Command{Kind: "action", Action: string(statusbar.DarkIcons), RequestID: "icons", Connection: connection, Instance: opened.Instance, Revision: 1}
			send(command)
			command.Kind = "complete"
			admitted := send(command)
			mustErrIf(t, admitted.ServiceID == "" || admitted.Response.Service.StatusBar.Operation != statusbar.DarkIcons, "status-bar service = %+v", admitted)
			command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "observed", admitted.ServiceID, 2
			command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
			if result := send(command); result.Response.Announcement != "Set dark status-bar icons." {
				t.Fatalf("status-bar result = %+v", result.Response)
			}
		})
	}
}

func TestDemoOrientationUsesAdvertisedActionsAndKeepsDraft(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			mustErr(t, Start(t.TempDir()))
			t.Cleanup(func() { _ = Stop() })
			send := demoCommand(t)
			hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				}}
			connected := send(nativeui.Command{Kind: "hello", Hello: hello})
			opened := send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
			mustErrIf(t, slices.ContainsFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "orientation" }),
				"a WebView without orientation support advertised the demo")
			hello.Renderer = renderer
			hello.Capabilities[nativeui.CapabilityScreenOrientation] = nativeui.SupportAvailable
			hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityScreenOrientation: {"landscape", "reset"}}
			connected = send(nativeui.Command{Kind: "hello", Hello: hello})
			opened = send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
			index := slices.IndexFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "orientation" })
			mustErrIf(t, index == -1, "orientation demo missing from the native %s list", renderer)
			opened = send(nativeui.Command{Kind: "open", Route: opened.Screen.List.Rows[index].Destination, Connection: connected.Connection})
			if actions := opened.Screen.Actions; len(actions) != 2 || actions[0].ID != "landscape" || actions[1].ID != "reset" {
				t.Fatalf("orientation actions = %+v", actions)
			}
			command := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				Revision: 1, Action: "landscape", RequestID: "landscape", Values: map[string]string{"sample": "Keep this draft"}}
			send(command)
			command.Kind = "complete"
			admitted := send(command)
			mustErrIf(t, admitted.ServiceID == "" || admitted.Response.Service.Orientation.Operation != orientation.Landscape || !admitted.Editor.DraftStored,
				"orientation admission or draft storage failed: %+v", admitted)
			command.Kind, command.RequestID, command.ServiceID = "service-result", "result", admitted.ServiceID
			command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "App orientation request accepted."}
			observed := send(command)
			mustErrIf(t, observed.Response.Announcement != command.ServiceResult.Message || observed.Editor.Values["sample"] != "Keep this draft" || !observed.Editor.Dirty,
				"orientation result or draft mismatch: %+v", observed)
		})
	}
}

func TestDemoKeepAwakeThroughBinding(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			mustErr(t, Start(t.TempDir()))
			t.Cleanup(func() { _ = Stop() })
			send := demoCommand(t)
			hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: map[nativeui.Capability]nativeui.Support{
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
			mustErrIf(t, len(opened.Screen.Actions) != 4 || opened.ServiceID != "", "keep-awake did not discover both explicit actions: %+v", opened)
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
				if admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.KeepAwake == nil || admitted.Response.Service.KeepAwake.Enabled != action.enabled {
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
		})
	}
}

func TestDemoCalendarAndScannerThroughBinding(t *testing.T) {
	mustErr(t, Start(t.TempDir()))
	t.Cleanup(func() { _ = Stop() })
	send := demoCommand(t)
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityScanner: nativeui.SupportAvailable, nativeui.CapabilityCalendar: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{nativeui.CapabilityScanner: {scanner.ModeImage}, nativeui.CapabilityCalendar: {string(calendar.Edit)}},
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
		mustErrIf(t, shown.ServiceID == "" || shown.Response.Service == nil, "service was not admitted: %+v", shown)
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
		mustErrIf(t, request == nil || request.Operation != calendar.Edit || request.Event == nil || request.Event.Title != "GoFastr sample event", "editor request = %+v", request)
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
	mustErr(t, Start(t.TempDir()))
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
	mustErrIf(t, !hello.AppEvents, "Start did not attach the event owner")
	send(nativeui.Command{Kind: "lifecycle", Connection: hello.Connection, Lifecycle: nativeui.Foreground})
	watch := send(nativeui.Command{Kind: "network-interest", Connection: hello.Connection}).NetworkWatch
	mustErrIf(t, watch == nil || !watch.Active, "Start did not subscribe to network status")
	send(nativeui.Command{Kind: "network-change", Connection: hello.Connection, EventGeneration: watch.Generation,
		NetworkChange: &network.Result{Connected: true, Transport: "wifi", Validated: true}})
	reply := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/features/network"})
	mustErrIf(t, reply.Screen == nil || !strings.Contains(reply.Screen.Text, "foreground") || !strings.Contains(reply.Screen.Text, "transport: wifi"),
		"network screen missed lifecycle or provider status: %+v", reply.Screen)
	localeWatch := send(nativeui.Command{Kind: "locale-interest", Connection: hello.Connection}).LocaleWatch
	mustErrIf(t, localeWatch == nil || !localeWatch.Active, "Start did not subscribe to locale settings")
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
	mustErrIf(t, shown.ServiceID == "" || shown.Response == nil || shown.Response.Service == nil ||
		shown.Response.Service.DeviceInfo == nil || shown.Response.Service.DeviceInfo.Operation != deviceinfo.ReadLocale,
		"locale read was not admitted: %+v", shown)
	read.Kind, read.RequestID, read.ServiceID, read.Revision = "service-result", "observed", shown.ServiceID, 2
	read.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &snapshot}}
	if got := send(read).Response.Announcement; got != "Language fr-CA. Time zone America/Toronto." {
		t.Fatalf("one-shot locale read = %q", got)
	}
	mustErr(t, Stop())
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
	mustErr(t, Start(t.TempDir()))
	t.Cleanup(func() { _ = Stop() })
	mustErrIf(t, lastRefresh() != "never", "refresh reported before it ran")
	mustErr(t, BackgroundRefresh(1_000))
	mustErrIf(t, lastRefresh() == "never", "refresh did not record its run")
	CancelBackgroundRefresh()
	mustErrIf(t, lastTimestamp("last-job-sync") != "never", "named job reported before it ran")
	run, err := PrepareBackgroundJob("sync", 1_000)
	mustErr(t, err)
	mustErr(t, run.Execute())
	mustErrIf(t, lastTimestamp("last-job-sync") == "never", "named job did not record its run")
}

func TestScannerAdapterIsRegisteredForAndroid(t *testing.T) {
	app, err := newApp(new(deviceObservations))
	mustErr(t, err)
	for _, definition := range app.Extensions() {
		for _, capability := range definition.Manifest.Capabilities {
			if capability == string(nativeui.CapabilityScanner) && definition.Manifest.Android != nil {
				return
			}
		}
	}
	t.Fatal("no Android scanner/v1 adapter is registered")
}

func TestLocationResultsAreVisibleWithStableIDs(t *testing.T) {
	routes, ctx := newLocationRoutes(), context.Background()
	route := routes[0]
	for index, operation := range []string{"status", "authorize", "current", "track"} {
		response, err := route.Actions[operation](ctx, nativeui.Request{})
		mustErr(t, err)
		mustErr(t, response.Service.Validate())
		mustErrIf(t, string(response.Service.Location.Operation) != operation, "wrong location operation")
		mustErrIf(t, operation == "track" && (response.Service.Location.MaxSamples != 5 || response.Service.Location.DurationMillis != 5000),
			"tracking must be bounded to 5 samples over 5 seconds")
		observed := &location.Result{Permission: location.WhenInUse, ServicesEnabled: true}
		if operation == "current" || operation == "track" {
			observed.Fixes = []location.Fix{{Latitude: 37.3349, Longitude: -122.009}}
		}
		for _, result := range []nativeui.ServiceResult{
			{Status: nativeui.EffectCompleted, Location: observed},
			{Status: nativeui.EffectDenied, Permission: "denied"}, {Status: nativeui.EffectFailed},
		} {
			if _, err := route.Services["location"](ctx, nativeui.Request{Service: response.Service}, result); err != nil {
				t.Fatal(err)
			}
			screen, err := route.Screen(ctx, nativeui.Request{})
			mustErr(t, err)
			found := false
			for _, row := range screen.List.Rows {
				if row.ID != "location-"+operation {
					continue
				}
				found = true
				mustErrIf(t, !strings.Contains(row.Subtitle, string(result.Status)), "missing observed status")
				mustErrIf(t, result.Location != nil && len(result.Location.Fixes) > 0 && !strings.Contains(row.Subtitle, "37.3349, -122.0090"), "missing visible coordinates")
				mustErrIf(t, result.Status != nativeui.EffectCompleted && strings.Contains(row.Subtitle, "37.3349"), "failed result kept stale coordinates")
				detail, err := routes[index+1].Screen(ctx, nativeui.Request{})
				mustErr(t, err)
				mustErrIf(t, detail.Text != row.Subtitle, "detail must display the full result")
			}
			mustErrIf(t, !found, "missing stable result row")
		}
	}
}

func TestLocationInitiallyShowsNoCoordinates(t *testing.T) {
	routes := newLocationRoutes()
	screen, err := routes[0].Screen(context.Background(), nativeui.Request{})
	mustErr(t, err)
	for _, row := range screen.List.Rows {
		mustErrIf(t, row.Subtitle != "Not requested", "unexpected initial location")
	}
	for _, route := range routes[1:] {
		detail, err := route.Screen(context.Background(), nativeui.Request{})
		mustErr(t, err)
		mustErrIf(t, detail.Text != "Not requested", "unexpected initial detail")
	}
}

func TestLocationFailureMessageIsShown(t *testing.T) {
	route, ctx := newLocationRoutes()[0], context.Background()
	response, err := route.Actions["current"](ctx, nativeui.Request{})
	mustErr(t, err)
	for _, outcome := range []struct {
		result nativeui.ServiceResult
		want   string
	}{
		{nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Permission: "when_in_use", Message: "Location services are off."}, "unsupported; permission: when_in_use; Location services are off."},
		{nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "No location fix arrived in time."}, "failed; No location fix arrived in time."},
		{nativeui.ServiceResult{Status: nativeui.EffectDenied, Permission: "denied"}, "denied; permission: denied"},
	} {
		got, err := route.Services["location"](ctx, nativeui.Request{Service: response.Service}, outcome.result)
		mustErr(t, err)
		mustErrIf(t, got.Announcement != outcome.want, "announcement = %q, want %q", got.Announcement, outcome.want)
	}
}

func TestSendFileScreenMovesAFileBothWays(t *testing.T) {
	signaler := rtc.New(rtc.Config{Path: "/rtc/signal", Authorize: func(q *http.Request) (rtc.Join, error) {
		name := strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer ")
		return rtc.Join{Room: "desk", PeerID: "p-" + name, User: name, DisplayName: name}, nil
	}})
	routes := router.New()
	signaler.Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(func() { signaler.Close(); server.Close() })
	address := "ws" + strings.TrimPrefix(server.URL, "http") + "/rtc/signal?room=desk"

	mustErr(t, Start(t.TempDir()))
	t.Cleanup(func() { _ = Stop() })
	route, ctx := sendFileRoute(), context.Background()
	screen, err := route.Screen(ctx, nativeui.Request{})
	mustErr(t, err)
	mustErrIf(t, screen.Form == nil || len(screen.Actions) != 1 || screen.Actions[0].ID != "join", "before joining: %+v", screen)
	_, err = route.Actions["join"](ctx, nativeui.Request{Values: map[string]string{"address": "ws://example.com/rtc"}})
	mustErrIf(t, err == nil || !strings.Contains(err.Error(), "wss"), "joining over plain ws: %v", err)
	_, err = route.Actions["join"](ctx, nativeui.Request{Values: map[string]string{"address": address, "token": "phone"}})
	mustErr(t, err)

	other, err := rtcfiles.Join(rtcfiles.Config{URL: address, AuthToken: "laptop", Dir: t.TempDir()})
	mustErr(t, err)
	t.Cleanup(other.Close)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			mustErrIf(t, time.Now().After(end), "never happened: %s", what)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("laptop: %+v\nphone: %s", other.State(), fileSender.text())
		}
	})
	wait("the devices are linked", func() bool {
		peers := other.State().Peers
		return len(peers) == 1 && peers[0].Link == rtcfiles.LinkReady && strings.Contains(fileSender.text(), "laptop: ready")
	})

	picked := filepath.Join(t.TempDir(), "picked.txt")
	mustErr(t, os.WriteFile(picked, []byte("from the phone"), 0o600))
	file, err := os.Open(picked)
	mustErr(t, err)
	handle, err := files.NewHandle(file, "picked.txt", "text/plain")
	mustErr(t, err)
	result, err := route.Files["send"](ctx, nativeui.Request{}, nativeui.FileResult{Status: nativeui.EffectCompleted, Handle: handle})
	mustErr(t, err)
	mustErrIf(t, !strings.Contains(result.Announcement, "Offered picked.txt"), "send: %+v", result)
	wait("the offer arrives", func() bool { return len(other.State().Transfers) == 1 })
	mustErr(t, other.Accept(other.State().Transfers[0].ID))
	wait("the file arrived", func() bool { return other.State().Transfers[0].Status == rtcfiles.Done })
	wait("the picked handle is closed once the transfer is over", func() bool {
		_ = fileSender.text()
		_, err := handle.Open()
		return err != nil
	})

	back := filepath.Join(t.TempDir(), "back.txt")
	mustErr(t, os.WriteFile(back, []byte("from the laptop"), 0o600))
	source, err := rtcfiles.FromPath(back)
	mustErr(t, err)
	_, err = other.Send("p-phone", source)
	mustErr(t, err)
	wait("the phone sees the offer", func() bool { return strings.Contains(fileSender.text(), "receiving back.txt: waiting") })
	result, err = route.Actions["accept"](ctx, nativeui.Request{})
	mustErr(t, err)
	mustErrIf(t, result.Announcement != "Accepted 1 files.", "accept: %+v", result)
	wait("the phone has the file", func() bool { return strings.Contains(fileSender.text(), "receiving back.txt: done") })
	result, err = route.Actions["save"](ctx, nativeui.Request{})
	mustErr(t, err)
	mustErrIf(t, result.Files == nil || result.Files.StreamExport == nil || result.Files.StreamExport.Name != "back.txt", "save: %+v", result)
	reader, err := result.Files.StreamExport.Open(ctx)
	mustErr(t, err)
	saved, err := io.ReadAll(reader)
	mustErr(t, err)
	mustErr(t, reader.Close())
	mustErrIf(t, string(saved) != "from the laptop", "saved %q", saved)
	// Another file arrives while the person chooses where to save the first.
	later := filepath.Join(t.TempDir(), "later.txt")
	mustErr(t, os.WriteFile(later, []byte("arrived meanwhile"), 0o600))
	source, err = rtcfiles.FromPath(later)
	mustErr(t, err)
	_, err = other.Send("p-phone", source)
	mustErr(t, err)
	wait("the phone sees the second offer", func() bool { return strings.Contains(fileSender.text(), "receiving later.txt: waiting") })
	_, err = route.Actions["accept"](ctx, nativeui.Request{})
	mustErr(t, err)
	wait("the phone has the second file", func() bool { return strings.Contains(fileSender.text(), "receiving later.txt: done") })
	_, err = route.Files["save"](ctx, nativeui.Request{}, nativeui.FileResult{Status: nativeui.EffectCompleted})
	mustErr(t, err)
	_, err = result.Files.StreamExport.Open(ctx)
	mustErrIf(t, err == nil, "the app kept its copy after the person saved the file")
	mustErrIf(t, !strings.Contains(fileSender.text(), "receiving later.txt: done"), "a file that arrived during the save was removed: %s", fileSender.text())
	kept, err := route.Actions["save"](ctx, nativeui.Request{})
	mustErr(t, err)
	mustErrIf(t, kept.Files == nil || kept.Files.StreamExport.Name != "later.txt", "the later file is gone: %+v", kept)
	_, err = route.Actions["leave"](ctx, nativeui.Request{})
	mustErr(t, err)
	mustErrIf(t, fileSender.current() != nil, "the room is still there after Leave")
}

func TestStopWaitsForFileSender(t *testing.T) {
	mustErr(t, Start(t.TempDir()))
	fileSender.mu.Lock()
	changed := fileSender.changed
	fileSender.mu.Unlock()
	mustErr(t, Stop())
	select {
	case <-changed:
	default:
		t.Fatal("Stop returned before the file sender finished leaving")
	}
}

func TestSystemSurfacesRoute(t *testing.T) {
	t.Cleanup(func() {
		surfacesMu.Lock()
		surfacesLiveActive = false
		surfacesLastAdded = ""
		surfacesMu.Unlock()
	})
	app, err := newApp(new(deviceObservations))
	mustErr(t, err)
	ctx := context.Background()
	scr, err := app.Render(ctx, surfacesPath, nil)
	mustErr(t, err)
	mustErrIf(t, scr.Title != "System surfaces" || scr.LiveActivity != nil, "initial screen = %+v", scr)
	for _, action := range []string{"publish-widget", "publish-feed", "publish-quick-actions", "publish-spotlight"} {
		resp, err := app.Dispatch(ctx, surfacesPath, action, nil)
		mustErr(t, err)
		mustErrIf(t, resp.Service == nil, "%s returned no service", action)
	}
	if _, err := app.Dispatch(ctx, surfacesPath, "toggle-live", nil); err != nil {
		t.Fatal(err)
	}
	liveScr, err := app.Render(ctx, surfacesPath, nil)
	mustErr(t, err)
	mustErrIf(t, liveScr.LiveActivity == nil || len(liveScr.LiveActivity.Actions) != 2, "live activity = %+v", liveScr.LiveActivity)
	added, err := app.Dispatch(ctx, surfacesPath, "quick_add", map[string]string{"title": "Ship widgets", "priority": "high"})
	mustErr(t, err)
	mustErrIf(t, !strings.Contains(added.Announcement, "Ship widgets (high)"), "quick_add = %+v", added)
}

func TestDemoMediaControlsUsesAdvertisedOperations(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			mustErr(t, Start(t.TempDir()))
			t.Cleanup(func() { _ = Stop() })
			send := demoCommand(t)
			hello := &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				}}
			connected := send(nativeui.Command{Kind: "hello", Hello: hello})
			opened := send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
			mustErrIf(t, slices.ContainsFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "media-controls" }),
				"a WebView without media-controls support advertised the demo")
			hello.Renderer = renderer
			hello.Capabilities[nativeui.CapabilityLifecycle] = nativeui.SupportAvailable
			hello.Capabilities[nativeui.CapabilityMediaControls] = nativeui.SupportAvailable
			hello.Operations = map[nativeui.Capability][]string{
				nativeui.CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls},
			}
			connected = send(nativeui.Command{Kind: "hello", Hello: hello})
			opened = send(nativeui.Command{Kind: "open", Route: Root(), Connection: connected.Connection})
			index := slices.IndexFunc(opened.Screen.List.Rows, func(row nativeui.Row) bool { return row.ID == "media-controls" })
			mustErrIf(t, index == -1, "media-controls demo missing from the native %s list", renderer)
			opened = send(nativeui.Command{Kind: "open", Route: opened.Screen.List.Rows[index].Destination, Connection: connected.Connection})
			mustErrIf(t, len(opened.Screen.Actions) != 3, "media-controls actions = %+v", opened.Screen.Actions)
			for _, step := range []struct {
				action string
				op     mediacontrols.Operation
				want   string
			}{
				{"publish-playing", mediacontrols.Publish, "Published Now Playing controls (playing)."},
				{"clear-media", mediacontrols.Clear, "Cleared Now Playing controls."},
			} {
				cmd := nativeui.Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, Revision: 1, Action: step.action, RequestID: step.action}
				send(cmd)
				cmd.Kind = "complete"
				admitted := send(cmd)
				mustErrIf(t, admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.MediaControls == nil || admitted.Response.Service.MediaControls.Operation != step.op,
					"%s admission failed: %+v", step.action, admitted)
				cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", step.action+"-res", admitted.ServiceID
				cmd.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted}
				observed := send(cmd)
				mustErrIf(t, observed.Error != nil || observed.Response.Announcement != step.want, "%s result = %+v", step.action, observed)
				cmd.Kind = "complete"
				mustErrIf(t, send(cmd).Error != nil, "%s complete failed", step.action)
			}
		})
	}
}
