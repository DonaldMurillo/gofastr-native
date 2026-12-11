package tui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/uni"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
)

type sessionHooks struct {
	run     nativeframe.Runner
	changed func()
	after   func(delay time.Duration, fn func()) func()
	quit    func()
}

type pendingTimer struct {
	delay    time.Duration
	fn       func()
	canceled bool
}

type askState struct {
	prompt nativeframe.LeavePrompt
	answer func(string)
}

type presentState struct {
	view   nativeframe.PresentView
	answer func(string, []string)
	picked []string
}

// Session drives a nativeui app through nativeframe.Controller and renders it
// into a tui/view.Tree and cell.Buffer. Run uses Session on a live terminal;
// callers and tests can also drive Session headlessly without a TTY.
type Session struct {
	app        App
	opts       Options
	bridge     *protocolBridge
	controller *nativeframe.Controller
	hooks      sessionHooks

	tree       *view.Tree
	buf        *cell.Buffer
	width      int
	height     int
	splitWidth int
	focused    bool

	alerts     []string
	asking     *askState
	presenting *presentState

	selectedRow map[string]int
	detailsOpen map[string]bool
	typedSearch map[string]string
	timers      []*pendingTimer

	quitRequested bool
	shutdownDone  bool
}

// NewSession creates a headless-ready terminal session for app. By default,
// backend commands run inline and timers (search debounce, draft checkpoints)
// queue until FlushTimers is called.
func NewSession(app App, opts Options) *Session {
	return newSession(app, opts, sessionHooks{})
}

func newSession(app App, opts Options, hooks sessionHooks) *Session {
	splitWidth := opts.SplitWidth
	if splitWidth <= 0 {
		splitWidth = DefaultSplitWidth
	}
	bridge := newProtocolBridge(app)
	s := &Session{
		app:         app,
		opts:        opts,
		bridge:      bridge,
		hooks:       hooks,
		tree:        view.NewTree(uni.Codepoints),
		width:       80,
		height:      24,
		splitWidth:  splitWidth,
		focused:     true,
		selectedRow: make(map[string]int),
		detailsOpen: make(map[string]bool),
		typedSearch: make(map[string]string),
	}
	run := hooks.run
	if run == nil {
		run = func(work func() func()) {
			if done := work(); done != nil {
				done()
			}
		}
	}
	r := renderer
	r.Capabilities = maps.Clone(renderer.Capabilities)
	s.controller = nativeframe.NewController(r, bridge.app(), s, run)
	return s
}

// Start runs App.Start(dataDir), negotiates hello, and opens the root route.
func (s *Session) Start(dataDir string) {
	s.controller.Start(dataDir)
}

// Connect negotiates hello against an already-started app and opens route.
func (s *Session) Connect(route string, ready func(error)) {
	if ready == nil {
		ready = func(error) {}
	}
	s.controller.Connect(route, ready)
}

// Shutdown drains in-flight commands, sends a clean disconnect for the active
// connection, and stops the app if Start started it.
func (s *Session) Shutdown() error {
	if s.shutdownDone {
		return nil
	}
	s.shutdownDone = true
	s.cancelTimers()
	err := s.controller.Shutdown()
	// If Connect was used (caller owns Stop), disconnect explicitly now.
	err = errors.Join(err, s.bridge.Disconnect())
	return err
}

// Controller returns the underlying nativeframe controller.
func (s *Session) Controller() *nativeframe.Controller { return s.controller }

// Tree returns the retained tui view tree.
func (s *Session) Tree() *view.Tree { return s.tree }

// Contract returns the negotiated protocol contract, if hello completed.
func (s *Session) Contract() (nativeui.Contract, bool) { return s.bridge.Contract() }

// NegotiatedHello returns the accepted (or last attempted) hello payload.
func (s *Session) NegotiatedHello() *nativeui.Hello { return s.bridge.LastHello() }

// HelloAttempts returns how many hello negotiation attempts were sent.
func (s *Session) HelloAttempts() int { return s.bridge.HelloAttempts() }

// QuitRequested reports whether a clean quit completed.
func (s *Session) QuitRequested() bool { return s.quitRequested }

// Focused reports whether the terminal currently has foreground focus.
func (s *Session) Focused() bool { return s.focused }

// SetFocused updates foreground terminal focus state (e.g. for clipboard gating).
func (s *Session) SetFocused(focused bool) { s.focused = focused }

// Wide reports whether the current viewport uses master-detail layout.
func (s *Session) Wide() bool { return s.width >= s.splitWidth }

