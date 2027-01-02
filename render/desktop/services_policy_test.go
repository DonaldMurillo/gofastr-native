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

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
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

func runLinuxAsync(t *testing.T, env map[string]string, tools []string, host linuxServiceHost, call func(nativeframe.DesktopServices, func(nativeui.ServiceResult))) nativeui.ServiceResult {
	t.Helper()
	var workers sync.WaitGroup
	var got nativeui.ServiceResult
	done := make(chan struct{})
	if host.getenv == nil {
		host.getenv = fakeLinuxGetenv(env)
	}
	if host.lookPath == nil {
		host.lookPath = fakeLinuxLookPath(tools...)
	}
	if host.foreground == nil {
		host.foreground = func() bool { return true }
	}
	svc := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, &workers, host)
	call(svc, func(res nativeui.ServiceResult) { got = res; close(done) })
	<-done
	workers.Wait()
	return got
}

func newLinuxServicesHarness(t *testing.T, onHello func(*nativeui.Hello)) (*framefixture.Services, *screensHarness) {
	t.Helper()
	f := framefixture.NewServices(t)
	cmd := f.Command
	if onHello != nil {
		cmd = func(payload string) (string, error) {
			var c nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &c))
			if c.Kind == "hello" {
				onHello(c.Hello)
			}
			return f.Command(payload)
		}
	}
	app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: cmd}
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	return f, h
}

func TestDiscoverLinuxServiceTools(t *testing.T) {
	wlRead, wlWrite := []string{"--no-newline", "--type", "text/plain;charset=utf-8"}, []string{"--type", "text/plain;charset=utf-8"}
	xcRead, xcWrite := []string{"-selection", "clipboard", "-out"}, []string{"-selection", "clipboard", "-in"}
	xsRead, xsWrite := []string{"--clipboard", "--output"}, []string{"--clipboard", "--input"}
	for _, tc := range []struct {
		name                                  string
		env                                   map[string]string
		installed                             []string
		wantReadPath, wantWritePath, wantOpen string
		wantReadArgs, wantWriteArgs, openArgs []string
	}{
		{"wayland prefers wl-clipboard and resolves gio", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"}, "/usr/bin/wl-paste", "/usr/bin/wl-copy", "/usr/bin/gio", wlRead, wlWrite, nil},
		{"wayland read-only advertises only read", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-paste"}, "/usr/bin/wl-paste", "", "", wlRead, nil, nil},
		{"wayland write-only advertises only write", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-copy"}, "", "/usr/bin/wl-copy", "", nil, wlWrite, nil},
		{"wayland falls back to xclip over XWayland when wl-clipboard is absent", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, []string{"xclip", "gio"}, "/usr/bin/xclip", "/usr/bin/xclip", "/usr/bin/gio", xcRead, xcWrite, nil},
		{"x11 ignores wl-clipboard and prefers xclip over xsel", map[string]string{"DISPLAY": ":0"}, []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"}, "/usr/bin/xclip", "/usr/bin/xclip", "/usr/bin/gio", xcRead, xcWrite, nil},
		{"x11 uses xsel when xclip is absent", map[string]string{"DISPLAY": ":0"}, []string{"xsel"}, "/usr/bin/xsel", "/usr/bin/xsel", "", xsRead, xsWrite, nil},
		{"headless advertises nothing even when tools are installed", map[string]string{}, []string{"wl-copy", "wl-paste", "xclip", "xsel", "gio"}, "", "", "", nil, nil, nil},
		{"display without tools advertises nothing", map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, nil, "", "", "", nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := discoverLinuxServiceTools(fakeLinuxGetenv(tc.env), fakeLinuxLookPath(tc.installed...))
			mustErrIf(t, tools.clipboardRead.path != tc.wantReadPath || !slices.Equal(tools.clipboardRead.args, tc.wantReadArgs) ||
				tools.clipboardWrite.path != tc.wantWritePath || !slices.Equal(tools.clipboardWrite.args, tc.wantWriteArgs) ||
				tools.openURL.path != tc.wantOpen || !slices.Equal(tools.openURL.args, tc.openArgs),
				"tools = %+v", tools)
			services := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv: fakeLinuxGetenv(tc.env), lookPath: fakeLinuxLookPath(tc.installed...), foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					return linuxCommandResult{}, nil
				},
			})
			mustErrIf(t, (services.ReadClipboardAsync != nil) != (tc.wantReadPath != "") || (services.WriteClipboardAsync != nil) != (tc.wantWritePath != "") ||
				(services.OpenURLAsync != nil) != (tc.wantOpen != ""),
				"installed mismatch: read=%v write=%v open=%v", services.ReadClipboardAsync != nil, services.WriteClipboardAsync != nil, services.OpenURLAsync != nil)
		})
	}
	if got := newLinuxDesktopServices(t.Context(), nil, nil, linuxServiceHost{
		getenv: fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0"}), lookPath: fakeLinuxLookPath("wl-copy", "wl-paste", "gio"),
		foreground: func() bool { return true },
		run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
			return linuxCommandResult{}, nil
		},
	}); got.ReadClipboardAsync != nil || got.WriteClipboardAsync != nil || got.OpenURLAsync != nil {
		t.Fatal("nil post callback must not install async Linux services")
	}
}

func TestLinuxServiceAdvertisementMatchesDiscoveredTools(t *testing.T) {
	for _, tc := range []struct {
		name             string
		env              map[string]string
		installed        []string
		wantClipboardCap nativeui.Support
		wantClipboardOps []string
		wantOpenURLCap   nativeui.Support
		wantOpenURLOps   []string
	}{
		{"wayland full", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-copy", "wl-paste", "gio"}, nativeui.SupportAvailable, []string{sharing.ClipboardRead, sharing.ClipboardWrite}, nativeui.SupportAvailable, []string{links.OpenOperation}},
		{"wayland write only", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-copy"}, nativeui.SupportAvailable, []string{sharing.ClipboardWrite}, "", nil},
		{"wayland read only", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, []string{"wl-paste"}, nativeui.SupportAvailable, []string{sharing.ClipboardRead}, "", nil},
		{"open-url only", map[string]string{"DISPLAY": ":0"}, []string{"gio"}, "", nil, nativeui.SupportAvailable, []string{links.OpenOperation}},
		{"headless none", map[string]string{}, []string{"wl-copy", "wl-paste", "xclip", "gio"}, "", nil, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hello *nativeui.Hello
			_, h := newLinuxServicesHarness(t, func(he *nativeui.Hello) { hello = he })
			h.w.services = newLinuxDesktopServices(t.Context(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
				getenv: fakeLinuxGetenv(tc.env), lookPath: fakeLinuxLookPath(tc.installed...), foreground: func() bool { return true },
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
			mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityClipboard] != tc.wantClipboardCap ||
				!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], tc.wantClipboardOps) || hello.Capabilities[nativeui.CapabilityOpenURL] != tc.wantOpenURLCap ||
				!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], tc.wantOpenURLOps),
				"unexpected hello: %+v", hello)
		})
	}
}

func TestLinuxServiceEnvSanitization(t *testing.T) {
	ambient := map[string]string{
		"PATH": "/usr/bin:/bin", "HOME": "/home/example", "DISPLAY": ":0", "XAUTHORITY": "/run/user/1000/Xauthority",
		"WAYLAND_DISPLAY": "wayland-0", "XDG_RUNTIME_DIR": "/run/user/1000", "XDG_CONFIG_HOME": "/home/example/.config",
		"XDG_CONFIG_DIRS": "/etc/xdg", "XDG_DATA_HOME": "/home/example/.local/share", "XDG_DATA_DIRS": "/usr/share",
		"XDG_CURRENT_DESKTOP": "GNOME", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/1000/bus",
		"LANG": "en_US.ISO-8859-1", "LC_ALL": "C", "LC_CTYPE": "POSIX", "LD_PRELOAD": "/tmp/inject.so", "API_SECRET": "top-secret-token",
	}
	want := []string{
		"PATH=/usr/bin:/bin", "HOME=/home/example", "DISPLAY=:0", "XAUTHORITY=/run/user/1000/Xauthority",
		"WAYLAND_DISPLAY=wayland-0", "XDG_RUNTIME_DIR=/run/user/1000", "XDG_CONFIG_HOME=/home/example/.config",
		"XDG_CONFIG_DIRS=/etc/xdg", "XDG_DATA_HOME=/home/example/.local/share", "XDG_DATA_DIRS=/usr/share",
		"XDG_CURRENT_DESKTOP=GNOME", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
	}
	if env := linuxServiceEnv(fakeLinuxGetenv(ambient)); !slices.Equal(env, want) {
		t.Fatalf("linuxServiceEnv = %v, want %v", env, want)
	}
	if empty := linuxServiceEnv(fakeLinuxGetenv(map[string]string{"LANG": "C", "SECRET": "x"})); empty == nil || len(empty) != 0 {
		t.Fatalf("empty sanitized env = %#v, want non-nil empty slice", empty)
	}
}

