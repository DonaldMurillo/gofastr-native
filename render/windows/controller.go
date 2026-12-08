package windows

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// CheckpointDelay is how long after the last edit a form's buffer goes to
// the runtime, so Go sees it a few times a second rather than per key.
const CheckpointDelay = 250 * time.Millisecond

// Surface is what the controller needs from a window. The Win32 window
// implements it; tests use a recorder.
type Surface interface {
	// Changed asks the window to draw the controller's current Frame.
	Changed()
	Alert(message string)
	// Ask shows prompt and calls answer with "keep", "discard", or "" to
	// keep editing.
	Ask(prompt LeavePrompt, answer func(choice string))
	// After runs run on the window's thread after delay. cancel stops it
	// if it has not run.
	After(delay time.Duration, run func()) (cancel func())
}

// Runner moves backend work off the window's thread. work runs elsewhere;
// the function it returns runs back on the window's thread.
type Runner func(work func() func())

// session is one open screen instance: the runtime's instance of it and,
// for a form, the live editing buffer. The buffer stays here; the runtime
// sees it at checkpoints, actions and leave.
type session struct {
	instance string
	screen   nativeui.Screen
	editor   *nativeui.EditorState
	values   map[string]string
	// revision goes up on every edit; the runtime rejects commands older
	// than the newest it has seen.
	revision uint64
	// changed marks edits the runtime has not acknowledged.
	changed bool
	serial  int
	// row is the parent list row that opened this screen, or -1.
	row int
	// destination is the route of that row. Rows can move when the list
	// is read again, so row is found again from it.
	destination string
	// errors are field messages from the last failed action.
	errors map[string]string
	// message is shown under the form instead of its status.
	message string
	// reported is the revision a failure was reported at. The editor
	// keeps the failure's message until the next save; typing since then
	// hides it.
	reported uint64
	// version goes up when values change for a reason other than typing,
	// so the window writes them into its controls.
	version          int
	cancelCheckpoint func()
	closed           bool
}

func (s *session) isForm() bool { return s.screen.Form != nil }

// dirty reports unsaved edits, typed or restored from a draft.
func (s *session) dirty() bool {
	return s.isForm() && (s.changed || (s.editor != nil && s.editor.Dirty))
}

func (s *session) stopCheckpoint() {
	if s.cancelCheckpoint != nil {
		s.cancelCheckpoint()
		s.cancelCheckpoint = nil
	}
}

// initialValues are a form's field values with a restored draft over
// them, or a screen's own values.
func initialValues(screen nativeui.Screen, editor *nativeui.EditorState) map[string]string {
	values := map[string]string{}
	if screen.Form == nil {
		maps.Copy(values, screen.Values)
		return values
	}
	for _, field := range screen.Form.Fields {
		values[field.Key] = field.Value
	}
	if editor != nil {
		for key, value := range editor.Values {
			if _, ok := values[key]; ok {
				values[key] = value
			}
		}
	}
	return values
}

// Controller keeps the navigation stack, talks to the runtime and turns
// screens into frames. Call its methods only on the window's thread.
type Controller struct {
	app        App
	surface    Surface
	run        Runner
	connection string
	stack      []*session
	serial     int
	busy       bool
	status     string
	started    bool
	failed     string
	wide       bool
	// waiting is the latest row or tab chosen while busy. It runs when
	// the controller is free.
	waiting func()

	// Commands run in the order they were sent, one at a time.
	order   sync.Mutex
	turn    *sync.Cond
	tickets uint64
	serving uint64

	// startDone closes when the app's Start returns; appStarted is set
	// first if it succeeded. Both are read by Shutdown.
	startDone  chan struct{}
	appStarted atomic.Bool
	// calls counts backend calls scheduled and not yet returned, so
	// Shutdown never stops the app under an accepted action.
	calls sync.WaitGroup
}

