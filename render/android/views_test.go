package android_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

var updateFoldTable = flag.Bool("update-fold-table", false, "regenerate SimpleFoldTable.java from Go's Unicode tables")

func localFloat(v float64) *float64 { return &v }

func runViewPureJava(t *testing.T, name, extraImports, body string) {
	t.Helper()
	pure := javaSectionBetween(t, readAndroidSrc(t, "ViewTree.java"), "    static double applyRubberBand(", "\n}")
	prog := "import java.util.*;\n" + extraImports + "\nclass " + name + " {\n" +
		viewFixtureJSONStubs +
		"    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }\n" +
		body + "\n" + pure + "\n}\n"
	runSingleJava(t, name, prog)
}

func TestOverlayPanelFollowsScreenTheme(t *testing.T) {
	t.Parallel()
	surface := javaSectionBetween(t, readAndroidSrc(t, "ViewTree.java"), "        private int surfaceColor() {", "        void setOpen(")
	theme := strings.Index(surface, "themeCanvasColor(currentTheme)")
	system := strings.Index(surface, "android.R.attr.colorBackground")
	if theme < 0 || system < 0 || theme > system {
		t.Errorf("an unstyled overlay panel must take the screen theme's canvas before the system background:\n%s", surface)
	}
}

func TestSimpleFoldTable(t *testing.T) {
	const name = "SimpleFoldTable.java"
	var from, to strings.Builder
	for r := rune(0); r <= unicode.MaxRune; r++ {
		lowest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			lowest = min(lowest, next)
		}
		if lowest != r {
			fmt.Fprintf(&from, "%d,", r)
			fmt.Fprintf(&to, "%d,", lowest)
		}
	}
	want := "package dev.gofastr.nativeui;\nfinal class SimpleFoldTable {\n" +
		"    static final int[] FROM = {" + from.String() + "};\n" +
		"    static final int[] TO = {" + to.String() + "};\n}\n"
	if *updateFoldTable {
		must(t, os.WriteFile(name, []byte(want), 0o644))
		return
	}
	if got := readAndroidSrc(t, name); got != want {
		t.Fatalf("%s differs from Go's Unicode %s folding table. Run go test ./render/android -run TestSimpleFoldTable -args -update-fold-table", name, unicode.Version)
	}
}

func TestAndroidScreenViewportJVM(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	activity := readAndroidSrc(t, "GofastrActivity.java")
	assertContainsAll(t, "GofastrActivity.java viewport/v1", activity,
		`caps.put("viewport/v1", "available");`,
		"addOnLayoutChangeListener(",
		"observeViewport();",
		`viewport == null ? "refresh-view" : "viewport"`,
		`omitUnknownCapability(hello, "viewport/v1", message)`,
		`advertised.remove("viewport/v1");`,
		`if (viewportEnabled && openViewport != null) { put(request, "viewport", openViewport.wire());`,
		`destroyed || !viewportEnabled || connection.isEmpty() || next == null || next.equals(reportedViewport)`,
		`foreground && !navigationPending`,
		`next.equals(screenViewport)`,
		"main.removeCallbacks(viewportReport);",
		"main.postDelayed(viewportReport, ScreenViewport.SETTLE_MILLIS);",
	)
	assertNotContainsAny(t, "GofastrActivity.java hello viewport", activity, `put(hello, "viewport"`, "attachHelloViewport(")

	dir := t.TempDir()
	files := writeJavaFiles(t, dir, orgJSONStubs)
	files = append(files, writeJavaFiles(t, dir, map[string]string{
		"dev/gofastr/nativeui/ScreenViewport.java": readAndroidSrc(t, "ScreenViewport.java"),
		"dev/gofastr/nativeui/JSON.java":           readAndroidSrc(t, "JSON.java"),
		"android/content/res/Configuration.java":   "package android.content.res;\npublic class Configuration { public int screenWidthDp, screenHeightDp, smallestScreenWidthDp; }\n",
		"android/util/DisplayMetrics.java":         "package android.util;\npublic class DisplayMetrics { public float density; }\n",
		"android/view/View.java":                   "package android.view;\npublic class View { public int width, height; public int getWidth() { return width; } public int getHeight() { return height; } }\n",
		"dev/gofastr/nativeui/ViewportCheck.java": `package dev.gofastr.nativeui;
import android.content.res.Configuration;
import android.util.DisplayMetrics;
import android.view.View;
import org.json.JSONObject;
public class ViewportCheck {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        Configuration phone = new Configuration(); phone.screenWidthDp = 411; phone.screenHeightDp = 891; phone.smallestScreenWidthDp = 411;
        DisplayMetrics metrics = new DisplayMetrics(); metrics.density = 2.625f;
        View window = new View();
        ScreenViewport early = ScreenViewport.of(window, phone, metrics, false);
        check(early.width == 411 && early.height == 891 && early.deviceClass.equals("phone"), "configuration fallback");
        check(early.orientation().equals("portrait") && early.sizeClass().equals("compact"), "phone classes");
        check(early.scale == 2.63, "scale rounds to hundredths: " + early.scale);

        window.width = 1080; window.height = 2340;
        ScreenViewport laidOut = ScreenViewport.of(window, phone, metrics, false);
        check(laidOut.width == 411 && laidOut.height == 891, "dp " + laidOut.width + "x" + laidOut.height);
        window.width = 1079;
        check(ScreenViewport.of(window, phone, metrics, false).equals(laidOut), "a sub-dp change is the same viewport");
        window.width = 2340; window.height = 1080;
        ScreenViewport rotated = ScreenViewport.of(window, phone, metrics, false);
        check(!rotated.equals(laidOut) && rotated.orientation().equals("landscape") && rotated.sizeClass().equals("expanded"), "rotation");

        Configuration tablet = new Configuration(); tablet.screenWidthDp = 1280; tablet.screenHeightDp = 800; tablet.smallestScreenWidthDp = 800;
        DisplayMetrics mdpi = new DisplayMetrics(); mdpi.density = 1f;
        ScreenViewport large = ScreenViewport.of(new View(), tablet, mdpi, false);
        check(large.deviceClass.equals("tablet") && large.sizeClass().equals("expanded"), "tablet");
        check(ScreenViewport.of(new View(), tablet, mdpi, true).deviceClass.equals("foldable"), "a hinge makes a foldable");

        DisplayMetrics ldpi = new DisplayMetrics(); ldpi.density = 0.75f;
        check(ScreenViewport.of(new View(), phone, ldpi, false).scale == 1.0, "density below one reports one");
        check(ScreenViewport.of(0f, 100f, 2f, 0, false) == null, "zero width");
        check(ScreenViewport.of(20000f, 100f, 2f, 0, false) == null, "too wide");
        check(ScreenViewport.of(Float.NaN, 100f, 2f, 0, false) == null, "NaN width");

        JSONObject wire = rotated.wire();
        check(wire.size() == 6, "wire " + wire);
        check(Integer.valueOf(2340 * 1000 / 2625).equals(wire.get("width")), "width " + wire.get("width"));
        check("landscape".equals(wire.get("orientation")) && "expanded".equals(wire.get("sizeClass")) && "phone".equals(wire.get("deviceClass")), "wire classes " + wire);
        check(Double.valueOf(2.63).equals(wire.get("scale")), "wire scale " + wire);
    }
}`,
	})...)
	runJavaClass(t, compileJava(t, dir, files), "dev.gofastr.nativeui.ViewportCheck", nil, nil)
}

