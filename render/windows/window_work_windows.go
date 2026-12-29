package windows

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"
)

// Changed draws the controller's current frame.
func (w *window) Changed() {
	if w.controller == nil || w.closing {
		return
	}
	w.update()
}

// dialogOwner is the window a dialog belongs to: the sheet while one is
// open, so it stays modal over the sheet.
func (w *window) dialogOwner() uintptr {
	if w.sheet != nil {
		return w.sheet.hwnd
	}
	return w.hwnd
}

// Alert shows a message the person must acknowledge.
func (w *window) Alert(message string) {
	if w.closing {
		return
	}
	title, text := wide(w.app.Name), wide(message)
	messageBox.Call(w.dialogOwner(), uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x30) // MB_OK | MB_ICONWARNING
	runtime.KeepAlive(title)
	runtime.KeepAlive(text)
}

// After runs run on the window's thread once delay has passed, unless
// the returned function cancels it first.
func (w *window) After(delay time.Duration, run func()) func() {
	if app := w.appWindows; w.closing && app != nil && app.main != w {
		// Keep-awake cleanup may outlive the secondary HWND. The primary
		// window can still dispatch it on the same thread.
		return app.main.After(delay, run)
	}
	var cancelled atomic.Bool
	timer := time.AfterFunc(delay, func() {
		w.post(func() {
			if !cancelled.Load() {
				run()
			}
		})
	})
	return func() {
		cancelled.Store(true)
		timer.Stop()
	}
}

// post queues apply to run on the window's thread.
func (w *window) post(apply func()) {
	w.postWork(windowWork{apply: apply})
}

// postCancelable queues apply to run on the window's thread, or invokes
// onCancel if the window is already closed, closing when drained, or destroyed
// before apply executes.
func (w *window) postCancelable(apply, onCancel func()) {
	w.postWork(windowWork{apply: apply, cancel: onCancel})
}

func (w *window) postWork(item windowWork) {
	w.work.Lock()
	if w.work.closed {
		w.work.Unlock()
		if item.cancel != nil {
			item.cancel()
		}
		return
	}
	w.work.queue = append(w.work.queue, item)
	postMessage.Call(w.hwnd, wmWork, 0, 0)
	w.work.Unlock()
}

// runner runs backend work on a goroutine and its result on the window's
// thread, through the message queue.
func (w *window) runner(work func() func()) {
	go func() { w.post(work()) }()
}

func (w *window) drain() {
	for {
		w.work.Lock()
		if len(w.work.queue) == 0 {
			w.work.Unlock()
			return
		}
		item := w.work.queue[0]
		w.work.queue = w.work.queue[1:]
		w.work.Unlock()
		if !w.closing {
			if item.apply != nil {
				item.apply()
			}
		} else if item.cancel != nil {
			item.cancel()
		}
	}
}
