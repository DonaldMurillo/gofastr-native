package main

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestAndroidTableWiring(t *testing.T) {
	t.Parallel()
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(raw)

	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put("table/v1", "available");`) {
		t.Fatal("Android hello does not advertise table/v1")
	}

	connect := androidJavaSection(t, activity, "private JSONObject connect(", "    private JSONObject request(")
	for _, want := range []string{
		`if (omitUnknownCapability(hello, "table/v1", message)) continue;`,
		`advertised.remove("table/v1");`,
	} {
		if !strings.Contains(connect, want) {
			t.Errorf("GofastrActivity.connect omits %q", want)
		}
	}

	toolbar := androidJavaSection(t, activity, "    private void toolbar() {", "    private Button actionButton(")
	if !strings.Contains(toolbar, "if (f.tableView != null) f.tableView.syncInteractive();") {
		t.Fatal("toolbar must sync table interactive state across busy transitions")
	}

	update := androidJavaSection(t, activity, "        void update() {", "        private boolean componentsVisible;")
	for _, want := range []string{
		`table=screen.optJSONObject("table")`,
		`tableView=new Tables(GofastrActivity.this)`,
		`tableView.bind(`,
		`this==current && !retired && !busy && !settling && !uncertain && !navigationPending && presentation==null && !services.busy()`,
		`destination->navigate(destination)`,
	} {
		if !strings.Contains(update, want) {
			t.Errorf("Frame.update omits %q", want)
		}
	}
}

func TestAndroidTableHelloLegacyFallback(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "TableHelloFallbackChecks", `
import java.util.*;

class TableHelloFallbackChecks {
`+androidHelloCapabilities+`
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

    final String mode;
    int calls;
    TableHelloFallbackChecks(String mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if ("invalid-command".equals(mode) && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if ("reject-table".equals(mode) && caps.has("table/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"table/v1\""));
        }
        if ("reject-lifecycle".equals(mode) && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        return hello;
    }

    void run(int wantCalls, boolean wantTable, boolean wantLifecycle, boolean wantOps) throws Exception {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("navigation/v1", "available");
        caps.put("editor/v1", "available");
        caps.put("lifecycle/v1", "available");
        caps.put("table/v1", "available");
        Map<String, List<String>> ops = new LinkedHashMap<>();
        ops.put("deviceinfo/v1", List.of("info", "battery", "observe-battery"));
        JSONObject accepted = connect(caps, ops);
        JSONObject gotCaps = accepted.getJSONObject("capabilities");
        JSONObject gotOps = accepted.optJSONObject("operations");
        if (calls != wantCalls || gotCaps.has("table/v1") != wantTable || gotCaps.has("lifecycle/v1") != wantLifecycle ||
                !gotCaps.has("navigation/v1") || (gotOps != null) != wantOps) {
            throw new AssertionError(mode + " failed: calls=" + calls + " accepted=" + accepted);
        }
    }

    public static void main(String[] args) throws Exception {
        new TableHelloFallbackChecks("modern").run(1, true, true, true);
        new TableHelloFallbackChecks("reject-table").run(2, false, true, true);
        new TableHelloFallbackChecks("reject-lifecycle").run(2, false, false, true);
        new TableHelloFallbackChecks("invalid-command").run(2, false, false, false);
    }
    `+connect+"\n}")
}

func TestAndroidTableFixtureFromRealGoScreenJSON(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	// Build real nativeui.Screen values and also open the real Gallery /gallery/table
	// through nativeui.NewRuntime with an Android Hello contract.
	stockBase := func() nativeui.Screen {
		return nativeui.Screen{
			Route:   "/items",
			Title:   "Stock",
			Values:  map[string]string{"stock": `["first"]`, "warehouse": "north"},
			Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
			Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{
					{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
					{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
					{ID: "unit", Label: "Unit"},
				},
				Rows: []nativeui.TableRow{
					{ID: "first", Cells: []string{"box", "10", "pieces"}},
					{ID: "second", Cells: []string{"Tape", "-1", "rolls"}, Destination: "/items/second"},
					{ID: "third", Cells: []string{"box", "02", "pieces"}},
					{ID: "fourth", Cells: []string{"tape", "2", "rolls"}, Destination: "/items/fourth", Disabled: true},
				},
				Selection: &nativeui.Selection{Key: "stock", Selected: []string{"first"}, Maximum: 1},
			},
		}
	}

	stockScreen := stockBase()
	// Cross-check Go's own OrderedRows order against the expectations encoded in AndroidTableFixture.
	var countDescIDs []string
	for _, row := range stockScreen.Table.OrderedRows(nativeui.TableOrder{Column: "count", Descending: true}) {
		countDescIDs = append(countDescIDs, row.ID)
	}
	if !slices.Equal(countDescIDs, []string{"first", "third", "fourth", "second"}) {
		t.Fatalf("Go OrderedRows count desc = %v", countDescIDs)
	}

	refreshedScreen := stockBase()
	refreshedScreen.Values = map[string]string{"stock": "[]"}
	refreshedScreen.Table.Selection.Selected = []string{}
	refreshedScreen.Table.Rows[1].Cells = []string{"Tape", "25", "rolls"}

	disabledSelectedScreen := stockBase()
	disabledSelectedScreen.Values = map[string]string{"stock": "[]"}
	disabledSelectedScreen.Table.Selection.Selected = []string{}
	disabledSelectedScreen.Table.Rows[1].Disabled = true

	removedSelectedScreen := stockBase()
	removedSelectedScreen.Values = map[string]string{"stock": "[]"}
	removedSelectedScreen.Table.Selection.Selected = []string{}
	removedSelectedScreen.Table.Rows = removedSelectedScreen.Table.Rows[1:]

	unsortableScreen := stockBase()
	unsortableScreen.Values = map[string]string{"stock": "[]"}
	unsortableScreen.Table.Selection.Selected = []string{}
	unsortableScreen.Table.Columns[1].Sort = ""

	emptyCustomScreen := nativeui.Screen{
		Route: "/empty-custom",
		Title: "Empty",
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}},
			Rows:    []nativeui.TableRow{},
			Empty:   "No stock records yet.",
		},
	}

	emptyDefaultScreen := nativeui.Screen{
		Route: "/empty-default",
		Title: "Empty",
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "name", Label: "Name"}},
			Rows:    []nativeui.TableRow{},
		},
	}

	wideCols := make([]nativeui.TableColumn, 8)
	wideCells1 := make([]string, 8)
	wideCells2 := make([]string, 8)
	for i := range wideCols {
		wideCols[i] = nativeui.TableColumn{ID: fmt.Sprintf("c%d", i), Label: fmt.Sprintf("Col %d", i), Sort: nativeui.TableSortText}
		wideCells1[i] = fmt.Sprintf("B-%d", i)
		wideCells2[i] = fmt.Sprintf("A-%d", i)
	}
	wideScreen := nativeui.Screen{
		Route: "/wide",
		Title: "Wide",
		Table: &nativeui.Table{
			Columns: wideCols,
			Rows: []nativeui.TableRow{
				{ID: "r1", Cells: wideCells1},
				{ID: "r2", Cells: wideCells2},
			},
		},
	}

	unicodeScreen := nativeui.Screen{
		Route: "/unicode",
		Title: "Unicode",
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{
				{ID: "num", Label: "Number", Sort: nativeui.TableSortInteger},
				{ID: "txt", Label: "Text", Sort: nativeui.TableSortText},
			},
			Rows: []nativeui.TableRow{
				{ID: "max", Cells: []string{"9223372036854775807", "\U0001F600"}},
				{ID: "neg", Cells: []string{"-42", "beta"}},
				{ID: "min", Cells: []string{"-9223372036854775808", "Alpha"}},
				{ID: "pos", Cells: []string{"7", "\uFF01"}},
				{ID: "zero", Cells: []string{"0", "gamma"}},
			},
		},
	}

	// Open the real Gallery /gallery/table screen through nativeui.Runtime with android + table/v1.
	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(galleryApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	helloReply := rt.Handle(context.Background(), nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityTable:      nativeui.SupportAvailable,
			},
		},
	})
	if helloReply.Error != nil {
		t.Fatalf("gallery android hello failed: %+v", helloReply.Error)
	}
	openReply := rt.Handle(context.Background(), nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "open",
		Connection: helloReply.Connection,
		Route:      "/gallery/table",
	})
	if openReply.Error != nil || openReply.Screen == nil || openReply.Screen.Table == nil {
		t.Fatalf("gallery /gallery/table open failed: %+v", openReply)
	}
	// Verify a screen action on /gallery/table accepts the exact selection format Tables.java produces.
	actionReply := rt.Handle(context.Background(), nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "action",
		Connection: helloReply.Connection,
		Instance:   openReply.Instance,
		RequestID:  "refresh-1",
		Action:     "refresh",
		Values:     map[string]string{"item": `["tape"]`},
	})
	if actionReply.Error != nil {
		t.Fatalf("gallery /gallery/table action rejected selection: %+v", actionReply.Error)
	}

	dir := t.TempDir()
	screens := []nativeui.Screen{
		stockScreen, refreshedScreen, disabledSelectedScreen, removedSelectedScreen,
		unsortableScreen, emptyCustomScreen, emptyDefaultScreen, wideScreen, unicodeScreen, *openReply.Screen,
	}
	jsonPaths := make([]string, len(screens))
	for i, s := range screens {
		encoded, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, fmt.Sprintf("screen-%d.json", i))
		if err := os.WriteFile(p, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		jsonPaths[i] = p
	}

	sources := map[string]string{}
	for _, name := range []string{"Tables.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidTableFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	sources["AndroidTableFixture.java"] = string(fixture)
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	refresh := androidJavaSection(t, string(activity), "    private void refresh(Frame f) {", "    private boolean interactionsAllowed(")
	for name, content := range androidTableViewStubs(refresh) {
		sources[name] = content
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, content := range sources {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, p)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android table fixture: %v\n%s", err, output)
	}
	runFixture := func(t *testing.T, args ...string) []byte {
		t.Helper()
		runArgs := append([]string{"-cp", dir, "dev.gofastr.nativeui.AndroidTableFixture"}, args...)
		output, err := exec.Command(java, runArgs...).CombinedOutput()
		if err != nil {
			t.Fatalf("Android table fixture failed: %v\n%s", err, output)
		}
		return output
	}
	t.Run("render", func(t *testing.T) { runFixture(t, jsonPaths...) })
	t.Run("route change", func(t *testing.T) { runFixture(t, "route-change", jsonPaths[7]) })
	t.Run("refresh values", func(t *testing.T) {
		var request nativeui.Command
		if err := json.Unmarshal(runFixture(t, "refresh", jsonPaths[0]), &request); err != nil {
			t.Fatal(err)
		}
		verifyAndroidTableRefresh(t, request)
	})
}

func verifyAndroidTableRefresh(t *testing.T, request nativeui.Command) {
	t.Helper()
	app, err := nativeui.New("/items", nativeui.Route{
		Path: "/items",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			warehouse := req.Values["warehouse"]
			if warehouse == "" {
				return nativeui.Screen{}, fmt.Errorf("warehouse is required")
			}
			return nativeui.Screen{
				Title: "Stock",
				Table: &nativeui.Table{
					Columns:   []nativeui.TableColumn{{ID: "warehouse", Label: "Warehouse"}},
					Rows:      []nativeui.TableRow{{ID: "remaining", Cells: []string{warehouse}}},
					Selection: &nativeui.Selection{Key: "stock", Maximum: 1},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := rt.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityTable:      nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	request.Version, request.Connection = nativeui.ProtocolVersion, hello.Connection
	reply := rt.Handle(ctx, request)
	if reply.Error != nil || reply.Screen == nil || reply.Screen.Table == nil {
		t.Fatalf("reopen with values %v: %+v", request.Values, reply.Error)
	}
	if _, ok := request.Values["stock"]; ok {
		t.Fatalf("refresh forwarded stale selection: %v", request.Values)
	}
	if rows := reply.Screen.Table.Rows; len(rows) != 1 || !slices.Equal(rows[0].Cells, []string{"north"}) {
		t.Fatalf("refreshed warehouse rows: %+v", rows)
	}
}

func androidTableViewStubs(refresh string) map[string]string {
	return map[string]string{
		"org/json/JSONTokener.java": `package org.json;
import java.util.*;
final class JSONTokener {
    private final String s;
    private int i;
    JSONTokener(String s) { this.s = s == null ? "" : s; }
    Object nextValue() {
        skip();
        if (i >= s.length()) throw new IllegalArgumentException("Unexpected end of JSON");
        char c = s.charAt(i);
        if (c == '{') return readObject();
        if (c == '[') return readArray();
        if (c == '"') return readString();
        if (c == 't' && s.startsWith("true", i)) { i += 4; return Boolean.TRUE; }
        if (c == 'f' && s.startsWith("false", i)) { i += 5; return Boolean.FALSE; }
        if (c == 'n' && s.startsWith("null", i)) { i += 4; return null; }
        return readNumber();
    }
    private JSONObject readObject() {
        JSONObject obj = new JSONObject();
        i++; // '{'
        skip();
        if (i < s.length() && s.charAt(i) == '}') { i++; return obj; }
        for (;;) {
            skip();
            String key = readString();
            skip();
            if (i >= s.length() || s.charAt(i) != ':') throw new IllegalArgumentException("Expected ':' at " + i);
            i++;
            obj.put(key, nextValue());
            skip();
            if (i >= s.length()) throw new IllegalArgumentException("Unterminated object");
            char next = s.charAt(i++);
            if (next == '}') return obj;
            if (next != ',') throw new IllegalArgumentException("Expected ',' or '}' at " + (i - 1));
        }
    }
    private JSONArray readArray() {
        JSONArray arr = new JSONArray();
        i++; // '['
        skip();
        if (i < s.length() && s.charAt(i) == ']') { i++; return arr; }
        for (;;) {
            arr.put(nextValue());
            skip();
            if (i >= s.length()) throw new IllegalArgumentException("Unterminated array");
            char next = s.charAt(i++);
            if (next == ']') return arr;
            if (next != ',') throw new IllegalArgumentException("Expected ',' or ']' at " + (i - 1));
        }
    }
    private String readString() {
        if (i >= s.length() || s.charAt(i) != '"') throw new IllegalArgumentException("Expected '\"' at " + i);
        i++;
        StringBuilder out = new StringBuilder();
        while (i < s.length()) {
            char c = s.charAt(i++);
            if (c == '"') return out.toString();
            if (c == '\\') {
                char esc = s.charAt(i++);
                switch (esc) {
                    case '"': case '\\': case '/': out.append(esc); break;
                    case 'b': out.append('\b'); break;
                    case 'f': out.append('\f'); break;
                    case 'n': out.append('\n'); break;
                    case 'r': out.append('\r'); break;
                    case 't': out.append('\t'); break;
                    case 'u':
                        out.append((char) Integer.parseInt(s.substring(i, i + 4), 16));
                        i += 4;
                        break;
                    default: throw new IllegalArgumentException("Bad escape: \\" + esc);
                }
            } else {
                out.append(c);
            }
        }
        throw new IllegalArgumentException("Unterminated string");
    }
    private Number readNumber() {
        int start = i;
        while (i < s.length() && "-+0123456789.eE".indexOf(s.charAt(i)) >= 0) i++;
        String token = s.substring(start, i);
        if (token.indexOf('.') >= 0 || token.indexOf('e') >= 0 || token.indexOf('E') >= 0) return Double.parseDouble(token);
        return Long.parseLong(token);
    }
    private void skip() {
        while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++;
    }
    static String quote(String value) {
        StringBuilder out = new StringBuilder("\"");
        for (int k = 0; k < value.length(); k++) {
            char c = value.charAt(k);
            switch (c) {
                case '"': out.append("\\\""); break;
                case '\\': out.append("\\\\"); break;
                case '\n': out.append("\\n"); break;
                case '\r': out.append("\\r"); break;
                case '\t': out.append("\\t"); break;
                default: out.append(c); break;
            }
        }
        return out.append('"').toString();
    }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> values) {
        for (Map.Entry<?, ?> e : values.entrySet()) fields.put(String.valueOf(e.getKey()), e.getValue());
    }
    public JSONObject(String json) {
        Object parsed = new JSONTokener(json).nextValue();
        if (!(parsed instanceof JSONObject)) throw new IllegalArgumentException("Not a JSONObject");
        fields.putAll(((JSONObject) parsed).fields);
    }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v == null ? fallback : String.valueOf(v);
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public long optLong(String key) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).longValue() : 0;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String key) {
        Object v = fields.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append(JSONTokener.quote(e.getKey())).append(':').append(encode(e.getValue()));
        }
        return out.append('}').toString();
    }
    static String encode(Object value) {
        if (value == null) return "null";
        if (value instanceof String) return JSONTokener.quote((String) value);
        return value.toString();
    }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { items.addAll(values); }
    public JSONArray(String json) {
        Object parsed = new JSONTokener(json).nextValue();
        if (!(parsed instanceof JSONArray)) throw new IllegalArgumentException("Not a JSONArray");
        items.addAll(((JSONArray) parsed).items);
    }
    public int length() { return items.size(); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
    public String optString(int index) {
        Object v = opt(index);
        return v == null ? "" : String.valueOf(v);
    }
    public JSONObject optJSONObject(int index) {
        Object v = opt(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) out.append(',');
            out.append(JSONObject.encode(items.get(i)));
        }
        return out.append(']').toString();
    }
}`,
		"android/R.java": `package android;