// NewController returns a controller that draws into surface.
func NewController(app App, surface Surface, run Runner) *Controller {
	c := &Controller{app: app, surface: surface}
	c.turn = sync.NewCond(&c.order)
	c.run = func(work func() func()) {
		c.calls.Add(1)
		run(func() func() {
			defer c.calls.Done()
			return work()
		})
	}
	return c
}

// Start runs the app's Start in dataDir, connects to the runtime and
// opens the root route.
func (c *Controller) Start(dataDir string) {
	c.begin("Starting…")
	c.startDone = make(chan struct{})
	c.run(func() func() {
		err := c.app.Start(dataDir)
		if err == nil {
			c.appStarted.Store(true)
		}
		close(c.startDone)
		if err != nil {
			return func() { c.startFailed("The app could not start: " + err.Error()) }
		}
		root := c.app.Root()
		return func() { c.hello(root) }
	})
}

func (c *Controller) hello(root string) {
	hello := &nativeui.Hello{Minimum: nativeui.ProtocolVersion, Maximum: nativeui.ProtocolVersion, Renderer: RendererName, Capabilities: maps.Clone(advertised)}
	c.command(nativeui.Command{Kind: "hello", Hello: hello}, func(reply nativeui.Reply, err error) {
		if message := replyFailure(reply, err, "The app did not accept this window."); message != "" {
			c.startFailed(message)
			return
		}
		c.connection = reply.Connection
		c.open(root, nil, func(s *session) {
			c.started = true
			c.stack = []*session{s}
			c.finish("")
		}, func(message string) { c.startFailed("The first screen could not be shown: " + message) })
	})
}

func (c *Controller) startFailed(message string) {
	c.busy, c.status = false, ""
	c.failed = message
	c.surface.Changed()
	c.surface.Alert(message)
}

// Started reports whether the first screen is showing.
func (c *Controller) Started() bool { return c.started }

// Shutdown waits for a Start in progress and for every backend call
// already scheduled, then runs the app's Stop if Start succeeded. Call it
// once, after Close lets the window go.
func (c *Controller) Shutdown() error {
	if c.startDone == nil {
		return nil
	}
	for _, s := range c.stack {
		s.stopCheckpoint()
	}
	c.calls.Wait()
	if !c.appStarted.Load() {
		return nil
	}
	return c.app.Stop()
}

// Busy reports whether a request is in flight.
func (c *Controller) Busy() bool { return c.busy }

// Depth is the number of screens on the navigation stack.
func (c *Controller) Depth() int { return len(c.stack) }

// Frame returns what to draw. wide reports whether the window has room
// for a list and a detail pane side by side.
func (c *Controller) Frame(wide bool) Frame {
	c.wide = wide
	frame := Frame{Title: c.app.Name, ActiveTab: -1, Busy: c.busy}
	if len(c.stack) == 0 {
		frame.Panes = []PaneView{{Key: "empty", Heading: c.app.Name, Text: c.failed}}
		frame.Status = c.status
		return frame
	}
	n := len(c.stack)
	top := c.stack[n-1]
	if top.screen.Title != "" {
		frame.Title = top.screen.Title
	}
	for i, tab := range top.screen.Tabs {
		frame.Tabs = append(frame.Tabs, TabView{ID: tab.ID, Label: tab.Label, Glyph: Glyphs[tab.Icon]})
		if tab.ID == top.screen.ActiveTab {
			frame.ActiveTab = i
		}
	}
	switch {
	case wide && navigable(top.screen):
		frame.Panes = []PaneView{c.pane(n-1, -1)}
		frame.Placeholder = "Select an item to see it here."
	case wide && n >= 2 && navigable(c.stack[n-2].screen):
		frame.Panes = []PaneView{c.pane(n-2, top.row), c.pane(n-1, -1)}
		frame.Panes[1].CanGoBack = false
	default:
		frame.Panes = []PaneView{c.pane(n-1, -1)}
	}
	frame.Status = joinStatus(c.status, frame.Panes[len(frame.Panes)-1].Notice)
	return frame
}

