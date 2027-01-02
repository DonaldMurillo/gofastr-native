package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/barcode"
	"github.com/DonaldMurillo/gofastr-native/extension/car"
	"github.com/DonaldMurillo/gofastr-native/extension/health"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderarcore "github.com/DonaldMurillo/gofastr-native/render/android/arcore"
)

const (
	featuresPkg               = "github.com/DonaldMurillo/gofastr-native/examples/devicefeatures/featuresnative"
	testMapProvider           = `{"tiles":"https://tiles.example.org/{z}/{x}/{y}.png","maxZoom":20,"attribution":"Example tiles","attributionURL":"https://tiles.example.org/credits"}`
	testAndroidOAuthRedirect  = "dev.example.login://signin/return"
	healthRationaleTestSource = "package dev.gofastr.nativeui;\npublic final class HealthPermissionsRationaleActivity extends android.app.Activity {}\n"
)

func readARCoreSource(t *testing.T, name string) string {
	t.Helper()
	return string(mustVal(renderarcore.Sources.ReadFile(name))(t))
}

func TestARCoreRejectsUnpinnedAAR(t *testing.T) {
	dir := t.TempDir()
	aar := filepath.Join(dir, "core.aar")
	writeZip(t, aar, nil)
	if _, err := prepareARCore(&runner{ctx: context.Background(), out: io.Discard}, &app{ARCoreAAR: aar}, dir, dir); err == nil || !strings.Contains(err.Error(), "SHA-256 "+arcoreSHA256) {
		t.Fatalf("got %v, want ARCore SHA-256 mismatch", err)
	}
}

func TestARCoreRejectsMissingABI(t *testing.T) {
	dir := t.TempDir()
	aar := filepath.Join(dir, "core.aar")
	writeZip(t, aar, map[string]string{"jni/arm64-v8a/libarcore_sdk_c.so": "c", "jni/arm64-v8a/libarcore_sdk_jni.so": "jni"})
	if err := addARCoreNativeLibraries(aar, dir, []string{"arm64-v8a", "x86_64"}); err == nil || !strings.Contains(err.Error(), "lacks x86_64/libarcore_sdk_c.so") {
		t.Fatalf("got %v, want missing x86_64 library", err)
	}
}

func TestARCoreFlagRejectedByDoctor(t *testing.T) {
	assertCLI(t, 2, "--arcore-aar applies only to build, run, and dev", "doctor", "--arcore-aar", "x")
}

func TestARCoreDeduplicatesExtensionCameraPermission(t *testing.T) {
	a := nativeApp(t).forAndroid(34)
	a.ARCoreAAR = "core.aar"
	a.Extensions = []compiledExtension{{manifest: extension.Manifest{Android: &extension.Android{Permissions: []string{"android.permission.CAMERA"}}}}}
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	if n := bytes.Count(manifest, []byte(`<uses-permission android:name="android.permission.CAMERA" />`)); n != 1 {
		t.Fatalf("got %d CAMERA entries, want 1", n)
	}
}

func TestARCoreValidatesAnchorActivityResult(t *testing.T) {
	t.Parallel()
	body := androidJavaSection(t, readARCoreSource(t, "ARCore.java"), "                    if (data == null) {", "                });")
	runAndroidJavaFixture(t, "AnchorResult", `import java.util.*; import java.util.function.Consumer;
class AnchorResult {
    static class JSONObject extends HashMap<String,Object> {}
    static class JSONArray extends ArrayList<Float> { void put(Float c) { add(c); } }
    static class JSON { static JSONObject object(Object... p) { JSONObject o = new JSONObject(); for (int i = 0; i < p.length; i += 2) o.put((String) p[i], p[i+1]); return o; } }
    static class Services { static JSONObject outcome(String s, String m) { return JSON.object("status", s, "message", m); } }
    static class Intent {
        final String status, message; final float[] position;
        Intent(float[] p) { this("completed", null, p); }
        Intent(String s, String m, float[] p) { status = s; message = m; position = p; }
        String getStringExtra(String k) { if ("status".equals(k)) return status; if ("message".equals(k)) return message; throw new AssertionError(k); }
        float[] getFloatArrayExtra(String k) { return position; }
    }
    static void complete(Intent data, Consumer<JSONObject> result) { `+body+` }
    static JSONObject check(Intent d, String s) {
        List<JSONObject> r = new ArrayList<>(); complete(d, r::add);
        if (r.size() != 1 || !s.equals(r.get(0).get("status")) || r.get(0).containsKey("ar") != s.equals("completed")) throw new AssertionError(r);
        return r.get(0);
    }
    public static void main(String[] args) {
        check(null, "cancelled");
        for (String s : List.of("denied", "failed")) { String m = "Session " + s; if (!m.equals(check(new Intent(s, m, null), s).get("message"))) throw new AssertionError(s); }
        JSONObject ok = check(new Intent(new float[]{1, 2, 3}), "completed");
        if (!List.of(1f, 2f, 3f).equals(((JSONObject) ok.get("ar")).get("position"))) throw new AssertionError(ok);
        for (float[] bad : new float[][]{null, {1, 2}, {1, Float.NaN, 3}, {1, 2, Float.POSITIVE_INFINITY}}) check(new Intent(bad), "failed");
    }
}`)
}

func TestARCoreIsOptIn(t *testing.T) {
	a := nativeApp(t).forAndroid(34)
	plain := string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a))
	a.ARCoreAAR = "core.aar"
	enabled := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "AR Optional manifest", enabled)
	assertNotContainsAny(t, "plain manifest", plain, "android.permission.CAMERA", "com.google.ar.core", "ARSessionActivity")
	assertContainsAll(t, "enabled manifest", string(enabled), "android.permission.CAMERA", "com.google.ar.core", "ARSessionActivity", `android:name="com.google.ar.core" android:value="optional"`)
	must(t, validateDeviceFeatures(a, "android-emu"))
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("ARCore accepted on iOS")
	}
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("ARCore accepted on WebView")
	}
}

func TestARCoreStartsSessionWhenCameraPermissionIsGranted(t *testing.T) {
	t.Parallel()
	handler := androidJavaSection(t, readARCoreSource(t, "ARSessionActivity.java"), "    @Override public void onRequestPermissionsResult(", "    @Override public void onConfigurationChanged(")
	runAndroidJavaFixture(t, "ARCameraPermission", `class ARCameraPermission extends Activity {
    static final int CAMERA = 1; static class PackageManager { static final int PERMISSION_GRANTED = 0; }
    int started; String status; void startSession() { started++; } void settle(String s, String m) { status = s; }
`+handler+`
    public static void main(String[] args) {
        var a = new ARCameraPermission(); String[] p = {"android.permission.CAMERA"};
        a.onRequestPermissionsResult(2, p, new int[]{0}); if (a.started != 0 || a.status != null) throw new AssertionError("unrelated");
        a.onRequestPermissionsResult(CAMERA, p, new int[]{0}); if (a.started != 1 || a.status != null) throw new AssertionError("grant");
        a.onRequestPermissionsResult(CAMERA, p, new int[]{}); if (a.started != 1 || !"denied".equals(a.status)) throw new AssertionError("empty");
        a.status = null; a.onRequestPermissionsResult(CAMERA, p, new int[]{-1}); if (a.started != 1 || !"denied".equals(a.status)) throw new AssertionError("deny");
    }
}
class Activity { public void onRequestPermissionsResult(int c, String[] p, int[] g) {} }`)
}

func TestARCoreClosesSessionAfterPauseOffMainThread(t *testing.T) {
	t.Parallel()
	lifecycle := androidJavaSection(t, readARCoreSource(t, "ARSessionActivity.java"), "    @Override protected void onPause()", "    private void place(")
	runAndroidJavaFixture(t, "ARSessionLifecycle", `import java.util.concurrent.*;
class ARSessionLifecycle extends Activity {
    final Surface surface = new Surface(); Session session = new Session(); boolean running = true;
    class Surface { boolean paused; void onPause() { paused = true; } }
    class Session {
        final Thread main = Thread.currentThread(); final CountDownLatch closed = new CountDownLatch(1); boolean paused;
        void pause() { if (Thread.currentThread() != main || !surface.paused) throw new AssertionError("pause"); paused = true; }
        void close() { if (Thread.currentThread() == main || !paused || session != null) throw new AssertionError("close"); closed.countDown(); }
    }
`+lifecycle+`
    public static void main(String[] args) throws Exception {
        var a = new ARSessionLifecycle(); Session s = a.session; a.onPause(); a.onDestroy();
        if (a.session != null || !s.closed.await(2, TimeUnit.SECONDS)) throw new AssertionError("not closed");
    }
}
class Activity { protected void onPause() {} protected void onDestroy() {} }`)
}

