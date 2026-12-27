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

func testClipboardPNGWithCanary(t *testing.T, marker string) *sharing.ClipboardImage {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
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
		t.Fatalf("canary PNG invalid: %v", err)
	}
	return img
}

var allClipboardOps = []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage}

func openClipApp(t *testing.T, route Route, opts RuntimeOptions, hello *Hello) (*Runtime, string, string) {
	t.Helper()
	ctx := context.Background()
	app, err := New(route.Path, route)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, opts)
	if err != nil {
		t.Fatal(err)
	}
	conn := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: hello})
	if conn.Error != nil {
		t.Fatalf("hello: %+v", conn.Error)
	}
	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn.Connection, Route: route.Path})
	if opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open: %+v", opened)
	}
	return rt, conn.Connection, opened.Instance
}

func clipHello(renderer string, ops ...string) *Hello {
	h := &Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityClipboard: SupportAvailable,
		},
	}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityClipboard: ops}
	}
	return h
}

func clipDropHello(renderer string, clipOps ...string) *Hello {
	h := clipHello(renderer, clipOps...)
	h.Capabilities[CapabilityFiles] = SupportAvailable
	h.Capabilities[CapabilityOpenURL] = SupportAvailable
	h.Operations[CapabilityFiles] = []string{FileStreamOperation, FileDropOperation}
	h.Operations[CapabilityOpenURL] = []string{links.OpenOperation}
	return h
}

func assertRefusedCode(t *testing.T, reply Reply, code, what string) {
	t.Helper()
	if reply.Error == nil || reply.Error.Code != code || reply.ServiceID != "" || (reply.Response != nil && reply.Response.Service != nil) {
		t.Fatalf("%s: got %+v, want error %q with no service", what, reply, code)
	}
}

func assertNoLeak(t *testing.T, label string, value any, probes ...string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range probes {
		if bytes.Contains(raw, []byte(p)) {
			t.Fatalf("%s leaked %q", label, p)
		}
	}
}

func assertPresentServiceRefusesDrop(t *testing.T, rt *Runtime, instance, srcAction string, req *ServiceRequest) {
	t.Helper()
	session := rt.sessions[instance]
	rev := session.revision
	session.mu.Lock()
	reply := Reply{Version: 1, Response: &Response{Version: 1, Result: Result{Service: req}}}
	rt.presentService(context.Background(), session, &runtimeAction{
		sourceAction: srcAction, dropRevision: &rev,
		response: Response{Version: 1, Result: Result{Service: req}},
	}, Command{Revision: session.revision}, &reply)
	session.mu.Unlock()
	assertRefusedCode(t, reply, "invalid_request", "presentService dropRevision")
}

func TestClipboardImageRequiresMatchingOperation(t *testing.T) {
	content := testClipboardPNG(t, 2, 2)
	for _, renderer := range []string{"win32", "android"} {
		for _, tc := range []struct {
			name string
			req  sharing.Clipboard
			ops  []string
		}{
			{"read-image-without-read-image", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage}},
			{"write-image-without-write-image", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}, []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage}},
			{"read-image-legacy", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, nil},
			{"write-image-text-only", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}, []string{sharing.ClipboardRead, sharing.ClipboardWrite}},
		} {
			t.Run(renderer+"/"+tc.name, func(t *testing.T) {
				ctx, req := context.Background(), tc.req
				rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unsupported clipboard image operation reached continuation")
					return Result{}, nil
				}, nil, renderer, tc.ops...)
				cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
				reply := serviceCommand(t, ctx, rt, cmd)
				if reply.Error != nil || (req.Image != nil && reply.Response != nil && reply.Response.Service != nil) {
					t.Fatalf("unexpected pre-admission reply: %+v", reply)
				}
				cmd.Kind = "complete"
				for range 2 {
					assertRefusedCode(t, serviceCommand(t, ctx, rt, cmd), "unsupported", "complete")
					if req.Image != nil {
						if rec := rt.sessions[cmd.Instance].actions[cmd.RequestID]; rec != nil && rec.response.Service != nil && rec.response.Service.Clipboard != nil && rec.response.Service.Clipboard.Image != nil {
							t.Fatal("unsupported write-image retained image bytes")
						}
					}
				}
			})
		}
	}
}

