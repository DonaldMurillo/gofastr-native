package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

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
		{},
		{"--pkg", "./app", "--frame", "ipad"},
		{"--pkg", "./app", "--appearance", "sepia"},
		{"--pkg", "./app", "--style", "web"},
		{"--pkg", "./app", "--port", "-1"},
		{"--pkg", "./app", "--port", "65536"},
		{"--pkg", "./app", "--safe-top", "201"},
		{"--pkg", "./app", "--route", "https://example.com/"},
		{"--pkg", "./app", "--route", "//example.com/"},
		{"--pkg", "./app", "--route", "/__gofastr/preview"},
		{"--pkg", "./app", "--poll", "1ms"},
		{"--pkg", "./app", "extra"},
	} {
		var stderr bytes.Buffer
		if _, code := parsePreviewFlags(args, &stderr); code != 2 || stderr.Len() == 0 {
			t.Errorf("%v: code %d %q, want a usage error", args, code, stderr.String())
		}
	}
}

func TestDevPlatformPreviewDelegates(t *testing.T) {
	for _, c := range []struct {
		args []string
		want []string
		ok   bool
	}{
		{[]string{"--platform", "preview", "--pkg", "./app"}, []string{"--pkg", "./app"}, true},
		{[]string{"--pkg", "./app", "-platform=preview", "--port", "9"}, []string{"--pkg", "./app", "--port", "9"}, true},
		{[]string{"--platform", "go", "--pkg", "./app"}, nil, false},
		{[]string{"--platform=android-emu"}, nil, false},
		{[]string{"--platform"}, nil, false},
		{[]string{"--", "--platform", "preview"}, nil, false},
	} {
		got, ok := devPreviewArgs(c.args)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%v -> %v %v, want %v %v", c.args, got, ok, c.want, c.ok)
		}
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"dev", "--platform", "preview", "--pkg", "../../examples/starter/starter", "--dry-run"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("dev --platform preview --dry-run: %d\n%s%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{"InspectApp through the WebView renderer", "127.0.0.1:0", "-tags gofastr_inspect", previewMainDir, "dry run: nothing was executed"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("plan is missing %q:\n%s", want, stdout.String())
		}
	}
}

// previewModule writes a module with a stdlib-only package implementing
// the WebView contract, which serves page as its only page.
func previewModule(t *testing.T, page string) (dir, source string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/previewfixture\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source = filepath.Join(dir, "app", "app.go")
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	writePreviewFixture(t, source, page)
	return dir, source
}

func writePreviewFixture(t *testing.T, path, page string) {
	t.Helper()
	content := `package app

import (
	"errors"
	"strings"
)

var origin string

func Start(dataDir, o string) error {
	if o == "" {
		return errors.New("no origin")
	}
	origin = o
	return nil
}

func Stop() error { return nil }

type Stream struct {
	Status  int
	Headers string
	r       *strings.Reader
}

func (s *Stream) Read(max int) ([]byte, error) {
	b := make([]byte, max)
	n, err := s.r.Read(b)
	return b[:n], err
}

func (s *Stream) Close() error { return nil }

func Open(method, url, headers string, body []byte) (*Stream, error) {
	return &Stream{Status: 200, Headers: "Content-Type: text/plain\nContent-Security-Policy: frame-ancestors 'none'\n", r: strings.NewReader(page + " " + method + " " + url)}, nil
}

func Bridge(msg string) string { return msg }

const page = ` + "`" + page + "`\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolvePreviewTarget(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir, _ := previewModule(t, "v1")
	target, err := resolvePreviewTarget(context.Background(), dir, "./app")
	if err != nil {
		t.Fatal(err)
	}
	if target.native || target.importPath != "example.com/previewfixture/app" || target.name != "app" {
		t.Fatalf("target %+v", target)
	}
	native, err := resolvePreviewTarget(context.Background(), "", "../../examples/starter/starter")
	if err != nil {
		t.Fatal(err)
	}
	if !native.native {
		t.Fatal("the starter's InspectApp under gofastr_inspect was not found")
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "app.go"), []byte("package app\n\nfunc Start(string) error { return nil }\nfunc Stop() error { return nil }\nfunc Root() string { return \"/\" }\nfunc Command(string) (string, error) { return \"\", nil }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePreviewTarget(context.Background(), dir, "./app"); err == nil || !strings.Contains(err.Error(), "without InspectApp") {
		t.Fatalf("native package without InspectApp: %v", err)
	}
}

