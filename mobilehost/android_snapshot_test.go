package mobilehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/framework"
)

const testSnapshotDocument = "01234567-89ab-cdef-0123-456789abcdef"

func snapshotCompletion() (nativeui.Command, nativeui.Reply) {
	return nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", RequestID: "read"}, nativeui.Reply{
		Version: nativeui.ProtocolVersion, RequestID: "read", ServiceID: "snapshot-admission",
		Response: &nativeui.Response{Result: nativeui.Result{
			Service: &nativeui.ServiceRequest{ID: "snapshot", Network: &network.Request{Operation: network.Status}},
		}},
	}
}

func TestAndroidSnapshotCommandRequiresMatchingCompletion(t *testing.T) {
	type exchange struct {
		in       BridgeRequest
		header   http.Header
		response FetchResponse
		reply    nativeui.Reply
	}
	for _, test := range []struct {
		name   string
		change func(*exchange)
	}{
		{name: "admitted completion"},
		{"non POST", func(e *exchange) { e.in.Method = http.MethodGet }},
		{"navigation", func(e *exchange) { e.in.Navigate = true }},
		{"wrong request URL", func(e *exchange) { e.in.URL = DefaultOrigin + "/other" }},
		{"wrong response URL", func(e *exchange) { e.response.URL = DefaultOrigin + "/other" }},
		{"redirected response", func(e *exchange) { e.response.Redirected = true }},
		{"non 200 status", func(e *exchange) { e.response.Status = http.StatusAccepted }},
		{"missing protocol header", func(e *exchange) { e.header.Del("X-GoFastr-Mobile-Protocol") }},
		{"mismatched request ID", func(e *exchange) { e.reply.RequestID = "other" }},
		{"reply error", func(e *exchange) { e.reply.Error = &nativeui.ActionError{Code: "validation"} }},
		{"invalid service", func(e *exchange) { e.reply.Response.Service.ID = "" }},
		{"refused iap", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "iap", IAP: &iap.Request{Operation: iap.Entitlements}}
		}},
		{"refused ar", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "ar", AR: &ar.Request{Operation: ar.Check}}
		}},
		{"refused speech", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "speech", Speech: &speech.Request{Operation: speech.Recognize}}
		}},
		{"refused bluetooth-le", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{Operation: bluetoothle.Scan, ServiceUUIDs: []string{"180d"}}}
		}},
		{"refused secure-storage", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "secure", SecureStorage: &securestore.Request{Operation: securestore.Get, Key: "token"}}
		}},
		{"clipboard image read", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
		}},
		{"file share", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{
				Text: "notes", Files: []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("hello")}},
			}}
		}},
		{"names only", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{}}
		}},
		{"multiple contacts", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Multiple: true, Fields: []contacts.Field{contacts.Phone}}}
		}},
		{"email contact", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Email}}}
		}},
		{"extra contact field", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone, contacts.Organization}}}
		}},
		{"repeating reminder", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "reminder", Notification: &notifications.Request{Operation: "repeat", Identifier: "note"}}
		}},
		{"external reminder route", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "reminder", Notification: &notifications.Request{
				Operation: notifications.Schedule, Identifier: "note", Title: "Saved note",
				Date: "2050-11-05", Time: "08:15", Route: "//outside.invalid",
			}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const actionURL = DefaultOrigin + webview.ActionPath
			command, reply := snapshotCompletion()
			e := exchange{
				in:       BridgeRequest{Method: http.MethodPost, URL: actionURL, AndroidSnapshotDocument: testSnapshotDocument},
				header:   http.Header{"X-Gofastr-Mobile-Protocol": {"1"}},
				response: FetchResponse{URL: actionURL, Response: Response{Status: http.StatusOK}},
				reply:    reply,
			}
			if test.change != nil {
				test.change(&e)
			}
			e.response.Body = mustJSON(e.reply)
			got := androidSnapshotCommand(e.in, e.header, mustJSON(command), &e.response)
			if test.change == nil {
				want := bridgeSnapshot{Document: testSnapshotDocument, ServiceID: reply.ServiceID, Operation: "network-status"}
				if got == nil || *got != want {
					t.Fatalf("valid completion did not admit the snapshot: %+v", got)
				}
			} else if got != nil {
				t.Fatalf("invalid completion admitted a snapshot: %+v", got)
			}
		})
	}
}