func TestLinuxClipboardReadPolicyAndBounds(t *testing.T) {
	env := map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin", "LANG": "C", "LC_ALL": "C", "LC_CTYPE": "C", "SECRET": "do-not-pass"}
	read := func(svc nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
		svc.ReadClipboardAsync(t.Context(), cb)
	}
	t.Run("success and sanitized environment", func(t *testing.T) {
		var captured linuxCommandRequest
		got := runLinuxAsync(t, env, []string{"wl-paste"}, linuxServiceHost{
			run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
				captured = req
				return linuxCommandResult{stdout: []byte("hello UTF-8 ✓")}, nil
			},
		}, read)
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != "hello UTF-8 ✓" || got.Message != "Read text from the clipboard.",
			"unexpected read outcome: %+v", got)
		mustErrIf(t, captured.path != "/usr/bin/wl-paste" || captured.maxStdout != sharing.MaxTextBytes, "unexpected command request: %+v", captured)
		for _, entry := range captured.env {
			mustErrIf(t, strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "LC_ALL=") || strings.HasPrefix(entry, "LC_CTYPE=") || strings.HasPrefix(entry, "SECRET="),
				"unsanitized env variable leaked to helper: %q", entry)
		}
	})
	t.Run("empty clipboard text", func(t *testing.T) {
		got := runLinuxAsync(t, env, []string{"wl-paste"}, linuxServiceHost{
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{}, nil
			},
		}, read)
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Clipboard == nil || got.Clipboard.Text != "" || got.Message != "The clipboard text is empty.",
			"unexpected empty read outcome: %+v", got)
	})
	t.Run("exact 64 KiB boundary succeeds", func(t *testing.T) {
		exact := strings.Repeat("a", sharing.MaxTextBytes)
		got := runLinuxAsync(t, env, []string{"wl-paste"}, linuxServiceHost{
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{stdout: []byte(exact)}, nil
			},
		}, read)
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Clipboard == nil || len(got.Clipboard.Text) != sharing.MaxTextBytes,
			"64 KiB read failed: status=%s errMsg=%q", got.Status, got.Message)
	})
	secret := "SUPER_SECRET_CLIPBOARD_TOKEN"
	for _, tc := range []struct {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runLinuxAsync(t, env, []string{"wl-paste"}, linuxServiceHost{
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) { return tc.res, tc.err },
			}, read)
			if got.Status != nativeui.EffectFailed || got.Clipboard != nil || got.Message != tc.msg || strings.Contains(got.Message, secret) {
				t.Fatalf("unexpected outcome: %+v, want failed with %q", got, tc.msg)
			}
		})
	}
	t.Run("not foreground at start does not spawn runner", func(t *testing.T) {
		var runs atomic.Int32
		var got nativeui.ServiceResult
		svc := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("wl-paste"), foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{stdout: []byte(secret)}, nil
			},
		})
		svc.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) { got = res })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
			t.Fatalf("background read ran=%d outcome=%+v", runs.Load(), got)
		}
	})
	for _, tc := range []struct {
		name      string
		loseFG    bool
		cancelReq bool
	}{
		{"foreground lost before delivery discards clipboard text", true, false},
		{"cancelled before delivery discards clipboard text", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fg atomic.Bool
			fg.Store(true)
			reqCtx, cancelReq := context.WithCancel(t.Context())
			defer cancelReq()
			var workers sync.WaitGroup
			posted := make(chan func(), 1)
			var got nativeui.ServiceResult
			svc := newLinuxDesktopServices(t.Context(), func(fn func()) { posted <- fn }, &workers, linuxServiceHost{
				getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("wl-paste"), foreground: fg.Load,
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					return linuxCommandResult{stdout: []byte(secret)}, nil
				},
			})
			svc.ReadClipboardAsync(reqCtx, func(res nativeui.ServiceResult) { got = res })
			deliver := <-posted
			workers.Wait()
			if tc.loseFG {
				fg.Store(false)
			}
			if tc.cancelReq {
				cancelReq()
			}
			deliver()
			mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Clipboard != nil || strings.Contains(got.Message, secret), "clipboard text was not suppressed: %+v", got)
		})
	}
}

func TestLinuxClipboardWriteAndOpenURLPolicy(t *testing.T) {
	env := map[string]string{"DISPLAY": ":0", "PATH": "/usr/bin", "LANG": "C", "SECRET": "do-not-pass"}
	t.Run("clipboard write valid, clear, invalid, background, and runner error", func(t *testing.T) {
		secret := "PRIVATE_CLIPBOARD_WRITE_SECRET"
		var captured linuxCommandRequest
		runCapture := func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
			captured = req
			return linuxCommandResult{}, nil
		}
		got := runLinuxAsync(t, env, []string{"xclip"}, linuxServiceHost{run: runCapture}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.WriteClipboardAsync(t.Context(), secret, cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Message != "Copied to the clipboard." || strings.Contains(got.Message, secret) ||
			captured.path != "/usr/bin/xclip" || captured.stdin != secret || captured.maxStdout != 0,
			"unexpected write: got=%+v captured=%+v", got, captured)
		got = runLinuxAsync(t, env, []string{"xclip"}, linuxServiceHost{run: runCapture}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.WriteClipboardAsync(t.Context(), "", cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Message != "Clipboard cleared." || captured.stdin != "", "unexpected clear outcome: %+v", got)
		for _, bad := range []string{strings.Repeat("a", sharing.MaxTextBytes+1), secret + "\x00bad", secret + "\xff"} {
			var runs atomic.Int32
			s := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("xclip"), foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					runs.Add(1)
					return linuxCommandResult{}, nil
				},
			})
			var res nativeui.ServiceResult
			s.WriteClipboardAsync(t.Context(), bad, func(r nativeui.ServiceResult) { res = r })
			if runs.Load() != 0 || res.Status != nativeui.EffectFailed || strings.Contains(res.Message, secret) {
				t.Fatalf("invalid write not rejected: runs=%d res=%+v", runs.Load(), res)
			}
		}
		var runs atomic.Int32
		bg := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("xclip"), foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{}, nil
			},
		})
		bg.WriteClipboardAsync(t.Context(), "ok", func(r nativeui.ServiceResult) { got = r })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled {
			t.Fatalf("background write ran=%d outcome=%+v", runs.Load(), got)
		}
		got = runLinuxAsync(t, env, []string{"xclip"}, linuxServiceHost{
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{}, errors.New("xclip error: " + secret)
			},
		}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.WriteClipboardAsync(t.Context(), secret, cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectFailed || got.Message != msgLinuxClipboardWriteFailed || strings.Contains(got.Message, secret),
			"runner error leaked or wrong status: %+v", got)
	})
	t.Run("open-url validates HTTP(S), enforces -- separator, checks foreground, bounds timeout, and avoids URL leakage", func(t *testing.T) {
		const validURL = "https://example.org/help?token=SECRET_URL_TOKEN#topic"
		var captured linuxCommandRequest
		got := runLinuxAsync(t, env, []string{"gio"}, linuxServiceHost{
			run: func(_ context.Context, req linuxCommandRequest) (linuxCommandResult, error) {
				captured = req
				return linuxCommandResult{}, nil
			},
		}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.OpenURLAsync(t.Context(), validURL, cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectCompleted || got.Message != msgLinuxOpenURLCompleted ||
			captured.path != "/usr/bin/gio" || !slices.Equal(captured.args, []string{"open", validURL}),
			"unexpected open-url: got=%+v captured=%+v", got, captured)
		for _, entry := range captured.env {
			mustErrIf(t, strings.HasPrefix(entry, "LANG=") || strings.HasPrefix(entry, "SECRET="), "unsanitized env leaked to gio: %q", entry)
		}
		for _, badURL := range []string{
			"file:///etc/passwd", "javascript:alert(1)", "ftp://example.org/file",
			"https://user:pass@example.org/", "--help", "https://example.org/" + strings.Repeat("a", 2050),
		} {
			var runs atomic.Int32
			s := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
				getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("gio"), foreground: func() bool { return true },
				run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
					runs.Add(1)
					return linuxCommandResult{}, nil
				},
			})
			var res nativeui.ServiceResult
			s.OpenURLAsync(t.Context(), badURL, func(r nativeui.ServiceResult) { res = r })
			if runs.Load() != 0 || res.Status != nativeui.EffectFailed || strings.Contains(res.Message, badURL) {
				t.Fatalf("invalid URL %q not rejected: runs=%d res=%+v", badURL, runs.Load(), res)
			}
		}
		var runs atomic.Int32
		bg := newLinuxDesktopServices(t.Context(), func(fn func()) { fn() }, nil, linuxServiceHost{
			getenv: fakeLinuxGetenv(env), lookPath: fakeLinuxLookPath("gio"), foreground: func() bool { return false },
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				runs.Add(1)
				return linuxCommandResult{}, nil
			},
		})
		bg.OpenURLAsync(t.Context(), validURL, func(r nativeui.ServiceResult) { got = r })
		if runs.Load() != 0 || got.Status != nativeui.EffectCancelled || strings.Contains(got.Message, validURL) {
			t.Fatalf("background open-url ran=%d outcome=%+v", runs.Load(), got)
		}
		got = runLinuxAsync(t, env, []string{"gio"}, linuxServiceHost{
			run: func(context.Context, linuxCommandRequest) (linuxCommandResult, error) {
				return linuxCommandResult{}, errors.New("failed to launch " + validURL)
			},
		}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.OpenURLAsync(t.Context(), validURL, cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectFailed || got.Message != msgLinuxOpenURLFailed || strings.Contains(got.Message, validURL) || strings.Contains(got.Message, "SECRET_URL_TOKEN"),
			"open-url error leaked URL or wrong status: %+v", got)
		got = runLinuxAsync(t, env, []string{"gio"}, linuxServiceHost{
			openURLTimeout: 25 * time.Millisecond,
			run: func(ctx context.Context, _ linuxCommandRequest) (linuxCommandResult, error) {
				<-ctx.Done()
				return linuxCommandResult{}, ctx.Err()
			},
		}, func(s nativeframe.DesktopServices, cb func(nativeui.ServiceResult)) {
			s.OpenURLAsync(t.Context(), validURL, cb)
		})
		mustErrIf(t, got.Status != nativeui.EffectFailed || got.Message != msgLinuxOpenURLFailed, "open-url timeout outcome = %+v, want failed", got)
	})
}

