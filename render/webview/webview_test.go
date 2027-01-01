package webview_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

type fixture struct {
	renderer *webview.Renderer
	server   *httptest.Server
	last     nativeui.Request
	calls    int
}

func newFixture(t *testing.T, platform mobileui.Platform) *fixture {
	t.Helper()
	fixture := &fixture{}
	definitions, err := nativeui.New("/items",
		nativeui.Route{Path: "/items", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Shared items", Prompt: "One definition", LargeTitle: true,
				Actions: []nativeui.Action{{ID: "new", Label: "New item", Icon: nativeui.IconCompose}, {ID: "about", Label: "About", Leading: true, Icon: nativeui.IconInfo}},
				List: &nativeui.List{Header: "Items", Footer: "Local data", SearchKey: "query", SearchPlaceholder: "Find an item", Refreshable: true,
					Rows: []nativeui.Row{{Title: "Item <one>", Subtitle: request.Values["query"], Destination: "/items/42"}}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"new": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/items/new"}}, nil
			},
			"about": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/about"}}, nil
			},
		}},
		nativeui.Route{Path: "/items/new", Screen: editor, Actions: fixture.actions()},
		nativeui.Route{Path: "/items/{id}", Screen: editor, Actions: fixture.actions()},
		nativeui.Route{Path: "/numbers", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Numbers", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "offset", Label: "Offset", Kind: "number", Value: "0.50", Number: &nativeui.NumberRange{Min: -1, Max: 1}},
					{Key: "fixed", Label: "Fixed", Kind: "number", Value: "0", Disabled: true, Number: &nativeui.NumberRange{}},
				}}}, nil
		}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			fixture.last, fixture.calls = request, fixture.calls+1
			return nativeui.Result{Announcement: "Offset saved"}, nil
		}}},
		nativeui.Route{Path: "/grid", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Grid", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
				List: &nativeui.List{Grid: &nativeui.GridLayout{Columns: 2},
					Rows: []nativeui.Row{{ID: "first", Title: "First tile", Destination: "/items/42"}}}}, nil
		}, Actions: fixture.actions()},
		nativeui.Route{Path: "/rich-text", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Notice", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
				RichText: nativeui.RichText{
					{Text: "Hours ", Bold: true},
					{Text: "changed", Bold: true},
					{Text: "\n<script>literal()</script>"},
				}}, nil
		}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			fixture.last, fixture.calls = request, fixture.calls+1
			return nativeui.Result{Announcement: "Notice updated"}, nil
		}}},
		nativeui.Route{Path: "/ordered", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Ordered items", List: &nativeui.List{ReorderAction: "move", Rows: []nativeui.Row{
				{ID: "a", Title: "First", Destination: "/items/a"}, {ID: "b", Title: "Second", Destination: "/items/b"},
			}}}, nil
		}, Actions: map[string]nativeui.Handle{"move": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			fixture.calls++
			return nativeui.Result{}, nil
		}}},
		nativeui.Route{Path: "/masked", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Masked input", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "sample", Label: "Sample", Kind: nativeui.FieldSecureText, Required: true},
					{Key: "note", Label: "Note", Kind: "text"},
				}}}, nil
		}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			fixture.last, fixture.calls = request, fixture.calls+1
			if request.Values["sample"] != "blue kite" {
				return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Check sample.", Fields: map[string]string{"sample": "Type blue kite."}}
			}
			return nativeui.Result{Announcement: "Accepted"}, nil
		}}},
		nativeui.Route{Path: "/about", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "About shared screens", Text: "Text <not HTML>\nSecond paragraph", Actions: []nativeui.Action{{ID: "close", Label: "Close", Primary: true}}}, nil
		}, Actions: map[string]nativeui.Handle{"close": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "dismiss"}}, nil
		}}},
	)
	mustErr(t, err)
	fixture.renderer, err = webview.New(definitions, platform)
	mustErr(t, err)
	router := router.New()
	router.Post(webview.ActionPath, fixture.renderer.Actions())
	fixture.renderer.UIHost().Mount(router)
	fixture.server = httptest.NewServer(router)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func editor(context.Context, nativeui.Request) (nativeui.Screen, error) {
	return nativeui.Screen{Title: "Edit item", Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true}, {ID: "share", Label: "Share", Icon: nativeui.IconShare}},
		Form: &nativeui.Form{Status: "Saved fields", Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Style: "title", Value: `"<saved>`},
			{Key: "body", Label: "Body", Kind: "multiline", Value: "</textarea><script>unsafe()</script>"}}, Draft: &nativeui.Draft{Key: "item-draft", Discard: "Discard draft"}}}, nil
}

func (fixture *fixture) actions() map[string]nativeui.Handle {
	return map[string]nativeui.Handle{
		"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			fixture.last, fixture.calls = request, fixture.calls+1
			if strings.TrimSpace(request.Values["title"]) == "" {
				return nativeui.Result{}, fmt.Errorf("service save: %w", &nativeui.ActionError{Code: "validation", Message: "Give the item a title.", Fields: map[string]string{"title": "Required"}, Err: errors.New("original service validation")})
			}
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}, ClearDraft: true, Haptic: "success", Announcement: "Item saved"}, nil
		},
		"share": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Share: request.Values["title"] + "\n" + request.Values["body"]}, nil
		},
	}
}

func (fixture *fixture) request(t *testing.T, method, path, contentType, accept, body string) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(method, fixture.server.URL+path, strings.NewReader(body))
	mustErr(t, err)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Accept", accept)
	if accept == "partial" {
		request.Header.Set("X-Gofastr-Navigate", "1")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	mustErr(t, err)
	defer response.Body.Close()
	encoded, err := io.ReadAll(response.Body)
	mustErr(t, err)
	return response.StatusCode, response.Header, string(encoded)
}

func newTestMux(t *testing.T, root string, routes ...nativeui.Route) *http.ServeMux {
	t.Helper()
	app, err := nativeui.New(root, routes...)
	mustErr(t, err)
	renderer, err := webview.New(app, mobileui.IOS)
	mustErr(t, err)
	mux := http.NewServeMux()
	mux.Handle(webview.ActionPath, renderer.Actions())
	mux.Handle("/", renderer.UIHost())
	return mux
}

func requireContains(t *testing.T, label, body string, want ...string) {
	t.Helper()
	for _, s := range want {
		mustErrLogIf(t, !strings.Contains(body, s), "%s missing %q", label, s)
	}
}

func forbidContains(t *testing.T, label, body string, bad ...string) {
	t.Helper()
	for _, s := range bad {
		mustErrIf(t, strings.Contains(body, s), "%s unexpectedly contained %q", label, s)
	}
}

func (fixture *fixture) getOK(t *testing.T, path, accept string) string {
	t.Helper()
	status, _, body := fixture.request(t, "GET", path, "", accept, "")
	mustErrIf(t, status != http.StatusOK, "GET %s (%s): %d %s", path, accept, status, body)
	return body
}

func (fixture *fixture) postJSON(t *testing.T, payload string) (int, string) {
	t.Helper()
	status, _, body := fixture.request(t, "POST", webview.ActionPath, "application/json", "application/json", payload)
	return status, body
}

func TestWebViewRendersAndValidatesNumberFields(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	body := f.getOK(t, "/numbers", "text/html")
	requireContains(t, "numeric field markup", body, `name="offset"`, `type="text"`, `inputmode="decimal"`, `value="0.50"`, `name="fixed"`, `inputmode="numeric"`, `disabled`)
	if status, resp := f.postJSON(t, `{"route":"/numbers","action":"save","values":{"offset":"-1."}}`); status != http.StatusUnprocessableEntity || !strings.Contains(resp, `"code":"validation"`) || f.calls != 0 {
		t.Fatalf("invalid numeric POST: %d %s, calls=%d", status, resp, f.calls)
	}
	if status, resp := f.postJSON(t, `{"route":"/numbers","action":"save","values":{"offset":"-0.25"}}`); status != http.StatusOK || f.calls != 1 || f.last.Values["offset"] != "-0.25" {
		t.Fatalf("valid numeric POST: %d %s, calls=%d", status, resp, f.calls)
	}
}

func TestWebViewRendersGridAndAcceptsActions(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	requireContains(t, "grid GET", f.getOK(t, "/grid", "text/html"), `role="grid"`, `data-gfw-grid-columns="2"`, "First tile")
	if status, resp := f.postJSON(t, `{"route":"/grid","action":"save","values":{"title":"Item"}}`); status != http.StatusOK || f.calls != 1 {
		t.Fatalf("grid POST: %d %s, handler called %d times", status, resp, f.calls)
	}
}

func TestWebViewRendersRichTextSafelyWithCoalescedBoldRuns(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	body := f.getOK(t, "/rich-text", "text/html")
	requireContains(t, "rich text markup", body, `data-gfw-rich-text`, `<strong>Hours changed</strong>`, `&lt;script&gt;literal()&lt;/script&gt;`)
	forbidContains(t, "rich text markup", body, `<script>literal()</script>`)
	if status, resp := f.postJSON(t, `{"route":"/rich-text","action":"save","values":{}}`); status != http.StatusOK || f.calls != 1 {
		t.Fatalf("rich text POST: %d %s, calls=%d", status, resp, f.calls)
	}
}

func TestWebViewListRendersAccessibleReorderControlsAndDispatches(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	requireContains(t, "ordered list GET", f.getOK(t, "/ordered", "text/html"), `href="/items/a"`, "Move up", "Move down", `data-gfw-move-before="a"`, `data-gfw-move-after="b"`)
	if status, resp := f.postJSON(t, `{"route":"/ordered","action":"move","values":{"row":"b","moveBefore":"a"}}`); status != http.StatusOK || f.calls != 1 {
		t.Fatalf("ordered list move: %d %s, handler called %d times", status, resp, f.calls)
	}
}