func TestAndroidViewPatchRejectsMalformedOps(t *testing.T) {
	t.Parallel()
	const node = `{"kind":"text","text":"New"}`
	cases := map[string]string{
		"null op": `1`, "replace missing node": `{"op":"replace","path":[0]}`,
		"replace past end": `{"op":"replace","path":[2],"node":` + node + `}`, "replace negative": `{"op":"replace","path":[-1],"node":` + node + `}`,
		"remove missing index": `{"op":"remove","path":[]}`, "remove past end": `{"op":"remove","path":[],"index":2}`, "remove negative": `{"op":"remove","path":[],"index":-1}`,
		"insert missing index": `{"op":"insert","path":[],"node":` + node + `}`, "insert past end": `{"op":"insert","path":[],"index":3,"node":` + node + `}`,
		"insert negative": `{"op":"insert","path":[],"index":-1,"node":` + node + `}`, "insert missing node": `{"op":"insert","path":[],"index":0}`,
		"reorder short": `{"op":"reorder","path":[],"order":[1]}`, "reorder long": `{"op":"reorder","path":[],"order":[1,0,1]}`,
		"reorder duplicate": `{"op":"reorder","path":[],"order":[0,0]}`, "reorder out of range": `{"op":"reorder","path":[],"order":[0,2]}`,
		"unknown op": `{"op":"set-everything","path":[0]}`, "checked missing": `{"op":"set-checked","path":[0]}`,
		"disabled missing": `{"op":"set-disabled","path":[0]}`, "path past end": `{"op":"set-text","path":[2],"text":"Outside"}`,
	}
	var checks strings.Builder
	for name, op := range cases {
		patch := `{"ops":[{"op":"set-text","path":[0],"text":"Changed"},` + op + `]}`
		checks.WriteString("        reject(" + strconv.Quote(name) + ", " + strconv.Quote(patch) + ");\n")
	}
	runViewPureJava(t, "ViewPatchBoundsFixture", "", `
    static final String BASE = "{\"kind\":\"vstack\",\"id\":\"root\",\"children\":[{\"kind\":\"text\",\"text\":\"First\"},{\"kind\":\"text\",\"text\":\"Second\"}]}";
    static void reject(String name, String patch) {
        JSONObject out = applyPatchToNode(new JSONObject(BASE), new JSONObject(patch));
        if (out != null) throw new AssertionError(name + " was applied: " + out);
    }
    public static void main(String[] args) {
        JSONObject valid = applyPatchToNode(new JSONObject(BASE), new JSONObject(
            "{\"ops\":[{\"op\":\"set-text\",\"path\":[0],\"text\":\"Changed\"},{\"op\":\"reorder\",\"path\":[],\"order\":[1,0]},{\"op\":\"insert\",\"path\":[],\"index\":2,\"node\":`+strings.ReplaceAll(node, `"`, `\"`)+`}]}"));
        check(valid != null && valid.optJSONArray("children").length() == 3
            && "Changed".equals(valid.optJSONArray("children").optJSONObject(1).optString("text", "")), "valid patch failed: " + valid);
`+checks.String()+`        System.out.println("PASS");
    }`)
}

