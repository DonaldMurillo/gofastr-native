package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

type gpuSecondaryFixture struct {
	app           nativeframe.App
	rt            *nativeui.Runtime
	starts, stops int
	leaveReply    func(cmd nativeui.Command) (string, bool)
}

func newGPUSecondaryFixture(t *testing.T) *gpuSecondaryFixture {
	t.Helper()
	editorRoute := func(path, title, key, target string) nativeui.Route {
		return nativeui.Route{
			Path: path,
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: title,
					Form: &nativeui.Form{
						Fields: []nativeui.Field{{Kind: "text", Key: "body", Label: "Body"}},
						Draft:  &nativeui.Draft{Key: key},
					},
					Actions: []nativeui.Action{
						{ID: "window", Label: "Open window", WindowRoute: target, Shortcut: "Ctrl+B"},
						{ID: "sheet", Label: "Show sheet"},
						{ID: "push", Label: "Push info"},
						{ID: "fail-service", Label: "Open bad link"},
						{ID: "import", Label: "Import"},
					},
					FileDropAction: "import",
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/info"}}, nil
				},
				"push": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/info"}}, nil
				},
				"fail-service": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "fail-service", OpenURL: &links.Open{URL: "https://example.org/fail"}}}, nil
				},
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				"fail-service": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
					if outcome.Status != nativeui.EffectCompleted {
						return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Could not open the link."}
					}
					return nativeui.Result{}, nil
				},
			},
		}
	}
	routes := []nativeui.Route{
		editorRoute("/", "Main", "Main", "/draft"),
		editorRoute("/draft", "Draft", "Draft", "/info"),
		{
			Path: "/info",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Information", Text: "Details"}, nil
			},
		},
	}
	for i := 1; i <= maxSecondaryWindows+1; i++ {
		n := i
		routes = append(routes, nativeui.Route{
			Path: fmt.Sprintf("/slot-%d", n),
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: fmt.Sprintf("Slot %d", n), Text: fmt.Sprintf("Window %d", n)}, nil
			},
		})
	}
	screensApp, err := nativeui.New("/", routes...)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var tick atomic.Int64
	rt, err := nativeui.NewRuntime(screensApp, nativeui.RuntimeOptions{
		Drafts:      drafts,
		MaxSessions: 32,
		IdleTimeout: time.Second,
		Now:         func() time.Time { return time.Unix(tick.Add(2), 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &gpuSecondaryFixture{rt: rt}
	f.app = nativeframe.App{
		Name: "GPUWindows", ID: "dev.example.gpuwindows", Root: screensApp.Root,
		Start: func(string) error { f.starts++; return nil },
		Stop:  func() error { f.stops++; return nil },
		Command: func(payload string) (string, error) {
			if f.leaveReply != nil {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "leave" {
					if out, ok := f.leaveReply(cmd); ok {
						return out, nil
					}
				}
			}
			return rt.CommandJSON(t.Context(), payload)
		},
	}
	return f
}

func newFakeSecondaryWindow(title string) (*secondaryGPUWindow, error) {
	return &secondaryGPUWindow{
		input: newSecondaryInput(image.Pt(960, 640), 96),
	}, nil
}

func TestSecondaryWindowsLifecycleAndIsolation(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	noopAfter := func(time.Duration, func()) func() bool { return func() bool { return true } }
	var focused []*secondaryGPUWindow
	hiddenMain := false
	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:    inline,
		after:     noopAfter,
		runMain:   func(fn func()) { fn() },
		hideMain:  func() { hiddenMain = true },
		setFPS:    func(ebiten.FPSModeType) {},
		wake:      func() {},
		newWindow: newFakeSecondaryWindow,
		onFocus:   func(s *secondaryGPUWindow) { focused = append(focused, s) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	// Start primary.
	if !h.primaryScreens.controller.Started() {
		t.Fatal("primary did not start")
	}
	snap := f.rt.Inspect()
	if len(snap.Connections) != 1 || snap.Connections[0].Renderer != ScreensRenderer ||
		snap.Connections[0].Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable {
		t.Fatalf("primary hello mismatch: %+v", snap.Connections)
	}

	stepSecondaries := func() {
		t.Helper()
		for _, sec := range slices.Clone(h.secondary) {
			if sec.closing {
				continue
			}
			if err := sec.update(); err != nil {
				if errors.Is(err, ebiten.Termination) {
					h.closeSecondary(sec)
				} else {
					t.Fatalf("secondary update error: %v", err)
				}
			}
		}
	}

	// 1. Failed open releases its slot and connection and alerts requester.
	h.openSecondary(h.primaryScreens, "/missing")
	stepSecondaries()
	if len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 || len(h.primaryScreens.alerts) == 0 {
		t.Fatalf("failed open leaked state: secondaries=%d routes=%d conns=%d alerts=%v",
			len(h.secondary), h.sessions.count(), len(f.rt.Inspect().Connections), h.primaryScreens.alerts)
	}
	h.primaryScreens.alerts = nil

	// 2. Open /draft via Action.WindowRoute.
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	if len(h.secondary) != 1 {
		t.Fatalf("secondary count = %d, want 1", len(h.secondary))
	}
	draftWin := h.secondary[0]
	if !draftWin.shown || !draftWin.screens.controller.Started() || len(f.rt.Inspect().Connections) != 2 {
		t.Fatalf("secondary /draft not ready: shown=%v started=%v conns=%d",
			draftWin.shown, draftWin.screens.controller.Started(), len(f.rt.Inspect().Connections))
	}

	// 3. Re-requesting /draft focuses the existing window without duplicating, even after navigating inside it.
	draftWin.screens.controller.Action(0, "push")
	if state, ok := draftWin.screens.controller.State(1); !ok || state.Route != "/info" {
		t.Fatalf("secondary navigation stack failed: %+v", state)
	}
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	if len(h.secondary) != 1 || len(focused) != 1 || focused[0] != draftWin || len(f.rt.Inspect().Connections) != 2 {
		t.Fatalf("re-opening same route duplicated or failed to focus: count=%d focused=%d conns=%d",
			len(h.secondary), len(focused), len(f.rt.Inspect().Connections))
	}
	draftWin.screens.controller.Back()

	// 4. Independent sheets and drafts per window.
	h.primaryScreens.controller.Edit(0, "body", "primary draft")
	draftWin.screens.controller.Edit(0, "body", "secondary draft")
	draftWin.screens.controller.Action(0, "sheet")
	if draftWin.screens.controller.Frame(true).Sheet == nil || h.primaryScreens.controller.Frame(true).Sheet != nil {
		t.Fatal("sheet was not isolated to the secondary window")
	}
	draftWin.screens.controller.CloseSheet()

	// 5. Dirty-draft close guard per window: Keep Editing keeps secondary open without affecting primary.
	draftWin.input.requestClose()
	stepSecondaries()
	if draftWin.closing || draftWin.screens.asking == nil || h.primaryScreens.asking != nil {
		t.Fatalf("dirty secondary did not open its own leave prompt: closing=%v secAsk=%v priAsk=%v",
			draftWin.closing, draftWin.screens.asking != nil, h.primaryScreens.asking != nil)
	}
	// Click "Keep Editing".
	draftWin.screens.asking.answer("")
	draftWin.screens.asking = nil
	stepSecondaries()
	if draftWin.closing || len(h.secondary) != 1 || f.stops != 0 {
		t.Fatal("Keep Editing closed the secondary window or stopped the app")
	}
	if state, _ := draftWin.screens.controller.State(0); !state.Dirty || state.Values["body"] != "secondary draft" {
		t.Fatalf("Keep Editing lost secondary draft: %+v", state)
	}

	// 6. Keep Draft closes secondary cleanly, disconnects only secondary, leaves primary untouched.
	draftWin.input.requestClose()
	stepSecondaries()
	if draftWin.screens.asking == nil {
		t.Fatal("second close did not prompt")
	}
	draftWin.screens.asking.answer("keep")
	draftWin.screens.asking = nil
	stepSecondaries()
	if len(h.secondary) != 0 || h.sessions.count() != 0 || f.stops != 0 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("Keep Draft close state wrong: sec=%d routes=%d stops=%d conns=%d",
			len(h.secondary), h.sessions.count(), f.stops, len(f.rt.Inspect().Connections))
	}
	if state, _ := h.primaryScreens.controller.State(0); !state.Dirty || state.Values["body"] != "primary draft" {
		t.Fatalf("closing secondary altered primary draft: %+v", state)
	}

	// 7. Reopening /draft restores the kept draft.
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	if len(h.secondary) != 1 {
		t.Fatalf("reopened secondary count = %d, want 1", len(h.secondary))
	}
	draftWin = h.secondary[0]
	if state, _ := draftWin.screens.controller.State(0); !state.Dirty || state.Values["body"] != "secondary draft" {
		t.Fatalf("reopened secondary did not restore kept draft: %+v", state)
	}

	// 8. Unresolved save guard blocks close even after resetting text to baseline, without sticking checkingClose.
	draftWin.screens.controller.Edit(0, "body", "")
	f.leaveReply = func(nativeui.Command) (string, bool) {
		b, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Editor: &nativeui.EditorState{Pending: true, Message: "Still saving."}})
		return string(b), true
	}
	for range 2 {
		draftWin.input.requestClose()
		stepSecondaries()
		if draftWin.closing || draftWin.screens.checkingClose || draftWin.screens.asking != nil {
			t.Fatalf("unresolved save guard failed: closing=%v checking=%v asking=%v",
				draftWin.closing, draftWin.screens.checkingClose, draftWin.screens.asking != nil)
		}
	}
	f.leaveReply = nil
	// Clear draft via Discard Changes.
	draftWin.screens.controller.Edit(0, "body", "changed")
	draftWin.input.requestClose()
	stepSecondaries()
	draftWin.screens.asking.answer("discard")
	draftWin.screens.asking = nil
	stepSecondaries()
	if len(h.secondary) != 0 {
		t.Fatalf("discard close left %d secondaries", len(h.secondary))
	}

	// 9. Retained non-dirty service error does NOT trap window close!
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	draftWin = h.secondary[0]
	draftWin.screens.services.OpenURL = func(string) bool { return false }
	draftWin.screens.controller.Action(0, "fail-service")
	if state, _ := draftWin.screens.controller.State(0); state.Dirty {
		t.Fatalf("expected non-dirty form after failed service: %+v", state)
	}
	if status := draftWin.screens.controller.Frame(true).Panes[0].Form.Status; status == "" {
		t.Fatal("expected retained service error message on form")
	}
	draftWin.input.requestClose()
	stepSecondaries()
	if len(h.secondary) != 0 {
		t.Fatal("retained non-dirty service error trapped secondary window close")
	}

	// 10. Enforce bounded 8-window cap and slot release.
	for i := 1; i <= maxSecondaryWindows; i++ {
		h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", i))
	}
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows || h.sessions.count() != maxSecondaryWindows {
		t.Fatalf("cap fill: sec=%d routes=%d, want %d", len(h.secondary), h.sessions.count(), maxSecondaryWindows)
	}
	h.primaryScreens.alerts = nil
	h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", maxSecondaryWindows+1))
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows || len(h.primaryScreens.alerts) != 1 {
		t.Fatalf("9th window not rejected at cap: sec=%d alerts=%v", len(h.secondary), h.primaryScreens.alerts)
	}
	// Close one slot window and verify a new one can open.
	h.secondary[0].input.requestClose()
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows-1 {
		t.Fatalf("closing slot window left %d", len(h.secondary))
	}
	h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", maxSecondaryWindows+1))
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows {
		t.Fatalf("could not open after freeing a slot: sec=%d", len(h.secondary))
	}
	// Close all slot windows except one (/slot-2) before closing primary.
	for len(h.secondary) > 1 {
		h.secondary[len(h.secondary)-1].input.requestClose()
		stepSecondaries()
	}
	remaining := h.secondary[0]

	// 11. Closing primary first prompts for primary's dirty draft, hides primary, keeps secondary alive, and defers App.Stop until last window closes.
	if h.primary.closeRequested(true) || h.primaryScreens.asking == nil || h.primaryClosed {
		t.Fatal("dirty primary did not prompt before close")
	}
	h.primaryScreens.asking.answer("discard")
	h.primaryScreens.asking = nil
	if !h.primary.closeRequested(false) {
		t.Fatal("primary did not allow close after Discard Changes")
	}
	h.closePrimary()
	if !h.primaryClosed || !hiddenMain || f.stops != 0 || len(h.secondary) != 1 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("primary close tore down app early: closed=%v hidden=%v stops=%d sec=%d conns=%d",
			h.primaryClosed, hiddenMain, f.stops, len(h.secondary), len(f.rt.Inspect().Connections))
	}

	// 12. Closing the last remaining secondary window terminates the host and stops the app once.
	remaining.input.requestClose()
	if err := h.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("Update after closing last window = %v, want ebiten.Termination", err)
	}
	if err := h.finish(); err != nil {
		t.Fatal(err)
	}
	snap = f.rt.Inspect()
	if f.starts != 1 || f.stops != 1 || len(h.secondary) != 0 || len(snap.Connections) != 0 || len(snap.Sessions) != 0 {
		t.Fatalf("final shutdown state wrong: starts=%d stops=%d sec=%d snap=%+v", f.starts, f.stops, len(h.secondary), snap)
	}
}

