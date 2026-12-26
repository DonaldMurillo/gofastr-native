//go:build darwin || linux

package app

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/internal/ptytest"
	"github.com/DonaldMurillo/gofastr-native/tui/term"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
	"github.com/DonaldMurillo/gofastr-native/tui/vt"
	"github.com/DonaldMurillo/gofastr-native/tui/widget"
	"golang.org/x/sys/unix"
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

type session struct {
	t       *testing.T
	master  *os.File
	term    *term.Terminal
	mu      sync.Mutex
	screen  *vt.Screen
	raw     strings.Builder
	signals chan os.Signal
	done    chan any // the error Run returned, or what it panicked with
}

func start(t *testing.T, cols, rows int, root func(*App) view.Element, opts Options) *session {
	t.Helper()
	master, slave, err := ptytest.Open()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	mustErr(t, unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}))
	terminal, err := term.OpenFiles(slave, slave)
	mustErr(t, err)
	s := &session{t: t, master: master, term: terminal, screen: vt.New(cols, rows), signals: make(chan os.Signal, 1), done: make(chan any, 1)}
	go s.readOutput()
	opts.Terminal, opts.Signals = terminal, s.signals
	opts.Getenv = func(string) string { return "" }
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.done <- r
			}
		}()
		err := Run(root, opts)
		terminal.Close()
		s.done <- err
	}()
	t.Cleanup(func() {
		terminal.Close()
		slave.Close()
		master.Close()
	})
	return s
}

func (s *session) readOutput() {
	buf := make([]byte, 8192)
	for {
		n, err := s.master.Read(buf)
		s.mu.Lock()
		s.screen.Write(buf[:n])
		s.raw.Write(buf[:n])
		replies := s.screen.Replies
		s.screen.Replies = nil
		s.mu.Unlock()
		if len(replies) > 0 {
			s.master.Write(replies)
		}
		if err != nil {
			return
		}
	}
}

func (s *session) send(in string) {
	s.t.Helper()
	if _, err := s.master.Write([]byte(in)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) waitFor(text string) {
	s.t.Helper()
	s.until(text, func() bool { return strings.Contains(s.screen.Text(), text) })
}

func (s *session) until(what string, check func() bool) {
	s.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := check()
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t.Fatalf("never saw %s:\n%s\nerrors: %q", what, s.screen.Text(), s.screen.Errors)
}

func (s *session) exit() any {
	s.t.Helper()
	select {
	case r := <-s.done:
		time.Sleep(50 * time.Millisecond)
		return r
	case <-time.After(3 * time.Second):
		s.t.Fatal("app did not exit")
	}
	return nil
}

func (s *session) rawOutput() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.raw.String()
}

func mouse(button, x, y int, final byte) string {
	return fmt.Sprintf("\x1b[<%d;%d;%d%c", button, x+1, y+1, final)
}

type counter struct {
	n     int
	value string
	boom  bool
}

func (c *counter) root(*App) view.Element {
	return widget.Column(
		widget.Label(fmt.Sprintf("count %d", c.n)),
		widget.Row(widget.NewButton("Add", func() {
			if c.boom {
				panic("boom")
			}
			c.n++
		})),
		view.E(widget.Input{Value: c.value, OnChange: func(s string) { c.value = s }, AutoFocused: true, Placeholder: "type here"}),
	)
}

func TestClickTypeAndQuit(t *testing.T) {
	c := &counter{}
	s := start(t, 30, 5, c.root, Options{})
	s.waitFor("type here")
	s.send("hi there")
	s.waitFor("hi there")
	s.send(mouse(0, 1, 1, 'M') + mouse(0, 1, 1, 'm'))
	s.waitFor("count 1")
	s.send(" ")
	s.waitFor("count 2")
	s.send("\x03")
	if r := s.exit(); r != nil {
		t.Fatalf("run returned %v", r)
	}
	raw := s.rawOutput()
	for _, want := range []string{"\x1b[?1003h", "\x1b[?1049l", "\x1b[?2004l"} {
		mustErrLogIf(t, !strings.Contains(raw, want), "output lacks %q", want)
	}
}

