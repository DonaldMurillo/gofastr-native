package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func readAndroidSource(t *testing.T, name string) string {
	t.Helper()
	return string(mustVal(renderandroid.Sources.ReadFile(name))(t))
}

func readAndroidResource(t *testing.T, name string) []byte {
	t.Helper()
	return mustVal(renderandroid.Resources.ReadFile(name))(t)
}

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	return mustReadStr(t, filepath.Join("testdata", filepath.FromSlash(name)))
}

func renderAndroidTemplate(t *testing.T, tmpl string, a app) []byte {
	t.Helper()
	return mustVal(render(tmpl, a))(t)
}

func androidJavaSection(t *testing.T, source, start, end string) string {
	t.Helper()
	_, rest, foundStart := strings.Cut(source, start)
	body, _, foundEnd := strings.Cut(rest, end)
	if !foundStart || !foundEnd {
		t.Fatalf("Java section not found: %s ... %s", start, end)
	}
	return start + body
}

type androidSectionCheck struct{ name, source, start, end, want string }

func assertAndroidJavaSections(t *testing.T, checks []androidSectionCheck) {
	t.Helper()
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			if section := androidJavaSection(t, tc.source, tc.start, tc.end); !strings.Contains(section, tc.want) {
				t.Errorf("%s missing %q in:\n%s", tc.name, tc.want, section)
			}
		})
	}
}

type androidSourceSectionCheck struct {
	start, end    string
	wants, avoids []string
}

func assertAndroidSourceSections(t *testing.T, source string, checks []androidSourceSectionCheck) {
	t.Helper()
	for _, tc := range checks {
		sec := androidJavaSection(t, source, tc.start, tc.end)
		assertContainsAll(t, tc.start, sec, tc.wants...)
		assertNotContainsAny(t, tc.start, sec, tc.avoids...)
	}
}

func assertAndroidFeatureCLIGating(t *testing.T, pkg, flag string) {
	t.Helper()
	assertCLI(t, 2, "", "doctor", "--platform", "android-emu", flag)
	assertCLI(t, 2, "", "build", "--platform", "windows", "--renderer", "native", "--pkg", pkg, flag, "--dry-run")
	outDir := filepath.Join(t.TempDir(), "unwritten")
	assertCLI(t, 0, "", "build", "--platform", "android-emu", "--renderer", "native", "--pkg", pkg, flag, "--out", outDir, "--dry-run")
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote output directory")
	}
}

func assertContainsAll(t *testing.T, label, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing %q", label, want)
		}
	}
}

func assertNotContainsAny(t *testing.T, label, text string, forbids ...string) {
	t.Helper()
	for _, bad := range forbids {
		if strings.Contains(text, bad) {
			t.Errorf("%s unexpectedly contains %q", label, bad)
		}
	}
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	if raw, ok := v.([]byte); ok {
		return raw
	}
	return mustVal(json.Marshal(v))(t)
}

func writeJSONFile(t *testing.T, dir, name string, v any) string {
	t.Helper()
	path := filepath.Join(dir, name)
	testWriteFile(t, path, mustMarshalJSON(t, v), 0o600)
	return path
}

func newAndroidSession(t *testing.T, app *nativeui.App, caps ...nativeui.Capability) (*nativeui.Runtime, string) {
	t.Helper()
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	capMap := map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable,
		nativeui.CapabilityEditor:     nativeui.SupportAvailable,
	}
	for _, c := range caps {
		capMap[c] = nativeui.SupportAvailable
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "hello",
		Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: capMap},
	})
	if hello.Error != nil {
		t.Fatalf("android hello failed: %+v", hello.Error)
	}
	return rt, hello.Connection
}

func newGalleryAndroidSession(t *testing.T, caps ...nativeui.Capability) (*nativeui.Runtime, string) {
	t.Helper()
	return newAndroidSession(t, mustVal(gallery.New())(t), caps...)
}

func openNativeScreen(t *testing.T, rt *nativeui.Runtime, conn, route string, values map[string]string) nativeui.Reply {
	t.Helper()
	r := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: conn, Route: route, Values: values})
	if r.Error != nil || r.Screen == nil {
		t.Fatalf("open %s: %+v", route, r)
	}
	return r
}

func runNativeAction(t *testing.T, rt *nativeui.Runtime, conn, instance string, rev uint64, reqID, action string, values map[string]string, complete bool) nativeui.Reply {
	t.Helper()
	cmd := nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "action", Connection: conn, Instance: instance, Revision: rev, RequestID: reqID, Action: action, Values: values}
	r := rt.Handle(t.Context(), cmd)
	if r.Error != nil {
		t.Fatalf("action %s: %+v", action, r.Error)
	}
	if complete {
		cmd.Kind = "complete"
		if r = rt.Handle(t.Context(), cmd); r.Error != nil {
			t.Fatalf("complete %s: %+v", action, r.Error)
		}
	}
	return r
}

func renderNativeTestScreen(t *testing.T, route string, screen nativeui.Screen, extra ...nativeui.Route) nativeui.Screen {
	t.Helper()
	routes := append([]nativeui.Route{{
		Path:   route,
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) { return screen, nil },
	}}, extra...)
	app := mustVal(nativeui.New(route, routes...))(t)
	return mustVal(app.Render(t.Context(), route, nil))(t)
}

func androidFiles(parts ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range parts {
		maps.Copy(out, m)
	}
	return out
}

func androidRenderSources(t *testing.T, names ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(names))
	for _, name := range names {
		out["dev/gofastr/nativeui/"+name] = readAndroidSource(t, name)
	}
	return out
}

var (
	javaFixtureCacheMu sync.Mutex
	javaFixtureCache   = map[string]*javaFixtureCacheEntry{}
)

type javaFixtureCacheEntry struct {
	once sync.Once
	dir  string
	out  []byte
	err  error
}

func compileAndroidJavac(t *testing.T, files map[string]string) string {
	t.Helper()
	javac, _, err := javacheck.LookJavac()
	if err != nil {
		if javac, err = exec.LookPath("javac"); err != nil {
			t.Skip("JDK unavailable")
		}
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skip("Java runtime unavailable")
	}
	keys := slices.Sorted(maps.Keys(files))
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(files[k]))
		h.Write([]byte{0})
	}
	key := hex.EncodeToString(h.Sum(nil)[:16])

	if root, err := sharedTestCacheRoot(); err == nil {
		javaFixtureCacheMu.Lock()
		entry, ok := javaFixtureCache[key]
		if !ok {
			entry = &javaFixtureCacheEntry{}
			javaFixtureCache[key] = entry
		}
		javaFixtureCacheMu.Unlock()
		entry.once.Do(func() {
			dir, err := os.MkdirTemp(root, "android-javac-*")
			if err != nil {
				entry.err = err
				return
			}
			entry.dir, entry.out, entry.err = compileJavaTree(javac, dir, keys, files)
		})
		if entry.err != nil {
			t.Fatalf("compile Android Java fixture: %v\n%s", entry.err, entry.out)
		}
		return entry.dir
	}
	dir, out, err := compileJavaTree(javac, t.TempDir(), keys, files)
	if err != nil {
		t.Fatalf("compile Android Java fixture: %v\n%s", err, out)
	}
	return dir
}

func compileJavaTree(javac, dir string, keys []string, files map[string]string) (string, []byte, error) {
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		return "", nil, err
	}
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes}
	for _, name := range keys {
		p := filepath.Join(dir, "src", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", nil, err
		}
		if err := os.WriteFile(p, []byte(files[name]), 0o600); err != nil {
			return "", nil, err
		}
		args = append(args, p)
	}
	out, err := exec.Command(javac, args...).CombinedOutput()
	return classes, out, err
}

func runAndroidJavaClass(t *testing.T, classesDir, mainClass string, args ...string) []byte {
	t.Helper()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	runArgs := javacheck.JavaArgs(append([]string{"-cp", classesDir, mainClass}, args...)...)
	out, err := exec.Command(java, runArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("Java fixture %s failed: %v\n%s", mainClass, err, out)
	}
	return out
}

func runAndroidJavac(t *testing.T, files map[string]string, mainClass string, args ...string) []byte {
	t.Helper()
	return runAndroidJavaClass(t, compileAndroidJavac(t, files), mainClass, args...)
}

func runAndroidJavaFixture(t *testing.T, class, source string, args ...string) {
	t.Helper()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	if len(args) > 0 && !strings.HasPrefix(strings.TrimSpace(source), "package ") && !strings.Contains(source, "\npackage ") {
		runAndroidJavaClass(t, compileAndroidJavac(t, map[string]string{class + ".java": source}), class, args...)
		return
	}
	path := filepath.Join(t.TempDir(), class+".java")
	mustWrite(t, path, source)
	if output, err := exec.Command(java, javacheck.JavaArgs(append([]string{path}, args...)...)...).CombinedOutput(); err != nil {
		t.Fatalf("Java fixture %s: %v\n%s", class, err, output)
	}
}