func TestAndroidClipboardImageAdmissionAndPrivacy(t *testing.T) {
	ctx := context.Background()
	content := testClipboardPNG(t, 3, 4)
	probe := base64.StdEncoding.EncodeToString(content.Data)[:16]

	makeRoute := func(def *ServiceRequest, svc ServiceRespond) Route {
		return Route{
			Path: "/device",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Device", Actions: []Action{{ID: "start", Label: "Start"}},
					Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}}}, nil
			},
			Actions:  map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: def}, nil }},
			Services: map[string]ServiceRespond{"device": svc},
		}
	}

	t.Run("write-image strips retained bytes and traces", func(t *testing.T) {
		var events []TraceEvent
		calls := 0
		def := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: content}}
		rt, conn, inst := openClipApp(t, makeRoute(def, func(_ context.Context, _ Request, out ServiceResult) (Result, error) {
			calls++
			if out.Status != EffectCompleted || out.Clipboard != nil {
				t.Fatalf("unexpected write-image outcome: %+v", out)
			}
			return Result{}, nil
		}), RuntimeOptions{Observer: func(e TraceEvent) { events = append(events, e) }}, serviceHello("android", allClipboardOps...))

		cmd := Command{Connection: conn, Instance: inst, Revision: 1, Values: map[string]string{"body": "draft"}, Kind: "action", RequestID: "start", Action: "start"}
		if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || r.Response == nil || r.Response.Service != nil {
			t.Fatalf("action reply exposed image bytes: %+v", r)
		}
		cmd.Kind = "complete"
		admitted := serviceCommand(t, ctx, rt, cmd)
		if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.Clipboard.Image == nil || !bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, content.Data) {
			t.Fatalf("admitted write-image bad: %+v", admitted)
		}
		if rec := rt.sessions[inst].actions[cmd.RequestID]; rec == nil || rec.response.Service != nil {
			t.Fatal("admitted write-image retained service payload")
		}
		if replay := serviceCommand(t, ctx, rt, cmd); replay.Error != nil || replay.ServiceID != admitted.ServiceID || replay.Response.Service == nil {
			t.Fatalf("active replay lost service: %+v", replay)
		}
		settle := cmd
		settle.Kind, settle.RequestID, settle.ServiceID = "service-result", "done", admitted.ServiceID
		settle.ServiceResult = &ServiceResult{Status: EffectCompleted, Message: "Copied the PNG image to the clipboard."}
		if r := serviceCommand(t, ctx, rt, settle); r.Error != nil || calls != 1 {
			t.Fatalf("service-result failed: %+v calls=%d", r, calls)
		}
		settle.Kind = "complete"
		if r := serviceCommand(t, ctx, rt, settle); r.Error != nil {
			t.Fatal(r.Error)
		}
		if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || r.ServiceID != "" || r.Response.Service != nil {
			t.Fatalf("settled replay retained bytes: %+v", r)
		}
		assertNoLeak(t, "trace events", events, probe)
	})

	t.Run("read-image outcomes and trace privacy", func(t *testing.T) {
		for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectDenied, EffectUnsupported, EffectFailed} {
			t.Run(string(status), func(t *testing.T) {
				var events []TraceEvent
				calls := 0
				def := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
				rt, conn, inst := openClipApp(t, makeRoute(def, func(_ context.Context, _ Request, out ServiceResult) (Result, error) {
					calls++
					if out.Status != status || (status == EffectCompleted && (out.Clipboard == nil || out.Clipboard.Image == nil || !bytes.Equal(out.Clipboard.Image.Data, content.Data))) || (status != EffectCompleted && out.Clipboard != nil) {
						t.Fatalf("bad outcome for %s: %+v", status, out)
					}
					return Result{}, nil
				}), RuntimeOptions{Observer: func(e TraceEvent) { events = append(events, e) }}, serviceHello("android", allClipboardOps...))
				cmd := Command{Connection: conn, Instance: inst, Revision: 1, Values: map[string]string{"body": "draft"}}
				issued := admitService(t, rt, cmd)
				cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", "observed", issued.ServiceID
				out := ServiceResult{Status: status}
				if status == EffectCompleted {
					out.Clipboard = &sharing.ClipboardResult{Image: content}
				}
				cmd.ServiceResult = &out
				if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || calls != 1 {
					t.Fatalf("service-result(%s) failed: %+v calls=%d", status, r, calls)
				}
				cmd.Kind = "complete"
				if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil {
					t.Fatal(r.Error)
				}
				assertNoLeak(t, "trace events", events, probe)
			})
		}
	})
}

