package main

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/barcode"
)

func TestAndroidBarcodeOperationDiscovery(t *testing.T) {
	source, err := barcode.Definition().Assets.ReadFile("GofastrBarcode.java")
	if err != nil {
		t.Fatal(err)
	}
	modes := androidJavaSection(t, string(source), "    private static List<String> modes(", "    @Override public void perform(")
	perform := androidJavaSection(t, string(source), "public void perform(", "    private static void start(")
	runAndroidJavaFixture(t, "BarcodeOperations", `import java.util.*;
import java.util.function.*;
class BarcodeOperations {
    static final String LIVE = "live", PHOTO = "photo", IMAGE = "image";
    static class PackageManager {
        static final String FEATURE_CAMERA_ANY = "camera";
        boolean hardware = true, photo = true;
        boolean hasSystemFeature(String feature) { return hardware; }
    }
    static class Activity {
        final PackageManager packages = new PackageManager();
        PackageManager getPackageManager() { return packages; }
    }
    static class ExtensionHost {
        final Activity activity = new Activity();
        boolean cameraEnabled = true;
        final List<String> started = new ArrayList<>();
        Activity activity() { return activity; }
        boolean canUseCamera() { return cameraEnabled; }
    }
    static class MediaStore { static final String ACTION_IMAGE_CAPTURE = "capture"; }
    static class Intent {
        Intent(String action) { if (!action.equals("capture")) throw new AssertionError(); }
        Object resolveActivity(PackageManager packages) { return packages.photo ? this : null; }
    }
    static class GofastrLiveBarcode {
        static int id;
        static int cameraId() { return id; }
    }
    static class JSONObject {
        final Map<String, String> fields;
        JSONObject(Map<String, String> fields) { this.fields = fields; }
        String optString(String key) { return fields.getOrDefault(key, ""); }
    }
    static class Barcodebind {
        static boolean supports(String request) { return true; }
    }
    static class Services {
        static JSONObject outcome(String status, String message) { return new JSONObject(Map.of("status", status)); }
    }
    static class AlertDialog {
        void setOnDismissListener(Consumer<AlertDialog> listener) {}
        void show() { throw new AssertionError("explicit scan mode opened the chooser"); }
        static class Builder {
            Builder(Activity activity) {}
            Builder setTitle(String title) { return this; }
            Builder setItems(String[] choices, BiConsumer<AlertDialog, Integer> selected) { return this; }
            Builder setNegativeButton(String title, Object listener) { return this; }
            AlertDialog create() { return new AlertDialog(); }
        }
    }
    static void start(ExtensionHost host, String title, String scan, String mode, Consumer<JSONObject> result) {
        host.started.add(mode);
    }
`+modes+perform+`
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
        scanner.perform(host, new JSONObject(Map.of("mode", IMAGE)), result);
        if (!host.started.equals(List.of(IMAGE)) || !outcomes.isEmpty()) {
            throw new AssertionError("advertised image mode did not start directly");
        }
        scanner.perform(host, new JSONObject(Map.of("mode", LIVE)), result);
        if (!host.started.equals(List.of(IMAGE)) || !outcomes.equals(List.of("unsupported"))) {
            throw new AssertionError("unadvertised live mode did not settle as unsupported");
        }
    }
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
