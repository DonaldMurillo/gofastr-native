package dev.gofastr.nativeui;

import java.lang.ref.WeakReference;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.function.Consumer;

/**
 * Pure-Java control math, capability clamping, and lifecycle state machine for
 * the compiled {@code gofastr.camera/v1} component adapter.
 *
 * <p>Kept independent of Android framework types so zoom ratio and crop-region
 * calculations, metering rectangle coordinate mapping, EV-to-step clamping,
 * flash unavailability handling, and teardown cleanup can be verified directly
 * on a standard JVM.
 */
final class CameraControlState {
    static final float MIN_ZOOM = 1.0f;
    static final float MAX_ZOOM = 10.0f;
    static final float ZOOM_STEP = 0.5f;
    static final float MIN_EXPOSURE_EV = -4.0f;
    static final float MAX_EXPOSURE_EV = 4.0f;
    static final float EXPOSURE_STEP_EV = 0.5f;
    static final int METERING_WEIGHT_MAX = 1000;
    private static final float METERING_FRACTION = 0.15f;
    private static final int MIN_METERING_SIDE = 16;

    static final class ActionItem {
        final String id;
        final String label;

        ActionItem(String id, String label) {
            this.id = id;
            this.label = label;
        }
    }

    static final class Config {
        final String lens;
        final float zoom;
        final String torch;
        final String focusMode;
        final boolean hasFocusPoint;
        final float focusX;
        final float focusY;
        final String exposureMode;
        final float exposureEV;
        final boolean allowZoom;
        final boolean allowTorch;
        final boolean allowFocus;
        final boolean allowExposure;
        final int heightDp;
        final String label;
        final List<ActionItem> actions;

        Config(
                String lens,
                float zoom,
                String torch,
                String focusMode,
                boolean hasFocusPoint,
                float focusX,
                float focusY,
                String exposureMode,
                float exposureEV,
                boolean allowZoom,
                boolean allowTorch,
                boolean allowFocus,
                boolean allowExposure,
                int heightDp,
                String label,
                List<ActionItem> actions) {
            this.lens = "front".equals(lens) ? "front" : "back";
            this.zoom = clampFinite(zoom, MIN_ZOOM, MAX_ZOOM, MIN_ZOOM);
            this.torch = ("on".equals(torch) || "auto".equals(torch)) ? torch : "off";
            this.focusMode = ("point".equals(focusMode) || "locked".equals(focusMode)) ? focusMode : "continuous-auto";
            this.hasFocusPoint = "point".equals(this.focusMode) && hasFocusPoint && Float.isFinite(focusX) && Float.isFinite(focusY);
            this.focusX = this.hasFocusPoint ? clampFinite(focusX, 0f, 1f, 0.5f) : 0.5f;
            this.focusY = this.hasFocusPoint ? clampFinite(focusY, 0f, 1f, 0.5f) : 0.5f;
            this.exposureMode = "locked".equals(exposureMode) ? "locked" : "auto";
            this.exposureEV = clampFinite(exposureEV, MIN_EXPOSURE_EV, MAX_EXPOSURE_EV, 0f);
            this.allowZoom = allowZoom;
            this.allowTorch = allowTorch;
            this.allowFocus = allowFocus;
            this.allowExposure = allowExposure;
            this.heightDp = Math.max(160, Math.min(640, heightDp));
            this.label = (label == null || label.isEmpty()) ? "Camera preview" : label;
            this.actions = actions == null ? Collections.emptyList() : Collections.unmodifiableList(actions);
        }
    }

    static final class Capabilities {
        final float minZoom;
        final float maxZoom;
        final boolean supportsZoomRatio;
        final boolean flashAvailable;
        final int maxAfRegions;
        final CropRect sensor;
        final boolean autoFocus;
        final boolean continuousFocus;
        final int minAeComp;
        final int maxAeComp;
        final float aeStepEV;
        final boolean aeLockAvailable;

