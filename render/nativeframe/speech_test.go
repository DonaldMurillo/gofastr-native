package nativeframe

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type speechFixture struct {
	app      *nativeui.App
	runtime  *nativeui.Runtime
	outcomes []nativeui.ServiceResult
	drafts   []string
}

func newSpeechFixture(t *testing.T) *speechFixture {
	t.Helper()
	f := &speechFixture{}
	settle := func(_ context.Context, request nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		f.outcomes = append(f.outcomes, outcome)
		f.drafts = append(f.drafts, request.Values["body"])
		return nativeui.Result{}, nil
	}
	tabs := []nativeui.Tab{
		{ID: "items", Label: "Items", Route: "/"},
		{ID: "other", Label: "Other", Route: "/other"},
	}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:     "Items",
					Tabs:      tabs,
					ActiveTab: "items",
					Actions: []nativeui.Action{
						{ID: "speak", Label: "Speak list"},
						{ID: "sheet", Label: "Open sheet"},
					},
					List: &nativeui.List{
						Rows: []nativeui.Row{
							{ID: "1", Title: "Note 1", Destination: "/note/1"},
							{ID: "2", Title: "Note 2", Destination: "/note/2"},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"speak": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{
						ID:     "speak",
						Speech: &speech.Request{Operation: speech.Speak, Text: "Items list", Language: "en-US"},
					}}, nil
				},
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{
			Path: "/note/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:     "Note " + req.Params["id"],
					Tabs:      tabs,
					ActiveTab: "items",
					Actions: []nativeui.Action{
						{ID: "speak", Label: "Speak note", Primary: true},
						{ID: "sheet", Label: "Open sheet"},
					},
					Form: &nativeui.Form{
						Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Body", Value: "saved " + req.Params["id"]}},
						Draft:  &nativeui.Draft{Key: "note-" + req.Params["id"]},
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
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Speech sheet",
					Actions: []nativeui.Action{{ID: "speak", Label: "Speak sheet", Primary: true}},
					Text:    "Modal sheet content",
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"speak": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{
						ID:     "speak",
						Speech: &speech.Request{Operation: speech.Speak, Text: "Sheet message"},
					}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"speak": settle},
		},
		nativeui.Route{
			Path: "/other",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Other", Tabs: tabs, ActiveTab: "other", Text: "Second tab"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}

func (f *speechFixture) desktopApp() App {
	return App{
		Name: "Speech",
		ID:   "dev.example.speech",
		Root: f.app.Root,
		Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			return f.runtime.CommandJSON(context.Background(), payload)
		},
	}
}

func TestSpeechHelloDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		renderer string
		speaker  bool
		wantTTS  bool
	}{
		{"win32 with speaker", "win32", true, true},
		{"win32 without speaker", "win32", false, false},
		{"gpu with speaker", "gpu", true, true},
		{"gpu without speaker", "gpu", false, false},
		{"gtk with speaker", "gtk", true, false},
		{"appkit with speaker", "appkit", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeechFixture(t)
			app := f.desktopApp()
			var hello *nativeui.Hello
			orig := app.Command
			app.Command = func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
					t.Fatal(err)
				}
				if cmd.Kind == "hello" {
					hello = cmd.Hello
				}
				return orig(payload)
			}
			renderer := testRenderer
			renderer.Name = tc.renderer
			renderer.Capabilities = maps.Clone(testRenderer.Capabilities)
			surface := &serviceSurface{}
			if tc.speaker {
				surface.services.SpeakText = func(context.Context, speech.Request, func(nativeui.ServiceResult)) {}
			}
			c := NewController(renderer, app, surface, inline)
			c.Start(t.TempDir())
			defer c.Shutdown()

			if hello == nil {
				t.Fatal("missing hello command")
			}
			gotTTS := hello.Capabilities[nativeui.CapabilityTextToSpeech] == nativeui.SupportAvailable
			if gotTTS != tc.wantTTS {
				t.Fatalf("text-to-speech available = %t, want %t", gotTTS, tc.wantTTS)
			}
			if tc.wantTTS && !slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) {
				t.Fatalf("text-to-speech operations = %v, want [speak]", hello.Operations[nativeui.CapabilityTextToSpeech])
			}
			if hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilitySpeechRecognition]) != 0 {
				t.Fatalf("speech-recognition must never be advertised on desktop: %+v", hello)
			}
		})
	}
}

