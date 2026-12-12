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

func TestAndroidSectionedListAndReorderWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "Map<String,List<String>> operations =")
	for _, want := range []string{
		`caps.put("sectioned-list/v1", "available");`,
		`caps.put("list-reorder/v1", "available");`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity.java hello is missing %s", want)
		}
	}
	for _, want := range []string{
		`if (omitUnknownCapability(hello, "sectioned-list/v1", message)) continue;`,
		`if (omitUnknownCapability(hello, "list-reorder/v1", message)) continue;`,
		`f==current && !f.busy && !f.uncertain && !navigationPending && presentation==null && !services.busy()`,
		`final SectionedLists listRenderer=new SectionedLists();`,
		`listRenderer.render(rows,list,values,`,
		`listRenderer.setInteractive(canAct(`,
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("GofastrActivity.java is missing %s", want)
		}
	}
}

func TestAndroidSectionedListAndReorderConnectDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "SectionedListHelloChecks", `
import java.util.*;

class SectionedListHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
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

    final boolean rejectOperations, rejectSectioned, rejectReorder;
    int calls;
    SectionedListHelloChecks(boolean rejectOperations, boolean rejectSectioned, boolean rejectReorder) {
        this.rejectOperations = rejectOperations;
        this.rejectSectioned = rejectSectioned;
        this.rejectReorder = rejectReorder;
    }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (rejectOperations && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (rejectReorder && caps.has("list-reorder/v1")) return invalid("list-reorder/v1");
        if (rejectSectioned && caps.has("sectioned-list/v1")) return invalid("sectioned-list/v1");
        return hello;
    }

    static JSONObject invalid(String capability) {
        return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
    }

    void verify(int attempts, boolean wantSectioned, boolean wantReorder, boolean wantOps) throws Exception {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("navigation/v1", "available");
        caps.put("editor/v1", "available");
        caps.put("sectioned-list/v1", "available");
        caps.put("list-reorder/v1", "available");
        Map<String, List<String>> ops = new LinkedHashMap<>();
        ops.put("deviceinfo/v1", List.of("info", "battery"));
        JSONObject accepted = connect(caps, ops);
        JSONObject acceptedCaps = accepted.getJSONObject("capabilities");
        boolean hasOps = accepted.has("operations");
        if (calls != attempts ||
                acceptedCaps.has("sectioned-list/v1") != wantSectioned ||
                acceptedCaps.has("list-reorder/v1") != wantReorder ||
                hasOps != wantOps) {
            throw new AssertionError("calls=" + calls + " accepted=" + accepted);
        }
    }

    public static void main(String[] args) throws Exception {
        new SectionedListHelloChecks(false, false, false).verify(1, true, true, true);
        new SectionedListHelloChecks(false, false, true).verify(2, true, false, true);
        new SectionedListHelloChecks(false, true, false).verify(2, false, true, true);
        new SectionedListHelloChecks(false, true, true).verify(3, false, false, true);
        new SectionedListHelloChecks(true, true, true).verify(2, false, false, false);
    }
    `+connect+"\n}")
}

