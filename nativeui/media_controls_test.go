package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func mediaControlsHello(renderer string, support Support, lifecycle bool, ops ...string) *Hello {
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityMediaControls: support}
	if lifecycle {
		caps[CapabilityLifecycle] = SupportAvailable
	}
	h := &Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps}
	if len(ops) > 0 {
		h.Operations = map[Capability][]string{CapabilityMediaControls: ops}
	}
	return h
}

func mediaControlsEventHello(t *testing.T, runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	t.Helper()
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: mediaControlsHello(renderer, SupportAvailable, lifecycle, operations...)})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply
}

func TestMediaControlsServiceValidationAndNegotiation(t *testing.T) {
	publish := &mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Ambient Rain", Artist: "Field Recordings", State: mediacontrols.StatePlaying,
		PositionMillis: 1000, DurationMillis: 60000, PlaybackRate: 1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek}, BackgroundAudio: true,
	}
	for _, tc := range []struct {
		name    string
		request ServiceRequest
		valid   bool
	}{
		{"publish", ServiceRequest{ID: "media", MediaControls: publish}, true},
		{"clear", ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}, true},
		{"commit refused", ServiceRequest{ID: "media", MediaControls: publish, Commit: true}, false},
		{"competing service", ServiceRequest{ID: "media", MediaControls: publish, Clipboard: &sharing.Clipboard{Text: "x"}}, false},
		{"invalid publish", ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Publish}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if (tc.request.Validate() == nil) != tc.valid {
				t.Fatalf("Validate() = %v, want valid=%t", tc.request.Validate(), tc.valid)
			}
			if tc.request.MediaControls != nil && tc.request.Clipboard == nil && tc.request.capability() != CapabilityMediaControls {
				t.Fatalf("capability = %q, want %q", tc.request.capability(), CapabilityMediaControls)
			}
		})
	}
	req := ServiceRequest{ID: "media", MediaControls: publish}
	if err := req.accept(ServiceResult{Status: EffectCompleted}); err != nil {
		t.Fatalf("completed status-only outcome rejected: %v", err)
	}
	if req.accept(ServiceResult{Status: EffectCompleted, Permission: "authorized"}) == nil {
		t.Fatal("media controls accepted a permission field")
	}
	if _, err := Negotiate(*mediaControlsHello("android", SupportAvailable, false, string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls)); err != nil {
		t.Fatalf("Negotiate rejected valid media-controls operations: %v", err)
	}
	if _, err := Negotiate(*mediaControlsHello("android", SupportAvailable, false, "publish", "unknown-op")); err == nil {
		t.Fatal("Negotiate accepted unknown media-controls operation")
	}
}