func TestAndroidViewPrimitivePatchOps(t *testing.T) {
	t.Parallel()
	options := []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "m", Label: "Medium"}}
	build := func(after bool) nativeui.View {
		image := nativeui.ImageNode("asset:cover", "cover", "Cover").WithID("cover")
		input := nativeui.TextInputNode("Name", "Ada", "Your name", "save", nil).WithID("name")
		slider := nativeui.SliderNode("Volume", 0.25, 0, 1, 0.05, "volume", nil).WithID("volume")
		picker := nativeui.PickerNode("Size", options, "s", "", "size", nil).WithID("size")
		overlay := nativeui.OverlayNode(false, "center", "", nativeui.TextNode("Hello", nil)).WithID("dialog")
		if after {
			image.ImageSource, image.ContentMode, image.PlaceholderHex = "https://example.com/cover.png", "", "#336699"
			input.Value, input.Placeholder, input.Secure, input.Keyboard, input.MaxLength, input.ChangeAction = "Grace", "", true, "email", 40, "draft"
			slider.SliderValue, slider.Min, slider.Max, slider.Step = 7, -10, 10, 0.5
			picker.Options = append(options, nativeui.ViewPickerOption{Value: "l", Label: "Large"})
			picker.Selected = "l"
			overlay.Open, overlay.BackdropHex, overlay.DismissAction = true, "#00000080", "close"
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
	back, ok := nativeui.DiffView(&after, &before)
	if !ok || back == nil {
		t.Fatal("expected a reverse patch from DiffView")
	}
	runViewPureJava(t, "ViewPrimitiveFixture", "", `
    public static void main(String[] args) {
        JSONObject before = new JSONObject(`+mustMarshalQuote(t, before)+`), after = new JSONObject(`+mustMarshalQuote(t, after)+`);
        JSONObject next = applyPatchToNode(before, new JSONObject(`+mustMarshalQuote(t, patch)+`));
        check(next != null && same(next, after), "forward patch mismatch:\n" + next + "\n" + after);
        JSONObject undone = applyPatchToNode(next, new JSONObject(`+mustMarshalQuote(t, back)+`));
        check(undone != null && same(undone, before), "reverse patch mismatch:\n" + undone + "\n" + before);
        check(applyPatchToNode(before, new JSONObject("{\"ops\":[{\"op\":\"set-open\",\"path\":[4]}]}")) == null, "set-open without open must be rejected");
        JSONObject dialog = applyPatchToNode(next, new JSONObject("{\"ops\":[{\"op\":\"set-open\",\"path\":[4],\"open\":false}]}")).optJSONArray("children").optJSONObject(4);
        check(!dialog.has("open") && !dialog.has("dismissAction") && !dialog.has("backdropHex"), "closing clears the overlay fields: " + dialog);
        check(snapViewSlider(0.37, 0, 1, 0.1) == 0.4, "snap 0.37");
        check(snapViewSlider(7.3, -10, 10, 0.5) == 7.5, "snap 7.3");
        check(snapViewSlider(42, 0, 10, 0) == 10, "clamp max");
        check(snapViewSlider(0.1 + 0.2, 0, 1, 0.1) == 0.3, "step noise");
        check("2".equals(formatViewNumber(2)) && "-0.5".equals(formatViewNumber(-0.5)) && "0.75".equals(formatViewNumber(0.75)), "formatViewNumber");
        check("0.30000000000000004".equals(formatViewNumber(0.1 + 0.2)), "formatViewNumber precision");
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
    }`)
	src := readAndroidSrc(t, "ViewTree.java")
	assertContainsAll(t, "ViewTree.java primitives", src,
		`node.optDouble("sliderValue", 0)`,
		`final String key = source;`,
		`syncOverlayVisibility(rootMounted, true, newlyMounted)`,
	)
	assertNotContainsAny(t, "ViewTree.java image cache", src, `source.hashCode()`)
}

func javaString(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, unit := range utf16.Encode([]rune(s)) {
		switch {
		case unit == '"' || unit == '\\':
			out.WriteByte('\\')
			out.WriteByte(byte(unit))
		case unit < 0x20:
			fmt.Fprintf(&out, "\\%03o", unit)
		case unit < 0x7f:
			out.WriteByte(byte(unit))
		default:
			fmt.Fprintf(&out, "\\u%04x", unit)
		}
	}
	out.WriteByte('"')
	return out.String()
}

func javaPieces(pieces [][]any) string {
	parts := []string{`""`}
	for _, piece := range pieces {
		parts = append(parts, fmt.Sprintf("%s.repeat(%d)", javaString(piece[0].(string)), int(piece[1].(float64))))
	}
	return strings.Join(parts, " + ")
}

func TestAndroidViewTextFilterFitsTheSharedCases(t *testing.T) {
	t.Parallel()
	src := readAndroidSrc(t, "ViewTree.java")
	pure := javaSectionBetween(t, src, "    /** Go's cap on a text input's value", "    static double applyRubberBand(")
	raw := mustVal(os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json")))(t)
	var fixture struct {
		MaxBytes int `json:"maxBytes"`
		Cases    []struct {
			Name      string  `json:"name"`
			Existing  [][]any `json:"existing"`
			Insert    [][]any `json:"insert"`
			Multiline bool    `json:"multiline"`
			MaxLength int     `json:"maxLength"`
			Want      [][]any `json:"want"`
		} `json:"cases"`
	}
	must(t, json.Unmarshal(raw, &fixture))
	if fixture.MaxBytes != nativeui.MaxTextInputBytes {
		t.Fatalf("fixture caps at %d bytes, nativeui at %d", fixture.MaxBytes, nativeui.MaxTextInputBytes)
	}
	var cases strings.Builder
	for _, c := range fixture.Cases {
		fmt.Fprintf(&cases, "        fit(%s, %s, %s, %t, %d, %s);\n", javaString(c.Name), javaPieces(c.Existing), javaPieces(c.Insert), c.Multiline, c.MaxLength, javaPieces(c.Want))
	}
	runSingleJava(t, "ViewTextFixture", `class ViewTextFixture {
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
    static String edit(String dest, int dstart, int dend, String source, boolean multiline, int maxLength) {
        CharSequence out = filterViewText(source, 0, source.length(), dest, dstart, dend, multiline, maxLength);
        return dest.substring(0, dstart) + (out == null ? source : out) + dest.substring(dend);
    }
    static void fit(String name, String existing, String insert, boolean multiline, int maxLength, String want) {
        String typed = edit(existing, existing.length(), existing.length(), insert, multiline, maxLength);
        check(typed.equals(want), name + ": typed " + typed.length() + " chars, want " + want.length());
        String pasted = edit("", 0, 0, existing + insert, multiline, maxLength);
        check(pasted.equals(want), name + ": pasted " + pasted.length() + " chars, want " + want.length());
    }
    public static void main(String[] args) {
`+cases.String()+`
        check(VIEW_TEXT_MAX_BYTES == `+fmt.Sprint(nativeui.MaxTextInputBytes)+`, "byte cap");
        check(filterViewText("abc", 0, 3, "xy", 2, 2, false, 5) == null, "a fitting insertion must pass unchanged");
        check(edit("abcd", 1, 1, "xyz", false, 5).equals("axbcd"), "middle insertion");
        check(edit("abcde", 1, 4, "xyz", false, 5).equals("axyze"), "replacement");
        check(fitViewText("a\ud800b\udc00c\ud83d\ude00", false, -1, 8192).equals("abc\ud83d\ude00"), "lone surrogates");
        System.out.println("PASS");
    }
`+pure+"\n}\n")
	assertContainsAll(t, "ViewTree.java text filter", src,
		`edit.setFilters(new InputFilter[] { new ViewTextFilter(multiline, Math.max(0, max)) });`,
		`if (secure) ime |= EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING;`,
	)
}

func TestAndroidViewSecureInputUsesPasswordTypes(t *testing.T) {
	t.Parallel()
	configure := javaSectionBetween(t, readAndroidSrc(t, "ViewTree.java"), "        void configure(JSONObject node, boolean valueChanged) {", "        /** Shows the app's value.")
	runSingleJava(t, "ViewSecureFixture", `import java.util.*;
class ViewSecureFixture {
    static final class InputType {
        static final int TYPE_MASK_CLASS = 0xf, TYPE_MASK_VARIATION = 0xff0, TYPE_CLASS_TEXT = 1, TYPE_CLASS_NUMBER = 2, TYPE_CLASS_PHONE = 3;
        static final int TYPE_TEXT_VARIATION_URI = 0x10, TYPE_TEXT_VARIATION_EMAIL_ADDRESS = 0x20, TYPE_TEXT_VARIATION_PASSWORD = 0x80;
        static final int TYPE_TEXT_FLAG_CAP_SENTENCES = 0x4000, TYPE_TEXT_FLAG_MULTI_LINE = 0x20000;
        static final int TYPE_NUMBER_FLAG_SIGNED = 0x1000, TYPE_NUMBER_FLAG_DECIMAL = 0x2000, TYPE_NUMBER_VARIATION_PASSWORD = 0x10;
    }
    static final class EditorInfo { static final int IME_ACTION_NONE = 1, IME_ACTION_SEARCH = 3, IME_ACTION_DONE = 6, IME_FLAG_NO_PERSONALIZED_LEARNING = 0x1000000; }
    static final class JSONObject {
        final Map<String, Object> values = new HashMap<>();
        JSONObject put(String k, Object v) { values.put(k, v); return this; }
        String optString(String k, String fb) { Object v = values.get(k); return v instanceof String ? (String) v : fb; }
        boolean optBoolean(String k, boolean fb) { Object v = values.get(k); return v instanceof Boolean ? (Boolean) v : fb; }
        int optInt(String k, int fb) { Object v = values.get(k); return v instanceof Integer ? (Integer) v : fb; }
        JSONObject optJSONObject(String k) { return null; }
    }
    interface InputFilter {}
    static final class ViewTextFilter implements InputFilter { ViewTextFilter(boolean m, int max) {} }
    static final class EditText {
        int inputType, imeOptions; String text = "";
        int getInputType() { return inputType; } void setInputType(int t) { inputType = t; }
        void setImeOptions(int o) { imeOptions = o; } void setSingleLine(boolean s) {}
        int getSelectionStart() { return -1; } int getSelectionEnd() { return -1; } int length() { return text.length(); }
        void setSelection(int s, int e) {} void setHint(String h) {} void setFilters(InputFilter[] f) {} void setEnabled(boolean e) {}
    }
    static final class Handler { void removeCallbacks(Runnable task) {} }
    final Handler handler = new Handler();
    void applyTypography(EditText edit, JSONObject typography) {}
    final class Control {
        final EditText edit = new EditText(); final boolean multiline; boolean changePending; final Runnable changeTask = () -> {};
        Control(boolean m) { multiline = m; } void setValue(String v) { edit.text = v; }
`+configure+`    }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
    Control configured(String kb, boolean secure, boolean ml) {
        Control c = new Control(ml);
        JSONObject n = new JSONObject().put("keyboard", kb).put("value", "hunter2");
        if (secure) n.put("secure", true);
        c.configure(n, true);
        return c;
    }
    static int variation(Control c) { return c.edit.inputType & InputType.TYPE_MASK_VARIATION; }
    static int kind(Control c) { return c.edit.inputType & InputType.TYPE_MASK_CLASS; }
    static boolean learns(Control c) { return (c.edit.imeOptions & EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING) == 0; }
    void run() {
        for (String kb : new String[] { "", "email", "url", "phone", "search" }) {
            Control sec = configured(kb, true, false), plain = configured(kb, false, false);
            check(kind(sec) == InputType.TYPE_CLASS_TEXT && variation(sec) == InputType.TYPE_TEXT_VARIATION_PASSWORD && !learns(sec), "secure " + kb);
            check(variation(plain) != InputType.TYPE_TEXT_VARIATION_PASSWORD && learns(plain), "plain " + kb);
        }
        for (String kb : new String[] { "number", "decimal" }) {
            Control sec = configured(kb, true, false), plain = configured(kb, false, false);
            check(kind(sec) == InputType.TYPE_CLASS_NUMBER && variation(sec) == InputType.TYPE_NUMBER_VARIATION_PASSWORD && !learns(sec), "secure " + kb);
            check(variation(plain) != InputType.TYPE_NUMBER_VARIATION_PASSWORD, "plain " + kb);
        }
        Control control = configured("", false, false);
        control.configure(new JSONObject().put("secure", true), false);
        check(variation(control) == InputType.TYPE_TEXT_VARIATION_PASSWORD, "turns secure");
        control.configure(new JSONObject(), false);
        check(variation(control) != InputType.TYPE_TEXT_VARIATION_PASSWORD, "turns plain");
        System.out.println("PASS");
    }
    public static void main(String[] args) { new ViewSecureFixture().run(); }
}`)
}

func TestAndroidViewImageDecodeIsBounded(t *testing.T) {
	t.Parallel()
	source := readAndroidSrc(t, "ViewTree.java")
	limits := javaSectionBetween(t, source, "    private static final int IMAGE_MAX_BYTES", "    private static final java.util.concurrent.ExecutorService IMAGE_LOADER")
	bounded := javaSectionBetween(t, source, "    private static byte[] readBounded(", "    // Text inputs")
	runSingleJava(t, "ViewImageFixture", `class ViewImageFixture {
    static final class Bitmap { final int width, height; Bitmap(int w, int h) { width = w; height = h; } }
    static final class BitmapFactory {
        static final class Options { boolean inJustDecodeBounds; int inSampleSize, outWidth, outHeight; }
        static Bitmap decodeByteArray(byte[] b, int off, int len, Options opts) {
            java.nio.ByteBuffer h = java.nio.ByteBuffer.wrap(b, off, len);
            int w = h.getInt(), ht = h.getInt();
            if (opts.inJustDecodeBounds) { opts.outWidth = w; opts.outHeight = ht; return null; }
            int s = Math.max(1, opts.inSampleSize);
            return new Bitmap(w / s, ht / s);
        }
    }
    static final class CountingStream extends java.io.InputStream {
        final long size; long read;
        CountingStream(long size) { this.size = size; }
        @Override public int read() { return read < size ? (int) (read++ & 0x7f) : -1; }
        @Override public int read(byte[] b, int off, int len) {
            if (read >= size) return -1;
            int n = (int) Math.min(len, size - read); read += n; return n;
        }
    }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
    static byte[] header(int w, int h) { return java.nio.ByteBuffer.allocate(8).putInt(w).putInt(h).array(); }
`+limits+bounded+`
    public static void main(String[] args) throws Exception {
        check(IMAGE_MAX_BYTES == 8 << 20 && IMAGE_MAX_SIDE == 4096, "image limits changed");
        byte[] fits = readBounded(new CountingStream(IMAGE_MAX_BYTES));
        check(fits != null && fits.length == IMAGE_MAX_BYTES, "exact byte cap");
        check(readBounded(new CountingStream(IMAGE_MAX_BYTES + 1L)) == null, "over byte cap");
        CountingStream large = new CountingStream(IMAGE_MAX_BYTES * 4L);
        check(readBounded(large) == null && large.read <= IMAGE_MAX_BYTES + 16384L, "large read=" + large.read);
        Bitmap small = decodeBounded(header(640, 480));
        check(small != null && small.width == 640 && small.height == 480, "small decode");
        Bitmap edge = decodeBounded(header(IMAGE_MAX_SIDE, IMAGE_MAX_SIDE));
        check(edge != null && edge.width == IMAGE_MAX_SIDE, "edge decode");
        for (int[] sz : new int[][] { { 4097, 10 }, { 10, 8193 }, { 30000, 20000 }, { Integer.MAX_VALUE, Integer.MAX_VALUE } }) {
            Bitmap bm = decodeBounded(header(sz[0], sz[1]));
            check(bm != null && bm.width <= IMAGE_MAX_SIDE && bm.height <= IMAGE_MAX_SIDE, sz[0] + "x" + sz[1]);
        }
        Bitmap halved = decodeBounded(header(8192, 6000));
        check(halved.width == 4096 && halved.height == 3000, "halved");
        check(decodeBounded(header(0, 100)) == null && decodeBounded(header(-1, -1)) == null, "unreadable");
        System.out.println("PASS");
    }
}`)
}

func localAndroidTree(likes float64) nativeui.View {
	counter := nativeui.ButtonNode("+1", "like", nil).WithID("plus").WithLocalMutation(nativeui.LocalMutation{Key: "likes", Op: "increment"})
	label := nativeui.View{Kind: nativeui.ViewText, ID: "count", Bindings: &nativeui.ViewBindings{TextTemplate: "{{likes}} likes"}}
	toggle := nativeui.SwitchNode("Wi-Fi", false, "", nil).WithID("wifi").
		WithLocalMutation(nativeui.LocalMutation{Key: "wifi", Op: "set"}).WithBindings(nativeui.ViewBindings{CheckedKey: "wifi"})
	details := nativeui.TextNode("Details", nil).WithID("details").
		WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "wifi", Op: "truthy"}})
	opener := nativeui.ButtonNode("Open", "", nil).WithID("opener").WithLocalMutation(nativeui.LocalMutation{Key: "open", Op: "set", Bool: true})
	sheet := nativeui.OverlayNode(false, "sheet", "", nativeui.TextNode("Sheet", nil)).WithID("sheet").WithBindings(nativeui.ViewBindings{OpenKey: "open"})
	sheet.DismissLocalMutation = &nativeui.LocalMutation{Key: "open", Op: "set"}
	tabs := nativeui.PickerNode("Tab", []nativeui.ViewPickerOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, "a", "", "", nil).WithID("tabs").
		WithLocalMutation(nativeui.LocalMutation{Key: "tab", Op: "set"}).WithBindings(nativeui.ViewBindings{SelectedKey: "tab"})
	chip := nativeui.BadgeNode("B", &nativeui.ViewStyle{Width: 40}, nil).WithID("chip").WithBindings(nativeui.ViewBindings{
		ActiveWhen: &nativeui.LocalCondition{Key: "tab", Op: "eq", String: "b"}, ActiveStyle: &nativeui.ViewStyle{Opacity: localFloat(0.5)},
	})
	die := nativeui.Box(nativeui.TextNode("?", nil)).WithID("die").WithAnimation(nativeui.ViewAnimation{
		Sequence: []nativeui.ViewAnimationStep{
			{Kind: "spin", DurationMs: 400, RotationDeg: 720},
			{Kind: "spring", DurationMs: 300, Scale: 1.2, OnComplete: &nativeui.LocalMutation{Key: "stage", Op: "set", String: "sprung"}},
			{Kind: "fade-out", DelayMs: 100, DurationMs: 200, Opacity: localFloat(0.6)},
		},
		OnComplete: &nativeui.LocalMutation{Key: "stage", Op: "set", String: "done"}, OnCompleteAction: "rolled",
		OnCompleteValues: map[string]string{"die": "1"}, TriggerKey: "rolls",
	})
	roll := nativeui.ButtonNode("Roll", "", nil).WithID("roll").WithLocalMutation(nativeui.LocalMutation{Key: "rolls", Op: "increment"})
	stage := nativeui.View{Kind: nativeui.ViewText, ID: "stage", Bindings: &nativeui.ViewBindings{TextTemplate: "{{stage}}"}}
	minus := nativeui.Box(nativeui.TextNode("-1", nil)).WithID("minus").
		OnMultiTap(nativeui.MultiTapAction{LocalMutation: &nativeui.LocalMutation{Key: "likes", Op: "decrement"}})
	return nativeui.VStack(4, counter, label, toggle, details, opener, sheet, tabs, chip, die, roll, stage, minus).WithID("root").
		WithLocalState("likes", nativeui.LocalStateVar{Type: "number", Number: likes, Reconcile: "server", Min: localFloat(0), Max: localFloat(7)}).
		WithLocalState("wifi", nativeui.LocalBool(false)).WithLocalState("open", nativeui.LocalBool(false)).
		WithLocalState("tab", nativeui.LocalString("a")).WithLocalState("stage", nativeui.LocalString("idle")).WithLocalState("rolls", nativeui.LocalNumber(0))
}