func (c *Controller) pane(level, selected int) PaneView {
	s := c.stack[level]
	pane := MapScreen(s.screen)
	pane.Level = level
	pane.Key = fmt.Sprint(s.serial)
	pane.CanGoBack = level > 0
	if pane.List != nil {
		pane.List.Selected = selected
	}
	if pane.Form != nil {
		pane.Form.Key = pane.Key
		pane.Form.Version = s.version
		editor := s.editor
		if editor != nil && editor.Message != "" && s.revision > s.reported {
			quiet := *editor
			quiet.Message = ""
			editor = &quiet
		}
		pane.Form.Status = formStatus(*s.screen.Form, editor, s.changed, s.message)
		for i := range pane.Form.Fields {
			field := &pane.Form.Fields[i]
			if value, ok := s.values[field.Key]; ok {
				field.Value = value
			}
			field.Error = s.errors[field.Key]
		}
	}
	return pane
}

// navigable reports whether a screen's list opens screens of its own, so
// it can sit beside them in master-detail.
func navigable(screen nativeui.Screen) bool {
	if screen.List == nil || screen.Form != nil || blocked(screen) != "" {
		return false
	}
	for _, row := range screen.List.Rows {
		if row.Destination != "" {
			return true
		}
	}
	return false
}

// rowFor is the index of the row on s that opens route, or -1.
func rowFor(s *session, route string) int {
	if s.screen.List == nil || route == "" {
		return -1
	}
	return slices.IndexFunc(s.screen.List.Rows, func(row nativeui.Row) bool { return row.Destination == route })
}

// at returns the session at level, or nil.
func (c *Controller) at(level int) *session {
	if level < 0 || level >= len(c.stack) {
		return nil
	}
	return c.stack[level]
}

// OpenRow opens row index of the list on the screen at level. Screens
// above level are left first, so in master-detail the new screen replaces
// the open one once its unsaved changes are kept or discarded.
func (c *Controller) OpenRow(level, index int) {
	s := c.at(level)
	if s == nil {
		return
	}
	if s.screen.List == nil || index < 0 || index >= len(s.screen.List.Rows) {
		return
	}
	if c.busy {
		// The list may be read again before this runs and its rows move,
		// so the row is remembered by where it leads.
		route := s.screen.List.Rows[index].Destination
		c.waiting = func() {
			if parent := c.at(level); parent != nil {
				if at := rowFor(parent, route); at >= 0 {
					c.OpenRow(level, at)
				}
			}
		}
		return
	}
	if blocked(s.screen) != "" {
		return
	}
	row := s.screen.List.Rows[index]
	if row.Disabled || row.Destination == "" {
		return
	}
	if len(c.stack) == level+2 && c.stack[level+1].row == index {
		return // already open
	}
	serial := s.serial
	c.leaveFrom(level+1, func() {
		if c.at(level) == nil || c.stack[level].serial != serial {
			c.surface.Changed()
			return
		}
		c.begin("Opening…")
		c.open(row.Destination, nil, func(fresh *session) {
			fresh.row, fresh.destination = index, row.Destination
			c.replaceAbove(level, serial, fresh)
			c.finish("")
		}, c.openFailed)
	}, c.surface.Changed)
}

// OpenTab replaces the navigation stack with tab index's route, after
// leaving every open form.
func (c *Controller) OpenTab(index int) {
	if len(c.stack) == 0 {
		return
	}
	if c.busy {
		c.waiting = func() { c.OpenTab(index) }
		return
	}
	tabs := c.stack[len(c.stack)-1].screen.Tabs
	if index < 0 || index >= len(tabs) {
		return
	}
	tab := tabs[index]
	if len(c.stack) == 1 && c.stack[0].screen.Route == tab.Route {
		return
	}
	c.leaveFrom(0, func() {
		c.begin("Opening…")
		c.open(tab.Route, nil, func(fresh *session) {
			c.closeFrom(0)
			c.stack = []*session{fresh}
			c.finish("")
		}, c.openFailed)
	}, c.surface.Changed)
}

