package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
)

func TestMediaControlsDesktopDiscoveryAndAdmission(t *testing.T) {
	ctx := context.Background()
	pub, clr, obs := string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls

	events := new(AppEvents)
	t.Cleanup(events.Close)
	closedEventsOwner := new(AppEvents)
	closedEventsOwner.Close()

	for _, tc := range []struct {
		name, renderer     string
		events             *AppEvents
		support            Support
		operations         []string
		wantPub, wantObs   Support
		wantAppEvents      bool
		wantControlEvents  bool
		wantUpdates        bool
		wantAdmitPublish   bool
		wantLifecycleError string
	}{
		{
			name: "win32 full with AppEvents", renderer: "win32", events: events, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportAvailable, wantObs: SupportAvailable,
			wantAppEvents: true, wantControlEvents: true, wantUpdates: true, wantAdmitPublish: true,
			wantLifecycleError: "unsupported",
		},
		{
			name: "gpu full with AppEvents", renderer: "gpu", events: events, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportAvailable, wantObs: SupportAvailable,
			wantAppEvents: true, wantControlEvents: true, wantUpdates: true, wantAdmitPublish: true,
			wantLifecycleError: "unsupported",
		},
		{
			name: "win32 without AppEvents strips observe-controls", renderer: "win32", events: nil, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportAvailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: true,
			wantLifecycleError: "unsupported",
		},
		{
			name: "gpu with closed AppEvents strips observe-controls", renderer: "gpu", events: closedEventsOwner, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportAvailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: true,
			wantLifecycleError: "expired",
		},
		{
			name: "win32 publish and clear only", renderer: "win32", events: events, support: SupportAvailable,
			operations: []string{pub, clr}, wantPub: SupportAvailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: true,
			wantLifecycleError: "expired",
		},
		{
			name: "win32 omitted operations rejected", renderer: "win32", events: events, support: SupportAvailable,
			operations: nil, wantPub: SupportUnavailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: false,
			wantLifecycleError: "expired",
		},
		{
			name: "gpu fallback rejected", renderer: "gpu", events: events, support: SupportFallback,
			operations: []string{pub, clr, obs}, wantPub: SupportFallback, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: false,
			wantLifecycleError: "expired",
		},
		{
			name: "appkit stripped and rejected", renderer: "appkit", events: events, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportUnavailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: false,
			wantLifecycleError: "expired",
		},
		{
			name: "gtk stripped and rejected", renderer: "gtk", events: events, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportUnavailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: false,
			wantLifecycleError: "expired",
		},
		{
			name: "tui stripped and rejected", renderer: "tui", events: events, support: SupportAvailable,
			operations: []string{pub, clr, obs}, wantPub: SupportUnavailable, wantObs: SupportUnavailable,
			wantAppEvents: false, wantControlEvents: false, wantUpdates: false, wantAdmitPublish: false,
			wantLifecycleError: "expired",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			publish := &mediacontrols.Request{
				Operation:      mediacontrols.Publish,
				Title:          "Desktop Track",
				Artist:         "Composer",
				State:          mediacontrols.StatePlaying,
				PositionMillis: 2500,
				DurationMillis: 90000,
				PlaybackRate:   1.0,
				AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
			}
			app, err := New("/player", Route{
				Path: "/player",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Player",
						Text:    "Ready.",
						Actions: []Action{{ID: "play", Label: "Play"}},
					}, nil
				},
				Actions: map[string]Handle{
					"play": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"media": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{Announcement: "Updated."}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{Events: tc.events})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{
				Minimum:  1,
				Maximum:  1,
				Renderer: tc.renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation:    SupportAvailable,
					CapabilityEditor:        SupportAvailable,
					CapabilityMediaControls: tc.support,
				},
			}
			if len(tc.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityMediaControls: tc.operations}
			}
			conn := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: hello})
			if conn.Error != nil {
				t.Fatal(conn.Error)
			}
			if got := conn.Contract.OperationSupport(CapabilityMediaControls, pub); got != tc.wantPub {
				t.Fatalf("publish support = %q, want %q", got, tc.wantPub)
			}
			if got := conn.Contract.OperationSupport(CapabilityMediaControls, obs); got != tc.wantObs {
				t.Fatalf("observe support = %q, want %q", got, tc.wantObs)
			}
			if conn.AppEvents != tc.wantAppEvents || conn.MediaControlEvents != tc.wantControlEvents || conn.MediaControlsUpdates != tc.wantUpdates {
				t.Fatalf("flags AppEvents=%t MediaControlEvents=%t MediaControlsUpdates=%t, want %t %t %t",
					conn.AppEvents, conn.MediaControlEvents, conn.MediaControlsUpdates,
					tc.wantAppEvents, tc.wantControlEvents, tc.wantUpdates)
			}
			// Lifecycle events remain unavailable on desktop renderers even when media-controls AppEvents is attached.
			life := sendAppEvent(runtime, conn.Connection, Command{Kind: "lifecycle", Lifecycle: Foreground})
			if life.Error == nil || life.Error.Code != tc.wantLifecycleError {
				t.Fatalf("lifecycle reply = %+v, want error %q", life, tc.wantLifecycleError)
			}

			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/player"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cmd := Command{Kind: "action", Action: "play", RequestID: "play-1", Connection: conn.Connection, Instance: opened.Instance, Revision: 1}
			if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !tc.wantAdmitPublish {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" {
					t.Fatalf("expected unsupported admission, got %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil {
				t.Fatalf("publish admission failed: %+v", admitted)
			}
		})
	}
}

