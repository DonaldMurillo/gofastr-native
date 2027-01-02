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

func videoHello(support nativeui.Support, ops []string, extraCaps ...nativeui.Capability) nativeui.Hello {
	caps := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
	if support != "" {
		caps[nativeui.CapabilityVideo] = support
	}
	for _, c := range extraCaps {
		caps[c] = nativeui.SupportAvailable
	}
	var operations map[nativeui.Capability][]string
	if len(ops) > 0 {
		operations = map[nativeui.Capability][]string{nativeui.CapabilityVideo: ops}
	}
	return nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: caps, Operations: operations}
}

func connectVideo(t *testing.T, rt *nativeui.Runtime, support nativeui.Support, ops []string, extraCaps ...nativeui.Capability) nativeui.Reply {
	t.Helper()
	h := videoHello(support, ops, extraCaps...)
	reply := rt.Handle(context.Background(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &h})
	if reply.Error != nil {
		t.Fatalf("hello failed: %+v", reply.Error)
	}
	return reply
}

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

	authored := video.Player{LocalPath: "clips/intro.mp4", Title: "Intro clip", InitialPositionMillis: 1200, Muted: true, PosterLabel: "Opening frame"}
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
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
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
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Observer: func(e nativeui.TraceEvent) { events = append(events, e) }})
	if err != nil {
		t.Fatal(err)
	}

	localClip := video.Player{LocalPath: "clips/intro.mp4", Title: "Intro"}
	localSeek := video.Player{LocalPath: "clips/intro.mp4", InitialPositionMillis: 5000}
	streamClip := video.Player{StreamURL: "https://media.example.com/clip.mp4", Title: "Remote"}
	fullOps := []string{video.PlayLocal, video.PlayStream, video.Seek}

	for _, tc := range []struct {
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
		{"full operations admit local", nativeui.SupportAvailable, fullOps, localClip, true},
		{"full operations admit stream", nativeui.SupportAvailable, fullOps, streamClip, true},
		{"full operations admit initial seek", nativeui.SupportAvailable, fullOps, localSeek, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, events = tc.player, nil
			conn := connectVideo(t, rt, tc.support, tc.ops).Connection
			opened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: conn, Route: "/"})
			if tc.admit {
				if opened.Error != nil || opened.Screen == nil || opened.Screen.Video == nil || *opened.Screen.Video != tc.player {
					t.Fatalf("expected admitted video screen, got %+v", opened)
				}
			} else {
				if opened.Error == nil || opened.Error.Code != "unsupported" || opened.Instance != "" {
					t.Fatalf("expected unsupported refusal, got %+v", opened)
				}
				if last := events[len(events)-1]; last.Outcome != "unsupported" || last.Capability != nativeui.CapabilityVideo {
					t.Fatalf("trace event = %+v, want unsupported for video/v1", last)
				}
			}
		})
	}

	localOnly := connectVideo(t, rt, nativeui.SupportAvailable, []string{video.PlayLocal}).Connection
	if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: localOnly, Route: "/gated"}); r.Error != nil || r.Screen == nil || r.Screen.Video != nil || r.Screen.Text == "" {
		t.Fatalf("expected text fallback when play-stream is unavailable, got %+v", r)
	}
	fullConn := connectVideo(t, rt, nativeui.SupportAvailable, fullOps).Connection
	if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: fullConn, Route: "/gated"}); r.Error != nil || r.Screen == nil || r.Screen.Video == nil || r.Screen.Video.StreamURL != "https://media.example.com/live.mp4" {
		t.Fatalf("expected stream video when play-stream is available, got %+v", r)
	}

	current = localClip
	localOpened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: localOnly, Route: "/"})
	if localOpened.Error != nil {
		t.Fatal(localOpened.Error)
	}
	current = video.Player{LocalPath: "clips/second.mp4", Title: "Second"}
	if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: localOnly, Instance: localOpened.Instance}); r.Error != nil || r.Screen == nil || r.Screen.Video == nil || r.Screen.Video.LocalPath != "clips/second.mp4" {
		t.Fatalf("render-media refresh = %+v", r)
	}
	current = streamClip
	if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: localOnly, Instance: localOpened.Instance}); r.Error == nil || r.Error.Code != "unsupported" {
		t.Fatalf("expected render-media refusal for unsupported stream op, got %+v", r)
	}
	if !slices.Contains(nativeui.BuiltinCapabilities(), nativeui.CapabilityVideo) {
		t.Fatal("CapabilityVideo missing from BuiltinCapabilities")
	}
}

