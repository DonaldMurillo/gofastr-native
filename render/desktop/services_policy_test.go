package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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

func TestMacServiceClipboardWritePolicy(t *testing.T) {
	t.Run("write and clear", func(t *testing.T) {
		var writes []string
		host := macServiceHost{
			isForeground: func() bool { return true },
			writeText: func(_ context.Context, text string) error {
				writes = append(writes, text)
				return nil
			},
		}
		svc := host.services()

		exact := strings.Repeat("é", sharing.MaxTextBytes/2)
		for _, tc := range []struct {
			name    string
			text    string
			message string
		}{
			{"unicode", "\ufeff雪 🖇\nhello", "Copied to the clipboard."},
			{"exact limit", exact, "Copied to the clipboard."},
			{"clear", "", "Clipboard cleared."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
					svc.WriteClipboardAsync(context.Background(), tc.text, done)
				})
				if got.Status != nativeui.EffectCompleted || got.Message != tc.message || got.Clipboard != nil {
					t.Fatalf("got %+v, want completed %q without clipboard payload", got, tc.message)
				}
				if got := writes[len(writes)-1]; got != tc.text {
					t.Fatalf("pasteboard received %q, want %q", got, tc.text)
				}
			})
		}
	})

	t.Run("invalid text rejected without foreground or runner", func(t *testing.T) {
		fgCalls, runCalls := 0, 0
		host := macServiceHost{
			isForeground: func() bool { fgCalls++; return true },
			writeText: func(context.Context, string) error {
				runCalls++
				return nil
			},
		}
		svc := host.services()
		for _, tc := range []struct {
			name string
			text string
		}{
			{"oversized", strings.Repeat("a", sharing.MaxTextBytes+1)},
			{"nul", "secret-token\x00value"},
			{"invalid utf8", "secret-token\xff\xfe"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
					svc.WriteClipboardAsync(context.Background(), tc.text, done)
				})
				if got.Status != nativeui.EffectFailed || got.Clipboard != nil {
					t.Fatalf("invalid write %s: got %+v", tc.name, got)
				}
				if strings.Contains(got.Message, "secret-token") {
					t.Fatalf("error message leaked clipboard text: %q", got.Message)
				}
			})
		}
		if fgCalls != 0 || runCalls != 0 {
			t.Fatalf("invalid writes touched foreground (%d) or runner (%d)", fgCalls, runCalls)
		}
	})

	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{
			isForeground: func() bool { return false },
			writeText: func(context.Context, string) error {
				runCalls++
				return nil
			},
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().WriteClipboardAsync(context.Background(), "hello", done)
		})
		if got.Status != nativeui.EffectDenied || got.Clipboard != nil || runCalls != 0 {
			t.Fatalf("background write: got %+v, runCalls=%d", got, runCalls)
		}
	})

	t.Run("runner error redacted", func(t *testing.T) {
		host := macServiceHost{
			isForeground: func() bool { return true },
			writeText: func(context.Context, string) error {
				return errors.New("pasteboard write failed: raw-secret-payload")
			},
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().WriteClipboardAsync(context.Background(), "raw-secret-payload", done)
		})
		if got.Status != nativeui.EffectFailed || got.Clipboard != nil || got.Message != "Could not write to the clipboard." {
			t.Fatalf("write error: got %+v", got)
		}
		if strings.Contains(got.Message, "raw-secret-payload") {
			t.Fatalf("write error leaked secret: %q", got.Message)
		}
	})
}

