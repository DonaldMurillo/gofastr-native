package linux

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type gtkClipboardReadOp struct {
	cancellable uintptr
	stream      uintptr
	text        []byte
	stopTimeout func()
	done        func(clipboardReadInput)
}

const clipboardReadTimeout = 5 * time.Second

type gtkURILaunchOp struct {
	cancellable uintptr
	stopTimeout func()
	done        func(uriLaunchInput)
}

// DesktopServices exposes the GTK window's supported desktop services
// (clipboard/v1 read/write and open-url/v1 open) to nativeframe.Controller.
func (w *window) DesktopServices() nativeframe.DesktopServices {
	if w.services == nil {
		return nativeframe.DesktopServices{}
	}
	return w.services.desktopServices()
}

type gtkServiceBackend struct {
	w *window
}

func (b *gtkServiceBackend) owner() uintptr {
	if b.w == nil || b.w.closing || b.w.win == 0 {
		return 0
	}
	return b.w.top()
}

func (b *gtkServiceBackend) hasBoundedClipboardRead() bool {
	owner := b.owner()
	if owner == 0 {
		return false
	}
	return isBoundedClipboardDisplay(gtkWidgetGetDisplay(owner))
}

func isBoundedClipboardDisplay(display uintptr) bool {
	// GDK's X11 selection stream can buffer data before the bounded GIO read.
	return display != 0 && gTypeNameFromInstance(display) == "GdkWaylandDisplay"
}

func (b *gtkServiceBackend) writeClipboard(owner uintptr, text string) bool {
	if owner == 0 {
		return false
	}
	display := gtkWidgetGetDisplay(owner)
	if display == 0 {
		return false
	}
	clipboard := gdkDisplayGetClipboard(display)
	if clipboard == 0 {
		return false
	}
	if text == "" {
		return gdkClipboardSetContent(clipboard, 0)
	}
	gdkClipboardSetText(clipboard, text)
	return true
}

func (b *gtkServiceBackend) startClipboardRead(owner uintptr, done func(clipboardReadInput)) (func(), error) {
	if owner == 0 {
		return nil, errClipboardOwnerUnavailable
	}
	display := gtkWidgetGetDisplay(owner)
	if !isBoundedClipboardDisplay(display) {
		return nil, errClipboardOwnerUnavailable
	}
	clipboard := gdkDisplayGetClipboard(display)
	if clipboard == 0 {
		return nil, errClipboardOwnerUnavailable
	}
	cancellable := gCancellableNew()
	if cancellable == 0 {
		return nil, errClipboardReadFailed
	}
	id := nextID()
	op := &gtkClipboardReadOp{cancellable: cancellable, done: done}
	b.w.clipboardReads[id] = op
	op.stopTimeout = b.w.After(clipboardReadTimeout, func() {
		b.w.releaseClipboardRead(id, true)
		done(clipboardReadInput{err: errClipboardReadFailed})
	})
	mimeTypes, first := cStrings([]string{"text/plain;charset=utf-8", "text/plain"})
	gdkClipboardReadAsync(clipboard, first, 0, cancellable, onClipboardRead, id)
	runtime.KeepAlive(mimeTypes)
	return func() { b.w.releaseClipboardRead(id, true) }, nil
}

func (w *window) releaseClipboardRead(id uintptr, cancel bool) {
	op := w.clipboardReads[id]
	if op == nil {
		return
	}
	delete(w.clipboardReads, id)
	op.stopTimeout()
	if cancel {
		gCancellableCancel(op.cancellable)
	}
	if op.stream != 0 {
		gObjectUnref(op.stream)
	}
	gObjectUnref(op.cancellable)
}

func (b *gtkServiceBackend) hasURILauncher() bool {
	return gtkURILauncherNew != nil && gtkURILauncherLaunch != nil && gtkURILauncherLaunchFinish != nil
}

func (b *gtkServiceBackend) startURILaunch(owner uintptr, uri string, done func(uriLaunchInput)) (func(), error) {
	if !b.hasURILauncher() {
		return nil, errors.New("linux: GtkUriLauncher is unavailable")
	}
	launcher := gtkURILauncherNew(uri)
	if launcher == 0 {
		return nil, errors.New("linux: could not allocate GtkUriLauncher")
	}
	cancellable := gCancellableNew()
	if cancellable == 0 {
		gObjectUnref(launcher)
		return nil, errors.New("linux: could not allocate GCancellable")
	}
	id := nextID()
	op := &gtkURILaunchOp{cancellable: cancellable, done: done}
	b.w.uriLaunches[id] = op
	cancel := func() {
		if b.w.uriLaunches[id] == nil {
			return
		}
		delete(b.w.uriLaunches, id)
		op.stopTimeout()
		gCancellableCancel(op.cancellable)
		gObjectUnref(op.cancellable)
	}
	op.stopTimeout = b.w.After(xdgOpenTimeout, func() {
		cancel()
		done(uriLaunchInput{err: errors.New("linux: URI launch timed out")})
	})
	gtkURILauncherLaunch(launcher, owner, cancellable, onURILaunched, id)
	// GTK's async task holds its own reference until the callback finishes.
	gObjectUnref(launcher)
	return cancel, nil
}