func TestAndroidViewLocalStateAndSequences(t *testing.T) {
	first, served, patched := localAndroidTree(5), localAndroidTree(3), localAndroidTree(5)
	patched.LocalState["extra"] = nativeui.LocalString("x")
	patched.Children[1].Bindings = &nativeui.ViewBindings{TextTemplate: "{{extra}}/{{likes}}"}
	patch, ok := nativeui.DiffView(&first, &patched)
	if !ok || patch == nil {
		t.Fatal("expected a patch")
	}
	runViewPureJava(t, "ViewLocalFixture", "", `
    static JSONObject find(JSONObject n, String id) {
        if (n == null) return null;
        if (id.equals(n.optString("id", ""))) return n;
        JSONArray kids = n.optJSONArray("children");
        for (int i = 0; kids != null && i < kids.length(); i++) { JSONObject h = find(kids.optJSONObject(i), id); if (h != null) return h; }
        return null;
    }
    static List<JSONObject> anims(JSONObject n, List<JSONObject> out) {
        if (hasSequence(n)) out.add(n.optJSONObject("animation"));
        JSONArray kids = n.optJSONArray("children");
        for (int i = 0; kids != null && i < kids.length(); i++) anims(kids.optJSONObject(i), out);
        return out;
    }
    static final List<String> sent = new ArrayList<>();
    static LocalStore store; static JSONObject server, shown;
    static void show() { shown = store.resolve(server); }
    static boolean tap(String id) {
        JSONObject n = find(shown, id);
        boolean changed = store.apply(n.optJSONObject("localMutation"), null);
        if (changed) show();
        String act = n.optString("action", "");
        if (!act.isEmpty()) sent.add(act);
        return changed;
    }
    static void complete(SeqRunner runner, double now) {
        for (SeqRunner.Due d : runner.step(now)) {
            SeqRunner.Run run = runner.current(d); if (run == null) continue;
            JSONArray steps = run.anim.optJSONArray("sequence");
            JSONObject m = d.step < steps.length() ? steps.optJSONObject(d.step).optJSONObject("onComplete") : run.anim.optJSONObject("onComplete");
            if (store.apply(m, null)) { show(); runner.sync(anims(shown, new ArrayList<>()), now, run.reduced); }
            if (d.step == steps.length()) sent.add(run.anim.optString("onCompleteAction", "") + ":" + run.anim.optJSONObject("onCompleteValues").optString("die", ""));
        }
    }
    public static void main(String[] args) {
        server = new JSONObject(`+mustMarshalQuote(t, first)+`);
        check(usesLocal(server), "uses local state");
        store = new LocalStore(); store.sync(server); show();
        check("5 likes".equals(find(shown, "count").optString("text", "")) && find(shown, "details") == null, "initial state");
        check("#root".equals(find(shown, "plus").optJSONObject("localMutation").optString("scope", "")), "scope");

        JSONObject minus = find(shown, "minus").optJSONObject("gestures").optJSONObject("onMultiTap").optJSONObject("localMutation");
        check("#root".equals(minus.optString("scope", "")) && store.apply(minus, null), "onMultiTap");
        show();
        check("4 likes".equals(find(shown, "count").optString("text", "")), "after multi-tap");

        for (int i = 0; i < 4; i++) tap("plus");
        check("7 likes".equals(find(shown, "count").optString("text", "")) && sent.size() == 4 && sent.get(0).equals("like"), "clamped taps");
        store.sync(server); show();
        check("7 likes".equals(find(shown, "count").optString("text", "")), "unchanged declaration keeps local");
        server = new JSONObject(`+mustMarshalQuote(t, served)+`);
        store.sync(server); show();
        check("3 likes".equals(find(shown, "count").optString("text", "")), "server reconcile");

        check(store.apply(find(shown, "wifi").optJSONObject("localMutation"), new LocalValue("bool", true, 0, "")), "wifi set");
        show();
        check(find(shown, "wifi").optBoolean("checked", false) && find(shown, "details") != null, "wifi details");

        tap("opener");
        check(find(shown, "sheet").optBoolean("open", false), "sheet open");
        check(store.apply(find(shown, "sheet").optJSONObject("dismissLocalMutation"), null), "sheet dismiss");
        show();
        check(!find(shown, "sheet").optBoolean("open", false), "sheet closed");

        check(store.apply(find(shown, "tabs").optJSONObject("localMutation"), new LocalValue("string", false, 0, "b")), "pick b");
        show();
        JSONObject chipStyle = find(shown, "chip").optJSONObject("style");
        check("b".equals(find(shown, "tabs").optString("selected", "")) && chipStyle.optDouble("opacity", 1) == 0.5 && chipStyle.optDouble("width", 0) == 40, "active style");
        check(!store.apply(find(shown, "tabs").optJSONObject("localMutation"), new LocalValue("number", false, 1, "")), "wrong type");

        SeqRunner runner = new SeqRunner();
        runner.sync(anims(shown, new ArrayList<>()), 0, false);
        check(!runner.running() && runner.pose("#die", 0) == null, "waits for trigger");
        tap("roll"); runner.sync(anims(shown, new ArrayList<>()), 1000, false);
        check(runner.running() && Math.abs(runner.pose("#die", 1100)[1] - 180) < 1e-6, "spin mid");
        complete(runner, 1750);
        check("sprung".equals(find(shown, "stage").optString("text", "")) && !sent.contains("rolled:1"), "sprung");
        complete(runner, 2050);
        check("done".equals(find(shown, "stage").optString("text", "")) && sent.get(sent.size() - 1).equals("rolled:1") && !runner.running(), "done");
        double[] fin = runner.pose("#die", 5000);
        check(Math.abs(fin[0] - 1.2) < 1e-9 && Math.abs(fin[5] - 0.6) < 1e-9, "final pose");
        tap("roll"); runner.sync(anims(shown, new ArrayList<>()), 6000, false);
        tap("roll"); runner.sync(anims(shown, new ArrayList<>()), 6100, false);
        int rolled = Collections.frequency(sent, "rolled:1");
        complete(runner, 6750);
        check(Collections.frequency(sent, "rolled:1") == rolled, "replaced run dropped");

        server = new JSONObject(`+mustMarshalQuote(t, first)+`);
        store = new LocalStore(); store.sync(server); show();
        SeqRunner reduced = new SeqRunner(); reduced.sync(anims(shown, new ArrayList<>()), 0, true); sent.clear();
        tap("roll"); reduced.sync(anims(shown, new ArrayList<>()), 10, true);
        double[] still = reduced.pose("#die", 10);
        check(still[0] == 1 && still[1] == 0 && still[2] == 0 && Math.abs(still[5] - 0.6) < 1e-9, "reduced pose");
        complete(reduced, 10);
        check("done".equals(find(shown, "stage").optString("text", "")) && sent.equals(Arrays.asList("rolled:1")) && !reduced.running(), "reduced done");

        JSONObject next = applyPatchToNode(new JSONObject(`+mustMarshalQuote(t, first)+`), new JSONObject(`+mustMarshalQuote(t, patch)+`));
        check(next != null, "patch null");
        LocalStore ps = new LocalStore(); ps.sync(next);
        check("x/5".equals(find(ps.resolve(next), "count").optString("text", "")), "patched text");
        check("0.30000000000000004".equals(new LocalValue("number", false, 0.1 + 0.2, "").text()), "number text");
        System.out.println("PASS");
    }`)
}