// Back leaves the top screen and shows the one below it, read again.
func (c *Controller) Back() {
	if c.busy || len(c.stack) < 2 {
		return
	}
	top := c.stack[len(c.stack)-1]
	c.leave(top, func() {
		if len(c.stack) < 2 || c.stack[len(c.stack)-1] != top {
			return
		}
		c.closeFrom(len(c.stack) - 1)
		c.status = ""
		c.reload(nil)
	}, c.surface.Changed)
}

// Close leaves every open form, top first, and calls proceed when the
// window may close. A person who keeps editing cancels it.
func (c *Controller) Close(proceed func()) {
	if !c.started {
		proceed()
		return
	}
	c.leaveFrom(0, proceed, c.surface.Changed)
}

// Edit records a change to field key of the form at level.
func (c *Controller) Edit(level int, key string, value string) {
	s := c.at(level)
	if s == nil || !s.isForm() {
		return
	}
	if old, ok := s.values[key]; !ok || old == value {
		return
	}
	s.values[key] = value
	s.revision++
	s.changed = true
	s.message = ""
	s.stopCheckpoint()
	s.cancelCheckpoint = c.surface.After(CheckpointDelay, func() { c.checkpoint(s) })
	c.surface.Changed()
}

func (c *Controller) checkpoint(s *session) {
	s.cancelCheckpoint = nil
	if s.closed {
		return
	}
	revision := s.revision
	c.send(s, "checkpoint", nil, func(reply nativeui.Reply, err error) {
		if err != nil || reply.Error != nil || reply.Editor == nil || reply.Revision != s.revision || s.closed {
			return
		}
		s.editor = reply.Editor
		if revision == s.revision {
			s.changed = false
		}
		c.surface.Changed()
	})
}

// Action runs action id on the screen at level and follows its result.
func (c *Controller) Action(level int, id string) {
	s := c.at(level)
	if s == nil || c.busy || blocked(s.screen) != "" || !slices.ContainsFunc(s.screen.Actions, func(a nativeui.Action) bool { return a.ID == id }) {
		return
	}
	s.stopCheckpoint()
	request := requestID()
	c.begin("Working…")
	c.send(s, "action", func(command *nativeui.Command) {
		command.RequestID, command.Action = request, id
	}, func(reply nativeui.Reply, err error) {
		switch {
		case err != nil:
			c.busy, c.status = false, ""
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
		case reply.Error != nil && reply.Response == nil:
			c.busy, c.status = false, ""
			if reply.Editor != nil {
				s.editor = reply.Editor
			}
			c.report(s, reply.Error)
		default:
			c.complete(request, s, 1)
		}
	})
}

// complete reads an action's settled result. The action never runs twice.
// An edit made while it ran makes the reply describe an older buffer, so
// complete asks again once against the newest one, and otherwise reports
// that the result could not be confirmed instead of replacing newer typing.
func (c *Controller) complete(request string, s *session, retries int) {
	sent := s.revision
	c.send(s, "complete", func(command *nativeui.Command) { command.RequestID = request }, func(reply nativeui.Reply, err error) {
		if err != nil {
			c.busy, c.status = false, ""
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
			return
		}
		outdated := (reply.Error != nil && reply.Error.Code == "stale") || (reply.Error == nil && s.revision != sent)
		if outdated && retries > 0 {
			c.complete(request, s, retries-1)
			return
		}
		c.busy, c.status = false, ""
		if outdated {
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The result could not be confirmed for your newest edits. They are kept; check what was saved."})
			return
		}
		if reply.Editor != nil {
			s.editor = reply.Editor
		}
		if reply.Error != nil {
			c.report(s, reply.Error)
			return
		}
		response := reply.Response
		if response == nil {
			c.finish("")
			return
		}
		if response.Saved != nil && response.Saved.Route != "" {
			s.screen.Route = response.Saved.Route
		}
		if s.isForm() && reply.Editor != nil {
			s.changed = false
			// A clean editor shows the values Go saved, which may be
			// normalized. Newer typing is never replaced.
			if !reply.Editor.Dirty {
				for key, value := range reply.Editor.Values {
					if _, ok := s.values[key]; ok {
						s.values[key] = value
					}
				}
				s.version++
			}
			s.errors, s.message = nil, ""
		}
		c.status = joinStatus(response.Announcement, unsupportedEffect(response.Result))
		c.apply(*response, s)
	})
}

