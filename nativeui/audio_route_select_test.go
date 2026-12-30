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

func audioHello(renderer string, support Support, ops []string, extra ...Capability) *Hello {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityAudio: support}
	for _, c := range extra {
		caps[c] = SupportAvailable
	}
	h := &Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityAudio: ops}
	}
	return h
}

func TestAudioNegotiateOperationsAndRequires(t *testing.T) {
	if c, err := Negotiate(*audioHello("android", SupportAvailable, []string{audio.Record, audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute})); err != nil || c.OperationSupport(CapabilityAudio, audio.SelectRoute) != SupportAvailable {
		t.Fatalf("Negotiate valid audio ops failed: %v %+v", err, c)
	}
	if _, err := Negotiate(*audioHello("android", SupportAvailable, []string{audio.SelectRoute, "unknown-op"})); err == nil {
		t.Fatal("Negotiate accepted unknown audio/v1 operation")
	}

	obs := []string{audio.ObserveRoute, audio.ObserveInterruptions}
	obsSel := []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}
	sel := []string{audio.SelectRoute}
	for _, tc := range []struct {
		name, renderer               string
		withEvents                   bool
		operations                   []string
		wantCap, wantSel, wantRecord Support
		wantAudioEv                  bool
	}{
		{"android select-route only without events", "android", false, sel, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"android observe plus select without events", "android", false, obsSel, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"android observe plus select with events", "android", true, obsSel, SupportAvailable, SupportAvailable, SupportUnavailable, true},
		{"android full with record and events", "android", true, append([]string{audio.Record}, obsSel...), SupportAvailable, SupportAvailable, SupportAvailable, true},
		{"android API 33 without select-route or events", "android", false, obs, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"uikit select-route only", "uikit", false, sel, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"uikit record plus select-route", "uikit", false, []string{audio.Record, audio.SelectRoute}, SupportAvailable, SupportAvailable, SupportAvailable, false},
		{"uikit record only", "uikit", false, []string{audio.Record}, SupportAvailable, SupportUnavailable, SupportAvailable, false},
		{"uikit observe stripped keeping select-route", "uikit", true, obsSel, SupportAvailable, SupportAvailable, SupportUnavailable, false},
		{"uikit observe only stripped to unavailable", "uikit", true, obs, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"webview select-route stripped", "webview", false, sel, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"appkit select-route stripped", "appkit", false, sel, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
		{"win32 select-route stripped", "win32", false, sel, SupportUnavailable, SupportUnavailable, SupportUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events *AppEvents
			if tc.withEvents {
				events = new(AppEvents)
				t.Cleanup(events.Close)
			}
			rt := eventRuntime(t, events, nil)
			var extra []Capability
			if tc.withEvents {
				extra = []Capability{CapabilityLifecycle}
			}
			reply := serviceCommand(t, context.Background(), rt, Command{Kind: "hello", Hello: audioHello(tc.renderer, SupportAvailable, tc.operations, extra...)})
			if reply.Error != nil ||
				reply.Contract.Capabilities[CapabilityAudio] != tc.wantCap ||
				reply.Contract.OperationSupport(CapabilityAudio, audio.SelectRoute) != tc.wantSel ||
				reply.Contract.OperationSupport(CapabilityAudio, audio.Record) != tc.wantRecord ||
				reply.AudioEvents != tc.wantAudioEv {
				t.Fatalf("unexpected audio hello reply: %+v", reply)
			}
			checkErr := reply.Contract.Check([]Requirement{{Capability: CapabilityAudio}})
			if (tc.wantCap == SupportAvailable) != (checkErr == nil) {
				t.Fatalf("Check(CapabilityAudio) = %v, wantCap=%q", checkErr, tc.wantCap)
			}
		})
	}
}

