package nativeui

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const testPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func primitiveActions() map[string]Handle {
	ok := func(context.Context, Request) (Result, error) { return Result{}, nil }
	return map[string]Handle{"submit": ok, "change": ok, "set": ok, "pick": ok, "close": ok, "inner": ok}
}

func samplePickerOptions() []ViewPickerOption {
	return []ViewPickerOption{{Value: "day", Label: "Day"}, {Value: "week", Label: "Week"}, {Value: "month", Label: "Month"}}
}

func TestViewPrimitivesValidate(t *testing.T) {
	actions := primitiveActions()
	input := TextInputNode("Name", "Ada", "Your name", "submit", map[string]string{"field": "name"})
	input.ChangeAction = "change"
	input.Keyboard = "email"
	input.MaxLength = 64
	root := VStack(8,
		ImageNode(testPNG, "cover", "Avatar").WithStyle(ViewStyle{AspectRatio: 1, ClipShape: "circle", WidthFraction: 0.5}),
		ImageNode("asset:hero_banner.png", "", ""),
		ImageNode("https://images.example.com/a.jpg?w=200", "fill", "Banner"),
		input,
		SliderNode("Volume", 0.5, 0, 1, 0.1, "set", nil),
		PickerNode("Range", samplePickerOptions(), "week", "segmented", "pick", nil),
		PickerNode("Range", samplePickerOptions(), "", "menu", "pick", nil),
		GridNode(3, 8, TextNode("a", nil), TextNode("b", nil)),
		AdaptiveGridNode(120, 8, TextNode("c", nil)),
		OverlayNode(true, "center", "close", ButtonNode("OK", "inner", nil)).WithStyle(ViewStyle{HeightFraction: 0.4}),
	)
	if err := validateViewTree(root, actions, nil); err != nil {
		t.Fatalf("valid primitives rejected: %v", err)
	}

	values := map[string]string{"bad key": "v"}
	tests := []struct {
		name string
		view View
		want string
	}{
		{"image children", View{Kind: ViewImage, Children: []View{TextNode("x", nil)}}, "cannot have children"},
		{"image scheme", ImageNode("http://example.com/a.png", "", ""), "image source"},
		{"image svg data", ImageNode("data:image/svg+xml;base64,PHN2Zz4=", "", ""), "image source"},
		{"image bad base64", ImageNode("data:image/png;base64,abc$", "", ""), "image source"},
		{"image data size", ImageNode("data:image/png;base64,"+strings.Repeat("A", maxImageDataBytes), "", ""), "image source"},
		{"image asset path", ImageNode("asset:../secret", "", ""), "image source"},
		{"image asset slash", ImageNode("asset:dir/a.png", "", ""), "image source"},
		{"image url credentials", ImageNode("https://user:pw@example.com/a.png", "", ""), "image source"},
		{"image url space", ImageNode("https://example.com/a b.png", "", ""), "image source"},
		{"image url length", ImageNode("https://example.com/"+strings.Repeat("a", maxImageURLBytes), "", ""), "image source"},
		{"image content mode", ImageNode(testPNG, "stretch", ""), "contentMode"},
		{"image placeholder", View{Kind: ViewImage, PlaceholderHex: "red"}, "placeholderHex"},
		{"input undeclared submit", TextInputNode("Name", "", "", "other", nil), "undeclared view text-input action"},
		{"input undeclared change", View{Kind: ViewTextInput, ChangeAction: "other"}, "undeclared view text-input changeAction"},
		{"input max length", View{Kind: ViewTextInput, MaxLength: maxTextInputBytes + 1}, "maxLength"},
		{"input over max length", View{Kind: ViewTextInput, Value: "abcdef", MaxLength: 3}, "exceeds maxLength"},
		{"input newline", View{Kind: ViewTextInput, Value: "a\nb"}, "invalid text-input value"},
		{"input secure multiline", View{Kind: ViewTextInput, Secure: true, Multiline: true}, "secure text-input"},
		{"input keyboard", View{Kind: ViewTextInput, Keyboard: "emoji"}, "keyboard"},
		{"input values", View{Kind: ViewTextInput, Action: "submit", Values: values}, "action value key"},
		{"slider max", SliderNode("V", 0, 1, 1, 0, "set", nil), "max must exceed min"},
		{"slider step", SliderNode("V", 0, 0, 1, 2, "set", nil), "step"},
		{"slider negative step", SliderNode("V", 0, 0, 1, -1, "set", nil), "step"},
		{"slider value", SliderNode("V", 2, 0, 1, 0, "set", nil), "within min..max"},
		{"slider finite", View{Kind: ViewSlider, Max: 2e9}, "finite"},
		{"slider undeclared", SliderNode("V", 0, 0, 1, 0, "other", nil), "undeclared view slider action"},
		{"picker empty", PickerNode("P", nil, "", "", "pick", nil), "options"},
		{"picker duplicate", PickerNode("P", []ViewPickerOption{{"a", "A"}, {"a", "B"}}, "", "", "pick", nil), "duplicate"},
		{"picker blank label", PickerNode("P", []ViewPickerOption{{"a", " "}}, "", "", "pick", nil), "plain label"},
		{"picker selected", PickerNode("P", samplePickerOptions(), "year", "", "pick", nil), "not an option"},
		{"picker style", PickerNode("P", samplePickerOptions(), "", "wheel", "pick", nil), "pickerStyle"},
		{"picker undeclared", PickerNode("P", samplePickerOptions(), "", "", "other", nil), "undeclared view picker action"},
		{"grid empty", View{Kind: ViewGrid}, "columns or minItemWidth"},
		{"grid columns", GridNode(13, 0), "columns"},
		{"grid min width", AdaptiveGridNode(-1, 0), "minItemWidth"},
		{"grid column spacing", View{Kind: ViewGrid, Columns: 2, ColumnSpacing: 300}, "columnSpacing"},
		{"grid fields elsewhere", View{Kind: ViewVStack, Columns: 2}, "grid-only"},
		{"overlay style", OverlayNode(true, "drawer", ""), "overlayStyle"},
		{"overlay backdrop", View{Kind: ViewOverlay, BackdropHex: "black"}, "backdropHex"},
		{"overlay dismiss", OverlayNode(true, "", "other"), "dismissAction"},
		{"aspect ratio", Box().WithStyle(ViewStyle{AspectRatio: -1}), "aspectRatio"},
		{"width fraction", Box().WithStyle(ViewStyle{WidthFraction: 1.5}), "widthFraction"},
		{"height fraction", Box().WithStyle(ViewStyle{HeightFraction: -0.1}), "heightFraction"},
		{"clip shape", Box().WithStyle(ViewStyle{ClipShape: "star"}), "clipShape"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateViewTree(tc.view, actions, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateViewTree error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestViewPrimitiveActionsAreAuthorized(t *testing.T) {
	input := TextInputNode("Name", "", "", "submit", nil)
	input.ChangeAction = "change"
	open := OverlayNode(true, "sheet", "close", ButtonNode("OK", "inner", nil))
	root := VStack(0, input, SliderNode("V", 0, 0, 1, 0, "set", nil),
		PickerNode("P", samplePickerOptions(), "", "", "pick", nil), open)
	for _, action := range []string{"submit", "change", "set", "pick", "close", "inner"} {
		if !viewHasAction(root, action) {
			t.Errorf("viewHasAction(%q) = false", action)
		}
	}
	closed := OverlayNode(false, "sheet", "close", ButtonNode("OK", "inner", nil))
	if viewHasAction(closed, "close") || viewHasAction(closed, "inner") {
		t.Fatal("a closed overlay authorized its dismissal or content actions")
	}
	disabled := input
	disabled.Disabled = true
	if viewHasAction(disabled, "submit") || viewHasAction(disabled, "change") {
		t.Fatal("a disabled text-input authorized its actions")
	}
}

func TestViewPrimitiveDispatchMergesValue(t *testing.T) {
	var got map[string]string
	input := TextInputNode("Name", "", "", "submit", map[string]string{"field": "name"})
	app, err := New("/test", Route{
		Path: "/test",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Form", View: &input}, nil
		},
		Actions: map[string]Handle{"submit": func(_ context.Context, r Request) (Result, error) {
			got = r.Values
			return Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Render(t.Context(), "/test", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(t.Context(), "/test", "submit", map[string]string{"field": "name", "value": "Ada"}); err != nil {
		t.Fatal(err)
	}
	if got["value"] != "Ada" || got["field"] != "name" {
		t.Fatalf("dispatched values = %v", got)
	}
}

func TestViewPrimitivePatchOpsRoundTrip(t *testing.T) {
	before := VStack(8,
		ImageNode(testPNG, "cover", "Avatar").WithID("img"),
		TextInputNode("Name", "Ada", "Name", "submit", nil).WithID("name"),
		SliderNode("Volume", 0.2, 0, 1, 0.1, "set", nil).WithID("vol"),
		PickerNode("Range", samplePickerOptions(), "day", "segmented", "pick", nil).WithID("range"),
		OverlayNode(false, "sheet", "close", TextNode("Hello", nil)).WithID("sheet"),
		GridNode(2, 8, TextNode("a", nil)).WithID("grid"),
	).WithID("root")
	after := VStack(8,
		ImageNode("asset:photo", "contain", "Avatar").WithID("img"),
		View{Kind: ViewTextInput, ID: "name", Label: "Name", Value: "Grace", Placeholder: "Full name", Action: "submit", ChangeAction: "change", Keyboard: "email", MaxLength: 40},
		SliderNode("Volume", 4, 0, 10, 1, "set", nil).WithID("vol"),
		PickerNode("Range", samplePickerOptions()[:2], "week", "segmented", "pick", nil).WithID("range"),
		OverlayNode(true, "sheet", "close", TextNode("Hello", nil)).WithID("sheet"),
		GridNode(2, 8, TextNode("b", nil)).WithID("grid"),
	).WithID("root")
	after.Children[4].BackdropHex = "#00000099"

	patch, changed := DiffView(&before, &after)
	if !changed || patch == nil {
		t.Fatal("expected a patch")
	}
	ops := map[string]ViewPatchOp{}
	for _, op := range patch.Ops {
		if op.Op == "replace" {
			t.Fatalf("in-place primitive change produced a replace: %+v", op)
		}
		ops[op.Op] = op
	}
	for _, name := range []string{"set-image", "set-value", "set-slider", "set-picker", "set-open"} {
		if _, ok := ops[name]; !ok {
			t.Errorf("patch has no %s op: %+v", name, patch.Ops)
		}
	}
	if op := ops["set-open"]; op.Open == nil || !*op.Open || op.BackdropHex != "#00000099" {
		t.Fatalf("set-open op = %+v", op)
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ViewPatch
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	applied, err := ApplyViewPatch(&before, &decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*applied, after) {
		t.Fatalf("applied patch mismatch\n got %+v\nwant %+v", *applied, after)
	}
	// Closing again emits set-open false, which must survive JSON.
	closed := cloneView(after)
	closed.Children[4].Open = false
	patch, _ = DiffView(&after, &closed)
	if patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "set-open" {
		t.Fatalf("closing patch = %+v", patch)
	}
	raw, _ = json.Marshal(patch)
	if !strings.Contains(string(raw), `"open":false`) {
		t.Fatalf("set-open false lost its value: %s", raw)
	}
	if _, err := ApplyViewPatch(&after, &ViewPatch{Ops: []ViewPatchOp{{Op: "set-open", Path: []int{4}}}}); err == nil {
		t.Fatal("set-open without a value was accepted")
	}
}

func TestViewPrimitiveStructuralChangesReplace(t *testing.T) {
	cases := []struct {
		name        string
		before, now View
	}{
		{"multiline", View{Kind: ViewTextInput, ID: "n"}, View{Kind: ViewTextInput, ID: "n", Multiline: true}},
		{"picker style", PickerNode("P", samplePickerOptions(), "", "segmented", "", nil).WithID("p"), PickerNode("P", samplePickerOptions(), "", "menu", "", nil).WithID("p")},
		{"grid columns", GridNode(2, 0).WithID("g"), GridNode(3, 0).WithID("g")},
		{"overlay style", OverlayNode(true, "sheet", "").WithID("o"), OverlayNode(true, "center", "").WithID("o")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			patch, changed := DiffView(&tc.before, &tc.now)
			if !changed || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "replace" {
				t.Fatalf("patch = %+v", patch)
			}
		})
	}
}
