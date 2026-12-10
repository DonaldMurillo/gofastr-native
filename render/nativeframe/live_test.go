package nativeframe

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
)

// liveStarted starts the fixture on its /live list with backend work run
// by run.
func liveStarted(t *testing.T, run Runner) (*framefixture.Fixture, *Controller, *recorder) {
	t.Helper()
	f := framefixture.New(t)
	f.First = "/live"
	surface := &recorder{}
	c := NewController(testRenderer, appOf(f), surface, run)
	c.Start(t.TempDir())
	return f, c, surface
}

// background runs backend work on goroutines, as a window does, and
// hands each result to the test, which applies it on its own goroutine.
type background struct{ done chan func() }

func newBackground() *background { return &background{done: make(chan func(), 16)} }

func (b *background) run(work func() func()) { go func() { b.done <- work() }() }

// settle applies results until until reports true.
func (b *background) settle(t *testing.T, until func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !until() {
		select {
		case done := <-b.done:
			done()
		case <-deadline:
			t.Fatal("the controller did not settle")
		}
	}
}

// flush applies the results that arrive within a short wait, such as
// the late reply to a watch that was ended.
func (b *background) flush() {
	for {
		select {
		case done := <-b.done:
			done()
		case <-time.After(200 * time.Millisecond):
			return
		}
	}
}

func liveTitles(t *testing.T, c *Controller, wide bool) []string {
	t.Helper()
	list := c.Frame(wide).Panes[0].List
	if list == nil {
		t.Fatal("no list on view")
	}
	return titles(list)
}

func TestLiveChangeRefreshesTheList(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	frame := c.Frame(false)
	if frame.Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("status %q, %d timers", frame.Status, surface.pending())
	}
	key := frame.Panes[0].Key
	surface.fire() // the first watch: nothing changed
	if got := f.Watches(); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("watches %v", got)
	}
	f.SetLive("v2", "Alpha", "Beta", "Gamma")
	surface.fire()
	frame = c.Frame(false)
	if got := titles(frame.Panes[0].List); !slices.Equal(got, []string{"Alpha", "Beta", "Gamma"}) {
		t.Fatalf("rows %v", got)
	}
	// The same pane, so the window keeps its scroll position.
	if frame.Panes[0].Key != key || frame.Status != "Live updates" {
		t.Errorf("key %q, was %q; status %q", frame.Panes[0].Key, key, frame.Status)
	}
	surface.fire()
	if got := f.Watches(); !slices.Equal(got, []string{"v1", "v1", "v2"}) {
		t.Fatalf("watches %v, want the new version watched", got)
	}
}

func TestProgressUpdatesKeepPaneIdentity(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/progress"
	surface := &recorder{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	if before.Progress == nil || before.Progress.Value != 0 {
		t.Fatalf("initial pane = %+v", before)
	}
	check := func(value int32) {
		t.Helper()
		pane := c.Frame(false).Panes[0]
		if pane.Key != before.Key || c.Depth() != 1 || pane.Progress == nil || pane.Progress.Value != value {
			t.Fatalf("pane = %+v, depth = %d, progress = %+v, want key %q and value %d", pane, c.Depth(), pane.Progress, before.Key, value)
		}
	}
	c.Action(0, "advance")
	check(1)
	f.SetProgress(8)
	surface.fire()
	check(8)
}

func TestProgressActionKeepsUnsubmittedFormValues(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/progress?form=yes"
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityProgress] = nativeui.SupportAvailable
	c := NewController(renderer, appOf(f), &recorder{}, inline)
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	instance := c.stack[0].instance
	c.Edit(0, "folder", "Work in progress")
	c.Action(0, "advance")
	pane := c.Frame(false).Panes[0]
	if pane.Key != before.Key || c.stack[0].instance != instance || pane.Form == nil || pane.Form.Fields[0].Value != "Work in progress" || pane.Progress == nil || pane.Progress.Value != 1 {
		t.Fatalf("pane = %+v, form = %+v, progress = %+v", pane, pane.Form, pane.Progress)
	}
}

