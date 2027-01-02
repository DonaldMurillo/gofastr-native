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
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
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
					Title: title, FileDropAction: "import",
					Form: &nativeui.Form{Fields: []nativeui.Field{{Kind: "text", Key: "body", Label: "Body"}}, Draft: &nativeui.Draft{Key: key}},
					Actions: []nativeui.Action{
						{ID: "window", Label: "Open window", WindowRoute: target, Shortcut: "Ctrl+B"},
						{ID: "sheet", Label: "Show sheet"}, {ID: "push", Label: "Push info"},
						{ID: "fail-service", Label: "Open bad link"}, {ID: "import", Label: "Import"},
					},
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
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
			Services: map[string]nativeui.ServiceRespond{"fail-service": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				if outcome.Status != nativeui.EffectCompleted {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Could not open the link."}
				}
				return nativeui.Result{}, nil
			}},
		}
	}
	routes := []nativeui.Route{
		editorRoute("/", "Main", "Main", "/draft"),
		editorRoute("/draft", "Draft", "Draft", "/info"),
		{Path: "/info", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Information", Text: "Details"}, nil
		}},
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
	mustErr(t, err)
	drafts, err := behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	var tick atomic.Int64
	rt, err := nativeui.NewRuntime(screensApp, nativeui.RuntimeOptions{
		Drafts: drafts, MaxSessions: 32, IdleTimeout: time.Second,
		Now: func() time.Time { return time.Unix(tick.Add(2), 0) },
	})
	mustErr(t, err)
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

func newFakeSecondaryWindow(string) (*secondaryGPUWindow, error) {
	return &secondaryGPUWindow{input: newSecondaryInput(image.Pt(960, 640), 96)}, nil
}

func startTestGPUHost(t *testing.T, ctx context.Context, f *gpuSecondaryFixture, opts windowsGPUHostOptions) *gpuMultiWindowHost {
	t.Helper()
	if opts.runner == nil {
		opts.runner = func(work func() func()) { work()() }
	}
	if opts.runMain == nil {
		opts.runMain = func(fn func()) { fn() }
	}
	if opts.hideMain == nil {
		opts.hideMain = func() {}
	}
	if opts.setFPS == nil {
		opts.setFPS = func(ebiten.FPSModeType) {}
	}
	if opts.wake == nil {
		opts.wake = func() {}
	}
	h, err := newWindowsGPUHostWithOptions(ctx, f.app, t.TempDir(), opts)
	mustErr(t, err)
	t.Cleanup(func() { _ = h.finish() })
	return h
}

func noopAfterTimer(time.Duration, func()) func() bool { return func() bool { return true } }

func TestSecondaryWindowsLifecycleAndIsolation(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	var focused []*secondaryGPUWindow
	hiddenMain := false
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{
		after: noopAfterTimer, hideMain: func() { hiddenMain = true },
		newWindow: newFakeSecondaryWindow, onFocus: func(s *secondaryGPUWindow) { focused = append(focused, s) },
	})
	mustErrIf(t, !h.primaryScreens.controller.Started(), "primary did not start")
	snap := f.rt.Inspect()
	mustErrIf(t, len(snap.Connections) != 1 || snap.Connections[0].Renderer != ScreensRenderer ||
		snap.Connections[0].Capabilities[nativeui.CapabilitySecondaryWindows] != nativeui.SupportAvailable,
		"primary hello mismatch: %+v", snap.Connections)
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
	h.openSecondary(h.primaryScreens, "/missing")
	stepSecondaries()
	if len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 || len(h.primaryScreens.alerts) == 0 {
		t.Fatalf("failed open leaked state: sec=%d routes=%d conns=%d alerts=%v", len(h.secondary), h.sessions.count(), len(f.rt.Inspect().Connections), h.primaryScreens.alerts)
	}
	h.primaryScreens.alerts = nil
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != 1, "secondary count = %d, want 1", len(h.secondary))
	draftWin := h.secondary[0]
	if !draftWin.shown || !draftWin.screens.controller.Started() || len(f.rt.Inspect().Connections) != 2 {
		t.Fatalf("secondary /draft not ready: shown=%v started=%v conns=%d", draftWin.shown, draftWin.screens.controller.Started(), len(f.rt.Inspect().Connections))
	}
	draftWin.screens.controller.Action(0, "push")
	if state, ok := draftWin.screens.controller.State(1); !ok || state.Route != "/info" {
		t.Fatalf("secondary navigation stack failed: %+v", state)
	}
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	if len(h.secondary) != 1 || len(focused) != 1 || focused[0] != draftWin || len(f.rt.Inspect().Connections) != 2 {
		t.Fatalf("re-opening same route duplicated or failed to focus: count=%d focused=%d conns=%d", len(h.secondary), len(focused), len(f.rt.Inspect().Connections))
	}
	draftWin.screens.controller.Back()
	h.primaryScreens.controller.Edit(0, "body", "primary draft")
	draftWin.screens.controller.Edit(0, "body", "secondary draft")
	draftWin.screens.controller.Action(0, "sheet")
	mustErrIf(t, draftWin.screens.controller.Frame(true).Sheet == nil || h.primaryScreens.controller.Frame(true).Sheet != nil, "sheet was not isolated to the secondary window")
	draftWin.screens.controller.CloseSheet()
	draftWin.input.requestClose()
	stepSecondaries()
	mustErrIf(t, draftWin.closing || draftWin.screens.asking == nil || h.primaryScreens.asking != nil, "dirty secondary did not open its own leave prompt")
	draftWin.screens.asking.answer("")
	draftWin.screens.asking = nil
	stepSecondaries()
	mustErrIf(t, draftWin.closing || len(h.secondary) != 1 || f.stops != 0, "Keep Editing closed the secondary window or stopped the app")
	if state, _ := draftWin.screens.controller.State(0); !state.Dirty || state.Values["body"] != "secondary draft" {
		t.Fatalf("Keep Editing lost secondary draft: %+v", state)
	}
	draftWin.input.requestClose()
	stepSecondaries()
	mustErrIf(t, draftWin.screens.asking == nil, "second close did not prompt")
	draftWin.screens.asking.answer("keep")
	draftWin.screens.asking = nil
	stepSecondaries()
	if len(h.secondary) != 0 || h.sessions.count() != 0 || f.stops != 0 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("Keep Draft close state wrong: sec=%d routes=%d stops=%d conns=%d", len(h.secondary), h.sessions.count(), f.stops, len(f.rt.Inspect().Connections))
	}
	if state, _ := h.primaryScreens.controller.State(0); !state.Dirty || state.Values["body"] != "primary draft" {
		t.Fatalf("closing secondary altered primary draft: %+v", state)
	}
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != 1, "reopened secondary count = %d, want 1", len(h.secondary))
	draftWin = h.secondary[0]
	if state, _ := draftWin.screens.controller.State(0); !state.Dirty || state.Values["body"] != "secondary draft" {
		t.Fatalf("reopened secondary did not restore kept draft: %+v", state)
	}
	draftWin.screens.controller.Edit(0, "body", "")
	f.leaveReply = func(nativeui.Command) (string, bool) {
		b, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Editor: &nativeui.EditorState{Pending: true, Message: "Still saving."}})
		return string(b), true
	}
	for range 2 {
		draftWin.input.requestClose()
		stepSecondaries()
		if draftWin.closing || draftWin.screens.checkingClose || draftWin.screens.asking != nil {
			t.Fatalf("unresolved save guard failed: closing=%v checking=%v asking=%v", draftWin.closing, draftWin.screens.checkingClose, draftWin.screens.asking != nil)
		}
	}
	f.leaveReply = nil
	draftWin.screens.controller.Edit(0, "body", "changed")
	draftWin.input.requestClose()
	stepSecondaries()
	draftWin.screens.asking.answer("discard")
	draftWin.screens.asking = nil
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != 0, "discard close left %d secondaries", len(h.secondary))
	h.primaryScreens.controller.Action(0, "window")
	stepSecondaries()
	draftWin = h.secondary[0]
	draftWin.screens.services.OpenURL = func(string) bool { return false }
	draftWin.screens.controller.Action(0, "fail-service")
	if state, _ := draftWin.screens.controller.State(0); state.Dirty || draftWin.screens.controller.Frame(true).Panes[0].Form.Status == "" {
		t.Fatalf("expected non-dirty form with retained service error: %+v", state)
	}
	draftWin.input.requestClose()
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != 0, "retained non-dirty service error trapped secondary window close")
	for i := 1; i <= maxSecondaryWindows; i++ {
		h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", i))
	}
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows || h.sessions.count() != maxSecondaryWindows {
		t.Fatalf("cap fill: sec=%d routes=%d", len(h.secondary), h.sessions.count())
	}
	h.primaryScreens.alerts = nil
	h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", maxSecondaryWindows+1))
	stepSecondaries()
	if len(h.secondary) != maxSecondaryWindows || len(h.primaryScreens.alerts) != 1 {
		t.Fatalf("9th window not rejected at cap: sec=%d alerts=%v", len(h.secondary), h.primaryScreens.alerts)
	}
	h.secondary[0].input.requestClose()
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != maxSecondaryWindows-1, "closing slot window left %d", len(h.secondary))
	h.openSecondary(h.primaryScreens, fmt.Sprintf("/slot-%d", maxSecondaryWindows+1))
	stepSecondaries()
	mustErrIf(t, len(h.secondary) != maxSecondaryWindows, "could not open after freeing a slot: sec=%d", len(h.secondary))
	for len(h.secondary) > 1 {
		h.secondary[len(h.secondary)-1].input.requestClose()
		stepSecondaries()
	}
	remaining := h.secondary[0]
	mustErrIf(t, h.primary.closeRequested(true) || h.primaryScreens.asking == nil || h.primaryClosed, "dirty primary did not prompt before close")
	h.primaryScreens.asking.answer("discard")
	h.primaryScreens.asking = nil
	mustErrIf(t, !h.primary.closeRequested(false), "primary did not allow close after Discard Changes")
	h.closePrimary()
	if !h.primaryClosed || !hiddenMain || f.stops != 0 || len(h.secondary) != 1 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("primary close tore down app early: closed=%v hidden=%v stops=%d sec=%d conns=%d", h.primaryClosed, hiddenMain, f.stops, len(h.secondary), len(f.rt.Inspect().Connections))
	}
	remaining.input.requestClose()
	if err := h.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("Update after closing last window = %v, want ebiten.Termination", err)
	}
	mustErr(t, h.finish())
	snap = f.rt.Inspect()
	if f.starts != 1 || f.stops != 1 || len(h.secondary) != 0 || len(snap.Connections) != 0 || len(snap.Sessions) != 0 {
		t.Fatalf("final shutdown state wrong: starts=%d stops=%d sec=%d snap=%+v", f.starts, f.stops, len(h.secondary), snap)
	}
}

