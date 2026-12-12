package tui

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	tuiapp "github.com/DonaldMurillo/gofastr-native/tui/app"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/term"
)

func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no PTY available: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slave.Close() })
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Fatal(err)
	}
	return master, slave
}

func TestRunPanicRestoresTerminal(t *testing.T) {
	const panicStage = "GOFASTR_TEST_TUI_PANIC_STAGE"
	if stage := os.Getenv(panicStage); stage != "" {
		testRunPanic(t, stage)
		return
	}
	for _, stage := range []string{"start", "root", "command", "loop", "disconnect"} {
		t.Run(stage, func(t *testing.T) {
			master, slave := openTestPTY(t)
			before, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
			if err != nil {
				t.Fatal(err)
			}
			terminalOutput := make(chan string, 1)
			go func() {
				data, _ := io.ReadAll(master)
				terminalOutput <- string(data)
			}()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRunPanicRestoresTerminal$")
			cmd.Env = append(os.Environ(), panicStage+"="+stage)
			cmd.Stdin = slave
			output, runErr := cmd.CombinedOutput()
			after, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
			if err != nil {
				t.Fatal(err)
			}
			if *before != *after {
				t.Error("PTY settings were not restored")
			}
			slave.Close()
			var raw string
			select {
			case raw = <-terminalOutput:
			case <-time.After(3 * time.Second):
				t.Fatal("PTY output did not drain")
			}
			for _, seq := range []string{term.AltScreen.Enable, term.AltScreen.Disable, term.FocusEvents.Disable} {
				if !strings.Contains(raw, seq) {
					t.Errorf("PTY output lacks %q", seq)
				}
			}
			if runErr != nil {
				t.Fatalf("child failed: %v\n%s", runErr, output)
			}
		})
	}
}

func testRunPanic(t *testing.T, stage string) {
	t.Helper()
	before, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := term.OpenFiles(os.Stdin, os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	var loop *tuiapp.App
	stops, disconnects := 0, 0
	app := App{
		Start: func(string) error {
			if stage == "start" {
				panic(stage)
			}
			return nil
		},
		Root: func() string {
			if stage == "root" {
				panic(stage)
			}
			return "/home"
		},
		Stop: func() error {
			stops++
			if stage == "disconnect" {
				restored, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS)
				if err != nil {
					t.Errorf("read terminal settings during Stop: %v", err)
				} else if *restored != *before {
					t.Error("Stop ran before the terminal was restored")
				}
			}
			return nil
		},
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			switch cmd.Kind {
			case "hello":
				return `{"version":1,"connection":"conn"}`, nil
			case "open":
				switch stage {
				case "command":
					panic(stage)
				case "loop":
					loop.Post(func() { panic(stage) })
				case "disconnect":
					loop.Quit()
				}
			case "disconnect":
				disconnects++
				if stage == "disconnect" {
					panic(stage)
				}
			}
			return `{"version":1}`, nil
		},
	}
	var runErr error
	failure := func() (failure any) {
		defer func() { failure = recover() }()
		runErr = Run(app, Options{DataDir: t.TempDir(), AppOptions: tuiapp.Options{
			Terminal:     terminal,
			ProbeTimeout: time.Millisecond,
			Start:        func(a *tuiapp.App) { loop = a },
		}})
		return nil
	}()
	if failure != stage {
		t.Errorf("panic = %v, want %q (Run error: %v)", failure, stage, runErr)
	}
	wantDisconnects := 1
	if stage == "start" || stage == "root" {
		wantDisconnects = 0
	}
	if stops != 1 || disconnects != wantDisconnects {
		t.Errorf("Stop ran %d times, disconnect ran %d times, want 1 and %d", stops, disconnects, wantDisconnects)
	}
}

