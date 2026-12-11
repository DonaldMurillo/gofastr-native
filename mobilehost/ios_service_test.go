package mobilehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/framework"
)

const testIOSOrigin = "gofastr://app"

func iosCalendarCompletion() (nativeui.Command, nativeui.Reply) {
	return nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", RequestID: "cal"}, nativeui.Reply{
		Version: nativeui.ProtocolVersion, RequestID: "cal", ServiceID: "ios-admission-1",
		Response: &nativeui.Response{Result: nativeui.Result{
			Service: &nativeui.ServiceRequest{ID: "cal", Calendar: &calendar.Request{Operation: calendar.Status}},
		}},
	}
}

func TestIOSServiceCommandRequiresMatchingCompletion(t *testing.T) {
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
		{"wrong request URL", func(e *exchange) { e.in.URL = testIOSOrigin + "/other" }},
		{"wrong response URL", func(e *exchange) { e.response.URL = testIOSOrigin + "/other" }},
		{"redirected response", func(e *exchange) { e.response.Redirected = true }},
		{"non 200 status", func(e *exchange) { e.response.Status = http.StatusAccepted }},
		{"missing protocol header", func(e *exchange) { e.header.Del("X-GoFastr-Mobile-Protocol") }},
		{"mismatched request ID", func(e *exchange) { e.reply.RequestID = "other" }},
		{"missing service ID", func(e *exchange) { e.reply.ServiceID = "" }},
		{"reply error", func(e *exchange) { e.reply.Error = &nativeui.ActionError{Code: "validation"} }},
		{"invalid service", func(e *exchange) { e.reply.Response.Service.ID = "" }},
		{"iap not bridged", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "iap", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "pro"}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const actionURL = testIOSOrigin + webview.ActionPath
			command, reply := iosCalendarCompletion()
			e := exchange{
				in:       BridgeRequest{Method: http.MethodPost, URL: actionURL},
				header:   http.Header{"X-Gofastr-Mobile-Protocol": {"1"}},
				response: FetchResponse{URL: actionURL, Response: Response{Status: http.StatusOK}},
				reply:    reply,
			}
			if test.change != nil {
				test.change(&e)
			}
			e.response.Body = mustJSON(e.reply)
			got := iosServiceCommand(testIOSOrigin, e.in, e.header, mustJSON(command), &e.response)
			if test.change == nil {
				if got == nil || got.ServiceID != reply.ServiceID || got.Service == nil || got.Service.Calendar == nil || got.Service.Calendar.Operation != calendar.Status {
					t.Fatalf("valid completion did not admit iOS service: %+v", got)
				}
			} else if got != nil {
				t.Fatalf("invalid completion admitted iOS service: %+v", got)
			}
		})
	}
}

