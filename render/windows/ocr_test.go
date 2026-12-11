package windows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type portableOCRSurface struct {
	t        *testing.T
	services nativeframe.DesktopServices
	ask      func(nativeframe.LeavePrompt) string
}

func (s *portableOCRSurface) Changed() {}
func (s *portableOCRSurface) Alert(message string) {
	if s.t != nil {
		s.t.Errorf("unexpected alert: %s", message)
	}
}
func (s *portableOCRSurface) After(time.Duration, func()) func() { return func() {} }
func (s *portableOCRSurface) Present(nativeframe.PresentView, func(string, []string)) {
}
func (s *portableOCRSurface) DesktopServices() nativeframe.DesktopServices { return s.services }
func (s *portableOCRSurface) Ask(prompt nativeframe.LeavePrompt, answer func(string)) {
	if s.ask != nil {
		answer(s.ask(prompt))
		return
	}
	answer("")
}

func TestWin32OCRServiceAvailabilityGating(t *testing.T) {
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	for _, available := range []bool{false, true} {
		name := "unavailable"
		if available {
			name = "available"
		}
		t.Run(name, func(t *testing.T) {
			probes := 0
			recognizeCalls := 0
			var workers sync.WaitGroup
			handler := ocrService(
				func() bool { probes++; return available },
				t.Context(),
				&workers,
				func(fn func()) { fn() },
				func(context.Context, ocr.Request) (ocr.Result, error) {
					recognizeCalls++
					return ocr.Result{Text: "OK"}, nil
				},
			)
			if probes != 1 || recognizeCalls != 0 {
				t.Fatalf("probes=%d recognizeCalls=%d, want 1 and 0", probes, recognizeCalls)
			}
			if (handler != nil) != available {
				t.Fatalf("handler installed = %t, want %t", handler != nil, available)
			}
			var contract nativeui.Contract
			appDef, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
					contract, _ = nativeui.RendererContract(ctx)
					return nativeui.Screen{Title: "Home", Text: "Sample"}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var rt *nativeui.Runtime
			var hello *nativeui.Hello
			app := App{
				Name: "OCR", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
				Start: func(string) error {
					var err error
					rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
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
			surface := &portableOCRSurface{t: t, services: nativeframe.DesktopServices{RecognizeText: handler}}
			c := nativeframe.NewController(renderer, app, surface, func(work func() func()) { work()() })
			c.Start(t.TempDir())
			defer c.Shutdown()

			gotCap := hello != nil && hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable
			gotOp := hello != nil && slices.Equal(hello.Operations[nativeui.CapabilityOCR], []string{ocr.Recognize})
			gotContract := contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable
			if gotCap != available || gotOp != available || gotContract != available {
				t.Fatalf("available=%t: hello cap=%t op=%t contract=%t", available, gotCap, gotOp, gotContract)
			}
			if recognizeCalls != 0 {
				t.Fatal("opening the screen started recognition")
			}
		})
	}
}

func TestWin32OCRServiceDispatchCancelAndParentStop(t *testing.T) {
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "OCR",
				Text:    "Sample",
				Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
				doc := files.Document{Name: "sample.png", MediaType: "image/png", Data: bytes.Clone(pngBytes.Bytes())}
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
	app := App{
		Name: "OCR", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
			return err
		},
		Command: func(payload string) (string, error) {
			return rt.CommandJSON(t.Context(), payload)
		},
	}

	parentCtx, cancelParent := context.WithCancel(t.Context())
	defer cancelParent()
	var workers sync.WaitGroup
	posted := make(chan func(), 8)
	started := make(chan context.Context, 4)
	release := make(chan struct{})
	var replyText string
	var replyErr error

	handler := ocrService(
		func() bool { return true },
		parentCtx,
		&workers,
		func(fn func()) { posted <- fn },
		func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
			if !bytes.Equal(req.Image.Data, pngBytes.Bytes()) {
				return ocr.Result{}, errors.New("unexpected image bytes")
			}
			started <- ctx
			select {
			case <-ctx.Done():
				return ocr.Result{}, ctx.Err()
			case <-release:
				return ocr.Result{Text: replyText}, replyErr
			}
		},
	)
	surface := &portableOCRSurface{t: t, services: nativeframe.DesktopServices{RecognizeText: handler}}
	c := nativeframe.NewController(renderer, app, surface, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	if !c.Started() {
		t.Fatal("controller did not start")
	}

	// 1. Async completion off caller thread.
	replyText, replyErr = "SAMPLE TEXT", nil
	c.Action(0, ocr.Recognize)
	workerCtx := <-started
	if !c.RecognizingText() || workerCtx.Err() != nil {
		t.Fatal("OCR worker did not start off the UI thread")
	}
	release <- struct{}{}
	(<-posted)()
	if c.RecognizingText() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted ||
		outcomes[0].OCR == nil || outcomes[0].OCR.Text != "SAMPLE TEXT" {
		t.Fatalf("unexpected completion: outcomes=%+v", outcomes)
	}

	// 2. User cancellation cancels worker context and ignores late posted callback.
	c.Action(0, ocr.Recognize)
	workerCtx = <-started
	c.CancelTextRecognition()
	if !errors.Is(workerCtx.Err(), context.Canceled) || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("cancellation failed: err=%v outcomes=%+v", workerCtx.Err(), outcomes)
	}
	(<-posted)() // Late callback must be discarded.
	if len(outcomes) != 2 {
		t.Fatalf("late cancelled callback reached continuation: %+v", outcomes)
	}

	// 3. Parent context cancellation (window destroy) cancels in-flight worker and lets Wait return.
	c.Action(0, ocr.Recognize)
	workerCtx = <-started
	cancelParent()
	workers.Wait()
	if !errors.Is(workerCtx.Err(), context.Canceled) {
		t.Fatalf("parent cancellation did not stop worker: %v", workerCtx.Err())
	}
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	for len(posted) > 0 {
		(<-posted)()
	}
	if len(outcomes) != 2 {
		t.Fatalf("post-shutdown callback reached continuation: %+v", outcomes)
	}
}

