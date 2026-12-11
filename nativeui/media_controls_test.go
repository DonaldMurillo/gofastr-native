package nativeui

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestMediaControlsServiceValidationAndNegotiation(t *testing.T) {
	publish := &mediacontrols.Request{
		Operation:       mediacontrols.Publish,
		Title:           "Ambient Rain",
		Artist:          "Field Recordings",
		State:           mediacontrols.StatePlaying,
		PositionMillis:  1000,
		DurationMillis:  60000,
		PlaybackRate:    1.0,
		AllowedActions:  []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
		BackgroundAudio: true,
	}
	clearReq := &mediacontrols.Request{Operation: mediacontrols.Clear}

	for _, tc := range []struct {
		name    string
		request ServiceRequest
		valid   bool
	}{
		{"publish", ServiceRequest{ID: "media", MediaControls: publish}, true},
		{"clear", ServiceRequest{ID: "media", MediaControls: clearReq}, true},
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
	if err := req.accept(ServiceResult{Status: EffectCompleted, Permission: "authorized"}); err == nil {
		t.Fatal("media controls accepted a permission field")
	}

	validHello := Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: "android",
		Capabilities: map[Capability]Support{
			CapabilityNavigation:    SupportAvailable,
			CapabilityEditor:        SupportAvailable,
			CapabilityMediaControls: SupportAvailable,
		},
		Operations: map[Capability][]string{
			CapabilityMediaControls: {string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls},
		},
	}
	if _, err := Negotiate(validHello); err != nil {
		t.Fatalf("Negotiate rejected valid media-controls operations: %v", err)
	}
	badHello := validHello
	badHello.Operations = map[Capability][]string{
		CapabilityMediaControls: {"publish", "unknown-op"},
	}
	if _, err := Negotiate(badHello); err == nil {
		t.Fatal("Negotiate accepted unknown media-controls operation")
	}
}

