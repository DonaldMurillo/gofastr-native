package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.AlertDialog;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import java.lang.reflect.Constructor;
import java.lang.reflect.Method;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

public final class GofastrNearbyTest {
    private static final String TYPE = "_gofastr._tcp.";

    public static void main(String[] args) throws Exception {
        for (String scenario : args) {
            switch (scenario) {
                case "local-access": localAccess(); break;
                case "queued-cancel": queuedCancel(); break;
                case "stop-confirmation": stopConfirmation(); break;
                case "async-stop-failure": asyncStopFailure(); break;
                case "discovery-stop-failure": discoveryStopFailure(); break;
                case "late-registration": lateRegistration(); break;
                case "lost-service": lostService(); break;
                case "subscription-retry": subscriptionRetry(); break;
                case "expired-action": expiredAction(); break;
                case "screen-departure": screenDeparture(); break;
                default: throw new AssertionError(scenario);
            }
        }
    }

    private static void localAccess() throws Exception {
        android.os.Build.VERSION.SDK_INT = 37;
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Extensions.PermissionReturn screen = new Extensions.PermissionReturn();
        Extensions.ForegroundScope owner = new Extensions.ForegroundScope(screen);
        screen.resume(owner);
        List<JSONObject> scan = perform(adapter, host, owner, discover());
        check(host.nsd().discoveryStarts == 0, "discovery before grant");
        owner.end();
        host.answer(false);
        check(scan.isEmpty(), "settled before resuming");
        owner = new Extensions.ForegroundScope(screen);
        screen.resume(owner);
        status(scan, "denied");
        List<JSONObject> ad = perform(adapter, host, owner, advertise());
        endScope(owner);
        host.answer(true);
        screen.depart();
        status(ad, "cancelled");
        check(host.nsd().registrationStarts == 0, "advertised after departure");
        screen = new Extensions.PermissionReturn();
        owner = new Extensions.ForegroundScope(screen);
        screen.resume(owner);
        perform(adapter, host, owner, discover());
        owner.end();
        host.answer(true);
        check(host.nsd().discoveryStarts == 0, "started while paused");
        screen.resume(new Extensions.ForegroundScope(screen));
        check(host.nsd().discoveryStarts == 1, "grant did not start discovery");
        Host legacy = new Host();
        legacy.activity.targetSdkVersion = 36;
        perform(new GofastrNearby(), legacy, newScope(), discover());
        check(legacy.nsd().discoveryStarts == 1 && legacy.pending == null, "legacy target prompted");
    }

    private static void queuedCancel() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host first = new Host();
        Object owner = newScope();
        List<JSONObject> firstScan = perform(adapter, first, owner, discover());
        AlertDialog oldDialog = first.activity.dialog;
        first.fireTimer(5000);
        status(firstScan, "completed");
        check(oldDialog.dismissed, "expired scan still shows its dialog");

        List<JSONObject> secondScan = perform(adapter, first, owner, discover());
        oldDialog.deliverNegative();
        check(secondScan.isEmpty(), "old negative button cancelled the next scan");
        AlertDialog secondDialog = first.activity.dialog;
        first.fireTimer(5000);
        status(secondScan, "completed");