type fakeOCRCanceller struct {
	recognizing bool
	cancels     int
}

func (f *fakeOCRCanceller) RecognizingText() bool  { return f.recognizing }
func (f *fakeOCRCanceller) CancelTextRecognition() { f.cancels++; f.recognizing = false }

func TestWin32OCRCancelAndTeardownHelpers(t *testing.T) {
	// Escape keydown (WM_KEYDOWN 0x1b): cancels active OCR on fresh press, swallows auto-repeat, ignores when idle.
	var nilCanceller ocrCanceller
	if ocrEscapeKey(nilCanceller, 0) {
		t.Fatal("nil controller must not handle Escape")
	}
	f := &fakeOCRCanceller{recognizing: false}
	if ocrEscapeKey(f, 0) || f.cancels != 0 {
		t.Fatalf("idle Escape should not handle or cancel: cancels=%d", f.cancels)
	}
	f.recognizing = true
	if !ocrEscapeKey(f, 1<<30) || f.cancels != 0 || !f.recognizing {
		t.Fatalf("auto-repeat Escape should be swallowed without cancelling: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}
	if !ocrEscapeKey(f, 0) || f.cancels != 1 || f.recognizing {
		t.Fatalf("fresh Escape while recognizing should cancel: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}

	// IDCANCEL command: cancels only when control == 0, id == cancelID, and OCR is active.
	const cancelID = 2
	if ocrCommandCancel(nilCanceller, 0, cancelID, cancelID) {
		t.Fatal("nil controller must not handle IDCANCEL")
	}
	f = &fakeOCRCanceller{recognizing: false}
	if ocrCommandCancel(f, 0, cancelID, cancelID) || f.cancels != 0 {
		t.Fatal("idle IDCANCEL should not handle or cancel")
	}
	f.recognizing = true
	if ocrCommandCancel(f, 1, cancelID, cancelID) || f.cancels != 0 {
		t.Fatal("IDCANCEL with non-zero control should not cancel OCR")
	}
	if ocrCommandCancel(f, 0, cancelID+1, cancelID) || f.cancels != 0 {
		t.Fatal("non-IDCANCEL command should not cancel OCR")
	}
	if !ocrCommandCancel(f, 0, cancelID, cancelID) || f.cancels != 1 || f.recognizing {
		t.Fatalf("IDCANCEL while recognizing should cancel: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}

	// kindCancelOCR button: cancels when clicked and handles nil controller safely.
	if ocrButtonCancel(f, false) || f.cancels != 1 {
		t.Fatal("non-OCR button should not cancel OCR")
	}
	if !ocrButtonCancel(nilCanceller, true) {
		t.Fatal("kindCancelOCR button should be handled even if controller is nil")
	}
	f.recognizing = true
	if !ocrButtonCancel(f, true) || f.cancels != 2 || f.recognizing {
		t.Fatalf("kindCancelOCR button click should cancel OCR: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}

	// stopOCRWorkers: nil cancel is a no-op; non-nil cancels worker context and waits until workers finish.
	stopOCRWorkers(nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	started := make(chan struct{})
	release := make(chan struct{})
	var workerSawCancel bool
	workers.Add(1)
	go func() {
		defer workers.Done()
		close(started)
		<-ctx.Done()
		workerSawCancel = true
		<-release
	}()
	<-started
	done := make(chan struct{})
	go func() {
		stopOCRWorkers(cancel, &workers)
		close(done)
	}()
	<-ctx.Done()
	select {
	case <-done:
		t.Fatal("stopOCRWorkers returned before OCR worker exited")
	default:
	}
	close(release)
	<-done
	if !workerSawCancel {
		t.Fatal("stopOCRWorkers did not cancel worker context before returning")
	}
}