func TestARCoreReturnsLatestPoseWithUnchangedInstruction(t *testing.T) {
	t.Parallel()
	src := readARCoreSource(t, "ARSessionActivity.java")
	body := androidJavaSection(t, src, "    void updatePlacement(", "    void fail(") + androidJavaSection(t, src, "    private void settle(", "\n}")
	runAndroidJavaFixture(t, "ARPlacement", `import java.util.ArrayDeque;
class ARPlacement {
    static final int RESULT_OK = -1;
    static class Intent { float[] position; Intent putExtra(String k, String v){return this;} Intent putExtra(String k, float[] v){position=v;return this;} }
    static class TextView { void setText(String t) {} }
    static class Button { boolean enabled; void setEnabled(boolean v) { enabled = v; } }
    final ArrayDeque<Runnable> posted = new ArrayDeque<>(); final TextView instruction = new TextView(); final Button done = new Button();
    boolean finished; volatile float[] position; String reportedInstruction; Intent result;
    boolean isFinishing(){return finished;} boolean isDestroyed(){return false;} void runOnUiThread(Runnable r){posted.add(r);}
    void setResult(int c, Intent d){result=d;} void finish(){finished=true;}
`+body+`
    public static void main(String[] args) {
        var a = new ARPlacement(); a.updatePlacement("Anchor placed", new float[]{1, 2, 3}); a.posted.remove().run();
        if (!a.done.enabled) throw new AssertionError("done");
        float[] latest = {4, 5, 6}; a.updatePlacement("Anchor placed", latest); a.settle("completed", null);
        if (a.result == null || a.result.position != latest || !a.posted.isEmpty()) throw new AssertionError("latest");
        var lost = new ARPlacement(); lost.updatePlacement("Anchor placed", latest); lost.posted.remove().run();
        lost.updatePlacement("Look around for a flat surface", null); lost.settle("completed", null); lost.posted.remove().run();
        if (lost.finished || lost.done.enabled) throw new AssertionError("lost");
    }
}`)
}

func TestARCoreCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	aar := os.Getenv("GOFASTR_ARCORE_AAR")
	if aar == "" {
		t.Skip("GOFASTR_ARCORE_AAR must point to the opted-in ARCore AAR")
	}
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	a := nativeApp(t).forAndroid(sdk.api)
	a.ARCoreAAR = aar
	dir, sources := androidHostSources(t, &a)
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	jni := filepath.Join(dir, "jni")
	mustMkdir(t, jni)
	jars := mustVal(prepareARCore(r, &a, dir, jni))(t)
	must(t, checkAARABIs(jni, a.ABIs))
	manifest := filepath.Join(dir, "AndroidManifest.xml")
	must(t, writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a))
	assertContainsAll(t, "ARCoreComponents", a.ARCoreComponents, "com.google.ar.core.min_apk_version", "com.google.ar.core.InstallActivity")
	resources := mustVal(compileARCoreResources(r, sdk, dir))(t)
	generated, _, err := linkAndroidLibraryResources(r, sdk, a, dir, manifest, append([]string{"--auto-add-overlay"}, resources...), []string{"com.google.ar.core"})
	must(t, err)
	classes := filepath.Join(dir, "classes")
	compileAndroidSDKJava(t, sdk, classes, jars, append(sources, generated...), "ARCore SDK compile")
	mustVal(os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", "arcore", "ARSessionActivity.class")))(t)
}

func serviceFactoryFixture(t *testing.T) string {
	t.Helper()
	src := readAndroidSource(t, "Extensions.java")
	return "interface ServiceFactory {\n" +
		androidJavaSection(t, src, "        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;", "\n") + "\n" +
		androidJavaSection(t, src, "        /**\n         * Runs a compiled service request.", "        /** Called when the host Activity pauses") + "}\n"
}

func barcodeOperationsFixture(t *testing.T, class, checks string) {
	t.Helper()
	s := string(mustVal(barcode.Definition().Assets.ReadFile("GofastrBarcode.java"))(t))
	body := androidJavaSection(t, s, "    private static List<String> modes(", "    /** Direct calls without the admission flag") +
		androidJavaSection(t, s, "    /** Direct calls without the admission flag", "    private static void start(")
	runAndroidJavaFixture(t, class, `import java.util.*; import java.util.function.*;
class `+class+` implements ServiceFactory {
    static final String LIVE = "live", PHOTO = "photo", IMAGE = "image";
    static void start(ExtensionHost host, String title, String scan, String mode, Consumer<JSONObject> result) { host.started.add(mode); }
`+body+checks+`
}
`+serviceFactoryFixture(t)+`
class PackageManager { static final String FEATURE_CAMERA_ANY="camera"; boolean hardware=true, photo=true; boolean hasSystemFeature(String f){return hardware;} }
class Activity { final PackageManager packages=new PackageManager(); PackageManager getPackageManager(){return packages;} }
class ExtensionHost { final Activity activity=new Activity(); boolean cameraEnabled=true; final List<String> started=new ArrayList<>(); Activity activity(){return activity;} boolean canUseCamera(){return cameraEnabled;} }
class MediaStore { static final String ACTION_IMAGE_CAPTURE="capture"; }
class Intent { Intent(String a){if(!a.equals("capture")) throw new AssertionError();} Object resolveActivity(PackageManager p){return p.photo?this:null;} }
class GofastrLiveBarcode { static int id; static int cameraId(){return id;} }
class JSONObject { final Map<String,String> fields; JSONObject(Map<String,String> f){fields=f;} String optString(String k){return fields.getOrDefault(k,"");} }
class Barcodebind { static boolean supported=true; static boolean supports(String r){return supported;} }
class Services { static JSONObject outcome(String s, String m){return new JSONObject(Map.of("status",s,"message",m));} }
class AlertDialog { static int shown; void setOnDismissListener(Consumer<AlertDialog> l){} void show(){shown++;} static class Builder { Builder(Activity a){} Builder setTitle(String t){return this;} Builder setItems(String[] c, BiConsumer<AlertDialog,Integer> s){return this;} Builder setNegativeButton(String t, Object l){return this;} AlertDialog create(){return new AlertDialog();} } }`)
}

func TestAndroidBarcodeOperationDiscovery(t *testing.T) {
	barcodeOperationsFixture(t, "BarcodeOperations", `
    static void expect(ExtensionHost h, String... e) { List<String> f = modes(h); if (!f.equals(List.of(e))) throw new AssertionError(f); }
    public static void main(String[] args) throws Exception {
        var h = new ExtensionHost(); expect(h, LIVE, PHOTO, IMAGE);
        h.activity.packages.photo = false; expect(h, LIVE, IMAGE);
        GofastrLiveBarcode.id = -1; h.activity.packages.photo = true; expect(h, PHOTO, IMAGE);
        h.activity.packages.hardware = false; expect(h, IMAGE);
        h.activity.packages.hardware = true; GofastrLiveBarcode.id = 0; h.cameraEnabled = false; expect(h, IMAGE);
        var sc = new BarcodeOperations(); List<String> out = new ArrayList<>(); Consumer<JSONObject> cb = o -> out.add(o.optString("status"));
        sc.perform(h, new JSONObject(Map.of("mode", IMAGE)), true, new Object(), cb);
        if (!h.started.equals(List.of(IMAGE)) || !out.isEmpty() || AlertDialog.shown != 0) throw new AssertionError("image");
        sc.perform(h, new JSONObject(Map.of("mode", LIVE)), true, new Object(), cb);
        if (!h.started.equals(List.of(IMAGE)) || !out.equals(List.of("unsupported")) || AlertDialog.shown != 0) throw new AssertionError("live");
    }`)
}

func TestAndroidBarcodeRequiresAdmittedAction(t *testing.T) {
	barcodeOperationsFixture(t, "BarcodeAdmission", `
    interface Call { void run(BarcodeAdmission s, ExtensionHost h, JSONObject r, Consumer<JSONObject> c) throws Exception; }
    static List<JSONObject> run(Call call, String mode, ExtensionHost h) throws Exception {
        List<JSONObject> out = new ArrayList<>(); call.run(new BarcodeAdmission(), h, new JSONObject(mode == null ? Map.of() : Map.of("mode", mode)), out::add); return out;
    }
    public static void main(String[] args) throws Exception {
        Call[] refused = {(s,h,r,c)->s.perform(h,r,c), (s,h,r,c)->s.perform(h,r,false,c), (s,h,r,c)->s.perform(h,r,false,new Object(),c), (s,h,r,c)->s.perform(h,r,false,null,c)};
        Call[] admitted = {(s,h,r,c)->s.perform(h,r,true,c), (s,h,r,c)->s.perform(h,r,true,new Object(),c)};
        for (Call call : refused) for (String mode : Arrays.asList(null, LIVE, PHOTO, IMAGE)) {
            var h = new ExtensionHost(); int shown = AlertDialog.shown; var out = run(call, mode, h);
            if (!h.started.isEmpty() || AlertDialog.shown != shown || out.size() != 1 || !"cancelled".equals(out.get(0).optString("status")) || !"Barcode scanning requires a user action.".equals(out.get(0).optString("message"))) throw new AssertionError(mode);
        }
        for (Call call : admitted) {
            for (String mode : List.of(LIVE, PHOTO, IMAGE)) { var h = new ExtensionHost(); var out = run(call, mode, h); if (!h.started.equals(List.of(mode)) || !out.isEmpty()) throw new AssertionError(mode); }
            var h = new ExtensionHost(); int shown = AlertDialog.shown; var out = run(call, null, h);
            if (AlertDialog.shown != shown + 1 || !h.started.isEmpty() || !out.isEmpty()) throw new AssertionError("chooser");
        }
        Barcodebind.supported = false; var out = run(refused[0], IMAGE, new ExtensionHost());
        if (out.size() != 1 || !"unsupported".equals(out.get(0).optString("status"))) throw new AssertionError("unsup");
    }`)
}