// runAndroidHelloFixture compiles and runs a single-class fixture containing
// GofastrActivity.connect(...) plus shared JSON/capability boilerplate.
func runAndroidHelloFixture(t *testing.T, className, extraImports, body string, args ...string) {
	t.Helper()
	connect := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "private JSONObject connect(", "    private JSONObject request(")
	mock := ""
	if !strings.Contains(body, "command(JSONObject") {
		mock = strings.ReplaceAll(androidDefaultHelloMock, "HELLO_CLASS", className)
	}
	runAndroidJavaFixture(t, className, "import java.util.*;\n"+extraImports+"\nclass "+className+" {\n"+
		androidHelloCapabilities+"\n"+androidInlineHelloJSON+"\n"+mock+body+"\n"+connect+"\n}", args...)
}

const androidDefaultHelloMock = `    int calls; boolean rejectOps; JSONObject lastHello, okReply;
    final Set<String> rejectCaps = new LinkedHashSet<>(), alwaysCaps = new LinkedHashSet<>();
    final Map<String, String> alwaysOp = new LinkedHashMap<>();
    final List<String[]> opRules = new ArrayList<>();
    HELLO_CLASS ro() { rejectOps = true; return this; }
    HELLO_CLASS ok(JSONObject r) { okReply = r; return this; }
    HELLO_CLASS rc(String... cs) { rejectCaps.addAll(List.of(cs)); return this; }
    HELLO_CLASS ac(String... cs) { alwaysCaps.addAll(List.of(cs)); return this; }
    HELLO_CLASS aop(String c, String op) { alwaysOp.put(c, op == null ? "" : op); return this; }
    HELLO_CLASS rop(String c, String... ops) { return errOp(c, "", ops); }
    HELLO_CLASS rgop(String c, String... ops) { return errOp(c, "nativeui: invalid operation for capability \"" + c + "\"", ops); }
    HELLO_CLASS errOp(String c, String msg, String... ops) { String[] r = new String[ops.length + 2]; r[0] = c; r[1] = msg; System.arraycopy(ops, 0, r, 2, ops.length); opRules.add(r); return this; }
    JSONObject command(JSONObject req) throws Exception {
        calls++; JSONObject hello = lastHello = req.getJSONObject("hello"), caps = hello.getJSONObject("capabilities"), ops = hello.optJSONObject("operations");
        if (rejectOps && hello.has("operations")) throw new Exception("nativeui: invalid command");
        for (String c : alwaysCaps) return badCap(c);
        for (var e : alwaysOp.entrySet()) return badOp(e.getKey(), e.getValue().isEmpty() ? null : e.getValue());
        for (String[] r : opRules) {
            if (ops != null && ops.get(r[0]) instanceof Collection<?> got) {
                if (r.length == 2) return err(r[1]);
                for (int i = 2; i < r.length; i++) if (got.contains(r[i])) return r[1].isEmpty() ? badOp(r[0], r[i]) : err(r[1]);
            }
        }
        for (String c : rejectCaps) if (caps.has(c)) return badCap(c);
        return okReply != null ? okReply : hello;
    }
`

const androidConnectPeers = `
    static class MotionSensors { static final String CAPABILITY = "motion/v1", STEPS = "steps"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class VideoPlayer { static final String CAPABILITY = "video/v1", PICTURE_IN_PICTURE = "picture-in-picture"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class PhotoLibrary { static final String CAPABILITY = "photos/v1", LIBRARY = "library", PICK_MEDIA = "pick-media"; }
    static class NfcReader { static final String CAPABILITY = "nfc/v1", WRITE_NDEF = "write-ndef"; }
    static class AudioObserver { static final String CAPABILITY = "audio/v1", SELECT_ROUTE = "select-route"; }
    static class BackgroundLocation { static final String AUTHORIZE = "authorize-background", START = "start-background", STOP = "stop-background", OBSERVE = "observe-background"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class BluetoothLE { static final String CAPABILITY = "bluetooth-le/v1", GATT_CAPABILITY = "bluetooth-le-gatt/v1", SCAN = "scan", CONNECT = "connect"; }
`

const androidConnectCapabilities = androidConnectPeers + `    static class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
`
const androidHelloCapabilities = androidConnectCapabilities

func compileAndroidSDKJava(t *testing.T, sdk androidSDK, classes string, classpath, sources []string, label string) {
	t.Helper()
	cp := sdk.androidJar
	if len(classpath) > 0 {
		cp = strings.Join(append([]string{sdk.androidJar}, classpath...), string(os.PathListSeparator))
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", cp, "-d", classes}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", label, err, output)
	}
}

func runAndroidAppEventChecks(t *testing.T, class string, rendererSources []string, sources map[string]string) {
	t.Helper()
	all := androidFiles(
		androidStubs("json"),
		androidRenderSources(t, append(append([]string{}, rendererSources...), "AppEventRelay.java", "MotionEventRelay.java", "JSON.java")...),
	)
	skip := map[string]bool{"Handler.java": true, "Log.java": true, "JSONObject.java": true, "JSONArray.java": true, "JSONException.java": true, "JSON.java": true}
	for k, v := range sources {
		if !skip[filepath.Base(k)] {
			all[k] = v
		}
	}
	all["android/os/Handler.java"] = `package android.os; import java.util.ArrayDeque;
public class Handler {
    public final ArrayDeque<Runnable> tasks = new ArrayDeque<>(), delayed = new ArrayDeque<>();
    public boolean post(Runnable task) { return tasks.add(task); }
    public boolean postDelayed(Runnable task, long ms) { if (ms <= 0) throw new AssertionError("expected positive delay"); return delayed.add(task); }
    public void removeCallbacks(Runnable task) { tasks.remove(task); delayed.remove(task); }
    public void drain() { while (!tasks.isEmpty()) tasks.remove().run(); }
}`
	all["android/util/Log.java"] = `package android.util; public class Log { public static void w(String t, String m, Throwable e) { throw new AssertionError(m, e); } }`
	runAndroidJavac(t, all, "dev.gofastr.nativeui."+class)
}

const androidInlineHelloJSON = `    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {} JSONObject(String ignored) {} JSONObject(Map<String,?> values) { super(values); }
        boolean has(String k) { return containsKey(k); }
        JSONObject getJSONObject(String k) { return (JSONObject) get(k); }
        JSONObject optJSONObject(String k) { Object v = get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
        JSONArray optJSONArray(String k) { Object v = get(k); return v instanceof JSONArray ? (JSONArray) v : null; }
        String optString(String k) { return optString(k, ""); }
        String optString(String k, String fb) { Object v = get(k); return v == null ? fb : String.valueOf(v); }
        boolean optBoolean(String k) { return Boolean.TRUE.equals(get(k)); }
        int optInt(String k) { return optInt(k, 0); }
        int optInt(String k, int fb) { Object v = get(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
        long optLong(String k, long fb) { Object v = get(k); return v instanceof Number ? ((Number) v).longValue() : fb; }
    }
    static class JSONArray extends ArrayList<Object> {
        JSONArray() {} JSONArray(Collection<?> values) { super(values); }
        int length() { return size(); } JSONArray put(Object v) { add(v); return this; }
        String optString(int i) { return i >= 0 && i < size() && get(i) != null ? String.valueOf(get(i)) : ""; }
        JSONObject optJSONObject(int i) { Object v = i >= 0 && i < size() ? get(i) : null; return v instanceof JSONObject ? (JSONObject) v : null; }
    }
    static class JSON {
        static JSONObject object(Object... f) { JSONObject r = new JSONObject(); for (int i = 0; i < f.length; i += 2) r.put((String) f[i], f[i+1]); return r; }
        static JSONArray array(JSONObject o, String k) { JSONArray a = o == null ? null : o.optJSONArray(k); return a == null ? new JSONArray() : a; }
    }
    static Map<String, String> avail(String... ks) { Map<String, String> m = new LinkedHashMap<>(); for (String k : ks) m.put(k, "available"); return m; }
    static JSONObject err(String m) { return JSON.object("error", JSON.object("message", m)); }
    static JSONObject badCap(String c) { return err("nativeui: invalid capability \"" + c + "\""); }
    static JSONObject badOp(String c, String op) { return err("nativeui: invalid operation " + (op == null ? "" : "\"" + op + "\" ") + "for capability \"" + c + "\""); }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
`