        Capabilities(
                float minZoom,
                float maxZoom,
                boolean supportsZoomRatio,
                boolean flashAvailable,
                int maxAfRegions,
                CropRect sensor,
                boolean autoFocus,
                boolean continuousFocus,
                int minAeComp,
                int maxAeComp,
                float aeStepEV,
                boolean aeLockAvailable) {
            float safeMin = (Float.isFinite(minZoom) && minZoom > 0f) ? minZoom : MIN_ZOOM;
            if (!supportsZoomRatio && safeMin < MIN_ZOOM) safeMin = MIN_ZOOM;
            float safeMax = (Float.isFinite(maxZoom) && maxZoom >= safeMin) ? maxZoom : safeMin;
            this.minZoom = safeMin;
            this.maxZoom = safeMax;
            this.supportsZoomRatio = supportsZoomRatio;
            this.flashAvailable = flashAvailable;
            this.maxAfRegions = Math.max(0, maxAfRegions);
            this.sensor = sensor;
            this.autoFocus = autoFocus;
            this.continuousFocus = continuousFocus;
            if (maxAeComp >= minAeComp) {
                this.minAeComp = minAeComp;
                this.maxAeComp = maxAeComp;
            } else {
                this.minAeComp = 0;
                this.maxAeComp = 0;
            }
            this.aeStepEV = (Float.isFinite(aeStepEV) && aeStepEV > 0f) ? aeStepEV : 0f;
            this.aeLockAvailable = aeLockAvailable;
        }

        static Capabilities unavailable() {
            return new Capabilities(MIN_ZOOM, MIN_ZOOM, false, false, 0, null, false, false, 0, 0, 0f, false);
        }

        boolean supportsAfRegions() {
            return autoFocus && maxAfRegions > 0 && sensor != null && sensor.width() > 0 && sensor.height() > 0;
        }

        boolean supportsExposureCompensation() {
            return aeStepEV > 0f && maxAeComp > minAeComp;
        }

        float effectiveMinZoom() {
            float high = Math.max(minZoom, maxZoom);
            float low = Math.max(MIN_ZOOM, minZoom);
            return Math.min(Math.min(low, high), MAX_ZOOM);
        }

        float effectiveMaxZoom() {
            float low = effectiveMinZoom();
            return Math.max(low, Math.min(MAX_ZOOM, Math.max(minZoom, maxZoom)));
        }

        boolean supportsZoomControl() {
            return effectiveMaxZoom() > effectiveMinZoom() + 0.001f;
        }

        int effectiveMinAeComp() {
            return computeExposureIndex(MIN_EXPOSURE_EV, this);
        }

        int effectiveMaxAeComp() {
            return computeExposureIndex(MAX_EXPOSURE_EV, this);
        }
    }

    static final class CropRect {
        final int left, top, right, bottom;

        CropRect(int left, int top, int right, int bottom) {
            this.left = left;
            this.top = top;
            this.right = right;
            this.bottom = bottom;
        }

        int width() { return right - left; }
        int height() { return bottom - top; }
    }

    static final class MeteringArea {
        final int left, top, right, bottom, weight;

        MeteringArea(int left, int top, int right, int bottom, int weight) {
            this.left = left;
            this.top = top;
            this.right = right;
            this.bottom = bottom;
            this.weight = weight;
        }

        int width() { return right - left; }
        int height() { return bottom - top; }
    }

    static final class PreviewGeometry {
        final int width, height;
        final float[] transform;

        PreviewGeometry(int width, int height, float[] transform) {
            this.width = width;
            this.height = height;
            this.transform = transform.clone();
        }
    }

    static final class AppliedState {
        final String lens;
        final float zoom;
        final float minZoom;
        final float maxZoom;
        final boolean useZoomRatio;
        final CropRect cropRegion;
        final boolean torchAvailable;
        final String requestedTorch;
        final String effectiveTorch;
        final String focusMode;
        final boolean autoFocus;
        final boolean continuousFocus;
        final boolean afRegionSupported;
        final MeteringArea focusRegion;
        final Boolean focusLockResult;
        final String exposureMode;
        final boolean exposureLockSupported;
        final boolean exposureLocked;
        final boolean exposureCompensationSupported;
        final int exposureIndex;
        final float effectiveExposureEV;

