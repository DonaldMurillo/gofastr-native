package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/uni"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
	"github.com/DonaldMurillo/gofastr-native/tui/widget"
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

func TestParseLsof(t *testing.T) {
	out := strings.Join([]string{
		"p123", "ccupsd",
		"f5", "tIPv4", "PTCP", "n127.0.0.1:631", "TST=LISTEN", "TQR=0", "TQS=0",
		"f6", "tIPv6", "PTCP", "n[::1]:5000->[::1]:6000", "TST=ESTABLISHED",
		"f7", "tIPv4", "PTCP", "n127.0.0.1:631", "TST=LISTEN",
		"p456", "cmDNSResponder",
		"f8", "tIPv4", "PUDP", "n*:5353",
		"f9", "tIPv4", "PTCP", "n10.0.0.2:50000->140.82.112.4:443", "TST=ESTABLISHED",
	}, "\n") + "\n"
	got, err := parseLsof(strings.NewReader(out))
	mustErr(t, err)
	want := []Conn{
		{Proto: "tcp", Local: "127.0.0.1:631", Remote: "*:*", State: "LISTEN", PID: 123, Process: "cupsd"},
		{Proto: "tcp6", Local: "[::1]:5000", Remote: "[::1]:6000", State: "ESTABLISHED", PID: 123, Process: "cupsd"},
		{Proto: "udp", Local: "*:5353", Remote: "*:*", PID: 456, Process: "mDNSResponder"},
		{Proto: "tcp", Local: "10.0.0.2:50000", Remote: "140.82.112.4:443", State: "ESTABLISHED", PID: 456, Process: "mDNSResponder"},
	}
	mustErrIf(t, !slices.Equal(got, want), "got %+v\nwant %+v", got, want)
}

func TestParseProcNet(t *testing.T) {
	address := func(ip string) string {
		var out strings.Builder
		for bytes := netip.MustParseAddr(ip).AsSlice(); len(bytes) > 0; bytes = bytes[4:] {
			fmt.Fprintf(&out, "%08X", binary.NativeEndian.Uint32(bytes[:4]))
		}
		return out.String()
	}
	tcp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: " + address("127.0.0.1") + ":0277 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0 100 0 0 10 0\n" +
		"   1: " + address("10.0.0.2") + ":C350 " + address("140.82.112.4") + ":01BB 01 00000000:00000000 02:000A7B2C 00000000  1000        0 67890 2 0 20 4 30 10 -1\n"
	got, err := parseProcNet(strings.NewReader(tcp), "tcp")
	mustErr(t, err)
	want := []procSocket{
		{Conn{Proto: "tcp", Local: "127.0.0.1:631", Remote: "*:*", State: "LISTEN"}, 12345},
		{Conn{Proto: "tcp", Local: "10.0.0.2:50000", Remote: "140.82.112.4:443", State: "ESTABLISHED"}, 67890},
	}
	mustErrIf(t, !slices.Equal(got, want), "tcp: got %+v\nwant %+v", got, want)
	tcp6 := "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: " + address("::1") + ":0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 111 1 0 100 0 0 10 0\n" +
		"   1: " + address("::ffff:127.0.0.1") + ":1F90 " + address("::ffff:127.0.0.1") + ":D431 01 00000000:00000000 00:00000000 00000000  1000        0 222 1 0 20 4 30 10 -1\n"
	got, err = parseProcNet(strings.NewReader(tcp6), "tcp6")
	mustErr(t, err)
	want = []procSocket{
		{Conn{Proto: "tcp6", Local: "[::1]:22", Remote: "*:*", State: "LISTEN"}, 111},
		{Conn{Proto: "tcp6", Local: "127.0.0.1:8080", Remote: "127.0.0.1:54321", State: "ESTABLISHED"}, 222},
	}
	mustErrIf(t, !slices.Equal(got, want), "tcp6: got %+v\nwant %+v", got, want)
	udp := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n" +
		"  10: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000   101        0 333 2 0 0\n"
	got, err = parseProcNet(strings.NewReader(udp), "udp")
	mustErr(t, err)
	want = []procSocket{{Conn{Proto: "udp", Local: "*:5353", Remote: "*:*"}, 333}}
	mustErrIf(t, !slices.Equal(got, want), "udp: got %+v\nwant %+v", got, want)
	if _, err := parseProcNet(strings.NewReader("header\n 0: zz:0000 00000000:0000 0A 0 0 0 0 0 0 1\n"), "tcp"); err == nil {
		t.Fatal("bad hex parsed")
	}
}

