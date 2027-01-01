package webview_test

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func TestPresentationProtocolThroughRendererActionBoundary(t *testing.T) {
	var calls int
	var submitted nativeui.Request
	app, err := nativeui.New("/choose", nativeui.Route{Path: "/choose", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Choose", Actions: []nativeui.Action{{ID: "show", Label: "Show selection"}},
			Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved title"}}}}, nil
	}, Actions: map[string]nativeui.Handle{"show": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Presentation: &nativeui.Presentation{ID: "choose", Kind: nativeui.PresentationSheet, Title: "Choose <plain text>", Dismissible: true,
			Choices:   []nativeui.PresentationChoice{{ID: "apply", Label: "Apply"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}, {ID: "disabled", Label: "Unavailable", Disabled: true}},
			Selection: &nativeui.Selection{Multiple: true, Min: 1, Max: 1, Options: []nativeui.SelectionOption{{ID: "first", Label: "First", Detail: "Details"}, {ID: "disabled", Label: "Unavailable", Disabled: true}}}}}, nil
	}}, Presentations: map[string]nativeui.Respond{
		"choose": func(_ context.Context, request nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
			calls++
			submitted = request
			mustErrIf(t, result.Choice != "apply" || len(result.Selected) != 1 || result.Selected[0] != "first", "unexpected Go result: %+v", result)
			return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Confirm", Dismissible: true,
				Choices: []nativeui.PresentationChoice{{ID: "confirm", Label: "Confirm"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}}, nil
		},
		"confirm": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
			calls++
			return nativeui.Result{Announcement: "Confirmed"}, nil
		},
	}})
	mustErr(t, err)
	renderer, err := webview.New(app, mobileui.IOS)
	mustErr(t, err)
	send := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		encoded, err := json.Marshal(command)
		mustErr(t, err)
		request := httptest.NewRequest(http.MethodPost, webview.ActionPath, strings.NewReader(string(encoded)))
		request.Header.Set("X-GoFastr-Mobile-Protocol", "1")
		request.Header.Set("Content-Type", "application/json")
		writer := httptest.NewRecorder()
		renderer.Actions().ServeHTTP(writer, request)
		var reply nativeui.Reply
		if err := json.Unmarshal(writer.Body.Bytes(), &reply); err != nil || writer.Code != http.StatusOK || reply.Version != nativeui.ProtocolVersion {
			t.Fatalf("protocol response: %d %s: %v", writer.Code, writer.Body.String(), err)
		}
		mustErrIf(t, writer.Header().Get("Cache-Control") != "private, no-store", "presentation response was cacheable")
		return reply
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	}}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/choose"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "show-selection", Action: "show", Values: map[string]string{"title": "Local title"}, Revision: 1}
	if reply := send(command); reply.Error != nil || reply.PresentationID != "" {
		t.Fatalf("action must finish before the presentation is issued: %+v", reply)
	}
	command.Kind = "complete"
	shown := send(command)
	mustErrIf(t, shown.Error != nil || shown.PresentationID == "" || shown.PresentationID == "choose" || shown.Response == nil || shown.Response.Presentation == nil || shown.Response.Navigation != nil,
		"presentation was not an issued overlay: %+v", shown)
	command.Kind, command.PresentationID, command.Choice = "respond", shown.PresentationID, "apply"
	for _, selection := range []struct {
		requestID string
		selected  []string
	}{{"empty-selection", nil}, {"disabled-selection", []string{"disabled"}}} {
		command.RequestID, command.Selected = selection.requestID, selection.selected
		if reply := send(command); reply.Error == nil || reply.Error.Code != "validation" || reply.Response != nil || calls != 0 {
			t.Fatalf("invalid selection admitted a continuation: %+v", reply)
		}
	}
	command.RequestID, command.Selected, command.Values, command.Revision = "apply-selection", []string{"first"}, map[string]string{"title": "Newer local title"}, 2
	if reply := send(command); reply.Error != nil || reply.Response == nil || calls != 1 || submitted.Values["title"] != "Newer local title" {
		t.Fatalf("response lost the latest values: %+v, request %+v", reply, submitted)
	}
	command.Kind = "complete"
	chained := send(command)
	mustErrIf(t, chained.Error != nil || chained.PresentationID == "" || chained.PresentationID == shown.PresentationID || chained.Response.Presentation.Kind != nativeui.PresentationConfirmation,
		"chained presentation was not separately issued: %+v", chained)
	command.Kind, command.RequestID, command.PresentationID, command.Choice, command.Selected = "respond", "cancel-confirmation", chained.PresentationID, "cancel", []string{"untrusted"}
	if reply := send(command); reply.Error != nil || calls != 1 {
		t.Fatalf("cancellation invoked the Go continuation: %+v, calls %d", reply, calls)
	}
	command.Kind = "complete"
	if reply := send(command); reply.Error != nil || reply.PresentationID != "" || reply.Response.Presentation != nil {
		t.Fatalf("cancellation did not complete: %+v", reply)
	}
	command.Kind, command.RequestID, command.PresentationID, command.Choice, command.Selected = "action", "show-again", "", "", nil
	if reply := send(command); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	command.Kind = "complete"
	if reply := send(command); reply.Error != nil || reply.PresentationID == "" {
		t.Fatalf("cancellation did not release the presentation coordinator: %+v", reply)
	}
}

type clientConfig struct {
	Extensions          []string              `json:"extensions"`
	ComponentExtensions []string              `json:"componentExtensions"`
	Components          []extension.Component `json:"components"`
}

func serveWebViewApp(t *testing.T, app *nativeui.App, opts ...nativeui.RuntimeOptions) *fixture {
	t.Helper()
	r, err := webview.New(app, mobileui.IOS, opts...)
	mustErr(t, err)
	routes := router.New()
	routes.Post(webview.ActionPath, r.Actions())
	r.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	return &fixture{renderer: r, server: server}
}

func parseClientConfig(t *testing.T, markup string) clientConfig {
	t.Helper()
	match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(markup)
	mustErrIf(t, len(match) != 2,
		"missing client config")

	var cfg clientConfig
	mustErr(t, json.Unmarshal([]byte(html.UnescapeString(match[1])), &cfg))

	return cfg
}

