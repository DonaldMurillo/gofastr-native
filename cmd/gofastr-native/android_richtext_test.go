package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidRichTextActivityWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put(RichText.CAPABILITY, "available");`) {
		t.Fatal("GofastrActivity must advertise rich-text/v1 in hello")
	}
	lock := androidJavaSection(t, activity, "private void lockProtectedFrames()", "private void reopenLocked()")
	if !strings.Contains(lock, "frame.richText.clear(frame.richTextView);frame.richTextView=null;") {
		t.Fatal("lockProtectedFrames must clear retained rich text views")
	}
	update := androidJavaSection(t, activity, "void update() {", "void reconcileComponents()")
	for _, want := range []string{
		`screen.optJSONArray("richText")`,
		`richTextView.setAutoLinkMask(0);`,
		`richTextView.setLinksClickable(false);`,
		`richTextView.setTextIsSelectable(true);`,
		`identify(richTextView,RichText.VIEW_ID);`,
		`richText.bind(richTextView,rich);`,
		`richText.clear(richTextView);`,
	} {
		if !strings.Contains(update, want) {
			t.Errorf("Frame.update() missing rich-text wiring %q", want)
		}
	}
}

func TestAndroidRichTextHelloDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "RichTextHelloChecks", `
import java.util.*;

class RichTextHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final int level;
    int calls;
    RichTextHelloChecks(int level) { this.level = level; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (level == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (level < 2 && caps.has("lifecycle/v1")) return invalid("lifecycle/v1");
        if (level < 3 && caps.has(RichText.CAPABILITY)) return invalid(RichText.CAPABILITY);
        return hello;
    }

    static JSONObject invalid(String capability) {
        return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
    }

    void verify(int attempts, boolean richText, boolean lifecycle, boolean hasOps) throws Exception {
        JSONObject accepted = connect(
                Map.of("lifecycle/v1", "available", RichText.CAPABILITY, "available"),
                Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject caps = accepted.getJSONObject("capabilities");
        boolean opsPresent = accepted.has("operations");
        if (calls != attempts || caps.has(RichText.CAPABILITY) != richText ||
                caps.has("lifecycle/v1") != lifecycle || opsPresent != hasOps) {
            throw new AssertionError("level=" + level + " calls=" + calls + " accepted=" + accepted);
        }
    }

    public static void main(String[] args) throws Exception {
        new RichTextHelloChecks(3).verify(1, true, true, true);
        new RichTextHelloChecks(2).verify(2, false, true, true);
        new RichTextHelloChecks(1).verify(2, false, false, true);
        new RichTextHelloChecks(0).verify(2, false, false, false);
    }
`+connect+"\n}")
}

func TestAndroidRichTextRenderingAndRefresh(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(galleryApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Kind:    "hello",
		Version: 1,
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityRichText:   nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("android hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(t.Context(), nativeui.Command{
		Kind:       "open",
		Version:    1,
		Connection: hello.Connection,
		Route:      "/gallery/rich-text",
	})
	if opened.Error != nil || opened.Screen == nil || len(opened.Screen.RichText) == 0 {
		t.Fatalf("open /gallery/rich-text failed: %+v", opened)
	}
	updated := rt.Handle(t.Context(), nativeui.Command{
		Kind:       "action",
		Version:    1,
		Connection: hello.Connection,
		Instance:   opened.Instance,
		Revision:   opened.Revision,
		RequestID:  "rich-text-update-1",
		Action:     "update",
	})
	if updated.Error != nil {
		t.Fatalf("gallery rich-text update action failed: %+v", updated.Error)
	}
	refreshed := rt.Handle(t.Context(), nativeui.Command{
		Kind:       "open",
		Version:    1,
		Connection: hello.Connection,
		Route:      "/gallery/rich-text",
	})
	if refreshed.Error != nil || refreshed.Screen == nil || !strings.Contains(refreshed.Screen.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("refreshed /gallery/rich-text unexpected: %+v", refreshed)
	}

	unicodeScreen := nativeui.Screen{
		Title: "Literal markup",
		RichText: nativeui.RichText{
			{Text: "{\\rtf1 <b>literal</b>}\n"},
			{Text: "\U0001F600 Café ", Bold: true},
			{Text: "hours", Bold: true},
			{Text: " https://example.invalid"},
		},
	}
	maxSpansScreen := nativeui.Screen{
		Title:    "Max spans",
		RichText: slices.Repeat(nativeui.RichText{{Text: "é", Bold: true}}, 64),
	}
	// Validate custom screens through nativeui.New + Render so only valid wire JSON is tested.
	validateAndEncode := func(name string, screen nativeui.Screen) []byte {
		t.Helper()
		app, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(_ context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				return screen, nil
			},
		})
		if err != nil {
			t.Fatalf("%s app: %v", name, err)
		}
		rendered, err := app.Render(t.Context(), "/", nil)
		if err != nil {
			t.Fatalf("%s render: %v", name, err)
		}
		data, err := json.Marshal(rendered)
		if err != nil {
			t.Fatalf("%s marshal: %v", name, err)
		}
		return data
	}

	dir := t.TempDir()
	writeFile := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	beforeBytes, err := json.Marshal(opened.Screen)
	if err != nil {
		t.Fatal(err)
	}
	afterBytes, err := json.Marshal(refreshed.Screen)
	if err != nil {
		t.Fatal(err)
	}
	beforePath := writeFile("gallery_before.json", beforeBytes)
	afterPath := writeFile("gallery_after.json", afterBytes)
	unicodePath := writeFile("unicode_markup.json", validateAndEncode("unicode", unicodeScreen))
	maxPath := writeFile("max_spans.json", validateAndEncode("max", maxSpansScreen))

	richTextSource, err := renderandroid.Sources.ReadFile("RichText.java")
	if err != nil {
		t.Fatal(err)
	}
	fixtureSource, err := os.ReadFile(filepath.Join("testdata", "AndroidRichTextFixture.java"))
	if err != nil {
		t.Fatal(err)
	}

	javaSources := map[string]string{
		"dev/gofastr/nativeui/RichText.java":               string(richTextSource),
		"dev/gofastr/nativeui/AndroidRichTextFixture.java": string(fixtureSource),
		"android/graphics/Typeface.java": `package android.graphics;
public class Typeface {
    public static final int NORMAL = 0;
    public static final int BOLD = 1;
}`,
		"android/text/Spanned.java": `package android.text;
public interface Spanned extends CharSequence {
    int SPAN_EXCLUSIVE_EXCLUSIVE = 33;
}`,
		"android/text/Spannable.java": `package android.text;
public interface Spannable extends Spanned {
    void setSpan(Object what, int start, int end, int flags);
}`,
		"android/text/style/StyleSpan.java": `package android.text.style;
public class StyleSpan {
    private final int style;
    public StyleSpan(int style) { this.style = style; }
    public int getStyle() { return style; }
}`,
		"android/text/SpannableStringBuilder.java": `package android.text;
import java.util.ArrayList;
import java.util.List;
public class SpannableStringBuilder implements Spannable {
    public static final class SpanEntry {
        public final Object what;
        public final int start, end, flags;
        SpanEntry(Object what, int start, int end, int flags) {
            this.what = what; this.start = start; this.end = end; this.flags = flags;
        }
    }
    private final StringBuilder text = new StringBuilder();
    public final List<SpanEntry> spans = new ArrayList<>();
    public int selStart = -1, selEnd = -1;
    public SpannableStringBuilder() {}
    public SpannableStringBuilder(CharSequence source) { if (source != null) text.append(source); }
    public SpannableStringBuilder append(CharSequence part) { text.append(part); return this; }
    @Override public void setSpan(Object what, int start, int end, int flags) {
        if (start < 0 || end < start || end > text.length()) {
            throw new IndexOutOfBoundsException("span [" + start + "," + end + ") out of 0.." + text.length());
        }
        spans.add(new SpanEntry(what, start, end, flags));
    }
    @Override public int length() { return text.length(); }
    @Override public char charAt(int index) { return text.charAt(index); }
    @Override public CharSequence subSequence(int start, int end) { return text.subSequence(start, end); }
    @Override public String toString() { return text.toString(); }
}`,
		"android/text/Selection.java": `package android.text;
public final class Selection {
    public static void setSelection(Spannable text, int start, int stop) {
        if (start < 0 || stop < 0 || start > text.length() || stop > text.length()) {
            throw new IndexOutOfBoundsException("selection [" + start + "," + stop + ") out of 0.." + text.length());
        }
        SpannableStringBuilder builder = (SpannableStringBuilder) text;
        builder.selStart = start;
        builder.selEnd = stop;
    }
}`,
		"android/view/View.java": `package android.view;
public class View {
    public static final int VISIBLE = 0;
    public static final int GONE = 8;
    private int visibility = VISIBLE;
    public boolean focused;
    public int getVisibility() { return visibility; }
    public void setVisibility(int value) { visibility = value; }
    public boolean hasFocus() { return focused; }
}`,
		"android/widget/TextView.java": `package android.widget;
import android.text.SpannableStringBuilder;
import android.view.View;
public class TextView extends View {
    public enum BufferType { NORMAL, SPANNABLE, EDITABLE }
    private CharSequence text = new SpannableStringBuilder();
    public BufferType lastBufferType;
    public int setTextCalls;
    public CharSequence getText() { return text; }
    public void setText(CharSequence value) {
        setText(value, BufferType.NORMAL);
    }
    public void setText(CharSequence value, BufferType type) {
        setTextCalls++;
        lastBufferType = type;
        if (value instanceof SpannableStringBuilder) {
            text = value;
        } else {
            text = new SpannableStringBuilder(value == null ? "" : value);
        }
    }
    public int getSelectionStart() {
        return text instanceof SpannableStringBuilder ? ((SpannableStringBuilder) text).selStart : -1;
    }
    public int getSelectionEnd() {
        return text instanceof SpannableStringBuilder ? ((SpannableStringBuilder) text).selEnd : -1;
    }
}`,
		"org/json/JSONParser.java": `package org.json;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
final class JSONParser {
    private final String input;
    private int pos;
    JSONParser(String input) { this.input = input; }
    Object parseValue() {
        skipWhitespace();
        if (pos >= input.length()) throw new IllegalArgumentException("unexpected end of JSON");
        char ch = input.charAt(pos);
        switch (ch) {
            case '{': return parseObject();
            case '[': return parseArray();
            case '"': return parseString();
            case 't': expect("true"); return Boolean.TRUE;
            case 'f': expect("false"); return Boolean.FALSE;
            case 'n': expect("null"); return JSONObject.NULL;
            default:
                if (ch == '-' || (ch >= '0' && ch <= '9')) return parseNumber();
                throw new IllegalArgumentException("unexpected char '" + ch + "' at " + pos);
        }
    }
    JSONObject parseObject() {
        expect("{");
        Map<String, Object> fields = new LinkedHashMap<>();
        skipWhitespace();
        if (peek('}')) { pos++; return new JSONObject(fields); }
        for (;;) {
            skipWhitespace();
            String key = parseString();
            skipWhitespace();
            expect(":");
            Object value = parseValue();
            fields.put(key, value);
            skipWhitespace();
            if (peek(',')) { pos++; continue; }
            expect("}");
            return new JSONObject(fields);
        }
    }
    JSONArray parseArray() {
        expect("[");
        List<Object> items = new ArrayList<>();
        skipWhitespace();
        if (peek(']')) { pos++; return new JSONArray(items); }
        for (;;) {
            items.add(parseValue());
            skipWhitespace();
            if (peek(',')) { pos++; continue; }
            expect("]");
            return new JSONArray(items);
        }
    }
    private String parseString() {
        expect("\"");
        StringBuilder out = new StringBuilder();
        while (pos < input.length()) {
            char ch = input.charAt(pos++);
            if (ch == '"') return out.toString();
            if (ch == '\\') {
                char esc = input.charAt(pos++);
                switch (esc) {
                    case '"': out.append('"'); break;
                    case '\\': out.append('\\'); break;
                    case '/': out.append('/'); break;
                    case 'b': out.append('\b'); break;
                    case 'f': out.append('\f'); break;
                    case 'n': out.append('\n'); break;
                    case 'r': out.append('\r'); break;
                    case 't': out.append('\t'); break;
                    case 'u':
                        String hex = input.substring(pos, pos + 4);
                        pos += 4;
                        out.append((char) Integer.parseInt(hex, 16));
                        break;
                    default: throw new IllegalArgumentException("bad escape \\" + esc);
                }
            } else {
                out.append(ch);
            }
        }
        throw new IllegalArgumentException("unterminated string");
    }
    private Number parseNumber() {
        int start = pos;
        if (peek('-')) pos++;
        while (pos < input.length() && Character.isDigit(input.charAt(pos))) pos++;
        boolean decimal = false;
        if (peek('.')) {
            decimal = true;
            pos++;
            while (pos < input.length() && Character.isDigit(input.charAt(pos))) pos++;
        }
        if (peek('e') || peek('E')) {
            decimal = true;
            pos++;
            if (peek('+') || peek('-')) pos++;
            while (pos < input.length() && Character.isDigit(input.charAt(pos))) pos++;
        }
        String token = input.substring(start, pos);
        return decimal ? Double.valueOf(token) : Long.valueOf(token);
    }
    private void skipWhitespace() {
        while (pos < input.length() && Character.isWhitespace(input.charAt(pos))) pos++;
    }
    private boolean peek(char ch) { return pos < input.length() && input.charAt(pos) == ch; }
    private void expect(String literal) {
        if (!input.startsWith(literal, pos)) {
            throw new IllegalArgumentException("expected " + literal + " at " + pos);
        }
        pos += literal.length();
    }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String, Object> fields;
    public JSONObject() { this.fields = new LinkedHashMap<>(); }
    JSONObject(Map<String, Object> fields) { this.fields = fields; }
    public static JSONObject parse(String raw) { return new JSONParser(raw).parseObject(); }
    public boolean isNull(String key) { Object v = fields.get(key); return v == null || v == NULL; }
    public Object opt(String key) { Object v = fields.get(key); return v == NULL ? null : v; }
    public JSONArray optJSONArray(String key) { Object v = fields.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items;
    public JSONArray() { this.items = new ArrayList<>(); }
    JSONArray(List<Object> items) { this.items = items; }
    public static JSONArray parse(String raw) { return new JSONParser(raw).parseArray(); }
    public int length() { return items.size(); }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object v = items.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
}`,
	}

	classesDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	javacArgs := []string{"--release", "11", "-encoding", "UTF-8", "-d", classesDir}
	for rel, content := range javaSources {
		javacArgs = append(javacArgs, writeFile(filepath.Join("src", filepath.FromSlash(rel)), []byte(content)))
	}
	if output, err := exec.Command(javac, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android rich-text fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", classesDir, "dev.gofastr.nativeui.AndroidRichTextFixture", beforePath, afterPath, unicodePath, maxPath).CombinedOutput(); err != nil {
		t.Fatalf("run Android rich-text fixture: %v\n%s", err, output)
	}
}
