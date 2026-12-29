package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/previewhost"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

const previewUsage = `Usage:
  gofastr-native preview --pkg <bind package> [--port 0] [--frame iphone|pixel|responsive]
                         [--appearance system|light|dark] [--safe-top <px>] [--safe-bottom <px>]
                         [--style ios|android] [--out dist/preview] [--poll 500ms] [--settle 400ms] [--dry-run]
  gofastr-native dev --platform preview --pkg <bind package> [the same flags]

preview serves the app's pages through the WebView renderer on
http://127.0.0.1:<port>/__gofastr/preview, inside a phone-sized frame. It
watches the Go packages and embedded files the app builds from, rebuilds
after a change and restarts the app, and the open page reloads by itself.
A failed build is shown over the last working build until a fix compiles.
It binds 127.0.0.1 only and answers only requests addressed to it.

--pkg must export either
  the WebView contract: Start(dataDir, origin string) error, Stop() error,
  Open and Bridge (see examples/notes/notesmobile), or
  a native bind package's Start(dataDir string) error and Stop() error
  with InspectApp() *nativeui.App, optionally behind the gofastr_inspect
  build tag (apps from gofastr-native init include it).

  --port         port on 127.0.0.1 (default 0: any free port)
  --frame        iphone, pixel or responsive (default iphone)
  --appearance   system, light or dark (default system)
  --safe-top     top safe-area height in CSS pixels (default: the frame's)
  --safe-bottom  bottom safe-area height in CSS pixels (default: the frame's)
  --style        ios or android presentation for native packages
                 (default: android with --frame pixel, otherwise ios)
  --route        first app path to open (default /)
  --out          build output and preview data (default dist/preview)
  --poll         how often to check files (50ms-10s, default 500ms)
  --settle       quiet time after a change before building (0-10s, default 400ms)
  --dry-run      print the plan and exit

It is a browser preview, not WebKit, Android WebView, UIKit or Android
Views. Safe areas are drawn by the frame: env(safe-area-inset-*) reads 0
inside the page. Native-only services, extensions' native adapters and
device hardware are unavailable. Data persists in <out>/data across
rebuilds. Ctrl+C stops the app process and the server.
`

type previewOptions struct {
	pkg, frame, appearance, style, route, out string
	port, safeTop, safeBottom                 int
	poll, settle                              time.Duration
	dry                                       bool
	frameGiven, appearanceGiven               bool
}

func previewCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if cmdflags.IsHelpArg(args) {
		fmt.Fprint(stdout, previewUsage)
		return 0
	}
	o, code := parsePreviewFlags(args, stderr)
	if code != 0 {
		return code
	}
	session := &previewSession{ctx: ctx, out: &lockedWriter{w: stdout}, o: o}
	return session.exit(stderr, session.run())
}