// Frame returns the controller's current mapped frame for the viewport width.
func (s *Session) Frame() nativeframe.Frame { return s.controller.Frame(s.Wide()) }

// PendingTimers returns the number of active queued headless timers.
func (s *Session) PendingTimers() int {
	n := 0
	for _, t := range s.timers {
		if !t.canceled {
			n++
		}
	}
	return n
}

// FlushTimers runs all queued headless timers in FIFO order.
func (s *Session) FlushTimers() {
	for {
		var ready []*pendingTimer
		for _, t := range s.timers {
			if !t.canceled {
				t.canceled = true
				ready = append(ready, t)
			}
		}
		s.timers = nil
		if len(ready) == 0 {
			return
		}
		for _, t := range ready {
			t.fn()
		}
	}
}

func (s *Session) cancelTimers() {
	for _, t := range s.timers {
		t.canceled = true
	}
	s.timers = nil
}

// Changed implements nativeframe.Surface.
func (s *Session) Changed() {
	if s.hooks.changed != nil {
		s.hooks.changed()
	}
}

// Alert implements nativeframe.Surface.
func (s *Session) Alert(message string) {
	if strings.TrimSpace(message) == "" {
		return
	}
	s.alerts = append(s.alerts, message)
	s.Changed()
}

// Ask implements nativeframe.Surface.
func (s *Session) Ask(prompt nativeframe.LeavePrompt, answer func(string)) {
	s.asking = &askState{prompt: prompt, answer: answer}
	s.Changed()
}

// Present implements nativeframe.Surface.
func (s *Session) Present(view nativeframe.PresentView, answer func(string, []string)) {
	s.presenting = &presentState{view: view, answer: answer, picked: slices.Clone(view.Picked)}
	s.Changed()
}

// After implements nativeframe.Surface.
func (s *Session) After(delay time.Duration, run func()) func() {
	if s.hooks.after != nil {
		return s.hooks.after(delay, run)
	}
	timer := &pendingTimer{delay: delay, fn: run}
	s.timers = append(s.timers, timer)
	return func() { timer.canceled = true }
}

// DesktopServices implements nativeframe.ServiceSurface. Clipboard operations
// are advertised only when configured in Options and are refused while the
// terminal is unfocused/background.
func (s *Session) DesktopServices() nativeframe.DesktopServices {
	var svc nativeframe.DesktopServices
	if s.opts.ClipboardWrite != nil || s.opts.OSC52Write != nil {
		svc.WriteClipboard = func(text string) bool {
			if !s.focused {
				return false
			}
			if err := (sharing.ClipboardResult{Text: text}).Validate(); err != nil {
				return false
			}
			if s.opts.ClipboardWrite != nil {
				return s.opts.ClipboardWrite(text)
			}
			seq, err := EncodeOSC52(text)
			if err != nil {
				return false
			}
			return s.opts.OSC52Write(seq)
		}
	}
	if s.opts.ClipboardRead != nil {
		svc.ReadClipboard = func() nativeui.ServiceResult {
			if !s.focused {
				return nativeui.ServiceResult{
					Status:  nativeui.EffectDenied,
					Message: "Clipboard read requires a focused terminal.",
				}
			}
			text, err := s.opts.ClipboardRead()
			if err != nil {
				return nativeui.ServiceResult{
					Status:  nativeui.EffectFailed,
					Message: "Could not read from the clipboard.",
				}
			}
			res := &sharing.ClipboardResult{Text: text}
			if err := res.Validate(); err != nil {
				return nativeui.ServiceResult{
					Status:  nativeui.EffectFailed,
					Message: "The clipboard returned invalid text.",
				}
			}
			return nativeui.ServiceResult{
				Status:    nativeui.EffectCompleted,
				Clipboard: res,
			}
		}
	}
	return svc
}

func (s *Session) syncSize(width, height int) {
	if width > 0 {
		s.width = width
	}
	if height > 0 {
		s.height = height
	}
}

// Render reconciles, lays out, and draws the current frame into a cell.Buffer
// of size width x height.
func (s *Session) Render(width, height int) *cell.Buffer {
	s.syncSize(width, height)
	if s.buf == nil || s.buf.Width() != s.width || s.buf.Height() != s.height {
		s.buf = cell.NewBuffer(s.width, s.height)
	}
	s.tree.Frame(s.Element(), s.buf)
	return s.buf
}

// Resize updates the terminal dimensions and relayouts the current frame.
func (s *Session) Resize(width, height int) *cell.Buffer {
	return s.Render(width, height)
}

