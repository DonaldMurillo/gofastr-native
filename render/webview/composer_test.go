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
