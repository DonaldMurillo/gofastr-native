package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/chromedp/chromedp"
)

func startTestPreview(t *testing.T) (*previewServer, string) {
	t.Helper()
	ln := mustVal(listenPreview(0))(t)
	s := mustVal(newPreviewServer(ln.Addr(), previewShellOptions{Name: "Notes", Frame: "iphone", Appearance: "dark", SafeTop: 59, SafeBottom: 34, Start: "/"}))(t)
	srv := &http.Server{Handler: s}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = shutdownPreview(srv, s) })
	return s, s.origin
}

func previewRequest(t *testing.T, method, url string, header map[string]string, body string) (*http.Response, string) {
	t.Helper()
	req := mustVal(http.NewRequest(method, url, strings.NewReader(body)))(t)
	for k, v := range header {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 10 * time.Second}
	resp := mustVal(client.Do(req))(t)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func previewModule(t *testing.T, page string) (dir, source string) {
	t.Helper()
	dir = t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), "module example.com/previewfixture\n\ngo 1.25\n")
	source = filepath.Join(dir, "app", "app.go")
	writePreviewFixture(t, source, page)
	return dir, source
}

func writePreviewFixture(t *testing.T, path, page string) {
	t.Helper()
	content := `package app
import ("errors"; "strings")
var origin string
func Start(dataDir, o string) error { if o == "" { return errors.New("no origin") }; origin = o; return nil }
func Stop() error { return nil }
type Stream struct { Status int; Headers string; r *strings.Reader }
func (s *Stream) Read(max int) ([]byte, error) { b := make([]byte, max); n, err := s.r.Read(b); return b[:n], err }
func (s *Stream) Close() error { return nil }
func Open(method, url, headers string, body []byte) (*Stream, error) {
	return &Stream{Status: 200, Headers: "Content-Type: text/plain\nContent-Security-Policy: frame-ancestors 'none'\n", r: strings.NewReader(page + " " + method + " " + url)}, nil
}
func Bridge(msg string) string { return msg }
const page = ` + "`" + page + "`\n"
	mustWrite(t, path, content)
}

func processAlive(pid int) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

func TestParsePreviewFlags(t *testing.T) {
	o, code := parsePreviewFlags([]string{"--pkg", "./app", "--frame", "pixel"}, io.Discard)
	if code != 0 || o.style != "android" || o.safeTop != 24 || o.safeBottom != 24 || !o.frameGiven || o.appearanceGiven {
		t.Fatalf("pixel defaults: %+v (%d)", o, code)
	}
	o, code = parsePreviewFlags([]string{"--pkg", "./app", "--safe-top", "0", "--safe-bottom", "12", "--appearance", "dark", "--port", "8123"}, io.Discard)
	if code != 0 || o.style != "ios" || o.safeTop != 0 || o.safeBottom != 12 || o.port != 8123 || !o.appearanceGiven {
		t.Fatalf("explicit values: %+v (%d)", o, code)
	}
	for _, args := range [][]string{
		{}, {"--pkg", "./app", "--frame", "ipad"}, {"--pkg", "./app", "--appearance", "sepia"},
		{"--pkg", "./app", "--style", "web"}, {"--pkg", "./app", "--port", "-1"}, {"--pkg", "./app", "--port", "65536"},
		{"--pkg", "./app", "--safe-top", "201"}, {"--pkg", "./app", "--route", "https://example.com/"},
		{"--pkg", "./app", "--route", "//example.com/"}, {"--pkg", "./app", "--route", "/__gofastr/preview"},
		{"--pkg", "./app", "--poll", "1ms"}, {"--pkg", "./app", "extra"},
	} {
		var stderr bytes.Buffer
		if _, code := parsePreviewFlags(args, &stderr); code != 2 || stderr.Len() == 0 {
			t.Errorf("%v: code %d %q, want usage error", args, code, stderr.String())
		}
	}
}

