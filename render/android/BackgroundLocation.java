package dev.gofastr.nativeui;

import android.Manifest;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.os.Build;
import android.os.Bundle;
import android.os.Looper;
import android.util.Log;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.function.Consumer;
import org.json.JSONObject;

/**
 * Opt-in background location authorization, foreground-service-backed tracking,
 * bounded fix ring buffer, and event relay using standard Android LocationManager.
 * No third-party or Play Services dependencies are used.
 */
public final class BackgroundLocation {
    static final String CAPABILITY = "location/v1";
    static final String AUTHORIZE = "authorize-background";
    static final String START = "start-background";
    static final String STOP = "stop-background";
    static final String OBSERVE = "observe-background";
    static final String BACKGROUND_PERMISSION = "android.permission.ACCESS_BACKGROUND_LOCATION";
    static final int FOREGROUND_PERMISSION_REQUEST = 413;
    static final int BACKGROUND_PERMISSION_REQUEST = 414;
    static final int NOTIFICATION_PERMISSION_REQUEST = 415;
    static final int MIN_INTERVAL_MILLIS = 5000;
    static final int MAX_INTERVAL_MILLIS = 3600000;
    static final double MAX_DISTANCE_FILTER_METERS = 50000.0;
    static final int MAX_BUFFERED_FIXES = 64;
    private static final String LOCATION_PREFS = "gofastr.location";

    interface ServiceController {
        void startOrUpdate(Context context, String reason, Consumer<Boolean> settled);
        void stop();
        void setDestroyHook(Runnable hook);
    }

    private static final ServiceController DEFAULT_SERVICE = new ServiceController() {
        @Override public void startOrUpdate(Context context, String reason, Consumer<Boolean> settled) {
            BackgroundLocationService.startOrUpdate(context, reason, settled);
        }
        @Override public void stop() { BackgroundLocationService.stop(); }
        @Override public void setDestroyHook(Runnable hook) { BackgroundLocationService.setDestroyHook(hook); }
    };

    private static final Object LOCK = new Object();
    private static ServiceController serviceController = DEFAULT_SERVICE;
    private static boolean trackingActive;
    private static Context trackingContext;
    private static LocationManager trackingManager;
    private static LocationListener trackingListener;
    private static String trackingAccuracy = "balanced";
    private static long trackingIntervalMillis = MIN_INTERVAL_MILLIS;
    private static float trackingDistanceFilterMeters;
    private static final ArrayDeque<JSONObject> bufferedFixes = new ArrayDeque<>();
    private static Runnable activeFixListener;

    private final GofastrActivity host;
    private final LocationManager manager;
    private JSONObject request;
    private Consumer<JSONObject> completion;
    private int permissionRequest;
    private boolean promptedBackground;
    private boolean startingService;
    private long generation;

    BackgroundLocation(GofastrActivity host) {
        this.host = host;
        this.manager = (LocationManager) host.getSystemService(Context.LOCATION_SERVICE);
    }

    static List<String> operations() {
        return Arrays.asList(AUTHORIZE, START, STOP, OBSERVE);
    }

    /** Discovery checks only that LocationManager exists without prompting or opening providers. */
    static boolean available(Context context) {
        return context != null && context.getSystemService(Context.LOCATION_SERVICE) != null;
    }

    static boolean isBackgroundOperation(JSONObject request) {
        if (request == null) return false;
        String op = request.optString("operation");
        return AUTHORIZE.equals(op) || START.equals(op) || STOP.equals(op);
    }