func TestAudioRouteSelectionValidationAndOutcomeAcceptance(t *testing.T) {
	request := ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}}
	for _, valid := range []ServiceRequest{request, {ID: "route", AudioRoute: &audio.RouteSelectionRequest{}}} {
		if err := valid.Validate(); err != nil || valid.capability() != CapabilityAudio {
			t.Fatalf("valid audio route request: %v cap=%q", err, valid.capability())
		}
	}
	for _, invalid := range []ServiceRequest{
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: "bluetooth"}},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}, Commit: true},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}, Audio: &audio.Request{Title: "Voice"}},
		{ID: "route", AudioRoute: &audio.RouteSelectionRequest{}, Clipboard: &sharing.Clipboard{Text: "copy"}},
	} {
		if invalid.Validate() == nil {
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
		if request.accept(ServiceResult{Status: status, AudioRoute: &audio.RouteSelectionResult{HandedOff: true}}) == nil ||
			request.accept(ServiceResult{Status: status, AudioRoute: &audio.RouteSelectionResult{HandedOff: false}}) == nil {
			t.Errorf("non-completed status %q accepted audioRoute payload", status)
		}
	}
	handed := &audio.RouteSelectionResult{HandedOff: true}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: false}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &audio.Route{Outputs: []audio.OutputKind{"My AirPods"}}}},
		{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}}}},
		{Status: EffectCompleted, AudioRoute: handed, Permission: "authorized"},
		{Status: EffectCancelled, Permission: "denied"},
		{Status: EffectCompleted, AudioRoute: handed, Identifier: "reminder-1"},
		{Status: EffectCompleted, AudioRoute: handed, Clipboard: &sharing.ClipboardResult{Text: "secret"}},
		{Status: EffectCompleted, AudioRoute: handed, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Model: "phone"}}},
		{Status: EffectCompleted, AudioRoute: handed, Authentication: &authentication.Result{AuthorizationCode: "code"}},
		{Status: EffectCompleted, AudioRoute: handed, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		{Status: EffectCompleted, AudioRoute: handed, DurationMillis: 100},
		{Status: EffectCompleted, AudioRoute: handed, Transcript: "speech"},
	} {
		if request.accept(bad) == nil {
			t.Errorf("accepted invalid audio route outcome %+v", bad)
		}
	}
	for _, other := range []ServiceRequest{
		{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}},
		{ID: "rec", Audio: &audio.Request{Title: "Voice"}},
	} {
		if other.accept(ServiceResult{Status: EffectCompleted, AudioRoute: handed}) == nil {
			t.Fatalf("%s accepted audioRoute payload", other.ID)
		}
	}
}

