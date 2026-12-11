package dev.gofastr.nativeui;

import android.Manifest;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.location.LocationManager;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public class AndroidGeofencesFixture {
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static JSONObject fence(String id, double lat, double lon, double radius, long expiration, boolean entry, boolean exit) {
        JSONObject g = JSON.object(
                "id", id,
                "latitude", lat,
                "longitude", lon,
                "radiusMeters", radius,
                "notifyOnEntry", entry,
                "notifyOnExit", exit);
        if (expiration != 0L) g.put("expirationMillis", expiration);
        return g;
    }

    private static Intent proximityIntent(Context context, String id, boolean entering) {
        Uri data = new Uri.Builder()
                .scheme("gofastr-geofence")
                .authority(context.getPackageName())
                .appendPath(id)
                .build();
        return new Intent(context, GeofenceReceiver.class)
                .setPackage(context.getPackageName())
                .setAction(Geofences.ACTION_TRANSITION)
                .setData(data)
                .putExtra(Geofences.EXTRA_GEOFENCE_ID, id)
                .putExtra(LocationManager.KEY_PROXIMITY_ENTERING, entering);
    }

    private static void testDiscoveryAndPermissions() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        // Discovery checks only LocationManager != null without prompting or touching providers.
        ctx.locationManager = null;
        check(!Geofences.available(ctx), "missing LocationManager must not be available");
        LocationManager lm = new LocationManager();
        ctx.locationManager = lm;
        check(Geofences.available(ctx), "present LocationManager must be available");
        check(ctx.permissionChecks == 0 && lm.enabledChecks == 0 && lm.alerts.isEmpty(),
                "discovery must not check permissions or query location providers");

        JSONObject reg = JSON.object("operation", "register-geofence",
                "geofence", fence("home", 37.3349, -122.009, 150.0, 120_000L, true, true));

        // Opt-in disabled -> unsupported.
        JSONObject disabled = Geofences.perform(ctx, reg, false, true, 1000L);
        check("unsupported".equals(disabled.optString("status")), "disabled opt-in must return unsupported");

        // Not admitted / background -> cancelled.
        JSONObject notAdmitted = Geofences.perform(ctx, reg, true, false, 1000L);
        check("cancelled".equals(notAdmitted.optString("status")), "unadmitted action must return cancelled");
        check(lm.alerts.isEmpty(), "unadmitted action must not call addProximityAlert");

        // Location services off -> unsupported.
        lm.locationEnabled = false;
        ctx.fineGranted = true;
        JSONObject off = Geofences.perform(ctx, reg, true, true, 1000L);
        check("unsupported".equals(off.optString("status")) && "when_in_use".equals(off.optString("permission")),
                "location services off must return unsupported");
        lm.locationEnabled = true;

        // Missing ACCESS_FINE_LOCATION (not_determined, then coarse-only) -> denied, never calls addProximityAlert.
        ctx.fineGranted = false;
        ctx.coarseGranted = false;
        JSONObject missingFine = Geofences.perform(ctx, reg, true, true, 1000L);
        check("denied".equals(missingFine.optString("status")) && "not_determined".equals(missingFine.optString("permission")),
                "missing fine location must return denied/not_determined: " + missingFine);
        ctx.coarseGranted = true;
        JSONObject coarseOnly = Geofences.perform(ctx, reg, true, true, 1000L);
        check("denied".equals(coarseOnly.optString("status")) && "when_in_use".equals(coarseOnly.optString("permission")),
                "coarse-only location must return denied/when_in_use: " + coarseOnly);
        check(lm.alerts.isEmpty(), "denied permission must not register proximity alert");

        // SecurityException from addProximityAlert -> denied.
        ctx.fineGranted = true;
        lm.throwSecurityOnAdd = true;
        JSONObject secErr = Geofences.perform(ctx, reg, true, true, 1000L);
        check("denied".equals(secErr.optString("status")), "SecurityException must map to denied: " + secErr);
        lm.throwSecurityOnAdd = false;

        // API 31+ uses FLAG_UPDATE_CURRENT | FLAG_MUTABLE with explicit receiver + package.
        Build.VERSION.SDK_INT = 34;
        JSONObject ok34 = Geofences.perform(ctx, reg, true, true, 1000L);
        check("completed".equals(ok34.optString("status")), "register failed on API 34: " + ok34);
        LocationManager.Alert alert34 = lm.lastAlert;
        check(alert34 != null && (alert34.pending.flags & PendingIntent.FLAG_MUTABLE) != 0 &&
                (alert34.pending.flags & PendingIntent.FLAG_UPDATE_CURRENT) != 0,
                "API 34 PendingIntent must include FLAG_UPDATE_CURRENT | FLAG_MUTABLE");
        check(GeofenceReceiver.class.equals(alert34.pending.intent.componentClass) &&
                ctx.getPackageName().equals(alert34.pending.intent.pkg),
                "PendingIntent must target explicit GeofenceReceiver and app package");

        // API 28 omits FLAG_MUTABLE.
        Build.VERSION.SDK_INT = 28;
        JSONObject reg28 = JSON.object("operation", "register-geofence",
                "geofence", fence("work", 37.4, -122.1, 200.0, 0L, true, false));
        JSONObject ok28 = Geofences.perform(ctx, reg28, true, true, 1000L);
        check("completed".equals(ok28.optString("status")), "register failed on API 28");
        check((lm.lastAlert.pending.flags & PendingIntent.FLAG_MUTABLE) == 0,
                "API 28 PendingIntent must not set FLAG_MUTABLE");
        check(lm.lastAlert.expiration == -1L, "zero expiration must pass -1 to addProximityAlert");

        // List returns both active geofences without internal expiresAtMillis.
        JSONObject listed = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 50_000L);
        JSONArray items = listed.optJSONObject("location").optJSONArray("geofences");
        check(items != null && items.length() == 2, "list must return 2 geofences: " + listed);
        check(!items.optJSONObject(0).has("expiresAtMillis"), "wire geofence must not expose expiresAtMillis");

        // After expiration of "home" (1000 + 120000 = 121000), list prunes and disarms it.
        JSONObject afterExpiry = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 121_000L);
        JSONArray remaining = afterExpiry.optJSONObject("location").optJSONArray("geofences");
        check(remaining != null && remaining.length() == 1 && "work".equals(remaining.optJSONObject(0).optString("id")),
                "expired geofence must be pruned on list");
        check(lm.removals == 1, "expired geofence must be disarmed");

        // SecurityException on remove maps to denied.
        lm.throwSecurityOnRemove = true;
        JSONObject remDenied = Geofences.perform(ctx, JSON.object("operation", "remove-geofence", "geofenceId", "work"), true, true, 122_000L);
        check("denied".equals(remDenied.optString("status")), "remove SecurityException must map to denied");
        lm.throwSecurityOnRemove = false;

        // Clean remove disarms alert and deletes from storage.
        JSONObject removed = Geofences.perform(ctx, JSON.object("operation", "remove-geofence", "geofenceId", "work"), true, true, 122_000L);
        check("completed".equals(removed.optString("status")) && lm.removals == 2, "remove must disarm alert");
        JSONObject emptyList = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 123_000L);
        check(!emptyList.optJSONObject("location").has("geofences"), "list after remove must have no geofences");
        Build.VERSION.SDK_INT = 34;
    }

    private static void testMaxCapAndReplacement() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        ctx.fineGranted = true;
        ctx.locationManager = new LocationManager();
        for (int i = 0; i < Geofences.MAX_GEOFENCES; i++) {
            JSONObject req = JSON.object("operation", "register-geofence",
                    "geofence", fence("zone-" + i, 10.0 + i, 20.0, 100.0, 0L, true, true));
            JSONObject res = Geofences.perform(ctx, req, true, true, 1000L);
            check("completed".equals(res.optString("status")), "zone " + i + " failed: " + res);
        }
        // 21st distinct ID fails.
        JSONObject overflow = Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("zone-overflow", 1.0, 2.0, 100.0, 0L, true, true)), true, true, 1000L);
        check("failed".equals(overflow.optString("status")), "21st geofence must fail: " + overflow);

        // Replacing an existing ID at cap 20 succeeds.
        JSONObject replace = Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("zone-0", 11.5, 21.5, 250.0, 0L, false, true)), true, true, 2000L);
        check("completed".equals(replace.optString("status")), "replacing existing geofence at cap must succeed");
        JSONObject listed = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 2000L);
        check(listed.optJSONObject("location").optJSONArray("geofences").length() == Geofences.MAX_GEOFENCES,
                "list count must remain 20 after replace");
    }

    private static void testReceiverBufferingBootRestoreAndRelaunchDrain() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        ctx.fineGranted = true;
        LocationManager lm = new LocationManager();
        ctx.locationManager = lm;

        // Register two geofences: entry+exit ("hq") and entry-only ("gate").
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 37.3, -122.0, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register hq");
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("gate", 37.31, -122.01, 100.0, 0L, true, false)), true, true, 1000L).optString("status")),
                "register gate");

        // Simulate app closed/killed: transitions arrive while no Relay exists.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 5000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", false), 6000L);
        // Entry-only geofence ignores exit; unknown geofence ignored; wrong authority ignored; missing extra ignored.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "gate", false), 6500L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "gate", true), 7000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "unknown", true), 7500L);
        Intent noExtra = new Intent(ctx, GeofenceReceiver.class).setAction(Geofences.ACTION_TRANSITION)
                .setData(new Uri.Builder().scheme("gofastr-geofence").authority(ctx.getPackageName()).appendPath("hq").build());
        GeofenceReceiver.receive(ctx, noExtra, 7600L);
        Intent wrongAuth = new Intent(ctx, GeofenceReceiver.class).setAction(Geofences.ACTION_TRANSITION)
                .setData(new Uri.Builder().scheme("gofastr-geofence").authority("other.app").appendPath("hq").build())
                .putExtra(LocationManager.KEY_PROXIMITY_ENTERING, true);
        GeofenceReceiver.receive(ctx, wrongAuth, 7700L);

        // Boot restore re-adds proximity alerts for persisted geofences.
        int alertsBeforeBoot = lm.addCalls;
        GeofenceReceiver.receive(ctx, new Intent(Intent.ACTION_BOOT_COMPLETED), 8000L);
        check(lm.addCalls == alertsBeforeBoot + 2, "boot restore must re-register 2 persisted geofences");

        // Relaunch: AppEventRelay + Geofences.Relay drains buffered events once foreground + subscribed.
        Handler main = new Handler();
        ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
        List<JSONObject> delivered = new ArrayList<>();
        long[] generation = {1L};
        boolean[] wanted = {false};
        boolean[] rejectStale = {false};

        AppEventRelay.Call call = request -> {
            switch (request.optString("kind")) {
                case "lifecycle":
                    return JSON.object();
                case "geofence-interest":
                    return JSON.object("geofenceWatch", JSON.object("generation", generation[0], "active", wanted[0]));
                case "geofence-event":
                    if (rejectStale[0]) {
                        return JSON.object("error", JSON.object("code", "stale", "message", "ended"));
                    }
                    check(request.optLong("eventGeneration") == generation[0], "must send current generation");
                    delivered.add(request.optJSONObject("geofenceEvent"));
                    return JSON.object();
                default:
                    throw new AssertionError("unexpected command: " + request);
            }
        };

        Geofences.Relay geofenceRelay = new Geofences.Relay(ctx, "conn-1", call, main::post, control::add, waits::add);
        AppEventRelay appEvents = new AppEventRelay("conn-1", call, main::post, control::add, waits::add,
                null, null, null, null, null, geofenceRelay);
        geofenceRelay.foreground(true);
        appEvents.visibility(true);
        while (!control.isEmpty()) control.remove().run();
        main.drain();
        // First interest poll returns active=false -> buffered events stay on disk, no listener attached.
        waits.remove().run();
        main.drain();
        check(!Geofences.hasActiveListener() && delivered.isEmpty() && Geofences.peekPendingEvent(ctx) != null,
                "buffered events must stay persisted until Go subscribes");

        // Go subscribes -> active=true -> drains all 3 buffered events in order and clears disk buffer.
        wanted[0] = true;
        generation[0] = 2L;
        waits.remove().run();
        main.drain();
        while (!control.isEmpty()) control.remove().run();
        check(Geofences.hasActiveListener(), "active subscription must attach dynamic listener");
        check(delivered.size() == 3, "expected 3 drained relaunch events, got " + delivered.size());
        check("hq".equals(delivered.get(0).optString("geofenceId")) && "enter".equals(delivered.get(0).optString("transition")) && delivered.get(0).optLong("timestampMillis") == 5000L, "event 0 mismatch");
        check("hq".equals(delivered.get(1).optString("geofenceId")) && "exit".equals(delivered.get(1).optString("transition")) && delivered.get(1).optLong("timestampMillis") == 6000L, "event 1 mismatch");
        check("gate".equals(delivered.get(2).optString("geofenceId")) && "enter".equals(delivered.get(2).optString("transition")) && delivered.get(2).optLong("timestampMillis") == 7000L, "event 2 mismatch");
        check(Geofences.peekPendingEvent(ctx) == null, "persisted buffer must be cleared after delivery");

        // Live event while foregrounded delivers immediately.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 9000L);
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 4 && Geofences.peekPendingEvent(ctx) == null, "live transition must deliver and clear");

        // Stale rejection keeps event persisted for next retry.
        rejectStale[0] = true;
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", false), 9500L);
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 4 && Geofences.peekPendingEvent(ctx) != null,
                "stale rejection must keep event persisted");
        rejectStale[0] = false;

        // Pause unregisters dynamic listener without wiping durable registrations.
        geofenceRelay.foreground(false);
        check(!Geofences.hasActiveListener(), "pause must unregister dynamic listener");
        JSONObject duringPause = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 9600L);
        check(duringPause.optJSONObject("location").optJSONArray("geofences").length() == 2,
                "pause must not wipe durable registrations");

        // Resume re-attaches listener and drains the retained event.
        geofenceRelay.foreground(true);
        while (!control.isEmpty()) control.remove().run();
        check(Geofences.hasActiveListener() && delivered.size() == 5 && Geofences.peekPendingEvent(ctx) == null,
                "resume must re-attach listener and drain retained event");

        // Destroy stops relay and unregisters listener without wiping durable registrations.
        appEvents.close();
        check(!Geofences.hasActiveListener(), "destroy must unregister dynamic listener");
        JSONObject afterDestroy = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 9700L);
        check(afterDestroy.optJSONObject("location").optJSONArray("geofences").length() == 2,
                "destroy must not wipe durable registrations");

        // Ring buffer caps at 64 when >64 transitions arrive while closed.
        for (int i = 1; i <= 70; i++) {
            GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 10_000L + i);
        }
        JSONObject first = Geofences.peekPendingEvent(ctx);
        check(first != null && first.optLong("timestampMillis") == 10_007L,
                "ring buffer must drop oldest 6 events, got " + first);
    }

    public static void main(String[] args) {
        testDiscoveryAndPermissions();
        testMaxCapAndReplacement();
        testReceiverBufferingBootRestoreAndRelaunchDrain();
    }
}
