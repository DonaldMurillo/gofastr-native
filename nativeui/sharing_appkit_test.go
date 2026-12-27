package nativeui

import (
	"bytes"
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func appKitShareRoute(actionID, serviceID string, def *ServiceRequest, onService ServiceRespond) Route {
	return Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Notes", Actions: []Action{{ID: actionID, Label: "Run"}},
				Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}}}, nil
		},
		Actions:  map[string]Handle{actionID: func(context.Context, Request) (Result, error) { return Result{Service: def}, nil }},
		Services: map[string]ServiceRespond{serviceID: onService},
	}
}

func appKitShareHello(cap Capability, ops []string) *Hello {
	h := &Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, cap: SupportAvailable}}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{cap: ops}
	}
	return h
}

func TestAppKitShareFallbackKeepsTargetAndScope(t *testing.T) {
	for _, tc := range []struct {
		name       string
		definition ServiceRequest
		capability Capability
		operation  string
		live       map[string]string
		want       string
	}{
		{"share with changed target", ServiceRequest{ID: "device", Share: &sharing.Request{Text: "draft at action"}}, CapabilitySharing, sharing.ShareText, map[string]string{"body": "", "scope": "archive"}, "conflict"},
		{"clipboard with invalid live form", ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "draft at action"}}, CapabilityClipboard, sharing.ClipboardWrite, map[string]string{"body": "", "scope": "inbox"}, "validation"},
		{"open URL with invalid live form", ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com/notes"}}, CapabilityOpenURL, links.OpenOperation, map[string]string{"body": "", "scope": "inbox"}, "validation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			def, outcomes := tc.definition, 0
			rt, conn, inst := openClipApp(t, appKitShareRoute("run", "device", &def, func(context.Context, Request, ServiceResult) (Result, error) { outcomes++; return Result{}, nil }), RuntimeOptions{}, appKitShareHello(tc.capability, []string{tc.operation}))
			start := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "start", Action: "run", Revision: 1, Values: map[string]string{"body": "draft at action", "scope": "inbox"}}
			if reply := serviceCommand(t, ctx, rt, start); reply.Error != nil {
				t.Fatalf("action: %+v", reply.Error)
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, start)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("service was not admitted: %+v", admitted)
			}
			obs := start
			obs.Kind, obs.RequestID, obs.ServiceID, obs.Revision, obs.Values, obs.ServiceResult = "service-result", "observed", admitted.ServiceID, 2, tc.live, &ServiceResult{Status: EffectCompleted}
			if reply := serviceCommand(t, ctx, rt, obs); reply.Error == nil || reply.Error.Code != tc.want || outcomes != 0 {
				t.Fatalf("want %s and no continuation, got %+v (outcomes %d)", tc.want, reply.Error, outcomes)
			}
		})
	}
}

func TestAppKitTextShareAdmissionAndSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, live                         string
		status                             EffectStatus
		noOperation, attachments, chainSvc bool
	}{
		{"handoff", "newer draft", EffectCompleted, false, false, false},
		{"cancelled", "newer draft", EffectCancelled, false, false, false},
		{"failed with incomplete live draft", "", EffectFailed, false, false, false},
		{"cannot chain share from a result", "newer draft", EffectCompleted, false, false, true},
		{"unadvertised text", "", "", true, false, false},
		{"attachments", "", "", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const original = "draft at action"
			share := &sharing.Request{Title: "Notes", Text: original}
			if tc.attachments {
				share.Files = []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("attachment")}}
			}
			def, outcomes := &ServiceRequest{ID: "share", Share: share}, 0
			var ops []string
			if !tc.noOperation {
				ops = []string{sharing.ShareText}
			}
			rt, conn, inst := openClipApp(t, appKitShareRoute("share", "share", def, func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
				outcomes++
				want := tc.live
				if want == "" {
					want = original
				}
				if outcome.Status != tc.status || req.ServiceValues["body"] != original || req.Values["body"] != want || req.Service.Share.Text != original {
					t.Fatalf("incorrect share continuation: %+v, %+v", req, outcome)
				}
				if tc.chainSvc {
					return Result{Service: def}, nil
				}
				return Result{Announcement: "Share result observed."}, nil
			}), RuntimeOptions{}, appKitShareHello(CapabilitySharing, ops))
			start := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "start", Action: "share", Revision: 1, Values: map[string]string{"body": original}}
			for range 2 {
				if r := serviceCommand(t, ctx, rt, start); r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil {
					t.Fatalf("raw action exposed an unadmitted share: %+v", r)
				}
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, start)
			if tc.noOperation || tc.attachments {
				assertRefusedCode(t, admitted, "unsupported", "share")
				if outcomes != 0 {
					t.Fatalf("outcomes = %d, want 0", outcomes)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.Share.Text != original || admitted.Response.Service.Share.Title != share.Title {
				t.Fatalf("missing admitted share snapshot: %+v", admitted)
			}
			obs := start
			obs.Kind, obs.RequestID, obs.ServiceID, obs.Revision, obs.Values, obs.ServiceResult = "service-result", "observed", admitted.ServiceID, 2, map[string]string{"body": tc.live}, &ServiceResult{Status: tc.status}
			for range 2 {
				if r := serviceCommand(t, ctx, rt, obs); r.Error != nil {
					t.Fatal(r.Error)
				}
			}
			obs.Kind = "complete"
			reply := serviceCommand(t, ctx, rt, obs)
			if outcomes != 1 || reply.Editor == nil || !reply.Editor.Dirty || reply.Editor.Values["body"] != tc.live {
				t.Fatalf("share did not settle once with its live draft: %+v, outcomes %d", reply, outcomes)
			}
			if tc.chainSvc {
				assertRefusedCode(t, reply, "unsupported", "chained share")
			} else if reply.Error != nil || reply.Response.Announcement != "Share result observed." {
				t.Fatalf("share result was missing: %+v", reply)
			}
			start.Revision, start.Values = obs.Revision, obs.Values
			if replay := serviceCommand(t, ctx, rt, start); replay.ServiceID != "" || replay.Response.Service != nil {
				t.Fatalf("settled share was admitted again: %+v", replay)
			}
		})
	}
}

