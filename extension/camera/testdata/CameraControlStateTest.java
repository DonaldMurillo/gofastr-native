package dev.gofastr.nativeui;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.function.Consumer;

public final class CameraControlStateTest {
    private static final class HardwareDouble implements CameraControlState.Hardware {
        boolean hasHardware = true;
        boolean permission = false;
        boolean surfaceReady = true;
        int openCalls;
        int closeCalls;
        int permissionRequests;
        int applyCalls;
        int afTriggerCalls;
        String lastOpenedLens;
        CameraControlState.AppliedState lastApplied;
        Consumer<Boolean> pendingPermissionCallback;

        @Override public boolean hasCameraHardware() { return hasHardware; }
        @Override public boolean hasPermission() { return permission; }

        @Override public void requestPermission(Consumer<Boolean> done) {
            permissionRequests++;
            pendingPermissionCallback = done;
        }

        @Override public boolean openCamera(String lens) {
            if (!surfaceReady || !permission) return false;
            openCalls++;
            lastOpenedLens = lens;
            return true;
        }

        @Override public void applyControls(CameraControlState.AppliedState state, boolean triggerAf) {
            applyCalls++;
            if (triggerAf) afTriggerCalls++;
            lastApplied = state;
        }

        @Override public void turnOffTorchAndClose() {
            closeCalls++;
        }

        void finishPermission(boolean granted) {
            permission = granted;
            Consumer<Boolean> cb = pendingPermissionCallback;
            pendingPermissionCallback = null;
            cb.accept(granted);
        }
    }

    private static final class ViewDouble implements CameraControlState.ViewSink {
        CameraControlState.AppliedState state;
        CameraControlState.Config config;
        String statusMessage;
        boolean showPermissionButton;
        boolean cameraOpen;
        Runnable onRequestPermission;
        Runnable onZoomOut;
        Runnable onZoomIn;
        Runnable onToggleTorch;
        Runnable onExposureDown;
        Runnable onExposureUp;
        Consumer<String> onAction;
        int renderCount;

        @Override
        public void render(
                CameraControlState.AppliedState state,
                CameraControlState.Config config,
                String statusMessage,
                boolean showPermissionButton,
                boolean cameraOpen,
                Runnable onRequestPermission,
                Runnable onZoomOut,
                Runnable onZoomIn,
                Runnable onToggleTorch,
                Runnable onExposureDown,
                Runnable onExposureUp,
                Consumer<String> onAction) {
            this.state = state;
            this.config = config;
            this.statusMessage = statusMessage;
            this.showPermissionButton = showPermissionButton;
            this.cameraOpen = cameraOpen;
            this.onRequestPermission = onRequestPermission;
            this.onZoomOut = onZoomOut;
            this.onZoomIn = onZoomIn;
            this.onToggleTorch = onToggleTorch;
            this.onExposureDown = onExposureDown;
            this.onExposureUp = onExposureUp;
            this.onAction = onAction;
            this.renderCount++;
        }
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static void approx(float actual, float expected, String message) {
        if (Math.abs(actual - expected) > 0.01f) {
            throw new AssertionError(message + " (got " + actual + ", want " + expected + ")");
        }
    }

    private static CameraControlState.Config defaultConfig(String lens) {
        return new CameraControlState.Config(
                lens, 1.0f, "off", "continuous-auto", false, 0.5f, 0.5f,
                "auto", 0.0f, true, true, true, true, 320, "Scanner preview",
                Collections.singletonList(new CameraControlState.ActionItem("library", "Library")));
    }