func TestVideoPictureInPictureNegotiationAndGracefulDegradation(t *testing.T) {
	ctx := context.Background()
	pipClip := video.Player{LocalPath: "clips/intro.mp4", Title: "PiP Intro", AllowPictureInPicture: true}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Watch", Video: &pipClip}, nil
		}},
		nativeui.Route{Path: "/pip-gated", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			allowPiP := contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) == nativeui.SupportAvailable
			return nativeui.Screen{Title: "Watch", Text: map[bool]string{true: "PiP ready", false: "Inline only"}[allowPiP], Video: &video.Player{LocalPath: "clips/intro.mp4", AllowPictureInPicture: allowPiP}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if rendered, err := app.Render(ctx, "/", nil); err != nil || rendered.Video == nil || !rendered.Video.AllowPictureInPicture {
		t.Fatalf("direct Render lost AllowPictureInPicture: %v %+v", err, rendered.Video)
	}

	baseOps := []string{video.PlayLocal, video.PlayStream, video.Seek}
	pipOps := append(slices.Clone(baseOps), video.PictureInPicture)
	if c, err := nativeui.Negotiate(videoHello(nativeui.SupportAvailable, pipOps)); err != nil || c.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) != nativeui.SupportAvailable {
		t.Fatalf("Negotiate with PiP = %+v, %v", c, err)
	}
	if _, err := nativeui.Negotiate(videoHello(nativeui.SupportAvailable, []string{video.PlayLocal, "airplay"})); err == nil {
		t.Fatal("Negotiate accepted unknown video/v1 operation")
	}

	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ops         []string
		wantSupport nativeui.Support
		wantPiP     bool
		wantText    string
	}{
		{baseOps, nativeui.SupportUnavailable, false, "Inline only"},
		{pipOps, nativeui.SupportAvailable, true, "PiP ready"},
	} {
		h := connectVideo(t, rt, nativeui.SupportAvailable, tc.ops)
		if h.Contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) != tc.wantSupport {
			t.Fatalf("PiP support = %q, want %q", h.Contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture), tc.wantSupport)
		}
		opened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: h.Connection, Route: "/"})
		if opened.Error != nil || opened.Screen == nil || opened.Screen.Video == nil || opened.Screen.Video.AllowPictureInPicture != tc.wantPiP {
			t.Fatalf("open PiP = %+v, want %t", opened, tc.wantPiP)
		}
		if !tc.wantPiP {
			if wire, err := json.Marshal(opened.Screen.Video); err != nil || strings.Contains(string(wire), "allowPictureInPicture") {
				t.Fatalf("downgraded inline wire JSON: %s (%v)", wire, err)
			}
		}
		if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: h.Connection, Instance: opened.Instance}); r.Error != nil || r.Screen == nil || r.Screen.Video == nil || r.Screen.Video.AllowPictureInPicture != tc.wantPiP {
			t.Fatalf("render-media PiP = %+v, want %t", r, tc.wantPiP)
		}
		if g := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: h.Connection, Route: "/pip-gated"}); g.Error != nil || g.Screen == nil || g.Screen.Text != tc.wantText || g.Screen.Video.AllowPictureInPicture != tc.wantPiP {
			t.Fatalf("pip-gated = %+v, want %q/%t", g, tc.wantText, tc.wantPiP)
		}
	}
}

