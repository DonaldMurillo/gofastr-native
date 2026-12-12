package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func testClipboardPNG(t *testing.T, width, height int) *sharing.ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardImageRequiresMatchingOperation(t *testing.T) {
	content := testClipboardPNG(t, 2, 2)
	for _, renderer := range []string{"win32", "android"} {
		for _, test := range []struct {
			name       string
			request    sharing.Clipboard
			operations []string
		}{
			{
				name:       "read-image-without-read-image",
				request:    sharing.Clipboard{Operation: sharing.ClipboardReadImage},
				operations: []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage},
			},
			{
				name:       "write-image-without-write-image",
				request:    sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content},
				operations: []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage},
			},
			{
				name:       "read-image-legacy",
				request:    sharing.Clipboard{Operation: sharing.ClipboardReadImage},
				operations: nil,
			},
			{
				name:       "write-image-text-only",
				request:    sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content},
				operations: []string{sharing.ClipboardRead, sharing.ClipboardWrite},
			},
		} {
			t.Run(renderer+"/"+test.name, func(t *testing.T) {
				ctx := context.Background()
				request := test.request
				definition := &ServiceRequest{ID: "device", Clipboard: &request}
				runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unsupported clipboard image operation reached the continuation")
					return Result{}, nil
				}, nil, renderer, test.operations...)
				command.Kind, command.RequestID, command.Action = "action", "start", "start"
				reply := serviceCommand(t, ctx, runtime, command)
				if reply.Error != nil {
					t.Fatal(reply.Error)
				}
				if request.Image != nil && reply.Response != nil && reply.Response.Service != nil {
					t.Fatal("action reply exposed clipboard image bytes before admission")
				}
				command.Kind = "complete"
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || reply.Error.Code != "unsupported" ||
					reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("unsupported operation was admitted: %+v", reply)
				}
				if request.Image != nil {
					session := runtime.sessions[command.Instance]
					rec := session.actions[command.RequestID]
					if rec != nil && rec.response.Service != nil && rec.response.Service.Clipboard != nil && rec.response.Service.Clipboard.Image != nil {
						t.Fatalf("unsupported write-image retained image bytes in action record: %+v", rec.response.Service.Clipboard)
					}
				}
				// Replaying complete after an unsupported write-image still returns unsupported without retaining image bytes.
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || reply.Error.Code != "unsupported" ||
					reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("replayed unsupported operation changed: %+v", reply)
				}
			})
		}
	}
}

