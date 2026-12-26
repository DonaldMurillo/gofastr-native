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
			app, err := New("/",
				Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Source", Text: "Source", Actions: []Action{{ID: "open", Label: "Open draft in new window", WindowRoute: target}}, AppMenu: []MenuGroup{{Label: "Window", Entries: []MenuEntry{{ActionID: "open", Label: "Open draft in new window"}}}}}, nil
				}},
				Route{Path: "/draft", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Draft", Text: "Draft"}, nil }},
			)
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
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			conn := windowConnection(t, rt)
			opened := rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "open", Connection: conn, Route: "/"})
			if opened.Error != nil || len(opened.Screen.Actions) != 1 || len(opened.Screen.AppMenu) != 1 {
				t.Fatalf("window action not exposed: %+v", opened)
			}
			assertAudioErrCode(t, rt.Handle(ctx, Command{Version: ProtocolVersion, Kind: "action", Connection: conn, Instance: opened.Instance, Action: "open", RequestID: "one"}), "invalid_request", "renderer-only action")
		})
	}
}

func TestWindowActionRejectsGoHandlerCommitAndFileDrop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		handler Handle
		commit  bool
		drop    string
	}{
		{"handler", func(context.Context, Request) (Result, error) { return Result{}, nil }, false, ""},
		{"commit", nil, true, ""},
		{"file drop", nil, false, "open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := Screen{Title: "Source", Text: "Source", FileDropAction: tc.drop, Actions: []Action{{ID: "open", Label: "Open draft in new window", WindowRoute: "/draft", Commit: tc.commit}}}
			if validateScreen(screen, map[string]Handle{"open": tc.handler}) == nil {
				t.Fatalf("accepted a window action with %s", tc.name)
			}
		})
	}
}

