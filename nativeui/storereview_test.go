package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/authentication"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/storereview"
)

func TestStoreReviewServiceValidationAndOutcomeAcceptance(t *testing.T) {
	request := ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityStoreReview {
		t.Fatalf("valid store-review service: %v, cap=%q", err, request.capability())
	}
	for _, invalid := range []ServiceRequest{
		{ID: "review", StoreReview: &storereview.Request{}},
		{ID: "review", StoreReview: &storereview.Request{Operation: "prompt"}},
		{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}, Commit: true},
		{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}, Clipboard: &sharing.Clipboard{Text: "copy"}},
	} {
		if invalid.Validate() == nil {
			t.Errorf("accepted invalid service request %+v", invalid)
		}
	}
	if err := request.accept(ServiceResult{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Message: "Store review request handed off."}); err != nil {
		t.Fatalf("valid completed outcome rejected: %v", err)
	}
	for _, status := range []EffectStatus{EffectCancelled, EffectUnsupported, EffectFailed, EffectDenied} {
		if err := request.accept(ServiceResult{Status: status}); err != nil {
			t.Fatalf("non-completed status %q rejected: %v", status, err)
		}
		for _, ho := range []bool{true, false} {
			if request.accept(ServiceResult{Status: status, StoreReview: &storereview.Result{HandedOff: ho}}) == nil {
				t.Errorf("non-completed status %q accepted storeReview payload (handedOff=%t)", status, ho)
			}
		}
	}
	handed := &storereview.Result{HandedOff: true}
	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, StoreReview: &storereview.Result{}},
		{Status: EffectCompleted, StoreReview: handed, Permission: "authorized"},
		{Status: EffectCancelled, Permission: "denied"},
		{Status: EffectCompleted, StoreReview: handed, Identifier: "reminder-1"},
		{Status: EffectCompleted, StoreReview: handed, Clipboard: &sharing.ClipboardResult{Text: "secret"}},
		{Status: EffectCompleted, StoreReview: handed, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Model: "phone"}}},
		{Status: EffectCompleted, StoreReview: handed, Authentication: &authentication.Result{AuthorizationCode: "code"}},
		{Status: EffectCompleted, StoreReview: handed, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		{Status: EffectCompleted, StoreReview: handed, DurationMillis: 100},
		{Status: EffectCompleted, StoreReview: handed, Transcript: "speech"},
	} {
		if request.accept(bad) == nil {
			t.Errorf("accepted invalid or sensitive store-review outcome %+v", bad)
		}
	}
	if (ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}}).accept(ServiceResult{Status: EffectCompleted, StoreReview: handed}) == nil {
		t.Fatal("unrelated service accepted storeReview payload")
	}
}

func TestStoreReviewAdmissionSettlementAndReplay(t *testing.T) {
	ctx := context.Background()
	op := []string{storereview.RequestReview}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantAdmit      bool
	}{
		{"native Android available", "android", SupportAvailable, op, true},
		{"native Android unavailable", "android", SupportUnavailable, nil, false},
		{"native Android missing operation", "android", SupportAvailable, nil, false},
		{"native Android wrong operation", "android", SupportAvailable, []string{"open"}, false},
		{"native Android fallback", "android", SupportFallback, op, false},
		{"UIKit available", "uikit", SupportAvailable, op, true},
		{"UIKit unavailable", "uikit", SupportUnavailable, nil, false},
		{"UIKit missing operation", "uikit", SupportAvailable, nil, false},
		{"UIKit wrong operation", "uikit", SupportAvailable, []string{"open"}, false},
		{"UIKit fallback", "uikit", SupportFallback, op, false},
		{"WebView", "webview", SupportAvailable, op, false},
		{"desktop win32", "win32", SupportAvailable, op, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions, continuations int
			app, err := New("/editor", Route{
				Path: "/editor",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Actions: []Action{{ID: "rate", Label: "Rate app"}}, Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
				},
				Actions: map[string]Handle{"rate": func(context.Context, Request) (Result, error) {
					actions++
					return Result{Service: &ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}}}, nil
				}},
				Services: map[string]ServiceRespond{"review": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					continuations++
					if req.Values["body"] != "newer draft" || req.Service == nil || req.Service.StoreReview == nil || req.Service.StoreReview.Operation != storereview.RequestReview || outcome.Status != EffectCompleted || outcome.StoreReview == nil || !outcome.StoreReview.HandedOff {
						t.Errorf("unexpected continuation args: %+v, %+v", req, outcome)
					}
					return Result{Announcement: "Review request handed off."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}}
			if tc.support != "" {
				hello.Capabilities[CapabilityStoreReview] = tc.support
			}
			if len(tc.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityStoreReview: tc.operations}
			}
			connected := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			wantOp := SupportUnavailable
			if len(tc.operations) == 1 && tc.operations[0] == storereview.RequestReview && (tc.support == SupportAvailable || tc.support == SupportFallback) {
				wantOp = tc.support
			}
			if got := connected.Contract.OperationSupport(CapabilityStoreReview, storereview.RequestReview); got != wantOp {
				t.Fatalf("OperationSupport = %q, want %q", got, wantOp)
			}
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: connected.Connection, Route: "/editor"})
			if opened.Error != nil || actions != 0 || continuations != 0 {
				t.Fatalf("open ran an action or failed: %+v", opened)
			}
			cmd := Command{Kind: "action", Action: "rate", RequestID: "rate-1", Connection: connected.Connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft"}}
			if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action before admission: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if !tc.wantAdmit {
				assertRefusedCode(t, admitted, "unsupported", "store review")
				if continuations != 0 {
					t.Fatalf("continuations = %d, want 0", continuations)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.StoreReview == nil || admitted.Response.Service.StoreReview.Operation != storereview.RequestReview {
				t.Fatalf("store review was refused: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, rt, cmd); recovered.ServiceID != admitted.ServiceID || actions != 1 {
				t.Fatal("completion recovery reissued the action or minted a second service ID")
			}
			bad := Command{Kind: "service-result", RequestID: "bad-outcome", ServiceID: admitted.ServiceID, Connection: connected.Connection, Instance: opened.Instance, Revision: 2, Values: map[string]string{"body": "newer draft"}, ServiceResult: &ServiceResult{Status: EffectCompleted}}
			assertAudioErrCode(t, serviceCommand(t, ctx, rt, bad), "validation", "missing storeReview payload")
			extra := bad
			extra.RequestID, extra.ServiceResult = "extra-outcome", &ServiceResult{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Permission: "authorized"}
			assertAudioErrCode(t, serviceCommand(t, ctx, rt, extra), "validation", "extra permission field")
			if continuations != 0 {
				t.Fatalf("continuations = %d, want 0", continuations)
			}
			settle := bad
			settle.RequestID, settle.ServiceResult = "good-outcome", &ServiceResult{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, settle); reply.Error != nil || reply.Response.Announcement != "Review request handed off." {
					t.Fatalf("store review settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, rt, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["body"] != "newer draft" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v", done)
			}
			replay := cmd
			replay.Revision = 2
			if r := serviceCommand(t, ctx, rt, replay); r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil {
				t.Fatalf("settled store review was reissued: %+v", r)
			}
			late := settle
			late.Kind, late.RequestID = "service-result", "late-outcome"
			if r := serviceCommand(t, ctx, rt, late); r.Error == nil || continuations != 1 {
				t.Fatalf("late result reached continuation: %+v", r)
			}
		})
	}
}

func TestStoreReviewRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	reviewReq := &ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{"non-committing action", false, false, ""},
		{"committing action", true, false, "nativeui: store review requires a non-committing action"},
		{"clear draft", false, true, "nativeui: store review requires an explicit action that preserves the screen and editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Feedback", Text: "Rate this app in the store.", Actions: []Action{{ID: "rate", Label: "Rate app", Commit: tc.commit}}}, nil
				},
				Actions: map[string]Handle{"rate": func(context.Context, Request) (Result, error) {
					return Result{Service: reviewReq, ClearDraft: tc.clear}, nil
				}},
				Services: map[string]ServiceRespond{"review": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := app.Dispatch(t.Context(), "/", "rate", nil)
			if tc.want == "" {
				if err != nil || resp.Service == nil || resp.Service.StoreReview == nil {
					t.Fatalf("refused valid non-committing action: %+v, %v", resp, err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
			}
			if _, err := app.commandResult(t.Context(), route, Result{Service: reviewReq}, nil, false); err == nil || err.Error() != "nativeui: store review requires an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation store-review request was not refused: %v", err)
			}
		})
	}

	ctx := context.Background()
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer+" continuation and file-drop refusal", func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Check", Text: "Status", Actions: []Action{{ID: "check", Label: "Check"}}}, nil
				},
				Actions: map[string]Handle{"check": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "net", Network: &network.Request{Operation: network.Status}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"net":    func(context.Context, Request, ServiceResult) (Result, error) { return Result{Service: reviewReq}, nil },
					"review": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				},
			}
			rt, conn, inst := openClipApp(t, route, RuntimeOptions{}, &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityNetwork: SupportAvailable, CapabilityStoreReview: SupportAvailable},
				Operations:   map[Capability][]string{CapabilityNetwork: {network.Status}, CapabilityStoreReview: {storereview.RequestReview}},
			})
			admitted := runFileAction(t, rt, conn, inst, "check-1", "check")
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("network admission failed: %+v", admitted)
			}
			if chained := serviceCommand(t, ctx, rt, Command{
				Kind: "service-result", Connection: conn, Instance: inst, Revision: 1, RequestID: "net-done", ServiceID: admitted.ServiceID,
				ServiceResult: &ServiceResult{Status: EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi"}},
			}); chained.Error == nil {
				t.Fatalf("service continuation was allowed to start a store-review request: %+v", chained)
			}
			session, dropRev := rt.sessions[inst], uint64(1)
			for _, rec := range []struct {
				name   string
				record *runtimeAction
			}{
				{"continuation", &runtimeAction{sourceAction: "check", resolves: admitted.ServiceID, response: Response{Version: 1, Result: Result{Service: reviewReq}}}},
				{"file drop", &runtimeAction{sourceAction: "check", dropRevision: &dropRev, response: Response{Version: 1, Result: Result{Service: reviewReq}}}},
			} {
				session.mu.Lock()
				reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: reviewReq}}}
				rt.presentService(ctx, session, rec.record, Command{Revision: session.revision}, &reply)
				session.mu.Unlock()
				assertRefusedCode(t, reply, "invalid_request", rec.name)
			}
		})
	}
}
