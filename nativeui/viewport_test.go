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
	for _, tc := range []struct {
		name     string
		in, want Viewport
	}{
		{"zero", Viewport{}, Viewport{}},
		{"phone portrait", Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone}, Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone, Orientation: OrientationPortrait, SizeClass: SizeClassCompact}},
		{"phone landscape", Viewport{Width: 844, Height: 390}, Viewport{Width: 844, Height: 390, Orientation: OrientationLandscape, SizeClass: SizeClassExpanded}},
		{"square is portrait", Viewport{Width: 700, Height: 700}, Viewport{Width: 700, Height: 700, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"medium lower bound", Viewport{Width: 600, Height: 960}, Viewport{Width: 600, Height: 960, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"medium upper bound", Viewport{Width: 839.5, Height: 1000}, Viewport{Width: 839.5, Height: 1000, Orientation: OrientationPortrait, SizeClass: SizeClassMedium}},
		{"expanded lower bound", Viewport{Width: 840, Height: 1000}, Viewport{Width: 840, Height: 1000, Orientation: OrientationPortrait, SizeClass: SizeClassExpanded}},
		{"width only", Viewport{Width: 500}, Viewport{Width: 500, SizeClass: SizeClassCompact}},
		{"explicit classes kept", Viewport{Width: 1000, Height: 500, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassFoldable}, Viewport{Width: 1000, Height: 500, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassFoldable}},
		{"limits", Viewport{Width: 16384, Height: 16384, Scale: 6}, Viewport{Width: 16384, Height: 16384, Scale: 6, Orientation: OrientationPortrait, SizeClass: SizeClassExpanded}},
		{"titlebar insets", Viewport{Width: 1200, Height: 800, Scale: 2, DeviceClass: DeviceClassDesktop, Titlebar: TitlebarInsets{Height: 28, Leading: 78}}, Viewport{Width: 1200, Height: 800, Scale: 2, DeviceClass: DeviceClassDesktop, Orientation: OrientationLandscape, SizeClass: SizeClassExpanded, Titlebar: TitlebarInsets{Height: 28, Leading: 78}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := NormalizeViewport(tc.in); err != nil || got != tc.want {
				t.Fatalf("NormalizeViewport(%+v) = %+v (%v), want %+v", tc.in, got, err, tc.want)
			}
		})
	}
}

func TestNormalizeViewportRejectsInvalidValues(t *testing.T) {
	for range 20 {
		if _, err := NormalizeViewport(Viewport{Width: -1, Height: -1}); err == nil || !strings.Contains(err.Error(), "width") {
			t.Fatalf("first invalid dimension: %v", err)
		}
	}
	for name, vp := range map[string]Viewport{
		"NaN width": {Width: math.NaN(), Height: 100}, "Inf height": {Width: 100, Height: math.Inf(1)},
		"negative width": {Width: -1, Height: 100}, "too wide": {Width: 16385, Height: 100}, "too tall": {Width: 100, Height: 20000},
		"scale below one": {Width: 100, Height: 100, Scale: 0.5}, "scale above six": {Width: 100, Height: 100, Scale: 6.5},
		"NaN scale": {Width: 100, Height: 100, Scale: math.NaN()}, "negative scale": {Width: 100, Height: 100, Scale: -2},
		"unknown orient": {Width: 100, Height: 100, Orientation: "sideways"}, "unknown size": {Width: 100, Height: 100, SizeClass: "huge"},
		"unknown device": {Width: 100, Height: 100, DeviceClass: "watch"}, "case sensitive": {Width: 100, Height: 100, DeviceClass: "Phone"},
		"negative height": {Width: 100, Height: -0.5}, "negative infinty": {Width: math.Inf(-1)},
		"negative titlebar height": {Width: 100, Height: 100, Titlebar: TitlebarInsets{Height: -1}},
		"huge titlebar height":     {Width: 100, Height: 100, Titlebar: TitlebarInsets{Height: 300}},
		"NaN titlebar leading":     {Width: 100, Height: 100, Titlebar: TitlebarInsets{Leading: math.NaN()}},
		"huge titlebar trailing":   {Width: 100, Height: 100, Titlebar: TitlebarInsets{Trailing: 600}},
	} {
		if _, err := NormalizeViewport(vp); err == nil {
			t.Errorf("%s: NormalizeViewport(%+v) accepted an invalid viewport", name, vp)
		}
	}
}

