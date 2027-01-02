// Package featuresnative demonstrates one Go application using device adapters
// on both native platforms. Demo secrets are fixed test data, never credentials.
package featuresnative

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/device/refresh"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/sharein"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
	"github.com/DonaldMurillo/gofastr-native/extension"
	barcodeext "github.com/DonaldMurillo/gofastr-native/extension/barcode"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

var lifecycle sync.RWMutex
var runtime *nativeui.Runtime
var screens *nativeui.App
var appEvents *nativeui.AppEvents
var stateDir string

// background records when the OS last ran the demo's refresh. A real app
// would sync its data here instead.
var background = refresh.NewRunner(func(ctx context.Context) error {
	lifecycle.RLock()
	directory := stateDir
	lifecycle.RUnlock()
	if directory == "" {
		return errors.New("featuresnative: not started")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "last-refresh"), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
})

var backgroundJobs = func() *jobs.Runner {
	runner, err := jobs.NewRunner(map[jobs.Name]func(context.Context) error{
		"sync": func(ctx context.Context) error {
			lifecycle.RLock()
			directory := stateDir
			lifecycle.RUnlock()
			if directory == "" {
				return errors.New("featuresnative: not started")
			}
			if err := jobs.UpdateProgress(ctx, jobs.Progress{Completed: 1, Total: 2, Label: "Syncing"}); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(directory, "last-job-sync"), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600); err != nil {
				return err
			}
			return jobs.UpdateProgress(ctx, jobs.Progress{Completed: 2, Total: 2, Label: "Synced"})
		},
	})
	if err != nil {
		panic(err)
	}
	return runner
}()

// BackgroundRefresh runs one refresh when iOS or Android wakes the app.
func BackgroundRefresh(timeoutMillis int64) error { return background.Run(timeoutMillis) }

// CancelBackgroundRefresh stops a running refresh when the OS ends the task.
func CancelBackgroundRefresh() { background.Cancel() }

// PrepareBackgroundJob prepares a named background job when iOS or Android wakes the app.
func PrepareBackgroundJob(name string, timeoutMillis int64) (*jobs.Run, error) {
	return backgroundJobs.Prepare(jobs.Name(name), timeoutMillis)
}

func lastRefresh() string {
	return lastTimestamp("last-refresh")
}

func lastTimestamp(filename string) string {
	lifecycle.RLock()
	directory := stateDir
	lifecycle.RUnlock()
	stamp, err := os.ReadFile(filepath.Join(directory, filename))
	if directory == "" || err != nil {
		return "never"
	}
	if at, err := time.Parse(time.RFC3339, string(stamp)); err == nil {
		return at.Format("2006-01-02 15:04 MST")
	}
	return "never"
}

func Start(dataDir string) error {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if runtime != nil {
		return errors.New("featuresnative: already started")
	}
	observations := new(deviceObservations)
	app, err := newApp(observations)
	if err != nil {
		return err
	}
	events := new(nativeui.AppEvents)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	drafts, err := behavior.NewFileDraftStore(filepath.Join(dataDir, "drafts"))
	if err != nil {
		return err
	}
	r, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: events, Drafts: drafts})
	if err != nil {
		return err
	}
	observations.lifecycle, _ = events.SubscribeLifecycle()
	observations.network, _ = events.SubscribeNetwork()
	observations.locale, _ = events.SubscribeLocale()
	fileSender.follow(events, dataDir)
	screens, runtime, appEvents, stateDir = app, r, events, dataDir
	return nil
}

func Stop() error {
	lifecycle.Lock()
	defer lifecycle.Unlock()
	if appEvents != nil {
		appEvents.Close()
		// Finish leaving the old room before another Start reuses fileSender.
		fileSender.follower.Wait()
	}
	screens, runtime, appEvents, stateDir = nil, nil, nil, ""
	return nil
}
func Root() string { return "/features" }