func TestLinuxServicesRunWindowCancelsAndWaitsForWorkers(t *testing.T) {
	f, h := newLinuxServicesHarness(t, nil)
	w := h.w
	started, cancelled, allowWorkerExit := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var workerFinished atomic.Bool
	host := linuxServiceHost{
		getenv:   fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
		lookPath: fakeLinuxLookPath("wl-paste", "wl-copy", "gio"), foreground: func() bool { return true },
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
			if err := s.set(view().Content); err != nil {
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
			return nil
		})
	}()
	select {
	case err := <-runDone:
		close(allowWorkerExit)
		t.Fatalf("runWindow exited early before worker was cancelled: %v", err)
	case <-cancelled:
	case <-time.After(2 * time.Second):
		close(allowWorkerExit)
		t.Fatal("closing the window did not cancel the in-flight service context")
	}
	select {
	case err := <-runDone:
		t.Fatalf("runWindow returned before serviceWorkers.Wait() finished (err=%v, workerFinished=%v)", err, workerFinished.Load())
	case <-time.After(50 * time.Millisecond):
	}
	close(allowWorkerExit)
	mustErrf(t, awaitPortalChan(t, runDone, 2*time.Second, "runWindow did not finish after worker exited"), "runWindow returned error")
	if !workerFinished.Load() || len(f.Calls) != 0 {
		t.Fatalf("cleanup/cancellation mismatch: workerFinished=%v calls=%+v", workerFinished.Load(), f.Calls)
	}
}

func TestLinuxServicesControllerShutdownCancelsInFlightRequest(t *testing.T) {
	for _, action := range []struct{ name, button, url string }{
		{"clipboard-read", "pane0-do-read", ""},
		{"open-url", "pane0-do-open", "https://example.org/docs"},
	} {
		t.Run(action.name, func(t *testing.T) {
			f, h := newLinuxServicesHarness(t, nil)
			started, cancelled := make(chan struct{}), make(chan struct{})
			h.w.services = newLinuxDesktopServices(context.Background(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
				getenv:   fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
				lookPath: fakeLinuxLookPath("wl-paste", "wl-copy", "gio"), foreground: func() bool { return true },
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
			mustErrf(t, h.w.controller.Shutdown(), "Controller.Shutdown returned error")
			awaitPortalChan(t, cancelled, 2*time.Second, "Controller.Shutdown did not cancel the in-flight service context")
			h.w.serviceWorkers.Wait()
			h.w.drain()
			mustErrIf(t, len(f.Calls) != 0, "late callback after Controller.Shutdown invoked continuation: %+v", f.Calls)
		})
	}
}

func TestExecLinuxCommandBoundsStdoutAndSanitizesEnv(t *testing.T) {
	if os.Getenv("GOFASTR_LINUX_CMD_HELPER") != "" {
		return
	}
	exe, err := os.Executable()
	mustErr(t, err)
	for _, tc := range []struct {
		name, mode string
		wantTrunc  bool
		wantLen    int
		wantText   string
	}{
		{"bounded stdout under limit", "bounded", false, len("helper-ok"), "helper-ok"},
		{"stdout over 64 KiB sets truncated", "overflow", true, sharing.MaxTextBytes, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := execLinuxCommand(t.Context(), linuxCommandRequest{
				path: exe, args: []string{"-test.run=^TestLinuxCommandHelperProcess$"},
				env: []string{"GOFASTR_LINUX_CMD_HELPER=" + tc.mode}, maxStdout: sharing.MaxTextBytes,
			})
			if err != nil {
				t.Fatalf("execLinuxCommand %s failed: %v", tc.mode, err)
			}
			if res.truncated != tc.wantTrunc || len(res.stdout) != tc.wantLen || (tc.wantText != "" && string(res.stdout) != tc.wantText) {
				t.Fatalf("unexpected result: truncated=%v len=%d stdout=%q", res.truncated, len(res.stdout), string(res.stdout))
			}
		})
	}
}

func TestLinuxServicesScreenRoundTrip(t *testing.T) {
	f, h := newLinuxServicesHarness(t, nil)
	var mu sync.Mutex
	var clipboardText string
	var openedURLs []string
	h.w.services = newLinuxDesktopServices(t.Context(), h.w.post, &h.w.serviceWorkers, linuxServiceHost{
		getenv:   fakeLinuxGetenv(map[string]string{"WAYLAND_DISPLAY": "wayland-0", "PATH": "/usr/bin"}),
		lookPath: fakeLinuxLookPath("wl-paste", "wl-copy", "gio"), foreground: func() bool { return true },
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
	pressWait := func(id string) { h.press(id); h.w.serviceWorkers.Wait(); h.refresh() }
	h.typeInto("pane0-field-body", "linux gpu draft")
	pressWait("pane0-do-copy")
	if h.status() != "Copied to the clipboard." || len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("copy failed: status=%q calls=%+v", h.status(), f.Calls)
	}
	pressWait("pane0-do-read")
	if h.status() != "Read text from the clipboard." || len(f.Calls) != 2 || f.Calls[1].Outcome.Clipboard == nil || f.Calls[1].Outcome.Clipboard.Text != "linux gpu draft" {
		t.Fatalf("read failed: status=%q calls=%+v", h.status(), f.Calls)
	}
	h.typeInto("pane0-field-body", "")
	pressWait("pane0-do-copy")
	if h.status() != "Clipboard cleared." || len(f.Calls) != 3 {
		t.Fatalf("clear failed: status=%q calls=%+v", h.status(), f.Calls)
	}
	h.typeInto("pane0-field-url", "file:///etc/passwd")
	pressWait("pane0-do-open")
	if len(openedURLs) != 0 || len(f.Calls) != 3 {
		t.Fatalf("invalid URL reached host or continuation: urls=%v calls=%+v", openedURLs, f.Calls)
	}
	const validURL = "https://example.org/linux-gpu?ok=1#top"
	h.typeInto("pane0-field-url", validURL)
	pressWait("pane0-do-open")
	if !slices.Equal(openedURLs, []string{validURL}) || h.status() != "Link handed to the system." || len(f.Calls) != 4 || f.Calls[3].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("open-url failed: urls=%v status=%q calls=%+v", openedURLs, h.status(), f.Calls)
	}
	if state, _ := h.w.controller.State(0); !state.Dirty || state.Instance != initial.Instance || state.Values["url"] != validURL || state.Values["body"] != "" {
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
	_, err = execLinuxCommand(ctx, linuxCommandRequest{path: sh, args: []string{"-c", "sleep 4 & printf 'partial'"}, env: []string{"PATH=" + os.Getenv("PATH")}, maxStdout: 1024})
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
	mustErr(t, os.Mkdir(applications, 0700))
	write := func(path, contents string, mode os.FileMode) {
		t.Helper()
		mustErr(t, os.WriteFile(path, []byte(contents), mode))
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
	write(filepath.Join(applications, "test-browser.desktop"), "[Desktop Entry]\nType=Application\nName=Test Browser\nExec="+strconv.Quote(browser)+" %u\nMimeType=x-scheme-handler/https;\n", 0600)
	write(filepath.Join(dir, "mimeapps.list"), "[Default Applications]\nx-scheme-handler/https=test-browser.desktop;\n", 0600)
	ctx, cancel := context.WithTimeout(t.Context(), 3*linuxOpenURLServiceTimeout)
	defer cancel()
	waitForFile := func(path string) []byte {
		t.Helper()
		poll := time.NewTicker(10 * time.Millisecond)
		defer poll.Stop()
		for {
			if payload, err := os.ReadFile(path); err == nil {
				return payload
			} else if !errors.Is(err, os.ErrNotExist) {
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
		lookPath: func(string) (string, error) { return gio, nil }, foreground: func() bool { return true }, run: execLinuxCommand,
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

func TestMacServiceClipboardWritePolicy(t *testing.T) {
	t.Run("write and clear", func(t *testing.T) {
		var writes []string
		svc := (macServiceHost{
			isForeground: func() bool { return true },
			writeText:    func(_ context.Context, text string) error { writes = append(writes, text); return nil },
		}).services()
		exact := strings.Repeat("é", sharing.MaxTextBytes/2)
		for _, tc := range []struct{ name, text, message string }{
			{"unicode", "\ufeff雪 🖇\nhello", "Copied to the clipboard."},
			{"exact limit", exact, "Copied to the clipboard."},
			{"clear", "", "Clipboard cleared."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { svc.WriteClipboardAsync(context.Background(), tc.text, done) })
				if got.Status != nativeui.EffectCompleted || got.Message != tc.message || got.Clipboard != nil || writes[len(writes)-1] != tc.text {
					t.Fatalf("got %+v, wrote %q, want %q / %q", got, writes[len(writes)-1], tc.text, tc.message)
				}
			})
		}
	})
	t.Run("invalid text rejected without foreground or runner", func(t *testing.T) {
		fgCalls, runCalls := 0, 0
		svc := (macServiceHost{
			isForeground: func() bool { fgCalls++; return true },
			writeText:    func(context.Context, string) error { runCalls++; return nil },
		}).services()
		for _, tc := range []struct{ name, text string }{
			{"oversized", strings.Repeat("a", sharing.MaxTextBytes+1)},
			{"nul", "secret-token\x00value"},
			{"invalid utf8", "secret-token\xff\xfe"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { svc.WriteClipboardAsync(context.Background(), tc.text, done) })
				if got.Status != nativeui.EffectFailed || got.Clipboard != nil || strings.Contains(got.Message, "secret-token") {
					t.Fatalf("invalid write %s: got %+v", tc.name, got)
				}
			})
		}
		mustErrIf(t, fgCalls != 0 || runCalls != 0, "invalid writes touched foreground (%d) or runner (%d)", fgCalls, runCalls)
	})
	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{isForeground: func() bool { return false }, writeText: func(context.Context, string) error { runCalls++; return nil }}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().WriteClipboardAsync(context.Background(), "hello", done)
		})
		mustErrIf(t, got.Status != nativeui.EffectDenied || got.Clipboard != nil || runCalls != 0, "background write: got %+v, runCalls=%d", got, runCalls)
	})
	t.Run("runner error redacted", func(t *testing.T) {
		host := macServiceHost{
			isForeground: func() bool { return true },
			writeText:    func(context.Context, string) error { return errors.New("pasteboard write failed: raw-secret-payload") },
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().WriteClipboardAsync(context.Background(), "raw-secret-payload", done)
		})
		mustErrIf(t, got.Status != nativeui.EffectFailed || got.Clipboard != nil || got.Message != "Could not write to the clipboard." || strings.Contains(got.Message, "raw-secret-payload"),
			"write error: got %+v", got)
	})
}

