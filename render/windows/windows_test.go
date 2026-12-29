package windows

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/renderertest"

	"bytes"
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"flag"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestGlyphsCoverEveryIcon(t *testing.T) {
	for _, icon := range []nativeui.Icon{nativeui.IconAdd, nativeui.IconCompose, nativeui.IconInfo, nativeui.IconShare, nativeui.IconFile, nativeui.IconPhoto,
		nativeui.IconAudio, nativeui.IconNotes, nativeui.IconSettings, nativeui.IconRefresh, nativeui.IconDevice, nativeui.IconBuild} {
		if glyph := Glyphs[icon]; glyph < 0xe000 || glyph > 0xf8ff {
			t.Errorf("%s: glyph %#x is not in the private use area icon fonts use", icon, glyph)
		}
	}
}

func TestRendererAdvertises(t *testing.T) {
	mustErrLogIf(t, renderer.Name != "win32", "name %q", renderer.Name)
	for _, capability := range []nativeui.Capability{nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityDrafts, nativeui.CapabilityAnnouncement,
		nativeui.CapabilityPresentation, nativeui.CapabilitySheets, nativeui.CapabilityLive} {
		mustErrLogIf(t, renderer.Capabilities[capability] != nativeui.SupportAvailable, "%s is not advertised", capability)
	}
}

func TestButtonRowsNeverOverlap(t *testing.T) {
	lefts, rows := buttonRows(5, 246, 64, 4)
	mustErrIf(t, !slices.Equal(lefts, []int{46, 114, 182, 114, 182}) || !slices.Equal(rows, []int{0, 0, 0, 1, 1}), "lefts %v rows %v", lefts, rows)
	for count := 1; count <= 16; count++ {
		lefts, rows := buttonRows(count, 246, 64, 4)
		for i := range count {
			if lefts[i] < 0 || lefts[i]+64 > 246 {
				t.Fatalf("%d buttons: button %d at %d leaves the room", count, i, lefts[i])
			}
			for j := range i {
				mustErrIf(t, rows[i] == rows[j] && lefts[i] < lefts[j]+64+4 && lefts[j] < lefts[i]+64+4, "%d buttons: %d and %d overlap", count, i, j)
			}
		}
	}
}

func TestDropPaneIndex(t *testing.T) {
	optedIn := nativeframe.PaneView{FileDrop: &nativeframe.FileDropTarget{}}
	for _, test := range []struct {
		name  string
		frame nativeframe.Frame
		want  int
	}{
		{"no screen", nativeframe.Frame{}, -1},
		{"single pane or sheet window", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}}, 0},
		{"front pane", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn, optedIn}}, 1},
		{"front pane without opt-in", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn, {}}}, -1},
		{"window behind sheet", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}, Sheet: &nativeframe.SheetView{Pane: optedIn}}, -1},
		{"busy window", nativeframe.Frame{Panes: []nativeframe.PaneView{optedIn}, Busy: true}, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropPaneIndex(test.frame); got != test.want {
				t.Fatalf("drop pane index = %d, want %d", got, test.want)
			}
		})
	}
}

func TestDropPointInPane(t *testing.T) {
	front := image.Rect(360, 48, 1000, 600)
	clientBounds := image.Rect(0, 0, 660, 520)
	for _, test := range []struct {
		name          string
		at            image.Point
		client, sheet bool
		want          bool
	}{
		{"front pane", image.Pt(360, 48), true, false, true},
		{"inactive pane", image.Pt(100, 160), true, false, false},
		{"above the pane", image.Pt(500, 47), true, false, false},
		{"right edge", image.Pt(1000, 300), true, false, false},
		{"nonclient", image.Pt(500, 300), false, false, false},
		{"inside the sheet client area", image.Pt(5, 5), true, true, true},
		{"outside the sheet client area", image.Pt(675, 100), true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := dropPointInPane(test.at, test.client, test.sheet, front, clientBounds); got != test.want {
				t.Fatalf("drop accepted = %t, want %t", got, test.want)
			}
		})
	}
}

