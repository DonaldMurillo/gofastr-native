package dev.gofastr.nativeui;

import android.Manifest;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.location.LocationManager;
import android.net.Uri;
import android.os.Build;
import android.util.Log;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.Executor;
import java.util.function.LongSupplier;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * Bounded opt-in Android geofence registration, listing, removal, and buffered
 * transition delivery using the platform LocationManager proximity alerts.
 * No external Play Services dependency is used.
 */
public final class Geofences {
    static final String CAPABILITY = "location/v1";
    static final String REGISTER = "register-geofence";
    static final String REMOVE = "remove-geofence";
    static final String LIST = "list-geofences";
    static final String OBSERVE = "observe-geofences";
    static final int MAX_GEOFENCES = 20;
    static final int MAX_PENDING_EVENTS = 64;
    static final long MAX_PENDING_EVENT_AGE_MILLIS = 24L * 3600L * 1000L;
    static final double MIN_RADIUS_METERS = 50.0;
    static final double MAX_RADIUS_METERS = 50000.0;
    static final long MIN_EXPIRATION_MILLIS = 60_000L;
    static final long MAX_EXPIRATION_MILLIS = 7L * 24L * 3600L * 1000L;
    static final String ACTION_TRANSITION = "dev.gofastr.nativeui.ACTION_GEOFENCE_TRANSITION";
    static final String EXTRA_GEOFENCE_ID = "gofastr.geofence.id";
    static final String PREFS = "gofastr.geofences";
    static final String LOCATION_PREFS = "gofastr.location";
    private static final String KEY_REGISTRATIONS = "registrations";
    private static final String KEY_PENDING_EVENTS = "pendingEvents";
    private static final String SCHEME = "gofastr-geofence";
    private static final Object LOCK = new Object();
    private static Runnable activeListener;

    private Geofences() {}

    static final class Api28 {
        private Api28() {}
        static boolean locationEnabled(LocationManager manager) {
            return manager.isLocationEnabled();
        }
    }

    static final class Api31 {
        private Api31() {}
        static int mutableFlag() {
            return PendingIntent.FLAG_MUTABLE;
        }
    }

    /** Discovery checks only that LocationManager exists without prompting or opening providers. */
    static boolean available(Context context) {
        return context != null && context.getSystemService(Context.LOCATION_SERVICE) != null;
    }

    static boolean isGeofenceOperation(JSONObject request) {
        if (request == null) return false;
        String op = request.optString("operation");
        return REGISTER.equals(op) || REMOVE.equals(op) || LIST.equals(op);
    }

    static boolean validId(String id) {
        if (id == null || id.isEmpty() || id.length() > 64) return false;
        char first = id.charAt(0);
        if (!isAsciiAlnum(first)) return false;
        for (int i = 1; i < id.length(); i++) {
            char c = id.charAt(i);
            if (!isAsciiAlnum(c) && c != '.' && c != '_' && c != '-') return false;
        }
        return true;
    }

    private static boolean isAsciiAlnum(char c) {
        return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9');
    }

    private static boolean finite(double value) {
        return !Double.isNaN(value) && !Double.isInfinite(value);
    }

    static void validateGeofence(JSONObject geofence) {
        if (geofence == null) throw new IllegalArgumentException("Geofence is required");
        if (!validId(geofence.optString("id"))) throw new IllegalArgumentException("Invalid geofence identifier");
        double latitude = geofence.optDouble("latitude", Double.NaN);
        double longitude = geofence.optDouble("longitude", Double.NaN);
        double radius = geofence.optDouble("radiusMeters", Double.NaN);
        if (!finite(latitude) || latitude < -90.0 || latitude > 90.0 ||
                !finite(longitude) || longitude < -180.0 || longitude > 180.0) {
            throw new IllegalArgumentException("Invalid geofence coordinates");
        }
        if (!finite(radius) || radius < MIN_RADIUS_METERS || radius > MAX_RADIUS_METERS) {
            throw new IllegalArgumentException("Invalid geofence radius");
        }
        long expiration = 0L;
        if (geofence.has("expirationMillis")) {
            double rawExp = geofence.optDouble("expirationMillis", Double.NaN);
            expiration = geofence.optLong("expirationMillis", -1L);
            if (!finite(rawExp) || rawExp != (double) expiration) {
                throw new IllegalArgumentException("Invalid geofence expiration");
            }
        }
        if (expiration != 0L && (expiration < MIN_EXPIRATION_MILLIS || expiration > MAX_EXPIRATION_MILLIS)) {
            throw new IllegalArgumentException("Invalid geofence expiration");
        }
        boolean notifyOnEntry = geofence.optBoolean("notifyOnEntry", false);
        boolean notifyOnExit = geofence.optBoolean("notifyOnExit", false);
        if (!notifyOnEntry && !notifyOnExit) {
            throw new IllegalArgumentException("Geofence must notify on entry or exit");
        }
    }