func newRenderingFixture(t *testing.T) (*fixture, extension.Component) {
	t.Helper()
	block, err := media.Block("private-media", media.Content{Attachments: []nativeui.Attachment{{
		ID: "brief", Name: "brief <private>.txt", MediaType: "text/plain", Size: 12, Destination: "/items/brief",
	}}})
	mustErr(t, err)
	app, err := nativeui.NewWithExtensions("/items", []extension.Definition{media.Definition()},
		nativeui.Route{Path: "/items", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Private media", Components: []extension.Component{block},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved"}}}}, nil
		}},
		nativeui.Route{Path: "/items/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Private detail"}, nil
		}})
	mustErr(t, err)
	return serveWebViewApp(t, app), block
}

func TestRenderingComponentsPropagateInFullAndPartialMarkupWithoutLegacyFallback(t *testing.T) {
	f, block := newRenderingFixture(t)
	module, err := webassets.Module(media.Definition())
	mustErr(t, err)
	for _, accept := range []string{"text/html", "partial"} {
		t.Run(accept, func(t *testing.T) {
			status, _, markup := f.request(t, "GET", "/items", "", accept, "")
			mustErrIf(t, status != http.StatusOK, "render: %d %s", status, markup)
			for _, want := range []string{`data-gfw-components`, `data-gfw-component="private-media"`, `data-gfw-component-name="gofastr.media/v1"`, `Loading component…`, `data-gfw-field="title"`} {
				mustErrIf(t, !strings.Contains(markup, want), "missing generic markup %q", want)
			}
			for _, bad := range []string{`data-gfw-attachments`, `data-gfw-images`, `data-gfw-file-preview`, `data-gfw-attachment=`} {
				mustErrIf(t, strings.Contains(markup, bad), "component SSR used legacy media slot: %q", bad)
			}
			cfg := parseClientConfig(t, markup)
			mustErrIf(t, len(cfg.Extensions) != 1 || cfg.Extensions[0] != module || len(cfg.ComponentExtensions) != 1 || cfg.ComponentExtensions[0] != media.Name ||
				len(cfg.Components) != 1 || cfg.Components[0].Payload != block.Payload || cfg.Components[0].Destinations["file.0"] != "/items/brief",
				"component metadata lost: %+v", cfg)
		})
	}
}

func TestRenderingSupportIsRequiredAtTheWebViewHTTPBoundary(t *testing.T) {
	f, block := newRenderingFixture(t)
	for _, support := range []nativeui.Support{"", nativeui.SupportUnavailable, nativeui.SupportFallback, nativeui.SupportAvailable} {
		t.Run(string(support), func(t *testing.T) {
			caps := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
			if support != "" {
				caps[nativeui.Capability(media.Name)] = support
			}
			hello := rendererCommand(t, f.renderer, context.Background(), nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: caps}})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			opened := rendererCommand(t, f.renderer, context.Background(), nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
			if support != nativeui.SupportAvailable {
				mustErrIf(t, opened.Error == nil || opened.Screen != nil || !strings.Contains(opened.Error.Message, media.Name), "required media was silently omitted: %+v", opened)
				return
			}
			mustErrIf(t, opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Payload != block.Payload,
				"component snapshot not returned: %+v", opened)
		})
	}
}

func TestComponentHostIsGenericAndBundledByTheExistingRuntime(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	status, _, source := f.request(t, "GET", "/__gofastr/runtime/gfm-webview-rendering.js", "", "text/javascript", "")
	mustErrIf(t, status != http.StatusOK, "rendering host missing: %d", status)
	for _, want := range []string{"__gofastr_component_extension_definitions", "adapter.mount", "entry.instance.update(snapshot)", "entry.instance?.dispose()"} {
		mustErrIf(t, !strings.Contains(source, want), "missing host behavior %q", want)
	}
	for _, bad := range []string{"innerHTML", "fetch(", "history.", "location.", "gofastr.media/v1", "/notes"} {
		mustErrIf(t, strings.Contains(source, bad), "generic component host owns library/app behavior: %q", bad)
	}
}