func TestParseNetstat(t *testing.T) {
	out := "\r\nActive Connections\r\n\r\n" +
		"  Proto  Local Address          Foreign Address        State           PID\r\n" +
		"  TCP    0.0.0.0:135            0.0.0.0:0              LISTENING       1044\r\n" +
		"  TCP    192.168.1.5:50000      140.82.112.4:443       ESTABLISHED     7720\r\n" +
		"  TCP    [::]:445               [::]:0                 LISTENING       4\r\n" +
		"  UDP    0.0.0.0:5353           *:*                                    2216\r\n" +
		"  UDP    [::1]:1900             *:*                                    5000\r\n"
	got, err := parseNetstat(strings.NewReader(out))
	mustErr(t, err)
	want := []Conn{
		{Proto: "tcp", Local: "*:135", Remote: "*:*", State: "LISTEN", PID: 1044},
		{Proto: "tcp", Local: "192.168.1.5:50000", Remote: "140.82.112.4:443", State: "ESTABLISHED", PID: 7720},
		{Proto: "tcp6", Local: "*:445", Remote: "*:*", State: "LISTEN", PID: 4},
		{Proto: "udp", Local: "*:5353", Remote: "*:*", PID: 2216},
		{Proto: "udp6", Local: "[::1]:1900", Remote: "*:*", PID: 5000},
	}
	mustErrIf(t, !slices.Equal(got, want), "got %+v\nwant %+v", got, want)
}

func TestParseTasklist(t *testing.T) {
	out := "\"System Idle Process\",\"0\",\"Services\",\"0\",\"8 K\"\r\n" +
		"\"chrome.exe\",\"7720\",\"Console\",\"1\",\"200,000 K\"\r\n" +
		"\"svchost.exe\",\"1044\",\"Services\",\"0\",\"12,000 K\"\r\n"
	got, err := parseTasklist(strings.NewReader(out))
	mustErr(t, err)
	mustErrIf(t, got[7720] != "chrome" || got[1044] != "svchost" || got[0] != "System Idle Process" || len(got) != 3, "got %v", got)
}

func TestFakeSourceChurns(t *testing.T) {
	src := fakeSource(200)
	a, _ := src(context.Background())
	b, _ := src(context.Background())
	mustErrIf(t, len(a) < 150 || len(b) < 150, "sizes %d %d", len(a), len(b))
	keys := map[string]bool{}
	for _, c := range a {
		keys[c.Key()] = true
	}
	kept := 0
	for _, c := range b {
		if keys[c.Key()] {
			kept++
		}
	}
	mustErrIf(t, kept == len(b) || kept < len(b)/2, "%d of %d kept", kept, len(b))
}

type fakeHost struct {
	tree   *view.Tree
	posts  chan func()
	quit   bool
	timers []*pendingTimer
}

type pendingTimer struct {
	delay time.Duration
	fn    func()
}

func (h *fakeHost) After(delay time.Duration, fn func()) func() {
	timer := &pendingTimer{delay: delay, fn: fn}
	h.timers = append(h.timers, timer)
	return func() { timer.fn = nil }
}

func (timer *pendingTimer) fire() {
	if fn := timer.fn; fn != nil {
		timer.fn = nil
		fn()
	}
}

func (h *fakeHost) Post(fn func()) { h.posts <- fn }

func (h *fakeHost) Quit() { h.quit = true }

func (h *fakeHost) Tree() *view.Tree { return h.tree }

type screen struct {
	t    *testing.T
	m    *model
	host *fakeHost
	buf  *cell.Buffer
	now  time.Time
}

