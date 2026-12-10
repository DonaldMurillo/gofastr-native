package nativeui

import (
	"bytes"
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

// The AppKit share fallback settles an observed outcome while the live form is
// invalid. It must still refuse a changed non-form target, and it must not
// extend to other AppKit services.
func TestAppKitShareFallbackKeepsTargetAndScope(t *testing.T) {
	for _, tc := range []struct {
		name       string
		definition ServiceRequest
		capability Capability
		operation  string
		live       map[string]string
		want       string
	}{
		{name: "share with changed target", definition: ServiceRequest{ID: "device", Share: &sharing.Request{Text: "draft at action"}},
			capability: CapabilitySharing, operation: sharing.ShareText,
			live: map[string]string{"body": "", "scope": "archive"}, want: "conflict"},
		{name: "clipboard with invalid live form", definition: ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Text: "draft at action"}},
			capability: CapabilityClipboard, operation: sharing.ClipboardWrite,
			live: map[string]string{"body": "", "scope": "inbox"}, want: "validation"},
		{name: "open URL with invalid live form", definition: ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.com/notes"}},
			capability: CapabilityOpenURL, operation: links.OpenOperation,
			live: map[string]string{"body": "", "scope": "inbox"}, want: "validation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			definition := tc.definition
			outcomes := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Notes", Actions: []Action{{ID: "run", Label: "Run"}},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}}}, nil
				},
				Actions: map[string]Handle{"run": func(context.Context, Request) (Result, error) {
					return Result{Service: &definition}, nil
				}},
				Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
					outcomes++
					return Result{}, nil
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
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, tc.capability: SupportAvailable,
			}, Operations: map[Capability][]string{tc.capability: {tc.operation}}}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "start", Action: "run", Revision: 1, Values: map[string]string{"body": "draft at action", "scope": "inbox"}}
			if reply := serviceCommand(t, ctx, runtime, start); reply.Error != nil {
				t.Fatalf("action: %+v", reply.Error)
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, start)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("service was not admitted: %+v", admitted)
			}
			observed := start
			observed.Kind, observed.RequestID, observed.ServiceID = "service-result", "observed", admitted.ServiceID
			observed.Revision, observed.Values = 2, tc.live
			observed.ServiceResult = &ServiceResult{Status: EffectCompleted}
			reply := serviceCommand(t, ctx, runtime, observed)
			if reply.Error == nil || reply.Error.Code != tc.want || outcomes != 0 {
				t.Fatalf("want %s and no continuation, got %+v (outcomes %d)", tc.want, reply.Error, outcomes)
			}
		})
	}
}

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