func TestMediaControlsDesktopFileDropRefusal(t *testing.T) {
	ctx := context.Background()
	publish := &mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Track", State: mediacontrols.StatePaused,
	}
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title:          "Player",
				Text:           "Ready.",
				FileDropAction: "drop",
				Actions:        []Action{{ID: "drop", Label: "Drop"}},
			}, nil
		},
		Actions: map[string]Handle{
			"drop": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"media": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityFiles: SupportAvailable, CapabilityMediaControls: SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityFiles:         {FileStreamOperation, FileDropOperation},
			CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear)},
		},
	}})
	if conn.Error != nil {
		t.Fatal(conn.Error)
	}
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	cmd := Command{Kind: "action", Action: "drop", RequestID: "drop-1", Connection: conn.Connection, Instance: opened.Instance, Revision: 1, FileDrop: true}
	if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("file-drop action reply = %+v, want validation", reply)
	}
	// Also verify presentService refuses a drop-tagged record directly.
	session := runtime.sessions[opened.Instance]
	rev := uint64(1)
	session.mu.Lock()
	record := &runtimeAction{
		sourceAction: "drop",
		dropRevision: &rev,
		response:     Response{Version: 1, Result: Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}},
	}
	reply := Reply{Version: 1, Response: &Response{Version: 1}}
	runtime.presentService(ctx, session, record, Command{Revision: 0}, &reply)
	session.mu.Unlock()
	if reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("file-drop media-controls admission = %+v, want invalid_request", reply)
	}
}

