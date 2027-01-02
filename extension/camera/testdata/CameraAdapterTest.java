package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.Rect;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraManager.Opening;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.CaptureResult;
import android.hardware.camera2.params.MeteringRectangle;
import android.os.Build;
import android.os.HandlerThread;
import android.os.Looper;
import android.util.Range;
import android.view.TextureView;
import android.view.View;
import android.widget.TextView;
import java.util.ArrayDeque;
import java.util.HashMap;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

public final class CameraAdapterTest {
    private static final class Fixture implements ExtensionHost {
        final Context context = new Context();
        final ArrayDeque<Runnable> main = new ArrayDeque<>();
        final Map<String, View> views = new HashMap<>();
        Extensions.Component component;
        TextureView preview;

        @Override public Context activity() { return context; }
        @Override public void post(Runnable work) { main.add(work); }
        @Override public int dp(int size) { return size; }
        @Override public int muted() { return 0; }
        @Override public TextView text(String text, int size) { return new TextView(context); }
        @Override public void identifyView(View view, String id) { views.put(id, view); }
        @Override public void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done) {
            throw new AssertionError("Unexpected permission prompt");
        }

        void camera(String id, Integer facing, float maxZoom) {
            CameraCharacteristics caps = new CameraCharacteristics();
            caps.set(CameraCharacteristics.LENS_FACING, facing);
            caps.set(CameraCharacteristics.SCALER_AVAILABLE_MAX_DIGITAL_ZOOM, maxZoom);
            caps.set(CameraCharacteristics.CONTROL_MAX_REGIONS_AF, 1);
            caps.set(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES,
                    new int[]{CaptureRequest.CONTROL_AF_MODE_AUTO, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE});
            caps.set(CameraCharacteristics.SENSOR_INFO_ACTIVE_ARRAY_SIZE, new Rect(16, 24, 4016, 3024));
            context.cameras.cameras.put(id, caps);
        }

        void mount(JSONObject config) throws Exception {
            component = new GofastrCamera().mount(this, config, event -> {});
            preview = (TextureView) ((android.view.ViewGroup) views.get("native.camera.preview")).getChildAt(0);
            preview.listener.onSurfaceTextureAvailable(preview.texture, 100, 100);
            component.resume();
            worker();
        }

        Opening opening(int index) {
            return context.cameras.opens.get(index);
        }

        void configured(Opening opening) {
            check(opening.opened(), "open callback handler stopped");
            worker();
            opening.device.configured();
            worker();
        }

        void deliver() {
            while (!main.isEmpty()) main.remove().run();
            worker();
        }

