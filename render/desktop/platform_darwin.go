package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

const (
	graphicsLibrary = ebiten.GraphicsLibraryMetal
	// shortcutKey is the modifier for copy, cut, paste and select all.
	shortcutKey = ebiten.KeyMeta
)

// The Win32 control renderer has no macOS counterpart.
func runNative(context.Context, func() View, <-chan struct{}) error {
	return errors.New("desktop: native controls are available only on Windows")
}

// macOS has no accessibility bridge yet: VoiceOver does not see the
// window's controls.
func (w *gpuWindow) accessibilityUpdate() {}
func (w *gpuWindow) accessibilityClose()  {}

// The clipboard goes through pbcopy and pbpaste, which ship with macOS, so
// the renderer needs no cgo. A short timeout keeps a stuck pasteboard from
// freezing the window.
const clipboardTimeout = 2 * time.Second

func readClipboard() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/pbpaste")
	cmd.Env = clipboardEnv()
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

func writeClipboardText(text string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
	cmd.Env = clipboardEnv()
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run() == nil
}

// clipboardEnv makes pbcopy and pbpaste use UTF-8. An app opened from
// Finder has no LANG, and they would fall back to Mac OS Roman.
func clipboardEnv() []string {
	return append(os.Environ(), "LANG=en_US.UTF-8")
}
