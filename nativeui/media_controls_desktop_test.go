package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
)

func desktopMediaRoute(path string, req *mediacontrols.Request, onMedia ServiceRespond) Route {
	return Route{
		Path: path,
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Player", Text: "Ready.", Actions: []Action{{ID: "play", Label: "Play"}}}, nil
		},
		Actions: map[string]Handle{"play": func(context.Context, Request) (Result, error) {
			return Result{Service: &ServiceRequest{ID: "media", MediaControls: req}}, nil
		}},
		Services: map[string]ServiceRespond{"media": onMedia},
	}
}

func TestMediaControlsDesktopDiscoveryAndAdmission(t *testing.T) {
	ctx := context.Background()
	pub, clr, obs := string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls
	allOps, pubClr := []string{pub, clr, obs}, []string{pub, clr}
	events, closedOwner := new(AppEvents), new(AppEvents)
	t.Cleanup(events.Close)
	closedOwner.Close()

	publish := &mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Desktop Track", Artist: "Composer", State: mediacontrols.StatePlaying,
		PositionMillis: 2500, DurationMillis: 90000, PlaybackRate: 1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
	}
	route := desktopMediaRoute("/player", publish, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Announcement: "Updated."}, nil
	})

	for _, tc := range []struct {
		name, renderer        string
		events                *AppEvents
		support               Support
		operations            []string
		wantPub, wantObs      Support
		wantEvents, wantAdmit bool
		wantLifecycleError    string
	}{
		{"win32 full with AppEvents", "win32", events, SupportAvailable, allOps, SupportAvailable, SupportAvailable, true, true, "unsupported"},
		{"gpu full with AppEvents", "gpu", events, SupportAvailable, allOps, SupportAvailable, SupportAvailable, true, true, "unsupported"},
		{"win32 without AppEvents strips observe-controls", "win32", nil, SupportAvailable, allOps, SupportAvailable, SupportUnavailable, false, true, "unsupported"},
		{"gpu with closed AppEvents strips observe-controls", "gpu", closedOwner, SupportAvailable, allOps, SupportAvailable, SupportUnavailable, false, true, "expired"},
		{"win32 publish and clear only", "win32", events, SupportAvailable, pubClr, SupportAvailable, SupportUnavailable, false, true, "expired"},
		{"win32 omitted operations rejected", "win32", events, SupportAvailable, nil, SupportUnavailable, SupportUnavailable, false, false, "expired"},
		{"gpu fallback rejected", "gpu", events, SupportFallback, allOps, SupportFallback, SupportUnavailable, false, false, "expired"},
		{"appkit stripped and rejected", "appkit", events, SupportAvailable, allOps, SupportUnavailable, SupportUnavailable, false, false, "expired"},
		{"gtk stripped and rejected", "gtk", events, SupportAvailable, allOps, SupportUnavailable, SupportUnavailable, false, false, "expired"},
		{"tui stripped and rejected", "tui", events, SupportAvailable, allOps, SupportUnavailable, SupportUnavailable, false, false, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/player", route)
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{Events: tc.events})
			if err != nil {
				t.Fatal(err)
			}
			hello := &Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityMediaControls: tc.support}}
			if len(tc.operations) > 0 {
				hello.Operations = map[Capability][]string{CapabilityMediaControls: tc.operations}
			}
			conn := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: hello})
			if conn.Error != nil {
				t.Fatal(conn.Error)
			}
			if got := conn.Contract.OperationSupport(CapabilityMediaControls, pub); got != tc.wantPub {
				t.Fatalf("publish support = %q, want %q", got, tc.wantPub)
			}
			if got := conn.Contract.OperationSupport(CapabilityMediaControls, obs); got != tc.wantObs {
				t.Fatalf("observe support = %q, want %q", got, tc.wantObs)
			}
			if conn.AppEvents != tc.wantEvents || conn.MediaControlEvents != tc.wantEvents || conn.MediaControlsUpdates != tc.wantEvents {
				t.Fatalf("flags AppEvents=%t MediaControlEvents=%t MediaControlsUpdates=%t, want %t", conn.AppEvents, conn.MediaControlEvents, conn.MediaControlsUpdates, tc.wantEvents)
			}
			assertAudioErrCode(t, sendAppEvent(rt, conn.Connection, Command{Kind: "lifecycle", Lifecycle: Foreground}), tc.wantLifecycleError, "lifecycle")
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/player"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			admitted := runFileAction(t, rt, conn.Connection, opened.Instance, "play-1", "play")
			if !tc.wantAdmit {
				assertRefusedCode(t, admitted, "unsupported", "publish")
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
	publish := &mediacontrols.Request{Operation: mediacontrols.Publish, Title: "Track", State: mediacontrols.StatePaused}
	route := Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Player", Text: "Ready.", FileDropAction: "drop", Actions: []Action{{ID: "drop", Label: "Drop"}}}, nil
		},
		Actions: map[string]Handle{"drop": func(context.Context, Request) (Result, error) {
			return Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}, nil
		}},
		Services: map[string]ServiceRespond{"media": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
	}
	rt, conn, inst := openClipApp(t, route, RuntimeOptions{}, &Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityFiles: SupportAvailable, CapabilityMediaControls: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileDropOperation}, CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear)}},
	})
	assertAudioErrCode(t, serviceCommand(t, ctx, rt, Command{Kind: "action", Action: "drop", RequestID: "drop-1", Connection: conn, Instance: inst, Revision: 1, FileDrop: true}), "validation", "file-drop action")
	session, rev := rt.sessions[inst], uint64(1)
	session.mu.Lock()
	record := &runtimeAction{sourceAction: "drop", dropRevision: &rev, response: Response{Version: 1, Result: Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}}}
	reply := Reply{Version: 1, Response: &Response{Version: 1}}
	rt.presentService(ctx, session, record, Command{Revision: 0}, &reply)
	session.mu.Unlock()
	assertAudioErrCode(t, reply, "invalid_request", "file-drop media-controls admission")
}

