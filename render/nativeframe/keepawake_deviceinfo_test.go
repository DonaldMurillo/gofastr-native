package nativeframe

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type deviceAppFixture struct {
	runtime *nativeui.Runtime
	app     *nativeui.App
	calls   []nativeui.ServiceResult
	reloads int
}

func newDeviceAppFixture(t *testing.T) *deviceAppFixture {
	t.Helper()
	f := &deviceAppFixture{}
	settle := func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		f.calls = append(f.calls, outcome)
		return nativeui.Result{Announcement: outcome.Message}, nil
	}
	tabs := []nativeui.Tab{
		{ID: "home", Label: "Home", Route: "/"},
		{ID: "other", Label: "Other", Route: "/other"},
	}
	app, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Home", Tabs: tabs, ActiveTab: "home",
					Actions: []nativeui.Action{
						{ID: "awake", Label: "Keep awake"},
						{ID: "sleep", Label: "Allow sleep"},
						{ID: "sheet", Label: "Open sheet"},
					},
					List: &nativeui.List{Rows: []nativeui.Row{
						{ID: "dev", Title: "Device", Destination: "/device"},
						{ID: "alt", Title: "Other detail", Destination: "/alt"},
					}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
				},
				"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
				},
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"awake": settle},
		},
		nativeui.Route{
			Path: "/device",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				f.reloads++
				return nativeui.Screen{
					Title: "Device", Tabs: tabs, ActiveTab: "home", Text: "Snapshots and keep-awake",
					Actions: []nativeui.Action{
						{ID: "info", Label: "Info"},
						{ID: "battery", Label: "Battery"},
						{ID: "locale", Label: "Locale"},
						{ID: "thermal", Label: "Thermal"},
						{ID: "awake", Label: "Keep awake"},
						{ID: "sleep", Label: "Allow sleep"},
						{ID: "sheet", Label: "Open sheet"},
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
				"thermal": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}}}, nil
				},
				"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
				},
				"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
				},
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"device": settle, "awake": settle},
		},
		nativeui.Route{
			Path: "/alt",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Alt", Tabs: tabs, ActiveTab: "home", Text: "Alternate detail"}, nil
			},
		},
		nativeui.Route{
			Path: "/other",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Other", Tabs: tabs, ActiveTab: "other", Text: "Second tab"}, nil
			},
		},
		nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Sheet", Text: "Modal sheet",
					Actions: []nativeui.Action{
						{ID: "awake", Label: "Keep awake"},
						{ID: "sleep", Label: "Allow sleep"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
				},
				"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"awake": settle},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}

func (f *deviceAppFixture) toApp(intercept func(nativeui.Command)) App {
	return App{
		Name: "Device", ID: "dev.example.device",
		Start: func(string) error {
			var err error
			f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: func() string { return f.app.Root() },
		Command: func(payload string) (string, error) {
			if intercept != nil {
				var command nativeui.Command
				if err := json.Unmarshal([]byte(payload), &command); err == nil {
					intercept(command)
				}
			}
			return f.runtime.CommandJSON(context.Background(), payload)
		},
	}
}

func TestKeepAwakeAndDeviceInfoAdvertisementAndDispatch(t *testing.T) {
	f := newDeviceAppFixture(t)
	var hello *nativeui.Hello
	var awakeCalls []bool
	sampleInfo := deviceinfo.Info{Platform: "windows", Manufacturer: "Contoso", Model: "Desk", OSVersion: "10.0.22631", Locale: "en-US"}
	sampleBattery := deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC}
	sampleLocale := deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}

	surface := &serviceSurface{services: DesktopServices{
		KeepAwake: func(enabled bool) bool {
			awakeCalls = append(awakeCalls, enabled)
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
	}}
	c := NewController(testRenderer, f.toApp(func(cmd nativeui.Command) {
		if cmd.Kind == "hello" {
			hello = cmd.Hello
		}
	}), surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()

	if hello == nil ||
		hello.Capabilities[nativeui.CapabilityKeepAwake] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityKeepAwake], []string{keepawake.Set}) ||
		hello.Capabilities[nativeui.CapabilityDeviceInfo] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityDeviceInfo], []string{
			string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale),
		}) {
		t.Fatalf("unexpected hello advertisement: %+v", hello)
	}
	if len(awakeCalls) != 0 {
		t.Fatalf("discovery invoked keep-awake: %v", awakeCalls)
	}

	c.OpenRow(0, 0)
	c.Action(1, "info")
	c.Action(1, "battery")
	c.Action(1, "locale")
	if len(f.calls) != 3 ||
		f.calls[0].Status != nativeui.EffectCompleted || *f.calls[0].DeviceInfo.Info != sampleInfo ||
		f.calls[1].Status != nativeui.EffectCompleted || *f.calls[1].DeviceInfo.Battery != sampleBattery ||
		f.calls[2].Status != nativeui.EffectCompleted || *f.calls[2].DeviceInfo.Locale != sampleLocale {
		t.Fatalf("unexpected snapshot outcomes: %+v", f.calls)
	}
	// Thermal is unadvertised and refused before admission.
	c.Action(1, "thermal")
	if len(f.calls) != 3 {
		t.Fatalf("unadvertised thermal read reached continuation: %+v", f.calls)
	}
}