        AppliedState(
                String lens,
                float zoom,
                float minZoom,
                float maxZoom,
                boolean useZoomRatio,
                CropRect cropRegion,
                boolean torchAvailable,
                String requestedTorch,
                String effectiveTorch,
                String focusMode,
                boolean autoFocus,
                boolean continuousFocus,
                boolean afRegionSupported,
                MeteringArea focusRegion,
                Boolean focusLockResult,
                String exposureMode,
                boolean exposureLockSupported,
                boolean exposureLocked,
                boolean exposureCompensationSupported,
                int exposureIndex,
                float effectiveExposureEV) {
            this.lens = lens;
            this.zoom = zoom;
            this.minZoom = minZoom;
            this.maxZoom = maxZoom;
            this.useZoomRatio = useZoomRatio;
            this.cropRegion = cropRegion;
            this.torchAvailable = torchAvailable;
            this.requestedTorch = requestedTorch;
            this.effectiveTorch = effectiveTorch;
            this.focusMode = focusMode;
            this.autoFocus = autoFocus;
            this.continuousFocus = continuousFocus;
            this.afRegionSupported = afRegionSupported;
            this.focusRegion = focusRegion;
            this.focusLockResult = focusLockResult;
            this.exposureMode = exposureMode;
            this.exposureLockSupported = exposureLockSupported;
            this.exposureLocked = exposureLocked;
            this.exposureCompensationSupported = exposureCompensationSupported;
            this.exposureIndex = exposureIndex;
            this.effectiveExposureEV = effectiveExposureEV;
        }

        String zoomText() {
            return String.format(Locale.US, "Zoom %.1fx", zoom);
        }

        String torchText() {
            if (!torchAvailable) return "Torch unavailable";
            if ("on".equals(effectiveTorch)) return "Torch on";
            if ("auto".equals(effectiveTorch)) return "Torch auto";
            return "Torch off";
        }

        String focusText() {
            if ("locked".equals(focusMode) && autoFocus) {
                if (focusLockResult == null) return "Locking focus";
                return focusLockResult ? "Focus locked" : "Focus lock failed";
            }
            if ("point".equals(focusMode)) {
                return focusRegion != null ? "Focus point" : "Focus auto";
            }
            return autoFocus || continuousFocus ? "Focus auto" : "Fixed focus";
        }

        boolean oneShotFocus() {
            return autoFocus && ("locked".equals(focusMode) || focusRegion != null);
        }

        String exposureText() {
            String lock = exposureLocked ? " locked" : "";
            if (!exposureCompensationSupported) {
                return "EV unavailable" + lock;
            }
            return String.format(Locale.US, "EV %+.1f%s", effectiveExposureEV, lock);
        }

        String summary() {
            return zoomText() + " · " + torchText() + " · " + focusText() + " · " + exposureText();
        }
    }

    interface Hardware {
        boolean hasCameraHardware();
        boolean hasPermission();
        void requestPermission(Consumer<Boolean> done);
        boolean openCamera(String lens);
        void applyControls(AppliedState state, boolean triggerAf);
        void turnOffTorchAndClose();
    }

    interface ViewSink {
        void render(
                AppliedState state,
                Config config,
                String statusMessage,
                boolean showPermissionButton,
                boolean cameraOpen,
                Runnable onRequestPermission,
                Runnable onZoomOut,
                Runnable onZoomIn,
                Runnable onToggleTorch,
                Runnable onExposureDown,
                Runnable onExposureUp,
                Consumer<String> onAction);
    }

    private final Hardware hardware;
    private final ViewSink sink;

    private Config config;
    private Capabilities capabilities = Capabilities.unavailable();
    private PreviewGeometry previewGeometry;
    private Boolean focusLockResult;
    private float requestedZoom = MIN_ZOOM;
    private String requestedTorch = "off";
    private String requestedFocusMode = "continuous-auto";
    private boolean hasFocusPoint;
    private float focusX = 0.5f;
    private float focusY = 0.5f;
    private String requestedExposureMode = "auto";
    private float requestedExposureEV = 0f;