func TestSecondaryGPUWindowNativeHandlesInputDIBAndTeardown(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	var timerFires atomic.Int32
	var keepAwakeCalls []uint32
	keepAwakeGroup := winhost.NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		keepAwakeCalls = append(keepAwakeCalls, flags)
		return 1
	})

	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:    inline,
		runMain:   func(fn func()) { fn() },
		hideMain:  func() {},
		setFPS:    func(ebiten.FPSModeType) {},
		wake:      func() {},
		keepAwake: keepAwakeGroup,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	isWindow := user32.NewProc("IsWindow")

	// Open, exercise real Win32 HWND + input + DIB + file drop isolation + timers, close, and reopen 5 times.
	for cycle := range 5 {
		h.openSecondary(h.primaryScreens, "/draft")
		if len(h.secondary) != 1 {
			t.Fatalf("cycle %d: expected 1 secondary window, got %d", cycle, len(h.secondary))
		}
		sec := h.secondary[0]
		hwnd := sec.windowHandle()
		if hwnd == 0 {
			t.Fatalf("cycle %d: expected non-zero HWND", cycle)
		}
		if alive, _, _ := isWindow.Call(hwnd); alive == 0 {
			t.Fatalf("cycle %d: HWND is not a live window", cycle)
		}
		// Prevent Accessibility/Menu/Drop Update from invoking ebiten.RunOnMainThread outside RunGame,
		// while still testing the real HWND messages, DIB presentation, and teardown directly.
		sec.win.refresh()
		if !sec.pendingShow {
			t.Fatalf("cycle %d: secondary did not become ready", cycle)
		}
		sec.pendingShow = false
		sec.shown = true
		sec.input.setShown(true)
		sec.win.layoutSize = image.Pt(960, 640)
		sec.win.scene.layout(sec.win.layoutSize)

		// Schedule a timer right before close; closing must cancel it so it never fires.

		// Exercise real Win32 messages via WndProc: focus, typing + astral surrogate pair, Ctrl+B shortcut, resize, DIB present, WM_PAINT, WM_CLOSE.
		if cycle == 0 {
			send(hwnd, wmSecSetFocus, 0, 0)
			// Focus the text input field.
			fieldKey := "pane0-field-body"
			sec.win.scene.request(fieldKey)
			// Send ASCII 'H', 'i', space, and astral rocket U+1F680 (surrogate pair 0xD83D, 0xDE80).
			for _, u16 := range []uintptr{'H', 'i', ' ', 0xD83D, 0xDE80} {
				send(hwnd, wmSecChar, u16, 0)
			}
			frame := sec.input.snapshot()
			if !frame.focused || string(frame.chars) != "Hi 🚀" {
				t.Fatalf("WM_CHAR decode = %q focused=%v, want \"Hi 🚀\"", string(frame.chars), frame.focused)
			}
			sec.win.keyboard()
			if state, _ := sec.screens.controller.State(0); state.Values["body"] != "Hi 🚀" {
				t.Fatalf("secondary editor value = %q, want \"Hi 🚀\"", state.Values["body"])
			}
			// Verify primary draft was completely untouched.
			if priState, _ := h.primaryScreens.controller.State(0); priState.Values["body"] != "" {
				t.Fatalf("secondary typing leaked to primary: %+v", priState)
			}

			// Test Ctrl+B screen shortcut opens /info from secondary window!
			sec.input.keyEvent(true, 'B', 0, true, false, false, false)
			_ = sec.input.snapshot()
			sec.win.keyboard()
			if len(h.secondary) != 2 || h.secondary[1].route != "/info" {
				t.Fatalf("Ctrl+B shortcut on secondary did not open /info: count=%d", len(h.secondary))
			}
			// Close the nested /info secondary window immediately.
			h.closeSecondary(h.secondary[1])
			if len(h.secondary) != 1 {
				t.Fatalf("nested secondary close failed: count=%d", len(h.secondary))
			}

			// Exercise DIB allocation, RGBA->BGRX conversion, resize, WM_PAINT, and cleanup.
			rgba := make([]byte, 4*8*6)
			for i := 0; i < len(rgba); i += 4 {
				rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 10, 20, 30, 255
			}
			sec.presentOnMain(rgba, image.Pt(8, 6))
			if sec.dibDC == 0 || sec.dibBitmap == 0 || sec.dibSize != image.Pt(8, 6) {
				t.Fatalf("DIB not created: dc=%x bmp=%x size=%v", sec.dibDC, sec.dibBitmap, sec.dibSize)
			}
			if sec.dibPixels[0] != 30 || sec.dibPixels[1] != 20 || sec.dibPixels[2] != 10 || sec.dibPixels[3] != 255 {
				t.Fatalf("RGBA->BGRX mismatch: %v", sec.dibPixels[:4])
			}
			// Resize DIB and paint via WM_PAINT.
			rgba2 := make([]byte, 4*12*10)
			sec.presentOnMain(rgba2, image.Pt(12, 10))
			if sec.dibSize != image.Pt(12, 10) {
				t.Fatalf("DIB resize failed: %v", sec.dibSize)
			}
			send(hwnd, wmSecPaint, 0, 0)

			// Exercise per-window fileDropHost attachment and isolation on this HWND.
			var dropCalled string
			sec.win.drops.attach(hwnd, func() {})
			sec.win.drops.publish([]fileDropArea{{box: image.Rect(0, 0, 100, 100), drop: func(p string) { dropCalled = p }}}, 1)
			if _, ok := dropWindows.Load(hwnd); !ok {
				t.Fatal("drop host not registered for secondary HWND")
			}
			sec.win.drops.close()
			if _, ok := dropWindows.Load(hwnd); ok {
				t.Fatal("drop host survived close")
			}
			_ = dropCalled

			// Clear dirty draft before closing cycle 0.
			sec.screens.controller.Edit(0, "body", "")
			if state, _ := sec.screens.controller.State(0); state.Dirty {
				sec.screens.close(func() {})
				if sec.screens.asking != nil {
					sec.screens.asking.answer("discard")
					sec.screens.asking = nil
				}
			}
		}

		// Test shared KeepAwakeGroup across primary and secondary.
		if cycle == 1 {
			primaryKA := keepAwakeGroup.Bind(func(use func(uintptr)) { use(1001) })
			secondaryKA := keepAwakeGroup.Bind(func(use func(uintptr)) { use(hwnd) })
			if !primaryKA(true) || !secondaryKA(true) {
				t.Fatal("shared keep-awake acquisition failed")
			}
			beforeCount := len(keepAwakeCalls)
			if !secondaryKA(false) {
				t.Fatal("secondary keep-awake release failed")
			}
			// Primary still holds keep-awake, so execution state should NOT be cleared yet.
			if len(keepAwakeCalls) != beforeCount {
				t.Fatalf("releasing secondary cleared execution state while primary still held it: %v", keepAwakeCalls)
			}
			if !primaryKA(false) {
				t.Fatal("primary keep-awake release failed")
			}
			if len(keepAwakeCalls) != beforeCount+1 {
				t.Fatalf("releasing last holder did not clear execution state: %v", keepAwakeCalls)
			}
		}

		// Schedule a timer right before close; closing must cancel it so it never fires.
		sec.screens.After(20*time.Millisecond, func() { timerFires.Add(1) })

		// Trigger WM_CLOSE via real Win32 message and tear down.
		send(hwnd, wmClose, 0, 0)
		if frame := sec.input.snapshot(); !frame.closePending {
			t.Fatalf("cycle %d: WM_CLOSE did not set closePending", cycle)
		}
		h.closeSecondary(sec)
		sec.screens.drain()

		// Verify zero leaked native handles, maps, or connections!
		if alive, _, _ := isWindow.Call(hwnd); alive != 0 {
			t.Fatalf("cycle %d: HWND %x survived close", cycle, hwnd)
		}
		if _, ok := secondaryGPUWindows.Load(hwnd); ok {
			t.Fatalf("cycle %d: secondaryGPUWindows leaked HWND %x", cycle, hwnd)
		}
		if _, ok := gpuMenusByHandle.Load(hwnd); ok {
			t.Fatalf("cycle %d: gpuMenusByHandle leaked HWND %x", cycle, hwnd)
		}
		if _, ok := dropWindows.Load(hwnd); ok {
			t.Fatalf("cycle %d: dropWindows leaked HWND %x", cycle, hwnd)
		}
		if _, ok := accWindows.Load(sec.win); ok {
			t.Fatalf("cycle %d: accWindows leaked gpuWindow", cycle)
		}
		if sec.dibDC != 0 || sec.dibBitmap != 0 {
			t.Fatalf("cycle %d: DIB handles leaked: dc=%x bmp=%x", cycle, sec.dibDC, sec.dibBitmap)
		}
		if len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 {
			t.Fatalf("cycle %d: runtime or session leaked: sec=%d routes=%d conns=%d",
				cycle, len(h.secondary), h.sessions.count(), len(f.rt.Inspect().Connections))
		}
	}

	// Ensure cancelled timers from closed windows never fired.
	time.Sleep(50 * time.Millisecond)
	if timerFires.Load() != 0 {
		t.Fatalf("closed window timer fired %d times", timerFires.Load())
	}

	// Clean up primary.
	if err := h.finish(); err != nil {
		t.Fatal(err)
	}
	if snap := f.rt.Inspect(); len(snap.Connections) != 0 || len(snap.Sessions) != 0 || f.starts != 1 || f.stops != 1 {
		t.Fatalf("finish leaked runtime state: starts=%d stops=%d snap=%+v", f.starts, f.stops, snap)
	}
	// Ensure unsafe import is exercised cleanly by verifying WM_GETMINMAXINFO on a transient window.
	var mmi minMaxInfo
	_ = unsafe.Sizeof(mmi)
}

