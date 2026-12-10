package desktop

import (
	"runtime"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestScreenServiceActions(t *testing.T) {
	services := platformServices()
	windows := runtime.GOOS == "windows"
	if (services.WriteClipboard != nil) != windows || (services.OpenURL != nil) != windows {
		t.Fatalf("unexpected platform services on %s", runtime.GOOS)
	}

	f := framefixture.NewServices(t)
	app := nativeframe.App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	h := &screensHarness{t: t, w: newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)}
	var writes, urls []string
	h.w.services = nativeframe.DesktopServices{
		WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
		OpenURL:        func(url string) bool { urls = append(urls, url); return true },
	}
	h.refresh()
	initial, _ := h.w.controller.State(0)
	if len(writes)+len(urls) != 0 {
		t.Fatal("the first draw performed a service")
	}
	h.typeInto("pane0-field-body", "")
	h.press("pane0-do-copy")
	if !slices.Equal(writes, []string{""}) || h.status() != "Clipboard cleared." {
		t.Fatalf("clipboard writes %q, status %q", writes, h.status())
	}
	h.typeInto("pane0-field-url", "file:///example")
	h.press("pane0-do-open")
	if len(urls) != 0 || len(f.Calls) != 1 {
		t.Fatal("an invalid URL reached the host or its continuation")
	}
	const url = "https://example.org/help?q=a%20b#topic"
	h.typeInto("pane0-field-url", url)
	h.press("pane0-do-open")
	if !slices.Equal(urls, []string{url}) || h.status() != "Link handed to the system." || len(f.Calls) != 2 ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Status != nativeui.EffectCompleted {
		frame := h.w.controller.Frame(true)
		t.Fatalf("URLs %q, status %q, editor status %q, continuations %+v", urls, h.status(), frame.Panes[0].Form.Status, f.Calls)
	}
	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance || state.Values["url"] != url || state.Values["body"] != "" {
		t.Fatalf("editor after services: %+v", state)
	}
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
}
