// Package tui renders Go-authored nativeui screens in a terminal using the
// tui module's retained view tree and widgets.
//
// Every screen, edit, checkpoint, draft, action, sheet, presentation and
// device service runs through the versioned nativeui JSON command contract
// (docs/mobile-runtime.md) via render/nativeframe.
package tui

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	tuiapp "github.com/DonaldMurillo/gofastr-native/tui/app"
	"github.com/DonaldMurillo/gofastr-native/tui/input"
	"github.com/DonaldMurillo/gofastr-native/tui/view"
)

// App holds the functions a nativeui app package exports.
type App = nativeframe.App

// RendererName is the renderer identifier sent in the runtime's hello command.
const RendererName = "tui"

// DefaultSplitWidth is the narrowest terminal width in columns that displays
// a navigable list beside its open detail pane.
const DefaultSplitWidth = 100

// MaxOSC52Bytes bounds plain-text clipboard writes encoded as OSC 52 sequences.
const MaxOSC52Bytes = sharing.MaxTextBytes

// renderer declares the baseline capabilities implemented by the terminal
// renderer. Optional device services such as clipboard/v1 are advertised only
// when explicitly configured in Options.
var renderer = nativeframe.Renderer{
	Name:  RendererName,
	Label: "terminal",
	Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
		nativeui.CapabilityEditor:          nativeui.SupportAvailable,
		nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
		nativeui.CapabilitySheets:          nativeui.SupportAvailable,
		nativeui.CapabilityAnnouncement:    nativeui.SupportAvailable,
		nativeui.CapabilityPresentation:    nativeui.SupportAvailable,
		nativeui.CapabilityLive:            nativeui.SupportAvailable,
		nativeui.CapabilityTable:           nativeui.SupportAvailable,
		nativeui.CapabilityListReorder:     nativeui.SupportAvailable,
		nativeui.CapabilitySectionedList:   nativeui.SupportAvailable,
		nativeui.CapabilityNumberField:     nativeui.SupportAvailable,
		nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
		nativeui.CapabilitySlider:          nativeui.SupportAvailable,
		nativeui.CapabilityProgress:        nativeui.SupportAvailable,
		nativeui.CapabilityRichText:        nativeui.SupportAvailable,
	},
}

// Capabilities returns a copy of the terminal renderer's baseline capability map.
func Capabilities() map[nativeui.Capability]nativeui.Support {
	return maps.Clone(renderer.Capabilities)
}

// Options configures a terminal nativeui session.
type Options struct {
	// DataDir overrides the per-user data directory passed to App.Start.
	// When empty, DataDir(app.ID) is used.
	DataDir string

	// SplitWidth is the minimum terminal column width for master-detail layout.
	// Defaults to DefaultSplitWidth when <= 0.
	SplitWidth int

	// ClipboardWrite handles clipboard/v1 write requests and live mouse copy.
	// Only advertised when configured, and invoked only while the terminal is
	// focused in the foreground.
	ClipboardWrite func(text string) bool

	// ClipboardRead handles explicit clipboard/v1 read requests when non-nil.
	// Only advertised when configured, and invoked only while the terminal is
	// focused in the foreground.
	ClipboardRead func() (string, error)

	// EnableOSC52Write enables bounded OSC 52 clipboard writes in Run when
	// ClipboardWrite and OSC52Write are not already set.
	EnableOSC52Write bool

	// OSC52Write receives a validated, bounded OSC 52 escape sequence for
	// clipboard/v1 write requests and live mouse copy when ClipboardWrite is nil.
	OSC52Write func(sequence string) bool

	// AppOptions are forwarded to tui/app.Run when Run starts a live terminal.
	AppOptions tuiapp.Options
}

// EncodeOSC52 validates text and encodes it as a bounded OSC 52 clipboard
// write sequence ("\x1b]52;c;<base64>\x07").
func EncodeOSC52(text string) (string, error) {
	if len(text) > MaxOSC52Bytes {
		return "", fmt.Errorf("tui: clipboard text exceeds %d bytes", MaxOSC52Bytes)
	}
	if !utf8.ValidString(text) {
		return "", errors.New("tui: clipboard text must be valid UTF-8")
	}
	for i := 0; i < len(text); i++ {
		if text[i] == 0 {
			return "", errors.New("tui: clipboard text cannot contain NUL bytes")
		}
	}
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07", nil
}