public final class R {
    public static final class attr {
        public static final int state_checked = 16842912;
    }
}`,
		"android/content/res/ColorStateList.java": `package android.content.res;
public class ColorStateList {
    public ColorStateList(int[][] states, int[] colors) {}
}`,
		"android/graphics/Typeface.java": `package android.graphics;
public class Typeface {
    public static final int NORMAL = 0;
    public static final int BOLD = 1;
    public static Typeface create(String family, int style) { return new Typeface(); }
}`,
		"android/graphics/drawable/Drawable.java": `package android.graphics.drawable;
public class Drawable {}`,
		"android/graphics/drawable/GradientDrawable.java": `package android.graphics.drawable;
public class GradientDrawable extends Drawable {}`,
		"android/text/TextUtils.java": `package android.text;
public final class TextUtils {
    public enum TruncateAt { END }
}`,
		"android/view/Gravity.java": `package android.view;
public final class Gravity {
    public static final int CENTER = 17;
    public static final int CENTER_VERTICAL = 16;
    public static final int START = 8388611;
    public static final int END = 8388613;
}`,
		"android/view/View.java": `package android.view;
import android.graphics.drawable.Drawable;
public class View {
    public static final int VISIBLE = 0;
    public static final int GONE = 8;
    public static final int IMPORTANT_FOR_ACCESSIBILITY_YES = 1;
    public static final int IMPORTANT_FOR_ACCESSIBILITY_NO = 2;
    public interface OnClickListener { void onClick(View v); }
    public interface OnScrollChangeListener { void onScrollChange(View v, int x, int y, int oldX, int oldY); }
    ViewGroup parent;
    Object tag;
    CharSequence contentDescription;
    int visibility = VISIBLE;
    boolean enabled = true, clickable, focusable, selected, focused;
    int scrollX, scrollY;
    float alpha = 1f;
    OnClickListener clickListener;
    OnScrollChangeListener scrollListener;
    public View(Object ctx) {}
    public void setTag(Object tag) { this.tag = tag; }
    public Object getTag() { return tag; }
    public void setContentDescription(CharSequence desc) { this.contentDescription = desc; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setVisibility(int v) { this.visibility = v; }
    public int getVisibility() { return visibility; }
    public void setEnabled(boolean e) { this.enabled = e; }
    public boolean isEnabled() { return enabled; }
    public void setClickable(boolean c) { this.clickable = c; }
    public boolean isClickable() { return clickable; }
    public void setFocusable(boolean f) { this.focusable = f; }
    public void setSelected(boolean s) { this.selected = s; }
    public boolean isSelected() { return selected; }
    public void setAlpha(float a) { this.alpha = a; }
    public void setMinimumHeight(int h) {}
    public void setPadding(int l, int t, int r, int b) {}
    public void setBackground(Drawable d) {}
    public void setBackgroundColor(int c) {}
    public void setClipToOutline(boolean c) {}
    public void setImportantForAccessibility(int m) {}
    public void setOnClickListener(OnClickListener l) { this.clickListener = l; this.clickable = l != null; }
    public void setOnScrollChangeListener(OnScrollChangeListener l) { this.scrollListener = l; }
    public boolean performClick() {
        if (!enabled || clickListener == null) return false;
        clickListener.onClick(this);
        return true;
    }
    public int getScrollX() { return scrollX; }
    public void scrollTo(int x, int y) {
        int oldX = scrollX, oldY = scrollY;
        scrollX = x; scrollY = y;
        if (scrollListener != null) scrollListener.onScrollChange(this, x, y, oldX, oldY);
    }
    public boolean post(Runnable r) { r.run(); return true; }
    public ViewGroup getParent() { return parent; }
    View rootView() { View v = this; while (v.parent != null) v = v.parent; return v; }
    void clearFocusTree() { focused = false; }
    public boolean requestFocus() {
        if (!enabled) return false;
        rootView().clearFocusTree();
        focused = true;
        return true;
    }
    public boolean isFocused() { return focused; }
    public View findFocus() { return focused ? this : null; }
    public View findViewWithTag(Object t) { return t != null && t.equals(tag) ? this : null; }
}`,
		"android/view/ViewGroup.java": `package android.view;
import java.util.*;
public class ViewGroup extends View {
    public static class LayoutParams {
        public static final int MATCH_PARENT = -1;
        public static final int WRAP_CONTENT = -2;
        public LayoutParams(int w, int h) {}
    }
    public static class MarginLayoutParams extends LayoutParams {
        public int topMargin;
        public MarginLayoutParams(int w, int h) { super(w, h); }
    }
    protected final List<View> children = new ArrayList<>();
    public ViewGroup(Object ctx) { super(ctx); }
    public void addView(View child) { child.parent = this; children.add(child); }
    public void addView(View child, LayoutParams lp) { addView(child); }
    public void removeAllViews() {
        for (View c : children) { c.clearFocusTree(); c.parent = null; }
        children.clear();
    }
    public int getChildCount() { return children.size(); }
    public View getChildAt(int index) { return children.get(index); }
    @Override void clearFocusTree() {
        super.clearFocusTree();
        for (View c : children) c.clearFocusTree();
    }
    @Override public View findFocus() {
        if (isFocused()) return this;
        for (View c : children) {
            View f = c.findFocus();
            if (f != null) return f;
        }
        return null;
    }
    @Override public View findViewWithTag(Object t) {
        if (t != null && t.equals(getTag())) return this;
        for (View c : children) {
            View found = c.findViewWithTag(t);
            if (found != null) return found;
        }
        return null;
    }
}`,
		"android/widget/LinearLayout.java": `package android.widget;
import android.view.ViewGroup;
public class LinearLayout extends ViewGroup {
    public static class LayoutParams extends ViewGroup.MarginLayoutParams {
        public LayoutParams(int w, int h) { super(w, h); }
    }
    public LinearLayout(Object ctx) { super(ctx); }
    public void setGravity(int g) {}
}`,
		"android/widget/HorizontalScrollView.java": `package android.widget;
import android.view.ViewGroup;
public class HorizontalScrollView extends ViewGroup {
    public static class LayoutParams extends ViewGroup.LayoutParams {
        public LayoutParams(int w, int h) { super(w, h); }
    }
    private boolean fillViewport;
    public HorizontalScrollView(Object ctx) { super(ctx); }
    public void setFillViewport(boolean fill) { this.fillViewport = fill; }
    public boolean isFillViewport() { return fillViewport; }
    public void setHorizontalScrollBarEnabled(boolean enabled) {}
}`,
		"android/widget/TableLayout.java": `package android.widget;
import android.view.ViewGroup;
import java.util.*;
public class TableLayout extends LinearLayout {
    public static class LayoutParams extends LinearLayout.LayoutParams {
        public LayoutParams(int w, int h) { super(w, h); }
    }
    private final Map<Integer, Boolean> stretchable = new HashMap<>();
    private final Map<Integer, Boolean> shrinkable = new HashMap<>();
    public TableLayout(Object ctx) { super(ctx); }
    public void setColumnStretchable(int col, boolean v) { stretchable.put(col, v); }
    public boolean isColumnStretchable(int col) { return Boolean.TRUE.equals(stretchable.get(col)); }
    public void setColumnShrinkable(int col, boolean v) { shrinkable.put(col, v); }
    public boolean isColumnShrinkable(int col) { return Boolean.TRUE.equals(shrinkable.get(col)); }
}`,
		"android/widget/TableRow.java": `package android.widget;
public class TableRow extends LinearLayout {
    public static class LayoutParams extends LinearLayout.LayoutParams {
        public LayoutParams(int w, int h) { super(w, h); }
    }
    public TableRow(Object ctx) { super(ctx); }
}`,
		"android/widget/TextView.java": `package android.widget;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.text.TextUtils;
import android.view.View;
public class TextView extends View {
    private CharSequence text = "";
    public TextView(Object ctx) { super(ctx); }
    public void setText(CharSequence t) { this.text = t == null ? "" : t; }
    public CharSequence getText() { return text; }
    public void setTextColor(int c) {}
    public void setTypeface(Typeface tf) {}
    public void setTypeface(Typeface tf, int style) {}
    public void setSingleLine(boolean s) {}
    public void setEllipsize(TextUtils.TruncateAt e) {}
    public void setGravity(int g) {}
    public void setMinWidth(int w) {}
    public void setMinHeight(int h) {}
    public void setCompoundDrawables(Drawable l, Drawable t, Drawable r, Drawable b) {}
}`,
		"android/widget/Button.java": `package android.widget;
public class Button extends TextView {
    public Button(Object ctx) { super(ctx); }
}`,
		"android/widget/RadioButton.java": `package android.widget;
import android.content.res.ColorStateList;
public class RadioButton extends Button {
    private boolean checked;
    public RadioButton(Object ctx) { super(ctx); }
    public void setChecked(boolean c) { this.checked = c; }
    public boolean isChecked() { return checked; }
    public void setButtonTintList(ColorStateList list) {}
    @Override public boolean performClick() {
        if (!isEnabled()) return false;
        checked = true; // matches Android RadioButton.toggle() before OnClickListener
        return super.performClick();
    }
}`,
		"dev/gofastr/nativeui/Appearance.java": `package dev.gofastr.nativeui;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.view.View;
import android.widget.TextView;
final class Appearance {
    enum Tone { BODY, SECONDARY, HEADING, SECTION, SURFACE, SUBTLE, ACTION, PRIMARY, OUTLINE }
    int surface() { return 0xffffffff; }
    int subtle() { return 0xffeeece6; }
    int border() { return 0xffdedad1; }
    void apply(View v, Tone t) {}
    void typography(TextView v, Tone t) {}
    GradientDrawable shape(int color, int radius, int stroke) { return new GradientDrawable(); }
    Drawable ripple(int color, int radius, int stroke) { return new Drawable(); }
    Drawable icon(String name, int color, int size) { return new Drawable(); }
}`,
		"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONObject;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
public class GofastrActivity {
    static class Frame {
        boolean busy, recovered, retired;
        long revision, viewRevision;
        String instance = "stock", dataVersion = "";
        JSONObject screen;
        Map<String, String> values;
        void update() {}
        void status(String message) {}
    }
    static class Backend {
        String render(String route, String values) { throw new AssertionError("unexpected form refresh"); }
    }
    static class Handler {
        void post(Runnable task) { task.run(); }
    }
    boolean foreground = true, destroyed, navigationPending;
    int privacyGeneration;
    String connection = "c1";
    Frame current;
    JSONObject openRequest;
    final Backend backend = new Backend();
    final Executor workers = Runnable::run;
    final Handler main = new Handler();

    private void shortCall(JSONObject req, Consumer<JSONObject> done) {
        // Force fallback to open() so this fixture exercises the refresh query stripping path.
        done.accept(JSON.object("error", JSON.object("code", "stale")));
    }
    private void stopWatch() {}
    private void watch(Frame f) {}
    private void open(String route, Map<String, String> values, String kind, Frame reuse) {
        if (!kind.equals("refresh") || reuse != current) throw new AssertionError("expected to reopen the current frame");
        openRequest = JSON.object("kind", "open", "route", route, "values", new JSONObject(values));
    }
    void toolbar() {}
    private boolean tryRefreshView(Frame f, String route, Map<String, String> query, String instance, long revision, int generation) { return false; }
    void refreshCurrent() { refresh(current); }
` + refresh + `
    final Appearance appearance = new Appearance();
    public int dp(int size) { return size; }
    public boolean dark() { return false; }
    public int ink() { return 0xff24231f; }
    public int muted() { return 0xff69665f; }
    public int accent() { return 0xff925500; }
    public LinearLayout column() { return new LinearLayout(this); }
    public TextView text(String text, int size) { TextView t = new TextView(this); t.setText(text); return t; }
    public Button button(String label, String id, View.OnClickListener listener) {
        Button b = new Button(this);
        b.setText(label);
        b.setOnClickListener(listener);
        identify(b, id);
        return b;
    }
    public static void identify(View view, String id) { view.setTag(id); }
}`,
	}
}
