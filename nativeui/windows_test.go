package nativeui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/links"
)

func TestWindowActionContract(t *testing.T) {
	for _, target := range []string{"/draft", "https://example.com/draft", "/draft?value=x", "/missing"} {
		t.Run(target, func(t *testing.T) {
			app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Source", Text: "Source",
					Actions: []Action{{ID: "open", Label: "Open draft in new window", WindowRoute: target}},
					AppMenu: []MenuGroup{{Label: "Window", Entries: []MenuEntry{{ActionID: "open", Label: "Open draft in new window"}}}}}, nil
			}}, Route{Path: "/draft", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Draft", Text: "Draft"}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			screen, err := app.Render(ctx, "/", nil)
			if target != "/draft" {
				if err == nil {
					t.Fatal("accepted an invalid window route")
				}
				return
			}
			if err != nil || len(screen.Actions) != 0 || len(screen.AppMenu) != 0 {
				t.Fatalf("single window screen actions %v, menu %v, error %v", screen.Actions, screen.AppMenu, err)
			}
			runtime, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			connection := windowConnection(t, runtime)
			opened := runtime.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: connection, Route: "/"})
			if opened.Error != nil || len(opened.Screen.Actions) != 1 || len(opened.Screen.AppMenu) != 1 {
				t.Fatalf("window action not exposed: %+v", opened)
			}
			reply := runtime.Handle(ctx, Command{Version: ProtocolVersion, Kind: "action", Connection: connection, Instance: opened.Instance, Action: "open", RequestID: "one"})
			if reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("the renderer-only action reached Go dispatch: %+v", reply)
			}
		})
	}
}

func TestWindowActionRejectsGoHandlerCommitAndFileDrop(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler Handle
		commit  bool
		drop    string
	}{
		{name: "handler", handler: func(context.Context, Request) (Result, error) { return Result{}, nil }},
		{name: "commit", commit: true},
		{name: "file drop", drop: "open"},
	} {
		t.Run(test.name, func(t *testing.T) {
			screen := Screen{Title: "Source", Text: "Source", FileDropAction: test.drop,
				Actions: []Action{{ID: "open", Label: "Open draft in new window", WindowRoute: "/draft", Commit: test.commit}}}
			if err := validateScreen(screen, map[string]Handle{"open": test.handler}); err == nil {
				t.Fatalf("accepted a window action with %s", test.name)
			}
		})
	}
}

