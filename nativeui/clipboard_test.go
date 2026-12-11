package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestClipboardImageRequiresMatchingOperation(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	content := &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
	for _, test := range []struct {
		request    sharing.Clipboard
		advertised string
	}{
		{sharing.Clipboard{Operation: sharing.ClipboardReadImage}, sharing.ClipboardWriteImage},
		{sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}, sharing.ClipboardReadImage},
	} {
		t.Run(test.request.Operation, func(t *testing.T) {
			ctx := context.Background()
			definition := &ServiceRequest{ID: "device", Clipboard: &test.request}
			runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("unsupported clipboard image operation reached the continuation")
				return Result{}, nil
			}, nil, "win32", sharing.ClipboardRead, sharing.ClipboardWrite, test.advertised)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || reply.Error.Code != "unsupported" ||
				reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("unsupported operation was admitted: %+v", reply)
			}
		})
	}
}

func TestClipboardImageResultType(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	content := &sharing.ClipboardResult{Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}}
	read := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
	if err := read.accept(ServiceResult{Status: EffectCompleted, Clipboard: content}); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "text"}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType}}},
		{Status: EffectDenied, Clipboard: content},
	} {
		if read.accept(outcome) == nil {
			t.Fatalf("accepted invalid image read result: %+v", outcome)
		}
	}
	for _, operation := range []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage} {
		request := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: operation}}
		if request.accept(ServiceResult{Status: EffectCompleted, Clipboard: content}) == nil {
			t.Fatalf("accepted image content for %s", operation)
		}
	}
}

func TestClipboardReadRequiresAdvertisedOperation(t *testing.T) {
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	for _, test := range []struct {
		name       string
		renderer   string
		operations []string
	}{
		{name: "android-legacy", renderer: "android"},
		{name: "android-write", renderer: "android", operations: []string{sharing.ClipboardWrite}},
		{renderer: "uikit"},
		{renderer: "webview", operations: []string{sharing.ClipboardWrite}},
		{renderer: "win32", operations: []string{sharing.ClipboardWrite}},
	} {
		name := test.name
		if name == "" {
			name = test.renderer
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			runtime, command := serviceFixtureForRenderer(t, read, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("an unsupported read reached the service continuation")
				return Result{}, nil
			}, nil, test.renderer, test.operations...)
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("read escaped to a write-only host: %+v", reply)
			}
		})
	}
}

func TestClipboardResultValidation(t *testing.T) {
	ctx := context.Background()
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	calls := 0
	runtime, command := serviceFixtureForRenderer(t, read, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
		calls++
		if outcome.Status != EffectCompleted || outcome.Clipboard == nil || outcome.Clipboard.Text != "" {
			t.Fatal("empty text did not reach the continuation")
		}
		return Result{}, nil
	}, nil, "gpu", sharing.ClipboardRead)
	issued := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", issued.ServiceID
	for _, outcome := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: strings.Repeat("é", sharing.MaxTextBytes/2+1)}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "bad\x00text"}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "\xff"}},
		{Status: EffectDenied, Clipboard: &sharing.ClipboardResult{}},
		{Status: EffectFailed, Clipboard: &sharing.ClipboardResult{}},
	} {
		command.ServiceResult = &outcome
		command.Version = ProtocolVersion
		if reply := runtime.Handle(ctx, command); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
			t.Fatal("invalid clipboard result was accepted")
		}
	}
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{}}
	stale := command
	stale.Revision = 0
	if reply := serviceCommand(t, ctx, runtime, stale); reply.Error == nil || reply.Error.Code != "stale" || calls != 0 {
		t.Fatalf("stale clipboard result was accepted: %+v", reply)
	}
	if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 {
		t.Fatalf("empty clipboard result was rejected: %+v", reply)
	}

	write := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{}}
	if err := write.accept(ServiceResult{Status: EffectCompleted}); err != nil || write.accept(*command.ServiceResult) == nil {
		t.Fatal("legacy writes must complete without clipboard content")
	}
	if (ServiceRequest{}).accept(*command.ServiceResult) == nil {
		t.Fatal("an unrelated service accepted clipboard content")
	}
}

