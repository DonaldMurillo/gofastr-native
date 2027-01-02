package desktop

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	macOpenPath         = "/usr/bin/open"
	macClipboardTimeout = 2 * time.Second
	macOpenURLTimeout   = 5 * time.Second
	msgServiceOwnerLost = "The window that requested the service closed or became unavailable."
)

var errMacClipboardTooLarge = errors.New("clipboard text exceeds 64 KiB")

// macServiceHost wires clipboard/v1 (read, write) and open-url/v1 (open) for
// the macOS GPU renderer. Keeping the policy in a portable file lets Linux and
// Windows test runs exercise every validation, foreground, timeout, redaction
// and cancellation path.
type macServiceHost struct {
	windowCtx        context.Context
	post             func(func())
	postWork         func(screensWork) bool
	workers          *sync.WaitGroup
	isForeground     func() bool
	readText         func(context.Context) ([]byte, error)
	writeText        func(context.Context, string) error
	runOpen          func(context.Context, ...string) error
	presentShare     macSharePresentFunc
	shareState       *macShareController
	shareStagingRoot string
	clipboardTimeout time.Duration
	openURLTimeout   time.Duration
	shareTimeout     time.Duration
}

func (h macServiceHost) services() nativeframe.DesktopServices {
	if h.shareState == nil {
		h.shareState = newMacShareController()
	}
	return nativeframe.DesktopServices{
		ReadClipboardAsync:  h.readClipboard,
		WriteClipboardAsync: h.writeClipboard,
		OpenURLAsync:        h.openURL,
		CancelPending:       h.cancelActiveShare,
		ShareText:           h.shareText,
		ShareFiles:          h.shareFiles,
	}
}

func (h macServiceHost) readClipboard(opCtx context.Context, answer func(nativeui.ServiceResult)) {
	if serviceCancelled(h.windowCtx, opCtx) {
		answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
		return
	}
	if !h.foreground() {
		answer(nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Activate the app window to read the clipboard."})
		return
	}
	h.launch(func() {
		clipboardCtx, cancel := deriveServiceContext(h.windowCtx, opCtx, h.clipboardLimit())
		defer cancel()
		data, err := h.readText(clipboardCtx)
		if err == nil {
			err = clipboardCtx.Err()
		}
		outcome := interpretMacClipboardRead(h.windowCtx, opCtx, data, err)
		h.deliver(func() {
			if serviceCancelled(h.windowCtx, opCtx) {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
				return
			}
			if outcome.Status == nativeui.EffectCompleted && !h.foreground() {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "The window lost focus before reading the clipboard."})
				return
			}
			answer(outcome)
		})
	})
}

func (h macServiceHost) writeClipboard(opCtx context.Context, text string, answer func(nativeui.ServiceResult)) {
	if message := validateMacClipboardText(text); message != "" {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: message})
		return
	}
	if serviceCancelled(h.windowCtx, opCtx) {
		answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
		return
	}
	if !h.foreground() {
		answer(nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Activate the app window to write to the clipboard."})
		return
	}
	h.launch(func() {
		clipboardCtx, cancel := deriveServiceContext(h.windowCtx, opCtx, h.clipboardLimit())
		defer cancel()
		err := h.writeText(clipboardCtx, text)
		if err == nil {
			err = clipboardCtx.Err()
		}
		outcome := interpretMacClipboardWrite(h.windowCtx, opCtx, text == "", err)
		h.deliver(func() {
			if serviceCancelled(h.windowCtx, opCtx) {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
				return
			}
			answer(outcome)
		})
	})
}

func (h macServiceHost) openURL(opCtx context.Context, rawURL string, answer func(nativeui.ServiceResult)) {
	if (links.Open{URL: rawURL}).Validate() != nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The web URL is invalid."})
		return
	}
	if serviceCancelled(h.windowCtx, opCtx) {
		answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
		return
	}
	if !h.foreground() {
		answer(nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Activate the app window to open links."})
		return
	}
	h.launch(func() {
		cmdCtx, cancel := deriveServiceContext(h.windowCtx, opCtx, h.openURLLimit())
		defer cancel()
		err := h.runOpen(cmdCtx, "--", rawURL)
		outcome := interpretMacOpenURL(h.windowCtx, opCtx, err)
		h.deliver(func() {
			if serviceCancelled(h.windowCtx, opCtx) {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost})
				return
			}
			answer(outcome)
		})
	})
}

func validateMacClipboardText(text string) string {
	if len(text) > sharing.MaxTextBytes {
		return "Clipboard text exceeds 64 KiB."
	}
	if !uitext.NoNUL(text, sharing.MaxTextBytes) {
		return "Clipboard text is invalid."
	}
	return ""
}

func interpretMacClipboardRead(windowCtx, opCtx context.Context, data []byte, err error) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if errors.Is(err, errMacClipboardTooLarge) || len(data) > sharing.MaxTextBytes {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard text exceeds 64 KiB."}
	}
	if err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not read text from the clipboard."}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard contains invalid text."}
	}
	text := string(data)
	message := "Read text from the clipboard."
	if text == "" {
		message = "The clipboard text is empty."
	}
	return nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Message:   message,
		Clipboard: &sharing.ClipboardResult{Text: text},
	}
}

func interpretMacClipboardWrite(windowCtx, opCtx context.Context, clear bool, err error) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not write to the clipboard."}
	}
	message := "Copied to the clipboard."
	if clear {
		message = "Clipboard cleared."
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message}
}

func interpretMacOpenURL(windowCtx, opCtx context.Context, err error) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
}

func (h macServiceHost) foreground() bool {
	return h.isForeground != nil && h.isForeground()
}

func (h macServiceHost) clipboardLimit() time.Duration {
	if h.clipboardTimeout > 0 {
		return h.clipboardTimeout
	}
	return macClipboardTimeout
}

func (h macServiceHost) openURLLimit() time.Duration {
	if h.openURLTimeout > 0 {
		return h.openURLTimeout
	}
	return macOpenURLTimeout
}

func (h macServiceHost) launch(work func()) {
	if h.workers != nil {
		h.workers.Add(1)
		go func() {
			defer h.workers.Done()
			work()
		}()
		return
	}
	go work()
}

func (h macServiceHost) deliver(done func()) {
	if h.post != nil {
		h.post(done)
		return
	}
	done()
}

func (h macServiceHost) deliverWithCancel(done, cancel func()) {
	if h.postWork != nil {
		if !h.postWork(screensWork{done: done, cancel: cancel}) && cancel != nil {
			cancel()
		}
		return
	}
	if h.post != nil {
		h.post(done)
		return
	}
	done()
}

func serviceCancelled(windowCtx, opCtx context.Context) bool {
	return (windowCtx != nil && windowCtx.Err() != nil) || (opCtx != nil && opCtx.Err() != nil)
}

func deriveServiceContext(windowCtx, opCtx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	base := windowCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, timeout)
	var stop func() bool
	if opCtx != nil {
		stop = context.AfterFunc(opCtx, cancel)
		if opCtx.Err() != nil {
			cancel()
		}
	}
	return ctx, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}

func execMacOpen(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, macOpenPath, args...)
	cmd.WaitDelay = 250 * time.Millisecond
	return cmd.Run()
}