        Host replacement = new Host();
        List<JSONObject> thirdScan = perform(adapter, replacement, newScope(), discover());
        secondDialog.deliverCancel();
        check(thirdScan.isEmpty(), "old dialog cancelled a scan on another activity");
        replacement.activity.dialog.deliverCancel();
        status(thirdScan, "cancelled");
    }

    private static void stopConfirmation() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Object owner = newScope();
        String id = register(adapter, host, owner);
        List<JSONObject> stop = perform(adapter, host, owner, stop(id));
        check(stop.isEmpty(), "stop reported success before Android confirmed");
        host.nsd().completeUnregistration();
        host.drain();
        status(stop, "completed");
        check(Boolean.TRUE.equals(result(stop).opt("stopped")), "confirmed stop must report stopped=true");
        check(id.equals(result(stop).opt("registrationId")), "stop must echo the confirmed registration ID");
    }

    private static void asyncStopFailure() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Object owner = newScope();
        String id = register(adapter, host, owner);
        List<JSONObject> stop = perform(adapter, host, owner, stop(id));
        host.nsd().failUnregistration();
        host.drain();
        status(stop, "failed");
        check(result(stop) == null, "unconfirmed teardown must not report a completed stop");

        endScope(owner);
        Object incoming = newScope();
        String replacementId = register(adapter, host, incoming);
        check(!id.equals(replacementId), "new screen must have a fresh registration");
        List<JSONObject> oldStop = perform(adapter, host, incoming, stop(id));
        status(oldStop, "completed");
        check(Boolean.FALSE.equals(result(oldStop).opt("stopped")), "old ID must not stop the new advertisement");
        check(host.nsd().unregistrations == 1 && host.timers.isEmpty(), "removed listener must not be retried");
    }

    private static void discoveryStopFailure() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Object outgoing = newScope();
        List<JSONObject> scan = perform(adapter, host, outgoing, discover());
        endScope(outgoing);
        status(scan, "cancelled");
        check(host.nsd().discoveryStops == 1, "screen departure must request discovery stop");
        host.nsd().failStopDiscovery(TYPE);
        host.drain();
        status(scan, "cancelled");
        check(host.timers.isEmpty(), "removed discovery listener must not be retried");

        List<JSONObject> next = perform(adapter, host, newScope(), discover());
        check(host.nsd().discoveryStarts == 2 && next.isEmpty(), "new screen must be able to scan");
        host.activity.dialog.deliverCancel();
        status(next, "cancelled");
    }

    private static void lateRegistration() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Object owner = newScope();
        List<JSONObject> ad = perform(adapter, host, owner, advertise());
        host.nsd().throwUnregistration = true;
        List<JSONObject> cancelled = perform(adapter, host, owner, stop(""));
        status(ad, "cancelled");
        check(host.nsd().unregistrations == 1, "attempt stop while registration is pending");

        host.nsd().throwUnregistration = false;
        host.nsd().registration.onServiceRegistered(service());
        host.drain();
        check(host.nsd().unregistrations == 2, "late registration did not retry the same listener");
        status(cancelled, "failed");
        host.nsd().completeUnregistration();
        host.drain();
        status(ad, "cancelled");
        status(cancelled, "failed");
    }

    private static void lostService() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        perform(adapter, host, newScope(), discover());
        host.nsd().discovery.onServiceFound(service());
        host.drain();
        host.nsd().infoCallback.onServiceLost();
        check(host.nsd().infoUnregistrations == 0, "loss is only an observation");
        host.fireTimer(5000);
        check(host.nsd().infoUnregistrations == 1, "scan teardown lost a live service info subscription");
    }

    private static void subscriptionRetry() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        List<JSONObject> scan = perform(adapter, host, newScope(), discover());
        host.nsd().discovery.onServiceFound(service());
        host.drain();
        host.nsd().throwInfoUnregistration = true;
        host.nsd().infoCallback.onServiceUpdated(service());
        check(host.nsd().infoUnregistrations == 1, "first resolved peer must request subscription teardown");
        host.nsd().throwInfoUnregistration = false;
        host.fireTimer(5000);
        check(host.nsd().infoUnregistrations == 2, "scan must retry a failed subscription teardown");
        host.nsd().infoCallback.onServiceInfoCallbackUnregistered();
        status(scan, "completed");
        check(host.timers.isEmpty(), "confirmed teardown must clear retry timer");
    }

    private static void expiredAction() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        List<JSONObject> deferred = perform(adapter, host, null, discover());
        check(host.nsd().discoveryStarts == 0, "deferred action started discovery in a resumed activity");
        status(deferred, "cancelled");

        Object oldScope = newScope();
        endScope(oldScope);
        List<JSONObject> expired = perform(adapter, host, oldScope, advertise());
        check(host.nsd().registrationStarts == 0, "expired scope started advertising");
        status(expired, "cancelled");
    }

    private static void screenDeparture() throws Exception {
        GofastrNearby adapter = new GofastrNearby();
        Host host = new Host();
        Object outgoing = newScope();
        register(adapter, host, outgoing);
        List<JSONObject> scan = perform(adapter, host, outgoing, discover());
        endScope(outgoing);
        check(host.nsd().unregistrations == 1, "screen departure left an advertisement live in the same activity");
        check(host.nsd().discoveryStops == 1, "screen departure left discovery running");
        status(scan, "cancelled");

        Object incoming = newScope();
        List<JSONObject> ad = perform(adapter, host, incoming, advertise());
        check(ad.isEmpty() && host.nsd().registrationStarts == 1, "replacement must wait for the old advertisement to stop");
        host.nsd().failUnregistration();
        host.drain();
        status(ad, "failed");
        register(adapter, host, incoming);
        check(host.nsd().registrationStarts == 2, "new screen must be able to advertise after the failure");
        check(host.nsd().unregistrations == 1 && host.timers.isEmpty(), "removed listener must not be retried");
    }

    // Use the original entry point when running these cases against an older renderer.
    private static Object newScope() throws Exception {
        try {
            Constructor<?> ctor = Class.forName("dev.gofastr.nativeui.Extensions$ForegroundScope").getDeclaredConstructor();
            return ctor.newInstance();
        } catch (ClassNotFoundException olderRenderer) {
            return null;
        }
    }

    private static void endScope(Object scope) throws Exception {
        if (scope != null) scope.getClass().getDeclaredMethod("end").invoke(scope);
    }

    private static List<JSONObject> perform(GofastrNearby adapter, Host host, Object scope, JSONObject request) throws Exception {
        List<JSONObject> results = new ArrayList<>();
        Consumer<JSONObject> callback = results::add;
        if (scope == null) {
            adapter.perform(host, request, callback);
        } else {
            Method method = GofastrNearby.class.getMethod("perform", ExtensionHost.class, JSONObject.class, scope.getClass(), Consumer.class);
            method.invoke(adapter, host, request, scope, callback);
        }
        return results;
    }

    private static String register(GofastrNearby adapter, Host host, Object owner) throws Exception {
        List<JSONObject> ad = perform(adapter, host, owner, advertise());
        check(ad.isEmpty(), "advertise must await registration");
        host.nsd().registration.onServiceRegistered(service());
        host.drain();
        status(ad, "completed");
        return (String) result(ad).opt("registrationId");
    }

    private static JSONObject discover() { return new JSONObject().put("operation", "discover").put("serviceType", TYPE); }
    private static JSONObject advertise() {
        return new JSONObject().put("operation", "advertise").put("serviceType", TYPE).put("name", "Studio").put("port", 5321);
    }
    private static JSONObject stop(String id) { return new JSONObject().put("operation", "stop-advertise").put("registrationId", id); }

    private static NsdServiceInfo service() {
        NsdServiceInfo info = new NsdServiceInfo();
        info.setServiceType(TYPE);
        info.setServiceName("Studio");
        info.setPort(5321);
        return info;
    }

    private static JSONObject result(List<JSONObject> outcomes) { return (JSONObject) outcomes.get(0).opt("result"); }

    private static void status(List<JSONObject> outcomes, String expected) {
        check(outcomes.size() == 1, "expected one " + expected + " result, got " + outcomes.size());
        check(expected.equals(outcomes.get(0).opt("status")), "expected " + expected + ", got " + outcomes.get(0).opt("status"));
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static final class Host implements ExtensionHost {
        final Activity activity = new Activity();
        final ArrayDeque<Runnable> main = new ArrayDeque<>();
        final Map<Runnable, Long> timers = new LinkedHashMap<>();

        Consumer<Map<String, Boolean>> pending;
        @Override public void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done) {
            check(names.length == 1 && names[0].equals("android.permission.ACCESS_LOCAL_NETWORK"), "wrong permission");
            pending = done;
        }
        void answer(boolean granted) {
            Consumer<Map<String, Boolean>> done = pending;
            pending = null;
            done.accept(Map.of("android.permission.ACCESS_LOCAL_NETWORK", granted));
        }
        @Override public Activity activity() { return activity; }
        @Override public void post(Runnable task) { main.add(task); }
        @Override public void postDelayed(Runnable task, long delayMillis) { timers.put(task, delayMillis); }
        @Override public void removeCallbacks(Runnable task) { timers.remove(task); }

        NsdManager nsd() { return activity.nsd; }
        void drain() { while (!main.isEmpty()) main.remove().run(); }
        void fireTimer(long delayMillis) {
            Runnable timer = timers.entrySet().stream().filter(entry -> entry.getValue() == delayMillis)
                .map(Map.Entry::getKey).findFirst().orElseThrow();
            timers.remove(timer);
            timer.run();
        }
    }
}