func TestAndroidLiveBarcodeLifecycle(t *testing.T) {
	t.Parallel()
	s := string(mustVal(barcode.Definition().Assets.ReadFile("GofastrLiveBarcode.java"))(t))
	body := androidJavaSection(t, s, "    void start()", "    private void showPreview()") +
		androidJavaSection(t, s, "    @Override public void onActivityResumed(", "    @Override public void surfaceCreated(") +
		androidJavaSection(t, s, "    private void frameResult(", "\n}")
	runAndroidJavaFixture(t, "LiveBarcodeLifecycle", `import java.util.*; import java.util.function.Consumer;
class LiveBarcodeLifecycle implements Lifecycle {
    static final String CAMERA_PERMISSION = "camera"; static final int FRAME_INTERVAL_MS = 100;
    static class JSONObject { final String status; JSONObject(String s){status=s;} }
    static class Services { static JSONObject outcome(String s, String m){return new JSONObject(s);} }
    static class Activity {
        final Set<Lifecycle> listeners = new HashSet<>(); Activity getApplication(){return this;}
        void registerActivityLifecycleCallbacks(Lifecycle l){if(!listeners.add(l)) throw new AssertionError("reg2");}
        void unregisterActivityLifecycleCallbacks(Lifecycle l){if(!listeners.remove(l)) throw new AssertionError("unreg2");}
    }
    static class Bundle {}
    static class Host {
        Consumer<Map<String,Boolean>> permissionAnswer; final Set<Runnable> callbacks = new HashSet<>();
        void requestExtensionPermissions(String[] n, Consumer<Map<String,Boolean>> a){if(!Arrays.equals(n,new String[]{CAMERA_PERMISSION})) throw new AssertionError(); permissionAnswer=a;}
        void answer(boolean g){permissionAnswer.accept(Map.of(CAMERA_PERMISSION,g));}
        void postDelayed(Runnable c, int d){callbacks.add(c);} void removeCallbacks(Runnable c){callbacks.remove(c);}
    }
    static class Camera { boolean stopped, released; void setErrorCallback(Object c){} void setPreviewCallback(Object c){} void stopPreview(){stopped=true;} void release(){if(!stopped||released) throw new AssertionError(); released=true;} }
    final Activity activity; final Host host = new Host(); final List<String> outcomes = new ArrayList<>();
    final Runnable nextFrame = () -> {}; final Consumer<JSONObject> result;
    boolean resumed = true, waitingForPermission = true, finished; Dialog dialog;
    final Preview preview = new Preview(); class Preview { Preview getHolder(){return this;} void removeCallback(Lifecycle l){} }
    Camera camera, opened;
    void showPreview() { if (opened != null) throw new AssertionError("reopen"); opened = camera = new Camera(); dialog = new Dialog(); }
    class Dialog { void dismiss() { cancel(); } }
    LiveBarcodeLifecycle(Activity a) { activity = a; result = o -> { if (a.listeners.contains(this) || camera != null || (opened != null && !opened.released)) throw new AssertionError("cleanup"); outcomes.add(o.status); }; }
`+body+`
    void expect(String s) { if (!outcomes.equals(List.of(s))) throw new AssertionError(outcomes); }
    public static void main(String[] args) {
        Activity a = new Activity();
        var d = new LiveBarcodeLifecycle(a); d.start(); d.onActivityPaused(a); d.host.answer(false); d.onActivityResumed(a); d.expect("denied"); if (d.opened != null) throw new AssertionError("denied");
        var c = new LiveBarcodeLifecycle(a); c.start(); c.onActivityPaused(a); c.host.answer(true); if (c.opened != null) throw new AssertionError("paused");
        c.onActivityResumed(a); c.frameResult(null); if (c.host.callbacks.isEmpty()) throw new AssertionError("next");
        c.onActivityPaused(a); c.frameResult(new JSONObject("completed")); c.expect("cancelled"); if (!c.host.callbacks.isEmpty()) throw new AssertionError("surv");
        var r = new LiveBarcodeLifecycle(a); r.start(); r.host.answer(true); r.frameResult(new JSONObject("completed")); r.frameResult(new JSONObject("completed")); r.onActivityDestroyed(a); r.expect("completed");
        var h = new LiveBarcodeLifecycle(a); h.start(); h.onActivityStopped(a); h.host.answer(true); h.onActivityResumed(a); h.expect("cancelled"); if (h.opened != null || !a.listeners.isEmpty()) throw new AssertionError("hidden");
        var x = new LiveBarcodeLifecycle(a); x.start(); x.host.answer(true); x.dialog.dismiss(); x.expect("cancelled");
    }
}
interface Lifecycle { void onActivityResumed(LiveBarcodeLifecycle.Activity a); void onActivityPaused(LiveBarcodeLifecycle.Activity a); void onActivityStopped(LiveBarcodeLifecycle.Activity a); void onActivityDestroyed(LiveBarcodeLifecycle.Activity a); void onActivityCreated(LiveBarcodeLifecycle.Activity a, LiveBarcodeLifecycle.Bundle s); void onActivityStarted(LiveBarcodeLifecycle.Activity a); void onActivitySaveInstanceState(LiveBarcodeLifecycle.Activity a, LiveBarcodeLifecycle.Bundle s); }`)
}