    private boolean active;
    private boolean attached = true;
    private boolean disposed;
    private boolean cameraOpen;
    private boolean cameraOpening;
    private String openLens = "";
    private boolean requestingPermission;
    private boolean permissionDenied;
    private String errorMessage = "";
    private Consumer<String> emit;
    private long actionGeneration;

    CameraControlState(Hardware hardware, ViewSink sink) {
        this.hardware = hardware;
        this.sink = sink;
    }

    static float clampFinite(float value, float min, float max, float fallback) {
        if (!Float.isFinite(value)) return fallback;
        if (value < min) return min;
        if (value > max) return max;
        return value;
    }

    static float clampZoom(float requested, Capabilities caps) {
        if (caps == null) return clampFinite(requested, MIN_ZOOM, MAX_ZOOM, MIN_ZOOM);
        float bounded = clampFinite(requested, MIN_ZOOM, MAX_ZOOM, MIN_ZOOM);
        float low = caps.effectiveMinZoom();
        float high = caps.effectiveMaxZoom();
        return clampFinite(bounded, low, high, low);
    }

    static CropRect computeCropRegion(CropRect sensor, float zoom) {
        if (sensor == null || sensor.width() <= 0 || sensor.height() <= 0) return null;
        float safeZoom = clampFinite(zoom, MIN_ZOOM, MAX_ZOOM, MIN_ZOOM);
        int width = Math.max(1, Math.round(sensor.width() / safeZoom));
        int height = Math.max(1, Math.round(sensor.height() / safeZoom));
        int left = sensor.left + (sensor.width() - width) / 2;
        int top = sensor.top + (sensor.height() - height) / 2;
        return new CropRect(left, top, left + width, top + height);
    }

    static MeteringArea computeMeteringArea(float x, float y, CropRect crop, PreviewGeometry preview) {
        if (crop == null || preview == null || !Float.isFinite(x) || !Float.isFinite(y)) return null;

        // TextureView fills its bounds. The producer matrix maps bottom-origin texture coordinates
        // into the sensor-oriented buffer and includes the camera's rotation and mirroring.
        float textureY = 1f - clampFinite(y, 0f, 1f, 0.5f);
        float textureX = clampFinite(x, 0f, 1f, 0.5f);
        float[] m = preview.transform;
        float sx = clampFinite(m[0] * textureX + m[4] * textureY + m[12], 0f, 1f, 0.5f);
        float sy = clampFinite(m[1] * textureX + m[5] * textureY + m[13], 0f, 1f, 0.5f);

        // Camera2 center-crops the sensor crop again to match the output stream's aspect ratio.
        float aspect = (float) preview.width / preview.height;
        int width = Math.max(1, Math.min(crop.width(), Math.round(crop.height() * aspect)));
        int height = Math.max(1, Math.min(crop.height(), Math.round(crop.width() / aspect)));
        int streamLeft = crop.left + (crop.width() - width) / 2;
        int streamTop = crop.top + (crop.height() - height) / 2;

        int side = Math.min(width, height);
        side = Math.min(side, Math.max(MIN_METERING_SIDE, Math.round(side * METERING_FRACTION)));
        int left = streamLeft + Math.max(0, Math.min(width - side, Math.round(sx * width) - side / 2));
        int top = streamTop + Math.max(0, Math.min(height - side, Math.round(sy * height) - side / 2));
        return new MeteringArea(left, top, left + side, top + side, METERING_WEIGHT_MAX);
    }

    static int computeExposureIndex(float requestedEV, Capabilities caps) {
        if (caps == null || !caps.supportsExposureCompensation()) return 0;
        float bounded = clampFinite(requestedEV, MIN_EXPOSURE_EV, MAX_EXPOSURE_EV, 0f);
        int index = Math.round(bounded / caps.aeStepEV);
        return Math.max(caps.minAeComp, Math.min(caps.maxAeComp, index));
    }