func TestDevPlatformPreviewDelegates(t *testing.T) {
	for _, c := range []struct {
		args, want []string
		ok         bool
	}{
		{[]string{"--platform", "preview", "--pkg", "./app"}, []string{"--pkg", "./app"}, true},
		{[]string{"--pkg", "./app", "-platform=preview", "--port", "9"}, []string{"--pkg", "./app", "--port", "9"}, true},
		{[]string{"--platform", "go", "--pkg", "./app"}, nil, false},
		{[]string{"--platform=android-emu"}, nil, false},
		{[]string{"--platform"}, nil, false},
		{[]string{"--", "--platform", "preview"}, nil, false},
	} {
		if got, ok := devPreviewArgs(c.args); ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%v -> %v %v, want %v %v", c.args, got, ok, c.want, c.ok)
		}
	}
	stdout, _ := assertCLI(t, 0, "", "dev", "--platform", "preview", "--pkg", "../../examples/starter/starter", "--dry-run")
	assertContainsAll(t, "plan", stdout, "InspectApp through the WebView renderer", "127.0.0.1:0", "-tags gofastr_inspect", previewMainDir, "dry run: nothing was executed")
}

func TestResolvePreviewTarget(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir, _ := previewModule(t, "v1")
	if target, err := resolvePreviewTarget(context.Background(), dir, "./app"); err != nil || target.native || target.importPath != "example.com/previewfixture/app" || target.name != "app" {
		t.Fatalf("target %+v, err=%v", target, err)
	}
	if native, err := resolvePreviewTarget(context.Background(), "", "../../examples/starter/starter"); err != nil || !native.native {
		t.Fatalf("starter native target: %+v, err=%v", native, err)
	}
	mustWrite(t, filepath.Join(dir, "app", "app.go"), "package app\nfunc Start(string) error { return nil }\nfunc Stop() error { return nil }\nfunc Root() string { return \"/\" }\nfunc Command(string) (string, error) { return \"\", nil }\n")
	if _, err := resolvePreviewTarget(context.Background(), dir, "./app"); err == nil || !strings.Contains(err.Error(), "without InspectApp") {
		t.Fatalf("native package without InspectApp: %v", err)
	}
}

func TestPreviewRebuildsReloadsAndStopsCleanly(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and runs a preview app")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	dir, source := previewModule(t, "version-one")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	urls, done := make(chan string, 1), make(chan error, 1)
	var logs bytes.Buffer
	session := &previewSession{
		ctx: ctx, out: &lockedWriter{w: &logs}, dir: dir,
		o: previewOptions{pkg: "./app", frame: "iphone", appearance: "system", style: "ios", route: "/",
			out: filepath.Join(t.TempDir(), "preview"), safeTop: 59, safeBottom: 34, poll: 50 * time.Millisecond, settle: 50 * time.Millisecond},
		listening: func(url string) { urls <- url },
	}
	go func() { done <- session.run() }()
	var shell string
	select {
	case shell = <-urls:
	case err := <-done:
		t.Fatalf("preview ended early: %v\n%s", err, logs.String())
	case <-time.After(30 * time.Second):
		t.Fatal("preview did not listen")
	}
	origin := strings.TrimSuffix(shell, previewShellPath)
	if !strings.HasPrefix(origin, "http://127.0.0.1:") {
		t.Fatalf("preview URL %s is not on 127.0.0.1", shell)
	}
	status := func() (s previewStatus) {
		if resp, err := http.Get(origin + "/__gofastr/status"); err == nil {
			defer resp.Body.Close()
			_ = json.NewDecoder(resp.Body).Decode(&s)
		}
		return s
	}
	waitFor := func(what string, ok func(previewStatus) bool) previewStatus {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if s := status(); ok(s) {
				return s
			}
		}
		t.Fatalf("timed out waiting for %s; status %+v\n%s", what, status(), logs.String())
		return previewStatus{}
	}
	page := func(path string) string {
		t.Helper()
		resp, body := previewRequest(t, "GET", origin+path, nil, "")
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Security-Policy") != "frame-ancestors 'self'" {
			t.Fatalf("GET %s: %d csp=%q %s", path, resp.StatusCode, resp.Header.Get("Content-Security-Policy"), body)
		}
		return body
	}
	childPID := func() int { session.mu.Lock(); defer session.mu.Unlock(); return session.child.cmd.Process.Pid }

	waitFor("first build", func(s previewStatus) bool { return s.State == "ready" && s.Build == 1 })
	if got := page("/items?x=1"); got != "version-one GET "+origin+"/items?x=1" {
		t.Fatalf("first page %q", got)
	}
	first := childPID()

	writePreviewFixture(t, source, "version-two")
	waitFor("rebuild", func(s previewStatus) bool { return s.State == "ready" && s.Build == 2 })
	if got := page("/"); !strings.HasPrefix(got, "version-two ") || processAlive(first) {
		t.Fatalf("after edit: page=%q alive=%v", got, processAlive(first))
	}

	mustWrite(t, source, "package app\nfunc Start(dataDir, o string) error { return \"</pre><script>\" }\n")
	if failed := waitFor("failed build", func(s previewStatus) bool { return s.State == "failed" }); failed.Build != 2 || !strings.Contains(failed.Error, "</pre><script>") {
		t.Fatalf("failed status %+v", failed)
	}
	if got := page("/"); !strings.HasPrefix(got, "version-two ") {
		t.Fatalf("page during failure %q", got)
	}
	if _, sp := previewRequest(t, "GET", shell, nil, ""); strings.Contains(sp, "<script>\"") || !strings.Contains(sp, "&lt;/pre&gt;&lt;script&gt;") {
		t.Fatal("shell did not escape compiler output")
	}

	writePreviewFixture(t, source, "version-three")
	waitFor("recovery", func(s previewStatus) bool { return s.State == "ready" && s.Build == 3 })
	if got := page("/"); !strings.HasPrefix(got, "version-three ") {
		t.Fatalf("page after fix %q", got)
	}
	last := childPID()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run returned %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("preview did not stop")
	}
	if processAlive(last) {
		t.Fatal("app process outlived preview")
	}
	if _, err := http.Get(origin + "/__gofastr/status"); err == nil {
		t.Fatal("preview server still answers after stopping")
	}
}