func TestAndroidServicesPassAdmittedFlagToScanAndAR(t *testing.T) {
	t.Parallel()
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("scan")) {`, `            else finish(outcome("unsupported","This service is unavailable."));`)
	runAndroidJavaFixture(t, "ScanARDispatch", `import java.util.*; import java.util.function.*;
class ScanARDispatch {
    boolean foreground = true, disposed; final ExtensionHost host = new ExtensionHost(); final List<JSONObject> finished = new ArrayList<>();
    void finish(JSONObject v) { finished.add(v); } Consumer<JSONObject> taskCallback(Consumer<JSONObject> n) { return n; }
    static JSONObject outcome(String s, String m) { return new JSONObject(Map.of("status", s)); }
    void run(JSONObject request, boolean admittedAction, Object owner) throws Exception { if (false) {} `+dispatch+` }
    static void expect(String cap, boolean adm, boolean fg, boolean disp, boolean want) throws Exception {
        Recorder rec = new Recorder(); Extensions.services.clear(); Extensions.services.put(cap, rec);
        var s = new ScanARDispatch(); s.foreground = fg; s.disposed = disp; Object owner = new Object();
        JSONObject p = new JSONObject(Map.of()); s.run(new JSONObject(Map.of(cap.equals("scanner/v1") ? "scan" : "ar", p)), adm, owner);
        if (rec.calls != 1 || rec.request != p || rec.admitted != want || rec.owner != owner) throw new AssertionError(cap);
    }
    public static void main(String[] args) throws Exception {
        for (String cap : List.of("scanner/v1", "ar/v1")) { expect(cap, true, true, false, true); expect(cap, false, true, false, false); expect(cap, true, false, false, false); expect(cap, true, true, true, false); }
        Extensions.services.clear(); var s = new ScanARDispatch();
        s.run(new JSONObject(Map.of("scan", new JSONObject(Map.of()))), true, null);
        s.run(new JSONObject(Map.of("ar", new JSONObject(Map.of()))), true, null);
        if (s.finished.size() != 2 || !"unsupported".equals(s.finished.get(0).fields.get("status")) || !"unsupported".equals(s.finished.get(1).fields.get("status"))) throw new AssertionError(s.finished);
    }
}
`+serviceFactoryFixture(t)+`
class ExtensionHost {}
class JSONObject { final Map<String,Object> fields; JSONObject(Map<String,Object> f){fields=f;} boolean has(String k){return fields.containsKey(k);} JSONObject getJSONObject(String k){return (JSONObject)fields.get(k);} }
class Extensions { interface ServiceFactory extends RendererServiceFactory {} static final Map<String,ServiceFactory> services=new HashMap<>(); static ServiceFactory service(ExtensionHost h, String c){return services.get(c);} }
interface RendererServiceFactory extends ServiceFactory {}
class Recorder implements Extensions.ServiceFactory {
    int calls; boolean admitted; Object owner; JSONObject request;
    public void perform(ExtensionHost h, JSONObject r, Consumer<JSONObject> c){throw new AssertionError("3-arg");}
    public void perform(ExtensionHost h, JSONObject r, boolean a, Consumer<JSONObject> c){throw new AssertionError("4-arg");}
    public void perform(ExtensionHost h, JSONObject r, boolean a, Object o, Consumer<JSONObject> c){calls++;request=r;admitted=a;owner=o;}
}`)
}

func TestARCorePlaceRequiresAdmittedAction(t *testing.T) {
	t.Parallel()
	perform := androidJavaSection(t, readARCoreSource(t, "ARCore.java"), "    /** Direct calls without the admission flag", "    private static void check(")
	runAndroidJavaFixture(t, "ARCoreAdmission", `import java.util.*; import java.util.function.*;
class ARCoreAdmission implements ServiceFactory {
    static int checks;
    static void check(ExtensionHost h, Consumer<JSONObject> r) { checks++; r.accept(JSON.object("status", "completed")); }
`+perform+`
    interface Call { void run(ARCoreAdmission a, ExtensionHost h, JSONObject r, Consumer<JSONObject> c); }
    static List<JSONObject> run(Call c, String op, ExtensionHost h) { List<JSONObject> o = new ArrayList<>(); c.run(new ARCoreAdmission(), h, JSON.object("operation", op), o::add); return o; }
    public static void main(String[] args) {
        Call[] refused = {(a,h,r,c)->a.perform(h,r,c), (a,h,r,c)->a.perform(h,r,false,c), (a,h,r,c)->a.perform(h,r,false,new Object(),c)};
        Call[] admitted = {(a,h,r,c)->a.perform(h,r,true,c), (a,h,r,c)->a.perform(h,r,true,new Object(),c)};
        for (Call c : refused) {
            var h = new ExtensionHost(); var out = run(c, "place", h);
            if (h.activity.services.launched != 0 || out.size() != 1 || !"cancelled".equals(out.get(0).get("status")) || !"AR placement requires a user action.".equals(out.get(0).get("message"))) throw new AssertionError(out);
            int b = checks; out = run(c, "check", h); if (checks != b + 1 || out.size() != 1 || !"completed".equals(out.get(0).get("status"))) throw new AssertionError(out);
        }
        for (Call c : admitted) { var h = new ExtensionHost(); var out = run(c, "place", h); if (h.activity.services.launched != 1 || !out.isEmpty()) throw new AssertionError(out); }
    }
}
`+serviceFactoryFixture(t)+`
class JSONObject extends HashMap<String,Object> { String optString(String k){Object v=get(k);return v instanceof String?(String)v:"";} }
class JSONArray extends ArrayList<Float> { void put(Float c){add(c);} }
class JSON { static JSONObject object(Object... p){JSONObject o=new JSONObject(); for(int i=0;i<p.length;i+=2) o.put((String)p[i],p[i+1]); return o;} }
class Services { static JSONObject outcome(String s, String m){return JSON.object("status",s,"message",m);} }
class ARSessionActivity {}
class Intent { Intent(GofastrActivity a, Class<?> t){if(t!=ARSessionActivity.class) throw new AssertionError(t);} String getStringExtra(String k){return null;} float[] getFloatArrayExtra(String k){return null;} }
class DeviceServices { int launched; void launchARActivity(Intent i, Consumer<Intent> c){launched++;} }
class GofastrActivity { final DeviceServices services=new DeviceServices(); DeviceServices deviceServices(){return services;} }
class ExtensionHost { final GofastrActivity activity=new GofastrActivity(); GofastrActivity activity(){return activity;} }`)
}

func TestAndroidMapProviderConfig(t *testing.T) {
	t.Parallel()
	mustVal(parseAndroidTileProvider([]byte(testMapProvider)))(t)
	for _, tc := range []struct{ from, to string }{
		{"https://tiles.example.org/{z}", "http://tiles.example.org/{z}"},
		{"https://tiles.example.org/{z}", "https://{z}.example.org"},
		{"https://tiles.example.org/{z}", "https://user@tiles.example.org/{z}"},
		{"{y}.png", "0.png?y={y}"}, {"{y}.png", "{y}.png#part"}, {"{y}.png", "{y}.png?again={y}"},
		{`"maxZoom":20`, `"maxZoom":23`}, {`"maxZoom":20`, `"maxZoom":20,"maxSize":10`},
		{"Example tiles", ""}, {"https://tiles.example.org/credits", "http://tiles.example.org/credits"},
	} {
		if _, err := parseAndroidTileProvider([]byte(strings.Replace(testMapProvider, tc.from, tc.to, 1))); err == nil {
			t.Errorf("accepted %q", tc.to)
		}
	}
	if _, err := configureAndroidMaps(app{AndroidMapConfig: "provider.json"}); err == nil {
		t.Error("allowed provider without extension")
	}
	for _, tc := range []struct{ platform, renderer string }{{"ios-sim", "native"}, {"android-emu", "webview"}} {
		if validateDeviceFeatures(app{AndroidMapConfig: "provider.json", Renderer: tc.renderer}, tc.platform) == nil {
			t.Errorf("allowed maps for %s/%s", tc.platform, tc.renderer)
		}
	}
}

func TestAndroidMapRouteOverlayOperation(t *testing.T) {
	t.Parallel()
	src := mustVal(fs.ReadFile(maps.Definition().Assets, "GofastrMaps.java"))(t)
	ops := androidJavaSection(t, string(src), "public List<String> operations(ExtensionHost host)", "}")
	assertContainsAll(t, "GofastrMaps operations", ops, "Collections.singletonList("+strconv.Quote(maps.RouteOverlayOperation)+")")
}

func TestAndroidMapComponentOperations(t *testing.T) {
	t.Parallel()
	runAndroidJavac(t, androidFiles(
		androidRenderSources(t, "Extensions.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidComponentOperationsTest.java": readTestdata(t, "AndroidComponentOperationsTest.java"),
			"dev/gofastr/nativeui/ExtensionHost.java":                  "package dev.gofastr.nativeui; final class ExtensionHost {}",
			"android/view/View.java":                                   "package android.view; public class View {}",
			"org/json/JSONObject.java":                                 "package org.json; public class JSONObject { public JSONObject put(String k, Object v) { return this; } }",
		},
	), "dev.gofastr.nativeui.AndroidComponentOperationsTest", string(maps.Name), maps.RouteOverlayOperation)
}

func TestAndroidMapsCompileAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	const pkg = "github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	application := mustVal(newApp(pkg, "gallerynative", "dev.gofastr.galleryqa", "Gallery", ""))(t)
	application.Renderer = "native"
	a := application.forAndroid(sdk.api)
	r := &runner{ctx: context.Background(), out: io.Discard}
	a.Extensions = mustVal(discoverPlatformExtensions(r, pkg, "android"))(t)
	dir := t.TempDir()
	defaultSources := mustVal(prepareAndroidHost(r, a, dir))(t)
	if catalog, err := os.ReadFile(defaultSources[len(defaultSources)-1]); err != nil || bytes.Contains(catalog, []byte(maps.Name)) {
		t.Fatalf("default catalog includes maps: %s, %v", catalog, err)
	}
	for _, s := range defaultSources {
		if filepath.Base(s) == "GofastrMaps.java" {
			t.Fatal("default host copied maps adapter")
		}
	}
	a.AndroidMapConfig = filepath.Join(dir, "provider.json")
	mustWrite(t, a.AndroidMapConfig, testMapProvider)
	dir, sources := androidHostSources(t, &a)
	classes := filepath.Join(dir, "classes")
	compileAndroidSDKJava(t, sdk, classes, nil, sources, "compile maps with generated bindings")
	mustVal(os.Stat(filepath.Join(classes, "dev", "gofastr", "maps", "GofastrMaps.class")))(t)
	assertNotContainsAny(t, "maps manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "ACCESS_COARSE_LOCATION", "ACCESS_FINE_LOCATION")
}

func TestAndroidCalendarProvider(t *testing.T) {
	t.Parallel()
	cal := readAndroidSource(t, "CalendarEvents.java")
	_, calImports, _ := strings.Cut(cal, "import java.")
	imports, _, _ := strings.Cut(calImports, "/**")
	_, classBody, _ := strings.Cut(cal, "final class CalendarEvents")
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), "    private void calendar(", "    public void releaseCapture(")
	source := strings.Replace(readTestdata(t, "CalendarProviderFixture.java"), "    // Production source", "    static final class CalendarEvents"+classBody+dispatch, 1)
	runAndroidJavaFixture(t, "CalendarProviderFixture", "import java."+imports+source)
}

func TestAndroidCalendarProviderBuildGating(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.Calendar = enabled
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android calendar manifest", manifest)
		for _, v := range []string{"android.permission.READ_CALENDAR", "android.permission.WRITE_CALENDAR", "com.android.calendar"} {
			if strings.Contains(string(manifest), v) != enabled {
				t.Errorf("enabled=%t: wrong manifest %q", enabled, v)
			}
		}
		assertContainsAll(t, "host", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "boolean calendarProviderEnabled() { return "+strconv.FormatBool(enabled)+"; }")
	}
}

func TestAndroidCalendarTimeMatchesGo(t *testing.T) {
	t.Parallel()
	_, tail, ok := strings.Cut(readAndroidSource(t, "CalendarEvents.java"), "    private static final Pattern CALENDAR_TIME")
	body, _, found := strings.Cut(tail, "\n}")
	if !ok || !found {
		t.Fatal("calendar time parser missing")
	}
	east, west := time.FixedZone("east", 5*3600+30*60), time.FixedZone("west", -8*3600)
	var cases, want strings.Builder
	for _, value := range []time.Time{
		time.Date(2028, 2, 29, 9, 15, 30, 123456789, time.UTC),
		time.Date(2026, 3, 8, 0, 0, 0, 0, west),
		time.Date(2026, 12, 31, 23, 59, 59, 999000000, east),
		time.Date(1969, 12, 31, 0, 0, 0, 0, time.UTC),
		time.Date(1, 1, 1, 0, 0, 1, 0, time.UTC),
		time.Date(1600, 3, 1, 0, 0, 0, 0, west),
		time.Date(9999, 12, 31, 23, 0, 0, 0, time.UTC),
	} {
		text := mustVal(value.MarshalText())(t)
		y, m, d := value.Date()
		midnight := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).UnixMilli()
		flag := 0
		if value.Hour() == 0 && value.Minute() == 0 && value.Second() == 0 && value.Nanosecond() == 0 {
			flag = 1
		}
		cases.WriteString(strconv.Quote(string(text)) + ",")
		fmt.Fprintf(&want, "%d %d %d\n", value.UnixMilli(), midnight, flag)
	}
	classes := compileAndroidJavac(t, map[string]string{
		"CalendarTime.java": `import java.util.regex.*;
public class CalendarTime {
    private static final long DAY = 86400000L, GO_ZERO = calendarDay(1, 1, 1) * DAY;
    private static final Pattern CALENDAR_TIME` + body + `
    public static void main(String[] args) {
        for (String v : new String[]{` + cases.String() + `}) { long[] p = calendarTime(v); System.out.print(p[0] + " " + p[1] + " " + p[2] + "\n"); }
        for (String v : new String[]{"0001-01-01T00:00:00Z","0000-12-31T00:00:00Z","2026-02-29T00:00:00Z","2026-01-01T24:00:00Z","2026-01-01T00:00:60Z","2026-01-01T00:00:00+24:00","2026-01-01 00:00:00Z","2026-01-01T00:00:00"}) {
            try { calendarTime(v); throw new AssertionError("accepted " + v); } catch (IllegalArgumentException ok) {}
        }
    }
}`,
	})
	if out := string(runAndroidJavaClass(t, classes, "CalendarTime")); out != want.String() {
		t.Fatalf("Java:\n%s\nGo:\n%s", out, want.String())
	}
}

func TestAndroidCarCatalogLifecycle(t *testing.T) {
	t.Parallel()
	sdk, _ := findAndroidSDK(true)
	if _, err := os.Stat(sdk.androidJar); err != nil {
		t.Skip("Android SDK android.jar unavailable")
	}
	java := jdkTool("java")
	if java == "" || exec.Command(sdk.javac, "-version").Run() != nil {
		t.Skip("JDK unavailable")
	}
	defs, err := discoverExtensionManifests(toolingGraph(filepath.Join("..", "..", "extension", "car")))
	if err != nil || len(defs) != 1 {
		t.Fatalf("discover car manifest: %v, %d", err, len(defs))
	}
	dir := t.TempDir()
	hostSources := mustVal(prepareAndroidHost(&runner{ctx: t.Context(), out: io.Discard}, app{ID: "dev.gofastr.carfixture", Renderer: "native", Extensions: defs}, dir))(t)
	sources := []string{
		filepath.Join("testdata", "AndroidCarCatalogFixture.java"),
		filepath.Join("testdata", "car", "org", "json", "JSONObject.java"),
		filepath.Join("testdata", "car", "org", "json", "JSONArray.java"),
	}
	for _, s := range hostSources {
		switch filepath.Base(s) {
		case "CompiledExtensions.java", "Extensions.java", "ExtensionHost.java", "GofastrCar.java", "CarTemplatePolicy.java":
			sources = append(sources, s)
		}
	}
	compileAndroidSDKJava(t, sdk, dir, nil, sources, "compile car catalog fixture")
	cp := strings.Join([]string{dir, sdk.androidJar}, string(os.PathListSeparator))
	for _, sc := range []string{"stale", "disconnect", "projection-loss", "startup-discovery", "replacement", "in-flight-replacement", "teardown", "reuse"} {
		t.Run(sc, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			var stderr strings.Builder
			cmd := exec.CommandContext(ctx, java, "-cp", cp, "dev.gofastr.carfixture.AndroidCarCatalogFixture", sc)
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("car %s: %v\n%s%s", sc, err, out, &stderr)
			}
			if sc == "projection-loss" {
				status := mustVal(car.Service(car.Request{Operation: car.Status}))(t)
				if err := car.Definition().AcceptService(*status, strings.TrimSpace(string(out))); err != nil {
					t.Fatalf("Go rejected status %s: %v", out, err)
				}
			}
			if sc == "startup-discovery" {
				checkAndroidCarStartupDiscovery(t, string(out))
			}
		})
	}
}

func checkAndroidCarStartupDiscovery(t *testing.T, output string) {
	t.Helper()
	a := mustVal(nativeui.NewWithExtensions("/", []extension.Definition{car.Definition()}, nativeui.Route{
		Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Car"}, nil
		},
	}))(t)
	rt := mustVal(nativeui.NewRuntime(a, nativeui.RuntimeOptions{}))(t)
	want := []struct {
		sup nativeui.Support
		ops []string
	}{
		{sup: nativeui.SupportUnavailable},
		{sup: nativeui.SupportAvailable, ops: []string{"status", "set-root", "push", "pop", "pop-to-root", "update", "next-event", "acknowledge"}},
	}
	snaps := strings.Split(strings.TrimSpace(output), "\n")
	if len(snaps) != len(want) {
		t.Fatalf("got %d snapshots: %q", len(snaps), output)
	}
	for i, snap := range snaps {
		fields := strings.Fields(snap)
		if len(fields) == 0 {
			t.Fatalf("empty snapshot %d", i+1)
		}
		hello := nativeui.Hello{
			Minimum: nativeui.ProtocolVersion, Maximum: nativeui.ProtocolVersion, Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable, car.Name: nativeui.Support(fields[0]),
			},
		}
		if len(fields) > 1 {
			hello.Operations = map[nativeui.Capability][]string{car.Name: fields[1:]}
		}
		reply := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "hello", Hello: &hello})
		if reply.Error != nil || reply.Connection == "" || reply.Contract == nil {
			t.Fatalf("rejected %q: %+v", snap, reply.Error)
		}
		if s, o := reply.Contract.Capabilities[car.Name], reply.Contract.Operations[car.Name]; s != want[i].sup || !slices.Equal(o, want[i].ops) {
			t.Fatalf("snapshot %d = %s %v, want %s %v", i+1, s, o, want[i].sup, want[i].ops)
		}
	}
}

func TestAndroidWebViewBridgeAfterDestroy(t *testing.T) {
	t.Parallel()
	a := notesApp(t).forAndroid(34)
	a.JavaClass = "Go"
	src := string(renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a))
	assertContainsAll(t, "MainActivity", src, "private volatile boolean destroyed;", "if (destroyed || !trusted(Uri.parse(url)))")
	cb := strings.TrimPrefix(androidJavaSection(t, src, "public void onMessage(WebMessagePort port, WebMessage message) {", "\n                }\n            });"), "public void onMessage(WebMessagePort port, WebMessage message) {")
	td := strings.TrimPrefix(androidJavaSection(t, src, "protected void onDestroy() {", "        if (fileChoice != null)"), "protected void onDestroy() {")
	runAndroidJavac(t, map[string]string{
		"BridgeTest.java": `import java.util.*; import java.util.concurrent.RejectedExecutionException;
public class BridgeTest {
    static final String TAG = "test"; boolean destroyed;
    static class Services { void close() {} } final Services services = new Services();
    final Worker bridgeThreads = new Worker(); final List<Runnable> ui = new ArrayList<>(); final WebMessagePort mine = new WebMessagePort();
    static class WebMessage { final String data; WebMessage(String d){data=d;} String getData(){return data;} }
    static class WebMessagePort { boolean closed; int replies; void close(){closed=true;} void postMessage(WebMessage m){if(closed) throw new AssertionError("closed"); replies++;} }
    static class Worker { boolean rejected; Runnable pending; void execute(Runnable r){if(rejected) throw new RejectedExecutionException(); pending=r;} }
    static class Go { static int calls; static String bridge(String m){calls++; return m;} }
    static class Log { static void d(String t, String m) {} }
    void runOnUiThread(Runnable r) { ui.add(r); } String answer(String r) { return r; }
    void onMessage(WebMessagePort port, WebMessage message) { ` + cb + ` }
    void destroy() { ` + td + ` bridgeThreads.rejected = true; }
    static void check(boolean b) { if (!b) throw new AssertionError(); }
    public static void main(String[] args) {
        for (String in : new String[]{"request", ""}) { var b = new BridgeTest(); b.onMessage(b.mine, new WebMessage(in)); b.bridgeThreads.pending.run(); b.ui.remove(0).run(); check(b.mine.replies == 1); }
        var late = new BridgeTest(); late.destroy(); late.onMessage(late.mine, null); check(late.bridgeThreads.pending == null);
        var rej = new BridgeTest(); rej.bridgeThreads.rejected = true; rej.onMessage(rej.mine, new WebMessage("request")); check(rej.bridgeThreads.pending == null);
        var wk = new BridgeTest(); wk.onMessage(wk.mine, new WebMessage("request")); int c = Go.calls; wk.destroy(); wk.bridgeThreads.pending.run(); check(Go.calls == c && wk.ui.isEmpty());
        var rep = new BridgeTest(); rep.onMessage(rep.mine, new WebMessage("request")); rep.bridgeThreads.pending.run(); rep.destroy(); rep.ui.remove(0).run(); check(rep.mine.replies == 0);
    }
}`,
	}, "BridgeTest")
}

func TestAndroidPushInboxValuesPassGoValidation(t *testing.T) {
	t.Parallel()
	src := readAndroidSource(t, "Push.java")
	var helpers []string
	for _, name := range []string{"localRoute", "hex", "utf8", "plain", "bounded", "wellFormed"} {
		m := regexp.MustCompile(`(?m)^    (?:private )?static \w+ ` + name + `\([^\n]*}\n`).FindString(src)
		if m == "" {
			m = regexp.MustCompile(`(?ms)^    (?:private )?static \w+ ` + name + `\(.*?^    }\n`).FindString(src)
		}
		if m == "" {
			t.Fatalf("Push.java lacks %s", name)
		}
		helpers = append(helpers, m)
	}
	javaStr := func(units []uint16) string {
		var b strings.Builder
		b.WriteByte('"')
		for _, u := range units {
			fmt.Fprintf(&b, `\u%04x`, u)
		}
		b.WriteByte('"')
		return b.String()
	}
	emoji := utf16.Encode([]rune("😀"))
	routes := [][]uint16{
		utf16.Encode([]rune("/notes/1")), utf16.Encode([]rune("/a%20b?c=1")), utf16.Encode([]rune("/a\x01b")),
		utf16.Encode([]rune("/a\x7fb")), utf16.Encode([]rune("/a%zz")), utf16.Encode([]rune("/a%4")), utf16.Encode([]rune("/a%")),
		utf16.Encode([]rune("/a%１１")), utf16.Encode([]rune("//host")), append(utf16.Encode([]rune("/notes/")), emoji[0]),
	}
	texts := [][]uint16{
		append(utf16.Encode([]rune(strings.Repeat("a", 198))), emoji...),
		append(utf16.Encode([]rune("ab")), emoji[1]),
		append(utf16.Encode([]rune(strings.Repeat("é", 99))), emoji...),
	}
	var calls strings.Builder
	for _, r := range routes {
		calls.WriteString("        print(localRoute(" + javaStr(r) + "));\n")
	}
	for _, txt := range texts {
		calls.WriteString("        print(plain(bounded(" + javaStr(txt) + ",200)));\n")
	}
	classes := compileAndroidJavac(t, map[string]string{
		"PushInboxTest.java": "public class PushInboxTest {\n" + strings.Join(helpers, "") + `
    static void print(String v) { StringBuilder o = new StringBuilder(); for (int i = 0; i < v.length(); i++) o.append(i == 0 ? "" : " ").append((int) v.charAt(i)); System.out.println(o); }
    public static void main(String[] args) {` + calls.String() + "}\n}",
	})
	out := string(runAndroidJavaClass(t, classes, "PushInboxTest"))
	var results []string
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		var units []uint16
		for _, f := range strings.Fields(line) {
			units = append(units, uint16(mustVal(strconv.Atoi(f))(t)))
		}
		results = append(results, string(utf16.Decode(units)))
	}
	if len(results) != len(routes)+len(texts) {
		t.Fatalf("got %d results:\n%s", len(results), out)
	}
	for i, r := range results[:len(routes)] {
		if r != "" && !push.ValidRoute(r) {
			t.Errorf("Java kept invalid route %q", r)
		}
		if (r != "") != (i < 2) {
			t.Errorf("route %d: got %q, want kept=%t", i, r, i < 2)
		}
	}
	for _, txt := range results[len(routes):] {
		if !uitext.Plain(txt, 200) {
			t.Errorf("title %q fails Go bound", txt)
		}
	}
	if results[len(routes)] != strings.Repeat("a", 198) {
		t.Errorf("surrogate split: %q", results[len(routes)])
	}
}

func TestPushLibrariesArePinnedOnce(t *testing.T) {
	hash := regexp.MustCompile(`^[0-9a-f]{64}$`)
	seen := map[string]bool{}
	for _, lib := range pushLibraries {
		if !hash.MatchString(lib.sha256) || seen[lib.group+":"+lib.name] || !strings.HasPrefix(lib.url(), "https://") || (lib.ext != "aar" && lib.ext != "jar") {
			t.Fatalf("bad pin %+v", lib)
		}
		seen[lib.group+":"+lib.name] = true
	}
	for name := range seen {
		if base, ok := strings.CutSuffix(name, "-jvm"); ok && seen[base+"-android"] {
			t.Fatalf("%s duplicates Android variant", name)
		}
	}
	if !seen["com.google.firebase:firebase-messaging"] {
		t.Fatal("firebase-messaging not pinned")
	}
}

func TestLibraryManifestsMergeComponentsAndPermissions(t *testing.T) {
	common := `<manifest xmlns:android="http://schemas.android.com/apk/res/android" xmlns:tools="http://schemas.android.com/tools" package="com.example.common">
  <uses-permission android:name="android.permission.INTERNET" />
  <permission android:name="${applicationId}.DYNAMIC" android:protectionLevel="signature" />
  <application android:appComponentFactory="x">
    <provider android:name="com.example.InitProvider" android:authorities="${applicationId}.init" android:exported="false" tools:targetApi="n" />
    <service android:name="com.example.Discovery" android:exported="false"><meta-data android:name="registrar:a" android:value="Registrar" /></service>
  </application></manifest>`
	msg := `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.example.messaging">
  <uses-permission android:name="android.permission.WAKE_LOCK" /><uses-permission android:name="android.permission.WAKE_LOCK" />
  <application><service android:name="com.example.Discovery" android:exported="false">
    <meta-data android:name="registrar:a" android:value="Registrar" /><meta-data android:name="registrar:b" android:value="Registrar &amp; more" />
  </service></application></manifest>`
	perms, comps, err := mergeLibraryManifests([][]byte{[]byte(common), []byte(msg)}, "dev.example.app", map[string]bool{"android.permission.INTERNET": true})
	must(t, err)
	if strings.Contains(perms, "INTERNET") || strings.Count(perms, "WAKE_LOCK") != 1 || !strings.Contains(perms, `<permission android:name="dev.example.app.DYNAMIC" android:protectionLevel="signature" />`) {
		t.Fatalf("perms:\n%s", perms)
	}
	if strings.Count(comps, "com.example.Discovery") != 1 || strings.Count(comps, "registrar:") != 2 || !strings.Contains(comps, "Registrar &amp; more") ||
		!strings.Contains(comps, `android:authorities="dev.example.app.init"`) || strings.Contains(comps, "targetApi") || strings.Contains(comps, "appComponentFactory") {
		t.Fatalf("comps:\n%s", comps)
	}
	if _, _, err := mergeLibraryManifests([][]byte{[]byte("<resources/>")}, "dev.example.app", map[string]bool{}); err == nil {
		t.Fatal("accepted non-manifest")
	}
}

func TestGoogleServicesSelectsTheApplicationClient(t *testing.T) {
	file := filepath.Join(t.TempDir(), "google-services.json")
	mustWrite(t, file, `{"project_info":{"project_number":"1234","project_id":"demo","storage_bucket":"demo.appspot.com"},"client":[{"client_info":{"mobilesdk_app_id":"1:1234:android:other","android_client_info":{"package_name":"dev.example.other"}},"api_key":[{"current_key":"key-other"}]},{"client_info":{"mobilesdk_app_id":"1:1234:android:app","android_client_info":{"package_name":"dev.example.app"}},"api_key":[{"current_key":"key<&>"}]}]}`)
	v, err := readGoogleServices(file, "dev.example.app")
	if err != nil || v.AppID != "1:1234:android:app" || v.SenderID != "1234" || v.APIKey != "key<&>" {
		t.Fatalf("%+v %v", v, err)
	}
	assertContainsAll(t, "resource", string(v.resource()), `<string name="google_api_key" translatable="false">key&lt;&amp;&gt;</string>`, `name="gcm_defaultSenderId"`)
	if _, err := readGoogleServices(file, "dev.example.missing"); err == nil || !strings.Contains(err.Error(), "no Android client") {
		t.Fatalf("missing client: %v", err)
	}
}

func TestPushFlagsAreAndroidNativeAndPaired(t *testing.T) {
	a := app{Renderer: "native", PushConfig: "/config/google-services.json", PushLibraries: "/libs"}
	must(t, validateDeviceFeatures(a, "android-emu"))
	for _, tc := range []struct {
		a        app
		platform string
	}{
		{app{Renderer: "native", PushConfig: "/config.json"}, "android-emu"},
		{app{Renderer: "webview", PushConfig: "/config.json", PushLibraries: "/libs"}, "android-emu"},
		{a, "ios-sim"},
	} {
		if validateDeviceFeatures(tc.a, tc.platform) == nil {
			t.Fatalf("accepted %+v on %s", tc.a, tc.platform)
		}
	}
}

func TestDexOutputsIncludesEverySecondaryDex(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"classes.dex", "classes2.dex", "classes3.dex", "classes5.dex"} {
		mustWrite(t, filepath.Join(dir, n), "")
	}
	if files, err := dexOutputs(filepath.Join(dir, "classes.dex")); err != nil || len(files) != 3 || filepath.Base(files[2]) != "classes3.dex" {
		t.Fatalf("%v %v", files, err)
	}
}

func TestAndroidHealthManifest(t *testing.T) {
	t.Parallel()
	a := nativeApp(t).forAndroid(34)
	assertNotContainsAny(t, "plain manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "VIEW_PERMISSION_USAGE")
	a.Extensions = []compiledExtension{{manifest: health.Definition().Manifest}}
	if _, err := configureAndroidHealthRationale(a); err == nil {
		t.Fatal("accepted without rationale")
	}
	a.HealthRationale = filepath.Join(t.TempDir(), "HealthPermissionsRationaleActivity.java")
	mustWrite(t, a.HealthRationale, healthRationaleTestSource)
	a.healthRationaleJava = mustVal(configureAndroidHealthRationale(a))(t)
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "Health Connect manifest", manifest)
	assertContainsAll(t, "Health Connect manifest", string(manifest),
		`<uses-permission android:name="android.permission.health.READ_HEART_RATE" />`,
		`<activity android:name="dev.gofastr.nativeui.HealthPermissionsRationaleActivity" android:exported="false" />`,
		`<activity-alias android:name=".ViewHealthPermissionUsage" android:targetActivity="dev.gofastr.nativeui.HealthPermissionsRationaleActivity"`,
		`android:exported="true" android:permission="android.permission.START_VIEW_PERMISSION_USAGE"`,
		`<action android:name="android.intent.action.VIEW_PERMISSION_USAGE" />`,
		`<category android:name="android.intent.category.HEALTH_PERMISSIONS" />`,
	)
	t.Run("SDK", func(t *testing.T) {
		sdk, err := findAndroidSDK(false)
		if err != nil || sdk.api < 34 {
			t.Skipf("Android SDK API 34+ and JDK required: %v", err)
		}
		dir := t.TempDir()
		a.Extensions[0].directory = mustVal(filepath.Abs(filepath.Join("..", "..", "extension", "health")))(t)
		sources := mustVal(prepareAndroidHost(&runner{ctx: context.Background(), out: io.Discard}, a, dir))(t)
		for _, p := range sources {
			if filepath.Base(p) == "HealthPermissionsRationaleActivity.java" {
				compileAndroidSDKJava(t, sdk, dir, nil, []string{p}, "compile privacy policy activity")
			}
		}
		mustVal(os.Stat(filepath.Join(dir, "dev", "gofastr", "nativeui", "HealthPermissionsRationaleActivity.class")))(t)
		mp := filepath.Join(dir, "AndroidManifest.xml")
		testWriteFile(t, mp, manifest, 0o600)
		if out, err := exec.Command(sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, mp, filepath.Join(dir, "base.apk"), nil, false)...).CombinedOutput(); err != nil {
			t.Fatalf("link Health Connect manifest: %v\n%s", err, out)
		}
	})
}

func TestAndroidHealthAuthorizationActionDispatch(t *testing.T) {
	assertAndroidSourceSections(t, readAndroidSource(t, "GofastrActivity.java"), []androidSourceSectionCheck{
		{"private void applyDeferred(", "private void apply(Frame f,", []string{"apply(frame,response,reply,-1,"}, nil},
		{"private void apply(Frame f,", "private void applyMutation(", []string{"actionGeneration==foregroundGeneration", "services.run(service,admittedAction,"}, nil},
	})
	assertAndroidSourceSections(t, readAndroidSource(t, "Services.java"), []androidSourceSectionCheck{
		{`else if(request.has("extension"))`, `else if(request.has("scan"))`, []string{"boolean admitted = admittedAction && foreground && !disposed;", "activeExtension.perform(host, payload, admitted, owner, completion);"}, nil},
	})
}

func TestAndroidHandoffManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			var parsed struct {
				Queries []struct {
					Action struct {
						Name string `xml:"name,attr"`
					} `xml:"action"`
					Data struct {
						Scheme string `xml:"scheme,attr"`
					} `xml:"data"`
				} `xml:"queries>intent"`
			}
			must(t, xml.Unmarshal(manifest, &parsed))
			for scheme, action := range map[string]string{"mailto": "android.intent.action.SENDTO", "smsto": "android.intent.action.SENDTO", "tel": "android.intent.action.DIAL"} {
				count := 0
				for _, q := range parsed.Queries {
					if q.Data.Scheme == scheme {
						count++
						if q.Action.Name != action {
							t.Errorf("%s uses %s, want %s", scheme, q.Action.Name, action)
						}
					}
				}
				if (renderer == "native" && count != 1) || (renderer == "webview" && count != 0) {
					t.Errorf("%s count = %d", scheme, count)
				}
			}
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "SEND_SMS", "CALL_PHONE", "CALL_PRIVILEGED", "QUERY_ALL_PACKAGES", `android.intent.action.CALL"`)
		})
	}
}