func TestSecondaryGPUWindowNativeHandlesInputDIBAndTeardown(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := newGPUSecondaryFixture(t)
	var timerFires atomic.Int32
	var keepAwakeCalls []uint32
	keepAwakeGroup := winhost.NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		keepAwakeCalls = append(keepAwakeCalls, flags)
		return 1
	})
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{keepAwake: keepAwakeGroup})
	isWindow := user32.NewProc("IsWindow")
	for cycle := range 5 {
		h.openSecondary(h.primaryScreens, "/draft")
		mustErrIf(t, len(h.secondary) != 1, "cycle %d: expected 1 secondary window, got %d", cycle, len(h.secondary))
		sec := h.secondary[0]
		hwnd := sec.windowHandle()
		if alive, _, _ := isWindow.Call(hwnd); hwnd == 0 || alive == 0 {
			t.Fatalf("cycle %d: invalid HWND %x", cycle, hwnd)
		}
		sec.win.refresh()
		mustErrIf(t, !sec.pendingShow, "cycle %d: secondary did not become ready", cycle)
		sec.pendingShow, sec.shown = false, true
		sec.input.setShown(true)
		sec.win.layoutSize = image.Pt(960, 640)
		sec.win.scene.layout(sec.win.layoutSize)
		if cycle == 0 {
			send(hwnd, wmSecSetFocus, 0, 0)
			sec.win.scene.request("pane0-field-body")
			for _, u16 := range []uintptr{'H', 'i', ' ', 0xD83D, 0xDE80} {
				send(hwnd, wmSecChar, u16, 0)
			}
			if frame := sec.input.snapshot(); !frame.focused || string(frame.chars) != "Hi 🚀" {
				t.Fatalf("WM_CHAR decode = %q focused=%v", string(frame.chars), frame.focused)
			}
			sec.win.keyboard()
			if state, _ := sec.screens.controller.State(0); state.Values["body"] != "Hi 🚀" {
				t.Fatalf("secondary editor value = %q", state.Values["body"])
			}
			if priState, _ := h.primaryScreens.controller.State(0); priState.Values["body"] != "" {
				t.Fatalf("secondary typing leaked to primary: %+v", priState)
			}
			sec.input.keyEvent(true, 'B', 0, true, false, false, false)
			_ = sec.input.snapshot()
			sec.win.keyboard()
			mustErrIf(t, len(h.secondary) != 2 || h.secondary[1].route != "/info", "Ctrl+B shortcut on secondary did not open /info: count=%d", len(h.secondary))
			h.closeSecondary(h.secondary[1])
			mustErrIf(t, len(h.secondary) != 1, "nested secondary close failed: count=%d", len(h.secondary))
			rgba := make([]byte, 4*8*6)
			for i := 0; i < len(rgba); i += 4 {
				rgba[i], rgba[i+1], rgba[i+2], rgba[i+3] = 10, 20, 30, 255
			}
			sec.presentOnMain(rgba, image.Pt(8, 6))
			if sec.dibDC == 0 || sec.dibBitmap == 0 || sec.dibSize != image.Pt(8, 6) ||
				sec.dibPixels[0] != 30 || sec.dibPixels[1] != 20 || sec.dibPixels[2] != 10 || sec.dibPixels[3] != 255 {
				t.Fatalf("DIB setup/BGRX mismatch: dc=%x bmp=%x size=%v px=%v", sec.dibDC, sec.dibBitmap, sec.dibSize, sec.dibPixels[:4])
			}
			sec.presentOnMain(make([]byte, 4*12*10), image.Pt(12, 10))
			mustErrIf(t, sec.dibSize != image.Pt(12, 10), "DIB resize failed: %v", sec.dibSize)
			send(hwnd, wmSecPaint, 0, 0)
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
			sec.screens.controller.Edit(0, "body", "")
			if state, _ := sec.screens.controller.State(0); state.Dirty {
				sec.screens.close(func() {})
				if sec.screens.asking != nil {
					sec.screens.asking.answer("discard")
					sec.screens.asking = nil
				}
			}
		}
		if cycle == 1 {
			primaryKA := keepAwakeGroup.Bind(func(use func(uintptr)) { use(1001) })
			secondaryKA := keepAwakeGroup.Bind(func(use func(uintptr)) { use(hwnd) })
			mustErrIf(t, !primaryKA(true) || !secondaryKA(true), "shared keep-awake acquisition failed")
			beforeCount := len(keepAwakeCalls)
			mustErrIf(t, !secondaryKA(false) || len(keepAwakeCalls) != beforeCount || !primaryKA(false) || len(keepAwakeCalls) != beforeCount+1,
				"shared keep-awake release sequence wrong: %v", keepAwakeCalls)
		}
		sec.screens.After(20*time.Millisecond, func() { timerFires.Add(1) })
		send(hwnd, wmClose, 0, 0)
		if frame := sec.input.snapshot(); !frame.closePending {
			t.Fatalf("cycle %d: WM_CLOSE did not set closePending", cycle)
		}
		h.closeSecondary(sec)
		sec.screens.drain()
		if alive, _, _ := isWindow.Call(hwnd); alive != 0 {
			t.Fatalf("cycle %d: HWND %x survived close", cycle, hwnd)
		}
		_, leakedSec := secondaryGPUWindows.Load(hwnd)
		_, leakedMenu := gpuMenusByHandle.Load(hwnd)
		_, leakedDrop := dropWindows.Load(hwnd)
		_, leakedAcc := accWindows.Load(sec.win)
		if leakedSec || leakedMenu || leakedDrop || leakedAcc || sec.dibDC != 0 || sec.dibBitmap != 0 ||
			len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 {
			t.Fatalf("cycle %d leaked resources: sec=%v menu=%v drop=%v acc=%v dib=%x/%x", cycle, leakedSec, leakedMenu, leakedDrop, leakedAcc, sec.dibDC, sec.dibBitmap)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if timerFires.Load() != 0 {
		t.Fatalf("closed window timer fired %d times", timerFires.Load())
	}
	mustErr(t, h.finish())
	if snap := f.rt.Inspect(); len(snap.Connections) != 0 || len(snap.Sessions) != 0 || f.starts != 1 || f.stops != 1 {
		t.Fatalf("finish leaked runtime state: starts=%d stops=%d snap=%+v", f.starts, f.stops, snap)
	}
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

func (g *directXSecondaryGame) Draw(screen *ebiten.Image) { g.gpuMultiWindowHost.Draw(screen) }

func testDirectXSecondaryWindows() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "gofastr-gpu-secondary-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	appScreens, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Primary DirectX", Text: "Main window", Actions: []nativeui.Action{{ID: "open-draft", Label: "Open draft", Primary: true, WindowRoute: "/draft"}}}, nil
		}},
		nativeui.Route{Path: "/draft", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Secondary DirectX", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "text", Label: "Body"}}}}, nil
		}},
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
	var stage, secondaryFramesAfterPrimaryClose int
	var secHWND uintptr
	isWindow := user32.NewProc("IsWindow")
	game := &directXSecondaryGame{gpuMultiWindowHost: host}
	fail := func(err error) { failure = err; cancel() }
	game.step = func() {
		if failure != nil {
			cancel()
			return
		}
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			fail(fmt.Errorf("expected DirectX, got %v", info.GraphicsLibrary))
			return
		}
		switch stage {
		case 0:
			if host.primaryScreens.controller.Started() {
				host.primaryScreens.controller.Action(0, "open-draft")
				stage = 1
			}
		case 1:
			if len(host.secondary) != 1 || !host.secondary[0].shown || !host.secondary[0].renderedOnce {
				return
			}
			sec := host.secondary[0]
			secHWND = sec.windowHandle()
			if secHWND == 0 {
				fail(errors.New("secondary DirectX window has zero HWND"))
				return
			}
			nonBg := 0
			ebiten.RunOnMainThread(func() {
				for i := 0; i+3 < len(sec.dibPixels); i += 4 {
					if sec.dibPixels[i] != background.B || sec.dibPixels[i+1] != background.G || sec.dibPixels[i+2] != background.R {
						nonBg++
					}
				}
			})
			if nonBg == 0 {
				fail(errors.New("secondary DirectX DIB contains only uniform background pixels"))
				return
			}
			host.primaryScreens.controller.Action(0, "open-draft")
			if len(host.secondary) != 1 || len(rt.Inspect().Connections) != 2 {
				fail(fmt.Errorf("duplicate secondary opened: count=%d conns=%d", len(host.secondary), len(rt.Inspect().Connections)))
				return
			}
			host.closePrimary()
			if !host.primaryClosed || stops != 0 || len(rt.Inspect().Connections) != 1 {
				fail(fmt.Errorf("primary close state wrong: closed=%v stops=%d conns=%d", host.primaryClosed, stops, len(rt.Inspect().Connections)))
				return
			}
			sec.win.dirty.Store(true)
			sec.needsDraw = true
			ebiten.ScheduleFrame()
			stage = 2
		case 2:
			if len(host.secondary) != 1 {
				fail(errors.New("secondary vanished after primary closed"))
				return
			}
			if !host.secondary[0].needsDraw {
				secondaryFramesAfterPrimaryClose++
				if secondaryFramesAfterPrimaryClose >= 1 {
					ebiten.RunOnMainThread(func() { postMessage.Call(secHWND, wmClose, 0, 0) })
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
	for _, tc := range []struct {
		name      string
		viaUpdate bool
	}{
		{"inside Update before RunGame exits", true},
		{"fallback cleanup when RunGame exits unexpectedly", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := newGPUSecondaryFixture(t)
			var keepAwakeCalls []uint32
			keepAwakeGroup := winhost.NewKeepAwakeGroupWith(func(flags uint32) uint32 {
				keepAwakeCalls = append(keepAwakeCalls, flags)
				return 1
			})
			inRunGame := true
			h := startTestGPUHost(t, ctx, f, windowsGPUHostOptions{
				runMain: func(fn func()) {
					if inRunGame {
						fn()
					}
				},
				keepAwake: keepAwakeGroup,
			})
			h.openSecondary(h.primaryScreens, "/draft")
			mustErrIf(t, len(h.secondary) != 1, "secondary count = %d, want 1", len(h.secondary))
			secHWND := h.secondary[0].windowHandle()
			if alive, _, _ := isWindow.Call(secHWND); alive == 0 {
				t.Fatal("secondary HWND is not alive")
			}
			ka := keepAwakeGroup.Bind(func(use func(uintptr)) { use(secHWND) })
			mustErrIf(t, !ka(true), "keep-awake enable failed")
			enableCalls := len(keepAwakeCalls)
			if tc.viaUpdate {
				cancel()
				if err := h.Update(); !errors.Is(err, ebiten.Termination) {
					t.Fatalf("Update on canceled ctx = %v, want ebiten.Termination", err)
				}
				inRunGame = false
				if alive, _, _ := isWindow.Call(secHWND); alive != 0 || len(keepAwakeCalls) != enableCalls+1 {
					t.Fatalf("resources survived Update termination: alive=%d calls=%v", alive, keepAwakeCalls)
				}
				mustErr(t, h.finish())
				mustErrIf(t, len(keepAwakeCalls) != enableCalls+1, "finish closed KeepAwakeGroup a second time: calls=%v", keepAwakeCalls)
				return
			}
			inRunGame = false
			mustErr(t, h.finish())
			if alive, _, _ := isWindow.Call(secHWND); alive != 0 || len(keepAwakeCalls) != enableCalls+1 {
				t.Fatalf("fallback finish leaked HWND or keep-awake: alive=%d calls=%v", alive, keepAwakeCalls)
			}
		})
	}
}

func TestSecondaryInputSameFrameShortcutChords(t *testing.T) {
	newInput := func() *secondaryInput {
		in := newSecondaryInput(image.Pt(800, 600), 96)
		in.setFocus(true)
		in.keyEvent(true, 0x11, 0, true, false, false, false)
		return in
	}
	t.Run("Ctrl+Shift+S left shift in same frame", func(t *testing.T) {
		in := newInput()
		in.keyEvent(true, 0x10, 0x2a<<16, true, true, false, false)
		in.keyEvent(true, 'S', 0, true, true, false, false)
		_ = in.snapshot()
		if letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl); letter != 'S' || !shift {
			t.Fatalf("same-frame Ctrl+Shift+S = (%q, shift=%v)", letter, shift)
		}
	})
	t.Run("Ctrl+Shift+S right shift in same frame", func(t *testing.T) {
		in := newInput()
		in.keyEvent(true, 0x10, 0x36<<16, true, true, false, false)
		in.keyEvent(true, 'S', 0, true, true, false, false)
		_ = in.snapshot()
		if letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl); letter != 'S' || !shift {
			t.Fatalf("same-frame Ctrl+RShift+S = (%q, shift=%v)", letter, shift)
		}
		in.keyEvent(true, 'S', 0, true, false, false, false)
		_ = in.snapshot()
		if letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl); letter != 'S' || shift {
			t.Fatalf("after Shift release Ctrl+S = (%q, shift=%v)", letter, shift)
		}
	})
	t.Run("Ctrl+Alt+S rejected in same frame", func(t *testing.T) {
		in := newInput()
		in.keyEvent(true, 0x12, 0, true, false, true, false)
		in.keyEvent(true, 'S', 0, true, false, true, false)
		_ = in.snapshot()
		if letter, shift := shortcutChordWith(in.keyboard(), ebiten.KeyControl); letter != 0 || shift {
			t.Fatalf("same-frame Ctrl+Alt+S = (%q, shift=%v)", letter, shift)
		}
	})
}

