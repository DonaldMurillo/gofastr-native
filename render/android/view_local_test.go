package android_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func localFloat(v float64) *float64 { return &v }

// localAndroidTree is a Go-built screen with local state: an optimistic
// counter, a switch that shows a row, a sheet opened by a local key, tabs
// with a styled chip, and a die whose sequence runs on a trigger.
func localAndroidTree(likes float64) nativeui.View {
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
	sheet := nativeui.OverlayNode(false, "sheet", "", nativeui.TextNode("Sheet", nil)).WithID("sheet").
		WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "open", Op: "set"}
	tabs := nativeui.PickerNode("Tab", []nativeui.ViewPickerOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, "a", "", "", nil).WithID("tabs").
		WithLocalMutation(nativeui.LocalMutation{Key: "tab", Op: "set"}).
		WithBindings(nativeui.ViewBindings{SelectedKey: "tab"})
	chip := nativeui.BadgeNode("B", &nativeui.ViewStyle{Width: 40}, nil).WithID("chip").WithBindings(nativeui.ViewBindings{
		ActiveWhen:  &nativeui.LocalCondition{Key: "tab", Op: "eq", String: "b"},
		ActiveStyle: &nativeui.ViewStyle{Opacity: localFloat(0.5)},
	})
	die := nativeui.Box(nativeui.TextNode("?", nil)).WithID("die").WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{
			{Kind: "spin", DurationMs: 400, RotationDeg: 720},
			{Kind: "spring", DurationMs: 300, Scale: 1.2, OnComplete: &nativeui.LocalMutation{Key: "stage", Op: "set", String: "sprung"}},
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
	minus := nativeui.Box(nativeui.TextNode("-1", nil)).WithID("minus").
		OnMultiTap(nativeui.MultiTapAction{LocalMutation: &nativeui.LocalMutation{Key: "likes", Op: "decrement"}})
	return nativeui.VStack(4, counter, label, toggle, details, opener, sheet, tabs, chip, die, roll, stage, minus).WithID("root").
		WithLocalState("likes", nativeui.LocalStateVar{Type: "number", Number: likes, Reconcile: "server", Min: localFloat(0), Max: localFloat(7)}).
		WithLocalState("wifi", nativeui.LocalBool(false)).
		WithLocalState("open", nativeui.LocalBool(false)).
		WithLocalState("tab", nativeui.LocalString("a")).
		WithLocalState("stage", nativeui.LocalString("idle")).
		WithLocalState("rolls", nativeui.LocalNumber(0))
}

