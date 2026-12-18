//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package windows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func pumpOCRUntil(t *testing.T, w *window, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
			if got == 0 {
				break
			}
			target := w
			if w.sheet != nil {
				target = w.sheet
			}
			if !target.translate(&msg) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		if done() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition did not settle")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func editSelection(edit uintptr) (uint32, uint32) {
	var start, end uint32
	send(edit, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
	return start, end
}

func TestMultiWindowCloseDuringOCR(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"secondary", "primary"} {
		for _, recognizing := range []bool{true, false} {
			mode := "busy command"
			if recognizing {
				mode = "OCR"
			}
			t.Run(name+"/"+mode, func(t *testing.T) {
				var outcomes []nativeui.EffectStatus
				appDef, err := nativeui.New("/", nativeui.Route{
					Path: "/",
					Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
						return nativeui.Screen{
							Title: "Editor",
							Form: &nativeui.Form{Fields: []nativeui.Field{
								{Key: "body", Kind: "text", Label: "Text", Value: "saved"},
							}},
							Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text"}},
						}, nil
					},
					Actions: map[string]nativeui.Handle{
						ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
							doc := files.Document{Name: "sample.png", MediaType: "image/png", Data: sample}
							return nativeui.Result{Service: &nativeui.ServiceRequest{
								ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc},
							}}, nil
						},
					},
					Services: map[string]nativeui.ServiceRespond{
						ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
							outcomes = append(outcomes, outcome.Status)
							return nativeui.Result{}, nil
						},
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				rt, err := nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				app := App{Name: "Editor", Root: appDef.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
					Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
				}
				main, second := &window{app: app}, &window{app: app}
				windows := &appWindows{main: main, secondary: second}
				target := second
				if name == "primary" {
					target = main
				}
				started := make(chan context.Context, 1)
				posted := make(chan func(), 1)
				workerLifetime, stopWorker := context.WithCancel(t.Context())
				t.Cleanup(func() {
					stopWorker()
					target.ocrWorkers.Wait()
				})
				prompts := 0
				holdReply := false
				for _, w := range []*window{main, second} {
					w.appWindows = windows
					surface := &portableOCRSurface{t: t}
					if w == target {
						surface.ask = func(nativeframe.LeavePrompt) string {
							prompts++
							if !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}) {
								t.Errorf("draft prompt preceded OCR cancellation: %v", outcomes)
							}
							return "" // Keep Editing.
						}
						surface.services.RecognizeText = ocrService(func() bool { return true }, workerLifetime, &w.ocrWorkers,
							func(apply func()) { posted <- apply },
							func(ctx context.Context, _ ocr.Request) (ocr.Result, error) {
								started <- ctx
								<-ctx.Done()
								return ocr.Result{}, ctx.Err()
							})
					}
					w.controller = nativeframe.NewController(renderer, app, surface, func(work func() func()) {
						apply := work()
						if w != target || !holdReply {
							apply()
						}
					})
					t.Cleanup(func() {
						if err := w.controller.Shutdown(); err != nil {
							t.Error(err)
						}
					})
				}
				main.controller.Start(t.TempDir())
				second.controller.Connect("/", func(err error) {
					if err != nil {
						t.Fatal(err)
					}
				})
				if !main.controller.Started() || !second.controller.Started() {
					t.Fatal("controllers did not start")
				}
				if recognizing {
					target.controller.Edit(0, "body", "unsaved draft")
				}
				holdReply = !recognizing
				target.controller.Action(0, ocr.Recognize)
				if !target.controller.Busy() || target.controller.RecognizingText() != recognizing {
					t.Fatalf("before close: busy=%t recognizing=%t", target.controller.Busy(), target.controller.RecognizingText())
				}
				var workerCtx context.Context
				if recognizing {
					select {
					case workerCtx = <-started:
					case <-time.After(5 * time.Second):
						t.Fatal("OCR worker did not start")
					}
				}
				target.requestClose()
				if !recognizing {
					if main.closing || second.closing || windows.quitting || prompts != 0 {
						t.Fatal("close advanced while a command was busy")
					}
					return
				}
				if !errors.Is(workerCtx.Err(), context.Canceled) || target.controller.RecognizingText() {
					t.Fatalf("close left OCR running: worker error=%v recognizing=%t", workerCtx.Err(), target.controller.RecognizingText())
				}
				(<-posted)()
				state, ok := target.controller.State(0)
				if prompts != 1 || target.closing || target.checkingClose || windows.quitting ||
					second.closing != (target == main) || !ok || !state.Dirty || state.Values["body"] != "unsaved draft" ||
					!slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}) {
					t.Fatalf("close after OCR: prompts=%d primary closed=%t secondary closed=%t quitting=%t outcomes=%v state=%+v",
						prompts, main.closing, second.closing, windows.quitting, outcomes, state)
				}
			})
		}
	}
}