func TestAppKitFileShareAdmissionAndSettlement(t *testing.T) {
	payload := []byte("bounded attachment bytes")
	doc := files.Document{Name: "summary.txt", MediaType: "text/plain", Data: payload}
	for _, tc := range []struct {
		name                        string
		operations                  []string
		text                        string
		docs                        []files.Document
		live, liveScope             string
		status                      EffectStatus
		wantAdmitErr, wantSettleErr string
		chainSvc                    bool
	}{
		{"files only handoff", []string{sharing.ShareText, sharing.ShareFiles}, "", []files.Document{doc}, "newer draft", "", EffectCompleted, "", "", false},
		{"text and files handoff", []string{sharing.ShareText, sharing.ShareFiles}, "Summary note", []files.Document{doc, {Name: "empty.dat", MediaType: "application/octet-stream"}}, "newer draft", "", EffectCompleted, "", "", false},
		{"cancelled with invalid live form falls back to admitted values", []string{sharing.ShareFiles}, "", []files.Document{doc}, "", "", EffectCancelled, "", "", false},
		{"changed non-form target still conflicts", []string{sharing.ShareFiles}, "", []files.Document{doc}, "", "archive", EffectCompleted, "", "conflict", false},
		{"cannot chain file share from continuation", []string{sharing.ShareText, sharing.ShareFiles}, "", []files.Document{doc}, "newer draft", "", EffectCompleted, "", "", true},
		{"files refused when only text operation advertised", []string{sharing.ShareText}, "", []files.Document{doc}, "", "", "", "unsupported", "", false},
		{"text and files refused when only text operation advertised", []string{sharing.ShareText}, "Caption", []files.Document{doc}, "", "", "", "unsupported", "", false},
		{"text only refused when only files operation advertised", []string{sharing.ShareFiles}, "Text only", nil, "", "", "", "unsupported", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const original = "draft at action"
			share := &sharing.Request{Title: "Export", Text: tc.text, Files: tc.docs}
			def, outcomes := &ServiceRequest{ID: "share-files", Share: share}, 0
			rt, conn, inst := openClipApp(t, appKitShareRoute("share", "share-files", def, func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
				outcomes++
				wantBody := tc.live
				if wantBody == "" {
					wantBody = original
				}
				if outcome.Status != tc.status || req.ServiceValues["body"] != original || req.Values["body"] != wantBody ||
					req.Service.Share.Title != share.Title || req.Service.Share.Text != share.Text ||
					len(req.Service.Share.Files) != len(tc.docs) || !bytes.Equal(req.Service.Share.Files[0].Data, payload) {
					t.Fatalf("incorrect file share continuation: %+v, %+v", req, outcome)
				}
				if tc.chainSvc {
					return Result{Service: def}, nil
				}
				return Result{Announcement: "File share result observed."}, nil
			}), RuntimeOptions{}, appKitShareHello(CapabilitySharing, tc.operations))
			start := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "start", Action: "share", Revision: 1, Values: map[string]string{"body": original, "scope": "inbox"}}
			for range 2 {
				if r := serviceCommand(t, ctx, rt, start); r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil {
					t.Fatalf("raw action exposed an unadmitted file share: %+v", r)
				}
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, start)
			if tc.wantAdmitErr != "" {
				assertRefusedCode(t, admitted, tc.wantAdmitErr, "file share")
				if outcomes != 0 {
					t.Fatalf("outcomes = %d, want 0", outcomes)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
				admitted.Response.Service.Share == nil || len(admitted.Response.Service.Share.Files) != len(tc.docs) || !bytes.Equal(admitted.Response.Service.Share.Files[0].Data, payload) {
				t.Fatalf("missing admitted file share snapshot: %+v", admitted)
			}
			if again := serviceCommand(t, ctx, rt, start); again.Error != nil || again.ServiceID != admitted.ServiceID || again.Response == nil || again.Response.Service == nil {
				t.Fatalf("in-flight complete replay lost file share admission: %+v", again)
			}
			scope := tc.liveScope
			if scope == "" {
				scope = "inbox"
			}
			obs := start
			obs.Kind, obs.RequestID, obs.ServiceID, obs.Revision, obs.Values, obs.ServiceResult = "service-result", "observed", admitted.ServiceID, 2, map[string]string{"body": tc.live, "scope": scope}, &ServiceResult{Status: tc.status}
			reply := serviceCommand(t, ctx, rt, obs)
			if tc.wantSettleErr != "" {
				if reply.Error == nil || reply.Error.Code != tc.wantSettleErr || outcomes != 0 {
					t.Fatalf("expected settle error %q, got %+v (outcomes %d)", tc.wantSettleErr, reply.Error, outcomes)
				}
				return
			}
			if reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if dup := serviceCommand(t, ctx, rt, obs); dup.Error != nil {
				t.Fatal(dup.Error)
			}
			obs.Kind = "complete"
			settled := serviceCommand(t, ctx, rt, obs)
			if outcomes != 1 || settled.Editor == nil || !settled.Editor.Dirty || settled.Editor.Values["body"] != tc.live {
				t.Fatalf("file share did not settle once with its live draft: %+v, outcomes %d", settled, outcomes)
			}
			if tc.chainSvc {
				assertRefusedCode(t, settled, "unsupported", "chained file share")
			} else if settled.Error != nil || settled.Response.Announcement != "File share result observed." {
				t.Fatalf("file share result was missing: %+v", settled)
			}
			start.Revision, start.Values = obs.Revision, obs.Values
			if replay := serviceCommand(t, ctx, rt, start); replay.ServiceID != "" || replay.Response.Service != nil {
				t.Fatalf("settled file share was admitted again: %+v", replay)
			}
		})
	}
}
