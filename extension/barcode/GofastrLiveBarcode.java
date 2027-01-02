package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.app.Application;
import android.graphics.Color;
import android.graphics.ImageFormat;
import android.hardware.Camera;
import android.os.Bundle;
import android.view.Gravity;
import android.view.Surface;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import barcodebind.Barcodebind;
import java.io.IOException;
import java.util.List;
import java.util.function.Consumer;
import org.json.JSONObject;

/** One foreground preview. Android callbacks and terminal settlement run on main. */
@SuppressWarnings("deprecation") // Camera provides a single preview surface and its NV21 frames on API 24+.
final class GofastrLiveBarcode implements Application.ActivityLifecycleCallbacks, SurfaceHolder.Callback {
    private static final String CAMERA_PERMISSION = Manifest.permission.CAMERA;
    private static final int MAX_PREVIEW_EDGE = 1280;
    private static final int FRAME_INTERVAL_MS = 100;

    private final ExtensionHost host;
    private final Activity activity;
    private final String title, scan;
    private final Consumer<JSONObject> result;
    private final Runnable nextFrame = this::requestFrame;
    private boolean resumed = true, waitingForPermission = true, finished;
    private AlertDialog dialog;
    private FrameLayout previewFrame;
    private SurfaceView preview;
    private Camera camera;
    private Camera.CameraInfo cameraInfo;
    private int width, height, orientation = -1;
    private byte[] lumaScratch;

    GofastrLiveBarcode(ExtensionHost host, String title, String scan, Consumer<JSONObject> result) {
        this.host = host;
        this.activity = host.activity();
        this.title = title;
        this.scan = scan;
        this.result = result;
    }

    static int cameraId() {
        try {
            int count = Camera.getNumberOfCameras();
            Camera.CameraInfo info = new Camera.CameraInfo();
            for (int id = 0; id < count; id++) {
                Camera.getCameraInfo(id, info);
                if (info.facing == Camera.CameraInfo.CAMERA_FACING_BACK) return id;
            }
            return count > 0 ? 0 : -1;
        } catch (RuntimeException unavailable) {
            return -1;
        }
    }

    void start() {
        activity.getApplication().registerActivityLifecycleCallbacks(this);
        try {
            host.requestExtensionPermissions(new String[]{CAMERA_PERMISSION}, grants ->
                permissionResult(Boolean.TRUE.equals(grants.get(CAMERA_PERMISSION))));
        } catch (SecurityException e) {
            finish(Services.outcome("denied", "Camera permission was denied."));
        } catch (RuntimeException e) {
            finish(Services.outcome("failed", "The camera permission request failed."));
        }
    }

    private void permissionResult(boolean granted) {
        if (finished) return;
        waitingForPermission = false;
        if (!granted) finish(Services.outcome("denied", "Camera permission was denied."));
        else showIfReady();
    }

    private void showIfReady() {
        if (finished || !resumed || waitingForPermission || dialog != null) return;
        try {
            showPreview();
        } catch (RuntimeException e) {
            failCamera();
        }
    }

    private void showPreview() {
        preview = new SurfaceView(activity);
        preview.getHolder().addCallback(this);
        previewFrame = new FrameLayout(activity);
        previewFrame.setBackgroundColor(Color.BLACK);
        previewFrame.addView(preview, new FrameLayout.LayoutParams(-1, -1, Gravity.CENTER));
        previewFrame.addOnLayoutChangeListener((view, l, t, r, b, ol, ot, or, ob) -> fitPreview());

        LinearLayout content = new LinearLayout(activity);
        content.setOrientation(LinearLayout.VERTICAL);
        content.addView(host.text("Point the camera at a barcode.", 16));
        int previewHeight = Math.min(host.dp(360), activity.getResources().getDisplayMetrics().heightPixels / 2);
        content.addView(previewFrame, new LinearLayout.LayoutParams(-1, previewHeight));

        dialog = new AlertDialog.Builder(activity).setTitle(title).setView(content)
            .setNegativeButton("Cancel", (d, which) -> cancel()).create();
        dialog.setOnDismissListener(d -> cancel());
        dialog.show();
    }

    @Override public void onActivityResumed(Activity current) {
        if (activity != current || finished) return;
        resumed = true;
        showIfReady();
    }

    @Override public void onActivityPaused(Activity current) {
        if (activity != current || finished) return;
        resumed = false;
        // The permission prompt can pause this activity before any preview exists.
        if (!waitingForPermission) cancel();
    }

    @Override public void onActivityStopped(Activity current) { if (activity == current) cancel(); }
    @Override public void onActivityDestroyed(Activity current) { if (activity == current) cancel(); }
    @Override public void onActivityCreated(Activity current, Bundle state) {}
    @Override public void onActivityStarted(Activity current) {}
    @Override public void onActivitySaveInstanceState(Activity current, Bundle state) {}

