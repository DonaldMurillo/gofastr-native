package winhost

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestKeepAwakeFlagsAndOwnerScoping(t *testing.T) {
	if got := keepAwakeFlags(true); got != esContinuous|esDisplayRequired|esSystemRequired {
		t.Fatalf("enabled flags = 0x%x", got)
	}
	if got := keepAwakeFlags(false); got != esContinuous {
		t.Fatalf("release flags = 0x%x", got)
	}

	var calls []uint32
	succeed := true
	record := func(flags uint32) uint32 {
		calls = append(calls, flags)
		if !succeed {
			return 0
		}
		return esContinuous
	}

	var nilGroup *KeepAwakeGroup
	if nilGroup.Bind(func(use func(uintptr)) { use(1) })(true) ||
		NewKeepAwakeGroupWith(record).Bind(nil)(true) ||
		NewKeepAwakeGroupWith(nil).Bind(func(use func(uintptr)) { use(1) })(true) {
		t.Fatal("nil group or callbacks succeeded")
	}

	group := NewKeepAwakeGroupWith(record)
	var hwnd uintptr
	owner := group.Bind(func(use func(uintptr)) { use(hwnd) })
	if owner(true) || len(calls) != 0 {
		t.Fatalf("enabling without a live owner HWND succeeded or called Win32: calls=%#x", calls)
	}
	hwnd = 42
	if !owner(true) || !owner(true) {
		t.Fatal("enabling with a live owner failed")
	}
	if !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired}) {
		t.Fatalf("execution state calls after enable = %#x", calls)
	}
	// A different unbound/inactive owner releasing must not drop an active owner.
	other := group.Bind(func(use func(uintptr)) { use(0) })
	if !other(false) {
		t.Fatal("releasing an inactive owner failed")
	}
	if !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired}) {
		t.Fatalf("inactive owner release cleared thread state: calls=%#x", calls)
	}
	// A failed 1->0 release keeps the owner active so a retry clears the state.
	succeed = false
	hwnd = 0
	if owner(false) {
		t.Fatal("zero return from SetThreadExecutionState(release) reported success")
	}
	succeed = true
	// Releasing during teardown may see hwnd == 0 after the window hides or begins closing.
	if !owner(false) || !owner(false) {
		t.Fatal("releasing without an HWND failed")
	}
	if !slices.Equal(calls, []uint32{
		esContinuous | esDisplayRequired | esSystemRequired,
		esContinuous,
		esContinuous,
	}) {
		t.Fatalf("execution state calls = %#x", calls)
	}
	if NewKeepAwakeGroupWith(func(uint32) uint32 { return 0 }).Bind(func(use func(uintptr)) { use(42) })(true) {
		t.Fatal("zero return from SetThreadExecutionState(enable) reported success")
	}
}

func TestKeepAwakeGroupCloseRetriesOutstandingRelease(t *testing.T) {
	state := esContinuous
	failRelease := false
	group := NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		if flags == esContinuous && failRelease {
			return 0
		}
		previous := state
		state = flags
		return previous
	})
	owner := group.Bind(func(use func(uintptr)) { use(1) })
	if !owner(true) {
		t.Fatal("enabling keep-awake failed")
	}
	failRelease = true
	if owner(false) || group.Close() || state == esContinuous {
		t.Fatalf("failed releases cleared thread state: %#x", state)
	}
	failRelease = false
	if !group.Close() || state != esContinuous {
		t.Fatalf("closing the group left thread state active: %#x", state)
	}
	if owner(true) || !owner(false) || state != esContinuous {
		t.Fatalf("closed group changed thread state: %#x", state)
	}
}

type keepAwakeTestSurface struct {
	services nativeframe.DesktopServices
}

func (s *keepAwakeTestSurface) Changed()                                  {}
func (s *keepAwakeTestSurface) Alert(string)                              {}
func (s *keepAwakeTestSurface) Ask(nativeframe.LeavePrompt, func(string)) {}
func (s *keepAwakeTestSurface) After(time.Duration, func()) func()        { return func() {} }
func (s *keepAwakeTestSurface) Present(nativeframe.PresentView, func(string, []string)) {
}
func (s *keepAwakeTestSurface) DesktopServices() nativeframe.DesktopServices { return s.services }