func TestWebViewRendersSecureTextAndNeverRetainsPlaintextInHTML(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	requireContains(t, "secure text markup", f.getOK(t, "/masked", "text/html"),
		`type="password"`, `autocomplete="off"`, `spellcheck="false"`, `data-gfw-secure="true"`, `data-gfw-secure-toggle="sample"`, `aria-pressed="false"`, `aria-label="Show Sample"`)
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/masked"}, "action": {"save"}}.Encode()
	form := url.Values{"sample": {"wrong secret"}, "note": {"keep this note"}}
	if status, _, body := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode()); status != http.StatusUnprocessableEntity || !strings.Contains(body, `value="keep this note"`) || strings.Contains(body, "wrong secret") {
		t.Fatalf("secure text HTML validation fallback leaked secret or lost note: %d %s", status, body)
	}
	if status, resp := f.postJSON(t, `{"route":"/masked","action":"save","values":{"sample":"blue kite","note":"saved"}}`); status != http.StatusOK || f.last.Values["sample"] != "blue kite" {
		t.Fatalf("secure text POST: %d %s", status, resp)
	}
}

func TestSSROwnsGenericScreensAndPartialNavigation(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			f := newFixture(t, platform)
			requireContains(t, "SSR", f.getOK(t, "/?query=%3Cb%3E", "text/html"),
				"Shared items", `data-gfm-platform="`+string(platform)+`"`, `href="/items/42"`, `name="query"`, `value="&lt;b&gt;"`,
				"New item", "About", "Refresh", "Local data", "gfm-webview", "/__gofastr/runtime.js")
			markup := f.getOK(t, "/items/42", "partial")
			forbidContains(t, "partial", markup, "<!DOCTYPE", "<script>unsafe()")
			requireContains(t, "form", markup, `name="title"`, `name="body"`, `data-gfw-field="title"`, "Saved fields", "Discard draft",
				"&lt;/textarea&gt;&lt;script&gt;unsafe()&lt;/script&gt;", "data-hui-leave-guard", "Share")
			requireContains(t, "text screen", f.getOK(t, "/about", "text/html"), "Text &lt;not HTML&gt;", "Close")
		})
	}
}

func TestPublicActionBoundaryRetainsFieldsAndWireV1(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	status, body := f.postJSON(t, `{"route":"/items/42?source=list","action":"save","values":{"title":"Saved title","body":"Text <not HTML>"}}`)
	var response nativeui.Response
	if err := json.Unmarshal([]byte(body), &response); err != nil || status != http.StatusOK || response.Version != 1 || !response.ClearDraft || response.Navigation.Kind != "pop" || response.Haptic != "success" || response.Announcement != "Item saved" {
		t.Fatalf("wire response: %d %s %v", status, body, err)
	}
	if f.last.Params["id"] != "42" || f.last.Values["source"] != "list" || f.last.Values["body"] != "Text <not HTML>" {
		t.Fatalf("typed request lost fields or route params: %+v", f.last)
	}
	for _, action := range []string{"new", "about"} {
		status, body = f.postJSON(t, fmt.Sprintf(`{"route":"/items","action":%q,"values":{}}`, action))
		if err := json.Unmarshal([]byte(body), &response); err != nil || status != 200 || response.Screen == nil || response.Navigation == nil {
			t.Fatalf("navigation action: %d %s %v", status, body, err)
		}
	}
	if status, body = f.postJSON(t, `{"route":"/items/42","action":"save","values":{"title":"   ","body":"Still editing"}}`); status != http.StatusUnprocessableEntity || !strings.Contains(body, `"code":"validation"`) || !strings.Contains(body, `"title":"Required"`) || strings.Contains(body, "original service validation") {
		t.Fatalf("structured validation failure: %d %s", status, body)
	}
	form := url.Values{"title": {"   "}, "body": {"</textarea><script>draft</script>"}}
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/items/42"}, "action": {"save"}}.Encode()
	if status, _, body := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode()); status != 422 || !strings.Contains(body, `value="   "`) || !strings.Contains(body, "&lt;/textarea&gt;&lt;script&gt;draft&lt;/script&gt;") || !strings.Contains(body, "Give the item a title.") || !strings.Contains(body, `aria-invalid="true"`) {
		t.Fatalf("HTML fallback discarded editing buffer: %d %s", status, body)
	}
	form.Set("title", "Saved")
	if status, headers, body := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode()); status != http.StatusSeeOther || headers.Get("Location") != "/items" {
		t.Fatalf("native form navigation: %d %s %s", status, headers.Get("Location"), body)
	}
	shareEndpoint := webview.ActionPath + "?" + url.Values{"route": {"/items/42"}, "action": {"share"}}.Encode()
	if status, _, body := f.request(t, "POST", shareEndpoint, "application/x-www-form-urlencoded", "text/html", form.Encode()); status != http.StatusOK || !strings.Contains(body, "System sharing requires JavaScript") || !strings.Contains(body, `aria-label="Text to share"`) || !strings.Contains(body, "&lt;script&gt;draft&lt;/script&gt;") || !strings.Contains(body, `name="title"`) {
		t.Fatalf("share fallback lost the submitted text: %d %s", status, body)
	}
}

func TestActionWhitelistsAndBoundedRequests(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	for _, payload := range []string{
		`null`, `[]`, `{} {}`, `{"route":"/items","action":"new","values":{"title":42}}`,
		`{"route":"https://external.example/items","action":"save","values":{}}`,
		`{"route":"/items/42","action":"delete-all","values":{}}`,
		`{"route":"/items/42","action":"save","values":{},"privileged":true}`,
	} {
		if status, body := f.postJSON(t, payload); status != http.StatusBadRequest || f.calls != 0 {
			t.Errorf("unsafe request reached handler: %d %s", status, body)
		}
	}
	req := httptest.NewRequest("POST", webview.ActionPath, strings.NewReader(`{"route":"/items/42","action":"save","values":{"title":"valid"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://external.example")
	w := httptest.NewRecorder()
	f.renderer.Actions().ServeHTTP(w, req)
	mustErrIf(t, w.Code != http.StatusForbidden || f.calls != 0, "cross-origin action reached Go")
	w = httptest.NewRecorder()
	f.renderer.Actions().ServeHTTP(w, httptest.NewRequest("GET", webview.ActionPath, nil))
	mustErrIf(t, w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST", "action handler accepted GET")
	if status, _ := f.postJSON(t, strings.Repeat(" ", (8<<20)+1)); status != http.StatusRequestEntityTooLarge || f.calls != 0 {
		t.Fatal("oversized action reached Go")
	}
}

func TestRejectInvalidRendererConfiguration(t *testing.T) {
	if _, err := webview.New(nil, mobileui.IOS); err == nil {
		t.Fatal("accepted nil registry")
	}
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Home", Text: "Content"}, nil
	}})
	mustErr(t, err)
	if _, err := webview.New(app, "desktop"); err == nil {
		t.Fatal("accepted unsupported platform")
	}
}

func TestRendererAssetsTravelThroughTheUIHost(t *testing.T) {
	f := newFixture(t, mobileui.IOS)
	for _, tc := range []struct {
		path, accept string
		want, bad    []string
	}{
		{"/__gofastr/runtime/gfm-webview.js", "text/javascript",
			[]string{"gofastr:webview:draft:", "gofastr-history", "presentation/v1", "respond"},
			[]string{"location.href =", "history.pushState", "/notes"}},
		{"/__gofastr/runtime/gfm-webview-presentation.js", "text/javascript",
			[]string{".showModal()", "data-gfw-presentation", "data-gfw-choice", "data-gfw-option"},
			[]string{"innerHTML", "history.", "location.", "fetch(", "/notes", "window.confirm"}},
		{"/__gofastr/runtime/gfm-webview-files.js", "text/javascript",
			[]string{"data-gfw-file-input", "data-gfw-file-download", "URL.revokeObjectURL"},
			[]string{"innerHTML", "history.", "location.", "fetch(", "/notes", "showOpenFilePicker"}},
		{"/__gofastr/comp/gfm-webview.css", "text/css", []string{"gfw-field", "var(--color-text)"}, nil},
	} {
		src := f.getOK(t, tc.path, tc.accept)
		requireContains(t, tc.path, src, tc.want...)
		forbidContains(t, tc.path, src, tc.bad...)
	}
	if status, _, _ := f.request(t, "GET", "/__gofastr/runtime/gfm-webview-photos.js", "", "text/javascript", ""); status != 404 {
		t.Fatalf("an app without extensions must not ship a core photo adapter: %d", status)
	}
}

var (
	screenOpenTagRe = regexp.MustCompile(`<div\b[^>]*\bdata-gfw-screen\b[^>]*>`)
	htmlAttrRe      = regexp.MustCompile(`([a-zA-Z0-9:_-]+)(?:="([^"]*)")?`)
)

func extractScreenRootAttrs(t *testing.T, body string) map[string]string {
	t.Helper()
	tag := screenOpenTagRe.FindString(body)
	mustErrIf(t, tag == "", "missing <div data-gfw-screen ...> opening tag in response")
	attrs := map[string]string{}
	for _, match := range htmlAttrRe.FindAllStringSubmatch(strings.TrimSuffix(strings.TrimPrefix(tag, "<div"), ">"), -1) {
		attrs[match[1]] = html.UnescapeString(match[2])
	}
	return attrs
}

func parseVStyleMap(raw string) map[string]string {
	out := map[string]string{}
	for _, decl := range strings.Split(raw, ";") {
		if name, val, ok := strings.Cut(decl, ":"); ok {
			out[strings.TrimSpace(name)] = strings.TrimSpace(val)
		}
	}
	return out
}

func renderScreenForThemeTest(t *testing.T, theme *nativeui.ScreenTheme) (map[string]string, map[string]string, string) {
	t.Helper()
	mux := newTestMux(t, "/new", nativeui.Route{
		Path: "/new",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "New Task", Theme: theme, Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "title", Label: "Title", Kind: "text", Placeholder: "Task title"},
				{Key: "desc", Label: "Description", Kind: "multiline", Placeholder: "Add details"},
				{Key: "priority", Label: "Priority", Kind: "select", Value: "high", Options: []nativeui.Option{{Value: "high", Label: "High"}, {Value: "low", Label: "Low"}}},
			}}}, nil
		},
	})
	get := func(path string) string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		mustErrIf(t, rec.Code != 200, "GET %s status %d", path, rec.Code)
		return rec.Body.String()
	}
	attrs := extractScreenRootAttrs(t, get("/new"))
	return attrs, parseVStyleMap(attrs["data-gfw-vstyle"]), get("/__gofastr/comp/gfm-webview.css")
}

