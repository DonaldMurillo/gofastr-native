package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.location.Address;
import android.location.Geocoder;
import android.os.Build;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.BiConsumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Executable JVM checks for unmodified GofastrGeocoding.java using minimal Android doubles. */
public final class GofastrGeocodingAdapterTest {
    private static final class FakeHost implements ExtensionHost {
        final Activity currentActivity;
        final List<Runnable> posted = new ArrayList<>();
        final List<Runnable> delayed = new ArrayList<>();
        final List<Runnable> executed = new ArrayList<>();

        FakeHost(Activity activity) {
            this.currentActivity = activity;
        }

        @Override public Activity activity() { return currentActivity; }
        @Override public void post(Runnable work) { posted.add(work); }
        @Override public void postDelayed(Runnable work, long delayMillis) { delayed.add(work); }
        @Override public void removeCallbacks(Runnable work) { delayed.remove(work); }
        @Override public void execute(Runnable work) { executed.add(work); }

        void drainPosted() {
            while (!posted.isEmpty()) {
                Runnable next = posted.remove(0);
                next.run();
            }
        }
    }

    public static void main(String[] args) throws Exception {
        for (String scenario : args) {
            switch (scenario) {
                case "api33":
                    Build.VERSION.SDK_INT = 33;
                    testRequestParsingAndValidation();
                    testAvailabilityAndFinishingChecks();
                    testLifecyclePauseStopDestroyAndActivitySwitch();
                    testSettleDropsControllerAndLifecycle();
                    break;
                case "legacyForwardPause":
                    testSettledLegacyLookup(forwardReq("Seattle"),
                        (host, app) -> app.dispatchPaused(host.currentActivity), "cancelled");
                    break;
                case "legacyReverseDestroy":
                    JSONObject reverse = new JSONObject().put("operation", "reverse")
                        .put("latitude", 47.6).put("longitude", -122.3);
                    testSettledLegacyLookup(reverse,
                        (host, app) -> app.dispatchDestroyed(host.currentActivity), "cancelled");
                    break;
                case "legacyBoundedForwardTimeout":
                    JSONObject bounded = forwardReq("Seattle").put("bounds", new JSONObject()
                        .put("south", 47.0).put("west", -123.0).put("north", 48.0).put("east", -122.0));
                    testSettledLegacyLookup(bounded, (host, app) -> host.delayed.get(0).run(), "failed");
                    break;
                default:
                    throw new AssertionError("unknown test scenario: " + scenario);
            }
            System.out.println(scenario + ": PASS");
        }
    }

    private static JSONObject forwardReq(String query) throws Exception {
        JSONObject req = new JSONObject();
        req.put("operation", "forward");
        req.put("query", query);
        return req;
    }

    private static void testSettledLegacyLookup(JSONObject request, BiConsumer<FakeHost, Application> settle,
            String expectedStatus) {
        Build.VERSION.SDK_INT = 32;
        Geocoder.reset();
        Application app = new Application();
        FakeHost host = new FakeHost(new Activity(app));
        GofastrGeocoding adapter = new GofastrGeocoding();
        List<JSONObject> outcomes = new ArrayList<>();

        adapter.perform(host, request, outcomes::add);
        assertEqual(1, host.executed.size(), "legacy lookup queued");
        assertEqual(0, Geocoder.calls, "no Geocoder call before worker runs");
        assertEqual(0, outcomes.size(), "lookup remains active while queued");

        settle.accept(host, app);
        assertEqual(1, outcomes.size(), "lookup settled while queued");
        assertEqual(expectedStatus, outcomes.get(0).optString("status"), "settlement status");

        FakeHost nextHost = new FakeHost(new Activity(app));
        adapter.perform(nextHost, request, outcomes::add);
        assertEqual(1, nextHost.executed.size(), "next legacy lookup queued");
        host.executed.remove(0).run();
        assertEqual(0, Geocoder.calls, "settled lookup must not call Geocoder");
        host.drainPosted();
        assertEqual(1, outcomes.size(), "worker did not settle lookup again");

        nextHost.executed.remove(0).run();
        nextHost.drainPosted();
        assertEqual(1, Geocoder.calls, "active lookup called Geocoder once");
        assertEqual(2, outcomes.size(), "active lookup settled");
        assertEqual("completed", outcomes.get(1).optString("status"), "active lookup status");
    }

