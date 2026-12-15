package nativeframe

import (
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// LivePause is how long the controller waits before it asks the runtime
// to watch a list: after the list is shown, and after a watch that saw no
// change, so a source that answers at once is not asked in a tight loop.
const LivePause = 150 * time.Millisecond

// liveRetries is how many times in a row a watch is tried again when the
// runtime is still stopping the one before it.
const liveRetries = 3

// liveLine is the status line while a list's data is watched.
const liveLine = "Live updates"

// Live updates (live/v1): while a list, progress or view screen declaring
// Live is on view and nothing else is going on, the controller sends the
// runtime a watch for it. The runtime answers when the list's data has a new
// version, or after nativeui.WatchTimeout with the same one. A new version
// reads the screen again with the same query, keeping its selection and
// its place; a view with view-patch/v1 is patched in place instead. The
// same version is watched again after LivePause.
//
// A watch can block for seconds, so it does not wait in the command
// order: it runs beside the other commands, and every reply is checked on
// the window's thread against what is on view by then. Any other command
// for the list, and any screen opened, makes the runtime end the watch.

// shownLive is the topmost list, progress or view screen on view declaring
// Live, when the renderer provides live/v1, or nil. form reports whether a
// form is on view beside it. There is none while a sheet is open.
func (c *Controller) shownLive() (screen *session, form bool) {
	if c.renderer.Capabilities[nativeui.CapabilityLive] != nativeui.SupportAvailable || c.sheetAt >= 0 || len(c.stack) == 0 {
		return nil, false
	}
	n := c.mainLen()
	shown := []*session{c.stack[n-1]}
	if c.wide && n >= 2 && !c.navigable(c.stack[n-1].screen) && c.navigable(c.stack[n-2].screen) {
		shown = append(shown, c.stack[n-2])
	}
	i := slices.IndexFunc(shown, func(s *session) bool {
		return (s.screen.List != nil || s.screen.Table != nil || s.screen.Progress != nil || s.screen.View != nil) && s.screen.Live != nil && c.renderer.blocked(s.screen) == ""
	})
	if i < 0 {
		return nil, false
	}
	return shown[i], slices.ContainsFunc(shown, (*session).isForm)
}

// liveScreen is shownLive unless an editor is on view or live updates stopped.
func (c *Controller) liveScreen() *session {
	s, form := c.shownLive()
	if s == nil || form || s.liveStopped != "" {
		return nil
	}
	return s
}

// liveStatus is the line about live updates for the list on view, or "".
func (c *Controller) liveStatus() string {
	s, form := c.shownLive()
	switch {
	case s == nil:
		return ""
	case s.liveStopped != "":
		return s.liveStopped
	case form:
		return ""
	}
	return liveLine
}

// liveTarget is the live screen to watch while the controller is idle and
// has no query waiting to be read.
func (c *Controller) liveTarget() *session {
	if c.busy || c.asking || c.filePending || c.cancelSearch != nil {
		return nil
	}
	s := c.liveScreen()
	if s == nil || s.pending != nil || s.loading || s.closed || s.dataVersion == "" {
		return nil
	}
	return s
}

// changed redraws the window and starts or stops watching to match what
// is now on view.
func (c *Controller) changed() {
	c.syncKeepAwake()
	c.surface.Changed()
	c.updateLive()
}

// updateLive watches liveTarget, stopping any other watch first. A new
// watch starts after LivePause, on the window's thread, so it never runs
// in the middle of the change that started it.
func (c *Controller) updateLive() {
	target := c.liveTarget()
	if target != nil && target == c.watched {
		return
	}
	c.stopLive()
	if target == nil {
		return
	}
	c.watched = target
	target.liveRetries = 0
	c.watchAfter(LivePause)
}

// liveCall is one watch sent to the runtime. It runs outside the command
// order, so stopping it must not depend on which reaches the runtime
// first: a watch stopped before it starts never starts, and one that has
// started is checkpointed until it returns.
type liveCall struct {
	mu                 sync.Mutex
	started, cancelled bool
	done               chan struct{}
}

// begin reports whether the watch may go to the runtime, and marks it
// started if so.
func (w *liveCall) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.started = !w.cancelled
	return w.started
}

// cancel stops the watch and reports whether it had already started.
func (w *liveCall) cancel() (started bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cancelled = true
	return w.started
}

// liveEndEvery is how often a stopped watch that has not returned is
// sent another checkpoint.
const liveEndEvery = 50 * time.Millisecond

// stopLive stops watching. A watch already sent is ended in the runtime
// with a checkpoint for its list, as the iOS window does, and its reply
// is ignored.
func (c *Controller) stopLive() {
	s := c.watched
	if s == nil {
		return
	}
	c.watched = nil
	c.liveGen++
	if c.livePause != nil {
		c.livePause()
		c.livePause = nil
	}
	w := c.live
	c.live = nil
	if w == nil || !w.cancel() || s.closed {
		return // not sent, or stopped before it reached the runtime
	}
	c.send(s, "checkpoint", nil, func(nativeui.Reply, error) {})
	// The watch may reach the runtime only after that checkpoint, since
	// it does not wait its turn; checkpoint again until it returns.
	command := nativeui.Command{Kind: "checkpoint", Version: nativeui.ProtocolVersion, Connection: c.connection,
		Instance: s.instance, Revision: s.revision, Values: maps.Clone(s.values)}
	c.run(func() func() {
		for {
			select {
			case <-w.done:
				return func() {}
			case <-time.After(liveEndEvery):
			}
			select {
			case <-w.done:
				return func() {}
			default:
				_, _ = call(c.app, command)
			}
		}
	})
}