func TestKeyEventsMarkRepeats(t *testing.T) {
	var got []input.KeyAction
	root := func(a *App) view.Element {
		return widget.OnKey(func(k input.Key) bool {
			if k.Rune == ' ' {
				got = append(got, k.Action)
			}
			return k.Rune == ' '
		}, widget.Label(fmt.Sprintf("spaces %d", len(got))))
	}
	s := start(t, 30, 5, root, Options{KeyEvents: true})
	s.waitFor("spaces 0")
	s.send("\x1b[32;;32u\x1b[32;1:2;32u\x1b[32;1:3u")
	s.waitFor("spaces 2")
	s.send("\x1b[99;5u")
	if r := s.exit(); r != nil {
		t.Fatalf("run returned %v", r)
	}
	mustErrIf(t, !slices.Equal(got, []input.KeyAction{input.KeyPress, input.KeyRepeat}), "space actions %v, want press then repeat", got)
	raw := s.rawOutput()
	for _, want := range []string{"\x1b[>27u", "\x1b[<u"} {
		mustErrLogIf(t, !strings.Contains(raw, want), "output lacks %q", want)
	}
}

func TestPostFromAnotherGoroutine(t *testing.T) {
	var app *App
	ready := make(chan struct{})
	text := "waiting"
	s := start(t, 20, 2, func(a *App) view.Element {
		if app == nil {
			app = a
			close(ready)
		}
		return widget.Label(text)
	}, Options{})
	s.waitFor("waiting")
	<-ready
	go app.Post(func() { text = "posted" })
	s.waitFor("posted")
	app.Quit()
	s.exit()
}

func TestEveryTicksOnTheLoop(t *testing.T) {
	ticks := 0
	var stop func()
	s := start(t, 20, 2, func(a *App) view.Element {
		return widget.Label(fmt.Sprintf("ticks %d", ticks))
	}, Options{Start: func(a *App) {
		stop = a.Every(10*time.Millisecond, func() {
			ticks++
			if ticks == 3 {
				a.Quit()
			}
		})
	}})
	s.exit()
	stop()
	mustErrIf(t, ticks != 3, "ticks %d", ticks)
}

func TestAfterFiresOnceOnTheLoopAndRedraws(t *testing.T) {
	calls := 0
	s := start(t, 20, 2, func(*App) view.Element {
		return widget.Label(fmt.Sprintf("calls %d", calls))
	}, Options{Start: func(a *App) {
		a.After(20*time.Millisecond, func() { calls++ })
	}})
	s.waitFor("calls 1")
	time.Sleep(80 * time.Millisecond)
	s.send("\x03")
	if r := s.exit(); r != nil {
		t.Fatalf("run returned %v", r)
	}
	mustErrIf(t, calls != 1, "callback ran %d times", calls)
}

func TestAfterStopBeforeDeadline(t *testing.T) {
	calls := 0
	s := start(t, 20, 2, func(*App) view.Element { return widget.Label("waiting") }, Options{
		Start: func(a *App) {
			stop := a.After(20*time.Millisecond, func() { calls++ })
			stop()
			stop()
		},
	})
	s.waitFor("waiting")
	time.Sleep(80 * time.Millisecond)
	s.send("\x03")
	s.exit()
	mustErrIf(t, calls != 0, "canceled callback ran %d times", calls)
}

func TestAfterStopCancelsQueuedCallback(t *testing.T) {
	calls := 0
	queued := make(chan bool, 1)
	s := start(t, 20, 2, func(*App) view.Element { return widget.Label("ready") }, Options{
		Start: func(a *App) {
			stop := a.After(0, func() { calls++ })
			deadline := time.Now().Add(time.Second)
			for {
				a.mu.Lock()
				pending := len(a.posts) != 0
				a.mu.Unlock()
				if pending || time.Now().After(deadline) {
					queued <- pending
					break
				}
				time.Sleep(time.Millisecond)
			}
			stop()
		},
	})
	s.waitFor("ready")
	mustErrLogIf(t, !<-queued, "timer callback was never queued")
	s.send("\x03")
	s.exit()
	mustErrIf(t, calls != 0, "canceled queued callback ran %d times", calls)
}

