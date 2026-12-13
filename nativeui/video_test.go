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

func TestVideoPictureInPictureNegotiationAndGracefulDegradation(t *testing.T) {
	ctx := context.Background()
	pipClip := video.Player{
		LocalPath:             "clips/intro.mp4",
		Title:                 "PiP Intro",
		AllowPictureInPicture: true,
	}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Watch", Video: &pipClip}, nil
		}},
		nativeui.Route{Path: "/pip-gated", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			allowPiP := contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) == nativeui.SupportAvailable
			return nativeui.Screen{
				Title: "Watch",
				Text:  map[bool]string{true: "PiP ready", false: "Inline only"}[allowPiP],
				Video: &video.Player{LocalPath: "clips/intro.mp4", AllowPictureInPicture: allowPiP},
			}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}

	// Direct Render preserves AllowPictureInPicture without mutating authored state.
	rendered, err := app.Render(ctx, "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rendered.Video == nil || !rendered.Video.AllowPictureInPicture {
		t.Fatalf("direct Render lost AllowPictureInPicture: %+v", rendered.Video)
	}

	// Protocol negotiation accepts picture-in-picture and rejects unknown video operations.
	validContract, err := nativeui.Negotiate(nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityVideo:      nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityVideo: {video.PlayLocal, video.PlayStream, video.Seek, video.PictureInPicture},
		},
	})
	if err != nil {
		t.Fatalf("Negotiate with picture-in-picture failed: %v", err)
	}
	if validContract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) != nativeui.SupportAvailable {
		t.Fatal("expected picture-in-picture operation to be available")
	}

	if _, err := nativeui.Negotiate(nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityVideo:      nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityVideo: {video.PlayLocal, "airplay"},
		},
	}); err == nil {
		t.Fatal("Negotiate accepted unknown video/v1 operation")
	}

	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(ops []string) nativeui.Reply {
		t.Helper()
		reply := rt.Handle(ctx, nativeui.Command{
			Version: nativeui.ProtocolVersion,
			Kind:    "hello",
			Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation: nativeui.SupportAvailable,
					nativeui.CapabilityEditor:     nativeui.SupportAvailable,
					nativeui.CapabilityVideo:      nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{nativeui.CapabilityVideo: ops},
			},
		})
		if reply.Error != nil {
			t.Fatalf("hello failed: %+v", reply.Error)
		}
		return reply
	}

	// Renderer WITHOUT picture-in-picture admits AllowPictureInPicture: true cleanly and omits it on the wire.
	inlineHello := connect([]string{video.PlayLocal, video.PlayStream, video.Seek})
	if inlineHello.Contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) != nativeui.SupportUnavailable {
		t.Fatal("renderer without picture-in-picture should report unavailable")
	}
	inlineOpen := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: inlineHello.Connection, Route: "/"})
	if inlineOpen.Error != nil || inlineOpen.Screen == nil || inlineOpen.Screen.Video == nil {
		t.Fatalf("renderer without PiP must still admit inline video, got %+v", inlineOpen)
	}
	if inlineOpen.Screen.Video.AllowPictureInPicture {
		t.Fatalf("renderer without PiP should downgrade AllowPictureInPicture to false: %+v", inlineOpen.Screen.Video)
	}
	wireInline, err := json.Marshal(inlineOpen.Screen.Video)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wireInline), "allowPictureInPicture") {
		t.Fatalf("downgraded inline video should omit allowPictureInPicture from wire JSON: %s", wireInline)
	}
	inlineRefresh := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: inlineHello.Connection, Instance: inlineOpen.Instance})
	if inlineRefresh.Error != nil || inlineRefresh.Screen == nil || inlineRefresh.Screen.Video == nil || inlineRefresh.Screen.Video.AllowPictureInPicture {
		t.Fatalf("render-media without PiP should preserve inline playback and downgrade PiP: %+v", inlineRefresh)
	}
	inlineGated := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: inlineHello.Connection, Route: "/pip-gated"})
	if inlineGated.Error != nil || inlineGated.Screen == nil || inlineGated.Screen.Text != "Inline only" || inlineGated.Screen.Video.AllowPictureInPicture {
		t.Fatalf("pip-gated inline screen = %+v", inlineGated)
	}

	// Renderer WITH picture-in-picture preserves AllowPictureInPicture: true across open and render-media.
	pipHello := connect([]string{video.PlayLocal, video.PlayStream, video.Seek, video.PictureInPicture})
	if pipHello.Contract.OperationSupport(nativeui.CapabilityVideo, video.PictureInPicture) != nativeui.SupportAvailable {
		t.Fatal("renderer with picture-in-picture should report available")
	}
	pipOpen := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: pipHello.Connection, Route: "/"})
	if pipOpen.Error != nil || pipOpen.Screen == nil || pipOpen.Screen.Video == nil || !pipOpen.Screen.Video.AllowPictureInPicture {
		t.Fatalf("renderer with PiP lost AllowPictureInPicture on open: %+v", pipOpen)
	}
	pipRefresh := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "render-media", Connection: pipHello.Connection, Instance: pipOpen.Instance})
	if pipRefresh.Error != nil || pipRefresh.Screen == nil || pipRefresh.Screen.Video == nil || !pipRefresh.Screen.Video.AllowPictureInPicture {
		t.Fatalf("renderer with PiP lost AllowPictureInPicture on render-media: %+v", pipRefresh)
	}
	pipGated := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: pipHello.Connection, Route: "/pip-gated"})
	if pipGated.Error != nil || pipGated.Screen == nil || pipGated.Screen.Text != "PiP ready" || !pipGated.Screen.Video.AllowPictureInPicture {
		t.Fatalf("pip-gated PiP screen = %+v", pipGated)
	}
}