    static AppliedState resolve(
            String lens,
            float requestedZoom,
            String requestedTorch,
            String requestedFocusMode,
            boolean hasFocusPoint,
            float focusX,
            float focusY,
            String requestedExposureMode,
            float requestedExposureEV,
            Capabilities caps,
            PreviewGeometry preview,
            Boolean focusLockResult) {
        Capabilities effectiveCaps = caps == null ? Capabilities.unavailable() : caps;
        float clampedZoom = clampZoom(requestedZoom, effectiveCaps);
        CropRect crop = effectiveCaps.supportsZoomRatio
                ? null
                : computeCropRegion(effectiveCaps.sensor, clampedZoom);
        boolean torchAvailable = effectiveCaps.flashAvailable;
        String effectiveTorch = torchAvailable ? requestedTorch : "off";
        boolean afRegionSupported = effectiveCaps.supportsAfRegions();
        MeteringArea focusRegion = ("point".equals(requestedFocusMode) && hasFocusPoint && afRegionSupported)
                ? computeMeteringArea(focusX, focusY, crop == null ? effectiveCaps.sensor : crop, preview)
                : null;
        boolean aeCompSupported = effectiveCaps.supportsExposureCompensation();
        int aeIndex = computeExposureIndex(requestedExposureEV, effectiveCaps);
        float effectiveEV = aeCompSupported ? (aeIndex * effectiveCaps.aeStepEV) : 0f;
        boolean aeLockSupported = effectiveCaps.aeLockAvailable;
        boolean aeLocked = "locked".equals(requestedExposureMode) && aeLockSupported;
        return new AppliedState(
                lens,
                clampedZoom,
                effectiveCaps.effectiveMinZoom(),
                effectiveCaps.effectiveMaxZoom(),
                effectiveCaps.supportsZoomRatio,
                crop,
                torchAvailable,
                requestedTorch,
                effectiveTorch,
                requestedFocusMode,
                effectiveCaps.autoFocus,
                effectiveCaps.continuousFocus,
                afRegionSupported,
                focusRegion,
                focusLockResult,
                requestedExposureMode,
                aeLockSupported,
                aeLocked,
                aeCompSupported,
                aeIndex,
                effectiveEV);
    }

    AppliedState currentState() {
        String lens = config == null ? "back" : config.lens;
        return resolve(
                lens,
                requestedZoom,
                requestedTorch,
                requestedFocusMode,
                hasFocusPoint,
                focusX,
                focusY,
                requestedExposureMode,
                requestedExposureEV,
                capabilities,
                previewGeometry,
                focusLockResult);
    }

    void update(Config next, Consumer<String> nextEmit) {
        if (disposed || next == null) return;
        boolean lensChanged = config != null && !config.lens.equals(next.lens);
        boolean focusChanged = !requestedFocusMode.equals(next.focusMode)
                || hasFocusPoint != next.hasFocusPoint || focusX != next.focusX || focusY != next.focusY;
        boolean zoomChanged = requestedZoom != next.zoom;
        if (focusChanged) focusLockResult = null;
        config = next;
        emit = nextEmit;
        actionGeneration++;

        requestedZoom = next.zoom;
        requestedTorch = next.torch;
        requestedFocusMode = next.focusMode;
        hasFocusPoint = next.hasFocusPoint;
        focusX = next.focusX;
        focusY = next.focusY;
        requestedExposureMode = next.exposureMode;
        requestedExposureEV = next.exposureEV;
        errorMessage = "";

        if (lensChanged && (cameraOpen || cameraOpening)) {
            closeHardware();
        }
        if (active && attached) {
            if (cameraOpen && next.lens.equals(openLens)) {
                AppliedState applied = currentState();
                hardware.applyControls(applied, applied.focusRegion != null && (focusChanged || zoomChanged));
            } else {
                syncCamera();
            }
        }
        renderView();
    }

    void resume() {
        if (disposed || active) return;
        active = true;
        errorMessage = "";
        syncCamera();
        renderView();
    }

    void suspend() {
        if (!active) return;
        active = false;
        actionGeneration++;
        closeHardware();
        renderView();
    }

    void viewAttached() {
        if (disposed) return;
        attached = true;
        if (active) {
            syncCamera();
        }
        renderView();
    }