// TestAndroidViewLocalStateAndSequences runs ViewTree.java's LocalStore and
// SeqRunner on a JVM against Go-built trees, as the view tree host drives
// them: bindings, mutations with clamping and server reconciliation, local
// overlays, the new patch ops, and sequence completions with and without
// Reduce Motion.
func TestAndroidViewLocalStateAndSequences(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	pure := javaSectionBetween(t, string(body), "    static double applyRubberBand(", "\n}")
	raw := func(v any) string {
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}
	first, served := localAndroidTree(5), localAndroidTree(3)
	// A patch that adds a declaration and rebinds the label.
	patched := localAndroidTree(5)
	patched.LocalState["extra"] = nativeui.LocalString("x")
	patched.Children[1].Bindings = &nativeui.ViewBindings{TextTemplate: "{{extra}}/{{likes}}"}
	patch, ok := nativeui.DiffView(&first, &patched)
	if !ok || patch == nil {
		t.Fatal("expected a patch")
	}

	fixture := `import java.util.*;

class ViewLocalFixture {
` + viewFixtureJSONStubs + `
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static JSONObject find(JSONObject node, String id) {
        if (node == null) return null;
        if (id.equals(node.optString("id", ""))) return node;
        JSONArray kids = node.optJSONArray("children");
        for (int i = 0; kids != null && i < kids.length(); i++) {
            JSONObject hit = find(kids.optJSONObject(i), id);
            if (hit != null) return hit;
        }
        return null;
    }

    static List<JSONObject> anims(JSONObject node, List<JSONObject> out) {
        if (hasSequence(node)) out.add(node.optJSONObject("animation"));
        JSONArray kids = node.optJSONArray("children");
        for (int i = 0; kids != null && i < kids.length(); i++) anims(kids.optJSONObject(i), out);
        return out;
    }

    static final List<String> sent = new ArrayList<>();
    static LocalStore store;
    static JSONObject server;
    static JSONObject shown;

    static void show() { shown = store.resolve(server); }

    static boolean tap(String id) {
        JSONObject node = find(shown, id);
        boolean changed = store.apply(node.optJSONObject("localMutation"), null);
        if (changed) show();
        String action = node.optString("action", "");
        if (!action.isEmpty()) sent.add(action);
        return changed;
    }

    /** Runs the due completions as the host does, resolving after each change. */
    static void complete(SeqRunner runner, double now) {
        for (SeqRunner.Due d : runner.step(now)) {
            SeqRunner.Run run = runner.current(d);
            if (run == null) continue;
            JSONArray steps = run.anim.optJSONArray("sequence");
            JSONObject m = d.step < steps.length() ? steps.optJSONObject(d.step).optJSONObject("onComplete") : run.anim.optJSONObject("onComplete");
            if (store.apply(m, null)) {
                show();
                runner.sync(anims(shown, new ArrayList<>()), now, run.reduced);
            }
            if (d.step == steps.length()) sent.add(run.anim.optString("onCompleteAction", "") + ":" + run.anim.optJSONObject("onCompleteValues").optString("die", ""));
        }
    }

    public static void main(String[] args) {
        server = new JSONObject(` + raw(first) + `);
        check(usesLocal(server), "the tree uses local state");
        store = new LocalStore();
        store.sync(server);
        show();
        check("5 likes".equals(find(shown, "count").optString("text", "")), "first text: " + find(shown, "count"));
        check(find(shown, "details") == null, "details must wait for wifi");
        check("#root".equals(find(shown, "plus").optJSONObject("localMutation").optString("scope", "")), "mutations carry their scope");

        // A multi-tap's local mutation carries its scope like a tap's.
        JSONObject minus = find(shown, "minus").optJSONObject("gestures").optJSONObject("onMultiTap").optJSONObject("localMutation");
        check("#root".equals(minus.optString("scope", "")), "onMultiTap mutation carries no scope: " + minus);
        check(store.apply(minus, null), "onMultiTap mutation did not apply");
        show();
        check("4 likes".equals(find(shown, "count").optString("text", "")), "after a multi-tap: " + find(shown, "count"));

        // The optimistic counter changes at once and stops at Max.
        for (int i = 0; i < 4; i++) tap("plus");
        check("7 likes".equals(find(shown, "count").optString("text", "")), "after three taps: " + find(shown, "count"));
        check(sent.size() == 4 && sent.get(0).equals("like"), "sent " + sent);
        // An unchanged declaration keeps the local value; a new one from Go replaces it.
        store.sync(server);
        show();
        check("7 likes".equals(find(shown, "count").optString("text", "")), "unchanged declaration reset the count");
        server = new JSONObject(` + raw(served) + `);
        store.sync(server);
        show();
        check("3 likes".equals(find(shown, "count").optString("text", "")), "server value not taken: " + find(shown, "count"));

        // A switch writes its new state, which shows the row.
        check(store.apply(find(shown, "wifi").optJSONObject("localMutation"), new LocalValue("bool", true, 0, "")), "switch set");
        show();
        check(find(shown, "wifi").optBoolean("checked", false) && find(shown, "details") != null, "wifi on shows details");

        // A local key opens the sheet and its dismiss mutation closes it.
        tap("opener");
        check(find(shown, "sheet").optBoolean("open", false), "openKey opens the sheet");
        check(store.apply(find(shown, "sheet").optJSONObject("dismissLocalMutation"), null), "dismiss mutation");
        show();
        check(!find(shown, "sheet").optBoolean("open", false), "dismiss closes the sheet");

        // A picker selects the tab and styles the chip, keeping its own style.
        check(store.apply(find(shown, "tabs").optJSONObject("localMutation"), new LocalValue("string", false, 0, "b")), "pick b");
        show();
        JSONObject chipStyle = find(shown, "chip").optJSONObject("style");
        check("b".equals(find(shown, "tabs").optString("selected", "")) && chipStyle.optDouble("opacity", 1) == 0.5 &&
              chipStyle.optDouble("width", 0) == 40, "active style: " + find(shown, "chip"));
        check(!store.apply(find(shown, "tabs").optJSONObject("localMutation"), new LocalValue("number", false, 1, "")), "a wrong type does not apply");

        // A sequence with a trigger waits at rest, runs on the trigger and
        // completes each step, then the animation, then its action.
        SeqRunner runner = new SeqRunner();
        runner.sync(anims(shown, new ArrayList<>()), 0, false);
        check(!runner.running() && runner.pose("#die", 0) == null, "the die must wait for its trigger");
        tap("roll");
        runner.sync(anims(shown, new ArrayList<>()), 1000, false);
        check(runner.running(), "roll starts the sequence");
        double[] mid = runner.pose("#die", 1100);
        check(Math.abs(mid[1] - 180) < 1e-6, "a quarter of 720 degrees: " + mid[1]);
        complete(runner, 1750);
        check("sprung".equals(find(shown, "stage").optString("text", "")), "after the spring: " + find(shown, "stage"));
        check(!sent.contains("rolled:1"), "action before the end");
        complete(runner, 1600 + 450);
        check("done".equals(find(shown, "stage").optString("text", "")) && sent.get(sent.size() - 1).equals("rolled:1"),
              "end: " + find(shown, "stage") + " " + sent);
        check(!runner.running(), "finished sequence still runs");
        double[] fin = runner.pose("#die", 5000);
        check(Math.abs(fin[0] - 1.2) < 1e-9 && Math.abs(fin[5] - 0.6) < 1e-9, "final pose " + Arrays.toString(fin));
        // A retrigger replaces a run without its completions.
        tap("roll");
        runner.sync(anims(shown, new ArrayList<>()), 6000, false);
        tap("roll");
        runner.sync(anims(shown, new ArrayList<>()), 6100, false);
        int rolled = Collections.frequency(sent, "rolled:1");
        complete(runner, 6100 + 650);
        check(Collections.frequency(sent, "rolled:1") == rolled, "a replaced run completed: " + sent);

        // With Reduce Motion every completion runs at once, in order.
        server = new JSONObject(` + raw(first) + `);
        store = new LocalStore();
        store.sync(server);
        show();
        SeqRunner reduced = new SeqRunner();
        reduced.sync(anims(shown, new ArrayList<>()), 0, true);
        sent.clear();
        tap("roll");
        reduced.sync(anims(shown, new ArrayList<>()), 10, true);
        double[] still = reduced.pose("#die", 10);
        check(still[0] == 1 && still[1] == 0 && still[2] == 0 && Math.abs(still[5] - 0.6) < 1e-9, "reduced pose " + Arrays.toString(still));
        complete(reduced, 10);
        check("done".equals(find(shown, "stage").optString("text", "")) && sent.equals(Arrays.asList("rolled:1")),
              "reduced completions: " + find(shown, "stage") + " " + sent);
        check(!reduced.running(), "reduced sequence still runs");

        // set-local-state and set-bindings patch the declarations and bindings.
        JSONObject next = applyPatchToNode(new JSONObject(` + raw(first) + `), new JSONObject(` + raw(patch) + `));
        check(next != null, "patch returned null");
        LocalStore patchedStore = new LocalStore();
        patchedStore.sync(next);
        check("x/5".equals(find(patchedStore.resolve(next), "count").optString("text", "")), "patched text: " + find(patchedStore.resolve(next), "count"));

        check("0.30000000000000004".equals(new LocalValue("number", false, 0.1 + 0.2, "").text()), "number text matches Go");
        System.out.println("PASS");
    }
` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewLocalFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("view local fixture failed: %v\n%s", err, out)
	}
}

