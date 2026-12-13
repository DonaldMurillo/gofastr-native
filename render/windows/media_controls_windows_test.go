package windows

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type win32MediaBackend struct {
	mu       sync.Mutex
	sessions map[uintptr]*win32MediaSession
}

type win32MediaSession struct {
	mu       sync.Mutex
	hwnd     uintptr
	applied  []mediacontrols.Request
	clears   int
	onButton func(mediacontrols.Action)
	onSeek   func(int64)
}

func (b *win32MediaBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (winhost.MediaControlsSession, nativeui.EffectStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[uintptr]*win32MediaSession)
	}
	s := &win32MediaSession{hwnd: hwnd, onButton: onButton, onSeek: onSeek}
	b.sessions[hwnd] = s
	return s, ""
}

func (s *win32MediaSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, request)
	return nativeui.EffectCompleted
}

func (s *win32MediaSession) Clear() nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears++
	return nativeui.EffectCompleted
}

type observedMediaControls struct {
	*winhost.MediaControls
	observing atomic.Bool
}

func (o *observedMediaControls) Observe(handler func(mediacontrols.ControlEvent)) {
	o.MediaControls.Observe(handler)
	o.observing.Store(handler != nil)
}

func TestWindowMediaControlsEndToEndAndSecondaryIsolation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)

	published := make(chan *nativeui.MediaControlsPublication, 4)
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Win32 Track",
		Artist:         "Win32 Artist",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 1000,
		DurationMillis: 60000,
		PlaybackRate:   1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionSeek},
	}
	secondaryPlaying := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Secondary Track",
		State:          mediacontrols.StatePaused,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPlay},
	}
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Player",
				Text:  "Win32 media controls",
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
	}, nativeui.Route{
		Path: "/secondary",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Secondary",
				Text:    "Second window",
				Actions: []nativeui.Action{{ID: "play", Label: "Play Secondary", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &secondaryPlaying}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rt *nativeui.Runtime
	app := App{
		Name: "Player",
		ID:   "dev.example.player",
		Root: uiApp.Root,
		Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{Events: events})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}

	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	defer w.destroy()

	if winhost.MediaControlsAvailable() && w.DesktopServices().MediaControls == nil {
		t.Fatal("Win32 window did not install MediaControls service")
	}

	backend := &win32MediaBackend{}
	primaryMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner: func(use func(uintptr)) {
			if w.closing {
				use(0)
				return
			}
			use(w.hwnd)
		},
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	observedMC := &observedMediaControls{MediaControls: primaryMC}
	w.mediaControls = primaryMC
	w.services.MediaControls = observedMC
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()

	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()

	// Publish Now Playing through the Win32 primary button.
	click(w, w.hwnd, w.panes[0].primary)
	pump(t, w)

	var pub *nativeui.MediaControlsPublication
	select {
	case pub = <-published:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for publication handle")
	}

	backend.mu.Lock()
	primarySession := backend.sessions[w.hwnd]
	backend.mu.Unlock()
	if primarySession == nil || len(primarySession.applied) != 1 || primarySession.applied[0].Title != "Win32 Track" {
		t.Fatalf("primary SMTC session = %+v", primarySession)
	}

	// Wait until observer is attached, then emit remote Pause and Seek once each.
	pumpSpeechUntil(t, w, func() bool { return observedMC.observing.Load() })
	primarySession.onButton(mediacontrols.ActionPause)
	select {
	case ev := <-controlsCh:
		if ev.Command != mediacontrols.ActionPause {
			t.Fatalf("command = %q, want pause", ev.Command)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pause event")
	}
	primarySession.onSeek(25_000 * 10_000)
	select {
	case ev := <-controlsCh:
		if ev.Command != mediacontrols.ActionSeek || ev.SeekPositionMillis != 25000 {
			t.Fatalf("seek event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for seek event")
	}

	// Live Update via MediaControlsPublication.Update updates primary SMTC on the window thread.
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.PositionMillis = 25000
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		res, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- res
	}()
	pumpSpeechUntil(t, w, func() bool {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Errorf("update status = %+v", res)
			}
			return true
		default:
			return false
		}
	})
	primarySession.mu.Lock()
	primaryApplied := len(primarySession.applied)
	primaryClears := primarySession.clears
	primarySession.mu.Unlock()
	if primaryApplied != 2 || primaryClears != 0 {
		t.Fatalf("primary applied=%d clears=%d, want 2, 0", primaryApplied, primaryClears)
	}

	// Independent secondary window gets its own HWND SMTC binding; closing it does not clear primary SMTC.
	instance, err := initWindowClass()
	if err != nil {
		t.Fatal(err)
	}
	sec, err := newTopLevel(app, nil, instance, w.hwnd)
	if err != nil {
		t.Fatal(err)
	}
	secMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner: func(use func(uintptr)) {
			if sec.closing {
				use(0)
				return
			}
			use(sec.hwnd)
		},
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	sec.mediaControls = secMC
	sec.services = nativeframe.DesktopServices{MediaControls: secMC}
	sec.controller = nativeframe.NewController(renderer, app, sec, sec.runner)
	ready := false
	sec.controller.Connect("/secondary", func(connectErr error) {
		if connectErr != nil {
			t.Error(connectErr)
		}
		ready = true
	})
	pumpSpeechUntil(t, sec, func() bool { return ready })
	click(sec, sec.hwnd, sec.panes[0].primary)
	pump(t, sec)

	backend.mu.Lock()
	secSession := backend.sessions[sec.hwnd]
	backend.mu.Unlock()
	if secSession == nil || len(secSession.applied) != 1 || secSession.applied[0].Title != "Secondary Track" {
		t.Fatalf("secondary SMTC session = %+v", secSession)
	}
	sec.close()
	secSession.mu.Lock()
	secClears := secSession.clears
	secSession.mu.Unlock()
	primarySession.mu.Lock()
	primaryClearsAfterSec := primarySession.clears
	primarySession.mu.Unlock()
	if secClears != 1 || primaryClearsAfterSec != 0 {
		t.Fatalf("secondary clears=%d primary clears=%d, want 1, 0", secClears, primaryClearsAfterSec)
	}

	// Closing primary window clears primary SMTC cleanly.
	if err := w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	primarySession.mu.Lock()
	primaryFinalClears := primarySession.clears
	primarySession.mu.Unlock()
	if primaryFinalClears != 1 {
		t.Fatalf("primary clears after shutdown = %d, want 1", primaryFinalClears)
	}
}
