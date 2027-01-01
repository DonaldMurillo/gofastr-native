package nativeui

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func testViewComponentDef() extension.Definition {
	return extension.Definition{
		Manifest: extension.Manifest{
			Name: "example.widget/v1", API: extension.APIVersion, Kind: extension.ComponentKind,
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

type viewErrCase struct {
	name string
	view View
	want string
}

func runViewErrCases(t *testing.T, actions map[string]Handle, cases []viewErrCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateViewTree(tc.view, actions, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func assertViewPatchRoundTrip(t *testing.T, prev, next View) *View {
	t.Helper()
	patch, ok := DiffView(&prev, &next)
	if !ok {
		t.Fatalf("DiffView failed for %q", next.ID)
	}
	applied, err := ApplyViewPatch(&prev, patch)
	if err != nil || applied == nil || applied.Gestures == nil {
		t.Fatalf("ApplyViewPatch failed: err=%v applied=%+v", err, applied)
	}
	return applied
}

func TestViewAdmissionRejectsInvalidControlsAndBounds(t *testing.T) {
	deep := Box()
	for range maxViewDepth {
		deep = Box(deep)
	}
	children := slices.Repeat([]View{Spacer(1)}, maxViewNodes)
	stops := make([]ColorStop, maxGradientStops+1)
	for i := range stops {
		stops[i] = ColorStop{ColorHex: "#112233", Location: float64(i) / maxGradientStops}
	}
	values := make(map[string]string)
	for i := 0; i <= maxActionValueKeys; i++ {
		values["arg"+strconv.Itoa(i)] = "valid"
	}
	for _, tc := range []viewErrCase{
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/test", Route{
				Path: "/test", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Controls", View: &tc.view}, nil },
				Actions: map[string]Handle{"act": func(context.Context, Request) (Result, error) { return Result{}, nil }},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = app.Render(context.Background(), "/test", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Render error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDisabledViewButtonCannotDispatch(t *testing.T) {
	view := View{Kind: ViewButton, Icon: IconInfo, AccessibilityLabel: "Details", Action: "details", Disabled: true}
	app, err := New("/test", Route{
		Path:   "/test",
		Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Controls", View: &view}, nil },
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
	var gotActionValues, gotDropValues map[string]string
	app, err := NewWithExtensions("/board", []extension.Definition{testViewComponentDef()}, Route{
		Path: "/board",
		Screen: func(context.Context, Request) (Screen, error) {
			root := ZStack(VStack(8,
				HStack(8,
					Box(TextNode("40", &TextStyle{Size: 56, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true, Align: "center"})).
						WithID("seat-1").WithStyle(ViewStyle{
						Background: LinearGradientFill(180, ColorStop{ColorHex: "#1E3A8A", Location: 0}, ColorStop{ColorHex: "#0B0D14", Location: 1}),
						Border:     &BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 20},
						Shadow:     &ShadowStyle{ColorHex: "#2F81F7", Radius: 12, Opacity: 0.6},
						Padding:    UniformPadding(12), Flex: 1, RotationDeg: 180, MultiTouch: true,
					}).WithGestures(ViewGestures{
						OnTap:      &ViewAction{Action: "tap", Values: map[string]string{"seat": "p1"}, Haptic: "light", GuardInset: 20},
						OnHold:     &HoldAction{Action: "tap", Values: map[string]string{"seat": "p1", "delta": "5"}, DelayMs: 380, RepeatMs: 300, DragCancelPt: 20, Haptic: "medium"},
						DropTarget: &DropZone{Action: "drop", Values: map[string]string{"seat": "p1"}, HighlightTintHex: "#7AE038", Banner: "+N COUNTER"},
					}),
					SlotNode("main-widget"),
				),
				HStack(8,
					BadgeNode("TOKEN", &ViewStyle{Background: Solid("#090B11"), Border: &BorderStyle{ColorHex: "#7AE038", Width: 1.2, Radius: 12}}, &TextStyle{Size: 11, Weight: "heavy", ColorHex: "#F8FAFC"}).
						WithID("drag-token").WithGestures(ViewGestures{Draggable: &DragSource{
						Payload: "token-a", MultiTouchRemove: true, SwirlMultiply: true, SwirlMax: 20, PreviewLabel: "TOK", PreviewTintHex: "#7AE038",
					}}),
					ButtonNode("Details", "", nil),
					SwitchNode("Keep Awake", true, "toggle", map[string]string{"key": "awake"}),
					DividerNode("#FFFFFF24", 1), Spacer(1),
				),
			)).WithID("root").WithAnimation(ViewAnimation{Kind: "spring", DurationMs: 220, Damping: 0.72})

			return Screen{
				Title:      "Board",
				Theme:      &ScreenTheme{Appearance: "dark", Background: Solid("#06070B"), AccentHex: "#F59E0B", FullBleed: true, SheetStyle: "frosted-dark"},
				Components: []extension.Component{{ID: "main-widget", Name: "example.widget/v1", Payload: `{"ok":true}`}},
				View:       &root,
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
			"toggle": func(context.Context, Request) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	screen, err := app.Render(context.Background(), "/board", nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !slices.ContainsFunc(screen.Requires, func(r Requirement) bool { return r.Capability == CapabilityView && !r.AllowFallback }) {
		t.Fatalf("expected screen.Requires to include strict %q, got %+v", CapabilityView, screen.Requires)
	}
	raw, err := json.Marshal(screen)
	if err != nil {
		t.Fatalf("marshal screen: %v", err)
	}
	var decoded Screen
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.View == nil || decoded.Theme == nil || !decoded.Theme.FullBleed {
		t.Fatalf("round-trip failed: err=%v decoded=%+v", err, decoded)
	}
	if _, err := app.Dispatch(context.Background(), "/board", "tap", map[string]string{"seat": "p1", "delta": "5"}); err != nil || gotActionValues["seat"] != "p1" || gotActionValues["delta"] != "5" {
		t.Fatalf("dispatch tap: err=%v vals=%+v", err, gotActionValues)
	}
	if _, err := app.Dispatch(context.Background(), "/board", "drop", map[string]string{"seat": "p1", "dragPayload": "token-a", "count": "3", "remove": "false"}); err != nil || gotDropValues["dragPayload"] != "token-a" || gotDropValues["count"] != "3" {
		t.Fatalf("dispatch drop: err=%v vals=%+v", err, gotDropValues)
	}
	contract, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityView: SupportAvailable},
	})
	if err != nil || contract.Check([]Requirement{{Capability: CapabilityView}}) != nil {
		t.Fatalf("negotiate/check view/v1 failed: %v", err)
	}
}

func TestViewValidationRejectsInvalidDefinitions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		screen Screen
		want   string
	}{
		{"unknown slot componentId", Screen{Title: "Bad Slot", View: &View{Kind: ViewSlot, ComponentID: "missing"}}, "unknown componentId"},
		{"undeclared tap action", Screen{Title: "Bad Tap", View: &View{Kind: ViewBox, Gestures: &ViewGestures{OnTap: &ViewAction{Action: "nope"}}}}, "undeclared onTap action"},
		{"invalid hex color", Screen{Title: "Bad Color", View: &View{Kind: ViewBox, Style: &ViewStyle{Background: Solid("not-a-hex")}}}, "invalid fill solidHex"},
		{"rotation out of bounds", Screen{Title: "Bad Rotation", View: &View{Kind: ViewBox, Style: &ViewStyle{RotationDeg: 999}}}, "rotationDeg"},
		{"duplicate node IDs", Screen{Title: "Dup ID", View: &View{Kind: ViewVStack, Children: []View{{ID: "same", Kind: ViewText, Text: "A"}, {ID: "same", Kind: ViewText, Text: "B"}}}}, "duplicate view id"},
		{"unsupported animation kind", Screen{Title: "Bad Anim", View: &View{Kind: ViewBox, Animation: &ViewAnimation{Kind: "explode"}}}, "unsupported animation kind"},
		{"invalid theme appearance", Screen{Title: "Bad Theme", Theme: &ScreenTheme{Appearance: "neon"}, View: &View{Kind: ViewBox}}, "unsupported theme appearance"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, err := New("/test", Route{Path: "/test", Screen: func(context.Context, Request) (Screen, error) { return tc.screen, nil }})
			if err != nil {
				t.Fatalf("new: %v", err)
			}
			if _, err = app.Render(context.Background(), "/test", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestViewVectorAndExtendedPrimitives(t *testing.T) {
	icon := VectorNode("M12 2 L22 20 L2 20 Z", "#F59E0B", 1.5, 20).WithID("tri")
	corner := ZStack(icon).WithStyle(ViewStyle{OffsetX: 4, OffsetY: -6, SafeArea: true}).WithAnimation(ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
	corner.Align = "top-trailing"
	tapBox := Box(TextNode("40", &TextStyle{Size: 60, Weight: "bold", Shadow: &ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.8, DY: 1}})).WithGestures(ViewGestures{
		OnTap:     &ViewAction{Action: "hit", GuardInsets: &EdgeInsets{Top: 22, Bottom: 8}, FlashHex: "#FFFFFF14"},
		Draggable: &DragSource{Payload: "token", DropBanner: "CLAIM", RemoveBanner: "REMOVE", ExcludeTargetID: "self"},
	})
	root := VStack(8, corner, tapBox).WithID("root")
	app, err := New("/ext", Route{
		Path: "/ext", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Ext", View: &root}, nil },
		Actions: map[string]Handle{"hit": func(context.Context, Request) (Result, error) { return Result{}, nil }},
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := app.Render(context.Background(), "/ext", nil); err != nil {
		t.Fatalf("render valid extended view: %v", err)
	}
	bad := VectorNode("M0 0 <script>", "#FFFFFF", 0, 16)
	badApp, err := New("/bad", Route{Path: "/bad", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Bad", View: &bad}, nil }})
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
	actions := map[string]Handle{"open": func(context.Context, Request) (Result, error) { return Result{}, nil }}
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
			if err := validateViewTree(VStack(0, icon, TextNode("Open", nil)).WithGestures(gesture), actions, nil); err != nil {
				t.Errorf("vector next to text: %v", err)
			}
		})
	}
}

func TestExtendedViewFieldBounds(t *testing.T) {
	icon := VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)
	actions := map[string]Handle{"hit": func(context.Context, Request) (Result, error) { return Result{}, nil }}
	runViewErrCases(t, actions, []viewErrCase{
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
		{"handle target invalid", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", HandleID: "bad id"}}), "invalid draggable handleId"},
		{"extract target invalid", Box().WithGestures(ViewGestures{Draggable: &DragSource{Payload: "item", ExtractFromID: "bad id"}}), "invalid draggable extractFromId"},
		{"move label blank", Box().Draggable("item", DragMoveLabels(" ", "", "")), "invalid draggable moveLabel"},
		{"cancel label long", Box().Draggable("item", DragMoveLabels("", strings.Repeat("a", 121), "")), "invalid draggable cancelLabel"},
		{"move hint long", Box().Draggable("item", DragMoveLabels("", "", strings.Repeat("a", 257))), "invalid draggable moveHint"},
		{"positions container", Box().DropTarget("hit", DropAtPositions(DropPositions{ContainerID: "bad id"})), "positions containerId"},
		{"positions without an id", Box().DropTarget("hit", DropAtPositions(DropPositions{})), "positions need an id"},
		{"positions axis", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{Axis: "diagonal"})), "positions axis"},
		{"positions color", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{IndicatorHex: "blue"})), "positions indicatorHex"},
		{"positions before label", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{BeforeLabel: strings.Repeat("a", 121)})), "positions beforeLabel"},
		{"positions after label", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{AfterLabel: "\x00"})), "positions afterLabel"},
		{"positions reserved before", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{}), DropParam(DropBeforeKey, "x")), `cannot set "dropBefore"`},
		{"positions reserved after", Box().Named("col").DropTarget("hit", DropAtPositions(DropPositions{}), DropParam(DropAfterKey, "x")), `cannot set "dropAfter"`},
		{"negative animation delay", Box().WithAnimation(ViewAnimation{Kind: "fade-out", DelayMs: -1}), "animation delayMs"},
		{"oversized animation delay", Box().WithAnimation(ViewAnimation{Kind: "fade-out", DelayMs: 30001}), "animation delayMs"},
	})
}

func TestDragHoldDelayAndExtractBoundsAndWire(t *testing.T) {
	for _, ms := range []int{0, 50, 3000} {
		if err := validateViewTree(Box().Draggable("item", DragHoldDelay(ms), DragHandle("grip"), DragExtractFrom("art")), map[string]Handle{}, nil); err != nil {
			t.Errorf("HoldDelayMs %d: %v", ms, err)
		}
	}
	raw, err := json.Marshal(DragSource{Payload: "item", HoldDelayMs: 220, HandleID: "grip", ExtractFromID: "art"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `{"payload":"item","holdDelayMs":220,"handleId":"grip","extractFromId":"art"}`; got != want {
		t.Errorf("wire = %s, want %s", got, want)
	}
	raw, err = json.Marshal(DragSource{Payload: "item"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "holdDelayMs") || strings.Contains(string(raw), "handleId") || strings.Contains(string(raw), "extractFromId") {
		t.Errorf("unset fields must be omitted: %s", raw)
	}
}

func TestDropPositionsWirePatchAndPlacement(t *testing.T) {
	actions := map[string]Handle{"move": func(context.Context, Request) (Result, error) { return Result{}, nil }}
	column := func(positions *DropPositions) View {
		target := VStack(8, Box().Named("card-a").Draggable("a", DragEdgeScroll(), DragMoveLabels("Move card", "Put card back", "Card picked up.")))
		if positions == nil {
			return target.Named("todo").DropTarget("move")
		}
		return target.Named("todo").DropTarget("move", DropAtPositions(*positions))
	}
	full := DropPositions{ContainerID: "todo", Axis: "horizontal", IndicatorHex: "#3366FF", BeforeLabel: "Put before", AfterLabel: "Put after"}
	for name, view := range map[string]View{"plain": column(nil), "default positions": column(&DropPositions{}), "full positions": column(&full)} {
		if err := validateViewTree(view, actions, nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	raw, err := json.Marshal(column(nil).Gestures.DropTarget)
	if err != nil || strings.Contains(string(raw), "positions") {
		t.Errorf("a plain target must not mention positions: %s %v", raw, err)
	}
	raw, err = json.Marshal(DragSource{Payload: "a"})
	if err != nil || string(raw) != `{"payload":"a"}` {
		t.Errorf("unset drag fields must be omitted: %s %v", raw, err)
	}
	raw, _ = json.Marshal(column(&full).Gestures.DropTarget)
	if want := `{"action":"move","positions":{"containerId":"todo","axis":"horizontal","indicatorHex":"#3366FF","beforeLabel":"Put before","afterLabel":"Put after"}}`; string(raw) != want {
		t.Errorf("wire = %s, want %s", raw, want)
	}
	raw, _ = json.Marshal(column(nil).Children[0].Gestures.Draggable)
	if want := `{"payload":"a","edgeScroll":true,"moveLabel":"Move card","cancelLabel":"Put card back","moveHint":"Card picked up."}`; string(raw) != want {
		t.Errorf("wire = %s, want %s", raw, want)
	}

	applied := assertViewPatchRoundTrip(t, column(nil), column(&full))
	if applied.Gestures.DropTarget.Positions == nil || *applied.Gestures.DropTarget.Positions != full {
		t.Errorf("patched positions = %+v", applied.Gestures.DropTarget.Positions)
	}
	next := column(&full)
	copied := cloneView(next)
	copied.Gestures.DropTarget.Positions.Axis = "vertical"
	if next.Gestures.DropTarget.Positions.Axis != "horizontal" {
		t.Error("cloneView shared the positions pointer")
	}

	ids := []string{"a", "b", "c", "d"}
	for _, tc := range []struct {
		name   string
		values map[string]string
		id     string
		want   string
		pos    bool
	}{
		{"between", map[string]string{DropBeforeKey: "b", DropAfterKey: "a"}, "d", "a d b c", true},
		{"end", map[string]string{DropBeforeKey: "", DropAfterKey: "d"}, "a", "b c d a", true},
		{"start", map[string]string{DropBeforeKey: "a", DropAfterKey: ""}, "c", "c a b d", true},
		{"new id", map[string]string{DropBeforeKey: "c", DropAfterKey: "b"}, "x", "a b x c d", true},
		{"stale before falls back to after", map[string]string{DropBeforeKey: "gone", DropAfterKey: "b"}, "d", "a b d c", true},
		{"both stale goes to the end", map[string]string{DropBeforeKey: "gone", DropAfterKey: "lost"}, "a", "b c d a", true},
		{"self as neighbor is ignored", map[string]string{DropBeforeKey: "b", DropAfterKey: "c"}, "b", "a c b d", true},
		{"empty target", map[string]string{DropBeforeKey: "", DropAfterKey: ""}, "b", "a c d b", true},
		{"renderer without positions", map[string]string{"dragPayload": "b"}, "b", "a c d b", false},
	} {
		placement := DropPlacementFrom(tc.values)
		if got := strings.Join(placement.Insert(ids, tc.id), " "); got != tc.want || placement.Positional != tc.pos {
			t.Errorf("%s: got %q positional=%v, want %q positional=%v", tc.name, got, placement.Positional, tc.want, tc.pos)
		}
	}
	if strings.Join(ids, " ") != "a b c d" {
		t.Errorf("Insert changed its input: %v", ids)
	}
	if got := DropPlacementFrom(map[string]string{"dragPayload": "p", "dropTarget": "todo"}); got.Payload != "p" || got.Target != "todo" {
		t.Errorf("placement = %+v", got)
	}
	if got := (DropPlacement{}).Insert(nil, "a"); len(got) != 1 || got[0] != "a" {
		t.Errorf("Insert into nil = %v", got)
	}
}

func TestViewScrubGestureValidationAndActionDispatch(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"life": noop, "open_gauge": noop}
	minV, maxV := -999, 9999
	srcVals, srcTapVals := map[string]string{"seat": "p1"}, map[string]string{"seat": "p1"}
	valid := Box().WithID("life-box").OnScrub(ScrubAction{
		Action: "life", Values: srcVals, TapHoldAction: "open_gauge", TapHoldValues: srcTapVals,
		InitialValue: 40, MinValue: &minV, MaxValue: &maxV, DelayMs: 240, Step: 1, FastStep: 5,
		CenterFraction: 0.44, AccentHex: "#F59E0B", Label: "life total", Haptic: "medium",
	})
	if err := validateViewTree(valid, actions, nil); err != nil {
		t.Fatalf("valid onScrub rejected: %v", err)
	}
	if !viewHasAction(valid, "life") || !viewHasAction(valid, "open_gauge") {
		t.Fatalf("expected viewHasAction true for both action and tapHoldAction")
	}
	srcVals["seat"], srcTapVals["seat"], minV, maxV = "mutated", "mutated", -1, 1
	if valid.Gestures.OnScrub.Values["seat"] != "p1" || valid.Gestures.OnScrub.TapHoldValues["seat"] != "p1" ||
		*valid.Gestures.OnScrub.MinValue != -999 || *valid.Gestures.OnScrub.MaxValue != 9999 {
		t.Fatalf("builder did not deep-copy scrub values/bounds")
	}
	applied := assertViewPatchRoundTrip(t, Box().WithID("life-box"), valid)
	if applied.Gestures.OnScrub == nil {
		t.Fatalf("ApplyViewPatch lost OnScrub gesture")
	}
	applied.Gestures.OnScrub.Values["seat"], applied.Gestures.OnScrub.TapHoldValues["seat"] = "patched", "patched"
	*applied.Gestures.OnScrub.MinValue, *applied.Gestures.OnScrub.MaxValue = 0, 100
	if valid.Gestures.OnScrub.Values["seat"] != "p1" || valid.Gestures.OnScrub.TapHoldValues["seat"] != "p1" ||
		*valid.Gestures.OnScrub.MinValue != -999 || *valid.Gestures.OnScrub.MaxValue != 9999 {
		t.Fatalf("cloneViewGestures did not deep-copy OnScrub fields")
	}

	badMin, badMax, lowMin, highMax, boundMin, boundMax := 50, 10, -1_000_000_001, 1_000_000_001, 10, 50
	runViewErrCases(t, actions, []viewErrCase{
		{"vector-only needs a11y", Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnScrub(ScrubAction{Action: "life"}), "accessibilityLabel"},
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
	})
}

func TestViewSwipeInstantScrubAndTapMultiplyValidation(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"open_card": noop, "cmd_damage": noop, "drop_token": noop}
	srcVals := map[string]string{"seat": "p1"}
	swiped := Box().WithID("seat-p1").OnSwipe(SwipeAction{Action: "open_card", Values: srcVals, Direction: "any", Touches: 2, Haptic: "light"})
	if err := validateViewTree(swiped, actions, nil); err != nil || !viewHasAction(swiped, "open_card") {
		t.Fatalf("valid onSwipe failed: %v", err)
	}
	srcVals["seat"] = "mutated"
	if swiped.Gestures.OnSwipe.Values["seat"] != "p1" {
		t.Fatalf("OnSwipe builder did not deep-copy Values")
	}
	if err := validateViewTree(Box().WithLocalState("revealed", LocalBool(false)).OnSwipe(SwipeAction{LocalMutation: &LocalMutation{Key: "revealed", Op: "toggle"}}), nil, nil); err != nil {
		t.Fatalf("local-only onSwipe rejected: %v", err)
	}

	minV := 0
	full := Box().WithID("combo").
		OnSwipe(SwipeAction{Action: "open_card", Values: map[string]string{"seat": "p1"}, Direction: "horizontal", Touches: 2}).
		OnScrub(ScrubAction{Action: "cmd_damage", InitialValue: 5, MinValue: &minV, InstantDrag: true}).
		Draggable("coin", DragTapMultiply(20), DragPreview("COIN", "#F59E0B"))
	if err := validateViewTree(full, actions, nil); err != nil {
		t.Fatalf("valid combo gestures rejected: %v", err)
	}
	applied := assertViewPatchRoundTrip(t, Box().WithID("combo"), full)
	if applied.Gestures.OnSwipe == nil || applied.Gestures.OnSwipe.Touches != 2 || applied.Gestures.OnSwipe.Direction != "horizontal" ||
		applied.Gestures.OnScrub == nil || !applied.Gestures.OnScrub.InstantDrag ||
		applied.Gestures.Draggable == nil || !applied.Gestures.Draggable.TapMultiply || applied.Gestures.Draggable.SwirlMax != 20 {
		t.Fatalf("ApplyViewPatch lost combo gestures: %+v", applied.Gestures)
	}

	tooManyValues := make(map[string]string, maxActionValueKeys+1)
	for i := 0; i <= maxActionValueKeys; i++ {
		tooManyValues["value"+strconv.Itoa(i)] = "1"
	}
	runViewErrCases(t, actions, []viewErrCase{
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
	})
}

func TestViewOnDrawValidation(t *testing.T) {
	actions := map[string]Handle{"cast_rune": func(context.Context, Request) (Result, error) { return Result{}, nil }}
	srcVals := map[string]string{"mode": "arcane"}
	pad := Box().WithID("rune-pad").OnDraw(DrawAction{
		Action: "cast_rune", Values: srcVals, StrokeColorHex: "#F59E0B", GlowColorHex: "#A855F7",
		StrokeWidth: 6.0, CommitDelayMs: 360, MinTouches: 5, Haptic: "medium",
	})
	if err := validateViewTree(pad, actions, nil); err != nil || !viewHasAction(pad, "cast_rune") {
		t.Fatalf("valid onDraw failed: %v", err)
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
	applied := assertViewPatchRoundTrip(t, Box().WithID("rune-pad"), pad)
	draw := applied.Gestures.OnDraw
	if draw == nil || draw.Action != "cast_rune" || draw.CommitDelayMs != 360 || draw.GlowColorHex != "#A855F7" || draw.MinTouches != 5 {
		t.Fatalf("ApplyViewPatch corrupted OnDraw: %+v", draw)
	}
	draw.Values["mode"] = "patched"
	if pad.Gestures.OnDraw.Values["mode"] != "arcane" {
		t.Fatalf("cloneViewGestures did not deep-copy OnDraw.Values")
	}

	runViewErrCases(t, actions, []viewErrCase{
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
	})
}

func TestViewOnMultiTapValidationAndPatch(t *testing.T) {
	noop := func(context.Context, Request) (Result, error) { return Result{}, nil }
	actions := map[string]Handle{"increment": noop, "decrement": noop}
	tile := Box(TextNode("Counter", nil)).WithID("counter-tile").WithGestures(ViewGestures{
		OnTap: &ViewAction{Action: "increment", Values: map[string]string{"delta": "1"}},
	}).OnMultiTap(MultiTapAction{
		Action: "decrement", Values: map[string]string{"delta": "-1"}, Touches: 2, Haptic: "light",
		FlashHex: "#FFFFFF30", AccessibilityLabel: "Decrease counter by 1",
	})
	if err := validateViewTree(tile, actions, nil); err != nil || !viewHasAction(tile, "decrement") {
		t.Fatalf("valid OnMultiTap failed: %v", err)
	}
	applied := assertViewPatchRoundTrip(t, Box(TextNode("Counter", nil)).WithID("counter-tile"), tile)
	mt := applied.Gestures.OnMultiTap
	if mt == nil || mt.Action != "decrement" || mt.Touches != 2 || mt.FlashHex != "#FFFFFF30" || mt.AccessibilityLabel != "Decrease counter by 1" {
		t.Fatalf("ApplyViewPatch corrupted OnMultiTap: %+v", mt)
	}
	mt.Values["delta"] = "patched"
	if tile.Gestures.OnMultiTap.Values["delta"] != "-1" {
		t.Fatalf("cloneViewGestures did not deep-copy OnMultiTap.Values")
	}

	srcValues := map[string]string{"delta": "-1"}
	src := MultiTapAction{Values: srcValues, LocalMutation: &LocalMutation{Key: "n", Op: "decrement", Number: 1}}
	built := Box(TextNode("Tile", nil)).OnMultiTap(src)
	srcValues["delta"], src.LocalMutation.Number = "aliased", 9
	if got := built.Gestures.OnMultiTap; got.Values["delta"] != "-1" || got.LocalMutation.Number != 1 {
		t.Fatalf("View.OnMultiTap aliased its argument: %+v", got)
	}
	cloned := cloneViewGestures(*built.Gestures)
	cloned.OnMultiTap.LocalMutation.Number = 7
	if built.Gestures.OnMultiTap.LocalMutation.Number != 1 {
		t.Fatalf("cloneViewGestures did not deep-copy OnMultiTap.LocalMutation")
	}

	for _, valid := range []View{
		Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 4}),
		Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{Action: "decrement"}),
		VStack(0, Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{LocalMutation: &LocalMutation{Key: "n", Op: "decrement", Number: 1}})).WithLocalState("n", LocalNumber(0)),
	} {
		if err := validateViewTree(valid, actions, nil); err != nil {
			t.Fatalf("valid OnMultiTap rejected: %v", err)
		}
	}

	runViewErrCases(t, actions, []viewErrCase{
		{"undeclared local key", VStack(0, Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{LocalMutation: &LocalMutation{Key: "undeclared", Op: "increment"}})).WithLocalState("n", LocalNumber(0)), "undeclared local-state key"},
		{"unknown local op", VStack(0, Box(TextNode("Tile", nil)).OnMultiTap(MultiTapAction{LocalMutation: &LocalMutation{Key: "n", Op: "explode"}})).WithLocalState("n", LocalNumber(0)), "localMutation on \"n\""},
		{"undeclared action", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "missing", Touches: 2}), "undeclared onMultiTap action"},
		{"empty action", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Touches: 2}), "undeclared onMultiTap action"},
		{"touches 1 rejected", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 1}), "invalid onMultiTap touches"},
		{"touches 5 rejected", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Touches: 5}), "invalid onMultiTap touches"},
		{"bad values key", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Values: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"bad flash color", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", FlashHex: "red"}), "invalid onMultiTap flash color"},
		{"bad haptic", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", Haptic: "buzz"}), "unsupported haptic"},
		{"oversized a11y label", Box(TextNode("x", nil)).OnMultiTap(MultiTapAction{Action: "decrement", AccessibilityLabel: strings.Repeat("a", 121)}), "onMultiTap accessibilityLabel too long"},
		{"vector-only needs a11y", Box(VectorNode("M0 0 L24 24", "#FFFFFF", 1, 24)).OnMultiTap(MultiTapAction{Action: "decrement"}), "accessibilityLabel"},
	})
}