func TestGalleryFormControlsProgressAndRichTextThroughWebViewContract(t *testing.T) {
	app, err := gallery.New()
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	f := serveWebViewApp(t, app, nativeui.RuntimeOptions{Drafts: drafts})
	for route, wants := range map[string][]string{
		"/gallery/number":      {`name="offset"`, `inputmode="decimal"`, `name="reference"`, `inputmode="numeric"`, `disabled`},
		"/gallery/secure-text": {`name="sample"`, `type="password"`, `autocomplete="off"`, `spellcheck="false"`, `data-gfw-secure="true"`, `data-gfw-secure-toggle="sample"`, `aria-label="Show Sample text"`},
		"/gallery/slider":      {`name="gain"`, `type="range"`, `min="-12"`, `max="12"`, `step="3"`, `data-gfw-slider-output="gain"`, `aria-valuetext="0"`, `name="reference"`, `disabled`},
		"/gallery/progress":    {`data-gfw-progress`, `<progress`, `max="4"`, `value="0"`, `Files copied`, `0 of 4 (0%)`},
		"/gallery/rich-text":   {`data-gfw-rich-text`, `<strong>Saturday</strong>`, `10 a.m. to 4 p.m.`},
	} {
		status, _, body := f.request(t, "GET", route, "", "text/html", "")
		mustErrIf(t, status != http.StatusOK, "GET %s: %d %s", route, status, body)
		for _, want := range wants {
			mustErrLogIf(t, !strings.Contains(body, want), "GET %s missing %q", route, want)
		}
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		return rendererCommand(t, f.renderer, context.Background(), cmd)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityNumberField: nativeui.SupportAvailable,
			nativeui.CapabilitySecureTextField: nativeui.SupportAvailable, nativeui.CapabilitySlider: nativeui.SupportAvailable,
			nativeui.CapabilityProgress: nativeui.SupportAvailable, nativeui.CapabilityRichText: nativeui.SupportAvailable,
		},
	}})
	mustErrIf(t, hello.Error != nil || hello.Connection == "", "hello: %+v", hello)
	conn := hello.Connection
	actAndComplete := func(inst, reqID, action string, rev uint64, vals, completeVals map[string]string) nativeui.Reply {
		t.Helper()
		if r := send(nativeui.Command{Kind: "action", Connection: conn, Instance: inst, Revision: rev, RequestID: reqID, Action: action, Values: vals}); r.Error != nil {
			t.Fatalf("action %s: %+v", reqID, r)
		}
		return send(nativeui.Command{Kind: "complete", Connection: conn, Instance: inst, Revision: rev, RequestID: reqID, Values: completeVals})
	}
	numOpen := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/number"})
	mustErrIf(t, numOpen.Error != nil || numOpen.Screen == nil || numOpen.Screen.Form == nil, "open number: %+v", numOpen)
	if bad := send(nativeui.Command{Kind: "action", Connection: conn, Instance: numOpen.Instance, Revision: 1, RequestID: "num-bad", Action: "save", Values: map[string]string{"offset": "-1.", "reference": "0"}}); bad.Error == nil || bad.Error.Code != "validation" || bad.Error.Fields["offset"] == "" {
		t.Fatalf("partial numeric input admitted: %+v", bad)
	}
	okNumVals := map[string]string{"offset": "-2.50", "reference": "0"}
	if done := actAndComplete(numOpen.Instance, "num-ok", "save", 2, okNumVals, okNumVals); done.Error != nil || done.Response == nil || done.Response.Announcement != "Offset saved in memory." {
		t.Fatalf("complete number: %+v", done)
	}
	secOpen := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/secure-text"})
	mustErrIf(t, secOpen.Error != nil || secOpen.Screen == nil, "open secure-text: %+v", secOpen)
	secCP := send(nativeui.Command{Kind: "checkpoint", Connection: conn, Instance: secOpen.Instance, Revision: 1, Values: map[string]string{"note": "ordinary draft"}})
	mustErrIf(t, secCP.Error != nil || secCP.Editor == nil || secCP.Editor.Values["note"] != "ordinary draft", "checkpoint secure-text: %+v", secCP)
	if _, leaked := secCP.Editor.Values["sample"]; leaked {
		t.Fatal("secure text key appeared in checkpoint editor values")
	}
	if done := actAndComplete(secOpen.Instance, "sec-ok", "submit", 2, map[string]string{"sample": "blue kite", "note": "ordinary draft"}, map[string]string{"note": "ordinary draft"}); done.Error != nil || done.Response == nil || done.Response.Announcement != "Sample received." {
		t.Fatalf("complete secure-text: %+v", done)
	}
	sliderOpen := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/slider"})
	mustErrIf(t, sliderOpen.Error != nil || sliderOpen.Screen == nil, "open slider: %+v", sliderOpen)
	if bad := send(nativeui.Command{Kind: "action", Connection: conn, Instance: sliderOpen.Instance, Revision: 1, RequestID: "sl-bad", Action: "save", Values: map[string]string{"gain": "4", "reference": "0"}}); bad.Error == nil || bad.Error.Code != "validation" {
		t.Fatalf("off-step slider admitted: %+v", bad)
	}
	okSlideVals := map[string]string{"gain": "6", "reference": "0"}
	if done := actAndComplete(sliderOpen.Instance, "sl-ok", "save", 2, okSlideVals, okSlideVals); done.Error != nil || done.Response == nil || done.Response.Announcement != "Gain saved in memory." {
		t.Fatalf("complete slider: %+v", done)
	}
	progOpen := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/progress"})
	mustErrIf(t, progOpen.Error != nil || progOpen.Screen == nil || progOpen.Screen.Progress == nil || progOpen.Screen.Progress.Value != 0 || progOpen.Screen.Progress.Max != 4,
		"open progress: %+v", progOpen)
	if done := actAndComplete(progOpen.Instance, "prog-adv", "advance", 1, nil, nil); done.Error != nil {
		t.Fatalf("complete progress: %+v", done)
	}
	if next := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/progress"}); next.Error != nil || next.Screen == nil || next.Screen.Progress == nil || next.Screen.Progress.Value != 1 {
		t.Fatalf("reopen progress: %+v", next)
	}
	rtOpen := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"})
	mustErrIf(t, rtOpen.Error != nil || rtOpen.Screen == nil || len(rtOpen.Screen.RichText) != 2 || !rtOpen.Screen.RichText[0].Bold || !strings.Contains(rtOpen.Screen.RichText[1].Text, "10 a.m. to 4 p.m."),
		"open rich-text: %+v", rtOpen)
	if done := actAndComplete(rtOpen.Instance, "rt-upd", "update", 1, nil, nil); done.Error != nil {
		t.Fatalf("complete rich-text: %+v", done)
	}
	if next := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/gallery/rich-text"}); next.Error != nil || next.Screen == nil || !strings.Contains(next.Screen.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("reopen rich-text: %+v", next)
	}
}

func TestComponentActionsPropagateInWebViewConfigAndHTTPCommands(t *testing.T) {
	block, err := rtc.BlockWithActions("call_stage", rtc.Session{
		ID: "call-42", Room: "call-42", Title: "Standup", Mode: rtc.ModeHuddle, Kind: rtc.KindAudio, State: rtc.StateActive,
		OfflineMode: true, LeaveEvent: "leave_call", EndAllEvent: "end_all_call",
	}, map[string]string{"end_all_call": "/calls"}, map[string]string{"leave_call": "leave_huddle"})
	mustErrf(t, err, "rtc.BlockWithActions")
	leftCalls := 0
	app, err := nativeui.NewWithExtensions("/calls", []extension.Definition{rtc.Definition()},
		nativeui.Route{Path: "/calls", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Calls", Text: "Active calls"}, nil
		}},
		nativeui.Route{
			Path: "/calls/42",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Standup", Components: []extension.Component{block}}, nil
			},
			Actions: map[string]nativeui.Handle{"leave_huddle": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				leftCalls++
				return nativeui.Result{Announcement: "Left standup.", Navigation: &nativeui.Navigation{Kind: "pop", Route: "/calls"}}, nil
			}},
		},
	)
	mustErr(t, err)
	f := serveWebViewApp(t, app)
	for _, accept := range []string{"text/html", "partial"} {
		status, _, markup := f.request(t, "GET", "/calls/42", "", accept, "")
		mustErrIf(t, status != http.StatusOK, "GET /calls/42 (%s): %d %s", accept, status, markup)
		if cfg := parseClientConfig(t, markup); len(cfg.Components) != 1 || cfg.Components[0].Actions["leave_call"] != "leave_huddle" || cfg.Components[0].Destinations["end_all_call"] != "/calls" {
			t.Fatalf("component actions/destinations lost in %s config: %+v", accept, cfg.Components)
		}
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		return rendererCommand(t, f.renderer, context.Background(), cmd)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.Capability(rtc.Name): nativeui.SupportAvailable,
	}}})
	mustErrIf(t, hello.Error != nil, "hello: %+v", hello.Error)
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/calls/42"})
	mustErrIf(t, opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Actions["leave_call"] != "leave_huddle",
		"open: %+v", opened)
	if act := send(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "leave-1", Action: "leave_huddle"}); act.Error != nil {
		t.Fatalf("action: %+v", act)
	}
	if done := send(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "leave-1"}); done.Error != nil || done.Response == nil || done.Response.Navigation == nil || done.Response.Navigation.Kind != "pop" || done.Response.Announcement != "Left standup." || leftCalls != 1 {
		t.Fatalf("complete: %+v leftCalls=%d", done, leftCalls)
	}
}