func TestMacServiceClipboardReadPolicy(t *testing.T) {
	t.Run("valid and empty reads", func(t *testing.T) {
		var data []byte
		svc := (macServiceHost{
			isForeground: func() bool { return true },
			readText:     func(context.Context) ([]byte, error) { return data, nil },
		}).services()
		exact := strings.Repeat("é", sharing.MaxTextBytes/2)
		for _, tc := range []struct {
			name    string
			stdout  []byte
			want    string
			message string
		}{
			{"unicode", []byte("\ufeff雪 🖇\nhello"), "\ufeff雪 🖇\nhello", "Read text from the clipboard."},
			{"exact limit", []byte(exact), exact, "Read text from the clipboard."},
			{"empty", nil, "", "The clipboard text is empty."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				data = tc.stdout
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { svc.ReadClipboardAsync(context.Background(), done) })
				if got.Status != nativeui.EffectCompleted || got.Message != tc.message || got.Clipboard == nil || got.Clipboard.Text != tc.want {
					t.Fatalf("got %+v, want %q / %q", got, tc.want, tc.message)
				}
			})
		}
	})
	t.Run("invalid oversized and error reads return failed without payload", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			data []byte
			err  error
		}{
			{"truncated", nil, errMacClipboardTooLarge},
			{"oversized bytes", []byte(strings.Repeat("a", sharing.MaxTextBytes+1)), nil},
			{"nul byte", []byte("secret-clip\x00tail"), nil},
			{"invalid utf8", []byte("secret-clip\xff\xfe"), nil},
			{"command error", nil, errors.New("pasteboard read failed: secret-clip")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				host := macServiceHost{isForeground: func() bool { return true }, readText: func(context.Context) ([]byte, error) { return tc.data, tc.err }}
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
					host.services().ReadClipboardAsync(context.Background(), done)
				})
				if got.Status != nativeui.EffectFailed || got.Clipboard != nil || strings.Contains(got.Message, "secret-clip") {
					t.Fatalf("%s: got %+v", tc.name, got)
				}
			})
		}
	})
	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{isForeground: func() bool { return false }, readText: func(context.Context) ([]byte, error) { runCalls++; return []byte("never"), nil }}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().ReadClipboardAsync(context.Background(), done)
		})
		mustErrIf(t, got.Status != nativeui.EffectDenied || got.Clipboard != nil || runCalls != 0, "background read: got %+v, runCalls=%d", got, runCalls)
	})
	t.Run("focus loss before delivery cancels without payload", func(t *testing.T) {
		var fg atomic.Bool
		fg.Store(true)
		posted := make(chan func(), 1)
		host := macServiceHost{
			post: func(fn func()) { posted <- fn }, isForeground: fg.Load,
			readText: func(context.Context) ([]byte, error) { return []byte("sensitive clipboard text"), nil },
		}
		var got nativeui.ServiceResult
		host.services().ReadClipboardAsync(context.Background(), func(res nativeui.ServiceResult) { got = res })
		deliver := <-posted
		fg.Store(false)
		deliver()
		mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Clipboard != nil || strings.Contains(got.Message, "sensitive"), "focus loss during read: got %+v", got)
	})
}

func TestMacServiceOpenURLPolicy(t *testing.T) {
	t.Run("valid urls use double dash separator", func(t *testing.T) {
		var opened [][]string
		svc := (macServiceHost{
			isForeground: func() bool { return true },
			runOpen:      func(_ context.Context, args ...string) error { opened = append(opened, args); return nil },
		}).services()
		for _, target := range []string{"https://example.org/a%20b?q=x%2By#section", "http://example.org:8080/docs", "HTTP://[::1]:8080/", "https://example.org/café"} {
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { svc.OpenURLAsync(context.Background(), target, done) })
			if got.Status != nativeui.EffectCompleted || got.Message != "Link handed to the system." || got.Clipboard != nil || !slices.Equal(opened[len(opened)-1], []string{"--", target}) {
				t.Fatalf("open %q: got %+v args=%q", target, got, opened[len(opened)-1])
			}
		}
	})
	t.Run("invalid urls rejected before foreground or runner", func(t *testing.T) {
		fgCalls, runCalls := 0, 0
		svc := (macServiceHost{
			isForeground: func() bool { fgCalls++; return true },
			runOpen:      func(context.Context, ...string) error { runCalls++; return nil },
		}).services()
		for _, target := range []string{
			"", "-a", "--help", "file:///etc/passwd?token=secret-query", "javascript:alert(1)", "data:text/plain,hello", "mailto:test@example.org",
			"https://user:pass@example.org/path?token=secret-query", "https://example.org:0/?token=secret-query", "https://example.org:/?token=secret-query",
			"https://example.org/a b", "https://example.org/a\nb?token=secret-query", "https://example.org/a\x00b?token=secret-query",
			"https://example.org/a\\b", "https://example.org/?q=%GG", "https:///missing-host", "https://example.org/" + strings.Repeat("x", 2048),
		} {
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { svc.OpenURLAsync(context.Background(), target, done) })
			mustErrIf(t, got.Status != nativeui.EffectFailed || got.Clipboard != nil || strings.Contains(got.Message, "secret-query") || strings.Contains(got.Message, "example.org"),
				"invalid URL %q: got %+v", target, got)
		}
		mustErrIf(t, fgCalls != 0 || runCalls != 0, "invalid URLs touched foreground (%d) or runner (%d)", fgCalls, runCalls)
	})
	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{isForeground: func() bool { return false }, runOpen: func(context.Context, ...string) error { runCalls++; return nil }}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().OpenURLAsync(context.Background(), "https://example.org/help", done)
		})
		mustErrIf(t, got.Status != nativeui.EffectDenied || runCalls != 0, "background open-url: got %+v, runCalls=%d", got, runCalls)
	})
	t.Run("error redacts query params and browser taking focus still completes", func(t *testing.T) {
		const secretURL = "https://example.org/auth?token=super-secret-42"
		host := macServiceHost{isForeground: func() bool { return true }, runOpen: func(context.Context, ...string) error { return errors.New("open failed for " + secretURL) }}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().OpenURLAsync(context.Background(), secretURL, done)
		})
		mustErrIf(t, got.Status != nativeui.EffectFailed || got.Message != "Could not hand off the link." || strings.Contains(got.Message, "super-secret-42") || strings.Contains(got.Message, "example.org"),
			"open error: got %+v", got)
		var fg atomic.Bool
		fg.Store(true)
		posted := make(chan func(), 1)
		host2 := macServiceHost{post: func(fn func()) { posted <- fn }, isForeground: fg.Load, runOpen: func(context.Context, ...string) error { return nil }}
		var outcome nativeui.ServiceResult
		host2.services().OpenURLAsync(context.Background(), secretURL, func(res nativeui.ServiceResult) { outcome = res })
		deliver := <-posted
		fg.Store(false)
		deliver()
		mustErrIf(t, outcome.Status != nativeui.EffectCompleted, "browser activation caused open-url failure: %+v", outcome)
	})
}

