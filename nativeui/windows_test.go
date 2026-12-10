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