func TestSecondaryHWNDInitializedBeforePublication(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := newGPUSecondaryFixture(t)
	var wakes atomic.Int32
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{wake: func() { wakes.Add(1) }})
	sec, err := h.createSecondaryHWND(42, "/draft", "Published")
	mustErr(t, err)
	t.Cleanup(func() { sec.destroyNative(func(fn func()) { fn() }) })
	hwnd := sec.windowHandle()
	if hwnd == 0 || sec.host != h || sec.id != 42 || sec.route != "/draft" || sec.destroyedWake == nil {
		t.Fatalf("secondary fields not initialized before publication: hwnd=%x id=%d route=%q", hwnd, sec.id, sec.route)
	}
	before := wakes.Load()
	send(hwnd, wmMouseMove, 0, uintptr(20)|uintptr(30)<<16)
	mustErrIf(t, wakes.Load() <= before, "secondaryGPUWndProc did not invoke host.wake immediately after publication")
}

func TestSecondaryWindowRepaintsOnTooltipWakeAndSyncUpdates(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	woken := make(chan struct{}, 8)
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{
		after: noopAfterTimer, newWindow: newFakeSecondaryWindow,
		wake: func() {
			select {
			case woken <- struct{}{}:
			default:
			}
		},
	})
	h.openSecondary(h.primaryScreens, "/draft")
	mustErrIf(t, len(h.secondary) != 1, "secondary count = %d, want 1", len(h.secondary))
	sec := h.secondary[0]
	mustErr(t, sec.update())
	sec.renderedOnce, sec.needsDraw, sec.win.visualDirty, sec.win.current.Animate = true, false, false, false
	for len(woken) > 0 {
		<-woken
	}
	sec.win.tooltipWake <- struct{}{}
	select {
	case <-woken:
	case <-time.After(time.Second):
		t.Fatal("tooltipWake did not wake host")
	}
	if err := sec.update(); err != nil || !sec.needsDraw {
		t.Fatalf("tooltipWake repaint failed: err=%v needsDraw=%v", err, sec.needsDraw)
	}
	sec.needsDraw, sec.win.visualDirty = false, false
	sec.win.refresh()
	if err := sec.update(); err != nil || !sec.needsDraw {
		t.Fatalf("synchronous refresh repaint failed: err=%v needsDraw=%v", err, sec.needsDraw)
	}
	sec.needsDraw, sec.win.visualDirty = false, false
	ranUIA := false
	provider := accNewTestProvider(accActions{SetFocus: func(string) { ranUIA = true }})
	provider.enqueue(accPending{verb: "focus", key: "pane0-field-body"})
	mustErrIf(t, !provider.Drain() || !ranUIA, "accProvider.Drain did not run or report queued action")
	sec.win.visualDirty = true
	if err := sec.update(); err != nil || !sec.needsDraw {
		t.Fatalf("synchronous UIA drain repaint failed: err=%v needsDraw=%v", err, sec.needsDraw)
	}
}

func TestSecondaryExternalDestroyCleansUpAndAllowsExit(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := newGPUSecondaryFixture(t)
	var wakes atomic.Int32
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{wake: func() { wakes.Add(1) }})
	h.openSecondary(h.primaryScreens, "/draft")
	mustErrIf(t, len(h.secondary) != 1, "secondary count = %d, want 1", len(h.secondary))
	sec := h.secondary[0]
	hwnd := sec.windowHandle()
	mustErrIf(t, hwnd == 0, "expected live secondary HWND")
	sec.screens.controller.Edit(0, "body", "dirty before external destroy")
	wakesBefore := wakes.Load()
	if ok, _, err := destroyWindow.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	mustErrIf(t, !sec.destroyed.Load() || wakes.Load() <= wakesBefore, "external WM_NCDESTROY did not mark destroyed or wake host")
	if err := h.secondary[0].update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("destroyed secondary update = %v, want ebiten.Termination", err)
	}
	h.closeSecondary(sec)
	if len(h.secondary) != 0 || h.sessions.count() != 0 || len(f.rt.Inspect().Connections) != 1 {
		t.Fatalf("external destroy leaked state: sec=%d routes=%d conns=%d", len(h.secondary), h.sessions.count(), len(f.rt.Inspect().Connections))
	}
	h.openSecondary(h.primaryScreens, "/draft")
	mustErrIf(t, len(h.secondary) != 1, "could not reopen /draft after external destroy: sec=%d", len(h.secondary))
	hwnd2 := h.secondary[0].windowHandle()
	h.closePrimary()
	if !h.primaryClosed || len(h.secondary) != 1 || f.stops != 0 {
		t.Fatalf("primary close state wrong: closed=%v sec=%d stops=%d", h.primaryClosed, len(h.secondary), f.stops)
	}
	if ok, _, err := destroyWindow.Call(hwnd2); ok == 0 {
		t.Fatal(err)
	}
	if err := h.Update(); !errors.Is(err, ebiten.Termination) {
		t.Fatalf("host.Update after external destroy of last secondary = %v", err)
	}
	mustErr(t, h.finish())
	if snap := f.rt.Inspect(); len(h.secondary) != 0 || h.sessions.count() != 0 || len(snap.Connections) != 0 || f.stops != 1 {
		t.Fatalf("final state after external destroy wrong: sec=%d routes=%d conns=%d stops=%d", len(h.secondary), h.sessions.count(), len(snap.Connections), f.stops)
	}
}

