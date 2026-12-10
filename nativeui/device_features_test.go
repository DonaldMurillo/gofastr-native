package nativeui

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/refresh"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/sharein"
	"github.com/DonaldMurillo/gofastr-native/device/widgets"
)

func TestDeviceFeatureOutcomesSettleOnce(t *testing.T) {
	tests := []struct {
		name    string
		request ServiceRequest
		outcome ServiceResult
	}{
		{"network", ServiceRequest{ID: "device", Network: &network.Request{Operation: network.Status}}, ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}}},
		{"battery", ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}, ServiceResult{Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{Battery: &deviceinfo.Battery{State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource}}}},
		{"info", ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}}, ServiceResult{Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "android", Locale: "en-US"}}}},
		{"inbox", ServiceRequest{ID: "device", IncomingShare: &sharein.Request{Operation: sharein.Next}}, ServiceResult{Status: EffectCompleted, IncomingShare: &sharein.Item{Identifier: "0123456789abcdef0123456789abcdef", Text: "Shared text"}}},
		{"secure", ServiceRequest{ID: "device", SecureStorage: &securestore.Request{Operation: securestore.Get, Key: "demo", Protection: securestore.Device}}, ServiceResult{Status: EffectCompleted, SecureStorage: &securestore.Result{Found: true, Value: []byte("secret")}}},
		{"widget", ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}, ServiceResult{Status: EffectCompleted, Widget: &widgets.State{Published: true}}},
		{"apple", ServiceRequest{ID: "device", Authentication: &authentication.Request{Operation: authentication.Apple, Nonce: "nonce"}}, ServiceResult{Status: EffectCompleted, Authentication: &authentication.Result{AuthorizationCode: "code", IdentityToken: "identity-token", User: "subject"}}},
		{"oauth", ServiceRequest{ID: "device", Authentication: &authentication.Request{Operation: authentication.OAuth, AuthorizationURL: "https://example.com/", RedirectURI: "dev.example.app:/oauth", State: "state"}}, ServiceResult{Status: EffectCompleted, Authentication: &authentication.Result{AuthorizationCode: "code", State: "state"}}},
		{"refresh", ServiceRequest{ID: "device", Refresh: &refresh.Request{Operation: refresh.Schedule, IntervalMinutes: 60}}, ServiceResult{Status: EffectCompleted, Refresh: &refresh.State{Scheduled: true}}},
		{"backgroundJob", ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Schedule, Name: "sync", Spec: &jobs.Spec{Kind: jobs.OneShot}}}, ServiceResult{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync", Scheduled: true}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			renderer := "webview"
			if test.request.BackgroundJob != nil {
				renderer = "android"
			}
			runtime, command := serviceFixtureForRenderer(t, &test.request, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				calls.Add(1)
				if err := test.request.accept(result); err != nil {
					t.Error(err)
				}
				return Result{Announcement: "Observed"}, nil
			}, nil, renderer)
			shown := admitService(t, runtime, command)
			command.Kind, command.RequestID, command.ServiceID, command.ServiceResult = "service-result", "observed", shown.ServiceID, &test.outcome
			for i := 0; i < 2; i++ {
				if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("continuation ran %d times", calls.Load())
			}
			command.ServiceResult = &ServiceResult{Status: EffectCancelled}
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error == nil || reply.Error.Code != "conflict" {
				t.Fatal("changed replay accepted")
			}
		})
	}
}

func TestBackgroundJobRequiresAndroid(t *testing.T) {
	definition := &ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: "sync"}}
	for _, renderer := range []string{"uikit", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported renderer invoked the job continuation")
				return Result{}, nil
			}, nil, renderer)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("named job service was admitted: %+v", reply)
			}
		})
	}
}

func TestBackgroundJobOutcomeMatchesNamedRequest(t *testing.T) {
	request := ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Cancel, Name: "sync"}}
	if request.capability() != CapabilityBackgroundJobs || !knownCapability(CapabilityBackgroundJobs) || request.Validate() != nil {
		t.Fatal("invalid named job capability or request")
	}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "upload"}},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync", Scheduled: true}},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync"}, Refresh: &refresh.State{}},
		{Status: EffectDenied, BackgroundJob: &jobs.State{Name: "sync"}},
	} {
		if request.accept(outcome) == nil {
			t.Errorf("accepted invalid outcome %+v", outcome)
		}
	}
	outcome := ServiceResult{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync"}}
	if err := request.accept(outcome); err != nil {
		t.Fatal(err)
	}
	refreshRequest := ServiceRequest{ID: "device", Refresh: &refresh.Request{Operation: refresh.Status}}
	if refreshRequest.accept(outcome) == nil {
		t.Fatal("refresh accepted named job state")
	}
	request.Refresh = refreshRequest.Refresh
	if request.Validate() == nil {
		t.Fatal("accepted a service with two operations")
	}
}

