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
	"sync"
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
	// Insert a valid tEXt chunk immediately before IEND (the final 12 bytes).
	if len(raw) < 12 {
		t.Fatal("unexpected PNG fixture length")
	}
	payload := append([]byte("Comment\x00"), []byte(marker)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("tEXt")
	chunk.Write(payload)
	crc := crc32.ChecksumIEEE(chunk.Bytes()[4:])
	_ = binary.Write(&chunk, binary.BigEndian, crc)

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

func TestAppKitClipboardImageAdmissionAndGating(t *testing.T) {
	sample := testClipboardPNGWithCanary(t, "appkit-png-fixture")
	t.Run("admitted read-image and write-image", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			operation string
			image     *sharing.ClipboardImage
			result    *sharing.ClipboardResult
		}{
			{
				name:      "read-image",
				operation: sharing.ClipboardReadImage,
				result:    &sharing.ClipboardResult{Image: sample},
			},
			{
				name:      "write-image",
				operation: sharing.ClipboardWriteImage,
				image:     sample,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				const original = "draft at action"
				const newer = "newer live draft"
				definition := &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: tc.operation, Image: tc.image}}
				calls := 0
				app, err := New("/", Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{
							Title:   "Clipboard",
							Actions: []Action{{ID: "run", Label: "Run"}},
							Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}},
						}, nil
					},
					Actions: map[string]Handle{"run": func(context.Context, Request) (Result, error) {
						return Result{Service: definition}, nil
					}},
					Services: map[string]ServiceRespond{"clip": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
						calls++
						if outcome.Status != EffectCompleted || req.ServiceValues["body"] != original || req.Values["body"] != newer {
							t.Fatalf("unexpected continuation state: req=%+v outcome=%+v", req, outcome)
						}
						if tc.operation == sharing.ClipboardReadImage {
							if outcome.Clipboard == nil || outcome.Clipboard.Image == nil || !bytes.Equal(outcome.Clipboard.Image.Data, sample.Data) {
								t.Fatalf("read-image continuation did not receive exact PNG bytes: %+v", outcome)
							}
						} else if outcome.Clipboard != nil {
							t.Fatalf("write-image continuation received unexpected clipboard content: %+v", outcome)
						}
						return Result{Announcement: "Clipboard image settled."}, nil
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
						CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
					},
				}
				connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
				opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
				start := Command{
					Kind: "action", Connection: connected.Connection, Instance: opened.Instance,
					RequestID: "start", Action: "run", Revision: 1, Values: map[string]string{"body": original},
				}
				acted := serviceCommand(t, ctx, runtime, start)
				if acted.Error != nil || acted.ServiceID != "" {
					t.Fatalf("action failed or admitted early: %+v", acted)
				}
				if tc.operation == sharing.ClipboardWriteImage && acted.Response != nil && acted.Response.Service != nil {
					t.Fatalf("raw action exposed unadmitted image bytes: %+v", acted.Response.Service)
				}
				start.Kind = "complete"
				admitted := serviceCommand(t, ctx, runtime, start)
				if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil {
					t.Fatalf("appkit %s was not admitted: %+v", tc.operation, admitted)
				}
				if tc.operation == sharing.ClipboardWriteImage && !bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, sample.Data) {
					t.Fatalf("admitted write-image payload mismatch")
				}
				// In-flight complete replay keeps the active admission.
				again := serviceCommand(t, ctx, runtime, start)
				if again.Error != nil || again.ServiceID != admitted.ServiceID || again.Response == nil || again.Response.Service == nil {
					t.Fatalf("in-flight replay lost admission: %+v", again)
				}
				// Invalid live form must still fail validation (AppKit share fallback does not apply to clipboard).
				invalidForm := Command{
					Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
					RequestID: "bad-form", ServiceID: admitted.ServiceID, Revision: 2,
					Values:        map[string]string{"body": ""},
					ServiceResult: &ServiceResult{Status: EffectCompleted, Clipboard: tc.result},
				}
				if reply := serviceCommand(t, ctx, runtime, invalidForm); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("invalid live form was accepted on appkit %s: %+v", tc.operation, reply)
				}
				// Valid live form settles cleanly.
				observed := invalidForm
				observed.RequestID, observed.Values = "observed", map[string]string{"body": newer}
				if reply := serviceCommand(t, ctx, runtime, observed); reply.Error != nil {
					t.Fatalf("service-result failed: %+v", reply.Error)
				}
				observed.Kind = "complete"
				settled := serviceCommand(t, ctx, runtime, observed)
				if settled.Error != nil || calls != 1 || settled.Editor == nil || !settled.Editor.Dirty || settled.Editor.Values["body"] != newer {
					t.Fatalf("settlement failed: %+v calls=%d", settled, calls)
				}
				// Post-settlement replay of action or complete does not re-admit or expose image bytes.
				start.Revision, start.Values = observed.Revision, observed.Values
				if replay := serviceCommand(t, ctx, runtime, start); replay.ServiceID != "" || replay.Response.Service != nil {
					t.Fatalf("post-settlement complete replay exposed service: %+v", replay)
				}
				start.Kind = "action"
				start.Revision, start.Values = 1, map[string]string{"body": original}
				if replay := serviceCommand(t, ctx, runtime, start); tc.operation == sharing.ClipboardWriteImage && replay.Response != nil && replay.Response.Service != nil {
					t.Fatalf("post-settlement action replay retained binary image service: %+v", replay.Response.Service)
				}
			})
		}
	})

	t.Run("refused when unadvertised on appkit", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			request    sharing.Clipboard
			operations []string
		}{
			{
				name:       "read-image without read-image",
				request:    sharing.Clipboard{Operation: sharing.ClipboardReadImage},
				operations: []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage},
			},
			{
				name:       "write-image without write-image",
				request:    sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample},
				operations: []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage},
			},
			{
				name:       "read-image with no operations",
				request:    sharing.Clipboard{Operation: sharing.ClipboardReadImage},
				operations: nil,
			},
			{
				name:       "write-image with no operations",
				request:    sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample},
				operations: nil,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				definition := &ServiceRequest{ID: "device", Clipboard: &tc.request}
				runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unadvertised appkit image clipboard reached continuation")
					return Result{}, nil
				}, nil, "appkit", tc.operations...)
				command.Kind, command.RequestID, command.Action = "action", "start", "start"
				acted := serviceCommand(t, ctx, runtime, command)
				if acted.Error != nil {
					t.Fatal(acted.Error)
				}
				if tc.request.Operation == sharing.ClipboardWriteImage && acted.Response != nil && acted.Response.Service != nil {
					t.Fatalf("raw action exposed unadmitted image write: %+v", acted.Response.Service)
				}
				command.Kind = "complete"
				for range 2 {
					reply := serviceCommand(t, ctx, runtime, command)
					if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response.Service != nil {
						t.Fatalf("unadvertised %s was not refused cleanly: %+v", tc.request.Operation, reply)
					}
				}
			})
		}
	})
}

