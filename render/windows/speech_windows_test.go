package windows

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func pumpSpeechUntil(t *testing.T, w *window, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
			if got == 0 {
				break
			}
			if !w.translate(&msg) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		if ready() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for window condition")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWindowSpeechDiscoveryDispatchAndCloseCancellation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Editor",
				Actions: []nativeui.Action{
					{ID: "speak", Label: "Speak text", Primary: true},
				},
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved text"}},
					Draft:  &nativeui.Draft{Key: "editor"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"speak": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:     "speak",
					Speech: &speech.Request{Operation: speech.Speak, Text: req.Values["body"], Language: "en-US"},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"speak": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/secondary",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Secondary", Text: "Second window"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rt *nativeui.Runtime
	var hello *nativeui.Hello
	app := App{
		Name: "Editor",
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
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}

	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	defer w.destroy()

	if installed := w.DesktopServices().SpeakText != nil; installed != winhost.SpeechAvailable() {
		t.Fatalf("Win32 SpeakText installed = %t, want SpeechAvailable() = %t", installed, winhost.SpeechAvailable())
	}

	// Replace with controlled fake speaker for deterministic end-to-end Win32 dispatch & cancellation.
	var activeCtx context.Context
	var gotReq speech.Request
	var done func(nativeui.ServiceResult)
	calls := 0
	w.services = nativeframe.DesktopServices{
		SpeakText: func(ctx context.Context, req speech.Request, answer func(nativeui.ServiceResult)) {
			calls++
			activeCtx, gotReq, done = ctx, req, answer
		},
	}
	w.start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()

	if hello == nil || hello.Capabilities[nativeui.CapabilityTextToSpeech] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) ||
		hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable {
		t.Fatalf("unexpected Win32 speech hello: %+v", hello)
	}

	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "Draft café line"
	setText(body, draft)
	send(body, 0x00b1, 2, 7) // EM_SETSEL

	// Dispatch Speak from primary button; duplicate click while speaking must be ignored.
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	if calls != 1 || !w.controller.SpeakingText() || gotReq.Text != draft || gotReq.Language != "en-US" {
		t.Fatalf("Win32 speech dispatch failed: calls=%d speaking=%t req=%+v", calls, w.controller.SpeakingText(), gotReq)
	}
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return true })
	if calls != 1 {
		t.Fatalf("second click dispatched concurrent speech: calls=%d", calls)
	}

	// Complete playback and verify status, editor control, draft, and selection are preserved.
	done(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	pump(t, w)
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
	state, _ := w.controller.State(0)
	if len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted || windowText(w.status) != "Speech finished." ||
		state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft ||
		control(t, p, "body") != body || windowText(body) != draft || start != 2 || end != 7 {
		t.Fatalf("Win32 speech completion disturbed state: outcomes=%+v status=%q state=%+v sel=(%d,%d)", outcomes, windowText(w.status), state, start, end)
	}

	// Press Escape while speaking -> cancels active speech cleanly.
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	escCtx := activeCtx
	if !w.translate(&message{Window: body, Message: wmKeyDown, WParam: 0x1b}) {
		t.Fatal("Escape did not handle active speech cancellation")
	}
	pump(t, w)
	if escCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("Escape did not cancel speech: err=%v speaking=%t outcomes=%+v", escCtx.Err(), w.controller.SpeakingText(), outcomes)
	}

	// Minimizing the window (WM_SIZE SIZE_MINIMIZED) cancels active speech; restoring re-enables it.
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	minCtx := activeCtx
	send(w.hwnd, wmSize, sizeMinimized, 0)
	pump(t, w)
	if minCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("WM_SIZE SIZE_MINIMIZED did not cancel speech: err=%v speaking=%t outcomes=%+v", minCtx.Err(), w.controller.SpeakingText(), outcomes)
	}
	send(w.hwnd, wmSize, sizeRestored, 0)
	pump(t, w)

	// Close request while speaking cancels speech first, then runs draft prompt.
	w.ask = func(nativeframe.LeavePrompt) string { return "stay" }
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	closeCtx := activeCtx
	proceeded, cancelled := 0, 0
	w.checkClose(func() { proceeded++ }, func() { cancelled++ })
	pump(t, w)
	if closeCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("close did not cancel speech: err=%v speaking=%t outcomes=%+v", closeCtx.Err(), w.controller.SpeakingText(), outcomes)
	}
	if proceeded != 0 || cancelled != 1 {
		t.Fatalf("close after speech cancel expected stay decision: proceeded=%d cancelled=%d", proceeded, cancelled)
	}

	// With a secondary window open, WM_CLOSE must still cancel primary speech.
	w.appWindows.openSecondary("/secondary", func(err error) {
		if err != nil {
			t.Errorf("open secondary window: %v", err)
		}
	})
	second := w.appWindows.secondary
	if second == nil {
		t.Fatal("secondary window did not open")
	}
	defer second.close()
	pumpAppWindows(t, w)
	if !second.controller.Started() {
		t.Fatal("secondary window did not connect")
	}
	w.ask = func(nativeframe.LeavePrompt) string { return "discard" }
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	primaryCtx := activeCtx
	send(w.hwnd, wmClose, 0, 0)
	if !w.appWindows.quitting {
		t.Fatal("primary close was blocked while speaking with a secondary window open")
	}
	pumpAppWindows(t, w)
	if primaryCtx.Err() != context.Canceled || len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled || !w.closing || !second.closing {
		t.Fatalf("primary close did not cancel speech and close both windows: err=%v outcomes=%+v primary=%t secondary=%t",
			primaryCtx.Err(), outcomes, w.closing, second.closing)
	}
}
