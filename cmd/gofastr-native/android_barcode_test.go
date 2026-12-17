package main

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/barcode"
)

// barcodeOperationsFixture runs GofastrBarcode's modes and every perform
// overload against stubs. The ServiceFactory default overloads come from the
// renderer's Extensions.java, so the fixture dispatches as the app does.
func barcodeOperationsFixture(t *testing.T, class, checks string) {
	t.Helper()
	source, err := barcode.Definition().Assets.ReadFile("GofastrBarcode.java")
	if err != nil {
		t.Fatal(err)
	}
	modes := androidJavaSection(t, string(source), "    private static List<String> modes(", "    /** Direct calls without the admission flag")
	perform := androidJavaSection(t, string(source), "    /** Direct calls without the admission flag", "    private static void start(")
	runAndroidJavaFixture(t, class, `import java.util.*;
import java.util.function.*;
class `+class+` implements ServiceFactory {
    static final String LIVE = "live", PHOTO = "photo", IMAGE = "image";
    static void start(ExtensionHost host, String title, String scan, String mode, Consumer<JSONObject> result) {
        host.started.add(mode);
    }
`+modes+perform+checks+`
}
`+serviceFactoryFixture(t)+`
class PackageManager {
    static final String FEATURE_CAMERA_ANY = "camera";
    boolean hardware = true, photo = true;
    boolean hasSystemFeature(String feature) { return hardware; }
}
class Activity {
    final PackageManager packages = new PackageManager();
    PackageManager getPackageManager() { return packages; }
}
class ExtensionHost {
    final Activity activity = new Activity();
    boolean cameraEnabled = true;
    final List<String> started = new ArrayList<>();
    Activity activity() { return activity; }
    boolean canUseCamera() { return cameraEnabled; }
}
class MediaStore { static final String ACTION_IMAGE_CAPTURE = "capture"; }
class Intent {
    Intent(String action) { if (!action.equals("capture")) throw new AssertionError(); }
    Object resolveActivity(PackageManager packages) { return packages.photo ? this : null; }
}
class GofastrLiveBarcode {
    static int id;
    static int cameraId() { return id; }
}
class JSONObject {
    final Map<String, String> fields;
    JSONObject(Map<String, String> fields) { this.fields = fields; }
    String optString(String key) { return fields.getOrDefault(key, ""); }
}
class Barcodebind {
    static boolean supported = true;
    static boolean supports(String request) { return supported; }
}
class Services {
    static JSONObject outcome(String status, String message) { return new JSONObject(Map.of("status", status, "message", message)); }
}
class AlertDialog {
    static int shown;
    void setOnDismissListener(Consumer<AlertDialog> listener) {}
    void show() { shown++; }
    static class Builder {
        Builder(Activity activity) {}
        Builder setTitle(String title) { return this; }
        Builder setItems(String[] choices, BiConsumer<AlertDialog, Integer> selected) { return this; }
        Builder setNegativeButton(String title, Object listener) { return this; }
        AlertDialog create() { return new AlertDialog(); }
    }
}`)
}

func TestAndroidBarcodeOperationDiscovery(t *testing.T) {
	barcodeOperationsFixture(t, "BarcodeOperations", `
    static void expect(ExtensionHost host, String... expected) {
        List<String> found = modes(host);
        if (!found.equals(List.of(expected))) throw new AssertionError(found);
    }
    public static void main(String[] args) throws Exception {
        ExtensionHost host = new ExtensionHost();
        expect(host, LIVE, PHOTO, IMAGE);
        host.activity.packages.photo = false;
        expect(host, LIVE, IMAGE);
        GofastrLiveBarcode.id = -1;
        host.activity.packages.photo = true;
        expect(host, PHOTO, IMAGE);
        host.activity.packages.hardware = false;
        expect(host, IMAGE);
        host.activity.packages.hardware = true;
        GofastrLiveBarcode.id = 0;
        host.cameraEnabled = false;
        expect(host, IMAGE);

        BarcodeOperations scanner = new BarcodeOperations();
        List<String> outcomes = new ArrayList<>();
        Consumer<JSONObject> result = outcome -> outcomes.add(outcome.optString("status"));
        scanner.perform(host, new JSONObject(Map.of("mode", IMAGE)), true, new Object(), result);
        if (!host.started.equals(List.of(IMAGE)) || !outcomes.isEmpty() || AlertDialog.shown != 0) {
            throw new AssertionError("advertised image mode did not start directly");
        }
        scanner.perform(host, new JSONObject(Map.of("mode", LIVE)), true, new Object(), result);
        if (!host.started.equals(List.of(IMAGE)) || !outcomes.equals(List.of("unsupported")) || AlertDialog.shown != 0) {
            throw new AssertionError("unadvertised live mode did not settle as unsupported");
        }
    }`)
}