func TestThemedFormScreenAttributesAndStyles(t *testing.T) {
	checkVars := func(label string, got, want map[string]string) {
		t.Helper()
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s %s = %q, want %q (all: %v)", label, k, got[k], w, got)
			}
		}
	}
	attrs, vstyle, css := renderScreenForThemeTest(t, &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#0b0e14"), AccentHex: "#6366f1"})
	mustErrIf(t, attrs["data-gfw-themed"] != "true" || attrs["data-gfw-appearance"] != "dark", "dark attrs = %v", attrs)
	checkVars("dark theme", vstyle, map[string]string{
		"--gfw-screen-bg": "#0b0e14", "--color-bg": "#0b0e14", "--gfm-bg": "#0b0e14",
		"--gfw-input-surface": "#1f2127", "--color-surface": "#1f2127",
		"--gfw-input-border": "#32353a", "--color-border": "#32353a",
		"--gfw-accent": "#6366f1", "--color-primary": "#6366f1", "--gfm-accent": "#6366f1",
		"--gfw-composer-send-fg": "#ffffff",
	})
	mustErrLogIf(t, vstyle["--gfw-input-surface"] == "#0b0e14" || vstyle["--gfw-input-border"] == "#0b0e14", "adjustHexBrightness must not be a no-op: %v", vstyle)
	lightAttrs, lightStyle, _ := renderScreenForThemeTest(t, &nativeui.ScreenTheme{Appearance: "light", Background: nativeui.Solid("#ffffff"), AccentHex: "#0a84ff"})
	mustErrIf(t, lightAttrs["data-gfw-themed"] != "true" || lightAttrs["data-gfw-appearance"] != "light", "light attrs = %v", lightAttrs)
	checkVars("light theme", lightStyle, map[string]string{"--gfw-input-surface": "#f7f7f7", "--gfw-input-border": "#d1d1d1", "--gfw-composer-send-fg": "#111827"})
	for _, tc := range []struct{ hex, want string }{
		{"#0b0e14", "dark"}, {"#7e7e7e", "dark"}, {"#808080", "light"},
		{"#0000ff", "dark"}, {"#00b400", "light"}, {"#ffffff", "light"},
	} {
		if inferred, _, _ := renderScreenForThemeTest(t, &nativeui.ScreenTheme{Background: nativeui.Solid(tc.hex)}); inferred["data-gfw-appearance"] != tc.want {
			t.Errorf("inferred appearance for %s = %q, want %q", tc.hex, inferred["data-gfw-appearance"], tc.want)
		}
	}
	overrideAttrs, overrideStyle, _ := renderScreenForThemeTest(t, &nativeui.ScreenTheme{Appearance: "light", Background: nativeui.Solid("#0b0e14")})
	mustErrLogIf(t, overrideAttrs["data-gfw-appearance"] != "light" || overrideStyle["--gfw-input-surface"] != "#0b0e13" || overrideStyle["--gfw-input-border"] != "#090b10",
		"explicit light override: attrs=%v style=%v", overrideAttrs, overrideStyle)
	nilAttrs, _, _ := renderScreenForThemeTest(t, nil)
	for _, forbidden := range []string{"data-gfw-themed", "data-gfw-appearance", "data-gfw-vstyle"} {
		if _, exists := nilAttrs[forbidden]; exists {
			t.Errorf("nil theme unexpectedly emitted %s=%q", forbidden, nilAttrs[forbidden])
		}
	}
	rgbaAttrs, rgbaStyle, _ := renderScreenForThemeTest(t, &nativeui.ScreenTheme{Background: nativeui.Solid("#0b0e14cc"), AccentHex: "#1d4ed8"})
	if rgbaAttrs["data-gfw-appearance"] != "dark" {
		t.Errorf("8-digit dark appearance = %q, want dark", rgbaAttrs["data-gfw-appearance"])
	}
	checkVars("8-digit", rgbaStyle, map[string]string{"--color-bg": "#0b0e14cc", "--gfw-input-surface": "#1f2127", "--gfw-input-border": "#32353a", "--gfw-composer-send-fg": "#ffffff"})
	requireContains(t, "served webview.css", strings.ReplaceAll(css, " ", ""), `[data-gfw-screen][data-gfw-appearance="dark"]`, `color-scheme:dark`, `--color-danger:#f87171`,
		`[data-gfw-screen].gfw-input:focus-visible`, `[data-gfw-screen].gfw-input::placeholder`,
		`color:var(--gfw-composer-send-fg,#fff)`, `[data-gfw-screen].gfw-combobox-listbox`,
		`[data-gfm-platform="macos"].gfw-tabs{top:0;bottom:0;inset-inline:0auto;width:13.5rem;flex-direction:column;gap:2px;padding:calc(12px+var(--gfw-titlebar-height,0px))10px12px;`)
}

func TestComboboxSSRMarkupAndSubmission(t *testing.T) {
	var savedProject string
	mux := newTestMux(t, "/issue", nativeui.Route{
		Path: "/issue",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Edit Issue",
				Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "project", Label: "Project", Placeholder: "Search projects…", Kind: nativeui.FieldCombobox, Value: "alpha",
						Options: []nativeui.Option{{Value: "alpha", Label: "Alpha <Core>"}, {Value: "beta", Label: "Beta Launch"}, {Value: "old", Label: "Archived", Disabled: true}}},
					{Key: "owner", Label: "Owner", Kind: nativeui.FieldCombobox, Required: true, Value: "alice",
						Options: []nativeui.Option{{Value: "alice", Label: "Alice"}, {Value: "bob", Label: "Bob"}}},
					{Key: "milestone", Label: "Milestone", Kind: nativeui.FieldCombobox, Options: []nativeui.Option{{Value: "q1", Label: "Q1 Release"}}},
					{Key: "locked", Label: "Locked", Kind: nativeui.FieldCombobox, Disabled: true, Value: "prod", Options: []nativeui.Option{{Value: "prod", Label: "Production"}}},
				}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"save": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			savedProject = req.Values["project"]
			return nativeui.Result{Announcement: "Saved " + savedProject}, nil
		}},
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/issue", nil))
	mustErrIf(t, rec.Code != 200, "GET /issue status = %d", rec.Code)
	body := rec.Body.String()
	findTag := func(src, tag, attr string) string {
		t.Helper()
		if match := regexp.MustCompile(`<` + tag + `\b[^>]*` + regexp.QuoteMeta(attr) + `[^>]*>`).FindString(src); match != "" {
			return match
		}
		t.Fatalf("missing <%s> containing %q", tag, attr)
		return ""
	}
	projectInput := findTag(body, "input", `data-gfw-combobox-input="project"`)
	requireContains(t, "visible project combobox input", projectInput, `role="combobox"`, `aria-autocomplete="list"`, `aria-expanded="false"`, `aria-controls="gfw-field-0-listbox"`, `value="Alpha &lt;Core&gt;"`)
	forbidContains(t, "visible project combobox input", projectInput, `value="alpha"`)
	requireContains(t, "hidden project combobox input", findTag(body, "input", `name="project"`), `type="hidden"`, `data-gfw-combobox-value="true"`, `value="alpha"`)
	requireContains(t, "disabled combobox visible input", findTag(body, "input", `data-gfw-combobox-input="locked"`), "disabled")
	requireContains(t, "disabled combobox hidden input", findTag(body, "input", `name="locked"`), `data-gfw-combobox-value="true"`, "disabled")
	requireContains(t, "disabled combobox clear button", findTag(body, "button", `data-gfw-combobox-clear="locked"`), "hidden", "disabled")
	forbidContains(t, "non-empty optional clear button", findTag(body, "button", `data-gfw-combobox-clear="project"`), "hidden")
	requireContains(t, "empty optional clear button", findTag(body, "button", `data-gfw-combobox-clear="milestone"`), "hidden")
	forbidContains(t, "required combobox", body, `data-gfw-combobox-clear="owner"`)
	alphaMatch := regexp.MustCompile(`<li\b[^>]*data-gfw-value="alpha"[^>]*>([^<]*)</li>`).FindStringSubmatch(body)
	mustErrIf(t, len(alphaMatch) != 2 || alphaMatch[1] != "Alpha &lt;Core&gt;", "alpha option <li> inner text = %q, want escaped \"Alpha &lt;Core&gt;\"", alphaMatch)
	requireContains(t, "alpha option <li>", alphaMatch[0], `role="option"`, `aria-selected="true"`)
	requireContains(t, "disabled option <li>", findTag(body, "li", `data-gfw-value="old"`), `role="option"`, `aria-disabled="true"`)
	requireContains(t, "combobox live status span", findTag(body, "span", `data-gfw-combobox-status=""`), `role="status"`, `aria-live="polite"`)
	requireContains(t, "combobox SSR markup", body, `role="listbox"`, `No matches`)
	postForm := func(vals url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", webview.ActionPath+"?route=%2Fissue&action=save", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, req)
		return r
	}
	if r := postForm(url.Values{"project": {"beta"}, "owner": {"bob"}}); r.Code != 200 || savedProject != "beta" {
		t.Fatalf("valid combobox POST failed: status=%d saved=%q", r.Code, savedProject)
	}
	badRec := postForm(url.Values{"project": {"bogus"}, "owner": {"bob"}})
	badBody := badRec.Body.String()
	mustErrIf(t, badRec.Code != 422 || !strings.Contains(badBody, "Choose an available option."), "invalid combobox POST = %d, body missing validation error", badRec.Code)
	requireContains(t, "error state visible combobox input", findTag(badBody, "input", `data-gfw-combobox-input="project"`), `aria-invalid="true"`, `aria-describedby="gfw-field-0-error"`)
}