func TestMultiWindowHostSyncFPSModeOnAnimateToggle(t *testing.T) {
	f := newGPUSecondaryFixture(t)
	var modes []ebiten.FPSModeType
	h := startTestGPUHost(t, t.Context(), f, windowsGPUHostOptions{
		after: noopAfterTimer, newWindow: newFakeSecondaryWindow,
		setFPS: func(mode ebiten.FPSModeType) { modes = append(modes, mode) },
	})
	primaryAnimate, secAnimate := false, false
	h.primary.view = func() View { return View{Title: "Primary", Animate: primaryAnimate} }
	h.primary.firstFrame = false
	h.primary.refresh()
	h.openSecondary(h.primaryScreens, "/draft")
	mustErrIf(t, len(h.secondary) != 1, "secondary count = %d, want 1", len(h.secondary))
	sec := h.secondary[0]
	mustErr(t, sec.update())
	sec.win.view = func() View { return View{Title: "Secondary", Animate: secAnimate} }
	sec.win.firstFrame = false
	sec.win.refresh()
	expectMode := func(label string, want ebiten.FPSModeType, refresh func()) {
		t.Helper()
		modes = nil
		refresh()
		mustErrIf(t, len(modes) == 0 || modes[len(modes)-1] != want, "%s: FPSMode = %v, want %v", label, modes, want)
	}
	primaryAnimate = true
	expectMode("primary true", ebiten.FPSModeVsyncOn, h.primary.refresh)
	primaryAnimate = false
	expectMode("primary false", ebiten.FPSModeVsyncOffMinimum, h.primary.refresh)
	secAnimate = true
	expectMode("secondary true", ebiten.FPSModeVsyncOn, sec.win.refresh)
	secAnimate = false
	expectMode("secondary false", ebiten.FPSModeVsyncOffMinimum, sec.win.refresh)
	primaryAnimate = true
	h.primary.refresh()
	secAnimate = true
	sec.win.refresh()
	secAnimate = false
	expectMode("primary still animating", ebiten.FPSModeVsyncOn, sec.win.refresh)
	primaryAnimate = false
	expectMode("both stopped", ebiten.FPSModeVsyncOffMinimum, h.primary.refresh)
}

func TestUIAPreviewImageRole(t *testing.T) {
	role := previewImageElement(t).Role
	if accControlType(role) != 50006 || accAriaRole(role) != "img" {
		t.Fatalf("UIA preview role = %d (%s)", accControlType(role), accAriaRole(role))
	}
}

func accTestSnapshot(t *testing.T, checked bool) accSnapshot {
	t.Helper()
	content := VStack(8, Heading("Test"), HStack(8, PushButton("new", Button{Label: "New note", Press: func() {}}),
		PushButton("save", Button{Label: "Save", Disabled: true, Press: func() {}}),
	),
		TextInput("title", Field{Label: "Title", Value: "draft", Change: func(string) {}}),
		Checkbox("pin", Toggle{Label: "Pin", Checked: checked, Change: func(bool) {}}),
		Status("ready"),
	)
	var s scene
	mustErr(t, s.set(content))
	s.layout(image.Pt(400, 500))
	snap := s.accSnapshot()
	snap.Title = "Unit test window"
	return snap
}

func accNewTestProvider(actions accActions) *accProvider {
	p := &accProvider{objs: map[accKey]*accElementObj{}, seed: 7, actions: actions}
	p.root = &accRootObj{}
	p.root.init(p)
	return p
}

func accPropString(t *testing.T, obj *accElementObj, prop uintptr) string {
	t.Helper()
	var v accVariant
	if hr := accCbSimpleProp(unsafe.Pointer(&obj.simple), prop, unsafe.Pointer(&v)); hr != accHROk {
		t.Fatalf("GetPropertyValue(%d) hr=0x%x", prop, hr)
	}
	mustErrIf(t, v.VT != accVtBSTR, "property %d vt=%d, want BSTR", prop, v.VT)
	s := accBSTRString(accPtr(uintptr(v.Val)))
	accBSTRFree(uintptr(v.Val))
	return s
}

func TestAccProviderPropertiesAndIdentity(t *testing.T) {
	p := accNewTestProvider(accActions{})
	p.Publish(accTestSnapshot(t, true))
	pin := p.objs[accID("pin", -1)]
	mustErrIf(t, pin == nil, "pin element object missing after publish")
	if name := accPropString(t, pin, accPropName); name != "Pin" {
		t.Errorf("pin name = %q", name)
	}
	var v accVariant
	if hr := accCbSimpleProp(unsafe.Pointer(&pin.simple), accPropEnabled, unsafe.Pointer(&v)); hr != accHROk || v.VT != accVtBool || v.Val == 0 {
		t.Errorf("pin enabled: hr=0x%x vt=%d val=%d", hr, v.VT, v.Val)
	}
	if hr := accCbSimpleProp(unsafe.Pointer(&pin.simple), accPropToggleState, unsafe.Pointer(&v)); hr != accHROk || v.Val != 1 {
		t.Errorf("pin toggle state: hr=0x%x val=%d (want On=1)", hr, v.Val)
	}
	save := p.objs[accID("save", -1)]
	if hr := accCbSimpleProp(unsafe.Pointer(&save.simple), accPropEnabled, unsafe.Pointer(&v)); hr != accHROk || v.Val != 0 {
		t.Errorf("save enabled: hr=0x%x val=%d (want false)", hr, v.Val)
	}
	title := p.objs[accID("title", -1)]
	if name := accPropString(t, title, accPropValue); name != "draft" {
		t.Errorf("title value = %q", name)
	}
	rootName := func() string {
		var rv accVariant
		accCbRootProp(unsafe.Pointer(&p.root.simple), accPropName, unsafe.Pointer(&rv))
		s := accBSTRString(accPtr(uintptr(rv.Val)))
		accBSTRFree(uintptr(rv.Val))
		return s
	}
	if got := rootName(); got != "Unit test window" {
		t.Errorf("root name = %q", got)
	}
	// QueryInterface hands out the pattern interfaces the role supports.
	var ppv unsafe.Pointer
	iidToggle := accIIDToggle
	if hr := accElementQueryInterface(pin, unsafe.Pointer(&iidToggle), unsafe.Pointer(&ppv)); hr != accHROk {
		t.Errorf("QI(Toggle) hr=0x%x", hr)
	} else if ppv != unsafe.Pointer(&pin.toggle) {
		t.Errorf("QI(Toggle) returned %p, want the toggle interface", ppv)
	}
	iidValue := accIIDValue
	ppv = nil
	if hr := accElementQueryInterface(pin, unsafe.Pointer(&iidValue), unsafe.Pointer(&ppv)); hr != accHRNoInterface {
		t.Errorf("QI(Value) on a checkbox hr=0x%x", hr)
	}
	var pat unsafe.Pointer
	if hr := accCbSimplePattern(unsafe.Pointer(&pin.simple), accPatToggle, unsafe.Pointer(&pat)); hr != accHROk || pat == nil {
		t.Errorf("GetPatternProvider(Toggle) hr=0x%x", hr)
	}
	pat = nil
	if hr := accCbSimplePattern(unsafe.Pointer(&pin.simple), accPatInvoke, unsafe.Pointer(&pat)); hr != accHROk || pat != nil {
		t.Errorf("GetPatternProvider(Invoke) on checkbox hr=0x%x", hr)
	}
}

func TestAccStaticTextDoesNotBreakModalTraversal(t *testing.T) {
	view := View{Content: DialogLayer("discard", Dialog{
		Title: "Discard draft?", Content: Text("Discard this note's edits."),
		Cancel: "Keep editing", OnCancel: func() {},
	}, Node{})}
	p := accNewTestProvider(accActions{})
	p.Publish(accScene(t, view, image.Pt(900, 600)))
	var body *accElementObj
	for _, obj := range p.objs {
		if obj.el.Role == accTextRole {
			body = obj
			break
		}
	}
	mustErrIf(t, body == nil, "dialog text missing")
	var fragment unsafe.Pointer
	iid := accIIDFrag
	if hr := accElementQueryInterface(body, unsafe.Pointer(&iid), unsafe.Pointer(&fragment)); hr != accHROk || fragment != unsafe.Pointer(&body.fragment) {
		t.Fatalf("dialog text does not expose fragment navigation: hr=%#x", hr)
	}
	var sibling unsafe.Pointer
	cancel := p.objs[accID("discard-cancel", -1)]
	if hr := accCbFragNavigate(fragment, accNavNext, unsafe.Pointer(&sibling)); hr != accHROk || cancel == nil || sibling != unsafe.Pointer(&cancel.fragment) {
		t.Fatalf("could not navigate from the dialog text to its cancel button: hr=%#x", hr)
	}
}