func TestBlockEditorComponentActionsPropagateAndDispatchInWebView(t *testing.T) {
	var published int
	comp, err := blockeditor.BlockWithActions("editor", blockeditor.Document{
		ID: "doc-web", Title: "Release Notes", Markdown: "# Intro",
		Triggers:       []blockeditor.Trigger{{Prefix: ":", Label: "Commands", Presentation: blockeditor.TriggerPresentationAction, Event: "open_cmds"}},
		ToolbarActions: []blockeditor.ToolbarAction{{ID: "pub", Label: "Publish", Icon: "doc", Event: "publish_doc"}},
	}, map[string]string{"open_cmds": "/commands"}, map[string]string{"publish_doc": "run_publish"})
	mustErrf(t, err, "BlockWithActions")
	app, err := nativeui.NewWithExtensions("/doc", []extension.Definition{blockeditor.Definition()},
		nativeui.Route{
			Path: "/doc",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Notes", Components: []extension.Component{comp}}, nil
			},
			Actions: map[string]nativeui.Handle{"run_publish": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				published++
				return nativeui.Result{Announcement: "Published."}, nil
			}},
		},
		nativeui.Route{Path: "/commands", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Commands", Text: "Command list"}, nil
		}},
	)
	mustErr(t, err)
	f := serveWebViewApp(t, app)
	status, _, markup := f.request(t, "GET", "/doc", "", "text/html", "")
	mustErrIf(t, status != http.StatusOK, "GET /doc: %d %s", status, markup)
	if cfg := parseClientConfig(t, markup); len(cfg.Components) != 1 || cfg.Components[0].Actions["publish_doc"] != "run_publish" || cfg.Components[0].Destinations["open_cmds"] != "/commands" {
		t.Fatalf("blockeditor component actions/destinations lost: %+v", cfg.Components)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		return rendererCommand(t, f.renderer, context.Background(), cmd)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.Capability(blockeditor.Name): nativeui.SupportAvailable,
	}}})
	mustErrIf(t, hello.Error != nil, "hello: %+v", hello.Error)
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/doc"})
	mustErrIf(t, opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 || opened.Screen.Components[0].Actions["publish_doc"] != "run_publish",
		"open: %+v", opened)
	if act := send(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "pub-1", Action: "run_publish"}); act.Error != nil {
		t.Fatalf("action: %+v", act)
	}
	if done := send(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "pub-1"}); done.Error != nil || done.Response == nil || done.Response.Announcement != "Published." || published != 1 {
		t.Fatalf("complete: %+v published=%d", done, published)
	}
}

func rendererCommand(t *testing.T, r *webview.Renderer, ctx context.Context, cmd nativeui.Command) nativeui.Reply {
	t.Helper()
	cmd.Version = nativeui.ProtocolVersion
	encoded, err := json.Marshal(cmd)
	mustErr(t, err)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, webview.ActionPath, strings.NewReader(string(encoded)))
	req.Header.Set("X-GoFastr-Mobile-Protocol", "1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.Actions().ServeHTTP(rec, req)
	var reply nativeui.Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusOK || reply.Version != nativeui.ProtocolVersion {
		t.Fatalf("command %s: %d %s: %v", cmd.Kind, rec.Code, rec.Body.String(), err)
	}
	mustErrIf(t, rec.Header().Get("Cache-Control") != "private, no-store", "service/live outcome must not be cached")
	return reply
}

func rendererHello(t *testing.T, r *webview.Renderer) nativeui.Reply {
	t.Helper()
	return rendererCommand(t, r, context.Background(), nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityClipboard: nativeui.SupportFallback, nativeui.CapabilityLive: nativeui.SupportAvailable,
		},
	}})
}

func mustNewWebView(t *testing.T, root string, platform mobileui.Platform, routes ...nativeui.Route) *webview.Renderer {
	t.Helper()
	app, err := nativeui.New(root, routes...)
	mustErr(t, err)
	r, err := webview.New(app, platform)
	mustErr(t, err)
	return r
}