var (
	cups    = Conn{Proto: "tcp", Local: "127.0.0.1:631", Remote: "*:*", State: "LISTEN", PID: 10, Process: "cupsd"}
	firefox = Conn{Proto: "tcp", Local: "10.0.0.2:50000", Remote: "140.82.112.4:443", State: "ESTABLISHED", PID: 20, Process: "firefox"}
	mdns    = Conn{Proto: "udp", Local: "*:5353", Remote: "*:*", PID: 30, Process: "mdns"}
)

func newScreen(t *testing.T, source Source) *screen {
	t.Helper()
	s := &screen{t: t, host: &fakeHost{tree: view.NewTree(uni.Graphemes), posts: make(chan func(), 16)}, buf: cell.NewBuffer(120, 30), now: time.Unix(1000, 0)}
	s.host.tree.Now = func() time.Time { return s.now }
	if source == nil {
		source = func(context.Context) ([]Conn, error) { return nil, nil }
	}
	s.m = newModel(source, time.Second, func() time.Time { return s.now })
	s.m.host = s.host
	s.host.tree.OnCopy = s.m.copied
	s.frame()
	return s
}

func (s *screen) frame() { s.host.tree.Frame(s.m.view(), s.buf) }

func (s *screen) load(conns ...Conn) {
	s.now = s.now.Add(2 * time.Second)
	s.m.apply(slices.Clone(conns), nil)
	s.frame()
}

func (s *screen) send(events ...input.Event) {
	for _, e := range events {
		s.host.tree.Dispatch(e)
		s.now = s.now.Add(time.Second)
		s.frame()
	}
}

func (s *screen) typed(text string) {
	for _, r := range text {
		s.send(input.Key{Code: input.KeyRune, Rune: r})
	}
}

func (s *screen) key(code input.KeyCode) { s.send(input.Key{Code: code}) }

func (s *screen) text() string {
	var b strings.Builder
	for y := 0; y < s.buf.Height(); y++ {
		for x := 0; x < s.buf.Width(); x++ {
			if c := s.buf.At(x, y); !c.IsContinuation() {
				b.WriteString(c.Text)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *screen) find(text string) (x, y int) {
	s.t.Helper()
	for y, line := range strings.Split(s.text(), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return len([]rune(line[:i])), y
		}
	}
	s.t.Fatalf("no %q on screen:\n%s", text, s.text())
	return 0, 0
}

func (s *screen) shows(text string) bool { return strings.Contains(s.text(), text) }

func (s *screen) processes() []string {
	var out []string
	for _, c := range s.m.rows {
		out = append(out, c.Process)
	}
	return out
}

func (s *screen) wantProcesses(want ...string) {
	s.t.Helper()
	if got := s.processes(); !slices.Equal(got, want) {
		s.t.Fatalf("rows %v, want %v", got, want)
	}
	lines := strings.Split(s.text(), "\n")
	y := 0
	for _, p := range want {
		for y < len(lines) && !strings.Contains(lines[y], " "+p) {
			y++
		}
		if y == len(lines) {
			s.t.Fatalf("%s not drawn in order:\n%s", p, s.text())
		}
		y++
	}
}

func (s *screen) selected() string {
	if s.m.index < 0 {
		return ""
	}
	return s.m.rows[s.m.index].Process
}

func TestShowsConnectionsSortedByProcess(t *testing.T) {
	s := newScreen(t, nil)
	if !s.shows("loading") {
		t.Fatalf("no loading state:\n%s", s.text())
	}
	s.load(mdns, firefox, cups)
	s.wantProcesses("cupsd", "firefox", "mdns")
	for _, want := range []string{"3 sockets · 3 shown", "140.82.112.4:443", "ESTABLISHED", "cupsd (pid 10) · 1 socket", "listen\u00a01", "udp\u00a01"} {
		if !s.shows(want) {
			t.Errorf("screen lacks %q:\n%s", want, s.text())
		}
	}
}

func TestFilterNarrowsAndEscapeClears(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox, mdns)
	s.typed("/")
	mustErrIf(t, !s.m.focusIn("filter"), "focus not in the filter after /")
	s.typed("FIRE 443")
	s.wantProcesses("firefox")
	if !s.shows("3 sockets · 1 shown") {
		t.Fatalf("header:\n%s", s.text())
	}
	s.key(input.KeyEscape)
	mustErrIf(t, !s.m.focusIn("table"), "focus not in the table after esc in the filter")
	s.wantProcesses("firefox")
	s.key(input.KeyEscape)
	if s.m.filter != "" {
		t.Fatalf("filter %q after esc in the table", s.m.filter)
	}
	s.wantProcesses("cupsd", "firefox", "mdns")
	if s.selected() != "firefox" {
		t.Fatalf("selection %q, want it kept across the filter", s.selected())
	}
}

func TestFilterEnterReturnsToTable(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox, mdns)
	s.typed("/udp")
	s.key(input.KeyEnter)
	mustErrIf(t, !s.m.focusIn("table"), "focus not in the table after enter")
	s.wantProcesses("mdns")
}

