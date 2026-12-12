package linux

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type fakeServiceBackend struct {
	mu                       sync.Mutex
	activeOwner              uintptr
	clipboardText            string
	clipboardWrites          []string
	writeResult              bool
	hasLauncher              bool
	readStarts               int
	readCancelCount          int
	readDone                 func(clipboardReadInput)
	readStartErr             error
	launchStarts             int
	launchCancelCnt          int
	launchOwner              uintptr
	launchURL                string
	launchDone               func(uriLaunchInput)
	launchStartErr           error
	xdgCalls                 int
	xdgURL                   string
	xdgFn                    func(ctx context.Context, target string) nativeui.ServiceResult
	postFn                   func(fn func())
	lastWriteOwner           uintptr
	lastReadOwner            uintptr
	clipboardTouched         bool
	clipboardReadUnavailable bool
}

func newFakeServiceBackend() *fakeServiceBackend {
	return &fakeServiceBackend{
		activeOwner: 0x1001,
		writeResult: true,
		hasLauncher: true,
	}
}

func (b *fakeServiceBackend) owner() uintptr {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeOwner
}

func (b *fakeServiceBackend) hasBoundedClipboardRead() bool {
	return !b.clipboardReadUnavailable
}

func TestGTKClipboardReadRequiresBoundedDisplay(t *testing.T) {
	backend := newFakeServiceBackend()
	backend.clipboardReadUnavailable = true
	services := newServiceManager(backend).desktopServices()
	if services.ReadClipboardAsync != nil || services.WriteClipboard == nil || services.OpenURLAsync == nil {
		t.Fatal("an unbounded clipboard display must keep writes and URL handoff only")
	}

}

func (b *fakeServiceBackend) writeClipboard(owner uintptr, text string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clipboardTouched = true
	b.lastWriteOwner = owner
	b.clipboardWrites = append(b.clipboardWrites, text)
	if !b.writeResult {
		return false
	}
	b.clipboardText = text
	return true
}

func (b *fakeServiceBackend) startClipboardRead(owner uintptr, done func(clipboardReadInput)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readStarts++
	b.lastReadOwner = owner
	if b.readStartErr != nil {
		return nil, b.readStartErr
	}
	b.readDone = done
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.readCancelCount++
		}
	}, nil
}

func (b *fakeServiceBackend) hasURILauncher() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hasLauncher
}

func (b *fakeServiceBackend) startURILaunch(owner uintptr, uri string, done func(uriLaunchInput)) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.launchStarts++
	b.launchOwner = owner
	b.launchURL = uri
	if b.launchStartErr != nil {
		return nil, b.launchStartErr
	}
	b.launchDone = done
	cancelled := false
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !cancelled {
			cancelled = true
			b.launchCancelCnt++
		}
	}, nil
}

func (b *fakeServiceBackend) runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult {
	b.mu.Lock()
	b.xdgCalls++
	b.xdgURL = target
	fn := b.xdgFn
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, target)
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
}

func (b *fakeServiceBackend) post(fn func()) {
	b.mu.Lock()
	custom := b.postFn
	b.mu.Unlock()
	if custom != nil {
		custom(fn)
		return
	}
	fn()
}

type linuxServiceSurface struct {
	recorder
	manager *serviceManager
}

func (s *linuxServiceSurface) DesktopServices() nativeframe.DesktopServices {
	return s.manager.desktopServices()
}

func TestGTKControllerHandshakeAdvertisesClipboardAndOpenURL(t *testing.T) {
	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.gofastr.editor",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				t.Fatal(err)
			}
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return f.Command(payload)
		},
	}
	backend := newFakeServiceBackend()
	manager := newServiceManager(backend)
	t.Cleanup(manager.shutdown)
	surf := &linuxServiceSurface{manager: manager}
	c := nativeframe.NewController(renderer, app, surf, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	if !c.Started() || len(surf.alerts) != 0 {
		t.Fatalf("start failed: started=%v alerts=%v", c.Started(), surf.alerts)
	}
	if hello == nil {
		t.Fatal("missing hello command")
	}
	if hello.Renderer != RendererName {
		t.Fatalf("renderer = %q, want %q", hello.Renderer, RendererName)
	}
	if hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) {
		t.Fatalf("clipboard advertisement: cap=%q ops=%v", hello.Capabilities[nativeui.CapabilityClipboard], hello.Operations[nativeui.CapabilityClipboard])
	}
	if hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("open-url advertisement: cap=%q ops=%v", hello.Capabilities[nativeui.CapabilityOpenURL], hello.Operations[nativeui.CapabilityOpenURL])
	}
	if _, err := nativeui.Negotiate(*hello); err != nil {
		t.Fatalf("nativeui.Negotiate rejected GTK hello: %v", err)
	}
}

