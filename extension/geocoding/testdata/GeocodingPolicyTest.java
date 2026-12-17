package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedList;
import java.util.List;
import java.util.Map;
import java.util.Queue;

/** Executable JVM checks for GeocodingPolicy without Android dependencies. */
public final class GeocodingPolicyTest {
    private static final class FakeScheduler implements GeocodingPolicy.Scheduler {
        static final class Delayed {
            final Runnable work;
            final long delayMillis;
            boolean cancelled;

            Delayed(Runnable work, long delayMillis) {
                this.work = work;
                this.delayMillis = delayMillis;
            }
        }

        final Queue<Runnable> posted = new LinkedList<>();
        final List<Delayed> delayed = new ArrayList<>();

        @Override public void post(Runnable work) {
            posted.add(work);
        }

        @Override public void postDelayed(Runnable work, long delayMillis) {
            delayed.add(new Delayed(work, delayMillis));
        }

        @Override public void removeCallbacks(Runnable work) {
            for (Delayed entry : delayed) {
                if (entry.work == work) {
                    entry.cancelled = true;
                }
            }
        }

        void drainPosted() {
            while (!posted.isEmpty()) {
                posted.poll().run();
            }
        }

        void triggerNextTimeout() {
            for (Delayed entry : delayed) {
                if (!entry.cancelled) {
                    entry.cancelled = true;
                    entry.work.run();
                    return;
                }
            }
            throw new AssertionError("no active timeout scheduled");
        }

        boolean hasActiveTimeout() {
            for (Delayed entry : delayed) {
                if (!entry.cancelled) return true;
            }
            return false;
        }
    }

    private static final class FakeProvider implements GeocodingPolicy.Provider {
        boolean present = true;
        int geocodeCalls;
        GeocodingPolicy.Request lastRequest;
        GeocodingPolicy.Callback lastCallback;
        RuntimeException throwOnGeocode;

        @Override public boolean isPresent() {
            return present;
        }

        @Override public void geocode(GeocodingPolicy.Request request, GeocodingPolicy.Callback callback) {
            geocodeCalls++;
            lastRequest = request;
            lastCallback = callback;
            if (throwOnGeocode != null) {
                throw throwOnGeocode;
            }
        }
    }

    public static void main(String[] args) {
        if (args.length > 0 && "whitespace".equals(args[0])) {
            testGoWhitespaceCodePoints(args);
            System.out.println("GeocodingPolicyTest whitespace: PASS");
            return;
        }
        testCapabilityDiscovery();
        testUnavailableProvider();
        testForwardLookupWithoutAndWithBounds();
        testReverseLookupAndZeroResults();
        testRequestValidationRejections();
        testSanitizationTruncationAndCapping();
        testNoBreakSpaceOnlyFields();
        testProviderErrorAndSyncThrow();
        testDeadlineTimeoutAndLateCallbackSuppression();
        testSingleActiveLookupAndSingleSettlement();
        testStaleCallbackTokensDoNotDisturbNextLookup();
        testPauseOwnerLossAndDispose();
        System.out.println("GeocodingPolicyTest: PASS");
    }