func TestClipboardAndOpenURLRequireExplicitAction(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		chained *ServiceRequest
	}{
		{
			name:    "clipboard-read",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
		},
		{
			name:    "clipboard-write",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "replacement"}},
		},
		{
			name:    "clipboard-clear",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite}},
		},
		{
			name:    "legacy-clipboard-write",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Text: "replacement"}},
		},
		{
			name:    "open-url",
			chained: &ServiceRequest{ID: "chained", OpenURL: &links.Open{URL: "https://example.org/help"}},
		},
	}
	for _, tc := range cases {
		t.Run("continuation/"+tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Body", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{
					"start": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "first", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "ok"}}}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"first": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{Service: tc.chained}, nil
					},
					"chained": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("chained continuation service should never run")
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
			hello := serviceCommand(t, ctx, runtime, Command{
				Kind: "hello",
				Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: "gpu",
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable,
						CapabilityEditor:     SupportAvailable,
						CapabilityClipboard:  SupportAvailable,
						CapabilityOpenURL:    SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite},
						CapabilityOpenURL:   {links.OpenOperation},
					},
				},
			})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			if opened.Error != nil || opened.Instance == "" {
				t.Fatalf("open failed: %+v", opened)
			}
			start := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-1", Action: "start", Revision: 1}
			serviceCommand(t, ctx, runtime, start)
			start.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, start)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("first service was not admitted: %+v", admitted)
			}
			settle := Command{
				Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
				RequestID: "res-1", ServiceID: admitted.ServiceID, Revision: 1,
				ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
				t.Fatalf("first service-result failed: %+v", reply)
			}
			settle.Kind = "complete"
			chainedReply := serviceCommand(t, ctx, runtime, settle)
			if chainedReply.Error == nil || chainedReply.Error.Code != "invalid_request" || chainedReply.ServiceID != "" || (chainedReply.Response != nil && chainedReply.Response.Service != nil) {
				t.Fatalf("expected invalid_request for continuation-chained %s, got %+v", tc.name, chainedReply)
			}
		})

		t.Run("file-drop/"+tc.name, func(t *testing.T) {
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:          "Device",
						Text:           "Body",
						FileDropAction: "drop",
						Actions:        []Action{{ID: "drop", Label: "Drop"}},
					}, nil
				},
				Actions: map[string]Handle{
					"drop": func(context.Context, Request) (Result, error) {
						return Result{Service: tc.chained}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"chained": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("file-drop service should never run")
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
			hello := serviceCommand(t, ctx, runtime, Command{
				Kind: "hello",
				Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: "gpu",
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable,
						CapabilityEditor:     SupportAvailable,
						CapabilityFiles:      SupportAvailable,
						CapabilityClipboard:  SupportAvailable,
						CapabilityOpenURL:    SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityFiles:     {FileStreamOperation, FileDropOperation},
						CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite},
						CapabilityOpenURL:   {links.OpenOperation},
					},
				},
			})
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			if opened.Error != nil || opened.Instance == "" {
				t.Fatalf("open failed: %+v", opened)
			}
			drop := Command{
				Kind: "action", Connection: hello.Connection, Instance: opened.Instance,
				RequestID: "drop-1", Action: "drop", Revision: 1, FileDrop: true,
			}
			if reply := serviceCommand(t, ctx, runtime, drop); reply.Error == nil || reply.ServiceID != "" {
				t.Fatalf("expected file-drop action returning %s to be rejected, got %+v", tc.name, reply)
			}
			// Defense-in-depth: presentService refuses any file-drop record (record.dropRevision != nil).
			session := runtime.sessions[opened.Instance]
			rev := session.revision
			session.mu.Lock()
			reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: tc.chained}}}
			runtime.presentService(ctx, session, &runtimeAction{
				sourceAction: "drop",
				dropRevision: &rev,
				response:     Response{Version: 1, Result: Result{Service: tc.chained}},
			}, Command{Revision: session.revision}, &reply)
			session.mu.Unlock()
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" {
				t.Fatalf("presentService did not refuse file-drop %s with invalid_request: %+v", tc.name, reply)
			}
		})
	}
}