func TestViewportHelpers(t *testing.T) {
	norm := func(vp Viewport) Viewport {
		t.Helper()
		n, err := NormalizeViewport(vp)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	phone := norm(Viewport{Width: 390, Height: 844, DeviceClass: DeviceClassPhone})
	if phone.IsZero() || !phone.IsPortrait() || phone.IsLandscape() || !phone.IsCompact() || phone.IsMedium() || phone.IsExpanded() || phone.IsTablet() {
		t.Fatalf("phone portrait helpers are wrong: %+v", phone)
	}
	if rotated := norm(Viewport{Width: 844, Height: 390, DeviceClass: DeviceClassPhone}); !rotated.IsLandscape() || rotated.IsPortrait() || !rotated.IsExpanded() || !rotated.IsTablet() {
		t.Fatalf("an expanded width offers a tablet layout: %+v", rotated)
	}
	if smallTablet := norm(Viewport{Width: 744, Height: 1133}); !smallTablet.IsMedium() || !smallTablet.IsTablet() {
		t.Fatalf("a 744x1133 viewport has two sides of at least 600: %+v", smallTablet)
	}
	if reported := norm(Viewport{Width: 500, Height: 500, DeviceClass: DeviceClassTablet}); !reported.IsTablet() || !reported.IsCompact() {
		t.Fatalf("a reported tablet is a tablet: %+v", reported)
	}
	if folded := norm(Viewport{Width: 599, Height: 900, DeviceClass: DeviceClassFoldable}); folded.IsTablet() {
		t.Fatalf("a folded 599-wide foldable is not tablet-sized: %+v", folded)
	}
	var zero Viewport
	if !zero.IsZero() || zero.IsPortrait() || zero.IsLandscape() || zero.IsCompact() || zero.IsTablet() {
		t.Fatalf("zero viewport helpers are wrong")
	}
}

func TestViewportJSONWire(t *testing.T) {
	encoded, err := json.Marshal(Command{Version: 1, Kind: "viewport", Viewport: &Viewport{Width: 390, Height: 844, Orientation: OrientationPortrait, SizeClass: SizeClassCompact, DeviceClass: DeviceClassPhone, Scale: 3}})
	if err != nil || !strings.Contains(string(encoded), `"viewport":{"width":390,"height":844,"orientation":"portrait","sizeClass":"compact","deviceClass":"phone","scale":3}`) {
		t.Fatalf("command wire = %s (%v)", encoded, err)
	}
	if encoded, _ := json.Marshal(Hello{Minimum: 1, Maximum: 1, Renderer: "uikit"}); strings.Contains(string(encoded), "viewport") {
		t.Fatalf("a hello without a viewport omits it: %s", encoded)
	}
	withTitlebar, err := json.Marshal(Viewport{Width: 1200, Height: 800, DeviceClass: DeviceClassDesktop, Titlebar: TitlebarInsets{Height: 28, Leading: 78}})
	if err != nil || !strings.Contains(string(withTitlebar), `"titlebar":{"height":28,"leading":78}`) {
		t.Fatalf("titlebar wire = %s (%v)", withTitlebar, err)
	}
	var decoded Viewport
	if err := json.Unmarshal(withTitlebar, &decoded); err != nil || decoded.Titlebar != (TitlebarInsets{Height: 28, Leading: 78}) {
		t.Fatalf("decoded titlebar = %+v (%v)", decoded, err)
	}
}

func TestRenderWithViewportSetsRequest(t *testing.T) {
	app, err := New("/", Route{Path: "/", Screen: func(_ context.Context, r Request) (Screen, error) {
		if r.Viewport.IsTablet() {
			return Screen{Title: "Two columns", Text: "wide"}, nil
		}
		return Screen{Title: "One column", Text: "narrow"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if s, err := app.Render(ctx, "/", nil); err != nil || s.Title != "One column" {
		t.Fatalf("Render = %q, %v", s.Title, err)
	}
	if s, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: 1024, Height: 768}); err != nil || s.Title != "Two columns" {
		t.Fatalf("RenderWithViewport tablet = %q, %v", s.Title, err)
	}
	if s, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: 390, Height: 844}); err != nil || s.Title != "One column" {
		t.Fatalf("RenderWithViewport phone = %q, %v", s.Title, err)
	}
	if _, err := app.RenderWithViewport(ctx, "/", nil, Viewport{Width: -1}); err == nil {
		t.Fatal("RenderWithViewport accepted an invalid viewport")
	}
}

type viewportRecorder struct {
	mu   sync.Mutex
	seen map[string]Viewport
}

func (r *viewportRecorder) record(kind string, vp Viewport) {
	r.mu.Lock()
	r.seen[kind] = vp
	r.mu.Unlock()
}
func (r *viewportRecorder) get(kind string) Viewport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[kind]
}

