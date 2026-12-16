package desktop

import (
	"math"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func localFloat(v float64) *float64 { return &v }

// localTree is a screen whose controls change local state: an optimistic
// counter Go reconciles, a switch that shows a row, a sheet opened by a
// local key, tabs and a chip styled by the selected tab.
func localTree(likes float64) nativeui.View {
	counter := nativeui.ButtonNode("+1", "like", nil).WithID("plus").
		WithLocalMutation(nativeui.LocalMutation{Key: "likes", Op: "increment"})
	label := nativeui.View{Kind: nativeui.ViewText, ID: "count", Bindings: &nativeui.ViewBindings{TextTemplate: "{{likes}} likes"}}
	toggle := nativeui.SwitchNode("Wi-Fi", false, "", nil).WithID("wifi").
		WithLocalMutation(nativeui.LocalMutation{Key: "wifi", Op: "set"}).
		WithBindings(nativeui.ViewBindings{CheckedKey: "wifi"})
	details := nativeui.TextNode("Details", nil).WithID("details").
		WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "wifi", Op: "truthy"}})
	opener := nativeui.ButtonNode("Open", "", nil).WithID("opener").
		WithLocalMutation(nativeui.LocalMutation{Key: "open", Op: "set", Bool: true})
	sheet := nativeui.OverlayNode(false, "sheet", "", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("sheet").
		WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "open", Op: "set"}
	tabs := nativeui.PickerNode("Tab", []nativeui.ViewPickerOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, "a", "", "", nil).WithID("tabs").
		WithLocalMutation(nativeui.LocalMutation{Key: "tab", Op: "set"}).
		WithBindings(nativeui.ViewBindings{SelectedKey: "tab"})
	chip := nativeui.BadgeNode("B", nil, nil).WithID("chip").WithBindings(nativeui.ViewBindings{
		ActiveWhen:  &nativeui.LocalCondition{Key: "tab", Op: "eq", String: "b"},
		ActiveStyle: &nativeui.ViewStyle{Opacity: localFloat(0.5)},
	})
	tail := nativeui.TextNode("Tail", nil)
	return nativeui.VStack(4, counter, label, toggle, details, opener, sheet, tabs, chip, tail).WithID("root").
		WithLocalState("likes", nativeui.LocalStateVar{Type: "number", Number: likes, Reconcile: "server", Min: localFloat(0), Max: localFloat(7)}).
		WithLocalState("wifi", nativeui.LocalBool(false)).
		WithLocalState("open", nativeui.LocalBool(false)).
		WithLocalState("tab", nativeui.LocalString("a"))
}

func TestViewLocalStateDrivesBindingsControlsAndOverlays(t *testing.T) {
	vh := newViewHarness(t, localTree(5), 320, 800)
	if got := vh.item("#count").view.Text; got != "5 likes" {
		t.Fatalf("first text %q", got)
	}
	if _, shown := vh.host.items["#details"]; shown {
		t.Fatal("details shown while wifi is off")
	}
	tailKey := "#root/8"
	vh.item(tailKey)

	// The counter changes at once, sends its action and stops at Max.
	for range 3 {
		vh.tap(vh.center("#plus"))
	}
	if got := vh.item("#count").view.Text; got != "7 likes" {
		t.Fatalf("after three taps %q", got)
	}
	if len(vh.calls) != 3 || vh.calls[0].action != "like" {
		t.Fatalf("calls %+v", vh.calls)
	}
	// The same declared value keeps the optimistic one; a new one from Go
	// replaces it.
	vh.set(localTree(5), 320, 800)
	if got := vh.item("#count").view.Text; got != "7 likes" {
		t.Fatalf("unchanged declaration reset the count: %q", got)
	}
	vh.set(localTree(3), 320, 800)
	if got := vh.item("#count").view.Text; got != "3 likes" {
		t.Fatalf("server value not taken: %q", got)
	}

	// The switch writes its new state, which shows the row; siblings keep
	// their keys.
	vh.calls = nil
	vh.tap(vh.center("#wifi"))
	if !vh.item("#wifi").view.Checked {
		t.Fatal("switch did not turn on")
	}
	vh.item("#details")
	vh.item(tailKey)
	if len(vh.calls) != 0 {
		t.Fatalf("a local-only switch sent %+v", vh.calls)
	}

	// A local key opens the sheet; Escape runs its dismiss mutation.
	vh.tap(vh.center("#opener"))
	if !vh.item("#sheet").view.Open || vh.host.topOverlay() == nil {
		t.Fatal("sheet did not open")
	}
	if handled, _ := vh.host.controlKey(viewKeyEscape); !handled {
		t.Fatal("Escape not taken by the local sheet")
	}
	if vh.item("#sheet").view.Open {
		t.Fatal("sheet did not close")
	}

	// Picking a tab selects it and styles the chip.
	vh.host.pick(vh.item("#tabs"), 1)
	if got := vh.item("#tabs").view.Selected; got != "b" {
		t.Fatalf("tab %q", got)
	}
	chip := vh.item("#chip").view
	if chip.Style == nil || chip.Style.Opacity == nil || *chip.Style.Opacity != 0.5 {
		t.Fatalf("chip style %+v", chip.Style)
	}
	if len(vh.calls) != 0 {
		t.Fatalf("local-only controls sent %+v", vh.calls)
	}
}

