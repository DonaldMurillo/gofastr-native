package nativeui_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestVideoScreenValidationAndIsolation(t *testing.T) {
	ctx := context.Background()
	for name, invalid := range map[string]video.Player{
		"empty source":        {},
		"both sources":        {LocalPath: "a.mp4", StreamURL: "https://example.com/a.mp4"},
		"traversal local":     {LocalPath: "../a.mp4"},
		"absolute local":      {LocalPath: "/data/a.mp4"},
		"bad extension":       {LocalPath: "a.avi"},
		"http stream":         {StreamURL: "http://example.com/a.mp4"},
		"file stream":         {StreamURL: "file:///a.mp4"},
		"content stream":      {StreamURL: "content://media/1"},
		"userinfo stream":     {StreamURL: "https://user:pass@example.com/a.mp4"},
		"negative initial":    {LocalPath: "a.mp4", InitialPositionMillis: -1},
		"title control chars": {LocalPath: "a.mp4", Title: "Clip\x00Name"},
		"poster blank":        {LocalPath: "a.mp4", PosterLabel: "   "},
	} {
		t.Run(name, func(t *testing.T) {
			player := invalid
			app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Watch", Video: &player}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Render(ctx, "/", nil); err == nil {
				t.Fatalf("accepted invalid video screen: %+v", player)
			}
		})
	}

	authored := video.Player{
		LocalPath:             "clips/intro.mp4",
		Title:                 "Intro clip",
		InitialPositionMillis: 1200,
		Muted:                 true,
		PosterLabel:           "Opening frame",
	}
	requirements := []nativeui.Requirement{{Capability: nativeui.CapabilityVideo, AllowFallback: true}}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Watch", Video: &authored, Requires: requirements}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	screen, err := app.Render(ctx, "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if screen.Video == nil || *screen.Video != authored {
		t.Fatalf("rendered video = %+v, want %+v", screen.Video, authored)
	}
	if len(screen.Requires) != 1 || screen.Requires[0].Capability != nativeui.CapabilityVideo || screen.Requires[0].AllowFallback {
		t.Fatalf("requirements = %+v", screen.Requires)
	}
	authored.Title = "Mutated"
	if screen.Video.Title != "Intro clip" || !requirements[0].AllowFallback {
		t.Fatal("Render shared player pointer or mutated author requirements")
	}

	outline := nativeui.Outline(app, screen)
	data, err := json.Marshal(outline)
	if err != nil {
		t.Fatal(err)
	}
	if outline.Content != "video" || !outline.Video {
		t.Fatalf("outline = %+v", outline)
	}
	for _, secret := range []string{"clips/intro.mp4", "Intro clip", "Opening frame"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("outline leaked %q: %s", secret, data)
		}
	}
}

