package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
)

const devUsage = `Usage:
  gofastr-native dev --platform android-emu|android-device|ios-sim|go|preview --pkg <bind package> [app flags]
                     [--poll 500ms] [--settle 400ms] [--test] [--no-checkpoint] [--dry-run]

dev builds, installs, and launches the app, then watches the Go packages it
imports. After a change it rebuilds and restarts the app. It is not hot
reload: navigation starts again at the root screen.

  --platform       android-emu, android-device or ios-sim (like run),
                   go: go vet and go build on every change, no device, or
                   preview: the browser preview (see gofastr-native preview --help)
  --test           also run go test ./... in the module before each build;
                   a failure skips the install
  --no-checkpoint  do not background the app before reinstalling it
  --poll           how often to check files (50ms-10s, default 500ms)
  --settle         quiet time after a change before building (0-10s,
                   default 400ms; at most 3s of continuous changes)
  --dry-run        print one iteration's steps and exit
  --device         pin a device for the whole session. For android-device,
                   use the exact USB or wireless serial from adb devices.

With --platform android-device:
  --logs           stream filtered logcat output from the pinned phone
  --screenshot     overwrite this PNG with the phone screen after each launch
  --wait           wait before each screenshot (default 8s)

App and feature flags match build and run.
dev always uses debug builds; release profile and signing flags do not apply.

What persists across a restart: the app data directory, so saved data and
checkpointed drafts. Before reinstalling, dev sends the app to the
background so the renderer checkpoints open editors, then waits 1.5s. That
is best effort: dev cannot confirm the checkpoint finished, so edits newer
than the last completed checkpoint can be lost. A failed build leaves the
installed app alone. dev never uninstalls, clears data, or force-stops.

Changes to the gofastr-native CLI, its bundled renderers, or host templates
are compiled into the running dev and need a dev restart.
`

const (
	devCheckpointWait = 1500 * time.Millisecond
	devMaxSettle      = 3 * time.Second
	signingMismatch   = "INSTALL_FAILED_UPDATE_INCOMPATIBLE"
)

func exitLoopCommand(cmd string, stderr io.Writer, err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		fmt.Fprintf(stderr, "\ngofastr-native %s: stopped\n", cmd)
		return 130
	default:
		fmt.Fprintf(stderr, "\ngofastr-native %s: %v\n", cmd, err)
		return 1
	}
}

func devCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if cmdflags.IsHelpArg(args) {
		fmt.Fprint(stdout, devUsage)
		return 0
	}
	fs := cmdflags.NewCmdFlagSet("dev", devUsage, stderr)
	f := registerBuildFlags(fs)
	poll := fs.Duration("poll", 500*time.Millisecond, "file check interval")
	settle := fs.Duration("settle", 400*time.Millisecond, "quiet time before a build")
	test := fs.Bool("test", false, "run go test ./... before each build")
	noCheckpoint := fs.Bool("no-checkpoint", false, "do not background the app before reinstalling")
	logs := fs.Bool("logs", false, "stream Android phone logs")
	if code, done := cmdflags.ParseCmdFlags(fs, args, stderr, true); done {
		return code
	}
	if code := f.validate("dev", stderr); code != 0 {
		return code
	}
	if *poll < 50*time.Millisecond || *poll > 10*time.Second {
		fmt.Fprintln(stderr, "--poll must be between 50ms and 10s")
		return 2
	}
	if *settle < 0 || *settle > 10*time.Second {
		fmt.Fprintln(stderr, "--settle must be between 0 and 10s")
		return 2
	}
	if *logs {
		stdout = &lockedWriter{w: stdout}
	}
	r := &runner{ctx: ctx, out: stdout, dryRun: *f.dry}
	a, code := f.resolveApp(r, stderr)
	if code != 0 {
		return code
	}
	s := &devSession{ctx: ctx, out: stdout, a: a, platform: *f.platform, phone: f.phone, pkg: *f.pkg, device: *f.device,
		dry: *f.dry, test: *test, checkpoint: !*noCheckpoint, logs: *logs, screenshot: *f.shot, wait: *f.wait}
	defer s.stopLogs()
	gomod, err := readOnlyOutput(r, "find the main module", "go", "env", "GOMOD")
	if gomod = strings.TrimSpace(gomod); err != nil || gomod == "" || gomod == os.DevNull || strings.EqualFold(gomod, "NUL") {
		fmt.Fprintln(stderr, "dev must run inside the Go module that holds --pkg")
		return 2
	}
	s.moduleRoot = filepath.Dir(gomod)
	if s.platform != "go" {
		if s.outDir, err = f.outputDir(); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	s.banner()
	if err := s.pinTarget(r); err != nil {
		return s.exit(stderr, err)
	}
	if s.dry {
		if s.platform != "go" {
			s.launched = true
		}
		if err := s.iterate(ctx); err != nil {
			return s.exit(stderr, err)
		}
		fmt.Fprintln(stdout, "\n(dry run: nothing was executed; dev would now watch for changes and repeat from the build step)")
		return 0
	}
	if s.platform != "go" {
		if err := os.MkdirAll(s.outDir, 0o700); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	queries := s.buildWatchQueries()
	if s.test {
		queries = append(queries, watchQuery{dir: s.moduleRoot, pattern: "./...", test: true})
	}
	var screenshot string
	if s.screenshot != "" {
		if screenshot, err = filepath.Abs(s.screenshot); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	loop, err := newWatchLoop(r, queries, []string{s.outDir}, screenshot, stdout, *poll, *settle, s.iterate)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return s.exit(stderr, loop.Run(ctx))
}

func (s *devSession) buildWatchQueries() []watchQuery {
	queries := []watchQuery{{pattern: s.pkg}}
	if s.a.IOSAppIntents != "" {
		queries = append(queries, watchQuery{pattern: s.a.IOSAppIntents})
	}
	return queries
}

type devSession struct {
	ctx        context.Context
	out        io.Writer
	a          app
	platform   string
	phone      bool
	pkg        string
	device     string
	dry        bool
	test       bool
	checkpoint bool
	logs       bool
	stopLogcat func()
	screenshot string
	wait       time.Duration
	moduleRoot string
	outDir     string

	sdk       androidSDK
	serial    string
	udid      string
	launched  bool
	iteration int
}

func (s *devSession) platformName() string {
	if s.phone {
		return "android-device"
	}
	return s.platform
}

func (s *devSession) banner() {
	fmt.Fprintf(s.out, "gofastr-native dev: %s (%s) from %s on %s\n", s.a.Name, s.a.ID, s.a.PkgPath, s.platformName())
	if s.platform == "go" {
		fmt.Fprintln(s.out, "Each change runs go vet and go build"+map[bool]string{true: ", then go test ./...", false: ""}[s.test]+". No device is used.")
		return
	}
	fmt.Fprintln(s.out, "Rebuild and restart, not hot reload: navigation resets to the root screen; saved data persists.")
	if s.checkpoint {
		fmt.Fprintln(s.out, "Before each reinstall the app is sent to the background so open editors checkpoint (best effort: edits newer than the last completed checkpoint can be lost).")
	} else {
		fmt.Fprintln(s.out, "--no-checkpoint: the app is reinstalled without backgrounding it first; unsaved edits since the last checkpoint are lost.")
	}
	fmt.Fprintln(s.out, "A failed build leaves the installed app alone. Changes to the gofastr-native CLI, renderers, or host templates need a dev restart.")
}

func (s *devSession) pinTarget(r *runner) error {
	switch s.platform {
	case "android-emu":
		sdk, err := findAndroidSDK(r.dryRun)
		if err != nil {
			return fmt.Errorf("%w (run: gofastr-native doctor --platform %s)", err, s.platformName())
		}
		serial, err := androidDevice(r, sdk, s.device, s.phone)
		if err != nil {
			return err
		}
		s.sdk, s.serial = sdk, serial
		label := serial
		if s.phone && !r.dryRun {
			if model, err := r.adbProbe(sdk.adb, "-s", serial, "shell", "getprop", "ro.product.model"); err == nil && strings.TrimSpace(model) != "" {
				label += " (" + strings.TrimSpace(model) + ")"
			}
		}
		fmt.Fprintf(s.out, "\ndevice pinned for this session: %s\n", label)
	case "ios-sim":
		listing, err := r.outputBytes("list the available simulators", []byte(`{"devices":{}}`), "xcrun", "simctl", "list", "devices", "available", "--json")
		if err != nil {
			return err
		}
		s.udid = "<simulator-udid>"
		if !r.dryRun {
			if s.udid, err = pickSimulator(listing, s.device); err != nil {
				return err
			}
		}
		fmt.Fprintf(s.out, "\nsimulator pinned for this session: %s\n", s.udid)
	}
	return nil
}

func (s *devSession) iterate(ctx context.Context) error {
	s.iteration++
	fmt.Fprintf(s.out, "\n== iteration %d ==\n", s.iteration)
	r := &runner{ctx: ctx, out: s.out, dryRun: s.dry}
	if s.platform == "go" {
		return s.goChecks(r)
	}
	if s.test {
		if err := s.goTest(r); err != nil {
			return fmt.Errorf("tests failed; nothing was built or installed: %w", err)
		}
	}
	var artifact string
	var err error
	if s.platform == "android-emu" {
		o := debugOptions()
		o.phone = s.phone
		artifact, err = buildAndroidProfile(r, s.a, s.outDir, o)
	} else {
		artifact, err = buildIOS(r, s.a, s.outDir)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("build failed; the installed app was left as it is: %w", err)
	}
	if s.platform == "android-emu" {
		return s.installAndroid(ctx, r, artifact)
	}
	if s.launched && s.checkpoint {
		s.checkpointApp(r)
	}
	return s.installIOS(ctx, r, artifact)
}

func (s *devSession) goChecks(r *runner) error {
	flags, err := debugTraceBindFlags(s.a.DebugTrace, false, s.a.Renderer)
	if err != nil {
		return err
	}
	for _, step := range []struct{ desc, cmd string }{
		{"vet the bind package", "vet"},
		{"build the bind package for this computer", "build"},
	} {
		if err := r.run(step.desc, "go", append(append([]string{step.cmd}, flags...), s.pkg)...); err != nil {
			return fmt.Errorf("go %s failed: %w", step.cmd, err)
		}
	}
	if s.test {
		if err := s.goTest(r); err != nil {
			return fmt.Errorf("tests failed: %w", err)
		}
	}
	fmt.Fprintln(s.out, "\nchecks passed")
	return nil
}

func (s *devSession) goTest(r *runner) error {
	tests := *r
	tests.dir = s.moduleRoot
	flags, err := debugTraceBindFlags(s.a.DebugTrace, false, s.a.Renderer)
	if err != nil {
		return err
	}
	err = tests.run("run the module's tests", "go", append(append([]string{"test"}, flags...), "./...")...)
	r.step = tests.step
	return err
}

func (s *devSession) checkpointApp(r *runner) {
	if s.dry {
		fmt.Fprintln(s.out, "\n(on rebuilds only; the first launch has nothing to checkpoint)")
	}
	var err error
	if s.platform == "android-emu" {
		err = r.run("background the app so open editors checkpoint (best effort)", s.sdk.adb, "-s", s.serial,
			"shell", "am", "start", "-W", "-a", "android.intent.action.MAIN", "-c", "android.intent.category.HOME")
	} else {
		err = r.run("background the app so open editors checkpoint (best effort)", "xcrun", "simctl", "launch", s.udid, "com.apple.Preferences")
	}
	if err != nil {
		fmt.Fprintf(s.out, "    (backgrounding failed: %v; installing without a checkpoint)\n", err)
		return
	}
	r.sleep(devCheckpointWait, "for the checkpoint (not confirmed; newer edits can be lost)")
}

type androidPackageState struct {
	present    bool
	lastUpdate string
}

func (s *devSession) androidPackage(ctx context.Context) (androidPackageState, error) {
	if s.dry {
		return androidPackageState{}, nil
	}
	query := runner{ctx: ctx}
	out, err := query.adbProbe(s.sdk.adb, "-s", s.serial, "shell", "dumpsys", "package", s.a.ID)
	if err != nil {
		return androidPackageState{}, err
	}
	return parseAndroidPackage(out, s.a.ID), nil
}

func parseAndroidPackage(dumpsys, id string) androidPackageState {
	var state androidPackageState
	scanner := bufio.NewScanner(strings.NewReader(dumpsys))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "Package ["+id+"]") {
			state.present = true
		}
		if value, ok := strings.CutPrefix(line, "lastUpdateTime="); ok && state.present && state.lastUpdate == "" {
			state.lastUpdate = value
		}
	}
	return state
}

