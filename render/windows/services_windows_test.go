package windows

import (
	"runtime"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestWindowServiceActions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	defer w.destroy()
	if services := w.DesktopServices(); services.WriteClipboard == nil || services.OpenURL == nil {
		t.Fatal("the Win32 window did not install both services")
	}
	var writes, urls []string
	var shares []sharing.Request
	w.services = nativeframe.DesktopServices{
		WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
		OpenURL:        func(url string) bool { urls = append(urls, url); return false },
		ShareText: func(title, text string, answer func(nativeui.EffectStatus)) {
			shares = append(shares, sharing.Request{Title: title, Text: text})
			answer(nativeui.EffectCancelled)
		},
	}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "draft café 🎵"
	setText(body, draft)
	click(w, w.hwnd, p.primary)
	pump(t, w)
	if !slices.Equal(writes, []string{draft}) || windowText(w.status) != "Copied to the clipboard." {
		t.Fatalf("clipboard writes %q, status %q", writes, windowText(w.status))
	}
	if len(p.commands) != 2 || p.commands[0].action != "open" {
		t.Fatal("the Open Link action is missing")
	}
	click(w, w.hwnd, p.commands[0])
	pump(t, w)
	if !slices.Equal(urls, []string{"https://example.org/help"}) || windowText(w.status) != "Could not hand off the link." || len(f.Calls) != 2 ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Status != nativeui.EffectFailed {
		t.Fatalf("URLs %q, status %q, continuations %+v", urls, windowText(w.status), f.Calls)
	}
	if p.commands[1].action != "share" {
		t.Fatal("the Share text action is missing")
	}
	click(w, w.hwnd, p.commands[1])
	pump(t, w)
	if len(shares) != 1 || shares[0].Title != "Editor text" || shares[0].Text != draft || len(f.Calls) != 3 ||
		f.Calls[2].Outcome.Status != nativeui.EffectCancelled || windowText(w.status) != "Sharing cancelled." {
		t.Fatalf("shares %+v, status %q, continuations %d", shares, windowText(w.status), len(f.Calls))
	}
	state, _ := w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || control(t, p, "body") != body || windowText(body) != draft {
		t.Fatalf("editor after services: %+v, text %q", state, windowText(body))
	}
}