type dropTargetSurface struct {
	nativeframe.Surface
	t *testing.T
}

func (*dropTargetSurface) Changed() {}

func (*dropTargetSurface) After(time.Duration, func()) func() { return func() {} }

func (s *dropTargetSurface) Alert(message string) { s.t.Fatal(message) }

func (s *dropTargetSurface) StreamFile(string, nativeui.FileRequest, func(nativeui.FileResult)) {
	s.t.Fatal("looking at drop targets must not open a chooser")
}

func TestDropTargetMatchesOnlyTheDisplayedRevision(t *testing.T) {
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", FileDropAction: "import",
				Actions: []nativeui.Action{{ID: "import", Label: "Import"}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
		},
		Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			t.Fatal("checking a target started an action")
			return nativeui.Result{}, nil
		}},
	})
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	controller := nativeframe.NewController(nativeframe.Renderer{
		Name: "win32", FileDrop: true,
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityFiles: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		},
	}, nativeframe.App{
		Root: app.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(wire string) (string, error) { return runtime.CommandJSON(t.Context(), wire) },
	}, &dropTargetSurface{t: t}, func(work func() func()) { work()() })
	t.Cleanup(func() {
		if err := controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	controller.Start(t.TempDir())
	pane := controller.Frame(false).Panes[0]
	mustErrIf(t, pane.FileDrop == nil || !matchesDropTarget(pane, *pane.FileDrop), "the displayed drop target was not recognized")
	captured := *pane.FileDrop
	controller.Edit(0, "body", "changed after the drop")
	pane = controller.Frame(false).Panes[0]
	mustErrIf(t, pane.FileDrop == nil || matchesDropTarget(pane, captured) || !matchesDropTarget(pane, *pane.FileDrop),
		"the previously captured drop must not follow the edit to the new revision")
	pane.FileDrop = nil
	mustErrIf(t, matchesDropTarget(pane, captured), "accepted a drop after its target was removed")
}

func TestPreviewEscape(t *testing.T) {
	for _, test := range []struct {
		name             string
		sheet            bool
		kind             int
		repeated         bool
		handled, dismiss bool
	}{
		{"preview in sheet", true, mediaText, false, true, true},
		{"held Escape in preview", true, mediaText, true, true, false},
		{"preview outside sheet", false, mediaText, false, false, false},
		{"card in sheet", true, mediaFile, false, false, false},
		{"image in sheet", true, mediaImage, false, false, false},
		{"ordinary control in sheet", true, -1, false, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			handled, dismiss := previewEscape(test.sheet, test.kind, test.repeated)
			mustErrIf(t, handled != test.handled || dismiss != test.dismiss, "handled = %t, dismiss = %t, want %t, %t", handled, dismiss, test.handled, test.dismiss)
		})
	}
}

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
	mustErr(t, png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))))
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
			mustErrIf(t, probes != 1 || recognizeCalls != 0, "probes=%d recognizeCalls=%d, want 1 and 0", probes, recognizeCalls)
			mustErrIf(t, (handler != nil) != available, "handler installed = %t, want %t", handler != nil, available)
			var contract nativeui.Contract
			appDef, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
					contract, _ = nativeui.RendererContract(ctx)
					return nativeui.Screen{Title: "Home", Text: "Sample"}, nil
				},
			})
			mustErr(t, err)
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
			mustErrIf(t, gotCap != available || gotOp != available || gotContract != available, "available=%t: hello cap=%t op=%t contract=%t", available, gotCap, gotOp, gotContract)
			mustErrIf(t, recognizeCalls != 0, "opening the screen started recognition")
		})
	}
}