func TestWebViewRefusesRequiredSpeech(t *testing.T) {
	for _, speechReq := range []speech.Request{
		{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice},
		{Operation: speech.Recognize, Policy: speech.RequireOnDevice},
	} {
		t.Run(string(speechReq.Operation), func(t *testing.T) {
			r := mustNewWebView(t, "/editor", mobileui.IOS, nativeui.Route{
				Path: "/editor",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Speech", Actions: []nativeui.Action{{ID: "start", Label: "Start"}},
						Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
				},
				Actions: map[string]nativeui.Handle{"start": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", Speech: &speechReq}}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"device": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
					t.Fatal("unexpected speech continuation")
					return nativeui.Result{}, nil
				}},
			})
			req := httptest.NewRequest(http.MethodPost, webview.ActionPath, strings.NewReader(`{"route":"/editor","action":"start"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.Actions().ServeHTTP(rec, req)
			var reply nativeui.Reply
			body := rec.Body.String()
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || rec.Code != http.StatusUnprocessableEntity ||
				reply.Error == nil || reply.Error.Code != "unsupported" || strings.Contains(body, `"service"`) || strings.Contains(body, `"speech"`) || strings.Contains(body, "private") {
				t.Fatalf("expected refusal without speech data, got %d %s", rec.Code, body)
			}
			send := func(cmd nativeui.Command) nativeui.Reply { return rendererCommand(t, r, t.Context(), cmd) }
			hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				nativeui.CapabilitySpeechPolicy: nativeui.SupportAvailable, nativeui.CapabilityTextToSpeech: nativeui.SupportAvailable,
				nativeui.CapabilitySpeechRecognition: nativeui.SupportAvailable,
			}}
			if got := send(nativeui.Command{Kind: "hello", Hello: &hello}); got.Error == nil || got.Error.Code != "unsupported" || got.Connection != "" {
				t.Fatalf("WebView negotiated a native speech connection: %+v", got)
			}
			hello.Renderer = "webview"
			conn := send(nativeui.Command{Kind: "hello", Hello: &hello}).Connection
			opened := send(nativeui.Command{Kind: "open", Connection: conn, Route: "/editor"})
			cmd := nativeui.Command{Kind: "action", Connection: conn, Instance: opened.Instance, RequestID: "once", Action: "start", Revision: 1}
			if got := send(cmd); got.Error != nil || got.ServiceID != "" || got.Response == nil || got.Response.Service != nil {
				t.Fatalf("speech exposed before admission: %+v", got)
			}
			cmd.Kind = "complete"
			if got := send(cmd); got.Error == nil || got.Error.Code != "unsupported" || got.ServiceID != "" || got.Response == nil || got.Response.Service != nil {
				t.Fatalf("expected unsupported without speech: %+v", got)
			}
		})
	}
}

func TestDeviceServiceResultThroughWebViewHTTPBoundary(t *testing.T) {
	for _, outcome := range []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectCancelled, nativeui.EffectDenied, nativeui.EffectUnsupported, nativeui.EffectFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			var calls int
			var received nativeui.Request
			r := mustNewWebView(t, "/items", mobileui.IOS, nativeui.Route{
				Path: "/items",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Edit", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved"}}}, Actions: []nativeui.Action{{ID: "copy", Label: "Copy"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy-result", Clipboard: &sharing.Clipboard{Text: "Private text"}}}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"copy-result": func(_ context.Context, req nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
					calls, received = calls+1, req
					mustErrIf(t, res.Status != outcome || res.File != nil, "wrong observed service outcome: %+v", res)
					return nativeui.Result{Announcement: "Observed " + string(res.Status)}, nil
				}},
			})
			send := func(cmd nativeui.Command) nativeui.Reply { return rendererCommand(t, r, context.Background(), cmd) }
			hello := rendererHello(t, r)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
			cmd := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "copy-once", Action: "copy", Revision: 1, Values: map[string]string{"title": "Before copy"}}
			if reply := send(cmd); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("service issued before observed completion: %+v", reply)
			}
			cmd.Kind = "complete"
			admitted := send(cmd)
			mustErrIf(t, admitted.Error != nil || admitted.ServiceID == "" || admitted.ServiceID == "copy-result" || admitted.Response == nil || admitted.Response.Service == nil,
				"service was not admitted with opaque identity: %+v", admitted)
			cmd.Kind, cmd.RequestID, cmd.ServiceID, cmd.ServiceResult = "service-result", "foreign", "not-issued", &nativeui.ServiceResult{Status: outcome}
			if reply := send(cmd); reply.Error == nil || calls != 0 {
				t.Fatalf("foreign service identity reached continuation: %+v", reply)
			}
			cmd.RequestID, cmd.ServiceID, cmd.Values, cmd.Revision = "settle-once", admitted.ServiceID, map[string]string{"title": "Latest editor value"}, 2
			if reply := send(cmd); reply.Error != nil || calls != 1 || received.Values["title"] != "Latest editor value" {
				t.Fatalf("service did not settle: %+v calls=%d input=%+v", reply, calls, received)
			}
			cmd.Kind = "complete"
			for range 2 {
				if reply := send(cmd); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Observed "+string(outcome) || calls != 1 {
					t.Fatalf("completion replayed or lost settlement: %+v calls=%d", reply, calls)
				}
			}
		})
	}
}

func TestLiveScannerThroughWebViewHTTPBoundary(t *testing.T) {
	const resultID = "scanned"
	var calls int
	var queried bool
	var received nativeui.ServiceResult
	r := mustNewWebView(t, "/", mobileui.IOS, nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				queried = true
				for mode, want := range map[string]nativeui.Support{scanner.ModeLive: nativeui.SupportAvailable, scanner.ModeImage: nativeui.SupportAvailable, scanner.ModePhoto: nativeui.SupportUnavailable} {
					if got := contract.OperationSupport(nativeui.CapabilityScanner, mode); got != want {
						t.Fatalf("%s scanner support = %s, want %s", mode, got, want)
					}
				}
			}
			return nativeui.Screen{Title: "Scanner", Text: "Scan a barcode.", Actions: []nativeui.Action{{ID: "scan", Label: "Scan live"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: resultID, Scan: &scanner.Request{Title: "Scan live", Mode: scanner.ModeLive, Symbologies: []scanner.Symbology{scanner.QR}}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{resultID: func(_ context.Context, req nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			calls, received = calls+1, res
			mustErrIf(t, req.Service == nil || req.Service.Scan == nil || req.Service.Scan.Mode != scanner.ModeLive, "continuation lost admitted scanner request: %+v", req.Service)
			return nativeui.Result{Announcement: "Scanned"}, nil
		}},
	})
	send := func(cmd nativeui.Command) nativeui.Reply { return rendererCommand(t, r, context.Background(), cmd) }
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityScanner: nativeui.SupportAvailable},
		Operations:   map[nativeui.Capability][]string{nativeui.CapabilityScanner: {scanner.ModeImage, scanner.ModeLive}},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	mustErrIf(t, opened.Error != nil || !queried, "screen did not receive negotiated scanner modes: %+v", opened)
	cmd := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "start-scan", Action: "scan", Revision: 1}
	if reply := send(cmd); reply.Error != nil || reply.ServiceID != "" {
		t.Fatalf("scanner issued before action completion: %+v", reply)
	}
	cmd.Kind = "complete"
	issued := send(cmd)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "" || issued.ServiceID == resultID || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Scan == nil || issued.Response.Service.Scan.Mode != scanner.ModeLive,
		"live scanner was not admitted: %+v", issued)
	cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", "scan-result", issued.ServiceID
	cmd.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Scan: &scanner.Result{Value: "bad", Symbology: scanner.EAN13}}
	if reply := send(cmd); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
		t.Fatalf("unrequested format reached scanner continuation: %+v calls=%d", reply, calls)
	}
	cmd.ServiceResult.Scan = &scanner.Result{Value: "scan value", Symbology: scanner.QR}
	if reply := send(cmd); reply.Error != nil || calls != 1 || received.Status != nativeui.EffectCompleted || received.Scan == nil || *received.Scan != *cmd.ServiceResult.Scan || received.File != nil {
		t.Fatalf("live scan result rejected: %+v calls=%d result=%+v", reply, calls, received)
	}
	cmd.RequestID = "second-scan-result"
	if reply := send(cmd); reply.Error == nil || calls != 1 {
		t.Fatalf("second result reached continuation: %+v calls=%d", reply, calls)
	}
	cmd.Kind, cmd.RequestID = "complete", "scan-result"
	if reply := send(cmd); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Scanned" || calls != 1 {
		t.Fatalf("completion lost or replayed scanner result: %+v calls=%d", reply, calls)
	}
}

func TestLiveWatchDoesNotHoldUpHTTPLeave(t *testing.T) {
	started := make(chan struct{}, 1)
	r := mustNewWebView(t, "/items", mobileui.IOS, nativeui.Route{
		Path: "/items",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Live items", Live: &nativeui.Live{Version: "epoch:1"}, List: &nativeui.List{Header: "Items", SearchKey: "q"}}, nil
		},
		Watch: func(ctx context.Context, _ nativeui.Request, _ string) (string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		},
	})
	hello := rendererHello(t, r)
	opened := rendererCommand(t, r, context.Background(), nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items?q=current"})
	mustErrIf(t, opened.Error != nil || opened.DataVersion != "epoch:1", "live snapshot missing: %+v", opened)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finished, left := make(chan nativeui.Reply, 1), make(chan nativeui.Reply, 1)
	go func() {
		finished <- rendererCommand(t, r, ctx, nativeui.Command{Kind: "watch", Connection: hello.Connection, Instance: opened.Instance, DataVersion: opened.DataVersion, Values: map[string]string{"q": "current"}})
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("watch did not start")
	}
	go func() {
		left <- rendererCommand(t, r, ctx, nativeui.Command{Kind: "leave", Connection: hello.Connection, Instance: opened.Instance, Values: map[string]string{"q": "current"}})
	}()
	select {
	case reply := <-left:
		if reply.Error != nil {
			t.Fatal(reply.Error)
		}
	case <-ctx.Done():
		t.Fatal("long poll held up the leave command")
	}
	select {
	case reply := <-finished:
		if reply.Error == nil || reply.Changed {
			t.Fatalf("obsolete watch was not cancelled: %+v", reply)
		}
	case <-ctx.Done():
		t.Fatal("watch did not retire after leave")
	}
}

func TestServiceLiveAssetsAndBoundedAudioSSR(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	for name, markers := range map[string][]string{
		"gfm-webview-foreground": {"claim(candidate)", "release(candidate)"},
		"gfm-webview-services":   {"gofastrServices", "capabilities", "perform", "data-gfw-audio-record", "data-gfw-service-complete"},
		"gfm-webview-live":       {"data-gfw-live-retry", "data-gfw-live-cancel", "AbortController", "data-gfw-collection-content"},
	} {
		status, _, source := f.request(t, "GET", "/__gofastr/runtime/"+name+".js", "", "text/javascript", "")
		mustErrIf(t, status != http.StatusOK, "%s asset unavailable: %d", name, status)
		for _, marker := range markers {
			mustErrIf(t, !strings.Contains(source, marker), "%s missing %q", name, marker)
		}
	}
	recording := fixtures.WAV(8000, 2)
	r := mustNewWebView(t, "/audio", mobileui.IOS, nativeui.Route{Path: "/audio", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Audio", Text: "Private recording", Attachments: []nativeui.Attachment{{
			ID: "audio-1", Name: "recording.wav", MediaType: "audio/wav", Size: len(recording.Data), Destination: "/audio",
			Audio: &audio.Document{File: recording, DurationMillis: 1000},
		}}}, nil
	}})
	routes := router.New()
	r.UIHost().Mount(routes)
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/audio", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-gfw-audio-pending="audio-1"`) || strings.Contains(rec.Body.String(), "data:audio") {
		t.Fatalf("audio SSR must declare explicit locally hydrated playback: %d %s", rec.Code, rec.Body.String())
	}
}

func runNegotiatedWebViewServices(t *testing.T, platform mobileui.Platform, order []string, services map[string]*nativeui.ServiceRequest, results map[string]*nativeui.ServiceResult, hello *nativeui.Hello, checkContract func(nativeui.Contract)) {
	t.Helper()
	var queried bool
	var settled []string
	actions := make(map[string]nativeui.Handle, len(services))
	continuations := make(map[string]nativeui.ServiceRespond, len(services))
	screenActions := make([]nativeui.Action, 0, len(services))
	for _, id := range order {
		id, req := id, services[id]
		screenActions = append(screenActions, nativeui.Action{ID: id, Label: id})
		actions[id] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: req}, nil
		}
		continuations[id] = func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			mustErrIf(t, res.Status != nativeui.EffectCompleted, "%s settled with unexpected status %s", id, res.Status)
			settled = append(settled, id)
			return nativeui.Result{Announcement: "ok:" + id}, nil
		}
	}
	r := mustNewWebView(t, "/", platform, nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				queried = true
				checkContract(contract)
			}
			return nativeui.Screen{Title: "WebView Services", Text: "Test services.", Actions: screenActions}, nil
		},
		Actions: actions, Services: continuations,
	})
	send := func(cmd nativeui.Command) nativeui.Reply { return rendererCommand(t, r, context.Background(), cmd) }
	hReply := send(nativeui.Command{Kind: "hello", Hello: hello})
	if hReply.Error != nil {
		t.Fatal(hReply.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hReply.Connection, Route: "/"})
	mustErrIf(t, opened.Error != nil || !queried, "screen did not receive negotiated operations: %+v", opened)
	for _, id := range order {
		act := nativeui.Command{Kind: "action", Connection: hReply.Connection, Instance: opened.Instance, RequestID: "act-" + id, Action: id, Revision: 1}
		if reply := send(act); reply.Error != nil {
			t.Fatalf("action %s: %+v", id, reply.Error)
		}
		act.Kind = "complete"
		admitted := send(act)
		mustErrIf(t, admitted.Error != nil || admitted.ServiceID == "", "admit %s: %+v", id, admitted)
		settle := nativeui.Command{Kind: "service-result", Connection: hReply.Connection, Instance: opened.Instance, RequestID: "res-" + id, ServiceID: admitted.ServiceID, Revision: 1, ServiceResult: results[id]}
		if reply := send(settle); reply.Error != nil {
			t.Fatalf("settle %s: %+v", id, reply.Error)
		}
		settle.Kind = "complete"
		if done := send(settle); done.Error != nil || done.Response == nil || done.Response.Announcement != "ok:"+id {
			t.Fatalf("complete %s: %+v", id, done)
		}
	}
	mustErrIf(t, len(settled) != len(services), "settled %d services, want %d: %v", len(settled), len(services), settled)
}

