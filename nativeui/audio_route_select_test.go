package nativeui

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestAudioNegotiateOperationsAndRequires(t *testing.T) {
	base := func(renderer string, support Support, ops []string) Hello {
		hello := Hello{
			Minimum: 1, Maximum: 1, Renderer: renderer,
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityAudio:      support,
			},
		}
		if len(ops) > 0 {
			hello.Operations = map[Capability][]string{CapabilityAudio: ops}
		}
		return hello
	}

	if contract, err := Negotiate(base("android", SupportAvailable, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute})); err != nil {
		t.Fatalf("Negotiate valid audio ops failed: %v", err)
	} else if contract.OperationSupport(CapabilityAudio, audio.SelectRoute) != SupportAvailable {
		t.Fatalf("select-route support = %q, want available", contract.OperationSupport(CapabilityAudio, audio.SelectRoute))
	}
	if _, err := Negotiate(base("android", SupportAvailable, []string{audio.SelectRoute, "unknown-op"})); err == nil {
		t.Fatal("Negotiate accepted unknown audio/v1 operation")
	}

	// Runtime hello keeps select-route on native Android and UIKit even without AppEvents or record,
	// strips observe-* on UIKit, and strips select-route on non-mobile renderers (downgrading audio/v1 when nothing else remains).
	for _, tc := range []struct {
		name        string
		renderer    string
		withEvents  bool
		operations  []string
		wantCap     Support
		wantSelect  Support
		wantRecord  Support
		wantAudioEv bool
	}{
		{"android select-route only without events", "android", false, []string{audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"android observe plus select without events", "android", false, []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"android observe plus select with events", "android", true, []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportUnavailable, true},
		{"android full with record and events", "android", true, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportAvailable, true},
		{"android API 33 without select-route or events", "android", false, []string{audio.ObserveRoute, audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"uikit select-route only", "uikit", false, []string{audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"uikit record plus select-route", "uikit", false, []string{audio.Record, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportAvailable, false},
		{"uikit record only", "uikit", false, []string{audio.Record}, SupportAvailable, SupportUnavailable, SupportAvailable, false},
		{"uikit observe stripped keeping select-route", "uikit", true, []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"uikit observe only stripped to unavailable", "uikit", true, []string{audio.ObserveRoute, audio.ObserveInterruptions}, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"webview select-route stripped", "webview", false, []string{audio.SelectRoute}, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"appkit select-route stripped", "appkit", false, []string{audio.SelectRoute}, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"win32 select-route stripped", "win32", false, []string{audio.SelectRoute}, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events *AppEvents
			if tc.withEvents {
				events = new(AppEvents)
				t.Cleanup(events.Close)
			}
			runtime := eventRuntime(t, events, nil)
			hello := base(tc.renderer, SupportAvailable, tc.operations)
			if tc.withEvents {
				hello.Capabilities[CapabilityLifecycle] = SupportAvailable
			}
			reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
			if reply.Error != nil {
				t.Fatalf("hello failed: %+v", reply.Error)
			}
			if got := reply.Contract.Capabilities[CapabilityAudio]; got != tc.wantCap {
				t.Fatalf("CapabilityAudio = %q, want %q", got, tc.wantCap)
			}
			if got := reply.Contract.OperationSupport(CapabilityAudio, audio.SelectRoute); got != tc.wantSelect {
				t.Fatalf("select-route support = %q, want %q", got, tc.wantSelect)
			}
			if got := reply.Contract.OperationSupport(CapabilityAudio, audio.Record); got != tc.wantRecord {
				t.Fatalf("record support = %q, want %q", got, tc.wantRecord)
			}
			if reply.AudioEvents != tc.wantAudioEv {
				t.Fatalf("AudioEvents = %t, want %t", reply.AudioEvents, tc.wantAudioEv)
			}
			checkErr := reply.Contract.Check([]Requirement{{Capability: CapabilityAudio}})
			if tc.wantCap == SupportAvailable && checkErr != nil {
				t.Fatalf("Requires(CapabilityAudio) failed unexpectedly: %v", checkErr)
			}
			if tc.wantCap != SupportAvailable && checkErr == nil {
				t.Fatal("Requires(CapabilityAudio) passed when audio/v1 is unavailable")
			}
		})
	}
}

func TestAudioRouteSelectionValidationAndOutcomeAcceptance(t *testing.T) {
	request := ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityAudio {
		t.Fatalf("valid audio route request: %v, cap=%q", err, request.capability())
	}
	defaultMode := ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}}
	if err := defaultMode.Validate(); err != nil || defaultMode.capability() != CapabilityAudio {
		t.Fatalf("default mode audio route request: %v, cap=%q", err, defaultMode.capability())
	}

	for _, invalid := range []ServiceRequest{
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: "bluetooth"}},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}, Commit: true},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}, Audio: &audio.Request{Title: "Voice"}},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}, Clipboard: &sharing.Clipboard{Text: "copy"}},
	} {
		if err := invalid.Validate(); err == nil {
			t.Errorf("accepted invalid service request %+v", invalid)
		}
	}

	speaker := audio.Route{Outputs: []audio.OutputKind{audio.OutputSpeaker}}
	bt := audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
	for _, valid := range []ServiceResult{
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Message: "System audio output switcher handed off."},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &speaker}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &bt}},
	} {
		if err := request.accept(valid); err != nil {
			t.Fatalf("valid completed outcome %+v rejected: %v", valid, err)
		}
	}

	for _, status := range []EffectStatus{EffectCancelled, EffectUnsupported, EffectFailed, EffectDenied} {
		if err := request.accept(ServiceResult{Status: status}); err != nil {
			t.Fatalf("non-completed status %q rejected: %v", status, err)
		}
		if err := request.accept(ServiceResult{Status: status, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}}); err == nil {
			t.Errorf("non-completed status %q accepted audioRoute payload", status)
		}
		if err := request.accept(ServiceResult{Status: status, AudioRoute: &audio.RouteSelectionResult{HandedOff: false}}); err == nil {
			t.Errorf("non-completed status %q accepted false audioRoute payload", status)
		}
	}

	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: false}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &audio.Route{Outputs: []audio.OutputKind{"My AirPods"}}}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}}}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Permission: "authorized"},
		{Status: EffectCancelled, Permission: "denied"},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Identifier: "reminder-1"},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Clipboard: &sharing.ClipboardResult{Text: "secret"}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Model: "phone"}}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Authentication: &authentication.Result{AuthorizationCode: "code"}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, DurationMillis: 100},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}, Transcript: "speech"},
	} {
		if err := request.accept(bad); err == nil {
			t.Errorf("accepted invalid audio route outcome %+v", bad)
		}
	}

	unrelated := ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}}
	if err := unrelated.accept(ServiceResult{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}}); err == nil {
		t.Fatal("unrelated service accepted audioRoute payload")
	}
	recording := ServiceRequest{ID: "rec", Audio: &audio.Request{Title: "Voice"}}
	if err := recording.accept(ServiceResult{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}}); err == nil {
		t.Fatal("recording service accepted audioRoute payload")
	}
}