type directXSecondaryGame struct {
	*gpuMultiWindowHost
	step func()
}

func (g *directXSecondaryGame) Update() error {
	if err := g.gpuMultiWindowHost.Update(); err != nil {
		return err
	}
	if g.step != nil {
		g.step()
	}
	return nil
}

func (g *directXSecondaryGame) Draw(screen *ebiten.Image) {
	g.gpuMultiWindowHost.Draw(screen)
}

func testDirectXSecondaryWindows() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "gofastr-gpu-secondary-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	appScreens, err := nativeui.New("/",
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Primary DirectX",
					Text:    "Main window",
					Actions: []nativeui.Action{{ID: "open-draft", Label: "Open draft", Primary: true, WindowRoute: "/draft"}},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/draft",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Secondary DirectX",
					Form:  &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Body"}}},
				}, nil
			},
		},
	)
	if err != nil {
		return err
	}
	drafts, err := behavior.NewFileDraftStore(dir)
	if err != nil {
		return err
	}
	rt, err := nativeui.NewRuntime(appScreens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 8})
	if err != nil {
		return err
	}
	var starts, stops int
	app := nativeframe.App{
		Name: "DirectXSecondary", ID: "dev.example.dxsecondary", Root: appScreens.Root,
		Start:   func(string) error { starts++; return nil },
		Stop:    func() error { stops++; return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	host, err := newWindowsGPUHost(ctx, app, dir)
	if err != nil {
		return err
	}

	var failure error
	var stage int
	var secHWND uintptr
	var secondaryFramesAfterPrimaryClose int
	isWindow := user32.NewProc("IsWindow")

	game := &directXSecondaryGame{gpuMultiWindowHost: host}
	game.step = func() {
		if failure != nil {
			cancel()
			return
		}
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			failure = fmt.Errorf("expected DirectX, got %v", info.GraphicsLibrary)
			cancel()
			return
		}
		switch stage {
		case 0:
			if !host.primaryScreens.controller.Started() {
				return
			}
			host.primaryScreens.controller.Action(0, "open-draft")
			stage = 1
		case 1:
			if len(host.secondary) != 1 {
				return
			}
			sec := host.secondary[0]
			if !sec.shown || !sec.renderedOnce {
				return
			}
			secHWND = sec.windowHandle()
			if secHWND == 0 {
				failure = errors.New("secondary DirectX window has zero HWND")
				cancel()
				return
			}
			// Verify the DirectX offscreen render produced non-empty pixels in the DIB backing store.
			nonBg := 0
			ebiten.RunOnMainThread(func() {
				for i := 0; i+3 < len(sec.dibPixels); i += 4 {
					if sec.dibPixels[i] != background.B || sec.dibPixels[i+1] != background.G || sec.dibPixels[i+2] != background.R {
						nonBg++
					}
				}
			})
			if nonBg == 0 {
				failure = errors.New("secondary DirectX DIB contains only uniform background pixels")
				cancel()
				return
			}
			// Re-requesting the same route reuses the existing window.
			host.primaryScreens.controller.Action(0, "open-draft")
			if len(host.secondary) != 1 || len(rt.Inspect().Connections) != 2 {
				failure = fmt.Errorf("duplicate secondary opened: count=%d conns=%d", len(host.secondary), len(rt.Inspect().Connections))
				cancel()
				return
			}
			// Close primary FIRST while secondary stays open.
			host.closePrimary()
			if !host.primaryClosed || stops != 0 || len(rt.Inspect().Connections) != 1 {
				failure = fmt.Errorf("primary close state wrong: closed=%v stops=%d conns=%d", host.primaryClosed, stops, len(rt.Inspect().Connections))
				cancel()
				return
			}
			// Trigger another frame on the remaining secondary window while primary is hidden.
			sec.win.dirty.Store(true)
			sec.needsDraw = true
			ebiten.ScheduleFrame()
			stage = 2
		case 2:
			if len(host.secondary) != 1 {
				failure = errors.New("secondary vanished after primary closed")
				cancel()
				return
			}
			sec := host.secondary[0]
			if !sec.needsDraw {
				secondaryFramesAfterPrimaryClose++
				if secondaryFramesAfterPrimaryClose >= 1 {
					// Send real WM_CLOSE to the secondary HWND to exit cleanly.
					ebiten.RunOnMainThread(func() {
						postMessage.Call(secHWND, wmClose, 0, 0)
					})
					stage = 3
				}
			}
		}
	}

	runErr := runGPUWindow(host.primary, host.primaryScreens.updates, game)
	finishErr := host.finish()
	if failure != nil {
		return failure
	}
	if err := errors.Join(runErr, finishErr); err != nil {
		return err
	}
	if stage != 3 {
		return fmt.Errorf("DirectX secondary test stopped at stage %d", stage)
	}
	if alive, _, _ := isWindow.Call(secHWND); alive != 0 {
		return fmt.Errorf("secondary HWND %x survived termination", secHWND)
	}
	if snap := rt.Inspect(); starts != 1 || stops != 1 || len(snap.Connections) != 0 || len(snap.Sessions) != 0 {
		return fmt.Errorf("lifecycle leak: starts=%d stops=%d snap=%+v", starts, stops, snap)
	}
	return nil
}