func TestIOSWebViewNegotiatedServicesThroughHTTPBoundary(t *testing.T) {
	runNegotiatedWebViewServices(t, mobileui.IOS, []string{"open-browser", "cal-status", "loc-status", "net-status", "dev-info"},
		map[string]*nativeui.ServiceRequest{
			"open-browser": {ID: "open-browser", Browser: &browser.Request{URL: "https://example.com", ReaderMode: true}},
			"cal-status":   {ID: "cal-status", Calendar: &calendar.Request{Operation: calendar.Status}},
			"loc-status":   {ID: "loc-status", Location: &location.Request{Operation: location.Status}},
			"net-status":   {ID: "net-status", Network: &network.Request{Operation: network.Status}},
			"dev-info":     {ID: "dev-info", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
		},
		map[string]*nativeui.ServiceResult{
			"open-browser": {Status: nativeui.EffectCompleted},
			"cal-status":   {Status: nativeui.EffectCompleted, Calendar: &calendar.Result{Authorization: "full"}},
			"loc-status":   {Status: nativeui.EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true}},
			"net-status":   {Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", ValidationUnknown: true}},
			"dev-info":     {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "ios", Manufacturer: "Apple", Model: "iPhone", OSVersion: "18.0", Locale: "en-US", AppVersion: "1.0"}}},
		},
		&nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "webview",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				nativeui.CapabilityBrowser: nativeui.SupportAvailable, nativeui.CapabilityCalendar: nativeui.SupportAvailable,
				nativeui.CapabilityLocation: nativeui.SupportAvailable, nativeui.CapabilityNetwork: nativeui.SupportAvailable,
				nativeui.CapabilityDeviceInfo: nativeui.SupportAvailable, nativeui.CapabilityIAP: nativeui.SupportUnavailable,
			},
			Operations: map[nativeui.Capability][]string{
				nativeui.CapabilityBrowser:    {"open"},
				nativeui.CapabilityCalendar:   {string(calendar.Status), string(calendar.Add), string(calendar.Read), string(calendar.Edit), string(calendar.Calendars), string(calendar.Update), string(calendar.Delete)},
				nativeui.CapabilityLocation:   {string(location.Status), string(location.Authorize), string(location.Current), string(location.Track)},
				nativeui.CapabilityNetwork:    {network.Status},
				nativeui.CapabilityDeviceInfo: {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)},
			},
		},
		func(c nativeui.Contract) {
			for cap, op := range map[nativeui.Capability]string{
				nativeui.CapabilityBrowser: "open", nativeui.CapabilityCalendar: string(calendar.Edit),
				nativeui.CapabilityLocation: string(location.Current), nativeui.CapabilityNetwork: network.Status, nativeui.CapabilityDeviceInfo: string(deviceinfo.ReadBattery),
			} {
				if got := c.OperationSupport(cap, op); got != nativeui.SupportAvailable {
					t.Fatalf("%s/%s support = %s", cap, op, got)
				}
			}
			mustErrIf(t, c.OperationSupport(nativeui.CapabilityNetwork, network.Observe) != nativeui.SupportUnavailable ||
				c.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) != nativeui.SupportUnavailable ||
				c.Capabilities[nativeui.CapabilityIAP] != nativeui.SupportUnavailable,
				"unexpected unavailable ops/caps: %+v", c)
		},
	)
}