    static void validateRequest(JSONObject request) {
        if (request == null) throw new IllegalArgumentException("Location request is required");
        String accuracy = request.optString("accuracy");
        String reason = request.optString("reason");
        int timeout = request.optInt("timeoutMillis");
        int samples = request.optInt("maxSamples");
        int duration = request.optInt("durationMillis");
        double distance = request.optDouble("distanceFilterMeters", 0.0);
        if (!accuracy.isEmpty() || !reason.isEmpty() || timeout != 0 || samples != 0 ||
                duration != 0 || !finite(distance) || distance != 0.0) {
            throw new IllegalArgumentException("Unexpected non-geofence arguments");
        }
        String op = request.optString("operation");
        switch (op) {
            case REGISTER:
                if (!request.optString("geofenceId").isEmpty()) {
                    throw new IllegalArgumentException("Unexpected geofenceId on register-geofence");
                }
                validateGeofence(request.optJSONObject("geofence"));
                return;
            case REMOVE:
                if (request.has("geofence") && request.optJSONObject("geofence") != null) {
                    throw new IllegalArgumentException("Unexpected geofence on remove-geofence");
                }
                if (!validId(request.optString("geofenceId"))) {
                    throw new IllegalArgumentException("Invalid geofenceId on remove-geofence");
                }
                return;
            case LIST:
                if ((request.has("geofence") && request.optJSONObject("geofence") != null) ||
                        !request.optString("geofenceId").isEmpty()) {
                    throw new IllegalArgumentException("Unexpected arguments on list-geofences");
                }
                return;
            default:
                throw new IllegalArgumentException("Unknown geofence operation");
        }
    }

    static JSONObject perform(Context context, JSONObject request, boolean enabled, boolean admittedForeground) {
        return perform(context, request, enabled, admittedForeground, System.currentTimeMillis());
    }

    static JSONObject perform(Context context, JSONObject request, boolean enabled, boolean admittedForeground, long now) {
        validateRequest(request);
        if (!admittedForeground) {
            return outcome("cancelled", "Geofence operation cancelled.");
        }
        if (!enabled || !available(context)) {
            return outcome("unsupported", "Geofences are disabled.");
        }
        LocationManager manager = (LocationManager) context.getSystemService(Context.LOCATION_SERVICE);
        if (manager == null) {
            return outcome("unsupported", "Location service is unavailable.");
        }
        String permission = permission(context);
        boolean fine = hasFineLocation(context);
        boolean servicesEnabled = locationEnabled(manager);
        String op = request.optString("operation");
        switch (op) {
            case REGISTER:
                return register(context, manager, request.optJSONObject("geofence"), permission, fine, servicesEnabled, now);
            case REMOVE:
                return remove(context, manager, request.optString("geofenceId"), permission, fine, servicesEnabled, now);
            case LIST:
                return list(context, manager, permission, fine, servicesEnabled, now);
            default:
                return outcome("unsupported", "Unknown geofence operation.");
        }
    }

