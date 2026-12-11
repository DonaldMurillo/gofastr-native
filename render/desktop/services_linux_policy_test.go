package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func fakeLinuxLookPath(installed ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(installed, name) {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
}

func fakeLinuxGetenv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestDiscoverLinuxServiceTools(t *testing.T) {
	cases := []struct {
		name          string
		env           map[string]string
		installed     []string
		wantReadPath  string
		wantReadArgs  []string
		wantWritePath string
		wantWriteArgs []string
		wantOpenPath  string
		wantOpenArgs  []string
	}{
		{
			name:          "wayland prefers wl-clipboard and resolves gio",
			env:           map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"},
			installed:     []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"},
			wantReadPath:  "/usr/bin/wl-paste",
			wantReadArgs:  []string{"--no-newline", "--type", "text/plain;charset=utf-8"},
			wantWritePath: "/usr/bin/wl-copy",
			wantWriteArgs: []string{"--type", "text/plain;charset=utf-8"},
			wantOpenPath:  "/usr/bin/gio",
		},
		{
			name:         "wayland read-only advertises only read",
			env:          map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			installed:    []string{"wl-paste"},
			wantReadPath: "/usr/bin/wl-paste",
			wantReadArgs: []string{"--no-newline", "--type", "text/plain;charset=utf-8"},
		},
		{
			name:          "wayland write-only advertises only write",
			env:           map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			installed:     []string{"wl-copy"},
			wantWritePath: "/usr/bin/wl-copy",
			wantWriteArgs: []string{"--type", "text/plain;charset=utf-8"},
		},
		{
			name:          "wayland falls back to xclip over XWayland when wl-clipboard is absent",
			env:           map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"},
			installed:     []string{"xclip", "gio"},
			wantReadPath:  "/usr/bin/xclip",
			wantReadArgs:  []string{"-selection", "clipboard", "-out"},
			wantWritePath: "/usr/bin/xclip",
			wantWriteArgs: []string{"-selection", "clipboard", "-in"},
			wantOpenPath:  "/usr/bin/gio",
		},
		{
			name:          "x11 ignores wl-clipboard and prefers xclip over xsel",
			env:           map[string]string{"DISPLAY": ":0"},
			installed:     []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"},
			wantReadPath:  "/usr/bin/xclip",
			wantReadArgs:  []string{"-selection", "clipboard", "-out"},
			wantWritePath: "/usr/bin/xclip",
			wantWriteArgs: []string{"-selection", "clipboard", "-in"},
			wantOpenPath:  "/usr/bin/gio",
		},
		{
			name:          "x11 uses xsel when xclip is absent",
			env:           map[string]string{"DISPLAY": ":0"},
			installed:     []string{"xsel"},
			wantReadPath:  "/usr/bin/xsel",
			wantReadArgs:  []string{"--clipboard", "--output"},
			wantWritePath: "/usr/bin/xsel",
			wantWriteArgs: []string{"--clipboard", "--input"},
		},
		{
			name:      "headless advertises nothing even when tools are installed",
			env:       map[string]string{},
			installed: []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"},
		},
		{
			name:      "display without tools advertises nothing",
			env:       map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"},
			installed: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tools := discoverLinuxServiceTools(fakeLinuxGetenv(tc.env), fakeLinuxLookPath(tc.installed...))
			if tools.clipboardRead.path != tc.wantReadPath || !slices.Equal(tools.clipboardRead.args, tc.wantReadArgs) {
				t.Fatalf("read tool = %+v, want path %q args %v", tools.clipboardRead, tc.wantReadPath, tc.wantReadArgs)
			}
			if tools.clipboardWrite.path != tc.wantWritePath || !slices.Equal(tools.clipboardWrite.args, tc.wantWriteArgs) {
				t.Fatalf("write tool = %+v, want path %q args %v", tools.clipboardWrite, tc.wantWritePath, tc.wantWriteArgs)
			}
			if tools.openURL.path != tc.wantOpenPath || !slices.Equal(tools.openURL.args, tc.wantOpenArgs) {
				t.Fatalf("openURL tool = %+v, want path %q args %v", tools.openURL, tc.wantOpenPath, tc.wantOpenArgs)
			}

			services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv:     fakeLinuxGetenv(tc.env),
				lookPath:   fakeLinuxLookPath(tc.installed...),
				foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					return linuxCommandResult{}, nil
				},
			})
			if (services.ReadClipboardAsync != nil) != (tc.wantReadPath != "") {
				t.Fatalf("ReadClipboardAsync installed = %v, want %v", services.ReadClipboardAsync != nil, tc.wantReadPath != "")
			}
			if (services.WriteClipboardAsync != nil) != (tc.wantWritePath != "") {
				t.Fatalf("WriteClipboardAsync installed = %v, want %v", services.WriteClipboardAsync != nil, tc.wantWritePath != "")
			}
			if (services.OpenURLAsync != nil) != (tc.wantOpenPath != "") {
				t.Fatalf("OpenURLAsync installed = %v, want %v", services.OpenURLAsync != nil, tc.wantOpenPath != "")
			}
		})
	}

	if got := newLinuxDesktopServices(t.Context(), nil, nil, linuxServiceHost{
		getenv:     fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"}),
		lookPath:   fakeLinuxLookPath("wl-copy", "wl-paste", "gio"),
		foreground: func() bool { return true },
		run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
			return linuxCommandResult{}, nil
		},
	}); got.ReadClipboardAsync != nil || got.WriteClipboardAsync != nil || got.OpenURLAsync != nil {
		t.Fatal("nil post callback must not install async Linux services")
	}
}