    private static void testRequestParsingAndValidation() throws Exception {
        Geocoder.present = true;
        Geocoder.reset();
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        GofastrGeocoding adapter = new GofastrGeocoding();

        // Unknown request key rejected.
        JSONObject unknownKey = forwardReq("Seattle");
        unknownKey.put("extra", "nope");
        assertFailed(performSync(adapter, host, unknownKey), "unknown request key");

        // Null request key rejected.
        JSONObject nullKey = forwardReq("Seattle");
        nullKey.put("maxResults", JSONObject.NULL);
        assertFailed(performSync(adapter, host, nullKey), "null request key");

        // Unknown bounds key rejected.
        JSONObject badBoundsKey = forwardReq("Seattle");
        JSONObject bounds1 = new JSONObject();
        bounds1.put("south", 47.0);
        bounds1.put("west", -123.0);
        bounds1.put("north", 48.0);
        bounds1.put("east", -122.0);
        bounds1.put("extra", 1);
        badBoundsKey.put("bounds", bounds1);
        assertFailed(performSync(adapter, host, badBoundsKey), "unknown bounds key");

        // Null bounds key rejected.
        JSONObject nullBoundsKey = forwardReq("Seattle");
        JSONObject bounds2 = new JSONObject();
        bounds2.put("south", 47.0);
        bounds2.put("west", -123.0);
        bounds2.put("north", 48.0);
        bounds2.put("east", JSONObject.NULL);
        nullBoundsKey.put("bounds", bounds2);
        assertFailed(performSync(adapter, host, nullBoundsKey), "null bounds key");

        // Non-integer maxResults and timeoutMillis rejected by requireInt.
        JSONObject floatMax = forwardReq("Seattle");
        floatMax.put("maxResults", 2.5);
        assertFailed(performSync(adapter, host, floatMax), "float maxResults");

        JSONObject floatTimeout = forwardReq("Seattle");
        floatTimeout.put("timeoutMillis", 1000.5);
        assertFailed(performSync(adapter, host, floatTimeout), "float timeoutMillis");

        JSONObject stringMax = forwardReq("Seattle");
        stringMax.put("maxResults", "3");
        assertFailed(performSync(adapter, host, stringMax), "string maxResults");

        assertEqual(0, Geocoder.calls, "invalid requests must not call Geocoder");
        assertEqual(0, app.callbacks.size(), "invalid requests must not register lifecycle callbacks");
    }

    private static void testAvailabilityAndFinishingChecks() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        GofastrGeocoding adapter = new GofastrGeocoding();

        // Geocoder.isPresent() == false -> unsupported in capabilities and perform.
        Geocoder.present = false;
        Geocoder.reset();
        Map<String, String> caps = adapter.capabilities(host);
        assertEqual("unavailable", caps.get("gofastr.geocoding/v1"), "unavailable capability");
        JSONObject unavailableOutcome = performSync(adapter, host, forwardReq("Boston"));
        assertEqual("unsupported", unavailableOutcome.optString("status"), "perform when Geocoder absent");
        assertEqual(0, Geocoder.calls, "Geocoder not called when absent");
        assertEqual(0, app.callbacks.size(), "lifecycle not registered when absent");

        // Finishing activity -> cancelled immediately.
        Geocoder.present = true;
        Activity finishing = new Activity(app);
        finishing.finishing = true;
        JSONObject finishingOutcome = performSync(adapter, new FakeHost(finishing), forwardReq("Boston"));
        assertEqual("cancelled", finishingOutcome.optString("status"), "finishing activity cancelled");
        assertEqual(0, Geocoder.calls, "Geocoder not called when finishing");