func TestUIKitClipboardImageAdmissionGatingAndPrivacy(t *testing.T) {
	sample := testClipboardPNGWithCanary(t, "uikit-png-canary-bytes")
	probes := []string{base64.StdEncoding.EncodeToString(sample.Data)[16:40], "uikit-png-canary-bytes"}
	uikitOps := []string{sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage}

	t.Run("admitted read-image and write-image outcomes", func(t *testing.T) {
		for _, tc := range []struct {
			name, op string
			img      *sharing.ClipboardImage
			status   EffectStatus
			conflict bool
		}{
			{"read-image/completed", sharing.ClipboardReadImage, nil, EffectCompleted, false},
			{"read-image/cancelled", sharing.ClipboardReadImage, nil, EffectCancelled, false},
			{"read-image/denied", sharing.ClipboardReadImage, nil, EffectDenied, false},
			{"read-image/unsupported", sharing.ClipboardReadImage, nil, EffectUnsupported, false},
			{"read-image/failed", sharing.ClipboardReadImage, nil, EffectFailed, false},
			{"write-image/completed", sharing.ClipboardWriteImage, sample, EffectCompleted, false},
			{"write-image/cancelled", sharing.ClipboardWriteImage, sample, EffectCancelled, false},
			{"write-image/failed", sharing.ClipboardWriteImage, sample, EffectFailed, false},
			{"write-image/conflicting-admission", sharing.ClipboardWriteImage, sample, "", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := context.Background()
				var events []TraceEvent
				calls := 0
				def := &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: tc.op, Image: tc.img}}
				rt, conn, inst := openClipApp(t, Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Clipboard", Actions: []Action{{ID: "run", Label: "Run"}},
							Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Value: "saved"}}}}, nil
					},
					Actions: map[string]Handle{"run": func(context.Context, Request) (Result, error) { return Result{Service: def}, nil }},
					Services: map[string]ServiceRespond{"clip": func(_ context.Context, req Request, out ServiceResult) (Result, error) {
						calls++
						if out.Status != tc.status || req.ServiceValues["body"] != "draft-1" || req.Values["body"] != "draft-2" {
							t.Fatalf("unexpected continuation state: req=%+v out=%+v", req, out)
						}
						if tc.op == sharing.ClipboardReadImage && tc.status == EffectCompleted {
							if out.Clipboard == nil || out.Clipboard.Image == nil || !bytes.Equal(out.Clipboard.Image.Data, sample.Data) {
								t.Fatalf("missing PNG bytes: %+v", out)
							}
						} else if out.Clipboard != nil {
							t.Fatalf("unexpected clipboard payload: %+v", out)
						}
						return Result{Announcement: "Settled."}, nil
					}},
				}, RuntimeOptions{Observer: func(e TraceEvent) { events = append(events, e) }}, clipHello("uikit", uikitOps...))

				cmd := Command{Connection: conn, Instance: inst, Revision: 1, RequestID: "act-1", Kind: "action", Action: "run", Values: map[string]string{"body": "draft-1"}}
				for range 2 {
					r := serviceCommand(t, ctx, rt, cmd)
					if r.Error != nil || (tc.img != nil && r.Response != nil && r.Response.Service != nil) {
						t.Fatalf("pre-admission action bad: %+v", r)
					}
					if tc.img != nil {
						assertNoLeak(t, "pre-admission action", r, probes...)
					}
				}
				cmd.Kind = "complete"
				if tc.conflict {
					cmd.Values = map[string]string{"body": "draft-2"}
					refused := serviceCommand(t, ctx, rt, cmd)
					assertRefusedCode(t, refused, "conflict", "conflict complete")
					if rt.sessions[inst].actions[cmd.RequestID].response.Service != nil || rt.sessions[inst].service != nil {
						t.Fatal("refused admission retained service")
					}
					assertNoLeak(t, "refused complete", refused, probes...)
					cmd.Values = map[string]string{"body": "draft-1"}
					replay := serviceCommand(t, ctx, rt, cmd)
					assertRefusedCode(t, replay, "conflict", "conflict replay")
					assertNoLeak(t, "conflict replay", replay, probes...)
					return
				}
				admitted := serviceCommand(t, ctx, rt, cmd)
				if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil {
					t.Fatalf("not admitted: %+v", admitted)
				}
				if tc.img != nil {
					if admitted.Response.Service.Clipboard.Image == nil || !bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, sample.Data) {
						t.Fatal("admitted write-image mismatch")
					}
					if rec := rt.sessions[inst].actions[cmd.RequestID]; rec != nil && rec.response.Service != nil {
						t.Fatal("retained Service after admission")
					}
				}
				out := ServiceResult{Status: tc.status}
				if tc.op == sharing.ClipboardReadImage && tc.status == EffectCompleted {
					out.Clipboard = &sharing.ClipboardResult{Image: sample}
				}
				resCmd := Command{Connection: conn, Instance: inst, Revision: 2, Kind: "service-result", RequestID: "res-1", ServiceID: admitted.ServiceID, Values: map[string]string{"body": "draft-2"}, ServiceResult: &out}
				if r := serviceCommand(t, ctx, rt, resCmd); r.Error != nil || calls != 1 {
					t.Fatalf("service-result failed: %+v calls=%d", r, calls)
				}
				resCmd.Kind = "complete"
				if r := serviceCommand(t, ctx, rt, resCmd); r.Error != nil || r.Response == nil || r.Response.Announcement != "Settled." {
					t.Fatalf("complete failed: %+v", r)
				}
				replayCmd := cmd
				replayCmd.Revision = 2
				replayed := serviceCommand(t, ctx, rt, replayCmd)
				if replayed.Error != nil || replayed.ServiceID != "" || (replayed.Response != nil && replayed.Response.Service != nil) {
					t.Fatalf("post-settlement replay exposed service: %+v", replayed)
				}
				assertNoLeak(t, "post-settlement replay", replayed, probes...)
				assertNoLeak(t, "trace events", events, probes...)
			})
		}
	})

	t.Run("unadvertised uikit refusal strips image bytes", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  sharing.Clipboard
			ops  []string
		}{
			{"read-image-legacy", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, nil},
			{"write-image-legacy", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}, nil},
			{"read-image-write-only", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, []string{sharing.ClipboardWrite}},
			{"write-image-write-only", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}, []string{sharing.ClipboardWrite}},
			{"read-text-with-image-ops", sharing.Clipboard{Operation: sharing.ClipboardRead}, uikitOps},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, req := context.Background(), tc.req
				rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", Clipboard: &req}, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unsupported uikit clipboard operation reached continuation")
					return Result{}, nil
				}, nil, "uikit", tc.ops...)
				cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
				r := serviceCommand(t, ctx, rt, cmd)
				if r.Error != nil {
					t.Fatal(r.Error)
				}
				if req.Image != nil {
					assertNoLeak(t, "unsupported action", r, probes...)
				}
				cmd.Kind = "complete"
				for range 2 {
					reply := serviceCommand(t, ctx, rt, cmd)
					assertRefusedCode(t, reply, "unsupported", "complete")
					if req.Image != nil {
						if rec := rt.sessions[cmd.Instance].actions[cmd.RequestID]; rec != nil && rec.response.Service != nil && rec.response.Service.Clipboard != nil && rec.response.Service.Clipboard.Image != nil {
							t.Fatal("retained image bytes")
						}
						assertNoLeak(t, "unsupported complete", reply, probes...)
					}
				}
			})
		}
	})

	t.Run("read-image refused from continuation", func(t *testing.T) {
		ctx, readCalls := context.Background(), 0
		rt, conn, inst := openClipApp(t, Route{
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
				"chained-read": func(context.Context, Request, ServiceResult) (Result, error) { readCalls++; return Result{}, nil },
			},
		}, RuntimeOptions{}, clipHello("uikit", uikitOps...))
		issued := admitService(t, rt, Command{Connection: conn, Instance: inst, Revision: 1})
		res := Command{Connection: conn, Instance: inst, Revision: 2, Kind: "service-result", RequestID: "res-1", ServiceID: issued.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted}}
		if r := serviceCommand(t, ctx, rt, res); r.Error != nil {
			t.Fatal(r.Error)
		}
		res.Kind = "complete"
		assertRefusedCode(t, serviceCommand(t, ctx, rt, res), "invalid_request", "chained read-image")
		if readCalls != 0 {
			t.Fatalf("readCalls=%d", readCalls)
		}
	})

	t.Run("read-image refused from file drop", func(t *testing.T) {
		ctx := context.Background()
		readReq := &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Drop", Text: "Drop", FileDropAction: "drop", Actions: []Action{{ID: "drop", Label: "Drop"}}}, nil
			},
			Actions: map[string]Handle{"drop": func(context.Context, Request) (Result, error) { return Result{Service: readReq}, nil }},
			Services: map[string]ServiceRespond{"clip": func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("reached continuation")
				return Result{}, nil
			}},
		}, RuntimeOptions{}, clipDropHello("uikit", uikitOps...))
		if r := serviceCommand(t, ctx, rt, Command{Connection: conn, Instance: inst, Revision: 1, Kind: "action", RequestID: "drop-1", Action: "drop", FileDrop: true}); r.Error == nil || r.Error.Code != "validation" {
			t.Fatalf("expected validation error, got %+v", r)
		}
		assertPresentServiceRefusesDrop(t, rt, inst, "drop", readReq)
	})

	t.Run("chained write-image strips bytes on service-result and replay", func(t *testing.T) {
		ctx, copyCalls := context.Background(), 0
		rt, conn, inst := openClipApp(t, Route{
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
		}, RuntimeOptions{}, clipHello("uikit", uikitOps...))
		issued := admitService(t, rt, Command{Connection: conn, Instance: inst, Revision: 1})
		resCmd := Command{Connection: conn, Instance: inst, Revision: 2, Kind: "service-result", RequestID: "res-1", ServiceID: issued.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted}}
		for range 2 {
			r := serviceCommand(t, ctx, rt, resCmd)
			if r.Error != nil || (r.Response != nil && r.Response.Service != nil) {
				t.Fatalf("service-result exposed chained write-image: %+v", r)
			}
			assertNoLeak(t, "service-result", r, probes...)
		}
		completeChained := resCmd
		completeChained.Kind = "complete"
		admittedCopy := serviceCommand(t, ctx, rt, completeChained)
		if admittedCopy.Error != nil || admittedCopy.ServiceID == "" || admittedCopy.Response.Service == nil || !bytes.Equal(admittedCopy.Response.Service.Clipboard.Image.Data, sample.Data) {
			t.Fatalf("chained write-image not admitted: %+v", admittedCopy)
		}
		if rec := rt.sessions[inst].actions[resCmd.RequestID]; rec != nil && rec.response.Service != nil {
			t.Fatal("retained chained Service")
		}
		settleCmd := Command{Connection: conn, Instance: inst, Revision: 2, Kind: "service-result", RequestID: "res-2", ServiceID: admittedCopy.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted}}
		if r := serviceCommand(t, ctx, rt, settleCmd); r.Error != nil {
			t.Fatal(r.Error)
		}
		settleCmd.Kind = "complete"
		if r := serviceCommand(t, ctx, rt, settleCmd); r.Error != nil || r.Response.Announcement != "Chained copy settled." || copyCalls != 1 {
			t.Fatalf("settlement failed: %+v calls=%d", r, copyCalls)
		}
		postDup, postComplete := serviceCommand(t, ctx, rt, resCmd), serviceCommand(t, ctx, rt, completeChained)
		if postDup.Error != nil || postComplete.Error != nil || postComplete.ServiceID != "" || (postDup.Response != nil && postDup.Response.Service != nil) || (postComplete.Response != nil && postComplete.Response.Service != nil) {
			t.Fatalf("post-settlement replay exposed service: %+v / %+v", postDup, postComplete)
		}
		assertNoLeak(t, "post-settlement replays", []Reply{postDup, postComplete}, probes...)
	})
}

