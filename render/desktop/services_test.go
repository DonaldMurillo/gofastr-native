package desktop

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestScreenServiceActions(t *testing.T) {
	services := platformServices(nil)
	windows := runtime.GOOS == "windows"
	darwin := runtime.GOOS == "darwin"
	if (services.ReadClipboard != nil) != windows || (services.WriteClipboard != nil) != windows ||
		(services.ReadClipboardImage != nil) != windows || (services.WriteClipboardImage != nil) != windows ||
		(services.OpenURL != nil) != windows || (services.KeepAwake != nil) != windows ||
		(services.ReadDeviceInfo != nil) != windows || (services.ReadDeviceBattery != nil) != windows ||
		(services.ReadDeviceLocale != nil) != windows ||
		(services.ReadClipboardAsync != nil) != darwin || (services.WriteClipboardAsync != nil) != darwin ||
		(services.OpenURLAsync != nil) != darwin {
		t.Fatalf("unexpected platform services on %s", runtime.GOOS)
	}
	if !windows && (services.ShareText != nil || services.ShareFiles != nil || services.PrintPDF != nil || services.RecognizeText != nil) {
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
	if reads+len(writes)+len(urls)+len(shares) != 0 {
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
	if reads != 0 {
		t.Fatal("another action read the clipboard")
	}
	h.press("pane0-do-read")
	if reads != 1 || len(f.Calls) != 3 || f.Calls[2].Outcome.Clipboard == nil ||
		f.Calls[2].Outcome.Clipboard.Text != sample || h.status() != "Read text from the clipboard." {
		t.Fatal("the clipboard read did not settle through the GPU window")
	}
	state, _ := h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance || state.Values["url"] != url || state.Values["body"] != "" {
		t.Fatalf("editor after services: %+v", state)
	}
	h.typeInto("pane0-field-body", "draft to share")
	h.press("pane0-do-share")
	if len(shares) != 1 || shares[0].Title != "Editor text" || shares[0].Text != "draft to share" || len(f.Calls) != 4 ||
		h.status() != "Text handed to the share chooser. Delivery is unconfirmed." {
		t.Fatalf("shares %+v, status %q, continuations %d, frame %+v", shares, h.status(), len(f.Calls), h.w.controller.Frame(true))
	}
	state, _ = h.w.controller.State(0)
	if !state.Dirty || state.Instance != initial.Instance || state.Values["body"] != "draft to share" {
		t.Fatalf("editor after sharing: %+v", state)
	}
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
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
	if len(outcomes) != 4 ||
		*outcomes[0].DeviceInfo.Info != sampleInfo ||
		*outcomes[1].DeviceInfo.Battery != sampleBattery ||
		*outcomes[2].DeviceInfo.Locale != sampleLocale ||
		outcomes[3].Status != nativeui.EffectCompleted {
		t.Fatalf("unexpected GPU outcomes: %+v", outcomes)
	}
	t.Setenv("NO_AT_BRIDGE", "1")
	if !slices.Equal(awakeCalls, []bool{true}) {
		t.Fatalf("keep-awake calls before teardown = %v", awakeCalls)
	}
	// Minimizing or hiding the GPU window during Update releases keep-awake;
	// restoring does not re-acquire it until a fresh action asks.
	ctx, cancel := context.WithCancel(context.Background())
	gw, err := newGPUWindow(ctx, h.w.view)
	if err != nil {
		t.Fatal(err)
	}
	visible := true
	gw.windowVisible = func() bool { return visible }
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update while visible = %v", err)
	}
	if !slices.Equal(awakeCalls, []bool{true}) {
		t.Fatalf("keep-awake calls while visible = %v", awakeCalls)
	}
	visible = false
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update while hidden = %v", err)
	}
	if !slices.Equal(awakeCalls, []bool{true, false}) {
		t.Fatalf("keep-awake calls after GPU hide = %v", awakeCalls)
	}
	visible = true
	if err := gw.Update(); err != nil {
		t.Fatalf("gpuWindow.Update after restore = %v", err)
	}
	if !slices.Equal(awakeCalls, []bool{true, false}) {
		t.Fatalf("keep-awake calls after GPU restore = %v", awakeCalls)
	}
	// A fresh action after restore enables keep-awake, and gpuWindow.Update's
	// exit path invokes teardown before Ebiten terminates and before Shutdown.
	h.w.controller.Action(0, "awake")
	if !slices.Equal(awakeCalls, []bool{true, false, true}) {
		t.Fatalf("keep-awake calls after re-enable = %v", awakeCalls)
	}
	failedReleases = 1
	cancel()
	if err := gw.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("gpuWindow.Update on cancelled context = %v, want ebiten.Termination", err)
	}
	want := []bool{true, false, true, false, false}
	if !slices.Equal(awakeCalls, want) {
		t.Fatalf("keep-awake calls after gpuWindow.Update exit = %v, want %v", awakeCalls, want)
	}
	if err := h.w.controller.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(awakeCalls, want) {
		t.Fatalf("keep-awake calls after Shutdown = %v, want no extra call", awakeCalls)
	}

	t.Run("pending release fails on exit", func(t *testing.T) {
		h := newWindow(t)
		awakeCalls = nil
		failedReleases = 3
		h.w.controller.Action(0, "awake")
		h.w.controller.SetWindowVisible(false)
		if len(h.timers) != 1 || !slices.Equal(awakeCalls, []bool{true, false}) {
			t.Fatalf("hide left %d timers and keep-awake calls %v, want one pending release", len(h.timers), awakeCalls)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		gw := &gpuWindow{ctx: ctx, current: h.w.view()}
		if err := gw.Update(); err == nil || err.Error() != "could not release keep-awake before the window closed" || errors.Is(err, ebiten.Termination) {
			t.Fatalf("gpuWindow.Update on persistent release failure = %v, want a keep-awake error", err)
		}
		want := []bool{true, false, false, false}
		if len(h.timers) != 1 || !slices.Equal(awakeCalls, want) {
			t.Fatalf("exit left %d timers and keep-awake calls %v, want one cancelled timer and calls %v", len(h.timers), awakeCalls, want)
		}
		h.timers[0]()
		h.w.drain()
		if err := h.w.controller.Shutdown(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(awakeCalls, want) {
			t.Fatalf("keep-awake calls after the timer and Shutdown = %v, want %v", awakeCalls, want)
		}
	})
}
