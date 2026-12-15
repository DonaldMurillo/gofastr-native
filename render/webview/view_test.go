package webview

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

var testViewSlotDef = extension.Definition{
	Manifest: extension.Manifest{
		Name:         "example.viewslot/v1",
		API:          extension.APIVersion,
		Kind:         extension.ComponentKind,
		Capabilities: []string{"example.viewslot/v1"},
		WebView:      extension.WebView{Script: "slot.js"},
	},
	Assets: fstest.MapFS{
		extension.ManifestName: {Data: []byte(`{"name":"example.viewslot/v1","api":2,"kind":"component","capabilities":["example.viewslot/v1"],"webview":{"script":"slot.js"}}`)},
		"slot.js":              {Data: []byte(`// fixture`)},
	},
	ValidateComponent: func(extension.Component) error { return nil },
}

func init() {
	webassets.Register(testViewSlotDef)
}

func TestWebViewRendersComposableViewAndComponentSlot(t *testing.T) {
	app, err := nativeui.NewWithExtensions("/v", []extension.Definition{testViewSlotDef},
		nativeui.Route{
			Path: "/v",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				root := nativeui.ZStack(
					nativeui.VStack(10,
						nativeui.Box(
							nativeui.TextNode("42", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true}),
						).WithID("card").WithStyle(nativeui.ViewStyle{
							Background:  nativeui.Solid("#0B0D14"),
							Border:      &nativeui.BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 16},
							RotationDeg: 180,
						}).WithGestures(nativeui.ViewGestures{
							OnTap: &nativeui.ViewAction{Action: "inc", Values: map[string]string{"delta": "1"}},
						}),
						nativeui.SlotNode("embedded"),
					),
				).WithID("root").WithAnimation(nativeui.ViewAnimation{Kind: "pulse"})
				return nativeui.Screen{
					Title: "View Test",
					Theme: &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#06070B"), FullBleed: true},
					Components: []extension.Component{
						{ID: "embedded", Name: "example.viewslot/v1", Payload: `{"ok":true}`},
					},
					View: &root,
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"inc": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(ActionPath, renderer.Actions())
	mux.Handle("/", renderer.UIHost())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-gfw-view=""`,
		`data-gfw-appearance="dark"`,
		`data-gfw-fullbleed="true"`,
		`rotate(180.00deg)`,
		`data-gfw-view-action="inc"`,
		`data-gfw-component="embedded"`,
		`gfw-anim-pulse`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected rendered HTML to contain %q", want)
		}
	}
	if strings.Count(body, `data-gfw-component="embedded"`) != 1 {
		t.Fatalf("expected slotted component to render exactly once, got %d", strings.Count(body, `data-gfw-component="embedded"`))
	}
}

func TestWebViewViewRuntimeDispatchJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	out, err := exec.Command(node, "--test", "view.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test view.test.cjs failed: %v\n%s", err, out)
	}
}

func TestWebViewExtendedPrimitivesOutput(t *testing.T) {
	app, err := nativeui.New("/ext", nativeui.Route{
		Path: "/ext",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			vecFill := nativeui.VectorNode("M12 2 L22 20 L2 20 Z", "#F59E0B", 0, 20)
			vecStroke := nativeui.VectorNode("M2 12 L22 12", "#38BDF8", 2.0, 20)
			corner := nativeui.ZStack(vecFill, vecStroke).WithStyle(nativeui.ViewStyle{
				OffsetX: 6, OffsetY: -8,
			})
			corner.Align = "bottom-trailing"
			banner := nativeui.TextNode("+5", &nativeui.TextStyle{
				Size: 16, Weight: "heavy", ColorHex: "#4ADE80",
				Shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.5, DY: 2},
			}).WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
			pad := nativeui.Box(nativeui.TextNode("Tap", nil)).WithGestures(nativeui.ViewGestures{
				OnTap: &nativeui.ViewAction{
					Action:      "hit",
					GuardInsets: &nativeui.EdgeInsets{Top: 22, Leading: 4, Bottom: 8, Trailing: 0},
					FlashHex:    "#FFFFFF14",
				},
			})
			scroll := nativeui.ScrollView("vertical", corner, banner, pad).WithID("main-scroll")
			return nativeui.Screen{Title: "Ext", View: &scroll}, nil
		},
		Actions: map[string]nativeui.Handle{
			"hit": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	renderer.UIHost().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ext", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`viewBox="0 0 24 24"`,
		`d="M12 2 L22 20 L2 20 Z"`,
		`stroke="#38BDF8"`,
		`align-items:end;justify-items:end`,
		`translate(6.00px,-8.00px)`,
		`rgba(0,0,0,0.500)`,
		`gfw-anim-fade-out`,
		`animation-duration:350ms;animation-delay:2600ms`,
		`data-gfw-guard-insets="22.00,4.00,8.00,0.00"`,
		`data-gfw-flash-hex="#FFFFFF14"`,
		`data-gfw-scroll-id="main-scroll"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected HTML to contain %q\nbody=%s", want, body)
		}
	}
}

