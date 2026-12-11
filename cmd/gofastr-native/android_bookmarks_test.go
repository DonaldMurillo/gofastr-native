package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidBookmarksWiringAndManifest(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`if (services.supportsFileStreams()) {`,
		`services.supportsDocumentBookmarks()`,
		`fileOps.add(DocumentBookmarks.OPERATION);`,
		`boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`,
		`services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`,
	} {
		if !bytes.Contains(activity, []byte(want)) {
			t.Errorf("GofastrActivity.java is missing bookmark wiring %q", want)
		}
	}
	for _, want := range []string{
		`private final DocumentBookmarks bookmarks;`,
		`boolean supportsDocumentBookmarks() { return fileBridge != null && DocumentBookmarks.available(host); }`,
		`if (DocumentBookmarks.handles(request)) {`,
		`bookmarks.perform(id, request, admittedAction && foreground, owner, taskCallback(this::finish));`,
		`bookmarks.pause();`,
		`bookmarks.ownerLost(owner);`,
		`bookmarks.dispose();`,
		`if(bookmarks.activityResult(code,status,data))return;`,
	} {
		if !bytes.Contains(services, []byte(want)) {
			t.Errorf("Services.java is missing bookmark wiring %q", want)
		}
	}
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			for _, forbidden := range []string{"READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE"} {
				if bytes.Contains(manifest, []byte(forbidden)) {
					t.Errorf("manifest requests broad storage permission %s", forbidden)
				}
			}
			_, afterQueries, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(afterQueries, []byte("</queries>"))
			hasOpenDoc := bytes.Contains(queries, []byte(`android.intent.action.OPEN_DOCUMENT`))
			if hasOpenDoc != (renderer == "native") {
				t.Errorf("OPEN_DOCUMENT query present = %t, want %t", hasOpenDoc, renderer == "native")
			}
		})
	}
}

func TestAndroidBookmarksHelloLegacyDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "BookmarkHelloChecks", `
import java.util.*;

class BookmarkHelloChecks {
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

    final int mode;
    int calls;
    BookmarkHelloChecks(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        JSONObject ops = hello.optJSONObject("operations");
        if (mode == 1 && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        if (mode == 2 && ops != null) {
            Object filesOps = ops.get("files/v1");
            if (filesOps instanceof List && ((List<?>) filesOps).contains("bookmarks")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"files/v1\""));
            }
        }
        return hello;
    }

    void verify(int expectedCalls, List<String> expectedFilesOps) throws Exception {
        JSONObject accepted = connect(
                Map.of("files/v1", "available", "lifecycle/v1", "available", "deviceinfo/v1", "available"),
                Map.of("files/v1", List.of("stream", "bookmarks"), "deviceinfo/v1", List.of("info", "battery")));
        JSONObject ops = accepted.optJSONObject("operations");
        Object got = ops == null ? null : ops.get("files/v1");
        if (calls != expectedCalls || !Objects.equals(got, expectedFilesOps)) {
            throw new AssertionError("mode=" + mode + " calls=" + calls + " got=" + got);
        }
    }

    public static void main(String[] args) throws Exception {
        new BookmarkHelloChecks(3).verify(1, List.of("stream", "bookmarks"));
        new BookmarkHelloChecks(2).verify(2, List.of("stream"));
        new BookmarkHelloChecks(1).verify(2, List.of("stream"));
        new BookmarkHelloChecks(0).verify(2, null);
    }
    `+connect+"\n}")
}