func TestSpeechDispatchBusyGuardAndDraftPreservation(t *testing.T) {
	f := newSpeechFixture(t)
	var gotCtx context.Context
	var gotReq speech.Request
	var done func(nativeui.ServiceResult)
	calls := 0
	surface := &serviceSurface{services: DesktopServices{
		SpeakText: func(ctx context.Context, req speech.Request, answer func(nativeui.ServiceResult)) {
			calls++
			gotCtx, gotReq, done = ctx, req, answer
		},
	}}
	c := NewController(testRenderer, f.desktopApp(), surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()

	c.OpenRow(0, 0)
	c.Edit(1, "body", "unsaved draft to speak")
	initial, _ := c.State(1)

	c.Action(1, "speak")
	if calls != 1 || !c.SpeakingText() || !c.Busy() || gotCtx.Err() != nil {
		t.Fatalf("speech did not start cleanly: calls=%d speaking=%t busy=%t", calls, c.SpeakingText(), c.Busy())
	}
	if gotReq.Operation != speech.Speak || gotReq.Text != "unsaved draft to speak" || gotReq.Language != "en-US" {
		t.Fatalf("unexpected speech request: %+v", gotReq)
	}

	// Single active utterance: a second Action while speaking must be ignored.
	c.Action(1, "speak")
	if calls != 1 {
		t.Fatalf("busy guard allowed concurrent speech: calls=%d", calls)
	}

	// Synthesizing must strip any unexpected transcript and keep the draft intact.
	done(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished.", Transcript: "must be stripped"})
	state, _ := c.State(1)
	if c.SpeakingText() || c.Busy() || len(f.outcomes) != 1 || f.outcomes[0].Status != nativeui.EffectCompleted || f.outcomes[0].Transcript != "" {
		t.Fatalf("speech did not settle cleanly: speaking=%t busy=%t outcomes=%+v", c.SpeakingText(), c.Busy(), f.outcomes)
	}
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != "unsaved draft to speak" || f.drafts[0] != "unsaved draft to speak" {
		t.Fatalf("speech disturbed editor draft: %+v", state)
	}

	// Explicit cancel purges playback and drops late callbacks.
	c.Action(1, "speak")
	cancelCtx, lateDone := gotCtx, done
	c.CancelSpeech()
	if cancelCtx.Err() != context.Canceled || c.SpeakingText() || c.Busy() || len(f.outcomes) != 2 || f.outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("explicit cancel failed: err=%v outcomes=%+v", cancelCtx.Err(), f.outcomes)
	}
	lateDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if len(f.outcomes) != 2 {
		t.Fatalf("late callback settled after cancel: %+v", f.outcomes)
	}
}

func TestSpeechCancelsOnNavigationSheetCloseAndShutdown(t *testing.T) {
	f := newSpeechFixture(t)
	var gotCtx context.Context
	var done func(nativeui.ServiceResult)
	surface := &serviceSurface{services: DesktopServices{
		SpeakText: func(ctx context.Context, _ speech.Request, answer func(nativeui.ServiceResult)) {
			gotCtx, done = ctx, answer
		},
	}}
	c := NewController(testRenderer, f.desktopApp(), surface, inline)
	c.Start(t.TempDir())

	// 1. Navigating away with Back cancels speech and pops the screen.
	c.OpenRow(0, 0)
	c.Action(1, "speak")
	backCtx := gotCtx
	c.Back()
	if backCtx.Err() != context.Canceled || c.SpeakingText() || c.Depth() != 1 || len(f.outcomes) != 1 || f.outcomes[0].Status != nativeui.EffectCancelled {
		t.Fatalf("Back did not cancel speech and navigate: err=%v depth=%d outcomes=%+v", backCtx.Err(), c.Depth(), f.outcomes)
	}

	// 1b. Picking another row with OpenRow while the detail screen speaks cancels speech and opens the new row.
	c.OpenRow(0, 0)
	c.Action(1, "speak")
	openRowCtx := gotCtx
	c.OpenRow(0, 1)
	if openRowCtx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != 2 || f.outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("OpenRow did not cancel detail speech: err=%v speaking=%t outcomes=%+v", openRowCtx.Err(), c.SpeakingText(), f.outcomes)
	}
	if st, ok := c.State(1); !ok || st.Route != "/note/2" {
		t.Fatalf("OpenRow did not open the second row after cancelling speech: ok=%t state=%+v", ok, st)
	}
	c.Back()

	// 2. Switching tabs cancels speech and navigates to the new tab.
	c.Action(0, "speak")
	tabCtx := gotCtx
	c.OpenTab(1)
	if tabCtx.Err() != context.Canceled || c.SpeakingText() || c.Frame(true).ActiveTab != 1 || len(f.outcomes) != 3 || f.outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("OpenTab did not cancel speech and switch tabs: err=%v tab=%d outcomes=%+v", tabCtx.Err(), c.Frame(true).ActiveTab, f.outcomes)
	}
	c.OpenTab(0)

	// 3. Opening a modal sheet and closing it cancels sheet-owned speech;
	// OpenRow on the covered list behind the modal sheet must not cancel sheet speech.
	c.Action(0, "sheet")
	c.Action(1, "speak")
	sheetCtx := gotCtx
	c.OpenRow(0, 1)
	if sheetCtx.Err() != nil || !c.SpeakingText() || len(f.outcomes) != 3 {
		t.Fatalf("OpenRow behind modal sheet disturbed sheet speech: err=%v speaking=%t outcomes=%+v", sheetCtx.Err(), c.SpeakingText(), f.outcomes)
	}
	c.CloseSheet()
	if sheetCtx.Err() != context.Canceled || c.SpeakingText() || c.Frame(true).Sheet != nil || len(f.outcomes) != 4 || f.outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("CloseSheet did not cancel speech and dismiss sheet: err=%v outcomes=%+v", sheetCtx.Err(), f.outcomes)
	}

	// 4. Covering an owning screen with a modal sheet settles stale completion as cancelled
	// without disturbing the modal sheet or its status.
	c.OpenRow(0, 0)
	c.Edit(1, "body", "protected draft")
	c.Action(1, "speak")
	coveredCtx, coveredDone := gotCtx, done
	// Simulate a modal sheet covering the owning screen while speech is still in flight.
	c.status = "Sheet status"
	c.sheetAt = len(c.stack)
	c.stack = append(c.stack, &session{instance: "sheet-inst", screen: nativeui.Screen{Title: "Modal", Text: "Covering"}})
	// Even if a late completion arrives with EffectCompleted, it must settle as cancelled
	// without disturbing the modal sheet, status, or draft.
	coveredDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	if coveredCtx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != 5 || f.outcomes[4].Status != nativeui.EffectCancelled {
		t.Fatalf("covered screen did not settle as cancelled: err=%v outcomes=%+v", coveredCtx.Err(), f.outcomes)
	}
	if c.status != "Sheet status" || c.sheetAt != 2 {
		t.Fatalf("stale settlement disturbed modal sheet: status=%q sheetAt=%d", c.status, c.sheetAt)
	}
	if st, _ := c.State(1); st.Values["body"] != "protected draft" || !st.Dirty {
		t.Fatalf("stale settlement disturbed draft: %+v", st)
	}
	// Remove synthetic modal sheet session.
	c.stack = c.stack[:2]
	c.sheetAt = -1

	// 5. Window close cancels speech first, then asks the dirty draft question.
	surface.answer = "stay"
	c.Action(1, "speak")
	closeCtx := gotCtx
	closed := 0
	c.Close(func() { closed++ })
	if closeCtx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != 6 || f.outcomes[5].Status != nativeui.EffectCancelled {
		t.Fatalf("Close did not cancel speech: err=%v outcomes=%+v", closeCtx.Err(), f.outcomes)
	}
	if closed != 0 || len(surface.prompts) != 1 {
		t.Fatalf("Close did not ask the draft decision after cancelling speech: closed=%d prompts=%d", closed, len(surface.prompts))
	}

	// 6. Narrowing the window to cover the list pane cancels list-owned speech quietly.
	c.Frame(true) // ensure wide=true
	c.Action(0, "speak")
	narrowCtx := gotCtx
	c.status = "Detail status"
	c.Frame(false) // narrow hides level 0 behind detail at level 1
	if narrowCtx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != 7 || f.outcomes[6].Status != nativeui.EffectCancelled {
		t.Fatalf("narrowing window did not cancel covered list speech: err=%v outcomes=%+v", narrowCtx.Err(), f.outcomes)
	}
	if c.status != "Detail status" {
		t.Fatalf("stale narrow cancellation overwrote detail status: %q", c.status)
	}

	// 7. Minimizing/hiding the window cancels active speech quietly and blocks new speech until restored.
	c.Action(1, "speak")
	hiddenCtx := gotCtx
	c.status = "Foreground status"
	c.SetWindowVisible(false)
	if hiddenCtx.Err() != context.Canceled || c.SpeakingText() || len(f.outcomes) != 8 || f.outcomes[7].Status != nativeui.EffectCancelled {
		t.Fatalf("hiding window did not cancel speech: err=%v speaking=%t outcomes=%+v", hiddenCtx.Err(), c.SpeakingText(), f.outcomes)
	}
	if c.status != "Foreground status" {
		t.Fatalf("stale hide cancellation overwrote status: %q", c.status)
	}
	if st, _ := c.State(1); st.Values["body"] != "protected draft" || !st.Dirty {
		t.Fatalf("hiding window disturbed draft: %+v", st)
	}
	c.Action(1, "speak")
	if c.SpeakingText() || len(f.outcomes) != 9 || f.outcomes[8].Status != nativeui.EffectCancelled {
		t.Fatalf("speech started while window was hidden: speaking=%t outcomes=%+v", c.SpeakingText(), f.outcomes)
	}
	c.SetWindowVisible(true)

	// 8. Shutdown cancels active speech and ignores late callbacks.
	c.Action(1, "speak")
	shutdownCtx, shutdownDone := gotCtx, done
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	shutdownDone(nativeui.ServiceResult{Status: nativeui.EffectCompleted})
	if shutdownCtx.Err() != context.Canceled || c.SpeakingText() || c.Busy() || len(f.outcomes) != 9 {
		t.Fatalf("Shutdown did not cancel speech and discard late callback: err=%v outcomes=%+v", shutdownCtx.Err(), f.outcomes)
	}
}