// TestAndroidBarcodeRequiresAdmittedAction checks that no overload opens the
// mode chooser, the camera or the image picker without an admitted action,
// and that an admitted action still does.
func TestAndroidBarcodeRequiresAdmittedAction(t *testing.T) {
	barcodeOperationsFixture(t, "BarcodeAdmission", `
    interface Call { void run(BarcodeAdmission scanner, ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception; }
    static final Map<String, Call> REFUSED = new LinkedHashMap<>();
    static final Map<String, Call> ADMITTED = new LinkedHashMap<>();
    static {
        REFUSED.put("three-argument", (s, h, r, c) -> s.perform(h, r, c));
        REFUSED.put("four-argument not admitted", (s, h, r, c) -> s.perform(h, r, false, c));
        REFUSED.put("five-argument not admitted", (s, h, r, c) -> s.perform(h, r, false, new Object(), c));
        REFUSED.put("five-argument not admitted, no owner", (s, h, r, c) -> s.perform(h, r, false, null, c));
        ADMITTED.put("four-argument admitted", (s, h, r, c) -> s.perform(h, r, true, c));
        ADMITTED.put("five-argument admitted", (s, h, r, c) -> s.perform(h, r, true, new Object(), c));
    }
    static List<JSONObject> run(Call call, String mode, ExtensionHost host) throws Exception {
        List<JSONObject> outcomes = new ArrayList<>();
        call.run(new BarcodeAdmission(), host, new JSONObject(mode == null ? Map.of() : Map.of("mode", mode)), outcomes::add);
        return outcomes;
    }
    public static void main(String[] args) throws Exception {
        for (Map.Entry<String, Call> entry : REFUSED.entrySet()) {
            for (String mode : Arrays.asList(null, LIVE, PHOTO, IMAGE)) {
                ExtensionHost host = new ExtensionHost();
                int shown = AlertDialog.shown;
                List<JSONObject> outcomes = run(entry.getValue(), mode, host);
                String where = entry.getKey() + " mode " + mode;
                if (!host.started.isEmpty() || AlertDialog.shown != shown) throw new AssertionError(where + " opened UI: " + host.started);
                if (outcomes.size() != 1) throw new AssertionError(where + " settled " + outcomes.size() + " times");
                JSONObject outcome = outcomes.get(0);
                if (!"cancelled".equals(outcome.optString("status"))) throw new AssertionError(where + " status " + outcome.fields);
                if (!"Barcode scanning requires a user action.".equals(outcome.optString("message"))) throw new AssertionError(where + " message " + outcome.fields);
            }
        }
        for (Map.Entry<String, Call> entry : ADMITTED.entrySet()) {
            for (String mode : List.of(LIVE, PHOTO, IMAGE)) {
                ExtensionHost host = new ExtensionHost();
                List<JSONObject> outcomes = run(entry.getValue(), mode, host);
                if (!host.started.equals(List.of(mode)) || !outcomes.isEmpty()) throw new AssertionError(entry.getKey() + " did not start " + mode);
            }
            ExtensionHost host = new ExtensionHost();
            int shown = AlertDialog.shown;
            List<JSONObject> outcomes = run(entry.getValue(), null, host);
            if (AlertDialog.shown != shown + 1 || !host.started.isEmpty() || !outcomes.isEmpty()) throw new AssertionError(entry.getKey() + " did not open the mode chooser");
        }
        Barcodebind.supported = false;
        List<JSONObject> outcomes = run(REFUSED.get("three-argument"), IMAGE, new ExtensionHost());
        if (outcomes.size() != 1 || !"unsupported".equals(outcomes.get(0).optString("status"))) throw new AssertionError("unsupported formats: " + outcomes);
    }`)
}