func TestClipboardReadAndOpenURLRequireExplicitAction(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  *ServiceRequest
	}{
		{"clipboard-read", &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}},
		{"open-url", &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/docs"}}},
	} {
		t.Run(tc.name+"/service-continuation", func(t *testing.T) {
			ctx := context.Background()
			first := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "copied"}}
			h := serviceHello("gpu", sharing.ClipboardRead, sharing.ClipboardWrite)
			h.Capabilities[CapabilityClipboard], h.Capabilities[CapabilityOpenURL] = SupportAvailable, SupportAvailable
			h.Operations[CapabilityOpenURL] = []string{links.OpenOperation}
			rt, cmd := serviceFixtureWithHello(t, first, func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Service: tc.req}, nil
			}, nil, h)
			shown := admitService(t, rt, cmd)
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = "service-result", "observed", shown.ServiceID, &ServiceResult{Status: EffectCompleted}
			if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind = "complete"
			assertRefusedCode(t, serviceCommand(t, ctx, rt, cmd), "invalid_request", tc.name+" continuation")
		})
		t.Run(tc.name+"/file-drop-continuation-and-drop-record", func(t *testing.T) {
			ctx := context.Background()
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Drop", Text: "Drop a file", FileDropAction: "import", Actions: []Action{{ID: "import", Label: "Open"}}}, nil
				},
				Actions: map[string]Handle{"import": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
				}},
				Files: map[string]FileRespond{"import": func(_ context.Context, _ Request, r FileResult) (Result, error) {
					if r.Handle != nil {
						_ = r.Handle.Close()
					}
					return Result{Service: tc.req}, nil
				}},
				Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatalf("reached %s handler", tc.name)
					return Result{}, nil
				}},
			}, RuntimeOptions{}, clipDropHello("gpu", sharing.ClipboardRead, sharing.ClipboardWrite))

			cmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "drop-1", Action: "import", FileDrop: true, Revision: 1}
			if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind = "complete"
			issued := serviceCommand(t, ctx, rt, cmd)
			if issued.Error != nil || issued.FileID == "" {
				t.Fatalf("drop did not issue transfer: %+v", issued)
			}
			defer filebridge.Release(issued.FileID)
			if err := filebridge.BeginImport(issued.FileID, t.TempDir(), "item.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			if err := filebridge.FinishImport(issued.FileID); err != nil {
				t.Fatal(err)
			}
			resCmd := Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "drop-res-1", FileID: issued.FileID, Revision: 1, FileResult: &FileResult{Status: EffectCompleted}}
			if r := serviceCommand(t, ctx, rt, resCmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			resCmd.Kind = "complete"
			assertRefusedCode(t, serviceCommand(t, ctx, rt, resCmd), "invalid_request", "file-drop continuation")
			assertPresentServiceRefusesDrop(t, rt, inst, "import", tc.req)
		})
	}
}

