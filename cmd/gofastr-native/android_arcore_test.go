package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	renderarcore "github.com/DonaldMurillo/gofastr-native/render/android/arcore"
)

func TestARCoreRejectsUnpinnedAAR(t *testing.T) {
	dir := t.TempDir()
	aar := filepath.Join(dir, "core.aar")
	writeZip(t, aar, nil)
	r := &runner{ctx: context.Background(), out: io.Discard}
	_, err := prepareARCore(r, &app{ARCoreAAR: aar}, dir, dir)
	if err == nil || !strings.Contains(err.Error(), "SHA-256 "+arcoreSHA256) {
		t.Fatalf("got %v, want ARCore SHA-256 mismatch", err)
	}
}

func TestARCoreRejectsMissingABI(t *testing.T) {
	dir := t.TempDir()
	aar := filepath.Join(dir, "core.aar")
	writeZip(t, aar, map[string]string{
		"jni/arm64-v8a/libarcore_sdk_c.so":   "c",
		"jni/arm64-v8a/libarcore_sdk_jni.so": "jni",
	})
	err := addARCoreNativeLibraries(aar, dir, []string{"arm64-v8a", "x86_64"})
	if err == nil || !strings.Contains(err.Error(), "lacks x86_64/libarcore_sdk_c.so") {
		t.Fatalf("got %v, want missing x86_64 library error", err)
	}
}

func TestARCoreFlagRejectedByDoctor(t *testing.T) {
	code, _, stderr := runCLI(t, "doctor", "--arcore-aar", "x")
	if code != 2 || !strings.Contains(stderr, "--arcore-aar applies only to build, run, and dev") {
		t.Fatalf("doctor exited %d: %s", code, stderr)
	}
}

func TestARCoreDeduplicatesExtensionCameraPermission(t *testing.T) {
	a := nativeApp(t).forAndroid(34)
	a.ARCoreAAR = "core.aar"
	a.Extensions = []compiledExtension{{manifest: extension.Manifest{Android: &extension.Android{
		Permissions: []string{"android.permission.CAMERA"},
	}}}}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(manifest, []byte(`<uses-permission android:name="android.permission.CAMERA" />`)); n != 1 {
		t.Fatalf("got %d CAMERA uses-permission entries, want 1", n)
	}
}

func TestARCoreValidatesAnchorActivityResult(t *testing.T) {
	source, err := renderarcore.Sources.ReadFile("ARCore.java")
	if err != nil {
		t.Fatal(err)
	}
	start := "                    if (data == null) {"
	body := androidJavaSection(t, string(source), start, "                });")
	runAndroidJavaFixture(t, "AnchorResult", `import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.function.Consumer;

class AnchorResult {
    static class JSONObject extends HashMap<String,Object> {}
    static class JSONArray extends ArrayList<Float> {
        void put(Float coordinate) { add(coordinate); }
    }
    static class JSON {
        static JSONObject object(Object... pairs) {
            JSONObject object = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) object.put((String)pairs[i], pairs[i + 1]);
            return object;
        }
    }
    static class Services {
        static JSONObject outcome(String status, String message) {
            return JSON.object("status", status, "message", message);
        }
    }
    static class Intent {
        final String status;
        final String message;
        final float[] position;
        Intent(float[] position) { this("completed", null, position); }
        Intent(String status, String message, float[] position) {
            this.status = status;
            this.message = message;
            this.position = position;
        }
        String getStringExtra(String key) {
            if ("status".equals(key)) return status;
            if ("message".equals(key)) return message;
            throw new AssertionError(key);
        }
        float[] getFloatArrayExtra(String key) { return position; }
    }
    static void complete(Intent data, Consumer<JSONObject> result) {
`+body+`
    }
    static JSONObject check(Intent data, String status) {
        List<JSONObject> results = new ArrayList<>();
        complete(data, results::add);
        if (results.size() != 1) throw new AssertionError(results);
        JSONObject outcome = results.get(0);
        if (!status.equals(outcome.get("status"))) throw new AssertionError(outcome);
        if (outcome.containsKey("ar") != status.equals("completed")) throw new AssertionError(outcome);
        return outcome;
    }
    public static void main(String[] args) {
        check(null, "cancelled");
        for (String status : List.of("denied", "failed")) {
            String message = "Session " + status;
            JSONObject outcome = check(new Intent(status, message, null), status);
            if (!message.equals(outcome.get("message"))) throw new AssertionError(outcome);
        }
        JSONObject success = check(new Intent(new float[]{1, 2, 3}), "completed");
        if (!List.of(1f, 2f, 3f).equals(((JSONObject)success.get("ar")).get("position"))) throw new AssertionError(success);
        check(new Intent(null), "failed");
        check(new Intent(new float[]{1, 2}), "failed");
        check(new Intent(new float[]{1, Float.NaN, 3}), "failed");
        check(new Intent(new float[]{1, 2, Float.POSITIVE_INFINITY}), "failed");
    }
}`)
}