func TestAndroidViewValueControlsSendTheirOwnAction(t *testing.T) {
	source := readAndroidSrc(t, "ViewTree.java")
	commit := javaSectionBetween(t, source, "        void commit() {", "\n        }\n") + "\n        }\n"
	choose := javaSectionBetween(t, source, "        private void choose(String value) {", "\n        }\n") + "\n        }\n"
	send := javaSectionBetween(t, source, "    private void sendValue(JSONObject node, String action, String value) {", "\n    }\n") + "\n    }\n"
	dismiss := javaSectionBetween(t, source, "        boolean dismiss() {", "\n        }\n") + "\n        }\n"
	reduced := javaSectionBetween(t, source, "    private boolean isReducedMotion() {", "\n    }\n") + "\n    }\n"
	node := func(action, id string, local, disabled bool) string {
		v := map[string]any{"action": action, "values": map[string]string{"id": id}}
		if local {
			v["localMutation"] = map[string]string{"key": "tip", "op": "set", "scope": "#root"}
		}
		if disabled {
			v["disabled"] = true
		}
		return mustMarshalQuote(t, v)
	}
	overlay := strconv.Quote(`{"kind":"overlay","dismissAction":"closed","values":{"id":"sheet"},"dismissLocalMutation":{"key":"open","op":"set","scope":"#root"}}`)
	runViewPureJava(t, "ViewValueControlFixture", "import java.util.function.BiConsumer;", `
    static final class MountedNode { JSONObject node; MountedNode(JSONObject n) { node = n; } }
    final List<String> sent = new ArrayList<>();
    final List<Map<String, String>> sentValues = new ArrayList<>();
    final BiConsumer<String, Map<String, String>> onAction = (n, v) -> { sent.add(n); sentValues.add(v); };
    final List<JSONObject> locals = new ArrayList<>();
    MountedNode shared; JSONObject sibling;
    boolean runLocal(JSONObject m, LocalValue control) {
        if (m == null) return false;
        locals.add(m);
        if (shared != null && sibling != null) shared.node = sibling;
        return true;
    }
    static Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj != null) for (Map.Entry<String, Object> e : obj.map.entrySet()) out.put(e.getKey(), String.valueOf(e.getValue()));
        return out;
    }
    final class SliderControl { MountedNode mounted; Double lastSent; double next; double value() { return next; }
`+commit+`    }
    final class PickerControl { MountedNode mounted; String selected = "";
`+choose+`    }
    final class OverlayLayer { MountedNode mounted; boolean open, dismissible = true;
`+dismiss+`    }
    static final class Context { Object getContentResolver() { return null; } }
    static final class Settings { static final class Global { static final String ANIMATOR_DURATION_SCALE = "animator_duration_scale"; static float scale = 1f; static float getFloat(Object r, String n, float fb) { return scale; } } }
    final Context context = new Context();
`+reduced+send+`
    void expect(String action, String id, String value, String msg) {
        check(sent.size() == 1 && action.equals(sent.get(0)), msg + ": sent " + sent);
        check(id.equals(sentValues.get(0).get("id")) && value.equals(sentValues.get(0).get("value")), msg + ": values " + sentValues);
    }
    public static void main(String[] args) {
        ViewValueControlFixture f = new ViewValueControlFixture();
        JSONObject tip = new JSONObject(`+node("like", "tip", true, false)+`), acct = new JSONObject(`+node("delete", "acct", false, false)+`);
        SliderControl slider = f.new SliderControl();
        slider.mounted = new MountedNode(tip); f.shared = slider.mounted; f.sibling = acct; slider.next = 7; slider.commit();
        check(f.locals.size() == 1 && f.locals.get(0) == tip.optJSONObject("localMutation"), "slider local");
        f.expect("like", "tip", "7", "slider");

        f.sent.clear(); f.sentValues.clear(); f.locals.clear();
        PickerControl picker = f.new PickerControl();
        picker.mounted = new MountedNode(tip); f.shared = picker.mounted; picker.selected = "a"; picker.choose("b");
        check(f.locals.size() == 1, "picker local");
        f.expect("like", "tip", "b", "picker");

        f.sent.clear(); f.locals.clear();
        JSONObject off = new JSONObject(`+node("like", "tip", true, true)+`);
        slider.mounted = new MountedNode(off); f.shared = slider.mounted; slider.next = 9; slider.commit();
        picker.mounted = new MountedNode(off); f.shared = picker.mounted; picker.choose("c");
        check(f.locals.isEmpty() && f.sent.isEmpty(), "disabled controls acted");

        JSONObject sheet = new JSONObject(`+overlay+`);
        OverlayLayer layer = f.new OverlayLayer();
        layer.mounted = new MountedNode(sheet); f.shared = layer.mounted;
        f.sibling = new JSONObject(`+strconv.Quote(`{"kind":"overlay","dismissAction":"delete","values":{"id":"acct"}}`)+`);
        check(!layer.dismiss() && f.locals.isEmpty() && f.sent.isEmpty(), "closed overlay");
        layer.open = true;
        check(layer.dismiss() && f.locals.size() == 1 && f.sent.equals(List.of("closed")), "open overlay");
        check("sheet".equals(f.sentValues.get(f.sentValues.size() - 1).get("id")), "overlay values");

        Settings.Global.scale = 0f; check(f.isReducedMotion(), "scale 0");
        Settings.Global.scale = 0.5f; check(!f.isReducedMotion(), "scale 0.5");
        System.out.println("PASS");
    }`)
}

