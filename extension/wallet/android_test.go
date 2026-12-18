package wallet_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidWalletPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-d", classes,
		"WalletPolicy.java", filepath.Join("testdata", "WalletPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile WalletPolicy and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.WalletPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run WalletPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrWalletAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}

	servicesBytes, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	services := string(servicesBytes)

	// Check the renderer's lifecycle wiring in source. The JVM fixture runs
	// the extracted dispatch block and supplies its own lifecycle methods.
	for _, want := range []string{
		`boolean admitted = admittedAction && foreground && !disposed;`,
		`activeExtension.perform(host, payload, admitted, owner, completion);`,
		`if(ext!=null)ext.onPause();`,
		`if(ext!=null)ext.onStop();`,
		`if(ext!=null)ext.ownerLost(owner);`,
		`if(ext!=null)ext.dispose();`,
	} {
		if !strings.Contains(services, want) {
			t.Fatalf("Services.java missing required extension wiring %q", want)
		}
	}

	dispatchStart := `            else if(request.has("extension")) {`
	dispatchEnd := `            else if(request.has("scan")) {`
	startIdx := strings.Index(services, dispatchStart)
	endIdx := strings.Index(services, dispatchEnd)
	if startIdx < 0 || endIdx <= startIdx {
		t.Fatalf("could not locate extension dispatch block in Services.java")
	}
	dispatch := services[startIdx:endIdx]

	adapterTestBytes, err := os.ReadFile(filepath.Join("testdata", "GofastrWalletAdapterTest.java"))
	if err != nil {
		t.Fatal(err)
	}
	adapterTest := strings.Replace(string(adapterTestBytes), "            // PRODUCTION_EXTENSION_DISPATCH\n", dispatch, 1)

	dir := t.TempDir()
	stubs := map[string]string{
		"android/os/Bundle.java": `package android.os;
public class Bundle {}`,
		"android/content/Intent.java": `package android.content;
public class Intent {}`,
		"android/net/Uri.java": `package android.net;
public class Uri {}`,
		"android/view/View.java": `package android.view;
public class View {}`,
		"android/widget/TextView.java": `package android.widget;
import android.view.View;
public class TextView extends View {}`,
		"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity activity, Bundle savedInstanceState);
        void onActivityStarted(Activity activity);
        void onActivityResumed(Activity activity);
        void onActivityPaused(Activity activity);
        void onActivityStopped(Activity activity);
        void onActivitySaveInstanceState(Activity activity, Bundle outState);
        void onActivityDestroyed(Activity activity);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.add(cb); }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.remove(cb); }
    public int registeredCount() { return callbacks.size(); }
    public void dispatchPaused(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityPaused(a); }
    public void dispatchStopped(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityStopped(a); }
    public void dispatchDestroyed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityDestroyed(a); }
}`,
		"android/app/Activity.java": `package android.app;