func TestWindowOCRControlled(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("unavailable", func(t *testing.T) {
		usePrivateTestDesktop(t)
		var hello *nativeui.Hello
		var contract nativeui.Contract
		appDef, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				contract, _ = nativeui.RendererContract(ctx)
				screen := nativeui.Screen{Title: "OCR", Text: "Sample"}
				if contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable {
					screen.Actions = []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}}
				}
				return screen, nil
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
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" {
					hello = cmd.Hello
				}
				return rt.CommandJSON(t.Context(), payload)
			},
		}
		w := newStreamWindow(t, app)
		if installed := w.services.RecognizeText != nil; installed != winhost.OCRAvailable() {
			t.Fatalf("OCR service installed = %t, want winhost.OCRAvailable() = %t", installed, winhost.OCRAvailable())
		}
		w.services.RecognizeText = nil
		dir := t.TempDir()
		w.bindController(dir)
		w.update()
		w.controller.Start(dir)
		pump(t, w)
		if hello == nil || hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable ||
			len(hello.Operations[nativeui.CapabilityOCR]) != 0 ||
			contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable ||
			shown(w.panes[0].primary.hwnd) {
			t.Fatalf("unavailable recognizer was advertised: hello=%+v contract=%+v", hello, contract)
		}
	})

	t.Run("controlled", func(t *testing.T) {
		usePrivateTestDesktop(t)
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
					doc := files.Document{Name: "private.png", MediaType: "image/png", Data: bytes.Clone(sample)}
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
					doc := files.Document{Name: "sheet.png", MediaType: "image/png", Data: bytes.Clone(sample)}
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
			Name: "Editor", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
			Start: func(dir string) error {
				drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
				if err != nil {
					return err
				}
				rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
				return err
			},
			Command: func(payload string) (string, error) {
				reply, err := rt.CommandJSON(t.Context(), payload)
				if strings.Contains(reply, "private.png") || strings.Contains(reply, `"data":`) {
					t.Error("the OCR source escaped through JSON")
				}
				return reply, err
			},
		}

		type ocrJob struct {
			ctx     context.Context
			release chan struct{}
			result  ocr.Result
			err     error
		}
		started := make(chan *ocrJob, 8)
		var mu sync.Mutex
		calls := 0

		w := newStreamWindow(t, app)
		if w.cancelOCR != nil {
			w.cancelOCR()
			w.ocrWorkers.Wait()
		}
		ocrCtx, cancelOCR := context.WithCancel(t.Context())
		w.cancelOCR = cancelOCR
		w.services.RecognizeText = ocrService(
			func() bool { return true },
			ocrCtx,
			&w.ocrWorkers,
			w.post,
			func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
				mu.Lock()
				calls++
				mu.Unlock()
				if !bytes.Equal(req.Image.Data, sample) {
					return ocr.Result{}, errors.New("recognizer received a different image")
				}
				job := &ocrJob{ctx: ctx, release: make(chan struct{})}
				started <- job
				<-job.release
				return job.result, job.err
			},
		)

		dir := t.TempDir()
		w.bindController(dir)
		w.update()
		w.controller.Start(dir)
		pump(t, w)

		p := w.panes[0]
		body := control(t, p, "body")
		const draft = "unsaved draft"
		setText(body, draft)
		setFocus.Call(body)
		send(body, 0x00b1, 2, 6) // EM_SETSEL
		initial, _ := w.controller.State(0)

		// 1. Cancel via button while window stays responsive; discard late result.
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job1 := <-started
		// A second click while OCR is running must not start another worker.
		click(w, w.hwnd, p.primary)
		// Message queue responds while worker is blocked off the UI thread.
		send(w.hwnd, 0x0000, 0, 0) // WM_NULL
		if !shown(w.ocrCancel.hwnd) || windowText(w.status) != "Recognizing text…" || focused() != w.ocrCancel.hwnd {
			t.Fatalf("active OCR UI: cancel shown=%t status=%q focus=%#x want %#x", shown(w.ocrCancel.hwnd), windowText(w.status), focused(), w.ocrCancel.hwnd)
		}
		click(w, w.hwnd, w.ocrCancel)
		pump(t, w)
		if !errors.Is(job1.ctx.Err(), context.Canceled) || shown(w.ocrCancel.hwnd) ||
			len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled ||
			focused() != body {
			t.Fatalf("button cancel: err=%v cancelShown=%t outcomes=%+v focus=%#x", job1.ctx.Err(), shown(w.ocrCancel.hwnd), outcomes, focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after cancel = (%d, %d), want (2, 6)", start, end)
		}
		// Release the cancelled worker to send a late result and verify it is ignored.
		job1.result = ocr.Result{Text: "stale result"}
		close(job1.release)
		pump(t, w)
		if len(outcomes) != 1 {
			t.Fatalf("late cancelled result reached continuation: %+v", outcomes)
		}

		// 2. Cancel via Escape restores focus and selection.
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job2 := <-started
		if !w.translate(&message{Window: w.ocrCancel.hwnd, Message: wmKeyDown, WParam: 0x1b}) {
			t.Fatal("Escape was not handled during OCR")
		}
		pump(t, w)
		close(job2.release)
		pump(t, w)
		if !errors.Is(job2.ctx.Err(), context.Canceled) || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled || focused() != body {
			t.Fatalf("Escape cancel: err=%v outcomes=%+v focus=%#x", job2.ctx.Err(), outcomes, focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after Escape = (%d, %d), want (2, 6)", start, end)
		}

		// 3. Normal completion settles recognized text, preserves draft, focus and selection.
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job3 := <-started
		job3.result = ocr.Result{Text: "SAMPLE TEXT"}
		close(job3.release)
		pump(t, w)
		if len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCompleted ||
			outcomes[2].OCR == nil || outcomes[2].OCR.Text != "SAMPLE TEXT" ||
			windowText(w.status) != "SAMPLE TEXT" || focused() != body || shown(w.ocrCancel.hwnd) {
			t.Fatalf("completion: outcomes=%+v status=%q focus=%#x", outcomes, windowText(w.status), focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after completion = (%d, %d), want (2, 6)", start, end)
		}

		// 4. Provider unavailable settles as unsupported.
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job4 := <-started
		job4.err = ocr.ErrUnavailable
		close(job4.release)
		pump(t, w)
		if len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectUnsupported || outcomes[3].OCR != nil || focused() != body {
			t.Fatalf("unavailable settlement: outcomes=%+v focus=%#x", outcomes, focused())
		}
		state, _ := w.controller.State(0)
		if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || windowText(body) != draft {
			t.Fatalf("editor state changed: %+v", state)
		}

		// 5. Window close cancels OCR first, then prompts for the dirty draft; Keep Editing stays open.
		asks := 0
		w.ask = func(prompt nativeframe.LeavePrompt) string {
			asks++
			return ""
		}
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job5 := <-started
		w.requestClose()
		pump(t, w)
		close(job5.release)
		pump(t, w)
		if !errors.Is(job5.ctx.Err(), context.Canceled) || asks != 1 || w.closing ||
			len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled || focused() != body {
			t.Fatalf("close during OCR: err=%v asks=%d closing=%t outcomes=%+v", job5.ctx.Err(), asks, w.closing, outcomes)
		}

		// 6. Modal sheet OCR: sheet shows Cancel button, and WM_CLOSE on the sheet cancels OCR and closes the sheet.
		w.controller.Action(0, "sheet")
		pump(t, w)
		if w.sheet == nil {
			t.Fatal("sheet did not open")
		}
		sheet := w.sheet
		idx := slices.IndexFunc(sheet.sheetButtons, func(b *button) bool { return b.action == ocr.Recognize })
		if idx < 0 {
			t.Fatal("Recognize text button missing from sheet")
		}
		click(sheet, sheet.hwnd, sheet.sheetButtons[idx])
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job6 := <-started
		if !shown(sheet.ocrCancel.hwnd) || windowText(sheet.status) != "Recognizing text…" || focused() != sheet.ocrCancel.hwnd {
			t.Fatalf("sheet OCR UI: cancel=%t status=%q focus=%#x", shown(sheet.ocrCancel.hwnd), windowText(sheet.status), focused())
		}
		send(sheet.hwnd, wmClose, 0, 0)
		pump(t, w)
		close(job6.release)
		pump(t, w)
		if !errors.Is(job6.ctx.Err(), context.Canceled) || w.sheet != nil || !isWindowEnabled(w.hwnd) ||
			len(outcomes) != 6 || outcomes[5].Status != nativeui.EffectCancelled {
			t.Fatalf("sheet close during OCR: err=%v sheet=%v enabled=%t outcomes=%+v", job6.ctx.Err(), w.sheet, isWindowEnabled(w.hwnd), outcomes)
		}

		// 7. Shutdown revokes in-flight OCR and discards its late completion.
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job7 := <-started
		if err := w.controller.Shutdown(); err != nil {
			t.Fatal(err)
		}
		job7.result = ocr.Result{Text: "after shutdown"}
		close(job7.release)
		w.ocrWorkers.Wait()
		w.drain()
		if !errors.Is(job7.ctx.Err(), context.Canceled) || w.controller.Busy() || len(outcomes) != 6 {
			t.Fatalf("shutdown during OCR: err=%v busy=%t outcomes=%+v", job7.ctx.Err(), w.controller.Busy(), outcomes)
		}
		mu.Lock()
		gotCalls := calls
		mu.Unlock()
		if gotCalls != 7 {
			t.Fatalf("worker call count = %d, want 7", gotCalls)
		}
	})
}