func TestAppKitFileShareAdmissionAndSettlement(t *testing.T) {
	payload := []byte("bounded attachment bytes")
	doc := files.Document{Name: "summary.txt", MediaType: "text/plain", Data: payload}
	for _, tc := range []struct {
		name           string
		operations     []string
		text           string
		docs           []files.Document
		live           string
		liveScope      string
		status         EffectStatus
		wantAdmitError string
		wantSettleErr  string
		chainService   bool
	}{
		{
			name:       "files only handoff",
			operations: []string{sharing.ShareText, sharing.ShareFiles},
			docs:       []files.Document{doc},
			live:       "newer draft",
			status:     EffectCompleted,
		},
		{
			name:       "text and files handoff",
			operations: []string{sharing.ShareText, sharing.ShareFiles},
			text:       "Summary note",
			docs:       []files.Document{doc, {Name: "empty.dat", MediaType: "application/octet-stream"}},
			live:       "newer draft",
			status:     EffectCompleted,
		},
		{
			name:       "cancelled with invalid live form falls back to admitted values",
			operations: []string{sharing.ShareFiles},
			docs:       []files.Document{doc},
			live:       "",
			status:     EffectCancelled,
		},
		{
			name:          "changed non-form target still conflicts",
			operations:    []string{sharing.ShareFiles},
			docs:          []files.Document{doc},
			live:          "",
			liveScope:     "archive",
			status:        EffectCompleted,
			wantSettleErr: "conflict",
		},
		{
			name:         "cannot chain file share from continuation",
			operations:   []string{sharing.ShareText, sharing.ShareFiles},
			docs:         []files.Document{doc},
			live:         "newer draft",
			status:       EffectCompleted,
			chainService: true,
		},
		{
			name:           "files refused when only text operation advertised",
			operations:     []string{sharing.ShareText},
			docs:           []files.Document{doc},
			wantAdmitError: "unsupported",
		},
		{
			name:           "text and files refused when only text operation advertised",
			operations:     []string{sharing.ShareText},
			text:           "Caption",
			docs:           []files.Document{doc},
			wantAdmitError: "unsupported",
		},
		{
			name:           "text only refused when only files operation advertised",
			operations:     []string{sharing.ShareFiles},
			text:           "Text only",
			wantAdmitError: "unsupported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const original = "draft at action"
			share := &sharing.Request{Title: "Export", Text: tc.text, Files: tc.docs}
			definition := &ServiceRequest{ID: "share-files", Share: share}
			outcomes := 0
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Notes",
						Actions: []Action{{ID: "share", Label: "Share Files"}},
						Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{"share": func(context.Context, Request) (Result, error) {
					return Result{Service: definition}, nil
				}},
				Services: map[string]ServiceRespond{"share-files": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					outcomes++
					wantBody := tc.live
					if wantBody == "" {
						wantBody = original
					}
					if outcome.Status != tc.status || request.ServiceValues["body"] != original || request.Values["body"] != wantBody ||
						request.Service.Share.Title != share.Title || request.Service.Share.Text != share.Text ||
						len(request.Service.Share.Files) != len(tc.docs) ||
						!bytes.Equal(request.Service.Share.Files[0].Data, payload) {
						t.Fatalf("incorrect file share continuation: %+v, %+v", request, outcome)
					}
					if tc.chainService {
						return Result{Service: definition}, nil
					}
					return Result{Announcement: "File share result observed."}, nil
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
				Minimum: 1, Maximum: 1, Renderer: "appkit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable,
				},
				Operations: map[Capability][]string{CapabilitySharing: tc.operations},
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			if opened.Error != nil || opened.ServiceID != "" {
				t.Fatalf("open: %+v", opened)
			}
			start := Command{
				Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "start", Action: "share", Revision: 1,
				Values: map[string]string{"body": original, "scope": "inbox"},
			}
			for range 2 {
				reply := serviceCommand(t, ctx, runtime, start)
				if reply.Error != nil || reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil {
					t.Fatalf("raw action exposed an unadmitted file share: %+v", reply)
				}
			}
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, start)
			if tc.wantAdmitError != "" {
				if admitted.Error == nil || admitted.Error.Code != tc.wantAdmitError || admitted.ServiceID != "" ||
					admitted.Response == nil || admitted.Response.Service != nil || outcomes != 0 {
					t.Fatalf("expected admission error %q, got %+v", tc.wantAdmitError, admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil ||
				admitted.Response.Service == nil || admitted.Response.Service.Share == nil ||
				len(admitted.Response.Service.Share.Files) != len(tc.docs) ||
				!bytes.Equal(admitted.Response.Service.Share.Files[0].Data, payload) {
				t.Fatalf("missing admitted file share snapshot: %+v", admitted)
			}
			// Replaying complete before settlement returns the active admission.
			again := serviceCommand(t, ctx, runtime, start)
			if again.Error != nil || again.ServiceID != admitted.ServiceID || again.Response == nil || again.Response.Service == nil {
				t.Fatalf("in-flight complete replay lost file share admission: %+v", again)
			}
			scope := tc.liveScope
			if scope == "" {
				scope = "inbox"
			}
			observed := start
			observed.Kind, observed.RequestID, observed.ServiceID = "service-result", "observed", admitted.ServiceID
			observed.Revision, observed.Values = 2, map[string]string{"body": tc.live, "scope": scope}
			observed.ServiceResult = &ServiceResult{Status: tc.status}
			reply := serviceCommand(t, ctx, runtime, observed)
			if tc.wantSettleErr != "" {
				if reply.Error == nil || reply.Error.Code != tc.wantSettleErr || outcomes != 0 {
					t.Fatalf("expected settle error %q, got %+v (outcomes %d)", tc.wantSettleErr, reply.Error, outcomes)
				}
				return
			}
			if reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if dup := serviceCommand(t, ctx, runtime, observed); dup.Error != nil {
				t.Fatal(dup.Error)
			}
			observed.Kind = "complete"
			settled := serviceCommand(t, ctx, runtime, observed)
			if outcomes != 1 || settled.Editor == nil || !settled.Editor.Dirty || settled.Editor.Values["body"] != tc.live {
				t.Fatalf("file share did not settle once with its live draft: %+v, outcomes %d", settled, outcomes)
			}
			if tc.chainService {
				if settled.Error == nil || settled.Error.Code != "unsupported" || settled.ServiceID != "" || settled.Response.Service != nil {
					t.Fatalf("continuation admitted another file share: %+v", settled)
				}
			} else if settled.Error != nil || settled.Response.Announcement != "File share result observed." {
				t.Fatalf("file share result was missing: %+v", settled)
			}
			start.Revision, start.Values = observed.Revision, observed.Values
			if replay := serviceCommand(t, ctx, runtime, start); replay.ServiceID != "" || replay.Response.Service != nil {
				t.Fatalf("settled file share was admitted again: %+v", replay)
			}
		})
	}
}
