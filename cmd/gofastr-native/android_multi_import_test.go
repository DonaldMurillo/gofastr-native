package main

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidMultiImportBehavior(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	dir := t.TempDir()
	files := map[string]string{}
	for _, name := range []string{"MultiImport.java", "FolderImport.java", "StreamFiles.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join("dev", "gofastr", "nativeui", name)] = string(raw)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidMultiImportFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	rawServices, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	services := string(rawServices)
	lifecycle := androidJavaSection(t, services, "    void resume(){", "    void stopped(){")
	lost := androidJavaSection(t, services, "    void foregroundScreenLost()", "    void save(")
	dispatch := androidJavaSection(t, services, "    void activityResult(", "        if(code!=activityCode")
	fixtureSource := strings.Replace(string(fixture), "        // SERVICES_LIFECYCLE", lifecycle+lost+dispatch+"    }", 1)
	files[filepath.Join("dev", "gofastr", "nativeui", "AndroidMultiImportFixture.java")] = fixtureSource
	folder, err := os.ReadFile(filepath.Join("testdata", "AndroidFolderImportFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	files[filepath.Join("dev", "gofastr", "nativeui", "AndroidFolderImportFixture.java")] = string(folder)
	for rel, src := range androidMultiImportStubs() {
		files[filepath.FromSlash(rel)] = src
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for rel, src := range files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android multi-import fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"existing", "picker-resume", "truncated-file", "folder"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidMultiImportFixture", scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android multi-import fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidMultiImportLegacyHelloDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AndroidMultiImportHelloDowngrade", `
import java.util.*;

class AndroidMultiImportHelloDowngrade {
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

    final String rejectMode;
    int calls;
    AndroidMultiImportHelloDowngrade(String rejectMode) { this.rejectMode = rejectMode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        JSONObject caps = hello.getJSONObject("capabilities");
        JSONObject ops = hello.optJSONObject("operations");
        if ("invalid-command".equals(rejectMode) && ops != null) {
            throw new Exception("nativeui: invalid command");
        }
        if ("lifecycle".equals(rejectMode) && caps.has("lifecycle/v1")) {
            return error("nativeui: invalid capability \"lifecycle/v1\"");
        }
        if (ops != null && ops.has("files/v1")) {
            @SuppressWarnings("unchecked")
            List<String> fileOps = (List<String>) ops.get("files/v1");
            if (fileOps.contains("folder-import") && "no-folder".equals(rejectMode)) {
                return error("nativeui: invalid operation for capability \"files/v1\"");
            }
            if (fileOps.contains("multi-import")) {
                if ("invalid-operation".equals(rejectMode)) {
                    return error("nativeui: invalid operation for capability \"files/v1\"");
                }
                if ("invalid-operations".equals(rejectMode)) {
                    return error("nativeui: invalid operations for capability \"files/v1\"");
                }
                if ("requires-stream".equals(rejectMode)) {
                    return error("nativeui: multi-file import requires streamed files");
                }
            }
        }
        return hello;
    }

    static JSONObject error(String message) {
        return JSON.object("error", JSON.object("message", message));
    }

    void verify(int wantCalls, List<String> wantFileOps) throws Exception {
        verify(wantCalls, List.of("stream", "multi-import"), wantFileOps);
    }

    void verify(int wantCalls, List<String> offered, List<String> wantFileOps) throws Exception {
        JSONObject accepted = connect(
                Map.of("files/v1", "available", "lifecycle/v1", "available", "deviceinfo/v1", "available"),
                Map.of("files/v1", offered,
                        "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        if (calls != wantCalls) {
            throw new AssertionError(rejectMode + ": calls=" + calls + ", want " + wantCalls);
        }
        JSONObject ops = accepted.optJSONObject("operations");
        Object gotFileOps = ops == null ? null : ops.get("files/v1");
        if (!Objects.equals(gotFileOps, wantFileOps)) {
            throw new AssertionError(rejectMode + ": files/v1=" + gotFileOps + ", want " + wantFileOps);
        }
    }

    public static void main(String[] args) throws Exception {
        new AndroidMultiImportHelloDowngrade("modern").verify(1, List.of("stream", "multi-import"));
        new AndroidMultiImportHelloDowngrade("invalid-operation").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade("invalid-operations").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade("requires-stream").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade("lifecycle").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade("invalid-command").verify(2, null);
        List<String> combined = List.of("stream", "scan-document", "bookmarks", "multi-import");
        List<String> folder = List.of("stream", "scan-document", "bookmarks", "multi-import", "folder-import");
        new AndroidMultiImportHelloDowngrade("modern").verify(1, folder, folder);
        new AndroidMultiImportHelloDowngrade("no-folder").verify(2, folder, combined);
        new AndroidMultiImportHelloDowngrade("lifecycle").verify(2, folder, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade("modern").verify(1, combined, combined);
        new AndroidMultiImportHelloDowngrade("lifecycle").verify(2, combined, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade("invalid-operation").verify(3, combined, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade("requires-stream").verify(2, combined, List.of("stream", "scan-document", "bookmarks"));
    }
`+connect+"\n}")
}

func TestAndroidMultiImportWiringAndManifest(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`if (services.supportsMultiImport()) fileOps.add(MultiImport.OPERATION);`,
		`operations.put("files/v1", fileOps);`,
		`if (!foreground && files != null && (files.has("multiPick") || files.has("folderPick")))`,
		`services.resume();`,
		`services.pause();`,
		`services.activityResult(requestCode,resultCode,data);`,
		`current == owner && !current.retired`,
		`services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`,
		`services.fileSettled(id)`,
	} {
		if !bytes.Contains(activity, []byte(want)) {
			t.Errorf("GofastrActivity.java is missing %q", want)
		}
	}

	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`boolean supportsMultiImport() { return fileBridge != null && MultiImport.available(host); }`,
		`void fileSettled(String id) { multiImport.settled(id); }`,
		`return host.ownsForegroundFileTask(owner);`,
		`multiImport.start(id, request.optJSONObject("multiPick"), admittedAction && foreground, owner, taskCallback(this::finish));`,
		`if(multiImport.cancelCopy())return true;`,
		`multiImport.resume();`,
		`multiImport.pause();`,
		`multiImport.ownerLost(owner);`,
		`multiImport.dispose();`,
		`multiImport.onActivityResult(status, data);`,
		`boolean supportsFolderImport() { return fileBridge != null && FolderImport.available(host); }`,
		`multiImport.startFolder(id, request.optJSONObject("folderPick"), admittedAction && foreground, owner, taskCallback(this::finish));`,
	} {
		if !bytes.Contains(services, []byte(want)) {
			t.Errorf("Services.java is missing %q", want)
		}
	}

	a := nativeApp(t).forAndroid(34)
	hostActivity, err := render("templates/android/NativeActivity.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(hostActivity, []byte(`public void finishMultiImport(String id) throws Exception { Streambind.finishMultiImport(id); }`)) {
		t.Errorf("NativeActivity.java.tmpl is missing finishMultiImport wiring")
	}

	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			app := nativeApp(t).forAndroid(34)
			app.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", app)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" manifest", manifest)
			var parsed struct {
				Queries []struct {
					Action struct {
						Name string `xml:"name,attr"`
					} `xml:"action"`
					Category struct {
						Name string `xml:"name,attr"`
					} `xml:"category"`
					Data struct {
						MimeType string `xml:"mimeType,attr"`
					} `xml:"data"`
				} `xml:"queries>intent"`
			}
			if err := xml.Unmarshal(manifest, &parsed); err != nil {
				t.Fatal(err)
			}
			found, trees := 0, 0
			for _, q := range parsed.Queries {
				if q.Action.Name == "android.intent.action.OPEN_DOCUMENT_TREE" {
					trees++
				}
				if q.Action.Name == "android.intent.action.OPEN_DOCUMENT" {
					found++
					if q.Category.Name != "android.intent.category.OPENABLE" || q.Data.MimeType != "*/*" {
						t.Errorf("unexpected OPEN_DOCUMENT query: %+v", q)
					}
				}
			}
			if (renderer == "native" && trees != 1) || (renderer == "webview" && trees != 0) {
				t.Errorf("OPEN_DOCUMENT_TREE query count = %d for %s", trees, renderer)
			}
			if (renderer == "native" && found != 1) || (renderer == "webview" && found != 0) {
				t.Errorf("OPEN_DOCUMENT query count = %d for %s", found, renderer)
			}
			for _, forbidden := range []string{"READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE", "QUERY_ALL_PACKAGES"} {
				if bytes.Contains(manifest, []byte(forbidden)) {
					t.Errorf("manifest contains forbidden permission %s", forbidden)
				}
			}
		})
	}
}

