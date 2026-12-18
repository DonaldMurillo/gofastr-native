package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidViewTreeAccessibilityActions runs the TalkBack drop and snap
// actions from ViewTree.java on the JVM and checks that they send the same
// values as the finger path.
func TestAndroidViewTreeAccessibilityActions(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	dispatch := androidJavaSection(t, source, "    /** Sends a drop with the values", "    /** Hit-tests enabled drop targets")
	snap := androidJavaSection(t, source, "    /** Sends OnSnap with the values", "    private static TimeInterpolator springInterpolator(")
	spoken := androidJavaSection(t, source, "    static String spokenName(", "    /** One TalkBack, Switch Access")
	actions := androidJavaSection(t, source, "    private List<NodeAction> accessibilityActions(", "    // MARK: - Reduce Motion")
	primary := androidJavaSection(t, source, "    private static boolean hasPrimaryGesture(", "    static String spokenName(")

	node := func(v map[string]any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(raw))
	}
	zone := func(action string, values map[string]string, banner string) map[string]any {
		z := map[string]any{"action": action}
		if len(values) > 0 {
			z["values"] = values
		}
		if banner != "" {
			z["banner"] = banner
		}
		return z
	}
	source1 := node(map[string]any{"id": "chip", "kind": "box", "gestures": map[string]any{
		"draggable":  map[string]any{"payload": "chip-7", "multiTouchRemove": true, "excludeTargetId": "trash"},
		"dropTarget": zone("seat", nil, ""),
	}})
	plainSource := node(map[string]any{"id": "solo", "kind": "box", "gestures": map[string]any{
		"draggable": map[string]any{"payload": "solo"},
	}})
	disabledSource := node(map[string]any{"id": "off", "kind": "box", "disabled": true, "gestures": map[string]any{
		"draggable": map[string]any{"payload": "x"},
	}})
	motionNode := node(map[string]any{"id": "row", "kind": "box", "gestures": map[string]any{
		"motion": map[string]any{
			"axis": "x", "minX": -120, "maxX": 0,
			"snapPoints": []map[string]any{{"id": "open", "x": -120, "y": 0}, {"id": "half-open", "x": -60.4, "y": 0}, {"x": 5}},
			"onSnap":     map[string]any{"action": "snapped", "values": map[string]string{"row": "r1"}},
		},
	}})
	pressNode := node(map[string]any{"id": "press", "kind": "box", "gestures": map[string]any{
		"motion": map[string]any{"axis": "press", "snapPoints": []map[string]any{{"id": "open", "x": 1}}},
	}})
	scrubNode := node(map[string]any{"id": "life", "kind": "box", "gestures": map[string]any{
		"onScrub": map[string]any{
			"action": "set-life", "initialValue": 20, "minValue": 18, "maxValue": 22,
			"step": 1, "fastStep": 5, "label": "Life",
			"values":        map[string]string{"seat": "1", "value": "stale"},
			"tapHoldAction": "open-keypad",
			"tapHoldValues": map[string]string{"seat": "1"},
		},
	}})
	equalStepScrubNode := node(map[string]any{"id": "mana", "kind": "box", "gestures": map[string]any{
		"onScrub": map[string]any{
			"action": "set-mana", "initialValue": 5, "step": 5, "fastStep": 5, "label": "Mana",
		},
	}})
	disabledScrubNode := node(map[string]any{"id": "locked", "kind": "box", "disabled": true, "gestures": map[string]any{
		"onScrub": map[string]any{"action": "set-life", "initialValue": 20, "step": 1, "fastStep": 5},
	}})
	swipeNode := node(map[string]any{"id": "seat1", "kind": "box", "gestures": map[string]any{
		"onSwipe": map[string]any{"action": "toggle_drawer", "direction": "any", "touches": 2, "haptic": "light", "values": map[string]string{"seat": "p1"}},
	}})
	disabledSwipeNode := node(map[string]any{"id": "seat2", "kind": "box", "disabled": true, "gestures": map[string]any{
		"onSwipe": map[string]any{"action": "toggle_drawer", "direction": "left", "touches": 2},
	}})
	disabledButtonSwipeNode := node(map[string]any{"id": "btn1", "kind": "button", "disabled": true, "gestures": map[string]any{
		"onSwipe": map[string]any{"action": "toggle_drawer"},
	}})
	multiTapNode := node(map[string]any{"id": "counter", "kind": "box", "gestures": map[string]any{
		"onTap":      map[string]any{"action": "inc"},
		"onMultiTap": map[string]any{"action": "dec", "values": map[string]string{"delta": "-1"}, "touches": 3, "accessibilityLabel": " Decrease by 1 "},
	}})
	multiTapHoldNode := node(map[string]any{"id": "counter4", "kind": "box", "gestures": map[string]any{
		"onHold":     map[string]any{"action": "hold"},
		"onMultiTap": map[string]any{"action": "dec4", "touches": 9},
	}})
	multiTapLowNode := node(map[string]any{"id": "counter2", "kind": "box", "gestures": map[string]any{
		"onTap":      map[string]any{"action": "inc"},
		"onMultiTap": map[string]any{"action": "dec2", "touches": 1},
	}})
	multiTapOnlyNode := node(map[string]any{"id": "counterOnly", "kind": "vector", "gestures": map[string]any{
		"onMultiTap": map[string]any{"action": "dec", "accessibilityLabel": "Unused"},
	}})
	plainVectorNode := node(map[string]any{"id": "icon", "kind": "vector"})
	seatA := node(zone("seat", map[string]string{"table": "1"}, "Seat A"))
	seatB := node(zone("seat", nil, ""))
	seatC := node(zone("seat", nil, ""))
	trash := node(zone("discard", nil, "Trash"))
	closed := node(zone("seat", nil, "Closed"))

	runAndroidJavaFixture(t, "ViewAccessibilityFixture", `import java.util.*;
import java.util.function.*;

class ViewAccessibilityFixture {
`+androidJSONFixtureStubs+`
    static class View {
        int haptics = 0;
        boolean performHapticFeedback(int feedback) { haptics++; return true; }
    }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1; }
    static class ValueAnimator { boolean cancelled; void cancel() { cancelled = true; } }
    static class MountedNode {
        JSONObject node;
        final View view = new View();
        View sidewaysInner = null;
        View drawInner = null;
        boolean actionsDisabled, motionPressActive;
        float motionTX, motionTY;
        ValueAnimator motionAnimator;
        MountedNode(String raw) {
            node = new JSONObject(raw);
            actionsDisabled = node.optBoolean("disabled", false);
        }
        View contentView() {
            if (sidewaysInner != null) return sidewaysInner;
            if (drawInner != null) return drawInner;
            return view;
        }
    }
    static class DropEntry {
        final String id;
        final View view;
        final JSONObject zone;
        final boolean disabled;
        final String label;
        DropEntry(String id, View view, JSONObject zone, boolean disabled, String label) {
            this.id = id; this.view = view; this.zone = zone; this.disabled = disabled; this.label = label;
        }
    }
    static class NodeAction {
        final String title;
        final Runnable run;
        NodeAction(String title, Runnable run) { this.title = title; this.run = run; }
    }

    final List<DropEntry> dropZones = new ArrayList<>();
    final List<String> sent = new ArrayList<>();
    final List<Map<String, String>> sentValues = new ArrayList<>();
    BiConsumer<String, Map<String, String>> onAction = (name, values) -> { sent.add(name); sentValues.add(values); };
    int transforms = 0;

    void applyMotionTransformAndBindings(MountedNode m, JSONObject motion) { transforms++; }
    boolean fireAction(JSONObject a) {
        if (a == null) return false;
        String act = a.optString("action", "");
        if (onAction == null || act.isEmpty()) return false;
        onAction.accept(act, decodeValues(a.optJSONObject("values")));
        return true;
    }
    static Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj == null) return out;
        for (Map.Entry<String, Object> e : obj.map.entrySet()) out.put(e.getKey(), String.valueOf(e.getValue()));
        return out;
    }
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }
    static List<String> titles(List<NodeAction> actions) {
        List<String> out = new ArrayList<>();
        for (NodeAction a : actions) out.add(a.title);
        return out;
    }

    public static void main(String[] args) {
        ViewAccessibilityFixture tree = new ViewAccessibilityFixture();
        MountedNode chip = new MountedNode(`+source1+`);
        tree.dropZones.add(new DropEntry("chip", chip.view, chip.node.optJSONObject("gestures").optJSONObject("dropTarget"), false, ""));
        tree.dropZones.add(new DropEntry("seatA", new View(), new JSONObject(`+seatA+`), false, "Ignored label"));
        tree.dropZones.add(new DropEntry("seatB", new View(), new JSONObject(`+seatB+`), false, "Second seat"));
        tree.dropZones.add(new DropEntry("seat_c", new View(), new JSONObject(`+seatC+`), false, ""));
        tree.dropZones.add(new DropEntry("trash", new View(), new JSONObject(`+trash+`), false, ""));
        tree.dropZones.add(new DropEntry("closed", new View(), new JSONObject(`+closed+`), true, ""));

        List<NodeAction> drops = tree.accessibilityActions(chip);
        check(titles(drops).equals(List.of("Drop on Seat A", "Remove from Seat A", "Drop on Second seat",
            "Remove from Second seat", "Drop on seat c", "Remove from seat c")), "drop action titles: " + titles(drops));
        drops.get(0).run.run();
        drops.get(1).run.run();
        drops.get(4).run.run();
        check(tree.sent.equals(List.of("seat", "seat", "seat")), "drop actions sent: " + tree.sent);
        check(tree.sentValues.get(0).equals(Map.of("table", "1", "dragPayload", "chip-7", "dropTarget", "seatA", "count", "1", "remove", "false")),
            "drop values: " + tree.sentValues.get(0));
        check(tree.sentValues.get(1).equals(Map.of("table", "1", "dragPayload", "chip-7", "dropTarget", "seatA", "count", "-1", "remove", "true")),
            "remove values: " + tree.sentValues.get(1));
        check(tree.sentValues.get(2).equals(Map.of("dragPayload", "chip-7", "dropTarget", "seat_c", "count", "1", "remove", "false")),
            "unnamed target values: " + tree.sentValues.get(2));

        check(titles(tree.accessibilityActions(new MountedNode(`+plainSource+`))).equals(List.of(
            "Drop on chip", "Drop on Seat A", "Drop on Second seat", "Drop on seat c", "Drop on Trash")), "plain source offered removal or skipped a target");
        check(tree.accessibilityActions(new MountedNode(`+disabledSource+`)).isEmpty(), "disabled source offered actions");

        tree.sent.clear();
        tree.sentValues.clear();
        MountedNode row = new MountedNode(`+motionNode+`);
        row.motionAnimator = new ValueAnimator();
        ValueAnimator spring = row.motionAnimator;
        List<NodeAction> snaps = tree.accessibilityActions(row);
        check(titles(snaps).equals(List.of("Move to open", "Move to half open")), "snap titles: " + titles(snaps));
        snaps.get(1).run.run();
        check(spring.cancelled && row.motionAnimator == null, "snap action did not stop the running spring");
        check(Math.abs(row.motionTX + 60.4f) < 1e-4 && row.motionTY == 0f && tree.transforms == 1, "snap action did not move at once");
        check(tree.sent.equals(List.of("snapped")) && tree.sentValues.get(0).equals(Map.of("row", "r1", "snapId", "half-open", "x", "-60", "y", "0")),
            "snap values: " + tree.sentValues);
        check(tree.accessibilityActions(new MountedNode(`+pressNode+`)).isEmpty(), "press motion offered snap actions");

        tree.onAction = null;
        drops.get(0).run.run();
        snaps.get(0).run.run();
        check(row.motionTX == -120f, "snap without a host did not still move");

        tree.onAction = (name, values) -> { tree.sent.add(name); tree.sentValues.add(values); };
        tree.sent.clear();
        tree.sentValues.clear();
        List<NodeAction> scrubs = tree.accessibilityActions(new MountedNode(`+scrubNode+`));
        check(titles(scrubs).equals(List.of(
            "Increase Life by 1", "Decrease Life by 1", "Increase Life by 5", "Decrease Life by 5", "Set exact Life")),
            "scrub action titles: " + titles(scrubs));
        scrubs.get(0).run.run();
        scrubs.get(2).run.run();
        scrubs.get(3).run.run();
        scrubs.get(4).run.run();
        check(tree.sent.equals(List.of("set-life", "set-life", "set-life", "open-keypad")), "scrub actions sent: " + tree.sent);
        check(tree.sentValues.get(0).equals(Map.of("seat", "1", "value", "21", "delta", "1")), "step +1 values: " + tree.sentValues.get(0));
        check(tree.sentValues.get(1).equals(Map.of("seat", "1", "value", "22", "delta", "2")), "clamped +5 values: " + tree.sentValues.get(1));
        check(tree.sentValues.get(2).equals(Map.of("seat", "1", "value", "18", "delta", "-2")), "clamped -5 values: " + tree.sentValues.get(2));
        check(tree.sentValues.get(3).equals(Map.of("seat", "1")), "exact values: " + tree.sentValues.get(3));

        List<NodeAction> eqScrubs = tree.accessibilityActions(new MountedNode(`+equalStepScrubNode+`));
        check(titles(eqScrubs).equals(List.of("Increase Mana by 5", "Decrease Mana by 5")),
            "equal step/fastStep should not duplicate actions: " + titles(eqScrubs));
        check(tree.accessibilityActions(new MountedNode(`+disabledScrubNode+`)).isEmpty(),
            "disabled scrub node offered TalkBack actions");

        tree.sent.clear();
        tree.sentValues.clear();
        MountedNode swipeCard = new MountedNode(`+swipeNode+`);
        List<NodeAction> swipes = tree.accessibilityActions(swipeCard);
        check(titles(swipes).equals(List.of("Swipe: toggle drawer")), "swipe action titles: " + titles(swipes));
        swipes.get(0).run.run();
        check(tree.sent.equals(List.of("toggle_drawer")), "swipe actions sent: " + tree.sent);
        check(tree.sentValues.get(0).equals(Map.of("seat", "p1")), "swipe values: " + tree.sentValues.get(0));
        check(swipeCard.view.haptics == 1, "swipe TalkBack action did not fire haptic");
        // Disabling node after action creation must still block execution when triggered.
        tree.sent.clear();
        swipeCard.actionsDisabled = true;
        swipes.get(0).run.run();
        check(tree.sent.isEmpty(), "disabled swipe TalkBack action still ran after disabling");
        swipeCard.actionsDisabled = false;
        check(tree.accessibilityActions(new MountedNode(`+disabledSwipeNode+`)).isEmpty(),
            "disabled swipe node offered TalkBack actions");
        MountedNode disabledBtnSwipe = new MountedNode(`+disabledButtonSwipeNode+`);
        disabledBtnSwipe.actionsDisabled = false; // simulates ownsControl where node.disabled is true
        check(tree.accessibilityActions(disabledBtnSwipe).isEmpty(),
            "disabled control with onSwipe offered TalkBack actions");

        // OnMultiTap beside OnTap or OnHold is a custom action named by its
        // trimmed label or "<N>-finger tap" with N clamped to 2..4. Alone it
        // uses default activation, so it adds no custom action.
        tree.sent.clear();
        tree.sentValues.clear();
        MountedNode multiCard = new MountedNode(`+multiTapNode+`);
        List<NodeAction> multi = tree.accessibilityActions(multiCard);
        check(titles(multi).equals(List.of("Decrease by 1")), "multi-tap action titles: " + titles(multi));
        multi.get(0).run.run();
        check(tree.sent.equals(List.of("dec")) && tree.sentValues.get(0).equals(Map.of("delta", "-1")),
            "multi-tap TalkBack action sent: " + tree.sent + " " + tree.sentValues);
        tree.sent.clear();
        multiCard.actionsDisabled = true;
        multi.get(0).run.run();
        check(tree.sent.isEmpty(), "disabled multi-tap TalkBack action still ran: " + tree.sent);
        check(tree.accessibilityActions(multiCard).isEmpty(), "disabled multi-tap node offered TalkBack actions");
        check(titles(tree.accessibilityActions(new MountedNode(`+multiTapHoldNode+`))).equals(List.of("4-finger tap")),
            "multi-tap beside hold did not clamp to 4 fingers");
        check(titles(tree.accessibilityActions(new MountedNode(`+multiTapLowNode+`))).equals(List.of("2-finger tap")),
            "multi-tap did not clamp to 2 fingers");
        check(tree.accessibilityActions(new MountedNode(`+multiTapOnlyNode+`)).isEmpty(),
            "multi-tap alone offered a custom action instead of default activation");
        check(hasPrimaryGesture(new JSONObject(`+multiTapOnlyNode+`)), "onMultiTap alone is not a primary gesture");
        check(!hasPrimaryGesture(new JSONObject(`+plainVectorNode+`)), "a vector without gestures is a primary gesture");
    }
`+strings.Join([]string{dispatch, snap, primary, spoken, actions}, "\n")+"\n}")
}