func TestViewLocalHoldRepeatsMutation(t *testing.T) {
	hold := sized(nativeui.Box().WithID("hold"), 100, 100).WithGestures(nativeui.ViewGestures{
		OnHold: &nativeui.HoldAction{DelayMs: 300, RepeatMs: 100, LocalMutation: &nativeui.LocalMutation{Key: "n", Op: "increment", Number: 2}},
	})
	label := nativeui.View{Kind: nativeui.ViewText, ID: "n", Bindings: &nativeui.ViewBindings{TextTemplate: "{{n}}"}}
	vh := newViewHarness(t, nativeui.VStack(0, hold, label).WithLocalState("n", nativeui.LocalNumber(0)), 100, 200)
	p := vh.center("#hold")
	vh.host.pointerDown(p, false)
	for _, step := range []time.Duration{300, 100, 100} {
		vh.clock.advance(step * time.Millisecond)
		vh.host.tick(vh.clock.now())
	}
	vh.host.pointerUp(p, true)
	if got := vh.item("#n").view.Text; got != "6" {
		t.Fatalf("hold and two repeats made %q", got)
	}
	if len(vh.calls) != 0 {
		t.Fatalf("a local-only hold sent %+v", vh.calls)
	}
}

// dieTree is a die whose roll button bumps the sequence's trigger.
func dieTree() nativeui.View {
	die := nativeui.Box(nativeui.TextNode("?", nil).WithID("face").WithBindings(nativeui.ViewBindings{
		Visible: &nativeui.LocalCondition{Key: "stage", Op: "eq", String: "idle"},
	})).WithID("die").WithStyle(nativeui.ViewStyle{Width: 80, Height: 80}).WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{
			{Kind: "spin", DurationMs: 400, RotationDeg: 720},
			{Kind: "spring", DurationMs: 300, Scale: 1.2, Damping: 0.5, OnComplete: &nativeui.LocalMutation{Key: "stage", Op: "set", String: "sprung"}},
			{Kind: "fade-out", DelayMs: 100, DurationMs: 200, Opacity: localFloat(0.6)},
		},
		OnComplete:       &nativeui.LocalMutation{Key: "stage", Op: "set", String: "done"},
		OnCompleteAction: "rolled",
		OnCompleteValues: map[string]string{"die": "1"},
		TriggerKey:       "rolls",
	})
	roll := nativeui.ButtonNode("Roll", "", nil).WithID("roll").
		WithLocalMutation(nativeui.LocalMutation{Key: "rolls", Op: "increment"})
	stage := nativeui.View{Kind: nativeui.ViewText, ID: "stage", Bindings: &nativeui.ViewBindings{TextTemplate: "{{stage}}"}}
	return nativeui.VStack(8, die, roll, stage).
		WithLocalState("rolls", nativeui.LocalNumber(0)).
		WithLocalState("stage", nativeui.LocalString("idle"))
}