func TestAppKitClipboardImageStrippedFromTracesErrorsAndReplay(t *testing.T) {
	ctx := t.Context()
	const canary = "PNG_CANARY_SECRET_MARKER_98765"
	img := testClipboardPNGWithCanary(t, canary)
	b64Canary := base64.StdEncoding.EncodeToString([]byte(canary))

	var mu sync.Mutex
	var traces []TraceEvent
	var inspected []string
	var runtime *Runtime
	var err error

	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Clipboard",
				Text:  "Image clipboard test screen.",
				Actions: []Action{
					{ID: "copy", Label: "Copy Image"},
					{ID: "read", Label: "Read Image"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"copy": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}}, nil
			},
			"read": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"copy": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Copied image."}, nil
			},
			"read": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Read image."}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err = NewRuntime(app, RuntimeOptions{Observer: func(event TraceEvent) {
		snap, _ := json.Marshal(runtime.Inspect())
		mu.Lock()
		traces = append(traces, event.Clone())
		inspected = append(inspected, string(snap))
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	hello := &Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
		},
	}
	connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
	if connected.Error != nil {
		t.Fatalf("hello: %+v", connected.Error)
	}
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}

	// 1. Write image lifecycle + replay check.
	copyCmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "copy-1", Action: "copy", Revision: 1}
	copyActionReply := serviceCommand(t, ctx, runtime, copyCmd)
	if copyActionReply.Error != nil {
		t.Fatalf("copy action: %+v", copyActionReply.Error)
	}
	copyActionJSON, _ := json.Marshal(copyActionReply)
	copyCmd.Kind = "complete"
	copyAdmitted := serviceCommand(t, ctx, runtime, copyCmd)
	if copyAdmitted.Error != nil || copyAdmitted.ServiceID == "" {
		t.Fatalf("copy admit: %+v", copyAdmitted)
	}
	copyResult := Command{
		Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
		RequestID: "copy-res-1", ServiceID: copyAdmitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{Status: EffectCompleted},
	}
	if reply := serviceCommand(t, ctx, runtime, copyResult); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	copyResult.Kind = "complete"
	if reply := serviceCommand(t, ctx, runtime, copyResult); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	// Replaying copy action and complete after settlement must not leak binary image bytes.
	copyReplayComplete := serviceCommand(t, ctx, runtime, copyCmd)
	copyCmd.Kind = "action"
	copyReplayAction := serviceCommand(t, ctx, runtime, copyCmd)
	replayJSON, _ := json.Marshal([]Reply{copyReplayComplete, copyReplayAction})

	// 2. Read image lifecycle with invalid error case + valid PNG read.
	readCmd := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "read-1", Action: "read", Revision: 1}
	if reply := serviceCommand(t, ctx, runtime, readCmd); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	readCmd.Kind = "complete"
	readAdmitted := serviceCommand(t, ctx, runtime, readCmd)
	if readAdmitted.Error != nil || readAdmitted.ServiceID == "" {
		t.Fatalf("read admit: %+v", readAdmitted)
	}
	// Send corrupt bytes containing the canary; error reply must not echo it.
	badRes := Command{
		Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
		RequestID: "read-bad", ServiceID: readAdmitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{
			Status:    EffectCompleted,
			Clipboard: &sharing.ClipboardResult{Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: []byte(canary)}},
		},
	}
	badReply := serviceCommand(t, ctx, runtime, badRes)
	if badReply.Error == nil || badReply.Error.Code != "validation" {
		t.Fatalf("corrupt image result was accepted: %+v", badReply)
	}
	badReplyJSON, _ := json.Marshal(badReply)

	// Send valid canary PNG and settle.
	goodRes := badRes
	goodRes.RequestID = "read-ok"
	goodRes.ServiceResult = &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: img}}
	goodReply := serviceCommand(t, ctx, runtime, goodRes)
	if goodReply.Error != nil {
		t.Fatal(goodReply.Error)
	}
	goodRes.Kind = "complete"
	settledRead := serviceCommand(t, ctx, runtime, goodRes)
	if settledRead.Error != nil {
		t.Fatal(settledRead.Error)
	}
	// Replay service-result and complete must not leak the read image bytes.
	goodRes.Kind = "service-result"
	readReplayResult := serviceCommand(t, ctx, runtime, goodRes)
	goodRes.Kind = "complete"
	readReplayComplete := serviceCommand(t, ctx, runtime, goodRes)
	readReplayJSON, _ := json.Marshal([]Reply{goodReply, settledRead, readReplayResult, readReplayComplete})

	mu.Lock()
	tracesJSON, _ := json.Marshal(traces)
	inspectedJoined := strings.Join(inspected, "\n")
	mu.Unlock()

	for name, blob := range map[string]string{
		"action reply":      string(copyActionJSON),
		"write replay":      string(replayJSON),
		"validation error":  string(badReplyJSON),
		"read replay":       string(readReplayJSON),
		"trace events":      string(tracesJSON),
		"inspect snapshots": inspectedJoined,
	} {
		if strings.Contains(blob, canary) || strings.Contains(blob, b64Canary[:12]) {
			t.Errorf("%s leaked clipboard PNG canary bytes", name)
		}
	}
}