func TestAndroidBookmarksSAFBehavior(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidBookmarksFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	docBookmarks, err := renderandroid.Sources.ReadFile("DocumentBookmarks.java")
	if err != nil {
		t.Fatal(err)
	}
	jsonHelper, err := renderandroid.Sources.ReadFile("JSON.java")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	work := t.TempDir()
	sources := map[string]string{
		"DocumentBookmarks.java":       string(docBookmarks),
		"JSON.java":                    string(jsonHelper),
		"AndroidBookmarksFixture.java": string(fixture),
		"StreamFiles.java": `package dev.gofastr.nativeui;
public final class StreamFiles {
    public interface Bridge {
        int chunkSize();
        void beginImport(String id, String directory, String name, String mediaType) throws Exception;
        void writeImport(String id, byte[] bytes, int count) throws Exception;
        void finishImport(String id) throws Exception;
        int readExport(String id, byte[] bytes) throws Exception;
        void cancel(String id);
        void release(String id);
    }
}`,
		"Context.java": `package android.content;
import android.content.pm.PackageManager;
import java.io.File;
public class Context {
    public final File filesDir;
    public final File cacheDir;
    public boolean openDocumentAvailable;
    protected final ContentResolver resolver = new ContentResolver();
    protected final PackageManager pm = new PackageManager(this);
    public Context(File base) {
        this.filesDir = new File(base, "files");
        this.cacheDir = new File(base, "cache");
        this.filesDir.mkdirs();
        this.cacheDir.mkdirs();
    }
    public File getFilesDir() { return filesDir; }
    public File getCacheDir() { return cacheDir; }
    public ContentResolver getContentResolver() { return resolver; }
    public PackageManager getPackageManager() { return pm; }
}`,
		"Activity.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import java.io.File;
public class Activity extends Context {
    public static final int RESULT_OK = -1;
    public static final int RESULT_CANCELED = 0;
    public int launches;
    public int lastRequestCode;
    public Intent lastIntent;
    public RuntimeException startException;
    public java.util.concurrent.Executor ui = Runnable::run;
    public Activity(File base) { super(base); }
    public void runOnUiThread(Runnable task) { ui.execute(task); }
    public void startActivityForResult(Intent intent, int requestCode) {
        if (startException != null) throw startException;
        launches++;
        lastIntent = intent;
        lastRequestCode = requestCode;
    }
}`,
		"ActivityNotFoundException.java": `package android.content;
public class ActivityNotFoundException extends RuntimeException {}`,
		"PackageManager.java": `package android.content.pm;
import android.content.Context;
public class PackageManager {
    public final Context context;
    public PackageManager(Context context) { this.context = context; }
}`,
		"Intent.java": `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT";
    public static final String CATEGORY_OPENABLE = "android.intent.category.OPENABLE";
    public static final String EXTRA_TITLE = "android.intent.extra.TITLE";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    public static final int FLAG_GRANT_PERSISTABLE_URI_PERMISSION = 64;
    public final String action;
    public final Set<String> categories = new HashSet<>();
    public final Map<String, Object> extras = new HashMap<>();
    public String type;
    public int flags;
    public Uri data;
    public Intent(String action) { this.action = action; }
    public Intent addCategory(String category) { categories.add(category); return this; }
    public Intent setType(String type) { this.type = type; return this; }
    public Intent addFlags(int value) { flags |= value; return this; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public Uri getData() { return data; }
    public Object resolveActivity(PackageManager pm) {
        if (ACTION_OPEN_DOCUMENT.equals(action) && pm != null && pm.context.openDocumentAvailable) return this;
        return null;
    }
}`,
		"Uri.java": `package android.net;
import java.util.Objects;
public class Uri {
    private final String value;
    private Uri(String value) { this.value = value; }
    public static Uri parse(String value) { return new Uri(value == null ? "" : value); }
    public String getScheme() {
        int idx = value.indexOf(':');
        return idx > 0 ? value.substring(0, idx) : null;
    }
    @Override public String toString() { return value; }
    @Override public boolean equals(Object other) { return other instanceof Uri && Objects.equals(value, ((Uri) other).value); }
    @Override public int hashCode() { return Objects.hashCode(value); }
}`,
		"UriPermission.java": `package android.content;
import android.net.Uri;
public class UriPermission {
    private final Uri uri;
    private final boolean read;
    public UriPermission(Uri uri, boolean read) { this.uri = uri; this.read = read; }
    public Uri getUri() { return uri; }
    public boolean isReadPermission() { return read; }
}`,
		"OpenableColumns.java": `package android.provider;
public final class OpenableColumns {
    public static final String DISPLAY_NAME = "_display_name";
    public static final String SIZE = "_size";
}`,
		"Cursor.java": `package android.database;
import java.io.Closeable;
public class Cursor implements Closeable {
    private final String name;
    private final long size;
    private boolean moved;
    public Cursor(String name, long size) { this.name = name; this.size = size; }
    public boolean moveToFirst() { moved = true; return true; }
    public int getColumnIndex(String column) {
        if ("_display_name".equals(column)) return 0;
        if ("_size".equals(column)) return 1;
        return -1;
    }
    public boolean isNull(int index) {
        if (index == 0) return name == null;
        if (index == 1) return size < 0;
        return true;
    }
    public String getString(int index) { return index == 0 ? name : null; }
    public long getLong(int index) { return index == 1 ? size : -1L; }
    @Override public void close() {}
}`,
		"ContentResolver.java": `package android.content;
import android.database.Cursor;
import android.net.Uri;
import java.io.ByteArrayInputStream;
import java.io.FileNotFoundException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public static final class Doc {
        public final String name, mediaType;
        public final long declaredSize;
        public final byte[] bytes;
        public Doc(String name, String mediaType, long declaredSize, byte[] bytes) {
            this.name = name; this.mediaType = mediaType; this.declaredSize = declaredSize; this.bytes = bytes;
        }
    }
    public final Map<Uri, Doc> docs = new LinkedHashMap<>();
    public final List<UriPermission> persisted = new ArrayList<>();
    public int takeCalls, releaseCalls, openCalls;
    public boolean silentDropPersist;
    public RuntimeException takeException;
    public RuntimeException releaseException;
    public Exception openException;
    public InputStream customStream;
    public Runnable queryHook = () -> {};

    public void putDocument(Uri uri, String name, String mediaType, long declaredSize, byte[] bytes) {
        docs.put(uri, new Doc(name, mediaType, declaredSize, bytes));
    }
    public void takePersistableUriPermission(Uri uri, int flags) {
        takeCalls++;
        if (takeException != null) throw takeException;
        if (silentDropPersist) return;
        for (UriPermission p : persisted) {
            if (p.getUri().equals(uri) && p.isReadPermission()) return;
        }
        persisted.add(new UriPermission(uri, (flags & Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0));
    }
    public void releasePersistableUriPermission(Uri uri, int flags) {
        releaseCalls++;
        if (releaseException != null) throw releaseException;
        persisted.removeIf(p -> p.getUri().equals(uri));
    }
    public List<UriPermission> getPersistedUriPermissions() {
        return new ArrayList<>(persisted);
    }
    public Cursor query(Uri uri, String[] projection, String sel, String[] selArgs, String sort) {
        queryHook.run();
        Doc doc = docs.get(uri);
        if (doc == null) return null;
        return new Cursor(doc.name, doc.declaredSize);
    }
    public String getType(Uri uri) {
        Doc doc = docs.get(uri);
        return doc == null ? null : doc.mediaType;
    }
    public InputStream openInputStream(Uri uri) throws FileNotFoundException {
        openCalls++;
        if (openException instanceof FileNotFoundException) throw (FileNotFoundException) openException;
        if (openException instanceof RuntimeException) throw (RuntimeException) openException;
        if (customStream != null) return customStream;
        Doc doc = docs.get(uri);
        if (doc == null) throw new FileNotFoundException("Missing " + uri);
        return new ByteArrayInputStream(doc.bytes);
    }
}`,
		"ErrnoException.java": `package android.system;
public class ErrnoException extends Exception {
    public ErrnoException(Throwable cause) { super(cause); }
}`,
		"Os.java": `package android.system;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
public final class Os {
    public static boolean rejectRename;
    public static void rename(String source, String target) throws ErrnoException {
        try {
            if (rejectRename) throw new IOException("Rename rejected");
            Files.move(Path.of(source), Path.of(target), StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException e) {
            throw new ErrnoException(e);
        }
    }
}`,
		"JSONObject.java": orgJSONObjectStub,
		"JSONArray.java":  orgJSONArrayStub,
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, src := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android bookmarks fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"existing", "owner-loss", "settlement", "expiry", "oversized-store", "failed-replacement"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidBookmarksFixture", work, scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android bookmarks fixture failed: %v\n%s", err, output)
			}
		})
	}
}

const orgJSONObjectStub = `package org.json;
import java.util.*;
public class JSONObject {
    final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> map) {
        for (Map.Entry<?, ?> e : map.entrySet()) fields.put(String.valueOf(e.getKey()), e.getValue());
    }
    public JSONObject(String json) {
        JSONObject parsed = (JSONObject) JSONParser.parse(json);
        fields.putAll(parsed.fields);
    }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v == null ? fallback : String.valueOf(v);
    }
    public long optLong(String key, long fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).longValue() : fallback;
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
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append(JSONParser.quote(e.getKey())).append(':').append(JSONParser.encode(e.getValue()));
        }
        return out.append('}').toString();
    }
}
final class JSONParser {
    private final String s;
    private int pos;
    private JSONParser(String s) { this.s = s; }
    static Object parse(String s) {
        JSONParser p = new JSONParser(s);
        Object v = p.value();
        p.ws();
        if (p.pos != p.s.length()) throw new IllegalArgumentException("trailing JSON");
        return v;
    }
    private void ws() {
        while (pos < s.length() && Character.isWhitespace(s.charAt(pos))) pos++;
    }
    private Object value() {
        ws();
        if (pos >= s.length()) throw new IllegalArgumentException("unexpected EOF");
        char c = s.charAt(pos);
        if (c == '{') return object();
        if (c == '[') return array();
        if (c == '"') return string();
        if (c == 't' && s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
        if (c == 'f' && s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
        if (c == 'n' && s.startsWith("null", pos)) { pos += 4; return null; }
        int start = pos;
        if (c == '-') pos++;
        while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
        return Long.parseLong(s.substring(start, pos));
    }
    private JSONObject object() {
        pos++; // '{'
        JSONObject obj = new JSONObject();
        ws();
        if (pos < s.length() && s.charAt(pos) == '}') { pos++; return obj; }
        for (;;) {
            ws();
            String key = string();
            ws();
            if (s.charAt(pos++) != ':') throw new IllegalArgumentException("expected ':'");
            obj.put(key, value());
            ws();
            char next = s.charAt(pos++);
            if (next == '}') return obj;
            if (next != ',') throw new IllegalArgumentException("expected ',' or '}'");
        }
    }
    private JSONArray array() {
        pos++; // '['
        JSONArray arr = new JSONArray();
        ws();
        if (pos < s.length() && s.charAt(pos) == ']') { pos++; return arr; }
        for (;;) {
            arr.put(value());
            ws();
            char next = s.charAt(pos++);
            if (next == ']') return arr;
            if (next != ',') throw new IllegalArgumentException("expected ',' or ']'");
        }
    }
    private String string() {
        if (s.charAt(pos++) != '"') throw new IllegalArgumentException("expected '\"'");
        StringBuilder out = new StringBuilder();
        while (pos < s.length()) {
            char c = s.charAt(pos++);
            if (c == '"') return out.toString();
            if (c == '\\') {
                char esc = s.charAt(pos++);
                switch (esc) {
                    case '"': case '\\': case '/': out.append(esc); break;
                    case 'n': out.append('\n'); break;
                    case 'r': out.append('\r'); break;
                    case 't': out.append('\t'); break;
                    case 'u': out.append((char) Integer.parseInt(s.substring(pos, pos + 4), 16)); pos += 4; break;
                    default: out.append(esc);
                }
            } else {
                out.append(c);
            }
        }
        throw new IllegalArgumentException("unterminated string");
    }
    static String quote(String text) {
        StringBuilder out = new StringBuilder("\"");
        for (int i = 0; i < text.length(); i++) {
            char c = text.charAt(i);
            if (c == '"' || c == '\\') out.append('\\').append(c);
            else if (c == '\n') out.append("\\n");
            else if (c == '\r') out.append("\\r");
            else if (c == '\t') out.append("\\t");
            else out.append(c);
        }
        return out.append('"').toString();
    }
    static String encode(Object value) {
        if (value == null) return "null";
        if (value instanceof String) return quote((String) value);
        if (value instanceof Number || value instanceof Boolean) return value.toString();
        return value.toString();
    }
}
`

const orgJSONArrayStub = `package org.json;
import java.util.*;
public class JSONArray {
    final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { items.addAll(values); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public String optString(int index) {
        if (index < 0 || index >= items.size()) return "";
        Object v = items.get(index);
        return v == null ? "" : String.valueOf(v);
    }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object v = items.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    @Override public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) out.append(',');
            out.append(JSONParser.encode(items.get(i)));
        }
        return out.append(']').toString();
    }
}
`