func viewportFixture(t *testing.T, events *AppEvents) (*Runtime, *viewportRecorder) {
	t.Helper()
	rec := &viewportRecorder{seen: make(map[string]Viewport)}
	layout := func(vp Viewport) *View {
		text := "Phone"
		if vp.IsTablet() {
			text = "Tablet"
		}
		root := VStack(8, TextNode(text, nil).WithID("label")).WithID("root")
		return &root
	}
	app, err := New("/",
		Route{
			Path: "/",
			Screen: func(_ context.Context, req Request) (Screen, error) {
				rec.record("render", req.Viewport)
				return Screen{Title: "Home", View: layout(req.Viewport), Actions: []Action{{ID: "tap", Label: "Tap"}}, Live: &Live{Version: "epoch:1"}}, nil
			},
			Actions: map[string]Handle{"tap": func(_ context.Context, req Request) (Result, error) {
				rec.record("action", req.Viewport)
				return Result{}, nil
			}},
			Watch: func(_ context.Context, req Request, _ string) (string, error) {
				rec.record("watch", req.Viewport)
				return "epoch:2", nil
			},
		},
		Route{Path: "/edit", Screen: func(_ context.Context, req Request) (Screen, error) {
			rec.record("edit", req.Viewport)
			return Screen{Title: "Edit", Form: &Form{Fields: []Field{{Key: "body", Label: "Body", Kind: "multiline"}}}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	return rt, rec
}

func viewportHello(t *testing.T, rt *Runtime, vp *Viewport, advertise bool) Reply {
	t.Helper()
	caps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityLive: SupportAvailable, CapabilityView: SupportAvailable, CapabilityViewPatch: SupportAvailable}
	if advertise {
		caps[CapabilityViewport] = SupportAvailable
	}
	return rt.Handle(context.Background(), Command{Version: ProtocolVersion, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: caps, Viewport: vp}})
}

func TestRuntimeViewportFlowsToRequests(t *testing.T) {
	rt, rec := viewportFixture(t, nil)
	ctx := context.Background()
	phone := Viewport{Width: 390, Height: 844, Scale: 3, DeviceClass: DeviceClassPhone}
	hello := viewportHello(t, rt, &phone, true)
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	wantPhone, _ := NormalizeViewport(phone)
	opened := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Screen == nil || rec.get("render") != wantPhone || opened.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("open phone: %+v (seen=%+v)", opened, rec.get("render"))
	}

	tablet := Viewport{Width: 1024, Height: 1366, Scale: 2, DeviceClass: DeviceClassTablet}
	wantTablet, _ := NormalizeViewport(tablet)
	reopened := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/", Viewport: &tablet})
	if reopened.Error != nil || reopened.Screen.View.Children[0].Text != "Tablet" || rec.get("render") != wantTablet {
		t.Fatalf("open tablet: %+v (seen=%+v)", reopened, rec.get("render"))
	}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "action", Connection: hello.Connection, Instance: reopened.Instance, RequestID: "a1", Action: "tap"}); r.Error != nil || rec.get("action") != wantTablet {
		t.Fatalf("action: %+v (seen=%+v)", r, rec.get("action"))
	}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "refresh-view", Connection: hello.Connection, Instance: reopened.Instance, ViewRevision: reopened.ViewRevision}); r.Error != nil || r.Changed {
		t.Fatalf("refresh-view at same viewport: %+v", r)
	}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "watch", Connection: hello.Connection, Instance: reopened.Instance, DataVersion: "epoch:1"}); r.Error != nil || rec.get("watch") != wantTablet {
		t.Fatalf("watch: %+v (seen=%+v)", r, rec.get("watch"))
	}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Viewport: &phone}); r.Error != nil {
		t.Fatalf("viewport: %+v", r.Error)
	}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"}); r.Error != nil || rec.get("edit") != wantPhone {
		t.Fatalf("open editor: %+v (seen=%+v)", r, rec.get("edit"))
	}
}

func TestRuntimeViewportCommandReturnsPatch(t *testing.T) {
	events := &AppEvents{}
	defer events.Close()
	viewports, cancel := events.SubscribeViewport()
	defer cancel()
	rt, _ := viewportFixture(t, events)
	ctx := context.Background()
	phone := Viewport{Width: 390, Height: 844, DeviceClass: DeviceClassPhone}
	hello := viewportHello(t, rt, &phone, true)
	wantPhone, _ := NormalizeViewport(phone)
	needEvent(t, viewports, wantPhone)

	opened := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.ViewRevision == 0 {
		t.Fatalf("open: %+v", opened)
	}
	rotate := func(vp Viewport, base uint64) Reply {
		return rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Instance: opened.Instance, ViewRevision: base, Viewport: &vp})
	}
	landscape := Viewport{Width: 844, Height: 390, DeviceClass: DeviceClassPhone}
	wantLandscape, _ := NormalizeViewport(landscape)
	patched := rotate(landscape, opened.ViewRevision)
	if patched.Error != nil || !patched.Changed || patched.ViewPatch == nil || patched.Screen != nil || patched.ViewPatch.BaseRevision != opened.ViewRevision || patched.ViewRevision != opened.ViewRevision+1 {
		t.Fatalf("rotation should return a view patch: %+v", patched)
	}
	if next, err := ApplyViewPatch(opened.Screen.View, patched.ViewPatch); err != nil || next.Children[0].Text != "Tablet" {
		t.Fatalf("patched view = %+v, %v", next, err)
	}
	needEvent(t, viewports, wantLandscape)
	if same := rotate(landscape, patched.ViewRevision); same.Error != nil || same.Changed || same.ViewPatch != nil || same.ViewRevision != patched.ViewRevision {
		t.Fatalf("repeated viewport: %+v", same)
	}
	noEvent(t, viewports)
	if full := rotate(phone, opened.ViewRevision); full.Error != nil || !full.Changed || full.Screen == nil || full.ViewPatch != nil || full.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("stale baseline should get a snapshot: %+v", full)
	}
	needEvent(t, viewports, wantPhone)
}