func TestMacServiceOffThreadTimeoutAndCancellation(t *testing.T) {
	ops := []struct {
		name  string
		start func(nativeframe.DesktopServices, context.Context, func(nativeui.ServiceResult))
	}{
		{"read", func(s nativeframe.DesktopServices, ctx context.Context, a func(nativeui.ServiceResult)) {
			s.ReadClipboardAsync(ctx, a)
		}},
		{"write", func(s nativeframe.DesktopServices, ctx context.Context, a func(nativeui.ServiceResult)) {
			s.WriteClipboardAsync(ctx, "draft text", a)
		}},
		{"open-url", func(s nativeframe.DesktopServices, ctx context.Context, a func(nativeui.ServiceResult)) {
			s.OpenURLAsync(ctx, "https://example.org/help?token=secret", a)
		}},
	}
	for _, op := range ops {
		t.Run(op.name+"/off-thread and timeout", func(t *testing.T) {
			started, results := make(chan struct{}), make(chan nativeui.ServiceResult, 1)
			var workers sync.WaitGroup
			host := withMacTestWorker(macServiceHost{
				workers: &workers, isForeground: func() bool { return true }, clipboardTimeout: 25 * time.Millisecond, openURLTimeout: 25 * time.Millisecond,
			}, func(ctx context.Context) ([]byte, error) { close(started); <-ctx.Done(); return nil, ctx.Err() })
			op.start(host.services(), context.Background(), func(res nativeui.ServiceResult) { results <- res })
			awaitPortalChan(t, started, time.Second, "worker did not start")
			got := awaitPortalChan(t, results, time.Second, "timeout did not settle")
			mustErrIf(t, got.Status != nativeui.EffectFailed || got.Clipboard != nil || strings.Contains(got.Message, "secret"), "timeout outcome = %+v, want failed without payload", got)
			workers.Wait()
		})
		for _, cancelKind := range []string{"owner loss cancels in-flight work", "window close cancels in-flight work"} {
			t.Run(op.name+"/"+cancelKind, func(t *testing.T) {
				started, results := make(chan struct{}), make(chan nativeui.ServiceResult, 1)
				ctx, cancel := context.WithCancel(context.Background())
				var workers sync.WaitGroup
				host := macServiceHost{workers: &workers, isForeground: func() bool { return true }, clipboardTimeout: 5 * time.Second, openURLTimeout: 5 * time.Second}
				opCtx := context.Background()
				if strings.HasPrefix(cancelKind, "owner") {
					opCtx = ctx
				} else {
					host.windowCtx = ctx
				}
				host = withMacTestWorker(host, func(c context.Context) ([]byte, error) {
					close(started)
					<-c.Done()
					return []byte("must not leak"), c.Err()
				})
				op.start(host.services(), opCtx, func(res nativeui.ServiceResult) { results <- res })
				<-started
				cancel()
				if got := awaitPortalChan(t, results, time.Second, cancelKind+" did not settle"); got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
					t.Fatalf("%s outcome = %+v, want cancelled without payload", cancelKind, got)
				}
				workers.Wait()
			})
		}
		t.Run(op.name+"/pre-cancelled skips runner", func(t *testing.T) {
			runCalls := 0
			opCtx, cancelOp := context.WithCancel(context.Background())
			cancelOp()
			host := withMacTestWorker(macServiceHost{isForeground: func() bool { return true }}, func(context.Context) ([]byte, error) { runCalls++; return nil, nil })
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) { op.start(host.services(), opCtx, done) })
			mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Clipboard != nil || runCalls != 0, "pre-cancelled: got %+v, runCalls=%d", got, runCalls)
		})
		t.Run(op.name+"/cancel before UI delivery drops completion", func(t *testing.T) {
			opCtx, cancelOp := context.WithCancel(context.Background())
			posted := make(chan func(), 1)
			host := withMacTestWorker(macServiceHost{
				post: func(fn func()) { posted <- fn }, isForeground: func() bool { return true },
			}, func(context.Context) ([]byte, error) { return []byte("late clipboard text"), nil })
			var got nativeui.ServiceResult
			op.start(host.services(), opCtx, func(res nativeui.ServiceResult) { got = res })
			deliver := <-posted
			cancelOp()
			deliver()
			mustErrIf(t, got.Status != nativeui.EffectCancelled || got.Clipboard != nil, "late delivery after cancel: got %+v", got)
		})
	}
}

func withMacTestWorker(host macServiceHost, work func(context.Context) ([]byte, error)) macServiceHost {
	host.readText = work
	host.writeText = func(ctx context.Context, _ string) error { _, err := work(ctx); return err }
	host.runOpen = func(ctx context.Context, _ ...string) error { _, err := work(ctx); return err }
	return host
}

func TestMacServiceScreensIntegrationAndNegotiation(t *testing.T) {
	var hello *nativeui.Hello
	f, h := newLinuxServicesHarness(t, func(he *nativeui.Hello) { hello = he })
	var mu sync.Mutex
	var clipboard string
	var opened []string
	var fg atomic.Bool
	fg.Store(true)
	winCtx, cancelWin := context.WithCancel(context.Background())
	defer cancelWin()
	var shared []macShareRequest
	h.w.services = (macServiceHost{
		windowCtx: winCtx, post: h.w.post, workers: &h.w.serviceWorkers, isForeground: fg.Load,
		readText:  func(context.Context) ([]byte, error) { mu.Lock(); defer mu.Unlock(); return []byte(clipboard), nil },
		writeText: func(_ context.Context, text string) error { mu.Lock(); defer mu.Unlock(); clipboard = text; return nil },
		runOpen: func(_ context.Context, args ...string) error {
			mu.Lock()
			defer mu.Unlock()
			opened = append(opened, strings.Join(args, " "))
			return nil
		},
		presentShare: func(req macShareRequest, settle func(nativeui.EffectStatus)) func() {
			mu.Lock()
			shared = append(shared, req)
			mu.Unlock()
			settle(nativeui.EffectCompleted)
			return nil
		},
	}).services()
	drainAsync := func(wantCalls int) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			h.refresh()
			if len(f.Calls) >= wantCalls && !h.w.controller.Busy() {
				return
			}
		}
		t.Fatalf("timed out waiting for %d settled service calls (have %d, busy=%v)", wantCalls, len(f.Calls), h.w.controller.Busy())
	}
	h.refresh()
	mustErrIf(t, hello == nil || hello.Renderer != ScreensRenderer || hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) ||
		hello.Capabilities[nativeui.CapabilitySharing] != nativeui.SupportAvailable || !slices.Equal(hello.Operations[nativeui.CapabilitySharing], []string{sharing.ShareText, sharing.ShareFiles}) ||
		hello.Capabilities[nativeui.CapabilityPrint] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable,
		"unexpected macOS GPU hello: %+v", hello)
	initial, _ := h.w.controller.State(0)
	h.typeInto("pane0-field-body", "macOS GPU draft")
	h.press("pane0-do-copy")
	drainAsync(1)
	if h.status() != "Copied to the clipboard." || f.Calls[0].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("copy failed: status=%q calls=%+v", h.status(), f.Calls)
	}
	h.press("pane0-do-read")
	drainAsync(2)
	if f.Calls[1].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Clipboard == nil ||
		f.Calls[1].Outcome.Clipboard.Text != "macOS GPU draft" || h.status() != "Read text from the clipboard." {
		t.Fatalf("read failed: status=%q outcome=%+v", h.status(), f.Calls[1].Outcome)
	}
	const url = "https://example.org/help?q=a%20b#topic"
	h.typeInto("pane0-field-url", url)
	h.press("pane0-do-open")
	drainAsync(3)
	if f.Calls[2].Outcome.Status != nativeui.EffectCompleted || h.status() != "Link handed to the system." || !slices.Equal(opened, []string{"-- " + url}) {
		t.Fatalf("open-url failed: opened=%q status=%q outcome=%+v", opened, h.status(), f.Calls[2].Outcome)
	}
	h.press("pane0-do-share")
	drainAsync(4)
	if f.Calls[3].Outcome.Status != nativeui.EffectCompleted || len(shared) != 1 || shared[0].text != "macOS GPU draft" {
		t.Fatalf("share failed: shared=%+v outcome=%+v", shared, f.Calls[3].Outcome)
	}
	fg.Store(false)
	h.press("pane0-do-read")
	drainAsync(5)
	if f.Calls[4].Outcome.Status != nativeui.EffectDenied || f.Calls[4].Outcome.Clipboard != nil {
		t.Fatalf("background read was not denied: %+v", f.Calls[4].Outcome)
	}
	if state, _ := h.w.controller.State(0); !state.Dirty || state.Instance != initial.Instance || state.Values["body"] != "macOS GPU draft" || state.Values["url"] != url {
		t.Fatalf("draft did not survive macOS GPU services: %+v", state)
	}
	cancelWin()
	h.w.serviceWorkers.Wait()
	mustErr(t, h.w.controller.Shutdown())
}

func awaitMacService(t *testing.T, start func(func(nativeui.ServiceResult))) nativeui.ServiceResult {
	t.Helper()
	ch := make(chan nativeui.ServiceResult, 1)
	start(func(res nativeui.ServiceResult) { ch <- res })
	return awaitPortalChan(t, ch, 2*time.Second, "timed out waiting for async macOS service outcome")
}