func TestAudioRouteSelectionAdmissionSettlementAndReplay(t *testing.T) {
	ctx := context.Background()
	obs := []string{audio.ObserveRoute, audio.ObserveInterruptions}
	obsSel := []string{audio.ObserveRoute, audio.ObserveInterruptions, audio.SelectRoute}
	sel := []string{audio.SelectRoute}
	for _, test := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantAdmit      bool
	}{
		{"native Android API 34+ select-route", "android", SupportAvailable, obsSel, true},
		{"native Android API 34+ with record", "android", SupportAvailable, append([]string{audio.Record}, obsSel...), true},
		{"native Android API 33 without select-route", "android", SupportAvailable, obs, false},
		{"native Android record only", "android", SupportAvailable, []string{audio.Record}, false},
		{"legacy Android without operations", "android", SupportAvailable, nil, false},
		{"native Android unavailable", "android", SupportUnavailable, nil, false},
		{"native Android fallback", "android", SupportFallback, sel, false},
		{"UIKit select-route only", "uikit", SupportAvailable, sel, true},
		{"UIKit record plus select-route", "uikit", SupportAvailable, []string{audio.Record, audio.SelectRoute}, true},
		{"UIKit record only", "uikit", SupportAvailable, []string{audio.Record}, false},
		{"legacy UIKit without operations", "uikit", SupportAvailable, nil, false},
		{"UIKit unavailable", "uikit", SupportUnavailable, nil, false},
		{"UIKit fallback", "uikit", SupportFallback, sel, false},
		{"WebView", "webview", SupportAvailable, sel, false},
		{"desktop appkit", "appkit", SupportAvailable, sel, false},
		{"desktop win32", "win32", SupportAvailable, sel, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var actions, continuations int
			rt, conn, inst := openClipApp(t, Route{
				Path: "/player",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Player", Actions: []Action{{ID: "output", Label: "Audio output"}}, Form: &Form{Fields: []Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}}}}, nil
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
			}, RuntimeOptions{}, audioHello(test.renderer, test.support, test.operations))

			cmd := Command{Kind: "action", Action: "output", RequestID: "output-1", Connection: conn, Instance: inst, Revision: 1, Values: map[string]string{"notes": "draft"}}
			if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action before admission: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if !test.wantAdmit {
				assertRefusedCode(t, admitted, "unsupported", "unsupported audio route")
				if continuations != 0 {
					t.Fatalf("unexpected continuations=%d", continuations)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.AudioRoute == nil || admitted.Response.Service.AudioRoute.EffectiveMode() != audio.RouteSelectionSystemPicker {
				t.Fatalf("audio route selection was refused: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, rt, cmd); recovered.ServiceID != admitted.ServiceID || actions != 1 {
				t.Fatal("completion recovery reissued the action or minted a second service ID")
			}

			wireBad, _ := json.Marshal(map[string]any{
				"version": 1, "kind": "service-result", "requestId": "wire-bad",
				"connection": conn, "instance": inst, "revision": 2, "serviceId": admitted.ServiceID,
				"values":        map[string]string{"notes": "newer draft"},
				"serviceResult": map[string]any{"status": "completed", "audioRoute": map[string]any{"handedOff": true, "deviceName": "Private Headset"}},
			})
			if _, err := rt.HandleJSON(ctx, string(wireBad)); err == nil || continuations != 0 {
				t.Fatalf("HandleJSON accepted unknown deviceName field in audioRoute result: %v", err)
			}

			bad := Command{Kind: "service-result", RequestID: "bad-outcome", ServiceID: admitted.ServiceID, Connection: conn, Instance: inst, Revision: 2, Values: map[string]string{"notes": "newer draft"}, ServiceResult: &ServiceResult{Status: EffectCompleted}}
			if reply := serviceCommand(t, ctx, rt, bad); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result without audioRoute payload: %+v", reply)
			}
			invalidRoute := bad
			invalidRoute.RequestID = "bad-route"
			invalidRoute.ServiceResult = &ServiceResult{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &audio.Route{Outputs: []audio.OutputKind{"00:11:22:33:44:55"}}}}
			if reply := serviceCommand(t, ctx, rt, invalidRoute); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result with MAC address route: %+v", reply)
			}

			btRoute := audio.Route{Outputs: []audio.OutputKind{audio.OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}
			settle := bad
			settle.RequestID, settle.ServiceResult = "good-outcome", &ServiceResult{Status: EffectCompleted, AudioRoute: &audio.RouteSelectionResult{HandedOff: true, Route: &btRoute}}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || reply.Response.Announcement != "Audio output switcher opened." {
					t.Fatalf("audio route settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, rt, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["notes"] != "newer draft" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v", done)
			}
			replay := cmd
			replay.Revision = 2
			if replayed := serviceCommand(t, ctx, rt, replay); replayed.Error != nil || replayed.ServiceID != "" || replayed.Response == nil || replayed.Response.Service != nil {
				t.Fatalf("settled audio route service was reissued: %+v", replayed)
			}
			late := settle
			late.Kind, late.RequestID = "service-result", "late-outcome"
			if reply := serviceCommand(t, ctx, rt, late); reply.Error == nil || continuations != 1 {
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
					return Screen{Title: "Player", Text: "Choose output", Actions: []Action{{ID: "output", Label: "Audio output", Commit: test.commit}}}, nil
				},
				Actions: map[string]Handle{"output": func(context.Context, Request) (Result, error) {
					return Result{Service: routeReq, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"route": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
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
			if _, err := app.commandResult(t.Context(), route, Result{Service: routeReq}, nil, false); err == nil ||
				err.Error() != "nativeui: audio route selection requires an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation audio route request was not refused: %v", err)
			}
		})
	}

	ctx := context.Background()
	for _, renderer := range []string{"android", "uikit"} {
		t.Run("continuation and file-drop/"+renderer, func(t *testing.T) {
			h := audioHello(renderer, SupportAvailable, []string{audio.SelectRoute}, CapabilityNetwork)
			h.Operations[CapabilityNetwork] = []string{network.Status}
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Check", Text: "Status", Actions: []Action{{ID: "check", Label: "Check"}}}, nil
				},
				Actions: map[string]Handle{"check": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "net", Network: &network.Request{Operation: network.Status}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"net":   func(context.Context, Request, ServiceResult) (Result, error) { return Result{Service: routeReq}, nil },
					"route": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				},
			}, RuntimeOptions{}, h)
			admitted := runFileAction(t, rt, conn, inst, "check-1", "check")
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("network admission failed: %+v", admitted)
			}
			if chained := serviceCommand(t, ctx, rt, Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 1, RequestID: "net-done", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi"}},
			}); chained.Error == nil {
				t.Fatalf("service continuation was allowed to start audio route selection: %+v", chained)
			}
			session := rt.sessions[inst]
			dropRev := uint64(1)
			for _, rec := range []struct {
				name   string
				record *runtimeAction
			}{
				{"continuation", &runtimeAction{sourceAction: "check", resolves: admitted.ServiceID, response: Response{Version: 1, Result: Result{Service: routeReq}}}},
				{"file drop", &runtimeAction{sourceAction: "check", dropRevision: &dropRev, response: Response{Version: 1, Result: Result{Service: routeReq}}}},
			} {
				session.mu.Lock()
				reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: routeReq}}}
				rt.presentService(ctx, session, rec.record, Command{Revision: session.revision}, &reply)
				session.mu.Unlock()
				assertRefusedCode(t, reply, "invalid_request", rec.name)
			}
		})
	}
}