func TestLinuxServiceAdvertisementMatchesDiscoveredTools(t *testing.T) {
	cases := []struct {
		name             string
		env              map[string]string
		installed        []string
		wantClipboardCap nativeui.Support
		wantClipboardOps []string
		wantOpenURLCap   nativeui.Support
		wantOpenURLOps   []string
	}{
		{
			name:             "wayland full",
			env:              map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			installed:        []string{"wl-copy", "wl-paste", "gio"},
			wantClipboardCap: nativeui.SupportAvailable,
			wantClipboardOps: []string{sharing.ClipboardRead, sharing.ClipboardWrite},
			wantOpenURLCap:   nativeui.SupportAvailable,
			wantOpenURLOps:   []string{links.OpenOperation},
		},
		{
			name:             "wayland write only",
			env:              map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			installed:        []string{"wl-copy"},
			wantClipboardCap: nativeui.SupportAvailable,
			wantClipboardOps: []string{sharing.ClipboardWrite},
		},
		{
			name:             "wayland read only",
			env:              map[string]string{"WAYLAND_DISPLAY": "wayland-0"},
			installed:        []string{"wl-paste"},
			wantClipboardCap: nativeui.SupportAvailable,
			wantClipboardOps: []string{sharing.ClipboardRead},
		},
		{
			name:           "open-url only",
			env:            map[string]string{"DISPLAY": ":0"},
			installed:      []string{"gio"},
			wantOpenURLCap: nativeui.SupportAvailable,
			wantOpenURLOps: []string{links.OpenOperation},
		},
		{
			name:      "headless none",
			env:       map[string]string{},
			installed: []string{"wl-copy", "wl-paste", "xclip", "gio"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			var hello *nativeui.Hello
			app := nativeframe.App{
				Name:  "Editor",
				ID:    "dev.example.editor",
				Start: f.Start,
				Stop:  f.Stop,
				Root:  f.Root,
				Command: func(payload string) (string, error) {
					var command nativeui.Command
					if err := json.Unmarshal([]byte(payload), &command); err != nil {
						t.Fatal(err)
					}
					if command.Kind == "hello" {
						hello = command.Hello
					}
					return f.Command(payload)
				},
			}
			h := &screensHarness{t: t}
			h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
				h.timers = append(h.timers, run)
				return func() bool { return true }
			}, nil, nil)
			h.w.services = newLinuxDesktopServices(t.Context(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
				getenv:     fakeLinuxGetenv(tc.env),
				lookPath:   fakeLinuxLookPath(tc.installed...),
				foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					return linuxCommandResult{}, nil
				},
			})
			h.refresh()
			t.Cleanup(func() {
				if err := h.w.controller.Shutdown(); err != nil {
					t.Error(err)
				}
			})
			if hello == nil {
				t.Fatal("missing hello handshake")
			}
			if got := hello.Capabilities[nativeui.CapabilityClipboard]; got != tc.wantClipboardCap {
				t.Fatalf("clipboard capability = %q, want %q", got, tc.wantClipboardCap)
			}
			if got := hello.Operations[nativeui.CapabilityClipboard]; !slices.Equal(got, tc.wantClipboardOps) {
				t.Fatalf("clipboard operations = %v, want %v", got, tc.wantClipboardOps)
			}
			if got := hello.Capabilities[nativeui.CapabilityOpenURL]; got != tc.wantOpenURLCap {
				t.Fatalf("open-url capability = %q, want %q", got, tc.wantOpenURLCap)
			}
			if got := hello.Operations[nativeui.CapabilityOpenURL]; !slices.Equal(got, tc.wantOpenURLOps) {
				t.Fatalf("open-url operations = %v, want %v", got, tc.wantOpenURLOps)
			}
		})
	}
}

