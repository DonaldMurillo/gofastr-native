//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreensNotesPDFPreview(t *testing.T) {
	const unsaved = "Text that stays in the editor"
	dir := t.TempDir()
	const pickerDirectory = "private-picker-directory-for-pdf-test"
	pickerDir := filepath.Join(t.TempDir(), pickerDirectory)
	mustErr(t, os.Mkdir(pickerDir, 0o700))
	pdfPath := filepath.Join(pickerDir, "two-pages.pdf")
	data := fixtures.TwoPagePDF(500, 250)
	var checkpointed, sentPDF bool
	mustErr(t, os.WriteFile(pdfPath, data, 0o600))
	app := nativeframe.App{Name: "Notes PDF test", ID: "dev.example.pdf", Root: notesnative.Root, Stop: notesnative.Stop,
		Start: func(dir string) error {
			if err := notesnative.Start(dir); err != nil {
				return err
			}
			_, err := notesnative.Save("", "Preview fixture", "Saved body")
			return err
		},
		Command: func(payload string) (string, error) {
			out, err := notesnative.Command(payload)
			mustErrLogIf(t, strings.Contains(payload, pickerDirectory) || strings.Contains(out, pickerDirectory), "picker directory appeared on the app wire")
			if strings.Contains(payload, `"kind":"checkpoint"`) {
				var reply nativeui.Reply
				checkpointed = json.Unmarshal([]byte(out), &reply) == nil && reply.Editor != nil && reply.Editor.DraftStored
			}
			if strings.Contains(out, `\"pdf\":`) {
				sentPDF = true
			}
			return out, err
		},
	}
	inline := func(work func() func()) { work()() }
	chooseFile := func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		mustErrIf(t, request.Pick == nil || request.Pick.MaxBytes != files.MaxBytes,
			"unexpected Notes picker request: %+v", request)

		return pdfPath, nativeui.EffectCompleted
	}
	t.Run("no decoder", func(t *testing.T) {
		w := newScreens(app, t.TempDir(), inline, nil, chooseFile, nil)
		t.Cleanup(func() { _ = w.controller.Shutdown() })
		w.view()
		w.controller.OpenRow(0, 0)
		w.controller.Action(1, "attach")
		pane := winhost.PDFOwner(w.controller.Frame(true))
		if sentPDF || len(pane.Media) != 1 || pane.Media[0].Preview == nil || pane.Media[0].Preview.PDF != nil {
			t.Fatalf("expected metadata without PDF bytes: %+v", pane.Media)
		}
		mustErrIf(t, slices.ContainsFunc(pane.More, func(action nativeframe.ActionView) bool { return action.ID == "print" }),
			"Notes offered Print PDF without a print provider")

	})
	decode := func(_ context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		return image.NewRGBA(image.Rect(0, 0, 2, 2)), 2, nil
	}
	w := newScreens(app, dir, inline, nil, chooseFile, decode)
	var printAnswer func(nativeui.EffectStatus)
	printCalls := 0
	w.services.PrintPDF = func(request nativeui.PrintRequest, answer func(nativeui.EffectStatus)) {
		printCalls++
		mustErrIf(t, request.PDF.Name != "two-pages.pdf" || !bytes.Equal(request.PDF.Data, data),
			"print did not receive the authorized PDF bytes")

		printAnswer = answer
	}
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	window, err := newGPUWindow(t.Context(), w.view)
	mustErr(t, err)

	window.scene.layout(image.Pt(1100, 680))
	w.controller.OpenRow(0, 0)
	w.controller.Action(1, "attach")
	if pane := winhost.PDFOwner(w.controller.Frame(true)); pane.Level != 2 || len(pane.Media) != 1 || pane.Media[0].Preview == nil {
		t.Fatalf("Add file did not open the attachment: %+v", pane)
	}
	w.controller.Back()
	w.controller.Edit(1, "body", unsaved)
	window.refresh()
	before, _ := w.controller.State(1)
	pane := winhost.PDFOwner(w.controller.Frame(true))
	file := pane.Media[0].Files[0]
	key := paneKey(pane) + "-media/" + file.Key
	openSheet := func() string {
		t.Helper()
		window.scene.request(key)
		window.handleKeys(keyEvents{enter: true})
		sheet := w.controller.Frame(true).Sheet
		mustErrIf(t, sheet == nil || len(sheet.Pane.Media) != 1,
			"the file card did not open an owned preview")

		preview := sheet.Pane.Media[0].Preview
		mustErrIf(t, !sentPDF || preview == nil || preview.PDF == nil || !bytes.Equal(preview.PDF.Data, data) || w.pdf != nil,
			"opening the attachment did not show the authorized PDF before decoding")

		return paneKey(sheet.Pane) + "-media/" + preview.File.Key + "/pdf"
	}
	closeSheet := func() {
		t.Helper()
		window.handleKeys(keyEvents{escape: true})
		after, _ := w.controller.State(1)
		if w.pdf != nil || w.controller.Frame(true).Sheet != nil || window.scene.focus != key || after.Instance != before.Instance || after.Values["body"] != unsaved || !after.Dirty || !checkpointed {
			t.Fatalf("close lost the draft, focus or editor, or retained the preview: focus=%q editor=%+v", window.scene.focus, after)
		}
	}
	invoke := func(key string) {
		t.Helper()
		window.accDefaultActions().Invoke(key)
		window.refresh()
	}
	enabled := func(key string) bool {
		t.Helper()
		return accFind(t, window.scene.accSnapshot(), key, -1).Enabled
	}

	t.Run("page navigation", func(t *testing.T) {
		pdf := openSheet()
		sheet := w.controller.Frame(true).Sheet.Pane
		doc := sheet.Media[0].Preview.PDF
		copyOfDoc := *doc
		w.openPDF(pane.Key, doc, 0)
		w.openPDF(sheet.Key, &copyOfDoc, 0)
		mustErrIf(t, w.pdf != nil || w.pdfWorking,
			"a different pane or document initiated decoding")

		invoke(pdf + "-open")
		mustErrIf(t, w.pdf == nil || w.pdf.page == nil,
			"page failed to render: %+v", w.pdf)

		if page := accFind(t, window.scene.accSnapshot(), pdf+"-page", -1); page.Name != "Page 1 of 2" || page.Role != accImageRole {
			t.Fatalf("first page: %+v", page)
		}
		mustErrIf(t, enabled(pdf+"-previous") || !enabled(pdf+"-next"),
			"incorrect buttons on the first page")

		invoke(pdf + "-next")
		if w.pdf.page.index != 1 || w.pdf.err != nil {
			t.Fatalf("next page: %+v", w.pdf)
		}
		mustErrIf(t, !enabled(pdf+"-previous") || enabled(pdf+"-next"),
			"incorrect buttons on the last page")

		invoke(pdf + "-previous")
		if w.pdf.page.index != 0 || w.pdf.err != nil {
			t.Fatalf("previous page: %+v", w.pdf)
		}
		closeSheet()
	})

	t.Run("print the open attachment", func(t *testing.T) {
		pdf := openSheet()
		invoke(pdf + "-open")
		preview := w.pdf
		mustErrIf(t, preview == nil || preview.page == nil || printCalls != 0,
			"opening and previewing the attachment must only open the PDF viewer")

		sheet := w.controller.Frame(true).Sheet.Pane
		more := paneKey(sheet) + "-more"
		for _, example := range []struct {
			status  nativeui.EffectStatus
			message string
		}{
			{nativeui.EffectCancelled, "Printing cancelled."},
			{nativeui.EffectUnsupported, "PDF printing is unavailable in this window."},
			{nativeui.EffectFailed, "Could not confirm print submission."},
			{nativeui.EffectCompleted, "Print job submitted."},
		} {
			window.scene.request(more)
			window.handleKeys(keyEvents{enter: true})
			item, ok := window.scene.find(more)
			mustErrIf(t, !ok || window.openMenu != more,
				"could not open the attachment menu")

			index := slices.IndexFunc(item.node.value.(Menu).Items, func(item MenuItem) bool { return item.Label == "Print PDF" })
			mustErrIf(t, index < 0,
				"the attachment menu did not offer Print PDF")

			for steps := 0; item.state.menu != index && steps < len(item.node.value.(Menu).Items); steps++ {
				window.handleKeys(keyEvents{down: true})
			}
			mustErrIf(t, item.state.menu != index,
				"could not focus Print PDF")

			prior := printCalls
			window.handleKeys(keyEvents{enter: true})
			w.controller.Action(sheet.Level, "print")
			mustErrIf(t, printCalls != prior+1 || !w.controller.Busy() || printAnswer == nil,
				"Print PDF must own one foreground task")

			printAnswer(example.status)
			printAnswer(nativeui.EffectFailed)
			window.refresh()
			if frame := w.controller.Frame(true); frame.Busy || frame.Status != example.message || frame.Sheet == nil || frame.Sheet.Pane.Key != sheet.Key || window.scene.focus != more || w.pdf != preview {
				t.Fatalf("print changed the attachment preview or focus: status %q, focus %q", frame.Status, window.scene.focus)
			}
		}
		closeSheet()
	})

	for _, problem := range []struct {
		err  error
		text string
	}{
		{winhost.ErrPDFUnavailable, "PDF preview is unavailable on this Windows installation."},
		{errors.New("invalid document"), "Could not preview this PDF page."},
	} {
		t.Run(problem.text, func(t *testing.T) {
			w.decodePDF = func(context.Context, *files.Document, uint32) (image.Image, uint32, error) {
				return nil, 0, problem.err
			}
			pdf := openSheet()
			invoke(pdf + "-open")
			found := false
			for _, el := range window.scene.accSnapshot().Elements {
				found = found || el.Name == problem.text
			}
			mustErrIf(t, !found,
				"PDF failure did not show its fallback")

			closeSheet()
		})
	}

	t.Run("decoder returns a bitmap after cancellation", func(t *testing.T) {
		var work func() func()
		w.run = func(run func() func()) { work = run }
		w.decodePDF = decode
		pdf := openSheet()
		invoke(pdf + "-open")
		w.pdf.cancel()
		work()()
		if w.pdf.page != nil || !errors.Is(w.pdf.err, context.Canceled) {
			t.Fatalf("cancelled work published a page: %+v", w.pdf)
		}
		closeSheet()
	})

	t.Run("owner gone before the next window view", func(t *testing.T) {
		var work func() func()
		w.run = func(run func() func()) { work = run }
		w.decodePDF = decode
		pdf := openSheet()
		invoke(pdf + "-open")
		preview := w.pdf
		w.controller.CloseSheet()
		if frame := w.controller.Frame(true); frame.Sheet != nil || w.pdf != preview {
			t.Fatal("expected the sheet to close before the window rebuilt its view")
		}
		work()()
		mustErrIf(t, preview.page != nil || preview.cancel == nil,
			"completed work was applied after its owner disappeared")

		window.refresh()
		mustErrIf(t, w.pdf != nil,
			"the next view retained an obsolete preview")

	})

	t.Run("late page after closing", func(t *testing.T) {
		started := make(chan context.Context, 1)
		resume := make(chan struct{}, 1)
		finished := make(chan func(), 1)
		defer func() { resume <- struct{}{} }()
		queued := 0
		w.run = func(work func() func()) {
			queued++
			go func() { finished <- work() }()
		}
		w.decodePDF = func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
			started <- ctx
			<-resume
			return image.NewRGBA(image.Rect(0, 0, 2, 2)), 1, nil
		}
		pdf := openSheet()
		invoke(pdf + "-open")
		mustErrIf(t, !w.pdfWorking,
			"PDF work did not start")

		ctx := <-started
		deadline, ok := ctx.Deadline()
		mustErrIf(t, !ok || time.Until(deadline) > 10*time.Second,
			"PDF work was started without its 10-second limit")

		pane := w.controller.Frame(true).Sheet.Pane
		w.openPDF(pane.Key, pane.Media[0].Preview.PDF, 0)
		mustErrIf(t, queued != 1,
			"a second decode started while the first was running")

		obsolete := w.pdf
		closeSheet()
		mustErrIf(t, !errors.Is(ctx.Err(), context.Canceled),
			"closing the sheet did not cancel the PDF worker")

		pdf = openSheet()
		resume <- struct{}{}
		(<-finished)()
		window.refresh()
		mustErrIf(t, w.pdf != nil || w.pdfWorking || obsolete.cancel == nil || obsolete.err != nil,
			"late page reached a different preview instance")

		if _, ok := window.scene.find(pdf + "-open"); !ok {
			t.Fatal("reopened preview did not offer a new request")
		}
		closeSheet()
	})
}