    private static void testZoomRatioAndCropRegion() {
        // API 30+ CONTROL_ZOOM_RATIO_RANGE [0.5, 5.0]: clamps Go's [1.0, 10.0] to [1.0, 5.0].
        CameraControlState.Capabilities api30 = new CameraControlState.Capabilities(
                0.5f, 5.0f, true, true, 1, 4000, 3000, 90, false, -12, 12, 1f / 3f, true);
        CameraControlState.AppliedState high = CameraControlState.resolve(
                "back", 8.0f, "off", "continuous-auto", false, 0.5f, 0.5f, "auto", 0f, api30);
        approx(high.zoom, 5.0f, "API 30+ zoom did not clamp to hardware max");
        check(high.useZoomRatio && high.cropRegion == null, "API 30+ should use zoom ratio without crop fallback");
        approx(high.minZoom, 1.0f, "effective min zoom should respect Go lower bound");
        approx(high.maxZoom, 5.0f, "effective max zoom should respect hardware upper bound");

        // API 24-29 SCALER_CROP_REGION fallback with max digital zoom 4.0 on 4000x3000 sensor.
        CameraControlState.Capabilities api24 = new CameraControlState.Capabilities(
                1.0f, 4.0f, false, true, 1, 4000, 3000, 90, false, -6, 6, 0.5f, true);
        CameraControlState.AppliedState zoomed = CameraControlState.resolve(
                "back", 2.0f, "off", "continuous-auto", false, 0.5f, 0.5f, "auto", 0f, api24);
        approx(zoomed.zoom, 2.0f, "API 24 zoom value");
        check(!zoomed.useZoomRatio && zoomed.cropRegion != null, "API 24 should compute SCALER_CROP_REGION");
        check(zoomed.cropRegion.left == 1000 && zoomed.cropRegion.top == 750
                        && zoomed.cropRegion.right == 3000 && zoomed.cropRegion.bottom == 2250,
                "2x crop region was not centered on 4000x3000 sensor");

        // Clamping beyond API 24 max digital zoom (requested 9x -> clamped 4x -> 1000x750 centered).
        CameraControlState.AppliedState clamped = CameraControlState.resolve(
                "back", 9.0f, "off", "continuous-auto", false, 0.5f, 0.5f, "auto", 0f, api24);
        approx(clamped.zoom, 4.0f, "API 24 zoom did not clamp to max digital zoom");
        check(clamped.cropRegion.width() == 1000 && clamped.cropRegion.height() == 750,
                "4x crop dimensions wrong: " + clamped.cropRegion.width() + "x" + clamped.cropRegion.height());
    }

    private static void testMeteringRectangleAndFallback() {
        // Back camera with 90-degree sensor orientation: center tap (0.5, 0.5) -> sensor center (2000, 1500).
        CameraControlState.Capabilities back90 = new CameraControlState.Capabilities(
                1.0f, 4.0f, true, true, 1, 4000, 3000, 90, false, -6, 6, 0.5f, true);
        CameraControlState.MeteringArea center = CameraControlState.computeMeteringArea(0.5f, 0.5f, back90);
        check(center != null, "center metering area missing");
        check(center.weight == CameraControlState.METERING_WEIGHT_MAX, "metering weight mismatch");
        check(center.width() == 450 && center.height() == 450, "metering box size wrong: " + center.width());
        check(center.left == 1775 && center.top == 1275, "center metering box misaligned");

        // Corner clamping stays inside active array bounds [0, 4000] x [0, 3000].
        CameraControlState.MeteringArea corner = CameraControlState.computeMeteringArea(0.0f, 0.0f, back90);
        check(corner != null && corner.left >= 0 && corner.top >= 0 && corner.right <= 4000 && corner.bottom <= 3000,
                "corner metering box escaped sensor bounds");

        // Front camera with 270-degree orientation mirrors horizontally before rotation.
        CameraControlState.Capabilities front270 = new CameraControlState.Capabilities(
                1.0f, 2.0f, true, false, 1, 2000, 1000, 270, true, -6, 6, 0.5f, false);
        CameraControlState.MeteringArea frontArea = CameraControlState.computeMeteringArea(0.0f, 0.0f, front270);
        check(frontArea != null && frontArea.left >= 0 && frontArea.right <= 2000
                        && frontArea.top >= 0 && frontArea.bottom <= 1000,
                "front metering box escaped bounds");
        // nx=0 -> mirrored nx=1; rot 270 -> sx = 1 - ny = 1.0, sy = nx = 1.0 -> bottom-right corner.
        check(frontArea.right == 2000 && frontArea.bottom == 1000,
                "front 270 mirrored rotation did not map to bottom-right");

        // Unsupported AF regions (maxAfRegions == 0) fall back cleanly without throwing.
        CameraControlState.Capabilities noAf = new CameraControlState.Capabilities(
                1.0f, 2.0f, true, true, 0, 4000, 3000, 90, false, -6, 6, 0.5f, true);
        CameraControlState.AppliedState fallback = CameraControlState.resolve(
                "back", 1.0f, "off", "point", true, 0.3f, 0.4f, "auto", 0f, noAf);
        check(!fallback.afRegionSupported && fallback.focusRegion == null,
                "AF region should be null when maxAfRegions == 0");
        check("Focus auto".equals(fallback.focusText()), "fallback focus text should degrade honestly");
    }