func TestLinuxServiceEnvSanitization(t *testing.T) {
	ambient := map[string]string{
		"PATH":                     "/usr/bin:/bin",
		"HOME":                     "/home/example",
		"DISPLAY":                  ":0",
		"XAUTHORITY":               "/run/user/1000/Xauthority",
		"WAYLAND_DISPLAY":          "wayland-0",
		"XDG_RUNTIME_DIR":          "/run/user/1000",
		"XDG_CONFIG_HOME":          "/home/example/.config",
		"XDG_CONFIG_DIRS":          "/etc/xdg",
		"XDG_DATA_HOME":            "/home/example/.local/share",
		"XDG_DATA_DIRS":            "/usr/share",
		"XDG_CURRENT_DESKTOP":      "GNOME",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
		"LANG":                     "en_US.ISO-8859-1",
		"LC_ALL":                   "C",
		"LC_CTYPE":                 "POSIX",
		"LD_PRELOAD":               "/tmp/inject.so",
		"API_SECRET":               "top-secret-token",
	}
	env := linuxServiceEnv(fakeLinuxGetenv(ambient))
	want := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/example",
		"DISPLAY=:0",
		"XAUTHORITY=/run/user/1000/Xauthority",
		"WAYLAND_DISPLAY=wayland-0",
		"XDG_RUNTIME_DIR=/run/user/1000",
		"XDG_CONFIG_HOME=/home/example/.config",
		"XDG_CONFIG_DIRS=/etc/xdg",
		"XDG_DATA_HOME=/home/example/.local/share",
		"XDG_DATA_DIRS=/usr/share",
		"XDG_CURRENT_DESKTOP=GNOME",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
	}
	if !slices.Equal(env, want) {
		t.Fatalf("linuxServiceEnv = %v, want %v", env, want)
	}
	empty := linuxServiceEnv(fakeLinuxGetenv(map[string]string{"LANG": "C", "SECRET": "x"}))
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty sanitized env = %#v, want non-nil empty slice", empty)
	}
}