    @SuppressWarnings("MissingPermission")
    private static JSONObject register(Context context, LocationManager manager, JSONObject geofence,
                                       String permission, boolean fine, boolean servicesEnabled, long now) {
        if (!servicesEnabled) {
            return outcome("unsupported", permission, "Location services are off.");
        }
        if (!fine) {
            return outcome("denied", permission, "Precise location permission is required for geofences.");
        }
        String id = geofence.optString("id");
        double latitude = geofence.optDouble("latitude");
        double longitude = geofence.optDouble("longitude");
        double radius = geofence.optDouble("radiusMeters");
        long expiration = geofence.has("expirationMillis") ? geofence.optLong("expirationMillis", 0L) : 0L;
        boolean notifyOnEntry = geofence.optBoolean("notifyOnEntry", false);
        boolean notifyOnExit = geofence.optBoolean("notifyOnExit", false);
        long expiresAt = expiration == 0L ? 0L : now + expiration;

        JSONObject stored = wireGeofence(id, latitude, longitude, radius, expiration, notifyOnEntry, notifyOnExit);
        JSONObject record = JSON.copy(stored);
        put(record, "expiresAtMillis", expiresAt);

        synchronized (LOCK) {
            List<JSONObject> records = loadActiveRegistrations(context, manager, now);
            int existingIndex = findById(records, id);
            if (existingIndex < 0 && records.size() >= MAX_GEOFENCES) {
                return outcome("failed", permission, "Maximum of 20 geofences reached.");
            }
            PendingIntent pending = pendingIntent(context, id, PendingIntent.FLAG_UPDATE_CURRENT);
            try {
                manager.addProximityAlert(latitude, longitude, (float) radius,
                        expiration == 0L ? -1L : expiration, pending);
            } catch (SecurityException denied) {
                return outcome("denied", permission, "Location permission was denied.");
            } catch (RuntimeException failure) {
                return outcome("failed", permission, "Could not register geofence.");
            }
            if (existingIndex >= 0) {
                records.set(existingIndex, record);
            } else {
                records.add(record);
            }
            if (!saveRegistrations(context, records)) {
                disarm(context, manager, id);
                return outcome("failed", permission, "Could not persist geofence registration.");
            }
        }
        JSONArray resultGeofences = new JSONArray();
        resultGeofences.put(stored);
        JSONObject location = JSON.object("permission", permission, "servicesEnabled", true, "precise", true);
        put(location, "geofences", resultGeofences);
        return JSON.object("status", "completed", "location", location);
    }

    private static JSONObject remove(Context context, LocationManager manager, String id,
                                     String permission, boolean fine, boolean servicesEnabled, long now) {
        synchronized (LOCK) {
            try {
                disarm(context, manager, id);
            } catch (SecurityException denied) {
                return outcome("denied", permission, "Location permission was denied.");
            }
            List<JSONObject> records = loadRawRegistrations(context);
            int index = findById(records, id);
            if (index >= 0) {
                records.remove(index);
                if (!saveRegistrations(context, records)) {
                    return outcome("failed", permission, "Could not update geofence registrations.");
                }
            }
            if (!purgePendingEvents(context, id, records, now)) {
                return outcome("failed", permission, "Could not clear queued geofence transitions.");
            }
        }
        JSONObject location = JSON.object("permission", permission, "servicesEnabled", servicesEnabled, "precise", fine);
        return JSON.object("status", "completed", "location", location);
    }

    private static JSONObject list(Context context, LocationManager manager,
                                   String permission, boolean fine, boolean servicesEnabled, long now) {
        JSONArray items = new JSONArray();
        synchronized (LOCK) {
            List<JSONObject> records = loadActiveRegistrations(context, manager, now);
            loadValidPendingEvents(context, records, now);
            for (JSONObject record : records) {
                items.put(toWireGeofence(record));
            }
        }
        JSONObject location = JSON.object("permission", permission, "servicesEnabled", servicesEnabled, "precise", fine);
        if (items.length() > 0) {
            put(location, "geofences", items);
        }
        return JSON.object("status", "completed", "location", location);
    }

    /**
     * Disarms previously stored proximity alerts and clears persisted regions and
     * queued transitions when geofences or location are disabled in this build.
     */
    static void clearAll(Context context) {
        if (context == null) return;
        synchronized (LOCK) {
            SharedPreferences sp = prefs(context);
            boolean hasRegs = sp.getString(KEY_REGISTRATIONS, null) != null;
            boolean hasEvents = sp.getString(KEY_PENDING_EVENTS, null) != null;
            if (!hasRegs && !hasEvents) return;
            LocationManager manager = (LocationManager) context.getSystemService(Context.LOCATION_SERVICE);
            List<JSONObject> records = loadRawRegistrations(context);
            for (JSONObject record : records) {
                disarmBestEffort(context, manager, record.optString("id"));
            }
            sp.edit()
                    .remove(KEY_REGISTRATIONS)
                    .remove(KEY_PENDING_EVENTS)
                    .commit();
        }
    }