func TestDeviceInfoRejectsInvalidOrMismatchedSnapshots(t *testing.T) {
	services := DesktopServices{
		ReadDeviceInfo: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{
				Status:     nativeui.EffectCompleted,
				DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "windows", APILevel: 34, Locale: "en-US"}},
			}
		},
		ReadDeviceBattery: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{
				Status:     nativeui.EffectCompleted,
				DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "windows", Locale: "en-US"}},
			}
		},
		ReadDeviceLocale: func() nativeui.ServiceResult {
			return nativeui.ServiceResult{
				Status:     nativeui.EffectFailed,
				Message:    "locale failed",
				DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US"}},
			}
		},
	}

	for _, tc := range []struct {
		name   string
		op     deviceinfo.Operation
		status nativeui.EffectStatus
	}{
		{"invalid info", deviceinfo.ReadInfo, nativeui.EffectFailed},
		{"mismatched battery", deviceinfo.ReadBattery, nativeui.EffectFailed},
		{"failed locale clears payload", deviceinfo.ReadLocale, nativeui.EffectFailed},
		{"unsupported thermal", deviceinfo.ReadThermal, nativeui.EffectUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got nativeui.ServiceResult
			services.perform(nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: tc.op}}, func(outcome nativeui.ServiceResult) {
				got = outcome
			})
			if got.Status != tc.status || got.DeviceInfo != nil {
				t.Fatalf("outcome = %+v, want status %s with nil DeviceInfo", got, tc.status)
			}
		})
	}
}

func TestKeepAwakeScopingAndReleaseLifecycle(t *testing.T) {
	f := newDeviceAppFixture(t)
	var awakeCalls []bool
	allow := true
	surface := &serviceSurface{services: DesktopServices{
		KeepAwake: func(enabled bool) bool {
			awakeCalls = append(awakeCalls, enabled)
			return allow
		},
	}}
	c := NewController(testRenderer, f.toApp(nil), surface, inline)
	c.Start(t.TempDir())
	c.Frame(true)

	// Open /device in detail pane.
	c.OpenRow(0, 0)
	reloadsBefore := f.reloads
	// Explicit enable keeps awake even across the in-place reload after settlement.
	c.Action(1, "awake")
	if !slices.Equal(awakeCalls, []bool{true}) || f.reloads <= reloadsBefore {
		t.Fatalf("keep-awake did not survive in-place reload: calls=%v reloads=%d->%d", awakeCalls, reloadsBefore, f.reloads)
	}
	// Repeating enable on the same screen is idempotent.
	c.Action(1, "awake")
	if !slices.Equal(awakeCalls, []bool{true}) {
		t.Fatalf("repeated enable called host twice: %v", awakeCalls)
	}
	// Explicit release clears keep-awake; a second release is a no-op.
	c.Action(1, "sleep")
	c.Action(1, "sleep")
	if !slices.Equal(awakeCalls, []bool{true, false}) {
		t.Fatalf("explicit release sequence = %v", awakeCalls)
	}

	// Opening another row replaces /device and releases keep-awake.
	c.Action(1, "awake")
	c.OpenRow(0, 1)
	if !slices.Equal(awakeCalls, []bool{true, false, true, false}) {
		t.Fatalf("replacing detail did not release keep-awake: %v", awakeCalls)
	}

	// Opening a modal sheet over the owning screen releases keep-awake;
	// enabling inside the sheet releases when the sheet closes.
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	c.Action(1, "sheet")
	if !slices.Equal(awakeCalls, []bool{true, false, true, false, true, false}) {
		t.Fatalf("opening sheet did not release underlying keep-awake: %v", awakeCalls)
	}
	c.Action(2, "awake")
	c.CloseSheet()
	if !slices.Equal(awakeCalls, []bool{true, false, true, false, true, false, true, false}) {
		t.Fatalf("closing sheet did not release sheet keep-awake: %v", awakeCalls)
	}

	// Narrowing a wide master-detail window hides the list pane and releases its keep-awake.
	c.Frame(true)
	c.Action(0, "awake")
	c.Frame(false)
	if !slices.Equal(awakeCalls, []bool{true, false, true, false, true, false, true, false, true, false}) {
		t.Fatalf("narrowing window did not release hidden list keep-awake: %v", awakeCalls)
	}

	// Switching tabs releases keep-awake.
	c.Action(1, "awake")
	c.OpenTab(1)
	if !slices.Equal(awakeCalls, []bool{true, false, true, false, true, false, true, false, true, false, true, false}) {
		t.Fatalf("switching tabs did not release keep-awake: %v", awakeCalls)
	}

	// Back releases keep-awake on the popped screen.
	c.OpenTab(0)
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	c.Back()
	if len(awakeCalls) != 14 || awakeCalls[12] != true || awakeCalls[13] != false {
		t.Fatalf("Back did not release keep-awake: %v", awakeCalls)
	}

	// Shutdown releases active keep-awake once.
	c.OpenRow(0, 0)
	c.Action(1, "awake")
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	c.ReleaseKeepAwake()
	if len(awakeCalls) != 16 || awakeCalls[14] != true || awakeCalls[15] != false {
		t.Fatalf("Shutdown did not release keep-awake cleanly: %v", awakeCalls)
	}
}

