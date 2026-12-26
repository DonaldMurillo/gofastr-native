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

func assertNoClipboardLeak(t *testing.T, docs []files.Document, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil || strings.Contains(string(raw), docs[0].Name) || strings.Contains(string(raw), base64.StdEncoding.EncodeToString(docs[0].Data)) {
		t.Fatal("private clipboard data escaped")
	}
}

func TestClipboardFilesRequireExplicitSupport(t *testing.T) {
	for _, req := range []sharing.Clipboard{{Operation: sharing.ClipboardReadFiles}, {Operation: sharing.ClipboardWriteFiles, Files: clipboardDocuments()}} {
		other := sharing.ClipboardReadFiles
		if req.IsRead() {
			other = sharing.ClipboardWriteFiles
		}
		for _, renderer := range []string{"win32", "appkit", "uikit", "webview"} {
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
					rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("unavailable operation reached continuation")
						return Result{}, nil
					}, nil, hello)
					cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
					if got := serviceCommand(t, t.Context(), rt, cmd); got.Error != nil || got.Response.Service != nil {
						t.Fatalf("action failed or exposed files before admission: %+v", got)
					}
					cmd.Kind = "complete"
					for range 2 {
						assertRefusedCode(t, serviceCommand(t, t.Context(), rt, cmd), "unsupported", "clipboard files")
						if rt.sessions[cmd.Instance].actions[cmd.RequestID].response.Service != nil {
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
	for _, renderer := range []string{"win32", "appkit", "uikit"} {
		for _, req := range []sharing.Clipboard{{Operation: sharing.ClipboardReadFiles}, {Operation: sharing.ClipboardWriteFiles, Files: docs}} {
			t.Run(renderer+"/"+req.Operation, func(t *testing.T) {
				hello := serviceHello(renderer, req.Operation)
				hello.Capabilities[CapabilityClipboard] = SupportAvailable
				calls, expected := 0, ServiceResult{Status: EffectCompleted}
				if req.IsRead() {
					expected.Clipboard = &sharing.ClipboardResult{Files: docs}
				}
				rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(_ context.Context, source Request, outcome ServiceResult) (Result, error) {
					calls++
					if !reflect.DeepEqual(outcome, expected) || !reflect.DeepEqual(source.Service.Clipboard, &req) {
						t.Fatal("settled clipboard content changed")
					}
					return Result{}, nil
				}, nil, hello)
				var traces []TraceEvent
				rt.options.Observer = func(e TraceEvent) { traces = append(traces, e) }
				cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
				for range 2 {
					reply := serviceCommand(t, t.Context(), rt, cmd)
					if reply.Error != nil {
						t.Fatal(reply.Error)
					}
					assertNoClipboardLeak(t, docs, reply)
				}
				cmd.Kind = "complete"
				issued := serviceCommand(t, t.Context(), rt, cmd)
				if issued.Error != nil || issued.ServiceID == "" || !reflect.DeepEqual(issued.Response.Service.Clipboard, &req) {
					t.Fatalf("clipboard operation not admitted: %v", issued.Error)
				}
				assertNoClipboardLeak(t, docs, rt.sessions[cmd.Instance].actions[cmd.RequestID].response)
				done := cmd
				done.Kind, done.RequestID, done.ServiceID = "service-result", "done", issued.ServiceID
				content := &sharing.ClipboardResult{Files: docs}
				var invalid []ServiceResult
				for _, status := range []EffectStatus{EffectDenied, EffectCancelled, EffectFailed, EffectUnsupported} {
					invalid = append(invalid, ServiceResult{Status: status, Clipboard: content})
				}
				if req.IsRead() {
					for _, bad := range []*sharing.ClipboardResult{nil, {Text: "text"}, {Image: testClipboardPNG(t, 1, 1)}, {Files: []files.Document{{Name: "../bad", MediaType: "text/plain", Data: docs[0].Data}}}} {
						invalid = append(invalid, ServiceResult{Status: EffectCompleted, Clipboard: bad})
					}
				} else {
					invalid = append(invalid, ServiceResult{Status: EffectCompleted, Clipboard: content})
				}
				for _, outcome := range invalid {
					done.ServiceResult = &outcome
					reply := serviceCommand(t, t.Context(), rt, done)
					if reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
						t.Fatalf("invalid outcome accepted: %+v", reply)
					}
					assertNoClipboardLeak(t, docs, reply)
				}
				done.ServiceResult = &expected
				for _, kind := range []string{"service-result", "service-result", "complete"} {
					done.Kind = kind
					reply := serviceCommand(t, t.Context(), rt, done)
					if reply.Error != nil || calls != 1 {
						t.Fatalf("wrong settlement: %v, calls %d", reply.Error, calls)
					}
					assertNoClipboardLeak(t, docs, reply)
				}
				assertNoClipboardLeak(t, docs, serviceCommand(t, t.Context(), rt, cmd))
				assertNoClipboardLeak(t, docs, traces)
			})
		}
	}
}

func TestUIKitClipboardFilesRefuseContinuationsFileDropsAndWebView(t *testing.T) {
	docs := clipboardDocuments()
	for _, req := range []sharing.Clipboard{{Operation: sharing.ClipboardReadFiles}, {Operation: sharing.ClipboardWriteFiles, Files: docs}} {
		t.Run("webview-refuses/"+req.Operation, func(t *testing.T) {
			hello := serviceHello("webview", sharing.ClipboardWrite)
			hello.Capabilities[CapabilityClipboard] = SupportAvailable
			rt, cmd := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("webview clipboard file request reached continuation")
				return Result{}, nil
			}, nil, hello)
			cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
			if r := serviceCommand(t, t.Context(), rt, cmd); r.Error != nil || r.Response.Service != nil {
				t.Fatalf("webview action failed or exposed files: %+v", r)
			}
			cmd.Kind = "complete"
			r := serviceCommand(t, t.Context(), rt, cmd)
			assertRefusedCode(t, r, "unsupported", "webview clipboard files")
			assertNoClipboardLeak(t, docs, r)
		})

		t.Run("uikit-refuses-continuation/"+req.Operation, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Files", Text: "Body", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "first", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "ok"}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"first": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "chained", Clipboard: &req}}, nil
					},
					"chained": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("chained clipboard file continuation should never run")
						return Result{}, nil
					},
				},
			}
			rt, conn, inst := openClipApp(t, route, RuntimeOptions{}, &Hello{
				Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable},
				Operations:   map[Capability][]string{CapabilityClipboard: {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles}},
			})
			issued := runFileAction(t, rt, conn, inst, "act-1", "start")
			if issued.Error != nil || issued.ServiceID == "" {
				t.Fatalf("first service not admitted: %+v", issued)
			}
			done := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "res-1", ServiceID: issued.ServiceID, Revision: 1, ServiceResult: &ServiceResult{Status: EffectCompleted}}
			if r := serviceCommand(t, t.Context(), rt, done); r.Error != nil || r.Response.Service != nil {
				t.Fatalf("chained clipboard files leaked before complete: %+v", r)
			}
			done.Kind = "complete"
			chainedReply := serviceCommand(t, t.Context(), rt, done)
			assertRefusedCode(t, chainedReply, "invalid_request", "chained clipboard files")
			assertNoClipboardLeak(t, docs, chainedReply)
		})
	}
}