func TestAfterDoesNotRunAfterQuit(t *testing.T) {
	called := make(chan struct{}, 1)
	var app *App
	s := start(t, 20, 2, func(*App) view.Element { return widget.Label("ready") }, Options{
		Start: func(a *App) {
			app = a
			a.After(time.Minute, func() { called <- struct{}{} })
			a.Quit()
			a.After(0, func() { called <- struct{}{} })
		},
	})
	s.exit()
	app.After(0, func() { called <- struct{}{} })
	time.Sleep(20 * time.Millisecond)
	select {
	case <-called:
		t.Fatal("callback ran after quit")
	default:
	}
}

func TestUnhandledSeesUnusedKeys(t *testing.T) {
	var seen []string
	s := start(t, 20, 2, func(*App) view.Element { return widget.Label("ready") }, Options{
		Unhandled: func(a *App, e input.Event) bool {
			if k, ok := e.(input.Key); ok {
				seen = append(seen, k.String())
				if k.Rune == 'q' {
					a.Quit()
				}
			}
			return false
		},
	})
	s.waitFor("ready")
	s.send("xq")
	s.exit()
	mustErrIf(t, strings.Join(seen, " ") != "x q", "seen %v", seen)
}

func TestSelectionCopiesWithOSC52(t *testing.T) {
	var copied string
	s := start(t, 20, 2, func(*App) view.Element {
		return widget.Column(widget.Label("copy me please"), widget.Label("copied: "+copied))
	}, Options{Copied: func(a *App, text string) {
		copied = text
		a.Redraw()
	}})
	s.waitFor("copy me")
	s.send(mouse(0, 0, 0, 'M') + mouse(32, 6, 0, 'M') + mouse(0, 6, 0, 'm'))
	s.until("clipboard", func() bool { return s.screen.Clipboard == "copy me" })
	s.waitFor("copied: copy me")
	s.signals <- syscall.SIGTERM
	s.exit()
	mustErrIf(t, copied != "copy me", "Copied received %q", copied)
}

func TestResizeRedraws(t *testing.T) {
	s := start(t, 20, 3, func(a *App) view.Element {
		return widget.Label(fmt.Sprintf("size %dx%d", a.Size().Cols, a.Size().Rows))
	}, Options{})
	s.waitFor("size 20x3")
	s.mu.Lock()
	s.screen.Resize(30, 4)
	s.mu.Unlock()
	unix.IoctlSetWinsize(int(s.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 30, Row: 4})
	s.term.NotifyResize()
	s.waitFor("size 30x4")
	s.signals <- syscall.SIGTERM
	s.exit()
}

func TestPanicRestoresTerminal(t *testing.T) {
	c := &counter{boom: true}
	s := start(t, 30, 5, c.root, Options{})
	s.waitFor("count 0")
	s.send(mouse(0, 1, 1, 'M') + mouse(0, 1, 1, 'm'))
	if r := s.exit(); r != "boom" {
		t.Fatalf("exit %v, want the panic", r)
	}
	if raw := s.rawOutput(); !strings.Contains(raw, "\x1b[?1049l") {
		t.Fatal("alt screen not left after panic")
	}
}

func TestImageAppProbeToRenderer(t *testing.T) {
	source := cell.NewImage(image.NewNRGBA(image.Rect(0, 0, 20, 20)))
	session := start(t, 20, 6, func(application *App) view.Element {
		if application.Tree().Images != cell.ImageKitty || application.Tree().CellWidth != 10 || application.Tree().CellHeight != 20 {
			panic("image caps not wired into tree")
		}
		return widget.Column(widget.Fixed(1, widget.Label("image ready")), widget.Grow(1, view.E(widget.Image{Source: source})))
	}, Options{})
	session.until("image on screen", func() bool { return len(session.screen.Placements) == 1 })
	session.send("\x03")
	if err := session.exit(); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if len(session.screen.Errors) != 0 {
		t.Fatal(session.screen.Errors)
	}
}

func TestAppProcess(t *testing.T) {
	if os.Getenv("GOFASTR_TEST_APP_PROCESS") != "1" {
		return
	}
	frames := 0
	err := Run(func(a *App) view.Element {
		frames++
		return widget.Label(fmt.Sprintf("size %dx%d frame %d", a.Size().Cols, a.Size().Rows, frames))
	}, Options{Getenv: func(string) string { return "" }})
	mustErr(t, err)
}

type processSession struct {
	*session
	cmd      *exec.Cmd
	slave    *os.File
	original unix.Termios
	waited   bool
}