func TestNumberKeysSortAndReverse(t *testing.T) {
	s := newScreen(t, nil)
	s.load(mdns, firefox, cups)
	s.typed("5")
	s.wantProcesses("cupsd", "firefox", "mdns")
	s.typed("5")
	s.wantProcesses("mdns", "firefox", "cupsd")
	if !s.shows("PID▼") && !s.shows("▼") {
		t.Fatalf("no descending marker:\n%s", s.text())
	}
	s.typed("4")
	s.wantProcesses("mdns", "firefox", "cupsd")
	s.typed("4")
	s.wantProcesses("cupsd", "firefox", "mdns")
}

func TestHeaderClickSorts(t *testing.T) {
	s := newScreen(t, nil)
	s.load(mdns, firefox, cups)
	x, y := s.find("Remote")
	s.send(press(x, y), release(x, y))
	if s.m.sortBy != colRemote || s.m.desc {
		t.Fatalf("sort %d desc %v", s.m.sortBy, s.m.desc)
	}
	s.wantProcesses("cupsd", "mdns", "firefox")
	s.send(press(x, y), release(x, y))
	mustErrIf(t, !s.m.desc, "second click did not reverse")
	s.wantProcesses("firefox", "cupsd", "mdns")
}

func TestSelectionFollowsItsConnection(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox, mdns)
	s.key(input.KeyDown)
	if s.selected() != "firefox" {
		t.Fatalf("selected %q", s.selected())
	}
	early := Conn{Proto: "tcp", Local: "10.0.0.2:40000", Remote: "1.1.1.1:53", State: "ESTABLISHED", PID: 5, Process: "aaa-dns"}
	s.load(early, cups, firefox, mdns)
	if s.selected() != "firefox" || s.m.index != 2 {
		t.Fatalf("selected %q at %d after a row appeared above it", s.selected(), s.m.index)
	}
	if !s.shows("firefox (pid 20) · 1 socket") {
		t.Fatalf("details do not follow:\n%s", s.text())
	}
	s.load(early, cups, mdns)
	if s.selected() != "mdns" || s.m.index != 2 {
		t.Fatalf("selected %q at %d after it closed", s.selected(), s.m.index)
	}
	s.load(cups)
	if s.selected() != "cupsd" || s.m.index != 0 {
		t.Fatalf("selected %q at %d after the list shrank", s.selected(), s.m.index)
	}
}

func TestClickSelectsAndDoubleClickFiltersByProcess(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox, mdns, Conn{Proto: "tcp", Local: "10.0.0.2:50001", Remote: "1.2.3.4:443", State: "ESTABLISHED", PID: 20, Process: "firefox"})
	x, y := s.find(" mdns")
	s.send(press(x+1, y), release(x+1, y))
	if s.selected() != "mdns" {
		t.Fatalf("click selected %q", s.selected())
	}
	x, y = s.find(" cupsd")
	s.host.tree.Dispatch(press(x+1, y))
	s.host.tree.Dispatch(release(x+1, y))
	s.frame()
	s.host.tree.Dispatch(press(x+1, y))
	s.host.tree.Dispatch(release(x+1, y))
	s.frame()
	if s.m.filter != "cupsd" {
		t.Fatalf("double click set filter %q", s.m.filter)
	}
	s.wantProcesses("cupsd")
	s.key(input.KeyEscape)
	s.key(input.KeyDown)
	s.key(input.KeyEnter)
	if s.m.filter != "firefox" {
		t.Fatalf("enter set filter %q", s.m.filter)
	}
	s.wantProcesses("firefox", "firefox")
	if !s.shows("firefox (pid 20) · 2 sockets") {
		t.Fatalf("socket count:\n%s", s.text())
	}
}

