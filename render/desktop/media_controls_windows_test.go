package desktop

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type gpuMediaBackend struct {
	mu       sync.Mutex
	sessions map[uintptr]*gpuMediaSession
}

type gpuMediaSession struct {
	mu       sync.Mutex
	hwnd     uintptr
	applied  []mediacontrols.Request
	clears   int
	onButton func(mediacontrols.Action)
	onSeek   func(int64)
}

func (b *gpuMediaBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (winhost.MediaControlsSession, nativeui.EffectStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[uintptr]*gpuMediaSession)
	}
	s := &gpuMediaSession{hwnd: hwnd, onButton: onButton, onSeek: onSeek}
	b.sessions[hwnd] = s
	return s, ""
}

func (s *gpuMediaSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, request)
	return nativeui.EffectCompleted
}

func (s *gpuMediaSession) Clear() nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears++
	return nativeui.EffectCompleted
}

func TestWindowsGPUMediaControlsEndToEndAndTeardown(t *testing.T) {
	if winhost.MediaControlsAvailable() {
		services := platformServices(nil)
		if services.MediaControls == nil {
			t.Fatal("Windows GPU platformServices did not install MediaControls")
		}
	}

	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)

	published := make(chan *nativeui.MediaControlsPublication, 2)
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "GPU Track",
		Artist:         "GPU Artist",
		Album:          "GPU Album",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 3000,
		DurationMillis: 120000,
		PlaybackRate:   1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionNext, mediacontrols.ActionSeek},
	}
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "GPU Player",
				Text:  "Windows GPU media controls",
				Actions: []nativeui.Action{
					{ID: "play", Label: "Play", Primary: true},
					{ID: "clear", Label: "Clear"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &playing}}, nil
			},
			"clear": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				if outcome.MediaControls != nil {
					published <- outcome.MediaControls
				}
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rt *nativeui.Runtime
	hostApp := nativeframe.App{
		Name: "GPU Player",
		ID:   "dev.example.gpuplayer",
		Root: uiApp.Root,
		Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{Events: events})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}

	backend := &gpuMediaBackend{}
	const primaryHWND uintptr = 0x5001
	const secondaryHWND uintptr = 0x5002

	primaryMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner:   func(use func(uintptr)) { use(primaryHWND) },
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	h := &screensHarness{t: t}
	h.w = newScreens(hostApp, t.TempDir(), nil, nil, nil, nil)
	h.w.services = nativeframe.DesktopServices{MediaControls: primaryMC}

	waitUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			h.refresh()
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for GPU screens condition")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	waitUntil(func() bool { return h.w.controller.Started() })

	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()

	// Trigger explicit Publish action on the GPU screen.
	h.press("pane0-do-play")
	waitUntil(func() bool { return !h.w.controller.Busy() && len(published) == 1 })
	pub := <-published
	if pub == nil {
		t.Fatal("expected publication handle from GPU Publish")
	}

	backend.mu.Lock()
	primarySession := backend.sessions[primaryHWND]
	backend.mu.Unlock()
	if primarySession == nil || len(primarySession.applied) != 1 || primarySession.applied[0].Title != "GPU Track" {
		t.Fatalf("GPU SMTC session = %+v", primarySession)
	}

	// Emit remote Next command -> delivered to AppEvents.SubscribeMediaControls().
	waitUntil(func() bool {
		primarySession.onButton(mediacontrols.ActionNext)
		select {
		case ev := <-controlsCh:
			if ev.Command != mediacontrols.ActionNext {
				t.Errorf("command = %q, want next", ev.Command)
			}
			return true
		default:
			return false
		}
	})

	// Live Update via MediaControlsPublication.Update relays to GPU SMTC session.
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.PositionMillis = 45000
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		res, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- res
	}()
	waitUntil(func() bool {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Errorf("GPU live update = %+v", res)
			}
			return true
		default:
			return false
		}
	})
	primarySession.mu.Lock()
	appliedCount := len(primarySession.applied)
	primarySession.mu.Unlock()
	if appliedCount != 2 {
		t.Fatalf("primary applied = %d, want 2", appliedCount)
	}

	// Secondary GPU window owns a separate HWND binding; closing it leaves primary untouched.
	secMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner:   func(use func(uintptr)) { use(secondaryHWND) },
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	if res := secMC.Publish(mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Secondary GPU", State: mediacontrols.StatePaused,
	}, false); res.Status != nativeui.EffectCompleted {
		t.Fatalf("secondary publish = %+v", res)
	}
	secMC.Close()
	backend.mu.Lock()
	secSession := backend.sessions[secondaryHWND]
	backend.mu.Unlock()
	if secSession.clears != 1 || primarySession.clears != 0 {
		t.Fatalf("secondary clears=%d primary clears=%d, want 1, 0", secSession.clears, primarySession.clears)
	}

	// Stopping GPU services tears down controller and clears primary SMTC cleanly.
	if err := h.w.stopServices(); err != nil {
		t.Fatal(err)
	}
	primarySession.mu.Lock()
	finalClears := primarySession.clears
	primarySession.mu.Unlock()
	if finalClears != 1 {
		t.Fatalf("primary clears after stopServices = %d, want 1", finalClears)
	}
}