    static boolean hasFineLocation(Context context) {
        return context.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    static boolean hasCoarseLocation(Context context) {
        return context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    static boolean hasForegroundLocation(Context context) {
        return hasFineLocation(context) || hasCoarseLocation(context);
    }

    static boolean hasBackgroundPermission(Context context, boolean backgroundOptIn) {
        if (!backgroundOptIn || !hasForegroundLocation(context)) return false;
        if (Build.VERSION.SDK_INT < 29) return true;
        return context.checkSelfPermission(BACKGROUND_PERMISSION) == PackageManager.PERMISSION_GRANTED;
    }

    static String permission(Context context, boolean backgroundOptIn) {
        if (hasForegroundLocation(context)) {
            return hasBackgroundPermission(context, backgroundOptIn) ? "always" : "when_in_use";
        }
        SharedPreferences prefs = context.getSharedPreferences(LOCATION_PREFS, Context.MODE_PRIVATE);
        return prefs.getBoolean("requested", false) ? "denied" : "not_determined";
    }

    static boolean isActive() {
        synchronized (LOCK) {
            return trackingActive;
        }
    }

    static void validateRequest(JSONObject request) {
        if (request == null) throw new IllegalArgumentException("Location request is required");
        String op = request.optString("operation");
        String accuracy = request.optString("accuracy");
        String reason = request.optString("reason");
        int timeout = request.optInt("timeoutMillis");
        int samples = request.optInt("maxSamples");
        int duration = request.optInt("durationMillis");
        int interval = request.optInt("intervalMillis");
        double distance = request.optDouble("distanceFilterMeters", 0.0);
        boolean hasGeofence = request.has("geofence") && request.optJSONObject("geofence") != null;
        boolean hasGeofenceId = !request.optString("geofenceId").isEmpty();
        if (hasGeofence || hasGeofenceId) {
            throw new IllegalArgumentException("Unexpected geofence arguments");
        }
        if (reason.getBytes(StandardCharsets.UTF_8).length > 200 || reason.matches("(?s).*\\p{Cntrl}.*")
                || Double.isNaN(distance) || Double.isInfinite(distance) || distance < 0.0) {
            throw new IllegalArgumentException("Invalid location reason or distance filter");
        }
        switch (op) {
            case AUTHORIZE:
                if (!accuracy.isEmpty() || timeout != 0 || samples != 0 || duration != 0 || interval != 0 || distance != 0.0) {
                    throw new IllegalArgumentException("Unexpected authorize-background arguments");
                }
                return;
            case START:
                if (!(accuracy.isEmpty() || "best".equals(accuracy) || "balanced".equals(accuracy) || "coarse".equals(accuracy))) {
                    throw new IllegalArgumentException("Invalid location accuracy");
                }
                if (timeout != 0 || samples != 0 || duration != 0) {
                    throw new IllegalArgumentException("Unexpected start-background arguments");
                }
                if (interval < MIN_INTERVAL_MILLIS || interval > MAX_INTERVAL_MILLIS || distance > MAX_DISTANCE_FILTER_METERS) {
                    throw new IllegalArgumentException("Invalid background location bounds");
                }
                return;
            case STOP:
                if (!accuracy.isEmpty() || timeout != 0 || samples != 0 || duration != 0 || interval != 0 || distance != 0.0 || !reason.isEmpty()) {
                    throw new IllegalArgumentException("stop-background accepts no arguments");
                }
                return;
            default:
                throw new IllegalArgumentException("Unknown background location operation");
        }
    }

    void perform(JSONObject request, boolean enabled, boolean admittedForeground, Consumer<JSONObject> callback) {
        validateRequest(request);
        if (!admittedForeground) {
            callback.accept(Services.outcome("cancelled", "Background location operation cancelled."));
            return;
        }
        if (!enabled || !available(host)) {
            callback.accept(Services.outcome("unsupported", "Background location is disabled."));
            return;
        }
        if (completion != null) {
            callback.accept(Services.outcome("failed", "A background location operation is already running."));
            return;
        }
        long token = ++generation;
        this.request = request;
        this.completion = callback;
        this.permissionRequest = 0;
        this.promptedBackground = false;
        this.startingService = false;

        String op = request.optString("operation");
        switch (op) {
            case AUTHORIZE:
                advanceAuthorize(token);
                break;
            case START:
                startTracking(token, true);
                break;
            case STOP:
                stopTracking();
                finish(token, completedLocation(permission(host, true), DeviceLocation.locationEnabled(manager),
                        hasFineLocation(host), false));
                break;
            default:
                finish(token, Services.outcome("unsupported", "Unknown background location operation."));
                break;
        }
    }

    private void advanceAuthorize(long token) {
        if (token != generation || completion == null) return;
        try {
            String perm = permission(host, true);
            if (!DeviceLocation.locationEnabled(manager)) {
                finish(token, outcome("unsupported", perm, "Location services are off."));
                return;
            }
            if ("always".equals(perm)) {
                finish(token, completedLocation(perm, true, hasFineLocation(host), false));
                return;
            }
            if ("denied".equals(perm)) {
                finish(token, outcome("denied", perm, "Location permission was denied."));
                return;
            }
            if ("not_determined".equals(perm)) {
                if (promptedBackground) {
                    host.getSharedPreferences(LOCATION_PREFS, Context.MODE_PRIVATE).edit().putBoolean("requested", true).apply();
                    finish(token, outcome("denied", "denied", "Location permission was denied."));
                    return;
                }
                // On API 30+, never combine ACCESS_BACKGROUND_LOCATION with foreground permissions.
                permissionRequest = FOREGROUND_PERMISSION_REQUEST;
                host.getSharedPreferences(LOCATION_PREFS, Context.MODE_PRIVATE).edit().putBoolean("requested", true).apply();
                host.requestPermissions(new String[]{
                        Manifest.permission.ACCESS_COARSE_LOCATION,
                        Manifest.permission.ACCESS_FINE_LOCATION
                }, FOREGROUND_PERMISSION_REQUEST);
                return;
            }
            if ("when_in_use".equals(perm)) {
                if (Build.VERSION.SDK_INT < 29) {
                    finish(token, completedLocation("always", true, hasFineLocation(host), false));
                    return;
                }
                if (promptedBackground) {
                    finish(token, outcome("denied", "when_in_use", "Background location permission was not granted."));
                    return;
                }
                permissionRequest = BACKGROUND_PERMISSION_REQUEST;
                promptedBackground = true;
                host.getSharedPreferences(LOCATION_PREFS, Context.MODE_PRIVATE).edit().putBoolean("requested", true).apply();
                host.requestPermissions(new String[]{BACKGROUND_PERMISSION}, BACKGROUND_PERMISSION_REQUEST);
                return;
            }
            finish(token, outcome("denied", perm, "Background location permission was not granted."));
        } catch (SecurityException error) {
            finish(token, outcome("denied", permission(host, true), "Location permission was denied."));
        } catch (Exception error) {
            finish(token, outcome("failed", permission(host, true), "Background location authorization failed."));
        }
    }

    boolean permissionsResult(int code, int[] grants) {
        if (code != FOREGROUND_PERMISSION_REQUEST && code != BACKGROUND_PERMISSION_REQUEST
                && code != NOTIFICATION_PERMISSION_REQUEST) {
            return false;
        }
        if (permissionRequest != code || completion == null) return true;
        permissionRequest = 0;
        if (grants == null || grants.length == 0) {
            cancel();
            return true;
        }
        if (code == NOTIFICATION_PERMISSION_REQUEST) {
            if (grants[0] != PackageManager.PERMISSION_GRANTED) {
                finish(generation, notificationsDenied(host));
                return true;
            }
            startTracking(generation, false);
        } else {
            advanceAuthorize(generation);
        }
        return true;
    }

    private void startTracking(long token, boolean canRequestNotificationPermission) {
        if (token != generation || completion == null) return;
        String perm = permission(host, true);
        final Context appContext = host.getApplicationContext() != null ? host.getApplicationContext() : host;
        final LocationManager appManager = (LocationManager) appContext.getSystemService(Context.LOCATION_SERVICE);
        if (appManager == null) {
            finish(token, outcome("failed", perm, "Location service is unavailable."));
            return;
        }
        if (!DeviceLocation.locationEnabled(appManager)) {
            finish(token, outcome("unsupported", perm, "Location services are off."));
            return;
        }
        if (!"always".equals(perm)) {
            finish(token, outcome("denied", perm, "Always location permission is required for background updates."));
            return;
        }
        if (MediaPlaybackService.isActiveOrPending()) {
            finish(token, outcome("failed", perm,
                    "Stop active background audio playback before starting background location updates."));
            return;
        }
        if (!canShowTrackingNotification(appContext)) {
            if (isActive()) stopTracking();
            if (canRequestNotificationPermission && needsNotificationPermission(host)) {
                permissionRequest = NOTIFICATION_PERMISSION_REQUEST;
                try {
                    host.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATION_PERMISSION_REQUEST);
                } catch (RuntimeException failure) {
                    finish(token, notificationsDenied(host));
                }
                return;
            }
            finish(token, notificationsDenied(host));
            return;
        }
        String accuracy = request.optString("accuracy");
        if (accuracy.isEmpty()) accuracy = "balanced";
        boolean precise = hasFineLocation(host);
        String provider = DeviceLocation.selectProvider(appManager, precise, accuracy);
        if (provider == null) {
            finish(token, outcome("failed", perm, "No location provider is available."));
            return;
        }
        final String chosenAccuracy = accuracy;
        final String chosenProvider = provider;
        final long interval = request.optInt("intervalMillis");
        final float distance = (float) request.optDouble("distanceFilterMeters", 0.0);
        final String reason = request.optString("reason");

        startingService = true;
        serviceController.setDestroyHook(BackgroundLocation::onServiceDestroyed);
        serviceController.startOrUpdate(appContext, reason, promoted -> {
            if (token != generation || completion == null) {
                if (promoted && !isActive()) {
                    serviceController.stop();
                }
                return;
            }
            startingService = false;
            if (!promoted) {
                String message = MediaPlaybackService.isActiveOrPending()
                        ? "Stop active background audio playback before starting background location updates."
                        : "Could not start background location service.";
                finish(token, outcome("failed", permission(host, true), message));
                return;
            }
            String currentPerm = permission(appContext, true);
            if (!"always".equals(currentPerm)) {
                stopTracking();
                finish(token, outcome("denied", currentPerm, "Always location permission is required for background updates."));
                return;
            }
            if (!DeviceLocation.locationEnabled(appManager)) {
                stopTracking();
                finish(token, outcome("unsupported", currentPerm, "Location services are off."));
                return;
            }
            if (!canShowTrackingNotification(appContext)) {
                stopTracking();
                finish(token, notificationsDenied(appContext));
                return;
            }
            try {
                registerUpdates(appContext, appManager, chosenProvider, chosenAccuracy, interval, distance);
            } catch (SecurityException denied) {
                stopTracking();
                finish(token, outcome("denied", permission(appContext, true), "Location permission was denied."));
                return;
            } catch (RuntimeException failure) {
                stopTracking();
                finish(token, outcome("failed", permission(appContext, true), "Could not start background location updates."));
                return;
            }
            finish(token, completedLocation("always", true, hasFineLocation(appContext), true));
        });
    }

    @SuppressWarnings("MissingPermission")
    private static void registerUpdates(Context appContext, LocationManager manager, String provider,
                                        String accuracy, long intervalMillis, float distanceFilterMeters) {
        LocationListener nextListener = new LocationListener() {
            @Override public void onLocationChanged(Location value) {
                onFix(this, value);
            }
            @Override public void onStatusChanged(String p, int status, Bundle extras) {}
            @Override public void onProviderEnabled(String p) {}
            @Override public void onProviderDisabled(String p) {
                onProviderFailure(this, p);
            }
        };
        LocationManager previousManager;
        LocationListener previousListener;
        synchronized (LOCK) {
            previousManager = trackingManager;
            previousListener = trackingListener;
            trackingManager = null;
            trackingListener = null;
            trackingActive = false;
        }
        if (previousManager != null && previousListener != null) {
            try { previousManager.removeUpdates(previousListener); } catch (Exception ignored) {}
        }
        Looper looper = Looper.getMainLooper();
        manager.requestLocationUpdates(provider, intervalMillis, distanceFilterMeters, nextListener, looper);
        synchronized (LOCK) {
            trackingActive = true;
            trackingContext = appContext;
            trackingManager = manager;
            trackingListener = nextListener;
            trackingAccuracy = accuracy;
            trackingIntervalMillis = intervalMillis;
            trackingDistanceFilterMeters = distanceFilterMeters;
        }
    }

    private static void onFix(LocationListener source, Location value) {
        Context context;
        synchronized (LOCK) {
            if (!trackingActive || trackingListener != source) return;
            context = trackingContext;
        }
        if (context == null || !hasBackgroundPermission(context, true)
                || !canShowTrackingNotification(context)) {
            stopTracking();
            return;
        }
        JSONObject fix = DeviceLocation.fix(value);
        if (fix == null) return;
        recordFix(fix);
    }

    @SuppressWarnings("MissingPermission")
    private static void onProviderFailure(LocationListener source, String disabledProvider) {
        Context context;
        LocationManager manager;
        String accuracy;
        long interval;
        float distance;
        synchronized (LOCK) {
            if (!trackingActive || trackingListener != source) return;
            context = trackingContext;
            manager = trackingManager;
            accuracy = trackingAccuracy;
            interval = trackingIntervalMillis;
            distance = trackingDistanceFilterMeters;
        }
        if (context == null || manager == null || !hasBackgroundPermission(context, true) || !DeviceLocation.locationEnabled(manager)) {
            stopTracking();
            return;
        }
        String fallback = DeviceLocation.selectProvider(manager, hasFineLocation(context), accuracy);
        if (fallback == null || fallback.equals(disabledProvider)) {
            stopTracking();
            return;
        }
        try {
            registerUpdates(context, manager, fallback, accuracy, interval, distance);
        } catch (RuntimeException failure) {
            Log.w("gofastr-native", "Could not switch background location provider", failure);
            stopTracking();
        }
    }

    static void recordFix(JSONObject fix) {
        if (fix == null) return;
        Runnable notify;
        synchronized (LOCK) {
            while (bufferedFixes.size() >= MAX_BUFFERED_FIXES) {
                bufferedFixes.removeFirst();
            }
            bufferedFixes.addLast(fix);
            notify = activeFixListener;
        }
        if (notify != null) notify.run();
    }

    static JSONObject peekBufferedFix() {
        synchronized (LOCK) {
            return bufferedFixes.peekFirst();
        }
    }

    static boolean dropBufferedFix(JSONObject expected) {
        synchronized (LOCK) {
            JSONObject head = bufferedFixes.peekFirst();
            if (head == expected) {
                bufferedFixes.removeFirst();
                return true;
            }
            return bufferedFixes.remove(expected);
        }
    }

    static int bufferedCount() {
        synchronized (LOCK) {
            return bufferedFixes.size();
        }
    }

    static Runnable addFixListener(Runnable listener) {
        synchronized (LOCK) {
            activeFixListener = listener;
        }
        return () -> {
            synchronized (LOCK) {
                if (activeFixListener == listener) activeFixListener = null;
            }
        };
    }

    static void stopTracking() {
        LocationManager previousManager;
        LocationListener previousListener;
        synchronized (LOCK) {
            trackingActive = false;
            previousManager = trackingManager;
            previousListener = trackingListener;
            trackingManager = null;
            trackingListener = null;
            trackingContext = null;
        }
        if (previousManager != null && previousListener != null) {
            try { previousManager.removeUpdates(previousListener); } catch (Exception ignored) {}
        }
        serviceController.stop();
    }

    private static void onServiceDestroyed() {
        LocationManager previousManager;
        LocationListener previousListener;
        synchronized (LOCK) {
            trackingActive = false;
            previousManager = trackingManager;
            previousListener = trackingListener;
            trackingManager = null;
            trackingListener = null;
            trackingContext = null;
        }
        if (previousManager != null && previousListener != null) {
            try { previousManager.removeUpdates(previousListener); } catch (Exception ignored) {}
        }
    }

    static void resetForTests(ServiceController controller) {
        stopTracking();
        synchronized (LOCK) {
            bufferedFixes.clear();
            activeFixListener = null;
            serviceController = controller == null ? DEFAULT_SERVICE : controller;
        }
    }

    /** Leaving foreground cancels an in-flight request unless waiting on the OS permission prompt or service start. */
    void pause() {
        if (permissionRequest == 0 && !startingService) {
            cancel();
        }
    }

    /** Destroying the activity cancels any unsettled operation without tearing down active background tracking. */
    void dispose() {
        cancel();
    }

    void cancel() {
        finish(generation, Services.outcome("cancelled", "Background location operation cancelled."));
    }

    private void finish(long token, JSONObject result) {
        if (token != generation || completion == null) return;
        Consumer<JSONObject> callback = completion;
        boolean wasStarting = startingService;
        completion = null;
        request = null;
        permissionRequest = 0;
        promptedBackground = false;
        startingService = false;
        if (wasStarting && !isActive()) {
            serviceController.stop();
        }
        callback.accept(result);
    }

    private static JSONObject completedLocation(String permission, boolean servicesEnabled, boolean precise, boolean active) {
        JSONObject location = JSON.object(
                "permission", permission,
                "servicesEnabled", servicesEnabled,
                "precise", precise);
        if (active) {
            GofastrActivity.put(location, "backgroundActive", true);
        }
        return JSON.object("status", "completed", "location", location);
    }

    private static boolean needsNotificationPermission(Context context) {
        return Build.VERSION.SDK_INT >= 33
                && context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED;
    }

    private static boolean canShowTrackingNotification(Context context) {
        return !needsNotificationPermission(context) && BackgroundLocationService.canShowNotification(context);
    }

    private static JSONObject notificationsDenied(Context context) {
        return outcome("denied", permission(context, true), "Enable notifications to start background location updates.");
    }

    private static JSONObject outcome(String status, String permission, String message) {
        JSONObject result = Services.outcome(status, message);
        GofastrActivity.put(result, "permission", permission);
        return result;
    }

    /**
     * Activity-owned background location fix relay. Stays active across
     * onPause/onStop while the activity lives so background fixes reach Go
     * immediately, draining buffered fixes collected while disconnected or
     * unsubscribed in FIFO order and removing each only after Go accepts it.
     */
    static final class EventRelay {
        private final String connection;
        private final AppEventRelay.Call call;
        private final Executor main, control, waits;
        private volatile boolean closed;
        private boolean waiting;
        private boolean active;
        private long generation;
        private volatile DrainLease lease;
        private Runnable unregister;
        private boolean draining;
        private DrainLease requestedDrain;

        private static final class DrainLease {
            final long generation;

            DrainLease(long generation) {
                this.generation = generation;
            }
        }

        EventRelay(String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits) {
            this.connection = connection;
            this.call = call;
            this.main = main;
            this.control = control;
            this.waits = waits;
        }

        void start() {
            poll();
        }

        private void poll() {
            if (closed || waiting) return;
            waiting = true;
            long cursor = generation;
            try {
                waits.execute(() -> {
                    JSONObject reply = closed ? null : send(JSON.object(
                            "kind", "background-location-interest",
                            "connection", connection,
                            "eventGeneration", cursor));
                    JSONObject demand = reply == null ? null : reply.optJSONObject("backgroundLocationWatch");
                    try {
                        main.execute(() -> interest(demand));
                    } catch (RejectedExecutionException ignored) {}
                });
            } catch (RejectedExecutionException ignored) {
                waiting = false;
            }
        }

        private void interest(JSONObject demand) {
            waiting = false;
            if (closed) return;
            if (demand == null) {
                detachListener();
                active = false;
                return;
            }
            long next = demand.optLong("generation");
            boolean wantActive = demand.optBoolean("active");
            if (next != generation || wantActive != active) {
                detachListener();
                generation = next;
                active = wantActive;
                if (active) attachListener();
            }
            poll();
        }

        private void attachListener() {
            detachListener();
            DrainLease currentLease = new DrainLease(generation);
            lease = currentLease;
            unregister = BackgroundLocation.addFixListener(() -> scheduleDrain(currentLease));
            scheduleDrain(currentLease);
        }

        private void detachListener() {
            Runnable previous;
            synchronized (this) {
                lease = null;
                requestedDrain = null;
                previous = unregister;
                unregister = null;
            }
            if (previous != null) previous.run();
        }

        private void scheduleDrain(DrainLease currentLease) {
            synchronized (this) {
                if (lease != currentLease || closed) return;
                if (draining) {
                    requestedDrain = currentLease;
                    return;
                }
                draining = true;
            }
            submitDrain(currentLease);
        }

        private void submitDrain(DrainLease targetLease) {
            try {
                control.execute(() -> drain(targetLease));
            } catch (RejectedExecutionException ignored) {
                synchronized (this) {
                    draining = false;
                    requestedDrain = null;
                }
            }
        }

        private void drain(DrainLease currentLease) {
            try {
                while (!closed && lease == currentLease) {
                    JSONObject fix = BackgroundLocation.peekBufferedFix();
                    if (fix == null || closed || lease != currentLease) break;
                    JSONObject reply = send(JSON.object(
                            "kind", "background-location-fix",
                            "connection", connection,
                            "eventGeneration", currentLease.generation,
                            "backgroundLocationFix", fix));
                    if (reply == null) break;
                    JSONObject err = reply.optJSONObject("error");
                    if (err != null && !"invalid_request".equals(err.optString("code"))) break;
                    if (!BackgroundLocation.dropBufferedFix(fix)) break;
                }
            } finally {
                DrainLease next;
                synchronized (this) {
                    next = !closed && requestedDrain == lease ? requestedDrain : null;
                    requestedDrain = null;
                    draining = next != null;
                }
                if (next != null) submitDrain(next);
            }
        }

        private JSONObject send(JSONObject request) {
            try {
                return call.send(request);
            } catch (Exception failure) {
                Log.w("gofastr-native", "Could not deliver background location event", failure);
                return null;
            }
        }

        void close() {
            synchronized (this) {
                closed = true;
                active = false;
                lease = null;
                requestedDrain = null;
            }
            detachListener();
        }
    }
}
