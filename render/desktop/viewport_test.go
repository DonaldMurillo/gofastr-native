//go:build windows || darwin || linux

package desktop

import (
	"context"
	"image"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// viewportScreensApp lays its view out in one column below 840 points and
// in two above, and records each viewport it renders with.
func viewportScreensApp(t *testing.T) (nativeframe.App, func() []nativeui.Viewport) {
	t.Helper()
	var mu sync.Mutex
	var seen []nativeui.Viewport
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			seen = append(seen, request.Viewport)
			mu.Unlock()
			layout := "One column"
			if request.Viewport.IsExpanded() {
				layout = "Two columns"
			}
			root := nativeui.VStack(8, nativeui.TextNode(layout, nil).WithID("layout"))
			return nativeui.Screen{Title: "Viewport", View: &root}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var runtime *nativeui.Runtime
	appDef := nativeframe.App{
		Name: "Viewport",
		ID:   "dev.example.viewport",
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop:    func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) },
	}
	return appDef, func() []nativeui.Viewport {
		mu.Lock()
		defer mu.Unlock()
		return append([]nativeui.Viewport(nil), seen...)
	}
}

func TestScreensReportViewportAndRelayOnResize(t *testing.T) {
	if screensRenderer.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable {
		t.Fatal("the GPU window does not advertise viewport/v1")
	}
	app, seen := viewportScreensApp(t)
	h := &screensHarness{t: t}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
	// The window lays out before its first view, so open has its size.
	h.w.viewportChanged(700, 760, 2)
	h.refresh()
	first := seen()
	if len(first) == 0 || first[0].Width != 700 || first[0].Height != 760 || first[0].Scale != 2 ||
		first[0].DeviceClass != nativeui.DeviceClassDesktop || first[0].SizeClass != nativeui.SizeClassMedium {
		t.Fatalf("first render viewport = %+v", first)
	}
	item := findViewItem(t, &h.s)
	host := item.state.view
	if host == nil || host.items["#layout"].view.Text != "One column" {
		t.Fatal("the narrow layout was not drawn")
	}
	before, _ := h.w.controller.State(0)

	// Widening the window reports once the size settles and patches the
	// view in place.
	h.view.viewport(1000, 760, 2)
	h.view.viewport(1200, 800, 2)
	if len(h.timers) == 0 {
		t.Fatal("a resize scheduled no report")
	}
	timers := h.timers
	h.timers = nil
	for _, run := range timers {
		run()
	}
	h.refresh()
	all := seen()
	if last := all[len(all)-1]; last.Width != 1200 || last.Height != 800 || last.Orientation != nativeui.OrientationLandscape {
		t.Fatalf("resize viewport = %+v", last)
	}
	item = findViewItem(t, &h.s)
	if item.state.view != host || host.items["#layout"].view.Text != "Two columns" {
		t.Fatalf("the wide layout was not patched into the same view: same host %v", item.state.view == host)
	}
	after1, _ := h.w.controller.State(0)
	if after1.Instance != before.Instance {
		t.Fatal("the resize opened the screen again instead of patching it")
	}
	if renders := len(all) - len(first); renders != 1 {
		t.Fatalf("a settled resize rendered %d times", renders)
	}
}

func TestGPUWindowReportsViewportOnlyOnChange(t *testing.T) {
	var reports []image.Point
	var scales []float64
	t.Setenv("NO_AT_BRIDGE", "1")
	w, err := newGPUWindow(t.Context(), func() View {
		return View{viewport: func(width, height int, scale float64) {
			reports = append(reports, image.Pt(width, height))
			scales = append(scales, scale)
		}}
	})
	if err != nil {
		t.Fatal(err)
	}
	w.windowVisible = func() bool { return false }
	update := func() {
		t.Helper()
		if err := w.Update(); err != nil {
			t.Fatal(err)
		}
	}
	w.deviceScale = 1.5
	w.layoutSize = image.Pt(800, 600)
	update()
	update()
	w.layoutSize = image.Pt(800, 640)
	update()
	w.deviceScale = 2
	update()
	w.layoutSize = image.Point{}
	update()
	if len(reports) != 3 || reports[1] != image.Pt(800, 640) || scales[2] != 2 {
		t.Fatalf("reports = %v, scales = %v", reports, scales)
	}
}