func TestWindowExitCancelsPDF(t *testing.T) {
	w := newScreens(nativeframe.App{}, t.TempDir(), nil, nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.pdf = &pdfPreview{cancel: cancel}
	mustErr(t, w.runWindow(t.Context(), func(context.Context, func() View, <-chan struct{}) error {
		return nil
	}))
	mustErrIf(t, w.pdf != nil || !errors.Is(ctx.Err(), context.Canceled), "window exit did not release the pending PDF")
}

func TestScreensSpeechDiscoveryDispatchAndTeardown(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Speech",
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}}, Draft: &nativeui.Draft{Key: "speech"}},
				Actions: []nativeui.Action{{ID: "speak", Label: "Speak", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"speak": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:     "speak",
					Speech: &speech.Request{Operation: speech.Speak, Text: request.Values["body"], Language: "en-US"},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"speak": func(_ context.Context, request nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				if request.Values["body"] != "unsaved draft" {
					t.Errorf("speech replaced draft: %q", request.Values["body"])
				}
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	mustErr(t, err)
	var runtime *nativeui.Runtime
	var hello *nativeui.Hello
	host := nativeframe.App{
		Name: "Speech",
		ID:   "dev.example.speech",
		Root: app.Root,
		Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return runtime.CommandJSON(t.Context(), payload)
		},
	}
	h := &screensHarness{t: t}
	h.w = newScreens(host, t.TempDir(), func(work func() func()) { work()() }, func(time.Duration, func()) func() bool {
		return func() bool { return true }
	}, nil, nil)
	var workerCtx context.Context
	var gotReq speech.Request
	var answer func(nativeui.ServiceResult)
	calls := 0
	h.w.services.SpeakText = func(ctx context.Context, request speech.Request, done func(nativeui.ServiceResult)) {
		calls++
		workerCtx, gotReq, answer = ctx, request, done
	}
	h.refresh()
	mustErrIf(t, calls != 0, "negotiating speech started playback")
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityTextToSpeech] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) ||
		hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable,
		"unexpected GPU speech hello: %+v", hello)
	h.typeInto("pane0-field-body", "unsaved draft")
	mustErrIf(t, !h.s.request("pane0-field-body"), "could not focus the editor")
	initial, _ := h.w.controller.State(0)
	h.press("pane0-do-speak")
	if calls != 1 || workerCtx.Err() != nil || gotReq.Text != "unsaved draft" || gotReq.Language != "en-US" || h.s.focus != "speech-cancel" {
		t.Fatalf("speech did not start with cancel dialog: calls=%d req=%+v focus=%q", calls, gotReq, h.s.focus)
	}
	late := answer
	h.press("speech-cancel")
	if workerCtx.Err() != context.Canceled || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled || h.s.focus != "pane0-field-body" {
		t.Fatalf("cancel failed: err=%v outcomes=%+v focus=%q", workerCtx.Err(), outcomes, h.s.focus)
	}
	h.press("pane0-do-speak")
	late(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "stale"})
	mustErrIf(t, calls != 2 || len(outcomes) != 1 || !h.w.controller.SpeakingText(), "stale completion disturbed newer speech request")
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	h.refresh()
	if len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCompleted || h.status() != "Speech finished." || h.s.focus != "pane0-field-body" {
		t.Fatalf("completion or focus: outcomes=%+v status=%q focus=%q", outcomes, h.status(), h.s.focus)
	}
	h.press("pane0-do-speak")
	answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The text-to-speech engine does not support this language."})
	h.refresh()
	mustErrIf(t, len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectUnsupported, "unsupported did not settle: %+v", outcomes)
	current, _ := h.w.controller.State(0)
	mustErrIf(t, current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty, "speech disturbed editor: %+v", current)
	h.press("pane0-do-speak")
	hideCtx := workerCtx
	mustErrIf(t, h.view.visibility == nil || !h.view.visibility(false), "View.visibility(false) did not report a view change when cancelling speech")
	if hideCtx.Err() != context.Canceled || h.w.controller.SpeakingText() || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("iconify/hide did not cancel speech: err=%v speaking=%t outcomes=%+v", hideCtx.Err(), h.w.controller.SpeakingText(), outcomes)
	}
	h.refresh()
	mustErrIf(t, h.has("speech-cancel"), "Speaking dialog stayed visible after window iconify/hide")
	if current, _ := h.w.controller.State(0); current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty {
		t.Fatalf("iconify/hide disturbed editor: %+v", current)
	}
	mustErrIf(t, h.view.visibility(true), "restoring visibility without active speech unexpectedly requested a rebuild")
	h.press("pane0-do-speak")
	closeAnswer := answer
	closed := 0
	h.w.controller.Close(func() { closed++ })
	h.refresh()
	if workerCtx.Err() != context.Canceled || len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled {
		t.Fatalf("Close did not cancel speech: err=%v outcomes=%+v", workerCtx.Err(), outcomes)
	}
	mustErrIf(t, closed != 0 || !h.has("ask-keep"), "Close did not wait for draft decision after cancelling speech")
	h.press("ask-keep")
	closeAnswer(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	mustErrIf(t, closed != 1 || len(outcomes) != 5, "expected one close and no late outcome: closed=%d outcomes=%+v", closed, outcomes)
	h.press("pane0-do-speak")
	mustErr(t, h.w.controller.Shutdown())
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	mustErrIf(t, workerCtx.Err() != context.Canceled || h.w.controller.Busy() || len(outcomes) != 5, "Shutdown did not cancel speech and discard late callback")
}