func TestAndroidViewLocalStoreAndRunnerGuards(t *testing.T) {
	tree := func(state map[string]any) string {
		v := map[string]any{"kind": "vstack", "id": "root", "children": []any{
			map[string]any{"kind": "switch", "id": "sw", "checked": true, "bindings": map[string]any{"checkedKey": "n"}},
		}}
		if state != nil {
			v["localState"] = state
		}
		return mustMarshalQuote(t, v)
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
		return mustMarshalQuote(t, map[string]any{"runKey": "#die", "triggerKey": "rolls", "triggerValue": trigger,
			"sequence": []any{map[string]any{"kind": "spin", "durationMs": duration}, map[string]any{"kind": "spin", "durationMs": 100}}})
	}
	sync := javaSectionBetween(t, readAndroidSrc(t, "ViewTree.java"), "    private void collectSequences(", "    private final Runnable seqTick")
	runViewPureJava(t, "ViewLocalGuardFixture", "", `
    static class Mounted {
        static class MountedNode { final JSONObject node; final List<MountedNode> children = new ArrayList<>(); MountedNode(JSONObject n) { node = n; } }
        final List<MountedNode> sequenceNodes = new ArrayList<>(); MountedNode rootMounted;
        final SeqRunner seqRunner = new SeqRunner(); java.util.function.DoubleSupplier sequenceClock = () -> 0;
        boolean isReducedMotion() { return false; } void applySeqPose(MountedNode m, double now) {} void scheduleSequences() {}
`+sync+`
    }
    static JSONObject m(String k, String op, double num) { return new JSONObject().put("key", k).put("op", op).put("number", num).put("scope", "#root"); }
    static double n(LocalStore s, String k) { LocalValue v = s.value("#root", k); check(v != null, "no " + k); return v.number; }
    public static void main(String[] args) {
        LocalStore store = new LocalStore();
        JSONObject first = new JSONObject(`+tree(decls(nil))+`);
        store.sync(first);
        check(store.apply(m("big", "increment", 5e8), null) && n(store, "big") == 1e9, "+1e9 clamp");
        for (int i = 0; i < 3; i++) store.apply(m("big", "decrement", 7e8), null);
        check(n(store, "big") == -1e9, "-1e9 clamp");
        check(store.apply(m("n", "decrement", 10), null) && n(store, "n") == 1, "min");
        check(store.apply(m("n", "increment", 10), null) && n(store, "n") == 5, "max");
        check(!store.apply(m("n", "toggle", 0), null), "toggle on number");
        check(store.resolve(first).optJSONArray("children").optJSONObject(0).optBoolean("checked", false), "wrong bound type");

        check(store.apply(m("flag", "toggle", 0), null), "flag toggle");
        store.sync(new JSONObject(`+tree(decls(map[string]any{"n": map[string]any{"type": "number", "number": 2, "min": 1, "max": 3}, "flag": nil}))+`));
        check(n(store, "n") == 3 && store.value("#root", "flag") == null, "sync clamp and forget");
        store.sync(first);
        check(!store.value("#root", "flag").bool, "redeclared starts fresh");
        store.sync(new JSONObject(`+tree(nil)+`));
        check(store.value("#root", "n") == null, "empty scope forgotten");
        store.sync(first);
        check(n(store, "n") == 2, "redeclared scope");
        store.apply(m("flag", "toggle", 0), null);
        store.sync(new JSONObject(`+tree(decls(map[string]any{"flag": map[string]any{"type": "string", "string": "x"}}))+`));
        LocalValue flag = store.value("#root", "flag");
        check("string".equals(flag.type) && "x".equals(flag.string), "type change");

        SeqRunner runner = new SeqRunner();
        runner.sync(List.of(new JSONObject(`+anim(100, "number:0")+`)), 0, false);
        check(!runner.running(), "triggered waits");
        runner.sync(List.of(new JSONObject(`+anim(100, "number:1")+`)), 0, false);
        List<SeqRunner.Due> due = runner.step(150);
        check(due.size() == 1 && runner.current(due.get(0)) != null, "step due");
        runner.sync(List.of(new JSONObject(`+anim(120, "number:1")+`)), 150, false);
        check(runner.current(due.get(0)) == null, "replaced run stale");
        runner.sync(List.of(new JSONObject(`+anim(120, "number:2")+`)), 150, false);
        check(runner.running(), "retrigger");
        runner.sync(List.of(), 160, false);
        check(!runner.running() && runner.runs.isEmpty(), "pruned");

        // A container mounts after its children, yet its sequence still completes before theirs.
        Mounted mounted = new Mounted();
        JSONObject parentAnim = new JSONObject(`+anim(100, "")+`).put("runKey", "#parent").put("triggerKey", "");
        JSONObject childAnim = new JSONObject(`+anim(100, "")+`).put("runKey", "#child").put("triggerKey", "");
        mounted.rootMounted = new Mounted.MountedNode(new JSONObject().put("animation", parentAnim));
        mounted.rootMounted.children.add(new Mounted.MountedNode(new JSONObject().put("animation", childAnim)));
        mounted.sequenceNodes.add(mounted.rootMounted.children.get(0)); mounted.sequenceNodes.add(mounted.rootMounted);
        mounted.syncSequences();
        List<SeqRunner.Due> both = mounted.seqRunner.step(150);
        check(both.size() == 2 && "#parent".equals(both.get(0).key) && "#child".equals(both.get(1).key), "completions in tree order");
        System.out.println("PASS");
    }`)
}

