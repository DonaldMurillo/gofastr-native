package windows

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type portableSpeechSurface struct {
	services nativeframe.DesktopServices
}

func (*portableSpeechSurface) Changed()                                                {}
func (*portableSpeechSurface) Alert(string)                                            {}
func (*portableSpeechSurface) Ask(nativeframe.LeavePrompt, func(string))               {}
func (*portableSpeechSurface) Present(nativeframe.PresentView, func(string, []string)) {}
func (*portableSpeechSurface) After(time.Duration, func()) func()                      { return func() {} }
func (s *portableSpeechSurface) DesktopServices() nativeframe.DesktopServices          { return s.services }

func TestWindowVisibilityCancelsActiveSpeech(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Speech",
				Actions: []nativeui.Action{{ID: "speak", Label: "Speak", Primary: true}},
				Form: &nativeui.Form{
					Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}},
					Draft:  &nativeui.Draft{Key: "speech"},
				},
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
	if err != nil {
		t.Fatal(err)
	}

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
		Command: func(payload string) (string, error) {
			return rt.CommandJSON(context.Background(), payload)
		},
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

	// SIZE_MINIMIZED cancels active playback and keeps the draft intact.
	minCtx := gotCtx
	applyWindowSizeVisibility(c, sizeMinimized)
	if minCtx.Err() != context.Canceled || c.SpeakingText() || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled {
		t.Fatalf("SIZE_MINIMIZED did not cancel speech: err=%v speaking=%t outcomes=%+v", minCtx.Err(), c.SpeakingText(), outcomes)
	}
	if st, _ := c.State(0); !st.Dirty || st.Values["body"] != "unsaved draft" {
		t.Fatalf("minimize disturbed draft: %+v", st)
	}

	// While minimized, a new request settles cancelled without starting playback.
	c.Action(0, "speak")
	if calls != 1 || c.SpeakingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("speech started while minimized: calls=%d speaking=%t outcomes=%+v", calls, c.SpeakingText(), outcomes)
	}

	// Restoring re-enables speech; hiding with WM_SHOWWINDOW(false) cancels it.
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

	// Showing while still minimized keeps speech disabled until restored.
	applyWindowShowVisibility(c, true, true)
	c.Action(0, "speak")
	if calls != 2 || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("speech started while shown+minimized: calls=%d outcomes=%+v", calls, outcomes)
	}
	applyWindowShowVisibility(c, true, false)
	c.Action(0, "speak")
	if calls != 3 || !c.SpeakingText() {
		t.Fatalf("speech did not start after visible restore: calls=%d speaking=%t", calls, c.SpeakingText())
	}
}