func parsePreviewFlags(args []string, stderr io.Writer) (previewOptions, int) {
	fs := cmdflags.NewCmdFlagSet("preview", previewUsage, stderr)
	var o previewOptions
	fs.StringVar(&o.pkg, "pkg", "", "bind package")
	fs.IntVar(&o.port, "port", 0, "port on 127.0.0.1")
	fs.StringVar(&o.frame, "frame", "iphone", "device frame")
	fs.StringVar(&o.appearance, "appearance", "system", "system, light or dark")
	fs.IntVar(&o.safeTop, "safe-top", -1, "top safe area in CSS pixels")
	fs.IntVar(&o.safeBottom, "safe-bottom", -1, "bottom safe area in CSS pixels")
	fs.StringVar(&o.style, "style", "", "ios or android presentation")
	fs.StringVar(&o.route, "route", "/", "first app path")
	fs.StringVar(&o.out, "out", filepath.Join("dist", "preview"), "output directory")
	fs.DurationVar(&o.poll, "poll", 500*time.Millisecond, "file check interval")
	fs.DurationVar(&o.settle, "settle", 400*time.Millisecond, "quiet time before a build")
	fs.BoolVar(&o.dry, "dry-run", false, "print the plan")
	if code, done := cmdflags.ParseCmdFlags(fs, args, stderr, true); done {
		return o, code
	}
	fs.Visit(func(f *flag.Flag) {
		o.frameGiven = o.frameGiven || f.Name == "frame"
		o.appearanceGiven = o.appearanceGiven || f.Name == "appearance"
	})
	frame, ok := previewhost.PreviewFrameByID(o.frame)
	if o.style == "" {
		o.style = map[bool]string{true: "android", false: "ios"}[o.frame == "pixel"]
	}
	if err := cmdflags.FirstCheckErr(
		cmdflags.CheckRule{Bad: o.pkg == "", Msg: "--pkg is required (the bind package, such as ./examples/starter/starter)"},
		cmdflags.CheckRule{Bad: !ok, Msg: "--frame must be iphone, pixel or responsive"},
		cmdflags.CheckRule{Bad: o.appearance != "system" && o.appearance != "light" && o.appearance != "dark", Msg: "--appearance must be system, light or dark"},
		cmdflags.CheckRule{Bad: o.style != "ios" && o.style != "android", Msg: "--style must be ios or android"},
		cmdflags.CheckRule{Bad: o.port < 0 || o.port > 65535, Msg: "--port must be between 0 and 65535"},
		cmdflags.CheckRule{Bad: o.safeTop > 200 || o.safeBottom > 200, Msg: "--safe-top and --safe-bottom must be between 0 and 200"},
		cmdflags.CheckRule{Bad: !strings.HasPrefix(o.route, "/") || strings.HasPrefix(o.route, "//") || strings.HasPrefix(o.route, "/__gofastr"), Msg: "--route must be an app path starting with a single /"},
		cmdflags.CheckRule{Bad: o.poll < 50*time.Millisecond || o.poll > 10*time.Second, Msg: "--poll must be between 50ms and 10s"},
		cmdflags.CheckRule{Bad: o.settle < 0 || o.settle > 10*time.Second, Msg: "--settle must be between 0 and 10s"},
	); err != nil {
		fmt.Fprintln(stderr, err)
		return o, 2
	}
	if o.safeTop < 0 {
		o.safeTop = frame.SafeTop
	}
	if o.safeBottom < 0 {
		o.safeBottom = frame.SafeBottom
	}
	return o, 0
}

func devPreviewArgs(args []string) ([]string, bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return nil, false
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || name != "platform" {
			continue
		}
		if !hasValue {
			if i+1 >= len(args) || args[i+1] != "preview" {
				return nil, false
			}
			return append(append([]string(nil), args[:i]...), args[i+2:]...), true
		}
		if value != "preview" {
			return nil, false
		}
		return append(append([]string(nil), args[:i]...), args[i+1:]...), true
	}
	return nil, false
}

type previewTarget struct {
	importPath, name, dir, moduleDir string
	native                           bool
}