func TestRunWindowCancelsAndWaitsForMacServices(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{ID: "services-teardown-test", Name: "Services Teardown", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	started, cancelled, releaseWorker := make(chan struct{}), make(chan struct{}), make(chan struct{})
	w.bindServices = func(winCtx context.Context) {
		w.services = (macServiceHost{
			windowCtx: winCtx, post: w.post, workers: &w.serviceWorkers, isForeground: func() bool { return true },
			readText: func(ctx context.Context) ([]byte, error) {
				close(started)
				<-ctx.Done()
				close(cancelled)
				<-releaseWorker
				return nil, ctx.Err()
			},
		}).services()
	}
	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(_ context.Context, view func() View, _ <-chan struct{}) error {
			view()
			w.controller.Action(0, "read")
			<-started
			return nil
		})
	}()
	awaitPortalChan(t, cancelled, 2*time.Second, "runWindow did not cancel in-flight macOS service worker on exit")
	select {
	case err := <-done:
		t.Fatalf("runWindow returned before service worker finished: err=%v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseWorker)
	mustErrf(t, awaitPortalChan(t, done, 2*time.Second, "timed out waiting for runWindow to finish after releasing worker"), "runWindow returned error")
}

func TestMacServiceWindowCloseCancelsActiveHandoffAndChecksDraft(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{ID: "service-close-test", Name: "Service Close", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	var winCtx context.Context
	started, workerDone := make(chan struct{}), make(chan error, 1)
	w.bindServices = func(ctx context.Context) {
		winCtx = ctx
		w.services = (macServiceHost{
			windowCtx: winCtx, post: w.post, workers: &w.serviceWorkers, isForeground: func() bool { return true }, openURLTimeout: 5 * time.Second,
			runOpen: func(ctx context.Context, _ ...string) error {
				close(started)
				<-ctx.Done()
				workerDone <- ctx.Err()
				return ctx.Err()
			},
		}).services()
	}
	err := w.runWindow(context.Background(), func(_ context.Context, view func() View, updates <-chan struct{}) error {
		view()
		w.controller.Edit(0, "body", "unsaved draft")
		w.controller.Action(0, "open")
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Error("URL handoff did not start")
			return nil
		}
		w.controller.Edit(0, "url", "")
		closed := 0
		view().Close(func() { closed++ })
		select {
		case err := <-workerDone:
			if !errors.Is(err, context.Canceled) || winCtx.Err() != nil {
				t.Errorf("handoff ended with %v before window exit", err)
			}
		case <-time.After(time.Second):
			t.Error("ordinary window close did not cancel the handoff")
			return nil
		}
		deadline := time.After(time.Second)
		for w.asking == nil {
			select {
			case <-updates:
				view()
			case <-deadline:
				t.Error("close did not resume the draft check")
				return nil
			}
		}
		if closed != 0 || len(f.Calls) != 1 || f.Calls[0].Outcome.Status != nativeui.EffectCancelled {
			t.Errorf("close before draft decision: closed=%d, calls=%+v", closed, f.Calls)
		}
		w.askDialog(w.asking).OnCancel()
		if state, _ := w.controller.State(0); closed != 0 || !state.Dirty || state.Values["body"] != "unsaved draft" || state.Values["url"] != "" {
			t.Errorf("staying open lost draft: closed=%d, state=%+v", closed, state)
		}
		view().Close(func() { closed++ })
		if w.asking == nil {
			t.Error("second close skipped the draft decision")
			return nil
		}
		h := &screensHarness{t: t, w: w}
		h.refresh()
		h.press("ask-discard")
		mustErrLogIf(t, closed != 1, "discard closed the window %d times", closed)
		return nil
	})
	mustErr(t, err)
}

func TestScreenServiceActions(t *testing.T) {
	services := platformServices(nil)
	windows := runtime.GOOS == "windows"
	darwin := runtime.GOOS == "darwin"
	if (services.ReadClipboard != nil) != windows || (services.WriteClipboard != nil) != windows ||
		(services.ReadClipboardImage != nil) != windows || (services.WriteClipboardImage != nil) != windows ||
		(services.OpenURL != nil) != windows || (services.KeepAwake != nil) != windows || (services.ReadDeviceInfo != nil) != windows || (services.ReadDeviceBattery != nil) != windows ||
		(services.ReadDeviceLocale != nil) != windows || (services.ReadClipboardAsync != nil) != darwin || (services.WriteClipboardAsync != nil) != darwin ||
		(services.OpenURLAsync != nil) != darwin {
		t.Fatalf("unexpected platform services on %s", runtime.GOOS)
	}
	if !windows && ((services.ShareText != nil) != darwin || (services.ShareFiles != nil) != darwin || services.PrintPDF != nil || services.RecognizeText != nil) {
		t.Fatalf("unexpected non-Windows platform services on %s", runtime.GOOS)
	}
	f := framefixture.NewServices(t)
	app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	h := &screensHarness{t: t}
	h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}, nil, nil)
	var writes, urls []string
	var reads int
	const sample = "clipboard sample"
	var shares []sharing.Request
	h.w.services = nativeframe.DesktopServices{
		ReadClipboard: func() nativeui.ServiceResult {
			reads++
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: sample}, Message: "Read text from the clipboard."}
		},
		WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
		OpenURL:        func(url string) bool { urls = append(urls, url); return true },
		ShareText: func(title, text string, answer func(nativeui.EffectStatus)) {
			shares = append(shares, sharing.Request{Title: title, Text: text})
			answer(nativeui.EffectCompleted)
		},
	}
	h.refresh()
	initial, _ := h.w.controller.State(0)
	mustErrIf(t, reads+len(writes)+len(urls)+len(shares) != 0, "the first draw performed a service")
	h.typeInto("pane0-field-body", "")
	h.press("pane0-do-copy")
	if !slices.Equal(writes, []string{""}) || h.status() != "Clipboard cleared." {
		t.Fatalf("clipboard writes %q, status %q", writes, h.status())
	}
	h.typeInto("pane0-field-url", "file:///example")
	h.press("pane0-do-open")
	mustErrIf(t, len(urls) != 0 || len(f.Calls) != 1, "an invalid URL reached the host or its continuation")
	const url = "https://example.org/help?q=a%20b#topic"
	h.typeInto("pane0-field-url", url)
	h.press("pane0-do-open")
	if !slices.Equal(urls, []string{url}) || h.status() != "Link handed to the system." || len(f.Calls) != 2 ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Status != nativeui.EffectCompleted {
		frame := h.w.controller.Frame(true)
		t.Fatalf("URLs %q, status %q, editor status %q, continuations %+v", urls, h.status(), frame.Panes[0].Form.Status, f.Calls)
	}
	mustErrIf(t, reads != 0, "another action read the clipboard")
	h.press("pane0-do-read")
	mustErrIf(t, reads != 1 || len(f.Calls) != 3 || f.Calls[2].Outcome.Clipboard == nil ||
		f.Calls[2].Outcome.Clipboard.Text != sample || h.status() != "Read text from the clipboard.",
		"the clipboard read did not settle through the GPU window")
	state, _ := h.w.controller.State(0)
	mustErrIf(t, !state.Dirty || state.Instance != initial.Instance || state.Values["url"] != url || state.Values["body"] != "", "editor after services: %+v", state)
	h.typeInto("pane0-field-body", "draft to share")
	h.press("pane0-do-share")
	if len(shares) != 1 || shares[0].Title != "Editor text" || shares[0].Text != "draft to share" || len(f.Calls) != 4 ||
		h.status() != "Text handed to the share chooser. Delivery is unconfirmed." {
		t.Fatalf("shares %+v, status %q, continuations %d, frame %+v", shares, h.status(), len(f.Calls), h.w.controller.Frame(true))
	}
	state, _ = h.w.controller.State(0)
	mustErrIf(t, !state.Dirty || state.Instance != initial.Instance || state.Values["body"] != "draft to share", "editor after sharing: %+v", state)
	mustErr(t, h.w.controller.Shutdown())
}

func TestScreenKeepAwakeAndDeviceInfo(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	var rt *nativeui.Runtime
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Device", Text: "GPU device services",
				Actions: []nativeui.Action{
					{ID: "info", Label: "Info", Primary: true},
					{ID: "battery", Label: "Battery"},
					{ID: "locale", Label: "Locale"},
					{ID: "awake", Label: "Keep awake"},
					{ID: "sleep", Label: "Allow sleep"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"info": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}}}, nil
			},
			"battery": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}}, nil
			},
			"locale": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}}}, nil
			},
			"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
			},
			"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{"device": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
			outcomes = append(outcomes, outcome)
			return nativeui.Result{Announcement: outcome.Message}, nil
		}},
	})
	mustErr(t, err)
	app := nativeframe.App{
		Name: "Device", ID: "dev.example.device",
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
			return err
		},
		Stop:    func() error { return nil },
		Root:    func() string { return uiApp.Root() },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	var awakeCalls []bool
	var failedReleases int
	sampleInfo := deviceinfo.Info{Platform: "windows", Manufacturer: "Contoso", Model: "Desk", OSVersion: "10.0.22631", Locale: "en-US"}
	sampleBattery := deviceinfo.Battery{State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC}
	sampleLocale := deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}
	services := nativeframe.DesktopServices{
		KeepAwake: func(enabled bool) bool {
			awakeCalls = append(awakeCalls, enabled)
			if !enabled && failedReleases > 0 {
				failedReleases--
				return false
			}
			return true
		},
		ReadDeviceInfo: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &sampleInfo}}
		},
		ReadDeviceBattery: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Battery: &sampleBattery}}
		},
		ReadDeviceLocale: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &sampleLocale}}
		},
	}
	newWindow := func(t *testing.T) *screensHarness {
		t.Helper()
		h := &screensHarness{t: t}
		h.w = newScreens(app, t.TempDir(), func(work func() func()) { work()() }, func(_ time.Duration, run func()) func() bool {
			h.timers = append(h.timers, run)
			return func() bool { return true }
		}, nil, nil)
		h.w.services = services
		h.refresh()
		return h
	}
	h := newWindow(t)
	h.w.controller.Action(0, "info")
	h.w.controller.Action(0, "battery")
	h.w.controller.Action(0, "locale")
	h.w.controller.Action(0, "awake")
	mustErrIf(t, len(outcomes) != 4 || *outcomes[0].DeviceInfo.Info != sampleInfo ||
		*outcomes[1].DeviceInfo.Battery != sampleBattery || *outcomes[2].DeviceInfo.Locale != sampleLocale || outcomes[3].Status != nativeui.EffectCompleted,
		"unexpected GPU outcomes: %+v", outcomes)
	t.Setenv("NO_AT_BRIDGE", "1")
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true}), "keep-awake calls before teardown = %v", awakeCalls)
	ctx, cancel := context.WithCancel(context.Background())
	gw, err := newGPUWindow(ctx, h.w.view)
	mustErr(t, err)
	visible := true
	gw.windowVisible = func() bool { return visible }
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update while visible = %v", err)
	}
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true}), "keep-awake calls while visible = %v", awakeCalls)
	visible = false
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update while hidden = %v", err)
	}
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true, false}), "keep-awake calls after GPU hide = %v", awakeCalls)
	visible = true
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update after restore = %v", err)
	}
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true, false}), "keep-awake calls after GPU restore = %v", awakeCalls)
	h.w.controller.Action(0, "awake")
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true, false, true}), "keep-awake calls after re-enable = %v", awakeCalls)
	failedReleases = 1
	cancel()
	if err := gw.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("gpuWindow.Update on cancelled context = %v, want ebiten.Termination", err)
	}
	want := []bool{true, false, true, false, false}
	mustErrIf(t, !slices.Equal(awakeCalls, want), "keep-awake calls after gpuWindow.Update exit = %v, want %v", awakeCalls, want)
	mustErr(t, h.w.controller.Shutdown())
	mustErrIf(t, !slices.Equal(awakeCalls, want), "keep-awake calls after Shutdown = %v, want no extra call", awakeCalls)
	t.Run("pending release fails on exit", func(t *testing.T) {
		h := newWindow(t)
		awakeCalls = nil
		failedReleases = 3
		h.w.controller.Action(0, "awake")
		h.w.controller.SetWindowVisible(false)
		mustErrIf(t, len(h.timers) != 1 || !slices.Equal(awakeCalls, []bool{true, false}),
			"hide left %d timers and keep-awake calls %v, want one pending release", len(h.timers), awakeCalls)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		gw := &gpuWindow{ctx: ctx, current: h.w.view()}
		if err := gw.Update(); err == nil || err.Error() != "could not release keep-awake before the window closed" || errors.Is(err, ebiten.Termination) {
			t.Fatalf("gpuWindow.Update on persistent release failure = %v, want a keep-awake error", err)
		}
		want := []bool{true, false, false, false}
		mustErrIf(t, len(h.timers) != 1 || !slices.Equal(awakeCalls, want),
			"exit left %d timers and keep-awake calls %v, want one cancelled timer and calls %v", len(h.timers), awakeCalls, want)
		h.timers[0]()
		h.w.drain()
		mustErr(t, h.w.controller.Shutdown())
		mustErrIf(t, !slices.Equal(awakeCalls, want), "keep-awake calls after the timer and Shutdown = %v, want %v", awakeCalls, want)
	})
}