func TestAudioRecordingAndSelectRouteIndependence(t *testing.T) {
	ctx := context.Background()
	route := Route{
		Path: "/audio",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Audio", Text: "Controls", Actions: []Action{{ID: "rec", Label: "Record"}, {ID: "route", Label: "Output"}}}, nil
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
	}
	for _, renderer := range []string{"android", "uikit"} {
		for _, tc := range []struct {
			name                   string
			ops                    []string
			wantRecord, wantSelect bool
		}{
			{"select-route only", []string{audio.SelectRoute}, false, true},
			{"record only", []string{audio.Record}, true, false},
			{"both record and select-route", []string{audio.Record, audio.SelectRoute}, true, true},
			{"legacy without operations", nil, true, false},
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				rt, conn, inst := openClipApp(t, route, RuntimeOptions{}, audioHello(renderer, SupportAvailable, tc.ops))
				tryAction := func(id, reqID string, wantOK bool) {
					reply := runFileAction(t, rt, conn, inst, reqID, id)
					if !wantOK {
						assertRefusedCode(t, reply, "unsupported", id)
						return
					}
					if reply.Error != nil || reply.ServiceID == "" {
						t.Fatalf("%s expected admission, got %+v", id, reply)
					}
					settle := Command{Kind: "service-result", RequestID: reqID + "-done", ServiceID: reply.ServiceID, Connection: conn, Instance: inst, ServiceResult: &ServiceResult{Status: EffectCancelled}}
					if s := serviceCommand(t, ctx, rt, settle); s.Error != nil {
						t.Fatalf("%s settle failed: %+v", id, s)
					}
					settle.Kind = "complete"
					if s := serviceCommand(t, ctx, rt, settle); s.Error != nil {
						t.Fatalf("%s settle complete failed: %+v", id, s)
					}
				}
				tryAction("rec", "rec-1", tc.wantRecord)
				tryAction("route", "route-1", tc.wantSelect)
			})
		}
	}
}
