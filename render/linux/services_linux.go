package linux

import (
	"context"
	"errors"
	"os/exec"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type gtkClipboardReadOp struct {
	cancellable uintptr
	done        func(clipboardReadInput)
}

type gtkURILaunchOp struct {
	cancellable uintptr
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
	if display == 0 {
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
	b.w.nextServiceOp++
	id := b.w.nextServiceOp
	b.w.clipboardReads[id] = &gtkClipboardReadOp{cancellable: cancellable, done: done}
	gdkClipboardReadTextAsync(clipboard, cancellable, onClipboardRead, id)
	cancel := func() {
		if op, ok := b.w.clipboardReads[id]; ok {
			delete(b.w.clipboardReads, id)
			if op.cancellable != 0 {
				gCancellableCancel(op.cancellable)
				gObjectUnref(op.cancellable)
				op.cancellable = 0
			}
		}
	}
	return cancel, nil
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
	b.w.nextServiceOp++
	id := b.w.nextServiceOp
	b.w.uriLaunches[id] = &gtkURILaunchOp{cancellable: cancellable, done: done}
	gtkURILauncherLaunch(launcher, owner, cancellable, onURILaunched, id)
	// GTK's async task holds its own reference until the callback finishes.
	gObjectUnref(launcher)
	cancel := func() {
		if op, ok := b.w.uriLaunches[id]; ok {
			delete(b.w.uriLaunches, id)
			if op.cancellable != 0 {
				gCancellableCancel(op.cancellable)
				gObjectUnref(op.cancellable)
				op.cancellable = 0
			}
		}
	}
	return cancel, nil
}

func (b *gtkServiceBackend) runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult {
	return runXDGOpenCommand(ctx, exec.LookPath, defaultExecRunner, target, xdgOpenTimeout)
}

func (b *gtkServiceBackend) post(fn func()) {
	post(fn)
}

func handleClipboardReadCallback(clipboard, result, data uintptr) {
	var failure uintptr
	ptr := gdkClipboardReadTextFinish(clipboard, result, uintptr(unsafe.Pointer(&failure)))
	text, tooLong, hasText := takeBoundedString(ptr, sharing.MaxTextBytes)
	input := clipboardReadInput{text: text, tooLong: tooLong, hasText: hasText}
	if failure != 0 {
		ioDomain := gIOErrorQuark()
		switch {
		case gErrorMatches(failure, ioDomain, gIOErrorCancelled):
			input.cancelled = true
		case gErrorMatches(failure, ioDomain, gIOErrorNotSupported):
			input.err = errClipboardNoText
		default:
			input.err = errClipboardReadFailed
		}
		gErrorFree(failure)
	}
	w := current
	if w == nil || w.closing {
		return
	}
	op, ok := w.clipboardReads[data]
	if !ok {
		return
	}
	delete(w.clipboardReads, data)
	if op.cancellable != 0 {
		gObjectUnref(op.cancellable)
		op.cancellable = 0
	}
	op.done(input)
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
	w := current
	if w == nil || w.closing {
		return
	}
	op, found := w.uriLaunches[data]
	if !found {
		return
	}
	delete(w.uriLaunches, data)
	if op.cancellable != 0 {
		gObjectUnref(op.cancellable)
		op.cancellable = 0
	}
	op.done(input)
}