func newCollectionsFixture(t *testing.T, platform mobileui.Platform) *fixture {
	t.Helper()
	f := &fixture{}
	record := func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		f.last, f.calls = req, f.calls+1
		return nativeui.Result{Announcement: "Updated"}, nil
	}
	app, err := nativeui.New("/table",
		nativeui.Route{Path: "/table", Actions: map[string]nativeui.Handle{"save": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Stock <script>alert(1)</script>", Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true}},
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{
						{ID: "name", Label: "Item <b>", Sort: nativeui.TableSortText},
						{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
						{ID: "unit", Label: "Unit <i>"},
					},
					Order: nativeui.TableOrder{Column: "count", Descending: true},
					Rows: []nativeui.TableRow{
						{ID: "boxes", Cells: []string{"Boxes <script>", "10", "packs"}, Destination: "/detail/boxes"},
						{ID: "tape", Cells: []string{"Tape", "2", "rolls"}, Destination: "/detail/tape"},
						{ID: "locked", Cells: []string{"Locked", "5", "units"}, Destination: "/detail/locked", Disabled: true},
					},
					Selection: &nativeui.Selection{Key: "stock", Selected: []string{"tape"}},
				},
			}, nil
		}},
		nativeui.Route{Path: "/table-empty", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Empty stock", Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "name", Label: "Item", Sort: nativeui.TableSortText}}, Empty: "Nothing in <stock>",
			}}, nil
		}},
		nativeui.Route{Path: "/grid", Actions: map[string]nativeui.Handle{"pick": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Tiles", Actions: []nativeui.Action{{ID: "pick", Label: "Apply", Commit: true}},
				List: &nativeui.List{
					Header: "Media <grid>", Grid: &nativeui.GridLayout{Columns: 4},
					Selection: &nativeui.Selection{Key: "tiles", Maximum: 2, Selected: []string{"first"}},
					Rows: []nativeui.Row{
						{ID: "first", Title: "Alpha <img src=x>", Subtitle: "Sub <b>1</b>", Metadata: "Badge <1>", Icon: nativeui.IconPhoto, Destination: "/detail/first"},
						{ID: "second", Title: "Beta", Subtitle: "Sub 2", Destination: "/detail/second"},
						{ID: "locked", Title: "Locked tile", Subtitle: "Disabled", Destination: "/detail/locked", Disabled: true},
					},
				},
			}, nil
		}},
		nativeui.Route{Path: "/sections", Actions: map[string]nativeui.Handle{"bulk": record, "done": record}, Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Tasks", Values: req.Values, Actions: []nativeui.Action{{ID: "bulk", Label: "Archive", Commit: true}},
				List: &nativeui.List{
					Header: "Board", SearchKey: "q", Paging: &nativeui.Paging{Key: "page", Next: "2", Label: "Load more tasks"},
					Selection: &nativeui.Selection{Key: "selected", Maximum: 2, Selected: []string{"b"}},
					Sections: []nativeui.ListSection{
						{ID: "primary", Header: "To do <urgent>", Rows: []nativeui.Row{{ID: "a", Title: "Task <script>a</script>", Destination: "/detail/a", TrailingActions: []nativeui.RowAction{{ID: "done", Label: "Mark done"}}}}},
						{ID: "empty", Header: "Should not render"},
						{ID: "secondary", Header: "Done", Rows: []nativeui.Row{{ID: "b", Title: "Task b", Destination: "/detail/b"}, {ID: "c", Title: "Task c", Destination: "/detail/c", Disabled: true}}},
					},
				},
			}, nil
		}},
		nativeui.Route{Path: "/sections-empty", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Empty sections", List: &nativeui.List{
				Empty: "All sections empty <ok>", Sections: []nativeui.ListSection{{ID: "one", Header: "First"}, {ID: "two", Header: "Second"}},
			}}, nil
		}},
		nativeui.Route{Path: "/reorder", Actions: map[string]nativeui.Handle{"move": record}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Steps", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
				List: &nativeui.List{ReorderAction: "move", Rows: []nativeui.Row{
					{ID: "plan", Title: "Plan <1>", Destination: "/detail/plan"}, {ID: "pack", Title: "Pack", Destination: "/detail/pack"},
					{ID: "meet", Title: "Meet", Destination: "/detail/meet"}, {ID: "archived", Title: "Archived", Disabled: true},
				}},
			}, nil
		}},
		nativeui.Route{Path: "/detail/{id}", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail " + req.Params["id"], Text: "Item detail"}, nil
		}},
	)
	mustErr(t, err)
	f.renderer, err = webview.New(app, platform)
	mustErr(t, err)
	routes := router.New()
	routes.Post(webview.ActionPath, f.renderer.Actions())
	f.renderer.UIHost().Mount(routes)
	f.server = httptest.NewServer(routes)
	t.Cleanup(f.server.Close)
	return f
}

func TestWebViewTableMarkupEscapingAndSelectionBoundary(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	body := f.getOK(t, "/table", "partial")
	requireContains(t, "table markup", body, `<table`, `<thead>`, `<tbody>`, `<th`, `scope="col"`, `data-gfw-table-col="name"`, `aria-sort="none"`, `data-gfw-table-sort="name"`,
		`data-gfw-table-col="count"`, `aria-sort="descending"`, `data-gfw-table-sort="count"`,
		`data-gfw-table-col="unit"`, `Unit &lt;i&gt;`, `Item &lt;b&gt;`, `Boxes &lt;script&gt;`,
		`data-gfw-table-row="boxes"`, `data-gfw-table-open="boxes"`, `href="/detail/boxes"`,
		`data-gfw-table-row="tape"`, `aria-selected="true"`, `data-gfw-table-select="tape"`,
		`data-gfw-table-row="locked"`, `aria-disabled="true"`, `data-gfw-disabled="true"`)
	forbidContains(t, "table markup", body, "<script>alert(1)", "Boxes <script>", `data-gfw-table-sort="unit"`, `href="/detail/locked"`)
	mustErrIf(t, strings.Index(body, `data-gfw-table-row="boxes"`) > strings.Index(body, `data-gfw-table-row="locked"`) ||
		strings.Index(body, `data-gfw-table-row="locked"`) > strings.Index(body, `data-gfw-table-row="tape"`),
		"table rows did not follow initial descending count order (boxes=10, locked=5, tape=2)")
	emptyBody := f.getOK(t, "/table-empty", "partial")
	requireContains(t, "empty table", emptyBody, `data-gfw-table-empty`, `Nothing in &lt;stock&gt;`)
	forbidContains(t, "empty table", emptyBody, "Nothing in <stock>")
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/table"}, "action": {"save"}}.Encode()
	if status, _, resp := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", url.Values{"_gfw_selection": {"boxes"}}.Encode()); status != http.StatusOK || f.calls != 1 || f.last.Values["stock"] != `["boxes"]` {
		t.Fatalf("table form selection: %d %s %+v", status, resp, f.last)
	}
	if status, resp := f.postJSON(t, `{"route":"/table","action":"save","values":{"stock":"[\"locked\"]"}}`); status != http.StatusUnprocessableEntity || f.calls != 1 {
		t.Fatalf("disabled table row admitted: %d %s", status, resp)
	}
}

func TestWebViewGridMarkupEscapingAndSelection(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.Android)
	body := f.getOK(t, "/grid", "partial")
	requireContains(t, "grid markup", body, `role="grid"`, `data-gfw-grid`, `data-gfw-grid-columns="4"`, `--gfw-grid-columns: 4`,
		`role="row"`, `role="gridcell"`, `data-gfw-grid-tile="first"`, `aria-selected="true"`,
		`data-gfw-grid-tile="second"`, `aria-selected="false"`,
		`data-gfw-grid-tile="locked"`, `aria-disabled="true"`, `data-gfw-disabled="true"`,
		`Media &lt;grid&gt;`, `Alpha &lt;img src=x&gt;`, `Sub &lt;b&gt;1&lt;/b&gt;`, `Badge &lt;1&gt;`,
		`data-gfw-file-icon="photo"`, `href="/detail/first"`)
	forbidContains(t, "grid markup", body, "<img src=x>", "<b>1</b>", `href="/detail/locked"`)
	if status, resp := f.postJSON(t, `{"route":"/grid","action":"pick","values":{"tiles":"[\"first\",\"second\"]"}}`); status != http.StatusOK || f.calls != 1 || f.last.Values["tiles"] != `["first","second"]` {
		t.Fatalf("valid grid selection: %d %s", status, resp)
	}
	if status, resp := f.postJSON(t, `{"route":"/grid","action":"pick","values":{"tiles":"[\"locked\"]"}}`); status != http.StatusUnprocessableEntity || f.calls != 1 {
		t.Fatalf("disabled grid tile admitted: %d %s", status, resp)
	}
}