func TestMediaControlsAdmissionAndDraft(t *testing.T) {
	ctx := context.Background()
	publish := &mediacontrols.Request{
		Operation:       mediacontrols.Publish,
		Title:           "Podcast Episode",
		Artist:          "Host",
		State:           mediacontrols.StatePlaying,
		PositionMillis:  5000,
		DurationMillis:  120000,
		PlaybackRate:    1.0,
		AllowedActions:  []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop},
		BackgroundAudio: true,
	}
	for _, tc := range []struct {
		name, renderer string
		support        Support
		operations     []string
		want           bool
	}{
		{"native Android publish", "android", SupportAvailable, []string{string(mediacontrols.Publish), string(mediacontrols.Clear)}, true},
		{"older Android without operations", "android", SupportAvailable, nil, false},
		{"clear only rejects publish", "android", SupportAvailable, []string{string(mediacontrols.Clear)}, false},
		{"fallback rejected", "android", SupportFallback, []string{string(mediacontrols.Publish)}, false},
		{"WebView rejected", "webview", SupportAvailable, []string{string(mediacontrols.Publish)}, false},
		{"UIKit rejected", "uikit", SupportAvailable, []string{string(mediacontrols.Publish)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var actions, continuations int
			app, err := New("/player", Route{
				Path: "/player",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title:   "Player",
						Actions: []Action{{ID: "play", Label: "Publish Now Playing"}},
						Form:    &Form{Fields: []Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}}},
					}, nil
				},
				Actions: map[string]Handle{"play": func(context.Context, Request) (Result, error) {
					actions++
					return Result{Service: &ServiceRequest{ID: "media", MediaControls: publish}}, nil
				}},
				Services: map[string]ServiceRespond{"media": func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
					continuations++
					if request.Values["notes"] != "newer draft" || request.Service.MediaControls.Operation != mediacontrols.Publish || outcome.Status != EffectCompleted {
						t.Errorf("continuation received %v, %v", request.Values, outcome)
					}
					return Result{Announcement: "Now Playing updated."}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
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
			opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/player"})
			if opened.Error != nil || actions != 0 || continuations != 0 {
				t.Fatalf("open failed: %+v", opened)
			}
			cmd := Command{Kind: "action", Action: "play", RequestID: "play-1", Connection: conn.Connection, Instance: opened.Instance, Revision: 1, Values: map[string]string{"notes": "draft"}}
			if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("action reply: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, runtime, cmd)
			if !tc.want {
				if admitted.Error == nil || admitted.Error.Code != "unsupported" || admitted.ServiceID != "" || continuations != 0 {
					t.Fatalf("unsupported operation admitted: %+v", admitted)
				}
				return
			}
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || admitted.Response.Service.MediaControls.Title != "Podcast Episode" {
				t.Fatalf("publish refused: %+v", admitted)
			}
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.Revision = "service-result", "settled-1", admitted.ServiceID, 2
			cmd.Values["notes"] = "newer draft"
			cmd.ServiceResult = &ServiceResult{Status: EffectCompleted}
			for range 2 {
				if reply := serviceCommand(t, ctx, runtime, cmd); reply.Error != nil || reply.Response.Announcement != "Now Playing updated." {
					t.Fatalf("service-result failed: %+v", reply)
				}
			}
			cmd.Kind = "complete"
			settled := serviceCommand(t, ctx, runtime, cmd)
			if settled.Error != nil || continuations != 1 || !settled.Editor.Dirty || settled.Editor.Values["notes"] != "newer draft" {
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
					return Screen{
						Title:   "Player",
						Text:    "Clear Now Playing.",
						Actions: []Action{{ID: "clear", Label: "Clear", Commit: tc.commit}},
					}, nil
				},
				Actions: map[string]Handle{"clear": func(context.Context, Request) (Result, error) {
					return Result{Service: request, ClearDraft: tc.clear}, nil
				}},
				Services: map[string]ServiceRespond{"media": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				}},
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
			if _, err := app.result(t.Context(), route, Result{Service: request}, nil, false); err == nil ||
				err.Error() != "nativeui: media controls require an explicit action that preserves the screen and editor" {
				t.Fatalf("continuation media-controls request was not refused: %v", err)
			}
		})
	}

	// Verify runtime.presentService also refuses a continuation record (record.resolves != "").
	ctx := context.Background()
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Player", Text: "Ready.", Actions: []Action{{ID: "clear", Label: "Clear"}}}, nil
		},
		Actions: map[string]Handle{"clear": func(context.Context, Request) (Result, error) {
			return Result{Service: request}, nil
		}},
		Services: map[string]ServiceRespond{"media": func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn := serviceCommand(t, ctx, runtime, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityMediaControls: SupportAvailable,
		},
		Operations: map[Capability][]string{CapabilityMediaControls: {string(mediacontrols.Clear)}},
	}})
	if conn.Error != nil {
		t.Fatal(conn.Error)
	}
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	session := runtime.sessions[opened.Instance]
	session.mu.Lock()
	record := &runtimeAction{
		sourceAction: "clear",
		resolves:     "prior-service-id",
		response:     Response{Version: 1, Result: Result{Service: request}},
	}
	reply := Reply{Version: 1, Response: &Response{Version: 1}}
	runtime.presentService(ctx, session, record, Command{Revision: 0}, &reply)
	session.mu.Unlock()
	if reply.Error == nil || reply.Error.Code != "invalid_request" {
		t.Fatalf("continuation admission = %+v, want invalid_request", reply)
	}
}

