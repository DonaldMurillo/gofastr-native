package nativeui

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeViewportDerivesClasses(t *testing.T) {
	cases := []struct {
		name string
		in   Viewport
		want Viewport
	}{
		{"zero", Viewport{}, Viewport{}},
		{"phone portrait", Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone},
			Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone, Orientation: OrientationPortrait, SizeClass: SizeClassCompact}},
		{"phone landscape", Viewport{Width: 844, Height: 390},
			Viewport{Width: 844, Height: 390, Orientation: OrientationLandscape, SizeClass: SizeClassExpanded}},
		{"square is portrait", Viewport{Width: 700, Height: 700},
			Viewport{Width: 700, Height: 700, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"medium lower bound", Viewport{Width: 600, Height: 960},
			Viewport{Width: 600, Height: 960, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"medium upper bound", Viewport{Width: 839.5, Height: 1000},
			Viewport{Width: 839.5, Height: 1000, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"expanded lower bound", Viewport{Width: 840, Height: 1000},
			Viewport{Width: 840, Height: 1000, Orientation: OrientationPortrait, SizeClass: SizeClassExpanded}},
		{"width only", Viewport{Width: 500},
			Viewport{Width: 500, SizeClass: SizeClassCompact}},
		{"explicit classes kept", Viewport{Width: 1000, Height: 500, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassFoldable},
			Viewport{Width: 1000, Height: 500, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassFoldable}},
		{"limits", Viewport{Width: 16384, Height: 16384, Scale: 6},
			Viewport{Width: 16384, Height: 16384, Scale: 6, Orientation: OrientationPortrait, SizeClass: SizeClassExpanded}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeViewport(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeViewport(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeViewportRejectsInvalidValues(t *testing.T) {
	for name, viewport := range map[string]Viewport{
		"NaN width":        {Width: math.NaN(), Height: 100},
		"Inf height":       {Width: 100, Height: math.Inf(1)},
		"negative width":   {Width: -1, Height: 100},
		"too wide":         {Width: 16385, Height: 100},
		"too tall":         {Width: 100, Height: 20000},
		"scale below one":  {Width: 100, Height: 100, Scale: 0.5},
		"scale above six":  {Width: 100, Height: 100, Scale: 6.5},
		"NaN scale":        {Width: 100, Height: 100, Scale: math.NaN()},
		"negative scale":   {Width: 100, Height: 100, Scale: -2},
		"unknown orient":   {Width: 100, Height: 100, Orientation: "sideways"},
		"unknown size":     {Width: 100, Height: 100, SizeClass: "huge"},
		"unknown device":   {Width: 100, Height: 100, DeviceClass: "watch"},
		"case sensitive":   {Width: 100, Height: 100, DeviceClass: "Phone"},
		"negative height":  {Width: 100, Height: -0.5},
		"negative infinty": {Width: math.Inf(-1)},
	} {
		if _, err := NormalizeViewport(viewport); err == nil {
			t.Errorf("%s: NormalizeViewport(%+v) accepted an invalid viewport", name, viewport)
		}
	}
}

func TestViewportHelpers(t *testing.T) {
	normalize := func(viewport Viewport) Viewport {
		t.Helper()
		normalized, err := NormalizeViewport(viewport)
		if err != nil {
			t.Fatal(err)
		}
		return normalized
	}
	phone := normalize(Viewport{Width: 390, Height: 844, DeviceClass: DeviceClassPhone})
	if phone.IsZero() || !phone.IsPortrait() || phone.IsLandscape() || !phone.IsCompact() || phone.IsMedium() || phone.IsExpanded() || phone.IsTablet() {
		t.Fatalf("phone portrait helpers are wrong: %+v", phone)
	}
	rotated := normalize(Viewport{Width: 844, Height: 390, DeviceClass: DeviceClassPhone})
	if !rotated.IsLandscape() || rotated.IsPortrait() || !rotated.IsExpanded() || !rotated.IsTablet() {
		t.Fatalf("an expanded width offers a tablet layout: %+v", rotated)
	}
	smallTablet := normalize(Viewport{Width: 744, Height: 1133})
	if !smallTablet.IsMedium() || !smallTablet.IsTablet() {
		t.Fatalf("a 744x1133 viewport has two sides of at least 600: %+v", smallTablet)
	}
	reported := normalize(Viewport{Width: 500, Height: 500, DeviceClass: DeviceClassTablet})
	if !reported.IsTablet() || !reported.IsCompact() {
		t.Fatalf("a reported tablet is a tablet: %+v", reported)
	}
	folded := normalize(Viewport{Width: 599, Height: 900, DeviceClass: DeviceClassFoldable})
	if folded.IsTablet() {
		t.Fatalf("a folded 599-wide foldable is not tablet-sized: %+v", folded)
	}
	var zero Viewport
	if !zero.IsZero() || zero.IsPortrait() || zero.IsLandscape() || zero.IsCompact() || zero.IsTablet() {
		t.Fatalf("zero viewport helpers are wrong")
	}
}

func TestViewportJSONWire(t *testing.T) {
	encoded, err := json.Marshal(Command{Version: 1, Kind: "viewport", Viewport: &Viewport{Width: 390, Height: 844, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassPhone, Scale: 3}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `"viewport":{"width":390,"height":844,"orientation":"portrait","sizeClass":"compact","deviceClass":"phone","scale":3}`
	if !strings.Contains(string(encoded), want) {
		t.Fatalf("command wire = %s, want %s", encoded, want)
	}
	if encoded, _ := json.Marshal(Hello{Minimum: 1, Maximum: 1, Renderer: "uikit"}); strings.Contains(string(encoded), "viewport") {
		t.Fatalf("a hello without a viewport omits it: %s", encoded)
	}
}

func TestRenderWithViewportSetsRequest(t *testing.T) {
	app, err := New("/", Route{Path: "/", Screen: func(_ context.Context, request Request) (Screen, error) {
		if request.Viewport.IsTablet() {
			return Screen{Title: "Two columns", Text: "wide"}, nil
		}
		return Screen{Title: "One column", Text: "narrow"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if screen, err := app.Render(ctx, "/", nil); err != nil || screen.Title != "One column" {
		t.Fatalf("Render = %q, %v", screen.Title, err)
	}
	if screen, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: 1024, Height: 768}); err != nil || screen.Title != "Two columns" {
		t.Fatalf("RenderWithViewport tablet = %q, %v", screen.Title, err)
	}
	if screen, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: 390, Height: 844}); err != nil || screen.Title != "One column" {
		t.Fatalf("RenderWithViewport phone = %q, %v", screen.Title, err)
	}
	if _, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: -1}); err == nil {
		t.Fatal("RenderWithViewport accepted an invalid viewport")
	}
}

// viewportRecorder keeps the viewport each handler saw.
type viewportRecorder struct {
	mu   sync.Mutex
	seen map[string]Viewport
}

func (recorder *viewportRecorder) record(kind string, viewport Viewport) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.seen[kind] = viewport
}

func (recorder *viewportRecorder) get(kind string) Viewport {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return recorder.seen[kind]
}

func viewportFixture(t *testing.T, events *AppEvents) (*Runtime, *viewportRecorder) {
	t.Helper()
	recorder := &viewportRecorder{seen: make(map[string]Viewport)}
	layout := func(viewport Viewport) *View {
		label := TextNode("Phone", nil).WithID("label")
		if viewport.IsTablet() {
			label = TextNode("Tablet", nil).WithID("label")
		}
		root := VStack(8, label).WithID("root")
		return &root
	}
	app, err := New("/",
		Route{Path: "/", Screen: func(_ context.Context, request Request) (Screen, error) {
			recorder.record("render", request.Viewport)
			return Screen{Title: "Home", View: layout(request.Viewport), Actions: []Action{{ID: "tap", Label: "Tap"}}, Live: &Live{Version: "epoch:1"}}, nil
		}, Actions: map[string]Handle{"tap": func(_ context.Context, request Request) (Result, error) {
			recorder.record("action", request.Viewport)
			return Result{}, nil
		}}, Watch: func(ctx context.Context, request Request, version string) (string, error) {
			recorder.record("watch", request.Viewport)
			return "epoch:2", nil
		}},
		Route{Path: "/edit", Screen: func(_ context.Context, request Request) (Screen, error) {
			recorder.record("edit", request.Viewport)
			return Screen{Title: "Edit", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline"}}}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	return runtime, recorder
}

func viewportHello(t *testing.T, runtime *Runtime, viewport *Viewport, advertise bool) Reply {
	t.Helper()
	capabilities := map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityLive: SupportAvailable,
		CapabilityView: SupportAvailable, CapabilityViewPatch: SupportAvailable,
	}
	if advertise {
		capabilities[CapabilityViewport] = SupportAvailable
	}
	return runtime.Handle(context.Background(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: capabilities, Viewport: viewport,
	}})
}

func TestRuntimeViewportFlowsToRequests(t *testing.T) {
	runtime, recorder := viewportFixture(t, nil)
	ctx := context.Background()
	phone := Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone}
	hello := viewportHello(t, runtime, &phone, true)
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	wantPhone, _ := NormalizeViewport(phone)

	opened := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Screen == nil {
		t.Fatalf("open: %+v", opened)
	}
	if got := recorder.get("render"); got != wantPhone {
		t.Fatalf("open render viewport = %+v, want %+v", got, wantPhone)
	}
	if opened.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("phone layout expected, got %+v", opened.Screen.View)
	}

	// An open that carries a viewport replaces the hello's.
	tablet := Viewport{Width: 1024, Height: 1366, Scale: 2, DeviceClass: DeviceClassTablet}
	wantTablet, _ := NormalizeViewport(tablet)
	reopened := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/", Viewport: &tablet})
	if reopened.Error != nil || reopened.Screen.View.Children[0].Text != "Tablet" {
		t.Fatalf("open with tablet viewport: %+v", reopened)
	}
	if got := recorder.get("render"); got != wantTablet {
		t.Fatalf("open render viewport = %+v, want %+v", got, wantTablet)
	}

	acted := runtime.Handle(ctx, Command{Version: 1, Kind: "action", Connection: hello.Connection, Instance: reopened.Instance, RequestID: "a1", Action: "tap"})
	if acted.Error != nil {
		t.Fatalf("action: %+v", acted.Error)
	}
	if got := recorder.get("action"); got != wantTablet {
		t.Fatalf("action viewport = %+v, want %+v", got, wantTablet)
	}

	refreshed := runtime.Handle(ctx, Command{Version: 1, Kind: "refresh-view", Connection: hello.Connection, Instance: reopened.Instance, ViewRevision: reopened.ViewRevision})
	if refreshed.Error != nil || refreshed.Changed {
		t.Fatalf("refresh-view at the same viewport: %+v", refreshed)
	}

	watched := runtime.Handle(ctx, Command{Version: 1, Kind: "watch", Connection: hello.Connection, Instance: reopened.Instance, DataVersion: "epoch:1"})
	if watched.Error != nil {
		t.Fatalf("watch: %+v", watched.Error)
	}
	if got := recorder.get("watch"); got != wantTablet {
		t.Fatalf("watch viewport = %+v, want %+v", got, wantTablet)
	}

	// A connection-level update with no instance changes later renders.
	if reply := runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Viewport: &phone}); reply.Error != nil {
		t.Fatalf("viewport: %+v", reply.Error)
	}
	editor := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"})
	if editor.Error != nil {
		t.Fatalf("open editor: %+v", editor.Error)
	}
	if got := recorder.get("edit"); got != wantPhone {
		t.Fatalf("editor viewport = %+v, want %+v", got, wantPhone)
	}
}

func TestRuntimeViewportCommandReturnsPatch(t *testing.T) {
	events := &AppEvents{}
	defer events.Close()
	viewports, cancel := events.SubscribeViewport()
	defer cancel()
	runtime, _ := viewportFixture(t, events)
	ctx := context.Background()
	phone := Viewport{Width: 390, Height: 844, DeviceClass: DeviceClassPhone}
	hello := viewportHello(t, runtime, &phone, true)
	wantPhone, _ := NormalizeViewport(phone)
	needEvent(t, viewports, wantPhone)

	opened := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.ViewRevision == 0 {
		t.Fatalf("open: %+v", opened)
	}
	rotate := func(viewport Viewport, base uint64) Reply {
		return runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Instance: opened.Instance, ViewRevision: base, Viewport: &viewport})
	}

	landscape := Viewport{Width: 844, Height: 390, DeviceClass: DeviceClassPhone}
	wantLandscape, _ := NormalizeViewport(landscape)
	patched := rotate(landscape, opened.ViewRevision)
	if patched.Error != nil || !patched.Changed || patched.ViewPatch == nil || patched.Screen != nil {
		t.Fatalf("rotation should return a view patch: %+v", patched)
	}
	if patched.ViewPatch.BaseRevision != opened.ViewRevision || patched.ViewRevision != opened.ViewRevision+1 {
		t.Fatalf("patch revisions = base %d, next %d", patched.ViewPatch.BaseRevision, patched.ViewRevision)
	}
	next, err := ApplyViewPatch(opened.Screen.View, patched.ViewPatch)
	if err != nil || next.Children[0].Text != "Tablet" {
		t.Fatalf("patched view = %+v, %v", next, err)
	}
	needEvent(t, viewports, wantLandscape)

	// The same viewport again changes nothing and publishes nothing.
	same := rotate(landscape, patched.ViewRevision)
	if same.Error != nil || same.Changed || same.ViewPatch != nil || same.ViewRevision != patched.ViewRevision {
		t.Fatalf("repeated viewport: %+v", same)
	}
	noEvent(t, viewports)

	// A stale baseline gets a full screen instead of a patch.
	full := rotate(phone, opened.ViewRevision)
	if full.Error != nil || !full.Changed || full.Screen == nil || full.ViewPatch != nil || full.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("stale baseline should get a snapshot: %+v", full)
	}
	needEvent(t, viewports, wantPhone)
}

