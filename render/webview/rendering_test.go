package webview_test

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func newRenderingFixture(t *testing.T) (*fixture, extension.Component) {
	t.Helper()
	block, err := media.Block("private-media", media.Content{Attachments: []nativeui.Attachment{{
		ID: "brief", Name: "brief <private>.txt", MediaType: "text/plain", Size: 12, Destination: "/items/brief",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	app, err := nativeui.NewWithExtensions("/items", []extension.Definition{media.Definition()},
		nativeui.Route{Path: "/items", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Private media", Components: []extension.Component{block},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved"}}}}, nil
		}},
		nativeui.Route{Path: "/items/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Private detail"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	return &fixture{renderer: renderer, server: server}, block
}

func TestRenderingComponentsPropagateInFullAndPartialMarkupWithoutLegacyFallback(t *testing.T) {
	fixture, block := newRenderingFixture(t)
	module, err := webassets.Module(media.Definition())
	if err != nil {
		t.Fatal(err)
	}
	for _, accept := range []string{"text/html", "partial"} {
		t.Run(accept, func(t *testing.T) {
			status, _, markup := fixture.request(t, "GET", "/items", "", accept, "")
			if status != http.StatusOK {
				t.Fatalf("render: %d %s", status, markup)
			}
			for _, expected := range []string{`data-gfw-components`, `data-gfw-component="private-media"`, `data-gfw-component-name="gofastr.media/v1"`, `Loading component…`, `data-gfw-field="title"`} {
				if !strings.Contains(markup, expected) {
					t.Fatalf("missing generic markup %q", expected)
				}
			}
			for _, forbidden := range []string{`data-gfw-attachments`, `data-gfw-images`, `data-gfw-file-preview`, `data-gfw-attachment=`} {
				if strings.Contains(markup, forbidden) {
					t.Fatalf("component SSR used a legacy media slot: %q", forbidden)
				}
			}
			match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(markup)
			if len(match) != 2 {
				t.Fatal("missing client config")
			}
			var config struct {
				Extensions          []string              `json:"extensions"`
				ComponentExtensions []string              `json:"componentExtensions"`
				Components          []extension.Component `json:"components"`
			}
			if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &config); err != nil {
				t.Fatal(err)
			}
			if len(config.Extensions) != 1 || config.Extensions[0] != module || len(config.ComponentExtensions) != 1 || config.ComponentExtensions[0] != media.Name ||
				len(config.Components) != 1 || config.Components[0].Payload != block.Payload || config.Components[0].Destinations["file.0"] != "/items/brief" {
				t.Fatalf("component metadata was lost: %+v", config)
			}
		})
	}
}

func TestRenderingSupportIsRequiredAtTheWebViewHTTPBoundary(t *testing.T) {
	fixture, block := newRenderingFixture(t)
	for _, support := range []nativeui.Support{"", nativeui.SupportUnavailable, nativeui.SupportFallback, nativeui.SupportAvailable} {
		t.Run(string(support), func(t *testing.T) {
			capabilities := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
			if support != "" {
				capabilities[nativeui.Capability(media.Name)] = support
			}
			hello := rendererCommand(t, fixture.renderer, context.Background(), nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: capabilities,
			}})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			opened := rendererCommand(t, fixture.renderer, context.Background(), nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
			if support != nativeui.SupportAvailable {
				if opened.Error == nil || opened.Screen != nil || !strings.Contains(opened.Error.Message, media.Name) {
					t.Fatalf("required media was silently omitted: %+v", opened)
				}
				return
			}
			if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Payload != block.Payload {
				t.Fatalf("component snapshot not returned: %+v", opened)
			}
		})
	}
}

func TestComponentHostIsGenericAndBundledByTheExistingRuntime(t *testing.T) {
	fixture := newFixture(t, mobileui.IOS)
	status, _, source := fixture.request(t, "GET", "/__gofastr/runtime/gfm-webview-rendering.js", "", "text/javascript", "")
	if status != http.StatusOK {
		t.Fatalf("rendering host missing: %d", status)
	}
	for _, expected := range []string{"__gofastr_component_extension_definitions", "adapter.mount", "entry.instance.update(snapshot)", "entry.instance?.dispose()"} {
		if !strings.Contains(source, expected) {
			t.Fatalf("missing host behavior %q", expected)
		}
	}
	for _, forbidden := range []string{"innerHTML", "fetch(", "history.", "location.", "gofastr.media/v1", "/notes"} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("generic component host owns library/application behavior: %q", forbidden)
		}
	}
}