func TestAndroidClipboardImageAdmissionAndPrivacy(t *testing.T) {
	ctx := context.Background()
	content := testClipboardPNG(t, 3, 4)
	encoded := base64.StdEncoding.EncodeToString(content.Data)

	t.Run("write-image strips retained bytes and traces", func(t *testing.T) {
		var events []TraceEvent
		calls := 0
		definition := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}}
		app, err := New("/device", Route{
			Path: "/device",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Device", Actions: []Action{{ID: "start", Label: "Start"}},
					Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
			},
			Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: definition}, nil }},
			Services: map[string]ServiceRespond{"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				calls++
				if outcome.Status != EffectCompleted || outcome.Clipboard != nil {
					t.Fatalf("unexpected write-image outcome: %+v", outcome)
				}
				return Result{}, nil
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{Observer: func(event TraceEvent) { events = append(events, event) }})
		if err != nil {
			t.Fatal(err)
		}
		connection := serviceConnectionForRenderer(t, runtime, "android", sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage)
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connection, Route: "/device"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		command := Command{Connection: connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft"}}
		command.Kind, command.RequestID, command.Action = "action", "start", "start"
		actionReply := serviceCommand(t, ctx, runtime, command)
		if actionReply.Error != nil || actionReply.Response == nil || actionReply.Response.Service != nil {
			t.Fatalf("action reply must omit clipboard image bytes before admission: %+v", actionReply)
		}
		command.Kind = "complete"
		admitted := serviceCommand(t, ctx, runtime, command)
		if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
			admitted.Response.Service.Clipboard == nil || admitted.Response.Service.Clipboard.Image == nil ||
			!bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, content.Data) {
			t.Fatalf("admitted write-image missing PNG bytes: %+v", admitted)
		}
		// Admitted write-image clears the retained Service payload from session.actions immediately.
		session := runtime.sessions[opened.Instance]
		if session == nil || session.actions[command.RequestID] == nil {
			t.Fatalf("missing action record for %q", command.RequestID)
		}
		if rec := session.actions[command.RequestID]; rec.response.Service != nil {
			t.Fatalf("admitted write-image retained service payload in action record: %+v", rec.response.Service)
		}
		// Duplicate complete while unresolved still returns the active service definition.
		activeReplay := serviceCommand(t, ctx, runtime, command)
		if activeReplay.Error != nil || activeReplay.ServiceID != admitted.ServiceID || activeReplay.Response.Service == nil {
			t.Fatalf("active complete replay did not return service: %+v", activeReplay)
		}
		// Settle the write-image task.
		settle := command
		settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "done", admitted.ServiceID
		settle.ServiceResult = &ServiceResult{Status: EffectCompleted, Message: "Copied the PNG image to the clipboard."}
		if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil || calls != 1 {
			t.Fatalf("write-image service-result failed: %+v, calls=%d", reply, calls)
		}
		settle.Kind = "complete"
		if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
			t.Fatalf("write-image complete failed: %+v", reply)
		}
		// After settlement, replaying the original action's complete must not retain or resend the PNG bytes.
		settledReplay := serviceCommand(t, ctx, runtime, command)
		if settledReplay.Error != nil || settledReplay.ServiceID != "" || settledReplay.Response.Service != nil {
			t.Fatalf("settled complete replay retained clipboard image bytes: %+v", settledReplay)
		}
		traceJSON, _ := json.Marshal(events)
		if bytes.Contains(traceJSON, []byte(encoded[:16])) {
			t.Fatalf("trace events leaked clipboard image bytes: %s", traceJSON)
		}
	})

	t.Run("read-image outcomes and trace privacy", func(t *testing.T) {
		for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
			t.Run(string(status), func(t *testing.T) {
				var events []TraceEvent
				calls := 0
				read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
				app, err := New("/device", Route{
					Path: "/device",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Device", Actions: []Action{{ID: "start", Label: "Start"}},
							Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
					},
					Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: read}, nil }},
					Services: map[string]ServiceRespond{"device": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
						calls++
						if outcome.Status != status {
							t.Fatalf("status = %q, want %q", outcome.Status, status)
						}
						if status == EffectCompleted {
							if outcome.Clipboard == nil || outcome.Clipboard.Image == nil || !bytes.Equal(outcome.Clipboard.Image.Data, content.Data) {
								t.Fatalf("read-image continuation did not receive PNG bytes: %+v", outcome)
							}
						} else if outcome.Clipboard != nil {
							t.Fatalf("non-completed outcome carried clipboard data: %+v", outcome)
						}
						return Result{}, nil
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{Observer: func(event TraceEvent) { events = append(events, event) }})
				if err != nil {
					t.Fatal(err)
				}
				connection := serviceConnectionForRenderer(t, runtime, "android", sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage)
				opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connection, Route: "/device"})
				if opened.Error != nil {
					t.Fatal(opened.Error)
				}
				command := Command{Connection: connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"body": "draft"}}
				issued := admitService(t, runtime, command)
				command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", issued.ServiceID
				outcome := ServiceResult{Status: status}
				if status == EffectCompleted {
					outcome.Clipboard = &sharing.ClipboardResult{Image: content}
				}
				command.ServiceResult = &outcome
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 {
					t.Fatalf("read-image service-result (%s) failed: %+v, calls=%d", status, reply, calls)
				}
				command.Kind = "complete"
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil {
					t.Fatalf("read-image complete (%s) failed: %+v", status, reply)
				}
				traceJSON, _ := json.Marshal(events)
				if bytes.Contains(traceJSON, []byte(encoded[:16])) {
					t.Fatalf("trace events leaked clipboard image bytes: %s", traceJSON)
				}
			})
		}
	})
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