func TestClipboardWriteValidationAndOwnership(t *testing.T) {
	backend := newFakeServiceBackend()
	backend.clipboardText = "existing clipboard"
	manager := newServiceManager(backend)
	defer manager.shutdown()
	services := manager.desktopServices()

	// Invalid writes are rejected before touching the system clipboard.
	for name, bad := range map[string]string{
		"oversized":    strings.Repeat("a", sharing.MaxTextBytes+1),
		"invalid UTF8": "hello\xffworld",
		"NUL byte":     "hello\x00world",
	} {
		if services.WriteClipboard(bad) {
			t.Errorf("%s: accepted invalid clipboard write", name)
		}
	}
	if backend.clipboardTouched || backend.clipboardText != "existing clipboard" {
		t.Fatalf("invalid write touched clipboard: touched=%v text=%q", backend.clipboardTouched, backend.clipboardText)
	}

	// Exact 64 KiB boundary write succeeds.
	maxUTF8 := strings.Repeat("é", sharing.MaxTextBytes/2)
	if !services.WriteClipboard(maxUTF8) || backend.clipboardText != maxUTF8 {
		t.Fatalf("64 KiB clipboard write failed: len=%d", len(backend.clipboardText))
	}

	// Empty write clears the clipboard.
	if !services.WriteClipboard("") || backend.clipboardText != "" {
		t.Fatalf("empty write did not clear clipboard: %q", backend.clipboardText)
	}

	// Missing owner refuses without touching the clipboard.
	backend.clipboardTouched = false
	backend.activeOwner = 0
	if services.WriteClipboard("hello") || backend.clipboardTouched {
		t.Fatalf("missing owner wrote clipboard: touched=%v", backend.clipboardTouched)
	}

	// Closed manager refuses without touching the clipboard.
	backend.activeOwner = 0x1001
	manager.shutdown()
	if services.WriteClipboard("hello") || backend.clipboardTouched {
		t.Fatalf("closed manager wrote clipboard: touched=%v", backend.clipboardTouched)
	}
}

func TestClipboardReadOutcomesAndBounds(t *testing.T) {
	cases := []struct {
		name        string
		owner       uintptr
		startErr    error
		input       clipboardReadInput
		wantStatus  nativeui.EffectStatus
		wantMessage string
		wantText    *string
	}{
		{
			name:        "valid UTF-8 at 64 KiB",
			owner:       0x1001,
			input:       clipboardReadInput{text: strings.Repeat("é", sharing.MaxTextBytes/2), hasText: true},
			wantStatus:  nativeui.EffectCompleted,
			wantMessage: "Read text from the clipboard.",
			wantText:    ptrString(strings.Repeat("é", sharing.MaxTextBytes/2)),
		},
		{
			name:        "empty text",
			owner:       0x1001,
			input:       clipboardReadInput{text: "", hasText: true},
			wantStatus:  nativeui.EffectCompleted,
			wantMessage: "The clipboard text is empty.",
			wantText:    ptrString(""),
		},
		{
			name:        "no text format",
			owner:       0x1001,
			input:       clipboardReadInput{hasText: false},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "The clipboard contains no text.",
		},
		{
			name:        "not supported error",
			owner:       0x1001,
			input:       clipboardReadInput{err: errClipboardNoText},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "The clipboard contains no text.",
		},
		{
			name:        "oversized flag from C scan",
			owner:       0x1001,
			input:       clipboardReadInput{tooLong: true, hasText: true},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "Clipboard text exceeds 64 KiB.",
		},
		{
			name:        "oversized Go string",
			owner:       0x1001,
			input:       clipboardReadInput{text: strings.Repeat("a", sharing.MaxTextBytes+1), hasText: true},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "Clipboard text exceeds 64 KiB.",
		},
		{
			name:        "invalid UTF-8",
			owner:       0x1001,
			input:       clipboardReadInput{text: "bad\xffutf8", hasText: true},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "The clipboard contains invalid text.",
		},
		{
			name:        "embedded NUL",
			owner:       0x1001,
			input:       clipboardReadInput{text: "a\x00b", hasText: true},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "The clipboard contains invalid text.",
		},
		{
			name:        "owner unavailable",
			owner:       0,
			wantStatus:  nativeui.EffectUnsupported,
			wantMessage: "The app window is unavailable for clipboard access.",
		},
		{
			name:        "start error owner unavailable",
			owner:       0x1001,
			startErr:    errClipboardOwnerUnavailable,
			wantStatus:  nativeui.EffectUnsupported,
			wantMessage: "The app window is unavailable for clipboard access.",
		},
		{
			name:        "read error",
			owner:       0x1001,
			input:       clipboardReadInput{err: errClipboardReadFailed},
			wantStatus:  nativeui.EffectFailed,
			wantMessage: "Could not read text from the clipboard.",
		},
		{
			name:        "cancelled error",
			owner:       0x1001,
			input:       clipboardReadInput{cancelled: true},
			wantStatus:  nativeui.EffectCancelled,
			wantMessage: "Clipboard read was cancelled.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend := newFakeServiceBackend()
			backend.activeOwner = tc.owner
			backend.readStartErr = tc.startErr
			manager := newServiceManager(backend)
			defer manager.shutdown()
			services := manager.desktopServices()

			var outcomes []nativeui.ServiceResult
			services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
				outcomes = append(outcomes, res)
			})
			if backend.readDone != nil {
				backend.readDone(tc.input)
				// Duplicate callback must not settle twice.
				backend.readDone(clipboardReadInput{text: "late", hasText: true})
			}
			if len(outcomes) != 1 {
				t.Fatalf("got %d outcomes, want 1: %+v", len(outcomes), outcomes)
			}
			got := outcomes[0]
			if got.Status != tc.wantStatus || got.Message != tc.wantMessage {
				t.Fatalf("got (%s, %q), want (%s, %q)", got.Status, got.Message, tc.wantStatus, tc.wantMessage)
			}
			if tc.wantText == nil {
				if got.Clipboard != nil {
					t.Fatalf("expected nil clipboard payload, got %+v", got.Clipboard)
				}
			} else if got.Clipboard == nil || got.Clipboard.Text != *tc.wantText {
				t.Fatalf("clipboard payload = %+v, want %q", got.Clipboard, *tc.wantText)
			}
		})
	}
}

