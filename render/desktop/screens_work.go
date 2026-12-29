package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// post runs done on the window thread at the next view.
func (w *screens) post(done func()) {
	w.postWork(screensWork{done: done})
}

// Only workers that need shutdown cleanup post cancellation callbacks, before
// decrementing fileWorkers. Closing can therefore collect them after waiting
// for workers. Returns true when work was queued.
func (w *screens) postWork(work screensWork) bool {
	w.mu.Lock()
	if w.closed || (w.stopping && work.cancel == nil) {
		w.mu.Unlock()
		return false
	}
	w.posted = append(w.posted, work)
	stopping := w.stopping
	w.mu.Unlock()
	if !stopping {
		w.signal()
	}
	return true
}

// runFileWork runs work off the window thread (or through a custom runner) and
// keeps fileWorkers active until the completion work item is queued. If posting
// is rejected after close, onDrop runs on the worker without invoking window
// thread callbacks.
func (w *screens) runFileWork(work func() screensWork, onDrop func()) {
	w.fileWorkers.Add(1)
	if w.customRun {
		w.run(func() func() {
			defer w.fileWorkers.Done()
			return work().done
		})
		return
	}
	go func() {
		defer w.fileWorkers.Done()
		item := work()
		if !w.postWork(item) && onDrop != nil {
			onDrop()
		}
	}()
}

func (w *screens) signal() {
	select {
	case w.updates <- struct{}{}:
	default:
	}
}

// drain runs the posted work, including work posted while it runs.
func (w *screens) drain() {
	for {
		w.mu.Lock()
		next := w.posted
		w.posted = nil
		w.mu.Unlock()
		if len(next) == 0 {
			return
		}
		for _, work := range next {
			work.done()
		}
	}
}

// Changed implements nativeframe.Surface.
func (w *screens) Changed() { w.signal() }

// DesktopServices exposes the capabilities installed by RunScreens.
func (w *screens) DesktopServices() nativeframe.DesktopServices { return w.services }

func (w *screens) isClosed() bool {
	w.mu.Lock()
	closed := w.stopping || w.closed
	w.mu.Unlock()
	return closed
}

func (w *screens) fileContext() context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fileCtx == nil {
		w.fileCtx, w.cancelFiles = context.WithCancel(context.Background())
		if w.stopping || w.closed {
			w.cancelFiles()
		}
	}
	return w.fileCtx
}

// OpenWindow implements nativeframe.WindowSurface.
func (w *screens) OpenWindow(route string) {
	if w.openWindow != nil && !w.isClosed() {
		w.openWindow(route)
	}
}

// Alert implements nativeframe.Surface.
func (w *screens) Alert(message string) {
	w.alerts = append(w.alerts, message)
	w.signal()
}

// Ask implements nativeframe.Surface. The answer comes from the dialog's
// buttons.
func (w *screens) Ask(prompt nativeframe.LeavePrompt, answer func(string)) {
	w.asking = &screensAsk{prompt: prompt, answer: answer}
	w.signal()
}

// After implements nativeframe.Surface.
func (w *screens) After(delay time.Duration, run func()) func() {
	w.mu.Lock()
	if w.stopping || w.closed {
		w.mu.Unlock()
		return func() {}
	}
	w.nextTimer++
	id := w.nextTimer
	if w.timers == nil {
		w.timers = map[uint64]func(){}
	}
	cancelled := false
	var stop func() bool
	cancel := func() {
		w.mu.Lock()
		if cancelled {
			w.mu.Unlock()
			return
		}
		cancelled = true
		delete(w.timers, id)
		s := stop
		w.mu.Unlock()
		if s != nil {
			s()
		}
	}
	w.timers[id] = cancel
	w.mu.Unlock()
	s := w.after(delay, func() {
		w.post(func() {
			w.mu.Lock()
			active := !cancelled && !w.stopping && !w.closed
			if active {
				delete(w.timers, id)
			}
			w.mu.Unlock()
			if active {
				run()
			}
		})
	})
	w.mu.Lock()
	stop = s
	alreadyCancelled := cancelled
	w.mu.Unlock()
	if alreadyCancelled && s != nil {
		s()
	}
	return cancel
}

// Present implements nativeframe.Surface.
func (w *screens) Present(view nativeframe.PresentView, answer func(string, []string)) {
	w.presenting = &screensPresent{view: view, answer: answer, picked: slices.Clone(view.Picked)}
	w.signal()
}
