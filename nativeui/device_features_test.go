package nativeui

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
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
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			renderer := "webview"
			if tc.request.BackgroundJob != nil {
				renderer = "android"
			}
			rt, cmd := serviceFixtureForRenderer(t, &tc.request, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				calls.Add(1)
				if err := tc.request.accept(result); err != nil {
					t.Error(err)
				}
				return Result{Announcement: "Observed"}, nil
			}, nil, renderer)
			shown := admitService(t, rt, cmd)
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = "service-result", "observed", shown.ServiceID, &tc.outcome
			for range 2 {
				if reply := serviceCommand(t, context.Background(), rt, cmd); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("continuation ran %d times", calls.Load())
			}
			cmd.ServiceResult = &ServiceResult{Status: EffectCancelled}
			assertAudioErrCode(t, serviceCommand(t, context.Background(), rt, cmd), "conflict", "changed replay")
		})
	}
}

func TestBackgroundJobRequiresNativeMobile(t *testing.T) {
	def := &ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: "sync"}}
	for _, renderer := range []string{"webview", "appkit"} {
		t.Run(renderer, func(t *testing.T) {
			rt, cmd := serviceFixtureForRenderer(t, def, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("unsupported renderer invoked the job continuation")
				return Result{}, nil
			}, nil, renderer)
			if r := runStartService(t, rt, cmd); r.Error == nil || r.Error.Code != "unsupported" || r.ServiceID != "" {
				t.Fatalf("named job service was admitted: %+v", r)
			}
		})
	}
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			var observed *jobs.State
			rt, cmd := serviceFixtureForRenderer(t, def, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				observed = result.BackgroundJob
				return Result{}, nil
			}, nil, renderer)
			shown := admitService(t, rt, cmd)
			want := jobs.State{Name: "sync", Scheduled: false, Phase: jobs.PhaseIdle}
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = "service-result", "status-"+renderer, shown.ServiceID, &ServiceResult{Status: EffectCompleted, BackgroundJob: &want}
			if reply := serviceCommand(t, context.Background(), rt, cmd); reply.Error != nil || !reflect.DeepEqual(observed, &want) {
				t.Fatalf("%s status round-trip failed: reply=%+v observed=%+v", renderer, reply, observed)
			}
		})
	}
}

func TestBackgroundJobOutcomeMatchesNamedRequest(t *testing.T) {
	req := ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Cancel, Name: "sync"}}
	if req.capability() != CapabilityBackgroundJobs || !knownCapability(CapabilityBackgroundJobs) || req.Validate() != nil {
		t.Fatal("invalid named job capability or request")
	}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "upload"}},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync", Scheduled: true}},
		{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync"}, Refresh: &refresh.State{}},
		{Status: EffectDenied, BackgroundJob: &jobs.State{Name: "sync"}},
	} {
		if req.accept(outcome) == nil {
			t.Errorf("accepted invalid outcome %+v", outcome)
		}
	}
	outcome := ServiceResult{Status: EffectCompleted, BackgroundJob: &jobs.State{Name: "sync"}}
	if err := req.accept(outcome); err != nil {
		t.Fatal(err)
	}
	refreshReq := ServiceRequest{ID: "device", Refresh: &refresh.Request{Operation: refresh.Status}}
	if refreshReq.accept(outcome) == nil {
		t.Fatal("refresh accepted named job state")
	}
	req.Refresh = refreshReq.Refresh
	if req.Validate() == nil {
		t.Fatal("accepted a service with two operations")
	}
}

func TestBackgroundJobRestoredStatusStaysWithRequestedName(t *testing.T) {
	states := []jobs.State{
		{Name: "sync", Scheduled: true, Persisted: true, Phase: jobs.PhaseScheduled, AttemptCount: 2, LastRunAtMillis: 1700000001234, Progress: &jobs.Progress{Completed: 2, Total: 5, Label: "Syncing"}},
		{Name: "upload", Phase: jobs.PhaseCancelled, AttemptCount: 1, LastRunAtMillis: 1700000002345},
	}
	for i, want := range states {
		t.Run(string(want.Name), func(t *testing.T) {
			var observed []*jobs.State
			rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: want.Name}}, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
				observed = append(observed, result.BackgroundJob)
				return Result{}, nil
			}, nil, "android")
			shown := admitService(t, rt, cmd)
			cmd.Kind, cmd.ServiceID, cmd.RequestID = "service-result", shown.ServiceID, "restored"
			cmd.ServiceResult = &ServiceResult{Status: EffectCompleted, BackgroundJob: &states[1-i]}
			assertAudioErrCode(t, serviceCommand(t, t.Context(), rt, cmd), "validation", "sibling result")
			if len(observed) != 0 {
				t.Fatalf("unexpected continuation: %+v", observed)
			}
			cmd.ServiceResult.BackgroundJob = &want
			for range 2 {
				if reply := serviceCommand(t, t.Context(), rt, cmd); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			if len(observed) != 1 || !reflect.DeepEqual(observed[0], &want) {
				t.Fatalf("expected one matching restored status, got %+v", observed)
			}
		})
	}
}