func TestWebViewMotionMarkup(t *testing.T) {
	app, err := nativeui.New("/motion", nativeui.Route{
		Path: "/motion",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			root := nativeui.VStack(8,
				nativeui.TextNode("Header", nil).WithID("hdr"),
				nativeui.Box(nativeui.TextNode("Slide", nil)).WithID("drawer").WithMotion(nativeui.ViewMotion{
					Axis:          "x",
					MinX:          -120,
					MaxX:          0,
					RubberBand:    true,
					SnapPoints:    []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -120}},
					InitialSnapID: "closed",
					OnSnap:        &nativeui.ViewAction{Action: "snap", Values: map[string]string{"side": "right"}},
					Bindings: []nativeui.MotionBinding{
						{TargetID: "hdr", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 1, OutputMax: 0.3, Clamp: true},
					},
				}),
			).WithID("root")
			return nativeui.Screen{Title: "Motion", View: &root}, nil
		},
		Actions: map[string]nativeui.Handle{
			"snap": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	renderer.UIHost().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/motion", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-gfw-vkind="vstack"`,
		`data-gfw-vkind="box"`,
		`data-gfw-motion=`,
		`touch-action:pan-y;cursor:grab`,
		`drawer`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected HTML to contain %q\nbody=%s", want, body)
		}
	}
}