        // Destroyed activity -> cancelled immediately.
        Activity destroyed = new Activity(app);
        destroyed.destroyed = true;
        JSONObject destroyedOutcome = performSync(adapter, new FakeHost(destroyed), forwardReq("Boston"));
        assertEqual("cancelled", destroyedOutcome.optString("status"), "destroyed activity cancelled");
        assertEqual(0, Geocoder.calls, "Geocoder not called when destroyed");
    }

    private static void testLifecyclePauseStopDestroyAndActivitySwitch() throws Exception {
        Geocoder.present = true;
        Geocoder.reset();
        Application app = new Application();
        Activity activityA = new Activity(app);
        Activity activityB = new Activity(app);
        FakeHost hostA = new FakeHost(activityA);
        FakeHost hostB = new FakeHost(activityB);
        GofastrGeocoding adapter = new GofastrGeocoding();

        // 1. onActivityPaused cancels active lookup (unrelated activity pause ignored).
        List<JSONObject> pauseOutcomes = new ArrayList<>();
        adapter.perform(hostA, forwardReq("Chicago"), pauseOutcomes::add);
        assertEqual(1, Geocoder.calls, "first lookup started");
        assertEqual(1, app.callbacks.size(), "lifecycle registered");
        app.dispatchPaused(activityB);
        assertEqual(0, pauseOutcomes.size(), "unrelated activity pause ignored");
        app.dispatchPaused(activityA);
        assertEqual(1, pauseOutcomes.size(), "bound activity pause cancelled");
        assertEqual("cancelled", pauseOutcomes.get(0).optString("status"), "pause status");
        assertEqual(0, app.callbacks.size(), "pause settlement unregistered lifecycle");

        // 2. onActivityStopped cancels active lookup via ownerLost.
        List<JSONObject> stopOutcomes = new ArrayList<>();
        adapter.perform(hostA, forwardReq("Denver"), stopOutcomes::add);
        assertEqual(1, app.callbacks.size(), "lifecycle re-registered");
        app.dispatchStopped(activityB);
        assertEqual(0, stopOutcomes.size(), "unrelated activity stop ignored");
        app.dispatchStopped(activityA);
        assertEqual(1, stopOutcomes.size(), "bound activity stop cancelled");
        assertEqual("cancelled", stopOutcomes.get(0).optString("status"), "stop status");
        assertEqual(0, app.callbacks.size(), "stop settlement unregistered lifecycle");

        // 3. onActivityDestroyed tears down bound controller and unregisters lifecycle.
        List<JSONObject> destroyOutcomes = new ArrayList<>();
        adapter.perform(hostA, forwardReq("Miami"), destroyOutcomes::add);
        assertEqual(1, app.callbacks.size(), "lifecycle registered before destroy");
        app.dispatchDestroyed(activityB);
        assertEqual(0, destroyOutcomes.size(), "unrelated destroy ignored");
        app.dispatchDestroyed(activityA);
        assertEqual(1, destroyOutcomes.size(), "bound activity destroy cancelled");
        assertEqual("cancelled", destroyOutcomes.get(0).optString("status"), "destroy status");
        assertEqual(0, app.callbacks.size(), "destroy unregistered lifecycle");

        // 4. Switching to a different activity tears down the old bound controller.
        List<JSONObject> oldOutcomes = new ArrayList<>();
        List<JSONObject> newOutcomes = new ArrayList<>();
        adapter.perform(hostA, forwardReq("Austin"), oldOutcomes::add);
        Geocoder.GeocodeListener oldListener = Geocoder.lastListener;
        assertEqual(1, app.callbacks.size(), "old activity lifecycle registered");

        adapter.perform(hostB, forwardReq("Portland"), newOutcomes::add);
        assertEqual(1, oldOutcomes.size(), "switching activity cancelled old lookup");
        assertEqual("cancelled", oldOutcomes.get(0).optString("status"), "switched-out status");
        assertEqual(1, app.callbacks.size(), "only new activity lifecycle remains registered");

        // Late callback from old lookup must not affect new lookup.
        oldListener.onGeocode(Collections.singletonList(makeAddress(30.2672, -97.7431, "Austin, TX")));
        hostA.drainPosted();
        hostB.drainPosted();
        assertEqual(0, newOutcomes.size(), "old late callback did not settle new activity lookup");

        Geocoder.lastListener.onGeocode(Collections.singletonList(makeAddress(45.5152, -122.6784, "Portland, OR")));
        hostB.drainPosted();
        assertEqual(1, newOutcomes.size(), "new lookup settled on its own callback");
        assertEqual("completed", newOutcomes.get(0).optString("status"), "new lookup completed");
        assertEqual(0, app.callbacks.size(), "completion unregistered new lifecycle");
    }

    private static void testSettleDropsControllerAndLifecycle() throws Exception {
        Geocoder.present = true;
        Geocoder.reset();
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        GofastrGeocoding adapter = new GofastrGeocoding();

        List<JSONObject> outcomes = new ArrayList<>();
        adapter.perform(host, forwardReq("San Francisco"), outcomes::add);
        assertEqual(1, app.callbacks.size(), "lifecycle registered during lookup");
        Geocoder.lastListener.onGeocode(Collections.singletonList(makeAddress(37.7749, -122.4194, "San Francisco, CA")));
        host.drainPosted();

        assertEqual(1, outcomes.size(), "lookup settled");
        assertEqual("completed", outcomes.get(0).optString("status"), "completed status");
        JSONArray places = outcomes.get(0).getJSONObject("result").getJSONArray("places");
        assertEqual(1, places.length(), "one place returned");
        assertEqual("San Francisco, CA", places.getJSONObject(0).optString("label"), "place label");
        assertEqual(0, app.callbacks.size(), "settle wrapper dropped controller and unregistered lifecycle");
    }

    private static Address makeAddress(double lat, double lng, String line) {
        Address a = new Address(Locale.US);
        a.setLatitude(lat);
        a.setLongitude(lng);
        a.setAddressLine(0, line);
        return a;
    }

    private static JSONObject performSync(GofastrGeocoding adapter, FakeHost host, JSONObject request) {
        List<JSONObject> out = new ArrayList<>();
        adapter.perform(host, request, out::add);
        assertEqual(1, out.size(), "expected synchronous settlement");
        return out.get(0);
    }

    private static void assertFailed(JSONObject outcome, String label) {
        assertEqual("failed", outcome.optString("status"), label + " status");
    }

    private static void assertEqual(Object expected, Object actual, String label) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(label + ": expected <" + expected + "> but got <" + actual + ">");
        }
    }
}
