package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestAppKitTextShareAdmissionAndSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, live   string
		status       EffectStatus
		noOperation  bool
		attachments  bool
		chainService bool
	}{
		{name: "handoff", live: "newer draft", status: EffectCompleted},
		{name: "cancelled", live: "newer draft", status: EffectCancelled},
		{name: "failed with incomplete live draft", status: EffectFailed},
		{name: "cannot chain share from a result", live: "newer draft", status: EffectCompleted, chainService: true},
		{name: "unadvertised text", noOperation: true},
		{name: "attachments", attachments: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const original = "draft at action"
			share := &sharing.Request{Title: "Notes", Text: original}
			if tc.attachments {
				share.Files = []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("attachment")}}
			}
			definition := &ServiceRequest{ID: "share", Share: share}
			outcomes := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Notes", Actions: []Action{{ID: "share", Label: "Share"}},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}}}, nil
				},
				Actions: map[string]Handle{"share": func(context.Context, Request) (Result, error) {
					return Result{Service: definition}, nil
				}},
				Services: map[string]ServiceRespond{"share": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					outcomes++
					want := tc.live
					if want == "" {
						want = original
					}
					if outcome.Status != tc.status || request.ServiceValues["body"] != original || request.Values["body"] != want ||
						request.Service.Share.Text != original {
						t.Fatalf("incorrect share continuation: %+v, %+v", request, outcome)
					}
					if tc.chainService {
						return Result{Service: definition}, nil
					}
					return Result{Announcement: "Share result observed."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable,
			}}
			if !tc.noOperation {
				hello.Operations = map[Capability][]string{CapabilitySharing: {sharing.ShareText}}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("open: %+v", opened)
			}
			start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "start", Action: "share", Revision: 1, Values: map[string]string{"body": original}}
			for range 2 {
				reply := serviceCommand(t, ctx, runtime, start)
				if reply.Error != nil || reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil {
					t.Fatalf("raw action exposed an unadmitted share: %+v", reply)
				}
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, start)
			if tc.noOperation || tc.attachments {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" ||
					admitted.Response == nil || admitted.Response.Service != nil || outcomes != 0 {
					t.Fatalf("unsupported share reached the renderer: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil ||
				admitted.Response.Service == nil || admitted.Response.Service.Share.Text != original ||
				admitted.Response.Service.Share.Title != share.Title {
				t.Fatalf("missing admitted share snapshot: %+v", admitted)
			}
			observed := start
			observed.Kind, observed.RequestID, observed.ServiceID = "service-result", "observed", admitted.ServiceID
			observed.Revision, observed.Values = 2, map[string]string{"body": tc.live}
			observed.ServiceResult = &ServiceResult{Status: tc.status}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, observed); reply.Error != nil {
					t.Fatal(reply.Error)
				}
			}
			observed.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, observed)
			if outcomes != 1 || reply.Editor == nil || !reply.Editor.Dirty || reply.Editor.Values["body"] != tc.live {
				t.Fatalf("share did not settle once with its live draft: %+v, outcomes %d", reply, outcomes)
			}
			if tc.chainService {
				if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("a continuation admitted another share: %+v", reply)
				}
			} else if reply.Error != nil || reply.Response.Announcement != "Share result observed." {
				t.Fatalf("share result was missing: %+v", reply)
			}
			start.Revision, start.Values = observed.Revision, observed.Values
			if replay := serviceCommand(t, ctx, runtime, start); replay.ServiceID != "" || replay.Response.Service != nil {
				t.Fatalf("settled share was admitted again: %+v", replay)
			}
		})
	}
}