func TestWindowOCRLive(t *testing.T) {
	if !winhost.OCRAvailable() {
		t.Skip("Windows OCR or an installed profile language is unavailable")
	}
	usePrivateTestDesktop(t)
	app := App{
		Name:    "Gallery",
		ID:      "dev.example.gallery",
		Start:   gallerynative.Start,
		Stop:    gallerynative.Stop,
		Root:    gallerynative.Root,
		Command: gallerynative.Command,
	}
	w := newStreamWindow(t, app)
	if w.services.RecognizeText == nil {
		t.Fatal("Win32 window did not install live OCR service when winhost.OCRAvailable() is true")
	}
	dir := t.TempDir()
	w.bindController(dir)
	w.update()
	w.controller.Start(dir)
	pump(t, w)

	// Open the Device tab (index 3) and then the Text recognition row.
	deviceTab := slices.IndexFunc(w.frame.Tabs, func(tab nativeframe.TabView) bool { return tab.ID == "device" })
	if deviceTab < 0 {
		t.Fatalf("Device tab missing from Gallery: %+v", w.frame.Tabs)
	}
	w.controller.OpenTab(deviceTab)
	pump(t, w)
	ocrRow := slices.IndexFunc(w.frame.Panes[0].List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Text recognition" })
	if ocrRow < 0 {
		t.Fatalf("Text recognition row missing from Device tab: %+v", w.frame.Panes[0].List.Rows)
	}
	w.controller.OpenRow(0, ocrRow)
	pump(t, w)
	detail := w.panes[len(w.frame.Panes)-1]
	if !shown(detail.primary.hwnd) || detail.primary.action != ocr.Recognize {
		t.Fatalf("Recognize text action missing on Win32 Gallery OCR screen: heading=%q primary=%+v", detail.view.Heading, detail.view.Primary)
	}
	click(w, w.hwnd, detail.primary)
	pump(t, w)
	got := strings.TrimSpace(windowText(w.status))
	t.Logf("Win32 live OCR status: %q", got)
	if !strings.EqualFold(got, "SAMPLE TEXT") {
		t.Fatalf("Win32 live OCR status = %q, want SAMPLE TEXT", got)
	}
}