func TestVideoPictureInPictureDegradesOnActionAndContinuationReplies(t *testing.T) {
	ctx := context.Background()
	pushWatch := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/watch"}}, nil
	}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Home", Text: "Choose a clip", Actions: []nativeui.Action{{ID: "open-video", Label: "Watch"}, {ID: "confirm-video", Label: "Confirm Watch"}}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"open-video": pushWatch,
				"confirm-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: "dialog", Title: "Open video?", Choices: []nativeui.PresentationChoice{{ID: "go", Label: "Open"}}}}, nil
				},
			},
			Presentations: map[string]nativeui.Respond{
				"confirm": func(ctx context.Context, req nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
					return pushWatch(ctx, req)
				},
			},
		},
		nativeui.Route{Path: "/watch", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Watch", Video: &video.Player{LocalPath: "clips/intro.mp4", Title: "PiP Clip", AllowPictureInPicture: true}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	checkPasses := func(t *testing.T, label string, cmd nativeui.Command, wantPiP bool, checkWire bool) {
		t.Helper()
		for _, pass := range []string{"initial", "replay"} {
			reply := rt.Handle(ctx, cmd)
			if reply.Error != nil || reply.Response == nil || reply.Response.Screen == nil || reply.Response.Screen.Video == nil {
				t.Fatalf("%s %s reply missing video screen: %+v", label, pass, reply)
			}
			if reply.Response.Screen.Video.AllowPictureInPicture != wantPiP {
				t.Fatalf("%s %s AllowPictureInPicture = %t, want %t", label, pass, reply.Response.Screen.Video.AllowPictureInPicture, wantPiP)
			}
			if checkWire && !wantPiP {
				if wire, err := json.Marshal(reply.Response.Screen.Video); err != nil || strings.Contains(string(wire), "allowPictureInPicture") {
					t.Fatalf("%s %s wire JSON leaked allowPictureInPicture: %s (%v)", label, pass, wire, err)
				}
			}
		}
	}

	for _, tc := range []struct {
		name    string
		ops     []string
		wantPiP bool
	}{
		{"without picture-in-picture", []string{video.PlayLocal, video.PlayStream, video.Seek}, false},
		{"with picture-in-picture", []string{video.PlayLocal, video.PlayStream, video.Seek, video.PictureInPicture}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := connectVideo(t, rt, nativeui.SupportAvailable, tc.ops, nativeui.CapabilityPresentation).Connection
			opened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: conn, Route: "/"})
			if opened.Error != nil {
				t.Fatalf("open failed: %+v", opened.Error)
			}
			checkPasses(t, "action", nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "req-open-video", Action: "open-video"}, tc.wantPiP, true)
			if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", Connection: conn, Instance: opened.Instance, RequestID: "req-open-video"}); r.Error != nil {
				t.Fatalf("complete open-video failed: %+v", r.Error)
			}
			if r := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "req-confirm-video", Action: "confirm-video"}); r.Error != nil {
				t.Fatalf("confirm-video action failed: %+v", r.Error)
			}
			confirmDone := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", Connection: conn, Instance: opened.Instance, RequestID: "req-confirm-video"})
			if confirmDone.Error != nil || confirmDone.PresentationID == "" {
				t.Fatalf("confirm-video complete failed: %+v", confirmDone)
			}
			checkPasses(t, "respond", nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "respond", Connection: conn, Instance: opened.Instance, RequestID: "req-respond-video", PresentationID: confirmDone.PresentationID, Choice: "go"}, tc.wantPiP, false)
		})
	}
}

func TestVideoUIKitNegotiationAndCapabilityMatrix(t *testing.T) {
	spec, ok := nativeui.CapabilityInfo(nativeui.CapabilityVideo)
	if !ok || spec.Verification != nativeui.VerifyRealDevice || !slices.Contains(spec.Renderers, "uikit") || !slices.Contains(spec.Renderers, "android") || slices.Contains(spec.Renderers, "webview") {
		t.Fatalf("CapabilityVideo spec mismatch: %+v ok=%v", spec, ok)
	}
	ctx := context.Background()
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Local", Video: &video.Player{LocalPath: "clips/intro.mp4", Title: "Intro", InitialPositionMillis: 1500, AllowPictureInPicture: true}}, nil
		}},
		nativeui.Route{Path: "/stream", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Stream", Video: &video.Player{StreamURL: "https://media.example.com/clip.mp4", Muted: true, Loop: true}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	uikitHello := nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityVideo:      nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityVideo: {video.PlayLocal, video.PlayStream, video.Seek},
		},
	}
	h := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &uikitHello})
	if h.Error != nil || h.Contract == nil {
		t.Fatalf("uikit hello failed: %+v", h)
	}
	localReply := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: h.Connection, Route: "/"})
	if localReply.Error != nil || localReply.Screen == nil || localReply.Screen.Video == nil || localReply.Screen.Video.AllowPictureInPicture {
		t.Fatalf("uikit local video open mismatch: %+v", localReply)
	}
	streamReply := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: h.Connection, Route: "/stream"})
	if streamReply.Error != nil || streamReply.Screen == nil || streamReply.Screen.Video == nil || streamReply.Screen.Video.StreamURL != "https://media.example.com/clip.mp4" {
		t.Fatalf("uikit stream video open mismatch: %+v", streamReply)
	}
	legacyHello := nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		},
	}
	lh := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &legacyHello})
	if lh.Error != nil {
		t.Fatalf("legacy uikit hello failed: %+v", lh.Error)
	}
	if refused := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: lh.Connection, Route: "/"}); refused.Error == nil || refused.Error.Code != "unsupported" {
		t.Fatalf("expected unsupported for uikit without video/v1, got %+v", refused)
	}
}
