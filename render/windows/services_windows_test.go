package windows

import (
	"context"
	"runtime"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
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
	if services := w.DesktopServices(); services.ReadClipboard == nil || services.WriteClipboard == nil ||
		services.ReadClipboardImage == nil || services.WriteClipboardImage == nil || services.OpenURL == nil ||
		services.ReadClipboardFiles == nil || services.WriteClipboardFiles == nil ||
		services.KeepAwake == nil || services.ReadDeviceInfo == nil || services.ReadDeviceBattery == nil || services.ReadDeviceLocale == nil {
		t.Fatal("the Win32 window did not install the desktop services")
	}
	var writes, urls []string
	var reads int
	const sample = "clipboard sample"
	var shares []sharing.Request
	w.services = nativeframe.DesktopServices{
		ReadClipboard: func() nativeui.ServiceResult {
			reads++
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: sample}, Message: "Read text from the clipboard."}
		},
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
	if len(p.commands) != 3 || p.commands[0].action != "open" || p.commands[1].action != "read" || p.commands[2].action != "share" {
		t.Fatal("the Open Link, Read Clipboard or Share text action is missing")
	}
	click(w, w.hwnd, p.commands[0])
	pump(t, w)
	if !slices.Equal(urls, []string{"https://example.org/help"}) || windowText(w.status) != "Could not hand off the link." || len(f.Calls) != 2 ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Status != nativeui.EffectFailed {
		t.Fatalf("URLs %q, status %q, continuations %+v", urls, windowText(w.status), f.Calls)
	}
	if reads != 0 {
		t.Fatal("another action read the clipboard")
	}
	click(w, w.hwnd, p.commands[1])
	pump(t, w)
	if reads != 1 || len(f.Calls) != 3 || f.Calls[2].Outcome.Clipboard == nil ||
		f.Calls[2].Outcome.Clipboard.Text != sample || windowText(w.status) != "Read text from the clipboard." {
		t.Fatal("the clipboard read did not settle through the Win32 window")
	}
	click(w, w.hwnd, p.commands[2])
	pump(t, w)
	if len(shares) != 1 || shares[0].Title != "Editor text" || shares[0].Text != draft || len(f.Calls) != 4 ||
		f.Calls[3].Outcome.Status != nativeui.EffectCancelled || windowText(w.status) != "Sharing cancelled." {
		t.Fatalf("shares %+v, status %q, continuations %d", shares, windowText(w.status), len(f.Calls))
	}
	state, _ := w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || control(t, p, "body") != body || windowText(body) != draft {
		t.Fatalf("editor after services: %+v, text %q", state, windowText(body))
	}
}

func TestWindowKeepAwakeAndDeviceInfo(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var outcomes []nativeui.ServiceResult
	var rt *nativeui.Runtime
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Device", Text: "Windows device services",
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
	app := App{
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
	w, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	var awakeCalls []bool
	realKeepAwake := w.services.KeepAwake
	w.services.KeepAwake = func(enabled bool) bool {
		awakeCalls = append(awakeCalls, enabled)
		return realKeepAwake(enabled)
	}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)

	for _, action := range []string{"info", "battery", "locale", "awake"} {
		w.controller.Action(0, action)
		pump(t, w)
	}
	if len(outcomes) != 4 {
		t.Fatalf("outcomes = %d, want 4", len(outcomes))
	}
	if outcomes[0].Status != nativeui.EffectCompleted || outcomes[0].DeviceInfo.Info.Platform != "windows" ||
		outcomes[1].Status != nativeui.EffectCompleted || outcomes[1].DeviceInfo.Battery == nil ||
		outcomes[2].Status != nativeui.EffectCompleted || outcomes[2].DeviceInfo.Locale == nil ||
		outcomes[3].Status != nativeui.EffectCompleted {
		t.Fatalf("unexpected Win32 outcomes: %+v", outcomes)
	}
	if !slices.Equal(awakeCalls, []bool{true}) {
		t.Fatalf("keep-awake calls before close = %v", awakeCalls)
	}
	// Closing the window releases keep-awake on the window thread.
	w.close()
	if !slices.Equal(awakeCalls, []bool{true, false}) {
		t.Fatalf("keep-awake calls after close = %v", awakeCalls)
	}
}