func TestWindowConnectionsKeepDraftOwnershipAndReleaseSessions(t *testing.T) {
	app, err := New("/draft",
		Route{Path: "/draft", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Draft", Form: &Form{Fields: []Field{{Key: "text", Label: "Draft", Kind: "text"}}, Draft: &Draft{Key: "shared"}}}, nil
		}},
		Route{Path: "/other", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Other", Text: "Other"}, nil }},
	)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var closed []string
	now := time.Now()
	rt, err := NewRuntime(app, RuntimeOptions{Drafts: drafts, MaxSessions: 2, IdleTimeout: time.Second, Now: func() time.Time { return now }, OnClose: func(route string) { closed = append(closed, route) }})
	if err != nil {
		t.Fatal(err)
	}
	handle := func(cmd Command) Reply { cmd.Version = ProtocolVersion; return rt.Handle(context.Background(), cmd) }
	primary := windowConnection(t, rt)
	edit := handle(Command{Connection: primary, Kind: "open", Route: "/draft"})
	if edit.Error != nil {
		t.Fatal(edit.Error)
	}
	for range 3 {
		now = now.Add(2 * time.Second)
		secondary := windowConnection(t, rt)
		assertAudioErrCode(t, handle(Command{Connection: secondary, Kind: "open", Route: "/draft"}), "conflict", "overlap draft")
		if other := handle(Command{Connection: secondary, Kind: "open", Route: "/other"}); other.Error != nil {
			t.Fatal(other.Error)
		}
		for range 2 {
			if r := handle(Command{Connection: secondary, Kind: "disconnect"}); r.Error != nil {
				t.Fatal(r.Error)
			}
		}
		if snap := rt.Inspect(); len(snap.Connections) != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].Route != "/draft" {
			t.Fatalf("disconnect left or removed another window's sessions: %+v", snap)
		}
	}
	if keep := handle(Command{Connection: primary, Instance: edit.Instance, Kind: "leave", Choice: "keep", Revision: 1, Values: map[string]string{"text": "kept draft"}}); keep.Error != nil || keep.Editor == nil || !keep.Editor.DraftStored || !keep.Editor.CanLeave {
		t.Fatalf("primary could not keep its draft: %+v", keep)
	}
	if r := handle(Command{Connection: primary, Kind: "disconnect"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if reopened := handle(Command{Connection: windowConnection(t, rt), Kind: "open", Route: "/draft"}); reopened.Error != nil || reopened.Instance == edit.Instance || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["text"] != "kept draft" {
		t.Fatalf("reopened draft: %+v", reopened)
	}
	if !slices.Equal(closed, []string{"/other", "/other", "/other", "/draft"}) {
		t.Fatalf("closed routes %v", closed)
	}
}

func TestWindowDisconnectWaitsForActiveAction(t *testing.T) {
	began, release := make(chan struct{}), make(chan struct{})
	rt, _, _ := runtimeFixture(t, func(ctx context.Context, _ Request) (Result, error) {
		close(began)
		select {
		case <-release:
			return Result{}, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	})
	conn := windowConnection(t, rt)
	send := func(cmd Command) Reply {
		cmd.Version, cmd.Connection = ProtocolVersion, conn
		return rt.Handle(t.Context(), cmd)
	}
	opened := send(Command{Kind: "open", Route: "/new"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	completed := make(chan Reply, 1)
	go func() {
		completed <- send(Command{Kind: "action", Instance: opened.Instance, Action: "save", RequestID: "save", Revision: 1, Values: map[string]string{"title": "Saving"}})
	}()
	select {
	case <-began:
	case r := <-completed:
		t.Fatalf("action returned before reaching its handler: %+v", r)
	case <-time.After(5 * time.Second):
		t.Fatal("action did not reach its handler")
	}
	assertAudioErrCode(t, send(Command{Kind: "disconnect"}), "pending", "disconnect during active action")
	close(release)
	if r := <-completed; r.Error != nil {
		t.Fatal(r.Error)
	}
	if r := send(Command{Kind: "complete", Instance: opened.Instance, RequestID: "save", Revision: 1}); r.Error != nil {
		t.Fatalf("refused disconnect retired the action's session: %+v", r)
	}
	if r := send(Command{Kind: "disconnect"}); r.Error != nil {
		t.Fatalf("disconnect after action: %+v", r)
	}
}

func TestMobileRendererReconnectTakesOverDraft(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		t.Run(renderer, func(t *testing.T) {
			rt, _, _ := runtimeFixture(t, func(context.Context, Request) (Result, error) { return Result{}, nil })
			drafts, err := behavior.NewFileDraftStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rt.options.Drafts = drafts
			send := func(cmd Command) Reply { cmd.Version = ProtocolVersion; return rt.Handle(t.Context(), cmd) }
			first := serviceConnectionForRenderer(t, rt, renderer)
			opened := send(Command{Connection: first, Kind: "open", Route: "/new"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			cp := Command{Connection: first, Instance: opened.Instance, Kind: "checkpoint", Revision: 1, Values: map[string]string{"title": "Unsaved title"}}
			if r := send(cp); r.Error != nil || r.Editor == nil || !r.Editor.DraftStored {
				t.Fatalf("store draft before reconnect: %+v", r)
			}
			second := serviceConnectionForRenderer(t, rt, renderer)
			reopened := send(Command{Connection: second, Kind: "open", Route: "/new"})
			if first == second || reopened.Error != nil || reopened.Editor == nil || !reopened.Editor.Restored || reopened.Editor.Values["title"] != "Unsaved title" {
				t.Fatalf("new %s connection did not recover the draft: %+v", renderer, reopened)
			}
			cp.Revision, cp.Values["title"] = 2, "New title"
			assertAudioErrCode(t, send(cp), "superseded", "original connection checkpoint")
			cp.Connection, cp.Instance = second, reopened.Instance
			if r := send(cp); r.Error != nil || r.Editor == nil || !r.Editor.DraftStored {
				t.Fatalf("new connection could not store its draft: %+v", r)
			}
		})
	}
}

func TestWindowDisconnectLeavesOtherServiceOwnerActive(t *testing.T) {
	calls := 0
	rt, primary := serviceFixtureForRenderer(t, &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}}, func(context.Context, Request, ServiceResult) (Result, error) { calls++; return Result{}, nil }, nil, "win32")
	send := func(cmd Command) Reply { return serviceCommand(t, context.Background(), rt, cmd) }
	secondary := serviceConnectionForRenderer(t, rt, "win32")
	opened := send(Command{Connection: secondary, Kind: "open", Route: "/device"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	firstSvc, secondSvc := admitService(t, rt, primary), admitService(t, rt, Command{Connection: secondary, Instance: opened.Instance})
	if firstSvc.ServiceID == secondSvc.ServiceID {
		t.Fatal("separate windows received the same service ID")
	}
	if r := send(Command{Connection: secondary, Kind: "disconnect"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	primary.Kind, primary.RequestID, primary.ServiceResult, primary.ServiceID = "service-result", "handoff", &ServiceResult{Status: EffectCompleted}, secondSvc.ServiceID
	if r := send(primary); r.Error == nil || calls != 0 {
		t.Fatalf("accepted the other window's service result: %+v", r)
	}
	primary.ServiceID = firstSvc.ServiceID
	if r := send(primary); r.Error != nil || calls != 1 {
		t.Fatalf("primary lost its service after secondary disconnect: %+v", r)
	}
}

func windowConnection(t *testing.T, rt *Runtime) string {
	t.Helper()
	r := rt.Handle(context.Background(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{
		Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "win32",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySecondaryWindows: SupportAvailable},
	}})
	if r.Error != nil || r.Connection == "" {
		t.Fatalf("hello: %+v", r)
	}
	return r.Connection
}