// TestAndroidViewTreeAccessibilitySourceContracts pins the TalkBack, keyboard
// and Reduce Motion rules that need a device to exercise.
func TestAndroidViewTreeAccessibilitySourceContracts(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	sw := androidJavaSection(t, source, "    private void updateSwitchNode(", "    private View buildDivider(")
	gestures := androidJavaSection(t, source, "        JSONObject gestures = node.optJSONObject(\"gestures\");\n        JSONObject tap", "    private void attachTapHoldGesture(")
	motion := androidJavaSection(t, source, "    private void attachMotionGesture(", "    private void applyMotionTransformAndBindings(")
	drag := androidJavaSection(t, source, "    private void attachDragGesture(", "    private void applyAnimation(View view, JSONObject anim) {")
	a11y := androidJavaSection(t, source, "    private void applyAccessibility(", "    // MARK: - Reduce Motion")
	reduce := androidJavaSection(t, source, "    // MARK: - Reduce Motion", "    private void applyExplicitSize(")
	watchScale := androidJavaSection(t, reduce, "    private void watchAnimatorScale() {", "    private void unwatchAnimatorScale() {")
	bind := androidJavaSection(t, source, "    void bind(", "    boolean applyPatch(")
	clear := androidJavaSection(t, source, "    void clear() {", "    private void beginHold(")

	for _, c := range []struct {
		name, section string
		want          []string
	}{
		{"switch", sw, []string{
			"lbl.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO)",
			`spokenName(node.optString("accessibilityLabel", ""))`,
			"if (name.isEmpty()) name = spokenName(visible);",
			"sw.setContentDescription(name.isEmpty() ? null : name)",
		}},
		{"gestures", gestures, []string{
			"mounted.actionsDisabled = !ownsControl && node.optBoolean(\"disabled\", false)\n                && (tap != null || hold != null || multiTap != null || swipe != null || scrub != null || drag != null || motion != null || draw != null);",
			"if (drag != null) {\n                wantsFocus = true;",
			"wantsFocus = tap != null || hold != null || multiTap != null || swipe != null || offersSnaps;",
			"else if (tap != null || hold != null || multiTap != null || swipe != null) {\n                wantsFocus = true;",
			"} else if (tap != null || hold != null || multiTap != null) {\n            attachTapHoldGesture(view, tap, hold, multiTap);",
			"attachMotionGesture(mounted, motion, tap, hold, multiTap);",
			"attachScrubGesture(mounted, view, scrub, tap, hold, multiTap);",
			"else if (scrub != null) {\n                wantsFocus = true;",
			"cancelScrub(mounted);",
			"if (!\"scroll\".equals(mounted.kind) && !wantsFocus) {\n                view.setFocusable(false);",
			"view.setEnabled(!mounted.actionsDisabled);",
			"view.setEnabled(false);\n            view.setClickable(true);",
			"attachDragGesture(view, drag, tap, hold, multiTap);\n            if (!(view instanceof Button)) {\n                // Keyboard and TalkBack reach the \"Drop on\" actions from here.\n                view.setFocusable(true);",
		}},
		{"motion", motion, []string{
			"view.setFocusable(tap != null || hold != null || multiTap != null || offersSnaps);",
			"view.setOnClickListener(v -> {\n                    if (!v.isEnabled()) return;\n                    fireAction(tap != null ? tap : (hold != null ? hold : multiTap));",
			"view.setOnLongClickListener(v -> v.isEnabled() && fireAction(hold));",
			// A second finger is a multi-tap until the motion pan starts dragging.
			"view.setOnTouchListener(withMultiTap(new View.OnTouchListener() {",
			"dragging = true;\n                                mounted.motionDragging = true;",
			"dragging = false;\n                        mounted.motionDragging = false;\n                        active = false;",
			"}, multiTap, hold, () -> mounted.motionDragging));",
		}},
		{"drag", drag, []string{
			`drag.optString("excludeTargetId", "")`,
			`drag.optBoolean("tapMultiply", false)`,
			"findDropZone(rawX, rawY, excludeId)",
			"target.view.getOverlay().add(highlight);",
			"clearHighlight();\n                        hideDragOverlay();\n                        if (target != null) {\n                            dispatchDrop(target, payload, finalCount, wasRemove);",
		}},
		{"accessibility", a11y, []string{
			"view.setContentDescription(label.isEmpty() ? null : label);",
			"View.IMPORTANT_FOR_ACCESSIBILITY_NO\n                        : View.IMPORTANT_FOR_ACCESSIBILITY_YES",
			"m.switchControl.setAccessibilityDelegate(m.accessibilityDelegate);",
			"if (!m.hint.isEmpty() && !switchRow && Build.VERSION.SDK_INT >= 26) {\n                info.setHintText(m.hint);",
			"info.setClassName(Button.class.getName());",
			`info.setClassName("android.widget.ImageView");`,
			"info.setSelected(true);",
			"info.setEnabled(false);\n                return;",
			`new AccessibilityNodeInfo.AccessibilityAction(AccessibilityNodeInfo.ACTION_LONG_CLICK, "Hold")`,
			"if (m.actionsDisabled) return false;",
			"if (dz.view == m.view || dz.disabled) continue;",
		}},
		{"reduce motion", reduce, []string{
			"ValueAnimator.unregisterDurationScaleChangeListener(",
			"if (reduced == lastReducedMotion) return;",
			"((ObjectAnimator) a).getTarget() == m.view",
			`applyAnimation(m.view, anim, m.node.optString("id", ""));`,
			"for (MountedNode child : m.children) {\n            refreshRepeatingAnimations(child);",
		}},
		{"animator scale registration", watchScale, []string{
			"if (Build.VERSION.SDK_INT < 33 || animatorScaleListener != null) return;",
			"ValueAnimator.registerDurationScaleChangeListener(listener)",
		}},
		{"bind", bind, []string{"watchAnimatorScale();"}},
		{"clear", clear, []string{"unwatchAnimatorScale();", "cancelAllScrubs();"}},
	} {
		for _, want := range c.want {
			if !strings.Contains(c.section, want) {
				t.Errorf("%s section is missing %q", c.name, want)
			}
		}
	}
	if strings.Contains(a11y, "IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS") {
		t.Error("node accessibility must not hide the descendants of actionable wrappers")
	}
	if !strings.Contains(source, "if (entry.disabled || (!excludeId.isEmpty() && excludeId.equals(entry.id))) continue;") {
		t.Error("finger drops must skip disabled targets and the source's ExcludeTargetID")
	}
}