func TestKeepAwakeCancelledOnClosedOrBackgroundScreenAndHostFailure(t *testing.T) {
	f := newDeviceAppFixture(t)
	var awakeCalls []bool
	allow := false
	surface := &serviceSurface{services: DesktopServices{
		KeepAwake: func(enabled bool) bool {
			awakeCalls = append(awakeCalls, enabled)
			return allow
		},
	}}
	c := NewController(testRenderer, f.toApp(nil), surface, inline)
	c.Start(t.TempDir())
	defer c.Shutdown()

	// Host failure returns EffectFailed and does not claim ownership.
	c.Action(0, "awake")
	if len(f.calls) != 1 || f.calls[0].Status != nativeui.EffectFailed || c.keepAwakeOwner != nil {
		t.Fatalf("failed enable state: calls=%+v owner=%v", f.calls, c.keepAwakeOwner)
	}

	// Stale/closed session returns EffectCancelled without touching the host.
	callsBefore := len(awakeCalls)
	stale := &session{closed: true}
	var outcome nativeui.ServiceResult
	c.performKeepAwake(stale, keepawake.Request{Enabled: true}, func(res nativeui.ServiceResult) { outcome = res })
	if outcome.Status != nativeui.EffectCancelled || len(awakeCalls) != callsBefore {
		t.Fatalf("stale keep-awake = %+v, calls=%d->%d", outcome, callsBefore, len(awakeCalls))
	}

	// When release fails explicitly, ownership stays so Shutdown retries release.
	allow = true
	c.Action(0, "awake")
	allow = false
	c.Action(0, "sleep")
	if f.calls[len(f.calls)-1].Status != nativeui.EffectFailed || c.keepAwakeOwner == nil {
		t.Fatalf("failed release should report failure and keep owner for retry: %+v", f.calls[len(f.calls)-1])
	}
	allow = true
	if err := c.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if awakeCalls[len(awakeCalls)-1] != false || c.keepAwakeOwner != nil {
		t.Fatalf("Shutdown did not retry releasing keep-awake: %v", awakeCalls)
	}
}

func TestKeepAwakeRetriesFailedReleaseWhileHidden(t *testing.T) {
	f := newDeviceAppFixture(t)
	var calls []bool
	hostAwake := false
	failRelease := true
	surface := &serviceSurface{services: DesktopServices{
		KeepAwake: func(enabled bool) bool {
			calls = append(calls, enabled)
			if !enabled && failRelease {
				return false
			}
			hostAwake = enabled
			return true
		},
	}}
	c := NewController(testRenderer, f.toApp(nil), surface, inline)
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	c.Action(0, "awake")
	c.SetWindowVisible(false)
	if !hostAwake || !slices.Equal(calls, []bool{true, false}) || surface.pending() != 1 {
		t.Fatalf("failed hide release: awake=%v, calls=%v, pending timers=%d", hostAwake, calls, surface.pending())
	}

	failRelease = false
	surface.fire()
	c.SetWindowVisible(true)
	if hostAwake || !slices.Equal(calls, []bool{true, false, false}) || surface.pending() != 0 {
		t.Fatalf("retry and restore: awake=%v, calls=%v, pending timers=%d", hostAwake, calls, surface.pending())
	}
}