func TestMediaControlsAdmissionAndDraft(t *testing.T) {
	ctx := context.Background()
	publish := &mediacontrols.Request{
		Operation: mediacontrols.Publish, Title: "Podcast Episode", Artist: "Host", State: mediacontrols.StatePlaying,
		PositionMillis: 5000, DurationMillis: 120000, PlaybackRate: 1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop}, BackgroundAudio: true,
	}
	pub, clr := string(mediacontrols.Publish), string(mediacontrols.Clear)
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		want           bool
	}{
		{"native Android publish", "android", SupportAvailable, []string{pub, clr}, true},
		{"native UIKit publish", "uikit", SupportAvailable, []string{pub, clr}, true},
		{"older Android without operations", "android", SupportAvailable, nil, false},
		{"older UIKit without operations", "uikit", SupportAvailable, nil, false},
		{"clear only rejects publish", "android", SupportAvailable, []string{clr}, false},
		{"UIKit clear only rejects publish", "uikit", SupportAvailable, []string{clr}, false},
		{"fallback rejected", "android", SupportFallback, []string{pub}, false},
		{"UIKit fallback rejected", "uikit", SupportFallback, []string{pub}, false},
		{"WebView rejected", "webview", SupportAvailable, []string{pub}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var continuations int
			rt, conn, inst := openClipApp(t, Route{
				Path: "/player",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Player", Actions: []Action{{ID: "play", Label: "Publish Now Playing"}}, Form: &Form{Fields: []Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}}}}, nil
				},
				Actions: map[string]Handle{"play": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}, nil
				}},
				Services: map[string]ServiceRespond{"media": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					continuations++
					if request.Values["notes"] != "newer draft" || request.Service.MediaControls.Operation != mediacontrols.Publish || outcome.Status != EffectCompleted {
						t.Errorf("continuation received %v, %v", request.Values, outcome)
					}
					return Result{Announcement: "Now Playing updated."}, nil
				}},
			}, RuntimeOptions{}, mediaControlsHello(tc.renderer, tc.support, false, tc.operations...))

			cmd := Command{Kind: "action", Action: "play", RequestID: "play-1", Connection: conn, Instance: inst, Revision: 1, Values: map[string]string{"notes": "draft"}}
			if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action reply: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, cmd)
			if !tc.want {
				assertRefusedCode(t, admitted, "unsupported", "unsupported media controls")
				if continuations != 0 {
					t.Fatalf("unexpected continuations=%d", continuations)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.MediaControls.Title != "Podcast Episode" {
				t.Fatalf("publish refused: %+v", admitted)
			}
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.Revision = "service-result", "settled-1", admitted.ServiceID, 2
			cmd.Values["notes"], cmd.ServiceResult = "newer draft", &ServiceResult{Status: EffectCompleted}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, cmd); reply.Error != nil || reply.Response.Announcement != "Now Playing updated." {
					t.Fatalf("service-result failed: %+v", reply)
				}
			}
			cmd.Kind = "complete"
			if settled := serviceCommand(t, ctx, rt, cmd); settled.Error != nil || continuations != 1 || !settled.Editor.Dirty || settled.Editor.Values["notes"] != "newer draft" {
				t.Fatalf("settlement lost draft or replayed continuation: %+v", settled)
			}
		})
	}
}

func TestMediaControlsRequiresExplicitNonCommittingActionAndRefusesContinuation(t *testing.T) {
	request := &ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}
	for _, tc := range []struct {
		name          string
		commit, clear bool
		want          string
	}{
		{name: "non-committing action"},
		{name: "commit", commit: true, want: "nativeui: media controls require a non-committing action"},
		{name: "clear draft", clear: true, want: "nativeui: media controls require an explicit action that preserves the screen and editor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Player", Text: "Clear Now Playing.", Actions: []Action{{ID: "clear", Label: "Clear", Commit: tc.commit}}}, nil
				},
				Actions: map[string]Handle{"clear": func(context.Context, Request) (Result, error) {
					return Result{Service: request, ClearDraft: tc.clear}, nil
				}},
				Services: map[string]ServiceRespond{"media": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
			}
			app, err := New("/", route)
			if err != nil {
				t.Fatal(err)
			}
			response, err := app.Dispatch(t.Context(), "/", "clear", nil)
			if tc.want == "" {
				if err != nil || response.Service == nil || response.Service.MediaControls == nil {
					t.Fatalf("non-committing action refused: %+v, %v", response, err)
				}
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.want)
			}
			if _, err := app.commandResult(t.Context(), route, Result{Service: request}, nil, false); err == nil ||
				err.Error() != "nativeui: media controls require an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation media-controls request was not refused: %v", err)
			}
		})
	}

	rt, _, inst := openClipApp(t, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Player", Text: "Ready.", Actions: []Action{{ID: "clear", Label: "Clear"}}}, nil
		},
		Actions:  map[string]Handle{"clear": func(context.Context, Request) (Result, error) { return Result{Service: request}, nil }},
		Services: map[string]ServiceRespond{"media": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
	}, RuntimeOptions{}, mediaControlsHello("android", SupportAvailable, false, string(mediacontrols.Clear)))
	session := rt.sessions[inst]
	session.mu.Lock()
	reply := Reply{Version: 1, Response: &Response{Version: 1}}
	rt.presentService(context.Background(), session, &runtimeAction{sourceAction: "clear", resolves: "prior-service-id", response: Response{Version: 1, Result: Result{Service: request}}}, Command{Revision: 0}, &reply)
	session.mu.Unlock()
	if reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("continuation admission = %+v, want invalid_request", reply)
	}
}