    static PendingIntent pendingIntent(Context context, String id, int baseFlags) {
        Uri data = new Uri.Builder()
                .scheme(SCHEME)
                .authority(context.getPackageName())
                .appendPath(id)
                .build();
        Intent intent = new Intent(context, GeofenceReceiver.class)
                .setPackage(context.getPackageName())
                .setAction(ACTION_TRANSITION)
                .setData(data)
                .putExtra(EXTRA_GEOFENCE_ID, id);
        int flags = baseFlags | (Build.VERSION.SDK_INT >= 31 ? Api31.mutableFlag() : 0);
        return PendingIntent.getBroadcast(context, 0, intent, flags);
    }

    static String extractIdFromIntent(Context context, Intent intent) {
        if (context == null || intent == null) return null;
        Uri data = intent.getData();
        if (data == null || !SCHEME.equals(data.getScheme()) ||
                !context.getPackageName().equals(data.getAuthority())) {
            return null;
        }
        List<String> segments = data.getPathSegments();
        if (segments == null || segments.size() != 1) return null;
        String id = segments.get(0);
        if (!validId(id)) return null;
        if (intent.hasExtra(EXTRA_GEOFENCE_ID)) {
            String extra = intent.getStringExtra(EXTRA_GEOFENCE_ID);
            if (!id.equals(extra)) return null;
        }
        return id;
    }

    private static void disarm(Context context, LocationManager manager, String id) {
        PendingIntent existing = pendingIntent(context, id, PendingIntent.FLAG_NO_CREATE);
        if (existing != null) {
            if (manager != null) manager.removeProximityAlert(existing);
            existing.cancel();
        }
    }

    private static void disarmBestEffort(Context context, LocationManager manager, String id) {
        PendingIntent existing = pendingIntent(context, id, PendingIntent.FLAG_NO_CREATE);
        if (existing == null) return;
        try {
            if (manager != null) manager.removeProximityAlert(existing);
        } catch (RuntimeException e) {
            Log.w("gofastr-native", "Could not remove proximity alert during cleanup", e);
        } finally {
            existing.cancel();
        }
    }

    static boolean recordTransition(Context context, String id, boolean entering, long now) {
        if (context == null || !validId(id)) return false;
        Runnable notify;
        synchronized (LOCK) {
            LocationManager manager = (LocationManager) context.getSystemService(Context.LOCATION_SERVICE);
            List<JSONObject> records = loadActiveRegistrations(context, manager, now);
            int index = findById(records, id);
            if (index < 0) return false;
            JSONObject record = records.get(index);
            boolean wanted = entering ? record.optBoolean("notifyOnEntry", false) : record.optBoolean("notifyOnExit", false);
            if (!wanted) return false;
            JSONObject event = JSON.object(
                    "geofenceId", id,
                    "transition", entering ? "enter" : "exit",
                    "timestampMillis", Math.max(1L, now));
            List<JSONObject> pending = loadValidPendingEvents(context, records, now);
            while (pending.size() >= MAX_PENDING_EVENTS) {
                pending.remove(0);
            }
            pending.add(event);
            if (!savePendingEvents(context, pending)) return false;
            notify = activeListener;
        }
        if (notify != null) notify.run();
        return true;
    }

    @SuppressWarnings("MissingPermission")
    static void restoreAll(Context context, long now) {
        if (context == null) return;
        LocationManager manager = (LocationManager) context.getSystemService(Context.LOCATION_SERVICE);
        if (manager == null) return;
        synchronized (LOCK) {
            List<JSONObject> records = loadActiveRegistrations(context, manager, now);
            loadValidPendingEvents(context, records, now);
            if (!hasFineLocation(context)) return;
            for (JSONObject record : records) {
                try {
                    String id = record.optString("id");
                    long expiresAt = record.optLong("expiresAtMillis", 0L);
                    long remaining = expiresAt == 0L ? -1L : Math.max(1L, expiresAt - now);
                    PendingIntent pending = pendingIntent(context, id, PendingIntent.FLAG_UPDATE_CURRENT);
                    manager.addProximityAlert(
                            record.optDouble("latitude"),
                            record.optDouble("longitude"),
                            (float) record.optDouble("radiusMeters"),
                            remaining,
                            pending);
                } catch (RuntimeException e) {
                    Log.w("gofastr-native", "Could not restore geofence", e);
                }
            }
        }
    }