func TestKeepAwakeGroupSharedAcrossControllers(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	makeRoute := func(path, title string) nativeui.Route {
		return nativeui.Route{
			Path: path,
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: title, Text: title,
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
			Services: map[string]nativeui.ServiceRespond{"awake": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{Announcement: outcome.Message}, nil
			}},
		}
	}
	uiApp, err := nativeui.New("/", makeRoute("/", "Primary"), makeRoute("/secondary", "Secondary"))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app := nativeframe.App{
		Name:    "KeepAwake",
		ID:      "dev.example.keepawake",
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Root:    func() string { return uiApp.Root() },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	renderer := nativeframe.Renderer{
		Name: "win32", Label: "Win32",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
			nativeui.CapabilityEditor:           nativeui.SupportAvailable,
			nativeui.CapabilityDrafts:           nativeui.SupportAvailable,
			nativeui.CapabilityAnnouncement:     nativeui.SupportAvailable,
			nativeui.CapabilityPresentation:     nativeui.SupportAvailable,
			nativeui.CapabilitySheets:           nativeui.SupportAvailable,
			nativeui.CapabilityLive:             nativeui.SupportAvailable,
			nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
		},
	}
	inline := func(work func() func()) { work()() }

	const (
		enableFlags  = esContinuous | esDisplayRequired | esSystemRequired
		releaseFlags = esContinuous
	)
	var calls []uint32
	threadState := releaseFlags
	failRelease := false
	group := NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		calls = append(calls, flags)
		if flags == releaseFlags && failRelease {
			return 0
		}
		previous := threadState
		threadState = flags
		return previous
	})

	hwndA := uintptr(100)
	surfaceA := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndA) }),
	}}
	ctrlA := nativeframe.NewController(renderer, app, surfaceA, inline)
	ctrlA.Start(t.TempDir())

	hwndB := uintptr(200)
	surfaceB := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndB) }),
	}}
	ctrlB := nativeframe.NewController(renderer, app, surfaceB, inline)
	var connectErr error
	ctrlB.Connect("/secondary", func(err error) { connectErr = err })
	if connectErr != nil {
		t.Fatalf("Connect secondary: %v", connectErr)
	}

	// Enable on A: 0 -> 1 enables thread execution state.
	ctrlA.Action(0, "awake")
	if !slices.Equal(calls, []uint32{enableFlags}) {
		t.Fatalf("after enable on A: calls = %#x, want [%#x]", calls, enableFlags)
	}
	// Enable on B: 1 -> 2 keeps thread execution state enabled with no drop.
	ctrlB.Action(0, "awake")
	if !slices.Equal(calls, []uint32{enableFlags}) {
		t.Fatalf("after enable on B: calls = %#x, want [%#x]", calls, enableFlags)
	}
	// Closing/releasing B: 2 -> 1 must NOT clear A's active keep-awake.
	hwndB = 0
	ctrlB.ReleaseKeepAwake()
	if err := ctrlB.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []uint32{enableFlags}) {
		t.Fatalf("after closing B while A stays awake: calls = %#x, want [%#x]", calls, enableFlags)
	}
	// Releasing A: 1 -> 0 clears thread execution state.
	ctrlA.Action(0, "sleep")
	if !slices.Equal(calls, []uint32{enableFlags, releaseFlags}) {
		t.Fatalf("after releasing A: calls = %#x, want [%#x %#x]", calls, enableFlags, releaseFlags)
	}

	// Reverse order: secondary enables first, primary enables second, primary
	// minimizes/hides (state stays enabled), then secondary closes (state cleared).
	hwndB2 := uintptr(201)
	surfaceB2 := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndB2) }),
	}}
	ctrlB2 := nativeframe.NewController(renderer, app, surfaceB2, inline)
	ctrlB2.Connect("/secondary", func(err error) { connectErr = err })
	if connectErr != nil {
		t.Fatalf("Connect second secondary: %v", connectErr)
	}
	ctrlB2.Action(0, "awake")
	ctrlA.Action(0, "awake")
	if !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags}) {
		t.Fatalf("after re-enabling B2 and A: calls = %#x", calls)
	}
	ctrlA.SetWindowVisible(false)
	if !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags}) {
		t.Fatalf("hiding A cleared B2's active keep-awake: calls = %#x", calls)
	}
	hwndB2 = 0
	failRelease = true
	ctrlB2.ReleaseKeepAwake()
	if !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags, releaseFlags}) || threadState != enableFlags {
		t.Fatalf("failed automatic release: calls = %#x, thread state = %#x", calls, threadState)
	}
	failRelease = false
	if err := ctrlB2.Shutdown(); err != nil {
		t.Fatal(err)
	}
	want := []uint32{enableFlags, releaseFlags, enableFlags, releaseFlags, releaseFlags}
	if !slices.Equal(calls, want) || threadState != releaseFlags {
		t.Fatalf("shutdown did not retry B2's failed release: calls = %#x, thread state = %#x", calls, threadState)
	}
	hwndA = 0
	if err := ctrlA.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("Shutdown of inactive A added an extra call: calls = %#x", calls)
	}
	for i, outcome := range outcomes {
		if outcome.Status != nativeui.EffectCompleted {
			t.Fatalf("outcome[%d] = %+v, want completed", i, outcome)
		}
	}
}
