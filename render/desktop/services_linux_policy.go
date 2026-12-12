package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	linuxClipboardServiceTimeout = 2 * time.Second
	linuxOpenURLServiceTimeout   = 5 * time.Second

	msgLinuxClipboardReadCancelled  = "Clipboard read cancelled."
	msgLinuxClipboardReadFailed     = "Could not read text from the clipboard."
	msgLinuxClipboardWriteCancelled = "Clipboard write cancelled."
	msgLinuxClipboardWriteFailed    = "Could not write to the clipboard."
	msgLinuxClipboardWriteInvalid   = "The clipboard text is invalid."
	msgLinuxOpenURLCancelled        = "Link handoff cancelled."
	msgLinuxOpenURLFailed           = "Could not hand off the link."
	msgLinuxOpenURLInvalid          = "The web URL is invalid."
	msgLinuxOpenURLCompleted        = "Link handed to the system."
)

var (
	errLinuxClipboardTooLong = errors.New("Clipboard text exceeds 64 KiB.")
	errLinuxClipboardInvalid = errors.New("The clipboard contains invalid text.")
)

type linuxCommand struct {
	path string
	args []string
}

type linuxServiceTools struct {
	clipboardRead  linuxCommand
	clipboardWrite linuxCommand
	openURL        linuxCommand
}

type linuxCommandRequest struct {
	path      string
	args      []string
	env       []string
	stdin     string
	maxStdout int
}

type linuxCommandResult struct {
	stdout    []byte
	truncated bool
}

type linuxCommandRunner func(ctx context.Context, req linuxCommandRequest) (linuxCommandResult, error)

type linuxServiceHost struct {
	getenv           func(string) string
	lookPath         func(string) (string, error)
	foreground       func() bool
	run              linuxCommandRunner
	clipboardTimeout time.Duration
	openURLTimeout   time.Duration
}

// discoverLinuxServiceTools resolves Linux clipboard and URL handoff tools
// without prompting or spawning external programs. Each operation is populated
// only when its own backing tool and required display session are present.
func discoverLinuxServiceTools(getenv func(string) string, lookPath func(string) (string, error)) linuxServiceTools {
	if getenv == nil || lookPath == nil {
		return linuxServiceTools{}
	}
	wayland := getenv("WAYLAND_DISPLAY") != ""
	x11 := getenv("DISPLAY") != ""
	var tools linuxServiceTools

	if wayland {
		if path, err := lookPath("wl-paste"); err == nil && path != "" {
			tools.clipboardRead = linuxCommand{
				path: path,
				args: []string{"--no-newline", "--type", "text/plain;charset=utf-8"},
			}
		}
		if path, err := lookPath("wl-copy"); err == nil && path != "" {
			tools.clipboardWrite = linuxCommand{
				path: path,
				args: []string{"--type", "text/plain;charset=utf-8"},
			}
		}
	}
	if x11 {
		if tools.clipboardRead.path == "" {
			if path, err := lookPath("xclip"); err == nil && path != "" {
				tools.clipboardRead = linuxCommand{
					path: path,
					args: []string{"-selection", "clipboard", "-out"},
				}
			} else if path, err := lookPath("xsel"); err == nil && path != "" {
				tools.clipboardRead = linuxCommand{
					path: path,
					args: []string{"--clipboard", "--output"},
				}
			}
		}
		if tools.clipboardWrite.path == "" {
			if path, err := lookPath("xclip"); err == nil && path != "" {
				tools.clipboardWrite = linuxCommand{
					path: path,
					args: []string{"-selection", "clipboard", "-in"},
				}
			} else if path, err := lookPath("xsel"); err == nil && path != "" {
				tools.clipboardWrite = linuxCommand{
					path: path,
					args: []string{"--clipboard", "--input"},
				}
			}
		}
	}
	if wayland || x11 {
		if path, err := lookPath("gio"); err == nil && path != "" {
			tools.openURL = linuxCommand{path: path}
		}
	}
	return tools
}