func TestRunClipboardRequiresFocus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events string
		optIn  bool
		want   nativeui.EffectStatus
	}{
		{"before focus", "", true, nativeui.EffectDenied},
		{"focused", "\x1b[I", true, nativeui.EffectCompleted},
		{"focused without copy opt-in", "\x1b[I", false, nativeui.EffectCompleted},
		{"after focus loss", "\x1b[I\x1b[O", true, nativeui.EffectDenied},
		{"default clipboard before focus", "", false, ""},
		{"default clipboard after focus loss", "\x1b[I\x1b[O", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, slave := openTestPTY(t)
			terminal, err := term.OpenFiles(slave, slave)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { terminal.Close() })
			results := make(chan nativeui.ServiceResult, 1)
			ui, err := nativeui.New("/home", nativeui.Route{
				Path: "/home",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Clipboard", Text: "Clipboard fixture", Actions: []nativeui.Action{{ID: "paste", Label: "Paste", Primary: true}}}, nil
				},
				Actions: map[string]nativeui.Handle{
					"paste": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Service: &nativeui.ServiceRequest{
							ID:        "paste-result",
							Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead},
						}}, nil
					},
				},
				Services: map[string]nativeui.ServiceRespond{
					"paste-result": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
						results <- result
						return nativeui.Result{}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			app, _, _ := newRuntimeApp(t, ui, nil)
			var calls, focusReports int
			ready := make(chan struct{})
			exitedOutput := make(chan string, 1)
			go func() {
				buf := make([]byte, 4096)
				var output strings.Builder
				for {
					n, err := master.Read(buf)
					output.Write(buf[:n])
					if err != nil {
						exitedOutput <- output.String()
						return
					}
					if strings.Contains(output.String(), "Paste") {
						close(ready)
						rest, _ := io.ReadAll(master)
						output.Write(rest)
						exitedOutput <- output.String()
						return
					}
				}
			}()
			signals := make(chan os.Signal, 1)
			done := make(chan error, 1)
			opts := Options{
				DataDir:          t.TempDir(),
				EnableOSC52Write: tc.optIn,
				AppOptions: tuiapp.Options{
					Terminal:     terminal,
					Signals:      signals,
					ProbeTimeout: time.Millisecond,
					Unhandled: func(_ *tuiapp.App, e input.Event) bool {
						if _, ok := e.(input.Focus); ok {
							focusReports++
							return true
						}
						return false
					},
				},
			}
			if tc.want != "" {
				opts.ClipboardRead = func() (string, error) {
					calls++
					return "from clipboard", nil
				}
			}
			go func() { done <- Run(app, opts) }()
			select {
			case <-ready:
			case <-time.After(3 * time.Second):
				t.Fatal("Paste button was not drawn")
			}
			const dragStatusBar = "\x1b[<0;1;24M\x1b[<32;13;24M\x1b[<0;13;24m"
			keys := "q"
			if tc.want != "" {
				keys = "\t\r" // Activate Paste after the mouse release.
			}
			if _, err := master.WriteString(tc.events + dragStatusBar + keys); err != nil {
				t.Fatal(err)
			}
			if tc.want != "" {
				select {
				case result := <-results:
					if result.Status != tc.want {
						t.Errorf("clipboard read status = %q, want %q", result.Status, tc.want)
					}
				case <-time.After(3 * time.Second):
					t.Error("clipboard request did not settle")
				}
				signals <- os.Interrupt
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Run did not exit")
			}
			terminal.Close()
			slave.Close()
			select {
			case raw := <-exitedOutput:
				wantCopy := tc.optIn && tc.want == nativeui.EffectCompleted
				if copied := strings.Contains(raw, "\x1b]52;c;"); copied != wantCopy {
					t.Errorf("mouse clipboard write = %t, want %t", copied, wantCopy)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("PTY output did not drain")
			}
			if want := strings.Count(tc.events, "\x1b["); focusReports != want {
				t.Errorf("Unhandled saw %d focus reports, want %d", focusReports, want)
			}
			wantCalls := 0
			if tc.want == nativeui.EffectCompleted {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Errorf("clipboard handler ran %d times, want %d", calls, wantCalls)
			}
		})
	}
}