func TestGalleryFormControlsProgressAndRichTextThroughWebViewContract(t *testing.T) {
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS, nativeui.RuntimeOptions{Drafts: drafts})
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	f := &fixture{renderer: renderer, server: server}

	// 1. SSR checks for all five Gallery routes.
	for route, wants := range map[string][]string{
		"/gallery/number":      {`name="offset"`, `inputmode="decimal"`, `name="reference"`, `inputmode="numeric"`, `disabled`},
		"/gallery/secure-text": {`name="sample"`, `type="password"`, `autocomplete="off"`, `spellcheck="false"`, `data-gfw-secure="true"`, `data-gfw-secure-toggle="sample"`, `aria-label="Show Sample text"`},
		"/gallery/slider":      {`name="gain"`, `type="range"`, `min="-12"`, `max="12"`, `step="3"`, `data-gfw-slider-output="gain"`, `aria-valuetext="0"`, `name="reference"`, `disabled`},
		"/gallery/progress":    {`data-gfw-progress`, `<progress`, `max="4"`, `value="0"`, `Files copied`, `0 of 4 (0%)`},
		"/gallery/rich-text":   {`data-gfw-rich-text`, `<strong>Saturday</strong>`, `10 a.m. to 4 p.m.`},
	} {
		status, _, body := f.request(t, "GET", route, "", "text/html", "")
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d %s", route, status, body)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s missing %q", route, want)
			}
		}
	}

	// 2. Protocol negotiation with WebView's advertised capabilities.
	hello := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "webview",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
				nativeui.CapabilityNumberField:     nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilitySlider:          nativeui.SupportAvailable,
				nativeui.CapabilityProgress:        nativeui.SupportAvailable,
				nativeui.CapabilityRichText:        nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("hello: %+v", hello)
	}
	conn := hello.Connection

	// Number field: partial value rejected, valid decimal saved.
	numOpen := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/number"})
	if numOpen.Error != nil || numOpen.Screen == nil || numOpen.Screen.Form == nil {
		t.Fatalf("open number: %+v", numOpen)
	}
	badNum := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: numOpen.Instance, Revision: 1, RequestID: "num-bad", Action: "save",
		Values: map[string]string{"offset": "-1.", "reference": "0"},
	})
	if badNum.Error == nil || badNum.Error.Code != "validation" || badNum.Error.Fields["offset"] == "" {
		t.Fatalf("partial numeric input admitted: %+v", badNum)
	}
	goodNum := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: numOpen.Instance, Revision: 2, RequestID: "num-ok", Action: "save",
		Values: map[string]string{"offset": "-2.50", "reference": "0"},
	})
	if goodNum.Error != nil {
		t.Fatalf("save number: %+v", goodNum)
	}
	goodNumComplete := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: conn, Instance: numOpen.Instance, Revision: 2, RequestID: "num-ok",
		Values: map[string]string{"offset": "-2.50", "reference": "0"},
	})
	if goodNumComplete.Error != nil || goodNumComplete.Response == nil || goodNumComplete.Response.Announcement != "Offset saved in memory." {
		t.Fatalf("complete number: %+v", goodNumComplete)
	}

	// Secure text: checkpoint omits secret, action accepts exact secret and clears baseline/reply.
	secOpen := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/secure-text"})
	if secOpen.Error != nil || secOpen.Screen == nil {
		t.Fatalf("open secure-text: %+v", secOpen)
	}
	secCP := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "checkpoint", Connection: conn, Instance: secOpen.Instance, Revision: 1,
		Values: map[string]string{"note": "ordinary draft"},
	})
	if secCP.Error != nil || secCP.Editor == nil || secCP.Editor.Values["note"] != "ordinary draft" {
		t.Fatalf("checkpoint secure-text: %+v", secCP)
	}
	if _, leaked := secCP.Editor.Values["sample"]; leaked {
		t.Fatal("secure text key appeared in checkpoint editor values")
	}
	secAct := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: secOpen.Instance, Revision: 2, RequestID: "sec-ok", Action: "submit",
		Values: map[string]string{"sample": "blue kite", "note": "ordinary draft"},
	})
	if secAct.Error != nil {
		t.Fatalf("action secure-text: %+v", secAct)
	}
	secDone := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: conn, Instance: secOpen.Instance, Revision: 2, RequestID: "sec-ok",
		Values: map[string]string{"note": "ordinary draft"},
	})
	if secDone.Error != nil || secDone.Response == nil || secDone.Response.Announcement != "Sample received." {
		t.Fatalf("complete secure-text: %+v", secDone)
	}

	// Slider: rejects off-step value, saves valid step.
	sliderOpen := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/slider"})
	if sliderOpen.Error != nil || sliderOpen.Screen == nil {
		t.Fatalf("open slider: %+v", sliderOpen)
	}
	badSlider := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: sliderOpen.Instance, Revision: 1, RequestID: "sl-bad", Action: "save",
		Values: map[string]string{"gain": "4", "reference": "0"},
	})
	if badSlider.Error == nil || badSlider.Error.Code != "validation" {
		t.Fatalf("off-step slider admitted: %+v", badSlider)
	}
	goodSlider := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: sliderOpen.Instance, Revision: 2, RequestID: "sl-ok", Action: "save",
		Values: map[string]string{"gain": "6", "reference": "0"},
	})
	if goodSlider.Error != nil {
		t.Fatalf("save slider: %+v", goodSlider)
	}
	sliderDone := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: conn, Instance: sliderOpen.Instance, Revision: 2, RequestID: "sl-ok",
		Values: map[string]string{"gain": "6", "reference": "0"},
	})
	if sliderDone.Error != nil || sliderDone.Response == nil || sliderDone.Response.Announcement != "Gain saved in memory." {
		t.Fatalf("complete slider: %+v", sliderDone)
	}

	// Progress: open at 0/4, advance, reopen at 1/4.
	progOpen := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/progress"})
	if progOpen.Error != nil || progOpen.Screen == nil || progOpen.Screen.Progress == nil || progOpen.Screen.Progress.Value != 0 || progOpen.Screen.Progress.Max != 4 {
		t.Fatalf("open progress: %+v", progOpen)
	}
	progAct := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: progOpen.Instance, Revision: 1, RequestID: "prog-adv", Action: "advance",
	})
	if progAct.Error != nil {
		t.Fatalf("advance progress: %+v", progAct)
	}
	progDone := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: conn, Instance: progOpen.Instance, Revision: 1, RequestID: "prog-adv",
	})
	if progDone.Error != nil {
		t.Fatalf("complete progress: %+v", progDone)
	}
	progNext := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/progress"})
	if progNext.Error != nil || progNext.Screen == nil || progNext.Screen.Progress == nil || progNext.Screen.Progress.Value != 1 {
		t.Fatalf("reopen progress: %+v", progNext)
	}

	// Rich text: open, switch hours, reopen with updated spans.
	rtOpen := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"})
	if rtOpen.Error != nil || rtOpen.Screen == nil || len(rtOpen.Screen.RichText) != 2 || !rtOpen.Screen.RichText[0].Bold || !strings.Contains(rtOpen.Screen.RichText[1].Text, "10 a.m. to 4 p.m.") {
		t.Fatalf("open rich-text: %+v", rtOpen)
	}
	rtAct := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: conn, Instance: rtOpen.Instance, Revision: 1, RequestID: "rt-upd", Action: "update",
	})
	if rtAct.Error != nil {
		t.Fatalf("update rich-text: %+v", rtAct)
	}
	rtDone := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: conn, Instance: rtOpen.Instance, Revision: 1, RequestID: "rt-upd",
	})
	if rtDone.Error != nil {
		t.Fatalf("complete rich-text: %+v", rtDone)
	}
	rtNext := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"})
	if rtNext.Error != nil || rtNext.Screen == nil || !strings.Contains(rtNext.Screen.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("reopen rich-text: %+v", rtNext)
	}
}