// linuxServiceEnv builds a minimal allowlisted environment for Linux clipboard
// and URL handoff tools, excluding locale overrides (LANG, LC_ALL, LC_CTYPE)
// and arbitrary ambient variables.
func linuxServiceEnv(getenv func(string) string) []string {
	keys := []string{
		"PATH",
		"HOME",
		"DISPLAY",
		"XAUTHORITY",
		"WAYLAND_DISPLAY",
		"XDG_RUNTIME_DIR",
		"XDG_CONFIG_HOME",
		"XDG_CONFIG_DIRS",
		"XDG_DATA_HOME",
		"XDG_DATA_DIRS",
		"XDG_CURRENT_DESKTOP",
		"DBUS_SESSION_BUS_ADDRESS",
	}
	env := make([]string, 0, len(keys))
	if getenv == nil {
		return env
	}
	for _, key := range keys {
		if value := getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func decodeLinuxClipboardRead(res linuxCommandResult) (string, error) {
	if res.truncated || len(res.stdout) > sharing.MaxTextBytes {
		return "", errLinuxClipboardTooLong
	}
	if bytes.IndexByte(res.stdout, 0) >= 0 || !utf8.Valid(res.stdout) {
		return "", errLinuxClipboardInvalid
	}
	text := string(res.stdout)
	if err := (sharing.ClipboardResult{Text: text}).Validate(); err != nil {
		return "", errLinuxClipboardInvalid
	}
	return text, nil
}

func mergeLinuxServiceContext(serviceCtx, reqCtx context.Context) (context.Context, context.CancelFunc) {
	if serviceCtx == nil {
		serviceCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(serviceCtx)
	if reqCtx == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(reqCtx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func linuxServiceCancelled(serviceCtx, reqCtx context.Context) bool {
	return (serviceCtx != nil && serviceCtx.Err() != nil) || (reqCtx != nil && reqCtx.Err() != nil)
}

func newLinuxDesktopServices(serviceCtx context.Context, post func(func()), workers *sync.WaitGroup, host linuxServiceHost) nativeframe.DesktopServices {
	if post == nil || host.run == nil {
		return nativeframe.DesktopServices{}
	}
	if serviceCtx == nil {
		serviceCtx = context.Background()
	}
	tools := discoverLinuxServiceTools(host.getenv, host.lookPath)
	clipboardTimeout := host.clipboardTimeout
	if clipboardTimeout <= 0 {
		clipboardTimeout = linuxClipboardServiceTimeout
	}
	openURLTimeout := host.openURLTimeout
	if openURLTimeout <= 0 {
		openURLTimeout = linuxOpenURLServiceTimeout
	}
	isForeground := func() bool {
		return host.foreground != nil && host.foreground()
	}
	spawn := func(work func()) {
		if workers != nil {
			workers.Add(1)
		}
		go func() {
			if workers != nil {
				defer workers.Done()
			}
			work()
		}()
	}

	var services nativeframe.DesktopServices
	if tools.clipboardRead.path != "" {
		readCmd := tools.clipboardRead
		services.ReadClipboardAsync = func(reqCtx context.Context, answer func(nativeui.ServiceResult)) {
			if answer == nil {
				return
			}
			if linuxServiceCancelled(serviceCtx, reqCtx) || !isForeground() {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardReadCancelled})
				return
			}
			runCtx, stopRun := mergeLinuxServiceContext(serviceCtx, reqCtx)
			env := linuxServiceEnv(host.getenv)
			spawn(func() {
				defer stopRun()
				cmdCtx, cancelTimeout := context.WithTimeout(runCtx, clipboardTimeout)
				res, err := host.run(cmdCtx, linuxCommandRequest{
					path:      readCmd.path,
					args:      slices.Clone(readCmd.args),
					env:       env,
					maxStdout: sharing.MaxTextBytes,
				})
				cancelTimeout()

				var outcome nativeui.ServiceResult
				switch {
				case runCtx.Err() != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardReadCancelled}
				case err != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: msgLinuxClipboardReadFailed}
				default:
					text, decodeErr := decodeLinuxClipboardRead(res)
					if decodeErr != nil {
						outcome = nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: decodeErr.Error()}
					} else {
						msg := "Read text from the clipboard."
						if text == "" {
							msg = "The clipboard text is empty."
						}
						outcome = nativeui.ServiceResult{
							Status:    nativeui.EffectCompleted,
							Message:   msg,
							Clipboard: &sharing.ClipboardResult{Text: text},
						}
					}
				}
				post(func() {
					if linuxServiceCancelled(serviceCtx, reqCtx) || !isForeground() {
						answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardReadCancelled})
						return
					}
					answer(outcome)
				})
			})
		}
	}

	if tools.clipboardWrite.path != "" {
		writeCmd := tools.clipboardWrite
		services.WriteClipboardAsync = func(reqCtx context.Context, text string, answer func(nativeui.ServiceResult)) {
			if answer == nil {
				return
			}
			if linuxServiceCancelled(serviceCtx, reqCtx) {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardWriteCancelled})
				return
			}
			if err := (sharing.ClipboardResult{Text: text}).Validate(); err != nil {
				answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: msgLinuxClipboardWriteInvalid})
				return
			}
			if !isForeground() {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardWriteCancelled})
				return
			}
			runCtx, stopRun := mergeLinuxServiceContext(serviceCtx, reqCtx)
			env := linuxServiceEnv(host.getenv)
			spawn(func() {
				defer stopRun()
				cmdCtx, cancelTimeout := context.WithTimeout(runCtx, clipboardTimeout)
				_, err := host.run(cmdCtx, linuxCommandRequest{
					path:  writeCmd.path,
					args:  slices.Clone(writeCmd.args),
					env:   env,
					stdin: text,
				})
				cancelTimeout()

				var outcome nativeui.ServiceResult
				switch {
				case runCtx.Err() != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardWriteCancelled}
				case err != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: msgLinuxClipboardWriteFailed}
				default:
					msg := "Copied to the clipboard."
					if text == "" {
						msg = "Clipboard cleared."
					}
					outcome = nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: msg}
				}
				post(func() {
					if linuxServiceCancelled(serviceCtx, reqCtx) {
						answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxClipboardWriteCancelled})
						return
					}
					answer(outcome)
				})
			})
		}
	}

	if tools.openURL.path != "" {
		openCmd := tools.openURL
		services.OpenURLAsync = func(reqCtx context.Context, rawURL string, answer func(nativeui.ServiceResult)) {
			if answer == nil {
				return
			}
			if linuxServiceCancelled(serviceCtx, reqCtx) {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxOpenURLCancelled})
				return
			}
			if err := (links.Open{URL: rawURL}).Validate(); err != nil {
				answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: msgLinuxOpenURLInvalid})
				return
			}
			if !isForeground() {
				answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxOpenURLCancelled})
				return
			}
			runCtx, stopRun := mergeLinuxServiceContext(serviceCtx, reqCtx)
			env := linuxServiceEnv(host.getenv)
			spawn(func() {
				defer stopRun()
				cmdCtx, cancelTimeout := context.WithTimeout(runCtx, openURLTimeout)
				_, err := host.run(cmdCtx, linuxCommandRequest{
					path: openCmd.path,
					args: []string{"open", rawURL},
					env:  env,
				})
				cancelTimeout()

				var outcome nativeui.ServiceResult
				switch {
				case runCtx.Err() != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxOpenURLCancelled}
				case err != nil:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: msgLinuxOpenURLFailed}
				default:
					outcome = nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: msgLinuxOpenURLCompleted}
				}
				post(func() {
					if linuxServiceCancelled(serviceCtx, reqCtx) {
						answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: msgLinuxOpenURLCancelled})
						return
					}
					answer(outcome)
				})
			})
		}
	}
	return services
}