func TestWindowConnectionsKeepDraftOwnershipAndReleaseSessions(t *testing.T) {
	app, err := New("/draft", Route{Path: "/draft", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Draft", Form: &Form{Fields: []Field{{Key: "text", Label: "Draft", Kind: "text"}}, Draft: &Draft{Key: "shared"}}}, nil
	}}, Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Other", Text: "Other"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var closed []string
	now := time.Now()
	runtime, err := NewRuntime(app, RuntimeOptions{Drafts: drafts, MaxSessions: 2, IdleTimeout: time.Second,
		Now: func() time.Time { return now }, OnClose: func(route string) { closed = append(closed, route) }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	handle := func(command Command) Reply {
		command.Version = ProtocolVersion
		return runtime.Handle(ctx, command)
	}
	primary := windowConnection(t, runtime)
	edit := handle(Command{Connection: primary, Kind: "open", Route: "/draft"})
	if edit.Error != nil {
		t.Fatal(edit.Error)
	}
	for range 3 {
		now = now.Add(2 * time.Second)
		secondary := windowConnection(t, runtime)
		if overlap := handle(Command{Connection: secondary, Kind: "open", Route: "/draft"}); overlap.Error == nil || overlap.Error.Code != "conflict" {
			t.Fatalf("draft acquired by the second window: %+v", overlap)
		}
		if other := handle(Command{Connection: secondary, Kind: "open", Route: "/other"}); other.Error != nil {
			t.Fatal(other.Error)
		}
		for range 2 {
			if reply := handle(Command{Connection: secondary, Kind: "disconnect"}); reply.Error != nil {
				t.Fatal(reply.Error)
			}
		}
		snapshot := runtime.Inspect()
		if len(snapshot.Connections) != 1 || len(snapshot.Sessions) != 1 || snapshot.Sessions[0].Route != "/draft" {
			t.Fatalf("disconnect left or removed another window's sessions: %+v", snapshot)
		}
	}
	keep := handle(Command{Connection: primary, Instance: edit.Instance, Kind: "leave", Choice: "keep", Revision: 1, Values: map[string]string{"text": "kept draft"}})
	if keep.Error != nil || keep.Editor == nil || !keep.Editor.DraftStored || !keep.Editor.CanLeave {
		t.Fatalf("primary could not keep its draft: %+v", keep)
	}
	if reply := handle(Command{Connection: primary, Kind: "disconnect"}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	reopened := handle(Command{Connection: windowConnection(t, runtime), Kind: "open", Route: "/draft"})
	if reopened.Error != nil || reopened.Instance == edit.Instance || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["text"] != "kept draft" {
		t.Fatalf("reopened draft: %+v", reopened)
	}
	if !slices.Equal(closed, []string{"/other", "/other", "/other", "/draft"}) {
		t.Fatalf("closed routes %v", closed)
	}
}

func TestWindowDisconnectWaitsForActiveAction(t *testing.T) {
	began, release := make(chan struct{}), make(chan struct{})
	runtime, _, _ := runtimeFixture(t, func(ctx context.Context, _ Request) (Result, error) {
		close(began)
		select {
		case <-release:
			return Result{}, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	})
	connection := windowConnection(t, runtime)
	send := func(command Command) Reply {
		command.Version, command.Connection = ProtocolVersion, connection
		return runtime.Handle(t.Context(), command)
	}
	opened := send(Command{Kind: "open", Route: "/new"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	completed := make(chan Reply, 1)
	go func() {
		completed <- send(Command{Kind: "action", Instance: opened.Instance, Action: "save", RequestID: "save", Revision: 1,
			Values: map[string]string{"title": "Saving"}})
	}()
	select {
	case <-began:
	case reply := <-completed:
		t.Fatalf("action returned before reaching its handler: %+v", reply)
	case <-time.After(5 * time.Second):
		t.Fatal("action did not reach its handler")
	}
	if reply := send(Command{Kind: "disconnect"}); reply.Error == nil || reply.Error.Code != "pending" {
		t.Fatalf("disconnect during active action: %+v", reply)
	}
	close(release)
	if reply := <-completed; reply.Error != nil {
		t.Fatal(reply.Error)
	}
	if reply := send(Command{Kind: "complete", Instance: opened.Instance, RequestID: "save", Revision: 1}); reply.Error != nil {
		t.Fatalf("refused disconnect retired the action's session: %+v", reply)
	}
	if reply := send(Command{Kind: "disconnect"}); reply.Error != nil {
		t.Fatalf("disconnect after action: %+v", reply)
	}
}

func TestMobileRendererReconnectTakesOverDraft(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			runtime, _, _ := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
			drafts, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			runtime.options.Drafts = drafts
			send := func(command Command) Reply {
				command.Version = ProtocolVersion
				return runtime.Handle(t.Context(), command)
			}
			first := serviceConnectionForRenderer(t, runtime, renderer)
			opened := send(Command{Connection: first, Kind: "open", Route: "/new"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			checkpoint := Command{Connection: first, Instance: opened.Instance, Kind: "checkpoint", Revision: 1, Values: map[string]string{"title": "Unsaved title"}}
			if reply := send(checkpoint); reply.Error != nil || reply.Editor == nil || !reply.Editor.DraftStored {
				t.Fatalf("store draft before reconnect: %+v", reply)
			}
			second := serviceConnectionForRenderer(t, runtime, renderer)
			reopened := send(Command{Connection: second, Kind: "open", Route: "/new"})
			if first == second || reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["title"] != "Unsaved title" {
				t.Fatalf("new %s connection did not recover the draft: %+v", renderer, reopened)
			}
			checkpoint.Revision, checkpoint.Values["title"] = 2, "New title"
			if reply := send(checkpoint); reply.Error == nil || reply.Error.Code != "superseded" {
				t.Fatalf("original connection still owns the draft: %+v", reply)
			}
			checkpoint.Connection, checkpoint.Instance = second, reopened.Instance
			if reply := send(checkpoint); reply.Error != nil || reply.Editor == nil || !reply.Editor.DraftStored {
				t.Fatalf("new connection could not store its draft: %+v", reply)
			}
		})
	}
}

func TestWindowDisconnectLeavesOtherServiceOwnerActive(t *testing.T) {
	calls := 0
	runtime, primary := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}},
		func(context.Context, Request, ServiceResult) (Result, error) {
			calls++
			return Result{}, nil
		}, nil, "win32")
	ctx := context.Background()
	send := func(command Command) Reply { return serviceCommand(t, ctx, runtime, command) }
	secondary := serviceConnectionForRenderer(t, runtime, "win32")
	opened := send(Command{Connection: secondary, Kind: "open", Route: "/device"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	firstService := admitService(t, runtime, primary)
	secondService := admitService(t, runtime, Command{Connection: secondary, Instance: opened.Instance})
	if firstService.ServiceID == secondService.ServiceID {
		t.Fatal("separate windows received the same service ID")
	}
	if reply := send(Command{Connection: secondary, Kind: "disconnect"}); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	primary.Kind, primary.RequestID = "service-result", "handoff"
	primary.ServiceResult = &ServiceResult{Status: EffectCompleted}
	primary.ServiceID = secondService.ServiceID
	if reply := send(primary); reply.Error == nil || calls != 0 {
		t.Fatalf("accepted the other window's service result: %+v", reply)
	}
	primary.ServiceID = firstService.ServiceID
	if reply := send(primary); reply.Error != nil || calls != 1 {
		t.Fatalf("primary lost its service after secondary disconnect: %+v", reply)
	}
}

func windowConnection(t *testing.T, runtime *Runtime) string {
	t.Helper()
	reply := runtime.Handle(context.Background(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{
		Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySecondaryWindows: SupportAvailable},
	}})
	if reply.Error != nil || reply.Connection == "" {
		t.Fatalf("hello: %+v", reply)
	}
	return reply.Connection
}