func TestAppEventsMediaControlsDiscovery(t *testing.T) {
	events, closed := new(AppEvents), new(AppEvents)
	t.Cleanup(events.Close)
	closed.Close()
	pub, clr, obs := string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls
	for _, tc := range []struct {
		name, renderer   string
		events           *AppEvents
		lifecycle        bool
		operations       []string
		wantPub, wantObs Support
		interestError    string
	}{
		{"full", "android", events, true, []string{pub, clr, obs}, SupportAvailable, SupportAvailable, ""},
		{"publish only", "android", events, true, []string{pub, clr}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"observe only", "android", events, true, []string{obs}, SupportUnavailable, SupportAvailable, ""},
		{"legacy Android", "android", events, true, nil, SupportUnavailable, SupportUnavailable, "unsupported"},
		{"no lifecycle", "android", events, false, []string{pub, obs}, SupportAvailable, SupportUnavailable, "expired"},
		{"no owner", "android", nil, true, []string{pub, obs}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"closed owner", "android", closed, true, []string{pub, obs}, SupportAvailable, SupportUnavailable, "expired"},
		{"UIKit full", "uikit", events, true, []string{pub, clr, obs}, SupportAvailable, SupportAvailable, ""},
		{"UIKit publish only", "uikit", events, true, []string{pub, clr}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"UIKit no lifecycle", "uikit", events, false, []string{pub, obs}, SupportAvailable, SupportUnavailable, "expired"},
		{"UIKit no owner", "uikit", nil, true, []string{pub, obs}, SupportAvailable, SupportUnavailable, "unsupported"},
		{"WebView", "webview", events, true, []string{pub, obs}, SupportUnavailable, SupportUnavailable, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.events, nil)
			hello := mediaControlsEventHello(t, runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if hello.Contract.OperationSupport(CapabilityMediaControls, pub) != tc.wantPub ||
				hello.Contract.OperationSupport(CapabilityMediaControls, obs) != tc.wantObs ||
				hello.MediaControlEvents != (tc.wantObs == SupportAvailable) {
				t.Fatalf("unexpected media-controls hello: %+v", hello)
			}
			reply := sendAppEvent(runtime, hello.Connection, Command{Kind: "media-controls-interest"})
			if tc.interestError == "" {
				if reply.Error != nil || reply.MediaControlsWatch == nil || reply.MediaControlsWatch.Active {
					t.Fatalf("discovery started media-controls observation: %+v", reply)
				}
			} else if reply.MediaControlsWatch != nil || reply.Error == nil || reply.Error.Code != tc.interestError {
				t.Fatalf("media-controls interest = %+v, want %q", reply, tc.interestError)
			}
		})
	}
}