func TestAndroidSectionedListAndReorderJVMFixture(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "screens")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}

	writeScreen := func(name string, screen *nativeui.Screen) {
		t.Helper()
		if screen == nil {
			t.Fatalf("%s: nil screen", name)
		}
		raw, err := json.Marshal(screen)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Open Gallery's real Sectioned list and Reorderable list screens via nativeui.NewRuntime.
	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(galleryApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	androidHello := nativeui.Command{
		Kind:    "hello",
		Version: nativeui.ProtocolVersion,
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
				nativeui.CapabilityEditor:        nativeui.SupportAvailable,
				nativeui.CapabilitySectionedList: nativeui.SupportAvailable,
				nativeui.CapabilityListReorder:   nativeui.SupportAvailable,
			},
		},
	}
	helloReply := rt.Handle(t.Context(), androidHello)
	if helloReply.Error != nil {
		t.Fatalf("hello: %+v", helloReply.Error)
	}
	conn := helloReply.Connection

	openScreen := func(route string, values map[string]string) nativeui.Reply {
		t.Helper()
		reply := rt.Handle(t.Context(), nativeui.Command{
			Kind: "open", Version: nativeui.ProtocolVersion, Connection: conn, Route: route, Values: values,
		})
		if reply.Error != nil {
			t.Fatalf("open %s: %+v", route, reply.Error)
		}
		return reply
	}
	runAction := func(instance, reqID, action string, values map[string]string) nativeui.Reply {
		t.Helper()
		cmd := nativeui.Command{
			Kind: "action", Version: nativeui.ProtocolVersion, Connection: conn,
			Instance: instance, Revision: 1, RequestID: reqID, Action: action, Values: values,
		}
		if reply := rt.Handle(t.Context(), cmd); reply.Error != nil {
			t.Fatalf("action %s: %+v", action, reply.Error)
		}
		cmd.Kind = "complete"
		reply := rt.Handle(t.Context(), cmd)
		if reply.Error != nil {
			t.Fatalf("complete %s: %+v", action, reply.Error)
		}
		return reply
	}

	// Gallery sectioned list lifecycle: initial -> Mark done -> Reverse sections.
	secInit := openScreen("/lists/sections", nil)
	writeScreen("sections_initial.json", secInit.Screen)
	runAction(secInit.Instance, "done-1", "done", map[string]string{"row": "budget", "selected": `["budget"]`})
	secMoved := openScreen("/lists/sections", map[string]string{"selected": `["budget"]`})
	writeScreen("sections_moved.json", secMoved.Screen)
	runAction(secMoved.Instance, "rev-1", "reverse", map[string]string{"selected": `["budget"]`})
	secReversed := openScreen("/lists/sections", map[string]string{"selected": `["budget"]`})
	writeScreen("sections_reversed.json", secReversed.Screen)

	// Custom nativeui screens for empty sections, all-empty fallback, and pruned selection/focus.
	var customMode string
	customApp, err := nativeui.New("/sections", nativeui.Route{
		Path: "/sections",
		Screen: func(_ context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			switch customMode {
			case "with-empty":
				return nativeui.Screen{
					Title: "With empty",
					List: &nativeui.List{
						Selection: &nativeui.Selection{Key: "selected", Selected: []string{"b"}},
						Sections: []nativeui.ListSection{
							{ID: "primary", Header: "Primary", Rows: []nativeui.Row{{ID: "a", Title: "First"}}},
							{ID: "empty", Header: "Empty"},
							{ID: "secondary", Header: "Secondary", Rows: []nativeui.Row{{ID: "b", Title: "Second"}, {ID: "c", Title: "Third", Disabled: true}}},
						},
					},
				}, nil
			case "all-empty":
				return nativeui.Screen{
					Title: "All empty",
					List: &nativeui.List{
						Empty: "Nothing here\nAdd a task.",
						Sections: []nativeui.ListSection{
							{ID: "first", Header: "First"},
							{ID: "second", Header: "Second"},
						},
					},
				}, nil
			default:
				return nativeui.Screen{
					Title: "Pruned",
					List: &nativeui.List{
						Selection: &nativeui.Selection{Key: "selected", Maximum: 2},
						Sections: []nativeui.ListSection{
							{ID: "todo", Header: "To do", Rows: []nativeui.Row{{ID: "agenda", Title: "Send agenda", Disabled: true}}},
							{ID: "done", Header: "Done", Rows: []nativeui.Row{{ID: "venue", Title: "Book venue"}}},
						},
					},
				}, nil
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for mode, file := range map[string]string{
		"with-empty": "sections_with_empty.json",
		"all-empty":  "sections_all_empty.json",
		"pruned":     "sections_pruned.json",
	} {
		customMode = mode
		screen, err := customApp.Render(t.Context(), "/sections", nil)
		if err != nil {
			t.Fatalf("render %s: %v", mode, err)
		}
		writeScreen(file, &screen)
	}

	// Gallery reorderable list: initial + post-move screen after moving pack before plan.
	reorderInit := openScreen("/lists/reorder", nil)
	writeScreen("reorder_initial.json", reorderInit.Screen)
	runAction(reorderInit.Instance, "move-pack-up", "move", map[string]string{"row": "pack", "moveBefore": "plan"})
	reorderAfter := openScreen("/lists/reorder", nil)
	writeScreen("reorder_after_pack_up.json", reorderAfter.Screen)

	// Compile unmodified render/android/SectionedLists.java and render/android/JSON.java against minimal Android stubs.
	sources := map[string]string{}
	for _, name := range []string{"SectionedLists.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidSectionedListFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	sources["AndroidSectionedListFixture.java"] = string(fixture)
	for name, stub := range androidSectionedListStubs {
		sources[name] = stub
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, content := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile SectionedLists JVM fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"sections", "reorder", "outside-focus", "refused-keyboard-focus"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidSectionedListFixture", dataDir, scenario).CombinedOutput(); err != nil {
				t.Fatalf("run SectionedLists JVM fixture: %v\n%s", err, output)
			}
		})
	}
	if t.Failed() {
		return
	}

	// Round-trip the exact reorder payloads emitted by Java back into a fresh Gallery runtime.
	emittedRaw, err := os.ReadFile(filepath.Join(dataDir, "emitted_reorders.json"))
	if err != nil {
		t.Fatal(err)
	}
	var emitted []struct {
		Action string            `json:"action"`
		Values map[string]string `json:"values"`
	}
	if err := json.Unmarshal(emittedRaw, &emitted); err != nil {
		t.Fatalf("decode emitted reorders: %v\n%s", err, emittedRaw)
	}
	if len(emitted) != 2 {
		t.Fatalf("emitted reorders = %+v, want 2", emitted)
	}
	wantOrders := [][]string{
		{"pack", "plan", "meet", "archived"},
		{"pack", "plan", "meet", "archived"},
	}
	for i, move := range emitted {
		freshApp, err := gallery.New()
		if err != nil {
			t.Fatal(err)
		}
		freshRT, err := nativeui.NewRuntime(freshApp, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		h := freshRT.Handle(t.Context(), androidHello)
		if h.Error != nil {
			t.Fatalf("fresh hello: %+v", h.Error)
		}
		opened := freshRT.Handle(t.Context(), nativeui.Command{
			Kind: "open", Version: nativeui.ProtocolVersion, Connection: h.Connection, Route: "/lists/reorder",
		})
		if opened.Error != nil {
			t.Fatalf("fresh open: %+v", opened.Error)
		}
		cmd := nativeui.Command{
			Kind: "action", Version: nativeui.ProtocolVersion, Connection: h.Connection,
			Instance: opened.Instance, Revision: 1, RequestID: "java-reorder", Action: move.Action, Values: move.Values,
		}
		if reply := freshRT.Handle(t.Context(), cmd); reply.Error != nil {
			t.Fatalf("move %d (%+v) rejected by Gallery runtime: %+v", i, move, reply.Error)
		}
		cmd.Kind = "complete"
		done := freshRT.Handle(t.Context(), cmd)
		if done.Error != nil || done.Response == nil || !strings.HasPrefix(done.Response.Announcement, "Moved ") {
			t.Fatalf("move %d complete: %+v", i, done)
		}
		reopened := freshRT.Handle(t.Context(), nativeui.Command{
			Kind: "open", Version: nativeui.ProtocolVersion, Connection: h.Connection, Route: "/lists/reorder",
		})
		var ids []string
		for _, row := range reopened.Screen.List.Rows {
			ids = append(ids, row.ID)
		}
		if !slices.Equal(ids, wantOrders[i]) {
			t.Fatalf("move %d order = %v, want %v", i, ids, wantOrders[i])
		}
	}
}

var androidSectionedListStubs = map[string]string{
	"Build.java": `package android.os;
public class Build {
    public static class VERSION {
        public static int SDK_INT = 34;
    }
}`,
	"ViewParent.java": `package android.view;
public interface ViewParent {
    ViewParent getParent();
}`,
	"Bundle.java": `package android.os;
public class Bundle {}`,
	"AccessibilityNodeInfo.java": `package android.view.accessibility;
public class AccessibilityNodeInfo {
    public static final int ACTION_ACCESSIBILITY_FOCUS = 64;
    public static final int ACTION_CLICK = 16;
}`,
	"View.java": `package android.view;
import android.os.Build;
import android.os.Bundle;
import android.view.accessibility.AccessibilityNodeInfo;
public class View {
    public interface OnClickListener {
        void onClick(View v);
    }
    protected ViewParent parent;
    private Object tag;
    private CharSequence contentDescription;
    private boolean enabled = true;
    private boolean focusable = true;
    private boolean focused;
    private boolean refuseInputFocus;
    private boolean accessibilityFocused;
    private boolean accessibilityHeading;
    private OnClickListener clickListener;

    public ViewParent getParent() { return parent; }
    public void setTag(Object tag) { this.tag = tag; }
    public Object getTag() { return tag; }
    public void setContentDescription(CharSequence desc) { this.contentDescription = desc; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setEnabled(boolean enabled) {
        this.enabled = enabled;
        if (!enabled) this.focused = false;
    }
    public boolean isEnabled() { return enabled; }
    public void setFocusable(boolean focusable) {
        this.focusable = focusable;
        if (!focusable) this.focused = false;
    }
    public boolean isFocusable() { return focusable; }
    public void setAccessibilityHeading(boolean heading) {
        if (Build.VERSION.SDK_INT < 28) throw new NoSuchMethodError("setAccessibilityHeading requires API 28");
        this.accessibilityHeading = heading;
    }
    public boolean isAccessibilityHeading() { return accessibilityHeading; }
    public void setOnClickListener(OnClickListener listener) { this.clickListener = listener; }
    public boolean performClick() {
        if (!enabled || clickListener == null) return false;
        clickListener.onClick(this);
        return true;
    }
    public void fireClickUnchecked() {
        if (clickListener != null) clickListener.onClick(this);
    }
    protected void clearFocusTree() { this.focused = false; }
    protected void clearAccessibilityFocusTree() { this.accessibilityFocused = false; }
    public View getRootView() {
        View current = this;
        while (current.parent instanceof View) current = (View) current.parent;
        return current;
    }
    public boolean hasWindowFocus() { return true; }
    public void refuseInputFocus() { refuseInputFocus = true; }
    public boolean requestFocus() {
        if (!enabled || !focusable || refuseInputFocus) return false;
        getRootView().clearFocusTree();
        this.focused = true;
        return true;
    }
    public boolean isFocused() { return focused; }
    public View findFocus() { return focused ? this : null; }
    public boolean isAccessibilityFocused() { return accessibilityFocused; }
    public boolean performAccessibilityAction(int action, Bundle arguments) {
        if (action == AccessibilityNodeInfo.ACTION_CLICK) return performClick();
        if (action != AccessibilityNodeInfo.ACTION_ACCESSIBILITY_FOCUS || parent == null || accessibilityFocused) return false;
        getRootView().clearAccessibilityFocusTree();
        accessibilityFocused = true;
        return true;
    }
}`,
	"ViewGroup.java": `package android.view;
import java.util.ArrayList;
import java.util.List;
public class ViewGroup extends View implements ViewParent {
    protected final List<View> children = new ArrayList<>();
    public void addView(View child) {
        child.parent = this;
        children.add(child);
    }
    public void removeAllViews() {
        for (View child : children) {
            child.clearFocusTree();
            child.clearAccessibilityFocusTree();
            child.parent = null;
        }
        children.clear();
    }
    public int getChildCount() { return children.size(); }
    public View getChildAt(int index) { return children.get(index); }
    @Override protected void clearFocusTree() {
        super.clearFocusTree();
        for (View child : children) child.clearFocusTree();
    }
    @Override protected void clearAccessibilityFocusTree() {
        super.clearAccessibilityFocusTree();
        for (View child : children) child.clearAccessibilityFocusTree();
    }
    @Override public View findFocus() {
        if (isFocused()) return this;
        for (View child : children) {
            View found = child.findFocus();
            if (found != null) return found;
        }
        return null;
    }
}`,
	"LinearLayout.java": `package android.widget;
import android.view.ViewGroup;
public class LinearLayout extends ViewGroup {}`,
	"TextView.java": `package android.widget;
import android.view.View;
public class TextView extends View {
    private String text = "";
    public void setText(CharSequence text) { this.text = text == null ? "" : text.toString(); }
    public String getText() { return text; }
}`,
	"Button.java": `package android.widget;
public class Button extends TextView {}`,
	"CompoundButton.java": `package android.widget;
public class CompoundButton extends Button {
    public interface OnCheckedChangeListener {
        void onCheckedChanged(CompoundButton buttonView, boolean isChecked);
    }
    private boolean checked;
    private OnCheckedChangeListener listener;
    public void setChecked(boolean checked) {
        if (this.checked == checked) return;
        this.checked = checked;
        if (listener != null) listener.onCheckedChanged(this, checked);
    }
    public boolean isChecked() { return checked; }
    public void setOnCheckedChangeListener(OnCheckedChangeListener listener) { this.listener = listener; }
}`,
	"CheckBox.java": `package android.widget;
public class CheckBox extends CompoundButton {}`,
	"JSONParser.java": `package org.json;
import java.util.*;
final class JSONParser {
    private final String input;
    private int pos;
    JSONParser(String input) { this.input = input == null ? "" : input; }
    Object parseValue() {
        skipWhitespace();
        if (pos >= input.length()) throw new IllegalArgumentException("unexpected end of JSON");
        char c = input.charAt(pos);
        if (c == '{') return parseObject();
        if (c == '[') return parseArray();
        if (c == '"') return parseString();
        if (c == 't') { expect("true"); return Boolean.TRUE; }
        if (c == 'f') { expect("false"); return Boolean.FALSE; }
        if (c == 'n') { expect("null"); return null; }
        return parseNumber();
    }
    JSONObject parseObject() {
        expectChar('{');
        JSONObject obj = new JSONObject();
        skipWhitespace();
        if (peek('}')) { pos++; return obj; }
        for (;;) {
            skipWhitespace();
            String key = parseString();
            skipWhitespace();
            expectChar(':');
            obj.put(key, parseValue());
            skipWhitespace();
            if (peek('}')) { pos++; return obj; }
            expectChar(',');
        }
    }
    JSONArray parseArray() {
        expectChar('[');
        JSONArray arr = new JSONArray();
        skipWhitespace();
        if (peek(']')) { pos++; return arr; }
        for (;;) {
            arr.put(parseValue());
            skipWhitespace();
            if (peek(']')) { pos++; return arr; }
            expectChar(',');
        }
    }
    String parseString() {
        expectChar('"');
        StringBuilder sb = new StringBuilder();
        while (pos < input.length()) {
            char c = input.charAt(pos++);
            if (c == '"') return sb.toString();
            if (c == '\\') {
                char esc = input.charAt(pos++);
                switch (esc) {
                    case '"': case '\\': case '/': sb.append(esc); break;
                    case 'b': sb.append('\b'); break;
                    case 'f': sb.append('\f'); break;
                    case 'n': sb.append('\n'); break;
                    case 'r': sb.append('\r'); break;
                    case 't': sb.append('\t'); break;
                    case 'u':
                        sb.append((char) Integer.parseInt(input.substring(pos, pos + 4), 16));
                        pos += 4;
                        break;
                    default: throw new IllegalArgumentException("bad escape: " + esc);
                }
            } else {
                sb.append(c);
            }
        }
        throw new IllegalArgumentException("unterminated string");
    }
    Number parseNumber() {
        int start = pos;
        while (pos < input.length()) {
            char c = input.charAt(pos);
            if ((c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E') pos++;
            else break;
        }
        String raw = input.substring(start, pos);
        if (raw.contains(".") || raw.contains("e") || raw.contains("E")) return Double.parseDouble(raw);
        return Long.parseLong(raw);
    }
    void skipWhitespace() {
        while (pos < input.length() && Character.isWhitespace(input.charAt(pos))) pos++;
    }
    boolean peek(char c) { return pos < input.length() && input.charAt(pos) == c; }
    void expectChar(char c) {
        if (!peek(c)) throw new IllegalArgumentException("expected " + c + " at " + pos);
        pos++;
    }
    void expect(String literal) {
        if (!input.startsWith(literal, pos)) throw new IllegalArgumentException("expected " + literal);
        pos += literal.length();
    }
    static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default: sb.append(c); break;
            }
        }
        return sb.append('"').toString();
    }
    static String stringify(Object value) {
        if (value == null) return "null";
        if (value instanceof String) return quote((String) value);
        if (value instanceof Boolean || value instanceof Number) return value.toString();
        return value.toString();
    }
}`,
	"JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<String, ?> map) { if (map != null) fields.putAll(map); }
    public JSONObject(String json) {
        JSONObject parsed = (JSONObject) new JSONParser(json).parseValue();
        fields.putAll(parsed.fields);
    }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v == null ? fallback : v.toString();
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public int optInt(String key, int fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).intValue() : fallback;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String key) {
        Object v = fields.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(JSONParser.quote(e.getKey())).append(':').append(JSONParser.stringify(e.getValue()));
        }
        return sb.append('}').toString();
    }
}`,
	"JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(String json) {
        JSONArray parsed = (JSONArray) new JSONParser(json).parseValue();
        items.addAll(parsed.items);
    }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public String optString(int index) {
        if (index < 0 || index >= items.size() || items.get(index) == null) return "";
        return items.get(index).toString();
    }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object v = items.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONParser.stringify(items.get(i)));
        }
        return sb.append(']').toString();
    }
}`,
}