func Command(payload string) (string, error) {
	lifecycle.RLock()
	defer lifecycle.RUnlock()
	if runtime == nil {
		return "", errors.New("featuresnative: not started")
	}
	return runtime.CommandJSON(context.Background(), payload)
}
func Render(route, values string) (string, error) {
	lifecycle.RLock()
	defer lifecycle.RUnlock()
	if screens == nil {
		return "", errors.New("featuresnative: not started")
	}
	return screens.RenderJSON(context.Background(), route, values)
}
func Dispatch(route, action, values string) (string, error) {
	lifecycle.RLock()
	defer lifecycle.RUnlock()
	if screens == nil {
		return "", errors.New("featuresnative: not started")
	}
	return screens.DispatchJSON(context.Background(), route, action, values)
}

type deviceObservations struct {
	mu        sync.Mutex
	lifecycle <-chan nativeui.LifecycleState
	network   <-chan network.Result
	locale    <-chan deviceinfo.Locale
	phase     nativeui.LifecycleState
	status    network.Result
	regional  deviceinfo.Locale
}

func (o *deviceObservations) text(ctx context.Context) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	select {
	case o.phase = <-o.lifecycle:
	default:
	}
	select {
	case o.status = <-o.network:
	default:
	}
	text := "Check the active network."
	if o.phase != "" {
		text += fmt.Sprintf("\nApp state when this screen opened was %s.", o.phase)
	}
	contract, _ := nativeui.RendererContract(ctx)
	if contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe) == nativeui.SupportAvailable {
		if o.status.Transport != "" {
			text += "\nLast observed network. " + networkMessage(o.status)
		} else {
			text += "\nWaiting for the first network observation. Reopen this screen to refresh."
		}
	}
	return text
}

func networkMessage(result network.Result) string {
	validation := fmt.Sprint(result.Validated)
	if result.ValidationUnknown {
		validation = "unknown"
	}
	return fmt.Sprintf("Connected: %t; transport: %s; metered: %t; validated: %s.", result.Connected, result.Transport, result.Metered, validation)
}

func (o *deviceObservations) localeText() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	select {
	case snapshot, ok := <-o.locale:
		if ok {
			o.regional = snapshot
		}
	default:
	}
	if o.regional.LanguageTag == "" {
		return "Waiting for language and time zone. Reopen this screen to see the latest update."
	}
	return "Last observed settings\n" + snapshotText(deviceinfo.Result{Locale: &o.regional})
}

