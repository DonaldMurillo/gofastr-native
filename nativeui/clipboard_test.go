package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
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

func testClipboardPNGWithCanary(t *testing.T, marker string) *sharing.ClipboardImage {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	if len(raw) < 12 {
		t.Fatal("unexpected PNG fixture length")
	}
	payload := append([]byte("Comment\x00"), []byte(marker)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("tEXt")
	chunk.Write(payload)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))

	out := make([]byte, 0, len(raw)+chunk.Len())
	out = append(out, raw[:len(raw)-12]...)
	out = append(out, chunk.Bytes()...)
	out = append(out, raw[len(raw)-12:]...)
	img := &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: out}
	if err := img.Validate(); err != nil {
		t.Fatalf("canary PNG fixture failed validation: %v", err)
	}
	return img
}

func TestUIKitClipboardImageAdmissionGatingAndPrivacy(t *testing.T) {
	sample := testClipboardPNGWithCanary(t, "uikit-png-canary-bytes")
	encodedCanary := base64.StdEncoding.EncodeToString(sample.Data)
	canaryProbe := encodedCanary[16:40]

	assertNoImageLeak := func(t *testing.T, label string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(canaryProbe)) || bytes.Contains(raw, []byte("uikit-png-canary-bytes")) {
			t.Fatalf("%s leaked clipboard image bytes", label)
		}
	}

	t.Run("admitted read-image and write-image outcomes", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			operation string
			image     *sharing.ClipboardImage
			status    EffectStatus
			conflict  bool
		}{
			{name: "read-image/completed", operation: sharing.ClipboardReadImage, status: EffectCompleted},
			{name: "read-image/cancelled", operation: sharing.ClipboardReadImage, status: EffectCancelled},
			{name: "read-image/denied", operation: sharing.ClipboardReadImage, status: EffectDenied},
			{name: "read-image/unsupported", operation: sharing.ClipboardReadImage, status: EffectUnsupported},
			{name: "read-image/failed", operation: sharing.ClipboardReadImage, status: EffectFailed},
			{name: "write-image/completed", operation: sharing.ClipboardWriteImage, image: sample, status: EffectCompleted},
			{name: "write-image/cancelled", operation: sharing.ClipboardWriteImage, image: sample, status: EffectCancelled},
			{name: "write-image/failed", operation: sharing.ClipboardWriteImage, image: sample, status: EffectFailed},
			{name: "write-image/conflicting-admission", operation: sharing.ClipboardWriteImage, image: sample, conflict: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				var events []TraceEvent
				calls := 0
				definition := &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: tc.operation, Image: tc.image}}
				app, err := New("/", Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{
							Title:   "Clipboard",
							Actions: []Action{{ID: "run", Label: "Run"}},
							Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Value: "saved"}}},
						}, nil
					},
					Actions: map[string]Handle{"run": func(context.Context, Request) (Result, error) {
						return Result{Service: definition}, nil
					}},
					Services: map[string]ServiceRespond{"clip": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
						calls++
						if outcome.Status != tc.status || req.ServiceValues["body"] != "draft-1" || req.Values["body"] != "draft-2" {
							t.Fatalf("unexpected continuation state: req=%+v outcome=%+v", req, outcome)
						}
						if tc.operation == sharing.ClipboardReadImage && tc.status == EffectCompleted {
							if outcome.Clipboard == nil || outcome.Clipboard.Image == nil || !bytes.Equal(outcome.Clipboard.Image.Data, sample.Data) {
								t.Fatalf("read-image continuation did not receive exact PNG bytes: %+v", outcome)
							}
						} else if outcome.Clipboard != nil {
							t.Fatalf("unexpected clipboard payload in outcome: %+v", outcome)
						}
						return Result{Announcement: "Settled."}, nil
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{Observer: func(event TraceEvent) { events = append(events, event) }})
				if err != nil {
					t.Fatal(err)
				}
				hello := &Hello{
					Minimum: 1, Maximum: 1, Renderer: "uikit",
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityClipboard: {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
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
				cmd := Command{Connection: connected.Connection, Instance: opened.Instance, Revision: 1, RequestID: "act-1", Kind: "action", Action: "run", Values: map[string]string{"body": "draft-1"}}
				actionReply := serviceCommand(t, ctx, runtime, cmd)
				if actionReply.Error != nil {
					t.Fatal(actionReply.Error)
				}
				if tc.image != nil {
					if actionReply.Response != nil && actionReply.Response.Service != nil {
						t.Fatal("pre-admission action reply exposed write-image service")
					}
					assertNoImageLeak(t, "pre-admission action reply", actionReply)
					dupAction := serviceCommand(t, ctx, runtime, cmd)
					if dupAction.Error != nil || (dupAction.Response != nil && dupAction.Response.Service != nil) {
						t.Fatalf("replayed pre-admission action exposed write-image service: %+v", dupAction)
					}
					assertNoImageLeak(t, "replayed pre-admission action reply", dupAction)
				}

				cmd.Kind = "complete"
				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-2"}
					refused := serviceCommand(t, ctx, runtime, cmd)
					if refused.Error == nil || refused.Error.Code != "conflict" || refused.ServiceID != "" ||
						refused.Response == nil || refused.Response.Service != nil {
						t.Fatal("changed inputs did not refuse the clipboard service")
					}
					session := runtime.sessions[opened.Instance]
					if session.actions[cmd.RequestID].response.Service != nil || session.service != nil {
						t.Fatal("refused admission retained clipboard service data")
					}
					assertNoImageLeak(t, "refused complete reply", refused)
					cmd.Values = map[string]string{"body": "draft-1"}
					replay := serviceCommand(t, ctx, runtime, cmd)
					if replay.Error == nil || replay.Error.Code != "conflict" || replay.ServiceID != "" ||
						replay.Response == nil || replay.Response.Service != nil {
						t.Fatal("replayed completion changed the refused clipboard service")
					}
					assertNoImageLeak(t, "replayed refused complete reply", replay)
					return
				}
				admitted := serviceCommand(t, ctx, runtime, cmd)
				if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil {
					t.Fatalf("uikit clipboard image operation was not admitted: %+v", admitted)
				}
				if tc.image != nil {
					if admitted.Response.Service.Clipboard == nil || admitted.Response.Service.Clipboard.Image == nil ||
						!bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, sample.Data) {
						t.Fatalf("admitted write-image missing exact PNG bytes: %+v", admitted.Response.Service)
					}
					session := runtime.sessions[opened.Instance]
					if rec := session.actions[cmd.RequestID]; rec != nil && rec.response.Service != nil {
						t.Fatalf("admitted write-image retained Service in session.actions: %+v", rec.response.Service)
					}
				}

				outcome := ServiceResult{Status: tc.status}
				if tc.operation == sharing.ClipboardReadImage && tc.status == EffectCompleted {
					outcome.Clipboard = &sharing.ClipboardResult{Image: sample}
				}
				resCmd := Command{
					Connection: connected.Connection, Instance: opened.Instance, Revision: 2,
					Kind: "service-result", RequestID: "res-1", ServiceID: admitted.ServiceID,
					Values: map[string]string{"body": "draft-2"}, ServiceResult: &outcome,
				}
				resReply := serviceCommand(t, ctx, runtime, resCmd)
				if resReply.Error != nil || calls != 1 {
					t.Fatalf("service-result failed: %+v calls=%d", resReply, calls)
				}
				resCmd.Kind = "complete"
				settled := serviceCommand(t, ctx, runtime, resCmd)
				if settled.Error != nil || settled.Response == nil || settled.Response.Announcement != "Settled." {
					t.Fatalf("complete failed: %+v", settled)
				}
				// Replaying the original action's complete after settlement exposes no service or image bytes.
				replayCmd := cmd
				replayCmd.Revision = 2
				replayed := serviceCommand(t, ctx, runtime, replayCmd)
				if replayed.Error != nil || replayed.ServiceID != "" || (replayed.Response != nil && replayed.Response.Service != nil) {
					t.Fatalf("post-settlement replay exposed service: %+v", replayed)
				}
				assertNoImageLeak(t, "post-settlement replay", replayed)
				assertNoImageLeak(t, "trace events", events)
			})
		}
	})

	t.Run("unadvertised uikit refusal strips image bytes", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			request    sharing.Clipboard
			operations []string
		}{
			{name: "read-image-legacy", request: sharing.Clipboard{Operation: sharing.ClipboardReadImage}},
			{name: "write-image-legacy", request: sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}},
			{name: "read-image-write-only", request: sharing.Clipboard{Operation: sharing.ClipboardReadImage}, operations: []string{sharing.ClipboardWrite}},
			{name: "write-image-write-only", request: sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}, operations: []string{sharing.ClipboardWrite}},
			{name: "read-text-with-image-ops", request: sharing.Clipboard{Operation: sharing.ClipboardRead}, operations: []string{sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				req := tc.request
				definition := &ServiceRequest{ID: "device", Clipboard: &req}
				runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unsupported uikit clipboard operation reached continuation")
					return Result{}, nil
				}, nil, "uikit", tc.operations...)
				command.Kind, command.RequestID, command.Action = "action", "start", "start"
				actionReply := serviceCommand(t, ctx, runtime, command)
				if actionReply.Error != nil {
					t.Fatal(actionReply.Error)
				}
				if req.Image != nil {
					assertNoImageLeak(t, "unsupported pre-admission action reply", actionReply)
				}
				command.Kind = "complete"
				reply := serviceCommand(t, ctx, runtime, command)
				if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
					t.Fatalf("unsupported operation was not rejected: %+v", reply)
				}
				if req.Image != nil {
					session := runtime.sessions[command.Instance]
					rec := session.actions[command.RequestID]
					if rec != nil && rec.response.Service != nil && rec.response.Service.Clipboard != nil && rec.response.Service.Clipboard.Image != nil {
						t.Fatal("unsupported write-image retained image bytes in session.actions")
					}
					assertNoImageLeak(t, "unsupported complete reply", reply)
					// Replaying complete still returns unsupported without retained image bytes.
					replay := serviceCommand(t, ctx, runtime, command)
					if replay.Error == nil || replay.Error.Code != "unsupported" || replay.ServiceID != "" || replay.Response.Service != nil {
						t.Fatalf("replayed unsupported complete changed: %+v", replay)
					}
					assertNoImageLeak(t, "replayed unsupported complete reply", replay)
				}
			})
		}
	})

	t.Run("read-image refused from continuation", func(t *testing.T) {
		ctx := context.Background()
		readCalls := 0
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Clipboard", Text: "Clipboard", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
			},
			Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "first", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "ok"}}}, nil
			}},
			Services: map[string]ServiceRespond{
				"first": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "chained-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}}, nil
				},
				"chained-read": func(context.Context, Request, ServiceResult) (Result, error) {
					readCalls++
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
		conn := serviceCommand(t, ctx, runtime, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityClipboard: {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
				},
			},
		})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
		issued := admitService(t, runtime, Command{Connection: conn.Connection, Instance: opened.Instance, Revision: 1})
		res := Command{
			Connection: conn.Connection, Instance: opened.Instance, Revision: 2,
			Kind: "service-result", RequestID: "res-1", ServiceID: issued.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted},
		}
		if reply := serviceCommand(t, ctx, runtime, res); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		res.Kind = "complete"
		chained := serviceCommand(t, ctx, runtime, res)
		if chained.Error == nil || chained.Error.Code != "invalid_request" || chained.ServiceID != "" || chained.Response.Service != nil || readCalls != 0 {
			t.Fatalf("read-image from continuation was not refused: %+v calls=%d", chained, readCalls)
		}
	})

	t.Run("read-image refused from file drop", func(t *testing.T) {
		ctx := context.Background()
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Drop", Text: "Drop", FileDropAction: "drop", Actions: []Action{{ID: "drop", Label: "Drop"}}}, nil
			},
			Actions: map[string]Handle{"drop": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}}, nil
			}},
			Services: map[string]ServiceRespond{"clip": func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("read-image from file drop reached continuation")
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
		conn := serviceCommand(t, ctx, runtime, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
					CapabilityClipboard: SupportAvailable, CapabilityFiles: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityClipboard: {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
					CapabilityFiles:     {FileStreamOperation, FileDropOperation},
				},
			},
		})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		dropCmd := Command{Connection: conn.Connection, Instance: opened.Instance, Revision: 1, Kind: "action", RequestID: "drop-1", Action: "drop", FileDrop: true}
		dropReply := serviceCommand(t, ctx, runtime, dropCmd)
		if dropReply.Error == nil || dropReply.Error.Code != "validation" {
			t.Fatalf("file drop action returning clipboard service should fail validation: %+v", dropReply)
		}
		// Directly verify presentService refuses any dropRevision record carrying read-image.
		session := runtime.sessions[opened.Instance]
		rev := uint64(1)
		rec := &runtimeAction{
			sourceAction: "drop",
			dropRevision: &rev,
			response:     Response{Version: 1, Service: &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}},
		}
		var reply Reply
		reply.Response = &Response{Version: 1}
		runtime.presentService(ctx, session, rec, Command{Revision: 1}, &reply)
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
			t.Fatalf("presentService did not refuse file-drop read-image: %+v", reply)
		}
	})

	t.Run("chained write-image strips bytes on service-result and replay", func(t *testing.T) {
		ctx := context.Background()
		copyCalls := 0
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Clipboard", Text: "Clipboard", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
			},
			Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "first", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "ok"}}}, nil
			}},
			Services: map[string]ServiceRespond{
				"first": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}}}, nil
				},
				"copy": func(context.Context, Request, ServiceResult) (Result, error) {
					copyCalls++
					return Result{Announcement: "Chained copy settled."}, nil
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
		conn := serviceCommand(t, ctx, runtime, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: "uikit",
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilityClipboard: {sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
				},
			},
		})
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
		issued := admitService(t, runtime, Command{Connection: conn.Connection, Instance: opened.Instance, Revision: 1})

		resCmd := Command{
			Connection: conn.Connection, Instance: opened.Instance, Revision: 2,
			Kind: "service-result", RequestID: "res-1", ServiceID: issued.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted},
		}
		resReply := serviceCommand(t, ctx, runtime, resCmd)
		if resReply.Error != nil || (resReply.Response != nil && resReply.Response.Service != nil) {
			t.Fatalf("service-result exposed chained write-image service: %+v", resReply)
		}
		assertNoImageLeak(t, "service-result reply", resReply)

		dupResReply := serviceCommand(t, ctx, runtime, resCmd)
		if dupResReply.Error != nil || (dupResReply.Response != nil && dupResReply.Response.Service != nil) {
			t.Fatalf("replayed service-result exposed chained write-image service: %+v", dupResReply)
		}
		assertNoImageLeak(t, "replayed service-result reply", dupResReply)

		completeChained := resCmd
		completeChained.Kind = "complete"
		admittedCopy := serviceCommand(t, ctx, runtime, completeChained)
		if admittedCopy.Error != nil || admittedCopy.ServiceID == "" || admittedCopy.Response == nil ||
			admittedCopy.Response.Service == nil || admittedCopy.Response.Service.Clipboard == nil ||
			admittedCopy.Response.Service.Clipboard.Image == nil ||
			!bytes.Equal(admittedCopy.Response.Service.Clipboard.Image.Data, sample.Data) {
			t.Fatalf("chained write-image was not admitted cleanly: %+v", admittedCopy)
		}
		session := runtime.sessions[opened.Instance]
		if rec := session.actions[resCmd.RequestID]; rec != nil && rec.response.Service != nil {
			t.Fatal("admitted chained write-image retained Service in session.actions")
		}

		settleCmd := Command{
			Connection: conn.Connection, Instance: opened.Instance, Revision: 2,
			Kind: "service-result", RequestID: "res-2", ServiceID: admittedCopy.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted},
		}
		if reply := serviceCommand(t, ctx, runtime, settleCmd); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		settleCmd.Kind = "complete"
		settled := serviceCommand(t, ctx, runtime, settleCmd)
		if settled.Error != nil || settled.Response == nil || settled.Response.Announcement != "Chained copy settled." || copyCalls != 1 {
			t.Fatalf("chained write-image settlement failed: %+v copyCalls=%d", settled, copyCalls)
		}
		postDup := serviceCommand(t, ctx, runtime, resCmd)
		postComplete := serviceCommand(t, ctx, runtime, completeChained)
		if postDup.Error != nil || postComplete.Error != nil || postComplete.ServiceID != "" ||
			(postDup.Response != nil && postDup.Response.Service != nil) ||
			(postComplete.Response != nil && postComplete.Response.Service != nil) {
			t.Fatalf("post-settlement replays exposed service: dup=%+v complete=%+v", postDup, postComplete)
		}
		assertNoImageLeak(t, "post-settlement replays", []Reply{postDup, postComplete})
	})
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