// androidJSONFixtureStubs is a compact inline org.json stand-in for single-class
// JVM fixtures that run extracted ViewTree.java sections on Go-generated JSON.
const androidJSONFixtureStubs = `    static class JSONException extends RuntimeException { JSONException(String msg) { super(msg); } }
    static class JSONObject {
        final LinkedHashMap<String, Object> map = new LinkedHashMap<>();
        JSONObject() {}
        JSONObject(String raw) { Object p = parseValue(raw, new int[]{0}); if (!(p instanceof JSONObject)) throw new JSONException("expected object"); map.putAll(((JSONObject) p).map); }
        boolean has(String k) { return map.containsKey(k); } boolean isNull(String k) { return !map.containsKey(k) || map.get(k) == null; }
        Object opt(String k) { return map.get(k); } Iterator<String> keys() { return map.keySet().iterator(); }
        JSONObject put(String k, Object v) { map.put(k, v); return this; } void remove(String k) { map.remove(k); }
        String optString(String k, String fb) { Object v = map.get(k); return v instanceof String ? (String) v : fb; }
        boolean optBoolean(String k, boolean fb) { Object v = map.get(k); return v instanceof Boolean ? (Boolean) v : fb; }
        int optInt(String k, int fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
        long optLong(String k, long fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).longValue() : fb; }
        double optDouble(String k, double fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).doubleValue() : fb; }
        JSONObject optJSONObject(String k) { Object v = map.get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
        JSONArray optJSONArray(String k) { Object v = map.get(k); return v instanceof JSONArray ? (JSONArray) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("{"); boolean first = true;
            for (Map.Entry<String, Object> e : map.entrySet()) { if (!first) sb.append(','); first = false; sb.append('"').append(e.getKey()).append("\":"); appendVal(sb, e.getValue()); }
            return sb.append('}').toString();
        }
    }
    static class JSONArray {
        final List<Object> items = new ArrayList<>();
        int length() { return items.size(); } Object get(int i) { return items.get(i); }
        JSONArray put(Object v) { items.add(v); return this; } JSONArray put(int i, Object v) { items.set(i, v); return this; }
        int optInt(int i, int fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof Number ? ((Number) v).intValue() : fb; }
        String optString(int i, String fb) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof String ? (String) v : fb; }
        JSONObject optJSONObject(int i) { Object v = i >= 0 && i < items.size() ? items.get(i) : null; return v instanceof JSONObject ? (JSONObject) v : null; }
        @Override public String toString() { StringBuilder sb = new StringBuilder("["); for (int i = 0; i < items.size(); i++) { if (i > 0) sb.append(','); appendVal(sb, items.get(i)); } return sb.append(']').toString(); }
    }
    static void appendVal(StringBuilder sb, Object v) { if (v == null) sb.append("null"); else if (v instanceof String) sb.append('"').append(v).append('"'); else sb.append(v); }
    static Object parseValue(String s, int[] p) {
        while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
        char c = s.charAt(p[0]);
        if (c == '{') {
            p[0]++; JSONObject obj = new JSONObject();
            for (;;) {
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == '}') { p[0]++; return obj; }
                String key = (String) parseValue(s, p); while (s.charAt(p[0]) != ':') p[0]++; p[0]++;
                obj.put(key, parseValue(s, p)); while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ',') p[0]++;
            }
        }
        if (c == '[') {
            p[0]++; JSONArray arr = new JSONArray();
            for (;;) {
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ']') { p[0]++; return arr; }
                arr.put(parseValue(s, p)); while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ',') p[0]++;
            }
        }
        if (c == '"') { p[0]++; int st = p[0]; while (s.charAt(p[0]) != '"') p[0]++; String out = s.substring(st, p[0]); p[0]++; return out; }
        if (s.startsWith("true", p[0])) { p[0] += 4; return Boolean.TRUE; }
        if (s.startsWith("false", p[0])) { p[0] += 5; return Boolean.FALSE; }
        if (s.startsWith("null", p[0])) { p[0] += 4; return null; }
        int st = p[0]; while (p[0] < s.length() && "0123456789.-".indexOf(s.charAt(p[0])) >= 0) p[0]++;
        String num = s.substring(st, p[0]); return num.contains(".") ? Double.parseDouble(num) : Integer.parseInt(num);
    }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
`

// androidStubs returns a merged copy of named Android SDK stub groups.
func androidStubs(groups ...string) map[string]string {
	out := map[string]string{}
	for _, g := range groups {
		m, ok := androidSDKStubGroups[g]
		if !ok {
			panic("unknown android stub group: " + g)
		}
		maps.Copy(out, m)
	}
	return out
}

