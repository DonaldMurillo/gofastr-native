package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// startTestPreview serves a previewServer on a real loopback listener.
func startTestPreview(t *testing.T) (*previewServer, string) {
	t.Helper()
	ln, err := listenPreview(0)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newPreviewServer(ln.Addr(), previewShellOptions{Name: "Notes", Frame: "iphone", Appearance: "dark", SafeTop: 59, SafeBottom: 34, Start: "/"})
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: s}
	go server.Serve(ln)
	t.Cleanup(func() { _ = shutdownPreview(server, s) })
	return s, s.origin
}

func previewRequest(t *testing.T, method, url string, header map[string]string, body string) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range header {
		if name == "Host" {
			request.Host = value
			continue
		}
		request.Header.Set(name, value)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	return response, string(content)
}

func TestPreviewListensOnLoopbackOnly(t *testing.T) {
	ln, err := listenPreview(0)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	if !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.Port == 0 {
		t.Fatalf("listening on %s, want 127.0.0.1 and a port", addr)
	}
	if _, err := listenPreview(70000); err == nil {
		t.Fatal("an out-of-range port was accepted")
	}
	for _, addr := range []net.Addr{
		&net.TCPAddr{IP: net.IPv4zero, Port: 8080},
		&net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 8080},
		&net.TCPAddr{IP: net.IPv6loopback, Port: 8080},
	} {
		if _, err := newPreviewServer(addr, previewShellOptions{}); err == nil {
			t.Errorf("a preview server on %s was allowed", addr)
		}
	}
}