func TestLinuxClipboardReadPolicyAndBounds(t *testing.T) {
	env := map[string]string{
		"WAYLAND_DISPLAY": "wayland-0",
		"PATH":            "/usr/bin",
		"LANG":            "C",
		"LC_ALL":          "C",
		"LC_CTYPE":        "C",
		"SECRET":          "do-not-pass",
	}

	t.Run("success and sanitized environment", func(t *testing.T) {
		var captured linuxCommandRequest
		var workers sync.WaitGroup
		var got nativeui.ServiceResult
		done := make(chan struct{})
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: func() bool { return true },
			run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
				captured = req
				return linuxCommandResult{stdout: []byte("hello UTF-8 ✓")}, nil
			},
		})
		services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
			got = res
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != "hello UTF-8 ✓" || got.Message != "Read text from the clipboard." {
			t.Fatalf("unexpected read outcome: %+v", got)
		}
		if captured.path != "/usr/bin/wl-paste" || captured.maxStdout != sharing.MaxTextBytes {
			t.Fatalf("unexpected command request: %+v", captured)
		}
		for _, entry := range captured.env {
			if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_ALL=") || strings.HasPrefix(entry, "LC_CTYPE=") || strings.HasPrefix(entry, "SECRET=") {
				t.Fatalf("unsanitized env variable leaked to helper: %q", entry)
			}
		}
	})

	t.Run("empty clipboard text", func(t *testing.T) {
		var workers sync.WaitGroup
		var got nativeui.ServiceResult
		done := make(chan struct{})
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: func() bool { return true },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{stdout: nil}, nil
			},
		})
		services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
			got = res
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != "" || got.Message != "The clipboard text is empty." {
			t.Fatalf("unexpected empty read outcome: %+v", got)
		}
	})

	t.Run("exact 64 KiB boundary succeeds", func(t *testing.T) {
		exact := strings.Repeat("a", sharing.MaxTextBytes)
		var workers sync.WaitGroup
		var got nativeui.ServiceResult
		done := make(chan struct{})
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: func() bool { return true },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{stdout: []byte(exact)}, nil
			},
		})
		services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
			got = res
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Clipboard == nil || len(got.Clipboard.Text) != sharing.MaxTextBytes {
			t.Fatalf("64 KiB read failed: status=%s errMsg=%q", got.Status, got.Message)
		}
	})

	secret := "SUPER_SECRET_CLIPBOARD_TOKEN"
	badCases := []struct {
		name string
		res  linuxCommandResult
		err  error
		msg  string
	}{
		{"truncated over 64 KiB", linuxCommandResult{stdout: []byte(secret), truncated: true}, nil, "Clipboard text exceeds 64 KiB."},
		{"raw 64 KiB + 1", linuxCommandResult{stdout: append([]byte(secret), bytes.Repeat([]byte("x"), sharing.MaxTextBytes+1-len(secret))...)}, nil, "Clipboard text exceeds 64 KiB."},
		{"NUL byte", linuxCommandResult{stdout: []byte(secret + "\x00tail")}, nil, "The clipboard contains invalid text."},
		{"invalid UTF-8", linuxCommandResult{stdout: []byte(secret + "\xff")}, nil, "The clipboard contains invalid text."},
		{"runner error does not leak", linuxCommandResult{}, errors.New("wl-paste failed: " + secret), msgLinuxClipboardReadFailed},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			var workers sync.WaitGroup
			var got nativeui.ServiceResult
			done := make(chan struct{})
			services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
				getenv:     fakeLinuxGetenv(env),
				lookPath:   fakeLinuxLookPath("wl-paste"),
				foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					return tc.res, tc.err
				},
			})
			services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
				got = res
				close(done)
			})
			<-done
			workers.Wait()
			if got.Status != nativeui.EffectFailed || got.Clipboard != nil || got.Message != tc.msg {
				t.Fatalf("unexpected outcome: %+v, want failed with %q", got, tc.msg)
			}
			if strings.Contains(got.Message, secret) {
				t.Fatalf("clipboard secret leaked in message: %q", got.Message)
			}
		})
	}

	t.Run("not foreground at start does not spawn runner", func(t *testing.T) {
		var runs atomic.Int32
		var got nativeui.ServiceResult
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{stdout: []byte(secret)}, nil
			},
		})
		services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) { got = res })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
			t.Fatalf("background read ran=%d outcome=%+v", runs.Load(), got)
		}
	})

	t.Run("foreground lost before delivery discards clipboard text", func(t *testing.T) {
		var fg atomic.Bool
		fg.Store(true)
		var workers sync.WaitGroup
		posted := make(chan func(), 1)
		var got nativeui.ServiceResult
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { posted <- fn }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: fg.Load,
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{stdout: []byte(secret)}, nil
			},
		})
		services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) { got = res })
		deliver := <-posted
		workers.Wait()
		// Lose foreground right before the window thread delivers the outcome.
		fg.Store(false)
		deliver()
		if got.Status != nativeui.EffectCancelled || got.Clipboard != nil || strings.Contains(got.Message, secret) {
			t.Fatalf("foreground loss did not suppress clipboard text: %+v", got)
		}
	})

	t.Run("cancelled before delivery discards clipboard text", func(t *testing.T) {
		reqCtx, cancelReq := context.WithCancel(t.Context())
		var workers sync.WaitGroup
		posted := make(chan func(), 1)
		var got nativeui.ServiceResult
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { posted <- fn }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("wl-paste"),
			foreground: func() bool { return true },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{stdout: []byte(secret)}, nil
			},
		})
		services.ReadClipboardAsync(reqCtx, func(res nativeui.ServiceResult) { got = res })
		deliver := <-posted
		workers.Wait()
		cancelReq()
		deliver()
		if got.Status != nativeui.EffectCancelled || got.Clipboard != nil || strings.Contains(got.Message, secret) {
			t.Fatalf("cancelled request delivered clipboard text: %+v", got)
		}
	})
}