func resolvePreviewTarget(ctx context.Context, dir, pkg string) (previewTarget, error) {
	info, _, diag, err := inspectcmd.ListInspectPackage(ctx, dir, pkg, 16<<10)
	if err != nil {
		if diag != "" || !strings.HasPrefix(err.Error(), "decode go list output:") {
			return previewTarget{}, fmt.Errorf("go list %s: %v\n%s", pkg, err, diag)
		}
		return previewTarget{}, err
	}
	if info.Error != nil {
		return previewTarget{}, fmt.Errorf("go list %s: %s", pkg, strings.TrimSpace(info.Error.Err))
	}
	if info.Name == "main" {
		return previewTarget{}, fmt.Errorf("%s is a main package; point --pkg at the package gomobile binds", info.ImportPath)
	}
	if info.Module == nil || !info.Module.Main || info.Module.Dir == "" {
		return previewTarget{}, fmt.Errorf("%s is not in the current module; run preview from the module that contains it", info.ImportPath)
	}
	exports, inspectApp, err := inspectcmd.ScanPackageExports(info.Dir, info.GoFiles, true)
	if err != nil {
		return previewTarget{}, err
	}
	target := previewTarget{importPath: info.ImportPath, name: info.Name, dir: info.Dir, moduleDir: info.Module.Dir}
	has := func(names ...string) bool {
		for _, n := range names {
			if !exports[n] {
				return false
			}
		}
		return true
	}
	switch {
	case has("Start", "Stop", "Open", "Bridge"):
		return target, nil
	case has("Start", "Stop") && inspectApp == "ok":
		target.native = true
		return target, nil
	case inspectApp == "invalid":
		return previewTarget{}, fmt.Errorf("%s exports InspectApp with the wrong signature; want func InspectApp() *nativeui.App", info.ImportPath)
	case has("Start", "Stop", "Root", "Command"):
		return previewTarget{}, fmt.Errorf("%s is a native bind package without InspectApp; add func InspectApp() *nativeui.App (behind the %s build tag if you like) returning the started app, as gofastr-native init does", info.ImportPath, inspectcmd.InspectTag)
	}
	return previewTarget{}, fmt.Errorf("%s exports neither the WebView contract (Start, Stop, Open, Bridge) nor Start, Stop and InspectApp", info.ImportPath)
}

type previewSession struct {
	ctx        context.Context
	out        io.Writer
	o          previewOptions
	dir        string
	target     previewTarget
	outDir     string
	dataDir    string
	work       string
	exe        string
	server     *previewhost.PreviewServer
	httpServer *http.Server

	mu           sync.Mutex
	child        *previewChild
	build        int
	attempts     int
	startTimeout time.Duration
	listening    func(url string)
}

func (s *previewSession) run() error {
	var err error
	if s.target, err = resolvePreviewTarget(s.ctx, s.dir, s.o.pkg); err != nil {
		return err
	}
	if s.outDir, err = filepath.Abs(s.resolve(s.o.out)); err != nil {
		return err
	}
	s.dataDir, s.work, s.exe = filepath.Join(s.outDir, "data"), filepath.Join(s.outDir, "work"), filepath.Join(s.outDir, projectfs.ExecutableName("preview-app"))
	if s.startTimeout == 0 {
		s.startTimeout = 60 * time.Second
	}
	mode := "WebView contract"
	if s.target.native {
		mode = "InspectApp through the WebView renderer (" + s.o.style + " presentation)"
	}
	fmt.Fprintf(s.out, "gofastr-native preview: %s (%s)\n", s.target.importPath, mode)
	if s.o.dry {
		fmt.Fprintf(s.out, "\nwould listen on 127.0.0.1:%d and serve /__gofastr/preview\n", s.o.port)
		fmt.Fprintf(s.out, "would generate %s and build it with:\n    $ %s\n", filepath.Join(s.work, "main.go"), shellJoin("go", s.buildArgs()))
		fmt.Fprintf(s.out, "would run it with data in %s, then rebuild and restart it after each change\n\n(dry run: nothing was executed)\n", s.dataDir)
		return nil
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return err
	}
	ln, err := previewhost.ListenPreview(s.o.port)
	if err != nil {
		return err
	}
	s.server, err = previewhost.NewPreviewServer(ln.Addr(), previewhost.PreviewShellOptions{
		Name: s.target.name, Frame: s.o.frame, FrameFixed: s.o.frameGiven,
		Appearance: s.o.appearance, AppearanceFixed: s.o.appearanceGiven,
		SafeTop: s.o.safeTop, SafeBottom: s.o.safeBottom, Start: s.o.route,
	})
	if err != nil {
		ln.Close()
		return err
	}
	s.httpServer = &http.Server{Handler: s.server, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- s.httpServer.Serve(ln) }()
	fmt.Fprintf(s.out, "\nopen %s\n", s.server.URL())
	defer s.shutdown()
	if s.listening != nil {
		s.listening(s.server.URL())
	}

	r := &runner{ctx: s.ctx, out: s.out, dir: s.dir}
	loop, err := newWatchLoop(r, []watchQuery{{dir: s.dir, pattern: s.o.pkg}}, []string{s.outDir}, "", s.out, s.o.poll, s.o.settle, s.iterate)
	if err != nil {
		return err
	}
	loopDone := make(chan error, 1)
	go func() { loopDone <- loop.Run(s.ctx) }()
	select {
	case err := <-loopDone:
		return err
	case err := <-served:
		return fmt.Errorf("preview server stopped: %w", err)
	}
}