func TestMediaControlsDesktopLiveUpdatesEventsAndDisconnectCleanup(t *testing.T) {
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				events := new(AppEvents)
				defer events.Close()
				published := make(chan *MediaControlsPublication, 2)
				playing := mediacontrols.Request{
					Operation: mediacontrols.Publish, Title: "Desktop Audio", Artist: "Studio", State: mediacontrols.StatePlaying,
					PositionMillis: 1000, DurationMillis: 60000, PlaybackRate: 1.0,
					AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
				}
				app, err := New("/", desktopMediaRoute("/", &playing, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					published <- outcome.MediaControls
					return Result{Announcement: "Playing."}, nil
				}))
				if err != nil {
					t.Fatal(err)
				}
				rt, err := NewRuntime(app, RuntimeOptions{Events: events})
				if err != nil {
					t.Fatal(err)
				}
				send := func(cmd Command) Reply { return serviceCommand(t, t.Context(), rt, cmd) }
				hello := send(Command{Kind: "hello", Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: renderer,
					Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySecondaryWindows: SupportAvailable, CapabilityMediaControls: SupportAvailable},
					Operations:   map[Capability][]string{CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls}},
				}})
				if hello.Error != nil || !hello.AppEvents || !hello.MediaControlEvents || !hello.MediaControlsUpdates {
					t.Fatalf("desktop hello = %+v", hello)
				}
				opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/"})
				admitted := runFileAction(t, rt, hello.Connection, opened.Instance, "play", "play")
				if admitted.Error != nil || admitted.ServiceID == "" {
					t.Fatalf("admitted = %+v", admitted)
				}
				settle := Command{Kind: "service-result", RequestID: "settle-1", Connection: hello.Connection, Instance: opened.Instance, Revision: 2, ServiceID: admitted.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: "win-smtc-1"}}
				if reply := send(settle); reply.Error != nil {
					t.Fatal(reply.Error)
				}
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
				watch.EventGeneration = assertAudioWatch(t, initial, (*NetworkWatch)(initial.MediaControlsWatch), true, "initial watch")

				waitWatch := func() <-chan Reply {
					ch := make(chan Reply, 1)
					go func() { ch <- send(watch) }()
					synctest.Wait()
					noEvent(t, ch)
					return ch
				}
				waiting := waitWatch()
				seekEv := mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: 12000, TimestampNanos: 100}
				if reply := send(Command{Kind: "media-controls-event", Connection: hello.Connection, EventGeneration: watch.EventGeneration, MediaControl: &seekEv}); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				needEvent(t, controls, seekEv)

				updated := playing
				updated.PositionMillis, updated.State, updated.PlaybackRate, updated.AllowedActions = 12000, mediacontrols.StatePaused, 0, []mediacontrols.Action{mediacontrols.ActionPlay}
				settled := make(chan ServiceResult, 1)
				go func() {
					res, err := publication.Update(t.Context(), updated)
					if err != nil {
						t.Error(err)
					}
					settled <- res
				}()
				reply := <-waiting
				if reply.Error != nil || reply.MediaControlsUpdate == nil || reply.MediaControlsUpdate.Publication != "win-smtc-1" || reply.MediaControlsUpdate.Request.PositionMillis != 12000 {
					t.Fatalf("update delivery = %+v", reply)
				}
				if resReply := send(Command{Kind: "media-controls-result", Connection: hello.Connection, MediaUpdateID: reply.MediaControlsUpdate.ID, ServiceResult: &ServiceResult{Status: EffectCompleted}}); resReply.Error != nil {
					t.Fatal(resReply.Error)
				}
				if outcome := <-settled; outcome.Status != EffectCompleted {
					t.Fatalf("update outcome = %+v", outcome)
				}

				waiting = waitWatch()
				if disc := send(Command{Kind: "disconnect", Connection: hello.Connection}); disc.Error != nil {
					t.Fatal(disc.Error)
				}
				assertAudioErrCode(t, needInterestReply(t, waiting, "disconnect"), "expired", "waiting interest after disconnect")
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
	fgOnly := mediacontrols.Request{Operation: mediacontrols.Publish, Title: "Foreground", State: mediacontrols.StatePlaying, PlaybackRate: 1.0}
	app, err := New("/", desktopMediaRoute("/", &fgOnly, func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	hello := mediaControlsEventHello(t, rt, "android", true, string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls)
	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	admitted := runFileAction(t, rt, hello.Connection, opened.Instance, "play-1", "play")
	assertAudioErrCode(t, serviceCommand(t, ctx, rt, Command{
		Kind: "service-result", RequestID: "res-1", Connection: hello.Connection, Instance: opened.Instance, Revision: 2, ServiceID: admitted.ServiceID,
		ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: "unexpected-id"},
	}), "validation", "Android foreground-only publish")
}
