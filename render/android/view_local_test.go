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
	return nativeui.VStack(4, counter, label, toggle, details, opener, sheet, tabs, chip, die, roll, stage).WithID("root").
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

        // The optimistic counter changes at once and stops at Max.
        for (int i = 0; i < 3; i++) tap("plus");
        check("7 likes".equals(find(shown, "count").optString("text", "")), "after three taps: " + find(shown, "count"));
        check(sent.size() == 3 && sent.get(0).equals("like"), "sent " + sent);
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