func TestAccProviderNavigationAndLifecycle(t *testing.T) {
	tableView := func() Node {
		return VStack(6, PushButton("new", Button{Label: "New", Press: func() {}}),
			VirtualTable("table", Table{
				Key:      "rows",
				Columns:  []Column{{Title: "c"}},
				Count:    10,
				Cell:     func(int, int) string { return "cell" },
				Select:   func(int) {},
				Selected: 1,
			}),
		)
	}
	var s scene
	mustErr(t, s.set(tableView()))
	s.layout(image.Pt(400, 400))
	p := accNewTestProvider(accActions{})
	p.Publish(s.accSnapshot())
	table := p.objs[accID("table", -1)]
	row0 := p.objs[accID("table", 0)]
	button := p.objs[accID("new", -1)]
	mustErrIf(t, table == nil || row0 == nil || button == nil, "element objects missing after publish")
	var container unsafe.Pointer
	if hr := accCbSelItemContainer(unsafe.Pointer(&row0.selectionItem), unsafe.Pointer(&container)); hr != accHROk || container != unsafe.Pointer(&table.simple) {
		t.Fatalf("row selection container did not return the table's simple provider: hr=%#x", hr)
	}
	accCbSimpleRelease(container)
	p.mu.Lock()
	first := p.navigateLocked(table, accNavFirst)
	parent := p.navigateLocked(row0, accNavParent)
	next := p.navigateLocked(row0, accNavNext)
	sel := p.selectedObjLocked("table")
	p.mu.Unlock()
	if first == nil || first.el.Row != 0 {
		t.Errorf("table first child row = %d", first.el.Row)
	}
	if parent == nil || parent.el.Key != "table" || parent.el.Row != -1 {
		t.Errorf("row parent = %q row=%d", parent.el.Key, parent.el.Row)
	}
	if next == nil || next.el.Row != 1 {
		t.Errorf("row 0 next sibling row = %d", next.el.Row)
	}
	if sel == nil || sel.el.Row != 1 {
		t.Errorf("selected object row = %d", sel.el.Row)
	}
	trimmed := VStack(6, VirtualTable("table", Table{Key: "rows", Columns: []Column{{Title: "c"}}, Count: 10, Cell: func(int, int) string { return "cell" }, Select: func(int) {}}))
	mustErr(t, s.set(trimmed))
	s.layout(image.Pt(400, 400))
	p.Publish(s.accSnapshot())
	p.mu.Lock()
	dead := button.dead
	p.mu.Unlock()
	mustErrLogIf(t, !dead, "removed button not marked dead")
	var v accVariant
	if hr := accCbSimpleProp(unsafe.Pointer(&button.simple), accPropName, unsafe.Pointer(&v)); hr != accHRElementGone {
		t.Errorf("property on dead element hr=0x%x", hr)
	}
}

func TestAccScrolledRowsRetireUntilClientReleasesThem(t *testing.T) {
	p := accNewTestProvider(accActions{})
	snapshot := func(row int) accSnapshot {
		return accSnapshot{Focus: -1, Elements: []accElement{
			{Key: "table", Role: accListRole, Row: -1, Parent: -1},
			{Key: "table", Role: accRowRole, Row: row, Parent: 0},
		}}
	}
	p.Publish(snapshot(0))
	row := p.objs[accID("table", 0)]
	if count := accCbSimpleAddRef(unsafe.Pointer(&row.simple)); count != 1 {
		t.Fatalf("row reference count = %d, want 1", count)
	}
	for i := 1; i <= 500; i++ {
		p.Publish(snapshot(i))
	}
	if len(p.objs) != 2 || !row.dead {
		t.Fatalf("provider kept %d active objects after scrolling, old row retired=%t", len(p.objs), row.dead)
	}
	if _, retained := accReferenced.Load(row); !retained {
		t.Fatal("a client-held row was released while still referenced")
	}
	p.Publish(snapshot(0))
	if current := p.objs[accID("table", 0)]; current == row || current.id == row.id {
		t.Fatal("a retired row was made current again")
	}
	accCbSimpleRelease(unsafe.Pointer(&row.simple))
	if _, retained := accReferenced.Load(row); retained {
		t.Fatal("the provider still retains the retired row after Release")
	}
}

func TestAccProviderActionsQueue(t *testing.T) {
	var mu sync.Mutex
	var log []string
	record := func(format string, args ...any) {
		mu.Lock()
		log = append(log, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	p := accNewTestProvider(accActions{
		Invoke:   func(key string) { record("invoke:%s", key) },
		Toggle:   func(key string) { record("toggle:%s", key) },
		SetText:  func(key, value string) { record("set:%s=%s", key, value) },
		Select:   func(key string, row int) { record("select:%s/%d", key, row) },
		SetFocus: func(key string) { record("focus:%s", key) },
	})
	p.Publish(accTestSnapshot(t, false))
	button := p.objs[accID("new", -1)]
	pin := p.objs[accID("pin", -1)]
	title := p.objs[accID("title", -1)]
	value := accBSTRAlloc("typed")
	accCbInvoke(unsafe.Pointer(&button.invoke))
	accCbToggleToggle(unsafe.Pointer(&pin.toggle))
	accCbValueSet(unsafe.Pointer(&title.value), accPtr(value))
	accCbFragSetFocus(unsafe.Pointer(&pin.fragment))
	accBSTRFree(uintptr(value))
	p.mu.Lock()
	queued := len(p.queue)
	p.mu.Unlock()
	mustErrIf(t, queued != 4, "queued actions = %d, want 4", queued)
	p.Publish(func() accSnapshot {
		var s scene
		mustErr(t, s.set(VStack(6, VirtualTable("table", Table{
			Key: "rows", Columns: []Column{{Title: "c"}}, Count: 3,
			Cell: func(int, int) string { return "x" }, Select: func(int) {},
		}))))
		s.layout(image.Pt(400, 300))
		snap := s.accSnapshot()
		snap.Title = "rows"
		return snap
	}())
	mustErrIf(t, p.objs[accID("table", -1)] == nil, "table element missing")
	row1 := p.objs[accID("table", 1)]
	mustErrIf(t, row1 == nil, "row 1 missing")
	accSelItemPick(unsafe.Pointer(&row1.selectionItem))
	p.Drain()
	mu.Lock()
	defer mu.Unlock()
	want := []string{"invoke:new", "toggle:pin", "set:title=typed", "focus:pin", "select:table/1"}
	mustErrIf(t, fmt.Sprint(log) != fmt.Sprint(want), "drained actions = %v, want %v", log, want)
}

var (
	accCoCreate          = accOle32.NewProc("CoCreateInstance")
	accSysFreeBSTR       = accOleaut.NewProc("SysFreeString")
	accPeekMessage       = user32.NewProc("PeekMessageW")
	accDestroyWin        = user32.NewProc("DestroyWindow")
	accCLSIDUiautomation = windows.GUID{Data1: 0xFF48DBA4, Data2: 0x60EF, Data3: 0x4201, Data4: [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E}}
	accIIDUIAutomation   = windows.GUID{Data1: 0x30CBE57D, Data2: 0xD9D0, Data3: 0x452A, Data4: [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE}}
)

type accMsg struct {
	Hwnd    uintptr
	Message uint32
	_       uint32
	Wparam  uintptr
	Lparam  uintptr
	Time    uint32
	_       uint32
	Pt      point
}

type accWndClassEx struct {
	Size                uint32
	Style               uint32
	WndProc             uintptr
	ClsExtra, WndExtra  int32
	Instance            uintptr
	Icon, Cursor, Brush uintptr
	MenuName, ClassName *uint16
	IconSm              uintptr
}

var accTestWndProc = syscall.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
	r, _, _ := defWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
})

//go:uintptrescapes
func accCallV(obj unsafe.Pointer, index int, args ...uintptr) (uintptr, syscall.Errno) {
	vt := *(*unsafe.Pointer)(obj)
	fn := (*[64]uintptr)(vt)[index]
	switch len(args) {
	case 0:
		r1, _, err := syscall.SyscallN(fn, uintptr(obj))
		return r1, err
	case 1:
		r1, _, err := syscall.SyscallN(fn, uintptr(obj), args[0])
		return r1, err
	case 2:
		r1, _, err := syscall.SyscallN(fn, uintptr(obj), args[0], args[1])
		return r1, err
	default:
		r1, _, err := syscall.SyscallN(fn, uintptr(obj), args[0], args[1], args[2])
		return r1, err
	}
}

//go:uintptrescapes
func accCallV1(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	v, _ := accCallV(obj, index, args...)
	return v
}

func accPtr(u uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&u)) }

func accClientBSTR(p uintptr) string {
	s := accBSTRString(accPtr(p))
	accSysFreeBSTR.Call(p)
	return s
}

