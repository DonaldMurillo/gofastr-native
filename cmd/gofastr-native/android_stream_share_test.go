package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidStreamShareHostWiringAndBounds(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		t.Helper()
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	activity := read("GofastrActivity.java")
	services := read("Services.java")
	streamShare := read("StreamShare.java")

	for _, tc := range []struct {
		name, source, start, end, want string
	}{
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
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.want) {
				t.Errorf("missing %q in:\n%s", tc.want, section)
			}
		})
	}

	// Verify Java numeric limits match shared Go sharing/files constants.
	parseConst := func(name string) int64 {
		t.Helper()
		re := regexp.MustCompile(`(?m)^\s*static\s+final\s+(?:int|long)\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`)
		m := re.FindStringSubmatch(streamShare)
		if len(m) != 2 {
			t.Fatalf("missing constant %s in StreamShare.java", name)
		}
		expr := strings.TrimSpace(strings.Split(m[1], "//")[0])
		if left, right, ok := strings.Cut(expr, "<<"); ok {
			a, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(left), "L"), 10, 64)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			b, err := strconv.ParseInt(strings.TrimSpace(right), 10, 64)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			return a << b
		}
		v, err := strconv.ParseInt(strings.TrimSuffix(expr, "L"), 10, 64)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		return v
	}
	for name, want := range map[string]int64{
		"MAX_FILES":        sharing.MaxFiles,
		"MAX_STREAM_BYTES": files.MaxStreamBytes,
		"MAX_TEXT_BYTES":   sharing.MaxTextBytes,
	} {
		if got := parseConst(name); got != want {
			t.Errorf("StreamShare.%s = %d, want %d", name, got, want)
		}
	}

	// Verify NativeActivity.java.tmpl wires every Streambind share method.
	a := nativeApp(t).forAndroid(34)
	hostActivity, err := render("templates/android/NativeActivity.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`public boolean supportsStreamShare() { return true; }`,
		`Streambind.openShare(id)`,
		`Streambind.shareFileName(id,`,
		`Streambind.shareFileMediaType(id,`,
		`Streambind.shareFileSize(id,`,
		`Streambind.readShareChunk(id,`,
		`Streambind.checkShareActive(id)`,
		`Streambind.closeShare(id)`,
	} {
		if !bytes.Contains(hostActivity, []byte(want)) {
			t.Errorf("NativeActivity.java.tmpl missing %q", want)
		}
	}
}

func TestAndroidStreamShareLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AndroidStreamShareHelloDowngrade", `
import java.util.*;