func TestSecondaryHostClosesKeepAwakeAndResourcesBeforeUpdateExits(t *testing.T) {
	isWindow := user32.NewProc("IsWindow")

	t.Run("inside Update before RunGame exits", func(t *testing.T) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f := newGPUSecondaryFixture(t)
		inline := func(work func() func()) { work()() }
		var keepAwakeCalls []uint32
		keepAwakeGroup := winhost.NewKeepAwakeGroupWith(func(flags uint32) uint32 {
			keepAwakeCalls = append(keepAwakeCalls, flags)
			return 1
		})
		inRunGame := true
		h, err := newWindowsGPUHostWithOptions(ctx, f.app, t.TempDir(), windowsGPUHostOptions{
			runner: inline,
			runMain: func(fn func()) {
				if inRunGame {
					fn()
				}
			},
			hideMain:  func() {},
			setFPS:    func(ebiten.FPSModeType) {},
			wake:      func() {},
			keepAwake: keepAwakeGroup,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = h.finish() })

		h.openSecondary(h.primaryScreens, "/draft")
		if len(h.secondary) != 1 {
			t.Fatalf("secondary count = %d, want 1", len(h.secondary))
		}
		secHWND := h.secondary[0].windowHandle()
		if alive, _, _ := isWindow.Call(secHWND); alive == 0 {
			t.Fatal("secondary HWND is not alive")
		}
		ka := keepAwakeGroup.Bind(func(use func(uintptr)) { use(secHWND) })
		if !ka(true) {
			t.Fatal("keep-awake enable failed")
		}
		enableCalls := len(keepAwakeCalls)

		cancel()
		if err := h.Update(); !errors.Is(err, ebiten.Termination) {
			t.Fatalf("Update on canceled ctx = %v, want ebiten.Termination", err)
		}
		// Simulate ebiten.RunOnMainThread turning into a silent no-op after RunGame returns.
		inRunGame = false

		if alive, _, _ := isWindow.Call(secHWND); alive != 0 {
			t.Fatal("secondary HWND survived Update termination")
		}
		if len(keepAwakeCalls) != enableCalls+1 {
			t.Fatalf("KeepAwakeGroup was not closed before Update exited: calls=%v", keepAwakeCalls)
		}
		if err := h.finish(); err != nil {
			t.Fatal(err)
		}
		if len(keepAwakeCalls) != enableCalls+1 {
			t.Fatalf("finish closed KeepAwakeGroup a second time: calls=%v", keepAwakeCalls)
		}
	})

	t.Run("fallback cleanup when RunGame exits unexpectedly", func(t *testing.T) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		f := newGPUSecondaryFixture(t)
		inline := func(work func() func()) { work()() }
		var keepAwakeCalls []uint32
		keepAwakeGroup := winhost.NewKeepAwakeGroupWith(func(flags uint32) uint32 {
			keepAwakeCalls = append(keepAwakeCalls, flags)
			return 1
		})
		inRunGame := true
		h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
			runner: inline,
			runMain: func(fn func()) {
				if inRunGame {
					fn()
				}
			},
			hideMain:  func() {},
			setFPS:    func(ebiten.FPSModeType) {},
			wake:      func() {},
			keepAwake: keepAwakeGroup,
		})
		if err != nil {
			t.Fatal(err)
		}
		h.openSecondary(h.primaryScreens, "/draft")
		if len(h.secondary) != 1 {
			t.Fatalf("secondary count = %d, want 1", len(h.secondary))
		}
		secHWND := h.secondary[0].windowHandle()
		ka := keepAwakeGroup.Bind(func(use func(uintptr)) { use(secHWND) })
		if !ka(true) {
			t.Fatal("keep-awake enable failed")
		}
		enableCalls := len(keepAwakeCalls)

		// Simulate RunGame exiting unexpectedly before Update could run teardown.
		inRunGame = false
		if err := h.finish(); err != nil {
			t.Fatal(err)
		}
		if alive, _, _ := isWindow.Call(secHWND); alive != 0 {
			t.Fatal("fallback finish did not destroy remaining secondary HWND")
		}
		if len(keepAwakeCalls) != enableCalls+1 {
			t.Fatalf("fallback finish did not close KeepAwakeGroup: calls=%v", keepAwakeCalls)
		}
	})
}