func TestWebViewViewAccessibilityMarkup(t *testing.T) {
	tap := &nativeui.ViewAction{Action: "tap"}
	render := func(node nativeui.View) string {
		return string(renderViewNode(node, nil, map[string]bool{}))
	}
	openTag := func(html string) string {
		end := strings.Index(html, ">")
		if end < 0 {
			t.Fatalf("no tag in %q", html)
		}
		return html[:end+1]
	}
	cases := []struct {
		name      string
		node      nativeui.View
		want, not []string
	}{
		{
			name: "tap node is one button",
			node: func() nativeui.View {
				n := nativeui.Box(nativeui.TextNode("Seat", nil)).WithGestures(nativeui.ViewGestures{OnTap: tap})
				n.Checked = true
				n.AccessibilityHint = "Opens the seat"
				return n
			}(),
			want: []string{`role="button"`, `tabindex="0"`, `aria-pressed="true"`, `aria-description="Opens the seat"`},
			not:  []string{`data-gfw-a11y-host`},
		},
		{
			name: "tap node with a nested button is a group host",
			node: func() nativeui.View {
				n := nativeui.Box(nativeui.TextNode("Seven", nil), nativeui.ButtonNode("Reset", "reset", nil)).
					WithGestures(nativeui.ViewGestures{OnTap: tap})
				n.Checked = true
				n.AccessibilityHint = "Counts"
				return n
			}(),
			want: []string{`role="group"`, `data-gfw-a11y-host=""`, `data-gfw-vchecked=""`, `data-gfw-vhint="Counts"`},
			not:  []string{`role="button"`, `tabindex=`, `aria-pressed`, `aria-description`},
		},
		{
			name: "tap and hold node is a group host",
			node: nativeui.TextNode("7", nil).WithGestures(nativeui.ViewGestures{OnTap: tap, OnHold: &nativeui.HoldAction{Action: "hold"}}),
			want: []string{`role="group"`, `data-gfw-a11y-host=""`},
		},
		{
			name: "disabled tap node",
			node: func() nativeui.View {
				n := nativeui.Box(nativeui.TextNode("Off", nil)).WithGestures(nativeui.ViewGestures{OnTap: tap})
				n.Disabled = true
				return n
			}(),
			want: []string{`role="button"`, `aria-disabled="true"`, `data-gfw-vdisabled=""`},
		},
		{
			name: "drag source names its excluded target",
			node: nativeui.TextNode("Chip", nil).WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{
				Payload: "chip", ExcludeTargetID: "bin", PreviewTintHex: "#112233",
			}}),
			want: []string{`role="group"`, `data-gfw-a11y-host=""`, `data-gfw-exclude-target="bin"`, `data-gfw-preview-tint="#112233"`},
		},
		{
			name: "disabled drop target",
			node: func() nativeui.View {
				n := nativeui.Box().WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "seat", Banner: "Bin", HighlightTintHex: "#445566"}})
				n.Disabled = true
				return n
			}(),
			want: []string{`data-gfw-drop-banner="Bin"`, `data-gfw-drop-tint="#445566"`, `data-gfw-vdisabled=""`},
			not:  []string{`aria-disabled`, `role=`},
		},
		{
			name: "pan motion with snap points is a group host",
			node: nativeui.Box(nativeui.TextNode("Row", nil)).WithMotion(nativeui.ViewMotion{
				Axis: "x", MinX: -120, SnapPoints: []nativeui.MotionSnap{{ID: "open", X: -120}},
			}),
			want: []string{`role="group"`, `data-gfw-a11y-host=""`},
		},
		{
			name: "press motion is not a host",
			node: nativeui.Box(nativeui.TextNode("Row", nil)).WithMotion(nativeui.ViewMotion{Axis: "press"}),
			not:  []string{`role=`, `data-gfw-a11y-host`},
		},
		{
			name: "unlabeled vector is hidden",
			node: nativeui.VectorNode("M0 0 L1 1", "#FFFFFF", 0, 24),
			want: []string{`aria-hidden="true"`},
			not:  []string{`role=`},
		},
		{
			name: "labeled vector is an image",
			node: func() nativeui.View {
				n := nativeui.VectorNode("M0 0 L1 1", "#FFFFFF", 0, 24)
				n.AccessibilityLabel = "Logo"
				return n
			}(),
			want: []string{`role="img"`, `aria-label="Logo"`},
			not:  []string{`aria-hidden`},
		},
		{
			name: "divider is hidden",
			node: nativeui.DividerNode("#FFFFFF", 1),
			want: []string{`aria-hidden="true"`},
		},
	}
	for _, c := range cases {
		tag := openTag(render(c.node))
		for _, want := range c.want {
			if !strings.Contains(tag, want) {
				t.Errorf("%s: %s is missing %s", c.name, tag, want)
			}
		}
		for _, not := range c.not {
			if strings.Contains(tag, not) {
				t.Errorf("%s: %s should not contain %s", c.name, tag, not)
			}
		}
	}

	sw := nativeui.SwitchNode("Mute", true, "toggle", nil)
	sw.AccessibilityLabel = "Mute sound"
	sw.AccessibilityHint = "Silences alerts"
	html := render(sw)
	if wrapper := openTag(html); strings.Contains(wrapper, "aria-label") {
		t.Errorf("switch wrapper should not carry the name: %s", wrapper)
	}
	for _, want := range []string{`<span aria-hidden="true">Mute</span>`, `role="switch"`, `aria-label="Mute sound"`, `aria-description="Silences alerts"`, `checked=""`} {
		if !strings.Contains(html, want) {
			t.Errorf("switch markup is missing %s: %s", want, html)
		}
	}
	if bare := render(nativeui.SwitchNode("Vibrate", false, "toggle", nil)); !strings.Contains(bare, `aria-label="Vibrate"`) {
		t.Errorf("unlabeled switch should take its visible text as its name: %s", bare)
	}
}