        String text(String id) {
            return ((TextView) views.get("native.camera." + id)).text.toString();
        }
    }

    private static JSONObject config(String lens, double zoom, String focus) {
        return new JSONObject().put("lens", lens).put("zoom", zoom).put("allowFocus", true)
                .put("focus", new JSONObject().put("mode", focus).put("pointX", 0.0).put("pointY", 0.5))
                .put("exposure", new JSONObject().put("compensationEV", 0));
    }

    private static void worker() {
        for (Looper loop : HandlerThread.loops) {
            while (!loop.queue.isEmpty()) loop.queue.remove().run();
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static Fixture back() {
        Fixture f = new Fixture();
        f.camera("rear", CameraCharacteristics.LENS_FACING_BACK, 4f);
        return f;
    }

    private static void pendingOpen(boolean error) throws Exception {
        Fixture f = back();
        f.mount(config("back", 1, "continuous-auto"));
        Opening old = f.opening(0);
        f.component.suspend();
        worker();
        f.deliver();
        f.component.resume();
        worker();
        check(error ? old.error() : old.opened(), "suspend retired the handler before the open callback");
        worker();
        check(old.device.closed && old.device.session == null, "retired open leaked a device or created a session");
        Opening replacement = f.opening(1);
        f.configured(replacement);
        f.deliver();
        check(replacement.device.session.repeating != null, "replacement preview did not start");
        f.component.dispose();
        worker();
        f.deliver();
        check(HandlerThread.loops.stream().allMatch(loop -> loop.quit), "dispose left a camera worker alive");
        check(replacement.device.closed && replacement.device.session.closed && replacement.device.surface.released,
                "dispose left preview resources open");
    }

    private static void staleSuccess() throws Exception {
        Fixture f = back();
        f.mount(config("back", 4, "continuous-auto"));
        Opening old = f.opening(0);
        f.configured(old);

        f.component.suspend();
        f.context.cameras.cameras.get("rear").set(CameraCharacteristics.SCALER_AVAILABLE_MAX_DIGITAL_ZOOM, 2f);
        f.component.resume();
        worker();
        Opening replacement = f.opening(1);
        f.configured(replacement);

        f.main.remove().run();
        worker();
        check(replacement.device.session.repeating == null, "old success applied controls to the replacement");
        f.deliver();
        check(f.text("status").contains("Zoom 2.0x"), "replacement used the retired camera's capabilities");
        check(old.device.closed && old.device.session.closed && old.device.surface.released,
                "retired Camera2 resources were left open");
    }

    private static void staleFailure(boolean configureFailure) throws Exception {
        Fixture f = back();
        f.camera("selfie", CameraCharacteristics.LENS_FACING_FRONT, 2f);
        f.mount(config("back", 1, "continuous-auto"));
        Opening old = f.opening(0);
        if (configureFailure) {
            check(old.opened(), "open callback handler stopped");
            worker();
            old.device.configureFailed();
        } else {
            check(old.disconnected(), "disconnect callback handler stopped");
        }
        worker();
        f.component.update(config("front", 1, "continuous-auto"), event -> {});
        worker();
        Opening replacement = f.opening(1);
        f.configured(replacement);

        f.deliver();
        check(!replacement.device.closed && !replacement.device.session.closed
                && replacement.device.session.repeating != null && f.text("overlay").isEmpty(),
                "old error closed the replacement or changed its status");
    }

    private static void staleControls() throws Exception {
        Fixture f = back();
        f.mount(config("back", 1, "continuous-auto"));
        f.configured(f.opening(0));
        f.deliver();
        f.component.update(config("back", 4, "continuous-auto"), event -> {});
        Runnable queued = HandlerThread.loops.get(0).queue.remove();

        f.component.suspend();
        f.component.resume();
        f.component.update(config("back", 2, "continuous-auto"), event -> {});
        worker();
        Opening replacement = f.opening(1);
        f.configured(replacement);
        f.deliver();

        CaptureRequest current = replacement.device.session.repeating;
        queued.run();
        check(replacement.device.session.repeating == current, "old worker command changed the replacement's request");
    }

    private static void missingFront() throws Exception {
        Fixture f = back();
        f.mount(config("front", 1, "continuous-auto"));
        f.deliver();
        check(f.context.cameras.opens.isEmpty(), "front preview opened the rear camera");
        check(f.text("overlay").contains("No matching camera lens"), "missing front lens did not report unavailable");
    }

    private static void exactBack(boolean available) throws Exception {
        Fixture f = new Fixture();
        f.camera("external", CameraCharacteristics.LENS_FACING_EXTERNAL, 4f);
        f.camera("unspecified", null, 4f);
        f.camera("unknown", 99, 4f);
        f.camera("selfie", CameraCharacteristics.LENS_FACING_FRONT, 4f);
        if (available) f.camera("rear", CameraCharacteristics.LENS_FACING_BACK, 4f);
        f.mount(config("back", 1, "continuous-auto"));
        f.deliver();
        if (available) {
            check("rear".equals(f.opening(0).id), "back preview selected a camera with a different facing");
        } else {
            check(f.context.cameras.opens.isEmpty(), "back preview opened a camera with a different facing");
            check(f.text("overlay").contains("No matching camera lens"), "missing back lens did not report unavailable");
        }
    }

    private static long triggerCount(CameraCaptureSession session, int trigger) {
        return session.captures.stream().filter(request -> Integer.valueOf(trigger)
                .equals(request.get(CaptureRequest.CONTROL_AF_TRIGGER))).count();
    }

    private static void lock(boolean supported) throws Exception {
        Fixture f = back();
        if (!supported) {
            f.context.cameras.cameras.get("rear").set(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES,
                    new int[]{CaptureRequest.CONTROL_AF_MODE_OFF});
        }
        f.mount(config("back", 2, "locked"));
        Opening opening = f.opening(0);
        f.configured(opening);
        f.deliver();
        CameraCaptureSession session = opening.device.session;
        if (!supported) {
            check(session.captures.isEmpty() && session.repeating.get(CaptureRequest.CONTROL_AF_MODE)
                    == CaptureRequest.CONTROL_AF_MODE_OFF, "fixed-focus lens received an AUTO focus lock");
            check(f.text("status").contains("Fixed focus"), "fixed-focus lens reported focus lock");
            return;
        }
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == 1,
                "locked focus did not issue one START capture");
        check(session.captures.get(0).get(CaptureRequest.CONTROL_AF_MODE) == CaptureRequest.CONTROL_AF_MODE_AUTO
                && session.repeating.get(CaptureRequest.CONTROL_AF_TRIGGER) == CaptureRequest.CONTROL_AF_TRIGGER_IDLE,
                "lock must use AF AUTO and leave repeating requests idle");
        check(f.text("status").contains("Locking focus"), "preview claimed focus lock before a capture result");
        Runnable oldRepeatingAbort = session.repeatingAbort();
        f.component.update(config("back", 2.5, "locked"), event -> {});
        worker();
        oldRepeatingAbort.run();
        session.failRepeating();
        f.deliver();
        check(f.text("status").contains("Locking focus"), "a repeating request failure settled the focus lock");
        session.focusResult(CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED);
        f.deliver();
        check(f.text("status").contains("Focus locked"), "focused capture result did not report lock");
        f.component.update(config("back", 3, "locked"), event -> {});
        worker();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == 1, "zoom restarted the lock");
        f.component.update(config("back", 3, "continuous-auto"), event -> {});
        worker();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_CANCEL) == 1
                && session.repeating.get(CaptureRequest.CONTROL_AF_MODE) == CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE,
                "leaving locked mode did not cancel the one-shot lock and restore continuous focus");
        f.component.update(config("back", 3, "locked"), event -> {});
        worker();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == 2, "reentering locked focus did not start AF");
        session.focusResult(CaptureResult.CONTROL_AF_STATE_NOT_FOCUSED_LOCKED);
        f.deliver();
        check(f.text("status").contains("Focus lock failed"), "unfocused capture result reported successful lock");
    }

    private enum StartFailure { FAILED, ABORTED, REJECTED }

    private static void focusStartFailure(StartFailure failure) throws Exception {
        Fixture f = back();
        f.mount(config("back", 1, "locked"));
        Opening opening = f.opening(0);
        f.configured(opening);
        CameraCaptureSession session = opening.device.session;
        session.rejectFocusStart = failure == StartFailure.REJECTED;
        f.deliver();
        check(f.text("status").contains("Locking focus"), "lock did not report its pending state");

        if (failure == StartFailure.FAILED) session.failFocusStart();
        if (failure == StartFailure.ABORTED) session.abortFocusStart();
        session.focusResult(CaptureResult.CONTROL_AF_STATE_INACTIVE);
        f.deliver();
        check(f.text("status").contains("Focus lock failed"), "AF START " + failure + " left focus pending");
        check(!opening.device.closed && !session.closed && f.text("overlay").isEmpty()
                && session.repeating.get(CaptureRequest.CONTROL_AF_TRIGGER) == CaptureRequest.CONTROL_AF_TRIGGER_IDLE,
                "AF START failure interrupted the preview");

        session.focusResult(CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED);
        f.deliver();
        check(f.text("status").contains("Focus lock failed"), "a later frame overwrote the START failure");
        session.rejectFocusStart = false;
        long starts = triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START);
        f.component.update(config("back", 2, "locked"), event -> {});
        f.deliver();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == starts, "zoom retried the failed lock");

        f.component.update(config("back", 2, "continuous-auto"), event -> {});
        f.component.update(config("back", 2, "locked"), event -> {});
        f.deliver();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == starts + 1,
                "reentering locked focus did not retry after failure");
        session.focusResult(CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED);
        f.deliver();
        check(f.text("status").contains("Focus locked"), "retry after failure did not lock focus");
    }

    private static void staleFocusFailure(boolean reopen) throws Exception {
        Fixture f = back();
        f.mount(config("back", 1, "locked"));
        Opening opening = f.opening(0);
        f.configured(opening);
        f.deliver();
        opening.device.session.failFocusStart();
        check(!f.main.isEmpty(), "AF START failure did not queue a result");
        Runnable result = f.main.remove();

        if (reopen) {
            f.component.suspend();
            f.component.resume();
            worker();
            f.configured(f.opening(1));
            f.deliver();
        } else {
            f.component.update(config("back", 1, "continuous-auto"), event -> {});
            f.component.update(config("back", 1, "locked"), event -> {});
        }
        result.run();
        check(f.text("status").contains("Locking focus"), "a retired focus failure settled the current lock");
        worker();
        CameraCaptureSession current = f.opening(reopen ? 1 : 0).device.session;
        current.focusResult(CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED);
        f.deliver();
        check(f.text("status").contains("Focus locked"), "current focus lock did not complete");
    }

    private static void point(boolean zoomRatio) throws Exception {
        Fixture f = back();
        String lens = zoomRatio ? "front" : "back";
        if (zoomRatio) {
            Build.VERSION.SDK_INT = 30;
            f.camera("selfie", CameraCharacteristics.LENS_FACING_FRONT, 4f);
            f.context.cameras.cameras.get("selfie").set(CameraCharacteristics.CONTROL_ZOOM_RATIO_RANGE, new Range<>(1f, 4f));
        }
        f.mount(config(lens, 2, zoomRatio ? "point" : "continuous-auto"));
        Opening opening = f.opening(0);
        f.configured(opening);
        f.deliver();
        float[] matrix = f.preview.texture.transform;
        if (zoomRatio) {
            // This rotated, mirrored buffer maps the midpoint of the view's left edge to bottom center.
            matrix[4] = -1;
            matrix[12] = 1;
            matrix[1] = -1;
            matrix[13] = 1;
        } else {
            matrix[0] = 1;
            matrix[5] = -1;
            matrix[13] = 1;
        }
        matrix[10] = matrix[15] = 1;
        f.preview.listener.onSurfaceTextureUpdated(f.preview.texture);
        if (!zoomRatio) f.preview.tap(0, 50);
        f.deliver();
        CameraCaptureSession session = opening.device.session;
        CaptureRequest request = session.repeating;
        MeteringRectangle[] metering = request.get(CaptureRequest.CONTROL_AF_REGIONS);
        check(metering != null && metering.length == 1, "focus request is missing the preview metering region");
        Rect area = metering[0].getRect();
        if (zoomRatio) {
            check(request.get(CaptureRequest.CONTROL_ZOOM_RATIO) == 2f
                    && request.get(CaptureRequest.SCALER_CROP_REGION) == null,
                    "zoom-ratio request mixed coordinate systems");
            check(area.bottom == 2649 && (area.left + area.right) / 2 == 2016,
                    "rotated/mirrored point missed the bottom edge of the 16:9 post-zoom preview");
        } else {
            Rect crop = request.get(CaptureRequest.SCALER_CROP_REGION);
            check(area.left >= crop.left && area.right <= crop.right
                    && area.top >= crop.top && area.bottom <= crop.bottom,
                    "visible zoomed edge was metered outside the preview");
            check(crop.left == 1016 && crop.top == 774 && crop.right == 3016 && crop.bottom == 2274,
                    "2x crop did not retain the active-array origin");
            check(area.left == crop.left && (area.top + area.bottom) / 2 == 1524,
                    "point did not map to the center-left of the 16:9 zoomed preview");
        }
        f.preview.listener.onSurfaceTextureUpdated(f.preview.texture);
        f.deliver();
        check(triggerCount(session, CaptureRequest.CONTROL_AF_TRIGGER_START) == 1, "preview point did not start AF once");
        MeteringRectangle[] regions = session.captures.get(0).get(CaptureRequest.CONTROL_AF_REGIONS);
        check(regions[0].getRect().left == area.left, "START used a different point from repeating requests");
    }

    public static void main(String[] args) throws Exception {
        int defaultSdk = Build.VERSION.SDK_INT;
        for (String scenario : args) {
            HandlerThread.loops.clear();
            Build.VERSION.SDK_INT = defaultSdk;
            switch (scenario) {
                case "pending-success": pendingOpen(false); break;
                case "pending-error": pendingOpen(true); break;
                case "stale-success": staleSuccess(); break;
                case "stale-device-error": staleFailure(false); break;
                case "stale-session-error": staleFailure(true); break;
                case "stale-controls": staleControls(); break;
                case "missing-front": missingFront(); break;
                case "missing-back": exactBack(false); break;
                case "exact-back": exactBack(true); break;
                case "focus-lock": lock(true); break;
                case "fixed-focus": lock(false); break;
                case "focus-start-failed": focusStartFailure(StartFailure.FAILED); break;
                case "focus-start-aborted": focusStartFailure(StartFailure.ABORTED); break;
                case "focus-start-rejected": focusStartFailure(StartFailure.REJECTED); break;
                case "stale-focus-mode": staleFocusFailure(false); break;
                case "stale-focus-open": staleFocusFailure(true); break;
                case "crop-focus": point(false); break;
                case "zoom-ratio-focus": point(true); break;
                default: throw new AssertionError(scenario);
            }
        }
    }
}