const trayTestWindow = 7

type trayTestChoice struct {
	command wintray.Command
	action  string
}

func (c trayTestChoice) Command() wintray.Command { return c.command }

func (c trayTestChoice) Action(p nativeframe.PaneView, owner uintptr, state winmenu.State) string {
	if c.command != wintray.ScreenAction || owner != trayTestWindow || p.Key != "notes" || !state.WindowEnabled || !state.CanDispatch() {
		return ""
	}
	return c.action
}

var (
	trayTestClose  = trayTestChoice{command: wintray.Close}
	trayTestOpen   = trayTestChoice{command: wintray.Open}
	trayTestAction = trayTestChoice{command: wintray.ScreenAction, action: "new"}
)

func newTrayTestAdmission() *trayAdmission {
	return &trayAdmission{hwnd: trayTestWindow, view: screenNotificationArea{
		name: "Fixture", pane: nativeframe.PaneView{Key: "notes"},
		state: winmenu.State{HasController: true, WindowEnabled: true},
	}}
}

func TestTrayCloseRequiresIdleEnabledWindow(t *testing.T) {
	for _, test := range []struct {
		name  string
		block func(*winmenu.State)
		want  bool
	}{
		{"allowed", func(*winmenu.State) {}, true},
		{"modal sheet", func(s *winmenu.State) { s.Sheet = true }, true},
		{"disabled window", func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"no controller", func(s *winmenu.State) { s.HasController = false }, false},
		{"closing", func(s *winmenu.State) { s.Closing = true }, false},
		{"leave prompt", func(s *winmenu.State) { s.Prompt = true }, false},
		{"busy", func(s *winmenu.State) { s.Busy = true }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			test.block(&m.view.state)
			if got := m.closeAllowed(); got != test.want {
				t.Fatalf("closeAllowed = %t, want %t", got, test.want)
			}
			m.pending = trayTestClose
			if closeWindow, id := m.take(true); closeWindow != test.want || id != "" {
				t.Fatalf("take = (%t, %q), want (%t, \"\")", closeWindow, id, test.want)
			}
		})
	}
}

func TestTrayRecheckDropsInadmissibleChoices(t *testing.T) {
	for _, test := range []struct {
		name    string
		pending trayChoice
		block   func(*winmenu.State)
		keep    bool
	}{
		{"current close", trayTestClose, func(*winmenu.State) {}, true},
		{"close while disabled", trayTestClose, func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"close while prompting", trayTestClose, func(s *winmenu.State) { s.Prompt = true }, false},
		{"close while busy", trayTestClose, func(s *winmenu.State) { s.Busy = true }, false},
		{"current action", trayTestAction, func(*winmenu.State) {}, true},
		{"action while disabled", trayTestAction, func(s *winmenu.State) { s.WindowEnabled = false }, false},
		{"action under a sheet", trayTestAction, func(s *winmenu.State) { s.Sheet = true }, false},
		{"open", trayTestOpen, func(*winmenu.State) {}, false},
		{"obsolete selection", trayTestChoice{}, func(*winmenu.State) {}, false},
		{"nothing pending", nil, func(*winmenu.State) {}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			m.pending, m.popupClose = test.pending, true
			test.block(&m.view.state)
			m.recheck()
			if kept := m.pending != nil; kept != test.keep {
				t.Fatalf("pending kept = %t, want %t", kept, test.keep)
			}
			if m.popupClose != m.closeAllowed() {
				t.Fatalf("popup Close = %t after recheck, want %t", m.popupClose, m.closeAllowed())
			}
		})
	}
}

func TestTrayTakeRequiresRestoredWindowAndCurrentChoice(t *testing.T) {
	m := newTrayTestAdmission()
	for _, pending := range []trayChoice{trayTestClose, trayTestAction} {
		m.pending = pending
		if closeWindow, id := m.take(false); closeWindow || id != "" || m.pending != nil {
			t.Fatalf("a hidden or minimized window took %v as (%t, %q)", pending, closeWindow, id)
		}
	}
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("an empty admission returned (%t, %q)", closeWindow, id)
	}
	m.pending = trayTestAction
	if closeWindow, id := m.take(true); closeWindow || id != "new" || m.pending != nil {
		t.Fatalf("current action = (%t, %q)", closeWindow, id)
	}
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("a choice was taken twice as (%t, %q)", closeWindow, id)
	}
	m.pending = trayTestAction
	m.view.pane.Key = "other"
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("an action from another screen = (%t, %q)", closeWindow, id)
	}
	m.view.pane.Key = "notes"
	m.pending = trayTestOpen
	if closeWindow, id := m.take(true); closeWindow || id != "" {
		t.Fatalf("Open = (%t, %q)", closeWindow, id)
	}
}