func TestBackgroundJobPersistedStatusAndProgressRoundTrip(t *testing.T) {
	statusReq := &ServiceRequest{ID: "device", BackgroundJob: &jobs.Request{Operation: jobs.Status, Name: "sync"}}
	want := jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: 4, Total: 10, Label: "Syncing batch 2"}, LastRunAtMillis: 1700000001234, AttemptCount: 3, Persisted: true}
	var observed *jobs.State
	rt, cmd := serviceFixtureForRenderer(t, statusReq, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
		observed = result.BackgroundJob
		return Result{Announcement: "Status loaded"}, nil
	}, nil, "android")
	shown := admitService(t, rt, cmd)
	cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = "service-result", "status-ok", shown.ServiceID, &ServiceResult{Status: EffectCompleted, BackgroundJob: &want}
	if reply := serviceCommand(t, context.Background(), rt, cmd); reply.Error != nil || !reflect.DeepEqual(observed, &want) {
		t.Fatalf("status round-trip: reply=%+v observed=%+v", reply, observed)
	}
	for _, tc := range []struct {
		name   string
		state  jobs.State
		direct bool
	}{
		{"completedExceedsTotal", jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: 11, Total: 10}}, false},
		{"negativeCompleted", jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: -1, Total: 10}}, false},
		{"oversizedLabel", jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: 1, Total: 2, Label: strings.Repeat("x", jobs.MaxProgressLabelBytes+1)}}, false},
		{"controlCharLabel", jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: 1, Total: 2, Label: "bad\nlabel"}}, false},
		{"unsafeErrorPath", jobs.State{Name: "sync", Phase: jobs.PhaseFailed, LastErrorCode: "/data/user/0/app/crash.log"}, false},
		{"unsafeErrorTrace", jobs.State{Name: "sync", Phase: jobs.PhaseFailed, LastErrorCode: "java.lang.RuntimeException"}, false},
		{"oversizedErrorCode", jobs.State{Name: "sync", Phase: jobs.PhaseFailed, LastErrorCode: strings.Repeat("a", jobs.MaxErrorCodeBytes+1)}, false},
		{"negativeTimestamp", jobs.State{Name: "sync", Phase: jobs.PhaseFailed, LastRunAtMillis: -5}, false},
		{"negativeAttempts", jobs.State{Name: "sync", Phase: jobs.PhaseFailed, AttemptCount: -1}, false},
		{"scheduledPhaseMismatch", jobs.State{Name: "sync", Phase: jobs.PhaseScheduled}, false},
		{"directHandleInvalidUTF8Label", jobs.State{Name: "sync", Scheduled: true, Phase: jobs.PhaseRunning, Progress: &jobs.Progress{Completed: 1, Total: 2, Label: "bad\xfflabel"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			rt, cmd := serviceFixtureForRenderer(t, statusReq, func(context.Context, Request, ServiceResult) (Result, error) { called = true; return Result{}, nil }, nil, "android")
			admitted := admitService(t, rt, cmd)
			s := tc.state
			cmd.Version, cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = ProtocolVersion, "service-result", "tampered-"+tc.name, admitted.ServiceID, &ServiceResult{Status: EffectCompleted, BackgroundJob: &s}
			var reply Reply
			if tc.direct {
				reply = rt.Handle(context.Background(), cmd)
			} else {
				reply = serviceCommand(t, context.Background(), rt, cmd)
			}
			assertAudioErrCode(t, reply, "validation", tc.name)
			if called {
				t.Fatalf("continuation ran for tampered state %s", tc.name)
			}
		})
	}
}