    private static void testExposureAndFlashHonesty() {
        // Step 1/3 EV, range [-6, +6] -> [-2.0 EV, +2.0 EV].
        CameraControlState.Capabilities caps = new CameraControlState.Capabilities(
                1.0f, 4.0f, true, false, 1, 4000, 3000, 90, true, -6, 6, 1f / 3f, false);
        CameraControlState.AppliedState clampedHigh = CameraControlState.resolve(
                "front", 1.0f, "on", "continuous-auto", false, 0.5f, 0.5f, "locked", 3.5f, caps);
        check(clampedHigh.exposureIndex == 6, "EV index did not clamp to +6: " + clampedHigh.exposureIndex);
        approx(clampedHigh.effectiveExposureEV, 2.0f, "effective EV mismatch");
        check(!clampedHigh.torchAvailable && "off".equals(clampedHigh.effectiveTorch),
                "front camera without flash must report torch unavailable and keep effective torch off");
        check(!clampedHigh.exposureLockSupported && !clampedHigh.exposureLocked,
                "AE lock must stay false when CONTROL_AE_LOCK_AVAILABLE is false");

        // Intermediate EV rounds cleanly to nearest step: -1.0 EV / (1/3) = -3.
        check(CameraControlState.computeExposureIndex(-1.0f, caps) == -3, "EV rounding failed");
        check(CameraControlState.computeExposureIndex(Float.NaN, caps) == 0, "NaN EV must safely return 0");
    }

