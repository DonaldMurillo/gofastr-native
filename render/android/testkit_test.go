//gofastr:test-reads cmd/gofastr-native/testdata/named_jobs_android.txt
//gofastr:test-reads nativeui/testdata/text_input_fit.json

package android_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustVal[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func readAndroidSrc(t *testing.T, name string) string {
	t.Helper()
	return string(mustVal(renderandroid.Sources.ReadFile(name))(t))
}

func javaSectionBetween(t *testing.T, source, start, end string) string {
	t.Helper()
	i := strings.Index(source, start)
	if i < 0 {
		t.Fatalf("missing start marker %q", start)
	}
	j := strings.Index(source[i:], end)
	if j < 0 {
		t.Fatalf("missing end marker %q after %q", end, start)
	}
	return source[i : i+j]
}

func assertContainsAll(t *testing.T, label, text string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if !strings.Contains(text, token) {
			t.Errorf("%s missing %q", label, token)
		}
	}
}

func assertNotContainsAny(t *testing.T, label, text string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if strings.Contains(text, token) {
			t.Errorf("%s unexpectedly contains %q", label, token)
		}
	}
}

func parseJavaInt(t *testing.T, source, name string) int {
	t.Helper()
	re := regexp.MustCompile(`(?m)^\s*static\s+final\s+(?:int|long)\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`)
	match := re.FindStringSubmatch(source)
	if len(match) != 2 {
		t.Fatalf("missing Java constant %s", name)
	}
	expr := strings.TrimSpace(strings.Split(match[1], "//")[0])
	expr = strings.TrimSuffix(strings.ReplaceAll(expr, "_", ""), "L")
	if left, right, ok := strings.Cut(expr, "<<"); ok {
		a := mustVal(strconv.Atoi(strings.TrimSpace(left)))(t)
		b := mustVal(strconv.Atoi(strings.TrimSpace(right)))(t)
		return a << b
	}
	return mustVal(strconv.Atoi(expr))(t)
}

func mustMarshalQuote(t *testing.T, v any) string {
	t.Helper()
	return strconv.Quote(string(mustVal(json.Marshal(v))(t)))
}

func writeJavaFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	must(t, os.MkdirAll(filepath.Dir(full), 0o755))
	must(t, os.WriteFile(full, []byte(content), 0o600))
	return full
}

func writeJavaFiles(t *testing.T, root string, files map[string]string) []string {
	t.Helper()
	paths := make([]string, 0, len(files))
	for rel, body := range files {
		paths = append(paths, writeJavaFile(t, root, rel, body))
	}
	return paths
}

func requireJava(t *testing.T) string {
	t.Helper()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	return java
}

func requireJDK(t *testing.T) (string, string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	return javac, requireJava(t)
}

func runSingleJava(t *testing.T, name, program string) {
	t.Helper()
	java := requireJava(t)
	path := writeJavaFile(t, t.TempDir(), name+".java", program)
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("%s failed: %v\n%s", name, err, out)
	}
}