func TestAndroidWebViewNegotiatedServicesThroughHTTPBoundary(t *testing.T) {
	runNegotiatedWebViewServices(t, mobileui.Android, []string{"dev-locale", "dev-thermal", "clip-read", "clip-write", "share-text", "open-url", "open-browser", "app-settings"},
		map[string]*nativeui.ServiceRequest{
			"dev-locale":   {ID: "dev-locale", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}},
			"dev-thermal":  {ID: "dev-thermal", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}},
			"clip-read":    {ID: "clip-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
			"clip-write":   {ID: "clip-write", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "copied"}},
			"share-text":   {ID: "share-text", Share: &sharing.Request{Title: "Note", Text: "body"}},
			"open-url":     {ID: "open-url", OpenURL: &links.Open{URL: "https://example.com/docs"}},
			"open-browser": {ID: "open-browser", Browser: &browser.Request{URL: "https://example.com/read", DismissLabel: "done"}},
			"app-settings": {ID: "app-settings", AppSettings: &settings.Request{Operation: settings.OpenApp}},
		},
		map[string]*nativeui.ServiceResult{
			"dev-locale":  {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}}},
			"dev-thermal": {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Thermal: &deviceinfo.Thermal{Pressure: deviceinfo.ThermalNone}}},
			"clip-read":   {Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "from clipboard"}},
			"clip-write":  {Status: nativeui.EffectCompleted}, "share-text": {Status: nativeui.EffectCompleted},
			"open-url": {Status: nativeui.EffectCompleted}, "open-browser": {Status: nativeui.EffectCompleted},
			"app-settings": {Status: nativeui.EffectCompleted, AppSettings: &settings.Result{HandedOff: true}},
		},
		&nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "webview",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
				nativeui.CapabilityDeviceInfo: nativeui.SupportAvailable, nativeui.CapabilityClipboard: nativeui.SupportAvailable,
				nativeui.CapabilitySharing: nativeui.SupportAvailable, nativeui.CapabilityOpenURL: nativeui.SupportAvailable,
				nativeui.CapabilityBrowser: nativeui.SupportAvailable, nativeui.CapabilityAppSettings: nativeui.SupportAvailable,
				nativeui.CapabilityIAP: nativeui.SupportUnavailable,
			},
			Operations: map[nativeui.Capability][]string{
				nativeui.CapabilityDeviceInfo:  {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), string(deviceinfo.ReadThermal)},
				nativeui.CapabilityClipboard:   {sharing.ClipboardRead, sharing.ClipboardWrite},
				nativeui.CapabilitySharing:     {sharing.ShareText},
				nativeui.CapabilityOpenURL:     {links.OpenOperation},
				nativeui.CapabilityBrowser:     {"open"},
				nativeui.CapabilityAppSettings: {settings.OpenApp},
			},
		},
		func(c nativeui.Contract) {
			for cap, op := range map[nativeui.Capability]string{
				nativeui.CapabilityDeviceInfo: string(deviceinfo.ReadLocale), nativeui.CapabilityClipboard: sharing.ClipboardRead,
				nativeui.CapabilitySharing: sharing.ShareText, nativeui.CapabilityOpenURL: links.OpenOperation,
				nativeui.CapabilityBrowser: "open", nativeui.CapabilityAppSettings: settings.OpenApp,
			} {
				if got := c.OperationSupport(cap, op); got != nativeui.SupportAvailable {
					t.Fatalf("%s/%s support = %s", cap, op, got)
				}
			}
			mustErrIf(t, c.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadThermal)) != nativeui.SupportAvailable ||
				c.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveThermal) != nativeui.SupportUnavailable ||
				c.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles) != nativeui.SupportUnavailable ||
				c.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardReadImage) != nativeui.SupportUnavailable ||
				c.Capabilities[nativeui.CapabilityIAP] != nativeui.SupportUnavailable,
				"unexpected android contract: %+v", c)
		},
	)
}