func TestMacServiceClipboardReadPolicy(t *testing.T) {
	t.Run("valid and empty reads", func(t *testing.T) {
		var data []byte
		host := macServiceHost{
			isForeground: func() bool { return true },
			readText: func(context.Context) ([]byte, error) {
				return data, nil
			},
		}
		svc := host.services()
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
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
					svc.ReadClipboardAsync(context.Background(), done)
				})
				if got.Status != nativeui.EffectCompleted || got.Message != tc.message ||
					got.Clipboard == nil || got.Clipboard.Text != tc.want {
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
				host := macServiceHost{
					isForeground: func() bool { return true },
					readText:     func(context.Context) ([]byte, error) { return tc.data, tc.err },
				}
				got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
					host.services().ReadClipboardAsync(context.Background(), done)
				})
				if got.Status != nativeui.EffectFailed || got.Clipboard != nil {
					t.Fatalf("%s: got %+v, want failed without payload", tc.name, got)
				}
				if strings.Contains(got.Message, "secret-clip") {
					t.Fatalf("%s leaked clipboard content in message: %q", tc.name, got.Message)
				}
			})
		}
	})

	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{
			isForeground: func() bool { return false },
			readText: func(context.Context) ([]byte, error) {
				runCalls++
				return []byte("never"), nil
			},
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().ReadClipboardAsync(context.Background(), done)
		})
		if got.Status != nativeui.EffectDenied || got.Clipboard != nil || runCalls != 0 {
			t.Fatalf("background read: got %+v, runCalls=%d", got, runCalls)
		}
	})

	t.Run("focus loss before delivery cancels without payload", func(t *testing.T) {
		var fg atomic.Bool
		fg.Store(true)
		posted := make(chan func(), 1)
		host := macServiceHost{
			post:         func(fn func()) { posted <- fn },
			isForeground: fg.Load,
			readText: func(context.Context) ([]byte, error) {
				return []byte("sensitive clipboard text"), nil
			},
		}
		var got nativeui.ServiceResult
		host.services().ReadClipboardAsync(context.Background(), func(res nativeui.ServiceResult) { got = res })
		deliver := <-posted
		fg.Store(false)
		deliver()
		if got.Status != nativeui.EffectCancelled || got.Clipboard != nil || strings.Contains(got.Message, "sensitive") {
			t.Fatalf("focus loss during read: got %+v", got)
		}
	})
}

func TestMacServiceOpenURLPolicy(t *testing.T) {
	t.Run("valid urls use double dash separator", func(t *testing.T) {
		var opened [][]string
		host := macServiceHost{
			isForeground: func() bool { return true },
			runOpen: func(_ context.Context, args ...string) error {
				opened = append(opened, args)
				return nil
			},
		}
		svc := host.services()
		for _, target := range []string{
			"https://example.org/a%20b?q=x%2By#section",
			"http://example.org:8080/docs",
			"HTTP://[::1]:8080/",
			"https://example.org/café",
		} {
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
				svc.OpenURLAsync(context.Background(), target, done)
			})
			if got.Status != nativeui.EffectCompleted || got.Message != "Link handed to the system." || got.Clipboard != nil {
				t.Fatalf("open %q: got %+v", target, got)
			}
			args := opened[len(opened)-1]
			if !slices.Equal(args, []string{"--", target}) {
				t.Fatalf("open %q args = %q, want -- %s", target, args, target)
			}
		}
	})

	t.Run("invalid urls rejected before foreground or runner", func(t *testing.T) {
		fgCalls, runCalls := 0, 0
		host := macServiceHost{
			isForeground: func() bool { fgCalls++; return true },
			runOpen: func(context.Context, ...string) error {
				runCalls++
				return nil
			},
		}
		svc := host.services()
		invalid := []string{
			"",
			"-a",
			"--help",
			"file:///etc/passwd?token=secret-query",
			"javascript:alert(1)",
			"data:text/plain,hello",
			"mailto:test@example.org",
			"https://user:pass@example.org/path?token=secret-query",
			"https://example.org:0/?token=secret-query",
			"https://example.org:/?token=secret-query",
			"https://example.org/a b",
			"https://example.org/a\nb?token=secret-query",
			"https://example.org/a\x00b?token=secret-query",
			"https://example.org/a\\b",
			"https://example.org/?q=%GG",
			"https:///missing-host",
			"https://example.org/" + strings.Repeat("x", 2048),
		}
		for _, target := range invalid {
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
				svc.OpenURLAsync(context.Background(), target, done)
			})
			if got.Status != nativeui.EffectFailed || got.Clipboard != nil {
				t.Fatalf("invalid URL %q: got %+v", target, got)
			}
			if strings.Contains(got.Message, "secret-query") || strings.Contains(got.Message, "example.org") {
				t.Fatalf("invalid URL error leaked target: %q", got.Message)
			}
		}
		if fgCalls != 0 || runCalls != 0 {
			t.Fatalf("invalid URLs touched foreground (%d) or runner (%d)", fgCalls, runCalls)
		}
	})

	t.Run("background denied without runner", func(t *testing.T) {
		runCalls := 0
		host := macServiceHost{
			isForeground: func() bool { return false },
			runOpen: func(context.Context, ...string) error {
				runCalls++
				return nil
			},
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().OpenURLAsync(context.Background(), "https://example.org/help", done)
		})
		if got.Status != nativeui.EffectDenied || runCalls != 0 {
			t.Fatalf("background open-url: got %+v, runCalls=%d", got, runCalls)
		}
	})

	t.Run("error redacts query params and browser taking focus still completes", func(t *testing.T) {
		const secretURL = "https://example.org/auth?token=super-secret-42"
		host := macServiceHost{
			isForeground: func() bool { return true },
			runOpen: func(context.Context, ...string) error {
				return errors.New("open failed for " + secretURL)
			},
		}
		got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
			host.services().OpenURLAsync(context.Background(), secretURL, done)
		})
		if got.Status != nativeui.EffectFailed || got.Message != "Could not hand off the link." {
			t.Fatalf("open error: got %+v", got)
		}
		if strings.Contains(got.Message, "super-secret-42") || strings.Contains(got.Message, "example.org") {
			t.Fatalf("open error leaked URL: %q", got.Message)
		}

		// Launching the browser moves macOS focus away from the GPU window;
		// once admitted in the foreground, exit 0 must still settle completed.
		var fg atomic.Bool
		fg.Store(true)
		posted := make(chan func(), 1)
		host2 := macServiceHost{
			post:         func(fn func()) { posted <- fn },
			isForeground: fg.Load,
			runOpen:      func(context.Context, ...string) error { return nil },
		}
		var outcome nativeui.ServiceResult
		host2.services().OpenURLAsync(context.Background(), secretURL, func(res nativeui.ServiceResult) { outcome = res })
		deliver := <-posted
		fg.Store(false)
		deliver()
		if outcome.Status != nativeui.EffectCompleted {
			t.Fatalf("browser activation caused open-url failure: %+v", outcome)
		}
	})
}