func TestARCoreIsOptIn(t *testing.T) {
	a := nativeApp(t).forAndroid(34)
	plain, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	a.ARCoreAAR = "core.aar"
	enabled, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "AR Optional manifest", enabled)
	for _, marker := range []string{"android.permission.CAMERA", "com.google.ar.core", "ARSessionActivity"} {
		if bytes.Contains(plain, []byte(marker)) || !bytes.Contains(enabled, []byte(marker)) {
			t.Errorf("%q should only occur in the explicitly enabled manifest", marker)
		}
	}
	if !bytes.Contains(enabled, []byte(`android:name="com.google.ar.core" android:value="optional"`)) {
		t.Fatal("AR must not exclude non-AR hardware")
	}
	if err := validateDeviceFeatures(a, "android-emu"); err != nil {
		t.Fatal(err)
	}
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("ARCore works only on Android")
	}
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("ARCore works only in the native renderer")
	}
}

func TestARCoreStartsSessionWhenCameraPermissionIsGranted(t *testing.T) {
	source, err := renderarcore.Sources.ReadFile("ARSessionActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	handler := androidJavaSection(t, string(source), "    @Override public void onRequestPermissionsResult(", "    @Override public void onConfigurationChanged(")
	runAndroidJavaFixture(t, "ARCameraPermission", `class ARCameraPermission extends Activity {
    static final int CAMERA = 1;
    static class PackageManager { static final int PERMISSION_GRANTED = 0; }
    int started;
    String status;
    void startSession() { started++; }
    void settle(String status, String message) { this.status = status; }
`+handler+`
    public static void main(String[] args) {
        ARCameraPermission activity = new ARCameraPermission();
        String[] permissions = {"android.permission.CAMERA"};
        activity.onRequestPermissionsResult(2, permissions, new int[]{0});
        if (activity.started != 0 || activity.status != null) throw new AssertionError("unrelated permission handled");
        activity.onRequestPermissionsResult(CAMERA, permissions, new int[]{0});
        if (activity.started != 1 || activity.status != null) throw new AssertionError("camera grant did not start session");
        activity.onRequestPermissionsResult(CAMERA, permissions, new int[]{});
        if (activity.started != 1 || !"denied".equals(activity.status)) throw new AssertionError("empty camera grant did not return denial");
        activity.status = null;
        activity.onRequestPermissionsResult(CAMERA, permissions, new int[]{-1});
        if (activity.started != 1 || !"denied".equals(activity.status)) throw new AssertionError("camera denial not returned");
    }
}
class Activity {
    public void onRequestPermissionsResult(int code, String[] permissions, int[] grants) {}
}`)
}

func TestARCoreClosesSessionAfterPauseOffMainThread(t *testing.T) {
	source, err := renderarcore.Sources.ReadFile("ARSessionActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	lifecycle := androidJavaSection(t, string(source), "    @Override protected void onPause()", "    private void place(")
	runAndroidJavaFixture(t, "ARSessionLifecycle", `import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

class ARSessionLifecycle extends Activity {
    final Surface surface = new Surface();
    Session session = new Session();
    boolean running = true;

    class Surface {
        boolean paused;
        void onPause() { paused = true; }
    }

    class Session {
        final Thread main = Thread.currentThread();
        final CountDownLatch closed = new CountDownLatch(1);
        boolean paused;
        void pause() {
            if (Thread.currentThread() != main || !surface.paused) throw new AssertionError("pause before renderer stops");
            paused = true;
        }
        void close() {
            if (Thread.currentThread() == main || !paused || session != null) throw new AssertionError("unsafe session close");
            closed.countDown();
        }
    }

`+lifecycle+`
    public static void main(String[] args) throws Exception {
        ARSessionLifecycle activity = new ARSessionLifecycle();
        Session session = activity.session;
        activity.onPause();
        activity.onDestroy();
        if (activity.session != null || !session.closed.await(2, TimeUnit.SECONDS)) throw new AssertionError("session not closed");
    }
}

class Activity {
    protected void onPause() {}
    protected void onDestroy() {}
}`)
}

func TestARCoreReturnsLatestPoseWithUnchangedInstruction(t *testing.T) {
	source, err := renderarcore.Sources.ReadFile("ARSessionActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	update := androidJavaSection(t, string(source), "    void updatePlacement(", "    void fail(")
	settle := androidJavaSection(t, string(source), "    private void settle(", "\n}")
	runAndroidJavaFixture(t, "ARPlacement", `import java.util.ArrayDeque;

class ARPlacement {
    static final int RESULT_OK = -1;
    static class Intent {
        float[] position;
        Intent putExtra(String key,String value) { return this; }
        Intent putExtra(String key,float[] value) { position=value; return this; }
    }
    static class TextView { void setText(String text) {} }
    static class Button { boolean enabled; void setEnabled(boolean value) { enabled=value; } }
    final ArrayDeque<Runnable> posted=new ArrayDeque<>();
    final TextView instruction=new TextView();
    final Button done=new Button();
    boolean finished;
    volatile float[] position;
    String reportedInstruction;
    Intent result;
    boolean isFinishing() { return finished; }
    boolean isDestroyed() { return false; }
    void runOnUiThread(Runnable callback) { posted.add(callback); }
    void setResult(int code,Intent data) { result=data; }
    void finish() { finished=true; }
`+update+settle+`
    public static void main(String[] args) {
        ARPlacement activity=new ARPlacement();
        activity.updatePlacement("Anchor placed",new float[]{1,2,3});
        activity.posted.remove().run();
        if (!activity.done.enabled) throw new AssertionError("Done not enabled");
        float[] latest={4,5,6};
        activity.updatePlacement("Anchor placed",latest);
        activity.settle("completed",null);
        if (activity.result==null || activity.result.position!=latest || !activity.posted.isEmpty()) throw new AssertionError("stale pose or extra UI work");
        ARPlacement lost=new ARPlacement();
        lost.updatePlacement("Anchor placed",latest);
        lost.posted.remove().run();
        lost.updatePlacement("Look around for a flat surface",null);
        lost.settle("completed",null);
        lost.posted.remove().run();
        if (lost.finished || lost.done.enabled) throw new AssertionError("completed without tracking");
    }
}`)
}

func TestARCoreCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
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
	if err := os.MkdirAll(jni, 0o700); err != nil {
		t.Fatal(err)
	}
	jars, err := prepareARCore(r, &a, dir, jni)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkAARABIs(jni, a.ABIs); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "AndroidManifest.xml")
	if err := writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a); err != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"com.google.ar.core.min_apk_version", "com.google.ar.core.InstallActivity"} {
		if !strings.Contains(a.ARCoreComponents, component) {
			t.Errorf("SDK manifest component %q missing", component)
		}
	}
	resources, err := compileARCoreResources(r, sdk, dir)
	if err != nil {
		t.Fatal(err)
	}
	generated, _, err := linkAndroidLibraryResources(r, sdk, a, dir, manifest, append([]string{"--auto-add-overlay"}, resources...), []string{"com.google.ar.core"})
	if err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(dir, "classes")
	classpath := strings.Join(append([]string{sdk.androidJar}, jars...), string(os.PathListSeparator))
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", classpath, "-d", classes}, sources...)
	args = append(args, generated...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("ARCore SDK compile: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", "arcore", "ARSessionActivity.class")); err != nil {
		t.Fatal(err)
	}
}
