package dev.gofastr.nativeui;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.graphics.Rect;
import android.graphics.SurfaceTexture;
import android.hardware.camera2.CameraAccessException;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureFailure;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.CaptureResult;
import android.hardware.camera2.TotalCaptureResult;
import android.hardware.camera2.params.MeteringRectangle;
import android.hardware.camera2.params.StreamConfigurationMap;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Range;
import android.util.Rational;
import android.util.Size;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.Surface;
import android.view.TextureView;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Compiled {@code gofastr.camera/v1} Android Camera2 component adapter
 * exposing bounded zoom, torch, focus, and exposure controls.
 *
 * <p>Supports API 24+ using {@code CONTROL_ZOOM_RATIO} on API 30+ with a
 * {@code SCALER_CROP_REGION} fallback on API 24-29. Never opens the camera or
 * requests permissions during capability discovery, and turns off the torch
 * and releases all Camera2 resources on view detach, suspend, or dispose.
 */
public final class GofastrCamera implements Extensions.ComponentFactory {
    private static final String CAPABILITY = "gofastr.camera/v1";

    public GofastrCamera() {}

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        boolean hasCamera = host.activity().getPackageManager().hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY);
        return Collections.singletonMap(CAPABILITY, hasCamera ? "available" : "unavailable");
    }

    @Override
    public List<String> operations(ExtensionHost host) {
        return Arrays.asList("zoom", "torch", "focus", "exposure");
    }

    @Override
    public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception {
        CameraView component = new CameraView(host);
        try {
            component.update(payload, emit);
            return component;
        } catch (JSONException | RuntimeException error) {
            component.dispose();
            throw error;
        }
    }

    /** Isolated API 30+ zoom ratio helpers so API 24-29 class verification stays clean. */
    private static final class Api30 {
        static Range<Float> zoomRatioRange(CameraCharacteristics characteristics) {
            return characteristics.get(CameraCharacteristics.CONTROL_ZOOM_RATIO_RANGE);
        }

        static void setZoomRatio(CaptureRequest.Builder builder, float zoom) {
            builder.set(CaptureRequest.CONTROL_ZOOM_RATIO, zoom);
        }
    }

    private static final class CameraView implements
            Extensions.Component,
            CameraControlState.Hardware,
            CameraControlState.ViewSink,
            TextureView.SurfaceTextureListener,
            View.OnAttachStateChangeListener {

        private final ExtensionHost host;
        private final LinearLayout root;
        private final FrameLayout previewFrame;
        private final TextureView textureView;
        private final TextView statusOverlay;
        private final Button permissionButton;
        private final TextView telemetry;
        private final LinearLayout controlsRow;
        private final LinearLayout actionsRow;
        private final Button zoomOutButton;
        private final Button zoomInButton;
        private final Button torchButton;
        private final Button exposureDownButton;
        private final Button exposureUpButton;
        private final CameraControlState state;

        // The main thread owns the requested run. The camera worker owns its resources.
        private volatile CameraRun currentRun;
        private volatile long openVersion;
        private CameraWorker worker;
        private SurfaceTexture surfaceTexture;
        private Size displayedPreviewSize;
        private final float[] textureTransform = new float[16];

        CameraView(ExtensionHost host) {
            this.host = host;
            this.state = new CameraControlState(this, this);
            Context context = host.activity();

            root = new LinearLayout(context);
            root.setOrientation(LinearLayout.VERTICAL);
            root.setPadding(0, host.dp(8), 0, host.dp(8));
            root.addOnAttachStateChangeListener(this);
            host.identifyView(root, "native.camera");

            previewFrame = new FrameLayout(context);
            previewFrame.setBackgroundColor(Color.BLACK);
            host.identifyView(previewFrame, "native.camera.preview");

            textureView = new TextureView(context);
            textureView.setSurfaceTextureListener(this);
            textureView.setContentDescription("Camera preview");
            textureView.setOnTouchListener((view, event) -> {
                if (event.getAction() == MotionEvent.ACTION_UP) {
                    int w = view.getWidth();
                    int h = view.getHeight();
                    if (w > 0 && h > 0) {
                        state.tapFocus(event.getX() / (float) w, event.getY() / (float) h);
                    }
                    view.performClick();
                    return true;
                }
                return event.getAction() == MotionEvent.ACTION_DOWN;
            });
            previewFrame.addView(textureView, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));

            LinearLayout overlayBox = new LinearLayout(context);
            overlayBox.setOrientation(LinearLayout.VERTICAL);
            overlayBox.setGravity(Gravity.CENTER);
            int pad = host.dp(16);
            overlayBox.setPadding(pad, pad, pad, pad);

            statusOverlay = new TextView(context);
            statusOverlay.setTextColor(Color.WHITE);
            statusOverlay.setBackgroundColor(0xB3000000);
            statusOverlay.setTextSize(14);
            statusOverlay.setGravity(Gravity.CENTER);
            statusOverlay.setPadding(host.dp(12), host.dp(8), host.dp(12), host.dp(8));
            statusOverlay.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            statusOverlay.setVisibility(View.GONE);
            host.identifyView(statusOverlay, "native.camera.overlay");
            overlayBox.addView(statusOverlay, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

            permissionButton = makeButton(context, "Enable camera", "Enable camera access", "native.camera.permission");
            permissionButton.setVisibility(View.GONE);
            LinearLayout.LayoutParams permParams = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            permParams.topMargin = host.dp(8);
            overlayBox.addView(permissionButton, permParams);

            previewFrame.addView(overlayBox, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            root.addView(previewFrame, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, host.dp(320)));

            telemetry = host.text("", 13);
            telemetry.setTextColor(host.muted());
            telemetry.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            host.identifyView(telemetry, "native.camera.status");
            root.addView(telemetry, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

            controlsRow = new LinearLayout(context);
            controlsRow.setOrientation(LinearLayout.HORIZONTAL);
            controlsRow.setGravity(Gravity.CENTER_VERTICAL);
            zoomOutButton = makeButton(context, "Zoom -", "Zoom out", "native.camera.zoom.out");
            zoomInButton = makeButton(context, "Zoom +", "Zoom in", "native.camera.zoom.in");
            torchButton = makeButton(context, "Torch", "Toggle torch", "native.camera.torch");
            exposureDownButton = makeButton(context, "EV -", "Decrease exposure", "native.camera.exposure.down");
            exposureUpButton = makeButton(context, "EV +", "Increase exposure", "native.camera.exposure.up");
            controlsRow.addView(zoomOutButton);
            controlsRow.addView(zoomInButton);
            controlsRow.addView(torchButton);
            controlsRow.addView(exposureDownButton);
            controlsRow.addView(exposureUpButton);
            root.addView(controlsRow, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

            actionsRow = new LinearLayout(context);
            actionsRow.setOrientation(LinearLayout.HORIZONTAL);
            actionsRow.setVisibility(View.GONE);
            root.addView(actionsRow, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }

        private Button makeButton(Context context, String text, String description, String id) {
            Button button = new Button(context);
            button.setText(text);
            button.setContentDescription(description);
            button.setAllCaps(false);
            button.setMinimumHeight(host.dp(48));
            host.identifyView(button, id);
            return button;
        }

        @Override
        public View view() {
            return root;
        }

        @Override
        public void update(JSONObject payload, Consumer<String> emit) throws JSONException {
            CameraControlState.Config cfg = parseConfig(payload);
            ViewGroup.LayoutParams params = previewFrame.getLayoutParams();
            int heightPx = host.dp(cfg.heightDp);
            if (params != null && params.height != heightPx) {
                params.height = heightPx;
                previewFrame.setLayoutParams(params);
            }
            textureView.setContentDescription(cfg.label);
            state.update(cfg, emit);
        }

        private static CameraControlState.Config parseConfig(JSONObject payload) throws JSONException {
            String lens = payload.optString("lens", "back");
            float zoom = (float) payload.getDouble("zoom");
            String torch = payload.optString("torch", "off");
            JSONObject focus = payload.getJSONObject("focus");
            String focusMode = focus.optString("mode", "continuous-auto");
            boolean hasPoint = focus.has("pointX") && !focus.isNull("pointX")
                    && focus.has("pointY") && !focus.isNull("pointY");
            float fx = hasPoint ? (float) focus.getDouble("pointX") : 0.5f;
            float fy = hasPoint ? (float) focus.getDouble("pointY") : 0.5f;
            JSONObject exposure = payload.getJSONObject("exposure");
            String exposureMode = exposure.optString("mode", "auto");
            float exposureEV = (float) exposure.getDouble("compensationEV");
            boolean allowZoom = payload.optBoolean("allowZoom", false);
            boolean allowTorch = payload.optBoolean("allowTorch", false);
            boolean allowFocus = payload.optBoolean("allowFocus", false);
            boolean allowExposure = payload.optBoolean("allowExposure", false);
            int heightDp = payload.optInt("heightDp", 320);
            String label = payload.isNull("label") ? "" : payload.optString("label", "");
            List<CameraControlState.ActionItem> actions = new ArrayList<>();
            JSONArray rawActions = payload.optJSONArray("actions");
            if (rawActions != null) {
                for (int i = 0; i < rawActions.length(); i++) {
                    JSONObject item = rawActions.getJSONObject(i);
                    actions.add(new CameraControlState.ActionItem(item.getString("id"), item.getString("label")));
                }
            }
            return new CameraControlState.Config(
                    lens, zoom, torch, focusMode, hasPoint, fx, fy,
                    exposureMode, exposureEV, allowZoom, allowTorch, allowFocus, allowExposure,
                    heightDp, label, actions);
        }

        @Override
        public void resume() {
            state.resume();
        }

        @Override
        public void suspend() {
            state.suspend();
        }

        @Override
        public void dispose() {
            root.removeOnAttachStateChangeListener(this);
            textureView.setSurfaceTextureListener(null);
            textureView.setOnTouchListener(null);
            clearButtonListeners();
            state.dispose();
        }

        private void clearButtonListeners() {
            permissionButton.setOnClickListener(null);
            zoomOutButton.setOnClickListener(null);
            zoomInButton.setOnClickListener(null);
            torchButton.setOnClickListener(null);
            exposureDownButton.setOnClickListener(null);
            exposureUpButton.setOnClickListener(null);
            for (int i = 0; i < actionsRow.getChildCount(); i++) {
                actionsRow.getChildAt(i).setOnClickListener(null);
            }
            actionsRow.removeAllViews();
        }

        // ---- View.OnAttachStateChangeListener ----

        @Override
        public void onViewAttachedToWindow(View v) {
            state.viewAttached();
        }

        @Override
        public void onViewDetachedFromWindow(View v) {
            state.viewDetached();
        }

        // ---- TextureView.SurfaceTextureListener ----

        @Override
        public void onSurfaceTextureAvailable(SurfaceTexture texture, int width, int height) {
            surfaceTexture = texture;
            state.onSurfaceAvailable();
        }

        @Override
        public void onSurfaceTextureSizeChanged(SurfaceTexture texture, int width, int height) {}

        @Override
        public boolean onSurfaceTextureDestroyed(SurfaceTexture texture) {
            if (surfaceTexture != texture) return true;
            surfaceTexture = null;
            state.onSurfaceDestroyed();
            return true;
        }

        @Override
        public void onSurfaceTextureUpdated(SurfaceTexture texture) {
            if (texture != surfaceTexture || displayedPreviewSize == null) return;
            texture.getTransformMatrix(textureTransform);
            state.onPreviewFrame(displayedPreviewSize.getWidth(), displayedPreviewSize.getHeight(), textureTransform);
        }

        // ---- CameraControlState.ViewSink ----

        @Override
        public void render(
                CameraControlState.AppliedState applied,
                CameraControlState.Config cfg,
                String statusMessage,
                boolean showPermissionButton,
                boolean isOpen,
                Runnable onRequestPermission,
                Runnable onZoomOut,
                Runnable onZoomIn,
                Runnable onToggleTorch,
                Runnable onExposureDown,
                Runnable onExposureUp,
                Consumer<String> onAction) {
            boolean hasStatus = statusMessage != null && !statusMessage.isEmpty();
            statusOverlay.setText(hasStatus ? statusMessage : "");
            statusOverlay.setVisibility(hasStatus ? View.VISIBLE : View.GONE);

            permissionButton.setVisibility(showPermissionButton && onRequestPermission != null ? View.VISIBLE : View.GONE);
            permissionButton.setOnClickListener(onRequestPermission == null ? null : v -> onRequestPermission.run());

            telemetry.setText(isOpen ? applied.summary() : cfg.label);

            boolean anyControl = cfg.allowZoom || cfg.allowTorch || cfg.allowExposure;
            controlsRow.setVisibility(anyControl ? View.VISIBLE : View.GONE);

            zoomOutButton.setVisibility(cfg.allowZoom ? View.VISIBLE : View.GONE);
            zoomOutButton.setEnabled(onZoomOut != null);
            zoomOutButton.setContentDescription("Zoom out, " + applied.zoomText());
            zoomOutButton.setOnClickListener(onZoomOut == null ? null : v -> onZoomOut.run());

            zoomInButton.setVisibility(cfg.allowZoom ? View.VISIBLE : View.GONE);
            zoomInButton.setEnabled(onZoomIn != null);
            zoomInButton.setContentDescription("Zoom in, " + applied.zoomText());
            zoomInButton.setOnClickListener(onZoomIn == null ? null : v -> onZoomIn.run());

            torchButton.setVisibility(cfg.allowTorch ? View.VISIBLE : View.GONE);
            torchButton.setText(applied.torchText());
            torchButton.setContentDescription(applied.torchText());
            torchButton.setEnabled(onToggleTorch != null);
            torchButton.setOnClickListener(onToggleTorch == null ? null : v -> onToggleTorch.run());

            exposureDownButton.setVisibility(cfg.allowExposure ? View.VISIBLE : View.GONE);
            exposureDownButton.setEnabled(onExposureDown != null);
            exposureDownButton.setContentDescription("Decrease exposure, " + applied.exposureText());
            exposureDownButton.setOnClickListener(onExposureDown == null ? null : v -> onExposureDown.run());

            exposureUpButton.setVisibility(cfg.allowExposure ? View.VISIBLE : View.GONE);
            exposureUpButton.setEnabled(onExposureUp != null);
            exposureUpButton.setContentDescription("Increase exposure, " + applied.exposureText());
            exposureUpButton.setOnClickListener(onExposureUp == null ? null : v -> onExposureUp.run());

            for (int i = 0; i < actionsRow.getChildCount(); i++) {
                actionsRow.getChildAt(i).setOnClickListener(null);
            }
            actionsRow.removeAllViews();
            if (cfg.actions.isEmpty()) {
                actionsRow.setVisibility(View.GONE);
            } else {
                actionsRow.setVisibility(View.VISIBLE);
                for (CameraControlState.ActionItem item : cfg.actions) {
                    Button actionButton = makeButton(host.activity(), item.label, item.label, "native.camera.action." + item.id);
                    actionButton.setOnClickListener(v -> onAction.accept(item.id));
                    actionsRow.addView(actionButton);
                }
            }
        }

        // ---- CameraControlState.Hardware ----

        @Override
        public boolean hasCameraHardware() {
            return host.activity().getPackageManager().hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY);
        }

        @Override
        public boolean hasPermission() {
            return Build.VERSION.SDK_INT < 23
                    || host.activity().checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED;
        }

        @Override
        public void requestPermission(Consumer<Boolean> done) {
            host.requestExtensionPermissions(new String[]{Manifest.permission.CAMERA}, grants -> {
                done.accept(Boolean.TRUE.equals(grants.get(Manifest.permission.CAMERA)));
            });
        }

        @Override
        public boolean openCamera(String lens) {
            if (!hasPermission() || surfaceTexture == null) return false;
            currentRun = new CameraRun(lens, surfaceTexture);
            openVersion++;
            if (worker == null) worker = new CameraWorker();
            worker.scheduleAdvance();
            return true;
        }

        @Override
        public void applyControls(CameraControlState.AppliedState applied, boolean triggerAf) {
            CameraRun run = currentRun;
            if (run != null) worker.applyControls(run, applied, triggerAf);
        }

        @Override
        public void turnOffTorchAndClose() {
            currentRun = null;
            displayedPreviewSize = null;
            if (worker != null) worker.scheduleAdvance();
        }

        private static final class CameraRun {
            final String lens;
            final SurfaceTexture texture;
            boolean openPending;
            CameraDevice device;
            CameraCaptureSession session;
            Surface surface;
            CaptureRequest.Builder activeFocusRequest;
            String activeFocusMode;
            volatile CameraCaptureSession.CaptureCallback focusLockCallback;
            boolean wantsFocusLock;
            volatile long focusLockVersion;

            CameraRun(String lens, SurfaceTexture texture) {
                this.lens = lens;
                this.texture = texture;
            }
        }

        private final class CameraWorker {
            private final HandlerThread thread = new HandlerThread("gofastr-camera");
            private final Handler handler;
            private CameraRun running;

            CameraWorker() {
                thread.start();
                handler = new Handler(thread.getLooper());
            }

            void scheduleAdvance() {
                handler.post(this::advance);
            }

            private void advance() {
                long version = openVersion;
                if (running != null) {
                    if (running == currentRun || running.openPending) return;
                    close(running);
                    running = null;
                }
                CameraRun next = currentRun;
                if (next != null) {
                    running = next;
                    open(next);
                } else {
                    host.post(() -> {
                        if (currentRun == null && openVersion == version && worker == this) {
                            worker = null;
                            thread.quitSafely();
                        }
                    });
                }
            }

            private void fail(CameraRun run, String message) {
                host.post(() -> {
                    if (currentRun == run) state.onCameraError(message);
                });
            }

            @SuppressWarnings("MissingPermission")
            private void open(CameraRun run) {
                if (!hasPermission()) {
                    fail(run, "Camera permission is required.");
                    return;
                }
                CameraManager manager = (CameraManager) host.activity().getSystemService(Context.CAMERA_SERVICE);
                if (manager == null) {
                    fail(run, "Camera service is unavailable.");
                    return;
                }
                try {
                    String cameraId = selectCameraId(manager, run.lens);
                    if (cameraId == null) {
                        fail(run, "No matching camera lens is available.");
                        return;
                    }
                    CameraCharacteristics characteristics = manager.getCameraCharacteristics(cameraId);
                    CameraControlState.Capabilities caps = readCapabilities(characteristics);
                    Size size = choosePreviewSize(characteristics);
                    if (currentRun != run) {
                        advance();
                        return;
                    }
                    // The handler must stay alive until Camera2 delivers a device or an error.
                    run.openPending = true;
                    manager.openCamera(cameraId, new CameraDevice.StateCallback() {
                        @Override
                        public void onOpened(CameraDevice device) {
                            run.openPending = false;
                            run.device = device;
                            if (currentRun == run) {
                                createPreviewSession(run, caps, size);
                            } else {
                                advance();
                            }
                        }

                        @Override
                        public void onDisconnected(CameraDevice device) {
                            openFailed(run, device, "Camera was disconnected.");
                        }

                        @Override
                        public void onError(CameraDevice device, int error) {
                            openFailed(run, device, "Camera reported error " + error + ".");
                        }
                    }, handler);
                } catch (CameraAccessException | SecurityException | IllegalStateException | IllegalArgumentException error) {
                    run.openPending = false;
                    fail(run, "Camera could not be opened.");
                }
            }

            private void openFailed(CameraRun run, CameraDevice device, String message) {
                run.openPending = false;
                // A disconnected device can arrive before onOpened.
                if (running == run) {
                    run.device = device;
                    close(run);
                } else {
                    device.close();
                }
                if (currentRun == run) {
                    fail(run, message);
                } else {
                    advance();
                }
            }

            @SuppressWarnings("deprecation")
            private void createPreviewSession(CameraRun run, CameraControlState.Capabilities caps, Size size) {
                try {
                    run.texture.setDefaultBufferSize(size.getWidth(), size.getHeight());
                    run.surface = new Surface(run.texture);
                    run.device.createCaptureSession(Collections.singletonList(run.surface),
                            new CameraCaptureSession.StateCallback() {
                        @Override
                        public void onConfigured(CameraCaptureSession session) {
                            if (currentRun != run || run.device == null) {
                                session.close();
                                return;
                            }
                            run.session = session;
                            host.post(() -> {
                                if (currentRun == run) {
                                    displayedPreviewSize = size;
                                    state.onCameraOpened(run.lens, caps);
                                }
                            });
                        }

                        @Override
                        public void onConfigureFailed(CameraCaptureSession session) {
                            session.close();
                            fail(run, "Camera preview configuration failed.");
                        }
                    }, handler);
                } catch (CameraAccessException | IllegalStateException | IllegalArgumentException error) {
                    fail(run, "Camera preview session could not start.");
                }
            }

            void applyControls(CameraRun run, CameraControlState.AppliedState applied, boolean triggerAf) {
                boolean wantsLock = applied.oneShotFocus() && "locked".equals(applied.focusMode);
                if (run.wantsFocusLock != wantsLock) {
                    run.wantsFocusLock = wantsLock;
                    run.focusLockVersion++;
                }
                long focusVersion = run.focusLockVersion;
                handler.post(() -> {
                    if (currentRun == run && run.session != null) {
                        applyControlsOnBackground(run, applied, triggerAf, focusVersion);
                    }
                });
            }

            private void applyControlsOnBackground(CameraRun run, CameraControlState.AppliedState applied,
                    boolean triggerAf, long focusVersion) {
                String focusMode = applied.oneShotFocus() ? applied.focusMode : null;
                boolean focusChanged = !Objects.equals(focusMode, run.activeFocusMode);
                boolean start = focusMode != null && (focusChanged || ("point".equals(focusMode) && triggerAf));
                FocusLockCallback focusLock = start && "locked".equals(focusMode)
                        ? new FocusLockCallback(run, focusVersion) : null;
                if (focusChanged || start) run.focusLockCallback = focusLock;
                try {
                    CaptureRequest.Builder request = buildRequest(run.device, run.surface, applied);
                    if (run.activeFocusRequest != null && (focusChanged || start)) {
                        run.activeFocusRequest.set(CaptureRequest.CONTROL_AF_TRIGGER,
                                CaptureRequest.CONTROL_AF_TRIGGER_CANCEL);
                        run.session.capture(run.activeFocusRequest.build(), null, handler);
                        run.activeFocusRequest = null;
                    }
                    if (focusChanged || start) run.activeFocusMode = null;
                    request.set(CaptureRequest.CONTROL_AF_TRIGGER, CaptureRequest.CONTROL_AF_TRIGGER_IDLE);
                    run.session.setRepeatingRequest(request.build(), run.focusLockCallback, handler);
                    if (start) {
                        request.set(CaptureRequest.CONTROL_AF_TRIGGER, CaptureRequest.CONTROL_AF_TRIGGER_START);
                        int sequenceId = run.session.capture(request.build(), focusLock, handler);
                        if (focusLock != null) focusLock.startSequenceId = sequenceId;
                        run.activeFocusMode = focusMode;
                        run.activeFocusRequest = request;
                    }
                } catch (CameraAccessException | IllegalStateException | IllegalArgumentException error) {
                    if (focusLock != null) {
                        // A control update in the same focus mode must not retry the failed lock.
                        run.activeFocusMode = focusMode;
                        focusLock.report(false);
                    }
                }
            }

            private final class FocusLockCallback extends CameraCaptureSession.CaptureCallback {
                private final CameraRun run;
                private final long focusVersion;
                private boolean reported;
                private long startFrame = Long.MAX_VALUE;
                private Integer startSequenceId;

                FocusLockCallback(CameraRun run, long focusVersion) {
                    this.run = run;
                    this.focusVersion = focusVersion;
                }

                @Override
                public void onCaptureStarted(CameraCaptureSession session, CaptureRequest request,
                        long timestamp, long frameNumber) {
                    if (isFocusStart(request)) startFrame = frameNumber;
                }

                @Override
                public void onCaptureCompleted(CameraCaptureSession session, CaptureRequest request,
                        TotalCaptureResult result) {
                    if (reported || result.getFrameNumber() < startFrame) return;
                    Integer af = result.get(CaptureResult.CONTROL_AF_STATE);
                    if (af == null || (af != CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED
                            && af != CaptureResult.CONTROL_AF_STATE_NOT_FOCUSED_LOCKED)) return;
                    report(af == CaptureResult.CONTROL_AF_STATE_FOCUSED_LOCKED);
                }

                @Override
                public void onCaptureFailed(CameraCaptureSession session, CaptureRequest request, CaptureFailure failure) {
                    if (isFocusStart(request)) report(false);
                }

                @Override
                public void onCaptureSequenceAborted(CameraCaptureSession session, int sequenceId) {
                    if (startSequenceId != null && startSequenceId == sequenceId) report(false);
                }

                private boolean isFocusStart(CaptureRequest request) {
                    return Integer.valueOf(CaptureRequest.CONTROL_AF_TRIGGER_START)
                            .equals(request.get(CaptureRequest.CONTROL_AF_TRIGGER));
                }

                private void report(boolean focused) {
                    if (reported || currentRun != run || run.focusLockCallback != this) return;
                    reported = true;
                    host.post(() -> {
                        if (currentRun == run && run.focusLockVersion == focusVersion && run.focusLockCallback == this) {
                            state.onFocusLockResult(focused);
                        }
                    });
                }
            }

            private void close(CameraRun run) {
                run.focusLockCallback = null;
                if (run.session != null) {
                    try {
                        CaptureRequest.Builder off = run.device.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
                        off.addTarget(run.surface);
                        off.set(CaptureRequest.FLASH_MODE, CaptureRequest.FLASH_MODE_OFF);
                        run.session.capture(off.build(), null, handler);
                    } catch (CameraAccessException | IllegalStateException | IllegalArgumentException ignored) {}
                    try { run.session.stopRepeating(); } catch (CameraAccessException | IllegalStateException ignored) {}
                    run.session.close();
                    run.session = null;
                }
                if (run.device != null) {
                    run.device.close();
                    run.device = null;
                }
                if (run.surface != null) {
                    run.surface.release();
                    run.surface = null;
                }
            }
        }

        private static CaptureRequest.Builder buildRequest(
                CameraDevice device,
                Surface surface,
                CameraControlState.AppliedState applied) throws CameraAccessException {
            CaptureRequest.Builder builder = device.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
            builder.addTarget(surface);
            builder.set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO);

            if (Build.VERSION.SDK_INT >= 30 && applied.useZoomRatio) {
                Api30.setZoomRatio(builder, applied.zoom);
            } else if (applied.cropRegion != null) {
                builder.set(CaptureRequest.SCALER_CROP_REGION, new Rect(
                        applied.cropRegion.left,
                        applied.cropRegion.top,
                        applied.cropRegion.right,
                        applied.cropRegion.bottom));
            }

            if (applied.torchAvailable && "on".equals(applied.effectiveTorch)) {
                builder.set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON);
                builder.set(CaptureRequest.FLASH_MODE, CaptureRequest.FLASH_MODE_TORCH);
            } else if (applied.torchAvailable && "auto".equals(applied.effectiveTorch) && !applied.exposureLocked) {
                builder.set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON_AUTO_FLASH);
                builder.set(CaptureRequest.FLASH_MODE, CaptureRequest.FLASH_MODE_OFF);
            } else {
                builder.set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON);
                builder.set(CaptureRequest.FLASH_MODE, CaptureRequest.FLASH_MODE_OFF);
            }

            int afMode = CaptureRequest.CONTROL_AF_MODE_OFF;
            if (applied.oneShotFocus() || (applied.autoFocus && !applied.continuousFocus)) {
                afMode = CaptureRequest.CONTROL_AF_MODE_AUTO;
            } else if (applied.continuousFocus) {
                afMode = CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE;
            }
            builder.set(CaptureRequest.CONTROL_AF_MODE, afMode);
            if (applied.focusRegion != null) {
                MeteringRectangle rect = new MeteringRectangle(
                        applied.focusRegion.left,
                        applied.focusRegion.top,
                        applied.focusRegion.width(),
                        applied.focusRegion.height(),
                        applied.focusRegion.weight);
                builder.set(CaptureRequest.CONTROL_AF_REGIONS, new MeteringRectangle[]{rect});
            }

            if (applied.exposureCompensationSupported) {
                builder.set(CaptureRequest.CONTROL_AE_EXPOSURE_COMPENSATION, applied.exposureIndex);
            }
            if (applied.exposureLockSupported) {
                builder.set(CaptureRequest.CONTROL_AE_LOCK, applied.exposureLocked);
            }
            return builder;
        }

        private static String selectCameraId(CameraManager manager, String lens) throws CameraAccessException {
            int requested = "front".equals(lens)
                    ? CameraCharacteristics.LENS_FACING_FRONT : CameraCharacteristics.LENS_FACING_BACK;
            for (String id : manager.getCameraIdList()) {
                Integer facing = manager.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING);
                if (facing != null && facing == requested) return id;
            }
            return null;
        }

        private static CameraControlState.Capabilities readCapabilities(CameraCharacteristics characteristics) {
            float minZoom = CameraControlState.MIN_ZOOM;
            float maxZoom = CameraControlState.MIN_ZOOM;
            boolean supportsZoomRatio = false;
            if (Build.VERSION.SDK_INT >= 30) {
                Range<Float> zoomRange = Api30.zoomRatioRange(characteristics);
                if (zoomRange != null) {
                    minZoom = zoomRange.getLower();
                    maxZoom = zoomRange.getUpper();
                    supportsZoomRatio = true;
                }
            }
            if (!supportsZoomRatio) {
                Float maxDigital = characteristics.get(CameraCharacteristics.SCALER_AVAILABLE_MAX_DIGITAL_ZOOM);
                minZoom = CameraControlState.MIN_ZOOM;
                maxZoom = maxDigital == null ? CameraControlState.MIN_ZOOM : Math.max(CameraControlState.MIN_ZOOM, maxDigital);
            }

            Boolean flash = characteristics.get(CameraCharacteristics.FLASH_INFO_AVAILABLE);
            boolean flashAvailable = Boolean.TRUE.equals(flash);

            Integer afRegions = characteristics.get(CameraCharacteristics.CONTROL_MAX_REGIONS_AF);
            int maxAfRegions = afRegions == null ? 0 : afRegions;

            Rect activeArray = characteristics.get(CameraCharacteristics.SENSOR_INFO_ACTIVE_ARRAY_SIZE);
            CameraControlState.CropRect sensor = activeArray == null ? null : new CameraControlState.CropRect(
                    activeArray.left, activeArray.top, activeArray.right, activeArray.bottom);
            boolean autoFocus = false;
            boolean continuousFocus = false;
            int[] afModes = characteristics.get(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES);
            if (afModes != null) {
                for (int mode : afModes) {
                    autoFocus |= mode == CaptureRequest.CONTROL_AF_MODE_AUTO;
                    continuousFocus |= mode == CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE;
                }
            }

            Range<Integer> aeRange = characteristics.get(CameraCharacteristics.CONTROL_AE_COMPENSATION_RANGE);
            int minAeComp = aeRange == null ? 0 : aeRange.getLower();
            int maxAeComp = aeRange == null ? 0 : aeRange.getUpper();

            Rational aeStep = characteristics.get(CameraCharacteristics.CONTROL_AE_COMPENSATION_STEP);
            float aeStepEV = (aeStep == null || aeStep.getDenominator() == 0) ? 0f : aeStep.floatValue();

            Boolean aeLock = characteristics.get(CameraCharacteristics.CONTROL_AE_LOCK_AVAILABLE);
            boolean aeLockAvailable = Boolean.TRUE.equals(aeLock);

            return new CameraControlState.Capabilities(
                    minZoom,
                    maxZoom,
                    supportsZoomRatio,
                    flashAvailable,
                    maxAfRegions,
                    sensor,
                    autoFocus,
                    continuousFocus,
                    minAeComp,
                    maxAeComp,
                    aeStepEV,
                    aeLockAvailable);
        }

        private static Size choosePreviewSize(CameraCharacteristics characteristics) {
            StreamConfigurationMap map = characteristics.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP);
            if (map == null) return new Size(1280, 720);
            Size[] sizes = map.getOutputSizes(SurfaceTexture.class);
            if (sizes == null || sizes.length == 0) return new Size(1280, 720);
            Size best = sizes[0];
            long bestScore = Long.MAX_VALUE;
            for (Size candidate : sizes) {
                if (candidate.getWidth() > 1920 || candidate.getHeight() > 1080) continue;
                long diff = Math.abs((long) candidate.getWidth() * candidate.getHeight() - 1280L * 720L);
                if (diff < bestScore) {
                    bestScore = diff;
                    best = candidate;
                }
            }
            return best;
        }
    }
}