func TestPauseStopsTicks(t *testing.T) {
	var calls atomic.Int32
	s := newScreen(t, func(context.Context) ([]Conn, error) {
		calls.Add(1)
		return []Conn{cups}, nil
	})
	s.typed("p")
	if !s.m.paused || !s.shows("PAUSED") {
		t.Fatalf("not paused:\n%s", s.text())
	}
	s.m.tick()
	select {
	case <-s.host.posts:
		t.Fatal("a paused tick refreshed")
	case <-time.After(20 * time.Millisecond):
	}
	if calls.Load() != 0 {
		t.Fatalf("%d source calls while paused", calls.Load())
	}
	s.typed("r")
	(<-s.host.posts)()
	s.frame()
	s.wantProcesses("cupsd")
	s.typed("p")
	s.m.tick()
	(<-s.host.posts)()
	if calls.Load() != 2 || s.m.paused {
		t.Fatalf("calls %d paused %v", calls.Load(), s.m.paused)
	}
}

func TestRefreshSkipsWhileBusy(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	s := newScreen(t, func(context.Context) ([]Conn, error) {
		calls.Add(1)
		<-release
		return []Conn{firefox}, nil
	})
	s.m.refresh()
	s.m.refresh()
	close(release)
	(<-s.host.posts)()
	if calls.Load() != 1 {
		t.Fatalf("%d source calls", calls.Load())
	}
	s.m.refresh()
	(<-s.host.posts)()
	if calls.Load() != 2 {
		t.Fatalf("%d source calls after the first finished", calls.Load())
	}
}

func TestErrorKeepsLastRows(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox)
	s.m.apply(nil, errors.New("lsof failed"))
	s.frame()
	if !s.shows("lsof failed") {
		t.Fatalf("no error shown:\n%s", s.text())
	}
	s.host.timers[0].fire()
	s.frame()
	s.wantProcesses("cupsd", "firefox")
	s.load(cups)
	mustErrIf(t, s.shows("lsof failed"), "error stayed after a good refresh")
}

func TestHelpOpensAndCloses(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox)
	s.typed("?")
	if !s.shows("move the selection") {
		t.Fatalf("no help:\n%s", s.text())
	}
	button, ok := s.host.tree.Focused().Widget().(widget.Button)
	if !ok || button.Label != "Close" || button.Variant != widget.ButtonPrimary {
		t.Fatalf("default focus is not the primary Close button: %#v", s.host.tree.Focused().Widget())
	}
	s.typed("q")
	mustErrIf(t, s.host.quit, "q reached the table through the modal")
	s.key(input.KeyEscape)
	if s.m.help || s.shows("move the selection") {
		t.Fatalf("help still open:\n%s", s.text())
	}
	mustErrIf(t, !s.m.focusIn("table"), "Escape did not restore table focus")
	s.typed("?")
	x, y := s.find("Close")
	s.send(press(x+1, y), release(x+1, y))
	mustErrIf(t, s.m.help, "close button did not close")
	mustErrIf(t, !s.m.focusIn("table"), "focus not in the table after the modal, want the table back")
	s.typed("q")
	mustErrIf(t, !s.host.quit, "q did not quit")
}