// TestAndroidViewValueControlsSendTheirOwnAction runs ViewTree.java's
// slider commit and picker choose on a JVM. Their LocalMutation re-renders
// the tree, which replaces the control's mounted node. The fixture's
// runLocal puts a sibling's node there, so a control that reads its node
// after the local change sends the sibling's action and values. It also
// runs an overlay's dismiss and the Reduce Motion read.
func TestAndroidViewValueControlsSendTheirOwnAction(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	pure := javaSectionBetween(t, source, "    static double applyRubberBand(", "\n}")
	commit := javaSectionBetween(t, source, "        void commit() {", "\n        }\n") + "\n        }\n"
	choose := javaSectionBetween(t, source, "        private void choose(String value) {", "\n        }\n") + "\n        }\n"
	send := javaSectionBetween(t, source, "    private void sendValue(JSONObject node, String action, String value) {", "\n    }\n") + "\n    }\n"
	dismiss := javaSectionBetween(t, source, "        boolean dismiss() {", "\n        }\n") + "\n        }\n"
	reduced := javaSectionBetween(t, source, "    private boolean isReducedMotion() {", "\n    }\n") + "\n    }\n"
	node := func(action, id string, local bool, disabled bool) string {
		v := map[string]any{"action": action, "values": map[string]string{"id": id}}
		if local {
			v["localMutation"] = map[string]string{"key": "tip", "op": "set", "scope": "#root"}
		}
		if disabled {
			v["disabled"] = true
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}

	overlay := strconv.Quote(`{"kind":"overlay","dismissAction":"closed","values":{"id":"sheet"},"dismissLocalMutation":{"key":"open","op":"set","scope":"#root"}}`)
	fixture := `import java.util.*;
import java.util.function.BiConsumer;

class ViewValueControlFixture {
` + viewFixtureJSONStubs + `
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static final class MountedNode {
        JSONObject node;
        MountedNode(JSONObject node) { this.node = node; }
    }

    final List<String> sent = new ArrayList<>();
    final List<Map<String, String>> sentValues = new ArrayList<>();
    final BiConsumer<String, Map<String, String>> onAction = (name, values) -> { sent.add(name); sentValues.add(values); };
    final List<JSONObject> locals = new ArrayList<>();
    MountedNode shared;
    JSONObject sibling;

    /** Stands in for the local re-render: the sibling takes over the pressed control's mounted node. */
    boolean runLocal(JSONObject m, LocalValue control) {
        if (m == null) return false;
        locals.add(m);
        if (shared != null && sibling != null) shared.node = sibling;
        return true;
    }

    static Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj == null) return out;
        for (Map.Entry<String, Object> e : obj.map.entrySet()) out.put(e.getKey(), String.valueOf(e.getValue()));
        return out;
    }

    final class SliderControl {
        MountedNode mounted;
        Double lastSent;
        double next;
        double value() { return next; }
` + commit + `    }

    final class PickerControl {
        MountedNode mounted;
        String selected = "";
` + choose + `    }

    final class OverlayLayer {
        MountedNode mounted;
        boolean open, dismissible = true;
` + dismiss + `    }

    static final class Context {
        Object getContentResolver() { return null; }
    }
    static final class Settings {
        static final class Global {
            static final String ANIMATOR_DURATION_SCALE = "animator_duration_scale";
            static float scale = 1f;
            static float getFloat(Object resolver, String name, float fallback) { return scale; }
        }
    }
    final Context context = new Context();
` + reduced + `

` + send + `
    void expect(String action, String id, String value, String msg) {
        check(sent.size() == 1 && action.equals(sent.get(0)), msg + ": sent " + sent);
        check(id.equals(sentValues.get(0).get("id")) && value.equals(sentValues.get(0).get("value")), msg + ": values " + sentValues);
    }

    public static void main(String[] args) {
        ViewValueControlFixture f = new ViewValueControlFixture();
        JSONObject tip = new JSONObject(` + node("like", "tip", true, false) + `);
        JSONObject acct = new JSONObject(` + node("delete", "acct", false, false) + `);

        // A slider whose local change hides it sends its own action and values.
        ViewValueControlFixture.SliderControl slider = f.new SliderControl();
        slider.mounted = new MountedNode(tip);
        f.shared = slider.mounted;
        f.sibling = acct;
        slider.next = 7;
        slider.commit();
        check(f.locals.size() == 1 && f.locals.get(0) == tip.optJSONObject("localMutation"), "slider local: " + f.locals.size());
        f.expect("like", "tip", "7", "slider");

        // So does a picker.
        f.sent.clear();
        f.sentValues.clear();
        f.locals.clear();
        ViewValueControlFixture.PickerControl picker = f.new PickerControl();
        picker.mounted = new MountedNode(tip);
        f.shared = picker.mounted;
        picker.selected = "a";
        picker.choose("b");
        check(f.locals.size() == 1, "picker local: " + f.locals.size());
        f.expect("like", "tip", "b", "picker");

        // A disabled control runs neither its local change nor its action.
        f.sent.clear();
        f.locals.clear();
        JSONObject off = new JSONObject(` + node("like", "tip", true, true) + `);
        slider.mounted = new MountedNode(off);
        f.shared = slider.mounted;
        slider.next = 9;
        slider.commit();
        picker.mounted = new MountedNode(off);
        f.shared = picker.mounted;
        picker.choose("c");
        check(f.locals.isEmpty() && f.sent.isEmpty(), "disabled controls acted: " + f.locals + " " + f.sent);

        // A closed overlay does not dismiss; an open one runs its mutation and
        // action, its own even when the re-render replaces its mounted node.
        JSONObject sheet = new JSONObject(` + overlay + `);
        ViewValueControlFixture.OverlayLayer layer = f.new OverlayLayer();
        layer.mounted = new MountedNode(sheet);
        f.shared = layer.mounted;
        f.sibling = new JSONObject(` + strconv.Quote(`{"kind":"overlay","dismissAction":"delete","values":{"id":"acct"}}`) + `);
        check(!layer.dismiss() && f.locals.isEmpty() && f.sent.isEmpty(), "a closed overlay dismissed: " + f.sent);
        layer.open = true;
        check(layer.dismiss() && f.locals.size() == 1 && f.sent.equals(List.of("closed")), "an open overlay did not dismiss: " + f.sent);
        check("sheet".equals(f.sentValues.get(f.sentValues.size() - 1).get("id")), "overlay values: " + f.sentValues);

        // An animator duration scale of 0 is Reduce Motion; any other is not.
        Settings.Global.scale = 0f;
        check(f.isReducedMotion(), "scale 0 is Reduce Motion");
        Settings.Global.scale = 0.5f;
        check(!f.isReducedMotion(), "scale 0.5 is not Reduce Motion");
        System.out.println("PASS");
    }
` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewValueControlFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("value control fixture failed: %v\n%s", err, out)
	}
}