func (s *devSession) reportInterruptedAndroid(before androidPackageState, probeErr error) {
	fmt.Fprintf(s.out, "\nInterrupted during install or launch on %s. Outcome UNKNOWN until checked; the device may still finish an install it already received.\n", s.serial)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	after, err := s.androidPackage(ctx)
	switch {
	case err != nil:
		fmt.Fprintf(s.out, "Read-only check failed (%v). Check with: %s -s %s shell dumpsys package %s\n", err, s.sdk.adb, s.serial, s.a.ID)
	case !after.present:
		fmt.Fprintf(s.out, "Read-only check: %s is not installed on %s right now.\n", s.a.ID, s.serial)
	case probeErr != nil || after.lastUpdate == "" || (before.present && before.lastUpdate == ""):
		fmt.Fprintln(s.out, "Read-only check: the app is installed, but there is no reliable update time comparison. The new build could not be confirmed.")
	case before.present && after.lastUpdate == before.lastUpdate:
		fmt.Fprintf(s.out, "Read-only check: the package manager still reports the earlier install (lastUpdateTime=%s).\n", after.lastUpdate)
	default:
		fmt.Fprintf(s.out, "Read-only check: the package manager reports an install at lastUpdateTime=%s, so the new build was installed. It may not have been launched.\n", after.lastUpdate)
	}
	fmt.Fprintln(s.out, "dev retried nothing and did not uninstall, clear data, or force-stop.")
}