    static JSONObject peekPendingEvent(Context context) {
        return peekPendingEvent(context, System.currentTimeMillis());
    }

    static JSONObject peekPendingEvent(Context context, long now) {
        if (context == null) return null;
        synchronized (LOCK) {
            LocationManager manager = (LocationManager) context.getSystemService(Context.LOCATION_SERVICE);
            List<JSONObject> active = loadActiveRegistrations(context, manager, now);
            List<JSONObject> pending = loadValidPendingEvents(context, active, now);
            return pending.isEmpty() ? null : pending.get(0);
        }
    }

    static boolean dropPendingEvent(Context context, JSONObject expected) {
        if (context == null || expected == null) return false;
        synchronized (LOCK) {
            List<JSONObject> pending = loadPendingEvents(context);
            if (pending.isEmpty()) return false;
            JSONObject head = pending.get(0);
            if (!expected.optString("geofenceId").equals(head.optString("geofenceId")) ||
                    !expected.optString("transition").equals(head.optString("transition")) ||
                    expected.optLong("timestampMillis") != head.optLong("timestampMillis")) {
                return false;
            }
            pending.remove(0);
            return savePendingEvents(context, pending);
        }
    }

    static Runnable addListener(Runnable listener) {
        synchronized (LOCK) {
            activeListener = listener;
        }
        return () -> {
            synchronized (LOCK) {
                if (activeListener == listener) activeListener = null;
            }
        };
    }

    static boolean hasActiveListener() {
        synchronized (LOCK) {
            return activeListener != null;
        }
    }

    static void clearListenerForTests() {
        synchronized (LOCK) {
            activeListener = null;
        }
    }

    private static List<JSONObject> loadActiveRegistrations(Context context, LocationManager manager, long now) {
        List<JSONObject> raw = loadRawRegistrations(context);
        List<JSONObject> active = new ArrayList<>();
        boolean changed = false;
        for (JSONObject record : raw) {
            long expiresAt = record.optLong("expiresAtMillis", 0L);
            if (expiresAt > 0L && now >= expiresAt) {
                changed = true;
                try { disarm(context, manager, record.optString("id")); }
                catch (RuntimeException ignored) {}
                continue;
            }
            active.add(record);
        }
        if (changed) saveRegistrations(context, active);
        return active;
    }

    private static List<JSONObject> loadRawRegistrations(Context context) {
        List<JSONObject> result = new ArrayList<>();
        String encoded = prefs(context).getString(KEY_REGISTRATIONS, null);
        if (encoded == null || encoded.isEmpty()) return result;
        try {
            JSONArray array = new JSONArray(encoded);
            for (int i = 0; i < array.length() && result.size() < MAX_GEOFENCES; i++) {
                JSONObject item = array.optJSONObject(i);
                if (item != null && validId(item.optString("id"))) {
                    result.add(item);
                }
            }
        } catch (Exception e) {
            Log.w("gofastr-native", "Could not read persisted geofences", e);
        }
        return result;
    }

    private static boolean saveRegistrations(Context context, List<JSONObject> records) {
        if (records.isEmpty()) {
            return prefs(context).edit().remove(KEY_REGISTRATIONS).commit();
        }
        JSONArray array = new JSONArray();
        for (JSONObject record : records) array.put(record);
        return prefs(context).edit().putString(KEY_REGISTRATIONS, array.toString()).commit();
    }

    private static boolean isExpiredEvent(JSONObject event, long now) {
        long ts = event.optLong("timestampMillis", 0L);
        if (ts <= 0L) return true;
        return now > ts && (now - ts) >= MAX_PENDING_EVENT_AGE_MILLIS;
    }

    private static List<JSONObject> loadValidPendingEvents(Context context, List<JSONObject> activeRegistrations, long now) {
        List<JSONObject> raw = loadPendingEvents(context);
        if (raw.isEmpty()) return raw;
        List<JSONObject> valid = new ArrayList<>(raw.size());
        boolean changed = false;
        for (JSONObject event : raw) {
            String id = event.optString("geofenceId");
            if (!validId(id) || findById(activeRegistrations, id) < 0 || isExpiredEvent(event, now)) {
                changed = true;
                continue;
            }
            valid.add(event);
        }
        if (changed) savePendingEvents(context, valid);
        return valid;
    }