func TestWebViewSectionedListOmitsEmptySectionsAndEscapes(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	body := f.getOK(t, "/sections?q=task&page=1", "partial")
	requireContains(t, "sectioned list", body, `data-gfw-section="primary"`, `role="heading"`, `aria-level="3"`, `To do &lt;urgent&gt;`,
		`Task &lt;script&gt;a&lt;/script&gt;`, `data-gfw-row-action="done"`,
		`data-gfw-section="secondary"`, `>Done</h3>`,
		`data-gfw-select="b"`, `data-gfw-row="c"`, `data-gfw-disabled="true"`,
		`data-gfw-search`, `data-gfw-load-more`, `page=2`)
	_, content, hasContent := strings.Cut(body, `data-gfw-collection-content=""`)
	mustErrIf(t, !hasContent, "sectioned list missing collection content container")
	forbidContains(t, "sectioned list", body, `data-gfw-section="empty"`, "<script>a</script>")
	forbidContains(t, "sectioned list content", content, "Should not render")
	mustErrIf(t, strings.Index(body, `data-gfw-section="primary"`) > strings.Index(body, `data-gfw-section="secondary"`), "sections did not stay in declared order")
	emptyBody := f.getOK(t, "/sections-empty", "partial")
	requireContains(t, "empty sections", emptyBody, `All sections empty &lt;ok&gt;`)
	forbidContains(t, "empty sections", emptyBody, `data-gfw-section=`)
}

func TestWebViewListReorderControlsBoundariesAndPayloads(t *testing.T) {
	f := newCollectionsFixture(t, mobileui.IOS)
	body := f.getOK(t, "/reorder", "partial")
	requireContains(t, "reorder list", body, `Reorder Plan &lt;1&gt;`, `data-gfw-reorder="up"`, `data-gfw-reorder="down"`, `data-gfw-move-after="pack"`, `data-gfw-move-before="plan"`,
		`data-gfw-move-after="meet"`, `data-gfw-move-before="pack"`, `Move up`, `Move down`)
	forbidContains(t, "reorder list", body, `data-gfw-row-id="archived"`, `moveAfter=archived`, `data-gfw-move-after="archived"`)
	postMove := func(key, target string, wantCalls int) {
		t.Helper()
		endpoint := webview.ActionPath + "?" + url.Values{"route": {"/reorder"}, "action": {"move"}, "row": {"pack"}, key: {target}}.Encode()
		other := "moveAfter"
		if key == "moveAfter" {
			other = "moveBefore"
		}
		if status, _, resp := f.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", ""); status != http.StatusOK || f.calls != wantCalls || f.last.Values["row"] != "pack" || f.last.Values[key] != target || f.last.Values[other] != "" {
			t.Fatalf("form %s: %d %s %+v", key, status, resp, f.last)
		}
	}
	postMove("moveBefore", "plan", 1)
	postMove("moveAfter", "meet", 2)
	if status, resp := f.postJSON(t, `{"route":"/reorder","action":"move","values":{"row":"meet","moveAfter":"archived"}}`); status != http.StatusConflict || f.calls != 2 {
		t.Fatalf("move across disabled row admitted: %d %s", status, resp)
	}
}

func TestWebViewCapabilityAdmissionAndGalleryCollectionsRoutes(t *testing.T) {
	galleryApp, err := gallery.New()
	mustErr(t, err)
	renderer, err := webview.New(galleryApp, mobileui.IOS)
	mustErr(t, err)
	routes := router.New()
	routes.Post(webview.ActionPath, renderer.Actions())
	renderer.UIHost().Mount(routes)
	server := httptest.NewServer(routes)
	t.Cleanup(server.Close)
	postProtocol := func(cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		payload, err := json.Marshal(cmd)
		mustErr(t, err)
		req, err := http.NewRequest(http.MethodPost, server.URL+webview.ActionPath, strings.NewReader(string(payload)))
		mustErr(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-GoFastr-Mobile-Protocol", "1")
		res, err := http.DefaultClient.Do(req)
		mustErr(t, err)
		defer res.Body.Close()
		var reply nativeui.Reply
		mustErr(t, json.NewDecoder(res.Body).Decode(&reply))
		return reply
	}
	hello := postProtocol(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityTable: nativeui.SupportAvailable, nativeui.CapabilityGrid: nativeui.SupportAvailable,
			nativeui.CapabilitySectionedList: nativeui.SupportAvailable, nativeui.CapabilityListReorder: nativeui.SupportAvailable,
		},
	}})
	mustErrIf(t, hello.Error != nil || hello.Contract == nil, "webview hello failed: %+v", hello)
	for _, cap := range []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder} {
		if hello.Contract.Capabilities[cap] != nativeui.SupportAvailable {
			t.Errorf("webview contract did not admit %s: %+v", cap, hello.Contract.Capabilities)
		}
	}
	for _, tc := range []struct {
		route string
		ok    func(*nativeui.Screen) bool
	}{
		{"/gallery/table", func(s *nativeui.Screen) bool { return s.Table != nil }},
		{"/lists/grid", func(s *nativeui.Screen) bool { return s.List != nil && s.List.Grid != nil }},
		{"/lists/sections", func(s *nativeui.Screen) bool { return s.List != nil && len(s.List.Sections) > 0 }},
	} {
		if r := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: tc.route}); r.Error != nil || r.Screen == nil || !tc.ok(r.Screen) {
			t.Fatalf("open %s: %+v", tc.route, r)
		}
	}
	reorderOpen := postProtocol(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/lists/reorder"})
	mustErrIf(t, reorderOpen.Error != nil || reorderOpen.Screen == nil || reorderOpen.Screen.List == nil || reorderOpen.Screen.List.ReorderAction != "move",
		"open /lists/reorder: %+v", reorderOpen)
	if r := postProtocol(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: reorderOpen.Instance, RequestID: "move-1", Action: "move", Values: map[string]string{"row": "pack", "moveBefore": "plan"}}); r.Error != nil {
		t.Fatalf("reorder action on webview: %+v", r)
	}
	if r := postProtocol(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: reorderOpen.Instance, RequestID: "move-1"}); r.Error != nil || r.Response == nil || r.Response.Announcement == "" {
		t.Fatalf("reorder complete on webview: %+v", r)
	}
	for route, marker := range map[string]string{
		"/gallery/table": `data-gfw-table`, "/lists/sections": `data-gfw-section="todo"`,
		"/lists/reorder": `data-gfw-reorder="up"`, "/lists/grid": `data-gfw-list`,
	} {
		req, _ := http.NewRequest(http.MethodGet, server.URL+route, nil)
		req.Header.Set("X-Gofastr-Navigate", "1")
		res, err := http.DefaultClient.Do(req)
		mustErr(t, err)
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		mustErrLogIf(t, res.StatusCode != http.StatusOK || !strings.Contains(string(raw), marker), "SSR GET %s: status=%d, missing %q", route, res.StatusCode, marker)
	}
}

