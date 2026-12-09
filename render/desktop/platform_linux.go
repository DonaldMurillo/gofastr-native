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

// On Linux Ebitengine draws with OpenGL in an X11 window (XWayland in a
// Wayland session). It opens libX11, libGL and the X extension libraries
// with dlopen, so the renderer needs no cgo and no development headers.
const (
	graphicsLibrary = ebiten.GraphicsLibraryOpenGL
	// shortcutKey is the modifier for copy, cut, paste and select all.
	shortcutKey = ebiten.KeyControl
)

// The Win32 control renderer has no Linux counterpart; the GTK renderer
// (render/linux) is the native one.
func runNative(context.Context, func() View, <-chan struct{}) error {
	return errors.New("desktop: native controls are available only on Windows")
}

// Linux has no accessibility bridge yet: the window does not publish its
// accessibility tree over AT-SPI, so Orca does not see its controls.
func (w *gpuWindow) accessibilityUpdate() {}
func (w *gpuWindow) accessibilityClose()  {}

// The clipboard goes through the first command-line clipboard tool found:
// wl-copy and wl-paste in a Wayland session, else xclip or xsel. Ebitengine
// has no clipboard API, and reaching the X selection directly would need
// a selection owner running on its own event loop. Without any of these
// tools copy and paste do nothing. A short timeout keeps a stuck tool from
// freezing the window.
const clipboardTimeout = 2 * time.Second

// clipboardTool is a clipboard program and its arguments to read the
// clipboard to standard output and to write it from standard input.
type clipboardTool struct {
	name        string
	read, write []string
}

var clipboardTools = []clipboardTool{
	{name: "wl-paste", read: []string{"wl-paste", "--no-newline", "--type", "text/plain;charset=utf-8"}, write: []string{"wl-copy", "--type", "text/plain;charset=utf-8"}},
	{name: "xclip", read: []string{"xclip", "-selection", "clipboard", "-out"}, write: []string{"xclip", "-selection", "clipboard", "-in"}},
	{name: "xsel", read: []string{"xsel", "--clipboard", "--output"}, write: []string{"xsel", "--clipboard", "--input"}},
}

// pickClipboardTool returns the tool to use, or false when none is
// installed. The Wayland tools need a Wayland session; the X11 tools need
// DISPLAY, which XWayland sets as well.
func pickClipboardTool(getenv func(string) string, lookPath func(string) (string, error)) (clipboardTool, bool) {
	for _, tool := range clipboardTools {
		display := "DISPLAY"
		if tool.name == "wl-paste" {
			display = "WAYLAND_DISPLAY"
		}
		if getenv(display) == "" {
			continue
		}
		if _, err := lookPath(tool.read[0]); err != nil {
			continue
		}
		if _, err := lookPath(tool.write[0]); err != nil {
			continue
		}
		return tool, true
	}
	return clipboardTool{}, false
}

func readClipboard() (string, bool) {
	tool, ok := pickClipboardTool(os.Getenv, exec.LookPath)
	if !ok {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, tool.read[0], tool.read[1:]...).Output()
	if err != nil {
		return "", false
	}
	return string(out), true
}

// writeClipboardText hands text to the tool, which forks a process that
// owns the selection until something else is copied. That process gets
// no standard output or error, so Run returns once the tool has read
// standard input.
func writeClipboardText(text string) bool {
	tool, ok := pickClipboardTool(os.Getenv, exec.LookPath)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool.write[0], tool.write[1:]...)
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run() == nil
}
