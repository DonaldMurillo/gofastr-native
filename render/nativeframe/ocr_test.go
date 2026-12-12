package nativeframe

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"maps"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"path/filepath"
)

func TestOCRAdvertiseGating(t *testing.T) {
	sample := func(context.Context, ocr.Request, func(ocr.Result, error)) {}
	for _, tc := range []struct {
		name       string
		renderer   string
		recognize  func(context.Context, ocr.Request, func(ocr.Result, error))
		wantAdvert bool
	}{
		{"win32 available", "win32", sample, true},
		{"win32 unavailable", "win32", nil, false},
		{"gpu available", "gpu", sample, true},
		{"gpu unavailable", "gpu", nil, false},
		{"gtk ignored", "gtk", sample, false},
		{"appkit ignored", "appkit", sample, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := &nativeui.Hello{Renderer: tc.renderer}
			DesktopServices{RecognizeText: tc.recognize}.advertise(hello)
			gotCap := hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable
			gotOp := slices.Equal(hello.Operations[nativeui.CapabilityOCR], []string{ocr.Recognize})
			if gotCap != tc.wantAdvert || gotOp != tc.wantAdvert {
				t.Fatalf("advertise(%q): cap=%t op=%t, want %t (%+v)", tc.renderer, gotCap, gotOp, tc.wantAdvert, hello)
			}
		})
	}
}

func TestWin32OCRDispatchCancellationAndOwnerLoss(t *testing.T) {
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}},
					Draft:  &nativeui.Draft{Key: "editor"},
				},
				Actions: []nativeui.Action{
					{ID: ocr.Recognize, Label: "Recognize text", Primary: true},
					{ID: "sheet", Label: "Open sheet"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
				doc := files.Document{Name: "private.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes())}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			ocr.Recognize: func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				if req.Values["body"] != "unsaved draft" {
					t.Errorf("OCR continuation saw body=%q, want unsaved draft", req.Values["body"])
				}
				if outcome.OCR != nil {
					return nativeui.Result{Announcement: outcome.OCR.Text}, nil
				}
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/sheet",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Attachment",
				Text:    "Sample",
				Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
				doc := files.Document{Name: "sheet.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes())}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rt *nativeui.Runtime
	var hello *nativeui.Hello
	app := App{
		Name: "Editor", ID: "dev.example.win32ocr", Root: appDef.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	win32 := Renderer{Name: "win32", Label: "Windows", Capabilities: maps.Clone(testRenderer.Capabilities)}
	win32.Capabilities[nativeui.CapabilitySheets] = nativeui.SupportAvailable
	var worker context.Context
	var answer func(ocr.Result, error)
	var calls int
	surface := &serviceSurface{services: DesktopServices{
		RecognizeText: func(ctx context.Context, req ocr.Request, done func(ocr.Result, error)) {
			calls++
			worker, answer = ctx, done
			if !bytes.Equal(req.Image.Data, pngBytes.Bytes()) {
				t.Fatal("recognizer received different image bytes")
			}
		},
	}}
	c := NewController(win32, app, surface, inline)
	c.Start(t.TempDir())
	if hello == nil || hello.Renderer != "win32" || hello.Capabilities[nativeui.CapabilityOCR] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOCR], []string{ocr.Recognize}) {
		t.Fatalf("win32 hello did not advertise OCR: %+v", hello)
	}
	c.Edit(0, "body", "unsaved draft")

	// Start, cancel, verify late callback is discarded.
	c.Action(0, ocr.Recognize)
	if calls != 1 || !c.RecognizingText() || worker.Err() != nil {
		t.Fatalf("OCR did not start: calls=%d recognizing=%t err=%v", calls, c.RecognizingText(), worker.Err())
	}
	late := answer
	c.CancelTextRecognition()
	if c.RecognizingText() || worker.Err() == nil || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled {
		t.Fatalf("cancel did not settle cleanly: outcomes=%+v", outcomes)
	}

	// Start again, fire stale callback from first run, then complete.
	c.Action(0, ocr.Recognize)
	late(ocr.Result{Text: "stale"}, nil)
	if !c.RecognizingText() || len(outcomes) != 1 {
		t.Fatal("late callback disturbed the newer OCR request")
	}
	answer(ocr.Result{Text: "SAMPLE TEXT"}, nil)
	if c.RecognizingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCompleted || outcomes[1].OCR == nil || outcomes[1].OCR.Text != "SAMPLE TEXT" {
		t.Fatalf("OCR completion failed: outcomes=%+v", outcomes)
	}

	// Sheet OCR + CloseSheet cancels OCR and closes the sheet.
	c.Action(0, "sheet")
	if c.Frame(true).Sheet == nil {
		t.Fatalf("sheet did not open: status=%q alerts=%v", c.Frame(true).Status, surface.alerts)
	}
	c.Action(1, ocr.Recognize)
	if !c.RecognizingText() || calls != 3 {
		t.Fatalf("sheet OCR did not start: calls=%d", calls)
	}
	sheetLate := answer
	c.CloseSheet()
	if worker.Err() == nil || c.RecognizingText() || c.Frame(true).Sheet != nil || len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("CloseSheet did not cancel sheet OCR and dismiss sheet: sheet=%v outcomes=%+v", c.Frame(true).Sheet, outcomes)
	}
	sheetLate(ocr.Result{Text: "late sheet"}, nil)
	if len(outcomes) != 3 {
		t.Fatal("late sheet OCR completion reached continuation")
	}

	// Shutdown revokes active OCR and discards late results.
	c.Action(0, ocr.Recognize)
	if !c.RecognizingText() || calls != 4 {
		t.Fatalf("final OCR did not start: calls=%d", calls)
	}
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	answer(ocr.Result{Text: "after shutdown"}, nil)
	if worker.Err() == nil || c.Busy() || c.RecognizingText() || len(outcomes) != 3 {
		t.Fatalf("Shutdown did not revoke OCR and discard late completion: outcomes=%+v", outcomes)
	}
}