    void viewDetached() {
        attached = false;
        closeHardware();
        if (!disposed) {
            renderView();
        }
    }

    void onSurfaceAvailable() {
        if (disposed || !active || !attached) return;
        syncCamera();
        renderView();
    }

    void onSurfaceDestroyed() {
        closeHardware();
        if (!disposed) {
            renderView();
        }
    }

    void dispose() {
        if (disposed) return;
        disposed = true;
        active = false;
        attached = false;
        actionGeneration++;
        emit = null;
        closeHardware();
    }

    void onCameraOpened(String lens, Capabilities caps) {
        if (disposed || !active || !attached || !cameraOpening || !openLens.equals(lens)) return;
        capabilities = caps == null ? Capabilities.unavailable() : caps;
        cameraOpen = true;
        cameraOpening = false;
        openLens = lens;
        errorMessage = "";
        AppliedState applied = currentState();
        hardware.applyControls(applied, applied.focusRegion != null);
        renderView();
    }

    void onPreviewFrame(int width, int height, float[] transform) {
        float determinant = transform[0] * transform[5] - transform[1] * transform[4];
        if (!cameraOpen || width <= 0 || height <= 0 || !Float.isFinite(determinant) || determinant == 0f
                || (previewGeometry != null && previewGeometry.width == width
                && previewGeometry.height == height && Arrays.equals(previewGeometry.transform, transform))) return;
        previewGeometry = new PreviewGeometry(width, height, transform);
        if ("point".equals(requestedFocusMode) && hasFocusPoint) {
            hardware.applyControls(currentState(), true);
            renderView();
        }
    }

    void onFocusLockResult(boolean focused) {
        if (!cameraOpen || !"locked".equals(requestedFocusMode)) return;
        focusLockResult = focused;
        renderView();
    }

    void onCameraError(String message) {
        errorMessage = (message == null || message.isEmpty()) ? "Camera is unavailable." : message;
        closeHardware();
        if (!disposed) {
            renderView();
        }
    }

    void stepZoom(float delta) {
        if (!canInteract() || !config.allowZoom || !Float.isFinite(delta)) return;
        AppliedState before = currentState();
        float target = clampFinite(before.zoom + delta, MIN_ZOOM, MAX_ZOOM, before.zoom);
        requestedZoom = clampZoom(target, capabilities);
        if (cameraOpen) {
            AppliedState applied = currentState();
            hardware.applyControls(applied, applied.focusRegion != null && requestedZoom != before.zoom);
        }
        renderView();
    }

    void toggleTorch() {
        if (!canInteract() || !config.allowTorch) return;
        if (!capabilities.flashAvailable) {
            requestedTorch = "off";
            renderView();
            return;
        }
        requestedTorch = "on".equals(requestedTorch) ? "off" : "on";
        if (cameraOpen) {
            hardware.applyControls(currentState(), false);
        }
        renderView();
    }

    void tapFocus(float normalizedX, float normalizedY) {
        if (!canInteract() || !config.allowFocus) return;
        if (!Float.isFinite(normalizedX) || !Float.isFinite(normalizedY)) return;
        requestedFocusMode = "point";
        focusLockResult = null;
        hasFocusPoint = true;
        focusX = clampFinite(normalizedX, 0f, 1f, 0.5f);
        focusY = clampFinite(normalizedY, 0f, 1f, 0.5f);
        if (cameraOpen) {
            AppliedState applied = currentState();
            hardware.applyControls(applied, applied.focusRegion != null);
        }
        renderView();
    }

    void stepExposure(float deltaEV) {
        if (!canInteract() || !config.allowExposure || !Float.isFinite(deltaEV)) return;
        if (!capabilities.supportsExposureCompensation()) return;
        AppliedState before = currentState();
        float minHwEV = capabilities.minAeComp * capabilities.aeStepEV;
        float maxHwEV = capabilities.maxAeComp * capabilities.aeStepEV;
        float low = Math.max(MIN_EXPOSURE_EV, minHwEV);
        float high = Math.min(MAX_EXPOSURE_EV, maxHwEV);
        float next = clampFinite(before.effectiveExposureEV + deltaEV, low, high, before.effectiveExposureEV);
        requestedExposureEV = next;
        if (cameraOpen) {
            hardware.applyControls(currentState(), false);
        }
        renderView();
    }