func TestWin32OCRServiceDispatchCancelAndParentStop(t *testing.T) {
	var pngBytes bytes.Buffer
	mustErr(t, png.Encode(&pngBytes, image.NewGray(image.Rect(0, 0, 8, 8))))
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
	mustErr(t, err)
	var rt *nativeui.Runtime
	app := App{
		Name: "OCR", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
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
	mustErrIf(t, !c.Started(), "controller did not start")
	replyText, replyErr = "SAMPLE TEXT", nil
	c.Action(0, ocr.Recognize)
	workerCtx := <-started
	mustErrIf(t, !c.RecognizingText() || workerCtx.Err() != nil, "OCR worker did not start off the UI thread")
	release <- struct{}{}
	(<-posted)()
	mustErrIf(t, c.RecognizingText() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted || outcomes[0].OCR == nil || outcomes[0].OCR.Text != "SAMPLE TEXT",
		"unexpected completion: outcomes=%+v", outcomes)
	c.Action(0, ocr.Recognize)
	workerCtx = <-started
	c.CancelTextRecognition()
	if !errors.Is(workerCtx.Err(), context.Canceled) || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("cancellation failed: err=%v outcomes=%+v", workerCtx.Err(), outcomes)
	}
	(<-posted)()
	mustErrIf(t, len(outcomes) != 2, "late cancelled callback reached continuation: %+v", outcomes)
	c.Action(0, ocr.Recognize)
	workerCtx = <-started
	cancelParent()
	workers.Wait()
	if !errors.Is(workerCtx.Err(), context.Canceled) {
		t.Fatalf("parent cancellation did not stop worker: %v", workerCtx.Err())
	}
	mustErr(t, c.Shutdown())
	for len(posted) > 0 {
		(<-posted)()
	}
	mustErrIf(t, len(outcomes) != 2, "post-shutdown callback reached continuation: %+v", outcomes)
}

type fakeOCRCanceller struct {
	recognizing bool
	cancels     int
}

func (f *fakeOCRCanceller) RecognizingText() bool { return f.recognizing }

func (f *fakeOCRCanceller) CancelTextRecognition() { f.cancels++; f.recognizing = false }