func (s *devSession) installIOS(ctx context.Context, r *runner, appDir string) error {
	err := runIOS(r, s.a.forIOS(), appDir, runOpts{device: s.udid})
	s.launched = true
	if err == nil {
		fmt.Fprintf(s.out, "\nrestarted %s on %s\n", s.a.ID, s.udid)
		return nil
	}
	if ctx.Err() != nil {
		fmt.Fprintf(s.out, "\nInterrupted during install or launch on simulator %s. Outcome UNKNOWN until checked.\n", s.udid)
		check, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		query := runner{ctx: check}
		if path, err := query.quietOutput("xcrun", "simctl", "get_app_container", s.udid, s.a.ID, "app"); err == nil {
			fmt.Fprintf(s.out, "Read-only check: an app with this id is installed at %s; which build it is is not known.\n", strings.TrimSpace(path))
		} else {
			fmt.Fprintf(s.out, "Read-only check: no installed app with id %s was found (%v).\n", s.a.ID, err)
		}
		fmt.Fprintln(s.out, "dev retried nothing and did not uninstall or erase the simulator.")
		return ctx.Err()
	}
	return fmt.Errorf("install or launch failed; dev does not retry it. Save a change to try a new build: %w", err)
}

func (s *devSession) exit(stderr io.Writer, err error) int {
	return exitLoopCommand("dev", stderr, err)
}

type markerWriter struct {
	w       io.Writer
	needles []string
	found   map[string]bool
	tail    []byte
}

func (m *markerWriter) Write(p []byte) (int, error) {
	if m.found == nil {
		m.found = map[string]bool{}
	}
	window := append(append([]byte(nil), m.tail...), p...)
	longest := 0
	for _, needle := range m.needles {
		if bytes.Contains(window, []byte(needle)) {
			m.found[needle] = true
		}
		longest = max(longest, len(needle))
	}
	if keep := longest - 1; len(window) > keep {
		m.tail = append(m.tail[:0], window[len(window)-keep:]...)
	} else {
		m.tail = append(m.tail[:0], window...)
	}
	return m.w.Write(p)
}