func TestAuthenticationResultIsBoundToItsServiceAndOutcome(t *testing.T) {
	outcome := ServiceResult{Status: EffectCompleted, Authentication: &authentication.Result{AuthorizationCode: "code", State: "state"}}
	widget := ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}
	if widget.accept(outcome) == nil {
		t.Fatal("unrelated authentication result accepted")
	}
	request := ServiceRequest{ID: "device", Authentication: &authentication.Request{Operation: authentication.OAuth, State: "state"}}
	outcome.Status = EffectCancelled
	if request.accept(outcome) == nil {
		t.Fatal("cancellation carried credentials")
	}
	outcome.Authentication = nil
	if err := request.accept(outcome); err != nil {
		t.Fatal(err)
	}
	outcome.Status = EffectCompleted
	if request.accept(outcome) == nil {
		t.Fatal("completed without authorization material")
	}
}

func TestDeviceFeatureResultsCannotCrossServicesOrFailure(t *testing.T) {
	secure := &securestore.Result{Found: true, Value: []byte("secret")}
	request := ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted, Widget: &widgets.State{}, SecureStorage: secure},
		{Status: EffectCompleted, Widget: &widgets.State{}, DeviceInfo: &deviceinfo.Result{}},
		{Status: EffectCancelled, Widget: &widgets.State{}},
		{Status: EffectCompleted},
	} {
		if err := request.accept(outcome); err == nil {
			t.Fatalf("accepted unrelated or missing result: %+v", outcome)
		}
	}
	deviceRequest := ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}
	for _, outcome := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCancelled, DeviceInfo: &deviceinfo.Result{}}, {Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{}}} {
		if deviceRequest.accept(outcome) == nil {
			t.Fatalf("accepted invalid device snapshot: %+v", outcome)
		}
	}
	request = ServiceRequest{ID: "device", SecureStorage: &securestore.Request{Operation: securestore.Delete, Key: "demo", Protection: securestore.Device}}
	if err := request.accept(ServiceResult{Status: EffectCompleted, SecureStorage: secure}); err == nil {
		t.Fatal("delete returned secret bytes")
	}
	request.IncomingShare = &sharein.Request{Operation: sharein.Next}
	if request.Validate() == nil {
		t.Fatal("multiple operations accepted")
	}
	request.IncomingShare = nil
	clone := cloneService(&request)
	clone.SecureStorage.Key = "other"
	if request.SecureStorage.Key != "demo" {
		t.Fatal("cloned request aliases original")
	}
	encoded, _ := json.Marshal(ServiceResult{Status: EffectCompleted, SecureStorage: &securestore.Result{}})
	if string(encoded) != `{"status":"completed","secureStorage":{"found":false}}` {
		t.Fatalf("required missing-secret flag lost: %s", encoded)
	}
}

func TestBackgroundRefreshResultsMatchTheRequest(t *testing.T) {
	request := ServiceRequest{ID: "device", Refresh: &refresh.Request{Operation: refresh.Cancel}}
	if request.capability() != CapabilityBackgroundRefresh || request.Validate() != nil {
		t.Fatal("cancel refresh request rejected")
	}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Refresh: &refresh.State{Scheduled: true}},
		{Status: EffectCompleted, Refresh: &refresh.State{}, Widget: &widgets.State{}},
		{Status: EffectFailed, Refresh: &refresh.State{}},
	} {
		if request.accept(outcome) == nil {
			t.Fatalf("accepted %+v", outcome)
		}
	}
	if err := request.accept(ServiceResult{Status: EffectCompleted, Refresh: &refresh.State{}}); err != nil {
		t.Fatal(err)
	}
	if err := request.accept(ServiceResult{Status: EffectDenied, Permission: "denied"}); err != nil {
		t.Fatal(err)
	}
	widget := ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}
	if widget.accept(ServiceResult{Status: EffectCompleted, Widget: &widgets.State{}, Refresh: &refresh.State{}}) == nil {
		t.Fatal("widget accepted refresh content")
	}
	encoded, _ := json.Marshal(ServiceResult{Status: EffectCompleted, Refresh: &refresh.State{}})
	if string(encoded) != `{"status":"completed","refresh":{"scheduled":false}}` {
		t.Fatalf("required unscheduled flag lost: %s", encoded)
	}
}