func TestLinuxClipboardWriteAndOpenURLPolicy(t *testing.T) {
	env := map[string]string{
		"DISPLAY": ":0",
		"PATH":    "/usr/bin",
		"LANG":    "C",
		"SECRET":  "do-not-pass",
	}

	t.Run("clipboard write valid, clear, invalid, background, and runner error", func(t *testing.T) {
		secret := "PRIVATE_CLIPBOARD_WRITE_SECRET"
		var captured linuxCommandRequest
		var workers sync.WaitGroup
		var got nativeui.ServiceResult
		done := make(chan struct{})
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("xclip"),
			foreground: func() bool { return true },
			run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
				captured = req
				return linuxCommandResult{}, nil
			},
		})
		services.WriteClipboardAsync(t.Context(), secret, func(res nativeui.ServiceResult) {
			got = res
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Message != "Copied to the clipboard." || strings.Contains(got.Message, secret) {
			t.Fatalf("unexpected write outcome: %+v", got)
		}
		if captured.path != "/usr/bin/xclip" || captured.stdin != secret || captured.maxStdout != 0 {
			t.Fatalf("unexpected write command: %+v", captured)
		}

		done = make(chan struct{})
		services.WriteClipboardAsync(t.Context(), "", func(res nativeui.ServiceResult) {
			got = res
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Message != "Clipboard cleared." || captured.stdin != "" {
			t.Fatalf("unexpected clear outcome: %+v", got)
		}

		for _, bad := range []string{
			strings.Repeat("a", sharing.MaxTextBytes+1),
			secret + "\x00bad",
			secret + "\xff",
		} {
			var runs atomic.Int32
			s := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv:     fakeLinuxGetenv(env),
				lookPath:   fakeLinuxLookPath("xclip"),
				foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					runs.Add(1)
					return linuxCommandResult{}, nil
				},
			})
			var res nativeui.ServiceResult
			s.WriteClipboardAsync(t.Context(), bad, func(r nativeui.ServiceResult) { res = r })
			if runs.Load() != 0 || res.Status != nativeui.EffectFailed || strings.Contains(res.Message, secret) {
				t.Fatalf("invalid write was not rejected cleanly: runs=%d res=%+v", runs.Load(), res)
			}
		}

		var runs atomic.Int32
		bg := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("xclip"),
			foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{}, nil
			},
		})
		bg.WriteClipboardAsync(t.Context(), "ok", func(r nativeui.ServiceResult) { got = r })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled {
			t.Fatalf("background write ran=%d outcome=%+v", runs.Load(), got)
		}

		done = make(chan struct{})
		failing := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("xclip"),
			foreground: func() bool { return true },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{}, errors.New("xclip error: " + secret)
			},
		})
		failing.WriteClipboardAsync(t.Context(), secret, func(r nativeui.ServiceResult) {
			got = r
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectFailed || got.Message != msgLinuxClipboardWriteFailed || strings.Contains(got.Message, secret) {
			t.Fatalf("runner error leaked or wrong status: %+v", got)
		}
	})

	t.Run("open-url validates HTTP(S), enforces -- separator, checks foreground, bounds timeout, and avoids URL leakage", func(t *testing.T) {
		const validURL = "https://example.org/help?token=SECRET_URL_TOKEN#topic"
		var captured linuxCommandRequest
		var workers sync.WaitGroup
		var got nativeui.ServiceResult
		done := make(chan struct{})
		services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("gio"),
			foreground: func() bool { return true },
			run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
				captured = req
				return linuxCommandResult{}, nil
			},
		})
		services.OpenURLAsync(t.Context(), validURL, func(r nativeui.ServiceResult) {
			got = r
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectCompleted || got.Message != msgLinuxOpenURLCompleted {
			t.Fatalf("unexpected open-url outcome: %+v", got)
		}
		if captured.path != "/usr/bin/gio" || !slices.Equal(captured.args, []string{"open", validURL}) {
			t.Fatalf("open-url did not pass the URL as a single argument: path=%q args=%v", captured.path, captured.args)
		}
		for _, entry := range captured.env {
			if strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "SECRET=") {
				t.Fatalf("unsanitized env leaked to gio: %q", entry)
			}
		}

		for _, badURL := range []string{
			"file:///etc/passwd",
			"javascript:alert(1)",
			"ftp://example.org/file",
			"https://user:pass@example.org/",
			"--help",
			"https://example.org/" + strings.Repeat("a", 2050),
		} {
			var runs atomic.Int32
			s := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv:     fakeLinuxGetenv(env),
				lookPath:   fakeLinuxLookPath("gio"),
				foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					runs.Add(1)
					return linuxCommandResult{}, nil
				},
			})
			var res nativeui.ServiceResult
			s.OpenURLAsync(t.Context(), badURL, func(r nativeui.ServiceResult) { res = r })
			if runs.Load() != 0 || res.Status != nativeui.EffectFailed || strings.Contains(res.Message, badURL) {
				t.Fatalf("invalid URL %q was not rejected cleanly: runs=%d res=%+v", badURL, runs.Load(), res)
			}
		}

		var runs atomic.Int32
		bg := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("gio"),
			foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{}, nil
			},
		})
		bg.OpenURLAsync(t.Context(), validURL, func(r nativeui.ServiceResult) { got = r })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled || strings.Contains(got.Message, validURL) {
			t.Fatalf("background open-url ran=%d outcome=%+v", runs.Load(), got)
		}

		done = make(chan struct{})
		failing := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:     fakeLinuxGetenv(env),
			lookPath:   fakeLinuxLookPath("gio"),
			foreground: func() bool { return true },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{}, errors.New("failed to launch " + validURL)
			},
		})
		failing.OpenURLAsync(t.Context(), validURL, func(r nativeui.ServiceResult) {
			got = r
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectFailed || got.Message != msgLinuxOpenURLFailed || strings.Contains(got.Message, validURL) || strings.Contains(got.Message, "SECRET_URL_TOKEN") {
			t.Fatalf("open-url error leaked URL or wrong status: %+v", got)
		}

		done = make(chan struct{})
		timedOut := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, linuxServiceHost{
			getenv:         fakeLinuxGetenv(env),
			lookPath:       fakeLinuxLookPath("gio"),
			foreground:     func() bool { return true },
			openURLTimeout: 25 * time.Millisecond,
			run: func(ctx context.Context, _ linuxCommandRequest) (linuxCommandResult, error) {
				<-ctx.Done()
				return linuxCommandResult{}, ctx.Err()
			},
		})
		timedOut.OpenURLAsync(t.Context(), validURL, func(r nativeui.ServiceResult) {
			got = r
			close(done)
		})
		<-done
		workers.Wait()
		if got.Status != nativeui.EffectFailed || got.Message != msgLinuxOpenURLFailed {
			t.Fatalf("open-url timeout outcome = %+v, want failed", got)
		}
	})
}