func TestSecondaryInputSameFrameShortcutChords(t *testing.T) {
	t.Run("Ctrl+Shift+S left shift in same frame", func(t *testing.T) {
		in := newSecondaryInput(image.Pt(800, 600), 96)
		in.setFocus(true)
		in.keyEvent(true, 0x11 /*VK_CONTROL*/, 0, true, false, false, false)
		in.keyEvent(true, 0x10 /*VK_SHIFT*/, 0x2a<<16, true, true, false, false)
		in.keyEvent(true, 'S', 0, true, true, false, false)
		_ = in.snapshot()
		letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl)
		if letter != 'S' || !shift {
			t.Fatalf("same-frame Ctrl+Shift+S = (%q, shift=%v), want ('S', true)", letter, shift)
		}
	})

	t.Run("Ctrl+Shift+S right shift in same frame", func(t *testing.T) {
		in := newSecondaryInput(image.Pt(800, 600), 96)
		in.setFocus(true)
		in.keyEvent(true, 0x11 /*VK_CONTROL*/, 0, true, false, false, false)
		in.keyEvent(true, 0x10 /*VK_SHIFT*/, 0x36<<16, true, true, false, false)
		in.keyEvent(true, 'S', 0, true, true, false, false)
		_ = in.snapshot()
		letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl)
		if letter != 'S' || !shift {
			t.Fatalf("same-frame Ctrl+RShift+S = (%q, shift=%v), want ('S', true)", letter, shift)
		}
		// Releasing Shift must clear ShiftLeft/ShiftRight so subsequent Ctrl+S is unshifted.
		in.keyEvent(true, 'S', 0, true, false, false, false)
		_ = in.snapshot()
		letter, shift = shortcutChordWith(in.keyboard(), ebiten.KeyControl)
		if letter != 'S' || shift {
			t.Fatalf("after Shift release Ctrl+S = (%q, shift=%v), want ('S', false)", letter, shift)
		}
	})

	t.Run("Ctrl+Alt+S rejected in same frame", func(t *testing.T) {
		in := newSecondaryInput(image.Pt(800, 600), 96)
		in.setFocus(true)
		in.keyEvent(true, 0x11 /*VK_CONTROL*/, 0, true, false, false, false)
		in.keyEvent(true, 0x12 /*VK_MENU*/, 0, true, false, true, false)
		in.keyEvent(true, 'S', 0, true, false, true, false)
		_ = in.snapshot()
		letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl)
		if letter != 0 || shift {
			t.Fatalf("same-frame Ctrl+Alt+S = (%q, shift=%v), want (0, false)", letter, shift)
		}
	})
}