func (b *gtkServiceBackend) runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult {
	return runXDGOpenCommand(ctx, exec.LookPath, defaultExecRunner, target, xdgOpenTimeout)
}

func (b *gtkServiceBackend) post(fn func()) {
	post(fn)
}

func clipboardReadError(failure uintptr) clipboardReadInput {
	if failure == 0 {
		return clipboardReadInput{err: errClipboardReadFailed}
	}
	defer gErrorFree(failure)
	switch domain := gIOErrorQuark(); {
	case gErrorMatches(failure, domain, gIOErrorCancelled):
		return clipboardReadInput{cancelled: true}
	case gErrorMatches(failure, domain, gIOErrorNotSupported):
		return clipboardReadInput{err: errClipboardNoText}
	default:
		return clipboardReadInput{err: errClipboardReadFailed}
	}
}

func handleClipboardReadCallback(clipboard, result, id uintptr) {
	var failure uintptr
	stream := gdkClipboardReadFinish(clipboard, result, nil, &failure)
	w := findWindow(func(w *window) bool { return w.clipboardReads[id] != nil })
	if w == nil || w.closing {
		if stream != 0 {
			gObjectUnref(stream)
		}
		if failure != 0 {
			gErrorFree(failure)
		}
		return
	}
	op := w.clipboardReads[id]
	if stream == 0 {
		w.releaseClipboardRead(id, false)
		op.done(clipboardReadError(failure))
		return
	}
	op.stream = stream
	op.text = make([]byte, 0, sharing.MaxTextBytes)
	op.readBytes(id)
}

func (op *gtkClipboardReadOp) readBytes(id uintptr) {
	remaining := sharing.MaxTextBytes + 1 - len(op.text)
	gInputStreamReadBytesAsync(op.stream, uintptr(min(remaining, 8192)), 0, op.cancellable, onClipboardBytes, id)
}

func handleClipboardBytesCallback(stream, result, id uintptr) {
	var failure uintptr
	bytes := gInputStreamReadBytesFinish(stream, result, &failure)
	if bytes != 0 {
		defer gBytesUnref(bytes)
	}
	w := findWindow(func(w *window) bool { return w.clipboardReads[id] != nil })
	if w == nil || w.closing {
		if failure != 0 {
			gErrorFree(failure)
		}
		return
	}
	op := w.clipboardReads[id]
	if bytes == 0 {
		w.releaseClipboardRead(id, false)
		op.done(clipboardReadError(failure))
		return
	}
	var size uintptr
	data := gBytesGetData(bytes, &size)
	if size > uintptr(sharing.MaxTextBytes-len(op.text)) {
		w.releaseClipboardRead(id, true)
		op.done(clipboardReadInput{tooLong: true})
		return
	}
	if size == 0 {
		w.releaseClipboardRead(id, false)
		op.done(clipboardReadInput{text: string(op.text), hasText: true})
		return
	}
	op.text = append(op.text, unsafe.Slice((*byte)(data), size)...)
	op.readBytes(id)
}

func handleURILaunchedCallback(launcher, result, data uintptr) {
	var failure uintptr
	ok := gtkURILauncherLaunchFinish(launcher, result, uintptr(unsafe.Pointer(&failure)))
	input := uriLaunchInput{ok: ok}
	if failure != 0 {
		ioDomain := gIOErrorQuark()
		switch {
		case gErrorMatches(failure, ioDomain, gIOErrorCancelled):
			input.cancelled = true
		case gtkDialogErrorQuark != nil && (gErrorMatches(failure, gtkDialogErrorQuark(), gtkDialogErrorCancelled) ||
			gErrorMatches(failure, gtkDialogErrorQuark(), gtkDialogErrorDismissed)):
			input.cancelled = true
		case gErrorMatches(failure, ioDomain, gIOErrorNotSupported):
			input.unsupported = true
		default:
			input.err = errors.New("linux: URI launch failed")
		}
		gErrorFree(failure)
	}
	w := findWindow(func(w *window) bool { return w.uriLaunches[data] != nil })
	if w == nil || w.closing {
		return
	}
	op, found := w.uriLaunches[data]
	if !found {
		return
	}
	delete(w.uriLaunches, data)
	op.stopTimeout()
	gObjectUnref(op.cancellable)
	op.done(input)
}