    private static void testCapabilityDiscovery() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);

        Map<String, String> caps = controller.capabilities();
        Map<String, List<String>> ops = controller.supportedOperations();
        assertEqual("available", caps.get(GeocodingPolicy.CAPABILITY), "available capability");
        assertEqual(Arrays.asList("forward", "reverse"), ops.get(GeocodingPolicy.CAPABILITY), "supported operations");
        assertEqual(0, provider.geocodeCalls, "discovery must not call geocode");

        provider.present = false;
        assertEqual("unavailable", controller.capabilities().get(GeocodingPolicy.CAPABILITY), "unavailable capability");
        assertTrue(controller.supportedOperations().isEmpty(), "unavailable must report no operations");
        assertEqual(0, provider.geocodeCalls, "unavailable discovery must not call geocode");
    }

    private static void testUnavailableProvider() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        provider.present = false;
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> outcomes = new ArrayList<>();

        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest(
            "forward", true, "City Hall", false, null, false, 0, false, 0, 0, 0
        );
        controller.start(req, new Object(), outcomes::add);

        assertEqual(1, outcomes.size(), "single unsupported settlement");
        assertEqual("unsupported", outcomes.get(0).status, "unsupported status");
        assertEqual(GeocodingPolicy.MSG_UNAVAILABLE, outcomes.get(0).message, "unsupported message");
        assertEqual(0, provider.geocodeCalls, "provider not invoked when absent");
        assertTrue(!scheduler.hasActiveTimeout(), "no timeout scheduled when unavailable");
    }

    private static void testForwardLookupWithoutAndWithBounds() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> outcomes = new ArrayList<>();

        GeocodingPolicy.Request plain = GeocodingPolicy.validateRequest(
            "forward", true, "  City Hall  ", false, null, false, 0, false, 0, 0, 0
        );
        assertEqual("City Hall", plain.query, "trimmed forward query");
        assertEqual(5, plain.maxResults, "default forward maxResults");
        assertEqual(8000, plain.timeoutMillis, "default timeout");

        controller.start(plain, new Object(), outcomes::add);
        assertTrue(controller.isActive(), "lookup active");
        assertTrue(provider.lastRequest.bounds == null, "plain forward has no bounds");

        provider.lastCallback.onResults(Collections.singletonList(new GeocodingPolicy.RawAddress(
            true, true, 37.7793, -122.4193,
            "1 Dr Carlton B Goodlett Pl, San Francisco, CA 94102",
            "City Hall", "1", "Dr Carlton B Goodlett Pl",
            "San Francisco", "California", "94102", "United States", "us"
        )));
        scheduler.drainPosted();

        assertEqual(1, outcomes.size(), "completed forward outcome");
        assertEqual("completed", outcomes.get(0).status, "completed status");
        assertEqual(1, outcomes.get(0).places.size(), "one place");
        GeocodingPolicy.Place place = outcomes.get(0).places.get(0);
        assertEqual("1 Dr Carlton B Goodlett Pl", place.street, "combined street");
        assertEqual("San Francisco", place.city, "city");
        assertEqual("California", place.region, "region");
        assertEqual("94102", place.postalCode, "postal code");
        assertEqual("United States", place.country, "country");
        assertEqual("US", place.countryCode, "uppercased country code");
        assertTrue(!scheduler.hasActiveTimeout(), "timeout cancelled on completion");

        // Forward with antimeridian bounding box.
        GeocodingPolicy.Bounds bounds = new GeocodingPolicy.Bounds(-19.0, 177.0, -17.0, -179.0);
        GeocodingPolicy.Request bounded = GeocodingPolicy.validateRequest(
            "forward", true, "Suva", true, bounds, false, 0, false, 0, 4, 5000
        );
        controller.start(bounded, new Object(), outcomes::add);
        assertEqual(4, provider.lastRequest.maxResults, "explicit maxResults");
        assertEqual(5000, provider.lastRequest.timeoutMillis, "explicit timeout");
        assertTrue(provider.lastRequest.bounds != null && provider.lastRequest.bounds.west == 177.0 && provider.lastRequest.bounds.east == -179.0, "bounds forwarded");
        provider.lastCallback.onResults(Collections.emptyList());
        scheduler.drainPosted();

        assertEqual(2, outcomes.size(), "second outcome");
        assertEqual("completed", outcomes.get(1).status, "bounded empty completion");
        assertEqual(0, outcomes.get(1).places.size(), "zero places allowed");
    }

    private static void testReverseLookupAndZeroResults() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> outcomes = new ArrayList<>();

        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest(
            "reverse", false, null, false, null, true, 0.0, true, 0.0, 0, 0
        );
        assertEqual(3, req.maxResults, "default reverse maxResults");
        controller.start(req, new Object(), outcomes::add);
        assertEqual(0.0, provider.lastRequest.latitude, "zero lat preserved");
        assertEqual(0.0, provider.lastRequest.longitude, "zero lng preserved");

        provider.lastCallback.onResults(null);
        scheduler.drainPosted();

        assertEqual(1, outcomes.size(), "reverse zero-result settlement");
        assertEqual("completed", outcomes.get(0).status, "reverse completed status");
        assertEqual(0, outcomes.get(0).places.size(), "null provider list becomes empty list");
    }

    private static void testRequestValidationRejections() {
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("unknown", true, "SF", false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", false, null, false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "   ", false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "Bad\nQuery", false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, repeat("a", 257), false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, true, 0.0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, false, 0, true, 0.0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(38, -123, 37, -122), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(Double.NaN, -123, 38, -122), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(-91, -123, 38, -122), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(37, -123, 90.1, -122), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(37, -123, 38, 180.1), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", true, new GeocodingPolicy.Bounds(37, -123, 38, -180.1), false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, false, 0, false, 0, 11, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, false, 0, false, 0, -1, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, false, 0, false, 0, 0, 15001));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("forward", true, "SF", false, null, false, 0, false, 0, 0, -1));

        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, false, 0, false, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", true, "SF", false, null, true, 0, true, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, true, new GeocodingPolicy.Bounds(0, 0, 1, 1), true, 0, true, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, Double.NaN, true, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, 0, true, Double.POSITIVE_INFINITY, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, Double.NEGATIVE_INFINITY, true, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, 90.1, true, 0, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, 0, true, -180.1, 0, 0));
        expectIllegalArgument(() -> GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, 0, true, 0, 6, 0));
    }

    private static void testSanitizationTruncationAndCapping() {
        // Multi-byte UTF-8 truncation stays valid UTF-8 and <= 128 bytes.
        String emojiLabel = repeat("\uD83D\uDCCD", 40); // 40 * 4 = 160 UTF-8 bytes
        String sanitized = GeocodingPolicy.sanitizeField("  Hello\r\n\tWorld\u0000\u007F!  ", 128);
        assertEqual("Hello World!", sanitized, "control chars stripped/normalized");
        String truncated = GeocodingPolicy.sanitizeField(emojiLabel, GeocodingPolicy.MAX_FIELD_BYTES);
        assertTrue(truncated.getBytes(StandardCharsets.UTF_8).length <= GeocodingPolicy.MAX_FIELD_BYTES, "emoji UTF-8 byte cap");
        assertEqual(32 * 4, truncated.getBytes(StandardCharsets.UTF_8).length, "exact 32 emoji fit in 128 bytes");

        List<GeocodingPolicy.RawAddress> raw = Arrays.asList(
            null,
            // Invalid / missing coords are dropped.
            new GeocodingPolicy.RawAddress(false, true, 0, 0, "Missing lat", null, null, null, null, null, null, null, null),
            new GeocodingPolicy.RawAddress(true, true, Double.NaN, 0, "NaN lat", null, null, null, null, null, null, null, null),
            new GeocodingPolicy.RawAddress(true, true, 95.0, 0, "Out of range", null, null, null, null, null, null, null, null),
            // Valid 1: control chars, oversized field, bad country code.
            new GeocodingPolicy.RawAddress(true, true, 35.6762, 139.6503,
                "Tokyo\nStation\u0000", null, "1", "1 Marunouchi",
                repeat("\u6771", 60), "Tokyo", "100-0005", "Japan", "JPN"),
            // Valid 2: no addressLine/featureName/parts -> coordinate fallback label.
            new GeocodingPolicy.RawAddress(true, true, 48.8566, 2.3522,
                null, null, null, null, null, null, null, null, "fr"),
            // Valid 3: should be capped out when maxResults=2.
            new GeocodingPolicy.RawAddress(true, true, 51.5074, -0.1278,
                "London", null, null, null, "London", null, null, "United Kingdom", "GB")
        );

        List<GeocodingPolicy.Place> normalized = GeocodingPolicy.normalizePlaces(raw, 2);
        assertEqual(2, normalized.size(), "maxResults capping");

        GeocodingPolicy.Place first = normalized.get(0);
        assertEqual("Tokyo Station", first.label, "sanitized label");
        assertEqual("1 Marunouchi", first.street, "deduplicated street prefix");
        assertTrue(first.city.getBytes(StandardCharsets.UTF_8).length <= GeocodingPolicy.MAX_FIELD_BYTES, "CJK city capped at 128 bytes");
        assertEqual("", first.countryCode, "invalid 3-letter country code cleared");

        GeocodingPolicy.Place second = normalized.get(1);
        assertEqual("48.85660, 2.35220", second.label, "coordinate fallback label");
        assertEqual("FR", second.countryCode, "valid lowercase country code uppercased");
    }

    private static void testNoBreakSpaceOnlyFields() {
        assertEqual("", GeocodingPolicy.sanitizeField("\u00A0", 128), "U+00A0 alone is empty");
        assertEqual("", GeocodingPolicy.sanitizeField(" \u2007\u202F ", 128), "U+2007 and U+202F alone are empty");
        assertEqual("10 Main", GeocodingPolicy.sanitizeField("\u00A010\u00A0Main\u202F", 128), "no-break spaces collapse and trim");

        List<GeocodingPolicy.RawAddress> raw = Collections.singletonList(
            new GeocodingPolicy.RawAddress(true, true, 40.0, -74.0,
                "\u00A0", "\u2007", "\u202F", "\u00A0", "Springfield", "\u00A0", "\u202F", "\u2007", "US")
        );
        List<GeocodingPolicy.Place> places = GeocodingPolicy.normalizePlaces(raw, 1);
        assertEqual(1, places.size(), "place with no-break-space fields kept");
        GeocodingPolicy.Place place = places.get(0);
        assertEqual("Springfield", place.label, "label skips no-break-space-only line and feature");
        assertEqual("", place.street, "no-break-space-only street dropped");
        assertEqual("", place.region, "no-break-space-only region dropped");
        assertEqual("", place.postalCode, "no-break-space-only postal code dropped");
        assertEqual("", place.country, "no-break-space-only country dropped");
    }

    // Each argument after "whitespace" is a hex code point that Go's
    // unicode.IsSpace accepts, so strings.TrimSpace removes it.
    private static void testGoWhitespaceCodePoints(String[] args) {
        assertTrue(args.length > 1, "whitespace code points supplied");
        for (int i = 1; i < args.length; i++) {
            int cp = Integer.parseInt(args[i], 16);
            String space = new String(Character.toChars(cp));
            String label = "U+" + args[i];
            assertEqual("", GeocodingPolicy.sanitizeField(space + space, 128), label + " alone is empty");
            String inner = GeocodingPolicy.sanitizeField("A" + space + "B", 128);
            assertTrue("AB".equals(inner) || "A B".equals(inner), label + " between letters is dropped or a space: " + inner);
        }
    }

    private static void testProviderErrorAndSyncThrow() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> outcomes = new ArrayList<>();

        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest("forward", true, "Seattle", false, null, false, 0, false, 0, 0, 0);
        controller.start(req, new Object(), outcomes::add);
        provider.lastCallback.onError("IOException: internal-host.local:8443 refused");
        scheduler.drainPosted();

        assertEqual(1, outcomes.size(), "single error settlement");
        assertEqual("failed", outcomes.get(0).status, "failed status");
        assertEqual(GeocodingPolicy.MSG_FAILED, outcomes.get(0).message, "non-sensitive message only");
        assertTrue(!outcomes.get(0).message.contains("internal-host"), "must not leak raw error");

        provider.throwOnGeocode = new IllegalStateException("secret stack detail");
        controller.start(req, new Object(), outcomes::add);
        assertEqual(2, outcomes.size(), "sync throw settles failed");
        assertEqual("failed", outcomes.get(1).status, "sync throw status");
        assertEqual(GeocodingPolicy.MSG_FAILED, outcomes.get(1).message, "sync throw non-sensitive message");
        assertTrue(!controller.isActive(), "inactive after sync throw");
        assertTrue(!scheduler.hasActiveTimeout(), "timeout cleaned up after sync throw");
    }

    private static void testDeadlineTimeoutAndLateCallbackSuppression() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> outcomes = new ArrayList<>();

        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest("forward", true, "Paris", false, null, false, 0, false, 0, 2, 2500);
        controller.start(req, new Object(), outcomes::add);
        assertEqual(2500L, scheduler.delayed.get(0).delayMillis, "timeout delay matches request");

        scheduler.triggerNextTimeout();
        assertEqual(1, outcomes.size(), "timeout settled");
        assertEqual("failed", outcomes.get(0).status, "timeout status");
        assertEqual(GeocodingPolicy.MSG_TIMED_OUT, outcomes.get(0).message, "timeout message");
        assertTrue(!controller.isActive(), "inactive after timeout");

        // Late results and errors after timeout are suppressed.
        provider.lastCallback.onResults(Collections.singletonList(
            new GeocodingPolicy.RawAddress(true, true, 48.8566, 2.3522, "Paris", null, null, null, null, null, null, null, "FR")
        ));
        provider.lastCallback.onError("late error");
        scheduler.drainPosted();
        assertEqual(1, outcomes.size(), "late callbacks suppressed after timeout");
    }

    private static void testSingleActiveLookupAndSingleSettlement() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        List<GeocodingPolicy.Outcome> firstOutcomes = new ArrayList<>();
        List<GeocodingPolicy.Outcome> secondOutcomes = new ArrayList<>();

        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest("forward", true, "Boston", false, null, false, 0, false, 0, 2, 5000);
        controller.start(req, new Object(), firstOutcomes::add);
        GeocodingPolicy.Callback firstCallback = provider.lastCallback;

        // Second overlapping start is rejected without disturbing the first.
        controller.start(req, new Object(), secondOutcomes::add);
        assertEqual(1, secondOutcomes.size(), "overlapping call rejected");
        assertEqual("failed", secondOutcomes.get(0).status, "busy status");
        assertEqual(GeocodingPolicy.MSG_BUSY, secondOutcomes.get(0).message, "busy message");
        assertEqual(1, provider.geocodeCalls, "provider called only once");
        assertTrue(controller.isActive(), "first lookup remains active");

        // Duplicate callbacks settle the first lookup at most once.
        firstCallback.onResults(Collections.singletonList(
            new GeocodingPolicy.RawAddress(true, true, 42.3601, -71.0589, "Boston", null, null, null, "Boston", "MA", null, "US", "US")
        ));
        firstCallback.onResults(Collections.emptyList());
        firstCallback.onError("duplicate");
        scheduler.drainPosted();
        assertEqual(1, firstOutcomes.size(), "single settlement enforced");
        assertEqual("completed", firstOutcomes.get(0).status, "first lookup completed");
    }

    private static void testStaleCallbackTokensDoNotDisturbNextLookup() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);

        // Start lookup A, save its provider callback and timeout runnable, then cancel A via pause.
        List<GeocodingPolicy.Outcome> outcomesA = new ArrayList<>();
        GeocodingPolicy.Request reqA = GeocodingPolicy.validateRequest("forward", true, "Lookup A", false, null, false, 0, false, 0, 2, 5000);
        controller.start(reqA, new Object(), outcomesA::add);
        GeocodingPolicy.Callback callbackA = provider.lastCallback;
        Runnable timeoutA = scheduler.delayed.get(scheduler.delayed.size() - 1).work;
        controller.pause();
        assertEqual(1, outcomesA.size(), "lookup A settled on pause");
        assertEqual("cancelled", outcomesA.get(0).status, "lookup A cancelled");

        // Start lookup B on the same controller.
        List<GeocodingPolicy.Outcome> outcomesB = new ArrayList<>();
        GeocodingPolicy.Request reqB = GeocodingPolicy.validateRequest("forward", true, "Lookup B", false, null, false, 0, false, 0, 2, 5000);
        controller.start(reqB, new Object(), outcomesB::add);
        GeocodingPolicy.Callback callbackB = provider.lastCallback;
        assertTrue(controller.isActive(), "lookup B active");

        // Deliver A's late onResults, onError, and timeout runnable while B is active.
        callbackA.onResults(Collections.singletonList(
            new GeocodingPolicy.RawAddress(true, true, 10.0, 20.0, "Stale Place A", null, null, null, null, null, null, null, "US")
        ));
        callbackA.onError("stale error from A");
        timeoutA.run();
        scheduler.drainPosted();
        assertTrue(controller.isActive(), "lookup B stays active after stale A callbacks and timeout");
        assertEqual(0, outcomesB.size(), "stale A callbacks must not settle lookup B");

        // Lookup B settles only from its own callback.
        callbackB.onResults(Collections.singletonList(
            new GeocodingPolicy.RawAddress(true, true, 37.7749, -122.4194, "Place B", null, null, null, null, null, null, null, "US")
        ));
        scheduler.drainPosted();
        assertEqual(1, outcomesB.size(), "lookup B settled once");
        assertEqual("completed", outcomesB.get(0).status, "lookup B completed");
        assertEqual("Place B", outcomesB.get(0).places.get(0).label, "lookup B received B's place");
    }

    private static void testPauseOwnerLossAndDispose() {
        FakeScheduler scheduler = new FakeScheduler();
        FakeProvider provider = new FakeProvider();
        GeocodingPolicy.Controller controller = new GeocodingPolicy.Controller(scheduler, provider);
        GeocodingPolicy.Request req = GeocodingPolicy.validateRequest("reverse", false, null, false, null, true, 37.7793, true, -122.4193, 2, 5000);

        // Pause cancels active lookup and suppresses late callback.
        List<GeocodingPolicy.Outcome> paused = new ArrayList<>();
        controller.start(req, new Object(), paused::add);
        GeocodingPolicy.Callback pausedCb = provider.lastCallback;
        controller.pause();
        pausedCb.onResults(Collections.emptyList());
        scheduler.drainPosted();
        assertEqual(1, paused.size(), "pause settles once");
        assertEqual("cancelled", paused.get(0).status, "pause cancels lookup");
        assertTrue(!scheduler.hasActiveTimeout(), "pause clears timeout");

        // Non-matching owner loss does not cancel; matching owner loss cancels.
        Object ownerA = new Object();
        Object ownerB = new Object();
        List<GeocodingPolicy.Outcome> ownerOutcomes = new ArrayList<>();
        controller.start(req, ownerA, ownerOutcomes::add);
        GeocodingPolicy.Callback ownerCb = provider.lastCallback;
        controller.ownerLost(ownerB);
        assertEqual(0, ownerOutcomes.size(), "unrelated owner ignored");
        assertTrue(controller.isActive(), "lookup still active");
        controller.ownerLost(ownerA);
        ownerCb.onResults(Collections.emptyList());
        scheduler.drainPosted();
        assertEqual(1, ownerOutcomes.size(), "matching owner loss cancels");
        assertEqual("cancelled", ownerOutcomes.get(0).status, "owner loss cancelled status");

        // Dispose cancels active lookup, suppresses late callback, and rejects future starts.
        List<GeocodingPolicy.Outcome> disposedOutcomes = new ArrayList<>();
        controller.start(req, ownerA, disposedOutcomes::add);
        GeocodingPolicy.Callback disposedCb = provider.lastCallback;
        controller.dispose();
        disposedCb.onResults(Collections.emptyList());
        scheduler.drainPosted();
        assertEqual(1, disposedOutcomes.size(), "dispose settles active lookup once");
        assertEqual("cancelled", disposedOutcomes.get(0).status, "dispose cancelled status");

        int callsBefore = provider.geocodeCalls;
        List<GeocodingPolicy.Outcome> afterDispose = new ArrayList<>();
        controller.start(req, ownerA, afterDispose::add);
        assertEqual(1, afterDispose.size(), "start after dispose settles immediately");
        assertEqual("cancelled", afterDispose.get(0).status, "start after dispose status");
        assertEqual(callsBefore, provider.geocodeCalls, "provider never called after dispose");
    }

    private static String repeat(String text, int count) {
        StringBuilder out = new StringBuilder(text.length() * count);
        for (int i = 0; i < count; i++) out.append(text);
        return out.toString();
    }

    private static void expectIllegalArgument(Runnable block) {
        try {
            block.run();
        } catch (IllegalArgumentException expected) {
            return;
        }
        throw new AssertionError("expected IllegalArgumentException");
    }

    private static void assertTrue(boolean condition, String label) {
        if (!condition) {
            throw new AssertionError("assertion failed: " + label);
        }
    }

    private static void assertEqual(Object expected, Object actual, String label) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(label + ": expected <" + expected + "> but got <" + actual + ">");
        }
    }
}