func TestClipboardImageResultType(t *testing.T) {
	content := &sharing.ClipboardResult{Image: testClipboardPNG(t, 2, 2)}
	read := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
	if err := read.accept(ServiceResult{Status: EffectCompleted, Clipboard: content}); err != nil {
		t.Fatal(err)
	}
	for _, out := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "text"}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType}}},
		{Status: EffectDenied, Clipboard: content},
	} {
		if read.accept(out) == nil {
			t.Fatalf("accepted invalid result: %+v", out)
		}
	}
	for _, op := range []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage} {
		if (ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: op}}).accept(ServiceResult{Status: EffectCompleted, Clipboard: content}) == nil {
			t.Fatalf("accepted image content for %s", op)
		}
	}
}

func TestClipboardReadRequiresAdvertisedOperation(t *testing.T) {
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	for _, tc := range []struct {
		name, renderer string
		ops            []string
	}{
		{"android-legacy", "android", nil},
		{"android-write", "android", []string{sharing.ClipboardWrite}},
		{"gtk-legacy", "gtk", nil},
		{"uikit", "uikit", nil},
		{"webview", "webview", []string{sharing.ClipboardWrite}},
		{"win32", "win32", []string{sharing.ClipboardWrite}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			rt, cmd := serviceFixtureForRenderer(t, read, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("unsupported read reached continuation")
				return Result{}, nil
			}, nil, tc.renderer, tc.ops...)
			cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
			if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil {
				t.Fatal(r.Error)
			}
			cmd.Kind = "complete"
			assertRefusedCode(t, serviceCommand(t, ctx, rt, cmd), "unsupported", tc.name)
		})
	}
}

func TestClipboardResultValidation(t *testing.T) {
	ctx, calls := context.Background(), 0
	read := &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}
	rt, cmd := serviceFixtureForRenderer(t, read, func(_ context.Context, _ Request, out ServiceResult) (Result, error) {
		calls++
		if out.Status != EffectCompleted || out.Clipboard == nil || out.Clipboard.Text != "" {
			t.Fatal("empty text did not reach continuation")
		}
		return Result{}, nil
	}, nil, "gpu", sharing.ClipboardRead)
	issued := admitService(t, rt, cmd)
	cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", "observed", issued.ServiceID
	for _, out := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: strings.Repeat("é", sharing.MaxTextBytes/2+1)}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "bad\x00text"}},
		{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "\xff"}},
		{Status: EffectDenied, Clipboard: &sharing.ClipboardResult{}},
		{Status: EffectFailed, Clipboard: &sharing.ClipboardResult{}},
	} {
		cmd.ServiceResult, cmd.Version = &out, ProtocolVersion
		if r := rt.Handle(ctx, cmd); r.Error == nil || r.Error.Code != "validation" || calls != 0 {
			t.Fatal("invalid clipboard result accepted")
		}
	}
	cmd.ServiceResult = &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{}}
	stale := cmd
	stale.Revision = 0
	if r := serviceCommand(t, ctx, rt, stale); r.Error == nil || r.Error.Code != "stale" || calls != 0 {
		t.Fatalf("stale result accepted: %+v", r)
	}
	if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || calls != 1 {
		t.Fatalf("empty clipboard result rejected: %+v", r)
	}
	write := ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{}}
	if err := write.accept(ServiceResult{Status: EffectCompleted}); err != nil || write.accept(*cmd.ServiceResult) == nil {
		t.Fatal("legacy write validation failed")
	}
	if (ServiceRequest{}).accept(*cmd.ServiceResult) == nil {
		t.Fatal("unrelated service accepted clipboard content")
	}
}