func TestClipboardReadCancelOnOwnerCloseAndShutdown(t *testing.T) {
	backend := newFakeServiceBackend()
	const sheetOwner uintptr = 0x2002
	backend.activeOwner = sheetOwner
	manager := newServiceManager(backend)
	services := manager.desktopServices()

	var outcomes []nativeui.ServiceResult
	services.ReadClipboardAsync(t.Context(), func(res nativeui.ServiceResult) {
		outcomes = append(outcomes, res)
	})
	if backend.readStarts != 1 || backend.readDone == nil {
		t.Fatal("clipboard read did not start")
	}

	// Closing the sheet cancels the read and settles once as cancelled.
	manager.cancelOwner(sheetOwner)
	if backend.readCancelCount != 1 || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled {
		t.Fatalf("after cancelOwner: cancels=%d outcomes=%+v", backend.readCancelCount, outcomes)
	}

	// Late GLib callback after sheet close must not settle again.
	backend.readDone(clipboardReadInput{text: "late clipboard", hasText: true})
	if len(outcomes) != 1 {
		t.Fatalf("late callback settled after cancelOwner: %+v", outcomes)
	}

	// Start another read on the main window, then shut down: cancelled with no callback after teardown.
	backend.activeOwner = 0x1001
	backend.readDone = nil
	var postShutdown int
	services.ReadClipboardAsync(t.Context(), func(nativeui.ServiceResult) { postShutdown++ })
	manager.shutdown()
	if backend.readCancelCount != 2 {
		t.Fatalf("shutdown did not cancel in-flight read: cancels=%d", backend.readCancelCount)
	}
	if backend.readDone != nil {
		backend.readDone(clipboardReadInput{text: "after shutdown", hasText: true})
	}
	if postShutdown != 0 {
		t.Fatalf("post-shutdown callback fired %d times", postShutdown)
	}
}