func TestAndroidSnapshotBridgeRequiresDefaultOrigin(t *testing.T) {
	origin, err := url.Parse(DefaultOrigin)
	if err != nil {
		t.Fatal(err)
	}
	// The HTTP request still reaches the handler with an equivalent
	// configured origin. Only the exact default enables native admissions.
	origin.Host = strings.ToUpper(origin.Host)
	command, completion := snapshotCompletion()
	host := testHostWithOrigin(t, origin.String(), func(app *framework.App) {
		app.Router().Post(webview.ActionPath, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(mustJSON(completion))
		}))
	})
	request := BridgeRequest{
		Method: http.MethodPost, URL: DefaultOrigin + webview.ActionPath,
		Headers: [][2]string{{"X-GoFastr-Mobile-Protocol", "1"}},
		Body:    base64.StdEncoding.EncodeToString(mustJSON(command)), AndroidSnapshotDocument: testSnapshotDocument,
	}
	wire := host.Bridge(string(mustJSON(request)))
	var reply BridgeReply
	if err := json.Unmarshal([]byte(wire), &reply); err != nil || reply.Status != http.StatusOK || reply.Error != "" || reply.AndroidSnapshot != nil {
		t.Fatalf("unexpected bridge reply for configured origin: %s (%v)", wire, err)
	}
}