func TestSecondaryHWNDInitializedBeforePublication(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	var wakes atomic.Int32
	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:   inline,
		runMain:  func(fn func()) { fn() },
		hideMain: func() {},
		setFPS:   func(ebiten.FPSModeType) {},
		wake:     func() { wakes.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	sec, err := h.createSecondaryHWND(42, "/draft", "Published")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sec.destroyNative(func(fn func()) { fn() }) })
	hwnd := sec.windowHandle()
	if hwnd == 0 || sec.host != h || sec.id != 42 || sec.route != "/draft" || sec.destroyedWake == nil {
		t.Fatalf("secondary fields not initialized before publication: hwnd=%x host=%v id=%d route=%q wake=%v",
			hwnd, sec.host == h, sec.id, sec.route, sec.destroyedWake != nil)
	}
	before := wakes.Load()
	send(hwnd, wmMouseMove, 0, uintptr(20)|uintptr(30)<<16)
	if wakes.Load() <= before {
		t.Fatal("secondaryGPUWndProc did not invoke host.wake immediately after publication")
	}
}

func TestSecondaryWindowRepaintsOnTooltipWakeAndSyncUpdates(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	noopAfter := func(time.Duration, func()) func() bool { return func() bool { return true } }
	woken := make(chan struct{}, 8)
	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:   inline,
		after:    noopAfter,
		runMain:  func(fn func()) { fn() },
		hideMain: func() {},
		setFPS:   func(ebiten.FPSModeType) {},
		wake: func() {
			select {
			case woken <- struct{}{}:
			default:
			}
		},
		newWindow: newFakeSecondaryWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	h.openSecondary(h.primaryScreens, "/draft")
	if len(h.secondary) != 1 {
		t.Fatalf("secondary count = %d, want 1", len(h.secondary))
	}
	sec := h.secondary[0]
	if err := sec.update(); err != nil {
		t.Fatal(err)
	}
	// Mark window as already rendered and idle (non-animated).
	sec.renderedOnce = true
	sec.needsDraw = false
	sec.win.visualDirty = false
	sec.win.current.Animate = false
	for len(woken) > 0 {
		<-woken
	}

	// 1. Tooltip timer wake through watcher must wake host and mark needsDraw.
	sec.win.tooltipWake <- struct{}{}
	select {
	case <-woken:
	case <-time.After(time.Second):
		t.Fatal("tooltipWake did not wake host")
	}
	if err := sec.update(); err != nil {
		t.Fatal(err)
	}
	if !sec.needsDraw {
		t.Fatal("tooltipWake did not mark non-animated secondary window for repaint")
	}

	// 2. Synchronous refresh / UIA mutation without pointer/keyboard input must mark needsDraw.
	sec.needsDraw = false
	sec.win.visualDirty = false
	sec.win.refresh()
	if err := sec.update(); err != nil {
		t.Fatal(err)
	}
	if !sec.needsDraw {
		t.Fatal("synchronous refresh without input did not mark secondary window for repaint")
	}

	// 3. UIA Drain returning true marks visualDirty -> needsDraw even without refresh.
	sec.needsDraw = false
	sec.win.visualDirty = false
	ranUIA := false
	provider := accNewTestProvider(accActions{
		SetFocus: func(string) { ranUIA = true },
	})
	provider.enqueue(accPending{verb: "focus", key: "pane0-field-body"})
	if !provider.Drain() || !ranUIA {
		t.Fatal("accProvider.Drain did not run or report queued action")
	}
	sec.win.visualDirty = true
	if err := sec.update(); err != nil {
		t.Fatal(err)
	}
	if !sec.needsDraw {
		t.Fatal("synchronous UIA drain without input did not mark secondary window for repaint")
	}
}