func newApp(observations *deviceObservations) (*nativeui.App, error) {
	var inboxMu sync.Mutex
	var next *sharein.Item
	var pushed *push.Message
	var scanMessage string
	service := func(request nativeui.ServiceRequest) nativeui.Handle {
		request.ID = "device"
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &request}, nil
		}
	}
	secure := func(op securestore.Operation, policy securestore.Protection) nativeui.Handle {
		r := securestore.Request{Operation: op, Protection: policy}
		if op == securestore.Put || op == securestore.Get || op == securestore.Delete {
			r.Key = "demo"
		}
		if op == securestore.Put {
			r.Value = []byte("gofastr-demo-secret")
		}
		if policy == securestore.Biometric && op != securestore.Delete {
			r.Reason = "Read or save the demo secret"
		}
		return service(nativeui.ServiceRequest{SecureStorage: &r})
	}
	respond := func(_ context.Context, request nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
		message := "Device result: " + string(result.Status)
		if result.Status == nativeui.EffectCompleted {
			switch {
			case request.Service != nil && request.Service.KeepAwake != nil:
				message = "Keep-awake released."
				if request.Service.KeepAwake.Enabled {
					message = "Keep-awake requested."
				}
			case result.Network != nil && result.Network.LocalAccessGranted:
				message = "Local network access granted."
			case result.Network != nil:
				message = networkMessage(*result.Network)
			case result.DeviceInfo != nil:
				message = snapshotText(*result.DeviceInfo)
			case result.Scan != nil:
				message = fmt.Sprintf("Scanned %s: %s", result.Scan.Symbology, result.Scan.Value)
			case result.Calendar != nil:
				message = calendarMessage(*result.Calendar)
			case result.SecureStorage != nil:
				if result.SecureStorage.Found {
					message = fmt.Sprintf("Read %d secret bytes. The value stays out of the UI.", len(result.SecureStorage.Value))
				} else if result.SecureStorage.Available {
					message = fmt.Sprintf("Secure storage available. Biometrics available: %t.", result.SecureStorage.BiometricAvailable)
				} else {
					message = "Secure operation completed. No secret bytes returned."
				}
			case result.Widget != nil:
				message = fmt.Sprintf("Widget snapshot published: %t.", result.Widget.Published)
			case result.Refresh != nil:
				message = fmt.Sprintf("Background refresh scheduled: %t.", result.Refresh.Scheduled)
			case result.BackgroundJob != nil:
				phase := string(result.BackgroundJob.Phase)
				if phase == "" {
					phase = "unspecified"
				}
				message = fmt.Sprintf("Background job %s: scheduled=%t, phase=%s, attempts=%d.", result.BackgroundJob.Name, result.BackgroundJob.Scheduled, phase, result.BackgroundJob.AttemptCount)
				if result.BackgroundJob.LastErrorCode != "" {
					message += fmt.Sprintf(" Last error: %s.", result.BackgroundJob.LastErrorCode)
				}
			case result.Push != nil:
				inboxMu.Lock()
				pushed = result.Push.Message
				inboxMu.Unlock()
				switch {
				case result.Push.Token != "":
					message = fmt.Sprintf("%s push token %s (%d bytes). Send it to your server; notifications permission: %s.", result.Push.Provider, preview(result.Push.Token[:min(12, len(result.Push.Token))]), len(result.Push.Token), result.Push.Permission)
				case result.Push.Message != nil:
					message = fmt.Sprintf("Push %s: %s %s (%d data keys, route %q).", result.Push.Message.Identifier, result.Push.Message.Title, preview(result.Push.Message.Body), len(result.Push.Message.Data), result.Push.Message.Route)
				case result.Message != "":
					message = result.Message
				default:
					message = fmt.Sprintf("No push token or message. Notifications permission: %s.", result.Push.Permission)
				}
			default:
				item := result.IncomingShare
				inboxMu.Lock()
				next = item
				inboxMu.Unlock()
				if item != nil {
					message = fmt.Sprintf("Share %s: %s %s (%d files). Read again keeps the same item.", item.Identifier, item.Title, preview(item.Text), len(item.Files))
				} else {
					message = "The share inbox is empty or the share was discarded."
				}
			}
		} else if result.Message != "" {
			message += ". " + result.Message
		}
		return nativeui.Result{Announcement: message}, nil
	}
	deviceRoute := func(path, title, text string, actions []nativeui.Action, handlers map[string]nativeui.Handle) nativeui.Route {
		return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: title, Text: text, Actions: actions}, nil
		}, Actions: handlers, Services: map[string]nativeui.ServiceRespond{"device": respond}}
	}
	withService := func(route nativeui.Route, id string, respond nativeui.ServiceRespond) nativeui.Route {
		route.Services[id] = respond
		return route
	}
	signIn := func(operation authentication.Operation) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			state := demoToken()
			request := authentication.Request{Operation: operation, Nonce: state}
			if operation == authentication.OAuth {
				redirect := "dev.gofastr.features:/oauth"
				if goruntime.GOOS == "android" {
					redirect = "dev.gofastr.features.oauth://signin/callback"
				}
				challenge := sha256.Sum256([]byte(demoToken()))
				query := url.Values{"response_type": {"code"}, "client_id": {"demo"}, "redirect_uri": {redirect},
					"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
					"code_challenge_method": {"S256"}}
				request = authentication.Request{Operation: operation, State: state, RedirectURI: redirect,
					AuthorizationURL: "https://example.com/?" + query.Encode(), PreferEphemeralSession: goruntime.GOOS != "android"}
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "sign-in", Authentication: &request}}, nil
		}
	}
	scanRespond := func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
		message := "Device result: " + string(result.Status)
		if result.Scan != nil {
			message = fmt.Sprintf("Scanned %s: %s", result.Scan.Symbology, result.Scan.Value)
		}
		inboxMu.Lock()
		scanMessage = message
		inboxMu.Unlock()
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/features/scanned"}}, nil
	}
	linkPlatform, linkLabel, linkURL := "Android", "Open Android App Links guide", "https://developer.android.com/training/app-links"
	if goruntime.GOOS == "ios" {
		linkPlatform, linkLabel, linkURL = "iOS", "Open Universal Links guide", "https://developer.apple.com/documentation/xcode/supporting-universal-links-in-your-app"
	}
	networkRoute := nativeui.Route{
		Path: "/features/network",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Network status", Text: observations.text(ctx)}
			contract, _ := nativeui.RendererContract(ctx)
			if contract.OperationSupport(nativeui.CapabilityNetwork, network.RequestLocalAccess) == nativeui.SupportAvailable {
				screen.Actions = append(screen.Actions, nativeui.Action{ID: "local-access", Label: "Request local network access", Primary: true})
			}
			if len(screen.Actions) == 0 || contract.OperationSupport(nativeui.CapabilityNetwork, network.Status) == nativeui.SupportAvailable {
				screen.Actions = append(screen.Actions, nativeui.Action{ID: "status", Label: "Check network status", Primary: len(screen.Actions) == 0})
			}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{"status": service(nativeui.ServiceRequest{Network: &network.Request{Operation: network.Status}}),
			"local-access": service(nativeui.ServiceRequest{Network: &network.Request{Operation: network.RequestLocalAccess}})},
		Services: map[string]nativeui.ServiceRespond{"device": respond},
	}
	localeRoute := nativeui.Route{
		Path: "/features/locale",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			screen := nativeui.Screen{Title: "Language and time zone"}
			if contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveLocale) == nativeui.SupportAvailable {
				screen.Text = observations.localeText()
			}
			if contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) == nativeui.SupportAvailable {
				screen.Actions = []nativeui.Action{{ID: "read", Label: "Read current settings", Primary: true}}
			}
			return screen, nil
		},
		Actions: map[string]nativeui.Handle{"read": service(nativeui.ServiceRequest{
			DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale},
		})},
		Services: map[string]nativeui.ServiceRespond{"device": respond},
	}
	device := deviceRoute("/features/device", "Device and battery", "Read a device or battery snapshot without granting a permission.", []nativeui.Action{
		{ID: "info", Label: "Device info", Primary: true}, {ID: "battery", Label: "Battery"},
	}, map[string]nativeui.Handle{
		"info":        service(nativeui.ServiceRequest{DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}}),
		"battery":     service(nativeui.ServiceRequest{DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}),
		"keep-awake":  service(nativeui.ServiceRequest{KeepAwake: &keepawake.Request{Enabled: true}}),
		"allow-sleep": service(nativeui.ServiceRequest{KeepAwake: &keepawake.Request{Enabled: false}}),
	})
	deviceScreen := device.Screen
	device.Screen = func(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
		screen, err := deviceScreen(ctx, request)
		if contract, ok := nativeui.RendererContract(ctx); ok && contract.OperationSupport(nativeui.CapabilityKeepAwake, keepawake.Set) == nativeui.SupportAvailable {
			screen.Text += " Keep the display awake until you leave this screen or switch apps."
			screen.Actions = append(screen.Actions,
				nativeui.Action{ID: "keep-awake", Label: "Keep screen awake"},
				nativeui.Action{ID: "allow-sleep", Label: "Allow screen sleep"})
		}
		return screen, err
	}
	routes := []nativeui.Route{{Path: Root(), Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		rows := []nativeui.Row{
			{ID: "device", Title: "Device and battery", Destination: "/features/device"},
			{ID: "inbox", Title: "Shared inbox", Destination: "/features/inbox"},
			{ID: "network", Title: "Network status", Destination: "/features/network"},
			{ID: "secure", Title: "Secure storage", Destination: "/features/secure"},
			{ID: "calendar", Title: "Calendar events", Destination: "/features/calendar"},
			{ID: "widgets", Title: "Home-screen widget", Destination: "/features/widgets"},
			{ID: "surfaces", Title: "System surfaces", Destination: surfacesPath},
			{ID: "location", Title: "Location", Destination: "/features/location"},
			{ID: "sign-in", Title: "Native sign-in", Destination: "/features/sign-in"},
			{ID: "refresh", Title: "Background refresh", Destination: "/features/refresh"},
			{ID: "jobs", Title: "Background jobs", Destination: "/features/jobs"},
			{ID: "push", Title: "Push notifications", Destination: "/features/push"},
			{ID: "send-file", Title: "Send a file to a device", Destination: sendFilePath},
		}
		if goruntime.GOOS == "android" || goruntime.GOOS == "ios" {
			rows = append(rows, nativeui.Row{ID: "links", Title: "Web links", Destination: "/features/links"})
		}
		if len(statusBarActions(ctx)) > 0 {
			rows = append(rows, nativeui.Row{ID: "status-bar", Title: "Status-bar icons", Destination: statusBarPath})
		}
		if len(mediaControlsActions(ctx)) > 0 {
			rows = append(rows, nativeui.Row{ID: "media-controls", Title: "Media controls", Destination: mediaControlsPath})
		}
		actions := []nativeui.Action{{ID: "scan", Label: "Scan code", Primary: true}}
		if contract, ok := nativeui.RendererContract(ctx); ok {
			if _, ok := contract.Capabilities[nativeui.CapabilitySystemHandoff]; ok {
				rows = append(rows, nativeui.Row{ID: "handoff", Title: "Composers and dialer", Destination: "/features/handoff"})
			}
			if len(orientationActions(contract)) > 0 {
				rows = append(rows, nativeui.Row{ID: "orientation", Title: "App orientation", Destination: "/features/orientation"})
			}
			if contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) == nativeui.SupportAvailable {
				rows = append(rows, nativeui.Row{ID: "locale", Title: "Language and time zone", Destination: localeRoute.Path})
			}
			actions = nil
			for _, action := range []struct{ mode, id, label string }{
				{scanner.ModeLive, "scan-live", "Scan code"},
				{scanner.ModeImage, "scan-image", "Scan selected image"},
				{scanner.ModePhoto, "scan-photo", "Scan a photo"},
			} {
				if contract.OperationSupport(nativeui.CapabilityScanner, action.mode) == nativeui.SupportAvailable {
					actions = append(actions, nativeui.Action{ID: action.id, Label: action.label, Primary: len(actions) == 0})
				}
			}
			if len(actions) == 0 && contract.Capabilities[nativeui.CapabilityScanner] == nativeui.SupportAvailable && len(contract.Operations[nativeui.CapabilityScanner]) == 0 {
				actions = []nativeui.Action{{ID: "scan", Label: "Scan code", Primary: true}}
			}
		}
		return nativeui.Screen{Title: "Device features", Prompt: "The same Go screens run on Android and iOS.", Actions: actions, List: &nativeui.List{Rows: rows}}, nil
	}, Actions: map[string]nativeui.Handle{
		"scan":       service(nativeui.ServiceRequest{Scan: &scanner.Request{Title: "Scan code"}}),
		"scan-live":  service(nativeui.ServiceRequest{Scan: &scanner.Request{Title: "Scan code", Mode: scanner.ModeLive}}),
		"scan-image": service(nativeui.ServiceRequest{Scan: &scanner.Request{Title: "Scan selected image", Mode: scanner.ModeImage}}),
		"scan-photo": service(nativeui.ServiceRequest{Scan: &scanner.Request{Title: "Scan a photo", Mode: scanner.ModePhoto}}),
	}, Services: map[string]nativeui.ServiceRespond{"device": scanRespond}},
		nativeui.Route{Path: "/features/scanned", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			inboxMu.Lock()
			defer inboxMu.Unlock()
			return nativeui.Screen{Title: "Scan result", Text: scanMessage}, nil
		}},
		networkRoute,
		handoffRoute(),
		surfacesRoute(),
		sendFileRoute(),
		localeRoute,
		device,
		deviceRoute("/features/inbox", "Shared inbox", "Share text or files from another app, then choose Read next. Read does not consume it. Discard removes only the reviewed share.", []nativeui.Action{
			{ID: "read", Label: "Read next", Primary: true}, {ID: "discard", Label: "Discard reviewed share"},
		}, map[string]nativeui.Handle{
			"read": service(nativeui.ServiceRequest{IncomingShare: &sharein.Request{Operation: sharein.Next}}),
			"discard": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				inboxMu.Lock()
				defer inboxMu.Unlock()
				if next == nil {
					return nativeui.Result{Announcement: "Read a share before discarding it."}, nil
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", IncomingShare: &sharein.Request{Operation: sharein.Acknowledge, Identifier: next.Identifier}}}, nil
			},
		}),
		deviceRoute("/features/secure", "Secure storage", "These actions use a fixed demo secret. Authentication confirms your presence; it does not encrypt this app's database.", []nativeui.Action{
			{ID: "status", Label: "Check availability", Primary: true}, {ID: "put", Label: "Store demo secret"}, {ID: "get", Label: "Read demo secret"}, {ID: "delete", Label: "Delete demo secret"},
			{ID: "biometric-put", Label: "Store with biometrics"}, {ID: "biometric-get", Label: "Read with biometrics"}, {ID: "biometric-delete", Label: "Delete biometric secret"}, {ID: "authenticate", Label: "Authenticate"},
		}, map[string]nativeui.Handle{
			"status": secure(securestore.Status, ""), "put": secure(securestore.Put, securestore.Device), "get": secure(securestore.Get, securestore.Device), "delete": secure(securestore.Delete, securestore.Device),
			"biometric-put": secure(securestore.Put, securestore.Biometric), "biometric-get": secure(securestore.Get, securestore.Biometric), "biometric-delete": secure(securestore.Delete, securestore.Biometric), "authenticate": secure(securestore.Authenticate, securestore.Biometric),
		}),
		nativeui.Route{Path: "/features/sign-in", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Native sign-in", Text: "This demo tests presentation only. It has no OAuth provider and never signs you in.",
				Actions: []nativeui.Action{{ID: "apple", Label: "Sign in with Apple", Primary: true}, {ID: "oauth", Label: "Open OAuth login"}}}, nil
		}, Actions: map[string]nativeui.Handle{"apple": signIn(authentication.Apple), "oauth": signIn(authentication.OAuth)},
			Services: map[string]nativeui.ServiceRespond{"sign-in": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Sign-in result: " + string(outcome.Status) + ". No app account was created."}, nil
			}}},
		withService(deviceRoute("/features/calendar", "Calendar events", "Add a sample event to your default calendar, then read the next seven days. Open calendar editor to review the sample event before saving. The iOS build needs --calendar.", []nativeui.Action{
			{ID: "calendar-add", Label: "Add sample event", Primary: true},
			{ID: "calendar-status", Label: "Calendar status"},
			{ID: "calendar-read", Label: "Read next 7 days"},
			{ID: "calendar-edit", Label: "Open calendar editor"},
		}, map[string]nativeui.Handle{
			"calendar-edit": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				start := time.Now().Truncate(time.Hour).Add(time.Hour)
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "calendar-editor", Calendar: &calendar.Request{Operation: calendar.Edit, Event: &calendar.Event{Title: "GoFastr sample event", Start: start, End: start.Add(time.Hour)}}}}, nil
			},
			"calendar-status": service(nativeui.ServiceRequest{Calendar: &calendar.Request{Operation: calendar.Status}}),
			"calendar-add": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				start := time.Now().AddDate(0, 0, 1).Truncate(time.Minute)
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", Calendar: &calendar.Request{Operation: calendar.Add, Event: &calendar.Event{Title: "GoFastr sample event", Start: start, End: start.Add(time.Hour)}}}}, nil
			},
			"calendar-read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				now := time.Now()
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", Calendar: &calendar.Request{Operation: calendar.Read, From: now, To: now.AddDate(0, 0, 7), Limit: calendar.MaxLimit}}}, nil
			},
		}), "calendar-editor", calendarEditorRespond),
		deviceRoute("/features/widgets", "Home-screen widget", "Publish a public summary, then add this app's widget from your home screen. Publishing does not pin it or confirm OS display.", []nativeui.Action{
			{ID: "publish", Label: "Publish summary", Primary: true}, {ID: "status", Label: "Check snapshot"}, {ID: "clear", Label: "Clear summary"},
		}, map[string]nativeui.Handle{
			"publish": service(nativeui.ServiceRequest{Widget: &widgets.Request{Operation: widgets.Publish, Snapshot: &widgets.Snapshot{Title: "GoFastr device features", Text: "Published from shared Go code", Route: "/features/widgets", Items: []widgets.Item{{ID: "shared", Title: "Android and iOS", Subtitle: "One Go snapshot"}}}}}),
			"status":  service(nativeui.ServiceRequest{Widget: &widgets.Request{Operation: widgets.Status}}),
			"clear":   service(nativeui.ServiceRequest{Widget: &widgets.Request{Operation: widgets.Clear}}),
		}),
		deviceRoute("/features/push", "Push notifications", "Register to get this device's push token for your server. On Android received messages wait here until you acknowledge them; iOS opens a tapped notification's route directly and has no inbox.", []nativeui.Action{
			{ID: "register", Label: "Register for push", Primary: true}, {ID: "status", Label: "Check registration"}, {ID: "next", Label: "Read next message"}, {ID: "acknowledge", Label: "Acknowledge message"}, {ID: "unregister", Label: "Unregister"},
		}, map[string]nativeui.Handle{
			"register":   service(nativeui.ServiceRequest{Push: &push.Request{Operation: push.Register}}),
			"status":     service(nativeui.ServiceRequest{Push: &push.Request{Operation: push.Status}}),
			"next":       service(nativeui.ServiceRequest{Push: &push.Request{Operation: push.Next}}),
			"unregister": service(nativeui.ServiceRequest{Push: &push.Request{Operation: push.Unregister}}),
			"acknowledge": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				inboxMu.Lock()
				defer inboxMu.Unlock()
				if pushed == nil {
					return nativeui.Result{Announcement: "Read a push message before acknowledging it."}, nil
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", Push: &push.Request{Operation: push.Acknowledge, Identifier: pushed.Identifier}}}, nil
			},
		}),
		nativeui.Route{Path: "/features/refresh", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Background refresh", LargeTitle: true, Text: "Schedule hourly background work, then leave the app. The OS decides when it runs, and may skip it. Last background refresh: " + lastRefresh() + ".", Actions: []nativeui.Action{
				{ID: "schedule", Label: "Schedule", Primary: true}, {ID: "status", Label: "Check schedule"}, {ID: "cancel", Label: "Cancel refresh"},
			}}, nil
		}, Actions: map[string]nativeui.Handle{
			"schedule": service(nativeui.ServiceRequest{Refresh: &refresh.Request{Operation: refresh.Schedule, IntervalMinutes: 60}}),
			"status":   service(nativeui.ServiceRequest{Refresh: &refresh.Request{Operation: refresh.Status}}),
			"cancel":   service(nativeui.ServiceRequest{Refresh: &refresh.Request{Operation: refresh.Cancel}}),
		}, Services: map[string]nativeui.ServiceRespond{"device": respond}},
		nativeui.Route{Path: "/features/jobs", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Background jobs", LargeTitle: true, Text: "Schedule the named one-shot sync job with network connectivity. On iOS, BackgroundTasks runs one-shot jobs only (periodic intervals and unmetered-only constraints report unsupported). Last sync job run: " + lastTimestamp("last-job-sync") + ".", Actions: []nativeui.Action{
				{ID: "schedule", Label: "Schedule sync", Primary: true}, {ID: "status", Label: "Job status"}, {ID: "cancel", Label: "Cancel sync"},
			}}, nil
		}, Actions: map[string]nativeui.Handle{
			"schedule": service(nativeui.ServiceRequest{BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.OneShot, DelayMinutes: 15, Network: jobs.NetworkConnected}}}),
			"status":   service(nativeui.ServiceRequest{BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: "sync"}}),
			"cancel":   service(nativeui.ServiceRequest{BackgroundJob: &jobs.Request{Operation: jobs.Cancel, Name: "sync"}}),
		}, Services: map[string]nativeui.ServiceRespond{"device": respond}},
		nativeui.Route{
			Path: "/features/links",
			Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:    "Web links",
					Text:     "Open a web URL with " + linkPlatform + ". Link source: " + preview(request.Values["source"]),
					Actions:  []nativeui.Action{{ID: "open-web", Label: linkLabel, Primary: true}},
					Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityOpenURL}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"open-web": service(nativeui.ServiceRequest{OpenURL: &links.Open{URL: linkURL}}),
			},
			Services: map[string]nativeui.ServiceRespond{"device": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: result.Message}, nil
			}},
		},
		statusBarRoute(),
		mediaControlsRoute(),
	}
	routes = append(routes, newOrientationRoute())
	return nativeui.NewWithExtensions(Root(), []extension.Definition{barcodeext.Definition()}, append(routes, newLocationRoutes()...)...)
}

