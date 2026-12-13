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
import android.os.Handler;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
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

        // Permission reporting matches DeviceLocation/BackgroundLocation when background location is opted in.
        Build.VERSION.SDK_INT = 34;
        ctx.fineGranted = true;
        ctx.backgroundGranted = true;
        JSONObject noBgOptIn = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, false, true, 124_000L);
        check("when_in_use".equals(noBgOptIn.optJSONObject("location").optString("permission")),
                "geofences without background opt-in must report when_in_use");
        JSONObject withBgOptIn = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, true, 124_000L);
        check("always".equals(withBgOptIn.optJSONObject("location").optString("permission")),
                "geofences with background opt-in + ACCESS_BACKGROUND_LOCATION must report always");
        ctx.backgroundGranted = false;
        JSONObject withBgOptInNoPerm = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, true, 124_000L);
        check("when_in_use".equals(withBgOptInNoPerm.optJSONObject("location").optString("permission")),
                "geofences on API 34 without ACCESS_BACKGROUND_LOCATION must report when_in_use");
        Build.VERSION.SDK_INT = 28;
        JSONObject withBgOptInApi28 = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, true, 124_000L);
        check("always".equals(withBgOptInApi28.optJSONObject("location").optString("permission")),
                "geofences on API 28 with background opt-in + fine location must report always");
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
        check(ctx.locationManager.alerts.size() == Geofences.MAX_GEOFENCES, "replace must disarm the old alert");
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
        long[] clockNow = {8500L};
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

        Geofences.Relay geofenceRelay = new Geofences.Relay(ctx, "conn-1", call, main::post, control::add, waits::add, () -> clockNow[0]);
        AppEventRelay appEvents = new AppEventRelay("conn-1", call, main::post, control::add, waits::add,
                null, null, null, null, null, geofenceRelay);
        geofenceRelay.foreground(true);
        appEvents.visibility(true);
        while (!control.isEmpty()) control.remove().run();
        main.drain();
        // First interest poll returns active=false -> buffered events stay on disk, no listener attached.
        waits.remove().run();
        main.drain();
        check(!Geofences.hasActiveListener() && delivered.isEmpty() && Geofences.peekPendingEvent(ctx, clockNow[0]) != null,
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
        check(Geofences.peekPendingEvent(ctx, clockNow[0]) == null, "persisted buffer must be cleared after delivery");

        // Live event while foregrounded delivers immediately.
        clockNow[0] = 9000L;
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 9000L);
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 4 && Geofences.peekPendingEvent(ctx, clockNow[0]) == null, "live transition must deliver and clear");

        // Stale rejection keeps event persisted for next retry.
        rejectStale[0] = true;
        clockNow[0] = 9500L;
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", false), 9500L);
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 4 && Geofences.peekPendingEvent(ctx, clockNow[0]) != null,
                "stale rejection must keep event persisted");
        rejectStale[0] = false;

        // Pause unregisters dynamic listener without wiping durable registrations.
        geofenceRelay.foreground(false);
        check(!Geofences.hasActiveListener(), "pause must unregister dynamic listener");
        JSONObject duringPause = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 9600L);
        check(duringPause.optJSONObject("location").optJSONArray("geofences").length() == 2,
                "pause must not wipe durable registrations");

        // Resume re-attaches listener and drains the retained event.
        clockNow[0] = 9650L;
        geofenceRelay.foreground(true);
        while (!control.isEmpty()) control.remove().run();
        check(Geofences.hasActiveListener() && delivered.size() == 5 && Geofences.peekPendingEvent(ctx, clockNow[0]) == null,
                "resume must re-attach listener and drain retained event");

        // Destroy stops relay and unregisters listener without wiping durable registrations.
        appEvents.close();
        check(!Geofences.hasActiveListener(), "destroy must unregister dynamic listener");
        JSONObject afterDestroy = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 9700L);
        check(afterDestroy.optJSONObject("location").optJSONArray("geofences").length() == 2,
                "destroy must not wipe durable registrations");

        // Ring buffer caps at 64 when >64 transitions arrive while no subscriber is attached.
        for (int i = 1; i <= 70; i++) {
            GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 10_000L + i);
        }
        JSONObject first = Geofences.peekPendingEvent(ctx, 10_100L);
        check(first != null && first.optLong("timestampMillis") == 10_007L,
                "ring buffer must drop oldest 6 events, got " + first);
    }

    private static void testCleanupRetentionTtlAndSaveRollback() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        ctx.fineGranted = true;
        LocationManager lm = new LocationManager();
        ctx.locationManager = lm;

        // 1. remove-geofence purges all queued transitions for that region while keeping other regions' transitions.
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 37.3, -122.0, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register hq");
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("gate", 37.31, -122.01, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register gate");

        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 2000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", false), 3000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "gate", true), 4000L);

        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "remove-geofence", "geofenceId", "hq"),
                true, true, 5000L).optString("status")), "remove hq");
        JSONObject headAfterRemove = Geofences.peekPendingEvent(ctx, 5000L);
        check(headAfterRemove != null && "gate".equals(headAfterRemove.optString("geofenceId")) && headAfterRemove.optLong("timestampMillis") == 4000L,
                "removing hq must purge hq queued transitions and leave gate: " + headAfterRemove);

        // Sign-out pattern: list remaining regions and remove each -> zero regions AND zero queued events in storage.
        JSONArray listed = Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 5100L)
                .optJSONObject("location").optJSONArray("geofences");
        check(listed != null && listed.length() == 1, "expected 1 remaining region");
        for (int i = 0; i < listed.length(); i++) {
            String id = listed.optJSONObject(i).optString("id");
            check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "remove-geofence", "geofenceId", id),
                    true, true, 5200L).optString("status")), "remove listed region " + id);
        }
        check(!Geofences.perform(ctx, JSON.object("operation", "list-geofences"), true, true, 5300L)
                .optJSONObject("location").has("geofences"), "all listed regions removed");
        check(Geofences.peekPendingEvent(ctx, 5300L) == null, "queue must be empty after removing all regions");
        check(!ctx.hasPref(Geofences.PREFS, "registrations") && !ctx.hasPref(Geofences.PREFS, "pendingEvents"),
                "gofastr.geofences prefs must hold zero regions and zero queued events after removing all listed regions");

        // 2. Drain drops queued transitions whose region ID is no longer registered or has expired.
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("short", 37.3, -122.0, 100.0, 60_000L, true, true)), true, true, 1000L).optString("status")),
                "register short");
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("long", 37.31, -122.01, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register long");
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "short", true), 5000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "long", true), 6000L);
        // Inject an orphaned transition directly into SharedPreferences to prove drain drops unregistered IDs too.
        JSONArray injected = new JSONArray(ctx.getSharedPreferences(Geofences.PREFS, Context.MODE_PRIVATE).getString("pendingEvents", "[]"));
        injected.put(JSON.object("geofenceId", "ghost", "transition", "enter", "timestampMillis", 7000L));
        ctx.getSharedPreferences(Geofences.PREFS, Context.MODE_PRIVATE).edit().putString("pendingEvents", injected.toString()).commit();

        long[] drainClock = {70_000L}; // past "short" expiration (1000 + 60000 = 61000)
        Handler main = new Handler();
        ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
        List<JSONObject> drained = new ArrayList<>();
        AppEventRelay.Call drainCall = req -> {
            if ("geofence-interest".equals(req.optString("kind"))) {
                return JSON.object("geofenceWatch", JSON.object("generation", 2L, "active", true));
            }
            if ("geofence-event".equals(req.optString("kind"))) {
                drained.add(req.optJSONObject("geofenceEvent"));
                return JSON.object();
            }
            return JSON.object();
        };
        Geofences.Relay drainRelay = new Geofences.Relay(ctx, "conn-drain", drainCall, main::post, control::add, waits::add, () -> drainClock[0]);
        drainRelay.foreground(true);
        drainRelay.start();
        waits.remove().run();
        main.drain();
        while (!control.isEmpty()) control.remove().run();
        drainRelay.stop();
        check(drained.size() == 1 && "long".equals(drained.get(0).optString("geofenceId")),
                "drain must drop expired and unregistered region events, delivering only long: " + drained);
        check(!ctx.hasPref(Geofences.PREFS, "pendingEvents"), "dropped/drained events must clear pendingEvents");

        // 3. Queue age limit (24h TTL): pruned on read (peek), write (recordTransition), and drain.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "long", true), 100_000L);
        long justBeforeExpiry = 100_000L + Geofences.MAX_PENDING_EVENT_AGE_MILLIS - 1L;
        long atExpiry = 100_000L + Geofences.MAX_PENDING_EVENT_AGE_MILLIS;
        check(Geofences.peekPendingEvent(ctx, justBeforeExpiry) != null, "event before 24h TTL must stay readable");
        check(Geofences.peekPendingEvent(ctx, atExpiry) == null, "event at 24h TTL must be pruned on read");
        check(!ctx.hasPref(Geofences.PREFS, "pendingEvents"), "pruned TTL queue must clear pendingEvents");

        // Write-time TTL pruning: recording a fresh event prunes an older expired event first.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "long", true), 200_000L);
        long freshTime = 200_000L + Geofences.MAX_PENDING_EVENT_AGE_MILLIS;
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "long", false), freshTime);
        JSONObject freshHead = Geofences.peekPendingEvent(ctx, freshTime);
        check(freshHead != null && "exit".equals(freshHead.optString("transition")) && freshHead.optLong("timestampMillis") == freshTime,
                "write-time TTL pruning must drop expired transition before appending fresh one: " + freshHead);

        // Drain-time TTL pruning: advancing clock past 24h drops queued event without delivering.
        drained.clear();
        waits.clear();
        control.clear();
        drainClock[0] = freshTime + Geofences.MAX_PENDING_EVENT_AGE_MILLIS;
        Geofences.Relay ttlRelay = new Geofences.Relay(ctx, "conn-ttl", drainCall, main::post, control::add, waits::add, () -> drainClock[0]);
        ttlRelay.foreground(true);
        ttlRelay.start();
        waits.remove().run();
        main.drain();
        while (!control.isEmpty()) control.remove().run();
        check(Geofences.hasActiveListener(), "ttlRelay must have attached and run drain");
        ttlRelay.stop();
        check(drained.isEmpty() && !ctx.hasPref(Geofences.PREFS, "pendingEvents"),
                "drain must prune stale transitions past 24h TTL without delivering");

        // 4. Startup cleanup (Geofences.clearAll) disarms previously stored alerts and clears registrations + queue.
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("cleanup-a", 37.32, -122.02, 100.0, 0L, true, true)), true, true, 300_000L).optString("status")),
                "register cleanup-a");
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "cleanup-a", true), 300_500L);
        check(lm.alerts.size() == 2 && ctx.hasPref(Geofences.PREFS, "registrations") && ctx.hasPref(Geofences.PREFS, "pendingEvents"),
                "precondition before clearAll");
        List<LocationManager.Alert> armedBeforeClear = new ArrayList<>(lm.alerts);
        Geofences.clearAll(ctx);
        check(lm.alerts.isEmpty(), "clearAll must disarm all stored alerts");
        for (LocationManager.Alert alert : armedBeforeClear) {
            check(alert.pending.cancelled, "clearAll must cancel each PendingIntent");
        }
        check(!ctx.hasPref(Geofences.PREFS, "registrations") && !ctx.hasPref(Geofences.PREFS, "pendingEvents"),
                "clearAll must remove stored registrations and queued transitions");

        // clearAll still cancels PendingIntents and clears prefs even if removeProximityAlert throws SecurityException.
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("cleanup-sec", 37.33, -122.03, 100.0, 0L, true, true)), true, true, 301_000L).optString("status")),
                "register cleanup-sec");
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "cleanup-sec", true), 301_500L);
        PendingIntent secPi = lm.lastAlert.pending;
        lm.throwSecurityOnRemove = true;
        Geofences.clearAll(ctx);
        lm.throwSecurityOnRemove = false;
        check(secPi.cancelled, "clearAll must still cancel PendingIntent after SecurityException");
        check(!ctx.hasPref(Geofences.PREFS, "registrations") && !ctx.hasPref(Geofences.PREFS, "pendingEvents"),
                "clearAll must still wipe prefs after SecurityException");

        // clearAll on empty prefs is a no-op that does not touch LocationManager.
        Context emptyCtx = new Context();
        emptyCtx.locationManager = new LocationManager();
        Geofences.clearAll(emptyCtx);
        check(emptyCtx.serviceLookups == 0, "clearAll on empty prefs must not query LocationManager");

        // 5. saveRegistrations failure in register calls disarm(...) so no orphaned alert remains.
        Context failCtx = new Context();
        failCtx.fineGranted = true;
        LocationManager failLm = new LocationManager();
        failCtx.locationManager = failLm;
        failCtx.failPrefsCommit = true;
        JSONObject failedSave = Geofences.perform(failCtx, JSON.object("operation", "register-geofence",
                "geofence", fence("orphan", 37.35, -122.05, 100.0, 0L, true, true)), true, true, 1000L);
        check("failed".equals(failedSave.optString("status")), "failed prefs commit must return failed: " + failedSave);
        check(failLm.addCalls == 1 && failLm.removals == 1 && failLm.alerts.isEmpty(),
                "failed saveRegistrations must call disarm to leave zero orphaned alerts");
        check(failLm.lastAlert != null && failLm.lastAlert.pending.cancelled,
                "failed saveRegistrations must cancel the armed PendingIntent");
        failCtx.failPrefsCommit = false;
        check(!Geofences.perform(failCtx, JSON.object("operation", "list-geofences"), true, true, 2000L)
                .optJSONObject("location").has("geofences"), "failed register must leave list empty");
    }

    private static void testRelayLifecycleGuards() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        ctx.fineGranted = true;
        ctx.locationManager = new LocationManager();
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 37.3, -122.0, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register hq");

        // 1. AppEventRelay.visibility(false) calls geofences.stop() immediately.
        Handler main = new Handler();
        ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
        int[] spyStarts = {0}, spyStops = {0};
        AppEventRelay.GeofenceRelay spy = new AppEventRelay.GeofenceRelay() {
            @Override public void start() { spyStarts[0]++; }
            @Override public void foreground(boolean resumed) {}
            @Override public void stop() { spyStops[0]++; }
        };
        AppEventRelay spyAppEvents = new AppEventRelay("conn-vis", req -> JSON.object(), main::post, control::add, waits::add,
                null, null, null, null, null, spy);
        spyAppEvents.visibility(true);
        while (!control.isEmpty()) control.remove().run();
        main.drain();
        check(spyStarts[0] == 1, "visibility(true) must start geofence relay after lifecycle reply");
        int stopsBeforeHide = spyStops[0];
        spyAppEvents.visibility(false);
        check(spyStops[0] == stopsBeforeHide + 1, "visibility(false) must call geofences.stop() immediately");

        // 2. Geofences.Relay.interest does NOT attach listener when active && !resumed.
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 2000L);
        List<JSONObject> delivered = new ArrayList<>();
        long[] clockNow = {2500L};
        AppEventRelay.Call interestCall = req -> {
            if ("geofence-interest".equals(req.optString("kind"))) {
                return JSON.object("geofenceWatch", JSON.object("generation", 2L, "active", true));
            }
            if ("geofence-event".equals(req.optString("kind"))) {
                delivered.add(req.optJSONObject("geofenceEvent"));
                return JSON.object();
            }
            return JSON.object();
        };
        Geofences.Relay bgRelay = new Geofences.Relay(ctx, "conn-bg", interestCall, main::post, control::add, waits::add, () -> clockNow[0]);
        // Notice: foreground(true) NOT called yet (resumed == false).
        bgRelay.start();
        waits.remove().run();
        main.drain();
        while (!control.isEmpty()) control.remove().run();
        check(!Geofences.hasActiveListener() && delivered.isEmpty() && Geofences.peekPendingEvent(ctx, clockNow[0]) != null,
                "Relay.interest must NOT attach listener or drain when active && !resumed");

        // Once foreground(true) is called, listener attaches and drains the queued event.
        bgRelay.foreground(true);
        while (!control.isEmpty()) control.remove().run();
        check(Geofences.hasActiveListener() && delivered.size() == 1 && Geofences.peekPendingEvent(ctx, clockNow[0]) == null,
                "foreground(true) after active interest must attach listener and drain");

        // AppEventRelay.visibility(false) detaches real Geofences.Relay listener too.
        bgRelay.stop();
        waits.clear();
        control.clear();
        Geofences.Relay realRelay = new Geofences.Relay(ctx, "conn-vis-real", interestCall, main::post, control::add, waits::add, () -> clockNow[0]);
        realRelay.foreground(true);
        AppEventRelay realAppEvents = new AppEventRelay("conn-vis-real", interestCall, main::post, control::add, waits::add,
                null, null, null, null, null, realRelay);
        realAppEvents.visibility(true);
        while (!control.isEmpty()) control.remove().run();
        main.drain();
        waits.remove().run();
        main.drain();
        check(Geofences.hasActiveListener(), "real relay should be attached when visible + foreground + active");
        realAppEvents.visibility(false);
        check(!Geofences.hasActiveListener(), "AppEventRelay.visibility(false) must stop real relay and detach listener");

        // 3. Geofences.Relay.drain stops draining when lease != currentLease (pause during drain).
        delivered.clear();
        control.clear();
        waits.clear();
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 3000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", false), 4000L);
        GeofenceReceiver.receive(ctx, proximityIntent(ctx, "hq", true), 5000L);
        clockNow[0] = 5500L;

        Geofences.Relay[] holder = new Geofences.Relay[1];
        boolean[] pauseOnFirst = {true};
        AppEventRelay.Call pauseDuringDrainCall = req -> {
            if ("geofence-interest".equals(req.optString("kind"))) {
                return JSON.object("geofenceWatch", JSON.object("generation", 3L, "active", true));
            }
            if ("geofence-event".equals(req.optString("kind"))) {
                delivered.add(req.optJSONObject("geofenceEvent"));
                if (pauseOnFirst[0]) {
                    pauseOnFirst[0] = false;
                    holder[0].foreground(false);
                }
                return JSON.object();
            }
            return JSON.object();
        };
        holder[0] = new Geofences.Relay(ctx, "conn-lease", pauseDuringDrainCall, main::post, control::add, waits::add, () -> clockNow[0]);
        holder[0].foreground(true);
        holder[0].start();
        waits.remove().run();
        main.drain();
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 1 && delivered.get(0).optLong("timestampMillis") == 3000L,
                "drain must stop immediately when lease changes on pause, delivered=" + delivered.size());
        JSONObject nextQueued = Geofences.peekPendingEvent(ctx, clockNow[0]);
        check(nextQueued != null && nextQueued.optLong("timestampMillis") == 4000L,
                "remaining events must stay queued after mid-drain pause: " + nextQueued);

        // Resuming drains the remaining 2 events cleanly.
        holder[0].foreground(true);
        while (!control.isEmpty()) control.remove().run();
        check(delivered.size() == 3 && Geofences.peekPendingEvent(ctx, clockNow[0]) == null,
                "resuming after mid-drain pause must drain remaining events");
        holder[0].stop();
    }

    private static void testPauseAndResumeDuringDrain() {
        Context ctx = new Context();
        ctx.fineGranted = true;
        ctx.locationManager = new LocationManager();
        JSONObject registration = JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 37.3, -122.0, 100.0, 0L, true, true));
        check("completed".equals(Geofences.perform(ctx, registration, true, true, 1000L).optString("status")),
                "register hq");
        for (long time : new long[]{2000L, 3000L, 4000L}) {
            check(Geofences.recordTransition(ctx, "hq", true, time), "queue transition " + time);
        }
        Handler main = new Handler();
        ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
        List<Long> delivered = new ArrayList<>();
        Geofences.Relay[] relay = new Geofences.Relay[1];
        AppEventRelay.Call call = req -> {
            if ("geofence-interest".equals(req.optString("kind"))) {
                return JSON.object("geofenceWatch", JSON.object("generation", 2L, "active", true));
            }
            delivered.add(req.optJSONObject("geofenceEvent").optLong("timestampMillis"));
            if (delivered.size() == 1) {
                relay[0].foreground(false);
                relay[0].foreground(true);
            }
            return JSON.object();
        };
        relay[0] = new Geofences.Relay(ctx, "conn-resume", call, main::post, control::add, waits::add, () -> 5000L);
        relay[0].foreground(true);
        relay[0].start();
        waits.remove().run();
        main.drain();
        control.remove().run();
        check(delivered.equals(List.of(2000L)), "old lease must stop after the in-flight event");
        check(control.size() == 1, "resume during a drain must preserve the new lease's wakeup");
        control.remove().run();
        check(delivered.equals(List.of(2000L, 3000L, 4000L)), "resumed lease must deliver remaining events in order");
        check(ctx.diskPref(Geofences.PREFS, "pendingEvents") == null, "resumed drain must clear the queue on disk");
        relay[0].stop();
    }

    private static void testPersistenceFailures() {
        Context ctx = new Context();
        ctx.fineGranted = true;
        LocationManager manager = new LocationManager();
        ctx.locationManager = manager;
        SharedPreferences prefs = ctx.getSharedPreferences(Geofences.PREFS, Context.MODE_PRIVATE);
        JSONObject original = JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 1.0, 2.0, 100.0, 60_000L, true, true));
        JSONObject replacement = JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 3.0, 4.0, 200.0, 0L, true, false));
        JSONObject remove = JSON.object("operation", "remove-geofence", "geofenceId", "hq");
        JSONObject list = JSON.object("operation", "list-geofences");

        ctx.failedCommitsRemaining = 1;
        check("failed".equals(Geofences.perform(ctx, original, true, true, 1000L).optString("status")),
                "failed registration must report failure");
        check(!Geofences.perform(ctx, list, true, true, 1000L).optJSONObject("location").has("geofences")
                && ctx.diskPref(Geofences.PREFS, "registrations") == null && manager.alerts.isEmpty(),
                "failed registration must disappear from memory and leave no durable record or alert");

        check("completed".equals(Geofences.perform(ctx, original, true, true, 1000L).optString("status")),
                "register original region");
        check(Geofences.recordTransition(ctx, "hq", false, 2000L), "queue original region's exit");
        String registrations = prefs.getString("registrations", null);
        String pending = prefs.getString("pendingEvents", null);

        ctx.failPrefsCommit = true;
        check("failed".equals(Geofences.perform(ctx, replacement, true, true, 3000L).optString("status")),
                "failed replacement must report failure");
        LocationManager.Alert restored = manager.lastAlert;
        check(manager.alerts.size() == 1 && manager.alerts.contains(restored)
                && restored.lat == 1.0 && restored.lon == 2.0 && restored.radius == 100.0f && restored.expiration == 58_000L,
                "failed replacement must re-arm the original coordinates and remaining lifetime");
        assertStoredState(ctx, prefs, registrations, pending);

        check("failed".equals(Geofences.perform(ctx, remove, true, true, 4000L).optString("status")),
                "failed removal must report failure");
        check(manager.alerts.size() == 1 && manager.lastAlert.lat == 1.0, "failed removal must leave the original alert armed");
        assertStoredState(ctx, prefs, registrations, pending);

        Geofences.clearAll(ctx);
        check(manager.alerts.size() == 1, "failed disable cleanup must preserve the alert for a retry");
        assertStoredState(ctx, prefs, registrations, pending);
        ctx.failPrefsCommit = false;
        Geofences.clearAll(ctx);
        check(manager.alerts.isEmpty(), "disable cleanup must disarm the alert after a successful retry");
        assertStoredState(ctx, prefs, null, null);

        check("completed".equals(Geofences.perform(ctx, original, true, true, 1000L).optString("status")),
                "register again after cleanup");
        check(Geofences.recordTransition(ctx, "hq", true, 2000L), "queue transition before removal");
        int commitsBeforeRemove = ctx.successfulCommits;
        check("completed".equals(Geofences.perform(ctx, remove, true, true, 4000L).optString("status")),
                "remove region and its queued transition");
        check(ctx.successfulCommits == commitsBeforeRemove + 1, "remove must commit registrations and queue together");
        assertStoredState(ctx, prefs, null, null);
    }

    private static void assertStoredState(Context ctx, SharedPreferences prefs, String registrations, String pending) {
        check(Objects.equals(registrations, prefs.getString("registrations", null))
                && Objects.equals(pending, prefs.getString("pendingEvents", null))
                && Objects.equals(registrations, ctx.diskPref(Geofences.PREFS, "registrations"))
                && Objects.equals(pending, ctx.diskPref(Geofences.PREFS, "pendingEvents")),
                "registrations and queue must agree in memory and on disk");
    }

    private static void testHistoryCleanupWithoutSubscriber() {
        Context ctx = new Context();
        ctx.fineGranted = true;
        ctx.locationManager = new LocationManager();
        JSONObject registration = JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 1.0, 2.0, 100.0, 0L, true, true));
        check("completed".equals(Geofences.perform(ctx, registration, true, true, 1000L).optString("status")),
                "register hq");
        check(Geofences.recordTransition(ctx, "hq", true, 2000L), "queue older transition");
        check(Geofences.recordTransition(ctx, "hq", false, 3000L), "queue newer transition");
        check(!Geofences.hasActiveListener(), "maintenance must run without a listener");

        long cutoff = 2000L + Geofences.MAX_PENDING_EVENT_AGE_MILLIS;
        ctx.locationManager = null;
        Geofences.pruneHistory(ctx, cutoff - 1L);
        JSONArray before = new JSONArray((String) ctx.diskPref(Geofences.PREFS, "pendingEvents"));
        check(before.length() == 2, "history must be retained until the cutoff");
        Geofences.pruneHistory(ctx, cutoff);
        JSONArray after = new JSONArray((String) ctx.diskPref(Geofences.PREFS, "pendingEvents"));
        check(after.length() == 1 && after.optJSONObject(0).optLong("timestampMillis") == 3000L,
                "maintenance must delete only expired history on disk");
        Geofences.pruneHistory(ctx, cutoff + 1000L);
        check(ctx.diskPref(Geofences.PREFS, "pendingEvents") == null, "last expired transition must be deleted on disk");
        check(ctx.diskPref(Geofences.PREFS, "registrations") != null, "history cleanup must keep active registrations");
    }

    private static void testValidationAndReceiverGuards() {
        Geofences.clearListenerForTests();
        Context ctx = new Context();
        ctx.fineGranted = true;
        LocationManager lm = new LocationManager();
        ctx.locationManager = lm;

        // Radius bounds and extra arguments are validated in Java as well.
        for (JSONObject bad : new JSONObject[]{
                JSON.object("operation", "register-geofence", "geofence", fence("r1", 37.3, -122.0, 49.9, 0L, true, false)),
                JSON.object("operation", "register-geofence", "geofence", fence("r2", 37.3, -122.0, 50000.1, 0L, true, false)),
                JSON.object("operation", "register-geofence", "geofence", fence("r3", 37.3, -122.0, Double.NaN, 0L, true, false)),
                JSON.object("operation", "register-geofence", "accuracy", "best", "geofence", fence("r4", 37.3, -122.0, 100.0, 0L, true, false)),
                JSON.object("operation", "register-geofence", "geofenceId", "r5", "geofence", fence("r5", 37.3, -122.0, 100.0, 0L, true, false)),
                JSON.object("operation", "register-geofence", "intervalMillis", 5000, "geofence", fence("r6", 37.3, -122.0, 100.0, 0L, true, false)),
                JSON.object("operation", "remove-geofence", "geofenceId", "r6", "intervalMillis", 5000),
                JSON.object("operation", "list-geofences", "intervalMillis", 5000),
        }) {
            boolean threw = false;
            try {
                Geofences.perform(ctx, bad, true, true, 1000L);
            } catch (IllegalArgumentException expected) {
                threw = true;
            }
            check(threw, "invalid request must throw IllegalArgumentException: " + bad);
        }

        // Register one region, then verify receiver rejects wrong action and extra/URI ID mismatch.
        check("completed".equals(Geofences.perform(ctx, JSON.object("operation", "register-geofence",
                "geofence", fence("hq", 37.3, -122.0, 100.0, 0L, true, true)), true, true, 1000L).optString("status")),
                "register hq");
        Intent wrongAction = proximityIntent(ctx, "hq", true).setAction("dev.gofastr.nativeui.OTHER_ACTION");
        GeofenceReceiver.receive(ctx, wrongAction, 2000L);
        Intent mismatchedExtra = proximityIntent(ctx, "hq", true).putExtra(Geofences.EXTRA_GEOFENCE_ID, "other");
        GeofenceReceiver.receive(ctx, mismatchedExtra, 2100L);
        check(Geofences.peekPendingEvent(ctx, 2200L) == null,
                "receiver must ignore wrong action and extra-vs-URI ID mismatch");

        // MY_PACKAGE_REPLACED restores persisted regions when fine location is granted, skips when revoked.
        int beforeReplace = lm.addCalls;
        GeofenceReceiver.receive(ctx, new Intent(Intent.ACTION_MY_PACKAGE_REPLACED), 2300L);
        check(lm.addCalls == beforeReplace + 1, "MY_PACKAGE_REPLACED must re-arm persisted geofences");
        ctx.fineGranted = false;
        GeofenceReceiver.receive(ctx, new Intent(Intent.ACTION_MY_PACKAGE_REPLACED), 2400L);
        check(lm.addCalls == beforeReplace + 1, "restoreAll must not re-arm when fine permission is revoked");
    }

    public static void main(String[] args) {
        if ("persistence".equals(args[0])) {
            testPersistenceFailures();
            return;
        }
        if ("resume".equals(args[0])) {
            testPauseAndResumeDuringDrain();
            return;
        }
        if ("history".equals(args[0])) {
            testHistoryCleanupWithoutSubscriber();
            return;
        }
        testDiscoveryAndPermissions();
        testMaxCapAndReplacement();
        testReceiverBufferingBootRestoreAndRelaunchDrain();
        testCleanupRetentionTtlAndSaveRollback();
        testRelayLifecycleGuards();
        testValidationAndReceiverGuards();
    }
}
