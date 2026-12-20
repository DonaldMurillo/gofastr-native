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
				header := nativeui.SlotNode("composer_slot")
				return nativeui.Screen{
					Title:    "View Test",
					Composer: &nativeui.Composer{Action: "inc", Header: &header},
					Theme:    &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#06070B"), FullBleed: true},
					Components: []extension.Component{
						{ID: "embedded", Name: "example.viewslot/v1", Payload: `{"ok":true}`},
						{ID: "composer_slot", Name: "example.viewslot/v1", Payload: "{}"},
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
	if strings.Count(body, "data-gfw-component=\"composer_slot\"") != 1 {
		t.Fatal("expected the composer slot to render once, without a fallback host")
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

func TestWebViewPrimitiveMarkup(t *testing.T) {
	render := func(node nativeui.View) string {
		return string(renderViewNode(node, nil, map[string]bool{}))
	}
	const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="
	expect := func(name, html string, want, not []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(html, w) {
				t.Errorf("%s: missing %s in %s", name, w, html)
			}
		}
		for _, n := range not {
			if strings.Contains(html, n) {
				t.Errorf("%s: should not contain %s in %s", name, n, html)
			}
		}
	}

	photo := nativeui.ImageNode(png, "cover", "Team photo")
	photo.PlaceholderHex = "#223344"
	expect("labeled image", render(photo),
		[]string{`role="img"`, `aria-label="Team photo"`, `data-gfw-image-fit="cover"`, `data-gfw-image-state="loading"`, `<img`, `alt=""`, `data-gfw-image=""`, `--gfw-image-placeholder:#223344`},
		[]string{`loading="lazy"`, `aria-hidden`})
	expect("remote image", render(nativeui.ImageNode("https://example.com/a.png", "", "")),
		[]string{`aria-hidden="true"`, `loading="lazy"`, `referrerpolicy="no-referrer"`, `data-gfw-image-fit="contain"`}, nil)
	expect("asset image", render(nativeui.ImageNode("asset:logo.png", "", "Logo")), []string{`src="assets/logo.png"`}, nil)
	tinted := nativeui.ImageNode("asset:icon", "", "Icon")
	tinted.TintHex = "#FF0000"
	expect("tinted image", render(tinted),
		[]string{`data-gfw-image-mask="assets/icon"`, `class="gfw-image-mask"`, `--gfw-image-tint:#FF0000`}, []string{`<img`})

	field := nativeui.TextInputNode("Email", "ada@example.com", "you@example.com", "save", map[string]string{"form": "signup"})
	field.Keyboard = "email"
	field.MaxLength = 64
	field.ChangeAction = "draft"
	field.AccessibilityHint = "Used for receipts"
	expect("text input", render(field),
		[]string{`<input`, `type="email"`, `inputmode="email"`, `aria-label="Email"`, `aria-description="Used for receipts"`, `placeholder="you@example.com"`,
			`data-gfw-max-length="64"`, `value="ada@example.com"`, `data-gfw-view-input="save"`, `data-gfw-view-change="draft"`, `data-gfw-view-values="{&quot;form&quot;:&quot;signup&quot;}"`},
		[]string{`role=`})
	secret := nativeui.TextInputNode("Password", "", "", "login", nil)
	secret.Secure = true
	expect("secure input", render(secret), []string{`type="password"`, `autocomplete="current-password"`}, []string{`value=`})
	notes := nativeui.TextInputNode("Notes", "line one", "", "", nil)
	notes.Multiline = true
	expect("multiline input", render(notes), []string{`<textarea`, `rows="3"`, `>line one</textarea>`, `data-gfw-view-input=""`}, nil)

	volume := nativeui.SliderNode("Volume", 0.5, 0, 1, 0.25, "volume", nil)
	volume.TintHex = "#00AA00"
	expect("slider", render(volume),
		[]string{`type="range"`, `min="0"`, `max="1"`, `value="0.5"`, `step="0.25"`, `aria-label="Volume"`, `data-gfw-view-slider="volume"`, `accent-color:#00AA00`}, nil)
	expect("continuous slider", render(nativeui.SliderNode("Level", 3, 1, 10, 0, "level", nil)), []string{`step="any"`, `value="3"`}, nil)

	options := []nativeui.ViewPickerOption{{Value: "day", Label: "Day"}, {Value: "week", Label: "Week"}}
	segments := render(nativeui.PickerNode("Range", options, "week", "", "range", nil))
	expect("segmented picker", segments,
		[]string{`role="radiogroup"`, `aria-label="Range"`, `data-gfw-view-picker="range"`, `role="radio"`,
			`aria-checked="true" class="gfw-v-segment" data-gfw-pick-value="week"`, `tabindex="0"`}, nil)
	if strings.Count(segments, `tabindex="0"`) != 1 {
		t.Errorf("segmented picker should have one tab stop: %s", segments)
	}
	expect("menu picker", render(nativeui.PickerNode("Size", options, "", "menu", "size", nil)),
		[]string{`<select`, `data-gfw-view-select="size"`, `aria-label="Size"`, `>Choose…</option>`, `<option value="day">Day</option>`}, nil)

	expect("grid", render(nativeui.GridNode(3, 8, nativeui.TextNode("a", nil))),
		[]string{`display:grid`, `grid-template-columns:repeat(3,minmax(0,1fr))`, `row-gap:8.00px`, `column-gap:8.00px`}, nil)
	adaptive := nativeui.AdaptiveGridNode(120, 4, nativeui.TextNode("a", nil))
	adaptive.ColumnSpacing = 12
	expect("adaptive grid", render(adaptive),
		[]string{`repeat(auto-fill,minmax(min(120.00px,100%),1fr))`, `row-gap:4.00px`, `column-gap:12.00px`}, nil)

	sheet := nativeui.OverlayNode(true, "center", "close", nativeui.TextNode("Hi", nil))
	sheet.AccessibilityLabel = "Details"
	sheet.BackdropHex = "#00000080"
	sheet.Style = &nativeui.ViewStyle{Background: nativeui.Solid("#FFFFFF")}
	html := render(sheet)
	expect("open overlay", html,
		[]string{`data-gfw-overlay="center"`, `data-gfw-open=""`, `data-gfw-overlay-dismiss="close"`, `data-gfw-overlay-scrim=""`,
			`role="dialog"`, `aria-modal="true"`, `aria-label="Details"`, `data-gfw-vstyle="--gfw-overlay-backdrop:#00000080"`}, []string{`inert`})
	if root := html[:strings.Index(html, ">")+1]; strings.Contains(root, "aria-label") || strings.Contains(root, "background") {
		t.Errorf("overlay root should leave its name and style to the panel: %s", root)
	}
	expect("closed overlay", render(nativeui.OverlayNode(false, "", "", nativeui.TextNode("Hi", nil))),
		[]string{`data-gfw-overlay="sheet"`, `inert=""`, `aria-hidden="true"`}, []string{`data-gfw-open`})

	shaped := nativeui.Box(nativeui.TextNode("A", nil)).WithStyle(nativeui.ViewStyle{AspectRatio: 1.5, WidthFraction: 0.5, ClipShape: "circle"})
	expect("style", render(shaped), []string{`aspect-ratio:1.5000`, `width:50.000%`, `border-radius:50%`, `overflow:hidden`}, nil)
}

// TestWebViewFirstPaintResolvesLocalState checks that Go's markup shows
// bindings with the declared local values, before the runtime takes them over.
func TestWebViewFirstPaintResolvesLocalState(t *testing.T) {
	root := nativeui.VStack(8,
		nativeui.View{Kind: nativeui.ViewText, ID: "count", Bindings: &nativeui.ViewBindings{TextTemplate: "{{likes}} likes"}},
		nativeui.TextNode("Secret", nil).WithID("secret").WithBindings(nativeui.ViewBindings{
			Visible: &nativeui.LocalCondition{Key: "shown", Op: "truthy"},
		}),
		nativeui.OverlayNode(false, "sheet", "", nativeui.TextNode("Sheet body", nil)).WithID("sheet").
			WithBindings(nativeui.ViewBindings{OpenKey: "open"}),
		nativeui.Box(nativeui.TextNode("die", nil)).WithID("die").WithAnimation(nativeui.ViewAnimation{
			Sequence: []nativeui.ViewAnimationStep{{Kind: "spin"}},
		}),
	).WithID("root").
		WithLocalState("likes", nativeui.LocalNumber(12)).
		WithLocalState("shown", nativeui.LocalBool(false)).
		WithLocalState("open", nativeui.LocalBool(true))
	html, _ := viewMarkup(nativeui.Screen{View: &root})
	out := string(html)
	for _, want := range []string{">12 likes<", `data-gfw-vid="sheet"`, "data-gfw-open"} {
		if !strings.Contains(out, want) {
			t.Errorf("markup lacks %s:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"Secret", "{{likes}}", "gfw-anim-"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("markup has %s:\n%s", unwanted, out)
		}
	}
}