func demoToken() string {
	var input [32]byte
	rand.Read(input[:])
	return base64.RawURLEncoding.EncodeToString(input[:])
}

func preview(value string) string {
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160]) + "..."
	}
	return value
}

func snapshotText(result deviceinfo.Result) string {
	if info := result.Info; info != nil {
		version := info.AppVersion
		if version == "" {
			version = "unknown"
		}
		os := info.Platform + " " + info.OSVersion
		if info.APILevel > 0 {
			os += fmt.Sprintf(" (API %d)", info.APILevel)
		}
		return fmt.Sprintf("Device: %s %s; %s; locale %s; app %s.", info.Manufacturer, info.Model, os, info.Locale, version)
	}
	if battery := result.Battery; battery != nil {
		level := "unknown"
		if battery.LevelKnown {
			level = fmt.Sprintf("%d%%", battery.Level)
		}
		save := "off"
		if battery.PowerSave {
			save = "on"
		}
		return fmt.Sprintf("Battery: %s %s (%s), power save %s.", level, battery.State, battery.PowerSource, save)
	}
	if locale := result.Locale; locale != nil {
		language, zone := locale.LanguageTag, locale.TimeZone
		if language == "und" {
			language = "unknown"
		}
		if zone == "" {
			zone = "unknown"
		}
		return fmt.Sprintf("Language %s. Time zone %s.", language, zone)
	}
	return "Device snapshot unavailable."
}

func calendarEditorRespond(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
	if result.Status == nativeui.EffectCompleted {
		if result.Calendar != nil {
			switch result.Calendar.EditorOutcome {
			case calendar.EditorSaved:
				return nativeui.Result{Announcement: "Calendar event saved."}, nil
			case calendar.EditorDeleted:
				return nativeui.Result{Announcement: "Calendar event deleted."}, nil
			}
		}
		return nativeui.Result{Announcement: "Calendar editor closed. Saving is not confirmed."}, nil
	}
	return nativeui.Result{Announcement: "Calendar editor: " + string(result.Status)}, nil
}

func calendarMessage(result calendar.Result) string {
	if result.Authorization != "" {
		return "Calendar authorization: " + result.Authorization
	}
	if result.Identifier != "" {
		return "Sample event added."
	}
	if len(result.Events) == 0 {
		return "No calendar events in the next 7 days."
	}
	lines := make([]string, 0, len(result.Events))
	for _, event := range result.Events {
		lines = append(lines, event.Title+" — "+event.Start.Format(time.RFC3339))
	}
	return strings.Join(lines, "\n")
}