func TestAppEventsMediaControlsDemandDeliveryAndBackgroundSurvival(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				events := new(AppEvents)
				defer events.Close()
				runtime := eventRuntime(t, events, nil)
				hello := mediaControlsEventHello(t, runtime, renderer, true, string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls)
				send := func(c Command) Reply { return serviceCommand(t, context.Background(), runtime, c) }
				cmd := func(kind string) Command { return Command{Kind: kind, Connection: hello.Connection} }
				watch := func(reply Reply, active bool) uint64 {
					t.Helper()
					if reply.Error != nil || reply.MediaControlsWatch == nil || reply.MediaControlsWatch.Active != active {
						t.Fatalf("media-controls interest = %+v, want active %v", reply, active)
					}
					return reply.MediaControlsWatch.Generation
				}
				wait := func(gen uint64) <-chan Reply {
					t.Helper()
					c := cmd("media-controls-interest")
					c.EventGeneration = gen
					done := make(chan Reply, 1)
					go func() { done <- send(c) }()
					synctest.Wait()
					noEvent(t, done)
					return done
				}
				deliver := func(gen uint64, ev *mediacontrols.ControlEvent, wantCode string) {
					t.Helper()
					c := cmd("media-controls-event")
					c.EventGeneration, c.MediaControl = gen, ev
					reply := send(c)
					if wantCode == "" && reply.Error != nil || wantCode != "" && (reply.Error == nil || reply.Error.Code != wantCode) {
						t.Fatalf("media-controls event = %+v, want error %q", reply, wantCode)
					}
				}

				idle := watch(send(cmd("media-controls-interest")), false)
				deliver(idle, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, TimestampNanos: 1}, "stale")

				waiting := wait(idle)
				dup := cmd("media-controls-interest")
				dup.EventGeneration = idle
				if reply := send(dup); reply.Error == nil || reply.Error.Code != "pending" {
					t.Fatalf("duplicate waiter = %+v, want pending", reply)
				}

				controls, cancel := events.SubscribeMediaControls()
				defer cancel()
				active := watch(needInterestReply(t, waiting, "subscribe"), true)

				deliver(active, nil, "invalid_request")
				deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: -5, TimestampNanos: 2}, "invalid_request")
				deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, SeekPositionMillis: 100, TimestampNanos: 3}, "invalid_request")
				deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, TimestampNanos: 0}, "invalid_request")
				noEvent(t, controls)

				bg := cmd("lifecycle")
				bg.Lifecycle = Background
				if reply := send(bg); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				for _, ev := range []mediacontrols.ControlEvent{
					{Command: mediacontrols.ActionNext, TimestampNanos: 10},
					{Command: mediacontrols.ActionNext, TimestampNanos: 20},
					{Command: mediacontrols.ActionSeek, SeekPositionMillis: 42000, TimestampNanos: 30},
				} {
					e := ev
					deliver(active, &e, "")
					needEvent(t, controls, e)
				}

				waiting = wait(active)
				cancel()
				closedEvents(t, controls)
				inactive := watch(needInterestReply(t, waiting, "cancel"), false)
				deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPause, TimestampNanos: 40}, "stale")
				deliver(inactive, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPause, TimestampNanos: 50}, "stale")

				waiting = wait(inactive)
				if reply := send(cmd("events-close")); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				if closedReply := needInterestReply(t, waiting, "events-close"); closedReply.Error == nil || closedReply.Error.Code != "expired" {
					t.Fatalf("events-close reply = %+v, want expired", closedReply)
				}
			})
		})
	}
}

