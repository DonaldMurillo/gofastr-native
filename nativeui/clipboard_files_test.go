package nativeui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func clipboardDocuments() []files.Document {
	return []files.Document{{Name: "private-clipboard.txt", MediaType: "text/plain", Data: []byte("private clipboard content")}}
}

func TestClipboardFilesRequireExplicitSupport(t *testing.T) {
	for _, req := range []sharing.Clipboard{
		{Operation: sharing.ClipboardReadFiles},
		{Operation: sharing.ClipboardWriteFiles, Files: clipboardDocuments()},
	} {
		other := sharing.ClipboardReadFiles
		if req.IsRead() {
			other = sharing.ClipboardWriteFiles
		}
		for _, renderer := range []string{"win32", "appkit"} {
			for _, tc := range []struct {
				name       string
				support    Support
				operations []string
			}{
				{"unavailable", SupportUnavailable, nil},
				{"legacy", SupportAvailable, nil},
				{"wrong operation", SupportAvailable, []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, other}},
				{"fallback", SupportFallback, []string{req.Operation}},
			} {
				t.Run(renderer+"/"+req.Operation+"/"+tc.name, func(t *testing.T) {
					hello := serviceHello(renderer, tc.operations...)
					hello.Capabilities[CapabilityClipboard] = tc.support
					runtime, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("unavailable operation reached continuation")
						return Result{}, nil
					}, nil, hello)
					cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
					if got := serviceCommand(t, t.Context(), runtime, cmd); got.Error != nil || got.Response.Service != nil {
						t.Fatalf("action failed or exposed files before admission: %+v", got)
					}
					cmd.Kind = "complete"
					for range 2 {
						got := serviceCommand(t, t.Context(), runtime, cmd)
						if got.Error == nil || got.Error.Code != "unsupported" || got.ServiceID != "" || got.Response.Service != nil {
							t.Fatalf("unsupported operation admitted: %+v", got)
						}
						if runtime.sessions[cmd.Instance].actions[cmd.RequestID].response.Service != nil {
							t.Fatal("refusal retained files")
						}
					}
				})
			}
		}
	}
}

func TestClipboardFileSettlementAndPrivacy(t *testing.T) {
	docs := clipboardDocuments()
	for _, renderer := range []string{"win32", "appkit"} {
		for _, req := range []sharing.Clipboard{
			{Operation: sharing.ClipboardReadFiles},
			{Operation: sharing.ClipboardWriteFiles, Files: docs},
		} {
			t.Run(renderer+"/"+req.Operation, func(t *testing.T) {
				hello := serviceHello(renderer, req.Operation)
				hello.Capabilities[CapabilityClipboard] = SupportAvailable
				calls := 0
				expected := ServiceResult{Status: EffectCompleted}
				if req.IsRead() {
					expected.Clipboard = &sharing.ClipboardResult{Files: docs}
				}
				runtime, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(_ context.Context, source Request, outcome ServiceResult) (Result, error) {
					calls++
					if !reflect.DeepEqual(outcome, expected) || !reflect.DeepEqual(source.Service.Clipboard, &req) {
						t.Fatal("settled clipboard content changed")
					}
					return Result{}, nil
				}, nil, hello)
				var traces []TraceEvent
				runtime.options.Observer = func(event TraceEvent) { traces = append(traces, event) }
				checkPrivate := func(value any) {
					t.Helper()
					raw, err := json.Marshal(value)
					if err != nil || strings.Contains(string(raw), docs[0].Name) || strings.Contains(string(raw), base64.StdEncoding.EncodeToString(docs[0].Data)) {
						t.Fatal("private clipboard data escaped")
					}
				}
				cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
				for range 2 {
					reply := serviceCommand(t, t.Context(), runtime, cmd)
					if reply.Error != nil {
						t.Fatal(reply.Error)
					}
					checkPrivate(reply)
				}
				cmd.Kind = "complete"
				issued := serviceCommand(t, t.Context(), runtime, cmd)
				if issued.Error != nil || issued.ServiceID == "" || !reflect.DeepEqual(issued.Response.Service.Clipboard, &req) {
					t.Fatalf("clipboard operation not admitted: %v", issued.Error)
				}
				checkPrivate(runtime.sessions[cmd.Instance].actions[cmd.RequestID].response)
				done := cmd
				done.Kind, done.RequestID, done.ServiceID = "service-result", "done", issued.ServiceID
				content := &sharing.ClipboardResult{Files: docs}
				var invalid []ServiceResult
				for _, status := range []EffectStatus{EffectDenied, EffectCancelled, EffectFailed, EffectUnsupported} {
					invalid = append(invalid, ServiceResult{Status: status, Clipboard: content})
				}
				if req.IsRead() {
					for _, bad := range []*sharing.ClipboardResult{
						nil, {Text: "text"}, {Image: testClipboardPNG(t, 1, 1)},
						{Files: []files.Document{{Name: "../bad", MediaType: "text/plain", Data: docs[0].Data}}},
					} {
						invalid = append(invalid, ServiceResult{Status: EffectCompleted, Clipboard: bad})
					}
				} else {
					invalid = append(invalid, ServiceResult{Status: EffectCompleted, Clipboard: content})
				}
				for _, outcome := range invalid {
					done.ServiceResult = &outcome
					reply := serviceCommand(t, t.Context(), runtime, done)
					if reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
						t.Fatalf("invalid outcome accepted: %+v", reply)
					}
					checkPrivate(reply)
				}
				done.ServiceResult = &expected
				for _, kind := range []string{"service-result", "service-result", "complete"} {
					done.Kind = kind
					reply := serviceCommand(t, t.Context(), runtime, done)
					if reply.Error != nil || calls != 1 {
						t.Fatalf("wrong settlement: %v, calls %d", reply.Error, calls)
					}
					checkPrivate(reply)
				}
				checkPrivate(serviceCommand(t, t.Context(), runtime, cmd))
				checkPrivate(traces)
			})
		}
	}
}