func newComponentsFixture(t *testing.T, platform mobileui.Platform) *fixture {
	t.Helper()
	fixture := &fixture{}
	tabs := []nativeui.Tab{{ID: "records", Label: "Records", Route: "/records", Icon: nativeui.IconCompose}, {ID: "files", Label: "Files", Route: "/files", Icon: nativeui.IconInfo}}
	handler := func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		fixture.last, fixture.calls = request, fixture.calls+1
		return nativeui.Result{Announcement: "Applied"}, nil
	}
	definitions, err := nativeui.New("/records",
		nativeui.Route{Path: "/records", Actions: map[string]nativeui.Handle{"new": handler, "about": handler, "files": handler, "behaviors": handler, "undo": handler, "bulk": handler, "pin": handler, "trash": handler}, Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Records", LargeTitle: true, Tabs: tabs, ActiveTab: "records", Values: request.Values,
				Actions: []nativeui.Action{{ID: "new", Label: "New record", Primary: true}, {ID: "about", Label: "About records", Leading: true},
					{ID: "files", Label: "Files"}, {ID: "behaviors", Label: "Behaviors"}, {ID: "bulk", Label: "Tag selected", Commit: true}, {ID: "undo", Label: "Undo last change", Commit: true}},
				List: &nativeui.List{Header: "Records", SearchKey: "q", Refreshable: true,
					Filters: []nativeui.Field{{Key: "tag", Label: "Filter tag", Kind: "select", Value: request.Values["tag"], Options: []nativeui.Option{{Value: "work", Label: "Work"}, {Value: "old", Label: "Old", Disabled: true}}},
						{Key: "pinned", Label: "Pinned only", Kind: "toggle", Value: request.Values["pinned"]}},
					Selection: &nativeui.Selection{Key: "selected", Maximum: 2}, Paging: &nativeui.Paging{Key: "page", Next: "3", Label: "Load more records"},
					Rows: []nativeui.Row{{ID: "one", Title: "Record <one>", Destination: "/records/one", LeadingActions: []nativeui.RowAction{{ID: "pin", Label: "Pin", FullSwipe: true}}, TrailingActions: []nativeui.RowAction{{ID: "trash", Label: "Trash", Role: "destructive"}}},
						{ID: "two", Title: "Record two", Destination: "/records/two"}, {ID: "locked", Title: "Locked record", Destination: "/records/locked", Disabled: true, TrailingActions: []nativeui.RowAction{{ID: "trash", Label: "Trash", Role: "destructive"}}}}}}, nil
		}},
		nativeui.Route{Path: "/records/{id}", Actions: map[string]nativeui.Handle{"save": handler}, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Edit record", Tabs: tabs, ActiveTab: "records", Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved", Required: true},
					{Key: "body", Label: "Body", Kind: "multiline", Value: "Text"}, {Key: "pinned", Label: "Pinned", Kind: "toggle", Value: "true", Required: true},
					{Key: "tag", Label: "Tag", Kind: "select", Options: []nativeui.Option{{Value: "work", Label: "Work <tag>"}, {Value: "old", Label: "Old", Disabled: true}}},
					{Key: "day", Label: "Reminder day", Kind: "date"}, {Key: "time", Label: "Reminder time", Kind: "time"},
					{Key: "locked", Label: "Locked", Kind: "text", Value: "server", Disabled: true}}}}, nil
		}},
		nativeui.Route{Path: "/files", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Files", Tabs: tabs, ActiveTab: "files"}, nil
		}},
	)
	mustErr(t, err)
	fixture.renderer, err = webview.New(definitions, platform)
	mustErr(t, err)
	routes := router.New()
	routes.Post(webview.ActionPath, fixture.renderer.Actions())
	fixture.renderer.UIHost().Mount(routes)
	fixture.server = httptest.NewServer(routes)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func TestComponentControlsUseSemanticLabelledInputs(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			fixture := newComponentsFixture(t, platform)
			status, _, markup := fixture.request(t, "GET", "/records/one", "", "partial", "")
			mustErrIf(t, status != http.StatusOK, "render controls: %d %s", status, markup)
			for _, expected := range []string{`data-gfw-field="title"`, `data-gfw-field="body"`, `data-gfw-field="pinned"`, `type="checkbox"`, `checked`, `aria-required="true"`,
				`<select`, `data-gfw-field="tag"`, `Work &lt;tag&gt;`, `value=""`, `>None</option>`, `type="date"`, `type="time"`, `step="60"`, `disabled`, `data-gfw-field-error="day"`,
				`data-gfw-tab="records"`, `data-gfw-tab="files"`, `aria-current="page"`, `aria-label="App tabs"`, `data-hui-leave-guard`} {
				mustErrLogIf(t, !strings.Contains(markup, expected), "control missing %q", expected)
			}
			mustErrIf(t, !strings.Contains(markup, `<label for="gfw-field-2">Pinned</label>`) || strings.Contains(markup, "<script>unsafe"), "controls lost their label or text escaping")
		})
	}
}

func TestCollectionRendersFiltersSelectionPagingAndAccessibleRowMenus(t *testing.T) {
	fixture := newComponentsFixture(t, mobileui.IOS)
	status, _, markup := fixture.request(t, "GET", "/records?q=needle&tag=work&page=2", "", "partial", "")
	mustErrIf(t, status != http.StatusOK, "render list: %d %s", status, markup)
	for _, expected := range []string{`data-gfw-filter="tag"`, `data-gfw-filter="pinned"`, `data-gfw-select="one"`, `data-gfw-select="locked"`,
		`data-gfw-load-more`, `data-gfw-row-action="pin"`, `data-gfw-row-id="one"`, `data-gfw-full-swipe="true"`, `data-gfw-row-action="trash"`,
		`data-gfw-row-menu="one"`, `Actions for Record &lt;one&gt;`, `data-gfw-disabled="true"`, `aria-disabled="true"`, `aria-label="Selection actions"`, `data-gfw-refresh`, `data-gfw-search`} {
		mustErrLogIf(t, !strings.Contains(markup, expected), "collection missing %q", expected)
	}
	mustErrIf(t, strings.Contains(markup, `href="/records/locked"`), "disabled row still has an active navigation link")
	mustErrIf(t, !strings.Contains(markup, `page=3`) || !strings.Contains(markup, `q=needle`) || !strings.Contains(markup, `tag=work`), "paging discarded the current query")
	status, _, source := fixture.request(t, "GET", "/__gofastr/runtime/gfm-webview-components.js", "", "text/javascript", "")
	mustErrIf(t, status != http.StatusOK || !strings.Contains(source, "gestureEnd") || !strings.Contains(source, "restoreMetadata"),
		"bundled components not served: %d %s", status, source)
}

func TestCollectionActionsUseOneCompactHeaderAndOneToolbar(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			fixture := newComponentsFixture(t, platform)
			status, _, markup := fixture.request(t, "GET", "/records", "", "partial", "")
			mustErrIf(t, status != http.StatusOK, "render collection: %d %s", status, markup)
			for _, action := range []string{"new", "about", "files", "behaviors", "bulk", "undo"} {
				if count := strings.Count(markup, `value="`+action+`"`); count != 1 {
					t.Errorf("action %s rendered %d times, want once", action, count)
				}
			}
			header := markup[strings.Index(markup, `<header`):strings.Index(markup, `</header>`)]
			mustErrIf(t, strings.Contains(header, `value="bulk"`) || strings.Contains(header, `value="files"`) || strings.Contains(header, `value="behaviors"`),
				"collection or overflow actions still expand the sticky header")
			start := strings.Index(markup, `class="gfw-selection-toolbar"`)
			mustErrIf(t, start < 0, "selection toolbar missing")
			toolbar := markup[start : start+strings.Index(markup[start:], `</div>`)]
			mustErrIf(t, !strings.Contains(toolbar, `value="bulk"`) || !strings.Contains(toolbar, `value="undo"`) || strings.Contains(toolbar, `value="new"`) || strings.Contains(toolbar, `value="files"`),
				"collection action placement duplicates or loses action semantics")
			mustErrIf(t, !strings.Contains(markup, `data-gfw-header-menu`) || !strings.Contains(markup, `aria-label="More actions"`), "overflow actions have no labelled native disclosure")
		})
	}
}

func TestControlValidationAndValuesCrossTheHTTPBoundary(t *testing.T) {
	fixture := newComponentsFixture(t, mobileui.IOS)
	values := map[string]string{"title": "Saved", "body": "Still editing", "pinned": "false", "tag": "work", "day": "2026-11-05", "time": "09:07", "locked": "server"}
	post := func(values map[string]string) (int, string) {
		encoded, _ := json.Marshal(map[string]any{"route": "/records/one", "action": "save", "values": values})
		status, _, body := fixture.request(t, "POST", webview.ActionPath, "application/json", "application/json", string(encoded))
		return status, body
	}
	if status, body := post(values); status != http.StatusOK || fixture.calls != 1 || fixture.last.Values["pinned"] != "false" || fixture.last.Values["day"] != "2026-11-05" || fixture.last.Values["time"] != "09:07" {
		t.Fatalf("valid controls lost string values: %d %s %+v", status, body, fixture.last)
	}
	for key, invalid := range map[string]string{"title": "", "pinned": "on", "tag": "old", "day": "2026-02-30", "time": "9:07", "locked": "tampered"} {
		original := values[key]
		values[key] = invalid
		if status, body := post(values); status != http.StatusUnprocessableEntity || !strings.Contains(body, `"`+key+`":`) || fixture.calls != 1 {
			t.Errorf("invalid %s reached the Go action: %d %s", key, status, body)
		}
		values[key] = original
	}
	values["tag"], values["day"], values["time"] = "", "", ""
	if status, body := post(values); status != http.StatusOK || fixture.calls != 2 {
		t.Fatalf("optional empty values rejected: %d %s", status, body)
	}
	form := url.Values{"title": {"Saved"}, "body": {"draft"}, "tag": {"work"}, "day": {""}, "time": {""}}
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/records/one"}, "action": {"save"}}.Encode()
	status, _, body := fixture.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode())
	if status != http.StatusOK || fixture.last.Values["pinned"] != "false" || fixture.last.Values["locked"] != "server" {
		t.Fatalf("native form checkbox or disabled baseline lost: %d %s %+v", status, body, fixture.last)
	}
}

func TestCollectionActionsRevalidateSelectedAndRowIDsAtHTTPBoundary(t *testing.T) {
	fixture := newComponentsFixture(t, mobileui.IOS)
	values := map[string]string{"q": "needle", "tag": "work", "pinned": "false", "page": "2", "selected": `["two","one"]`}
	post := func(action string, values map[string]string) (int, string) {
		encoded, _ := json.Marshal(map[string]any{"route": "/records?q=needle&tag=work&pinned=false&page=2", "action": action, "values": values})
		status, _, body := fixture.request(t, "POST", webview.ActionPath, "application/json", "application/json", string(encoded))
		return status, body
	}
	if status, body := post("bulk", values); status != http.StatusOK || fixture.calls != 1 || fixture.last.Values["selected"] != `["two","one"]` || fixture.last.Values["tag"] != "work" {
		t.Fatalf("bulk values: %d %s %+v", status, body, fixture.last)
	}
	for _, invalid := range []string{`["locked"]`, `["gone"]`, `[0]`, `not-json`, `["one","two","locked"]`} {
		values["selected"] = invalid
		if status, body := post("bulk", values); status != http.StatusUnprocessableEntity || fixture.calls != 1 {
			t.Errorf("untrusted selection admitted: %d %s", status, body)
		}
	}
	values["selected"], values["row"] = `[]`, "one"
	if status, body := post("pin", values); status != http.StatusOK || fixture.last.Values["row"] != "one" || fixture.calls != 2 {
		t.Fatalf("row ID not delivered: %d %s %+v", status, body, fixture.last)
	}
	for _, row := range []string{"locked", "gone", "two"} {
		values["row"] = row
		if status, body := post("pin", values); status != http.StatusUnprocessableEntity || fixture.calls != 2 {
			t.Errorf("unavailable row action admitted: %d %s", status, body)
		}
	}
	delete(values, "row")
	values["tag"] = ""
	if status, body := post("bulk", values); status != http.StatusUnprocessableEntity || fixture.calls != 2 {
		t.Fatalf("changed query admitted without reopening: %d %s", status, body)
	}
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/records?tag=work&pinned=false"}, "action": {"bulk"}}.Encode()
	form := url.Values{"tag": {"work"}, "pinned": {"false"}, "_gfw_selection": {"one", "two"}}
	status, _, body := fixture.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode())
	if status != http.StatusOK || fixture.last.Values["selected"] != `["one","two"]` {
		t.Fatalf("native selection fallback: %d %s %+v", status, body, fixture.last)
	}
	endpoint = webview.ActionPath + "?" + url.Values{"route": {"/records?tag=work&pinned=false"}, "action": {"pin"}, "row": {"one"}}.Encode()
	form.Del("_gfw_selection")
	status, _, body = fixture.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode())
	if status != http.StatusOK || fixture.last.Values["row"] != "one" {
		t.Fatalf("native row menu fallback: %d %s %+v", status, body, fixture.last)
	}
}