func TestWin32OCRCancelAndTeardownHelpers(t *testing.T) {
	// Escape keydown (WM_KEYDOWN 0x1b): cancels active OCR on fresh press, swallows auto-repeat, ignores when idle.
	var nilCanceller ocrCanceller
	mustErrIf(t, ocrEscapeKey(nilCanceller, 0), "nil controller must not handle Escape")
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
	mustErrIf(t, ocrCommandCancel(nilCanceller, 0, cancelID, cancelID), "nil controller must not handle IDCANCEL")
	f = &fakeOCRCanceller{recognizing: false}
	mustErrIf(t, ocrCommandCancel(f, 0, cancelID, cancelID) || f.cancels != 0, "idle IDCANCEL should not handle or cancel")
	f.recognizing = true
	mustErrIf(t, ocrCommandCancel(f, 1, cancelID, cancelID) || f.cancels != 0, "IDCANCEL with non-zero control should not cancel OCR")
	mustErrIf(t, ocrCommandCancel(f, 0, cancelID+1, cancelID) || f.cancels != 0, "non-IDCANCEL command should not cancel OCR")
	if !ocrCommandCancel(f, 0, cancelID, cancelID) || f.cancels != 1 || f.recognizing {
		t.Fatalf("IDCANCEL while recognizing should cancel: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}
	mustErrIf(t, ocrButtonCancel(f, false) || f.cancels != 1, "non-OCR button should not cancel OCR")
	mustErrIf(t, !ocrButtonCancel(nilCanceller, true), "kindCancelOCR button should be handled even if controller is nil")
	f.recognizing = true
	if !ocrButtonCancel(f, true) || f.cancels != 2 || f.recognizing {
		t.Fatalf("kindCancelOCR button click should cancel OCR: cancels=%d recognizing=%v", f.cancels, f.recognizing)
	}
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
	mustErrIf(t, !workerSawCancel, "stopOCRWorkers did not cancel worker context before returning")
}

func TestPDFViewerNavigation(t *testing.T) {
	doc := &files.Document{Name: "map.pdf"}
	owner := testPDFFrame("attachment", doc)
	frame := func() nativeframe.Frame { return owner }
	ignored := func() {}
	var work func() func()
	run := func(request func() func()) { work = request }
	page := image.NewRGBA(image.Rect(0, 0, 10, 10))
	broken := errors.New("page render failed")
	viewer := pdfViewer{decode: func(_ context.Context, got *files.Document, index uint32) (image.Image, uint32, error) {
		mustErrIf(t, got != doc, "decode got a different document")
		if index == 1 {
			return nil, 0, broken
		}
		return page, 2, nil
	}}
	mustErrIf(t, rendererWithPDF(nil).Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable ||
		rendererWithPDF(viewer.decode).Capabilities[nativeui.CapabilityPDFPreview] != nativeui.SupportAvailable ||
		renderer.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable,
		"the PDF capability did not follow decoder availability")
	owner.Busy = true
	viewer.open(frame, "attachment", doc, 0, run, ignored)
	owner.Busy = false
	copied := *doc
	viewer.open(frame, "attachment", &copied, 0, run, ignored)
	viewer.open(frame, "editor", doc, 0, run, ignored)
	viewer.open(frame, "attachment", doc, 1, run, ignored)
	mustErrIf(t, work != nil, "invalid page requests reached the worker")
	viewer.open(frame, "attachment", doc, 0, run, ignored)
	work()()
	work = nil
	preview := viewer.current
	if p := preview.page; p == nil || p.index != 0 || p.total != 2 || p.bitmap != page {
		t.Fatalf("unexpected first page %+v", p)
	}
	viewer.open(frame, "attachment", doc, 2, run, ignored)
	mustErrIf(t, work != nil, "an out-of-range page reached the worker")
	viewer.open(frame, "attachment", doc, 1, run, ignored)
	work()()
	if p := preview.page; p.index != 0 || p.bitmap != page || !errors.Is(preview.err, broken) {
		t.Fatal("a failed page change replaced the last good bitmap")
	}
}

func TestPDFViewerDiscardsCompletedWorkAfterOwnerChanges(t *testing.T) {
	doc := &files.Document{Name: "map.pdf"}
	active := testPDFFrame("attachment", doc)
	frame := func() nativeframe.Frame { return active }
	viewer := pdfViewer{decode: func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		deadline, ok := ctx.Deadline()
		mustErrIf(t, !ok || time.Until(deadline) > 10*time.Second, "decode did not inherit the preview deadline")
		return image.NewRGBA(image.Rect(0, 0, 10, 10)), 1, nil
	}}
	var work func() func()
	run := func(request func() func()) { work = request }
	viewer.open(frame, "attachment", doc, 0, run, func() {})
	stale := work()
	old := viewer.current
	replacement := *doc
	active = testPDFFrame("attachment", &replacement)
	viewer.open(frame, "attachment", &replacement, 0, func(func() func()) {
		t.Fatal("more than one PDF worker was admitted")
	}, func() {})
	stale()
	mustErrIf(t, viewer.working || viewer.current != nil || old.page != nil, "the completed page was installed after owner loss")
	viewer.open(frame, "attachment", &replacement, 0, run, func() {})
	work()()
	mustErrIf(t, viewer.current == nil || viewer.current.document != &replacement || viewer.current.page == nil, "the new owner could not render after the old request returned")
}

func TestPDFViewerCancelsInFlightPageWhenPreviewCloses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(*pdfViewer, *nativeframe.Frame)
	}{
		{"owner lost", func(v *pdfViewer, active *nativeframe.Frame) {
			*active = nativeframe.Frame{}
			v.reconcile(*active)
		}},
		{"window closed", func(v *pdfViewer, _ *nativeframe.Frame) { v.clear() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &files.Document{Name: "map.pdf"}
			active := testPDFFrame("attachment", doc)
			frame := func() nativeframe.Frame { return active }
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			viewer := pdfViewer{decode: func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
				started <- ctx
				<-release
				return image.NewRGBA(image.Rect(0, 0, 10, 10)), 1, nil
			}}
			var work func() func()
			viewer.open(frame, "attachment", doc, 0, func(request func() func()) { work = request }, func() {})
			mustErrIf(t, work == nil, "the first page did not reach the worker")
			done := make(chan func(), 1)
			go func() { done <- work() }()
			ctx := <-started
			if ctx.Err() != nil {
				t.Fatalf("the page context ended before the preview closed: %v", ctx.Err())
			}
			tc.close(&viewer, &active)
			err := ctx.Err()
			close(release)
			(<-done)()
			mustErrIf(t, !errors.Is(err, context.Canceled), "closing the preview left the page context %v, want %v", err, context.Canceled)
			mustErrIf(t, viewer.working || viewer.current != nil, "the cancelled page was installed after the preview closed")
		})
	}
}