func TestAppKitClipboardImageAdmissionAndGating(t *testing.T) {
	sample := testClipboardPNGWithCanary(t, "appkit-png-fixture")
	t.Run("admitted read-image and write-image", func(t *testing.T) {
		for _, tc := range []struct {
			name, op string
			img      *sharing.ClipboardImage
			res      *sharing.ClipboardResult
		}{
			{"read-image", sharing.ClipboardReadImage, nil, &sharing.ClipboardResult{Image: sample}},
			{"write-image", sharing.ClipboardWriteImage, sample, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				const original, newer = "draft at action", "newer live draft"
				def := &ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: tc.op, Image: tc.img}}
				calls := 0
				rt, conn, inst := openClipApp(t, Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Clipboard", Actions: []Action{{ID: "run", Label: "Run"}},
							Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Note", Required: true, Value: "saved"}}}}, nil
					},
					Actions: map[string]Handle{"run": func(context.Context, Request) (Result, error) { return Result{Service: def}, nil }},
					Services: map[string]ServiceRespond{"clip": func(_ context.Context, req Request, out ServiceResult) (Result, error) {
						calls++
						if out.Status != EffectCompleted || req.ServiceValues["body"] != original || req.Values["body"] != newer {
							t.Fatalf("bad continuation state: %+v %+v", req, out)
						}
						if tc.op == sharing.ClipboardReadImage && (out.Clipboard == nil || out.Clipboard.Image == nil || !bytes.Equal(out.Clipboard.Image.Data, sample.Data)) {
							t.Fatal("read-image PNG mismatch")
						} else if tc.op != sharing.ClipboardReadImage && out.Clipboard != nil {
							t.Fatal("unexpected clipboard payload")
						}
						return Result{Announcement: "Clipboard image settled."}, nil
					}},
				}, RuntimeOptions{}, clipHello("appkit", allClipboardOps...))

				start := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "start", Action: "run", Revision: 1, Values: map[string]string{"body": original}}
				acted := serviceCommand(t, ctx, rt, start)
				if acted.Error != nil || acted.ServiceID != "" || (tc.op == sharing.ClipboardWriteImage && acted.Response != nil && acted.Response.Service != nil) {
					t.Fatalf("raw action bad: %+v", acted)
				}
				start.Kind = "complete"
				admitted := serviceCommand(t, ctx, rt, start)
				if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || (tc.op == sharing.ClipboardWriteImage && !bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, sample.Data)) {
					t.Fatalf("not admitted: %+v", admitted)
				}
				if again := serviceCommand(t, ctx, rt, start); again.Error != nil || again.ServiceID != admitted.ServiceID || again.Response.Service == nil {
					t.Fatalf("in-flight replay lost admission: %+v", again)
				}
				invalid := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "bad-form", ServiceID: admitted.ServiceID, Revision: 2, Values: map[string]string{"body": ""}, ServiceResult: &ServiceResult{Status: EffectCompleted, Clipboard: tc.res}}
				if r := serviceCommand(t, ctx, rt, invalid); r.Error == nil || r.Error.Code != "validation" || calls != 0 {
					t.Fatalf("invalid form accepted: %+v", r)
				}
				obs := invalid
				obs.RequestID, obs.Values = "observed", map[string]string{"body": newer}
				if r := serviceCommand(t, ctx, rt, obs); r.Error != nil {
					t.Fatal(r.Error)
				}
				obs.Kind = "complete"
				if r := serviceCommand(t, ctx, rt, obs); r.Error != nil || calls != 1 || r.Editor == nil || !r.Editor.Dirty || r.Editor.Values["body"] != newer {
					t.Fatalf("settlement failed: %+v", r)
				}
				start.Revision, start.Values = obs.Revision, obs.Values
				if r := serviceCommand(t, ctx, rt, start); r.ServiceID != "" || r.Response.Service != nil {
					t.Fatalf("post-settlement complete exposed service: %+v", r)
				}
				start.Kind, start.Revision, start.Values = "action", 1, map[string]string{"body": original}
				if r := serviceCommand(t, ctx, rt, start); tc.op == sharing.ClipboardWriteImage && r.Response != nil && r.Response.Service != nil {
					t.Fatal("post-settlement action retained image service")
				}
			})
		}
	})

	t.Run("refused when unadvertised on appkit", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  sharing.Clipboard
			ops  []string
		}{
			{"read-image without read-image", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardWriteImage}},
			{"write-image without write-image", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}, []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage}},
			{"read-image with no operations", sharing.Clipboard{Operation: sharing.ClipboardReadImage}, nil},
			{"write-image with no operations", sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: sample}, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", Clipboard: &tc.req}, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("unadvertised appkit image clipboard reached continuation")
					return Result{}, nil
				}, nil, "appkit", tc.ops...)
				cmd.Kind, cmd.RequestID, cmd.Action = "action", "start", "start"
				if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || (tc.req.Operation == sharing.ClipboardWriteImage && r.Response != nil && r.Response.Service != nil) {
					t.Fatalf("raw action bad: %+v", r)
				}
				cmd.Kind = "complete"
				for range 2 {
					assertRefusedCode(t, serviceCommand(t, ctx, rt, cmd), "unsupported", tc.name)
				}
			})
		}
	})
}

func TestAppKitClipboardImageStrippedFromTracesErrorsAndReplay(t *testing.T) {
	ctx := t.Context()
	const canary = "PNG_CANARY_SECRET_MARKER_98765"
	img := testClipboardPNGWithCanary(t, canary)
	probes := []string{canary, base64.StdEncoding.EncodeToString([]byte(canary))[:12]}

	var mu sync.Mutex
	var traces []TraceEvent
	var inspected []string
	var rt *Runtime
	rt, conn, inst := openClipApp(t, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Clipboard", Text: "Image clipboard test screen.", Actions: []Action{{ID: "copy", Label: "Copy Image"}, {ID: "read", Label: "Read Image"}}}, nil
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
	}, RuntimeOptions{Observer: func(e TraceEvent) {
		snap, _ := json.Marshal(rt.Inspect())
		mu.Lock()
		traces = append(traces, e.Clone())
		inspected = append(inspected, string(snap))
		mu.Unlock()
	}}, clipHello("appkit", allClipboardOps...))

	copyCmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "copy-1", Action: "copy", Revision: 1}
	copyActionReply := serviceCommand(t, ctx, rt, copyCmd)
	copyCmd.Kind = "complete"
	copyAdmitted := serviceCommand(t, ctx, rt, copyCmd)
	if copyActionReply.Error != nil || copyAdmitted.Error != nil || copyAdmitted.ServiceID == "" {
		t.Fatalf("copy flow failed: %+v / %+v", copyActionReply, copyAdmitted)
	}
	copyRes := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "copy-res-1", ServiceID: copyAdmitted.ServiceID, Revision: 1, ServiceResult: &ServiceResult{Status: EffectCompleted}}
	if r := serviceCommand(t, ctx, rt, copyRes); r.Error != nil {
		t.Fatal(r.Error)
	}
	copyRes.Kind = "complete"
	if r := serviceCommand(t, ctx, rt, copyRes); r.Error != nil {
		t.Fatal(r.Error)
	}
	copyReplayComplete := serviceCommand(t, ctx, rt, copyCmd)
	copyCmd.Kind = "action"
	copyReplayAction := serviceCommand(t, ctx, rt, copyCmd)

	readCmd := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "read-1", Action: "read", Revision: 1}
	if r := serviceCommand(t, ctx, rt, readCmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	readCmd.Kind = "complete"
	readAdmitted := serviceCommand(t, ctx, rt, readCmd)
	if readAdmitted.Error != nil || readAdmitted.ServiceID == "" {
		t.Fatalf("read admit failed: %+v", readAdmitted)
	}
	badRes := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "read-bad", ServiceID: readAdmitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: []byte(canary)}}}}
	badReply := serviceCommand(t, ctx, rt, badRes)
	if badReply.Error == nil || badReply.Error.Code != "validation" {
		t.Fatalf("corrupt image accepted: %+v", badReply)
	}
	goodRes := badRes
	goodRes.RequestID, goodRes.ServiceResult = "read-ok", &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: img}}
	goodReply := serviceCommand(t, ctx, rt, goodRes)
	goodRes.Kind = "complete"
	settledRead := serviceCommand(t, ctx, rt, goodRes)
	goodRes.Kind = "service-result"
	readReplayRes := serviceCommand(t, ctx, rt, goodRes)
	goodRes.Kind = "complete"
	readReplayComplete := serviceCommand(t, ctx, rt, goodRes)
	if goodReply.Error != nil || settledRead.Error != nil {
		t.Fatalf("read settlement failed: %+v / %+v", goodReply, settledRead)
	}

	mu.Lock()
	tracesCopy, inspectedJoined := traces, strings.Join(inspected, "\n")
	mu.Unlock()
	assertNoLeak(t, "action reply", copyActionReply, probes...)
	assertNoLeak(t, "write replay", []Reply{copyReplayComplete, copyReplayAction}, probes...)
	assertNoLeak(t, "validation error", badReply, probes...)
	assertNoLeak(t, "read replay", []Reply{goodReply, settledRead, readReplayRes, readReplayComplete}, probes...)
	assertNoLeak(t, "trace events", tracesCopy, probes...)
	for _, p := range probes {
		if strings.Contains(inspectedJoined, p) {
			t.Errorf("inspect snapshots leaked %q", p)
		}
	}
}