func TestScreensRunWindowCancelsAndWaitsForSpeechWorkers(t *testing.T) {
	var workerFinished atomic.Bool
	var workerCtxErr atomic.Value
	var stopSawFinished atomic.Bool
	started := make(chan struct{})
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Speech", Text: "Ready"}, nil
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	host := nativeframe.App{
		Name: "Speech",
		ID:   "dev.example.speech",
		Root: appDef.Root,
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error {
			stopSawFinished.Store(workerFinished.Load())
			return nil
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}
	w := newScreens(host, t.TempDir(), func(work func() func()) { work()() }, func(time.Duration, func()) func() bool {
		return func() bool { return true }
	}, nil, nil)
	w.newSpeaker = func(lifetime context.Context) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
		return winhost.SpeechSpeakerWith(lifetime, &w.speechWorkers, w.post, func(ctx context.Context, _ speech.Request) error {
			close(started)
			select {
			case <-ctx.Done():
				workerCtxErr.Store(ctx.Err())
				time.Sleep(40 * time.Millisecond)
				workerFinished.Store(true)
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
				workerFinished.Store(true)
				return nil
			}
		})
	}
	mustErr(t, w.runWindow(t.Context(), func(_ context.Context, view func() View, _ <-chan struct{}) error {
		_ = view()
		mustErrIf(t, w.services.SpeakText == nil, "runWindow did not install SpeakText")
		w.services.SpeakText(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello"}, func(nativeui.ServiceResult) {})
		<-started
		return nil
	}))
	mustErrIf(t, !workerFinished.Load(), "runWindow returned before speech worker finished")
	mustErrIf(t, !stopSawFinished.Load(), "controller.Shutdown ran before speechWorkers.Wait completed")
	errVal, _ := workerCtxErr.Load().(error)
	mustErrIf(t, !errors.Is(errVal, context.Canceled), "runWindow did not cancel speech lifetime context: err=%v", errVal)
}

func TestScreensOCRSettlesAndRestoresFocus(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	mustErr(t, err)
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
			mustErrLogIf(t, request.Values["body"] != "unsaved draft", "OCR replaced the draft")
			if outcome.OCR != nil {
				return nativeui.Result{Announcement: outcome.OCR.Text}, nil
			}
			return nativeui.Result{}, nil
		}},
	})
	mustErr(t, err)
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
			mustErrLogIf(t, strings.Contains(reply, "private.png") || strings.Contains(reply, `"data":`), "the OCR source escaped through JSON")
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
		mustErrIf(t, !bytes.Equal(request.Image.Data, sample), "recognizer received a different image")
	}
	h.refresh()
	mustErrIf(t, calls != 0, "negotiating OCR started recognition")
	h.typeInto("pane0-field-body", "unsaved draft")
	mustErrIf(t, !h.s.request("pane0-field-body"), "could not focus the editor")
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
	mustErrIf(t, calls != 2 || len(outcomes) != 1 || !h.w.controller.RecognizingText(), "cancelled callback reached the newer request")
	answer(ocr.Result{Text: "SAMPLE TEXT"}, nil)
	h.refresh()
	if len(outcomes) != 2 || outcomes[1].OCR == nil || outcomes[1].OCR.Text != "SAMPLE TEXT" || h.status() != "SAMPLE TEXT" || h.s.focus != "pane0-field-body" {
		t.Fatalf("OCR completion or focus: %+v, %q, %q", outcomes, h.status(), h.s.focus)
	}
	h.press("pane0-do-recognize")
	answer(ocr.Result{}, ocr.ErrUnavailable)
	h.refresh()
	mustErrIf(t, len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectUnsupported || outcomes[2].OCR != nil, "unavailable recognizer did not settle: %+v", outcomes)
	current, _ := h.w.controller.State(0)
	mustErrIf(t, current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty, "OCR changed the editor: %+v", current)
	h.press("pane0-do-recognize")
	closeAnswer := answer
	closed := 0
	h.w.controller.Close(func() { closed++ })
	h.refresh()
	if worker.Err() != context.Canceled || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("window close did not cancel OCR: worker %v, outcomes %+v", worker.Err(), outcomes)
	}
	mustErrIf(t, closed != 0 || !h.has("ask-keep"), "window close did not wait for the draft decision after cancelling OCR")
	h.press("ask-keep")
	closeAnswer(ocr.Result{Text: "late after close"}, nil)
	mustErrIf(t, closed != 1 || len(outcomes) != 4, "expected one close and no late OCR outcome: %d closes, outcomes %+v", closed, outcomes)
	h.press("pane0-do-recognize")
	mustErr(t, h.w.controller.Shutdown())
	answer(ocr.Result{Text: "owner closed"}, nil)
	mustErrIf(t, worker.Err() == nil || h.w.controller.Busy() || len(outcomes) != 4, "closing the owner did not revoke OCR and discard its result")
}

