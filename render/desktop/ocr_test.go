//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package desktop

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreensOCRSettlesAndRestoresFocus(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []nativeui.ServiceResult
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Editor", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"},
			}, Draft: &nativeui.Draft{Key: "editor"}}, Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}}}, nil
		},
		Actions: map[string]nativeui.Handle{ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
			source := files.Document{Name: "private.png", MediaType: "image/png", Data: sample}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: source}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{ocr.Recognize: func(_ context.Context, request nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
			outcomes = append(outcomes, outcome)
			if request.Values["body"] != "unsaved draft" {
				t.Error("OCR replaced the draft")
			}
			if outcome.OCR != nil {
				return nativeui.Result{Announcement: outcome.OCR.Text}, nil
			}
			return nativeui.Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var runtime *nativeui.Runtime
	host := nativeframe.App{Name: "Editor", ID: "dev.example.ocr", Root: app.Root, Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			reply, err := runtime.CommandJSON(t.Context(), payload)
			if strings.Contains(reply, "private.png") || strings.Contains(reply, `"data":`) {
				t.Error("the OCR source escaped through JSON")
			}
			return reply, err
		},
	}
	h := &screensHarness{t: t}
	h.w = newScreens(host, t.TempDir(), func(work func() func()) { work()() }, func(time.Duration, func()) func() bool {
		return func() bool { return true }
	}, nil, nil)
	var worker context.Context
	var answer func(ocr.Result, error)
	var calls int
	h.w.services.RecognizeText = func(ctx context.Context, request ocr.Request, done func(ocr.Result, error)) {
		worker, answer = ctx, done
		calls++
		if !bytes.Equal(request.Image.Data, sample) {
			t.Fatal("recognizer received a different image")
		}
	}
	h.refresh()
	if calls != 0 {
		t.Fatal("negotiating OCR started recognition")
	}
	h.typeInto("pane0-field-body", "unsaved draft")
	if !h.s.request("pane0-field-body") {
		t.Fatal("could not focus the editor")
	}
	initial, _ := h.w.controller.State(0)
	h.press("pane0-do-recognize")
	if calls != 1 || worker.Err() != nil || h.s.focus != "ocr-cancel" {
		t.Fatalf("OCR did not start once with a cancel control, calls %d, focus %q", calls, h.s.focus)
	}
	late := answer
	h.press("ocr-cancel")
	if worker.Err() == nil || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled || h.s.focus != "pane0-field-body" {
		t.Fatalf("OCR did not cancel and restore focus, outcomes %+v, focus %q", outcomes, h.s.focus)
	}
	h.press("pane0-do-recognize")
	late(ocr.Result{Text: "old result"}, nil)
	if calls != 2 || len(outcomes) != 1 || !h.w.controller.RecognizingText() {
		t.Fatal("cancelled callback reached the newer request")
	}
	answer(ocr.Result{Text: "SAMPLE TEXT"}, nil)
	h.refresh()
	if len(outcomes) != 2 || outcomes[1].OCR == nil || outcomes[1].OCR.Text != "SAMPLE TEXT" || h.status() != "SAMPLE TEXT" || h.s.focus != "pane0-field-body" {
		t.Fatalf("OCR completion or focus: %+v, %q, %q", outcomes, h.status(), h.s.focus)
	}
	h.press("pane0-do-recognize")
	answer(ocr.Result{}, ocr.ErrUnavailable)
	h.refresh()
	if len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectUnsupported || outcomes[2].OCR != nil {
		t.Fatalf("unavailable recognizer did not settle: %+v", outcomes)
	}
	current, _ := h.w.controller.State(0)
	if current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty {
		t.Fatalf("OCR changed the editor: %+v", current)
	}
	h.press("pane0-do-recognize")
	closeAnswer := answer
	closed := 0
	h.w.controller.Close(func() { closed++ })
	h.refresh()
	if worker.Err() != context.Canceled || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("window close did not cancel OCR: worker %v, outcomes %+v", worker.Err(), outcomes)
	}
	if closed != 0 || !h.has("ask-keep") {
		t.Fatal("window close did not wait for the draft decision after cancelling OCR")
	}
	h.press("ask-keep")
	closeAnswer(ocr.Result{Text: "late after close"}, nil)
	if closed != 1 || len(outcomes) != 4 {
		t.Fatalf("expected one close and no late OCR outcome: %d closes, outcomes %+v", closed, outcomes)
	}
	h.press("pane0-do-recognize")
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	answer(ocr.Result{Text: "owner closed"}, nil)
	if worker.Err() == nil || h.w.controller.Busy() || len(outcomes) != 4 {
		t.Fatal("closing the owner did not revoke OCR and discard its result")
	}
}