func TestAndroidViewHiddenControlKeepsItsSlot(t *testing.T) {
	reconcile := javaSectionBetween(t, readAndroidSrc(t, "ViewTree.java"), "    private void discardMountedSubtree(", "    private void syncContainerChildren(")
	tree := func(children ...map[string]any) string {
		return mustMarshalQuote(t, map[string]any{"kind": "vstack", "id": "root",
			"localState": map[string]any{"tip": map[string]any{"type": "bool", "bool": true}}, "children": children})
	}
	plain := func(children ...map[string]any) string {
		return mustMarshalQuote(t, map[string]any{"kind": "vstack", "id": "root", "children": children})
	}
	hideTip := map[string]any{"kind": "button", "label": "Hide tip", "localMutation": map[string]any{"key": "tip", "op": "toggle"},
		"bindings": map[string]any{"visible": map[string]any{"key": "tip", "op": "truthy"}}}
	deleteAcct := map[string]any{"kind": "button", "label": "Delete account", "action": "delete"}
	hiddenDelete := map[string]any{"kind": "button", "label": "Delete account", "action": "delete",
		"bindings": map[string]any{"visible": map[string]any{"key": "tip", "op": "falsy"}}}
	showMore := map[string]any{"kind": "button", "label": "More", "localMutation": map[string]any{"key": "tip", "op": "toggle"}}
	saved := map[string]any{"kind": "text", "id": "banner", "text": "Saved"}
	taken := map[string]any{"kind": "text", "id": "error", "text": "Name is taken"}
	name := map[string]any{"kind": "text-input", "label": "Name", "value": "Ada", "action": "save"}
	save := map[string]any{"kind": "button", "label": "Save", "action": "save"}
	runViewPureJava(t, "ViewSlotFixture", "", `
    static View focused;
    static class View {
        View parent; boolean focusable, inTouchMode; String text = "";
        Object getParent() { return parent; } boolean hasFocus() { return focused == this; }
        void setFocusableInTouchMode(boolean f) { inTouchMode = f; focusable |= f; }
        boolean requestFocus() { if (!focusable) return false; focused = this; return true; }
    }
    static final class OverlayLayer extends View { boolean open = true; OverlayLayer() { focusable = true; } }
    final View root = new View();
    static final class MountedNode {
        JSONObject node; final View view = new View(); final List<MountedNode> children = new ArrayList<>();
        MountedNode(JSONObject n) { node = n; view.focusable = true; }
    }
    MountedNode reconcileNode(MountedNode existing, JSONObject next) {
        if (existing != null && existing.node.optString("kind", "box").equals(next.optString("kind", "box"))
                && existing.node.optString("id", "").equals(next.optString("id", ""))) { existing.node = next; return existing; }
        if (existing != null) discardMountedSubtree(existing);
        return new MountedNode(next);
    }
    void cancelSubtreeMotionAndScrubs(MountedNode m) {}
`+reconcile+`
    List<MountedNode> mount(List<MountedNode> existing, LocalStore store, JSONObject tree, View parent) {
        List<MountedNode> out = reconcileChildList(existing, store.resolve(tree).optJSONArray("children"));
        for (MountedNode m : out) m.view.parent = parent;
        return out;
    }
    void keyedSiblingBeforeFocusedInput(String name, LocalStore store, JSONObject withBanner, JSONObject without, JSONObject withError, View parent) {
        java.util.function.BiFunction<List<MountedNode>, JSONObject, List<MountedNode>> doMount = (ex, t) -> {
            if (store == null) return reconcileChildList(ex, t.optJSONArray("children"));
            store.sync(t); return mount(ex, store, t, parent);
        };
        List<MountedNode> form = doMount.apply(new ArrayList<>(), withBanner);
        check(form.size() == 3, name + ": mount");
        MountedNode input = form.get(1); input.view.text = "Ada Lovelace";
        check(input.view.requestFocus(), name + ": focus");
        List<MountedNode> removed = doMount.apply(form, without);
        check(removed.size() == 2 && removed.get(0) == input && removed.get(1) == form.get(2) && focused == input.view && "Ada Lovelace".equals(input.view.text), name + ": removed");
        List<MountedNode> inserted = doMount.apply(removed, withError);
        check(inserted.size() == 3 && inserted.get(1) == input && focused == input.view && "Ada Lovelace".equals(input.view.text), name + ": inserted");
    }
    public static void main(String[] args) {
        ViewSlotFixture f = new ViewSlotFixture();
        View stack = new View(); stack.parent = f.root;

        JSONObject hide = new JSONObject(`+tree(hideTip, deleteAcct)+`);
        LocalStore store = new LocalStore(); store.sync(hide);
        List<MountedNode> first = f.mount(new ArrayList<>(), store, hide, stack);
        check(first.size() == 2 && "Hide tip".equals(first.get(0).node.optString("label", "")), "first mount");
        first.get(0).view.requestFocus();
        check(store.apply(store.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null), "tip toggles");
        List<MountedNode> second = f.mount(first, store, hide, stack);
        check(second.size() == 1 && second.get(0) == first.get(1) && !"delete".equals(first.get(0).node.optString("action", "")) && focused == f.root && f.root.inTouchMode, "hide slot");

        JSONObject more = new JSONObject(`+tree(hiddenDelete, showMore)+`);
        LocalStore moreStore = new LocalStore(); moreStore.sync(more);
        List<MountedNode> before = f.mount(new ArrayList<>(), moreStore, more, stack);
        check(before.size() == 1 && "More".equals(before.get(0).node.optString("label", "")), "More alone");
        before.get(0).view.requestFocus();
        check(moreStore.apply(moreStore.resolve(more).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null), "More toggles");
        List<MountedNode> after = f.mount(before, moreStore, more, stack);
        check(after.size() == 2 && after.get(1) == before.get(0) && "More".equals(before.get(0).node.optString("label", "")) && focused == before.get(0).view, "More keeps view");

        OverlayLayer layer = new OverlayLayer(); View panel = new View(); panel.parent = layer;
        LocalStore sheetStore = new LocalStore(); sheetStore.sync(hide);
        List<MountedNode> inSheet = f.mount(new ArrayList<>(), sheetStore, hide, panel);
        inSheet.get(0).view.requestFocus();
        sheetStore.apply(sheetStore.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null);
        f.mount(inSheet, sheetStore, hide, panel);
        check(focused == layer, "focus to open overlay");

        layer.open = false;
        check(sheetStore.apply(new JSONObject("{\"key\":\"tip\",\"op\":\"toggle\",\"scope\":\"#root\"}"), null), "tip back");
        List<MountedNode> shown = f.mount(new ArrayList<>(), sheetStore, hide, panel);
        check(shown.size() == 2, "tip shown");
        shown.get(0).view.requestFocus();
        sheetStore.apply(sheetStore.resolve(hide).optJSONArray("children").optJSONObject(0).optJSONObject("localMutation"), null);
        f.mount(shown, sheetStore, hide, panel);
        check(focused == f.root, "closed overlay not focus target");

        f.keyedSiblingBeforeFocusedInput("local state", new LocalStore(),
            new JSONObject(`+tree(saved, name, save)+`), new JSONObject(`+tree(name, save)+`), new JSONObject(`+tree(taken, name, save)+`), stack);
        f.keyedSiblingBeforeFocusedInput("plain tree", null,
            new JSONObject(`+plain(saved, name, save)+`), new JSONObject(`+plain(name, save)+`), new JSONObject(`+plain(taken, name, save)+`), stack);
        System.out.println("PASS");
    }`)
}