func testPDFFrame(key string, doc *files.Document) nativeframe.Frame {
	return nativeframe.Frame{Sheet: &nativeframe.SheetView{Pane: nativeframe.PaneView{
		Key: key, Media: []nativeframe.MediaView{{Preview: &nativeframe.MediaPreviewView{PDF: doc}}},
	}}}
}

func TestPrintOwnerCurrent(t *testing.T) {
	type owner struct{ name string }
	sheet, other := &owner{"sheet"}, &owner{"other"}
	for _, test := range []struct {
		name                   string
		current                uintptr
		target, registered     *owner
		closing, targetClosing bool
		want                   bool
	}{
		{name: "owner unchanged", current: 7, target: sheet, registered: sheet, want: true},
		{name: "no target window", current: 7},
		{name: "window closing", current: 7, target: sheet, registered: sheet, closing: true},
		{name: "target closing", current: 7, target: sheet, registered: sheet, targetClosing: true},
		{name: "another dialog owner", current: 8, target: sheet, registered: sheet},
		{name: "owner destroyed", current: 7, target: sheet},
		{name: "handle reused", current: 7, target: sheet, registered: other},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := printOwnerCurrent(7, test.current, test.target, test.registered, test.closing, test.targetClosing); got != test.want {
				t.Fatalf("printOwnerCurrent = %t, want %t", got, test.want)
			}
		})
	}
}

var update = flag.Bool("update", false, "rewrite the manifest resource objects in manifest/")

func TestManifestObjects(t *testing.T) {
	for goarch, target := range coffMachines {
		want, err := ManifestResource(goarch, []byte(Manifest))
		mustErr(t, err)
		path := filepath.Join("manifest", "rsrc_windows_"+goarch+".syso")
		if *update {
			mustErr(t, os.WriteFile(path, want, 0o644))
		}
		got, err := os.ReadFile(path)
		mustErrIf(t, err != nil, "%v (run with -update to write it)", err)
		mustErrLogIf(t, !bytes.Equal(got, want), "%s is out of date; run go test ./render/windows -run TestManifestObjects -update", path)
		file, err := pe.NewFile(bytes.NewReader(got))
		mustErrf(t, err, "%s", path)
		mustErrIf(t, file.Machine != target.machine || len(file.Sections) != 1 || file.Sections[0].Name != ".rsrc",
			"%s: machine %#x, sections %d", path, file.Machine, len(file.Sections))
		section := file.Sections[0]
		mustErrIf(t, len(section.Relocs) != 1 || section.Relocs[0].VirtualAddress != 72 || section.Relocs[0].Type != target.relocation, "%s: relocations %+v", path, section.Relocs)
		data, err := section.Data()
		mustErr(t, err)
		mustErrLogIf(t, !bytes.Contains(data, []byte("Microsoft.Windows.Common-Controls")) || !bytes.Contains(data, []byte("PerMonitorV2")), "%s: manifest text missing", path)
	}
	if _, err := ManifestResource("mips", nil); err == nil {
		t.Error("ManifestResource accepted an architecture Windows does not run on")
	}
}