func TestVideoCapabilityAndOperationGating(t *testing.T) {
	ctx := context.Background()
	var current video.Player
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Video", Video: &current}, nil
		}},
		nativeui.Route{Path: "/gated", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			if contract.OperationSupport(nativeui.CapabilityVideo, video.PlayStream) == nativeui.SupportAvailable {
				return nativeui.Screen{Title: "Stream", Video: &video.Player{StreamURL: "https://media.example.com/live.mp4"}}, nil
			}
			return nativeui.Screen{Title: "Stream", Text: "Video streaming is unavailable on this renderer."}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}

	var events []nativeui.TraceEvent
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{
		Observer: func(e nativeui.TraceEvent) { events = append(events, e) },
	})
	if err != nil {
		t.Fatal(err)
	}

	connect := func(support nativeui.Support, ops []string) string {
		t.Helper()
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		}
		if support != "" {
			caps[nativeui.CapabilityVideo] = support
		}
		var operations map[nativeui.Capability][]string
		if len(ops) > 0 {
			operations = map[nativeui.Capability][]string{nativeui.CapabilityVideo: ops}
		}
		reply := rt.Handle(ctx, nativeui.Command{
			Version: nativeui.ProtocolVersion,
			Kind:    "hello",
			Hello:   &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: caps, Operations: operations},
		})
		if reply.Error != nil {
			t.Fatalf("hello failed: %+v", reply.Error)
		}
		return reply.Connection
	}

	localClip := video.Player{LocalPath: "clips/intro.mp4", Title: "Intro"}
	localSeek := video.Player{LocalPath: "clips/intro.mp4", InitialPositionMillis: 5000}
	streamClip := video.Player{StreamURL: "https://media.example.com/clip.mp4", Title: "Remote"}

	cases := []struct {
		name    string
		support nativeui.Support
		ops     []string
		player  video.Player
		admit   bool
	}{
		{"absent capability", "", nil, localClip, false},
		{"unavailable capability", nativeui.SupportUnavailable, nil, localClip, false},
		{"fallback capability", nativeui.SupportFallback, []string{video.PlayLocal}, localClip, false},
		{"available without operations", nativeui.SupportAvailable, nil, localClip, false},
		{"local only admits local", nativeui.SupportAvailable, []string{video.PlayLocal}, localClip, true},
		{"local only refuses stream", nativeui.SupportAvailable, []string{video.PlayLocal}, streamClip, false},
		{"local only refuses initial seek", nativeui.SupportAvailable, []string{video.PlayLocal}, localSeek, false},
		{"stream only admits stream", nativeui.SupportAvailable, []string{video.PlayStream}, streamClip, true},
		{"stream only refuses local", nativeui.SupportAvailable, []string{video.PlayStream}, localClip, false},
		{"full operations admit local", nativeui.SupportAvailable, []string{video.PlayLocal, video.PlayStream, video.Seek}, localClip, true},
		{"full operations admit stream", nativeui.SupportAvailable, []string{video.PlayLocal, video.PlayStream, video.Seek}, streamClip, true},
		{"full operations admit initial seek", nativeui.SupportAvailable, []string{video.PlayLocal, video.PlayStream, video.Seek}, localSeek, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			current = tc.player
			events = nil
			conn := connect(tc.support, tc.ops)
			opened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: conn, Route: "/"})
			if tc.admit {
				if opened.Error != nil || opened.Screen == nil || opened.Screen.Video == nil || *opened.Screen.Video != tc.player {
					t.Fatalf("expected admitted video screen, got %+v", opened)
				}
			} else {
				if opened.Error == nil || opened.Error.Code != "unsupported" || opened.Instance != "" {
					t.Fatalf("expected unsupported refusal, got %+v", opened)
				}
				last := events[len(events)-1]
				if last.Outcome != "unsupported" || last.Capability != nativeui.CapabilityVideo {
					t.Fatalf("trace event = %+v, want unsupported for video/v1", last)
				}
			}
		})
	}

	// Screen author can gate via RendererContract.OperationSupport.
	localOnly := connect(nativeui.SupportAvailable, []string{video.PlayLocal})
	fallbackScreen := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: localOnly, Route: "/gated"})
	if fallbackScreen.Error != nil || fallbackScreen.Screen == nil || fallbackScreen.Screen.Video != nil || fallbackScreen.Screen.Text == "" {
		t.Fatalf("expected text fallback when play-stream is unavailable, got %+v", fallbackScreen)
	}

	fullConn := connect(nativeui.SupportAvailable, []string{video.PlayLocal, video.PlayStream, video.Seek})
	streamScreen := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: fullConn, Route: "/gated"})
	if streamScreen.Error != nil || streamScreen.Screen == nil || streamScreen.Screen.Video == nil || streamScreen.Screen.Video.StreamURL != "https://media.example.com/live.mp4" {
		t.Fatalf("expected stream video when play-stream is available, got %+v", streamScreen)
	}

	// render-media refreshes Video and still enforces operation gating.
	current = localClip
	localOpened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: localOnly, Route: "/"})
	if localOpened.Error != nil {
		t.Fatal(localOpened.Error)
	}
	current = video.Player{LocalPath: "clips/second.mp4", Title: "Second"}
	refreshed := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: localOnly, Instance: localOpened.Instance})
	if refreshed.Error != nil || refreshed.Screen == nil || refreshed.Screen.Video == nil || refreshed.Screen.Video.LocalPath != "clips/second.mp4" {
		t.Fatalf("render-media refresh = %+v", refreshed)
	}
	current = streamClip
	refusedRefresh := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: localOnly, Instance: localOpened.Instance})
	if refusedRefresh.Error == nil || refusedRefresh.Error.Code != "unsupported" {
		t.Fatalf("expected render-media refusal for unsupported stream op, got %+v", refusedRefresh)
	}

	if !slices.Contains(nativeui.BuiltinCapabilities(), nativeui.CapabilityVideo) {
		t.Fatal("CapabilityVideo missing from BuiltinCapabilities")
	}
}