func TestComponentActionsPropagateInWebViewConfigAndHTTPCommands(t *testing.T) {
	session := rtc.Session{
		ID:          "call-42",
		Room:        "call-42",
		Title:       "Standup",
		Mode:        rtc.ModeHuddle,
		Kind:        rtc.KindAudio,
		State:       rtc.StateActive,
		OfflineMode: true,
		LeaveEvent:  "leave_call",
		EndAllEvent: "end_all_call",
	}
	block, err := rtc.BlockWithActions("call_stage", session,
		map[string]string{"end_all_call": "/calls"},
		map[string]string{"leave_call": "leave_huddle"},
	)
	if err != nil {
		t.Fatalf("rtc.BlockWithActions: %v", err)
	}
	leftCalls := 0
	app, err := nativeui.NewWithExtensions("/calls", []extension.Definition{rtc.Definition()},
		nativeui.Route{
			Path: "/calls",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Calls", Text: "Active calls"}, nil
			},
		},
		nativeui.Route{
			Path: "/calls/42",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Standup", Components: []extension.Component{block}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"leave_huddle": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					leftCalls++
					return nativeui.Result{
						Announcement: "Left standup.",
						Navigation:   &nativeui.Navigation{Kind: "pop", Route: "/calls"},
					}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	f := &fixture{renderer: renderer, server: server}

	for _, accept := range []string{"text/html", "partial"} {
		status, _, markup := f.request(t, "GET", "/calls/42", "", accept, "")
		if status != http.StatusOK {
			t.Fatalf("GET /calls/42 (%s): %d %s", accept, status, markup)
		}
		match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(markup)
		if len(match) != 2 {
			t.Fatalf("missing client config (%s)", accept)
		}
		var config struct {
			Components []extension.Component `json:"components"`
		}
		if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &config); err != nil {
			t.Fatal(err)
		}
		if len(config.Components) != 1 ||
			config.Components[0].Actions["leave_call"] != "leave_huddle" ||
			config.Components[0].Destinations["end_all_call"] != "/calls" {
			t.Fatalf("component actions/destinations lost in %s config: %+v", accept, config.Components)
		}
	}

	hello := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "webview",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.Capability(rtc.Name): nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "open", Connection: hello.Connection, Route: "/calls/42",
	})
	if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Actions["leave_call"] != "leave_huddle" {
		t.Fatalf("open: %+v", opened)
	}
	act := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "leave-1", Action: "leave_huddle",
	})
	if act.Error != nil {
		t.Fatalf("action: %+v", act)
	}
	done := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "leave-1",
	})
	if done.Error != nil || done.Response == nil || done.Response.Navigation == nil || done.Response.Navigation.Kind != "pop" || done.Response.Announcement != "Left standup." {
		t.Fatalf("complete: %+v", done)
	}
	if leftCalls != 1 {
		t.Fatalf("leftCalls = %d, want 1", leftCalls)
	}
}