type portableSpeechSurface struct {
	services nativeframe.DesktopServices
}

func (*portableSpeechSurface) Changed() {}

func (*portableSpeechSurface) Alert(string) {}

func (*portableSpeechSurface) Ask(nativeframe.LeavePrompt, func(string)) {}

func (*portableSpeechSurface) Present(nativeframe.PresentView, func(string, []string)) {}

func (*portableSpeechSurface) After(time.Duration, func()) func() { return func() {} }

func (s *portableSpeechSurface) DesktopServices() nativeframe.DesktopServices { return s.services }

func TestWindowVisibilityCancelsActiveSpeech(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Speech",
				Actions: []nativeui.Action{{ID: "speak", Label: "Speak", Primary: true}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}}, Draft: &nativeui.Draft{Key: "speech"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"speak": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:     "speak",
					Speech: &speech.Request{Operation: speech.Speak, Text: req.Values["body"]},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"speak": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	app := App{
		Name: "Speech",
		ID:   "dev.example.speech",
		Root: appDef.Root,
		Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	var gotCtx context.Context
	calls := 0
	surface := &portableSpeechSurface{
		services: nativeframe.DesktopServices{
			SpeakText: func(ctx context.Context, _ speech.Request, _ func(nativeui.ServiceResult)) {
				calls++
				gotCtx = ctx
			},
		},
	}
	c := nativeframe.NewController(renderer, app, surface, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	defer c.Shutdown()
	c.Edit(0, "body", "unsaved draft")
	c.Action(0, "speak")
	if calls != 1 || !c.SpeakingText() || gotCtx.Err() != nil {
		t.Fatalf("speech did not start: calls=%d speaking=%t", calls, c.SpeakingText())
	}
	minCtx := gotCtx
	applyWindowSizeVisibility(c, sizeMinimized)
	if minCtx.Err() != context.Canceled || c.SpeakingText() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled {
		t.Fatalf("SIZE_MINIMIZED did not cancel speech: err=%v speaking=%t outcomes=%+v", minCtx.Err(), c.SpeakingText(), outcomes)
	}
	if st, _ := c.State(0); !st.Dirty || st.Values["body"] != "unsaved draft" {
		t.Fatalf("minimize disturbed draft: %+v", st)
	}
	c.Action(0, "speak")
	if calls != 1 || c.SpeakingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("speech started while minimized: calls=%d speaking=%t outcomes=%+v", calls, c.SpeakingText(), outcomes)
	}
	applyWindowSizeVisibility(c, sizeRestored)
	c.Action(0, "speak")
	if calls != 2 || !c.SpeakingText() || gotCtx.Err() != nil {
		t.Fatalf("speech did not resume after restore: calls=%d speaking=%t", calls, c.SpeakingText())
	}
	hideCtx := gotCtx
	applyWindowShowVisibility(c, false, false)
	if hideCtx.Err() != context.Canceled || c.SpeakingText() || len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("hiding window did not cancel speech: err=%v speaking=%t outcomes=%+v", hideCtx.Err(), c.SpeakingText(), outcomes)
	}
	applyWindowShowVisibility(c, true, true)
	c.Action(0, "speak")
	mustErrIf(t, calls != 2 || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled, "speech started while shown+minimized: calls=%d outcomes=%+v", calls, outcomes)
	applyWindowShowVisibility(c, true, false)
	c.Action(0, "speak")
	if calls != 3 || !c.SpeakingText() {
		t.Fatalf("speech did not start after visible restore: calls=%d speaking=%t", calls, c.SpeakingText())
	}
}

func TestSharedScreenContract(t *testing.T) { renderertest.Check(t, renderer) }