func startProcess(t *testing.T) *processSession {
	t.Helper()
	master, slave, err := ptytest.Open()
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	t.Cleanup(func() { master.Close(); slave.Close() })
	original, err := ptytest.Termios(slave)
	mustErr(t, err)
	mustErr(t, unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 30, Row: 3}))
	executable, err := os.Executable()
	mustErr(t, err)
	cmd := exec.Command(executable, "-test.run=^TestAppProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "GOFASTR_TEST_APP_PROCESS=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	mustErr(t, cmd.Start())
	p := &processSession{session: &session{t: t, master: master, screen: vt.New(30, 3)}, cmd: cmd, slave: slave, original: *original}
	t.Cleanup(func() {
		if !p.waited {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	pgid, err := unix.Getpgid(cmd.Process.Pid)
	if err != nil || pgid != cmd.Process.Pid || pgid == unix.Getpgrp() {
		t.Fatalf("child is not isolated: pgid %d, pid %d, error %v", pgid, cmd.Process.Pid, err)
	}
	go p.readOutput()
	p.waitFor("size 30x3 frame 1")
	return p
}

func (p *processSession) finish() {
	p.t.Helper()
	p.send("\x03")
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		p.waited = true
		if err != nil {
			p.t.Fatalf("child exited: %v\n%s", err, p.rawOutput())
		}
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-done
		p.waited = true
		p.t.Fatal("child did not exit")
	}
}

func (p *processSession) waitStopped() {
	p.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var status unix.WaitStatus
		pid, err := unix.Wait4(p.cmd.Process.Pid, &status, unix.WUNTRACED|unix.WNOHANG, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			p.t.Fatal(err)
		}
		if pid != 0 {
			if status != unix.WaitStatus(int(unix.SIGSTOP)<<8|0x7f) {
				p.t.Fatalf("child status %v, want SIGSTOP", status)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.t.Fatalf("child did not suspend\n%s", p.rawOutput())
}

func TestSuspendRestoresAndReentersTerminal(t *testing.T) {
	p := startProcess(t)
	raw, err := ptytest.Termios(p.slave)
	mustErr(t, err)
	mustErrIf(t, raw.Lflag&(unix.ICANON|unix.ECHO|unix.ISIG) != 0, "child terminal is not raw: %#x", raw.Lflag)
	mustErr(t, p.cmd.Process.Signal(syscall.SIGTSTP))
	p.waitStopped()
	restored, err := ptytest.Termios(p.slave)
	mustErr(t, err)
	if *restored != p.original {
		t.Fatalf("suspend did not restore termios:\ngot %+v\nwant %+v", *restored, p.original)
	}
	p.until("private modes restored on suspend", func() bool {
		for _, mode := range []int{1049, 2004, 1004, 2027, 1002, 1006} {
			if p.screen.Modes[mode] {
				return false
			}
		}
		return p.screen.Autowrap && p.screen.CursorVisible && len(p.screen.Errors) == 0
	})
	mustErr(t, p.cmd.Process.Signal(syscall.SIGCONT))
	p.until("repaint after resume", func() bool {
		var cols, rows, frame int
		_, err := fmt.Sscanf(p.screen.Text(), "size %dx%d frame %d", &cols, &rows, &frame)
		return err == nil && cols == 30 && rows == 3 && frame >= 2
	})
	resumed, err := ptytest.Termios(p.slave)
	mustErr(t, err)
	if *resumed != *raw {
		t.Fatalf("resume did not restore raw mode:\ngot %+v\nwant %+v", *resumed, *raw)
	}
	p.until("private modes re-entered on resume", func() bool {
		for _, mode := range []int{1049, 2004, 1004, 2027, 1002, 1006} {
			if !p.screen.Modes[mode] {
				return false
			}
		}
		return !p.screen.Autowrap && !p.screen.CursorVisible && len(p.screen.Errors) == 0
	})
	p.finish()
}

func TestSIGWINCHReachesApp(t *testing.T) {
	p := startProcess(t)
	p.mu.Lock()
	p.screen.Resize(40, 4)
	p.mu.Unlock()
	mustErr(t, unix.IoctlSetWinsize(int(p.master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 40, Row: 4}))
	p.waitFor("size 40x4 frame 2")
	p.finish()
}