func TestTrayPopupWaitsForModalDialogAndPendingChoice(t *testing.T) {
	m := newTrayTestAdmission()
	m.view.state.WindowEnabled = false
	if open, activate := m.popupAllowed(); open || !activate || m.popupClose {
		t.Fatalf("a native modal dialog allowed a popup (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
	m.view.state.WindowEnabled = true
	m.pending = trayTestAction
	if open, activate := m.popupAllowed(); open || activate {
		t.Fatalf("a second popup opened while a choice was pending (open %t, activate %t)", open, activate)
	}
	m.pending = nil
	m.view.state.Busy = true
	if open, activate := m.popupAllowed(); !open || activate || m.popupClose {
		t.Fatalf("busy popup = (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
	m.view.state.Busy = false
	if open, activate := m.popupAllowed(); !open || activate || !m.popupClose {
		t.Fatalf("idle popup = (open %t, activate %t, Close %t)", open, activate, m.popupClose)
	}
}

func TestTrayChooseRechecksClose(t *testing.T) {
	idle := func(*trayAdmission) {}
	for _, test := range []struct {
		name             string
		pick             trayChoice
		opened, tracked  func(*trayAdmission) // before the popup opens, while it is tracked
		queued, activate bool
	}{
		{"open", trayTestOpen, idle, idle, false, true},
		{"close", trayTestClose, idle, idle, true, true},
		{"close opened while busy", trayTestClose, func(m *trayAdmission) { m.view.state.Busy = true },
			func(m *trayAdmission) { m.view.state.Busy = false }, false, true},
		{"close after a modal dialog", trayTestClose, idle, func(m *trayAdmission) {
			m.view.state.WindowEnabled = false
			m.recheck()
			m.view.state.WindowEnabled = true
			m.recheck()
		}, false, true},
		{"action", trayTestAction, idle, idle, true, true},
		{"obsolete action", trayTestAction, idle, func(m *trayAdmission) { m.view.state.Sheet = true }, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := newTrayTestAdmission()
			test.opened(m)
			if open, _ := m.popupAllowed(); !open {
				t.Fatal("the popup did not open")
			}
			test.tracked(m)
			queued, activate := m.choose(test.pick)
			mustErrIf(t, queued != test.queued || activate != test.activate, "choose = (queued %t, activate %t), want (%t, %t)", queued, activate, test.queued, test.activate)
			mustErrIf(t, (m.pending != nil) != test.queued, "pending = %v, want queued %t", m.pending, test.queued)
		})
	}
}

func TestMacSharePolicyAndStaging(t *testing.T) {
	mustErrIf(t, interpretDarwinShareError("NSCocoaErrorDomain", 3072) != nativeui.EffectCancelled, "NSUserCancelledError did not map to cancelled")
	mustErrIf(t, interpretDarwinShareError("NSCocoaErrorDomain", 1) != nativeui.EffectFailed, "other cocoa error did not map to failed")

	root := filepath.Join(t.TempDir(), "share-stage")
	var fg atomic.Bool
	fg.Store(true)
	var workers sync.WaitGroup
	awaitStatus := func(start func(func(nativeui.EffectStatus))) nativeui.EffectStatus {
		ch := make(chan nativeui.EffectStatus, 1)
		start(func(s nativeui.EffectStatus) { ch <- s })
		return awaitPortalChan(t, ch, 2*time.Second, "timed out waiting for macOS share outcome")
	}

	unwired := (macServiceHost{isForeground: fg.Load}).services()
	mustErrIf(t, awaitStatus(func(a func(nativeui.EffectStatus)) { unwired.ShareText("T", "hello", a) }) != nativeui.EffectUnsupported, "nil presenter did not report unsupported")

	var stagedPaths []string
	var activeSettle func(nativeui.EffectStatus)
	closedPicker := atomic.Int32{}
	presented := make(chan macShareRequest, 2)
	winCtx, cancelWin := context.WithCancel(context.Background())
	defer cancelWin()
	host := (macServiceHost{
		windowCtx:        winCtx,
		workers:          &workers,
		isForeground:     fg.Load,
		shareStagingRoot: root,
		shareTimeout:     100 * time.Millisecond,
		presentShare: func(req macShareRequest, settle func(nativeui.EffectStatus)) func() {
			stagedPaths = slices.Clone(req.filePaths)
			activeSettle = settle
			presented <- req
			return func() { closedPicker.Add(1) }
		},
	}).services()

	fg.Store(false)
	mustErrIf(t, awaitStatus(func(a func(nativeui.EffectStatus)) { host.ShareText("T", "hello", a) }) != nativeui.EffectDenied, "background share was not denied")
	fg.Store(true)
	mustErrIf(t, awaitStatus(func(a func(nativeui.EffectStatus)) { host.ShareText("", "", a) }) != nativeui.EffectFailed, "empty share did not fail")

	docs := []files.Document{
		{Name: "dup.txt", MediaType: "text/plain", Data: []byte("first")},
		{Name: "dup.txt", MediaType: "text/plain", Data: []byte("second")},
	}
	resCh := make(chan nativeui.EffectStatus, 1)
	host.ShareFiles(sharing.Request{Title: "Bundle", Text: "Two files", Files: docs}, func(s nativeui.EffectStatus) { resCh <- s })
	req := awaitPortalChan(t, presented, 2*time.Second, "file share did not present")
	mustErrIf(t, req.title != "Bundle" || req.text != "Two files" || len(req.filePaths) != 2, "unexpected share req: %+v", req)
	mustErrIf(t, filepath.Base(req.filePaths[0]) != "dup.txt" || filepath.Base(req.filePaths[1]) != "dup.txt" || req.filePaths[0] == req.filePaths[1],
		"duplicate share filenames did not get isolated slots: %v", req.filePaths)
	data0, err := os.ReadFile(req.filePaths[0])
	mustErr(t, err)
	data1, err := os.ReadFile(req.filePaths[1])
	mustErr(t, err)
	mustErrIf(t, string(data0) != "first" || string(data1) != "second", "staged bytes mismatch: %q %q", data0, data1)

	mustErrIf(t, awaitStatus(func(a func(nativeui.EffectStatus)) { host.ShareText("T", "overlap", a) }) != nativeui.EffectFailed, "overlapping share was not rejected")

	activeSettle(nativeui.EffectCompleted)
	activeSettle(nativeui.EffectFailed)
	mustErrIf(t, awaitPortalChan(t, resCh, 2*time.Second, "share did not settle") != nativeui.EffectCompleted, "file share did not complete")
	for _, p := range stagedPaths {
		_, statErr := os.Stat(p)
		mustErrIf(t, !os.IsNotExist(statErr), "staged file %q leaked after settlement", p)
	}

	timeoutRes := make(chan nativeui.EffectStatus, 1)
	host.ShareText("Slow", "body", func(s nativeui.EffectStatus) { timeoutRes <- s })
	awaitPortalChan(t, presented, 2*time.Second, "timeout share did not present")
	mustErrIf(t, awaitPortalChan(t, timeoutRes, 2*time.Second, "share did not time out") != nativeui.EffectFailed, "timeout did not settle failed")
	mustErrIf(t, closedPicker.Load() < 1, "timeout did not close picker")

	cancelRes := make(chan nativeui.EffectStatus, 1)
	host.ShareText("Closing", "body", func(s nativeui.EffectStatus) { cancelRes <- s })
	awaitPortalChan(t, presented, 2*time.Second, "cancel share did not present")
	cancelWin()
	mustErrIf(t, awaitPortalChan(t, cancelRes, 2*time.Second, "window cancel did not settle share") != nativeui.EffectCancelled, "window cancel did not settle cancelled")
	workers.Wait()

	_, _, err = stageMacShareFiles(root, []files.Document{{Name: "../escape.txt", MediaType: "text/plain", Data: []byte("x")}})
	mustErrIf(t, err == nil, "traversal filename was accepted by stageMacShareFiles")
	if runtime.GOOS != "windows" {
		targetDir := t.TempDir()
		linkRoot := filepath.Join(t.TempDir(), "link-root")
		mustErr(t, os.Symlink(targetDir, linkRoot))
		_, _, err = stageMacShareFiles(linkRoot, []files.Document{{Name: "ok.txt", MediaType: "text/plain", Data: []byte("x")}})
		mustErrIf(t, err == nil, "symlink staging root was accepted by stageMacShareFiles")
	}

	for _, rejectPost := range []bool{true, false} {
		shutdownRoot := filepath.Join(t.TempDir(), "shutdown-stage")
		var sw sync.WaitGroup
		var queued screensWork
		postedCh := make(chan struct{}, 1)
		shutdownSvc := (macServiceHost{
			workers:          &sw,
			isForeground:     func() bool { return true },
			shareStagingRoot: shutdownRoot,
			postWork: func(work screensWork) bool {
				if rejectPost {
					return false
				}
				queued = work
				postedCh <- struct{}{}
				return true
			},
			presentShare: func(macShareRequest, func(nativeui.EffectStatus)) func() {
				t.Error("shutdown share must not present")
				return nil
			},
		}).services()
		gotCh := make(chan nativeui.EffectStatus, 1)
		shutdownSvc.ShareFiles(sharing.Request{Files: []files.Document{{Name: "bye.txt", MediaType: "text/plain", Data: []byte("bye")}}}, func(s nativeui.EffectStatus) {
			gotCh <- s
		})
		if !rejectPost {
			awaitPortalChan(t, postedCh, 2*time.Second, "staged share work did not queue")
			mustErrIf(t, queued.cancel == nil, "staged share queued without shutdown cancel handler")
			queued.cancel()
		}
		mustErrIf(t, awaitPortalChan(t, gotCh, 2*time.Second, "shutdown share did not settle") != nativeui.EffectCancelled, "shutdown share did not settle cancelled")
		sw.Wait()
		entries, readErr := os.ReadDir(shutdownRoot)
		mustErr(t, readErr)
		mustErrIf(t, len(entries) != 0, "shutdown share leaked staged dir entries: %v", entries)
	}

	teardownRoot := filepath.Join(t.TempDir(), "teardown-stage")
	var tdWorkers sync.WaitGroup
	var tdClosed atomic.Int32
	tdPresented := make(chan macShareRequest, 1)
	tdSvc := (macServiceHost{
		workers:          &tdWorkers,
		isForeground:     func() bool { return true },
		shareStagingRoot: teardownRoot,
		presentShare: func(req macShareRequest, _ func(nativeui.EffectStatus)) func() {
			tdPresented <- req
			return func() { tdClosed.Add(1) }
		},
	}).services()
	tdStatus := make(chan nativeui.EffectStatus, 1)
	tdSvc.ShareFiles(sharing.Request{Files: []files.Document{{Name: "live.txt", MediaType: "text/plain", Data: []byte("live")}}}, func(s nativeui.EffectStatus) {
		tdStatus <- s
	})
	tdReq := awaitPortalChan(t, tdPresented, 2*time.Second, "teardown share did not present")
	mustErrIf(t, len(tdReq.filePaths) != 1, "expected 1 staged path, got %v", tdReq.filePaths)
	tdSvc.CancelPending()
	mustErrIf(t, tdClosed.Load() != 1, "CancelPending did not close picker synchronously")
	_, statErr := os.Stat(tdReq.filePaths[0])
	mustErrIf(t, !os.IsNotExist(statErr), "CancelPending returned before removing staged share file")
	mustErrIf(t, awaitPortalChan(t, tdStatus, 2*time.Second, "CancelPending did not settle share") != nativeui.EffectCancelled, "CancelPending did not settle cancelled")
	tdWorkers.Wait()

	queuedRoot := filepath.Join(t.TempDir(), "queued-cancel-stage")
	var qWorkers sync.WaitGroup
	var qWork screensWork
	qPosted := make(chan struct{}, 1)
	qSvc := (macServiceHost{
		workers:          &qWorkers,
		isForeground:     func() bool { return true },
		shareStagingRoot: queuedRoot,
		postWork: func(work screensWork) bool {
			qWork = work
			qPosted <- struct{}{}
			return true
		},
		presentShare: func(macShareRequest, func(nativeui.EffectStatus)) func() {
			t.Error("cancelled queued share must not present")
			return nil
		},
	}).services()
	qStatus := make(chan nativeui.EffectStatus, 1)
	qSvc.ShareFiles(sharing.Request{Files: []files.Document{{Name: "queued.txt", MediaType: "text/plain", Data: []byte("q")}}}, func(s nativeui.EffectStatus) {
		qStatus <- s
	})
	awaitPortalChan(t, qPosted, 2*time.Second, "queued share did not post")
	qSvc.CancelPending()
	qWork.done()
	mustErrIf(t, awaitPortalChan(t, qStatus, 2*time.Second, "cancelled queued share did not settle") != nativeui.EffectCancelled, "cancelled queued share did not settle cancelled")
	qWorkers.Wait()
	qEntries, qErr := os.ReadDir(queuedRoot)
	mustErr(t, qErr)
	mustErrIf(t, len(qEntries) != 0, "cancelled queued share leaked staged files: %v", qEntries)
}