func TestLiveRefreshKeepsTheRowOpenBesideIt(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	c.Frame(true)
	c.OpenRow(0, 1)
	if c.Depth() != 2 || c.Frame(true).Panes[0].List.Selected != 1 {
		t.Fatalf("depth %d", c.Depth())
	}
	// A row opened since the list was, so the list is read again before
	// it is watched; the row stays open.
	surface.fire()
	if c.Depth() != 2 || len(f.Watches()) != 0 || surface.pending() != 1 {
		t.Fatalf("depth %d, watches %v", c.Depth(), f.Watches())
	}
	surface.fire()
	f.SetLive("v2", "Zero", "Alpha", "Beta")
	surface.fire()
	frame := c.Frame(true)
	list := frame.Panes[0].List
	if !slices.Equal(titles(list), []string{"Zero", "Alpha", "Beta"}) || list.Selected != 2 || c.Depth() != 2 || frame.Panes[1].Heading != "Row Beta" {
		t.Fatalf("rows %v, selected %d, depth %d", titles(list), list.Selected, c.Depth())
	}
}

func TestLiveUnchangedWatchesAgain(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	instance := c.stack[0].instance
	for range 3 {
		if surface.pending() != 1 {
			t.Fatalf("%d timers, want the pause before the next watch", surface.pending())
		}
		surface.fire()
	}
	if got := f.Watches(); len(got) != 3 || c.stack[0].instance != instance {
		t.Fatalf("watches %v; list read again: %v", got, c.stack[0].instance != instance)
	}
	for _, timer := range surface.timers {
		if timer.delay != LivePause {
			t.Errorf("waited %v between watches", timer.delay)
		}
	}
}

// blockingWatch makes /live's watches wait for their cancellation, and
// reports each start and each cancellation.
func blockingWatch(f *framefixture.Fixture) (started, cancelled chan string) {
	started, cancelled = make(chan string, 8), make(chan string, 8)
	f.Watch(func(ctx context.Context, version string) (string, error) {
		started <- version
		<-ctx.Done()
		cancelled <- version
		return version, nil
	})
	return started, cancelled
}

func receive(t *testing.T, events chan string, what string) {
	t.Helper()
	select {
	case <-events:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

func TestLiveOpeningAScreenEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, cancelled := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	c.OpenRow(0, 0)
	receive(t, cancelled, "opening a row did not end the watch")
	b.settle(t, func() bool { return !c.Busy() && c.Depth() == 2 })
	// The watch's late reply changes nothing, and nothing is watched
	// while the row's screen covers the list.
	b.flush()
	if frame := c.Frame(false); frame.Status != "" || frame.Panes[0].Heading != "Row Alpha" || surface.pending() != 0 {
		t.Fatalf("status %q, heading %q, %d timers", frame.Status, frame.Panes[0].Heading, surface.pending())
	}
}

func TestLiveTypingASearchEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, cancelled := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	c.Search(0, "Al")
	receive(t, cancelled, "typing did not end the watch")
	// The search runs once typing pauses; its results are watched.
	surface.fire()
	b.settle(t, func() bool { return !c.Busy() && c.stack[0].screen.Values["q"] == "Al" })
	if got := liveTitles(t, c, false); !slices.Equal(got, []string{"Alpha"}) {
		t.Fatalf("rows %v", got)
	}
	f.Watch(nil)
	surface.fire()
	b.settle(t, func() bool { return len(f.Watches()) == 2 })
	if c.Frame(false).Status != "Live updates" {
		t.Fatalf("status %q", c.Frame(false).Status)
	}
}