func TestMediaControlsDesktopLiveUpdatesEventsAndDisconnectCleanup(t *testing.T) {
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				events := new(AppEvents)
				defer events.Close()

				published := make(chan *MediaControlsPublication, 2)
				playing := mediacontrols.Request{
					Operation:      mediacontrols.Publish,
					Title:          "Desktop Audio",
					Artist:         "Studio",
					State:          mediacontrols.StatePlaying,
					PositionMillis: 1000,
					DurationMillis: 60000,
					PlaybackRate:   1.0,
					AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
					// BackgroundAudio intentionally false: Windows desktop allows live publication updates without Android's foreground-service flag.
					BackgroundAudio: false,
				}
				app, err := New("/", Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Player", Text: "Ready", Actions: []Action{{ID: "play", Label: "Play"}}}, nil
					},
					Actions: map[string]Handle{
						"play": func(context.Context, Request) (Result, error) {
							return Result{Service: &ServiceRequest{ID: "media", MediaControls: &playing}}, nil
						},
					},
					Services: map[string]ServiceRespond{
						"media": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
							published <- outcome.MediaControls
							return Result{Announcement: "Playing."}, nil
						},
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
				if err != nil {
					t.Fatal(err)
				}
				send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), runtime, cmd) }
				hello := send(Command{Kind: "hello", Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: renderer,
					Capabilities: map[Capability]Support{
						CapabilityNavigation:       SupportAvailable,
						CapabilityEditor:           SupportAvailable,
						CapabilitySecondaryWindows: SupportAvailable,
						CapabilityMediaControls:    SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls},
					},
				}})
				if hello.Error != nil || !hello.AppEvents || !hello.MediaControlEvents || !hello.MediaControlsUpdates {
					t.Fatalf("desktop hello = %+v", hello)
				}

				opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/"})
				begin := Command{Kind: "action", Action: "play", RequestID: "play", Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
				if reply := send(begin); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				begin.Kind = "complete"
				admitted := send(begin)
				if admitted.Error != nil || admitted.ServiceID == "" {
					t.Fatalf("admitted = %+v", admitted)
				}
				settle := Command{
					Kind: "service-result", RequestID: "settle-1", Connection: hello.Connection,
					Instance: opened.Instance, Revision: 2, ServiceID: admitted.ServiceID,
					ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: "win-smtc-1"},
				}
				if reply := send(settle); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				// Replay returns cached reply without re-running continuation.
				if reply := send(settle); reply.Error != nil || reply.Response.Announcement != "Playing." {
					t.Fatalf("replay = %+v", reply)
				}
				settle.Kind = "complete"
				if reply := send(settle); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				publication := <-published
				if publication == nil {
					t.Fatal("expected non-nil MediaControlsPublication on desktop")
				}

				controls, cancel := events.SubscribeMediaControls()
				defer cancel()
				watch := Command{Kind: "media-controls-interest", Connection: hello.Connection}
				initial := send(watch)
				if initial.Error != nil || initial.MediaControlsWatch == nil || !initial.MediaControlsWatch.Active {
					t.Fatalf("initial watch = %+v", initial)
				}
				watch.EventGeneration = initial.MediaControlsWatch.Generation

				// Deliver remote Seek event and react with live Update (BackgroundAudio: false).
				waiting := make(chan Reply, 1)
				go func() { waiting <- send(watch) }()
				synctest.Wait()
				noEvent(t, waiting)

				seekEv := mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: 12000, TimestampNanos: 100}
				if reply := send(Command{
					Kind: "media-controls-event", Connection: hello.Connection,
					EventGeneration: watch.EventGeneration, MediaControl: &seekEv,
				}); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				needEvent(t, controls, seekEv)

				updated := playing
				updated.PositionMillis = 12000
				updated.State = mediacontrols.StatePaused
				updated.PlaybackRate = 0
				updated.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
				settled := make(chan ServiceResult, 1)
				go func() {
					res, err := publication.Update(t.Context(), updated)
					if err != nil {
						t.Error(err)
					}
					settled <- res
				}()
				reply := <-waiting
				if reply.Error != nil || reply.MediaControlsUpdate == nil ||
					reply.MediaControlsUpdate.Publication != "win-smtc-1" ||
					reply.MediaControlsUpdate.Request.PositionMillis != 12000 {
					t.Fatalf("update delivery = %+v", reply)
				}
				if resReply := send(Command{
					Kind: "media-controls-result", Connection: hello.Connection,
					MediaUpdateID: reply.MediaControlsUpdate.ID,
					ServiceResult: &ServiceResult{Status: EffectCompleted},
				}); resReply.Error != nil {
					t.Fatal(resReply.Error)
				}
				if outcome := <-settled; outcome.Status != EffectCompleted {
					t.Fatalf("update outcome = %+v", outcome)
				}

				// Disconnect cancels waiting interest and ends the publication cleanly.
				waiting = make(chan Reply, 1)
				go func() { waiting <- send(watch) }()
				synctest.Wait()
				noEvent(t, waiting)
				if disc := send(Command{Kind: "disconnect", Connection: hello.Connection}); disc.Error != nil {
					t.Fatal(disc.Error)
				}
				closedReply := needInterestReply(t, waiting, "disconnect")
				if closedReply.Error == nil || closedReply.Error.Code != "expired" {
					t.Fatalf("waiting interest after disconnect = %+v, want expired", closedReply)
				}
				if outcome, err := publication.Update(t.Context(), updated); err != nil || outcome.Status != EffectCancelled {
					t.Fatalf("update after disconnect = %+v, %v, want cancelled", outcome, err)
				}
			})
		})
	}
}

func TestMediaControlsAndroidStillRequiresBackgroundAudioForPublication(t *testing.T) {
	ctx := context.Background()
	events := new(AppEvents)
	t.Cleanup(events.Close)
	fgOnly := mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Foreground", State: mediacontrols.StatePlaying,
		PlaybackRate: 1.0, BackgroundAudio: false,
	}
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Player", Text: "Ready.", Actions: []Action{{ID: "play", Label: "Play"}}}, nil
		},
		Actions: map[string]Handle{
			"play": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "media", MediaControls: &fgOnly}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"media": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	hello := mediaControlsEventHello(t, runtime, "android", true, string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls)
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	cmd := Command{Kind: "action", Action: "play", RequestID: "play-1", Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
	serviceCommand(t, ctx, runtime, cmd)
	cmd.Kind = "complete"
	admitted := serviceCommand(t, ctx, runtime, cmd)
	reply := serviceCommand(t, ctx, runtime, Command{
		Kind: "service-result", RequestID: "res-1", Connection: hello.Connection,
		Instance: opened.Instance, Revision: 2, ServiceID: admitted.ServiceID,
		ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: "unexpected-id"},
	})
	if reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("Android foreground-only publish accepted MediaControlsID: %+v", reply)
	}
}