func TestAuthenticationResultIsBoundToItsServiceAndOutcome(t *testing.T) {
	outcome := ServiceResult{Status: EffectCompleted, Authentication: &authentication.Result{AuthorizationCode: "code", State: "state"}}
	if (ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}).accept(outcome) == nil {
		t.Fatal("unrelated authentication result accepted")
	}
	req := ServiceRequest{ID: "device", Authentication: &authentication.Request{Operation: authentication.OAuth, State: "state"}}
	outcome.Status = EffectCancelled
	if req.accept(outcome) == nil {
		t.Fatal("cancellation carried credentials")
	}
	outcome.Authentication = nil
	if err := req.accept(outcome); err != nil {
		t.Fatal(err)
	}
	outcome.Status = EffectCompleted
	if req.accept(outcome) == nil {
		t.Fatal("completed without authorization material")
	}
}

func TestDeviceFeatureResultsCannotCrossServicesOrFailure(t *testing.T) {
	secure := &securestore.Result{Found: true, Value: []byte("secret")}
	req := ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}
	for _, o := range []ServiceResult{{Status: EffectCompleted, Widget: &widgets.State{}, SecureStorage: secure}, {Status: EffectCompleted, Widget: &widgets.State{}, DeviceInfo: &deviceinfo.Result{}}, {Status: EffectCancelled, Widget: &widgets.State{}}, {Status: EffectCompleted}} {
		if req.accept(o) == nil {
			t.Fatalf("accepted unrelated or missing result: %+v", o)
		}
	}
	devReq := ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}
	for _, o := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCancelled, DeviceInfo: &deviceinfo.Result{}}, {Status: EffectCompleted, DeviceInfo: &deviceinfo.Result{}}} {
		if devReq.accept(o) == nil {
			t.Fatalf("accepted invalid device snapshot: %+v", o)
		}
	}
	req = ServiceRequest{ID: "device", SecureStorage: &securestore.Request{Operation: securestore.Delete, Key: "demo", Protection: securestore.Device}}
	if req.accept(ServiceResult{Status: EffectCompleted, SecureStorage: secure}) == nil {
		t.Fatal("delete returned secret bytes")
	}
	req.IncomingShare = &sharein.Request{Operation: sharein.Next}
	if req.Validate() == nil {
		t.Fatal("multiple operations accepted")
	}
	req.IncomingShare = nil
	clone := cloneService(&req)
	clone.SecureStorage.Key = "other"
	if req.SecureStorage.Key != "demo" {
		t.Fatal("cloned request aliases original")
	}
	if encoded, _ := json.Marshal(ServiceResult{Status: EffectCompleted, SecureStorage: &securestore.Result{}}); string(encoded) != `{"status":"completed","secureStorage":{"found":false}}` {
		t.Fatalf("required missing-secret flag lost: %s", encoded)
	}
}

func TestBackgroundRefreshResultsMatchTheRequest(t *testing.T) {
	req := ServiceRequest{ID: "device", Refresh: &refresh.Request{Operation: refresh.Cancel}}
	if req.capability() != CapabilityBackgroundRefresh || req.Validate() != nil {
		t.Fatal("cancel refresh request rejected")
	}
	for _, o := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCompleted, Refresh: &refresh.State{Scheduled: true}}, {Status: EffectCompleted, Refresh: &refresh.State{}, Widget: &widgets.State{}}, {Status: EffectFailed, Refresh: &refresh.State{}}} {
		if req.accept(o) == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	if err := req.accept(ServiceResult{Status: EffectCompleted, Refresh: &refresh.State{}}); err != nil {
		t.Fatal(err)
	}
	if err := req.accept(ServiceResult{Status: EffectDenied, Permission: "denied"}); err != nil {
		t.Fatal(err)
	}
	if (ServiceRequest{ID: "device", Widget: &widgets.Request{Operation: widgets.Status}}).accept(ServiceResult{Status: EffectCompleted, Widget: &widgets.State{}, Refresh: &refresh.State{}}) == nil {
		t.Fatal("widget accepted refresh content")
	}
	if encoded, _ := json.Marshal(ServiceResult{Status: EffectCompleted, Refresh: &refresh.State{}}); string(encoded) != `{"status":"completed","refresh":{"scheduled":false}}` {
		t.Fatalf("required unscheduled flag lost: %s", encoded)
	}
}
