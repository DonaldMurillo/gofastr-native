package nativeui

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func localActions() map[string]Handle {
	ok := func(context.Context, Request) (Result, error) { return Result{}, nil }
	return map[string]Handle{"like": ok, "close": ok, "rolled": ok, "save": ok}
}

func floatPtr(v float64) *float64 { return &v }

// localSample is a screen with an optimistic counter, a local toggle, a
// sheet opened from local state, tabs with an active style and a die whose
// sequence reveals its face when it ends.
func localSample() View {
	counter := ButtonNode("+1", "like", nil).WithID("plus").
		WithLocalMutation(LocalMutation{Key: "likes", Op: "increment"})
	label := View{Kind: ViewText, ID: "count", Bindings: &ViewBindings{TextTemplate: "{{likes}} likes, open {{open}}"}}
	toggle := SwitchNode("Wi-Fi", false, "", nil).WithID("wifi").
		WithLocalMutation(LocalMutation{Key: "wifi", Op: "set"}).
		WithBindings(ViewBindings{CheckedKey: "wifi"})
	details := TextNode("Details", nil).WithID("details").
		WithBindings(ViewBindings{Visible: &LocalCondition{Key: "wifi", Op: "truthy"}})
	opener := ButtonNode("Open", "", nil).WithID("opener").
		WithLocalMutation(LocalMutation{Key: "open", Op: "set", Bool: true})
	sheet := OverlayNode(false, "sheet", "", ButtonNode("Done", "close", nil).WithID("done")).WithID("sheet").
		WithBindings(ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &LocalMutation{Key: "open", Op: "set"}
	tabs := PickerNode("Tab", []ViewPickerOption{{"a", "A"}, {"b", "B"}}, "a", "", "", nil).WithID("tabs").
		WithLocalMutation(LocalMutation{Key: "tab", Op: "set"}).
		WithBindings(ViewBindings{SelectedKey: "tab"})
	chip := BadgeNode("B", nil, nil).WithID("chip").WithBindings(ViewBindings{
		ActiveWhen:       &LocalCondition{Key: "tab", Op: "eq", String: "b"},
		ActiveStyle:      &ViewStyle{Background: Solid("#336699"), Opacity: floatPtr(0.5)},
		ActiveTypography: &TextStyle{Weight: "bold"},
	})
	die := Box(TextNode("?", nil).WithID("face").WithBindings(ViewBindings{
		Visible: &LocalCondition{Key: "revealed", Op: "falsy"},
	})).WithID("die").WithAnimation(ViewAnimation{
		Sequence: []ViewAnimationStep{
			{Kind: "spin", DurationMs: 400, RotationDeg: 720},
			{Kind: "spring", DurationMs: 300, Scale: 1.2, Damping: 0.5},
			{Kind: "flip-y", DurationMs: 200, RotationDeg: 90, OnComplete: &LocalMutation{Key: "revealed", Op: "set", Bool: true}},
		},
		OnCompleteAction: "rolled",
		OnCompleteValues: map[string]string{"die": "1"},
		TriggerKey:       "rolls",
	})
	roll := ButtonNode("Roll", "", nil).WithID("roll").WithLocalMutation(LocalMutation{Key: "rolls", Op: "increment"})
	return VStack(8, counter, label, toggle, details, opener, sheet, tabs, chip, die, roll).WithID("root").
		WithLocalState("likes", LocalStateVar{Type: "number", Number: 5, Reconcile: "server", Min: floatPtr(0), Max: floatPtr(7)}).
		WithLocalState("wifi", LocalBool(false)).
		WithLocalState("open", LocalBool(false)).
		WithLocalState("tab", LocalString("a")).
		WithLocalState("revealed", LocalBool(false)).
		WithLocalState("rolls", LocalNumber(0))
}

func TestViewLocalStateValidates(t *testing.T) {
	actions := localActions()
	if err := validateViewTree(localSample(), actions, nil); err != nil {
		t.Fatalf("valid local-state tree rejected: %v", err)
	}
	tap := Box(TextNode("x", nil)).WithGestures(ViewGestures{
		OnTap:  &ViewAction{LocalMutation: &LocalMutation{Key: "n", Op: "decrement", Number: 2}},
		OnHold: &HoldAction{RepeatMs: 100, LocalMutation: &LocalMutation{Key: "n", Op: "increment"}},
	})
	scoped := VStack(0, tap, ButtonNode("Cycle", "", nil).WithLocalMutation(LocalMutation{Key: "mode", Op: "cycle", Cycle: []string{"a", "b", "c"}})).
		WithLocalState("n", LocalNumber(0)).WithLocalState("mode", LocalString("a"))
	if err := validateViewTree(scoped, actions, nil); err != nil {
		t.Fatalf("local-only gestures rejected: %v", err)
	}
	// A node's own LocalState is in scope for its own bindings; an inner
	// declaration of the same key shadows the outer one.
	shadow := VStack(0,
		Box(View{Kind: ViewText, Bindings: &ViewBindings{TextTemplate: "{{k}}"}}).WithLocalState("k", LocalNumber(1)),
	).WithLocalState("k", LocalString("outer"))
	if err := validateViewTree(shadow, actions, nil); err != nil {
		t.Fatalf("shadowed key rejected: %v", err)
	}
	self := SwitchNode("On", false, "", nil).WithLocalState("on", LocalBool(true)).WithBindings(ViewBindings{CheckedKey: "on"})
	if err := validateViewTree(VStack(0, self), actions, nil); err != nil {
		t.Fatalf("self-scoped binding rejected: %v", err)
	}

	scope := func(children ...View) View {
		return VStack(0, children...).
			WithLocalState("b", LocalBool(false)).
			WithLocalState("n", LocalNumber(1)).
			WithLocalState("s", LocalString("x"))
	}
	text := func(b ViewBindings) View { return View{Kind: ViewText, Text: "t", Bindings: &b} }
	seq := func(steps ...ViewAnimationStep) View {
		return Box().WithAnimation(ViewAnimation{Sequence: steps})
	}
	tests := []struct {
		name string
		view View
		want string
	}{
		{"too many keys", func() View {
			v := VStack(0)
			for i := range maxLocalStateKeys + 1 {
				v = v.WithLocalState("k"+strings.Repeat("x", i), LocalBool(false))
			}
			return v
		}(), "more than 32 keys"},
		{"bad key", VStack(0).WithLocalState("bad key", LocalBool(false)), "invalid local-state key"},
		{"bad type", VStack(0).WithLocalState("k", LocalStateVar{Type: "int"}), "unsupported type"},
		{"bool with number", VStack(0).WithLocalState("k", LocalStateVar{Type: "bool", Number: 1}), "bool takes only bool"},
		{"infinite number", VStack(0).WithLocalState("k", LocalNumber(2e9)), "within ±1e9"},
		{"control string", VStack(0).WithLocalState("k", LocalString("a\nb")), "plain text"},
		{"reconcile", VStack(0).WithLocalState("k", LocalStateVar{Type: "bool", Reconcile: "client"}), "reconcile"},
		{"min on bool", VStack(0).WithLocalState("k", LocalStateVar{Type: "bool", Min: floatPtr(0)}), "not a number"},
		{"max below min", VStack(0).WithLocalState("k", LocalStateVar{Type: "number", Min: floatPtr(2), Max: floatPtr(1), Number: 2}), "below min"},
		{"outside clamp", VStack(0).WithLocalState("k", LocalStateVar{Type: "number", Number: 9, Max: floatPtr(5)}), "outside min..max"},
		{"undeclared mutation", ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "missing", Op: "toggle"}), "undeclared local-state key"},
		{"out of scope", VStack(0, Box().WithLocalState("inner", LocalBool(false)),
			ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "inner", Op: "toggle"})), "undeclared local-state key"},
		{"toggle number", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "toggle"})), "toggle needs a bool"},
		{"set wrong type", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "b", Op: "set", String: "y"})), "bool takes only bool"},
		{"increment string", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "increment"})), "needs a number key"},
		{"negative step", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "increment", Number: -1})), "step must be"},
		{"short cycle", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "cycle", Cycle: []string{"a"}})), "2..16"},
		{"cycle on set", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "set", Cycle: []string{"a", "b"}})), "need op cycle"},
		{"unknown op", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "double"})), "unsupported op"},
		{"switch writes bool", scope(SwitchNode("x", false, "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "set"})), "writes a bool"},
		{"switch toggle", scope(SwitchNode("x", false, "", nil).WithLocalMutation(LocalMutation{Key: "b", Op: "toggle"})), "op set and no value"},
		{"slider set value", scope(SliderNode("x", 0, 0, 1, 0, "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "set", Number: 1})), "op set and no value"},
		{"text mutation", scope(View{Kind: ViewText, Text: "x", LocalMutation: &LocalMutation{Key: "b", Op: "toggle"}}), "localMutation is for buttons"},
		{"dismiss on box", scope(View{Kind: ViewBox, DismissLocalMutation: &LocalMutation{Key: "b", Op: "toggle"}}), "overlay-only"},
		{"tap without either", Box().WithGestures(ViewGestures{OnTap: &ViewAction{}}), "undeclared onTap action"},
		{"hold without either", Box().WithGestures(ViewGestures{OnHold: &HoldAction{}}), "undeclared onHold action"},
		{"tap bad mutation", scope(Box().WithGestures(ViewGestures{OnTap: &ViewAction{LocalMutation: &LocalMutation{Key: "z", Op: "toggle"}}})), "undeclared local-state key"},
		{"root visible", scope().WithBindings(ViewBindings{Visible: &LocalCondition{Key: "b", Op: "truthy"}}), "root view cannot bind visible"},
		{"visible op", scope(text(ViewBindings{Visible: &LocalCondition{Key: "b", Op: "is"}})), "unsupported visible op"},
		{"truthy value", scope(text(ViewBindings{Visible: &LocalCondition{Key: "b", Op: "truthy", Bool: true}})), "takes no value"},
		{"gt on string", scope(text(ViewBindings{Visible: &LocalCondition{Key: "s", Op: "gt"}})), "needs a number key"},
		{"eq wrong type", scope(text(ViewBindings{Visible: &LocalCondition{Key: "n", Op: "eq", String: "1"}})), "number takes only number"},
		{"template key", scope(text(ViewBindings{TextTemplate: "{{nope}}"})), "undeclared local-state key"},
		{"template token", scope(text(ViewBindings{TextTemplate: "{{n} x"})), "malformed"},
		{"template size", scope(text(ViewBindings{TextTemplate: strings.Repeat("a", maxTextTemplateBytes+1)})), "at most 512 bytes"},
		{"template kind", scope(Box().WithBindings(ViewBindings{TextTemplate: "{{n}}"})), "textTemplate is for"},
		{"checked kind", scope(text(ViewBindings{CheckedKey: "b"})), "checkedKey is switch-only"},
		{"checked type", scope(SwitchNode("x", false, "", nil).WithBindings(ViewBindings{CheckedKey: "n"})), "must be a bool key"},
		{"selected type", scope(PickerNode("x", []ViewPickerOption{{"a", "A"}}, "", "", "", nil).WithBindings(ViewBindings{SelectedKey: "b"})), "must be a string key"},
		{"open kind", scope(text(ViewBindings{OpenKey: "b"})), "openKey is overlay-only"},
		{"active without when", scope(text(ViewBindings{ActiveStyle: &ViewStyle{}})), "need activeWhen"},
		{"when without active", scope(text(ViewBindings{ActiveWhen: &LocalCondition{Key: "b", Op: "truthy"}})), "needs activeStyle"},
		{"active style", scope(text(ViewBindings{ActiveWhen: &LocalCondition{Key: "b", Op: "truthy"}, ActiveStyle: &ViewStyle{Blur: "fog"}})), "blur"},
		{"sequence kind", Box().WithAnimation(ViewAnimation{Kind: "spin", Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "kind \"\" or \"sequence\""},
		{"empty sequence", Box().WithAnimation(ViewAnimation{Kind: "sequence"}), "1..16 steps"},
		{"long sequence", Box().WithAnimation(ViewAnimation{Sequence: make([]ViewAnimationStep, maxAnimationSteps+1)}), "1..16 steps"},
		{"sequence repeat", Box().WithAnimation(ViewAnimation{RepeatCount: 2, Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "does not repeat"},
		{"step kind", seq(ViewAnimationStep{Kind: "bounce"}), "unsupported kind"},
		{"step duration", seq(ViewAnimationStep{Kind: "linear", DurationMs: 10001}), "0..10000"},
		{"step damping", seq(ViewAnimationStep{Kind: "linear", Damping: 0.5}), "damping is for springs"},
		{"step opacity", seq(ViewAnimationStep{Kind: "linear", Opacity: floatPtr(2)}), "opacity must be"},
		{"spin moves", seq(ViewAnimationStep{Kind: "spin", OffsetX: 4}), "spin sets only rotationDeg"},
		{"pulse turns", seq(ViewAnimationStep{Kind: "pulse", RotationDeg: 4}), "pulse sets only scale"},
		{"fade scales", seq(ViewAnimationStep{Kind: "fade-out", Scale: 2}), "fade-out sets only opacity"},
		{"rotation", seq(ViewAnimationStep{Kind: "spin", RotationDeg: 4000}), "-3600..3600"},
		{"single onComplete", Box().WithAnimation(ViewAnimation{Kind: "spin", TriggerKey: "b"}), "need an animation sequence"},
		{"undeclared complete action", Box().WithAnimation(ViewAnimation{Sequence: []ViewAnimationStep{{Kind: "spin"}}, OnCompleteAction: "nope"}), "undeclared animation onCompleteAction"},
		{"values without action", Box().WithAnimation(ViewAnimation{Sequence: []ViewAnimationStep{{Kind: "spin"}}, OnCompleteValues: map[string]string{"a": "b"}}), "need onCompleteAction"},
		{"trigger key", scope(seq(ViewAnimationStep{Kind: "spin"}).WithAnimation(ViewAnimation{Sequence: []ViewAnimationStep{{Kind: "spin"}}, TriggerKey: "zz"})), "undeclared local-state key"},
		{"step onComplete", scope(seq(ViewAnimationStep{Kind: "spin", OnComplete: &LocalMutation{Key: "b", Op: "increment"}})), "needs a number key"},
		{"overlay dismiss", scope(OverlayNode(false, "", "", TextNode("x", nil)).WithLocalState("o", LocalBool(true)).WithBindings(ViewBindings{OpenKey: "o"}).
			WithLocalMutation(LocalMutation{Key: "o", Op: "toggle"})), "localMutation is for buttons"},
		// Bounds.
		{"long string", VStack(0).WithLocalState("k", LocalString(strings.Repeat("a", maxLocalStringBytes+1))), "plain text of at most 256 bytes"},
		{"long cycle", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "cycle",
			Cycle: strings.Split(strings.Repeat("a,", maxLocalCycle)+"z", ",")})), "2..16"},
		{"cycle entry text", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "cycle", Cycle: []string{"a", "b\nc"}})), "cycle entries must be plain text"},
		{"huge step", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "n", Op: "decrement", Number: 2e9})), "step must be 0..1e9"},
		{"negative duration", seq(ViewAnimationStep{Kind: "linear", DurationMs: -1}), "0..10000"},
		{"long delay", seq(ViewAnimationStep{Kind: "linear", DelayMs: 10001}), "0..10000"},
		{"negative delay", seq(ViewAnimationStep{Kind: "linear", DelayMs: -1}), "0..10000"},
		{"step big scale", seq(ViewAnimationStep{Kind: "linear", Scale: 11}), "scale must be"},
		{"step small scale", seq(ViewAnimationStep{Kind: "linear", Scale: 0.01}), "scale must be"},
		{"step offset x", seq(ViewAnimationStep{Kind: "linear", OffsetX: 2049}), "offsets must be"},
		{"step offset y", seq(ViewAnimationStep{Kind: "linear", OffsetY: -2049}), "offsets must be"},
		{"spring damping low", seq(ViewAnimationStep{Kind: "spring", Damping: 0.05}), "damping is for springs"},
		{"spring damping high", seq(ViewAnimationStep{Kind: "spring", Damping: 1.5}), "damping is for springs"},
		{"sequence duration", Box().WithAnimation(ViewAnimation{DurationMs: 100, Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "does not repeat"},
		{"sequence delay", Box().WithAnimation(ViewAnimation{DelayMs: 100, Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "does not repeat"},
		{"sequence damping", Box().WithAnimation(ViewAnimation{Damping: 0.5, Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "does not repeat"},
		{"sequence auto-reverse", Box().WithAnimation(ViewAnimation{AutoReverse: true, Sequence: []ViewAnimationStep{{Kind: "spin"}}}), "does not repeat"},
		{"template NUL", scope(text(ViewBindings{TextTemplate: "a\x00{{n}}"})), "valid text"},
		{"template UTF-8", scope(text(ViewBindings{TextTemplate: "a\xff{{n}}"})), "valid text"},
		{"min out of range", VStack(0).WithLocalState("k", LocalStateVar{Type: "number", Min: floatPtr(-2e9)}), "invalid min or max"},
		{"max out of range", VStack(0).WithLocalState("k", LocalStateVar{Type: "number", Max: floatPtr(2e9)}), "invalid min or max"},
		// References.
		{"hold bad mutation", scope(Box().WithGestures(ViewGestures{OnHold: &HoldAction{LocalMutation: &LocalMutation{Key: "z", Op: "toggle"}}})), "undeclared local-state key"},
		{"animation onComplete", scope(Box().WithAnimation(ViewAnimation{Sequence: []ViewAnimationStep{{Kind: "spin"}},
			OnComplete: &LocalMutation{Key: "z", Op: "toggle"}})), "undeclared local-state key"},
		{"overlay dismiss mutation", scope(OverlayNode(false, "", "", TextNode("x", nil)).WithDismissLocalMutation(LocalMutation{Key: "z", Op: "toggle"})), "undeclared local-state key"},
		{"onCompleteValues key", Box().WithAnimation(ViewAnimation{Sequence: []ViewAnimationStep{{Kind: "spin"}}, OnCompleteAction: "rolled",
			OnCompleteValues: map[string]string{"bad key": "1"}}), "invalid view action value key"},
		{"activeWhen key", scope(text(ViewBindings{ActiveWhen: &LocalCondition{Key: "z", Op: "truthy"}, ActiveStyle: &ViewStyle{}})), "undeclared local-state key"},
		{"active typography", scope(text(ViewBindings{ActiveWhen: &LocalCondition{Key: "b", Op: "truthy"}, ActiveTypography: &TextStyle{Weight: "huge"}})), "unsupported text weight"},
		{"toggle with value", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "b", Op: "toggle", Bool: true})), "toggle needs a bool key and no value"},
		{"cycle with value", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "cycle", String: "x", Cycle: []string{"a", "b"}})), "only cycle entries"},
		{"set string with bool", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "set", Bool: true})), "string takes only string"},
		{"set string with number", scope(ButtonNode("x", "", nil).WithLocalMutation(LocalMutation{Key: "s", Op: "set", Number: 1})), "string takes only string"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateViewTree(tc.view, actions, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestViewLocalWireNames(t *testing.T) {
	data, err := json.Marshal(localSample())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"localState":{`, `"likes":{"type":"number","number":5,"reconcile":"server","min":0,"max":7}`,
		`"localMutation":{"key":"likes","op":"increment"}`, `"bindings":{"textTemplate":"{{likes}} likes, open {{open}}"}`,
		`"checkedKey":"wifi"`, `"openKey":"open"`, `"dismissLocalMutation":{"key":"open","op":"set"}`,
		`"activeWhen":{"key":"tab","op":"eq","string":"b"}`, `"activeStyle":{`, `"visible":{"key":"wifi","op":"truthy"}`,
		`"sequence":[{"kind":"spin","durationMs":400,"rotationDeg":720}`, `"onComplete":{"key":"revealed","op":"set","bool":true}`,
		`"onCompleteAction":"rolled"`, `"onCompleteValues":{"die":"1"}`, `"triggerKey":"rolls"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("wire JSON lacks %s\n%s", want, data)
		}
	}
	var back View
	if err := json.Unmarshal(data, &back); err != nil || !reflect.DeepEqual(back, localSample()) {
		t.Fatalf("round trip changed the tree: %v", err)
	}
}

func findView(v *View, id string) *View {
	if v.ID == id {
		return v
	}
	for i := range v.Children {
		if hit := findView(&v.Children[i], id); hit != nil {
			return hit
		}
	}
	return nil
}

func TestLocalStoreResolvesAndMutates(t *testing.T) {
	server := localSample()
	store := NewLocalStore()
	store.Sync(&server)
	view := store.Resolve(&server)
	if got := findView(view, "count").Text; got != "5 likes, open false" {
		t.Fatalf("template = %q", got)
	}
	if findView(view, "details") != nil || findView(view, "face") == nil {
		t.Fatal("visible bindings must hide details and show the face")
	}
	if findView(view, "sheet").Open || findView(view, "wifi").Checked {
		t.Fatal("open and checked start from the declared values")
	}
	if findView(&server, "details") == nil {
		t.Fatal("Resolve must leave the server tree alone")
	}

	apply := func(id string, m LocalMutation, control *LocalStateVar) bool {
		t.Helper()
		node := findView(view, id)
		if node == nil {
			t.Fatalf("no resolved node %s", id)
		}
		changed := store.Apply(node, m, control)
		view = store.Resolve(&server)
		return changed
	}
	plus := *findView(view, "plus").LocalMutation
	for range 4 {
		apply("plus", plus, nil)
	}
	if got := findView(view, "count").Text; got != "7 likes, open false" {
		t.Fatalf("max must clamp the counter, got %q", got)
	}
	if apply("plus", plus, nil) {
		t.Fatal("a clamped increment changes nothing")
	}
	if !apply("wifi", LocalMutation{Key: "wifi", Op: "set"}, &LocalStateVar{Type: "bool", Bool: true}) ||
		!findView(view, "wifi").Checked || findView(view, "details") == nil {
		t.Fatal("the switch must check itself and show details")
	}
	if apply("wifi", LocalMutation{Key: "wifi", Op: "set"}, &LocalStateVar{Type: "string", String: "x"}) {
		t.Fatal("a control value of the wrong type is refused")
	}
	apply("opener", *findView(view, "opener").LocalMutation, nil)
	if !findView(view, "sheet").Open || findView(view, "count").Text != "7 likes, open true" {
		t.Fatal("openKey must open the sheet")
	}
	apply("sheet", *findView(view, "sheet").DismissLocalMutation, nil)
	if findView(view, "sheet").Open {
		t.Fatal("dismissing must close the sheet")
	}
	apply("tabs", LocalMutation{Key: "tab", Op: "set"}, &LocalStateVar{Type: "string", String: "b"})
	chip := findView(view, "chip")
	if findView(view, "tabs").Selected != "b" || chip.Style == nil || chip.Style.Background.SolidHex != "#336699" || *chip.Style.Opacity != 0.5 {
		t.Fatalf("selected tab and active style, got %+v", chip.Style)
	}
	if chip.Typography == nil || chip.Typography.Weight != "bold" {
		t.Fatalf("active typography, got %+v", chip.Typography)
	}
	trigger, _ := store.TriggerValue(findView(view, "die"))
	apply("roll", *findView(view, "roll").LocalMutation, nil)
	if next, ok := store.TriggerValue(findView(view, "die")); !ok || next == trigger || next != "number:1" {
		t.Fatalf("trigger value %q -> %q", trigger, next)
	}
	apply("die", *findView(view, "die").Animation.Sequence[2].OnComplete, nil)
	if findView(view, "face") != nil {
		t.Fatal("the step's onComplete must hide the face")
	}

	// A new server tree keeps "preserve" values and resets "server" values
	// only when Go's declared value changes.
	next := localSample()
	store.Sync(&next)
	view = store.Resolve(&next)
	if findView(view, "count").Text != "7 likes, open false" || !findView(view, "wifi").Checked {
		t.Fatal("an unchanged declaration keeps client values")
	}
	next.LocalState["likes"] = LocalStateVar{Type: "number", Number: 6, Reconcile: "server", Min: floatPtr(0), Max: floatPtr(7)}
	next.LocalState["wifi"] = LocalBool(false)
	store.Sync(&next)
	view = store.Resolve(&next)
	if findView(view, "count").Text != "6 likes, open false" {
		t.Fatalf("a changed server value must win, got %q", findView(view, "count").Text)
	}
	if !findView(view, "wifi").Checked {
		t.Fatal("a preserve value survives a declared change")
	}
	next.LocalState["wifi"] = LocalNumber(3)
	store.Sync(&next)
	if v, _ := store.Value(store.Resolve(&next), "wifi"); v.Type != "number" || v.Number != 3 {
		t.Fatalf("a changed type restarts the value, got %+v", v)
	}
	delete(next.LocalState, "tab")
	next.Children[6].Bindings = nil
	next.Children[6].LocalMutation = nil
	next.Children[7].Bindings = nil
	store.Sync(&next)
	if _, ok := store.scopes["#root"]["tab"]; ok {
		t.Fatal("an undeclared key is forgotten")
	}
	store.Sync(&View{Kind: ViewVStack})
	if len(store.scopes) != 0 {
		t.Fatal("scopes that leave the tree are forgotten")
	}
}

func TestNextLocalValue(t *testing.T) {
	cycle := LocalMutation{Key: "k", Op: "cycle", Cycle: []string{"a", "b", "c"}}
	for _, tc := range []struct {
		current LocalStateVar
		m       LocalMutation
		want    LocalStateVar
	}{
		{LocalBool(false), LocalMutation{Op: "toggle"}, LocalBool(true)},
		{LocalNumber(2), LocalMutation{Op: "increment"}, LocalNumber(3)},
		{LocalNumber(2), LocalMutation{Op: "decrement", Number: 0.5}, LocalNumber(1.5)},
		{LocalString("c"), cycle, LocalString("a")},
		{LocalString("zz"), cycle, LocalString("a")},
		{LocalString("a"), cycle, LocalString("b")},
		{LocalString("a"), LocalMutation{Op: "set", String: "q"}, LocalString("q")},
	} {
		got, ok := NextLocalValue(tc.current, tc.m, nil)
		if !ok || !localSameValue(got, tc.want) {
			t.Errorf("%+v %s = %+v, want %+v", tc.current, tc.m.Op, got, tc.want)
		}
	}
	if _, ok := NextLocalValue(LocalNumber(1), LocalMutation{Op: "toggle"}, nil); ok {
		t.Fatal("toggle on a number must not apply")
	}
	a, b := 0.1, 0.2
	if FormatLocalValue(LocalNumber(a+b)) != "0.30000000000000004" || FormatLocalValue(LocalNumber(2)) != "2" ||
		FormatLocalValue(LocalNumber(1e-7)) != "0.0000001" || FormatLocalValue(LocalBool(true)) != "true" {
		t.Fatal("number formatting must match strconv.FormatFloat(x, 'f', -1, 64)")
	}
}

func TestViewLocalPatchRoundTrip(t *testing.T) {
	before := localSample()
	before.Children[9].Gestures = &ViewGestures{OnTap: &ViewAction{Action: "like"}}
	after := localSample()
	after.LocalState["likes"] = LocalStateVar{Type: "number", Number: 6, Reconcile: "server"}
	after.Children[0].LocalMutation = &LocalMutation{Key: "likes", Op: "increment", Number: 2}
	after.Children[1].Bindings = &ViewBindings{TextTemplate: "{{likes}}!"}
	after.Children[5].DismissLocalMutation = nil
	after.Children[5].DismissAction = "close"
	after.Children[8].Animation.Sequence = append(after.Children[8].Animation.Sequence, ViewAnimationStep{Kind: "fade-out"})
	after.Children[9].Gestures = &ViewGestures{OnTap: &ViewAction{LocalMutation: &LocalMutation{Key: "rolls", Op: "increment"}}}
	patch, ok := DiffView(&before, &after)
	if !ok || patch == nil {
		t.Fatal("expected a patch")
	}
	seen := map[string]bool{}
	for _, op := range patch.Ops {
		seen[op.Op] = true
		if op.Op == "replace" || op.Op == "insert" {
			t.Fatalf("local-state changes must patch in place: %+v", op)
		}
	}
	for _, want := range []string{"set-local-state", "set-bindings", "set-gestures", "set-open", "set-animation"} {
		if !seen[want] {
			t.Errorf("patch lacks %s: %+v", want, patch.Ops)
		}
	}
	data, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var wire ViewPatch
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	got, err := ApplyViewPatch(&before, &wire)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*got, after) {
		t.Fatalf("patched tree differs\n got: %+v\nwant: %+v", *got, after)
	}
	// Clearing local state and bindings patches them away.
	cleared := cloneView(after)
	cleared.Children[1].Bindings = nil
	cleared.Children[0].LocalMutation = nil
	patch, _ = DiffView(&after, &cleared)
	back, err := ApplyViewPatch(&after, patch)
	if err != nil || back.Children[1].Bindings != nil || back.Children[0].LocalMutation != nil {
		t.Fatalf("clearing patch = %v %+v", err, back)
	}
	// The patch must not share mutable state with its source tree.
	after.Children[8].Animation.Sequence[0].Kind = "linear"
	if wire.Ops == nil || got.Children[8].Animation.Sequence[0].Kind != "spin" {
		t.Fatal("ApplyViewPatch must deep-copy sequences")
	}
}

func TestViewLocalActionAuthorization(t *testing.T) {
	sample := localSample()
	if !viewHasAction(sample, "rolled") {
		t.Fatal("an animation's onCompleteAction must be authorized")
	}
	if !viewHasAction(sample, "close") {
		t.Fatal("a closed overlay bound to local state may be open on the client")
	}
	sample.Children[5].Bindings = nil
	if viewHasAction(sample, "close") {
		t.Fatal("a closed overlay without openKey stays unauthorized")
	}
}

// TestLocalStoreClampsAndGuards pins the store's clamps and the checks that
// keep an unknown or mistyped key from changing what a node shows.
func TestLocalStoreClampsAndGuards(t *testing.T) {
	tree := VStack(0,
		ButtonNode("up", "", nil).WithID("up"),
		ButtonNode("down", "", nil).WithID("down"),
		TextNode("shown", nil).WithID("unknown").WithBindings(ViewBindings{Visible: &LocalCondition{Key: "missing", Op: "truthy"}}),
		SwitchNode("on", true, "", nil).WithID("sw").WithBindings(ViewBindings{CheckedKey: "n"}),
		PickerNode("p", []ViewPickerOption{{"a", "A"}}, "a", "", "", nil).WithID("pick").WithBindings(ViewBindings{SelectedKey: "n"}),
		OverlayNode(true, "", "", TextNode("x", nil)).WithID("sheet").WithBindings(ViewBindings{OpenKey: "n"}),
	).WithID("root").
		WithLocalState("big", LocalNumber(9e8)).
		WithLocalState("n", LocalStateVar{Type: "number", Number: 2, Min: floatPtr(1), Max: floatPtr(50)})
	store := NewLocalStore()
	store.Sync(&tree)
	view := store.Resolve(&tree)
	value := func(key string) float64 {
		t.Helper()
		v, ok := store.Value(view, key)
		if !ok {
			t.Fatalf("no value for %s", key)
		}
		return v.Number
	}

	// A step past ±1e9 stops at the bound, and a declared Min stops a decrement.
	if !store.Apply(findView(view, "up"), LocalMutation{Key: "big", Op: "increment", Number: 5e8}, nil) || value("big") != maxLocalNumber {
		t.Fatalf("increment past 1e9 = %v", value("big"))
	}
	if !store.Apply(findView(view, "up"), LocalMutation{Key: "big", Op: "decrement", Number: 7e8}, nil) ||
		!store.Apply(findView(view, "up"), LocalMutation{Key: "big", Op: "decrement", Number: 7e8}, nil) ||
		!store.Apply(findView(view, "up"), LocalMutation{Key: "big", Op: "decrement", Number: 7e8}, nil) || value("big") != -maxLocalNumber {
		t.Fatalf("decrement past -1e9 = %v", value("big"))
	}
	if !store.Apply(findView(view, "down"), LocalMutation{Key: "n", Op: "decrement", Number: 5}, nil) || value("n") != 1 {
		t.Fatalf("decrement below min = %v", value("n"))
	}
	store.Apply(findView(view, "up"), LocalMutation{Key: "n", Op: "set"}, &LocalStateVar{Type: "number", Number: 40})

	// A kept value takes a narrower Min or Max that Go sends later.
	narrowed := cloneView(tree)
	narrowed.LocalState["n"] = LocalStateVar{Type: "number", Number: 2, Min: floatPtr(1), Max: floatPtr(10)}
	store.Sync(&narrowed)
	view = store.Resolve(&narrowed)
	if value("n") != 10 {
		t.Fatalf("Sync must clamp a kept value to the new max, got %v", value("n"))
	}

	// A Visible key the store does not know leaves the node shown, and a
	// bound key of the wrong type leaves the server's value.
	if findView(view, "unknown") == nil {
		t.Fatal("an unknown visible key must not hide the node")
	}
	if !findView(view, "sw").Checked || findView(view, "pick").Selected != "a" || !findView(view, "sheet").Open {
		t.Fatalf("a mistyped bound key changed a control: %+v %+v %+v", findView(view, "sw"), findView(view, "pick"), findView(view, "sheet"))
	}
}

// TestViewLocalPatchOverlayAndClear pins two DiffView/ApplyViewPatch paths
// the desktop window uses: a change to only an overlay's
// DismissLocalMutation, and a set-local-state op that drops every
// declaration.
func TestViewLocalPatchOverlayAndClear(t *testing.T) {
	before := localSample()
	after := localSample()
	after.Children[5].DismissLocalMutation = &LocalMutation{Key: "open", Op: "toggle"}
	patch, ok := DiffView(&before, &after)
	if !ok || patch == nil || len(patch.Ops) != 1 || patch.Ops[0].Op != "set-open" {
		t.Fatalf("a DismissLocalMutation change must patch set-open, got %+v", patch)
	}
	got, err := ApplyViewPatch(&before, patch)
	if err != nil || !reflect.DeepEqual(*got, after) {
		t.Fatalf("patched overlay differs: %v", err)
	}

	cleared := localSample()
	cleared.LocalState = nil
	patch, ok = DiffView(&before, &cleared)
	if !ok || patch == nil {
		t.Fatal("expected a patch")
	}
	got, err = ApplyViewPatch(&before, patch)
	if err != nil || got.LocalState != nil {
		t.Fatalf("set-local-state must clear removed declarations, got %v %+v", err, got.LocalState)
	}
}

func TestStyleMergeIgnoresPrivateFields(t *testing.T) {
	type style struct {
		Color    string
		internal int
	}
	dst := style{"old", 1}
	mergeSetFields(reflect.ValueOf(&dst).Elem(), reflect.ValueOf(style{"new", 2}))
	if dst.Color != "new" || dst.internal != 1 {
		t.Fatal(dst)
	}
}
