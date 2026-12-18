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

// TestAndroidViewPrimitivePatchOps runs ViewTree.java's static patch and number
// helpers on a JVM against Go-built trees: the set-image, set-value,
// set-slider, set-picker and set-open ops DiffView sends must turn the old
// tree into the new one, and slider values must snap and print as Go does.
func TestAndroidViewPrimitivePatchOps(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	pure := javaSectionBetween(t, string(body), "    static double applyRubberBand(", "\n}")

	options := []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "m", Label: "Medium"}}
	build := func(after bool) nativeui.View {
		image := nativeui.ImageNode("asset:cover", "cover", "Cover").WithID("cover")
		input := nativeui.TextInputNode("Name", "Ada", "Your name", "save", nil).WithID("name")
		slider := nativeui.SliderNode("Volume", 0.25, 0, 1, 0.05, "volume", nil).WithID("volume")
		picker := nativeui.PickerNode("Size", options, "s", "", "size", nil).WithID("size")
		overlay := nativeui.OverlayNode(false, "center", "", nativeui.TextNode("Hello", nil)).WithID("dialog")
		if after {
			image.ImageSource = "https://example.com/cover.png"
			image.ContentMode = ""
			image.PlaceholderHex = "#336699"
			input.Value = "Grace"
			input.Placeholder = ""
			input.Secure = true
			input.Keyboard = "email"
			input.MaxLength = 40
			input.ChangeAction = "draft"
			slider.SliderValue = 7
			slider.Min = -10
			slider.Max = 10
			slider.Step = 0.5
			picker.Options = append(options, nativeui.ViewPickerOption{Value: "l", Label: "Large"})
			picker.Selected = "l"
			overlay.Open = true
			overlay.BackdropHex = "#00000080"
			overlay.DismissAction = "close"
		}
		return nativeui.VStack(8, image, input, slider, picker, overlay).WithID("root")
	}
	before, after := build(false), build(true)
	patch, ok := nativeui.DiffView(&before, &after)
	if !ok || patch == nil {
		t.Fatal("expected a patch from DiffView")
	}
	sent := map[string]bool{}
	for _, op := range patch.Ops {
		sent[op.Op] = true
	}
	for _, want := range []string{"set-image", "set-value", "set-slider", "set-picker", "set-open"} {
		if !sent[want] {
			t.Fatalf("DiffView sent no %s op: %+v", want, patch.Ops)
		}
	}
	// The reverse patch clears what the forward one set.
	back, ok := nativeui.DiffView(&after, &before)
	if !ok || back == nil {
		t.Fatal("expected a reverse patch from DiffView")
	}
	raw := func(v any) string {
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(out))
	}

	fixture := `import java.util.*;

class ViewPrimitiveFixture {
` + viewFixtureJSONStubs + `
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    public static void main(String[] args) {
        JSONObject before = new JSONObject(` + raw(before) + `);
        JSONObject after = new JSONObject(` + raw(after) + `);
        JSONObject next = applyPatchToNode(before, new JSONObject(` + raw(patch) + `));
        check(next != null, "forward patch returned null");
        check(same(next, after), "forward patch mismatch:\n" + next + "\n" + after);
        JSONObject undone = applyPatchToNode(next, new JSONObject(` + raw(back) + `));
        check(undone != null && same(undone, before), "reverse patch mismatch:\n" + undone + "\n" + before);

        check(applyPatchToNode(before, new JSONObject("{\"ops\":[{\"op\":\"set-open\",\"path\":[4]}]}")) == null,
            "set-open without open must be rejected");
        JSONObject closed = applyPatchToNode(next, new JSONObject("{\"ops\":[{\"op\":\"set-open\",\"path\":[4],\"open\":false}]}"));
        JSONObject dialog = closed.optJSONArray("children").optJSONObject(4);
        check(!dialog.has("open") && !dialog.has("dismissAction") && !dialog.has("backdropHex"), "closing clears the overlay fields: " + dialog);

        check(snapViewSlider(0.37, 0, 1, 0.1) == 0.4, "snap 0.37 to 0.4");
        check(snapViewSlider(7.3, -10, 10, 0.5) == 7.5, "snap 7.3 to 7.5");
        check(snapViewSlider(42, 0, 10, 0) == 10, "clamp to max");
        check(snapViewSlider(0.1 + 0.2, 0, 1, 0.1) == 0.3, "step noise must round away");
        check("2".equals(formatViewNumber(2)) && "-0.5".equals(formatViewNumber(-0.5)) && "0.75".equals(formatViewNumber(0.75)),
            "formatViewNumber prints like Go: " + formatViewNumber(2) + " " + formatViewNumber(-0.5));
        check("0.30000000000000004".equals(formatViewNumber(0.1 + 0.2)), "formatViewNumber keeps every digit Go keeps");
        System.out.println("PASS");
    }

    static boolean same(Object a, Object b) {
        if (a instanceof Number && b instanceof Number) return ((Number) a).doubleValue() == ((Number) b).doubleValue();
        if (a instanceof JSONObject && b instanceof JSONObject) {
            Map<String, Object> x = ((JSONObject) a).map, y = ((JSONObject) b).map;
            if (!x.keySet().equals(y.keySet())) return false;
            for (String k : x.keySet()) if (!same(x.get(k), y.get(k))) return false;
            return true;
        }
        if (a instanceof JSONArray && b instanceof JSONArray) {
            List<Object> x = ((JSONArray) a).items, y = ((JSONArray) b).items;
            if (x.size() != y.size()) return false;
            for (int i = 0; i < x.size(); i++) if (!same(x.get(i), y.get(i))) return false;
            return true;
        }
        return Objects.equals(a, b);
    }
` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewPrimitiveFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("view primitive fixture failed: %v\n%s", err, out)
	}
	src := string(body)
	if !strings.Contains(src, `node.optDouble("sliderValue", 0)`) {
		t.Fatal("Android SliderControl.configure must default omitted sliderValue to 0, not min")
	}
	if strings.Contains(src, `source.hashCode()`) || !strings.Contains(src, `final String key = source;`) {
		t.Fatal("Android image cache must key by the complete source string, not hashCode")
	}
	if !strings.Contains(src, `syncOverlayVisibility(rootMounted, true, newlyMounted)`) {
		t.Fatal("Android syncOverlays must propagate ancestor overlay visibility to nested overlays")
	}
}