func TestKeepAwakeWideSheetNonNavigableAndWindowVisibility(t *testing.T) {
	t.Run("modal sheet over navigable wide pane releases keep-awake", func(t *testing.T) {
		f := newDeviceAppFixture(t)
		var awakeCalls []bool
		surface := &serviceSurface{services: DesktopServices{
			KeepAwake: func(enabled bool) bool {
				awakeCalls = append(awakeCalls, enabled)
				return true
			},
		}}
		c := NewController(testRenderer, f.toApp(nil), surface, inline)
		c.Start(t.TempDir())
		defer c.Shutdown()
		c.Frame(true)

		// Root "/" has a List (navigable) at stack[0]. Opening a modal sheet puts
		// the sheet at stack[1] with sheetAt == 1 while wide == true.
		c.Action(0, "awake")
		if !slices.Equal(awakeCalls, []bool{true}) {
			t.Fatalf("expected enable on navigable root, got %v", awakeCalls)
		}
		c.Action(0, "sheet")
		if !slices.Equal(awakeCalls, []bool{true, false}) {
			t.Fatalf("modal sheet over navigable wide pane did not release keep-awake: %v", awakeCalls)
		}
	})

	t.Run("pushing over non-navigable screen in wide window releases keep-awake", func(t *testing.T) {
		var rt *nativeui.Runtime
		var awakeCalls []bool
		settle := func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
			return nativeui.Result{Announcement: outcome.Message}, nil
		}
		uiApp, err := nativeui.New("/",
			nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{
						Title: "Plain", Text: "Not navigable",
						Actions: []nativeui.Action{
							{ID: "awake", Label: "Keep awake"},
							{ID: "next", Label: "Next"},
						},
					}, nil
				},
				Actions: map[string]nativeui.Handle{
					"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
					},
					"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
						return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/next"}}, nil
					},
				},
				Services: map[string]nativeui.ServiceRespond{"awake": settle},
			},
			nativeui.Route{
				Path: "/next",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Next", Text: "Covers root"}, nil
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		app := App{
			Name: "Plain", ID: "dev.example.plain",
			Start: func(string) error {
				var err error
				rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
				return err
			},
			Stop:    func() error { return nil },
			Root:    func() string { return uiApp.Root() },
			Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
		}
		surface := &serviceSurface{services: DesktopServices{
			KeepAwake: func(enabled bool) bool {
				awakeCalls = append(awakeCalls, enabled)
				return true
			},
		}}
		c := NewController(testRenderer, app, surface, inline)
		c.Start(t.TempDir())
		defer c.Shutdown()
		c.Frame(true)

		c.Action(0, "awake")
		if !slices.Equal(awakeCalls, []bool{true}) {
			t.Fatalf("expected enable on plain root, got %v", awakeCalls)
		}
		c.Action(0, "next")
		if !slices.Equal(awakeCalls, []bool{true, false}) {
			t.Fatalf("pushing over non-navigable screen in wide window did not release keep-awake: %v", awakeCalls)
		}
	})

	t.Run("minimizing or hiding window releases keep-awake and restore does not re-acquire", func(t *testing.T) {
		f := newDeviceAppFixture(t)
		var awakeCalls []bool
		surface := &serviceSurface{services: DesktopServices{
			KeepAwake: func(enabled bool) bool {
				awakeCalls = append(awakeCalls, enabled)
				return true
			},
		}}
		c := NewController(testRenderer, f.toApp(nil), surface, inline)
		c.Start(t.TempDir())
		defer c.Shutdown()

		c.Action(0, "awake")
		if !slices.Equal(awakeCalls, []bool{true}) {
			t.Fatalf("expected enable, got %v", awakeCalls)
		}
		c.SetWindowVisible(false)
		c.SetWindowVisible(false) // idempotent
		if !slices.Equal(awakeCalls, []bool{true, false}) {
			t.Fatalf("hiding window did not release keep-awake once: %v", awakeCalls)
		}
		// Requests arriving while hidden settle as cancelled without enabling.
		callsBefore := len(f.calls)
		c.Action(0, "awake")
		if len(f.calls) != callsBefore+1 || f.calls[len(f.calls)-1].Status != nativeui.EffectCancelled || len(awakeCalls) != 2 {
			t.Fatalf("hidden window admitted keep-awake: outcome=%+v calls=%v", f.calls[len(f.calls)-1], awakeCalls)
		}
		// Restoring the window does not re-acquire automatically; a fresh action can.
		c.SetWindowVisible(true)
		if !slices.Equal(awakeCalls, []bool{true, false}) {
			t.Fatalf("restoring window unexpectedly re-acquired keep-awake: %v", awakeCalls)
		}
		c.Action(0, "awake")
		if !slices.Equal(awakeCalls, []bool{true, false, true}) || f.calls[len(f.calls)-1].Status != nativeui.EffectCompleted {
			t.Fatalf("fresh action after restore failed: calls=%v outcome=%+v", awakeCalls, f.calls[len(f.calls)-1])
		}
	})
}