var androidSDKStubGroups = map[string]map[string]string{
	"json": {
		"org/json/JSONException.java": `package org.json; public class JSONException extends RuntimeException { public JSONException(String m) { super(m); } }`,
		"org/json/JSONParser.java": `package org.json; import java.util.*;
final class JSONParser {
    private final String s; private int i;
    JSONParser(String s) { this.s = s == null ? "" : s; }
    Object parseAll() { ws(); Object v = val(); ws(); if (i != s.length()) throw new JSONException("trailing JSON at " + i); return v; }
    Object val() {
        ws(); if (i >= s.length()) throw new JSONException("unexpected end of JSON"); char c = s.charAt(i);
        if (c == '{') return obj(); if (c == '[') return arr(); if (c == '"') return str();
        if (s.startsWith("true", i)) { i += 4; return Boolean.TRUE; }
        if (s.startsWith("false", i)) { i += 5; return Boolean.FALSE; }
        if (s.startsWith("null", i)) { i += 4; return JSONObject.NULL; }
        return num();
    }
    JSONObject obj() {
        i++; JSONObject o = new JSONObject(); ws(); if (i < s.length() && s.charAt(i) == '}') { i++; return o; }
        for (;;) {
            ws(); String k = str(); ws(); if (i >= s.length() || s.charAt(i++) != ':') throw new JSONException("expected ':' at " + i);
            o.fields.put(k, val()); ws(); if (i >= s.length()) throw new JSONException("unclosed object");
            char next = s.charAt(i++); if (next == '}') return o; if (next != ',') throw new JSONException("expected ',' or '}'");
        }
    }
    JSONArray arr() {
        i++; JSONArray a = new JSONArray(); ws(); if (i < s.length() && s.charAt(i) == ']') { i++; return a; }
        for (;;) {
            a.items.add(val()); ws(); if (i >= s.length()) throw new JSONException("unclosed array");
            char next = s.charAt(i++); if (next == ']') return a; if (next != ',') throw new JSONException("expected ',' or ']'");
        }
    }
    private String str() {
        if (i >= s.length() || s.charAt(i++) != '"') throw new JSONException("expected '\"'");
        StringBuilder out = new StringBuilder();
        while (i < s.length()) {
            char c = s.charAt(i++); if (c == '"') return out.toString();
            if (c == '\\') {
                char e = s.charAt(i++);
                switch (e) {
                    case '"': case '\\': case '/': out.append(e); break;
                    case 'b': out.append('\b'); break; case 'f': out.append('\f'); break; case 'n': out.append('\n'); break; case 'r': out.append('\r'); break; case 't': out.append('\t'); break;
                    case 'u': out.append((char) Integer.parseInt(s.substring(i, i + 4), 16)); i += 4; break;
                    default: throw new JSONException("bad escape \\" + e);
                }
            } else out.append(c);
        }
        throw new JSONException("unterminated string");
    }
    private Number num() {
        int st = i; if (i < s.length() && s.charAt(i) == '-') i++;
        while (i < s.length() && Character.isDigit(s.charAt(i))) i++;
        boolean frac = false;
        if (i < s.length() && s.charAt(i) == '.') { frac = true; i++; while (i < s.length() && Character.isDigit(s.charAt(i))) i++; }
        if (i < s.length() && (s.charAt(i) == 'e' || s.charAt(i) == 'E')) { frac = true; i++; if (i < s.length() && (s.charAt(i) == '+' || s.charAt(i) == '-')) i++; while (i < s.length() && Character.isDigit(s.charAt(i))) i++; }
        if (i == st) throw new JSONException("unexpected char at " + st);
        String raw = s.substring(st, i); if (!frac) { try { return Long.parseLong(raw); } catch (NumberFormatException ignored) {} }
        return Double.parseDouble(raw);
    }
    private void ws() { while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++; }
    static String quote(String s) {
        StringBuilder out = new StringBuilder("\"");
        for (int k = 0; k < s.length(); k++) {
            char c = s.charAt(k);
            switch (c) {
                case '"': out.append("\\\""); break; case '\\': out.append("\\\\"); break; case '\n': out.append("\\n"); break; case '\r': out.append("\\r"); break; case '\t': out.append("\\t"); break;
                default: if (c < 0x20) out.append(String.format("\\u%04x", (int) c)); else out.append(c);
            }
        }
        return out.append('"').toString();
    }
    static String encode(Object v) {
        if (v == null || v == JSONObject.NULL) return "null";
        if (v instanceof String) return quote((String) v);
        if (v instanceof JSONObject || v instanceof JSONArray || v instanceof Boolean || v instanceof Number) return v.toString();
        return quote(String.valueOf(v));
    }
}`,
		"org/json/JSONObject.java": `package org.json; import java.util.*;
public class JSONObject {
    public static final Object NULL = new Object();
    public final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> values) { if (values != null) for (Map.Entry<?, ?> e : values.entrySet()) fields.put(String.valueOf(e.getKey()), wrap(e.getValue())); }
    public JSONObject(String json) { Object p = new JSONParser(json).parseAll(); if (!(p instanceof JSONObject)) throw new JSONException("expected JSON object"); fields.putAll(((JSONObject) p).fields); }
    public static JSONObject parse(String raw) { return new JSONObject(raw); }
    public static String quote(String s) { return JSONParser.quote(s); }
    static Object wrap(Object v) {
        if (v == null) return NULL;
        if (v instanceof JSONObject || v instanceof JSONArray || v instanceof String || v instanceof Boolean || v instanceof Number || v == NULL) return v;
        if (v instanceof Collection) return new JSONArray((Collection<?>) v);
        if (v instanceof Map) return new JSONObject((Map<?, ?>) v);
        return v;
    }
    public JSONObject put(String k, Object v) { fields.put(k, v == null ? NULL : wrap(v)); return this; }
    public Object remove(String k) { return fields.remove(k); }
    public boolean has(String k) { return fields.containsKey(k); }
    public boolean isNull(String k) { Object v = fields.get(k); return v == null || v == NULL; }
    public int length() { return fields.size(); } public Iterator<String> keys() { return fields.keySet().iterator(); }
    public Object opt(String k) { Object v = fields.get(k); return v == NULL ? null : v; }
    public Object get(String k) { Object v = opt(k); if (v == null) throw new JSONException("missing " + k); return v; }
    public String getString(String k) { return String.valueOf(get(k)); }
    public String optString(String k) { return optString(k, ""); }
    public String optString(String k, String fb) { Object v = opt(k); return v == null ? fb : String.valueOf(v); }
    public boolean getBoolean(String k) { Object v = get(k); if (v instanceof Boolean) return (Boolean) v; throw new JSONException("not boolean: " + k); }
    public boolean optBoolean(String k) { return optBoolean(k, false); }
    public boolean optBoolean(String k, boolean fb) { Object v = opt(k); return v instanceof Boolean ? (Boolean) v : fb; }
    public int getInt(String k) { Object v = get(k); if (v instanceof Number) return ((Number) v).intValue(); throw new JSONException("not int: " + k); }
    public int optInt(String k) { return optInt(k, 0); }
    public int optInt(String k, int fb) { Object v = opt(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
    public long getLong(String k) { Object v = get(k); if (v instanceof Number) return ((Number) v).longValue(); throw new JSONException("not long: " + k); }
    public long optLong(String k) { return optLong(k, 0L); }
    public long optLong(String k, long fb) { Object v = opt(k); return v instanceof Number ? ((Number) v).longValue() : fb; }
    public double getDouble(String k) { Object v = get(k); if (v instanceof Number) return ((Number) v).doubleValue(); throw new JSONException("not double: " + k); }
    public double optDouble(String k) { return optDouble(k, Double.NaN); }
    public double optDouble(String k, double fb) { Object v = opt(k); return v instanceof Number ? ((Number) v).doubleValue() : fb; }
    public JSONObject optJSONObject(String k) { Object v = opt(k); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONObject getJSONObject(String k) { JSONObject v = optJSONObject(k); if (v == null) throw new JSONException("missing object " + k); return v; }
    public JSONArray optJSONArray(String k) { Object v = opt(k); return v instanceof JSONArray ? (JSONArray) v : null; }
    public JSONArray getJSONArray(String k) { JSONArray v = optJSONArray(k); if (v == null) throw new JSONException("missing array " + k); return v; }
    public String toJson() { return toString(); }
    @Override public boolean equals(Object o) { return o instanceof JSONObject && fields.equals(((JSONObject) o).fields); }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("{"); boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) { if (!first) out.append(','); first = false; out.append(JSONParser.quote(e.getKey())).append(':').append(JSONParser.encode(e.getValue())); }
        return out.append('}').toString();
    }
}`,
		"org/json/JSONArray.java": `package org.json; import java.util.*;
public class JSONArray {
    public final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Object... vals) { for (Object v : vals) items.add(JSONObject.wrap(v)); }
    public JSONArray(Collection<?> c) { if (c != null) for (Object v : c) items.add(JSONObject.wrap(v)); }
    public JSONArray(String json) {
        Object parsed = new JSONParser(json).parseAll();
        if (!(parsed instanceof JSONArray)) throw new JSONException("expected JSON array");
        items.addAll(((JSONArray) parsed).items);
    }
    public static JSONArray parse(String raw) { return new JSONArray(raw); }
    public int length() { return items.size(); } public JSONArray put(Object v) { items.add(JSONObject.wrap(v)); return this; }
    public Object opt(int i) { if (i < 0 || i >= items.size()) return null; Object v = items.get(i); return v == JSONObject.NULL ? null : v; }
    public Object get(int i) { Object v = opt(i); if (v == null) throw new JSONException("missing index " + i); return v; }
    public String getString(int i) { return String.valueOf(get(i)); }
    public String optString(int i) { return optString(i, ""); }
    public String optString(int i, String fb) { Object v = opt(i); return v == null ? fb : String.valueOf(v); }
    public int optInt(int i, int fb) { Object v = opt(i); return v instanceof Number ? ((Number) v).intValue() : fb; }
    public JSONObject optJSONObject(int i) { Object v = opt(i); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONObject getJSONObject(int i) { JSONObject v = optJSONObject(i); if (v == null) throw new JSONException("missing object " + i); return v; }
    public String toJson() { return toString(); }
    @Override public boolean equals(Object o) { return o instanceof JSONArray && items.equals(((JSONArray) o).items); }
    @Override public String toString() { StringBuilder out = new StringBuilder("["); for (int i = 0; i < items.size(); i++) { if (i > 0) out.append(','); out.append(JSONParser.encode(items.get(i))); } return out.append(']').toString(); }
}`,
	},
	"services": {
		"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui; import org.json.JSONObject;
public final class Services { public static JSONObject outcome(String s, String m) { return JSON.object("status", s, "message", m); } }`,
	},
	"os": {
		"android/os/Build.java":  `package android.os; public class Build { public static final String MANUFACTURER = "test", MODEL = "test"; public static class VERSION { public static int SDK_INT = 34; } }`,
		"android/os/Looper.java": `package android.os; public class Looper { public static final Looper MAIN = new Looper(), WORKER = new Looper(); public static Looper current = MAIN; public static Looper getMainLooper() { return MAIN; } public static Looper myLooper() { return current; } }`,
		"android/os/Handler.java": `package android.os; import java.util.*;
public class Handler {
    private final Looper looper; public final ArrayDeque<Runnable> queue = new ArrayDeque<>(), tasks = queue, delayed = new ArrayDeque<>(); public boolean immediate = true;
    public Handler() { this(Looper.getMainLooper()); } public Handler(Looper l) { looper = l; } public Looper getLooper() { return looper; }
    public synchronized boolean post(Runnable r) { if (immediate) r.run(); else queue.add(r); return true; }
    public synchronized boolean postDelayed(Runnable r, long d) { delayed.add(r); return true; }
    public synchronized void removeCallbacks(Runnable r) { queue.remove(r); delayed.remove(r); }
    public void drain() { while (!queue.isEmpty()) queue.removeFirst().run(); } public void runPending() { drain(); }
    public void runDelayedNow() { while (!delayed.isEmpty()) delayed.removeFirst().run(); }
}`,
		"android/os/Bundle.java": `package android.os; import java.util.*;
public class Bundle {
    public final Map<String, Object> values = new LinkedHashMap<>(); public final Map<String, String> strings = new LinkedHashMap<>();
    public boolean containsKey(String k) { return values.containsKey(k) || strings.containsKey(k); }
    public void putString(String k, String v) { values.put(k, v); strings.put(k, v); }
    public String getString(String k) { return getString(k, null); }
    public String getString(String k, String fb) { if (strings.containsKey(k)) return strings.get(k); Object v = values.get(k); return v instanceof String ? (String) v : fb; }
    public void putInt(String k, int v) { values.put(k, v); } public int getInt(String k, int fb) { Object v = values.get(k); return v instanceof Integer ? (Integer) v : fb; }
    public void putBoolean(String k, boolean v) { values.put(k, v); } public boolean getBoolean(String k) { return Boolean.TRUE.equals(values.get(k)); }
}`,
		"android/os/CancellationSignal.java": `package android.os;
public class CancellationSignal {
    public interface OnCancelListener { void onCancel(); }
    public volatile boolean canceled; public int cancelCount; private OnCancelListener listener;
    public boolean isCanceled() { return canceled; }
    public void cancel() { canceled = true; cancelCount++; OnCancelListener l = listener; if (l != null) l.onCancel(); }
    public void setOnCancelListener(OnCancelListener l) { listener = l; if (canceled && l != null) l.onCancel(); }
    public void throwIfCanceled() { if (canceled) throw new OperationCanceledException(); }
}`,
		"android/os/OperationCanceledException.java": `package android.os; public class OperationCanceledException extends RuntimeException { public OperationCanceledException() {} public OperationCanceledException(String m) { super(m); } }`,
		"android/os/Environment.java":                `package android.os; public class Environment { public static final String DIRECTORY_PICTURES = "Pictures"; }`,
		"android/os/IBinder.java":                    `package android.os; public interface IBinder {}`,
		"android/os/SystemClock.java":                `package android.os; public final class SystemClock { public static long elapsedRealtime = 1000L, nowNanos = 1000L; public static long elapsedRealtime() { return elapsedRealtime; } public static long uptimeMillis() { return elapsedRealtime; } public static long elapsedRealtimeNanos() { return nowNanos; } }`,
		"android/os/Process.java":                    `package android.os; public class Process { public static int myPid() { return 101; } public static int myUid() { return 202; } }`,
	},
	"util": {
		"android/util/Log.java": `package android.util; import java.util.*;
public class Log {
    public static final List<String> errors = new ArrayList<>();
    public static int d(String t, String m) { return 0; } public static int w(String t, String m) { return 0; } public static int w(String t, String m, Throwable e) { return 0; }
    public static int e(String t, String m) { errors.add(t + ": " + m); return 0; } public static int e(String t, String m, Throwable e) { errors.add(t + ": " + m); return 0; }
}`,
		"android/util/Base64.java": `package android.util;
public class Base64 {
    public static final int DEFAULT = 0, NO_WRAP = 2, URL_SAFE = 8, NO_PADDING = 1;
    public static byte[] decode(String s, int f) { return (f & URL_SAFE) != 0 ? java.util.Base64.getUrlDecoder().decode(s) : java.util.Base64.getMimeDecoder().decode(s); }
    public static String encodeToString(byte[] d, int f) { java.util.Base64.Encoder e = (f & URL_SAFE) != 0 ? java.util.Base64.getUrlEncoder() : java.util.Base64.getEncoder(); if ((f & NO_PADDING) != 0) e = e.withoutPadding(); return e.encodeToString(d); }
}`,
		"android/util/DisplayMetrics.java": `package android.util; public class DisplayMetrics { public float density = 2.0f; }`,
	},
	"bitmap": {
		"android/graphics/Matrix.java": `package android.graphics; public class Matrix {}`,
		"android/graphics/Rect.java":   `package android.graphics; public class Rect {}`,
		"android/graphics/Bitmap.java": `package android.graphics;
public class Bitmap {
    public enum Config { ARGB_8888, RGB_565 }
    private final int width, height; public final Config config; public int erasedColor; public boolean recycled;
    public Bitmap() { this(1, 1, Config.ARGB_8888); } public Bitmap(int w, int h) { this(w, h, Config.ARGB_8888); }
    private Bitmap(int w, int h, Config c) { width = w; height = h; config = c; }
    public static Bitmap createBitmap(int w, int h, Config c) { return new Bitmap(w, h, c); }
    public int getWidth() { return width; } public int getHeight() { return height; }
    public void eraseColor(int c) { erasedColor = c; } public void recycle() { recycled = true; } public boolean isRecycled() { return recycled; }
}`,
	},
	"r": {
		"android/R.java": `package android;
public final class R {
    public static final class attr { public static final int borderlessButtonStyle = 1, progressBarStyleHorizontal = 2, state_checked = 16842912; }
    public static final class id { public static final int content = 1, text1 = 2, text2 = 3; }
    public static final class drawable { public static final int ic_media_play = 1, ic_media_pause = 2, ic_media_next = 3, ic_media_previous = 4, ic_menu_close_clear_cancel = 5, ic_menu_mylocation = 6; }
}`,
		"android/Manifest.java": `package android;
public final class Manifest {
    public static final class permission {
        public static final String ACCESS_FINE_LOCATION = "android.permission.ACCESS_FINE_LOCATION", ACCESS_COARSE_LOCATION = "android.permission.ACCESS_COARSE_LOCATION",
            ACCESS_BACKGROUND_LOCATION = "android.permission.ACCESS_BACKGROUND_LOCATION", ACTIVITY_RECOGNITION = "android.permission.ACTIVITY_RECOGNITION",
            POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS", READ_CONTACTS = "android.permission.READ_CONTACTS";
    }
}`,
	},
	"content-base": {
		"android/content/ActivityNotFoundException.java": `package android.content; public class ActivityNotFoundException extends RuntimeException { public ActivityNotFoundException() {} public ActivityNotFoundException(String m) { super(m); } }`,
		"android/content/ContentValues.java":             `package android.content; import java.util.*; public class ContentValues { public final Map<String, Object> map = new LinkedHashMap<>(); public void put(String k, String v) { map.put(k, v); } public void put(String k, Integer v) { map.put(k, v); } public void put(String k, Long v) { map.put(k, v); } public Object get(String k) { return map.get(k); } }`,
		"android/content/IntentFilter.java":              `package android.content; import java.util.*; public class IntentFilter { public final String action; public final HashSet<String> actions = new HashSet<>(); public IntentFilter() { action = null; } public IntentFilter(String a) { action = a; actions.add(a); } public void addAction(String a) { actions.add(a); } }`,
		"android/provider/OpenableColumns.java":          `package android.provider; public interface OpenableColumns { String DISPLAY_NAME = "_display_name", SIZE = "_size"; }`,
		"android/content/res/Configuration.java":         `package android.content.res; public class Configuration { public static final int UI_MODE_NIGHT_MASK = 0x30, UI_MODE_NIGHT_YES = 0x20; public int uiMode = 0; }`,
		"android/content/res/Resources.java":             `package android.content.res; import android.util.DisplayMetrics; import java.util.*; public class Resources { public final Configuration config = new Configuration(), configuration = config; public final DisplayMetrics metrics = new DisplayMetrics(); private final Map<String, Integer> ids = new HashMap<>(); public void putId(String t, String n, int id) { ids.put(t + ":" + n, id); } public int getIdentifier(String n, String t, String p) { return ids.getOrDefault(t + ":" + n, 0); } public Configuration getConfiguration() { return config; } public DisplayMetrics getDisplayMetrics() { return metrics; } }`,
		"android/content/ComponentName.java":             `package android.content; import java.util.Objects; public class ComponentName { public final String pkg, cls; public ComponentName() { this("", ""); } public ComponentName(Context c, Class<?> cls) { this(c.getPackageName(), cls.getName()); } public ComponentName(String p, String c) { pkg = p; cls = c; } public String getPackageName() { return pkg; } public String getClassName() { return cls; } @Override public boolean equals(Object o) { return o instanceof ComponentName && Objects.equals(pkg, ((ComponentName) o).pkg) && Objects.equals(cls, ((ComponentName) o).cls); } @Override public int hashCode() { return Objects.hash(pkg, cls); } @Override public String toString() { return pkg + "/" + cls; } }`,
		"android/content/pm/ApplicationInfo.java":        `package android.content.pm; import android.os.Bundle; public class ApplicationInfo { public Bundle metaData = new Bundle(); public String label = "Notes"; public boolean enabled = true; public CharSequence loadLabel(PackageManager pm) { return label; } }`,
		"android/content/pm/ResolveInfo.java":            `package android.content.pm; public class ResolveInfo { public ActivityInfo activityInfo = new ActivityInfo(); }`,
		"android/content/pm/ActivityInfo.java":           `package android.content.pm; public class ActivityInfo { public static final int SCREEN_ORIENTATION_UNSPECIFIED = -1, SCREEN_ORIENTATION_LANDSCAPE = 0, SCREEN_ORIENTATION_PORTRAIT = 1, SCREEN_ORIENTATION_USER = 2, SCREEN_ORIENTATION_FULL_SENSOR = 10, SCREEN_ORIENTATION_SENSOR_LANDSCAPE = 6, SCREEN_ORIENTATION_SENSOR_PORTRAIT = 7; public String packageName, name; public boolean exported = true, enabled = true; public ApplicationInfo applicationInfo = new ApplicationInfo(); }`,
		"android/content/pm/ServiceInfo.java":            `package android.content.pm; public final class ServiceInfo { public static final int FOREGROUND_SERVICE_TYPE_LOCATION = 8, FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK = 2; }`,
		"android/content/SharedPreferences.java": `package android.content; import java.util.*;
public class SharedPreferences {
    public interface Editor { Editor putString(String k, String v); Editor putBoolean(String k, boolean v); Editor remove(String k); boolean commit(); void apply(); }
    private final Map<String, Object> store = new LinkedHashMap<>();
    public synchronized Map<String, ?> getAll() { return new LinkedHashMap<>(store); }
    public synchronized String getString(String k, String d) { Object v = store.get(k); return v instanceof String ? (String) v : d; }
    public synchronized boolean getBoolean(String k, boolean d) { Object v = store.get(k); return v instanceof Boolean ? (Boolean) v : d; }
    public Editor edit() {
        return new Editor() {
            final Map<String, Object> up = new LinkedHashMap<>(); final Set<String> rm = new HashSet<>();
            public Editor putString(String k, String v) { rm.remove(k); up.put(k, v); return this; }
            public Editor putBoolean(String k, boolean v) { rm.remove(k); up.put(k, v); return this; }
            public Editor remove(String k) { up.remove(k); rm.add(k); return this; }
            public boolean commit() { synchronized (SharedPreferences.this) { rm.forEach(store::remove); store.putAll(up); return true; } }
            public void apply() { commit(); }
        };
    }
}`,
	},
	"broadcast": {
		"android/content/BroadcastReceiver.java": `package android.content; public abstract class BroadcastReceiver { public boolean initial; public boolean isInitialStickyBroadcast() { return initial; } public abstract void onReceive(Context c, Intent i); }`,
	},
	"views": {
		"android/content/Context.java":                    `package android.content; public class Context {}`,
		"android/graphics/Typeface.java":                  `package android.graphics; public class Typeface { public static final int NORMAL = 0, BOLD = 1; public static Typeface create(String f, int s) { return new Typeface(); } }`,
		"android/graphics/Color.java":                     `package android.graphics; public class Color { public static final int BLACK = 0xFF000000, WHITE = 0xFFFFFFFF; public static int rgb(int r, int g, int b) { return 0xFF000000 | (r << 16) | (g << 8) | b; } }`,
		"android/graphics/drawable/Drawable.java":         `package android.graphics.drawable; public class Drawable {}`,
		"android/graphics/drawable/GradientDrawable.java": `package android.graphics.drawable; public class GradientDrawable extends Drawable {}`,
		"android/content/res/ColorStateList.java":         `package android.content.res; public class ColorStateList { public ColorStateList(int[][] s, int[] c) {} }`,
		"android/text/TextUtils.java":                     `package android.text; public final class TextUtils { public enum TruncateAt { END } }`,
		"android/text/InputType.java":                     `package android.text; public final class InputType { public static final int TYPE_CLASS_TEXT = 0x1, TYPE_CLASS_NUMBER = 0x2, TYPE_NUMBER_FLAG_SIGNED = 0x1000, TYPE_NUMBER_FLAG_DECIMAL = 0x2000, TYPE_TEXT_VARIATION_PASSWORD = 0x80, TYPE_TEXT_VARIATION_VISIBLE_PASSWORD = 0x90, TYPE_TEXT_FLAG_NO_SUGGESTIONS = 0x80000; }`,
		"android/text/Editable.java":                      `package android.text; public interface Editable extends CharSequence {}`,
		"android/text/TextWatcher.java":                   `package android.text; public interface TextWatcher { void beforeTextChanged(CharSequence s, int start, int count, int after); void onTextChanged(CharSequence s, int start, int before, int count); void afterTextChanged(Editable s); }`,
		"android/text/Spanned.java":                       `package android.text; public interface Spanned extends CharSequence { int SPAN_EXCLUSIVE_EXCLUSIVE = 33; }`,
		"android/text/Spannable.java":                     `package android.text; public interface Spannable extends Spanned { void setSpan(Object what, int start, int end, int flags); }`,
		"android/text/style/StyleSpan.java":               `package android.text.style; public class StyleSpan { private final int style; public StyleSpan(int s) { style = s; } public int getStyle() { return style; } }`,
		"android/text/SpannableStringBuilder.java": `package android.text; import java.util.*;
public class SpannableStringBuilder implements Spannable {
    public static final class SpanEntry { public final Object what; public final int start, end, flags; SpanEntry(Object w, int s, int e, int f) { what=w; start=s; end=e; flags=f; } }
    private final StringBuilder text = new StringBuilder(); public final List<SpanEntry> spans = new ArrayList<>(); public int selStart = -1, selEnd = -1;
    public SpannableStringBuilder() {} public SpannableStringBuilder(CharSequence s) { if (s != null) text.append(s); }
    public SpannableStringBuilder append(CharSequence p) { text.append(p); return this; }
    @Override public void setSpan(Object w, int s, int e, int f) { if (s < 0 || e < s || e > text.length()) throw new IndexOutOfBoundsException("span [" + s + "," + e + ")"); spans.add(new SpanEntry(w, s, e, f)); }
    @Override public int length() { return text.length(); } @Override public char charAt(int i) { return text.charAt(i); }
    @Override public CharSequence subSequence(int s, int e) { return text.subSequence(s, e); } @Override public String toString() { return text.toString(); }
}`,
		"android/text/Selection.java":                              `package android.text; public final class Selection { public static void setSelection(Spannable t, int s, int e) { if (s < 0 || e < 0 || s > t.length() || e > t.length()) throw new IndexOutOfBoundsException("selection"); SpannableStringBuilder b = (SpannableStringBuilder) t; b.selStart = s; b.selEnd = e; } }`,
		"android/text/method/TransformationMethod.java":            `package android.text.method; public interface TransformationMethod {}`,
		"android/text/method/KeyListener.java":                     `package android.text.method; public interface KeyListener {}`,
		"android/text/method/PasswordTransformationMethod.java":    `package android.text.method; public final class PasswordTransformationMethod implements TransformationMethod { private static final PasswordTransformationMethod I = new PasswordTransformationMethod(); public static PasswordTransformationMethod getInstance() { return I; } }`,
		"android/text/method/HideReturnsTransformationMethod.java": `package android.text.method; public final class HideReturnsTransformationMethod implements TransformationMethod { private static final HideReturnsTransformationMethod I = new HideReturnsTransformationMethod(); public static HideReturnsTransformationMethod getInstance() { return I; } }`,
		"android/view/inputmethod/EditorInfo.java":                 `package android.view.inputmethod; public final class EditorInfo { public static final int IME_FLAG_NO_PERSONALIZED_LEARNING = 0x01000000; }`,
		"android/view/Gravity.java":                                `package android.view; public final class Gravity { public static final int NO_GRAVITY = 0, CENTER_HORIZONTAL = 1, CENTER_VERTICAL = 16, CENTER = 17, START = 8388611, END = 8388613; }`,
		"android/view/ViewParent.java":                             `package android.view; public interface ViewParent { ViewParent getParent(); }`,
		"android/view/accessibility/AccessibilityNodeInfo.java":    `package android.view.accessibility; public class AccessibilityNodeInfo { public static final int ACTION_CLICK = 16, ACTION_ACCESSIBILITY_FOCUS = 64; private CharSequence text; private boolean password; private int inputType; public CharSequence getText() { return text; } public void setText(CharSequence v) { text = v; } public boolean isPassword() { return password; } public void setPassword(boolean v) { password = v; } public int getInputType() { return inputType; } public void setInputType(int v) { inputType = v; } }`,
		"android/view/accessibility/AccessibilityEvent.java":       `package android.view.accessibility; import java.util.*; public class AccessibilityEvent { private final List<CharSequence> text = new ArrayList<>(); private CharSequence beforeText; private boolean password; public List<CharSequence> getText() { return text; } public CharSequence getBeforeText() { return beforeText; } public void setBeforeText(CharSequence v) { beforeText = v; } public boolean isPassword() { return password; } public void setPassword(boolean v) { password = v; } }`,
		"android/view/View.java": `package android.view;
import android.graphics.drawable.Drawable; import android.os.*; import android.view.accessibility.AccessibilityNodeInfo; import java.util.*;
public class View {
    public static final int VISIBLE = 0, INVISIBLE = 4, GONE = 8, IMPORTANT_FOR_ACCESSIBILITY_YES = 1, IMPORTANT_FOR_ACCESSIBILITY_NO = 2, IMPORTANT_FOR_AUTOFILL_NO = 2, ACCESSIBILITY_LIVE_REGION_POLITE = 1;
    public interface OnClickListener { void onClick(View v); }
    public interface OnFocusChangeListener { void onFocusChange(View v, boolean hasFocus); }
    public interface OnLayoutChangeListener { void onLayoutChange(View v, int l, int t, int r, int b, int ol, int ot, int or_, int ob); }
    public interface OnScrollChangeListener { void onScrollChange(View v, int x, int y, int ox, int oy); }
    public interface OnAttachStateChangeListener { void onViewAttachedToWindow(View v); void onViewDetachedFromWindow(View v); }
    protected ViewGroup parent; private ViewGroup.LayoutParams layoutParams; public Object tag; private String contentDescription;
    public int visibility = VISIBLE, importantForAutofill; private int width, scrollX, scrollY; private float alpha = 1f;
    public boolean enabled = true, clickable, focusable, focusableInTouchMode, selected, focused, saveEnabled = true;
    private boolean refuseInputFocus, accessibilityFocused, accessibilityHeading;
    private OnClickListener clickListener; private OnFocusChangeListener focusListener; private OnScrollChangeListener scrollListener;
    private final List<OnLayoutChangeListener> layoutListeners = new ArrayList<>(); private final List<OnAttachStateChangeListener> attachListeners = new ArrayList<>();
    public View() {} public View(Object ctx) {}
    public ViewGroup getParent() { return parent; } public ViewGroup.LayoutParams getLayoutParams() { return layoutParams; } public void setLayoutParams(ViewGroup.LayoutParams p) { layoutParams = p; }
    public Object getTag() { return tag; } public void setTag(Object v) { tag = v; }
    public String getContentDescription() { return contentDescription; } public void setContentDescription(CharSequence d) { contentDescription = d == null ? null : d.toString(); }
    public int getVisibility() { return visibility; } public void setVisibility(int v) { visibility = v; }
    public boolean isEnabled() { return enabled; } public void setEnabled(boolean v) { enabled = v; if (!v) focused = false; }
    public boolean isClickable() { return clickable; } public void setClickable(boolean v) { clickable = v; }
    public boolean isFocusable() { return focusable; } public void setFocusable(boolean v) { focusable = v; if (!v) focused = false; }
    public void setFocusableInTouchMode(boolean v) { focusableInTouchMode = v; }
    public boolean isSelected() { return selected; } public void setSelected(boolean v) { selected = v; }
    public void setSaveEnabled(boolean v) { saveEnabled = v; } public void setImportantForAutofill(int m) { importantForAutofill = m; }
    public int getWidth() { return width; } public void setMinimumHeight(int h) {} public void setPadding(int l, int t, int r, int b) {}
    public void setAlpha(float v) { alpha = v; } public void setBackground(Drawable d) {} public void setBackgroundColor(int c) {} public void setClipToOutline(boolean c) {}
    public void requestLayout() {} protected void onMeasure(int w, int h) {} public int getMeasuredWidth() { return 0; } public int getMeasuredHeight() { return 0; } protected void setMeasuredDimension(int w, int h) {}
    public void setImportantForAccessibility(int m) {} public void setAccessibilityLiveRegion(int m) {}
    public void setAccessibilityHeading(boolean h) { if (Build.VERSION.SDK_INT < 28) throw new NoSuchMethodError("setAccessibilityHeading requires API 28"); accessibilityHeading = h; }
    public boolean isAccessibilityHeading() { return accessibilityHeading; }
    public void setOnClickListener(OnClickListener l) { clickListener = l; clickable = l != null; }
    public void setOnFocusChangeListener(OnFocusChangeListener l) { focusListener = l; } public void setOnScrollChangeListener(OnScrollChangeListener l) { scrollListener = l; }
    public void addOnLayoutChangeListener(OnLayoutChangeListener l) { layoutListeners.add(l); } public void addOnAttachStateChangeListener(OnAttachStateChangeListener l) { attachListeners.add(l); }
    public void dispatchAttachedToWindow() { for (OnAttachStateChangeListener l : attachListeners) l.onViewAttachedToWindow(this); }
    public void dispatchDetachedFromWindow() { for (OnAttachStateChangeListener l : attachListeners) l.onViewDetachedFromWindow(this); }
    public void dispatchLayoutChange(int l, int t, int r, int b) { int oldW = width; width = r - l; for (OnLayoutChangeListener ls : new ArrayList<>(layoutListeners)) ls.onLayoutChange(this, l, t, r, b, 0, 0, oldW, 0); }
    public boolean performClick() { if (!enabled || clickListener == null) return false; clickListener.onClick(this); return true; }
    public void fireClickUnchecked() { if (clickListener != null) clickListener.onClick(this); }
    public int getScrollX() { return scrollX; }
    public void scrollTo(int x, int y) { int ox = scrollX, oy = scrollY; scrollX = x; scrollY = y; if (scrollListener != null) scrollListener.onScrollChange(this, x, y, ox, oy); }
    public boolean post(Runnable r) { r.run(); return true; }
    public View getRootView() { View c = this; while (c.parent != null) c = c.parent; return c; }
    public boolean hasWindowFocus() { return true; } public boolean hasFocus() { return focused; } public boolean isFocused() { return focused; }
    public void refuseInputFocus() { refuseInputFocus = true; }
    protected void clearFocusTree() { if (focused) { focused = false; if (focusListener != null) focusListener.onFocusChange(this, false); } }
    protected void clearAccessibilityFocusTree() { accessibilityFocused = false; }
    public boolean requestFocus() { if (!enabled || !focusable || refuseInputFocus) return false; getRootView().clearFocusTree(); focused = true; if (focusListener != null) focusListener.onFocusChange(this, true); return true; }
    public View findFocus() { return focused ? this : null; }
    public View findViewWithTag(Object t) { return t != null && t.equals(tag) ? this : null; }
    public boolean isAccessibilityFocused() { return accessibilityFocused; }
    public boolean performAccessibilityAction(int action, Bundle args) {
        if (action == AccessibilityNodeInfo.ACTION_CLICK) return performClick();
        if (action != AccessibilityNodeInfo.ACTION_ACCESSIBILITY_FOCUS || parent == null || accessibilityFocused) return false;
        getRootView().clearAccessibilityFocusTree(); accessibilityFocused = true; return true;
    }
}`,
		"android/view/ViewGroup.java": `package android.view; import java.util.*;
public class ViewGroup extends View implements ViewParent {
    public static class LayoutParams { public static final int MATCH_PARENT = -1, WRAP_CONTENT = -2; public int width, height; public LayoutParams(int w, int h) { width = w; height = h; } }
    public static class MarginLayoutParams extends LayoutParams { public int leftMargin, topMargin, rightMargin, bottomMargin; private int startMargin; public MarginLayoutParams(int w, int h) { super(w, h); } public void setMarginStart(int s) { startMargin = s; leftMargin = s; } public int getMarginStart() { return startMargin; } }
    public final List<View> children = new ArrayList<>();
    public ViewGroup() {} public ViewGroup(Object ctx) { super(ctx); }
    public int getChildCount() { return children.size(); } public View getChildAt(int i) { return children.get(i); }
    public void addView(View c) { addView(c, new LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT)); }
    public void addView(View c, int i) { c.parent = this; children.add(i, c); }
    public void addView(View c, LayoutParams p) { c.parent = this; c.setLayoutParams(p); children.add(c); }
    public void removeView(View c) { if (children.remove(c)) c.parent = null; }
    public void removeAllViews() { for (View c : children) { c.clearFocusTree(); c.clearAccessibilityFocusTree(); c.parent = null; } children.clear(); }
    @Override protected void clearFocusTree() { super.clearFocusTree(); for (View c : children) c.clearFocusTree(); }
    @Override protected void clearAccessibilityFocusTree() { super.clearAccessibilityFocusTree(); for (View c : children) c.clearAccessibilityFocusTree(); }
    @Override public View findFocus() { View s = super.findFocus(); if (s != null) return s; for (View c : children) { View f = c.findFocus(); if (f != null) return f; } return null; }
    @Override public View findViewWithTag(Object t) { if (t != null && t.equals(getTag())) return this; for (View c : children) { View f = c.findViewWithTag(t); if (f != null) return f; } return null; }
}`,
		"android/widget/LinearLayout.java":         `package android.widget; import android.view.ViewGroup; public class LinearLayout extends ViewGroup { public static final int HORIZONTAL = 0, VERTICAL = 1; public static class LayoutParams extends ViewGroup.MarginLayoutParams { public float weight; public int gravity; public LayoutParams(int w, int h) { super(w, h); } public LayoutParams(int w, int h, float wt) { super(w, h); weight = wt; } } public int orientation; public LinearLayout() {} public LinearLayout(Object ctx) { super(ctx); } public void setOrientation(int o) { orientation = o; } public int getOrientation() { return orientation; } public void setGravity(int g) {} public void setBaselineAligned(boolean a) {} }`,
		"android/widget/HorizontalScrollView.java": `package android.widget; import android.view.ViewGroup; public class HorizontalScrollView extends ViewGroup { public static class LayoutParams extends ViewGroup.LayoutParams { public LayoutParams(int w, int h) { super(w, h); } } private boolean fillViewport; public HorizontalScrollView(Object ctx) { super(ctx); } public void setFillViewport(boolean f) { fillViewport = f; } public boolean isFillViewport() { return fillViewport; } public void setHorizontalScrollBarEnabled(boolean e) {} }`,
		"android/widget/TableLayout.java":          `package android.widget; import java.util.*; public class TableLayout extends LinearLayout { public static class LayoutParams extends LinearLayout.LayoutParams { public LayoutParams(int w, int h) { super(w, h); } } private final Map<Integer, Boolean> stretch = new HashMap<>(), shrink = new HashMap<>(); public TableLayout(Object ctx) { super(ctx); } public void setColumnStretchable(int c, boolean v) { stretch.put(c, v); } public boolean isColumnStretchable(int c) { return Boolean.TRUE.equals(stretch.get(c)); } public void setColumnShrinkable(int c, boolean v) { shrink.put(c, v); } public boolean isColumnShrinkable(int c) { return Boolean.TRUE.equals(shrink.get(c)); } }`,
		"android/widget/TableRow.java":             `package android.widget; public class TableRow extends LinearLayout { public static class LayoutParams extends LinearLayout.LayoutParams { public LayoutParams(int w, int h) { super(w, h); } } public TableRow(Object ctx) { super(ctx); } }`,
		"android/widget/TextView.java": `package android.widget;
import android.graphics.Typeface; import android.graphics.drawable.Drawable; import android.text.*; import android.text.method.*; import android.view.View; import android.view.accessibility.*; import java.util.*;
public class TextView extends View {
    public enum BufferType { NORMAL, SPANNABLE, EDITABLE }
    public CharSequence text = ""; public BufferType lastBufferType; public int setTextCalls, inputType, imeOptions;
    public String hint = "", error; public boolean singleLine, cursorVisible = true;
    public TransformationMethod transformationMethod; public AccessibilityEvent lastTextChange; public KeyListener keyListener = new KeyListener() {};
    private final List<TextWatcher> watchers = new ArrayList<>();
    public TextView() {} public TextView(Object ctx) { super(ctx); } public TextView(Object ctx, Object attrs, int defStyle) { super(ctx); }
    public CharSequence getText() { return text; } public void setTextSize(float s) {} public void setText(CharSequence v) { setText(v, BufferType.NORMAL); }
    public void setText(CharSequence v, BufferType type) {
        CharSequence prev = text; setTextCalls++; lastBufferType = type;
        text = (v instanceof SpannableStringBuilder) ? v : (type == BufferType.SPANNABLE ? new SpannableStringBuilder(v == null ? "" : v) : (v == null ? "" : v.toString()));
        String next = text.toString(); for (TextWatcher w : watchers) w.onTextChanged(next, 0, 0, next.length());
        AccessibilityEvent ev = new AccessibilityEvent(); ev.setBeforeText(prev.toString()); onInitializeAccessibilityEvent(ev); onPopulateAccessibilityEvent(ev); lastTextChange = ev;
    }
    public AccessibilityNodeInfo createAccessibilityNodeInfo() { AccessibilityNodeInfo info = new AccessibilityNodeInfo(); onInitializeAccessibilityNodeInfo(info); return info; }
    public void onInitializeAccessibilityNodeInfo(AccessibilityNodeInfo info) { info.setPassword(isPassword()); info.setText(displayed()); info.setInputType(inputType); }
    public void onInitializeAccessibilityEvent(AccessibilityEvent ev) { ev.setPassword(isPassword()); }
    public void onPopulateAccessibilityEvent(AccessibilityEvent ev) { if (!displayed().isEmpty()) ev.getText().add(displayed()); }
    private boolean isPassword() { return transformationMethod instanceof PasswordTransformationMethod; }
    private String displayed() { String s = text.toString(); return s.isEmpty() ? hint : (isPassword() ? "\u2022".repeat(s.length()) : s); }
    public int length() { return text.length(); }
    public int getSelectionStart() { return text instanceof SpannableStringBuilder ? ((SpannableStringBuilder) text).selStart : -1; }
    public int getSelectionEnd() { return text instanceof SpannableStringBuilder ? ((SpannableStringBuilder) text).selEnd : -1; }
    public void setHint(CharSequence v) { hint = v == null ? "" : v.toString(); } public void setError(CharSequence v) { error = v == null ? null : v.toString(); }
    public void setInputType(int t) { inputType = t; } public int getImeOptions() { return imeOptions; } public void setImeOptions(int o) { imeOptions = o; }
    public void setSingleLine(boolean s) { singleLine = s; } public void setMaxLines(int m) {} public void setEllipsize(TextUtils.TruncateAt w) {}
    public void setGravity(int g) {} public void setAllCaps(boolean a) {} public void setCursorVisible(boolean v) { cursorVisible = v; }
    public void setKeyListener(KeyListener l) { keyListener = l; } public void setTransformationMethod(TransformationMethod m) { transformationMethod = m; }
    public void addTextChangedListener(TextWatcher w) { watchers.add(w); } public void setTextColor(int c) {} public void setTypeface(Typeface tf) {}
    public void setTypeface(Typeface tf, int s) {} public void setMinWidth(int w) {} public void setMinHeight(int h) {} public void setCompoundDrawables(Drawable l, Drawable t, Drawable r, Drawable b) {}
}`,
		"android/widget/EditText.java":       `package android.widget; public class EditText extends TextView { private int selStart, selEnd; public EditText(Object ctx) { super(ctx); focusable = true; focusableInTouchMode = true; } @Override public int getSelectionStart() { return selStart; } @Override public int getSelectionEnd() { return selEnd; } public void setSelection(int s, int e) { selStart = s; selEnd = e; } public void simulateUserText(String next) { setText(next); } }`,
		"android/widget/Button.java":         `package android.widget; public class Button extends TextView { public Button() { focusable = true; } public Button(Object ctx) { super(ctx); focusable = true; } public Button(Object ctx, Object attrs, int defStyle) { super(ctx, attrs, defStyle); focusable = true; } }`,
		"android/widget/CompoundButton.java": `package android.widget; public class CompoundButton extends Button { public interface OnCheckedChangeListener { void onCheckedChanged(CompoundButton b, boolean checked); } private boolean checked; private OnCheckedChangeListener listener; public CompoundButton() {} public CompoundButton(Object ctx) { super(ctx); } public boolean isChecked() { return checked; } public void setChecked(boolean c) { if (checked == c) return; checked = c; if (listener != null) listener.onCheckedChanged(this, c); } public void setOnCheckedChangeListener(OnCheckedChangeListener l) { listener = l; } }`,
		"android/widget/CheckBox.java":       `package android.widget; public class CheckBox extends CompoundButton { public CheckBox() {} public CheckBox(Object ctx) { super(ctx); } @Override public boolean performClick() { if (!isEnabled()) return false; setChecked(!isChecked()); return super.performClick(); } }`,
		"android/widget/RadioButton.java":    `package android.widget; import android.content.res.ColorStateList; public class RadioButton extends CompoundButton { public RadioButton(Object ctx) { super(ctx); } public void setButtonTintList(ColorStateList list) {} @Override public boolean performClick() { if (!isEnabled()) return false; setChecked(true); return super.performClick(); } }`,
		"android/widget/ProgressBar.java":    `package android.widget; import android.view.View; public class ProgressBar extends View { private boolean indeterminate; public int max = 100, progress = 0; public ProgressBar(Object ctx) {} public ProgressBar(Object ctx, Object attrs, int defStyle) {} public boolean isIndeterminate() { return indeterminate; } public void setIndeterminate(boolean v) { indeterminate = v; } public int getMax() { return max; } public void setMax(int m) { max = m; } public int getProgress() { return progress; } public void setProgress(int p) { progress = p; } }`,
		"android/widget/SeekBar.java": `package android.widget;
public class SeekBar extends ProgressBar {
    public interface OnSeekBarChangeListener { void onProgressChanged(SeekBar sb, int progress, boolean fromUser); void onStartTrackingTouch(SeekBar sb); void onStopTrackingTouch(SeekBar sb); }
    private OnSeekBarChangeListener listener; private int keyInc;
    public SeekBar(Object ctx) { super(ctx); }
    @Override public void setMax(int m) { super.setMax(m); if (keyInc == 0 || m / keyInc > 20) keyInc = Math.max(1, Math.round(m / 20f)); }
    public void setKeyProgressIncrement(int inc) { keyInc = inc; }
    public void simulateArrowKey(int dir) { simulateUserProgress(Math.max(0, Math.min(getMax(), getProgress() + dir * keyInc))); }
    public void setOnSeekBarChangeListener(OnSeekBarChangeListener l) { listener = l; }
    @Override public void setProgress(int p) { super.setProgress(p); if (listener != null) listener.onProgressChanged(this, p, false); }
    public void simulateUserProgress(int p) { super.setProgress(p); if (listener != null) listener.onProgressChanged(this, p, true); }
    public void simulateUserSeek(int p) { simulateUserProgress(p); }
}`,
		"dev/gofastr/nativeui/Appearance.java": `package dev.gofastr.nativeui; import android.graphics.drawable.*; import android.view.View; import android.widget.TextView;
final class Appearance {
    enum Tone { BODY, SECONDARY, HEADING, SECTION, SURFACE, SUBTLE, ACTION, PRIMARY, OUTLINE }
    int surface() { return 0xffffffff; } int subtle() { return 0xffeeece6; } int border() { return 0xffdedad1; }
    void apply(View v, Tone t) {} void typography(TextView v, Tone t) {}
    GradientDrawable shape(int c, int r, int s) { return new GradientDrawable(); }
    Drawable ripple(int c, int r, int s) { return new Drawable(); } Drawable icon(String n, int c, int s) { return new Drawable(); }
}`,
	},
}