func TestExternalURLValidationAndLauncherSelection(t *testing.T) {
	t.Run("rejects invalid URLs before launcher or xdg-open", func(t *testing.T) {
		backend := newFakeServiceBackend()
		manager := newServiceManager(backend)
		defer manager.shutdown()
		services := manager.desktopServices()

		for _, bad := range []string{
			"",
			"file:///etc/passwd",
			"javascript:alert(1)",
			"mailto:user@example.com",
			"https://user:pass@example.org",
			"https://example.org/bad\nline",
			"https://example.org/bad\x00nul",
			"https://example.org/a\\b",
			"-flag-like",
			"https://example.org/" + strings.Repeat("x", 2029),
		} {
			var got nativeui.ServiceResult
			called := 0
			services.OpenURLAsync(t.Context(), bad, func(res nativeui.ServiceResult) {
				called++
				got = res
			})
			if called != 1 || got.Status != nativeui.EffectFailed {
				t.Errorf("URL %q: called=%d result=%+v, want failed", bad, called, got)
			}
		}
		if backend.launchStarts != 0 || backend.xdgCalls != 0 {
			t.Fatalf("invalid URLs reached platform launcher: gtk=%d xdg=%d", backend.launchStarts, backend.xdgCalls)
		}
	})

	t.Run("prefers GtkUriLauncher for valid HTTP and HTTPS URLs", func(t *testing.T) {
		for _, target := range []string{
			"https://example.org/docs?q=1#top",
			"http://localhost:8080/health",
			"HTTPS://example.org/path",
		} {
			backend := newFakeServiceBackend()
			manager := newServiceManager(backend)
			services := manager.desktopServices()
			var got nativeui.ServiceResult
			services.OpenURLAsync(t.Context(), target, func(res nativeui.ServiceResult) { got = res })
			if backend.launchStarts != 1 || backend.launchURL != target || backend.xdgCalls != 0 {
				t.Fatalf("%s: gtk=%d url=%q xdg=%d", target, backend.launchStarts, backend.launchURL, backend.xdgCalls)
			}
			backend.launchDone(uriLaunchInput{ok: true})
			backend.launchDone(uriLaunchInput{err: errors.New("late")})
			if got.Status != nativeui.EffectCompleted {
				t.Fatalf("%s: got %+v, want completed", target, got)
			}
			manager.shutdown()
		}
	})

	t.Run("GtkUriLauncher dismissed, failed, and unsupported fallback", func(t *testing.T) {
		// Dismissed / cancelled.
		backend := newFakeServiceBackend()
		manager := newServiceManager(backend)
		services := manager.desktopServices()
		var got nativeui.ServiceResult
		services.OpenURLAsync(t.Context(), "https://example.org/cancel", func(res nativeui.ServiceResult) { got = res })
		backend.launchDone(uriLaunchInput{cancelled: true})
		if got.Status != nativeui.EffectCancelled || backend.xdgCalls != 0 {
			t.Fatalf("cancelled: %+v xdg=%d", got, backend.xdgCalls)
		}
		manager.shutdown()

		// Failed.
		backend = newFakeServiceBackend()
		manager = newServiceManager(backend)
		services = manager.desktopServices()
		services.OpenURLAsync(t.Context(), "https://example.org/fail", func(res nativeui.ServiceResult) { got = res })
		backend.launchDone(uriLaunchInput{err: errors.New("boom")})
		if got.Status != nativeui.EffectFailed || backend.xdgCalls != 0 {
			t.Fatalf("failed: %+v xdg=%d", got, backend.xdgCalls)
		}
		manager.shutdown()

		// G_IO_ERROR_NOT_SUPPORTED falls back to xdg-open.
		backend = newFakeServiceBackend()
		done := make(chan nativeui.ServiceResult, 1)
		manager = newServiceManager(backend)
		services = manager.desktopServices()
		services.OpenURLAsync(t.Context(), "https://example.org/fallback", func(res nativeui.ServiceResult) { done <- res })
		backend.launchDone(uriLaunchInput{unsupported: true})
		select {
		case got = <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for xdg-open fallback")
		}
		if got.Status != nativeui.EffectCompleted || backend.xdgCalls != 1 || backend.xdgURL != "https://example.org/fallback" {
			t.Fatalf("fallback: got=%+v xdgCalls=%d url=%q", got, backend.xdgCalls, backend.xdgURL)
		}
		manager.shutdown()
	})

	t.Run("falls back to xdg-open when GtkUriLauncher symbols are absent", func(t *testing.T) {
		backend := newFakeServiceBackend()
		backend.hasLauncher = false
		backend.xdgFn = func(_ context.Context, _ string) nativeui.ServiceResult {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "No desktop URL launcher is available."}
		}
		done := make(chan nativeui.ServiceResult, 1)
		manager := newServiceManager(backend)
		services := manager.desktopServices()
		services.OpenURLAsync(t.Context(), "https://example.org/help", func(res nativeui.ServiceResult) { done <- res })
		select {
		case got := <-done:
			if got.Status != nativeui.EffectUnsupported || backend.launchStarts != 0 || backend.xdgCalls != 1 {
				t.Fatalf("got=%+v gtk=%d xdg=%d", got, backend.launchStarts, backend.xdgCalls)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for xdg-open result")
		}
		manager.shutdown()
	})

	t.Run("cancels in-flight URL launch on owner close", func(t *testing.T) {
		backend := newFakeServiceBackend()
		const sheetOwner uintptr = 0x3003
		backend.activeOwner = sheetOwner
		manager := newServiceManager(backend)
		defer manager.shutdown()
		services := manager.desktopServices()

		var outcomes []nativeui.ServiceResult
		services.OpenURLAsync(t.Context(), "https://example.org/slow", func(res nativeui.ServiceResult) {
			outcomes = append(outcomes, res)
		})
		manager.cancelOwner(sheetOwner)
		if backend.launchCancelCnt != 1 || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled {
			t.Fatalf("cancelOwner: cancels=%d outcomes=%+v", backend.launchCancelCnt, outcomes)
		}
		backend.launchDone(uriLaunchInput{ok: true})
		if len(outcomes) != 1 {
			t.Fatalf("late URI callback settled after cancelOwner: %+v", outcomes)
		}
	})

	t.Run("unavailable when owner window is absent", func(t *testing.T) {
		backend := newFakeServiceBackend()
		backend.activeOwner = 0
		manager := newServiceManager(backend)
		defer manager.shutdown()
		var got nativeui.ServiceResult
		manager.desktopServices().OpenURLAsync(t.Context(), "https://example.org/help", func(res nativeui.ServiceResult) { got = res })
		if got.Status != nativeui.EffectUnsupported || backend.launchStarts != 0 || backend.xdgCalls != 0 {
			t.Fatalf("missing owner: got=%+v gtk=%d xdg=%d", got, backend.launchStarts, backend.xdgCalls)
		}
	})
}

