package nativeui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/internal/ocrbridge"
)

func TestOCRSourceRequiresAdmittedDesktopOperation(t *testing.T) {
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		wantSource     bool
		closeOwner     bool
	}{
		{"gpu available", "gpu", SupportAvailable, []string{ocr.Recognize}, true, false},
		{"gpu owner closed", "gpu", SupportAvailable, []string{ocr.Recognize}, true, true},
		{"gpu capability only", "gpu", SupportAvailable, nil, false, false},
		{"gpu fallback", "gpu", SupportFallback, []string{ocr.Recognize}, false, false},
		{"gpu unavailable", "gpu", SupportUnavailable, nil, false, false},
		{"win32 available", "win32", SupportAvailable, []string{ocr.Recognize}, true, false},
		{"win32 owner closed", "win32", SupportAvailable, []string{ocr.Recognize}, true, true},
		{"win32 capability only", "win32", SupportAvailable, nil, false, false},
		{"win32 fallback", "win32", SupportFallback, []string{ocr.Recognize}, false, false},
		{"win32 unavailable", "win32", SupportUnavailable, nil, false, false},
		{"other renderer appkit", "appkit", SupportAvailable, []string{ocr.Recognize}, false, false},
		{"other renderer android", "android", SupportAvailable, []string{ocr.Recognize}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			request := &ServiceRequest{ID: "device", OCR: &ocr.Request{Operation: ocr.Recognize, Image: files.Document{
				Name: "private.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes()),
			}}}
			runtime, command := serviceFixture(t, request, func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
				calls++
				if req.Service.OCR.Image.Name != "" || len(req.Service.OCR.Image.Data) != 0 {
					t.Error("continuation received private source")
				}
				if tc.wantSource && (outcome.Status != EffectCompleted || outcome.OCR == nil || outcome.OCR.Text != "") ||
					!tc.wantSource && (outcome.Status != EffectUnsupported || outcome.OCR != nil) {
					t.Errorf("unexpected outcome: %+v", outcome)
				}
				return Result{}, nil
			}, nil)
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityOCR: tc.support,
			}}
			if len(tc.operations) != 0 {
				hello.Operations = map[Capability][]string{CapabilityOCR: tc.operations}
			}
			connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			command.Connection = connected.Connection
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: command.Connection, Route: "/device"})
			command.Instance = opened.Instance
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			action := serviceCommand(t, ctx, runtime, command)
			if action.Error != nil || action.ServiceID != "" || action.Response.Service.OCR.Image.Name != "" {
				t.Fatalf("action leaked the source or admitted the effect: %+v", action)
			}
			request.OCR.Image.Data[0] ^= 255 // The admitted source is a snapshot.
			command.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, command)
			if tc.renderer != "gpu" && tc.renderer != "win32" {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || admitted.Response.Service != nil {
					t.Fatalf("issued OCR to another renderer: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service.OCR.Image.Name != "" {
				t.Fatalf("invalid OCR admission: %+v", admitted)
			}
			defer ocrbridge.Release(admitted.ServiceID)
			worker, source, gotSource := ocrbridge.Take(admitted.ServiceID)
			if gotSource != tc.wantSource || gotSource && !bytes.Equal(source.Image.Data, pngBytes.Bytes()) {
				t.Fatal("incorrect in-process OCR source")
			}
			if _, _, ok := ocrbridge.Take(admitted.ServiceID); ok {
				t.Fatal("OCR source could be read twice")
			}
			command.Kind, command.RequestID, command.ServiceID = "service-result", "result", admitted.ServiceID
			if tc.closeOwner {
				closed := serviceCommand(t, ctx, runtime, Command{Kind: "close", Connection: command.Connection, Instance: command.Instance})
				if closed.Error != nil || worker.Err() == nil {
					t.Fatalf("closing the owner did not revoke OCR: %+v", closed)
				}
				command.ServiceResult = &ServiceResult{Status: EffectCompleted, OCR: &ocr.Result{Text: "stale"}}
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || calls != 0 {
					t.Fatalf("closed owner accepted a result: %+v", reply)
				}
				return
			}
			for _, outcome := range []ServiceResult{
				{Status: EffectCompleted},
				{Status: EffectCompleted, OCR: &ocr.Result{Text: "\xff"}},
				{Status: EffectCompleted, OCR: &ocr.Result{Text: strings.Repeat("a", ocr.MaxTextBytes+1)}},
				{Status: EffectCancelled, OCR: &ocr.Result{}},
			} {
				command.ServiceResult, command.Version = &outcome, ProtocolVersion
				if reply := runtime.Handle(ctx, command); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("invalid outcome accepted: %+v", reply)
				}
			}
			command.ServiceResult = &ServiceResult{Status: EffectCompleted, OCR: &ocr.Result{}}
			stale := command
			stale.Revision--
			if reply := serviceCommand(t, ctx, runtime, stale); reply.Error == nil || reply.Error.Code != "stale" || calls != 0 {
				t.Fatalf("stale OCR result accepted: %+v", reply)
			}
			if !tc.wantSource {
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
					t.Fatalf("unavailable recognizer completed: %+v", reply)
				}
				command.ServiceResult = &ServiceResult{Status: EffectUnsupported}
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || calls != 1 {
					t.Fatalf("OCR outcome did not settle once: %+v, %d calls", reply, calls)
				}
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, ctx, runtime, command); reply.Error != nil || worker != nil && worker.Err() == nil {
				t.Fatalf("OCR completion did not release owner: %+v", reply)
			}
		})
	}
}

func TestDraftTakeoverRevokesPreviousOwnerOCR(t *testing.T) {
	ctx := t.Context()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	request := &ServiceRequest{ID: "device", OCR: &ocr.Request{Operation: ocr.Recognize, Image: files.Document{
		Name: "scan.png", MediaType: "image/png", Data: pngBytes.Bytes(),
	}}}
	app, err := New("/device", Route{Path: "/device", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Device", Actions: []Action{{ID: "start", Label: "Start"}},
			Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "saved"}}, Draft: &Draft{Key: "scan"}}}, nil
	}, Actions: map[string]Handle{"start": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
		Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	connected := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "gpu",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityDrafts: SupportAvailable, CapabilityOCR: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityOCR: {ocr.Recognize}},
	}})
	if connected.Error != nil {
		t.Fatal(connected.Error)
	}
	open := func() Reply {
		opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/device"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		return opened
	}
	first := open()
	admitted := admitService(t, runtime, Command{Connection: connected.Connection, Instance: first.Instance, Revision: 1, Values: map[string]string{"body": "draft"}})
	defer ocrbridge.Release(admitted.ServiceID)
	worker, _, ok := ocrbridge.Take(admitted.ServiceID)
	if !ok || worker.Err() != nil {
		t.Fatal("OCR was not admitted to the draft owner")
	}
	if second := open(); second.Instance == first.Instance || worker.Err() == nil {
		t.Fatal("a newer draft owner left the previous owner's OCR running")
	}
}