func (s *previewSession) resolve(path string) string {
	if filepath.IsAbs(path) || s.dir == "" {
		return path
	}
	return filepath.Join(s.dir, path)
}

func (s *previewSession) buildArgs() []string {
	args := []string{"build", "-overlay", filepath.Join(s.work, "overlay.json")}
	if s.target.native {
		args = append(args, "-tags", inspectcmd.InspectTag)
	}
	return append(args, "-o", s.exe+".next", s.target.importPath+"/"+previewMainDir)
}

func (s *previewSession) iterate(ctx context.Context) error {
	started := time.Now()
	current := s.server.CurrentStatus()
	s.server.SetStatus(previewhost.PreviewStatus{State: "building", Build: current.Build})
	s.attempts++
	fmt.Fprintf(s.out, "\n== build %d ==\n", s.attempts)
	source, err := previewChildSource(s.target.importPath, s.target.name, s.target.native)
	if err != nil {
		return err
	}
	if _, err := writePreviewChild(source, s.target.dir, s.work); err != nil {
		return err
	}
	build := exec.CommandContext(ctx, "go", s.buildArgs()...)
	build.WaitDelay = 5 * time.Second
	build.Dir = s.dir
	var output bytes.Buffer
	combined := io.MultiWriter(s.out, &output)
	build.Stdout, build.Stderr = combined, combined
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.server.SetStatus(previewhost.PreviewStatus{State: "failed", Build: current.Build, Error: cmdflags.FirstNonEmpty(strings.TrimSpace(output.String()), err.Error())})
		return fmt.Errorf("build failed; the running app was left as it is")
	}
	s.stopChild()
	if err := os.Rename(s.exe+".next", s.exe); err != nil {
		s.server.SetStatus(previewhost.PreviewStatus{State: "failed", Build: current.Build, Error: err.Error()})
		return err
	}
	child, err := startPreviewChild(ctx, s.exe, []string{"-data", s.dataDir, "-origin", s.server.Origin, "-platform", s.o.style}, s.dir, s.out, s.startTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.server.SetStatus(previewhost.PreviewStatus{State: "failed", Build: current.Build, Error: err.Error()})
		return err
	}
	s.mu.Lock()
	s.child = child
	s.build++
	number := s.build
	s.mu.Unlock()
	s.server.SetTarget(child.addr, child.token)
	s.server.SetStatus(previewhost.PreviewStatus{State: "ready", Build: number})
	go s.watchChild(child)
	fmt.Fprintf(s.out, "\nready in %s: %s\n", time.Since(started).Round(10*time.Millisecond), s.server.URL())
	return nil
}

func (s *previewSession) watchChild(child *previewChild) {
	<-child.exited
	s.mu.Lock()
	current := s.child == child
	if current {
		s.child = nil
	}
	s.mu.Unlock()
	if !current || child.stopping() {
		return
	}
	s.server.SetTarget("", "")
	message := "the app process exited: " + child.exitErr()
	if tail := strings.TrimSpace(child.output.String()); tail != "" {
		message += "\n\n" + tail
	}
	fmt.Fprintf(s.out, "\n%s\n", message)
	s.server.SetStatus(previewhost.PreviewStatus{State: "failed", Build: s.server.CurrentStatus().Build, Error: message})
}

