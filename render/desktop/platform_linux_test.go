package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeControlsReportAnErrorOnLinux(t *testing.T) {
	// A canceled context makes a fall-through to the GPU renderer return at
	// once instead of opening a window.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Host{NativeControls: true, View: func() View { return View{} }}.Run(ctx, nil)
	if err == nil || !strings.Contains(err.Error(), "only on Windows") {
		t.Fatalf("Run with NativeControls = %v, want the Windows-only error", err)
	}
}

func TestPickClipboardTool(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		installed []string
		want      string
	}{
		{"wayland prefers wl-clipboard", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xclip"}, "wl-paste"},
		{"wayland without wl-clipboard uses xclip through XWayland", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"xclip"}, "xclip"},
		{"x11 ignores wl-clipboard", map[string]string{"DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xsel"}, "xsel"},
		{"x11 prefers xclip", map[string]string{"DISPLAY": ":0"}, []string{"xclip", "xsel"}, "xclip"},
		{"half of wl-clipboard is not enough", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-paste"}, ""},
		{"no display", map[string]string{}, []string{"xclip"}, ""},
		{"no tool", map[string]string{"DISPLAY": ":0"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			getenv := func(name string) string { return c.env[name] }
			lookPath := func(name string) (string, error) {
				for _, installed := range c.installed {
					if installed == name {
						return "/usr/bin/" + name, nil
					}
				}
				return "", errors.New("not found")
			}
			tool, ok := pickClipboardTool(getenv, lookPath)
			if got := tool.name; got != c.want || ok != (c.want != "") {
				t.Fatalf("picked %q (%v), want %q", got, ok, c.want)
			}
		})
	}
}

func TestScreensDataDirFollowsXDG(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", base)
	dir, err := ScreensDataDir("dev.gofastr.notes")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "dev.gofastr.notes"); dir != want {
		t.Fatalf("ScreensDataDir = %q, want %q", dir, want)
	}
}
