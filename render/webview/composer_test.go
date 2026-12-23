package webview_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func TestWebViewComposerMarkupAndDispatch(t *testing.T) {
	var mu sync.Mutex
	messages := []string{"Welcome"}

	app, err := nativeui.New("/chat",
		nativeui.Route{
			Path: "/chat",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				body := strings.Join(messages, "\n")
				mu.Unlock()
				return nativeui.Screen{
					Title: "Channel",
					Text:  body,
					Composer: &nativeui.Composer{
						Action:      "send",
						Placeholder: "Message #general",
						AutoScroll:  true,
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					text := strings.TrimSpace(req.Values["body"])
					if text == "" {
						return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Empty message"}
					}
					mu.Lock()
					messages = append(messages, text)
					mu.Unlock()
					return nativeui.Result{Announcement: "Message sent"}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/readonly",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Archived",
					Text:  "Read only",
					Composer: &nativeui.Composer{
						Action:    "post",
						ValueKey:  "note",
						SendLabel: "Post",
						Disabled:  true,
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"post": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/edit",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Edit message",
					Text:  "Messages",
					Composer: &nativeui.Composer{
						Action: "post",
						Edit: &nativeui.ComposerEdit{ID: "message-1", Content: []nativeui.ComposerInsert{
							{Text: "Tea & cakes\n"},
							{Text: "[menu](/menu)", TokenLabel: "Menu"},
						}},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"post": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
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

	// 1. SSR renders the composer bar and text container.
	resp, err := http.Get(server.URL + "/chat")
	if err != nil {
		t.Fatal(err)
	}
	rawBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(rawBody)
	for _, want := range []string{
		`data-gfw-text=""`,
		`data-gfw-composer=""`,
		`data-gfw-composer-action="send"`,
		`data-gfw-composer-key="body"`,
		`data-gfw-composer-autoscroll="true"`,
		`data-gfw-composer-input=""`,
		`placeholder="Message #general"`,
		`data-gfw-composer-send=""`,
		`maxlength="2000"`,
		`>Send</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("chat HTML missing %q:\n%s", want, html)
		}
	}
	editResponse, err := http.Get(server.URL + "/edit")
	if err != nil {
		t.Fatal(err)
	}
	editHTML, err := io.ReadAll(editResponse.Body)
	_ = editResponse.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if editResponse.StatusCode != http.StatusOK || !strings.Contains(string(editHTML), `value="Tea &amp; cakes [menu](/menu)"`) {
		t.Fatalf("classic editor did not render its input value: status %d", editResponse.StatusCode)
	}

	// 2. Disabled composer renders disabled controls and custom key/label.
	resp, err = http.Get(server.URL + "/readonly")
	if err != nil {
		t.Fatal(err)
	}
	rawBody, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	readonlyHTML := string(rawBody)
	for _, want := range []string{
		`data-gfw-composer-key="note"`,
		`name="note"`,
		`>Post</button>`,
		`disabled=""`,
	} {
		if !strings.Contains(readonlyHTML, want) {
			t.Fatalf("readonly HTML missing %q:\n%s", want, readonlyHTML)
		}
	}

	// 3. Progressive-enhancement POST submits composer text and stays on screen.
	endpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {"send"}}.Encode()
	form := url.Values{"body": {"Hello WebView"}}
	req, err := http.NewRequest(http.MethodPost, server.URL+endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", server.URL)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rawBody, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from composer POST, got %d: %s", resp.StatusCode, string(rawBody))
	}
	if !strings.Contains(string(rawBody), "Hello WebView") {
		t.Fatalf("expected updated message in rendered HTML, got:\n%s", string(rawBody))
	}

	// 3b. An over-long POST is rejected before the handler runs.
	long := url.Values{"body": {strings.Repeat("x", nativeui.DefaultComposerMaxLength+1)}}
	req, err = http.NewRequest(http.MethodPost, server.URL+endpoint, strings.NewReader(long.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", server.URL)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("over-long composer POST: status %d, want 422", resp.StatusCode)
	}
	mu.Lock()
	stored := strings.Join(messages, "\n")
	mu.Unlock()
	if strings.Contains(stored, "xxxxxxxx") {
		t.Fatal("over-long composer text reached the handler")
	}

	// 4. Protocol v1 action + complete + render-screen round-trip.
	sendProtocol := func(payload map[string]any) nativeui.Reply {
		t.Helper()
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, server.URL+webview.ActionPath, strings.NewReader(string(encoded)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", server.URL)
		req.Header.Set("X-GoFastr-Mobile-Protocol", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reply nativeui.Reply
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}

	hello := sendProtocol(map[string]any{
		"version": 1,
		"kind":    "hello",
		"hello": map[string]any{
			"minimum":      1,
			"maximum":      1,
			"renderer":     "webview",
			"capabilities": map[string]any{"navigation/v1": "available", "editor/v1": "available"},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := sendProtocol(map[string]any{
		"version":    1,
		"connection": hello.Connection,
		"kind":       "open",
		"route":      "/chat",
	})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.Composer == nil {
		t.Fatalf("open failed: %+v", opened)
	}
	acted := sendProtocol(map[string]any{
		"version":    1,
		"connection": hello.Connection,
		"instance":   opened.Instance,
		"revision":   opened.Revision,
		"kind":       "action",
		"requestId":  "composer-req-1",
		"action":     "send",
		"values":     map[string]string{"body": "Protocol inline"},
	})
	if acted.Error != nil {
		t.Fatalf("action failed: %+v", acted.Error)
	}
	completed := sendProtocol(map[string]any{
		"version":    1,
		"connection": hello.Connection,
		"instance":   opened.Instance,
		"revision":   opened.Revision,
		"kind":       "complete",
		"requestId":  "composer-req-1",
	})
	if completed.Error != nil || completed.Response == nil {
		t.Fatalf("complete failed: %+v", completed)
	}
	refreshed := sendProtocol(map[string]any{
		"version":    1,
		"connection": hello.Connection,
		"instance":   opened.Instance,
		"revision":   opened.Revision,
		"kind":       "render-screen",
	})
	if refreshed.Error != nil || refreshed.Screen == nil || !strings.Contains(refreshed.Screen.Text, "Protocol inline") {
		t.Fatalf("expected render-screen to include new message, got %+v", refreshed)
	}
}

func TestWebViewMultilineComposerAndAccessories(t *testing.T) {
	var mu sync.Mutex
	messages := []string{"Start"}
	attached := 0
	voice := 0

	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			body := strings.Join(messages, "\n")
			mu.Unlock()
			return nativeui.Screen{
				Title: "Assistant",
				Text:  body,
				Composer: &nativeui.Composer{
					Action:      "send",
					Placeholder: "Ask <script>anything</script>",
					SendLabel:   "Send message",
					AutoScroll:  true,
					Multiline:   true,
					MaxLength:   500,
					LeadingActions: []nativeui.ComposerAction{
						{ID: "attach", Label: "Attach <file>", Icon: nativeui.IconFile},
						{ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true},
					},
					TrailingActions: []nativeui.ComposerAction{
						{ID: "voice", Label: "Voice input", Icon: nativeui.IconAudio},
					},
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
				t.Fatal("disabled accessory action must not run")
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

	// 1. SSR renders rounded card, <textarea>, leading/trailing rail, circular send button, and escaped attributes.
	resp, err := http.Get(server.URL + "/chat")
	if err != nil {
		t.Fatal(err)
	}
	rawBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(rawBody)
	for _, want := range []string{
		`class="gfw-composer gfw-composer--card"`,
		`data-gfw-composer-multiline="true"`,
		`<div class="gfw-composer-card">`,
		`<textarea `,
		`data-gfw-composer-input=""`,
		`maxlength="500"`,
		`data-gfw-composer-leading=""`,
		`data-gfw-composer-trailing=""`,
		`data-gfw-composer-action-btn="attach"`,
		`data-gfw-composer-action-btn="locked"`,
		`data-gfw-composer-action-btn="voice"`,
		`class="gfw-composer-send gfw-composer-send--circle"`,
		`aria-label="Send message"`,
		`aria-label="Attach &lt;file&gt;"`,
		`placeholder="Ask &lt;script&gt;anything&lt;/script&gt;"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("multiline chat HTML missing %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<script>anything</script>") {
		t.Fatalf("raw script tag leaked into composer HTML:\n%s", html)
	}
	if strings.Contains(html, `data-gfw-composer-default-submit=""`) {
		t.Fatalf("multiline composer must not emit single-line default submit button:\n%s", html)
	}

	// 2. Multiline POST preserves embedded newline, and accessory POST dispatches declared action.
	sendEndpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {"send"}}.Encode()
	post := func(endpoint string, vals url.Values) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, server.URL+endpoint, strings.NewReader(vals.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", server.URL)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, string(b)
	}

	code, body := post(sendEndpoint, url.Values{"body": {"First line\nSecond line"}})
	if code != http.StatusOK || !strings.Contains(body, "First line\nSecond line") {
		t.Fatalf("multiline POST failed: status=%d body=%s", code, body)
	}
	code, _ = post(sendEndpoint, url.Values{"body": {"  \n\t  "}})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("whitespace-only multiline POST: status %d, want 422", code)
	}

	attachEndpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {"attach"}}.Encode()
	code, _ = post(attachEndpoint, url.Values{})
	if code != http.StatusOK {
		t.Fatalf("attach accessory POST: status %d, want 200", code)
	}
	lockedEndpoint := webview.ActionPath + "?" + url.Values{"route": {"/chat"}, "action": {"locked"}}.Encode()
	code, _ = post(lockedEndpoint, url.Values{})
	if code == http.StatusOK {
		t.Fatalf("disabled accessory POST must not succeed, got status %d", code)
	}
	mu.Lock()
	gotAttached, gotVoice := attached, voice
	mu.Unlock()
	if gotAttached != 1 || gotVoice != 0 {
		t.Fatalf("attached=%d voice=%d, want 1, 0", gotAttached, gotVoice)
	}
}

func TestWebViewSingleLineComposerWithAccessoriesKeepsSendDefault(t *testing.T) {
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{}, nil
	}
	app, err := nativeui.New("/single-enabled",
		nativeui.Route{
			Path: "/single-enabled",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Single Enabled",
					Text:  "Hello",
					Composer: &nativeui.Composer{
						Action:      "send",
						Placeholder: "Message",
						Multiline:   false,
						LeadingActions: []nativeui.ComposerAction{
							{ID: "attach", Label: "Attach", Icon: nativeui.IconFile},
						},
						TrailingActions: []nativeui.ComposerAction{
							{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"send": noop, "attach": noop, "voice": noop},
		},
		nativeui.Route{
			Path: "/single-first-disabled",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Single First Disabled",
					Text:  "Hello",
					Composer: &nativeui.Composer{
						Action:    "send",
						Multiline: false,
						LeadingActions: []nativeui.ComposerAction{
							{ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true},
							{ID: "attach", Label: "Attach", Icon: nativeui.IconFile},
						},
						TrailingActions: []nativeui.ComposerAction{
							{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"send": noop, "locked": noop, "attach": noop, "voice": noop},
		},
		nativeui.Route{
			Path: "/single-trailing-only",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Single Trailing Only",
					Text:  "Hello",
					Composer: &nativeui.Composer{
						Action:    "send",
						Multiline: false,
						TrailingActions: []nativeui.ComposerAction{
							{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"send": noop, "voice": noop},
		},
		nativeui.Route{
			Path: "/single-disabled",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Single Disabled",
					Text:  "Hello",
					Composer: &nativeui.Composer{
						Action:    "send",
						Multiline: false,
						Disabled:  true,
						LeadingActions: []nativeui.ComposerAction{
							{ID: "attach", Label: "Attach", Icon: nativeui.IconFile},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"send": noop, "attach": noop},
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

	fetchHTML := func(path string) string {
		t.Helper()
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	extractButtonTag := func(html, marker string) string {
		t.Helper()
		idx := strings.Index(html, marker)
		if idx < 0 {
			t.Fatalf("marker %q not found in HTML:\n%s", marker, html)
		}
		start := strings.LastIndex(html[:idx], "<button")
		end := strings.Index(html[idx:], ">")
		if start < 0 || end < 0 {
			t.Fatalf("could not extract <button> tag for %q", marker)
		}
		return html[start : idx+end+1]
	}

	for _, tc := range []struct {
		path             string
		firstAccessoryID string
		wantLeadingRail  bool
		wantDisabled     bool
	}{
		{path: "/single-enabled", firstAccessoryID: "attach", wantLeadingRail: true, wantDisabled: false},
		{path: "/single-first-disabled", firstAccessoryID: "locked", wantLeadingRail: true, wantDisabled: false},
		{path: "/single-trailing-only", firstAccessoryID: "voice", wantLeadingRail: false, wantDisabled: false},
		{path: "/single-disabled", firstAccessoryID: "attach", wantLeadingRail: true, wantDisabled: true},
	} {
		html := fetchHTML(tc.path)
		formMarker := `data-gfw-composer=""`
		formMarkerIdx := strings.Index(html, formMarker)
		if formMarkerIdx < 0 {
			t.Fatalf("%s: composer form missing", tc.path)
		}
		formStart := strings.LastIndex(html[:formMarkerIdx], "<form")
		formEnd := strings.Index(html[formMarkerIdx:], "</form>")
		if formStart < 0 || formEnd < 0 {
			t.Fatalf("%s: could not slice composer form", tc.path)
		}
		composerForm := html[formStart : formMarkerIdx+formEnd+len("</form>")]
		if strings.Contains(composerForm, "<textarea ") || strings.Contains(composerForm, `data-gfw-composer-multiline="true"`) {
			t.Fatalf("%s: single-line composer rendered textarea/multiline:\n%s", tc.path, composerForm)
		}
		defaultMarker := `data-gfw-composer-default-submit=""`
		firstAccessoryMarker := `data-gfw-composer-action-btn="` + tc.firstAccessoryID + `"`
		defaultIdx := strings.Index(composerForm, defaultMarker)
		accIdx := strings.Index(composerForm, firstAccessoryMarker)
		if defaultIdx < 0 || accIdx < 0 || defaultIdx >= accIdx {
			t.Fatalf("%s: default submit button must precede first accessory %q (defaultIdx=%d accIdx=%d):\n%s",
				tc.path, tc.firstAccessoryID, defaultIdx, accIdx, composerForm)
		}
		defaultTag := extractButtonTag(composerForm, defaultMarker)
		for _, want := range []string{
			`type="submit"`,
			`value="send"`,
			`tabindex="-1"`,
			`aria-hidden="true"`,
		} {
			if !strings.Contains(defaultTag, want) {
				t.Fatalf("%s: default submit tag missing %q: %s", tc.path, want, defaultTag)
			}
		}
		if strings.Contains(defaultTag, "formaction=") {
			t.Fatalf("%s: default submit button must use form action (Send), not formaction: %s", tc.path, defaultTag)
		}
		hasDisabled := strings.Contains(defaultTag, `disabled=""`)
		if hasDisabled != tc.wantDisabled {
			t.Fatalf("%s: default submit disabled=%v, want %v (tag: %s)", tc.path, hasDisabled, tc.wantDisabled, defaultTag)
		}
		hasLeading := strings.Contains(composerForm, `data-gfw-composer-leading=""`)
		if hasLeading != tc.wantLeadingRail {
			t.Fatalf("%s: data-gfw-composer-leading present=%v, want %v", tc.path, hasLeading, tc.wantLeadingRail)
		}
	}
}

func TestWebViewComposerHeaderAndTriggersSSR(t *testing.T) {
	header := nativeui.HStack(8,
		nativeui.TextNode("Replying to launch note", nil),
		nativeui.View{Kind: nativeui.ViewButton, Label: "View", Destination: "/doc/1"},
		nativeui.ButtonNode("Dismiss", "dismiss_header", nil),
	)
	app, err := nativeui.New("/chat",
		nativeui.Route{
			Path: "/chat",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Channel",
					Text:  "Welcome",
					Composer: &nativeui.Composer{
						Action:    "send",
						Multiline: true,
						Header:    &header,
						Triggers: []nativeui.ComposerTrigger{
							{
								Prefix:       "@",
								Label:        "Mention",
								Presentation: "popover",
								QueryAction:  "search_mentions",
								Items: []nativeui.ComposerTriggerItem{
									{ID: "u1", Label: "Alice", Subtitle: "Design", Badge: "lead", Tint: "#3B82F6", InsertText: "<@u1>", TokenLabel: "@Alice"},
								},
							},
						},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"send":            func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
				"dismiss_header":  func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
				"search_mentions": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
		},
		nativeui.Route{
			Path: "/doc/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Doc " + req.Params["id"], Text: "Doc body"}, nil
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

	resp, err := http.Get(server.URL + "/chat")
	if err != nil {
		t.Fatal(err)
	}
	rawBody, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	html := string(rawBody)
	for _, want := range []string{
		`data-gfw-composer-triggers="true"`,
		`data-gfw-composer-header=""`,
		`Replying to launch note`,
		`data-gfw-view-action="dismiss_header"`,
		`type="button"`,
		`data-gfw-view-dest="/doc/1"`,
		`search_mentions`,
		`@Alice`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("composer SSR missing %q:\n%s", want, html)
		}
	}
	headerIdx := strings.Index(html, `data-gfw-composer-header=""`)
	inputIdx := strings.Index(html, `data-gfw-composer-input=""`)
	if headerIdx < 0 || inputIdx < 0 || headerIdx >= inputIdx {
		t.Fatalf("composer header must render inside composer card before input (headerIdx=%d inputIdx=%d)", headerIdx, inputIdx)
	}
}