func mediaControlsEventHello(t *testing.T, runtime *Runtime, renderer string, lifecycle bool, operations ...string) Reply {
	t.Helper()
	hello := Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: renderer,
		Capabilities: map[Capability]Support{
			CapabilityNavigation:    SupportAvailable,
			CapabilityEditor:        SupportAvailable,
			CapabilityMediaControls: SupportAvailable,
		},
	}
	if len(operations) > 0 {
		hello.Operations = map[Capability][]string{CapabilityMediaControls: operations}
	}
	if lifecycle {
		hello.Capabilities[CapabilityLifecycle] = SupportAvailable
	}
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	return reply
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
		{"UIKit", "uikit", events, true, []string{pub, obs}, SupportUnavailable, SupportUnavailable, "unsupported"},
		{"WebView", "webview", events, true, []string{pub, obs}, SupportUnavailable, SupportUnavailable, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := eventRuntime(t, tc.events, nil)
			hello := mediaControlsEventHello(t, runtime, tc.renderer, tc.lifecycle, tc.operations...)
			if got := hello.Contract.OperationSupport(CapabilityMediaControls, pub); got != tc.wantPub {
				t.Fatalf("publish support = %q, want %q", got, tc.wantPub)
			}
			if got := hello.Contract.OperationSupport(CapabilityMediaControls, obs); got != tc.wantObs ||
				hello.MediaControlEvents != (tc.wantObs == SupportAvailable) {
				t.Fatalf("observe support = %q, handshake = %t, want %q", got, hello.MediaControlEvents, tc.wantObs)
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
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		runtime := eventRuntime(t, events, nil)
		hello := mediaControlsEventHello(t, runtime, "android", true, string(mediacontrols.Publish), string(mediacontrols.Clear), mediacontrols.ObserveControls)
		send := func(command Command) Reply { return serviceCommand(t, context.Background(), runtime, command) }
		command := func(kind string) Command { return Command{Kind: kind, Connection: hello.Connection} }
		watch := func(reply Reply, active bool) uint64 {
			t.Helper()
			if reply.Error != nil || reply.MediaControlsWatch == nil || reply.MediaControlsWatch.Active != active {
				t.Fatalf("media-controls interest = %+v, want active %v", reply, active)
			}
			return reply.MediaControlsWatch.Generation
		}
		wait := func(generation uint64) <-chan Reply {
			t.Helper()
			c := command("media-controls-interest")
			c.EventGeneration = generation
			done := make(chan Reply, 1)
			go func() { done <- send(c) }()
			synctest.Wait()
			noEvent(t, done)
			return done
		}
		deliver := func(generation uint64, ev *mediacontrols.ControlEvent, wantCode string) {
			t.Helper()
			c := command("media-controls-event")
			c.EventGeneration, c.MediaControl = generation, ev
			reply := send(c)
			if wantCode == "" && reply.Error != nil || wantCode != "" && (reply.Error == nil || reply.Error.Code != wantCode) {
				t.Fatalf("media-controls event = %+v, want error %q", reply, wantCode)
			}
		}

		// No subscriber yet: inactive watch and stale delivery.
		idle := watch(send(command("media-controls-interest")), false)
		deliver(idle, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, TimestampNanos: 1}, "stale")

		waiting := wait(idle)
		// Duplicate waiter is rejected as pending.
		dup := command("media-controls-interest")
		dup.EventGeneration = idle
		if reply := send(dup); reply.Error == nil || reply.Error.Code != "pending" {
			t.Fatalf("duplicate waiter = %+v, want pending", reply)
		}

		// Subscribing activates observation immediately.
		controls, cancel := events.SubscribeMediaControls()
		defer cancel()
		active := watch(needInterestReply(t, waiting, "subscribe"), true)

		// Validation rejects malformed events even with active generation.
		deliver(active, nil, "invalid_request")
		deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: -5, TimestampNanos: 2}, "invalid_request")
		deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, SeekPositionMillis: 100, TimestampNanos: 3}, "invalid_request")
		deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPlay, TimestampNanos: 0}, "invalid_request")
		noEvent(t, controls)

		// Background lifecycle transition must NOT stop media-controls observation!
		bg := command("lifecycle")
		bg.Lifecycle = Background
		if reply := send(bg); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		// Consecutive identical command kinds (e.g., double next) and seek are all delivered in background.
		e1 := mediacontrols.ControlEvent{Command: mediacontrols.ActionNext, TimestampNanos: 10}
		e2 := mediacontrols.ControlEvent{Command: mediacontrols.ActionNext, TimestampNanos: 20}
		e3 := mediacontrols.ControlEvent{Command: mediacontrols.ActionSeek, SeekPositionMillis: 42000, TimestampNanos: 30}
		deliver(active, &e1, "")
		deliver(active, &e2, "")
		deliver(active, &e3, "")
		needEvent(t, controls, e1)
		needEvent(t, controls, e2)
		needEvent(t, controls, e3)

		// Cancelling subscription deactivates watch and fences late events.
		waiting = wait(active)
		cancel()
		closedEvents(t, controls)
		inactive := watch(needInterestReply(t, waiting, "cancel"), false)
		deliver(active, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPause, TimestampNanos: 40}, "stale")
		deliver(inactive, &mediacontrols.ControlEvent{Command: mediacontrols.ActionPause, TimestampNanos: 50}, "stale")

		// events-close expires a waiting interest request.
		waiting = wait(inactive)
		if reply := send(command("events-close")); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		closedReply := needInterestReply(t, waiting, "events-close")
		if closedReply.Error == nil || closedReply.Error.Code != "expired" {
			t.Fatalf("events-close reply = %+v, want expired", closedReply)
		}
	})
}