func TestMacServiceOffThreadTimeoutAndCancellation(t *testing.T) {
	ops := []struct {
		name  string
		start func(svc nativeframe.DesktopServices, ctx context.Context, answer func(nativeui.ServiceResult))
	}{
		{"read", func(svc nativeframe.DesktopServices, ctx context.Context, answer func(nativeui.ServiceResult)) {
			svc.ReadClipboardAsync(ctx, answer)
		}},
		{"write", func(svc nativeframe.DesktopServices, ctx context.Context, answer func(nativeui.ServiceResult)) {
			svc.WriteClipboardAsync(ctx, "draft text", answer)
		}},
		{"open-url", func(svc nativeframe.DesktopServices, ctx context.Context, answer func(nativeui.ServiceResult)) {
			svc.OpenURLAsync(ctx, "https://example.org/help?token=secret", answer)
		}},
	}

	for _, op := range ops {
		t.Run(op.name+"/off-thread and timeout", func(t *testing.T) {
			started := make(chan struct{})
			var workers sync.WaitGroup
			host := macServiceHost{
				workers:          &workers,
				isForeground:     func() bool { return true },
				clipboardTimeout: 25 * time.Millisecond,
				openURLTimeout:   25 * time.Millisecond,
			}
			host = withMacTestWorker(host, func(ctx context.Context) ([]byte, error) {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			})
			results := make(chan nativeui.ServiceResult, 1)
			op.start(host.services(), context.Background(), func(res nativeui.ServiceResult) { results <- res })
			// Returning before <-started proves the operation runs off the UI thread.
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("worker did not start")
			}
			select {
			case got := <-results:
				if got.Status != nativeui.EffectFailed || got.Clipboard != nil || strings.Contains(got.Message, "secret") {
					t.Fatalf("timeout outcome = %+v, want failed without payload", got)
				}
			case <-time.After(time.Second):
				t.Fatal("timeout did not settle")
			}
			workers.Wait()
		})

		t.Run(op.name+"/owner loss cancels in-flight work", func(t *testing.T) {
			started := make(chan struct{})
			opCtx, cancelOp := context.WithCancel(context.Background())
			var workers sync.WaitGroup
			host := macServiceHost{
				workers:          &workers,
				isForeground:     func() bool { return true },
				clipboardTimeout: 5 * time.Second,
				openURLTimeout:   5 * time.Second,
			}
			host = withMacTestWorker(host, func(ctx context.Context) ([]byte, error) {
				close(started)
				<-ctx.Done()
				return []byte("must not leak"), ctx.Err()
			})
			results := make(chan nativeui.ServiceResult, 1)
			op.start(host.services(), opCtx, func(res nativeui.ServiceResult) { results <- res })
			<-started
			cancelOp()
			select {
			case got := <-results:
				if got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
					t.Fatalf("owner loss outcome = %+v, want cancelled without payload", got)
				}
			case <-time.After(time.Second):
				t.Fatal("owner loss did not settle")
			}
			workers.Wait()
		})

		t.Run(op.name+"/window close cancels in-flight work", func(t *testing.T) {
			started := make(chan struct{})
			winCtx, cancelWin := context.WithCancel(context.Background())
			var workers sync.WaitGroup
			host := macServiceHost{
				windowCtx:        winCtx,
				workers:          &workers,
				isForeground:     func() bool { return true },
				clipboardTimeout: 5 * time.Second,
				openURLTimeout:   5 * time.Second,
			}
			host = withMacTestWorker(host, func(ctx context.Context) ([]byte, error) {
				close(started)
				<-ctx.Done()
				return []byte("must not leak"), ctx.Err()
			})
			results := make(chan nativeui.ServiceResult, 1)
			op.start(host.services(), context.Background(), func(res nativeui.ServiceResult) { results <- res })
			<-started
			cancelWin()
			select {
			case got := <-results:
				if got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
					t.Fatalf("window close outcome = %+v, want cancelled without payload", got)
				}
			case <-time.After(time.Second):
				t.Fatal("window close did not settle")
			}
			workers.Wait()
		})

		t.Run(op.name+"/pre-cancelled skips runner", func(t *testing.T) {
			runCalls := 0
			opCtx, cancelOp := context.WithCancel(context.Background())
			cancelOp()
			host := macServiceHost{
				isForeground: func() bool { return true },
			}
			host = withMacTestWorker(host, func(_ context.Context) ([]byte, error) {
				runCalls++
				return nil, nil
			})
			got := awaitMacService(t, func(done func(nativeui.ServiceResult)) {
				op.start(host.services(), opCtx, done)
			})
			if got.Status != nativeui.EffectCancelled || got.Clipboard != nil || runCalls != 0 {
				t.Fatalf("pre-cancelled: got %+v, runCalls=%d", got, runCalls)
			}
		})

		t.Run(op.name+"/cancel before UI delivery drops completion", func(t *testing.T) {
			opCtx, cancelOp := context.WithCancel(context.Background())
			posted := make(chan func(), 1)
			host := macServiceHost{
				post:         func(fn func()) { posted <- fn },
				isForeground: func() bool { return true },
			}
			host = withMacTestWorker(host, func(_ context.Context) ([]byte, error) {
				return []byte("late clipboard text"), nil
			})
			var got nativeui.ServiceResult
			op.start(host.services(), opCtx, func(res nativeui.ServiceResult) { got = res })
			deliver := <-posted
			cancelOp()
			deliver()
			if got.Status != nativeui.EffectCancelled || got.Clipboard != nil {
				t.Fatalf("late delivery after cancel: got %+v", got)
			}
		})
	}
}