func (vh *viewHarness) visual(key string) viewVisual {
	vh.t.Helper()
	return vh.host.visualsAt(vh.clock.now())[vh.item(key).index]
}

func TestViewLocalSequenceRunsOnTriggerAndCompletesInOrder(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.host.reduceMotion = func() bool { return false }
	rest := vh.visual("#die")
	if rest.alpha != 1 || !rest.m.simple() {
		t.Fatalf("a sequence with a trigger ran on mount: %+v", rest)
	}
	if _, running := vh.host.tick(vh.clock.now()); running {
		t.Fatal("idle sequence reported running")
	}

	vh.tap(vh.center("#roll"))
	vh.clock.advance(100 * time.Millisecond)
	if acted, animating := vh.host.tick(vh.clock.now()); acted || !animating {
		t.Fatalf("mid-spin: acted %v, animating %v", acted, animating)
	}
	// A quarter of the way through 720 degrees is half a turn.
	if m := vh.visual("#die").m; !viewNear(m.a, -1) || !viewNear(m.d, -1) {
		t.Fatalf("the die is not half turned mid-spin: %+v", m)
	}
	// A second roll restarts the run, dropping the first one's completions.
	vh.tap(vh.center("#roll"))
	vh.clock.advance(650 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "idle" {
		t.Fatalf("a replaced run completed a step: %q", got)
	}
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "sprung" {
		t.Fatalf("after the spring step %q", got)
	}
	if _, shown := vh.host.items["#face"]; shown {
		t.Fatal("the face still shows after the stage moved on")
	}
	if len(vh.calls) != 0 {
		t.Fatalf("action before the end: %+v", vh.calls)
	}
	vh.clock.advance(300 * time.Millisecond)
	acted, animating := vh.host.tick(vh.clock.now())
	if !acted || vh.item("#stage").view.Text != "done" {
		t.Fatalf("end: acted %v, stage %q", acted, vh.item("#stage").view.Text)
	}
	if len(vh.calls) != 1 || vh.calls[0].action != "rolled" || vh.calls[0].values["die"] != "1" {
		t.Fatalf("calls %+v", vh.calls)
	}
	if _, animating = vh.host.tick(vh.clock.now()); animating {
		t.Fatal("finished sequence still animating")
	}
	// The final pose holds: 720 degrees of turn, scale 1.2, faded to 0.6.
	final := vh.visual("#die")
	if !viewNear(final.m.a, 1.2) || !viewNear(final.m.d, 1.2) || !viewNear(final.m.b, 0) || !viewNear(final.alpha, 0.6) {
		t.Fatalf("final pose %+v", final)
	}
	vh.set(dieTree(), 300, 400)
	if again := vh.visual("#die"); !viewNear(again.alpha, 0.6) {
		t.Fatal("a new tree with the same sequence reset the final pose")
	}
	vh.host.tick(vh.clock.now())
	if len(vh.calls) != 1 {
		t.Fatalf("completions fired twice: %+v", vh.calls)
	}
}

func TestViewLocalSequenceWithReduceMotionCompletesAtOnce(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.host.reduceMotion = func() bool { return true }
	vh.tap(vh.center("#roll"))
	// Only the final opacity shows; no turn, scale or offset.
	v := vh.visual("#die")
	if !v.m.simple() || !viewNear(v.alpha, 0.6) {
		t.Fatalf("reduced pose %+v", v)
	}
	acted, animating := vh.host.tick(vh.clock.now())
	if !acted || animating {
		t.Fatalf("reduced run: acted %v, animating %v", acted, animating)
	}
	if got := vh.item("#stage").view.Text; got != "done" {
		t.Fatalf("completions out of order or missing: stage %q", got)
	}
	if len(vh.calls) != 1 || vh.calls[0].action != "rolled" {
		t.Fatalf("calls %+v", vh.calls)
	}
}

func TestViewSequenceWithoutTriggerRunsOnMount(t *testing.T) {
	box := sized(nativeui.Box().WithID("box"), 50, 50).WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{{Kind: "linear", DurationMs: 100, OffsetX: 40}, {Kind: "flip-y", DurationMs: 100, RotationDeg: 180}},
	})
	vh := newViewHarness(t, nativeui.ZStack(box), 200, 200)
	vh.host.reduceMotion = func() bool { return false }
	start := vh.visual("#box").m.tx
	vh.clock.advance(50 * time.Millisecond)
	if got := vh.visual("#box").m.tx - start; !viewNear(got, 20) {
		t.Fatalf("half way along a linear step moved %v", got)
	}
	vh.clock.advance(150 * time.Millisecond)
	vh.host.tick(vh.clock.now())
	// A half turn about the vertical axis mirrors the box.
	if m := vh.visual("#box").m; !viewNear(m.a, -1) || !viewNear(m.d, 1) {
		t.Fatalf("flip-y end %+v", m)
	}
	if _, n := viewSeqPoseAt(box.Animation.Sequence, 150*time.Millisecond); n != 1 {
		t.Fatalf("steps done at 150ms: %d", n)
	}
	if got := viewSeqSpring(0.5, 1); math.IsNaN(got) || got <= 0 || got >= 1.0001 {
		t.Fatalf("critically damped spring at 0.5: %v", got)
	}
}