func TestXDGOpenArgsAndRunner(t *testing.T) {
	args, err := xdgOpenArgs("https://example.org/path?a=1&b=2")
	if err != nil {
		t.Fatalf("valid URL rejected: %v", err)
	}
	if !slices.Equal(args, []string{"https://example.org/path?a=1&b=2"}) {
		t.Fatalf("args = %q, want [https://example.org/path?a=1&b=2]", args)
	}
	for _, bad := range []string{"", "--help", "file:///tmp/a", "javascript:alert(1)", "https://example.org/a\nb"} {
		if _, err := xdgOpenArgs(bad); err == nil {
			t.Errorf("xdgOpenArgs(%q) succeeded, want error", bad)
		}
	}

	lookFound := func(name string) (string, error) {
		if name != "xdg-open" {
			t.Fatalf("unexpected binary lookup %q", name)
		}
		return "/usr/bin/xdg-open", nil
	}
	lookMissing := func(string) (string, error) { return "", exec.ErrNotFound }

	// Success: verifies the binary and single URL operand.
	var gotName string
	var gotArgs []string
	res := runXDGOpenCommand(context.Background(), lookFound, func(ctx context.Context, name string, args ...string) error {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			t.Error("xdg-open runner did not receive a bounded timeout")
		}
		gotName = name
		gotArgs = slices.Clone(args)
		return nil
	}, "https://example.org/open", time.Second)
	if res.Status != nativeui.EffectCompleted || gotName != "/usr/bin/xdg-open" || !slices.Equal(gotArgs, []string{"https://example.org/open"}) {
		t.Fatalf("completed: res=%+v name=%q args=%q", res, gotName, gotArgs)
	}

	// Missing binary -> unsupported.
	res = runXDGOpenCommand(context.Background(), lookMissing, func(context.Context, string, ...string) error {
		t.Fatal("runner called when xdg-open was missing")
		return nil
	}, "https://example.org/open", time.Second)
	if res.Status != nativeui.EffectUnsupported {
		t.Fatalf("missing xdg-open: %+v", res)
	}

	// Non-zero exit -> failed.
	res = runXDGOpenCommand(context.Background(), lookFound, func(context.Context, string, ...string) error {
		return errors.New("exit status 4")
	}, "https://example.org/open", time.Second)
	if res.Status != nativeui.EffectFailed {
		t.Fatalf("non-zero exit: %+v", res)
	}

	// Context cancellation -> cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	res = runXDGOpenCommand(ctx, lookFound, func(runCtx context.Context, _ string, _ ...string) error {
		cancel()
		<-runCtx.Done()
		return runCtx.Err()
	}, "https://example.org/open", time.Second)
	if res.Status != nativeui.EffectCancelled {
		t.Fatalf("cancelled: %+v", res)
	}

	// Bounded timeout -> failed (not cancelled).
	res = runXDGOpenCommand(context.Background(), lookFound, func(runCtx context.Context, _ string, _ ...string) error {
		<-runCtx.Done()
		return runCtx.Err()
	}, "https://example.org/open", 15*time.Millisecond)
	if res.Status != nativeui.EffectFailed {
		t.Fatalf("timed out: %+v", res)
	}
}

func TestInstalledXDGOpenAcceptsValidatedURL(t *testing.T) {
	installed, err := exec.LookPath("xdg-open")
	if err != nil {
		t.Skip("xdg-open unavailable")
	}
	const target = "https://example.org/path?one=1&two=2"
	dir := t.TempDir()
	stub := filepath.Join(dir, "browser")
	if err := os.WriteFile(stub, []byte(`#!/bin/sh
[ "$#" -eq 1 ] || exit 1
printf '%s\n' "$1"
`), 0700); err != nil {
		t.Fatal(err)
	}
	var output []byte
	result := runXDGOpenCommand(t.Context(), func(string) (string, error) { return installed, nil },
		func(ctx context.Context, name string, args ...string) error {
			command := exec.CommandContext(ctx, name, args...)
			command.Env = []string{
				"HOME=" + dir, "DE=generic", "BROWSER=browser", "PATH=" + dir + ":/usr/bin:/bin",
				"XDG_DATA_HOME=" + dir, "XDG_DATA_DIRS=" + dir,
				"XDG_CONFIG_HOME=" + dir, "XDG_CONFIG_DIRS=" + dir,
			}
			var err error
			output, err = command.CombinedOutput()
			return err
		}, target, 3*time.Second)
	if result.Status != nativeui.EffectCompleted || string(output) != target+"\n" {
		t.Fatalf("installed xdg-open did not pass the URL to the browser: %s, output %q", result.Status, output)
	}
}