// apply follows an action's result from session s.
func (c *Controller) apply(response nativeui.Response, s *session) {
	level := slices.Index(c.stack, s)
	if level < 0 {
		c.reload(nil)
		return
	}
	navigation := response.Navigation
	switch {
	case navigation != nil && (navigation.Kind == "push" || navigation.Kind == "sheet"):
		route := navigation.Route
		if route == "" && response.Screen != nil {
			route = response.Screen.Route
		}
		if route == "" {
			c.reload(nil)
			return
		}
		// The new screen replaces whatever is open above s, which may
		// have changes to keep or discard first.
		serial := s.serial
		announced := c.status
		c.leaveFrom(level+1, func() {
			c.begin("Opening…")
			c.open(route, nil, func(fresh *session) {
				fresh.row, fresh.destination = rowFor(s, route), route
				c.replaceAbove(level, serial, fresh)
				c.finish(announced)
			}, c.openFailed)
		}, c.surface.Changed)
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss"):
		target := level - 1
		if navigation.Route != "" {
			for i := level - 1; i >= 0; i-- {
				if c.stack[i].screen.Route == navigation.Route {
					target = i
					break
				}
			}
		}
		if target < 0 {
			c.reload(nil)
			return
		}
		// Screens above s, such as a form beside the list that popped,
		// close too, so their unsaved changes are kept or discarded first.
		announced := c.status
		c.leaveFrom(level+1, func() {
			if slices.Index(c.stack, s) != level || c.at(target) == nil {
				c.surface.Changed()
				return
			}
			c.status = announced
			c.closeFrom(target + 1)
			// Beside a list, a saved item stays open as the item it now
			// is, with its row selected.
			if saved := response.Saved; saved != nil && saved.Route != "" && c.wide && navigable(c.stack[target].screen) {
				c.reload(func() {
					parent := c.stack[len(c.stack)-1]
					serial := parent.serial
					c.begin(c.status)
					c.open(saved.Route, nil, func(fresh *session) {
						fresh.row, fresh.destination = rowFor(parent, saved.Route), saved.Route
						c.replaceAbove(len(c.stack)-1, serial, fresh)
						c.finish(c.status)
					}, c.openFailed)
				})
				return
			}
			c.reload(nil)
		}, c.surface.Changed)
	default:
		if response.Screen != nil && !s.isForm() {
			s.screen = *response.Screen
		}
		c.reload(nil)
	}
}

// reload reads the screens on view again, since an action or a closed
// screen may have changed their data. Forms keep their buffers; other
// screens are opened again with the values they were shown with. then,
// when set, runs afterwards, even when a read fails, and must end the
// request with finish.
func (c *Controller) reload(then func()) {
	var stale []*session
	for _, s := range c.stack[max(0, len(c.stack)-2):] {
		if !s.isForm() {
			stale = append(stale, s)
		}
	}
	status := c.status
	var next func(i int)
	next = func(i int) {
		if i == len(stale) {
			if then != nil {
				then() // it ends the request itself
				return
			}
			c.finish(status)
			return
		}
		old := stale[i]
		c.open(old.screen.Route, old.screen.Values, func(fresh *session) {
			if at := slices.Index(c.stack, old); at >= 0 {
				fresh.row, fresh.destination = old.row, old.destination
				c.stack[at] = fresh
				c.closeSession(old)
				// The screen above was opened from one of these rows,
				// which may have moved.
				if above := c.at(at + 1); above != nil && above.destination != "" {
					above.row = rowFor(fresh, above.destination)
				}
			} else {
				c.closeSession(fresh)
			}
			next(i + 1)
		}, func(string) { next(i + 1) })
	}
	c.begin(status)
	next(0)
}