func withMacTestWorker(host macServiceHost, work func(context.Context) ([]byte, error)) macServiceHost {
	host.readText = work
	host.writeText = func(ctx context.Context, _ string) error {
		_, err := work(ctx)
		return err
	}
	host.runOpen = func(ctx context.Context, _ ...string) error {
		_, err := work(ctx)
		return err
	}
	return host
}

func TestMacServiceScreensIntegrationAndNegotiation(t *testing.T) {
	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.example.editor",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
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

	var (
		mu        sync.Mutex
		clipboard string
		opened    []string
		fg        atomic.Bool
	)
	fg.Store(true)
	winCtx, cancelWin := context.WithCancel(context.Background())
	defer cancelWin()
	h.w.cancelServices = cancelWin
	h.w.services = (macServiceHost{
		windowCtx:    winCtx,
		post:         h.w.post,
		workers:      &h.w.serviceWorkers,
		isForeground: fg.Load,
		readText: func(context.Context) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			return []byte(clipboard), nil
		},
		writeText: func(_ context.Context, text string) error {
			mu.Lock()
			defer mu.Unlock()
			clipboard = text
			return nil
		},
		runOpen: func(_ context.Context, args ...string) error {
			mu.Lock()
			defer mu.Unlock()
			opened = append(opened, strings.Join(args, " "))
			return nil
		},
	}).services()

	drainAsync := func(wantCalls int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			h.refresh()
			if len(f.Calls) >= wantCalls && !h.w.controller.Busy() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d settled service calls (have %d, busy=%v)", wantCalls, len(f.Calls), h.w.controller.Busy())
	}

	h.refresh()
	if hello == nil ||
		hello.Renderer != ScreensRenderer ||
		hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) ||
		hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) ||
		hello.Capabilities[nativeui.CapabilitySharing] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityPrint] == nativeui.SupportAvailable ||
		hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable {
		t.Fatalf("unexpected macOS GPU hello: %+v", hello)
	}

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
	if f.Calls[2].Outcome.Status != nativeui.EffectCompleted || h.status() != "Link handed to the system." ||
		!slices.Equal(opened, []string{"-- " + url}) {
		t.Fatalf("open-url failed: opened=%q status=%q outcome=%+v", opened, h.status(), f.Calls[2].Outcome)
	}

	fg.Store(false)
	h.press("pane0-do-read")
	drainAsync(4)
	if f.Calls[3].Outcome.Status != nativeui.EffectDenied || f.Calls[3].Outcome.Clipboard != nil {
		t.Fatalf("background read was not denied: %+v", f.Calls[3].Outcome)
	}

	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance ||
		state.Values["body"] != "macOS GPU draft" || state.Values["url"] != url {
		t.Fatalf("draft did not survive macOS GPU services: %+v", state)
	}

	cancelWin()
	h.w.serviceWorkers.Wait()
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
}