func TestPreviewChildStopsWhenStdinCloses(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and runs a preview app")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	dir, _ := previewModule(t, "orphan")
	work := filepath.Join(t.TempDir(), "work")
	source := mustVal(previewChildSource("example.com/previewfixture/app", "app", false))(t)
	overlay := mustVal(writePreviewChild(source, filepath.Join(dir, "app"), work))(t)
	exe := filepath.Join(work, executableName("app"))
	build := exec.Command("go", "build", "-overlay", overlay, "-o", exe, "example.com/previewfixture/app/"+previewMainDir)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	child := mustVal(startPreviewChild(context.Background(), exe, []string{"-data", filepath.Join(t.TempDir(), "data"), "-origin", "http://127.0.0.1:1"}, dir, io.Discard, 30*time.Second))(t)
	t.Cleanup(child.stop)
	if host, port, err := net.SplitHostPort(child.addr); err != nil || host != "127.0.0.1" || port == "" || port == "0" {
		t.Fatalf("child announced %q", child.addr)
	}
	childBase := "http://" + child.addr
	for _, tc := range []struct {
		name, method, path string
		header             map[string]string
		want               int
	}{
		{"unauthenticated GET", "GET", "/", nil, http.StatusForbidden},
		{"unauthenticated bridge POST", "POST", previewBridgePath, map[string]string{"Content-Type": "text/plain"}, http.StatusForbidden},
		{"wrong token", "GET", "/", map[string]string{previewTokenHeader: "wrong-token"}, http.StatusForbidden},
		{"authenticated GET", "GET", "/", map[string]string{previewTokenHeader: child.token}, http.StatusOK},
		{"authenticated bridge POST", "POST", previewBridgePath, map[string]string{previewTokenHeader: child.token, "Content-Type": "application/json"}, http.StatusOK},
	} {
		if resp, body := previewRequest(t, tc.method, childBase+tc.path, tc.header, `{"id":"1"}`); resp.StatusCode != tc.want {
			t.Errorf("%s: got %d (%q), want %d", tc.name, resp.StatusCode, body, tc.want)
		}
	}
	_ = child.stdin.Close()
	select {
	case <-child.exited:
	case <-time.After(15 * time.Second):
		child.stop()
		t.Fatal("app kept running after stdin closed")
	}
}

