package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidDocumentScanBuildGating(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidDocumentScan = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatalf("enabled=%t: %v", enabled, err)
		}
		if err := validateDeviceFeatures(a, "android-device"); err != nil {
			t.Fatalf("enabled=%t android-device: %v", enabled, err)
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wantHook := "protected boolean documentScanEnabled() { return true; }"
		if bytes.Contains(host, []byte(wantHook)) != enabled {
			t.Errorf("enabled=%t: unexpected documentScanEnabled override in NativeActivity", enabled)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android document scan manifest", manifest)
		if !bytes.Contains(manifest, []byte(`<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`)) {
			t.Error("manifest omits IMAGE_CAPTURE query")
		}
		if !bytes.Contains(manifest, []byte(`dev.gofastr.nativeui.TransferProvider`)) {
			t.Error("manifest omits TransferProvider")
		}
		if bytes.Contains(manifest, []byte(`android.permission.CAMERA`)) {
			t.Error("document scan should not add an unsolicited CAMERA manifest permission")
		}
		if enabled {
			withoutCamera := a
			withoutCamera.CameraUsage = ""
			if validateDeviceFeatures(withoutCamera, "android-emu") == nil {
				t.Fatal("document scan accepted with camera disabled")
			}
			if validateDeviceFeatures(a, "ios-sim") == nil || validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --android-document-scan")
			}
			webview := a
			webview.Renderer = "webview"
			if validateDeviceFeatures(webview, "android-emu") == nil {
				t.Fatal("WebView accepted --android-document-scan")
			}
		}
	}

	// CLI flag gating: doctor and desktop reject --android-document-scan; native Android dry-run accepts it.
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"doctor", "--platform", "android-emu", "--android-document-scan"}, &stdout, &stderr); code != 2 {
		t.Fatalf("doctor accepted --android-document-scan: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"build", "--platform", "windows", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--android-document-scan", "--dry-run"}, &stdout, &stderr); code != 2 {
		t.Fatalf("desktop accepted --android-document-scan: code=%d stderr=%s", code, &stderr)
	}
	stdout.Reset()
	stderr.Reset()
	outDir := filepath.Join(t.TempDir(), "unwritten")
	if code := run(context.Background(), []string{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/gallery/gallerynative", "--android-document-scan", "--out", outDir, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("native Android dry-run with --android-document-scan failed: code=%d stderr=%s", code, &stderr)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote output directory")
	}
}

func TestAndroidDocumentScanHostWiring(t *testing.T) {
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, start, end, call string
	}{
		{"capability advertisement", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `services.supportsDocumentScan()`},
		{"operation list", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `if (services.supportsDocumentScan()) fileOps.add("scan-document");`},
		{"protected screen lock", string(activity), "private void lockProtectedFrames()", "private void reopenLocked()", `services.cancelDocumentScan();`},
		{"files owner admission", string(activity), "private void apply(Frame ", "private void ack(", `services.files(id,response.optJSONObject("files"),admittedAction,f==current?f:null,`},
		{"show owner loss", string(activity), "private void show(Frame ", "private void toolbar()", `services.ownerLost(current);`},
		{"frame disposal owner loss", string(activity), "void dispose() {", "}", `services.ownerLost(this);`},
		{"Services files dispatch", string(services), "public void files(", "private void streamFiles(", `documentScan.start(id, scan.optLong("maxPages", -1), scan.optLong("maxBytes", -1), admittedAction, owner,`},
		{"Services back", string(services), "boolean back()", "void resume()", `documentScan.cancel()`},
		{"Services resume", string(services), "void resume()", "void pause()", `documentScan.resume();`},
		{"Services pause", string(services), "void pause()", "void stopped()", `documentScan.pause();`},
		{"Services ownerLost", string(services), "void ownerLost(", "void save(", `documentScan.ownerLost(owner);`},
		{"Services save", string(services), "void save(", "void dispose()", `documentScan.save(state);`},
		{"Services dispose", string(services), "void dispose()", "void activityResult(", `documentScan.dispose();`},
		{"Services activityResult", string(services), "void activityResult(", "void permissionsResult(", `if(documentScan.activityResult(code,status))return;`},
		{"Services permissionsResult", string(services), "void permissionsResult(", "\n}", `if(documentScan.permissionsResult(code,grants))return;`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.call) {
				t.Errorf("missing %q in %s", tc.call, section)
			}
		})
	}
}