func TestPlatformReduceMotionAnswers(t *testing.T) {
	// The answer depends on this machine's setting; reading it must not fail.
	t.Logf("reduce motion: %v", platformReduceMotion())
}

// TestViewLocalSequenceDropsCompletionsOfAReplacedRun runs a sequence whose
// first step's OnComplete bumps its own trigger. Under Reduce Motion every
// completion falls due in one tick, and the first one restarts the run, so
// the later completions it owed must not run.
func TestViewLocalSequenceDropsCompletionsOfAReplacedRun(t *testing.T) {
	tree := dieTree()
	die := &tree.Children[0]
	die.Animation.Sequence[0].OnComplete = &nativeui.LocalMutation{Key: "rolls", Op: "increment"}
	vh := newViewHarness(t, tree, 300, 400)
	vh.host.reduceMotion = func() bool { return true }
	vh.tap(vh.center("#roll"))
	vh.host.tick(vh.clock.now())
	if got := vh.item("#stage").view.Text; got != "idle" {
		t.Fatalf("a replaced run completed a later step: stage %q", got)
	}
	if len(vh.calls) != 0 {
		t.Fatalf("a replaced run sent its action: %+v", vh.calls)
	}
}

// TestViewLocalSequenceRemovedMidRun removes a running sequence from the
// tree, ticks, and brings the same sequence back: it must wait at rest for
// its trigger, not resume or finish the old run.
func TestViewLocalSequenceRemovedMidRun(t *testing.T) {
	vh := newViewHarness(t, dieTree(), 300, 400)
	vh.tap(vh.center("#roll"))
	vh.clock.advance(100 * time.Millisecond)
	vh.host.tick(vh.clock.now())

	still := dieTree()
	still.Children[0].Animation = nil
	vh.set(still, 300, 400)
	vh.clock.advance(time.Second)
	vh.host.tick(vh.clock.now())
	vh.set(dieTree(), 300, 400)
	if v := vh.visual("#die"); v.alpha != 1 || !v.m.simple() {
		t.Fatalf("a sequence that came back did not start at rest: %+v", v)
	}
	vh.clock.advance(time.Second)
	if _, running := vh.host.tick(vh.clock.now()); running || len(vh.calls) != 0 || vh.item("#stage").view.Text != "idle" {
		t.Fatalf("the removed run went on: running %v, calls %+v, stage %q", running, vh.calls, vh.item("#stage").view.Text)
	}
}