func TestScreenNetworkStatus(t *testing.T) {
	if services := platformServices(nil); services.NetworkStatus != nil {
		t.Fatal("network status installed without a post callback")
	}
	services := platformServices(func(func()) {})
	mustErrIf(t, (services.NetworkStatus != nil) != (runtime.GOOS == "windows"), "unexpected network status availability on %s: %v", runtime.GOOS, services.NetworkStatus != nil)
	f := framefixture.NewNetwork(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name:  "Network",
		ID:    "dev.example.network",
		Start: f.Start,
		Stop:  f.Stop,
		Root:  f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	var pending []func(network.Result, error)
	h.w.services = nativeframe.DesktopServices{NetworkStatus: func(answer func(network.Result, error)) { pending = append(pending, answer) }}
	h.refresh()
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}),
		"unexpected hello: %+v", hello)
	mustErrIf(t, len(pending) != 0, "opening the screen queried network status")
	initial, _ := h.w.controller.State(0)
	const draft = "draft notes while offline"
	h.typeInto("pane0-field-body", draft)
	h.press("pane0-do-network")
	if len(pending) != 1 || !h.w.controller.Busy() {
		t.Fatalf("expected one pending network snapshot, got %d (busy=%v)", len(pending), h.w.controller.Busy())
	}
	want := network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}
	h.w.post(func() { pending[0](want, nil) })
	h.refresh()
	if h.w.controller.Busy() || len(f.Calls) != 1 || h.status() != "Connected to a network." || f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want {
		t.Fatalf("connected outcome=%+v status=%q busy=%v", f.Calls, h.status(), h.w.controller.Busy())
	}
	state, _ := h.w.controller.State(0)
	mustErrIf(t, !state.Dirty || state.Instance != initial.Instance || state.Values["body"] != draft, "editor after connected snapshot: %+v", state)
	h.press("pane0-do-network")
	mustErrIf(t, len(pending) != 2, "expected second pending snapshot, got %d", len(pending))
	h.w.post(func() { pending[1](network.Result{Transport: "none"}, nil) })
	h.refresh()
	if len(f.Calls) != 2 || h.status() != "No network connection." || f.Calls[1].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[1].Outcome.Network == nil || *f.Calls[1].Outcome.Network != (network.Result{Transport: "none"}) {
		t.Fatalf("disconnected outcome=%+v status=%q", f.Calls, h.status())
	}
	h.press("pane0-do-network")
	if len(pending) != 3 {
		t.Fatalf("expected third pending snapshot, got %d (busy=%v status=%q)", len(pending), h.w.controller.Busy(), h.status())
	}
	h.w.post(func() { pending[2](network.Result{}, errors.New("nlm unavailable")) })
	h.refresh()
	if len(f.Calls) != 3 || h.status() != "Could not read the network status." || f.Calls[2].Outcome.Status != nativeui.EffectFailed || f.Calls[2].Outcome.Network != nil {
		t.Fatalf("failed outcome=%+v status=%q", f.Calls, h.status())
	}
	h.press("pane0-do-network")
	mustErrIf(t, len(pending) != 4, "expected fourth pending snapshot, got %d", len(pending))
	mustErr(t, h.w.controller.Shutdown())
	h.w.post(func() { pending[3](want, nil) })
	mustErrIf(t, len(f.Calls) != 3, "late snapshot after shutdown ran continuation: %d", len(f.Calls))
}