class AndroidStreamShareHelloDowngrade {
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
    AndroidStreamShareHelloDowngrade(String rejectMode) { this.rejectMode = rejectMode; }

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
            if (fileOps.contains("folder-import")) {
                if ("folder-import-requires-streamed".equals(rejectMode)) {
                    return error("nativeui: folder import requires streamed files");
                }
                if ("files-invalid-operation".equals(rejectMode)) {
                    return error("nativeui: invalid operation for capability \"files/v1\"");
                }
            }
        }
        if (ops != null && ops.has("sharing/v1")) {
            @SuppressWarnings("unchecked")
            List<String> sharingOps = (List<String>) ops.get("sharing/v1");
            if (sharingOps.contains("stream-files")) {
                if ("invalid-named-op".equals(rejectMode)) {
                    return error("nativeui: invalid operation \"stream-files\" for capability \"sharing/v1\"");
                }
                if ("invalid-operation".equals(rejectMode)) {
                    return error("nativeui: invalid operation for capability \"sharing/v1\"");
                }
                if ("invalid-operations".equals(rejectMode)) {
                    return error("nativeui: invalid operations for capability \"sharing/v1\"");
                }
            }
        }
        return hello;
    }

    static JSONObject error(String message) {
        return JSON.object("error", JSON.object("message", message));
    }

    void verify(int wantCalls, List<String> offered, List<String> wantSharingOps, List<String> wantFileOps) throws Exception {
        JSONObject accepted = connect(
                Map.of("sharing/v1", "available", "files/v1", "available", "lifecycle/v1", "available", "deviceinfo/v1", "available"),
                Map.of("sharing/v1", offered,
                        "files/v1", List.of("import", "export", "multi-import", "folder-import"),
                        "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        if (calls != wantCalls) {
            throw new AssertionError(rejectMode + ": calls=" + calls + ", want " + wantCalls);
        }
        JSONObject ops = accepted.optJSONObject("operations");
        Object gotSharingOps = ops == null ? null : ops.get("sharing/v1");
        if (!Objects.equals(gotSharingOps, wantSharingOps)) {
            throw new AssertionError(rejectMode + ": sharing/v1=" + gotSharingOps + ", want " + wantSharingOps);
        }
        Object gotFileOps = ops == null ? null : ops.get("files/v1");
        if (!Objects.equals(gotFileOps, wantFileOps)) {
            throw new AssertionError(rejectMode + ": files/v1=" + gotFileOps + ", want " + wantFileOps);
        }
        if (!"available".equals(accepted.getJSONObject("capabilities").get("sharing/v1"))) {
            throw new AssertionError(rejectMode + ": lost sharing/v1 capability");
        }
    }

    public static void main(String[] args) throws Exception {
        List<String> full = List.of("text", "files", "stream-files");
        List<String> legacy = List.of("text", "files");
        List<String> fullFiles = List.of("import", "export", "multi-import", "folder-import");
        List<String> noFolderFiles = List.of("import", "export", "multi-import");
        List<String> legacyFiles = List.of("import", "export");
        new AndroidStreamShareHelloDowngrade("modern").verify(1, full, full, fullFiles);
        new AndroidStreamShareHelloDowngrade("invalid-named-op").verify(2, full, legacy, fullFiles);
        new AndroidStreamShareHelloDowngrade("invalid-operation").verify(2, full, legacy, fullFiles);
        new AndroidStreamShareHelloDowngrade("invalid-operations").verify(2, full, legacy, fullFiles);
        new AndroidStreamShareHelloDowngrade("folder-import-requires-streamed").verify(2, full, full, noFolderFiles);
        new AndroidStreamShareHelloDowngrade("files-invalid-operation").verify(2, full, full, noFolderFiles);
		new AndroidStreamShareHelloDowngrade("lifecycle").verify(2, full, legacy, legacyFiles);
		new AndroidStreamShareHelloDowngrade("invalid-command").verify(2, full, null, null);
    }
`+connect+"\n}")
}

func TestAndroidStreamShareNonFormRefresh(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	refreshMethod := androidJavaSection(t, string(activity), "    private void refresh(Frame f) {", "    private boolean interactionsAllowed(Frame f)")
	runAndroidJavaFixture(t, "AndroidStreamShareNonFormRefresh", `
import java.util.*;
import java.util.function.*;

class AndroidStreamShareNonFormRefresh {
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        JSONObject(String json) {}
        boolean has(String key) { return containsKey(key); }
        JSONObject optJSONObject(String key) { Object v = get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
        String optString(String key) { Object v = get(key); return v == null ? "" : v.toString(); }
        String optString(String key, String fallback) { Object v = get(key); return v == null ? fallback : v.toString(); }
        long optLong(String key) { Object v = get(key); return v instanceof Number ? ((Number) v).longValue() : 0; }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
        static Map<String,String> values(JSONObject object) {
            Map<String,String> out = new LinkedHashMap<>();
            if (object == null) return out;
            for (Map.Entry<String,Object> e : object.entrySet()) {
                out.put(e.getKey(), e.getValue() == null ? "" : e.getValue().toString());
            }
            return out;
        }
    }
    static class Backend { String render(String route, String values) { return "{}"; } }
    static class Executor { void execute(Runnable r) { r.run(); } }
    static class Handler { void post(Runnable r) { r.run(); } }
    static class Frame {
        String instance = "";
        String dataVersion = "";
        JSONObject screen;
        Map<String,String> values = new LinkedHashMap<>();
        long revision, viewRevision;
        boolean busy, recovered, retired;
        int updates;
        void update() { updates++; }
        void status(String msg) {}
    }

    final Backend backend = new Backend();
    final Executor workers = new Executor();
    final Handler main = new Handler();
    final String connection = "conn-1";
    Frame current;
    boolean foreground = true, destroyed = false, navigationPending = false;
    int privacyGeneration = 1, toolbarCalls = 0, stopWatchCalls = 0, watchCalls = 0;
    final List<JSONObject> shortCalls = new ArrayList<>();
    final List<String> openedKinds = new ArrayList<>();
    final List<Map<String,String>> openedQueries = new ArrayList<>();
    JSONObject nextReply = new JSONObject();

    void shortCall(JSONObject req, Consumer<JSONObject> done) {
        shortCalls.add(req);
        done.accept(nextReply);
    }
    void open(String route, Map<String,String> query, String kind, Frame reuse) {
        openedKinds.add(kind + ":" + route);
        openedQueries.add(new LinkedHashMap<>(query));
    }
    void toolbar() { toolbarCalls++; }
    void stopWatch() { stopWatchCalls++; }
    void watch(Frame f) { watchCalls++; }
    private boolean tryRefreshView(Frame f, String route, Map<String,String> query, String instance, long revision, int generation) { return false; }

    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }

    static Frame nonFormFrame(String route, String instance, String version, Map<String,String> screenValues) {
        Frame f = new Frame();
        f.instance = instance;
        f.dataVersion = version;
        JSONObject vals = new JSONObject(screenValues);
        f.screen = JSON.object("route", route, "values", vals, "live", JSON.object("version", version));
        f.values = new LinkedHashMap<>(screenValues);
        return f;
    }

    public static void main(String[] args) {
        // 1. Same-query non-form refresh uses render-screen in place, preserving f.instance and updating screen/dataVersion.
        AndroidStreamShareNonFormRefresh app = new AndroidStreamShareNonFormRefresh();
        Frame f = nonFormFrame("/share", "inst-1", "v1", Map.of("q", "abc"));
        app.current = f;
        JSONObject updatedScreen = JSON.object("route", "/share", "title", "Updated", "values", JSON.object("q", "abc"),
                "live", JSON.object("version", "v2"));
        app.nextReply = JSON.object("screen", updatedScreen, "dataVersion", "v2", "viewRevision", 2);
        app.refresh(f);
        check(app.shortCalls.size() == 1 && "render-screen".equals(app.shortCalls.get(0).optString("kind")), "expected render-screen");
        check("inst-1".equals(app.shortCalls.get(0).optString("instance")), "expected existing instance");
        check(app.openedKinds.isEmpty(), "in-place refresh must not call open()");
        check("inst-1".equals(f.instance), "f.instance must be preserved");
        check("Updated".equals(f.screen.optString("title")), "f.screen not updated");
        check("v2".equals(f.dataVersion), "f.dataVersion not updated");
        check(f.viewRevision == 2, "mounted screen did not adopt its view revision");
        check(f.updates == 1 && app.toolbarCalls == 1 && app.stopWatchCalls == 1 && app.watchCalls == 1, "expected update/toolbar/watch");

        // 2. Table selection key in f.values does not force open(); render-screen is still used.
        app = new AndroidStreamShareNonFormRefresh();
        f = nonFormFrame("/table", "inst-table", "v1", Map.of());
        f.screen.put("table", JSON.object("selection", JSON.object("key", "selected")));
        f.values.put("selected", "[\"row1\"]");
        app.current = f;
        app.nextReply = JSON.object("screen", JSON.object("route", "/table", "values", new JSONObject()));
        app.refresh(f);
        check(app.shortCalls.size() == 1 && app.openedKinds.isEmpty(), "table selection should still refresh in place");
        check(f.dataVersion.isEmpty(), "refresh without live updates must clear the previous data version");

        // 3. render-screen error (e.g. stale/expired) falls back to open().
        app = new AndroidStreamShareNonFormRefresh();
        f = nonFormFrame("/share", "inst-2", "v1", Map.of());
        app.current = f;
        app.nextReply = JSON.object("error", JSON.object("code", "expired"));
        app.refresh(f);
        check(app.shortCalls.size() == 1 && app.openedKinds.equals(List.of("refresh:/share")), "expected open fallback on error");

        // 4. render-screen discovering a form falls back to open().
        app = new AndroidStreamShareNonFormRefresh();
        f = nonFormFrame("/share", "inst-3", "v1", Map.of());
        app.current = f;
        app.nextReply = JSON.object("screen", JSON.object("route", "/share", "form", new JSONObject()));
        app.refresh(f);
        check(app.shortCalls.size() == 1 && app.openedKinds.equals(List.of("refresh:/share")), "expected open fallback when form discovered");

        // 5. Query change (search/filter/paging) calls open() directly without render-screen.
        app = new AndroidStreamShareNonFormRefresh();
        f = nonFormFrame("/list", "inst-4", "v1", Map.of("q", "old"));
        f.values.put("q", "new");
        app.current = f;
        app.refresh(f);
        check(app.shortCalls.isEmpty() && app.openedKinds.equals(List.of("refresh:/list")), "query change must call open directly");
        check("new".equals(app.openedQueries.get(0).get("q")), "query change must forward new query");

        // 6. Recovered frame (stale/expired watch recovery) calls open() directly without render-screen.
        app = new AndroidStreamShareNonFormRefresh();
        f = nonFormFrame("/list", "inst-5", "v1", Map.of());
        f.recovered = true;
        app.current = f;
        app.refresh(f);
        check(app.shortCalls.isEmpty() && app.openedKinds.equals(List.of("refresh:/list")), "recovered frame must call open directly");
    }
`+refreshMethod+"\n}")
}

func TestAndroidStreamShareBehavior(t *testing.T) {
	t.Parallel()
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
	for _, name := range []string{"StreamShare.java", "TransferProvider.java", "ClipboardText.java", "StreamFiles.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join("dev", "gofastr", "nativeui", name)] = string(raw)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidStreamShareFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	files[filepath.Join("dev", "gofastr", "nativeui", "AndroidStreamShareFixture.java")] = string(fixture)
	for rel, src := range androidStreamShareStubs() {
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
		t.Fatalf("compile Android stream share fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{
		"discovery",
		"single-multi-mib",
		"multi-file-duplicates",
		"chooser-target-selection",
		"mid-stream-revocation",
		"post-staging-revocation",
		"lifecycle-cancellation",
		"errors-and-validation",
		"cache-sweep",
		"provider-security-and-mime",
	} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidStreamShareFixture", scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android stream share fixture (%s): %v\n%s", scenario, err, output)
			}
		})
	}
}

func androidStreamShareStubs() map[string]string {
	return map[string]string{
		"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"android/app/Activity.java": `package android.app;
public class Activity {
    public static final int RESULT_OK = -1;
    public static final int RESULT_CANCELED = 0;
}`,
		"android/app/PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import android.content.IntentSender;
public class PendingIntent {
    public static final int FLAG_ONE_SHOT = 1 << 30;
    public static final int FLAG_IMMUTABLE = 1 << 26;
    public static final int FLAG_UPDATE_CURRENT = 1 << 27;
    public final Context context;
    public final int requestCode;
    public final Intent intent;
    public final int flags;
    public boolean cancelled;
    PendingIntent(Context context, int requestCode, Intent intent, int flags) {
        this.context = context;
        this.requestCode = requestCode;
        this.intent = intent;
        this.flags = flags;
    }
    public static PendingIntent getBroadcast(Context context, int requestCode, Intent intent, int flags) {
        if (context.failPendingIntent) throw new RuntimeException("PendingIntent failure");
        PendingIntent pi = new PendingIntent(context, requestCode, intent, flags);
        context.createdPendingIntents.add(pi);
        return pi;
    }
    public IntentSender getIntentSender() { return new IntentSender(this); }
    public void cancel() { cancelled = true; }
}`,
		"android/content/BroadcastReceiver.java": `package android.content;
public abstract class BroadcastReceiver {
    public abstract void onReceive(Context context, Intent intent);
}`,
		"android/content/IntentFilter.java": `package android.content;
public class IntentFilter {
    public final String action;
    public IntentFilter(String action) { this.action = action; }
}`,
		"android/content/IntentSender.java": `package android.content;
import android.app.PendingIntent;
public class IntentSender {
    public final PendingIntent pendingIntent;
    public IntentSender(PendingIntent pendingIntent) { this.pendingIntent = pendingIntent; }
}`,
		"android/content/ActivityNotFoundException.java": `package android.content;
public class ActivityNotFoundException extends RuntimeException {}`,
		"android/content/ContentValues.java": `package android.content;
public class ContentValues {}`,
		"android/content/pm/ProviderInfo.java": `package android.content.pm;
public class ProviderInfo {
    public String packageName;
    public String name;
    public boolean exported;
    public boolean grantUriPermissions;
}`,
		"android/content/pm/PackageManager.java": `package android.content.pm;
import java.util.*;
public class PackageManager {
    public final Map<String, ProviderInfo> providers = new HashMap<>();
    public ProviderInfo resolveContentProvider(String authority, int flags) {
        return providers.get(authority);
    }
}`,
		"android/content/Context.java": `package android.content;
import android.app.PendingIntent;
import android.content.pm.PackageManager;
import android.net.Uri;
import java.io.File;
import java.util.*;
public class Context {
    public static final int RECEIVER_NOT_EXPORTED = 4;
    public PackageManager packageManager;
    public File cacheDir;
    public String packageName = "dev.test.app";
    public final List<Uri> revokedUris = new ArrayList<>();
    public final List<BroadcastReceiver> registeredReceivers = new ArrayList<>();
    public final List<IntentFilter> registeredFilters = new ArrayList<>();
    public final List<Integer> registeredFlags = new ArrayList<>();
    public final List<PendingIntent> createdPendingIntents = new ArrayList<>();
    public boolean failPendingIntent;
    public <T> T getSystemService(Class<T> type) { return null; }
    public PackageManager getPackageManager() { return packageManager; }
    public File getCacheDir() { return cacheDir; }
    public String getPackageName() { return packageName; }
    public void revokeUriPermission(Uri uri, int flags) { revokedUris.add(uri); }
    public Intent registerReceiver(BroadcastReceiver receiver, IntentFilter filter) {
        registeredReceivers.add(receiver);
        registeredFilters.add(filter);
        registeredFlags.add(0);
        return null;
    }
    public Intent registerReceiver(BroadcastReceiver receiver, IntentFilter filter, int flags) {
        registeredReceivers.add(receiver);
        registeredFilters.add(filter);
        registeredFlags.add(flags);
        return null;
    }
    public void unregisterReceiver(BroadcastReceiver receiver) {
        int idx = registeredReceivers.indexOf(receiver);
        if (idx >= 0) {
            registeredReceivers.remove(idx);
            registeredFilters.remove(idx);
            registeredFlags.remove(idx);
        }
    }
}`,
		"android/content/ContentProvider.java": `package android.content;
import android.database.Cursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import java.io.FileNotFoundException;
public abstract class ContentProvider {
    private Context attachedContext;
    public void attachContext(Context context) { this.attachedContext = context; }
    public Context getContext() { return attachedContext; }
    public abstract boolean onCreate();
    public abstract String getType(Uri uri);
    public String[] getStreamTypes(Uri uri, String mimeTypeFilter) { return null; }
    public abstract Cursor query(Uri uri, String[] projection, String selection, String[] args, String order);
    public abstract ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException;
    public abstract Uri insert(Uri uri, ContentValues values);
    public abstract int update(Uri uri, ContentValues values, String where, String[] args);
    public abstract int delete(Uri uri, String where, String[] args);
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
		"android/content/ClipboardManager.java": `package android.content;
public class ClipboardManager {
    public ClipData getPrimaryClip() { return null; }
    public void setPrimaryClip(ClipData clip) {}
    public void clearPrimaryClip() {}
}`,
		"android/content/ClipDescription.java": `package android.content;
public class ClipDescription {
    public static final String MIMETYPE_TEXT_PLAIN = "text/plain";
    public boolean hasMimeType(String type) { return false; }
}`,
		"android/content/ClipData.java": `package android.content;
import android.net.Uri;
import java.util.*;
public class ClipData {
    public static class Item {
        private final Uri uri;
        public Item(Uri uri) { this.uri = uri; }
        public Uri getUri() { return uri; }
        public CharSequence getText() { return null; }
        public Intent getIntent() { return null; }
    }
    public final String label;
    private final List<Item> items = new ArrayList<>();
    public ClipData(String label, Item first) {
        this.label = label;
        if (first != null) items.add(first);
    }
    public static ClipData newRawUri(CharSequence label, Uri uri) {
        return new ClipData(label == null ? "" : label.toString(), new Item(uri));
    }
    public static ClipData newPlainText(CharSequence label, CharSequence text) {
        return new ClipData(label == null ? "" : label.toString(), null);
    }
    public void addItem(Item item) { items.add(item); }
    public int getItemCount() { return items.size(); }
    public Item getItemAt(int index) { return items.get(index); }
    public ClipDescription getDescription() { return new ClipDescription(); }
}`,
		"android/content/Intent.java": `package android.content;
import android.net.Uri;
import java.util.*;
public class Intent {
    public static final String ACTION_SEND = "android.intent.action.SEND";
    public static final String ACTION_SEND_MULTIPLE = "android.intent.action.SEND_MULTIPLE";
    public static final String ACTION_CHOOSER = "android.intent.action.CHOOSER";
    public static final String EXTRA_STREAM = "android.intent.extra.STREAM";
    public static final String EXTRA_TEXT = "android.intent.extra.TEXT";
    public static final String EXTRA_SUBJECT = "android.intent.extra.SUBJECT";
    public static final String EXTRA_INTENT = "android.intent.extra.INTENT";
    public static final String EXTRA_TITLE = "android.intent.extra.TITLE";
    public static final String EXTRA_CHOSEN_COMPONENT_INTENT_SENDER = "android.intent.extra.CHOSEN_COMPONENT_INTENT_SENDER";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;

    public final String action;
    public String type;
    public String pkg;
    public final Map<String, Object> extras = new LinkedHashMap<>();
    public ClipData clipData;
    public int flags;

    public Intent(String action) { this.action = action; }
    public String getAction() { return action; }
    public Intent setPackage(String pkg) { this.pkg = pkg; return this; }
    public Intent setType(String type) { this.type = type; return this; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public Intent putExtra(String key, Uri value) { extras.put(key, value); return this; }
    public String getStringExtra(String key) { Object v = extras.get(key); return v instanceof String ? (String) v : null; }
    public Intent putParcelableArrayListExtra(String key, ArrayList<Uri> value) { extras.put(key, new ArrayList<>(value)); return this; }
    public Intent setClipData(ClipData clip) { this.clipData = clip; return this; }
    public Intent addFlags(int flags) { this.flags |= flags; return this; }
    public static Intent createChooser(Intent target, CharSequence title) {
        Intent chooser = new Intent(ACTION_CHOOSER);
        chooser.extras.put(EXTRA_INTENT, target);
        chooser.extras.put(EXTRA_TITLE, title == null ? "" : title.toString());
        return chooser;
    }
    public static Intent createChooser(Intent target, CharSequence title, IntentSender sender) {
        Intent chooser = createChooser(target, title);
        chooser.extras.put(EXTRA_CHOSEN_COMPONENT_INTENT_SENDER, sender);
        return chooser;
    }
}`,
		"android/net/Uri.java": `package android.net;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.*;
public class Uri {
    private final String scheme;
    private final String authority;
    private final List<String> segments;
    private final String raw;

    public Uri(String scheme, String authority, List<String> segments) {
        this.scheme = scheme;
        this.authority = authority == null ? "" : authority;
        this.segments = List.copyOf(segments);
        StringBuilder sb = new StringBuilder();
        sb.append(scheme).append("://").append(this.authority);
        for (String s : this.segments) {
            sb.append('/').append(URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20"));
        }
        this.raw = sb.toString();
    }

    public String getScheme() { return scheme; }
    public String getAuthority() { return authority; }
    public List<String> getPathSegments() { return segments; }
    @Override public String toString() { return raw; }
    @Override public boolean equals(Object o) { return o instanceof Uri && raw.equals(((Uri) o).raw); }
    @Override public int hashCode() { return raw.hashCode(); }

    public static final class Builder {
        private String scheme, authority;
        private final List<String> segments = new ArrayList<>();
        public Builder scheme(String s) { this.scheme = s; return this; }
        public Builder authority(String a) { this.authority = a; return this; }
        public Builder appendPath(String seg) { this.segments.add(seg); return this; }
        public Uri build() { return new Uri(scheme, authority, segments); }
    }
}`,
		"android/os/Build.java": `package android.os;
public final class Build {
    public static final class VERSION { public static int SDK_INT = 34; }
}`,
		"android/os/CancellationSignal.java": `package android.os;
public class CancellationSignal {
    public void cancel() {}
}`,
		"android/os/OperationCanceledException.java": `package android.os;
public class OperationCanceledException extends RuntimeException {}`,
		"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.*;
public class ParcelFileDescriptor implements Closeable {
    public static final int MODE_READ_ONLY = 1;
    public static final int MODE_CREATE = 2;
    public static final int MODE_READ_WRITE = 4;
    public static final int MODE_TRUNCATE = 8;
    public final File file;
    public final int mode;
    public static class AutoCloseOutputStream extends OutputStream {
        public AutoCloseOutputStream(ParcelFileDescriptor pfd) {}
        @Override public void write(int b) {}
        @Override public void write(byte[] b, int off, int len) {}
    }
    ParcelFileDescriptor(File file, int mode) { this.file = file; this.mode = mode; }
    public static ParcelFileDescriptor open(File file, int mode) throws FileNotFoundException {
        if ((mode & MODE_READ_ONLY) != 0 && !file.exists()) throw new FileNotFoundException(file.getName());
        return new ParcelFileDescriptor(file, mode);
    }
    public void checkError() throws IOException {}
    public void closeWithError(String msg) throws IOException {}
    @Override public void close() {}
}`,
		"android/content/res/AssetFileDescriptor.java": `package android.content.res;
import android.os.ParcelFileDescriptor;
import java.io.*;
public class AssetFileDescriptor implements Closeable {
    public static final long UNKNOWN_LENGTH = -1L;
    public long getDeclaredLength() { return UNKNOWN_LENGTH; }
    public InputStream createInputStream() throws IOException { return null; }
    public ParcelFileDescriptor getParcelFileDescriptor() { return null; }
    @Override public void close() throws IOException {}
}`,
		"android/database/Cursor.java": `package android.database;
public interface Cursor extends AutoCloseable {
    boolean moveToFirst();
    int getColumnIndex(String columnName);
    String getString(int columnIndex);
    long getLong(int columnIndex);
    @Override void close();
}`,
		"android/database/MatrixCursor.java": `package android.database;
import java.util.*;
public class MatrixCursor implements Cursor {
    private final String[] columns;
    private final List<Object[]> rows = new ArrayList<>();
    private int index = -1;
    public MatrixCursor(String[] columns) { this.columns = columns; }
    public void addRow(Object[] values) { rows.add(values); }
    @Override public boolean moveToFirst() { index = rows.isEmpty() ? -1 : 0; return index == 0; }
    @Override public int getColumnIndex(String columnName) {
        for (int i = 0; i < columns.length; i++) if (columns[i] != null && columns[i].equals(columnName)) return i;
        return -1;
    }
    @Override public String getString(int c) { Object v = rows.get(index)[c]; return v == null ? null : v.toString(); }
    @Override public long getLong(int c) { Object v = rows.get(index)[c]; return v instanceof Number ? ((Number) v).longValue() : 0L; }
    @Override public void close() {}
}`,
		"android/provider/OpenableColumns.java": `package android.provider;
public interface OpenableColumns {
    String DISPLAY_NAME = "_display_name";
    String SIZE = "_size";
}`,
		"android/provider/DocumentsContract.java": `package android.provider;
import android.content.ContentResolver;
import android.net.Uri;
public final class DocumentsContract {
    public static boolean deleteDocument(ContentResolver resolver, Uri uri) { return false; }
}`,
		"android/webkit/MimeTypeMap.java": `package android.webkit;
import java.util.*;
public class MimeTypeMap {
    private static final MimeTypeMap SINGLETON = new MimeTypeMap();
    private static final Map<String, String> EXT = Map.of(
        "txt", "text/plain",
        "pdf", "application/pdf",
        "png", "image/png",
        "bin", "application/octet-stream"
    );
    public static MimeTypeMap getSingleton() { return SINGLETON; }
    public static String getFileExtensionFromUrl(String url) {
        if (url == null) return "";
        int dot = url.lastIndexOf('.');
        int slash = url.lastIndexOf('/');
        if (dot <= slash || dot < 0 || dot == url.length() - 1) return "";
        return url.substring(dot + 1);
    }
    public String getMimeTypeFromExtension(String ext) { return EXT.get(ext); }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { if (values != null) items.addAll(values); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public JSONObject optJSONObject(int index) {
        Object v = index >= 0 && index < items.size() ? items.get(index) : null;
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public String optString(int index) {
        Object v = index >= 0 && index < items.size() ? items.get(index) : null;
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
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { Object v = fields.get(key); return v == null ? "" : v.toString(); }
    public long optLong(String key, long fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).longValue() : fallback;
    }
    public JSONObject optJSONObject(String key) { Object v = fields.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String key) { Object v = fields.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    @Override public String toString() { return fields.toString(); }
}`,
	}
}