public class Activity {
    private final Application app;
    public boolean finishing;
    public boolean destroyed;
    public Activity(Application app) { this.app = app; }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONObject.encodeValue(items.get(i)));
        }
        return sb.append(']').toString();
    }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String source) throws JSONException {
        if (source == null) throw new JSONException("null");
        Parser p = new Parser(source);
        p.skipWs();
        Map<String, Object> parsed = p.readObject();
        p.skipWs();
        if (!p.atEnd()) throw new JSONException("trailing content");
        fields.putAll(parsed);
    }
    public JSONObject put(String key, Object value) throws JSONException {
        if (key == null) throw new JSONException("null key");
        fields.put(key, value);
        return this;
    }
    public JSONObject put(String key, boolean value) throws JSONException { return put(key, Boolean.valueOf(value)); }
    public JSONObject put(String key, long value) throws JSONException { return put(key, Long.valueOf(value)); }
    public boolean has(String key) { return fields.containsKey(key); }
    public boolean isNull(String key) { return !fields.containsKey(key) || fields.get(key) == null; }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v instanceof String ? (String) v : fallback;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONObject getJSONObject(String key) throws JSONException {
        Object v = fields.get(key);
        if (!(v instanceof JSONObject)) throw new JSONException("not an object: " + key);
        return (JSONObject) v;
    }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public int length() { return fields.size(); }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(e.getKey())).append(':').append(encodeValue(e.getValue()));
        }
        return sb.append('}').toString();
    }
    static String encodeValue(Object v) {
        if (v == null) return "null";
        if (v instanceof String) return quote((String) v);
        return v.toString();
    }
    static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') sb.append('\\').append(c);
            else if (c == '\n') sb.append("\\n");
            else if (c == '\r') sb.append("\\r");
            else if (c == '\t') sb.append("\\t");
            else sb.append(c);
        }
        return sb.append('"').toString();
    }
    private static final class Parser {
        final String s;
        int pos;
        Parser(String s) { this.s = s; }
        boolean atEnd() { return pos == s.length(); }
        void skipWs() { while (pos < s.length() && " \t\n\r".indexOf(s.charAt(pos)) >= 0) pos++; }
        Map<String, Object> readObject() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '{') throw new JSONException("expected {");
            pos++;
            Map<String, Object> out = new LinkedHashMap<>();
            skipWs();
            if (pos < s.length() && s.charAt(pos) == '}') { pos++; return out; }
            while (true) {
                skipWs();
                String key = readString();
                skipWs();
                if (pos >= s.length() || s.charAt(pos) != ':') throw new JSONException("expected :");
                pos++;
                skipWs();
                out.put(key, readValue());
                skipWs();
                if (pos >= s.length()) throw new JSONException("unterminated object");
                char c = s.charAt(pos++);
                if (c == '}') return out;
                if (c != ',') throw new JSONException("expected , or }");
            }
        }
        JSONArray readArray() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '[') throw new JSONException("expected [");
            pos++;
            JSONArray out = new JSONArray();
            skipWs();
            if (pos < s.length() && s.charAt(pos) == ']') { pos++; return out; }
            while (true) {
                skipWs();
                out.put(readValue());
                skipWs();
                if (pos >= s.length()) throw new JSONException("unterminated array");
                char c = s.charAt(pos++);
                if (c == ']') return out;
                if (c != ',') throw new JSONException("expected , or ]");
            }
        }
        Object readValue() throws JSONException {
            if (pos >= s.length()) throw new JSONException("unexpected eof");
            char c = s.charAt(pos);
            if (c == '{') { JSONObject o = new JSONObject(); o.fields.putAll(readObject()); return o; }
            if (c == '[') return readArray();
            if (c == '"') return readString();
            if (s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
            if (s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
            if (s.startsWith("null", pos)) { pos += 4; return null; }
            int start = pos;
            if (c == '-') pos++;
            while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            if (pos < s.length() && s.charAt(pos) == '.') {
                pos++;
                while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
                return Double.valueOf(s.substring(start, pos));
            }
            return Long.valueOf(s.substring(start, pos));
        }
        String readString() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '"') throw new JSONException("expected string");
            pos++;
            StringBuilder sb = new StringBuilder();
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') return sb.toString();
                if (c == '\\') {
                    if (pos >= s.length()) throw new JSONException("bad escape");
                    char e = s.charAt(pos++);
                    if (e == 'n') sb.append('\n');
                    else if (e == 'r') sb.append('\r');
                    else if (e == 't') sb.append('\t');
                    else sb.append(e);
                } else {
                    sb.append(c);
                }
            }
            throw new JSONException("unterminated string");
        }
    }
}`,
		"dev/gofastr/nativeui/JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONException;
import org.json.JSONObject;
final class JSON {
    static JSONObject object(Object... fields) {
        JSONObject out = new JSONObject();
        try {
            for (int i = 0; i < fields.length; i += 2) {
                out.put((String) fields[i], fields[i + 1]);
            }
        } catch (JSONException e) {
            throw new RuntimeException(e);
        }
        return out;
    }
}`,
		"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import org.json.JSONException;
import org.json.JSONObject;
final class GofastrActivity {
    static void put(JSONObject target, String key, Object value) {
        try { target.put(key, value); } catch (JSONException e) { throw new RuntimeException(e); }
    }
}`,
		"dev/gofastr/nativeui/GofastrWalletAdapterTest.java": adapterTest,
	}

	var sources []string
	for rel, content := range stubs {
		dest := filepath.Join(dir, "src", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dest)
	}

	// Include unmodified production Extensions.java and ExtensionHost.java
	for _, name := range []string{"Extensions.java", "ExtensionHost.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dir, "src", "dev", "gofastr", "nativeui", name)
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dest)
	}

	// Include unmodified WalletPolicy.java and GofastrWallet.java directly from this package.
	sources = append(sources, "WalletPolicy.java", "GofastrWallet.java")

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile unmodified GofastrWallet.java and adapter JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrWalletAdapterTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run GofastrWalletAdapterTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidWalletSDKCompilation(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}
	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dest)
	}
	sources = append(sources, "WalletPolicy.java", "GofastrWallet.java")
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrWallet.java and WalletPolicy.java against Android SDK: %v\n%s", err, output)
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(env); v != "" {
			roots = append(roots, v)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			roots = append(roots, filepath.Join(local, "Android", "Sdk"))
		}
		roots = append(roots,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		bestAPI := 0
		bestJar := ""
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < bestAPI {
				continue
			}
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestAPI = api
				bestJar = jar
			}
		}
		if bestJar != "" {
			return bestJar
		}
	}
	return ""
}