func TestRuntimeViewportCommandLeavesEditorsAlone(t *testing.T) {
	rt, rec := viewportFixture(t, nil)
	ctx := context.Background()
	hello := viewportHello(t, rt, nil, true)
	editor := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/edit"})
	if editor.Error != nil || !rec.get("edit").IsZero() {
		t.Fatalf("open editor: %+v (seen=%+v)", editor, rec.get("edit"))
	}
	tablet := Viewport{Width: 1024, Height: 768}
	if r := rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Instance: editor.Instance, Viewport: &tablet}); r.Error != nil || r.Changed || r.Screen != nil || r.ViewPatch != nil || !rec.get("edit").IsZero() {
		t.Fatalf("an editor keeps its screen on rotation: %+v", r)
	}
}

func TestRuntimeViewportValidation(t *testing.T) {
	rt, _ := viewportFixture(t, nil)
	ctx := context.Background()
	bad := Viewport{Width: math.Inf(1), Height: 100}
	assertAudioErrCode(t, viewportHello(t, rt, &bad, true), "protocol", "hello invalid viewport")
	phone := Viewport{Width: 390, Height: 844}
	assertAudioErrCode(t, viewportHello(t, rt, &phone, false), "protocol", "hello viewport without cap")

	legacy := viewportHello(t, rt, nil, false)
	if legacy.Error != nil {
		t.Fatalf("hello: %+v", legacy.Error)
	}
	assertAudioErrCode(t, rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: legacy.Connection, Viewport: &phone}), "unsupported", "viewport without cap")
	assertAudioErrCode(t, rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: legacy.Connection, Route: "/", Viewport: &phone}), "unsupported", "open viewport without cap")
	legacyOpen := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: legacy.Connection, Route: "/"})
	if legacyOpen.Error != nil {
		t.Fatalf("legacy open: %+v", legacyOpen.Error)
	}
	assertAudioErrCode(t, rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: legacy.Connection, Instance: legacyOpen.Instance, Revision: legacyOpen.Revision, ViewRevision: legacyOpen.ViewRevision}), "unsupported", "viewport without cap or size")

	hello := viewportHello(t, rt, &phone, true)
	for _, invalid := range []Viewport{{Width: -1}, {Width: 100, Scale: 9}, {Width: 100, Orientation: "up"}} {
		assertAudioErrCode(t, rt.Handle(ctx, Command{Version: 1, Kind: "viewport", Connection: hello.Connection, Viewport: &invalid}), "invalid_request", "invalid viewport")
	}
	if opened := rt.Handle(ctx, Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"}); opened.Error != nil || opened.Screen.View.Children[0].Text != "Phone" {
		t.Fatalf("open after rejected update: %+v", opened)
	}
	if _, err := rt.HandleJSON(ctx, `{"version":1,"kind":"viewport","connection":"`+hello.Connection+`","viewport":{"width":1,"depth":2}}`); err == nil {
		t.Fatal("unknown viewport fields are accepted")
	}
	if reply, err := rt.HandleJSON(ctx, `{"version":1,"kind":"viewport","connection":"`+hello.Connection+`","viewport":{"width":700,"height":900,"deviceClass":"foldable"}}`); err != nil || reply.Error != nil {
		t.Fatalf("viewport JSON: %+v, %v", reply, err)
	}
}

func TestSubscribeViewportCloses(t *testing.T) {
	events := &AppEvents{}
	viewports, cancel := events.SubscribeViewport()
	events.publishViewport(Viewport{Width: 1, SizeClass: SizeClassCompact})
	events.publishViewport(Viewport{Width: 2, SizeClass: SizeClassCompact})
	needEvent(t, viewports, Viewport{Width: 2, SizeClass: SizeClassCompact})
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