func TestPreviewListensOnLoopbackOnly(t *testing.T) {
	ln := mustVal(listenPreview(0))(t)
	defer ln.Close()
	if addr := ln.Addr().(*net.TCPAddr); !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.Port == 0 {
		t.Fatalf("listening on %s", addr)
	}
	if _, err := listenPreview(70000); err == nil {
		t.Fatal("out-of-range port accepted")
	}
	for _, addr := range []net.Addr{
		&net.TCPAddr{IP: net.IPv4zero, Port: 8080},
		&net.TCPAddr{IP: net.ParseIP("192.168.1.20"), Port: 8080},
		&net.TCPAddr{IP: net.IPv6loopback, Port: 8080},
	} {
		if _, err := newPreviewServer(addr, previewShellOptions{}); err == nil {
			t.Errorf("preview server on %s allowed", addr)
		}
	}
}

func TestPreviewRefusesOtherHostsAndOrigins(t *testing.T) {
	s, origin := startTestPreview(t)
	for _, c := range []struct {
		name, method, path string
		header             map[string]string
		want               int
	}{
		{"rebinding host", "GET", "/", map[string]string{"Host": "attacker.example:" + s.port}, http.StatusForbidden},
		{"other port", "GET", previewShellPath, map[string]string{"Host": "127.0.0.1:1"}, http.StatusForbidden},
		{"localhost redirect", "GET", "/notes", map[string]string{"Host": "localhost:" + s.port}, http.StatusTemporaryRedirect},
		{"localhost post", "POST", "/notes", map[string]string{"Host": "localhost:" + s.port}, http.StatusForbidden},
		{"events other origin", "GET", "/__gofastr/events", map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		{"status cross-site", "GET", "/__gofastr/status", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"bridge no origin", "POST", previewBridgePath, nil, http.StatusForbidden},
		{"bridge other origin", "POST", previewBridgePath, map[string]string{"Origin": "http://localhost:" + s.port}, http.StatusForbidden},
		{"bridge GET", "GET", previewBridgePath, map[string]string{"Origin": origin}, http.StatusMethodNotAllowed},
		{"app post other origin", "POST", "/_mobile/actions", map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		// Only the preview's own endpoints are answered here. The rest of the prefix is the app's, which has not started in this test.
		{"app asset before the first build", "GET", "/__gofastr/runtime.js", nil, http.StatusServiceUnavailable},
		{"app asset post other origin", "POST", "/__gofastr/anything", map[string]string{"Origin": "https://attacker.example"}, http.StatusForbidden},
		{"status", "GET", "/__gofastr/status", map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, http.StatusOK},
	} {
		resp, body := previewRequest(t, c.method, origin+c.path, c.header, "{}")
		if resp.StatusCode != c.want {
			t.Errorf("%s: %d %q, want %d", c.name, resp.StatusCode, body, c.want)
		}
		if c.name == "localhost redirect" && resp.Header.Get("Location") != origin+"/notes" {
			t.Errorf("redirected to %q", resp.Header.Get("Location"))
		}
	}
}

func TestPreviewShellRendersChoicesAndEscapesErrors(t *testing.T) {
	s, origin := startTestPreview(t)
	evil := "screens.go:3:1: </pre><script>alert(1)</script> & \"quoted\""
	s.setStatus(previewStatus{State: "failed", Build: 2, Error: evil})
	resp, page := previewRequest(t, "GET", origin+previewShellPath, nil, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("shell: %d", resp.StatusCode)
	}
	assertContainsAll(t, "shell", page,
		`<option value="iphone" selected>iPhone (393 × 852)</option>`, `<option value="pixel">Pixel (412 × 915)</option>`,
		`<option value="responsive">Responsive (full window)</option>`, `<option value="dark" selected>Dark</option>`,
		`id="safe-top" type="number" min="0" max="200" step="1" value="59"`, `id="safe-bottom" type="number" min="0" max="200" step="1" value="34"`,
		`&lt;/pre&gt;&lt;script&gt;alert(1)&lt;/script&gt; &amp; &#34;quoted&#34;`, `<iframe id="app" title="Notes" src="/">`)
	assertNotContainsAny(t, "shell", page, "<script>alert(1)")
	_, after, ok1 := strings.Cut(page, `id="gofastr-preview-config">`)
	raw, _, ok2 := strings.Cut(after, "</script>")
	var config struct {
		Frames []previewFrame
		Status previewStatus
		Build  int
	}
	if !ok1 || !ok2 || json.Unmarshal([]byte(raw), &config) != nil || config.Status.Error != evil || config.Build != 2 || len(config.Frames) != 3 {
		t.Fatalf("config = %+v raw=%q", config, raw)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "'unsafe-inline'") {
		t.Fatalf("shell CSP = %q", csp)
	}
	if resp, body := previewRequest(t, "GET", origin+"/notes", nil, ""); resp.StatusCode != http.StatusServiceUnavailable || strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(1)") {
		t.Fatalf("unavailable page: %d\n%s", resp.StatusCode, body)
	}
	for _, asset := range []string{"/__gofastr/preview.js", "/__gofastr/preview.css"} {
		if r, body := previewRequest(t, "GET", origin+asset, nil, ""); r.StatusCode != http.StatusOK || body == "" {
			t.Errorf("%s: %d", asset, r.StatusCode)
		}
	}
}

func TestPreviewShellUpdatesBuildErrorsAsText(t *testing.T) {
	script := string(mustVal(previewAssets.ReadFile("preview/shell.js"))(t))
	assertContainsAll(t, "shell.js", script, "errorText.textContent = s.error || ''")
	assertNotContainsAny(t, "shell.js", script, "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write")
}

func TestPreviewEventsNotifyOpenPages(t *testing.T) {
	s, origin := startTestPreview(t)
	s.setStatus(previewStatus{State: "ready", Build: 1})
	req, _ := http.NewRequest("GET", origin+"/__gofastr/events", nil)
	req.Header.Set("Origin", origin)
	resp := mustVal(http.DefaultClient.Do(req))(t)
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type %q", resp.Header.Get("Content-Type"))
	}
	events := make(chan previewStatus, 8)
	go func() {
		defer close(events)
		for sc := bufio.NewScanner(resp.Body); sc.Scan(); {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var st previewStatus
				if json.Unmarshal([]byte(data), &st) == nil {
					events <- st
				}
			}
		}
	}()
	next := func() previewStatus {
		t.Helper()
		select {
		case st, ok := <-events:
			if !ok {
				t.Fatal("event stream ended")
			}
			return st
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return previewStatus{}
		}
	}
	if got := next(); got.State != "ready" || got.Build != 1 {
		t.Fatalf("first event %+v", got)
	}
	s.setStatus(previewStatus{State: "building", Build: 1})
	if got := next(); got.State != "building" {
		t.Fatalf("got %+v", got)
	}
	s.setStatus(previewStatus{State: "ready", Build: 2})
	if got := next(); got.State != "ready" || got.Build != 2 {
		t.Fatalf("reload event %+v", got)
	}
	s.close()
	select {
	case _, ok := <-events:
		for ok {
			_, ok = <-events
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream outlived close")
	}
}