func TestRuntimeViewportCommandLeavesEditorsAlone(t *testing.T) {
	runtime, recorder := viewportFixture(t, nil)
	ctx := context.Background()
	hello := viewportHello(t, runtime, nil, true)
	editor := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"})
	if editor.Error != nil {
		t.Fatalf("open editor: %+v", editor.Error)
	}
	if got := recorder.get("edit"); !got.IsZero() {
		t.Fatalf("no viewport reported, got %+v", got)
	}
	tablet := Viewport{Width: 1024, Height: 768}
	reply := runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Instance: editor.Instance, Viewport: &tablet})
	if reply.Error != nil || reply.Changed || reply.Screen != nil || reply.ViewPatch != nil {
		t.Fatalf("an editor keeps its screen on rotation: %+v", reply)
	}
	if got := recorder.get("edit"); !got.IsZero() {
		t.Fatalf("an editor is not rendered again, got %+v", got)
	}
}

func TestRuntimeViewportValidation(t *testing.T) {
	runtime, _ := viewportFixture(t, nil)
	ctx := context.Background()

	bad := Viewport{Width: math.Inf(1), Height: 100}
	if reply := viewportHello(t, runtime, &bad, true); reply.Error == nil || reply.Error.Code != "protocol" {
		t.Fatalf("hello with an invalid viewport: %+v", reply)
	}
	phone := Viewport{Width: 390, Height: 844}
	if reply := viewportHello(t, runtime, &phone, false); reply.Error == nil || reply.Error.Code != "protocol" {
		t.Fatalf("hello with a viewport and no viewport/v1: %+v", reply)
	}

	legacy := viewportHello(t, runtime, nil, false)
	if legacy.Error != nil {
		t.Fatalf("hello: %+v", legacy.Error)
	}
	if reply := runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: legacy.Connection, Viewport: &phone}); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("viewport without viewport/v1: %+v", reply)
	}
	if reply := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: legacy.Connection, Route: "/", Viewport: &phone}); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("open carrying a viewport without viewport/v1: %+v", reply)
	}

	legacyOpen := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: legacy.Connection, Route: "/"})
	if legacyOpen.Error != nil {
		t.Fatalf("legacy open: %+v", legacyOpen.Error)
	}
	if reply := runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: legacy.Connection,
		Instance: legacyOpen.Instance, Revision: legacyOpen.Revision, ViewRevision: legacyOpen.ViewRevision}); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("viewport command without viewport/v1 or a size: %+v", reply)
	}

	hello := viewportHello(t, runtime, &phone, true)
	for _, invalid := range []Viewport{{Width: -1}, {Width: 100, Scale: 9}, {Width: 100, Orientation: "up"}} {
		reply := runtime.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Viewport: &invalid})
		if reply.Error == nil || reply.Error.Code != "invalid_request" {
			t.Fatalf("viewport %+v: %+v", invalid, reply)
		}
	}
	// A rejected update keeps the earlier viewport.
	opened := runtime.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("open after rejected update: %+v", opened)
	}

	// JSON clients get the same checks; unknown fields stay rejected.
	if _, err := runtime.HandleJSON(ctx, `{"version":1,"kind":"viewport","connection":"`+hello.Connection+`","viewport":{"width":1,"depth":2}}`); err == nil {
		t.Fatal("unknown viewport fields are accepted")
	}
	reply, err := runtime.HandleJSON(ctx, `{"version":1,"kind":"viewport","connection":"`+hello.Connection+`","viewport":{"width":700,"height":900,"deviceClass":"foldable"}}`)
	if err != nil || reply.Error != nil {
		t.Fatalf("viewport JSON: %+v, %v", reply, err)
	}
}

func TestSubscribeViewportCloses(t *testing.T) {
	events := &AppEvents{}
	viewports, cancel := events.SubscribeViewport()
	events.publishViewport(Viewport{Width: 1, SizeClass: SizeClassCompact})
	events.publishViewport(Viewport{Width: 2, SizeClass: SizeClassCompact})
	needEvent(t, viewports, Viewport{Width: 2, SizeClass: SizeClassCompact})
	// A late subscriber receives the latest viewport.
	late, cancelLate := events.SubscribeViewport()
	needEvent(t, late, Viewport{Width: 2, SizeClass: SizeClassCompact})
	cancelLate()
	cancelLate()
	events.Close()
	select {
	case _, open := <-viewports:
		if open {
			t.Fatal("Close leaves the viewport channel open")
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not close the viewport channel")
	}
	cancel()
	var none *AppEvents
	none.publishViewport(Viewport{Width: 3})
}
