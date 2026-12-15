package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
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

// previewOptions are the parsed flags.
type previewOptions struct {
	pkg, frame, appearance, style, route, out string
	port, safeTop, safeBottom                 int
	poll, settle                              time.Duration
	dry                                       bool
	frameGiven, appearanceGiven               bool
}

// previewCommand is the hook for "gofastr-native preview" and
// "gofastr-native dev --platform preview".
func previewCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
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
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, previewUsage) }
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
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, 0
		}
		return o, 2
	}
	fs.Visit(func(f *flag.Flag) {
		o.frameGiven = o.frameGiven || f.Name == "frame"
		o.appearanceGiven = o.appearanceGiven || f.Name == "appearance"
	})
	fail := func(message string) (previewOptions, int) {
		fmt.Fprintln(stderr, message)
		return o, 2
	}
	if fs.NArg() > 0 {
		return fail(fmt.Sprintf("unexpected arguments: %v", fs.Args()))
	}
	if o.pkg == "" {
		return fail("--pkg is required (the bind package, such as ./examples/starter/starter)")
	}
	frame, ok := previewFrameByID(o.frame)
	if !ok {
		return fail("--frame must be iphone, pixel or responsive")
	}
	switch o.appearance {
	case "system", "light", "dark":
	default:
		return fail("--appearance must be system, light or dark")
	}
	if o.style == "" {
		o.style = map[bool]string{true: "android", false: "ios"}[o.frame == "pixel"]
	}
	if o.style != "ios" && o.style != "android" {
		return fail("--style must be ios or android")
	}
	if o.port < 0 || o.port > 65535 {
		return fail("--port must be between 0 and 65535")
	}
	for _, inset := range []*int{&o.safeTop, &o.safeBottom} {
		if *inset > 200 {
			return fail("--safe-top and --safe-bottom must be between 0 and 200")
		}
	}
	if o.safeTop < 0 {
		o.safeTop = frame.SafeTop
	}
	if o.safeBottom < 0 {
		o.safeBottom = frame.SafeBottom
	}
	if !strings.HasPrefix(o.route, "/") || strings.HasPrefix(o.route, "//") || strings.HasPrefix(o.route, "/__gofastr") {
		return fail("--route must be an app path starting with a single /")
	}
	if o.poll < 50*time.Millisecond || o.poll > 10*time.Second {
		return fail("--poll must be between 50ms and 10s")
	}
	if o.settle < 0 || o.settle > 10*time.Second {
		return fail("--settle must be between 0 and 10s")
	}
	return o, 0
}