func TestControlValidationFallbackRetainsTypedValuesButNotDisabledEdits(t *testing.T) {
	fixture := newComponentsFixture(t, mobileui.IOS)
	form := url.Values{"title": {""}, "body": {"Live </textarea><script>buffer</script>"}, "tag": {"work"}, "day": {"2026-11-05"}, "time": {"09:07"}, "locked": {"tampered"}}
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/records/one"}, "action": {"save"}}.Encode()
	status, _, body := fixture.request(t, "POST", endpoint, "application/x-www-form-urlencoded", "text/html", form.Encode())
	mustErrIf(t, status != http.StatusUnprocessableEntity || fixture.calls != 0, "invalid controls admitted: %d %s", status, body)
	for _, expected := range []string{"Live &lt;/textarea&gt;&lt;script&gt;buffer&lt;/script&gt;", `value="2026-11-05"`, `value="09:07"`, `value="server"`, `aria-invalid="true"`, `This control is disabled.`} {
		mustErrLogIf(t, !strings.Contains(body, expected), "failed render discarded %q", expected)
	}
	mustErrIf(t, strings.Contains(body, `value="tampered"`) || strings.Contains(body, "<script>buffer"), "disabled edit was retained or field markup was not escaped")
}

func TestInvalidComponentDefinitionsNeverRenderInteractiveMarkup(t *testing.T) {
	for name, screen := range map[string]nativeui.Screen{
		"destructive full swipe": {Title: "Unsafe", List: &nativeui.List{Rows: []nativeui.Row{{ID: "one", Title: "One", Destination: "/safe", TrailingActions: []nativeui.RowAction{{ID: "pin", Label: "Trash", Role: "destructive", FullSwipe: true}}}}}},
		"duplicate options":      {Title: "Unsafe", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "tag", Label: "Tag", Kind: "select", Options: []nativeui.Option{{Value: "work", Label: "Work"}, {Value: "work", Label: "Again"}}}}}},
		"remote tab":             {Title: "Unsafe", Text: "Text", Tabs: []nativeui.Tab{{ID: "unsafe", Label: "Unsafe", Route: "https://evil.example/unsafe"}}, ActiveTab: "unsafe"},
	} {
		t.Run(name, func(t *testing.T) {
			app, err := nativeui.New("/safe", nativeui.Route{Path: "/safe", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) { return screen, nil },
				Actions: map[string]nativeui.Handle{"pin": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					t.Error("definition validation dispatched an action")
					return nativeui.Result{}, nil
				}}})
			mustErr(t, err)
			renderer, err := webview.New(app, mobileui.IOS)
			mustErr(t, err)
			routes := router.New()
			renderer.UIHost().Mount(routes)
			recorder := httptest.NewRecorder()
			routes.ServeHTTP(recorder, httptest.NewRequest("GET", "/safe", nil))
			if recorder.Code < 400 || strings.Contains(recorder.Body.String(), "data-gfw-row-action=") || strings.Contains(recorder.Body.String(), `data-gfw-tab="unsafe"`) {
				t.Fatalf("invalid definition rendered: %d %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func mustGetHTML(t *testing.T, f *fixture, path string) string {
	t.Helper()
	status, _, body := f.request(t, http.MethodGet, path, "", "text/html", "")
	mustErrIf(t, status != http.StatusOK, "GET %s: status %d", path, status)
	return body
}

func TestWebViewComposerMarkupAndDispatch(t *testing.T) {
	var mu sync.Mutex
	messages := []string{"Welcome"}
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app, err := nativeui.New("/chat",
		nativeui.Route{
			Path: "/chat",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				body := strings.Join(messages, "\n")
				mu.Unlock()
				return nativeui.Screen{Title: "Channel", Text: body, Composer: &nativeui.Composer{Action: "send", Placeholder: "Message #general", AutoScroll: true}}, nil
			},
			Actions: map[string]nativeui.Handle{"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				text := strings.TrimSpace(req.Values["body"])
				if text == "" {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Empty message"}
				}
				mu.Lock()
				messages = append(messages, text)
				mu.Unlock()
				return nativeui.Result{Announcement: "Message sent"}, nil
			}},
		},
		nativeui.Route{
			Path: "/readonly",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Archived", Text: "Read only", Composer: &nativeui.Composer{Action: "post", ValueKey: "note", SendLabel: "Post", Disabled: true}}, nil
			},
			Actions: map[string]nativeui.Handle{"post": noop},
		},
		nativeui.Route{
			Path: "/edit",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Edit message", Text: "Messages", Composer: &nativeui.Composer{
					Action: "post", Edit: &nativeui.ComposerEdit{ID: "message-1", Content: []nativeui.ComposerInsert{{Text: "Tea & cakes\n"}, {Text: "[menu](/menu)", TokenLabel: "Menu"}}},
				}}, nil
			},
			Actions: map[string]nativeui.Handle{"post": noop},
		},
	)
	mustErr(t, err)
	f := serveWebViewApp(t, app)
	html := mustGetHTML(t, f, "/chat")
	for _, want := range []string{
		`data-gfw-text=""`, `data-gfw-composer=""`, `data-gfw-composer-action="send"`, `data-gfw-composer-key="body"`,
		`data-gfw-composer-autoscroll="true"`, `data-gfw-composer-input=""`, `placeholder="Message #general"`,
		`data-gfw-composer-send=""`, `maxlength="2000"`, `>Send</button>`,
	} {
		mustErrIf(t, !strings.Contains(html, want), "chat HTML missing %q:\n%s", want, html)
	}
	if editHTML := mustGetHTML(t, f, "/edit"); !strings.Contains(editHTML, `value="Tea &amp; cakes [menu](/menu)"`) {
		t.Fatalf("classic editor did not render its input value")
	}
	readonlyHTML := mustGetHTML(t, f, "/readonly")
	for _, want := range []string{`data-gfw-composer-key="note"`, `name="note"`, `>Post</button>`, `disabled=""`} {
		mustErrIf(t, !strings.Contains(readonlyHTML, want), "readonly HTML missing %q:\n%s", want, readonlyHTML)
	}
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {"send"}}.Encode()
	status, _, body := f.request(t, http.MethodPost, endpoint, "application/x-www-form-urlencoded", "text/html", url.Values{"body": {"Hello WebView"}}.Encode())
	mustErrIf(t, status != http.StatusOK || !strings.Contains(body, "Hello WebView"), "composer POST: %d %s", status, body)
	status, _, _ = f.request(t, http.MethodPost, endpoint, "application/x-www-form-urlencoded", "text/html", url.Values{"body": {strings.Repeat("x", nativeui.DefaultComposerMaxLength+1)}}.Encode())
	mustErrIf(t, status != http.StatusUnprocessableEntity, "over-long composer POST: status %d, want 422", status)
	mu.Lock()
	stored := strings.Join(messages, "\n")
	mu.Unlock()
	mustErrIf(t, strings.Contains(stored, "xxxxxxxx"), "over-long composer text reached the handler")
	send := func(cmd nativeui.Command) nativeui.Reply {
		return rendererCommand(t, f.renderer, context.Background(), cmd)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
	}}})
	mustErrIf(t, hello.Error != nil, "hello failed: %+v", hello.Error)
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/chat"})
	mustErrIf(t, opened.Error != nil || opened.Screen == nil || opened.Screen.Composer == nil, "open failed: %+v", opened)
	if acted := send(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision, RequestID: "composer-req-1", Action: "send", Values: map[string]string{"body": "Protocol inline"}}); acted.Error != nil {
		t.Fatalf("action failed: %+v", acted)
	}
	if done := send(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision, RequestID: "composer-req-1"}); done.Error != nil || done.Response == nil {
		t.Fatalf("complete failed: %+v", done)
	}
	if refreshed := send(nativeui.Command{Kind: "render-screen", Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision}); refreshed.Error != nil || refreshed.Screen == nil || !strings.Contains(refreshed.Screen.Text, "Protocol inline") {
		t.Fatalf("render-screen missing new message: %+v", refreshed)
	}
}

