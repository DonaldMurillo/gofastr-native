package mobilehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/framework"
)

func TestAndroidSnapshotAdmissionThroughGoBridge(t *testing.T) {
	const document = "01234567-89ab-cdef-0123-456789abcdef"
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
	} {
		t.Run(test.operation, func(t *testing.T) {
			var settled int
			screens, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Snapshot", Text: "Request a snapshot.", Actions: []nativeui.Action{{ID: "read", Label: "Read"}}}, nil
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
					nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
					nativeui.CapabilityNetwork: nativeui.SupportAvailable, nativeui.CapabilityDeviceInfo: nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{
					nativeui.CapabilityNetwork: {network.Status}, nativeui.CapabilityDeviceInfo: {"info", "battery"},
				},
			}})
			if hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Status) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, "battery") != nativeui.SupportAvailable {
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
			command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", admitted.ServiceID
			command.ServiceResult = &test.result
			if _, retired := send(command); retired == nil || retired.ServiceID != admitted.ServiceID || retired.Operation != "" || settled != 1 {
				t.Fatalf("unexpected settlement: %+v, called %d times", retired, settled)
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