type viewportServer struct {
	server *httptest.Server
	mu     sync.Mutex
	seen   []nativeui.Viewport
}

func newViewportServer(t *testing.T) *viewportServer {
	t.Helper()
	fixture := &viewportServer{}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		fixture.mu.Lock()
		fixture.seen = append(fixture.seen, request.Viewport)
		fixture.mu.Unlock()
		layout := "One column"
		if request.Viewport.IsExpanded() {
			layout = "Two columns"
		}
		return nativeui.Screen{Title: "Viewport", Text: layout}, nil
	}})
	mustErr(t, err)
	renderer, err := webview.New(app, mobileui.IOS)
	mustErr(t, err)
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	fixture.server = httptest.NewServer(routes)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (fixture *viewportServer) get(t *testing.T, path, cookie string) string {
	t.Helper()
	request, err := http.NewRequest("GET", fixture.server.URL+path, nil)
	mustErr(t, err)
	request.Header.Set("Accept", "text/html")
	if cookie != "" {
		request.AddCookie(&http.Cookie{Name: "gfw_viewport", Value: cookie})
	}
	response, err := http.DefaultClient.Do(request)
	mustErr(t, err)
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	mustErrIf(t, response.StatusCode != http.StatusOK, "GET %s: %d %s", path, response.StatusCode, body)
	return string(body)
}

func (fixture *viewportServer) command(t *testing.T, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Version = nativeui.ProtocolVersion
	encoded, _ := json.Marshal(command)
	request, err := http.NewRequest("POST", fixture.server.URL+webview.ActionPath, strings.NewReader(string(encoded)))
	mustErr(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GoFastr-Mobile-Protocol", "1")
	response, err := http.DefaultClient.Do(request)
	mustErr(t, err)
	defer response.Body.Close()
	var reply nativeui.Reply
	mustErr(t, json.NewDecoder(response.Body).Decode(&reply))
	return reply
}

func TestWebViewServerRenderUsesTheViewportCookie(t *testing.T) {
	fixture := newViewportServer(t)
	if page := fixture.get(t, "/", ""); !strings.Contains(page, "One column") {
		t.Fatal("a page without a viewport cookie is not laid out for the default size")
	}
	if page := fixture.get(t, "/", "1180x820x2xtablet"); !strings.Contains(page, "Two columns") {
		t.Fatal("the viewport cookie did not reach the server render")
	}
	fixture.mu.Lock()
	last := fixture.seen[len(fixture.seen)-1]
	fixture.mu.Unlock()
	mustErrIf(t, last.Width != 1180 || last.Height != 820 || last.Scale != 2 || last.DeviceClass != nativeui.DeviceClassTablet || last.Orientation != nativeui.OrientationLandscape,
		"server render viewport = %+v", last)
	if page := fixture.get(t, "/", "1200x800x2xdesktopx28x78x0"); !strings.Contains(page, "Two columns") {
		t.Fatal("the viewport cookie with titlebar insets did not reach the server render")
	}
	fixture.mu.Lock()
	last = fixture.seen[len(fixture.seen)-1]
	fixture.mu.Unlock()
	mustErrIf(t, last.Titlebar != (nativeui.TitlebarInsets{Height: 28, Leading: 78}), "server render titlebar = %+v", last.Titlebar)
	for _, malformed := range []string{"1180x820", "wide", "1180x820x2xwatch", "99999x820x2xtablet", "1180x820x9xtablet", "-5x820x2xphone", "0x0x1xphone", "1200x800x2xdesktopx300x78x0", "1200x800x2xdesktopx-1x78x0"} {
		if page := fixture.get(t, "/", malformed); !strings.Contains(page, "One column") {
			t.Fatalf("malformed cookie %q changed the layout", malformed)
		}
	}
}

func TestWebViewActionEndpointAcceptsViewportCommands(t *testing.T) {
	fixture := newViewportServer(t)
	hello := fixture.command(t, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityViewport: nativeui.SupportAvailable,
		},
		Viewport: &nativeui.Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: nativeui.DeviceClassPhone}}})
	mustErrIf(t, hello.Error != nil || hello.Contract == nil || hello.Contract.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable, "hello: %+v", hello)
	opened := fixture.command(t, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	mustErrIf(t, opened.Error != nil || opened.Screen == nil || opened.Screen.Text != "One column", "open: %+v", opened)
	if reply := fixture.command(t, nativeui.Command{Kind: "viewport", Connection: hello.Connection, Viewport: &nativeui.Viewport{Width: 1180, Height: 820, Scale: 3, DeviceClass: nativeui.DeviceClassTablet}}); reply.Error != nil {
		t.Fatalf("viewport: %+v", reply.Error)
	}
	refreshed := fixture.command(t, nativeui.Command{Kind: "viewport", Connection: hello.Connection, Instance: opened.Instance})
	mustErrIf(t, refreshed.Error != nil || refreshed.Screen == nil || refreshed.Screen.Text != "Two columns", "viewport refresh: %+v", refreshed)
}

func TestWebViewServesTheViewportAdapter(t *testing.T) {
	fixture := newViewportServer(t)
	source := fixture.get(t, "/__gofastr/runtime/gfm-webview-viewport.js", "")
	mustErrIf(t, !strings.Contains(source, "__gofastr_viewport") || !strings.Contains(source, "gfw_viewport") || !strings.Contains(source, "orientationchange"),
		"the viewport adapter was not served by the host")
	for _, forbidden := range []string{"innerHTML", "fetch(", "history.", "location."} {
		mustErrIf(t, strings.Contains(source, forbidden), "the viewport adapter contains %q", forbidden)
	}
	main := fixture.get(t, "/__gofastr/runtime/gfm-webview.js", "")
	mustErrIf(t, !strings.Contains(main, "viewport/v1") || !strings.Contains(main, "'viewport'"), "the renderer does not advertise or report viewport/v1")
}