// DataDir returns the per-user data directory for app id, creating it if
// needed: %LOCALAPPDATA%\<id> on Windows, $XDG_DATA_HOME/<id> (or
// ~/.local/share/<id>) on Linux, and os.UserConfigDir()/<id> elsewhere.
func DataDir(id string) (string, error) {
	if id == "" || id != filepath.Base(id) || id == "." || id == ".." {
		return "", fmt.Errorf("tui: app ID %q is not a directory name", id)
	}
	if runtime.GOOS == "linux" {
		dir, err := xdg.DataDir(id)
		if err != nil {
			return "", fmt.Errorf("tui: %w", err)
		}
		return dir, nil
	}
	base := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || base == "" {
		var err error
		if base, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, id)
	return dir, os.MkdirAll(dir, 0o700)
}

// Main runs app in the terminal and returns a process exit code.
func Main(app App, opts Options) int {
	if err := Run(app, opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// Run opens a terminal UI for app, negotiates the nativeui command contract,
// and runs until the user quits cleanly.
func Run(app App, opts Options) (err error) {
	if err := app.Validate(); err != nil {
		return fmt.Errorf("tui: %w", err)
	}
	dir := opts.DataDir
	if dir == "" {
		var err error
		dir, err = DataDir(app.ID)
		if err != nil {
			return err
		}
	}

	var running *tuiapp.App
	if opts.EnableOSC52Write && opts.ClipboardWrite == nil && opts.OSC52Write == nil {
		opts.ClipboardWrite = func(text string) bool {
			if _, err := EncodeOSC52(text); err != nil || running == nil {
				return false
			}
			running.Copy(text)
			return true
		}
	}

	var session *Session
	runOpts := opts.AppOptions
	userStart := runOpts.Start
	userUnhandled := runOpts.Unhandled
	runOpts.NoDefaultKeys = true
	runOpts.Start = func(a *tuiapp.App) {
		running = a
		// Apply the same clipboard policy to mouse copy and service requests.
		write := session.DesktopServices().WriteClipboard
		a.Tree().OnCopy = func(text string) {
			if write != nil && write(text) && runOpts.Copied != nil {
				runOpts.Copied(a, text)
			}
		}
		if userStart != nil {
			userStart(a)
		}
		session.Start(dir)
	}
	runOpts.Unhandled = func(a *tuiapp.App, ev input.Event) bool {
		focus, isFocus := ev.(input.Focus)
		if isFocus {
			session.SetFocused(focus.Focused)
		}
		if userUnhandled != nil && userUnhandled(a, ev) {
			return true
		}
		return isFocus || session.handleUnhandled(ev)
	}

	var workers sync.WaitGroup
	failures := make(chan any, 1)
	session = newSession(app, opts, sessionHooks{
		run: func(work func() func()) {
			a := running
			workers.Go(func() {
				defer func() {
					if failure := recover(); failure != nil {
						select {
						case failures <- failure:
							// The loop restores the terminal before propagating the panic.
							a.Post(func() { panic(<-failures) })
						default:
						}
					}
				}()
				a.Post(work())
			})
		},
		changed: func() {
			if running != nil {
				running.Redraw()
			}
		},
		after: func(delay time.Duration, fn func()) func() {
			return running.After(delay, fn)
		},
		quit: func() {
			if running != nil {
				running.Quit()
			}
		},
	})

	if runOpts.Terminal != nil {
		// The underlying loop leaves a supplied terminal open on normal exit.
		session.bridge.restoreTerminal = func() { runOpts.Terminal.Close() }
	}

	defer func() {
		failure := recover()
		// Shutdown drains backend calls. Wait for the workers to report any
		// panic that occurred after the loop stopped accepting posts.
		workers.Wait()
		if failure == nil {
			select {
			case failure = <-failures:
			default:
			}
		}
		if failure != nil {
			if runOpts.Terminal != nil {
				runOpts.Terminal.Close()
			}
			panic(failure)
		}
	}()
	defer func() { err = errors.Join(err, session.Shutdown()) }()

	return tuiapp.Run(func(a *tuiapp.App) view.Element {
		sz := a.Size()
		session.syncSize(sz.Cols, sz.Rows)
		return session.Element()
	}, runOpts)
}