func TestLiveErrorStopsAndSaysSo(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	f.Watch(func(context.Context, string) (string, error) { return "", errors.New("offline") })
	surface.fire()
	status := c.Frame(false).Status
	if !strings.HasPrefix(status, "Live updates stopped.") || surface.pending() != 0 {
		t.Fatalf("status %q, %d timers", status, surface.pending())
	}
	// Live updates start again when the list is read for a new query.
	f.Watch(nil)
	c.Query(0, "q", "B")
	if c.Frame(false).Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("after a search: status %q, %d timers", c.Frame(false).Status, surface.pending())
	}
}

func TestLiveNoWatchUnderASheetOrBesideAForm(t *testing.T) {
	f, c, surface := liveStarted(t, inline)
	c.Action(0, "sheet")
	if frame := c.Frame(true); frame.Sheet == nil || frame.Status != "" || surface.pending() != 0 {
		t.Fatalf("sheet %v, status %q, %d timers", frame.Sheet != nil, frame.Status, surface.pending())
	}
	c.CloseSheet()
	if c.Frame(true).Status != "Live updates" || surface.pending() != 1 {
		t.Fatalf("after the sheet: status %q, %d timers", c.Frame(true).Status, surface.pending())
	}
	surface.fire()
	watched := len(f.Watches())
	c.Action(0, "rename")
	if frame := c.Frame(true); len(frame.Panes) != 2 || frame.Panes[1].Form == nil || frame.Status != "" || surface.pending() != 0 {
		t.Fatalf("beside a form: %d panes, status %q, %d timers", len(frame.Panes), frame.Status, surface.pending())
	}
	surface.fire()
	if len(f.Watches()) != watched {
		t.Fatalf("watched beside a form: %v", f.Watches())
	}
}

func TestLiveNeedsTheCapability(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/live"
	surface := &recorder{}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	delete(renderer.Capabilities, nativeui.CapabilityLive)
	c := NewController(renderer, appOf(f), surface, inline)
	c.Start(t.TempDir())
	if c.Frame(false).Status != "" || surface.pending() != 0 {
		t.Fatalf("status %q, %d timers", c.Frame(false).Status, surface.pending())
	}
}

func TestLiveShutdownEndsTheWatch(t *testing.T) {
	b := newBackground()
	f, c, surface := liveStarted(t, b.run)
	b.settle(t, c.Started)
	started, _ := blockingWatch(f)
	surface.fire()
	receive(t, started, "no watch started")
	done := make(chan error, 1)
	go func() { done <- c.Shutdown() }()
	select {
	case err := <-done:
		if err != nil || !f.Stopped {
			t.Fatalf("shutdown: %v, stopped %v", err, f.Stopped)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waited for the watch")
	}
}

// A watch does not wait its turn in the command order, so it can reach
// the runtime after the checkpoint meant to end it. Shutdown still ends
// it at once rather than waiting out nativeui.WatchTimeout.
func TestLiveShutdownEndsAWatchThatArrivesLate(t *testing.T) {
	f := framefixture.New(t)
	f.First = "/live"
	arrived, gate := make(chan string, 1), make(chan struct{})
	app := appOf(f)
	command := app.Command
	app.Command = func(payload string) (string, error) {
		if strings.Contains(payload, `"kind":"watch"`) {
			arrived <- "watch"
			<-gate
		}
		return command(payload)
	}
	b := newBackground()
	surface := &recorder{}
	c := NewController(testRenderer, app, surface, b.run)
	c.Start(t.TempDir())
	b.settle(t, c.Started)
	started, _ := blockingWatch(f)
	surface.fire()
	receive(t, arrived, "no watch was sent")
	done := make(chan error, 1)
	begun := time.Now()
	go func() { done <- c.Shutdown() }()
	// Let the first checkpoint reach the runtime before the watch does.
	time.Sleep(200 * time.Millisecond)
	close(gate)
	receive(t, started, "the watch did not reach the runtime")
	select {
	case err := <-done:
		if err != nil || time.Since(begun) > 3*time.Second {
			t.Fatalf("shutdown: %v after %v", err, time.Since(begun))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waited for the late watch")
	}
}
