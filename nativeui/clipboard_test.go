package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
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
		{name: "gtk-legacy", renderer: "gtk"},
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

func TestClipboardReadAndOpenURLRequireExplicitAction(t *testing.T) {
	cases := []struct {
		name    string
		request *ServiceRequest
	}{
		{name: "clipboard-read", request: &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}},
		{name: "open-url", request: &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/docs"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/service-continuation", func(t *testing.T) {
			ctx := context.Background()
			first := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "copied"}}
			hello := serviceHello("gpu", sharing.ClipboardRead, sharing.ClipboardWrite)
			hello.Capabilities[CapabilityClipboard] = SupportAvailable
			hello.Capabilities[CapabilityOpenURL] = SupportAvailable
			hello.Operations[CapabilityOpenURL] = []string{links.OpenOperation}
			runtime, command := serviceFixtureWithHello(t, first, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Service: tc.request}, nil
			}, nil, hello)
			shown := admitService(t, runtime, command)
			command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
			command.ServiceResult = &ServiceResult{Status: EffectCompleted}
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, command)
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("service continuation admitted %s: %+v", tc.name, reply)
			}
		})

		t.Run(tc.name+"/file-drop-continuation-and-drop-record", func(t *testing.T) {
			ctx := context.Background()
			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:          "Drop",
						Text:           "Drop a file",
						FileDropAction: "import",
						Actions:        []Action{{ID: "import", Label: "Open"}},
					}, nil
				},
				Actions: map[string]Handle{
					"import": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
					},
				},
				Files: map[string]FileRespond{
					"import": func(_ context.Context, _ Request, result FileResult) (Result, error) {
						if result.Handle != nil {
							_ = result.Handle.Close()
						}
						return Result{Service: tc.request}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"device": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatalf("file-drop continuation reached %s service handler", tc.name)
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
			hello := &Hello{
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
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{
				Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "drop-1", Action: "import", FileDrop: true, Revision: 1,
			}
			if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil {
				t.Fatalf("drop action failed: %+v", reply)
			}
			cmd.Kind = "complete"
			issued := serviceCommand(t, ctx, runtime, cmd)
			if issued.Error != nil || issued.FileID == "" {
				t.Fatalf("drop did not issue a transfer: %+v", issued)
			}
			dir := t.TempDir()
			defer filebridge.Release(issued.FileID)
			if err := filebridge.BeginImport(issued.FileID, dir, "item.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.FinishImport(issued.FileID); err != nil {
				t.Fatal(err)
			}
			resCmd := Command{
				Kind: "file-result", Connection: connected.Connection, Instance: opened.Instance,
				RequestID: "drop-res-1", FileID: issued.FileID, Revision: 1,
				FileResult: &FileResult{Status: EffectCompleted},
			}
			if reply := serviceCommand(t, ctx, runtime, resCmd); reply.Error != nil {
				t.Fatalf("file-result failed: %+v", reply)
			}
			resCmd.Kind = "complete"
			reply := serviceCommand(t, ctx, runtime, resCmd)
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
				t.Fatalf("file-drop continuation admitted %s: %+v", tc.name, reply)
			}

			// Defense-in-depth: presentService refuses any record carrying dropRevision != nil.
			session := runtime.sessions[opened.Instance]
			rev := session.revision
			session.mu.Lock()
			directReply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: tc.request}}}
			runtime.presentService(ctx, session, &runtimeAction{
				sourceAction: "import",
				dropRevision: &rev,
				response:     Response{Version: 1, Result: Result{Service: tc.request}},
			}, Command{Revision: session.revision}, &directReply)
			session.mu.Unlock()
			if directReply.Error == nil || directReply.Error.Code != "invalid_request" || directReply.ServiceID != "" || directReply.Response.Service != nil {
				t.Fatalf("presentService did not refuse dropRevision record for %s: %+v", tc.name, directReply)
			}
		})
	}
}
