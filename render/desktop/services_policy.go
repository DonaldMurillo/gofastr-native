package desktop

import (
	"bytes"
	"context"
	"io"
	"os/exec"
	"strings"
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
	macPBCopyPath       = "/usr/bin/pbcopy"
	macPBPastePath      = "/usr/bin/pbpaste"
	macOpenPath         = "/usr/bin/open"
	macClipboardTimeout = 2 * time.Second
	macOpenURLTimeout   = 5 * time.Second
	macClipboardLocale  = "LANG=en_US.UTF-8"
	msgServiceOwnerLost = "The window that requested the service closed or became unavailable."
)

// macCommand describes one bounded external command run by the macOS GPU
// desktop service adapter.
type macCommand struct {
	Path      string
	Args      []string
	Env       []string
	Stdin     string
	MaxOutput int
}

type macCommandResult struct {
	Stdout    []byte
	Truncated bool
	Err       error
}

// macServiceHost wires clipboard/v1 (read, write) and open-url/v1 (open) for
// the macOS GPU renderer. Keeping the policy in a portable file lets Linux and
// Windows test runs exercise every validation, foreground, timeout, redaction
// and cancellation path.
type macServiceHost struct {
	windowCtx        context.Context
	post             func(func())
	workers          *sync.WaitGroup
	isForeground     func() bool
	run              func(context.Context, macCommand) macCommandResult
	env              func() []string
	clipboardTimeout time.Duration
	openURLTimeout   time.Duration
}

func (h macServiceHost) services() nativeframe.DesktopServices {
	return nativeframe.DesktopServices{
		ReadClipboardAsync:  h.readClipboard,
		WriteClipboardAsync: h.writeClipboard,
		OpenURLAsync:        h.openURL,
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
	env := h.clipboardEnv()
	h.launch(func() {
		cmdCtx, cancel := deriveServiceContext(h.windowCtx, opCtx, h.clipboardLimit())
		defer cancel()
		res := h.runner()(cmdCtx, macCommand{
			Path:      macPBPastePath,
			Env:       env,
			MaxOutput: sharing.MaxTextBytes,
		})
		outcome := interpretMacClipboardRead(h.windowCtx, opCtx, res)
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
	env := h.clipboardEnv()
	h.launch(func() {
		cmdCtx, cancel := deriveServiceContext(h.windowCtx, opCtx, h.clipboardLimit())
		defer cancel()
		res := h.runner()(cmdCtx, macCommand{
			Path:  macPBCopyPath,
			Env:   env,
			Stdin: text,
		})
		outcome := interpretMacClipboardWrite(h.windowCtx, opCtx, text == "", res)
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
		res := h.runner()(cmdCtx, macCommand{
			Path: macOpenPath,
			Args: []string{"--", rawURL},
		})
		outcome := interpretMacOpenURL(h.windowCtx, opCtx, res)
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

func interpretMacClipboardRead(windowCtx, opCtx context.Context, res macCommandResult) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if res.Truncated || len(res.Stdout) > sharing.MaxTextBytes {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard text exceeds 64 KiB."}
	}
	if res.Err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not read text from the clipboard."}
	}
	if bytes.IndexByte(res.Stdout, 0) >= 0 || !utf8.Valid(res.Stdout) {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard contains invalid text."}
	}
	text := string(res.Stdout)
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

func interpretMacClipboardWrite(windowCtx, opCtx context.Context, clear bool, res macCommandResult) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if res.Err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not write to the clipboard."}
	}
	message := "Copied to the clipboard."
	if clear {
		message = "Clipboard cleared."
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message}
}

func interpretMacOpenURL(windowCtx, opCtx context.Context, res macCommandResult) nativeui.ServiceResult {
	if serviceCancelled(windowCtx, opCtx) {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgServiceOwnerLost}
	}
	if res.Err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
}

func (h macServiceHost) foreground() bool {
	return h.isForeground != nil && h.isForeground()
}

func (h macServiceHost) runner() func(context.Context, macCommand) macCommandResult {
	if h.run != nil {
		return h.run
	}
	return execMacCommand
}

func (h macServiceHost) clipboardEnv() []string {
	var base []string
	if h.env != nil {
		base = h.env()
	}
	return macClipboardEnv(base)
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

// macClipboardEnv forces UTF-8 locale variables for pbcopy and pbpaste,
// stripping inherited locale overrides that would switch them away from UTF-8.
func macClipboardEnv(environ []string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_ALL=") || strings.HasPrefix(entry, "LC_CTYPE=") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, macClipboardLocale)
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
	}
	return ctx, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}

func execMacCommand(ctx context.Context, spec macCommand) macCommandResult {
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	cmd.WaitDelay = 250 * time.Millisecond
	cmd.Stdin = strings.NewReader(spec.Stdin)
	cmd.Stderr = io.Discard
	if len(spec.Env) != 0 {
		cmd.Env = spec.Env
	}
	if spec.MaxOutput <= 0 {
		cmd.Stdout = io.Discard
		return macCommandResult{Err: cmd.Run()}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return macCommandResult{Err: err}
	}
	if err := cmd.Start(); err != nil {
		return macCommandResult{Err: err}
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(spec.MaxOutput)+1))
	if len(data) > spec.MaxOutput {
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return macCommandResult{Truncated: true}
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return macCommandResult{Err: readErr}
	}
	if waitErr != nil {
		return macCommandResult{Err: waitErr}
	}
	return macCommandResult{Stdout: data}
}