// viewFixtureJSONStubs is a small org.json stand-in for running ViewTree.java's
// static helpers on a JVM.
const viewFixtureJSONStubs = `    static class JSONException extends RuntimeException {
        JSONException(String msg) { super(msg); }
    }
    static class JSONObject {
        final LinkedHashMap<String, Object> map = new LinkedHashMap<>();
        JSONObject() {}
        JSONObject(String raw) {
            Object parsed = parse(raw, new int[] { 0 });
            if (!(parsed instanceof JSONObject)) throw new JSONException("expected object");
            map.putAll(((JSONObject) parsed).map);
        }
        boolean has(String k) { return map.containsKey(k); }
        Object opt(String k) { return map.get(k); }
        Iterator<String> keys() { return new ArrayList<>(map.keySet()).iterator(); }
        JSONObject put(String k, Object v) { map.put(k, v); return this; }
        Object remove(String k) { return map.remove(k); }
        String optString(String k, String fb) { Object v = map.get(k); return v instanceof String ? (String) v : fb; }
        boolean optBoolean(String k, boolean fb) { Object v = map.get(k); return v instanceof Boolean ? (Boolean) v : fb; }
        int optInt(String k, int fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
        double optDouble(String k, double fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).doubleValue() : fb; }
        JSONObject optJSONObject(String k) { Object v = map.get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
        JSONArray optJSONArray(String k) { Object v = map.get(k); return v instanceof JSONArray ? (JSONArray) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("{");
            for (Map.Entry<String, Object> e : map.entrySet()) {
                if (sb.length() > 1) sb.append(',');
                quote(sb, e.getKey());
                sb.append(':');
                write(sb, e.getValue());
            }
            return sb.append('}').toString();
        }
    }
    static class JSONArray {
        final List<Object> items = new ArrayList<>();
        int length() { return items.size(); }
        Object get(int i) { return items.get(i); }
        JSONArray put(Object v) { items.add(v); return this; }
        // Like Android's org.json, an index past the end pads the array with
        // nulls and a negative index throws IndexOutOfBoundsException (from
        // List.set), which is not a JSONException.
        JSONArray put(int i, Object v) {
            while (items.size() <= i) items.add(null);
            items.set(i, v);
            return this;
        }
        int optInt(int i, int fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof Number ? ((Number) v).intValue() : fb; }
        String optString(int i, String fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof String ? (String) v : fb; }
        JSONObject optJSONObject(int i) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof JSONObject ? (JSONObject) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("[");
            for (int i = 0; i < items.size(); i++) {
                if (i > 0) sb.append(',');
                write(sb, items.get(i));
            }
            return sb.append(']').toString();
        }
    }
    static void quote(StringBuilder sb, String s) {
        sb.append('"');
        for (char c : s.toCharArray()) {
            if (c == '"' || c == '\\') sb.append('\\');
            sb.append(c);
        }
        sb.append('"');
    }
    static void write(StringBuilder sb, Object v) {
        if (v == null) sb.append("null");
        else if (v instanceof String) quote(sb, (String) v);
        else sb.append(v);
    }
    static void skip(String s, int[] p) {
        while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
    }
    static Object parse(String s, int[] p) {
        skip(s, p);
        char c = s.charAt(p[0]);
        if (c == '{') {
            p[0]++;
            JSONObject obj = new JSONObject();
            while (true) {
                skip(s, p);
                if (s.charAt(p[0]) == '}') { p[0]++; return obj; }
                if (s.charAt(p[0]) == ',') { p[0]++; continue; }
                String key = (String) parse(s, p);
                skip(s, p);
                p[0]++;
                obj.put(key, parse(s, p));
            }
        }
        if (c == '[') {
            p[0]++;
            JSONArray arr = new JSONArray();
            while (true) {
                skip(s, p);
                if (s.charAt(p[0]) == ']') { p[0]++; return arr; }
                if (s.charAt(p[0]) == ',') { p[0]++; continue; }
                arr.put(parse(s, p));
            }
        }
        if (c == '"') {
            StringBuilder out = new StringBuilder();
            p[0]++;
            while (s.charAt(p[0]) != '"') {
                char ch = s.charAt(p[0]++);
                if (ch != '\\') { out.append(ch); continue; }
                char esc = s.charAt(p[0]++);
                switch (esc) {
                    case 'n': out.append('\n'); break;
                    case 't': out.append('\t'); break;
                    case 'u': out.append((char) Integer.parseInt(s.substring(p[0], p[0] + 4), 16)); p[0] += 4; break;
                    default: out.append(esc); break;
                }
            }
            p[0]++;
            return out.toString();
        }
        if (s.startsWith("true", p[0])) { p[0] += 4; return Boolean.TRUE; }
        if (s.startsWith("false", p[0])) { p[0] += 5; return Boolean.FALSE; }
        if (s.startsWith("null", p[0])) { p[0] += 4; return null; }
        int start = p[0];
        while (p[0] < s.length() && "+-0123456789.eE".indexOf(s.charAt(p[0])) >= 0) p[0]++;
        return Double.parseDouble(s.substring(start, p[0]));
    }
`