func compileJava(t *testing.T, dir string, files []string, extraArgs ...string) string {
	t.Helper()
	javac, _ := requireJDK(t)
	classes := filepath.Join(dir, "classes")
	must(t, os.MkdirAll(classes, 0o755))
	args := append(append([]string{"--release", "11", "-encoding", "UTF-8"}, extraArgs...), "-d", classes)
	args = append(args, files...)
	if out, err := exec.CommandContext(t.Context(), javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	return classes
}

func runJavaClass(t *testing.T, classesDir, mainClass string, jvmArgs []string, stdin []byte, args ...string) string {
	t.Helper()
	java := requireJava(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmdArgs := append(append([]string(nil), jvmArgs...), "-cp", classesDir, mainClass)
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(ctx, java, cmdArgs...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s failed: %v\nstdout:\n%s\nstderr:\n%s", mainClass, err, out, stderr.String())
	}
	return string(out)
}

func sendRuntimeJSON(t *testing.T, rt *nativeui.Runtime, cmd nativeui.Command) nativeui.Reply {
	t.Helper()
	cmd.Version = nativeui.ProtocolVersion
	raw := mustVal(json.Marshal(cmd))(t)
	resp := mustVal(rt.CommandJSON(t.Context(), string(raw)))(t)
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(resp), &reply); err != nil || reply.Error != nil {
		t.Fatalf("%s: %v, reply %s", cmd.Kind, err, resp)
	}
	return reply
}

// androidConnectPeers defines capability peer constants referenced by GofastrActivity.connect.
const androidConnectPeers = `    static final class BluetoothLE { static final String CAPABILITY = "bluetooth-le/v1", GATT_CAPABILITY = "bluetooth-le-gatt/v1", CONNECT = "connect", SCAN = "scan"; }
    static final class MotionSensors { static final String CAPABILITY = "motion/v1", STEPS = "steps"; }
    static final class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static final class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static final class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static final class NfcReader { static final String CAPABILITY = "nfc/v1", WRITE_NDEF = "write-ndef"; }
    static final class AudioObserver { static final String CAPABILITY = "audio/v1", SELECT_ROUTE = "select-route"; }
    static final class BackgroundLocation { static final String AUTHORIZE = "authorize-background", START = "start-background", STOP = "stop-background", OBSERVE = "observe-background"; }
    static final class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
    static final class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static final class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static final class Grids { static final String CAPABILITY = "grid/v1"; }
    static final class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static final class PhotoLibrary { static final String CAPABILITY = "photos/v1", LIBRARY = "library", PICK_MEDIA = "pick-media"; }
`

const baseBuildStub = `package android.os;
public class Build { public static class VERSION { public static int SDK_INT = 34; } }
`

// orgJSONStubs provides a shared org.json implementation for multi-file JVM tests.
var orgJSONStubs = map[string]string{
	"org/json/JSONException.java": `package org.json;
public class JSONException extends RuntimeException {
    public JSONException(String message) { super(message); }
}`,
	"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray extends ArrayList<Object> {
    public JSONArray() {}
    public JSONArray(Collection<?> values) { super(values); }
    public JSONArray put(Object v) { add(v); return this; }
    public int length() { return size(); }
    public JSONObject optJSONObject(int i) {
        Object v = i >= 0 && i < size() ? get(i) : null;
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() {
        StringJoiner j = new StringJoiner(",", "[", "]");
        for (Object v : this) j.add(JSONObject.encodeValue(v));
        return j.toString();
    }
}`,
	"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject extends LinkedHashMap<String, Object> {
    public static final Object NULL = new Object();
    public JSONObject() {}
    public JSONObject(Map<String, ?> map) { super(map); }
    public JSONObject(String json) {
        Parser p = new Parser(json);
        Object parsed = p.val();
        p.ws();
        if (!(parsed instanceof JSONObject) || p.pos != json.length()) throw new JSONException("Invalid JSON object");
        putAll((JSONObject) parsed);
    }
    @Override public JSONObject put(String k, Object v) {
        if (v == null) super.remove(k); else super.put(k, v);
        return this;
    }
    public boolean has(String k) { return containsKey(k); }
    public boolean isNull(String k) { Object v = get(k); return v == null || v == NULL; }
    public Object opt(String k) { return get(k); }
    public Iterator<String> keys() { return keySet().iterator(); }
    public JSONObject getJSONObject(String k) { return (JSONObject) get(k); }
    public JSONObject optJSONObject(String k) { Object v = get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String k) { Object v = get(k); return v instanceof JSONArray ? (JSONArray) v : null; }
    public String optString(String k) { return optString(k, ""); }
    public String optString(String k, String fb) { Object v = get(k); return (v == null || v == NULL) ? fb : String.valueOf(v); }
    public boolean optBoolean(String k) { return optBoolean(k, false); }
    public boolean optBoolean(String k, boolean fb) { Object v = get(k); return v instanceof Boolean ? (Boolean) v : fb; }
    public int optInt(String k, int fb) { Object v = get(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
    public long optLong(String k) { return optLong(k, 0); }
    public long optLong(String k, long fb) { Object v = get(k); return v instanceof Number ? ((Number) v).longValue() : fb; }
    public String getString(String k) {
        Object v = get(k);
        if (!(v instanceof String)) throw new JSONException("Missing string " + k);
        return (String) v;
    }
    public long getLong(String k) {
        Object v = get(k);
        if (!(v instanceof Number)) throw new JSONException("Missing long " + k);
        return ((Number) v).longValue();
    }
    @Override public String toString() {
        StringJoiner j = new StringJoiner(",", "{", "}");
        forEach((k, v) -> j.add(quote(k) + ":" + encodeValue(v)));
        return j.toString();
    }
    static String encodeValue(Object v) {
        if (v == null || v == NULL) return "null";
        if (v instanceof String) return quote((String) v);
        if (v instanceof Number || v instanceof Boolean || v instanceof JSONObject || v instanceof JSONArray) return v.toString();
        return quote(String.valueOf(v));
    }
    public static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\b': sb.append("\\b"); break;
                case '\f': sb.append("\\f"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default: sb.append(c < 0x20 ? String.format("\\u%04x", (int) c) : c);
            }
        }
        return sb.append('"').toString();
    }
    private static final class Parser {
        final String s; int pos;
        Parser(String s) { this.s = s; }
        void ws() { while (pos < s.length() && Character.isWhitespace(s.charAt(pos))) pos++; }
        Object val() {
            ws();
            if (pos >= s.length()) throw new JSONException("eof");
            char c = s.charAt(pos);
            if (c == '{') return obj();
            if (c == '[') return arr();
            if (c == '"') return str();
            if (s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
            if (s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
            if (s.startsWith("null", pos)) { pos += 4; return NULL; }
            return num();
        }
        JSONObject obj() {
            pos++; ws();
            JSONObject o = new JSONObject();
            if (pos < s.length() && s.charAt(pos) == '}') { pos++; return o; }
            for (;;) {
                ws(); String k = str(); ws();
                if (pos >= s.length() || s.charAt(pos++) != ':') throw new JSONException("expected :");
                o.put(k, val()); ws();
                if (pos >= s.length()) throw new JSONException("unterminated object");
                char sep = s.charAt(pos++);
                if (sep == '}') return o;
                if (sep != ',') throw new JSONException("expected , or }");
            }
        }
        JSONArray arr() {
            pos++; ws();
            JSONArray a = new JSONArray();
            if (pos < s.length() && s.charAt(pos) == ']') { pos++; return a; }
            for (;;) {
                a.put(val()); ws();
                if (pos >= s.length()) throw new JSONException("unterminated array");
                char sep = s.charAt(pos++);
                if (sep == ']') return a;
                if (sep != ',') throw new JSONException("expected , or ]");
            }
        }
        String str() {
            if (pos >= s.length() || s.charAt(pos++) != '"') throw new JSONException("expected string");
            StringBuilder sb = new StringBuilder();
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') return sb.toString();
                if (c != '\\') { sb.append(c); continue; }
                char e = s.charAt(pos++);
                switch (e) {
                    case '"': case '\\': case '/': sb.append(e); break;
                    case 'b': sb.append('\b'); break;
                    case 'f': sb.append('\f'); break;
                    case 'n': sb.append('\n'); break;
                    case 'r': sb.append('\r'); break;
                    case 't': sb.append('\t'); break;
                    case 'u': sb.append((char) Integer.parseInt(s.substring(pos, pos + 4), 16)); pos += 4; break;
                    default: throw new JSONException("bad escape");
                }
            }
            throw new JSONException("unterminated string");
        }
        Number num() {
            int start = pos;
            if (s.charAt(pos) == '-') pos++;
            while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            boolean dbl = false;
            if (pos < s.length() && s.charAt(pos) == '.') { dbl = true; pos++; while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++; }
            if (pos < s.length() && (s.charAt(pos) == 'e' || s.charAt(pos) == 'E')) {
                dbl = true; pos++;
                if (pos < s.length() && (s.charAt(pos) == '+' || s.charAt(pos) == '-')) pos++;
                while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            }
            String tok = s.substring(start, pos);
            if (dbl) return Double.parseDouble(tok);
            long l = Long.parseLong(tok);
            if (l >= Integer.MIN_VALUE && l <= Integer.MAX_VALUE) return (int) l;
            return l;
        }
    }
}`,
}

// viewFixtureJSONStubs is an inline org.json stand-in for single-file JVM fixtures.
const viewFixtureJSONStubs = `    static class JSONException extends RuntimeException { JSONException(String msg) { super(msg); } }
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
                quote(sb, e.getKey()); sb.append(':'); write(sb, e.getValue());
            }
            return sb.append('}').toString();
        }
    }
    static class JSONArray {
        final List<Object> items = new ArrayList<>();
        int length() { return items.size(); }
        Object get(int i) { return items.get(i); }
        JSONArray put(Object v) { items.add(v); return this; }
        JSONArray put(int i, Object v) { while (items.size() <= i) items.add(null); items.set(i, v); return this; }
        int optInt(int i, int fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof Number ? ((Number) v).intValue() : fb; }
        String optString(int i, String fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof String ? (String) v : fb; }
        JSONObject optJSONObject(int i) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof JSONObject ? (JSONObject) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("[");
            for (int i = 0; i < items.size(); i++) { if (i > 0) sb.append(','); write(sb, items.get(i)); }
            return sb.append(']').toString();
        }
    }
    static void quote(StringBuilder sb, String s) {
        sb.append('"');
        for (char c : s.toCharArray()) { if (c == '"' || c == '\\') sb.append('\\'); sb.append(c); }
        sb.append('"');
    }
    static void write(StringBuilder sb, Object v) { if (v == null) sb.append("null"); else if (v instanceof String) quote(sb, (String) v); else sb.append(v); }
    static void skip(String s, int[] p) { while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++; }
    static Object parse(String s, int[] p) {
        skip(s, p);
        char c = s.charAt(p[0]);
        if (c == '{') {
            p[0]++; JSONObject obj = new JSONObject();
            while (true) {
                skip(s, p);
                if (s.charAt(p[0]) == '}') { p[0]++; return obj; }
                if (s.charAt(p[0]) == ',') { p[0]++; continue; }
                String key = (String) parse(s, p); skip(s, p); p[0]++;
                obj.put(key, parse(s, p));
            }
        }
        if (c == '[') {
            p[0]++; JSONArray arr = new JSONArray();
            while (true) {
                skip(s, p);
                if (s.charAt(p[0]) == ']') { p[0]++; return arr; }
                if (s.charAt(p[0]) == ',') { p[0]++; continue; }
                arr.put(parse(s, p));
            }
        }
        if (c == '"') {
            StringBuilder out = new StringBuilder(); p[0]++;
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
            p[0]++; return out.toString();
        }
        if (s.startsWith("true", p[0])) { p[0] += 4; return Boolean.TRUE; }
        if (s.startsWith("false", p[0])) { p[0] += 5; return Boolean.FALSE; }
        if (s.startsWith("null", p[0])) { p[0] += 4; return null; }
        int start = p[0];
        while (p[0] < s.length() && "+-0123456789.eE".indexOf(s.charAt(p[0])) >= 0) p[0]++;
        return Double.parseDouble(s.substring(start, p[0]));
    }
`