// ScreenText returns the current rendered buffer as newline-separated text with
// trailing spaces trimmed per line.
func (s *Session) ScreenText() string {
	if s.buf == nil {
		s.Render(s.width, s.height)
	}
	lines := make([]string, s.buf.Height())
	for y := 0; y < s.buf.Height(); y++ {
		var b strings.Builder
		for x := 0; x < s.buf.Width(); x++ {
			c := s.buf.At(x, y)
			if c.IsContinuation() {
				continue
			}
			if c.Text == "" {
				b.WriteByte(' ')
			} else {
				b.WriteString(c.Text)
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return strings.Join(lines, "\n")
}

// HandleKey dispatches a key event through the view tree and session shortcuts,
// re-rendering the headless buffer afterwards.
func (s *Session) HandleKey(k input.Key) bool {
	return s.HandleEvent(k)
}

// HandleEvent dispatches an input event (key, mouse, paste, focus) through the
// view tree and session shortcuts, re-rendering the headless buffer afterwards.
func (s *Session) HandleEvent(ev input.Event) bool {
	if s.buf == nil {
		s.Render(s.width, s.height)
	}
	if f, ok := ev.(input.Focus); ok {
		s.focused = f.Focused
		return true
	}
	consumed := s.tree.Dispatch(ev)
	if !consumed {
		consumed = s.handleUnhandled(ev)
	}
	s.Render(s.width, s.height)
	return consumed
}

// RequestQuit asks the controller to leave any dirty forms before quitting.
// If a dirty form exists, the leave prompt opens; choosing Keep Editing cancels
// the quit.
func (s *Session) RequestQuit() {
	if s.asking != nil {
		return
	}
	if s.controller.Busy() {
		return
	}
	s.controller.Close(func() {
		s.quitRequested = true
		if s.hooks.quit != nil {
			s.hooks.quit()
		}
	})
}

func (s *Session) handleUnhandled(ev input.Event) bool {
	switch e := ev.(type) {
	case input.Focus:
		s.focused = e.Focused
		return true
	case input.Key:
		if e.Code == input.KeyRune && e.Rune == 'c' && e.Mods == input.ModCtrl {
			s.RequestQuit()
			return true
		}
		if s.hasOverlay() {
			return false
		}
		if s.controller.Busy() {
			return false
		}
		frame := s.Frame()
		switch {
		case e.Code == input.KeyEscape && e.Mods == 0:
			if frame.Sheet != nil {
				s.controller.CloseSheet()
				return true
			}
			if top, ok := topPane(frame); ok && top.CanGoBack {
				s.controller.Back()
				return true
			}
		case e.Code == input.KeyLeft && e.Mods == input.ModAlt:
			if top, ok := topPane(frame); ok && top.CanGoBack {
				s.controller.Back()
				return true
			}
		case e.Code == input.KeyRune && e.Rune == 'q' && e.Mods == 0:
			s.RequestQuit()
			return true
		}
	}
	return false
}

func (s *Session) hasOverlay() bool {
	return len(s.alerts) > 0 || s.asking != nil || s.presenting != nil
}

func topPane(frame nativeframe.Frame) (nativeframe.PaneView, bool) {
	if frame.Sheet != nil {
		return frame.Sheet.Pane, true
	}
	if len(frame.Panes) == 0 {
		return nativeframe.PaneView{}, false
	}
	return frame.Panes[len(frame.Panes)-1], true
}

func (s *Session) forgetTypedSearch(frame nativeframe.Frame) {
	shown := make(map[string]string)
	for _, pane := range frame.Panes {
		if pane.List != nil && pane.List.Search != nil {
			shown[pane.List.Search.Route] = pane.List.Search.Value
		}
	}
	if frame.Sheet != nil && frame.Sheet.Pane.List != nil && frame.Sheet.Pane.List.Search != nil {
		shown[frame.Sheet.Pane.List.Search.Route] = frame.Sheet.Pane.List.Search.Value
	}
	for route, typed := range s.typedSearch {
		if val, ok := shown[route]; !ok || val == typed {
			delete(s.typedSearch, route)
		}
	}
}

func (s *Session) listCursorKey(pane nativeframe.PaneView) string {
	return fmt.Sprintf("list-%d-%s", pane.Level, pane.Route)
}

func (s *Session) tableCursorKey(pane nativeframe.PaneView) string {
	return fmt.Sprintf("table-%d-%s", pane.Level, pane.Route)
}