func TestBlockEditorComponentActionsPropagateAndDispatchInWebView(t *testing.T) {
	var published int
	comp, err := blockeditor.BlockWithActions("editor", blockeditor.Document{
		ID:       "doc-web",
		Title:    "Release Notes",
		Markdown: "# Intro",
		Triggers: []blockeditor.Trigger{
			{
				Prefix:       ":",
				Label:        "Commands",
				Presentation: blockeditor.TriggerPresentationAction,
				Event:        "open_cmds",
			},
		},
		ToolbarActions: []blockeditor.ToolbarAction{
			{ID: "pub", Label: "Publish", Icon: "doc", Event: "publish_doc"},
		},
	},
		map[string]string{"open_cmds": "/commands"},
		map[string]string{"publish_doc": "run_publish"},
	)
	if err != nil {
		t.Fatalf("BlockWithActions: %v", err)
	}
	app, err := nativeui.NewWithExtensions("/doc", []extension.Definition{blockeditor.Definition()},
		nativeui.Route{
			Path: "/doc",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Notes", Components: []extension.Component{comp}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"run_publish": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					published++
					return nativeui.Result{Announcement: "Published."}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/commands",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Commands", Text: "Command list"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	f := &fixture{renderer: renderer, server: server}

	status, _, markup := f.request(t, "GET", "/doc", "", "text/html", "")
	if status != http.StatusOK {
		t.Fatalf("GET /doc: %d %s", status, markup)
	}
	match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(markup)
	if len(match) != 2 {
		t.Fatal("missing client config")
	}
	var config struct {
		Components []extension.Component `json:"components"`
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(match[1])), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Components) != 1 ||
		config.Components[0].Actions["publish_doc"] != "run_publish" ||
		config.Components[0].Destinations["open_cmds"] != "/commands" {
		t.Fatalf("blockeditor component actions/destinations lost: %+v", config.Components)
	}

	hello := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "webview",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:         nativeui.SupportAvailable,
				nativeui.CapabilityEditor:             nativeui.SupportAvailable,
				nativeui.Capability(blockeditor.Name): nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "open", Connection: hello.Connection, Route: "/doc",
	})
	if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Actions["publish_doc"] != "run_publish" {
		t.Fatalf("open: %+v", opened)
	}
	act := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "pub-1", Action: "run_publish",
	})
	if act.Error != nil {
		t.Fatalf("action: %+v", act)
	}
	done := rendererCommand(t, renderer, context.Background(), nativeui.Command{
		Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "pub-1",
	})
	if done.Error != nil || done.Response == nil || done.Response.Announcement != "Published." || published != 1 {
		t.Fatalf("complete: %+v published=%d", done, published)
	}
}
