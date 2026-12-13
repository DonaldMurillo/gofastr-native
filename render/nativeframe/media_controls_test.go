package nativeframe

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type stubMediaControls struct {
	mu          sync.Mutex
	published   []mediacontrols.Request
	updated     []mediacontrols.Request
	clears      int
	closes      int
	publication string
	observer    func(mediacontrols.ControlEvent)
}

func (s *stubMediaControls) Publish(request mediacontrols.Request, reportPublication bool) nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published = append(s.published, request)
	res := nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Now Playing updated."}
	if reportPublication && request.State != mediacontrols.StateStopped {
		s.publication = "stub-pub-1"
		res.MediaControlsID = s.publication
	} else {
		s.publication = ""
	}
	return res
}

func (s *stubMediaControls) Update(publication string, request mediacontrols.Request) nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if publication == "" || publication != s.publication {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "This media controls publication has ended."}
	}
	s.updated = append(s.updated, request)
	if request.Operation == mediacontrols.Clear || request.State == mediacontrols.StateStopped {
		s.publication = ""
		if request.Operation == mediacontrols.Clear {
			s.clears++
		}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Now Playing updated."}
}

func (s *stubMediaControls) Clear() nativeui.ServiceResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publication = ""
	s.clears++
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Media controls cleared."}
}

func (s *stubMediaControls) Observe(handler func(mediacontrols.ControlEvent)) {
	s.mu.Lock()
	s.observer = handler
	s.mu.Unlock()
}

func (s *stubMediaControls) Close() {
	s.mu.Lock()
	s.observer = nil
	s.publication = ""
	s.closes++
	s.mu.Unlock()
}

func (s *stubMediaControls) emit(ev mediacontrols.ControlEvent) bool {
	s.mu.Lock()
	obs := s.observer
	s.mu.Unlock()
	if obs == nil {
		return false
	}
	obs(ev)
	return true
}

func (s *stubMediaControls) hasObserver() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.observer != nil
}

func TestMediaControlsAdvertiseAndSelectiveLegacyHelloDowngrade(t *testing.T) {
	// Advertisement is restricted to win32 and gpu renderers.
	for _, tc := range []struct {
		renderer string
		want     bool
	}{
		{"win32", true},
		{"gpu", true},
		{"gtk", false},
		{"appkit", false},
	} {
		hello := &nativeui.Hello{Renderer: tc.renderer}
		DesktopServices{MediaControls: &stubMediaControls{}}.advertise(hello)
		got := hello.Capabilities[nativeui.CapabilityMediaControls] == nativeui.SupportAvailable
		if got != tc.want {
			t.Fatalf("renderer %q advertised media-controls=%t, want %t", tc.renderer, got, tc.want)
		}
		if tc.want {
			wantOps := []string{string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls}
			if !slices.Equal(hello.Operations[nativeui.CapabilityMediaControls], wantOps) {
				t.Fatalf("renderer %q ops = %v, want %v", tc.renderer, hello.Operations[nativeui.CapabilityMediaControls], wantOps)
			}
		}
	}

	// Selective legacy hello downgrade for both unknown capability and unknown operation errors.
	for _, tc := range []struct {
		name string
		err  string
	}{
		{"unknown capability", fmt.Sprintf("nativeui: invalid capability %q", nativeui.CapabilityMediaControls)},
		{"unknown operation", fmt.Sprintf("nativeui: invalid operation %q for capability %q", mediacontrols.ObserveControls, nativeui.CapabilityMediaControls)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Home", Text: "OK"}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			r := Renderer{
				Name: "win32", Label: "Windows",
				Capabilities: maps.Clone(testRenderer.Capabilities),
			}
			helloCount := 0
			app := App{
				Name: "Legacy", Start: func(string) error { return nil }, Stop: func() error { return nil },
				Root: func() string { return "/" },
				Command: func(payload string) (string, error) {
					var cmd nativeui.Command
					if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
						helloCount++
						if _, present := cmd.Hello.Capabilities[nativeui.CapabilityMediaControls]; present {
							raw, _ := json.Marshal(nativeui.Reply{
								Version: nativeui.ProtocolVersion,
								Error:   &nativeui.ActionError{Code: "protocol", Message: tc.err},
							})
							return string(raw), nil
						}
					}
					return rt.CommandJSON(t.Context(), payload)
				},
			}
			stub := &stubMediaControls{}
			surface := &serviceSurface{services: DesktopServices{MediaControls: stub}}
			c := NewController(r, app, surface, inline)
			c.Start(t.TempDir())
			if !c.Started() || helloCount != 2 || len(surface.alerts) != 0 {
				t.Fatalf("started=%t helloCount=%d alerts=%v", c.Started(), helloCount, surface.alerts)
			}
			if _, present := c.renderer.Capabilities[nativeui.CapabilityMediaControls]; present {
				t.Fatal("controller retained downgraded media-controls capability")
			}
			if err := c.Shutdown(); err != nil {
				t.Fatal(err)
			}
			if stub.closes == 0 {
				t.Fatal("Shutdown did not close media controls")
			}
		})
	}
}

