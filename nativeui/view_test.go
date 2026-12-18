package nativeui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func testViewComponentDef() extension.Definition {
	return extension.Definition{
		Manifest: extension.Manifest{
			Name:         "example.widget/v1",
			API:          extension.APIVersion,
			Kind:         extension.ComponentKind,
			Capabilities: []string{"example.widget/v1"},
			IOS:          extension.IOS{Factory: "ExampleWidget", Sources: []string{"ExampleWidget.swift"}},
		},
		Assets: fstest.MapFS{
			extension.ManifestName: {Data: []byte(`{"name":"example.widget/v1","api":2,"kind":"component","capabilities":["example.widget/v1"],"ios":{"factory":"ExampleWidget","sources":["ExampleWidget.swift"]}}`)},
			"ExampleWidget.swift":  {Data: []byte(`// fixture`)},
		},
		ValidateComponent: func(c extension.Component) error { return nil },
	}
}

func TestViewAdmissionRejectsInvalidControlsAndBounds(t *testing.T) {
	deep := Box()
	for range maxViewDepth {
		deep = Box(deep)
	}
	children := make([]View, maxViewNodes)
	for i := range children {
		children[i] = Spacer(1)
	}
	stops := make([]ColorStop, maxGradientStops+1)
	for i := range stops {
		stops[i] = ColorStop{ColorHex: "#112233", Location: float64(i) / maxGradientStops}
	}
	values := make(map[string]string)
	for i := 0; i <= maxActionValueKeys; i++ {
		values["arg"+strconv.Itoa(i)] = "valid"
	}
	tests := []struct {
		name string
		view View
		want string
	}{
		{"node count", Box(children...), "nodes"},
		{"tree depth", deep, "maximum depth"},
		{"text size", TextNode(strings.Repeat("x", 8193), nil), "exceeds 8192 bytes"},
		{"gradient stops", Box().WithStyle(ViewStyle{Background: LinearGradientFill(0, stops...)}), "color stops"},
		{"undeclared button", ButtonNode("Go", "other", nil), "undeclared view button"},
		{"undeclared switch", SwitchNode("Go", false, "other", nil), "undeclared view switch"},
		{"undeclared hold", Box().WithGestures(ViewGestures{OnHold: &HoldAction{Action: "other"}}), "undeclared onHold"},
		{"undeclared drop", Box().WithGestures(ViewGestures{DropTarget: &DropZone{Action: "other"}}), "undeclared dropTarget"},
		{"drag payload", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: strings.Repeat("x", 257)}}), "bounded non-empty payload"},
		{"action values", ButtonNode("Go", "act", values), "too many view action values"},
		{"two routes", View{Kind: ViewButton, Label: "Go", Action: "act", Destination: "/test"}, "both action and destination"},
		{"unknown destination", View{Kind: ViewButton, Label: "Go", Destination: "/missing"}, "invalid view destination"},
		{"missing icon name", View{Kind: ViewButton, Icon: IconInfo, Action: "act"}, "requires an accessibilityLabel"},
		{"invalid accessibility label", View{Kind: ViewButton, Label: "Go", AccessibilityLabel: "Go\nthere"}, "invalid accessibilityLabel"},
		{"animation duration", Box().WithAnimation(ViewAnimation{Kind: "pulse", DurationMs: 30001}), "durationMs"},
		{"animation repeat", Box().WithAnimation(ViewAnimation{Kind: "pulse", RepeatCount: 1001}), "repeatCount"},
		{"animation damping", Box().WithAnimation(ViewAnimation{Kind: "spring", Damping: 2}), "animation damping"},
		{"empty drag payload", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: " "}}), "bounded non-empty payload"},
		{"hold timing", Box().WithGestures(ViewGestures{OnHold: &HoldAction{Action: "act", DelayMs: 5001}}), "onHold timing"},
		{"invalid accessibility hint", View{Kind: ViewButton, Label: "Go", AccessibilityHint: "Go\nthere"}, "invalid accessibilityHint"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/test", Route{
				Path: "/test",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Controls", View: &tc.view}, nil
				},
				Actions: map[string]Handle{"act": func(context.Context, Request) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = app.Render(context.Background(), "/test", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Render error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDisabledViewButtonCannotDispatch(t *testing.T) {
	view := View{Kind: ViewButton, Icon: IconInfo, AccessibilityLabel: "Details", Action: "details", Disabled: true}
	app, err := New("/test", Route{
		Path: "/test",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Controls", View: &view}, nil
		},
		Actions: map[string]Handle{"details": func(context.Context, Request) (Result, error) {
			t.Fatal("disabled button action was dispatched")
			return Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(t.Context(), "/test", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(t.Context(), "/test", "details", nil); err == nil {
		t.Fatal("dispatch accepted a disabled button action")
	}
}

func TestViewScreenRenderDispatchAndSlots(t *testing.T) {
	var gotActionValues map[string]string
	var gotDropValues map[string]string

	app, err := NewWithExtensions("/board", []extension.Definition{testViewComponentDef()},
		Route{
			Path: "/board",
			Screen: func(context.Context, Request) (Screen, error) {
				root := ZStack(
					VStack(8,
						HStack(8,
							Box(
								TextNode("40", &TextStyle{Size: 56, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true, Align: "center"}),
							).WithID("seat-1").WithStyle(ViewStyle{
								Background: LinearGradientFill(180,
									ColorStop{ColorHex: "#1E3A8A", Location: 0},
									ColorStop{ColorHex: "#0B0D14", Location: 1},
								),
								Border:      &BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 20},
								Shadow:      &ShadowStyle{ColorHex: "#2F81F7", Radius: 12, Opacity: 0.6},
								Padding:     UniformPadding(12),
								Flex:        1,
								RotationDeg: 180,
								MultiTouch:  true,
							}).WithGestures(ViewGestures{
								OnTap:  &ViewAction{Action: "tap", Values: map[string]string{"seat": "p1"}, Haptic: "light", GuardInset: 20},
								OnHold: &HoldAction{Action: "tap", Values: map[string]string{"seat": "p1", "delta": "5"}, DelayMs: 380, RepeatMs: 300, DragCancelPt: 20, Haptic: "medium"},
								DropTarget: &DropZone{
									Action:           "drop",
									Values:           map[string]string{"seat": "p1"},
									HighlightTintHex: "#7AE038",
									Banner:           "+N COUNTER",
								},
							}),
							SlotNode("main-widget"),
						),
						HStack(8,
							BadgeNode("TOKEN", &ViewStyle{Background: Solid("#090B11"), Border: &BorderStyle{ColorHex: "#7AE038", Width: 1.2, Radius: 12}}, &TextStyle{Size: 11, Weight: "heavy", ColorHex: "#F8FAFC"}).
								WithID("drag-token").
								WithGestures(ViewGestures{
									Draggable: &DragSource{
										Payload:          "token-a",
										MultiTouchRemove: true,
										SwirlMultiply:    true,
										SwirlMax:         20,
										PreviewLabel:     "TOK",
										PreviewTintHex:   "#7AE038",
									},
								}),
							ButtonNode("Details", "", nil),
							SwitchNode("Keep Awake", true, "toggle", map[string]string{"key": "awake"}),
							DividerNode("#FFFFFF24", 1),
							Spacer(1),
						),
					),
				).WithID("root").WithAnimation(ViewAnimation{Kind: "spring", DurationMs: 220, Damping: 0.72})

				return Screen{
					Title: "Board",
					Theme: &ScreenTheme{
						Appearance: "dark",
						Background: Solid("#06070B"),
						AccentHex:  "#F59E0B",
						FullBleed:  true,
						SheetStyle: "frosted-dark",
					},
					Components: []extension.Component{
						{ID: "main-widget", Name: "example.widget/v1", Payload: `{"ok":true}`},
					},
					View: &root,
				}, nil
			},
			Actions: map[string]Handle{
				"tap": func(_ context.Context, req Request) (Result, error) {
					gotActionValues = req.Values
					return Result{Haptic: "light"}, nil
				},
				"drop": func(_ context.Context, req Request) (Result, error) {
					gotDropValues = req.Values
					return Result{Haptic: "heavy"}, nil
				},
				"toggle": func(_ context.Context, req Request) (Result, error) {
					return Result{}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	screen, err := app.Render(context.Background(), "/board", nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	hasViewCap := false
	for _, req := range screen.Requires {
		if req.Capability == CapabilityView && !req.AllowFallback {
			hasViewCap = true
		}
	}
	if !hasViewCap {
		t.Fatalf("expected screen.Requires to include strict %q, got %+v", CapabilityView, screen.Requires)
	}

	// JSON round-trip check
	raw, err := json.Marshal(screen)
	if err != nil {
		t.Fatalf("marshal screen: %v", err)
	}
	var decoded Screen
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal screen: %v", err)
	}
	if decoded.View == nil || decoded.Theme == nil || !decoded.Theme.FullBleed {
		t.Fatalf("round-trip lost view or theme: %+v", decoded)
	}

	// Dispatch view-declared tap action
	if _, err := app.Dispatch(context.Background(), "/board", "tap", map[string]string{"seat": "p1", "delta": "5"}); err != nil {
		t.Fatalf("dispatch tap: %v", err)
	}
	if gotActionValues["seat"] != "p1" || gotActionValues["delta"] != "5" {
		t.Fatalf("unexpected tap values: %+v", gotActionValues)
	}

	// Dispatch view-declared drop action with swirl count
	if _, err := app.Dispatch(context.Background(), "/board", "drop", map[string]string{"seat": "p1", "dragPayload": "token-a", "count": "3", "remove": "false"}); err != nil {
		t.Fatalf("dispatch drop: %v", err)
	}
	if gotDropValues["dragPayload"] != "token-a" || gotDropValues["count"] != "3" {
		t.Fatalf("unexpected drop values: %+v", gotDropValues)
	}

	// Capability negotiation must include view/v1
	contract, err := Negotiate(Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: "uikit",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			CapabilityView:       SupportAvailable,
		},
	})
	if err != nil {
		t.Fatalf("negotiate with view/v1: %v", err)
	}
	if err := contract.Check([]Requirement{{Capability: CapabilityView}}); err != nil {
		t.Fatalf("expected view/v1 supported: %v", err)
	}
}

func TestViewValidationRejectsInvalidDefinitions(t *testing.T) {
	tests := []struct {
		name   string
		screen Screen
		want   string
	}{
		{
			name: "unknown slot componentId",
			screen: Screen{
				Title: "Bad Slot",
				View:  &View{Kind: ViewSlot, ComponentID: "missing"},
			},
			want: "unknown componentId",
		},
		{
			name: "undeclared tap action",
			screen: Screen{
				Title: "Bad Tap",
				View: &View{
					Kind:     ViewBox,
					Gestures: &ViewGestures{OnTap: &ViewAction{Action: "nope"}},
				},
			},
			want: "undeclared onTap action",
		},
		{
			name: "invalid hex color",
			screen: Screen{
				Title: "Bad Color",
				View: &View{
					Kind:  ViewBox,
					Style: &ViewStyle{Background: Solid("not-a-hex")},
				},
			},
			want: "invalid fill solidHex",
		},
		{
			name: "rotation out of bounds",
			screen: Screen{
				Title: "Bad Rotation",
				View: &View{
					Kind:  ViewBox,
					Style: &ViewStyle{RotationDeg: 999},
				},
			},
			want: "rotationDeg",
		},
		{
			name: "duplicate node IDs",
			screen: Screen{
				Title: "Dup ID",
				View: &View{
					Kind: ViewVStack,
					Children: []View{
						{ID: "same", Kind: ViewText, Text: "A"},
						{ID: "same", Kind: ViewText, Text: "B"},
					},
				},
			},
			want: "duplicate view id",
		},
		{
			name: "unsupported animation kind",
			screen: Screen{
				Title: "Bad Anim",
				View: &View{
					Kind:      ViewBox,
					Animation: &ViewAnimation{Kind: "explode"},
				},
			},
			want: "unsupported animation kind",
		},
		{
			name: "invalid theme appearance",
			screen: Screen{
				Title: "Bad Theme",
				Theme: &ScreenTheme{Appearance: "neon"},
				View:  &View{Kind: ViewBox},
			},
			want: "unsupported theme appearance",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/test", Route{
				Path:   "/test",
				Screen: func(context.Context, Request) (Screen, error) { return tc.screen, nil },
			})
			if err != nil {
				t.Fatalf("new: %v", err)
			}
			_, err = app.Render(context.Background(), "/test", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestViewVectorAndExtendedPrimitives(t *testing.T) {
	icon := VectorNode("M12 2 L22 20 L2 20 Z", "#F59E0B", 1.5, 20).WithID("tri")
	corner := ZStack(icon).WithStyle(ViewStyle{
		OffsetX:  4,
		OffsetY:  -6,
		SafeArea: true,
	}).WithAnimation(ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
	corner.Align = "top-trailing"

	tapBox := Box(
		TextNode("40", &TextStyle{
			Size:   60,
			Weight: "bold",
			Shadow: &ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.8, DY: 1},
		}),
	).WithGestures(ViewGestures{
		OnTap: &ViewAction{
			Action:      "hit",
			GuardInsets: &EdgeInsets{Top: 22, Bottom: 8},
			FlashHex:    "#FFFFFF14",
		},
		Draggable: &DragSource{
			Payload:         "token",
			DropBanner:      "CLAIM",
			RemoveBanner:    "REMOVE",
			ExcludeTargetID: "self",
		},
	})
	root := VStack(8, corner, tapBox).WithID("root")

	app, err := New("/ext", Route{
		Path:   "/ext",
		Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Ext", View: &root}, nil },
		Actions: map[string]Handle{
			"hit": func(context.Context, Request) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := app.Render(context.Background(), "/ext", nil); err != nil {
		t.Fatalf("render valid extended view: %v", err)
	}

	// Invalid SVG character in vector pathData must be rejected.
	bad := VectorNode("M0 0 <script>", "#FFFFFF", 0, 16)
	badApp, err := New("/bad", Route{
		Path:   "/bad",
		Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Bad", View: &bad}, nil },
	})
	if err != nil {
		t.Fatalf("new bad: %v", err)
	}
	if _, err := badApp.Render(context.Background(), "/bad", nil); err == nil {
		t.Fatalf("expected error for invalid vector pathData")
	}
}

func TestViewVectorPathGrammar(t *testing.T) {
	for _, path := range []string{"M12 2 L22 20 L2 20 Z", " M0,0 1,-1 Q.5 2 3 4 C5 6 7 8 9 10Z M1-2 L-1024 1024 "} {
		if err := validateVectorPath(path); err != nil {
			t.Errorf("valid path %q: %v", path, err)
		}
	}
	for _, path := range []string{
		"", " ", "M0 0" + strings.Repeat(" ", 1021), "12 2 L22 20", "L5 5", "M", "M0",
		"M1.5.5 L3 3", "M2 2 l4 0 z m2 2 l1 0", "M0 0 L1", "M0 0 Q1 2 3",
		"M0 0 C1 2 3 4 5 6 7", "M0 0 Z1 2", "M0,,0", "M0 0,", "M,0 0", "M0.0. 1",
		"M0 0 L1024.01 -1024", "M0 0 L-1024.01 1024", "M0 0 L" + strings.Repeat("9", 40) + " 1",
	} {
		if err := validateVectorPath(path); err == nil {
			t.Errorf("expected invalid path %q to be rejected", path)
		}
	}
}

func TestInteractiveViewVectorName(t *testing.T) {
	actions := map[string]Handle{
		"open": func(context.Context, Request) (Result, error) { return Result{}, nil },
	}
	icon := VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)
	for name, gesture := range map[string]ViewGestures{
		"tap":  {OnTap: &ViewAction{Action: "open"}},
		"hold": {OnHold: &HoldAction{Action: "open"}},
		"drag": {Draggable: &DragSource{Payload: "item"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, content := range []View{icon, Box(ZStack(icon))} {
				node := content.WithGestures(gesture)
				node.AccessibilityLabel = " "
				if err := validateViewTree(node, actions, nil); err == nil || !strings.Contains(err.Error(), "accessibilityLabel") {
					t.Errorf("unnamed %s: %v", node.Kind, err)
				}
				node.AccessibilityLabel = "Open"
				if err := validateViewTree(node, actions, nil); err != nil {
					t.Errorf("named %s: %v", node.Kind, err)
				}
			}
			labeled := VStack(0, icon, TextNode("Open", nil)).WithGestures(gesture)
			if err := validateViewTree(labeled, actions, nil); err != nil {
				t.Errorf("vector next to text: %v", err)
			}
		})
	}
}

func TestExtendedViewFieldBounds(t *testing.T) {
	icon := VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)
	actions := map[string]Handle{
		"hit": func(context.Context, Request) (Result, error) { return Result{}, nil },
	}
	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"vector children", View{Kind: ViewVector, PathData: icon.PathData, Children: []View{Box()}}, "cannot have children"},
		{"vector thickness", VectorNode(icon.PathData, "#FFFFFF", 13, 24), "invalid vector thickness"},
		{"alignment", View{Kind: ViewZStack, Align: "bottom-right"}, "unsupported view align"},
		{"horizontal offset", Box().WithStyle(ViewStyle{OffsetX: -2049}), "invalid view offset"},
		{"vertical offset", Box().WithStyle(ViewStyle{OffsetY: 2049}), "invalid view offset"},
		{"shadow color", TextNode("text", &TextStyle{Shadow: &ShadowStyle{ColorHex: "black"}}), "invalid text shadow color"},
		{"shadow radius", TextNode("text", &TextStyle{Shadow: &ShadowStyle{ColorHex: "#000000", Radius: 65}}), "invalid text shadow parameters"},
		{"shadow opacity", TextNode("text", &TextStyle{Shadow: &ShadowStyle{ColorHex: "#000000", Opacity: 1.1}}), "invalid text shadow parameters"},
		{"shadow horizontal offset", TextNode("text", &TextStyle{Shadow: &ShadowStyle{ColorHex: "#000000", DX: -65}}), "invalid text shadow parameters"},
		{"shadow vertical offset", TextNode("text", &TextStyle{Shadow: &ShadowStyle{ColorHex: "#000000", DY: 65}}), "invalid text shadow parameters"},
		{"top guard", Box().WithGestures(ViewGestures{OnTap: &ViewAction{Action: "hit", GuardInsets: &EdgeInsets{Top: -1}}}), "invalid onTap guardInsets"},
		{"leading guard", Box().WithGestures(ViewGestures{OnTap: &ViewAction{Action: "hit", GuardInsets: &EdgeInsets{Leading: 129}}}), "invalid onTap guardInsets"},
		{"bottom guard", Box().WithGestures(ViewGestures{OnTap: &ViewAction{Action: "hit", GuardInsets: &EdgeInsets{Bottom: 129}}}), "invalid onTap guardInsets"},
		{"trailing guard", Box().WithGestures(ViewGestures{OnTap: &ViewAction{Action: "hit", GuardInsets: &EdgeInsets{Trailing: 129}}}), "invalid onTap guardInsets"},
		{"flash color", Box().WithGestures(ViewGestures{OnTap: &ViewAction{Action: "hit", FlashHex: "#xyzxyz"}}), "invalid onTap flashHex"},
		{"drop banner", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", DropBanner: strings.Repeat("a", 65)}}), "invalid draggable dropBanner"},
		{"remove banner", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", RemoveBanner: strings.Repeat("a", 65)}}), "invalid draggable removeBanner"},
		{"excluded target", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", ExcludeTargetID: "in valid"}}), "invalid draggable excludeTargetId"},
		{"hold delay too small", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HoldDelayMs: 25}}), "invalid draggable holdDelayMs"},
		{"hold delay below range", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HoldDelayMs: 49}}), "invalid draggable holdDelayMs"},
		{"hold delay above range", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HoldDelayMs: 3001}}), "invalid draggable holdDelayMs"},
		{"hold delay negative", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HoldDelayMs: -1}}), "invalid draggable holdDelayMs"},
		{"hold delay too large", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HoldDelayMs: 4000}}), "invalid draggable holdDelayMs"},
		{"extract target invalid", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", ExtractFromID: "bad id"}}), "invalid draggable extractFromId"},
		{"negative animation delay", Box().WithAnimation(ViewAnimation{Kind: "fade-out", DelayMs: -1}), "animation delayMs"},
		{"oversized animation delay", Box().WithAnimation(ViewAnimation{Kind: "fade-out", DelayMs: 30001}), "animation delayMs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// TestDragHoldDelayAndExtractBoundsAndWire accepts both ends of the
// HoldDelayMs range and pins the wire keys UIKit and Android decode.
func TestDragHoldDelayAndExtractBoundsAndWire(t *testing.T) {
	actions := map[string]Handle{}
	for _, ms := range []int{0, 50, 3000} {
		v := Box().Draggable("item", DragHoldDelay(ms), DragExtractFrom("art"))
		if err := validateViewTree(v, actions, nil); err != nil {
			t.Errorf("HoldDelayMs %d: %v", ms, err)
		}
	}
	raw, err := json.Marshal(DragSource{Payload: "item", HoldDelayMs: 220, ExtractFromID: "art"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `{"payload":"item","holdDelayMs":220,"extractFromId":"art"}`; got != want {
		t.Errorf("wire = %s, want %s", got, want)
	}
	raw, err = json.Marshal(DragSource{Payload: "item"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "holdDelayMs") || strings.Contains(string(raw), "extractFromId") {
		t.Errorf("unset fields must be omitted: %s", raw)
	}
}

func TestViewScrubGestureValidationAndActionDispatch(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"life": noop, "open_gauge": noop}
	minV, maxV := -999, 9999

	srcVals := map[string]string{"seat": "p1"}
	srcTapVals := map[string]string{"seat": "p1"}
	valid := Box().WithID("life-box").OnScrub(ScrubAction{
		Action:         "life",
		Values:         srcVals,
		TapHoldAction:  "open_gauge",
		TapHoldValues:  srcTapVals,
		InitialValue:   40,
		MinValue:       &minV,
		MaxValue:       &maxV,
		DelayMs:        240,
		Step:           1,
		FastStep:       5,
		CenterFraction: 0.44,
		AccentHex:      "#F59E0B",
		Label:          "life total",
		Haptic:         "medium",
	})
	if err := validateViewTree(valid, actions, nil); err != nil {
		t.Fatalf("valid onScrub rejected: %v", err)
	}
	if !viewHasAction(valid, "life") || !viewHasAction(valid, "open_gauge") {
		t.Fatalf("expected viewHasAction true for both action and tapHoldAction")
	}

	// Builder deep-copy isolation: mutating caller maps/pointers must not mutate built view.
	srcVals["seat"] = "mutated"
	srcTapVals["seat"] = "mutated"
	minV = -1
	maxV = 1
	if valid.Gestures.OnScrub.Values["seat"] != "p1" || valid.Gestures.OnScrub.TapHoldValues["seat"] != "p1" {
		t.Fatalf("builder did not deep-copy scrub values maps")
	}
	if *valid.Gestures.OnScrub.MinValue != -999 || *valid.Gestures.OnScrub.MaxValue != 9999 {
		t.Fatalf("builder did not deep-copy scrub min/max pointers")
	}

	// DiffView / ApplyViewPatch round-trip preserves OnScrub and deep-copies its fields.
	prev := Box().WithID("life-box")
	patch, ok := DiffView(&prev, &valid)
	if !ok {
		t.Fatalf("DiffView failed for OnScrub change")
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil || applied == nil || applied.Gestures == nil || applied.Gestures.OnScrub == nil {
		t.Fatalf("ApplyViewPatch lost OnScrub gesture: err=%v applied=%+v", err, applied)
	}
	applied.Gestures.OnScrub.Values["seat"] = "patched"
	applied.Gestures.OnScrub.TapHoldValues["seat"] = "patched"
	*applied.Gestures.OnScrub.MinValue = 0
	*applied.Gestures.OnScrub.MaxValue = 100
	if valid.Gestures.OnScrub.Values["seat"] != "p1" || valid.Gestures.OnScrub.TapHoldValues["seat"] != "p1" ||
		*valid.Gestures.OnScrub.MinValue != -999 || *valid.Gestures.OnScrub.MaxValue != 9999 {
		t.Fatalf("cloneViewGestures did not deep-copy OnScrub fields")
	}

	// Vector-only scrub node requires an explicit accessibilityLabel.
	vecScrub := Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnScrub(ScrubAction{Action: "life"})
	if err := validateViewTree(vecScrub, actions, nil); err == nil || !strings.Contains(err.Error(), "accessibilityLabel") {
		t.Fatalf("expected vector-only scrub accessibilityLabel error, got %v", err)
	}

	badMin, badMax := 50, 10
	lowMin, highMax := -1_000_000_001, 1_000_000_001
	boundMin, boundMax := 10, 50
	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"undeclared action", Box().OnScrub(ScrubAction{Action: "missing"}), "undeclared onScrub action"},
		{"undeclared tapHold", Box().OnScrub(ScrubAction{Action: "life", TapHoldAction: "missing"}), "undeclared onScrub tapHoldAction"},
		{"bad values key", Box().OnScrub(ScrubAction{Action: "life", Values: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"bad tapHoldValues key", Box().OnScrub(ScrubAction{Action: "life", TapHoldValues: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"initialValue out of range", Box().OnScrub(ScrubAction{Action: "life", InitialValue: 1_000_000_001}), "initialValue out of"},
		{"minValue out of range", Box().OnScrub(ScrubAction{Action: "life", MinValue: &lowMin}), "minValue out of"},
		{"maxValue out of range", Box().OnScrub(ScrubAction{Action: "life", MaxValue: &highMax}), "maxValue out of"},
		{"inverted range", Box().OnScrub(ScrubAction{Action: "life", InitialValue: 20, MinValue: &badMin, MaxValue: &badMax}), "minValue/maxValue"},
		{"initial below min", Box().OnScrub(ScrubAction{Action: "life", InitialValue: 5, MinValue: &boundMin}), "initialValue below minValue"},
		{"initial above max", Box().OnScrub(ScrubAction{Action: "life", InitialValue: 60, MaxValue: &boundMax}), "initialValue above maxValue"},
		{"negative delay", Box().OnScrub(ScrubAction{Action: "life", DelayMs: -1}), "invalid onScrub delayMs"},
		{"oversized delay", Box().OnScrub(ScrubAction{Action: "life", DelayMs: 6000}), "invalid onScrub delayMs"},
		{"negative step", Box().OnScrub(ScrubAction{Action: "life", Step: -1}), "invalid onScrub step"},
		{"oversized step", Box().OnScrub(ScrubAction{Action: "life", Step: 10001}), "invalid onScrub step"},
		{"negative fastStep", Box().OnScrub(ScrubAction{Action: "life", FastStep: -1}), "invalid onScrub step"},
		{"oversized fastStep", Box().OnScrub(ScrubAction{Action: "life", FastStep: 100001}), "invalid onScrub step"},
		{"bad fraction", Box().OnScrub(ScrubAction{Action: "life", CenterFraction: 1.5}), "invalid onScrub centerFraction"},
		{"bad accent", Box().OnScrub(ScrubAction{Action: "life", AccentHex: "gold"}), "invalid onScrub accentHex"},
		{"bad label control", Box().OnScrub(ScrubAction{Action: "life", Label: "life\n"}), "invalid onScrub label"},
		{"bad label too long", Box().OnScrub(ScrubAction{Action: "life", Label: strings.Repeat("a", 65)}), "invalid onScrub label"},
		{"bad haptic", Box().OnScrub(ScrubAction{Action: "life", Haptic: "buzz"}), "unsupported haptic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestViewSwipeInstantScrubAndTapMultiplyValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"open_card": noop, "cmd_damage": noop, "drop_token": noop}

	srcVals := map[string]string{"seat": "p1"}
	swiped := Box().WithID("seat-p1").OnSwipe(SwipeAction{
		Action:    "open_card",
		Values:    srcVals,
		Direction: "any",
		Touches:   2,
		Haptic:    "light",
	})
	if err := validateViewTree(swiped, actions, nil); err != nil {
		t.Fatalf("valid onSwipe rejected: %v", err)
	}
	if !viewHasAction(swiped, "open_card") {
		t.Fatalf("expected viewHasAction true for onSwipe action")
	}
	srcVals["seat"] = "mutated"
	if swiped.Gestures.OnSwipe.Values["seat"] != "p1" {
		t.Fatalf("OnSwipe builder did not deep-copy Values")
	}

	localOnly := Box().WithLocalState("revealed", LocalBool(false)).OnSwipe(SwipeAction{
		LocalMutation: &LocalMutation{Key: "revealed", Op: "toggle"},
	})
	if err := validateViewTree(localOnly, nil, nil); err != nil {
		t.Fatalf("local-only onSwipe rejected: %v", err)
	}

	// DiffView / ApplyViewPatch round-trip preserves OnSwipe, InstantDrag, and TapMultiply.
	minV := 0
	full := Box().WithID("combo").
		OnSwipe(SwipeAction{Action: "open_card", Values: map[string]string{"seat": "p1"}, Direction: "horizontal", Touches: 2}).
		OnScrub(ScrubAction{Action: "cmd_damage", InitialValue: 5, MinValue: &minV, InstantDrag: true}).
		Draggable("coin", DragTapMultiply(20), DragPreview("COIN", "#F59E0B"))
	if err := validateViewTree(full, actions, nil); err != nil {
		t.Fatalf("valid combo gestures rejected: %v", err)
	}
	prev := Box().WithID("combo")
	patch, ok := DiffView(&prev, &full)
	if !ok {
		t.Fatalf("DiffView failed for swipe/instant-scrub/tap-multiply")
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil || applied == nil || applied.Gestures == nil {
		t.Fatalf("ApplyViewPatch failed: %v", err)
	}
	if applied.Gestures.OnSwipe == nil || applied.Gestures.OnSwipe.Touches != 2 || applied.Gestures.OnSwipe.Direction != "horizontal" {
		t.Fatalf("ApplyViewPatch lost OnSwipe: %+v", applied.Gestures.OnSwipe)
	}
	if applied.Gestures.OnScrub == nil || !applied.Gestures.OnScrub.InstantDrag {
		t.Fatalf("ApplyViewPatch lost OnScrub.InstantDrag: %+v", applied.Gestures.OnScrub)
	}
	if applied.Gestures.Draggable == nil || !applied.Gestures.Draggable.TapMultiply || applied.Gestures.Draggable.SwirlMax != 20 {
		t.Fatalf("ApplyViewPatch lost Draggable.TapMultiply: %+v", applied.Gestures.Draggable)
	}

	tooManyValues := make(map[string]string, maxActionValueKeys+1)
	for i := 0; i <= maxActionValueKeys; i++ {
		tooManyValues["value"+strconv.Itoa(i)] = "1"
	}
	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"undeclared swipe", Box().OnSwipe(SwipeAction{Action: "missing"}), "undeclared onSwipe action"},
		{"swipe without action or mutation", Box().OnSwipe(SwipeAction{}), "undeclared onSwipe action"},
		{"bad swipe values key", Box().OnSwipe(SwipeAction{Action: "open_card", Values: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"oversized swipe value", Box().OnSwipe(SwipeAction{Action: "open_card", Values: map[string]string{"seat": strings.Repeat("a", 513)}}), "invalid view action value key"},
		{"too many swipe values", Box().OnSwipe(SwipeAction{Action: "open_card", Values: tooManyValues}), "too many view action values"},
		{"undeclared swipe local key", Box().OnSwipe(SwipeAction{LocalMutation: &LocalMutation{Key: "revealed", Op: "toggle"}}), "undeclared local-state key"},
		{"bad direction", Box().OnSwipe(SwipeAction{Action: "open_card", Direction: "diagonal"}), "invalid onSwipe direction"},
		{"negative touches", Box().OnSwipe(SwipeAction{Action: "open_card", Touches: -1}), "invalid onSwipe touches"},
		{"too many touches", Box().OnSwipe(SwipeAction{Action: "open_card", Touches: 5}), "invalid onSwipe touches"},
		{"bad haptic", Box().OnSwipe(SwipeAction{Action: "open_card", Haptic: "buzz"}), "unsupported haptic"},
		{"vector-only swipe needs a11y", Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnSwipe(SwipeAction{Action: "open_card"}), "accessibilityLabel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestViewOnDrawValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"cast_rune": noop}

	srcVals := map[string]string{"mode": "arcane"}
	pad := Box().WithID("rune-pad").OnDraw(DrawAction{
		Action:         "cast_rune",
		Values:         srcVals,
		StrokeColorHex: "#F59E0B",
		GlowColorHex:   "#A855F7",
		StrokeWidth:    6.0,
		CommitDelayMs:  360,
		MinTouches:     5,
		Haptic:         "medium",
	})
	if err := validateViewTree(pad, actions, nil); err != nil {
		t.Fatalf("valid onDraw rejected: %v", err)
	}
	if !viewHasAction(pad, "cast_rune") {
		t.Fatalf("expected viewHasAction true for onDraw action")
	}
	disabledPad := pad
	disabledPad.Disabled = true
	if viewHasAction(disabledPad, "cast_rune") {
		t.Fatalf("expected viewHasAction false for disabled onDraw node")
	}
	srcVals["mode"] = "mutated"
	if pad.Gestures.OnDraw.Values["mode"] != "arcane" {
		t.Fatalf("OnDraw builder did not deep-copy Values")
	}

	prev := Box().WithID("rune-pad")
	patch, ok := DiffView(&prev, &pad)
	if !ok {
		t.Fatalf("DiffView failed for OnDraw change")
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil || applied == nil || applied.Gestures == nil || applied.Gestures.OnDraw == nil {
		t.Fatalf("ApplyViewPatch lost OnDraw: err=%v applied=%+v", err, applied)
	}
	draw := applied.Gestures.OnDraw
	if draw.Action != "cast_rune" || draw.CommitDelayMs != 360 || draw.GlowColorHex != "#A855F7" || draw.MinTouches != 5 {
		t.Fatalf("ApplyViewPatch corrupted OnDraw: %+v", applied.Gestures.OnDraw)
	}
	applied.Gestures.OnDraw.Values["mode"] = "patched"
	if pad.Gestures.OnDraw.Values["mode"] != "arcane" {
		t.Fatalf("cloneViewGestures did not deep-copy OnDraw.Values")
	}

	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"undeclared action", Box().OnDraw(DrawAction{Action: "missing"}), "undeclared onDraw action"},
		{"empty action", Box().OnDraw(DrawAction{}), "undeclared onDraw action"},
		{"bad values key", Box().OnDraw(DrawAction{Action: "cast_rune", Values: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"bad stroke color", Box().OnDraw(DrawAction{Action: "cast_rune", StrokeColorHex: "gold"}), "invalid onDraw strokeColorHex"},
		{"bad glow color", Box().OnDraw(DrawAction{Action: "cast_rune", GlowColorHex: "purple"}), "invalid onDraw glowColorHex"},
		{"negative stroke width", Box().OnDraw(DrawAction{Action: "cast_rune", StrokeWidth: -1}), "invalid onDraw strokeWidth"},
		{"oversized stroke width", Box().OnDraw(DrawAction{Action: "cast_rune", StrokeWidth: 50}), "invalid onDraw strokeWidth"},
		{"negative commit delay", Box().OnDraw(DrawAction{Action: "cast_rune", CommitDelayMs: -1}), "invalid onDraw commitDelayMs"},
		{"oversized commit delay", Box().OnDraw(DrawAction{Action: "cast_rune", CommitDelayMs: 4000}), "invalid onDraw commitDelayMs"},
		{"negative minTouches", Box().OnDraw(DrawAction{Action: "cast_rune", MinTouches: -1}), "invalid onDraw minTouches"},
		{"oversized minTouches", Box().OnDraw(DrawAction{Action: "cast_rune", MinTouches: 6}), "invalid onDraw minTouches"},
		{"bad haptic", Box().OnDraw(DrawAction{Action: "cast_rune", Haptic: "buzz"}), "unsupported haptic"},
		{"vector-only draw needs a11y", Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnDraw(DrawAction{Action: "cast_rune"}), "accessibilityLabel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestViewOnMultiTapValidationAndPatch(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{
		"increment": noop,
		"decrement": noop,
	}
	tile := Box(TextNode("Counter", nil)).WithID("counter-tile").WithGestures(ViewGestures{
		OnTap: &ViewAction{Action: "increment", Values: map[string]string{"delta": "1"}},
	}).OnMultiTap(MultiTapAction{
		Action:             "decrement",
		Values:             map[string]string{"delta": "-1"},
		Touches:            2,
		Haptic:             "light",
		FlashHex:           "#FFFFFF30",
		AccessibilityLabel: "Decrease counter by 1",
	})
	if err := validateViewTree(tile, actions, nil); err != nil {
		t.Fatalf("valid OnMultiTap rejected: %v", err)
	}
	if !viewHasAction(tile, "decrement") {
		t.Fatalf("viewHasAction missed OnMultiTap action")
	}

	prev := Box(TextNode("Counter", nil)).WithID("counter-tile")
	patch, ok := DiffView(&prev, &tile)
	if !ok {
		t.Fatalf("DiffView failed for OnMultiTap change")
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil || applied == nil || applied.Gestures == nil || applied.Gestures.OnMultiTap == nil {
		t.Fatalf("ApplyViewPatch lost OnMultiTap: err=%v applied=%+v", err, applied)
	}
	mt := applied.Gestures.OnMultiTap
	if mt.Action != "decrement" || mt.Touches != 2 || mt.FlashHex != "#FFFFFF30" || mt.AccessibilityLabel != "Decrease counter by 1" {
		t.Fatalf("ApplyViewPatch corrupted OnMultiTap: %+v", mt)
	}
	mt.Values["delta"] = "patched"
	if tile.Gestures.OnMultiTap.Values["delta"] != "-1" {
		t.Fatalf("cloneViewGestures did not deep-copy OnMultiTap.Values")
	}

	// cloneViewGestures deep-copies LocalMutation, and the builder copies
	// Values and LocalMutation rather than aliasing the caller's map.
	srcValues := map[string]string{"delta": "-1"}
	src := MultiTapAction{Values: srcValues, LocalMutation: &LocalMutation{Key: "n", Op: "decrement", Number: 1}}
	built := Box(TextNode("Tile", nil)).OnMultiTap(src)
	srcValues["delta"] = "aliased"
	src.LocalMutation.Number = 9
	if got := built.Gestures.OnMultiTap; got.Values["delta"] != "-1" || got.LocalMutation.Number != 1 {
		t.Fatalf("View.OnMultiTap aliased its argument: %+v", got)
	}
	cloned := cloneViewGestures(*built.Gestures)
	cloned.OnMultiTap.LocalMutation.Number = 7
	if built.Gestures.OnMultiTap.LocalMutation.Number != 1 {
		t.Fatalf("cloneViewGestures did not deep-copy OnMultiTap.LocalMutation")
	}

	// Four fingers is the upper bound and is accepted.
	four := Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 4})
	if err := validateViewTree(four, actions, nil); err != nil {
		t.Fatalf("Touches == 4 rejected: %v", err)
	}

	// A LocalMutation-only multi-tap needs no Action, and its LocalMutation is
	// validated against declared local state like OnTap's.
	localOnly := VStack(0, Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{
		LocalMutation: &LocalMutation{Key: "n", Op: "decrement", Number: 1},
	})).WithLocalState("n", LocalNumber(0))
	if err := validateViewTree(localOnly, actions, nil); err != nil {
		t.Fatalf("LocalMutation-only OnMultiTap rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		mut  LocalMutation
		want string
	}{
		{"undeclared key", LocalMutation{Key: "undeclared", Op: "increment"}, "undeclared local-state key"},
		{"unknown op", LocalMutation{Key: "n", Op: "explode"}, "localMutation on \"n\""},
	} {
		bad := VStack(0, Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{LocalMutation: &tc.mut})).
			WithLocalState("n", LocalNumber(0))
		if err := validateViewTree(bad, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("OnMultiTap LocalMutation %s: got %v, want %q", tc.name, err, tc.want)
		}
	}

	// Default Touches == 0 is valid (2-finger tap).
	defaultTouches := Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{Action: "decrement"})
	if err := validateViewTree(defaultTouches, actions, nil); err != nil {
		t.Fatalf("default Touches == 0 rejected: %v", err)
	}

	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"undeclared action", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "missing", Touches: 2}), "undeclared onMultiTap action"},
		{"empty action", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Touches: 2}), "undeclared onMultiTap action"},
		{"touches 1 rejected", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 1}), "invalid onMultiTap touches"},
		{"touches 5 rejected", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 5}), "invalid onMultiTap touches"},
		{"bad values key", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Values: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"bad flash color", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", FlashHex: "red"}), "invalid onMultiTap flash color"},
		{"bad haptic", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Haptic: "buzz"}), "unsupported haptic"},
		{"oversized a11y label", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", AccessibilityLabel: strings.Repeat("a", 121)}), "onMultiTap accessibilityLabel too long"},
		{"vector-only needs a11y", Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnMultiTap(MultiTapAction{Action: "decrement"}), "accessibilityLabel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}
