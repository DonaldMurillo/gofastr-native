package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.os.Build;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Queue;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;
import org.json.JSONObject;

public final class AndroidBackgroundLocationFixture {
    public static void main(String[] args) throws Exception {
        String scenario = args.length == 0 ? "all" : args[0];
        if ("all".equals(scenario) || "validation".equals(scenario)) validation();
        if ("all".equals(scenario) || "permissions".equals(scenario)) permissions();
        if ("all".equals(scenario) || "tracking".equals(scenario)) tracking();
        if ("all".equals(scenario) || "service".equals(scenario)) service();
        if ("all".equals(scenario) || "relay".equals(scenario)) relay();
    }

    private static void validation() {
        BackgroundLocation.validateRequest(JSON.object("operation", "authorize-background"));
        BackgroundLocation.validateRequest(JSON.object("operation", "authorize-background", "reason", "Record workout route."));
        BackgroundLocation.validateRequest(JSON.object("operation", "start-background", "intervalMillis", 5000));
        BackgroundLocation.validateRequest(JSON.object("operation", "start-background", "accuracy", "best",
                "intervalMillis", 3600000, "distanceFilterMeters", 50000.0, "reason", "Tracking route."));
        BackgroundLocation.validateRequest(JSON.object("operation", "stop-background"));

        List<JSONObject> invalid = Arrays.asList(
                JSON.object("operation", "observe-background"),
                JSON.object("operation", "authorize-background", "accuracy", "best"),
                JSON.object("operation", "authorize-background", "intervalMillis", 5000),
                JSON.object("operation", "authorize-background", "reason", "bad\nline"),
                JSON.object("operation", "authorize-background", "reason", "x".repeat(201)),
                JSON.object("operation", "start-background"),
                JSON.object("operation", "start-background", "intervalMillis", 4999),
                JSON.object("operation", "start-background", "intervalMillis", 3600001),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "accuracy", "ultra"),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "distanceFilterMeters", -1.0),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "distanceFilterMeters", 50000.1),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "distanceFilterMeters", Double.NaN),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "timeoutMillis", 1000),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "maxSamples", 5),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "durationMillis", 5000),
                JSON.object("operation", "start-background", "intervalMillis", 5000, "geofenceId", "home"),
                JSON.object("operation", "stop-background", "reason", "stop"),
                JSON.object("operation", "stop-background", "intervalMillis", 5000)
        );
        for (JSONObject bad : invalid) {
            boolean failed = false;
            try {
                BackgroundLocation.validateRequest(bad);
            } catch (IllegalArgumentException expected) {
                failed = true;
            }
            check(failed, "accepted invalid request: " + bad);
        }
        // DeviceLocation rejects intervalMillis on foreground operations.
        boolean rejectedInterval = false;
        try {
            DeviceLocation.validate(JSON.object("operation", "current", "intervalMillis", 5000));
        } catch (IllegalArgumentException expected) {
            rejectedInterval = true;
        }
        check(rejectedInterval, "DeviceLocation accepted intervalMillis");
    }

    private static void permissions() {
        BackgroundLocation.resetForTests(null);

        // API 26 (24-28): no separate ACCESS_BACKGROUND_LOCATION permission.
        Build.VERSION.SDK_INT = 26;
        GofastrActivity host26 = new GofastrActivity();
        host26.locationManager.gpsEnabled = true;
        host26.bgEnabled = false;
        host26.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        check("when_in_use".equals(BackgroundLocation.permission(host26, false)),
                "non-opt-in API 26 must report when_in_use");
        host26.bgEnabled = true;
        check("always".equals(BackgroundLocation.permission(host26, true)),
                "opt-in API 26 with foreground grant must report always");

        // API 26 authorize-background from not_determined prompts once for foreground and completes always.
        GofastrActivity fresh26 = new GofastrActivity();
        fresh26.bgEnabled = true;
        fresh26.locationManager.gpsEnabled = true;
        BackgroundLocation bg26 = new BackgroundLocation(fresh26);
        AtomicReference<JSONObject> out26 = new AtomicReference<>();
        bg26.perform(JSON.object("operation", "authorize-background"), true, true, out26::set);
        check(out26.get() == null && fresh26.permissionRequests.size() == 1, "API 26 should prompt once");
        check(fresh26.lastRequestCode == BackgroundLocation.FOREGROUND_PERMISSION_REQUEST, "expected foreground request code");
        for (String p : fresh26.permissionRequests.get(0)) {
            check(!BackgroundLocation.BACKGROUND_PERMISSION.equals(p), "API 26 must not request background permission");
        }
        fresh26.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        check(bg26.permissionsResult(BackgroundLocation.FOREGROUND_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_GRANTED}),
                "permissionsResult should handle foreground code");
        check(out26.get() != null && "completed".equals(out26.get().optString("status")), "API 26 authorize should complete");
        check("always".equals(out26.get().optJSONObject("location").optString("permission")), "API 26 should report always");

        // API 34 (30+): two-step prompt, NEVER combining foreground + background in one requestPermissions call.
        Build.VERSION.SDK_INT = 34;
        GofastrActivity host34 = new GofastrActivity();
        host34.bgEnabled = true;
        host34.locationManager.locationEnabled = true;
        host34.locationManager.gpsEnabled = true;
        BackgroundLocation bg34 = new BackgroundLocation(host34);

        // Not admitted / not foreground -> cancelled.
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bg34.perform(JSON.object("operation", "authorize-background"), true, false, out::set);
        check("cancelled".equals(out.get().optString("status")), "unadmitted must cancel");

        // Disabled build -> unsupported.
        out.set(null);
        bg34.perform(JSON.object("operation", "authorize-background"), false, true, out::set);
        check("unsupported".equals(out.get().optString("status")), "disabled build must report unsupported");

        // Services off -> unsupported.
        host34.locationManager.locationEnabled = false;
        out.set(null);
        bg34.perform(JSON.object("operation", "authorize-background"), true, true, out::set);
        check("unsupported".equals(out.get().optString("status")), "services off must report unsupported");
        host34.locationManager.locationEnabled = true;

        // Step 1: not_determined -> foreground-only prompt.
        out.set(null);
        bg34.perform(JSON.object("operation", "authorize-background"), true, true, out::set);
        check(out.get() == null && host34.permissionRequests.size() == 1, "step 1 should prompt foreground");
        List<String> step1 = Arrays.asList(host34.permissionRequests.get(0));
        check(step1.contains(Manifest.permission.ACCESS_FINE_LOCATION)
                && step1.contains(Manifest.permission.ACCESS_COARSE_LOCATION)
                && !step1.contains(BackgroundLocation.BACKGROUND_PERMISSION),
                "API 34 step 1 MUST NOT combine ACCESS_BACKGROUND_LOCATION with foreground permissions");

        // Activity pause while prompting must NOT cancel authorize-background.
        bg34.pause();
        check(out.get() == null, "pause during permission prompt must not cancel");

        // Grant foreground -> automatically moves to Step 2 (background-only prompt).
        host34.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        check("when_in_use".equals(BackgroundLocation.permission(host34, true)),
                "API 34 without background permission must report when_in_use");
        bg34.permissionsResult(BackgroundLocation.FOREGROUND_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_GRANTED});
        check(out.get() == null && host34.permissionRequests.size() == 2, "step 2 should prompt background");
        List<String> step2 = Arrays.asList(host34.permissionRequests.get(1));
        check(step2.equals(List.of(BackgroundLocation.BACKGROUND_PERMISSION))
                && host34.lastRequestCode == BackgroundLocation.BACKGROUND_PERMISSION_REQUEST,
                "API 34 step 2 must request ONLY ACCESS_BACKGROUND_LOCATION");

        // User declines background upgrade -> denied with permission="when_in_use".
        bg34.permissionsResult(BackgroundLocation.BACKGROUND_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_DENIED});
        check(out.get() != null
                && "denied".equals(out.get().optString("status"))
                && "when_in_use".equals(out.get().optString("permission"))
                && out.get().optJSONObject("location") == null,
                "declining background upgrade must settle denied with when_in_use");

        // Explicit retry grants background -> completed with permission="always".
        out.set(null);
        bg34.perform(JSON.object("operation", "authorize-background"), true, true, out::set);
        check(out.get() == null && host34.permissionRequests.size() == 3, "retry from when_in_use should prompt background");
        host34.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        bg34.permissionsResult(BackgroundLocation.BACKGROUND_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_GRANTED});
        check(out.get() != null
                && "completed".equals(out.get().optString("status"))
                && "always".equals(out.get().optJSONObject("location").optString("permission")),
                "granting background must complete with always");

        // Interrupted permission dialog (empty grants) cancels cleanly.
        GofastrActivity interrupted = new GofastrActivity();
        interrupted.bgEnabled = true;
        interrupted.locationManager.locationEnabled = true;
        BackgroundLocation bgInterrupted = new BackgroundLocation(interrupted);
        out.set(null);
        bgInterrupted.perform(JSON.object("operation", "authorize-background"), true, true, out::set);
        bgInterrupted.permissionsResult(BackgroundLocation.FOREGROUND_PERMISSION_REQUEST, new int[0]);
        check(out.get() != null && "cancelled".equals(out.get().optString("status")),
                "interrupted permission dialog must cancel");

        // API 34 external foreground grant (no "requested" pref) + user revokes location to
        // "Don't allow" during Step 2 Settings -> must settle "denied" without re-prompting foreground.
        GofastrActivity external34 = new GofastrActivity();
        external34.bgEnabled = true;
        external34.locationManager.locationEnabled = true;
        external34.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        BackgroundLocation bgExternal = new BackgroundLocation(external34);
        out.set(null);
        bgExternal.perform(JSON.object("operation", "authorize-background"), true, true, out::set);
        check(out.get() == null && external34.permissionRequests.size() == 1
                        && external34.lastRequestCode == BackgroundLocation.BACKGROUND_PERMISSION_REQUEST,
                "external foreground grant must go straight to Step 2 background prompt");
        // User revokes foreground permission during Step 2 Settings (even if prefs were never set or cleared).
        external34.revoke(Manifest.permission.ACCESS_FINE_LOCATION);
        external34.prefs.clear();
        bgExternal.permissionsResult(BackgroundLocation.BACKGROUND_PERMISSION_REQUEST,
                new int[]{PackageManager.PERMISSION_DENIED});
        check(out.get() != null
                        && "denied".equals(out.get().optString("status"))
                        && "denied".equals(out.get().optString("permission"))
                        && external34.permissionRequests.size() == 1,
                "revoking foreground permission during Step 2 must settle denied without re-prompting: " + out.get());
    }

    private static void tracking() {
        Build.VERSION.SDK_INT = 34;
        FakeServiceController controller = new FakeServiceController();
        BackgroundLocation.resetForTests(controller);

        GofastrActivity host = new GofastrActivity();
        host.bgEnabled = true;
        host.locationManager.locationEnabled = true;
        host.locationManager.gpsEnabled = true;
        host.locationManager.networkEnabled = true;
        BackgroundLocation bg = new BackgroundLocation(host);
        DeviceLocation fg = new DeviceLocation(host);

        // start-background denied when only when_in_use is held.
        host.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        AtomicReference<JSONObject> out = new AtomicReference<>();
        bg.perform(JSON.object("operation", "start-background", "intervalMillis", 10000), true, true, out::set);
        check("denied".equals(out.get().optString("status")) && "when_in_use".equals(out.get().optString("permission")),
                "start-background without always must settle denied");
        check(controller.starts == 0 && host.locationManager.activeListener == null, "must not start service or listener");

        // A fresh install requests notification permission before starting tracking.
        host.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        JSONObject start = JSON.object("operation", "start-background", "intervalMillis", 10000);
        out.set(null);
        bg.perform(start, true, true, out::set);
        bg.pause();
        check(out.get() == null && controller.starts == 0 && host.locationManager.activeListener == null,
                "tracking must wait for the notification permission result");
        check(host.lastRequestCode == BackgroundLocation.NOTIFICATION_PERMISSION_REQUEST
                        && Arrays.asList(host.permissionRequests.get(0)).equals(List.of(Manifest.permission.POST_NOTIFICATIONS)),
                "start must request only notification permission after background location is granted");
        bg.permissionsResult(BackgroundLocation.NOTIFICATION_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_DENIED});
        check("denied".equals(out.get().optString("status")) && "always".equals(out.get().optString("permission"))
                        && controller.starts == 0 && !BackgroundLocation.isActive(),
                "notification refusal must preserve the location grant and leave tracking inactive");

        out.set(null);
        bg.perform(start, true, true, out::set);
        host.grant(Manifest.permission.POST_NOTIFICATIONS);
        bg.permissionsResult(BackgroundLocation.NOTIFICATION_PERMISSION_REQUEST, new int[]{PackageManager.PERMISSION_GRANTED});
        check("completed".equals(out.get().optString("status")) && BackgroundLocation.isActive(),
                "granting notification permission must allow tracking");
        host.notificationManager.enabled = false;
        int priorStarts = controller.starts;
        out.set(null);
        bg.perform(start, true, true, out::set);
        check("denied".equals(out.get().optString("status")) && !BackgroundLocation.isActive()
                        && controller.starts == priorStarts && host.locationManager.activeListener == null,
                "disabling notifications must stop tracking and reject a new start");
        host.notificationManager.enabled = true;
        host.notificationManager.channel = new android.app.NotificationChannel(
                "gofastr-background-location", "Background location", NotificationManager.IMPORTANCE_NONE);
        out.set(null);
        bg.perform(start, true, true, out::set);
        check("denied".equals(out.get().optString("status")) && controller.starts == priorStarts,
                "a blocked notification channel must prevent foreground service launch");
        host.notificationManager.channel = null;

        // If service promotion fails, no listener is registered.
        controller.nextStartSucceeds = false;
        out.set(null);
        bg.perform(JSON.object("operation", "start-background", "intervalMillis", 10000, "reason", "Recording route."),
                true, true, out::set);
        check("failed".equals(out.get().optString("status")) && !BackgroundLocation.isActive()
                && host.locationManager.activeListener == null,
                "failed service promotion must fail cleanly without leaking listener");

        // If requestLocationUpdates throws SecurityException, service is stopped cleanly.
        controller.nextStartSucceeds = true;
        host.locationManager.throwSecurityOnRequest = true;
        out.set(null);
        bg.perform(JSON.object("operation", "start-background", "intervalMillis", 10000), true, true, out::set);
        check("denied".equals(out.get().optString("status")) && !BackgroundLocation.isActive() && controller.stops >= 1,
                "SecurityException on requestLocationUpdates must stop service");
        host.locationManager.throwSecurityOnRequest = false;

        // Successful start-background registers updates and reports backgroundActive=true.
        out.set(null);
        bg.perform(JSON.object("operation", "start-background", "accuracy", "best",
                "intervalMillis", 15000, "distanceFilterMeters", 25.0, "reason", "Recording route."),
                true, true, out::set);
        check(out.get() != null && "completed".equals(out.get().optString("status")), "start-background should complete");
        JSONObject loc = out.get().optJSONObject("location");
        check(loc != null && "always".equals(loc.optString("permission"))
                && loc.optBoolean("servicesEnabled", false)
                && loc.optBoolean("precise", false)
                && loc.optBoolean("backgroundActive", false),
                "start-background result must confirm always + backgroundActive=true");
        check(LocationManager.GPS_PROVIDER.equals(host.locationManager.lastProvider)
                && host.locationManager.lastMinTime == 15000L
                && host.locationManager.lastMinDistance == 25.0f
                && "Recording route.".equals(controller.lastReason),
                "provider/interval/distance/reason mismatch");

        // DeviceLocation status reflects backgroundActive=true on opted-in build.
        AtomicReference<JSONObject> statusOut = new AtomicReference<>();
        fg.perform(JSON.object("operation", "status"), statusOut::set);
        check(statusOut.get() != null && statusOut.get().optJSONObject("location").optBoolean("backgroundActive", false),
                "DeviceLocation status should reflect backgroundActive=true");

        // Activity dispose does NOT stop active background tracking.
        bg.dispose();
        check(BackgroundLocation.isActive() && host.locationManager.activeListener != null,
                "Activity dispose must keep active background tracking running");

        // Invalid fixes are skipped; valid fixes buffer up to MAX_BUFFERED_FIXES (64), dropping oldest.
        Location badLat = new Location(95.0, 0.0, 5.0f, 100L);
        Location noAcc = new Location(37.0, -122.0, 5.0f, 100L);
        noAcc.hasAccuracy = false;
        host.locationManager.activeListener.onLocationChanged(badLat);
        host.locationManager.activeListener.onLocationChanged(noAcc);
        check(BackgroundLocation.bufferedCount() == 0, "invalid fixes must be skipped");

        for (int i = 1; i <= BackgroundLocation.MAX_BUFFERED_FIXES + 6; i++) {
            host.locationManager.activeListener.onLocationChanged(new Location(37.0, -122.0, 5.0f, i * 1000L));
        }
        check(BackgroundLocation.bufferedCount() == BackgroundLocation.MAX_BUFFERED_FIXES,
                "ring buffer must cap at 64");
        check(BackgroundLocation.peekBufferedFix().optLong("timestampMillis") == 7000L,
                "ring buffer must drop oldest fixes on overflow");

        // Runtime permission revocation tears down updates and stops service cleanly.
        int stopsBefore = controller.stops;
        host.revoke(BackgroundLocation.BACKGROUND_PERMISSION);
        host.locationManager.activeListener.onLocationChanged(new Location(37.1, -122.1, 5.0f, 999000L));
        check(!BackgroundLocation.isActive() && host.locationManager.activeListener == null && controller.stops == stopsBefore + 1,
                "permission revocation must stop listener and foreground service");

        // Re-grant, start again, then test fatal provider disable teardown.
        host.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        host.locationManager.networkEnabled = false;
        out.set(null);
        bg.perform(JSON.object("operation", "start-background", "accuracy", "best", "intervalMillis", 5000), true, true, out::set);
        check("completed".equals(out.get().optString("status")) && BackgroundLocation.isActive(), "restart failed");
        host.locationManager.gpsEnabled = false;
        stopsBefore = controller.stops;
        host.locationManager.activeListener.onProviderDisabled(LocationManager.GPS_PROVIDER);
        check(!BackgroundLocation.isActive() && host.locationManager.activeListener == null && controller.stops == stopsBefore + 1,
                "fatal provider disable must tear down tracking and stop service");

        // Re-enable GPS, start again, then stop-background cleanly tears down.
        host.locationManager.gpsEnabled = true;
        out.set(null);
        bg.perform(JSON.object("operation", "start-background", "accuracy", "best", "intervalMillis", 5000), true, true, out::set);
        check("completed".equals(out.get().optString("status")) && BackgroundLocation.isActive(), "second restart failed");
        stopsBefore = controller.stops;
        out.set(null);
        bg.perform(JSON.object("operation", "stop-background"), true, true, out::set);
        check("completed".equals(out.get().optString("status"))
                && !BackgroundLocation.isActive()
                && host.locationManager.activeListener == null
                && controller.stops == stopsBefore + 1
                && !out.get().optJSONObject("location").optBoolean("backgroundActive", false),
                "stop-background must tear down listener, stop service, and report inactive");

        // Blocking #2: trackingManager MUST come from appContext (not Activity-scoped host.manager),
        // and null appManager must fail cleanly before starting the foreground service.
        Context distinctAppCtx = new Context();
        distinctAppCtx.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        distinctAppCtx.grant(Manifest.permission.POST_NOTIFICATIONS);
        distinctAppCtx.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        distinctAppCtx.locationManager.locationEnabled = true;
        distinctAppCtx.locationManager.gpsEnabled = true;
        GofastrActivity activityWithApp = new GofastrActivity();
        activityWithApp.bgEnabled = true;
        activityWithApp.applicationContext = distinctAppCtx;
        activityWithApp.grant(Manifest.permission.ACCESS_FINE_LOCATION);
        activityWithApp.grant(Manifest.permission.POST_NOTIFICATIONS);
        activityWithApp.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        activityWithApp.locationManager.locationEnabled = true;
        activityWithApp.locationManager.gpsEnabled = true;
        BackgroundLocation bgDistinct = new BackgroundLocation(activityWithApp);

        int startsBefore = controller.starts;
        distinctAppCtx.nullLocationManager = true;
        out.set(null);
        bgDistinct.perform(JSON.object("operation", "start-background", "intervalMillis", 5000), true, true, out::set);
        check("failed".equals(out.get().optString("status")) && controller.starts == startsBefore
                        && !BackgroundLocation.isActive(),
                "null appContext LocationManager must fail before starting foreground service");
        distinctAppCtx.nullLocationManager = false;

        out.set(null);
        bgDistinct.perform(JSON.object("operation", "start-background", "accuracy", "best", "intervalMillis", 5000),
                true, true, out::set);
        check("completed".equals(out.get().optString("status")) && BackgroundLocation.isActive(),
                "start-background with distinct appContext failed");
        check(distinctAppCtx.locationManager.activeListener != null
                        && activityWithApp.locationManager.activeListener == null,
                "trackingManager must be obtained from appContext, not the Activity instance");

        // DeviceLocation status after background permission revocation must not emit backgroundActive=true
        // and must tear down stale tracking.
        activityWithApp.revoke(BackgroundLocation.BACKGROUND_PERMISSION);
        distinctAppCtx.revoke(BackgroundLocation.BACKGROUND_PERMISSION);
        DeviceLocation fgDistinct = new DeviceLocation(activityWithApp);
        statusOut.set(null);
        fgDistinct.perform(JSON.object("operation", "status"), statusOut::set);
        check("completed".equals(statusOut.get().optString("status"))
                        && "when_in_use".equals(statusOut.get().optJSONObject("location").optString("permission"))
                        && !statusOut.get().optJSONObject("location").optBoolean("backgroundActive", false)
                        && !BackgroundLocation.isActive(),
                "status after background permission revocation must not report backgroundActive=true");

        // Blocking #1: start-background must fail cleanly without starting BackgroundLocationService
        // when MediaPlaybackService is active or pending.
        activityWithApp.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        distinctAppCtx.grant(BackgroundLocation.BACKGROUND_PERMISSION);
        MediaPlaybackService.activeOrPending = true;
        startsBefore = controller.starts;
        out.set(null);
        bgDistinct.perform(JSON.object("operation", "start-background", "intervalMillis", 5000), true, true, out::set);
        check("failed".equals(out.get().optString("status"))
                        && out.get().optString("message").contains("background audio")
                        && controller.starts == startsBefore
                        && !BackgroundLocation.isActive()
                        && distinctAppCtx.locationManager.activeListener == null,
                "start-background must reject cleanly while MediaPlaybackService is active/pending: " + out.get());
        MediaPlaybackService.activeOrPending = false;
        out.set(null);
        bgDistinct.perform(JSON.object("operation", "start-background", "intervalMillis", 5000), true, true, out::set);
        check("completed".equals(out.get().optString("status")) && BackgroundLocation.isActive(),
                "start-background must succeed after MediaPlaybackService stops");
        BackgroundLocation.stopTracking();
    }

    private static void service() {
        BackgroundLocation.resetForTests(null);

        // API 34: startForegroundService + NotificationChannel + FOREGROUND_SERVICE_TYPE_LOCATION.
        Build.VERSION.SDK_INT = 34;
        GofastrActivity ctx34 = new GofastrActivity();
        BackgroundLocationService svc34 = new BackgroundLocationService();
        svc34.attachContext(ctx34);
        AtomicInteger destroyed = new AtomicInteger();
        BackgroundLocationService.setDestroyHook(destroyed::incrementAndGet);
        AtomicReference<Boolean> promoted = new AtomicReference<>();
        BackgroundLocationService.startOrUpdate(ctx34, "Route recording", promoted::set);
        check(ctx34.foregroundServiceIntents.size() == 1 && ctx34.serviceIntents.isEmpty(),
                "API 34 must use startForegroundService");
        svc34.onStartCommand(ctx34.foregroundServiceIntents.get(0), 0, 1);
        check(Boolean.TRUE.equals(promoted.get()) && BackgroundLocationService.isRunning(),
                "API 34 service must promote to foreground");
        check(svc34.lastForegroundType == ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION,
                "API 34 must pass FOREGROUND_SERVICE_TYPE_LOCATION");
        check(ctx34.notificationManager.channels.contains("gofastr-background-location"),
                "API 34 must create notification channel");
        check(svc34.lastNotification != null && svc34.lastNotification.ongoing
                && "Route recording".equals(svc34.lastNotification.text),
                "notification must be ongoing with rationale text");
        // System-initiated onDestroy invokes destroyHook.
        svc34.onDestroy();
        check(destroyed.get() == 1 && !BackgroundLocationService.isRunning() && svc34.stopForegroundCalls >= 1,
                "onDestroy must invoke destroyHook and clear notification");

        // API 24: uses startService and 2-arg startForeground.
        Build.VERSION.SDK_INT = 24;
        GofastrActivity ctx24 = new GofastrActivity();
        BackgroundLocationService svc24 = new BackgroundLocationService();
        svc24.attachContext(ctx24);
        promoted.set(null);
        BackgroundLocationService.startOrUpdate(ctx24, "", promoted::set);
        check(ctx24.serviceIntents.size() == 1 && ctx24.foregroundServiceIntents.isEmpty(),
                "API 24 must use startService");
        svc24.onStartCommand(ctx24.serviceIntents.get(0), 0, 1);
        check(Boolean.TRUE.equals(promoted.get()) && svc24.lastForegroundType == 0,
                "API 24 must use 2-arg startForeground");
        BackgroundLocationService.stop();
        check(!BackgroundLocationService.isRunning() && svc24.stopSelfCalls >= 1,
                "stop() must stop service");

        // Stop before onStartCommand race: promotes briefly and immediately stops cleanly.
        Build.VERSION.SDK_INT = 34;
        GofastrActivity ctxRace = new GofastrActivity();
        BackgroundLocationService svcRace = new BackgroundLocationService();
        svcRace.attachContext(ctxRace);
        promoted.set(null);
        BackgroundLocationService.startOrUpdate(ctxRace, "Brief", promoted::set);
        BackgroundLocationService.stop();
        check(Boolean.FALSE.equals(promoted.get()), "stop before start must settle false");
        svcRace.onStartCommand(ctxRace.foregroundServiceIntents.get(0), 0, 7);
        check(!BackgroundLocationService.isRunning() && svcRace.stopSelfCalls >= 1 && svcRace.stopForegroundCalls >= 1,
                "cancelled start must enter and exit foreground cleanly");

        // Blocking #1: BackgroundLocationService refuses startOrUpdate when MediaPlaybackService is active/pending.
        MediaPlaybackService.activeOrPending = true;
        GofastrActivity ctxBlocked = new GofastrActivity();
        promoted.set(null);
        BackgroundLocationService.startOrUpdate(ctxBlocked, "Blocked", promoted::set);
        check(Boolean.FALSE.equals(promoted.get())
                        && ctxBlocked.foregroundServiceIntents.isEmpty()
                        && ctxBlocked.serviceIntents.isEmpty()
                        && !BackgroundLocationService.isActiveOrPending(),
                "BackgroundLocationService must refuse startOrUpdate while MediaPlaybackService is active/pending");
        MediaPlaybackService.activeOrPending = false;
    }

    private static void relay() {
        BackgroundLocation.resetForTests(null);

        // Pre-buffer two fixes while disconnected / unsubscribed.
        JSONObject fix1 = JSON.object("latitude", 37.33, "longitude", -122.01, "horizontalAccuracyMeters", 5.0,
                "altitudeMeters", 0.0, "verticalAccuracyMeters", -1.0, "speedMetersPerSecond", -1.0,
                "courseDegrees", -1.0, "timestampMillis", 1000L);
        JSONObject fix2 = JSON.object("latitude", 37.34, "longitude", -122.02, "horizontalAccuracyMeters", 5.0,
                "altitudeMeters", 0.0, "verticalAccuracyMeters", -1.0, "speedMetersPerSecond", -1.0,
                "courseDegrees", -1.0, "timestampMillis", 2000L);
        BackgroundLocation.recordFix(fix1);
        BackgroundLocation.recordFix(fix2);

        Queue<Runnable> mainQueue = new ArrayDeque<>();
        Queue<Runnable> controlQueue = new ArrayDeque<>();
        Queue<Runnable> waitQueue = new ArrayDeque<>();
        Executor main = mainQueue::add;
        Executor control = controlQueue::add;
        Executor waits = waitQueue::add;

        List<JSONObject> delivered = new ArrayList<>();
        Queue<JSONObject> watchReplies = new ArrayDeque<>();
        watchReplies.add(JSON.object("backgroundLocationWatch", JSON.object("generation", 2L, "active", true)));
        // Second poll returns null (no more changes in test).
        AtomicInteger rejectOnce = new AtomicInteger(1);
        AtomicInteger invalidOnce = new AtomicInteger(0);

        BackgroundLocation.EventRelay relay = new BackgroundLocation.EventRelay("conn-bg", req -> {
            String kind = req.optString("kind");
            if ("background-location-interest".equals(kind)) {
                return watchReplies.poll();
            }
            if ("background-location-fix".equals(kind)) {
                if (rejectOnce.getAndDecrement() > 0) {
                    // Simulate stale generation: fix must NOT be dropped.
                    return JSON.object("error", JSON.object("code", "stale"));
                }
                if (invalidOnce.getAndDecrement() > 0) {
                    return JSON.object("error", JSON.object("code", "invalid_request"));
                }
                delivered.add(req);
                return JSON.object();
            }
            throw new AssertionError("unexpected kind: " + kind);
        }, main, control, waits);

        relay.start();
        // Run first interest poll -> active generation 2.
        waitQueue.remove().run();
        mainQueue.remove().run();
        // Drain runs: first fix gets "stale", so it stays buffered and drain stops.
        controlQueue.remove().run();
        check(delivered.isEmpty() && BackgroundLocation.bufferedCount() == 2,
                "stale reply must retain buffered fixes");

        // Record a live fix -> triggers drain; now all 3 fixes deliver in FIFO order!
        JSONObject fix3 = JSON.object("latitude", 37.35, "longitude", -122.03, "horizontalAccuracyMeters", 5.0,
                "altitudeMeters", 0.0, "verticalAccuracyMeters", -1.0, "speedMetersPerSecond", -1.0,
                "courseDegrees", -1.0, "timestampMillis", 3000L);
        BackgroundLocation.recordFix(fix3);
        controlQueue.remove().run();
        check(delivered.size() == 3 && BackgroundLocation.bufferedCount() == 0,
                "buffered + live fixes must drain cleanly");
        check(delivered.get(0).optJSONObject("backgroundLocationFix").optLong("timestampMillis") == 1000L
                && delivered.get(1).optJSONObject("backgroundLocationFix").optLong("timestampMillis") == 2000L
                && delivered.get(2).optJSONObject("backgroundLocationFix").optLong("timestampMillis") == 3000L,
                "fixes must drain in FIFO order");
        check(delivered.get(0).optLong("eventGeneration") == 2L, "eventGeneration must match watch generation");

        // invalid_request drops the bad fix without blocking subsequent valid fixes.
        invalidOnce.set(1);
        BackgroundLocation.recordFix(fix1);
        BackgroundLocation.recordFix(fix2);
        while (!controlQueue.isEmpty()) controlQueue.remove().run();
        check(delivered.size() == 4 && BackgroundLocation.bufferedCount() == 0,
                "invalid_request must drop rejected fix and continue draining");

        // Closing relay detaches listener; subsequent fixes stay buffered for reconnect.
        relay.close();
        BackgroundLocation.recordFix(fix3);
        check(controlQueue.isEmpty() && BackgroundLocation.bufferedCount() == 1,
                "closed relay must detach listener while ring buffer retains fixes");

        // Blocking #3: EventRelay.close() racing with shut-down executors must never throw
        // RejectedExecutionException from poll(), scheduleDrain(), or drain() re-schedule.
        BackgroundLocation.resetForTests(null);
        BackgroundLocation.recordFix(fix1);
        AtomicBoolean controlShutdown = new AtomicBoolean(false);
        AtomicBoolean waitsShutdown = new AtomicBoolean(false);
        Queue<Runnable> raceMain = new ArrayDeque<>();
        Queue<Runnable> raceControl = new ArrayDeque<>();
        Queue<Runnable> raceWaits = new ArrayDeque<>();
        Executor guardedControl = task -> {
            if (controlShutdown.get()) throw new RejectedExecutionException("snapshots shut down");
            raceControl.add(task);
        };
        Executor guardedWaits = task -> {
            if (waitsShutdown.get()) throw new RejectedExecutionException("backgroundLocationWaits shut down");
            raceWaits.add(task);
        };
        Queue<JSONObject> raceWatch = new ArrayDeque<>();
        raceWatch.add(JSON.object("backgroundLocationWatch", JSON.object("generation", 5L, "active", true)));
        AtomicBoolean recordDuringSend = new AtomicBoolean(true);
        BackgroundLocation.EventRelay raceRelay = new BackgroundLocation.EventRelay("conn-race", req -> {
            if ("background-location-interest".equals(req.optString("kind"))) {
                return raceWatch.poll();
            }
            if ("background-location-fix".equals(req.optString("kind"))) {
                if (recordDuringSend.compareAndSet(true, false)) {
                    // Queue a second fix while draining (sets requestedDrain), then shut down executor
                    // right before drain()'s finally block attempts to re-submit to control.
                    BackgroundLocation.recordFix(fix2);
                    controlShutdown.set(true);
                }
                return JSON.object();
            }
            return JSON.object();
        }, raceMain::add, guardedControl, guardedWaits);

        raceRelay.start();
        raceWaits.remove().run();
        // Shut down waits before main runs interest() -> poll() catches RejectedExecutionException cleanly.
        waitsShutdown.set(true);
        raceMain.remove().run();
        // Run drain(): inside send(), fix2 arrives (setting requestedDrain) and control shuts down ->
        // drain()'s finally re-schedule catches RejectedExecutionException without escaping!
        check(raceControl.size() == 1, "expected initial drain task");
        raceControl.remove().run();
        // Close relay cleanly after shutdown; additional recordFix must not throw.
        raceRelay.close();
        BackgroundLocation.recordFix(fix3);
    }

    private static final class FakeServiceController implements BackgroundLocation.ServiceController {
        int starts, stops;
        boolean nextStartSucceeds = true;
        String lastReason;
        Runnable destroyHook;

        @Override
        public void startOrUpdate(Context context, String reason, java.util.function.Consumer<Boolean> settled) {
            starts++;
            lastReason = reason;
            settled.accept(nextStartSucceeds);
        }

        @Override
        public void stop() {
            stops++;
        }

        @Override
        public void setDestroyHook(Runnable hook) {
            destroyHook = hook;
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