func TestAudioRouteSelectionAdmissionSettlementAndReplay(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantAdmit      bool
	}{
		{name: "native Android API 34+ select-route", renderer: "android", support: SupportAvailable, operations: []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, wantAdmit: true},
		{name: "native Android API 34+ with record", renderer: "android", support: SupportAvailable, operations: []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}, wantAdmit: true},
		{name: "native Android API 33 without select-route", renderer: "android", support: SupportAvailable, operations: []string{audio.ObserveRoute, audio.ObserveInterruptions}},
		{name: "native Android record only", renderer: "android", support: SupportAvailable, operations: []string{audio.Record}},
		{name: "legacy Android without operations", renderer: "android", support: SupportAvailable},
		{name: "native Android unavailable", renderer: "android", support: SupportUnavailable},
		{name: "native Android fallback", renderer: "android", support: SupportFallback, operations: []string{audio.SelectRoute}},
		{name: "UIKit select-route only", renderer: "uikit", support: SupportAvailable, operations: []string{audio.SelectRoute}, wantAdmit: true},
		{name: "UIKit record plus select-route", renderer: "uikit", support: SupportAvailable, operations: []string{audio.Record, audio.SelectRoute}, wantAdmit: true},
		{name: "UIKit record only", renderer: "uikit", support: SupportAvailable, operations: []string{audio.Record}},
		{name: "legacy UIKit without operations", renderer: "uikit", support: SupportAvailable},
		{name: "UIKit unavailable", renderer: "uikit", support: SupportUnavailable},
		{name: "UIKit fallback", renderer: "uikit", support: SupportFallback, operations: []string{audio.SelectRoute}},
		{name: "WebView", renderer: "webview", support: SupportAvailable, operations: []string{audio.SelectRoute}},
		{name: "desktop appkit", renderer: "appkit", support: SupportAvailable, operations: []string{audio.SelectRoute}},
		{name: "desktop win32", renderer: "win32", support: SupportAvailable, operations: []string{audio.SelectRoute}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var actions, continuations int
			app, err := New("/player", Route{
				Path: "/player",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Player",
						Actions: []Action{{ID: "output", Label: "Audio output"}},
						Form:    &Form{Fields: []Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{"output": func(context.Context, Request) (Result, error) {
					actions++
					return Result{Service: &ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}}}, nil
				}},
				Services: map[string]ServiceRespond{"route": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					continuations++
					if req.Values["notes"] != "newer draft" || req.Service == nil || req.Service.AudioRoute == nil ||
						req.Service.AudioRoute.EffectiveMode() != audio.RouteSelectionSystemPicker ||
						outcome.Status != EffectCompleted || outcome.AudioRoute == nil || !outcome.AudioRoute.HandedOff ||
						outcome.AudioRoute.Route == nil || !outcome.AudioRoute.Route.BluetoothActive {
						t.Errorf("unexpected continuation args: %+v, %+v", req, outcome)
					}
					return Result{Announcement: "Audio output switcher opened."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum: 1, Maximum: 1, Renderer: test.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityAudio:      test.support,
				},
			}
			if len(test.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityAudio: test.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/player"})
			if opened.Error != nil || actions != 0 || continuations != 0 {
				t.Fatalf("open failed or ran action: %+v", opened)
			}

			cmd := Command{
				Kind: "action", Action: "output", RequestID: "output-1",
				Connection: connected.Connection, Instance: opened.Instance, Revision: 1,
				Values: map[string]string{"notes": "draft"},
			}
			if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action before admission: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !test.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil || continuations != 0 {
					t.Fatalf("unsupported audio route selection was admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil ||
				admitted.Response.Service.AudioRoute == nil || admitted.Response.Service.AudioRoute.EffectiveMode() != audio.RouteSelectionSystemPicker {
				t.Fatalf("audio route selection was refused: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, runtime, cmd); recovered.ServiceID != admitted.ServiceID || actions != 1 {
				t.Fatal("completion recovery reissued the action or minted a second service ID")
			}

			// HandleJSON rejects unknown/privacy-violating fields inside audioRoute outcome.
			wireBad, _ := json.Marshal(map[string]any{
				"version": 1, "kind": "service-result", "requestId": "wire-bad",
				"connection": connected.Connection, "instance": opened.Instance, "revision": 2,
				"serviceId": admitted.ServiceID,
				"values":    map[string]string{"notes": "newer draft"},
				"serviceResult": map[string]any{
					"status": "completed",
					"audioRoute": map[string]any{
						"handedOff":  true,
						"deviceName": "Private Headset",
					},
				},
			})
			if _, err := runtime.HandleJSON(ctx, string(wireBad)); err == nil || continuations != 0 {
				t.Fatalf("HandleJSON accepted unknown deviceName field in audioRoute result: %v", err)
			}

			// Invalid completed outcomes are rejected without settling.
			bad := Command{
				Kind: "service-result", RequestID: "bad-outcome", ServiceID: admitted.ServiceID,
				Connection: connected.Connection, Instance: opened.Instance, Revision: 2,
				Values:        map[string]string{"notes": "newer draft"},
				ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			if reply := serviceCommand(t, ctx, runtime, bad); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result without audioRoute payload: %+v", reply)
			}
			invalidRoute := bad
			invalidRoute.RequestID = "bad-route"
			invalidRoute.ServiceResult = &ServiceResult{
				Status: EffectCompleted,
				AudioRoute: &audio.RouteSelectionResult{
					HandedOff: true,
					Route:     &audio.Route{Outputs: []audio.OutputKind{"00:11:22:33:44:55"}},
				},
			}
			if reply := serviceCommand(t, ctx, runtime, invalidRoute); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result with MAC address route: %+v", reply)
			}

			// Valid completed outcome settles once, preserves newer draft, and is idempotent on replay.
			btRoute := audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
			settle := bad
			settle.RequestID = "good-outcome"
			settle.ServiceResult = &ServiceResult{
				Status:     EffectCompleted,
				AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &btRoute},
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || reply.Response.Announcement != "Audio output switcher opened." {
					t.Fatalf("audio route settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, runtime, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["notes"] != "newer draft" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v", done)
			}
			// Replaying original action's complete does not reissue the settled service.
			replay := cmd
			replay.Revision = 2
			if replayed := serviceCommand(t, ctx, runtime, replay); replayed.Error != nil || replayed.ServiceID != "" || replayed.Response == nil || replayed.Response.Service != nil {
				t.Fatalf("settled audio route service was reissued: %+v", replayed)
			}
			// Late result for the settled service is rejected.
			late := settle
			late.Kind, late.RequestID = "service-result", "late-outcome"
			if reply := serviceCommand(t, ctx, runtime, late); reply.Error == nil || continuations != 1 {
				t.Fatalf("late result reached continuation: %+v", reply)
			}
		})
	}
}

func TestAudioRouteSelectionRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	routeReq := &ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}}
	for _, test := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "committing action", commit: true, want: "nativeui: audio route selection requires a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: audio route selection requires an explicit action that preserves the screen and editor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Player",
						Text:    "Choose output",
						Actions: []Action{{ID: "output", Label: "Audio output", Commit: test.commit}},
					}, nil
				},
				Actions: map[string]Handle{"output": func(context.Context, Request) (Result, error) {
					return Result{Service: routeReq, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"route": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "output", nil)
			if test.want == "" {
				if err != nil || response.Service == nil || response.Service.AudioRoute == nil {
					t.Fatalf("refused valid non-committing action: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != test.want {
				t.Fatalf("Dispatch error = %v, want %q", err, test.want)
			}
			if _, err := app.result(t.Context(), route, Result{Service: routeReq}, nil, false); err == nil ||
				err.Error() != "nativeui: audio route selection requires an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation audio route request was not refused: %v", err)
			}
		})
	}

	// Continuation and file-drop refusal on Android and UIKit.
	ctx := context.Background()
	for _, renderer := range []string{"android", "uikit"} {
		t.Run("continuation and file-drop/"+renderer, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Check", Text: "Status", Actions: []Action{{ID: "check", Label: "Check"}}}, nil
				},
				Actions: map[string]Handle{"check": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "net", Network: &network.Request{Operation: network.Status}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"net": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{Service: routeReq}, nil
					},
					"route": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable,
					CapabilityEditor:     SupportAvailable,
					CapabilityNetwork:    SupportAvailable,
					CapabilityAudio:      SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityNetwork: {network.Status},
					CapabilityAudio:   {audio.SelectRoute},
				},
			}})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			cmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: 1, Action: "check", RequestID: "check-1"}
			_ = serviceCommand(t, ctx, runtime, cmd)
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("network admission failed: %+v", admitted)
			}
			chained := serviceCommand(t, ctx, runtime, Command{
				Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance, Revision: 1,
				RequestID: "net-done", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi"}},
			})
			if chained.Error == nil {
				t.Fatalf("service continuation was allowed to start audio route selection: %+v", chained)
			}

			session := runtime.sessions[opened.Instance]
			dropRev := uint64(1)
			for _, rec := range []struct {
				name   string
				record *runtimeAction
			}{
				{
					name: "continuation",
					record: &runtimeAction{
						sourceAction: "check",
						resolves:     admitted.ServiceID,
						response:     Response{Version: 1, Result: Result{Service: routeReq}},
					},
				},
				{
					name: "file drop",
					record: &runtimeAction{
						sourceAction: "check",
						dropRevision: &dropRev,
						response:     Response{Version: 1, Result: Result{Service: routeReq}},
					},
				},
			} {
				session.mu.Lock()
				reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: routeReq}}}
				runtime.presentService(ctx, session, rec.record, Command{Revision: session.revision}, &reply)
				session.mu.Unlock()
				if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("presentService did not refuse %s with invalid_request: %+v", rec.name, reply)
				}
			}
		})
	}
}