func TestAccUIAClientEndToEnd(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	module, _, _ := getModule.Call(0, 0)
	class := windows.StringToUTF16Ptr(fmt.Sprintf("GofastrAccTest%d", os.Getpid()))
	wc := accWndClassEx{Size: uint32(unsafe.Sizeof(accWndClassEx{})), WndProc: accTestWndProc, Instance: module, ClassName: class}
	if r, _, _ := registerClass.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		t.Skip("could not register a window class")
	}
	title := windows.StringToUTF16Ptr("Accessibility test window")
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x00CF0000, 100, 100, 420, 460, 0, 0, module, 0)
	if hwnd == 0 {
		t.Skipf("could not create a window: %v", err)
	}
	defer accDestroyWin.Call(hwnd)
	var mu sync.Mutex
	var invoked, toggled bool
	p, err := accAttachProvider(hwnd, accActions{Invoke: func(string) { mu.Lock(); invoked = true; mu.Unlock() }, Toggle: func(string) { mu.Lock(); toggled = true; mu.Unlock() }})
	if err != nil {
		t.Skipf("UI Automation provider unavailable: %v", err)
	}
	defer p.Close()
	snapshot := func(checked bool) accSnapshot {
		snap := accTestSnapshot(t, checked)
		snap.Title = "Accessibility test window"
		return snap
	}
	p.Publish(snapshot(false))
	pump := func() {
		var m accMsg
		for {
			r, _, _ := accPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
			if r == 0 {
				return
			}
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	// The client runs one call per iteration so the pump keeps servicing
	// messages between COM round trips.
	var uia, root, walker unsafe.Pointer
	type element struct {
		name         string
		ctl, enabled int32
		ptr          unsafe.Pointer
	}
	var elements []element
	byName := map[string]element{}
	var pattern unsafe.Pointer
	var state int32
	steps := []struct {
		name string
		run  func() error
	}{
		{"connect", func() error {
			var iface unsafe.Pointer
			r, _, _ := accCoCreate.Call(uintptr(unsafe.Pointer(&accCLSIDUiautomation)), 0, 1, uintptr(unsafe.Pointer(&accIIDUIAutomation)), uintptr(unsafe.Pointer(&iface)))
			if int32(r) < 0 || iface == nil {
				return fmt.Errorf("CoCreateInstance(CUIAutomation) hr=0x%x (no interactive desktop?)", r)
			}
			uia = iface
			return nil
		}},
		{"root", func() error {
			var slot uintptr
			accCallV(uia, 6, hwnd, uintptr(unsafe.Pointer(&slot)))
			root = accPtr(slot)
			if root == nil {
				return fmt.Errorf("ElementFromHandle returned nothing")
			}
			return nil
		}},
		{"root name", func() error {
			var b uintptr
			accCallV(root, 23, uintptr(unsafe.Pointer(&b)))
			if got := accClientBSTR(b); got != "Accessibility test window" {
				return fmt.Errorf("root name = %q", got)
			}
			return nil
		}},
		{"walker", func() error {
			var slot uintptr
			accCallV(uia, 14, uintptr(unsafe.Pointer(&slot)))
			walker = accPtr(slot)
			if walker == nil {
				return fmt.Errorf("ControlViewWalker returned nothing")
			}
			return nil
		}},
		{"first child", func() error {
			var slot uintptr
			accCallV(walker, 4, uintptr(root), uintptr(unsafe.Pointer(&slot)))
			child := accPtr(slot)
			for child != nil {
				var b uintptr
				accCallV(child, 23, uintptr(unsafe.Pointer(&b)))
				var ctl, enabled int32
				accCallV(child, 21, uintptr(unsafe.Pointer(&ctl)))
				accCallV(child, 28, uintptr(unsafe.Pointer(&enabled)))
				e := element{accClientBSTR(b), ctl, enabled, child}
				elements = append(elements, e)
				byName[e.name] = e
				slot = 0
				accCallV(walker, 6, uintptr(child), uintptr(unsafe.Pointer(&slot)))
				child = accPtr(slot)
			}
			if len(elements) == 0 {
				return fmt.Errorf("no children visible under the window element")
			}
			return nil
		}},
		{"control types", func() error {
			for _, check := range []struct {
				name    string
				ctl     int32
				enabled int32
			}{
				{"New note", 50000, 1},
				{"Save", 50000, 0},
				{"Title", 50004, 1},
				{"Pin", 50002, 1},
				{"ready", 50020, 1},
			} {
				e, ok := byName[check.name]
				if !ok {
					return fmt.Errorf("element %q not found among %d children", check.name, len(elements))
				}
				if e.ctl != check.ctl {
					return fmt.Errorf("%q control type = %d, want %d", check.name, e.ctl, check.ctl)
				}
				if e.enabled != check.enabled {
					return fmt.Errorf("%q enabled = %d, want %d", check.name, e.enabled, check.enabled)
				}
			}
			return nil
		}},
		{"invoke pattern", func() error {
			var slot uintptr
			hr, _ := accCallV(byName["New note"].ptr, 16, 10000, uintptr(unsafe.Pointer(&slot)))
			pattern = accPtr(slot)
			if int32(hr) < 0 || pattern == nil {
				return fmt.Errorf("GetCurrentPattern(Invoke) hr=0x%x", hr)
			}
			return nil
		}},
		{"invoke", func() error {
			accCallV(pattern, 3)
			return nil
		}},
		{"invoke drained", func() error {
			mu.Lock()
			defer mu.Unlock()
			if !invoked {
				return fmt.Errorf("Invoke pattern did not reach the provider actions")
			}
			return nil
		}},
		{"toggle pattern", func() error {
			var slot uintptr
			hr, _ := accCallV(byName["Pin"].ptr, 16, 10015, uintptr(unsafe.Pointer(&slot)))
			pattern = accPtr(slot)
			if int32(hr) < 0 || pattern == nil {
				return fmt.Errorf("GetCurrentPattern(Toggle) hr=0x%x", hr)
			}
			return nil
		}},
		{"toggle off", func() error {
			accCallV(pattern, 4, uintptr(unsafe.Pointer(&state)))
			if state != 0 {
				return fmt.Errorf("Pin toggle state = %d, want Off=0", state)
			}
			return nil
		}},
		{"toggle", func() error {
			accCallV(pattern, 3)
			return nil
		}},
		{"toggle drained", func() error {
			mu.Lock()
			defer mu.Unlock()
			if !toggled {
				return fmt.Errorf("Toggle pattern did not reach the provider actions")
			}
			return nil
		}},
		{"republish", func() error {
			p.Publish(snapshot(true))
			return nil
		}},
		{"toggle on", func() error {
			accCallV(pattern, 4, uintptr(unsafe.Pointer(&state)))
			if state != 1 {
				return fmt.Errorf("Pin toggle state after republish = %d, want On=1", state)
			}
			return nil
		}},
	}
	for _, step := range steps {
		if err := step.run(); err != nil {
			t.Errorf("%s: %v", step.name, err)
			return
		}
		p.Drain()
		pump()
	}
}

func TestSectionedButtonItemStatus(t *testing.T) {
	p := accNewTestProvider(accActions{})
	row := accElement{Key: "row", Row: -1, Role: accButtonRole, Selected: true}
	snap := accSnapshot{Elements: []accElement{row}, Focus: -1}
	for _, want := range []string{"Selected", ""} {
		snap.hash()
		p.Publish(snap)
		obj := p.objs[accID("row", -1)]
		if got := accPropString(t, obj, accPropItemStatus); got != want {
			t.Fatalf("item status = %q, want %q", got, want)
		}
		snap.Elements[0].Selected = false
	}
}

func testDirectXAppMenu() error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	shown, selected, finished := false, false, false
	const draft = "latest draft"
	typed, saved := "", ""
	window, err := newGPUWindow(ctx, func() View {
		v := View{Title: "DirectX app menu fixture", fileDrops: true, Content: TextInput("editor", Field{
			Value: typed, Change: func(s string) { typed = s },
		}).Height(50)}
		if shown {
			v.appMenu = screenAppMenu{
				pane: nativeframe.PaneView{Key: "editor", AppMenu: []nativeui.MenuGroup{{Label: "File",
					Entries: []nativeui.MenuEntry{{Label: "Save", ActionID: "save"}},
				}}},
				state: winmenu.State{HasController: true},
				action: func(_ int, id string) {
					if id == "save" {
						saved, shown = typed, false
					}
				},
			}
		}
		return v
	})
	if err != nil {
		return err
	}
	getMenu := user32.NewProc("GetMenu")
	var before rect
	var failure error
	game := &gpuTestGame{gpuWindow: window, afterDraw: func(screen *ebiten.Image) {
		var hwnd, bar uintptr
		var client rect
		ebiten.RunOnMainThread(func() {
			if hwnd = findGPUWindow(); hwnd != 0 {
				client = appMenuClient(hwnd)
				bar, _, _ = getMenu.Call(hwnd)
			}
		})
		if hwnd == 0 {
			return
		}
		if !shown && !selected {
			before = client
			window.scene.request("editor")
			shown = true
			window.dirty.Store(true)
			ebiten.ScheduleFrame()
			return
		}
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if client != before || screen.Bounds().Size() != image.Pt(int(client.Right), int(client.Bottom)) || info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			failure = fmt.Errorf("menu changed client %+v to %+v, buffer %v, renderer %v", before, client, screen.Bounds(), info.GraphicsLibrary)
			cancel()
			return
		}
		if saved == draft && bar == 0 {
			if window.scene.focus != "editor" {
				failure = fmt.Errorf("menu moved focus to %q", window.scene.focus)
			}
			finished = true
			cancel()
			return
		}
		if bar != 0 && !selected {
			editor, ok := window.scene.find("editor")
			if !ok {
				failure = fmt.Errorf("editor is missing")
				cancel()
				return
			}
			window.replaceInput(editor, 0, 0, draft)
			selected = true
			ebiten.RunOnMainThread(func() { selectNativeGPUMenu(hwnd) })
		}
	}}
	if err := runGPUWindow(window, nil, game); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	if !finished {
		return fmt.Errorf("menu action or removal did not finish. Saved value: %q", saved)
	}
	return nil
}