func TestPreviewRefusesOtherHostsAndOrigins(t *testing.T) {
	s, origin := startTestPreview(t)
	cases := []struct {
		name, method, path string
		header             map[string]string
		want               int
	}{
		{"rebinding host", "GET", "/", map[string]string{"Host": "attacker.example:" + s.port}, http.StatusForbidden},
		{"other port", "GET", previewShellPath, map[string]string{"Host": "127.0.0.1:1"}, http.StatusForbidden},
		{"localhost redirect", "GET", "/notes", map[string]string{"Host": "localhost:" + s.port}, http.StatusTemporaryRedirect},
		{"localhost post", "POST", "/notes", map[string]string{"Host": "localhost:" + s.port}, http.StatusForbidden},
		{"events from another origin", "GET", "/__gofastr/events", map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		{"status cross-site", "GET", "/__gofastr/status", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"bridge without origin", "POST", previewBridgePath, nil, http.StatusForbidden},
		{"bridge from another origin", "POST", previewBridgePath, map[string]string{"Origin": "http://localhost:" + s.port}, http.StatusForbidden},
		{"bridge with GET", "GET", previewBridgePath, map[string]string{"Origin": origin}, http.StatusMethodNotAllowed},
		{"app post from another origin", "POST", "/_mobile/actions", map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		{"unknown control path", "GET", "/__gofastr/anything", nil, http.StatusNotFound},
		{"status", "GET", "/__gofastr/status", map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
	}
	for _, c := range cases {
		response, body := previewRequest(t, c.method, origin+c.path, c.header, "{}")
		if response.StatusCode != c.want {
			t.Errorf("%s: %d %q, want %d", c.name, response.StatusCode, body, c.want)
		}
		if c.name == "localhost redirect" && response.Header.Get("Location") != origin+"/notes" {
			t.Errorf("redirected to %q", response.Header.Get("Location"))
		}
	}
}

func TestPreviewShellRendersChoicesAndEscapesErrors(t *testing.T) {
	s, origin := startTestPreview(t)
	evil := "screens.go:3:1: </pre><script>alert(1)</script> & \"quoted\""
	s.setStatus(previewStatus{State: "failed", Build: 2, Error: evil})
	response, page := previewRequest(t, "GET", origin+previewShellPath, nil, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("shell: %d", response.StatusCode)
	}
	for _, want := range []string{
		`<option value="iphone" selected>iPhone (393 × 852)</option>`,
		`<option value="pixel">Pixel (412 × 915)</option>`,
		`<option value="responsive">Responsive (full window)</option>`,
		`<option value="dark" selected>Dark</option>`,
		`id="safe-top" type="number" min="0" max="200" step="1" value="59"`,
		`id="safe-bottom" type="number" min="0" max="200" step="1" value="34"`,
		`&lt;/pre&gt;&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;quoted&#34;`,
		`<iframe id="app" title="Notes" src="/">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("shell is missing %s", want)
		}
	}
	if strings.Contains(page, "<script>alert(1)") {
		t.Fatal("build output was written into the page as markup")
	}
	// The JSON config holds the same text, escaped for its script element.
	start := strings.Index(page, `id="gofastr-preview-config">`)
	end := strings.Index(page[start:], "</script>")
	if start < 0 || end < 0 {
		t.Fatal("no config element")
	}
	raw := page[start+len(`id="gofastr-preview-config">`) : start+end]
	var config struct {
		Frames []previewFrame
		Status previewStatus
		Build  int
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatalf("config is not JSON: %v\n%s", err, raw)
	}
	if config.Status.Error != evil || config.Build != 2 || len(config.Frames) != 3 {
		t.Fatalf("config = %+v", config)
	}
	csp := response.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "'unsafe-inline'") {
		t.Fatalf("shell CSP = %q", csp)
	}

	// The page shown in place of the app while no build runs escapes too.
	response, unavailable := previewRequest(t, "GET", origin+"/notes", nil, "")
	if response.StatusCode != http.StatusServiceUnavailable || strings.Contains(unavailable, "<script>alert") || !strings.Contains(unavailable, "&lt;script&gt;alert(1)") {
		t.Fatalf("unavailable page: %d\n%s", response.StatusCode, unavailable)
	}
	for _, asset := range []string{"/__gofastr/preview.js", "/__gofastr/preview.css"} {
		if response, body := previewRequest(t, "GET", origin+asset, nil, ""); response.StatusCode != http.StatusOK || len(body) == 0 {
			t.Errorf("%s: %d", asset, response.StatusCode)
		}
	}
}

func TestPreviewShellUpdatesBuildErrorsAsText(t *testing.T) {
	script, err := previewAssets.ReadFile("preview/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(script)
	if !strings.Contains(source, "errorText.textContent = s.error || ''") {
		t.Error("the build error panel must assign compiler output through textContent")
	}
	for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(source, sink) {
			t.Errorf("the preview shell must render text without using %s", sink)
		}
	}
}

func TestPreviewEventsNotifyOpenPages(t *testing.T) {
	s, origin := startTestPreview(t)
	s.setStatus(previewStatus{State: "ready", Build: 1})
	request, _ := http.NewRequest("GET", origin+"/__gofastr/events", nil)
	request.Header.Set("Origin", origin)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", response.Header.Get("Content-Type"))
	}
	events := make(chan previewStatus, 8)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
				var status previewStatus
				if json.Unmarshal([]byte(data), &status) == nil {
					events <- status
				}
			}
		}
		close(events)
	}()
	next := func() previewStatus {
		t.Helper()
		select {
		case status, ok := <-events:
			if !ok {
				t.Fatal("event stream ended")
			}
			return status
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
		return previewStatus{}
	}
	if got := next(); got.State != "ready" || got.Build != 1 {
		t.Fatalf("first event %+v, want the current status", got)
	}
	s.setStatus(previewStatus{State: "building", Build: 1})
	if got := next(); got.State != "building" {
		t.Fatalf("got %+v", got)
	}
	s.setStatus(previewStatus{State: "ready", Build: 2})
	if got := next(); got.State != "ready" || got.Build != 2 {
		t.Fatalf("reload event %+v", got)
	}
	// Closing the server ends the stream instead of holding shutdown.
	s.close()
	select {
	case _, ok := <-events:
		for ok {
			_, ok = <-events
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the event stream outlived close")
	}
}

func TestPreviewProxiesTheAppAndRelaysTheBridge(t *testing.T) {
	s, origin := startTestPreview(t)
	const secret = "test-session-secret"
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(previewTokenHeader) != secret {
			http.Error(w, "missing token", http.StatusForbidden)
			return
		}
		if r.URL.Path == previewBridgePath {
			body, _ := io.ReadAll(r.Body)
			io.WriteString(w, `{"id":"r1","echo":`+string(body)+`}`)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		io.WriteString(w, "page "+r.URL.RequestURI()+" host "+r.Host)
	}))
	defer app.Close()
	s.setTarget(strings.TrimPrefix(app.URL, "http://"), secret)

	response, body := previewRequest(t, "GET", origin+"/notes?q=1", nil, "")
	if body != "page /notes?q=1 host "+s.host {
		t.Fatalf("proxied body %q", body)
	}
	if got := response.Header.Get("Content-Security-Policy"); got != "default-src 'self'; frame-ancestors 'self'; base-uri 'self'" {
		t.Fatalf("CSP = %q", got)
	}
	if response.Header.Get("X-Frame-Options") != "SAMEORIGIN" || response.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("frame and HSTS headers: %v", response.Header)
	}
	response, body = previewRequest(t, "POST", origin+previewBridgePath, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, `{"id":"r1"}`)
	if response.StatusCode != http.StatusOK || body != `{"id":"r1","echo":{"id":"r1"}}` {
		t.Fatalf("bridge: %d %q", response.StatusCode, body)
	}
	s.setTarget("", "")
	if response, _ := previewRequest(t, "POST", origin+previewBridgePath, map[string]string{"Origin": origin}, `{}`); response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("bridge without an app: %d", response.StatusCode)
	}
}

func TestPreviewBridgeNavigationReplyServesReturnedDocument(t *testing.T) {
	s, origin := startTestPreview(t)
	appHits := 0
	html := "<!doctype html><p>Title is required</p>"
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == previewBridgePath {
			var req struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			replyURL := origin + "/notes/new?e=1"
			if req.URL == "off-origin" {
				replyURL = "https://evil.example/phish"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       req.ID,
				"status":   http.StatusUnprocessableEntity,
				"url":      replyURL,
				"headers":  [][2]string{{"Content-Type", "text/html; charset=utf-8"}, {"Content-Security-Policy", "frame-ancestors 'none'"}, {"X-Frame-Options", "DENY"}},
				"body":     base64.StdEncoding.EncodeToString([]byte(html)),
				"navigate": true,
			})
			return
		}
		appHits++
		io.WriteString(w, "live-get "+r.URL.RequestURI())
	}))
	defer app.Close()
	s.setTarget(strings.TrimPrefix(app.URL, "http://"), "tok")

	headers := map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}
	resp, body := previewRequest(t, "POST", origin+previewBridgePath, headers, `{"id":"r9","navigate":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bridge status = %d %s", resp.StatusCode, body)
	}
	var nav struct {
		ID       string `json:"id"`
		Navigate bool   `json:"navigate"`
		URL      string `json:"url"`
		Error    string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &nav); err != nil || nav.ID != "r9" || !nav.Navigate || nav.URL != "/notes/new?e=1" || nav.Error != "" {
		t.Fatalf("unexpected navigation bridge reply: %s", body)
	}

	// The iframe's follow-up GET receives the staged POST response without re-running GET against the app.
	resp, page := previewRequest(t, "GET", origin+nav.URL, nil, "")
	if resp.StatusCode != http.StatusUnprocessableEntity || page != html {
		t.Fatalf("staged page = %d %q, want 422 %q", resp.StatusCode, page, html)
	}
	if resp.Header.Get("Content-Security-Policy") != "frame-ancestors 'self'" || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("staged framing headers not rewritten: %v", resp.Header)
	}
	if appHits != 0 {
		t.Fatalf("staged GET hit the app %d times, want 0", appHits)
	}

	// A second GET consumes no staged copy and proxies to the live app.
	resp, live := previewRequest(t, "GET", origin+nav.URL, nil, "")
	if resp.StatusCode != http.StatusOK || live != "live-get /notes/new?e=1" || appHits != 1 {
		t.Fatalf("second GET = %d %q hits=%d", resp.StatusCode, live, appHits)
	}

	// Off-origin navigation replies are refused.
	resp, body = previewRequest(t, "POST", origin+previewBridgePath, headers, `{"id":"r10","url":"off-origin","navigate":true}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "off-origin navigation reply refused") {
		t.Fatalf("off-origin navigation reply was not rejected: %d %s", resp.StatusCode, body)
	}
}

func TestSameOriginFrameAncestors(t *testing.T) {
	for policy, want := range map[string]string{
		"frame-ancestors 'none'":                       "frame-ancestors 'self'",
		"default-src 'self'; FRAME-ANCESTORS 'none'":   "default-src 'self'; frame-ancestors 'self'",
		"default-src 'self'":                           "default-src 'self'",
		"script-src 'self';frame-ancestors 'none';":    "script-src 'self'; frame-ancestors 'self';",
		"frame-ancestors https://a.example; img-src *": "frame-ancestors 'self'; img-src *",
	} {
		if got := sameOriginFrameAncestors(policy); got != want {
			t.Errorf("%q -> %q, want %q", policy, got, want)
		}
	}
}