// TestAndroidViewLocalStoreAndRunnerGuards runs ViewTree.java's LocalStore
// and SeqRunner on a JVM against hand-written trees, pinning the clamps,
// the forgetting of undeclared keys and scopes, the type checks, and the
// dropping of completions owed by a replaced or removed run.
func TestAndroidViewLocalStoreAndRunnerGuards(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	pure := javaSectionBetween(t, string(body), "    static double applyRubberBand(", "\n}")
	tree := func(state map[string]any) string {
		v := map[string]any{"kind": "vstack", "id": "root", "children": []any{
			map[string]any{"kind": "switch", "id": "sw", "checked": true, "bindings": map[string]any{"checkedKey": "n"}},
		}}
		if state != nil {
			v["localState"] = state
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}
	decls := func(over map[string]any) map[string]any {
		out := map[string]any{
			"big":  map[string]any{"type": "number", "number": 9e8},
			"n":    map[string]any{"type": "number", "number": 2, "min": 1, "max": 5},
			"flag": map[string]any{"type": "bool"},
		}
		for k, v := range over {
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out
	}
	anim := func(duration int, trigger string) string {
		out, err := json.Marshal(map[string]any{"runKey": "#die", "triggerKey": "rolls", "triggerValue": trigger,
			"sequence": []any{map[string]any{"kind": "spin", "durationMs": duration}, map[string]any{"kind": "spin", "durationMs": 100}}})
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}

	fixture := `import java.util.*;

class ViewLocalGuardFixture {
` + viewFixtureJSONStubs + `
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static JSONObject m(String key, String op, double number) {
        JSONObject out = new JSONObject();
        out.put("key", key);
        out.put("op", op);
        out.put("number", number);
        out.put("scope", "#root");
        return out;
    }

    static double n(LocalStore store, String key) {
        LocalValue v = store.value("#root", key);
        check(v != null, "no value for " + key);
        return v.number;
    }

    public static void main(String[] args) {
        LocalStore store = new LocalStore();
        JSONObject first = new JSONObject(` + tree(decls(nil)) + `);
        store.sync(first);

        // Mutations stop at ±1e9 and at a declared min and max.
        check(store.apply(m("big", "increment", 5e8), null) && n(store, "big") == 1e9, "increment past 1e9: " + n(store, "big"));
        for (int i = 0; i < 3; i++) store.apply(m("big", "decrement", 7e8), null);
        check(n(store, "big") == -1e9, "decrement past -1e9: " + n(store, "big"));
        check(store.apply(m("n", "decrement", 10), null) && n(store, "n") == 1, "min: " + n(store, "n"));
        check(store.apply(m("n", "increment", 10), null) && n(store, "n") == 5, "max: " + n(store, "n"));
        check(!store.apply(m("n", "toggle", 0), null), "a toggle on a number must not apply");

        // A bound key of the wrong type leaves Go's value.
        JSONObject sw = store.resolve(first).optJSONArray("children").optJSONObject(0);
        check(sw.optBoolean("checked", false), "a number key unchecked the switch: " + sw);

        // A narrower max clamps the kept value; an undeclared key is forgotten.
        check(store.apply(m("flag", "toggle", 0), null), "flag toggles");
        store.sync(new JSONObject(` + tree(decls(map[string]any{"n": map[string]any{"type": "number", "number": 2, "min": 1, "max": 3}, "flag": nil})) + `));
        check(n(store, "n") == 3, "sync clamp: " + n(store, "n"));
        check(store.value("#root", "flag") == null, "an undeclared key is forgotten");
        store.sync(first);
        check(!store.value("#root", "flag").bool, "a key declared again starts from its declared value");

        // A scope that declares nothing is forgotten.
        store.sync(new JSONObject(` + tree(nil) + `));
        check(store.value("#root", "n") == null, "a scope without declarations is forgotten");
        store.sync(first);
        check(n(store, "n") == 2, "a scope declared again starts from its declared values: " + n(store, "n"));

        // A type change restarts the value.
        store.apply(m("flag", "toggle", 0), null);
        store.sync(new JSONObject(` + tree(decls(map[string]any{"flag": map[string]any{"type": "string", "string": "x"}})) + `));
        LocalValue flag = store.value("#root", "flag");
        check("string".equals(flag.type) && "x".equals(flag.string), "type change kept " + flag.type);

        // A spec change drops the completions the old run owes, even for a
        // sequence that waits for its trigger.
        SeqRunner runner = new SeqRunner();
        runner.sync(List.of(new JSONObject(` + anim(100, "number:0") + `)), 0, false);
        check(!runner.running(), "a triggered sequence waits");
        runner.sync(List.of(new JSONObject(` + anim(100, "number:1") + `)), 0, false);
        List<SeqRunner.Due> due = runner.step(150);
        check(due.size() == 1 && runner.current(due.get(0)) != null, "the first step is due: " + due.size());
        runner.sync(List.of(new JSONObject(` + anim(120, "number:1") + `)), 150, false);
        check(runner.current(due.get(0)) == null, "a completion of a replaced run is still current");

        // A run whose node leaves the tree is pruned.
        runner.sync(List.of(new JSONObject(` + anim(120, "number:2") + `)), 150, false);
        check(runner.running(), "a new trigger starts the run");
        runner.sync(List.of(), 160, false);
        check(!runner.running() && runner.runs.isEmpty(), "a removed run is kept");
        System.out.println("PASS");
    }
` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewLocalGuardFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("local guard fixture failed: %v\n%s", err, out)
	}
}

// TestAndroidViewHiddenControlKeepsItsSlot runs ViewTree.java's LocalStore,
// reconcileChildList and focus hand-off on a JVM against resolved trees. A
// focused unkeyed control that hides itself must not give its mounted view
// to the next unkeyed sibling, and focus must move to a view with no
// action: the open overlay that held the control, or else the view's root.
// Go adding or removing a keyed sibling before a focused unkeyed text input
// must leave the input its view, its typed text and focus, on a tree with
// local state and on a plain one.
func TestAndroidViewHiddenControlKeepsItsSlot(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	pure := javaSectionBetween(t, source, "    static double applyRubberBand(", "\n}")
	reconcile := javaSectionBetween(t, source, "    private void discardMountedSubtree(", "    private void syncContainerChildren(")
	tree := func(children ...map[string]any) string {
		out, err := json.Marshal(map[string]any{"kind": "vstack", "id": "root",
			"localState": map[string]any{"tip": map[string]any{"type": "bool", "bool": true}}, "children": children})
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}
	hideTip := map[string]any{"kind": "button", "label": "Hide tip", "localMutation": map[string]any{"key": "tip", "op": "toggle"},
		"bindings": map[string]any{"visible": map[string]any{"key": "tip", "op": "truthy"}}}
	deleteAcct := map[string]any{"kind": "button", "label": "Delete account", "action": "delete"}
	hiddenDelete := map[string]any{"kind": "button", "label": "Delete account", "action": "delete",
		"bindings": map[string]any{"visible": map[string]any{"key": "tip", "op": "falsy"}}}
	showMore := map[string]any{"kind": "button", "label": "More", "localMutation": map[string]any{"key": "tip", "op": "toggle"}}
	plain := func(children ...map[string]any) string {
		out, err := json.Marshal(map[string]any{"kind": "vstack", "id": "root", "children": children})
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}
	saved := map[string]any{"kind": "text", "id": "banner", "text": "Saved"}
	taken := map[string]any{"kind": "text", "id": "error", "text": "Name is taken"}
	name := map[string]any{"kind": "text-input", "label": "Name", "value": "Ada", "action": "save"}
	save := map[string]any{"kind": "button", "label": "Save", "action": "save"}

	fixture := `import java.util.*;

class ViewSlotFixture {
` + viewFixtureJSONStubs + `
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static View focused;
    static class View {
        View parent;
        boolean focusable, inTouchMode;
        String text = "";
        Object getParent() { return parent; }
        boolean hasFocus() { return focused == this; }
        void setFocusableInTouchMode(boolean f) { inTouchMode = f; focusable |= f; }
        boolean requestFocus() {
            if (!focusable) return false;
            focused = this;
            return true;
        }
    }
    static final class OverlayLayer extends View {
        boolean open = true;
        OverlayLayer() { focusable = true; }
    }
    final View root = new View();

    static final class MountedNode {
        JSONObject node;
        final View view = new View();
        final List<MountedNode> children = new ArrayList<>();
        MountedNode(JSONObject node) { this.node = node; view.focusable = true; }
    }

    /** Patches a node of the same kind and ID in place, as ViewTree does, or mounts a new one. */
    MountedNode reconcileNode(MountedNode existing, JSONObject next) {
        if (existing != null && existing.node.optString("kind", "box").equals(next.optString("kind", "box"))
                && existing.node.optString("id", "").equals(next.optString("id", ""))) {
            existing.node = next;
            return existing;
        }
        if (existing != null) discardMountedSubtree(existing);
        return new MountedNode(next);
    }

    void cancelSubtreeMotionAndScrubs(MountedNode m) {}

` + reconcile + `
    List<MountedNode> mount(List<MountedNode> existing, LocalStore store, JSONObject tree, View parent) {
        List<MountedNode> out = reconcileChildList(existing, store.resolve(tree).optJSONArray("children"));
        for (MountedNode m : out) m.view.parent = parent;
        return out;
    }

    /** Go removes, then inserts, a keyed sibling before a focused unkeyed text input. */
    void keyedSiblingBeforeFocusedInput(String name, LocalStore store, JSONObject withBanner, JSONObject without, JSONObject withError, View parent) {
        java.util.function.BiFunction<List<MountedNode>, JSONObject, List<MountedNode>> mount = (existing, tree) -> {
            if (store == null) return reconcileChildList(existing, tree.optJSONArray("children"));
            store.sync(tree);
            return mount(existing, store, tree, parent);
        };
        List<MountedNode> form = mount.apply(new ArrayList<>(), withBanner);
        check(form.size() == 3, name + ": form mount " + form.size());
        MountedNode input = form.get(1);
        input.view.text = "Ada Lovelace";
        check(input.view.requestFocus(), name + ": the input takes focus");
        List<MountedNode> removed = mount.apply(form, without);
        check(removed.size() == 2 && removed.get(0) == input, name + ": the input lost its view when a keyed sibling was removed");
        check(removed.get(1) == form.get(2), name + ": Save lost its view when a keyed sibling was removed");
        check(focused == input.view && "Ada Lovelace".equals(input.view.text), name + ": the input lost focus or text when a keyed sibling was removed");
        List<MountedNode> inserted = mount.apply(removed, withError);
        check(inserted.size() == 3 && inserted.get(1) == input, name + ": the input lost its view when a keyed sibling was inserted");
        check(focused == input.view && "Ada Lovelace".equals(input.view.text), name + ": the input lost focus or text when a keyed sibling was inserted");
    }

    public static void main(String[] args) {
        ViewSlotFixture f = new ViewSlotFixture();
        View stack = new View();
        stack.parent = f.root;

        // A focused unkeyed control hides itself. The unkeyed Delete account button after
        // it keeps its own mounted view, and focus moves to the root, not to Delete account.
        JSONObject hide = new JSONObject(` + tree(hideTip, deleteAcct) + `);
        LocalStore store = new LocalStore();
        store.sync(hide);
        List<MountedNode> first = f.mount(new ArrayList<>(), store, hide, stack);
        check(first.size() == 2 && "Hide tip".equals(first.get(0).node.optString("label", "")), "first mount: " + first.size());
        first.get(0).view.requestFocus();
        check(store.apply(store.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null), "the tip toggles");
        List<MountedNode> second = f.mount(first, store, hide, stack);
        check(second.size() == 1 && second.get(0) == first.get(1), "Delete account took over the hidden control's view");
        check(!"delete".equals(first.get(0).node.optString("action", "")), "the hidden control's view now sends delete");
        check(focused == f.root && f.root.inTouchMode, "focus did not move to the root");

        // A control that shows an earlier unkeyed sibling keeps its own view and focus.
        JSONObject more = new JSONObject(` + tree(hiddenDelete, showMore) + `);
        LocalStore moreStore = new LocalStore();
        moreStore.sync(more);
        List<MountedNode> before = f.mount(new ArrayList<>(), moreStore, more, stack);
        check(before.size() == 1 && "More".equals(before.get(0).node.optString("label", "")), "More alone: " + before.size());
        before.get(0).view.requestFocus();
        check(moreStore.apply(moreStore.resolve(more).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null), "More toggles");
        List<MountedNode> after = f.mount(before, moreStore, more, stack);
        check(after.size() == 2 && after.get(1) == before.get(0), "More lost its view to Delete account");
        check("More".equals(before.get(0).node.optString("label", "")) && focused == before.get(0).view, "More's view was rebound or lost focus");

        // Inside an open overlay, focus moves to the overlay, so Escape and Back still reach it.
        OverlayLayer layer = new OverlayLayer();
        View panel = new View();
        panel.parent = layer;
        LocalStore sheetStore = new LocalStore();
        sheetStore.sync(hide);
        List<MountedNode> inSheet = f.mount(new ArrayList<>(), sheetStore, hide, panel);
        inSheet.get(0).view.requestFocus();
        sheetStore.apply(sheetStore.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null);
        f.mount(inSheet, sheetStore, hide, panel);
        check(focused == layer, "focus did not move to the open overlay");

        // A closed overlay is not a focus target.
        layer.open = false;
        check(sheetStore.apply(new JSONObject("{\"key\":\"tip\",\"op\":\"toggle\",\"scope\":\"#root\"}"), null), "the tip toggles back");
        List<MountedNode> shown = f.mount(new ArrayList<>(), sheetStore, hide, panel);
        check(shown.size() == 2, "the tip shows again: " + shown.size());
        shown.get(0).view.requestFocus();
        sheetStore.apply(sheetStore.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null);
        f.mount(shown, sheetStore, hide, panel);
        check(focused == f.root, "focus went to a closed overlay");

        // A keyed sibling Go adds or removes before a focused unkeyed text input
        // leaves the input its view, text and focus.
        f.keyedSiblingBeforeFocusedInput("local state", new LocalStore(),
            new JSONObject(` + tree(saved, name, save) + `), new JSONObject(` + tree(name, save) + `),
            new JSONObject(` + tree(taken, name, save) + `), stack);
        f.keyedSiblingBeforeFocusedInput("plain tree", null,
            new JSONObject(` + plain(saved, name, save) + `), new JSONObject(` + plain(name, save) + `),
            new JSONObject(` + plain(taken, name, save) + `), stack);
        System.out.println("PASS");
    }
` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewSlotFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("slot fixture failed: %v\n%s", err, out)
	}
}