    private static boolean purgePendingEvents(Context context, String removedId, List<JSONObject> records, long now) {
        List<JSONObject> raw = loadPendingEvents(context);
        if (raw.isEmpty()) return true;
        List<JSONObject> remaining = new ArrayList<>(raw.size());
        boolean changed = false;
        for (JSONObject event : raw) {
            String id = event.optString("geofenceId");
            if (removedId.equals(id) || !validId(id) || findById(records, id) < 0 || isExpiredEvent(event, now)) {
                changed = true;
                continue;
            }
            remaining.add(event);
        }
        return !changed || savePendingEvents(context, remaining);
    }

    private static List<JSONObject> loadPendingEvents(Context context) {
        List<JSONObject> result = new ArrayList<>();
        String encoded = prefs(context).getString(KEY_PENDING_EVENTS, null);
        if (encoded == null || encoded.isEmpty()) return result;
        try {
            JSONArray array = new JSONArray(encoded);
            for (int i = 0; i < array.length(); i++) {
                JSONObject item = array.optJSONObject(i);
                if (item != null) result.add(item);
            }
        } catch (Exception e) {
            Log.w("gofastr-native", "Could not read pending geofence events", e);
        }
        return result;
    }

    private static boolean savePendingEvents(Context context, List<JSONObject> events) {
        if (events.isEmpty()) {
            return prefs(context).edit().remove(KEY_PENDING_EVENTS).commit();
        }
        JSONArray array = new JSONArray();
        for (JSONObject event : events) array.put(event);
        return prefs(context).edit().putString(KEY_PENDING_EVENTS, array.toString()).commit();
    }

    private static int findById(List<JSONObject> records, String id) {
        for (int i = 0; i < records.size(); i++) {
            if (id.equals(records.get(i).optString("id"))) return i;
        }
        return -1;
    }

    private static JSONObject wireGeofence(String id, double latitude, double longitude, double radius,
                                           long expiration, boolean notifyOnEntry, boolean notifyOnExit) {
        JSONObject out = JSON.object(
                "id", id,
                "latitude", latitude,
                "longitude", longitude,
                "radiusMeters", radius,
                "notifyOnEntry", notifyOnEntry,
                "notifyOnExit", notifyOnExit);
        if (expiration > 0L) put(out, "expirationMillis", expiration);
        return out;
    }

    private static JSONObject toWireGeofence(JSONObject record) {
        long expiration = record.has("expirationMillis") ? record.optLong("expirationMillis", 0L) : 0L;
        return wireGeofence(
                record.optString("id"),
                record.optDouble("latitude"),
                record.optDouble("longitude"),
                record.optDouble("radiusMeters"),
                expiration,
                record.optBoolean("notifyOnEntry", false),
                record.optBoolean("notifyOnExit", false));
    }

    private static SharedPreferences prefs(Context context) {
        return context.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    private static boolean hasFineLocation(Context context) {
        return context.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED;
    }

    private static String permission(Context context) {
        if (hasFineLocation(context) ||
                context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED) {
            return "when_in_use";
        }
        return context.getSharedPreferences(LOCATION_PREFS, Context.MODE_PRIVATE).getBoolean("requested", false)
                ? "denied" : "not_determined";
    }

    private static boolean locationEnabled(LocationManager manager) {
        if (manager == null) return false;
        if (Build.VERSION.SDK_INT >= 28) return Api28.locationEnabled(manager);
        return manager.isProviderEnabled(LocationManager.GPS_PROVIDER) ||
                manager.isProviderEnabled(LocationManager.NETWORK_PROVIDER);
    }

    private static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }

    private static JSONObject outcome(String status, String permission, String message) {
        JSONObject result = outcome(status, message);
        put(result, "permission", permission);
        return result;
    }

    private static void put(JSONObject object, String key, Object value) {
        try { object.put(key, value); }
        catch (Exception e) { throw new IllegalArgumentException(e); }
    }