    void requestPermission() {
        if (disposed || !active || !attached || requestingPermission || !hardware.hasCameraHardware()) return;
        if (hardware.hasPermission()) {
            permissionDenied = false;
            syncCamera();
            renderView();
            return;
        }
        requestingPermission = true;
        renderView();
        WeakReference<CameraControlState> ref = new WeakReference<>(this);
        hardware.requestPermission(granted -> {
            CameraControlState current = ref.get();
            if (current == null || current.disposed) return;
            current.requestingPermission = false;
            boolean ok = Boolean.TRUE.equals(granted);
            current.permissionDenied = !ok;
            if (ok && current.active && current.attached) {
                current.errorMessage = "";
                current.syncCamera();
            }
            current.renderView();
        });
    }

    private boolean canInteract() {
        return !disposed && active && attached && config != null;
    }

    private void syncCamera() {
        if (disposed || !active || !attached || config == null) return;
        if (!hardware.hasCameraHardware()) {
            closeHardware();
            return;
        }
        if (!hardware.hasPermission()) {
            closeHardware();
            return;
        }
        permissionDenied = false;
        if (cameraOpen && config.lens.equals(openLens)) return;
        if (cameraOpening && config.lens.equals(openLens)) return;
        if (cameraOpen || cameraOpening) {
            closeHardware();
        }
        if (hardware.openCamera(config.lens)) {
            cameraOpening = true;
            openLens = config.lens;
        }
    }

    private void closeHardware() {
        if (cameraOpen || cameraOpening || !openLens.isEmpty()) {
            hardware.turnOffTorchAndClose();
        }
        cameraOpen = false;
        cameraOpening = false;
        openLens = "";
        capabilities = Capabilities.unavailable();
        previewGeometry = null;
        focusLockResult = null;
    }

    private void renderView() {
        if (disposed || config == null) return;
        AppliedState state = currentState();
        String status = "";
        boolean showPermission = false;
        if (!hardware.hasCameraHardware()) {
            status = "Camera hardware is unavailable on this device.";
        } else if (!hardware.hasPermission()) {
            status = permissionDenied
                    ? "Camera access was denied. Grant permission to use the camera."
                    : "Camera access is required to preview and adjust controls.";
            showPermission = !requestingPermission;
        } else if (!errorMessage.isEmpty()) {
            status = errorMessage;
        }

        long gen = actionGeneration;
        Runnable request = showPermission ? this::requestPermission : null;
        Runnable zoomOut = (config.allowZoom && cameraOpen && capabilities.supportsZoomControl() && state.zoom > state.minZoom + 0.001f)
                ? () -> stepZoom(-ZOOM_STEP)
                : null;
        Runnable zoomIn = (config.allowZoom && cameraOpen && capabilities.supportsZoomControl() && state.zoom < state.maxZoom - 0.001f)
                ? () -> stepZoom(ZOOM_STEP)
                : null;
        Runnable toggleTorch = (config.allowTorch && cameraOpen && state.torchAvailable)
                ? this::toggleTorch
                : null;
        Runnable expDown = (config.allowExposure && cameraOpen && state.exposureCompensationSupported && state.exposureIndex > capabilities.effectiveMinAeComp())
                ? () -> stepExposure(-EXPOSURE_STEP_EV)
                : null;
        Runnable expUp = (config.allowExposure && cameraOpen && state.exposureCompensationSupported && state.exposureIndex < capabilities.effectiveMaxAeComp())
                ? () -> stepExposure(EXPOSURE_STEP_EV)
                : null;
        Consumer<String> onAction = id -> {
            if (!disposed && active && gen == actionGeneration && emit != null && id != null && !id.isEmpty()) {
                emit.accept("action." + id);
            }
        };

        sink.render(state, config, status, showPermission, cameraOpen, request, zoomOut, zoomIn, toggleTorch, expDown, expUp, onAction);
    }
}