func TestNewRowsAreHighlighted(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox)
	x, y := s.find(" firefox")
	mustErrIf(t, s.buf.At(x+1, y).Style == styleNew, "first load highlighted as new")
	s.load(cups, firefox, mdns)
	x, y = s.find(" mdns")
	if got := s.buf.At(x+1, y).Style; got != styleNew {
		t.Fatalf("new row style %+v", got)
	}
	x, y = s.find(" firefox")
	mustErrIf(t, s.buf.At(x+1, y).Style == styleNew, "old row highlighted")
	s.load(cups, firefox, mdns)
	x, y = s.find(" mdns")
	mustErrIf(t, s.buf.At(x+1, y).Style == styleNew, "row still new on the next refresh")
}

func TestHistoryIsBounded(t *testing.T) {
	s := newScreen(t, nil)
	for range historyLength + 10 {
		s.m.apply([]Conn{cups}, nil)
	}
	if len(s.m.history) != historyLength {
		t.Fatalf("history %d", len(s.m.history))
	}
}

func TestHugeTableStaysResponsive(t *testing.T) {
	conns, _ := fakeSource(50000)(context.Background())
	s := newScreen(t, nil)
	start := time.Now()
	s.load(conns...)
	s.typed("/browser")
	s.key(input.KeyEnter)
	for range 20 {
		s.key(input.KeyPageDown)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("50000 rows took %v", d)
	}
	if len(s.m.rows) == 0 || len(s.m.rows) == len(conns) {
		t.Fatalf("%d of %d rows after filtering", len(s.m.rows), len(conns))
	}
}

func press(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonLeft, Action: input.MousePress}
}

func release(x, y int) input.Mouse {
	return input.Mouse{X: x, Y: y, Button: input.ButtonLeft, Action: input.MouseRelease}
}

func TestDetailsFitAStandardTerminal(t *testing.T) {
	s := newScreen(t, nil)
	s.buf.Resize(80, 24)
	s.load(cups, firefox, mdns)
	s.m.copied("socket")
	s.frame()
	if !s.shows("Copied") || !s.m.focusIn("table") {
		t.Fatalf("80x24 toast missing or took focus:\n%s", s.text())
	}
	for _, want := range []string{"Process", "Protocol", "Local ", "Remote ", "State ", "Seen for", "q quit"} {
		if !s.shows(want) {
			t.Errorf("80x24 lacks %q:\n%s", want, s.text())
		}
	}
}

func TestNoticesAppearAndAutoDismiss(t *testing.T) {
	for _, test := range []struct {
		name, title, text string
		level             widget.NoticeLevel
		trigger           func(*screen)
	}{
		{name: "error", title: "Refresh failed", text: "permission denied", level: widget.NoticeError, trigger: func(s *screen) {
			s.m.apply(nil, errors.New("permission denied"))
		}},
		{name: "recovery", title: "Refreshing again", level: widget.NoticeSuccess, trigger: func(s *screen) {
			s.m.apply(nil, errors.New("permission denied"))
			s.host.timers[0].fire()
			s.load(cups)
		}},
		{name: "pause", title: "Paused", level: widget.NoticeInfo, trigger: func(s *screen) { s.typed("p") }},
		{name: "resume", title: "Resumed", level: widget.NoticeInfo, trigger: func(s *screen) {
			s.typed("p")
			s.host.timers[0].fire()
			s.typed("p")
		}},
		{name: "copy", title: "Copied", text: "3 characters", level: widget.NoticeSuccess, trigger: func(s *screen) { s.m.copied("a界🙂") }},
		{name: "busy", title: "Already refreshing", level: widget.NoticeInfo, trigger: func(s *screen) {
			s.m.busy = true
			s.typed("r")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newScreen(t, nil)
			s.load(cups, firefox)
			test.trigger(s)
			s.frame()
			if !s.shows(test.title) || !s.shows(test.text) {
				t.Fatalf("notice missing:\n%s", s.text())
			}
			x, y := s.find(test.title)
			mustErrIf(t, x < s.buf.Width()-40 || y != 1, "notice at %d,%d, want top-right", x, y)
			items := s.m.notices.Items()
			mustErrIf(t, len(items) != 1 || items[0].Level != test.level || items[0].Text != test.text, "notices %+v", items)
			mustErrIf(t, !s.m.focusIn("table"), "notice took table focus")
			timer := s.host.timers[len(s.host.timers)-1]
			mustErrIf(t, timer.delay != 4*time.Second, "notice timeout %v, want 4s", timer.delay)
			timer.fire()
			s.frame()
			if s.m.notices.Len() != 0 || s.shows(test.title) {
				t.Fatalf("notice stayed after timeout:\n%s", s.text())
			}
			mustErrIf(t, test.name == "error" && !s.shows("permission denied"), "header error disappeared with the notice")
		})
	}
}