func TestLinuxServicesRunWindowCancelsAndWaitsForWorkers(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, _ func()) func() bool {
		return func() bool { return true }
	}, nil, nil)

	started := make(chan struct{})
	cancelled := make(chan struct{})
	allowWorkerExit := make(chan struct{})
	var workerFinished atomic.Bool

	host := linuxServiceHost{
		getenv:     fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
		lookPath:   fakeLinuxLookPath("wl-paste", "wl-copy", "gio"),
		foreground: func() bool { return true },
		run: func(ctx context.Context, _ linuxCommandRequest) (linuxCommandResult, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			<-allowWorkerExit
			workerFinished.Store(true)
			return linuxCommandResult{}, ctx.Err()
		},
	}
	w.bindServices = func(serviceCtx context.Context) {
		w.services = newLinuxDesktopServices(serviceCtx, w.post, &w.serviceWorkers, host)
	}

	runDone := make(chan error, 1)
	go func() {
		runDone <- w.runWindow(t.Context(), func(_ context.Context, view func() View, _ <-chan struct{}) error {
			var s scene
			v := view()
			if err := s.set(v.Content); err != nil {
				return err
			}
			s.layout(image.Pt(1100, 760))
			item, ok := s.find("pane0-do-read")
			if !ok {
				return errors.New("missing pane0-do-read button")
			}
			item.node.value.(Button).Press()
			view()
			<-started
			// Return from run to simulate closing the window while the command is in flight.
			return nil
		})
	}()

	// Closing the window must cancel the in-flight worker via cancelServices()
	// BEFORE serviceWorkers.Wait() and BEFORE Controller.Shutdown().
	select {
	case err := <-runDone:
		close(allowWorkerExit)
		t.Fatalf("runWindow exited early before worker was cancelled: %v", err)
	case <-cancelled:
	case <-time.After(2 * time.Second):
		close(allowWorkerExit)
		t.Fatal("closing the window did not cancel the in-flight service context")
	}

	// runWindow must wait for serviceWorkers.Wait() instead of returning early.
	select {
	case err := <-runDone:
		t.Fatalf("runWindow returned before serviceWorkers.Wait() finished (err=%v, workerFinished=%v)", err, workerFinished.Load())
	case <-time.After(50 * time.Millisecond):
	}

	close(allowWorkerExit)
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("runWindow returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runWindow did not finish after worker exited")
	}
	if !workerFinished.Load() {
		t.Fatal("runWindow returned before worker completed cleanup")
	}
	if len(f.Calls) != 0 {
		t.Fatalf("cancelled service settled continuation after window close: %+v", f.Calls)
	}
}

func TestLinuxServicesControllerShutdownCancelsInFlightRequest(t *testing.T) {
	for _, action := range []struct {
		name   string
		button string
		url    string
	}{
		{name: "clipboard-read", button: "pane0-do-read"},
		{name: "open-url", button: "pane0-do-open", url: "https://example.org/docs"},
	} {
		t.Run(action.name, func(t *testing.T) {
			f := framefixture.NewServices(t)
			app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
			h := &screensHarness{t: t}
			h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
				h.timers = append(h.timers, run)
				return func() bool { return true }
			}, nil, nil)

			started := make(chan struct{})
			cancelled := make(chan struct{})
			// Pass a non-cancelled serviceCtx so ONLY Controller.Shutdown's c.cancelService()
			// can cancel the in-flight runner context.
			h.w.services = newLinuxDesktopServices(context.Background(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
				getenv:     fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
				lookPath:   fakeLinuxLookPath("wl-paste", "wl-copy", "gio"),
				foreground: func() bool { return true },
				run: func(ctx context.Context, _ linuxCommandRequest) (linuxCommandResult, error) {
					close(started)
					<-ctx.Done()
					close(cancelled)
					return linuxCommandResult{}, ctx.Err()
				},
			})
			h.refresh()
			if action.url != "" {
				h.typeInto("pane0-field-url", action.url)
			}
			h.press(action.button)
			<-started

			if err := h.w.controller.Shutdown(); err != nil {
				t.Fatalf("Controller.Shutdown returned error: %v", err)
			}
			select {
			case <-cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("Controller.Shutdown did not cancel the in-flight service context")
			}
			h.w.serviceWorkers.Wait()
			// Drain any posted callback after shutdown; it must not invoke the continuation.
			h.w.drain()
			if len(f.Calls) != 0 {
				t.Fatalf("late callback after Controller.Shutdown invoked continuation: %+v", f.Calls)
			}
		})
	}
}