func TestLiveActivityValidationAndWire(t *testing.T) {
	valid := &LiveActivity{
		ID:             "chat-unread",
		Title:          "Leah Brooks",
		Subtitle:       "#launch",
		Body:           "Shipped the prototype build.",
		Badge:          "2",
		LeadingIcon:    "bars",
		LeadingTintHex: "#FFFFFF",
		TrailingIcon:   "message",
		AccentHex:      "#34D399",
		Route:          "/chat/3",
		AlertRevision:  "msg-42",
		Actions: []LiveActivityAction{
			{ID: "reply", Label: "Reply", Icon: "message", Route: "/chat/3?reply=1", Style: "primary"},
			{ID: "mute", Label: "Mute", Icon: "pause", Route: "/chat/3?mute=1", Style: "destructive"},
		},
	}
	scr := Screen{Route: "/home", Title: "Home", Text: "Hi", LiveActivity: valid}
	if err := validateScreen(scr, nil); err != nil {
		t.Fatalf("valid LiveActivity rejected: %v", err)
	}
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	var back LiveActivity
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, *valid) {
		t.Fatalf("round-trip mismatch: %+v err=%v", back, err)
	}
	cases := []struct {
		name string
		la   LiveActivity
		want string
	}{
		{"bad id", LiveActivity{ID: "bad id", Title: "Hi"}, "invalid liveActivity id"},
		{"blank title", LiveActivity{ID: "a", Title: "   "}, "invalid liveActivity title"},
		{"bad color", LiveActivity{ID: "a", Title: "Hi", AccentHex: "green"}, "invalid liveActivity color"},
		{"bad icon", LiveActivity{ID: "a", Title: "Hi", TrailingIcon: "rocket"}, "invalid liveActivity trailingIcon"},
		{"bad route", LiveActivity{ID: "a", Title: "Hi", Route: "https://example.com"}, "invalid liveActivity route"},
		{"bad alert rev", LiveActivity{ID: "a", Title: "Hi", AlertRevision: "bad rev"}, "invalid liveActivity alertRevision"},
		{"too many actions", LiveActivity{ID: "a", Title: "Hi", Actions: make([]LiveActivityAction, 3)}, "at most 2 actions"},
		{"dup action id", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{{ID: "x", Label: "One", Route: "/a"}, {ID: "x", Label: "Two", Route: "/b"}}}, "liveActivity action id"},
		{"blank action label", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{{ID: "x", Label: " ", Route: "/a"}}}, "liveActivity action label"},
		{"bad action icon", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{{ID: "x", Label: "Go", Icon: "rocket", Route: "/a"}}}, "liveActivity action icon"},
		{"bad action route", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{{ID: "x", Label: "Go", Route: "https://example.com"}}}, "liveActivity action route"},
		{"bad action style", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{{ID: "x", Label: "Go", Route: "/a", Style: "ghost"}}}, "liveActivity action style"},
		{"combined actions exceed 4 KB", LiveActivity{ID: "a", Title: "Hi", Actions: []LiveActivityAction{
			{ID: "x", Label: "One", Route: "/" + strings.Repeat("a", 2000)},
			{ID: "y", Label: "Two", Route: "/" + strings.Repeat("b", 2000)},
		}}, "liveActivity payload exceeds"},
		{"slash escaping exceeds 4 KB", LiveActivity{ID: "a", Title: "Hi", Route: strings.Repeat("/a", 900), Actions: []LiveActivityAction{
			{ID: "x", Label: "One", Route: strings.Repeat("/b", 400)},
		}}, "liveActivity payload exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			la := tc.la
			err := validateScreen(Screen{Route: "/home", Title: "Home", Text: "Hi", LiveActivity: &la}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestScreenLocalizationValidationAndWire(t *testing.T) {
	valid := &ScreenLocalization{
		Locale:    "es-MX",
		Direction: "ltr",
		Strings: map[string]string{
			ChromeStringBack:           "Atrás",
			ChromeStringCancel:         "Cancelar",
			ChromeStringDone:           "Listo",
			ChromeStringRequiredSuffix: " (obligatorio)",
		},
	}
	if err := validateScreen(Screen{Route: "/home", Title: "Inicio", Text: "Hola", Localization: valid}, nil); err != nil {
		t.Fatalf("valid ScreenLocalization rejected: %v", err)
	}
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	var back ScreenLocalization
	if err := json.Unmarshal(raw, &back); err != nil || back.Locale != valid.Locale || back.Direction != valid.Direction || back.Strings[ChromeStringBack] != "Atrás" {
		t.Fatalf("round-trip mismatch: %+v err=%v", back, err)
	}
	tooMany := make(map[string]string, 65)
	for i := range 65 {
		tooMany["k_"+strconv.Itoa(i)] = "v"
	}
	cases := []struct {
		name string
		loc  ScreenLocalization
		want string
	}{
		{"bad locale", ScreenLocalization{Locale: "es MX"}, "invalid localization locale"},
		{"bad dir", ScreenLocalization{Direction: "up"}, "invalid localization direction"},
		{"bad key", ScreenLocalization{Strings: map[string]string{"BadKey": "x"}}, "invalid localization key"},
		{"control value", ScreenLocalization{Strings: map[string]string{"back": "a\nb"}}, "invalid localization value"},
		{"too many strings", ScreenLocalization{Strings: tooMany}, "too many localization strings"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loc := tc.loc
			err := validateScreen(Screen{Route: "/home", Title: "Home", Text: "Hi", Localization: &loc}, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestTabBadgeValidationAndWire(t *testing.T) {
	tabs := []Tab{
		{ID: "home", Label: "Home", Route: "/home", Badge: "3", BadgeColor: "#6366F1"},
		{ID: "chat", Label: "Chat", Route: "/chat", Badge: "•"},
	}
	app, err := New("/home",
		Route{Path: "/home", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Home", Text: "Hi", Tabs: tabs, ActiveTab: "home"}, nil
		}},
		Route{Path: "/chat", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Chat", Text: "Hi"}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	scr, err := app.Render(context.Background(), "/home", nil)
	if err != nil {
		t.Fatalf("valid tab badge rejected: %v", err)
	}
	raw, err := json.Marshal(scr.Tabs[0])
	if err != nil {
		t.Fatal(err)
	}
	var back Tab
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, tabs[0]) {
		t.Fatalf("round-trip mismatch: %+v err=%v", back, err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(context.Background(), Command{Version: 1, Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityShare: SupportFallback}}})
	if hello.Error != nil {
		t.Fatalf("hello failed: %v", hello.Error)
	}
	opened := rt.Handle(context.Background(), Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/home"})
	if opened.Error != nil {
		t.Fatalf("open failed: %v", opened.Error)
	}
	media := rt.Handle(context.Background(), Command{Version: 1, Kind: "render-media", Connection: hello.Connection, Instance: opened.Instance})
	if media.Error != nil || media.Screen == nil || len(media.Screen.Tabs) != 2 || media.Screen.Tabs[0].Badge != "3" {
		t.Fatalf("render-media missing tab metadata: %+v", media)
	}
	for _, tc := range []struct {
		name string
		tab  Tab
		want string
	}{
		{"too long badge", Tab{ID: "home", Label: "Home", Route: "/home", Badge: "12345678901234567"}, "invalid tab badge"},
		{"control badge", Tab{ID: "home", Label: "Home", Route: "/home", Badge: "1\n2"}, "invalid tab badge"},
		{"bad color", Tab{ID: "home", Label: "Home", Route: "/home", Badge: "3", BadgeColor: "red"}, "invalid tab badgeColor"},
		{"all sheet tabs", Tab{ID: "home", Label: "Home", Route: "/home", Sheet: true}, "at least one tab must not be a sheet"},
		{"sheet and items", Tab{ID: "home", Label: "Home", Route: "/home", Sheet: true, Items: []TabItem{{ID: "chat", Label: "Chat", Route: "/chat"}}}, "cannot combine sheet and items"},
		{"bad item route", Tab{ID: "home", Label: "Home", Route: "/home", Items: []TabItem{{ID: "x", Label: "X", Route: "/missing"}}}, "invalid tab item destination"},
		{"duplicate item", Tab{ID: "home", Label: "Home", Route: "/home", Items: []TabItem{{ID: "c", Label: "Chat", Route: "/chat"}, {ID: "c", Label: "Chat 2", Route: "/chat"}}}, "invalid or duplicate tab item"},
		{"bad item badge", Tab{ID: "home", Label: "Home", Route: "/home", Items: []TabItem{{ID: "c", Label: "Chat", Route: "/chat", Badge: "1\n2"}}}, "invalid tab item badge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := app.validateTabs(Screen{Tabs: []Tab{tc.tab}, ActiveTab: "home"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	moreTabs := []Tab{
		{ID: "home", Label: "Home", Route: "/home"},
		{ID: "chat", Label: "More", Route: "/chat", Sheet: true, Badge: "5"},
	}
	if err := app.validateTabs(Screen{Tabs: moreTabs, ActiveTab: "home"}); err != nil {
		t.Fatalf("validateTabs with sheet tab failed: %v", err)
	}
	menuTabs := []Tab{
		{ID: "home", Label: "Home", Route: "/home"},
		{ID: "more", Label: "More", Route: "/chat", Badge: "5", Items: []TabItem{
			{ID: "chat", Label: "Chat", Route: "/chat?tab=more", Badge: "5"},
		}},
	}
	if err := app.validateTabs(Screen{Tabs: menuTabs, ActiveTab: "home"}); err != nil {
		t.Fatalf("validateTabs with menu items failed: %v", err)
	}
}