func TestClipboardImageRetainedRecordAndChainedServiceResultStripping(t *testing.T) {
	const canary = "PNG_CHAINED_CANARY_MARKER_54321"
	img := testClipboardPNGWithCanary(t, canary)
	b64Canary := base64.StdEncoding.EncodeToString([]byte(canary))
	assertNoCanary := func(t *testing.T, label string, value any) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		blob := string(raw)
		if strings.Contains(blob, canary) || strings.Contains(blob, b64Canary[:12]) {
			t.Fatalf("%s leaked clipboard PNG canary bytes", label)
		}
	}

	t.Run("admitted write-image clears retained action record", func(t *testing.T) {
		ctx := t.Context()
		definition := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}
		runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Announcement: "Copied."}, nil
		}, nil, "appkit", sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage)

		command.Kind, command.RequestID, command.Action = "action", "write-admit", "start"
		acted := serviceCommand(t, ctx, runtime, command)
		if acted.Error != nil || acted.Response == nil || acted.Response.Service != nil {
			t.Fatalf("raw action failed or exposed unadmitted write-image: %+v", acted)
		}
		assertNoCanary(t, "raw action reply", acted)

		command.Kind = "complete"
		admitted := serviceCommand(t, ctx, runtime, command)
		if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil ||
			admitted.Response.Service.Clipboard == nil || admitted.Response.Service.Clipboard.Image == nil ||
			!bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, img.Data) {
			t.Fatalf("admitted write-image did not deliver expected PNG: %+v", admitted)
		}

		// Immediately after admission, the retained action record must not hold the image service.
		session := runtime.sessions[command.Instance]
		if session == nil {
			t.Fatal("missing runtime session")
		}
		record := session.actions[command.RequestID]
		if record == nil {
			t.Fatal("missing retained action record")
		}
		if record.response.Service != nil {
			t.Fatalf("retained action record still holds clipboard image service after admission: %+v", record.response.Service)
		}
	})

	t.Run("unsupported write-image refusal clears retained clipboard image", func(t *testing.T) {
		ctx := t.Context()
		definition := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}
		runtime, command := serviceFixtureForRenderer(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
			t.Fatal("unsupported write-image reached continuation")
			return Result{}, nil
		}, nil, "appkit", sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage)

		command.Kind, command.RequestID, command.Action = "action", "write-refused", "start"
		acted := serviceCommand(t, ctx, runtime, command)
		if acted.Error != nil || acted.Response == nil || acted.Response.Service != nil {
			t.Fatalf("raw action failed or exposed unadmitted write-image: %+v", acted)
		}

		command.Kind = "complete"
		refused := serviceCommand(t, ctx, runtime, command)
		if refused.Error == nil || refused.Error.Code != "unsupported" || refused.ServiceID != "" || refused.Response == nil || refused.Response.Service != nil {
			t.Fatalf("unsupported write-image was not refused cleanly: %+v", refused)
		}
		assertNoCanary(t, "unsupported write-image reply", refused)

		session := runtime.sessions[command.Instance]
		if session == nil {
			t.Fatal("missing runtime session")
		}
		record := session.actions[command.RequestID]
		if record == nil {
			t.Fatal("missing retained action record")
		}
		if record.response.Service != nil && record.response.Service.Clipboard != nil && record.response.Service.Clipboard.Image != nil {
			t.Fatalf("unsupported write-image refusal left binary image bytes in retained action record")
		}
	})

	t.Run("chained write-image from service-result strips bytes on first reply, duplicate replay, and settlement", func(t *testing.T) {
		ctx := t.Context()
		readCalls := 0
		copyCalls := 0
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:   "Chained Clipboard",
					Text:    "Chained clipboard image test screen.",
					Actions: []Action{{ID: "start", Label: "Read then Copy"}},
				}, nil
			},
			Actions: map[string]Handle{
				"start": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"read": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					readCalls++
					if outcome.Status != EffectCompleted || outcome.Clipboard == nil || outcome.Clipboard.Image == nil {
						t.Fatalf("unexpected read-image outcome: %+v", outcome)
					}
					return Result{
						Service: &ServiceRequest{
							ID:        "copy",
							Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img},
						},
					}, nil
				},
				"copy": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					copyCalls++
					if outcome.Status != EffectCompleted {
						t.Fatalf("unexpected write-image outcome: %+v", outcome)
					}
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
		hello := &Hello{
			Minimum: 1, Maximum: 1, Renderer: "appkit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityClipboard: {sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage},
			},
		}
		connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
		if connected.Error != nil {
			t.Fatalf("hello failed: %+v", connected.Error)
		}
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/"})
		if opened.Error != nil {
			t.Fatalf("open failed: %+v", opened.Error)
		}

		// Admit the initial read-image service.
		start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "start", Action: "start", Revision: 1}
		if reply := serviceCommand(t, ctx, runtime, start); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		start.Kind = "complete"
		readAdmitted := serviceCommand(t, ctx, runtime, start)
		if readAdmitted.Error != nil || readAdmitted.ServiceID == "" {
			t.Fatalf("read-image admission failed: %+v", readAdmitted)
		}

		// 1. First service-result reply (continuation settles and chains write-image):
		//    must strip binary image bytes before complete admits the follow-up.
		chainedResult := Command{
			Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
			RequestID: "res-1", ServiceID: readAdmitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: img}},
		}
		firstReply := serviceCommand(t, ctx, runtime, chainedResult)
		if firstReply.Error != nil || firstReply.ServiceID != "" || firstReply.Response == nil || firstReply.Response.Service != nil {
			t.Fatalf("first service-result reply exposed chained write-image service: %+v", firstReply)
		}
		assertNoCanary(t, "first service-result reply", firstReply)
		if readCalls != 1 {
			t.Fatalf("expected 1 read continuation call, got %d", readCalls)
		}

		// 2. Duplicate service-result replay BEFORE complete:
		//    must also strip binary image bytes from the cached record response.
		dupReply := serviceCommand(t, ctx, runtime, chainedResult)
		if dupReply.Error != nil || dupReply.ServiceID != "" || dupReply.Response == nil || dupReply.Response.Service != nil {
			t.Fatalf("duplicate service-result replay exposed chained write-image service: %+v", dupReply)
		}
		assertNoCanary(t, "duplicate service-result replay", dupReply)
		if readCalls != 1 {
			t.Fatalf("duplicate service-result re-invoked continuation: calls=%d", readCalls)
		}

		// 3. Complete res-1 to admit the chained write-image; verify retained record is cleared.
		completeChained := chainedResult
		completeChained.Kind = "complete"
		copyAdmitted := serviceCommand(t, ctx, runtime, completeChained)
		if copyAdmitted.Error != nil || copyAdmitted.ServiceID == "" || copyAdmitted.Response == nil || copyAdmitted.Response.Service == nil ||
			copyAdmitted.Response.Service.Clipboard == nil || copyAdmitted.Response.Service.Clipboard.Image == nil ||
			!bytes.Equal(copyAdmitted.Response.Service.Clipboard.Image.Data, img.Data) {
			t.Fatalf("chained write-image was not admitted cleanly: %+v", copyAdmitted)
		}
		if record := runtime.sessions[opened.Instance].actions["res-1"]; record == nil || record.response.Service != nil {
			t.Fatalf("chained write-image admission left service in retained action record: %+v", record)
		}

		// 4. Settle the chained write-image service.
		copyResult := Command{
			Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance,
			RequestID: "res-2", ServiceID: copyAdmitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted},
		}
		copyResReply := serviceCommand(t, ctx, runtime, copyResult)
		if copyResReply.Error != nil || copyResReply.Response == nil || copyResReply.Response.Service != nil {
			t.Fatalf("chained write-image service-result failed: %+v", copyResReply)
		}
		copyResult.Kind = "complete"
		settledReply := serviceCommand(t, ctx, runtime, copyResult)
		if settledReply.Error != nil || settledReply.Response == nil || settledReply.Response.Service != nil ||
			settledReply.Response.Announcement != "Chained copy settled." || copyCalls != 1 {
			t.Fatalf("chained write-image settlement failed: %+v copyCalls=%d", settledReply, copyCalls)
		}
		assertNoCanary(t, "settled chained reply", settledReply)

		// 5. Post-settlement replays of res-1 (both service-result and complete) expose no service or image bytes.
		postDup := serviceCommand(t, ctx, runtime, chainedResult)
		if postDup.Error != nil || postDup.ServiceID != "" || postDup.Response == nil || postDup.Response.Service != nil {
			t.Fatalf("post-settlement service-result replay exposed service: %+v", postDup)
		}
		postComplete := serviceCommand(t, ctx, runtime, completeChained)
		if postComplete.Error != nil || postComplete.ServiceID != "" || postComplete.Response == nil || postComplete.Response.Service != nil {
			t.Fatalf("post-settlement complete replay exposed service: %+v", postComplete)
		}
		assertNoCanary(t, "post-settlement replays", []Reply{postDup, postComplete})

		start.Kind, start.RequestID, start.Revision = "action", "another-read", 2
		if reply := serviceCommand(t, ctx, runtime, start); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		start.Kind = "complete"
		another := serviceCommand(t, ctx, runtime, start)
		if another.Error != nil || another.ServiceID == "" {
			t.Fatalf("second read-image admission failed: %+v", another)
		}
		chainedResult.ServiceID, chainedResult.RequestID, chainedResult.Revision = another.ServiceID, "different-image", 2
		chainedResult.ServiceResult.Clipboard.Image = testClipboardPNGWithCanary(t, "different-png")
		if reply := serviceCommand(t, ctx, runtime, chainedResult); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		chainedResult.Kind = "complete"
		denied := serviceCommand(t, ctx, runtime, chainedResult)
		if denied.Error == nil || denied.Error.Code != "invalid_request" || denied.ServiceID != "" || copyCalls != 1 {
			t.Fatalf("a read authorized a different clipboard image: %+v", denied)
		}
		assertNoCanary(t, "rejected clipboard replacement", denied)
	})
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
			name:    "clipboard-read-files",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}},
		},
		{
			name:    "clipboard-write-files",
			chained: &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: clipboardDocuments()}},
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