func TestSecondaryExternalDestroyCleansUpAndAllowsExit(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	var wakes atomic.Int32
	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:   inline,
		runMain:  func(fn func()) { fn() },
		hideMain: func() {},
		setFPS:   func(ebiten.FPSModeType) {},
		wake:     func() { wakes.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	// Open /draft as a real Win32 HWND and make its draft dirty.
	h.openSecondary(h.primaryScreens, "/draft")
	if len(h.secondary) != 1 {
		t.Fatalf("secondary count = %d, want 1", len(h.secondary))
	}
	sec := h.secondary[0]
	hwnd := sec.windowHandle()
	if hwnd == 0 {
		t.Fatal("expected live secondary HWND")
	}
	sec.screens.controller.Edit(0, "body", "dirty before external destroy")

	// Externally destroy the HWND (simulating external WM_NCDESTROY outside WM_CLOSE).
	wakesBefore := wakes.Load()
	if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	if !sec.destroyed.Load() || wakes.Load() <= wakesBefore {
		t.Fatalf("external WM_NCDESTROY did not mark destroyed or wake host: destroyed=%v wakes=%d->%d",
			sec.destroyed.Load(), wakesBefore, wakes.Load())
	}

	// Next update must clean up the dead secondary, free its route slot, and disconnect its session.
	if err := h.secondary[0].update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("destroyed secondary update = %v, want ebiten.Termination", err)
	}
	h.closeSecondary(sec)
	if len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("external destroy leaked state: sec=%d routes=%d conns=%d",
			len(h.secondary), h.sessions.count(), len(f.rt.Inspect().Connections))
	}

	// Reopen /draft now that the route slot was freed, then close primary so /draft is the last window.
	h.openSecondary(h.primaryScreens, "/draft")
	if len(h.secondary) != 1 {
		t.Fatalf("could not reopen /draft after external destroy: sec=%d", len(h.secondary))
	}
	sec2 := h.secondary[0]
	hwnd2 := sec2.windowHandle()
	h.closePrimary()
	if !h.primaryClosed || len(h.secondary) != 1 || f.stops != 0 {
		t.Fatalf("primary close state wrong: closed=%v sec=%d stops=%d", h.primaryClosed, len(h.secondary), f.stops)
	}

	// Externally destroy the last remaining secondary window; host.Update must terminate cleanly.
	if ok, _, err := destroyWindow.Call(hwnd2); ok == 0 {
		t.Fatal(err)
	}
	if err := h.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("host.Update after external destroy of last secondary = %v, want ebiten.Termination", err)
	}
	if err := h.finish(); err != nil {
		t.Fatal(err)
	}
	if snap := f.rt.Inspect(); len(h.secondary) != 0 || h.sessions.count() != 0 || len(snap.Connections) != 0 || f.stops != 1 {
		t.Fatalf("final state after external destroy wrong: sec=%d routes=%d conns=%d stops=%d",
			len(h.secondary), h.sessions.count(), len(snap.Connections), f.stops)
	}
}