func TestIOSServiceAdmissionThroughGoBridge(t *testing.T) {
	for _, test := range []struct {
		name    string
		service nativeui.ServiceRequest
		result  nativeui.ServiceResult
	}{
		{
			name:    "browser",
			service: nativeui.ServiceRequest{ID: "svc", Browser: &browser.Request{URL: "https://example.com", ReaderMode: true}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted},
		},
		{
			name:    "calendar-status",
			service: nativeui.ServiceRequest{ID: "svc", Calendar: &calendar.Request{Operation: calendar.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Calendar: &calendar.Result{Authorization: "full"}},
		},
		{
			name:    "location-status",
			service: nativeui.ServiceRequest{ID: "svc", Location: &location.Request{Operation: location.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true}},
		},
		{
			name:    "network-status",
			service: nativeui.ServiceRequest{ID: "svc", Network: &network.Request{Operation: network.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi"}},
		},
		{
			name:    "deviceinfo-info",
			service: nativeui.ServiceRequest{ID: "svc", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "ios", Locale: "en-US"}}},
		},
		{
			name:    "clipboard-write",
			service: nativeui.ServiceRequest{ID: "svc", Clipboard: &sharing.Clipboard{Text: "hello"}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted},
		},
		{
			name:    "contacts-phone",
			service: nativeui.ServiceRequest{ID: "svc", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCancelled},
		},
		{
			name:    "notification-status",
			service: nativeui.ServiceRequest{ID: "svc", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "note"}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "authorized"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var settled int
			screens, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "iOS service", Text: "Run service.", Actions: []nativeui.Action{{ID: "run", Label: "Run"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"run": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &test.service}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"svc": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
					settled++
					if string(mustJSON(result)) != string(mustJSON(test.result)) {
						t.Errorf("service result = %+v, want %+v", result, test.result)
					}
					return nativeui.Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			renderer, err := webview.New(screens, mobileui.IOS)
			if err != nil {
				t.Fatal(err)
			}
			host := testHostWithOrigin(t, testIOSOrigin, func(app *framework.App) {
				app.Router().Post(webview.ActionPath, renderer.Actions())
			})
			send := func(command nativeui.Command) (nativeui.Reply, *bridgeIOSService) {
				t.Helper()
				command.Version = nativeui.ProtocolVersion
				request := BridgeRequest{
					Method:  http.MethodPost,
					URL:     testIOSOrigin + webview.ActionPath,
					Headers: [][2]string{{"Content-Type", "application/json"}, {"X-GoFastr-Mobile-Protocol", "1"}},
					Body:    base64.StdEncoding.EncodeToString(mustJSON(command)),
				}
				wire := host.Bridge(string(mustJSON(request)))
				var encoded BridgeReply
				if err := json.Unmarshal([]byte(wire), &encoded); err != nil || encoded.Status != http.StatusOK {
					t.Fatalf("bridge %s: %s (%v)", command.Kind, wire, err)
				}
				if encoded.AndroidSnapshot != nil {
					t.Fatalf("iOS origin emitted androidSnapshot: %+v", encoded.AndroidSnapshot)
				}
				data, err := base64.StdEncoding.DecodeString(encoded.Body)
				if err != nil {
					t.Fatal(err)
				}
				var reply nativeui.Reply
				if err := json.Unmarshal(data, &reply); err != nil || reply.Error != nil {
					t.Fatalf("command %s: %s (%v)", command.Kind, data, err)
				}
				return reply, encoded.IOSService
			}

			hello, _ := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
					nativeui.CapabilityEditor:        nativeui.SupportAvailable,
					nativeui.CapabilityBrowser:       nativeui.SupportAvailable,
					nativeui.CapabilityCalendar:      nativeui.SupportAvailable,
					nativeui.CapabilityLocation:      nativeui.SupportAvailable,
					nativeui.CapabilityNetwork:       nativeui.SupportAvailable,
					nativeui.CapabilityDeviceInfo:    nativeui.SupportAvailable,
					nativeui.CapabilityClipboard:     nativeui.SupportAvailable,
					nativeui.CapabilityContacts:      nativeui.SupportAvailable,
					nativeui.CapabilityNotifications: nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{
					nativeui.CapabilityBrowser:       {"open"},
					nativeui.CapabilityCalendar:      {string(calendar.Status)},
					nativeui.CapabilityLocation:      {string(location.Status)},
					nativeui.CapabilityNetwork:       {network.Status},
					nativeui.CapabilityDeviceInfo:    {string(deviceinfo.ReadInfo)},
					nativeui.CapabilityClipboard:     {"write"},
					nativeui.CapabilityContacts:      {"single-phone"},
					nativeui.CapabilityNotifications: {notifications.Status},
				},
			}})
			opened, _ := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			cmd := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Action: "run", RequestID: "run-1"}
			if _, admitted := send(cmd); admitted != nil {
				t.Fatalf("action admitted iOS service before complete: %+v", admitted)
			}
			cmd.Kind = "complete"
			reply, admitted := send(cmd)
			if admitted == nil || admitted.ServiceID != reply.ServiceID || admitted.ServiceID == test.service.ID || admitted.Service == nil {
				t.Fatalf("unexpected iOS admission: reply=%+v admitted=%+v", reply, admitted)
			}
			if string(mustJSON(admitted.Service)) != string(mustJSON(test.service)) {
				t.Fatalf("admitted service mismatch:\ngot:  %s\nwant: %s", mustJSON(admitted.Service), mustJSON(test.service))
			}
			cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", "settle-1", reply.ServiceID
			cmd.ServiceResult = &test.result
			if _, retired := send(cmd); retired == nil || retired.ServiceID != reply.ServiceID || retired.Service != nil || settled != 1 {
				t.Fatalf("unexpected iOS retirement: %+v, settled=%d", retired, settled)
			}
		})
	}
}