func TestAndroidHandoffIntentsAndOutcomes(t *testing.T) {
	t.Parallel()
	_, body, found := strings.Cut(readAndroidSource(t, "SystemHandoff.java"), "final class SystemHandoff")
	if !found {
		t.Fatal("missing SystemHandoff")
	}
	host := readAndroidSource(t, "GofastrActivity.java")
	connect := androidJavaSection(t, host, "private JSONObject connect(", "private JSONObject request(")
	admit := androidJavaSection(t, host, "private void applyMutation(", "private void settleService(")
	runAndroidJavaFixture(t, "AndroidHandoffFixture", readTestdata(t, "androidhandoff.java")+"\nfinal class SystemHandoff"+body+
		"\nclass HandoffHost extends HandoffHostFixture {\n"+strings.Replace(connect, "private ", "", 1)+strings.Replace(admit, "private ", "", 1)+"\n}")
}

func TestAndroidHandoffWiring(t *testing.T) {
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"), `else if(request.has("handoff")) finish(SystemHandoff.open(host, request.optJSONObject("handoff"), foreground && !disposed));`)
	mutate := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "private void mutate(", "private void fenceNavigation(")
	_, after, ok1 := strings.Cut(mutate, `JSONObject recovery=request(f,"complete");`)
	rec, norm, ok2 := strings.Cut(after, "return;")
	if !ok1 || !ok2 {
		t.Fatal("mutate missing recovery/return")
	}
	assertContainsAll(t, "recovery", rec, "applyMutation(f,response,settled,req,")
	assertContainsAll(t, "normal", norm, "applyMutation(f,response,settled,req,")
}