func TestVideoPictureInPictureDegradesOnActionAndContinuationReplies(t *testing.T) {
	ctx := context.Background()
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Home",
					Text:  "Choose a clip",
					Actions: []nativeui.Action{
						{ID: "open-video", Label: "Watch"},
						{ID: "confirm-video", Label: "Confirm Watch"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"open-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/watch"}}, nil
				},
				"confirm-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{
						Presentation: &nativeui.Presentation{
							ID:    "confirm",
							Kind:  "dialog",
							Title: "Open video?",
							Choices: []nativeui.PresentationChoice{
								{ID: "go", Label: "Open"},
							},
						},
					}, nil
				},
			},
			Presentations: map[string]nativeui.Respond{
				"confirm": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/watch"}}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/watch",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Watch",
					Video: &video.Player{
						LocalPath:             "clips/intro.mp4",
						Title:                 "PiP Clip",
						AllowPictureInPicture: true,
					},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	connect := func(ops []string) string {
		t.Helper()
		reply := rt.Handle(ctx, nativeui.Command{
			Version: nativeui.ProtocolVersion,
			Kind:    "hello",
			Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
					nativeui.CapabilityEditor:       nativeui.SupportAvailable,
					nativeui.CapabilityPresentation: nativeui.SupportAvailable,
					nativeui.CapabilityVideo:        nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{nativeui.CapabilityVideo: ops},
			},
		})
		if reply.Error != nil {
			t.Fatalf("hello failed: %+v", reply.Error)
		}
		return reply.Connection
	}

	checkActionAndRespond := func(name string, ops []string, wantPiP bool) {
		t.Run(name, func(t *testing.T) {
			conn := connect(ops)
			opened := rt.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: conn, Route: "/"})
			if opened.Error != nil {
				t.Fatalf("open failed: %+v", opened.Error)
			}

			// Direct action() reply (initial + replay) returns Response.Screen adapted for contract.
			actCmd := nativeui.Command{
				Version:    nativeui.ProtocolVersion,
				Kind:       "action",
				Connection: conn,
				Instance:   opened.Instance,
				RequestID:  "req-open-video",
				Action:     "open-video",
			}
			for _, pass := range []string{"initial", "replay"} {
				reply := rt.Handle(ctx, actCmd)
				if reply.Error != nil || reply.Response == nil || reply.Response.Screen == nil || reply.Response.Screen.Video == nil {
					t.Fatalf("action %s reply missing video screen: %+v", pass, reply)
				}
				if reply.Response.Screen.Video.AllowPictureInPicture != wantPiP {
					t.Fatalf("action %s AllowPictureInPicture = %t, want %t", pass, reply.Response.Screen.Video.AllowPictureInPicture, wantPiP)
				}
				if !wantPiP {
					wire, err := json.Marshal(reply.Response.Screen.Video)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(wire), "allowPictureInPicture") {
						t.Fatalf("action %s wire JSON leaked allowPictureInPicture: %s", pass, wire)
					}
				}
			}
			completed := rt.Handle(ctx, nativeui.Command{
				Version: nativeui.ProtocolVersion, Kind: "complete", Connection: conn, Instance: opened.Instance, RequestID: "req-open-video",
			})
			if completed.Error != nil {
				t.Fatalf("complete open-video failed: %+v", completed.Error)
			}

			// Presentation continuation respond() reply (initial + replay) also adapts Response.Screen.
			confirmAct := rt.Handle(ctx, nativeui.Command{
				Version: nativeui.ProtocolVersion, Kind: "action", Connection: conn, Instance: opened.Instance,
				RequestID: "req-confirm-video", Action: "confirm-video",
			})
			if confirmAct.Error != nil {
				t.Fatalf("confirm-video action failed: %+v", confirmAct.Error)
			}
			confirmDone := rt.Handle(ctx, nativeui.Command{
				Version: nativeui.ProtocolVersion, Kind: "complete", Connection: conn, Instance: opened.Instance, RequestID: "req-confirm-video",
			})
			if confirmDone.Error != nil || confirmDone.PresentationID == "" {
				t.Fatalf("confirm-video complete failed: %+v", confirmDone)
			}
			respondCmd := nativeui.Command{
				Version:        nativeui.ProtocolVersion,
				Kind:           "respond",
				Connection:     conn,
				Instance:       opened.Instance,
				RequestID:      "req-respond-video",
				PresentationID: confirmDone.PresentationID,
				Choice:         "go",
			}
			for _, pass := range []string{"initial", "replay"} {
				reply := rt.Handle(ctx, respondCmd)
				if reply.Error != nil || reply.Response == nil || reply.Response.Screen == nil || reply.Response.Screen.Video == nil {
					t.Fatalf("respond %s reply missing video screen: %+v", pass, reply)
				}
				if reply.Response.Screen.Video.AllowPictureInPicture != wantPiP {
					t.Fatalf("respond %s AllowPictureInPicture = %t, want %t", pass, reply.Response.Screen.Video.AllowPictureInPicture, wantPiP)
				}
			}
		})
	}

	checkActionAndRespond("without picture-in-picture", []string{video.PlayLocal, video.PlayStream, video.Seek}, false)
	checkActionAndRespond("with picture-in-picture", []string{video.PlayLocal, video.PlayStream, video.Seek, video.PictureInPicture}, true)
}