func TestAndroidDocumentScanLegacyHelloAndServicesDispatch(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "    private JSONObject connect(", "    private JSONObject request(")
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	filesMethod := androidJavaSection(t, string(services), "    public void files(", "    private void streamFiles(")

	runAndroidJavaFixture(t, "DocumentScanHostChecks", `import java.io.*;
import java.util.*;
import java.util.function.Consumer;

public class DocumentScanHostChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class VideoPlayer { static final String CAPABILITY = "video/v1"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class PhotoLibrary { static final String CAPABILITY = "photos/v1"; static final String LIBRARY = "library"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(String json) {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { Object v = get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
        String optString(String key) { Object v = get(key); return v == null ? "" : v.toString(); }
        long optLong(String key, long fallback) { Object v = get(key); return v instanceof Number ? ((Number) v).longValue() : fallback; }
        int optInt(String key) { Object v = get(key); return v instanceof Number ? ((Number) v).intValue() : 0; }
    }
    static class JSONArray extends ArrayList<Object> {
        JSONArray() {}
        JSONArray(Collection<?> c) { super(c); }
        int length() { return size(); }
        String optString(int i) { return ""; }
    }
    static class JSON {
        static JSONObject object(Object... kv) {
            JSONObject o = new JSONObject();
            for (int i = 0; i < kv.length; i += 2) o.put((String) kv[i], kv[i + 1]);
            return o;
        }
        static JSONArray array(JSONObject o, String k) { return new JSONArray(); }
    }

    // Legacy hello checks against production GofastrActivity.connect
    static class HelloHost {
        int mode; // 0 = modern, 1 = old runtime rejects operations field, 2 = old runtime rejects lifecycle/v1
        int calls;
        JSONObject lastHello;

        JSONObject command(JSONObject req) throws Exception {
            calls++;
            lastHello = req.getJSONObject("hello");
            JSONObject ops = lastHello.optJSONObject("operations");
            JSONObject caps = lastHello.getJSONObject("capabilities");
            if (mode == 1 && ops != null) throw new Exception("nativeui: invalid command");
            if (mode == 2 && caps.has("lifecycle/v1")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
            }
            return JSON.object("connection", "c1");
        }
`+connect+`
    }

    // Services.files dispatch check against production Services.files
    static class FilesHost {
        interface ThrowingSupplier { JSONObject get() throws Exception; }
        static class Uri {}
        static class OpenableColumns { static final String DISPLAY_NAME = "name"; }
        static class Cursor implements Closeable {
            boolean moveToFirst() { return false; }
            String getString(int i) { return ""; }
            public void close() {}
        }
        static class ContentResolver {
            String getType(Uri u) { return null; }
            Cursor query(Uri u, String[] p, String s, String[] a, String o) { return null; }
            InputStream openInputStream(Uri u) { return null; }
            OutputStream openOutputStream(Uri u, String m) { return null; }
        }
        static class Extensions {
            interface Factory {}
            interface FileFactory extends Factory { void acquire(Object h, JSONObject p, Consumer<JSONObject> cb); }
            static Factory get(String name) { return null; }
        }
        static class Intent {
            static final String ACTION_OPEN_DOCUMENT = "open", ACTION_CREATE_DOCUMENT = "create", CATEGORY_OPENABLE = "openable", EXTRA_TITLE = "title";
            Intent(String a) {}
            Intent addCategory(String c) { return this; }
            Intent setType(String t) { return this; }
            void putExtra(String k, String v) {}
        }
        static class DocumentBookmarks {
            static boolean handles(JSONObject r) { return false; }
            void perform(String id, JSONObject r, boolean admitted, Object owner, Consumer<JSONObject> cb) {}
        }
        static class DocumentScan {
            String gotId;
            long gotMaxPages, gotMaxBytes;
            boolean gotAdmitted;
            Object gotOwner;
            void start(String id, long maxPages, long maxBytes, boolean admitted, Object owner, Consumer<String> settlement) {
                gotId = id; gotMaxPages = maxPages; gotMaxBytes = maxBytes; gotAdmitted = admitted; gotOwner = owner;
                settlement.accept("completed");
            }
        }
        static class Host {
            ContentResolver getContentResolver() { return new ContentResolver(); }
            void startActivityForResult(Intent i, int c) {}
        }
        static class Base64 { static final int DEFAULT = 0; static byte[] decode(String s, int f) { return new byte[0]; } }
        static class MultiImport {
            void start(String id, JSONObject pick, boolean admitted, Object owner, Consumer<JSONObject> cb) {}
        }
        static final int EXPORT = 402;
        final DocumentBookmarks bookmarks = new DocumentBookmarks();
        final DocumentScan documentScan = new DocumentScan();
        final MultiImport multiImport = new MultiImport();
        final Host host = new Host();
        boolean foreground = true;
        boolean fileTask;
        int activityCode;
        Consumer<Uri> picked;
        JSONObject settled;

        boolean begin(Consumer<JSONObject> cb) { return true; }
        void finish(JSONObject outcome) { settled = outcome; }
        void failed(Exception e) { throw new AssertionError(e); }
        void streamFiles(String id, JSONObject req) { throw new AssertionError("unexpected streamFiles"); }
        void choose(Intent i, Consumer<Uri> cb) { throw new AssertionError("unexpected choose"); }
        void background(ThrowingSupplier op) {}
        Consumer<JSONObject> taskCallback(Consumer<JSONObject> cb) { return cb; }
        static byte[] read(InputStream in, int max) { return new byte[0]; }
        static JSONObject document(String n, String t, byte[] b) { return new JSONObject(); }
`+filesMethod+`
    }

    public static void main(String[] args) throws Exception {
        Map<String,String> caps = new LinkedHashMap<>();
        caps.put("files/v1", "available");
        caps.put("lifecycle/v1", "available");
        caps.put("deviceinfo/v1", "available");
        Map<String,List<String>> ops = new LinkedHashMap<>();
        ops.put("files/v1", Arrays.asList("stream", "scan-document"));
        ops.put("deviceinfo/v1", Arrays.asList("info", "battery", "locale"));

        // Modern runtime receives files/v1 stream + scan-document.
        HelloHost modern = new HelloHost();
        modern.mode = 0;
        JSONObject reply = modern.connect(caps, ops);
        if (!"c1".equals(reply.optString("connection")) || modern.calls != 1) throw new AssertionError("modern hello failed");
        Object fileOps = modern.lastHello.getJSONObject("operations").get("files/v1");
        if (!Arrays.asList("stream", "scan-document").equals(fileOps)) throw new AssertionError("missing scan-document op: " + fileOps);

        // Legacy runtime rejecting operations field falls back without operations.
        HelloHost legacy = new HelloHost();
        legacy.mode = 1;
        reply = legacy.connect(caps, ops);
        if (!"c1".equals(reply.optString("connection")) || legacy.calls != 2 || legacy.lastHello.has("operations")) {
            throw new AssertionError("legacy hello fallback failed");
        }

        // Intermediate runtime rejecting lifecycle/v1 keeps files/v1 operations intact.
        HelloHost mid = new HelloHost();
        mid.mode = 2;
        reply = mid.connect(caps, ops);
        if (!"c1".equals(reply.optString("connection")) || mid.calls != 2
                || !Arrays.asList("stream", "scan-document").equals(mid.lastHello.getJSONObject("operations").get("files/v1"))) {
            throw new AssertionError("intermediate hello lost files/v1 operations");
        }

        // Production Services.files routes documentScan with 64-bit maxBytes and owner, returning status-only JSON.
        FilesHost svc = new FilesHost();
        Object owner = new Object();
        JSONObject req = JSON.object("documentScan", JSON.object("maxPages", 4, "maxBytes", 3_000_000_000L));
        svc.files("file-9", req, true, owner, out -> {});
        if (!"file-9".equals(svc.documentScan.gotId) || svc.documentScan.gotMaxPages != 4
                || svc.documentScan.gotMaxBytes != 3_000_000_000L || !svc.documentScan.gotAdmitted
                || svc.documentScan.gotOwner != owner || svc.settled == null
                || !"completed".equals(svc.settled.optString("status")) || svc.settled.size() != 1) {
            throw new AssertionError("Services.files dispatch mismatch: " + svc.settled);
        }
    }
}`)
}