func TestRefreshNoticesOnlyOnErrorChanges(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups)
	for range 3 {
		s.m.apply(nil, errors.New("permission denied"))
	}
	if len(s.host.timers) != 1 || s.m.notices.Len() != 1 {
		t.Fatalf("identical errors created %d timers and %d notices", len(s.host.timers), s.m.notices.Len())
	}
	s.host.timers[0].fire()
	s.m.apply(nil, errors.New("permission denied"))
	mustErrIf(t, len(s.host.timers) != 1 || s.m.notices.Len() != 0, "persistent error reappeared after dismissal")
	s.m.apply(nil, errors.New("source unavailable"))
	s.frame()
	mustErrIf(t, len(s.host.timers) != 2 || !s.shows("source unavailable"), "changed error did not produce a new notice")
	s.host.timers[1].fire()
	s.load(cups)
	mustErrIf(t, !s.shows("Refreshing again"), "recovery notice missing")
	s.load(cups)
	mustErrIf(t, len(s.host.timers) != 3, "successful refresh repeated the recovery notice")
	s.m.apply(nil, errors.New("source unavailable"))
	mustErrIf(t, len(s.host.timers) != 4, "same error after recovery did not produce a notice")
}

func TestClickNoticeDismissesWithoutTakingFocus(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups)
	s.m.copied("socket")
	s.frame()
	x, y := s.find("Copied")
	s.send(press(x, y), release(x, y))
	mustErrIf(t, s.shows("Copied") || s.m.notices.Len() != 0, "click did not dismiss the notice")
	mustErrIf(t, !s.m.focusIn("table"), "clicking a notice took table focus")
	s.m.copied("another socket")
	s.host.timers[0].fire()
	s.frame()
	mustErrIf(t, !s.shows("Copied") || s.m.notices.Len() != 1, "old timer dismissed the new notice")
}

func TestNoticeDoesNotBlockFilter(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups)
	s.m.copied("socket")
	s.frame()
	s.typed("/cups")
	if !s.m.focusIn("filter") || s.m.filter != "cups" || !s.shows("Copied") {
		t.Fatalf("notice blocked filtering:\n%s", s.text())
	}
}

func TestMouseSelectionShowsCopiedNotice(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups)
	x, y := s.find("Seen for")
	s.send(press(x, y), input.Mouse{X: x + 3, Y: y, Button: input.ButtonLeft, Action: input.MouseDrag}, release(x+3, y))
	if !s.shows("Copied") || !s.shows("4 characters") {
		t.Fatalf("mouse copy notice missing:\n%s", s.text())
	}
}

func TestHelpDialogAboveNoticeAndEnterCloses(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups)
	s.m.copied("socket")
	s.frame()
	s.typed("?")
	if !s.shows("Keys") || !s.shows("move the selection") {
		t.Fatalf("notice obscured help:\n%s", s.text())
	}
	s.key(input.KeyEnter)
	if s.m.help || !s.m.focusIn("table") || !s.shows("Copied") {
		t.Fatalf("Enter did not close help and restore table focus:\n%s", s.text())
	}
}

func TestFilterAndCountsFollowRefresh(t *testing.T) {
	s := newScreen(t, nil)
	s.load(cups, firefox)
	s.typed("/fire")
	s.wantProcesses("firefox")
	renamed := firefox
	renamed.Process = "browser"
	s.load(renamed)
	s.wantProcesses()
	s.key(input.KeyEscape)
	s.key(input.KeyEscape)
	s.wantProcesses("browser")
	if s.shows("listen\u00a01") || !s.shows("1 socket") {
		t.Fatalf("stale counts after refresh:\n%s", s.text())
	}
}
