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
		{ID: "review", StoreReview: &storereview.Request{Operation: ""}},
		{ID: "review", StoreReview: &storereview.Request{Operation: "prompt"}},
		{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}, Commit: true},
		{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}, Clipboard: &sharing.Clipboard{Text: "copy"}},
	} {
		if err := invalid.Validate(); err == nil {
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
		if err := request.accept(ServiceResult{Status: status, StoreReview: &storereview.Result{HandedOff: true}}); err == nil {
			t.Errorf("non-completed status %q accepted storeReview payload", status)
		}
		if err := request.accept(ServiceResult{Status: status, StoreReview: &storereview.Result{HandedOff: false}}); err == nil {
			t.Errorf("non-completed status %q accepted false storeReview payload", status)
		}
	}

	for _, bad := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: false}},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Permission: "authorized"},
		{Status: EffectCancelled, Permission: "denied"},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Identifier: "reminder-1"},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Clipboard: &sharing.ClipboardResult{Text: "secret"}},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Model: "phone"}}},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Authentication: &authentication.Result{AuthorizationCode: "code"}},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, File: &files.Document{Name: "a.txt", MediaType: "text/plain", Data: []byte("x")}},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, DurationMillis: 100},
		{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}, Transcript: "speech"},
	} {
		if err := request.accept(bad); err == nil {
			t.Errorf("accepted invalid or sensitive store-review outcome %+v", bad)
		}
	}

	unrelated := ServiceRequest{ID: "display", KeepAwake: &keepawake.Request{Enabled: true}}
	if err := unrelated.accept(ServiceResult{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}}); err == nil {
		t.Fatal("unrelated service accepted storeReview payload")
	}
}