// The whole loop: first build, an edit that reloads, a failed build that
// keeps the running app, a fix, and shutdown that leaves no process.
func TestPreviewRebuildsReloadsAndStopsCleanly(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and runs a preview app")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	dir, source := previewModule(t, "version-one")
	out := filepath.Join(t.TempDir(), "preview")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	urls := make(chan string, 1)
	var logs bytes.Buffer
	session := &previewSession{
		ctx: ctx, out: &lockedWriter{w: &logs}, dir: dir,
		o: previewOptions{pkg: "./app", frame: "iphone", appearance: "system", style: "ios", route: "/", out: out,
			safeTop: 59, safeBottom: 34, poll: 50 * time.Millisecond, settle: 50 * time.Millisecond},
		listening: func(url string) { urls <- url },
	}
	done := make(chan error, 1)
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
	status := func() previewStatus {
		response, err := http.Get(origin + "/__gofastr/status")
		if err != nil {
			return previewStatus{}
		}
		defer response.Body.Close()
		var s previewStatus
		_ = json.NewDecoder(response.Body).Decode(&s)
		return s
	}
	waitFor := func(what string, ok func(previewStatus) bool) previewStatus {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			if s := status(); ok(s) {
				return s
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s; status %+v\n%s", what, status(), logs.String())
		return previewStatus{}
	}
	page := func(path string) string {
		t.Helper()
		response, body := previewRequest(t, "GET", origin+path, nil, "")
		if response.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, response.StatusCode, body)
		}
		if response.Header.Get("Content-Security-Policy") != "frame-ancestors 'self'" {
			t.Fatalf("CSP %q", response.Header.Get("Content-Security-Policy"))
		}
		return body
	}

	waitFor("the first build", func(s previewStatus) bool { return s.State == "ready" && s.Build == 1 })
	if got := page("/items?x=1"); got != "version-one GET "+origin+"/items?x=1" {
		t.Fatalf("first page %q", got)
	}
	session.mu.Lock()
	first := session.child.cmd.Process.Pid
	session.mu.Unlock()

	writePreviewFixture(t, source, "version-two")
	waitFor("the rebuild", func(s previewStatus) bool { return s.State == "ready" && s.Build == 2 })
	if got := page("/"); !strings.HasPrefix(got, "version-two ") {
		t.Fatalf("page after the edit %q", got)
	}
	if processAlive(first) {
		t.Fatal("the first app process outlived its replacement")
	}

	if err := os.WriteFile(source, []byte("package app\n\nfunc Start(dataDir, o string) error { return \"</pre><script>\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := waitFor("the failed build", func(s previewStatus) bool { return s.State == "failed" })
	if failed.Build != 2 || !strings.Contains(failed.Error, "</pre><script>") {
		t.Fatalf("failed status %+v", failed)
	}
	// The last good build keeps serving while the error is shown.
	if got := page("/"); !strings.HasPrefix(got, "version-two ") {
		t.Fatalf("page during the failure %q", got)
	}
	_, shellPage := previewRequest(t, "GET", shell, nil, "")
	if strings.Contains(shellPage, "<script>\"") || !strings.Contains(shellPage, "&lt;/pre&gt;&lt;script&gt;") {
		t.Fatal("the shell did not escape the compiler output")
	}

	writePreviewFixture(t, source, "version-three")
	waitFor("recovery", func(s previewStatus) bool { return s.State == "ready" && s.Build == 3 })
	if got := page("/"); !strings.HasPrefix(got, "version-three ") {
		t.Fatalf("page after the fix %q", got)
	}
	session.mu.Lock()
	last := session.child.cmd.Process.Pid
	session.mu.Unlock()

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
		t.Fatal("the app process outlived the preview")
	}
	if _, err := http.Get(origin + "/__gofastr/status"); err == nil {
		t.Fatal("the preview server still answers after stopping")
	}
}

// processAlive reports whether pid still runs. A reaped child no longer
// exists, so signal 0 fails.
func processAlive(pid int) bool {
	if runtime.GOOS == "windows" {
		return false // FindProcess opens a handle; exit was already awaited
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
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
	source, err := previewChildSource("example.com/previewfixture/app", "app", false)
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := writePreviewChild(source, filepath.Join(dir, "app"), work)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(work, executableName("app"))
	build := exec.Command("go", "build", "-overlay", overlay, "-o", exe, "example.com/previewfixture/app/"+previewMainDir)
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	child, err := startPreviewChild(context.Background(), exe, []string{"-data", filepath.Join(t.TempDir(), "data"), "-origin", "http://127.0.0.1:1"}, dir, io.Discard, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.stop)
	host, port, err := net.SplitHostPort(child.addr)
	if err != nil || host != "127.0.0.1" || port == "" || port == "0" {
		t.Fatalf("child announced %q, want 127.0.0.1 and an assigned port", child.addr)
	}
	// Direct requests to the child port without the per-process token are refused.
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
		resp, body := previewRequest(t, tc.method, childBase+tc.path, tc.header, `{"id":"1"}`)
		if resp.StatusCode != tc.want {
			t.Errorf("%s: got %d (%q), want %d", tc.name, resp.StatusCode, body, tc.want)
		}
	}
	// What happens when the preview dies without stopping its app: the
	// pipe closes and the app exits on its own.
	_ = child.stdin.Close()
	select {
	case <-child.exited:
	case <-time.After(15 * time.Second):
		child.stop()
		t.Fatal("the app kept running after stdin closed")
	}
}