// execLinuxCommand runs a resolved Linux desktop helper with a sanitized
// environment, bounded stdout capture (when maxStdout > 0), and closed-stdin
// /dev/null stdio when stdout is unused so forked selection or browser helpers
// cannot block cmd.Wait.
func execLinuxCommand(ctx context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, req.path, req.args...)
	cmd.WaitDelay = 250 * time.Millisecond
	if req.env != nil {
		cmd.Env = req.env
	} else {
		cmd.Env = []string{}
	}
	cmd.Stdin = strings.NewReader(req.stdin)
	if req.maxStdout <= 0 {
		return linuxCommandResult{}, cmd.Run()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return linuxCommandResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return linuxCommandResult{}, err
	}
	// A descendant can hold stdout open after the direct helper exits.
	stopRead := context.AfterFunc(cmdCtx, func() { _ = stdout.Close() })
	defer stopRead()
	data, readErr := io.ReadAll(io.LimitReader(stdout, int64(req.maxStdout)+1))
	truncated := len(data) > req.maxStdout
	if truncated {
		data = data[:req.maxStdout]
		cancel()
		_ = stdout.Close()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return linuxCommandResult{}, ctx.Err()
	}
	if truncated {
		return linuxCommandResult{stdout: data, truncated: true}, nil
	}
	if readErr != nil {
		return linuxCommandResult{}, readErr
	}
	if waitErr != nil {
		return linuxCommandResult{}, waitErr
	}
	return linuxCommandResult{stdout: data}, nil
}