func TestAndroidSnapshotAdmissionThroughGoBridge(t *testing.T) {
	const document = testSnapshotDocument
	phone := nativeui.ServiceRequest{ID: "snapshot", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}}
	selection := &contacts.Selection{Contacts: []contacts.Contact{{
		ID: "opaque", GivenName: "Ada", Phones: []contacts.Labeled{{Label: "Mobile", Value: "5550100"}},
	}}}
	schedule := &notifications.Request{
		Operation: notifications.Schedule, Identifier: "note", Title: "Saved note", Body: "Read before the meeting",
		Date: "2050-11-05", Time: "08:15", Route: "/?reminder=note",
	}
	for _, test := range []struct {
		operation string
		service   nativeui.ServiceRequest
		result    nativeui.ServiceResult
	}{
		{"network-status", nativeui.ServiceRequest{ID: "snapshot", Network: &network.Request{Operation: network.Status}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}}},
		{"device-info", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "android", APILevel: 34, Locale: "en-US"}}}},
		{"battery", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Battery: &deviceinfo.Battery{State: deviceinfo.Charging, PowerSource: deviceinfo.USB}}}},
		{"locale", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}}}},
		{"thermal", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Thermal: &deviceinfo.Thermal{Pressure: deviceinfo.ThermalModerate}}}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Contacts: selection}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectDenied}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "authorized"}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectDenied, Identifier: "note", Permission: "denied"}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"reminder-status", nativeui.ServiceRequest{ID: "snapshot", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "note"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "denied"}},
		{"reminder-cancel", nativeui.ServiceRequest{ID: "snapshot", Notification: &notifications.Request{Operation: notifications.Cancel, Identifier: "note"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note"}},
		{"clipboard-read", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "copied text"}}},
		{"clipboard-read", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"clipboard-write", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "hello"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"clipboard-write", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Text: ""}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"share-text", nativeui.ServiceRequest{ID: "snapshot", Share: &sharing.Request{Title: "Note", Text: "Share body"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"share-text", nativeui.ServiceRequest{ID: "snapshot", Share: &sharing.Request{Text: "Share body"}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"open-url", nativeui.ServiceRequest{ID: "snapshot", OpenURL: &links.Open{URL: "https://example.com/docs"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"open-url", nativeui.ServiceRequest{ID: "snapshot", OpenURL: &links.Open{URL: "https://example.com/docs"}},
			nativeui.ServiceResult{Status: nativeui.EffectUnsupported}},
		{"browser-open", nativeui.ServiceRequest{ID: "snapshot", Browser: &browser.Request{URL: "https://example.com/read", DismissLabel: "done"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"browser-open", nativeui.ServiceRequest{ID: "snapshot", Browser: &browser.Request{URL: "https://example.com/read"}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"app-settings-open", nativeui.ServiceRequest{ID: "snapshot", AppSettings: &settings.Request{Operation: settings.OpenApp}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, AppSettings: &settings.Result{HandedOff: true}}},
		{"app-settings-open", nativeui.ServiceRequest{ID: "snapshot", AppSettings: &settings.Request{Operation: settings.OpenApp}},
			nativeui.ServiceResult{Status: nativeui.EffectUnsupported}},
	} {
		t.Run(test.operation+"/"+string(test.result.Status), func(t *testing.T) {
			var settled int
			screens, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Device service", Text: "Request a device service.", Actions: []nativeui.Action{{ID: "read", Label: "Run service"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &test.service}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"snapshot": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
					settled++
					if string(mustJSON(result)) != string(mustJSON(test.result)) {
						t.Errorf("snapshot = %+v, want %+v", result, test.result)
					}
					return nativeui.Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			renderer, err := webview.New(screens, mobileui.Android)
			if err != nil {
				t.Fatal(err)
			}
			host := testHost(t, func(app *framework.App) { app.Router().Post(webview.ActionPath, renderer.Actions()) })
			proof := document
			send := func(command nativeui.Command) (nativeui.Reply, *bridgeSnapshot) {
				t.Helper()
				command.Version = nativeui.ProtocolVersion
				request := BridgeRequest{
					Method: http.MethodPost,
					URL:    DefaultOrigin + webview.ActionPath,
					Headers: [][2]string{
						{"Content-Type", "application/json"}, {"X-GoFastr-Mobile-Protocol", "1"},
					},
					Body: base64.StdEncoding.EncodeToString(mustJSON(command)), AndroidSnapshotDocument: proof,
				}
				wire := host.Bridge(string(mustJSON(request)))
				var encoded BridgeReply
				if err := json.Unmarshal([]byte(wire), &encoded); err != nil || encoded.Status != http.StatusOK {
					t.Fatalf("bridge %s: %s (%v)", command.Kind, wire, err)
				}
				data, err := base64.StdEncoding.DecodeString(encoded.Body)
				if err != nil {
					t.Fatal(err)
				}
				var reply nativeui.Reply
				if err := json.Unmarshal(data, &reply); err != nil || reply.Error != nil {
					t.Fatalf("command %s: %s (%v)", command.Kind, data, err)
				}
				return reply, encoded.AndroidSnapshot
			}
			hello, _ := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
					nativeui.CapabilityEditor:        nativeui.SupportAvailable,
					nativeui.CapabilityNetwork:       nativeui.SupportAvailable,
					nativeui.CapabilityDeviceInfo:    nativeui.SupportAvailable,
					nativeui.CapabilityContacts:      nativeui.SupportAvailable,
					nativeui.CapabilityNotifications: nativeui.SupportAvailable,
					nativeui.CapabilityClipboard:     nativeui.SupportAvailable,
					nativeui.CapabilitySharing:       nativeui.SupportAvailable,
					nativeui.CapabilityOpenURL:       nativeui.SupportAvailable,
					nativeui.CapabilityBrowser:       nativeui.SupportAvailable,
					nativeui.CapabilityAppSettings:   nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{
					nativeui.CapabilityNetwork:       {network.Status},
					nativeui.CapabilityDeviceInfo:    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), string(deviceinfo.ReadThermal)},
					nativeui.CapabilityContacts:      {"single-phone"},
					nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel},
					nativeui.CapabilityClipboard:     {sharing.ClipboardRead, sharing.ClipboardWrite},
					nativeui.CapabilitySharing:       {sharing.ShareText},
					nativeui.CapabilityOpenURL:       {links.OpenOperation},
					nativeui.CapabilityBrowser:       {"open"},
					nativeui.CapabilityAppSettings:   {settings.OpenApp},
				},
			}})
			if hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Status) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, "battery") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadThermal)) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveThermal) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityContacts, "single-phone") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityContacts, "session") != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.Schedule) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNotifications, "repeat") != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardWrite) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardReadImage) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareText) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityOpenURL, links.OpenOperation) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityBrowser, "open") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityAppSettings, settings.OpenApp) != nativeui.SupportAvailable {
				t.Fatalf("unexpected operation contract: %+v", hello.Contract)
			}
			opened, _ := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Action: "read", RequestID: "read"}
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("action admitted a native read before completion: %+v", snapshot)
			}
			command.Kind = "complete"
			proof = ""
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("unbound document received a native admission: %+v", snapshot)
			}
			proof = document
			admitted, snapshot := send(command)
			if snapshot == nil || snapshot.Document != document || snapshot.ServiceID != admitted.ServiceID || snapshot.ServiceID == test.service.ID || snapshot.Operation != test.operation {
				t.Fatalf("unexpected admission: %+v, %+v", admitted, snapshot)
			}
			if string(mustJSON(snapshot.Notification)) != string(mustJSON(test.service.Notification)) ||
				string(mustJSON(snapshot.Clipboard)) != string(mustJSON(test.service.Clipboard)) ||
				string(mustJSON(snapshot.Share)) != string(mustJSON(test.service.Share)) ||
				string(mustJSON(snapshot.OpenURL)) != string(mustJSON(test.service.OpenURL)) ||
				string(mustJSON(snapshot.Browser)) != string(mustJSON(test.service.Browser)) ||
				string(mustJSON(snapshot.AppSettings)) != string(mustJSON(test.service.AppSettings)) {
				t.Fatalf("native request changed in transit: %+v", snapshot)
			}
			command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", admitted.ServiceID
			command.ServiceResult = &test.result
			if _, retired := send(command); retired == nil || retired.ServiceID != admitted.ServiceID || retired.Operation != "" ||
				retired.Notification != nil || retired.Clipboard != nil || retired.Share != nil ||
				retired.OpenURL != nil || retired.Browser != nil || retired.AppSettings != nil || settled != 1 {
				t.Fatalf("unexpected settlement: %+v, called %d times", retired, settled)
			}
			if _, retired := send(command); retired == nil || settled != 1 {
				t.Fatalf("duplicate result settled again: %+v, called %d times", retired, settled)
			}
			command.Kind = "complete"
			if _, snapshot := send(command); snapshot != nil || settled != 1 {
				t.Fatalf("completion reopened a snapshot: %+v, called %d times", snapshot, settled)
			}
			command.RequestID = "read"
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("completed identity was admitted again: %+v", snapshot)
			}
		})
	}
}