func TestAndroidOAuthActionWiring(t *testing.T) {
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"),
		`boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`,
		`services.run(service,admittedAction,`,
		`if (services.isOAuthCallback(intent)) return;`,
		`services.cancelOAuth();`,
	)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"), `oauth.open(authentication, admittedAction && foreground, taskCallback(this::finish));`)
}

func TestAndroidOAuthRedirectFlag(t *testing.T) {
	if r, err := parseAndroidOAuthRedirect(testAndroidOAuthRedirect, "example-nav"); err != nil || r != (androidOAuthRedirect{testAndroidOAuthRedirect, "dev.example.login", "signin", "/return"}) {
		t.Fatalf("valid redirect: %+v %v", r, err)
	}
	for _, bad := range []string{
		"https://signin/return", "file://signin/return", "dev.example.login:/return", "dev.example.login:///return",
		"dev.example.login://signin", "DEV.example.login://signin/return", "dev.example.login://SIGNIN/return",
		"dev.example.login://signin:123/return", "dev.example.login://user@signin/return", "dev.example.login://*/return",
		"dev.example.login://signin/return?", "dev.example.login://signin/return#", "dev.example.login://signin/%72eturn",
		"dev.example.login://signin/a/../return", "dev.example.login://signin/a//return", "example-nav://signin/return",
	} {
		if _, err := parseAndroidOAuthRedirect(bad, "example-nav"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, args := range [][]string{
		{"doctor", "--platform", "android"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused"},
		{"build", "--platform", "android", "--renderer", "webview", "--pkg", "unused"},
		{"build", "--platform", "windows", "--renderer", "native", "--pkg", "unused"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--url-scheme", "dev.example.login"},
	} {
		assertCLI(t, 2, "--android-oauth-redirect-uri", append(args, "--android-oauth-redirect-uri", testAndroidOAuthRedirect)...)
	}
}

func TestAndroidOAuthManifestOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, renderer, redirect string
		want                     bool
	}{
		{"default", "native", "", false},
		{"opt-in", "native", testAndroidOAuthRedirect, true},
		{"webview", "webview", testAndroidOAuthRedirect, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer, a.URLScheme = tc.renderer, "example-nav"
			a.OAuthRedirect, _ = parseAndroidOAuthRedirect(tc.redirect, a.URLScheme)
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, tc.name+" manifest", manifest)
			main, recv, found := bytes.Cut(manifest, []byte(`android:name="dev.gofastr.nativeui.OAuthCallbackActivity"`))
			if found != tc.want || bytes.Contains(main, []byte(`android:scheme="dev.example.login"`)) || !bytes.Contains(main, []byte(`android:scheme="example-nav"`)) {
				t.Fatal("OAuth opt-in or deep link mismatch")
			}
			if tc.want {
				assertContainsAll(t, "receiver", string(recv), `<data android:scheme="dev.example.login" android:host="signin" android:path="/return" />`)
			}
			act := renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a)
			if bytes.Contains(act, []byte(testAndroidOAuthRedirect)) != tc.want {
				t.Fatal("MainActivity mismatch")
			}
		})
	}
}