    /**
     * Activity-owned geofence transition relay. Holds one geofence-interest
     * long poll while visible, attaches the in-process listener only while
     * resumed and subscribed, and drains persisted events in order, clearing
     * each persisted entry only after Go accepts it.
     */
    static final class Relay implements AppEventRelay.GeofenceRelay {
        private final Context context;
        private final String connection;
        private final AppEventRelay.Call call;
        private final Executor main, control, waits;
        private final LongSupplier clock;
        private boolean ready, resumed, waiting, active;
        private volatile long epoch;
        private long generation;
        private volatile Object lease;
        private Runnable unregister;
        private boolean draining;

        Relay(Context context, String connection, AppEventRelay.Call call,
              Executor main, Executor control, Executor waits) {
            this(context, connection, call, main, control, waits, System::currentTimeMillis);
        }

        Relay(Context context, String connection, AppEventRelay.Call call,
              Executor main, Executor control, Executor waits, LongSupplier clock) {
            this.context = context;
            this.connection = connection;
            this.call = call;
            this.main = main;
            this.control = control;
            this.waits = waits;
            this.clock = clock;
        }

        @Override public void start() {
            ready = true;
            poll();
        }

        @Override public void foreground(boolean resumed) {
            if (this.resumed == resumed) return;
            this.resumed = resumed;
            if (!resumed) {
                detachListener();
            } else if (ready && active) {
                attachListener();
            }
        }

        @Override public void stop() {
            ready = false;
            active = false;
            epoch++;
            generation = 0;
            detachListener();
        }

        private void poll() {
            if (!ready || waiting) return;
            waiting = true;
            long current = epoch, cursor = generation;
            waits.execute(() -> {
                JSONObject reply = current == epoch
                        ? send(JSON.object("kind", "geofence-interest", "connection", connection, "eventGeneration", cursor))
                        : null;
                JSONObject demand = reply == null ? null : reply.optJSONObject("geofenceWatch");
                main.execute(() -> interest(current, demand));
            });
        }

        private void interest(long current, JSONObject demand) {
            waiting = false;
            if (!ready) return;
            if (current != epoch) {
                poll();
                return;
            }
            if (demand == null) {
                stop();
                return;
            }
            long next = demand.optLong("generation");
            boolean wantActive = demand.optBoolean("active");
            if (next != generation || wantActive != active) {
                detachListener();
                generation = next;
                active = wantActive;
                if (active && resumed) attachListener();
            }
            poll();
        }

        private void attachListener() {
            detachListener();
            Object currentLease = new Object();
            long activeGeneration = generation;
            lease = currentLease;
            unregister = Geofences.addListener(() -> scheduleDrain(currentLease, activeGeneration));
            scheduleDrain(currentLease, activeGeneration);
        }

        private void detachListener() {
            lease = null;
            Runnable previous = unregister;
            unregister = null;
            if (previous != null) previous.run();
        }

        private void scheduleDrain(Object currentLease, long activeGeneration) {
            synchronized (this) {
                if (lease != currentLease || draining) return;
                draining = true;
            }
            control.execute(() -> drain(currentLease, activeGeneration));
        }

        private void drain(Object currentLease, long activeGeneration) {
            boolean failed = false;
            try {
                while (lease == currentLease) {
                    JSONObject event = Geofences.peekPendingEvent(context, clock.getAsLong());
                    if (event == null) break;
                    JSONObject reply = send(JSON.object(
                            "kind", "geofence-event",
                            "connection", connection,
                            "eventGeneration", activeGeneration,
                            "geofenceEvent", event));
                    if (reply == null) {
                        failed = true;
                        break;
                    }
                    JSONObject err = reply.optJSONObject("error");
                    if (err == null) {
                        Geofences.dropPendingEvent(context, event);
                    } else if ("invalid_request".equals(err.optString("code"))) {
                        Geofences.dropPendingEvent(context, event);
                    } else {
                        failed = true;
                        break;
                    }
                }
            } finally {
                boolean more = false;
                synchronized (this) {
                    draining = false;
                    if (!failed && lease == currentLease && Geofences.peekPendingEvent(context, clock.getAsLong()) != null) {
                        draining = true;
                        more = true;
                    }
                }
                if (more) control.execute(() -> drain(currentLease, activeGeneration));
            }
        }

        private JSONObject send(JSONObject request) {
            try { return call.send(request); }
            catch (Exception failure) {
                Log.w("gofastr-native", "Could not deliver geofence event", failure);
                return null;
            }
        }
    }
}