func TestWebViewMultilineComposerAndAccessories(t *testing.T) {
	var mu sync.Mutex
	messages, attached, voice := []string{"Start"}, 0, 0
	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			body := strings.Join(messages, "\n")
			mu.Unlock()
			return nativeui.Screen{
				Title: "Assistant", Text: body,
				Composer: &nativeui.Composer{
					Action: "send", Placeholder: "Ask <script>anything</script>", SendLabel: "Send message", AutoScroll: true, Multiline: true, MaxLength: 500,
					LeadingActions:  []nativeui.ComposerAction{{ID: "attach", Label: "Attach <file>", Icon: nativeui.IconFile}, {ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true}},
					TrailingActions: []nativeui.ComposerAction{{ID: "voice", Label: "Voice input", Icon: nativeui.IconAudio}},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				messages = append(messages, req.Values["body"])
				mu.Unlock()
				return nativeui.Result{Announcement: "Sent"}, nil
			},
			"attach": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				attached++
				mu.Unlock()
				return nativeui.Result{Announcement: "Attached"}, nil
			},
			"locked": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				t.Fatal("disabled accessory action ran")
				return nativeui.Result{}, nil
			},
			"voice": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				voice++
				mu.Unlock()
				return nativeui.Result{Announcement: "Listening"}, nil
			},
		},
	})
	mustErr(t, err)
	f := serveWebViewApp(t, app)
	html := mustGetHTML(t, f, "/chat")
	for _, want := range []string{
		`class="gfw-composer gfw-composer--card"`, `data-gfw-composer-multiline="true"`, `<div class="gfw-composer-card">`,
		`<textarea `, `data-gfw-composer-input=""`, `maxlength="500"`, `data-gfw-composer-leading=""`, `data-gfw-composer-trailing=""`,
		`data-gfw-composer-action-btn="attach"`, `data-gfw-composer-action-btn="locked"`, `data-gfw-composer-action-btn="voice"`,
		`class="gfw-composer-send gfw-composer-send--circle"`, `aria-label="Send message"`, `aria-label="Attach &lt;file&gt;"`,
		`placeholder="Ask &lt;script&gt;anything&lt;/script&gt;"`,
	} {
		mustErrIf(t, !strings.Contains(html, want), "multiline chat HTML missing %q:\n%s", want, html)
	}
	mustErrIf(t, strings.Contains(html, "<script>anything</script>") || strings.Contains(html, `data-gfw-composer-default-submit=""`),
		"unexpected raw script or default submit in multiline composer")
	post := func(action string, vals url.Values) (int, string) {
		endpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {action}}.Encode()
		code, _, body := f.request(t, http.MethodPost, endpoint, "application/x-www-form-urlencoded", "text/html", vals.Encode())
		return code, body
	}
	if code, body := post("send", url.Values{"body": {"First line\nSecond line"}}); code != http.StatusOK || !strings.Contains(body, "First line\nSecond line") {
		t.Fatalf("multiline POST failed: %d %s", code, body)
	}
	if code, _ := post("send", url.Values{"body": {"  \n\t  "}}); code != http.StatusUnprocessableEntity {
		t.Fatalf("whitespace-only multiline POST: status %d, want 422", code)
	}
	if code, _ := post("attach", url.Values{}); code != http.StatusOK {
		t.Fatalf("attach accessory POST: status %d", code)
	}
	if code, _ := post("locked", url.Values{}); code == http.StatusOK {
		t.Fatalf("disabled accessory POST succeeded: %d", code)
	}
	mu.Lock()
	gotAttached, gotVoice := attached, voice
	mu.Unlock()
	mustErrIf(t, gotAttached != 1 || gotVoice != 0, "attached=%d voice=%d, want 1, 0", gotAttached, gotVoice)
}

func TestWebViewSingleLineComposerWithAccessoriesKeepsSendDefault(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	makeRoute := func(path, title string, comp *nativeui.Composer, acts ...string) nativeui.Route {
		m := map[string]nativeui.Handle{"send": noop}
		for _, a := range acts {
			m[a] = noop
		}
		return nativeui.Route{
			Path: path, Actions: m,
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: title, Text: "Hello", Composer: comp}, nil
			},
		}
	}
	attach := nativeui.ComposerAction{ID: "attach", Label: "Attach", Icon: nativeui.IconFile}
	locked := nativeui.ComposerAction{ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true}
	voice := nativeui.ComposerAction{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio}
	app, err := nativeui.New("/single-enabled",
		makeRoute("/single-enabled", "Single Enabled", &nativeui.Composer{Action: "send", Placeholder: "Message", LeadingActions: []nativeui.ComposerAction{attach}, TrailingActions: []nativeui.ComposerAction{voice}}, "attach", "voice"),
		makeRoute("/single-first-disabled", "Single First Disabled", &nativeui.Composer{Action: "send", LeadingActions: []nativeui.ComposerAction{locked, attach}, TrailingActions: []nativeui.ComposerAction{voice}}, "locked", "attach", "voice"),
		makeRoute("/single-trailing-only", "Single Trailing Only", &nativeui.Composer{Action: "send", TrailingActions: []nativeui.ComposerAction{voice}}, "voice"),
		makeRoute("/single-disabled", "Single Disabled", &nativeui.Composer{Action: "send", Disabled: true, LeadingActions: []nativeui.ComposerAction{attach}}, "attach"),
	)
	mustErr(t, err)
	f := serveWebViewApp(t, app)
	extractButtonTag := func(html, marker string) string {
		t.Helper()
		idx := strings.Index(html, marker)
		start := strings.LastIndex(html[:max(idx, 0)], "<button")
		end := strings.Index(html[max(idx, 0):], ">")
		mustErrIf(t, idx < 0 || start < 0 || end < 0, "could not extract <button> tag for %q", marker)
		return html[start : idx+end+1]
	}
	for _, tc := range []struct {
		path, firstAcc        string
		wantLead, wantDisable bool
	}{
		{"/single-enabled", "attach", true, false},
		{"/single-first-disabled", "locked", true, false},
		{"/single-trailing-only", "voice", false, false},
		{"/single-disabled", "attach", true, true},
	} {
		html := mustGetHTML(t, f, tc.path)
		mIdx := strings.Index(html, `data-gfw-composer=""`)
		fStart, fEnd := strings.LastIndex(html[:max(mIdx, 0)], "<form"), strings.Index(html[max(mIdx, 0):], "</form>")
		if mIdx < 0 || fStart < 0 || fEnd < 0 {
			t.Fatalf("%s: composer form missing", tc.path)
		}
		formHTML := html[fStart : mIdx+fEnd+len("</form>")]
		if strings.Contains(formHTML, "<textarea ") || strings.Contains(formHTML, `data-gfw-composer-multiline="true"`) {
			t.Fatalf("%s: single-line composer rendered textarea/multiline", tc.path)
		}
		defaultMarker := `data-gfw-composer-default-submit=""`
		defIdx, accIdx := strings.Index(formHTML, defaultMarker), strings.Index(formHTML, `data-gfw-composer-action-btn="`+tc.firstAcc+`"`)
		if defIdx < 0 || accIdx < 0 || defIdx >= accIdx {
			t.Fatalf("%s: default submit must precede first accessory %q", tc.path, tc.firstAcc)
		}
		tag := extractButtonTag(formHTML, defaultMarker)
		for _, want := range []string{`type="submit"`, `value="send"`, `tabindex="-1"`, `aria-hidden="true"`} {
			if !strings.Contains(tag, want) {
				t.Fatalf("%s: default submit tag missing %q: %s", tc.path, want, tag)
			}
		}
		if strings.Contains(tag, "formaction=") || strings.Contains(tag, `disabled=""`) != tc.wantDisable || strings.Contains(formHTML, `data-gfw-composer-leading=""`) != tc.wantLead {
			t.Fatalf("%s: default/leading mismatch: tag=%s", tc.path, tag)
		}
	}
}

func TestWebViewComposerHeaderAndTriggersSSR(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	header := nativeui.HStack(8, nativeui.TextNode("Replying to launch note", nil), nativeui.View{Kind: nativeui.ViewButton, Label: "View", Destination: "/doc/1"}, nativeui.ButtonNode("Dismiss", "dismiss_header", nil))
	app, err := nativeui.New("/chat",
		nativeui.Route{
			Path: "/chat",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Channel", Text: "Welcome", Composer: &nativeui.Composer{
					Action: "send", Multiline: true, Header: &header,
					Triggers: []nativeui.ComposerTrigger{{
						Prefix: "@", Label: "Mention", Presentation: "popover", QueryAction: "search_mentions",
						Items: []nativeui.ComposerTriggerItem{{ID: "u1", Label: "Alice", Subtitle: "Design", Badge: "lead", Tint: "#3B82F6", InsertText: "<@u1>", TokenLabel: "@Alice"}},
					}},
				}}, nil
			},
			Actions: map[string]nativeui.Handle{"send": noop, "dismiss_header": noop, "search_mentions": noop},
		},
		nativeui.Route{Path: "/doc/{id}", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Doc " + req.Params["id"], Text: "Doc body"}, nil
		}},
	)
	mustErr(t, err)
	html := mustGetHTML(t, serveWebViewApp(t, app), "/chat")
	for _, want := range []string{
		`data-gfw-composer-triggers="true"`, `data-gfw-composer-header=""`, `Replying to launch note`,
		`data-gfw-view-action="dismiss_header"`, `type="button"`, `data-gfw-view-dest="/doc/1"`, `search_mentions`, `@Alice`,
	} {
		mustErrIf(t, !strings.Contains(html, want), "composer SSR missing %q:\n%s", want, html)
	}
	if hIdx, iIdx := strings.Index(html, `data-gfw-composer-header=""`), strings.Index(html, `data-gfw-composer-input=""`); hIdx < 0 || iIdx < 0 || hIdx >= iIdx {
		t.Fatalf("composer header must render before input (hIdx=%d iIdx=%d)", hIdx, iIdx)
	}
}