func TestClipboardImageRetainedRecordAndChainedServiceResultStripping(t *testing.T) {
	const canary = "PNG_CHAINED_CANARY_MARKER_54321"
	img := testClipboardPNGWithCanary(t, canary)
	probes := []string{canary, base64.StdEncoding.EncodeToString([]byte(canary))[:12]}

	t.Run("admitted write-image clears retained action record", func(t *testing.T) {
		ctx := t.Context()
		rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Announcement: "Copied."}, nil
		}, nil, "appkit", allClipboardOps...)
		cmd.Kind, cmd.RequestID, cmd.Action = "action", "write-admit", "start"
		acted := serviceCommand(t, ctx, rt, cmd)
		if acted.Error != nil || acted.Response == nil || acted.Response.Service != nil {
			t.Fatalf("raw action bad: %+v", acted)
		}
		assertNoLeak(t, "raw action", acted, probes...)
		cmd.Kind = "complete"
		admitted := serviceCommand(t, ctx, rt, cmd)
		if admitted.Error != nil || admitted.ServiceID == "" || !bytes.Equal(admitted.Response.Service.Clipboard.Image.Data, img.Data) {
			t.Fatalf("admitted bad: %+v", admitted)
		}
		if rec := rt.sessions[cmd.Instance].actions[cmd.RequestID]; rec == nil || rec.response.Service != nil {
			t.Fatal("retained action record still holds clipboard image service")
		}
	})

	t.Run("unsupported write-image refusal clears retained clipboard image", func(t *testing.T) {
		ctx := t.Context()
		rt, cmd := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}, func(context.Context, Request, ServiceResult) (Result, error) {
			t.Fatal("unsupported write-image reached continuation")
			return Result{}, nil
		}, nil, "appkit", sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage)
		cmd.Kind, cmd.RequestID, cmd.Action = "action", "write-refused", "start"
		if r := serviceCommand(t, ctx, rt, cmd); r.Error != nil || r.Response == nil || r.Response.Service != nil {
			t.Fatalf("raw action bad: %+v", r)
		}
		cmd.Kind = "complete"
		refused := serviceCommand(t, ctx, rt, cmd)
		assertRefusedCode(t, refused, "unsupported", "unsupported write-image")
		assertNoLeak(t, "unsupported reply", refused, probes...)
		if rec := rt.sessions[cmd.Instance].actions[cmd.RequestID]; rec == nil || (rec.response.Service != nil && rec.response.Service.Clipboard != nil && rec.response.Service.Clipboard.Image != nil) {
			t.Fatal("refusal left image bytes in action record")
		}
	})

	t.Run("chained write-image from service-result strips bytes on first reply, duplicate replay, and settlement", func(t *testing.T) {
		ctx, readCalls, copyCalls := t.Context(), 0, 0
		rt, conn, inst := openClipApp(t, Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Chained Clipboard", Text: "Chained clipboard image test screen.", Actions: []Action{{ID: "start", Label: "Read then Copy"}}}, nil
			},
			Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}}, nil
			}},
			Services: map[string]ServiceRespond{
				"read": func(_ context.Context, _ Request, out ServiceResult) (Result, error) {
					readCalls++
					if out.Status != EffectCompleted || out.Clipboard == nil || out.Clipboard.Image == nil {
						t.Fatalf("unexpected read outcome: %+v", out)
					}
					return Result{Service: &ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: img}}}, nil
				},
				"copy": func(_ context.Context, _ Request, out ServiceResult) (Result, error) {
					copyCalls++
					if out.Status != EffectCompleted {
						t.Fatalf("unexpected write outcome: %+v", out)
					}
					return Result{Announcement: "Chained copy settled."}, nil
				},
			},
		}, RuntimeOptions{}, clipHello("appkit", allClipboardOps...))

		start := Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "start", Action: "start", Revision: 1}
		if r := serviceCommand(t, ctx, rt, start); r.Error != nil {
			t.Fatal(r.Error)
		}
		start.Kind = "complete"
		readAdmitted := serviceCommand(t, ctx, rt, start)
		chained := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "res-1", ServiceID: readAdmitted.ServiceID, Revision: 1,
			ServiceResult: &ServiceResult{Status: EffectCompleted, Clipboard: &sharing.ClipboardResult{Image: img}}}
		for range 2 {
			r := serviceCommand(t, ctx, rt, chained)
			if r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil || readCalls != 1 {
				t.Fatalf("service-result bad: %+v calls=%d", r, readCalls)
			}
			assertNoLeak(t, "chained service-result", r, probes...)
		}
		completeChained := chained
		completeChained.Kind = "complete"
		copyAdmitted := serviceCommand(t, ctx, rt, completeChained)
		if copyAdmitted.Error != nil || copyAdmitted.ServiceID == "" || !bytes.Equal(copyAdmitted.Response.Service.Clipboard.Image.Data, img.Data) {
			t.Fatalf("chained write-image not admitted: %+v", copyAdmitted)
		}
		if rec := rt.sessions[inst].actions["res-1"]; rec == nil || rec.response.Service != nil {
			t.Fatal("chained admission retained service")
		}
		copyRes := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "res-2", ServiceID: copyAdmitted.ServiceID, Revision: 1, ServiceResult: &ServiceResult{Status: EffectCompleted}}
		if r := serviceCommand(t, ctx, rt, copyRes); r.Error != nil || r.Response.Service != nil {
			t.Fatalf("copy service-result bad: %+v", r)
		}
		copyRes.Kind = "complete"
		settled := serviceCommand(t, ctx, rt, copyRes)
		if settled.Error != nil || settled.Response.Service != nil || settled.Response.Announcement != "Chained copy settled." || copyCalls != 1 {
			t.Fatalf("copy settlement bad: %+v calls=%d", settled, copyCalls)
		}
		assertNoLeak(t, "settled", settled, probes...)
		postDup, postComplete := serviceCommand(t, ctx, rt, chained), serviceCommand(t, ctx, rt, completeChained)
		if postDup.Error != nil || postComplete.Error != nil || postComplete.ServiceID != "" || postDup.Response.Service != nil || postComplete.Response.Service != nil {
			t.Fatalf("post-settlement replay exposed service: %+v / %+v", postDup, postComplete)
		}
		assertNoLeak(t, "post-settlement replays", []Reply{postDup, postComplete}, probes...)

		start.Kind, start.RequestID, start.Revision = "action", "another-read", 2
		serviceCommand(t, ctx, rt, start)
		start.Kind = "complete"
		another := serviceCommand(t, ctx, rt, start)
		chained.ServiceID, chained.RequestID, chained.Revision = another.ServiceID, "different-image", 2
		chained.ServiceResult.Clipboard.Image = testClipboardPNGWithCanary(t, "different-png")
		if r := serviceCommand(t, ctx, rt, chained); r.Error != nil {
			t.Fatal(r.Error)
		}
		chained.Kind = "complete"
		denied := serviceCommand(t, ctx, rt, chained)
		assertRefusedCode(t, denied, "invalid_request", "different clipboard image")
		if copyCalls != 1 {
			t.Fatalf("copyCalls=%d", copyCalls)
		}
		assertNoLeak(t, "rejected replacement", denied, probes...)
	})
}