func TestExecLinuxCommandBoundsStdoutAndSanitizesEnv(t *testing.T) {
	if os.Getenv("GOFASTR_LINUX_CMD_HELPER") != "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("bounded stdout under limit", func(t *testing.T) {
		res, err := execLinuxCommand(t.Context(), linuxCommandRequest{
			path:      exe,
			args:      []string{"-test.run=^TestLinuxCommandHelperProcess$"},
			env:       []string{"GOFASTR_LINUX_CMD_HELPER=bounded"},
			maxStdout: sharing.MaxTextBytes,
		})
		if err != nil {
			t.Fatalf("execLinuxCommand bounded failed: %v", err)
		}
		if res.truncated || string(res.stdout) != "helper-ok" {
			t.Fatalf("unexpected bounded result: truncated=%v stdout=%q", res.truncated, string(res.stdout))
		}
	})

	t.Run("stdout over 64 KiB sets truncated", func(t *testing.T) {
		res, err := execLinuxCommand(t.Context(), linuxCommandRequest{
			path:      exe,
			args:      []string{"-test.run=^TestLinuxCommandHelperProcess$"},
			env:       []string{"GOFASTR_LINUX_CMD_HELPER=overflow"},
			maxStdout: sharing.MaxTextBytes,
		})
		if err != nil {
			t.Fatalf("execLinuxCommand overflow failed: %v", err)
		}
		if !res.truncated || len(res.stdout) != sharing.MaxTextBytes {
			t.Fatalf("expected truncated at %d bytes, got truncated=%v len=%d", sharing.MaxTextBytes, res.truncated, len(res.stdout))
		}
	})
}

func TestLinuxServicesScreenRoundTrip(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)

	var mu sync.Mutex
	var clipboardText string
	var openedURLs []string
	h.w.services = newLinuxDesktopServices(t.Context(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
		getenv:     fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
		lookPath:   fakeLinuxLookPath("wl-paste", "wl-copy", "gio"),
		foreground: func() bool { return true },
		run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
			mu.Lock()
			defer mu.Unlock()
			switch req.path {
			case "/usr/bin/wl-copy":
				clipboardText = req.stdin
				return linuxCommandResult{}, nil
			case "/usr/bin/wl-paste":
				return linuxCommandResult{stdout: []byte(clipboardText)}, nil
			case "/usr/bin/gio":
				if len(req.args) != 2 || req.args[0] != "open" {
					return linuxCommandResult{}, errors.New("expected gio open with one URL")
				}
				openedURLs = append(openedURLs, req.args[1])
				return linuxCommandResult{}, nil
			default:
				return linuxCommandResult{}, errors.New("unexpected binary")
			}
		},
	})
	h.refresh()
	t.Cleanup(func() {
		if err := h.w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	initial, _ := h.w.controller.State(0)

	h.typeInto("pane0-field-body", "linux gpu draft")
	h.press("pane0-do-copy")
	h.w.serviceWorkers.Wait()
	h.refresh()
	if h.status() != "Copied to the clipboard." || len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("copy failed: status=%q calls=%+v", h.status(), f.Calls)
	}

	h.press("pane0-do-read")
	h.w.serviceWorkers.Wait()
	h.refresh()
	if h.status() != "Read text from the clipboard." || len(f.Calls) != 2 ||
		f.Calls[1].Outcome.Clipboard == nil || f.Calls[1].Outcome.Clipboard.Text != "linux gpu draft" {
		t.Fatalf("read failed: status=%q calls=%+v", h.status(), f.Calls)
	}

	h.typeInto("pane0-field-body", "")
	h.press("pane0-do-copy")
	h.w.serviceWorkers.Wait()
	h.refresh()
	if h.status() != "Clipboard cleared." || len(f.Calls) != 3 {
		t.Fatalf("clear failed: status=%q calls=%+v", h.status(), f.Calls)
	}

	h.typeInto("pane0-field-url", "file:///etc/passwd")
	h.press("pane0-do-open")
	h.w.serviceWorkers.Wait()
	h.refresh()
	if len(openedURLs) != 0 || len(f.Calls) != 3 {
		t.Fatalf("invalid URL reached host or continuation: urls=%v calls=%+v", openedURLs, f.Calls)
	}

	const validURL = "https://example.org/linux-gpu?ok=1#top"
	h.typeInto("pane0-field-url", validURL)
	h.press("pane0-do-open")
	h.w.serviceWorkers.Wait()
	h.refresh()
	if !slices.Equal(openedURLs, []string{validURL}) || h.status() != "Link handed to the system." || len(f.Calls) != 4 || f.Calls[3].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("open-url failed: urls=%v status=%q calls=%+v", openedURLs, h.status(), f.Calls)
	}

	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance || state.Values["url"] != validURL || state.Values["body"] != "" {
		t.Fatalf("editor state changed unexpectedly: %+v", state)
	}
}