func awaitMacService(t *testing.T, start func(func(nativeui.ServiceResult))) nativeui.ServiceResult {
	t.Helper()
	ch := make(chan nativeui.ServiceResult, 1)
	start(func(res nativeui.ServiceResult) { ch <- res })
	select {
	case res := <-ch:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async macOS service outcome")
		return nativeui.ServiceResult{}
	}
}

func TestRunWindowCancelsAndWaitsForMacServices(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{
		ID: "services-teardown-test", Name: "Services Teardown",
		Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command,
	}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	winCtx, cancelServices := context.WithCancel(context.Background())
	w.cancelServices = cancelServices

	started := make(chan struct{})
	cancelled := make(chan struct{})
	releaseWorker := make(chan struct{})
	w.services = (macServiceHost{
		windowCtx:    winCtx,
		post:         w.post,
		workers:      &w.serviceWorkers,
		isForeground: func() bool { return true },
		readText: func(ctx context.Context) ([]byte, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			<-releaseWorker
			return nil, ctx.Err()
		},
	}).services()

	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(_ context.Context, view func() View, _ <-chan struct{}) error {
			// Build initial view so the controller starts and renders the root screen.
			view()
			w.controller.Action(0, "read")
			<-started
			// Return immediately to simulate closing the window while a clipboard read is in flight.
			return nil
		})
	}()

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("runWindow did not cancel in-flight macOS service worker on exit")
	}

	// runWindow must wait on w.serviceWorkers before returning.
	select {
	case err := <-done:
		t.Fatalf("runWindow returned before service worker finished: err=%v", err)
	case <-time.After(30 * time.Millisecond):
	}

	close(releaseWorker)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runWindow returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for runWindow to finish after releasing worker")
	}
}

func TestMacServiceWindowCloseCancelsActiveHandoffAndChecksDraft(t *testing.T) {
	f := framefixture.NewServices(t)
	app := nativeframe.App{
		ID: "service-close-test", Name: "Service Close",
		Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command,
	}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	winCtx, cancelWindow := context.WithCancel(context.Background())
	defer cancelWindow()
	w.cancelServices = cancelWindow
	started := make(chan struct{})
	workerDone := make(chan error, 1)
	w.services = (macServiceHost{
		windowCtx: winCtx, post: w.post, workers: &w.serviceWorkers,
		isForeground:   func() bool { return true },
		openURLTimeout: 5 * time.Second,
		runOpen: func(ctx context.Context, _ ...string) error {
			close(started)
			<-ctx.Done()
			workerDone <- ctx.Err()
			return ctx.Err()
		},
	}).services()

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
		// Edit during the handoff so the live buffer cannot validate against
		// the originating action. Cancellation must still release the task.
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
		state, _ := w.controller.State(0)
		if closed != 0 || !state.Dirty || state.Values["body"] != "unsaved draft" || state.Values["url"] != "" {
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
		if closed != 1 {
			t.Errorf("discard closed the window %d times", closed)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