// watchAfter sends the watch for c.watched after delay, if it is still
// the list to watch then.
func (c *Controller) watchAfter(delay time.Duration) {
	generation := c.liveGen
	c.livePause = c.surface.After(delay, func() {
		c.livePause = nil
		if generation != c.liveGen || c.watched == nil {
			return
		}
		if s := c.watched; c.liveTarget() == s {
			c.watch(s)
			return
		}
		c.updateLive()
	})
}

// watch sends a watch for list s. A list opened before the newest screen
// was opened is read again first: opening a screen ends every older
// screen's live reads in the runtime.
func (c *Controller) watch(s *session) {
	if s.opened != c.opened {
		c.refreshLive(s, false)
		return
	}
	generation := c.liveGen
	command := nativeui.Command{Kind: "watch", Version: nativeui.ProtocolVersion, Connection: c.connection,
		Instance: s.instance, Revision: s.revision, Values: liveQuery(s.screen), DataVersion: s.dataVersion}
	w := &liveCall{done: make(chan struct{})}
	c.live = w
	c.run(func() func() {
		defer close(w.done)
		if !w.begin() {
			return func() {}
		}
		reply, err := call(c.app, command)
		return func() { c.watchReplied(s, generation, reply, err) }
	})
}

// watchReplied follows the runtime's answer to a watch for s.
func (c *Controller) watchReplied(s *session, generation uint64, reply nativeui.Reply, err error) {
	if generation != c.liveGen || c.watched != s {
		return // stopped meanwhile; a newer watch, if any, has its own reply
	}
	c.live = nil
	if c.liveTarget() != s {
		c.updateLive()
		return
	}
	code := ""
	if reply.Error != nil {
		code = reply.Error.Code
	}
	switch {
	case err != nil:
		c.liveFailed(s, err.Error())
	case code == "stale" || code == "expired":
		// The list's instance is no longer the one on view. It is read
		// again once; a second refusal stops live updates.
		if s.liveRecovered {
			c.liveFailed(s, "This screen changed.")
			return
		}
		c.refreshLive(s, true)
	case code == "pending" || code == "cancelled":
		// The runtime is still stopping an earlier watch.
		if s.liveRetries >= liveRetries {
			c.liveFailed(s, firstNonEmpty(reply.Error.Message, "The app is busy."))
			return
		}
		s.liveRetries++
		c.watchAfter(LivePause)
	case code != "":
		c.liveFailed(s, firstNonEmpty(reply.Error.Message, "The app could not watch this screen."))
	case reply.Changed:
		c.refreshLive(s, false)
	default:
		s.liveRetries, s.liveRecovered = 0, false
		if reply.DataVersion != "" {
			s.dataVersion = reply.DataVersion
		}
		c.watchAfter(LivePause)
	}
}

// liveFailed stops live updates for s and says why in the status line.
// They start again when the list is opened again: from its tab, by going
// back to it, with a new search or filter, or after an action.
func (c *Controller) liveFailed(s *session, message string) {
	s.liveStopped = joinStatus("Live updates stopped.", message)
	c.stopLive()
	c.changed()
}

// refreshLive reads screen s again with the query it shows and puts the new
// instance in its place. The selection carries over, and the new instance
// keeps the pane's key, so the window keeps its scroll position
// and focus. recovered marks a read after the runtime refused a watch,
// so a second refusal stops live updates instead of reading again.
func (c *Controller) refreshLive(s *session, recovered bool) {
	if !slices.Contains(c.stack, s) || s.closed {
		c.updateLive()
		return
	}
	status := c.status
	c.begin(status)
	// A view on the newest screen refreshes in place with a patch. A screen
	// opened before the newest one cannot be watched again without a new
	// instance, so it is read again.
	if c.viewPatchable(s) && s.opened == c.opened && !recovered {
		c.refreshView(s, func(ok bool) {
			if ok {
				s.liveRetries, s.liveRecovered = 0, false
				c.finish(status)
				return
			}
			c.reopenLive(s, status, recovered)
		})
		return
	}
	c.reopenLive(s, status, recovered)
}

// reopenLive reads screen s again with a new instance for refreshLive.
func (c *Controller) reopenLive(s *session, status string, recovered bool) {
	c.open(s.screen.Route, queryValues(s.screen, s.screen.Values), func(fresh *session) {
		at := slices.Index(c.stack, s)
		if at < 0 || s.closed {
			c.closeSession(fresh)
			c.finish(status)
			return
		}
		c.adopt(s, fresh)
		fresh.pending, fresh.serial, fresh.liveRecovered = s.pending, s.serial, recovered
		fresh.paneSerial = s.paneSerial
		c.stack[at] = fresh
		c.closeSession(s)
		c.finish(status)
	}, func(message string) {
		s.liveStopped = joinStatus("Live updates stopped.", message)
		c.finish(status)
	})
}

// liveQuery is the query the runtime authorized for screen: its search,
// its filters' values and its page.
func liveQuery(screen nativeui.Screen) map[string]string {
	query := map[string]string{}
	list := screen.List
	if list == nil {
		return query
	}
	if list.SearchKey != "" {
		query[list.SearchKey] = screen.Values[list.SearchKey]
	}
	for _, field := range list.Filters {
		query[field.Key] = field.Value
	}
	if list.Paging != nil {
		query[list.Paging.Key] = screen.Values[list.Paging.Key]
	}
	return query
}