func TestMediaControlsPublicationSettlesPauseAndStopWhileHidden(t *testing.T) {
	for _, tc := range []struct {
		name            string
		renderer        string
		backgroundAudio bool
		sessionID       string
	}{
		{"android-background", "android", true, "android-media-session"},
		{"uikit-background", "uikit", true, "uikit-media-session-bg"},
		{"uikit-foreground", "uikit", false, "uikit-media-session-fg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				events := new(AppEvents)
				defer events.Close()
				published := make(chan *MediaControlsPublication, 2)
				playing := mediacontrols.Request{
					Operation: mediacontrols.Publish, Title: "Podcast", State: mediacontrols.StatePlaying,
					PlaybackRate: 1, BackgroundAudio: tc.backgroundAudio, AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop},
				}
				app, err := New("/", Route{
					Path: "/",
					Screen: func(context.Context, Request) (Screen, error) {
						return Screen{Title: "Player", Text: "Podcast", Actions: []Action{{ID: "play", Label: "Play"}}}, nil
					},
					Actions: map[string]Handle{"play": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "media", MediaControls: &playing}}, nil
					}},
					Services: map[string]ServiceRespond{"media": func(_ context.Context, _ Request, o ServiceResult) (Result, error) {
						published <- o.MediaControls
						return Result{}, nil
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
				if err != nil {
					t.Fatal(err)
				}
				hello := func() Reply {
					return mediaControlsEventHello(t, runtime, tc.renderer, true, "publish", "clear", mediacontrols.ObserveControls)
				}
				owner, other := hello(), hello()
				if !owner.MediaControlsUpdates {
					t.Fatalf("%s did not negotiate media controls updates", tc.renderer)
				}
				send := func(c Command) Reply { return serviceCommand(t, t.Context(), runtime, c) }
				open := send(Command{Kind: "open", Connection: owner.Connection, Route: "/"})
				admitted := runFileAction(t, runtime, owner.Connection, open.Instance, "play", "play")
				if admitted.Error != nil || admitted.ServiceID == "" {
					t.Fatalf("publish admission = %+v", admitted)
				}
				if reply := send(Command{Kind: "service-result", RequestID: "publish-result", Connection: owner.Connection, Instance: open.Instance, Revision: 2, ServiceID: admitted.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: tc.sessionID}}); reply.Error != nil {
					t.Fatal(reply.Error)
				}
				publication := <-published
				if publication == nil {
					t.Fatal("completed publish did not return a publication")
				}

				controls, cancel := events.SubscribeMediaControls()
				defer cancel()
				watch := Command{Kind: "media-controls-interest", Connection: owner.Connection}
				reply := send(watch)
				if reply.Error != nil || reply.MediaControlsWatch == nil || !reply.MediaControlsWatch.Active {
					t.Fatalf("initial media controls watch = %+v", reply)
				}
				watch.EventGeneration = reply.MediaControlsWatch.Generation
				if tc.backgroundAudio {
					if reply := send(Command{Kind: "lifecycle", Connection: owner.Connection, Lifecycle: Background}); reply.Error != nil {
						t.Fatal(reply.Error)
					}
				}
				paused := playing
				paused.State, paused.PositionMillis, paused.PlaybackRate = mediacontrols.StatePaused, 4200, 0
				for i, step := range []struct {
					remote  mediacontrols.Action
					request mediacontrols.Request
				}{
					{mediacontrols.ActionPause, paused},
					{mediacontrols.ActionStop, mediacontrols.Request{Operation: mediacontrols.Clear}},
				} {
					waiting := make(chan Reply, 1)
					go func() { waiting <- send(watch) }()
					synctest.Wait()
					noEvent(t, waiting)
					event := mediacontrols.ControlEvent{Command: step.remote, TimestampNanos: int64(i + 1)}
					if reply := send(Command{Kind: "media-controls-event", Connection: owner.Connection, EventGeneration: watch.EventGeneration, MediaControl: &event}); reply.Error != nil {
						t.Fatal(reply.Error)
					}
					needEvent(t, controls, event)
					settled := make(chan ServiceResult, 1)
					go func() {
						outcome, err := publication.Update(t.Context(), step.request)
						if err != nil {
							t.Error(err)
						}
						settled <- outcome
					}()
					reply := <-waiting
					task := reply.MediaControlsUpdate
					if reply.Error != nil || task == nil || task.Publication != tc.sessionID ||
						task.Request.Operation != step.request.Operation || task.Request.State != step.request.State ||
						task.Request.PositionMillis != step.request.PositionMillis || reply.ServiceID != "" || reply.Editor != nil {
						t.Fatalf("media update = %+v, task = %+v", reply, task)
					}
					noEvent(t, settled)
					if reply := send(Command{Kind: "media-controls-interest", Connection: other.Connection}); reply.MediaControlsUpdate != nil {
						t.Fatalf("another host received the media update: %+v", reply)
					}
					result := Command{Kind: "media-controls-result", Connection: other.Connection, MediaUpdateID: task.ID, ServiceResult: &ServiceResult{Status: EffectCompleted}}
					if reply := send(result); reply.Error == nil || reply.Error.Code != "stale" {
						t.Fatalf("other host settled the media update: %+v", reply)
					}
					result.Connection = owner.Connection
					if reply := send(result); reply.Error != nil {
						t.Fatal(reply.Error)
					}
					if outcome := <-settled; outcome.Status != EffectCompleted {
						t.Fatalf("media update outcome = %+v", outcome)
					}
					if reply := send(result); reply.Error == nil || reply.Error.Code != "stale" {
						t.Fatalf("settlement accepted twice: %+v", reply)
					}
				}
				if outcome, err := publication.Update(t.Context(), playing); err != nil || outcome.Status != EffectCancelled {
					t.Fatalf("clear left a publication that can restart playback: %+v, %v", outcome, err)
				}
			})
		})
	}
}