func (s *previewSession) stopChild() {
	s.mu.Lock()
	child := s.child
	s.child = nil
	s.mu.Unlock()
	if child != nil {
		s.server.SetTarget("", "")
		child.stop()
	}
}

func (s *previewSession) shutdown() {
	s.stopChild()
	if s.httpServer != nil {
		_ = previewhost.ShutdownPreview(s.httpServer, s.server)
	}
}

func (s *previewSession) exit(stderr io.Writer, err error) int {
	return exitLoopCommand("preview", stderr, err)
}

type previewChild struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	addr   string
	token  string
	exited chan struct{}
	output *tailBuffer

	mu      sync.Mutex
	err     error
	stopped bool
}

func newPreviewToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func startPreviewChild(ctx context.Context, exe string, args []string, dir string, out io.Writer, timeout time.Duration) (*previewChild, error) {
	token, err := newPreviewToken()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	child := &previewChild{cmd: cmd, stdin: stdin, token: token, exited: make(chan struct{}), output: &tailBuffer{limit: 16 << 10}}
	logs := &prefixWriter{out: out, prefix: "app | "}
	cmd.Stderr = io.MultiWriter(logs, child.output)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	listening, copied := make(chan string, 1), make(chan struct{})
	go func() {
		defer close(copied)
		if err := readPreviewOutput(stdout, io.MultiWriter(logs, child.output), listening); err != nil {
			child.mu.Lock()
			child.err = fmt.Errorf("read preview output: %w", err)
			child.mu.Unlock()
			_ = cmd.Process.Kill()
		}
	}()
	go func() {
		<-copied
		err := cmd.Wait()
		child.mu.Lock()
		if child.err == nil {
			child.err = err
		}
		child.mu.Unlock()
		close(child.exited)
	}()
	if _, err := io.WriteString(stdin, token+"\n"); err != nil {
		child.stop()
		return nil, fmt.Errorf("send preview token: %w", err)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case addr := <-listening:
		child.addr = addr
		return child, nil
	case <-child.exited:
		return nil, fmt.Errorf("the app process exited before it was ready: %s\n\n%s", child.exitErr(), strings.TrimSpace(child.output.String()))
	case <-timer.C:
		child.stop()
		return nil, fmt.Errorf("the app process did not start listening within %s\n\n%s", timeout, strings.TrimSpace(child.output.String()))
	case <-ctx.Done():
		child.stop()
		return nil, ctx.Err()
	}
}

// Keep draining after readiness. An oversized log line can otherwise block
// the app on its next write. Never parse a continuation as a new announcement.
func readPreviewOutput(stdout io.Reader, logs io.Writer, listening chan<- string) error {
	reader := bufio.NewReaderSize(stdout, 1<<20)
	skipping := false
	for {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			skipping = true
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		if !skipping && len(line) > 0 {
			text := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
			if addr, ok := strings.CutPrefix(text, previewListening); ok && listening != nil {
				listening <- strings.TrimSpace(addr)
				listening = nil
			} else {
				fmt.Fprintln(logs, text)
			}
		}
		if err == io.EOF {
			return nil
		}
		skipping = false
	}
}

func (c *previewChild) exitErr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		return "exit status 0"
	}
	return c.err.Error()
}

func (c *previewChild) stopping() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

func (c *previewChild) stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	_ = c.stdin.Close()
	if runtime.GOOS != "windows" {
		_ = c.cmd.Process.Signal(os.Interrupt)
	}
	select {
	case <-c.exited:
		return
	case <-time.After(5 * time.Second):
	}
	_ = c.cmd.Process.Kill()
	<-c.exited
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

type prefixWriter struct {
	mu      sync.Mutex
	out     io.Writer
	prefix  string
	midLine bool
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var b bytes.Buffer
	for _, c := range p {
		if !w.midLine {
			b.WriteString(w.prefix)
			w.midLine = true
		}
		b.WriteByte(c)
		if c == '\n' {
			w.midLine = false
		}
	}
	if _, err := w.out.Write(b.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