func TestAndroidLiveBarcodeLifecycle(t *testing.T) {
	source, err := barcode.Definition().Assets.ReadFile("GofastrLiveBarcode.java")
	if err != nil {
		t.Fatal(err)
	}
	s := string(source)
	permission := androidJavaSection(t, s, "    void start()", "    private void showPreview()")
	lifecycle := androidJavaSection(t, s, "    @Override public void onActivityResumed(", "    @Override public void surfaceCreated(")
	settlement := androidJavaSection(t, s, "    private void frameResult(", "\n}")
	runAndroidJavaFixture(t, "LiveBarcodeLifecycle", `import java.util.*;
import java.util.function.Consumer;

class LiveBarcodeLifecycle implements Lifecycle {
    static final String CAMERA_PERMISSION = "camera";
    static final int FRAME_INTERVAL_MS = 100;
    static class JSONObject {
        final String status;
        JSONObject(String status) { this.status = status; }
    }
    static class Services {
        static JSONObject outcome(String status, String message) { return new JSONObject(status); }
    }
    static class Activity {
        final Set<Lifecycle> listeners = new HashSet<>();
        Activity getApplication() { return this; }
        void registerActivityLifecycleCallbacks(Lifecycle scan) {
            if (!listeners.add(scan)) throw new AssertionError("registered twice");
        }
        void unregisterActivityLifecycleCallbacks(Lifecycle scan) {
            if (!listeners.remove(scan)) throw new AssertionError("unregistered twice");
        }
    }
    static class Bundle {}
    static class Host {
        Consumer<Map<String, Boolean>> permissionAnswer;
        final Set<Runnable> callbacks = new HashSet<>();
        void requestExtensionPermissions(String[] names, Consumer<Map<String,Boolean>> answer) {
            if (!Arrays.equals(names, new String[]{CAMERA_PERMISSION})) throw new AssertionError();
            permissionAnswer = answer;
        }
        void answer(boolean granted) { permissionAnswer.accept(Map.of(CAMERA_PERMISSION, granted)); }
        void postDelayed(Runnable callback, int delay) { callbacks.add(callback); }
        void removeCallbacks(Runnable callback) { callbacks.remove(callback); }
    }
    static class Camera {
        boolean stopped, released;
        void setErrorCallback(Object callback) {}
        void setPreviewCallback(Object callback) {}
        void stopPreview() { stopped = true; }
        void release() { if (!stopped || released) throw new AssertionError(); released = true; }
    }
    final Activity activity;
    final Host host = new Host();
    final List<String> outcomes = new ArrayList<>();
    final Runnable nextFrame = () -> {};
    final Consumer<JSONObject> result;
    boolean resumed = true, waitingForPermission = true, finished;
    Dialog dialog;
    final Preview preview = new Preview();
    class Preview {
        Preview getHolder() { return this; }
        void removeCallback(Lifecycle listener) {}
    }
    Camera camera;
    Camera opened;
    void showPreview() {
        if (opened != null) throw new AssertionError("preview reopened");
        opened = camera = new Camera();
        dialog = new Dialog();
    }
    class Dialog {
        void dismiss() { cancel(); }
    }

    LiveBarcodeLifecycle(Activity activity) {
        this.activity = activity;
        result = outcome -> {
            if (activity.listeners.contains(this) || camera != null || (opened != null && !opened.released)) {
                throw new AssertionError("settled before cleanup");
            }
            outcomes.add(outcome.status);
        };
    }
`+permission+lifecycle+settlement+`
    void expect(String status) {
        if (!outcomes.equals(List.of(status))) throw new AssertionError(outcomes);
    }

    public static void main(String[] args) {
        Activity activity = new Activity();
        LiveBarcodeLifecycle denied = new LiveBarcodeLifecycle(activity);
        denied.start();
        denied.onActivityPaused(activity);
        denied.host.answer(false);
        denied.onActivityResumed(activity);
        denied.expect("denied");
        if (denied.opened != null) throw new AssertionError("camera opened after denial");

        LiveBarcodeLifecycle cancelled = new LiveBarcodeLifecycle(activity);
        cancelled.start();
        cancelled.onActivityPaused(activity);
        cancelled.host.answer(true);
        if (cancelled.opened != null) throw new AssertionError("camera opened while paused");
        cancelled.onActivityResumed(activity);
        cancelled.frameResult(null);
        if (cancelled.host.callbacks.isEmpty()) throw new AssertionError("no next frame");
        cancelled.onActivityPaused(activity);
        cancelled.frameResult(new JSONObject("completed"));
        cancelled.expect("cancelled");
        if (!cancelled.host.callbacks.isEmpty()) throw new AssertionError("queued frame survived pause");

        LiveBarcodeLifecycle repeated = new LiveBarcodeLifecycle(activity);
        repeated.start();
        repeated.host.answer(true);
        repeated.frameResult(new JSONObject("completed"));
        repeated.frameResult(new JSONObject("completed"));
        repeated.onActivityDestroyed(activity);
        repeated.expect("completed");

        LiveBarcodeLifecycle hidden = new LiveBarcodeLifecycle(activity);
        hidden.start();
        hidden.onActivityStopped(activity);
        hidden.host.answer(true);
        hidden.onActivityResumed(activity);
        hidden.expect("cancelled");
        if (hidden.opened != null || !activity.listeners.isEmpty()) throw new AssertionError("late camera open");

        LiveBarcodeLifecycle dismissed = new LiveBarcodeLifecycle(activity);
        dismissed.start();
        dismissed.host.answer(true);
        dismissed.dialog.dismiss();
        dismissed.expect("cancelled");
    }
}
interface Lifecycle {
    void onActivityResumed(LiveBarcodeLifecycle.Activity activity);
    void onActivityPaused(LiveBarcodeLifecycle.Activity activity);
    void onActivityStopped(LiveBarcodeLifecycle.Activity activity);
    void onActivityDestroyed(LiveBarcodeLifecycle.Activity activity);
    void onActivityCreated(LiveBarcodeLifecycle.Activity activity, LiveBarcodeLifecycle.Bundle state);
    void onActivityStarted(LiveBarcodeLifecycle.Activity activity);
    void onActivitySaveInstanceState(LiveBarcodeLifecycle.Activity activity, LiveBarcodeLifecycle.Bundle state);
}`)
}