func TestLinuxCommandHelperProcess(t *testing.T) {
	switch os.Getenv("GOFASTR_LINUX_CMD_HELPER") {
	case "bounded":
		_, _ = os.Stdout.WriteString("helper-ok")
		os.Exit(0)
	case "overflow":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("A"), sharing.MaxTextBytes+128))
		os.Exit(0)
	}
}

func TestExecLinuxCommandDeadlineWithInheritedStdout(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("shell helper unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = execLinuxCommand(ctx, linuxCommandRequest{
		path: sh, args: []string{"-c", "sleep 4 & printf 'partial'"},
		env: []string{"PATH=" + os.Getenv("PATH")}, maxStdout: 1024,
	})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("inherited stdout did not stop at the deadline: %v after %v", err, time.Since(start))
	}
}

func TestLinuxOpenURLCompletesWhileHandlerIsRunning(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux GIO desktop-entry dispatch")
	}
	gio, err := exec.LookPath("gio")
	if err != nil {
		t.Skip("gio unavailable")
	}
	dir := t.TempDir()
	applications := filepath.Join(dir, "applications")
	if err := os.Mkdir(applications, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), mode); err != nil {
			t.Fatal(err)
		}
	}
	const target = "https://example.org/path?one=1&two=2"
	browser := filepath.Join(dir, "browser")
	write(browser, `#!/bin/sh
set -e
trap '[ ! -d "${0%/*}" ] || touch "$0.exited"' EXIT
printf '%s' "$1" > "$0.url"
mv "$0.url" "$0.received"
for i in $(seq 1 400); do
    if [ -e "$0.stop" ] || [ ! -d "${0%/*}" ]; then exit 0; fi
    sleep .05
done
`, 0700)
	t.Cleanup(func() { _ = os.WriteFile(browser+".stop", nil, 0600) })
	write(filepath.Join(applications, "test-browser.desktop"), "[Desktop Entry]\nType=Application\n"+
		"Name=Test Browser\nExec="+strconv.Quote(browser)+" %u\nMimeType=x-scheme-handler/https;\n", 0600)
	write(filepath.Join(dir, "mimeapps.list"), "[Default Applications]\nx-scheme-handler/https=test-browser.desktop;\n", 0600)

	ctx, cancel := context.WithTimeout(t.Context(), 3*linuxOpenURLServiceTimeout)
	defer cancel()
	waitForFile := func(path string) []byte {
		t.Helper()
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			payload, err := os.ReadFile(path)
			if err == nil {
				return payload
			}
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", filepath.Base(path), ctx.Err())
			case <-poll.C:
			}
		}
	}
	results := make(chan nativeui.ServiceResult, 2)
	services := newLinuxDesktopServices(ctx, func(fn func()) { fn() }, nil, linuxServiceHost{
		getenv: fakeLinuxGetenv(map[string]string{"DISPLAY": ":99", "PATH": "/usr/bin:/bin", "HOME": dir,
			"XDG_CONFIG_HOME": dir, "XDG_CONFIG_DIRS": dir, "XDG_DATA_HOME": dir, "XDG_DATA_DIRS": dir}),
		lookPath:   func(string) (string, error) { return gio, nil },
		foreground: func() bool { return true },
		run:        execLinuxCommand,
	})
	services.OpenURLAsync(ctx, target, func(result nativeui.ServiceResult) { results <- result })
	select {
	case result := <-results:
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("gio did not report dispatch while the handler was running: %s", result.Status)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := string(waitForFile(browser + ".received")); got != target {
		t.Fatalf("default handler received %q, want %q", got, target)
	}
	select {
	case result := <-results:
		t.Fatalf("URL handoff reported a second result: %+v", result)
	case <-time.After(linuxOpenURLServiceTimeout):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Stat(browser + ".exited"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("test handler did not stay open past the dispatch deadline: stat error %v", err)
	}
	write(browser+".stop", "", 0600)
	waitForFile(browser + ".exited")
}