// devPreviewArgs reports whether dev was asked for --platform preview and
// returns the remaining arguments for previewCommand.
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
			if i+1 >= len(args) {
				return nil, false
			}
			value = args[i+1]
			if value != "preview" {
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

// previewTarget is the resolved --pkg.
type previewTarget struct {
	importPath, name, dir, moduleDir string
	native                           bool // InspectApp through the WebView renderer
}

// resolvePreviewTarget lists the package (with the gofastr_inspect tag, so
// an InspectApp behind it counts) and reads its exports from source.
func resolvePreviewTarget(ctx context.Context, dir, pkg string) (previewTarget, error) {
	mod := readOnlyModuleFlag(ctx, dir)
	list := exec.CommandContext(ctx, "go", "list", mod, "-tags", inspectTag, "-json", pkg)
	list.Dir = dir
	var out bytes.Buffer
	errs := &boundedBuffer{limit: 16 << 10}
	list.Stdout, list.Stderr = &out, errs
	if err := list.Run(); err != nil {
		return previewTarget{}, fmt.Errorf("go list %s: %v\n%s", pkg, err, errs.String())
	}
	var info inspectPackage
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		return previewTarget{}, fmt.Errorf("decode go list output: %w", err)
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
	exports := map[string]bool{}
	inspectApp := ""
	files := token.NewFileSet()
	for _, name := range info.GoFiles {
		parsed, err := parser.ParseFile(files, filepath.Join(info.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return previewTarget{}, err
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv != nil || !function.Name.IsExported() {
				continue
			}
			exports[function.Name.Name] = true
			if function.Name.Name == "InspectApp" {
				inspectApp = "invalid"
				if returnsNativeApp(parsed, function) {
					inspectApp = "ok"
				}
			}
		}
	}
	target := previewTarget{importPath: info.ImportPath, name: info.Name, dir: info.Dir, moduleDir: info.Module.Dir}
	has := func(names ...string) bool {
		for _, name := range names {
			if !exports[name] {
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
		return previewTarget{}, fmt.Errorf("%s is a native bind package without InspectApp; add func InspectApp() *nativeui.App (behind the %s build tag if you like) returning the started app, as gofastr-native init does", info.ImportPath, inspectTag)
	}
	return previewTarget{}, fmt.Errorf("%s exports neither the WebView contract (Start, Stop, Open, Bridge) nor Start, Stop and InspectApp", info.ImportPath)
}

// previewSession is one preview invocation.
type previewSession struct {
	ctx    context.Context
	out    io.Writer
	o      previewOptions
	dir    string // working directory for go commands; "" is the current one
	target previewTarget

	outDir, dataDir, work, exe string
	server                     *previewServer
	httpServer                 *http.Server

	mu       sync.Mutex
	child    *previewChild
	build    int // successful builds
	attempts int
	// startTimeout bounds the wait for a new app process to listen.
	startTimeout time.Duration
	// listening, if set, receives the shell URL once the server listens.
	listening func(url string)
}

func (s *previewSession) run() error {
	var err error
	if s.target, err = resolvePreviewTarget(s.ctx, s.dir, s.o.pkg); err != nil {
		return err
	}
	if s.outDir, err = filepath.Abs(s.resolve(s.o.out)); err != nil {
		return err
	}
	s.dataDir = filepath.Join(s.outDir, "data")
	s.work = filepath.Join(s.outDir, "work")
	s.exe = filepath.Join(s.outDir, executableName("preview-app"))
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
		fmt.Fprintf(s.out, "would run it with data in %s, then rebuild and restart it after each change\n", s.dataDir)
		fmt.Fprintln(s.out, "\n(dry run: nothing was executed)")
		return nil
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return err
	}
	ln, err := listenPreview(s.o.port)
	if err != nil {
		return err
	}
	s.server, err = newPreviewServer(ln.Addr(), previewShellOptions{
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
	queries := []watchQuery{{dir: s.dir, pattern: s.o.pkg}}
	exclude := []string{s.outDir}
	set, err := computeWatchSet(r, queries, exclude, "")
	if err != nil {
		return err
	}
	fmt.Fprintf(s.out, "watching %d directories and %d files\n", len(set.dirs), len(set.files))
	lastWatchError := ""
	loop := &devLoop{
		poll: s.o.poll, settle: s.o.settle, maxSettle: devMaxSettle,
		now: time.Now, sleep: sleepContext, out: s.out,
		scan:  func() map[string]stamp { return set.fingerprint() },
		build: s.iterate,
		refresh: func(base map[string]stamp) map[string]stamp {
			next, err := computeWatchSet(r, queries, exclude, "")
			if err != nil {
				if message := err.Error(); message != lastWatchError {
					fmt.Fprintf(s.out, "\nkeeping the previous watch set: %v\n", err)
					lastWatchError = message
				}
				return base
			}
			lastWatchError = ""
			if next.equal(set) {
				return base
			}
			base = rebase(base, set, next)
			set = next
			fmt.Fprintf(s.out, "now watching %d directories and %d files\n", len(set.dirs), len(set.files))
			return base
		},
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
		args = append(args, "-tags", inspectTag)
	}
	return append(args, "-o", s.exe+".next", s.target.importPath+"/"+previewMainDir)
}

// iterate is one rebuild and restart. A failed build leaves the running
// app alone and shows the compiler output in the page.
func (s *previewSession) iterate(ctx context.Context) error {
	started := time.Now()
	current := s.server.currentStatus()
	s.server.setStatus(previewStatus{State: "building", Build: current.Build})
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
	build.Dir = s.dir
	var output bytes.Buffer
	combined := io.MultiWriter(s.out, &output)
	build.Stdout, build.Stderr = combined, combined
	if err := build.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		message := strings.TrimSpace(output.String())
		if message == "" {
			message = err.Error()
		}
		s.server.setStatus(previewStatus{State: "failed", Build: current.Build, Error: message})
		return fmt.Errorf("build failed; the running app was left as it is")
	}
	s.stopChild()
	if err := os.Rename(s.exe+".next", s.exe); err != nil {
		s.server.setStatus(previewStatus{State: "failed", Build: current.Build, Error: err.Error()})
		return err
	}
	child, err := startPreviewChild(ctx, s.exe, []string{"-data", s.dataDir, "-origin", s.server.origin, "-platform", s.o.style}, s.dir, s.out, s.startTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.server.setStatus(previewStatus{State: "failed", Build: current.Build, Error: err.Error()})
		return err
	}
	s.mu.Lock()
	s.child = child
	s.build++
	number := s.build
	s.mu.Unlock()
	s.server.setTarget(child.addr, child.token)
	s.server.setStatus(previewStatus{State: "ready", Build: number})
	go s.watchChild(child)
	fmt.Fprintf(s.out, "\nready in %s: %s\n", time.Since(started).Round(10*time.Millisecond), s.server.URL())
	return nil
}

// watchChild reports an app process that exits on its own.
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
	s.server.setTarget("", "")
	message := "the app process exited: " + child.exitErr()
	if tail := strings.TrimSpace(child.output.String()); tail != "" {
		message += "\n\n" + tail
	}
	fmt.Fprintf(s.out, "\n%s\n", message)
	s.server.setStatus(previewStatus{State: "failed", Build: s.server.currentStatus().Build, Error: message})
}

func (s *previewSession) stopChild() {
	s.mu.Lock()
	child := s.child
	s.child = nil
	s.mu.Unlock()
	if child != nil {
		s.server.setTarget("", "")
		child.stop()
	}
}

func (s *previewSession) shutdown() {
	s.stopChild()
	if s.httpServer != nil {
		_ = shutdownPreview(s.httpServer, s.server)
	}
}

func (s *previewSession) exit(stderr io.Writer, err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(stderr, "\ngofastr-native preview: stopped")
		return 130
	default:
		fmt.Fprintf(stderr, "\ngofastr-native preview: %v\n", err)
		return 1
	}
}

// previewChild is one running app process.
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

// startPreviewChild starts exe, passes a per-process secret token over
// stdin, and waits until it prints the address it listens on. Its other
// output goes to out, prefixed with "app | ". stdin stays open: the child
// exits when it closes, so it never outlives the preview even if the
// preview is killed.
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
	listening := make(chan string, 1)
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		announced := false
		for scanner.Scan() {
			line := scanner.Text()
			if addr, ok := strings.CutPrefix(line, previewListening); ok && !announced {
				announced = true
				listening <- strings.TrimSpace(addr)
				continue
			}
			fmt.Fprintln(io.MultiWriter(logs, child.output), line)
		}
	}()
	go func() {
		<-copied
		err := cmd.Wait()
		child.mu.Lock()
		child.err = err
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

// stop asks the app to stop (closing stdin, and an interrupt where the
// platform has one), waits up to five seconds, then kills it. It returns
// once the process has exited.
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

// lockedWriter serializes writes from the build loop and app output.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// prefixWriter writes each line of output with a prefix.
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

// tailBuffer keeps the last limit bytes written to it.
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