func gtkServiceApp(t *testing.T, calls *[]framefixture.ServiceCall) App {
	t.Helper()
	// Build a nativeui app with both a main draft-backed editor and a modal sheet
	// draft-backed editor that each invoke clipboard write, clipboard read, and open-url.
	settle := func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		*calls = append(*calls, framefixture.ServiceCall{Request: req, Outcome: outcome})
		return nativeui.Result{}, nil
	}
	editorScreen := func(title, draftKey string, includeSheetAction bool) nativeui.Screen {
		actions := []nativeui.Action{
			{ID: "copy", Label: "Copy", Primary: true},
			{ID: "read", Label: "Read", Icon: nativeui.IconNotes},
			{ID: "open", Label: "Open", Icon: nativeui.IconInfo},
		}
		if includeSheetAction {
			actions = append(actions, nativeui.Action{ID: "sheet", Label: "Sheet"})
		}
		return nativeui.Screen{
			Title:   title,
			Actions: actions,
			Form: &nativeui.Form{
				Fields: []nativeui.Field{
					{Key: "body", Kind: "multiline", Label: "Text", Value: "initial"},
					{Key: "url", Kind: "text", Label: "URL", Value: "https://example.org/docs", Required: true},
				},
				Draft: &nativeui.Draft{Key: draftKey},
			},
		}
	}
	serviceActions := map[string]nativeui.Handle{
		"copy": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: req.Values["body"]}}}, nil
		},
		"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}}, nil
		},
		"open": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "open", OpenURL: &links.Open{URL: req.Values["url"]}}}, nil
		},
	}
	rootActions := map[string]nativeui.Handle{
		"copy": serviceActions["copy"],
		"read": serviceActions["read"],
		"open": serviceActions["open"],
		"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
		},
	}
	built, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return editorScreen("Main", "main", true), nil
			},
			Actions:  rootActions,
			Services: map[string]nativeui.ServiceRespond{"copy": settle, "read": settle, "open": settle},
		},
		nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return editorScreen("Sheet", "sheet", false), nil
			},
			Actions:  serviceActions,
			Services: map[string]nativeui.ServiceRespond{"copy": settle, "read": settle, "open": settle},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var rt *nativeui.Runtime
	return App{
		Name: "GTK Services", ID: "dev.gofastr.gtkservices",
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(built, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Stop:    func() error { return nil },
		Root:    built.Root,
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
}

func startGTKServiceEditors(t *testing.T, run func(func() func()), calls *[]framefixture.ServiceCall) (*nativeframe.Controller, *linuxServiceSurface, *fakeServiceBackend) {
	t.Helper()
	app := gtkServiceApp(t, calls)
	backend := newFakeServiceBackend()
	manager := newServiceManager(backend)
	t.Cleanup(manager.shutdown)
	surf := &linuxServiceSurface{manager: manager}
	c := nativeframe.NewController(renderer, app, surf, run)
	c.Start(t.TempDir())
	t.Cleanup(func() {
		if err := c.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return c, surf, backend
}

func TestGTKMainWindowAndSheetServicesPreserveDrafts(t *testing.T) {
	const mainWin uintptr = 0x1001
	const sheetWin uintptr = 0x2002
	var calls []framefixture.ServiceCall
	c, surf, backend := startGTKServiceEditors(t, func(work func() func()) { work()() }, &calls)

	// 1. Main window: edit draft, write clipboard, read clipboard, open URL (cancelled & completed).
	initialMain, _ := c.State(0)
	c.Edit(0, "body", "main draft text")
	c.Action(0, "copy")
	if backend.lastWriteOwner != mainWin || backend.clipboardText != "main draft text" || len(calls) != 1 || calls[0].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("main copy: owner=%x text=%q calls=%+v", backend.lastWriteOwner, backend.clipboardText, calls)
	}
	c.Action(0, "read")
	if !c.Busy() || backend.lastReadOwner != mainWin {
		t.Fatalf("main read did not start on main window: busy=%v owner=%x", c.Busy(), backend.lastReadOwner)
	}
	backend.readDone(clipboardReadInput{text: "pasted from linux", hasText: true})
	if c.Busy() || len(calls) != 2 || calls[1].Outcome.Clipboard == nil || calls[1].Outcome.Clipboard.Text != "pasted from linux" {
		t.Fatalf("main read settlement: busy=%v calls=%+v", c.Busy(), calls)
	}
	c.Action(0, "open")
	backend.launchDone(uriLaunchInput{cancelled: true})
	if c.Busy() || len(calls) != 3 || calls[2].Outcome.Status != nativeui.EffectCancelled {
		t.Fatalf("main open cancelled: busy=%v calls=%+v", c.Busy(), calls)
	}
	afterMain, _ := c.State(0)
	if afterMain.Instance != initialMain.Instance || !afterMain.Dirty || afterMain.Values["body"] != "main draft text" {
		t.Fatalf("main draft lost across services: %+v", afterMain)
	}

	// 2. Modal sheet: open sheet, edit draft, run clipboard & URL services owned by sheet window.
	c.Action(0, "sheet")
	v := mapFrame(c.Frame(false))
	if v.Sheet == nil {
		t.Fatal("sheet did not open")
	}
	backend.activeOwner = sheetWin
	sheetLevel := v.Sheet.Content.Level
	initialSheet, _ := c.State(sheetLevel)
	c.Edit(sheetLevel, "body", "sheet draft text")

	c.Action(sheetLevel, "copy")
	if backend.lastWriteOwner != sheetWin || backend.clipboardText != "sheet draft text" || len(calls) != 4 {
		t.Fatalf("sheet copy: owner=%x text=%q calls=%d", backend.lastWriteOwner, backend.clipboardText, len(calls))
	}
	c.Action(sheetLevel, "open")
	if !c.Busy() || backend.launchOwner != sheetWin || backend.launchURL != "https://example.org/docs" {
		t.Fatalf("sheet open: busy=%v owner=%x url=%q", c.Busy(), backend.launchOwner, backend.launchURL)
	}
	backend.launchDone(uriLaunchInput{ok: true})
	if c.Busy() || len(calls) != 5 || calls[4].Outcome.Status != nativeui.EffectCompleted {
		t.Fatalf("sheet open settlement: busy=%v calls=%+v", c.Busy(), calls)
	}

	// Sheet read cancelled when sheet closes settles cleanly without corrupting draft.
	c.Action(sheetLevel, "read")
	if !c.Busy() || backend.lastReadOwner != sheetWin {
		t.Fatalf("sheet read did not start on sheet window: busy=%v owner=%x", c.Busy(), backend.lastReadOwner)
	}
	c.CloseSheet()
	if c.Busy() || len(calls) != 6 || calls[5].Outcome.Status != nativeui.EffectCancelled {
		t.Fatalf("sheet read cancel: busy=%v calls=%+v", c.Busy(), calls)
	}
	// Late callback after cancel is ignored.
	backend.readDone(clipboardReadInput{text: "late", hasText: true})
	if len(calls) != 6 {
		t.Fatalf("late sheet read callback settled twice: %d", len(calls))
	}

	afterSheet, _ := c.State(sheetLevel)
	if afterSheet.Instance != initialSheet.Instance || !afterSheet.Dirty || afterSheet.Values["body"] != "sheet draft text" {
		t.Fatalf("sheet draft lost across services: %+v", afterSheet)
	}
	if surf.asked != 1 || backend.readCancelCount != 1 {
		t.Fatalf("sheet close must cancel once and ask about its draft: questions=%d, cancellations=%d", surf.asked, backend.readCancelCount)
	}
	c.Action(sheetLevel, "open")
	c.Edit(sheetLevel, "url", "")
	c.CloseSheet()
	kept, _ := c.State(sheetLevel)
	if c.Busy() || c.Frame(false).Sheet == nil || !kept.Dirty || kept.Values["url"] != "" || kept.Values["body"] != "sheet draft text" ||
		backend.launchCancelCnt != 1 || len(calls) != 7 || calls[6].Outcome.Status != nativeui.EffectCancelled ||
		calls[6].Request.Values["url"] != "https://example.org/docs" || surf.asked != 2 {
		t.Fatalf("sheet close did not settle its URL and preserve the invalid draft: state=%+v, calls=%d, cancels=%d, prompts=%d",
			kept, len(calls), backend.launchCancelCnt, surf.asked)
	}
	surf.keep = "discard"
	c.CloseSheet()
	if c.Frame(false).Sheet != nil {
		t.Fatal("second sheet close did not discard its draft and finish")
	}
	backend.launchDone(uriLaunchInput{ok: true})
	if len(calls) != 7 {
		t.Fatal("late sheet URL result settled twice")
	}
	backend.activeOwner = mainWin
	surf.keep = ""
	c.Action(0, "open")
	c.Edit(0, "url", "")
	closed := false
	c.Close(func() { closed = true })
	kept, _ = c.State(0)
	if c.Busy() || closed || !kept.Dirty || kept.Values["url"] != "" || kept.Values["body"] != "main draft text" ||
		surf.asked != 4 || backend.launchCancelCnt != 2 || len(calls) != 8 || calls[7].Outcome.Status != nativeui.EffectCancelled ||
		calls[7].Request.Values["url"] != "https://example.org/docs" {
		t.Fatalf("window close did not settle its URL and preserve the invalid draft: busy=%v, closed=%v, state=%+v, calls=%d, cancels=%d, prompts=%d",
			c.Busy(), closed, kept, len(calls), backend.launchCancelCnt, surf.asked)
	}
	backend.launchDone(uriLaunchInput{ok: true})
	surf.keep = "discard"
	c.Close(func() { closed = true })
	if !closed || surf.asked != 5 || backend.launchCancelCnt != 2 || len(calls) != 8 {
		t.Fatalf("second window close did not discard its draft and finish: closed=%v, calls=%d, cancels=%d, prompts=%d",
			closed, len(calls), backend.launchCancelCnt, surf.asked)
	}
}

func TestGTKCloseAfterURLResultWithInvalidDraft(t *testing.T) {
	outcomes := []struct {
		name      string
		result    uriLaunchInput
		status    nativeui.EffectStatus
		holdReply bool
	}{
		{name: "success", result: uriLaunchInput{ok: true}, status: nativeui.EffectCompleted},
		{name: "failure", result: uriLaunchInput{err: errors.New("launch failed")}, status: nativeui.EffectFailed},
		{name: "cancelled", result: uriLaunchInput{cancelled: true}, status: nativeui.EffectCancelled},
		{name: "success-with-reply-in-flight", result: uriLaunchInput{ok: true}, status: nativeui.EffectCompleted, holdReply: true},
	}
	for _, owner := range []string{"window", "sheet"} {
		for _, outcome := range outcomes {
			t.Run(owner+"/"+outcome.name, func(t *testing.T) {
				var calls []framefixture.ServiceCall
				var holdNext bool
				var heldReply func()
				c, surf, backend := startGTKServiceEditors(t, func(work func() func()) {
					reply := work()
					if holdNext {
						holdNext = false
						heldReply = reply
						return
					}
					reply()
				}, &calls)
				level := 0
				closed := false
				closeEditor := func() { c.Close(func() { closed = true }) }
				if owner == "sheet" {
					c.Action(0, "sheet")
					sheet := c.Frame(false).Sheet
					if sheet == nil {
						t.Fatal("sheet did not open")
					}
					level = sheet.Pane.Level
					backend.activeOwner = 0x2002
					closeEditor = func() {
						c.CloseSheet()
						closed = c.Frame(false).Sheet == nil
					}
				}
				const target = "https://example.org/docs"
				c.Action(level, "open")
				if !c.Busy() || backend.launchOwner != backend.activeOwner || backend.launchURL != target {
					t.Fatalf("URL handoff did not start: busy=%v, owner=%x, url=%q", c.Busy(), backend.launchOwner, backend.launchURL)
				}
				c.Edit(level, "url", "")
				holdNext = outcome.holdReply
				backend.launchDone(outcome.result)
				if outcome.status != nativeui.EffectCancelled && (!c.Busy() || len(calls) != 0) {
					t.Fatalf("invalid edit settled before close: busy=%v, calls=%d", c.Busy(), len(calls))
				}
				closeEditor()
				if outcome.holdReply {
					if heldReply == nil {
						t.Fatal("service result reply was not held")
					}
					heldReply()
				}
				kept, ok := c.State(level)
				if c.Busy() || closed || surf.asked != 1 || !ok || !kept.Dirty || kept.Values["url"] != "" {
					t.Fatalf("close did not reach the leave prompt and keep the invalid draft: busy=%v, closed=%v, prompts=%d, state=%+v, calls=%d",
						c.Busy(), closed, surf.asked, kept, len(calls))
				}
				if len(calls) != 1 || calls[0].Outcome.Status != outcome.status || calls[0].Request.Values["url"] != target || backend.launchCancelCnt != 0 {
					t.Fatalf("close did not settle the observed result once with the admitted URL: calls=%+v, cancellations=%d", calls, backend.launchCancelCnt)
				}
				backend.launchDone(uriLaunchInput{ok: true})
				surf.keep = "discard"
				closeEditor()
				if c.Busy() || !closed || surf.asked != 2 || len(calls) != 1 || backend.launchStarts != 1 {
					t.Fatalf("discard did not finish close after one handoff: busy=%v, closed=%v, prompts=%d, calls=%d, launches=%d",
						c.Busy(), closed, surf.asked, len(calls), backend.launchStarts)
				}
			})
		}
	}
}

func ptrString(s string) *string { return &s }