func TestGPUAppMenuNativeSelection(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	h := menuScreens(t, func(work func() func()) { work()() })
	menu := &gpuAppMenu{}
	menu.attach(hwnd)
	client := appMenuClient(hwnd)
	getFocus := user32.NewProc("GetFocus")
	focus, _, _ := getFocus.Call()
	menu.sync(h.view.appMenu)
	bar, popup := testGPUMenuHandles(t, hwnd)
	if next := appMenuClient(hwnd); next != client {
		t.Fatalf("attaching the menu resized the client from %+v to %+v", client, next)
	}
	if next, _, _ := getFocus.Call(); next != focus {
		t.Fatalf("attaching the menu moved focus from %#x to %#x", focus, next)
	}
	selectTestGPUMenu(t, hwnd, menu)
	view := h.view.appMenu
	if id := menu.take(view); id == "new" {
		view.action(view.pane.Level, id)
	} else {
		t.Fatalf("File > New note queued %q", id)
	}
	h.refresh()
	menu.sync(h.view.appMenu)
	testDeadGPUMenus(t, bar, popup)
	bar, popup = testGPUMenuHandles(t, hwnd)
	h.node("pane1-field-title").value.(Field).Change("Packing list")
	h.node("pane1-field-body").value.(Field).Change("boots\nsocks")
	h.refresh()
	menu.sync(h.view.appMenu)
	if next, _ := testGPUMenuHandles(t, hwnd); next != bar {
		t.Fatal("editing rebuilt the menu")
	}
	selectTestGPUMenu(t, hwnd, menu, 0x28)
	w := &gpuWindow{current: h.view}
	mustErrIf(t, w.closeRequested(true) || !w.dirty.Load(), "a close request with pending edits should refresh the prompt")
	h.refresh()
	if id := menu.take(h.view.appMenu); id != "" {
		t.Fatalf("queued selection %q ran behind the leave prompt", id)
	}
	menu.sync(h.view.appMenu)
	getState := user32.NewProc("GetMenuState")
	for _, handle := range []uintptr{bar, popup} {
		state, _, _ := getState.Call(handle, 0, 0x0400)
		mustErrIf(t, uint32(state) == ^uint32(0) || state&0x0001 == 0, "item in %#x is not grayed: %#x", handle, state)
	}
	send(hwnd, winmenu.WMMenuCommand, 1, popup)
	h.node("ask-stay").value.(Button).Press()
	h.refresh()
	menu.sync(h.view.appMenu)
	if id := menu.take(h.view.appMenu); id != "" {
		t.Fatalf("selection sent to the disabled menu later ran %q", id)
	}
	selectTestGPUMenu(t, hwnd, menu, 0x28)
	view = h.view.appMenu
	if id := menu.take(view); id == "save" {
		view.action(view.pane.Level, id)
	} else {
		t.Fatalf("File > Save note queued %q", id)
	}
	if len(h.f.Saved) != 1 || h.f.Saved[0]["title"] != "Packing list" || h.f.Saved[0]["body"] != "boots\nsocks" {
		t.Fatalf("File > Save note submitted %v", h.f.Saved)
	}
	h.refresh()
	menu.sync(h.view.appMenu)
	testDeadGPUMenus(t, bar, popup)
	bar, popup = testGPUMenuHandles(t, hwnd)
	h.w.controller.OpenTab(1)
	h.refresh()
	menu.sync(h.view.appMenu)
	mustErrIf(t, menu.bar.Handle() != 0 || appMenuClient(hwnd) != client, "switching to Settings did not remove the bar and restore the client area")
	testDeadGPUMenus(t, bar, popup)
	h.w.controller.OpenTab(0)
	h.refresh()
	menu.sync(h.view.appMenu)
	bar, popup = testGPUMenuHandles(t, hwnd)
	destroyWindow.Call(hwnd)
	testDeadGPUMenus(t, bar, popup)
	if _, found := gpuMenusByHandle.Load(hwnd); found || menu.hwnd != 0 {
		t.Fatal("destroying the window retained the menu subclass")
	}
}

func openPrivateGPUWindow(t *testing.T) uintptr {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	previous, _, err := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	if previous == 0 {
		t.Skipf("cannot get the current desktop: %v", err)
	}
	name := wide(fmt.Sprintf("GoFastrGPUTest-%d", windows.GetCurrentProcessId()))
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x000F01FF, 0)
	runtime.KeepAlive(name)
	if desktop == 0 {
		t.Skipf("cannot create a private desktop: %v", err)
	}
	t.Cleanup(func() { user32.NewProc("CloseDesktop").Call(desktop) })
	useDesktop := user32.NewProc("SetThreadDesktop")
	if ok, _, err := useDesktop.Call(desktop); ok == 0 {
		t.Skipf("cannot use a private desktop: %v", err)
	}
	t.Cleanup(func() { useDesktop.Call(previous) })
	instance, err := initWindowClass()
	mustErr(t, err)
	class, title := wide(windowClassName), wide("GPU window fixture")
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x00cf0000, 40, 40, 800, 600, 0, 0, instance, 0)
	runtime.KeepAlive(class)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if alive, _, _ := user32.NewProc("IsWindow").Call(hwnd); alive != 0 {
			destroyWindow.Call(hwnd)
		}
	})
	showWindow.Call(hwnd, 5)
	setFocus.Call(hwnd)
	return hwnd
}

func selectTestGPUMenu(t *testing.T, hwnd uintptr, menu *gpuAppMenu, keys ...uintptr) {
	t.Helper()
	selectNativeGPUMenu(hwnd, keys...)
	// Windows can post WM_MENUCOMMAND after unwinding the menu loop.
	var msg message
	peekMessage := user32.NewProc("PeekMessageW")
	for {
		ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), hwnd, 0, 0, 1)
		if ok == 0 {
			break
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	mustErrIf(t, menu.tracking || menu.pending.popup == 0, "Windows did not finish the menu selection")
}

func selectNativeGPUMenu(hwnd uintptr, keys ...uintptr) {
	for _, key := range append(append([]uintptr{0x28}, keys...), 0x0d) {
		postMessage.Call(hwnd, 0x0100, key, 0)
	}
	done := make(chan struct{})
	timer := time.AfterFunc(time.Second, func() {
		postMessage.Call(hwnd, 0x001f, 0, 0)
		close(done)
	})
	send(hwnd, menuSysCommand, menuSysKey, 0)
	if !timer.Stop() {
		<-done
	}
}

func testGPUMenuHandles(t *testing.T, hwnd uintptr) (bar, popup uintptr) {
	t.Helper()
	bar, _, _ = user32.NewProc("GetMenu").Call(hwnd)
	popup, _, _ = user32.NewProc("GetSubMenu").Call(bar, 0)
	mustErrIf(t, bar == 0 || popup == 0, "native bar %#x or popup %#x is missing", bar, popup)
	return bar, popup
}

func testDeadGPUMenus(t *testing.T, handles ...uintptr) {
	t.Helper()
	isMenu := user32.NewProc("IsMenu")
	for _, h := range handles {
		if exists, _, _ := isMenu.Call(h); exists != 0 {
			t.Errorf("menu handle %#x still exists", h)
		}
	}
}

func newGPUNotificationTest(t *testing.T, run nativeframe.Runner) (*framefixture.Fixture, *screens, *gpuWindow) {
	t.Helper()
	f := framefixture.New(t)
	f.NotificationAreaMenu = func(s nativeui.Screen) []nativeui.MenuEntry {
		switch s.Title {
		case "Notes":
			return []nativeui.MenuEntry{{ActionID: "new", Label: "New note"}}
		case "Note":
			return []nativeui.MenuEntry{{ActionID: "copy", Label: "Copy title & text"}, {ActionID: "save", Label: "Save note"}}
		case "Rows":
			return []nativeui.MenuEntry{{ActionID: "sheet", Label: "Open sheet"}}
		}
		return nil
	}
	app := nativeframe.App{Name: "Fixture", ID: "dev.example.fixture", NotificationAreaIcon: true,
		Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	s := newScreens(app, t.TempDir(), run, func(time.Duration, func()) func() bool { return func() bool { return true } }, nil, nil)
	t.Cleanup(func() { _ = s.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), s.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 650))
	return f, s, w
}

func attachGPUNotificationTest(t *testing.T, w *gpuWindow, hwnd uintptr, notify func(uint32, *wintray.NotifyIconData) bool) {
	t.Helper()
	icon := wintray.NewIcon(hwnd, wmGPUNotificationArea, w.current.notificationArea.name)
	icon.Notify = notify
	w.tray.attach(hwnd, icon, func() {})
	mustErrIf(t, w.tray.hwnd != hwnd || !icon.Registered(), "could not attach the notification-area icon")
	w.tray.sync(w.notificationAreaView())
}

func refreshGPUNotificationTest(w *gpuWindow) {
	w.refresh()
	w.tray.sync(w.notificationAreaView())
}

func TestGPUNotificationAreaContracts(t *testing.T) {
	hwnd := openPrivateGPUWindow(t)
	testGPUNotificationAreaUsesActivePaneAndLiveDraft(t, hwnd)
	testGPUNotificationAreaRejectsObsoleteAndBlockedChoices(t, hwnd)
	testGPUNotificationAreaCloseGuardsDirtySheet(t, hwnd)
	testGPUNotificationAreaLifecycle(t, hwnd)
}

func testGPUNotificationAreaLifecycle(t *testing.T, hwnd uintptr) {
	t.Helper()
	_, _, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	if _, attached := gpuTrayWindows.Load(hwnd); attached {
		t.Fatal("the window attached a tray subclass before registration")
	}
	var calls []uint32
	attachGPUNotificationTest(t, w, hwnd, func(command uint32, data *wintray.NotifyIconData) bool {
		calls = append(calls, command)
		mustErrLogIf(t, data.Window != hwnd || data.ID != wintray.IconID, "notification icon identity is HWND %#x, ID %d", data.Window, data.ID)
		mustErrLogIf(t, command == wintray.NIMAdd && (data.Callback != wmGPUNotificationArea || windows.UTF16ToString(data.Tip[:]) != "Fixture" || data.Icon == 0),
			"notification icon registration = %+v", data)
		return true
	})
	showWindow.Call(hwnd, 7)
	send(hwnd, wmGPUNotificationArea, 0, (wintray.IconID+1)<<16|0x0400)
	mustErrIf(t, wintray.Restored(hwnd), "a different icon restored the window")
	send(hwnd, wmGPUNotificationArea, 0, wintray.IconID<<16|0x0401)
	mustErrIf(t, !wintray.Restored(hwnd), "activation did not restore the minimized window")
	showWindow.Call(hwnd, 0)
	w.tray.popup(func(_, _, _ uintptr) uintptr { return wintray.OpenItem })
	mustErrIf(t, !wintray.Restored(hwnd), "Open did not show the hidden window")
	w.tray.popup(func(_, _, _ uintptr) uintptr { return wintray.FirstActionItem })
	mustErrIf(t, w.tray.pendingCommand() != wintray.ScreenAction, "the popup did not queue New note")
	taskbar := wide("TaskbarCreated")
	msg, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(taskbar)))
	runtime.KeepAlive(taskbar)
	mustErrIf(t, msg == 0, "could not register TaskbarCreated")
	send(hwnd, uint32(msg), 0, 0)
	if closeWindow, id := w.tray.take(); closeWindow || id != "" {
		t.Fatalf("taskbar recreation kept an old command (%t, %q)", closeWindow, id)
	}
	destroyWindow.Call(hwnd)
	if _, attached := gpuTrayWindows.Load(hwnd); attached || w.tray.icon != nil {
		t.Fatal("destroying the window left the notification-area subclass or icon attached")
	}
	want := []uint32{wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete, wintray.NIMAdd, wintray.NIMSetVersion, wintray.NIMDelete}
	mustErrIf(t, !slices.Equal(calls, want), "shell calls = %v, want %v", calls, want)
}