func TestPreviewProxiesTheAppAndRelaysTheBridge(t *testing.T) {
	s, origin := startTestPreview(t)
	const secret = "test-session-secret"
	appSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defer appSrv.Close()
	s.setTarget(strings.TrimPrefix(appSrv.URL, "http://"), secret)
	resp, body := previewRequest(t, "GET", origin+"/notes?q=1", nil, "")
	if body != "page /notes?q=1 host "+s.host || resp.Header.Get("Content-Security-Policy") != "default-src 'self'; frame-ancestors 'self'; base-uri 'self'" ||
		resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" || resp.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("proxy: %q %v", body, resp.Header)
	}
	if resp, body = previewRequest(t, "POST", origin+previewBridgePath, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, `{"id":"r1"}`); resp.StatusCode != http.StatusOK || body != `{"id":"r1","echo":{"id":"r1"}}` {
		t.Fatalf("bridge: %d %q", resp.StatusCode, body)
	}
	s.setTarget("", "")
	if resp, _ := previewRequest(t, "POST", origin+previewBridgePath, map[string]string{"Origin": origin}, `{}`); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("bridge without app: %d", resp.StatusCode)
	}
}

func TestPreviewBridgeNavigationReplyServesReturnedDocument(t *testing.T) {
	s, origin := startTestPreview(t)
	appHits, html := 0, "<!doctype html><p>Title is required</p>"
	appSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == previewBridgePath {
			var req struct{ ID, URL string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			replyURL := origin + "/notes/new?e=1"
			if req.URL == "off-origin" {
				replyURL = "https://evil.example/phish"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": req.ID, "status": http.StatusUnprocessableEntity, "url": replyURL, "navigate": true,
				"headers": [][2]string{{"Content-Type", "text/html; charset=utf-8"}, {"Content-Security-Policy", "frame-ancestors 'none'"}, {"X-Frame-Options", "DENY"}},
				"body":    base64.StdEncoding.EncodeToString([]byte(html)),
			})
			return
		}
		appHits++
		io.WriteString(w, "live-get "+r.URL.RequestURI())
	}))
	defer appSrv.Close()
	s.setTarget(strings.TrimPrefix(appSrv.URL, "http://"), "tok")
	hdr := map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}
	resp, body := previewRequest(t, "POST", origin+previewBridgePath, hdr, `{"id":"r9","navigate":true}`)
	var nav struct {
		ID, URL, Error string
		Navigate       bool
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &nav) != nil || nav.ID != "r9" || !nav.Navigate || nav.URL != "/notes/new?e=1" || nav.Error != "" {
		t.Fatalf("unexpected nav reply: %d %s", resp.StatusCode, body)
	}
	resp, page := previewRequest(t, "GET", origin+nav.URL, nil, "")
	if resp.StatusCode != http.StatusUnprocessableEntity || page != html || resp.Header.Get("Content-Security-Policy") != "frame-ancestors 'self'" || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" || appHits != 0 {
		t.Fatalf("staged page: %d %q hdr=%v hits=%d", resp.StatusCode, page, resp.Header, appHits)
	}
	if resp, live := previewRequest(t, "GET", origin+nav.URL, nil, ""); resp.StatusCode != http.StatusOK || live != "live-get /notes/new?e=1" || appHits != 1 {
		t.Fatalf("second GET: %d %q hits=%d", resp.StatusCode, live, appHits)
	}
	// The app serves its own scripts and styles under /__gofastr/: they reach it, with its status.
	for _, asset := range []string{"/__gofastr/runtime.js?v=1", "/__gofastr/runtime/gfm-webview.js?v=2", "/__gofastr/comp/ui-confirm-dialog.css?v=3", "/__gofastr/manifest.js"} {
		if resp, live := previewRequest(t, "GET", origin+asset, nil, ""); resp.StatusCode != http.StatusOK || live != "live-get "+asset {
			t.Fatalf("app asset %s: %d %q", asset, resp.StatusCode, live)
		}
	}
	if resp, body = previewRequest(t, "POST", origin+previewBridgePath, hdr, `{"id":"r10","url":"off-origin","navigate":true}`); resp.StatusCode != http.StatusOK || !strings.Contains(body, "off-origin navigation reply refused") {
		t.Fatalf("off-origin nav reply not rejected: %d %s", resp.StatusCode, body)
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

// The device frame is 876 px tall with its bezel. In a shorter window it is
// drawn smaller, so the bottom of the app stays on screen.
func TestPreviewShellFitsTheDeviceInTheWindow(t *testing.T) {
	executable := browsersim.Browser("")
	if executable == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	_, origin := startTestPreview(t)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(executable), chromedp.NoSandbox, chromedp.Headless, chromedp.Flag("no-proxy-server", true))...)
	defer cancelAllocator()
	ctx, cancel := chromedp.NewContext(allocator)
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	type fit struct {
		Scale          string
		Bottom, Window float64
		FrameWidth     float64
	}
	measure := func(width, height int64) fit {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(width, height), chromedp.Navigate(origin+previewShellPath), chromedp.WaitVisible("#device")); err != nil {
			t.Fatal(err)
		}
		raw, err := chromedp.Run(ctx, chromedp.Evaluate[json.RawMessage](`(() => { const d = document.getElementById('device'); return {Scale: d.dataset.scale || '', Bottom: d.getBoundingClientRect().bottom, Window: innerHeight, FrameWidth: document.getElementById('app').clientWidth}; })()`))
		if err != nil {
			t.Fatal(err)
		}
		var got fit
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	short := measure(1280, 640)
	if short.Bottom > short.Window || short.Scale == "" || short.Scale >= "1" {
		t.Errorf("in a short window the device ends at %v of %v with scale %q", short.Bottom, short.Window, short.Scale)
	}
	if short.FrameWidth != 393 {
		t.Errorf("the page inside is %v px wide, want the frame's 393", short.FrameWidth)
	}
	if tall := measure(1280, 1200); tall.Scale != "1.000" || tall.Bottom > tall.Window {
		t.Errorf("in a tall window: %+v", tall)
	}
}