func TestMediaControlsPublicationSettlesPauseAndStopWhileHidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := new(AppEvents)
		defer events.Close()
		published := make(chan *MediaControlsPublication, 2)
		playing := mediacontrols.Request{
			Operation: mediacontrols.Publish, Title: "Podcast", State: mediacontrols.StatePlaying,
			PlaybackRate: 1, BackgroundAudio: true,
			AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop},
		}
		app, err := New("/", Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Player", Text: "Podcast", Actions: []Action{{ID: "play", Label: "Play"}}}, nil
			},
			Actions: map[string]Handle{
				"play": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "media", MediaControls: &playing}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"media": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
					published <- outcome.MediaControls
					return Result{}, nil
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
		hello := func() Reply {
			return mediaControlsEventHello(t, runtime, "android", true, "publish", "clear", mediacontrols.ObserveControls)
		}
		owner, other := hello(), hello()
		if !owner.MediaControlsUpdates {
			t.Fatal("Android did not negotiate media controls updates")
		}
		send := func(command Command) Reply { return serviceCommand(t, t.Context(), runtime, command) }
		open := send(Command{Kind: "open", Connection: owner.Connection, Route: "/"})
		begin := Command{Kind: "action", Action: "play", RequestID: "play", Connection: owner.Connection,
			Instance: open.Instance, Revision: 1}
		if reply := send(begin); reply.Error != nil || reply.ServiceID != "" {
			t.Fatalf("screen action = %+v", reply)
		}
		begin.Kind = "complete"
		admitted := send(begin)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("publish admission = %+v", admitted)
		}
		settle := Command{Kind: "service-result", RequestID: "publish-result", Connection: owner.Connection,
			Instance: open.Instance, Revision: 2, ServiceID: admitted.ServiceID,
			ServiceResult: &ServiceResult{Status: EffectCompleted, MediaControlsID: "android-media-session"}}
		if reply := send(settle); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		publication := <-published
		if publication == nil {
			t.Fatal("completed background publish did not return a publication")
		}

		controls, cancel := events.SubscribeMediaControls()
		defer cancel()
		watch := Command{Kind: "media-controls-interest", Connection: owner.Connection}
		reply := send(watch)
		if reply.Error != nil || reply.MediaControlsWatch == nil || !reply.MediaControlsWatch.Active {
			t.Fatalf("initial media controls watch = %+v", reply)
		}
		watch.EventGeneration = reply.MediaControlsWatch.Generation
		if reply := send(Command{Kind: "lifecycle", Connection: owner.Connection, Lifecycle: Background}); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		paused := playing
		paused.State, paused.PositionMillis, paused.PlaybackRate = mediacontrols.StatePaused, 4200, 0
		for i, tc := range []struct {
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
			event := mediacontrols.ControlEvent{Command: tc.remote, TimestampNanos: int64(i + 1)}
			if reply := send(Command{Kind: "media-controls-event", Connection: owner.Connection,
				EventGeneration: watch.EventGeneration, MediaControl: &event}); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			needEvent(t, controls, event)
			settled := make(chan ServiceResult, 1)
			go func() {
				outcome, err := publication.Update(t.Context(), tc.request)
				if err != nil {
					t.Error(err)
				}
				settled <- outcome
			}()
			reply := <-waiting
			task := reply.MediaControlsUpdate
			if reply.Error != nil || task == nil || task.Publication != "android-media-session" ||
				task.Request.Operation != tc.request.Operation || task.Request.State != tc.request.State ||
				task.Request.PositionMillis != tc.request.PositionMillis || reply.ServiceID != "" || reply.Editor != nil {
				t.Fatalf("hidden media update = %+v, task = %+v", reply, task)
			}
			noEvent(t, settled)
			if reply := send(Command{Kind: "media-controls-interest", Connection: other.Connection}); reply.MediaControlsUpdate != nil {
				t.Fatalf("another activity received the media update: %+v", reply)
			}
			result := Command{Kind: "media-controls-result", Connection: other.Connection, MediaUpdateID: task.ID,
				ServiceResult: &ServiceResult{Status: EffectCompleted}}
			if reply := send(result); reply.Error == nil || reply.Error.Code != "stale" {
				t.Fatalf("other activity settled the media update: %+v", reply)
			}
			result.Connection = owner.Connection
			if reply := send(result); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if outcome := <-settled; outcome.Status != EffectCompleted {
				t.Fatalf("hidden media update outcome = %+v", outcome)
			}
			if reply := send(result); reply.Error == nil || reply.Error.Code != "stale" {
				t.Fatalf("settlement accepted twice: %+v", reply)
			}
		}
		if outcome, err := publication.Update(t.Context(), playing); err != nil || outcome.Status != EffectCancelled {
			t.Fatalf("clear left a publication that can restart playback: %+v, %v", outcome, err)
		}
	})
}