func testGPUNotificationAreaUsesActivePaneAndLiveDraft(t *testing.T, hwnd uintptr) {
	t.Helper()
	f, s, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	s.controller.OpenRow(0, 0)
	w.refresh()
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	w.tray.popup(func(menu, owner, iconWindow uintptr) uintptr {
		mustErrIf(t, owner != hwnd || iconWindow != hwnd, "popup owner and icon windows = %#x and %#x, want %#x", owner, iconWindow, hwnd)
		count, _, _ := user32.NewProc("GetMenuItemCount").Call(menu)
		if w.tray.view.pane.Level != 1 || count != 6 {
			t.Fatalf("detail pane level = %d, popup items = %d", w.tray.view.pane.Level, count)
		}
		var label [64]uint16
		user32.NewProc("GetMenuStringW").Call(menu, wintray.FirstActionItem, uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), 0)
		if got := windows.UTF16ToString(label[:]); got != "Copy title && text" {
			t.Fatalf("first authored menu label = %q", got)
		}
		return wintray.FirstActionItem + 1
	})
	editor, ok := w.scene.find("pane1-field-body")
	mustErrIf(t, !ok || !editor.editable(), "missing editable detail body")
	w.replaceInput(editor, 0, len(editor.state.edit.value), "boots\nsocks")
	s.resized(720, "")
	refreshGPUNotificationTest(w)
	closing, id := w.tray.take()
	mustErrIf(t, closing || id != "save" || w.applyNotificationAreaChoice(closing, id), "detail selection = (%t, %q)", closing, id)
	mustErrIf(t, len(f.Saved) != 1 || f.Saved[0]["body"] != "boots\nsocks", "Save note received %v", f.Saved)
}

func testGPUNotificationAreaRejectsObsoleteAndBlockedChoices(t *testing.T, hwnd uintptr) {
	t.Helper()
	var held func() func()
	hold := false
	_, s, w := newGPUNotificationTest(t, func(work func() func()) {
		if hold {
			held = work
		} else {
			work()()
		}
	})
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	expectEmpty := func() {
		t.Helper()
		if closing, id := w.tray.take(); closing || id != "" {
			t.Fatalf("obsolete choice dispatched (%t, %q)", closing, id)
		}
	}
	chooseAction := func(_, _, _ uintptr) uintptr { return wintray.FirstActionItem }
	w.tray.popup(func(_, _, _ uintptr) uintptr {
		enableWindow.Call(hwnd, 0)
		enableWindow.Call(hwnd, 1)
		return wintray.FirstActionItem
	})
	expectEmpty()
	w.tray.popup(func(_, _, _ uintptr) uintptr {
		enableWindow.Call(hwnd, 0)
		enableWindow.Call(hwnd, 1)
		return wintray.CloseItem
	})
	expectEmpty()
	w.tray.popup(chooseAction)
	s.controller.OpenTab(2)
	refreshGPUNotificationTest(w)
	expectEmpty()
	w.tray.popup(chooseAction)
	hold = true
	s.controller.Action(0, "count")
	refreshGPUNotificationTest(w)
	hold = false
	held()()
	refreshGPUNotificationTest(w)
	expectEmpty()
	s.controller.Action(0, "sheet")
	refreshGPUNotificationTest(w)
	w.tray.popup(func(menu, _, _ uintptr) uintptr {
		if count, _, _ := user32.NewProc("GetMenuItemCount").Call(menu); count != 2 {
			t.Fatalf("a modal sheet left authored entries in the popup, got %d items", count)
		}
		return wintray.FirstActionItem
	})
	expectEmpty()
}

func testGPUNotificationAreaCloseGuardsDirtySheet(t *testing.T, hwnd uintptr) {
	t.Helper()
	_, s, w := newGPUNotificationTest(t, func(work func() func()) { work()() })
	attachGPUNotificationTest(t, w, hwnd, func(uint32, *wintray.NotifyIconData) bool { return true })
	defer w.tray.detach()
	s.controller.OpenTab(2)
	s.controller.Action(0, "sheet")
	s.controller.Edit(1, "name", "Errands")
	refreshGPUNotificationTest(w)
	chooseClose := func(_, _, _ uintptr) uintptr { return wintray.CloseItem }
	applyClose := func() bool {
		w.tray.popup(chooseClose)
		closing, id := w.tray.take()
		mustErrIf(t, !closing || id != "", "Close selection = (%t, %q)", closing, id)
		closed := w.applyNotificationAreaChoice(closing, id)
		w.tray.sync(w.notificationAreaView())
		return closed
	}
	mustErrIf(t, applyClose() || s.asking == nil, "Close did not ask about the draft")
	w.tray.popup(chooseClose)
	if closing, id := w.tray.take(); closing || id != "" {
		t.Fatal("Close dispatched again while the leave prompt was open")
	}
	press := func(key string) {
		t.Helper()
		item, ok := w.scene.find(key)
		mustErrIf(t, !ok, "the leave prompt has no %q button", key)
		item.node.value.(Button).Press()
	}
	press("ask-stay")
	refreshGPUNotificationTest(w)
	p := s.controller.Frame(true).Sheet
	mustErrIf(t, w.closing || p == nil || p.Pane.Form == nil || !w.tray.icon.Registered() ||
		!slices.ContainsFunc(p.Pane.Form.Fields, func(f nativeframe.FieldView) bool { return f.Key == "name" && f.Value == "Errands" }),
		"Keep Editing did not preserve the sheet, draft and icon")
	mustErrIf(t, applyClose() || s.asking == nil, "Close did not ask again after Keep Editing")
	press("ask-discard")
	mustErrIf(t, !w.closeRequested(false), "discarding the draft did not approve the close")
}

func TestGPUNotificationAreaRequiresName(t *testing.T) {
	f := framefixture.New(t)
	for _, name := range []string{" ", "\x00Notes"} {
		app := nativeframe.App{Name: name, ID: "dev.example.fixture", NotificationAreaIcon: true,
			Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
		if err := RunScreens(t.Context(), app); err == nil || !strings.Contains(err.Error(), "App.Name") {
			t.Fatalf("RunScreens with name %q returned %v", name, err)
		}
	}
}

func TestNativeViewportDuringReplay(t *testing.T) {
	if os.Getenv("GOFASTR_DESKTOP_WINDOW_TEST") != "1" {
		t.Skip("set GOFASTR_DESKTOP_WINDOW_TEST=1 on Windows to exercise the native window")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const initial = 1_000_000
	count, selected := initial, -1
	follow := true
	view := func() View {
		return View{Title: "Log Explorer test", Table: Table{
			Key: "all", Columns: []Column{{Title: "Message", Width: 200}},
			Count: count, Follow: follow, Selected: selected,
			Cell: func(row, _ int) string { return fmt.Sprintf("Entry %d", row+1) },
			Select: func(row int) {
				selected = row
				follow = false
			},
		}}
	}
	w, err := openWindow(view)
	mustErr(t, err)
	defer w.close()
	const getTop = lvmBase + 39
	top := int(send(w.table, getTop, 0, 0))
	mustErrIf(t, top < initial-100, "initial top row = %d, want live tail", top)
	const target = initial - 6
	w.selectRow(target, lvSelected|lvFocused)
	send(w.hwnd, wmSelect, 0, 0)
	mustErrIf(t, selected != target || follow, "selection = %d, follow = %t", selected, follow)
	for range 500 {
		count += 100
		send(w.hwnd, wmRefresh, 0, 0)
		if got := int(send(w.table, getTop, 0, 0)); got != top {
			t.Fatalf("at %d rows, paused viewport moved from %d to %d", count, top, got)
		}
		if got := w.selectedRow(); got != target {
			t.Fatalf("at %d rows, native selection = %d, want %d", count, got, target)
		}
	}
	w.drag(w.splitX - 120)
	if got := w.selectedRow(); got != target {
		t.Fatalf("resizing the split changed selection to %d", got)
	}
	buffer := [32]uint16{}
	n := displayInfo{Header: notification{From: w.table, Code: lvnGetDisplay}, Item: listItem{Mask: lvText, Index: target, Text: &buffer[0], TextLimit: int32(len(buffer))}}
	sendPtr(w.hwnd, wmNotify, idTable, unsafe.Pointer(&n))
	if got := string(utf16.Decode(buffer[:13])); got != "Entry 999995\x00" {
		t.Fatalf("virtual row text = %q", got)
	}
	follow = true
	w.render(view())
	if tail := int(send(w.table, getTop, 0, 0)); tail < count-100 {
		t.Fatalf("resumed top row = %d, want the live tail at %d", tail, count)
	}
}

func TestNativeHostWindowLifecycle(t *testing.T) {
	if os.Getenv("GOFASTR_DESKTOP_WINDOW_TEST") != "1" {
		t.Skip("set GOFASTR_DESKTOP_WINDOW_TEST=1 on Windows to exercise the native window")
	}
	app := framework.NewApp(framework.WithConfig(framework.AppConfig{
		Name: "Desktop lifecycle test", DisableSignalHandling: true,
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	updates := make(chan struct{}, 1)
	views := 0
	err := app.Run(ctx, Host{
		Updates: updates, NativeControls: true,
		View: func() View {
			select {
			case <-app.ServicesReady():
			default:
				t.Error("view was called before GoFastr services were ready")
			}
			views++
			if views == 1 {
				updates <- struct{}{}
			} else {
				cancel()
			}
			return View{Title: "Desktop lifecycle test"}
		},
	})
	mustErr(t, err)
	mustErrIf(t, views != 2, "rendered %d views, want initial render and one worker update", views)
}
