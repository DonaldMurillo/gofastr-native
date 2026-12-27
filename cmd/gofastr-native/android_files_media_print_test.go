package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"image"
	"image/jpeg"
	"image/png"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func androidMultiImportStubs() map[string]string {
	return androidFiles(
		androidStubs("json", "os"),
		map[string]string{
			"android/app/Activity.java":                      `package android.app; public class Activity { public static final int RESULT_OK = -1, RESULT_CANCELED = 0; }`,
			"android/content/ActivityNotFoundException.java": `package android.content; public class ActivityNotFoundException extends RuntimeException {}`,
			"android/content/ComponentName.java":             `package android.content; public class ComponentName {}`,
			"android/provider/OpenableColumns.java":          `package android.provider; public interface OpenableColumns { String DISPLAY_NAME = "_display_name", SIZE = "_size"; }`,
			"android/content/pm/PackageManager.java":         `package android.content.pm; public class PackageManager { public final boolean canOpenDocument; public PackageManager(boolean c) { canOpenDocument = c; } }`,
			"android/content/Context.java":                   `package android.content; import android.content.pm.PackageManager; public class Context { private final PackageManager pm; public Context(PackageManager p) { pm = p; } public PackageManager getPackageManager() { return pm; } }`,
			"android/net/Uri.java": `package android.net;
import java.util.Objects;
public class Uri {
    private final String scheme, path;
    public Uri(String s, String p) { scheme = s; path = p; }
    public static Uri content(String p) { return new Uri("content", p); }
    public String getScheme() { return scheme; }
    @Override public boolean equals(Object o) { return o instanceof Uri && Objects.equals(scheme, ((Uri) o).scheme) && Objects.equals(path, ((Uri) o).path); }
    @Override public int hashCode() { return Objects.hash(scheme, path); }
    @Override public String toString() { return scheme + "://" + path; }
}`,
			"android/content/ClipData.java": `package android.content;
import android.net.Uri; import java.util.*;
public class ClipData {
    public static class Item { private final Uri uri; public Item(Uri u) { uri = u; } public Uri getUri() { return uri; } }
    private final List<Item> items;
    public ClipData(Item... items) { this.items = Arrays.asList(items); }
    public int getItemCount() { return items.size(); }
    public Item getItemAt(int i) { return items.get(i); }
}`,
			"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager; import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT_TREE = "android.intent.action.OPEN_DOCUMENT_TREE",
        ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT", CATEGORY_OPENABLE = "android.intent.category.OPENABLE",
        EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE", EXTRA_TITLE = "android.intent.extra.TITLE", EXTRA_MIME_TYPES = "android.intent.extra.MIME_TYPES";
    public final String action; public final Set<String> categories = new LinkedHashSet<>(); public final Map<String, Object> extras = new LinkedHashMap<>();
    public String type; public ClipData clipData; public Uri data;
    public Intent(String a) { action = a; }
    public Intent addCategory(String c) { categories.add(c); return this; }
    public Intent setType(String t) { type = t; return this; }
    public Intent putExtra(String k, boolean v) { extras.put(k, v); return this; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; }
    public Intent putExtra(String k, String[] v) { extras.put(k, v); return this; }
    public ClipData getClipData() { return clipData; } public Uri getData() { return data; }
    public ComponentName resolveActivity(PackageManager pm) {
        if (pm != null && pm.canOpenDocument && (ACTION_OPEN_DOCUMENT_TREE.equals(action) || (ACTION_OPEN_DOCUMENT.equals(action) && categories.contains(CATEGORY_OPENABLE)))) return new ComponentName();
        return null;
    }
    public static Intent withClipData(Uri... uris) {
        Intent i = new Intent(ACTION_OPEN_DOCUMENT); ClipData.Item[] items = new ClipData.Item[uris.length];
        for (int k = 0; k < uris.length; k++) items[k] = new ClipData.Item(uris[k]); i.clipData = new ClipData(items); return i;
    }
    public static Intent withData(Uri u) { Intent i = new Intent(ACTION_OPEN_DOCUMENT); i.data = u; return i; }
    public static String normalizeMimeType(String t) {
        if (t == null) return null; String s = t.trim().toLowerCase(Locale.ROOT); int semi = s.indexOf(';');
        if (semi >= 0) s = s.substring(0, semi).trim(); return s.isEmpty() ? null : s;
    }
}`,
			"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*;
public class ParcelFileDescriptor implements Closeable {
    public static class AutoCloseOutputStream extends OutputStream {
        public AutoCloseOutputStream(ParcelFileDescriptor pfd) {}
        @Override public void write(int b) {} @Override public void write(byte[] b, int o, int l) {}
    }
    public void checkError() throws IOException {} public void closeWithError(String m) throws IOException {}
    @Override public void close() throws IOException {}
}`,
			"android/content/res/AssetFileDescriptor.java": `package android.content.res;
import android.os.ParcelFileDescriptor; import java.io.*;
public class AssetFileDescriptor implements Closeable {
    public static final long UNKNOWN_LENGTH = -1L;
    private final long len; private final InputStream stream; private final ParcelFileDescriptor fd;
    public AssetFileDescriptor(long l, InputStream s, ParcelFileDescriptor d) { len = l; stream = s; fd = d; }
    public long getDeclaredLength() { return len; }
    public InputStream createInputStream() throws IOException { return stream; }
    public ParcelFileDescriptor getParcelFileDescriptor() { return fd; }
    @Override public void close() throws IOException { if (fd != null) fd.close(); }
}`,
			"android/database/Cursor.java": `package android.database;
import android.provider.OpenableColumns; import java.io.Closeable;
public class Cursor implements Closeable {
    private final String name; private final long size;
    public Cursor(String n, long s) { name = n; size = s; }
    public android.os.Bundle getExtras() { return new android.os.Bundle(); }
    public int getCount() { return 1; } public boolean moveToNext() { return false; } public boolean moveToFirst() { return true; }
    public int getInt(int c) { return (int) getLong(c); }
    public int getColumnIndex(String n) { return OpenableColumns.DISPLAY_NAME.equals(n) ? 0 : (OpenableColumns.SIZE.equals(n) ? 1 : -1); }
    public int getColumnIndexOrThrow(String n) { int c = getColumnIndex(n); if (c < 0) throw new IllegalArgumentException(n); return c; }
    public boolean isNull(int c) { return c == 0 ? name == null : (c == 1 ? size < 0 : true); }
    public String getString(int c) { return c == 0 ? name : null; }
    public long getLong(int c) { return c == 1 ? size : -1L; }
    @Override public void close() {}
}`,
			"android/os/Bundle.java": `package android.os; public class Bundle extends java.util.HashMap<String,Object> { public boolean getBoolean(String k) { return Boolean.TRUE.equals(get(k)); } }`,
			"android/provider/DocumentsContract.java": `package android.provider;
import android.content.ContentResolver; import android.net.Uri;
public final class DocumentsContract {
    public static final String EXTRA_LOADING = "loading", EXTRA_ERROR = "error";
    public static final class Document {
        public static final String COLUMN_DOCUMENT_ID = "document_id", COLUMN_DISPLAY_NAME = "_display_name",
            COLUMN_FLAGS = "flags", COLUMN_SIZE = "_size", COLUMN_MIME_TYPE = "mime_type", MIME_TYPE_DIR = "vnd.android.document/directory";
        public static final int FLAG_VIRTUAL_DOCUMENT = 512, FLAG_PARTIAL = 8192;
    }
    public static boolean isTreeUri(Uri t) { return Uri.content("tree/root").equals(t); }
    public static String getTreeDocumentId(Uri t) { return "root"; }
    public static Uri buildChildDocumentsUriUsingTree(Uri t, String id) { if (!isTreeUri(t)) throw new AssertionError("foreign tree"); return Uri.content("children/" + id); }
    public static Uri buildDocumentUriUsingTree(Uri t, String id) { if (!isTreeUri(t)) throw new AssertionError("foreign tree"); return Uri.content("docs/" + id); }
    public static boolean deleteDocument(ContentResolver r, Uri u) { return false; }
}`,
			"android/content/ContentResolver.java": `package android.content;
import android.content.res.AssetFileDescriptor; import android.database.Cursor; import android.net.Uri; import android.os.*; import java.io.IOException;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public Cursor query(Uri u, String[] p, String s, String[] a, String o, CancellationSignal sig) { return null; }
    public String getType(Uri u) { return null; }
    public AssetFileDescriptor openAssetFileDescriptor(Uri u, String m, CancellationSignal sig) throws IOException { return null; }
    public ParcelFileDescriptor openFileDescriptor(Uri u, String m, CancellationSignal sig) throws IOException { return null; }
}`,
			"android/webkit/MimeTypeMap.java": `package android.webkit;
public class MimeTypeMap {
    private static final MimeTypeMap I = new MimeTypeMap();
    public static MimeTypeMap getSingleton() { return I; }
    public String getMimeTypeFromExtension(String e) { return "txt".equals(e) ? "text/plain" : ("pdf".equals(e) ? "application/pdf" : ("png".equals(e) ? "image/png" : null)); }
}`,
		},
	)
}

func TestAndroidMultiImportBehavior(t *testing.T) {
	t.Parallel()
	services := readAndroidSource(t, "Services.java")
	lifecycle := androidJavaSection(t, services, "    void resume(){", "    void stopped(){")
	lost := androidJavaSection(t, services, "    void foregroundScreenLost()", "    void save(")
	dispatch := androidJavaSection(t, services, "    void activityResult(", "        if(code!=activityCode")
	fixtureSource := strings.Replace(readTestdata(t, "AndroidMultiImportFixture.java"), "        // SERVICES_LIFECYCLE", lifecycle+lost+dispatch+"    }", 1)
	classes := compileAndroidJavac(t, androidFiles(
		androidMultiImportStubs(),
		androidRenderSources(t, "MultiImport.java", "FolderImport.java", "SimpleFoldTable.java", "StreamFiles.java", "JSON.java"),
		map[string]string{
			"org/json/JSONObject.java":                             strings.Replace(androidSDKStubGroups["json"]["org/json/JSONObject.java"], "@Override public String toString() {", "@Override public String toString() { return fields.toString(); }\n    private String unusedJson() {", 1),
			"dev/gofastr/nativeui/AndroidMultiImportFixture.java":  fixtureSource,
			"dev/gofastr/nativeui/AndroidFolderImportFixture.java": readTestdata(t, "AndroidFolderImportFixture.java"),
		},
	))
	for _, scenario := range []string{"existing", "picker-resume", "truncated-file", "folder"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidMultiImportFixture", scenario)
		})
	}
}

func TestAndroidMultiImportLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AndroidMultiImportHelloDowngrade", "", `
    void verify(int wc, List<String> wf) throws Exception { verify(wc, List.of("stream", "multi-import"), wf); }
    void verify(int wc, List<String> offered, List<String> wf) throws Exception {
        JSONObject acc = connect(avail("files/v1", "lifecycle/v1", "deviceinfo/v1"),
            Map.of("files/v1", offered, "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject ops = acc.optJSONObject("operations"); Object got = ops == null ? null : ops.get("files/v1");
        check(calls == wc && Objects.equals(got, wf), "calls=" + calls + " got=" + got);
    }
    public static void main(String[] args) throws Exception {
        new AndroidMultiImportHelloDowngrade().verify(1, List.of("stream", "multi-import"));
        new AndroidMultiImportHelloDowngrade().rgop("files/v1", "multi-import").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade().errOp("files/v1", "nativeui: invalid operations for capability \"files/v1\"", "multi-import").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade().errOp("files/v1", "nativeui: multi-file import requires streamed files", "multi-import").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade().rc("lifecycle/v1").verify(2, List.of("stream"));
        new AndroidMultiImportHelloDowngrade().ro().verify(2, null);
        List<String> comb = List.of("stream", "scan-document", "bookmarks", "multi-import");
        List<String> fold = List.of("stream", "scan-document", "bookmarks", "multi-import", "folder-import");
        new AndroidMultiImportHelloDowngrade().verify(1, fold, fold);
        new AndroidMultiImportHelloDowngrade().rgop("files/v1", "folder-import").verify(2, fold, comb);
        new AndroidMultiImportHelloDowngrade().rc("lifecycle/v1").verify(2, fold, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade().verify(1, comb, comb);
        new AndroidMultiImportHelloDowngrade().rc("lifecycle/v1").verify(2, comb, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade().rgop("files/v1", "multi-import").verify(3, comb, List.of("stream", "scan-document"));
        new AndroidMultiImportHelloDowngrade().errOp("files/v1", "nativeui: multi-file import requires streamed files", "multi-import").verify(2, comb, List.of("stream", "scan-document", "bookmarks"));
    }`)
}

func TestAndroidMultiImportWiringAndManifest(t *testing.T) {
	t.Parallel()
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"),
		`if (services.supportsMultiImport()) fileOps.add(MultiImport.OPERATION);`, `operations.put("files/v1", fileOps);`,
		`if (!foreground && files != null && (files.has("multiPick") || files.has("folderPick") || files.has("mediaPick")))`,
		`services.resume();`, `services.pause();`, `services.activityResult(requestCode,resultCode,data);`,
		`current == owner && !current.retired`, `services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`, `services.fileSettled(id)`)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`boolean supportsMultiImport() { return fileBridge != null && MultiImport.available(host); }`,
		`void fileSettled(String id) { multiImport.settled(id); mediaPicker.settled(id); }`, `return host.ownsForegroundFileTask(owner);`,
		`multiImport.start(id, request.optJSONObject("multiPick"), admittedAction && foreground, owner, taskCallback(this::finish));`,
		`if(multiImport.cancelCopy())return true;`, `multiImport.resume();`, `multiImport.pause();`, `multiImport.ownerLost(owner);`,
		`multiImport.dispose();`, `multiImport.onActivityResult(status, data);`,
		`boolean supportsFolderImport() { return fileBridge != null && FolderImport.available(host); }`,
		`multiImport.startFolder(id, request.optJSONObject("folderPick"), admittedAction && foreground, owner, taskCallback(this::finish));`)
	hostActivity, err := render("templates/android/NativeActivity.java.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, "NativeActivity.java.tmpl", string(hostActivity), `public void finishMultiImport(String id) throws Exception { Streambind.finishMultiImport(id); }`)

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
			want := 0
			if renderer == "native" {
				want = 1
			}
			if trees != want || found != want {
				t.Errorf("%s queries: trees=%d found=%d want=%d", renderer, trees, found, want)
			}
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE", "QUERY_ALL_PACKAGES")
		})
	}
}

func TestAndroidStreamShareHostWiringAndBounds(t *testing.T) {
	t.Parallel()
	activity, services, streamShare := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java"), readAndroidSource(t, "StreamShare.java")
	for _, tc := range []struct{ name, source, start, end, want string }{
		{"sharing operations advertised", activity, "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `operations.put(StreamShare.CAPABILITY, services.sharingOperations());`},
		{"protected screen lock cancels stream share", activity, "private void lockProtectedFrames()", "private void reopenLocked()", `services.cancelStreamShare();`},
		{"connect stream-files selective downgrade", activity, "private JSONObject connect(", "private JSONObject request(", `omitCapabilityOperation(hello, "sharing/v1", sharingOps, "stream-files")`},
		{"background stream share cancelled before defer", activity, "private void apply(", "private void applyMutation(", `if (!foreground && StreamShare.handles(service))`},
		{"apply routes streamShare to Services.runStreamShare", activity, "private void apply(", "private void applyMutation(", `services.runStreamShare(id, service.optJSONObject("share"), admittedAction, f==current?f:null,`},
		{"apply skips redundant refresh when response has screen", activity, "private void apply(", "private void applyMutation(", `!response.has("screen") && !response.has("presentation") && !response.has("files") && !response.has("service"))refresh(f);`},
		{"non-form refresh uses render-screen in place", activity, "private void refresh(Frame f) {", "private boolean interactionsAllowed(Frame f)", `"kind", "render-screen"`},
		{"Services supportsStreamShare", services, "boolean supportsFileStreams()", "boolean supportsMultiImport()", `boolean supportsStreamShare() { return StreamShare.available(host, fileBridge); }`},
		{"Services sharingOperations", services, "boolean supportsFileStreams()", "boolean supportsMultiImport()", `List<String> sharingOperations() { return StreamShare.operations(host, fileBridge); }`},
		{"Services StreamShare.Host postDelayedOnMain", services, "this.streamShare=new StreamShare(", "this.location=new DeviceLocation(", `postDelayedOnMain(Runnable task,long delayMillis)`},
		{"Services runStreamShare starts streamShare", services, "void runStreamShare(", "public void run(JSONObject request,", `streamShare.start(serviceId, shareRequest, admittedAction && foreground, owner, taskCallback(this::finish));`},
		{"Services back cancels streamShare", services, "boolean back()", "void resume()", `streamShare.cancel()`},
		{"Services resume forwards streamShare", services, "void resume()", "void pause()", `streamShare.resume();`},
		{"Services pause forwards streamShare", services, "void pause()", "void stopped()", `streamShare.pause();`},
		{"Services ownerLost forwards streamShare", services, "void ownerLost(", "void save(", `streamShare.ownerLost(owner);`},
		{"Services dispose forwards streamShare", services, "void dispose()", "void activityResult(", `streamShare.dispose();`},
		{"Services activityResult routes streamShare", services, "void activityResult(", "if(code!=activityCode", `if(streamShare.activityResult(code,status))return;`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertContainsAll(t, tc.name, androidJavaSection(t, tc.source, tc.start, tc.end), tc.want)
		})
	}
	for name, want := range map[string]int64{"MAX_FILES": sharing.MaxFiles, "MAX_STREAM_BYTES": files.MaxStreamBytes, "MAX_TEXT_BYTES": sharing.MaxTextBytes} {
		m := regexp.MustCompile(`(?m)^\s*static\s+final\s+(?:int|long)\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`).FindStringSubmatch(streamShare)
		if len(m) != 2 {
			t.Fatalf("missing constant %s in StreamShare.java", name)
		}
		expr := strings.TrimSpace(strings.Split(m[1], "//")[0])
		var got int64
		var err error
		if l, r, ok := strings.Cut(expr, "<<"); ok {
			var a, b int64
			a, err = strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(l), "L"), 10, 64)
			if err == nil {
				b, err = strconv.ParseInt(strings.TrimSpace(r), 10, 64)
				got = a << b
			}
		} else {
			got, err = strconv.ParseInt(strings.TrimSuffix(expr, "L"), 10, 64)
		}
		if err != nil || got != want {
			t.Errorf("StreamShare.%s = %d (%v), want %d", name, got, err, want)
		}
	}
	hostActivity, err := render("templates/android/NativeActivity.java.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, "NativeActivity.java.tmpl", string(hostActivity),
		`public boolean supportsStreamShare() { return true; }`, `Streambind.openShare(id)`, `Streambind.shareFileName(id,`,
		`Streambind.shareFileMediaType(id,`, `Streambind.shareFileSize(id,`, `Streambind.readShareChunk(id,`,
		`Streambind.checkShareActive(id)`, `Streambind.closeShare(id)`)
}

func TestAndroidStreamShareLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AndroidStreamShareHelloDowngrade", "", `
    void verify(int wc, List<String> off, List<String> ws, List<String> wf) throws Exception {
        JSONObject acc = connect(avail("sharing/v1", "files/v1", "lifecycle/v1", "deviceinfo/v1"),
            Map.of("sharing/v1", off, "files/v1", List.of("import", "export", "multi-import", "folder-import"), "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject ops = acc.optJSONObject("operations");
        check(calls == wc && Objects.equals(ops == null ? null : ops.get("sharing/v1"), ws)
            && Objects.equals(ops == null ? null : ops.get("files/v1"), wf) && "available".equals(acc.getJSONObject("capabilities").get("sharing/v1")),
            "calls=" + calls + " acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        List<String> full = List.of("text", "files", "stream-files"), leg = List.of("text", "files");
        List<String> fullF = List.of("import", "export", "multi-import", "folder-import"), noFold = List.of("import", "export", "multi-import"), legF = List.of("import", "export");
        new AndroidStreamShareHelloDowngrade().verify(1, full, full, fullF);
        new AndroidStreamShareHelloDowngrade().rop("sharing/v1", "stream-files").verify(2, full, leg, fullF);
        new AndroidStreamShareHelloDowngrade().rgop("sharing/v1", "stream-files").verify(2, full, leg, fullF);
        new AndroidStreamShareHelloDowngrade().errOp("sharing/v1", "nativeui: invalid operations for capability \"sharing/v1\"", "stream-files").verify(2, full, leg, fullF);
        new AndroidStreamShareHelloDowngrade().errOp("files/v1", "nativeui: folder import requires streamed files", "folder-import").verify(2, full, full, noFold);
        new AndroidStreamShareHelloDowngrade().rgop("files/v1", "folder-import").verify(2, full, full, noFold);
        new AndroidStreamShareHelloDowngrade().rc("lifecycle/v1").verify(2, full, leg, legF);
        new AndroidStreamShareHelloDowngrade().ro().verify(2, full, null, null);
    }`)
}

func TestAndroidStreamShareNonFormRefresh(t *testing.T) {
	t.Parallel()
	refreshMethod := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "    private void refresh(Frame f) {", "    private boolean interactionsAllowed(Frame f)")
	runAndroidJavaFixture(t, "AndroidStreamShareNonFormRefresh", `import java.util.*; import java.util.function.*;
class AndroidStreamShareNonFormRefresh {
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {} JSONObject(Map<String,?> v) { super(v); } JSONObject(String j) {}
        boolean has(String k) { return containsKey(k); }
        JSONObject optJSONObject(String k) { Object v = get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
        String optString(String k) { return optString(k, ""); }
        String optString(String k, String fb) { Object v = get(k); return v == null ? fb : v.toString(); }
        long optLong(String k) { Object v = get(k); return v instanceof Number ? ((Number) v).longValue() : 0; }
    }
    static class JSON {
        static JSONObject object(Object... f) { JSONObject r = new JSONObject(); for (int i = 0; i < f.length; i += 2) r.put((String) f[i], f[i+1]); return r; }
        static Map<String,String> values(JSONObject o) { Map<String,String> m = new LinkedHashMap<>(); if (o != null) o.forEach((k, v) -> m.put(k, v == null ? "" : v.toString())); return m; }
    }
    static class Backend { String render(String r, String v) { return "{}"; } }
    static class Executor { void execute(Runnable r) { r.run(); } }
    static class Handler { void post(Runnable r) { r.run(); } }
    static class Frame { String instance="", dataVersion=""; JSONObject screen; Map<String,String> values = new LinkedHashMap<>(); long revision, viewRevision; boolean busy, recovered, retired; int updates; void update(){updates++;} void status(String m){} }
    final Backend backend = new Backend(); final Executor workers = new Executor(); final Handler main = new Handler();
    final String connection = "conn-1"; Frame current; boolean foreground = true, destroyed, navigationPending;
    int privacyGeneration = 1, toolbarCalls, stopWatchCalls, watchCalls;
    final List<JSONObject> shortCalls = new ArrayList<>(); final List<String> openedKinds = new ArrayList<>(); final List<Map<String,String>> openedQueries = new ArrayList<>();
    JSONObject nextReply = new JSONObject();
    void shortCall(JSONObject r, Consumer<JSONObject> d) { shortCalls.add(r); d.accept(nextReply); }
    void open(String r, Map<String,String> q, String k, Frame re) { openedKinds.add(k + ":" + r); openedQueries.add(new LinkedHashMap<>(q)); }
    void toolbar(){toolbarCalls++;} void stopWatch(){stopWatchCalls++;} void watch(Frame f){watchCalls++;}
    private boolean tryRefreshView(Frame f, String r, Map<String,String> q, String i, long rev, int g) { return false; }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static Frame frame(String r, String i, String v, Map<String,String> sv) {
        Frame f = new Frame(); f.instance=i; f.dataVersion=v;
        f.screen = JSON.object("route", r, "values", new JSONObject(sv), "live", JSON.object("version", v));
        f.values = new LinkedHashMap<>(sv); return f;
    }
    public static void main(String[] args) {
        AndroidStreamShareNonFormRefresh app = new AndroidStreamShareNonFormRefresh(); Frame f = frame("/share", "inst-1", "v1", Map.of("q", "abc")); app.current = f;
        app.nextReply = JSON.object("screen", JSON.object("route", "/share", "title", "Updated", "values", JSON.object("q", "abc"), "live", JSON.object("version", "v2")), "dataVersion", "v2", "viewRevision", 2);
        app.refresh(f);
        check(app.shortCalls.size()==1 && "render-screen".equals(app.shortCalls.get(0).optString("kind")) && "inst-1".equals(app.shortCalls.get(0).optString("instance"))
            && app.openedKinds.isEmpty() && "inst-1".equals(f.instance) && "Updated".equals(f.screen.optString("title")) && "v2".equals(f.dataVersion)
            && f.viewRevision == 2 && f.updates==1 && app.toolbarCalls==1 && app.stopWatchCalls==1 && app.watchCalls==1, "in-place refresh");

        app = new AndroidStreamShareNonFormRefresh(); f = frame("/table", "inst-table", "v1", Map.of());
        f.screen.put("table", JSON.object("selection", JSON.object("key", "selected"))); f.values.put("selected", "[\"row1\"]"); app.current = f;
        app.nextReply = JSON.object("screen", JSON.object("route", "/table", "values", new JSONObject())); app.refresh(f);
        check(app.shortCalls.size()==1 && app.openedKinds.isEmpty() && f.dataVersion.isEmpty(), "table selection refresh");

        app = new AndroidStreamShareNonFormRefresh(); f = frame("/share", "inst-2", "v1", Map.of()); app.current = f;
        app.nextReply = JSON.object("error", JSON.object("code", "expired")); app.refresh(f);
        check(app.shortCalls.size()==1 && app.openedKinds.equals(List.of("refresh:/share")), "error fallback");

        app = new AndroidStreamShareNonFormRefresh(); f = frame("/share", "inst-3", "v1", Map.of()); app.current = f;
        app.nextReply = JSON.object("screen", JSON.object("route", "/share", "form", new JSONObject())); app.refresh(f);
        check(app.shortCalls.size()==1 && app.openedKinds.equals(List.of("refresh:/share")), "form fallback");

        app = new AndroidStreamShareNonFormRefresh(); f = frame("/list", "inst-4", "v1", Map.of("q", "old")); f.values.put("q", "new"); app.current = f; app.refresh(f);
        check(app.shortCalls.isEmpty() && app.openedKinds.equals(List.of("refresh:/list")) && "new".equals(app.openedQueries.get(0).get("q")), "query change");

        app = new AndroidStreamShareNonFormRefresh(); f = frame("/list", "inst-5", "v1", Map.of()); f.recovered = true; app.current = f; app.refresh(f);
        check(app.shortCalls.isEmpty() && app.openedKinds.equals(List.of("refresh:/list")), "recovered frame");
    }
`+refreshMethod+"\n}")
}

func TestAndroidStreamShareBehavior(t *testing.T) {
	t.Parallel()
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "services", "os", "broadcast"),
		androidRenderSources(t, "StreamShare.java", "TransferProvider.java", "ClipboardText.java", "StreamFiles.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidStreamShareFixture.java": readTestdata(t, "AndroidStreamShareFixture.java"),
			"android/app/Activity.java":                           `package android.app; public class Activity { public static final int RESULT_OK = -1, RESULT_CANCELED = 0; }`,
			"android/content/ActivityNotFoundException.java":      `package android.content; public class ActivityNotFoundException extends RuntimeException {}`,
			"android/content/ContentValues.java":                  `package android.content; public class ContentValues {}`,
			"android/content/IntentFilter.java":                   `package android.content; public class IntentFilter { public final String action; public IntentFilter(String a) { action = a; } }`,
			"android/content/IntentSender.java":                   `package android.content; import android.app.PendingIntent; public class IntentSender { public final PendingIntent pendingIntent; public IntentSender(PendingIntent p) { pendingIntent = p; } }`,
			"android/content/pm/ProviderInfo.java":                `package android.content.pm; public class ProviderInfo { public String packageName, name; public boolean exported, grantUriPermissions; }`,
			"android/content/pm/PackageManager.java":              `package android.content.pm; import java.util.*; public class PackageManager { public final Map<String, ProviderInfo> providers = new HashMap<>(); public ProviderInfo resolveContentProvider(String a, int f) { return providers.get(a); } }`,
			"android/provider/OpenableColumns.java":               `package android.provider; public interface OpenableColumns { String DISPLAY_NAME = "_display_name", SIZE = "_size"; }`,
			"android/provider/DocumentsContract.java":             `package android.provider; import android.content.ContentResolver; import android.net.Uri; public final class DocumentsContract { public static boolean deleteDocument(ContentResolver r, Uri u) { return false; } }`,
			"android/content/ClipboardManager.java":               `package android.content; public class ClipboardManager { public ClipData getPrimaryClip(){return null;} public void setPrimaryClip(ClipData c){} public void clearPrimaryClip(){} }`,
			"android/content/ClipDescription.java":                `package android.content; public class ClipDescription { public static final String MIMETYPE_TEXT_PLAIN = "text/plain"; public boolean hasMimeType(String t){return false;} }`,
			"android/app/PendingIntent.java": `package android.app;
import android.content.*;
public class PendingIntent {
    public static final int FLAG_ONE_SHOT = 1 << 30, FLAG_IMMUTABLE = 1 << 26, FLAG_UPDATE_CURRENT = 1 << 27;
    public final Context context; public final int requestCode, flags; public final Intent intent; public boolean cancelled;
    PendingIntent(Context c, int r, Intent i, int f) { context=c; requestCode=r; intent=i; flags=f; }
    public static PendingIntent getBroadcast(Context c, int r, Intent i, int f) {
        if (c.failPendingIntent) throw new RuntimeException("PendingIntent failure");
        PendingIntent pi = new PendingIntent(c, r, i, f); c.createdPendingIntents.add(pi); return pi;
    }
    public IntentSender getIntentSender() { return new IntentSender(this); }
    public void cancel() { cancelled = true; }
}`,
			"android/content/Context.java": `package android.content;
import android.app.PendingIntent; import android.content.pm.PackageManager; import android.net.Uri; import java.io.File; import java.util.*;
public class Context {
    public static final int RECEIVER_NOT_EXPORTED = 4;
    public PackageManager packageManager; public File cacheDir; public String packageName = "dev.test.app"; public boolean failPendingIntent;
    public final List<Uri> revokedUris = new ArrayList<>(); public final List<BroadcastReceiver> registeredReceivers = new ArrayList<>();
    public final List<IntentFilter> registeredFilters = new ArrayList<>(); public final List<Integer> registeredFlags = new ArrayList<>();
    public final List<PendingIntent> createdPendingIntents = new ArrayList<>();
    public <T> T getSystemService(Class<T> t) { return null; }
    public PackageManager getPackageManager() { return packageManager; } public File getCacheDir() { return cacheDir; } public String getPackageName() { return packageName; }
    public void revokeUriPermission(Uri u, int f) { revokedUris.add(u); }
    public Intent registerReceiver(BroadcastReceiver r, IntentFilter f) { return registerReceiver(r, f, 0); }
    public Intent registerReceiver(BroadcastReceiver r, IntentFilter f, int fl) { registeredReceivers.add(r); registeredFilters.add(f); registeredFlags.add(fl); return null; }
    public void unregisterReceiver(BroadcastReceiver r) { int i = registeredReceivers.indexOf(r); if (i >= 0) { registeredReceivers.remove(i); registeredFilters.remove(i); registeredFlags.remove(i); } }
}`,
			"android/content/ContentProvider.java": `package android.content;
import android.database.Cursor; import android.net.Uri; import android.os.ParcelFileDescriptor; import java.io.FileNotFoundException;
public abstract class ContentProvider {
    private Context ctx;
    public void attachContext(Context c) { ctx = c; } public Context getContext() { return ctx; }
    public abstract boolean onCreate(); public abstract String getType(Uri u);
    public String[] getStreamTypes(Uri u, String f) { return null; }
    public abstract Cursor query(Uri u, String[] p, String s, String[] a, String o);
    public abstract ParcelFileDescriptor openFile(Uri u, String m) throws FileNotFoundException;
    public abstract Uri insert(Uri u, ContentValues v); public abstract int update(Uri u, ContentValues v, String w, String[] a); public abstract int delete(Uri u, String w, String[] a);
}`,
			"android/content/ContentResolver.java": `package android.content;
import android.content.res.AssetFileDescriptor; import android.database.Cursor; import android.net.Uri; import android.os.*; import java.io.IOException;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public Cursor query(Uri u, String[] p, String s, String[] a, String o, CancellationSignal sig) { return null; }
    public String getType(Uri u) { return null; }
    public AssetFileDescriptor openAssetFileDescriptor(Uri u, String m, CancellationSignal sig) throws IOException { return null; }
    public ParcelFileDescriptor openFileDescriptor(Uri u, String m, CancellationSignal sig) throws IOException { return null; }
}`,
			"android/content/ClipData.java": `package android.content;
import android.net.Uri; import java.util.*;
public class ClipData {
    public static class Item { private final Uri uri; public Item(Uri u) { uri = u; } public Uri getUri() { return uri; } public CharSequence getText() { return null; } public Intent getIntent() { return null; } }
    public final String label; private final List<Item> items = new ArrayList<>();
    public ClipData(String l, Item f) { label = l; if (f != null) items.add(f); }
    public static ClipData newRawUri(CharSequence l, Uri u) { return new ClipData(l == null ? "" : l.toString(), new Item(u)); }
    public static ClipData newPlainText(CharSequence l, CharSequence t) { return new ClipData(l == null ? "" : l.toString(), null); }
    public void addItem(Item i) { items.add(i); } public int getItemCount() { return items.size(); } public Item getItemAt(int i) { return items.get(i); }
    public ClipDescription getDescription() { return new ClipDescription(); }
}`,
			"android/content/Intent.java": `package android.content;
import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_SEND = "android.intent.action.SEND", ACTION_SEND_MULTIPLE = "android.intent.action.SEND_MULTIPLE",
        ACTION_CHOOSER = "android.intent.action.CHOOSER", EXTRA_STREAM = "android.intent.extra.STREAM", EXTRA_TEXT = "android.intent.extra.TEXT",
        EXTRA_SUBJECT = "android.intent.extra.SUBJECT", EXTRA_INTENT = "android.intent.extra.INTENT", EXTRA_TITLE = "android.intent.extra.TITLE",
        EXTRA_CHOSEN_COMPONENT_INTENT_SENDER = "android.intent.extra.CHOSEN_COMPONENT_INTENT_SENDER";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;
    public final String action; public String type, pkg; public final Map<String, Object> extras = new LinkedHashMap<>(); public ClipData clipData; public int flags;
    public Intent(String a) { action = a; } public String getAction() { return action; }
    public Intent setPackage(String p) { pkg = p; return this; } public Intent setType(String t) { type = t; return this; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; } public Intent putExtra(String k, Uri v) { extras.put(k, v); return this; }
    public String getStringExtra(String k) { Object v = extras.get(k); return v instanceof String ? (String) v : null; }
    public Intent putParcelableArrayListExtra(String k, ArrayList<Uri> v) { extras.put(k, new ArrayList<>(v)); return this; }
    public Intent setClipData(ClipData c) { clipData = c; return this; } public Intent addFlags(int f) { flags |= f; return this; }
    public static Intent createChooser(Intent t, CharSequence title) { Intent c = new Intent(ACTION_CHOOSER); c.extras.put(EXTRA_INTENT, t); c.extras.put(EXTRA_TITLE, title == null ? "" : title.toString()); return c; }
    public static Intent createChooser(Intent t, CharSequence title, IntentSender s) { Intent c = createChooser(t, title); c.extras.put(EXTRA_CHOSEN_COMPONENT_INTENT_SENDER, s); return c; }
}`,
			"android/net/Uri.java": `package android.net;
import java.net.URLEncoder; import java.nio.charset.StandardCharsets; import java.util.*;
public class Uri {
    private final String scheme, authority, raw; private final List<String> segments;
    public Uri(String s, String a, List<String> segs) {
        scheme = s; authority = a == null ? "" : a; segments = List.copyOf(segs);
        StringBuilder sb = new StringBuilder().append(s).append("://").append(authority);
        for (String seg : segments) sb.append('/').append(URLEncoder.encode(seg, StandardCharsets.UTF_8).replace("+", "%20"));
        raw = sb.toString();
    }
    public String getScheme() { return scheme; } public String getAuthority() { return authority; } public List<String> getPathSegments() { return segments; }
    @Override public String toString() { return raw; } @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); } @Override public int hashCode() { return raw.hashCode(); }
    public static final class Builder {
        private String scheme, authority; private final List<String> segs = new ArrayList<>();
        public Builder scheme(String s) { scheme = s; return this; } public Builder authority(String a) { authority = a; return this; }
        public Builder appendPath(String s) { segs.add(s); return this; } public Uri build() { return new Uri(scheme, authority, segs); }
    }
}`,
			"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*;
public class ParcelFileDescriptor implements Closeable {
    public static final int MODE_READ_ONLY = 1, MODE_CREATE = 2, MODE_READ_WRITE = 4, MODE_TRUNCATE = 8;
    public final File file; public final int mode;
    public static class AutoCloseOutputStream extends OutputStream { public AutoCloseOutputStream(ParcelFileDescriptor p){} @Override public void write(int b){} @Override public void write(byte[] b,int o,int l){} }
    ParcelFileDescriptor(File f, int m) { file = f; mode = m; }
    public static ParcelFileDescriptor open(File f, int m) throws FileNotFoundException { if ((m & MODE_READ_ONLY) != 0 && !f.exists()) throw new FileNotFoundException(f.getName()); return new ParcelFileDescriptor(f, m); }
    public void checkError() throws IOException {} public void closeWithError(String m) throws IOException {} @Override public void close() {}
}`,
			"android/content/res/AssetFileDescriptor.java": `package android.content.res;
import android.os.ParcelFileDescriptor; import java.io.*;
public class AssetFileDescriptor implements Closeable {
    public static final long UNKNOWN_LENGTH = -1L;
    public long getDeclaredLength() { return UNKNOWN_LENGTH; } public InputStream createInputStream() throws IOException { return null; }
    public ParcelFileDescriptor getParcelFileDescriptor() { return null; } @Override public void close() throws IOException {}
}`,
			"android/database/Cursor.java": `package android.database; public interface Cursor extends AutoCloseable { boolean moveToFirst(); int getColumnIndex(String c); String getString(int i); long getLong(int i); @Override void close(); }`,
			"android/database/MatrixCursor.java": `package android.database;
import java.util.*;
public class MatrixCursor implements Cursor {
    private final String[] cols; private final List<Object[]> rows = new ArrayList<>(); private int idx = -1;
    public MatrixCursor(String[] c) { cols = c; } public void addRow(Object[] v) { rows.add(v); }
    @Override public boolean moveToFirst() { idx = rows.isEmpty() ? -1 : 0; return idx == 0; }
    @Override public int getColumnIndex(String n) { for (int i = 0; i < cols.length; i++) if (n.equals(cols[i])) return i; return -1; }
    @Override public String getString(int c) { Object v = rows.get(idx)[c]; return v == null ? null : v.toString(); }
    @Override public long getLong(int c) { Object v = rows.get(idx)[c]; return v instanceof Number ? ((Number) v).longValue() : 0L; }
    @Override public void close() {}
}`,
			"android/webkit/MimeTypeMap.java": `package android.webkit;
import java.util.*;
public class MimeTypeMap {
    private static final MimeTypeMap I = new MimeTypeMap();
    private static final Map<String, String> EXT = Map.of("txt", "text/plain", "pdf", "application/pdf", "png", "image/png", "bin", "application/octet-stream");
    public static MimeTypeMap getSingleton() { return I; }
    public static String getFileExtensionFromUrl(String u) { if (u == null) return ""; int d = u.lastIndexOf('.'), s = u.lastIndexOf('/'); return (d <= s || d < 0 || d == u.length() - 1) ? "" : u.substring(d + 1); }
    public String getMimeTypeFromExtension(String e) { return EXT.get(e); }
}`,
		},
	))
	for _, scenario := range []string{
		"discovery", "single-multi-mib", "multi-file-duplicates", "chooser-target-selection", "mid-stream-revocation",
		"post-staging-revocation", "lifecycle-cancellation", "errors-and-validation", "cache-sweep", "provider-security-and-mime",
	} {
		t.Run(scenario, func(t *testing.T) {
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidStreamShareFixture", scenario)
		})
	}
}

func TestAndroidBookmarksWiringAndManifest(t *testing.T) {
	t.Parallel()
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"),
		`if (services.supportsFileStreams()) {`, `services.supportsDocumentBookmarks()`, `fileOps.add(DocumentBookmarks.OPERATION);`,
		`boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`,
		`services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`private final DocumentBookmarks bookmarks;`, `boolean supportsDocumentBookmarks() { return fileBridge != null && DocumentBookmarks.available(host); }`,
		`if (DocumentBookmarks.handles(request)) {`, `bookmarks.perform(id, request, admittedAction && foreground, owner, taskCallback(this::finish));`,
		`bookmarks.pause();`, `bookmarks.ownerLost(owner);`, `bookmarks.dispose();`, `if(bookmarks.activityResult(code,status,data))return;`)
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE")
			_, afterQ, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(afterQ, []byte("</queries>"))
			if bytes.Contains(queries, []byte(`android.intent.action.OPEN_DOCUMENT`)) != (renderer == "native") {
				t.Errorf("%s OPEN_DOCUMENT query mismatch", renderer)
			}
		})
	}
}

func TestAndroidBookmarksHelloLegacyDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "BookmarkHelloChecks", "", `
    void verify(int wc, List<String> wf) throws Exception {
        JSONObject acc = connect(avail("files/v1", "lifecycle/v1", "deviceinfo/v1"), Map.of("files/v1", List.of("stream", "bookmarks"), "deviceinfo/v1", List.of("info", "battery")));
        JSONObject ops = acc.optJSONObject("operations"); Object got = ops == null ? null : ops.get("files/v1");
        check(calls == wc && Objects.equals(got, wf), "calls=" + calls + " got=" + got);
    }
    public static void main(String[] args) throws Exception {
        new BookmarkHelloChecks().verify(1, List.of("stream", "bookmarks"));
        new BookmarkHelloChecks().rgop("files/v1", "bookmarks").verify(2, List.of("stream"));
        new BookmarkHelloChecks().rc("lifecycle/v1").verify(2, List.of("stream"));
        new BookmarkHelloChecks().ro().verify(2, null);
    }`)
}

func TestAndroidBookmarksSAFBehavior(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json"),
		androidRenderSources(t, "DocumentBookmarks.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidBookmarksFixture.java": readTestdata(t, "AndroidBookmarksFixture.java"),
			"dev/gofastr/nativeui/StreamFiles.java": `package dev.gofastr.nativeui;
public final class StreamFiles { public interface Bridge { int chunkSize(); void beginImport(String id, String d, String n, String mt) throws Exception; void writeImport(String id, byte[] b, int c) throws Exception; void finishImport(String id) throws Exception; int readExport(String id, byte[] b) throws Exception; void cancel(String id); void release(String id); } }`,
			"android/content/ActivityNotFoundException.java": `package android.content; public class ActivityNotFoundException extends RuntimeException {}`,
			"android/content/pm/PackageManager.java":         `package android.content.pm; import android.content.Context; public class PackageManager { public final Context context; public PackageManager(Context c) { context = c; } }`,
			"android/content/Context.java": `package android.content;
import android.content.pm.PackageManager; import java.io.File;
public class Context {
    public final File filesDir, cacheDir; public boolean openDocumentAvailable;
    protected final ContentResolver resolver = new ContentResolver(); protected final PackageManager pm = new PackageManager(this);
    public Context(File base) { filesDir = new File(base, "files"); cacheDir = new File(base, "cache"); filesDir.mkdirs(); cacheDir.mkdirs(); }
    public File getFilesDir() { return filesDir; } public File getCacheDir() { return cacheDir; }
    public ContentResolver getContentResolver() { return resolver; } public PackageManager getPackageManager() { return pm; }
}`,
			"android/app/Activity.java": `package android.app;
import android.content.*; import java.io.File;
public class Activity extends Context {
    public static final int RESULT_OK = -1, RESULT_CANCELED = 0;
    public int launches, lastRequestCode; public Intent lastIntent; public RuntimeException startException; public java.util.concurrent.Executor ui = Runnable::run;
    public Activity(File base) { super(base); }
    public void runOnUiThread(Runnable r) { ui.execute(r); }
    public void startActivityForResult(Intent i, int code) { if (startException != null) throw startException; launches++; lastIntent = i; lastRequestCode = code; }
}`,
			"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager; import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT", CATEGORY_OPENABLE = "android.intent.category.OPENABLE", EXTRA_TITLE = "android.intent.extra.TITLE";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1, FLAG_GRANT_PERSISTABLE_URI_PERMISSION = 64;
    public final String action; public final Set<String> categories = new HashSet<>(); public final Map<String, Object> extras = new HashMap<>();
    public String type; public int flags; public Uri data;
    public Intent(String a) { action = a; }
    public Intent addCategory(String c) { categories.add(c); return this; } public Intent setType(String t) { type = t; return this; }
    public Intent addFlags(int v) { flags |= v; return this; } public Intent putExtra(String k, String v) { extras.put(k, v); return this; }
    public Uri getData() { return data; }
    public Object resolveActivity(PackageManager pm) { return ACTION_OPEN_DOCUMENT.equals(action) && pm != null && pm.context.openDocumentAvailable ? this : null; }
}`,
			"android/net/Uri.java": `package android.net;
import java.util.Objects;
public class Uri {
    private final String v; private Uri(String v) { this.v = v; }
    public static Uri parse(String v) { return new Uri(v == null ? "" : v); }
    public String getScheme() { int i = v.indexOf(':'); return i > 0 ? v.substring(0, i) : null; }
    @Override public String toString() { return v; } @Override public boolean equals(Object o) { return o instanceof Uri && Objects.equals(v, ((Uri) o).v); } @Override public int hashCode() { return Objects.hashCode(v); }
}`,
			"android/content/UriPermission.java":    `package android.content; import android.net.Uri; public class UriPermission { private final Uri uri; private final boolean read; public UriPermission(Uri u, boolean r) { uri=u; read=r; } public Uri getUri(){return uri;} public boolean isReadPermission(){return read;} }`,
			"android/provider/OpenableColumns.java": `package android.provider; public final class OpenableColumns { public static final String DISPLAY_NAME = "_display_name", SIZE = "_size"; }`,
			"android/database/Cursor.java": `package android.database;
import java.io.Closeable;
public class Cursor implements Closeable {
    private final String name; private final long size;
    public Cursor(String n, long s) { name = n; size = s; } public boolean moveToFirst() { return true; }
    public int getColumnIndex(String c) { return "_display_name".equals(c) ? 0 : ("_size".equals(c) ? 1 : -1); }
    public boolean isNull(int i) { return i == 0 ? name == null : (i == 1 ? size < 0 : true); }
    public String getString(int i) { return i == 0 ? name : null; } public long getLong(int i) { return i == 1 ? size : -1L; }
    @Override public void close() {}
}`,
			"android/content/ContentResolver.java": `package android.content;
import android.database.Cursor; import android.net.Uri; import java.io.*; import java.util.*;
public class ContentResolver {
    public static final String SCHEME_CONTENT = "content";
    public static final class Doc { public final String name, mediaType; public final long declaredSize; public final byte[] bytes; public Doc(String n, String m, long s, byte[] b) { name=n; mediaType=m; declaredSize=s; bytes=b; } }
    public final Map<Uri, Doc> docs = new LinkedHashMap<>(); public final List<UriPermission> persisted = new ArrayList<>();
    public int takeCalls, releaseCalls, openCalls; public boolean silentDropPersist;
    public RuntimeException takeException, releaseException; public Exception openException; public InputStream customStream; public Runnable queryHook = () -> {};
    public void putDocument(Uri u, String n, String m, long s, byte[] b) { docs.put(u, new Doc(n, m, s, b)); }
    public void takePersistableUriPermission(Uri u, int f) {
        takeCalls++; if (takeException != null) throw takeException; if (silentDropPersist) return;
        for (UriPermission p : persisted) if (p.getUri().equals(u) && p.isReadPermission()) return;
        persisted.add(new UriPermission(u, (f & Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0));
    }
    public void releasePersistableUriPermission(Uri u, int f) { releaseCalls++; if (releaseException != null) throw releaseException; persisted.removeIf(p -> p.getUri().equals(u)); }
    public List<UriPermission> getPersistedUriPermissions() { return new ArrayList<>(persisted); }
    public Cursor query(Uri u, String[] p, String s, String[] a, String o) { queryHook.run(); Doc d = docs.get(u); return d == null ? null : new Cursor(d.name, d.declaredSize); }
    public String getType(Uri u) { Doc d = docs.get(u); return d == null ? null : d.mediaType; }
    public InputStream openInputStream(Uri u) throws FileNotFoundException {
        openCalls++; if (openException instanceof FileNotFoundException) throw (FileNotFoundException) openException;
        if (openException instanceof RuntimeException) throw (RuntimeException) openException;
        if (customStream != null) return customStream; Doc d = docs.get(u); if (d == null) throw new FileNotFoundException("Missing " + u); return new ByteArrayInputStream(d.bytes);
    }
}`,
			"android/system/ErrnoException.java": `package android.system; public class ErrnoException extends Exception { public ErrnoException(Throwable c) { super(c); } }`,
			"android/system/Os.java": `package android.system;
import java.io.IOException; import java.nio.file.*;
public final class Os {
    public static boolean rejectRename;
    public static void rename(String s, String t) throws ErrnoException {
        try { if (rejectRename) throw new IOException("Rename rejected"); Files.move(Path.of(s), Path.of(t), StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING); }
        catch (IOException e) { throw new ErrnoException(e); }
    }
}`,
		},
	))
	for _, scenario := range []string{"existing", "owner-loss", "settlement", "expiry", "oversized-store", "failed-replacement"} {
		t.Run(scenario, func(t *testing.T) {
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidBookmarksFixture", work, scenario)
		})
	}
}

func TestAndroidPdfPreviewAndPrintHostWiring(t *testing.T) {
	t.Parallel()
	activity, services, media := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java"), readAndroidSource(t, "MediaContent.java")
	assertAndroidJavaSections(t, []androidSectionCheck{
		{"pdf-preview capability", activity, "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put("pdf-preview/v1", "available");`},
		{"print capability", activity, "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put("print/v1", printAvailable ? "available" : "unavailable");`},
		{"print operation", activity, "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `operations.put("print/v1", Collections.singletonList("pdf"));`},
		{"connect pdf-preview downgrade literal", activity, "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, "pdf-preview/v1", message)`},
		{"connect print downgrade literal", activity, "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, "print/v1", message)`},
		{"onCreate cleans preview temp files", activity, "@Override public void onCreate(", "private JSONObject connect(", `PdfPreview.cleanTempFiles(getCacheDir());`},
		{"onPause closes active PDF preview", activity, "@Override protected void onPause()", "@Override protected void onSaveInstanceState(", `pdfPreviews.closeActive();`},
		{"onStop closes active PDF preview", activity, "@Override protected void onStop()", "@Override protected void onResume()", `pdfPreviews.closeActive();`},
		{"onDestroy closes active PDF preview", activity, "@Override protected void onDestroy()", "JSONObject command(", `pdfPreviews.closeActive();`},
		{"protected screen lock closes PDF preview", activity, "private void lockProtectedFrames()", "private void reopenLocked()", `pdfPreviews.closeActive();`},
		{"protected screen lock cancels print", activity, "private void lockProtectedFrames()", "private void reopenLocked()", `services.cancelPrint();`},
		{"Services cleans print temp files", services, "Services(GofastrActivity host,", "boolean supportsFileStreams()", `PdfPrint.cleanTempFiles(host.getCacheDir());`},
		{"Services print dispatch", services, "void run(JSONObject request,", "private void openURL(", `else if(request.has("print")) pdfPrint.start(request.optJSONObject("print"), admittedAction, owner, taskCallback(this::finish));`},
		{"Services back cancels print", services, "boolean back()", "void resume()", `pdfPrint.cancel()`},
		{"Services resume", services, "void resume()", "void pause()", `pdfPrint.resume();`},
		{"Services pause", services, "void pause()", "void stopped()", `pdfPrint.pause();`},
		{"Services ownerLost", services, "void ownerLost(", "void save(", `pdfPrint.ownerLost(owner);`},
		{"Services dispose", services, "void dispose()", "void activityResult(", `pdfPrint.dispose();`},
		{"MediaContent mounts PdfPreview", media, "JSONObject preview=payload.optJSONObject(\"preview\");", "order(item.box,retained.size()-1);", `item.pdf=new PdfPreview(host,preview);`},
		{"MediaContent releases PdfPreview on update", media, "JSONObject preview=payload.optJSONObject(\"preview\");", "order(item.box,retained.size()-1);", `item.releasePdf();`},
		{"MediaContent suspends PdfPreview", media, "@Override public void suspend()", "@Override public void dispose()", `item.pdf.suspend();`},
	})
}

func TestAndroidPdfPreviewAndPrintLegacyHello(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AndroidPdfPrintHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = avail("navigation/v1", "editor/v1", "lifecycle/v1", "pdf-preview/v1", "print/v1", StoreReview.CAPABILITY);
        Map<String, List<String>> ops = Map.of("print/v1", List.of("pdf"), StoreReview.CAPABILITY, List.of("request"));
        JSONObject c1 = JSON.object("connection", "c1");
        var m = new AndroidPdfPrintHelloChecks().ok(c1);
        check("c1".equals(m.connect(caps, ops).optString("connection")) && m.calls == 1 && "available".equals(m.lastHello.getJSONObject("capabilities").get("pdf-preview/v1")) && "available".equals(m.lastHello.getJSONObject("capabilities").get("print/v1")) && List.of("pdf").equals(m.lastHello.getJSONObject("operations").get("print/v1")), "modern");
        var npv = new AndroidPdfPrintHelloChecks().ok(c1).rc("pdf-preview/v1");
        check("c1".equals(npv.connect(caps, ops).optString("connection")) && npv.calls == 2 && !npv.lastHello.getJSONObject("capabilities").has("pdf-preview/v1") && npv.lastHello.getJSONObject("capabilities").has("print/v1"), "noPreview");
        var npr = new AndroidPdfPrintHelloChecks().ok(c1).rc("print/v1");
        check("c1".equals(npr.connect(caps, ops).optString("connection")) && npr.calls == 2 && !npr.lastHello.getJSONObject("capabilities").has("print/v1") && !npr.lastHello.getJSONObject("operations").has("print/v1") && npr.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "noPrint");
        var ne = new AndroidPdfPrintHelloChecks().ok(c1).rc("pdf-preview/v1", "print/v1");
        check("c1".equals(ne.connect(caps, ops).optString("connection")) && ne.calls == 3 && !ne.lastHello.getJSONObject("capabilities").has("pdf-preview/v1") && !ne.lastHello.getJSONObject("capabilities").has("print/v1") && !ne.lastHello.getJSONObject("operations").has("print/v1"), "neither");
        var nl = new AndroidPdfPrintHelloChecks().ok(c1).rc("lifecycle/v1");
        check("c1".equals(nl.connect(caps, ops).optString("connection")) && nl.calls == 2 && !nl.lastHello.getJSONObject("capabilities").has("pdf-preview/v1") && !nl.lastHello.getJSONObject("capabilities").has("print/v1") && !nl.lastHello.getJSONObject("operations").has("print/v1"), "preLifecycle");
        var leg = new AndroidPdfPrintHelloChecks().ok(c1).ro();
        check("c1".equals(leg.connect(caps, ops).optString("connection")) && leg.calls == 2 && !leg.lastHello.has("operations") && !leg.lastHello.getJSONObject("capabilities").has("pdf-preview/v1") && !leg.lastHello.getJSONObject("capabilities").has("print/v1"), "legacy");
    }`)
}

func TestAndroidPdfPreviewAndPrintBehavior(t *testing.T) {
	t.Parallel()
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "services", "os", "util", "bitmap", "views"),
		androidRenderSources(t, "PdfPreview.java", "PdfPrint.java", "PdfCache.java", "JSON.java"),
		map[string]string{
			"android/widget/TextView.java":                     strings.Replace(androidSDKStubGroups["views"]["android/widget/TextView.java"], "public CharSequence getText() { return text; }", "public String getText() { return text.toString(); }", 1),
			"dev/gofastr/nativeui/AndroidPdfPrintFixture.java": readTestdata(t, "AndroidPdfPrintFixture.java"),
			"android/content/Context.java":                     `package android.content; import java.io.File; public class Context { public static final String PRINT_SERVICE = "print"; public final Object service; public Context(Object s) { service = s; } public Object getSystemService(String n) { return PRINT_SERVICE.equals(n) ? service : null; } public File getCacheDir() { return null; } }`,
			"android/content/res/Resources.java":               `package android.content.res; import android.util.DisplayMetrics; public class Resources { public DisplayMetrics getDisplayMetrics() { return new DisplayMetrics(); } }`,
			"android/os/Looper.java":                           `package android.os; public class Looper { private static final Looper M = new Looper(); public static Looper getMainLooper() { return M; } public static Looper myLooper() { return null; } }`,
			"android/os/Handler.java": `package android.os;
import java.util.*; import java.util.concurrent.ConcurrentLinkedQueue;
public class Handler {
    private final ConcurrentLinkedQueue<Runnable> q = new ConcurrentLinkedQueue<>(); private final List<Runnable> delayed = new ArrayList<>();
    public boolean post(Runnable r) { return q.add(r); }
    public synchronized boolean postDelayed(Runnable r, long ms) { return delayed.add(r); }
    public synchronized void removeCallbacks(Runnable r) { delayed.remove(r); }
    public void drain() { Runnable r; while ((r = q.poll()) != null) r.run(); }
    public void runDelayedNow() { List<Runnable> c; synchronized (this) { c = new ArrayList<>(delayed); delayed.clear(); } for (Runnable r : c) r.run(); }
}`,
			"android/widget/ImageView.java": `package android.widget;
import android.content.Context; import android.graphics.Bitmap; import android.view.View;
public class ImageView extends View {
    public enum ScaleType { FIT_CENTER } public Bitmap bitmap;
    public ImageView(Context c) { super(c); }
    public void setAdjustViewBounds(boolean a) {} public void setScaleType(ScaleType s) {}
    public void setImageBitmap(Bitmap b) { bitmap = b; } public void setImageDrawable(Object d) { if (d == null) bitmap = null; }
}`,
			"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.content.res.Resources; import android.os.Handler; import android.view.View; import android.widget.*;
import java.io.File; import java.util.concurrent.*;
public class GofastrActivity extends Context {
    final Handler main; final ExecutorService workers = Executors.newSingleThreadExecutor(r -> { Thread t = new Thread(r, "test-worker"); t.setDaemon(true); return t; });
    final PdfPreview.Coordinator pdfPreviews = new PdfPreview.Coordinator(); final Appearance appearance = new Appearance(); private final File cacheDir;
    public GofastrActivity(Context b, Handler m, File c) { super(b.service); main = m; cacheDir = c; PdfPreview.cleanTempFiles(c); PdfPrint.cleanTempFiles(c); }
    @Override public File getCacheDir() { return cacheDir; } public Resources getResources() { return new Resources(); }
    public LinearLayout column() { return new LinearLayout(this); } public LinearLayout row() { return new LinearLayout(this); }
    public TextView text(String v, int s) { TextView t = new TextView(this); t.setText(v); return t; }
    public Button button(String l, String id, View.OnClickListener fn) { Button b = new Button(this); b.setText(l); b.setOnClickListener(fn); return b; }
    public int dp(int s) { return s; } public static void identify(View v, String id) { v.tag = id; }
}`,
			"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*; import java.util.concurrent.*;
public class ParcelFileDescriptor implements Closeable {
    public static final int MODE_READ_ONLY = 0x10000000, MODE_READ_WRITE = 0x30000000;
    public static volatile int openCount; public CountDownLatch entered, proceed; public boolean failClose, failWrite;
    private final RandomAccessFile raf; public volatile boolean closed;
    private ParcelFileDescriptor(RandomAccessFile r) { raf = r; openCount++; }
    public static ParcelFileDescriptor open(File f, int m) throws IOException { return new ParcelFileDescriptor(new RandomAccessFile(f, m == MODE_READ_ONLY ? "r" : "rw")); }
    public FileDescriptor getFileDescriptor() throws IOException {
        if (entered != null) entered.countDown();
        if (proceed != null) { try { if (!proceed.await(5, TimeUnit.SECONDS)) throw new IOException("timeout"); } catch (InterruptedException e) { Thread.currentThread().interrupt(); throw new IOException(e); } }
        return failWrite ? new FileDescriptor() : raf.getFD();
    }
    @Override public void close() throws IOException { if (!closed) { closed = true; openCount--; raf.close(); if (failClose) throw new IOException("close failed"); } }
}`,
			"android/graphics/pdf/PdfRenderer.java": `package android.graphics.pdf;
import android.graphics.*; import android.os.ParcelFileDescriptor; import java.io.IOException; import java.util.concurrent.CountDownLatch;
public class PdfRenderer implements AutoCloseable {
    public static int[][] configuredPages = new int[][]{{612, 792}}; public static int overridePageCount = -1;
    public static boolean openSecurityError, openIoError;
    public static volatile int createdCount, activeRenderers, openPages, lastRenderMode;
    public static volatile CountDownLatch onRenderStart, renderGate; public static volatile boolean ignoreRenderInterrupt;
    private final ParcelFileDescriptor input; private boolean closed;
    public static void reset() { configuredPages = new int[][]{{612, 792}}; overridePageCount = -1; openSecurityError = openIoError = false; createdCount = activeRenderers = openPages = lastRenderMode = 0; onRenderStart = renderGate = null; ignoreRenderInterrupt = false; }
    public PdfRenderer(ParcelFileDescriptor in) throws IOException {
        createdCount++; if (openSecurityError) throw new SecurityException("password required"); if (openIoError) throw new IOException("corrupt pdf");
        input = in; activeRenderers++;
    }
    public int getPageCount() { return overridePageCount >= 0 ? overridePageCount : configuredPages.length; }
    public Page openPage(int i) { int[] d = configuredPages[i]; openPages++; return new Page(d[0], d[1]); }
    @Override public void close() { if (!closed) { closed = true; try { input.close(); } catch (IOException e) { throw new IllegalStateException(e); } finally { activeRenderers--; } } }
    public static final class Page implements AutoCloseable {
        public static final int RENDER_MODE_FOR_DISPLAY = 1; private final int w, h; private boolean closed;
        Page(int w, int h) { this.w = w; this.h = h; } public int getWidth() { return w; } public int getHeight() { return h; }
        public void render(Bitmap d, Rect c, Matrix m, int mode) {
            lastRenderMode = mode; CountDownLatch s = onRenderStart; if (s != null) s.countDown();
            CountDownLatch g = renderGate; if (g != null) for (;;) { try { g.await(); break; } catch (InterruptedException ignored) { if (!ignoreRenderInterrupt) { Thread.currentThread().interrupt(); break; } } }
        }
        @Override public void close() { if (!closed) { closed = true; openPages--; } }
    }
}`,
			"android/print/PageRange.java":       `package android.print; public class PageRange { public static final PageRange ALL_PAGES = new PageRange(); }`,
			"android/print/PrintAttributes.java": `package android.print; public class PrintAttributes {}`,
			"android/print/PrintDocumentInfo.java": `package android.print;
public class PrintDocumentInfo {
    public static final int CONTENT_TYPE_DOCUMENT = 0, PAGE_COUNT_UNKNOWN = -1;
    public final String name; public final int pageCount;
    PrintDocumentInfo(String n, int p) { name = n; pageCount = p; }
    public static final class Builder {
        private final String name; private int pageCount = PAGE_COUNT_UNKNOWN;
        public Builder(String n) { name = n; } public Builder setContentType(int t) { return this; }
        public Builder setPageCount(int c) { pageCount = c; return this; } public PrintDocumentInfo build() { return new PrintDocumentInfo(name, pageCount); }
    }
}`,
			"android/print/PrintDocumentAdapter.java": `package android.print;
import android.os.*;
public abstract class PrintDocumentAdapter {
    public static class LayoutResultCallback { public boolean finished, cancelled; public PrintDocumentInfo info; public void onLayoutFinished(PrintDocumentInfo i, boolean ch) { finished = true; info = i; } public void onLayoutCancelled() { cancelled = true; } }
    public static class WriteResultCallback { public boolean finished, cancelled; public CharSequence failed; public volatile int calls; public void onWriteFinished(PageRange[] p) { finished = true; calls++; } public void onWriteCancelled() { cancelled = true; calls++; } public void onWriteFailed(CharSequence e) { failed = e; calls++; } }
    public abstract void onLayout(PrintAttributes o, PrintAttributes n, CancellationSignal s, LayoutResultCallback c, Bundle e);
    public abstract void onWrite(PageRange[] p, ParcelFileDescriptor d, CancellationSignal s, WriteResultCallback c);
    public void onFinish() {}
}`,
			"android/print/PrintJob.java": `package android.print;
public class PrintJob {
    public boolean cancelled, failed, queued, started, completed, blocked;
    public void cancel() { cancelled = true; } public boolean isCancelled() { return cancelled; } public boolean isFailed() { return failed; }
    public boolean isQueued() { return queued; } public boolean isStarted() { return started; } public boolean isCompleted() { return completed; } public boolean isBlocked() { return blocked; }
}`,
			"android/print/PrintManager.java": `package android.print;
public class PrintManager {
    public String lastJobName; public PrintDocumentAdapter lastAdapter; public PrintJob lastJob;
    public PrintJob print(String n, PrintDocumentAdapter a, PrintAttributes at) { lastJobName = n; lastAdapter = a; return lastJob = new PrintJob(); }
}`,
		},
	))
	for _, scenario := range []string{"existing", "print-retry", "print-destination", "shared-cache", "retired-preview"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidPdfPrintFixture", scenario)
		})
	}
}

func TestAndroidPhotoSaveWiringAndManifest(t *testing.T) {
	t.Parallel()
	hello := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "hello", hello,
		`boolean pickPhotos = "available".equals(extensions.capabilities.get(PhotoLibrary.CAPABILITY))`,
		`|| "fallback".equals(extensions.capabilities.get(PhotoLibrary.CAPABILITY))`,
		`boolean savePhotos = PhotoLibrary.saveAvailable();`, `boolean pickMedia = services.supportsMediaPick();`,
		`if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");`,
		`else if (!caps.containsKey(PhotoLibrary.CAPABILITY)) caps.put(PhotoLibrary.CAPABILITY, "unavailable");`,
		`List<String> photoOperations = PhotoLibrary.mergeOperations(`, `if (!photoOperations.isEmpty()) operations.put(PhotoLibrary.CAPABILITY, photoOperations);`)
	assertNotContainsAny(t, "hello", hello, "getContentResolver", "MediaStore")
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`private final PhotoLibrary photoLibrary;`, `this.photoLibrary=new PhotoLibrary(host,host.workers);`,
		`else if(request.has("savePhoto")) {`, `photoLibrary.save(savePhoto, admittedAction && foreground, taskCallback(this::finish));`, `photoLibrary.dispose();`)
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "default native Android manifest", manifest)
	assertNotContainsAny(t, "manifest", string(manifest), "WRITE_EXTERNAL_STORAGE", "READ_EXTERNAL_STORAGE", "READ_MEDIA_IMAGES")
}

func TestAndroidPhotoSaveMediaStoreAndDispatch(t *testing.T) {
	t.Parallel()
	var jpegBuf, pngBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 14, 10))); err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("savePhoto")) {`, `            else if(request.has("extension")) {`)
	fixture := strings.NewReplacer(
		"__JPEG_B64__", base64.StdEncoding.EncodeToString(jpegBuf.Bytes()),
		"__PNG_B64__", base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		"// DISPATCH", dispatch,
	).Replace(`package dev.gofastr.nativeui;
import android.content.*; import android.graphics.BitmapFactory; import android.net.Uri; import android.os.Build; import android.provider.MediaStore; import android.util.Log;
import java.io.*; import java.util.*; import java.util.concurrent.*; import java.util.concurrent.atomic.AtomicReference; import java.util.function.Consumer; import org.json.JSONObject;
public class PhotoSaveChecks {
    static final String JPEG_B64 = "__JPEG_B64__", PNG_B64 = "__PNG_B64__";
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static final class FakeResolver extends ContentResolver {
        final Map<Uri, ContentValues> rows = new LinkedHashMap<>(); final Map<Uri, byte[]> stored = new LinkedHashMap<>();
        final List<Uri> deleted = new ArrayList<>(); final List<String> threadNames = new ArrayList<>();
        int nextId = 1, inserts, updates, deletes; boolean failMidWrite, failPublish, throwSecurity; CountDownLatch writeStarted, allowWriteFinish;
        void reset() { rows.clear(); stored.clear(); deleted.clear(); threadNames.clear(); inserts=updates=deletes=0; failMidWrite=failPublish=throwSecurity=false; writeStarted=allowWriteFinish=null; }
        @Override public synchronized Uri insert(Uri url, ContentValues v) {
            threadNames.add(Thread.currentThread().getName()); inserts++;
            if (throwSecurity) throw new SecurityException("denied " + v.get(MediaStore.Images.Media.DISPLAY_NAME));
            check(MediaStore.Images.Media.EXTERNAL_CONTENT_URI.equals(url) && Integer.valueOf(1).equals(v.get(MediaStore.Images.Media.IS_PENDING)) && "Pictures".equals(v.get(MediaStore.Images.Media.RELATIVE_PATH)), "insert values");
            Uri u = new Uri(url + "/" + (nextId++)); ContentValues c = new ContentValues(); c.map.putAll(v.map); rows.put(u, c); return u;
        }
        @Override public OutputStream openOutputStream(Uri u) throws IOException {
            check(rows.containsKey(u), "unknown uri"); ByteArrayOutputStream buf = new ByteArrayOutputStream();
            return new OutputStream() {
                @Override public void write(int b) throws IOException { write(new byte[]{(byte) b}, 0, 1); }
                @Override public void write(byte[] b, int o, int l) throws IOException {
                    if (writeStarted != null) writeStarted.countDown();
                    if (allowWriteFinish != null) { try { allowWriteFinish.await(5, TimeUnit.SECONDS); } catch (InterruptedException e) { Thread.currentThread().interrupt(); throw new IOException(e); } }
                    if (failMidWrite) { buf.write(b, o, Math.min(4, l)); throw new IOException("disk full " + u); }
                    buf.write(b, o, l);
                }
                @Override public void close() { synchronized (FakeResolver.this) { stored.put(u, buf.toByteArray()); } }
            };
        }
        @Override public synchronized int update(Uri u, ContentValues v, String w, String[] a) {
            updates++; if (failPublish) return 0; ContentValues r = rows.get(u); check(r != null && Integer.valueOf(0).equals(v.get(MediaStore.Images.Media.IS_PENDING)), "publish"); r.map.putAll(v.map); return 1;
        }
        @Override public synchronized int delete(Uri u, String w, String[] a) { deletes++; deleted.add(u); rows.remove(u); stored.remove(u); return 1; }
    }
    static final class Harness {
        final FakeResolver resolver = new FakeResolver(); final Context context = new Context(resolver);
        final ExecutorService workers = Executors.newSingleThreadExecutor(r -> new Thread(r, "photo-worker"));
        final PhotoLibrary photoLibrary = new PhotoLibrary(context, workers); boolean foreground = true;
        final AtomicReference<JSONObject> lastOutcome = new AtomicReference<>(); CountDownLatch latch;
        static JSONObject outcome(String s, String m) { return Services.outcome(s, m); }
        Consumer<JSONObject> taskCallback(Consumer<JSONObject> t) { return t; }
        void finish(JSONObject v) { lastOutcome.set(v); if (latch != null) latch.countDown(); }
        JSONObject dispatch(JSONObject request, boolean admittedAction) throws Exception {
            lastOutcome.set(null); latch = new CountDownLatch(1);
            if (false) {}
            // DISPATCH
            else throw new AssertionError("savePhoto branch not entered");
            check(latch.await(5, TimeUnit.SECONDS), "timeout"); return lastOutcome.get();
        }
        void shutdown() { photoLibrary.dispose(); workers.shutdownNow(); }
    }
    public static void main(String[] args) throws Exception {
        Build.VERSION.SDK_INT = 29;
        check(PhotoLibrary.saveAvailable() && PhotoLibrary.mergeOperations(null, false, true).equals(List.of("save"))
            && PhotoLibrary.mergeOperations(null, true, true).equals(List.of("library", "save")) && PhotoLibrary.mergeOperations(null, true, false).equals(List.of("library"))
            && PhotoLibrary.mergeOperations(null, false, false).isEmpty() && PhotoLibrary.mergeOperations(List.of("save"), false, true).equals(List.of("save")), "discovery");
        Build.VERSION.SDK_INT = 28; check(!PhotoLibrary.saveAvailable(), "API 28");
        Harness h = new Harness();
        try {
            JSONObject jpgReq = JSON.object("savePhoto", JSON.object("name", "sunset.jpg", "mediaType", "image/jpeg", "data", JPEG_B64));
            check("unsupported".equals(h.dispatch(jpgReq, true).optString("status")) && h.resolver.inserts == 0, "API 28 unsupported");
            Build.VERSION.SDK_INT = 34;
            check("cancelled".equals(h.dispatch(jpgReq, false).optString("status")) && h.resolver.inserts == 0, "unadmitted");
            h.foreground = false; check("cancelled".equals(h.dispatch(jpgReq, true).optString("status")) && h.resolver.inserts == 0, "backgrounded"); h.foreground = true;

            String mainT = Thread.currentThread().getName();
            JSONObject okJ = h.dispatch(jpgReq, true); Uri ju = h.resolver.rows.keySet().iterator().next();
            check("completed".equals(okJ.optString("status")) && okJ.optJSONObject("savePhoto").optBoolean("saved") && !okJ.has("uri") && !okJ.has("path") && !okJ.has("file")
                && h.resolver.inserts == 1 && h.resolver.updates == 1 && h.resolver.deletes == 0 && !mainT.equals(h.resolver.threadNames.get(0))
                && Integer.valueOf(0).equals(h.resolver.rows.get(ju).get(MediaStore.Images.Media.IS_PENDING)) && Arrays.equals(h.resolver.stored.get(ju), Base64.getMimeDecoder().decode(JPEG_B64)), "JPEG save");

            h.resolver.reset(); JSONObject okP = h.dispatch(JSON.object("savePhoto", JSON.object("name", "chart.png", "mediaType", "image/png", "data", PNG_B64)), true);
            Uri pu = h.resolver.rows.keySet().iterator().next();
            check("completed".equals(okP.optString("status")) && okP.optJSONObject("savePhoto").optBoolean("saved") && "image/png".equals(h.resolver.rows.get(pu).get(MediaStore.Images.Media.MIME_TYPE)) && Arrays.equals(h.resolver.stored.get(pu), Base64.getMimeDecoder().decode(PNG_B64)), "PNG save");

            h.resolver.reset(); h.resolver.failMidWrite = true; Log.errors.clear();
            JSONObject pf = h.dispatch(jpgReq, true);
            check("failed".equals(pf.optString("status")) && !pf.has("savePhoto") && h.resolver.inserts == 1 && h.resolver.updates == 0 && h.resolver.deletes == 1 && h.resolver.rows.isEmpty()
                && !pf.toString().contains(h.resolver.deleted.get(0).toString()) && Log.errors.equals(List.of("gofastr-native: photo library save failed")), "mid-write fail");

            h.resolver.reset(); h.resolver.failPublish = true;
            check("failed".equals(h.dispatch(jpgReq, true).optString("status")) && h.resolver.inserts == 1 && h.resolver.updates == 1 && h.resolver.deletes == 1 && h.resolver.rows.isEmpty(), "publish fail");

            h.resolver.reset(); h.resolver.throwSecurity = true; Log.errors.clear();
            JSONObject den = h.dispatch(jpgReq, true);
            check("denied".equals(den.optString("status")) && !den.toString().contains("sunset.jpg") && !den.has("savePhoto") && Log.errors.equals(List.of("gofastr-native: photo library save denied")), "denied");

            h.resolver.reset(); String junk = Base64.getEncoder().encodeToString("not-an-image".getBytes());
            for (JSONObject inv : new JSONObject[]{
                JSON.object("savePhoto", JSON.object("name", "bad.jpg", "mediaType", "image/jpeg", "data", junk)),
                JSON.object("savePhoto", JSON.object("name", "bad.png", "mediaType", "image/jpeg", "data", JPEG_B64)),
                JSON.object("savePhoto", JSON.object("name", "../escape.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
                JSON.object("savePhoto", JSON.object("name", "dir/photo.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
                JSON.object("savePhoto", JSON.object("name", "bad.jpg", "mediaType", "image/jpeg", "data", PNG_B64)),
                JSON.object("savePhoto", JSON.object("name", "bad\u0000.jpg", "mediaType", "image/jpeg", "data", JPEG_B64)),
            }) check("failed".equals(h.dispatch(inv, true).optString("status")), "invalid: " + inv);
            BitmapFactory.fullDecodeCalls = 0; BitmapFactory.forceOversized = true;
            try { check("failed".equals(h.dispatch(jpgReq, true).optString("status")) && BitmapFactory.fullDecodeCalls == 0, "oversized"); } finally { BitmapFactory.forceOversized = false; }
            BitmapFactory.forceCorruptFullDecode = true;
            try { check("failed".equals(h.dispatch(jpgReq, true).optString("status")), "corrupt decode"); } finally { BitmapFactory.forceCorruptFullDecode = false; }
            check(h.resolver.inserts == 0, "invalid untouched MediaStore");

            h.resolver.reset(); h.resolver.writeStarted = new CountDownLatch(1); h.resolver.allowWriteFinish = new CountDownLatch(1);
            h.lastOutcome.set(null); h.latch = new CountDownLatch(1); h.photoLibrary.save(jpgReq.optJSONObject("savePhoto"), true, h::finish);
            check(h.resolver.writeStarted.await(5, TimeUnit.SECONDS), "started"); h.photoLibrary.dispose(); h.resolver.allowWriteFinish.countDown();
            h.workers.shutdown(); check(h.workers.awaitTermination(5, TimeUnit.SECONDS) && h.resolver.deletes == 1 && h.resolver.rows.isEmpty() && h.lastOutcome.get() == null, "dispose mid-write");
        } finally { h.shutdown(); }
    }
}`)
	runAndroidJavac(t, androidFiles(
		androidStubs("json", "services", "os", "util", "bitmap"),
		androidRenderSources(t, "PhotoLibrary.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/PhotoSaveChecks.java": fixture,
			"android/content/ContentValues.java":        androidSDKStubGroups["content-base"]["android/content/ContentValues.java"],
			"android/net/Uri.java":                      `package android.net; public class Uri { public final String value; public Uri(String v) { value = v; } public String toString(){return value;} public boolean equals(Object o){return o instanceof Uri && value.equals(((Uri)o).value);} public int hashCode(){return value.hashCode();} }`,
			"android/provider/MediaStore.java":          `package android.provider; import android.net.Uri; public class MediaStore { public static class Images { public static class Media { public static final Uri EXTERNAL_CONTENT_URI = new Uri("content://media/external/images/media"); public static final String DISPLAY_NAME = "_display_name", MIME_TYPE = "mime_type", RELATIVE_PATH = "relative_path", IS_PENDING = "is_pending"; } } }`,
			"android/content/ContentResolver.java":      `package android.content; import android.net.Uri; import java.io.*; public class ContentResolver { public Uri insert(Uri u, ContentValues v){throw new UnsupportedOperationException();} public OutputStream openOutputStream(Uri u) throws IOException{throw new UnsupportedOperationException();} public int update(Uri u, ContentValues v, String w, String[] a){throw new UnsupportedOperationException();} public int delete(Uri u, String w, String[] a){throw new UnsupportedOperationException();} }`,
			"android/content/Context.java":              `package android.content; public class Context { private final ContentResolver r; public Context(ContentResolver r) { this.r = r; } public ContentResolver getContentResolver() { return r; } }`,
			"android/graphics/BitmapFactory.java": `package android.graphics;
import java.io.ByteArrayInputStream; import javax.imageio.ImageIO; import java.awt.image.BufferedImage;
public class BitmapFactory {
    public static boolean forceOversized, forceCorruptFullDecode; public static int fullDecodeCalls;
    public static class Options { public boolean inJustDecodeBounds; public int outWidth, outHeight; public String outMimeType; }
    public static Bitmap decodeByteArray(byte[] d, int o, int l, Options opts) {
        if (!opts.inJustDecodeBounds) fullDecodeCalls++;
        if (forceOversized) { opts.outWidth = opts.outHeight = 4096; opts.outMimeType = "image/jpeg"; return opts.inJustDecodeBounds ? null : new Bitmap(16, 12); }
        try {
            BufferedImage img = ImageIO.read(new ByteArrayInputStream(d, o, l));
            if (img == null) { opts.outWidth = opts.outHeight = -1; return null; }
            opts.outWidth = img.getWidth(); opts.outHeight = img.getHeight();
            if (l >= 8 && (d[o] & 0xFF) == 0x89 && d[o+1] == 'P') opts.outMimeType = "image/png";
            else if (l >= 3 && (d[o] & 0xFF) == 0xFF && (d[o+1] & 0xFF) == 0xD8) opts.outMimeType = "image/jpeg";
            return opts.inJustDecodeBounds ? null : new Bitmap(img.getWidth(), img.getHeight());
        } catch (Exception e) { opts.outWidth = opts.outHeight = -1; return null; }
    }
    public static Bitmap decodeByteArray(byte[] d, int o, int l) {
        if (forceCorruptFullDecode) { fullDecodeCalls++; return null; }
        return decodeByteArray(d, o, l, new Options());
    }
}`,
		},
	), "dev.gofastr.nativeui.PhotoSaveChecks")
}

func TestAndroidPhotoSaveConnectLegacyHello(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "PhotoSaveHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = avail("photos/v1", "lifecycle/v1");
        Map<String, List<String>> ops = Map.of("photos/v1", List.of("save"), "deviceinfo/v1", List.of("info", "battery"));
        var m = new PhotoSaveHelloChecks(); JSONObject a = m.connect(caps, ops);
        check(m.calls == 1 && "available".equals(a.getJSONObject("capabilities").get("photos/v1")) && List.of("save").equals(a.getJSONObject("operations").get("photos/v1")), "modern");
        var mid = new PhotoSaveHelloChecks().rc("lifecycle/v1"); JSONObject ma = mid.connect(caps, ops);
        check(mid.calls == 2 && "available".equals(ma.getJSONObject("capabilities").get("photos/v1")) && List.of("save").equals(ma.getJSONObject("operations").get("photos/v1")), "mid");
        var l0 = new PhotoSaveHelloChecks().ro(); JSONObject la = l0.connect(caps, ops);
        check(l0.calls == 2 && !la.has("operations") && "unavailable".equals(la.getJSONObject("capabilities").get("photos/v1")), "legacy save-only");
        var lp = new PhotoSaveHelloChecks().ro(); JSONObject lpa = lp.connect(caps, Map.of("photos/v1", List.of("library", "save"), "deviceinfo/v1", List.of("info", "battery")));
        check(lp.calls == 2 && !lpa.has("operations") && "available".equals(lpa.getJSONObject("capabilities").get("photos/v1")), "legacy lib+save");
    }`)
}

func TestAndroidMediaPickerWiringAndManifest(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "hello", hello, `boolean pickMedia = services.supportsMediaPick();`, `if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");`, `PhotoLibrary.mergeOperations(`, `pickPhotos, savePhotos, pickMedia);`)
	assertNotContainsAny(t, "hello", hello, "getContentResolver", "MediaStore")
	assertContainsAll(t, "GofastrActivity.java", activity, `if (!foreground && files != null && (files.has("multiPick") || files.has("folderPick") || files.has("mediaPick")))`)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`private final MediaPicker mediaPicker;`, `boolean supportsMediaPick() { return fileBridge != null && MediaPicker.available(host); }`,
		`void fileSettled(String id) { multiImport.settled(id); mediaPicker.settled(id); }`, `JSONObject media=outcome.optJSONObject("media");`,
		`if(media!=null)GofastrActivity.put(outcome,"media",media);`, `if (request.has("mediaPick")) {`,
		`mediaPicker.start(id, request.optJSONObject("mediaPick"), admittedAction && foreground, owner, taskCallback(this::finish));`,
		`if(mediaPicker.cancelCopy())return true;`, `mediaPicker.resume();`, `mediaPicker.pause();`, `mediaPicker.ownerLost(owner);`,
		`mediaPicker.dispose();`, `if (!mediaPicker.onActivityResult(status, data)) {`)
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	wellFormed(t, "default native Android manifest", manifest)
	assertNotContainsAny(t, "manifest", string(manifest), "WRITE_EXTERNAL_STORAGE", "READ_EXTERNAL_STORAGE", "READ_MEDIA_IMAGES", "READ_MEDIA_VIDEO", "READ_MEDIA_VISUAL_USER_SELECTED")
}

func TestAndroidMediaPickerLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "MediaPickerHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> caps = avail("photos/v1", "files/v1", "lifecycle/v1");
        Map<String, List<String>> allOps = Map.of("photos/v1", List.of("library", "save", "pick-media"), "files/v1", List.of("stream"), "deviceinfo/v1", List.of("info", "battery"));
        var m = new MediaPickerHelloChecks();
        check(List.of("library", "save", "pick-media").equals(m.connect(caps, allOps).getJSONObject("operations").get("photos/v1")) && m.calls == 1, "modern");
        for (var p : List.of(new MediaPickerHelloChecks().rop("photos/v1", "pick-media"), new MediaPickerHelloChecks().rgop("photos/v1", "pick-media"),
                new MediaPickerHelloChecks().errOp("photos/v1", "nativeui: media pick requires streamed files", "pick-media"), new MediaPickerHelloChecks().rc("lifecycle/v1"))) {
            JSONObject d = p.connect(caps, allOps);
            check(p.calls == 2 && "available".equals(d.getJSONObject("capabilities").get("photos/v1")) && List.of("library", "save").equals(d.getJSONObject("operations").get("photos/v1")), "drop");
        }
        Map<String, List<String>> savePick = Map.of("photos/v1", List.of("save", "pick-media"), "files/v1", List.of("stream"), "deviceinfo/v1", List.of("info", "battery"));
        var sp = new MediaPickerHelloChecks().rop("photos/v1", "pick-media"); JSONObject sd = sp.connect(caps, savePick);
        check(sp.calls == 2 && "available".equals(sd.getJSONObject("capabilities").get("photos/v1")) && List.of("save").equals(sd.getJSONObject("operations").get("photos/v1")), "save+pick");
        Map<String, List<String>> pickOnly = Map.of("photos/v1", List.of("pick-media"), "files/v1", List.of("stream"), "deviceinfo/v1", List.of("info", "battery"));
        for (var op : List.of(new MediaPickerHelloChecks().rop("photos/v1", "pick-media"), new MediaPickerHelloChecks().rc("lifecycle/v1"))) {
            JSONObject od = op.connect(caps, pickOnly);
            check(op.calls == 2 && "unavailable".equals(od.getJSONObject("capabilities").get("photos/v1")) && !od.getJSONObject("operations").has("photos/v1"), "pick-only");
        }
        JSONObject leg1 = new MediaPickerHelloChecks().ro().connect(caps, savePick), leg2 = new MediaPickerHelloChecks().ro().connect(caps, allOps);
        check(!leg1.has("operations") && "unavailable".equals(leg1.getJSONObject("capabilities").get("photos/v1")) && !leg2.has("operations") && "available".equals(leg2.getJSONObject("capabilities").get("photos/v1")), "pre-ops");
    }`)
}

func TestAndroidMediaPickerBehaviorJVM(t *testing.T) {
	t.Parallel()
	var jpgBuf, pngBuf, bigPngBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, image.NewRGBA(image.Rect(0, 0, 16, 12)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 14, 10))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&bigPngBuf, image.NewRGBA(image.Rect(0, 0, 128, 96))); err != nil {
		t.Fatal(err)
	}
	webpBytes := make([]byte, 30)
	copy(webpBytes[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webpBytes[4:8], 22)
	copy(webpBytes[8:12], "WEBP")
	copy(webpBytes[12:16], "VP8X")
	binary.LittleEndian.PutUint32(webpBytes[16:20], 10)
	webpBytes[24] = 255
	webpBytes[27] = 127
	mp4Bytes := make([]byte, 24)
	binary.BigEndian.PutUint32(mp4Bytes[0:4], 24)
	copy(mp4Bytes[4:8], "ftyp")
	copy(mp4Bytes[8:12], "isom")
	copy(mp4Bytes[16:20], "isom")
	copy(mp4Bytes[20:24], "mp42")
	movBytes := make([]byte, 20)
	binary.BigEndian.PutUint32(movBytes[0:4], 20)
	copy(movBytes[4:8], "ftyp")
	copy(movBytes[8:12], "qt  ")
	copy(movBytes[16:20], "qt  ")
	webmBytes := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01, 0x42, 0xF2, 0x81, 0x04, 0x42, 0xF3, 0x81, 0x08, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', 0x42, 0x87, 0x81, 0x04, 0x42, 0x85, 0x81, 0x02}

	fixture := strings.NewReplacer(
		"__JPG_B64__", base64.StdEncoding.EncodeToString(jpgBuf.Bytes()),
		"__PNG_B64__", base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		"__BIG_PNG_B64__", base64.StdEncoding.EncodeToString(bigPngBuf.Bytes()),
		"__WEBP_B64__", base64.StdEncoding.EncodeToString(webpBytes),
		"__MP4_B64__", base64.StdEncoding.EncodeToString(mp4Bytes),
		"__MOV_B64__", base64.StdEncoding.EncodeToString(movBytes),
		"__WEBM_B64__", base64.StdEncoding.EncodeToString(webmBytes),
	).Replace(androidMediaPickerFixture)

	output := runAndroidJavac(t, androidFiles(
		androidMultiImportStubs(),
		androidStubs("services", "util", "bitmap"),
		androidRenderSources(t, "MediaPicker.java", "PhotoLibrary.java", "MultiImport.java", "FolderImport.java", "SimpleFoldTable.java", "StreamFiles.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidMediaPickerChecks.java": fixture,
			"android/content/ContentValues.java":                 androidSDKStubGroups["content-base"]["android/content/ContentValues.java"],
			"android/provider/MediaStore.java":                   `package android.provider; import android.net.Uri; public class MediaStore { public static final String ACTION_PICK_IMAGES = "android.provider.action.PICK_IMAGES", EXTRA_PICK_IMAGES_MAX = "android.provider.extra.PICK_IMAGES_MAX"; public static int maxLimit = 100; public static int getPickImagesMaxLimit(){return maxLimit;} public static class Images { public static class Media { public static final Uri EXTERNAL_CONTENT_URI = new Uri("content", "media/external/images/media"); public static final String DISPLAY_NAME="_display_name", MIME_TYPE="mime_type", RELATIVE_PATH="relative_path", IS_PENDING="is_pending"; } } }`,
			"android/media/MediaMetadataRetriever.java":          `package android.media; import android.content.Context; import android.net.Uri; import java.io.IOException; public class MediaMetadataRetriever implements AutoCloseable { public static final int METADATA_KEY_DURATION=9, METADATA_KEY_VIDEO_WIDTH=18, METADATA_KEY_VIDEO_HEIGHT=19, METADATA_KEY_VIDEO_ROTATION=24; public void setDataSource(Context c, Uri u){} public String extractMetadata(int k){return null;} public void release() throws IOException{} public void close() throws IOException{} }`,
			"android/graphics/BitmapFactory.java":                `package android.graphics; public class BitmapFactory { public static class Options { public boolean inJustDecodeBounds; public int outWidth, outHeight; public String outMimeType; } public static Bitmap decodeByteArray(byte[] d, int o, int l, Options p){return null;} public static Bitmap decodeByteArray(byte[] d, int o, int l){return null;} }`,
			"android/content/pm/PackageManager.java":             `package android.content.pm; import android.content.Intent; @FunctionalInterface public interface PackageManager { Object resolve(Intent intent); }`,
			"android/content/ContentResolver.java":               `package android.content; import android.content.res.AssetFileDescriptor; import android.database.Cursor; import android.net.Uri; import android.os.*; import java.io.*; public class ContentResolver { public static final String SCHEME_CONTENT="content"; public Cursor query(Uri u,String[] p,String s,String[] a,String o,CancellationSignal sig){return null;} public String getType(Uri u){return null;} public AssetFileDescriptor openAssetFileDescriptor(Uri u,String m,CancellationSignal sig) throws IOException{return null;} public ParcelFileDescriptor openFileDescriptor(Uri u,String m,CancellationSignal sig) throws IOException{return null;} public Uri insert(Uri u,ContentValues v){return null;} public OutputStream openOutputStream(Uri u) throws IOException{return null;} public int update(Uri u,ContentValues v,String w,String[] a){return 0;} public int delete(Uri u,String w,String[] a){return 0;} }`,
			"android/content/Context.java":                       `package android.content; import android.content.pm.PackageManager; public class Context { private final PackageManager pm; public Context(PackageManager p){pm=p;} public PackageManager getPackageManager(){return pm;} public ContentResolver getContentResolver(){return null;} }`,
			"android/content/Intent.java": `package android.content;
import android.content.pm.PackageManager; import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT", ACTION_OPEN_DOCUMENT_TREE = "android.intent.action.OPEN_DOCUMENT_TREE",
        ACTION_GET_CONTENT = "android.intent.action.GET_CONTENT", CATEGORY_OPENABLE = "android.intent.category.OPENABLE",
        EXTRA_ALLOW_MULTIPLE = "android.intent.extra.ALLOW_MULTIPLE", EXTRA_MIME_TYPES = "android.intent.extra.MIME_TYPES", EXTRA_TITLE = "android.intent.extra.TITLE";
    public final String action; public final Set<String> categories = new LinkedHashSet<>(); public final Map<String, Object> extras = new LinkedHashMap<>();
    public String type; public Uri data; public ClipData clipData;
    public Intent(String a) { action = a; }
    public Intent addCategory(String c) { categories.add(c); return this; } public Intent setType(String t) { type = t; return this; }
    public Intent putExtra(String k, boolean v) { extras.put(k, v); return this; } public Intent putExtra(String k, int v) { extras.put(k, v); return this; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; } public Intent putExtra(String k, String[] v) { extras.put(k, v); return this; }
    public Uri getData() { return data; } public ClipData getClipData() { return clipData; }
    public Object resolveActivity(PackageManager pm) { return pm == null ? null : pm.resolve(this); }
    public static String normalizeMimeType(String t) { if (t == null) return null; String s = t.trim().toLowerCase(Locale.ROOT); int semi = s.indexOf(';'); if (semi >= 0) s = s.substring(0, semi).trim(); return s.isEmpty() ? null : s; }
    public static Intent withData(Uri u) { Intent i = new Intent("result"); i.data = u; return i; }
    public static Intent withClip(Uri... us) { Intent i = new Intent("result"); ClipData.Item[] it = new ClipData.Item[us.length]; for (int k = 0; k < us.length; k++) it[k] = new ClipData.Item(us[k]); i.clipData = new ClipData(it); return i; }
}`,
		},
	), "dev.gofastr.nativeui.AndroidMediaPickerChecks")

	var wireResult struct {
		Status string                  `json:"status"`
		Media  *photos.MediaPickResult `json:"media"`
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(output)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wireResult); err != nil {
		t.Fatalf("decode MediaPicker wire JSON: %v\nraw: %s", err, output)
	}
	if wireResult.Status != "completed" || wireResult.Media == nil || len(wireResult.Media.Items) != 6 {
		t.Fatalf("unexpected MediaPicker wire output: %+v", wireResult)
	}
	goReq := photos.MediaPickRequest{Title: "Choose media", Kinds: []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo}, MaxItems: 6, MaxItemBytes: 1 << 20, MaxTotalBytes: 4 << 20, MaxImageDimension: 256}
	stagedDir, id := t.TempDir(), "android-cross-check"
	transfer := filebridge.ClaimMultiImport(id, goReq.MaxItems, goReq.MaxItemBytes, goReq.MaxTotalBytes, goReq.AcceptFile)
	defer filebridge.Release(id)
	rawBytes := [][]byte{jpgBuf.Bytes(), pngBuf.Bytes(), webpBytes, mp4Bytes, movBytes, webmBytes}
	for i, item := range wireResult.Media.Items {
		if err := filebridge.BeginImport(id, stagedDir, item.Name, item.MediaType); err != nil {
			t.Fatalf("item %d BeginImport: %v", i, err)
		}
		if err := filebridge.WriteImport(id, rawBytes[i]); err != nil {
			t.Fatalf("item %d WriteImport: %v", i, err)
		}
		if err := filebridge.FinishImport(id); err != nil {
			t.Fatalf("item %d FinishImport: %v", i, err)
		}
	}
	if err := filebridge.FinishMultiImport(id); err != nil {
		t.Fatal(err)
	}
	handles := transfer.BorrowMultiImport()
	for i := range wireResult.Media.Items {
		wireResult.Media.Items[i].Handle = handles[i]
	}
	if err := goReq.Accept(*wireResult.Media); err != nil {
		t.Fatalf("Go MediaPickRequest.Accept rejected Android MediaPicker output: %v", err)
	}
}

const androidMediaPickerFixture = `package dev.gofastr.nativeui;
import android.app.Activity; import android.content.*; import android.content.pm.PackageManager; import android.content.res.AssetFileDescriptor;
import android.database.Cursor; import android.net.Uri; import android.os.*; import android.provider.MediaStore; import org.json.*;
import java.io.*; import java.nio.charset.StandardCharsets; import java.util.*; import java.util.function.Predicate;
public final class AndroidMediaPickerChecks {
    static final byte[] JPG = Base64.getDecoder().decode("__JPG_B64__"), PNG = Base64.getDecoder().decode("__PNG_B64__"), BIG_PNG = Base64.getDecoder().decode("__BIG_PNG_B64__"),
        WEBP = Base64.getDecoder().decode("__WEBP_B64__"), MP4 = Base64.getDecoder().decode("__MP4_B64__"), MOV = Base64.getDecoder().decode("__MOV_B64__"), WEBM = Base64.getDecoder().decode("__WEBM_B64__");
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static JSONObject pickJson(String t, List<String> k, int maxI, long maxB, long maxT, int maxD) {
        JSONObject o = JSON.object("title", t, "kinds", new JSONArray(k), "maxItems", maxI, "maxItemBytes", maxB, "maxTotalBytes", maxT);
        if (maxD != 0) o.put("maxImageDimension", maxD); return o;
    }
    static final class StreamedFile { final String name, mediaType; final ByteArrayOutputStream data = new ByteArrayOutputStream(); boolean finished; StreamedFile(String n, String m) { name=n; mediaType=m; } }
    static final class FakeBridge implements StreamFiles.Bridge {
        final int chunkSize; final List<StreamedFile> files = new ArrayList<>(); final List<String> cancelledIds = new ArrayList<>(), releasedIds = new ArrayList<>();
        StreamedFile open; int finishMultiCalls;
        FakeBridge(int c) { chunkSize = c; }
        @Override public int chunkSize() { return chunkSize; }
        @Override public void beginImport(String id, String d, String n, String mt) throws Exception { if (open != null) throw new IOException("open"); open = new StreamedFile(n, mt); files.add(open); }
        @Override public void writeImport(String id, byte[] b, int c) throws Exception { if (open == null) throw new IOException("no open"); open.data.write(b, 0, c); }
        @Override public void finishImport(String id) throws Exception { if (open == null) throw new IOException("no open"); open.finished = true; open = null; }
        @Override public void finishMultiImport(String id) throws Exception { if (open != null || files.isEmpty()) throw new IOException("bad finish"); finishMultiCalls++; }
        @Override public int readExport(String id, byte[] b) { throw new UnsupportedOperationException(); }
        @Override public void cancel(String id) { cancelledIds.add(id); }
        @Override public void release(String id) { releasedIds.add(id); files.clear(); open = null; }
    }
    static final class ProviderItem {
        final String name, mime; final byte[] bytes; final long cursorSize, afdSize; final MediaPicker.VideoMetadata videoMeta;
        ProviderItem(String n, String m, byte[] b, long cs, long as, MediaPicker.VideoMetadata vm) { name=n; mime=m; bytes=b; cursorSize=cs; afdSize=as; videoMeta=vm; }
        static ProviderItem of(String n, String m, byte[] b) { return new ProviderItem(n, m, b, b.length, b.length, null); }
        static ProviderItem video(String n, String m, byte[] b, MediaPicker.VideoMetadata vm) { return new ProviderItem(n, m, b, b.length, b.length, vm); }
    }
    static final class FakeResolver extends ContentResolver {
        final Map<Uri, ProviderItem> items = new LinkedHashMap<>(); int openCalls;
        void put(Uri u, ProviderItem i) { items.put(u, i); }
        @Override public Cursor query(Uri u, String[] p, String s, String[] a, String o, CancellationSignal sig) { if (sig != null && sig.isCanceled()) throw new OperationCanceledException(); ProviderItem i = items.get(u); return i == null ? null : new Cursor(i.name, i.cursorSize); }
        @Override public String getType(Uri u) { ProviderItem i = items.get(u); return i == null ? null : i.mime; }
        @Override public AssetFileDescriptor openAssetFileDescriptor(Uri u, String m, CancellationSignal sig) throws IOException {
            if (sig != null && sig.isCanceled()) throw new OperationCanceledException(); openCalls++;
            ProviderItem i = items.get(u); return i == null ? null : new AssetFileDescriptor(i.afdSize, new ByteArrayInputStream(i.bytes), new ParcelFileDescriptor());
        }
    }
    static final class FakeHost implements MediaPicker.Host {
        final FakeResolver resolver; final Deque<Runnable> workers = new ArrayDeque<>(), main = new ArrayDeque<>(); final List<Intent> launched = new ArrayList<>();
        Predicate<Object> canCopy = o -> true; RuntimeException launchError; int sdkInt = 34, pickMaxLimit = 100, progressShown, progressDismissed; boolean photoPickerAvailable = true; Runnable cancelAction;
        FakeHost(FakeResolver r) { resolver = r; }
        @Override public void launchPicker(Intent i) { if (launchError != null) throw launchError; launched.add(i); }
        @Override public boolean canCopyFor(Object o) { return canCopy.test(o); }
        @Override public Runnable showProgress(String t, Runnable oc) { progressShown++; cancelAction = oc; boolean[] d = {false}; return () -> { if (!d[0]) { d[0] = true; progressDismissed++; } }; }
        @Override public ContentResolver contentResolver() { return resolver; } @Override public String cacheDirectory() { return "/cache"; }
        @Override public void runOnWorker(Runnable r) { workers.add(r); } @Override public void runOnMain(Runnable r) { main.add(r); }
        @Override public int sdkInt() { return sdkInt; } @Override public int pickImagesMaxLimit() { return pickMaxLimit; } @Override public boolean photoPickerAvailable() { return photoPickerAvailable; }
        @Override public MediaPicker.VideoMetadata probeVideoMetadata(Uri u) { ProviderItem i = resolver.items.get(u); return i == null ? null : i.videoMeta; }
        void drain() { while (!workers.isEmpty() || !main.isEmpty()) { while (!workers.isEmpty()) workers.remove().run(); while (!main.isEmpty()) main.remove().run(); } }
    }
    static void testIntentsAndDiscovery() {
        Build.VERSION.SDK_INT = 34;
        Context wp = new Context(i -> MediaStore.ACTION_PICK_IMAGES.equals(i.action) ? new Object() : null), wg = new Context(i -> Intent.ACTION_GET_CONTENT.equals(i.action) ? new Object() : null), wn = new Context(i -> null);
        check(MediaPicker.available(wp) && MediaPicker.available(wg) && !MediaPicker.available(wn), "API 34 avail");
        Build.VERSION.SDK_INT = 32; check(!MediaPicker.photoPickerAvailable(wp) && MediaPicker.available(wg), "API 32 avail"); Build.VERSION.SDK_INT = 34;
        var pReq = MediaPicker.Request.parse(pickJson("Photos", List.of("photo"), 5, 1024, 4096, 0));
        var vReq = MediaPicker.Request.parse(pickJson("Videos", List.of("video"), 10, 1024, 4096, 0));
        var mReq = MediaPicker.Request.parse(pickJson("Mixed", List.of("photo", "video"), 4, 1024, 4096, 0));
        var sReq = MediaPicker.Request.parse(pickJson("One", List.of("photo"), 1, 1024, 1024, 0));
        Intent ip = MediaPicker.pickerIntent(pReq, 33, 100, true), iv = MediaPicker.pickerIntent(vReq, 34, 6, true), im = MediaPicker.pickerIntent(mReq, 34, 100, true), is = MediaPicker.pickerIntent(sReq, 33, 100, true);
        check(MediaStore.ACTION_PICK_IMAGES.equals(ip.action) && "image/*".equals(ip.type) && Integer.valueOf(5).equals(ip.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 33 photo");
        check(MediaStore.ACTION_PICK_IMAGES.equals(iv.action) && "video/*".equals(iv.type) && Integer.valueOf(6).equals(iv.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 34 video clamp");
        check(MediaStore.ACTION_PICK_IMAGES.equals(im.action) && im.type == null && Integer.valueOf(4).equals(im.extras.get(MediaStore.EXTRA_PICK_IMAGES_MAX)), "API 34 mixed");
        check(!is.extras.containsKey(MediaStore.EXTRA_PICK_IMAGES_MAX), "single omits max");
        Intent ifb = MediaPicker.pickerIntent(mReq, 34, 100, false), ifbs = MediaPicker.pickerIntent(sReq, 34, 100, false);
        check(Intent.ACTION_GET_CONTENT.equals(ifb.action) && Boolean.TRUE.equals(ifb.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)) && Intent.ACTION_GET_CONTENT.equals(ifbs.action) && !ifbs.extras.containsKey(Intent.EXTRA_ALLOW_MULTIPLE), "fallback");
        for (int api : new int[]{24, 32}) {
            Intent s = MediaPicker.pickerIntent(sReq, api, 0, false), p = MediaPicker.pickerIntent(pReq, api, 0, false), v = MediaPicker.pickerIntent(vReq, api, 0, false), m = MediaPicker.pickerIntent(mReq, api, 0, false);
            check(Intent.ACTION_GET_CONTENT.equals(s.action) && s.categories.contains(Intent.CATEGORY_OPENABLE) && !s.extras.containsKey(Intent.EXTRA_ALLOW_MULTIPLE)
                && Boolean.TRUE.equals(p.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)) && Arrays.equals(new String[]{"image/*"}, (String[]) p.extras.get(Intent.EXTRA_MIME_TYPES))
                && Boolean.TRUE.equals(v.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)) && Arrays.equals(new String[]{"video/*"}, (String[]) v.extras.get(Intent.EXTRA_MIME_TYPES))
                && Boolean.TRUE.equals(m.extras.get(Intent.EXTRA_ALLOW_MULTIPLE)) && "*/*".equals(m.type) && Arrays.equals(new String[]{"image/*", "video/*"}, (String[]) m.extras.get(Intent.EXTRA_MIME_TYPES)), "API " + api);
        }
        check(PhotoLibrary.mergeOperations(null, false, true, true).equals(List.of("save", "pick-media")) && PhotoLibrary.mergeOperations(null, true, true, true).equals(List.of("library", "save", "pick-media")) && PhotoLibrary.mergeOperations(null, false, false, true).equals(List.of("pick-media")), "merge");
    }
    static JSONObject testOrderedMixedStreaming() {
        FakeResolver r = new FakeResolver(); Uri u1=Uri.content("media/1"), u2=Uri.content("media/2"), u3=Uri.content("media/3"), u4=Uri.content("media/4"), u5=Uri.content("media/5"), u6=Uri.content("media/6");
        r.put(u1, ProviderItem.of("1000000042", "image/jpeg", JPG)); r.put(u2, ProviderItem.of("chart.png", "image/png", PNG)); r.put(u3, ProviderItem.of("../evil/secret.webp", "image/webp", WEBP));
        r.put(u4, ProviderItem.video("clip.mp4", "video/mp4", MP4, new MediaPicker.VideoMetadata(1920, 1080, 4200))); r.put(u5, ProviderItem.video("movie.mov", "video/quicktime", MOV, new MediaPicker.VideoMetadata(1280, 720, 1500))); r.put(u6, ProviderItem.of("stream.webm", "application/octet-stream", WEBM));
        FakeBridge b = new FakeBridge(32); FakeHost h = new FakeHost(r); MediaPicker p = new MediaPicker(b, h); List<JSONObject> out = new ArrayList<>();
        p.start("mixed-1", pickJson("Choose media", List.of("photo", "video"), 6, 1 << 20, 4 << 20, 256), true, new Object(), out::add);
        p.pause(); check(p.busy() && out.isEmpty() && h.launched.size() == 1, "pause picking");
        check(p.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2, u3, u4, u5, u6)) && h.workers.isEmpty(), "wait resume");
        p.resume(); h.drain();
        JSONObject res = out.get(0); String js = res.toJson();
        check(out.size() == 1 && "completed".equals(res.optString("status")) && !res.has("message") && !js.contains("content://") && !js.contains("/cache") && !js.contains("evil") && b.finishMultiCalls == 1 && b.files.size() == 6, "mixed: " + res);
        String[] wantNames = {"1000000042.jpg", "chart.png", "photo-3.webp", "clip.mp4", "movie.mov", "stream.webm"};
        byte[][] wantBytes = {JPG, PNG, WEBP, MP4, MOV, WEBM};
        for (int i = 0; i < 6; i++) check(wantNames[i].equals(b.files.get(i).name) && Arrays.equals(wantBytes[i], b.files.get(i).data.toByteArray()), "item " + i);
        JSONArray items = res.optJSONObject("media").optJSONArray("items");
        check(items.length() == 6, "6 metadata items");
        check(items.optJSONObject(0).optInt("width", 0) == 16 && items.optJSONObject(0).optInt("height", 0) == 12, "jpg dims");
        check(items.optJSONObject(1).optInt("width", 0) == 14 && items.optJSONObject(1).optInt("height", 0) == 10, "png dims");
        check(items.optJSONObject(2).optInt("width", 0) == 256 && items.optJSONObject(2).optInt("height", 0) == 128, "webp dims");
        check(items.optJSONObject(3).optLong("durationMillis", 0) == 4200 && items.optJSONObject(3).optInt("width", 0) == 1920 && items.optJSONObject(3).optInt("height", 0) == 1080, "mp4 meta");
        p.settled("mixed-1"); return res;
    }
    static byte[] ftyp(String maj, String... c) {
        int sz = 16 + 4 * c.length; byte[] b = new byte[sz]; b[0]=(byte)(sz>>>24); b[1]=(byte)(sz>>>16); b[2]=(byte)(sz>>>8); b[3]=(byte)sz; b[4]='f'; b[5]='t'; b[6]='y'; b[7]='p';
        System.arraycopy(maj.getBytes(StandardCharsets.US_ASCII), 0, b, 8, 4);
        for (int i = 0; i < c.length; i++) System.arraycopy(c[i].getBytes(StandardCharsets.US_ASCII), 0, b, 16 + 4 * i, 4); return b;
    }
    static byte[] ebml(String dt) {
        byte[] d = dt.getBytes(StandardCharsets.US_ASCII), body = new byte[7 + d.length], out = new byte[12 + d.length];
        body[0]=0x42; body[1]=(byte)0x86; body[2]=(byte)0x81; body[3]=1; body[4]=0x42; body[5]=(byte)0x82; body[6]=(byte)(0x80|d.length); System.arraycopy(d, 0, body, 7, d.length);
        out[0]=0x1A; out[1]=0x45; out[2]=(byte)0xDF; out[3]=(byte)0xA3; out[4]=(byte)(0x80|body.length); System.arraycopy(body, 0, out, 5, body.length); return out;
    }
    static byte[] vp8x(int w, int h) {
        byte[] b = new byte[30]; b[0]='R'; b[1]='I'; b[2]='F'; b[3]='F'; b[4]=22; b[8]='W'; b[9]='E'; b[10]='B'; b[11]='P'; b[12]='V'; b[13]='P'; b[14]='8'; b[15]='X'; b[16]=10;
        int wm = w - 1, hm = h - 1; b[24]=(byte)wm; b[25]=(byte)(wm>>>8); b[26]=(byte)(wm>>>16); b[27]=(byte)hm; b[28]=(byte)(hm>>>8); b[29]=(byte)(hm>>>16); return b;
    }
    static byte[] jpegSof(int w, int h) { return new byte[]{(byte)0xFF,(byte)0xD8,(byte)0xFF,(byte)0xC0,0,0x0B,8,(byte)(h>>>8),(byte)h,(byte)(w>>>8),(byte)w,1,1,0x11,0,(byte)0xFF,(byte)0xD9}; }
    static void testContainerSniffingAndParity() {
        for (String br : new String[]{"isom", "mp42", "avc1", "M4V "}) { byte[] d = ftyp(br, "isom"); check("video/mp4".equals(MediaPicker.sniffMediaType(d, d.length)), br); }
        byte[] qt = ftyp("qt  ", "qt  "), w8 = {0x1A,0x45,(byte)0xDF,(byte)0xA3,1,0,0,0,0,0,0,0x0B,0x42,(byte)0x86,(byte)0x81,1,0x42,(byte)0x82,(byte)0x84,'w','e','b','m'};
        check("video/quicktime".equals(MediaPicker.sniffMediaType(qt, qt.length)) && "video/webm".equals(MediaPicker.sniffMediaType(WEBM, WEBM.length)) && "video/webm".equals(MediaPicker.sniffMediaType(w8, w8.length)), "qt/webm");
        byte[] tr = ftyp("isom", "mp42"); tr[3] = 32;
        for (byte[] bad : new byte[][]{ftyp("heic","mif1","heic"), ftyp("mif1","heic"), ftyp("avif","mif1","avif"), ftyp("M4A ","M4A ","isom"), ftyp("XXXX","isom"), ftyp("isom","heic"), ftyp("isom","avif"), ftyp("isom","mif1"), ftyp("isom","M4A "), tr, {0,0,0,12,'f','t','y','p','i','s','o','m'}, ebml("matroska"), {0x1A,0x45,(byte)0xDF,(byte)0xA3}, {0x1A,0x45,(byte)0xDF,(byte)0xA3,(byte)0x9F,0x42,(byte)0x86,(byte)0x81,1,0x42,(byte)0x82,(byte)0x84,'w','e','b','m'}, {0x1A,0x45,(byte)0xDF,(byte)0xA3,(byte)0x84,0x42,(byte)0x86,(byte)0x81,1}})
            check(MediaPicker.sniffMediaType(bad, bad.length) == null, "reject bad container");
    }
    static void expectRejectedPick(String id, List<String> kinds, int maxD, ProviderItem... items) {
        FakeResolver r = new FakeResolver(); Uri[] uris = new Uri[items.length];
        for (int i = 0; i < items.length; i++) { uris[i] = Uri.content("reject/" + id + "/" + i); r.put(uris[i], items[i]); }
        FakeBridge b = new FakeBridge(32); FakeHost h = new FakeHost(r); MediaPicker p = new MediaPicker(b, h); List<JSONObject> out = new ArrayList<>();
        p.start(id, pickJson("Pick", kinds, Math.max(2, items.length), 1 << 20, 4 << 20, maxD), true, new Object(), out::add);
        p.onActivityResult(Activity.RESULT_OK, items.length == 1 ? Intent.withData(uris[0]) : Intent.withClip(uris)); p.resume(); h.drain();
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status")) && !out.get(0).has("media") && b.finishMultiCalls == 0 && b.releasedIds.contains(id) && b.files.isEmpty(), id + ": " + out);
    }
    static void testRejectionsAndCleanup() {
        List<String> pv = List.of("photo", "video"), po = List.of("photo");
        expectRejectedPick("heic-mixed", pv, 0, ProviderItem.of("p.heic", "image/heic", ftyp("heic", "mif1", "heic")));
        expectRejectedPick("mif1-mixed", pv, 0, ProviderItem.of("p.heif", "image/heif", ftyp("mif1", "heic")));
        expectRejectedPick("avif-mixed", pv, 0, ProviderItem.of("p.avif", "image/avif", ftyp("avif", "mif1", "avif")));
        expectRejectedPick("m4a-mixed", pv, 0, ProviderItem.of("s.m4a", "audio/mp4", ftyp("M4A ", "M4A ", "isom")));
        expectRejectedPick("unk-ftyp", pv, 0, ProviderItem.of("c.mp4", "video/mp4", ftyp("XXXX", "isom")));
        expectRejectedPick("mkv-mixed", pv, 0, ProviderItem.of("m.mkv", "video/x-matroska", ebml("matroska")));
        expectRejectedPick("ebml-stub", pv, 0, ProviderItem.of("s.webm", "video/webm", new byte[]{0x1A,0x45,(byte)0xDF,(byte)0xA3}));
        expectRejectedPick("trunc-jpg", po, 0, ProviderItem.of("t.jpg", "image/jpeg", new byte[]{(byte)0xFF,(byte)0xD8,(byte)0xFF}));
        expectRejectedPick("chunkless-webp", po, 0, ProviderItem.of("e.webp", "image/webp", new byte[]{'R','I','F','F',4,0,0,0,'W','E','B','P'}));
        expectRejectedPick("corrupt-png", po, 0, ProviderItem.of("b.png", "image/png", new byte[]{(byte)0x89,'P','N','G',13,10,26,10,0,0,0,0,'B','A','D','!'}));
        expectRejectedPick("huge-webp", po, 0, ProviderItem.of("h.webp", "image/webp", vp8x(16385, 16)));
        expectRejectedPick("huge-jpg", po, 0, ProviderItem.of("h.jpg", "image/jpeg", jpegSof(16385, 16)));
        expectRejectedPick("kind-mismatch", po, 0, ProviderItem.of("ok.jpg", "image/jpeg", JPG), ProviderItem.of("spoof.jpg", "image/jpeg", MP4));
        expectRejectedPick("non-media", pv, 0, ProviderItem.of("fake.jpg", "image/jpeg", "hello plain text".getBytes(StandardCharsets.UTF_8)));
        expectRejectedPick("big-dim", po, 64, ProviderItem.of("big.png", "image/png", BIG_PNG));
        {
            FakeResolver r = new FakeResolver(); Uri u1 = Uri.content("cap/1"), u2 = Uri.content("cap/2");
            r.put(u1, new ProviderItem("a.jpg", "image/jpeg", JPG, -1, AssetFileDescriptor.UNKNOWN_LENGTH, null));
            r.put(u2, new ProviderItem("b.png", "image/png", PNG, -1, AssetFileDescriptor.UNKNOWN_LENGTH, null));
            FakeBridge b = new FakeBridge(64); FakeHost h = new FakeHost(r); MediaPicker p = new MediaPicker(b, h); List<JSONObject> out = new ArrayList<>();
            p.start("total-cap", pickJson("Tight", po, 2, Math.max(JPG.length, PNG.length), JPG.length + PNG.length - 1, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withClip(u1, u2)); p.resume(); h.drain();
            check(out.size()==1 && "failed".equals(out.get(0).optString("status")) && b.finishMultiCalls==0 && b.releasedIds.contains("total-cap") && b.files.isEmpty(), "total-cap");
        }
        {
            FakeResolver r = new FakeResolver(); FakeBridge b = new FakeBridge(64); FakeHost h = new FakeHost(r); MediaPicker p = new MediaPicker(b, h); List<JSONObject> out = new ArrayList<>();
            p.start("over-count", pickJson("One", po, 1, 1<<20, 1<<20, 0), true, new Object(), out::add);
            p.onActivityResult(Activity.RESULT_OK, Intent.withClip(Uri.content("cnt/1"), Uri.content("cnt/2")));
            check(out.size()==1 && "failed".equals(out.get(0).optString("status")) && r.openCalls==0 && b.releasedIds.contains("over-count"), "over-count");
            out.clear(); p.start("cancel-1", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), true, new Object(), out::add); p.onActivityResult(Activity.RESULT_CANCELED, null);
            check(out.size()==1 && "cancelled".equals(out.get(0).optString("status")) && b.releasedIds.contains("cancel-1"), "cancel-1");
            out.clear(); p.start("empty-1", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), true, new Object(), out::add); p.onActivityResult(Activity.RESULT_OK, new Intent("empty"));
            check(out.size()==1 && "cancelled".equals(out.get(0).optString("status")) && b.releasedIds.contains("empty-1"), "empty-1");
        }
        {
            FakeResolver r = new FakeResolver(); Uri u = Uri.content("life/1"); r.put(u, ProviderItem.of("a.jpg", "image/jpeg", JPG));
            FakeBridge b = new FakeBridge(64); FakeHost h = new FakeHost(r); MediaPicker p = new MediaPicker(b, h); Object owner = new Object(); List<JSONObject> o1 = new ArrayList<>(), o2 = new ArrayList<>();
            p.start("unadmitted", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), false, owner, o1::add);
            check(o1.size()==1 && "cancelled".equals(o1.get(0).optString("status")) && b.releasedIds.contains("unadmitted"), "unadmitted");
            o1.clear(); p.start("active-1", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), true, owner, o1::add); p.start("active-2", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), true, owner, o2::add);
            check(o2.size()==1 && "failed".equals(o2.get(0).optString("status")) && b.releasedIds.contains("active-2"), "concurrent");
            p.onActivityResult(Activity.RESULT_OK, Intent.withData(u)); p.resume(); check(h.workers.size()==1 && h.progressShown==1, "copy scheduled");
            p.pause(); check(o1.size()==1 && "cancelled".equals(o1.get(0).optString("status")) && h.progressDismissed==1, "pause cancels");
            h.drain(); check(o1.size()==1 && !p.onActivityResult(Activity.RESULT_OK, Intent.withData(u)), "stale fenced");
            o1.clear(); p.start("disp-1", pickJson("Pick", po, 2, 1<<20, 2<<20, 0), true, owner, o1::add); p.onActivityResult(Activity.RESULT_OK, Intent.withData(u)); p.resume(); p.dispose(); h.drain();
            check(o1.isEmpty() && b.releasedIds.contains("disp-1"), "dispose");
        }
    }
    public static void main(String[] args) { testIntentsAndDiscovery(); testContainerSniffingAndParity(); JSONObject mixed = testOrderedMixedStreaming(); testRejectionsAndCleanup(); System.out.println(mixed.toJson()); }
}`
