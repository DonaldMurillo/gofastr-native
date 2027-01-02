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
	image       bool
	maxBytes    int
	data        []byte
	stopTimeout func()
	done        func(clipboardReadInput)
	doneImage   func(clipboardImageReadInput)
}

const clipboardReadTimeout = 5 * time.Second

type gtkURILaunchOp struct {
	cancellable uintptr
	stopTimeout func()
	done        func(uriLaunchInput)
}

type gtkFileShareOp struct {
	cancellable uintptr
	stopTimeout func()
	done        func(fileShareInput)
}

// DesktopServices exposes the GTK window's supported desktop services
// (clipboard/v1, open-url/v1, and sharing/v1) to nativeframe.Controller.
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

func (b *gtkServiceBackend) writeClipboardImage(owner uintptr, pngBytes []byte) bool {
	if owner == 0 || len(pngBytes) == 0 || gdkContentProviderNewForBytes == nil {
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
	data := gBytesNew(&pngBytes[0], uintptr(len(pngBytes)))
	runtime.KeepAlive(pngBytes)
	if data == 0 {
		return false
	}
	provider := gdkContentProviderNewForBytes("image/png", data)
	gBytesUnref(data)
	if provider == 0 {
		return false
	}
	ok := gdkClipboardSetContent(clipboard, provider)
	gObjectUnref(provider)
	return ok
}

func (b *gtkServiceBackend) startClipboardRead(owner uintptr, done func(clipboardReadInput)) (func(), error) {
	return b.startClipboardStream(owner, []string{"text/plain;charset=utf-8", "text/plain"}, &gtkClipboardReadOp{
		maxBytes: sharing.MaxTextBytes,
		done:     done,
	})
}

func (b *gtkServiceBackend) startClipboardImageRead(owner uintptr, done func(clipboardImageReadInput)) (func(), error) {
	return b.startClipboardStream(owner, []string{"image/png"}, &gtkClipboardReadOp{
		image:     true,
		maxBytes:  sharing.MaxBytes,
		doneImage: done,
	})
}

func (b *gtkServiceBackend) startClipboardStream(owner uintptr, mimes []string, op *gtkClipboardReadOp) (func(), error) {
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
		if op.image {
			return nil, errClipboardImageReadFailed
		}
		return nil, errClipboardReadFailed
	}
	id := nextID()
	op.cancellable = cancellable
	b.w.clipboardReads[id] = op
	op.stopTimeout = b.w.After(clipboardReadTimeout, func() {
		b.w.releaseClipboardRead(id, true)
		if op.image {
			op.doneImage(clipboardImageReadInput{err: errClipboardImageReadFailed})
			return
		}
		op.done(clipboardReadInput{err: errClipboardReadFailed})
	})
	mimeTypes, first := cStrings(mimes)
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

func (b *gtkServiceBackend) hasFileLauncher() bool {
	return gtkFileLauncherAvailable && gtkFileLauncherNew != nil &&
		gtkFileLauncherSetAlwaysAsk != nil && gtkFileLauncherLaunch != nil &&
		gtkFileLauncherLaunchFinish != nil && gFileNewForPath != nil
}

func (b *gtkServiceBackend) startFileShare(owner uintptr, path string, done func(fileShareInput)) (func(), error) {
	if !b.hasFileLauncher() {
		return nil, errors.New("linux: GtkFileLauncher is unavailable")
	}
	gFile := gFileNewForPath(path)
	if gFile == 0 {
		return nil, errors.New("linux: could not allocate GFile")
	}
	launcher := gtkFileLauncherNew(gFile)
	gObjectUnref(gFile)
	if launcher == 0 {
		return nil, errors.New("linux: could not allocate GtkFileLauncher")
	}
	gtkFileLauncherSetAlwaysAsk(launcher, true)
	cancellable := gCancellableNew()
	if cancellable == 0 {
		gObjectUnref(launcher)
		return nil, errors.New("linux: could not allocate GCancellable")
	}
	id := nextID()
	op := &gtkFileShareOp{cancellable: cancellable, done: done}
	b.w.fileShares[id] = op
	cancel := func() {
		if b.w.fileShares[id] == nil {
			return
		}
		delete(b.w.fileShares, id)
		op.stopTimeout()
		gCancellableCancel(op.cancellable)
		gObjectUnref(op.cancellable)
	}
	op.stopTimeout = b.w.After(shareLaunchTimeout, func() {
		cancel()
		done(fileShareInput{err: errors.New("linux: file share timed out")})
	})
	gtkFileLauncherLaunch(launcher, owner, cancellable, onFileShared, id)
	gObjectUnref(launcher)
	return cancel, nil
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

func clipboardImageReadError(failure uintptr) clipboardImageReadInput {
	if failure == 0 {
		return clipboardImageReadInput{err: errClipboardImageReadFailed}
	}
	defer gErrorFree(failure)
	switch domain := gIOErrorQuark(); {
	case gErrorMatches(failure, domain, gIOErrorCancelled):
		return clipboardImageReadInput{cancelled: true}
	case gErrorMatches(failure, domain, gIOErrorNotSupported):
		return clipboardImageReadInput{unsupported: true}
	default:
		return clipboardImageReadInput{err: errClipboardImageReadFailed}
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
		if op.image {
			op.doneImage(clipboardImageReadError(failure))
			return
		}
		op.done(clipboardReadError(failure))
		return
	}
	op.stream = stream
	op.data = make([]byte, 0, min(op.maxBytes, 8192))
	op.readBytes(id)
}

func (op *gtkClipboardReadOp) readBytes(id uintptr) {
	remaining := op.maxBytes + 1 - len(op.data)
	chunk := 8192
	if op.image {
		chunk = 32768
	}
	gInputStreamReadBytesAsync(op.stream, uintptr(min(remaining, chunk)), 0, op.cancellable, onClipboardBytes, id)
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
		if op.image {
			op.doneImage(clipboardImageReadError(failure))
			return
		}
		op.done(clipboardReadError(failure))
		return
	}
	var size uintptr
	data := gBytesGetData(bytes, &size)
	if size > uintptr(op.maxBytes-len(op.data)) {
		w.releaseClipboardRead(id, true)
		if op.image {
			op.doneImage(clipboardImageReadInput{tooLong: true})
			return
		}
		op.done(clipboardReadInput{tooLong: true})
		return
	}
	if size == 0 {
		w.releaseClipboardRead(id, false)
		if op.image {
			op.doneImage(clipboardImageReadInput{data: op.data})
			return
		}
		op.done(clipboardReadInput{text: string(op.data), hasText: true})
		return
	}
	op.data = append(op.data, unsafe.Slice((*byte)(data), size)...)
	op.readBytes(id)
}

func classifyLaunchFailure(failure uintptr, defaultMsg string) (cancelled, unsupported bool, err error) {
	if failure == 0 {
		return false, false, nil
	}
	defer gErrorFree(failure)
	ioDomain := gIOErrorQuark()
	switch {
	case gErrorMatches(failure, ioDomain, gIOErrorCancelled):
		return true, false, nil
	case gtkDialogErrorQuark != nil && (gErrorMatches(failure, gtkDialogErrorQuark(), gtkDialogErrorCancelled) ||
		gErrorMatches(failure, gtkDialogErrorQuark(), gtkDialogErrorDismissed)):
		return true, false, nil
	case gErrorMatches(failure, ioDomain, gIOErrorNotSupported):
		return false, true, nil
	default:
		return false, false, errors.New(defaultMsg)
	}
}

func completeLaunchOp[T any](
	selectMap func(*window) map[uintptr]*T,
	data uintptr,
	release func(*T),
) {
	w := findWindow(func(w *window) bool { return selectMap(w)[data] != nil })
	if w == nil || w.closing {
		return
	}
	ops := selectMap(w)
	op, found := ops[data]
	if !found {
		return
	}
	delete(ops, data)
	release(op)
}

func handleURILaunchedCallback(launcher, result, data uintptr) {
	var failure uintptr
	ok := gtkURILauncherLaunchFinish(launcher, result, uintptr(unsafe.Pointer(&failure)))
	cancelled, unsupported, err := classifyLaunchFailure(failure, "linux: URI launch failed")
	input := uriLaunchInput{ok: ok, cancelled: cancelled, unsupported: unsupported, err: err}
	completeLaunchOp(func(w *window) map[uintptr]*gtkURILaunchOp { return w.uriLaunches }, data, func(op *gtkURILaunchOp) {
		op.stopTimeout()
		gObjectUnref(op.cancellable)
		op.done(input)
	})
}

func handleFileSharedCallback(launcher, result, data uintptr) {
	var failure uintptr
	ok := gtkFileLauncherLaunchFinish(launcher, result, &failure)
	cancelled, unsupported, err := classifyLaunchFailure(failure, "linux: file share failed")
	input := fileShareInput{ok: ok, cancelled: cancelled, unsupported: unsupported, err: err}
	completeLaunchOp(func(w *window) map[uintptr]*gtkFileShareOp { return w.fileShares }, data, func(op *gtkFileShareOp) {
		op.stopTimeout()
		gObjectUnref(op.cancellable)
		op.done(input)
	})
}