func TestAudioRecordingAndSelectRouteIndependence(t *testing.T) {
	ctx := context.Background()
	app, err := New("/audio", Route{
		Path: "/audio",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Audio",
				Text:  "Controls",
				Actions: []Action{
					{ID: "rec", Label: "Record"},
					{ID: "route", Label: "Output"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"rec": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "rec", Audio: &audio.Request{Title: "Voice"}}}, nil
			},
			"route": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"rec": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Recorded"}, nil
			},
			"route": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Routed"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, renderer := range []string{"android", "uikit"} {
		for _, tc := range []struct {
			name       string
			ops        []string
			wantRecord bool
			wantSelect bool
		}{
			{"select-route only", []string{audio.SelectRoute}, false, true},
			{"record only", []string{audio.Record}, true, false},
			{"both record and select-route", []string{audio.Record, audio.SelectRoute}, true, true},
			{"legacy without operations", nil, true, false},
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				runtime, err := NewRuntime(app, RuntimeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				helloReq := &Hello{
					Minimum: 1, Maximum: 1, Renderer: renderer,
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable,
						CapabilityEditor:     SupportAvailable,
						CapabilityAudio:      SupportAvailable,
					},
				}
				if len(tc.ops) > 0 {
					helloReq.Operations = map[Capability][]string{CapabilityAudio: tc.ops}
				}
				hello := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: helloReq})
				opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/audio"})
				tryAction := func(id, reqID string, wantOK bool) {
					cmd := Command{Kind: "action", Action: id, RequestID: reqID, Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
					if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil {
						t.Fatalf("%s action failed: %+v", id, reply)
					}
					cmd.Kind = "complete"
					reply := serviceCommand(t, ctx, runtime, cmd)
					if wantOK {
						if reply.Error != nil || reply.ServiceID == "" {
							t.Fatalf("%s expected admission, got %+v", id, reply)
						}
						// Settle so the next action can run.
						settle := Command{
							Kind: "service-result", RequestID: reqID + "-done", ServiceID: reply.ServiceID,
							Connection: hello.Connection, Instance: opened.Instance, Revision: 1,
							ServiceResult: &ServiceResult{Status: EffectCancelled},
						}
						if s := serviceCommand(t, ctx, runtime, settle); s.Error != nil {
							t.Fatalf("%s settle failed: %+v", id, s)
						}
						settle.Kind = "complete"
						if s := serviceCommand(t, ctx, runtime, settle); s.Error != nil {
							t.Fatalf("%s settle complete failed: %+v", id, s)
						}
					} else if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
						t.Fatalf("%s expected unsupported refusal, got %+v", id, reply)
					}
				}
				tryAction("rec", "rec-1", tc.wantRecord)
				tryAction("route", "route-1", tc.wantSelect)
			})
		}
	}
}