func TestStoreReviewAdmissionSettlementAndReplay(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantAdmit      bool
	}{
		{name: "native Android available", renderer: "android", support: SupportAvailable, operations: []string{storereview.RequestReview}, wantAdmit: true},
		{name: "native Android unavailable", renderer: "android", support: SupportUnavailable},
		{name: "native Android missing operation", renderer: "android", support: SupportAvailable},
		{name: "native Android wrong operation", renderer: "android", support: SupportAvailable, operations: []string{"open"}},
		{name: "native Android fallback", renderer: "android", support: SupportFallback, operations: []string{storereview.RequestReview}},
		{name: "UIKit available", renderer: "uikit", support: SupportAvailable, operations: []string{storereview.RequestReview}, wantAdmit: true},
		{name: "UIKit unavailable", renderer: "uikit", support: SupportUnavailable},
		{name: "UIKit missing operation", renderer: "uikit", support: SupportAvailable},
		{name: "UIKit wrong operation", renderer: "uikit", support: SupportAvailable, operations: []string{"open"}},
		{name: "UIKit fallback", renderer: "uikit", support: SupportFallback, operations: []string{storereview.RequestReview}},
		{name: "WebView", renderer: "webview", support: SupportAvailable, operations: []string{storereview.RequestReview}},
		{name: "desktop win32", renderer: "win32", support: SupportAvailable, operations: []string{storereview.RequestReview}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var actions, continuations int
			app, err := New("/editor", Route{
				Path: "/editor",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Editor",
						Actions: []Action{{ID: "rate", Label: "Rate app"}},
						Form:    &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{"rate": func(context.Context, Request) (Result, error) {
					actions++
					return Result{Service: &ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}}}, nil
				}},
				Services: map[string]ServiceRespond{"review": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
					continuations++
					if req.Values["body"] != "newer draft" || req.Service == nil || req.Service.StoreReview == nil ||
						req.Service.StoreReview.Operation != storereview.RequestReview || outcome.Status != EffectCompleted ||
						outcome.StoreReview == nil || !outcome.StoreReview.HandedOff {
						t.Errorf("unexpected continuation args: %+v, %+v", req, outcome)
					}
					return Result{Announcement: "Review request handed off."}, nil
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
				},
			}
			if test.support != "" {
				hello.Capabilities[CapabilityStoreReview] = test.support
			}
			if len(test.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityStoreReview: test.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			wantOp := SupportUnavailable
			if test.support == SupportAvailable && len(test.operations) == 1 && test.operations[0] == storereview.RequestReview {
				wantOp = SupportAvailable
			} else if test.support == SupportFallback && len(test.operations) == 1 && test.operations[0] == storereview.RequestReview {
				wantOp = SupportFallback
			}
			if got := connected.Contract.OperationSupport(CapabilityStoreReview, storereview.RequestReview); got != wantOp {
				t.Fatalf("OperationSupport = %q, want %q", got, wantOp)
			}

			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/editor"})
			if opened.Error != nil || actions != 0 || continuations != 0 {
				t.Fatalf("open ran an action or failed: %+v", opened)
			}

			cmd := Command{
				Kind: "action", Action: "rate", RequestID: "rate-1",
				Connection: connected.Connection, Instance: opened.Instance, Revision: 1,
				Values: map[string]string{"body": "draft"},
			}
			if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action before admission: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !test.wantAdmit {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil || continuations != 0 {
					t.Fatalf("unsupported store review was admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil ||
				admitted.Response.Service.StoreReview == nil || admitted.Response.Service.StoreReview.Operation != storereview.RequestReview {
				t.Fatalf("store review was refused: %+v", admitted)
			}
			if recovered := serviceCommand(t, ctx, runtime, cmd); recovered.ServiceID != admitted.ServiceID || actions != 1 {
				t.Fatal("completion recovery reissued the action or minted a second service ID")
			}

			// Invalid completed outcomes (missing handedOff payload or extra sensitive fields) are rejected without settling.
			bad := Command{
				Kind: "service-result", RequestID: "bad-outcome", ServiceID: admitted.ServiceID,
				Connection: connected.Connection, Instance: opened.Instance, Revision: 2,
				Values:        map[string]string{"body": "newer draft"},
				ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			if reply := serviceCommand(t, ctx, runtime, bad); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result without storeReview payload: %+v", reply)
			}
			extra := bad
			extra.RequestID = "extra-outcome"
			extra.ServiceResult = &ServiceResult{
				Status:      EffectCompleted,
				StoreReview: &storereview.Result{HandedOff: true},
				Permission:  "authorized",
			}
			if reply := serviceCommand(t, ctx, runtime, extra); reply.Error == nil || reply.Error.Code != "validation" || continuations != 0 {
				t.Fatalf("accepted completed result with extra permission field: %+v", reply)
			}

			// Valid completed outcome settles idempotently and preserves the newer draft.
			settle := bad
			settle.RequestID = "good-outcome"
			settle.ServiceResult = &ServiceResult{Status: EffectCompleted, StoreReview: &storereview.Result{HandedOff: true}}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || reply.Response.Announcement != "Review request handed off." {
					t.Fatalf("store review settlement failed: %+v", reply)
				}
			}
			settle.Kind = "complete"
			if done := serviceCommand(t, ctx, runtime, settle); done.Error != nil || continuations != 1 || !done.Editor.Dirty || done.Editor.Values["body"] != "newer draft" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v", done)
			}
			// Replaying the original action's complete does not reissue the settled service.
			replay := cmd
			replay.Revision = 2
			if replayed := serviceCommand(t, ctx, runtime, replay); replayed.Error != nil || replayed.ServiceID != "" || replayed.Response == nil || replayed.Response.Service != nil {
				t.Fatalf("settled store review was reissued: %+v", replayed)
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

func TestStoreReviewRequiresExplicitNonCommittingActionAndRefusesContinuations(t *testing.T) {
	reviewReq := &ServiceRequest{ID: "review", StoreReview: &storereview.Request{Operation: storereview.RequestReview}}
	for _, test := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "committing action", commit: true, want: "nativeui: store review requires a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: store review requires an explicit action that preserves the screen and editor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Feedback",
						Text:    "Rate this app in the store.",
						Actions: []Action{{ID: "rate", Label: "Rate app", Commit: test.commit}},
					}, nil
				},
				Actions: map[string]Handle{"rate": func(context.Context, Request) (Result, error) {
					return Result{Service: reviewReq, ClearDraft: test.clear}, nil
				}},
				Services: map[string]ServiceRespond{"review": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "rate", nil)
			if test.want == "" {
				if err != nil || response.Service == nil || response.Service.StoreReview == nil {
					t.Fatalf("refused valid non-committing action: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != test.want {
				t.Fatalf("Dispatch error = %v, want %q", err, test.want)
			}
			if _, err := app.result(t.Context(), route, Result{Service: reviewReq}, nil, false); err == nil ||
				err.Error() != "nativeui: store review requires an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation store-review request was not refused: %v", err)
			}
		})
	}

	// A service continuation attempting to chain a store-review request is refused on both Android and UIKit.
	ctx := context.Background()
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer+" continuation and file-drop refusal", func(t *testing.T) {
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
						return Result{Service: reviewReq}, nil
					},
					"review": func(context.Context, Request, ServiceResult) (Result, error) {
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
					CapabilityNavigation:  SupportAvailable,
					CapabilityEditor:      SupportAvailable,
					CapabilityNetwork:     SupportAvailable,
					CapabilityStoreReview: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityNetwork:     {network.Status},
					CapabilityStoreReview: {storereview.RequestReview},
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
				t.Fatalf("service continuation was allowed to start a store-review request: %+v", chained)
			}

			// Defense-in-depth: presentService refuses any continuation record (record.resolves != "")
			// or file-drop record (record.dropRevision != nil) with invalid_request.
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
						response:     Response{Version: 1, Result: Result{Service: reviewReq}},
					},
				},
				{
					name: "file drop",
					record: &runtimeAction{
						sourceAction: "check",
						dropRevision: &dropRev,
						response:     Response{Version: 1, Result: Result{Service: reviewReq}},
					},
				},
			} {
				session.mu.Lock()
				reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: reviewReq}}}
				runtime.presentService(ctx, session, rec.record, Command{Revision: session.revision}, &reply)
				session.mu.Unlock()
				if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("presentService did not refuse %s with invalid_request: %+v", rec.name, reply)
				}
			}
		})
	}
}