func TestAndroidOAuthCustomTabsAndCallbacks(t *testing.T) {
	t.Parallel()
	runAndroidJavaFixture(t, "AndroidOAuthFixture", androidBrowserFixture(t, readTestdata(t, "androidoauth.java"), "Browser.java", "WebLinks.java", "OAuthLogin.java", "OAuthCallbackActivity.java"))
}

func TestAndroidPrivacyLockDismissesOwnedPresentation(t *testing.T) {
	t.Parallel()
	act := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "onPause", androidJavaSection(t, act, "protected void onPause()", "super.onPause();"), "lockProtectedFrames();")
	fields := androidJavaSection(t, act, "private AlertDialog presentation;", "private Services services;")
	locking := androidJavaSection(t, act, "private void lockProtectedFrames()", "private void reopenLocked()")
	present := androidJavaSection(t, act, "private void present(Frame", "private void stopWatch()")
	cancelPolicy := androidJavaSection(t, present, "dialog.setCancelable(", "Consumer<String> respond=")
	reg := androidJavaSection(t, present, "dialog.setOnCancelListener(", `if(model.optString("kind")`)
	runAndroidJavaFixture(t, "PrivacyLock", `import java.util.*; import java.util.function.Consumer;
class PrivacyLock {
    `+fields+`
    static class AlertDialog { boolean visible, cancelable=true; Consumer<AlertDialog> cancel; void setCancelable(boolean v){cancelable=v;} void setCanceledOnTouchOutside(boolean v){if(v)cancelable=true;} void setOnCancelListener(Consumer<AlertDialog> l){cancel=l;} void show(){visible=true;} void dismiss(){visible=false;} }
    static class JSONObject { JSONObject optJSONObject(String k){return this;} String optString(String k){return "/locked";} boolean optBoolean(String k){return false;} }
    static class JSON { static JSONObject object(Object... a){return new JSONObject();} }
    static class View { void removeAllViews() {} } static class EditText extends View { void setText(String v) {} }
    static class Frame { boolean retired, updating; JSONObject screen=new JSONObject(); Map<String,View> controls=new HashMap<>(), values=controls, secureValues=controls, secureRevisions=controls, fieldErrors=new HashMap<>(); List<View> panels=new ArrayList<>(); Object editor, tableView, deferredResponse, deferredReply, richTextView; View content=new View(); Frame richText=this, listRenderer=this; void clear(Object v){} void setInteractive(boolean v){} void syncSliderInteractivity(){} void dispose(){} }
    Frame current=new Frame(); Map<String,ArrayList<Frame>> stacks=new HashMap<>(); PrivacyLock services=this, pdfPreviews=this; View viewport=new View();
    String lockedDestination, connection; int privacyGeneration, clipboardGeneration, responses; boolean navigationPending, privacyLockPending;
    void closeActive(){} void cancelOAuth(){} void cancelPasskeys(){} void cancelDocumentScan(){} void cancelContacts(){} void cancelPrint(){} void cancelStreamShare(){}
    ArrayList<Frame> stack(){return stacks.get("root");} void show(Frame f){} void shortCall(JSONObject r, Consumer<JSONObject> c){} boolean error(JSONObject r, Frame f){return false;}
    void cancelOpen(){navigationPending=false;} void reopenLocked(){} boolean canAct(Frame f){return false;}
    void showDialog(Frame f, AlertDialog dialog) { JSONObject model=new JSONObject(); `+cancelPolicy+` Consumer<String> respond=c->responses++; `+reg+` }
    `+locking+`
    public static void main(String[] args) {
        var p = new PrivacyLock(); p.stacks.put("root", new ArrayList<>(List.of(p.current)));
        AlertDialog d = new AlertDialog(); p.showDialog(p.current, d);
        if (!d.visible || d.cancelable) throw new AssertionError("non-dismissible");
        Consumer<AlertDialog> q = d.cancel; p.stack().set(0, new Frame()); p.lockProtectedFrames();
        if (!d.visible || p.presentation != d) throw new AssertionError("other frame");
        Frame pf = p.current; pf.fieldErrors.put("date", new View()); pf.panels.add(new View()); p.stack().add(pf); p.lockProtectedFrames();
        if (d.visible || p.presentation != null || p.presentationOwner != null || p.current != null || d.cancel != null || !pf.fieldErrors.isEmpty() || !pf.panels.isEmpty()) throw new AssertionError("survived pause");
        q.accept(d); if (p.responses != 0) throw new AssertionError("stale response");
    }
}`)
}