func TestAndroidDragBoardRulesJVM(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	dir := t.TempDir()
	files := writeJavaFiles(t, dir, map[string]string{
		"dev/gofastr/nativeui/DragBoard.java": readAndroidSrc(t, "DragBoard.java"),
		"dev/gofastr/nativeui/DragBoardCheck.java": `package dev.gofastr.nativeui;
import java.util.*;
public class DragBoardCheck {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static String show(DragBoard.Slot s) { return s.index + ":" + s.before + ":" + s.after + ":" + s.same; }
    static String flags(boolean[] kept) { StringBuilder b = new StringBuilder(); for (boolean k : kept) b.append(k ? '1' : '0'); return b.toString(); }
    public static void main(String[] args) {
        // Three cards stacked from 40 to 180, 40 tall with a 10 gap.
        float[] starts = {40, 90, 140}, ends = {80, 130, 180};
        check(DragBoard.indexAt(starts, ends, 0, false) == 0, "above the first");
        check(DragBoard.indexAt(starts, ends, 59, false) == 0 && DragBoard.indexAt(starts, ends, 61, false) == 1, "the middle of a card decides");
        check(DragBoard.indexAt(starts, ends, 150, false) == 2 && DragBoard.indexAt(starts, ends, 161, false) == 3, "last card");
        check(DragBoard.indexAt(starts, ends, 9000, false) == 3, "past the last card is the end");
        check(DragBoard.indexAt(new float[0], new float[0], 50, false) == 0, "an empty target");
        // A right-to-left row runs from the right: positions past a middle come first.
        float[] rtlStarts = {200, 100, 0}, rtlEnds = {280, 180, 80};
        check(DragBoard.indexAt(rtlStarts, rtlEnds, 260, true) == 0 && DragBoard.indexAt(rtlStarts, rtlEnds, 150, true) == 1 && DragBoard.indexAt(rtlStarts, rtlEnds, 10, true) == 3, "right to left");

        List<String> ids = List.of("a", "b", "c");
        check(show(DragBoard.slot(ids, "a", 2)).equals("2::c:false"), "end: " + show(DragBoard.slot(ids, "a", 2)));
        check(show(DragBoard.slot(ids, "a", 1)).equals("1:c:b:false"), "between: " + show(DragBoard.slot(ids, "a", 1)));
        check(show(DragBoard.slot(ids, "a", 0)).equals("0:b::true"), "its own place at the start");
        check(show(DragBoard.slot(ids, "b", 1)).equals("1:c:a:true"), "its own place in the middle");
        check(show(DragBoard.slot(ids, "c", 2)).equals("2::b:true") && DragBoard.slot(ids, "c", -1).same && DragBoard.slot(ids, "c", 99).same, "its own place at the end");
        check(show(DragBoard.slot(ids, "x", 0)).equals("0:a::false") && show(DragBoard.slot(ids, "x", -1)).equals("3::c:false"), "a node from another target is never in place");
        check(show(DragBoard.slot(List.of(), "x", -1)).equals("0:::false"), "an empty target has no neighbors");

        check(DragBoard.edgeSpeed(64, 64, 900) == 0f && DragBoard.edgeSpeed(100, 64, 900) == 0f, "outside the zone");
        check(DragBoard.edgeSpeed(0, 64, 900) == 900f && DragBoard.edgeSpeed(-20, 64, 900) == 900f, "full speed at and past the edge");
        check(DragBoard.edgeSpeed(16, 64, 900) > DragBoard.edgeSpeed(32, 64, 900) && DragBoard.edgeSpeed(32, 64, 900) > DragBoard.edgeSpeed(60, 64, 900), "faster nearer the edge");
        check(DragBoard.edgeSpeed(63, 64, 900) >= 60f && DragBoard.edgeSpeed(10, 0, 900) == 0f, "a floor inside the zone, nothing without one");
        check(DragBoard.edgeVelocity(790, 0, 800, 64, 900) > 0 && DragBoard.edgeVelocity(10, 0, 800, 64, 900) < 0 && DragBoard.edgeVelocity(400, 0, 800, 64, 900) == 0f, "direction");
        check(DragBoard.edgeVelocity(820, 0, 800, 64, 900) == 900f && DragBoard.edgeVelocity(900, 0, 800, 64, 900) == 0f, "just past the edge still drives, far past does not");
        check(DragBoard.edgeVelocity(50, 0, 90, 64, 900) == 0f && DragBoard.edgeVelocity(5, 0, 90, 64, 900) < 0, "a small area keeps a middle that does not scroll");
        check(DragBoard.edgeVelocity(5, 10, 10, 64, 900) == 0f, "an area that is not visible");

        // The page, a list inside it and its rows: the first row that starts in view anchors, not its containers.
        check(DragBoard.anchorIndex(new int[]{-500, -480, -30, 50, 130}, new int[]{2000, 1900, 80, 80, 80}, 600) == 3, "first row starting in view");
        check(DragBoard.anchorIndex(new int[]{0, 0, 0, 80}, new int[]{900, 880, 80, 80}, 600) == 2, "at the top the innermost item wins");
        check(DragBoard.anchorIndex(new int[]{-500, -900}, new int[]{2000, 2000}, 600) == 0, "only containers in view: the lowest start");
        check(DragBoard.anchorIndex(new int[]{700, -90}, new int[]{80, 80}, 600) == -1 && DragBoard.anchorIndex(new int[0], new int[0], 600) == -1, "nothing in view");
        check(DragBoard.anchorIndex(new int[]{10}, new int[]{0}, 600) == -1, "an item without height");
        check(DragBoard.revealDelta("", 300, 40, 600) == 300 && DragBoard.revealDelta("top", -50, 40, 600) == -50, "top");
        check(DragBoard.revealDelta("center", 300, 40, 600) == 20 && DragBoard.revealDelta("center", 0, 40, 600) == -280, "center");
        check(DragBoard.scrollKey("", "top", true, "t").isEmpty() && DragBoard.scrollKey(null, "", false, "").isEmpty(), "no id, no request");
        check(DragBoard.scrollKey("row", "", false, "").equals(DragBoard.scrollKey("row", null, false, null)), "the same request");
        check(!DragBoard.scrollKey("row", "", false, "1").equals(DragBoard.scrollKey("row", "", false, "2"))
            && !DragBoard.scrollKey("row", "center", false, "").equals(DragBoard.scrollKey("row", "", false, ""))
            && !DragBoard.scrollKey("row", "", true, "").equals(DragBoard.scrollKey("row", "", false, "")), "a new value is a new request");

        // Reading place after a reorder: only items that kept their order can anchor it.
        String[] was = {"a", "b", "c", "d", "e"};
        check(flags(DragBoard.keptOrder(was, was)).equals("11111") && flags(DragBoard.keptOrder(was, new String[]{"x", "y", "a", "b", "c", "d", "e"})).equals("11111"), "rows added above keep every row");
        check(flags(DragBoard.keptOrder(was, new String[]{"a", "c", "d", "e", "b"})).equals("10111"), "a row moved to the end: " + flags(DragBoard.keptOrder(was, new String[]{"a", "c", "d", "e", "b"})));
        check(flags(DragBoard.keptOrder(was, new String[]{"d", "a", "b", "c", "e"})).equals("11101"), "a row moved to the top");
        check(flags(DragBoard.keptOrder(was, new String[]{"a", "c", "e"})).equals("10101") && flags(DragBoard.keptOrder(was, new String[0])).equals("00000") && DragBoard.keptOrder(new String[0], was).length == 0, "removed rows are not kept");
        check(flags(DragBoard.keptOrder(was, new String[]{"e", "d", "c", "b", "a"})).chars().filter(ch -> ch == '1').count() == 1, "a full reversal keeps one");
        int[] seenTops = {-110, -30, 50, 130, 210}, seenHeights = {80, 80, 80, 80, 80};
        boolean[] all = {true, true, true, true, true};
        check(DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, was, all) == 2, "nothing moved: the first row in view");
        check(DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, new String[]{"a", "b", "d", "e", "c"}, all) == 3
            && DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, new String[]{"c", "a", "b", "d", "e"}, all) == 3, "the first row in view moved away: the next one anchors");
        check(DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, new String[]{"x", "a", "b", "d", "e"}, all) == 3, "the first row in view was removed while one was added above");
        check(DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, was, new boolean[]{true, true, false, true, true}) == 3, "a row with no place on screen now is skipped");
        check(DragBoard.keptAnchorIndex(was, seenTops, seenHeights, 600, new String[]{"x"}, all) == -1, "nothing survived");
        check(DragBoard.compareOrder(new int[]{0, 2}, new int[]{0, 10}) < 0 && DragBoard.compareOrder(new int[]{1}, new int[]{0, 9}) > 0, "siblings in order");
        check(DragBoard.compareOrder(new int[]{0}, new int[]{0, 0}) < 0 && DragBoard.compareOrder(new int[]{3, 1}, new int[]{3, 1}) == 0, "a container comes before its children");
        check(DragBoard.clampOffset(700, 400) == 400 && DragBoard.clampOffset(-20, 400) == 0 && DragBoard.clampOffset(120, 400) == 120 && DragBoard.clampOffset(50, -10) == 0, "an offset stays in the scroll range");
    }
}`,
	})
	runJavaClass(t, compileJava(t, dir, files), "dev.gofastr.nativeui.DragBoardCheck", nil, nil)
}