func TestClipboardAndOpenURLRequireExplicitAction(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		chained *ServiceRequest
	}{
		{"clipboard-read", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}},
		{"clipboard-write", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "replacement"}}},
		{"clipboard-clear", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite}}},
		{"legacy-clipboard-write", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Text: "replacement"}}},
		{"clipboard-read-files", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}}},
		{"clipboard-write-files", &ServiceRequest{ID: "chained", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: clipboardDocuments()}}},
		{"open-url", &ServiceRequest{ID: "chained", OpenURL: &links.Open{URL: "https://example.org/help"}}},
	} {
		t.Run("continuation/"+tc.name, func(t *testing.T) {
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Body", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "first", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "ok"}}}, nil
				}},
				Services: map[string]ServiceRespond{
					"first": func(context.Context, Request, ServiceResult) (Result, error) { return Result{Service: tc.chained}, nil },
					"chained": func(context.Context, Request, ServiceResult) (Result, error) {
						t.Fatal("chained ran")
						return Result{}, nil
					},
				},
			}, RuntimeOptions{}, clipDropHello("gpu", sharing.ClipboardRead, sharing.ClipboardWrite))
			admitted := admitService(t, rt, Command{Connection: conn, Instance: inst, Revision: 1})
			settle := Command{Kind: "service-result", Connection: conn, Instance: inst, RequestID: "res-1", ServiceID: admitted.ServiceID, Revision: 1, ServiceResult: &ServiceResult{Status: EffectCompleted}}
			if r := serviceCommand(t, ctx, rt, settle); r.Error != nil {
				t.Fatal(r.Error)
			}
			settle.Kind = "complete"
			assertRefusedCode(t, serviceCommand(t, ctx, rt, settle), "invalid_request", "continuation "+tc.name)
		})
		t.Run("file-drop/"+tc.name, func(t *testing.T) {
			rt, conn, inst := openClipApp(t, Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Device", Text: "Body", FileDropAction: "drop", Actions: []Action{{ID: "drop", Label: "Drop"}}}, nil
				},
				Actions: map[string]Handle{"drop": func(context.Context, Request) (Result, error) { return Result{Service: tc.chained}, nil }},
				Services: map[string]ServiceRespond{"chained": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Fatal("drop ran")
					return Result{}, nil
				}},
			}, RuntimeOptions{}, clipDropHello("gpu", sharing.ClipboardRead, sharing.ClipboardWrite))
			if r := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn, Instance: inst, RequestID: "drop-1", Action: "drop", Revision: 1, FileDrop: true}); r.Error == nil || r.ServiceID != "" {
				t.Fatalf("file-drop returning %s accepted: %+v", tc.name, r)
			}
			assertPresentServiceRefusesDrop(t, rt, inst, "drop", tc.chained)
		})
	}
}