func TestAndroidExtensionActivityResultSlot(t *testing.T) {
	t.Parallel()
	src := readAndroidSource(t, "Services.java")
	launch := androidJavaSection(t, src, "    public void launchForResult(", "    void launchARActivity(")
	dispatch := androidJavaSection(t, src, "        if(code!=activityCode || result==null)return;", "        if(code==AR_ACTIVITY){")
	runAndroidJavaFixture(t, "ExtensionResultFixture", `import java.util.function.BiConsumer;
class ExtensionResultFixture {
    static final int CALENDAR=1, SHARE=2, EXTENSION_RESULT=417;
    static class Activity { static final int RESULT_OK=-1; } static class Intent {} static class CalendarEvents { static Object editorClosed(){return new Object();} }
    static class Host { int launches, code; boolean reject; void startActivityForResult(Intent i, int rc){if(reject) throw new IllegalStateException("no"); launches++; code=rc;} }
    final Host host=new Host(); Object result, picked; int activityCode, failures; BiConsumer<Integer,Intent> extensionResult;
    void failed(Exception e){failures++;} void finish(Object o){throw new AssertionError("non-ext");} static Object outcome(String s, String d){return new Object();}
`+launch+`
    void activityResult(int code, int status, Intent data) { `+dispatch+` throw new AssertionError("code"); }
    static void check(boolean ok, String m){if(!ok) throw new AssertionError(m);}
    static void refuse(Runnable r, String m){try{r.run();}catch(IllegalStateException ok){return;} throw new AssertionError(m);}
    public static void main(String[] args) {
        var s = new ExtensionResultFixture(); Intent req = new Intent(), rep = new Intent(); int[] del = {0};
        BiConsumer<Integer,Intent> first = (st, d) -> { check(st == Activity.RESULT_OK && d == rep && s.activityCode == 0 && s.extensionResult == null, "cb"); del[0]++; };
        refuse(() -> s.launchForResult(req, first), "no task");
        s.result = new Object(); s.launchForResult(req, first); check(s.host.launches == 1 && s.host.code == EXTENSION_RESULT, "first");
        refuse(() -> s.launchForResult(req, (st, d) -> {}), "occupied"); check(s.host.launches == 1 && s.extensionResult == first, "kept");
        s.activityResult(SHARE, Activity.RESULT_OK, rep); check(del[0] == 0 && s.extensionResult == first, "unrelated");
        s.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, rep); s.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, rep);
        check(del[0] == 1 && s.activityCode == 0 && s.extensionResult == null, "once");
        s.host.reject = true; s.launchForResult(req, first); check(s.failures == 1 && s.activityCode == 0 && s.extensionResult == null, "fail clear");
        s.host.reject = false; s.launchForResult(req, first); s.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, rep);
        check(s.host.launches == 2 && del[0] == 2, "reuse");
    }
}`)
}

func TestAndroidBackgroundRefreshManifestAndHost(t *testing.T) {
	a := nativeApp(t)
	assertNotContainsAny(t, "plain manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "BackgroundService")
	assertContainsAll(t, "plain activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "backgroundRefreshEnabled() { return false; }")
	a.BackgroundRefresh = true
	for _, p := range []string{"android-emu", "android", "ios-sim", "ios-device"} {
		must(t, validateDeviceFeatures(a, p))
	}
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "background refresh manifest", manifest)
	assertContainsAll(t, "manifest", string(manifest), `android:name=".BackgroundService"`, `android:permission="android.permission.BIND_JOB_SERVICE"`, `android:exported="false"`, "android.permission.RECEIVE_BOOT_COMPLETED")
	assertContainsAll(t, "activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "backgroundRefreshEnabled() { return true; }")
	assertContainsAll(t, "service", string(renderAndroidTemplate(t, "templates/android/BackgroundService.java.tmpl", a)), a.JavaClass+".backgroundRefresh(timeoutMillis)", a.JavaClass+".cancelBackgroundRefresh()")
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("accepted WebView")
	}
}

func TestAndroidBackgroundRefreshCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	application := mustVal(newApp(featuresPkg, "featuresnative", "dev.gofastr.features", "Device Features", ""))(t)
	application.Renderer = "native"
	a := application.forAndroid(sdk.api)
	a.BackgroundRefresh = true
	dir, sources := androidHostSources(t, &a)
	compileAndroidSDKJava(t, sdk, filepath.Join(dir, "classes"), nil, sources, "background refresh Android SDK compile")
}

func TestAndroidBrowserManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, renderer+" Android manifest", manifest)
			_, after, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(after, []byte("</queries>"))
			assertContainsAll(t, renderer+" queries", string(queries), `<intent><action android:name="android.support.customtabs.action.CustomTabsService" /></intent>`)
			assertContainsAll(t, renderer+" manifest", string(manifest), `android:minSdkVersion="24"`)
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "QUERY_ALL_PACKAGES")
		})
	}
}

func TestAndroidBrowserProviderAndLifecycle(t *testing.T) {
	t.Parallel()
	runAndroidJavaFixture(t, "AndroidBrowserFixture", androidBrowserFixture(t, "", "Browser.java", "WebLinks.java"))
}

func androidBrowserFixture(t *testing.T, source string, sources ...string) string {
	t.Helper()
	fixture := readTestdata(t, "androidbrowser.java")
	if source == "" {
		source = fixture
	} else {
		_, stubs, _ := strings.Cut(fixture, "\nclass Activity extends Context")
		source += "\nclass Activity extends Context" + stubs
	}
	for _, name := range sources {
		prefix := "final class " + strings.TrimSuffix(name, ".java")
		_, body, found := strings.Cut(readAndroidSource(t, name), prefix)
		if !found {
			t.Fatalf("missing class in %s", name)
		}
		source += "\n" + prefix + body
	}
	return source
}