// leaveFrom leaves every session from level up, top first, then calls
// proceed. cancelled runs if one of them stays.
func (c *Controller) leaveFrom(level int, proceed, cancelled func()) {
	var next func(i int)
	next = func(i int) {
		if i < max(level, 0) {
			proceed()
			return
		}
		c.leave(c.stack[i], func() { next(i - 1) }, cancelled)
	}
	next(len(c.stack) - 1)
}

// leave asks the runtime whether s may close and runs proceed when it may:
// at once without unsaved changes, or after the person keeps or discards
// them. cancelled runs when they keep editing or leaving is refused.
func (c *Controller) leave(s *session, proceed, cancelled func()) {
	if s == nil || !s.dirty() {
		proceed()
		return
	}
	if c.busy {
		cancelled()
		return
	}
	cancelled = c.staying(cancelled)
	s.stopCheckpoint()
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", nil, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		if message := replyFailure(reply, err, "Couldn't check the draft."); message != "" || reply.Editor == nil {
			c.notify(s, firstNonEmpty(message, "Couldn't check the draft."))
			cancelled()
			return
		}
		s.editor, s.changed = reply.Editor, false
		if reply.Editor.Pending || reply.Editor.Unknown {
			c.notify(s, firstNonEmpty(reply.Editor.Message, "Wait for the save to finish before leaving."))
			cancelled()
			return
		}
		if reply.Editor.CanLeave {
			proceed()
			return
		}
		c.surface.Changed()
		c.surface.Ask(leavePrompt(s.screen.Form), func(choice string) {
			if choice != "keep" && choice != "discard" {
				cancelled()
				return
			}
			c.choose(s, choice, proceed, cancelled)
		})
	})
}

func (c *Controller) choose(s *session, choice string, proceed, cancelled func()) {
	cancelled = c.staying(cancelled)
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", func(command *nativeui.Command) { command.Choice = choice }, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		editor := reply.Editor
		if message := replyFailure(reply, err, ""); message != "" || editor == nil || !editor.CanLeave || editor.Pending || editor.Unknown {
			c.notify(s, firstNonEmpty(message, "The draft could not be kept. Save it or try again."))
			cancelled()
			return
		}
		s.editor = editor
		proceed()
	})
}

// staying wraps cancelled to also drop a row or tab chosen while the
// leave ran: the person stayed, so it must not open later.
func (c *Controller) staying(cancelled func()) func() {
	return func() {
		c.waiting = nil
		cancelled()
	}
}

// typedSince stays on form s when it was edited while a leave was in
// flight: the answer was for older text, and closing would lose the newer.
func (c *Controller) typedSince(s *session, cancelled func()) {
	s.changed = true
	c.notify(s, "You kept typing, so this form stayed open.")
	cancelled()
}

// report shows a failed action beside a form's fields, or as an alert.
func (c *Controller) report(s *session, failure *nativeui.ActionError) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.errors = failure.Fields
		if s.editor != nil && len(s.editor.Fields) > 0 {
			s.errors = s.editor.Fields
		}
		s.message = failure.Message
		s.reported = s.revision
		c.finish("")
		return
	}
	c.finish("")
	c.surface.Alert(failure.Message)
}

// notify shows message under an open form, or as an alert.
func (c *Controller) notify(s *session, message string) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.message = message
		s.reported = s.revision
		c.surface.Changed()
		return
	}
	c.surface.Changed()
	c.surface.Alert(message)
}

func (c *Controller) openFailed(message string) {
	c.finish("")
	c.surface.Alert(message)
}