func TestAndroidDocumentScanLifecycleAndPdf(t *testing.T) {
	fixture, err := os.ReadFile("testdata/DocumentScanFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	readJava := func(name, cut string) (string, string) {
		t.Helper()
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var imports strings.Builder
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "import java.") {
				imports.WriteString(line + "\n")
			}
		}
		_, body, ok := strings.Cut(string(raw), cut)
		if !ok {
			t.Fatalf("missing %q in %s", cut, name)
		}
		return imports.String(), body
	}
	scanImports, scanBody := readJava("DocumentScan.java", "final class DocumentScan")
	pdfImports, pdfBody := readJava("DocumentScanPdf.java", "final class DocumentScanPdf")
	boundedImports, boundedBody := readJava("Bounded.java", "public final class Bounded")

	var combined strings.Builder
	seen := map[string]bool{}
	for _, block := range []string{scanImports, pdfImports, boundedImports, "import java.util.ArrayDeque;\nimport java.util.HashMap;\nimport java.util.Map;\nimport java.util.UUID;\n"} {
		for _, line := range strings.Split(block, "\n") {
			if line != "" && !seen[line] {
				seen[line] = true
				combined.WriteString(line + "\n")
			}
		}
	}
	combined.Write(fixture)
	combined.WriteString("\nfinal class DocumentScan")
	combined.WriteString(scanBody)
	combined.WriteString("\nfinal class DocumentScanPdf")
	combined.WriteString(pdfBody)
	combined.WriteString("\nfinal class Bounded")
	combined.WriteString(boundedBody)

	runAndroidJavaFixture(t, "DocumentScanFixture", combined.String())
}
