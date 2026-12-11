package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreensSpeechDiscoveryDispatchAndTeardown(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Speech",
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}},
					Draft:  &nativeui.Draft{Key: "speech"},
				},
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
	if err != nil {
		t.Fatal(err)
	}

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
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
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
	if calls != 0 {
		t.Fatal("negotiating speech started playback")
	}
	if hello == nil || hello.Capabilities[nativeui.CapabilityTextToSpeech] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) ||
		hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable {
		t.Fatalf("unexpected GPU speech hello: %+v", hello)
	}

	h.typeInto("pane0-field-body", "unsaved draft")
	if !h.s.request("pane0-field-body") {
		t.Fatal("could not focus the editor")
	}
	initial, _ := h.w.controller.State(0)

	// Start speaking -> dialog appears with Cancel button focused.
	h.press("pane0-do-speak")
	if calls != 1 || workerCtx.Err() != nil || gotReq.Text != "unsaved draft" || gotReq.Language != "en-US" || h.s.focus != "speech-cancel" {
		t.Fatalf("speech did not start with cancel dialog: calls=%d req=%+v focus=%q", calls, gotReq, h.s.focus)
	}

	// Cancel via Cancel control -> purges speech, settles cancelled, restores focus.
	late := answer
	h.press("speech-cancel")
	if workerCtx.Err() != context.Canceled || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled || h.s.focus != "pane0-field-body" {
		t.Fatalf("cancel failed: err=%v outcomes=%+v focus=%q", workerCtx.Err(), outcomes, h.s.focus)
	}

	// Start again, send stale completion from cancelled utterance (must be ignored), then complete.
	h.press("pane0-do-speak")
	late(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "stale"})
	if calls != 2 || len(outcomes) != 1 || !h.w.controller.SpeakingText() {
		t.Fatal("stale completion disturbed newer speech request")
	}
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	h.refresh()
	if len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCompleted || h.status() != "Speech finished." || h.s.focus != "pane0-field-body" {
		t.Fatalf("completion or focus: outcomes=%+v status=%q focus=%q", outcomes, h.status(), h.s.focus)
	}

	// Unsupported language settles cleanly without disturbing draft.
	h.press("pane0-do-speak")
	answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The text-to-speech engine does not support this language."})
	h.refresh()
	if len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported did not settle: %+v", outcomes)
	}
	current, _ := h.w.controller.State(0)
	if current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty {
		t.Fatalf("speech disturbed editor: %+v", current)
	}

	// Window iconify/hidden cancels active speech, dismisses the dialog, preserves the draft,
	// and restoring re-enables speech.
	h.press("pane0-do-speak")
	hideCtx := workerCtx
	if h.view.visibility == nil || !h.view.visibility(false) {
		t.Fatal("View.visibility(false) did not report a view change when cancelling speech")
	}
	if hideCtx.Err() != context.Canceled || h.w.controller.SpeakingText() || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("iconify/hide did not cancel speech: err=%v speaking=%t outcomes=%+v", hideCtx.Err(), h.w.controller.SpeakingText(), outcomes)
	}
	h.refresh()
	if h.has("speech-cancel") {
		t.Fatal("Speaking dialog stayed visible after window iconify/hide")
	}
	if current, _ := h.w.controller.State(0); current.Instance != initial.Instance || current.Values["body"] != "unsaved draft" || !current.Dirty {
		t.Fatalf("iconify/hide disturbed editor: %+v", current)
	}
	if h.view.visibility(true) {
		t.Fatal("restoring visibility without active speech unexpectedly requested a rebuild")
	}

	// Window close cancels speech first, then shows draft keep prompt.
	h.press("pane0-do-speak")
	closeAnswer := answer
	closed := 0
	h.w.controller.Close(func() { closed++ })
	h.refresh()
	if workerCtx.Err() != context.Canceled || len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled {
		t.Fatalf("Close did not cancel speech: err=%v outcomes=%+v", workerCtx.Err(), outcomes)
	}
	if closed != 0 || !h.has("ask-keep") {
		t.Fatal("Close did not wait for draft decision after cancelling speech")
	}
	h.press("ask-keep")
	closeAnswer(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if closed != 1 || len(outcomes) != 5 {
		t.Fatalf("expected one close and no late outcome: closed=%d outcomes=%+v", closed, outcomes)
	}

	// Shutdown cancels active speech and ignores late callback.
	h.press("pane0-do-speak")
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if workerCtx.Err() != context.Canceled || h.w.controller.Busy() || len(outcomes) != 5 {
		t.Fatal("Shutdown did not cancel speech and discard late callback")
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
		Command: func(payload string) (string, error) {
			return rt.CommandJSON(t.Context(), payload)
		},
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
				// Pause briefly before finishing so removing speechWorkers.Wait()
				// lets runWindow and controller.Shutdown() run ahead of worker exit.
				time.Sleep(40 * time.Millisecond)
				workerFinished.Store(true)
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
				workerFinished.Store(true)
				return nil
			}
		})
	}

	if err := w.runWindow(t.Context(), func(_ context.Context, view func() View, _ <-chan struct{}) error {
		_ = view()
		if w.services.SpeakText == nil {
			t.Fatal("runWindow did not install SpeakText")
		}
		w.services.SpeakText(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello"}, func(nativeui.ServiceResult) {})
		<-started
		// Return directly without going through the close flow so only
		// runWindow's cancelSpeech() and speechWorkers.Wait() stop and drain the worker.
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if !workerFinished.Load() {
		t.Fatal("runWindow returned before speech worker finished")
	}
	if !stopSawFinished.Load() {
		t.Fatal("controller.Shutdown ran before speechWorkers.Wait completed")
	}
	errVal, _ := workerCtxErr.Load().(error)
	if !errors.Is(errVal, context.Canceled) {
		t.Fatalf("runWindow did not cancel speech lifetime context: err=%v", errVal)
	}
}