func TestMediaControlsRoundTripUpdatesAndShutdown(t *testing.T) {
	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)

	published := make(chan *nativeui.MediaControlsPublication, 2)
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Symphony",
		Artist:         "Orchestra",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 2000,
		DurationMillis: 120000,
		PlaybackRate:   1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionSeek},
	}
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Player",
				Text:  "Ready",
				Actions: []nativeui.Action{
					{ID: "play", Label: "Play"},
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
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	app := App{
		Name: "Player", Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	r := Renderer{
		Name: "win32", Label: "Windows",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
			nativeui.CapabilityEditor:           nativeui.SupportAvailable,
			nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
		},
	}
	stub := &stubMediaControls{}
	surface := &serviceSurface{services: DesktopServices{MediaControls: stub}}
	bg := newBackground()
	c := NewController(r, app, surface, bg.run)
	c.Start(t.TempDir())
	bg.settle(t, c.Started)

	// Subscribe to AppEvents media controls and wait for observer registration.
	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()
	bg.settle(t, stub.hasObserver)

	// Publish via explicit screen action.
	c.Action(0, "play")
	bg.settle(t, func() bool { return !c.Busy() && len(published) == 1 })
	pub := <-published
	if pub == nil {
		t.Fatal("expected publication handle")
	}

	// Emit remote Seek event through stub -> delivered to AppEvents.SubscribeMediaControls().
	wantEv := mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: 30000, TimestampNanos: 555}
	if !stub.emit(wantEv) {
		t.Fatal("observer was nil")
	}
	select {
	case gotEv := <-controlsCh:
		if gotEv != wantEv {
			t.Fatalf("event = %+v, want %+v", gotEv, wantEv)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for media control event")
	}

	// Live Update via MediaControlsPublication.Update relays to stub.Update.
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.PositionMillis = 30000
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		outcome, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- outcome
	}()
	deadline := time.After(5 * time.Second)
	for settled := false; !settled; {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Fatalf("live update status = %+v", res)
			}
			settled = true
		case done := <-bg.done:
			done()
		case <-deadline:
			t.Fatal("timed out waiting for live media controls update")
		}
	}
	stub.mu.Lock()
	updatedCount := len(stub.updated)
	stub.mu.Unlock()
	if updatedCount != 1 {
		t.Fatalf("stub.updated = %d, want 1", updatedCount)
	}

	// Shutdown clears/closes SMTC and wakes waiting interest immediately without hanging.
	start := time.Now()
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Shutdown blocked for %s", elapsed)
	}
	stub.mu.Lock()
	closes := stub.closes
	stub.mu.Unlock()
	if closes == 0 {
		t.Fatal("Shutdown did not close MediaControlsService")
	}
}

func TestMediaControlsRelayPreservesUpdateResultUnderEventFlood(t *testing.T) {
	relay := &mediaControlsRelay{
		resultCh: make(chan nativeui.Command, 4),
		eventCh:  make(chan nativeui.Command, 32),
		stopCh:   make(chan struct{}),
		sendDone: make(chan struct{}),
	}
	relay.lease = 1
	resultCmd := nativeui.Command{
		Version:       nativeui.ProtocolVersion,
		Kind:          "media-controls-result",
		Connection:    "conn-1",
		MediaUpdateID: "upd-1",
		ServiceResult: &nativeui.ServiceResult{Status: nativeui.EffectCompleted},
	}
	relay.enqueueResult(resultCmd)
	// Flood more than the 32-entry event buffer without draining.
	for i := 1; i <= 64; i++ {
		ev := mediacontrols.ControlEvent{Command: mediacontrols.ActionNext, TimestampNanos: int64(i)}
		relay.enqueueEvent(nativeui.Command{
			Version:         nativeui.ProtocolVersion,
			Kind:            "media-controls-event",
			Connection:      "conn-1",
			EventGeneration: 1,
			MediaControl:    &ev,
		}, 1)
	}
	select {
	case got := <-relay.resultCh:
		if got.Kind != "media-controls-result" || got.MediaUpdateID != "upd-1" {
			t.Fatalf("result command = %+v, want upd-1", got)
		}
	default:
		t.Fatal("event flood evicted media-controls-result acknowledgement")
	}
}