// TestViewLocalDismissNeedsAnOpenOverlay checks that a closed overlay with a
// dismiss action and mutation does nothing when asked to dismiss.
func TestViewLocalDismissNeedsAnOpenOverlay(t *testing.T) {
	sheet := nativeui.OverlayNode(false, "sheet", "closed", nativeui.TextNode("Sheet", nil)).WithID("sheet").
		WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "n", Op: "increment"}
	label := nativeui.View{Kind: nativeui.ViewText, ID: "n", Bindings: &nativeui.ViewBindings{TextTemplate: "{{n}}"}}
	vh := newViewHarness(t, nativeui.VStack(0, sheet, label).WithID("root").
		WithLocalState("open", nativeui.LocalBool(false)).WithLocalState("n", nativeui.LocalNumber(0)), 300, 400)
	if vh.host.dismiss(vh.item("#sheet")) {
		t.Fatal("a closed overlay reported a dismissal")
	}
	if len(vh.calls) != 0 || vh.item("#n").view.Text != "0" {
		t.Fatalf("a closed overlay dismissed: calls %+v, n %q", vh.calls, vh.item("#n").view.Text)
	}
}

// TestViewLocalStoreResetsWhenLocalStateLeaves checks that a tree without
// local state, or no tree at all, drops the client values, so the next tree
// that declares them starts from Go's values.
func TestViewLocalStoreResetsWhenLocalStateLeaves(t *testing.T) {
	for _, between := range []string{"plain tree", "no root"} {
		t.Run(between, func(t *testing.T) {
			vh := newViewHarness(t, localTree(5), 320, 800)
			vh.tap(vh.center("#wifi"))
			if !vh.item("#wifi").view.Checked {
				t.Fatal("switch did not turn on")
			}
			if between == "no root" {
				vh.host.update(viewContent{}, viewSize{320, 800}, nil)
			} else {
				vh.set(nativeui.VStack(0, nativeui.TextNode("plain", nil)).WithID("root"), 320, 800)
			}
			if vh.host.store != nil {
				t.Fatal("the store outlived its local state")
			}
			vh.set(localTree(5), 320, 800)
			if vh.item("#wifi").view.Checked {
				t.Fatal("a client value survived a tree without local state")
			}
		})
	}
}

// TestViewLocalFocusedControlThatHidesItselfLeavesNoSiblingFocused focuses
// an unkeyed button that hides itself and activates it twice, as Enter
// pressed twice or held past the key-repeat delay would. The first press
// sends its own action; focus must not pass to the next unkeyed button, so
// the second press sends nothing.
func TestViewLocalFocusedControlThatHidesItselfLeavesNoSiblingFocused(t *testing.T) {
	tip := nativeui.ButtonNode("Hide tip", "like", map[string]string{"id": "tip"}).
		WithLocalMutation(nativeui.LocalMutation{Key: "tip", Op: "toggle"}).
		WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "tip", Op: "truthy"}})
	acct := nativeui.ButtonNode("Delete account", "delete", map[string]string{"id": "acct"})
	vh := newViewHarness(t, nativeui.VStack(0, tip, acct).WithID("root").
		WithLocalState("tip", nativeui.LocalBool(true)), 300, 400)
	targets := vh.host.targets()
	if len(targets) != 2 || targets[0].view.Label != "Hide tip" {
		t.Fatalf("targets = %d", len(targets))
	}
	vh.host.focus = targets[0].key
	if !vh.host.activateFocus() {
		t.Fatal("the focused button did not activate")
	}
	if len(vh.host.targets()) != 1 {
		t.Fatal("the button did not hide itself")
	}
	if it := vh.host.items[vh.host.focus]; it != nil && it.view.Action == "delete" {
		t.Fatal("focus passed to Delete account")
	}
	vh.host.activateFocus()
	if len(vh.calls) != 1 || vh.calls[0].action != "like" || vh.calls[0].values["id"] != "tip" {
		t.Fatalf("calls = %+v", vh.calls)
	}
}