// replaceAbove puts fresh above level, closing what was there, if the
// screen at level is still the one with serial.
func (c *Controller) replaceAbove(level, serial int, fresh *session) {
	if c.at(level) == nil || c.stack[level].serial != serial {
		c.closeSession(fresh)
		return
	}
	c.closeFrom(level + 1)
	c.stack = append(c.stack, fresh)
}

// closeFrom closes the sessions from level up and drops them.
func (c *Controller) closeFrom(level int) {
	for _, s := range c.stack[level:] {
		c.closeSession(s)
	}
	c.stack = c.stack[:level]
}

func (c *Controller) closeSession(s *session) {
	if s.closed {
		return
	}
	s.closed = true
	s.stopCheckpoint()
	c.send(s, "close", nil, func(nativeui.Reply, error) {})
}

// open opens an instance of route. A failure goes to failed as a message.
func (c *Controller) open(route string, values map[string]string, done func(*session), failed func(string)) {
	c.command(nativeui.Command{Kind: "open", Route: route, Values: maps.Clone(values)}, func(reply nativeui.Reply, err error) {
		if message := replyFailure(reply, err, "Couldn't open this screen."); message != "" {
			failed(message)
			return
		}
		if reply.Instance == "" || reply.Screen == nil {
			failed("Couldn't open this screen.")
			return
		}
		c.serial++
		done(&session{instance: reply.Instance, screen: *reply.Screen, editor: reply.Editor,
			values: initialValues(*reply.Screen, reply.Editor), serial: c.serial, row: -1})
	})
}

// send sends a command for session s with its current buffer. change
// adds the command's own fields.
func (c *Controller) send(s *session, kind string, change func(*nativeui.Command), done func(nativeui.Reply, error)) {
	command := nativeui.Command{Kind: kind, Instance: s.instance, Revision: s.revision, Values: maps.Clone(s.values)}
	if change != nil {
		change(&command)
	}
	c.command(command, done)
}

// command sends one runtime command off the window's thread and hands its
// reply to done on it. Commands run one at a time, in the order sent.
func (c *Controller) command(command nativeui.Command, done func(nativeui.Reply, error)) {
	command.Version = nativeui.ProtocolVersion
	command.Connection = c.connection
	ticket := c.tickets
	c.tickets++
	c.run(func() func() {
		c.order.Lock()
		for c.serving != ticket {
			c.turn.Wait()
		}
		c.order.Unlock()
		reply, err := call(c.app, command)
		c.order.Lock()
		c.serving++
		c.turn.Broadcast()
		c.order.Unlock()
		return func() { done(reply, err) }
	})
}

func call(app App, command nativeui.Command) (nativeui.Reply, error) {
	payload, err := json.Marshal(command)
	if err != nil {
		return nativeui.Reply{}, err
	}
	encoded, err := app.Command(string(payload))
	if err != nil {
		return nativeui.Reply{}, err
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
		return nativeui.Reply{}, fmt.Errorf("the app's reply is not valid: %w", err)
	}
	if reply.Version != nativeui.ProtocolVersion {
		return nativeui.Reply{}, fmt.Errorf("the app replied with protocol version %d; this window reads version %d", reply.Version, nativeui.ProtocolVersion)
	}
	return reply, nil
}

// replyFailure is the message for a failed call or an error reply, or "".
func replyFailure(reply nativeui.Reply, err error, fallback string) string {
	switch {
	case err != nil:
		return err.Error()
	case reply.Error != nil:
		return firstNonEmpty(reply.Error.Message, fallback)
	}
	return ""
}

// begin marks a request in flight.
func (c *Controller) begin(status string) {
	c.busy, c.status = true, status
	c.surface.Changed()
}

// finish ends the request in flight, shows status, and runs the row or
// tab chosen meanwhile.
func (c *Controller) finish(status string) {
	c.busy, c.status = false, status
	c.surface.Changed()
	if next := c.waiting; next != nil {
		c.waiting = nil
		next()
	}
}

func requestID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