    private static void testLifecyclePermissionAndTeardown() {
        HardwareDouble hw = new HardwareDouble();
        ViewDouble view = new ViewDouble();
        CameraControlState ctrl = new CameraControlState(hw, view);
        List<String> events = new ArrayList<>();

        // Update before resume never opens camera or requests permission.
        ctrl.update(defaultConfig("back"), events::add);
        check(hw.openCalls == 0 && hw.permissionRequests == 0, "update opened camera or prompted before resume");

        // Resume without permission renders non-crashing status + explicit enable button, never opens camera.
        ctrl.resume();
        check(hw.openCalls == 0 && hw.permissionRequests == 0, "resume auto-prompted or opened without permission");
        check(view.showPermissionButton && view.onRequestPermission != null && !view.statusMessage.isEmpty(),
                "missing permission should show clear status and permission button");

        // Denied permission keeps UI non-crashing and recoverable.
        view.onRequestPermission.run();
        check(hw.permissionRequests == 1 && !view.showPermissionButton, "in-flight permission should hide duplicate button");
        hw.finishPermission(false);
        check(hw.openCalls == 0 && view.showPermissionButton && view.statusMessage.contains("denied"),
                "denied permission did not render denial status");

        // Surface not ready yet when grant arrives: waits until onSurfaceAvailable fires.
        hw.surfaceReady = false;
        view.onRequestPermission.run();
        hw.finishPermission(true);
        check(hw.openCalls == 0, "camera opened before surface was available");

        hw.surfaceReady = true;
        ctrl.onSurfaceAvailable();
        check(hw.openCalls == 1 && "back".equals(hw.lastOpenedLens), "onSurfaceAvailable did not open back camera");

        // Camera opens with real back capabilities.
        CameraControlState.Capabilities backCaps = new CameraControlState.Capabilities(
                1.0f, 4.0f, true, true, 1, 4000, 3000, 90, false, -6, 6, 0.5f, true);
        ctrl.onCameraOpened("back", backCaps);
        check(view.cameraOpen && hw.applyCalls == 1, "camera open did not apply initial controls");
        check(view.onZoomOut == null && view.onZoomIn != null, "at min zoom, zoom-out should be disabled");
        check(view.onToggleTorch != null && view.onExposureDown != null && view.onExposureUp != null,
                "interactive controls should be enabled on capable back camera");

        // Interactive zoom, torch, tap-to-focus, exposure adjustments.
        view.onZoomIn.run();
        approx(hw.lastApplied.zoom, 1.5f, "zoom + did not step by 0.5x");
        check(view.onZoomOut != null, "zoom - should enable after zooming in");

        view.onToggleTorch.run();
        check("on".equals(hw.lastApplied.effectiveTorch), "torch toggle did not enable torch");

        ctrl.tapFocus(0.5f, 0.5f);
        check(hw.afTriggerCalls == 1 && hw.lastApplied.focusRegion != null, "tap-to-focus did not trigger AF metering");

        view.onExposureUp.run();
        check(hw.lastApplied.exposureIndex == 1 && Math.abs(hw.lastApplied.effectiveExposureEV - 0.5f) < 0.01f,
                "exposure + did not step EV");

        // Action emits opaque event key; stale emitter revoked after update.
        Consumer<String> firstAction = view.onAction;
        firstAction.accept("library");
        check(events.equals(List.of("action.library")), "action did not emit opaque key");

        // Switch lens to front: closes back camera (turning torch off) and opens front.
        int closesBeforeSwitch = hw.closeCalls;
        ctrl.update(defaultConfig("front"), key -> events.add("v2:" + key));
        check(hw.closeCalls == closesBeforeSwitch + 1, "lens switch did not close previous camera");
        check(hw.openCalls == 2 && "front".equals(hw.lastOpenedLens), "lens switch did not open front camera");

        // Stale action from before update must not emit.
        firstAction.accept("library");
        check(events.size() == 1, "stale action callback fired after update");

        // Front camera without flash disables torch cleanly.
        CameraControlState.Capabilities frontCaps = new CameraControlState.Capabilities(
                1.0f, 2.0f, true, false, 0, 2000, 1500, 270, true, -4, 4, 0.5f, false);
        ctrl.onCameraOpened("front", frontCaps);
        check(view.onToggleTorch == null && !view.state.torchAvailable, "front camera without flash should disable torch");

        // View detach immediately turns off torch and closes camera.
        int closesBeforeDetach = hw.closeCalls;
        ctrl.viewDetached();
        check(hw.closeCalls == closesBeforeDetach + 1 && !view.cameraOpen, "view detach did not release camera");

        // Re-attach while active re-opens camera.
        ctrl.viewAttached();
        check(hw.openCalls == 3, "view attach did not reopen active camera");
        ctrl.onCameraOpened("front", frontCaps);

        // Suspend immediately closes camera and revokes action callbacks.
        int closesBeforeSuspend = hw.closeCalls;
        Consumer<String> suspendedAction = view.onAction;
        ctrl.suspend();
        check(hw.closeCalls == closesBeforeSuspend + 1 && !view.cameraOpen, "suspend did not release camera");
        suspendedAction.accept("library");
        check(events.size() == 1, "suspended action callback fired");

        // Late onCameraOpened arriving while suspended is fenced and immediately closed.
        int closesBeforeLate = hw.closeCalls;
        ctrl.onCameraOpened("front", frontCaps);
        check(hw.closeCalls == closesBeforeLate + 1 && !view.cameraOpen, "late open while suspended leaked camera");

        // Resume, open, then dispose releases everything and ignores subsequent calls.
        ctrl.resume();
        ctrl.onCameraOpened("front", frontCaps);
        int closesBeforeDispose = hw.closeCalls;
        ctrl.dispose();
        ctrl.dispose();
        check(hw.closeCalls == closesBeforeDispose + 1, "dispose did not close camera exactly once");
        ctrl.resume();
        check(hw.openCalls == 4, "disposed component reopened on resume");

        // Missing hardware renders clear non-crashing status without permission button.
        HardwareDouble noCam = new HardwareDouble();
        noCam.hasHardware = false;
        ViewDouble noCamView = new ViewDouble();
        CameraControlState noCamCtrl = new CameraControlState(noCam, noCamView);
        noCamCtrl.update(defaultConfig("back"), key -> {});
        noCamCtrl.resume();
        check(!noCamView.showPermissionButton && noCamView.statusMessage.contains("unavailable") && noCam.openCalls == 0,
                "missing hardware should report unavailable without prompting or opening");
    }

    public static void main(String[] args) {
        testZoomRatioAndCropRegion();
        testMeteringRectangleAndFallback();
        testExposureAndFlashHonesty();
        testLifecyclePermissionAndTeardown();
        System.out.println("Camera control clamping, crop fallback, metering coordinates, EV steps, flash honesty, and teardown passed");
    }
}