    @Override public void surfaceCreated(SurfaceHolder holder) {
        if (finished || !resumed || camera != null) return;
        int id = cameraId();
        if (id < 0) {
            finish(Services.outcome("unsupported", "Live scanning needs a camera."));
            return;
        }
        try {
            cameraInfo = new Camera.CameraInfo();
            Camera.getCameraInfo(id, cameraInfo);
            camera = Camera.open(id);
            camera.setErrorCallback((error, source) -> { if (camera == source) failCamera(); });
            Camera.Parameters parameters = camera.getParameters();
            Camera.Size size = previewSize(parameters.getSupportedPreviewSizes());
            if (size == null) throw new IOException("No bounded preview size");
            parameters.setPreviewSize(size.width, size.height);
            parameters.setPreviewFormat(ImageFormat.NV21);
            List<String> focus = parameters.getSupportedFocusModes();
            if (focus != null && focus.contains(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE)) {
                parameters.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE);
            }
            camera.setParameters(parameters);
            width = size.width;
            height = size.height;
            orientPreview();
            camera.setPreviewDisplay(holder);
            camera.startPreview();
            requestFrame();
        } catch (SecurityException e) {
            finish(Services.outcome("denied", "Camera permission was denied."));
        } catch (IOException | RuntimeException e) {
            failCamera();
        }
    }

    private static Camera.Size previewSize(List<Camera.Size> sizes) {
        Camera.Size best = null;
        if (sizes == null) return null;
        for (Camera.Size size : sizes) {
            if (size.width <= 0 || size.height <= 0 || Math.max(size.width, size.height) > MAX_PREVIEW_EDGE) continue;
            if (best == null || size.width * size.height > best.width * best.height) best = size;
        }
        return best;
    }

    @Override public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {
        if (camera == null) return;
        try {
            orientPreview();
        } catch (RuntimeException e) {
            failCamera();
        }
    }

    @Override public void surfaceDestroyed(SurfaceHolder holder) { cancel(); }

    private void orientPreview() {
        int degrees = 0;
        switch (activity.getWindowManager().getDefaultDisplay().getRotation()) {
            case Surface.ROTATION_90: degrees = 90; break;
            case Surface.ROTATION_180: degrees = 180; break;
            case Surface.ROTATION_270: degrees = 270; break;
        }
        int rotation = cameraInfo.facing == Camera.CameraInfo.CAMERA_FACING_FRONT
            ? (720 - cameraInfo.orientation - degrees) % 360
            : (360 + cameraInfo.orientation - degrees) % 360;
        if (orientation != rotation) {
            camera.setDisplayOrientation(rotation);
            orientation = rotation;
            fitPreview();
        }
    }

    private void fitPreview() {
        if (finished || width == 0) return;
        int frameWidth = previewFrame.getWidth(), frameHeight = previewFrame.getHeight();
        if (frameWidth == 0 || frameHeight == 0) return;
        boolean sideways = orientation % 180 != 0;
        int imageWidth = sideways ? height : width, imageHeight = sideways ? width : height;
        int fitWidth = Math.max(1, Math.min(frameWidth, frameHeight * imageWidth / imageHeight));
        int fitHeight = Math.max(1, Math.min(frameHeight, frameWidth * imageHeight / imageWidth));
        if (preview.getLayoutParams().width != fitWidth || preview.getLayoutParams().height != fitHeight) {
            preview.setLayoutParams(new FrameLayout.LayoutParams(fitWidth, fitHeight, Gravity.CENTER));
        }
    }

    private void requestFrame() {
        if (finished || !resumed || camera == null) return;
        try {
            camera.setOneShotPreviewCallback(this::decodeFrame);
        } catch (RuntimeException e) {
            failCamera();
        }
    }

    private void decodeFrame(byte[] frame, Camera source) {
        if (finished || source != camera) return;
        int frameWidth = width, frameHeight = height;
        int pixels = frameWidth * frameHeight;
        if (frame == null || frame.length < pixels) {
            failCamera();
            return;
        }
        // NV21 starts with a full-resolution luma plane. Rearm only after decoding returns,
        // so at most one worker uses lumaScratch at a time.
        if (lumaScratch == null || lumaScratch.length != pixels) {
            lumaScratch = new byte[pixels];
        }
        final byte[] luma = lumaScratch;
        host.execute(() -> {
            JSONObject outcome = null;
            try {
                System.arraycopy(frame, 0, luma, 0, pixels);
                String decoded = Barcodebind.decode(scan, luma, frameWidth, frameHeight);
                if (!decoded.isEmpty()) outcome = JSON.object("status", "completed", "scan", new JSONObject(decoded));
            } catch (Exception e) {
                outcome = Services.outcome("failed", "The camera frame could not be scanned.");
            }
            JSONObject decoded = outcome;
            host.post(() -> frameResult(decoded));
        });
    }

    private void frameResult(JSONObject outcome) {
        if (finished) return;
        if (outcome != null) finish(outcome);
        else host.postDelayed(nextFrame, FRAME_INTERVAL_MS);
    }

    private void failCamera() { finish(Services.outcome("failed", "The camera could not scan live.")); }
    private void cancel() { finish(Services.outcome("cancelled", "Scan cancelled.")); }

    private void finish(JSONObject outcome) {
        if (finished) return;
        finished = true;
        host.removeCallbacks(nextFrame);
        activity.getApplication().unregisterActivityLifecycleCallbacks(this);
        if (preview != null) preview.getHolder().removeCallback(this);
        closeCamera();
        if (dialog != null) dialog.dismiss();
        result.accept(outcome);
    }

    private void closeCamera() {
        Camera active = camera;
        camera = null;
        if (active == null) return;
        try {
            active.setErrorCallback(null);
            active.setPreviewCallback(null);
            active.stopPreview();
        } catch (RuntimeException ignored) {
            // The device may already have disconnected.
        }
        try {
            active.release();
        } catch (RuntimeException ignored) {
            // Still settle the task if camera teardown reports an error.
        }
    }
}