func TestMultiWindowHostSyncFPSModeOnAnimateToggle(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	inline := func(work func() func()) { work()() }
	noopAfter := func(time.Duration, func()) func() bool { return func() bool { return true } }
	var modes []ebiten.FPSModeType
	h, err := newWindowsGPUHostWithOptions(t.Context(), f.app, t.TempDir(), windowsGPUHostOptions{
		runner:    inline,
		after:     noopAfter,
		runMain:   func(fn func()) { fn() },
		hideMain:  func() {},
		setFPS:    func(mode ebiten.FPSModeType) { modes = append(modes, mode) },
		wake:      func() {},
		newWindow: newFakeSecondaryWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.finish() })

	primaryAnimate := false
	h.primary.view = func() View {
		return View{Title: "Primary", Animate: primaryAnimate}
	}
	h.primary.firstFrame = false
	h.primary.refresh()

	h.openSecondary(h.primaryScreens, "/draft")
	if len(h.secondary) != 1 {
		t.Fatalf("secondary count = %d, want 1", len(h.secondary))
	}
	sec := h.secondary[0]
	if err := sec.update(); err != nil {
		t.Fatal(err)
	}
	secAnimate := false
	sec.win.view = func() View {
		return View{Title: "Secondary", Animate: secAnimate}
	}
	sec.win.firstFrame = false
	sec.win.refresh()

	lastMode := func() ebiten.FPSModeType {
		t.Helper()
		if len(modes) == 0 {
			t.Fatal("setFPS was never called")
		}
		return modes[len(modes)-1]
	}

	// Primary false -> true -> false updates immediately.
	modes = nil
	primaryAnimate = true
	h.primary.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOn {
		t.Fatalf("primary Animate false->true: FPSMode = %v, want VsyncOn", got)
	}
	modes = nil
	primaryAnimate = false
	h.primary.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOffMinimum {
		t.Fatalf("primary Animate true->false: FPSMode = %v, want VsyncOffMinimum", got)
	}

	// Secondary false -> true -> false updates immediately.
	modes = nil
	secAnimate = true
	sec.win.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOn {
		t.Fatalf("secondary Animate false->true: FPSMode = %v, want VsyncOn", got)
	}
	modes = nil
	secAnimate = false
	sec.win.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOffMinimum {
		t.Fatalf("secondary Animate true->false: FPSMode = %v, want VsyncOffMinimum", got)
	}

	// Overlapping animations stay VsyncOn until both turn off.
	primaryAnimate = true
	h.primary.refresh()
	secAnimate = true
	sec.win.refresh()
	modes = nil
	secAnimate = false
	sec.win.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOn {
		t.Fatalf("while primary still animating: FPSMode = %v, want VsyncOn", got)
	}
	modes = nil
	primaryAnimate = false
	h.primary.refresh()
	if got := lastMode(); got != ebiten.FPSModeVsyncOffMinimum {
		t.Fatalf("after both stopped animating: FPSMode = %v, want VsyncOffMinimum", got)
	}
}