func androidMultiImportStubs() map[string]string {
	return map[string]string{
		"android/app/Activity.java": `package android.app;
public class Activity {
    public static final int RESULT_OK = -1;
    public static final int RESULT_CANCELED = 0;
}`,
		"android/content/ActivityNotFoundException.java": `package android.content;
public class ActivityNotFoundException extends RuntimeException {}`,
		"android/content/ComponentName.java": `package android.content;
public class ComponentName {}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
public class PackageManager {
    public final boolean canOpenDocument;
    public PackageManager(boolean canOpenDocument) { this.canOpenDocument = canOpenDocument; }
}`,
		"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager;
public class Context {
    private final PackageManager pm;
    public Context(PackageManager pm) { this.pm = pm; }
    public PackageManager getPackageManager() { return pm; }
}`,
		"android/net/Uri.java": `package android.net;
import java.util.Objects;
public class Uri {
    private final String scheme;
    private final String path;
    public Uri(String scheme, String path) { this.scheme = scheme; this.path = path; }
    public static Uri content(String path) { return new Uri("content", path); }
    public String getScheme() { return scheme; }
    @Override public boolean equals(Object o) {
        if (!(o instanceof Uri)) return false;
        Uri other = (Uri) o;
        return Objects.equals(scheme, other.scheme) && Objects.equals(path, other.path);
    }
    @Override public int hashCode() { return Objects.hash(scheme, path); }
    @Override public String toString() { return scheme + "://" + path; }
}`,
		"android/content/ClipData.java": `package android.content;
import android.net.Uri;
import java.util.Arrays;
import java.util.List;
public class ClipData {
    public static class Item {
        private final Uri uri;
        public Item(Uri uri) { this.uri = uri; }
        public Uri getUri() { return uri; }
    }
    private final List<Item> items;
    public ClipData(Item... items) { this.items = Arrays.asList(items); }
    public int getItemCount() { return items.size(); }
    public Item getItemAt(int index) { return items.get(index); }
}`,
		"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.util.*;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT_TREE = "android.intent.action.OPEN_DOCUMENT_TREE";
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT";
    public static final String CATEGORY_OPENABLE = "android.intent.category.OPENABLE";
    public static final String EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE";
    public static final String EXTRA_TITLE = "android.intent.extra.TITLE";
    public static final String EXTRA_MIME_TYPES = "android.intent.extra.MIME_TYPES";
    public final String action;
    public final Set<String> categories = new LinkedHashSet<>();
    public final Map<String, Object> extras = new LinkedHashMap<>();
    public String type;
    public ClipData clipData;
    public Uri data;
    public Intent(String action) { this.action = action; }
    public Intent addCategory(String category) { categories.add(category); return this; }
    public Intent setType(String type) { this.type = type; return this; }
    public Intent putExtra(String key, boolean value) { extras.put(key, value); return this; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public Intent putExtra(String key, String[] value) { extras.put(key, value); return this; }
    public ClipData getClipData() { return clipData; }
    public Uri getData() { return data; }
    public ComponentName resolveActivity(PackageManager pm) {
        if (pm != null && pm.canOpenDocument && ACTION_OPEN_DOCUMENT_TREE.equals(action)) return new ComponentName();
        if (pm != null && pm.canOpenDocument && ACTION_OPEN_DOCUMENT.equals(action) && categories.contains(CATEGORY_OPENABLE)) {
            return new ComponentName();
        }
        return null;
    }
    public static Intent withClipData(Uri... uris) {
        Intent intent = new Intent(ACTION_OPEN_DOCUMENT);
        ClipData.Item[] items = new ClipData.Item[uris.length];
        for (int i = 0; i < uris.length; i++) items[i] = new ClipData.Item(uris[i]);
        intent.clipData = new ClipData(items);
        return intent;
    }
    public static Intent withData(Uri uri) {
        Intent intent = new Intent(ACTION_OPEN_DOCUMENT);
        intent.data = uri;
        return intent;
    }
    public static String normalizeMimeType(String type) {
        if (type == null) return null;
        String trimmed = type.trim().toLowerCase(Locale.ROOT);
        int semi = trimmed.indexOf(';');
        if (semi >= 0) trimmed = trimmed.substring(0, semi).trim();
        return trimmed.isEmpty() ? null : trimmed;
    }
}`,
		"android/os/CancellationSignal.java": `package android.os;
public class CancellationSignal {
    private volatile boolean canceled;
    public void cancel() { canceled = true; }
    public boolean isCanceled() { return canceled; }
}`,
		"android/os/OperationCanceledException.java": `package android.os;
public class OperationCanceledException extends RuntimeException {}`,
		"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*;
public class ParcelFileDescriptor implements Closeable {
    public static class AutoCloseOutputStream extends OutputStream {
        public AutoCloseOutputStream(ParcelFileDescriptor pfd) {}
        @Override public void write(int b) {}
        @Override public void write(byte[] b, int off, int len) {}
    }
    public void checkError() throws IOException {}
    public void closeWithError(String msg) throws IOException {}
    @Override public void close() throws IOException {}
}`,
		"android/content/res/AssetFileDescriptor.java": `package android.content.res;
import android.os.ParcelFileDescriptor;
import java.io.*;
public class AssetFileDescriptor implements Closeable {
    public static final long UNKNOWN_LENGTH = -1L;
    private final long declaredLength;
    private final InputStream stream;
    private final ParcelFileDescriptor descriptor;
    public AssetFileDescriptor(long declaredLength, InputStream stream, ParcelFileDescriptor descriptor) {
        this.declaredLength = declaredLength;
        this.stream = stream;
        this.descriptor = descriptor;
    }
    public long getDeclaredLength() { return declaredLength; }
    public InputStream createInputStream() throws IOException { return stream; }
    public ParcelFileDescriptor getParcelFileDescriptor() { return descriptor; }
    @Override public void close() throws IOException {
        if (descriptor != null) descriptor.close();
    }
}`,
		"android/database/Cursor.java": `package android.database;
import android.provider.OpenableColumns;
import java.io.Closeable;
public class Cursor implements Closeable {
    private final String displayName;
    private final long size;
    public Cursor(String displayName, long size) { this.displayName = displayName; this.size = size; }
    public android.os.Bundle getExtras() { return new android.os.Bundle(); }
    public int getCount() { return 1; }
    public boolean moveToNext() { return false; }
    public int getInt(int column) { return (int)getLong(column); }
    public int getColumnIndexOrThrow(String name) {
        int column = getColumnIndex(name);
        if (column < 0) throw new IllegalArgumentException(name);
        return column;
    }
    public boolean moveToFirst() { return true; }
    public int getColumnIndex(String name) {
        if (OpenableColumns.DISPLAY_NAME.equals(name)) return 0;
        if (OpenableColumns.SIZE.equals(name)) return 1;
        return -1;
    }
    public boolean isNull(int column) {
        if (column == 0) return displayName == null;
        if (column == 1) return size < 0;
        return true;
    }
    public String getString(int column) { return column == 0 ? displayName : null; }
    public long getLong(int column) { return column == 1 ? size : -1L; }
    @Override public void close() {}
}`,
		"android/icu/lang/UCharacter.java": `package android.icu.lang;
public final class UCharacter {
    public static int foldCase(int codePoint, boolean defaultMapping) {
        if (!defaultMapping) throw new AssertionError("expected default fold mapping");
        // The fixture covers the default non-Turkic fold for these code points.
        if (codePoint == 0x0130 || codePoint == 0x0131) return codePoint;
        return Character.toLowerCase(Character.toUpperCase(codePoint));
    }
}`,
		"android/provider/OpenableColumns.java": `package android.provider;
public interface OpenableColumns {
    String DISPLAY_NAME = "_display_name";
    String SIZE = "_size";
}`,
		"android/os/Bundle.java": `package android.os;
public class Bundle extends java.util.HashMap<String,Object> {
    public boolean getBoolean(String key) { return Boolean.TRUE.equals(get(key)); }
}`,
		"android/provider/DocumentsContract.java": `package android.provider;
import android.content.ContentResolver;
import android.net.Uri;
public final class DocumentsContract {
    public static final String EXTRA_LOADING = "loading", EXTRA_ERROR = "error";
    public static final class Document {
        public static final String COLUMN_DOCUMENT_ID = "document_id", COLUMN_DISPLAY_NAME = "_display_name",
            COLUMN_FLAGS = "flags", COLUMN_SIZE = "_size", COLUMN_MIME_TYPE = "mime_type";
        public static final String MIME_TYPE_DIR = "vnd.android.document/directory";
        public static final int FLAG_VIRTUAL_DOCUMENT = 512, FLAG_PARTIAL = 8192;
    }
    public static boolean isTreeUri(Uri tree) { return Uri.content("tree/root").equals(tree); }
    public static String getTreeDocumentId(Uri tree) { return "root"; }
    public static Uri buildChildDocumentsUriUsingTree(Uri tree, String id) {
        if (!isTreeUri(tree)) throw new AssertionError("foreign tree");
        return Uri.content("children/" + id);
    }
    public static Uri buildDocumentUriUsingTree(Uri tree, String id) {
        if (!isTreeUri(tree)) throw new AssertionError("foreign tree");
        return Uri.content("docs/" + id);
    }
    public static boolean deleteDocument(ContentResolver resolver, Uri uri) { return false; }
}`,
		"android/content/ContentResolver.java": `package android.content;
import android.content.res.AssetFileDescriptor;
import android.database.Cursor;
import android.net.Uri;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import java.io.IOException;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String sortOrder, CancellationSignal signal) { return null; }
    public String getType(Uri uri) { return null; }
    public AssetFileDescriptor openAssetFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException { return null; }
    public ParcelFileDescriptor openFileDescriptor(Uri uri, String mode, CancellationSignal signal) throws IOException { return null; }
}`,
		"android/webkit/MimeTypeMap.java": `package android.webkit;
public class MimeTypeMap {
    private static final MimeTypeMap INSTANCE = new MimeTypeMap();
    public static MimeTypeMap getSingleton() { return INSTANCE; }
    public String getMimeTypeFromExtension(String extension) {
        if ("txt".equals(extension)) return "text/plain";
        if ("pdf".equals(extension)) return "application/pdf";
        if ("png".equals(extension)) return "image/png";
        return null;
    }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { if (values != null) items.addAll(values); }
    public int length() { return items.size(); }
    public String optString(int index) {
        if (index < 0 || index >= items.size()) return "";
        Object v = items.get(index);
        return v == null ? "" : v.toString();
    }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> map) {
        for (Map.Entry<?, ?> e : map.entrySet()) fields.put(String.valueOf(e.getKey()), e.getValue());
    }
    public JSONObject(String json) {}
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public String optString(String key) {
        Object v = fields.get(key);
        return v == null ? "" : v.toString();
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public int optInt(String key, int fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).intValue() : fallback;
    }
    public long optLong(String key, long fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).longValue() : fallback;
    }
    public JSONArray optJSONArray(String key) {
        Object v = fields.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() { return fields.toString(); }
}`,
	}
}
